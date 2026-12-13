#!/usr/bin/env python3
"""Inspect, acknowledge, release, and configure Ghost Reaper imperative alerts.

Examples:
  python .agents/skills/pilot/scripts/alerts.py status --character "Pilot01"
  python .agents/skills/pilot/scripts/alerts.py ack --character "Pilot01" --hazard combat --ttl 180 --note "Engaging Armilla"
  python .agents/skills/pilot/scripts/alerts.py release --character "Pilot01" --hazard all
  python .agents/skills/pilot/scripts/alerts.py config --character "Pilot01" --auto-steer off
"""

from __future__ import annotations

import argparse
import json
import sys
import urllib.error
import urllib.parse
import urllib.request
from typing import Any

DEFAULT_API_URL = "http://127.0.0.1:8787"

VALID_HAZARDS = (
    "heat",
    "strain",
    "corruption",
    "combat",
    "fuel",
    "overload",
    "respawn",
    "client_hung",
    "all",
)


def _api_request(
    *,
    api_url: str,
    path: str,
    method: str = "GET",
    payload: dict[str, Any] | None = None,
) -> dict[str, Any]:
    base = str(api_url or DEFAULT_API_URL).rstrip("/")
    url = f"{base}{path}"
    data = json.dumps(payload).encode("utf-8") if payload is not None else None
    headers = {"X-Ghost-Reaper": "1"}
    if data is not None:
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=3.0) as resp:
            raw = resp.read().decode("utf-8")
            return json.loads(raw) if raw.strip() else {}
    except urllib.error.HTTPError as exc:
        body = exc.read().decode("utf-8", errors="replace")
        try:
            err_msg = json.loads(body).get("error") or body
        except json.JSONDecodeError:
            err_msg = body or str(exc)
        raise RuntimeError(f"HTTP {exc.code}: {err_msg}") from exc
    except (urllib.error.URLError, TimeoutError, OSError) as exc:
        raise RuntimeError(f"Could not reach Ghost Reaper API at {base}: {exc}") from exc


def _print_char_state(st: dict[str, Any]) -> None:
    cname = st.get("character_name") or st.get("character_id") or "Unknown"
    tier = (st.get("highest_tier") or "clear").upper()
    steer = "ON" if st.get("auto_steer", True) else "OFF"
    armed = "ARMED" if st.get("armed") else "UNARMED"
    print(f"{cname} (#{st.get('character_id', '--')}): tier={tier} auto_steer={steer} combat={armed}")
    for al in st.get("alerts") or []:
        ack = f" [ACKED until {al.get('ack_until')}]" if al.get("acked") else ""
        print(f"  - [{str(al.get('tier', '')).upper()}] {al.get('hazard')}: {al.get('title')} — {al.get('detail')}{ack}")
    if st.get("last_reflex"):
        rf = st["last_reflex"]
        print(f"  * Last reflex ({rf.get('outcome')}): {rf.get('summary')}")


def cmd_status(args: argparse.Namespace) -> int:
    if args.character:
        enc = urllib.parse.quote(args.character.strip(), safe="")
        data = _api_request(api_url=args.api, path=f"/api/characters/{enc}/alerts")
        if args.json:
            print(json.dumps(data, indent=2))
        else:
            _print_char_state(data)
        return 0

    data = _api_request(api_url=args.api, path="/api/alerts")
    if args.json:
        print(json.dumps(data, indent=2))
        return 0
    summary = data.get("summary") or {}
    print(
        f"Fleet Alerts: total={summary.get('total_alerts', 0)} unacked={summary.get('unacked_alerts', 0)} "
        f"(black={summary.get('black_count', 0)}, red={summary.get('red_count', 0)}, yellow={summary.get('yellow_count', 0)})"
    )
    alerts_map = data.get("alerts") or {}
    if not alerts_map:
        print("No tracked characters yet.")
        return 0
    for st in alerts_map.values():
        _print_char_state(st)
    return 0


def cmd_ack(args: argparse.Namespace) -> int:
    enc = urllib.parse.quote(args.character.strip(), safe="")
    payload = {
        "hazard": args.hazard,
        "ttl_seconds": args.ttl,
        "by": args.by,
        "note": args.note,
    }
    data = _api_request(api_url=args.api, path=f"/api/characters/{enc}/alerts/ack", method="POST", payload=payload)
    if args.json:
        print(json.dumps(data, indent=2))
    else:
        _print_char_state(data)
    return 0


def cmd_release(args: argparse.Namespace) -> int:
    enc = urllib.parse.quote(args.character.strip(), safe="")
    payload = {"hazard": args.hazard}
    data = _api_request(api_url=args.api, path=f"/api/characters/{enc}/alerts/release", method="POST", payload=payload)
    if args.json:
        print(json.dumps(data, indent=2))
    else:
        _print_char_state(data)
    return 0


def cmd_config(args: argparse.Namespace) -> int:
    enc = urllib.parse.quote(args.character.strip(), safe="")
    enabled = args.auto_steer == "on"
    data = _api_request(
        api_url=args.api,
        path=f"/api/characters/{enc}/alerts/settings",
        method="PUT",
        payload={"auto_steer": enabled},
    )
    if args.json:
        print(json.dumps(data, indent=2))
    else:
        _print_char_state(data)
    return 0


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="Inspect and manage Ghost Reaper imperative alerts.")
    sub = parser.add_subparsers(dest="command", required=True)

    p_status = sub.add_parser("status", help="Show fleet or per-character alert state")
    p_status.add_argument("--character", default="", help="Optional character name or ID")
    p_status.add_argument("--api", default=DEFAULT_API_URL)
    p_status.add_argument("--json", action="store_true")
    p_status.set_defaults(func=cmd_status)

    p_ack = sub.add_parser("ack", help="Acknowledge an alert hazard (suppresses re-interrupts and escalations)")
    p_ack.add_argument("--character", required=True, help="Character name or ID")
    p_ack.add_argument("--hazard", default="all", choices=VALID_HAZARDS)
    p_ack.add_argument("--ttl", type=int, default=180, help="Lease TTL in seconds (max 600)")
    p_ack.add_argument("--by", default="agent", help="Acknowledger label")
    p_ack.add_argument("--note", default="", help="Short remediation note")
    p_ack.add_argument("--api", default=DEFAULT_API_URL)
    p_ack.add_argument("--json", action="store_true")
    p_ack.set_defaults(func=cmd_ack)

    p_rel = sub.add_parser("release", help="Release an acknowledged hazard lease")
    p_rel.add_argument("--character", required=True, help="Character name or ID")
    p_rel.add_argument("--hazard", default="all", choices=VALID_HAZARDS)
    p_rel.add_argument("--api", default=DEFAULT_API_URL)
    p_rel.add_argument("--json", action="store_true")
    p_rel.set_defaults(func=cmd_release)

    p_cfg = sub.add_parser("config", help="Toggle auto-steering interrupts for a character")
    p_cfg.add_argument("--character", required=True, help="Character name or ID")
    p_cfg.add_argument("--auto-steer", required=True, choices=["on", "off"])
    p_cfg.add_argument("--api", default=DEFAULT_API_URL)
    p_cfg.add_argument("--json", action="store_true")
    p_cfg.set_defaults(func=cmd_config)

    return parser


def main() -> int:
    parser = build_parser()
    args = parser.parse_args()
    try:
        return int(args.func(args))
    except Exception as exc:
        print(f"Error: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
