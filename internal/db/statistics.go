package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// RawMineableTypes lists raw ore and salvage item names tracked for mining statistics.
var RawMineableTypes = map[string]bool{
	"Bloom":            true,
	"Debris":           true,
	"Inkstone":         true,
	"Bitumen":          true,
	"Greenstone":       true,
	"Adamant":          true,
	"Fieldstone":       true,
	"Clinker":          true,
	"Pyroxenite":       true,
	"Brimstone":        true,
	"Basalt":           true,
	"Lampblack":        true,
	"Floe":             true,
	"Noble":            true,
	"Ochre":            true,
	"Peridotite":       true,
	"Evaporite":        true,
	"Hoarfrost":        true,
	"Crude Ore":        true,
	"Cargo Debris":     true,
	"Industrial Waste":    true,
	"Cinderwrack":         true,
	"Crude Matter":        true,
	"Mummified Corpse":    true,
	"Salvageable Debris":  true,
	"Salvageable Section": true,
}

const statsSchemaSQL = `
CREATE TABLE IF NOT EXISTS character_stats_summary (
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
    tokens_in INTEGER NOT NULL DEFAULT 0,
    tokens_out INTEGER NOT NULL DEFAULT 0,
    tokens_cached INTEGER NOT NULL DEFAULT 0,
    sync_samples_count INTEGER NOT NULL DEFAULT 0,
    sync_requests_ok INTEGER NOT NULL DEFAULT 0,
    sync_requests_failed INTEGER NOT NULL DEFAULT 0,
    sync_duration_ms REAL NOT NULL DEFAULT 0.0,
    sync_hz_current REAL NOT NULL DEFAULT 0.0,
    sync_hz_min REAL NOT NULL DEFAULT 0.0,
    sync_hz_max REAL NOT NULL DEFAULT 0.0,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS stat_ship_losses (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    character_id TEXT NOT NULL,
    character_name TEXT NOT NULL,
    ship_name TEXT,
    ship_type TEXT,
    solar_system_id TEXT,
    solar_system_name TEXT,
    cause TEXT,
    damage_dealt REAL NOT NULL DEFAULT 0.0,
    attacker_name TEXT,
    occurred_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_stat_losses_char ON stat_ship_losses(character_id, occurred_at DESC);

CREATE TABLE IF NOT EXISTS stat_npc_engagements (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    character_id TEXT NOT NULL,
    character_name TEXT NOT NULL,
    npc_ball_id TEXT,
    npc_type TEXT NOT NULL,
    damage_dealt REAL NOT NULL DEFAULT 0.0,
    outcome TEXT NOT NULL DEFAULT 'engaged',
    solar_system_id TEXT,
    solar_system_name TEXT,
    first_seen_at TEXT NOT NULL,
    last_seen_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_stat_npc_char ON stat_npc_engagements(character_id, last_seen_at DESC);

CREATE TABLE IF NOT EXISTS stat_mining_logs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    character_id TEXT NOT NULL,
    character_name TEXT NOT NULL,
    rock_type TEXT,
    ore_type TEXT NOT NULL,
    quantity REAL NOT NULL DEFAULT 0.0,
    volume_m3 REAL NOT NULL DEFAULT 0.0,
    solar_system_id TEXT,
    solar_system_name TEXT,
    occurred_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_stat_mining_char ON stat_mining_logs(character_id, occurred_at DESC);

CREATE TABLE IF NOT EXISTS stat_manufacturing_logs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    character_id TEXT NOT NULL,
    character_name TEXT NOT NULL,
    item_name TEXT NOT NULL,
    quantity REAL NOT NULL DEFAULT 0.0,
    runs INTEGER NOT NULL DEFAULT 1,
    facility_name TEXT,
    solar_system_id TEXT,
    occurred_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_stat_mfg_char ON stat_manufacturing_logs(character_id, occurred_at DESC);

CREATE TABLE IF NOT EXISTS stat_assemblies_built (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    character_id TEXT NOT NULL,
    character_name TEXT NOT NULL,
    structure_id TEXT,
    structure_name TEXT,
    type_name TEXT NOT NULL,
    solar_system_id TEXT,
    solar_system_name TEXT,
    built_at TEXT NOT NULL,
    UNIQUE(character_id, structure_id)
);
CREATE INDEX IF NOT EXISTS idx_stat_asm_char ON stat_assemblies_built(character_id, built_at DESC);

CREATE TABLE IF NOT EXISTS stat_player_encounters (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    character_id TEXT NOT NULL,
    character_name TEXT NOT NULL,
    other_pilot_id TEXT,
    other_pilot_name TEXT NOT NULL,
    other_ship_type TEXT,
    solar_system_id TEXT,
    solar_system_name TEXT,
    outcome TEXT NOT NULL DEFAULT 'observed',
    first_seen_at TEXT NOT NULL,
    last_seen_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_stat_players_char ON stat_player_encounters(character_id, last_seen_at DESC);

CREATE TABLE IF NOT EXISTS stat_seen_systems (
    character_id TEXT NOT NULL,
    solar_system_id TEXT NOT NULL,
    solar_system_name TEXT,
    visited INTEGER NOT NULL DEFAULT 0,
    first_seen_at TEXT NOT NULL,
    last_seen_at TEXT NOT NULL,
    PRIMARY KEY (character_id, solar_system_id)
);

CREATE TABLE IF NOT EXISTS stat_seen_orbitals (
    character_id TEXT NOT NULL,
    solar_system_id TEXT NOT NULL,
    orbital_id TEXT NOT NULL,
    orbital_name TEXT,
    orbital_kind TEXT,
    first_seen_at TEXT NOT NULL,
    PRIMARY KEY (character_id, solar_system_id, orbital_id)
);

CREATE TABLE IF NOT EXISTS stat_token_usage (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id TEXT NOT NULL UNIQUE,
    runner_id TEXT NOT NULL,
    model TEXT NOT NULL DEFAULT '',
    thinking_level TEXT NOT NULL DEFAULT '',
    character_id TEXT,
    character_name TEXT,
    tokens_in INTEGER NOT NULL DEFAULT 0,
    tokens_out INTEGER NOT NULL DEFAULT 0,
    tokens_cached INTEGER NOT NULL DEFAULT 0,
    tokens_thinking INTEGER NOT NULL DEFAULT 0,
    turns INTEGER NOT NULL DEFAULT 1,
    updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_stat_tokens_char ON stat_token_usage(character_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_stat_tokens_updated ON stat_token_usage(updated_at DESC);

CREATE TABLE IF NOT EXISTS stat_sync_buckets (
    character_id TEXT NOT NULL,
    character_name TEXT NOT NULL,
    bucket_at TEXT NOT NULL,
    transport TEXT NOT NULL DEFAULT 'mcp',
    samples_count INTEGER NOT NULL DEFAULT 0,
    requests_ok INTEGER NOT NULL DEFAULT 0,
    requests_failed INTEGER NOT NULL DEFAULT 0,
    duration_ms REAL NOT NULL DEFAULT 0.0,
    min_hz REAL NOT NULL DEFAULT 0.0,
    max_hz REAL NOT NULL DEFAULT 0.0,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (character_id, bucket_at, transport)
);
CREATE INDEX IF NOT EXISTS idx_stat_sync_buckets_char ON stat_sync_buckets(character_id, bucket_at DESC);
CREATE INDEX IF NOT EXISTS idx_stat_sync_buckets_bucket ON stat_sync_buckets(bucket_at DESC);
`

func ensureTableColumns(conn *sql.DB, table string, defs map[string]string) error {
	rows, err := conn.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return err
	}
	existing := map[string]bool{}
	for rows.Next() {
		var (
			cid        int
			name, ctyp string
			notnull    int
			dflt       sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			_ = rows.Close()
			return err
		}
		existing[strings.ToLower(name)] = true
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	for col, def := range defs {
		if !existing[strings.ToLower(col)] {
			if _, err := conn.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, col, def)); err != nil {
				return err
			}
		}
	}
	return nil
}

func migrateStatsSchema(conn *sql.DB) error {
	if err := ensureTableColumns(conn, "character_stats_summary", map[string]string{
		"tokens_in":            "INTEGER NOT NULL DEFAULT 0",
		"tokens_out":           "INTEGER NOT NULL DEFAULT 0",
		"tokens_cached":        "INTEGER NOT NULL DEFAULT 0",
		"sync_samples_count":   "INTEGER NOT NULL DEFAULT 0",
		"sync_requests_ok":     "INTEGER NOT NULL DEFAULT 0",
		"sync_requests_failed": "INTEGER NOT NULL DEFAULT 0",
		"sync_duration_ms":     "REAL NOT NULL DEFAULT 0.0",
		"sync_hz_current":      "REAL NOT NULL DEFAULT 0.0",
		"sync_hz_min":          "REAL NOT NULL DEFAULT 0.0",
		"sync_hz_max":          "REAL NOT NULL DEFAULT 0.0",
	}); err != nil {
		return err
	}
	if err := ensureTableColumns(conn, "stat_token_usage", map[string]string{
		"model":          "TEXT NOT NULL DEFAULT ''",
		"thinking_level": "TEXT NOT NULL DEFAULT ''",
	}); err != nil {
		return err
	}
	for _, stmt := range []string{
		"CREATE INDEX IF NOT EXISTS idx_stat_tokens_model ON stat_token_usage(model, thinking_level)",
		"CREATE INDEX IF NOT EXISTS idx_stat_tokens_thinking ON stat_token_usage(thinking_level)",
	} {
		if _, err := conn.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

type posSample struct {
	systemID string
	x, y, z  float64
}

type cargoPair struct {
	qty float64
	vol float64
}

type shipMeta struct {
	name     string
	typeName string
}

type statsTracker struct {
	lastTick         map[string]time.Time
	lastFuel         map[string]float64
	lastPos          map[string]posSample
	lastSystem       map[string]string
	lastRespawnPhase map[string]string
	lastHullDamage   map[string]float64
	lastShipMeta     map[string]shipMeta
	lastCargoRaw     map[string]map[string]cargoPair
	activeNPCIDs     map[string]map[string]bool
	activePlayerIDs  map[string]map[string]bool
	lastSyncBucket   map[string]string
}

func newStatsTracker() *statsTracker {
	return &statsTracker{
		lastTick:         map[string]time.Time{},
		lastFuel:         map[string]float64{},
		lastPos:          map[string]posSample{},
		lastSystem:       map[string]string{},
		lastRespawnPhase: map[string]string{},
		lastHullDamage:   map[string]float64{},
		lastShipMeta:     map[string]shipMeta{},
		lastCargoRaw:     map[string]map[string]cargoPair{},
		activeNPCIDs:     map[string]map[string]bool{},
		activePlayerIDs:  map[string]map[string]bool{},
		lastSyncBucket:   map[string]string{},
	}
}

type ShipLossInput struct {
	CharacterID     string
	CharacterName   string
	ShipName        *string
	ShipType        *string
	SolarSystemID   *string
	SolarSystemName *string
	Cause           *string
	DamageDealt     float64
	AttackerName    *string
}

type NPCEngagementInput struct {
	CharacterID     string
	CharacterName   string
	NPCType         string
	NPCBallID       *string
	DamageDealt     float64
	Outcome         string
	SolarSystemID   *string
	SolarSystemName *string
}

type MiningInput struct {
	CharacterID     string
	CharacterName   string
	OreType         string
	RockType        *string
	Quantity        float64
	VolumeM3        float64
	RocksCount      int
	SolarSystemID   *string
	SolarSystemName *string
}

type ManufacturingInput struct {
	CharacterID   string
	CharacterName string
	ItemName      string
	Quantity      float64
	Runs          int
	FacilityName  *string
	SolarSystemID *string
}

type AssemblyBuiltInput struct {
	CharacterID     string
	CharacterName   string
	TypeName        string
	StructureID     *string
	StructureName   *string
	SolarSystemID   *string
	SolarSystemName *string
}

type PlayerEncounterInput struct {
	CharacterID     string
	CharacterName   string
	OtherPilotName  string
	OtherPilotID    *string
	OtherShipType   *string
	SolarSystemID   *string
	SolarSystemName *string
	Outcome         string
}

type TokenUsageInput struct {
	RunID          string
	RunnerID       string
	Model          string
	ThinkingLevel  string
	CharacterID    string
	CharacterName  string
	TokensIn       int64
	TokensOut      int64
	TokensCached   int64
	TokensThinking int64
	Turns          int
}

type SyncSampleInput struct {
	CharacterID    string
	CharacterName  string
	Transport      string
	RequestsOK     int64
	RequestsFailed int64
	DurationMs     float64
	SampleHz       float64
	CurrentHz      float64
	Hung           bool
	SampledAt      time.Time
}

func safeFloat(v any, def float64) float64 {
	if v == nil {
		return def
	}
	switch t := v.(type) {
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return def
		}
		return t
	case float32:
		return float64(t)
	case int:
		return float64(t)
	case int64:
		return float64(t)
	case json.Number:
		if f, err := t.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f
		}
	}
	return def
}

func safeInt(v any, def int) int {
	if v == nil {
		return def
	}
	switch t := v.(type) {
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return int(i)
		}
		if f, err := t.Float64(); err == nil {
			return int(f)
		}
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(t)); err == nil {
			return i
		}
	}
	return def
}

func roundTo(v float64, decimals int) float64 {
	pow := math.Pow(10, float64(decimals))
	return math.Round(v*pow) / pow
}

// calcCacheHitRate returns cached input percentage of total prompt tokens (0..100).
func calcCacheHitRate(tokensIn, tokensCached int64) float64 {
	if tokensCached <= 0 {
		return 0.0
	}
	denom := tokensIn + tokensCached
	if denom <= 0 {
		return 0.0
	}
	pct := (float64(tokensCached) / float64(denom)) * 100.0
	if pct > 100.0 {
		pct = 100.0
	}
	return roundTo(pct, 2)
}

// calcRatePerHour returns an hourly rate (count / (seconds / 3600)), rounded to 2 decimals.
func calcRatePerHour(count int, secondsPlayed float64) float64 {
	if count <= 0 || secondsPlayed <= 0 {
		return 0.0
	}
	return roundTo(float64(count)/(secondsPlayed/3600.0), 2)
}

func calcSyncHz(requestsOK int64, durationMs float64) float64 {
	if requestsOK <= 0 || durationMs <= 0 {
		return 0.0
	}
	return roundTo(float64(requestsOK)/(durationMs/1000.0), 2)
}

func calcAvgRTTMs(totalReqs int64, durationMs float64) float64 {
	if totalReqs <= 0 || durationMs <= 0 {
		return 0.0
	}
	return roundTo(durationMs/float64(totalReqs), 1)
}

func nonEmptyPtr(s *string) *string {
	if s == nil {
		return nil
	}
	t := strings.TrimSpace(*s)
	if t == "" {
		return nil
	}
	return &t
}

func (m *MemoryDB) ensureStatsCharacter(charID, charName string) error {
	now := UTCNow()
	_, err := m.sql.Exec(`
		INSERT INTO character_stats_summary (character_id, character_name, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(character_id) DO UPDATE SET
			character_name = excluded.character_name,
			updated_at = excluded.updated_at
	`, charID, charName, now)
	return err
}

func (m *MemoryDB) refreshStatsSetCounts(charID string) error {
	var visited, seen, orbitals int
	if err := m.sql.QueryRow("SELECT COUNT(*) FROM stat_seen_systems WHERE character_id = ? AND visited = 1", charID).Scan(&visited); err != nil {
		return err
	}
	if err := m.sql.QueryRow("SELECT COUNT(*) FROM stat_seen_systems WHERE character_id = ?", charID).Scan(&seen); err != nil {
		return err
	}
	if err := m.sql.QueryRow("SELECT COUNT(*) FROM stat_seen_orbitals WHERE character_id = ?", charID).Scan(&orbitals); err != nil {
		return err
	}
	_, err := m.sql.Exec(`
		UPDATE character_stats_summary
		SET systems_visited_count = ?,
		    systems_seen_count = ?,
		    orbitals_seen_count = ?,
		    updated_at = ?
		WHERE character_id = ?
	`, visited, seen, orbitals, UTCNow(), charID)
	return err
}

// RecordShipLoss records a ship/shell destruction event and updates summary totals.
func (m *MemoryDB) RecordShipLoss(in ShipLossInput) (map[string]any, error) {
	cid := strings.TrimSpace(in.CharacterID)
	cname := strings.TrimSpace(in.CharacterName)
	if cid == "" || cname == "" {
		return nil, fmt.Errorf("character_id and character_name are required")
	}
	dmg := math.Max(0.0, in.DamageDealt)
	cause := "Destroyed"
	if p := nonEmptyPtr(in.Cause); p != nil {
		cause = *p
	}
	now := UTCNow()

	m.statsMu.Lock()
	defer m.statsMu.Unlock()

	if err := m.ensureStatsCharacter(cid, cname); err != nil {
		return nil, err
	}
	res, err := m.sql.Exec(`
		INSERT INTO stat_ship_losses (
			character_id, character_name, ship_name, ship_type,
			solar_system_id, solar_system_name, cause, damage_dealt,
			attacker_name, occurred_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, cid, cname, nonEmptyPtr(in.ShipName), nonEmptyPtr(in.ShipType),
		nonEmptyPtr(in.SolarSystemID), nonEmptyPtr(in.SolarSystemName), cause, dmg,
		nonEmptyPtr(in.AttackerName), now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	if _, err := m.sql.Exec(`
		UPDATE character_stats_summary
		SET ships_lost_count = ships_lost_count + 1,
		    total_death_damage = total_death_damage + ?,
		    updated_at = ?
		WHERE character_id = ?
	`, dmg, now, cid); err != nil {
		return nil, err
	}
	return map[string]any{"id": id, "kind": "ship_loss", "damage_dealt": dmg}, nil
}

// RecordNPCEngagement records or updates an NPC combat encounter.
func (m *MemoryDB) RecordNPCEngagement(in NPCEngagementInput) (map[string]any, error) {
	cid := strings.TrimSpace(in.CharacterID)
	cname := strings.TrimSpace(in.CharacterName)
	if cid == "" || cname == "" {
		return nil, fmt.Errorf("character_id and character_name are required")
	}
	dmg := math.Max(0.0, in.DamageDealt)
	outcome := strings.ToLower(strings.TrimSpace(in.Outcome))
	if outcome == "" {
		outcome = "engaged"
	}
	npcType := strings.TrimSpace(in.NPCType)
	if npcType == "" {
		npcType = "Unknown NPC"
	}
	ballID := nonEmptyPtr(in.NPCBallID)
	now := UTCNow()

	m.statsMu.Lock()
	defer m.statsMu.Unlock()

	if err := m.ensureStatsCharacter(cid, cname); err != nil {
		return nil, err
	}

	if ballID != nil {
		var existingID int64
		var existingOutcome string
		err := m.sql.QueryRow(
			"SELECT id, outcome FROM stat_npc_engagements WHERE character_id = ? AND npc_ball_id = ?",
			cid, *ballID,
		).Scan(&existingID, &existingOutcome)
		if err == nil {
			wasDestroyed := existingOutcome == "destroyed"
			nowDestroyed := outcome == "destroyed"
			if _, err := m.sql.Exec(`
				UPDATE stat_npc_engagements
				SET damage_dealt = damage_dealt + ?,
				    outcome = ?,
				    last_seen_at = ?
				WHERE id = ?
			`, dmg, outcome, now, existingID); err != nil {
				return nil, err
			}
			addKills := 0
			if nowDestroyed && !wasDestroyed {
				addKills = 1
			}
			if _, err := m.sql.Exec(`
				UPDATE character_stats_summary
				SET npc_damage_dealt = npc_damage_dealt + ?,
				    npcs_destroyed_count = npcs_destroyed_count + ?,
				    updated_at = ?
				WHERE character_id = ?
			`, dmg, addKills, now, cid); err != nil {
				return nil, err
			}
			return map[string]any{"id": existingID, "kind": "npc_engagement", "updated": true}, nil
		}
		if err != sql.ErrNoRows {
			return nil, err
		}
	}

	res, err := m.sql.Exec(`
		INSERT INTO stat_npc_engagements (
			character_id, character_name, npc_ball_id, npc_type,
			damage_dealt, outcome, solar_system_id, solar_system_name,
			first_seen_at, last_seen_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, cid, cname, ballID, npcType, dmg, outcome, nonEmptyPtr(in.SolarSystemID), nonEmptyPtr(in.SolarSystemName), now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	addKills := 0
	if outcome == "destroyed" {
		addKills = 1
	}
	if _, err := m.sql.Exec(`
		UPDATE character_stats_summary
		SET npcs_engaged_count = npcs_engaged_count + 1,
		    npcs_destroyed_count = npcs_destroyed_count + ?,
		    npc_damage_dealt = npc_damage_dealt + ?,
		    updated_at = ?
		WHERE character_id = ?
	`, addKills, dmg, now, cid); err != nil {
		return nil, err
	}
	return map[string]any{"id": id, "kind": "npc_engagement", "updated": false}, nil
}

// RecordMining records mined ore/regolith quantity and volume.
func (m *MemoryDB) RecordMining(in MiningInput) (map[string]any, error) {
	cid := strings.TrimSpace(in.CharacterID)
	cname := strings.TrimSpace(in.CharacterName)
	if cid == "" || cname == "" {
		return nil, fmt.Errorf("character_id and character_name are required")
	}
	oreType := strings.TrimSpace(in.OreType)
	if oreType == "" {
		oreType = "Ore"
	}
	rockType := oreType
	if p := nonEmptyPtr(in.RockType); p != nil {
		rockType = *p
	}
	qty := math.Max(0.0, in.Quantity)
	vol := math.Max(0.0, in.VolumeM3)
	rc := in.RocksCount
	if rc < 0 {
		rc = 0
	}
	now := UTCNow()

	m.statsMu.Lock()
	defer m.statsMu.Unlock()

	if err := m.ensureStatsCharacter(cid, cname); err != nil {
		return nil, err
	}
	res, err := m.sql.Exec(`
		INSERT INTO stat_mining_logs (
			character_id, character_name, rock_type, ore_type,
			quantity, volume_m3, solar_system_id, solar_system_name, occurred_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, cid, cname, rockType, oreType, qty, vol, nonEmptyPtr(in.SolarSystemID), nonEmptyPtr(in.SolarSystemName), now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	if _, err := m.sql.Exec(`
		UPDATE character_stats_summary
		SET rocks_mined_count = rocks_mined_count + ?,
		    volume_mined_m3 = volume_mined_m3 + ?,
		    updated_at = ?
		WHERE character_id = ?
	`, rc, vol, now, cid); err != nil {
		return nil, err
	}
	return map[string]any{"id": id, "kind": "mining", "volume_m3": vol}, nil
}

// RecordManufacturing records completed manufacturing/refining output.
func (m *MemoryDB) RecordManufacturing(in ManufacturingInput) (map[string]any, error) {
	cid := strings.TrimSpace(in.CharacterID)
	cname := strings.TrimSpace(in.CharacterName)
	if cid == "" || cname == "" {
		return nil, fmt.Errorf("character_id and character_name are required")
	}
	itemName := strings.TrimSpace(in.ItemName)
	if itemName == "" {
		itemName = "Item"
	}
	qty := math.Max(0.0, in.Quantity)
	runs := in.Runs
	if runs < 1 {
		runs = 1
	}
	now := UTCNow()

	m.statsMu.Lock()
	defer m.statsMu.Unlock()

	if err := m.ensureStatsCharacter(cid, cname); err != nil {
		return nil, err
	}
	res, err := m.sql.Exec(`
		INSERT INTO stat_manufacturing_logs (
			character_id, character_name, item_name, quantity,
			runs, facility_name, solar_system_id, occurred_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, cid, cname, itemName, qty, runs, nonEmptyPtr(in.FacilityName), nonEmptyPtr(in.SolarSystemID), now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	if _, err := m.sql.Exec(`
		UPDATE character_stats_summary
		SET items_manufactured_count = items_manufactured_count + ?,
		    manufacturing_runs_count = manufacturing_runs_count + ?,
		    updated_at = ?
		WHERE character_id = ?
	`, qty, runs, now, cid); err != nil {
		return nil, err
	}
	return map[string]any{"id": id, "kind": "manufacturing", "quantity": qty}, nil
}

// RecordAssemblyBuilt records a built/owned structure, deduplicating by (character_id, structure_id).
func (m *MemoryDB) RecordAssemblyBuilt(in AssemblyBuiltInput) (map[string]any, error) {
	cid := strings.TrimSpace(in.CharacterID)
	cname := strings.TrimSpace(in.CharacterName)
	if cid == "" || cname == "" {
		return nil, fmt.Errorf("character_id and character_name are required")
	}
	typeName := strings.TrimSpace(in.TypeName)
	if typeName == "" {
		typeName = "Assembly"
	}
	sid := nonEmptyPtr(in.StructureID)
	sname := typeName
	if p := nonEmptyPtr(in.StructureName); p != nil {
		sname = *p
	}
	now := UTCNow()

	m.statsMu.Lock()
	defer m.statsMu.Unlock()

	if err := m.ensureStatsCharacter(cid, cname); err != nil {
		return nil, err
	}
	if sid != nil {
		var existingID int64
		err := m.sql.QueryRow(
			"SELECT id FROM stat_assemblies_built WHERE character_id = ? AND structure_id = ?",
			cid, *sid,
		).Scan(&existingID)
		if err == nil {
			return map[string]any{"id": existingID, "kind": "assembly_built", "duplicate": true}, nil
		}
		if err != sql.ErrNoRows {
			return nil, err
		}
	}

	res, err := m.sql.Exec(`
		INSERT INTO stat_assemblies_built (
			character_id, character_name, structure_id, structure_name,
			type_name, solar_system_id, solar_system_name, built_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, cid, cname, sid, sname, typeName, nonEmptyPtr(in.SolarSystemID), nonEmptyPtr(in.SolarSystemName), now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	if _, err := m.sql.Exec(`
		UPDATE character_stats_summary
		SET assemblies_built_count = assemblies_built_count + 1,
		    updated_at = ?
		WHERE character_id = ?
	`, now, cid); err != nil {
		return nil, err
	}
	return map[string]any{"id": id, "kind": "assembly_built", "duplicate": false}, nil
}

// RecordPlayerEncounter records or updates an encounter with another player pilot.
func (m *MemoryDB) RecordPlayerEncounter(in PlayerEncounterInput) (map[string]any, error) {
	cid := strings.TrimSpace(in.CharacterID)
	cname := strings.TrimSpace(in.CharacterName)
	if cid == "" || cname == "" {
		return nil, fmt.Errorf("character_id and character_name are required")
	}
	otherName := strings.TrimSpace(in.OtherPilotName)
	if otherName == "" {
		otherName = "Unknown Pilot"
	}
	outcome := strings.ToLower(strings.TrimSpace(in.Outcome))
	if outcome == "" {
		outcome = "observed"
	}
	pid := nonEmptyPtr(in.OtherPilotID)
	sysID := nonEmptyPtr(in.SolarSystemID)
	now := UTCNow()

	m.statsMu.Lock()
	defer m.statsMu.Unlock()

	if err := m.ensureStatsCharacter(cid, cname); err != nil {
		return nil, err
	}
	if pid != nil {
		var existingID int64
		err := m.sql.QueryRow(`
			SELECT id FROM stat_player_encounters
			WHERE character_id = ? AND other_pilot_id = ? AND COALESCE(solar_system_id, '') = COALESCE(?, '')
			ORDER BY last_seen_at DESC LIMIT 1
		`, cid, *pid, sysID).Scan(&existingID)
		if err == nil {
			if _, err := m.sql.Exec(`
				UPDATE stat_player_encounters
				SET other_ship_type = COALESCE(?, other_ship_type),
				    outcome = ?,
				    last_seen_at = ?
				WHERE id = ?
			`, nonEmptyPtr(in.OtherShipType), outcome, now, existingID); err != nil {
				return nil, err
			}
			return map[string]any{"id": existingID, "kind": "player_encounter", "updated": true}, nil
		}
		if err != sql.ErrNoRows {
			return nil, err
		}
	}

	res, err := m.sql.Exec(`
		INSERT INTO stat_player_encounters (
			character_id, character_name, other_pilot_id, other_pilot_name,
			other_ship_type, solar_system_id, solar_system_name, outcome,
			first_seen_at, last_seen_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, cid, cname, pid, otherName, nonEmptyPtr(in.OtherShipType), sysID, nonEmptyPtr(in.SolarSystemName), outcome, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	if _, err := m.sql.Exec(`
		UPDATE character_stats_summary
		SET players_encountered_count = players_encountered_count + 1,
		    updated_at = ?
		WHERE character_id = ?
	`, now, cid); err != nil {
		return nil, err
	}
	return map[string]any{"id": id, "kind": "player_encounter", "updated": false}, nil
}

// RecordKnownSystems records systems seen on the star map and current visited system.
func (m *MemoryDB) RecordKnownSystems(charID, charName string, here map[string]any, systems []map[string]any) error {
	cid := strings.TrimSpace(charID)
	cname := strings.TrimSpace(charName)
	if cid == "" || cname == "" {
		return nil
	}
	type sysRow struct {
		id      string
		name    *string
		visited int
	}
	var rows []sysRow
	if here != nil {
		if sid := asStrID(here["id"]); sid != nil {
			rows = append(rows, sysRow{id: *sid, name: strPtr(here, "name"), visited: 1})
		}
	}
	for _, s := range systems {
		if sid := asStrID(s["id"]); sid != nil {
			visited := 0
			if v, ok := s["visited"].(bool); ok && v {
				visited = 1
			}
			rows = append(rows, sysRow{id: *sid, name: strPtr(s, "name"), visited: visited})
		}
	}
	if len(rows) == 0 {
		return nil
	}

	now := UTCNow()
	m.statsMu.Lock()
	defer m.statsMu.Unlock()

	if err := m.ensureStatsCharacter(cid, cname); err != nil {
		return err
	}
	for _, r := range rows {
		if _, err := m.sql.Exec(`
			INSERT INTO stat_seen_systems (
				character_id, solar_system_id, solar_system_name, visited, first_seen_at, last_seen_at
			) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(character_id, solar_system_id) DO UPDATE SET
				solar_system_name = COALESCE(excluded.solar_system_name, stat_seen_systems.solar_system_name),
				visited = MAX(stat_seen_systems.visited, excluded.visited),
				last_seen_at = excluded.last_seen_at
		`, cid, r.id, r.name, r.visited, now, now); err != nil {
			return err
		}
	}
	return m.refreshStatsSetCounts(cid)
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// RecordTokenUsage persists incremental token deltas for an agent run and rolls them into character stats when scoped.
func (m *MemoryDB) RecordTokenUsage(in TokenUsageInput) (map[string]any, error) {
	runID := strings.TrimSpace(in.RunID)
	runnerID := strings.TrimSpace(in.RunnerID)
	if runID == "" || runnerID == "" {
		return nil, fmt.Errorf("run_id and runner_id are required")
	}
	tIn := max64(0, in.TokensIn)
	tOut := max64(0, in.TokensOut)
	tCached := max64(0, in.TokensCached)
	tThink := max64(0, in.TokensThinking)
	turns := in.Turns
	if turns < 1 {
		turns = 1
	}
	if tIn == 0 && tOut == 0 && tCached == 0 && tThink == 0 {
		return map[string]any{"run_id": runID, "kind": "token_usage", "skipped": true}, nil
	}

	cid := strings.TrimSpace(in.CharacterID)
	cname := strings.TrimSpace(in.CharacterName)
	model := strings.TrimSpace(in.Model)
	thinkingLevel := strings.TrimSpace(in.ThinkingLevel)
	now := UTCNow()

	m.statsMu.Lock()
	defer m.statsMu.Unlock()

	if cid == "" && cname != "" {
		var resolved string
		err := m.sql.QueryRow("SELECT character_id FROM characters WHERE LOWER(character_name) = LOWER(?) LIMIT 1", cname).Scan(&resolved)
		if err != nil || strings.TrimSpace(resolved) == "" {
			err = m.sql.QueryRow("SELECT character_id FROM character_stats_summary WHERE LOWER(character_name) = LOWER(?) LIMIT 1", cname).Scan(&resolved)
		}
		if err == nil && strings.TrimSpace(resolved) != "" {
			cid = strings.TrimSpace(resolved)
		} else {
			cid = cname
		}
	}

	var cidPtr, cnamePtr *string
	if cid != "" {
		cidPtr = &cid
	}
	if cname != "" {
		cnamePtr = &cname
	}

	if _, err := m.sql.Exec(`
		INSERT INTO stat_token_usage (
			run_id, runner_id, model, thinking_level, character_id, character_name,
			tokens_in, tokens_out, tokens_cached, tokens_thinking, turns, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(run_id) DO UPDATE SET
			model = CASE WHEN excluded.model != '' THEN excluded.model ELSE stat_token_usage.model END,
			thinking_level = CASE WHEN excluded.thinking_level != '' THEN excluded.thinking_level ELSE stat_token_usage.thinking_level END,
			character_id = COALESCE(excluded.character_id, stat_token_usage.character_id),
			character_name = COALESCE(excluded.character_name, stat_token_usage.character_name),
			tokens_in = stat_token_usage.tokens_in + excluded.tokens_in,
			tokens_out = stat_token_usage.tokens_out + excluded.tokens_out,
			tokens_cached = stat_token_usage.tokens_cached + excluded.tokens_cached,
			tokens_thinking = stat_token_usage.tokens_thinking + excluded.tokens_thinking,
			turns = MAX(stat_token_usage.turns, excluded.turns),
			updated_at = excluded.updated_at
	`, runID, runnerID, model, thinkingLevel, cidPtr, cnamePtr, tIn, tOut, tCached, tThink, turns, now); err != nil {
		return nil, err
	}

	if cid != "" {
		effName := cname
		if effName == "" {
			effName = cid
		}
		if err := m.ensureStatsCharacter(cid, effName); err != nil {
			return nil, err
		}
		if _, err := m.sql.Exec(`
			UPDATE character_stats_summary
			SET tokens_in = tokens_in + ?,
			    tokens_out = tokens_out + ?,
			    tokens_cached = tokens_cached + ?,
			    updated_at = ?
			WHERE character_id = ?
		`, tIn, tOut, tCached, now, cid); err != nil {
			return nil, err
		}
	}

	return map[string]any{
		"run_id":          runID,
		"kind":            "token_usage",
		"tokens_in":       tIn,
		"tokens_out":      tOut,
		"tokens_cached":   tCached,
		"tokens_thinking": tThink,
	}, nil
}

// RecordSyncSample records a client/MCP sync frequency sample into character summary totals and 1-minute buckets.
func (m *MemoryDB) RecordSyncSample(in SyncSampleInput) (map[string]any, error) {
	cid := strings.TrimSpace(in.CharacterID)
	cname := strings.TrimSpace(in.CharacterName)
	if cid == "" || cname == "" {
		return nil, fmt.Errorf("character_id and character_name are required")
	}
	reqOK := max64(0, in.RequestsOK)
	reqFail := max64(0, in.RequestsFailed)
	durMs := math.Max(0.0, in.DurationMs)
	if !in.Hung && reqOK <= 0 && reqFail <= 0 {
		return map[string]any{"kind": "sync_sample", "skipped": true}, nil
	}

	sampleHz := math.Max(0.0, in.SampleHz)
	if in.Hung {
		sampleHz = 0.0
	} else if sampleHz == 0 && reqOK > 0 && durMs > 0 {
		sampleHz = calcSyncHz(reqOK, durMs)
	}
	sampleHz = roundTo(sampleHz, 2)

	curHz := math.Max(0.0, in.CurrentHz)
	if in.Hung {
		curHz = 0.0
	} else if curHz == 0 {
		curHz = sampleHz
	}
	curHz = roundTo(curHz, 2)

	transport := strings.ToLower(strings.TrimSpace(in.Transport))
	if transport == "" {
		transport = "mcp"
	}
	ts := in.SampledAt
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	bucketAt := ts.UTC().Truncate(time.Minute).Format(time.RFC3339)
	now := UTCNow()

	m.statsMu.Lock()
	defer m.statsMu.Unlock()

	if err := m.ensureStatsCharacter(cid, cname); err != nil {
		return nil, err
	}

	if _, err := m.sql.Exec(`
		UPDATE character_stats_summary
		SET sync_samples_count = sync_samples_count + 1,
		    sync_requests_ok = sync_requests_ok + ?,
		    sync_requests_failed = sync_requests_failed + ?,
		    sync_duration_ms = sync_duration_ms + ?,
		    sync_hz_current = ?,
		    sync_hz_min = CASE WHEN sync_samples_count = 0 THEN ? ELSE MIN(sync_hz_min, ?) END,
		    sync_hz_max = CASE WHEN sync_samples_count = 0 THEN ? ELSE MAX(sync_hz_max, ?) END,
		    updated_at = ?
		WHERE character_id = ?
	`, reqOK, reqFail, durMs, curHz, sampleHz, sampleHz, sampleHz, sampleHz, now, cid); err != nil {
		return nil, err
	}

	if _, err := m.sql.Exec(`
		INSERT INTO stat_sync_buckets (
			character_id, character_name, bucket_at, transport,
			samples_count, requests_ok, requests_failed, duration_ms,
			min_hz, max_hz, updated_at
		) VALUES (?, ?, ?, ?, 1, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(character_id, bucket_at, transport) DO UPDATE SET
			character_name = excluded.character_name,
			samples_count = stat_sync_buckets.samples_count + 1,
			requests_ok = stat_sync_buckets.requests_ok + excluded.requests_ok,
			requests_failed = stat_sync_buckets.requests_failed + excluded.requests_failed,
			duration_ms = stat_sync_buckets.duration_ms + excluded.duration_ms,
			min_hz = MIN(stat_sync_buckets.min_hz, excluded.min_hz),
			max_hz = MAX(stat_sync_buckets.max_hz, excluded.max_hz),
			updated_at = excluded.updated_at
	`, cid, cname, bucketAt, transport, reqOK, reqFail, durMs, sampleHz, sampleHz, now); err != nil {
		return nil, err
	}

	if m.stats.lastSyncBucket[cid] != bucketAt {
		m.stats.lastSyncBucket[cid] = bucketAt
		cutoff := ts.UTC().Add(-7 * 24 * time.Hour).Format(time.RFC3339)
		_, _ = m.sql.Exec(`DELETE FROM stat_sync_buckets WHERE character_id = ? AND bucket_at < ?`, cid, cutoff)
	}

	return map[string]any{
		"kind":            "sync_sample",
		"character_id":    cid,
		"transport":       transport,
		"bucket_at":       bucketAt,
		"sample_hz":       sampleHz,
		"current_hz":      curHz,
		"requests_ok":     reqOK,
		"requests_failed": reqFail,
	}, nil
}

// RecordOrbitals records stars, planets, moons, lagrange points, and stargates seen in a system.
func (m *MemoryDB) RecordOrbitals(charID, charName, solarSystemID string, landmarks []map[string]any) error {
	cid := strings.TrimSpace(charID)
	cname := strings.TrimSpace(charName)
	sid := strings.TrimSpace(solarSystemID)
	if cid == "" || cname == "" || sid == "" || len(landmarks) == 0 {
		return nil
	}
	now := UTCNow()

	m.statsMu.Lock()
	defer m.statsMu.Unlock()

	if err := m.ensureStatsCharacter(cid, cname); err != nil {
		return err
	}
	for _, lm := range landmarks {
		oid := asStrID(lm["ball_id"])
		if oid == nil {
			oid = asStrID(lm["item_id"])
		}
		if oid == nil {
			oid = strPtr(lm, "name")
		}
		if oid == nil {
			continue
		}
		oname := *oid
		if p := strPtr(lm, "name"); p != nil {
			oname = *p
		}
		okind := "Orbital"
		if p := strPtr(lm, "kind"); p != nil {
			okind = *p
		}
		if _, err := m.sql.Exec(`
			INSERT OR IGNORE INTO stat_seen_orbitals (
				character_id, solar_system_id, orbital_id, orbital_name, orbital_kind, first_seen_at
			) VALUES (?, ?, ?, ?, ?, ?)
		`, cid, sid, *oid, oname, okind, now); err != nil {
			return err
		}
	}
	return m.refreshStatsSetCounts(cid)
}

// IngestTelemetryTick processes a live character snapshot to accumulate playtime, fuel,
// distance, jumps, deaths, NPC engagements, player encounters, mining, and assemblies.
func (m *MemoryDB) IngestTelemetryTick(charID, charName string, snapshot map[string]any, nowTime time.Time) error {
	cid := strings.TrimSpace(charID)
	cname := strings.TrimSpace(charName)
	if cid == "" || cname == "" {
		return nil
	}
	now := UTCNow()

	ship := mapVal(snapshot, "ship")
	vitals := mapVal(snapshot, "vitals")
	sysMap := mapVal(snapshot, "system")
	respawn := mapVal(snapshot, "respawn")
	shipsWrap := mapVal(snapshot, "ships")
	cargoWrap := mapVal(snapshot, "cargo")
	structsWrap := mapVal(snapshot, "my_structures")
	objectives := mapVal(snapshot, "objectives")
	syncMap := mapVal(snapshot, "sync")

	var sysID string
	if p := asStrID(sysMap["solar_system_id"]); p != nil {
		sysID = *p
	} else if p := asStrID(snapshot["solar_system_id"]); p != nil {
		sysID = *p
	}
	var sysName *string
	if p := strPtr(sysMap, "solar_system_name"); p != nil {
		sysName = p
	} else if sysID != "" {
		sysName = &sysID
	}

	// Compute stateful deltas under tracker lock before DB write calls.
	m.statsMu.Lock()
	dt := 0.0
	if prev, ok := m.stats.lastTick[cid]; ok {
		rawDT := nowTime.Sub(prev).Seconds()
		if rawDT > 0.0 && rawDT <= 30.0 {
			dt = rawDT
		}
	}
	m.stats.lastTick[cid] = nowTime

	fuelDelta := 0.0
	if fp := floatPtr(vitals, "fuel"); fp != nil {
		if prevFuel, ok := m.stats.lastFuel[cid]; ok {
			diff := prevFuel - *fp
			if diff > 0.0 && diff < 500.0 {
				fuelDelta = diff
			}
		}
		m.stats.lastFuel[cid] = *fp
	}

	distDelta := 0.0
	var curPos *[3]float64
	if sysID != "" && ship != nil {
		if posList, ok := ship["position"].([]any); ok && len(posList) == 3 {
			x := safeFloat(posList[0], 0)
			y := safeFloat(posList[1], 0)
			z := safeFloat(posList[2], 0)
			posVal := [3]float64{x, y, z}
			curPos = &posVal
			if prev, ok := m.stats.lastPos[cid]; ok && prev.systemID == sysID {
				d := math.Sqrt((x-prev.x)*(x-prev.x) + (y-prev.y)*(y-prev.y) + (z-prev.z)*(z-prev.z))
				if d < 1e12 {
					distDelta = d
				}
			}
			m.stats.lastPos[cid] = posSample{systemID: sysID, x: x, y: y, z: z}
		}
	}

	jumpInc := 0
	if sysID != "" {
		if prevSys, ok := m.stats.lastSystem[cid]; ok && prevSys != "" && prevSys != sysID {
			jumpInc = 1
		}
		m.stats.lastSystem[cid] = sysID
	}

	if inSpace, _ := ship["in_space"].(bool); inSpace {
		sname := "Ship"
		if p := strPtr(ship, "ship_name"); p != nil {
			sname = *p
		}
		stype := "Assembly"
		if p := strPtr(ship, "type_name"); p != nil {
			stype = *p
		}
		m.stats.lastShipMeta[cid] = shipMeta{name: sname, typeName: stype}
		if hd := safeFloat(vitals["hull_damage"], 0.0); hd > 0 {
			m.stats.lastHullDamage[cid] = hd
		}
	}

	phase := "none"
	if p := strPtr(respawn, "phase"); p != nil {
		phase = *p
	} else if p := strPtr(respawn, "state"); p != nil {
		phase = *p
	}
	prevPhase := m.stats.lastRespawnPhase[cid]
	if prevPhase == "" {
		prevPhase = "none"
	}
	m.stats.lastRespawnPhase[cid] = phase

	var pendingLoss *ShipLossInput
	if phase == "death_screen" && prevPhase != "death_screen" {
		death := mapVal(respawn, "death")
		meta, ok := m.stats.lastShipMeta[cid]
		if !ok {
			meta = shipMeta{name: "Ship", typeName: "Assembly"}
		}
		cause := "Destroyed"
		if p := strPtr(death, "cause"); p != nil {
			cause = *p
		} else if p := strPtr(death, "title"); p != nil {
			cause = *p
		}
		dmg := m.stats.lastHullDamage[cid]
		delete(m.stats.lastHullDamage, cid)
		deathSys := strPtr(death, "solar_system_name")
		if deathSys == nil {
			deathSys = sysName
		}
		var sysIDPtr *string
		if sysID != "" {
			sysIDPtr = &sysID
		}
		pendingLoss = &ShipLossInput{
			CharacterID:     cid,
			CharacterName:   cname,
			ShipName:        &meta.name,
			ShipType:        &meta.typeName,
			SolarSystemID:   sysIDPtr,
			SolarSystemName: deathSys,
			Cause:           &cause,
			DamageDealt:     dmg,
		}
	}

	var sysIDPtr *string
	if sysID != "" {
		sysIDPtr = &sysID
	}

	seenNPCNow := map[string]bool{}
	seenPlayersNow := map[string]bool{}
	var newNPCs []NPCEngagementInput
	var newPlayers []PlayerEncounterInput
	prevNPCs := m.stats.activeNPCIDs[cid]
	prevPlayers := m.stats.activePlayerIDs[cid]

	if shipsWrap != nil {
		if shipsList, ok := shipsWrap["ships"].([]any); ok {
			for _, raw := range shipsList {
				other, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				bid := ""
				if p := asStrID(other["ball_id"]); p != nil {
					bid = *p
				}
				isNPC, _ := other["npc"].(bool)
				attacking, _ := other["attacking_me"].(bool)
				targeting, _ := other["targeting_me"].(bool)
				if isNPC {
					if attacking || targeting {
						seenNPCNow[bid] = true
						if !prevNPCs[bid] {
							npcType := "Unknown NPC"
							if p := strPtr(other, "type_name"); p != nil {
								npcType = *p
							}
							var bidPtr *string
							if bid != "" {
								bidPtr = &bid
							}
							newNPCs = append(newNPCs, NPCEngagementInput{
								CharacterID:     cid,
								CharacterName:   cname,
								NPCType:         npcType,
								NPCBallID:       bidPtr,
								Outcome:         "engaged",
								SolarSystemID:   sysIDPtr,
								SolarSystemName: sysName,
							})
						}
					}
				} else {
					pid := ""
					if p := asStrID(other["pilot_id"]); p != nil {
						pid = *p
					} else if p := asStrID(other["owner_id"]); p != nil {
						pid = *p
					}
					pname := ""
					if p := strPtr(other, "pilot_name"); p != nil {
						pname = *p
					} else if p := strPtr(other, "owner_name"); p != nil {
						pname = *p
					}
					if pid != "" && pid != cid && pname != "" && pname != "Keeper" && pname != "Unknown" {
						seenPlayersNow[pid] = true
						if !prevPlayers[pid] {
							outcome := "observed"
							if attacking || targeting {
								outcome = "hostile"
							}
							pidCopy := pid
							newPlayers = append(newPlayers, PlayerEncounterInput{
								CharacterID:     cid,
								CharacterName:   cname,
								OtherPilotID:    &pidCopy,
								OtherPilotName:  pname,
								OtherShipType:   strPtr(other, "type_name"),
								SolarSystemID:   sysIDPtr,
								SolarSystemName: sysName,
								Outcome:         outcome,
							})
						}
					}
				}
			}
		}
	}
	m.stats.activeNPCIDs[cid] = seenNPCNow
	m.stats.activePlayerIDs[cid] = seenPlayersNow

	curRaw := map[string]cargoPair{}
	if cargoWrap != nil {
		if items, ok := cargoWrap["items"].([]any); ok {
			for _, raw := range items {
				item, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				tname := ""
				if p := strPtr(item, "type_name"); p != nil {
					tname = *p
				}
				if RawMineableTypes[tname] {
					prev := curRaw[tname]
					curRaw[tname] = cargoPair{
						qty: prev.qty + safeFloat(item["quantity"], 0.0),
						vol: prev.vol + safeFloat(item["volume"], 0.0),
					}
				}
			}
		}
	}
	var newMining []MiningInput
	if prevRaw, initialized := m.stats.lastCargoRaw[cid]; initialized {
		for tname, cur := range curRaw {
			prev := prevRaw[tname]
			if cur.qty > prev.qty {
				rockCopy := tname
				newMining = append(newMining, MiningInput{
					CharacterID:     cid,
					CharacterName:   cname,
					OreType:         tname,
					RockType:        &rockCopy,
					Quantity:        cur.qty - prev.qty,
					VolumeM3:        math.Max(0.0, cur.vol-prev.vol),
					RocksCount:      1,
					SolarSystemID:   sysIDPtr,
					SolarSystemName: sysName,
				})
			}
		}
	}
	m.stats.lastCargoRaw[cid] = curRaw
	m.statsMu.Unlock()

	if pendingLoss != nil {
		if _, err := m.RecordShipLoss(*pendingLoss); err != nil {
			return err
		}
	}
	for _, npc := range newNPCs {
		if _, err := m.RecordNPCEngagement(npc); err != nil {
			return err
		}
	}
	for _, pl := range newPlayers {
		if _, err := m.RecordPlayerEncounter(pl); err != nil {
			return err
		}
	}
	if len(newMining) > 0 && sysID != "" {
		orbID, orbName := "", ""
		if curPos != nil {
			orbID, orbName, _ = m.ResolveNearestOrbital(sysID, curPos[0], curPos[1], curPos[2])
		}
		sysNameStr := ""
		if sysName != nil {
			sysNameStr = *sysName
		}
		for _, mn := range newMining {
			if _, err := m.RecordMining(mn); err != nil {
				return err
			}
			_, _ = m.UpsertResource(ResourceInput{
				SolarSystemID:    sysID,
				SolarSystemName:  sysNameStr,
				OrbitalID:        orbID,
				OrbitalName:      orbName,
				ResourceName:     mn.OreType,
				ResourceCategory: ClassifyResourceCategory(mn.OreType, mn.OreType, ""),
				SourceObjectType: mn.OreType,
				SeenBy:           cname,
				Notes:            "Observed via cargo mining delta",
			})
		}
	} else {
		for _, mn := range newMining {
			if _, err := m.RecordMining(mn); err != nil {
				return err
			}
		}
	}
	if structsWrap != nil {
		if list, ok := structsWrap["structures"].([]any); ok {
			for _, raw := range list {
				st, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				stID := asStrID(st["item_id"])
				if stID == nil {
					stID = asStrID(st["structure_id"])
				}
				if stID == nil {
					continue
				}
				typeName := "Assembly"
				if p := strPtr(st, "type_name"); p != nil {
					typeName = *p
				}
				stSysID := asStrID(st["solar_system_id"])
				if stSysID == nil {
					stSysID = sysIDPtr
				}
				stSysName := strPtr(st, "solar_system_name")
				if stSysName == nil {
					stSysName = sysName
				}
				if _, err := m.RecordAssemblyBuilt(AssemblyBuiltInput{
					CharacterID:     cid,
					CharacterName:   cname,
					StructureID:     stID,
					StructureName:   strPtr(st, "name"),
					TypeName:        typeName,
					SolarSystemID:   stSysID,
					SolarSystemName: stSysName,
				}); err != nil {
					return err
				}
			}
		}
	}

	if syncMap != nil {
		hung, _ := syncMap["hung"].(bool)
		transport, _ := syncMap["transport"].(string)
		if _, err := m.RecordSyncSample(SyncSampleInput{
			CharacterID:    cid,
			CharacterName:  cname,
			Transport:      transport,
			RequestsOK:     int64(safeInt(syncMap["requests_ok"], 0)),
			RequestsFailed: int64(safeInt(syncMap["requests_failed"], 0)),
			DurationMs:     safeFloat(syncMap["duration_ms"], 0.0),
			SampleHz:       safeFloat(syncMap["sample_hz"], 0.0),
			CurrentHz:      safeFloat(syncMap["hz"], 0.0),
			Hung:           hung,
			SampledAt:      nowTime,
		}); err != nil {
			return err
		}
	}

	objDone := safeInt(objectives["completed"], 0)
	objTotal := safeInt(objectives["total"], 0)

	m.statsMu.Lock()
	defer m.statsMu.Unlock()

	if err := m.ensureStatsCharacter(cid, cname); err != nil {
		return err
	}
	if _, err := m.sql.Exec(`
		UPDATE character_stats_summary
		SET seconds_played = seconds_played + ?,
		    fuel_consumed = fuel_consumed + ?,
		    distance_travelled_m = distance_travelled_m + ?,
		    jumps_completed_count = jumps_completed_count + ?,
		    objectives_completed = CASE WHEN ? > 0 THEN ? ELSE objectives_completed END,
		    objectives_total = CASE WHEN ? > 0 THEN ? ELSE objectives_total END,
		    updated_at = ?
		WHERE character_id = ?
	`, dt, fuelDelta, distDelta, jumpInc, objTotal, objDone, objTotal, objTotal, now, cid); err != nil {
		return err
	}
	if sysID != "" {
		if _, err := m.sql.Exec(`
			INSERT INTO stat_seen_systems (
				character_id, solar_system_id, solar_system_name, visited, first_seen_at, last_seen_at
			) VALUES (?, ?, ?, 1, ?, ?)
			ON CONFLICT(character_id, solar_system_id) DO UPDATE SET
				solar_system_name = COALESCE(excluded.solar_system_name, stat_seen_systems.solar_system_name),
				visited = 1,
				last_seen_at = excluded.last_seen_at
		`, cid, sysID, sysName, now, now); err != nil {
			return err
		}
		if err := m.refreshStatsSetCounts(cid); err != nil {
			return err
		}
	}
	return nil
}

// GetStatistics returns fleet-level aggregates and per-character lifetime summaries + logs.
func (m *MemoryDB) GetStatistics(characterID string, limit int) (map[string]any, error) {
	lim := limit
	if lim < 1 {
		lim = 50
	}
	if lim > 200 {
		lim = 200
	}

	m.statsMu.Lock()
	defer m.statsMu.Unlock()

	var (
		rows *sql.Rows
		err  error
	)
	cidFilter := strings.TrimSpace(characterID)
	if cidFilter != "" {
		rows, err = m.sql.Query(`
			SELECT character_id, character_name, seconds_played, ships_lost_count, total_death_damage,
			       npcs_engaged_count, npcs_destroyed_count, npc_damage_dealt, rocks_mined_count, volume_mined_m3,
			       items_manufactured_count, manufacturing_runs_count, assemblies_built_count, players_encountered_count,
			       systems_visited_count, systems_seen_count, orbitals_seen_count, jumps_completed_count,
			       fuel_consumed, distance_travelled_m, objectives_completed, objectives_total, wrecks_looted_count,
			       tokens_in, tokens_out, tokens_cached,
			       sync_samples_count, sync_requests_ok, sync_requests_failed, sync_duration_ms,
			       sync_hz_current, sync_hz_min, sync_hz_max,
			       updated_at
			FROM character_stats_summary
			WHERE character_id = ?
			ORDER BY character_name
		`, cidFilter)
	} else {
		rows, err = m.sql.Query(`
			SELECT character_id, character_name, seconds_played, ships_lost_count, total_death_damage,
			       npcs_engaged_count, npcs_destroyed_count, npc_damage_dealt, rocks_mined_count, volume_mined_m3,
			       items_manufactured_count, manufacturing_runs_count, assemblies_built_count, players_encountered_count,
			       systems_visited_count, systems_seen_count, orbitals_seen_count, jumps_completed_count,
			       fuel_consumed, distance_travelled_m, objectives_completed, objectives_total, wrecks_looted_count,
			       tokens_in, tokens_out, tokens_cached,
			       sync_samples_count, sync_requests_ok, sync_requests_failed, sync_duration_ms,
			       sync_hz_current, sync_hz_min, sync_hz_max,
			       updated_at
			FROM character_stats_summary
			ORDER BY seconds_played DESC, character_name
		`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	summaries := make([]map[string]any, 0)
	var (
		totalSeconds, totalDeathDmg, totalNPCDmg, totalVolMined float64
		totalItemsMfg, totalFuel, totalDistM                    float64
		totalShipsLost, totalNPCsEngaged, totalNPCsDestroyed    int
		totalRocksMined, totalAssemblies, totalPlayers          int
		totalJumps                                              int
		totalSyncSamples, totalSyncReqOK, totalSyncReqFailed    int64
		totalSyncDurMs                                          float64
		fleetSyncCurSum                                         float64
		fleetSyncCurCount                                       int
		fleetSyncMin, fleetSyncMax                              float64
		hasFleetSync                                            bool
	)

	for rows.Next() {
		var (
			cid, cname, updatedAt                                         string
			secondsPlayed, totalDeathDamage, npcDamageDealt, volumeMined  float64
			itemsManufactured, fuelConsumed, distanceTravelled            float64
			shipsLost, npcsEngaged, npcsDestroyed, rocksMined, mfgRuns    int
			assembliesBuilt, playersEnc, sysVisited, sysSeen, orbitals    int
			jumpsCompleted, objCompleted, objTotal, wrecksLooted          int
			tokensIn, tokensOut, tokensCached                             int64
			syncSamples, syncReqOK, syncReqFailed                         int64
			syncDurMs, syncHzCur, syncHzMin, syncHzMax                    float64
		)
		if err := rows.Scan(
			&cid, &cname, &secondsPlayed, &shipsLost, &totalDeathDamage,
			&npcsEngaged, &npcsDestroyed, &npcDamageDealt, &rocksMined, &volumeMined,
			&itemsManufactured, &mfgRuns, &assembliesBuilt, &playersEnc,
			&sysVisited, &sysSeen, &orbitals, &jumpsCompleted,
			&fuelConsumed, &distanceTravelled, &objCompleted, &objTotal, &wrecksLooted,
			&tokensIn, &tokensOut, &tokensCached,
			&syncSamples, &syncReqOK, &syncReqFailed, &syncDurMs,
			&syncHzCur, &syncHzMin, &syncHzMax,
			&updatedAt,
		); err != nil {
			return nil, err
		}

		totalSeconds += secondsPlayed
		totalShipsLost += shipsLost
		totalDeathDmg += totalDeathDamage
		totalNPCsEngaged += npcsEngaged
		totalNPCsDestroyed += npcsDestroyed
		totalNPCDmg += npcDamageDealt
		totalRocksMined += rocksMined
		totalVolMined += volumeMined
		totalItemsMfg += itemsManufactured
		totalAssemblies += assembliesBuilt
		totalPlayers += playersEnc
		totalJumps += jumpsCompleted
		totalFuel += fuelConsumed
		totalDistM += distanceTravelled
		totalSyncSamples += syncSamples
		totalSyncReqOK += syncReqOK
		totalSyncReqFailed += syncReqFailed
		totalSyncDurMs += syncDurMs
		if syncSamples > 0 {
			fleetSyncCurSum += syncHzCur
			fleetSyncCurCount++
			if !hasFleetSync {
				fleetSyncMin = syncHzMin
				fleetSyncMax = syncHzMax
				hasFleetSync = true
			} else {
				if syncHzMin < fleetSyncMin {
					fleetSyncMin = syncHzMin
				}
				if syncHzMax > fleetSyncMax {
					fleetSyncMax = syncHzMax
				}
			}
		}

		summaries = append(summaries, map[string]any{
			"character_id":              cid,
			"character_name":            cname,
			"seconds_played":            secondsPlayed,
			"hours_played":              roundTo(secondsPlayed/3600.0, 2),
			"ships_lost_count":          shipsLost,
			"ships_lost_per_hour":       calcRatePerHour(shipsLost, secondsPlayed),
			"total_death_damage":        totalDeathDamage,
			"npcs_engaged_count":        npcsEngaged,
			"npcs_destroyed_count":      npcsDestroyed,
			"npc_damage_dealt":          npcDamageDealt,
			"rocks_mined_count":         rocksMined,
			"volume_mined_m3":           volumeMined,
			"items_manufactured_count":  itemsManufactured,
			"manufacturing_runs_count":  mfgRuns,
			"assemblies_built_count":    assembliesBuilt,
			"players_encountered_count": playersEnc,
			"systems_visited_count":     sysVisited,
			"systems_seen_count":        sysSeen,
			"orbitals_seen_count":       orbitals,
			"jumps_completed_count":     jumpsCompleted,
			"fuel_consumed":             fuelConsumed,
			"distance_travelled_m":      distanceTravelled,
			"objectives_completed":      objCompleted,
			"objectives_total":          objTotal,
			"wrecks_looted_count":       wrecksLooted,
			"tokens_in":                 tokensIn,
			"tokens_out":                tokensOut,
			"tokens_cached":             tokensCached,
			"cache_hit_rate":            calcCacheHitRate(tokensIn, tokensCached),
			"sync_samples_count":        syncSamples,
			"sync_requests_ok":          syncReqOK,
			"sync_requests_failed":      syncReqFailed,
			"sync_duration_ms":          roundTo(syncDurMs, 1),
			"sync_avg_hz":               calcSyncHz(syncReqOK, syncDurMs),
			"sync_avg_rtt_ms":           calcAvgRTTMs(syncReqOK+syncReqFailed, syncDurMs),
			"sync_hz_current":           roundTo(syncHzCur, 2),
			"sync_hz_min":               roundTo(syncHzMin, 2),
			"sync_hz_max":               roundTo(syncHzMax, 2),
			"updated_at":                updatedAt,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for _, s := range summaries {
		cid := s["character_id"].(string)
		shipLosses, err := m.listStatShipLosses(cid, lim)
		if err != nil {
			return nil, err
		}
		npcEng, err := m.listStatNPCEngagements(cid, lim)
		if err != nil {
			return nil, err
		}
		miningLogs, err := m.listStatMiningLogs(cid, lim)
		if err != nil {
			return nil, err
		}
		mfgLogs, err := m.listStatManufacturingLogs(cid, lim)
		if err != nil {
			return nil, err
		}
		asmBuilt, err := m.listStatAssembliesBuilt(cid, lim)
		if err != nil {
			return nil, err
		}
		playerEnc, err := m.listStatPlayerEncounters(cid, lim)
		if err != nil {
			return nil, err
		}
		tokenLogs, err := m.listStatTokenUsage(cid, lim)
		if err != nil {
			return nil, err
		}
		syncHistory, err := m.listStatSyncBuckets(cid, lim)
		if err != nil {
			return nil, err
		}
		s["ship_losses"] = shipLosses
		s["npc_engagements"] = npcEng
		s["mining_logs"] = miningLogs
		s["manufacturing_logs"] = mfgLogs
		s["assemblies_built"] = asmBuilt
		s["player_encounters"] = playerEnc
		s["token_usage_logs"] = tokenLogs
		s["sync_history"] = syncHistory
	}

	var sysVisitedDistinct, sysSeenDistinct, orbitalsDistinct int
	if err := m.sql.QueryRow("SELECT COUNT(DISTINCT solar_system_id) FROM stat_seen_systems WHERE visited = 1").Scan(&sysVisitedDistinct); err != nil {
		return nil, err
	}
	if err := m.sql.QueryRow("SELECT COUNT(DISTINCT solar_system_id) FROM stat_seen_systems").Scan(&sysSeenDistinct); err != nil {
		return nil, err
	}
	if err := m.sql.QueryRow("SELECT COUNT(DISTINCT solar_system_id || ':' || orbital_id) FROM stat_seen_orbitals").Scan(&orbitalsDistinct); err != nil {
		return nil, err
	}

	var fleetTokIn, fleetTokOut, fleetTokCached, fleetTokThink int64
	if err := m.sql.QueryRow(`
		SELECT COALESCE(SUM(tokens_in), 0), COALESCE(SUM(tokens_out), 0),
		       COALESCE(SUM(tokens_cached), 0), COALESCE(SUM(tokens_thinking), 0)
		FROM stat_token_usage
	`).Scan(&fleetTokIn, &fleetTokOut, &fleetTokCached, &fleetTokThink); err != nil {
		return nil, err
	}

	byRunner, err := m.listTokenUsageByRunner()
	if err != nil {
		return nil, err
	}
	byModel, err := m.listTokenUsageByModel()
	if err != nil {
		return nil, err
	}
	byThinking, err := m.listTokenUsageByThinking()
	if err != nil {
		return nil, err
	}
	recentRuns, err := m.listStatTokenUsage(cidFilter, lim)
	if err != nil {
		return nil, err
	}
	syncByTransport, err := m.listSyncFrequencyByTransport(cidFilter)
	if err != nil {
		return nil, err
	}
	recentSyncBuckets, err := m.listStatSyncBuckets(cidFilter, lim)
	if err != nil {
		return nil, err
	}

	fleetSyncCurAvg := 0.0
	if fleetSyncCurCount > 0 {
		fleetSyncCurAvg = roundTo(fleetSyncCurSum/float64(fleetSyncCurCount), 2)
	}

	fleet := map[string]any{
		"characters_tracked":    len(summaries),
		"hours_played":          roundTo(totalSeconds/3600.0, 2),
		"ships_lost":            totalShipsLost,
		"ships_lost_per_hour":   calcRatePerHour(totalShipsLost, totalSeconds),
		"total_death_damage":    roundTo(totalDeathDmg, 1),
		"npcs_engaged":          totalNPCsEngaged,
		"npcs_destroyed":        totalNPCsDestroyed,
		"npc_damage_dealt":      roundTo(totalNPCDmg, 1),
		"rocks_mined":           totalRocksMined,
		"volume_mined_m3":       roundTo(totalVolMined, 2),
		"items_manufactured":    roundTo(totalItemsMfg, 1),
		"assemblies_built":      totalAssemblies,
		"players_encountered":   totalPlayers,
		"systems_visited":       sysVisitedDistinct,
		"systems_seen":          sysSeenDistinct,
		"orbitals_seen":         orbitalsDistinct,
		"jumps_completed":       totalJumps,
		"fuel_consumed":         roundTo(totalFuel, 1),
		"distance_travelled_km": roundTo(totalDistM/1000.0, 1),
		"tokens_in":             fleetTokIn,
		"tokens_out":            fleetTokOut,
		"tokens_cached":         fleetTokCached,
		"tokens_thinking":       fleetTokThink,
		"cache_hit_rate":        calcCacheHitRate(fleetTokIn, fleetTokCached),
		"sync_samples_count":    totalSyncSamples,
		"sync_requests_ok":      totalSyncReqOK,
		"sync_requests_failed":  totalSyncReqFailed,
		"sync_duration_ms":      roundTo(totalSyncDurMs, 1),
		"sync_avg_hz":           calcSyncHz(totalSyncReqOK, totalSyncDurMs),
		"sync_avg_rtt_ms":       calcAvgRTTMs(totalSyncReqOK+totalSyncReqFailed, totalSyncDurMs),
		"sync_hz_current":       fleetSyncCurAvg,
		"sync_hz_min":           roundTo(fleetSyncMin, 2),
		"sync_hz_max":           roundTo(fleetSyncMax, 2),
	}

	return map[string]any{
		"fleet":      fleet,
		"characters": summaries,
		"token_usage": map[string]any{
			"by_runner":   byRunner,
			"by_model":    byModel,
			"by_thinking": byThinking,
			"recent_runs": recentRuns,
		},
		"sync_frequency": map[string]any{
			"by_transport":   syncByTransport,
			"recent_buckets": recentSyncBuckets,
		},
	}, nil
}

func (m *MemoryDB) listStatShipLosses(charID string, limit int) ([]map[string]any, error) {
	rows, err := m.sql.Query(`
		SELECT id, character_id, character_name, ship_name, ship_type,
		       solar_system_id, solar_system_name, cause, damage_dealt, attacker_name, occurred_at
		FROM stat_ship_losses WHERE character_id = ? ORDER BY occurred_at DESC LIMIT ?
	`, charID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			id                                           int64
			cid, cname, occurredAt                       string
			shipName, shipType, sysID, sysName, cause, att sql.NullString
			dmg                                          float64
		)
		if err := rows.Scan(&id, &cid, &cname, &shipName, &shipType, &sysID, &sysName, &cause, &dmg, &att, &occurredAt); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"id":                id,
			"character_id":      cid,
			"character_name":    cname,
			"ship_name":         nullStr(shipName),
			"ship_type":         nullStr(shipType),
			"solar_system_id":   nullStr(sysID),
			"solar_system_name": nullStr(sysName),
			"cause":             nullStr(cause),
			"damage_dealt":      dmg,
			"attacker_name":     nullStr(att),
			"occurred_at":       occurredAt,
		})
	}
	return out, rows.Err()
}

func (m *MemoryDB) listStatNPCEngagements(charID string, limit int) ([]map[string]any, error) {
	rows, err := m.sql.Query(`
		SELECT id, character_id, character_name, npc_ball_id, npc_type,
		       damage_dealt, outcome, solar_system_id, solar_system_name, first_seen_at, last_seen_at
		FROM stat_npc_engagements WHERE character_id = ? ORDER BY last_seen_at DESC LIMIT ?
	`, charID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			id                                         int64
			cid, cname, npcType, outcome, first, last  string
			ballID, sysID, sysName                     sql.NullString
			dmg                                        float64
		)
		if err := rows.Scan(&id, &cid, &cname, &ballID, &npcType, &dmg, &outcome, &sysID, &sysName, &first, &last); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"id":                id,
			"character_id":      cid,
			"character_name":    cname,
			"npc_ball_id":       nullStr(ballID),
			"npc_type":          npcType,
			"damage_dealt":      dmg,
			"outcome":           outcome,
			"solar_system_id":   nullStr(sysID),
			"solar_system_name": nullStr(sysName),
			"first_seen_at":     first,
			"last_seen_at":      last,
		})
	}
	return out, rows.Err()
}

func (m *MemoryDB) listStatMiningLogs(charID string, limit int) ([]map[string]any, error) {
	rows, err := m.sql.Query(`
		SELECT id, character_id, character_name, rock_type, ore_type,
		       quantity, volume_m3, solar_system_id, solar_system_name, occurred_at
		FROM stat_mining_logs WHERE character_id = ? ORDER BY occurred_at DESC LIMIT ?
	`, charID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			id                              int64
			cid, cname, oreType, occurredAt string
			rockType, sysID, sysName        sql.NullString
			qty, vol                        float64
		)
		if err := rows.Scan(&id, &cid, &cname, &rockType, &oreType, &qty, &vol, &sysID, &sysName, &occurredAt); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"id":                id,
			"character_id":      cid,
			"character_name":    cname,
			"rock_type":         nullStr(rockType),
			"ore_type":          oreType,
			"quantity":          qty,
			"volume_m3":         vol,
			"solar_system_id":   nullStr(sysID),
			"solar_system_name": nullStr(sysName),
			"occurred_at":       occurredAt,
		})
	}
	return out, rows.Err()
}

func (m *MemoryDB) listStatManufacturingLogs(charID string, limit int) ([]map[string]any, error) {
	rows, err := m.sql.Query(`
		SELECT id, character_id, character_name, item_name, quantity,
		       runs, facility_name, solar_system_id, occurred_at
		FROM stat_manufacturing_logs WHERE character_id = ? ORDER BY occurred_at DESC LIMIT ?
	`, charID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			id                               int64
			cid, cname, itemName, occurredAt string
			runs                             int
			qty                              float64
			facility, sysID                  sql.NullString
		)
		if err := rows.Scan(&id, &cid, &cname, &itemName, &qty, &runs, &facility, &sysID, &occurredAt); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"id":              id,
			"character_id":    cid,
			"character_name":  cname,
			"item_name":       itemName,
			"quantity":        qty,
			"runs":            runs,
			"facility_name":   nullStr(facility),
			"solar_system_id": nullStr(sysID),
			"occurred_at":     occurredAt,
		})
	}
	return out, rows.Err()
}

func (m *MemoryDB) listStatAssembliesBuilt(charID string, limit int) ([]map[string]any, error) {
	rows, err := m.sql.Query(`
		SELECT id, character_id, character_name, structure_id, structure_name,
		       type_name, solar_system_id, solar_system_name, built_at
		FROM stat_assemblies_built WHERE character_id = ? ORDER BY built_at DESC LIMIT ?
	`, charID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			id                            int64
			cid, cname, typeName, builtAt string
			stID, stName, sysID, sysName  sql.NullString
		)
		if err := rows.Scan(&id, &cid, &cname, &stID, &stName, &typeName, &sysID, &sysName, &builtAt); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"id":                id,
			"character_id":      cid,
			"character_name":    cname,
			"structure_id":      nullStr(stID),
			"structure_name":    nullStr(stName),
			"type_name":         typeName,
			"solar_system_id":   nullStr(sysID),
			"solar_system_name": nullStr(sysName),
			"built_at":          builtAt,
		})
	}
	return out, rows.Err()
}

func (m *MemoryDB) listStatPlayerEncounters(charID string, limit int) ([]map[string]any, error) {
	rows, err := m.sql.Query(`
		SELECT id, character_id, character_name, other_pilot_id, other_pilot_name,
		       other_ship_type, solar_system_id, solar_system_name, outcome, first_seen_at, last_seen_at
		FROM stat_player_encounters WHERE character_id = ? ORDER BY last_seen_at DESC LIMIT ?
	`, charID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			id                                          int64
			cid, cname, otherName, outcome, first, last string
			otherID, otherShip, sysID, sysName          sql.NullString
		)
		if err := rows.Scan(&id, &cid, &cname, &otherID, &otherName, &otherShip, &sysID, &sysName, &outcome, &first, &last); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"id":                id,
			"character_id":      cid,
			"character_name":    cname,
			"other_pilot_id":    nullStr(otherID),
			"other_pilot_name":  otherName,
			"other_ship_type":   nullStr(otherShip),
			"solar_system_id":   nullStr(sysID),
			"solar_system_name": nullStr(sysName),
			"outcome":           outcome,
			"first_seen_at":     first,
			"last_seen_at":      last,
		})
	}
	return out, rows.Err()
}

func (m *MemoryDB) listTokenUsageByRunner() ([]map[string]any, error) {
	rows, err := m.sql.Query(`
		SELECT runner_id, COUNT(*) AS runs,
		       COALESCE(SUM(tokens_in), 0), COALESCE(SUM(tokens_out), 0),
		       COALESCE(SUM(tokens_cached), 0), COALESCE(SUM(tokens_thinking), 0)
		FROM stat_token_usage
		GROUP BY runner_id
		ORDER BY (COALESCE(SUM(tokens_in), 0) + COALESCE(SUM(tokens_out), 0)) DESC, runner_id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			runnerID                        string
			runs                            int
			tIn, tOut, tCached, tThink      int64
		)
		if err := rows.Scan(&runnerID, &runs, &tIn, &tOut, &tCached, &tThink); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"runner_id":       runnerID,
			"runs":            runs,
			"tokens_in":       tIn,
			"tokens_out":      tOut,
			"tokens_cached":   tCached,
			"tokens_thinking": tThink,
			"cache_hit_rate":  calcCacheHitRate(tIn, tCached),
		})
	}
	return out, rows.Err()
}

func (m *MemoryDB) listTokenUsageByModel() ([]map[string]any, error) {
	rows, err := m.sql.Query(`
		SELECT model, thinking_level, COUNT(*) AS runs,
		       COALESCE(SUM(tokens_in), 0), COALESCE(SUM(tokens_out), 0),
		       COALESCE(SUM(tokens_cached), 0), COALESCE(SUM(tokens_thinking), 0)
		FROM stat_token_usage
		GROUP BY model, thinking_level
		ORDER BY (COALESCE(SUM(tokens_in), 0) + COALESCE(SUM(tokens_out), 0)) DESC, model ASC, thinking_level ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			model, thinkingLevel            string
			runs                            int
			tIn, tOut, tCached, tThink      int64
		)
		if err := rows.Scan(&model, &thinkingLevel, &runs, &tIn, &tOut, &tCached, &tThink); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"model":           model,
			"thinking_level":  thinkingLevel,
			"runs":            runs,
			"tokens_in":       tIn,
			"tokens_out":      tOut,
			"tokens_cached":   tCached,
			"tokens_thinking": tThink,
			"cache_hit_rate":  calcCacheHitRate(tIn, tCached),
		})
	}
	return out, rows.Err()
}

func (m *MemoryDB) listTokenUsageByThinking() ([]map[string]any, error) {
	rows, err := m.sql.Query(`
		SELECT thinking_level, COUNT(*) AS runs,
		       COALESCE(SUM(tokens_in), 0), COALESCE(SUM(tokens_out), 0),
		       COALESCE(SUM(tokens_cached), 0), COALESCE(SUM(tokens_thinking), 0)
		FROM stat_token_usage
		GROUP BY thinking_level
		ORDER BY (COALESCE(SUM(tokens_in), 0) + COALESCE(SUM(tokens_out), 0)) DESC, thinking_level ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			thinkingLevel                   string
			runs                            int
			tIn, tOut, tCached, tThink      int64
		)
		if err := rows.Scan(&thinkingLevel, &runs, &tIn, &tOut, &tCached, &tThink); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"thinking_level":  thinkingLevel,
			"runs":            runs,
			"tokens_in":       tIn,
			"tokens_out":      tOut,
			"tokens_cached":   tCached,
			"tokens_thinking": tThink,
			"cache_hit_rate":  calcCacheHitRate(tIn, tCached),
		})
	}
	return out, rows.Err()
}

func (m *MemoryDB) listStatTokenUsage(charID string, limit int) ([]map[string]any, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if strings.TrimSpace(charID) != "" {
		rows, err = m.sql.Query(`
			SELECT id, run_id, runner_id, model, thinking_level, character_id, character_name,
			       tokens_in, tokens_out, tokens_cached, tokens_thinking, turns, updated_at
			FROM stat_token_usage WHERE character_id = ? ORDER BY updated_at DESC LIMIT ?
		`, strings.TrimSpace(charID), limit)
	} else {
		rows, err = m.sql.Query(`
			SELECT id, run_id, runner_id, model, thinking_level, character_id, character_name,
			       tokens_in, tokens_out, tokens_cached, tokens_thinking, turns, updated_at
			FROM stat_token_usage ORDER BY updated_at DESC LIMIT ?
		`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			id                                         int64
			runID, runnerID, model, thinking, updatedAt string
			cid, cname                                 sql.NullString
			tIn, tOut, tCached, tThink                 int64
			turns                                      int
		)
		if err := rows.Scan(&id, &runID, &runnerID, &model, &thinking, &cid, &cname, &tIn, &tOut, &tCached, &tThink, &turns, &updatedAt); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"id":              id,
			"run_id":          runID,
			"runner_id":       runnerID,
			"model":           model,
			"thinking_level":  thinking,
			"character_id":    nullStr(cid),
			"character_name":  nullStr(cname),
			"tokens_in":       tIn,
			"tokens_out":      tOut,
			"tokens_cached":   tCached,
			"tokens_thinking": tThink,
			"cache_hit_rate":  calcCacheHitRate(tIn, tCached),
			"turns":           turns,
			"updated_at":      updatedAt,
		})
	}
	return out, rows.Err()
}

func (m *MemoryDB) listSyncFrequencyByTransport(charID string) ([]map[string]any, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if cid := strings.TrimSpace(charID); cid != "" {
		rows, err = m.sql.Query(`
			SELECT transport,
			       COALESCE(SUM(samples_count), 0),
			       COALESCE(SUM(requests_ok), 0),
			       COALESCE(SUM(requests_failed), 0),
			       COALESCE(SUM(duration_ms), 0.0),
			       COALESCE(MIN(min_hz), 0.0),
			       COALESCE(MAX(max_hz), 0.0)
			FROM stat_sync_buckets
			WHERE character_id = ?
			GROUP BY transport
			ORDER BY COALESCE(SUM(requests_ok), 0) DESC, transport ASC
		`, cid)
	} else {
		rows, err = m.sql.Query(`
			SELECT transport,
			       COALESCE(SUM(samples_count), 0),
			       COALESCE(SUM(requests_ok), 0),
			       COALESCE(SUM(requests_failed), 0),
			       COALESCE(SUM(duration_ms), 0.0),
			       COALESCE(MIN(min_hz), 0.0),
			       COALESCE(MAX(max_hz), 0.0)
			FROM stat_sync_buckets
			GROUP BY transport
			ORDER BY COALESCE(SUM(requests_ok), 0) DESC, transport ASC
		`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			transport                   string
			samples, reqOK, reqFailed   int64
			durMs, minHz, maxHz         float64
		)
		if err := rows.Scan(&transport, &samples, &reqOK, &reqFailed, &durMs, &minHz, &maxHz); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"transport":       transport,
			"samples_count":   samples,
			"requests_ok":     reqOK,
			"requests_failed": reqFailed,
			"duration_ms":     roundTo(durMs, 1),
			"avg_hz":          calcSyncHz(reqOK, durMs),
			"avg_rtt_ms":      calcAvgRTTMs(reqOK+reqFailed, durMs),
			"min_hz":          roundTo(minHz, 2),
			"max_hz":          roundTo(maxHz, 2),
		})
	}
	return out, rows.Err()
}

func (m *MemoryDB) listStatSyncBuckets(charID string, limit int) ([]map[string]any, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if cid := strings.TrimSpace(charID); cid != "" {
		rows, err = m.sql.Query(`
			SELECT character_id, character_name, bucket_at, transport,
			       samples_count, requests_ok, requests_failed, duration_ms,
			       min_hz, max_hz, updated_at
			FROM stat_sync_buckets
			WHERE character_id = ?
			ORDER BY bucket_at DESC, transport ASC
			LIMIT ?
		`, cid, limit)
	} else {
		rows, err = m.sql.Query(`
			SELECT character_id, character_name, bucket_at, transport,
			       samples_count, requests_ok, requests_failed, duration_ms,
			       min_hz, max_hz, updated_at
			FROM stat_sync_buckets
			ORDER BY bucket_at DESC, character_name ASC, transport ASC
			LIMIT ?
		`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var (
			cid, cname, bucketAt, transport, updatedAt string
			samples, reqOK, reqFailed                  int64
			durMs, minHz, maxHz                        float64
		)
		if err := rows.Scan(&cid, &cname, &bucketAt, &transport, &samples, &reqOK, &reqFailed, &durMs, &minHz, &maxHz, &updatedAt); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"character_id":    cid,
			"character_name":  cname,
			"bucket_at":       bucketAt,
			"transport":       transport,
			"samples_count":   samples,
			"requests_ok":     reqOK,
			"requests_failed": reqFailed,
			"duration_ms":     roundTo(durMs, 1),
			"avg_hz":          calcSyncHz(reqOK, durMs),
			"avg_rtt_ms":      calcAvgRTTMs(reqOK+reqFailed, durMs),
			"min_hz":          roundTo(minHz, 2),
			"max_hz":          roundTo(maxHz, 2),
			"updated_at":      updatedAt,
		})
	}
	return out, rows.Err()
}
