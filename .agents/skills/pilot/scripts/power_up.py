#!/usr/bin/env python3
"""Power up the ship (waiting for post-spawn network sync if needed) and online core modules."""

from __future__ import annotations

import argparse
import json
import sys
import time

from aoo import CORE_MODULE_PREFIXES, GameError, call, iter_core_modules


GENERATOR_PREFIXES: tuple[str, ...] = (
    "emergency generator",
    "field generator",
    "crude generator",
    "power generator",
)


def _is_generator(type_name: str) -> bool:
    low = type_name.strip().lower()
    return any(low == p or low.startswith(p + " ") for p in GENERATOR_PREFIXES)


def power_up(
    max_wait: int = 300,
    poll_interval: int = 20,
    *,
    character: str | None = None,
    program: str | None = None,
    include_headlights: bool = False,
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
            low = msg.lower()
            if "cannot be found on the network yet" in low and time.time() < deadline:
                print(
                    f"[power_up] Attempt {attempt}: waiting {poll_interval}s for network sync...",
                    flush=True,
                )
                time.sleep(poll_interval)
                continue
            if "fuel bays offline" in low:
                raise GameError(
                    f"{msg} — Cycle 8 recovery: uninstall_module + install_module on one Fuel Bay restores it online=true with fuel preserved.",
                    data=exc.data,
                    code=exc.code,
                ) from exc
            if "no fuel" in low:
                raise GameError(
                    f"{msg} — Fuel Bay is empty; transfer/refuel fuel (`refuel` / `take`) or respawn if stranded.",
                    data=exc.data,
                    code=exc.code,
                ) from exc
            raise

    # Bring core modules online (fuel bays & generators first, respecting Cycle 8 breaker headroom)
    mods = call("list_modules", character=character, program=program).get("modules", [])
    vitals_init = call("get_vitals", character=character, program=program)
    avail_mw = float(vitals_init.get("power_output") or 0.0) - float(vitals_init.get("power_load") or 0.0)

    onlined = []
    skipped_budget = []
    prefixes = CORE_MODULE_PREFIXES + ("headlight controller", "headlight") if include_headlights else CORE_MODULE_PREFIXES
    for m in iter_core_modules(mods, prefixes=prefixes):
        if m.get("power_switch") and not m.get("online"):
            name = m.get("type_name", "unknown")
            draw = float(m.get("power_draw") or 0.0)
            if not _is_generator(name) and draw > 0.0 and draw > avail_mw + 1e-6:
                msg = f"{name} ({m['module_id']}) needs {draw:.2f} MW, headroom {max(0.0, avail_mw):.2f} MW"
                print(f"[power_up] Skipping {msg}", flush=True)
                skipped_budget.append(msg)
                continue
            try:
                call(
                    "set_module_online",
                    {"module_id": m["module_id"], "online": True},
                    character=character,
                    program=program,
                )
                onlined.append(f"{name} ({m['module_id']})")
                if _is_generator(name):
                    v_now = call("get_vitals", character=character, program=program)
                    avail_mw = float(v_now.get("power_output") or 0.0) - float(v_now.get("power_load") or 0.0)
                else:
                    avail_mw -= draw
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
    temperature = None
    try:
        t = call("get_temperature", character=character, program=program)
        if isinstance(t, dict):
            temperature = {
                "external": t.get("external"),
                "internal": t.get("internal"),
                "overheat_at": t.get("overheat_at"),
                "state": t.get("state"),
            }
    except GameError:
        pass
    shell_vitality = None
    try:
        sh = call("get_shell_status", character=character, program=program)
        if isinstance(sh, dict):
            shell_vitality = sh.get("vitality")
    except GameError:
        pass
    return {
        "onlined": onlined,
        "skipped_power_budget": skipped_budget,
        "fuel": vitals.get("fuel"),
        "fuel_capacity": vitals.get("fuel_capacity"),
        "power_output": vitals.get("power_output"),
        "power_load": vitals.get("power_load"),
        "max_speed": state.get("max_speed"),
        "solar_system_id": state.get("solar_system_id"),
        "temperature": temperature,
        "shell_vitality": shell_vitality,
    }


def main() -> None:
    parser = argparse.ArgumentParser(description="Power up ship and bring core modules online.")
    parser.add_argument("--character", default=None, help="Target character name")
    parser.add_argument("--program", default=None, help="Paired ARMY OF ONE program name")
    parser.add_argument("--max-wait", type=int, default=300, help="Max seconds to wait for network sync")
    parser.add_argument("--poll-interval", type=int, default=20, help="Seconds between retries")
    parser.add_argument("--include-headlights", action="store_true", help="Also online Headlight Controller and Headlights")
    args = parser.parse_args()

    try:
        summary = power_up(
            max_wait=args.max_wait,
            poll_interval=args.poll_interval,
            character=args.character,
            program=args.program,
            include_headlights=args.include_headlights,
        )
        print(json.dumps(summary, indent=2))
    except GameError as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()
