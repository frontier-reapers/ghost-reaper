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
import contextlib
import json
import math
import sys
import time
from pathlib import Path
from typing import Any

PILOT_SCRIPTS = Path(__file__).resolve().parents[2] / "pilot" / "scripts"
sys.path.insert(0, str(PILOT_SCRIPTS))

from aoo import (  # noqa: E402
    GameError,
    GhostSession,
    ZERO_FLIGHT_INPUT,
    call,
    is_missing_object_error,
    is_not_firing_error,
    is_unknown_piloted_player,
    turret_alignment_dot,
    turret_alignment_input,
)

ZERO_INPUT: dict[str, float] = dict(ZERO_FLIGHT_INPUT)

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


def has_online_leap_boosters(modules_payload: dict[str, Any]) -> bool:
    if not isinstance(modules_payload, dict) or modules_payload.get("ship_powered") is False:
        return False
    return any(
        isinstance(m, dict) and bool(m.get("online")) and "leap booster" in str(m.get("type_name") or "").lower()
        for m in (modules_payload.get("modules") or [])
    )


def select_priority_hostile(
    ships: list[dict[str, Any]],
    *,
    character: str | None = None,
) -> dict[str, Any] | None:
    """Choose highest-priority threat: attacking_me > targeting_me > nearby/unfriendly player > closest hostile NPC."""
    attacking = [s for s in ships if s.get("attacking_me")]
    if attacking:
        return min(attacking, key=lambda s: float(s.get("distance") or 1e18))
    targeting = [s for s in ships if s.get("targeting_me")]
    if targeting:
        return min(targeting, key=lambda s: float(s.get("distance") or 1e18))
    players = [
        s
        for s in ships
        if is_unknown_piloted_player(s, character=character)
        and (
            str(s.get("iff") or "").strip().lower() == "unfriendly"
            or float(s.get("distance") or 1e18) < 150_000.0
        )
    ]
    if players:
        return min(players, key=lambda s: float(s.get("distance") or 1e18))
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


def _default_c(
    cmd: str,
    args: dict[str, Any] | None = None,
    *,
    character: str | None,
    program: str | None,
    cli: str | None,
    timeout: float = 12.0,
    session: GhostSession | None = None,
) -> dict[str, Any]:
    if session is not None:
        return session.call(cmd, args or {}, character=character, timeout=timeout)
    return call(cmd, args or {}, character=character, program=program, cli=cli, timeout=timeout)


_c = _default_c


def _open_session(*, character: str | None, program: str | None, cli: str | None) -> contextlib.AbstractContextManager[GhostSession | None]:
    if _c is _default_c:
        return GhostSession(character=character, program=program, cli=cli)
    return contextlib.nullcontext(None)


def _prepare_ship(
    *,
    character: str | None,
    program: str | None,
    cli: str | None,
    mods: dict[str, Any],
    session: GhostSession | None = None,
) -> list[str]:
    notes: list[str] = []
    try:
        _c("open_view", {"view": "inflight"}, character=character, program=program, cli=cli, session=session)
    except GameError:
        pass
    try:
        cast_st = _c("get_cast_status", character=character, program=program, cli=cli, session=session)
        if cast_st.get("plotted"):
            _c("cast_abort", character=character, program=program, cli=cli, session=session)
            notes.append("aborted active cast_plot")
    except GameError:
        pass
    for m in mods.get("modules") or []:
        if m.get("active") and "cutting laser" in str(m.get("type_name") or "").lower():
            try:
                _c("stop_mining", {"module_id": m["module_id"]}, character=character, program=program, cli=cli, session=session)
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
    weapon: dict[str, Any] | None = None,
    session: GhostSession | None = None,
) -> dict[str, Any]:
    deadline = time.monotonic() + max_seconds
    kills = 0
    firing = False
    cool_until = 0.0
    steering_active = False
    target_id: str | None = None
    last_slow_poll = 0.0
    slow_phase = 0
    last_steer_t = 0.0
    notes: list[str] = []
    outcome = "time_limit"
    weapon_facing = ((weapon or {}).get("placement") or {}).get("facing")

    try:
        while time.monotonic() < deadline:
            now = time.monotonic()
            if target_id is None:
                ships = _c("list_ships", character=character, program=program, cli=cli, session=session).get("ships") or []
                prio = select_priority_hostile(ships, character=character)
                if prio is None:
                    outcome = "cleared"
                    break
                target_id = str(prio.get("ball_id") or "")

            if now - last_slow_poll >= 0.5:
                last_slow_poll = now
                phase = slow_phase % 3
                slow_phase += 1
                if phase == 0:
                    vitals = _c("get_vitals", character=character, program=program, cli=cli, session=session)
                    hull_hp = float(vitals.get("hull_hp") or 0.0)
                    hull_dmg = float(vitals.get("hull_damage") or 0.0)
                    cap = float(vitals.get("capacitor") or 0.0)
                    if hull_hp > 0 and ((hull_hp - hull_dmg) / hull_hp) * 100.0 <= bail_hull_pct:
                        outcome = "bailed_hull_low"
                        notes.append(f"hull dropped below {bail_hull_pct:.0f}% threshold")
                        break
                    if firing and cap < cap_floor:
                        try:
                            _c("stop_weapon", {"module_id": weapon_id}, character=character, program=program, cli=cli, session=session)
                        except GameError:
                            pass
                        firing = False
                        notes.append(f"paused weapon at cap={cap:.1f} GJ (<{cap_floor:.0f} GJ)")
                        time.sleep(0.3)
                        continue
                elif phase == 1:
                    if firing:
                        try:
                            bs = _c("get_beam_state", {"module_id": weapon_id}, character=character, program=program, cli=cli, session=session)
                            heat_info = bs.get("heat") or {}
                            if heat_info.get("overheated"):
                                rel_s = float(heat_info.get("release_in_s") or 5.0)
                                try:
                                    _c("stop_weapon", {"module_id": weapon_id}, character=character, program=program, cli=cli, session=session)
                                except GameError:
                                    pass
                                firing = False
                                cool_until = now + max(2.0, rel_s)
                                notes.append(f"weapon overheated; cooling {rel_s:.1f}s")
                            elif not bs.get("firing"):
                                firing = False
                        except GameError:
                            pass
                else:
                    ships = _c("list_ships", character=character, program=program, cli=cli, session=session).get("ships") or []
                    by_id = {str(s.get("ball_id") or ""): s for s in ships}
                    if target_id not in by_id:
                        kills += 1
                        notes.append(f"destroyed target {target_id}")
                        prio = select_priority_hostile(ships, character=character)
                        if prio is None:
                            outcome = "cleared"
                            break
                        target_id = str(prio.get("ball_id") or "")
                        if firing:
                            try:
                                _c("stop_weapon", {"module_id": weapon_id}, character=character, program=program, cli=cli, session=session)
                            except GameError:
                                pass
                            firing = False

            if not target_id:
                time.sleep(0.05)
                continue

            try:
                dir_res = _c("get_direction", {"ball_id": target_id}, character=character, program=program, cli=cli, session=session)
            except GameError as exc:
                if is_missing_object_error(exc):
                    kills += 1
                    notes.append(f"destroyed target {target_id}")
                    target_id = None
                    firing = False
                    continue
                raise

            vec = dir_res.get("direction") or []
            if len(vec) != 3:
                time.sleep(0.05)
                continue
            dx, dy, dz = float(vec[0]), float(vec[1]), float(vec[2])

            tdot = turret_alignment_dot(weapon_facing, dir_res)
            if tdot < 0.72:
                if now - last_steer_t >= 0.22:
                    last_steer_t = now
                    try:
                        _c("set_flight_input", turret_alignment_input(weapon_facing, dir_res), character=character, program=program, cli=cli, session=session)
                        steering_active = True
                    except GameError:
                        pass
            elif tdot >= 0.88 and steering_active:
                steering_active = False
                try:
                    _c("set_flight_input", ZERO_INPUT, character=character, program=program, cli=cli, session=session)
                except GameError:
                    pass

            if firing and tdot < 0.20:
                try:
                    _c("stop_weapon", {"module_id": weapon_id}, character=character, program=program, cli=cli, session=session)
                except GameError:
                    pass
                firing = False

            fire_tdot_gate = 0.25 if firing else 0.65
            if now >= cool_until and tdot >= fire_tdot_gate:
                if not firing:
                    vitals = _c("get_vitals", character=character, program=program, cli=cli, session=session)
                    if float(vitals.get("capacitor") or 0.0) < cap_floor:
                        time.sleep(0.25)
                        continue
                    try:
                        _c("fire_weapon", {"module_id": weapon_id, "x": dx, "y": dy, "z": dz}, character=character, program=program, cli=cli, session=session)
                        firing = True
                    except GameError as exc:
                        low = str(exc).lower()
                        if "cooldown" in low or "active" in low or "stopping" in low:
                            time.sleep(0.25)
                            continue
                        notes.append(f"fire_weapon failed: {exc}")
                        outcome = "weapon_error"
                        break
                else:
                    try:
                        _c("aim_weapon", {"module_id": weapon_id, "x": dx, "y": dy, "z": dz}, character=character, program=program, cli=cli, session=session)
                    except GameError as exc:
                        if is_not_firing_error(exc):
                            firing = False
                        elif is_missing_object_error(exc):
                            kills += 1
                            target_id = None
                            firing = False

            time.sleep(0.02)
    finally:
        if firing:
            try:
                _c("stop_weapon", {"module_id": weapon_id}, character=character, program=program, cli=cli, session=session)
            except GameError:
                pass
        try:
            _c("set_flight_input", ZERO_INPUT, character=character, program=program, cli=cli, session=session)
        except GameError:
            pass

    return {"outcome": outcome, "kills": kills, "notes": notes}


def _find_active_leap_ids(modules_payload: dict[str, Any], leap_id: str | int | None = None) -> list[Any]:
    ids: list[Any] = []
    for m in modules_payload.get("modules") or []:
        if not isinstance(m, dict) or not m.get("active"):
            continue
        tname = str(m.get("type_name") or "").strip().lower()
        mid = m.get("module_id")
        if mid is not None and (tname == "leap" or (leap_id is not None and str(mid) == str(leap_id))):
            ids.append(mid)
    return ids


def _release_active_leap(
    *,
    leap_id: str | int | None,
    character: str | None,
    program: str | None,
    cli: str | None,
    session: GhostSession | None = None,
) -> bool:
    """Deactivate any active Leap module (falling back to stop) and wait up to 2s for commit."""
    released = False
    try:
        cur_mods = _c("list_modules", character=character, program=program, cli=cli, session=session)
    except GameError:
        cur_mods = {"modules": []}
    active_ids = _find_active_leap_ids(cur_mods, leap_id=leap_id)
    target_ids = active_ids or ([leap_id] if leap_id is not None else [])
    for mid in target_ids:
        try:
            _c("deactivate_module", {"module_id": mid}, character=character, program=program, cli=cli, session=session)
            released = True
        except GameError:
            try:
                _c("stop", character=character, program=program, cli=cli, session=session)
                released = True
            except GameError:
                pass
    if not target_ids and not active_ids:
        try:
            _c("stop", character=character, program=program, cli=cli, session=session)
            released = True
        except GameError:
            pass
    wait_until = time.monotonic() + 2.0
    while time.monotonic() < wait_until:
        try:
            cur_mods = _c("list_modules", character=character, program=program, cli=cli, session=session)
            if not _find_active_leap_ids(cur_mods, leap_id=leap_id):
                break
        except GameError:
            break
        time.sleep(0.25)
    return released


def _run_evade(
    *,
    character: str | None,
    program: str | None,
    cli: str | None,
    leap_id: str | int | None,
    ships: list[dict[str, Any]],
    max_seconds: float,
    mods: dict[str, Any] | None = None,
    session: GhostSession | None = None,
) -> dict[str, Any]:
    notes: list[str] = []
    leap_active = False
    outcome = "evading"
    deadline = time.monotonic() + min(max_seconds, 15.0)
    prio = select_priority_hostile(ships, character=character)
    prio_id = str(prio["ball_id"]) if prio and prio.get("ball_id") else None

    try:
        mod_snapshot = mods
        if mod_snapshot is None:
            try:
                mod_snapshot = _c("list_modules", character=character, program=program, cli=cli, session=session)
            except GameError:
                mod_snapshot = {"modules": []}
        if _find_active_leap_ids(mod_snapshot, leap_id=leap_id):
            if _release_active_leap(leap_id=leap_id, character=character, program=program, cli=cli, session=session):
                notes.append("released active Leap before evade")

        ship = _c("get_ship_state", character=character, program=program, cli=cli, session=session)
        pos = ship.get("position") or [0.0, 0.0, 0.0]
        away = [1.0, 0.0, 0.0]
        if prio_id:
            try:
                d = _c("get_direction", {"ball_id": prio_id}, character=character, program=program, cli=cli, session=session)
                v = d.get("direction") or []
                if len(v) == 3:
                    mag = math.sqrt(v[0] ** 2 + v[1] ** 2 + v[2] ** 2) or 1.0
                    away = [-float(v[0]) / mag, -float(v[1]) / mag, -float(v[2]) / mag]
            except GameError:
                pass

        escape_pt = [float(pos[0]) + away[0] * 120000.0, float(pos[1]) + away[1] * 120000.0, float(pos[2]) + away[2] * 120000.0]

        def _flight_with_leap_retry(cmd: str, args: dict[str, Any]) -> None:
            try:
                _c(cmd, args, character=character, program=program, cli=cli, session=session)
            except GameError as exc:
                if "leap is engaged" not in str(exc).lower():
                    raise
                if _release_active_leap(leap_id=leap_id, character=character, program=program, cli=cli, session=session):
                    if "released active Leap before evade" not in notes:
                        notes.append("released active Leap before evade")
                _c(cmd, args, character=character, program=program, cli=cli, session=session)

        _flight_with_leap_retry("set_flight_input", ZERO_INPUT)
        _flight_with_leap_retry(
            "fly_to",
            {"x": escape_pt[0], "y": escape_pt[1], "z": escape_pt[2], "distance": 100.0, "go_around": False},
        )
        notes.append("aligned directly away from threat")

        boosted = True if mods is None else has_online_leap_boosters(mods)
        if leap_id is not None and not boosted:
            notes.append("skipped Leap: no online Leap Boosters")
        elif leap_id is not None and boosted:
            if prio_id:
                align_deadline = min(deadline, time.monotonic() + 6.0)
                while time.monotonic() < align_deadline:
                    try:
                        d_now = _c("get_direction", {"ball_id": prio_id}, character=character, program=program, cli=cli, session=session)
                        if float(d_now.get("ahead") or 1.0) <= -0.82 or float(d_now.get("angle_off_nose") or 0.0) >= 145.0:
                            break
                    except GameError:
                        break
                    time.sleep(0.3)

            vitals = _c("get_vitals", character=character, program=program, cli=cli, session=session)
            cap = float(vitals.get("capacitor") or 0.0)
            if cap >= 75.0:
                clear = True
                try:
                    look = _c("look_around", {"directions": "six", "reach": 3000.0, "width": 30.0}, character=character, program=program, cli=cli, session=session)
                    for row in look.get("looks") or []:
                        if row.get("name") == "ahead" and row.get("distance") is not None and float(row["distance"]) < 1500.0:
                            clear = False
                except GameError:
                    pass
                if clear:
                    try:
                        _c("set_throttle", {"fraction": 1.0}, character=character, program=program, cli=cli, session=session)
                        _c("activate_module", {"module_id": leap_id}, character=character, program=program, cli=cli, session=session)
                        leap_active = True
                        notes.append("engaged emergency Leap burst")
                    except GameError as exc:
                        notes.append(f"Leap failed: {exc}")

        while time.monotonic() < deadline:
            time.sleep(1.0)
            cur_ships = _c("list_ships", character=character, program=program, cli=cli, session=session).get("ships") or []
            still_locked = any(s.get("attacking_me") or s.get("targeting_me") for s in cur_ships)
            if not still_locked:
                outcome = "escaped"
                notes.append("broke target lock")
                break
            if leap_active:
                vitals = _c("get_vitals", character=character, program=program, cli=cli, session=session)
                if float(vitals.get("capacitor") or 0.0) < 60.0:
                    break
    finally:
        if leap_active and leap_id is not None:
            try:
                _c("deactivate_module", {"module_id": leap_id}, character=character, program=program, cli=cli, session=session)
            except GameError:
                pass
        try:
            _c("set_flight_input", ZERO_INPUT, character=character, program=program, cli=cli, session=session)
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
    parser.add_argument("--bail-hull-pct", type=float, default=50.0, help="Bail out to evade below this hull percentage")
    parser.add_argument("--json", action="store_true", help="Emit JSON summary")
    args = parser.parse_args()

    with _open_session(character=args.character, program=args.program, cli=args.cli) as session:
        mods = _c("list_modules", character=args.character, program=args.program, cli=args.cli, session=session)
        prep_notes = _prepare_ship(character=args.character, program=args.program, cli=args.cli, mods=mods, session=session)
        vitals = _c("get_vitals", character=args.character, program=args.program, cli=args.cli, session=session)
        temp = _c("get_temperature", character=args.character, program=args.program, cli=args.cli, session=session)
        ships = _c("list_ships", character=args.character, program=args.program, cli=args.cli, session=session).get("ships") or []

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
                weapon=weapons[0],
                max_seconds=args.max_seconds,
                cap_floor=args.cap_floor,
                bail_hull_pct=args.bail_hull_pct,
                session=session,
            )
            if res["outcome"] == "bailed_hull_low":
                ev = _run_evade(
                    character=args.character,
                    program=args.program,
                    cli=args.cli,
                    leap_id=leap_mod["module_id"] if leap_mod else None,
                    ships=ships,
                    max_seconds=10.0,
                    mods=mods,
                    session=session,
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
                mods=mods,
                session=session,
            )

        post_vitals = _c("get_vitals", character=args.character, program=args.program, cli=args.cli, session=session)
        post_ships = _c("list_ships", character=args.character, program=args.program, cli=args.cli, session=session).get("ships") or []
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
