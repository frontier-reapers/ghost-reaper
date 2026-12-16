package collector

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"ghost-reaper/internal/alerts"
)

func TestResolveCLIEnvAndPrecedence(t *testing.T) {
	noEnv := func(string) string { return "" }
	noneExist := func(string) bool { return false }

	// Explicit env override takes precedence: GHOSTPROTOCOL_CLI > ARMYOFONE_CLI
	got := resolveCLIWith(
		"windows",
		func(k string) string {
			if k == "GHOSTPROTOCOL_CLI" {
				return `D:\custom\ghostprotocol.exe`
			}
			if k == "ARMYOFONE_CLI" {
				return `D:\custom\armyofone.exe`
			}
			return ""
		},
		noneExist,
		"stillness",
	)
	if got != `D:\custom\ghostprotocol.exe` {
		t.Fatalf("expected GHOSTPROTOCOL_CLI override, got %q", got)
	}

	gotLegacy := resolveCLIWith(
		"windows",
		func(k string) string {
			if k == "ARMYOFONE_CLI" {
				return `D:\custom\armyofone.exe`
			}
			return ""
		},
		noneExist,
		"liminality",
	)
	if gotLegacy != `D:\custom\armyofone.exe` {
		t.Fatalf("expected ARMYOFONE_CLI fallback override, got %q", gotLegacy)
	}

	// Prefer ghostprotocol.exe over armyofone.exe on the requested server
	wantStillnessGP := filepath.Join(`C:\CCP\EVE Frontier`, "stillness", "bin64", "ghostprotocol.exe")
	wantStillnessAOO := filepath.Join(`C:\CCP\EVE Frontier`, "stillness", "bin64", "armyofone.exe")
	gotStillness := resolveCLIWith(
		"windows",
		noEnv,
		func(p string) bool { return p == wantStillnessGP || p == wantStillnessAOO },
		"stillness",
	)
	if gotStillness != wantStillnessGP {
		t.Fatalf("expected %q, got %q", wantStillnessGP, gotStillness)
	}

	// Fall back to other server when requested server is absent
	wantLiminalityGP := filepath.Join(`C:\CCP\EVE Frontier`, "liminality", "bin64", "ghostprotocol.exe")
	gotFallback := resolveCLIWith(
		"windows",
		noEnv,
		func(p string) bool { return p == wantLiminalityGP },
		"stillness",
	)
	if gotFallback != wantLiminalityGP {
		t.Fatalf("expected fallback %q, got %q", wantLiminalityGP, gotFallback)
	}

	// Empty serverName defaults to stillness over liminality
	gotDefault := resolveCLIWith(
		"windows",
		noEnv,
		func(p string) bool { return p == wantStillnessGP || p == wantLiminalityGP },
		"",
	)
	if gotDefault != wantStillnessGP {
		t.Fatalf("expected default empty serverName to prefer %q, got %q", wantStillnessGP, gotDefault)
	}
}

func TestIsClientHung(t *testing.T) {
	if IsClientHung(1010.0, 1000.0) {
		t.Fatal("10s delta should not be flagged hung")
	}
	if !IsClientHung(1020.0, 1000.0) {
		t.Fatal("20s heartbeat-over-game_tick delta should be flagged hung")
	}
	if IsClientHung(nil, 1000.0) || IsClientHung(1020.0, 0.0) {
		t.Fatal("missing or zero timestamps should not flag hung")
	}
}

func TestResolveCLIInfoAndServerInference(t *testing.T) {
	noEnv := func(string) string { return "" }
	wantStillnessGP := filepath.Join(`C:\CCP\EVE Frontier`, "stillness", "bin64", "ghostprotocol.exe")
	wantLiminalityGP := filepath.Join(`C:\CCP\EVE Frontier`, "liminality", "bin64", "ghostprotocol.exe")
	wantLiminalityAOO := filepath.Join(`C:\CCP\EVE Frontier`, "liminality", "bin64", "armyofone.exe")

	// Empty serverName honors EVE_FRONTIER_SERVER=liminality even when stillness exists.
	gotEnvSrv := resolveCLIInfoWith(
		"windows",
		func(k string) string {
			if k == "EVE_FRONTIER_SERVER" {
				return "liminality"
			}
			return ""
		},
		func(p string) bool { return p == wantStillnessGP || p == wantLiminalityGP },
		nil,
		"",
	)
	if gotEnvSrv.Path != wantLiminalityGP || gotEnvSrv.Server != "liminality" || gotEnvSrv.RequestedServer != "liminality" || !gotEnvSrv.Exists {
		t.Fatalf("expected liminality via EVE_FRONTIER_SERVER, got %+v", gotEnvSrv)
	}

	// Explicit serverName overrides EVE_FRONTIER_SERVER.
	gotExplicitSrv := resolveCLIInfoWith(
		"windows",
		func(k string) string {
			if k == "EVE_FRONTIER_SERVER" {
				return "stillness"
			}
			return ""
		},
		func(p string) bool { return p == wantStillnessGP || p == wantLiminalityGP },
		nil,
		"liminality",
	)
	if gotExplicitSrv.Path != wantLiminalityGP || gotExplicitSrv.Server != "liminality" || gotExplicitSrv.RequestedServer != "liminality" {
		t.Fatalf("expected explicit serverName to override EVE_FRONTIER_SERVER, got %+v", gotExplicitSrv)
	}

	// Fallback from stillness to liminality reports Server="liminality", RequestedServer="stillness".
	gotFallback := resolveCLIInfoWith(
		"windows",
		noEnv,
		func(p string) bool { return p == wantLiminalityAOO },
		nil,
		"stillness",
	)
	if gotFallback.Path != wantLiminalityAOO || gotFallback.Server != "liminality" || gotFallback.RequestedServer != "stillness" || !gotFallback.Exists {
		t.Fatalf("expected fallback to liminality armyofone.exe, got %+v", gotFallback)
	}

	// Both servers present: empty serverName selects stillness; "liminality" selects liminality.
	bothExist := func(p string) bool { return p == wantStillnessGP || p == wantLiminalityGP }
	if got := resolveCLIInfoWith("windows", noEnv, bothExist, nil, ""); got.Path != wantStillnessGP || got.Server != "stillness" {
		t.Fatalf("expected empty serverName to choose stillness when both exist, got %+v", got)
	}
	if got := resolveCLIInfoWith("windows", noEnv, bothExist, nil, "liminality"); got.Path != wantLiminalityGP || got.Server != "liminality" {
		t.Fatalf("expected liminality when requested and both exist, got %+v", got)
	}

	// lookPath fallback when standard install dirs are absent.
	gotLookPath := resolveCLIInfoWith(
		"windows",
		noEnv,
		func(string) bool { return false },
		func(bin string) (string, error) {
			if bin == "armyofone" {
				return `D:\tools\liminality\bin64\armyofone.exe`, nil
			}
			return "", osErrNotExist()
		},
		"stillness",
	)
	if gotLookPath.Path != `D:\tools\liminality\bin64\armyofone.exe` || gotLookPath.Server != "liminality" || !gotLookPath.Exists {
		t.Fatalf("expected lookPath fallback, got %+v", gotLookPath)
	}

	// InferServerFromCLIPath handles mixed separators and non-standard roots.
	if got := InferServerFromCLIPath(`C:\CCP\EVE Frontier\liminality\bin64\swarm.exe`, "stillness"); got != "liminality" {
		t.Fatalf("expected liminality inferred, got %q", got)
	}
	if got := InferServerFromCLIPath(`/mnt/c/CCP/EVE Frontier/nova/bin64/ghostprotocol.exe`, "stillness"); got != "nova" {
		t.Fatalf("expected nova inferred after EVE Frontier segment, got %q", got)
	}
	if got := InferServerFromCLIPath(`D:\custom\ghostprotocol.exe`, "liminality"); got != "liminality" {
		t.Fatalf("expected fallback liminality, got %q", got)
	}
}

func osErrNotExist() error {
	return filepath.ErrBadPattern
}

func TestCollectorStopCancelsBaseContextAndCommands(t *testing.T) {
	c := New(nil, `C:\nonexistent\ghostprotocol.exe`, "ghost-reaper", time.Second, nil)

	// Simulate Start() context lifecycle without spawning background polling loop.
	c.mu.Lock()
	c.running = true
	c.stopCh = make(chan struct{})
	c.stopCtx, c.stopCancel = context.WithCancel(context.Background())
	c.mu.Unlock()

	if err := c.baseContext().Err(); err != nil {
		t.Fatalf("expected active baseContext before Stop, got %v", err)
	}

	c.Stop()

	if err := c.baseContext().Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled after Stop, got %v", err)
	}
	if _, err := c.listClients(); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected listClients to abort with context.Canceled, got %v", err)
	}
	if _, err := c.callCommandWithArgs("Pilot", "ghost-reaper", "get_ship_state", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected callCommandWithArgs to abort with context.Canceled, got %v", err)
	}
}

func TestCollectorEventHelperProcess(t *testing.T) {
	if os.Getenv("GHOST_REAPER_EVENT_HELPER") != "1" {
		return
	}
	fmt.Println(`{"event":"attacked_by","time":"2026-12-13T12:00:00Z","payload":{"attacker_name":"Armilla"}}`)
	fmt.Println(`{"event":"status_effect_triggered","time":"2026-12-13T12:00:01Z","payload":{"effect":"heat"}}`)
	time.Sleep(5 * time.Second)
	os.Exit(0)
}

func TestCollectorLiveEventStreamAndStop(t *testing.T) {
	ev, ok := parseLiveEventLine(`{"event":"attacked_by","time":"2026-12-13T12:00:00Z","payload":{"attacker_name":"Mycena"}}`)
	if !ok || ev.Event != "attacked_by" || ev.Payload["attacker_name"] != "Mycena" {
		t.Fatalf("unexpected parseLiveEventLine output: ok=%v ev=%+v", ok, ev)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	c := New(nil, exe, "ghost-reaper", time.Second, nil)

	var (
		mu       sync.Mutex
		received []alerts.LiveEvent
	)
	c.SetAlertHooks(nil, func(charID, charName string, ev alerts.LiveEvent) {
		mu.Lock()
		received = append(received, ev)
		mu.Unlock()
	})
	c.eventCmdFn = func(ctx context.Context, charName, program string, events []string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, exe, "-test.run=TestCollectorEventHelperProcess")
		cmd.Env = append(os.Environ(), "GHOST_REAPER_EVENT_HELPER=1")
		return cmd
	}

	c.mu.Lock()
	c.running = true
	c.stopCh = make(chan struct{})
	c.stopCtx, c.stopCancel = context.WithCancel(context.Background())
	c.mu.Unlock()

	c.ensureEventStream("101", "Pilot01", "ghost-reaper")

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(received)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	c.Stop()

	mu.Lock()
	defer mu.Unlock()
	if len(received) < 2 || received[0].Event != "attacked_by" || received[1].Event != "status_effect_triggered" {
		t.Fatalf("expected 2 live events from stream, got %+v", received)
	}
}

func TestComputeSyncSnapshot(t *testing.T) {
	if got := computeSyncSnapshot(nil, time.Now(), 0, 0, 0, "mcp"); got != nil {
		t.Fatalf("expected nil snapshot when zero requests, got %+v", got)
	}

	cache := &charTelemetryCache{}
	t0 := time.Date(2026, 12, 15, 18, 0, 0, 0, time.UTC)

	// 10 successful requests in 1000ms => exact 10 Hz, 100.0 ms RTT
	snap1 := computeSyncSnapshot(cache, t0, 10, 0, 1000*time.Millisecond, "mcp")
	if snap1 == nil {
		t.Fatalf("expected non-nil sync snapshot")
	}
	if snap1["hz"] != 10.0 || snap1["sample_hz"] != 10.0 || snap1["avg_rtt_ms"] != 100.0 {
		t.Fatalf("unexpected 10Hz snapshot: %+v", snap1)
	}
	if snap1["requests_ok"] != 10 || snap1["requests_failed"] != 0 || snap1["transport"] != "mcp" || snap1["window_samples"] != 1 {
		t.Fatalf("unexpected metadata in snapshot: %+v", snap1)
	}

	// Second sample: 5 requests in 1000ms (5 Hz) within 30s window => rolling (10+5)/(2s) = 7.5 Hz
	snap2 := computeSyncSnapshot(cache, t0.Add(5*time.Second), 5, 0, 1000*time.Millisecond, "mcp")
	if snap2["sample_hz"] != 5.0 || snap2["hz"] != 7.5 || snap2["window_samples"] != 2 {
		t.Fatalf("unexpected rolling window snapshot: %+v", snap2)
	}

	// Partial failure reduces effective Hz: 3 ok, 2 failed in 1000ms => 3.0 Hz sample, 200ms RTT
	snap3 := computeSyncSnapshot(cache, t0.Add(10*time.Second), 3, 2, 1000*time.Millisecond, "mcp")
	if snap3["sample_hz"] != 3.0 || snap3["sample_rtt_ms"] != 200.0 || snap3["requests_failed"] != 2 {
		t.Fatalf("unexpected partial failure snapshot: %+v", snap3)
	}

	// Window age pruning (> 30s drops older samples)
	snap4 := computeSyncSnapshot(cache, t0.Add(45*time.Second), 8, 0, 800*time.Millisecond, "mcp")
	if snap4["window_samples"] != 1 || snap4["hz"] != 10.0 {
		t.Fatalf("expected old samples pruned after 30s, got %+v", snap4)
	}

	// Active stall (0 ok, >0 failed) immediately resets rolling window to 0.0 Hz
	snapStall := computeSyncSnapshot(cache, t0.Add(50*time.Second), 0, 4, 2000*time.Millisecond, "mcp")
	if snapStall["hz"] != 0.0 || snapStall["sample_hz"] != 0.0 || snapStall["window_samples"] != 1 {
		t.Fatalf("expected immediate 0 Hz on active stall, got %+v", snapStall)
	}
}

func TestCollectCharacterHungClientSyncZeroHz(t *testing.T) {
	c := New(nil, `C:\nonexistent\ghostprotocol.exe`, "ghost-reaper", time.Second, nil)
	c.mu.Lock()
	c.lastTransport = "mcp"
	c.mu.Unlock()

	cache := c.getOrCreateCharCache("101")
	c.mu.Lock()
	cache.syncWindow = []syncSamplePoint{{at: time.Now(), ok: 10, durationMs: 1000, transport: "mcp"}}
	c.mu.Unlock()

	snap := c.collectCharacter(map[string]any{
		"character_id":   "101",
		"character_name": "Pilot01",
		"heartbeat":      1050.0,
		"game_tick_at":   1000.0,
	}, "101", "Pilot01", false)

	if snap["client_hung"] != true {
		t.Fatalf("expected client_hung=true, got %+v", snap)
	}
	syncMap, ok := snap["sync"].(map[string]any)
	if !ok || syncMap["hz"] != 0.0 || syncMap["hung"] != true || syncMap["transport"] != "mcp" {
		t.Fatalf("expected 0Hz hung sync snapshot, got %+v", snap["sync"])
	}
	c.mu.Lock()
	winLen := len(cache.syncWindow)
	c.mu.Unlock()
	if winLen != 0 {
		t.Fatalf("expected syncWindow cleared on hung client, got len=%d", winLen)
	}
}
