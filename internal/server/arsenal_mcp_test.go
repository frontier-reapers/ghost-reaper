package server

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ghost-reaper/internal/db"
	"ghost-reaper/internal/runner"
)

func TestArsenalMCPOAuthAndProxy(t *testing.T) {
	var registered, challenge atomic.Value
	var refreshes, revokes, mcpCalls atomic.Int32
	var force401Once atomic.Bool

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
			writeJSON(w, http.StatusCreated, map[string]string{"client_id": "mcp-client"})
			return

		case "/api/oauth/token":
			if err := r.ParseForm(); err != nil || r.Form.Get("resource") != "https://"+r.Host+"/api/mcp" || r.Form.Get("client_id") != "mcp-client" {
				t.Errorf("bad token request: resource=%q client_id=%q", r.Form.Get("resource"), r.Form.Get("client_id"))
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			token := arsenalToken{Type: "Bearer", Access: "mcp-access-1", Refresh: "mcp-refresh-1", ExpiresIn: 900}
			switch r.Form.Get("grant_type") {
			case "refresh_token":
				n := refreshes.Add(1)
				if n == 1 {
					if r.Form.Get("refresh_token") != "mcp-refresh-1" {
						t.Errorf("first refresh got %q", r.Form.Get("refresh_token"))
					}
					token.Access, token.Refresh = "mcp-access-2", "mcp-refresh-2"
				} else {
					if r.Form.Get("refresh_token") != "mcp-refresh-2" {
						t.Errorf("second refresh got %q", r.Form.Get("refresh_token"))
					}
					token.Access, token.Refresh = "mcp-access-3", "mcp-refresh-3"
				}
			case "authorization_code":
				digest := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
				if r.Form.Get("code") != "mcp-code" || r.Form.Get("redirect_uri") != registered.Load() || base64.RawURLEncoding.EncodeToString(digest[:]) != challenge.Load() {
					t.Error("code exchange did not match PKCE authorization")
				}
			default:
				t.Errorf("unexpected grant_type: %q", r.Form.Get("grant_type"))
			}
			writeJSON(w, http.StatusOK, token)
			return

		case "/api/oauth/revoke":
			if err := r.ParseForm(); err != nil || r.Form.Get("client_id") != "mcp-client" || r.Form.Get("token") != "mcp-refresh-3" {
				t.Errorf("disconnect did not revoke latest rotated refresh token: %v", r.Form)
			}
			revokes.Add(1)
			w.WriteHeader(http.StatusOK)
			return

		case "/api/mcp":
			if r.Header.Get("Cookie") != "" {
				t.Error("local cookie leaked to upstream MCP")
			}
			auth := r.Header.Get("Authorization")
			if strings.Contains(auth, "local-secret") {
				t.Error("local proxy secret leaked to upstream MCP")
			}
			if force401Once.CompareAndSwap(true, false) {
				w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token", resource_metadata="https://evil.example/meta"`)
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"error":"invalid_token"}`)
				return
			}
			if auth != "Bearer mcp-access-1" && auth != "Bearer mcp-access-2" && auth != "Bearer mcp-access-3" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			mcpCalls.Add(1)
			switch r.Method {
			case http.MethodPost:
				body, _ := io.ReadAll(r.Body)
				if r.Header.Get("Mcp-Session-Id") != "sess-1" || r.Header.Get("MCP-Protocol-Version") != "2025-03-26" {
					t.Errorf("missing forwarded MCP headers: session=%q version=%q", r.Header.Get("Mcp-Session-Id"), r.Header.Get("MCP-Protocol-Version"))
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Mcp-Session-Id", "sess-1")
				w.Header().Set("MCP-Protocol-Version", "2025-03-26")
				w.Header().Set("Set-Cookie", "upstream_only=1")
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprintf(w, `{"ok":true,"auth":%q,"echo":%q}`, auth, string(body))
			case http.MethodGet:
				w.Header().Set("Content-Type", "text/event-stream")
				w.Header().Set("Cache-Control", "no-cache")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, "data: {\"event\":\"ping\"}\n\n")
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
			case http.MethodDelete:
				w.WriteHeader(http.StatusNoContent)
			default:
				w.WriteHeader(http.StatusMethodNotAllowed)
			}
		default:
			t.Errorf("unexpected upstream path: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	store, err := db.Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	srv := New(store, nil, nil, nil)
	if err := srv.ConfigureArsenal(upstream.URL, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	srv.arsenal.client.Transport = upstream.Client().Transport
	local := httptest.NewServer(srv)
	defer local.Close()
	srv.SetListenAddr(strings.TrimPrefix(local.URL, "http://"))
	if u, err := url.Parse(local.URL); err == nil {
		var port int
		_, _ = fmt.Sscanf(u.Port(), "%d", &port)
		srv.SetAllowedPort(port)
	}

	proxySecret := srv.arsenal.mcpProxySecret
	browser := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	call := func(method, path, data string, hdrs map[string]string, wantStatus int) (string, http.Header) {
		t.Helper()
		req, err := http.NewRequest(method, local.URL+path, strings.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if method != http.MethodGet && method != http.MethodDelete {
			req.Header.Set("Content-Type", "application/json")
		} else if strings.HasPrefix(path, "/api/") {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range hdrs {
			req.Header.Set(k, v)
		}
		req.AddCookie(&http.Cookie{Name: "local_only", Value: "private"})
		resp, err := browser.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != wantStatus {
			t.Fatalf("%s %s: got %d, want %d: %s (%v)", method, path, resp.StatusCode, wantStatus, body, err)
		}
		return string(body), resp.Header
	}

	// Disconnected state: config absent, status false, proxy rejects.
	if _, ok := srv.ManagedArsenalMCPConfig(); ok {
		t.Fatal("expected ManagedArsenalMCPConfig ok=false when disconnected")
	}
	statusBody, _ := call(http.MethodGet, "/api/arsenal/mcp/connection", "", nil, http.StatusOK)
	if !strings.Contains(statusBody, `"connected":false`) || strings.Contains(statusBody, proxySecret) {
		t.Fatalf("unexpected disconnected status: %s", statusBody)
	}

	// Proxy boundary checks before auth.
	call(http.MethodPut, arsenalMCPProxyPath, `{}`, map[string]string{"Authorization": "Bearer " + proxySecret}, http.StatusMethodNotAllowed)
	call(http.MethodPost, arsenalMCPProxyPath, `{}`, map[string]string{"Sec-Fetch-Site": "cross-site", "Authorization": "Bearer " + proxySecret}, http.StatusForbidden)
	call(http.MethodPost, arsenalMCPProxyPath, `{}`, map[string]string{"Origin": "https://evil.example", "Authorization": "Bearer " + proxySecret}, http.StatusForbidden)
	call(http.MethodPost, arsenalMCPProxyPath, `{}`, nil, http.StatusUnauthorized)
	call(http.MethodPost, arsenalMCPProxyPath, `{}`, map[string]string{"Authorization": "Bearer wrong-token"}, http.StatusUnauthorized)
	call(http.MethodPost, arsenalMCPProxyPath, `{}`, map[string]string{"Authorization": "Bearer " + proxySecret}, http.StatusUnauthorized)

	startConsent := func(body, wantScope string) url.Values {
		t.Helper()
		init, _ := call(http.MethodPost, "/api/arsenal/mcp/connection", body, nil, http.StatusOK)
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
		if q.Get("resource") != upstream.URL+"/api/mcp" || q.Get("scope") != wantScope || q.Get("code_challenge_method") != "S256" || q.Get("redirect_uri") != local.URL+arsenalCallbackPath {
			t.Fatalf("unexpected MCP authorize URL: %s", consent)
		}
		return url.Values{"state": {q.Get("state")}, "iss": {upstream.URL}, "code": {"mcp-code"}}
	}

	// Read-only grant first.
	ro := startConsent(`{"write":false}`, "mcp:read")
	_, hdrs := call(http.MethodGet, arsenalCallbackPath+"?"+url.Values{"state": {"bad"}, "iss": {upstream.URL}, "code": {"mcp-code"}}.Encode(), "", nil, http.StatusSeeOther)
	if hdrs.Get("Location") != "/#mcps-auth-error" {
		t.Fatalf("expected forged MCP callback -> /#mcps-auth-error, got %q", hdrs.Get("Location"))
	}
	_, hdrs = call(http.MethodGet, arsenalCallbackPath+"?"+ro.Encode(), "", nil, http.StatusSeeOther)
	if hdrs.Get("Location") != "/#mcps" {
		t.Fatalf("expected valid MCP callback -> /#mcps, got %q", hdrs.Get("Location"))
	}

	// Denied write upgrade preserves read-only grant.
	denied := startConsent(`{"write":true}`, "mcp:read mcp:write")
	denied.Set("error", "access_denied")
	_, hdrs = call(http.MethodGet, arsenalCallbackPath+"?"+denied.Encode(), "", nil, http.StatusSeeOther)
	if hdrs.Get("Location") != "/#mcps-auth-error" {
		t.Fatalf("expected denied callback -> /#mcps-auth-error, got %q", hdrs.Get("Location"))
	}
	statusBody, _ = call(http.MethodGet, "/api/arsenal/mcp/connection", "", nil, http.StatusOK)
	if !strings.Contains(statusBody, `"connected":true`) || !strings.Contains(statusBody, `"can_write":false`) {
		t.Fatalf("expected read-only grant preserved after denied upgrade: %s", statusBody)
	}

	// Upgrade to read+write.
	rw := startConsent(`{"write":true}`, "mcp:read mcp:write")
	_, hdrs = call(http.MethodGet, arsenalCallbackPath+"?"+rw.Encode(), "", nil, http.StatusSeeOther)
	if hdrs.Get("Location") != "/#mcps" {
		t.Fatalf("expected upgraded MCP callback -> /#mcps, got %q", hdrs.Get("Location"))
	}

	// Status and /api/mcps never leak tokens or proxy secret.
	statusBody, _ = call(http.MethodGet, "/api/arsenal/mcp/connection", "", nil, http.StatusOK)
	mcpsBody, _ := call(http.MethodGet, "/api/mcps", "", nil, http.StatusOK)
	for _, secret := range []string{"mcp-access-1", "mcp-refresh-1", proxySecret} {
		if strings.Contains(statusBody, secret) || strings.Contains(mcpsBody, secret) {
			t.Fatalf("secret %q leaked in API response", secret)
		}
	}
	if !strings.Contains(mcpsBody, `"name":"reapers-arsenal"`) || !strings.Contains(mcpsBody, `"managed":true`) {
		t.Fatalf("expected managed reapers-arsenal in /api/mcps: %s", mcpsBody)
	}

	// Managed config points to authenticated loopback proxy.
	cfg, ok := srv.ManagedArsenalMCPConfig()
	if !ok || cfg.Name != runner.ManagedArsenalMCPName || cfg.Transport != "http" || cfg.URL != local.URL+arsenalMCPProxyPath || cfg.Headers["Authorization"] != "Bearer "+proxySecret {
		t.Fatalf("unexpected ManagedArsenalMCPConfig: ok=%v cfg=%+v", ok, cfg)
	}

	proxyAuth := map[string]string{
		"Authorization":        "Bearer " + proxySecret,
		"Mcp-Session-Id":       "sess-1",
		"MCP-Protocol-Version": "2025-03-26",
	}

	// POST JSON-RPC succeeds and strips upstream Set-Cookie.
	postBody, postHdrs := call(http.MethodPost, arsenalMCPProxyPath, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, proxyAuth, http.StatusOK)
	if !strings.Contains(postBody, `"auth":"Bearer mcp-access-1"`) || !strings.Contains(postBody, `tools/list`) {
		t.Fatalf("unexpected proxy POST body: %s", postBody)
	}
	if postHdrs.Get("Mcp-Session-Id") != "sess-1" || postHdrs.Get("Set-Cookie") != "" {
		t.Fatalf("unexpected proxy POST headers: %+v", postHdrs)
	}

	// GET SSE stream works.
	sseBody, sseHdrs := call(http.MethodGet, arsenalMCPProxyPath, "", proxyAuth, http.StatusOK)
	if !strings.Contains(sseHdrs.Get("Content-Type"), "text/event-stream") || !strings.Contains(sseBody, `"event":"ping"`) {
		t.Fatalf("unexpected proxy SSE response: headers=%+v body=%s", sseHdrs, sseBody)
	}

	// Expired token transparently refreshes to mcp-access-2.
	srv.arsenal.mu.Lock()
	srv.arsenal.mcp.expires = time.Now().Add(-time.Second)
	srv.arsenal.mu.Unlock()
	postBody, _ = call(http.MethodPost, arsenalMCPProxyPath, `{"id":2}`, proxyAuth, http.StatusOK)
	if !strings.Contains(postBody, `"auth":"Bearer mcp-access-2"`) {
		t.Fatalf("expected refreshed token mcp-access-2, got: %s", postBody)
	}

	// Upstream 401 retries once after rotating refresh to mcp-access-3, replaying POST body.
	force401Once.Store(true)
	postBody, postHdrs = call(http.MethodPost, arsenalMCPProxyPath, `{"id":3}`, proxyAuth, http.StatusOK)
	if !strings.Contains(postBody, `"auth":"Bearer mcp-access-3"`) || !strings.Contains(postBody, `{\"id\":3}`) {
		t.Fatalf("expected 401-retried token mcp-access-3 and replayed body, got: %s", postBody)
	}
	if postHdrs.Get("WWW-Authenticate") != "" {
		t.Fatalf("unexpected leaked WWW-Authenticate header: %q", postHdrs.Get("WWW-Authenticate"))
	}

	// DELETE forwards cleanly.
	call(http.MethodDelete, arsenalMCPProxyPath, "", proxyAuth, http.StatusNoContent)

	// Disconnect revokes latest rotated refresh token and disables proxy.
	call(http.MethodDelete, "/api/arsenal/mcp/connection", "", nil, http.StatusOK)
	if _, ok := srv.ManagedArsenalMCPConfig(); ok {
		t.Fatal("expected ManagedArsenalMCPConfig ok=false after disconnect")
	}
	call(http.MethodPost, arsenalMCPProxyPath, `{"id":4}`, proxyAuth, http.StatusUnauthorized)

	if refreshes.Load() != 2 || revokes.Load() != 1 || mcpCalls.Load() != 5 {
		t.Fatalf("unexpected counts: refreshes=%d revokes=%d mcpCalls=%d", refreshes.Load(), revokes.Load(), mcpCalls.Load())
	}
}
