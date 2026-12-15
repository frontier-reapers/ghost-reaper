#!/usr/bin/env python3
"""Loop 1 Solo Spawn Leap Booster manufacturer, fitter, and verification script.

Automates the Solo Spawn starter-kit booster bootstrap:
1. Checks existing fitted `Leap` and `Leap Booster` modules.
2. Refines `1 × Bloom` (`recipe_id: 22`) if conductive metal (`Nickel-iron`/etc.) < 1,032 kg.
3. Prints `1` run of `Conductor Winding` (`recipe_id: 66`) if < 14 units in cargo.
4. Prints `2` runs of `Booster` (`Leap Booster`, `recipe_id: 343`, `type_id: 98872`).
5. Identifies the propulsion section (holding `Leap` / `Propulsion Engine` / `Thruster`s),
   mounts both boosters on `facing: "y-"` spots of that section, and onlines both.
"""

from __future__ import annotations

import argparse
import json
import sys
import time
from pathlib import Path
from typing import Any

REPO_ROOT = Path(__file__).resolve().parents[4]
PILOT_SCRIPTS = REPO_ROOT / ".agents" / "skills" / "pilot" / "scripts"
sys.path.insert(0, str(PILOT_SCRIPTS))

from aoo import GameError, call  # noqa: E402

TYPE_LEAP_BOOSTER = 98872
TYPE_CONDUCTOR_WINDING = 98211
TYPE_STRUCTURAL_PLATE = 98214
TYPE_BLOOM = 97947
CONDUCTIVE_METAL_TYPES = {"nickel-iron", "copper", "platinoids", "schreibersite", "tetrataenite"}


def _c(
    cmd: str,
    args: dict[str, Any] | None = None,
    *,
    character: str | None,
    program: str | None,
    server: str | None = None,
    cli: str | None = None,
) -> dict[str, Any]:
    return call(cmd, args or {}, character=character, program=program, server=server, cli=cli, timeout=25.0)


def _log(msg: str) -> None:
    print(f"[boosters] {msg}", file=sys.stderr, flush=True)


def _find_propulsion_section(modules: list[dict[str, Any]]) -> Any:
    for pref in ("leap", "propulsion engine", "thruster"):
        for m in modules:
            tname = str(m.get("type_name") or "").lower()
            if pref in tname and "booster" not in tname:
                sec_id = (m.get("placement") or {}).get("section_id")
                if sec_id is not None:
                    return sec_id
    return None


def _drain_existing_jobs(
    module_ids: list[Any],
    *,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
) -> None:
    """Collect any already-ready jobs (or wait briefly for active jobs) on target industry modules."""
    wanted = {str(mid) for mid in module_ids if mid is not None}
    if not wanted:
        return
    deadline = time.time() + 120.0
    while time.time() < deadline:
        ind = _c("list_industry", character=character, program=program, server=server, cli=cli)
        pending_active = False
        for mod in ind.get("modules", []):
            mid = mod.get("module_id")
            if str(mid) not in wanted:
                continue
            job = mod.get("job")
            if not job:
                continue
            state = str(job.get("state") or "").lower()
            recipe = job.get("recipe") or job.get("recipe_id") or "job"
            if state == "ready":
                _c("collect_output", {"module_id": mid}, character=character, program=program, server=server, cli=cli)
                _log(f"Collected pre-existing ready job ({recipe}) on module {mid}")
            elif state in ("active", "running", "in_progress"):
                pending_active = True
        if not pending_active:
            return
        time.sleep(1.0)


def _run_industry_job(
    module_id: Any,
    recipe_id: int,
    runs: int,
    label: str,
    *,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
) -> dict[str, Any]:
    _log(f"Starting {label} (recipe={recipe_id}, runs={runs}) on module {module_id}")
    _c(
        "start_job",
        {"module_id": module_id, "recipe_id": recipe_id, "runs": runs},
        character=character,
        program=program,
        server=server,
        cli=cli,
    )
    deadline = time.time() + 120.0
    while time.time() < deadline:
        ind = _c("list_industry", character=character, program=program, server=server, cli=cli)
        mod = next((m for m in ind.get("modules", []) if str(m.get("module_id")) == str(module_id)), {})
        job = mod.get("job") or {}
        if job.get("state") == "ready":
            col = _c("collect_output", {"module_id": module_id}, character=character, program=program, server=server, cli=cli)
            _log(f"Collected {label}")
            return col
        time.sleep(1.0)
    raise GameError(f"Timed out waiting for {label} (recipe={recipe_id})")


def _find_y_minus_spots(
    item_id: Any,
    section_id: Any,
    *,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
) -> list[dict[str, Any]]:
    y_spots: list[dict[str, Any]] = []
    offset = 0
    while True:
        args: dict[str, Any] = {"item_id": item_id, "offset": offset}
        if section_id is not None:
            args["section_id"] = section_id
        resp = _c("list_exterior_spots", args, character=character, program=program, server=server, cli=cli)
        spots = resp.get("spots") or resp.get("anchors") or []
        total = int(resp.get("count") or len(spots))
        for s in spots:
            if s.get("facing") == "y-":
                y_spots.append(s)
        if not spots or len(spots) < 60 or offset + len(spots) >= total:
            break
        offset += len(spots)
    return y_spots


def bootstrap_boosters(
    *,
    character: str | None = None,
    program: str | None = None,
    server: str | None = None,
    cli: str | None = None,
    target_count: int = 2,
) -> tuple[int, dict[str, Any]]:
    mods = _c("list_modules", character=character, program=program, server=server, cli=cli).get("modules", [])
    prop_section_id = _find_propulsion_section(mods)
    existing_boosters = [m for m in mods if "leap booster" in str(m.get("type_name") or "").lower()]
    leap_mod = next((m for m in mods if str(m.get("type_name") or "").strip().lower() == "leap"), None)

    if leap_mod and not leap_mod.get("online"):
        _c("set_module_online", {"module_id": leap_mod["module_id"], "online": True}, character=character, program=program, server=server, cli=cli)

    # Check if we already have enough boosters fitted and online on propulsion section
    needed_to_fit = max(0, target_count - len(existing_boosters))
    printer = next((m for m in mods if "emergency printer" in str(m.get("type_name") or "").lower()), None)
    processor = next((m for m in mods if "emergency processor" in str(m.get("type_name") or "").lower()), None)

    if needed_to_fit > 0:
        _drain_existing_jobs(
            [
                printer["module_id"] if printer else None,
                processor["module_id"] if processor else None,
            ],
            character=character,
            program=program,
            server=server,
            cli=cli,
        )
        cargo_items = _c("list_cargo", character=character, program=program, server=server, cli=cli).get("items", [])
        in_cargo_boosters = sum(
            int(it.get("quantity") or 0)
            for it in cargo_items
            if it.get("type_id") == TYPE_LEAP_BOOSTER or str(it.get("type_name") or "").lower() == "leap booster"
        )
        to_print = max(0, needed_to_fit - in_cargo_boosters)

        if to_print > 0:
            if not printer:
                return 2, {"status": "no_printer", "abort_reason": "No Emergency Printer fitted"}
            if not printer.get("online"):
                _c("set_module_online", {"module_id": printer["module_id"], "online": True}, character=character, program=program, server=server, cli=cli)

            windings = sum(
                int(it.get("quantity") or 0)
                for it in cargo_items
                if it.get("type_id") == TYPE_CONDUCTOR_WINDING or str(it.get("type_name") or "").lower() == "conductor winding"
            )
            windings_needed = to_print * 7
            if windings < windings_needed:
                metal_kg = sum(
                    float(it.get("quantity") or 0.0)
                    for it in cargo_items
                    if str(it.get("type_name") or "").lower() in CONDUCTIVE_METAL_TYPES
                )
                if metal_kg < 1032.0:
                    blooms = sum(
                        int(it.get("quantity") or 0)
                        for it in cargo_items
                        if it.get("type_id") == TYPE_BLOOM or str(it.get("type_name") or "").lower() == "bloom"
                    )
                    if blooms < 1 or not processor:
                        return 2, {
                            "status": "missing_inputs",
                            "abort_reason": f"Need >=1 Bloom or >=1032 kg conductive metal (have blooms={blooms}, metal_kg={metal_kg:.1f})",
                        }
                    if not processor.get("online"):
                        _c("set_module_online", {"module_id": processor["module_id"], "online": True}, character=character, program=program, server=server, cli=cli)
                    _run_industry_job(processor["module_id"], 22, 1, "Bloom refine", character=character, program=program, server=server, cli=cli)

                _run_industry_job(printer["module_id"], 66, 1, "Conductor Winding", character=character, program=program, server=server, cli=cli)

            _run_industry_job(printer["module_id"], 343, to_print, "Leap Booster", character=character, program=program, server=server, cli=cli)

        # Install onto facing="y-" on the propulsion section
        for idx in range(needed_to_fit):
            cargo_items = _c("list_cargo", character=character, program=program, server=server, cli=cli).get("items", [])
            booster_item = next(
                (it for it in cargo_items if it.get("type_id") == TYPE_LEAP_BOOSTER or str(it.get("type_name") or "").lower() == "leap booster"),
                None,
            )
            if not booster_item:
                return 1, {"status": "missing_crafted_booster", "abort_reason": "Crafted Leap Booster not found in cargo"}

            y_spots = _find_y_minus_spots(
                booster_item["item_id"],
                prop_section_id,
                character=character,
                program=program,
                server=server,
                cli=cli,
            )
            if not y_spots and prop_section_id is not None:
                y_spots = _find_y_minus_spots(
                    booster_item["item_id"],
                    None,
                    character=character,
                    program=program,
                    server=server,
                    cli=cli,
                )
            if not y_spots:
                return 2, {"status": "no_y_minus_spots", "abort_reason": "No facing='y-' exterior spots available"}

            spot = y_spots[0]
            before_n = len([m for m in _c("list_modules", character=character, program=program, server=server, cli=cli).get("modules", []) if "leap booster" in str(m.get("type_name") or "").lower()])
            _log(f"Installing Leap Booster #{idx + 1} onto section={spot['section_id']} facing=y- ({spot['x']},{spot['y']},lvl={spot['level']})")
            _c(
                "install_exterior_module",
                {
                    "item_id": booster_item["item_id"],
                    "section_id": spot["section_id"],
                    "x": spot["x"],
                    "y": spot["y"],
                    "level": spot["level"],
                    "facing": spot["facing"],
                    "quarter_turns": spot.get("quarter_turns", 0),
                },
                character=character,
                program=program,
                server=server,
                cli=cli,
            )
            for _ in range(30):
                cur_mods = _c("list_modules", character=character, program=program, server=server, cli=cli).get("modules", [])
                cur_n = len([m for m in cur_mods if "leap booster" in str(m.get("type_name") or "").lower()])
                if cur_n > before_n:
                    break
                time.sleep(1.0)

    # Ensure all fitted Leap Boosters are online (if any landed offline on a wrong section, relocate to prop_section_id)
    mods_after = _c("list_modules", character=character, program=program, server=server, cli=cli).get("modules", [])
    boosters = [m for m in mods_after if "leap booster" in str(m.get("type_name") or "").lower()]
    for b in boosters:
        if not b.get("online"):
            _c("set_module_online", {"module_id": b["module_id"], "online": True}, character=character, program=program, server=server, cli=cli)
            time.sleep(1.0)

    mods_final = _c("list_modules", character=character, program=program, server=server, cli=cli).get("modules", [])
    final_boosters = [
        {
            "module_id": m.get("module_id"),
            "online": m.get("online"),
            "placement": m.get("placement"),
        }
        for m in mods_final
        if "leap booster" in str(m.get("type_name") or "").lower()
    ]
    all_ready = len(final_boosters) >= target_count and all(b.get("online") for b in final_boosters)
    return (0 if all_ready else 1), {
        "status": "ready" if all_ready else "booster_offline",
        "propulsion_section_id": prop_section_id,
        "leap_boosters": final_boosters,
    }


def main() -> int:
    parser = argparse.ArgumentParser(description="Loop 1 Solo Spawn Leap Booster manufacture & fit script.")
    parser.add_argument("--character", default=None, help="Character name")
    parser.add_argument("--program", default=None, help="Paired Ghost Protocol / ARMY OF ONE program name")
    parser.add_argument("--server", default=None, help="EVE Frontier server (stillness|liminality)")
    parser.add_argument("--cli", default=None, help="Explicit CLI binary path")
    parser.add_argument("--count", type=int, default=2, help="Target number of online aft Leap Boosters")
    args = parser.parse_args()

    try:
        code, res = bootstrap_boosters(
            character=args.character,
            program=args.program,
            server=args.server,
            cli=args.cli,
            target_count=max(1, args.count),
        )
        print(json.dumps(res, indent=2))
        return code
    except GameError as exc:
        print(json.dumps({"status": "error", "error": str(exc)}, indent=2))
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
