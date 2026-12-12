package db

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestIsRiftTextWordBoundary(t *testing.T) {
	cases := []struct {
		input string
		want  bool
	}{
		{"Unstable Rift", true},
		{"Spatial Rifts Detected", true},
		{"rift-001", true},
		{"Blue Drift", false},
		{"Drifting Annex", false},
		{"Graven Works", false},
	}
	for _, tc := range cases {
		if got := IsRiftText(tc.input); got != tc.want {
			t.Errorf("IsRiftText(%q) = %v, want %v", tc.input, got, tc.want)
		}
	}
}

func TestLegacyMigrationAndIdempotentBackfill(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	rawConn, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	_, err = rawConn.Exec(`
		CREATE TABLE systems (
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
		CREATE TABLE structures (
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
		CREATE TABLE characters (
			character_id TEXT PRIMARY KEY,
			character_name TEXT NOT NULL,
			connected INTEGER NOT NULL DEFAULT 0,
			last_seen_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE TABLE stat_seen_orbitals (
			character_id TEXT NOT NULL,
			solar_system_id TEXT NOT NULL,
			orbital_id TEXT NOT NULL,
			orbital_name TEXT,
			orbital_kind TEXT,
			first_seen_at TEXT NOT NULL,
			PRIMARY KEY (character_id, solar_system_id, orbital_id)
		);
		CREATE TABLE stat_mining_logs (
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
		CREATE TABLE stat_npc_engagements (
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
		INSERT INTO systems VALUES ('30020687', 'UV3|911', 'Plentiful', 4, 'Nominal', 1, 'Trace', '[]', 'Pilot01', '2026-12-10T00:00:00Z', '2026-12-10T00:00:00Z');
		INSERT INTO characters VALUES ('1', 'Pilot01', 1, '2026-12-10T00:00:00Z', '2026-12-10T00:00:00Z');
		INSERT INTO stat_seen_orbitals VALUES ('1', '30020687', '9001', 'UV3|911 - S1', 'Sun', '2026-12-10T00:00:00Z');
		INSERT INTO stat_seen_orbitals VALUES ('1', '30020687', '9002', 'UV3|911 - P1', 'Planet', '2026-12-10T00:00:00Z');
		INSERT INTO stat_mining_logs (character_id, character_name, rock_type, ore_type, quantity, volume_m3, solar_system_id, solar_system_name, occurred_at)
		VALUES ('1', 'Pilot01', 'Bloom', 'Bloom', 100, 10, '30020687', 'UV3|911', '2026-12-10T01:00:00Z');
		INSERT INTO stat_npc_engagements (character_id, character_name, npc_ball_id, npc_type, damage_dealt, outcome, solar_system_id, solar_system_name, first_seen_at, last_seen_at)
		VALUES ('1', 'Pilot01', '777', 'Mycena', 50, 'destroyed', '30020687', 'UV3|911', '2026-12-10T02:00:00Z', '2026-12-10T02:00:00Z');
	`)
	if err != nil {
		t.Fatalf("seed legacy db: %v", err)
	}
	_ = rawConn.Close()

	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open migrated db: %v", err)
	}
	_ = store.Close()

	// Re-open to verify backfill is idempotent.
	store, err = Open(dbPath)
	if err != nil {
		t.Fatalf("Re-open migrated db: %v", err)
	}
	defer store.Close()

	sum, err := store.GetIntelSummary()
	if err != nil {
		t.Fatalf("GetIntelSummary: %v", err)
	}
	counts := sum["counts"].(map[string]int)
	if counts["orbitals"] != 2 {
		t.Fatalf("expected 2 backfilled orbitals, got %d", counts["orbitals"])
	}
	if counts["resources"] != 1 {
		t.Fatalf("expected 1 backfilled resource, got %d", counts["resources"])
	}
	if counts["npcs"] != 1 {
		t.Fatalf("expected 1 backfilled npc, got %d", counts["npcs"])
	}
	// Sun + Mycena should both be auto-flagged dangerous
	if counts["dangerous_count"] != 2 {
		t.Fatalf("expected 2 dangerous items (Sun + Mycena), got %d", counts["dangerous_count"])
	}
}

func TestGalacticIntelCRUDNearestOrbitalSafetyAndPagination(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "intel.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	if err := store.UpsertSystem(map[string]any{
		"solar_system_id":   "30020687",
		"solar_system_name": "UV3|911",
		"region_name":       "LRT|C|71",
		"spectral_class":    "M",
		"resource_label":    "Plentiful",
	}, "Pilot01"); err != nil {
		t.Fatalf("UpsertSystem: %v", err)
	}
	if err := store.UpsertSystem(map[string]any{
		"solar_system_id":   "30019794",
		"solar_system_name": "J51|221",
		"region_name":       "O0I|RC|L",
		"spectral_class":    "K",
		"infestation_index": 5,
		"infestation_label": "Critical",
	}, "Pilot02"); err != nil {
		t.Fatalf("UpsertSystem 2: %v", err)
	}

	px1, py1, pz1 := 1000.0, 0.0, 0.0
	px2, py2, pz2 := 500000.0, 0.0, 0.0
	if _, err := store.UpsertOrbital(OrbitalInput{
		SolarSystemID:   "30020687",
		SolarSystemName: "UV3|911",
		OrbitalID:       "orb-1",
		OrbitalName:     "Ossuary Mill",
		OrbitalKind:     "Site",
		PosX:            &px1,
		PosY:            &py1,
		PosZ:            &pz1,
		DiscoveredBy:    "Pilot01",
	}); err != nil {
		t.Fatalf("UpsertOrbital 1: %v", err)
	}
	if _, err := store.UpsertOrbital(OrbitalInput{
		SolarSystemID:   "30020687",
		SolarSystemName: "UV3|911",
		OrbitalID:       "orb-2",
		OrbitalName:     "Access Dock Alpha",
		OrbitalKind:     "Docking Interaction Points",
		PosX:            &px2,
		PosY:            &py2,
		PosZ:            &pz2,
		SafetyStatus:    "safe",
		SafetyNotes:     "Operator verified safe dock",
		SafetySource:    "operator",
		DiscoveredBy:    "Pilot01",
	}); err != nil {
		t.Fatalf("UpsertOrbital 2: %v", err)
	}

	// Verify nearest orbital resolution
	nearID, nearName, found := store.ResolveNearestOrbital("30020687", 1200, 50, -10)
	if !found || nearID != "orb-1" || nearName != "Ossuary Mill" {
		t.Fatalf("ResolveNearestOrbital got (%q, %q, %v), want orb-1", nearID, nearName, found)
	}

	// Operator safety override must NOT be overwritten by auto escalation
	if _, err := store.UpsertOrbital(OrbitalInput{
		SolarSystemID:   "30020687",
		SolarSystemName: "UV3|911",
		OrbitalID:       "orb-2",
		OrbitalName:     "Access Dock Alpha",
		SafetyStatus:    "dangerous",
		SafetyNotes:     "Auto tries to overwrite operator",
		SafetySource:    "auto",
	}); err != nil {
		t.Fatalf("UpsertOrbital auto override test: %v", err)
	}

	// Resources
	for _, rName := range []string{"Bitumen", "Bloom", "Debris"} {
		if _, err := store.UpsertResource(ResourceInput{
			SolarSystemID:    "30020687",
			SolarSystemName:  "UV3|911",
			OrbitalID:        "orb-1",
			OrbitalName:      "Ossuary Mill",
			ResourceName:     rName,
			SourceObjectType: rName,
			SeenBy:           "Pilot01",
		}); err != nil {
			t.Fatalf("UpsertResource %s: %v", rName, err)
		}
	}

	// NPCs
	if _, err := store.UpsertNPCSighting(NPCSightingInput{
		SolarSystemID:   "30020687",
		SolarSystemName: "UV3|911",
		OrbitalID:       "orb-1",
		OrbitalName:     "Ossuary Mill",
		NPCType:         "Ostler",
		CountOnGrid:     3,
		AttackedPlayer:  true,
		SeenBy:          "Pilot01",
	}); err != nil {
		t.Fatalf("UpsertNPCSighting: %v", err)
	}
	if _, err := store.UpsertNPCSighting(NPCSightingInput{
		SolarSystemID:   "30020687",
		SolarSystemName: "UV3|911",
		OrbitalID:       "orb-2",
		OrbitalName:     "Access Dock Alpha",
		NPCType:         "Conservator Drone Miner",
		CountOnGrid:     2,
		AttackedPlayer:  false,
		SeenBy:          "Pilot02",
	}); err != nil {
		t.Fatalf("UpsertNPCSighting 2: %v", err)
	}

	// Rift (shared across characters)
	riftRec, isNew, err := store.UpsertRift(RiftInput{
		SolarSystemID:         "30020687",
		SolarSystemName:       "UV3|911",
		OrbitalID:             "orb-1",
		OrbitalName:           "Ossuary Mill",
		RiftID:                "rift-99",
		RiftName:              "Unstable Spatial Rift",
		DestinationSystemName: "J51|221",
		SeenBy:                "Pilot01",
	})
	if err != nil || !isNew || riftRec["status"] != "active" {
		t.Fatalf("UpsertRift unexpected: rec=%v isNew=%v err=%v", riftRec, isNew, err)
	}

	// Structures
	if err := store.UpsertStructures([]map[string]any{
		{
			"structure_id": "9223372036854418277",
			"name":         "Base Assembly",
			"type_name":    "Assembly",
			"orbital_id":   "orb-2",
			"orbital_name": "Access Dock Alpha",
		},
	}, "Pilot01", true, "30020687", "UV3|911"); err != nil {
		t.Fatalf("UpsertStructures: %v", err)
	}

	// Verify operator safety persisted on orb-2
	orbPage, err := store.QueryIntel("orbitals", IntelQuery{Orbital: "orb-2"})
	if err != nil || len(orbPage.Items) != 1 {
		t.Fatalf("QueryIntel orbitals orb-2: %v, len=%d", err, len(orbPage.Items))
	}
	if orbPage.Items[0]["safety_status"] != "safe" || orbPage.Items[0]["safety_source"] != "operator" {
		t.Fatalf("expected operator safe rating preserved, got %+v", orbPage.Items[0])
	}

	// Verify pagination, sorting, and filtering across ALL 7 intel types
	resPage1, err := store.QueryIntel("resources", IntelQuery{
		Page: 1, PageSize: 2, SortBy: "resource_name", SortDir: "asc", Orbital: "Ossuary",
	})
	if err != nil {
		t.Fatalf("QueryIntel resources p1: %v", err)
	}
	if resPage1.Total != 3 || resPage1.TotalPages != 2 || len(resPage1.Items) != 2 {
		t.Fatalf("unexpected resources p1 pagination: %+v", resPage1)
	}
	if resPage1.Items[0]["resource_name"] != "Bitumen" || resPage1.Items[1]["resource_name"] != "Bloom" {
		t.Fatalf("unexpected resources p1 sort order: %+v", resPage1.Items)
	}

	resPage2, err := store.QueryIntel("resources", IntelQuery{
		Page: 2, PageSize: 2, SortBy: "resource_name", SortDir: "asc", Orbital: "Ossuary",
	})
	if err != nil || len(resPage2.Items) != 1 || resPage2.Items[0]["resource_name"] != "Debris" {
		t.Fatalf("unexpected resources p2: %+v, err=%v", resPage2, err)
	}

	// Verify invalid sort column safely falls back without SQL error
	for _, dt := range []string{"systems", "orbitals", "resources", "npcs", "rifts", "structures", "safety"} {
		page, err := store.QueryIntel(dt, IntelQuery{Page: 1, PageSize: 10, SortBy: "DROP TABLE systems;--", SortDir: "asc"})
		if err != nil {
			t.Fatalf("QueryIntel(%q) with unsafe sort failed: %v", dt, err)
		}
		if page.Total < 1 {
			t.Fatalf("QueryIntel(%q) expected >=1 record, got 0", dt)
		}
	}

	// Verify safety tab filters by entity_type and safety
	safPage, err := store.QueryIntel("safety", IntelQuery{EntityType: "npc", Safety: "dangerous"})
	if err != nil || safPage.Total != 1 || safPage.Items[0]["name"] != "Ostler" {
		t.Fatalf("QueryIntel safety npc dangerous unexpected: %+v, err=%v", safPage, err)
	}

	// Update safety via UpdateIntelSafety
	upd, err := store.UpdateIntelSafety("npc", "Conservator Drone Miner", "safe", "Verified peaceful", "operator")
	if err != nil || upd == nil || upd["safety_status"] != "safe" {
		t.Fatalf("UpdateIntelSafety failed: upd=%v err=%v", upd, err)
	}
}
