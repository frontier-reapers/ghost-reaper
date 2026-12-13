#!/usr/bin/env python3
"""Loop 1 (System Zero) bounded combat defense & unarmed evasion reflex for EVE Frontier.

Invoked automatically by Ghost Reaper's alert engine on Red/Black combat alerts
(while the LLM agent process is paused), or manually by a pilot agent:
- Ensures `inflight` view, aborts any suppressing `cast_plot`, stops active mining.
- Inspects `list_modules()`, `get_vitals()`, `get_temperature()`, and `list_ships()`.
- If armed (online combat weapon excluding Cutting Laser) and thermally/structurally safe:
  engages nearest attacker/targeter using 10 Hz skill-shot `get_direction` + `aim_weapon`
  up to `--max-seconds` (default 20 s), honoring capacitor (`--cap-floor`) and hull bailout.
- If unarmed, overheated, hull <= `--bail-hull-pct`, or facing 2+ Armillas:
  steers directly away (`go_around=false`) and bursts `Leap` (clearance-checked) to break contact.
"""

from __future__ import annotations

import argparse
import json
import math
import sys
import time
from pathlib import Path
from typing import Any

PILOT_SCRIPTS = Path(__file__).resolve().parents[2] / "pilot" / "scripts"
sys.path.insert(0, str(PILOT_SCRIPTS))

from aoo import GameError, call  # noqa: E402

ZERO_INPUT: dict[str, float] = {
    "pitch": 0.0,
    "yaw": 0.0,
    "roll": 0.0,
    "horizontal_strafe": 0.0,
    "vertical_strafe": 0.0,
    "brake": 0.0,
}

COMBAT_WEAPON_KEYWORDS = (
    "needle",
    "railgun",
    "stuttergun",
    "turret",
    "autocannon",
    "cannon",
    "blaster",
    "beam",
)


def is_combat_weapon_name(type_name: str) -> bool:
    low = (type_name or "").strip().lower()
    if not low:
        return False
    if "cutting laser" in low or "mining" in low or "extractor" in low:
        return False
    return any(kw in low for kw in COMBAT_WEAPON_KEYWORDS)


def find_online_weapons(modules_payload: dict[str, Any]) -> list[dict[str, Any]]:
    """Return online, powered combat weapon modules from a `list_modules` response."""
    if not isinstance(modules_payload, dict):
        return []
    if modules_payload.get("ship_powered") is False:
        return []
    mods = modules_payload.get("modules") or []
    has_handling_room = any(
        bool(m.get("online")) and "handling room" in str(m.get("type_name") or "").lower()
        for m in mods
        if isinstance(m, dict)
    )
    weapons: list[dict[str, Any]] = []
    for m in mods:
        if not isinstance(m, dict) or not m.get("online"):
            continue
        tname = str(m.get("type_name") or "")
        if not is_combat_weapon_name(tname):
            continue
        qty = m.get("charge_quantity")
        if qty is not None and float(qty) <= 0 and not has_handling_room:
            continue
        weapons.append(m)
    return weapons


def find_online_leap(modules_payload: dict[str, Any]) -> dict[str, Any] | None:
    if not isinstance(modules_payload, dict) or modules_payload.get("ship_powered") is False:
        return None
    for m in modules_payload.get("modules") or []:
        if isinstance(m, dict) and m.get("online") and str(m.get("type_name") or "").strip().lower() == "leap":
            return m
    return None


def select_priority_hostile(ships: list[dict[str, Any]]) -> dict[str, Any] | None:
    """Choose highest-priority threat: attacking_me > targeting_me > closest hostile NPC."""
    attacking = [s for s in ships if s.get("attacking_me")]
    if attacking:
        return min(attacking, key=lambda s: float(s.get("distance") or 1e18))
    targeting = [s for s in ships if s.get("targeting_me")]
    if targeting:
        return min(targeting, key=lambda s: float(s.get("distance") or 1e18))
    other = [
        s
        for s in ships
        if (s.get("npc") or s.get("is_npc"))
        and "conservator drone miner" not in str(s.get("type_name") or "").lower()
        and "frail mycena" not in str(s.get("type_name") or "").lower()
        and float(s.get("distance") or 1e18) < 35000.0
    ]
    if other:
        return min(other, key=lambda s: float(s.get("distance") or 1e18))
    return None


def choose_defend_mode(
    requested_mode: str,
    *,
    weapons: list[dict[str, Any]],
    vitals: dict[str, Any],
    temperature: dict[str, Any],
    ships: list[dict[str, Any]],
    bail_hull_pct: float = 50.0,
) -> tuple[str, str]:
    """Determine whether to fight or evade based on fit, hull, heat, and threat pack."""
    if requested_mode in ("fight", "evade"):
        return requested_mode, f"forced:{requested_mode}"

    if not weapons:
        return "evade", "unarmed"

    hull_hp = float(vitals.get("hull_hp") or 0.0)
    hull_dmg = float(vitals.get("hull_damage") or 0.0)
    if hull_hp > 0.0:
        hull_pct = ((hull_hp - hull_dmg) / hull_hp) * 100.0
        if hull_pct <= bail_hull_pct:
            return "evade", f"hull_low({hull_pct:.0f}%)"

    overheat_at = float(temperature.get("overheat_at") or 500.0)
    internal = float(temperature.get("internal") or 0.0)
    if internal >= overheat_at:
        return "evade", f"overheated({internal:.0f}K>={overheat_at:.0f}K)"

    heavy_armillas = sum(
        1
        for s in ships
        if (s.get("attacking_me") or s.get("targeting_me"))
        and "armilla" in str(s.get("type_name") or "").lower()
    )
    if heavy_armillas >= 2:
        return "evade", f"pack_armilla({heavy_armillas})"

    return "fight", "armed_and_clear"


def _c(
    cmd: str,
    args: dict[str, Any] | None = None,
    *,
    character: str | None,
    program: str | None,
    cli: str | None,
    timeout: float = 12.0,
) -> dict[str, Any]:
    return call(cmd, args or {}, character=character, program=program, cli=cli, timeout=timeout)


def _prepare_ship(*, character: str | None, program: str | None, cli: str | None, mods: dict[str, Any]) -> list[str]:
    notes: list[str] = []
    try:
        _c("open_view", {"view": "inflight"}, character=character, program=program, cli=cli)
    except GameError:
        pass
    try:
        cast_st = _c("get_cast_status", character=character, program=program, cli=cli)
        if cast_st.get("plotted"):
            _c("cast_abort", character=character, program=program, cli=cli)
            notes.append("aborted active cast_plot")
    except GameError:
        pass
    for m in mods.get("modules") or []:
        if m.get("active") and "cutting laser" in str(m.get("type_name") or "").lower():
            try:
                _c("stop_mining", {"module_id": m["module_id"]}, character=character, program=program, cli=cli)
                notes.append("stopped active cutting laser")
            except GameError:
                pass
    return notes


def _run_fight(
    *,
    character: str | None,
    program: str | None,
    cli: str | None,
    weapon_id: str | int,
    max_seconds: float,
    cap_floor: float,
    bail_hull_pct: float,
) -> dict[str, Any]:
    deadline = time.monotonic() + max_seconds
    kills = 0
    firing = False
    target_id: str | None = None
    last_slow_poll = 0.0
    notes: list[str] = []
    outcome = "time_limit"

    try:
        while time.monotonic() < deadline:
            now = time.monotonic()
            if now - last_slow_poll >= 1.0 or target_id is None:
                last_slow_poll = now
                vitals = _c("get_vitals", character=character, program=program, cli=cli)
                hull_hp = float(vitals.get("hull_hp") or 0.0)
                hull_dmg = float(vitals.get("hull_damage") or 0.0)
                cap = float(vitals.get("capacitor") or 0.0)
                if hull_hp > 0 and ((hull_hp - hull_dmg) / hull_hp) * 100.0 <= bail_hull_pct:
                    outcome = "bailed_hull_low"
                    notes.append(f"hull dropped below {bail_hull_pct:.0f}% threshold")
                    break
                if firing and cap < cap_floor:
                    try:
                        _c("stop_weapon", {"module_id": weapon_id}, character=character, program=program, cli=cli)
                    except GameError:
                        pass
                    firing = False
                    notes.append(f"paused weapon at cap={cap:.1f} GJ (<{cap_floor:.0f} GJ)")
                    time.sleep(0.5)
                    continue

                ships = _c("list_ships", character=character, program=program, cli=cli).get("ships") or []
                prio = select_priority_hostile(ships)
                if prio is None:
                    outcome = "cleared"
                    break
                cand_id = str(prio.get("ball_id") or "")
                if cand_id != target_id:
                    target_id = cand_id
                    if firing:
                        try:
                            _c("stop_weapon", {"module_id": weapon_id}, character=character, program=program, cli=cli)
                        except GameError:
                            pass
                        firing = False

            if not target_id:
                time.sleep(0.2)
                continue

            try:
                dir_res = _c("get_direction", {"ball_id": target_id}, character=character, program=program, cli=cli)
            except GameError as exc:
                if "unknown_object" in str(exc).lower():
                    kills += 1
                    notes.append(f"destroyed target {target_id}")
                    target_id = None
                    firing = False
                    continue
                raise

            vec = dir_res.get("direction") or []
            if len(vec) != 3:
                time.sleep(0.1)
                continue
            dx, dy, dz = float(vec[0]), float(vec[1]), float(vec[2])

            if not firing:
                vitals = _c("get_vitals", character=character, program=program, cli=cli)
                if float(vitals.get("capacitor") or 0.0) < cap_floor:
                    time.sleep(0.4)
                    continue
                try:
                    _c(
                        "fire_weapon",
                        {"module_id": weapon_id, "x": dx, "y": dy, "z": dz},
                        character=character,
                        program=program,
                        cli=cli,
                    )
                    firing = True
                except GameError as exc:
                    if "cooldown" in str(exc).lower():
                        time.sleep(0.15)
                        continue
                    notes.append(f"fire_weapon failed: {exc}")
                    outcome = "weapon_error"
                    break
            else:
                try:
                    _c(
                        "aim_weapon",
                        {"module_id": weapon_id, "x": dx, "y": dy, "z": dz},
                        character=character,
                        program=program,
                        cli=cli,
                    )
                except GameError as exc:
                    if "not_firing" in str(exc).lower():
                        firing = False
                    elif "unknown_object" in str(exc).lower():
                        kills += 1
                        target_id = None
                        firing = False

            time.sleep(0.1)
    finally:
        if firing:
            try:
                _c("stop_weapon", {"module_id": weapon_id}, character=character, program=program, cli=cli)
            except GameError:
                pass
        try:
            _c("set_flight_input", ZERO_INPUT, character=character, program=program, cli=cli)
        except GameError:
            pass

    return {"outcome": outcome, "kills": kills, "notes": notes}


def _run_evade(
    *,
    character: str | None,
    program: str | None,
    cli: str | None,
    leap_id: str | int | None,
    ships: list[dict[str, Any]],
    max_seconds: float,
) -> dict[str, Any]:
    notes: list[str] = []
    leap_active = False
    outcome = "evading"
    deadline = time.monotonic() + min(max_seconds, 15.0)

    try:
        ship = _c("get_ship_state", character=character, program=program, cli=cli)
        pos = ship.get("position") or [0.0, 0.0, 0.0]
        prio = select_priority_hostile(ships)
        away = [1.0, 0.0, 0.0]
        if prio and prio.get("ball_id"):
            try:
                d = _c("get_direction", {"ball_id": str(prio["ball_id"])}, character=character, program=program, cli=cli)
                v = d.get("direction") or []
                if len(v) == 3:
                    mag = math.sqrt(v[0] ** 2 + v[1] ** 2 + v[2] ** 2) or 1.0
                    away = [-float(v[0]) / mag, -float(v[1]) / mag, -float(v[2]) / mag]
            except GameError:
                pass

        escape_pt = [float(pos[0]) + away[0] * 120000.0, float(pos[1]) + away[1] * 120000.0, float(pos[2]) + away[2] * 120000.0]
        _c("set_flight_input", ZERO_INPUT, character=character, program=program, cli=cli)
        _c(
            "fly_to",
            {"x": escape_pt[0], "y": escape_pt[1], "z": escape_pt[2], "distance": 100.0, "go_around": False},
            character=character,
            program=program,
            cli=cli,
        )
        notes.append("aligned directly away from threat")

        if leap_id is not None:
            vitals = _c("get_vitals", character=character, program=program, cli=cli)
            cap = float(vitals.get("capacitor") or 0.0)
            if cap >= 75.0:
                clear = True
                try:
                    look = _c("look_around", {"directions": "six", "reach": 3000.0, "width": 30.0}, character=character, program=program, cli=cli)
                    for row in look.get("looks") or []:
                        if row.get("name") == "ahead" and row.get("distance") is not None and float(row["distance"]) < 1500.0:
                            clear = False
                except GameError:
                    pass
                if clear:
                    try:
                        _c("set_throttle", {"fraction": 1.0}, character=character, program=program, cli=cli)
                        _c("activate_module", {"module_id": leap_id}, character=character, program=program, cli=cli)
                        leap_active = True
                        notes.append("engaged emergency Leap burst")
                    except GameError as exc:
                        notes.append(f"Leap failed: {exc}")

        while time.monotonic() < deadline:
            time.sleep(1.0)
            cur_ships = _c("list_ships", character=character, program=program, cli=cli).get("ships") or []
            still_locked = any(s.get("attacking_me") or s.get("targeting_me") for s in cur_ships)
            if not still_locked:
                outcome = "escaped"
                notes.append("broke target lock")
                break
            if leap_active:
                vitals = _c("get_vitals", character=character, program=program, cli=cli)
                if float(vitals.get("capacitor") or 0.0) < 60.0:
                    break
    finally:
        if leap_active and leap_id is not None:
            try:
                _c("deactivate_module", {"module_id": leap_id}, character=character, program=program, cli=cli)
            except GameError:
                pass
        try:
            _c("set_flight_input", ZERO_INPUT, character=character, program=program, cli=cli)
        except GameError:
            pass

    return {"outcome": outcome, "kills": 0, "notes": notes}


def main() -> int:
    parser = argparse.ArgumentParser(description="EVE Frontier Loop 1 bounded combat defense / evasion reflex")
    parser.add_argument("--character", default=None, help="Character name")
    parser.add_argument("--program", default=None, help="Paired ARMY OF ONE program name")
    parser.add_argument("--cli", default=None, help="Explicit Ghost Protocol CLI path")
    parser.add_argument("--mode", default="auto", choices=["auto", "fight", "evade"])
    parser.add_argument("--max-seconds", type=float, default=20.0, help="Max reflex execution seconds")
    parser.add_argument("--cap-floor", type=float, default=70.0, help="Capacitor floor in GJ")
    parser.add_argument("--bail-hull-pct", type=float, default=50.0, help="Bail out to evade below this hull %")
    parser.add_argument("--json", action="store_true", help="Emit JSON summary")
    args = parser.parse_args()

    mods = _c("list_modules", character=args.character, program=args.program, cli=args.cli)
    prep_notes = _prepare_ship(character=args.character, program=args.program, cli=args.cli, mods=mods)
    vitals = _c("get_vitals", character=args.character, program=args.program, cli=args.cli)
    temp = _c("get_temperature", character=args.character, program=args.program, cli=args.cli)
    ships = _c("list_ships", character=args.character, program=args.program, cli=args.cli).get("ships") or []

    weapons = find_online_weapons(mods)
    leap_mod = find_online_leap(mods)
    mode, reason = choose_defend_mode(
        args.mode,
        weapons=weapons,
        vitals=vitals,
        temperature=temp,
        ships=ships,
        bail_hull_pct=args.bail_hull_pct,
    )

    if mode == "fight" and weapons:
        res = _run_fight(
            character=args.character,
            program=args.program,
            cli=args.cli,
            weapon_id=weapons[0]["module_id"],
            max_seconds=args.max_seconds,
            cap_floor=args.cap_floor,
            bail_hull_pct=args.bail_hull_pct,
        )
        if res["outcome"] == "bailed_hull_low":
            ev = _run_evade(
                character=args.character,
                program=args.program,
                cli=args.cli,
                leap_id=leap_mod["module_id"] if leap_mod else None,
                ships=ships,
                max_seconds=10.0,
            )
            res["notes"].extend(ev["notes"])
            res["outcome"] = "bailed_and_evaded"
    else:
        res = _run_evade(
            character=args.character,
            program=args.program,
            cli=args.cli,
            leap_id=leap_mod["module_id"] if leap_mod else None,
            ships=ships,
            max_seconds=args.max_seconds,
        )

    post_vitals = _c("get_vitals", character=args.character, program=args.program, cli=args.cli)
    post_ships = _c("list_ships", character=args.character, program=args.program, cli=args.cli).get("ships") or []
    rem_hostiles = sum(1 for s in post_ships if s.get("attacking_me") or s.get("targeting_me"))
    hull_hp = float(post_vitals.get("hull_hp") or 0.0)
    hull_rem = max(0.0, hull_hp - float(post_vitals.get("hull_damage") or 0.0))

    all_notes = prep_notes + res.get("notes", [])
    summary = (
        f"mode={mode} ({reason}) outcome={res['outcome']} kills={res['kills']} "
        f"remaining_lock={rem_hostiles} hull={hull_rem:.0f}/{hull_hp:.0f}"
    )
    if all_notes:
        summary += " [" + "; ".join(all_notes) + "]"

    payload = {
        "mode": mode,
        "reason": reason,
        "armed": bool(weapons),
        "weapons": [str(w.get("type_name")) for w in weapons],
        "outcome": res["outcome"],
        "kills": res["kills"],
        "remaining_hostiles": rem_hostiles,
        "hull_remaining": hull_rem,
        "hull_hp": hull_hp,
        "notes": all_notes,
        "summary": summary,
    }
    if args.json:
        print(json.dumps(payload, indent=2))
    else:
        print(summary)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
