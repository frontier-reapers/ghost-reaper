package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

var skillName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func validSkillID(id string) bool { return len(id) <= 64 && skillName.MatchString(id) }

type skillFields struct {
	Title       string   `json:"title"`
	Author      string   `json:"author"`
	Tags        []string `json:"tags"`
	Description string   `json:"short_description"`
	Body        *string  `json:"skill_body"`
	GitHub      *string  `json:"github_repo"`
	Category    string   `json:"category"`
}

type catalogSkill struct {
	skillFields
	ID          string `json:"id"`
	LastUpdated int64  `json:"last_updated"`
}

type skillPage struct {
	Items      []catalogSkill `json:"items"`
	NextCursor string         `json:"next_cursor"`
}

func (a *arsenalConnection) skillRequest(ctx context.Context, method, path string, payload []byte, out any) error {
	scope := "skills:read"
	if method != http.MethodGet {
		scope = "skills:write"
	}
	token, err := a.access(ctx, scope)
	if err != nil {
		return err
	}
	err = a.request(ctx, method, "/api/skills"+path, "application/json", token, bytes.NewReader(payload), out)
	if err == arsenalHTTPError(http.StatusUnauthorized) {
		a.mu.Lock()
		if a.token.Access == token {
			a.token = arsenalToken{}
		}
		a.mu.Unlock()
	}
	return err
}

func (a *arsenalConnection) skill(ctx context.Context, id string) (catalogSkill, error) {
	var skill catalogSkill
	err := a.skillRequest(ctx, http.MethodGet, "/"+id, nil, &skill)
	if err == nil && skill.ID != id {
		err = errors.New("Arsenal skill ID did not match request")
	}
	return skill, err
}

func (s *Server) handleSkillList(w http.ResponseWriter, r *http.Request) {
	a := s.arsenal
	if a == nil {
		writeErr(w, http.StatusServiceUnavailable, "Arsenal is not configured")
		return
	}
	q := url.Values{"limit": {"25"}}
	if cursor := r.URL.Query().Get("cursor"); cursor != "" {
		if !validSkillID(cursor) {
			writeErr(w, http.StatusBadRequest, "invalid skill cursor")
			return
		}
		q.Set("cursor", cursor)
	}
	page := skillPage{Items: []catalogSkill{}}
	if err := a.skillRequest(r.Context(), http.MethodGet, "?"+q.Encode(), nil, &page); err != nil {
		writeArsenalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleSkill(w http.ResponseWriter, r *http.Request) {
	a := s.arsenal
	if a == nil {
		writeErr(w, http.StatusServiceUnavailable, "Arsenal is not configured")
		return
	}
	id := r.PathValue("id")
	if !validSkillID(id) {
		writeErr(w, http.StatusBadRequest, "Skill IDs must be 1–64 lowercase letters, digits or single hyphens between words.")
		return
	}
	if r.Method == http.MethodGet {
		skill, err := a.skill(r.Context(), id)
		if err != nil {
			writeArsenalError(w, err)
			return
		}
		fingerprint := ""
		if data := skillMarkdown(skill); data != nil {
			fingerprint = skillFingerprint(data)
		}
		writeJSON(w, http.StatusOK, struct {
			catalogSkill
			Fingerprint string `json:"fingerprint"`
			Occupied    bool   `json:"local_name_in_use"`
		}{skill, fingerprint, skillPathOccupied(s.skillsWorkspace, id)})
		return
	}

	raw, _, ok := readSkillPayload(w, r)
	if !ok {
		return
	}
	if err := a.skillRequest(r.Context(), r.Method, "/"+id, raw, nil); err != nil {
		writeArsenalError(w, err)
		return
	}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]string{"id": id})
}

const maxSkillPayload = 64 << 10
const maxSkillBody = 48 << 10

func readSkillPayload(w http.ResponseWriter, r *http.Request) ([]byte, skillFields, bool) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxSkillPayload+1))
	if err != nil || len(raw) > maxSkillPayload {
		writeErr(w, http.StatusRequestEntityTooLarge, "Skill payload exceeds 64 KiB")
		return nil, skillFields{}, false
	}
	var fields skillFields
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&fields); err != nil || !json.Valid(raw) || strings.TrimSpace(fields.Title) == "" || strings.TrimSpace(fields.Author) == "" || strings.TrimSpace(fields.Description) == "" || strings.TrimSpace(fields.Category) == "" {
		writeErr(w, http.StatusBadRequest, "Provide valid skill JSON with a title, author, description and category")
		return nil, skillFields{}, false
	}
	if utf8.RuneCountInString(fields.Title) > 120 || utf8.RuneCountInString(fields.Author) > 120 ||
		utf8.RuneCountInString(fields.Description) > 1024 || utf8.RuneCountInString(fields.Category) > 80 || len(fields.Tags) > 20 {
		writeErr(w, http.StatusBadRequest, "Title, author, description, category or tag count exceeds the skill field limits")
		return nil, skillFields{}, false
	}
	for _, tag := range fields.Tags {
		if utf8.RuneCountInString(tag) > 64 {
			writeErr(w, http.StatusBadRequest, "Skill tags can have at most 64 characters each")
			return nil, skillFields{}, false
		}
	}
	if fields.Body != nil && len(*fields.Body) > maxSkillBody {
		writeErr(w, http.StatusRequestEntityTooLarge, "Skill Markdown exceeds 48 KiB")
		return nil, skillFields{}, false
	}
	return raw, fields, true
}

func skillMarkdown(skill catalogSkill) []byte {
	if skill.Body == nil || strings.TrimSpace(*skill.Body) == "" || strings.TrimSpace(skill.Description) == "" {
		return nil
	}
	// The catalog contains Markdown, not a package. Generate our own frontmatter
	// and quote the metadata so remote text cannot inject YAML fields.
	name, _ := json.Marshal(skill.ID)
	description, _ := json.Marshal(skill.Description)
	return []byte(fmt.Sprintf("---\nname: %s\ndescription: %s\n---\n\n%s\n", name, description, *skill.Body))
}

func skillFingerprint(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func (s *Server) handleSkillInstall(w http.ResponseWriter, r *http.Request) {
	a := s.arsenal
	if a == nil {
		writeErr(w, http.StatusServiceUnavailable, "Arsenal is not configured")
		return
	}
	id := r.PathValue("id")
	body, err := readJSONBody(r)
	fingerprint, _ := body["fingerprint"].(string)
	if err != nil || !validSkillID(id) || !filepath.IsLocal(id) || len(fingerprint) != 64 {
		writeErr(w, http.StatusBadRequest, "Preview the skill before installing it")
		return
	}
	skill, err := a.skill(r.Context(), id)
	if err != nil {
		writeArsenalError(w, err)
		return
	}
	data := skillMarkdown(skill)
	if data == nil || skillFingerprint(data) != fingerprint {
		writeErr(w, http.StatusConflict, "The skill has no installable content or changed after preview. Open it again to review.")
		return
	}
	path, err := installSkill(s.skillsWorkspace, id, data)
	writeSkillSaveResult(w, path, err)
}

func writeSkillSaveResult(w http.ResponseWriter, path string, err error) {
	if errors.Is(err, fs.ErrExist) {
		writeErr(w, http.StatusConflict, "A local skill directory already uses that name. Nothing was overwritten.")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "Could not write to the workspace skill directory. Check permissions and ensure .agents/skills uses real directories.")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"path": path})
}

const workspaceSkills = ".agents/skills"

func skillPathOccupied(workspace, id string) bool {
	if !validSkillID(id) || !filepath.IsLocal(id) {
		return true
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return true
	}
	defer root.Close()
	_, err = root.Lstat(filepath.Join(workspaceSkills, id))
	return !errors.Is(err, fs.ErrNotExist)
}

func installSkill(workspace, id string, data []byte) (string, error) {
	return writeWorkspaceSkill(workspace, id, data, nil)
}

func writeWorkspaceSkill(workspace, id string, data, metadata []byte) (string, error) {
	if !validSkillID(id) || !filepath.IsLocal(id) {
		return "", fs.ErrInvalid
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return "", err
	}
	defer root.Close()
	for _, dir := range []string{".agents", workspaceSkills} {
		if err := root.Mkdir(dir, 0755); err != nil && !errors.Is(err, fs.ErrExist) {
			return "", err
		}
		info, err := root.Lstat(dir)
		if err != nil || !info.IsDir() {
			return "", errors.New("unsafe skills directory")
		}
	}
	dir := filepath.Join(workspaceSkills, id)
	if err := root.Mkdir(dir, 0755); err != nil { // Exclusive: never overwrite even an empty or linked directory.
		return "", err
	}
	path := filepath.Join(dir, "SKILL.md")
	staged := filepath.Join(dir, ".installing")
	metadataPath := filepath.Join(dir, authoredSkillMetadata)
	committed := false
	defer func() {
		if !committed {
			_ = root.Remove(staged)
			if metadata != nil {
				_ = root.Remove(metadataPath)
			}
			_ = root.Remove(dir)
		}
	}()
	f, err := root.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return "", err
	}
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return "", err
	}
	if metadata != nil {
		if err := root.WriteFile(metadataPath, metadata, 0644); err != nil {
			return "", err
		}
	}
	if err := root.Rename(staged, path); err != nil {
		return "", err
	}
	committed = true
	return filepath.ToSlash(path), nil
}
