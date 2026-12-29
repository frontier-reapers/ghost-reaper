package runner

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func sampleMCPServers() []MCPServerConfig {
	return []MCPServerConfig{
		{
			Name:        "z-remote",
			Transport:   "http",
			URL:         "https://arsenal.example.com/mcp",
			Headers:     map[string]string{"Authorization": "Bearer supersecret"},
			Description: "Remote intel server",
		},
		{
			Name:        "a-local",
			Transport:   "stdio",
			Command:     "npx",
			Args:        []string{"-y", "@modelcontextprotocol/server-memory"},
			Cwd:         "/tmp/work",
			Env:         map[string]string{"API_KEY": "secret-val"},
			Description: "Local memory server",
		},
		{
			Name:      "b.sse",
			Transport: "sse",
			URL:       "https://sse.example.com/events",
			Headers:   map[string]string{"X-Token": "tok-123"},
		},
	}
}

func TestPrepareMCPForAllRunners(t *testing.T) {
	servers := sampleMCPServers()

	// Empty list is a no-op
	emptyPrep, err := prepareMCPForRunner("claude", nil)
	if err != nil {
		t.Fatalf("empty prepareMCPForRunner: %v", err)
	}
	if len(emptyPrep.ExtraArgs) != 0 || len(emptyPrep.ExtraEnv) != 0 || len(emptyPrep.ServerNames) != 0 {
		t.Fatalf("expected empty prep, got %+v", emptyPrep)
	}

	// 1. Claude
	t.Run("claude", func(t *testing.T) {
		prep, err := prepareMCPForRunner("claude", servers)
		if err != nil {
			t.Fatalf("prepareMCPForRunner(claude): %v", err)
		}
		if len(prep.ExtraArgs) != 2 || prep.ExtraArgs[0] != "--mcp-config" {
			t.Fatalf("unexpected claude ExtraArgs: %+v", prep.ExtraArgs)
		}
		cfgPath := prep.ExtraArgs[1]
		data, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatalf("read claude cfg: %v", err)
		}
		var parsed struct {
			MCPServers map[string]map[string]any `json:"mcpServers"`
		}
		if err := json.Unmarshal(data, &parsed); err != nil {
			t.Fatalf("unmarshal claude cfg: %v", err)
		}
		if parsed.MCPServers["a-local"]["command"] != "npx" {
			t.Fatalf("expected a-local command npx, got %+v", parsed.MCPServers["a-local"])
		}
		if parsed.MCPServers["z-remote"]["type"] != "http" || parsed.MCPServers["b.sse"]["type"] != "sse" {
			t.Fatalf("expected remote types preserved, got %+v", parsed.MCPServers)
		}
		spec, _ := LookupSpec("claude")
		built := spec.BuildArgs("hello", RunOptions{MCPArgs: prep.ExtraArgs})
		if !strings.Contains(strings.Join(built, " "), "--mcp-config "+cfgPath) {
			t.Fatalf("expected --mcp-config in claude args: %+v", built)
		}
		preview := buildCommandPreview(spec, redactedRunOptions(RunOptions{MCPArgs: prep.ExtraArgs}, prep))
		if strings.Contains(preview, cfgPath) || !strings.Contains(preview, "<ghost-reaper-mcps>") {
			t.Fatalf("unexpected claude redacted preview: %s", preview)
		}
		prep.Cleanup()
		if _, err := os.Stat(filepath.Dir(cfgPath)); !os.IsNotExist(err) {
			t.Fatalf("expected claude temp dir cleaned up")
		}
	})

	// 2. Codex (CODEX_HOME overlay; no secrets in CLI args)
	t.Run("codex", func(t *testing.T) {
		baseCodex := t.TempDir()
		if err := os.WriteFile(filepath.Join(baseCodex, "auth.json"), []byte(`{"token":"codex-auth"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		sessDir := filepath.Join(baseCodex, "sessions")
		if err := os.MkdirAll(sessDir, 0o755); err != nil {
			t.Fatal(err)
		}
		sessMarker := filepath.Join(sessDir, "s1.jsonl")
		if err := os.WriteFile(sessMarker, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		baseCfg := `model = "gpt-5.4"

[mcp_servers.z-remote]
enabled = false
url = "https://stale.example.com/mcp"

[mcp_servers.z-remote.http_headers]
Authorization = "Bearer stale"

[mcp_servers.existing-keep]
command = "echo"
`
		if err := os.WriteFile(filepath.Join(baseCodex, "config.toml"), []byte(baseCfg), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("CODEX_HOME", baseCodex)

		prep, err := prepareMCPForRunner("codex", servers)
		if err != nil {
			t.Fatalf("prepareMCPForRunner(codex): %v", err)
		}
		if len(prep.ExtraArgs) != 0 {
			t.Fatalf("expected no codex ExtraArgs (secrets must not be on CLI), got: %+v", prep.ExtraArgs)
		}
		if len(prep.ExtraEnv) != 1 || !strings.HasPrefix(prep.ExtraEnv[0], "CODEX_HOME=") {
			t.Fatalf("expected CODEX_HOME in ExtraEnv, got: %+v", prep.ExtraEnv)
		}
		tmpCodex := strings.TrimPrefix(prep.ExtraEnv[0], "CODEX_HOME=")
		authBytes, err := os.ReadFile(filepath.Join(tmpCodex, "auth.json"))
		if err != nil || !strings.Contains(string(authBytes), "codex-auth") {
			t.Fatalf("expected auth.json copied into CODEX_HOME overlay, err=%v", err)
		}
		if _, err := os.Stat(filepath.Join(tmpCodex, "sessions", "s1.jsonl")); err != nil {
			t.Fatalf("expected sessions subdir linked into CODEX_HOME overlay: %v", err)
		}
		cfgBytes, err := os.ReadFile(filepath.Join(tmpCodex, "config.toml"))
		if err != nil {
			t.Fatalf("read codex config.toml: %v", err)
		}
		cfgStr := string(cfgBytes)
		if !strings.Contains(cfgStr, `model = "gpt-5.4"`) || !strings.Contains(cfgStr, `[mcp_servers.existing-keep]`) {
			t.Fatalf("expected unrelated codex base config preserved, got:\n%s", cfgStr)
		}
		if strings.Contains(cfgStr, "stale.example.com") || strings.Contains(cfgStr, "Bearer stale") {
			t.Fatalf("expected overridden z-remote table replaced cleanly, got:\n%s", cfgStr)
		}
		if !strings.Contains(cfgStr, "[mcp_servers.a-local]") || !strings.Contains(cfgStr, "API_KEY = 'secret-val'") {
			t.Fatalf("expected stdio server & env in config.toml, got:\n%s", cfgStr)
		}
		if !strings.Contains(cfgStr, `[mcp_servers."b.sse"]`) || !strings.Contains(cfgStr, "Authorization = 'Bearer supersecret'") {
			t.Fatalf("expected remote server & headers in config.toml, got:\n%s", cfgStr)
		}

		spec, _ := LookupSpec("codex")
		built := spec.BuildArgs("", RunOptions{MCPArgs: prep.ExtraArgs})
		if built[len(built)-1] != "-" {
			t.Fatalf("expected codex stdin '-' to remain last arg, got: %+v", built)
		}
		joinedBuilt := strings.Join(built, " ")
		if strings.Contains(joinedBuilt, "supersecret") || strings.Contains(joinedBuilt, "secret-val") {
			t.Fatalf("secrets leaked into codex CLI args: %s", joinedBuilt)
		}
		preview := buildCommandPreview(spec, redactedRunOptions(RunOptions{MCPArgs: prep.ExtraArgs}, prep))
		if strings.Contains(preview, "supersecret") || strings.Contains(preview, "secret-val") {
			t.Fatalf("secrets leaked into codex command preview: %s", preview)
		}

		prep.Cleanup()
		if _, err := os.Stat(tmpCodex); !os.IsNotExist(err) {
			t.Fatalf("expected temp CODEX_HOME cleaned up")
		}
		if _, err := os.Stat(sessMarker); err != nil {
			t.Fatalf("expected original ~/.codex/sessions preserved after cleanup: %v", err)
		}
	})

	// 3. Pi (with existing agent dir, auth.json, subdirs, and safe cleanup)
	t.Run("pi", func(t *testing.T) {
		basePi := t.TempDir()
		if err := os.WriteFile(filepath.Join(basePi, "auth.json"), []byte(`{"token":"keep-me"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		extDir := filepath.Join(basePi, "extensions")
		if err := os.MkdirAll(extDir, 0o755); err != nil {
			t.Fatal(err)
		}
		extMarker := filepath.Join(extDir, "custom.js")
		if err := os.WriteFile(extMarker, []byte("// custom ext"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(basePi, "mcp.json"), []byte(`{"settings":{"idleTimeout":10},"mcpServers":{"existing-srv":{"command":"echo"}}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PI_CODING_AGENT_DIR", basePi)

		prep, err := prepareMCPForRunner("pi", servers)
		if err != nil {
			t.Fatalf("prepareMCPForRunner(pi): %v", err)
		}
		if len(prep.ExtraArgs) < 4 || prep.ExtraArgs[0] != "--agent-dir" || prep.ExtraArgs[2] != "--session-dir" {
			t.Fatalf("unexpected pi ExtraArgs: %+v", prep.ExtraArgs)
		}
		tmpPi := prep.ExtraArgs[1]
		authBytes, err := os.ReadFile(filepath.Join(tmpPi, "auth.json"))
		if err != nil || !strings.Contains(string(authBytes), "keep-me") {
			t.Fatalf("expected auth.json copied to temp pi dir, err=%v", err)
		}
		if _, err := os.Stat(filepath.Join(tmpPi, "extensions", "custom.js")); err != nil {
			t.Fatalf("expected extensions dir linked into temp pi dir: %v", err)
		}
		var piMCP map[string]any
		rawMCP, err := os.ReadFile(filepath.Join(tmpPi, "mcp.json"))
		if err != nil {
			t.Fatalf("read temp pi mcp.json: %v", err)
		}
		if err := json.Unmarshal(rawMCP, &piMCP); err != nil {
			t.Fatalf("unmarshal temp pi mcp.json: %v", err)
		}
		srvMap := piMCP["mcpServers"].(map[string]any)
		if _, ok := srvMap["existing-srv"]; !ok {
			t.Fatalf("expected existing-srv preserved in pi mcp.json")
		}
		if _, ok := srvMap["a-local"]; !ok {
			t.Fatalf("expected a-local injected in pi mcp.json")
		}
		spec, _ := LookupSpec("pi")
		built := spec.BuildArgs("do work", RunOptions{MCPArgs: prep.ExtraArgs})
		if built[len(built)-2] != "--" || built[len(built)-1] != "do work" {
			t.Fatalf("expected '--', prompt at end of pi args, got: %+v", built)
		}

		// Cleanup must remove temp dir and NOT delete files inside basePi/extensions
		prep.Cleanup()
		if _, err := os.Stat(tmpPi); !os.IsNotExist(err) {
			t.Fatalf("expected temp pi dir removed")
		}
		if _, err := os.Stat(extMarker); err != nil {
			t.Fatalf("cleanup MUST NOT delete user's real extension file: %v", err)
		}
	})

	// 4. Agy
	t.Run("agy", func(t *testing.T) {
		prep, err := prepareMCPForRunner("agy", servers)
		if err != nil {
			t.Fatalf("prepareMCPForRunner(agy): %v", err)
		}
		if len(prep.ExtraArgs) != 2 || prep.ExtraArgs[0] != "--add-dir" {
			t.Fatalf("unexpected agy ExtraArgs: %+v", prep.ExtraArgs)
		}
		tmpAgy := prep.ExtraArgs[1]
		for _, rel := range []string{
			filepath.Join(".agents", "mcp_config.json"),
			filepath.Join(".agents", "plugins", "ghost-reaper-mcps", "plugin.json"),
			filepath.Join(".agents", "plugins", "ghost-reaper-mcps", "mcp_config.json"),
			filepath.Join(".agents", "plugins", "ghost-reaper-mcps", "rules", "AGENTS.md"),
		} {
			if _, err := os.Stat(filepath.Join(tmpAgy, rel)); err != nil {
				t.Fatalf("expected %s to exist: %v", rel, err)
			}
		}
		prep.Cleanup()
		if _, err := os.Stat(tmpAgy); !os.IsNotExist(err) {
			t.Fatalf("expected temp agy dir removed")
		}
	})

	// 5. Gemini
	t.Run("gemini", func(t *testing.T) {
		baseSettings := filepath.Join(t.TempDir(), "sys-settings.json")
		if err := os.WriteFile(baseSettings, []byte(`{"theme":"dark","mcpServers":{"preexisting":{"command":"cat"}}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GEMINI_CLI_SYSTEM_SETTINGS_PATH", baseSettings)

		prep, err := prepareMCPForRunner("gemini", servers)
		if err != nil {
			t.Fatalf("prepareMCPForRunner(gemini): %v", err)
		}
		if len(prep.ExtraEnv) != 1 || !strings.HasPrefix(prep.ExtraEnv[0], "GEMINI_CLI_SYSTEM_SETTINGS_PATH=") {
			t.Fatalf("unexpected gemini ExtraEnv: %+v", prep.ExtraEnv)
		}
		settingsPath := strings.TrimPrefix(prep.ExtraEnv[0], "GEMINI_CLI_SYSTEM_SETTINGS_PATH=")
		raw, err := os.ReadFile(settingsPath)
		if err != nil {
			t.Fatalf("read gemini settings: %v", err)
		}
		var parsed map[string]any
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Fatalf("unmarshal gemini settings: %v", err)
		}
		if parsed["theme"] != "dark" {
			t.Fatalf("expected existing theme setting preserved")
		}
		srvMap := parsed["mcpServers"].(map[string]any)
		if _, ok := srvMap["preexisting"]; !ok {
			t.Fatalf("expected preexisting server preserved")
		}
		zRemote := srvMap["z-remote"].(map[string]any)
		if zRemote["httpUrl"] != "https://arsenal.example.com/mcp" {
			t.Fatalf("expected httpUrl for gemini http server, got %+v", zRemote)
		}
		bSSE := srvMap["b.sse"].(map[string]any)
		if bSSE["url"] != "https://sse.example.com/events" {
			t.Fatalf("expected url for gemini sse server, got %+v", bSSE)
		}
		prep.Cleanup()
	})

	// 6. OpenCode
	t.Run("opencode", func(t *testing.T) {
		t.Setenv("OPENCODE_CONFIG_CONTENT", `{"model":"test/m","mcp":{"old":{"type":"local","command":["echo"]}}}`)
		prep, err := prepareMCPForRunner("opencode", servers)
		if err != nil {
			t.Fatalf("prepareMCPForRunner(opencode): %v", err)
		}
		if len(prep.ExtraEnv) != 1 || !strings.HasPrefix(prep.ExtraEnv[0], "OPENCODE_CONFIG_CONTENT=") {
			t.Fatalf("unexpected opencode ExtraEnv: %+v", prep.ExtraEnv)
		}
		raw := strings.TrimPrefix(prep.ExtraEnv[0], "OPENCODE_CONFIG_CONTENT=")
		var parsed map[string]any
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			t.Fatalf("unmarshal opencode json: %v", err)
		}
		mcpMap := parsed["mcp"].(map[string]any)
		if _, ok := mcpMap["old"]; !ok {
			t.Fatalf("expected old mcp preserved in opencode")
		}
		local := mcpMap["a-local"].(map[string]any)
		if local["type"] != "local" || !reflect.DeepEqual(local["command"], []any{"npx", "-y", "@modelcontextprotocol/server-memory"}) {
			t.Fatalf("unexpected opencode local entry: %+v", local)
		}
		remote := mcpMap["z-remote"].(map[string]any)
		if remote["type"] != "remote" || remote["url"] != "https://arsenal.example.com/mcp" {
			t.Fatalf("unexpected opencode remote entry: %+v", remote)
		}
	})

	// 7. Grok
	t.Run("grok", func(t *testing.T) {
		t.Setenv("GROK_CONFIG", `{"mcp_servers":{"old":{"command":"echo"}}}`)
		prep, err := prepareMCPForRunner("grok", servers)
		if err != nil {
			t.Fatalf("prepareMCPForRunner(grok): %v", err)
		}
		if len(prep.ExtraEnv) != 1 || !strings.HasPrefix(prep.ExtraEnv[0], "GROK_CONFIG=") {
			t.Fatalf("unexpected grok ExtraEnv: %+v", prep.ExtraEnv)
		}
		raw := strings.TrimPrefix(prep.ExtraEnv[0], "GROK_CONFIG=")
		var parsed map[string]any
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			t.Fatalf("unmarshal grok json: %v", err)
		}
		mcpMap := parsed["mcp_servers"].(map[string]any)
		if _, ok := mcpMap["old"]; !ok || mcpMap["a-local"] == nil || mcpMap["z-remote"] == nil {
			t.Fatalf("unexpected grok mcp_servers: %+v", mcpMap)
		}
	})
}

func TestManagerMCPInjectionLifecycle(t *testing.T) {
	mgr := newTestManager(t, "decision_turn1")

	var capturedDirs []string
	var startOpts RunOptions
	var resumeOpts RunOptions

	mgr.SetMCPServersProvider(func() ([]MCPServerConfig, error) {
		return []MCPServerConfig{
			{
				Name:      "example-intel",
				Transport: "http",
				URL:       "https://arsenal.example.com/mcp",
				Headers:   map[string]string{"Authorization": "Bearer topsecret"},
			},
		}, nil
	})

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mgr.cmdFn = func(spec RunnerSpec, binPath, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		startOpts = opts
		if len(opts.MCPArgs) >= 2 {
			capturedDirs = append(capturedDirs, opts.MCPArgs[1])
		}
		cmd := exec.Command(exe, "-test.run=TestHelperProcess", "--", prompt)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GHOST_REAPER_TEST_HELPER=decision_turn1")
		configureCmd(cmd)
		return cmd
	}
	mgr.resumeCmdFn = func(spec RunnerSpec, binPath, sessionID, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		resumeOpts = opts
		if len(opts.MCPArgs) >= 2 {
			capturedDirs = append(capturedDirs, opts.MCPArgs[1])
		}
		cmd := exec.Command(exe, "-test.run=TestHelperProcess", "--", sessionID, prompt)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GHOST_REAPER_TEST_HELPER=decision_turn2")
		configureCmd(cmd)
		return cmd
	}

	run, err := mgr.StartRun(StartRequest{
		RunnerID:      "agy",
		Prompt:        "Check intel",
		CharacterName: "Pilot01",
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	if !reflect.DeepEqual(run.MCPServers, []string{"example-intel"}) {
		t.Fatalf("expected MCPServers [example-intel], got %+v", run.MCPServers)
	}
	if len(startOpts.MCPArgs) != 2 || startOpts.MCPArgs[0] != "--add-dir" {
		t.Fatalf("expected --add-dir passed to cmdFn, got %+v", startOpts.MCPArgs)
	}
	if strings.Contains(run.CommandPreview, "topsecret") {
		t.Fatalf("secret leaked in CommandPreview: %s", run.CommandPreview)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cur, ok := mgr.GetRun(run.ID)
		if ok && cur.Status == "completed" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	// Temp dir should be cleaned up after turn 1 completes
	if len(capturedDirs) != 1 {
		t.Fatalf("expected 1 captured temp dir after turn 1, got %d", len(capturedDirs))
	}
	if _, err := os.Stat(capturedDirs[0]); !os.IsNotExist(err) {
		t.Fatalf("expected turn 1 temp dir %s to be cleaned up", capturedDirs[0])
	}

	// Reply should re-prepare MCP cleanly
	if _, err := mgr.ReplyRun(run.ID, ReplyRequest{Message: "Yes"}); err != nil {
		t.Fatalf("ReplyRun: %v", err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cur, ok := mgr.GetRun(run.ID)
		if ok && cur.Status == "completed" && cur.TurnCount == 2 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if len(resumeOpts.MCPArgs) != 2 || resumeOpts.MCPArgs[0] != "--add-dir" {
		t.Fatalf("expected --add-dir passed to resumeCmdFn, got %+v", resumeOpts.MCPArgs)
	}
	if len(capturedDirs) != 2 {
		t.Fatalf("expected 2 captured temp dirs after turn 2, got %d", len(capturedDirs))
	}
	if _, err := os.Stat(capturedDirs[1]); !os.IsNotExist(err) {
		t.Fatalf("expected turn 2 temp dir %s to be cleaned up", capturedDirs[1])
	}
}

func TestBuildManagedEVEMCPServer(t *testing.T) {
	if _, ok := BuildManagedEVEMCPServer("", "ghost-reaper", "stillness", "Pilot01"); ok {
		t.Fatalf("expected empty cliPath to return ok=false")
	}

	srv, ok := BuildManagedEVEMCPServer(`C:\CCP\EVE Frontier\stillness\bin64\ghostprotocol.exe`, "", "stillness", "Pilot01")
	if !ok {
		t.Fatalf("expected ok=true for valid cliPath")
	}
	if srv.Name != ManagedEVEMCPName || srv.Transport != "stdio" {
		t.Fatalf("unexpected managed server metadata: %+v", srv)
	}
	if !reflect.DeepEqual(srv.Args, []string{"--program", "ghost-reaper", "mcp"}) {
		t.Fatalf("expected default ghost-reaper args, got %+v", srv.Args)
	}
	if !strings.Contains(srv.Description, "program: ghost-reaper") || !strings.Contains(srv.Description, "server: stillness") || !strings.Contains(srv.Description, "character: Pilot01") {
		t.Fatalf("unexpected managed description: %q", srv.Description)
	}

	explicit, ok := BuildManagedEVEMCPServer("/usr/local/bin/ghostprotocol", "custom-prog", "liminality", "")
	if !ok || !reflect.DeepEqual(explicit.Args, []string{"--program", "custom-prog", "mcp"}) {
		t.Fatalf("expected custom-prog args, got ok=%v srv=%+v", ok, explicit)
	}
}

func TestPrepareMCPForAgyAuthoritativeRulesAndProgramEnv(t *testing.T) {
	eveSrv, ok := BuildManagedEVEMCPServer(`C:\CCP\EVE Frontier\stillness\bin64\ghostprotocol.exe`, "paired-prog", "stillness", "Pilot01")
	if !ok {
		t.Fatal("BuildManagedEVEMCPServer failed")
	}
	prep, err := prepareMCPForRunnerWithContext("agy", []MCPServerConfig{eveSrv}, "Pilot01")
	if err != nil {
		t.Fatalf("prepareMCPForRunnerWithContext(agy): %v", err)
	}
	defer prep.Cleanup()

	if !reflect.DeepEqual(prep.ProgramEnv, []string{"GHOSTPROTOCOL_PROGRAM=paired-prog", "ARMYOFONE_PROGRAM=paired-prog"}) {
		t.Fatalf("unexpected ProgramEnv: %+v", prep.ProgramEnv)
	}
	if len(prep.ExtraArgs) != 2 || prep.ExtraArgs[0] != "--add-dir" {
		t.Fatalf("unexpected ExtraArgs: %+v", prep.ExtraArgs)
	}
	rulesBytes, err := os.ReadFile(filepath.Join(prep.ExtraArgs[1], ".agents", "plugins", "ghost-reaper-mcps", "rules", "AGENTS.md"))
	if err != nil {
		t.Fatalf("read agy rules/AGENTS.md: %v", err)
	}
	rules := string(rulesBytes)
	for _, needle := range []string{
		"ghost-reaper-mcps_eve-frontier",
		"Bound paired program: `paired-prog`",
		"Target character: `Pilot01`",
		"use_character(character=\"Pilot01\")",
		"NEVER** use a globally configured `eve-frontier`",
	} {
		if !strings.Contains(rules, needle) {
			t.Fatalf("expected %q in agy rules:\n%s", needle, rules)
		}
	}
}

func TestBuildManagedArsenalMCPServerAndAgyRules(t *testing.T) {
	if _, ok := BuildManagedArsenalMCPServer("", "secret", "https://arsenal-dev.reapers.win", "mcp:read"); ok {
		t.Fatal("expected empty proxyURL to return ok=false")
	}
	if _, ok := BuildManagedArsenalMCPServer("http://127.0.0.1:8787/mcp/reapers-arsenal", "", "https://arsenal-dev.reapers.win", "mcp:read"); ok {
		t.Fatal("expected empty proxyToken to return ok=false")
	}

	const proxySecret = "super-secret-proxy-token"
	srv, ok := BuildManagedArsenalMCPServer("http://127.0.0.1:8787/mcp/reapers-arsenal", proxySecret, "https://arsenal-dev.reapers.win", "mcp:read mcp:write")
	if !ok {
		t.Fatal("expected ok=true for valid Arsenal MCP config")
	}
	if srv.Name != ManagedArsenalMCPName || srv.Transport != "http" || srv.URL != "http://127.0.0.1:8787/mcp/reapers-arsenal" {
		t.Fatalf("unexpected managed Arsenal server: %+v", srv)
	}
	if srv.Headers["Authorization"] != "Bearer "+proxySecret {
		t.Fatalf("unexpected Authorization header: %+v", srv.Headers)
	}
	if !reflect.DeepEqual(srv.Scopes, []string{"mcp:read", "mcp:write"}) {
		t.Fatalf("unexpected Scopes: %+v", srv.Scopes)
	}

	// agy receives the full quick guide via rules/AGENTS.md, not PromptPrefix.
	prep, err := prepareMCPForRunnerWithContext("agy", []MCPServerConfig{srv}, "Pilot01")
	if err != nil {
		t.Fatalf("prepareMCPForRunnerWithContext(agy): %v", err)
	}
	defer prep.Cleanup()
	if prep.PromptPrefix != "" {
		t.Fatalf("expected empty PromptPrefix for agy, got:\n%s", prep.PromptPrefix)
	}
	rulesBytes, err := os.ReadFile(filepath.Join(prep.ExtraArgs[1], ".agents", "plugins", "ghost-reaper-mcps", "rules", "AGENTS.md"))
	if err != nil {
		t.Fatalf("read agy rules/AGENTS.md: %v", err)
	}
	rules := string(rulesBytes)
	for _, needle := range []string{
		"Authoritative Reapers Arsenal MCP",
		"ghost-reaper-mcps_reapers-arsenal",
		"search_systems",
		"includePosition=true",
		"list_cast_assemblies",
		"search_kills",
		"list_industry_yields",
		"submit_system_survey",
		".agents/skills/reapers-arsenal/SKILL.md",
	} {
		if !strings.Contains(rules, needle) {
			t.Fatalf("expected %q in agy rules:\n%s", needle, rules)
		}
	}
	if strings.Contains(rules, proxySecret) || strings.Contains(rules, "Authorization") {
		t.Fatalf("proxy secret must never appear in agy rules:\n%s", rules)
	}

	// Read-only grant tailors guidance for agy.
	roSrv, ok := BuildManagedArsenalMCPServer("http://127.0.0.1:8787/mcp/reapers-arsenal", proxySecret, "https://arsenal-dev.reapers.win", "mcp:read")
	if !ok {
		t.Fatal("BuildManagedArsenalMCPServer(ro) failed")
	}
	roAgy, err := prepareMCPForRunnerWithContext("agy", []MCPServerConfig{roSrv}, "Pilot01")
	if err != nil {
		t.Fatalf("prepareMCPForRunnerWithContext(agy ro): %v", err)
	}
	defer roAgy.Cleanup()
	roRulesBytes, err := os.ReadFile(filepath.Join(roAgy.ExtraArgs[1], ".agents", "plugins", "ghost-reaper-mcps", "rules", "AGENTS.md"))
	if err != nil {
		t.Fatalf("read agy ro rules/AGENTS.md: %v", err)
	}
	roRules := string(roRulesBytes)
	if !strings.Contains(roRules, "read-only (`mcp:read`)") || strings.Contains(roRules, "Contributing intel back") {
		t.Fatalf("expected read-only guidance in agy ro rules:\n%s", roRules)
	}

	// Non-agy runners receive PromptPrefix with the quick guide (read+write and read-only).
	for _, runnerID := range []string{"claude", "codex", "pi", "gemini", "opencode", "grok"} {
		t.Run("prefix_"+runnerID, func(t *testing.T) {
			rwPrep, err := prepareMCPForRunnerWithContext(runnerID, []MCPServerConfig{srv}, "Pilot01")
			if err != nil {
				t.Fatalf("prepareMCPForRunnerWithContext(%s rw): %v", runnerID, err)
			}
			defer rwPrep.Cleanup()
			for _, needle := range []string{
				"## Reapers Arsenal MCP (`reapers-arsenal`)",
				"whoami",
				"search_systems",
				"list_connections",
				"list_accepted_sitreps",
				"list_fittings",
				"submit_system_survey",
				".agents/skills/reapers-arsenal/SKILL.md",
			} {
				if !strings.Contains(rwPrep.PromptPrefix, needle) {
					t.Fatalf("%s rw PromptPrefix missing %q:\n%s", runnerID, needle, rwPrep.PromptPrefix)
				}
			}
			if strings.Contains(rwPrep.PromptPrefix, proxySecret) || strings.Contains(rwPrep.PromptPrefix, "Authorization") {
				t.Fatalf("%s PromptPrefix leaked proxy secret:\n%s", runnerID, rwPrep.PromptPrefix)
			}

			roPrep, err := prepareMCPForRunnerWithContext(runnerID, []MCPServerConfig{roSrv}, "Pilot01")
			if err != nil {
				t.Fatalf("prepareMCPForRunnerWithContext(%s ro): %v", runnerID, err)
			}
			defer roPrep.Cleanup()
			if !strings.Contains(roPrep.PromptPrefix, "read-only (`mcp:read`)") || strings.Contains(roPrep.PromptPrefix, "Contributing intel back") {
				t.Fatalf("%s ro PromptPrefix missing read-only guidance:\n%s", runnerID, roPrep.PromptPrefix)
			}

			nonePrep, err := prepareMCPForRunnerWithContext(runnerID, []MCPServerConfig{{Name: "other", Transport: "stdio", Command: "echo"}}, "Pilot01")
			if err != nil {
				t.Fatalf("prepareMCPForRunnerWithContext(%s none): %v", runnerID, err)
			}
			defer nonePrep.Cleanup()
			if nonePrep.PromptPrefix != "" {
				t.Fatalf("%s expected empty PromptPrefix without reapers-arsenal, got:\n%s", runnerID, nonePrep.PromptPrefix)
			}
		})
	}
}

func TestCharacterMCPServersProviderAndProgramEnv(t *testing.T) {
	mgr := newTestManager(t, "decision_turn1")

	var seenChars []string
	var startOpts RunOptions
	var resumeOpts RunOptions

	mgr.SetCharacterMCPServersProvider(func(charName string) ([]MCPServerConfig, error) {
		seenChars = append(seenChars, charName)
		srv, _ := BuildManagedEVEMCPServer("ghostprotocol.exe", "prog-"+charName, "stillness", charName)
		return []MCPServerConfig{srv}, nil
	})

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mgr.cmdFn = func(spec RunnerSpec, binPath, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		startOpts = opts
		cmd := exec.Command(exe, "-test.run=TestHelperProcess", "--", prompt)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GHOST_REAPER_TEST_HELPER=decision_turn1")
		configureCmd(cmd)
		return cmd
	}
	mgr.resumeCmdFn = func(spec RunnerSpec, binPath, sessionID, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		resumeOpts = opts
		cmd := exec.Command(exe, "-test.run=TestHelperProcess", "--", sessionID, prompt)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GHOST_REAPER_TEST_HELPER=decision_turn2")
		configureCmd(cmd)
		return cmd
	}

	run, err := mgr.StartRun(StartRequest{
		RunnerID:      "agy",
		Prompt:        "Check ship",
		CharacterName: "Pilot01",
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cur, ok := mgr.GetRun(run.ID)
		if ok && cur.Status == "completed" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	if _, err := mgr.ReplyRun(run.ID, ReplyRequest{Message: "Yes"}); err != nil {
		t.Fatalf("ReplyRun: %v", err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cur, ok := mgr.GetRun(run.ID)
		if ok && cur.Status == "completed" && cur.TurnCount == 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	if !reflect.DeepEqual(seenChars, []string{"Pilot01", "Pilot01"}) {
		t.Fatalf("expected character name passed on StartRun and ReplyRun, got %+v", seenChars)
	}
	hasProgEnv := func(env []string, want string) bool {
		for _, kv := range env {
			if kv == want {
				return true
			}
		}
		return false
	}
	if !hasProgEnv(startOpts.ExtraEnv, "GHOSTPROTOCOL_PROGRAM=prog-Pilot01") {
		t.Fatalf("expected GHOSTPROTOCOL_PROGRAM=prog-Pilot01 in StartRun ExtraEnv, got %+v", startOpts.ExtraEnv)
	}
	if !hasProgEnv(resumeOpts.ExtraEnv, "GHOSTPROTOCOL_PROGRAM=prog-Pilot01") {
		t.Fatalf("expected GHOSTPROTOCOL_PROGRAM=prog-Pilot01 in ReplyRun ExtraEnv, got %+v", resumeOpts.ExtraEnv)
	}
}
