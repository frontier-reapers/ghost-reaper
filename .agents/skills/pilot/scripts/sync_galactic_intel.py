#!/usr/bin/env python3
"""Sync current system contents and all star-map systems into shared MemoryDB.

Pulls:
  1. Current system (`get_system_map`, `get_map_info`, `list_landmarks`,
     `list_sites`, `list_signatures`, `list_ships`).
  2. All star-map systems (`list_known_systems(limit=25)` + `get_system_map`
     and `get_map_info` per system).
Writes:
  - Upserts every observed system into `data/memory.db` (`systems` table).
  - Upserts a detailed `contents:<solar_system_id>` memory documenting stars,
    spectral class, planets, moons, asteroid belts, stargates, sites,
    signatures, and observed ships/NPCs.
Prints a JSON payload of systems, survey fields, and gate links ready for
syncing into an external galactic intel MCP.
"""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path
from typing import Any

REPO_ROOT = Path(__file__).resolve().parents[4]
sys.path.insert(0, str(REPO_ROOT))
sys.path.insert(0, str(Path(__file__).resolve().parent))

from aoo import call
from dashboard.db import DEFAULT_DB_PATH, MemoryDB

SPECTRAL_LETTERS = {"O", "B", "A", "F", "G", "K", "M"}


def _parse_spectral_letter(raw: str | None) -> str | None:
    if not raw:
        return None
    lead = raw.strip().upper()[:1]
    return lead if lead in SPECTRAL_LETTERS else None


def _parse_int(raw: str | None) -> int | None:
    if raw is None:
        return None
    try:
        return int(str(raw).replace(",", "").strip())
    except ValueError:
        return None


def sync_character(character: str, *, db_path: Path, program: str | None = None) -> dict[str, Any]:
    c = lambda cmd, params=None: call(cmd, params, character=character, program=program, timeout=25.0)
    db = MemoryDB(db_path)

    known = c("list_known_systems", {"limit": 25})
    here = known["here"]
    here_id = str(here["id"])
    here_name = here["name"]

    # Gather all visible systems (current + star map)
    all_entries = [here] + list(known.get("systems") or [])
    synced_systems: list[dict[str, Any]] = []
    gate_links: list[tuple[str, str]] = []

    for entry in all_entries:
        sid = int(entry["id"])
        sname = str(entry["name"])
        region = entry.get("region")

        smap: dict[str, Any] = {}
        try:
            smap = c("get_system_map", {"solar_system_id": sid})
        except Exception:
            smap = {"solar_system_id": sid, "solar_system_name": sname}
        smap.setdefault("solar_system_id", sid)
        smap.setdefault("solar_system_name", sname)

        info: dict[str, Any] = {}
        try:
            info = c("get_map_info", {"system": str(sid)})
        except Exception:
            info = {}

        body = {b["caption"]: b["text"] for b in info.get("body", []) if b.get("caption")}
        spectral_raw = body.get("Spectral Class")
        planets = _parse_int(body.get("Planets"))
        belts = _parse_int(body.get("Asteroid Belts"))
        temp_k = body.get("Temperature")

        db.upsert_system(smap, discovered_by=character)

        synced_systems.append(
            {
                "solar_system_id": str(sid),
                "name": sname,
                "regionName": region,
                "spectral_raw": spectral_raw,
                "spectralClass": _parse_spectral_letter(spectral_raw),
                "star_temp": temp_k,
                "planetCount": planets,
                "asteroid_belts": belts,
                "resource_potential": smap.get("resource_potential"),
                "resource_label": smap.get("resource_label"),
                "crudeUmbra": smap.get("crude_umbra"),
                "infestationIndex": smap.get("infestation_index"),
                "infestation_label": smap.get("infestation_label"),
                "distance_ly": entry.get("distance_ly"),
                "stargate_jumps": entry.get("stargate_jumps"),
                "via": entry.get("via"),
            }
        )

        # Extract stargate links from jump paths
        jumps = entry.get("stargate_jumps")
        via = entry.get("via") or []
        if jumps == 1:
            gate_links.append((here_name, sname))
        elif jumps and jumps > 1 and via:
            chain = [here_name] + list(via) + [sname]
            for a, b in zip(chain, chain[1:]):
                gate_links.append((a, b))

    # Deduplicate gate links (undirected)
    seen_links: set[tuple[str, str]] = set()
    unique_links: list[list[str]] = []
    for a, b in gate_links:
        pair = tuple(sorted((a, b)))
        if pair not in seen_links:
            seen_links.add(pair)
            unique_links.append([a, b])

    # Document current system contents in detail
    here_info = c("get_map_info", {"system": here_id})
    here_body = {b["caption"]: b["text"] for b in here_info.get("body", []) if b.get("caption")}
    landmarks = c("list_landmarks").get("landmarks", [])
    sites = c("list_sites").get("sites", [])
    try:
        sigs = c("list_signatures").get("signatures", [])
    except Exception:
        sigs = []
    ships = c("list_ships").get("ships", [])

    stars = [l["name"] for l in landmarks if l.get("kind") == "Sun"]
    planet_names = [l["name"] for l in landmarks if l.get("kind") == "Planet"]
    moon_names = [l["name"] for l in landmarks if l.get("kind") == "Moon"]
    gate_names = [l["name"] for l in landmarks if l.get("kind") == "Stargate"]
    celestial_sites = sorted(
        {x.get("name") for x in here_info.get("celestials", []) if x.get("kind") in ("site", "dungeon") and x.get("name")}
    )
    npc_types: dict[str, int] = {}
    for sh in ships:
        if sh.get("npc"):
            tn = sh.get("type_name") or "Unknown NPC"
            npc_types[tn] = npc_types.get(tn, 0) + 1

    contents_lines = [
        f"System {here_name} ({here_id}), Region: {here.get('region') or '--'}.",
        f"Star(s): {', '.join(stars) or '--'} | Spectral: {here_body.get('Spectral Class', '--')} ({here_body.get('Temperature', '--')}).",
        f"Planets ({len(planet_names)}): {', '.join(planet_names) or 'none'} | Moons ({len(moon_names)}): {', '.join(moon_names) or 'none'} | Asteroid Belts: {here_body.get('Asteroid Belts', '0')}.",
        f"Stargates: {', '.join(gate_names) or 'none'}.",
        f"Sites ({len(sites)} active) & Named POIs: {', '.join(celestial_sites) or 'none'}.",
        f"Unresolved Signatures: {len(sigs)} ({', '.join(s.get('title', '?') for s in sigs[:10])}).",
        f"Observed NPCs on grid: {', '.join(f'{k} x{v}' for k, v in sorted(npc_types.items())) or 'none'}.",
    ]

    db.create_memory(
        title=f"System Contents: {here_name}",
        content=" ".join(contents_lines),
        category="intel",
        key=f"contents:{here_id}",
        solar_system_id=here_id,
        solar_system_name=here_name,
        character_name=character,
        tags=["system-contents", "intel", here_name.lower()],
        confidence="observed",
    )

    return {
        "character": character,
        "here": here,
        "systems_synced_to_memory_db": len(synced_systems),
        "gate_links": unique_links,
        "systems": synced_systems,
    }


def main() -> int:
    parser = argparse.ArgumentParser(description="Sync current system contents and all star-map systems to MemoryDB.")
    parser.add_argument("--character", required=True, help="Character name")
    parser.add_argument("--program", default=None, help="Paired ARMY OF ONE program name")
    parser.add_argument("--db", default=str(DEFAULT_DB_PATH), help="Path to SQLite MemoryDB")
    args = parser.parse_args()
    result = sync_character(args.character, db_path=Path(args.db), program=args.program)
    print(json.dumps(result, indent=2))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
