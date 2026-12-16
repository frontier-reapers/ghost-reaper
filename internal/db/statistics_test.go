package db

import (
	"database/sql"
	"math"
	"path/filepath"
	"testing"
	"time"
)

func TestStatisticsStoreAllMetrics(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "stats.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	strPtrVal := func(s string) *string { return &s }

	// 1. Ship loss with damage dealt
	if _, err := store.RecordShipLoss(ShipLossInput{
		CharacterID:     "1000001",
		CharacterName:   "Pilot01",
		ShipName:        strPtrVal("Assembly #A1"),
		ShipType:        strPtrVal("Assembly"),
		SolarSystemID:   strPtrVal("30000002"),
		SolarSystemName: strPtrVal("SYS-002"),
		Cause:           strPtrVal("Solar Heat"),
		DamageDealt:     2100.0,
		AttackerName:    strPtrVal("Star SYS-002"),
	}); err != nil {
		t.Fatalf("record ship loss: %v", err)
	}

	// 2. NPC engagement & destruction update
	if _, err := store.RecordNPCEngagement(NPCEngagementInput{
		CharacterID:     "1000001",
		CharacterName:   "Pilot01",
		NPCBallID:       strPtrVal("999001"),
		NPCType:         "Mycena",
		DamageDealt:     350.0,
		Outcome:         "engaged",
		SolarSystemID:   strPtrVal("30000001"),
		SolarSystemName: strPtrVal("SYS-001"),
	}); err != nil {
		t.Fatalf("record npc engagement 1: %v", err)
	}
	if _, err := store.RecordNPCEngagement(NPCEngagementInput{
		CharacterID:     "1000001",
		CharacterName:   "Pilot01",
		NPCBallID:       strPtrVal("999001"),
		NPCType:         "Mycena",
		DamageDealt:     420.0,
		Outcome:         "destroyed",
		SolarSystemID:   strPtrVal("30000001"),
		SolarSystemName: strPtrVal("SYS-001"),
	}); err != nil {
		t.Fatalf("record npc engagement 2: %v", err)
	}

	// 3. Rocks mined
	if _, err := store.RecordMining(MiningInput{
		CharacterID:     "1000001",
		CharacterName:   "Pilot01",
		RockType:        strPtrVal("Ingot"),
		OreType:         "Bloom",
		Quantity:        6.0,
		VolumeM3:        18.5,
		RocksCount:      1,
		SolarSystemID:   strPtrVal("30000001"),
		SolarSystemName: strPtrVal("SYS-001"),
	}); err != nil {
		t.Fatalf("record mining: %v", err)
	}

	// 4. Items manufactured
	if _, err := store.RecordManufacturing(ManufacturingInput{
		CharacterID:   "1000001",
		CharacterName: "Pilot01",
		ItemName:      "Conductor Winding",
		Quantity:      280.0,
		Runs:          14,
		FacilityName:  strPtrVal("Emergency Printer"),
		SolarSystemID: strPtrVal("30000001"),
	}); err != nil {
		t.Fatalf("record manufacturing: %v", err)
	}

	// 6. Assemblies built (deduplicated by structure_id)
	for i := 0; i < 2; i++ {
		if _, err := store.RecordAssemblyBuilt(AssemblyBuiltInput{
			CharacterID:     "1000001",
			CharacterName:   "Pilot01",
			StructureID:     strPtrVal("9000001"),
			StructureName:   strPtrVal("Merged Assembly"),
			TypeName:        "Assembly",
			SolarSystemID:   strPtrVal("30000002"),
			SolarSystemName: strPtrVal("SYS-002"),
		}); err != nil {
			t.Fatalf("record assembly built: %v", err)
		}
	}

	// 7. Player encounter
	if _, err := store.RecordPlayerEncounter(PlayerEncounterInput{
		CharacterID:     "1000001",
		CharacterName:   "Pilot01",
		OtherPilotID:    strPtrVal("1000002"),
		OtherPilotName:  "Pilot02",
		OtherShipType:   strPtrVal("Assembly"),
		SolarSystemID:   strPtrVal("30000001"),
		SolarSystemName: strPtrVal("SYS-001"),
		Outcome:         "observed",
	}); err != nil {
		t.Fatalf("record player encounter: %v", err)
	}

	// 8 & 9. Systems visited & seen
	if err := store.RecordKnownSystems(
		"1000001",
		"Pilot01",
		map[string]any{"id": 30000001, "name": "SYS-001"},
		[]map[string]any{
			{"id": 30000002, "name": "SYS-002", "visited": true},
			{"id": 30000003, "name": "SYS-003", "visited": false},
		},
	); err != nil {
		t.Fatalf("record known systems: %v", err)
	}

	// 10. Orbitals seen
	if err := store.RecordOrbitals(
		"1000001",
		"Pilot01",
		"30000001",
		[]map[string]any{
			{"ball_id": "111", "name": "SYS-001 - S1", "kind": "Sun"},
			{"ball_id": "222", "name": "Stargate (SYS-003)", "kind": "Stargate"},
		},
	); err != nil {
		t.Fatalf("record orbitals: %v", err)
	}

	// 5. Live telemetry ticks -> playtime, fuel, distance, mining delta, objectives
	t0 := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	snap1 := map[string]any{
		"ship":       map[string]any{"in_space": true, "ship_name": "Assembly #A2", "type_name": "Assembly", "position": []any{0.0, 0.0, 0.0}},
		"vitals":     map[string]any{"fuel": 1990.0, "hull_damage": 0.0},
		"system":     map[string]any{"solar_system_id": 30000001, "solar_system_name": "SYS-001"},
		"objectives": map[string]any{"completed": 8, "total": 44},
		"cargo":      map[string]any{"items": []any{}},
	}
	snap2 := map[string]any{
		"ship":       map[string]any{"in_space": true, "ship_name": "Assembly #A2", "type_name": "Assembly", "position": []any{3000.0, 4000.0, 0.0}},
		"vitals":     map[string]any{"fuel": 1988.5, "hull_damage": 0.0},
		"system":     map[string]any{"solar_system_id": 30000001, "solar_system_name": "SYS-001"},
		"objectives": map[string]any{"completed": 9, "total": 44},
		"cargo":      map[string]any{"items": []any{map[string]any{"type_name": "Debris", "quantity": 2.0, "volume": 4.0}}},
	}
	if err := store.IngestTelemetryTick("1000001", "Pilot01", snap1, t0); err != nil {
		t.Fatalf("ingest tick 1: %v", err)
	}
	if err := store.IngestTelemetryTick("1000001", "Pilot01", snap2, t0.Add(10*time.Second)); err != nil {
		t.Fatalf("ingest tick 2: %v", err)
	}

	out, err := store.GetStatistics("", 50)
	if err != nil {
		t.Fatalf("get statistics: %v", err)
	}
	chars := out["characters"].([]map[string]any)
	if len(chars) != 1 {
		t.Fatalf("expected 1 character, got %d", len(chars))
	}
	ch := chars[0]
	if ch["ships_lost_count"] != 1 {
		t.Fatalf("ships_lost_count = %v", ch["ships_lost_count"])
	}
	if math.Abs(ch["ships_lost_per_hour"].(float64)-360.0) > 1e-6 {
		t.Fatalf("ships_lost_per_hour = %v, want 360.0", ch["ships_lost_per_hour"])
	}
	fleet1 := out["fleet"].(map[string]any)
	if math.Abs(fleet1["ships_lost_per_hour"].(float64)-360.0) > 1e-6 {
		t.Fatalf("fleet ships_lost_per_hour = %v, want 360.0", fleet1["ships_lost_per_hour"])
	}
	if ch["total_death_damage"] != 2100.0 {
		t.Fatalf("total_death_damage = %v", ch["total_death_damage"])
	}
	if ch["npcs_engaged_count"] != 1 || ch["npcs_destroyed_count"] != 1 || ch["npc_damage_dealt"] != 770.0 {
		t.Fatalf("unexpected npc stats: engaged=%v destroyed=%v dmg=%v", ch["npcs_engaged_count"], ch["npcs_destroyed_count"], ch["npc_damage_dealt"])
	}
	if ch["rocks_mined_count"] != 2 || math.Abs(ch["volume_mined_m3"].(float64)-22.5) > 1e-6 {
		t.Fatalf("unexpected mining stats: rocks=%v vol=%v", ch["rocks_mined_count"], ch["volume_mined_m3"])
	}
	if ch["items_manufactured_count"] != 280.0 {
		t.Fatalf("items_manufactured_count = %v", ch["items_manufactured_count"])
	}
	if ch["assemblies_built_count"] != 1 {
		t.Fatalf("assemblies_built_count = %v", ch["assemblies_built_count"])
	}
	if ch["players_encountered_count"] != 1 {
		t.Fatalf("players_encountered_count = %v", ch["players_encountered_count"])
	}
	if ch["systems_visited_count"] != 2 || ch["systems_seen_count"] != 3 || ch["orbitals_seen_count"] != 2 {
		t.Fatalf("unexpected exploration counts: visited=%v seen=%v orbitals=%v", ch["systems_visited_count"], ch["systems_seen_count"], ch["orbitals_seen_count"])
	}
	if math.Abs(ch["seconds_played"].(float64)-10.0) > 1e-6 {
		t.Fatalf("seconds_played = %v", ch["seconds_played"])
	}
	if math.Abs(ch["fuel_consumed"].(float64)-1.5) > 1e-6 {
		t.Fatalf("fuel_consumed = %v", ch["fuel_consumed"])
	}
	if math.Abs(ch["distance_travelled_m"].(float64)-5000.0) > 1e-3 {
		t.Fatalf("distance_travelled_m = %v", ch["distance_travelled_m"])
	}
	if ch["objectives_completed"] != 9 {
		t.Fatalf("objectives_completed = %v", ch["objectives_completed"])
	}

	// 11. Token usage recording (character-scoped + fleet-wide + model & thinking breakdown)
	if _, err := store.RecordTokenUsage(TokenUsageInput{
		RunID:          "run-char-1",
		RunnerID:       "agy",
		Model:          "gemini-4-neon-high",
		ThinkingLevel:  "high",
		CharacterID:    "1000001",
		CharacterName:  "Pilot01",
		TokensIn:       17000,
		TokensOut:      900,
		TokensCached:   5000,
		TokensThinking: 300,
		Turns:          2,
	}); err != nil {
		t.Fatalf("record char token usage: %v", err)
	}
	if _, err := store.RecordTokenUsage(TokenUsageInput{
		RunID:         "run-fleet-1",
		RunnerID:      "codex",
		Model:         "gpt-5.4",
		ThinkingLevel: "medium",
		TokensIn:      2000,
		TokensOut:     100,
		TokensCached:  500,
		Turns:         1,
	}); err != nil {
		t.Fatalf("record fleet token usage: %v", err)
	}

	out2, err := store.GetStatistics("", 50)
	if err != nil {
		t.Fatalf("get statistics 2: %v", err)
	}
	fleet2 := out2["fleet"].(map[string]any)
	if fleet2["tokens_in"] != int64(19000) || fleet2["tokens_out"] != int64(1000) || fleet2["tokens_cached"] != int64(5500) {
		t.Fatalf("unexpected fleet token totals: %+v", fleet2)
	}
	if math.Abs(fleet2["cache_hit_rate"].(float64)-22.45) > 1e-6 {
		t.Fatalf("unexpected fleet cache_hit_rate: %v", fleet2["cache_hit_rate"])
	}
	ch2 := out2["characters"].([]map[string]any)[0]
	if ch2["tokens_in"] != int64(17000) || ch2["tokens_out"] != int64(900) || ch2["tokens_cached"] != int64(5000) {
		t.Fatalf("unexpected character token totals: in=%v out=%v cached=%v", ch2["tokens_in"], ch2["tokens_out"], ch2["tokens_cached"])
	}
	if math.Abs(ch2["cache_hit_rate"].(float64)-22.73) > 1e-6 {
		t.Fatalf("unexpected character cache_hit_rate: %v", ch2["cache_hit_rate"])
	}
	tokUsage := out2["token_usage"].(map[string]any)
	byModel := tokUsage["by_model"].([]map[string]any)
	byThinking := tokUsage["by_thinking"].([]map[string]any)
	byRunner := tokUsage["by_runner"].([]map[string]any)
	recentRuns := tokUsage["recent_runs"].([]map[string]any)
	if len(byModel) != 2 || byModel[0]["model"] != "gemini-4-neon-high" || byModel[0]["thinking_level"] != "high" {
		t.Fatalf("unexpected by_model breakdown: %+v", byModel)
	}
	if math.Abs(byModel[0]["cache_hit_rate"].(float64)-22.73) > 1e-6 {
		t.Fatalf("unexpected by_model cache_hit_rate: %v", byModel[0]["cache_hit_rate"])
	}
	if len(byThinking) != 2 || byThinking[0]["thinking_level"] != "high" || byThinking[0]["tokens_in"] != int64(17000) {
		t.Fatalf("unexpected by_thinking breakdown: %+v", byThinking)
	}
	if math.Abs(byThinking[0]["cache_hit_rate"].(float64)-22.73) > 1e-6 {
		t.Fatalf("unexpected by_thinking cache_hit_rate: %v", byThinking[0]["cache_hit_rate"])
	}
	if len(byRunner) != 2 || math.Abs(byRunner[0]["cache_hit_rate"].(float64)-22.73) > 1e-6 || math.Abs(byRunner[1]["cache_hit_rate"].(float64)-20.0) > 1e-6 {
		t.Fatalf("unexpected by_runner cache_hit_rate: %+v", byRunner)
	}
	if len(recentRuns) != 2 || recentRuns[0]["cache_hit_rate"].(float64) <= 0 {
		t.Fatalf("unexpected recent_runs cache_hit_rate: %+v", recentRuns)
	}
}

func TestCalcCacheHitRate(t *testing.T) {
	cases := []struct {
		in, cached int64
		want       float64
	}{
		{0, 0, 0.0},
		{1000, 0, 0.0},
		{11719186, 425312273, 97.32},
		{0, 500, 100.0},
	}
	for _, tc := range cases {
		if got := calcCacheHitRate(tc.in, tc.cached); math.Abs(got-tc.want) > 1e-6 {
			t.Fatalf("calcCacheHitRate(%d, %d) = %v, want %v", tc.in, tc.cached, got, tc.want)
		}
	}
}

func TestCalcRatePerHour(t *testing.T) {
	if got := calcRatePerHour(0, 3600); got != 0.0 {
		t.Fatalf("calcRatePerHour(0, 3600) = %v, want 0", got)
	}
	if got := calcRatePerHour(3, 0); got != 0.0 {
		t.Fatalf("calcRatePerHour(3, 0) = %v, want 0", got)
	}
	if got := calcRatePerHour(11, 48161.2); math.Abs(got-0.82) > 1e-6 {
		t.Fatalf("calcRatePerHour(11, 48161.2) = %v, want 0.82", got)
	}
}

func TestStatisticsSchemaMigrationLegacyDB(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	// Legacy character_stats_summary and stat_token_usage without new columns
	_, err = raw.Exec(`
		CREATE TABLE character_stats_summary (
			character_id TEXT PRIMARY KEY,
			character_name TEXT NOT NULL,
			seconds_played REAL NOT NULL DEFAULT 0.0,
			ships_lost_count INTEGER NOT NULL DEFAULT 0,
			total_death_damage REAL NOT NULL DEFAULT 0.0,
			npcs_engaged_count INTEGER NOT NULL DEFAULT 0,
			npcs_destroyed_count INTEGER NOT NULL DEFAULT 0,
			npc_damage_dealt REAL NOT NULL DEFAULT 0.0,
			rocks_mined_count INTEGER NOT NULL DEFAULT 0,
			volume_mined_m3 REAL NOT NULL DEFAULT 0.0,
			items_manufactured_count REAL NOT NULL DEFAULT 0.0,
			manufacturing_runs_count INTEGER NOT NULL DEFAULT 0,
			assemblies_built_count INTEGER NOT NULL DEFAULT 0,
			players_encountered_count INTEGER NOT NULL DEFAULT 0,
			systems_visited_count INTEGER NOT NULL DEFAULT 0,
			systems_seen_count INTEGER NOT NULL DEFAULT 0,
			orbitals_seen_count INTEGER NOT NULL DEFAULT 0,
			jumps_completed_count INTEGER NOT NULL DEFAULT 0,
			fuel_consumed REAL NOT NULL DEFAULT 0.0,
			distance_travelled_m REAL NOT NULL DEFAULT 0.0,
			objectives_completed INTEGER NOT NULL DEFAULT 0,
			objectives_total INTEGER NOT NULL DEFAULT 0,
			wrecks_looted_count INTEGER NOT NULL DEFAULT 0,
			updated_at TEXT NOT NULL
		);
		CREATE TABLE stat_token_usage (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			run_id TEXT NOT NULL UNIQUE,
			runner_id TEXT NOT NULL,
			character_id TEXT,
			character_name TEXT,
			tokens_in INTEGER NOT NULL DEFAULT 0,
			tokens_out INTEGER NOT NULL DEFAULT 0,
			tokens_cached INTEGER NOT NULL DEFAULT 0,
			tokens_thinking INTEGER NOT NULL DEFAULT 0,
			turns INTEGER NOT NULL DEFAULT 1,
			updated_at TEXT NOT NULL
		);
	`)
	if err != nil {
		t.Fatalf("create legacy table: %v", err)
	}
	_ = raw.Close()

	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open migrated db: %v", err)
	}
	defer store.Close()

	if _, err := store.RecordTokenUsage(TokenUsageInput{
		RunID:         "run-mig-1",
		RunnerID:      "agy",
		Model:         "gemini-4-neon-high",
		ThinkingLevel: "high",
		CharacterID:   "1000001",
		CharacterName: "Pilot01",
		TokensIn:      123,
		TokensOut:     45,
		TokensCached:  67,
	}); err != nil {
		t.Fatalf("RecordTokenUsage after migration: %v", err)
	}
	out, err := store.GetStatistics("", 50)
	if err != nil {
		t.Fatalf("GetStatistics after migration: %v", err)
	}
	fleet := out["fleet"].(map[string]any)
	if fleet["tokens_in"] != int64(123) {
		t.Fatalf("expected tokens_in 123, got %v", fleet["tokens_in"])
	}
	byModel := out["token_usage"].(map[string]any)["by_model"].([]map[string]any)
	if len(byModel) != 1 || byModel[0]["model"] != "gemini-4-neon-high" || byModel[0]["thinking_level"] != "high" {
		t.Fatalf("expected migrated by_model row, got %+v", byModel)
	}

	// Legacy DB should also migrate sync_* columns and stat_sync_buckets cleanly
	if _, err := store.RecordSyncSample(SyncSampleInput{
		CharacterID:   "1000001",
		CharacterName: "Pilot01",
		Transport:     "mcp",
		RequestsOK:    10,
		DurationMs:    1000.0,
		SampleHz:      10.0,
		CurrentHz:     10.0,
		SampledAt:     time.Date(2026, 12, 15, 18, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("RecordSyncSample after migration: %v", err)
	}
	outSync, err := store.GetStatistics("", 50)
	if err != nil {
		t.Fatalf("GetStatistics sync after migration: %v", err)
	}
	fleetSync := outSync["fleet"].(map[string]any)
	if fleetSync["sync_avg_hz"] != 10.0 || fleetSync["sync_hz_min"] != 10.0 || fleetSync["sync_hz_max"] != 10.0 {
		t.Fatalf("unexpected migrated fleet sync stats: %+v", fleetSync)
	}
}

func TestSyncFrequencyStatisticsAggregation(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "sync-stats.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	t0 := time.Date(2026, 12, 15, 18, 0, 10, 0, time.UTC)
	// Pilot01 via IngestTelemetryTick: 10 reqs in 1000ms (10 Hz), then 5 reqs in 1000ms (5 Hz)
	if err := store.IngestTelemetryTick("1000001", "Pilot01", map[string]any{
		"sync": map[string]any{
			"hz":              10.0,
			"sample_hz":       10.0,
			"requests_ok":     10,
			"requests_failed": 0,
			"duration_ms":     1000.0,
			"transport":       "mcp",
		},
	}, t0); err != nil {
		t.Fatalf("ingest sync tick 1: %v", err)
	}
	if err := store.IngestTelemetryTick("1000001", "Pilot01", map[string]any{
		"sync": map[string]any{
			"hz":              7.5,
			"sample_hz":       5.0,
			"requests_ok":     5,
			"requests_failed": 0,
			"duration_ms":     1000.0,
			"transport":       "mcp",
		},
	}, t0.Add(20*time.Second)); err != nil {
		t.Fatalf("ingest sync tick 2: %v", err)
	}

	// Pilot02 via RecordSyncSample on CLI transport: 4 ok, 1 fail in 2500ms (1.6 Hz)
	if _, err := store.RecordSyncSample(SyncSampleInput{
		CharacterID:    "1000002",
		CharacterName:  "Pilot02",
		Transport:      "cli",
		RequestsOK:     4,
		RequestsFailed: 1,
		DurationMs:     2500.0,
		SampleHz:       1.6,
		CurrentHz:      1.6,
		SampledAt:      t0.Add(90 * time.Second),
	}); err != nil {
		t.Fatalf("record pilot02 sync sample: %v", err)
	}

	out, err := store.GetStatistics("", 50)
	if err != nil {
		t.Fatalf("GetStatistics: %v", err)
	}
	fleet := out["fleet"].(map[string]any)
	// Fleet weighted avg: (10+5+4) / ((1000+1000+2500)/1000) = 19 / 4.5 = 4.22 Hz
	if math.Abs(fleet["sync_avg_hz"].(float64)-4.22) > 1e-6 {
		t.Fatalf("fleet sync_avg_hz = %v, want 4.22", fleet["sync_avg_hz"])
	}
	// Fleet avg RTT: 4500 / (19+1) = 225.0 ms
	if math.Abs(fleet["sync_avg_rtt_ms"].(float64)-225.0) > 1e-6 {
		t.Fatalf("fleet sync_avg_rtt_ms = %v, want 225.0", fleet["sync_avg_rtt_ms"])
	}
	// Current Hz avg across Pilot01 (7.5) & Pilot02 (1.6) = 4.55
	if math.Abs(fleet["sync_hz_current"].(float64)-4.55) > 1e-6 {
		t.Fatalf("fleet sync_hz_current = %v, want 4.55", fleet["sync_hz_current"])
	}
	if fleet["sync_hz_min"] != 1.6 || fleet["sync_hz_max"] != 10.0 {
		t.Fatalf("unexpected fleet min/max Hz: min=%v max=%v", fleet["sync_hz_min"], fleet["sync_hz_max"])
	}
	if fleet["sync_samples_count"] != int64(3) || fleet["sync_requests_ok"] != int64(19) || fleet["sync_requests_failed"] != int64(1) {
		t.Fatalf("unexpected fleet sync counts: %+v", fleet)
	}

	chars := out["characters"].([]map[string]any)
	if len(chars) != 2 {
		t.Fatalf("expected 2 chars, got %d", len(chars))
	}
	var p1 map[string]any
	for _, c := range chars {
		if c["character_id"] == "1000001" {
			p1 = c
			break
		}
	}
	if p1 == nil {
		t.Fatalf("missing Pilot01 in stats")
	}
	// Pilot01 weighted avg = 15 / 2.0s = 7.5 Hz, RTT = 2000 / 15 = 133.3 ms, min=5.0, max=10.0
	if math.Abs(p1["sync_avg_hz"].(float64)-7.5) > 1e-6 || math.Abs(p1["sync_avg_rtt_ms"].(float64)-133.3) > 1e-6 {
		t.Fatalf("unexpected Pilot01 sync stats: %+v", p1)
	}
	if p1["sync_hz_min"] != 5.0 || p1["sync_hz_max"] != 10.0 || p1["sync_hz_current"] != 7.5 {
		t.Fatalf("unexpected Pilot01 min/max/cur: %+v", p1)
	}
	if hist, ok := p1["sync_history"].([]map[string]any); !ok || len(hist) != 1 || hist[0]["samples_count"] != int64(2) {
		t.Fatalf("unexpected Pilot01 sync_history: %+v", p1["sync_history"])
	}

	syncFreq := out["sync_frequency"].(map[string]any)
	byTransport := syncFreq["by_transport"].([]map[string]any)
	if len(byTransport) != 2 || byTransport[0]["transport"] != "mcp" || byTransport[0]["avg_hz"] != 7.5 {
		t.Fatalf("unexpected by_transport breakdown: %+v", byTransport)
	}
}
