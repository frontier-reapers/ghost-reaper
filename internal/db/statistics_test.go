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
	ch2 := out2["characters"].([]map[string]any)[0]
	if ch2["tokens_in"] != int64(17000) || ch2["tokens_out"] != int64(900) || ch2["tokens_cached"] != int64(5000) {
		t.Fatalf("unexpected character token totals: in=%v out=%v cached=%v", ch2["tokens_in"], ch2["tokens_out"], ch2["tokens_cached"])
	}
	tokUsage := out2["token_usage"].(map[string]any)
	byModel := tokUsage["by_model"].([]map[string]any)
	byThinking := tokUsage["by_thinking"].([]map[string]any)
	if len(byModel) != 2 || byModel[0]["model"] != "gemini-4-neon-high" || byModel[0]["thinking_level"] != "high" {
		t.Fatalf("unexpected by_model breakdown: %+v", byModel)
	}
	if len(byThinking) != 2 || byThinking[0]["thinking_level"] != "high" || byThinking[0]["tokens_in"] != int64(17000) {
		t.Fatalf("unexpected by_thinking breakdown: %+v", byThinking)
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
}
