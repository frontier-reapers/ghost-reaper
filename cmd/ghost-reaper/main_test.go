package main

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"ghost-reaper/internal/collector"
	"ghost-reaper/internal/db"
	"ghost-reaper/internal/runner"
)

func TestValidateLoopbackHost(t *testing.T) {
	allowed := []string{
		"127.0.0.1",
		"127.0.0.2",
		"::1",
		"[::1]",
		"localhost",
		"LOCALHOST",
	}
	for _, host := range allowed {
		if err := validateLoopbackHost(host); err != nil {
			t.Errorf("expected loopback host %q to be allowed, got: %v", host, err)
		}
	}

	rejected := []string{
		"",
		"0.0.0.0",
		"::",
		"192.168.1.50",
		"10.0.0.1",
		"evil.example.com",
		"127.0.0.1.evil.com",
	}
	for _, host := range rejected {
		if err := validateLoopbackHost(host); err == nil {
			t.Errorf("expected non-loopback host %q to be rejected", host)
		}
	}
}

func TestDefaultEVEServer(t *testing.T) {
	t.Setenv("EVE_FRONTIER_SERVER", "")
	if got := defaultEVEServer(); got != "stillness" {
		t.Fatalf("expected default server stillness, got %q", got)
	}

	t.Setenv("EVE_FRONTIER_SERVER", "  LiMiNaLiTy ")
	if got := defaultEVEServer(); got != "liminality" {
		t.Fatalf("expected EVE_FRONTIER_SERVER liminality, got %q", got)
	}
}

func TestBuildRunnerEVEEnv(t *testing.T) {
	gotWithCLI := buildRunnerEVEEnv("liminality", `C:\CCP\EVE Frontier\liminality\bin64\ghostprotocol.exe`, "ghost-reaper", true)
	wantWithCLI := []string{
		"EVE_FRONTIER_SERVER=liminality",
		`GHOSTPROTOCOL_CLI=C:\CCP\EVE Frontier\liminality\bin64\ghostprotocol.exe`,
		`ARMYOFONE_CLI=C:\CCP\EVE Frontier\liminality\bin64\ghostprotocol.exe`,
		"GHOSTPROTOCOL_PROGRAM=ghost-reaper",
		"ARMYOFONE_PROGRAM=ghost-reaper",
	}
	if !reflect.DeepEqual(gotWithCLI, wantWithCLI) {
		t.Fatalf("buildRunnerEVEEnv(exportCLI=true) = %v, want %v", gotWithCLI, wantWithCLI)
	}

	gotNoExport := buildRunnerEVEEnv("stillness", `C:\CCP\EVE Frontier\stillness\bin64\ghostprotocol.exe`, "", false)
	wantNoExport := []string{
		"EVE_FRONTIER_SERVER=stillness",
	}
	if !reflect.DeepEqual(gotNoExport, wantNoExport) {
		t.Fatalf("buildRunnerEVEEnv(exportCLI=false) = %v, want %v", gotNoExport, wantNoExport)
	}
}

func TestRunShutdownStepLogsWaitingHeartbeatAndDone(t *testing.T) {
	var (
		mu   sync.Mutex
		logs []string
	)
	logf := func(format string, args ...any) {
		mu.Lock()
		logs = append(logs, fmt.Sprintf(format, args...))
		mu.Unlock()
	}

	runShutdownStep(logf, "telemetry collector to stop", 15*time.Millisecond, func() {
		time.Sleep(55 * time.Millisecond)
	})

	mu.Lock()
	snapshot := append([]string(nil), logs...)
	mu.Unlock()

	if len(snapshot) < 3 {
		t.Fatalf("expected Waiting, Still waiting heartbeat(s), and Done logs, got %v", snapshot)
	}
	if snapshot[0] != "Waiting for telemetry collector to stop..." {
		t.Fatalf("unexpected first log: %q", snapshot[0])
	}
	hasHeartbeat := false
	for _, entry := range snapshot[1 : len(snapshot)-1] {
		if strings.HasPrefix(entry, "Still waiting for telemetry collector to stop (") {
			hasHeartbeat = true
			break
		}
	}
	if !hasHeartbeat {
		t.Fatalf("expected at least one Still waiting heartbeat log, got %v", snapshot)
	}
	last := snapshot[len(snapshot)-1]
	if !strings.HasPrefix(last, "Done: telemetry collector to stop (") {
		t.Fatalf("unexpected final log: %q", last)
	}
}

func TestBuildEffectiveMCPServers(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	cliPath := `C:\CCP\EVE Frontier\stillness\bin64\ghostprotocol.exe`

	// 1. Empty cliPath -> does not inject managed entry.
	none, err := buildEffectiveMCPServers(store, nil, "", "stillness", "ghost-reaper", "Pilot01", nil)
	if err != nil {
		t.Fatalf("buildEffectiveMCPServers(empty cli): %v", err)
	}
	if len(none) != 0 {
		t.Fatalf("expected no servers when cliPath is empty, got %+v", none)
	}

	// 2. Empty mcp_servers + valid CLI, unpaired -> falls back to explicitProgram / ghost-reaper.
	unpaired, err := buildEffectiveMCPServers(store, nil, cliPath, "stillness", "", "Pilot01", nil)
	if err != nil {
		t.Fatalf("buildEffectiveMCPServers(unpaired): %v", err)
	}
	if len(unpaired) != 1 || unpaired[0].Name != runner.ManagedEVEMCPName || !reflect.DeepEqual(unpaired[0].Args, []string{"--program", "ghost-reaper", "mcp"}) {
		t.Fatalf("expected default managed eve-frontier server, got %+v", unpaired)
	}

	explicitOnly, err := buildEffectiveMCPServers(store, nil, cliPath, "liminality", "custom-explicit", "Pilot01", nil)
	if err != nil {
		t.Fatalf("buildEffectiveMCPServers(explicit): %v", err)
	}
	if len(explicitOnly) != 1 || !reflect.DeepEqual(explicitOnly[0].Args, []string{"--program", "custom-explicit", "mcp"}) {
		t.Fatalf("expected explicit program args, got %+v", explicitOnly)
	}

	// 3. Paired character overrides explicitProgram.
	now := "2026-12-16T18:00:00Z"
	if _, err := store.UpsertPairing("1000000001", "Pilot01", "paired-prog", collector.DefaultPairScopes, "paired", &now, nil); err != nil {
		t.Fatalf("upsert pairing: %v", err)
	}
	paired, err := buildEffectiveMCPServers(store, nil, cliPath, "stillness", "custom-explicit", "Pilot01", nil)
	if err != nil {
		t.Fatalf("buildEffectiveMCPServers(paired): %v", err)
	}
	if len(paired) != 1 || !reflect.DeepEqual(paired[0].Args, []string{"--program", "paired-prog", "mcp"}) {
		t.Fatalf("expected paired-prog args, got %+v", paired)
	}

	// 4. User-created eve-frontier (enabled) overrides managed entry without duplicating.
	enabled := true
	userSrv, err := store.CreateMCPServer(db.MCPServerInput{
		Name:      "eve-frontier",
		Transport: "stdio",
		Command:   "custom-cli.exe",
		Args:      []string{"--program", "user-prog", "mcp"},
		Enabled:   &enabled,
	})
	if err != nil {
		t.Fatalf("create user eve-frontier: %v", err)
	}
	overridden, err := buildEffectiveMCPServers(store, nil, cliPath, "stillness", "", "Pilot01", nil)
	if err != nil {
		t.Fatalf("buildEffectiveMCPServers(overridden): %v", err)
	}
	if len(overridden) != 1 || overridden[0].Command != "custom-cli.exe" {
		t.Fatalf("expected single user-overridden eve-frontier entry, got %+v", overridden)
	}

	// 5. User-created eve-frontier (disabled) suppresses managed injection.
	if _, err := store.UpdateMCPServer(userSrv.ID, map[string]any{"enabled": false}); err != nil {
		t.Fatalf("disable user eve-frontier: %v", err)
	}
	suppressed, err := buildEffectiveMCPServers(store, nil, cliPath, "stillness", "", "Pilot01", nil)
	if err != nil {
		t.Fatalf("buildEffectiveMCPServers(suppressed): %v", err)
	}
	if len(suppressed) != 0 {
		t.Fatalf("expected disabled user eve-frontier to suppress managed injection, got %+v", suppressed)
	}

	// 6. Managed Reapers Arsenal MCP is injected when provided and not overridden.
	arsenalCfg, ok := runner.BuildManagedArsenalMCPServer("http://127.0.0.1:8787/mcp/reapers-arsenal", "proxy-tok", "https://arsenal-dev.reapers.win", "mcp:read mcp:write")
	if !ok {
		t.Fatal("BuildManagedArsenalMCPServer failed")
	}
	withArsenal, err := buildEffectiveMCPServers(store, nil, cliPath, "stillness", "", "Pilot01", &arsenalCfg)
	if err != nil {
		t.Fatalf("buildEffectiveMCPServers(with arsenal): %v", err)
	}
	if len(withArsenal) != 1 || withArsenal[0].Name != runner.ManagedArsenalMCPName || withArsenal[0].URL != arsenalCfg.URL {
		t.Fatalf("expected managed reapers-arsenal injected, got %+v", withArsenal)
	}

	// 7. User-created reapers-arsenal (enabled) overrides managed entry without duplicating.
	userArsenal, err := store.CreateMCPServer(db.MCPServerInput{
		Name:      "reapers-arsenal",
		Transport: "http",
		URL:       "https://custom-arsenal.example.com/api/mcp",
		Enabled:   &enabled,
	})
	if err != nil {
		t.Fatalf("create user reapers-arsenal: %v", err)
	}
	overriddenArsenal, err := buildEffectiveMCPServers(store, nil, cliPath, "stillness", "", "Pilot01", &arsenalCfg)
	if err != nil {
		t.Fatalf("buildEffectiveMCPServers(overridden arsenal): %v", err)
	}
	if len(overriddenArsenal) != 1 || overriddenArsenal[0].URL != "https://custom-arsenal.example.com/api/mcp" {
		t.Fatalf("expected user-overridden reapers-arsenal entry, got %+v", overriddenArsenal)
	}

	// 8. User-created reapers-arsenal (disabled) suppresses managed injection.
	if _, err := store.UpdateMCPServer(userArsenal.ID, map[string]any{"enabled": false}); err != nil {
		t.Fatalf("disable user reapers-arsenal: %v", err)
	}
	suppressedArsenal, err := buildEffectiveMCPServers(store, nil, cliPath, "stillness", "", "Pilot01", &arsenalCfg)
	if err != nil {
		t.Fatalf("buildEffectiveMCPServers(suppressed arsenal): %v", err)
	}
	if len(suppressedArsenal) != 0 {
		t.Fatalf("expected disabled user reapers-arsenal to suppress managed injection, got %+v", suppressedArsenal)
	}
}
