package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"ghost-reaper/internal/alerts"
	"ghost-reaper/internal/collector"
	"ghost-reaper/internal/db"
	"ghost-reaper/internal/runner"
	"ghost-reaper/internal/updater"
)

func newLocalRequest(method, target string, body io.Reader) *http.Request {
	req := httptest.NewRequest(method, "http://127.0.0.1:8787"+target, body)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Host = "127.0.0.1:8787"
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

func TestServerOverviewAndMemoryAPI(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	srv := New(store, nil, NewBroker(), runner.NewManager(t.TempDir(), t.TempDir(), nil))
	srv.SetAllowedPort(8787)
	srv.SetEVEConfig("liminality", `C:\CCP\EVE Frontier\liminality\bin64\ghostprotocol.exe`)

	// Index HTML served from embedded assets
	req := newLocalRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / expected 200, got %d", rec.Code)
	}

	// Chilli logo SVG served from embedded static assets
	req = newLocalRequest(http.MethodGet, "/static/logo.svg", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /static/logo.svg expected 200, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "image/svg+xml") {
		t.Fatalf("GET /static/logo.svg expected image/svg+xml Content-Type, got %q", ct)
	}
	if !strings.Contains(rec.Body.String(), "<svg") {
		t.Fatalf("GET /static/logo.svg expected SVG body")
	}

	// Overview
	req = newLocalRequest(http.MethodGet, "/api/overview", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/overview expected 200, got %d", rec.Code)
	}
	var ovResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &ovResp); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if ovResp["server_pid"] != float64(os.Getpid()) {
		t.Fatalf("expected server_pid %d, got %v", os.Getpid(), ovResp["server_pid"])
	}
	if ovResp["eve_server"] != "liminality" {
		t.Fatalf("expected eve_server liminality, got %v", ovResp["eve_server"])
	}
	if ovResp["cli_path"] != `C:\CCP\EVE Frontier\liminality\bin64\ghostprotocol.exe` {
		t.Fatalf("expected cli_path in overview, got %v", ovResp["cli_path"])
	}
	rawScopes, ok := ovResp["required_pair_scopes"].([]any)
	if !ok {
		t.Fatalf("expected required_pair_scopes array in overview, got %T", ovResp["required_pair_scopes"])
	}
	wantScopes := collector.RequiredPairScopes()
	if len(rawScopes) != len(wantScopes) {
		t.Fatalf("expected %d required_pair_scopes, got %d (%v)", len(wantScopes), len(rawScopes), rawScopes)
	}
	for i, want := range wantScopes {
		if rawScopes[i] != want {
			t.Fatalf("required_pair_scopes[%d] = %v, want %q", i, rawScopes[i], want)
		}
	}

	// Embedded app.js serves updated pairing badge labels
	req = newLocalRequest(http.MethodGet, "/static/app.js", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /static/app.js expected 200, got %d", rec.Code)
	}
	appJS := rec.Body.String()
	if !strings.Contains(appJS, `"TOO FEW SCOPES"`) || !strings.Contains(appJS, `"PAIRED"`) {
		t.Fatalf("expected updated pairing badge labels in /static/app.js")
	}
	if strings.Contains(appJS, "PAIRED (${pairing.program_name}") {
		t.Fatalf("unexpected legacy PAIRED (+WALLET) label in /static/app.js")
	}
	if !strings.Contains(appJS, "compareCharacterIds") || !strings.Contains(appJS, "isCharacterActive") {
		t.Fatalf("expected stable character sorting and activity detection in /static/app.js")
	}
	if !strings.Contains(appJS, "setupTopbarHeightSync") || !strings.Contains(appJS, "--topbar-height") {
		t.Fatalf("expected topbar height sync for sticky sidebar in /static/app.js")
	}

	// Embedded styles.css serves active pulsing and inactive dimmed border styles
	req = newLocalRequest(http.MethodGet, "/static/styles.css", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /static/styles.css expected 200, got %d", rec.Code)
	}
	stylesCSS := rec.Body.String()
	for _, tok := range []string{"char-border-pulse", ".char-card.active", ".char-card.inactive", "--topbar-height", "position: sticky"} {
		if !strings.Contains(stylesCSS, tok) {
			t.Fatalf("expected %q in /static/styles.css", tok)
		}
	}

	// Create memory
	body := bytes.NewBufferString(`{"title":"Threat","content":"Mycena patrol","category":"threat","tags":"combat,mycena"}`)
	req = newLocalRequest(http.MethodPost, "/api/memories", body)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/memories expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created: %v", err)
	}

	// Search memory
	req = newLocalRequest(http.MethodGet, "/api/memories?q=Mycena", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/memories expected 200, got %d", rec.Code)
	}
	var listed struct {
		Memories []map[string]any `json:"memories"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listed.Memories) != 1 {
		t.Fatalf("expected 1 memory, got %d", len(listed.Memories))
	}

	// Statistics POST + GET
	statBody := bytes.NewBufferString(`{
		"kind": "manufacturing",
		"character_id": "1000001",
		"character_name": "Pilot01",
		"item_name": "Leap Booster",
		"quantity": 2,
		"runs": 2,
		"facility_name": "Emergency Printer"
	}`)
	req = newLocalRequest(http.MethodPost, "/api/statistics", statBody)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/statistics expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	req = newLocalRequest(http.MethodGet, "/api/statistics", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/statistics expected 200, got %d", rec.Code)
	}
	var statsResp struct {
		Fleet      map[string]any   `json:"fleet"`
		Characters []map[string]any `json:"characters"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &statsResp); err != nil {
		t.Fatalf("decode stats: %v", err)
	}
	if statsResp.Fleet["items_manufactured"] != 2.0 || len(statsResp.Characters) != 1 {
		t.Fatalf("unexpected stats response: %+v", statsResp)
	}
}

func TestPromptsAndRunnerSecurityAPI(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "prompts.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	mgr := runner.NewManager(t.TempDir(), t.TempDir(), nil)
	srv := New(store, nil, NewBroker(), mgr)
	srv.SetAllowedPort(8787)

	// Seeded starter prompts present
	req := newLocalRequest(http.MethodGet, "/api/prompts", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/prompts expected 200, got %d", rec.Code)
	}
	var promptsList struct {
		Prompts []map[string]any `json:"prompts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &promptsList); err != nil {
		t.Fatalf("decode prompts: %v", err)
	}
	if len(promptsList.Prompts) < 4 {
		t.Fatalf("expected >= 4 seeded prompts, got %d", len(promptsList.Prompts))
	}

	// Create and delete custom prompt
	req = newLocalRequest(http.MethodPost, "/api/prompts", bytes.NewBufferString(`{"name":"Custom Test","prompt":"Hello {{character}}"}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/prompts expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var createdPrompt map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &createdPrompt)
	pid := int64(createdPrompt["id"].(float64))

	req = newLocalRequest(http.MethodDelete, "/api/prompts/"+strconv.FormatInt(pid, 10), nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/prompts/%d expected 200, got %d: %s", pid, rec.Code, rec.Body.String())
	}

	// Edit a built-in prompt, delete another, keep a custom prompt, then reset to defaults
	firstPromptID := int64(promptsList.Prompts[0]["id"].(float64))
	firstPromptName, _ := promptsList.Prompts[0]["name"].(string)
	firstDefaultBody, _ := promptsList.Prompts[0]["prompt"].(string)
	secondPromptID := int64(promptsList.Prompts[1]["id"].(float64))
	secondPromptName, _ := promptsList.Prompts[1]["name"].(string)

	req = newLocalRequest(http.MethodPut, "/api/prompts/"+strconv.FormatInt(firstPromptID, 10), bytes.NewBufferString(`{"prompt":"modified starter prompt"}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/prompts/%d expected 200, got %d: %s", firstPromptID, rec.Code, rec.Body.String())
	}

	req = newLocalRequest(http.MethodDelete, "/api/prompts/"+strconv.FormatInt(secondPromptID, 10), nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/prompts/%d expected 200, got %d: %s", secondPromptID, rec.Code, rec.Body.String())
	}

	req = newLocalRequest(http.MethodPost, "/api/prompts", bytes.NewBufferString(`{"name":"Kept Custom","prompt":"Custom prompt body"}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/prompts expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	// GET /api/prompts/reset is rejected (405)
	req = newLocalRequest(http.MethodGet, "/api/prompts/reset", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/prompts/reset expected 405, got %d", rec.Code)
	}

	// POST /api/prompts/reset restores defaults while keeping custom prompts
	req = newLocalRequest(http.MethodPost, "/api/prompts/reset", bytes.NewBufferString(`{}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/prompts/reset expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resetResp struct {
		Reset   bool             `json:"reset"`
		Prompts []map[string]any `json:"prompts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resetResp); err != nil {
		t.Fatalf("decode reset prompts: %v", err)
	}
	if !resetResp.Reset {
		t.Fatalf("expected reset=true in response")
	}
	byName := map[string]map[string]any{}
	for _, p := range resetResp.Prompts {
		if n, ok := p["name"].(string); ok {
			byName[n] = p
		}
	}
	if p, ok := byName[firstPromptName]; !ok || p["prompt"] != firstDefaultBody {
		t.Fatalf("expected %q restored to default, got %+v", firstPromptName, p)
	}
	if _, ok := byName[secondPromptName]; !ok {
		t.Fatalf("expected deleted starter prompt %q restored", secondPromptName)
	}
	if p, ok := byName["Kept Custom"]; !ok || p["prompt"] != "Custom prompt body" {
		t.Fatalf("expected custom prompt preserved, got %+v", p)
	}

	// GET /api/runners returns all 7 catalog entries
	req = newLocalRequest(http.MethodGet, "/api/runners", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/runners expected 200, got %d", rec.Code)
	}
	var runnersResp struct {
		Runners []runner.RunnerInfo `json:"runners"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &runnersResp); err != nil {
		t.Fatalf("decode runners: %v", err)
	}
	if len(runnersResp.Runners) != 7 {
		t.Fatalf("expected 7 runners, got %d", len(runnersResp.Runners))
	}
	seenIDs := map[string]bool{}
	for _, r := range runnersResp.Runners {
		seenIDs[r.ID] = true
	}
	if !seenIDs["opencode"] || !seenIDs["grok"] {
		t.Fatalf("expected opencode and grok in runners response: %+v", seenIDs)
	}

	// Non-loopback Origin rejected on POST /api/runs
	req = newLocalRequest(http.MethodPost, "/api/runs", bytes.NewBufferString(`{"runner_id":"agy","prompt":"hi"}`))
	req.Header.Set("Origin", "https://evil.example.com")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin POST /api/runs, got %d", rec.Code)
	}

	// Non-loopback RemoteAddr rejected on POST /api/runs
	req = newLocalRequest(http.MethodPost, "/api/runs", bytes.NewBufferString(`{"runner_id":"agy","prompt":"hi"}`))
	req.RemoteAddr = "203.0.113.10:50000"
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback RemoteAddr POST /api/runs, got %d", rec.Code)
	}

	// GET /api/runs/{id}/log returns 404 for unknown run
	req = newLocalRequest(http.MethodGet, "/api/runs/run-does-not-exist/log", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown run log, got %d", rec.Code)
	}

	// Cross-origin rejected on POST /api/runs/{id}/reply
	req = newLocalRequest(http.MethodPost, "/api/runs/run-1/reply", bytes.NewBufferString(`{"message":"Yes"}`))
	req.Header.Set("Origin", "https://evil.example.com")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin POST /api/runs/{id}/reply, got %d", rec.Code)
	}

	// Missing run on POST /api/runs/{id}/reply returns 404
	req = newLocalRequest(http.MethodPost, "/api/runs/run-missing/reply", bytes.NewBufferString(`{"message":"Yes"}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown run reply, got %d", rec.Code)
	}

	// POST /api/statistics kind=token_usage (fleet-wide without character_id)
	tokBody := bytes.NewBufferString(`{
		"kind": "token_usage",
		"run_id": "run-api-1",
		"runner_id": "agy",
		"model": "gemini-4-neon-high",
		"thinking_level": "high",
		"tokens_in": 4200,
		"tokens_out": 310,
		"tokens_cached": 1500
	}`)
	req = newLocalRequest(http.MethodPost, "/api/statistics", tokBody)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/statistics token_usage expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	req = newLocalRequest(http.MethodGet, "/api/statistics", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/statistics expected 200, got %d", rec.Code)
	}
	var stOut struct {
		Fleet      map[string]any            `json:"fleet"`
		TokenUsage map[string][]map[string]any `json:"token_usage"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &stOut)
	if stOut.Fleet["tokens_in"] != float64(4200) || stOut.Fleet["tokens_out"] != float64(310) || stOut.Fleet["tokens_cached"] != float64(1500) {
		t.Fatalf("unexpected fleet token stats from API: %+v", stOut.Fleet)
	}
	if len(stOut.TokenUsage["by_model"]) != 1 || stOut.TokenUsage["by_model"][0]["model"] != "gemini-4-neon-high" || stOut.TokenUsage["by_model"][0]["thinking_level"] != "high" {
		t.Fatalf("unexpected by_model stats from API: %+v", stOut.TokenUsage["by_model"])
	}
	if len(stOut.TokenUsage["by_thinking"]) != 1 || stOut.TokenUsage["by_thinking"][0]["thinking_level"] != "high" {
		t.Fatalf("unexpected by_thinking stats from API: %+v", stOut.TokenUsage["by_thinking"])
	}
}

func TestMCPServersAPIAndSecurity(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "mcps_api.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	srv := New(store, nil, NewBroker(), runner.NewManager(t.TempDir(), t.TempDir(), nil))
	srv.SetAllowedPort(8787)
	srv.SetEVEConfig("stillness", `C:\CCP\EVE Frontier\stillness\bin64\ghostprotocol.exe`)

	// Initially empty user MCPs, but managed eve-frontier is exposed and enabled.
	req := newLocalRequest(http.MethodGet, "/api/mcps", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/mcps expected 200, got %d", rec.Code)
	}
	var listResp struct {
		MCPs    []db.MCPServer   `json:"mcps"`
		Managed []map[string]any `json:"managed"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode empty mcps: %v", err)
	}
	if len(listResp.MCPs) != 0 {
		t.Fatalf("expected 0 mcps, got %d", len(listResp.MCPs))
	}
	if len(listResp.Managed) != 1 || listResp.Managed[0]["name"] != "eve-frontier" || listResp.Managed[0]["enabled"] != true || listResp.Managed[0]["overridden"] != false {
		t.Fatalf("expected 1 active managed eve-frontier entry, got %+v", listResp.Managed)
	}

	// Reject non-loopback Origin & RemoteAddr on POST /api/mcps
	req = newLocalRequest(http.MethodPost, "/api/mcps", bytes.NewBufferString(`{"name":"evil","transport":"stdio","command":"sh"}`))
	req.Header.Set("Origin", "https://evil.example.com")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin POST /api/mcps, got %d", rec.Code)
	}

	req = newLocalRequest(http.MethodPost, "/api/mcps", bytes.NewBufferString(`{"name":"evil","transport":"stdio","command":"sh"}`))
	req.RemoteAddr = "203.0.113.10:50000"
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback RemoteAddr POST /api/mcps, got %d", rec.Code)
	}

	// Reject invalid payload
	req = newLocalRequest(http.MethodPost, "/api/mcps", bytes.NewBufferString(`{"name":"bad","transport":"http","url":"not-a-url"}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid URL, got %d: %s", rec.Code, rec.Body.String())
	}

	// Create stdio server
	req = newLocalRequest(http.MethodPost, "/api/mcps", bytes.NewBufferString(`{
		"name": "eve-frontier",
		"transport": "stdio",
		"command": "swarm.exe",
		"args": ["--program", "Pi", "mcp"],
		"env": {"TEST": "1"},
		"description": "Game MCP"
	}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/mcps stdio expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var createdStdio db.MCPServer
	if err := json.Unmarshal(rec.Body.Bytes(), &createdStdio); err != nil {
		t.Fatalf("decode created stdio: %v", err)
	}
	if createdStdio.Env["TEST"] != db.SecretMask {
		t.Fatalf("expected POST /api/mcps to mask env secret, got %+v", createdStdio.Env)
	}

	// Create http server
	req = newLocalRequest(http.MethodPost, "/api/mcps", bytes.NewBufferString(`{
		"name": "example-intel",
		"transport": "http",
		"url": "https://mcp.example.com/api/mcp?token=topsecret",
		"headers": {"Authorization": "Bearer abc"}
	}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/mcps http expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var createdHTTP db.MCPServer
	_ = json.Unmarshal(rec.Body.Bytes(), &createdHTTP)
	if createdHTTP.Headers["Authorization"] != db.SecretMask || strings.Contains(rec.Body.String(), "Bearer abc") || strings.Contains(rec.Body.String(), "topsecret") {
		t.Fatalf("expected POST /api/mcps to mask secrets, got %s", rec.Body.String())
	}

	// GET /api/mcps must never return plaintext credentials, and managed entry reflects user override
	req = newLocalRequest(http.MethodGet, "/api/mcps", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/mcps expected 200, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "Bearer abc") || strings.Contains(rec.Body.String(), "topsecret") || strings.Contains(rec.Body.String(), `"TEST":"1"`) {
		t.Fatalf("GET /api/mcps leaked plaintext secret: %s", rec.Body.String())
	}
	var afterCreateResp struct {
		Managed []map[string]any `json:"managed"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &afterCreateResp); err != nil {
		t.Fatalf("decode mcps after create: %v", err)
	}
	if len(afterCreateResp.Managed) != 1 || afterCreateResp.Managed[0]["overridden"] != true || afterCreateResp.Managed[0]["enabled"] != false {
		t.Fatalf("expected managed eve-frontier marked overridden after user created eve-frontier, got %+v", afterCreateResp.Managed)
	}

	// PUT cross-origin rejected
	req = newLocalRequest(http.MethodPut, "/api/mcps/"+strconv.FormatInt(createdHTTP.ID, 10), bytes.NewBufferString(`{"enabled":false}`))
	req.Header.Set("Origin", "https://evil.example.com")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin PUT /api/mcps/{id}, got %d", rec.Code)
	}

	// PUT toggle enabled + edit with masked header preserves stored secret
	req = newLocalRequest(http.MethodPut, "/api/mcps/"+strconv.FormatInt(createdHTTP.ID, 10), bytes.NewBufferString(`{"enabled":false,"description":"Paused","headers":{"Authorization":"`+db.SecretMask+`"}}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/mcps/{id} expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var updatedHTTP db.MCPServer
	_ = json.Unmarshal(rec.Body.Bytes(), &updatedHTTP)
	if updatedHTTP.Enabled || updatedHTTP.Description != "Paused" || updatedHTTP.Headers["Authorization"] != db.SecretMask {
		t.Fatalf("unexpected updated HTTP MCP: %+v", updatedHTTP)
	}
	if storedHTTP, err := store.GetMCPServer(createdHTTP.ID); err != nil || storedHTTP.Headers["Authorization"] != "Bearer abc" {
		t.Fatalf("expected stored secret preserved in DB, got %+v err=%v", storedHTTP, err)
	}

	// PUT missing ID -> 404
	req = newLocalRequest(http.MethodPut, "/api/mcps/999999", bytes.NewBufferString(`{"enabled":false}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("PUT /api/mcps/999999 expected 404, got %d", rec.Code)
	}

	// DELETE cross-origin rejected
	req = newLocalRequest(http.MethodDelete, "/api/mcps/"+strconv.FormatInt(createdStdio.ID, 10), nil)
	req.Header.Set("Origin", "https://evil.example.com")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin DELETE /api/mcps/{id}, got %d", rec.Code)
	}

	// DELETE existing -> 200
	req = newLocalRequest(http.MethodDelete, "/api/mcps/"+strconv.FormatInt(createdStdio.ID, 10), nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/mcps/{id} expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// DELETE missing -> 404
	req = newLocalRequest(http.MethodDelete, "/api/mcps/999999", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("DELETE /api/mcps/999999 expected 404, got %d", rec.Code)
	}
}

func TestObjectivesAPI(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "objectives_api.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	srv := New(store, nil, NewBroker(), runner.NewManager(t.TempDir(), t.TempDir(), nil))
	srv.SetAllowedPort(8787)

	// Empty initially
	req := newLocalRequest(http.MethodGet, "/api/objectives", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/objectives expected 200, got %d", rec.Code)
	}

	// Validation error (character scope missing character_name)
	req = newLocalRequest(http.MethodPost, "/api/objectives", bytes.NewBufferString(`{"title":"Mine ore","scope":"character"}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing character_name, got %d", rec.Code)
	}

	// Create fleet objective
	req = newLocalRequest(http.MethodPost, "/api/objectives", bytes.NewBufferString(`{
		"title": "Map nearby systems",
		"description": "Sync star map intel",
		"scope": "fleet",
		"priority": "normal"
	}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/objectives fleet expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var fleetObj db.Objective
	_ = json.Unmarshal(rec.Body.Bytes(), &fleetObj)

	// Create character-specific objective
	req = newLocalRequest(http.MethodPost, "/api/objectives", bytes.NewBufferString(`{
		"title": "Mine Bitumen",
		"scope": "character",
		"character_name": "Pilot01",
		"priority": "high"
	}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/objectives character expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var charObj db.Objective
	_ = json.Unmarshal(rec.Body.Bytes(), &charObj)

	// Create another character objective (must not show in Pilot01's scoped query)
	req = newLocalRequest(http.MethodPost, "/api/objectives", bytes.NewBufferString(`{
		"title": "Other pilot task",
		"scope": "character",
		"character_name": "Pilot02",
		"priority": "critical"
	}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/objectives other character expected 201, got %d", rec.Code)
	}

	// Scoped query for Pilot01 including fleet open objectives
	req = newLocalRequest(http.MethodGet, "/api/objectives?character=Pilot01&include_fleet=1&status=open", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET scoped objectives expected 200, got %d", rec.Code)
	}
	var scopedResp struct {
		Objectives []db.Objective `json:"objectives"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &scopedResp)
	if len(scopedResp.Objectives) != 2 || scopedResp.Objectives[0].ID != charObj.ID || scopedResp.Objectives[1].ID != fleetObj.ID {
		t.Fatalf("unexpected scoped objectives: %+v", scopedResp.Objectives)
	}

	// Update status and notes
	req = newLocalRequest(http.MethodPut, "/api/objectives/"+strconv.FormatInt(charObj.ID, 10), bytes.NewBufferString(`{"status":"completed","notes":"Done"}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/objectives/{id} expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// GET single and missing 404
	req = newLocalRequest(http.MethodGet, "/api/objectives/"+strconv.FormatInt(charObj.ID, 10), nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/objectives/{id} expected 200, got %d", rec.Code)
	}

	req = newLocalRequest(http.MethodGet, "/api/objectives/999999", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/objectives/999999 expected 404, got %d", rec.Code)
	}

	// Delete existing & missing
	req = newLocalRequest(http.MethodDelete, "/api/objectives/"+strconv.FormatInt(fleetObj.ID, 10), nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/objectives/{id} expected 200, got %d", rec.Code)
	}

	req = newLocalRequest(http.MethodDelete, "/api/objectives/999999", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("DELETE /api/objectives/999999 expected 404, got %d", rec.Code)
	}
}

func TestCentralLocalBoundaryRouteMatrix(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "boundary.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	srv := New(store, nil, NewBroker(), runner.NewManager(t.TempDir(), t.TempDir(), nil))
	srv.SetAllowedPort(8787)

	readRoutes := []string{
		"/",
		"/static/logo.svg",
		"/api/overview",
		"/api/memories",
		"/api/events",
		"/api/statistics",
		"/api/runners",
		"/api/prompts",
		"/api/mcps",
		"/api/objectives",
		"/api/runs",
		"/api/runs/missing/log",
		"/api/update",
	}
	for _, route := range readRoutes {
		// DNS rebinding Host header must be rejected on all routes
		req := newLocalRequest(http.MethodGet, route, nil)
		req.Host = "evil.example.com:8787"
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("GET %s with evil Host expected 403, got %d", route, rec.Code)
		}

		// Mismatched port in Host must be rejected
		req = newLocalRequest(http.MethodGet, route, nil)
		req.Host = "127.0.0.1:9999"
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("GET %s with wrong Host port expected 403, got %d", route, rec.Code)
		}

		// Non-loopback RemoteAddr must be rejected
		req = newLocalRequest(http.MethodGet, route, nil)
		req.RemoteAddr = "198.51.100.2:4444"
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("GET %s with non-loopback RemoteAddr expected 403, got %d", route, rec.Code)
		}

		// Cross-site fetch on /api/* must be rejected
		if strings.HasPrefix(route, "/api/") {
			req = newLocalRequest(http.MethodGet, route, nil)
			req.Header.Set("Sec-Fetch-Site", "cross-site")
			rec = httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Errorf("GET %s with Sec-Fetch-Site: cross-site expected 403, got %d", route, rec.Code)
			}

			req = newLocalRequest(http.MethodGet, route, nil)
			req.Header.Set("Origin", "https://attacker.example")
			rec = httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Errorf("GET %s with cross-site Origin expected 403, got %d", route, rec.Code)
			}
		}
	}

	// Mutations across all mutable endpoints reject simple-request CSRF (text/plain) and cross-site headers
	mutations := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/poll", `{}`},
		{http.MethodPost, "/api/pair", `{}`},
		{http.MethodPost, "/api/unpair", `{}`},
		{http.MethodPost, "/api/memories", `{"title":"a","content":"b"}`},
		{http.MethodPut, "/api/memories/1", `{"title":"a"}`},
		{http.MethodDelete, "/api/memories/1", ``},
		{http.MethodPost, "/api/prompts", `{"name":"p","prompt":"hi"}`},
		{http.MethodPost, "/api/prompts/reset", `{}`},
		{http.MethodDelete, "/api/prompts/1", ``},
		{http.MethodPost, "/api/mcps", `{"name":"m","transport":"stdio","command":"echo"}`},
		{http.MethodPut, "/api/mcps/1", `{"enabled":false}`},
		{http.MethodDelete, "/api/mcps/1", ``},
		{http.MethodPost, "/api/objectives", `{"title":"o","scope":"fleet"}`},
		{http.MethodPut, "/api/objectives/1", `{"status":"paused"}`},
		{http.MethodDelete, "/api/objectives/1", ``},
		{http.MethodPost, "/api/statistics", `{"kind":"token_usage"}`},
		{http.MethodPost, "/api/runs", `{"runner_id":"agy","prompt":"hi"}`},
		{http.MethodPost, "/api/runs/1/stop", `{}`},
		{http.MethodPost, "/api/runs/1/reply", `{"message":"hi"}`},
		{http.MethodPost, "/api/update/check", `{}`},
	}
	for _, m := range mutations {
		// text/plain without X-Ghost-Reaper header must be rejected (415)
		req := newLocalRequest(m.method, m.path, bytes.NewBufferString(m.body))
		req.Header.Set("Content-Type", "text/plain")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("%s %s with text/plain expected 415, got %d", m.method, m.path, rec.Code)
		}

		// Cross-site Origin must be rejected (403)
		req = newLocalRequest(m.method, m.path, bytes.NewBufferString(m.body))
		req.Header.Set("Origin", "http://evil.local:8787")
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s with evil Origin expected 403, got %d", m.method, m.path, rec.Code)
		}
	}

	// Localhost host + matching port succeeds and sets security headers
	req := newLocalRequest(http.MethodGet, "/api/overview", nil)
	req.Host = "localhost:8787"
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/overview with localhost:8787 expected 200, got %d", rec.Code)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("expected security headers on response, got %+v", rec.Header())
	}

	// POST /api/unpair marks character disconnected when collector is attached
	col := collector.New(store, "", "ghost-reaper", 0, nil)
	srvWithCol := New(store, col, NewBroker(), runner.NewManager(t.TempDir(), t.TempDir(), nil))
	srvWithCol.SetAllowedPort(8787)
	req = newLocalRequest(http.MethodPost, "/api/unpair", bytes.NewBufferString(`{"character_id":"1000001","character_name":"Pilot01"}`))
	rec = httptest.NewRecorder()
	srvWithCol.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/unpair expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var unpairResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &unpairResp); err != nil || unpairResp["status"] != "disconnected" {
		t.Fatalf("expected disconnected status from /api/unpair, got %s (err=%v)", rec.Body.String(), err)
	}
}

func TestGalacticIntelAPI(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "intel_api.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	if err := store.UpsertSystem(map[string]any{
		"solar_system_id":   "30000001",
		"solar_system_name": "SYS|001",
		"resource_label":    "Plentiful",
	}, "Pilot01"); err != nil {
		t.Fatalf("UpsertSystem: %v", err)
	}

	srv := New(store, nil, NewBroker(), runner.NewManager(t.TempDir(), t.TempDir(), nil))
	srv.SetAllowedPort(8787)

	// Embedded index.html & app.js serve the expanded Galactic Intel controls
	req := newLocalRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "intelPaginationBar") || !strings.Contains(rec.Body.String(), "intelSafetyDialog") {
		t.Fatalf("expected Galactic Intel UI controls in index.html")
	}

	req = newLocalRequest(http.MethodGet, "/static/app.js", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "loadIntelTab") || !strings.Contains(rec.Body.String(), "/api/intel/") {
		t.Fatalf("expected Galactic Intel frontend logic in app.js")
	}

	// POST orbital, resources, npc, rift
	for _, tc := range []struct {
		path string
		body string
	}{
		{"/api/intel/orbitals", `{"solar_system_id":"30000001","orbital_id":"orb-a","orbital_name":"Ossuary Mill","orbital_kind":"Site","safety_status":"caution","safety_notes":"Guarded site"}`},
		{"/api/intel/resources", `{"solar_system_id":"30000001","orbital_id":"orb-a","orbital_name":"Ossuary Mill","resource_name":"Bitumen","resource_category":"crude","seen_by":"Pilot01"}`},
		{"/api/intel/resources", `{"solar_system_id":"30000001","orbital_id":"orb-a","orbital_name":"Ossuary Mill","resource_name":"Bloom","resource_category":"ore","seen_by":"Pilot01"}`},
		{"/api/intel/resources", `{"solar_system_id":"30000001","orbital_id":"orb-a","orbital_name":"Ossuary Mill","resource_name":"Debris","resource_category":"salvage","seen_by":"Pilot02"}`},
		{"/api/intel/npcs", `{"solar_system_id":"30000001","orbital_id":"orb-a","orbital_name":"Ossuary Mill","npc_type":"Ostler","attacked_player":true,"seen_by":"Pilot01"}`},
		{"/api/intel/rifts", `{"solar_system_id":"30000001","orbital_id":"orb-a","orbital_name":"Ossuary Mill","rift_id":"rift-1","rift_name":"Unstable Rift","destination_system_name":"SYS|002","seen_by":"Pilot01"}`},
		{"/api/intel/structures", `{"structure_id":"9223372036800000002","name":"Base Assembly","type_name":"Assembly","solar_system_id":"30000001","orbital_id":"orb-a","orbital_name":"Ossuary Mill","is_owned":true}`},
	} {
		req = newLocalRequest(http.MethodPost, tc.path, bytes.NewBufferString(tc.body))
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST %s expected 201, got %d: %s", tc.path, rec.Code, rec.Body.String())
		}
	}

	// GET /api/intel/summary
	req = newLocalRequest(http.MethodGet, "/api/intel/summary", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/intel/summary expected 200, got %d", rec.Code)
	}
	var sumResp struct {
		Counts      map[string]int   `json:"counts"`
		ActiveRifts []map[string]any `json:"active_rifts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &sumResp); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if sumResp.Counts["rifts_active"] != 1 || len(sumResp.ActiveRifts) != 1 || sumResp.Counts["resources"] != 3 {
		t.Fatalf("unexpected intel summary: %+v", sumResp)
	}

	// GET /api/intel/resources paginated & sorted
	req = newLocalRequest(http.MethodGet, "/api/intel/resources?page=1&page_size=2&sort_by=resource_name&sort_dir=asc&orbital=Ossuary", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/intel/resources expected 200, got %d", rec.Code)
	}
	var pageResp db.IntelPage
	if err := json.Unmarshal(rec.Body.Bytes(), &pageResp); err != nil {
		t.Fatalf("decode intel page: %v", err)
	}
	if pageResp.Total != 3 || pageResp.TotalPages != 2 || len(pageResp.Items) != 2 || pageResp.Items[0]["resource_name"] != "Bitumen" {
		t.Fatalf("unexpected paginated/sorted resources response: %+v", pageResp)
	}

	// PATCH rift status & safety
	riftID := strconv.FormatInt(int64(sumResp.ActiveRifts[0]["id"].(float64)), 10)
	req = newLocalRequest(http.MethodPatch, "/api/intel/rifts/"+riftID, bytes.NewBufferString(`{"status":"collapsed","safety_status":"safe","safety_notes":"Collapsed safely"}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/intel/rifts/%s expected 200, got %d: %s", riftID, rec.Code, rec.Body.String())
	}

	// GET /api/intel/safety filtered by dangerous
	req = newLocalRequest(http.MethodGet, "/api/intel/safety?safety=dangerous&entity_type=npc", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/intel/safety expected 200, got %d", rec.Code)
	}
	var safResp db.IntelPage
	_ = json.Unmarshal(rec.Body.Bytes(), &safResp)
	if safResp.Total != 1 || safResp.Items[0]["name"] != "Ostler" {
		t.Fatalf("unexpected safety filter response: %+v", safResp)
	}

	// DELETE rift item
	req = newLocalRequest(http.MethodDelete, "/api/intel/rifts/"+riftID, nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/intel/rifts/%s expected 200, got %d: %s", riftID, rec.Code, rec.Body.String())
	}
}

func TestUpdateStatusAPI(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "update_api.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	ghMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name":     "v0.2.0",
			"name":         "Ghost Reaper v0.2.0",
			"html_url":     "https://github.com/frontier-reapers/ghost-reaper/releases/tag/v0.2.0",
			"published_at": "2026-12-12T17:00:00Z",
		})
	}))
	defer ghMock.Close()

	upd := updater.New(updater.Config{
		CurrentVersion: "v0.1.0",
		APIBaseURL:     ghMock.URL,
		Enabled:        true,
	})
	srv := New(store, nil, NewBroker(), runner.NewManager(t.TempDir(), t.TempDir(), nil))
	srv.SetAllowedPort(8787)
	srv.SetVersion("v0.1.0")
	srv.SetUpdater(upd)

	// Embedded index.html includes canonical GitHub link and update UI elements
	req := newLocalRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / expected 200, got %d", rec.Code)
	}
	indexHTML := rec.Body.String()
	for _, tok := range []string{"https://github.com/frontier-reapers/ghost-reaper", "updateBanner", "checkUpdatesBtn"} {
		if !strings.Contains(indexHTML, tok) {
			t.Fatalf("expected %q in index.html", tok)
		}
	}

	// GET /api/overview includes version, repo_url, and update object
	req = newLocalRequest(http.MethodGet, "/api/overview", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/overview expected 200, got %d", rec.Code)
	}
	var ovResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &ovResp); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if ovResp["version"] != "v0.1.0" || ovResp["repo_url"] != updater.DefaultRepoURL {
		t.Fatalf("unexpected version/repo_url in overview: %+v", ovResp)
	}
	if _, ok := ovResp["update"].(map[string]any); !ok {
		t.Fatalf("expected update object in overview, got %T", ovResp["update"])
	}

	// GET /api/update initial state
	req = newLocalRequest(http.MethodGet, "/api/update", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/update expected 200, got %d", rec.Code)
	}

	// POST /api/update/check queries mock GitHub release endpoint
	req = newLocalRequest(http.MethodPost, "/api/update/check", bytes.NewBufferString(`{}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/update/check expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var st updater.Status
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode update check status: %v", err)
	}
	if !st.UpdateAvailable || st.LatestVersion != "v0.2.0" || st.IntervalHours != 4 {
		t.Fatalf("unexpected update status after check: %+v", st)
	}
}

func TestCharacterActivityAPIAndAssets(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "char_act.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	if err := store.UpsertCharacterState(map[string]any{
		"character_id":   "1000000148",
		"character_name": "Pilot01",
		"connected":      true,
		"system":         map[string]any{"solar_system_id": 30000001, "solar_system_name": "SYS|001"},
	}); err != nil {
		t.Fatalf("UpsertCharacterState: %v", err)
	}

	srv := New(store, nil, NewBroker(), runner.NewManager(t.TempDir(), t.TempDir(), nil))
	srv.SetAllowedPort(8787)

	// Embedded assets expose prominent rider activity UI & dialog
	req := newLocalRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / expected 200, got %d", rec.Code)
	}
	for _, tok := range []string{"riderActivityDialog", "charactersActivitySummary"} {
		if !strings.Contains(rec.Body.String(), tok) {
			t.Fatalf("expected %q in index.html", tok)
		}
	}

	req = newLocalRequest(http.MethodGet, "/static/app.js", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "resolveCharacterActivity") {
		t.Fatalf("expected resolveCharacterActivity in /static/app.js")
	}

	req = newLocalRequest(http.MethodGet, "/static/styles.css", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), ".char-activity") {
		t.Fatalf("expected .char-activity in /static/styles.css")
	}

	// Cross-origin rejected
	req = newLocalRequest(http.MethodPut, "/api/characters/Pilot01/activity", bytes.NewBufferString(`{"status":"working","text":"Mining"}`))
	req.Header.Set("Origin", "https://evil.example.com")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin PUT, got %d", rec.Code)
	}

	// Missing character returns 404
	req = newLocalRequest(http.MethodPut, "/api/characters/UnknownPilot/activity", bytes.NewBufferString(`{"status":"working","text":"Mining"}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown character, got %d", rec.Code)
	}

	// Empty working text returns 400
	req = newLocalRequest(http.MethodPut, "/api/characters/Pilot01/activity", bytes.NewBufferString(`{"status":"working","text":""}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty working text, got %d", rec.Code)
	}

	// PUT by character name sets working activity
	req = newLocalRequest(http.MethodPut, "/api/characters/Pilot01/activity", bytes.NewBufferString(`{"status":"working","text":"Mining for Bitumen to build a Doblidoo","source":"agent"}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT activity expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// Overview includes activity_* fields
	req = newLocalRequest(http.MethodGet, "/api/overview", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/overview expected 200, got %d", rec.Code)
	}
	var ov struct {
		Characters []map[string]any `json:"characters"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ov); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if len(ov.Characters) != 1 || ov.Characters[0]["activity_status"] != "working" || ov.Characters[0]["activity_text"] != "Mining for Bitumen to build a Doblidoo" || ov.Characters[0]["activity_source"] != "agent" {
		t.Fatalf("unexpected character activity in overview: %+v", ov.Characters)
	}

	// DELETE clears activity back to auto-detect
	req = newLocalRequest(http.MethodDelete, "/api/characters/1000000148/activity", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE activity expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var cleared map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &cleared)
	if cleared["activity_status"] != "" || cleared["activity_text"] != "" {
		t.Fatalf("expected cleared activity, got %+v", cleared)
	}
}

func TestBrokerCloseIdempotentAndWakesSubscribers(t *testing.T) {
	b := NewBroker()
	sub1 := b.Subscribe()
	sub2 := b.Subscribe()

	b.Close()

	if _, ok := <-sub1; ok {
		t.Fatal("expected sub1 to be closed after Broker.Close()")
	}
	if _, ok := <-sub2; ok {
		t.Fatal("expected sub2 to be closed after Broker.Close()")
	}

	// Idempotent Close, post-Close Unsubscribe, and Publish must not panic.
	b.Close()
	b.Unsubscribe(sub1)
	b.Publish(map[string]any{"type": "noop"})

	// Subscribe after Close returns an already-closed channel.
	subAfter := b.Subscribe()
	if _, ok := <-subAfter; ok {
		t.Fatal("expected Subscribe after Close to return a closed channel")
	}
}

func TestParseRunStreamAfterSeqUsesMaxOfQueryAndLastEventID(t *testing.T) {
	cases := []struct {
		name        string
		url         string
		lastEventID string
		want        int64
	}{
		{name: "default_zero", url: "/api/runs/r1/stream", want: 0},
		{name: "query_only", url: "/api/runs/r1/stream?after=7", want: 7},
		{name: "last_event_id_overrides_zero_query", url: "/api/runs/r1/stream?after=0", lastEventID: "12", want: 12},
		{name: "last_event_id_overrides_older_query", url: "/api/runs/r1/stream?after=5", lastEventID: "15", want: 15},
		{name: "newer_query_kept_over_older_header", url: "/api/runs/r1/stream?after=20", lastEventID: "9", want: 20},
		{name: "invalid_header_ignored", url: "/api/runs/r1/stream?after=4", lastEventID: "not-a-num", want: 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.url, nil)
			if tc.lastEventID != "" {
				req.Header.Set("Last-Event-ID", tc.lastEventID)
			}
			if got := parseRunStreamAfterSeq(req); got != tc.want {
				t.Fatalf("parseRunStreamAfterSeq(%q, Last-Event-ID=%q) = %d, want %d", tc.url, tc.lastEventID, got, tc.want)
			}
		})
	}
}

func TestAlertsEndpointsAndOverview(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "alerts-api.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	eng := alerts.NewEngine(alerts.EngineConfig{DB: store})
	eng.HandleSnapshot("101", "Pilot01", map[string]any{
		"character_id":   "101",
		"character_name": "Pilot01",
		"ship":           map[string]any{"in_space": true},
		"vitals":         map[string]any{"hull_hp": 2100.0, "hull_damage": 0.0, "fuel": 400.0, "fuel_capacity": 500.0},
		"temperature":    map[string]any{"external": 540.0, "internal": 510.0, "overheat_at": 500.0},
		"shell":          map[string]any{"condition": "Nominal", "vitality": 100, "effects": []any{}},
		"modules": map[string]any{
			"ship_powered": true,
			"modules":      []any{map[string]any{"module_id": "2", "type_name": "Needle", "online": true, "charge_quantity": 1.0}},
		},
		"ships": map[string]any{
			"ships": []any{map[string]any{"ball_id": "9", "type_name": "Mycena", "npc": true, "targeting_me": true, "distance": 9000.0}},
		},
	})

	srv := New(store, nil, NewBroker(), runner.NewManager(t.TempDir(), t.TempDir(), nil))
	srv.SetAllowedPort(8787)
	srv.SetAlerts(eng)

	// Overview includes alerts & alerts_summary
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/api/overview", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/overview expected 200, got %d", rec.Code)
	}
	var ov map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &ov); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if sum, ok := ov["alerts_summary"].(map[string]any); !ok || sum["total_alerts"] != float64(2) || sum["highest_tier"] != "red" {
		t.Fatalf("unexpected overview alerts_summary: %+v", ov["alerts_summary"])
	}

	// GET /api/alerts
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/api/alerts", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/alerts expected 200, got %d", rec.Code)
	}

	// GET /api/characters/Pilot01/alerts
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/api/characters/Pilot01/alerts", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/characters/Pilot01/alerts expected 200, got %d", rec.Code)
	}

	// POST /api/characters/Pilot01/alerts/ack
	ackBody := bytes.NewBufferString(`{"hazard":"heat","ttl_seconds":120,"by":"agent","note":"cooling"}`)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodPost, "/api/characters/Pilot01/alerts/ack", ackBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST ack expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	var ackResp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &ackResp)
	if acks, ok := ackResp["acks"].([]any); !ok || len(acks) != 1 {
		t.Fatalf("expected 1 ack in response, got %+v", ackResp["acks"])
	}

	// POST /api/characters/Pilot01/alerts/release
	relBody := bytes.NewBufferString(`{"hazard":"heat"}`)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodPost, "/api/characters/Pilot01/alerts/release", relBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST release expected 200, got %d", rec.Code)
	}

	// PUT /api/characters/Pilot01/alerts/settings
	setBody := bytes.NewBufferString(`{"auto_steer":false}`)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodPut, "/api/characters/Pilot01/alerts/settings", setBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT settings expected 200, got %d", rec.Code)
	}
	var setResp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &setResp)
	if setResp["auto_steer"] != false {
		t.Fatalf("expected auto_steer=false, got %+v", setResp["auto_steer"])
	}

	// Embedded dashboard static assets expose alert UX components
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/static/app.js", nil))
	appJS := rec.Body.String()
	for _, marker := range []string{"makeAlertIconSvg", "renderFleetAlerts", "stream-alert-steer", "alerts_update", "char-reflex-note"} {
		if !strings.Contains(appJS, marker) {
			t.Fatalf("expected %q in embedded /static/app.js", marker)
		}
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/static/styles.css", nil))
	css := rec.Body.String()
	for _, marker := range []string{".alert-yellow", ".alert-red", ".alert-black", ".stream-alert-steer", ".char-reflex-note", ".char-name-row", ".char-sync-tag"} {
		if !strings.Contains(css, marker) {
			t.Fatalf("expected %q in embedded /static/styles.css", marker)
		}
	}
}

func TestSyncFrequencyOverviewAndStatisticsAPI(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "sync-api.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	if err := store.UpsertCharacterState(map[string]any{
		"character_id":   "1000000148",
		"character_name": "Pilot01",
		"connected":      true,
		"sync": map[string]any{
			"hz":              10.0,
			"sample_hz":       10.0,
			"avg_rtt_ms":      100.0,
			"requests_ok":     10,
			"requests_failed": 0,
			"duration_ms":     1000.0,
			"transport":       "mcp",
		},
	}); err != nil {
		t.Fatalf("UpsertCharacterState: %v", err)
	}

	srv := New(store, nil, NewBroker(), runner.NewManager(t.TempDir(), t.TempDir(), nil))
	srv.SetAllowedPort(8787)

	// GET /api/overview exposes sync_hz and state.sync
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/api/overview", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/overview expected 200, got %d", rec.Code)
	}
	var ov struct {
		Characters []map[string]any `json:"characters"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ov); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if len(ov.Characters) != 1 || ov.Characters[0]["sync_hz"] != 10.0 {
		t.Fatalf("expected sync_hz=10.0 on overview character, got %+v", ov.Characters)
	}
	stateMap, _ := ov.Characters[0]["state"].(map[string]any)
	if syncState, ok := stateMap["sync"].(map[string]any); !ok || syncState["hz"] != 10.0 {
		t.Fatalf("expected state.sync.hz=10.0, got %+v", stateMap["sync"])
	}

	// POST /api/statistics kind=sync_sample
	syncBody := bytes.NewBufferString(`{
		"kind": "sync_sample",
		"character_id": "1000000148",
		"character_name": "Pilot01",
		"transport": "mcp",
		"requests_ok": 10,
		"requests_failed": 0,
		"duration_ms": 1000.0,
		"sample_hz": 10.0,
		"hz": 10.0,
		"sampled_at": "2026-12-15T18:00:00Z"
	}`)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodPost, "/api/statistics", syncBody))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/statistics sync_sample expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/api/statistics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/statistics expected 200, got %d", rec.Code)
	}
	var stResp struct {
		Fleet         map[string]any   `json:"fleet"`
		Characters    []map[string]any `json:"characters"`
		SyncFrequency map[string]any   `json:"sync_frequency"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &stResp); err != nil {
		t.Fatalf("decode statistics: %v", err)
	}
	if stResp.Fleet["sync_avg_hz"] != 10.0 || stResp.Fleet["sync_avg_rtt_ms"] != 100.0 {
		t.Fatalf("unexpected fleet sync statistics: %+v", stResp.Fleet)
	}
	if len(stResp.Characters) != 1 || stResp.Characters[0]["sync_avg_hz"] != 10.0 {
		t.Fatalf("unexpected character sync statistics: %+v", stResp.Characters)
	}
	if buckets, ok := stResp.SyncFrequency["recent_buckets"].([]any); !ok || len(buckets) != 1 {
		t.Fatalf("expected 1 sync bucket, got %+v", stResp.SyncFrequency)
	}

	// Embedded app.js includes fmtHz and char-sync-tag markers
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/static/app.js", nil))
	appJS := rec.Body.String()
	for _, marker := range []string{"fmtHz", "char-sync-tag", "SYNC FREQ", "Sync Frequency (1m Buckets)", "/api/collector/rearm", "RE-ARM COLLECTOR"} {
		if !strings.Contains(appJS, marker) {
			t.Fatalf("expected %q in embedded /static/app.js", marker)
		}
	}
}

func TestCollectorRearmEndpoint(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "rearm.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	// Without collector
	srvNoCol := New(store, nil, NewBroker(), runner.NewManager(t.TempDir(), t.TempDir(), nil))
	srvNoCol.SetAllowedPort(8787)

	rec := httptest.NewRecorder()
	srvNoCol.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/api/collector/rearm", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/collector/rearm expected 405, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	srvNoCol.ServeHTTP(rec, newLocalRequest(http.MethodPost, "/api/collector/rearm", bytes.NewBufferString("{}")))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/collector/rearm (nil collector) expected 200, got %d", rec.Code)
	}
	var disabledResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &disabledResp); err != nil {
		t.Fatalf("decode disabled rearm response: %v", err)
	}
	if disabledResp["ok"] != false || disabledResp["error"] != "collector disabled" {
		t.Fatalf("unexpected disabled rearm response: %+v", disabledResp)
	}

	// With real collector pointing at nonexistent CLI (disable live OS process discovery in unit test)
	col := collector.New(store, filepath.Join(t.TempDir(), "missing-ghostprotocol.exe"), "ghost-reaper", time.Second, nil)
	col.SetProcChecker(nil)
	col.SetBackoffConfig(1, time.Second, time.Second)
	_ = col.PollOnce()
	if st := col.Status(); st["circuit_open"] != true {
		t.Fatalf("expected circuit_open=true after failing poll, got %+v", st)
	}

	srv := New(store, col, NewBroker(), runner.NewManager(t.TempDir(), t.TempDir(), nil))
	srv.SetAllowedPort(8787)

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodPost, "/api/collector/rearm", bytes.NewBufferString("{}")))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/collector/rearm expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var rearmResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &rearmResp); err != nil {
		t.Fatalf("decode rearm response: %v", err)
	}
	if rearmResp["ok"] != true {
		t.Fatalf("expected ok=true in rearm response, got %+v", rearmResp)
	}
	if _, ok := rearmResp["collector"].(map[string]any); !ok {
		t.Fatalf("expected collector status map in rearm response, got %+v", rearmResp)
	}
}

func TestHandleRunsRejectsWorkingDirOutsideWorkspace(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "runs.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	workspace := filepath.Join(t.TempDir(), "workspace")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", workspace, err)
	}
	srv := New(store, nil, NewBroker(), runner.NewManager(workspace, "", nil))
	srv.SetAllowedPort(8787)

	req := newLocalRequest(http.MethodPost, "/api/runs", bytes.NewBufferString(`{"runner_id":"agy","prompt":"hi","working_dir":"../outside"}`))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for outside working_dir, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "working_dir") {
		t.Fatalf("expected error response to mention working_dir, got %s", rec.Body.String())
	}
}

func TestEmbeddedDashboardPipSupport(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "pip.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	srv := New(store, nil, NewBroker(), runner.NewManager(t.TempDir(), t.TempDir(), nil))
	srv.SetAllowedPort(8787)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "fleetPipBtn") {
		t.Fatalf("expected fleetPipBtn in index.html")
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/static/app.js", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /static/app.js expected 200, got %d", rec.Code)
	}
	appJS := rec.Body.String()
	for _, marker := range []string{
		"documentPictureInPicture",
		"openPipWindow",
		"buildCharacterCard",
		"renderPipWindow",
		"toggleCharacterPip",
	} {
		if !strings.Contains(appJS, marker) {
			t.Fatalf("expected %q in embedded /static/app.js", marker)
		}
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/static/styles.css", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /static/styles.css expected 200, got %d", rec.Code)
	}
	stylesCSS := rec.Body.String()
	for _, marker := range []string{".pip-body", ".pip-bar", ".char-pip-btn", ".pip-compact"} {
		if !strings.Contains(stylesCSS, marker) {
			t.Fatalf("expected %q in embedded /static/styles.css", marker)
		}
	}
}
