"""SQLite shared long-term memory and live telemetry store.

Uses WAL mode for safe concurrent reads/writes across the dashboard server,
telemetry collector, and Loop 1/2/3 agent scripts. All 64-bit game IDs are
stored as TEXT to avoid floating-point truncation.
"""

from __future__ import annotations

import json
import os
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
            if s.get("hostile") or s.get("is_npc") or s.get("disposition") in ("hostile", "enemy"):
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
                ORDER BY connected DESC, last_seen_at DESC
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

    # ------------------------------------------------------------------
    # Shared Galactic Intel: Systems & Structures
    # ------------------------------------------------------------------

    def upsert_system(self, sys_map: dict[str, Any], discovered_by: str | None = None) -> None:
        sys_id = _as_str_id(sys_map.get("solar_system_id"))
        if not sys_id:
            return
        now = utc_now()
        with self.connect() as conn:
            conn.execute(
                """
                INSERT INTO systems (
                    solar_system_id, solar_system_name, resource_label, resource_potential,
                    infestation_label, infestation_index, crude_label, composition_json,
                    discovered_by, first_seen_at, last_seen_at
                ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
                ON CONFLICT(solar_system_id) DO UPDATE SET
                    solar_system_name = COALESCE(excluded.solar_system_name, systems.solar_system_name),
                    resource_label = COALESCE(excluded.resource_label, systems.resource_label),
                    resource_potential = COALESCE(excluded.resource_potential, systems.resource_potential),
                    infestation_label = COALESCE(excluded.infestation_label, systems.infestation_label),
                    infestation_index = COALESCE(excluded.infestation_index, systems.infestation_index),
                    crude_label = COALESCE(excluded.crude_label, systems.crude_label),
                    composition_json = excluded.composition_json,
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
                conn.execute(
                    """
                    INSERT INTO structures (
                        structure_id, name, type_name,
                        solar_system_id, solar_system_name,
                        owner_character, is_owned, details_json, last_seen_at
                    ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
                    ON CONFLICT(structure_id) DO UPDATE SET
                        name = COALESCE(excluded.name, structures.name),
                        type_name = COALESCE(excluded.type_name, structures.type_name),
                        solar_system_id = COALESCE(excluded.solar_system_id, structures.solar_system_id),
                        solar_system_name = COALESCE(excluded.solar_system_name, structures.solar_system_name),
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
