package db

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestMCPServersCRUDAndValidation(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "mcps.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	// Empty initial list
	list, err := store.ListMCPServers(false)
	if err != nil {
		t.Fatalf("ListMCPServers: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("expected 0 initial mcp servers, got %d", len(list))
	}

	// Create stdio server
	stdioSrv, err := store.CreateMCPServer(MCPServerInput{
		Name:        "eve-frontier",
		Transport:   "stdio",
		Command:     "C:\\CCP\\EVE Frontier\\liminality\\bin64\\swarm.exe",
		Args:        []string{"--program", "Pi", "mcp"},
		Cwd:         "c:\\workspace\\project",
		Env:         map[string]string{"FOO": "bar"},
		Description: "Game control MCP",
	})
	if err != nil {
		t.Fatalf("CreateMCPServer stdio: %v", err)
	}
	if !stdioSrv.Enabled || stdioSrv.Transport != "stdio" {
		t.Fatalf("unexpected stdio server: %+v", stdioSrv)
	}
	if !reflect.DeepEqual(stdioSrv.Args, []string{"--program", "Pi", "mcp"}) {
		t.Fatalf("unexpected args: %+v", stdioSrv.Args)
	}
	if stdioSrv.Env["FOO"] != "bar" {
		t.Fatalf("unexpected env: %+v", stdioSrv.Env)
	}

	// Create http server (disabled)
	disabled := false
	httpSrv, err := store.CreateMCPServer(MCPServerInput{
		Name:      "example-intel",
		Transport: "http",
		URL:       "https://mcp.example.com/api/mcp",
		Headers:   map[string]string{"Authorization": "Bearer secret"},
		Enabled:   &disabled,
	})
	if err != nil {
		t.Fatalf("CreateMCPServer http: %v", err)
	}
	if httpSrv.Enabled || httpSrv.Transport != "http" || httpSrv.Headers["Authorization"] != "Bearer secret" {
		t.Fatalf("unexpected http server: %+v", httpSrv)
	}

	// onlyEnabled filter
	enabledList, err := store.ListMCPServers(true)
	if err != nil {
		t.Fatalf("ListMCPServers(true): %v", err)
	}
	if len(enabledList) != 1 || enabledList[0].Name != "eve-frontier" {
		t.Fatalf("expected only eve-frontier enabled, got %+v", enabledList)
	}

	// Case-insensitive GetMCPServerByName
	byName, err := store.GetMCPServerByName("EXAMPLE-INTEL")
	if err != nil || byName == nil || byName.ID != httpSrv.ID {
		t.Fatalf("GetMCPServerByName failed: %+v err=%v", byName, err)
	}

	// Partial update: enable http server
	updated, err := store.UpdateMCPServer(httpSrv.ID, map[string]any{"enabled": true})
	if err != nil {
		t.Fatalf("UpdateMCPServer enable: %v", err)
	}
	if !updated.Enabled || updated.URL != "https://mcp.example.com/api/mcp" {
		t.Fatalf("unexpected updated server: %+v", updated)
	}

	// Transport switch clears stale fields
	switched, err := store.UpdateMCPServer(stdioSrv.ID, map[string]any{
		"transport": "sse",
		"url":       "https://mcp.example.com/sse",
		"headers":   map[string]any{"X-Key": "val"},
	})
	if err != nil {
		t.Fatalf("UpdateMCPServer switch transport: %v", err)
	}
	if switched.Transport != "sse" || switched.Command != "" || len(switched.Args) != 0 || switched.Cwd != "" || len(switched.Env) != 0 {
		t.Fatalf("expected stdio fields cleared on transport switch, got %+v", switched)
	}
	if switched.URL != "https://mcp.example.com/sse" || switched.Headers["X-Key"] != "val" {
		t.Fatalf("expected sse url/headers set, got %+v", switched)
	}

	// Duplicate name rejected
	if _, err := store.CreateMCPServer(MCPServerInput{
		Name:      "example-intel",
		Transport: "http",
		URL:       "https://example.com/mcp",
	}); err == nil {
		t.Fatalf("expected duplicate name error")
	}

	// Validation errors
	invalidCases := []MCPServerInput{
		{Name: "", Transport: "stdio", Command: "echo"},
		{Name: "bad name!", Transport: "stdio", Command: "echo"},
		{Name: "missing-cmd", Transport: "stdio", Command: ""},
		{Name: "bad-url", Transport: "http", URL: "ftp://example.com/mcp"},
		{Name: "no-host", Transport: "http", URL: "https:///path"},
		{Name: "bad-transport", Transport: "grpc", Command: "echo"},
	}
	for i, tc := range invalidCases {
		if _, err := store.CreateMCPServer(tc); err == nil {
			t.Fatalf("case %d (%+v) expected validation error, got nil", i, tc)
		}
	}

	// Delete existing and missing
	deleted, err := store.DeleteMCPServer(httpSrv.ID)
	if err != nil || !deleted {
		t.Fatalf("DeleteMCPServer existing failed: deleted=%v err=%v", deleted, err)
	}
	deletedMissing, err := store.DeleteMCPServer(999999)
	if err != nil || deletedMissing {
		t.Fatalf("DeleteMCPServer missing expected false, got deleted=%v err=%v", deletedMissing, err)
	}
}

func TestMCPServerRedactionAndSecretPreservation(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "mcps_secrets.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	srv, err := store.CreateMCPServer(MCPServerInput{
		Name:      "secret-http",
		Transport: "http",
		URL:       "https://user:toppass@mcp.example.com/sse?api_key=xyz123&mode=fast",
		Headers: map[string]string{
			"Authorization": "Bearer secret-token",
			"X-Region":      "eu-west",
		},
	})
	if err != nil {
		t.Fatalf("CreateMCPServer: %v", err)
	}

	red := srv.Redacted()
	if red.Headers["Authorization"] != SecretMask || red.Headers["X-Region"] != SecretMask {
		t.Fatalf("expected all header values masked, got %+v", red.Headers)
	}
	if red.URL == srv.URL || !containsAll(red.URL, []string{"REDACTED", "mode=fast"}) {
		t.Fatalf("expected URL secrets masked while preserving non-secret params, got %q", red.URL)
	}

	// Update with masked values preserves stored secrets, rotates one, deletes omitted key
	updated, err := store.UpdateMCPServer(srv.ID, map[string]any{
		"url": red.URL,
		"headers": map[string]any{
			"Authorization": SecretMask,
			"X-New-Key":     "new-val",
		},
	})
	if err != nil {
		t.Fatalf("UpdateMCPServer: %v", err)
	}
	if updated.URL != srv.URL {
		t.Fatalf("expected masked URL submission to preserve stored URL %q, got %q", srv.URL, updated.URL)
	}
	if updated.Headers["Authorization"] != "Bearer secret-token" {
		t.Fatalf("expected masked header to preserve secret, got %q", updated.Headers["Authorization"])
	}
	if updated.Headers["X-New-Key"] != "new-val" {
		t.Fatalf("expected new header stored, got %+v", updated.Headers)
	}
	if _, stillHas := updated.Headers["X-Region"]; stillHas {
		t.Fatalf("expected omitted header X-Region to be deleted, got %+v", updated.Headers)
	}
}

func containsAll(hay string, needles []string) bool {
	for _, n := range needles {
		found := false
		for i := 0; i+len(n) <= len(hay); i++ {
			if hay[i:i+len(n)] == n {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
