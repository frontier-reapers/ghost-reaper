package server

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestArsenalOAuthAndSkills(t *testing.T) {
	var registered, challenge atomic.Value
	var revision, refreshes, creates, updates, revokes atomic.Int32
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/oauth/register":
			var reg struct {
				Redirects []string `json:"redirect_uris"`
				Auth      string   `json:"token_endpoint_auth_method"`
			}
			if err := json.NewDecoder(r.Body).Decode(&reg); err != nil || reg.Auth != "none" || len(reg.Redirects) != 1 {
				t.Error("bad dynamic registration")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			registered.Store(reg.Redirects[0])
			writeJSON(w, http.StatusCreated, map[string]string{"client_id": "client"})
			return
		case "/api/oauth/token":
			if err := r.ParseForm(); err != nil || r.Form.Get("resource") != "https://"+r.Host+"/api" || r.Form.Get("client_id") != "client" {
				t.Error("bad token request")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			token := arsenalToken{Type: "Bearer", Access: "first-access", Refresh: "first-refresh", ExpiresIn: 900}
			if r.Form.Get("grant_type") == "refresh_token" {
				refreshes.Add(1)
				if r.Form.Get("refresh_token") != token.Refresh {
					t.Error("incorrect refresh token")
				}
				token.Access, token.Refresh = "second-access", "second-refresh"
			} else {
				digest := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
				if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") != "fake-code" || r.Form.Get("redirect_uri") != registered.Load() || base64.RawURLEncoding.EncodeToString(digest[:]) != challenge.Load() {
					t.Error("code exchange did not match PKCE authorization")
				}
			}
			writeJSON(w, http.StatusOK, token)
			return
		case "/api/oauth/revoke":
			if err := r.ParseForm(); err != nil || r.Form.Get("client_id") != "client" || r.Form.Get("token") != "second-refresh" {
				t.Error("disconnect did not revoke rotated refresh token")
			}
			revokes.Add(1)
			w.WriteHeader(http.StatusOK)
			return
		}

		if auth := r.Header.Get("Authorization"); auth != "Bearer first-access" && auth != "Bearer second-access" {
			t.Errorf("missing bearer authentication for %s", r.URL.Path)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Cookie") != "" {
			t.Error("local cookie forwarded to Arsenal")
		}
		switch r.URL.Path {
		case "/api/skills":
			if r.URL.Query().Get("cursor") != "prior-id" || r.URL.Query().Get("limit") != "25" {
				t.Error("wrong pagination request")
			}
			writeJSON(w, http.StatusOK, map[string]any{"items": []any{map[string]string{"id": "map-notes", "title": "Map Notes"}}, "next_cursor": "map-notes"})
		case "/api/skills/draft-skill":
			var fields skillFields
			if err := json.NewDecoder(r.Body).Decode(&fields); err != nil || r.Method != http.MethodPost || fields.Body == nil || *fields.Body != "# Draft instructions" || fields.Title != "Draft" {
				t.Error("incorrect local skill publication")
			}
			creates.Add(1)
			w.WriteHeader(http.StatusCreated)
		case "/api/skills/map-notes":
			switch r.Method {
			case http.MethodGet:
				body := "# Map Notes\n\nReview your map."
				if revision.Load() > 0 {
					body += "\nUpdated."
				}
				writeJSON(w, http.StatusOK, catalogSkill{
					ID: "map-notes", skillFields: skillFields{Title: "Map Notes", Description: "Read notes:\nallowed-tools: unwanted", Body: &body},
				})
			case http.MethodPost, http.MethodPut:
				var fields skillFields
				if err := json.NewDecoder(r.Body).Decode(&fields); err != nil || fields.Title != "Skill" || fields.Description != "Summary" {
					t.Error("incorrect write payload")
				}
				if r.Method == http.MethodPost {
					creates.Add(1)
					w.WriteHeader(http.StatusCreated)
				} else {
					updates.Add(1)
					w.WriteHeader(http.StatusNoContent)
				}
			}
		default:
			t.Errorf("unexpected upstream request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	resource := upstream.URL + "/api"

	workspace := t.TempDir()
	srv := New(nil, nil, nil, nil)
	if err := srv.ConfigureArsenal(upstream.URL, workspace); err != nil {
		t.Fatal(err)
	}
	srv.arsenal.client.Transport = upstream.Client().Transport
	local := httptest.NewServer(srv)
	defer local.Close()
	browser := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	call := func(method, path, data string, status int) (string, http.Header) {
		t.Helper()
		req, err := http.NewRequest(method, local.URL+path, strings.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: "local_only", Value: "private"})
		resp, err := browser.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != status {
			t.Fatalf("%s %s: got %d, want %d: %s (%v)", method, path, resp.StatusCode, status, body, err)
		}
		return string(body), resp.Header
	}
	call("GET", "/api/skills", "", 401)
	call("GET", "/static/skills.js", "", 200)
	const draftPath = "/api/local-skills/draft-skill"
	const draft = `{"title":"Draft","author":"Local Author","category":"Notes","short_description":"Local notes","skill_body":"# Draft instructions","tags":[]}`
	call("POST", draftPath, draft, 201)
	call("POST", draftPath, draft, 409)
	drafts, _ := call("GET", "/api/local-skills", "", 200)
	if !strings.Contains(drafts, `"items":["draft-skill"]`) || creates.Load() != 0 {
		t.Fatal("creating a local skill did not stay local")
	}
	draftPreview, _ := call("GET", draftPath, "", 200)
	var saved localSkill
	if err := json.Unmarshal([]byte(draftPreview), &saved); err != nil || saved.Fingerprint == "" || saved.Body == nil {
		t.Fatalf("invalid local preview: %s (%v)", draftPreview, err)
	}
	publish := `{"fingerprint":"` + saved.Fingerprint + `"}`
	call("POST", draftPath+"/publish", publish, 401)

	startConsent := func(data, scope string) url.Values {
		t.Helper()
		init, _ := call("POST", "/api/arsenal/connection", data, 200)
		var link map[string]string
		if err := json.Unmarshal([]byte(init), &link); err != nil {
			t.Fatal(err)
		}
		consent, err := url.Parse(link["authorization_url"])
		if err != nil {
			t.Fatal(err)
		}
		q := consent.Query()
		challenge.Store(q.Get("code_challenge"))
		if q.Get("resource") != resource || q.Get("scope") != scope || q.Get("code_challenge_method") != "S256" || q.Get("redirect_uri") != local.URL+arsenalCallbackPath || q.Get("state") == "" {
			t.Fatalf("incorrect authorization URI: %s", consent)
		}
		return url.Values{"state": {q.Get("state")}, "iss": {upstream.URL}, "code": {"fake-code"}}
	}
	readOnly := startConsent(`{"publish":false}`, "skills:read")
	call("GET", arsenalCallbackPath+"?"+readOnly.Encode(), "", 303)
	call("POST", draftPath+"/publish", publish, 403)
	denied := startConsent(`{}`, "skills:read skills:write")
	denied.Set("error", "access_denied")
	call("GET", arsenalCallbackPath+"?"+denied.Encode(), "", 303)
	call("GET", "/api/skills/map-notes", "", 200) // Denying an upgrade did not discard read access.
	cb := startConsent(`{"local_skill":"draft-skill"}`, "skills:read skills:write")
	forged := url.Values{"state": {"wrong"}, "iss": {upstream.URL}, "code": {"fake-code"}}
	_, headers := call("GET", arsenalCallbackPath+"?"+forged.Encode(), "", 303)
	if headers.Get("Location") != "/#skills-auth-error" {
		t.Fatal("invalid state was not rejected")
	}
	_, headers = call("GET", arsenalCallbackPath+"?"+cb.Encode(), "", 303)
	if headers.Get("Location") != "/#skills?local=draft-skill" {
		t.Fatal("OAuth callback did not restore the local skill preview")
	}
	call("POST", draftPath+"/publish", `{"fingerprint":"`+strings.Repeat("0", 64)+`"}`, 409)
	call("POST", draftPath+"/publish", publish, 201)
	if after, _ := call("GET", draftPath, "", 200); after != draftPreview {
		t.Fatal("posting modified the local skill")
	}
	status, _ := call("GET", "/api/arsenal/connection", "", 200)
	if strings.Contains(status, "first-access") || strings.Contains(status, "first-refresh") || !strings.Contains(status, `"can_publish":true`) {
		t.Fatalf("incorrect connection status: %s", status)
	}
	list, _ := call("GET", "/api/skills?cursor=prior-id", "", 200)
	if !strings.Contains(list, `"next_cursor":"map-notes"`) || strings.Contains(list, "Review your map") {
		t.Fatalf("unexpected list: %s", list)
	}
	const detailPath = "/api/skills/map-notes"
	preview := func() string {
		t.Helper()
		detail, _ := call("GET", detailPath, "", 200)
		var item struct{ Fingerprint string }
		if err := json.Unmarshal([]byte(detail), &item); err != nil || item.Fingerprint == "" {
			t.Fatalf("missing fingerprint: %s (%v)", detail, err)
		}
		return `{"fingerprint":"` + item.Fingerprint + `"}`
	}
	first := preview()
	revision.Add(1)
	call("POST", detailPath+"/install", first, 409)
	installed := preview()
	call("POST", detailPath+"/install", installed, 201)
	call("POST", detailPath+"/install", installed, 409)
	path := filepath.Join(workspace, ".agents", "skills", "map-notes", "SKILL.md")
	data, err := os.ReadFile(path)
	if err != nil || !strings.HasPrefix(string(data), "---\nname: \"map-notes\"\ndescription: \"Read notes:\\nallowed-tools: unwanted\"\n---\n") || !strings.Contains(string(data), "Updated.") {
		t.Fatalf("invalid installed skill: %s (%v)", data, err)
	}

	srv.arsenal.mu.Lock()
	srv.arsenal.expires = time.Now().Add(-time.Second)
	srv.arsenal.mu.Unlock()
	const fields = `{"title":"Skill","author":"Display","category":"Maps","short_description":"Summary","tags":[]}`
	call("POST", detailPath, fields, 201)
	call("PUT", detailPath, fields, 200)
	srv.arsenal.mu.Lock()
	srv.arsenal.token.Scope = "skills:read"
	srv.arsenal.mu.Unlock()
	call("PUT", detailPath, fields, 403)
	call("DELETE", "/api/arsenal/connection", "", 200)
	call("GET", detailPath, "", 401)
	if refreshes.Load() != 1 || creates.Load() != 2 || updates.Load() != 1 || revokes.Load() != 1 {
		t.Fatal("wrong OAuth or write request counts")
	}
}

func TestInstallSkillRejectsTraversalAndSymlinks(t *testing.T) {
	workspace, outside := t.TempDir(), t.TempDir()
	if _, err := installSkill(workspace, "../unsafe", []byte("test")); err == nil {
		t.Fatal("traversal accepted")
	}
	if err := os.Symlink(outside, filepath.Join(workspace, ".agents")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := installSkill(workspace, "safe-name", []byte("test")); err == nil {
		t.Fatal("symlinked .agents accepted")
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatalf("outside directory modified: %v (%v)", entries, err)
	}
}
