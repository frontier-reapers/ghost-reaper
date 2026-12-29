package server

import (
	"bytes"
	"crypto/subtle"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"ghost-reaper/internal/runner"
)

const (
	arsenalMCPProxyPath = "/mcp/reapers-arsenal"
	maxMCPRequestBody   = 4 << 20
)

var (
	mcpForwardedRequestHeaders = []string{
		"Content-Type",
		"Accept",
		"Mcp-Session-Id",
		"MCP-Protocol-Version",
		"Last-Event-ID",
	}
	mcpForwardedResponseHeaders = []string{
		"Content-Type",
		"Mcp-Session-Id",
		"MCP-Protocol-Version",
		"Cache-Control",
	}
)

func (s *Server) isArsenalMCPOverridden() bool {
	if s.DB == nil {
		return false
	}
	list, err := s.DB.ListMCPServers(false)
	if err != nil {
		return false
	}
	for _, u := range list {
		if strings.EqualFold(strings.TrimSpace(u.Name), runner.ManagedArsenalMCPName) {
			return true
		}
	}
	return false
}

// ManagedArsenalMCPConfig returns the managed loopback-proxied Reapers Arsenal MCP server config
// when the server is listening and connected to Reapers Arsenal MCP.
func (s *Server) ManagedArsenalMCPConfig() (runner.MCPServerConfig, bool) {
	a := s.arsenal
	if a == nil || !a.mcpConnected() {
		return runner.MCPServerConfig{}, false
	}
	s.metaMu.RLock()
	baseURL := s.localBaseURL
	s.metaMu.RUnlock()
	if baseURL == "" {
		return runner.MCPServerConfig{}, false
	}
	_, _, scopes, origin, _ := a.mcpStatus()
	return runner.BuildManagedArsenalMCPServer(
		baseURL+arsenalMCPProxyPath,
		a.mcpProxySecret,
		origin,
		strings.Join(scopes, " "),
	)
}

func (s *Server) handleArsenalMCPConnection(w http.ResponseWriter, r *http.Request) {
	a := s.arsenal
	if a == nil {
		writeErr(w, http.StatusServiceUnavailable, "Arsenal is not configured")
		return
	}
	switch r.Method {
	case http.MethodGet:
		connected, canWrite, scopes, origin, endpoint := a.mcpStatus()
		if scopes == nil {
			scopes = []string{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"connected":  connected,
			"can_write":  canWrite,
			"scopes":     scopes,
			"origin":     origin,
			"endpoint":   endpoint,
			"overridden": s.isArsenalMCPOverridden(),
		})
	case http.MethodPost:
		body, err := readJSONBody(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		write := true
		if requested, ok := body["write"].(bool); ok {
			write = requested
		}
		addr, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
		if !ok || !addr.IP.IsLoopback() {
			writeErr(w, http.StatusBadRequest, "Open the dashboard directly on its loopback address to connect Reapers Arsenal MCP")
			return
		}
		link, err := a.startMCP(r.Context(), addr.String(), write)
		if err != nil {
			writeArsenalMCPError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"authorization_url": link})
	case http.MethodDelete:
		err := a.disconnectMCP(r.Context())
		if s.Broker != nil {
			s.Broker.Publish(map[string]any{"type": "mcps_update", "action": "arsenal_disconnected"})
		}
		if err != nil {
			writeErr(w, http.StatusBadGateway, "Disconnected locally, but Arsenal did not confirm revocation. Check Account → Connections in Arsenal.")
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"connected": false})
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func writeArsenalMCPError(w http.ResponseWriter, err error) {
	var status arsenalHTTPError
	if errors.As(err, &status) {
		switch int(status) {
		case http.StatusUnauthorized:
			writeErr(w, http.StatusUnauthorized, "Connect or reconnect Reapers Arsenal MCP from the MCPS tab.")
			return
		case http.StatusForbidden:
			writeErr(w, http.StatusForbidden, "Arsenal denied MCP access. Reconnect and grant the requested scopes.")
			return
		case http.StatusConflict:
			writeErr(w, http.StatusConflict, "Reapers Arsenal MCP is already connected.")
			return
		}
	}
	writeArsenalError(w, err)
}

func parseBearerToken(header string) (string, bool) {
	scheme, token, ok := strings.Cut(strings.TrimSpace(header), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	return token, token != ""
}

func (s *Server) checkMCPProxyOrigin(r *http.Request) (int, string) {
	if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs == "cross-site" {
		return http.StatusForbidden, "cross-site MCP proxy request rejected"
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return http.StatusForbidden, "invalid Origin header"
		}
		if !isLoopbackHostname(u.Hostname()) {
			return http.StatusForbidden, "non-loopback Origin rejected"
		}
		if s.allowedPort > 0 && u.Port() != strconv.Itoa(s.allowedPort) {
			return http.StatusForbidden, "unexpected Origin port"
		}
	}
	return 0, ""
}

func (s *Server) handleArsenalMCPProxy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodGet && r.Method != http.MethodDelete {
		w.Header().Set("Allow", "GET, POST, DELETE")
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if status, msg := s.checkMCPProxyOrigin(r); status != 0 {
		writeErr(w, status, msg)
		return
	}
	a := s.arsenal
	if a == nil || a.mcpProxySecret == "" {
		writeErr(w, http.StatusServiceUnavailable, "Arsenal MCP proxy is not configured")
		return
	}
	provided, ok := parseBearerToken(r.Header.Get("Authorization"))
	if !ok || subtle.ConstantTimeCompare([]byte(provided), []byte(a.mcpProxySecret)) != 1 {
		writeErr(w, http.StatusUnauthorized, "unauthorized MCP proxy request")
		return
	}

	var bodyBytes []byte
	if r.Method == http.MethodPost {
		var err error
		bodyBytes, err = io.ReadAll(io.LimitReader(r.Body, maxMCPRequestBody+1))
		if err != nil {
			writeErr(w, http.StatusBadRequest, "failed to read MCP request body")
			return
		}
		if len(bodyBytes) > maxMCPRequestBody {
			writeErr(w, http.StatusRequestEntityTooLarge, "MCP request body exceeds limit")
			return
		}
	}

	wasConnected := a.mcpConnected()
	token, err := a.mcpAccess(r.Context(), "mcp:read")
	if err != nil {
		if wasConnected && !a.mcpConnected() && s.Broker != nil {
			s.Broker.Publish(map[string]any{"type": "mcps_update", "action": "arsenal_disconnected"})
		}
		writeArsenalMCPError(w, err)
		return
	}

	proxyClient := &http.Client{
		Transport: a.mcpRoundTripper(),
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	doUpstream := func(bearer string) (*http.Response, error) {
		var bodyReader io.Reader
		if r.Method == http.MethodPost {
			bodyReader = bytes.NewReader(bodyBytes)
		}
		upReq, err := http.NewRequestWithContext(r.Context(), r.Method, a.origin+arsenalMCPResource, bodyReader)
		if err != nil {
			return nil, err
		}
		for _, hdr := range mcpForwardedRequestHeaders {
			if val := r.Header.Get(hdr); val != "" {
				upReq.Header.Set(hdr, val)
			}
		}
		upReq.Header.Set("Authorization", "Bearer "+bearer)
		return proxyClient.Do(upReq)
	}

	resp, err := doUpstream(token)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "failed to reach Reapers Arsenal MCP")
		return
	}

	if resp.StatusCode == http.StatusUnauthorized {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		freshToken, refreshErr := a.refreshMCPAfter401(r.Context(), token)
		if refreshErr != nil {
			if s.Broker != nil {
				s.Broker.Publish(map[string]any{"type": "mcps_update", "action": "arsenal_disconnected"})
			}
			writeArsenalMCPError(w, arsenalHTTPError(http.StatusUnauthorized))
			return
		}
		token = freshToken
		resp, err = doUpstream(token)
		if err != nil {
			writeErr(w, http.StatusBadGateway, "failed to reach Reapers Arsenal MCP")
			return
		}
		if resp.StatusCode == http.StatusUnauthorized {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			a.clearMCPTokenIfMatches(token)
			if s.Broker != nil {
				s.Broker.Publish(map[string]any{"type": "mcps_update", "action": "arsenal_disconnected"})
			}
			writeArsenalMCPError(w, arsenalHTTPError(http.StatusUnauthorized))
			return
		}
	}
	defer resp.Body.Close()

	for _, hdr := range mcpForwardedResponseHeaders {
		if val := resp.Header.Get(hdr); val != "" {
			w.Header().Set(hdr, val)
		}
	}
	w.WriteHeader(resp.StatusCode)

	flusher, canFlush := w.(http.Flusher)
	if canFlush {
		flusher.Flush()
	}
	buf := make([]byte, 32*1024)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return
			}
			if canFlush {
				flusher.Flush()
			}
		}
		if readErr != nil {
			return
		}
	}
}
