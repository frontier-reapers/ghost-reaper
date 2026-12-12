package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

var (
	ValidSafetyStatuses = map[string]bool{
		"safe":      true,
		"caution":   true,
		"dangerous": true,
		"unknown":   true,
	}
	ValidSafetySources = map[string]bool{
		"auto":     true,
		"agent":    true,
		"operator": true,
	}
	ValidResourceCategories = map[string]bool{
		"ore":     true,
		"salvage": true,
		"wreck":   true,
		"crude":   true,
		"ice":     true,
		"gas":     true,
		"other":   true,
	}
	ValidNPCDispositions = map[string]bool{
		"hostile":  true,
		"neutral":  true,
		"passive":  true,
		"friendly": true,
		"unknown":  true,
	}
	ValidRiftStatuses = map[string]bool{
		"active":     true,
		"collapsed":  true,
		"expired":    true,
		"unverified": true,
	}
	ValidIntelTypes = map[string]bool{
		"systems":    true,
		"orbitals":   true,
		"resources":  true,
		"npcs":       true,
		"rifts":      true,
		"structures": true,
		"safety":     true,
	}
)

var riftWordPattern = regexp.MustCompile(`(?i)\brifts?\b`)

// IsRiftText detects rift terminology on word boundaries (avoiding false positives like "Blue Drift").
func IsRiftText(s string) bool {
	return riftWordPattern.MatchString(s)
}

var knownHostileNPCs = map[string]bool{
	"mycena":   true,
	"armilla":  true,
	"chrysalis": true,
	"ostler":   true,
	"caird":    true,
	"luthier":  true,
	"wright":   true,
	"collier":  true,
}

func safetyRank(status string) int {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "unknown":
		return 0
	case "safe":
		return 1
	case "caution":
		return 2
	case "dangerous":
		return 3
	default:
		return 0
	}
}

// resolveAutoSafety merges an automated safety assessment with an existing row while
// preserving operator-pinned ratings and preventing silent auto-downgrades from dangerous.
func resolveAutoSafety(existingStatus, existingNotes, existingSource, candidateStatus, candidateNotes, candidateSource string) (string, string, string) {
	exSource := strings.ToLower(strings.TrimSpace(existingSource))
	exStatus := strings.ToLower(strings.TrimSpace(existingStatus))
	candStatus := strings.ToLower(strings.TrimSpace(candidateStatus))
	candSource := strings.ToLower(strings.TrimSpace(candidateSource))
	if candSource == "" {
		candSource = "auto"
	}
	if !ValidSafetyStatuses[candStatus] {
		candStatus = "unknown"
	}

	if exSource == "operator" && candSource != "operator" {
		return exStatus, existingNotes, "operator"
	}
	if candSource == "operator" {
		return candStatus, candidateNotes, "operator"
	}

	if safetyRank(candStatus) > safetyRank(exStatus) {
		notes := strings.TrimSpace(candidateNotes)
		if notes == "" {
			notes = existingNotes
		}
		return candStatus, notes, candSource
	}
	if existingNotes == "" && candidateNotes != "" {
		return exStatus, candidateNotes, exSource
	}
	if exStatus == "" {
		return candStatus, candidateNotes, candSource
	}
	if exSource == "" {
		exSource = candSource
	}
	return exStatus, existingNotes, exSource
}

// ClassifyResourceCategory categorizes a discovered resource object into ore/salvage/wreck/crude/ice/gas/other.
func ClassifyResourceCategory(resourceName, sourceType, groupName string) string {
	combined := strings.ToLower(strings.TrimSpace(resourceName + " " + sourceType + " " + groupName))
	switch {
	case strings.Contains(combined, "wreck") || strings.Contains(combined, "husk") || strings.Contains(combined, "corpse"):
		return "wreck"
	case strings.Contains(combined, "debris") || strings.Contains(combined, "salvage") || strings.Contains(combined, "waste") || strings.Contains(combined, "cinderwrack") || strings.Contains(combined, "cache"):
		return "salvage"
	case strings.Contains(combined, "crude") || strings.Contains(combined, "bitumen") || strings.Contains(combined, "pitch"):
		return "crude"
	case strings.Contains(combined, "floe") || strings.Contains(combined, "hoarfrost") || strings.Contains(combined, "ice"):
		return "ice"
	case strings.Contains(combined, "gas") || strings.Contains(combined, "cloud") || strings.Contains(combined, "vapor"):
		return "gas"
	case RawMineableTypes[strings.TrimSpace(resourceName)] || RawMineableTypes[strings.TrimSpace(sourceType)] || strings.Contains(combined, "asteroid") || strings.Contains(combined, "ore") || strings.Contains(combined, "stone") || strings.Contains(combined, "bloom") || strings.Contains(combined, "feldspar"):
		return "ore"
	default:
		return "other"
	}
}

// DefaultNPCSafety returns default disposition, safety_status, and notes for an observed NPC.
func DefaultNPCSafety(npcType string, hostileOrAttacking bool) (string, string, string) {
	lower := strings.ToLower(strings.TrimSpace(npcType))
	if hostileOrAttacking {
		return "hostile", "dangerous", "Observed attacking or targeting player ships"
	}
	if strings.Contains(lower, "conservator drone miner") {
		return "passive", "caution", "Passive unless provoked"
	}
	for k := range knownHostileNPCs {
		if strings.Contains(lower, k) {
			return "hostile", "dangerous", "Known aggressive NPC archetype"
		}
	}
	return "unknown", "unknown", ""
}

func mergeSeenBy(existing, add string) string {
	seen := map[string]bool{}
	var ordered []string
	for _, raw := range []string{existing, add} {
		for _, part := range strings.Split(raw, ",") {
			name := strings.TrimSpace(part)
			if name == "" {
				continue
			}
			key := strings.ToLower(name)
			if !seen[key] {
				seen[key] = true
				ordered = append(ordered, name)
			}
		}
	}
	return strings.Join(ordered, ", ")
}

const intelSchemaSQL = `
CREATE TABLE IF NOT EXISTS intel_orbitals (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    solar_system_id TEXT NOT NULL,
    solar_system_name TEXT,
    orbital_id TEXT NOT NULL,
    orbital_name TEXT NOT NULL,
    orbital_kind TEXT NOT NULL DEFAULT 'Orbital',
    pos_x REAL,
    pos_y REAL,
    pos_z REAL,
    safety_status TEXT NOT NULL DEFAULT 'unknown',
    safety_notes TEXT NOT NULL DEFAULT '',
    safety_source TEXT NOT NULL DEFAULT 'auto',
    discovered_by TEXT,
    first_seen_at TEXT NOT NULL,
    last_seen_at TEXT NOT NULL,
    UNIQUE(solar_system_id, orbital_id)
);
CREATE INDEX IF NOT EXISTS idx_intel_orbitals_sys ON intel_orbitals(solar_system_id);
CREATE INDEX IF NOT EXISTS idx_intel_orbitals_safety ON intel_orbitals(safety_status);
CREATE INDEX IF NOT EXISTS idx_intel_orbitals_kind ON intel_orbitals(orbital_kind);

CREATE TABLE IF NOT EXISTS intel_resources (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    solar_system_id TEXT NOT NULL,
    solar_system_name TEXT,
    orbital_id TEXT NOT NULL DEFAULT '',
    orbital_name TEXT NOT NULL DEFAULT '',
    resource_name TEXT NOT NULL,
    resource_category TEXT NOT NULL DEFAULT 'ore',
    source_object_type TEXT NOT NULL DEFAULT '',
    quantity_hint TEXT NOT NULL DEFAULT '',
    observed_count INTEGER NOT NULL DEFAULT 1,
    seen_by TEXT NOT NULL DEFAULT '',
    notes TEXT NOT NULL DEFAULT '',
    first_seen_at TEXT NOT NULL,
    last_seen_at TEXT NOT NULL,
    UNIQUE(solar_system_id, orbital_id, resource_name, source_object_type)
);
CREATE INDEX IF NOT EXISTS idx_intel_resources_sys ON intel_resources(solar_system_id);
CREATE INDEX IF NOT EXISTS idx_intel_resources_orb ON intel_resources(orbital_id);
CREATE INDEX IF NOT EXISTS idx_intel_resources_cat ON intel_resources(resource_category);

CREATE TABLE IF NOT EXISTS intel_npcs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    solar_system_id TEXT NOT NULL,
    solar_system_name TEXT,
    orbital_id TEXT NOT NULL DEFAULT '',
    orbital_name TEXT NOT NULL DEFAULT '',
    npc_type TEXT NOT NULL,
    npc_name TEXT NOT NULL DEFAULT '',
    disposition TEXT NOT NULL DEFAULT 'unknown',
    safety_status TEXT NOT NULL DEFAULT 'unknown',
    safety_notes TEXT NOT NULL DEFAULT '',
    safety_source TEXT NOT NULL DEFAULT 'auto',
    sightings_count INTEGER NOT NULL DEFAULT 1,
    max_seen_together INTEGER NOT NULL DEFAULT 1,
    attacked_player INTEGER NOT NULL DEFAULT 0,
    seen_by TEXT NOT NULL DEFAULT '',
    first_seen_at TEXT NOT NULL,
    last_seen_at TEXT NOT NULL,
    UNIQUE(solar_system_id, orbital_id, npc_type)
);
CREATE INDEX IF NOT EXISTS idx_intel_npcs_sys ON intel_npcs(solar_system_id);
CREATE INDEX IF NOT EXISTS idx_intel_npcs_orb ON intel_npcs(orbital_id);
CREATE INDEX IF NOT EXISTS idx_intel_npcs_safety ON intel_npcs(safety_status);
CREATE INDEX IF NOT EXISTS idx_intel_npcs_disp ON intel_npcs(disposition);

CREATE TABLE IF NOT EXISTS intel_rifts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    solar_system_id TEXT NOT NULL,
    solar_system_name TEXT,
    orbital_id TEXT NOT NULL DEFAULT '',
    orbital_name TEXT NOT NULL DEFAULT '',
    rift_id TEXT NOT NULL,
    rift_name TEXT NOT NULL,
    rift_type TEXT NOT NULL DEFAULT 'Rift',
    status TEXT NOT NULL DEFAULT 'active',
    destination_system_id TEXT,
    destination_system_name TEXT,
    safety_status TEXT NOT NULL DEFAULT 'caution',
    safety_notes TEXT NOT NULL DEFAULT '',
    safety_source TEXT NOT NULL DEFAULT 'auto',
    pos_x REAL,
    pos_y REAL,
    pos_z REAL,
    distance_m REAL,
    seen_by TEXT NOT NULL DEFAULT '',
    notes TEXT NOT NULL DEFAULT '',
    first_seen_at TEXT NOT NULL,
    last_seen_at TEXT NOT NULL,
    UNIQUE(solar_system_id, rift_id)
);
CREATE INDEX IF NOT EXISTS idx_intel_rifts_sys ON intel_rifts(solar_system_id);
CREATE INDEX IF NOT EXISTS idx_intel_rifts_status ON intel_rifts(status);
CREATE INDEX IF NOT EXISTS idx_intel_rifts_safety ON intel_rifts(safety_status);
`

func migrateIntelSchema(conn *sql.DB) error {
	if err := ensureTableColumns(conn, "systems", map[string]string{
		"region_name":         "TEXT",
		"spectral_class":      "TEXT",
		"planet_count":        "INTEGER",
		"moon_count":          "INTEGER",
		"asteroid_belt_count": "INTEGER",
		"safety_status":       "TEXT NOT NULL DEFAULT 'unknown'",
		"safety_notes":        "TEXT NOT NULL DEFAULT ''",
		"safety_source":       "TEXT NOT NULL DEFAULT 'auto'",
	}); err != nil {
		return err
	}
	if err := ensureTableColumns(conn, "structures", map[string]string{
		"orbital_id":    "TEXT NOT NULL DEFAULT ''",
		"orbital_name":  "TEXT NOT NULL DEFAULT ''",
		"safety_status": "TEXT NOT NULL DEFAULT 'unknown'",
		"safety_notes":  "TEXT NOT NULL DEFAULT ''",
		"safety_source": "TEXT NOT NULL DEFAULT 'auto'",
	}); err != nil {
		return err
	}
	return nil
}

func backfillIntelSchema(conn *sql.DB) error {
	// Backfill orbitals from stat_seen_orbitals
	if _, err := conn.Exec(`
		INSERT OR IGNORE INTO intel_orbitals (
			solar_system_id, solar_system_name, orbital_id, orbital_name, orbital_kind,
			safety_status, safety_notes, safety_source, discovered_by, first_seen_at, last_seen_at
		)
		SELECT
			o.solar_system_id,
			s.solar_system_name,
			o.orbital_id,
			COALESCE(NULLIF(TRIM(o.orbital_name), ''), o.orbital_id),
			COALESCE(NULLIF(TRIM(o.orbital_kind), ''), 'Orbital'),
			CASE WHEN LOWER(COALESCE(o.orbital_kind, '')) = 'sun' THEN 'dangerous' ELSE 'unknown' END,
			CASE WHEN LOWER(COALESCE(o.orbital_kind, '')) = 'sun' THEN 'Solar thermal hazard — never warp/cast directly to a Sun' ELSE '' END,
			'auto',
			c.character_name,
			MIN(o.first_seen_at),
			MAX(o.first_seen_at)
		FROM stat_seen_orbitals o
		LEFT JOIN systems s ON s.solar_system_id = o.solar_system_id
		LEFT JOIN characters c ON c.character_id = o.character_id
		WHERE TRIM(o.solar_system_id) != '' AND TRIM(o.orbital_id) != ''
		GROUP BY o.solar_system_id, o.orbital_id
	`); err != nil {
		return err
	}

	// Backfill resources from stat_mining_logs
	if _, err := conn.Exec(`
		INSERT OR IGNORE INTO intel_resources (
			solar_system_id, solar_system_name, orbital_id, orbital_name,
			resource_name, resource_category, source_object_type, quantity_hint,
			observed_count, seen_by, notes, first_seen_at, last_seen_at
		)
		SELECT
			COALESCE(NULLIF(TRIM(m.solar_system_id), ''), ''),
			COALESCE(MAX(m.solar_system_name), MAX(s.solar_system_name)),
			'',
			'',
			TRIM(m.ore_type),
			CASE
				WHEN LOWER(m.ore_type) IN ('debris', 'cargo debris', 'industrial waste', 'cinderwrack') THEN 'salvage'
				WHEN LOWER(m.ore_type) IN ('crude ore', 'bitumen') THEN 'crude'
				WHEN LOWER(m.ore_type) IN ('floe', 'hoarfrost') THEN 'ice'
				ELSE 'ore'
			END,
			COALESCE(NULLIF(TRIM(m.rock_type), ''), TRIM(m.ore_type)),
			'',
			COUNT(*),
			GROUP_CONCAT(DISTINCT m.character_name),
			'Backfilled from mining logs',
			MIN(m.occurred_at),
			MAX(m.occurred_at)
		FROM stat_mining_logs m
		LEFT JOIN systems s ON s.solar_system_id = m.solar_system_id
		WHERE TRIM(COALESCE(m.solar_system_id, '')) != '' AND TRIM(COALESCE(m.ore_type, '')) != ''
		GROUP BY m.solar_system_id, m.ore_type, COALESCE(NULLIF(TRIM(m.rock_type), ''), TRIM(m.ore_type))
	`); err != nil {
		return err
	}

	// Backfill NPC sightings from stat_npc_engagements
	if _, err := conn.Exec(`
		INSERT OR IGNORE INTO intel_npcs (
			solar_system_id, solar_system_name, orbital_id, orbital_name,
			npc_type, npc_name, disposition, safety_status, safety_notes, safety_source,
			sightings_count, max_seen_together, attacked_player, seen_by, first_seen_at, last_seen_at
		)
		SELECT
			COALESCE(NULLIF(TRIM(e.solar_system_id), ''), ''),
			COALESCE(MAX(e.solar_system_name), MAX(s.solar_system_name)),
			'',
			'',
			TRIM(e.npc_type),
			TRIM(e.npc_type),
			'hostile',
			'dangerous',
			'Backfilled from recorded NPC combat engagements',
			'auto',
			COUNT(*),
			1,
			1,
			GROUP_CONCAT(DISTINCT e.character_name),
			MIN(e.first_seen_at),
			MAX(e.last_seen_at)
		FROM stat_npc_engagements e
		LEFT JOIN systems s ON s.solar_system_id = e.solar_system_id
		WHERE TRIM(COALESCE(e.solar_system_id, '')) != '' AND TRIM(COALESCE(e.npc_type, '')) != ''
		GROUP BY e.solar_system_id, e.npc_type
	`); err != nil {
		return err
	}

	// Ensure owned structures without an explicit operator override default to safe.
	if _, err := conn.Exec(`
		UPDATE structures
		SET safety_status = 'safe',
		    safety_notes = CASE WHEN safety_notes = '' THEN 'Owned fleet structure' ELSE safety_notes END
		WHERE is_owned = 1 AND safety_status = 'unknown' AND safety_source != 'operator'
	`); err != nil {
		return err
	}
	return nil
}

type OrbitalInput struct {
	SolarSystemID   string
	SolarSystemName string
	OrbitalID       string
	OrbitalName     string
	OrbitalKind     string
	PosX            *float64
	PosY            *float64
	PosZ            *float64
	SafetyStatus    string
	SafetyNotes     string
	SafetySource    string
	DiscoveredBy    string
}

type ResourceInput struct {
	SolarSystemID    string
	SolarSystemName  string
	OrbitalID        string
	OrbitalName      string
	ResourceName     string
	ResourceCategory string
	SourceObjectType string
	QuantityHint     string
	SeenBy           string
	Notes            string
}

type NPCSightingInput struct {
	SolarSystemID   string
	SolarSystemName string
	OrbitalID       string
	OrbitalName     string
	NPCType         string
	NPCName         string
	Disposition     string
	SafetyStatus    string
	SafetyNotes     string
	SafetySource    string
	CountOnGrid     int
	AttackedPlayer  bool
	SeenBy          string
}

type RiftInput struct {
	SolarSystemID         string
	SolarSystemName       string
	OrbitalID             string
	OrbitalName           string
	RiftID                string
	RiftName              string
	RiftType              string
	Status                string
	DestinationSystemID   string
	DestinationSystemName string
	SafetyStatus          string
	SafetyNotes           string
	SafetySource          string
	PosX                  *float64
	PosY                  *float64
	PosZ                  *float64
	DistanceM             *float64
	SeenBy                string
	Notes                 string
}

func (m *MemoryDB) lookupSystemName(sysID string) string {
	var name sql.NullString
	if err := m.sql.QueryRow(`SELECT solar_system_name FROM systems WHERE solar_system_id = ?`, sysID).Scan(&name); err == nil && name.Valid && strings.TrimSpace(name.String) != "" {
		return strings.TrimSpace(name.String)
	}
	return ""
}

func (m *MemoryDB) upsertOrbitalLocked(in OrbitalInput) (map[string]any, error) {
	sysID := strings.TrimSpace(in.SolarSystemID)
	orbID := strings.TrimSpace(in.OrbitalID)
	orbName := strings.TrimSpace(in.OrbitalName)
	if orbID == "" {
		orbID = orbName
	}
	if orbName == "" {
		orbName = orbID
	}
	if sysID == "" || orbID == "" {
		return nil, errors.New("solar_system_id and orbital_id (or orbital_name) are required")
	}
	sysName := strings.TrimSpace(in.SolarSystemName)
	if sysName == "" {
		sysName = m.lookupSystemName(sysID)
	}
	kind := strings.TrimSpace(in.OrbitalKind)
	if kind == "" {
		kind = "Orbital"
	}
	candStatus := strings.ToLower(strings.TrimSpace(in.SafetyStatus))
	candNotes := strings.TrimSpace(in.SafetyNotes)
	candSource := strings.ToLower(strings.TrimSpace(in.SafetySource))
	if candSource == "" || !ValidSafetySources[candSource] {
		candSource = "auto"
	}
	if candStatus == "" || !ValidSafetyStatuses[candStatus] {
		if strings.EqualFold(kind, "Sun") {
			candStatus = "dangerous"
			if candNotes == "" {
				candNotes = "Solar thermal hazard — never warp/cast directly to a Sun"
			}
		} else {
			candStatus = "unknown"
		}
	}

	var exID int64
	var exStatus, exNotes, exSource string
	err := m.sql.QueryRow(`
		SELECT id, safety_status, safety_notes, safety_source
		FROM intel_orbitals
		WHERE solar_system_id = ? AND orbital_id = ?
	`, sysID, orbID).Scan(&exID, &exStatus, &exNotes, &exSource)

	now := UTCNow()
	if err == nil {
		finalStatus, finalNotes, finalSource := resolveAutoSafety(exStatus, exNotes, exSource, candStatus, candNotes, candSource)
		if _, err := m.sql.Exec(`
			UPDATE intel_orbitals
			SET solar_system_name = COALESCE(NULLIF(?, ''), solar_system_name),
			    orbital_name = COALESCE(NULLIF(?, ''), orbital_name),
			    orbital_kind = CASE WHEN ? != '' AND (orbital_kind = '' OR orbital_kind = 'Orbital') THEN ? ELSE COALESCE(NULLIF(?, ''), orbital_kind) END,
			    pos_x = COALESCE(?, pos_x),
			    pos_y = COALESCE(?, pos_y),
			    pos_z = COALESCE(?, pos_z),
			    safety_status = ?,
			    safety_notes = ?,
			    safety_source = ?,
			    discovered_by = COALESCE(NULLIF(?, ''), discovered_by),
			    last_seen_at = ?
			WHERE id = ?
		`, sysName, orbName, kind, kind, kind, in.PosX, in.PosY, in.PosZ, finalStatus, finalNotes, finalSource, strings.TrimSpace(in.DiscoveredBy), now, exID); err != nil {
			return nil, err
		}
		return m.getOrbitalByID(exID)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	res, err := m.sql.Exec(`
		INSERT INTO intel_orbitals (
			solar_system_id, solar_system_name, orbital_id, orbital_name, orbital_kind,
			pos_x, pos_y, pos_z, safety_status, safety_notes, safety_source,
			discovered_by, first_seen_at, last_seen_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, sysID, nullableString(sysName), orbID, orbName, kind, in.PosX, in.PosY, in.PosZ, candStatus, candNotes, candSource, nullableString(strings.TrimSpace(in.DiscoveredBy)), now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return m.getOrbitalByID(id)
}

func nullableString(s string) *string {
	t := strings.TrimSpace(s)
	if t == "" {
		return nil
	}
	return &t
}

func (m *MemoryDB) UpsertOrbital(in OrbitalInput) (map[string]any, error) {
	m.statsMu.Lock()
	defer m.statsMu.Unlock()
	return m.upsertOrbitalLocked(in)
}

func (m *MemoryDB) UpsertOrbitalsBatch(solarSystemID, solarSystemName, discoveredBy string, items []OrbitalInput) error {
	if strings.TrimSpace(solarSystemID) == "" || len(items) == 0 {
		return nil
	}
	m.statsMu.Lock()
	defer m.statsMu.Unlock()
	for _, it := range items {
		if strings.TrimSpace(it.SolarSystemID) == "" {
			it.SolarSystemID = solarSystemID
		}
		if strings.TrimSpace(it.SolarSystemName) == "" {
			it.SolarSystemName = solarSystemName
		}
		if strings.TrimSpace(it.DiscoveredBy) == "" {
			it.DiscoveredBy = discoveredBy
		}
		if _, err := m.upsertOrbitalLocked(it); err != nil {
			return err
		}
	}
	return nil
}

func (m *MemoryDB) getOrbitalByID(id int64) (map[string]any, error) {
	row := m.sql.QueryRow(`
		SELECT id, solar_system_id, solar_system_name, orbital_id, orbital_name, orbital_kind,
		       pos_x, pos_y, pos_z, safety_status, safety_notes, safety_source,
		       discovered_by, first_seen_at, last_seen_at
		FROM intel_orbitals WHERE id = ?
	`, id)
	var (
		rid                                              int64
		sysID, orbID, orbName, orbKind                   string
		safetyStatus, safetyNotes, safetySource          string
		firstSeen, lastSeen                              string
		sysName, discoveredBy                            sql.NullString
		px, py, pz                                       sql.NullFloat64
	)
	if err := row.Scan(&rid, &sysID, &sysName, &orbID, &orbName, &orbKind, &px, &py, &pz, &safetyStatus, &safetyNotes, &safetySource, &discoveredBy, &firstSeen, &lastSeen); err != nil {
		return nil, err
	}
	return map[string]any{
		"id":                rid,
		"solar_system_id":   sysID,
		"solar_system_name": nullStr(sysName),
		"orbital_id":        orbID,
		"orbital_name":      orbName,
		"orbital_kind":      orbKind,
		"pos_x":             nullFloat(px),
		"pos_y":             nullFloat(py),
		"pos_z":             nullFloat(pz),
		"safety_status":     safetyStatus,
		"safety_notes":      safetyNotes,
		"safety_source":     safetySource,
		"discovered_by":     nullStr(discoveredBy),
		"first_seen_at":     firstSeen,
		"last_seen_at":      lastSeen,
	}, nil
}

// ResolveNearestOrbital finds the closest orbital with stored 3D coordinates in solarSystemID.
func (m *MemoryDB) ResolveNearestOrbital(solarSystemID string, x, y, z float64) (string, string, bool) {
	sysID := strings.TrimSpace(solarSystemID)
	if sysID == "" {
		return "", "", false
	}
	rows, err := m.sql.Query(`
		SELECT orbital_id, orbital_name, pos_x, pos_y, pos_z
		FROM intel_orbitals
		WHERE solar_system_id = ? AND pos_x IS NOT NULL AND pos_y IS NOT NULL AND pos_z IS NOT NULL
	`, sysID)
	if err != nil {
		return "", "", false
	}
	defer rows.Close()

	bestDist := math.Inf(1)
	var bestID, bestName string
	found := false
	for rows.Next() {
		var oid, oname string
		var ox, oy, oz float64
		if err := rows.Scan(&oid, &oname, &ox, &oy, &oz); err != nil {
			continue
		}
		dx := x - ox
		dy := y - oy
		dz := z - oz
		d := math.Sqrt(dx*dx + dy*dy + dz*dz)
		if d < bestDist {
			bestDist = d
			bestID = oid
			bestName = oname
			found = true
		}
	}
	return bestID, bestName, found
}

func (m *MemoryDB) UpsertResource(in ResourceInput) (map[string]any, error) {
	sysID := strings.TrimSpace(in.SolarSystemID)
	resName := strings.TrimSpace(in.ResourceName)
	if sysID == "" || resName == "" {
		return nil, errors.New("solar_system_id and resource_name are required")
	}
	sysName := strings.TrimSpace(in.SolarSystemName)
	if sysName == "" {
		sysName = m.lookupSystemName(sysID)
	}
	orbID := strings.TrimSpace(in.OrbitalID)
	orbName := strings.TrimSpace(in.OrbitalName)
	if orbID != "" && orbName == "" {
		orbName = orbID
	}
	srcType := strings.TrimSpace(in.SourceObjectType)
	cat := strings.ToLower(strings.TrimSpace(in.ResourceCategory))
	if cat == "" || !ValidResourceCategories[cat] {
		cat = ClassifyResourceCategory(resName, srcType, "")
	}
	qtyHint := strings.TrimSpace(in.QuantityHint)
	seenBy := strings.TrimSpace(in.SeenBy)
	notes := strings.TrimSpace(in.Notes)
	now := UTCNow()

	m.statsMu.Lock()
	defer m.statsMu.Unlock()

	var exID int64
	var exSeenBy, exQtyHint, exNotes string
	err := m.sql.QueryRow(`
		SELECT id, seen_by, quantity_hint, notes
		FROM intel_resources
		WHERE solar_system_id = ? AND orbital_id = ? AND resource_name = ? AND source_object_type = ?
	`, sysID, orbID, resName, srcType).Scan(&exID, &exSeenBy, &exQtyHint, &exNotes)

	if err == nil {
		mergedSeen := mergeSeenBy(exSeenBy, seenBy)
		if qtyHint == "" {
			qtyHint = exQtyHint
		}
		if notes == "" {
			notes = exNotes
		}
		if _, err := m.sql.Exec(`
			UPDATE intel_resources
			SET solar_system_name = COALESCE(NULLIF(?, ''), solar_system_name),
			    orbital_name = COALESCE(NULLIF(?, ''), orbital_name),
			    resource_category = ?,
			    quantity_hint = ?,
			    observed_count = observed_count + 1,
			    seen_by = ?,
			    notes = ?,
			    last_seen_at = ?
			WHERE id = ?
		`, sysName, orbName, cat, qtyHint, mergedSeen, notes, now, exID); err != nil {
			return nil, err
		}
		return m.getResourceByID(exID)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	res, err := m.sql.Exec(`
		INSERT INTO intel_resources (
			solar_system_id, solar_system_name, orbital_id, orbital_name,
			resource_name, resource_category, source_object_type, quantity_hint,
			observed_count, seen_by, notes, first_seen_at, last_seen_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?)
	`, sysID, nullableString(sysName), orbID, orbName, resName, cat, srcType, qtyHint, seenBy, notes, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return m.getResourceByID(id)
}

func (m *MemoryDB) getResourceByID(id int64) (map[string]any, error) {
	row := m.sql.QueryRow(`
		SELECT id, solar_system_id, solar_system_name, orbital_id, orbital_name,
		       resource_name, resource_category, source_object_type, quantity_hint,
		       observed_count, seen_by, notes, first_seen_at, last_seen_at
		FROM intel_resources WHERE id = ?
	`, id)
	var (
		rid, obsCount                                      int64
		sysID, orbID, orbName, resName, resCat             string
		srcType, qtyHint, seenBy, notes, firstSeen, lastSeen string
		sysName                                            sql.NullString
	)
	if err := row.Scan(&rid, &sysID, &sysName, &orbID, &orbName, &resName, &resCat, &srcType, &qtyHint, &obsCount, &seenBy, &notes, &firstSeen, &lastSeen); err != nil {
		return nil, err
	}
	return map[string]any{
		"id":                 rid,
		"solar_system_id":    sysID,
		"solar_system_name":  nullStr(sysName),
		"orbital_id":         orbID,
		"orbital_name":       orbName,
		"resource_name":      resName,
		"resource_category":  resCat,
		"source_object_type": srcType,
		"quantity_hint":      qtyHint,
		"observed_count":     obsCount,
		"seen_by":            seenBy,
		"notes":              notes,
		"first_seen_at":      firstSeen,
		"last_seen_at":       lastSeen,
	}, nil
}

func (m *MemoryDB) UpsertNPCSighting(in NPCSightingInput) (map[string]any, error) {
	sysID := strings.TrimSpace(in.SolarSystemID)
	npcType := strings.TrimSpace(in.NPCType)
	if sysID == "" || npcType == "" {
		return nil, errors.New("solar_system_id and npc_type are required")
	}
	sysName := strings.TrimSpace(in.SolarSystemName)
	if sysName == "" && sysID != "*" {
		sysName = m.lookupSystemName(sysID)
	}
	orbID := strings.TrimSpace(in.OrbitalID)
	orbName := strings.TrimSpace(in.OrbitalName)
	if orbID != "" && orbName == "" {
		orbName = orbID
	}
	npcName := strings.TrimSpace(in.NPCName)
	if npcName == "" {
		npcName = npcType
	}
	count := in.CountOnGrid
	if count < 1 {
		count = 1
	}

	defDisp, defSafety, defNotes := DefaultNPCSafety(npcType, in.AttackedPlayer)
	disp := strings.ToLower(strings.TrimSpace(in.Disposition))
	if disp == "" || !ValidNPCDispositions[disp] {
		disp = defDisp
	}
	candStatus := strings.ToLower(strings.TrimSpace(in.SafetyStatus))
	if candStatus == "" || !ValidSafetyStatuses[candStatus] {
		candStatus = defSafety
	}
	candNotes := strings.TrimSpace(in.SafetyNotes)
	if candNotes == "" {
		candNotes = defNotes
	}
	candSource := strings.ToLower(strings.TrimSpace(in.SafetySource))
	if candSource == "" || !ValidSafetySources[candSource] {
		candSource = "auto"
	}
	attackedInt := 0
	if in.AttackedPlayer {
		attackedInt = 1
	}
	seenBy := strings.TrimSpace(in.SeenBy)
	now := UTCNow()

	m.statsMu.Lock()
	defer m.statsMu.Unlock()

	var exID int64
	var exDisp, exStatus, exNotes, exSource, exSeenBy string
	var exMax, exAttacked int
	err := m.sql.QueryRow(`
		SELECT id, disposition, safety_status, safety_notes, safety_source, max_seen_together, attacked_player, seen_by
		FROM intel_npcs
		WHERE solar_system_id = ? AND orbital_id = ? AND npc_type = ?
	`, sysID, orbID, npcType).Scan(&exID, &exDisp, &exStatus, &exNotes, &exSource, &exMax, &exAttacked, &exSeenBy)

	if err == nil {
		finalStatus, finalNotes, finalSource := resolveAutoSafety(exStatus, exNotes, exSource, candStatus, candNotes, candSource)
		finalDisp := exDisp
		if exSource != "operator" || candSource == "operator" {
			if disp == "hostile" || finalDisp == "" || finalDisp == "unknown" || candSource == "operator" {
				finalDisp = disp
			}
		}
		if count > exMax {
			exMax = count
		}
		if attackedInt > exAttacked {
			exAttacked = attackedInt
		}
		mergedSeen := mergeSeenBy(exSeenBy, seenBy)
		if _, err := m.sql.Exec(`
			UPDATE intel_npcs
			SET solar_system_name = COALESCE(NULLIF(?, ''), solar_system_name),
			    orbital_name = COALESCE(NULLIF(?, ''), orbital_name),
			    npc_name = COALESCE(NULLIF(?, ''), npc_name),
			    disposition = ?,
			    safety_status = ?,
			    safety_notes = ?,
			    safety_source = ?,
			    sightings_count = sightings_count + 1,
			    max_seen_together = ?,
			    attacked_player = ?,
			    seen_by = ?,
			    last_seen_at = ?
			WHERE id = ?
		`, sysName, orbName, npcName, finalDisp, finalStatus, finalNotes, finalSource, exMax, exAttacked, mergedSeen, now, exID); err != nil {
			return nil, err
		}
		return m.getNPCByID(exID)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	res, err := m.sql.Exec(`
		INSERT INTO intel_npcs (
			solar_system_id, solar_system_name, orbital_id, orbital_name,
			npc_type, npc_name, disposition, safety_status, safety_notes, safety_source,
			sightings_count, max_seen_together, attacked_player, seen_by, first_seen_at, last_seen_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?, ?)
	`, sysID, nullableString(sysName), orbID, orbName, npcType, npcName, disp, candStatus, candNotes, candSource, count, attackedInt, seenBy, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return m.getNPCByID(id)
}

func (m *MemoryDB) getNPCByID(id int64) (map[string]any, error) {
	row := m.sql.QueryRow(`
		SELECT id, solar_system_id, solar_system_name, orbital_id, orbital_name,
		       npc_type, npc_name, disposition, safety_status, safety_notes, safety_source,
		       sightings_count, max_seen_together, attacked_player, seen_by, first_seen_at, last_seen_at
		FROM intel_npcs WHERE id = ?
	`, id)
	var (
		rid, sightings, maxSeen                           int64
		attacked                                          int
		sysID, orbID, orbName, npcType, npcName, disp     string
		safetyStatus, safetyNotes, safetySource, seenBy   string
		firstSeen, lastSeen                               string
		sysName                                           sql.NullString
	)
	if err := row.Scan(&rid, &sysID, &sysName, &orbID, &orbName, &npcType, &npcName, &disp, &safetyStatus, &safetyNotes, &safetySource, &sightings, &maxSeen, &attacked, &seenBy, &firstSeen, &lastSeen); err != nil {
		return nil, err
	}
	return map[string]any{
		"id":                rid,
		"solar_system_id":   sysID,
		"solar_system_name": nullStr(sysName),
		"orbital_id":        orbID,
		"orbital_name":      orbName,
		"npc_type":          npcType,
		"npc_name":          npcName,
		"disposition":       disp,
		"safety_status":     safetyStatus,
		"safety_notes":      safetyNotes,
		"safety_source":     safetySource,
		"sightings_count":   sightings,
		"max_seen_together": maxSeen,
		"attacked_player":   attacked != 0,
		"seen_by":           seenBy,
		"first_seen_at":     firstSeen,
		"last_seen_at":      lastSeen,
	}, nil
}

func (m *MemoryDB) UpsertRift(in RiftInput) (map[string]any, bool, error) {
	sysID := strings.TrimSpace(in.SolarSystemID)
	riftName := strings.TrimSpace(in.RiftName)
	riftID := strings.TrimSpace(in.RiftID)
	if riftID == "" {
		riftID = riftName
	}
	if riftName == "" {
		riftName = riftID
	}
	if sysID == "" || riftID == "" {
		return nil, false, errors.New("solar_system_id and rift_id (or rift_name) are required")
	}
	sysName := strings.TrimSpace(in.SolarSystemName)
	if sysName == "" {
		sysName = m.lookupSystemName(sysID)
	}
	orbID := strings.TrimSpace(in.OrbitalID)
	orbName := strings.TrimSpace(in.OrbitalName)
	if orbID != "" && orbName == "" {
		orbName = orbID
	}
	riftType := strings.TrimSpace(in.RiftType)
	if riftType == "" {
		riftType = "Rift"
	}
	status := strings.ToLower(strings.TrimSpace(in.Status))
	if status == "" || !ValidRiftStatuses[status] {
		status = "active"
	}
	candStatus := strings.ToLower(strings.TrimSpace(in.SafetyStatus))
	if candStatus == "" || !ValidSafetyStatuses[candStatus] {
		candStatus = "caution"
	}
	candNotes := strings.TrimSpace(in.SafetyNotes)
	candSource := strings.ToLower(strings.TrimSpace(in.SafetySource))
	if candSource == "" || !ValidSafetySources[candSource] {
		candSource = "auto"
	}
	seenBy := strings.TrimSpace(in.SeenBy)
	notes := strings.TrimSpace(in.Notes)
	now := UTCNow()

	m.statsMu.Lock()
	defer m.statsMu.Unlock()

	var exID int64
	var exStatus, exNotes, exSource, exSeenBy, exRiftNotes string
	err := m.sql.QueryRow(`
		SELECT id, safety_status, safety_notes, safety_source, seen_by, notes
		FROM intel_rifts
		WHERE solar_system_id = ? AND rift_id = ?
	`, sysID, riftID).Scan(&exID, &exStatus, &exNotes, &exSource, &exSeenBy, &exRiftNotes)

	if err == nil {
		finalSafety, finalSafetyNotes, finalSource := resolveAutoSafety(exStatus, exNotes, exSource, candStatus, candNotes, candSource)
		mergedSeen := mergeSeenBy(exSeenBy, seenBy)
		if notes == "" {
			notes = exRiftNotes
		}
		if _, err := m.sql.Exec(`
			UPDATE intel_rifts
			SET solar_system_name = COALESCE(NULLIF(?, ''), solar_system_name),
			    orbital_id = COALESCE(NULLIF(?, ''), orbital_id),
			    orbital_name = COALESCE(NULLIF(?, ''), orbital_name),
			    rift_name = COALESCE(NULLIF(?, ''), rift_name),
			    rift_type = COALESCE(NULLIF(?, ''), rift_type),
			    status = ?,
			    destination_system_id = COALESCE(NULLIF(?, ''), destination_system_id),
			    destination_system_name = COALESCE(NULLIF(?, ''), destination_system_name),
			    safety_status = ?,
			    safety_notes = ?,
			    safety_source = ?,
			    pos_x = COALESCE(?, pos_x),
			    pos_y = COALESCE(?, pos_y),
			    pos_z = COALESCE(?, pos_z),
			    distance_m = COALESCE(?, distance_m),
			    seen_by = ?,
			    notes = ?,
			    last_seen_at = ?
			WHERE id = ?
		`, sysName, orbID, orbName, riftName, riftType, status,
			strings.TrimSpace(in.DestinationSystemID), strings.TrimSpace(in.DestinationSystemName),
			finalSafety, finalSafetyNotes, finalSource,
			in.PosX, in.PosY, in.PosZ, in.DistanceM, mergedSeen, notes, now, exID); err != nil {
			return nil, false, err
		}
		rec, err := m.getRiftByID(exID)
		return rec, false, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, false, err
	}

	res, err := m.sql.Exec(`
		INSERT INTO intel_rifts (
			solar_system_id, solar_system_name, orbital_id, orbital_name,
			rift_id, rift_name, rift_type, status,
			destination_system_id, destination_system_name,
			safety_status, safety_notes, safety_source,
			pos_x, pos_y, pos_z, distance_m, seen_by, notes,
			first_seen_at, last_seen_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, sysID, nullableString(sysName), orbID, orbName,
		riftID, riftName, riftType, status,
		nullableString(in.DestinationSystemID), nullableString(in.DestinationSystemName),
		candStatus, candNotes, candSource,
		in.PosX, in.PosY, in.PosZ, in.DistanceM, seenBy, notes, now, now)
	if err != nil {
		return nil, false, err
	}
	id, _ := res.LastInsertId()
	rec, err := m.getRiftByID(id)
	return rec, true, err
}

func (m *MemoryDB) getRiftByID(id int64) (map[string]any, error) {
	row := m.sql.QueryRow(`
		SELECT id, solar_system_id, solar_system_name, orbital_id, orbital_name,
		       rift_id, rift_name, rift_type, status,
		       destination_system_id, destination_system_name,
		       safety_status, safety_notes, safety_source,
		       pos_x, pos_y, pos_z, distance_m, seen_by, notes,
		       first_seen_at, last_seen_at
		FROM intel_rifts WHERE id = ?
	`, id)
	var (
		rid                                                    int64
		sysID, orbID, orbName, riftID, riftName, riftType      string
		status, safetyStatus, safetyNotes, safetySource        string
		seenBy, notes, firstSeen, lastSeen                     string
		sysName, destSysID, destSysName                        sql.NullString
		px, py, pz, distM                                      sql.NullFloat64
	)
	if err := row.Scan(&rid, &sysID, &sysName, &orbID, &orbName, &riftID, &riftName, &riftType, &status,
		&destSysID, &destSysName, &safetyStatus, &safetyNotes, &safetySource,
		&px, &py, &pz, &distM, &seenBy, &notes, &firstSeen, &lastSeen); err != nil {
		return nil, err
	}
	return map[string]any{
		"id":                      rid,
		"solar_system_id":         sysID,
		"solar_system_name":       nullStr(sysName),
		"orbital_id":              orbID,
		"orbital_name":            orbName,
		"rift_id":                 riftID,
		"rift_name":               riftName,
		"rift_type":               riftType,
		"status":                  status,
		"destination_system_id":   nullStr(destSysID),
		"destination_system_name": nullStr(destSysName),
		"safety_status":           safetyStatus,
		"safety_notes":            safetyNotes,
		"safety_source":           safetySource,
		"pos_x":                   nullFloat(px),
		"pos_y":                   nullFloat(py),
		"pos_z":                   nullFloat(pz),
		"distance_m":              nullFloat(distM),
		"seen_by":                 seenBy,
		"notes":                   notes,
		"first_seen_at":           firstSeen,
		"last_seen_at":            lastSeen,
	}, nil
}

// UpdateIntelSafety sets or overrides the safety status and notes of any safety-tracked entity.
func (m *MemoryDB) UpdateIntelSafety(entityType, entityID, safetyStatus, safetyNotes, safetySource string) (map[string]any, error) {
	etype := strings.ToLower(strings.TrimSpace(entityType))
	eid := strings.TrimSpace(entityID)
	status := strings.ToLower(strings.TrimSpace(safetyStatus))
	notes := strings.TrimSpace(safetyNotes)
	source := strings.ToLower(strings.TrimSpace(safetySource))
	if source == "" {
		source = "operator"
	}
	if eid == "" {
		return nil, errors.New("entity id is required")
	}
	if !ValidSafetyStatuses[status] {
		return nil, fmt.Errorf("invalid safety_status %q", safetyStatus)
	}
	if !ValidSafetySources[source] {
		return nil, fmt.Errorf("invalid safety_source %q", safetySource)
	}

	m.statsMu.Lock()
	defer m.statsMu.Unlock()

	now := UTCNow()
	switch etype {
	case "system", "systems":
		res, err := m.sql.Exec(`
			UPDATE systems
			SET safety_status = ?, safety_notes = ?, safety_source = ?, last_seen_at = ?
			WHERE solar_system_id = ?
		`, status, notes, source, now, eid)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, nil
		}
		return map[string]any{
			"entity_type":   "system",
			"entity_id":     eid,
			"safety_status": status,
			"safety_notes":  notes,
			"safety_source": source,
		}, nil

	case "orbital", "orbitals", "location", "locations":
		numID, parseErr := strconv.ParseInt(eid, 10, 64)
		var res sql.Result
		var err error
		if parseErr == nil {
			res, err = m.sql.Exec(`
				UPDATE intel_orbitals
				SET safety_status = ?, safety_notes = ?, safety_source = ?, last_seen_at = ?
				WHERE id = ? OR orbital_id = ?
			`, status, notes, source, now, numID, eid)
		} else {
			res, err = m.sql.Exec(`
				UPDATE intel_orbitals
				SET safety_status = ?, safety_notes = ?, safety_source = ?, last_seen_at = ?
				WHERE orbital_id = ?
			`, status, notes, source, now, eid)
		}
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, nil
		}
		if parseErr == nil {
			if rec, err := m.getOrbitalByID(numID); err == nil {
				return rec, nil
			}
		}
		return map[string]any{
			"entity_type":   "orbital",
			"entity_id":     eid,
			"safety_status": status,
			"safety_notes":  notes,
			"safety_source": source,
		}, nil

	case "npc", "npcs":
		numID, parseErr := strconv.ParseInt(eid, 10, 64)
		var res sql.Result
		var err error
		if parseErr == nil {
			res, err = m.sql.Exec(`
				UPDATE intel_npcs
				SET safety_status = ?, safety_notes = ?, safety_source = ?, last_seen_at = ?
				WHERE id = ?
			`, status, notes, source, now, numID)
		} else {
			res, err = m.sql.Exec(`
				UPDATE intel_npcs
				SET safety_status = ?, safety_notes = ?, safety_source = ?, last_seen_at = ?
				WHERE LOWER(npc_type) = LOWER(?)
			`, status, notes, source, now, eid)
		}
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, nil
		}
		if parseErr == nil {
			if rec, err := m.getNPCByID(numID); err == nil {
				return rec, nil
			}
		}
		return map[string]any{
			"entity_type":   "npc",
			"entity_id":     eid,
			"safety_status": status,
			"safety_notes":  notes,
			"safety_source": source,
		}, nil

	case "rift", "rifts":
		numID, parseErr := strconv.ParseInt(eid, 10, 64)
		var res sql.Result
		var err error
		if parseErr == nil {
			res, err = m.sql.Exec(`
				UPDATE intel_rifts
				SET safety_status = ?, safety_notes = ?, safety_source = ?, last_seen_at = ?
				WHERE id = ? OR rift_id = ?
			`, status, notes, source, now, numID, eid)
		} else {
			res, err = m.sql.Exec(`
				UPDATE intel_rifts
				SET safety_status = ?, safety_notes = ?, safety_source = ?, last_seen_at = ?
				WHERE rift_id = ?
			`, status, notes, source, now, eid)
		}
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, nil
		}
		if parseErr == nil {
			if rec, err := m.getRiftByID(numID); err == nil {
				return rec, nil
			}
		}
		return map[string]any{
			"entity_type":   "rift",
			"entity_id":     eid,
			"safety_status": status,
			"safety_notes":  notes,
			"safety_source": source,
		}, nil

	case "structure", "structures":
		res, err := m.sql.Exec(`
			UPDATE structures
			SET safety_status = ?, safety_notes = ?, safety_source = ?, last_seen_at = ?
			WHERE structure_id = ?
		`, status, notes, source, now, eid)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, nil
		}
		return map[string]any{
			"entity_type":   "structure",
			"entity_id":     eid,
			"safety_status": status,
			"safety_notes":  notes,
			"safety_source": source,
		}, nil

	default:
		return nil, fmt.Errorf("unsupported entity_type %q", entityType)
	}
}

// UpdateRift updates mutable rift fields (status, destination, orbital_name, safety, notes).
func (m *MemoryDB) UpdateRift(id int64, patch map[string]any) (map[string]any, error) {
	m.statsMu.Lock()
	defer m.statsMu.Unlock()

	existing, err := m.getRiftByID(id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	getStr := func(k, def string) string {
		if v, ok := patch[k].(string); ok {
			return strings.TrimSpace(v)
		}
		return def
	}

	status := strings.ToLower(getStr("status", existing["status"].(string)))
	if !ValidRiftStatuses[status] {
		return nil, fmt.Errorf("invalid rift status %q", status)
	}
	safety := strings.ToLower(getStr("safety_status", existing["safety_status"].(string)))
	if !ValidSafetyStatuses[safety] {
		return nil, fmt.Errorf("invalid safety_status %q", safety)
	}
	safetyNotes := getStr("safety_notes", existing["safety_notes"].(string))
	safetySource := existing["safety_source"].(string)
	if _, ok := patch["safety_status"]; ok || patch["safety_notes"] != nil {
		safetySource = getStr("safety_source", "operator")
		if !ValidSafetySources[safetySource] {
			safetySource = "operator"
		}
	}

	destID := ""
	if v, ok := existing["destination_system_id"].(string); ok {
		destID = v
	}
	if _, exists := patch["destination_system_id"]; exists {
		destID = getStr("destination_system_id", "")
	}
	destName := ""
	if v, ok := existing["destination_system_name"].(string); ok {
		destName = v
	}
	if _, exists := patch["destination_system_name"]; exists {
		destName = getStr("destination_system_name", "")
	}
	orbName := getStr("orbital_name", existing["orbital_name"].(string))
	notes := getStr("notes", existing["notes"].(string))
	now := UTCNow()

	if _, err := m.sql.Exec(`
		UPDATE intel_rifts
		SET status = ?, destination_system_id = ?, destination_system_name = ?,
		    orbital_name = ?, safety_status = ?, safety_notes = ?, safety_source = ?,
		    notes = ?, last_seen_at = ?
		WHERE id = ?
	`, status, nullableString(destID), nullableString(destName), orbName, safety, safetyNotes, safetySource, notes, now, id); err != nil {
		return nil, err
	}
	return m.getRiftByID(id)
}

// DeleteIntelItem deletes an item from orbitals, resources, npcs, rifts, or structures.
func (m *MemoryDB) DeleteIntelItem(dataType, id string) (bool, error) {
	dt := strings.ToLower(strings.TrimSpace(dataType))
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return false, errors.New("id is required")
	}
	var res sql.Result
	var err error
	switch dt {
	case "orbitals", "orbital":
		numID, pErr := strconv.ParseInt(cleanID, 10, 64)
		if pErr != nil {
			return false, errors.New("invalid orbital id")
		}
		res, err = m.sql.Exec(`DELETE FROM intel_orbitals WHERE id = ?`, numID)
	case "resources", "resource":
		numID, pErr := strconv.ParseInt(cleanID, 10, 64)
		if pErr != nil {
			return false, errors.New("invalid resource id")
		}
		res, err = m.sql.Exec(`DELETE FROM intel_resources WHERE id = ?`, numID)
	case "npcs", "npc":
		numID, pErr := strconv.ParseInt(cleanID, 10, 64)
		if pErr != nil {
			return false, errors.New("invalid npc id")
		}
		res, err = m.sql.Exec(`DELETE FROM intel_npcs WHERE id = ?`, numID)
	case "rifts", "rift":
		numID, pErr := strconv.ParseInt(cleanID, 10, 64)
		if pErr != nil {
			return false, errors.New("invalid rift id")
		}
		res, err = m.sql.Exec(`DELETE FROM intel_rifts WHERE id = ?`, numID)
	case "structures", "structure":
		res, err = m.sql.Exec(`DELETE FROM structures WHERE structure_id = ?`, cleanID)
	default:
		return false, fmt.Errorf("delete not supported for intel type %q", dataType)
	}
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// IntelQuery specifies pagination, sorting, and filtering for Galactic Intel queries.
type IntelQuery struct {
	Page         int
	PageSize     int
	SortBy       string
	SortDir      string
	Query        string
	System       string
	Orbital      string
	Safety       string
	Kind         string
	Category     string
	Disposition  string
	Status       string
	Owned        string
	EntityType   string
	HasRifts     string
	AttackedOnly string
}

// IntelPage represents a paginated, sorted, filtered Galactic Intel response.
type IntelPage struct {
	Type       string           `json:"type"`
	Items      []map[string]any `json:"items"`
	Total      int              `json:"total"`
	Page       int              `json:"page"`
	PageSize   int              `json:"page_size"`
	TotalPages int              `json:"total_pages"`
	SortBy     string           `json:"sort_by"`
	SortDir    string           `json:"sort_dir"`
	Facets     map[string]any   `json:"facets"`
}

func normalizeIntelPagination(q IntelQuery) (int, int, string) {
	page := q.Page
	if page < 1 {
		page = 1
	}
	pageSize := q.PageSize
	if pageSize <= 0 {
		pageSize = 25
	}
	if pageSize > 200 {
		pageSize = 200
	}
	dir := strings.ToLower(strings.TrimSpace(q.SortDir))
	if dir != "asc" && dir != "desc" {
		dir = "desc"
	}
	return page, pageSize, dir
}

func computeTotalPages(total, pageSize int) int {
	if total <= 0 || pageSize <= 0 {
		return 1
	}
	return (total + pageSize - 1) / pageSize
}

func (m *MemoryDB) QueryIntel(dataType string, q IntelQuery) (*IntelPage, error) {
	dt := strings.ToLower(strings.TrimSpace(dataType))
	if !ValidIntelTypes[dt] {
		return nil, fmt.Errorf("invalid intel type %q", dataType)
	}
	page, pageSize, sortDir := normalizeIntelPagination(q)
	dirSQL := "DESC"
	if sortDir == "asc" {
		dirSQL = "ASC"
	}

	var clauses []string
	var args []any
	addLike := func(exprs []string, term string) {
		t := strings.TrimSpace(term)
		if t == "" {
			return
		}
		like := "%" + t + "%"
		parts := make([]string, len(exprs))
		for i, e := range exprs {
			parts[i] = e + " LIKE ?"
			args = append(args, like)
		}
		clauses = append(clauses, "("+strings.Join(parts, " OR ")+")")
	}

	buildWhere := func() string {
		if len(clauses) == 0 {
			return ""
		}
		return "WHERE " + strings.Join(clauses, " AND ")
	}

	switch dt {
	case "systems":
		sortCols := map[string]string{
			"solar_system_name":  "COALESCE(s.solar_system_name, s.solar_system_id)",
			"solar_system_id":    "s.solar_system_id",
			"region_name":        "COALESCE(s.region_name, '')",
			"spectral_class":     "COALESCE(s.spectral_class, '')",
			"resource_potential": "COALESCE(s.resource_potential, -1)",
			"infestation_index":  "COALESCE(s.infestation_index, -1)",
			"safety_status":      "s.safety_status",
			"orbitals_count":     "orbitals_count",
			"resources_count":    "resources_count",
			"npcs_count":         "npcs_count",
			"rifts_count":        "rifts_count",
			"structures_count":   "structures_count",
			"discovered_by":      "COALESCE(s.discovered_by, '')",
			"last_seen_at":       "s.last_seen_at",
		}
		sortKey := strings.TrimSpace(q.SortBy)
		sortExpr, ok := sortCols[sortKey]
		if !ok {
			sortKey = "last_seen_at"
			sortExpr = sortCols[sortKey]
		}

		if sys := strings.TrimSpace(q.System); sys != "" && sys != "all" {
			clauses = append(clauses, "(s.solar_system_id = ? OR LOWER(COALESCE(s.solar_system_name,'')) = LOWER(?))")
			args = append(args, sys, sys)
		}
		if saf := strings.ToLower(strings.TrimSpace(q.Safety)); saf != "" && saf != "all" {
			clauses = append(clauses, "s.safety_status = ?")
			args = append(args, saf)
		}
		if strings.EqualFold(strings.TrimSpace(q.HasRifts), "true") || strings.TrimSpace(q.HasRifts) == "1" {
			clauses = append(clauses, "COALESCE(rf.cnt, 0) > 0")
		}
		addLike([]string{"s.solar_system_name", "s.solar_system_id", "COALESCE(s.region_name,'')", "COALESCE(s.resource_label,'')", "COALESCE(s.infestation_label,'')", "COALESCE(s.discovered_by,'')", "COALESCE(s.safety_notes,'')"}, q.Query)

		baseFrom := `
			FROM systems s
			LEFT JOIN (SELECT solar_system_id, COUNT(*) AS cnt FROM intel_orbitals GROUP BY solar_system_id) ob ON ob.solar_system_id = s.solar_system_id
			LEFT JOIN (SELECT solar_system_id, COUNT(*) AS cnt FROM intel_resources GROUP BY solar_system_id) rs ON rs.solar_system_id = s.solar_system_id
			LEFT JOIN (SELECT solar_system_id, COUNT(*) AS cnt FROM intel_npcs GROUP BY solar_system_id) np ON np.solar_system_id = s.solar_system_id
			LEFT JOIN (SELECT solar_system_id, COUNT(*) AS cnt FROM intel_rifts WHERE status = 'active' GROUP BY solar_system_id) rf ON rf.solar_system_id = s.solar_system_id
			LEFT JOIN (SELECT solar_system_id, COUNT(*) AS cnt FROM structures GROUP BY solar_system_id) st ON st.solar_system_id = s.solar_system_id
		`
		where := buildWhere()
		var total int
		if err := m.sql.QueryRow("SELECT COUNT(*) "+baseFrom+" "+where, args...).Scan(&total); err != nil {
			return nil, err
		}
		totalPages := computeTotalPages(total, pageSize)
		if page > totalPages {
			page = totalPages
		}
		offset := (page - 1) * pageSize

		queryArgs := append(append([]any{}, args...), pageSize, offset)
		rows, err := m.sql.Query(fmt.Sprintf(`
			SELECT
				s.solar_system_id, s.solar_system_name, s.resource_label, s.resource_potential,
				s.infestation_label, s.infestation_index, s.crude_label, s.composition_json,
				s.discovered_by, s.first_seen_at, s.last_seen_at,
				s.region_name, s.spectral_class, s.planet_count, s.moon_count, s.asteroid_belt_count,
				s.safety_status, s.safety_notes, s.safety_source,
				COALESCE(ob.cnt, 0) AS orbitals_count,
				COALESCE(rs.cnt, 0) AS resources_count,
				COALESCE(np.cnt, 0) AS npcs_count,
				COALESCE(rf.cnt, 0) AS rifts_count,
				COALESCE(st.cnt, 0) AS structures_count
			%s %s
			ORDER BY %s %s, s.solar_system_id ASC
			LIMIT ? OFFSET ?
		`, baseFrom, where, sortExpr, dirSQL), queryArgs...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		items := make([]map[string]any, 0)
		for rows.Next() {
			var (
				sysID, compJSON, firstSeen, lastSeen                         string
				safetyStatus, safetyNotes, safetySource                      string
				sysName, resLbl, infLbl, crudeLbl, discoveredBy              sql.NullString
				regionName, spectralClass                                    sql.NullString
				resPot, infIdx, planetCount, moonCount, beltCount            sql.NullInt64
				orbCnt, resCnt, npcCnt, riftCnt, strCnt                      int
			)
			if err := rows.Scan(
				&sysID, &sysName, &resLbl, &resPot,
				&infLbl, &infIdx, &crudeLbl, &compJSON,
				&discoveredBy, &firstSeen, &lastSeen,
				&regionName, &spectralClass, &planetCount, &moonCount, &beltCount,
				&safetyStatus, &safetyNotes, &safetySource,
				&orbCnt, &resCnt, &npcCnt, &riftCnt, &strCnt,
			); err != nil {
				return nil, err
			}
			var comp []any
			if err := json.Unmarshal([]byte(compJSON), &comp); err != nil || comp == nil {
				comp = []any{}
			}
			items = append(items, map[string]any{
				"solar_system_id":     sysID,
				"solar_system_name":   nullStr(sysName),
				"resource_label":      nullStr(resLbl),
				"resource_potential":  nullInt(resPot),
				"infestation_label":   nullStr(infLbl),
				"infestation_index":   nullInt(infIdx),
				"crude_label":         nullStr(crudeLbl),
				"composition":         comp,
				"discovered_by":       nullStr(discoveredBy),
				"first_seen_at":       firstSeen,
				"last_seen_at":        lastSeen,
				"region_name":         nullStr(regionName),
				"spectral_class":      nullStr(spectralClass),
				"planet_count":        nullInt(planetCount),
				"moon_count":          nullInt(moonCount),
				"asteroid_belt_count": nullInt(beltCount),
				"safety_status":       safetyStatus,
				"safety_notes":        safetyNotes,
				"safety_source":       safetySource,
				"orbitals_count":      orbCnt,
				"resources_count":     resCnt,
				"npcs_count":          npcCnt,
				"rifts_count":         riftCnt,
				"structures_count":    strCnt,
			})
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return &IntelPage{
			Type: dt, Items: items, Total: total, Page: page, PageSize: pageSize,
			TotalPages: totalPages, SortBy: sortKey, SortDir: sortDir,
			Facets: map[string]any{"safety_statuses": sortedKeys(ValidSafetyStatuses)},
		}, nil

	case "orbitals":
		sortCols := map[string]string{
			"orbital_name":      "o.orbital_name",
			"orbital_kind":      "o.orbital_kind",
			"solar_system_name": "COALESCE(o.solar_system_name, o.solar_system_id)",
			"safety_status":     "o.safety_status",
			"resources_count":   "resources_count",
			"npcs_count":        "npcs_count",
			"rifts_count":       "rifts_count",
			"discovered_by":     "COALESCE(o.discovered_by, '')",
			"last_seen_at":      "o.last_seen_at",
		}
		sortKey := strings.TrimSpace(q.SortBy)
		sortExpr, ok := sortCols[sortKey]
		if !ok {
			sortKey = "last_seen_at"
			sortExpr = sortCols[sortKey]
		}
		if sys := strings.TrimSpace(q.System); sys != "" && sys != "all" {
			clauses = append(clauses, "(o.solar_system_id = ? OR LOWER(COALESCE(o.solar_system_name,'')) = LOWER(?))")
			args = append(args, sys, sys)
		}
		if kind := strings.TrimSpace(q.Kind); kind != "" && kind != "all" {
			clauses = append(clauses, "LOWER(o.orbital_kind) = LOWER(?)")
			args = append(args, kind)
		}
		if saf := strings.ToLower(strings.TrimSpace(q.Safety)); saf != "" && saf != "all" {
			clauses = append(clauses, "o.safety_status = ?")
			args = append(args, saf)
		}
		if orb := strings.TrimSpace(q.Orbital); orb != "" {
			clauses = append(clauses, "(o.orbital_id = ? OR LOWER(o.orbital_name) LIKE LOWER(?))")
			args = append(args, orb, "%"+orb+"%")
		}
		addLike([]string{"o.orbital_name", "o.orbital_id", "o.orbital_kind", "COALESCE(o.solar_system_name,'')", "o.solar_system_id", "o.safety_notes", "COALESCE(o.discovered_by,'')"}, q.Query)

		baseFrom := `
			FROM intel_orbitals o
			LEFT JOIN (SELECT solar_system_id, orbital_id, COUNT(*) AS cnt FROM intel_resources WHERE orbital_id != '' GROUP BY solar_system_id, orbital_id) rs
			  ON rs.solar_system_id = o.solar_system_id AND rs.orbital_id = o.orbital_id
			LEFT JOIN (SELECT solar_system_id, orbital_id, COUNT(*) AS cnt FROM intel_npcs WHERE orbital_id != '' GROUP BY solar_system_id, orbital_id) np
			  ON np.solar_system_id = o.solar_system_id AND np.orbital_id = o.orbital_id
			LEFT JOIN (SELECT solar_system_id, orbital_id, COUNT(*) AS cnt FROM intel_rifts WHERE status = 'active' AND orbital_id != '' GROUP BY solar_system_id, orbital_id) rf
			  ON rf.solar_system_id = o.solar_system_id AND rf.orbital_id = o.orbital_id
		`
		where := buildWhere()
		var total int
		if err := m.sql.QueryRow("SELECT COUNT(*) "+baseFrom+" "+where, args...).Scan(&total); err != nil {
			return nil, err
		}
		totalPages := computeTotalPages(total, pageSize)
		if page > totalPages {
			page = totalPages
		}
		offset := (page - 1) * pageSize

		queryArgs := append(append([]any{}, args...), pageSize, offset)
		rows, err := m.sql.Query(fmt.Sprintf(`
			SELECT
				o.id, o.solar_system_id, o.solar_system_name, o.orbital_id, o.orbital_name, o.orbital_kind,
				o.pos_x, o.pos_y, o.pos_z, o.safety_status, o.safety_notes, o.safety_source,
				o.discovered_by, o.first_seen_at, o.last_seen_at,
				COALESCE(rs.cnt, 0) AS resources_count,
				COALESCE(np.cnt, 0) AS npcs_count,
				COALESCE(rf.cnt, 0) AS rifts_count
			%s %s
			ORDER BY %s %s, o.id DESC
			LIMIT ? OFFSET ?
		`, baseFrom, where, sortExpr, dirSQL), queryArgs...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		items := make([]map[string]any, 0)
		for rows.Next() {
			var (
				id                                         int64
				sysID, orbID, orbName, orbKind             string
				safetyStatus, safetyNotes, safetySource    string
				firstSeen, lastSeen                        string
				sysName, discoveredBy                      sql.NullString
				px, py, pz                                 sql.NullFloat64
				resCnt, npcCnt, riftCnt                    int
			)
			if err := rows.Scan(
				&id, &sysID, &sysName, &orbID, &orbName, &orbKind,
				&px, &py, &pz, &safetyStatus, &safetyNotes, &safetySource,
				&discoveredBy, &firstSeen, &lastSeen,
				&resCnt, &npcCnt, &riftCnt,
			); err != nil {
				return nil, err
			}
			items = append(items, map[string]any{
				"id":                id,
				"solar_system_id":   sysID,
				"solar_system_name": nullStr(sysName),
				"orbital_id":        orbID,
				"orbital_name":      orbName,
				"orbital_kind":      orbKind,
				"pos_x":             nullFloat(px),
				"pos_y":             nullFloat(py),
				"pos_z":             nullFloat(pz),
				"safety_status":     safetyStatus,
				"safety_notes":      safetyNotes,
				"safety_source":     safetySource,
				"discovered_by":     nullStr(discoveredBy),
				"first_seen_at":     firstSeen,
				"last_seen_at":      lastSeen,
				"resources_count":   resCnt,
				"npcs_count":        npcCnt,
				"rifts_count":       riftCnt,
			})
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}

		kindsRows, err := m.sql.Query(`SELECT DISTINCT orbital_kind FROM intel_orbitals WHERE orbital_kind != '' ORDER BY orbital_kind`)
		kinds := []string{}
		if err == nil {
			for kindsRows.Next() {
				var k string
				if kindsRows.Scan(&k) == nil {
					kinds = append(kinds, k)
				}
			}
			_ = kindsRows.Close()
		}
		return &IntelPage{
			Type: dt, Items: items, Total: total, Page: page, PageSize: pageSize,
			TotalPages: totalPages, SortBy: sortKey, SortDir: sortDir,
			Facets: map[string]any{"kinds": kinds, "safety_statuses": sortedKeys(ValidSafetyStatuses)},
		}, nil

	case "resources":
		sortCols := map[string]string{
			"resource_name":      "r.resource_name",
			"resource_category":  "r.resource_category",
			"source_object_type": "r.source_object_type",
			"solar_system_name":  "COALESCE(r.solar_system_name, r.solar_system_id)",
			"orbital_name":       "r.orbital_name",
			"observed_count":     "r.observed_count",
			"seen_by":            "r.seen_by",
			"last_seen_at":       "r.last_seen_at",
		}
		sortKey := strings.TrimSpace(q.SortBy)
		sortExpr, ok := sortCols[sortKey]
		if !ok {
			sortKey = "last_seen_at"
			sortExpr = sortCols[sortKey]
		}
		if sys := strings.TrimSpace(q.System); sys != "" && sys != "all" {
			clauses = append(clauses, "(r.solar_system_id = ? OR LOWER(COALESCE(r.solar_system_name,'')) = LOWER(?))")
			args = append(args, sys, sys)
		}
		if orb := strings.TrimSpace(q.Orbital); orb != "" {
			clauses = append(clauses, "(r.orbital_id = ? OR LOWER(r.orbital_name) LIKE LOWER(?))")
			args = append(args, orb, "%"+orb+"%")
		}
		if cat := strings.ToLower(strings.TrimSpace(q.Category)); cat != "" && cat != "all" {
			clauses = append(clauses, "r.resource_category = ?")
			args = append(args, cat)
		}
		addLike([]string{"r.resource_name", "r.resource_category", "r.source_object_type", "r.orbital_name", "COALESCE(r.solar_system_name,'')", "r.solar_system_id", "r.seen_by", "r.notes"}, q.Query)

		where := buildWhere()
		var total int
		if err := m.sql.QueryRow("SELECT COUNT(*) FROM intel_resources r "+where, args...).Scan(&total); err != nil {
			return nil, err
		}
		totalPages := computeTotalPages(total, pageSize)
		if page > totalPages {
			page = totalPages
		}
		offset := (page - 1) * pageSize

		queryArgs := append(append([]any{}, args...), pageSize, offset)
		rows, err := m.sql.Query(fmt.Sprintf(`
			SELECT r.id, r.solar_system_id, r.solar_system_name, r.orbital_id, r.orbital_name,
			       r.resource_name, r.resource_category, r.source_object_type, r.quantity_hint,
			       r.observed_count, r.seen_by, r.notes, r.first_seen_at, r.last_seen_at
			FROM intel_resources r %s
			ORDER BY %s %s, r.id DESC
			LIMIT ? OFFSET ?
		`, where, sortExpr, dirSQL), queryArgs...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		items := make([]map[string]any, 0)
		for rows.Next() {
			var (
				id, obsCount                                       int64
				sysID, orbID, orbName, resName, resCat             string
				srcType, qtyHint, seenBy, notes, firstSeen, lastSeen string
				sysName                                            sql.NullString
			)
			if err := rows.Scan(&id, &sysID, &sysName, &orbID, &orbName, &resName, &resCat, &srcType, &qtyHint, &obsCount, &seenBy, &notes, &firstSeen, &lastSeen); err != nil {
				return nil, err
			}
			items = append(items, map[string]any{
				"id":                 id,
				"solar_system_id":    sysID,
				"solar_system_name":  nullStr(sysName),
				"orbital_id":         orbID,
				"orbital_name":       orbName,
				"resource_name":      resName,
				"resource_category":  resCat,
				"source_object_type": srcType,
				"quantity_hint":      qtyHint,
				"observed_count":     obsCount,
				"seen_by":            seenBy,
				"notes":              notes,
				"first_seen_at":      firstSeen,
				"last_seen_at":       lastSeen,
			})
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return &IntelPage{
			Type: dt, Items: items, Total: total, Page: page, PageSize: pageSize,
			TotalPages: totalPages, SortBy: sortKey, SortDir: sortDir,
			Facets: map[string]any{"categories": sortedKeys(ValidResourceCategories)},
		}, nil

	case "npcs":
		sortCols := map[string]string{
			"npc_type":          "n.npc_type",
			"npc_name":          "n.npc_name",
			"disposition":       "n.disposition",
			"safety_status":     "n.safety_status",
			"solar_system_name": "COALESCE(n.solar_system_name, n.solar_system_id)",
			"orbital_name":      "n.orbital_name",
			"sightings_count":   "n.sightings_count",
			"max_seen_together": "n.max_seen_together",
			"attacked_player":   "n.attacked_player",
			"last_seen_at":      "n.last_seen_at",
		}
		sortKey := strings.TrimSpace(q.SortBy)
		sortExpr, ok := sortCols[sortKey]
		if !ok {
			sortKey = "last_seen_at"
			sortExpr = sortCols[sortKey]
		}
		if sys := strings.TrimSpace(q.System); sys != "" && sys != "all" {
			clauses = append(clauses, "(n.solar_system_id = ? OR LOWER(COALESCE(n.solar_system_name,'')) = LOWER(?))")
			args = append(args, sys, sys)
		}
		if orb := strings.TrimSpace(q.Orbital); orb != "" {
			clauses = append(clauses, "(n.orbital_id = ? OR LOWER(n.orbital_name) LIKE LOWER(?))")
			args = append(args, orb, "%"+orb+"%")
		}
		if disp := strings.ToLower(strings.TrimSpace(q.Disposition)); disp != "" && disp != "all" {
			clauses = append(clauses, "n.disposition = ?")
			args = append(args, disp)
		}
		if saf := strings.ToLower(strings.TrimSpace(q.Safety)); saf != "" && saf != "all" {
			clauses = append(clauses, "n.safety_status = ?")
			args = append(args, saf)
		}
		if strings.EqualFold(strings.TrimSpace(q.AttackedOnly), "true") || strings.TrimSpace(q.AttackedOnly) == "1" {
			clauses = append(clauses, "n.attacked_player = 1")
		}
		addLike([]string{"n.npc_type", "n.npc_name", "n.orbital_name", "COALESCE(n.solar_system_name,'')", "n.solar_system_id", "n.safety_notes", "n.seen_by"}, q.Query)

		where := buildWhere()
		var total int
		if err := m.sql.QueryRow("SELECT COUNT(*) FROM intel_npcs n "+where, args...).Scan(&total); err != nil {
			return nil, err
		}
		totalPages := computeTotalPages(total, pageSize)
		if page > totalPages {
			page = totalPages
		}
		offset := (page - 1) * pageSize

		queryArgs := append(append([]any{}, args...), pageSize, offset)
		rows, err := m.sql.Query(fmt.Sprintf(`
			SELECT n.id, n.solar_system_id, n.solar_system_name, n.orbital_id, n.orbital_name,
			       n.npc_type, n.npc_name, n.disposition, n.safety_status, n.safety_notes, n.safety_source,
			       n.sightings_count, n.max_seen_together, n.attacked_player, n.seen_by, n.first_seen_at, n.last_seen_at
			FROM intel_npcs n %s
			ORDER BY %s %s, n.id DESC
			LIMIT ? OFFSET ?
		`, where, sortExpr, dirSQL), queryArgs...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		items := make([]map[string]any, 0)
		for rows.Next() {
			var (
				id, sightings, maxSeen                         int64
				attacked                                       int
				sysID, orbID, orbName, npcType, npcName, disp  string
				safetyStatus, safetyNotes, safetySource        string
				seenBy, firstSeen, lastSeen                    string
				sysName                                        sql.NullString
			)
			if err := rows.Scan(&id, &sysID, &sysName, &orbID, &orbName, &npcType, &npcName, &disp, &safetyStatus, &safetyNotes, &safetySource, &sightings, &maxSeen, &attacked, &seenBy, &firstSeen, &lastSeen); err != nil {
				return nil, err
			}
			items = append(items, map[string]any{
				"id":                id,
				"solar_system_id":   sysID,
				"solar_system_name": nullStr(sysName),
				"orbital_id":        orbID,
				"orbital_name":      orbName,
				"npc_type":          npcType,
				"npc_name":          npcName,
				"disposition":       disp,
				"safety_status":     safetyStatus,
				"safety_notes":      safetyNotes,
				"safety_source":     safetySource,
				"sightings_count":   sightings,
				"max_seen_together": maxSeen,
				"attacked_player":   attacked != 0,
				"seen_by":           seenBy,
				"first_seen_at":     firstSeen,
				"last_seen_at":      lastSeen,
			})
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return &IntelPage{
			Type: dt, Items: items, Total: total, Page: page, PageSize: pageSize,
			TotalPages: totalPages, SortBy: sortKey, SortDir: sortDir,
			Facets: map[string]any{
				"dispositions":    sortedKeys(ValidNPCDispositions),
				"safety_statuses": sortedKeys(ValidSafetyStatuses),
			},
		}, nil

	case "rifts":
		sortCols := map[string]string{
			"rift_name":               "r.rift_name",
			"rift_type":               "r.rift_type",
			"status":                  "r.status",
			"solar_system_name":       "COALESCE(r.solar_system_name, r.solar_system_id)",
			"orbital_name":            "r.orbital_name",
			"destination_system_name": "COALESCE(r.destination_system_name, '')",
			"safety_status":           "r.safety_status",
			"seen_by":                 "r.seen_by",
			"last_seen_at":            "r.last_seen_at",
		}
		sortKey := strings.TrimSpace(q.SortBy)
		sortExpr, ok := sortCols[sortKey]
		if !ok {
			sortKey = "last_seen_at"
			sortExpr = sortCols[sortKey]
		}
		if sys := strings.TrimSpace(q.System); sys != "" && sys != "all" {
			clauses = append(clauses, "(r.solar_system_id = ? OR LOWER(COALESCE(r.solar_system_name,'')) = LOWER(?))")
			args = append(args, sys, sys)
		}
		if orb := strings.TrimSpace(q.Orbital); orb != "" {
			clauses = append(clauses, "(r.orbital_id = ? OR LOWER(r.orbital_name) LIKE LOWER(?))")
			args = append(args, orb, "%"+orb+"%")
		}
		if st := strings.ToLower(strings.TrimSpace(q.Status)); st != "" && st != "all" {
			clauses = append(clauses, "r.status = ?")
			args = append(args, st)
		}
		if saf := strings.ToLower(strings.TrimSpace(q.Safety)); saf != "" && saf != "all" {
			clauses = append(clauses, "r.safety_status = ?")
			args = append(args, saf)
		}
		addLike([]string{"r.rift_name", "r.rift_id", "r.rift_type", "r.orbital_name", "COALESCE(r.solar_system_name,'')", "r.solar_system_id", "COALESCE(r.destination_system_name,'')", "r.seen_by", "r.notes", "r.safety_notes"}, q.Query)

		where := buildWhere()
		var total int
		if err := m.sql.QueryRow("SELECT COUNT(*) FROM intel_rifts r "+where, args...).Scan(&total); err != nil {
			return nil, err
		}
		totalPages := computeTotalPages(total, pageSize)
		if page > totalPages {
			page = totalPages
		}
		offset := (page - 1) * pageSize

		queryArgs := append(append([]any{}, args...), pageSize, offset)
		rows, err := m.sql.Query(fmt.Sprintf(`
			SELECT r.id, r.solar_system_id, r.solar_system_name, r.orbital_id, r.orbital_name,
			       r.rift_id, r.rift_name, r.rift_type, r.status,
			       r.destination_system_id, r.destination_system_name,
			       r.safety_status, r.safety_notes, r.safety_source,
			       r.pos_x, r.pos_y, r.pos_z, r.distance_m, r.seen_by, r.notes,
			       r.first_seen_at, r.last_seen_at
			FROM intel_rifts r %s
			ORDER BY %s %s, r.id DESC
			LIMIT ? OFFSET ?
		`, where, sortExpr, dirSQL), queryArgs...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		items := make([]map[string]any, 0)
		for rows.Next() {
			var (
				id                                                int64
				sysID, orbID, orbName, riftID, riftName, riftType string
				status, safetyStatus, safetyNotes, safetySource   string
				seenBy, notes, firstSeen, lastSeen                string
				sysName, destSysID, destSysName                   sql.NullString
				px, py, pz, distM                                 sql.NullFloat64
			)
			if err := rows.Scan(&id, &sysID, &sysName, &orbID, &orbName, &riftID, &riftName, &riftType, &status,
				&destSysID, &destSysName, &safetyStatus, &safetyNotes, &safetySource,
				&px, &py, &pz, &distM, &seenBy, &notes, &firstSeen, &lastSeen); err != nil {
				return nil, err
			}
			items = append(items, map[string]any{
				"id":                      id,
				"solar_system_id":         sysID,
				"solar_system_name":       nullStr(sysName),
				"orbital_id":              orbID,
				"orbital_name":            orbName,
				"rift_id":                 riftID,
				"rift_name":               riftName,
				"rift_type":               riftType,
				"status":                  status,
				"destination_system_id":   nullStr(destSysID),
				"destination_system_name": nullStr(destSysName),
				"safety_status":           safetyStatus,
				"safety_notes":            safetyNotes,
				"safety_source":           safetySource,
				"pos_x":                   nullFloat(px),
				"pos_y":                   nullFloat(py),
				"pos_z":                   nullFloat(pz),
				"distance_m":              nullFloat(distM),
				"seen_by":                 seenBy,
				"notes":                   notes,
				"first_seen_at":           firstSeen,
				"last_seen_at":            lastSeen,
			})
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return &IntelPage{
			Type: dt, Items: items, Total: total, Page: page, PageSize: pageSize,
			TotalPages: totalPages, SortBy: sortKey, SortDir: sortDir,
			Facets: map[string]any{
				"statuses":        sortedKeys(ValidRiftStatuses),
				"safety_statuses": sortedKeys(ValidSafetyStatuses),
			},
		}, nil

	case "structures":
		sortCols := map[string]string{
			"name":              "COALESCE(st.name, st.structure_id)",
			"type_name":         "COALESCE(st.type_name, '')",
			"solar_system_name": "COALESCE(st.solar_system_name, st.solar_system_id, '')",
			"orbital_name":      "st.orbital_name",
			"owner_character":   "COALESCE(st.owner_character, '')",
			"is_owned":          "st.is_owned",
			"safety_status":     "st.safety_status",
			"last_seen_at":      "st.last_seen_at",
		}
		sortKey := strings.TrimSpace(q.SortBy)
		sortExpr, ok := sortCols[sortKey]
		if !ok {
			sortKey = "last_seen_at"
			sortExpr = sortCols[sortKey]
		}
		if sys := strings.TrimSpace(q.System); sys != "" && sys != "all" {
			clauses = append(clauses, "(st.solar_system_id = ? OR LOWER(COALESCE(st.solar_system_name,'')) = LOWER(?))")
			args = append(args, sys, sys)
		}
		if orb := strings.TrimSpace(q.Orbital); orb != "" {
			clauses = append(clauses, "(st.orbital_id = ? OR LOWER(st.orbital_name) LIKE LOWER(?))")
			args = append(args, orb, "%"+orb+"%")
		}
		if saf := strings.ToLower(strings.TrimSpace(q.Safety)); saf != "" && saf != "all" {
			clauses = append(clauses, "st.safety_status = ?")
			args = append(args, saf)
		}
		owned := strings.ToLower(strings.TrimSpace(q.Owned))
		if owned == "owned" || owned == "true" || owned == "1" {
			clauses = append(clauses, "st.is_owned = 1")
		} else if owned == "visible" || owned == "false" || owned == "0" {
			clauses = append(clauses, "st.is_owned = 0")
		}
		addLike([]string{"COALESCE(st.name,'')", "st.structure_id", "COALESCE(st.type_name,'')", "st.orbital_name", "COALESCE(st.solar_system_name,'')", "COALESCE(st.owner_character,'')", "st.safety_notes"}, q.Query)

		where := buildWhere()
		var total int
		if err := m.sql.QueryRow("SELECT COUNT(*) FROM structures st "+where, args...).Scan(&total); err != nil {
			return nil, err
		}
		totalPages := computeTotalPages(total, pageSize)
		if page > totalPages {
			page = totalPages
		}
		offset := (page - 1) * pageSize

		queryArgs := append(append([]any{}, args...), pageSize, offset)
		rows, err := m.sql.Query(fmt.Sprintf(`
			SELECT st.structure_id, st.name, st.type_name, st.solar_system_id, st.solar_system_name,
			       st.owner_character, st.is_owned, st.details_json, st.last_seen_at,
			       st.orbital_id, st.orbital_name, st.safety_status, st.safety_notes, st.safety_source
			FROM structures st %s
			ORDER BY %s %s, st.structure_id ASC
			LIMIT ? OFFSET ?
		`, where, sortExpr, dirSQL), queryArgs...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		items := make([]map[string]any, 0)
		for rows.Next() {
			var (
				sid, detailsJSON, lastSeen            string
				orbID, orbName                        string
				safetyStatus, safetyNotes, safetySrc  string
				isOwned                               int
				name, typeName, sysID, sysName, owner sql.NullString
			)
			if err := rows.Scan(&sid, &name, &typeName, &sysID, &sysName, &owner, &isOwned, &detailsJSON, &lastSeen,
				&orbID, &orbName, &safetyStatus, &safetyNotes, &safetySrc); err != nil {
				return nil, err
			}
			var details map[string]any
			if err := json.Unmarshal([]byte(detailsJSON), &details); err != nil || details == nil {
				details = map[string]any{}
			}
			items = append(items, map[string]any{
				"structure_id":      sid,
				"name":              nullStr(name),
				"type_name":         nullStr(typeName),
				"solar_system_id":   nullStr(sysID),
				"solar_system_name": nullStr(sysName),
				"owner_character":   nullStr(owner),
				"is_owned":          isOwned != 0,
				"details":           details,
				"last_seen_at":      lastSeen,
				"orbital_id":        orbID,
				"orbital_name":      orbName,
				"safety_status":     safetyStatus,
				"safety_notes":      safetyNotes,
				"safety_source":     safetySrc,
			})
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return &IntelPage{
			Type: dt, Items: items, Total: total, Page: page, PageSize: pageSize,
			TotalPages: totalPages, SortBy: sortKey, SortDir: sortDir,
			Facets: map[string]any{"safety_statuses": sortedKeys(ValidSafetyStatuses)},
		}, nil

	case "safety":
		const safetyCTE = `
			WITH safety_items AS (
				SELECT
					'npc' AS entity_type,
					CAST(id AS TEXT) AS entity_id,
					npc_type AS name,
					disposition AS sub_kind,
					solar_system_id,
					COALESCE(solar_system_name, solar_system_id) AS solar_system_name,
					orbital_id,
					orbital_name,
					safety_status,
					safety_notes,
					safety_source,
					last_seen_at
				FROM intel_npcs
				UNION ALL
				SELECT
					CASE WHEN orbital_kind IN ('Site', 'POI', 'Location', 'Docking Interaction Points') THEN 'location' ELSE 'orbital' END AS entity_type,
					CAST(id AS TEXT) AS entity_id,
					orbital_name AS name,
					orbital_kind AS sub_kind,
					solar_system_id,
					COALESCE(solar_system_name, solar_system_id) AS solar_system_name,
					orbital_id,
					orbital_name,
					safety_status,
					safety_notes,
					safety_source,
					last_seen_at
				FROM intel_orbitals
				UNION ALL
				SELECT
					'structure' AS entity_type,
					structure_id AS entity_id,
					COALESCE(name, structure_id) AS name,
					COALESCE(type_name, 'Structure') AS sub_kind,
					COALESCE(solar_system_id, '') AS solar_system_id,
					COALESCE(solar_system_name, solar_system_id, '') AS solar_system_name,
					orbital_id,
					orbital_name,
					safety_status,
					safety_notes,
					safety_source,
					last_seen_at
				FROM structures
				UNION ALL
				SELECT
					'rift' AS entity_type,
					CAST(id AS TEXT) AS entity_id,
					rift_name AS name,
					status AS sub_kind,
					solar_system_id,
					COALESCE(solar_system_name, solar_system_id) AS solar_system_name,
					orbital_id,
					orbital_name,
					safety_status,
					safety_notes,
					safety_source,
					last_seen_at
				FROM intel_rifts
				UNION ALL
				SELECT
					'system' AS entity_type,
					solar_system_id AS entity_id,
					COALESCE(solar_system_name, solar_system_id) AS name,
					COALESCE(infestation_label, 'System') AS sub_kind,
					solar_system_id,
					COALESCE(solar_system_name, solar_system_id) AS solar_system_name,
					'' AS orbital_id,
					'' AS orbital_name,
					safety_status,
					safety_notes,
					safety_source,
					last_seen_at
				FROM systems
			)
		`
		sortCols := map[string]string{
			"entity_type":       "entity_type",
			"name":              "name",
			"sub_kind":          "sub_kind",
			"solar_system_name": "solar_system_name",
			"orbital_name":      "orbital_name",
			"safety_status":     "safety_status",
			"safety_source":     "safety_source",
			"last_seen_at":      "last_seen_at",
		}
		sortKey := strings.TrimSpace(q.SortBy)
		sortExpr, ok := sortCols[sortKey]
		if !ok {
			sortKey = "last_seen_at"
			sortExpr = sortCols[sortKey]
		}
		if et := strings.ToLower(strings.TrimSpace(q.EntityType)); et != "" && et != "all" {
			clauses = append(clauses, "entity_type = ?")
			args = append(args, et)
		}
		if sys := strings.TrimSpace(q.System); sys != "" && sys != "all" {
			clauses = append(clauses, "(solar_system_id = ? OR LOWER(solar_system_name) = LOWER(?))")
			args = append(args, sys, sys)
		}
		if orb := strings.TrimSpace(q.Orbital); orb != "" {
			clauses = append(clauses, "(orbital_id = ? OR LOWER(orbital_name) LIKE LOWER(?))")
			args = append(args, orb, "%"+orb+"%")
		}
		if saf := strings.ToLower(strings.TrimSpace(q.Safety)); saf != "" && saf != "all" {
			clauses = append(clauses, "safety_status = ?")
			args = append(args, saf)
		}
		addLike([]string{"name", "sub_kind", "entity_type", "solar_system_name", "solar_system_id", "orbital_name", "safety_notes"}, q.Query)

		where := buildWhere()
		var total int
		if err := m.sql.QueryRow(safetyCTE+" SELECT COUNT(*) FROM safety_items "+where, args...).Scan(&total); err != nil {
			return nil, err
		}
		totalPages := computeTotalPages(total, pageSize)
		if page > totalPages {
			page = totalPages
		}
		offset := (page - 1) * pageSize

		queryArgs := append(append([]any{}, args...), pageSize, offset)
		rows, err := m.sql.Query(fmt.Sprintf(`
			%s
			SELECT entity_type, entity_id, name, sub_kind, solar_system_id, solar_system_name,
			       orbital_id, orbital_name, safety_status, safety_notes, safety_source, last_seen_at
			FROM safety_items %s
			ORDER BY %s %s, entity_type ASC, name ASC
			LIMIT ? OFFSET ?
		`, safetyCTE, where, sortExpr, dirSQL), queryArgs...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		items := make([]map[string]any, 0)
		for rows.Next() {
			var (
				et, eid, name, subKind, sysID, sysName string
				orbID, orbName, saf, notes, src, last  string
			)
			if err := rows.Scan(&et, &eid, &name, &subKind, &sysID, &sysName, &orbID, &orbName, &saf, &notes, &src, &last); err != nil {
				return nil, err
			}
			items = append(items, map[string]any{
				"entity_type":       et,
				"entity_id":         eid,
				"name":              name,
				"sub_kind":          subKind,
				"solar_system_id":   sysID,
				"solar_system_name": sysName,
				"orbital_id":        orbID,
				"orbital_name":      orbName,
				"safety_status":     saf,
				"safety_notes":      notes,
				"safety_source":     src,
				"last_seen_at":      last,
			})
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return &IntelPage{
			Type: dt, Items: items, Total: total, Page: page, PageSize: pageSize,
			TotalPages: totalPages, SortBy: sortKey, SortDir: sortDir,
			Facets: map[string]any{
				"entity_types":    []string{"npc", "orbital", "location", "structure", "rift", "system"},
				"safety_statuses": sortedKeys(ValidSafetyStatuses),
			},
		}, nil
	}

	return nil, fmt.Errorf("invalid intel type %q", dataType)
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// GetIntelSummary returns fleet-wide Galactic Intel counts, active rifts, and system filter facets.
func (m *MemoryDB) GetIntelSummary() (map[string]any, error) {
	counts := map[string]int{}
	queries := map[string]string{
		"systems":      `SELECT COUNT(*) FROM systems`,
		"orbitals":     `SELECT COUNT(*) FROM intel_orbitals`,
		"resources":    `SELECT COUNT(*) FROM intel_resources`,
		"npcs":         `SELECT COUNT(*) FROM intel_npcs`,
		"rifts_total":  `SELECT COUNT(*) FROM intel_rifts`,
		"rifts_active": `SELECT COUNT(*) FROM intel_rifts WHERE status = 'active'`,
		"structures":   `SELECT COUNT(*) FROM structures`,
	}
	for k, q := range queries {
		var c int
		if err := m.sql.QueryRow(q).Scan(&c); err != nil {
			return nil, err
		}
		counts[k] = c
	}

	var dangerousCnt, cautionCnt, safeCnt int
	if err := m.sql.QueryRow(`
		SELECT
			COALESCE(SUM(CASE WHEN safety_status = 'dangerous' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN safety_status = 'caution' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN safety_status = 'safe' THEN 1 ELSE 0 END), 0)
		FROM (
			SELECT safety_status FROM intel_npcs
			UNION ALL SELECT safety_status FROM intel_orbitals
			UNION ALL SELECT safety_status FROM structures
			UNION ALL SELECT safety_status FROM intel_rifts
			UNION ALL SELECT safety_status FROM systems
		)
	`).Scan(&dangerousCnt, &cautionCnt, &safeCnt); err != nil {
		return nil, err
	}
	counts["dangerous_count"] = dangerousCnt
	counts["caution_count"] = cautionCnt
	counts["safe_count"] = safeCnt

	activeRifts := make([]map[string]any, 0)
	riftRows, err := m.sql.Query(`
		SELECT id, solar_system_id, solar_system_name, orbital_id, orbital_name,
		       rift_id, rift_name, rift_type, status, destination_system_id, destination_system_name,
		       safety_status, safety_notes, seen_by, last_seen_at
		FROM intel_rifts
		WHERE status = 'active'
		ORDER BY last_seen_at DESC, id DESC
		LIMIT 10
	`)
	if err != nil {
		return nil, err
	}
	for riftRows.Next() {
		var (
			id                                                int64
			sysID, orbID, orbName, riftID, riftName, riftType string
			status, safetyStatus, safetyNotes, seenBy, last   string
			sysName, destID, destName                         sql.NullString
		)
		if err := riftRows.Scan(&id, &sysID, &sysName, &orbID, &orbName, &riftID, &riftName, &riftType,
			&status, &destID, &destName, &safetyStatus, &safetyNotes, &seenBy, &last); err != nil {
			_ = riftRows.Close()
			return nil, err
		}
		activeRifts = append(activeRifts, map[string]any{
			"id":                      id,
			"solar_system_id":         sysID,
			"solar_system_name":       nullStr(sysName),
			"orbital_id":              orbID,
			"orbital_name":            orbName,
			"rift_id":                 riftID,
			"rift_name":               riftName,
			"rift_type":               riftType,
			"status":                  status,
			"destination_system_id":   nullStr(destID),
			"destination_system_name": nullStr(destName),
			"safety_status":           safetyStatus,
			"safety_notes":            safetyNotes,
			"seen_by":                 seenBy,
			"last_seen_at":            last,
		})
	}
	_ = riftRows.Close()

	sysList := make([]map[string]any, 0)
	sysRows, err := m.sql.Query(`
		SELECT solar_system_id, COALESCE(solar_system_name, solar_system_id) AS name
		FROM systems
		ORDER BY COALESCE(solar_system_name, solar_system_id) ASC
	`)
	if err != nil {
		return nil, err
	}
	for sysRows.Next() {
		var sid, sname string
		if err := sysRows.Scan(&sid, &sname); err == nil {
			sysList = append(sysList, map[string]any{"id": sid, "name": sname})
		}
	}
	_ = sysRows.Close()

	return map[string]any{
		"counts":       counts,
		"active_rifts": activeRifts,
		"systems_list": sysList,
	}, nil
}
