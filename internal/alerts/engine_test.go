package alerts

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"ghost-reaper/internal/db"
)

func baseSnapshot(shipID string, extTemp, intTemp, overheatAt, hullDmg float64, armed bool) map[string]any {
	mods := []any{
		map[string]any{"module_id": "1", "type_name": "Cutting Laser", "online": true, "active": false},
	}
	if armed {
		mods = append(mods, map[string]any{
			"module_id":       "2",
			"type_name":       "Needle",
			"online":          true,
			"active":          false,
			"charge_quantity": 1.0,
		})
	}
	return map[string]any{
		"character_id":   "101",
		"character_name": "Pilot01",
		"ship_item_id":   shipID,
		"ship": map[string]any{
			"in_space": true,
			"berthed":  false,
		},
		"vitals": map[string]any{
			"hull_hp":       2100.0,
			"hull_damage":   hullDmg,
			"fuel":          400.0,
			"fuel_capacity": 500.0,
		},
		"temperature": map[string]any{
			"external":    extTemp,
			"internal":    intTemp,
			"overheat_at": overheatAt,
		},
		"shell": map[string]any{
			"condition": "Nominal",
			"vitality":  100,
			"effects":   []any{},
		},
		"modules": map[string]any{
			"ship_powered": true,
			"modules":      mods,
		},
		"ships": map[string]any{
			"ships": []any{},
		},
	}
}

func TestHeatThresholdsThermalShroudAndSustainedSunlight(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	eng := NewEngine(EngineConfig{
		NowFn: func() time.Time { return now },
	})

	// Brief sunlight spike (0s and 5s) does NOT trigger Yellow Heat.
	eng.HandleSnapshot("101", "Pilot01", baseSnapshot("ship-1", 530, 320, 500, 0, true))
	st, _ := eng.GetState("101")
	if len(st.Alerts) != 0 {
		t.Fatalf("expected no alert on initial sunlight spike, got %+v", st.Alerts)
	}

	now = now.Add(5 * time.Second)
	eng.HandleSnapshot("101", "Pilot01", baseSnapshot("ship-1", 530, 350, 500, 0, true))
	st, _ = eng.GetState("101")
	if len(st.Alerts) != 0 {
		t.Fatalf("expected no alert after 5s sunlight (<10s), got %+v", st.Alerts)
	}

	// Thermal Shroud raises overheat_at to 560K: 530K sunlight stays clear even after 15s.
	now = now.Add(12 * time.Second)
	eng.HandleSnapshot("101", "Pilot01", baseSnapshot("ship-1", 530, 380, 560, 0, true))
	st, _ = eng.GetState("101")
	if len(st.Alerts) != 0 {
		t.Fatalf("expected Thermal Shroud (overheat_at=560) to stay clear at 530K, got %+v", st.Alerts)
	}

	// Without Thermal Shroud (overheat_at=500): sustained >=10s triggers Yellow -> internal>=500 triggers Red -> triggered triggers Black.
	eng.HandleSnapshot("101", "Pilot01", baseSnapshot("ship-1", 530, 380, 500, 0, true))
	now = now.Add(11 * time.Second)
	eng.HandleSnapshot("101", "Pilot01", baseSnapshot("ship-1", 530, 410, 500, 0, true))
	st, _ = eng.GetState("101")
	if st.HighestTier != TierYellow || len(st.Alerts) != 1 || st.Alerts[0].Hazard != HazardHeat {
		t.Fatalf("expected Yellow Heat after 11s sustained exposure, got %+v", st)
	}

	snap := baseSnapshot("ship-1", 530, 505, 500, 0, true)
	eng.HandleSnapshot("101", "Pilot01", snap)
	st, _ = eng.GetState("101")
	if st.HighestTier != TierRed {
		t.Fatalf("expected Red Heat when internal >= overheat_at, got %+v", st)
	}

	snap["shell"].(map[string]any)["effects"] = []any{
		map[string]any{"key": "heat", "armed": true, "triggered": true, "immune": false, "grace": 1.0},
	}
	eng.HandleSnapshot("101", "Pilot01", snap)
	st, _ = eng.GetState("101")
	if st.HighestTier != TierBlack {
		t.Fatalf("expected Black Heat when triggered, got %+v", st)
	}

	// Thermal Salve (immune: true) clears immediately.
	snap["shell"].(map[string]any)["effects"] = []any{
		map[string]any{"key": "heat", "armed": false, "triggered": false, "immune": true, "grace": 0.0},
	}
	eng.HandleSnapshot("101", "Pilot01", snap)
	st, _ = eng.GetState("101")
	if len(st.Alerts) != 0 {
		t.Fatalf("expected immune:true to clear heat alert, got %+v", st.Alerts)
	}
}

func TestStrainAndCorruptionShellEffects(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	eng := NewEngine(EngineConfig{NowFn: func() time.Time { return now }})

	snap := baseSnapshot("ship-1", 200, 200, 500, 0, true)
	snap["shell"].(map[string]any)["effects"] = []any{
		map[string]any{"key": "temporal_drift", "armed": true, "triggered": false, "immune": false, "grace": 0.6},
		map[string]any{"key": "feralization", "armed": true, "triggered": true, "immune": false, "grace": 1.0},
	}
	eng.HandleSnapshot("101", "Pilot01", snap)
	st, ok := eng.GetState("Pilot01")
	if !ok {
		t.Fatal("expected GetState by character name to succeed")
	}
	if st.HighestTier != TierBlack || len(st.Alerts) != 2 {
		t.Fatalf("expected Black corruption + Red strain, got %+v", st)
	}
	if st.Alerts[0].Hazard != HazardCorruption || st.Alerts[0].Skill != "corruption" {
		t.Fatalf("unexpected top alert: %+v", st.Alerts[0])
	}
	if st.Alerts[1].Hazard != HazardStrain || st.Alerts[1].Skill != "strain" {
		t.Fatalf("unexpected second alert: %+v", st.Alerts[1])
	}
}

func TestCombatPassiveNPCsHullDeltaAndUnarmedOverride(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	eng := NewEngine(EngineConfig{NowFn: func() time.Time { return now }})

	// Passive Conservator Drone Miner + distant Mycena (>= 35km) must NOT interrupt.
	snap := baseSnapshot("ship-1", 100, 200, 500, 0, true)
	snap["ships"] = map[string]any{
		"ships": []any{
			map[string]any{"ball_id": "1", "type_name": "Conservator Drone Miner", "npc": true, "distance": 5000.0},
			map[string]any{"ball_id": "2", "type_name": "Frail Mycena", "npc": true, "distance": 4000.0},
			map[string]any{"ball_id": "3", "type_name": "Mycena", "npc": true, "distance": 45000.0},
		},
	}
	eng.HandleSnapshot("101", "Pilot01", snap)
	st, _ := eng.GetState("101")
	if len(st.Alerts) != 0 {
		t.Fatalf("passive/distant NPCs should not alert, got %+v", st.Alerts)
	}

	// Fresh hull damage delta triggers Red Combat even before ships list marks attacking_me.
	snapDmg := baseSnapshot("ship-1", 100, 200, 500, 45, true)
	eng.HandleSnapshot("101", "Pilot01", snapDmg)
	st, _ = eng.GetState("101")
	if st.HighestTier != TierRed || len(st.Alerts) != 1 || st.Alerts[0].Hazard != HazardCombat {
		t.Fatalf("expected Red Combat on hull_damage delta, got %+v", st)
	}

	// Unarmed ship taking fire escalates immediately to Black Combat.
	now = now.Add(15 * time.Second)
	unarmedSnap := baseSnapshot("ship-2", 100, 200, 500, 0, false)
	unarmedSnap["ships"] = map[string]any{
		"ships": []any{
			map[string]any{"ball_id": "9", "type_name": "Armilla", "npc": true, "attacking_me": true, "distance": 7000.0},
		},
	}
	eng.HandleSnapshot("101", "Pilot01", unarmedSnap)
	st, _ = eng.GetState("101")
	if st.HighestTier != TierBlack || st.Armed {
		t.Fatalf("expected Black Combat and Armed=false, got %+v", st)
	}
}

func TestCoalescedSteeringAckSuppressesEscalationAndUnmanagedNoSteer(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "alerts.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	var (
		mu         sync.Mutex
		steers     []SteerDispatch
		activeRun  = true
		reflexHits int
	)

	eng := NewEngine(EngineConfig{
		DB:           store,
		NowFn:        func() time.Time { return now },
		HasActiveRun: func(charName string) bool { return activeRun },
		Reflex: func(ctx context.Context, req ReflexRequest) ReflexResult {
			mu.Lock()
			reflexHits++
			mu.Unlock()
			return ReflexResult{Ran: true, Outcome: "executed", Summary: "Popped salve and ran defend.py"}
		},
		Steer: func(req SteerDispatch) error {
			if req.RunReflex != nil {
				_, _ = req.RunReflex(context.Background())
			}
			mu.Lock()
			steers = append(steers, req)
			mu.Unlock()
			return nil
		},
	})

	// Compound Red Heat + Red Combat coalesced into a single steer.
	snap := baseSnapshot("ship-1", 540, 510, 500, 0, true)
	snap["ships"] = map[string]any{
		"ships": []any{
			map[string]any{"ball_id": "55", "type_name": "Mycena", "npc": true, "attacking_me": true, "distance": 5000.0},
		},
	}
	eng.HandleSnapshot("101", "Pilot01", snap)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(steers)
		mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	if len(steers) != 1 || reflexHits != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 coalesced steer and 1 reflex hit, got steers=%d reflex=%d", len(steers), reflexHits)
	}
	prompt := steers[0].Prompt
	mu.Unlock()

	if !strings.Contains(prompt, "COMPOUND HAZARD") || !strings.Contains(prompt, ".agents/skills/heat/SKILL.md") || !strings.Contains(prompt, ".agents/skills/combat/SKILL.md") {
		t.Fatalf("expected compound heat+combat skill prompt, got:\n%s", prompt)
	}

	// Ack combat and heat -> escalating to Black must NOT trigger another steer (Q3 rule).
	if _, err := eng.Ack("Pilot01", "all", 180, "agent", "Handling alerts"); err != nil {
		t.Fatalf("Ack failed: %v", err)
	}
	now = now.Add(60 * time.Second)
	snap["vitals"].(map[string]any)["hull_damage"] = 1500.0
	snap["shell"].(map[string]any)["effects"] = []any{
		map[string]any{"key": "heat", "armed": true, "triggered": true, "immune": false, "grace": 1.0},
	}
	eng.HandleSnapshot("101", "Pilot01", snap)
	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	if len(steers) != 1 {
		mu.Unlock()
		t.Fatalf("expected ack to suppress escalation steer, got %d steers", len(steers))
	}
	mu.Unlock()

	// Unmanaged pilot (activeRun=false) never steers even after Release.
	activeRun = false
	if _, err := eng.Release("Pilot01", "all"); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	if len(steers) != 1 {
		mu.Unlock()
		t.Fatalf("expected unmanaged pilot not to steer, got %d steers", len(steers))
	}
	mu.Unlock()
}

func TestAckClearsOnShipChangeAndAutoSteerPersists(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "persist-alerts.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	eng := NewEngine(EngineConfig{
		DB:    store,
		NowFn: func() time.Time { return now },
	})

	eng.HandleSnapshot("101", "Pilot01", baseSnapshot("ship-1", 540, 510, 500, 0, true))
	if _, err := eng.Ack("Pilot01", "heat", 180, "agent", "cooling"); err != nil {
		t.Fatalf("Ack failed: %v", err)
	}
	if _, err := eng.SetAutoSteer("Pilot01", false); err != nil {
		t.Fatalf("SetAutoSteer failed: %v", err)
	}

	// Spawning on a new ship (ship_item_id changes) clears stale ack leases immediately.
	eng.HandleSnapshot("101", "Pilot01", baseSnapshot("ship-2", 540, 510, 500, 0, true))
	st, ok := eng.GetState("101")
	if !ok {
		t.Fatal("expected state after ship change")
	}
	if len(st.Acks) != 0 {
		t.Fatalf("expected stale acks cleared on ship change, got %+v", st.Acks)
	}
	if len(st.Alerts) == 0 || st.Alerts[0].Acked {
		t.Fatalf("expected un-acked heat alert on new ship, got %+v", st.Alerts)
	}

	// Fresh Engine hydrates auto_steer=false from SQLite.
	eng2 := NewEngine(EngineConfig{
		DB:    store,
		NowFn: func() time.Time { return now },
	})
	eng2.HandleSnapshot("101", "Pilot01", baseSnapshot("ship-2", 200, 200, 500, 0, true))
	st2, ok := eng2.GetState("101")
	if !ok {
		t.Fatal("expected state on reloaded engine")
	}
	if st2.AutoSteer {
		t.Fatal("expected auto_steer=false to persist across engine restart")
	}
}

func TestRespawnDoesNotAlertOrSteerAndClearsPriorHazards(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	var (
		mu     sync.Mutex
		steers []SteerDispatch
	)

	eng := NewEngine(EngineConfig{
		NowFn:        func() time.Time { return now },
		HasActiveRun: func(charName string) bool { return true },
		Steer: func(req SteerDispatch) error {
			mu.Lock()
			steers = append(steers, req)
			mu.Unlock()
			return nil
		},
	})

	// Start with active Red Heat + Red Combat and ack them so initial steer does not obscure respawn behavior.
	snap := baseSnapshot("ship-1", 540, 510, 500, 0, true)
	snap["ships"] = map[string]any{
		"ships": []any{
			map[string]any{"ball_id": "55", "type_name": "Mycena", "npc": true, "attacking_me": true, "distance": 5000.0},
		},
	}
	eng.HandleSnapshot("101", "Pilot01", snap)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(steers)
		mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := eng.Ack("Pilot01", "all", 180, "agent", "handling"); err != nil {
		t.Fatalf("Ack failed: %v", err)
	}
	st, _ := eng.GetState("101")
	if len(st.Alerts) != 2 || len(st.Acks) == 0 {
		t.Fatalf("expected 2 active alerts and acks before respawn, got %+v", st)
	}

	mu.Lock()
	initialSteers := len(steers)
	mu.Unlock()

	// Entering dying, death_screen, and choosing_location clears prior alerts/acks immediately and never creates respawn alerts or steers.
	for _, phase := range []string{"dying", "death_screen", "choosing_location"} {
		now = now.Add(2 * time.Second)
		respSnap := baseSnapshot("ship-1", 540, 510, 500, 100, true)
		respSnap["ships"] = snap["ships"]
		respSnap["respawn"] = map[string]any{"phase": phase}
		eng.HandleSnapshot("101", "Pilot01", respSnap)

		st, ok := eng.GetState("101")
		if !ok {
			t.Fatalf("expected state during phase %q", phase)
		}
		if len(st.Alerts) != 0 || st.HighestTier != TierNone {
			t.Fatalf("expected no alerts during respawn phase %q, got %+v", phase, st.Alerts)
		}
		if len(st.Acks) != 0 {
			t.Fatalf("expected acks cleared during respawn phase %q, got %+v", phase, st.Acks)
		}
	}

	// Live respawn events produce no alerts and no steers.
	for _, evName := range []string{"ship_lost", "death_screen", "respawn_map"} {
		now = now.Add(2 * time.Second)
		eng.HandleLiveEvent("101", "Pilot01", LiveEvent{Event: evName})
		st, _ := eng.GetState("101")
		if len(st.Alerts) != 0 || st.HighestTier != TierNone {
			t.Fatalf("expected no alerts after live event %q, got %+v", evName, st.Alerts)
		}
	}

	// client_hung: true during choosing_location still produces non-steerable client_hung alert without steering.
	now = now.Add(2 * time.Second)
	hungSnap := baseSnapshot("ship-1", 540, 510, 500, 0, true)
	hungSnap["respawn"] = map[string]any{"phase": "choosing_location"}
	hungSnap["client_hung"] = true
	eng.HandleSnapshot("101", "Pilot01", hungSnap)
	st, _ = eng.GetState("101")
	if len(st.Alerts) != 1 || st.Alerts[0].Hazard != HazardClientHung || st.Alerts[0].Steerable {
		t.Fatalf("expected only non-steerable client_hung alert during choosing_location, got %+v", st.Alerts)
	}

	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	if len(steers) != initialSteers {
		mu.Unlock()
		t.Fatalf("expected no steers during respawn phases/events, got %d -> %d", initialSteers, len(steers))
	}
	mu.Unlock()

	// Returning to respawn.phase = "none" with a fresh ship_item_id resumes normal hazard alerting and steering.
	now = now.Add(2 * time.Second)
	freshSnap := baseSnapshot("ship-2", 540, 510, 500, 0, true)
	freshSnap["respawn"] = map[string]any{"phase": "none"}
	eng.HandleSnapshot("101", "Pilot01", freshSnap)
	st, _ = eng.GetState("101")
	if st.HighestTier != TierRed || len(st.Alerts) != 1 || st.Alerts[0].Hazard != HazardHeat {
		t.Fatalf("expected Red Heat alert after respawning into ship-2, got %+v", st)
	}

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(steers)
		mu.Unlock()
		if n > initialSteers {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	if len(steers) <= initialSteers {
		mu.Unlock()
		t.Fatal("expected normal steering to resume after respawning into ship-2")
	}
	mu.Unlock()
}

func TestStrainTransientStargateJumpSuppressed(t *testing.T) {
	now := time.Date(2026, 12, 15, 20, 44, 0, 0, time.UTC)
	eng := NewEngine(EngineConfig{NowFn: func() time.Time { return now }})

	snapA := baseSnapshot("ship-1", 100, 200, 500, 0, true)
	snapA["solar_system_id"] = "30019794"
	eng.HandleSnapshot("101", "Pilot01", snapA)

	// Transient jump-tunnel temporal_drift armed event must NOT immediately alert at t=0.
	eng.HandleLiveEvent("101", "Pilot01", LiveEvent{
		Event:   "status_effect_armed",
		Payload: map[string]any{"effect": "temporal_drift"},
	})
	st, _ := eng.GetState("101")
	if len(st.Alerts) != 0 {
		t.Fatalf("expected transient jump strain not to alert immediately, got %+v", st.Alerts)
	}

	// Completing the jump (either via jumped event or solar_system_id change + armed=false) keeps strain clear.
	now = now.Add(5 * time.Second)
	eng.HandleLiveEvent("101", "Pilot01", LiveEvent{Event: "jumped"})
	snapB := baseSnapshot("ship-1", 100, 200, 500, 0, true)
	snapB["solar_system_id"] = "30019793"
	snapB["shell"].(map[string]any)["effects"] = []any{
		map[string]any{"key": "temporal_drift", "armed": false, "triggered": false, "immune": false, "grace": 0.0},
	}
	eng.HandleSnapshot("101", "Pilot01", snapB)
	st, _ = eng.GetState("101")
	if len(st.Alerts) != 0 {
		t.Fatalf("expected zero alerts after post-jump clear snapshot, got %+v", st.Alerts)
	}

	// Sustained low-grace strain >= 10s DOES trigger Yellow Strain.
	snapB["shell"].(map[string]any)["effects"] = []any{
		map[string]any{"key": "temporal_drift", "armed": true, "triggered": false, "immune": false, "grace": 0.05},
	}
	eng.HandleSnapshot("101", "Pilot01", snapB)
	st, _ = eng.GetState("101")
	if len(st.Alerts) != 0 {
		t.Fatalf("expected no alert yet at 0s sustained low-grace strain, got %+v", st.Alerts)
	}
	now = now.Add(11 * time.Second)
	eng.HandleSnapshot("101", "Pilot01", snapB)
	st, _ = eng.GetState("101")
	if st.HighestTier != TierYellow || len(st.Alerts) != 1 || st.Alerts[0].Hazard != HazardStrain {
		t.Fatalf("expected Yellow Strain after >=10s sustained exposure, got %+v", st)
	}

	// Higher grace (>= 0.15) triggers Yellow Strain immediately without waiting 10s.
	eng.HandleLiveEvent("101", "Pilot01", LiveEvent{Event: "jumped"})
	now = now.Add(10 * time.Second)
	snapClear := baseSnapshot("ship-1", 100, 200, 500, 0, true)
	snapClear["solar_system_id"] = "30019795"
	eng.HandleSnapshot("101", "Pilot01", snapClear)
	snapHigh := baseSnapshot("ship-1", 100, 200, 500, 0, true)
	snapHigh["solar_system_id"] = "30019795"
	snapHigh["shell"].(map[string]any)["effects"] = []any{
		map[string]any{"key": "temporal_drift", "armed": true, "triggered": false, "immune": false, "grace": 0.20},
	}
	eng.HandleSnapshot("101", "Pilot01", snapHigh)
	st, _ = eng.GetState("101")
	if st.HighestTier != TierYellow || len(st.Alerts) != 1 || st.Alerts[0].Hazard != HazardStrain {
		t.Fatalf("expected immediate Yellow Strain at grace=0.20, got %+v", st)
	}
}

func TestCombatLiveEventDetailSurfaced(t *testing.T) {
	now := time.Date(2026, 12, 15, 21, 19, 5, 0, time.UTC)
	eng := NewEngine(EngineConfig{NowFn: func() time.Time { return now }})

	eng.HandleSnapshot("101", "Pilot01", baseSnapshot("ship-1", 100, 200, 500, 0, false))
	eng.HandleLiveEvent("101", "Pilot01", LiveEvent{
		Event:   "attacked_by",
		Payload: map[string]any{"attacker_name": "Caird"},
	})
	st, _ := eng.GetState("101")
	if st.HighestTier != TierBlack || len(st.Alerts) != 1 || st.Alerts[0].Hazard != HazardCombat {
		t.Fatalf("expected Black Combat alert, got %+v", st)
	}
	if !strings.Contains(st.Alerts[0].Detail, "Event attacked_by: Caird") {
		t.Fatalf("expected live event detail in combat alert, got %q", st.Alerts[0].Detail)
	}
}
