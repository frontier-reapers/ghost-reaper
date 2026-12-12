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

	"ghost-reaper/internal/collector"
	"ghost-reaper/internal/db"
	"ghost-reaper/internal/runner"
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

	// Initially empty
	req := newLocalRequest(http.MethodGet, "/api/mcps", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/mcps expected 200, got %d", rec.Code)
	}
	var listResp struct {
		MCPs []db.MCPServer `json:"mcps"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode empty mcps: %v", err)
	}
	if len(listResp.MCPs) != 0 {
		t.Fatalf("expected 0 mcps, got %d", len(listResp.MCPs))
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

	// GET /api/mcps must never return plaintext credentials
	req = newLocalRequest(http.MethodGet, "/api/mcps", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/mcps expected 200, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "Bearer abc") || strings.Contains(rec.Body.String(), "topsecret") || strings.Contains(rec.Body.String(), `"TEST":"1"`) {
		t.Fatalf("GET /api/mcps leaked plaintext secret: %s", rec.Body.String())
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
