#!/usr/bin/env python3
"""Query and record structured Galactic Intel in Ghost Reaper's shared MemoryDB.

Subcommands:
  summary                               Show global counts, active rifts, and known systems
  list <type> [filters...]              Paginated, filterable, sortable query across any intel type
                                        (systems|orbitals|resources|npcs|rifts|structures|safety)
  record-orbital                        Upsert an orbital, site, POI, or location
  record-resource                       Upsert a resource deposit attributed to a system & orbital
  record-npc                            Upsert an NPC sighting attributed to a system & orbital
  record-rift                           Upsert a Rift sighting visible to all fleet characters
  set-safety                            Set or override safety status (safe|caution|dangerous|unknown)
"""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[4]
sys.path.insert(0, str(REPO_ROOT))

from dashboard.db import (
    DEFAULT_DB_PATH,
    VALID_INTEL_TYPES,
    VALID_NPC_DISPOSITIONS,
    VALID_RESOURCE_CATEGORIES,
    VALID_RIFT_STATUSES,
    VALID_SAFETY_SOURCES,
    VALID_SAFETY_STATUSES,
    MemoryDB,
)


def cmd_summary(args: argparse.Namespace) -> int:
    db = MemoryDB(args.db)
    print(json.dumps(db.get_intel_summary(), indent=2))
    return 0


def cmd_list(args: argparse.Namespace) -> int:
    db = MemoryDB(args.db)
    res = db.query_intel(
        args.type,
        page=args.page,
        page_size=args.page_size,
        sort_by=args.sort,
        sort_dir=args.dir,
        query=args.q,
        system=args.system,
        orbital=args.orbital,
        safety=args.safety,
        kind=args.kind,
        category=args.category,
        disposition=args.disposition,
        status=args.status,
        owned=args.owned,
        entity_type=args.entity_type,
        has_rifts=args.has_rifts,
        attacked_only=args.attacked_only,
    )
    print(json.dumps(res, indent=2))
    return 0


def cmd_record_orbital(args: argparse.Namespace) -> int:
    db = MemoryDB(args.db)
    rec = db.upsert_orbital(
        solar_system_id=args.system_id,
        solar_system_name=args.system_name,
        orbital_id=args.orbital_id or args.orbital_name,
        orbital_name=args.orbital_name or args.orbital_id,
        orbital_kind=args.kind,
        safety_status=args.safety or None,
        safety_notes=args.notes,
        safety_source=args.source,
        discovered_by=args.character,
    )
    print(json.dumps(rec, indent=2))
    return 0


def cmd_record_resource(args: argparse.Namespace) -> int:
    db = MemoryDB(args.db)
    rec = db.upsert_resource(
        solar_system_id=args.system_id,
        solar_system_name=args.system_name,
        orbital_id=args.orbital_id or args.orbital_name,
        orbital_name=args.orbital_name or args.orbital_id,
        resource_name=args.resource_name,
        resource_category=args.category or None,
        source_object_type=args.source_type,
        quantity_hint=args.quantity_hint,
        seen_by=args.character or "",
        notes=args.notes,
    )
    print(json.dumps(rec, indent=2))
    return 0


def cmd_record_npc(args: argparse.Namespace) -> int:
    db = MemoryDB(args.db)
    rec = db.upsert_npc_sighting(
        solar_system_id=args.system_id,
        solar_system_name=args.system_name,
        orbital_id=args.orbital_id or args.orbital_name,
        orbital_name=args.orbital_name or args.orbital_id,
        npc_type=args.npc_type,
        npc_name=args.npc_name or args.npc_type,
        disposition=args.disposition or None,
        safety_status=args.safety or None,
        safety_notes=args.notes,
        safety_source=args.source,
        count_on_grid=args.count,
        attacked_player=args.attacked,
        seen_by=args.character or "",
    )
    print(json.dumps(rec, indent=2))
    return 0


def cmd_record_rift(args: argparse.Namespace) -> int:
    db = MemoryDB(args.db)
    rec = db.upsert_rift(
        solar_system_id=args.system_id,
        solar_system_name=args.system_name,
        orbital_id=args.orbital_id or args.orbital_name,
        orbital_name=args.orbital_name or args.orbital_id,
        rift_id=args.rift_id or args.rift_name,
        rift_name=args.rift_name or args.rift_id,
        rift_type=args.rift_type,
        status=args.status,
        destination_system_id=args.dest_system_id,
        destination_system_name=args.dest_system_name,
        safety_status=args.safety,
        safety_notes=args.safety_notes,
        safety_source=args.source,
        distance_m=args.distance_m,
        seen_by=args.character or "",
        notes=args.notes,
    )
    print(json.dumps(rec, indent=2))
    return 0


def cmd_set_safety(args: argparse.Namespace) -> int:
    db = MemoryDB(args.db)
    updated = db.set_intel_safety(
        entity_type=args.type,
        entity_id=args.id,
        safety_status=args.safety,
        safety_notes=args.notes,
        safety_source=args.source,
    )
    if updated is None:
        print(json.dumps({"error": f"{args.type} '{args.id}' not found"}), file=sys.stderr)
        return 1
    print(json.dumps(updated, indent=2))
    return 0


def build_parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(description="Ghost Reaper Galactic Intel CLI")
    p.add_argument("--db", default=str(DEFAULT_DB_PATH), help="Path to SQLite MemoryDB")
    sub = p.add_subparsers(dest="subcommand", required=True)

    s_sum = sub.add_parser("summary", help="Show Galactic Intel summary & active rifts")
    s_sum.set_defaults(func=cmd_summary)

    s_list = sub.add_parser("list", help="Query paginated, filtered, sorted Galactic Intel")
    s_list.add_argument("type", choices=sorted(VALID_INTEL_TYPES))
    s_list.add_argument("--page", type=int, default=1)
    s_list.add_argument("--page-size", type=int, default=25)
    s_list.add_argument("--sort", default="")
    s_list.add_argument("--dir", choices=["asc", "desc"], default="desc")
    s_list.add_argument("--q", default="")
    s_list.add_argument("--system", default="")
    s_list.add_argument("--orbital", default="")
    s_list.add_argument("--safety", default="")
    s_list.add_argument("--kind", default="")
    s_list.add_argument("--category", default="")
    s_list.add_argument("--disposition", default="")
    s_list.add_argument("--status", default="")
    s_list.add_argument("--owned", default="")
    s_list.add_argument("--entity-type", default="")
    s_list.add_argument("--has-rifts", default="")
    s_list.add_argument("--attacked-only", default="")
    s_list.set_defaults(func=cmd_list)

    s_orb = sub.add_parser("record-orbital", help="Record an orbital, site, POI, or location")
    s_orb.add_argument("--system-id", required=True)
    s_orb.add_argument("--system-name", default="")
    s_orb.add_argument("--orbital-id", default="")
    s_orb.add_argument("--orbital-name", default="")
    s_orb.add_argument("--kind", default="Orbital")
    s_orb.add_argument("--safety", choices=sorted(VALID_SAFETY_STATUSES), default="")
    s_orb.add_argument("--notes", default="")
    s_orb.add_argument("--source", choices=sorted(VALID_SAFETY_SOURCES), default="agent")
    s_orb.add_argument("--character", default="")
    s_orb.set_defaults(func=cmd_record_orbital)

    s_res = sub.add_parser("record-resource", help="Record a resource deposit in a system/orbital")
    s_res.add_argument("--system-id", required=True)
    s_res.add_argument("--system-name", default="")
    s_res.add_argument("--orbital-id", default="")
    s_res.add_argument("--orbital-name", default="")
    s_res.add_argument("--resource-name", required=True)
    s_res.add_argument("--category", choices=sorted(VALID_RESOURCE_CATEGORIES), default="")
    s_res.add_argument("--source-type", default="")
    s_res.add_argument("--quantity-hint", default="")
    s_res.add_argument("--character", default="")
    s_res.add_argument("--notes", default="")
    s_res.set_defaults(func=cmd_record_resource)

    s_npc = sub.add_parser("record-npc", help="Record an NPC sighting in a system/orbital")
    s_npc.add_argument("--system-id", required=True)
    s_npc.add_argument("--system-name", default="")
    s_npc.add_argument("--orbital-id", default="")
    s_npc.add_argument("--orbital-name", default="")
    s_npc.add_argument("--npc-type", required=True)
    s_npc.add_argument("--npc-name", default="")
    s_npc.add_argument("--disposition", choices=sorted(VALID_NPC_DISPOSITIONS), default="")
    s_npc.add_argument("--safety", choices=sorted(VALID_SAFETY_STATUSES), default="")
    s_npc.add_argument("--notes", default="")
    s_npc.add_argument("--source", choices=sorted(VALID_SAFETY_SOURCES), default="agent")
    s_npc.add_argument("--count", type=int, default=1)
    s_npc.add_argument("--attacked", action="store_true")
    s_npc.add_argument("--character", default="")
    s_npc.set_defaults(func=cmd_record_npc)

    s_rift = sub.add_parser("record-rift", help="Record a Rift sighting visible across all characters")
    s_rift.add_argument("--system-id", required=True)
    s_rift.add_argument("--system-name", default="")
    s_rift.add_argument("--orbital-id", default="")
    s_rift.add_argument("--orbital-name", default="")
    s_rift.add_argument("--rift-id", default="")
    s_rift.add_argument("--rift-name", required=True)
    s_rift.add_argument("--rift-type", default="Rift")
    s_rift.add_argument("--status", choices=sorted(VALID_RIFT_STATUSES), default="active")
    s_rift.add_argument("--dest-system-id", default="")
    s_rift.add_argument("--dest-system-name", default="")
    s_rift.add_argument("--safety", choices=sorted(VALID_SAFETY_STATUSES), default="caution")
    s_rift.add_argument("--safety-notes", default="")
    s_rift.add_argument("--source", choices=sorted(VALID_SAFETY_SOURCES), default="agent")
    s_rift.add_argument("--distance-m", type=float, default=None)
    s_rift.add_argument("--character", default="")
    s_rift.add_argument("--notes", default="")
    s_rift.set_defaults(func=cmd_record_rift)

    s_safe = sub.add_parser("set-safety", help="Set safety rating on an NPC, orbital, location, structure, rift, or system")
    s_safe.add_argument("--type", required=True, choices=["npc", "orbital", "location", "structure", "rift", "system"])
    s_safe.add_argument("--id", required=True)
    s_safe.add_argument("--safety", required=True, choices=sorted(VALID_SAFETY_STATUSES))
    s_safe.add_argument("--notes", default="")
    s_safe.add_argument("--source", choices=sorted(VALID_SAFETY_SOURCES), default="agent")
    s_safe.set_defaults(func=cmd_set_safety)

    return p


def main() -> int:
    parser = build_parser()
    args = parser.parse_args()
    return int(args.func(args))


if __name__ == "__main__":
    raise SystemExit(main())
