#!/usr/bin/env python3
"""Loop 1 (System Zero) thermal safety watchdog for EVE Frontier.

Continuously monitors `get_temperature()` and `get_shell_status()`.
Tracks the last confirmed cool-space position (`external < 200 K`).
If the ship overheats (`internal >= overheat_at - 15` or `heat` armed/grace >= 0.35):
  1. Immediately uses a `Thermal Salve` if in cargo and grace >= 0.55 or triggered.
  2. Stops mining (if active) and flies back to the last confirmed cool position
     until `external < 200 K`, printing alerts to stdout/log.
"""

from __future__ import annotations

import argparse
import sys
import time
from pathlib import Path

# Reuse pilot's aoo helper
PILOT_SCRIPTS = Path(__file__).resolve().parents[2] / "pilot" / "scripts"
sys.path.insert(0, str(PILOT_SCRIPTS))
import aoo  # noqa: E402


def find_salve_item_id(character: str | None, program: str | None) -> int | None:
    try:
        cargo = aoo.call("list_cargo", {}, character=character, program=program)
        for item in cargo.get("items", []):
            if str(item.get("type_name") or "").strip().lower() == "thermal salve":
                return int(item["item_id"])
    except Exception:
        pass
    return None


def main() -> int:
    parser = argparse.ArgumentParser(description="EVE Frontier thermal safety watchdog")
    parser.add_argument("--character", default=None, help="Character name")
    parser.add_argument("--program", default=None, help="Optional ARMY OF ONE program name")
    parser.add_argument("--interval", type=float, default=3.0, help="Poll interval in seconds")
    parser.add_argument("--warn-margin", type=float, default=20.0, help="Kelvin below overheat_at to warn")
    parser.add_argument("--grace-evac", type=float, default=0.35, help="Heat grace threshold to auto-evacuate")
    parser.add_argument("--grace-salve", type=float, default=0.55, help="Heat grace threshold to auto-use Thermal Salve")
    args = parser.parse_args()

    last_cool_pos: list[float] | None = None
    last_cool_system: int | None = None
    evacuating = False
    last_salve_at = 0.0

    print(f"[HEAT-WATCHDOG] Started for character={args.character or 'default'} interval={args.interval}s", flush=True)

    while True:
        try:
            temp = aoo.call("get_temperature", {}, character=args.character, program=args.program)
            shell = aoo.call("get_shell_status", {}, character=args.character, program=args.program)
            ship = aoo.call("get_ship_state", {}, character=args.character, program=args.program)

            ext = float(temp.get("external", 0.0))
            internal = float(temp.get("internal", 0.0))
            overheat_at = float(temp.get("overheat_at", 500.0))
            state = str(temp.get("state", "unknown"))
            sys_id = ship.get("solar_system_id")
            pos = ship.get("position")

            heat_eff = next((e for e in shell.get("effects", []) if e.get("key") == "heat"), {})
            armed = bool(heat_eff.get("armed", False))
            triggered = bool(heat_eff.get("triggered", False))
            immune = bool(heat_eff.get("immune", False))
            grace = float(heat_eff.get("grace", 0.0))
            vitality = shell.get("vitality")

            # Record safe cool anchor whenever external < 200 K and in space
            if ship.get("in_space") and not ship.get("berthed") and pos and ext < 200.0:
                last_cool_pos = list(pos)
                last_cool_system = sys_id
                if evacuating:
                    print(
                        f"[HEAT-WATCHDOG] SAFE COOL SPACE REACHED: ext={ext:.1f}K int={internal:.1f}K vit={vitality}. Stopping ship.",
                        flush=True,
                    )
                    try:
                        aoo.call("stop", {}, character=args.character, program=args.program)
                    except Exception:
                        pass
                    evacuating = False

            # Detect thermal danger
            danger = (
                (not immune)
                and (
                    triggered
                    or (armed and grace >= args.grace_evac)
                    or (internal >= overheat_at - args.warn_margin and ext >= overheat_at - args.warn_margin)
                )
            )

            if danger:
                print(
                    f"[HEAT-WATCHDOG] ALERT: ext={ext:.1f}K int={internal:.1f}K/{overheat_at:.0f}K "
                    f"state={state} armed={armed} grace={grace:.2f} trig={triggered} vit={vitality}",
                    flush=True,
                )

                # Emergency Thermal Salve if grace is high or triggered
                if (triggered or grace >= args.grace_salve) and (time.time() - last_salve_at > 45.0):
                    salve_id = find_salve_item_id(args.character, args.program)
                    if salve_id is not None:
                        try:
                            aoo.call("use_item", {"item_id": salve_id}, character=args.character, program=args.program)
                            last_salve_at = time.time()
                            print(f"[HEAT-WATCHDOG] Emergency Thermal Salve ({salve_id}) applied!", flush=True)
                        except Exception as e:
                            print(f"[HEAT-WATCHDOG] Thermal Salve failed: {e}", flush=True)

                # Evacuate back to last confirmed cool position in the same system
                if last_cool_pos and last_cool_system == sys_id and not evacuating:
                    print(
                        f"[HEAT-WATCHDOG] Evacuating to last cool position {last_cool_pos}!",
                        flush=True,
                    )
                    try:
                        aoo.call("open_view", {"view": "inflight"}, character=args.character, program=args.program)
                        aoo.call(
                            "fly_to",
                            {
                                "x": last_cool_pos[0],
                                "y": last_cool_pos[1],
                                "z": last_cool_pos[2],
                                "distance": 50.0,
                                "go_around": False,
                            },
                            character=args.character,
                            program=args.program,
                        )
                        evacuating = True
                    except Exception as e:
                        print(f"[HEAT-WATCHDOG] Evacuate fly_to failed: {e}", flush=True)

        except KeyboardInterrupt:
            print("[HEAT-WATCHDOG] Stopped.", flush=True)
            return 0
        except Exception as e:
            print(f"[HEAT-WATCHDOG] Poll error: {e}", flush=True)

        time.sleep(args.interval)


if __name__ == "__main__":
    raise SystemExit(main())
