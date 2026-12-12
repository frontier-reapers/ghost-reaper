#!/usr/bin/env python3
"""Read, search, create/upsert, update, and delete entries in Ghost Reaper MemoryDB.

Examples:
  # List recent memories
  python .agents/skills/pilot/scripts/memory.py list --limit 10

  # Filter memories by category, character, system, or search text
  python .agents/skills/pilot/scripts/memory.py list --category intel --system 30020687 --query "Brimstone"

  # Fetch a single memory by ID or exact key
  python .agents/skills/pilot/scripts/memory.py get --id 12
  python .agents/skills/pilot/scripts/memory.py get --key "status:Pilot01:summary"

  # Create or upsert (when --key is supplied) a memory with automatic UTC timestamps
  python .agents/skills/pilot/scripts/memory.py add \\
    --category intel --key "status:Pilot01:summary" \\
    --title "Pilot01 ready" --content "Parked in umbra shade." \\
    --character "Pilot01" --system-id "30020687" --tags "shade,cast-ready"

  # Update or delete an existing memory by ID
  python .agents/skills/pilot/scripts/memory.py update --id 12 --confidence operator --content "Verified."
  python .agents/skills/pilot/scripts/memory.py delete --id 12
"""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path
from typing import Any

REPO_ROOT = Path(__file__).resolve().parents[4]
sys.path.insert(0, str(REPO_ROOT))

from dashboard.db import (  # noqa: E402
    DEFAULT_DB_PATH,
    VALID_CATEGORIES,
    VALID_CONFIDENCE,
    MemoryDB,
)


def _parse_tags(raw: str | None) -> list[str] | None:
    if raw is None:
        return None
    return [part.strip() for part in raw.split(",") if part.strip()]


def _read_content(content: str | None, content_file: str | None) -> str | None:
    if content_file is not None:
        if content_file == "-":
            return sys.stdin.read()
        return Path(content_file).read_text(encoding="utf-8")
    return content


def _format_memory_summary(item: dict[str, Any]) -> str:
    cat = str(item.get("category") or "note").upper()
    conf = str(item.get("confidence") or "observed")
    key_part = f" ({item['key']})" if item.get("key") else ""
    header = f"#{item['id']} [{cat}] [{conf}]{key_part} {item['title']}"
    meta_parts: list[str] = []
    if item.get("character_name"):
        meta_parts.append(f"char={item['character_name']}")
    if item.get("solar_system_name") or item.get("solar_system_id"):
        sys_lbl = item.get("solar_system_name") or item.get("solar_system_id")
        if item.get("solar_system_name") and item.get("solar_system_id"):
            sys_lbl = f"{item['solar_system_name']} ({item['solar_system_id']})"
        meta_parts.append(f"sys={sys_lbl}")
    if item.get("tags"):
        meta_parts.append(f"tags={','.join(item['tags'])}")
    if item.get("updated_at"):
        meta_parts.append(f"updated={item['updated_at']}")
    body = str(item.get("content") or "").strip().replace("\r\n", "\n")
    preview = body if len(body) <= 200 else body[:197] + "..."
    lines = [header]
    if meta_parts:
        lines.append("    " + " | ".join(meta_parts))
    lines.append("    " + preview.replace("\n", "\n    "))
    return "\n".join(lines)


def _format_memory_full(item: dict[str, Any]) -> str:
    cat = str(item.get("category") or "note").upper()
    conf = str(item.get("confidence") or "observed")
    key_part = f" ({item['key']})" if item.get("key") else ""
    lines = [f"#{item['id']} [{cat}] [{conf}]{key_part} {item['title']}"]
    meta_parts: list[str] = []
    if item.get("character_name"):
        meta_parts.append(f"char={item['character_name']}")
    if item.get("solar_system_id"):
        meta_parts.append(f"system_id={item['solar_system_id']}")
    if item.get("solar_system_name"):
        meta_parts.append(f"system_name={item['solar_system_name']}")
    if item.get("tags"):
        meta_parts.append(f"tags={','.join(item['tags'])}")
    if item.get("created_at"):
        meta_parts.append(f"created={item['created_at']}")
    if item.get("updated_at"):
        meta_parts.append(f"updated={item['updated_at']}")
    if meta_parts:
        lines.append("  " + " | ".join(meta_parts))
    lines.append("")
    lines.append(str(item.get("content") or ""))
    return "\n".join(lines)


def cmd_list(args: argparse.Namespace) -> int:
    db = MemoryDB(args.db)
    items = db.list_memories(
        query=args.query,
        category=args.category,
        character_name=args.character,
        solar_system_id=args.system,
        limit=args.limit,
    )
    if args.json:
        print(json.dumps({"memories": items}, indent=2))
        return 0
    if not items:
        print(f"No matching memories in {args.db}.")
        return 0
    for item in items:
        print(_format_memory_summary(item))
    return 0


def cmd_get(args: argparse.Namespace) -> int:
    db = MemoryDB(args.db)
    with db.connect() as conn:
        if args.id is not None:
            row = conn.execute("SELECT * FROM memories WHERE id = ?", (args.id,)).fetchone()
        else:
            row = conn.execute("SELECT * FROM memories WHERE key = ?", (args.key.strip(),)).fetchone()
    if not row:
        target = f"id={args.id}" if args.id is not None else f"key={args.key!r}"
        print(f"Memory not found ({target}) in {args.db}.", file=sys.stderr)
        return 1
    item = db._format_memory(row)
    if args.json:
        print(json.dumps(item, indent=2))
    else:
        print(_format_memory_full(item))
    return 0


def cmd_add(args: argparse.Namespace) -> int:
    content = _read_content(args.content, args.content_file)
    if content is None or not content.strip():
        raise ValueError("content is required (pass --content or --content-file)")
    db = MemoryDB(args.db)
    created = db.create_memory(
        title=args.title,
        content=content,
        category=args.category,
        key=args.key,
        solar_system_id=args.system_id,
        solar_system_name=args.system_name,
        character_name=args.character,
        tags=_parse_tags(args.tags),
        confidence=args.confidence,
    )
    if args.json:
        print(json.dumps(created, indent=2))
    else:
        print(_format_memory_summary(created))
    return 0


def cmd_update(args: argparse.Namespace) -> int:
    patch: dict[str, Any] = {}
    if args.title is not None:
        patch["title"] = args.title
    content = _read_content(args.content, args.content_file)
    if content is not None:
        patch["content"] = content
    if args.category is not None:
        patch["category"] = args.category
    if args.key is not None:
        patch["key"] = args.key
    if args.system_id is not None:
        patch["solar_system_id"] = args.system_id
    if args.system_name is not None:
        patch["solar_system_name"] = args.system_name
    if args.character is not None:
        patch["character_name"] = args.character
    if args.tags is not None:
        patch["tags"] = _parse_tags(args.tags) or []
    if args.confidence is not None:
        patch["confidence"] = args.confidence
    if not patch:
        raise ValueError("specify at least one field to update")

    db = MemoryDB(args.db)
    updated = db.update_memory(args.id, patch)
    if not updated:
        print(f"Memory #{args.id} not found in {args.db}.", file=sys.stderr)
        return 1
    if args.json:
        print(json.dumps(updated, indent=2))
    else:
        print(_format_memory_summary(updated))
    return 0


def cmd_delete(args: argparse.Namespace) -> int:
    db = MemoryDB(args.db)
    deleted = db.delete_memory(args.id)
    if not deleted:
        print(f"Memory #{args.id} not found in {args.db}.", file=sys.stderr)
        return 1
    if args.json:
        print(json.dumps({"deleted": True, "id": args.id}, indent=2))
    else:
        print(f"Deleted memory #{args.id}.")
    return 0


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description="Read, search, and manage Ghost Reaper shared MemoryDB entries."
    )
    sub = parser.add_subparsers(dest="command", required=True)

    p_list = sub.add_parser("list", help="List and search memories")
    p_list.add_argument("--db", default=str(DEFAULT_DB_PATH), help="Path to SQLite MemoryDB")
    p_list.add_argument("--query", default=None, help="Substring match across title, content, tags, key, system")
    p_list.add_argument("--category", default="all", choices=["all"] + sorted(VALID_CATEGORIES))
    p_list.add_argument("--character", default=None, help="Filter by character_name")
    p_list.add_argument("--system", default=None, help="Filter by solar_system_id")
    p_list.add_argument("--limit", type=int, default=25, help="Maximum rows to return (1-500)")
    p_list.add_argument("--json", action="store_true", help="Emit JSON output")
    p_list.set_defaults(func=cmd_list)

    p_get = sub.add_parser("get", help="Fetch a single memory by ID or exact key")
    p_get.add_argument("--db", default=str(DEFAULT_DB_PATH), help="Path to SQLite MemoryDB")
    grp = p_get.add_mutually_exclusive_group(required=True)
    grp.add_argument("--id", type=int, help="Numeric memory ID")
    grp.add_argument("--key", help="Exact memory key")
    p_get.add_argument("--json", action="store_true", help="Emit JSON output")
    p_get.set_defaults(func=cmd_get)

    p_add = sub.add_parser("add", aliases=["upsert"], help="Create or upsert (by --key) a memory")
    p_add.add_argument("--db", default=str(DEFAULT_DB_PATH), help="Path to SQLite MemoryDB")
    p_add.add_argument("--title", required=True, help="Short memory title")
    p_add.add_argument("--content", default=None, help="Memory body text")
    p_add.add_argument("--content-file", default=None, help="Read memory body from file (or '-' for stdin)")
    p_add.add_argument("--category", default="note", choices=sorted(VALID_CATEGORIES))
    p_add.add_argument("--key", default=None, help="Optional unique key for idempotent upserts")
    p_add.add_argument("--system-id", default=None, help="Solar system ID (exact string)")
    p_add.add_argument("--system-name", default=None, help="Solar system name")
    p_add.add_argument("--character", default=None, help="Character name")
    p_add.add_argument("--tags", default=None, help="Comma-separated tags")
    p_add.add_argument("--confidence", default="observed", choices=sorted(VALID_CONFIDENCE))
    p_add.add_argument("--json", action="store_true", help="Emit JSON output")
    p_add.set_defaults(func=cmd_add)

    p_upd = sub.add_parser("update", help="Update fields on an existing memory by ID")
    p_upd.add_argument("--db", default=str(DEFAULT_DB_PATH), help="Path to SQLite MemoryDB")
    p_upd.add_argument("--id", required=True, type=int, help="Numeric memory ID")
    p_upd.add_argument("--title", default=None)
    p_upd.add_argument("--content", default=None)
    p_upd.add_argument("--content-file", default=None, help="Read replacement body from file (or '-' for stdin)")
    p_upd.add_argument("--category", default=None, choices=sorted(VALID_CATEGORIES))
    p_upd.add_argument("--key", default=None)
    p_upd.add_argument("--system-id", default=None)
    p_upd.add_argument("--system-name", default=None)
    p_upd.add_argument("--character", default=None)
    p_upd.add_argument("--tags", default=None, help="Comma-separated replacement tags")
    p_upd.add_argument("--confidence", default=None, choices=sorted(VALID_CONFIDENCE))
    p_upd.add_argument("--json", action="store_true", help="Emit JSON output")
    p_upd.set_defaults(func=cmd_update)

    p_del = sub.add_parser("delete", help="Delete a memory by ID")
    p_del.add_argument("--db", default=str(DEFAULT_DB_PATH), help="Path to SQLite MemoryDB")
    p_del.add_argument("--id", required=True, type=int, help="Numeric memory ID")
    p_del.add_argument("--json", action="store_true", help="Emit JSON output")
    p_del.set_defaults(func=cmd_delete)

    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    try:
        return int(args.func(args))
    except ValueError as exc:
        print(f"Error: {exc}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
