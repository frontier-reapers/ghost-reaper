// Package server serves the embedded dashboard UI and JSON/SSE API.
package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"ghost-reaper/dashboard"
	"ghost-reaper/internal/alerts"
	"ghost-reaper/internal/collector"
	"ghost-reaper/internal/db"
	"ghost-reaper/internal/runner"
	"ghost-reaper/internal/updater"
)

const maxBodyBytes = 262_144 // 256 KiB

// Broker fans out live SSE events to connected dashboard tabs.
type Broker struct {
	mu     sync.Mutex
	subs   map[chan map[string]any]struct{}
	closed bool
}

func NewBroker() *Broker {
	return &Broker{subs: map[chan map[string]any]struct{}{}}
}

func (b *Broker) Subscribe() chan map[string]any {
	ch := make(chan map[string]any, 32)
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		close(ch)
		return ch
	}
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch
}

func (b *Broker) Unsubscribe(ch chan map[string]any) {
	b.mu.Lock()
	if _, ok := b.subs[ch]; ok {
		delete(b.subs, ch)
		close(ch)
	}
	b.mu.Unlock()
}

// Close terminates all active SSE subscriber channels so streaming HTTP handlers exit promptly on shutdown.
func (b *Broker) Close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	for ch := range b.subs {
		delete(b.subs, ch)
		close(ch)
	}
	b.mu.Unlock()
}

func (b *Broker) Publish(evt map[string]any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	for ch := range b.subs {
		select {
		case ch <- evt:
		default:
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- evt:
			default:
			}
		}
	}
}

type Server struct {
	DB              *db.MemoryDB
	Collector       *collector.Collector
	Broker          *Broker
	Runners         *runner.Manager
	Alerts          *alerts.Engine
	mux             *http.ServeMux
	allowedPort     int
	metaMu          sync.RWMutex
	version         string
	updater         *updater.Updater
	eveServer       string
	cliPath         string
	eveProgram      string
	eveCLIReady     bool
	localBaseURL    string
	arsenal         *arsenalConnection
	skillsWorkspace string
}

func New(store *db.MemoryDB, col *collector.Collector, broker *Broker, runners *runner.Manager) *Server {
	s := &Server{
		DB:        store,
		Collector: col,
		Broker:    broker,
		Runners:   runners,
		mux:       http.NewServeMux(),
		version:   "dev",
	}
	s.routes()
	return s
}

// SetAlerts attaches the imperative alert engine to the HTTP server.
func (s *Server) SetAlerts(a *alerts.Engine) {
	s.metaMu.Lock()
	s.Alerts = a
	s.metaMu.Unlock()
}

func (s *Server) currentAlerts() *alerts.Engine {
	s.metaMu.RLock()
	a := s.Alerts
	s.metaMu.RUnlock()
	return a
}

// SetVersion configures the running Ghost Reaper build version exposed by /api/overview and /api/update.
func (s *Server) SetVersion(v string) {
	clean := strings.TrimSpace(v)
	if clean == "" {
		clean = "dev"
	}
	s.metaMu.Lock()
	s.version = clean
	s.metaMu.Unlock()
}

// SetUpdater attaches a periodic GitHub release update checker to the server.
func (s *Server) SetUpdater(u *updater.Updater) {
	s.metaMu.Lock()
	s.updater = u
	s.metaMu.Unlock()
}

// SetEVEConfig records the active EVE Frontier server and resolved CLI path exposed on /api/overview.
func (s *Server) SetEVEConfig(eveServer, cliPath string) {
	s.metaMu.Lock()
	s.eveServer = strings.ToLower(strings.TrimSpace(eveServer))
	s.cliPath = strings.TrimSpace(cliPath)
	s.eveCLIReady = s.cliPath != ""
	s.metaMu.Unlock()
}

// SetEVEProgram records the active Ghost Protocol program override and whether the CLI binary is available.
func (s *Server) SetEVEProgram(program string, cliReady bool) {
	s.metaMu.Lock()
	s.eveProgram = strings.TrimSpace(program)
	s.eveCLIReady = cliReady
	s.metaMu.Unlock()
}

// SetListenAddr records the loopback base URL where this server accepts local proxy traffic.
func (s *Server) SetListenAddr(addr string) {
	trimmed := strings.TrimSpace(addr)
	s.metaMu.Lock()
	if trimmed == "" {
		s.localBaseURL = ""
	} else {
		s.localBaseURL = "http://" + trimmed
	}
	s.metaMu.Unlock()
}

func (s *Server) managedMCPServers(userList []db.MCPServer) []map[string]any {
	s.metaMu.RLock()
	eveSrv := s.eveServer
	cliPath := s.cliPath
	eveProg := s.eveProgram
	cliReady := s.eveCLIReady
	s.metaMu.RUnlock()

	managedList := []map[string]any{}

	if cliReady && cliPath != "" {
		overridden := false
		for _, u := range userList {
			if strings.EqualFold(strings.TrimSpace(u.Name), runner.ManagedEVEMCPName) {
				overridden = true
				break
			}
		}

		prog := ""
		if s.Collector != nil {
			prog = s.Collector.ProgramForCharacter("")
		} else {
			prog = collector.ResolveProgramForCharacter(s.DB, eveProg, "")
		}

		if managed, ok := runner.BuildManagedEVEMCPServer(cliPath, prog, eveSrv, ""); ok {
			managedList = append(managedList, map[string]any{
				"name":        managed.Name,
				"transport":   managed.Transport,
				"command":     managed.Command,
				"args":        managed.Args,
				"description": managed.Description,
				"program":     prog,
				"managed":     true,
				"overridden":  overridden,
				"enabled":     !overridden,
			})
		}
	}

	if s.arsenal != nil {
		if connected, canWrite, scopes, origin, endpoint := s.arsenal.mcpStatus(); connected {
			overridden := false
			for _, u := range userList {
				if strings.EqualFold(strings.TrimSpace(u.Name), runner.ManagedArsenalMCPName) {
					overridden = true
					break
				}
			}
			managedList = append(managedList, map[string]any{
				"name":        runner.ManagedArsenalMCPName,
				"transport":   "http",
				"url":         endpoint,
				"origin":      origin,
				"scopes":      scopes,
				"can_write":   canWrite,
				"description": "Ghost Reaper managed Reapers Arsenal MCP (OAuth with automatic token refresh)",
				"managed":     true,
				"overridden":  overridden,
				"enabled":     !overridden,
			})
		}
	}

	return managedList
}

func (s *Server) eveConfig() (string, string) {
	s.metaMu.RLock()
	defer s.metaMu.RUnlock()
	return s.eveServer, s.cliPath
}

func (s *Server) versionOrDefault() string {
	s.metaMu.RLock()
	v := s.version
	s.metaMu.RUnlock()
	if strings.TrimSpace(v) == "" {
		return "dev"
	}
	return v
}

func (s *Server) currentUpdater() *updater.Updater {
	s.metaMu.RLock()
	u := s.updater
	s.metaMu.RUnlock()
	return u
}

func (s *Server) updateStatus() updater.Status {
	if u := s.currentUpdater(); u != nil {
		return u.Status()
	}
	return updater.Status{
		CurrentVersion: s.versionOrDefault(),
		RepoURL:        updater.DefaultRepoURL,
		ReleaseURL:     updater.DefaultReleasesURL,
		IntervalHours:  int(updater.DefaultCheckInterval / time.Hour),
		Enabled:        false,
	}
}

// SetAllowedPort restricts Host and Origin header validation to the bound TCP port.
func (s *Server) SetAllowedPort(port int) {
	s.allowedPort = port
}

func isLoopbackHostname(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(host), "["), "]"))
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func splitHostOptionalPort(hostport string) (string, string, error) {
	trimmed := strings.TrimSpace(hostport)
	if trimmed == "" {
		return "", "", fmt.Errorf("missing Host header")
	}
	if strings.HasPrefix(trimmed, "[") {
		if strings.HasSuffix(trimmed, "]") {
			return strings.TrimSuffix(strings.TrimPrefix(trimmed, "["), "]"), "", nil
		}
		h, p, err := net.SplitHostPort(trimmed)
		if err != nil {
			return "", "", fmt.Errorf("invalid Host header")
		}
		return h, p, nil
	}
	if strings.Contains(trimmed, ":") {
		h, p, err := net.SplitHostPort(trimmed)
		if err != nil {
			return "", "", fmt.Errorf("invalid Host header")
		}
		return h, p, nil
	}
	return trimmed, "", nil
}

func (s *Server) enforceLocalBoundary(r *http.Request) (int, error) {
	if r.RemoteAddr != "" {
		host := r.RemoteAddr
		if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
			host = h
		}
		ip := net.ParseIP(strings.Trim(host, "[]"))
		if ip == nil || !ip.IsLoopback() {
			return http.StatusForbidden, fmt.Errorf("access restricted to loopback clients")
		}
	}

	hostName, hostPort, err := splitHostOptionalPort(r.Host)
	if err != nil {
		return http.StatusForbidden, err
	}
	if !isLoopbackHostname(hostName) {
		return http.StatusForbidden, fmt.Errorf("non-loopback Host rejected: %s", hostName)
	}
	if s.allowedPort > 0 {
		if hostPort != strconv.Itoa(s.allowedPort) {
			return http.StatusForbidden, fmt.Errorf("unexpected Host port")
		}
	}

	if strings.HasPrefix(r.URL.Path, "/api/") {
		if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs == "cross-site" {
			return http.StatusForbidden, fmt.Errorf("cross-site API request rejected")
		}
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
				return http.StatusForbidden, fmt.Errorf("invalid Origin header")
			}
			if !isLoopbackHostname(u.Hostname()) {
				return http.StatusForbidden, fmt.Errorf("non-loopback Origin rejected: %s", u.Hostname())
			}
			if s.allowedPort > 0 && u.Port() != strconv.Itoa(s.allowedPort) {
				return http.StatusForbidden, fmt.Errorf("unexpected Origin port")
			}
		}

		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			hasCustomHeader := strings.TrimSpace(r.Header.Get("X-Ghost-Reaper")) == "1"
			hasJSONContentType := false
			if ct := strings.TrimSpace(r.Header.Get("Content-Type")); ct != "" {
				if mt, _, err := mime.ParseMediaType(ct); err == nil && strings.EqualFold(mt, "application/json") {
					hasJSONContentType = true
				}
			}
			if !hasCustomHeader && !hasJSONContentType {
				return http.StatusUnsupportedMediaType, fmt.Errorf("API mutations require Content-Type: application/json or X-Ghost-Reaper header")
			}
		}
	}

	return 0, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if status, err := s.enforceLocalBoundary(r); err != nil {
		writeErr(w, status, err.Error())
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	staticSub, err := fs.Sub(dashboard.StaticFS, "static")
	if err != nil {
		panic(err)
	}
	fileServer := http.FileServer(http.FS(staticSub))

	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/index.html" {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		data, err := fs.ReadFile(staticSub, "index.html")
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "missing index.html")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(data)
	})

	s.mux.HandleFunc("/static/", func(w http.ResponseWriter, r *http.Request) {
		cleaned := path.Clean("/" + strings.TrimPrefix(r.URL.Path, "/static/"))
		if strings.Contains(cleaned, "..") {
			writeErr(w, http.StatusForbidden, "forbidden")
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = cleaned
		w.Header().Set("Cache-Control", "no-cache")
		fileServer.ServeHTTP(w, r2)
	})

	s.mux.HandleFunc("/api/overview", s.handleOverview)
	s.mux.HandleFunc("/api/alerts", s.handleAlerts)
	s.mux.HandleFunc("/api/characters/", s.handleCharacterByID)
	s.mux.HandleFunc("/api/intel/summary", s.handleIntelSummary)
	s.mux.HandleFunc("/api/intel/", s.handleIntel)
	s.mux.HandleFunc("/api/poll", s.handlePoll)
	s.mux.HandleFunc("/api/collector/rearm", s.handleCollectorRearm)
	s.mux.HandleFunc("/api/radar/scan", s.handleRadarScan)
	s.mux.HandleFunc("/api/radar/highlight", s.handleRadarHighlight)
	s.mux.HandleFunc("/api/radar/clear", s.handleRadarClear)
	s.mux.HandleFunc("/api/pair", s.handlePair)
	s.mux.HandleFunc("/api/unpair", s.handleUnpair)
	s.mux.HandleFunc("/api/stream", s.handleStream)
	s.mux.HandleFunc("/api/memories", s.handleMemories)
	s.mux.HandleFunc("/api/memories/", s.handleMemoryByID)
	s.mux.HandleFunc("/api/events", s.handleEvents)
	s.mux.HandleFunc("/api/statistics", s.handleStatistics)
	s.mux.HandleFunc("/api/runners", s.handleRunners)
	s.mux.HandleFunc("/api/prompts", s.handlePrompts)
	s.mux.HandleFunc("/api/prompts/reset", s.handleResetPrompts)
	s.mux.HandleFunc("/api/prompts/", s.handlePromptByID)
	s.mux.HandleFunc("/api/mcps", s.handleMCPs)
	s.mux.HandleFunc("/api/mcps/", s.handleMCPByID)
	s.mux.HandleFunc("/api/arsenal/connection", s.handleArsenalConnection)
	s.mux.HandleFunc("/api/arsenal/mcp/connection", s.handleArsenalMCPConnection)
	s.mux.HandleFunc(arsenalMCPProxyPath, s.handleArsenalMCPProxy)
	s.mux.HandleFunc("GET "+arsenalCallbackPath, s.handleArsenalCallback)
	s.mux.HandleFunc("GET /api/skills", s.handleSkillList)
	for _, method := range []string{"GET", "POST", "PUT"} {
		s.mux.HandleFunc(method+" /api/skills/{id}", s.handleSkill)
	}
	s.mux.HandleFunc("POST /api/skills/{id}/install", s.handleSkillInstall)
	s.mux.HandleFunc("GET /api/local-skills", s.handleLocalSkillList)
	s.mux.HandleFunc("GET /api/local-skills/{id}", s.handleLocalSkill)
	s.mux.HandleFunc("POST /api/local-skills/{id}", s.handleLocalSkill)
	s.mux.HandleFunc("POST /api/local-skills/{id}/publish", s.handleLocalSkillPublish)
	s.mux.HandleFunc("/api/objectives", s.handleObjectives)
	s.mux.HandleFunc("/api/objectives/", s.handleObjectiveByID)
	s.mux.HandleFunc("/api/runs", s.handleRuns)
	s.mux.HandleFunc("/api/runs/", s.handleRunByID)
	s.mux.HandleFunc("/api/update", s.handleUpdate)
	s.mux.HandleFunc("/api/update/check", s.handleUpdateCheck)
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func readJSONBody(r *http.Request) (map[string]any, error) {
	limited := io.LimitReader(r.Body, maxBodyBytes+1)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	if len(raw) > maxBodyBytes {
		return nil, fmt.Errorf("request body too large (max %d bytes)", maxBodyBytes)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return map[string]any{}, nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("invalid JSON request body")
	}
	return out, nil
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	ov, err := s.DB.GetOverview()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.Collector != nil {
		ov["collector"] = s.Collector.Status()
	} else {
		ov["collector"] = map[string]any{"running": false}
	}
	if eveSrv, cliPath := s.eveConfig(); eveSrv != "" || cliPath != "" {
		if eveSrv != "" {
			ov["eve_server"] = eveSrv
		}
		if cliPath != "" {
			ov["cli_path"] = cliPath
		}
	}
	ov["server_pid"] = os.Getpid()
	ov["version"] = s.versionOrDefault()
	ov["repo_url"] = updater.DefaultRepoURL
	ov["update"] = s.updateStatus()
	ov["memory_categories"] = sortedKeys(db.ValidCategories)
	ov["memory_confidences"] = sortedKeys(db.ValidConfidence)
	ov["required_pair_scopes"] = collector.RequiredPairScopes()
	if eng := s.currentAlerts(); eng != nil {
		ov["alerts"] = eng.ListStates()
		ov["alerts_summary"] = eng.Summary()
	} else {
		ov["alerts"] = map[string]any{}
		ov["alerts_summary"] = alerts.FleetAlertSummary{}
	}
	writeJSON(w, http.StatusOK, ov)
}

func (s *Server) handleAlerts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	eng := s.currentAlerts()
	if eng == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"alerts":  map[string]any{},
			"summary": alerts.FleetAlertSummary{},
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"alerts":  eng.ListStates(),
		"summary": eng.Summary(),
	})
}

func (s *Server) handleCharacterAlerts(w http.ResponseWriter, r *http.Request, identifier string, sub []string) {
	eng := s.currentAlerts()
	if eng == nil {
		writeErr(w, http.StatusServiceUnavailable, "alert engine unavailable")
		return
	}
	if _, ok := eng.GetState(identifier); !ok {
		// Seed from DB characters list if known in SQLite.
		if ov, err := s.DB.GetOverview(); err == nil {
			if chars, ok := ov["characters"].([]map[string]any); ok {
				low := strings.ToLower(strings.TrimSpace(identifier))
				for _, ch := range chars {
					cid := fmt.Sprintf("%v", ch["character_id"])
					cname, _ := ch["character_name"].(string)
					if strings.ToLower(cid) == low || strings.ToLower(strings.TrimSpace(cname)) == low {
						eng.EnsureCharacter(cid, cname)
						break
					}
				}
			}
		}
	}

	if len(sub) == 0 {
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		st, ok := eng.GetState(identifier)
		if !ok {
			writeErr(w, http.StatusNotFound, "character not found")
			return
		}
		writeJSON(w, http.StatusOK, st)
		return
	}

	if len(sub) != 1 {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}

	switch sub[0] {
	case "ack":
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		body, err := readJSONBody(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		hazard := bodyStr(body, "hazard")
		ttlSec := bodyInt(body, "ttl_seconds", 180)
		by := bodyStr(body, "by")
		if by == "" {
			by = "agent"
		}
		note := bodyStr(body, "note")
		st, err := eng.Ack(identifier, hazard, ttlSec, by, note)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, st)

	case "release":
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		body, err := readJSONBody(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		hazard := bodyStr(body, "hazard")
		st, err := eng.Release(identifier, hazard)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, st)

	case "settings":
		if r.Method != http.MethodPut && r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		body, err := readJSONBody(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		rawVal, ok := body["auto_steer"]
		if !ok {
			writeErr(w, http.StatusBadRequest, "auto_steer boolean is required")
			return
		}
		enabled, ok := rawVal.(bool)
		if !ok {
			writeErr(w, http.StatusBadRequest, "auto_steer must be a boolean")
			return
		}
		st, err := eng.SetAutoSteer(identifier, enabled)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, st)

	default:
		writeErr(w, http.StatusNotFound, "not found")
	}
}

func (s *Server) handleCharacterByID(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/characters/"), "/")
	parts := strings.Split(rest, "/")
	if len(parts) < 2 || parts[0] == "" {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	identifier, err := url.PathUnescape(parts[0])
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid character identifier")
		return
	}
	if parts[1] == "alerts" {
		s.handleCharacterAlerts(w, r, identifier, parts[2:])
		return
	}
	if len(parts) != 2 || parts[1] != "activity" {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}

	var updated map[string]any
	switch r.Method {
	case http.MethodDelete:
		updated, err = s.DB.SetCharacterActivity(identifier, "clear", "", "")
	case http.MethodPut, http.MethodPost:
		var body map[string]any
		body, err = readJSONBody(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		status, _ := body["status"].(string)
		text, _ := body["text"].(string)
		if strings.TrimSpace(text) == "" {
			if alt, ok := body["activity"].(string); ok {
				text = alt
			}
		}
		source, _ := body["source"].(string)
		if strings.TrimSpace(source) == "" {
			source = "operator"
		}
		updated, err = s.DB.SetCharacterActivity(identifier, status, text, source)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if updated == nil {
		writeErr(w, http.StatusNotFound, "character not found")
		return
	}
	if s.Broker != nil {
		s.Broker.Publish(map[string]any{
			"type":            "activity_update",
			"character_id":    updated["character_id"],
			"character_name":  updated["character_name"],
			"activity_status": updated["activity_status"],
			"activity_text":   updated["activity_text"],
		})
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, s.updateStatus())
}

func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	u := s.currentUpdater()
	if u == nil || !u.Enabled() {
		writeErr(w, http.StatusBadRequest, "update checks disabled")
		return
	}
	writeJSON(w, http.StatusOK, u.CheckNow(r.Context()))
}

func (s *Server) handlePoll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.Collector == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "collector disabled"})
		return
	}
	writeJSON(w, http.StatusOK, s.Collector.PollNow())
}

func (s *Server) handleCollectorRearm(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.Collector == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "collector disabled"})
		return
	}
	s.Collector.Rearm()
	pollRes := s.Collector.PollNow()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"collector": s.Collector.Status(),
		"poll":      pollRes,
	})
}

func (s *Server) handlePair(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.Collector == nil {
		writeErr(w, http.StatusBadRequest, "collector disabled")
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	charID, _ := body["character_id"].(string)
	charName, _ := body["character_name"].(string)
	progName, _ := body["program_name"].(string)
	scopes, _ := body["scopes"].(string)
	rec, err := s.Collector.StartPairing(charID, charName, progName, scopes)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, rec)
}

func (s *Server) handleUnpair(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.Collector == nil {
		writeErr(w, http.StatusBadRequest, "collector disabled")
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	charID, _ := body["character_id"].(string)
	charName, _ := body["character_name"].(string)
	rec, err := s.Collector.DisconnectPairing(charID, charName)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 100
	}
	events, err := s.DB.ListEvents(q.Get("character_id"), limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func bodyFloat(body map[string]any, key string, def float64) float64 {
	v, ok := body[key]
	if !ok || v == nil {
		return def
	}
	switch t := v.(type) {
	case float64:
		return t
	case int:
		return float64(t)
	case int64:
		return float64(t)
	case json.Number:
		if f, err := t.Float64(); err == nil {
			return f
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil {
			return f
		}
	}
	return def
}

func bodyInt(body map[string]any, key string, def int) int {
	v, ok := body[key]
	if !ok || v == nil {
		return def
	}
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case int64:
		return int(t)
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return int(i)
		}
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(t)); err == nil {
			return i
		}
	}
	return def
}

func (s *Server) handleStatistics(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 {
			limit = 50
		}
		res, err := s.DB.GetStatistics(q.Get("character_id"), limit)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, res)
	case http.MethodPost:
		body, err := readJSONBody(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		kind := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", body["kind"])))
		if body["kind"] == nil {
			kind = ""
		}
		cid := strings.TrimSpace(fmt.Sprintf("%v", body["character_id"]))
		if body["character_id"] == nil {
			cid = ""
		}
		cname := strings.TrimSpace(fmt.Sprintf("%v", body["character_name"]))
		if body["character_name"] == nil {
			cname = ""
		}
		if kind == "token_usage" {
			runID, _ := body["run_id"].(string)
			runnerID, _ := body["runner_id"].(string)
			modelName, _ := body["model"].(string)
			thinkingLevel, _ := body["thinking_level"].(string)
			res, recErr := s.DB.RecordTokenUsage(db.TokenUsageInput{
				RunID:          runID,
				RunnerID:       runnerID,
				Model:          modelName,
				ThinkingLevel:  thinkingLevel,
				CharacterID:    cid,
				CharacterName:  cname,
				TokensIn:       int64(bodyFloat(body, "tokens_in", 0)),
				TokensOut:      int64(bodyFloat(body, "tokens_out", 0)),
				TokensCached:   int64(bodyFloat(body, "tokens_cached", 0)),
				TokensThinking: int64(bodyFloat(body, "tokens_thinking", 0)),
				Turns:          bodyInt(body, "turns", 1),
			})
			if recErr != nil {
				writeErr(w, http.StatusBadRequest, recErr.Error())
				return
			}
			if s.Broker != nil {
				s.Broker.Publish(map[string]any{"type": "statistics_update", "kind": kind, "character_id": cid})
			}
			writeJSON(w, http.StatusCreated, res)
			return
		}
		if cid == "" || cname == "" {
			writeErr(w, http.StatusBadRequest, "character_id and character_name are required")
			return
		}

		var (
			res    map[string]any
			recErr error
		)
		switch kind {
		case "ship_loss":
			res, recErr = s.DB.RecordShipLoss(db.ShipLossInput{
				CharacterID:     cid,
				CharacterName:   cname,
				ShipName:        optString(body, "ship_name"),
				ShipType:        optString(body, "ship_type"),
				SolarSystemID:   optString(body, "solar_system_id"),
				SolarSystemName: optString(body, "solar_system_name"),
				Cause:           optString(body, "cause"),
				DamageDealt:     bodyFloat(body, "damage_dealt", 0.0),
				AttackerName:    optString(body, "attacker_name"),
			})
		case "npc_engagement":
			npcType := "Unknown NPC"
			if p := optString(body, "npc_type"); p != nil {
				npcType = *p
			}
			outcome := "engaged"
			if p := optString(body, "outcome"); p != nil {
				outcome = *p
			}
			res, recErr = s.DB.RecordNPCEngagement(db.NPCEngagementInput{
				CharacterID:     cid,
				CharacterName:   cname,
				NPCType:         npcType,
				NPCBallID:       optString(body, "npc_ball_id"),
				DamageDealt:     bodyFloat(body, "damage_dealt", 0.0),
				Outcome:         outcome,
				SolarSystemID:   optString(body, "solar_system_id"),
				SolarSystemName: optString(body, "solar_system_name"),
			})
		case "mining":
			oreType := "Ore"
			if p := optString(body, "ore_type"); p != nil {
				oreType = *p
			}
			res, recErr = s.DB.RecordMining(db.MiningInput{
				CharacterID:     cid,
				CharacterName:   cname,
				OreType:         oreType,
				RockType:        optString(body, "rock_type"),
				Quantity:        bodyFloat(body, "quantity", 0.0),
				VolumeM3:        bodyFloat(body, "volume_m3", 0.0),
				RocksCount:      bodyInt(body, "rocks_count", 1),
				SolarSystemID:   optString(body, "solar_system_id"),
				SolarSystemName: optString(body, "solar_system_name"),
			})
		case "manufacturing":
			itemName := "Item"
			if p := optString(body, "item_name"); p != nil {
				itemName = *p
			}
			res, recErr = s.DB.RecordManufacturing(db.ManufacturingInput{
				CharacterID:   cid,
				CharacterName: cname,
				ItemName:      itemName,
				Quantity:      bodyFloat(body, "quantity", 1.0),
				Runs:          bodyInt(body, "runs", 1),
				FacilityName:  optString(body, "facility_name"),
				SolarSystemID: optString(body, "solar_system_id"),
			})
		case "assembly_built":
			typeName := "Assembly"
			if p := optString(body, "type_name"); p != nil {
				typeName = *p
			}
			res, recErr = s.DB.RecordAssemblyBuilt(db.AssemblyBuiltInput{
				CharacterID:     cid,
				CharacterName:   cname,
				TypeName:        typeName,
				StructureID:     optString(body, "structure_id"),
				StructureName:   optString(body, "structure_name"),
				SolarSystemID:   optString(body, "solar_system_id"),
				SolarSystemName: optString(body, "solar_system_name"),
			})
		case "player_encounter":
			otherName := "Unknown Pilot"
			if p := optString(body, "other_pilot_name"); p != nil {
				otherName = *p
			}
			outcome := "observed"
			if p := optString(body, "outcome"); p != nil {
				outcome = *p
			}
			res, recErr = s.DB.RecordPlayerEncounter(db.PlayerEncounterInput{
				CharacterID:     cid,
				CharacterName:   cname,
				OtherPilotName:  otherName,
				OtherPilotID:    optString(body, "other_pilot_id"),
				OtherShipType:   optString(body, "other_ship_type"),
				SolarSystemID:   optString(body, "solar_system_id"),
				SolarSystemName: optString(body, "solar_system_name"),
				Outcome:         outcome,
			})
		case "sync_sample":
			transport := "mcp"
			if p := optString(body, "transport"); p != nil {
				transport = *p
			}
			hung, _ := body["hung"].(bool)
			var sampledAt time.Time
			if tsStr := bodyStr(body, "sampled_at"); tsStr != "" {
				if parsed, err := time.Parse(time.RFC3339, tsStr); err == nil {
					sampledAt = parsed
				}
			}
			res, recErr = s.DB.RecordSyncSample(db.SyncSampleInput{
				CharacterID:    cid,
				CharacterName:  cname,
				Transport:      transport,
				RequestsOK:     int64(bodyFloat(body, "requests_ok", 0)),
				RequestsFailed: int64(bodyFloat(body, "requests_failed", 0)),
				DurationMs:     bodyFloat(body, "duration_ms", 0),
				SampleHz:       bodyFloat(body, "sample_hz", 0),
				CurrentHz:      bodyFloat(body, "hz", bodyFloat(body, "current_hz", 0)),
				Hung:           hung,
				SampledAt:      sampledAt,
			})
		default:
			writeErr(w, http.StatusBadRequest, "kind must be one of: ship_loss, npc_engagement, mining, manufacturing, assembly_built, player_encounter, sync_sample")
			return
		}
		if recErr != nil {
			writeErr(w, http.StatusBadRequest, recErr.Error())
			return
		}
		if s.Broker != nil {
			s.Broker.Publish(map[string]any{"type": "statistics_update", "kind": kind, "character_id": cid})
		}
		writeJSON(w, http.StatusCreated, res)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleRunners(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.Runners == nil {
		writeJSON(w, http.StatusOK, map[string]any{"runners": []any{}, "default_cwd": ""})
		return
	}
	refresh := r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true"
	writeJSON(w, http.StatusOK, map[string]any{
		"runners":     s.Runners.DetectRunners(refresh),
		"default_cwd": s.Runners.DefaultCwd(),
	})
}

func (s *Server) handlePrompts(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		prompts, err := s.DB.ListAgentPrompts()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"prompts": prompts})
	case http.MethodPost:
		body, err := readJSONBody(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		name, _ := body["name"].(string)
		desc, _ := body["description"].(string)
		prompt, _ := body["prompt"].(string)
		defRunner, _ := body["default_runner"].(string)
		created, err := s.DB.CreateAgentPrompt(db.AgentPromptInput{
			Name:          name,
			Description:   desc,
			Prompt:        prompt,
			DefaultRunner: defRunner,
		})
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if s.Broker != nil {
			s.Broker.Publish(map[string]any{"type": "prompts_update", "action": "create", "id": created["id"]})
		}
		writeJSON(w, http.StatusCreated, created)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handlePromptByID(w http.ResponseWriter, r *http.Request) {
	idStr := strings.TrimPrefix(r.URL.Path, "/api/prompts/")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid prompt ID")
		return
	}
	switch r.Method {
	case http.MethodPut:
		body, err := readJSONBody(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		updated, err := s.DB.UpdateAgentPrompt(id, body)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if updated == nil {
			writeErr(w, http.StatusNotFound, "prompt not found")
			return
		}
		if s.Broker != nil {
			s.Broker.Publish(map[string]any{"type": "prompts_update", "action": "update", "id": id})
		}
		writeJSON(w, http.StatusOK, updated)
	case http.MethodDelete:
		deleted, err := s.DB.DeleteAgentPrompt(id)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if !deleted {
			writeErr(w, http.StatusNotFound, "prompt not found")
			return
		}
		if s.Broker != nil {
			s.Broker.Publish(map[string]any{"type": "prompts_update", "action": "delete", "id": id})
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleResetPrompts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	prompts, err := s.DB.ResetAgentPromptsToDefaults()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.Broker != nil {
		s.Broker.Publish(map[string]any{"type": "prompts_update", "action": "reset"})
	}
	writeJSON(w, http.StatusOK, map[string]any{"prompts": prompts, "reset": true})
}

func bodyStringSlice(body map[string]any, key string) ([]string, error) {
	v, ok := body[key]
	if !ok || v == nil {
		return []string{}, nil
	}
	arr, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("%s must be an array of strings", key)
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		s, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("%s must contain only strings", key)
		}
		out = append(out, s)
	}
	return out, nil
}

func bodyStringMap(body map[string]any, key string) (map[string]string, error) {
	v, ok := body[key]
	if !ok || v == nil {
		return map[string]string{}, nil
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s must be an object mapping strings to strings", key)
	}
	out := make(map[string]string, len(obj))
	for k, val := range obj {
		s, ok := val.(string)
		if !ok {
			return nil, fmt.Errorf("%s values must be strings", key)
		}
		out[k] = s
	}
	return out, nil
}

func (s *Server) handleMCPs(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, err := s.DB.ListMCPServers(false)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		redacted := make([]db.MCPServer, 0, len(list))
		for _, srv := range list {
			redacted = append(redacted, srv.Redacted())
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"mcps":    redacted,
			"managed": s.managedMCPServers(list),
		})
	case http.MethodPost:
		body, err := readJSONBody(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		name, _ := body["name"].(string)
		transport, _ := body["transport"].(string)
		command, _ := body["command"].(string)
		cwd, _ := body["cwd"].(string)
		rawURL, _ := body["url"].(string)
		desc, _ := body["description"].(string)

		args, err := bodyStringSlice(body, "args")
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		env, err := bodyStringMap(body, "env")
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		headers, err := bodyStringMap(body, "headers")
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		var enabledPtr *bool
		if v, ok := body["enabled"].(bool); ok {
			enabledPtr = &v
		}

		created, err := s.DB.CreateMCPServer(db.MCPServerInput{
			Name:        name,
			Transport:   transport,
			Command:     command,
			Args:        args,
			Cwd:         cwd,
			URL:         rawURL,
			Env:         env,
			Headers:     headers,
			Description: desc,
			Enabled:     enabledPtr,
		})
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if s.Broker != nil {
			s.Broker.Publish(map[string]any{"type": "mcps_update", "action": "create", "id": created.ID})
		}
		writeJSON(w, http.StatusCreated, created.Redacted())
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleMCPByID(w http.ResponseWriter, r *http.Request) {
	idStr := strings.TrimPrefix(r.URL.Path, "/api/mcps/")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid MCP server ID")
		return
	}
	switch r.Method {
	case http.MethodPut:
		body, err := readJSONBody(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		updated, err := s.DB.UpdateMCPServer(id, body)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if updated == nil {
			writeErr(w, http.StatusNotFound, "MCP server not found")
			return
		}
		if s.Broker != nil {
			s.Broker.Publish(map[string]any{"type": "mcps_update", "action": "update", "id": id})
		}
		writeJSON(w, http.StatusOK, updated.Redacted())
	case http.MethodDelete:
		deleted, err := s.DB.DeleteMCPServer(id)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if !deleted {
			writeErr(w, http.StatusNotFound, "MCP server not found")
			return
		}
		if s.Broker != nil {
			s.Broker.Publish(map[string]any{"type": "mcps_update", "action": "delete", "id": id})
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleObjectives(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		incFleet := q.Get("include_fleet") == "1" || strings.EqualFold(q.Get("include_fleet"), "true")
		list, err := s.DB.ListObjectives(q.Get("scope"), q.Get("character"), q.Get("status"), incFleet)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"objectives": list})
	case http.MethodPost:
		body, err := readJSONBody(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		title, _ := body["title"].(string)
		desc, _ := body["description"].(string)
		scope, _ := body["scope"].(string)
		charName, _ := body["character_name"].(string)
		priority, _ := body["priority"].(string)
		status, _ := body["status"].(string)
		notes, _ := body["notes"].(string)

		created, err := s.DB.CreateObjective(db.ObjectiveInput{
			Title:         title,
			Description:   desc,
			Scope:         scope,
			CharacterName: charName,
			Priority:      priority,
			Status:        status,
			Notes:         notes,
		})
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if s.Broker != nil {
			s.Broker.Publish(map[string]any{"type": "objectives_update", "action": "create", "id": created.ID})
		}
		writeJSON(w, http.StatusCreated, created)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleObjectiveByID(w http.ResponseWriter, r *http.Request) {
	idStr := strings.TrimPrefix(r.URL.Path, "/api/objectives/")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid objective ID")
		return
	}
	switch r.Method {
	case http.MethodGet:
		obj, err := s.DB.GetObjective(id)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if obj == nil {
			writeErr(w, http.StatusNotFound, "objective not found")
			return
		}
		writeJSON(w, http.StatusOK, obj)
	case http.MethodPut:
		body, err := readJSONBody(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		updated, err := s.DB.UpdateObjective(id, body)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if updated == nil {
			writeErr(w, http.StatusNotFound, "objective not found")
			return
		}
		if s.Broker != nil {
			s.Broker.Publish(map[string]any{"type": "objectives_update", "action": "update", "id": id})
		}
		writeJSON(w, http.StatusOK, updated)
	case http.MethodDelete:
		deleted, err := s.DB.DeleteObjective(id)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if !deleted {
			writeErr(w, http.StatusNotFound, "objective not found")
			return
		}
		if s.Broker != nil {
			s.Broker.Publish(map[string]any{"type": "objectives_update", "action": "delete", "id": id})
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleRuns(w http.ResponseWriter, r *http.Request) {
	if s.Runners == nil {
		writeErr(w, http.StatusServiceUnavailable, "runner manager unavailable")
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"runs": s.Runners.ListRuns()})
	case http.MethodPost:
		body, err := readJSONBody(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		skip, _ := body["skip_permissions"].(bool)
		ralphLoop, _ := body["ralph_loop"].(bool)
		runnerID, _ := body["runner_id"].(string)
		prompt, _ := body["prompt"].(string)
		charName, _ := body["character_name"].(string)
		workDir, _ := body["working_dir"].(string)
		promptName, _ := body["prompt_name"].(string)
		modelName, _ := body["model"].(string)
		thinkingLevel, _ := body["thinking_level"].(string)

		run, err := s.Runners.StartRun(runner.StartRequest{
			RunnerID:        runnerID,
			Prompt:          prompt,
			CharacterName:   charName,
			WorkingDir:      workDir,
			SkipPermissions: skip,
			RalphLoop:       ralphLoop,
			PromptName:      promptName,
			Model:           modelName,
			ThinkingLevel:   thinkingLevel,
		})
		if err != nil {
			switch {
			case errors.Is(err, runner.ErrCharacterBusy):
				writeErr(w, http.StatusConflict, err.Error())
			case errors.Is(err, runner.ErrRunnerUnavailable), errors.Is(err, runner.ErrInvalidRequest):
				writeErr(w, http.StatusBadRequest, err.Error())
			default:
				writeErr(w, http.StatusInternalServerError, err.Error())
			}
			return
		}
		writeJSON(w, http.StatusCreated, run)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleRunByID(w http.ResponseWriter, r *http.Request) {
	if s.Runners == nil {
		writeErr(w, http.StatusServiceUnavailable, "runner manager unavailable")
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/runs/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeErr(w, http.StatusBadRequest, "missing run ID")
		return
	}
	id := parts[0]

	if len(parts) == 1 {
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		run, ok := s.Runners.GetRun(id)
		if !ok {
			writeErr(w, http.StatusNotFound, "run not found")
			return
		}
		writeJSON(w, http.StatusOK, run)
		return
	}

	if len(parts) == 2 && parts[1] == "stop" {
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		run, err := s.Runners.StopRun(id)
		if err != nil {
			if errors.Is(err, runner.ErrRunNotFound) {
				writeErr(w, http.StatusNotFound, err.Error())
				return
			}
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, run)
		return
	}

	if len(parts) == 2 && parts[1] == "reply" {
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		body, err := readJSONBody(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		msg, _ := body["message"].(string)
		var skipPtr *bool
		if v, ok := body["skip_permissions"].(bool); ok {
			skipPtr = &v
		}
		run, err := s.Runners.ReplyRun(id, runner.ReplyRequest{
			Message:         msg,
			SkipPermissions: skipPtr,
		})
		if err != nil {
			switch {
			case errors.Is(err, runner.ErrRunNotFound):
				writeErr(w, http.StatusNotFound, err.Error())
			case errors.Is(err, runner.ErrRunStillActive), errors.Is(err, runner.ErrCharacterBusy):
				writeErr(w, http.StatusConflict, err.Error())
			case errors.Is(err, runner.ErrInvalidRequest), errors.Is(err, runner.ErrRunnerUnavailable):
				writeErr(w, http.StatusBadRequest, err.Error())
			default:
				writeErr(w, http.StatusInternalServerError, err.Error())
			}
			return
		}
		writeJSON(w, http.StatusOK, run)
		return
	}

	if len(parts) == 2 && parts[1] == "stream" {
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.handleRunStream(w, r, id)
		return
	}

	if len(parts) == 2 && parts[1] == "log" {
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		run, ok := s.Runners.GetRun(id)
		if !ok || run.LogPath == "" {
			writeErr(w, http.StatusNotFound, "run log not found")
			return
		}
		data, err := os.ReadFile(run.LogPath)
		if err != nil {
			writeErr(w, http.StatusNotFound, "run log unreadable")
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=%q", id+".jsonl"))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return
	}

	writeErr(w, http.StatusNotFound, "not found")
}

func parseRunStreamAfterSeq(r *http.Request) int64 {
	var afterSeq int64
	if raw := strings.TrimSpace(r.URL.Query().Get("after")); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v > afterSeq {
			afterSeq = v
		}
	}
	if lastID := strings.TrimSpace(r.Header.Get("Last-Event-ID")); lastID != "" {
		if v, err := strconv.ParseInt(lastID, 10, 64); err == nil && v > afterSeq {
			afterSeq = v
		}
	}
	return afterSeq
}

func (s *Server) handleRunStream(w http.ResponseWriter, r *http.Request, runID string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	afterSeq := parseRunStreamAfterSeq(r)

	history, ch, done, summary, err := s.Runners.Subscribe(runID, afterSeq)
	if err != nil {
		if errors.Is(err, runner.ErrRunNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if ch != nil {
		defer s.Runners.Unsubscribe(runID, ch)
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	summaryJSON, _ := json.Marshal(summary)
	_, _ = fmt.Fprintf(w, "event: init\ndata: %s\n\n", summaryJSON)
	for _, ev := range history {
		raw, _ := json.Marshal(ev)
		_, _ = fmt.Fprintf(w, "id: %d\nevent: chunk\ndata: %s\n\n", ev.Seq, raw)
	}
	flusher.Flush()

	if done || ch == nil {
		_, _ = fmt.Fprintf(w, "event: done\ndata: %s\n\n", summaryJSON)
		flusher.Flush()
		return
	}

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev, open := <-ch:
			if !open {
				finalSum := summary
				if cur, ok := s.Runners.GetRun(runID); ok && cur != nil {
					finalSum = *cur
				}
				finalJSON, _ := json.Marshal(finalSum)
				_, _ = fmt.Fprintf(w, "event: done\ndata: %s\n\n", finalJSON)
				flusher.Flush()
				return
			}
			raw, _ := json.Marshal(ev)
			_, _ = fmt.Fprintf(w, "id: %d\nevent: chunk\ndata: %s\n\n", ev.Seq, raw)
			flusher.Flush()
		case <-ticker.C:
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		}
	}
}

func parseTags(v any) []string {
	switch tv := v.(type) {
	case string:
		parts := strings.Split(tv, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if t := strings.TrimSpace(p); t != "" {
				out = append(out, t)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(tv))
		for _, item := range tv {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	default:
		return []string{}
	}
}

func optString(body map[string]any, key string) *string {
	if v, ok := body[key].(string); ok && strings.TrimSpace(v) != "" {
		s := strings.TrimSpace(v)
		return &s
	}
	return nil
}

func (s *Server) handleMemories(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 {
			limit = 200
		}
		mems, err := s.DB.ListMemories(q.Get("q"), q.Get("category"), q.Get("character"), q.Get("system"), limit)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"memories":    mems,
			"categories":  sortedKeys(db.ValidCategories),
			"confidences": sortedKeys(db.ValidConfidence),
		})
	case http.MethodPost:
		body, err := readJSONBody(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		title, _ := body["title"].(string)
		content, _ := body["content"].(string)
		category, _ := body["category"].(string)
		confidence, _ := body["confidence"].(string)
		if confidence == "" {
			confidence = "operator"
		}
		created, err := s.DB.CreateMemory(db.MemoryInput{
			Title:           title,
			Content:         content,
			Category:        category,
			Key:             optString(body, "key"),
			SolarSystemID:   optString(body, "solar_system_id"),
			SolarSystemName: optString(body, "solar_system_name"),
			CharacterName:   optString(body, "character_name"),
			Tags:            parseTags(body["tags"]),
			Confidence:      confidence,
		})
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		s.Broker.Publish(map[string]any{"type": "memory_update", "action": "create", "id": created["id"]})
		writeJSON(w, http.StatusCreated, created)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleMemoryByID(w http.ResponseWriter, r *http.Request) {
	idStr := strings.TrimPrefix(r.URL.Path, "/api/memories/")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid memory ID")
		return
	}

	switch r.Method {
	case http.MethodPut:
		body, err := readJSONBody(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if rawTags, ok := body["tags"]; ok {
			body["tags"] = parseTags(rawTags)
		}
		updated, err := s.DB.UpdateMemory(id, body)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if updated == nil {
			writeErr(w, http.StatusNotFound, "memory not found")
			return
		}
		s.Broker.Publish(map[string]any{"type": "memory_update", "action": "update", "id": id})
		writeJSON(w, http.StatusOK, updated)
	case http.MethodDelete:
		deleted, err := s.DB.DeleteMemory(id)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if !deleted {
			writeErr(w, http.StatusNotFound, "memory not found")
			return
		}
		s.Broker.Publish(map[string]any{"type": "memory_update", "action": "delete", "id": id})
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleIntelSummary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	summary, err := s.DB.GetIntelSummary()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func bodyStr(body map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := body[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func bodyBool(body map[string]any, key string) bool {
	if v, ok := body[key].(bool); ok {
		return v
	}
	return false
}

func (s *Server) handleIntel(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/api/intel/")
	trimmed = strings.Trim(trimmed, "/")
	if trimmed == "" {
		writeErr(w, http.StatusNotFound, "intel type is required")
		return
	}
	parts := strings.Split(trimmed, "/")
	dataType := strings.ToLower(strings.TrimSpace(parts[0]))
	if !db.ValidIntelTypes[dataType] {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("unknown intel type %q", dataType))
		return
	}

	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			q := r.URL.Query()
			page, _ := strconv.Atoi(q.Get("page"))
			pageSize, _ := strconv.Atoi(q.Get("page_size"))
			res, err := s.DB.QueryIntel(dataType, db.IntelQuery{
				Page:         page,
				PageSize:     pageSize,
				SortBy:       q.Get("sort_by"),
				SortDir:      q.Get("sort_dir"),
				Query:        q.Get("q"),
				System:       q.Get("system"),
				Orbital:      q.Get("orbital"),
				Safety:       q.Get("safety"),
				Kind:         q.Get("kind"),
				Category:     q.Get("category"),
				Disposition:  q.Get("disposition"),
				Status:       q.Get("status"),
				Owned:        q.Get("owned"),
				EntityType:   q.Get("entity_type"),
				HasRifts:     q.Get("has_rifts"),
				AttackedOnly: q.Get("attacked_only"),
			})
			if err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, res)
			return

		case http.MethodPost:
			body, err := readJSONBody(r)
			if err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			var created any
			switch dataType {
			case "orbitals":
				created, err = s.DB.UpsertOrbital(db.OrbitalInput{
					SolarSystemID:   bodyStr(body, "solar_system_id"),
					SolarSystemName: bodyStr(body, "solar_system_name"),
					OrbitalID:       bodyStr(body, "orbital_id", "orbital_name"),
					OrbitalName:     bodyStr(body, "orbital_name", "orbital_id"),
					OrbitalKind:     bodyStr(body, "orbital_kind", "kind"),
					SafetyStatus:    bodyStr(body, "safety_status"),
					SafetyNotes:     bodyStr(body, "safety_notes"),
					SafetySource:    bodyStr(body, "safety_source"),
					DiscoveredBy:    bodyStr(body, "discovered_by", "character_name"),
				})
			case "resources":
				created, err = s.DB.UpsertResource(db.ResourceInput{
					SolarSystemID:    bodyStr(body, "solar_system_id"),
					SolarSystemName:  bodyStr(body, "solar_system_name"),
					OrbitalID:        bodyStr(body, "orbital_id", "orbital_name"),
					OrbitalName:      bodyStr(body, "orbital_name", "orbital_id"),
					ResourceName:     bodyStr(body, "resource_name"),
					ResourceCategory: bodyStr(body, "resource_category", "category"),
					SourceObjectType: bodyStr(body, "source_object_type"),
					QuantityHint:     bodyStr(body, "quantity_hint"),
					SeenBy:           bodyStr(body, "seen_by", "character_name"),
					Notes:            bodyStr(body, "notes"),
				})
			case "npcs":
				src := bodyStr(body, "safety_source")
				if src == "" && (bodyStr(body, "safety_status") != "" || bodyStr(body, "safety_notes") != "") {
					src = "operator"
				}
				created, err = s.DB.UpsertNPCSighting(db.NPCSightingInput{
					SolarSystemID:   bodyStr(body, "solar_system_id"),
					SolarSystemName: bodyStr(body, "solar_system_name"),
					OrbitalID:       bodyStr(body, "orbital_id", "orbital_name"),
					OrbitalName:     bodyStr(body, "orbital_name", "orbital_id"),
					NPCType:         bodyStr(body, "npc_type"),
					NPCName:         bodyStr(body, "npc_name"),
					Disposition:     bodyStr(body, "disposition"),
					SafetyStatus:    bodyStr(body, "safety_status"),
					SafetyNotes:     bodyStr(body, "safety_notes"),
					SafetySource:    src,
					CountOnGrid:     bodyInt(body, "count", 1),
					AttackedPlayer:  bodyBool(body, "attacked_player"),
					SeenBy:          bodyStr(body, "seen_by", "character_name"),
				})
			case "rifts":
				var distPtr *float64
				if _, ok := body["distance_m"]; ok {
					d := bodyFloat(body, "distance_m", 0)
					distPtr = &d
				}
				rec, _, rErr := s.DB.UpsertRift(db.RiftInput{
					SolarSystemID:         bodyStr(body, "solar_system_id"),
					SolarSystemName:       bodyStr(body, "solar_system_name"),
					OrbitalID:             bodyStr(body, "orbital_id", "orbital_name"),
					OrbitalName:           bodyStr(body, "orbital_name", "orbital_id"),
					RiftID:                bodyStr(body, "rift_id", "rift_name"),
					RiftName:              bodyStr(body, "rift_name", "rift_id"),
					RiftType:              bodyStr(body, "rift_type"),
					Status:                bodyStr(body, "status"),
					DestinationSystemID:   bodyStr(body, "destination_system_id"),
					DestinationSystemName: bodyStr(body, "destination_system_name"),
					SafetyStatus:          bodyStr(body, "safety_status"),
					SafetyNotes:           bodyStr(body, "safety_notes"),
					SafetySource:          bodyStr(body, "safety_source"),
					DistanceM:             distPtr,
					SeenBy:                bodyStr(body, "seen_by", "character_name"),
					Notes:                 bodyStr(body, "notes"),
				})
				created, err = rec, rErr
			case "structures":
				sid := bodyStr(body, "structure_id", "name")
				if sid == "" {
					writeErr(w, http.StatusBadRequest, "structure_id or name is required")
					return
				}
				sysID := bodyStr(body, "solar_system_id")
				sysName := bodyStr(body, "solar_system_name")
				isOwned := bodyBool(body, "is_owned")
				owner := bodyStr(body, "owner_character", "owner_name")
				body["structure_id"] = sid
				err = s.DB.UpsertStructures([]map[string]any{body}, owner, isOwned, sysID, sysName)
				created = map[string]any{"structure_id": sid, "saved": true}
			case "safety":
				et := bodyStr(body, "entity_type")
				eid := bodyStr(body, "entity_id")
				saf := bodyStr(body, "safety_status")
				notes := bodyStr(body, "safety_notes")
				src := bodyStr(body, "safety_source")
				if src == "" {
					src = "operator"
				}
				created, err = s.DB.UpdateIntelSafety(et, eid, saf, notes, src)
				if err == nil && created == nil {
					writeErr(w, http.StatusNotFound, "target entity not found")
					return
				}
			default:
				writeErr(w, http.StatusBadRequest, fmt.Sprintf("POST not supported for %q", dataType))
				return
			}
			if err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			if s.Broker != nil {
				s.Broker.Publish(map[string]any{"type": "intel_update", "data_type": dataType})
			}
			writeJSON(w, http.StatusCreated, created)
			return

		default:
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
	}

	if len(parts) == 2 {
		itemID := parts[1]
		switch r.Method {
		case http.MethodPatch, http.MethodPut:
			body, err := readJSONBody(r)
			if err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			var updated any
			if dataType == "rifts" {
				if numID, pErr := strconv.ParseInt(itemID, 10, 64); pErr == nil {
					updated, err = s.DB.UpdateRift(numID, body)
				} else {
					src := bodyStr(body, "safety_source")
					if src == "" {
						src = "operator"
					}
					updated, err = s.DB.UpdateIntelSafety("rift", itemID, bodyStr(body, "safety_status"), bodyStr(body, "safety_notes"), src)
				}
			} else if dataType == "safety" {
				et := bodyStr(body, "entity_type")
				eid := itemID
				if et == "" && strings.Contains(itemID, ":") {
					split := strings.SplitN(itemID, ":", 2)
					et, eid = split[0], split[1]
				}
				src := bodyStr(body, "safety_source")
				if src == "" {
					src = "operator"
				}
				updated, err = s.DB.UpdateIntelSafety(et, eid, bodyStr(body, "safety_status"), bodyStr(body, "safety_notes"), src)
			} else {
				src := bodyStr(body, "safety_source")
				if src == "" {
					src = "operator"
				}
				updated, err = s.DB.UpdateIntelSafety(dataType, itemID, bodyStr(body, "safety_status"), bodyStr(body, "safety_notes"), src)
			}
			if err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			if updated == nil {
				writeErr(w, http.StatusNotFound, "intel item not found")
				return
			}
			if s.Broker != nil {
				s.Broker.Publish(map[string]any{"type": "intel_update", "data_type": dataType})
			}
			writeJSON(w, http.StatusOK, updated)
			return

		case http.MethodDelete:
			deleted, err := s.DB.DeleteIntelItem(dataType, itemID)
			if err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			if !deleted {
				writeErr(w, http.StatusNotFound, "intel item not found")
				return
			}
			if s.Broker != nil {
				s.Broker.Publish(map[string]any{"type": "intel_update", "data_type": dataType})
			}
			writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "type": dataType, "id": itemID})
			return

		default:
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
	}

	writeErr(w, http.StatusNotFound, "not found")
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	sub := s.Broker.Subscribe()
	defer s.Broker.Unsubscribe(sub)

	_, _ = fmt.Fprint(w, "event: connected\ndata: {\"ok\":true}\n\n")
	flusher.Flush()

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case evt, ok := <-sub:
			if !ok {
				return
			}
			raw, _ := json.Marshal(evt)
			_, _ = fmt.Fprintf(w, "event: update\ndata: %s\n\n", raw)
			flusher.Flush()
		case <-ticker.C:
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		}
	}
}
