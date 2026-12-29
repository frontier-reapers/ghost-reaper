package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	defaultArsenalOrigin = "https://arsenal-dev.reapers.win"
	arsenalCallbackPath  = "/oauth/arsenal/callback"
	arsenalAPIResource   = "/api"
	arsenalMCPResource   = "/api/mcp"
)

type arsenalGrant struct {
	pending       *arsenalConsent
	token         arsenalToken
	tokenClientID string
	expires       time.Time
}

type arsenalConnection struct {
	origin         string
	client         *http.Client
	mcpTransport   http.RoundTripper
	mcpProxySecret string
	mu             sync.Mutex // Serializes OAuth exchanges, including rotating refresh tokens.
	clientID, host string
	arsenalGrant   // Skills API grant (promoted fields preserve existing references).
	mcp            arsenalGrant
}

type arsenalConsent struct {
	state, verifier, redirect, scope string
	returnSkill                      string
	deadline                         time.Time
}

type arsenalToken struct {
	Access    string `json:"access_token"`
	Refresh   string `json:"refresh_token"`
	Type      string `json:"token_type"`
	Scope     string `json:"scope"`
	ExpiresIn int    `json:"expires_in"`
}

// ConfigureArsenal sets the OAuth issuer and default agent workspace before serving requests.
func (s *Server) ConfigureArsenal(origin, workspace string) error {
	s.skillsWorkspace = workspace
	origin = strings.TrimRight(strings.TrimSpace(origin), "/")
	if origin == "" {
		origin = defaultArsenalOrigin
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || origin != "https://"+u.Host {
		return errors.New("GHOST_REAPER_ARSENAL_ORIGIN must be an HTTPS origin without a path or credentials")
	}
	secret, err := oauthNonce()
	if err != nil {
		return err
	}
	var mcpTransport http.RoundTripper
	if dt, ok := http.DefaultTransport.(*http.Transport); ok {
		cloned := dt.Clone()
		cloned.ResponseHeaderTimeout = 60 * time.Second
		mcpTransport = cloned
	}
	s.arsenal = &arsenalConnection{
		origin:         origin,
		mcpTransport:   mcpTransport,
		mcpProxySecret: secret,
		client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}
	return nil
}

func (a *arsenalConnection) mcpRoundTripper() http.RoundTripper {
	if a.client != nil && a.client.Transport != nil {
		return a.client.Transport
	}
	if a.mcpTransport != nil {
		return a.mcpTransport
	}
	return http.DefaultTransport
}

func oauthNonce() (string, error) {
	data := make([]byte, 32)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

type arsenalHTTPError int

func (e arsenalHTTPError) Error() string { return fmt.Sprintf("Arsenal returned HTTP %d", e) }

func (a *arsenalConnection) request(ctx context.Context, method, path, contentType, bearer string, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, a.origin+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return arsenalHTTPError(resp.StatusCode)
	}
	if out != nil {
		const maxResponse = 1 << 20
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
		if err != nil {
			return err
		}
		if len(data) > maxResponse {
			return errors.New("Arsenal response too large")
		}
		return json.Unmarshal(data, out)
	}
	return nil
}

func (a *arsenalConnection) start(ctx context.Context, host string, publish bool, returnSkill string) (string, error) {
	scope := "skills:read"
	if publish {
		scope += " skills:write"
	}
	return a.startGrant(ctx, &a.arsenalGrant, host, a.origin+arsenalAPIResource, scope, "skills:write", publish, returnSkill)
}

func (a *arsenalConnection) startMCP(ctx context.Context, host string, write bool) (string, error) {
	scope := "mcp:read"
	if write {
		scope += " mcp:write"
	}
	return a.startGrant(ctx, &a.mcp, host, a.origin+arsenalMCPResource, scope, "mcp:write", write, "")
}

func (a *arsenalConnection) startGrant(ctx context.Context, g *arsenalGrant, host, resource, scope, writeScope string, upgrade bool, returnSkill string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if g.token.Access != "" && (!upgrade || hasScope(g.token.Scope, writeScope)) {
		return "", arsenalHTTPError(http.StatusConflict)
	}
	// Keep a read-only grant usable until write consent actually succeeds.
	state, err := oauthNonce()
	if err != nil {
		return "", err
	}
	verifier, err := oauthNonce()
	if err != nil {
		return "", err
	}
	redirect := "http://" + host + arsenalCallbackPath
	if a.clientID == "" || a.host != host {
		data, _ := json.Marshal(map[string]any{
			"client_name": "Ghost Reaper", "redirect_uris": []string{redirect}, "token_endpoint_auth_method": "none",
		})
		var registered struct {
			ClientID string `json:"client_id"`
		}
		if err := a.request(ctx, http.MethodPost, "/api/oauth/register", "application/json", "", bytes.NewReader(data), &registered); err != nil {
			return "", err
		}
		if registered.ClientID == "" {
			return "", errors.New("missing OAuth client ID")
		}
		a.clientID, a.host = registered.ClientID, host
	}
	g.pending = &arsenalConsent{state, verifier, redirect, scope, returnSkill, time.Now().Add(10 * time.Minute)}
	challenge := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type": {"code"}, "client_id": {a.clientID}, "redirect_uri": {redirect},
		"resource": {resource}, "scope": {scope}, "state": {state},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"},
	}
	return a.origin + "/oauth/authorize?" + q.Encode(), nil
}

func (a *arsenalConnection) exchange(ctx context.Context, form url.Values, clientID, scope string) error {
	return a.exchangeGrant(ctx, &a.arsenalGrant, form, clientID, a.origin+arsenalAPIResource, scope)
}

func (a *arsenalConnection) exchangeGrant(ctx context.Context, g *arsenalGrant, form url.Values, clientID, resource, scope string) error {
	form.Set("client_id", clientID)
	form.Set("resource", resource)
	var token arsenalToken
	if err := a.request(ctx, http.MethodPost, "/api/oauth/token", "application/x-www-form-urlencoded", "", strings.NewReader(form.Encode()), &token); err != nil {
		return err
	}
	if token.Access == "" || !strings.EqualFold(token.Type, "Bearer") || token.ExpiresIn < 1 || token.ExpiresIn > 86400 {
		return errors.New("invalid OAuth token response")
	}
	if token.Scope == "" {
		token.Scope = scope
	}
	g.token, g.tokenClientID = token, clientID
	g.expires = time.Now().Add(time.Duration(token.ExpiresIn) * time.Second)
	return nil
}

func (s *Server) handleArsenalCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	a := s.arsenal
	if a == nil {
		writeErr(w, http.StatusServiceUnavailable, "Arsenal is not configured")
		return
	}
	a.mu.Lock()
	q := r.URL.Query()
	state := q.Get("state")
	matchPending := func(p *arsenalConsent) bool {
		return p != nil && subtle.ConstantTimeCompare([]byte(state), []byte(p.state)) == 1
	}

	var (
		target   *arsenalGrant
		resource string
		isMCP    bool
	)
	switch {
	case matchPending(a.mcp.pending):
		target, resource, isMCP = &a.mcp, a.origin+arsenalMCPResource, true
	case matchPending(a.arsenalGrant.pending):
		target, resource, isMCP = &a.arsenalGrant, a.origin+arsenalAPIResource, false
	default:
		errFragment := "skills-auth-error"
		if a.mcp.pending != nil && a.arsenalGrant.pending == nil {
			errFragment = "mcps-auth-error"
		}
		a.mu.Unlock()
		// Clear OAuth query parameters from the browser via a local redirect.
		http.Redirect(w, r, "/#"+errFragment, http.StatusSeeOther)
		return
	}

	p := target.pending
	if time.Now().After(p.deadline) || r.Host != a.host || q.Get("iss") != a.origin {
		errFragment := "skills-auth-error"
		if isMCP {
			errFragment = "mcps-auth-error"
		}
		a.mu.Unlock()
		http.Redirect(w, r, "/#"+errFragment, http.StatusSeeOther)
		return
	}

	target.pending = nil
	fragment := "skills"
	errFragment := "skills-auth-error"
	if isMCP {
		fragment, errFragment = "mcps", "mcps-auth-error"
	}
	ok := q.Get("error") == "" && q.Get("code") != "" && a.exchangeGrant(r.Context(), target, url.Values{
		"grant_type": {"authorization_code"}, "code": {q.Get("code")},
		"code_verifier": {p.verifier}, "redirect_uri": {p.redirect},
	}, a.clientID, resource, p.scope) == nil
	if !ok {
		fragment = errFragment
	}
	if !isMCP && p.returnSkill != "" {
		fragment += "?local=" + url.QueryEscape(p.returnSkill)
	}
	a.mu.Unlock()

	if isMCP && ok && s.Broker != nil {
		s.Broker.Publish(map[string]any{"type": "mcps_update", "action": "arsenal_connected"})
	}
	http.Redirect(w, r, "/#"+fragment, http.StatusSeeOther)
}

func hasScope(scopes, wanted string) bool {
	for _, scope := range strings.Fields(scopes) {
		if scope == wanted {
			return true
		}
	}
	return false
}

func (a *arsenalConnection) access(ctx context.Context, scope string) (string, error) {
	return a.grantAccess(ctx, &a.arsenalGrant, a.origin+arsenalAPIResource, scope)
}

func (a *arsenalConnection) mcpAccess(ctx context.Context, scope string) (string, error) {
	return a.grantAccess(ctx, &a.mcp, a.origin+arsenalMCPResource, scope)
}

func (a *arsenalConnection) grantAccess(ctx context.Context, g *arsenalGrant, resource, scope string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if g.token.Access == "" {
		return "", arsenalHTTPError(http.StatusUnauthorized)
	}
	if time.Until(g.expires) < 15*time.Second && g.token.Refresh != "" {
		err := a.exchangeGrant(ctx, g, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {g.token.Refresh}}, g.tokenClientID, resource, g.token.Scope)
		if err != nil {
			// A lost response may have rotated the refresh token. Never replay it.
			g.token = arsenalToken{}
			return "", arsenalHTTPError(http.StatusUnauthorized)
		}
	}
	if time.Now().After(g.expires) {
		g.token = arsenalToken{}
		return "", arsenalHTTPError(http.StatusUnauthorized)
	}
	if !hasScope(g.token.Scope, scope) {
		return "", arsenalHTTPError(http.StatusForbidden)
	}
	return g.token.Access, nil
}

func (a *arsenalConnection) refreshMCPAfter401(ctx context.Context, failedToken string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.mcp.token.Access == "" {
		return "", arsenalHTTPError(http.StatusUnauthorized)
	}
	if a.mcp.token.Access != failedToken {
		if time.Now().After(a.mcp.expires) {
			a.mcp.token = arsenalToken{}
			return "", arsenalHTTPError(http.StatusUnauthorized)
		}
		return a.mcp.token.Access, nil
	}
	if a.mcp.token.Refresh == "" {
		a.mcp.token = arsenalToken{}
		return "", arsenalHTTPError(http.StatusUnauthorized)
	}
	if err := a.exchangeGrant(ctx, &a.mcp, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {a.mcp.token.Refresh}}, a.mcp.tokenClientID, a.origin+arsenalMCPResource, a.mcp.token.Scope); err != nil {
		// A lost response may have rotated the refresh token. Never replay it.
		a.mcp.token = arsenalToken{}
		return "", arsenalHTTPError(http.StatusUnauthorized)
	}
	return a.mcp.token.Access, nil
}

func (a *arsenalConnection) clearMCPTokenIfMatches(failedToken string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.mcp.token.Access == failedToken {
		a.mcp.token = arsenalToken{}
	}
}

func (a *arsenalConnection) mcpConnected() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.mcp.token.Access != "" && (a.mcp.token.Refresh != "" || time.Now().Before(a.mcp.expires))
}

func (a *arsenalConnection) mcpStatus() (connected, canWrite bool, scopes []string, origin, endpoint string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	origin = a.origin
	endpoint = a.origin + arsenalMCPResource
	if a.mcp.token.Access == "" || (a.mcp.token.Refresh == "" && !time.Now().Before(a.mcp.expires)) {
		return false, false, nil, origin, endpoint
	}
	scopes = strings.Fields(a.mcp.token.Scope)
	return true, hasScope(a.mcp.token.Scope, "mcp:write"), scopes, origin, endpoint
}

func (a *arsenalConnection) disconnect(ctx context.Context) error {
	return a.disconnectGrant(ctx, &a.arsenalGrant)
}

func (a *arsenalConnection) disconnectMCP(ctx context.Context) error {
	return a.disconnectGrant(ctx, &a.mcp)
}

func (a *arsenalConnection) disconnectGrant(ctx context.Context, g *arsenalGrant) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	t := g.token
	clientID := g.tokenClientID
	g.pending, g.token, g.tokenClientID, g.expires = nil, arsenalToken{}, "", time.Time{}
	token := t.Refresh
	if token == "" {
		token = t.Access
	}
	if token == "" {
		return nil
	}
	form := url.Values{"client_id": {clientID}, "token": {token}}
	return a.request(ctx, http.MethodPost, "/api/oauth/revoke", "application/x-www-form-urlencoded", "", strings.NewReader(form.Encode()), nil)
}

func (s *Server) handleArsenalConnection(w http.ResponseWriter, r *http.Request) {
	a := s.arsenal
	if a == nil {
		writeErr(w, http.StatusServiceUnavailable, "Arsenal is not configured")
		return
	}
	switch r.Method {
	case http.MethodGet:
		a.mu.Lock()
		defer a.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{
			"connected": a.token.Access != "", "can_publish": hasScope(a.token.Scope, "skills:write"),
			"origin": a.origin, "workspace": s.skillsWorkspace,
		})
	case http.MethodPost:
		body, err := readJSONBody(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		// Connecting from Skills requests both scopes unless explicitly asked for read-only access.
		publish := true
		if requested, ok := body["publish"].(bool); ok {
			publish = requested
		}
		// Use the actual loopback address reached by the browser (OAuth's desktop redirect format).
		addr, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
		if !ok || !addr.IP.IsLoopback() {
			writeErr(w, http.StatusBadRequest, "Open the dashboard directly on its loopback address to connect Arsenal")
			return
		}
		returnSkill, _ := body["local_skill"].(string)
		if !validSkillID(returnSkill) {
			returnSkill = ""
		}
		link, err := a.start(r.Context(), addr.String(), publish, returnSkill)
		if err != nil {
			writeArsenalError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"authorization_url": link})
	case http.MethodDelete:
		if err := a.disconnect(r.Context()); err != nil {
			writeErr(w, http.StatusBadGateway, "Disconnected locally, but Arsenal did not confirm revocation. Check Account → Connections in Arsenal.")
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"connected": false})
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func writeArsenalError(w http.ResponseWriter, err error) {
	var status arsenalHTTPError
	if errors.As(err, &status) {
		messages := map[int]string{
			400: "Arsenal rejected the request; check the skill fields or reconnect.",
			401: "Connect or reconnect to Reapers Arsenal from Skills.",
			403: "Arsenal denied access. Publishing requires write consent and a contributor character.",
			404: "Arsenal skill not found, or you do not own it for editing.",
			409: "That ID already exists, or Arsenal is already connected.",
			413: "Skill content exceeds the Arsenal size limit.",
			429: "Arsenal rate limit reached. Try again later.",
		}
		if msg := messages[int(status)]; msg != "" {
			writeErr(w, int(status), msg)
			return
		}
	}
	writeErr(w, http.StatusBadGateway, "Arsenal did not return a usable response. Check connectivity and reload before retrying a write.")
}
