#!/usr/bin/env python3
"""Set, inspect, or clear prominent per-rider activity status on the Ghost Reaper dashboard.

Examples:
  # Report an explanatory working activity (pushes via API if server is running, else SQLite)
  python3 .agents/skills/pilot/scripts/activity.py set --character "Pilot01" --text "Mining for Bitumen to build a Doblidoo"

  # Mark a rider as idle with an optional explanation
  python3 .agents/skills/pilot/scripts/activity.py idle --character "Pilot01" --text "Waiting for fuel resupply"

  # Clear explicit status so the dashboard auto-detects from telemetry/runs/objectives
  python3 .agents/skills/pilot/scripts/activity.py clear --character "Pilot01"

  # Inspect current rider activity status in SQLite
  python3 .agents/skills/pilot/scripts/activity.py show
"""

from __future__ import annotations

import argparse
import json
import sys
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path
from typing import Any

REPO_ROOT = Path(__file__).resolve().parents[4]
sys.path.insert(0, str(REPO_ROOT))

from dashboard.db import DEFAULT_DB_PATH, MemoryDB  # noqa: E402

DEFAULT_API_URL = "http://127.0.0.1:8787"


def _try_api_request(
    *,
    api_url: str,
    character: str,
    method: str,
    payload: dict[str, Any] | None = None,
) -> tuple[bool, dict[str, Any] | None, str | None]:
    base = str(api_url or "").rstrip("/")
    if not base:
        return False, None, None
    encoded = urllib.parse.quote(character.strip(), safe="")
    url = f"{base}/api/characters/{encoded}/activity"
    data = json.dumps(payload).encode("utf-8") if payload is not None else None
    headers = {"X-Ghost-Reaper": "1"}
    if data is not None:
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=1.5) as resp:
            raw = resp.read().decode("utf-8")
            parsed = json.loads(raw) if raw.strip() else {}
            return True, parsed, None
    except urllib.error.HTTPError as exc:
        body = exc.read().decode("utf-8", errors="replace")
        try:
            err_msg = json.loads(body).get("error") or body
        except json.JSONDecodeError:
            err_msg = body or str(exc)
        return True, None, f"HTTP {exc.code}: {err_msg}"
    except (urllib.error.URLError, TimeoutError, OSError):
        return False, None, None


def _apply_activity(
    *,
    args: argparse.Namespace,
    status: str,
    text: str,
    source: str,
) -> int:
    if not args.no_api:
        method = "DELETE" if status == "clear" else "PUT"
        payload = None if status == "clear" else {"status": status, "text": text, "source": source}
        reached, data, err = _try_api_request(
            api_url=args.api,
            character=args.character,
            method=method,
            payload=payload,
        )
        if reached:
            if err:
                print(f"Error: {err}", file=sys.stderr)
                return 1
            if args.json:
                print(json.dumps(data, indent=2))
            else:
                _print_record(data or {})
            return 0

    db = MemoryDB(args.db)
    rec = db.set_character_activity(args.character, status=status, text=text, source=source)
    if rec is None:
        print(f"Character {args.character!r} not found in {args.db}.", file=sys.stderr)
        return 1
    if args.json:
        print(json.dumps(rec, indent=2))
    else:
        _print_record(rec)
    return 0


def _print_record(rec: dict[str, Any]) -> None:
    name = rec.get("character_name") or rec.get("character_id") or "Unknown"
    st = rec.get("activity_status") or "auto"
    txt = rec.get("activity_text") or "(auto-detect)"
    src = rec.get("activity_source") or "-"
    print(f"{name} (#{rec.get('character_id', '--')}): [{st}] {txt} (source={src})")


def cmd_set(args: argparse.Namespace) -> int:
    return _apply_activity(args=args, status="working", text=args.text, source=args.source)


def cmd_idle(args: argparse.Namespace) -> int:
    return _apply_activity(args=args, status="idle", text=args.text, source=args.source)


def cmd_clear(args: argparse.Namespace) -> int:
    return _apply_activity(args=args, status="clear", text="", source="")


def cmd_show(args: argparse.Namespace) -> int:
    db = MemoryDB(args.db)
    chars = db.list_characters()
    if args.character:
        target = args.character.strip().lower()
        chars = [
            c
            for c in chars
            if str(c.get("character_id", "")).lower() == target
            or str(c.get("character_name", "")).strip().lower() == target
        ]
    out = [
        {
            "character_id": c.get("character_id"),
            "character_name": c.get("character_name"),
            "connected": c.get("connected"),
            "activity_status": c.get("activity_status", ""),
            "activity_text": c.get("activity_text", ""),
            "activity_source": c.get("activity_source", ""),
            "activity_updated_at": c.get("activity_updated_at"),
        }
        for c in chars
    ]
    if args.json:
        print(json.dumps({"characters": out}, indent=2))
        return 0
    if not out:
        print("No matching characters found.")
        return 0
    for item in out:
        _print_record(item)
    return 0


def _add_common_write_args(p: argparse.ArgumentParser) -> None:
    p.add_argument("--character", required=True, help="Character name or ID")
    p.add_argument("--db", default=str(DEFAULT_DB_PATH), help="Path to SQLite MemoryDB")
    p.add_argument("--api", default=DEFAULT_API_URL, help="Ghost Reaper dashboard API base URL")
    p.add_argument("--no-api", action="store_true", help="Write directly to SQLite without contacting HTTP API")
    p.add_argument("--json", action="store_true", help="Emit JSON output")


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description="Set, inspect, or clear prominent per-rider activity status in Ghost Reaper."
    )
    sub = parser.add_subparsers(dest="command", required=True)

    p_set = sub.add_parser("set", help="Set explanatory working activity for a character")
    _add_common_write_args(p_set)
    p_set.add_argument("--text", required=True, help='Explanatory status (e.g. "Mining for Bitumen to build a Doblidoo")')
    p_set.add_argument("--source", default="agent", choices=["agent", "operator", "runner"])
    p_set.set_defaults(func=cmd_set)

    p_idle = sub.add_parser("idle", help="Mark a character as idle (with optional explanation)")
    _add_common_write_args(p_idle)
    p_idle.add_argument("--text", default="", help="Optional idle reason (e.g. 'Waiting for fuel resupply')")
    p_idle.add_argument("--source", default="agent", choices=["agent", "operator", "runner"])
    p_idle.set_defaults(func=cmd_idle)

    p_clear = sub.add_parser("clear", help="Clear explicit status so dashboard auto-detects")
    _add_common_write_args(p_clear)
    p_clear.set_defaults(func=cmd_clear)

    p_show = sub.add_parser("show", help="Show recorded rider activity status")
    p_show.add_argument("--character", default="", help="Optional character name or ID filter")
    p_show.add_argument("--db", default=str(DEFAULT_DB_PATH), help="Path to SQLite MemoryDB")
    p_show.add_argument("--json", action="store_true", help="Emit JSON output")
    p_show.set_defaults(func=cmd_show)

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
