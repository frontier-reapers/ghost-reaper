#!/usr/bin/env python3
"""Power up the ship (waiting for post-spawn network sync if needed) and online core modules."""

from __future__ import annotations

import argparse
import json
import sys
import time

from aoo import GameError, call, iter_core_modules


def power_up(
    max_wait: int = 300,
    poll_interval: int = 20,
    *,
    character: str | None = None,
    program: str | None = None,
) -> dict:
    deadline = time.time() + max_wait
    attempt = 0
    while True:
        attempt += 1
        try:
            res = call("set_ship_power", {"on": True}, character=character, program=program)
            print(f"[power_up] Ship power ON (attempt {attempt}): {res}", flush=True)
            break
        except GameError as exc:
            msg = str(exc)
            if "cannot be found on the network yet" in msg and time.time() < deadline:
                print(
                    f"[power_up] Attempt {attempt}: waiting {poll_interval}s for network sync...",
                    flush=True,
                )
                time.sleep(poll_interval)
                continue
            raise

    # Bring core modules online (generator first)
    mods = call("list_modules", character=character, program=program).get("modules", [])

    onlined = []
    for m in iter_core_modules(mods):
        if m.get("power_switch") and not m.get("online"):
            name = m.get("type_name", "unknown")
            try:
                call(
                    "set_module_online",
                    {"module_id": m["module_id"], "online": True},
                    character=character,
                    program=program,
                )
                onlined.append(f"{name} ({m['module_id']})")
            except GameError as exc:
                print(f"[power_up] Could not online {name}: {exc}", flush=True)

    # Load any Chipped Lens / lens in cargo into an empty Cutting Laser
    cargo = call("list_cargo", character=character, program=program).get("items", [])
    mods = call("list_modules", character=character, program=program).get("modules", [])
    for m in mods:
        if m.get("type_name") == "Cutting Laser" and not m.get("charge"):
            for item in cargo:
                if "Lens" in item.get("type_name", ""):
                    try:
                        call(
                            "load_charge",
                            {"module_id": m["module_id"], "type_id": item["type_id"]},
                            character=character,
                            program=program,
                        )
                        print(f"[power_up] Loaded {item['type_name']} into Cutting Laser", flush=True)
                        break
                    except GameError as exc:
                        print(f"[power_up] Could not load lens: {exc}", flush=True)

    vitals = call("get_vitals", character=character, program=program)
    state = call("get_ship_state", character=character, program=program)
    return {
        "onlined": onlined,
        "fuel": vitals.get("fuel"),
        "fuel_capacity": vitals.get("fuel_capacity"),
        "power_output": vitals.get("power_output"),
        "power_load": vitals.get("power_load"),
        "max_speed": state.get("max_speed"),
        "solar_system_id": state.get("solar_system_id"),
    }


def main() -> None:
    parser = argparse.ArgumentParser(description="Power up ship and bring core modules online.")
    parser.add_argument("--character", default=None, help="Target character name")
    parser.add_argument("--program", default=None, help="Paired ARMY OF ONE program name")
    parser.add_argument("--max-wait", type=int, default=300, help="Max seconds to wait for network sync")
    parser.add_argument("--poll-interval", type=int, default=20, help="Seconds between retries")
    args = parser.parse_args()

    try:
        summary = power_up(
            max_wait=args.max_wait,
            poll_interval=args.poll_interval,
            character=args.character,
            program=args.program,
        )
        print(json.dumps(summary, indent=2))
    except GameError as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()
