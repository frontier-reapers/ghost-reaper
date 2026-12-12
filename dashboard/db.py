"""SQLite shared long-term memory and live telemetry store.

Uses WAL mode for safe concurrent reads/writes across the dashboard server,
telemetry collector, and Loop 1/2/3 agent scripts. All 64-bit game IDs are
stored as TEXT to avoid floating-point truncation.
"""

from __future__ import annotations

import json
import math
import os
import re
import sqlite3
from contextlib import contextmanager
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Iterator

DEFAULT_DB_PATH = Path(__file__).resolve().parent.parent / "data" / "memory.db"

VALID_CATEGORIES = {
    "intel",
    "threat",
    "infrastructure",
    "goal",
    "fact",
    "incident",
    "note",
}

VALID_CONFIDENCE = {"observed", "inferred", "operator"}
VALID_SEVERITY = {"info", "warn", "critical"}
VALID_OBJECTIVE_SCOPES = {"fleet", "character"}
VALID_OBJECTIVE_PRIORITIES = {"critical", "high", "normal", "low"}
VALID_OBJECTIVE_STATUSES = {"active", "in_progress", "completed", "paused"}
VALID_ACTIVITY_STATUSES = {"", "working", "idle"}
VALID_ACTIVITY_SOURCES = {"", "agent", "operator", "runner"}
VALID_SAFETY_STATUSES = {"safe", "caution", "dangerous", "unknown"}
VALID_SAFETY_SOURCES = {"auto", "agent", "operator"}
VALID_RESOURCE_CATEGORIES = {"ore", "salvage", "wreck", "crude", "ice", "gas", "other"}
VALID_NPC_DISPOSITIONS = {"hostile", "neutral", "passive", "friendly", "unknown"}
VALID_RIFT_STATUSES = {"active", "collapsed", "expired", "unverified"}
VALID_INTEL_TYPES = {"systems", "orbitals", "resources", "npcs", "rifts", "structures", "safety"}

RAW_MINEABLE_TYPES = {
    "Bloom", "Debris", "Inkstone", "Bitumen", "Greenstone", "Adamant", "Fieldstone",
    "Clinker", "Pyroxenite", "Brimstone", "Basalt", "Lampblack", "Floe", "Noble",
    "Ochre", "Peridotite", "Evaporite", "Hoarfrost", "Crude Ore", "Cargo Debris",
    "Industrial Waste", "Cinderwrack", "Crude Matter", "Mummified Corpse",
    "Salvageable Debris", "Salvageable Section",
}

_RIFT_WORD_RE = re.compile(r"\brifts?\b", re.IGNORECASE)
_KNOWN_HOSTILE_NPCS = {
    "mycena", "armilla", "chrysalis", "ostler", "caird", "luthier", "wright", "collier",
}
_SAFETY_RANK = {"unknown": 0, "safe": 1, "caution": 2, "dangerous": 3}


def is_rift_text(text: str | None) -> bool:
    return bool(text and _RIFT_WORD_RE.search(str(text)))


def is_hostile_ship(ship: dict[str, Any]) -> bool:
    if ship.get("hostile") or ship.get("attacking_me") or ship.get("targeting_me"):
        return True
    disp = str(ship.get("disposition") or "").strip().lower()
    if disp in ("hostile", "enemy"):
        return True
    if not (ship.get("npc") or ship.get("is_npc")):
        return False
    tname = str(ship.get("type_name") or "").strip().lower()
    if "conservator drone miner" in tname:
        return False
    return True


def classify_resource_category(resource_name: str, source_type: str = "", group_name: str = "") -> str:
    combined = f"{resource_name} {source_type} {group_name}".strip().lower()
    if any(k in combined for k in ("wreck", "husk", "corpse")):
        return "wreck"
    if any(k in combined for k in ("debris", "salvage", "waste", "cinderwrack", "cache")):
        return "salvage"
    if any(k in combined for k in ("crude", "bitumen", "pitch")):
        return "crude"
    if any(k in combined for k in ("floe", "hoarfrost", "ice")):
        return "ice"
    if any(k in combined for k in ("gas", "cloud", "vapor")):
        return "gas"
    if (
        resource_name.strip() in RAW_MINEABLE_TYPES
        or source_type.strip() in RAW_MINEABLE_TYPES
        or any(k in combined for k in ("asteroid", "ore", "stone", "bloom", "feldspar"))
    ):
        return "ore"
    return "other"


def default_npc_safety(npc_type: str, hostile_or_attacking: bool = False) -> tuple[str, str, str]:
    lower = (npc_type or "").strip().lower()
    if hostile_or_attacking:
        return "hostile", "dangerous", "Observed attacking or targeting player ships"
    if "conservator drone miner" in lower:
        return "passive", "caution", "Passive unless provoked"
    if any(k in lower for k in _KNOWN_HOSTILE_NPCS):
        return "hostile", "dangerous", "Known aggressive NPC archetype"
    return "unknown", "unknown", ""


def _resolve_auto_safety(
    existing_status: str,
    existing_notes: str,
    existing_source: str,
    cand_status: str,
    cand_notes: str,
    cand_source: str,
) -> tuple[str, str, str]:
    ex_src = (existing_source or "").strip().lower()
    ex_st = (existing_status or "").strip().lower()
    c_st = (cand_status or "unknown").strip().lower()
    c_src = (cand_source or "auto").strip().lower() or "auto"
    if c_st not in VALID_SAFETY_STATUSES:
        c_st = "unknown"
    if ex_src == "operator" and c_src != "operator":
        return ex_st, existing_notes, "operator"
    if c_src == "operator":
        return c_st, cand_notes, "operator"
    if _SAFETY_RANK.get(c_st, 0) > _SAFETY_RANK.get(ex_st, 0):
        notes = cand_notes.strip() or existing_notes
        return c_st, notes, c_src
    if not existing_notes and cand_notes:
        return ex_st, cand_notes, ex_src or c_src
    return ex_st or c_st, existing_notes, ex_src or c_src


def _merge_seen_by(existing: str | None, add: str | None) -> str:
    seen: set[str] = set()
    ordered: list[str] = []
    for raw in (existing or "", add or ""):
        for part in str(raw).split(","):
            name = part.strip()
            if not name:
                continue
            key = name.lower()
            if key not in seen:
                seen.add(key)
                ordered.append(name)
    return ", ".join(ordered)

SCHEMA_SQL = """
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

CREATE TABLE IF NOT EXISTS objectives (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    title TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    scope TEXT NOT NULL DEFAULT 'fleet',
    character_name TEXT NOT NULL DEFAULT '',
    priority TEXT NOT NULL DEFAULT 'normal',
    status TEXT NOT NULL DEFAULT 'active',
    notes TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_objectives_scope_char ON objectives(scope, character_name);
CREATE INDEX IF NOT EXISTS idx_objectives_status ON objectives(status);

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
"""


def utc_now() -> str:
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def _as_str_id(value: Any) -> str | None:
    if value is None:
        return None
    return str(value)


def _row_to_dict(row: sqlite3.Row) -> dict[str, Any]:
    return dict(row)


class MemoryDB:
    """Thread-safe SQLite wrapper for live character state and shared memory."""

    def __init__(self, db_path: Path | str = DEFAULT_DB_PATH) -> None:
        self.db_path = Path(db_path)
        self.db_path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
        self._init_schema()
        if os.name != "nt":
            for suffix in ("", "-wal", "-shm"):
                p = Path(f"{self.db_path}{suffix}")
                if p.exists():
                    try:
                        os.chmod(p, 0o600)
                    except OSError:
                        pass

    @contextmanager
    def connect(self) -> Iterator[sqlite3.Connection]:
        conn = sqlite3.connect(self.db_path, timeout=10.0)
        conn.row_factory = sqlite3.Row
        conn.execute("PRAGMA foreign_keys = ON")
        conn.execute("PRAGMA busy_timeout = 5000")
        try:
            yield conn
            conn.commit()
        except Exception:
            conn.rollback()
            raise
        finally:
            conn.close()

    def _init_schema(self) -> None:
        with self.connect() as conn:
            conn.executescript(SCHEMA_SQL)
            self._migrate_characters_schema(conn)
            self._migrate_intel_schema(conn)
            self._backfill_intel_schema(conn)
            conn.execute(
                """
                UPDATE pairings
                SET status = 'error',
                    last_error = 'Previous pairing attempt was interrupted; click Pair to retry.',
                    updated_at = ?
                WHERE status = 'pending'
                """,
                (utc_now(),),
            )

    @staticmethod
    def _ensure_columns(conn: sqlite3.Connection, table: str, defs: dict[str, str]) -> None:
        rows = conn.execute(f"PRAGMA table_info({table})").fetchall()
        existing = {str(r["name"]).lower() for r in rows}
        for col, col_def in defs.items():
            if col.lower() not in existing:
                conn.execute(f"ALTER TABLE {table} ADD COLUMN {col} {col_def}")

    def _migrate_characters_schema(self, conn: sqlite3.Connection) -> None:
        self._ensure_columns(
            conn,
            "characters",
            {
                "activity_status": "TEXT NOT NULL DEFAULT ''",
                "activity_text": "TEXT NOT NULL DEFAULT ''",
                "activity_source": "TEXT NOT NULL DEFAULT ''",
                "activity_updated_at": "TEXT",
            },
        )

    def _migrate_intel_schema(self, conn: sqlite3.Connection) -> None:
        self._ensure_columns(
            conn,
            "systems",
            {
                "region_name": "TEXT",
                "spectral_class": "TEXT",
                "planet_count": "INTEGER",
                "moon_count": "INTEGER",
                "asteroid_belt_count": "INTEGER",
                "safety_status": "TEXT NOT NULL DEFAULT 'unknown'",
                "safety_notes": "TEXT NOT NULL DEFAULT ''",
                "safety_source": "TEXT NOT NULL DEFAULT 'auto'",
            },
        )
        self._ensure_columns(
            conn,
            "structures",
            {
                "orbital_id": "TEXT NOT NULL DEFAULT ''",
                "orbital_name": "TEXT NOT NULL DEFAULT ''",
                "safety_status": "TEXT NOT NULL DEFAULT 'unknown'",
                "safety_notes": "TEXT NOT NULL DEFAULT ''",
                "safety_source": "TEXT NOT NULL DEFAULT 'auto'",
            },
        )

    @staticmethod
    def _table_exists(conn: sqlite3.Connection, name: str) -> bool:
        row = conn.execute(
            "SELECT 1 FROM sqlite_master WHERE type='table' AND name = ?", (name,)
        ).fetchone()
        return row is not None

    def _backfill_intel_schema(self, conn: sqlite3.Connection) -> None:
        if self._table_exists(conn, "stat_seen_orbitals"):
            conn.execute(
                """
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
                """
            )
        if self._table_exists(conn, "stat_mining_logs"):
            conn.execute(
                """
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
                """
            )
        if self._table_exists(conn, "stat_npc_engagements"):
            conn.execute(
                """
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
                """
            )
        conn.execute(
            """
            UPDATE structures
            SET safety_status = 'safe',
                safety_notes = CASE WHEN safety_notes = '' THEN 'Owned fleet structure' ELSE safety_notes END
            WHERE is_owned = 1 AND safety_status = 'unknown' AND safety_source != 'operator'
            """
        )

    # ------------------------------------------------------------------
    # Characters (live state + last known snapshot)
    # ------------------------------------------------------------------

    def upsert_character_state(self, snapshot: dict[str, Any]) -> None:
        now = utc_now()
        char_id = _as_str_id(snapshot.get("character_id"))
        char_name = str(snapshot.get("character_name") or "Unknown")
        if not char_id:
            raise ValueError("snapshot missing character_id")

        ship = snapshot.get("ship") or {}
        vitals = snapshot.get("vitals") or {}
        temp = snapshot.get("temperature") or {}
        shell = snapshot.get("shell") or {}
        sys_map = snapshot.get("system") or {}
        ships = snapshot.get("ships") or {}

        hostiles = 0
        for s in ships.get("ships") or []:
            if isinstance(s, dict) and is_hostile_ship(s):
                hostiles += 1

        sys_id = _as_str_id(
            sys_map.get("solar_system_id")
            or ship.get("solar_system_id")
            or snapshot.get("solar_system_id")
        )
        sys_name = sys_map.get("solar_system_name")

        with self.connect() as conn:
            conn.execute(
                """
                INSERT INTO characters (
                    character_id, character_name, connected, instance_id,
                    solar_system_id, solar_system_name,
                    ship_item_id, ship_name, ship_type, berthed, in_space,
                    hull_hp, hull_damage, fuel, fuel_capacity,
                    capacitor, capacitor_capacity, power_output, power_load,
                    cargo_used, cargo_capacity,
                    temp_internal, temp_external, temp_state,
                    shell_condition, shell_vitality,
                    warp_scrambled, hostiles_count,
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
                    ?, ?,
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
                    state_json = excluded.state_json,
                    last_seen_at = excluded.last_seen_at,
                    updated_at = excluded.updated_at
                """,
                (
                    char_id,
                    char_name,
                    1 if snapshot.get("connected", True) else 0,
                    snapshot.get("instance_id"),
                    sys_id,
                    sys_name,
                    _as_str_id(ship.get("ship_item_id") or snapshot.get("ship_item_id")),
                    ship.get("ship_name"),
                    ship.get("type_name"),
                    1 if ship.get("berthed") else 0 if ship.get("berthed") is not None else None,
                    1 if ship.get("in_space") else 0 if ship.get("in_space") is not None else None,
                    vitals.get("hull_hp"),
                    vitals.get("hull_damage"),
                    vitals.get("fuel"),
                    vitals.get("fuel_capacity"),
                    vitals.get("capacitor"),
                    vitals.get("capacitor_capacity"),
                    vitals.get("power_output"),
                    vitals.get("power_load"),
                    vitals.get("cargo_used"),
                    vitals.get("cargo_capacity"),
                    temp.get("internal"),
                    temp.get("external"),
                    temp.get("state"),
                    shell.get("condition"),
                    shell.get("vitality"),
                    1 if vitals.get("warp_scrambled") else 0 if vitals.get("warp_scrambled") is not None else None,
                    hostiles,
                    json.dumps(snapshot, separators=(",", ":")),
                    now,
                    now,
                ),
            )

    def mark_disconnected_except(self, active_character_ids: set[str]) -> list[str]:
        """Mark characters not in active_character_ids as disconnected. Returns newly disconnected names."""
        now = utc_now()
        with self.connect() as conn:
            rows = conn.execute(
                "SELECT character_id, character_name FROM characters WHERE connected = 1"
            ).fetchall()
            disconnected: list[str] = []
            for row in rows:
                if row["character_id"] not in active_character_ids:
                    conn.execute(
                        "UPDATE characters SET connected = 0, updated_at = ? WHERE character_id = ?",
                        (now, row["character_id"]),
                    )
                    disconnected.append(row["character_name"])
            return disconnected

    def list_characters(self) -> list[dict[str, Any]]:
        with self.connect() as conn:
            rows = conn.execute(
                """
                SELECT * FROM characters
                ORDER BY CAST(character_id AS INTEGER) ASC, character_id ASC
                """
            ).fetchall()
        results = []
        for row in rows:
            item = _row_to_dict(row)
            try:
                item["state"] = json.loads(item.pop("state_json") or "{}")
            except json.JSONDecodeError:
                item["state"] = {}
            item["connected"] = bool(item["connected"])
            item["berthed"] = bool(item["berthed"]) if item["berthed"] is not None else None
            item["in_space"] = bool(item["in_space"]) if item["in_space"] is not None else None
            item["warp_scrambled"] = (
                bool(item["warp_scrambled"]) if item["warp_scrambled"] is not None else None
            )
            results.append(item)
        return results

    def set_character_activity(
        self,
        identifier: str,
        status: str = "",
        text: str = "",
        source: str = "agent",
    ) -> dict[str, Any] | None:
        ident = str(identifier or "").strip()
        if not ident:
            raise ValueError("character identifier is required")

        clean_text = str(text or "").strip()
        if len(clean_text) > 240:
            raise ValueError("activity text must be <= 240 characters")

        clean_status = str(status or "").strip().lower()
        clearing = clean_status in ("clear", "auto") or (clean_status == "" and clean_text == "")
        if clearing:
            clean_status = ""
            clean_text = ""
            clean_source = ""
            updated_at: str | None = None
        else:
            if clean_status == "" and clean_text != "":
                clean_status = "working"
            if clean_status not in VALID_ACTIVITY_STATUSES:
                raise ValueError("status must be one of: working, idle, clear")
            if clean_status == "working" and clean_text == "":
                raise ValueError("activity text is required when status is working")
            clean_source = str(source or "").strip().lower() or "agent"
            if clean_source not in VALID_ACTIVITY_SOURCES:
                raise ValueError("source must be one of: agent, operator, runner")
            updated_at = utc_now()

        with self.connect() as conn:
            row = conn.execute(
                """
                SELECT character_id, character_name
                FROM characters
                WHERE character_id = ? OR LOWER(character_name) = LOWER(?)
                LIMIT 1
                """,
                (ident, ident),
            ).fetchone()
            if not row:
                return None
            char_id = str(row["character_id"])
            char_name = str(row["character_name"])
            conn.execute(
                """
                UPDATE characters
                SET activity_status = ?,
                    activity_text = ?,
                    activity_source = ?,
                    activity_updated_at = ?
                WHERE character_id = ?
                """,
                (clean_status, clean_text, clean_source, updated_at, char_id),
            )
        return {
            "character_id": char_id,
            "character_name": char_name,
            "activity_status": clean_status,
            "activity_text": clean_text,
            "activity_source": clean_source,
            "activity_updated_at": updated_at,
        }

    # ------------------------------------------------------------------
    # Shared Galactic Intel: Systems & Structures
    # ------------------------------------------------------------------

    def upsert_system(self, sys_map: dict[str, Any], discovered_by: str | None = None) -> None:
        sys_id = _as_str_id(sys_map.get("solar_system_id"))
        if not sys_id:
            return
        now = utc_now()
        region_name = sys_map.get("region_name") or sys_map.get("region")
        spectral_class = sys_map.get("spectral_class")
        planet_count = sys_map.get("planet_count")
        moon_count = sys_map.get("moon_count")
        asteroid_belt_count = sys_map.get("asteroid_belt_count")

        cand_status = str(sys_map.get("safety_status") or "").strip().lower()
        cand_notes = str(sys_map.get("safety_notes") or "").strip()
        cand_source = str(sys_map.get("safety_source") or "auto").strip().lower() or "auto"
        if cand_status not in VALID_SAFETY_STATUSES:
            inf_idx = sys_map.get("infestation_index")
            inf_lbl = str(sys_map.get("infestation_label") or "").lower()
            if (isinstance(inf_idx, (int, float)) and inf_idx >= 4) or any(
                k in inf_lbl for k in ("critical", "severe", "extreme", "high")
            ):
                cand_status = "caution"
                cand_notes = cand_notes or "Elevated infestation index"
            else:
                cand_status = "unknown"
        if cand_source not in VALID_SAFETY_SOURCES:
            cand_source = "auto"

        with self.connect() as conn:
            ex = conn.execute(
                "SELECT safety_status, safety_notes, safety_source FROM systems WHERE solar_system_id = ?",
                (sys_id,),
            ).fetchone()
            if ex:
                cand_status, cand_notes, cand_source = _resolve_auto_safety(
                    ex["safety_status"],
                    ex["safety_notes"],
                    ex["safety_source"],
                    cand_status,
                    cand_notes,
                    cand_source,
                )
            conn.execute(
                """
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
                """,
                (
                    sys_id,
                    sys_map.get("solar_system_name"),
                    sys_map.get("resource_label"),
                    sys_map.get("resource_potential"),
                    sys_map.get("infestation_label"),
                    sys_map.get("infestation_index"),
                    sys_map.get("crude_label"),
                    json.dumps(sys_map.get("composition") or [], separators=(",", ":")),
                    region_name,
                    spectral_class,
                    planet_count,
                    moon_count,
                    asteroid_belt_count,
                    cand_status,
                    cand_notes,
                    cand_source,
                    discovered_by,
                    now,
                    now,
                ),
            )

    def list_systems(self) -> list[dict[str, Any]]:
        with self.connect() as conn:
            rows = conn.execute(
                "SELECT * FROM systems ORDER BY last_seen_at DESC"
            ).fetchall()
        out = []
        for row in rows:
            item = _row_to_dict(row)
            try:
                item["composition"] = json.loads(item.pop("composition_json") or "[]")
            except json.JSONDecodeError:
                item["composition"] = []
            out.append(item)
        return out

    def upsert_structures(
        self,
        structures: list[dict[str, Any]],
        *,
        owner_character: str | None = None,
        is_owned: bool = False,
        default_system_id: str | None = None,
        default_system_name: str | None = None,
    ) -> None:
        now = utc_now()
        with self.connect() as conn:
            for s in structures:
                sid = _as_str_id(
                    s.get("structure_id") or s.get("item_id") or s.get("ball_id") or s.get("id")
                )
                if not sid:
                    continue
                orb_id = _as_str_id(s.get("orbital_id")) or ""
                orb_name = str(s.get("orbital_name") or "").strip()
                cand_status = str(s.get("safety_status") or "").strip().lower()
                cand_notes = str(s.get("safety_notes") or "").strip()
                cand_source = str(s.get("safety_source") or "auto").strip().lower() or "auto"
                if cand_status not in VALID_SAFETY_STATUSES:
                    if is_owned:
                        cand_status = "safe"
                        cand_notes = cand_notes or "Owned fleet structure"
                    else:
                        cand_status = "unknown"
                if cand_source not in VALID_SAFETY_SOURCES:
                    cand_source = "auto"

                ex = conn.execute(
                    "SELECT safety_status, safety_notes, safety_source FROM structures WHERE structure_id = ?",
                    (sid,),
                ).fetchone()
                if ex:
                    cand_status, cand_notes, cand_source = _resolve_auto_safety(
                        ex["safety_status"],
                        ex["safety_notes"],
                        ex["safety_source"],
                        cand_status,
                        cand_notes,
                        cand_source,
                    )

                conn.execute(
                    """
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
                    """,
                    (
                        sid,
                        s.get("name") or s.get("structure_name"),
                        s.get("type_name") or s.get("kind"),
                        _as_str_id(s.get("solar_system_id")) or default_system_id,
                        s.get("solar_system_name") or default_system_name,
                        orb_id,
                        orb_name,
                        cand_status,
                        cand_notes,
                        cand_source,
                        owner_character if is_owned else s.get("owner_name"),
                        1 if is_owned else 0,
                        json.dumps(s, separators=(",", ":")),
                        now,
                    ),
                )

    def list_structures(self) -> list[dict[str, Any]]:
        with self.connect() as conn:
            rows = conn.execute(
                "SELECT * FROM structures ORDER BY is_owned DESC, last_seen_at DESC"
            ).fetchall()
        out = []
        for row in rows:
            item = _row_to_dict(row)
            item["is_owned"] = bool(item["is_owned"])
            try:
                item["details"] = json.loads(item.pop("details_json") or "{}")
            except json.JSONDecodeError:
                item["details"] = {}
            out.append(item)
        return out

    # ------------------------------------------------------------------
    # Expanded Galactic Intel: Orbitals, Resources, NPCs, Rifts, Safety
    # ------------------------------------------------------------------

    @staticmethod
    def _lookup_system_name(conn: sqlite3.Connection, sys_id: str) -> str | None:
        row = conn.execute(
            "SELECT solar_system_name FROM systems WHERE solar_system_id = ?",
            (sys_id,),
        ).fetchone()
        if row and row["solar_system_name"]:
            return str(row["solar_system_name"])
        return None

    def resolve_nearest_orbital(
        self,
        solar_system_id: str,
        position: list[float] | tuple[float, float, float] | None,
    ) -> tuple[str, str] | None:
        sys_id = str(solar_system_id or "").strip()
        if not sys_id or not position or len(position) != 3:
            return None
        try:
            px, py, pz = float(position[0]), float(position[1]), float(position[2])
        except (TypeError, ValueError):
            return None
        with self.connect() as conn:
            rows = conn.execute(
                """
                SELECT orbital_id, orbital_name, pos_x, pos_y, pos_z
                FROM intel_orbitals
                WHERE solar_system_id = ? AND pos_x IS NOT NULL AND pos_y IS NOT NULL AND pos_z IS NOT NULL
                """,
                (sys_id,),
            ).fetchall()
        best_dist = math.inf
        best: tuple[str, str] | None = None
        for r in rows:
            dx = px - float(r["pos_x"])
            dy = py - float(r["pos_y"])
            dz = pz - float(r["pos_z"])
            d = math.sqrt(dx * dx + dy * dy + dz * dz)
            if d < best_dist:
                best_dist = d
                best = (str(r["orbital_id"]), str(r["orbital_name"]))
        return best

    def upsert_orbital(
        self,
        *,
        solar_system_id: str,
        orbital_id: str | None = None,
        orbital_name: str | None = None,
        orbital_kind: str = "Orbital",
        solar_system_name: str | None = None,
        pos: list[float] | tuple[float, float, float] | None = None,
        safety_status: str | None = None,
        safety_notes: str = "",
        safety_source: str = "auto",
        discovered_by: str | None = None,
    ) -> dict[str, Any]:
        sys_id = str(solar_system_id or "").strip()
        oid = str(orbital_id or orbital_name or "").strip()
        oname = str(orbital_name or oid).strip()
        if not sys_id or not oid:
            raise ValueError("solar_system_id and orbital_id (or orbital_name) are required")
        kind = str(orbital_kind or "Orbital").strip() or "Orbital"
        cand_src = str(safety_source or "auto").strip().lower()
        if cand_src not in VALID_SAFETY_SOURCES:
            cand_src = "auto"
        cand_st = str(safety_status or "").strip().lower()
        cand_notes = str(safety_notes or "").strip()
        if cand_st not in VALID_SAFETY_STATUSES:
            if kind.lower() == "sun":
                cand_st = "dangerous"
                cand_notes = cand_notes or "Solar thermal hazard — never warp/cast directly to a Sun"
            else:
                cand_st = "unknown"
        px = py = pz = None
        if pos and len(pos) == 3:
            px, py, pz = float(pos[0]), float(pos[1]), float(pos[2])

        now = utc_now()
        with self.connect() as conn:
            sys_name = (solar_system_name or "").strip() or self._lookup_system_name(conn, sys_id)
            ex = conn.execute(
                "SELECT id, safety_status, safety_notes, safety_source FROM intel_orbitals WHERE solar_system_id = ? AND orbital_id = ?",
                (sys_id, oid),
            ).fetchone()
            if ex:
                final_st, final_notes, final_src = _resolve_auto_safety(
                    ex["safety_status"],
                    ex["safety_notes"],
                    ex["safety_source"],
                    cand_st,
                    cand_notes,
                    cand_src,
                )
                conn.execute(
                    """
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
                    """,
                    (
                        sys_name or "",
                        oname,
                        kind,
                        kind,
                        kind,
                        px,
                        py,
                        pz,
                        final_st,
                        final_notes,
                        final_src,
                        (discovered_by or "").strip(),
                        now,
                        ex["id"],
                    ),
                )
                row = conn.execute("SELECT * FROM intel_orbitals WHERE id = ?", (ex["id"],)).fetchone()
                return _row_to_dict(row)

            cur = conn.execute(
                """
                INSERT INTO intel_orbitals (
                    solar_system_id, solar_system_name, orbital_id, orbital_name, orbital_kind,
                    pos_x, pos_y, pos_z, safety_status, safety_notes, safety_source,
                    discovered_by, first_seen_at, last_seen_at
                ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
                """,
                (
                    sys_id,
                    sys_name,
                    oid,
                    oname,
                    kind,
                    px,
                    py,
                    pz,
                    cand_st,
                    cand_notes,
                    cand_src,
                    (discovered_by or "").strip() or None,
                    now,
                    now,
                ),
            )
            row = conn.execute("SELECT * FROM intel_orbitals WHERE id = ?", (cur.lastrowid,)).fetchone()
            return _row_to_dict(row)

    def upsert_resource(
        self,
        *,
        solar_system_id: str,
        resource_name: str,
        solar_system_name: str | None = None,
        orbital_id: str = "",
        orbital_name: str = "",
        resource_category: str | None = None,
        source_object_type: str = "",
        quantity_hint: str = "",
        seen_by: str = "",
        notes: str = "",
    ) -> dict[str, Any]:
        sys_id = str(solar_system_id or "").strip()
        rname = str(resource_name or "").strip()
        if not sys_id or not rname:
            raise ValueError("solar_system_id and resource_name are required")
        oid = str(orbital_id or "").strip()
        oname = str(orbital_name or oid).strip()
        src_type = str(source_object_type or "").strip()
        cat = str(resource_category or "").strip().lower()
        if cat not in VALID_RESOURCE_CATEGORIES:
            cat = classify_resource_category(rname, src_type)
        now = utc_now()
        with self.connect() as conn:
            sys_name = (solar_system_name or "").strip() or self._lookup_system_name(conn, sys_id)
            ex = conn.execute(
                """
                SELECT id, seen_by, quantity_hint, notes
                FROM intel_resources
                WHERE solar_system_id = ? AND orbital_id = ? AND resource_name = ? AND source_object_type = ?
                """,
                (sys_id, oid, rname, src_type),
            ).fetchone()
            if ex:
                conn.execute(
                    """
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
                    """,
                    (
                        sys_name or "",
                        oname,
                        cat,
                        quantity_hint.strip() or ex["quantity_hint"],
                        _merge_seen_by(ex["seen_by"], seen_by),
                        notes.strip() or ex["notes"],
                        now,
                        ex["id"],
                    ),
                )
                row = conn.execute("SELECT * FROM intel_resources WHERE id = ?", (ex["id"],)).fetchone()
                return _row_to_dict(row)

            cur = conn.execute(
                """
                INSERT INTO intel_resources (
                    solar_system_id, solar_system_name, orbital_id, orbital_name,
                    resource_name, resource_category, source_object_type, quantity_hint,
                    observed_count, seen_by, notes, first_seen_at, last_seen_at
                ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?)
                """,
                (
                    sys_id,
                    sys_name,
                    oid,
                    oname,
                    rname,
                    cat,
                    src_type,
                    quantity_hint.strip(),
                    seen_by.strip(),
                    notes.strip(),
                    now,
                    now,
                ),
            )
            row = conn.execute("SELECT * FROM intel_resources WHERE id = ?", (cur.lastrowid,)).fetchone()
            return _row_to_dict(row)

    def upsert_npc_sighting(
        self,
        *,
        solar_system_id: str,
        npc_type: str,
        solar_system_name: str | None = None,
        orbital_id: str = "",
        orbital_name: str = "",
        npc_name: str = "",
        disposition: str | None = None,
        safety_status: str | None = None,
        safety_notes: str = "",
        safety_source: str = "auto",
        count_on_grid: int = 1,
        attacked_player: bool = False,
        seen_by: str = "",
    ) -> dict[str, Any]:
        sys_id = str(solar_system_id or "").strip()
        ntype = str(npc_type or "").strip()
        if not sys_id or not ntype:
            raise ValueError("solar_system_id and npc_type are required")
        oid = str(orbital_id or "").strip()
        oname = str(orbital_name or oid).strip()
        nname = str(npc_name or ntype).strip()
        cnt = max(1, int(count_on_grid or 1))
        def_disp, def_safe, def_notes = default_npc_safety(ntype, attacked_player)
        disp = str(disposition or "").strip().lower()
        if disp not in VALID_NPC_DISPOSITIONS:
            disp = def_disp
        cand_st = str(safety_status or "").strip().lower()
        if cand_st not in VALID_SAFETY_STATUSES:
            cand_st = def_safe
        cand_notes = str(safety_notes or "").strip() or def_notes
        cand_src = str(safety_source or "auto").strip().lower()
        if cand_src not in VALID_SAFETY_SOURCES:
            cand_src = "auto"
        att_int = 1 if attacked_player else 0
        now = utc_now()

        with self.connect() as conn:
            sys_name = (solar_system_name or "").strip() or (
                None if sys_id == "*" else self._lookup_system_name(conn, sys_id)
            )
            ex = conn.execute(
                "SELECT * FROM intel_npcs WHERE solar_system_id = ? AND orbital_id = ? AND npc_type = ?",
                (sys_id, oid, ntype),
            ).fetchone()
            if ex:
                final_st, final_notes, final_src = _resolve_auto_safety(
                    ex["safety_status"],
                    ex["safety_notes"],
                    ex["safety_source"],
                    cand_st,
                    cand_notes,
                    cand_src,
                )
                final_disp = ex["disposition"]
                if ex["safety_source"] != "operator" or cand_src == "operator":
                    if disp == "hostile" or final_disp in ("", "unknown") or cand_src == "operator":
                        final_disp = disp
                conn.execute(
                    """
                    UPDATE intel_npcs
                    SET solar_system_name = COALESCE(NULLIF(?, ''), solar_system_name),
                        orbital_name = COALESCE(NULLIF(?, ''), orbital_name),
                        npc_name = COALESCE(NULLIF(?, ''), npc_name),
                        disposition = ?,
                        safety_status = ?,
                        safety_notes = ?,
                        safety_source = ?,
                        sightings_count = sightings_count + 1,
                        max_seen_together = MAX(max_seen_together, ?),
                        attacked_player = MAX(attacked_player, ?),
                        seen_by = ?,
                        last_seen_at = ?
                    WHERE id = ?
                    """,
                    (
                        sys_name or "",
                        oname,
                        nname,
                        final_disp,
                        final_st,
                        final_notes,
                        final_src,
                        cnt,
                        att_int,
                        _merge_seen_by(ex["seen_by"], seen_by),
                        now,
                        ex["id"],
                    ),
                )
                row = conn.execute("SELECT * FROM intel_npcs WHERE id = ?", (ex["id"],)).fetchone()
            else:
                cur = conn.execute(
                    """
                    INSERT INTO intel_npcs (
                        solar_system_id, solar_system_name, orbital_id, orbital_name,
                        npc_type, npc_name, disposition, safety_status, safety_notes, safety_source,
                        sightings_count, max_seen_together, attacked_player, seen_by, first_seen_at, last_seen_at
                    ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?, ?)
                    """,
                    (
                        sys_id,
                        sys_name,
                        oid,
                        oname,
                        ntype,
                        nname,
                        disp,
                        cand_st,
                        cand_notes,
                        cand_src,
                        cnt,
                        att_int,
                        seen_by.strip(),
                        now,
                        now,
                    ),
                )
                row = conn.execute("SELECT * FROM intel_npcs WHERE id = ?", (cur.lastrowid,)).fetchone()
        res = _row_to_dict(row)
        res["attacked_player"] = bool(res["attacked_player"])
        return res

    def upsert_rift(
        self,
        *,
        solar_system_id: str,
        rift_id: str | None = None,
        rift_name: str | None = None,
        solar_system_name: str | None = None,
        orbital_id: str = "",
        orbital_name: str = "",
        rift_type: str = "Rift",
        status: str = "active",
        destination_system_id: str | None = None,
        destination_system_name: str | None = None,
        safety_status: str = "caution",
        safety_notes: str = "",
        safety_source: str = "auto",
        pos: list[float] | tuple[float, float, float] | None = None,
        distance_m: float | None = None,
        seen_by: str = "",
        notes: str = "",
    ) -> dict[str, Any]:
        sys_id = str(solar_system_id or "").strip()
        rid = str(rift_id or rift_name or "").strip()
        rname = str(rift_name or rid).strip()
        if not sys_id or not rid:
            raise ValueError("solar_system_id and rift_id (or rift_name) are required")
        oid = str(orbital_id or "").strip()
        oname = str(orbital_name or oid).strip()
        rtype = str(rift_type or "Rift").strip() or "Rift"
        st = str(status or "active").strip().lower()
        if st not in VALID_RIFT_STATUSES:
            st = "active"
        cand_st = str(safety_status or "caution").strip().lower()
        if cand_st not in VALID_SAFETY_STATUSES:
            cand_st = "caution"
        cand_src = str(safety_source or "auto").strip().lower()
        if cand_src not in VALID_SAFETY_SOURCES:
            cand_src = "auto"
        px = py = pz = None
        if pos and len(pos) == 3:
            px, py, pz = float(pos[0]), float(pos[1]), float(pos[2])
        now = utc_now()

        with self.connect() as conn:
            sys_name = (solar_system_name or "").strip() or self._lookup_system_name(conn, sys_id)
            ex = conn.execute(
                "SELECT * FROM intel_rifts WHERE solar_system_id = ? AND rift_id = ?",
                (sys_id, rid),
            ).fetchone()
            if ex:
                final_st, final_notes, final_src = _resolve_auto_safety(
                    ex["safety_status"],
                    ex["safety_notes"],
                    ex["safety_source"],
                    cand_st,
                    safety_notes.strip(),
                    cand_src,
                )
                conn.execute(
                    """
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
                    """,
                    (
                        sys_name or "",
                        oid,
                        oname,
                        rname,
                        rtype,
                        st,
                        (destination_system_id or "").strip(),
                        (destination_system_name or "").strip(),
                        final_st,
                        final_notes,
                        final_src,
                        px,
                        py,
                        pz,
                        distance_m,
                        _merge_seen_by(ex["seen_by"], seen_by),
                        notes.strip() or ex["notes"],
                        now,
                        ex["id"],
                    ),
                )
                row = conn.execute("SELECT * FROM intel_rifts WHERE id = ?", (ex["id"],)).fetchone()
                out = _row_to_dict(row)
                out["is_new"] = False
                return out

            cur = conn.execute(
                """
                INSERT INTO intel_rifts (
                    solar_system_id, solar_system_name, orbital_id, orbital_name,
                    rift_id, rift_name, rift_type, status,
                    destination_system_id, destination_system_name,
                    safety_status, safety_notes, safety_source,
                    pos_x, pos_y, pos_z, distance_m, seen_by, notes,
                    first_seen_at, last_seen_at
                ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
                """,
                (
                    sys_id,
                    sys_name,
                    oid,
                    oname,
                    rid,
                    rname,
                    rtype,
                    st,
                    (destination_system_id or "").strip() or None,
                    (destination_system_name or "").strip() or None,
                    cand_st,
                    safety_notes.strip(),
                    cand_src,
                    px,
                    py,
                    pz,
                    distance_m,
                    seen_by.strip(),
                    notes.strip(),
                    now,
                    now,
                ),
            )
            row = conn.execute("SELECT * FROM intel_rifts WHERE id = ?", (cur.lastrowid,)).fetchone()
            out = _row_to_dict(row)
            out["is_new"] = True
            return out

    def set_intel_safety(
        self,
        *,
        entity_type: str,
        entity_id: str,
        safety_status: str,
        safety_notes: str = "",
        safety_source: str = "operator",
    ) -> dict[str, Any] | None:
        etype = (entity_type or "").strip().lower()
        eid = str(entity_id or "").strip()
        status = (safety_status or "").strip().lower()
        notes = (safety_notes or "").strip()
        source = (safety_source or "operator").strip().lower()
        if not eid:
            raise ValueError("entity_id is required")
        if status not in VALID_SAFETY_STATUSES:
            raise ValueError(f"invalid safety_status '{safety_status}'")
        if source not in VALID_SAFETY_SOURCES:
            raise ValueError(f"invalid safety_source '{safety_source}'")
        now = utc_now()

        with self.connect() as conn:
            if etype in ("system", "systems"):
                cur = conn.execute(
                    "UPDATE systems SET safety_status = ?, safety_notes = ?, safety_source = ?, last_seen_at = ? WHERE solar_system_id = ?",
                    (status, notes, source, now, eid),
                )
            elif etype in ("orbital", "orbitals", "location", "locations"):
                if eid.isdigit():
                    cur = conn.execute(
                        "UPDATE intel_orbitals SET safety_status = ?, safety_notes = ?, safety_source = ?, last_seen_at = ? WHERE id = ? OR orbital_id = ?",
                        (status, notes, source, now, int(eid), eid),
                    )
                else:
                    cur = conn.execute(
                        "UPDATE intel_orbitals SET safety_status = ?, safety_notes = ?, safety_source = ?, last_seen_at = ? WHERE orbital_id = ?",
                        (status, notes, source, now, eid),
                    )
            elif etype in ("npc", "npcs"):
                if eid.isdigit():
                    cur = conn.execute(
                        "UPDATE intel_npcs SET safety_status = ?, safety_notes = ?, safety_source = ?, last_seen_at = ? WHERE id = ?",
                        (status, notes, source, now, int(eid)),
                    )
                else:
                    cur = conn.execute(
                        "UPDATE intel_npcs SET safety_status = ?, safety_notes = ?, safety_source = ?, last_seen_at = ? WHERE LOWER(npc_type) = LOWER(?)",
                        (status, notes, source, now, eid),
                    )
            elif etype in ("rift", "rifts"):
                if eid.isdigit():
                    cur = conn.execute(
                        "UPDATE intel_rifts SET safety_status = ?, safety_notes = ?, safety_source = ?, last_seen_at = ? WHERE id = ? OR rift_id = ?",
                        (status, notes, source, now, int(eid), eid),
                    )
                else:
                    cur = conn.execute(
                        "UPDATE intel_rifts SET safety_status = ?, safety_notes = ?, safety_source = ?, last_seen_at = ? WHERE rift_id = ?",
                        (status, notes, source, now, eid),
                    )
            elif etype in ("structure", "structures"):
                cur = conn.execute(
                    "UPDATE structures SET safety_status = ?, safety_notes = ?, safety_source = ?, last_seen_at = ? WHERE structure_id = ?",
                    (status, notes, source, now, eid),
                )
            else:
                raise ValueError(f"unsupported entity_type '{entity_type}'")
            if cur.rowcount == 0:
                return None
        return {
            "entity_type": etype.rstrip("s") if etype != "systems" else "system",
            "entity_id": eid,
            "safety_status": status,
            "safety_notes": notes,
            "safety_source": source,
        }

    def query_intel(
        self,
        data_type: str,
        *,
        page: int = 1,
        page_size: int = 25,
        sort_by: str = "",
        sort_dir: str = "desc",
        query: str = "",
        system: str = "",
        orbital: str = "",
        safety: str = "",
        kind: str = "",
        category: str = "",
        disposition: str = "",
        status: str = "",
        owned: str = "",
        entity_type: str = "",
        has_rifts: str = "",
        attacked_only: str = "",
    ) -> dict[str, Any]:
        dt = (data_type or "").strip().lower()
        if dt not in VALID_INTEL_TYPES:
            raise ValueError(f"invalid intel type '{data_type}'")
        page = max(1, int(page or 1))
        page_size = max(1, min(int(page_size or 25), 200))
        sdir = "asc" if str(sort_dir or "").strip().lower() == "asc" else "desc"
        dir_sql = sdir.upper()

        clauses: list[str] = []
        params: list[Any] = []

        def add_like(exprs: list[str], term: str) -> None:
            t = (term or "").strip()
            if not t:
                return
            like = f"%{t}%"
            clauses.append("(" + " OR ".join(f"{e} LIKE ?" for e in exprs) + ")")
            params.extend([like] * len(exprs))

        def where_sql() -> str:
            return f"WHERE {' AND '.join(clauses)}" if clauses else ""

        with self.connect() as conn:
            if dt == "systems":
                sort_cols = {
                    "solar_system_name": "COALESCE(s.solar_system_name, s.solar_system_id)",
                    "solar_system_id": "s.solar_system_id",
                    "region_name": "COALESCE(s.region_name, '')",
                    "spectral_class": "COALESCE(s.spectral_class, '')",
                    "resource_potential": "COALESCE(s.resource_potential, -1)",
                    "infestation_index": "COALESCE(s.infestation_index, -1)",
                    "safety_status": "s.safety_status",
                    "orbitals_count": "orbitals_count",
                    "resources_count": "resources_count",
                    "npcs_count": "npcs_count",
                    "rifts_count": "rifts_count",
                    "structures_count": "structures_count",
                    "discovered_by": "COALESCE(s.discovered_by, '')",
                    "last_seen_at": "s.last_seen_at",
                }
                skey = sort_by if sort_by in sort_cols else "last_seen_at"
                sexpr = sort_cols[skey]
                if system and system != "all":
                    clauses.append("(s.solar_system_id = ? OR LOWER(COALESCE(s.solar_system_name,'')) = LOWER(?))")
                    params.extend([system, system])
                if safety and safety != "all":
                    clauses.append("s.safety_status = ?")
                    params.append(safety.lower())
                if str(has_rifts).lower() in ("true", "1"):
                    clauses.append("COALESCE(rf.cnt, 0) > 0")
                add_like(
                    [
                        "s.solar_system_name",
                        "s.solar_system_id",
                        "COALESCE(s.region_name,'')",
                        "COALESCE(s.resource_label,'')",
                        "COALESCE(s.infestation_label,'')",
                        "COALESCE(s.discovered_by,'')",
                        "COALESCE(s.safety_notes,'')",
                    ],
                    query,
                )
                base_from = """
                    FROM systems s
                    LEFT JOIN (SELECT solar_system_id, COUNT(*) AS cnt FROM intel_orbitals GROUP BY solar_system_id) ob ON ob.solar_system_id = s.solar_system_id
                    LEFT JOIN (SELECT solar_system_id, COUNT(*) AS cnt FROM intel_resources GROUP BY solar_system_id) rs ON rs.solar_system_id = s.solar_system_id
                    LEFT JOIN (SELECT solar_system_id, COUNT(*) AS cnt FROM intel_npcs GROUP BY solar_system_id) np ON np.solar_system_id = s.solar_system_id
                    LEFT JOIN (SELECT solar_system_id, COUNT(*) AS cnt FROM intel_rifts WHERE status = 'active' GROUP BY solar_system_id) rf ON rf.solar_system_id = s.solar_system_id
                    LEFT JOIN (SELECT solar_system_id, COUNT(*) AS cnt FROM structures GROUP BY solar_system_id) st ON st.solar_system_id = s.solar_system_id
                """
                w = where_sql()
                total = conn.execute(f"SELECT COUNT(*) {base_from} {w}", params).fetchone()[0]
                total_pages = max(1, (total + page_size - 1) // page_size)
                if page > total_pages:
                    page = total_pages
                offset = (page - 1) * page_size
                rows = conn.execute(
                    f"""
                    SELECT s.*,
                           COALESCE(ob.cnt, 0) AS orbitals_count,
                           COALESCE(rs.cnt, 0) AS resources_count,
                           COALESCE(np.cnt, 0) AS npcs_count,
                           COALESCE(rf.cnt, 0) AS rifts_count,
                           COALESCE(st.cnt, 0) AS structures_count
                    {base_from} {w}
                    ORDER BY {sexpr} {dir_sql}, s.solar_system_id ASC
                    LIMIT ? OFFSET ?
                    """,
                    [*params, page_size, offset],
                ).fetchall()
                items = []
                for r in rows:
                    d = _row_to_dict(r)
                    try:
                        d["composition"] = json.loads(d.pop("composition_json") or "[]")
                    except json.JSONDecodeError:
                        d["composition"] = []
                    items.append(d)
                facets = {"safety_statuses": sorted(VALID_SAFETY_STATUSES)}

            elif dt == "orbitals":
                sort_cols = {
                    "orbital_name": "o.orbital_name",
                    "orbital_kind": "o.orbital_kind",
                    "solar_system_name": "COALESCE(o.solar_system_name, o.solar_system_id)",
                    "safety_status": "o.safety_status",
                    "resources_count": "resources_count",
                    "npcs_count": "npcs_count",
                    "rifts_count": "rifts_count",
                    "discovered_by": "COALESCE(o.discovered_by, '')",
                    "last_seen_at": "o.last_seen_at",
                }
                skey = sort_by if sort_by in sort_cols else "last_seen_at"
                sexpr = sort_cols[skey]
                if system and system != "all":
                    clauses.append("(o.solar_system_id = ? OR LOWER(COALESCE(o.solar_system_name,'')) = LOWER(?))")
                    params.extend([system, system])
                if kind and kind != "all":
                    clauses.append("LOWER(o.orbital_kind) = LOWER(?)")
                    params.append(kind)
                if safety and safety != "all":
                    clauses.append("o.safety_status = ?")
                    params.append(safety.lower())
                if orbital:
                    clauses.append("(o.orbital_id = ? OR LOWER(o.orbital_name) LIKE LOWER(?))")
                    params.extend([orbital, f"%{orbital}%"])
                add_like(
                    ["o.orbital_name", "o.orbital_id", "o.orbital_kind", "COALESCE(o.solar_system_name,'')", "o.solar_system_id", "o.safety_notes", "COALESCE(o.discovered_by,'')"],
                    query,
                )
                base_from = """
                    FROM intel_orbitals o
                    LEFT JOIN (SELECT solar_system_id, orbital_id, COUNT(*) AS cnt FROM intel_resources WHERE orbital_id != '' GROUP BY solar_system_id, orbital_id) rs
                      ON rs.solar_system_id = o.solar_system_id AND rs.orbital_id = o.orbital_id
                    LEFT JOIN (SELECT solar_system_id, orbital_id, COUNT(*) AS cnt FROM intel_npcs WHERE orbital_id != '' GROUP BY solar_system_id, orbital_id) np
                      ON np.solar_system_id = o.solar_system_id AND np.orbital_id = o.orbital_id
                    LEFT JOIN (SELECT solar_system_id, orbital_id, COUNT(*) AS cnt FROM intel_rifts WHERE status = 'active' AND orbital_id != '' GROUP BY solar_system_id, orbital_id) rf
                      ON rf.solar_system_id = o.solar_system_id AND rf.orbital_id = o.orbital_id
                """
                w = where_sql()
                total = conn.execute(f"SELECT COUNT(*) {base_from} {w}", params).fetchone()[0]
                total_pages = max(1, (total + page_size - 1) // page_size)
                if page > total_pages:
                    page = total_pages
                offset = (page - 1) * page_size
                rows = conn.execute(
                    f"""
                    SELECT o.*,
                           COALESCE(rs.cnt, 0) AS resources_count,
                           COALESCE(np.cnt, 0) AS npcs_count,
                           COALESCE(rf.cnt, 0) AS rifts_count
                    {base_from} {w}
                    ORDER BY {sexpr} {dir_sql}, o.id DESC
                    LIMIT ? OFFSET ?
                    """,
                    [*params, page_size, offset],
                ).fetchall()
                items = [_row_to_dict(r) for r in rows]
                kinds = [r[0] for r in conn.execute("SELECT DISTINCT orbital_kind FROM intel_orbitals WHERE orbital_kind != '' ORDER BY orbital_kind").fetchall()]
                facets = {"kinds": kinds, "safety_statuses": sorted(VALID_SAFETY_STATUSES)}

            elif dt == "resources":
                sort_cols = {
                    "resource_name": "r.resource_name",
                    "resource_category": "r.resource_category",
                    "source_object_type": "r.source_object_type",
                    "solar_system_name": "COALESCE(r.solar_system_name, r.solar_system_id)",
                    "orbital_name": "r.orbital_name",
                    "observed_count": "r.observed_count",
                    "seen_by": "r.seen_by",
                    "last_seen_at": "r.last_seen_at",
                }
                skey = sort_by if sort_by in sort_cols else "last_seen_at"
                sexpr = sort_cols[skey]
                if system and system != "all":
                    clauses.append("(r.solar_system_id = ? OR LOWER(COALESCE(r.solar_system_name,'')) = LOWER(?))")
                    params.extend([system, system])
                if orbital:
                    clauses.append("(r.orbital_id = ? OR LOWER(r.orbital_name) LIKE LOWER(?))")
                    params.extend([orbital, f"%{orbital}%"])
                if category and category != "all":
                    clauses.append("r.resource_category = ?")
                    params.append(category.lower())
                add_like(
                    ["r.resource_name", "r.resource_category", "r.source_object_type", "r.orbital_name", "COALESCE(r.solar_system_name,'')", "r.solar_system_id", "r.seen_by", "r.notes"],
                    query,
                )
                w = where_sql()
                total = conn.execute(f"SELECT COUNT(*) FROM intel_resources r {w}", params).fetchone()[0]
                total_pages = max(1, (total + page_size - 1) // page_size)
                if page > total_pages:
                    page = total_pages
                offset = (page - 1) * page_size
                rows = conn.execute(
                    f"SELECT r.* FROM intel_resources r {w} ORDER BY {sexpr} {dir_sql}, r.id DESC LIMIT ? OFFSET ?",
                    [*params, page_size, offset],
                ).fetchall()
                items = [_row_to_dict(r) for r in rows]
                facets = {"categories": sorted(VALID_RESOURCE_CATEGORIES)}

            elif dt == "npcs":
                sort_cols = {
                    "npc_type": "n.npc_type",
                    "npc_name": "n.npc_name",
                    "disposition": "n.disposition",
                    "safety_status": "n.safety_status",
                    "solar_system_name": "COALESCE(n.solar_system_name, n.solar_system_id)",
                    "orbital_name": "n.orbital_name",
                    "sightings_count": "n.sightings_count",
                    "max_seen_together": "n.max_seen_together",
                    "attacked_player": "n.attacked_player",
                    "last_seen_at": "n.last_seen_at",
                }
                skey = sort_by if sort_by in sort_cols else "last_seen_at"
                sexpr = sort_cols[skey]
                if system and system != "all":
                    clauses.append("(n.solar_system_id = ? OR LOWER(COALESCE(n.solar_system_name,'')) = LOWER(?))")
                    params.extend([system, system])
                if orbital:
                    clauses.append("(n.orbital_id = ? OR LOWER(n.orbital_name) LIKE LOWER(?))")
                    params.extend([orbital, f"%{orbital}%"])
                if disposition and disposition != "all":
                    clauses.append("n.disposition = ?")
                    params.append(disposition.lower())
                if safety and safety != "all":
                    clauses.append("n.safety_status = ?")
                    params.append(safety.lower())
                if str(attacked_only).lower() in ("true", "1"):
                    clauses.append("n.attacked_player = 1")
                add_like(
                    ["n.npc_type", "n.npc_name", "n.orbital_name", "COALESCE(n.solar_system_name,'')", "n.solar_system_id", "n.safety_notes", "n.seen_by"],
                    query,
                )
                w = where_sql()
                total = conn.execute(f"SELECT COUNT(*) FROM intel_npcs n {w}", params).fetchone()[0]
                total_pages = max(1, (total + page_size - 1) // page_size)
                if page > total_pages:
                    page = total_pages
                offset = (page - 1) * page_size
                rows = conn.execute(
                    f"SELECT n.* FROM intel_npcs n {w} ORDER BY {sexpr} {dir_sql}, n.id DESC LIMIT ? OFFSET ?",
                    [*params, page_size, offset],
                ).fetchall()
                items = []
                for r in rows:
                    d = _row_to_dict(r)
                    d["attacked_player"] = bool(d["attacked_player"])
                    items.append(d)
                facets = {
                    "dispositions": sorted(VALID_NPC_DISPOSITIONS),
                    "safety_statuses": sorted(VALID_SAFETY_STATUSES),
                }

            elif dt == "rifts":
                sort_cols = {
                    "rift_name": "r.rift_name",
                    "rift_type": "r.rift_type",
                    "status": "r.status",
                    "solar_system_name": "COALESCE(r.solar_system_name, r.solar_system_id)",
                    "orbital_name": "r.orbital_name",
                    "destination_system_name": "COALESCE(r.destination_system_name, '')",
                    "safety_status": "r.safety_status",
                    "seen_by": "r.seen_by",
                    "last_seen_at": "r.last_seen_at",
                }
                skey = sort_by if sort_by in sort_cols else "last_seen_at"
                sexpr = sort_cols[skey]
                if system and system != "all":
                    clauses.append("(r.solar_system_id = ? OR LOWER(COALESCE(r.solar_system_name,'')) = LOWER(?))")
                    params.extend([system, system])
                if orbital:
                    clauses.append("(r.orbital_id = ? OR LOWER(r.orbital_name) LIKE LOWER(?))")
                    params.extend([orbital, f"%{orbital}%"])
                if status and status != "all":
                    clauses.append("r.status = ?")
                    params.append(status.lower())
                if safety and safety != "all":
                    clauses.append("r.safety_status = ?")
                    params.append(safety.lower())
                add_like(
                    ["r.rift_name", "r.rift_id", "r.rift_type", "r.orbital_name", "COALESCE(r.solar_system_name,'')", "r.solar_system_id", "COALESCE(r.destination_system_name,'')", "r.seen_by", "r.notes", "r.safety_notes"],
                    query,
                )
                w = where_sql()
                total = conn.execute(f"SELECT COUNT(*) FROM intel_rifts r {w}", params).fetchone()[0]
                total_pages = max(1, (total + page_size - 1) // page_size)
                if page > total_pages:
                    page = total_pages
                offset = (page - 1) * page_size
                rows = conn.execute(
                    f"SELECT r.* FROM intel_rifts r {w} ORDER BY {sexpr} {dir_sql}, r.id DESC LIMIT ? OFFSET ?",
                    [*params, page_size, offset],
                ).fetchall()
                items = [_row_to_dict(r) for r in rows]
                facets = {
                    "statuses": sorted(VALID_RIFT_STATUSES),
                    "safety_statuses": sorted(VALID_SAFETY_STATUSES),
                }

            elif dt == "structures":
                sort_cols = {
                    "name": "COALESCE(st.name, st.structure_id)",
                    "type_name": "COALESCE(st.type_name, '')",
                    "solar_system_name": "COALESCE(st.solar_system_name, st.solar_system_id, '')",
                    "orbital_name": "st.orbital_name",
                    "owner_character": "COALESCE(st.owner_character, '')",
                    "is_owned": "st.is_owned",
                    "safety_status": "st.safety_status",
                    "last_seen_at": "st.last_seen_at",
                }
                skey = sort_by if sort_by in sort_cols else "last_seen_at"
                sexpr = sort_cols[skey]
                if system and system != "all":
                    clauses.append("(st.solar_system_id = ? OR LOWER(COALESCE(st.solar_system_name,'')) = LOWER(?))")
                    params.extend([system, system])
                if orbital:
                    clauses.append("(st.orbital_id = ? OR LOWER(st.orbital_name) LIKE LOWER(?))")
                    params.extend([orbital, f"%{orbital}%"])
                if safety and safety != "all":
                    clauses.append("st.safety_status = ?")
                    params.append(safety.lower())
                o_low = str(owned or "").strip().lower()
                if o_low in ("owned", "true", "1"):
                    clauses.append("st.is_owned = 1")
                elif o_low in ("visible", "false", "0"):
                    clauses.append("st.is_owned = 0")
                add_like(
                    ["COALESCE(st.name,'')", "st.structure_id", "COALESCE(st.type_name,'')", "st.orbital_name", "COALESCE(st.solar_system_name,'')", "COALESCE(st.owner_character,'')", "st.safety_notes"],
                    query,
                )
                w = where_sql()
                total = conn.execute(f"SELECT COUNT(*) FROM structures st {w}", params).fetchone()[0]
                total_pages = max(1, (total + page_size - 1) // page_size)
                if page > total_pages:
                    page = total_pages
                offset = (page - 1) * page_size
                rows = conn.execute(
                    f"SELECT st.* FROM structures st {w} ORDER BY {sexpr} {dir_sql}, st.structure_id ASC LIMIT ? OFFSET ?",
                    [*params, page_size, offset],
                ).fetchall()
                items = []
                for r in rows:
                    d = _row_to_dict(r)
                    d["is_owned"] = bool(d["is_owned"])
                    try:
                        d["details"] = json.loads(d.pop("details_json") or "{}")
                    except json.JSONDecodeError:
                        d["details"] = {}
                    items.append(d)
                facets = {"safety_statuses": sorted(VALID_SAFETY_STATUSES)}

            else:  # safety
                safety_cte = """
                    WITH safety_items AS (
                        SELECT 'npc' AS entity_type, CAST(id AS TEXT) AS entity_id, npc_type AS name,
                               disposition AS sub_kind, solar_system_id, COALESCE(solar_system_name, solar_system_id) AS solar_system_name,
                               orbital_id, orbital_name, safety_status, safety_notes, safety_source, last_seen_at
                        FROM intel_npcs
                        UNION ALL
                        SELECT CASE WHEN orbital_kind IN ('Site', 'POI', 'Location', 'Docking Interaction Points') THEN 'location' ELSE 'orbital' END AS entity_type,
                               CAST(id AS TEXT) AS entity_id, orbital_name AS name, orbital_kind AS sub_kind,
                               solar_system_id, COALESCE(solar_system_name, solar_system_id) AS solar_system_name,
                               orbital_id, orbital_name, safety_status, safety_notes, safety_source, last_seen_at
                        FROM intel_orbitals
                        UNION ALL
                        SELECT 'structure' AS entity_type, structure_id AS entity_id, COALESCE(name, structure_id) AS name,
                               COALESCE(type_name, 'Structure') AS sub_kind, COALESCE(solar_system_id, '') AS solar_system_id,
                               COALESCE(solar_system_name, solar_system_id, '') AS solar_system_name,
                               orbital_id, orbital_name, safety_status, safety_notes, safety_source, last_seen_at
                        FROM structures
                        UNION ALL
                        SELECT 'rift' AS entity_type, CAST(id AS TEXT) AS entity_id, rift_name AS name, status AS sub_kind,
                               solar_system_id, COALESCE(solar_system_name, solar_system_id) AS solar_system_name,
                               orbital_id, orbital_name, safety_status, safety_notes, safety_source, last_seen_at
                        FROM intel_rifts
                        UNION ALL
                        SELECT 'system' AS entity_type, solar_system_id AS entity_id, COALESCE(solar_system_name, solar_system_id) AS name,
                               COALESCE(infestation_label, 'System') AS sub_kind, solar_system_id,
                               COALESCE(solar_system_name, solar_system_id) AS solar_system_name,
                               '' AS orbital_id, '' AS orbital_name, safety_status, safety_notes, safety_source, last_seen_at
                        FROM systems
                    )
                """
                sort_cols = {
                    "entity_type": "entity_type",
                    "name": "name",
                    "sub_kind": "sub_kind",
                    "solar_system_name": "solar_system_name",
                    "orbital_name": "orbital_name",
                    "safety_status": "safety_status",
                    "safety_source": "safety_source",
                    "last_seen_at": "last_seen_at",
                }
                skey = sort_by if sort_by in sort_cols else "last_seen_at"
                sexpr = sort_cols[skey]
                if entity_type and entity_type != "all":
                    clauses.append("entity_type = ?")
                    params.append(entity_type.lower())
                if system and system != "all":
                    clauses.append("(solar_system_id = ? OR LOWER(solar_system_name) = LOWER(?))")
                    params.extend([system, system])
                if orbital:
                    clauses.append("(orbital_id = ? OR LOWER(orbital_name) LIKE LOWER(?))")
                    params.extend([orbital, f"%{orbital}%"])
                if safety and safety != "all":
                    clauses.append("safety_status = ?")
                    params.append(safety.lower())
                add_like(
                    ["name", "sub_kind", "entity_type", "solar_system_name", "solar_system_id", "orbital_name", "safety_notes"],
                    query,
                )
                w = where_sql()
                total = conn.execute(f"{safety_cte} SELECT COUNT(*) FROM safety_items {w}", params).fetchone()[0]
                total_pages = max(1, (total + page_size - 1) // page_size)
                if page > total_pages:
                    page = total_pages
                offset = (page - 1) * page_size
                rows = conn.execute(
                    f"""
                    {safety_cte}
                    SELECT * FROM safety_items {w}
                    ORDER BY {sexpr} {dir_sql}, entity_type ASC, name ASC
                    LIMIT ? OFFSET ?
                    """,
                    [*params, page_size, offset],
                ).fetchall()
                items = [_row_to_dict(r) for r in rows]
                facets = {
                    "entity_types": ["npc", "orbital", "location", "structure", "rift", "system"],
                    "safety_statuses": sorted(VALID_SAFETY_STATUSES),
                }

        return {
            "type": dt,
            "items": items,
            "total": total,
            "page": page,
            "page_size": page_size,
            "total_pages": total_pages,
            "sort_by": skey,
            "sort_dir": sdir,
            "facets": facets,
        }

    def get_intel_summary(self) -> dict[str, Any]:
        with self.connect() as conn:
            counts = {
                "systems": conn.execute("SELECT COUNT(*) FROM systems").fetchone()[0],
                "orbitals": conn.execute("SELECT COUNT(*) FROM intel_orbitals").fetchone()[0],
                "resources": conn.execute("SELECT COUNT(*) FROM intel_resources").fetchone()[0],
                "npcs": conn.execute("SELECT COUNT(*) FROM intel_npcs").fetchone()[0],
                "rifts_total": conn.execute("SELECT COUNT(*) FROM intel_rifts").fetchone()[0],
                "rifts_active": conn.execute("SELECT COUNT(*) FROM intel_rifts WHERE status = 'active'").fetchone()[0],
                "structures": conn.execute("SELECT COUNT(*) FROM structures").fetchone()[0],
            }
            saf_row = conn.execute(
                """
                SELECT
                    COALESCE(SUM(CASE WHEN safety_status = 'dangerous' THEN 1 ELSE 0 END), 0) AS dangerous_count,
                    COALESCE(SUM(CASE WHEN safety_status = 'caution' THEN 1 ELSE 0 END), 0) AS caution_count,
                    COALESCE(SUM(CASE WHEN safety_status = 'safe' THEN 1 ELSE 0 END), 0) AS safe_count
                FROM (
                    SELECT safety_status FROM intel_npcs
                    UNION ALL SELECT safety_status FROM intel_orbitals
                    UNION ALL SELECT safety_status FROM structures
                    UNION ALL SELECT safety_status FROM intel_rifts
                    UNION ALL SELECT safety_status FROM systems
                )
                """
            ).fetchone()
            counts["dangerous_count"] = saf_row["dangerous_count"]
            counts["caution_count"] = saf_row["caution_count"]
            counts["safe_count"] = saf_row["safe_count"]
            active_rifts = [
                _row_to_dict(r)
                for r in conn.execute(
                    "SELECT * FROM intel_rifts WHERE status = 'active' ORDER BY last_seen_at DESC, id DESC LIMIT 10"
                ).fetchall()
            ]
            systems_list = [
                {"id": r["solar_system_id"], "name": r["name"]}
                for r in conn.execute(
                    "SELECT solar_system_id, COALESCE(solar_system_name, solar_system_id) AS name FROM systems ORDER BY name ASC"
                ).fetchall()
            ]
        return {
            "counts": counts,
            "active_rifts": active_rifts,
            "systems_list": systems_list,
        }

    # ------------------------------------------------------------------
    # Shared Long-Term Memory Entries
    # ------------------------------------------------------------------

    def create_memory(
        self,
        *,
        title: str,
        content: str,
        category: str = "note",
        key: str | None = None,
        solar_system_id: str | None = None,
        solar_system_name: str | None = None,
        character_name: str | None = None,
        tags: list[str] | None = None,
        confidence: str = "observed",
    ) -> dict[str, Any]:
        title = title.strip()
        content = content.strip()
        if not title:
            raise ValueError("title is required")
        if not content:
            raise ValueError("content is required")
        category = category.strip().lower() if category else "note"
        if category not in VALID_CATEGORIES:
            raise ValueError(f"invalid category '{category}'; expected one of {sorted(VALID_CATEGORIES)}")
        confidence = confidence.strip().lower() if confidence else "observed"
        if confidence not in VALID_CONFIDENCE:
            raise ValueError(f"invalid confidence '{confidence}'; expected one of {sorted(VALID_CONFIDENCE)}")

        clean_key = key.strip() if isinstance(key, str) and key.strip() else None
        clean_tags = [str(t).strip() for t in (tags or []) if str(t).strip()]
        now = utc_now()

        with self.connect() as conn:
            if clean_key:
                existing = conn.execute(
                    "SELECT id FROM memories WHERE key = ?", (clean_key,)
                ).fetchone()
                if existing:
                    conn.execute(
                        """
                        UPDATE memories
                        SET category = ?, title = ?, content = ?,
                            solar_system_id = ?, solar_system_name = ?,
                            character_name = ?, tags_json = ?, confidence = ?, updated_at = ?
                        WHERE id = ?
                        """,
                        (
                            category,
                            title,
                            content,
                            _as_str_id(solar_system_id),
                            solar_system_name,
                            character_name,
                            json.dumps(clean_tags),
                            confidence,
                            now,
                            existing["id"],
                        ),
                    )
                    row = conn.execute(
                        "SELECT * FROM memories WHERE id = ?", (existing["id"],)
                    ).fetchone()
                    return self._format_memory(row)

            cur = conn.execute(
                """
                INSERT INTO memories (
                    category, key, title, content,
                    solar_system_id, solar_system_name, character_name,
                    tags_json, confidence, created_at, updated_at
                ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
                """,
                (
                    category,
                    clean_key,
                    title,
                    content,
                    _as_str_id(solar_system_id),
                    solar_system_name,
                    character_name,
                    json.dumps(clean_tags),
                    confidence,
                    now,
                    now,
                ),
            )
            row = conn.execute(
                "SELECT * FROM memories WHERE id = ?", (cur.lastrowid,)
            ).fetchone()
            return self._format_memory(row)

    def update_memory(self, memory_id: int, fields: dict[str, Any]) -> dict[str, Any] | None:
        with self.connect() as conn:
            existing = conn.execute(
                "SELECT * FROM memories WHERE id = ?", (memory_id,)
            ).fetchone()
            if not existing:
                return None

            title = str(fields.get("title", existing["title"])).strip()
            content = str(fields.get("content", existing["content"])).strip()
            if not title or not content:
                raise ValueError("title and content must be non-empty")

            category = str(fields.get("category", existing["category"])).strip().lower()
            if category not in VALID_CATEGORIES:
                raise ValueError(f"invalid category '{category}'; expected one of {sorted(VALID_CATEGORIES)}")

            confidence = str(fields.get("confidence", existing["confidence"])).strip().lower()
            if confidence not in VALID_CONFIDENCE:
                raise ValueError(f"invalid confidence '{confidence}'; expected one of {sorted(VALID_CONFIDENCE)}")

            if "tags" in fields and isinstance(fields["tags"], list):
                tags_json = json.dumps([str(t).strip() for t in fields["tags"] if str(t).strip()])
            else:
                tags_json = existing["tags_json"]

            key = fields.get("key", existing["key"])
            clean_key = key.strip() if isinstance(key, str) and key.strip() else None

            now = utc_now()
            conn.execute(
                """
                UPDATE memories
                SET category = ?, key = ?, title = ?, content = ?,
                    solar_system_id = ?, solar_system_name = ?, character_name = ?,
                    tags_json = ?, confidence = ?, updated_at = ?
                WHERE id = ?
                """,
                (
                    category,
                    clean_key,
                    title,
                    content,
                    _as_str_id(fields.get("solar_system_id", existing["solar_system_id"])),
                    fields.get("solar_system_name", existing["solar_system_name"]),
                    fields.get("character_name", existing["character_name"]),
                    tags_json,
                    confidence,
                    now,
                    memory_id,
                ),
            )
            row = conn.execute(
                "SELECT * FROM memories WHERE id = ?", (memory_id,)
            ).fetchone()
            return self._format_memory(row)

    def delete_memory(self, memory_id: int) -> bool:
        with self.connect() as conn:
            cur = conn.execute("DELETE FROM memories WHERE id = ?", (memory_id,))
            return cur.rowcount > 0

    def list_memories(
        self,
        *,
        query: str | None = None,
        category: str | None = None,
        character_name: str | None = None,
        solar_system_id: str | None = None,
        limit: int = 200,
    ) -> list[dict[str, Any]]:
        clauses: list[str] = []
        params: list[Any] = []

        if category and category != "all":
            clauses.append("category = ?")
            params.append(category.strip().lower())
        if character_name:
            clauses.append("character_name = ?")
            params.append(character_name)
        if solar_system_id:
            clauses.append("solar_system_id = ?")
            params.append(str(solar_system_id))
        if query and query.strip():
            like = f"%{query.strip()}%"
            clauses.append(
                "(title LIKE ? OR content LIKE ? OR tags_json LIKE ? OR key LIKE ? OR solar_system_name LIKE ?)"
            )
            params.extend([like, like, like, like, like])

        where = f"WHERE {' AND '.join(clauses)}" if clauses else ""
        sql = f"SELECT * FROM memories {where} ORDER BY updated_at DESC, id DESC LIMIT ?"
        params.append(max(1, min(limit, 500)))

        with self.connect() as conn:
            rows = conn.execute(sql, params).fetchall()
        return [self._format_memory(r) for r in rows]

    @staticmethod
    def _format_memory(row: sqlite3.Row) -> dict[str, Any]:
        item = _row_to_dict(row)
        try:
            item["tags"] = json.loads(item.pop("tags_json") or "[]")
        except json.JSONDecodeError:
            item["tags"] = []
        return item

    # ------------------------------------------------------------------
    # Events Log
    # ------------------------------------------------------------------

    def record_event(
        self,
        *,
        event_type: str,
        summary: str,
        severity: str = "info",
        character_id: str | None = None,
        character_name: str | None = None,
        payload: dict[str, Any] | None = None,
    ) -> dict[str, Any]:
        sev = severity if severity in VALID_SEVERITY else "info"
        now = utc_now()
        with self.connect() as conn:
            cur = conn.execute(
                """
                INSERT INTO events (
                    character_id, character_name, event_type, severity, summary, payload_json, occurred_at
                ) VALUES (?, ?, ?, ?, ?, ?, ?)
                """,
                (
                    _as_str_id(character_id),
                    character_name,
                    event_type,
                    sev,
                    summary,
                    json.dumps(payload or {}, separators=(",", ":")),
                    now,
                ),
            )
            # Keep event log bounded to latest 2000 entries
            conn.execute(
                """
                DELETE FROM events WHERE id NOT IN (
                    SELECT id FROM events ORDER BY id DESC LIMIT 2000
                )
                """
            )
            row = conn.execute("SELECT * FROM events WHERE id = ?", (cur.lastrowid,)).fetchone()
        item = _row_to_dict(row)
        try:
            item["payload"] = json.loads(item.pop("payload_json") or "{}")
        except json.JSONDecodeError:
            item["payload"] = {}
        return item

    def list_events(self, *, character_id: str | None = None, limit: int = 100) -> list[dict[str, Any]]:
        params: list[Any] = []
        where = ""
        if character_id:
            where = "WHERE character_id = ?"
            params.append(str(character_id))
        params.append(max(1, min(limit, 500)))
        with self.connect() as conn:
            rows = conn.execute(
                f"SELECT * FROM events {where} ORDER BY id DESC LIMIT ?",
                params,
            ).fetchall()
        out = []
        for row in rows:
            item = _row_to_dict(row)
            try:
                item["payload"] = json.loads(item.pop("payload_json") or "{}")
            except json.JSONDecodeError:
                item["payload"] = {}
            out.append(item)
        return out

    # ------------------------------------------------------------------
    # Dashboard Summary Snapshot
    # ------------------------------------------------------------------

    def get_overview(self) -> dict[str, Any]:
        with self.connect() as conn:
            counts = {
                "characters_total": conn.execute("SELECT COUNT(*) FROM characters").fetchone()[0],
                "characters_connected": conn.execute(
                    "SELECT COUNT(*) FROM characters WHERE connected = 1"
                ).fetchone()[0],
                "systems_known": conn.execute("SELECT COUNT(*) FROM systems").fetchone()[0],
                "orbitals_known": conn.execute("SELECT COUNT(*) FROM intel_orbitals").fetchone()[0],
                "resources_known": conn.execute("SELECT COUNT(*) FROM intel_resources").fetchone()[0],
                "npcs_known": conn.execute("SELECT COUNT(*) FROM intel_npcs").fetchone()[0],
                "rifts_total": conn.execute("SELECT COUNT(*) FROM intel_rifts").fetchone()[0],
                "rifts_active": conn.execute("SELECT COUNT(*) FROM intel_rifts WHERE status = 'active'").fetchone()[0],
                "structures_known": conn.execute("SELECT COUNT(*) FROM structures").fetchone()[0],
                "memories_total": conn.execute("SELECT COUNT(*) FROM memories").fetchone()[0],
                "events_total": conn.execute("SELECT COUNT(*) FROM events").fetchone()[0],
            }
        return {
            "db_path": str(self.db_path),
            "counts": counts,
            "characters": self.list_characters(),
            "pairings": self.list_pairings(),
            "systems": self.list_systems(),
            "structures": self.list_structures(),
            "events": self.list_events(limit=50),
        }

    # ------------------------------------------------------------------
    # Pairing Metadata (non-secret; local key managed by armyofone)
    # ------------------------------------------------------------------

    def upsert_pairing(
        self,
        *,
        character_id: str,
        character_name: str,
        program_name: str,
        scopes: str,
        status: str,
        paired_at: str | None = None,
        last_error: str | None = None,
    ) -> dict[str, Any]:
        now = utc_now()
        with self.connect() as conn:
            conn.execute(
                """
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
                """,
                (
                    str(character_id),
                    character_name,
                    program_name,
                    scopes,
                    status,
                    paired_at,
                    last_error,
                    now,
                ),
            )
            row = conn.execute(
                "SELECT * FROM pairings WHERE character_id = ?", (str(character_id),)
            ).fetchone()
        return _row_to_dict(row)

    def get_pairing(self, character_id: str) -> dict[str, Any] | None:
        with self.connect() as conn:
            row = conn.execute(
                "SELECT * FROM pairings WHERE character_id = ?", (str(character_id),)
            ).fetchone()
        return _row_to_dict(row) if row else None

    def list_pairings(self) -> list[dict[str, Any]]:
        with self.connect() as conn:
            rows = conn.execute(
                "SELECT * FROM pairings ORDER BY updated_at DESC"
            ).fetchall()
        return [_row_to_dict(r) for r in rows]

    def delete_unknown_characters(self) -> int:
        with self.connect() as conn:
            cur = conn.execute(
                "DELETE FROM characters WHERE character_name = 'Unknown' OR character_name = '' OR character_id = 'None'"
            )
            return cur.rowcount

    # ------------------------------------------------------------------
    # Scoped Objectives (fleet or individual character)
    # ------------------------------------------------------------------

    @staticmethod
    def _normalize_objective(
        *,
        title: str,
        description: str = "",
        scope: str = "fleet",
        character_name: str = "",
        priority: str = "normal",
        status: str = "active",
        notes: str = "",
    ) -> dict[str, str]:
        clean_title = str(title or "").strip()
        if not clean_title:
            raise ValueError("title is required")
        if len(clean_title) > 160:
            raise ValueError("title must be <= 160 characters")

        clean_desc = str(description or "").strip()
        if len(clean_desc) > 4000:
            raise ValueError("description must be <= 4000 characters")

        clean_notes = str(notes or "").strip()
        if len(clean_notes) > 4000:
            raise ValueError("notes must be <= 4000 characters")

        clean_char = str(character_name or "").strip()
        clean_scope = str(scope or "").strip().lower()
        if not clean_scope:
            clean_scope = "character" if clean_char else "fleet"
        if clean_scope not in VALID_OBJECTIVE_SCOPES:
            raise ValueError(f"invalid scope '{clean_scope}'; expected one of {sorted(VALID_OBJECTIVE_SCOPES)}")
        if clean_scope == "fleet":
            clean_char = ""
        else:
            if not clean_char:
                raise ValueError("character_name is required for character-scoped objectives")
            if len(clean_char) > 80:
                raise ValueError("character_name must be <= 80 characters")

        clean_priority = str(priority or "normal").strip().lower() or "normal"
        if clean_priority not in VALID_OBJECTIVE_PRIORITIES:
            raise ValueError(
                f"invalid priority '{clean_priority}'; expected one of {sorted(VALID_OBJECTIVE_PRIORITIES)}"
            )

        clean_status = str(status or "active").strip().lower() or "active"
        if clean_status not in VALID_OBJECTIVE_STATUSES:
            raise ValueError(
                f"invalid status '{clean_status}'; expected one of {sorted(VALID_OBJECTIVE_STATUSES)}"
            )

        return {
            "title": clean_title,
            "description": clean_desc,
            "scope": clean_scope,
            "character_name": clean_char,
            "priority": clean_priority,
            "status": clean_status,
            "notes": clean_notes,
        }

    def create_objective(
        self,
        *,
        title: str,
        description: str = "",
        scope: str = "fleet",
        character_name: str = "",
        priority: str = "normal",
        status: str = "active",
        notes: str = "",
    ) -> dict[str, Any]:
        norm = self._normalize_objective(
            title=title,
            description=description,
            scope=scope,
            character_name=character_name,
            priority=priority,
            status=status,
            notes=notes,
        )
        now = utc_now()
        with self.connect() as conn:
            cur = conn.execute(
                """
                INSERT INTO objectives (
                    title, description, scope, character_name, priority, status, notes, created_at, updated_at
                ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
                """,
                (
                    norm["title"],
                    norm["description"],
                    norm["scope"],
                    norm["character_name"],
                    norm["priority"],
                    norm["status"],
                    norm["notes"],
                    now,
                    now,
                ),
            )
            row = conn.execute(
                "SELECT * FROM objectives WHERE id = ?", (cur.lastrowid,)
            ).fetchone()
        return _row_to_dict(row)

    def get_objective(self, objective_id: int) -> dict[str, Any] | None:
        with self.connect() as conn:
            row = conn.execute(
                "SELECT * FROM objectives WHERE id = ?", (objective_id,)
            ).fetchone()
        return _row_to_dict(row) if row else None

    def list_objectives(
        self,
        *,
        scope: str | None = None,
        character_name: str | None = None,
        status: str | None = None,
        include_fleet_for_character: bool = False,
    ) -> list[dict[str, Any]]:
        clauses: list[str] = []
        params: list[Any] = []

        clean_char = str(character_name or "").strip()
        clean_scope = str(scope or "").strip().lower()
        clean_status = str(status or "").strip().lower()

        if include_fleet_for_character and clean_char:
            clauses.append(
                "(scope = 'fleet' OR (scope = 'character' AND LOWER(character_name) = LOWER(?)))"
            )
            params.append(clean_char)
        else:
            if clean_scope and clean_scope != "all":
                if clean_scope not in VALID_OBJECTIVE_SCOPES:
                    raise ValueError(f"invalid scope '{clean_scope}'")
                clauses.append("scope = ?")
                params.append(clean_scope)
            if clean_char:
                clauses.append("LOWER(character_name) = LOWER(?)")
                params.append(clean_char)

        if clean_status and clean_status != "all":
            if clean_status == "open":
                clauses.append("status IN ('active', 'in_progress')")
            elif clean_status not in VALID_OBJECTIVE_STATUSES:
                raise ValueError(f"invalid status '{clean_status}'")
            else:
                clauses.append("status = ?")
                params.append(clean_status)

        where = f"WHERE {' AND '.join(clauses)} " if clauses else ""
        sql = f"""
            SELECT * FROM objectives {where}
            ORDER BY
              CASE status WHEN 'in_progress' THEN 0 WHEN 'active' THEN 1 WHEN 'paused' THEN 2 WHEN 'completed' THEN 3 ELSE 4 END ASC,
              CASE priority WHEN 'critical' THEN 0 WHEN 'high' THEN 1 WHEN 'normal' THEN 2 WHEN 'low' THEN 3 ELSE 4 END ASC,
              CASE scope WHEN 'character' THEN 0 ELSE 1 END ASC,
              updated_at DESC, id ASC
        """
        with self.connect() as conn:
            rows = conn.execute(sql, params).fetchall()
        return [_row_to_dict(r) for r in rows]

    def update_objective(self, objective_id: int, fields: dict[str, Any]) -> dict[str, Any] | None:
        with self.connect() as conn:
            existing = conn.execute(
                "SELECT * FROM objectives WHERE id = ?", (objective_id,)
            ).fetchone()
            if not existing:
                return None

            norm = self._normalize_objective(
                title=fields.get("title", existing["title"]),
                description=fields.get("description", existing["description"]) or "",
                scope=fields.get("scope", existing["scope"]),
                character_name=fields.get("character_name", existing["character_name"]) or "",
                priority=fields.get("priority", existing["priority"]),
                status=fields.get("status", existing["status"]),
                notes=fields.get("notes", existing["notes"]) or "",
            )
            now = utc_now()
            conn.execute(
                """
                UPDATE objectives
                SET title = ?, description = ?, scope = ?, character_name = ?,
                    priority = ?, status = ?, notes = ?, updated_at = ?
                WHERE id = ?
                """,
                (
                    norm["title"],
                    norm["description"],
                    norm["scope"],
                    norm["character_name"],
                    norm["priority"],
                    norm["status"],
                    norm["notes"],
                    now,
                    objective_id,
                ),
            )
            row = conn.execute(
                "SELECT * FROM objectives WHERE id = ?", (objective_id,)
            ).fetchone()
        return _row_to_dict(row)

    def delete_objective(self, objective_id: int) -> bool:
        with self.connect() as conn:
            cur = conn.execute("DELETE FROM objectives WHERE id = ?", (objective_id,))
            return cur.rowcount > 0
