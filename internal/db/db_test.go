package db

import (
	"database/sql"
	"math"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestCharacterUpsertAndDisconnect(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	err = store.UpsertCharacterState(map[string]any{
		"character_id":   "1000001",
		"character_name": "Pilot01",
		"connected":      true,
		"ship": map[string]any{
			"ship_item_id": "9223372036800000001",
			"ship_name":    "Assembly #AA-0001",
			"type_name":    "Assembly",
			"in_space":     true,
			"berthed":      false,
		},
		"vitals": map[string]any{
			"hull_hp":        2100.0,
			"hull_damage":    100.0,
			"fuel":           499.0,
			"fuel_capacity":  499.4584,
			"warp_scrambled": true,
		},
		"system":      map[string]any{"solar_system_id": 30000001, "solar_system_name": "SYS-001"},
		"temperature": map[string]any{"internal": 2.7, "external": 2.7, "state": "frozen"},
		"shell":       map[string]any{"condition": "Nominal", "vitality": 100},
		"ships":       map[string]any{"ships": []any{map[string]any{"name": "Mycena", "hostile": true}}},
	})
	if err != nil {
		t.Fatalf("upsert character: %v", err)
	}

	chars, err := store.ListCharacters()
	if err != nil {
		t.Fatalf("list characters: %v", err)
	}
	if len(chars) != 1 {
		t.Fatalf("expected 1 character, got %d", len(chars))
	}
	if chars[0]["ship_item_id"] != "9223372036800000001" {
		t.Fatalf("64-bit ship_item_id truncated: %v", chars[0]["ship_item_id"])
	}
	if chars[0]["hostiles_count"] != 1 {
		t.Fatalf("expected 1 hostile, got %v", chars[0]["hostiles_count"])
	}

	disc, err := store.MarkDisconnectedExcept(map[string]bool{})
	if err != nil {
		t.Fatalf("mark disconnected: %v", err)
	}
	if len(disc) != 1 || disc[0] != "Pilot01" {
		t.Fatalf("unexpected disconnected list: %v", disc)
	}
}

func TestMemoryCRUDAndKeyUpsert(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	key := "infra:30000002"
	created, err := store.CreateMemory(MemoryInput{
		Title:      "Home Base",
		Content:    "3 Assemblies in SYS-002",
		Category:   "infrastructure",
		Key:        &key,
		Tags:       []string{"assembly", "network-node"},
		Confidence: "observed",
	})
	if err != nil {
		t.Fatalf("create memory: %v", err)
	}

	upserted, err := store.CreateMemory(MemoryInput{
		Title:      "Home Base Updated",
		Content:    "3 Assemblies + 1 Network Node",
		Category:   "infrastructure",
		Key:        &key,
		Tags:       []string{"assembly"},
		Confidence: "operator",
	})
	if err != nil {
		t.Fatalf("upsert memory: %v", err)
	}
	if upserted["id"] != created["id"] {
		t.Fatalf("expected upsert to reuse id %v, got %v", created["id"], upserted["id"])
	}

	found, err := store.ListMemories("Network Node", "infrastructure", "", "", 50)
	if err != nil || len(found) != 1 {
		t.Fatalf("expected 1 memory match, got %d (err=%v)", len(found), err)
	}

	id := created["id"].(int64)
	updated, err := store.UpdateMemory(id, map[string]any{"content": "Updated content"})
	if err != nil || updated == nil || updated["content"] != "Updated content" {
		t.Fatalf("update memory failed: %v %v", updated, err)
	}

	deleted, err := store.DeleteMemory(id)
	if err != nil || !deleted {
		t.Fatalf("delete memory failed: %v %v", deleted, err)
	}
}

func TestDisconnectPairing(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "pairings.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	now := UTCNow()
	if _, err := store.UpsertPairing("1000001", "Pilot01", "ghost-reaper", "observe,wallet", "paired", &now, nil); err != nil {
		t.Fatalf("UpsertPairing: %v", err)
	}
	disc, err := store.DisconnectPairing("1000001", "Pilot01", "ghost-reaper")
	if err != nil {
		t.Fatalf("DisconnectPairing: %v", err)
	}
	if disc["status"] != "disconnected" || disc["paired_at"] != nil {
		t.Fatalf("expected disconnected pairing with nil paired_at, got %+v", disc)
	}
}

func TestBackupIncludesWALCommits(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "live.db")
	store, err := Open(srcPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	// Write rows while DB stays open in WAL mode (uncheckpointed commits may reside in -wal)
	if _, err := store.CreateMemory(MemoryInput{
		Title:    "WAL Committed Intel",
		Content:  "Must survive online backup without closing live DB",
		Category: "intel",
	}); err != nil {
		t.Fatalf("CreateMemory: %v", err)
	}
	if _, err := store.CreateObjective(ObjectiveInput{
		Title: "Online Backup Objective",
		Scope: "fleet",
	}); err != nil {
		t.Fatalf("CreateObjective: %v", err)
	}

	backupPath := filepath.Join(dir, "backups", "snapshot.db")
	if err := store.Backup(backupPath, false); err != nil {
		t.Fatalf("Backup: %v", err)
	}

	// Attempting to overwrite without overwrite=true must fail
	if err := store.Backup(backupPath, false); err == nil {
		t.Fatalf("expected Backup without overwrite=true to fail when file exists")
	}

	// Open standalone backup file and verify recent WAL commits are present
	restored, err := Open(backupPath)
	if err != nil {
		t.Fatalf("open restored db: %v", err)
	}

	mems, err := restored.ListMemories("WAL Committed Intel", "intel", "", "", 10)
	if err != nil || len(mems) != 1 {
		_ = restored.Close()
		t.Fatalf("expected WAL memory in backup, got %d (err=%v)", len(mems), err)
	}
	objs, err := restored.ListObjectives("fleet", "", "open", false)
	if err != nil || len(objs) != 1 || objs[0].Title != "Online Backup Objective" {
		_ = restored.Close()
		t.Fatalf("expected WAL objective in backup, got %+v (err=%v)", objs, err)
	}
	_ = restored.Close()

	// Overwrite with newer commit succeeds
	if _, err := store.CreateMemory(MemoryInput{
		Title:    "WAL Second Commit",
		Content:  "Included in overwritten backup",
		Category: "fact",
	}); err != nil {
		t.Fatalf("CreateMemory 2: %v", err)
	}
	if err := store.Backup(backupPath, true); err != nil {
		t.Fatalf("Backup overwrite: %v", err)
	}
	restored2, err := Open(backupPath)
	if err != nil {
		t.Fatalf("open restored2 db: %v", err)
	}
	defer restored2.Close()
	mems2, err := restored2.ListMemories("WAL Second Commit", "fact", "", "", 10)
	if err != nil || len(mems2) != 1 {
		t.Fatalf("expected second WAL memory in overwritten backup, got %d (err=%v)", len(mems2), err)
	}
}

func TestListCharactersSortedByCharacterID(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "sort.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	inputs := []struct {
		id        string
		name      string
		connected bool
	}{
		{"1000000148", "PilotD", true},
		{"10", "PilotB", false},
		{"1000000147", "PilotC", false},
		{"9", "PilotA", true},
	}
	for _, tc := range inputs {
		if err := store.UpsertCharacterState(map[string]any{
			"character_id":   tc.id,
			"character_name": tc.name,
			"connected":      tc.connected,
		}); err != nil {
			t.Fatalf("upsert %s: %v", tc.id, err)
		}
	}

	// Updating the highest ID more recently must not change character order.
	if err := store.UpsertCharacterState(map[string]any{
		"character_id":   "1000000148",
		"character_name": "PilotD",
		"connected":      true,
	}); err != nil {
		t.Fatalf("re-upsert 1000000148: %v", err)
	}

	chars, err := store.ListCharacters()
	if err != nil {
		t.Fatalf("list characters: %v", err)
	}
	want := []string{"9", "10", "1000000147", "1000000148"}
	if len(chars) != len(want) {
		t.Fatalf("expected %d characters, got %d", len(want), len(chars))
	}
	for i, w := range want {
		if chars[i]["character_id"] != w {
			t.Fatalf("chars[%d].character_id = %v, want %s", i, chars[i]["character_id"], w)
		}
	}
}

func TestIsHostileShipCycle8(t *testing.T) {
	cases := []struct {
		name string
		ship map[string]any
		want bool
	}{
		{"c8_npc_attacking", map[string]any{"npc": true, "attacking_me": true, "targeting_me": true, "type_name": "Caird"}, true},
		{"c8_npc_idle", map[string]any{"npc": true, "attacking_me": false, "targeting_me": false, "type_name": "Mycena"}, true},
		{"c8_passive_miner", map[string]any{"npc": true, "attacking_me": false, "targeting_me": false, "type_name": "Conservator Drone Miner"}, false},
		{"c8_provoked_miner", map[string]any{"npc": true, "attacking_me": true, "targeting_me": true, "type_name": "Conservator Drone Miner"}, true},
		{"c8_player_neutral", map[string]any{"npc": false, "attacking_me": false, "targeting_me": false, "type_name": "Assembly"}, false},
		{"c8_player_locking", map[string]any{"npc": false, "attacking_me": false, "targeting_me": true, "type_name": "Assembly"}, true},
		{"legacy_hostile", map[string]any{"is_npc": false, "hostile": true}, true},
	}
	for _, tc := range cases {
		if got := IsHostileShip(tc.ship); got != tc.want {
			t.Fatalf("%s: IsHostileShip() = %v, want %v", tc.name, got, tc.want)
		}
	}

	store, err := Open(filepath.Join(t.TempDir(), "c8hostiles.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	if err := store.UpsertCharacterState(map[string]any{
		"character_id":   "1000000148",
		"character_name": "Cycle8Pilot",
		"connected":      true,
		"ships": map[string]any{
			"ships": []any{
				map[string]any{"npc": true, "attacking_me": true, "targeting_me": true, "type_name": "Caird"},
				map[string]any{"npc": true, "attacking_me": false, "targeting_me": false, "type_name": "Conservator Drone Miner"},
				map[string]any{"npc": false, "attacking_me": false, "targeting_me": false, "type_name": "Assembly"},
			},
		},
	}); err != nil {
		t.Fatalf("upsert character: %v", err)
	}
	chars, err := store.ListCharacters()
	if err != nil || len(chars) != 1 {
		t.Fatalf("list characters: %v", err)
	}
	if chars[0]["hostiles_count"] != 1 {
		t.Fatalf("expected hostiles_count=1, got %v", chars[0]["hostiles_count"])
	}
}

func TestSetCharacterActivityAndPreservation(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "activity.db")

	// Simulate a legacy DB missing activity_* columns to verify migration.
	rawConn, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open legacy sqlite: %v", err)
	}
	_, err = rawConn.Exec(`
		CREATE TABLE characters (
			character_id TEXT PRIMARY KEY,
			character_name TEXT NOT NULL,
			connected INTEGER NOT NULL DEFAULT 0,
			instance_id TEXT,
			solar_system_id TEXT,
			solar_system_name TEXT,
			ship_item_id TEXT,
			ship_name TEXT,
			ship_type TEXT,
			berthed INTEGER,
			in_space INTEGER,
			hull_hp REAL,
			hull_damage REAL,
			fuel REAL,
			fuel_capacity REAL,
			capacitor REAL,
			capacitor_capacity REAL,
			power_output REAL,
			power_load REAL,
			cargo_used REAL,
			cargo_capacity REAL,
			temp_internal REAL,
			temp_external REAL,
			temp_state TEXT,
			shell_condition TEXT,
			shell_vitality INTEGER,
			warp_scrambled INTEGER,
			hostiles_count INTEGER NOT NULL DEFAULT 0,
			state_json TEXT NOT NULL DEFAULT '{}',
			last_seen_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		INSERT INTO characters (character_id, character_name, connected, last_seen_at, updated_at)
		VALUES ('1000000148', 'Pilot01', 1, '2026-12-12T00:00:00Z', '2026-12-12T00:00:00Z');
	`)
	_ = rawConn.Close()
	if err != nil {
		t.Fatalf("seed legacy characters table: %v", err)
	}

	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open migrated db: %v", err)
	}
	defer store.Close()

	// Unknown character returns nil, nil
	missing, err := store.SetCharacterActivity("NoSuchPilot", "working", "Mining", "agent")
	if err != nil || missing != nil {
		t.Fatalf("expected nil, nil for unknown character, got %+v, err=%v", missing, err)
	}

	// Validation errors
	if _, err := store.SetCharacterActivity("Pilot01", "working", "   ", "agent"); err == nil {
		t.Fatalf("expected error for working status with empty text")
	}
	if _, err := store.SetCharacterActivity("Pilot01", "working", strings.Repeat("x", 241), "agent"); err == nil {
		t.Fatalf("expected error for >240 rune text")
	}
	if _, err := store.SetCharacterActivity("Pilot01", "bogus", "Mining", "agent"); err == nil {
		t.Fatalf("expected error for invalid status")
	}
	if _, err := store.SetCharacterActivity("Pilot01", "working", "Mining", "unknown_src"); err == nil {
		t.Fatalf("expected error for invalid source")
	}

	// Set working by case-insensitive name
	res, err := store.SetCharacterActivity("pilot01", "working", "Mining for Bitumen to build a Doblidoo", "agent")
	if err != nil {
		t.Fatalf("SetCharacterActivity working: %v", err)
	}
	if res["character_id"] != "1000000148" || res["activity_status"] != "working" || res["activity_source"] != "agent" {
		t.Fatalf("unexpected activity result: %+v", res)
	}
	if res["activity_updated_at"] == nil {
		t.Fatalf("expected activity_updated_at to be populated")
	}

	// Live telemetry UpsertCharacterState must preserve explicit activity_* columns
	if err := store.UpsertCharacterState(map[string]any{
		"character_id":   "1000000148",
		"character_name": "Pilot01",
		"connected":      true,
		"system":         map[string]any{"solar_system_id": 30000001, "solar_system_name": "SYS|001"},
	}); err != nil {
		t.Fatalf("UpsertCharacterState: %v", err)
	}
	chars, err := store.ListCharacters()
	if err != nil || len(chars) != 1 {
		t.Fatalf("ListCharacters: %v", err)
	}
	if chars[0]["activity_status"] != "working" || chars[0]["activity_text"] != "Mining for Bitumen to build a Doblidoo" {
		t.Fatalf("expected activity preserved across telemetry upsert, got %+v", chars[0])
	}

	// Set idle by character_id
	idleRes, err := store.SetCharacterActivity("1000000148", "idle", "Waiting for fuel resupply", "operator")
	if err != nil {
		t.Fatalf("SetCharacterActivity idle: %v", err)
	}
	if idleRes["activity_status"] != "idle" || idleRes["activity_text"] != "Waiting for fuel resupply" || idleRes["activity_source"] != "operator" {
		t.Fatalf("unexpected idle result: %+v", idleRes)
	}

	// Clear activity
	clrRes, err := store.SetCharacterActivity("1000000148", "clear", "", "")
	if err != nil {
		t.Fatalf("SetCharacterActivity clear: %v", err)
	}
	if clrRes["activity_status"] != "" || clrRes["activity_text"] != "" || clrRes["activity_source"] != "" || clrRes["activity_updated_at"] != nil {
		t.Fatalf("expected cleared activity fields, got %+v", clrRes)
	}
}

func TestStarterPromptsAvoidPython3Alias(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	prompts, err := store.ListAgentPrompts()
	if err != nil {
		t.Fatalf("ListAgentPrompts: %v", err)
	}
	if len(prompts) == 0 {
		t.Fatalf("expected seeded starter prompts")
	}
	for _, p := range prompts {
		body, _ := p["prompt"].(string)
		if strings.Contains(body, "python3 ") {
			t.Fatalf("starter prompt %q still contains python3: %s", p["name"], body)
		}
	}
}

func TestStarterPromptsAutonomous24x7(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	prompts, err := store.ListAgentPrompts()
	if err != nil {
		t.Fatalf("ListAgentPrompts: %v", err)
	}
	if len(prompts) != 5 {
		t.Fatalf("expected 5 starter prompts, got %d", len(prompts))
	}

	byName := make(map[string]string, len(prompts))
	for _, p := range prompts {
		name, _ := p["name"].(string)
		body, _ := p["prompt"].(string)
		if strings.Contains(body, "python3 ") {
			t.Fatalf("starter prompt %q contains python3: %s", name, body)
		}
		byName[name] = body
	}

	operational := []string{
		"Continue Active Objectives",
		"System Scout & Intel Sync",
		"Mining & Refining Ops",
		"Weekly Missions & Awakening Protocols",
	}
	forbidden := []string{
		"operator approval",
		"fenced decision block",
		"activity.py idle",
		"ask the operator first",
	}
	for _, name := range operational {
		body, ok := byName[name]
		if !ok {
			t.Fatalf("missing operational starter prompt %q", name)
		}
		low := strings.ToLower(body)
		for _, bad := range forbidden {
			if strings.Contains(low, bad) {
				t.Fatalf("starter prompt %q contains forbidden deferral phrase %q", name, bad)
			}
		}
		for _, line := range strings.Split(low, "\n") {
			if strings.Contains(line, "ask the operator") &&
				!strings.Contains(line, "never ") &&
				!strings.Contains(line, "do not ") &&
				!strings.Contains(line, "without ") {
				t.Fatalf("starter prompt %q contains un-negated 'ask the operator': %q", name, line)
			}
		}
		if !strings.Contains(low, "24/7") {
			t.Fatalf("starter prompt %q missing 24/7 continuity directive", name)
		}
		if !strings.Contains(low, "next steps:") {
			t.Fatalf("starter prompt %q missing no-Next-Steps directive", name)
		}
		if !strings.Contains(low, "impossible") {
			t.Fatalf("starter prompt %q missing upfront impossible-task handling", name)
		}
	}
}

func TestResetAgentPromptsToDefaults(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	initial, err := store.ListAgentPrompts()
	if err != nil || len(initial) < len(starterPrompts) {
		t.Fatalf("ListAgentPrompts: err=%v len=%d", err, len(initial))
	}

	// Edit one built-in starter prompt and delete another.
	firstID := initial[0]["id"].(int64)
	if _, err := store.UpdateAgentPrompt(firstID, map[string]any{
		"prompt":      "stale custom override",
		"description": "stale desc",
	}); err != nil {
		t.Fatalf("UpdateAgentPrompt: %v", err)
	}
	secondID := initial[1]["id"].(int64)
	if ok, err := store.DeleteAgentPrompt(secondID); err != nil || !ok {
		t.Fatalf("DeleteAgentPrompt: ok=%v err=%v", ok, err)
	}

	// Add a custom preset that should be preserved on reset.
	if _, err := store.CreateAgentPrompt(AgentPromptInput{
		Name:   "My Custom Preset",
		Prompt: "Custom operator instructions",
	}); err != nil {
		t.Fatalf("CreateAgentPrompt: %v", err)
	}

	reset, err := store.ResetAgentPromptsToDefaults()
	if err != nil {
		t.Fatalf("ResetAgentPromptsToDefaults: %v", err)
	}

	byName := make(map[string]map[string]any, len(reset))
	for _, p := range reset {
		name, _ := p["name"].(string)
		byName[name] = p
	}
	for _, want := range starterPrompts {
		got, ok := byName[want.name]
		if !ok {
			t.Fatalf("missing starter prompt %q after reset", want.name)
		}
		if got["prompt"] != want.prompt || got["description"] != want.description {
			t.Fatalf("starter prompt %q not reset to default: got=%+v", want.name, got)
		}
		if body, _ := got["prompt"].(string); strings.Contains(body, "python3 ") {
			t.Fatalf("starter prompt %q contains python3 after reset", want.name)
		}
	}
	custom, ok := byName["My Custom Preset"]
	if !ok || custom["prompt"] != "Custom operator instructions" {
		t.Fatalf("expected custom prompt preserved after reset, got %+v", custom)
	}
}

func TestCharacterSyncHzPersistenceAndLegacyMigration(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "chars-sync-legacy.db")
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	_, err = raw.Exec(`
		CREATE TABLE characters (
			character_id TEXT PRIMARY KEY,
			character_name TEXT NOT NULL,
			connected INTEGER NOT NULL DEFAULT 0,
			instance_id TEXT,
			solar_system_id TEXT,
			solar_system_name TEXT,
			ship_item_id TEXT,
			ship_name TEXT,
			ship_type TEXT,
			berthed INTEGER,
			in_space INTEGER,
			hull_hp REAL,
			hull_damage REAL,
			fuel REAL,
			fuel_capacity REAL,
			capacitor REAL,
			capacitor_capacity REAL,
			power_output REAL,
			power_load REAL,
			cargo_used REAL,
			cargo_capacity REAL,
			temp_internal REAL,
			temp_external REAL,
			temp_state TEXT,
			shell_condition TEXT,
			shell_vitality INTEGER,
			warp_scrambled INTEGER,
			hostiles_count INTEGER NOT NULL DEFAULT 0,
			state_json TEXT NOT NULL DEFAULT '{}',
			last_seen_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
	`)
	if err != nil {
		t.Fatalf("create legacy characters table: %v", err)
	}
	_ = raw.Close()

	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open migrated db: %v", err)
	}
	defer store.Close()

	if err := store.UpsertCharacterState(map[string]any{
		"character_id":   "1000001",
		"character_name": "Pilot01",
		"connected":      true,
		"sync": map[string]any{
			"hz":          10.25,
			"sample_hz":   10.25,
			"avg_rtt_ms":  97.6,
			"requests_ok": 10,
			"transport":   "mcp",
		},
	}); err != nil {
		t.Fatalf("UpsertCharacterState with sync: %v", err)
	}
	if err := store.UpsertCharacterState(map[string]any{
		"character_id":   "1000002",
		"character_name": "Pilot02",
		"connected":      true,
	}); err != nil {
		t.Fatalf("UpsertCharacterState without sync: %v", err)
	}

	chars, err := store.ListCharacters()
	if err != nil || len(chars) != 2 {
		t.Fatalf("ListCharacters: err=%v len=%d", err, len(chars))
	}
	if v, ok := chars[0]["sync_hz"].(float64); !ok || math.Abs(v-10.25) > 1e-6 {
		t.Fatalf("expected chars[0].sync_hz=10.25, got %v", chars[0]["sync_hz"])
	}
	if chars[1]["sync_hz"] != nil {
		t.Fatalf("expected chars[1].sync_hz=nil when absent, got %v", chars[1]["sync_hz"])
	}
}
