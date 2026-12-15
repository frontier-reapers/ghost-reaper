#!/usr/bin/env python3
"""Loop 1 (6-10 Hz) Solo Spawn NPC combat & skill-shot tracking script.

Uses `aoo.GhostSession` (`mcp --reuse-connections`) for persistent low-latency
tracking, staggered round-robin telemetry, turret-hemisphere alignment from
`placement.facing`, and closed-loop hit/damage/overheat supervision.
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

REPO_ROOT = Path(__file__).resolve().parents[4]
PILOT_SCRIPTS = REPO_ROOT / ".agents" / "skills" / "pilot" / "scripts"
sys.path.insert(0, str(PILOT_SCRIPTS))

from aoo import (  # noqa: E402
    GameError,
    GhostSession,
    ZERO_FLIGHT_INPUT,
    call,
    is_missing_object_error,
    is_not_firing_error,
    turret_alignment_dot,
    turret_alignment_input,
)

ZERO_INPUT: dict[str, float] = dict(ZERO_FLIGHT_INPUT)
WEAPON_KEYWORDS = ("needle", "railgun", "stuttergun", "turret", "autocannon", "cannon", "blaster", "beam")


def _default_c(
    cmd: str,
    args: dict[str, Any] | None = None,
    *,
    character: str | None = None,
    program: str | None = None,
    server: str | None = None,
    cli: str | None = None,
    session: GhostSession | None = None,
) -> dict[str, Any]:
    if session is not None:
        return session.call(cmd, args or {}, character=character, timeout=20.0)
    return call(cmd, args or {}, character=character, program=program, server=server, cli=cli, timeout=20.0)


_c = _default_c


def _open_session(
    *,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
) -> contextlib.AbstractContextManager[GhostSession | None]:
    if _c is _default_c:
        return GhostSession(character=character, program=program, server=server, cli=cli)
    return contextlib.nullcontext(None)


def _log(msg: str) -> None:
    print(f"[combat] {msg}", file=sys.stderr, flush=True)


def _select_weapon(modules: list[dict[str, Any]], *, allow_cutting_laser: bool) -> tuple[dict[str, Any] | None, bool]:
    for m in modules:
        tname = str(m.get("type_name") or "").lower()
        if "cutting laser" in tname or "mining" in tname or "extractor" in tname:
            continue
        if any(k in tname for k in WEAPON_KEYWORDS):
            return m, False
    if allow_cutting_laser:
        for m in modules:
            if "cutting laser" in str(m.get("type_name") or "").lower():
                return m, True
    return None, False


def _select_target(ships: list[dict[str, Any]], *, max_range_m: float) -> dict[str, Any] | None:
    attacking = [s for s in ships if s.get("attacking_me")]
    if attacking:
        return min(attacking, key=lambda s: float(s.get("distance") or 1e18))
    targeting = [s for s in ships if s.get("targeting_me")]
    if targeting:
        return min(targeting, key=lambda s: float(s.get("distance") or 1e18))
    npcs = [
        s
        for s in ships
        if (s.get("npc") or s.get("is_npc"))
        and "conservator drone miner" not in str(s.get("type_name") or "").lower()
        and float(s.get("distance") or 1e18) <= max_range_m
    ]
    if npcs:
        return min(npcs, key=lambda s: float(s.get("distance") or 1e18))
    return None


def _ensure_inflight(
    *,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
    session: GhostSession | None,
) -> None:
    view = _c("get_view", character=character, program=program, server=server, cli=cli, session=session)
    if view.get("view") != "inflight":
        _c("open_view", {"view": "inflight"}, character=character, program=program, server=server, cli=cli, session=session)
    try:
        _c("cast_abort", character=character, program=program, server=server, cli=cli, session=session)
    except GameError:
        pass
    try:
        _c("set_flight_input", ZERO_INPUT, character=character, program=program, server=server, cli=cli, session=session)
    except GameError:
        pass


def _pulse_repairer(
    modules: list[dict[str, Any]],
    *,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
    session: GhostSession | None,
) -> None:
    rep = next((m for m in modules if "repair" in str(m.get("type_name") or "").lower() and m.get("online")), None)
    if not rep:
        return
    try:
        _c("activate_module", {"module_id": rep["module_id"]}, character=character, program=program, server=server, cli=cli, session=session)
        time.sleep(0.2)
        _c("deactivate_module", {"module_id": rep["module_id"]}, character=character, program=program, server=server, cli=cli, session=session)
    except GameError:
        pass


def _bail_out(
    target_id: str | None,
    *,
    modules: list[dict[str, Any]],
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
    session: GhostSession | None,
) -> None:
    try:
        ship = _c("get_ship_state", character=character, program=program, server=server, cli=cli, session=session)
        pos = ship.get("position") or [0.0, 0.0, 0.0]
        away = [1.0, 0.0, 0.0]
        if target_id:
            try:
                d = _c("get_direction", {"ball_id": target_id}, character=character, program=program, server=server, cli=cli, session=session)
                v = d.get("direction") or []
                if len(v) == 3:
                    mag = math.sqrt(v[0] ** 2 + v[1] ** 2 + v[2] ** 2) or 1.0
                    away = [-v[0] / mag, -v[1] / mag, -v[2] / mag]
            except GameError:
                pass
        pt = [pos[0] + away[0] * 100000.0, pos[1] + away[1] * 100000.0, pos[2] + away[2] * 100000.0]
        _c("fly_to", {"ball_id": 0, "x": pt[0], "y": pt[1], "z": pt[2], "distance": 100.0, "go_around": False}, character=character, program=program, server=server, cli=cli, session=session)
        boosted = any(m.get("online") and "leap booster" in str(m.get("type_name") or "").lower() for m in modules)
        leap = next((m for m in modules if str(m.get("type_name") or "").strip().lower() == "leap" and m.get("online")), None)
        if leap and boosted:
            for _ in range(12):
                if target_id:
                    try:
                        d_now = _c("get_direction", {"ball_id": target_id}, character=character, program=program, server=server, cli=cli, session=session)
                        if float(d_now.get("ahead") or 1.0) <= -0.8:
                            break
                    except GameError:
                        break
                time.sleep(0.4)
            _c("set_throttle", {"fraction": 1.0}, character=character, program=program, server=server, cli=cli, session=session)
            _c("activate_module", {"module_id": leap["module_id"]}, character=character, program=program, server=server, cli=cli, session=session)
            time.sleep(8.0)
            _c("deactivate_module", {"module_id": leap["module_id"]}, character=character, program=program, server=server, cli=cli, session=session)
    except GameError:
        pass


def _weapon_range_m(
    weapon_id: Any,
    *,
    is_cutting_laser: bool,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
    session: GhostSession | None,
) -> float:
    """Query `show_info(item_id)` for true weapon range, with safe fallback."""
    default_range = 11000.0 if is_cutting_laser else 24500.0
    try:
        info = _c(
            "show_info",
            {"item_id": weapon_id},
            character=character,
            program=program,
            server=server,
            cli=cli,
            session=session,
        )
        for attr in info.get("attributes") or []:
            if str(attr.get("name") or "").strip().lower() == "range":
                raw = attr.get("raw")
                if isinstance(raw, (int, float)) and float(raw) >= 1000.0:
                    return max(1000.0, float(raw) - 300.0)
                val = str(attr.get("value") or "").replace(",", "").strip().lower()
                if val.endswith("km"):
                    return max(1000.0, float(val[:-2].strip()) * 1000.0 - 300.0)
                if val.endswith("m"):
                    return max(1000.0, float(val[:-1].strip()) - 300.0)
    except (GameError, ValueError, TypeError):
        pass
    return default_range


def solo_combat(
    *,
    character: str | None = None,
    program: str | None = None,
    server: str | None = None,
    cli: str | None = None,
    allow_cutting_laser: bool = False,
    engage_distance_m: float | None = None,
    max_search_range_m: float = 100000.0,
    max_seconds: float = 150.0,
    cap_floor_gj: float = 70.0,
    cap_resume_gj: float = 110.0,
    bail_hull_damage: float = 1100.0,
    heat_abort_k: float = 470.0,
    heat_immune_abort_k: float = 650.0,
    use_thermal_salve: bool = False,
    bail_on_overheat: bool = True,
    lead_seconds: float = 0.0,
) -> tuple[int, dict[str, Any]]:
    with _open_session(character=character, program=program, server=server, cli=cli) as session:
        transport = session.transport if session is not None else "cli"
        _ensure_inflight(character=character, program=program, server=server, cli=cli, session=session)

        ship_state = _c("get_ship_state", character=character, program=program, server=server, cli=cli, session=session)
        own_ship_id = str(ship_state.get("ship_item_id") or "")
        mods = _c("list_modules", character=character, program=program, server=server, cli=cli, session=session).get("modules", [])
        weapon, is_cutting_laser = _select_weapon(mods, allow_cutting_laser=allow_cutting_laser)
        if not weapon:
            return 2, {"status": "no_weapon", "abort_reason": "No weapon fitted (pass --allow-cutting-laser for starter fallback)"}
        if not weapon.get("online"):
            _c("set_module_online", {"module_id": weapon["module_id"], "online": True}, character=character, program=program, server=server, cli=cli, session=session)
        if is_cutting_laser and not weapon.get("charge"):
            cargo = _c("list_cargo", character=character, program=program, server=server, cli=cli, session=session).get("items", [])
            lens = next((it for it in cargo if "lens" in str(it.get("type_name") or "").lower()), None)
            if not lens:
                return 2, {"status": "no_charge", "abort_reason": "Cutting Laser has no lens loaded"}
            _c("load_charge", {"module_id": weapon["module_id"], "type_id": lens["type_id"]}, character=character, program=program, server=server, cli=cli, session=session)

        weapon_id = weapon["module_id"]
        weapon_facing = (weapon.get("placement") or {}).get("facing")
        eff_engage_dist = engage_distance_m if engage_distance_m is not None else (2500.0 if is_cutting_laser else 16000.0)
        fire_max_dist = _weapon_range_m(
            weapon_id,
            is_cutting_laser=is_cutting_laser,
            character=character,
            program=program,
            server=server,
            cli=cli,
            session=session,
        )

        # Brake residual post-Leap drift before acquiring broadside alignment
        if float(ship_state.get("speed") or 0.0) > 5.0:
            try:
                _c("stop", character=character, program=program, server=server, cli=cli, session=session)
            except GameError:
                pass

        start_t = time.monotonic()
        deadline = start_t + max_seconds
        kills: list[dict[str, Any]] = []
        firing = False
        paused_for_cap = False
        cool_until = 0.0
        fly_active = False
        steering_active = False
        last_hitting: bool | None = None
        miss_beam_streak = 0
        aim_ticks = 0
        beam_hit_ticks = 0
        damage_ticks = 0
        occlusion_events = 0
        salves_used = 0
        bailed_out = False
        force_realign = False
        last_damage_at_val: float | None = None
        last_damage_seen_t = start_t
        last_watchdog_warn_t = start_t
        last_int_k: float = 0.0
        last_tdot: float = 0.0
        last_dist: float = 0.0
        target_id: str | None = None
        target_name: str = ""
        target_attacking_me: bool = False
        prev_vec: tuple[float, float, float] | None = None
        prev_vec_t: float = 0.0
        last_slow_poll = 0.0
        slow_phase = 0
        last_fly_issue = 0.0
        last_steer_t = 0.0
        status = "timeout"
        abort_reason: str | None = None

        def _stop_fire() -> None:
            nonlocal firing
            if firing:
                try:
                    _c("stop_weapon", {"module_id": weapon_id}, character=character, program=program, server=server, cli=cli, session=session)
                except GameError:
                    pass
                firing = False

        try:
            while time.monotonic() < deadline:
                now = time.monotonic()

                if target_id is None:
                    ships = _c("list_ships", character=character, program=program, server=server, cli=cli, session=session).get("ships", [])
                    prio = _select_target(ships, max_range_m=max_search_range_m)
                    if prio is None:
                        status = "cleared"
                        break
                    target_id = str(prio.get("ball_id") or "")
                    target_name = str(prio.get("type_name") or prio.get("name") or target_id)
                    target_attacking_me = bool(prio.get("attacking_me"))
                    prev_vec = None
                    last_hitting = None
                    miss_beam_streak = 0
                    last_damage_seen_t = now
                    _log(
                        f"Engaging {target_name} ({target_id}) at {float(prio.get('distance') or 0):.0f} m "
                        f"(facing={weapon_facing}, range={fire_max_dist:.0f}m, transport={transport})"
                    )

                # Staggered telemetry: run at most 1 slow call every 0.65 s so aim stays ~6-10 Hz.
                if now - last_slow_poll >= 0.65:
                    last_slow_poll = now
                    phase = slow_phase % 4
                    slow_phase += 1

                    if phase == 0:
                        if firing:
                            try:
                                bs = _c("get_beam_state", {"module_id": weapon_id}, character=character, program=program, server=server, cli=cli, session=session)
                                heat_info = bs.get("heat") or {}
                                if heat_info.get("overheated"):
                                    rel_s = float(heat_info.get("release_in_s") or 5.0)
                                    _log(f"Weapon overheated; cooling {rel_s:.1f}s")
                                    _stop_fire()
                                    cool_until = now + max(2.0, rel_s)
                                else:
                                    hitting = bs.get("hitting")
                                    dmg_at = bs.get("last_damage_at")
                                    if isinstance(dmg_at, (int, float)):
                                        dval = float(dmg_at)
                                        if last_damage_at_val is None:
                                            last_damage_at_val = dval
                                        elif dval > last_damage_at_val:
                                            last_damage_at_val = dval
                                            damage_ticks += 1
                                            last_damage_seen_t = now
                                    hit_bid = bs.get("hit_ball_id")
                                    if hitting is True and hit_bid is not None and str(hit_bid) != str(target_id):
                                        occlusion_events += 1
                                        force_realign = True
                                        kind = "self_hull" if (own_ship_id and str(hit_bid) == own_ship_id) else "obstacle"
                                        _log(f"Occlusion ({kind}): beam hitting {hit_bid} instead of {target_id}; re-orienting")
                                    elif hitting is True:
                                        beam_hit_ticks += 1
                                        miss_beam_streak = 0
                                    elif hitting is False:
                                        miss_beam_streak += 1
                                    if hitting != last_hitting:
                                        _log(f"Beam hitting={hitting} hit_ball_id={bs.get('hit_ball_id')} dmg_ticks={damage_ticks}")
                                        last_hitting = hitting
                                    if not bs.get("firing"):
                                        firing = False
                                    if (miss_beam_streak >= 3 or (now - last_damage_seen_t) > 4.0) and (now - last_watchdog_warn_t) >= 4.0:
                                        last_watchdog_warn_t = now
                                        _log(
                                            f"Watchdog: hitting={hitting} hit_ball={bs.get('hit_ball_id')} "
                                            f"no_dmg_for={now - last_damage_seen_t:.1f}s tdot={last_tdot:.2f} "
                                            f"dist={last_dist:.0f}m int={last_int_k:.0f}K heat={heat_info.get('level')}"
                                        )
                            except GameError:
                                pass
                    elif phase == 1:
                        vitals = _c("get_vitals", character=character, program=program, server=server, cli=cli, session=session)
                        cap = float(vitals.get("capacitor") or 0.0)
                        hull_dmg = float(vitals.get("hull_damage") or 0.0)
                        if hull_dmg >= bail_hull_damage:
                            status = "bailed_hull_damage"
                            abort_reason = f"hull_damage={hull_dmg:.0f} >= {bail_hull_damage:.0f}"
                            _stop_fire()
                            bailed_out = True
                            _bail_out(target_id, modules=mods, character=character, program=program, server=server, cli=cli, session=session)
                            break
                        if firing and cap < cap_floor_gj:
                            _stop_fire()
                            paused_for_cap = True
                            _log(f"Paused fire at cap={cap:.1f} GJ (<{cap_floor_gj:.0f} GJ)")
                        elif paused_for_cap and cap >= cap_resume_gj:
                            paused_for_cap = False
                    elif phase == 2:
                        temp = _c("get_temperature", character=character, program=program, server=server, cli=cli, session=session)
                        int_k = float(temp.get("internal") or 0.0)
                        last_int_k = int_k
                        overheat_at = float(temp.get("overheat_at") or 500.0)
                        if temp.get("state") == "critical":
                            status = "overheated"
                            abort_reason = f"thermal critical int={int_k:.1f}K/{overheat_at:.0f}K"
                            if bail_on_overheat and target_attacking_me:
                                _stop_fire()
                                bailed_out = True
                                _bail_out(target_id, modules=mods, character=character, program=program, server=server, cli=cli, session=session)
                            break
                        if temp.get("state") == "overheated" or int_k >= min(heat_abort_k, overheat_at):
                            shell = _c("get_shell_status", character=character, program=program, server=server, cli=cli, session=session)
                            heat_eff = next((e for e in (shell.get("effects") or []) if str(e.get("name") or "").lower() == "heat"), {})
                            if heat_eff.get("immune"):
                                if int_k >= heat_immune_abort_k:
                                    status = "overheated"
                                    abort_reason = f"thermal immune ceiling int={int_k:.1f}K/{heat_immune_abort_k:.0f}K"
                                    if bail_on_overheat and target_attacking_me:
                                        _stop_fire()
                                        bailed_out = True
                                        _bail_out(target_id, modules=mods, character=character, program=program, server=server, cli=cli, session=session)
                                    break
                            else:
                                used_salve = False
                                if use_thermal_salve:
                                    cargo = _c("list_cargo", character=character, program=program, server=server, cli=cli, session=session).get("items", [])
                                    salve = next(
                                        (i for i in cargo if i.get("type_id") == 95340 or "thermal salve" in str(i.get("type_name") or "").lower()),
                                        None,
                                    )
                                    if salve:
                                        _c("use_item", {"item_id": salve["item_id"]}, character=character, program=program, server=server, cli=cli, session=session)
                                        salves_used += 1
                                        _log(f"Used Thermal Salve #{salves_used} at int={int_k:.1f}K for heat immunity")
                                        used_salve = True
                                if not used_salve:
                                    status = "overheated"
                                    abort_reason = f"thermal limit int={int_k:.1f}K/{overheat_at:.0f}K"
                                    if bail_on_overheat and target_attacking_me:
                                        _stop_fire()
                                        bailed_out = True
                                        _bail_out(target_id, modules=mods, character=character, program=program, server=server, cli=cli, session=session)
                                    break
                    else:
                        ships = _c("list_ships", character=character, program=program, server=server, cli=cli, session=session).get("ships", [])
                        by_id = {str(s.get("ball_id") or ""): s for s in ships}
                        cur_target = by_id.get(target_id)
                        if cur_target is not None:
                            target_attacking_me = bool(cur_target.get("attacking_me"))
                        # Keep focus on current alive target (avoid ping-ponging and breaking 16s beam ramp)
                        if cur_target is None or float(cur_target.get("distance") or 1e18) > max_search_range_m:
                            if cur_target is None:
                                _log(f"Destroyed {target_name} ({target_id})")
                                kills.append({"ball_id": target_id, "type_name": target_name, "elapsed_s": round(now - start_t, 1)})
                                _pulse_repairer(mods, character=character, program=program, server=server, cli=cli, session=session)
                            prio = _select_target(ships, max_range_m=max_search_range_m)
                            if prio is None:
                                status = "cleared"
                                break
                            cand_id = str(prio.get("ball_id") or "")
                            target_id = cand_id
                            target_name = str(prio.get("type_name") or prio.get("name") or cand_id)
                            target_attacking_me = bool(prio.get("attacking_me"))
                            prev_vec = None
                            last_hitting = None
                            miss_beam_streak = 0
                            last_damage_seen_t = now
                            _stop_fire()
                            _log(f"Switching target -> {target_name} ({target_id}) at {float(prio.get('distance') or 0):.0f} m")

                try:
                    dir_res = _c("get_direction", {"ball_id": target_id}, character=character, program=program, server=server, cli=cli, session=session)
                except GameError as exc:
                    if is_missing_object_error(exc):
                        _log(f"Destroyed {target_name} ({target_id})")
                        kills.append({"ball_id": target_id, "type_name": target_name, "elapsed_s": round(now - start_t, 1)})
                        _stop_fire()
                        target_id = None
                        prev_vec = None
                        _pulse_repairer(mods, character=character, program=program, server=server, cli=cli, session=session)
                        continue
                    raise

                dist = float(dir_res.get("distance") or 0.0)
                last_dist = dist
                vec = dir_res.get("direction") or []
                if len(vec) != 3:
                    time.sleep(0.02)
                    continue

                vx, vy, vz = float(vec[0]), float(vec[1]), float(vec[2])
                aim_x, aim_y, aim_z = vx, vy, vz
                if lead_seconds > 0.0 and prev_vec is not None and now - prev_vec_t > 0.01:
                    dt = now - prev_vec_t
                    aim_x = vx + ((vx - prev_vec[0]) / dt) * lead_seconds
                    aim_y = vy + ((vy - prev_vec[1]) / dt) * lead_seconds
                    aim_z = vz + ((vz - prev_vec[2]) / dt) * lead_seconds
                    mag = math.sqrt(aim_x * aim_x + aim_y * aim_y + aim_z * aim_z) or 1.0
                    aim_x, aim_y, aim_z = aim_x / mag, aim_y / mag, aim_z / mag
                prev_vec = (vx, vy, vz)
                prev_vec_t = now

                need_close = dist > fire_max_dist - 400.0 or (
                    dist > eff_engage_dist + 600.0 and not (target_attacking_me and dist <= fire_max_dist - 500.0)
                )
                if need_close:
                    if now - last_fly_issue >= 5.0:
                        last_fly_issue = now
                        try:
                            _c(
                                "fly_to",
                                {"ball_id": target_id, "distance": min(eff_engage_dist, fire_max_dist - 600.0), "go_around": False},
                                character=character,
                                program=program,
                                server=server,
                                cli=cli,
                                session=session,
                            )
                            fly_active = True
                            steering_active = False
                        except GameError:
                            pass
                elif fly_active:
                    fly_active = False
                    try:
                        _c("stop", character=character, program=program, server=server, cli=cli, session=session)
                    except GameError:
                        pass

                tdot = turret_alignment_dot(weapon_facing, dir_res)
                last_tdot = tdot
                if not fly_active:
                    if force_realign or tdot < 0.72:
                        if tdot >= 0.85:
                            force_realign = False
                        if now - last_steer_t >= 0.22:
                            last_steer_t = now
                            try:
                                _c(
                                    "set_flight_input",
                                    turret_alignment_input(weapon_facing, dir_res),
                                    character=character,
                                    program=program,
                                    server=server,
                                    cli=cli,
                                    session=session,
                                )
                                steering_active = True
                            except GameError:
                                pass
                    elif tdot >= 0.88 and steering_active:
                        steering_active = False
                        force_realign = False
                        try:
                            _c("set_flight_input", ZERO_INPUT, character=character, program=program, server=server, cli=cli, session=session)
                        except GameError:
                            pass

                if firing and tdot < 0.20:
                    _stop_fire()

                fire_tdot_gate = 0.25 if firing else 0.65
                if not paused_for_cap and now >= cool_until and dist <= fire_max_dist and tdot >= fire_tdot_gate:
                    if not firing:
                        try:
                            _c(
                                "fire_weapon",
                                {"module_id": weapon_id, "x": aim_x, "y": aim_y, "z": aim_z},
                                character=character,
                                program=program,
                                server=server,
                                cli=cli,
                                session=session,
                            )
                            firing = True
                            aim_ticks += 1
                        except GameError as exc:
                            low = str(exc).lower()
                            if "cooldown" in low or "active" in low or "stopping" in low:
                                time.sleep(0.25)
                                continue
                            status = "weapon_error"
                            abort_reason = str(exc)
                            break
                    else:
                        try:
                            _c(
                                "aim_weapon",
                                {"module_id": weapon_id, "x": aim_x, "y": aim_y, "z": aim_z},
                                character=character,
                                program=program,
                                server=server,
                                cli=cli,
                                session=session,
                            )
                            aim_ticks += 1
                        except GameError as exc:
                            if is_not_firing_error(exc):
                                firing = False
                            elif is_missing_object_error(exc):
                                _log(f"Destroyed {target_name} ({target_id})")
                                kills.append({"ball_id": target_id, "type_name": target_name, "elapsed_s": round(now - start_t, 1)})
                                _stop_fire()
                                target_id = None

                time.sleep(0.02)
        finally:
            _stop_fire()
            try:
                _c("set_flight_input", ZERO_INPUT, character=character, program=program, server=server, cli=cli, session=session)
            except GameError:
                pass
            try:
                _c("stop", character=character, program=program, server=server, cli=cli, session=session)
            except GameError:
                pass

        elapsed_s = max(0.1, round(time.monotonic() - start_t, 1))
        final_vitals = _c("get_vitals", character=character, program=program, server=server, cli=cli, session=session)
        final_ships = _c("list_ships", character=character, program=program, server=server, cli=cli, session=session).get("ships", [])
        remaining_hostiles = [
            {
                "ball_id": s.get("ball_id"),
                "type_name": s.get("type_name"),
                "distance": s.get("distance"),
                "attacking_me": s.get("attacking_me"),
                "targeting_me": s.get("targeting_me"),
            }
            for s in final_ships
            if s.get("npc") or s.get("attacking_me") or s.get("targeting_me")
        ]
        return (0 if status == "cleared" else 1), {
            "status": status,
            "transport": transport,
            "weapon": weapon.get("type_name"),
            "weapon_facing": weapon_facing,
            "fire_max_dist_m": round(fire_max_dist, 1),
            "is_cutting_laser": is_cutting_laser,
            "kills": kills,
            "kills_count": len(kills),
            "aim_ticks": aim_ticks,
            "aim_hz": round(aim_ticks / elapsed_s, 2),
            "beam_hit_ticks": beam_hit_ticks,
            "damage_ticks": damage_ticks,
            "occlusion_events": occlusion_events,
            "salves_used": salves_used,
            "bailed_out": bailed_out,
            "elapsed_s": elapsed_s,
            "hull_damage": final_vitals.get("hull_damage"),
            "armor_damage": final_vitals.get("armor_damage"),
            "shield": final_vitals.get("shield"),
            "remaining_hostiles": remaining_hostiles,
            "abort_reason": abort_reason,
        }


def main() -> int:
    parser = argparse.ArgumentParser(description="Loop 1 6-10 Hz Solo Spawn NPC combat script.")
    parser.add_argument("--character", default=None, help="Character name")
    parser.add_argument("--program", default=None, help="Paired Ghost Protocol / ARMY OF ONE program name")
    parser.add_argument("--server", default=None, help="EVE Frontier server (stillness|liminality)")
    parser.add_argument("--cli", default=None, help="Explicit CLI binary path")
    parser.add_argument("--allow-cutting-laser", action="store_true", help="Allow Cutting Laser as fallback weapon")
    parser.add_argument("--engage-distance", type=float, default=None, help="Target engagement standoff (m)")
    parser.add_argument("--max-search-range", type=float, default=100000.0, help="Max NPC search range (m)")
    parser.add_argument("--max-seconds", type=float, default=150.0, help="Max combat duration (s)")
    parser.add_argument("--cap-floor", type=float, default=70.0, help="Capacitor pause floor (GJ)")
    parser.add_argument("--cap-resume", type=float, default=110.0, help="Capacitor resume floor (GJ)")
    parser.add_argument("--bail-hull-damage", type=float, default=1100.0, help="Bail out via Leap if hull_damage reaches this")
    parser.add_argument("--heat-abort-k", type=float, default=470.0, help="Internal kelvin abort limit")
    parser.add_argument("--heat-immune-abort-k", type=float, default=650.0, help="Internal kelvin ceiling while Thermal Salve heat immunity is active")
    parser.add_argument("--use-thermal-salve", action="store_true", help="Auto-use Thermal Salve on overheat")
    parser.add_argument("--no-bail-on-overheat", action="store_true", help="Do not Leap-bail when aborting on overheat while under fire")
    args = parser.parse_args()

    try:
        code, res = solo_combat(
            character=args.character,
            program=args.program,
            server=args.server,
            cli=args.cli,
            allow_cutting_laser=args.allow_cutting_laser,
            engage_distance_m=args.engage_distance,
            max_search_range_m=args.max_search_range,
            max_seconds=args.max_seconds,
            cap_floor_gj=args.cap_floor,
            cap_resume_gj=args.cap_resume,
            bail_hull_damage=args.bail_hull_damage,
            heat_abort_k=args.heat_abort_k,
            heat_immune_abort_k=args.heat_immune_abort_k,
            use_thermal_salve=args.use_thermal_salve,
            bail_on_overheat=not args.no_bail_on_overheat,
        )
        print(json.dumps(res, indent=2))
        return code
    except GameError as exc:
        print(json.dumps({"status": "error", "error": str(exc)}, indent=2))
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
