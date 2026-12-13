package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Only skills created in the dashboard have this metadata. Do not implicitly
// expose bundled skills or other workspace files as candidates for publication.
const authoredSkillMetadata = ".ghost-reaper.json"

type localSkill struct {
	catalogSkill
	Fingerprint string `json:"fingerprint"`
}

func (s *Server) handleLocalSkillList(w http.ResponseWriter, r *http.Request) {
	ids := []string{}
	root, err := authoredSkillsRoot(s.skillsWorkspace)
	if err == nil {
		defer root.Close()
		dir, openErr := root.Open(".")
		if openErr == nil {
			entries, readErr := dir.ReadDir(-1)
			_ = dir.Close()
			err = readErr
			for _, entry := range entries {
				id := entry.Name()
				if !entry.IsDir() || !validSkillID(id) || !filepath.IsLocal(id) {
					continue
				}
				meta, metaErr := root.Lstat(filepath.Join(id, authoredSkillMetadata))
				markdown, mdErr := root.Lstat(filepath.Join(id, "SKILL.md"))
				if metaErr == nil && mdErr == nil && meta.Mode().IsRegular() && markdown.Mode().IsRegular() {
					ids = append(ids, id)
				}
			}
		} else {
			err = openErr
		}
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		writeErr(w, http.StatusInternalServerError, "Could not read the workspace skills directory")
		return
	}
	sort.Strings(ids)
	writeJSON(w, http.StatusOK, map[string]any{"items": ids, "workspace": s.skillsWorkspace})
}

func (s *Server) handleLocalSkill(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validSkillID(id) || !filepath.IsLocal(id) {
		writeErr(w, http.StatusBadRequest, "Skill IDs must be 1–64 lowercase letters, digits or single hyphens between words, and usable as local directory names.")
		return
	}
	if r.Method == http.MethodGet {
		skill, payload, err := readAuthoredSkill(s.skillsWorkspace, id)
		if err != nil {
			writeLocalSkillReadError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, localSkill{skill, skillFingerprint(payload)})
		return
	}
	_, fields, ok := readSkillPayload(w, r)
	if !ok {
		return
	}
	markdown := skillMarkdown(catalogSkill{skillFields: fields, ID: id})
	if markdown == nil {
		writeErr(w, http.StatusBadRequest, "Add Markdown instructions before saving the skill locally")
		return
	}
	fields.Body = nil // SKILL.md remains the only copy of the instructions.
	metadata, _ := json.Marshal(fields)
	path, err := writeWorkspaceSkill(s.skillsWorkspace, id, markdown, metadata)
	writeSkillSaveResult(w, path, err)
}

func (s *Server) handleLocalSkillPublish(w http.ResponseWriter, r *http.Request) {
	if s.arsenal == nil {
		writeErr(w, http.StatusServiceUnavailable, "Arsenal is not configured")
		return
	}
	id := r.PathValue("id")
	body, err := readJSONBody(r)
	fingerprint, _ := body["fingerprint"].(string)
	if err != nil || !validSkillID(id) || !filepath.IsLocal(id) || len(fingerprint) != 64 {
		writeErr(w, http.StatusBadRequest, "Preview the local skill before publishing it")
		return
	}
	_, payload, err := readAuthoredSkill(s.skillsWorkspace, id)
	if err != nil {
		writeLocalSkillReadError(w, err)
		return
	}
	if skillFingerprint(payload) != fingerprint {
		writeErr(w, http.StatusConflict, "The local skill changed after preview. Open it again before publishing.")
		return
	}
	if err := s.arsenal.skillRequest(r.Context(), http.MethodPost, "/"+id, payload, nil); err != nil {
		if err == arsenalHTTPError(http.StatusConflict) {
			writeErr(w, http.StatusConflict, "That skill ID already exists on Arsenal. Your local skill is unchanged; use Edit on Arsenal to update a remote skill you own.")
			return
		}
		writeArsenalError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func authoredSkillsRoot(workspace string) (*os.Root, error) {
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	for _, dir := range []string{".agents", workspaceSkills} {
		info, err := root.Lstat(dir)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fs.ErrInvalid
		}
	}
	return root.OpenRoot(workspaceSkills)
}

func readAuthoredSkill(workspace, id string) (catalogSkill, []byte, error) {
	if !validSkillID(id) || !filepath.IsLocal(id) {
		return catalogSkill{}, nil, fs.ErrInvalid
	}
	root, err := authoredSkillsRoot(workspace)
	if err != nil {
		return catalogSkill{}, nil, err
	}
	defer root.Close()
	info, err := root.Lstat(id)
	if err != nil {
		return catalogSkill{}, nil, err
	}
	if !info.IsDir() {
		return catalogSkill{}, nil, fs.ErrInvalid
	}
	dir, err := root.OpenRoot(id)
	if err != nil {
		return catalogSkill{}, nil, err
	}
	defer dir.Close()
	metadata, err := readSkillFile(dir, authoredSkillMetadata)
	if err != nil {
		return catalogSkill{}, nil, err
	}
	var fields skillFields
	if err := json.Unmarshal(metadata, &fields); err != nil {
		return catalogSkill{}, nil, fs.ErrInvalid
	}
	markdown, err := readSkillFile(dir, "SKILL.md")
	if err != nil {
		return catalogSkill{}, nil, err
	}
	text := strings.ReplaceAll(string(markdown), "\r\n", "\n")
	// The dashboard writes a frontmatter block followed by a blank line and Markdown.
	_, instructions, ok := strings.Cut(text, "\n---\n\n")
	if !strings.HasPrefix(text, "---\n") || !ok || strings.TrimSpace(instructions) == "" {
		return catalogSkill{}, nil, fs.ErrInvalid
	}
	body := strings.TrimSuffix(instructions, "\n")
	fields.Body = &body
	var payload bytes.Buffer
	enc := json.NewEncoder(&payload)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(fields); err != nil {
		return catalogSkill{}, nil, err
	}
	if len(body) > maxSkillBody || payload.Len() > maxSkillPayload {
		return catalogSkill{}, nil, fs.ErrInvalid
	}
	return catalogSkill{ID: id, skillFields: fields}, payload.Bytes(), nil
}

func readSkillFile(dir *os.Root, name string) ([]byte, error) {
	info, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	f, err := dir.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSkillPayload+1))
	if err == nil && len(data) > maxSkillPayload {
		err = fs.ErrInvalid
	}
	return data, err
}

func writeLocalSkillReadError(w http.ResponseWriter, err error) {
	if errors.Is(err, fs.ErrNotExist) {
		writeErr(w, http.StatusNotFound, "Local skill not found. Only skills created in Ghost Reaper can be posted from this list.")
		return
	}
	writeErr(w, http.StatusBadRequest, "Could not read this local skill. Check its Markdown and Ghost Reaper metadata files.")
}
