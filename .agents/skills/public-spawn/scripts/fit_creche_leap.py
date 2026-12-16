#!/usr/bin/env python3
"""Loop 1 Crèche Public-Spawn Leap, Booster, and Thruster alignment fitter.

Automates post-merge `install_leap_drive` fitting after merging the companion
`Exclave Mobility Extension 01` section inside `Creche 01`:
1. Detects the propulsion section and its ship-aft exterior facing (`"down"`
   when joined via its `up` connector `:2` to Root `y-` `:6`; `"y-"` when
   joined upright to Root `down` `:5`).
2. Fits `Leap` (`95319`) into an interior spot on the propulsion section.
3. Relocates any offline `Thruster` (`95326`) on a non-aft facing to ship-aft
   so sublight speed increases from `45.0 m/s` to `77.7 m/s`.
4. Fits `2 × Leap Booster` (`98872`) onto ship-aft spots (paging
   `list_exterior_spots` across offsets) and verifies all propulsion modules
   stay `online: true` after server commit.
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

TYPE_LEAP = 95319
TYPE_LEAP_BOOSTER = 98872
TYPE_THRUSTER = 95326
TYPE_PROPULSION_ENGINE = 95320
TYPE_HEADLIGHT = 98614
TYPE_HEADLIGHT_CONTROLLER = 98613
TYPE_MOBILITY_EXTENSION = 98830


def _log(msg: str) -> None:
    print(f"[creche_leap] {msg}", file=sys.stderr, flush=True)


def _c(
    cmd: str,
    args: dict[str, Any] | None = None,
    *,
    character: str | None = None,
    program: str | None = None,
    server: str | None = None,
    cli: str | None = None,
) -> dict[str, Any]:
    return call(cmd, args or {}, character=character, program=program, server=server, cli=cli, timeout=25.0)


def _find_propulsion_section(
    sections: list[dict[str, Any]],
    modules: list[dict[str, Any]],
    override_id: int | None = None,
) -> dict[str, Any] | None:
    if override_id is not None:
        return next((s for s in sections if int(s.get("section_id") or 0) == override_id), None)
    for m in modules:
        if m.get("type_id") in (TYPE_LEAP, TYPE_PROPULSION_ENGINE, TYPE_THRUSTER):
            sec_id = (m.get("placement") or {}).get("section_id")
            if sec_id is not None:
                found = next((s for s in sections if s.get("section_id") == sec_id), None)
                if found:
                    return found
    ext = next((s for s in sections if s.get("type_id") == TYPE_MOBILITY_EXTENSION), None)
    if ext:
        return ext
    return sections[0] if sections else None


def _infer_aft_facing(
    prop_section: dict[str, Any],
    modules: list[dict[str, Any]],
    override_facing: str | None = None,
) -> str:
    if override_facing:
        return override_facing
    if prop_section.get("root"):
        return "y-"
    for joint in prop_section.get("joints") or []:
        conn = joint.get("connector")
        their = joint.get("their_connector")
        # Exclave Mobility Extension 01 connector 2 (local up) attached to Root connector 6 (y-)
        # rotates the extension 90 deg so local "down" faces ship-aft.
        if conn == 2 and their == 6:
            return "down"
        if conn == 2 and their == 5:
            return "y-"
    for m in modules:
        if m.get("type_id") in (TYPE_LEAP_BOOSTER, TYPE_THRUSTER) and m.get("online"):
            facing = (m.get("placement") or {}).get("facing")
            if facing:
                return str(facing)
    return "y-"


def _occupied_exterior_keys(modules: list[dict[str, Any]]) -> set[tuple[Any, Any, Any, Any, Any]]:
    keys: set[tuple[Any, Any, Any, Any, Any]] = set()
    for m in modules:
        p = m.get("placement") or {}
        if "facing" in p:
            keys.add((p.get("section_id"), p.get("facing"), p.get("level"), p.get("x"), p.get("y")))
    return keys


def _find_exterior_spots(
    item_id: Any,
    section_id: Any,
    facing: str,
    occupied: set[tuple[Any, Any, Any, Any, Any]],
    *,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
) -> list[dict[str, Any]]:
    matches: list[dict[str, Any]] = []
    seen_coords: set[tuple[Any, Any, Any, Any, Any]] = set()
    offset = 0
    while offset <= 600:
        resp = _c(
            "list_exterior_spots",
            {"item_id": item_id, "section_id": section_id, "offset": offset},
            character=character,
            program=program,
            server=server,
            cli=cli,
        )
        spots = resp.get("spots") or resp.get("anchors") or []
        for s in spots:
            key = (s.get("section_id"), s.get("facing"), s.get("level"), s.get("x"), s.get("y"))
            if s.get("section_id") == section_id and s.get("facing") == facing:
                if key not in occupied and key not in seen_coords:
                    seen_coords.add(key)
                    matches.append(s)
        if not spots or len(spots) < 60:
            break
        offset += len(spots)
    return matches


def _wait_module_count(
    type_id: int,
    expected_min: int,
    *,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
    timeout: float = 15.0,
) -> list[dict[str, Any]]:
    deadline = time.time() + timeout
    while time.time() < deadline:
        mods = _c("list_modules", character=character, program=program, server=server, cli=cli).get("modules", [])
        if sum(1 for m in mods if m.get("type_id") == type_id) >= expected_min:
            return mods
        time.sleep(1.0)
    return _c("list_modules", character=character, program=program, server=server, cli=cli).get("modules", [])


def _wait_exterior_install(
    type_id: int,
    before_ids: set[Any],
    item_id: Any,
    prev_qty: int,
    *,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
    timeout: float = 15.0,
) -> list[dict[str, Any]]:
    """Wait until a newly installed module appears in list_modules and cargo reflects consumption."""
    deadline = time.time() + timeout
    last_mods: list[dict[str, Any]] = []
    while time.time() < deadline:
        last_mods = _c("list_modules", character=character, program=program, server=server, cli=cli).get("modules", [])
        mod_added = any(m.get("type_id") == type_id and m.get("module_id") not in before_ids for m in last_mods)
        if mod_added:
            cargo = _c("list_cargo", character=character, program=program, server=server, cli=cli).get("items", [])
            matching = [it for it in cargo if str(it.get("item_id")) == str(item_id)]
            cur_qty = sum(int(it.get("quantity") or 0) for it in matching)
            if cur_qty < prev_qty or not matching:
                return last_mods
        time.sleep(0.8)
    return last_mods or _c("list_modules", character=character, program=program, server=server, cli=cli).get("modules", [])


def _relocate_exterior_module(
    mod: dict[str, Any],
    target_section_id: Any,
    target_facing: str,
    *,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
) -> tuple[dict[str, Any] | None, list[dict[str, Any]], str | None]:
    """Uninstall an exterior module, reinstall on (target_section_id, target_facing), and online it."""
    mod_id = mod["module_id"]
    type_id = int(mod["type_id"])
    _c("uninstall_module", {"module_id": mod_id}, character=character, program=program, server=server, cli=cli)
    _wait_module_removed(mod_id, character=character, program=program, server=server, cli=cli)
    modules = _c("list_modules", character=character, program=program, server=server, cli=cli).get("modules", [])
    cargo_now = _c("list_cargo", character=character, program=program, server=server, cli=cli).get("items", [])
    in_cargo = [it for it in cargo_now if str(it.get("item_id")) == str(mod_id)] or [
        it for it in cargo_now if it.get("type_id") == type_id
    ]
    if not in_cargo:
        return None, modules, "uninstalled module not found in cargo"
    cargo_item = in_cargo[0]
    cid = cargo_item["item_id"]
    prev_qty = int(cargo_item.get("quantity") or 1)
    occupied = _occupied_exterior_keys(modules)
    cands = _find_exterior_spots(
        cid,
        target_section_id,
        target_facing,
        occupied,
        character=character,
        program=program,
        server=server,
        cli=cli,
    )
    if not cands:
        return None, modules, f"no free {target_facing} spot on section {target_section_id}"
    sp = cands[0]
    before_ids = {m.get("module_id") for m in modules}
    _c(
        "install_exterior_module",
        {
            "item_id": cid,
            "section_id": sp["section_id"],
            "x": sp["x"],
            "y": sp["y"],
            "level": sp["level"],
            "facing": sp["facing"],
            "quarter_turns": sp.get("quarter_turns", 0),
        },
        character=character,
        program=program,
        server=server,
        cli=cli,
    )
    modules = _wait_exterior_install(
        type_id,
        before_ids,
        cid,
        prev_qty,
        character=character,
        program=program,
        server=server,
        cli=cli,
    )
    new_mod = next((m for m in modules if m.get("type_id") == type_id and m.get("module_id") not in before_ids), None)
    if new_mod is None:
        new_mod = next((m for m in modules if str(m.get("module_id")) == str(cid)), None)
    if new_mod is not None:
        try:
            _c(
                "set_module_online",
                {"module_id": new_mod["module_id"], "online": True},
                character=character,
                program=program,
                server=server,
                cli=cli,
            )
        except GameError as exc:
            _log(f"Could not online relocated {new_mod.get('type_name')} ({new_mod.get('module_id')}): {exc}")
        time.sleep(1.0)
        modules = _c("list_modules", character=character, program=program, server=server, cli=cli).get("modules", [])
        new_mod = next((m for m in modules if str(m.get("module_id")) == str(new_mod["module_id"])), new_mod)
    return new_mod, modules, None


def _wait_module_removed(
    module_id: Any,
    *,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
    timeout: float = 12.0,
) -> None:
    deadline = time.time() + timeout
    while time.time() < deadline:
        mods = _c("list_modules", character=character, program=program, server=server, cli=cli).get("modules", [])
        if not any(str(m.get("module_id")) == str(module_id) for m in mods):
            return
        time.sleep(0.8)


def fit_creche_leap(
    *,
    character: str | None = None,
    program: str | None = None,
    server: str | None = None,
    cli: str | None = None,
    section_id: int | None = None,
    aft_facing: str | None = None,
    fix_thrusters: bool = True,
    target_boosters: int = 2,
    dry_run: bool = False,
) -> tuple[int, dict[str, Any]]:
    sections_resp = _c("list_sections", character=character, program=program, server=server, cli=cli)
    sections = sections_resp.get("sections", [])
    modules = _c("list_modules", character=character, program=program, server=server, cli=cli).get("modules", [])
    cargo_items = _c("list_cargo", character=character, program=program, server=server, cli=cli).get("items", [])
    vitals = _c("get_vitals", character=character, program=program, server=server, cli=cli)
    ship_state = _c("get_ship_state", character=character, program=program, server=server, cli=cli)

    prop_sec = _find_propulsion_section(sections, modules, section_id)
    if not prop_sec:
        return 2, {"status": "no_propulsion_section", "abort_reason": "No ship sections found"}
    prop_sec_id = prop_sec["section_id"]
    chosen_facing = _infer_aft_facing(prop_sec, modules, aft_facing)

    existing_leap = [m for m in modules if m.get("type_id") == TYPE_LEAP]
    existing_boosters = [m for m in modules if m.get("type_id") == TYPE_LEAP_BOOSTER]
    misaligned_thrusters = [
        m
        for m in modules
        if m.get("type_id") == TYPE_THRUSTER
        and not m.get("online")
        and (m.get("placement") or {}).get("facing") != chosen_facing
    ]
    cargo_leap = [it for it in cargo_items if it.get("type_id") == TYPE_LEAP]
    cargo_boosters = [it for it in cargo_items if it.get("type_id") == TYPE_LEAP_BOOSTER]

    plan = {
        "propulsion_section_id": prop_sec_id,
        "propulsion_section_type": prop_sec.get("type_name"),
        "aft_facing": chosen_facing,
        "fit_leap_from_cargo": bool(not existing_leap and cargo_leap),
        "relocate_thrusters": [m["module_id"] for m in misaligned_thrusters] if fix_thrusters else [],
        "fit_boosters_count": max(0, target_boosters - len(existing_boosters)),
        "cargo_boosters_available": sum(int(it.get("quantity") or 0) for it in cargo_boosters),
        "power_load": vitals.get("power_load"),
        "power_output": vitals.get("power_output"),
        "max_speed": ship_state.get("max_speed"),
    }
    if dry_run:
        return 0, {"status": "dry_run", **plan}

    actions: list[str] = []

    # Free optional headlight power if power headroom is tight (< 0.05 MW)
    headroom = float(vitals.get("power_output") or 0.0) - float(vitals.get("power_load") or 0.0)
    if headroom < 0.05:
        for m in modules:
            if m.get("type_id") in (TYPE_HEADLIGHT_CONTROLLER, TYPE_HEADLIGHT) and m.get("online"):
                try:
                    _c(
                        "set_module_online",
                        {"module_id": m["module_id"], "online": False},
                        character=character,
                        program=program,
                        server=server,
                        cli=cli,
                    )
                    actions.append(f"offlined:{m['type_name']}:{m['module_id']}")
                except GameError:
                    pass

    # 1. Fit Leap internally if in cargo and not yet fitted
    if not existing_leap and cargo_leap:
        leap_item_id = cargo_leap[0]["item_id"]
        spots_resp = _c("list_fit_spots", {"item_id": leap_item_id}, character=character, program=program, server=server, cli=cli)
        spots = spots_resp.get("spots", [])
        pref = [s for s in spots if s.get("section_id") == prop_sec_id] or spots
        if not pref:
            return 2, {"status": "no_leap_fit_spot", "abort_reason": "No interior fit spot for Leap"}
        s = pref[0]
        _c(
            "install_module",
            {
                "item_id": leap_item_id,
                "section_id": s["section_id"],
                "level": s.get("level", 0),
                "x": s["x"],
                "y": s["y"],
                "rotation": s.get("rotation", 0),
                "tip_x": s.get("tip_x", 0),
                "tip_y": s.get("tip_y", 0),
            },
            character=character,
            program=program,
            server=server,
            cli=cli,
        )
        modules = _wait_module_count(TYPE_LEAP, 1, character=character, program=program, server=server, cli=cli)
        actions.append(f"installed_leap:{leap_item_id}")

    # 2. Relocate misaligned offline Thrusters onto ship-aft facing
    if fix_thrusters and misaligned_thrusters:
        for tm in misaligned_thrusters:
            new_mod, modules, err = _relocate_exterior_module(
                tm,
                prop_sec_id,
                chosen_facing,
                character=character,
                program=program,
                server=server,
                cli=cli,
            )
            if err:
                if "no free" in err:
                    return 2, {"status": "no_thruster_aft_spot", "abort_reason": f"No free {chosen_facing} spot for Thruster"}
                break
            if new_mod is not None:
                actions.append(f"relocated_thruster:{new_mod['module_id']}->{chosen_facing}")

    # 3. Fit missing Leap Boosters on ship-aft facing
    existing_boosters = [m for m in modules if m.get("type_id") == TYPE_LEAP_BOOSTER]
    to_fit = max(0, target_boosters - len(existing_boosters))
    used_single_booster_ids: set[Any] = set()
    for _ in range(to_fit):
        cargo_now = _c("list_cargo", character=character, program=program, server=server, cli=cli).get("items", [])
        b_cargo = [
            it
            for it in cargo_now
            if it.get("type_id") == TYPE_LEAP_BOOSTER
            and int(it.get("quantity") or 1) > 0
            and it.get("item_id") not in used_single_booster_ids
        ]
        if not b_cargo:
            break
        bid = b_cargo[0]["item_id"]
        prev_qty = int(b_cargo[0].get("quantity") or 1)
        occupied = _occupied_exterior_keys(modules)
        cands = _find_exterior_spots(
            bid,
            prop_sec_id,
            chosen_facing,
            occupied,
            character=character,
            program=program,
            server=server,
            cli=cli,
        )
        if not cands:
            return 2, {"status": "no_booster_aft_spot", "abort_reason": f"No free {chosen_facing} spot for Leap Booster"}
        sp = cands[0]
        before_ids = {m.get("module_id") for m in modules}
        _c(
            "install_exterior_module",
            {
                "item_id": bid,
                "section_id": sp["section_id"],
                "x": sp["x"],
                "y": sp["y"],
                "level": sp["level"],
                "facing": sp["facing"],
                "quarter_turns": sp.get("quarter_turns", 0),
            },
            character=character,
            program=program,
            server=server,
            cli=cli,
        )
        if prev_qty <= 1:
            used_single_booster_ids.add(bid)
        modules = _wait_exterior_install(
            TYPE_LEAP_BOOSTER,
            before_ids,
            bid,
            prev_qty,
            character=character,
            program=program,
            server=server,
            cli=cli,
        )
        actions.append(f"installed_booster:{bid}->{chosen_facing}")

    # 4. Online Propulsion Engine, Leap, Boosters, and Thrusters
    for m in modules:
        if m.get("type_id") in (TYPE_PROPULSION_ENGINE, TYPE_LEAP, TYPE_LEAP_BOOSTER, TYPE_THRUSTER) and not m.get("online"):
            try:
                _c(
                    "set_module_online",
                    {"module_id": m["module_id"], "online": True},
                    character=character,
                    program=program,
                    server=server,
                    cli=cli,
                )
                actions.append(f"onlined:{m['type_name']}:{m['module_id']}")
            except GameError as exc:
                _log(f"Could not online {m['type_name']} ({m['module_id']}): {exc}")

    time.sleep(1.5)
    final_mods_resp = _c("list_modules", character=character, program=program, server=server, cli=cli)
    final_mods = final_mods_resp.get("modules", [])
    final_vitals = _c("get_vitals", character=character, program=program, server=server, cli=cli)

    # 5. Rotated-merge facing fallback: if propulsion modules on chosen_facing refused to stay online
    # despite available power headroom, probe candidate facings (and root y-) with one module.
    probe_types = (TYPE_LEAP_BOOSTER, TYPE_THRUSTER) if fix_thrusters else (TYPE_LEAP_BOOSTER,)
    offline_on_prop = [
        m
        for m in final_mods
        if m.get("type_id") in probe_types
        and not m.get("online")
        and (m.get("placement") or {}).get("section_id") == prop_sec_id
    ]
    power_headroom = float(final_vitals.get("power_output") or 0.0) - float(final_vitals.get("power_load") or 0.0)
    if (
        aft_facing is None
        and offline_on_prop
        and final_mods_resp.get("ship_powered") is not False
        and power_headroom >= 0.01
    ):
        root_sec = next((s for s in sections if s.get("root")), None)
        candidates: list[tuple[Any, str]] = [
            (prop_sec_id, f)
            for f in ("x-", "y-", "down", "x+", "y+", "up")
            if f != chosen_facing
        ]
        if root_sec and root_sec.get("section_id") != prop_sec_id:
            candidates.append((root_sec["section_id"], "y-"))

        probe_mod = offline_on_prop[0]
        verified_target: tuple[Any, str] | None = None
        for cand_sec, cand_facing in candidates:
            relocated, final_mods, err = _relocate_exterior_module(
                probe_mod,
                cand_sec,
                cand_facing,
                character=character,
                program=program,
                server=server,
                cli=cli,
            )
            if err or relocated is None:
                continue
            probe_mod = relocated
            actions.append(f"probed_facing:{probe_mod['module_id']}->{cand_sec}:{cand_facing}:online={bool(probe_mod.get('online'))}")
            if probe_mod.get("online"):
                verified_target = (cand_sec, cand_facing)
                break

        if verified_target is not None:
            prop_sec_id, chosen_facing = verified_target
            remaining_offline = [
                m
                for m in final_mods
                if m.get("type_id") in probe_types
                and not m.get("online")
                and str(m.get("module_id")) != str(probe_mod.get("module_id"))
            ]
            for rem in remaining_offline:
                relocated, final_mods, err = _relocate_exterior_module(
                    rem,
                    prop_sec_id,
                    chosen_facing,
                    character=character,
                    program=program,
                    server=server,
                    cli=cli,
                )
                if not err and relocated is not None:
                    actions.append(f"relocated_aft:{relocated['module_id']}->{prop_sec_id}:{chosen_facing}")

        final_mods = _c("list_modules", character=character, program=program, server=server, cli=cli).get("modules", [])
        final_vitals = _c("get_vitals", character=character, program=program, server=server, cli=cli)

    final_state = _c("get_ship_state", character=character, program=program, server=server, cli=cli)

    leap_online = any(m.get("type_id") == TYPE_LEAP and m.get("online") for m in final_mods)
    boosters_online = sum(1 for m in final_mods if m.get("type_id") == TYPE_LEAP_BOOSTER and m.get("online"))
    thrusters_online = sum(1 for m in final_mods if m.get("type_id") == TYPE_THRUSTER and m.get("online"))

    ok = leap_online and boosters_online >= target_boosters
    return (0 if ok else 1), {
        "status": "ready" if ok else "incomplete_propulsion",
        "propulsion_section_id": prop_sec_id,
        "aft_facing": chosen_facing,
        "leap_online": leap_online,
        "boosters_online": boosters_online,
        "thrusters_online": thrusters_online,
        "max_speed": final_state.get("max_speed"),
        "power_load": final_vitals.get("power_load"),
        "power_output": final_vitals.get("power_output"),
        "actions": actions,
    }


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Fit and online Crèche Leap, Leap Boosters, and Thrusters on ship-aft spots.")
    parser.add_argument("--character", default=None, help="Character name")
    parser.add_argument("--program", default=None, help="AOO program name")
    parser.add_argument("--server", default=None, help="Server name (stillness/liminality)")
    parser.add_argument("--cli", default=None, help="Path to ghostprotocol/armyofone CLI")
    parser.add_argument("--section-id", type=int, default=None, help="Override propulsion section_id")
    parser.add_argument("--aft-facing", default=None, choices=["x+", "x-", "y+", "y-", "up", "down"], help="Override ship-aft facing")
    parser.add_argument("--no-fix-thrusters", action="store_true", help="Do not relocate offline misaligned Thrusters")
    parser.add_argument("--target-boosters", type=int, default=2, help="Target online Leap Boosters (default: 2)")
    parser.add_argument("--dry-run", action="store_true", help="Inspect section joint and print plan without mutating")
    args = parser.parse_args(argv)

    code, out = fit_creche_leap(
        character=args.character,
        program=args.program,
        server=args.server,
        cli=args.cli,
        section_id=args.section_id,
        aft_facing=args.aft_facing,
        fix_thrusters=not args.no_fix_thrusters,
        target_boosters=args.target_boosters,
        dry_run=args.dry_run,
    )
    print(json.dumps(out, indent=2))
    return code


if __name__ == "__main__":
    raise SystemExit(main())
