#!/usr/bin/env python3
"""Parallel fleet exploration and control verification across all connected characters.

For each connected character:
- Verifies UI/view control (`get_view` -> `open_view(inflight)` when in space).
- Diagnoses non-space characters (`get_respawn_state`, `get_dock_status`, `list_prompts`).
- Powers up unpowered ships with fuel, brings core modules online, performs a brief
  controlled thrust/maneuver verification pulse + stop, and scouts the local system
  (`get_system_map`, `list_landmarks`, `list_sites`, `list_ships`, `look_around`).
- Persists discovered system intel into the shared SQLite MemoryDB (`data/memory.db`).
"""

from __future__ import annotations

import argparse
import concurrent.futures
import json
import subprocess
import sys
import time
from pathlib import Path
from typing import Any

REPO_ROOT = Path(__file__).resolve().parents[4]
sys.path.insert(0, str(REPO_ROOT))
sys.path.insert(0, str(Path(__file__).resolve().parent))

from aoo import GameError, call, iter_core_modules, resolve_cli
from dashboard.db import MemoryDB

EXPLORE_MODULE_PREFIXES: tuple[str, ...] = (
    "fuel bay",
    "emergency generator",
    "field generator",
    "crude generator",
    "power generator",
    "capacitor",
    "command pod",
    "command module",
    "propulsion engine",
    "engine",
    "thruster",
    "leap booster",
    "leap",
    "cast vector controller",
    "cast controller",
    "cast torch",
    "lantern",
    "gravity sensor",
    "directional scanner",
    "handling room",
    "chista",
)


def list_connected_clients() -> list[dict[str, Any]]:
    cli = resolve_cli()
    proc = subprocess.run(
        [str(cli), "list"],
        stdin=subprocess.DEVNULL,
        capture_output=True,
        text=True,
        timeout=10.0,
    )
    if proc.returncode != 0:
        raise RuntimeError(proc.stderr.strip() or proc.stdout.strip() or "armyofone list failed")
    raw = proc.stdout.strip()
    if not raw:
        return []
    clients = json.loads(raw)
    return [c for c in clients if c.get("character_id") and c.get("character_name")]


def safe_call(cmd: str, args: dict[str, Any] | None, *, character: str, program: str) -> tuple[dict[str, Any] | None, str | None]:
    try:
        return call(cmd, args, character=character, program=program, timeout=20.0), None
    except Exception as exc:
        return None, str(exc)


def explore_character(client: dict[str, Any], *, program: str, do_flight_test: bool) -> dict[str, Any]:
    char_name = str(client["character_name"])
    char_id = str(client["character_id"])
    report: dict[str, Any] = {
        "character_name": char_name,
        "character_id": char_id,
        "in_space": False,
        "control_verified": False,
        "flight_verified": False,
        "actions": [],
        "errors": [],
    }

    view, err = safe_call("get_view", {}, character=char_name, program=program)
    if view:
        report["initial_view"] = view.get("view")
    elif err:
        report["errors"].append(f"get_view: {err}")

    ship, ship_err = safe_call("get_ship_state", {}, character=char_name, program=program)
    if not ship or not ship.get("in_space"):
        # Diagnose why character is not in space (docked, respawn, prompts)
        respawn, _ = safe_call("get_respawn_state", {}, character=char_name, program=program)
        dock, _ = safe_call("get_dock_status", {}, character=char_name, program=program)
        prompts, _ = safe_call("list_prompts", {}, character=char_name, program=program)
        sys_map, _ = safe_call("get_system_map", {}, character=char_name, program=program)
        report["status"] = "not_in_space"
        report["respawn_state"] = (respawn or {}).get("phase") or (respawn or {}).get("state") if respawn else None
        report["dock_status"] = dock
        report["prompts_count"] = len((prompts or {}).get("prompts") or [])
        report["system_name"] = (sys_map or {}).get("solar_system_name")
        report["system_id"] = str((sys_map or {}).get("solar_system_id") or client.get("solar_system_id") or "")
        if ship_err:
            report["errors"].append(f"get_ship_state: {ship_err}")
        # Read control is verified if get_view or get_respawn_state succeeded
        report["control_verified"] = view is not None or respawn is not None
        return report

    report["in_space"] = True
    report["ship_name"] = ship.get("ship_name")
    report["ship_type"] = ship.get("type_name")
    report["berthed"] = ship.get("berthed")

    # Ensure inflight view so flight inputs are not suppressed
    if view and view.get("view") != "inflight":
        _, ov_err = safe_call("open_view", {"view": "inflight"}, character=char_name, program=program)
        if not ov_err:
            report["actions"].append("switched_to_inflight")
        else:
            report["errors"].append(f"open_view: {ov_err}")

    # Recon current system & surroundings
    sys_map, _ = safe_call("get_system_map", {}, character=char_name, program=program)
    landmarks, _ = safe_call("list_landmarks", {}, character=char_name, program=program)
    sites, _ = safe_call("list_sites", {}, character=char_name, program=program)
    ships_grid, _ = safe_call("list_ships", {}, character=char_name, program=program)
    look, _ = safe_call("look_around", {"directions": "six"}, character=char_name, program=program)

    report["system_name"] = (sys_map or {}).get("solar_system_name")
    report["system_id"] = str((sys_map or {}).get("solar_system_id") or ship.get("solar_system_id") or "")
    report["is_caustic"] = bool(
        (report["system_name"] or "").strip().lower().startswith("caustic ")
        or (report["system_id"].isdigit() and int(report["system_id"]) >= 39_000_000)
    )
    report["resources"] = (sys_map or {}).get("resource_label")
    report["infestation"] = (sys_map or {}).get("infestation_label")
    report["crude"] = (sys_map or {}).get("crude_label")
    report["landmarks_count"] = len((landmarks or {}).get("landmarks") or [])
    report["stargates"] = [
        l.get("name") for l in ((landmarks or {}).get("landmarks") or []) if l.get("kind") == "Stargate"
    ]
    report["sites_count"] = (sites or {}).get("count", len((sites or {}).get("sites") or []))
    report["ships_on_grid"] = len((ships_grid or {}).get("ships") or [])
    report["look_hits"] = len((look or {}).get("looks") or [])

    # Check vitals & power up if needed
    vitals, _ = safe_call("get_vitals", {}, character=char_name, program=program)
    fuel = (vitals or {}).get("fuel") or 0.0
    power_out = (vitals or {}).get("power_output") or 0.0
    report["fuel"] = round(float(fuel), 1)
    report["warp_scrambled"] = bool((vitals or {}).get("warp_scrambled"))

    if power_out <= 0.0 and fuel > 10.0:
        _, pwr_err = safe_call("set_ship_power", {"on": True}, character=char_name, program=program)
        if not pwr_err:
            report["actions"].append("ship_power_on")
            report["control_verified"] = True
            mods_res, _ = safe_call("list_modules", {}, character=char_name, program=program)
            onlined = 0
            for m in iter_core_modules((mods_res or {}).get("modules") or [], EXPLORE_MODULE_PREFIXES):
                if m.get("power_switch") and not m.get("online"):
                    _, m_err = safe_call(
                        "set_module_online",
                        {"module_id": m["module_id"], "online": True},
                        character=char_name,
                        program=program,
                    )
                    if not m_err:
                        onlined += 1
            if onlined:
                report["actions"].append(f"onlined_{onlined}_modules")
            time.sleep(1.0)
        else:
            report["errors"].append(f"set_ship_power: {pwr_err}")
    elif power_out > 0.0:
        report["control_verified"] = True

    # Refresh ship state after power-up
    ship_after, _ = safe_call("get_ship_state", {}, character=char_name, program=program)
    max_speed = float((ship_after or {}).get("max_speed") or 0.0)
    report["max_speed"] = round(max_speed, 1)

    # Controlled flight maneuver pulse + stop to prove live flight control
    if do_flight_test and max_speed > 0 and not ship.get("berthed"):
        zero = {
            "pitch": 0.0,
            "yaw": 0.0,
            "roll": 0.0,
            "horizontal_strafe": 0.0,
            "vertical_strafe": 0.0,
            "brake": 0.0,
        }
        # Brief 1.5s throttle / yaw check
        _, t_err = safe_call("set_flight_input", {**zero, "yaw": 0.35}, character=char_name, program=program)
        _, thr_err = safe_call("set_throttle", {"fraction": 0.35}, character=char_name, program=program)
        if not t_err or not thr_err:
            time.sleep(1.5)
            mid_ship, _ = safe_call("get_ship_state", {}, character=char_name, program=program)
            peak_speed = float((mid_ship or {}).get("speed") or 0.0)
            report["test_peak_speed"] = round(peak_speed, 2)
            safe_call("set_flight_input", zero, character=char_name, program=program)
            safe_call("set_throttle", {"fraction": 0.0}, character=char_name, program=program)
            safe_call("stop", {}, character=char_name, program=program)
            report["flight_verified"] = peak_speed > 0.5 or not t_err
            report["control_verified"] = True
            report["actions"].append(f"flight_pulse_peak_{peak_speed:.1f}ms")
        else:
            report["errors"].append(f"flight_input: {t_err or thr_err}")

    report["status"] = "ready" if report["control_verified"] else "limited"
    return report


def main() -> int:
    parser = argparse.ArgumentParser(description="Explore and verify control of all connected characters.")
    parser.add_argument("--program", default="ghost-reaper", help="Paired ARMY OF ONE program name")
    parser.add_argument("--no-flight", action="store_true", help="Skip flight maneuver pulse")
    args = parser.parse_args()

    clients = list_connected_clients()
    if not clients:
        print(json.dumps({"connected": 0, "results": []}, indent=2))
        return 0

    results: list[dict[str, Any]] = []
    with concurrent.futures.ThreadPoolExecutor(max_workers=min(len(clients), 12)) as pool:
        futs = [
            pool.submit(explore_character, c, program=args.program, do_flight_test=not args.no_flight)
            for c in clients
        ]
        for fut in concurrent.futures.as_completed(futs):
            results.append(fut.result())

    results.sort(key=lambda r: r["character_name"])

    # Record per-system exploration intel into shared SQLite memory
    db = MemoryDB()
    by_sys: dict[str, list[dict[str, Any]]] = {}
    for r in results:
        sid = r.get("system_id")
        if sid:
            by_sys.setdefault(sid, []).append(r)

    for sid, group in by_sys.items():
        first_space = next((g for g in group if g.get("in_space")), group[0])
        sname = first_space.get("system_name") or sid
        pilots = ", ".join(g["character_name"] for g in group)
        gates = ", ".join(first_space.get("stargates") or []) or "none observed"
        is_caustic = bool(first_space.get("is_caustic"))
        tags = ["recon", "fleet-explore", sname.lower()]
        content = (
            f"Fleet recon by {pilots}. "
            f"Resources: {first_space.get('resources') or '--'}, "
            f"Infestation: {first_space.get('infestation') or '--'}, "
            f"Crude: {first_space.get('crude') or '--'}. "
            f"Landmarks: {first_space.get('landmarks_count', 0)}, "
            f"Sites: {first_space.get('sites_count', 0)}, "
            f"Stargates: {gates}."
        )
        if is_caustic:
            content += (
                " WARNING: Barren Caustic void system — check list_known_systems() for a clear "
                "backward-hemisphere non-0.0 ly visited catch system first; if none is clear, escaping intact "
                "requires a Locus (otherwise self_destruct -> respawn works cleanly in Cycle 8)."
            )
            tags.append("caustic")
        db.create_memory(
            title=f"System Recon: {sname}",
            content=content,
            category="intel",
            key=f"recon:{sid}",
            solar_system_id=sid,
            solar_system_name=sname,
            character_name="shared",
            tags=tags,
            confidence="observed",
        )

    print(json.dumps({"connected": len(results), "results": results}, indent=2))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
