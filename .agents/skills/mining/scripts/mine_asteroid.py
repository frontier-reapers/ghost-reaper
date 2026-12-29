#!/usr/bin/env python3
"""Loop 1 (System Zero) autonomous asteroid mining & scooping script for EVE Frontier.

Implements the `mining` skill:
- Ensures `inflight` view, zeroes flight inputs, and waits for ship settle (< 2 m/s).
- Approaches or backs off to a safe mining standoff (~400-1000 m surface gap).
- Finds the online Cutting Laser, verifies a loaded lens, and calls `start_mining`.
- Monitors `get_beam_state`, keeps `hitting: true` aim points, and sweeps a 3D face
  offset grid around the rock centre via `aim_mining(module_id, x, y, z)` when `hitting`
  drops to false for 2 consecutive ticks.
- Scoops ejected loose ore drops within 2.5 km via `take(ball_id)`.
- Enforces capacitor floor (>= 75 GJ, resume >= 130 GJ), thermal safety, cargo capacity,
  and zero-hostile checks, with clean beam/flight shutdown in `finally`.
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

from aoo import GameError, GhostSession, PlayerApproachTracker, call  # noqa: E402

ZERO_INPUT: dict[str, float] = {
    "pitch": 0.0,
    "yaw": 0.0,
    "roll": 0.0,
    "horizontal_strafe": 0.0,
    "vertical_strafe": 0.0,
    "brake": 0.0,
}

# Relative offsets (m from rock centre) to probe if centre (0, 0, 0) stops hitting.
AIM_OFFSETS: tuple[tuple[float, float, float], ...] = (
    (0.0, 0.0, 0.0),
    (120.0, 0.0, 0.0),
    (-120.0, 0.0, 0.0),
    (0.0, 120.0, 0.0),
    (0.0, -120.0, 0.0),
    (0.0, 0.0, 120.0),
    (0.0, 0.0, -120.0),
    (220.0, 120.0, 0.0),
    (-220.0, -120.0, 0.0),
    (0.0, 220.0, 120.0),
    (0.0, -220.0, -120.0),
)


_ACTIVE_SESSION: GhostSession | None = None


def _c(cmd: str, args: dict[str, Any] | None = None, *, character: str | None, program: str | None) -> dict[str, Any]:
    if _ACTIVE_SESSION is not None:
        return _ACTIVE_SESSION.call(cmd, args or {}, character=character, timeout=20.0)
    return call(cmd, args or {}, character=character, program=program, timeout=20.0)


_DEFAULT_C = _c


def _cargo_qty(cargo: dict[str, Any], target_ore: str) -> float:
    needle = target_ore.strip().lower()
    total = 0.0
    for item in cargo.get("items", []):
        name = str(item.get("type_name") or "").strip().lower()
        if needle in name:
            total += float(item.get("quantity") or 0.0)
    return total


def _find_cutting_laser(character: str | None, program: str | None) -> dict[str, Any]:
    mods = _c("list_modules", character=character, program=program).get("modules", [])
    for m in mods:
        if "cutting laser" in str(m.get("type_name") or "").lower():
            return m
    raise GameError("No Cutting Laser fitted on ship")


def _find_m_lens_rack(character: str | None, program: str | None) -> dict[str, Any] | None:
    mods = _c("list_modules", character=character, program=program).get("modules", [])
    for m in mods:
        if "m-lens rack" in str(m.get("type_name") or "").lower():
            return m
    return None


def _ensure_lens_loaded(laser: dict[str, Any], *, character: str | None, program: str | None) -> None:
    if laser.get("charge"):
        return
    cargo = _c("list_cargo", character=character, program=program).get("items", [])
    for item in cargo:
        if "lens" in str(item.get("type_name") or "").lower():
            try:
                _c(
                    "load_charge",
                    {"module_id": laser["module_id"], "type_id": item["type_id"]},
                    character=character,
                    program=program,
                )
                print(f"[mine] Loaded {item['type_name']} into Cutting Laser", flush=True)
                return
            except GameError as exc:
                if "chargefedbyrack" not in str(exc).lower():
                    raise
                rack = _find_m_lens_rack(character, program)
                if not rack:
                    raise
                _c(
                    "load_charge",
                    {"module_id": rack["module_id"], "type_id": item["type_id"]},
                    character=character,
                    program=program,
                )
                print(
                    f"[mine] Loaded {item['type_name']} into M-Lens Rack ({rack['module_id']}) "
                    f"(laser fed by rack)",
                    flush=True,
                )
                return
    raise GameError("Cutting Laser has no charge and no lens in cargo")


def _ensure_inflight_and_settle(*, character: str | None, program: str | None) -> None:
    view = _c("get_view", character=character, program=program)
    if view.get("view") != "inflight":
        _c("open_view", {"view": "inflight"}, character=character, program=program)
    try:
        _c("set_flight_input", ZERO_INPUT, character=character, program=program)
    except GameError:
        pass
    ship = _c("get_ship_state", character=character, program=program)
    if float(ship.get("speed") or 0.0) >= 2.0:
        try:
            _c("stop", character=character, program=program)
        except GameError:
            pass
        for _ in range(15):
            time.sleep(0.5)
            ship = _c("get_ship_state", character=character, program=program)
            if float(ship.get("speed") or 0.0) < 2.0:
                break


def _wait_guided_done(*, character: str | None, program: str | None, timeout_s: float = 90.0) -> str | None:
    deadline = time.time() + timeout_s
    while time.time() < deadline:
        fi = _c("get_flight_input", character=character, program=program)
        guided = fi.get("guided") or {}
        if not guided.get("flight"):
            return guided.get("last_end")
        time.sleep(1.0)
    try:
        _c("stop", character=character, program=program)
    except GameError:
        pass
    return "timeout"


def _position_standoff(ball_id: str, *, standoff_m: float, character: str | None, program: str | None) -> None:
    d = _c("get_direction", {"ball_id": ball_id}, character=character, program=program)
    dist = float(d.get("distance") or 0.0)
    if 150.0 <= dist <= 1800.0:
        print(f"[mine] Standoff already good: surface_dist={dist:.1f} m", flush=True)
        return
    if dist > 1800.0:
        print(f"[mine] Approaching {ball_id} from {dist:.1f} m to {standoff_m:.0f} m...", flush=True)
        _c(
            "fly_to",
            {"ball_id": ball_id, "distance": standoff_m, "go_around": True},
            character=character,
            program=program,
        )
        end_reason = _wait_guided_done(character=character, program=program)
        print(f"[mine] Approach ended: {end_reason}", flush=True)
        return

    # Too close (< 150 m, possibly 0.0 m inside rock envelope): back out along -direction
    ship = _c("get_ship_state", character=character, program=program)
    pos = ship.get("position")
    vec = d.get("direction")
    centre_dist = float(d.get("centre_distance") or 600.0)
    if pos and vec:
        target_centre_dist = max(centre_dist - dist + standoff_m, centre_dist + 450.0)
        cx = pos[0] + vec[0] * centre_dist
        cy = pos[1] + vec[1] * centre_dist
        cz = pos[2] + vec[2] * centre_dist
        tx = cx - vec[0] * target_centre_dist
        ty = cy - vec[1] * target_centre_dist
        tz = cz - vec[2] * target_centre_dist
        print(f"[mine] Backing off from {dist:.1f} m to ~{standoff_m:.0f} m standoff...", flush=True)
        _c(
            "fly_to",
            {"ball_id": 0, "x": tx, "y": ty, "z": tz, "distance": 50.0, "go_around": False},
            character=character,
            program=program,
        )
        end_reason = _wait_guided_done(character=character, program=program, timeout_s=45.0)
        print(f"[mine] Back-off ended: {end_reason}", flush=True)


def _select_target_asteroid(*, character: str | None, program: str | None) -> str:
    nearby = _c("list_nearby", {"category_ids": [25], "distance": 100000}, character=character, program=program)
    objs = nearby.get("objects") or []
    asteroids = [o for o in objs if o.get("group_id") == 5012 or "asteroid" in str(o.get("group_name") or "").lower()]
    pool = asteroids or objs
    if not pool:
        raise GameError("No nearby asteroids or mineable objects found within 100 km")
    pool.sort(key=lambda o: float(o.get("distance") or 1e12))
    chosen = pool[0]
    print(
        f"[mine] Selected target: {chosen.get('name') or chosen.get('type_name')} "
        f"(ball_id={chosen['ball_id']}, dist={chosen.get('distance', 0):.1f} m)",
        flush=True,
    )
    return str(chosen["ball_id"])


def _has_hostile_threat(
    *,
    character: str | None,
    program: str | None,
    tracker: PlayerApproachTracker | None = None,
    player_abort_m: float = 100_000.0,
    player_closing_m: float = 250_000.0,
) -> str | None:
    ships = _c("list_ships", character=character, program=program).get("ships", [])
    for s in ships:
        if s.get("attacking_me") or s.get("targeting_me"):
            return f"{s.get('type_name') or 'Ship'} ({s.get('ball_id')}) locking/attacking at {s.get('distance', 0):.0f} m"
        if s.get("hostile") or s.get("disposition") in ("hostile", "enemy"):
            return f"Hostile {s.get('type_name') or 'Ship'} at {s.get('distance', 0):.0f} m"
    active_tracker = tracker if tracker is not None else PlayerApproachTracker()
    return active_tracker.check_ships(
        ships,
        character=character,
        player_abort_m=player_abort_m,
        player_closing_m=player_closing_m,
    )


def _has_shell_hazard(
    *,
    character: str | None,
    program: str | None,
    allow_strain: bool = False,
    strain_grace_abort: float = 0.15,
) -> str | None:
    try:
        shell = _c("get_shell_status", character=character, program=program)
    except GameError:
        return None
    vitality = shell.get("vitality")
    for eff in shell.get("effects") or []:
        key = eff.get("key")
        armed = bool(eff.get("armed"))
        triggered = bool(eff.get("triggered"))
        immune = bool(eff.get("immune"))
        grace = float(eff.get("grace") or 0.0)
        if key == "temporal_drift" and not allow_strain:
            if triggered or (armed and not immune and grace >= strain_grace_abort):
                return (
                    f"shell_strain: temporal_drift armed={armed} triggered={triggered} "
                    f"grace={grace:.2f} vitality={vitality}"
                )
        elif key == "feralization":
            if triggered or (armed and not immune):
                return (
                    f"shell_corruption: feralization armed={armed} triggered={triggered} "
                    f"grace={grace:.2f} vitality={vitality}"
                )
        elif key == "heat":
            if triggered or (armed and not immune and grace >= 0.50):
                return (
                    f"shell_heat: heat armed={armed} triggered={triggered} "
                    f"grace={grace:.2f} vitality={vitality}"
                )
    return None


SCOOP_IN_FLIGHT_TTL_S = 6.0
SCOOP_MAX_ATTEMPTS = 2


def _scoop_nearby_drops(
    *,
    target_ore: str,
    scooped_ids: set[str],
    in_flight: dict[str, float] | None = None,
    scoop_attempts: dict[str, int] | None = None,
    character: str | None,
    program: str | None,
) -> int:
    now = time.time()
    if in_flight is not None:
        expired = [bid for bid, ts in in_flight.items() if now - ts >= SCOOP_IN_FLIGHT_TTL_S]
        for bid in expired:
            del in_flight[bid]
    nearby = _c("list_nearby", {"distance": 3000}, character=character, program=program).get("objects", [])
    taken_now = 0
    needle = target_ore.strip().lower()
    for obj in nearby:
        bid = str(obj.get("ball_id") or "")
        if not bid or bid in scooped_ids or (in_flight is not None and bid in in_flight):
            continue
        dist = float(obj.get("distance") or 1e9)
        if dist > 2450.0:
            continue
        tname = str(obj.get("type_name") or "").lower()
        name = str(obj.get("name") or "").lower()
        gname = str(obj.get("group_name") or "").lower()
        cat_name = str(obj.get("category_name") or "").lower()
        # Match ore chunks / regolith drops (not the parent Asteroid/Structure/Ship)
        if gname in ("asteroid", "cuttable container debris", "cosmic anomaly", "modular", "conservator drone"):
            continue
        if cat_name in ("ship", "structure", "celestial"):
            continue
        if (
            needle in tname
            or needle in name
            or "ore" in gname
            or "regolith" in gname
            or "bloom" in tname
            or "debris" in tname
            or "scrap" in tname
            or "mineral" in gname
            or "asteroid" in cat_name
            or "commodity" in cat_name
            or "material" in cat_name
        ):
            try:
                res = _c("take", {"ball_id": bid}, character=character, program=program)
                if in_flight is not None and scoop_attempts is not None:
                    attempt = scoop_attempts.get(bid, 0) + 1
                    scoop_attempts[bid] = attempt
                    in_flight[bid] = time.time()
                    if attempt == 1:
                        taken_now += 1
                    if attempt >= SCOOP_MAX_ATTEMPTS:
                        scooped_ids.add(bid)
                else:
                    scooped_ids.add(bid)
                    taken_now += 1
                print(f"[mine] Scooped {obj.get('type_name') or obj.get('name')} ({bid}) at {dist:.0f} m: {res}", flush=True)
            except GameError as exc:
                msg = str(exc).lower()
                if "not_takeable" in msg or "unknown_object" in msg:
                    scooped_ids.add(bid)
                else:
                    print(f"[mine] Scoop failed for {bid}: {exc}", flush=True)
    return taken_now


def _stop_beam_clean(module_id: int | str, *, character: str | None, program: str | None) -> None:
    try:
        _c("stop_mining", {"module_id": module_id}, character=character, program=program)
    except GameError:
        pass


def mine_loop(
    *,
    character: str | None,
    program: str | None,
    target_ball_id: str | None,
    target_ore: str,
    target_qty: float,
    max_seconds: int,
    standoff_m: float,
    cap_floor_gj: float,
    cap_resume_gj: float,
    fuel_floor: float = 50.0,
    idle_expected_s: float = 20.0,
    dry_sweep_s: float = 24.0,
    player_abort_m: float = 100_000.0,
    player_closing_m: float = 250_000.0,
    allow_strain: bool = False,
) -> dict[str, Any]:
    global _ACTIVE_SESSION
    session_cm = GhostSession(character=character, program=program) if _c is _DEFAULT_C else None
    if session_cm is not None:
        _ACTIVE_SESSION = session_cm.__enter__()
    try:
        return _mine_loop_impl(
            character=character,
            program=program,
            target_ball_id=target_ball_id,
            target_ore=target_ore,
            target_qty=target_qty,
            max_seconds=max_seconds,
            standoff_m=standoff_m,
            cap_floor_gj=cap_floor_gj,
            cap_resume_gj=cap_resume_gj,
            fuel_floor=fuel_floor,
            idle_expected_s=idle_expected_s,
            dry_sweep_s=dry_sweep_s,
            player_abort_m=player_abort_m,
            player_closing_m=player_closing_m,
            allow_strain=allow_strain,
        )
    finally:
        if session_cm is not None:
            _ACTIVE_SESSION = None
            session_cm.__exit__(None, None, None)


def _mine_loop_impl(
    *,
    character: str | None,
    program: str | None,
    target_ball_id: str | None,
    target_ore: str,
    target_qty: float,
    max_seconds: int,
    standoff_m: float,
    cap_floor_gj: float,
    cap_resume_gj: float,
    fuel_floor: float = 50.0,
    idle_expected_s: float = 20.0,
    dry_sweep_s: float = 24.0,
    player_abort_m: float = 100_000.0,
    player_closing_m: float = 250_000.0,
    allow_strain: bool = False,
) -> dict[str, Any]:
    _ensure_inflight_and_settle(character=character, program=program)

    laser = _find_cutting_laser(character, program)
    if not laser.get("online"):
        _c("set_module_online", {"module_id": laser["module_id"], "online": True}, character=character, program=program)
    _ensure_lens_loaded(laser, character=character, program=program)
    laser_id = laser["module_id"]

    ball_id = target_ball_id or _select_target_asteroid(character=character, program=program)
    _position_standoff(ball_id, standoff_m=standoff_m, character=character, program=program)

    start_cargo = _c("list_cargo", character=character, program=program)
    start_qty = _cargo_qty(start_cargo, target_ore)
    run_start_unix = time.time() - 1.0
    scooped_ids: set[str] = set()
    in_flight: dict[str, float] = {}
    scoop_attempts: dict[str, int] = {}
    scoops_count = 0
    aim_idx = 0
    miss_streak = 0
    last_seq = 0
    paused_for_cap = False
    cool_until = 0.0
    beam_held = False
    low_fuel_warned = False
    last_fuel: float | None = None
    last_fuel_pct: float | None = None
    abort_reason: str | None = None
    deadline = time.time() + max_seconds
    # Idle watchdog: no cargo gain / scoop within 3x the expected time-to-first-yield => idle_error.
    idle_limit_s = 3.0 * idle_expected_s
    last_activity = time.time()
    last_aim_ts = last_activity
    last_qty_seen = start_qty
    no_charge_retries = 0
    seen_failure_seqs: set[int] = set()
    player_tracker = PlayerApproachTracker()

    try:
        while time.time() < deadline:
            threat = _has_hostile_threat(
                character=character,
                program=program,
                tracker=player_tracker,
                player_abort_m=player_abort_m,
                player_closing_m=player_closing_m,
            )
            if threat:
                abort_reason = f"threat_detected: {threat}"
                break

            shell_hazard = _has_shell_hazard(
                character=character,
                program=program,
                allow_strain=allow_strain,
            )
            if shell_hazard:
                abort_reason = shell_hazard
                break

            temp = _c("get_temperature", character=character, program=program)
            overheat_at = float(temp.get("overheat_at") or 500.0)
            ext_k = float(temp.get("external") or 0.0)
            int_k = float(temp.get("internal") or 0.0)
            if (int_k >= overheat_at - 15.0 and ext_k >= overheat_at - 10.0) or temp.get("state") in ("overheated", "critical"):
                abort_reason = f"thermal_danger: ext={ext_k:.1f}K int={int_k:.1f}K/{overheat_at:.0f}K state={temp.get('state')}"
                break

            vitals = _c("get_vitals", character=character, program=program)
            cap = float(vitals.get("capacitor") or 0.0)
            fuel = float(vitals.get("fuel") or 0.0)
            fuel_cap = float(vitals.get("fuel_capacity") or 0.0)
            fuel_pct = (fuel / fuel_cap * 100.0) if fuel_cap > 0 else None
            last_fuel = fuel
            last_fuel_pct = fuel_pct
            cargo_free = float(vitals.get("cargo_capacity") or 0.0) - float(vitals.get("cargo_used") or 0.0)
            if fuel <= fuel_floor:
                abort_reason = f"low_fuel: {fuel:.1f} kg <= {fuel_floor:.1f} kg"
                break
            if fuel_pct is not None and fuel_pct < 15.0 and not low_fuel_warned:
                print(
                    f"[mine] WARNING: low fuel ({fuel:.1f}/{fuel_cap:.1f} kg, {fuel_pct:.1f}% < 15%)",
                    flush=True,
                )
                low_fuel_warned = True
            if cargo_free < 1.5:
                abort_reason = f"cargo_full: {cargo_free:.2f} m3 free"
                break

            # Capacitor floor duty-cycling
            if beam_held and cap < cap_floor_gj:
                print(f"[mine] Cap low ({cap:.1f} GJ < {cap_floor_gj:.0f} GJ); pausing beam...", flush=True)
                _stop_beam_clean(laser_id, character=character, program=program)
                beam_held = False
                paused_for_cap = True
            elif paused_for_cap and cap >= cap_resume_gj:
                paused_for_cap = False

            if not beam_held and not paused_for_cap and time.time() >= cool_until:
                # Re-check lens before firing
                cur_laser = _find_cutting_laser(character, program)
                if not cur_laser.get("charge"):
                    _ensure_lens_loaded(cur_laser, character=character, program=program)
                ox, oy, oz = AIM_OFFSETS[aim_idx % len(AIM_OFFSETS)]
                try:
                    _c(
                        "start_mining",
                        {"module_id": laser_id, "ball_id": ball_id, "x": ox, "y": oy, "z": oz},
                        character=character,
                        program=program,
                    )
                    beam_held = True
                    miss_streak = 0
                    no_charge_retries = 0
                    last_aim_ts = time.time()
                    print(f"[mine] Beam started on {ball_id} aim=({ox}, {oy}, {oz}) cap={cap:.1f} GJ", flush=True)
                except GameError as exc:
                    low_msg = str(exc).lower()
                    if "stopping" in low_msg:
                        time.sleep(1.0)
                        continue
                    if "active" in low_msg:
                        beam_held = True
                        continue
                    if "toohot" in low_msg or "too_hot" in low_msg:
                        print("[mine] start_mining hit TooHot; cooling for 18.0s...", flush=True)
                        _stop_beam_clean(laser_id, character=character, program=program)
                        beam_held = False
                        cool_until = time.time() + 18.0
                        continue
                    if "nocharges" in low_msg or "no_charge" in low_msg or "no charge" in low_msg:
                        if no_charge_retries < 3:
                            no_charge_retries += 1
                            print(
                                f"[mine] Transient NoCharges on start_mining; retry {no_charge_retries}/3...",
                                flush=True,
                            )
                            time.sleep(1.5)
                            try:
                                _ensure_lens_loaded(cur_laser, character=character, program=program)
                            except GameError:
                                pass
                            continue
                    abort_reason = f"start_mining_failed: {exc}"
                    break

            if beam_held:
                bs = _c(
                    "get_beam_state",
                    {"module_id": laser_id, "failures_since": last_seq},
                    character=character,
                    program=program,
                )
                if bs.get("last_seq"):
                    last_seq = int(bs["last_seq"])
                too_hot_failure = False
                for f in bs.get("failures") or []:
                    f_seq = f.get("seq")
                    if f_seq is not None and int(f_seq) in seen_failure_seqs:
                        continue
                    if f_seq is not None:
                        seen_failure_seqs.add(int(f_seq))
                    if float(f.get("at") or 0.0) >= run_start_unix:
                        print(f"[mine] Beam failure: {f}", flush=True)
                        f_text = json.dumps(f).lower()
                        if "toohot" in f_text or "too_hot" in f_text:
                            too_hot_failure = True

                heat_info = bs.get("heat") or {}
                if heat_info.get("overheated") or too_hot_failure:
                    rel_s = 18.0 if too_hot_failure else float(heat_info.get("release_in_s") or 5.0)
                    print(f"[mine] Laser overheated (TooHot={too_hot_failure}); cooling for {rel_s:.1f}s...", flush=True)
                    _stop_beam_clean(laser_id, character=character, program=program)
                    beam_held = False
                    cool_until = time.time() + max(2.0, rel_s)
                    continue

                hitting = bs.get("hitting")
                if hitting is True:
                    miss_streak = 0
                    now = time.time()
                    if dry_sweep_s > 0 and (now - max(last_activity, last_aim_ts)) >= dry_sweep_s:
                        aim_idx = (aim_idx + 1) % len(AIM_OFFSETS)
                        ox, oy, oz = AIM_OFFSETS[aim_idx]
                        try:
                            _c(
                                "aim_mining",
                                {"module_id": laser_id, "x": ox, "y": oy, "z": oz},
                                character=character,
                                program=program,
                            )
                            print(
                                f"[mine] Dry spot for {now - max(last_activity, last_aim_ts):.0f}s; "
                                f"sweeping aim to ({ox}, {oy}, {oz})",
                                flush=True,
                            )
                        except GameError:
                            beam_held = False
                        last_aim_ts = now
                elif hitting is False:
                    miss_streak += 1
                    if miss_streak >= 2:
                        aim_idx = (aim_idx + 1) % len(AIM_OFFSETS)
                        ox, oy, oz = AIM_OFFSETS[aim_idx]
                        try:
                            _c(
                                "aim_mining",
                                {"module_id": laser_id, "x": ox, "y": oy, "z": oz},
                                character=character,
                                program=program,
                            )
                            print(f"[mine] Re-aimed beam to ({ox}, {oy}, {oz})", flush=True)
                        except GameError:
                            beam_held = False
                        miss_streak = 0
                        last_aim_ts = time.time()
                elif not bs.get("firing") and not bs.get("stopping"):
                    beam_held = False

            n_scooped = _scoop_nearby_drops(
                target_ore=target_ore,
                scooped_ids=scooped_ids,
                in_flight=in_flight,
                scoop_attempts=scoop_attempts,
                character=character,
                program=program,
            )
            scoops_count += n_scooped
            if n_scooped:
                last_activity = time.time()

            cur_cargo = _c("list_cargo", character=character, program=program)
            cur_qty = _cargo_qty(cur_cargo, target_ore)
            gained = cur_qty - start_qty
            if cur_qty > last_qty_seen:
                last_activity = time.time()
            last_qty_seen = cur_qty
            if gained >= target_qty:
                print(f"[mine] Target reached: gained {gained:.1f} {target_ore} (total {cur_qty:.1f})", flush=True)
                break

            if idle_limit_s > 0 and gained < target_qty and time.time() - last_activity > idle_limit_s:
                abort_reason = (
                    f"idle_error: no {target_ore} gained or scooped in {time.time() - last_activity:.0f}s "
                    f"(limit {idle_limit_s:.0f}s = 3x {idle_expected_s:.0f}s)"
                )
                print(f"[mine] {abort_reason}", flush=True)
                break

            time.sleep(1.5)
    finally:
        _stop_beam_clean(laser_id, character=character, program=program)
        try:
            _c("set_flight_input", ZERO_INPUT, character=character, program=program)
        except GameError:
            pass
        try:
            _c("stop", character=character, program=program)
        except GameError:
            pass

    # Final scoop sweep after stopping beam
    time.sleep(1.0)
    scoops_count += _scoop_nearby_drops(
        target_ore=target_ore,
        scooped_ids=scooped_ids,
        in_flight=in_flight,
        scoop_attempts=scoop_attempts,
        character=character,
        program=program,
    )
    end_cargo = _c("list_cargo", character=character, program=program)
    end_qty = _cargo_qty(end_cargo, target_ore)
    try:
        end_vitals = _c("get_vitals", character=character, program=program)
        last_fuel = float(end_vitals.get("fuel") or 0.0)
        end_cap = float(end_vitals.get("fuel_capacity") or 0.0)
        last_fuel_pct = (last_fuel / end_cap * 100.0) if end_cap > 0 else None
    except GameError:
        pass
    return {
        "target_ball_id": ball_id,
        "target_ore": target_ore,
        "start_qty": start_qty,
        "end_qty": end_qty,
        "gained_qty": end_qty - start_qty,
        "scoops_count": scoops_count,
        "fuel": round(last_fuel, 2) if last_fuel is not None else None,
        "fuel_pct": round(last_fuel_pct, 1) if last_fuel_pct is not None else None,
        "abort_reason": abort_reason,
    }


def main() -> int:
    parser = argparse.ArgumentParser(description="Loop 1 autonomous asteroid mining script.")
    parser.add_argument("--character", default=None, help="Character name")
    parser.add_argument("--program", default=None, help="Paired ARMY OF ONE program name")
    parser.add_argument("--target-ball-id", default=None, help="Exact 64-bit ball_id of target rock")
    parser.add_argument("--target-ore", default="Bloom", help="Target ore/regolith substring to scoop & count")
    parser.add_argument("--target-qty", type=float, default=20.0, help="Quantity to gain before stopping")
    parser.add_argument("--max-seconds", type=int, default=180, help="Max mining duration in seconds")
    parser.add_argument("--standoff-m", type=float, default=650.0, help="Preferred surface standoff in metres")
    parser.add_argument("--cap-floor-gj", type=float, default=75.0, help="Pause mining below this capacitor GJ")
    parser.add_argument("--cap-resume-gj", type=float, default=130.0, help="Resume mining above this capacitor GJ")
    parser.add_argument("--fuel-floor", type=float, default=50.0, help="Abort mining if fuel drops to or below this kg")
    parser.add_argument("--idle-expected-s", type=float, default=20.0, help="Expected seconds to first yield; exit with idle_error after 3x with no cargo gain/scoop (0 disables)")
    parser.add_argument("--dry-sweep-s", type=float, default=24.0, help="Auto-sweep aim offset when hitting=True yields no cargo/scoop for this many seconds (0 disables)")
    parser.add_argument("--player-abort-m", type=float, default=100000.0, help="Abort immediately on unknown piloted player ships within this range in metres (0 disables)")
    parser.add_argument("--player-closing-m", type=float, default=250000.0, help="Abort when an unknown piloted player ship is closing within this range in metres (0 disables)")
    parser.add_argument("--allow-strain", action="store_true", help="Do not abort on temporal_drift Shell Strain (use only when protected by Phase Reagent)")
    args = parser.parse_args()

    try:
        summary = mine_loop(
            character=args.character,
            program=args.program,
            target_ball_id=args.target_ball_id,
            target_ore=args.target_ore,
            target_qty=args.target_qty,
            max_seconds=args.max_seconds,
            standoff_m=args.standoff_m,
            cap_floor_gj=args.cap_floor_gj,
            cap_resume_gj=args.cap_resume_gj,
            fuel_floor=args.fuel_floor,
            idle_expected_s=args.idle_expected_s,
            dry_sweep_s=args.dry_sweep_s,
            player_abort_m=args.player_abort_m,
            player_closing_m=args.player_closing_m,
            allow_strain=args.allow_strain,
        )
        print(json.dumps(summary, indent=2))
        if str(summary.get("abort_reason") or "").startswith("idle_error"):
            return 3
        return 0
    except GameError as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
