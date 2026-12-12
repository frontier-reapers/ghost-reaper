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
from dashboard.db import (
    DEFAULT_DB_PATH,
    RAW_MINEABLE_TYPES,
    MemoryDB,
    classify_resource_category,
    is_rift_text,
)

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
        moons = _parse_int(body.get("Moons"))
        temp_k = body.get("Temperature")
        spectral_letter = _parse_spectral_letter(spectral_raw)

        smap["region_name"] = region
        smap["spectral_class"] = spectral_letter
        smap["planet_count"] = planets
        smap["moon_count"] = moons
        smap["asteroid_belt_count"] = belts

        db.upsert_system(smap, discovered_by=character)

        synced_systems.append(
            {
                "solar_system_id": str(sid),
                "name": sname,
                "regionName": region,
                "spectral_raw": spectral_raw,
                "spectralClass": spectral_letter,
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
    try:
        ship_state = c("get_ship_state")
    except Exception:
        ship_state = {}
    ship_pos = ship_state.get("position") if isinstance(ship_state, dict) else None

    orbitals_synced = 0
    resources_synced = 0
    npcs_synced = 0
    rifts_synced = 0

    for lm in landmarks:
        oid = str(lm.get("ball_id") or lm.get("item_id") or lm.get("name") or "").strip()
        if not oid:
            continue
        oname = str(lm.get("name") or oid)
        okind = str(lm.get("kind") or "Orbital")
        pos = lm.get("position")
        db.upsert_orbital(
            solar_system_id=here_id,
            solar_system_name=here_name,
            orbital_id=oid,
            orbital_name=oname,
            orbital_kind=okind,
            pos=pos if isinstance(pos, list) and len(pos) == 3 else None,
            discovered_by=character,
        )
        orbitals_synced += 1
        if is_rift_text(oname) or is_rift_text(okind):
            db.upsert_rift(
                solar_system_id=here_id,
                solar_system_name=here_name,
                rift_id=oid,
                rift_name=oname,
                rift_type=okind,
                status="active",
                pos=pos if isinstance(pos, list) and len(pos) == 3 else None,
                seen_by=character,
            )
            rifts_synced += 1

    ship_orb = db.resolve_nearest_orbital(here_id, ship_pos)
    ship_orb_id, ship_orb_name = ship_orb if ship_orb else ("", "")

    for site in sites:
        sid_val = str(site.get("ball_id") or site.get("site_id") or site.get("name") or "").strip()
        sname = str(site.get("name") or site.get("title") or sid_val).strip()
        skind = str(site.get("kind") or "Site")
        pos = site.get("position")
        if sid_val:
            db.upsert_orbital(
                solar_system_id=here_id,
                solar_system_name=here_name,
                orbital_id=sid_val,
                orbital_name=sname,
                orbital_kind="Site",
                pos=pos if isinstance(pos, list) and len(pos) == 3 else None,
                discovered_by=character,
            )
            orbitals_synced += 1
        if is_rift_text(sname) or is_rift_text(skind):
            db.upsert_rift(
                solar_system_id=here_id,
                solar_system_name=here_name,
                orbital_id=ship_orb_id,
                orbital_name=ship_orb_name,
                rift_id=sid_val or sname,
                rift_name=sname,
                rift_type=skind,
                status="active",
                pos=pos if isinstance(pos, list) and len(pos) == 3 else None,
                distance_m=site.get("distance"),
                seen_by=character,
            )
            rifts_synced += 1

    for sig in sigs:
        title = str(sig.get("title") or "")
        name = str(sig.get("name") or "")
        tname = str(sig.get("type_name") or "")
        kind = str(sig.get("kind") or "")
        if any(is_rift_text(x) for x in (title, name, tname, kind)):
            label = title or name or tname
            rid = str(sig.get("scan_id") or sig.get("ball_id") or label)
            db.upsert_rift(
                solar_system_id=here_id,
                solar_system_name=here_name,
                orbital_id=ship_orb_id,
                orbital_name=ship_orb_name,
                rift_id=rid,
                rift_name=label,
                rift_type="Signature Rift",
                status="active",
                distance_m=sig.get("distance"),
                seen_by=character,
            )
            rifts_synced += 1

    try:
        vis_structs = c("list_visible_structures").get("structures", [])
    except Exception:
        vis_structs = []
    if vis_structs:
        for st in vis_structs:
            st_orb = db.resolve_nearest_orbital(here_id, st.get("position")) or ship_orb
            if st_orb:
                st.setdefault("orbital_id", st_orb[0])
                st.setdefault("orbital_name", st_orb[1])
        db.upsert_structures(
            vis_structs,
            is_owned=False,
            default_system_id=here_id,
            default_system_name=here_name,
        )

    try:
        nearby_objs = c("list_nearby", {"distance": 200000, "skip_group_ids": [226, 227]}).get("objects", [])
    except Exception:
        nearby_objs = []
    for obj in nearby_objs:
        oname = str(obj.get("name") or "")
        tname = str(obj.get("type_name") or "")
        gname = str(obj.get("group_name") or "")
        obj_pos = obj.get("position")
        obj_orb = db.resolve_nearest_orbital(here_id, obj_pos) or ship_orb
        oid_val, oname_val = obj_orb if obj_orb else ("", "")
        if any(is_rift_text(x) for x in (oname, tname, gname)):
            rid = str(obj.get("ball_id") or oname or tname)
            db.upsert_rift(
                solar_system_id=here_id,
                solar_system_name=here_name,
                orbital_id=oid_val,
                orbital_name=oname_val,
                rift_id=rid,
                rift_name=oname or tname,
                rift_type=tname or "Rift",
                status="active",
                pos=obj_pos if isinstance(obj_pos, list) and len(obj_pos) == 3 else None,
                distance_m=obj.get("distance"),
                seen_by=character,
            )
            rifts_synced += 1
            continue
        combined = f"{tname} {gname} {oname}".lower()
        if tname.strip() in RAW_MINEABLE_TYPES or any(
            kw in combined
            for kw in ("asteroid", "ore", "wreck", "salvage", "debris", "husk", "crude", "bitumen", "pitch", "cache", "cinderwrack", "floe", "hoarfrost")
        ):
            rname = tname.strip() or oname.strip() or gname.strip()
            if rname:
                db.upsert_resource(
                    solar_system_id=here_id,
                    solar_system_name=here_name,
                    orbital_id=oid_val,
                    orbital_name=oname_val,
                    resource_name=rname,
                    resource_category=classify_resource_category(rname, tname, gname),
                    source_object_type=tname,
                    seen_by=character,
                )
                resources_synced += 1

    npc_agg: dict[str, dict[str, Any]] = {}
    for sh in ships:
        if sh.get("npc") or sh.get("is_npc"):
            tn = str(sh.get("type_name") or sh.get("name") or "Unknown NPC").strip()
            entry_agg = npc_agg.setdefault(
                tn,
                {"name": str(sh.get("name") or tn), "count": 0, "attacked": False},
            )
            entry_agg["count"] += 1
            if sh.get("attacking_me") or sh.get("targeting_me") or sh.get("hostile"):
                entry_agg["attacked"] = True
    for tn, agg in npc_agg.items():
        db.upsert_npc_sighting(
            solar_system_id=here_id,
            solar_system_name=here_name,
            orbital_id=ship_orb_id,
            orbital_name=ship_orb_name,
            npc_type=tn,
            npc_name=agg["name"],
            count_on_grid=agg["count"],
            attacked_player=agg["attacked"],
            seen_by=character,
        )
        npcs_synced += 1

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
        "orbitals_synced": orbitals_synced,
        "resources_synced": resources_synced,
        "npcs_synced": npcs_synced,
        "rifts_synced": rifts_synced,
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
