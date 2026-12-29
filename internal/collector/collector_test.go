package collector

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ghost-reaper/internal/alerts"
	"ghost-reaper/internal/db"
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
	wantStillnessGP := `C:\CCP\EVE Frontier\stillness\bin64\ghostprotocol.exe`
	wantStillnessAOO := `C:\CCP\EVE Frontier\stillness\bin64\armyofone.exe`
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
	wantLiminalityGP := `C:\CCP\EVE Frontier\liminality\bin64\ghostprotocol.exe`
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
	wantStillnessGP := `C:\CCP\EVE Frontier\stillness\bin64\ghostprotocol.exe`
	wantLiminalityGP := `C:\CCP\EVE Frontier\liminality\bin64\ghostprotocol.exe`
	wantLiminalityAOO := `C:\CCP\EVE Frontier\liminality\bin64\armyofone.exe`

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

	snap, _ := c.collectCharacter(map[string]any{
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

func TestCollectorBackoffAndCircuitBreaker(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "collector.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	var nowMu sync.Mutex
	curTime := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	advance := func(d time.Duration) {
		nowMu.Lock()
		curTime = curTime.Add(d)
		nowMu.Unlock()
	}

	var listCalls atomic.Int32
	var listErr error = errors.New("ghostprotocol list failed: pipe error")
	var clients []map[string]any

	c := New(store, `C:\nonexistent\ghostprotocol.exe`, "ghost-reaper", 5*time.Second, nil)
	c.mu.Lock()
	c.now = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return curTime
	}
	c.listClientsFn = func() ([]map[string]any, error) {
		listCalls.Add(1)
		if listErr != nil {
			return nil, listErr
		}
		return clients, nil
	}
	c.mu.Unlock()

	expectedBackoffs := []time.Duration{
		5 * time.Second,
		10 * time.Second,
		20 * time.Second,
		40 * time.Second,
	}

	for i, wantWait := range expectedBackoffs {
		res := c.PollOnce()
		if res["ok"] != false || res["circuit_open"] != false {
			t.Fatalf("failure %d: unexpected poll result %+v", i+1, res)
		}
		if res["consecutive_failures"] != i+1 {
			t.Fatalf("failure %d: expected consecutive_failures=%d, got %v", i+1, i+1, res["consecutive_failures"])
		}
		if res["backoff_seconds"] != int(wantWait/time.Second) {
			t.Fatalf("failure %d: expected backoff_seconds=%d, got %v", i+1, int(wantWait/time.Second), res["backoff_seconds"])
		}

		// Calling PollOnce before nextRetryAt must not spawn listClientsFn.
		advance(wantWait - time.Second)
		callsBefore := listCalls.Load()
		skipped := c.PollOnce()
		if skipped["backing_off"] != true || listCalls.Load() != callsBefore {
			t.Fatalf("failure %d: expected PollOnce during backoff to skip CLI call, got %+v (calls %d -> %d)", i+1, skipped, callsBefore, listCalls.Load())
		}
		advance(time.Second)
	}

	// 5th consecutive failure opens the circuit breaker.
	res5 := c.PollOnce()
	if res5["circuit_open"] != true || res5["consecutive_failures"] != 5 {
		t.Fatalf("expected circuit_open=true on 5th failure, got %+v", res5)
	}

	st := c.Status()
	if st["circuit_open"] != true || st["consecutive_failures"] != 5 || st["max_failures"] != 5 {
		t.Fatalf("unexpected status with open circuit: %+v", st)
	}
	if st["circuit_error"] == nil || st["next_retry_at"] != nil {
		t.Fatalf("expected circuit_error set and next_retry_at nil, got %+v", st)
	}

	// Even hours later, PollOnce stays parked while circuit is open.
	advance(2 * time.Hour)
	callsWhenOpen := listCalls.Load()
	blocked := c.PollOnce()
	if blocked["circuit_open"] != true || listCalls.Load() != callsWhenOpen {
		t.Fatalf("expected PollOnce to stay blocked while circuit is open, got %+v", blocked)
	}

	// Rearm resets circuit state; subsequent healthy PollOnce resets counters.
	listErr = nil
	clients = nil
	rearmSt := c.Rearm()
	if rearmSt["circuit_open"] != false || rearmSt["consecutive_failures"] != 0 {
		t.Fatalf("expected Rearm to clear circuit state, got %+v", rearmSt)
	}
	okRes := c.PollOnce()
	if okRes["ok"] != true {
		t.Fatalf("expected PollOnce after Rearm to succeed, got %+v", okRes)
	}
	if listCalls.Load() != callsWhenOpen+1 {
		t.Fatalf("expected exactly 1 listClients call after Rearm, got %d -> %d", callsWhenOpen, listCalls.Load())
	}

	// Verify PollNow also re-arms an open circuit synchronously.
	listErr = errors.New("broken again")
	for i := 0; i < 5; i++ {
		_ = c.PollOnce()
		advance(time.Minute)
	}
	if c.Status()["circuit_open"] != true {
		t.Fatalf("expected circuit open before PollNow test")
	}
	listErr = nil
	manualRes := c.PollNow()
	if manualRes["ok"] != true || c.Status()["circuit_open"] != false || c.Status()["consecutive_failures"] != 0 {
		t.Fatalf("expected PollNow to re-arm and succeed, got res=%+v status=%+v", manualRes, c.Status())
	}
}

func TestCollectorTransportAndNotPairedShortCircuit(t *testing.T) {
	if !isCLITransportFailure(context.DeadlineExceeded, nil, nil, "") {
		t.Fatalf("expected DeadlineExceeded to classify as transport failure")
	}
	if !isCLITransportFailure(nil, errors.New("exit status 1"), nil, "Access is denied / DLL missing") {
		t.Fatalf("expected non-JSON exit error to classify as transport failure")
	}
	if !isCLITransportFailure(nil, errors.New("exit status 1"), map[string]any{
		"data": map[string]any{"code": "pipe_error"},
	}, "pipe broken") {
		t.Fatalf("expected pipe_error JSON to classify as transport failure")
	}
	if isCLITransportFailure(nil, errors.New("exit status 1"), map[string]any{
		"error": map[string]any{"message": "NotInSpace"},
	}, "NotInSpace") {
		t.Fatalf("expected valid JSON command refusal not to classify as transport failure")
	}
	if isCLITransportFailure(nil, errors.New("exit status 1"), nil, "character is not_paired with program") {
		t.Fatalf("expected not_paired error not to classify as transport failure")
	}

	// Transport failure short-circuits after 2 consecutive failures in collectCharacter.
	c := New(nil, `C:\nonexistent\ghostprotocol.exe`, "ghost-reaper", 5*time.Second, nil)
	var cmdCalls atomic.Int32
	c.mu.Lock()
	c.listClientsFn = func() ([]map[string]any, error) {
		return []map[string]any{{"character_id": "101", "character_name": "Pilot01"}}, nil
	}
	c.callCommandFn = func(character, program, command string, arguments map[string]any) (map[string]any, rpcCallMetric, error) {
		cmdCalls.Add(1)
		return nil, rpcCallMetric{Duration: 5 * time.Millisecond, Transport: "cli", TransportErr: true}, errors.New("cli crashed")
	}
	c.mu.Unlock()

	res := c.PollOnce()
	if res["ok"] != false || res["consecutive_failures"] != 1 {
		t.Fatalf("expected poll failure on total character transport failure, got %+v", res)
	}
	if got := cmdCalls.Load(); got != 2 {
		t.Fatalf("expected short-circuit after 2 transport calls, got %d calls", got)
	}

	// not_paired short-circuits after 1 call and does NOT trip collector failure backoff.
	c2 := New(nil, `C:\nonexistent\ghostprotocol.exe`, "ghost-reaper", 5*time.Second, nil)
	var cmdCalls2 atomic.Int32
	c2.mu.Lock()
	c2.listClientsFn = func() ([]map[string]any, error) {
		return []map[string]any{{"character_id": "101", "character_name": "Pilot01"}}, nil
	}
	c2.callCommandFn = func(character, program, command string, arguments map[string]any) (map[string]any, rpcCallMetric, error) {
		cmdCalls2.Add(1)
		return nil, rpcCallMetric{Duration: 2 * time.Millisecond, Transport: "cli", TransportErr: false}, errors.New("not_paired")
	}
	c2.mu.Unlock()

	res2 := c2.PollOnce()
	if res2["ok"] != true {
		t.Fatalf("expected not_paired not to trip collector failure backoff, got %+v", res2)
	}
	if got := cmdCalls2.Load(); got != 1 {
		t.Fatalf("expected not_paired short-circuit after 1 call, got %d calls", got)
	}
	if st2 := c2.Status(); st2["consecutive_failures"] != 0 || st2["circuit_open"] != false {
		t.Fatalf("expected 0 consecutive failures for not_paired, got %+v", st2)
	}
}

func TestCollectorEventFailHelperProcess(t *testing.T) {
	if os.Getenv("GHOST_REAPER_EVENT_FAIL_HELPER") != "1" {
		return
	}
	os.Exit(1)
}

func TestCollectorEventStreamCircuitBreaker(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	c := New(nil, exe, "ghost-reaper", time.Second, nil)
	var spawns atomic.Int32
	c.SetAlertHooks(nil, func(charID, charName string, ev alerts.LiveEvent) {})
	c.mu.Lock()
	c.eventBackoffInitial = 10 * time.Millisecond
	c.eventBackoffMax = 40 * time.Millisecond
	c.eventMaxFailures = 3
	c.eventHealthyWindow = 30 * time.Second
	c.eventCmdFn = func(ctx context.Context, charName, program string, events []string) *exec.Cmd {
		spawns.Add(1)
		cmd := exec.CommandContext(ctx, exe, "-test.run=TestCollectorEventFailHelperProcess")
		cmd.Env = append(os.Environ(), "GHOST_REAPER_EVENT_FAIL_HELPER=1")
		return cmd
	}
	c.running = true
	c.stopCh = make(chan struct{})
	c.stopCtx, c.stopCancel = context.WithCancel(context.Background())
	c.mu.Unlock()
	defer c.Stop()

	c.ensureEventStream("101", "Pilot01", "ghost-reaper")

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if st := c.Status(); st["event_streams_tripped"] == 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	if st := c.Status(); st["event_streams_tripped"] != 1 {
		t.Fatalf("expected event_streams_tripped=1 after 3 rapid failures, got %+v", st)
	}
	if got := spawns.Load(); got != 3 {
		t.Fatalf("expected exactly 3 event stream spawns before tripping, got %d", got)
	}

	// Subsequent ensureEventStream calls must not respawn a tripped stream.
	c.ensureEventStream("101", "Pilot01", "ghost-reaper")
	time.Sleep(40 * time.Millisecond)
	if got := spawns.Load(); got != 3 {
		t.Fatalf("expected no respawn while stream is tripped, got %d", got)
	}

	// Rearm clears tripped event stream entries.
	rearmSt := c.Rearm()
	if rearmSt["event_streams_tripped"] != 0 {
		t.Fatalf("expected Rearm to clear event_streams_tripped, got %+v", rearmSt)
	}
}

func TestMCPPoolExponentialCooldownAndReset(t *testing.T) {
	pool := newMCPPool()
	base := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	wantCooldowns := []time.Duration{
		30 * time.Second,
		60 * time.Second,
		120 * time.Second,
		240 * time.Second,
		300 * time.Second,
		300 * time.Second,
	}

	now := base
	pool.mu.Lock()
	for i, want := range wantCooldowns {
		pool.recordFailureLocked(now)
		pool.recordFailureLocked(now.Add(time.Second))
		got := pool.disabledUntil.Sub(now.Add(time.Second))
		if got != want {
			pool.mu.Unlock()
			t.Fatalf("trip %d: expected cooldown %v, got %v", i+1, want, got)
		}
		now = pool.disabledUntil.Add(time.Second)
	}
	pool.mu.Unlock()

	pool.ResetBackoff()
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if !pool.disabledUntil.IsZero() || pool.consecutiveTrips != 0 || len(pool.failures) != 0 {
		t.Fatalf("expected ResetBackoff to clear MCP cooldown state, got disabledUntil=%v trips=%d failures=%d",
			pool.disabledUntil, pool.consecutiveTrips, len(pool.failures))
	}
}

func TestResolveProgramForCharacter(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	// No pairings: explicit program wins; empty falls back to DefaultProgram.
	if got := ResolveProgramForCharacter(store, "custom-prog", "Pilot01"); got != "custom-prog" {
		t.Fatalf("expected explicit custom-prog, got %q", got)
	}
	if got := ResolveProgramForCharacter(store, "", "Pilot01"); got != DefaultProgram {
		t.Fatalf("expected DefaultProgram %q, got %q", DefaultProgram, got)
	}

	now := "2026-12-16T18:00:00Z"
	if _, err := store.UpsertPairing("101", "Pilot01", "paired-prog", DefaultPairScopes, "paired", &now, nil); err != nil {
		t.Fatalf("upsert paired: %v", err)
	}
	if _, err := store.UpsertPairing("102", "DisconnectedPilot", "stale-prog", DefaultPairScopes, "disconnected", nil, nil); err != nil {
		t.Fatalf("upsert disconnected: %v", err)
	}

	// Paired character row overrides explicitProgram and DefaultProgram (case-insensitive).
	if got := ResolveProgramForCharacter(store, "explicit-prog", "pilot01"); got != "paired-prog" {
		t.Fatalf("expected paired-prog for matched character, got %q", got)
	}

	// Disconnected character row is ignored and falls back to explicitProgram or DefaultProgram.
	if got := ResolveProgramForCharacter(store, "explicit-prog", "DisconnectedPilot"); got != "explicit-prog" {
		t.Fatalf("expected explicit-prog for disconnected character, got %q", got)
	}
	if got := ResolveProgramForCharacter(store, "", "DisconnectedPilot"); got != DefaultProgram {
		t.Fatalf("expected DefaultProgram for disconnected character without explicit, got %q", got)
	}

	// Empty charName uses explicitProgram if set, else latest paired row, else DefaultProgram.
	if got := ResolveProgramForCharacter(store, "explicit-prog", ""); got != "explicit-prog" {
		t.Fatalf("expected explicit-prog for empty charName, got %q", got)
	}
	if got := ResolveProgramForCharacter(store, "", ""); got != "paired-prog" {
		t.Fatalf("expected latest paired-prog for empty charName without explicit, got %q", got)
	}
}

func TestCollectorProgramForCharacter(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	now := "2026-12-16T18:00:00Z"
	if _, err := store.UpsertPairing("101", "Pilot01", "db-paired", DefaultPairScopes, "paired", &now, nil); err != nil {
		t.Fatalf("upsert pairing: %v", err)
	}

	c := New(store, "", "cfg-prog", 5*time.Second, nil)
	c.rememberResolvedProgram("CachedPilot", "cached-prog")

	if got := c.ProgramForCharacter("Pilot01"); got != "db-paired" {
		t.Fatalf("expected db-paired, got %q", got)
	}
	if got := c.ProgramForCharacter("CachedPilot"); got != "cached-prog" {
		t.Fatalf("expected cached-prog, got %q", got)
	}
	if got := c.ProgramForCharacter("UnknownPilot"); got != "cfg-prog" {
		t.Fatalf("expected cfg-prog fallback, got %q", got)
	}
	if got := c.ProgramForCharacter(""); got != "cfg-prog" {
		t.Fatalf("expected cfg-prog for empty charName, got %q", got)
	}

	cNoExplicit := New(store, "", "", 5*time.Second, nil)
	if got := cNoExplicit.ProgramForCharacter(""); got != "db-paired" {
		t.Fatalf("expected db-paired latest fallback for empty charName, got %q", got)
	}
}

type stubClientDetector struct {
	running bool
	exePath string
}

func (s stubClientDetector) IsClientRunning() bool { return s.running }
func (s stubClientDetector) DetectClient() (bool, string) {
	return s.running, s.exePath
}

func TestLazyCLIResolverPublishesPreparedLauncher(t *testing.T) {
	launcher := filepath.Join(t.TempDir(), "launcher")
	if err := os.WriteFile(launcher, nil, 0700); err != nil {
		t.Fatal(err)
	}
	c := New(nil, "", "", time.Second, nil)
	c.SetServer("stillness")
	calls := 0
	c.SetCLIResolver(func(server string) (ResolvedCLI, bool) {
		calls++
		if server != "stillness" {
			t.Fatalf("requested server = %q", server)
		}
		return ResolvedCLI{Path: launcher, Server: "liminality", Exists: true}, calls > 1
	})
	published := false
	c.SetOnCLIDetected(func(server, path string) {
		published = true
		if server != "liminality" || path != launcher {
			t.Errorf("published server and launcher = %q and %q", server, path)
		}
	})
	if c.ensureCLIPath() != "" || published {
		t.Fatal("published a CLI before one was found")
	}
	if c.ensureCLIPath() != launcher || !published || c.CLIPath() != launcher {
		t.Fatal("prepared launcher was not adopted and published")
	}
	if c.ensureCLIPath() != launcher || calls != 2 {
		t.Fatal("existing launcher was not reused")
	}
}

func TestResolveCLIFromClientExeAndDynamicDetection(t *testing.T) {
	binDir := filepath.Join(t.TempDir(), "Custom", "EVE Frontier", "liminality", "bin64")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir bin64: %v", err)
	}
	clientExe := filepath.Join(binDir, "exefile.exe")
	gpExe := filepath.Join(binDir, "ghostprotocol.exe")
	if err := os.WriteFile(clientExe, []byte("client"), 0o644); err != nil {
		t.Fatalf("write exefile.exe: %v", err)
	}
	if err := os.WriteFile(gpExe, []byte("gp"), 0o755); err != nil {
		t.Fatalf("write ghostprotocol.exe: %v", err)
	}

	resolved, ok := ResolveCLIFromClientExe(clientExe, "stillness")
	if !ok || !resolved.Exists || resolved.Path != gpExe || resolved.Server != "liminality" {
		t.Fatalf("unexpected ResolveCLIFromClientExe result: ok=%v resolved=%+v", ok, resolved)
	}

	// Collector starts with a missing fallback path, then discovers sibling ghostprotocol.exe dynamically.
	missingPath := filepath.Join(t.TempDir(), "missing", "ghostprotocol.exe")
	c := New(nil, missingPath, "ghost-reaper", 5*time.Second, nil)
	c.SetServer("stillness")
	c.SetProcChecker(stubClientDetector{running: true, exePath: clientExe})

	var (
		cbCalled bool
		cbServer string
		cbPath   string
	)
	c.SetOnCLIDetected(func(eveServer, cliPath string) {
		cbCalled = true
		cbServer = eveServer
		cbPath = cliPath
	})

	got := c.ensureCLIPath()
	if got != gpExe {
		t.Fatalf("ensureCLIPath = %q, want %q", got, gpExe)
	}
	if c.CLIPath() != gpExe {
		t.Fatalf("CLIPath() = %q, want %q", c.CLIPath(), gpExe)
	}
	if !cbCalled || cbServer != "liminality" || cbPath != gpExe {
		t.Fatalf("unexpected onCLIDetected callback: called=%v server=%q path=%q", cbCalled, cbServer, cbPath)
	}
}

func TestResolveCLIFromRegistry(t *testing.T) {
	tmp := t.TempDir()
	regDir := filepath.Join(tmp, "reg")
	if err := os.MkdirAll(regDir, 0o755); err != nil {
		t.Fatalf("mkdir reg: %v", err)
	}
	if err := os.WriteFile(filepath.Join(regDir, "bad.json"), []byte("{invalid"), 0o644); err != nil {
		t.Fatalf("write bad.json: %v", err)
	}

	stillRoot := filepath.Join(tmp, "EVE Frontier", "stillness")
	limRoot := filepath.Join(tmp, "EVE Frontier", "liminality")
	stillBin := filepath.Join(stillRoot, "bin64", "swarm.exe")
	stillGP := filepath.Join(stillRoot, "bin64", "ghostprotocol.exe")
	limGP := filepath.Join(limRoot, "bin64", "ghostprotocol.exe")

	if err := os.WriteFile(filepath.Join(regDir, "a.json"), []byte(fmt.Sprintf(`{"root":%q}`, limRoot)), 0o644); err != nil {
		t.Fatalf("write a.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(regDir, "b.json"), []byte(fmt.Sprintf(`{"root":%q}`, stillRoot)), 0o644); err != nil {
		t.Fatalf("write b.json: %v", err)
	}

	existing := map[string]bool{
		stillBin: true,
		limGP:    true,
	}
	exists := func(p string) bool { return existing[p] }

	// Explicit FRONTIER_CLIENT_API_REGISTRY prefers requested server tier over binary tier.
	envReg := func(k string) string {
		if k == "FRONTIER_CLIENT_API_REGISTRY" {
			return regDir
		}
		return ""
	}
	gotStill, ok := resolveCLIFromRegistry("windows", envReg, exists, "stillness")
	if !ok || !gotStill.Exists || gotStill.Path != stillBin || gotStill.Server != "stillness" {
		t.Fatalf("expected stillness swarm.exe from registry, got ok=%v res=%+v", ok, gotStill)
	}
	gotLim, ok := resolveCLIFromRegistry("windows", envReg, exists, "liminality")
	if !ok || !gotLim.Exists || gotLim.Path != limGP || gotLim.Server != "liminality" {
		t.Fatalf("expected liminality ghostprotocol.exe from registry, got ok=%v res=%+v", ok, gotLim)
	}

	// Within the same server tier, ghostprotocol.exe beats swarm.exe.
	existing[stillGP] = true
	gotBest, ok := resolveCLIFromRegistry("windows", envReg, exists, "stillness")
	if !ok || gotBest.Path != stillGP {
		t.Fatalf("expected ghostprotocol.exe to beat swarm.exe, got ok=%v res=%+v", ok, gotBest)
	}

	// LOCALAPPDATA fallback works via resolveCLIInfoWith when standard paths do not exist.
	localApp := filepath.Join(tmp, "local")
	fallbackReg := filepath.Join(localApp, "frontier-client-api", "registry")
	if err := os.MkdirAll(fallbackReg, 0o755); err != nil {
		t.Fatalf("mkdir fallback reg: %v", err)
	}
	if err := os.WriteFile(filepath.Join(fallbackReg, "c.json"), []byte(fmt.Sprintf(`{"root":%q}`, limRoot)), 0o644); err != nil {
		t.Fatalf("write c.json: %v", err)
	}
	gotFallback := resolveCLIInfoWith(
		"windows",
		func(k string) string {
			if k == "LOCALAPPDATA" {
				return localApp
			}
			return ""
		},
		exists,
		nil,
		"liminality",
	)
	if !gotFallback.Exists || gotFallback.Path != limGP || gotFallback.Server != "liminality" {
		t.Fatalf("expected LOCALAPPDATA registry fallback to find %q, got %+v", limGP, gotFallback)
	}
}

func TestShouldWakeOnObjectAddedAndDebounce(t *testing.T) {
	if !shouldWakeOnObjectAdded(map[string]any{"category_name": "Ship", "type_name": "Assembly"}) {
		t.Fatal("expected Ship/Assembly object_added to wake collector")
	}
	if !shouldWakeOnObjectAdded(map[string]any{"type_name": "Assembly", "pilot_name": "Scout"}) {
		t.Fatal("expected piloted Assembly object_added to wake collector")
	}
	if !shouldWakeOnObjectAdded(map[string]any{"ball_id": "123"}) {
		t.Fatal("expected unresolved object_added without metadata to wake collector")
	}
	for _, nonShip := range []map[string]any{
		{"category_name": "Asteroid", "group_name": "Carbonaceous Regoliths", "type_name": "Inkstone"},
		{"category_name": "Celestial", "group_name": "Cargo Container", "type_name": "Cargo Container"},
		{"type_name": "Freighter Wreck", "group_name": "Wreck, Ruin & Debris"},
		{"category_name": "Commodity", "type_name": "Fieldstone"},
	} {
		if shouldWakeOnObjectAdded(nonShip) {
			t.Fatalf("did not expect non-ship object_added to wake collector: %+v", nonShip)
		}
	}

	now := time.Date(2026, 12, 29, 19, 15, 0, 0, time.UTC)
	c := New(nil, "", "ghost-reaper", 5*time.Second, nil)
	c.now = func() time.Time { return now }

	// Asteroid drop must not wake.
	c.handleLiveEventInvalidation("char-1", "object_added", map[string]any{"category_name": "Asteroid", "type_name": "Fieldstone"})
	c.mu.Lock()
	if c.forceWakePoll {
		c.mu.Unlock()
		t.Fatal("expected asteroid object_added not to set forceWakePoll")
	}
	c.mu.Unlock()

	// Ship arrival wakes immediately.
	c.handleLiveEventInvalidation("char-1", "object_added", map[string]any{"category_name": "Ship", "type_name": "Assembly"})
	c.mu.Lock()
	woke := c.forceWakePoll
	c.forceWakePoll = false
	c.mu.Unlock()
	if !woke {
		t.Fatal("expected ship object_added to set forceWakePoll")
	}

	// Second ship arrival within 1.5s is debounced.
	now = now.Add(500 * time.Millisecond)
	c.handleLiveEventInvalidation("char-1", "object_added", map[string]any{"category_name": "Ship", "type_name": "Assembly"})
	c.mu.Lock()
	if c.forceWakePoll {
		c.mu.Unlock()
		t.Fatal("expected rapid second object_added to be debounced")
	}
	c.mu.Unlock()

	// After debounce window passes, wakes again.
	now = now.Add(2 * time.Second)
	c.handleLiveEventInvalidation("char-1", "object_added", map[string]any{"category_name": "Ship", "type_name": "Assembly"})
	c.mu.Lock()
	wokeAgain := c.forceWakePoll
	c.mu.Unlock()
	if !wokeAgain {
		t.Fatal("expected object_added after debounce window to wake again")
	}
}

func TestIsAlertGameEventForwardsDeathAndRespawn(t *testing.T) {
	for _, ev := range []string{"ship_lost", "death_screen", "respawn_map"} {
		if !isAlertGameEvent(ev) {
			t.Fatalf("expected isAlertGameEvent(%q) == true", ev)
		}
	}
}
