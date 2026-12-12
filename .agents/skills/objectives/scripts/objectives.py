#!/usr/bin/env python3
"""Read, create, and update scoped fleet and character objectives in Ghost Reaper MemoryDB.

Examples:
  # List open objectives for a character (returns both character-specific and fleet-wide objectives)
  python3 .agents/skills/objectives/scripts/objectives.py list --character "Pilot01"

  # List only fleet-wide open objectives
  python3 .agents/skills/objectives/scripts/objectives.py list --scope fleet

  # Mark an objective in progress with notes
  python3 .agents/skills/objectives/scripts/objectives.py update --id 3 --status in_progress --notes "En route to SYS|001"

  # Mark an objective completed
  python3 .agents/skills/objectives/scripts/objectives.py update --id 3 --status completed --notes "Delivered 50 Bitumen"
"""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path
from typing import Any

REPO_ROOT = Path(__file__).resolve().parents[4]
sys.path.insert(0, str(REPO_ROOT))

from dashboard.db import (
    DEFAULT_DB_PATH,
    VALID_OBJECTIVE_PRIORITIES,
    VALID_OBJECTIVE_SCOPES,
    VALID_OBJECTIVE_STATUSES,
    MemoryDB,
)


def _format_objective_line(obj: dict[str, Any]) -> str:
    scope_tag = (
        f"[CHARACTER:{obj['character_name']}]"
        if obj.get("scope") == "character"
        else "[FLEET]"
    )
    prio = str(obj.get("priority") or "normal").upper()
    status = str(obj.get("status") or "active").upper()
    lines = [f"#{obj['id']} {scope_tag} [{prio}] [{status}] {obj['title']}"]
    if obj.get("description"):
        lines.append(f"    desc: {obj['description']}")
    if obj.get("notes"):
        lines.append(f"    notes: {obj['notes']}")
    return "\n".join(lines)


def cmd_list(args: argparse.Namespace) -> int:
    db = MemoryDB(args.db)
    include_fleet = bool(args.character) and args.scope in ("", "all")
    scope_arg = None if (include_fleet or args.scope == "all") else args.scope
    items = db.list_objectives(
        scope=scope_arg,
        character_name=args.character or None,
        status=args.status or None,
        include_fleet_for_character=include_fleet,
    )
    if args.json:
        print(json.dumps({"objectives": items}, indent=2))
        return 0
    if not items:
        target = f"character={args.character} (incl. fleet)" if args.character else f"scope={args.scope}"
        print(f"No matching objectives in {args.db} ({target}, status={args.status}).")
        return 0
    for item in items:
        print(_format_objective_line(item))
    return 0


def cmd_add(args: argparse.Namespace) -> int:
    db = MemoryDB(args.db)
    created = db.create_objective(
        title=args.title,
        description=args.description,
        scope=args.scope,
        character_name=args.character or "",
        priority=args.priority,
        status=args.status,
        notes=args.notes,
    )
    if args.json:
        print(json.dumps(created, indent=2))
    else:
        print(_format_objective_line(created))
    return 0


def cmd_update(args: argparse.Namespace) -> int:
    db = MemoryDB(args.db)
    patch: dict[str, Any] = {}
    if args.status is not None:
        patch["status"] = args.status
    if args.notes is not None:
        patch["notes"] = args.notes
    if args.priority is not None:
        patch["priority"] = args.priority
    if args.title is not None:
        patch["title"] = args.title
    if args.description is not None:
        patch["description"] = args.description
    if not patch:
        print("Error: provide at least one field to update (--status, --notes, --priority, --title, --description).", file=sys.stderr)
        return 2
    updated = db.update_objective(args.id, patch)
    if updated is None:
        print(f"Objective #{args.id} not found.", file=sys.stderr)
        return 1
    if args.json:
        print(json.dumps(updated, indent=2))
    else:
        print(_format_objective_line(updated))
    return 0


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description="Read and update scoped fleet and character objectives in Ghost Reaper MemoryDB."
    )
    sub = parser.add_subparsers(dest="command", required=True)

    p_list = sub.add_parser("list", help="List fleet and/or character objectives")
    p_list.add_argument("--character", default="", help="Character name (includes both character-scoped and fleet-wide objectives unless --scope character is set)")
    p_list.add_argument("--scope", choices=["all", *sorted(VALID_OBJECTIVE_SCOPES)], default="all")
    p_list.add_argument("--status", choices=["open", "all", *sorted(VALID_OBJECTIVE_STATUSES)], default="open")
    p_list.add_argument("--db", default=str(DEFAULT_DB_PATH), help="Path to SQLite MemoryDB")
    p_list.add_argument("--json", action="store_true", help="Emit JSON output")
    p_list.set_defaults(func=cmd_list)

    p_add = sub.add_parser("add", help="Create a new scoped objective")
    p_add.add_argument("--title", required=True)
    p_add.add_argument("--description", default="")
    p_add.add_argument("--scope", choices=sorted(VALID_OBJECTIVE_SCOPES), default="fleet")
    p_add.add_argument("--character", default="", help="Required when --scope=character")
    p_add.add_argument("--priority", choices=sorted(VALID_OBJECTIVE_PRIORITIES), default="normal")
    p_add.add_argument("--status", choices=sorted(VALID_OBJECTIVE_STATUSES), default="active")
    p_add.add_argument("--notes", default="")
    p_add.add_argument("--db", default=str(DEFAULT_DB_PATH), help="Path to SQLite MemoryDB")
    p_add.add_argument("--json", action="store_true", help="Emit JSON output")
    p_add.set_defaults(func=cmd_add)

    p_upd = sub.add_parser("update", help="Update an existing objective's status or notes")
    p_upd.add_argument("--id", type=int, required=True)
    p_upd.add_argument("--status", choices=sorted(VALID_OBJECTIVE_STATUSES), default=None)
    p_upd.add_argument("--notes", default=None)
    p_upd.add_argument("--priority", choices=sorted(VALID_OBJECTIVE_PRIORITIES), default=None)
    p_upd.add_argument("--title", default=None)
    p_upd.add_argument("--description", default=None)
    p_upd.add_argument("--db", default=str(DEFAULT_DB_PATH), help="Path to SQLite MemoryDB")
    p_upd.add_argument("--json", action="store_true", help="Emit JSON output")
    p_upd.set_defaults(func=cmd_update)

    return parser


def main() -> int:
    parser = build_parser()
    args = parser.parse_args()
    try:
        return int(args.func(args))
    except ValueError as exc:
        print(f"Error: {exc}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
