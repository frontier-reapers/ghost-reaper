// Package db implements the shared SQLite long-term memory and live telemetry store.
// It uses the exact same schema as dashboard/db.py so Go and Python tools share data/memory.db.
package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

var (
	ValidCategories = map[string]bool{
		"intel":          true,
		"threat":         true,
		"infrastructure": true,
		"goal":           true,
		"fact":           true,
		"incident":       true,
		"note":           true,
	}
	ValidConfidence = map[string]bool{
		"observed": true,
		"inferred": true,
		"operator": true,
	}
	ValidSeverity = map[string]bool{
		"info":     true,
		"warn":     true,
		"critical": true,
	}
	ValidActivityStatuses = map[string]bool{
		"":        true,
		"working": true,
		"idle":    true,
	}
	ValidActivitySources = map[string]bool{
		"":         true,
		"agent":    true,
		"operator": true,
		"runner":   true,
	}
)

const schemaSQL = `
PRAGMA journal_mode = WAL;
PRAGMA foreign_keys = ON;
PRAGMA busy_timeout = 5000;

CREATE TABLE IF NOT EXISTS characters (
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
    sync_hz REAL,
    activity_status TEXT NOT NULL DEFAULT '',
    activity_text TEXT NOT NULL DEFAULT '',
    activity_source TEXT NOT NULL DEFAULT '',
    activity_updated_at TEXT,
    state_json TEXT NOT NULL DEFAULT '{}',
    last_seen_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS systems (
    solar_system_id TEXT PRIMARY KEY,
    solar_system_name TEXT,
    resource_label TEXT,
    resource_potential INTEGER,
    infestation_label TEXT,
    infestation_index INTEGER,
    crude_label TEXT,
    composition_json TEXT NOT NULL DEFAULT '[]',
    discovered_by TEXT,
    first_seen_at TEXT NOT NULL,
    last_seen_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS structures (
    structure_id TEXT PRIMARY KEY,
    name TEXT,
    type_name TEXT,
    solar_system_id TEXT,
    solar_system_name TEXT,
    owner_character TEXT,
    is_owned INTEGER NOT NULL DEFAULT 0,
    details_json TEXT NOT NULL DEFAULT '{}',
    last_seen_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS memories (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    category TEXT NOT NULL DEFAULT 'note',
    key TEXT,
    title TEXT NOT NULL,
    content TEXT NOT NULL,
    solar_system_id TEXT,
    solar_system_name TEXT,
    character_name TEXT,
    tags_json TEXT NOT NULL DEFAULT '[]',
    confidence TEXT NOT NULL DEFAULT 'observed',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_memories_category ON memories(category);
CREATE INDEX IF NOT EXISTS idx_memories_system ON memories(solar_system_id);
CREATE INDEX IF NOT EXISTS idx_memories_character ON memories(character_name);
CREATE INDEX IF NOT EXISTS idx_memories_updated ON memories(updated_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS idx_memories_key_unique ON memories(key) WHERE key IS NOT NULL AND key != '';

CREATE TABLE IF NOT EXISTS events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    character_id TEXT,
    character_name TEXT,
    event_type TEXT NOT NULL,
    severity TEXT NOT NULL DEFAULT 'info',
    summary TEXT NOT NULL,
    payload_json TEXT NOT NULL DEFAULT '{}',
    occurred_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_events_occurred ON events(occurred_at DESC);
CREATE INDEX IF NOT EXISTS idx_events_character ON events(character_id, occurred_at DESC);

CREATE TABLE IF NOT EXISTS pairings (
    character_id TEXT PRIMARY KEY,
    character_name TEXT NOT NULL,
    program_name TEXT NOT NULL,
    scopes TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    paired_at TEXT,
    last_error TEXT,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS alert_settings (
    character_id TEXT PRIMARY KEY,
    auto_steer INTEGER NOT NULL DEFAULT 1,
    updated_at TEXT NOT NULL
);
`

func UTCNow() string {
	return time.Now().UTC().Format(time.RFC3339)
}

type MemoryDB struct {
	Path    string
	sql     *sql.DB
	statsMu sync.Mutex
	stats   *statsTracker
}

func Open(dbPath string) (*MemoryDB, error) {
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o700); err != nil {
		return nil, err
	}
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)", absPath)
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(1) // SQLite serializes writes cleanly with single writer pool
	if _, err := conn.Exec(schemaSQL); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("init schema: %w", err)
	}
	if err := migrateCharactersSchema(conn); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("migrate characters schema: %w", err)
	}
	if _, err := conn.Exec(statsSchemaSQL); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("init stats schema: %w", err)
	}
	if err := migrateStatsSchema(conn); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("migrate stats schema: %w", err)
	}
	if _, err := conn.Exec(promptsSchemaSQL); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("init prompts schema: %w", err)
	}
	if err := seedStarterPrompts(conn); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("seed starter prompts: %w", err)
	}
	if _, err := conn.Exec(mcpsSchemaSQL); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("init mcps schema: %w", err)
	}
	if _, err := conn.Exec(objectivesSchemaSQL); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("init objectives schema: %w", err)
	}
	if _, err := conn.Exec(intelSchemaSQL); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("init intel schema: %w", err)
	}
	if err := migrateIntelSchema(conn); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("migrate intel schema: %w", err)
	}
	if err := backfillIntelSchema(conn); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("backfill intel schema: %w", err)
	}
	// Clear any interrupted in-flight pairing records from a prior process exit.
	_, _ = conn.Exec(`
		UPDATE pairings
		SET status = 'error',
		    last_error = 'Previous pairing attempt was interrupted; click Pair to retry.',
		    updated_at = ?
		WHERE status = 'pending'
	`, UTCNow())
	_ = os.Chmod(absPath, 0o600)
	_ = os.Chmod(absPath+"-wal", 0o600)
	_ = os.Chmod(absPath+"-shm", 0o600)
	return &MemoryDB{Path: absPath, sql: conn, stats: newStatsTracker()}, nil
}

func (m *MemoryDB) Close() error {
	if m == nil || m.sql == nil {
		return nil
	}
	return m.sql.Close()
}

// Backup writes a consistent online SQLite snapshot (including any pending WAL
// commits) to destPath without requiring a shutdown.
func (m *MemoryDB) Backup(destPath string, overwrite bool) error {
	if m == nil || m.sql == nil {
		return errors.New("database is not open")
	}
	cleanDest := strings.TrimSpace(destPath)
	if cleanDest == "" {
		return errors.New("backup destination path is required")
	}
	absDest, err := filepath.Abs(cleanDest)
	if err != nil {
		return fmt.Errorf("resolve backup path: %w", err)
	}
	if strings.EqualFold(absDest, m.Path) {
		return errors.New("backup destination cannot be the active database file")
	}
	if !overwrite {
		if _, err := os.Stat(absDest); err == nil {
			return fmt.Errorf("backup destination already exists: %s (pass --overwrite to replace)", absDest)
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("stat backup destination: %w", err)
		}
	}

	destDir := filepath.Dir(absDest)
	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return fmt.Errorf("create backup dir: %w", err)
	}
	tmpFile, err := os.CreateTemp(destDir, ".ghost-reaper-backup-*.db")
	if err != nil {
		return fmt.Errorf("create temp backup file: %w", err)
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	_ = os.Remove(tmpPath)
	defer os.Remove(tmpPath)

	if _, err := m.sql.Exec(`VACUUM INTO ?`, tmpPath); err != nil {
		return fmt.Errorf("vacuum into backup: %w", err)
	}
	_ = os.Chmod(tmpPath, 0o600)

	if overwrite {
		_ = os.Remove(absDest)
	}
	if err := os.Rename(tmpPath, absDest); err != nil {
		return fmt.Errorf("finalize backup file: %w", err)
	}
	_ = os.Chmod(absDest, 0o600)
	return nil
}

func asStrID(v any) *string {
	if v == nil {
		return nil
	}
	switch t := v.(type) {
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return nil
		}
		return &s
	case json.Number:
		s := t.String()
		return &s
	case float64:
		s := fmt.Sprintf("%.0f", t)
		return &s
	case int64:
		s := fmt.Sprintf("%d", t)
		return &s
	case int:
		s := fmt.Sprintf("%d", t)
		return &s
	default:
		s := fmt.Sprintf("%v", v)
		if s == "" {
			return nil
		}
		return &s
	}
}

func mapVal(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	if v, ok := m[key].(map[string]any); ok {
		return v
	}
	return nil
}

func strPtr(m map[string]any, key string) *string {
	if m == nil {
		return nil
	}
	if v, ok := m[key].(string); ok && v != "" {
		return &v
	}
	return nil
}

func floatPtr(m map[string]any, key string) *float64 {
	if m == nil {
		return nil
	}
	switch v := m[key].(type) {
	case float64:
		return &v
	case int:
		f := float64(v)
		return &f
	case int64:
		f := float64(v)
		return &f
	case json.Number:
		if f, err := v.Float64(); err == nil {
			return &f
		}
	}
	return nil
}

func intPtr(m map[string]any, key string) *int64 {
	if m == nil {
		return nil
	}
	switch v := m[key].(type) {
	case int64:
		return &v
	case int:
		i := int64(v)
		return &i
	case float64:
		i := int64(v)
		return &i
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return &i
		}
	}
	return nil
}

func boolIntPtr(m map[string]any, key string) *int {
	if m == nil {
		return nil
	}
	if v, ok := m[key].(bool); ok {
		if v {
			one := 1
			return &one
		}
		zero := 0
		return &zero
	}
	return nil
}

// IsHostileShip reports whether a list_ships entry represents an active threat or hostile NPC.
// Cycle 8 list_ships uses `npc`, `attacking_me`, and `targeting_me`; legacy payloads may use
// `is_npc`, `hostile`, or `disposition`. Passive Conservator Drone Miners are excluded unless
// they are actively targeting or attacking the ship.
func IsHostileShip(sm map[string]any) bool {
	if sm == nil {
		return false
	}
	if h, _ := sm["hostile"].(bool); h {
		return true
	}
	if att, _ := sm["attacking_me"].(bool); att {
		return true
	}
	if tgt, _ := sm["targeting_me"].(bool); tgt {
		return true
	}
	if disp, _ := sm["disposition"].(string); disp != "" {
		lowerDisp := strings.ToLower(strings.TrimSpace(disp))
		if lowerDisp == "hostile" || lowerDisp == "enemy" {
			return true
		}
	}
	npc, _ := sm["npc"].(bool)
	if !npc {
		npc, _ = sm["is_npc"].(bool)
	}
	if !npc {
		return false
	}
	tname, _ := sm["type_name"].(string)
	if strings.Contains(strings.ToLower(tname), "conservator drone miner") {
		return false
	}
	return true
}

// UpsertCharacterState persists a live character snapshot.
func (m *MemoryDB) UpsertCharacterState(snapshot map[string]any) error {
	charID := asStrID(snapshot["character_id"])
	if charID == nil {
		return errors.New("snapshot missing character_id")
	}
	charName := "Unknown"
	if n, ok := snapshot["character_name"].(string); ok && n != "" {
		charName = n
	}

	connected := 1
	if c, ok := snapshot["connected"].(bool); ok && !c {
		connected = 0
	}

	ship := mapVal(snapshot, "ship")
	vitals := mapVal(snapshot, "vitals")
	temp := mapVal(snapshot, "temperature")
	shell := mapVal(snapshot, "shell")
	sysMap := mapVal(snapshot, "system")
	ships := mapVal(snapshot, "ships")
	syncMap := mapVal(snapshot, "sync")

	hostiles := 0
	if ships != nil {
		if list, ok := ships["ships"].([]any); ok {
			for _, item := range list {
				if sm, ok := item.(map[string]any); ok {
					if IsHostileShip(sm) {
						hostiles++
					}
				}
			}
		}
	}

	sysID := asStrID(sysMap["solar_system_id"])
	if sysID == nil {
		sysID = asStrID(ship["solar_system_id"])
	}
	if sysID == nil {
		sysID = asStrID(snapshot["solar_system_id"])
	}
	shipItemID := asStrID(ship["ship_item_id"])
	if shipItemID == nil {
		shipItemID = asStrID(snapshot["ship_item_id"])
	}

	stateBytes, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	now := UTCNow()

	_, err = m.sql.Exec(`
		INSERT INTO characters (
			character_id, character_name, connected, instance_id,
			solar_system_id, solar_system_name,
			ship_item_id, ship_name, ship_type, berthed, in_space,
			hull_hp, hull_damage, fuel, fuel_capacity,
			capacitor, capacitor_capacity, power_output, power_load,
			cargo_used, cargo_capacity,
			temp_internal, temp_external, temp_state,
			shell_condition, shell_vitality,
			warp_scrambled, hostiles_count, sync_hz,
			state_json, last_seen_at, updated_at
		) VALUES (
			?, ?, ?, ?,
			?, ?,
			?, ?, ?, ?, ?,
			?, ?, ?, ?,
			?, ?, ?, ?,
			?, ?,
			?, ?, ?,
			?, ?,
			?, ?, ?,
			?, ?, ?
		)
		ON CONFLICT(character_id) DO UPDATE SET
			character_name = excluded.character_name,
			connected = excluded.connected,
			instance_id = excluded.instance_id,
			solar_system_id = excluded.solar_system_id,
			solar_system_name = COALESCE(excluded.solar_system_name, characters.solar_system_name),
			ship_item_id = excluded.ship_item_id,
			ship_name = excluded.ship_name,
			ship_type = excluded.ship_type,
			berthed = excluded.berthed,
			in_space = excluded.in_space,
			hull_hp = excluded.hull_hp,
			hull_damage = excluded.hull_damage,
			fuel = excluded.fuel,
			fuel_capacity = excluded.fuel_capacity,
			capacitor = excluded.capacitor,
			capacitor_capacity = excluded.capacitor_capacity,
			power_output = excluded.power_output,
			power_load = excluded.power_load,
			cargo_used = excluded.cargo_used,
			cargo_capacity = excluded.cargo_capacity,
			temp_internal = excluded.temp_internal,
			temp_external = excluded.temp_external,
			temp_state = excluded.temp_state,
			shell_condition = excluded.shell_condition,
			shell_vitality = excluded.shell_vitality,
			warp_scrambled = excluded.warp_scrambled,
			hostiles_count = excluded.hostiles_count,
			sync_hz = excluded.sync_hz,
			state_json = excluded.state_json,
			last_seen_at = excluded.last_seen_at,
			updated_at = excluded.updated_at
	`,
		*charID, charName, connected, strPtr(snapshot, "instance_id"),
		sysID, strPtr(sysMap, "solar_system_name"),
		shipItemID, strPtr(ship, "ship_name"), strPtr(ship, "type_name"), boolIntPtr(ship, "berthed"), boolIntPtr(ship, "in_space"),
		floatPtr(vitals, "hull_hp"), floatPtr(vitals, "hull_damage"), floatPtr(vitals, "fuel"), floatPtr(vitals, "fuel_capacity"),
		floatPtr(vitals, "capacitor"), floatPtr(vitals, "capacitor_capacity"), floatPtr(vitals, "power_output"), floatPtr(vitals, "power_load"),
		floatPtr(vitals, "cargo_used"), floatPtr(vitals, "cargo_capacity"),
		floatPtr(temp, "internal"), floatPtr(temp, "external"), strPtr(temp, "state"),
		strPtr(shell, "condition"), intPtr(shell, "vitality"),
		boolIntPtr(vitals, "warp_scrambled"), hostiles, floatPtr(syncMap, "hz"),
		string(stateBytes), now, now,
	)
	return err
}

// MarkDisconnectedExcept marks connected characters not in activeIDs as disconnected.
func (m *MemoryDB) MarkDisconnectedExcept(activeIDs map[string]bool) ([]string, error) {
	rows, err := m.sql.Query(`SELECT character_id, character_name FROM characters WHERE connected = 1`)
	if err != nil {
		return nil, err
	}
	type pair struct{ id, name string }
	var toDisconnect []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.id, &p.name); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if !activeIDs[p.id] {
			toDisconnect = append(toDisconnect, p)
		}
	}
	_ = rows.Close()

	now := UTCNow()
	names := make([]string, 0, len(toDisconnect))
	for _, p := range toDisconnect {
		if _, err := m.sql.Exec(`UPDATE characters SET connected = 0, updated_at = ? WHERE character_id = ?`, now, p.id); err != nil {
			return nil, err
		}
		names = append(names, p.name)
	}
	return names, nil
}

func nullStr(ns sql.NullString) any {
	if ns.Valid {
		return ns.String
	}
	return nil
}

func nullFloat(nf sql.NullFloat64) any {
	if nf.Valid {
		return nf.Float64
	}
	return nil
}

func nullInt(ni sql.NullInt64) any {
	if ni.Valid {
		return ni.Int64
	}
	return nil
}

func nullBool(ni sql.NullInt64) any {
	if ni.Valid {
		return ni.Int64 != 0
	}
	return nil
}

// ListCharacters returns all known characters ordered stably by character_id.
func (m *MemoryDB) ListCharacters() ([]map[string]any, error) {
	rows, err := m.sql.Query(`
		SELECT
			character_id, character_name, connected, instance_id,
			solar_system_id, solar_system_name,
			ship_item_id, ship_name, ship_type, berthed, in_space,
			hull_hp, hull_damage, fuel, fuel_capacity,
			capacitor, capacitor_capacity, power_output, power_load,
			cargo_used, cargo_capacity,
			temp_internal, temp_external, temp_state,
			shell_condition, shell_vitality,
			warp_scrambled, hostiles_count, sync_hz,
			activity_status, activity_text, activity_source, activity_updated_at,
			state_json, last_seen_at, updated_at
		FROM characters
		ORDER BY CAST(character_id AS INTEGER) ASC, character_id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			charID, charName, stateJSON, lastSeen, updatedAt string
			actStatus, actText, actSource                    string
			connected, hostiles                              int
			instanceID, sysID, sysName                       sql.NullString
			shipItemID, shipName, shipType                   sql.NullString
			berthed, inSpace, shellVit, warpScrambled        sql.NullInt64
			hullHP, hullDmg, fuel, fuelCap                   sql.NullFloat64
			cap, capCap, pwrOut, pwrLoad                     sql.NullFloat64
			cargoUsed, cargoCap, tempInt, tempExt            sql.NullFloat64
			syncHz                                         sql.NullFloat64
			tempState, shellCond, actUpdatedAt               sql.NullString
		)
		if err := rows.Scan(
			&charID, &charName, &connected, &instanceID,
			&sysID, &sysName,
			&shipItemID, &shipName, &shipType, &berthed, &inSpace,
			&hullHP, &hullDmg, &fuel, &fuelCap,
			&cap, &capCap, &pwrOut, &pwrLoad,
			&cargoUsed, &cargoCap,
			&tempInt, &tempExt, &tempState,
			&shellCond, &shellVit,
			&warpScrambled, &hostiles, &syncHz,
			&actStatus, &actText, &actSource, &actUpdatedAt,
			&stateJSON, &lastSeen, &updatedAt,
		); err != nil {
			return nil, err
		}
		var stateObj map[string]any
		if err := json.Unmarshal([]byte(stateJSON), &stateObj); err != nil {
			stateObj = map[string]any{}
		}
		out = append(out, map[string]any{
			"character_id":        charID,
			"character_name":      charName,
			"connected":           connected != 0,
			"instance_id":         nullStr(instanceID),
			"solar_system_id":     nullStr(sysID),
			"solar_system_name":   nullStr(sysName),
			"ship_item_id":        nullStr(shipItemID),
			"ship_name":           nullStr(shipName),
			"ship_type":           nullStr(shipType),
			"berthed":             nullBool(berthed),
			"in_space":            nullBool(inSpace),
			"hull_hp":             nullFloat(hullHP),
			"hull_damage":         nullFloat(hullDmg),
			"fuel":                nullFloat(fuel),
			"fuel_capacity":       nullFloat(fuelCap),
			"capacitor":           nullFloat(cap),
			"capacitor_capacity":  nullFloat(capCap),
			"power_output":        nullFloat(pwrOut),
			"power_load":          nullFloat(pwrLoad),
			"cargo_used":          nullFloat(cargoUsed),
			"cargo_capacity":      nullFloat(cargoCap),
			"temp_internal":       nullFloat(tempInt),
			"temp_external":       nullFloat(tempExt),
			"temp_state":          nullStr(tempState),
			"shell_condition":     nullStr(shellCond),
			"shell_vitality":      nullInt(shellVit),
			"warp_scrambled":      nullBool(warpScrambled),
			"hostiles_count":      hostiles,
			"sync_hz":             nullFloat(syncHz),
			"activity_status":     actStatus,
			"activity_text":       actText,
			"activity_source":     actSource,
			"activity_updated_at": nullStr(actUpdatedAt),
			"state":               stateObj,
			"last_seen_at":        lastSeen,
			"updated_at":          updatedAt,
		})
	}
	return out, rows.Err()
}

func migrateCharactersSchema(conn *sql.DB) error {
	return ensureTableColumns(conn, "characters", map[string]string{
		"sync_hz":             "REAL",
		"activity_status":     "TEXT NOT NULL DEFAULT ''",
		"activity_text":       "TEXT NOT NULL DEFAULT ''",
		"activity_source":     "TEXT NOT NULL DEFAULT ''",
		"activity_updated_at": "TEXT",
	})
}

// SetCharacterActivity sets, updates, or clears the explicit explanatory activity status for a character
// matched by character_id or case-insensitive character_name. Returns nil, nil if no matching character exists.
func (m *MemoryDB) SetCharacterActivity(identifier, status, text, source string) (map[string]any, error) {
	ident := strings.TrimSpace(identifier)
	if ident == "" {
		return nil, errors.New("character identifier is required")
	}

	var charID, charName string
	err := m.sql.QueryRow(`
		SELECT character_id, character_name
		FROM characters
		WHERE character_id = ? OR LOWER(character_name) = LOWER(?)
		LIMIT 1
	`, ident, ident).Scan(&charID, &charName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	cleanText := strings.TrimSpace(text)
	if utf8.RuneCountInString(cleanText) > 240 {
		return nil, errors.New("activity text must be <= 240 characters")
	}

	cleanStatus := strings.ToLower(strings.TrimSpace(status))
	clearing := cleanStatus == "clear" || cleanStatus == "auto" || (cleanStatus == "" && cleanText == "")
	if clearing {
		cleanStatus = ""
		cleanText = ""
	} else {
		if cleanStatus == "" && cleanText != "" {
			cleanStatus = "working"
		}
		if !ValidActivityStatuses[cleanStatus] {
			return nil, errors.New("status must be one of: working, idle, clear")
		}
		if cleanStatus == "working" && cleanText == "" {
			return nil, errors.New("activity text is required when status is working")
		}
	}

	cleanSource := strings.ToLower(strings.TrimSpace(source))
	var updatedAt any
	if clearing {
		cleanSource = ""
		updatedAt = nil
	} else {
		if cleanSource == "" {
			cleanSource = "operator"
		}
		if !ValidActivitySources[cleanSource] {
			return nil, errors.New("source must be one of: agent, operator, runner")
		}
		updatedAt = UTCNow()
	}

	if _, err := m.sql.Exec(`
		UPDATE characters
		SET activity_status = ?,
		    activity_text = ?,
		    activity_source = ?,
		    activity_updated_at = ?
		WHERE character_id = ?
	`, cleanStatus, cleanText, cleanSource, updatedAt, charID); err != nil {
		return nil, err
	}

	var actUpdatedOut any
	if s, ok := updatedAt.(string); ok && s != "" {
		actUpdatedOut = s
	}
	return map[string]any{
		"character_id":        charID,
		"character_name":      charName,
		"activity_status":     cleanStatus,
		"activity_text":       cleanText,
		"activity_source":     cleanSource,
		"activity_updated_at": actUpdatedOut,
	}, nil
}

// UpsertSystem records discovered solar system intel.
func (m *MemoryDB) UpsertSystem(sysMap map[string]any, discoveredBy string) error {
	sysID := asStrID(sysMap["solar_system_id"])
	if sysID == nil {
		return nil
	}
	compBytes, _ := json.Marshal(sysMap["composition"])
	if string(compBytes) == "null" || len(compBytes) == 0 {
		compBytes = []byte("[]")
	}
	regionName := strPtr(sysMap, "region_name")
	if regionName == nil {
		regionName = strPtr(sysMap, "region")
	}
	spectral := strPtr(sysMap, "spectral_class")
	planetCnt := intPtr(sysMap, "planet_count")
	moonCnt := intPtr(sysMap, "moon_count")
	beltCnt := intPtr(sysMap, "asteroid_belt_count")

	candStatus := "unknown"
	candNotes := ""
	candSource := "auto"
	if s := strPtr(sysMap, "safety_status"); s != nil && ValidSafetyStatuses[strings.ToLower(*s)] {
		candStatus = strings.ToLower(*s)
	} else {
		infIdx := intPtr(sysMap, "infestation_index")
		infLbl := ""
		if p := strPtr(sysMap, "infestation_label"); p != nil {
			infLbl = strings.ToLower(*p)
		}
		if (infIdx != nil && *infIdx >= 4) || strings.Contains(infLbl, "critical") || strings.Contains(infLbl, "severe") || strings.Contains(infLbl, "extreme") || strings.Contains(infLbl, "high") {
			candStatus = "caution"
			candNotes = "Elevated infestation index"
		}
	}
	if n := strPtr(sysMap, "safety_notes"); n != nil {
		candNotes = *n
	}
	if src := strPtr(sysMap, "safety_source"); src != nil && ValidSafetySources[strings.ToLower(*src)] {
		candSource = strings.ToLower(*src)
	}

	var exStatus, exNotes, exSource string
	err := m.sql.QueryRow(`SELECT safety_status, safety_notes, safety_source FROM systems WHERE solar_system_id = ?`, *sysID).Scan(&exStatus, &exNotes, &exSource)
	if err == nil {
		candStatus, candNotes, candSource = resolveAutoSafety(exStatus, exNotes, exSource, candStatus, candNotes, candSource)
	}

	now := UTCNow()
	_, err = m.sql.Exec(`
		INSERT INTO systems (
			solar_system_id, solar_system_name, resource_label, resource_potential,
			infestation_label, infestation_index, crude_label, composition_json,
			region_name, spectral_class, planet_count, moon_count, asteroid_belt_count,
			safety_status, safety_notes, safety_source,
			discovered_by, first_seen_at, last_seen_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(solar_system_id) DO UPDATE SET
			solar_system_name = COALESCE(excluded.solar_system_name, systems.solar_system_name),
			resource_label = COALESCE(excluded.resource_label, systems.resource_label),
			resource_potential = COALESCE(excluded.resource_potential, systems.resource_potential),
			infestation_label = COALESCE(excluded.infestation_label, systems.infestation_label),
			infestation_index = COALESCE(excluded.infestation_index, systems.infestation_index),
			crude_label = COALESCE(excluded.crude_label, systems.crude_label),
			composition_json = excluded.composition_json,
			region_name = COALESCE(excluded.region_name, systems.region_name),
			spectral_class = COALESCE(excluded.spectral_class, systems.spectral_class),
			planet_count = COALESCE(excluded.planet_count, systems.planet_count),
			moon_count = COALESCE(excluded.moon_count, systems.moon_count),
			asteroid_belt_count = COALESCE(excluded.asteroid_belt_count, systems.asteroid_belt_count),
			safety_status = excluded.safety_status,
			safety_notes = excluded.safety_notes,
			safety_source = excluded.safety_source,
			last_seen_at = excluded.last_seen_at
	`,
		*sysID, strPtr(sysMap, "solar_system_name"), strPtr(sysMap, "resource_label"), intPtr(sysMap, "resource_potential"),
		strPtr(sysMap, "infestation_label"), intPtr(sysMap, "infestation_index"), strPtr(sysMap, "crude_label"), string(compBytes),
		regionName, spectral, planetCnt, moonCnt, beltCnt,
		candStatus, candNotes, candSource,
		discoveredBy, now, now,
	)
	return err
}

func (m *MemoryDB) ListSystems() ([]map[string]any, error) {
	rows, err := m.sql.Query(`
		SELECT solar_system_id, solar_system_name, resource_label, resource_potential,
		       infestation_label, infestation_index, crude_label, composition_json,
		       region_name, spectral_class, planet_count, moon_count, asteroid_belt_count,
		       safety_status, safety_notes, safety_source,
		       discovered_by, first_seen_at, last_seen_at
		FROM systems ORDER BY last_seen_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			sysID, compJSON, firstSeen, lastSeen             string
			safetyStatus, safetyNotes, safetySource          string
			sysName, resLbl, infLbl, crudeLbl, discoveredBy  sql.NullString
			regionName, spectralClass                        sql.NullString
			resPot, infIdx, planetCnt, moonCnt, beltCnt      sql.NullInt64
		)
		if err := rows.Scan(
			&sysID, &sysName, &resLbl, &resPot,
			&infLbl, &infIdx, &crudeLbl, &compJSON,
			&regionName, &spectralClass, &planetCnt, &moonCnt, &beltCnt,
			&safetyStatus, &safetyNotes, &safetySource,
			&discoveredBy, &firstSeen, &lastSeen,
		); err != nil {
			return nil, err
		}
		var comp []any
		if err := json.Unmarshal([]byte(compJSON), &comp); err != nil {
			comp = []any{}
		}
		out = append(out, map[string]any{
			"solar_system_id":     sysID,
			"solar_system_name":   nullStr(sysName),
			"resource_label":      nullStr(resLbl),
			"resource_potential":  nullInt(resPot),
			"infestation_label":   nullStr(infLbl),
			"infestation_index":   nullInt(infIdx),
			"crude_label":         nullStr(crudeLbl),
			"composition":         comp,
			"region_name":         nullStr(regionName),
			"spectral_class":      nullStr(spectralClass),
			"planet_count":        nullInt(planetCnt),
			"moon_count":          nullInt(moonCnt),
			"asteroid_belt_count": nullInt(beltCnt),
			"safety_status":       safetyStatus,
			"safety_notes":        safetyNotes,
			"safety_source":       safetySource,
			"discovered_by":       nullStr(discoveredBy),
			"first_seen_at":       firstSeen,
			"last_seen_at":        lastSeen,
		})
	}
	return out, rows.Err()
}

// UpsertStructures records owned or visible structures.
func (m *MemoryDB) UpsertStructures(
	structures []map[string]any,
	ownerCharacter string,
	isOwned bool,
	defaultSystemID string,
	defaultSystemName string,
) error {
	now := UTCNow()
	ownedInt := 0
	if isOwned {
		ownedInt = 1
	}
	for _, s := range structures {
		sid := asStrID(s["structure_id"])
		if sid == nil {
			sid = asStrID(s["item_id"])
		}
		if sid == nil {
			sid = asStrID(s["ball_id"])
		}
		if sid == nil {
			sid = asStrID(s["id"])
		}
		if sid == nil {
			continue
		}
		name := strPtr(s, "name")
		if name == nil {
			name = strPtr(s, "structure_name")
		}
		typeName := strPtr(s, "type_name")
		if typeName == nil {
			typeName = strPtr(s, "kind")
		}
		sysID := asStrID(s["solar_system_id"])
		if sysID == nil && defaultSystemID != "" {
			v := defaultSystemID
			sysID = &v
		}
		sysName := strPtr(s, "solar_system_name")
		if sysName == nil && defaultSystemName != "" {
			v := defaultSystemName
			sysName = &v
		}
		var owner *string
		if isOwned && ownerCharacter != "" {
			v := ownerCharacter
			owner = &v
		} else {
			owner = strPtr(s, "owner_name")
		}
		orbID := ""
		if p := asStrID(s["orbital_id"]); p != nil {
			orbID = *p
		}
		orbName := ""
		if p := strPtr(s, "orbital_name"); p != nil {
			orbName = *p
		}
		candStatus := "unknown"
		candNotes := ""
		candSource := "auto"
		if p := strPtr(s, "safety_status"); p != nil && ValidSafetyStatuses[strings.ToLower(*p)] {
			candStatus = strings.ToLower(*p)
		} else if isOwned {
			candStatus = "safe"
			candNotes = "Owned fleet structure"
		}
		if p := strPtr(s, "safety_notes"); p != nil {
			candNotes = *p
		}
		if p := strPtr(s, "safety_source"); p != nil && ValidSafetySources[strings.ToLower(*p)] {
			candSource = strings.ToLower(*p)
		}
		var exStatus, exNotes, exSource string
		if err := m.sql.QueryRow(`SELECT safety_status, safety_notes, safety_source FROM structures WHERE structure_id = ?`, *sid).Scan(&exStatus, &exNotes, &exSource); err == nil {
			candStatus, candNotes, candSource = resolveAutoSafety(exStatus, exNotes, exSource, candStatus, candNotes, candSource)
		}
		detailsBytes, _ := json.Marshal(s)
		if _, err := m.sql.Exec(`
			INSERT INTO structures (
				structure_id, name, type_name,
				solar_system_id, solar_system_name,
				orbital_id, orbital_name,
				safety_status, safety_notes, safety_source,
				owner_character, is_owned, details_json, last_seen_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(structure_id) DO UPDATE SET
				name = COALESCE(excluded.name, structures.name),
				type_name = COALESCE(excluded.type_name, structures.type_name),
				solar_system_id = COALESCE(excluded.solar_system_id, structures.solar_system_id),
				solar_system_name = COALESCE(excluded.solar_system_name, structures.solar_system_name),
				orbital_id = COALESCE(NULLIF(excluded.orbital_id, ''), structures.orbital_id),
				orbital_name = COALESCE(NULLIF(excluded.orbital_name, ''), structures.orbital_name),
				safety_status = excluded.safety_status,
				safety_notes = excluded.safety_notes,
				safety_source = excluded.safety_source,
				owner_character = COALESCE(excluded.owner_character, structures.owner_character),
				is_owned = MAX(structures.is_owned, excluded.is_owned),
				details_json = excluded.details_json,
				last_seen_at = excluded.last_seen_at
		`, *sid, name, typeName, sysID, sysName, orbID, orbName, candStatus, candNotes, candSource, owner, ownedInt, string(detailsBytes), now); err != nil {
			return err
		}
	}
	return nil
}

func (m *MemoryDB) ListStructures() ([]map[string]any, error) {
	rows, err := m.sql.Query(`
		SELECT structure_id, name, type_name, solar_system_id, solar_system_name,
		       orbital_id, orbital_name, safety_status, safety_notes, safety_source,
		       owner_character, is_owned, details_json, last_seen_at
		FROM structures ORDER BY is_owned DESC, last_seen_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			sid, detailsJSON, lastSeen            string
			orbID, orbName                        string
			safetyStatus, safetyNotes, safetySrc  string
			isOwned                               int
			name, typeName, sysID, sysName, owner sql.NullString
		)
		if err := rows.Scan(&sid, &name, &typeName, &sysID, &sysName, &orbID, &orbName, &safetyStatus, &safetyNotes, &safetySrc, &owner, &isOwned, &detailsJSON, &lastSeen); err != nil {
			return nil, err
		}
		var details map[string]any
		if err := json.Unmarshal([]byte(detailsJSON), &details); err != nil {
			details = map[string]any{}
		}
		out = append(out, map[string]any{
			"structure_id":      sid,
			"name":              nullStr(name),
			"type_name":         nullStr(typeName),
			"solar_system_id":   nullStr(sysID),
			"solar_system_name": nullStr(sysName),
			"orbital_id":        orbID,
			"orbital_name":      orbName,
			"safety_status":     safetyStatus,
			"safety_notes":      safetyNotes,
			"safety_source":     safetySrc,
			"owner_character":   nullStr(owner),
			"is_owned":          isOwned != 0,
			"details":           details,
			"last_seen_at":      lastSeen,
		})
	}
	return out, rows.Err()
}

// MemoryInput represents fields for creating or updating a shared memory entry.
type MemoryInput struct {
	Title           string   `json:"title"`
	Content         string   `json:"content"`
	Category        string   `json:"category"`
	Key             *string  `json:"key"`
	SolarSystemID   *string  `json:"solar_system_id"`
	SolarSystemName *string  `json:"solar_system_name"`
	CharacterName   *string  `json:"character_name"`
	Tags            []string `json:"tags"`
	Confidence      string   `json:"confidence"`
}

func cleanTags(tags []string) []string {
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		s := strings.TrimSpace(t)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (m *MemoryDB) CreateMemory(in MemoryInput) (map[string]any, error) {
	title := strings.TrimSpace(in.Title)
	content := strings.TrimSpace(in.Content)
	if title == "" {
		return nil, errors.New("title is required")
	}
	if content == "" {
		return nil, errors.New("content is required")
	}
	category := strings.ToLower(strings.TrimSpace(in.Category))
	if category == "" {
		category = "note"
	}
	if !ValidCategories[category] {
		return nil, fmt.Errorf("invalid category %q", category)
	}
	confidence := strings.ToLower(strings.TrimSpace(in.Confidence))
	if confidence == "" {
		confidence = "observed"
	}
	if !ValidConfidence[confidence] {
		return nil, fmt.Errorf("invalid confidence %q", confidence)
	}

	var cleanKey *string
	if in.Key != nil && strings.TrimSpace(*in.Key) != "" {
		k := strings.TrimSpace(*in.Key)
		cleanKey = &k
	}
	tagsBytes, _ := json.Marshal(cleanTags(in.Tags))
	now := UTCNow()

	if cleanKey != nil {
		var existingID int64
		err := m.sql.QueryRow(`SELECT id FROM memories WHERE key = ?`, *cleanKey).Scan(&existingID)
		if err == nil {
			if _, err := m.sql.Exec(`
				UPDATE memories
				SET category = ?, title = ?, content = ?,
				    solar_system_id = ?, solar_system_name = ?,
				    character_name = ?, tags_json = ?, confidence = ?, updated_at = ?
				WHERE id = ?
			`, category, title, content, in.SolarSystemID, in.SolarSystemName, in.CharacterName, string(tagsBytes), confidence, now, existingID); err != nil {
				return nil, err
			}
			return m.getMemoryByID(existingID)
		}
	}

	res, err := m.sql.Exec(`
		INSERT INTO memories (
			category, key, title, content,
			solar_system_id, solar_system_name, character_name,
			tags_json, confidence, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, category, cleanKey, title, content, in.SolarSystemID, in.SolarSystemName, in.CharacterName, string(tagsBytes), confidence, now, now)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return m.getMemoryByID(id)
}

func (m *MemoryDB) UpdateMemory(id int64, patch map[string]any) (map[string]any, error) {
	existing, err := m.getMemoryByID(id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	getStr := func(k string) string {
		if v, ok := patch[k].(string); ok {
			return v
		}
		if v, ok := existing[k].(string); ok {
			return v
		}
		return ""
	}
	getOptStr := func(k string) *string {
		if _, exists := patch[k]; exists {
			if v, ok := patch[k].(string); ok && strings.TrimSpace(v) != "" {
				s := strings.TrimSpace(v)
				return &s
			}
			return nil
		}
		if v, ok := existing[k].(string); ok && v != "" {
			s := v
			return &s
		}
		return nil
	}

	title := strings.TrimSpace(getStr("title"))
	content := strings.TrimSpace(getStr("content"))
	if title == "" || content == "" {
		return nil, errors.New("title and content must be non-empty")
	}
	category := strings.ToLower(strings.TrimSpace(getStr("category")))
	if !ValidCategories[category] {
		return nil, fmt.Errorf("invalid category %q", category)
	}
	confidence := strings.ToLower(strings.TrimSpace(getStr("confidence")))
	if !ValidConfidence[confidence] {
		return nil, fmt.Errorf("invalid confidence %q", confidence)
	}

	var tags []string
	if rawTags, ok := patch["tags"]; ok {
		switch tv := rawTags.(type) {
		case []any:
			for _, item := range tv {
				if s, ok := item.(string); ok {
					tags = append(tags, s)
				}
			}
		case []string:
			tags = tv
		case string:
			tags = strings.Split(tv, ",")
		}
	} else if cur, ok := existing["tags"].([]string); ok {
		tags = cur
	}
	tagsBytes, _ := json.Marshal(cleanTags(tags))
	now := UTCNow()

	_, err = m.sql.Exec(`
		UPDATE memories
		SET category = ?, key = ?, title = ?, content = ?,
		    solar_system_id = ?, solar_system_name = ?, character_name = ?,
		    tags_json = ?, confidence = ?, updated_at = ?
		WHERE id = ?
	`, category, getOptStr("key"), title, content, getOptStr("solar_system_id"), getOptStr("solar_system_name"), getOptStr("character_name"), string(tagsBytes), confidence, now, id)
	if err != nil {
		return nil, err
	}
	return m.getMemoryByID(id)
}

func (m *MemoryDB) DeleteMemory(id int64) (bool, error) {
	res, err := m.sql.Exec(`DELETE FROM memories WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (m *MemoryDB) getMemoryByID(id int64) (map[string]any, error) {
	row := m.sql.QueryRow(`
		SELECT id, category, key, title, content,
		       solar_system_id, solar_system_name, character_name,
		       tags_json, confidence, created_at, updated_at
		FROM memories WHERE id = ?
	`, id)
	return scanMemoryRow(row)
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanMemoryRow(r rowScanner) (map[string]any, error) {
	var (
		id                                             int64
		category, title, content, tagsJSON, confidence string
		createdAt, updatedAt                           string
		key, sysID, sysName, charName                  sql.NullString
	)
	if err := r.Scan(
		&id, &category, &key, &title, &content,
		&sysID, &sysName, &charName,
		&tagsJSON, &confidence, &createdAt, &updatedAt,
	); err != nil {
		return nil, err
	}
	var tags []string
	if err := json.Unmarshal([]byte(tagsJSON), &tags); err != nil || tags == nil {
		tags = []string{}
	}
	return map[string]any{
		"id":                id,
		"category":          category,
		"key":               nullStr(key),
		"title":             title,
		"content":           content,
		"solar_system_id":   nullStr(sysID),
		"solar_system_name": nullStr(sysName),
		"character_name":    nullStr(charName),
		"tags":              tags,
		"confidence":        confidence,
		"created_at":        createdAt,
		"updated_at":        updatedAt,
	}, nil
}

// ListMemories searches and filters shared long-term memory entries.
func (m *MemoryDB) ListMemories(query, category, character, systemID string, limit int) ([]map[string]any, error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > 500 {
		limit = 500
	}
	var clauses []string
	var args []any

	if category != "" && category != "all" {
		clauses = append(clauses, "category = ?")
		args = append(args, strings.ToLower(strings.TrimSpace(category)))
	}
	if character != "" {
		clauses = append(clauses, "character_name = ?")
		args = append(args, character)
	}
	if systemID != "" {
		clauses = append(clauses, "solar_system_id = ?")
		args = append(args, systemID)
	}
	if strings.TrimSpace(query) != "" {
		like := "%" + strings.TrimSpace(query) + "%"
		clauses = append(clauses, "(title LIKE ? OR content LIKE ? OR tags_json LIKE ? OR key LIKE ? OR solar_system_name LIKE ?)")
		args = append(args, like, like, like, like, like)
	}

	where := ""
	if len(clauses) > 0 {
		where = "WHERE " + strings.Join(clauses, " AND ")
	}
	args = append(args, limit)

	rows, err := m.sql.Query(fmt.Sprintf(`
		SELECT id, category, key, title, content,
		       solar_system_id, solar_system_name, character_name,
		       tags_json, confidence, created_at, updated_at
		FROM memories %s ORDER BY updated_at DESC, id DESC LIMIT ?
	`, where), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]map[string]any, 0)
	for rows.Next() {
		item, err := scanMemoryRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// RecordEvent appends a fleet telemetry or state transition event (bounded to 2000 rows).
func (m *MemoryDB) RecordEvent(eventType, severity, summary, characterID, characterName string, payload map[string]any) error {
	if !ValidSeverity[severity] {
		severity = "info"
	}
	payloadBytes, _ := json.Marshal(payload)
	if string(payloadBytes) == "null" || len(payloadBytes) == 0 {
		payloadBytes = []byte("{}")
	}
	var cid, cname *string
	if characterID != "" {
		cid = &characterID
	}
	if characterName != "" {
		cname = &characterName
	}
	_, err := m.sql.Exec(`
		INSERT INTO events (character_id, character_name, event_type, severity, summary, payload_json, occurred_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, cid, cname, eventType, severity, summary, string(payloadBytes), UTCNow())
	if err != nil {
		return err
	}
	_, err = m.sql.Exec(`
		DELETE FROM events WHERE id NOT IN (SELECT id FROM events ORDER BY id DESC LIMIT 2000)
	`)
	return err
}

func (m *MemoryDB) ListEvents(characterID string, limit int) ([]map[string]any, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	var (
		rows *sql.Rows
		err  error
	)
	if characterID != "" {
		rows, err = m.sql.Query(`
			SELECT id, character_id, character_name, event_type, severity, summary, payload_json, occurred_at
			FROM events WHERE character_id = ? ORDER BY id DESC LIMIT ?
		`, characterID, limit)
	} else {
		rows, err = m.sql.Query(`
			SELECT id, character_id, character_name, event_type, severity, summary, payload_json, occurred_at
			FROM events ORDER BY id DESC LIMIT ?
		`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			id                                           int64
			eventType, severity, summary, payloadJSON, t string
			cid, cname                                   sql.NullString
		)
		if err := rows.Scan(&id, &cid, &cname, &eventType, &severity, &summary, &payloadJSON, &t); err != nil {
			return nil, err
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(payloadJSON), &payload); err != nil {
			payload = map[string]any{}
		}
		out = append(out, map[string]any{
			"id":             id,
			"character_id":   nullStr(cid),
			"character_name": nullStr(cname),
			"event_type":     eventType,
			"severity":       severity,
			"summary":        summary,
			"payload":        payload,
			"occurred_at":    t,
		})
	}
	return out, rows.Err()
}

func (m *MemoryDB) GetOverview() (map[string]any, error) {
	counts := map[string]int{}
	queries := map[string]string{
		"characters_total":     "SELECT COUNT(*) FROM characters",
		"characters_connected": "SELECT COUNT(*) FROM characters WHERE connected = 1",
		"systems_known":        "SELECT COUNT(*) FROM systems",
		"orbitals_known":       "SELECT COUNT(*) FROM intel_orbitals",
		"resources_known":      "SELECT COUNT(*) FROM intel_resources",
		"npcs_known":           "SELECT COUNT(*) FROM intel_npcs",
		"rifts_total":          "SELECT COUNT(*) FROM intel_rifts",
		"rifts_active":         "SELECT COUNT(*) FROM intel_rifts WHERE status = 'active'",
		"structures_known":     "SELECT COUNT(*) FROM structures",
		"memories_total":       "SELECT COUNT(*) FROM memories",
		"events_total":         "SELECT COUNT(*) FROM events",
	}
	for k, q := range queries {
		var c int
		if err := m.sql.QueryRow(q).Scan(&c); err != nil {
			return nil, err
		}
		counts[k] = c
	}
	var dangerCnt, safeCnt int
	if err := m.sql.QueryRow(`
		SELECT
			COALESCE(SUM(CASE WHEN safety_status = 'dangerous' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN safety_status = 'safe' THEN 1 ELSE 0 END), 0)
		FROM (
			SELECT safety_status FROM intel_npcs
			UNION ALL SELECT safety_status FROM intel_orbitals
			UNION ALL SELECT safety_status FROM structures
			UNION ALL SELECT safety_status FROM intel_rifts
			UNION ALL SELECT safety_status FROM systems
		)
	`).Scan(&dangerCnt, &safeCnt); err != nil {
		return nil, err
	}
	counts["dangerous_known"] = dangerCnt
	counts["safe_known"] = safeCnt

	chars, err := m.ListCharacters()
	if err != nil {
		return nil, err
	}
	systems, err := m.ListSystems()
	if err != nil {
		return nil, err
	}
	structures, err := m.ListStructures()
	if err != nil {
		return nil, err
	}
	events, err := m.ListEvents("", 50)
	if err != nil {
		return nil, err
	}

	pairings, err := m.ListPairings()
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"db_path":    m.Path,
		"counts":     counts,
		"characters": chars,
		"pairings":   pairings,
		"systems":    systems,
		"structures": structures,
		"events":     events,
	}, nil
}

// UpsertPairing stores non-secret pairing metadata (program, scopes, status) for a character.
// Actual pairing keys remain in the local armyofone registry managed by the game client.
func (m *MemoryDB) UpsertPairing(characterID, characterName, programName, scopes, status string, pairedAt, lastError *string) (map[string]any, error) {
	now := UTCNow()
	_, err := m.sql.Exec(`
		INSERT INTO pairings (
			character_id, character_name, program_name, scopes,
			status, paired_at, last_error, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(character_id) DO UPDATE SET
			character_name = excluded.character_name,
			program_name = excluded.program_name,
			scopes = excluded.scopes,
			status = excluded.status,
			paired_at = COALESCE(excluded.paired_at, pairings.paired_at),
			last_error = excluded.last_error,
			updated_at = excluded.updated_at
	`, characterID, characterName, programName, scopes, status, pairedAt, lastError, now)
	if err != nil {
		return nil, err
	}
	return m.GetPairing(characterID)
}

// DisconnectPairing marks a character as locally disconnected in Ghost Reaper so
// authenticated telemetry calls pause until the operator clicks Pair again.
func (m *MemoryDB) DisconnectPairing(characterID, characterName, programName string) (map[string]any, error) {
	charID := strings.TrimSpace(characterID)
	if charID == "" {
		return nil, errors.New("character_id is required")
	}
	charName := strings.TrimSpace(characterName)
	if charName == "" {
		charName = charID
	}
	prog := strings.TrimSpace(programName)
	if prog == "" {
		prog = "ghost-reaper"
	}
	now := UTCNow()
	_, err := m.sql.Exec(`
		INSERT INTO pairings (
			character_id, character_name, program_name, scopes,
			status, paired_at, last_error, updated_at
		) VALUES (?, ?, ?, '', 'disconnected', NULL, NULL, ?)
		ON CONFLICT(character_id) DO UPDATE SET
			character_name = CASE WHEN excluded.character_name != '' THEN excluded.character_name ELSE pairings.character_name END,
			status = 'disconnected',
			paired_at = NULL,
			last_error = NULL,
			updated_at = excluded.updated_at
	`, charID, charName, prog, now)
	if err != nil {
		return nil, err
	}
	return m.GetPairing(charID)
}

func (m *MemoryDB) GetPairing(characterID string) (map[string]any, error) {
	row := m.sql.QueryRow(`
		SELECT character_id, character_name, program_name, scopes, status, paired_at, last_error, updated_at
		FROM pairings WHERE character_id = ?
	`, characterID)
	var (
		cid, cname, prog, scopes, status, updatedAt string
		pairedAt, lastErr                           sql.NullString
	)
	err := row.Scan(&cid, &cname, &prog, &scopes, &status, &pairedAt, &lastErr, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"character_id":   cid,
		"character_name": cname,
		"program_name":   prog,
		"scopes":         scopes,
		"status":         status,
		"paired_at":      nullStr(pairedAt),
		"last_error":     nullStr(lastErr),
		"updated_at":     updatedAt,
	}, nil
}

func (m *MemoryDB) ListPairings() ([]map[string]any, error) {
	rows, err := m.sql.Query(`
		SELECT character_id, character_name, program_name, scopes, status, paired_at, last_error, updated_at
		FROM pairings ORDER BY updated_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			cid, cname, prog, scopes, status, updatedAt string
			pairedAt, lastErr                           sql.NullString
		)
		if err := rows.Scan(&cid, &cname, &prog, &scopes, &status, &pairedAt, &lastErr, &updatedAt); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"character_id":   cid,
			"character_name": cname,
			"program_name":   prog,
			"scopes":         scopes,
			"status":         status,
			"paired_at":      nullStr(pairedAt),
			"last_error":     nullStr(lastErr),
			"updated_at":     updatedAt,
		})
	}
	return out, rows.Err()
}

// ListAlertAutoSteer returns persisted per-character auto_steer preferences.
func (m *MemoryDB) ListAlertAutoSteer() (map[string]bool, error) {
	rows, err := m.sql.Query(`SELECT character_id, auto_steer FROM alert_settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var cid string
		var val int
		if err := rows.Scan(&cid, &val); err != nil {
			return nil, err
		}
		out[cid] = val != 0
	}
	return out, rows.Err()
}

// SetAlertAutoSteer persists a character's auto_steer preference.
func (m *MemoryDB) SetAlertAutoSteer(characterID string, enabled bool) error {
	cid := strings.TrimSpace(characterID)
	if cid == "" {
		return errors.New("character_id is required")
	}
	val := 0
	if enabled {
		val = 1
	}
	now := UTCNow()
	_, err := m.sql.Exec(`
		INSERT INTO alert_settings (character_id, auto_steer, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(character_id) DO UPDATE SET
			auto_steer = excluded.auto_steer,
			updated_at = excluded.updated_at
	`, cid, val, now)
	return err
}
