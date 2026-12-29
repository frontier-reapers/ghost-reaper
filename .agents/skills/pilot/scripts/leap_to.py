#!/usr/bin/env python3
"""Loop 1 (System Zero) Leap-assisted transit script for EVE Frontier.

Safely traverses medium-to-long intra-grid distances (e.g. 10-200 km) by:
- Ensuring `inflight` view and zeroed manual inputs.
- Aligning toward the target (`ball_id` or world `(x, y, z)`).
- Verifying forward corridor clearance via `look_around(directions="six", width=30)`.
- Engaging `Leap` while aligned, distance > stop_distance, and capacitor >= 100 GJ.
- Monitoring distance, alignment drift, forward clearance, capacitor (>= 75 GJ),
  external temperature (< 380 K), and hostile locks/attacks at ~1 Hz.
- Releasing `Leap` with braking margin and completing the final approach via `fly_to`.
"""

from __future__ import annotations

import argparse
import json
import math
import sys
import time
from pathlib import Path
from typing import Any

REPO_ROOT = Path(__file__).resolve().parents[4]
sys.path.insert(0, str(Path(__file__).resolve().parent))

from aoo import GameError, GhostSession, PlayerApproachTracker, call, safe_stop  # noqa: E402

ZERO_INPUT: dict[str, float] = {
    "pitch": 0.0,
    "yaw": 0.0,
    "roll": 0.0,
    "horizontal_strafe": 0.0,
    "vertical_strafe": 0.0,
    "brake": 0.0,
}

_ACTIVE_SESSION: GhostSession | None = None
DEFAULT_HOSTILE_RANGE_M = 80_000.0


PREFLIGHT_ABORT_PREFIXES: tuple[str, ...] = (
    "no_leap_module:",
    "leap_offline:",
    "missing_leap_boosters:",
    "leap_boosters_offline:",
)


def _c(cmd: str, args: dict[str, Any] | None = None, *, character: str | None, program: str | None) -> dict[str, Any]:
    if _ACTIVE_SESSION is not None:
        return _ACTIVE_SESSION.call(cmd, args or {}, character=character, timeout=20.0)
    return call(cmd, args or {}, character=character, program=program, timeout=20.0)


_DEFAULT_C = _c


def _check_leap_readiness(*, character: str | None, program: str | None) -> tuple[int | str | None, str | None]:
    """Verify an online Leap drive and at least one online Leap Booster are fitted."""
    mods = _c("list_modules", character=character, program=program).get("modules", [])
    leaps = [m for m in mods if str(m.get("type_name") or "").strip().lower() == "leap"]
    if not leaps:
        return None, "no_leap_module: no Leap module fitted on ship"
    online_leaps = [m for m in leaps if m.get("online")]
    if not online_leaps:
        return None, "leap_offline: Leap module is fitted but offline (call set_module_online)"

    boosters = [m for m in mods if str(m.get("type_name") or "").strip().lower() == "leap booster"]
    if not boosters:
        return (
            None,
            "missing_leap_boosters: Leap is online but 0 Leap Boosters are fitted "
            "(Solo/Alone Spawn hulls omit Leap Boosters — fit Leap Boosters on facing='y-', "
            "respawn at Crèche Public Spawn, or use Cast/Slingshot)",
        )
    online_boosters = [m for m in boosters if m.get("online")]
    if not online_boosters:
        non_aft = [
            str((m.get("placement") or {}).get("facing"))
            for m in boosters
            if (m.get("placement") or {}).get("facing") not in (None, "y-")
        ]
        hint = f" (found facing={','.join(non_aft)} instead of 'y-')" if non_aft else ""
        return (
            None,
            f"leap_boosters_offline: Leap Booster(s) fitted but offline{hint} "
            "(mount on facing='y-' and online via set_module_online)",
        )
    return online_leaps[0]["module_id"], None


def _find_leap_id(*, character: str | None, program: str | None) -> int | str | None:
    leap_id, _ = _check_leap_readiness(character=character, program=program)
    return leap_id


def _target_metrics(
    *,
    ball_id: str | None,
    xyz: tuple[float, float, float] | None,
    character: str | None,
    program: str | None,
) -> tuple[float, float]:
    """Return (surface_or_point_distance_m, angle_off_nose_deg)."""
    if ball_id:
        d = _c("get_direction", {"ball_id": ball_id}, character=character, program=program)
        return float(d.get("distance") or 0.0), float(d.get("angle_off_nose") or 0.0)

    assert xyz is not None
    ship = _c("get_ship_state", character=character, program=program)
    fi = _c("get_flight_input", character=character, program=program)
    pos = ship.get("position") or [0.0, 0.0, 0.0]
    fwd = fi.get("forward") or [1.0, 0.0, 0.0]
    dx, dy, dz = xyz[0] - pos[0], xyz[1] - pos[1], xyz[2] - pos[2]
    dist = math.sqrt(dx * dx + dy * dy + dz * dz)
    if dist < 1e-6:
        return 0.0, 0.0
    dot = max(-1.0, min(1.0, (dx * fwd[0] + dy * fwd[1] + dz * fwd[2]) / dist))
    angle = math.degrees(math.acos(dot))
    return dist, angle


def _ahead_clear(*, min_clear_m: float = 1500.0, character: str | None, program: str | None) -> tuple[bool, str | None]:
    look = _c(
        "look_around",
        {"directions": "six", "reach": max(3000.0, min_clear_m), "width": 30.0},
        character=character,
        program=program,
    )
    for row in look.get("looks") or []:
        if row.get("name") == "ahead":
            d = row.get("distance")
            if d is not None and float(d) < min_clear_m:
                return False, f"{row.get('type_name') or 'object'} at {d:.0f} m"
    return True, None


def _hostile_alert(
    *,
    character: str | None,
    program: str | None,
    hostile_range_m: float = DEFAULT_HOSTILE_RANGE_M,
    tracker: PlayerApproachTracker | None = None,
    player_abort_m: float = 100_000.0,
    player_closing_m: float = 250_000.0,
) -> str | None:
    ships = _c("list_ships", character=character, program=program).get("ships", [])
    for s in ships:
        dist = float(s.get("distance") or 0.0)
        if s.get("attacking_me"):
            return f"{s.get('type_name') or 'Ship'} ({s.get('ball_id')}) attacking at {dist:.0f} m"
        if s.get("targeting_me"):
            if hostile_range_m <= 0 or dist <= 0.0 or dist <= hostile_range_m:
                return f"{s.get('type_name') or 'Ship'} ({s.get('ball_id')}) locking at {dist:.0f} m"
    if player_abort_m > 0 or player_closing_m > 0:
        active_tracker = tracker if tracker is not None else PlayerApproachTracker()
        return active_tracker.check_ships(
            ships,
            character=character,
            player_abort_m=player_abort_m,
            player_closing_m=player_closing_m,
        )
    return None


def _clear_cast_plot_if_suppressed(
    exc: GameError,
    *,
    character: str | None,
    program: str | None,
) -> bool:
    """Abort an active cast plot if it is suppressing flight/throttle commands."""
    if "suppressed" not in str(exc).lower():
        return False
    try:
        st = _c("get_cast_status", character=character, program=program)
        if st.get("plotted"):
            _c("cast_abort", character=character, program=program)
            print("[leap_to] Aborted active cast plot suppressing flight input", flush=True)
            return True
    except GameError:
        pass
    return False


def _shell_heat_danger(*, character: str | None, program: str | None) -> str | None:
    shell = _c("get_shell_status", character=character, program=program)
    for eff in shell.get("effects") or []:
        if str(eff.get("name") or "").strip().lower() == "heat":
            if eff.get("immune"):
                return None
            triggered = bool(eff.get("triggered"))
            grace = float(eff.get("grace") or 0.0)
            if triggered or grace >= 0.70:
                return f"shell_heat triggered={triggered} grace={grace:.2f}"
    return None


def _disengage_leap(leap_id: int | str | None, *, character: str | None, program: str | None) -> None:
    if leap_id is not None:
        try:
            _c("deactivate_module", {"module_id": leap_id}, character=character, program=program)
        except GameError:
            pass
    try:
        _c("set_throttle", {"fraction": 0.0}, character=character, program=program)
    except GameError:
        pass
    safe_stop(lambda cmd, args=None: _c(cmd, args, character=character, program=program))


def leap_to(
    *,
    character: str | None,
    program: str | None,
    ball_id: str | None,
    xyz: tuple[float, float, float] | None,
    stop_distance: float,
    final_distance: float,
    max_seconds: int | None = 180,
    cap_floor_gj: float,
    cap_resume_gj: float,
    fuel_floor: float = 50.0,
    allow_overheated: bool = False,
    ignore_hostiles: bool = False,
    ignore_thermal: bool = False,
    leap_verify_seconds: float = 6.0,
    overheated_max_seconds: float = 60.0,
    hostile_range_m: float = DEFAULT_HOSTILE_RANGE_M,
    max_obstacles: int = 3,
) -> dict[str, Any]:
    global _ACTIVE_SESSION
    session_cm = GhostSession(character=character, program=program) if _c is _DEFAULT_C else None
    if session_cm is not None:
        _ACTIVE_SESSION = session_cm.__enter__()
    try:
        return _leap_to_impl(
            character=character,
            program=program,
            ball_id=ball_id,
            xyz=xyz,
            stop_distance=stop_distance,
            final_distance=final_distance,
            max_seconds=max_seconds,
            cap_floor_gj=cap_floor_gj,
            cap_resume_gj=cap_resume_gj,
            fuel_floor=fuel_floor,
            allow_overheated=allow_overheated,
            ignore_hostiles=ignore_hostiles,
            ignore_thermal=ignore_thermal,
            leap_verify_seconds=leap_verify_seconds,
            overheated_max_seconds=overheated_max_seconds,
            hostile_range_m=hostile_range_m,
            max_obstacles=max_obstacles,
        )
    finally:
        if session_cm is not None:
            _ACTIVE_SESSION = None
            session_cm.__exit__(None, None, None)


def _leap_to_impl(
    *,
    character: str | None,
    program: str | None,
    ball_id: str | None,
    xyz: tuple[float, float, float] | None,
    stop_distance: float,
    final_distance: float,
    max_seconds: int | None,
    cap_floor_gj: float,
    cap_resume_gj: float,
    fuel_floor: float,
    allow_overheated: bool,
    ignore_hostiles: bool,
    ignore_thermal: bool,
    leap_verify_seconds: float,
    overheated_max_seconds: float,
    hostile_range_m: float,
    max_obstacles: int,
) -> dict[str, Any]:
    view = _c("get_view", character=character, program=program)
    if view.get("view") != "inflight":
        _c("open_view", {"view": "inflight"}, character=character, program=program)
    try:
        _c("set_flight_input", ZERO_INPUT, character=character, program=program)
    except GameError as exc:
        if _clear_cast_plot_if_suppressed(exc, character=character, program=program):
            try:
                _c("set_flight_input", ZERO_INPUT, character=character, program=program)
            except GameError:
                pass

    leap_id: int | str | None = None
    leap_engaged = False
    leap_engaged_at: float | None = None
    leap_confirmed_boost = False
    last_act_flags: tuple[bool, bool] = (False, False)
    overheated_sunlight_since: float | None = None
    leaps_used = 0
    low_fuel_warned = False
    last_fuel: float | None = None
    last_fuel_pct: float | None = None
    abort_reason: str | None = None
    moved = False
    obstacle_hits = 0
    best_clear_dist: float | None = None
    player_tracker = PlayerApproachTracker()
    effective_max_seconds = int(max_seconds) if max_seconds is not None else 180
    deadline = time.time() + effective_max_seconds

    def _start_fly_to(dist_gap: float, go_around: bool = True) -> None:
        nonlocal moved
        args: dict[str, Any]
        if ball_id:
            args = {"ball_id": ball_id, "distance": dist_gap, "go_around": go_around}
        else:
            assert xyz is not None
            args = {"ball_id": 0, "x": xyz[0], "y": xyz[1], "z": xyz[2], "distance": dist_gap, "go_around": go_around}
        moved = True
        try:
            _c("fly_to", args, character=character, program=program)
        except GameError as exc:
            if _clear_cast_plot_if_suppressed(exc, character=character, program=program):
                _c("fly_to", args, character=character, program=program)
            else:
                raise

    try:
        dist, angle = _target_metrics(ball_id=ball_id, xyz=xyz, character=character, program=program)
        best_clear_dist = dist
        if max_seconds is None:
            effective_max_seconds = max(180, int(dist / 1200.0) + 90)
            deadline = time.time() + effective_max_seconds
        leap_id, readiness_err = _check_leap_readiness(character=character, program=program)
        sublight_max_speed = max(
            45.0,
            float(_c("get_ship_state", character=character, program=program).get("max_speed") or 78.0),
        )
        print(f"[leap_to] Initial dist={dist:.0f} m angle={angle:.1f} deg leap_id={leap_id}", flush=True)

        if dist > stop_distance and readiness_err is not None:
            print(f"[leap_to] Pre-flight check failed: {readiness_err}", flush=True)
            abort_reason = readiness_err

        # Leap leg(s) while far from target
        if not abort_reason and leap_id is not None and dist > stop_distance:
            _start_fly_to(final_distance, go_around=True)
            align_wait_since = time.time()
            while time.time() < deadline:
                if not ignore_hostiles:
                    alert = _hostile_alert(
                        character=character,
                        program=program,
                        hostile_range_m=hostile_range_m,
                        tracker=player_tracker,
                    )
                    if alert:
                        abort_reason = f"hostile_alert: {alert}"
                        break

                if not ignore_thermal:
                    temp = _c("get_temperature", character=character, program=program)
                    overheat_at = float(temp.get("overheat_at") or 500.0)
                    ext_k = float(temp.get("external") or 0.0)
                    int_k = float(temp.get("internal") or 0.0)
                    if temp.get("state") == "critical":
                        abort_reason = f"thermal_danger: ext={ext_k:.1f}K int={int_k:.1f}K/{overheat_at:.0f}K state=critical"
                        break
                    if int_k >= overheat_at and ext_k >= overheat_at:
                        if not allow_overheated:
                            heat_danger = _shell_heat_danger(character=character, program=program)
                            if int_k >= overheat_at + 10.0 or heat_danger:
                                detail = heat_danger or f"int={int_k:.1f}K >= {overheat_at + 10.0:.0f}K"
                                abort_reason = f"thermal_danger: {detail} ext={ext_k:.1f}K int={int_k:.1f}K/{overheat_at:.0f}K"
                                break
                        else:
                            if overheated_sunlight_since is None:
                                overheated_sunlight_since = time.time()
                            heat_danger = _shell_heat_danger(character=character, program=program)
                            if heat_danger:
                                abort_reason = f"thermal_danger: {heat_danger} (ext={ext_k:.1f}K int={int_k:.1f}K)"
                                break
                            if int_k >= overheat_at + 25.0 or (time.time() - overheated_sunlight_since) >= overheated_max_seconds:
                                abort_reason = (
                                    f"thermal_danger: --allow-overheated dash cap ({overheated_max_seconds:.0f}s / +25K) "
                                    f"exceeded in sunlight (ext={ext_k:.1f}K int={int_k:.1f}K/{overheat_at:.0f}K)"
                                )
                                break
                    else:
                        overheated_sunlight_since = None

                dist, angle = _target_metrics(ball_id=ball_id, xyz=xyz, character=character, program=program)
                ship = _c("get_ship_state", character=character, program=program)
                speed = float(ship.get("speed") or 0.0)
                max_speed = max(45.0, float(ship.get("max_speed") or 78.0))
                if not leap_engaged:
                    sublight_max_speed = max_speed
                vitals = _c("get_vitals", character=character, program=program)
                cap = float(vitals.get("capacitor") or 0.0)
                fuel = float(vitals.get("fuel") or 0.0)
                fuel_cap = float(vitals.get("fuel_capacity") or 0.0)
                fuel_pct = (fuel / fuel_cap * 100.0) if fuel_cap > 0 else None
                last_fuel = fuel
                last_fuel_pct = fuel_pct
                if fuel <= fuel_floor:
                    abort_reason = f"low_fuel: {fuel:.1f} kg <= {fuel_floor:.1f} kg"
                    break
                if fuel_pct is not None and fuel_pct < 15.0 and not low_fuel_warned:
                    print(
                        f"[leap_to] WARNING: low fuel ({fuel:.1f}/{fuel_cap:.1f} kg, {fuel_pct:.1f}% < 15%)",
                        flush=True,
                    )
                    low_fuel_warned = True

                dynamic_stop = max(stop_distance, speed * 2.8)
                if dist <= dynamic_stop:
                    if leap_engaged:
                        print(f"[leap_to] Disengaging Leap at dist={dist:.0f} m speed={speed:.0f} m/s", flush=True)
                        _disengage_leap(leap_id, character=character, program=program)
                        leap_engaged = False
                    break

                if leap_engaged:
                    if speed > sublight_max_speed + 40.0:
                        leap_confirmed_boost = True
                    elif leap_confirmed_boost:
                        print(
                            f"[leap_to] Leap #{leaps_used} ended on its own at dist={dist:.0f} m speed={speed:.1f} m/s; re-arming...",
                            flush=True,
                        )
                        leap_engaged = False
                        leap_confirmed_boost = False
                        _start_fly_to(final_distance, go_around=True)
                        align_wait_since = time.time()
                        continue
                    elif (
                        not leap_confirmed_boost
                        and leap_engaged_at is not None
                        and (time.time() - leap_engaged_at) >= leap_verify_seconds
                    ):
                        print(
                            f"[leap_to] Leap ineffective (speed={speed:.1f} <= sublight={sublight_max_speed:.1f}+40); aborting!",
                            flush=True,
                        )
                        _disengage_leap(leap_id, character=character, program=program)
                        leap_engaged = False
                        abort_reason = (
                            f"leap_ineffective: speed={speed:.1f} m/s did not exceed sublight "
                            f"max_speed={sublight_max_speed:.1f} m/s within {leap_verify_seconds:.0f}s "
                            f"(held={last_act_flags[0]}, active={last_act_flags[1]})"
                        )
                        break

                    clear, blocker = _ahead_clear(min_clear_m=max(1500.0, speed * 1.5), character=character, program=program)
                    if not clear:
                        obstacle_hits += 1
                        print(f"[leap_to] Obstacle ahead ({blocker}, hit {obstacle_hits}); disengaging Leap!", flush=True)
                        _disengage_leap(leap_id, character=character, program=program)
                        leap_engaged = False
                        if max_obstacles > 0 and obstacle_hits >= max_obstacles:
                            abort_reason = f"obstacle_blocked: {obstacle_hits} consecutive obstacle disengages ({blocker})"
                            break
                        _start_fly_to(final_distance, go_around=True)
                        align_wait_since = time.time()
                    elif cap < cap_floor_gj or angle > 25.0:
                        print(f"[leap_to] Disengaging Leap (cap={cap:.1f} GJ, angle={angle:.1f} deg)", flush=True)
                        _disengage_leap(leap_id, character=character, program=program)
                        leap_engaged = False
                        _start_fly_to(final_distance, go_around=True)
                        align_wait_since = time.time()
                    elif best_clear_dist is not None and dist <= best_clear_dist - 20_000.0:
                        best_clear_dist = dist
                        obstacle_hits = 0
                else:
                    if angle <= 10.0 and cap >= cap_resume_gj and dist > stop_distance + 2000.0:
                        clear, blocker = _ahead_clear(min_clear_m=2000.0, character=character, program=program)
                        if clear:
                            try:
                                act = _c("activate_module", {"module_id": leap_id}, character=character, program=program)
                                if act.get("held") or act.get("active"):
                                    leap_engaged = True
                                    moved = True
                                    leap_engaged_at = time.time()
                                    leap_confirmed_boost = False
                                    last_act_flags = (bool(act.get("held")), bool(act.get("active")))
                                    leaps_used += 1
                                    print(f"[leap_to] Leap #{leaps_used} ENGAGED at dist={dist:.0f} m angle={angle:.1f} deg cap={cap:.1f} GJ", flush=True)
                            except GameError as exc:
                                print(f"[leap_to] Leap activate skipped: {exc}", flush=True)
                        else:
                            print(f"[leap_to] Waiting to clear obstacle ahead ({blocker})", flush=True)
                    elif time.time() - align_wait_since > 20.0:
                        # Re-issue fly_to if stalled aligning
                        fi = _c("get_flight_input", character=character, program=program)
                        if not (fi.get("guided") or {}).get("flight"):
                            _start_fly_to(final_distance, go_around=True)
                        align_wait_since = time.time()

                time.sleep(0.8)

        # Final precision approach via fly_to
        if not abort_reason and dist > final_distance + 100.0 and time.time() < deadline:
            # Wait briefly for speed to bleed off if coming out of Leap
            for _ in range(8):
                ship = _c("get_ship_state", character=character, program=program)
                if float(ship.get("speed") or 0.0) < 120.0:
                    break
                time.sleep(0.5)
            _start_fly_to(final_distance, go_around=True)
            print(f"[leap_to] Final fly_to to {final_distance:.0f} m...", flush=True)
            while time.time() < deadline:
                if not ignore_hostiles:
                    alert = _hostile_alert(
                        character=character,
                        program=program,
                        hostile_range_m=hostile_range_m,
                        tracker=player_tracker,
                    )
                    if alert:
                        abort_reason = f"hostile_alert: {alert}"
                        break
                fi = _c("get_flight_input", character=character, program=program)
                guided = fi.get("guided") or {}
                if not guided.get("flight"):
                    print(f"[leap_to] Final fly_to ended: {guided.get('last_end')}", flush=True)
                    break
                time.sleep(1.0)
    finally:
        if leap_engaged:
            _disengage_leap(leap_id, character=character, program=program)
        if moved:
            safe_stop(lambda cmd, args=None: _c(cmd, args, character=character, program=program))

    final_dist, _ = _target_metrics(ball_id=ball_id, xyz=xyz, character=character, program=program)
    if abort_reason is None and time.time() >= deadline and final_dist > final_distance + 100.0:
        abort_reason = f"timeout: exceeded max_seconds ({effective_max_seconds}s) with {final_dist:.0f} m remaining"
    try:
        end_vitals = _c("get_vitals", character=character, program=program)
        last_fuel = float(end_vitals.get("fuel") or 0.0)
        end_cap = float(end_vitals.get("fuel_capacity") or 0.0)
        last_fuel_pct = (last_fuel / end_cap * 100.0) if end_cap > 0 else None
    except GameError:
        pass
    return {
        "target_ball_id": ball_id,
        "target_xyz": list(xyz) if xyz else None,
        "leaps_used": leaps_used,
        "final_distance_m": round(final_dist, 1),
        "fuel": round(last_fuel, 2) if last_fuel is not None else None,
        "fuel_pct": round(last_fuel_pct, 1) if last_fuel_pct is not None else None,
        "abort_reason": abort_reason,
    }


def main() -> int:
    parser = argparse.ArgumentParser(description="Loop 1 Leap-assisted transit script.")
    parser.add_argument("--character", default=None, help="Character name")
    parser.add_argument("--program", default=None, help="Paired ARMY OF ONE program name")
    parser.add_argument("--ball-id", default=None, help="Exact 64-bit ball_id target")
    parser.add_argument("--x", type=float, default=None)
    parser.add_argument("--y", type=float, default=None)
    parser.add_argument("--z", type=float, default=None)
    parser.add_argument("--stop-distance", type=float, default=5000.0, help="Disengage Leap at this distance (m)")
    parser.add_argument("--final-distance", type=float, default=1000.0, help="Final fly_to standoff (m)")
    parser.add_argument("--max-seconds", type=int, default=None, help="Timeout (s); auto-sized from distance if omitted")
    parser.add_argument("--hostile-range-m", type=float, default=DEFAULT_HOSTILE_RANGE_M, help="Ignore stale targeting_me locks beyond this distance (m); attacking_me always aborts")
    parser.add_argument("--max-obstacles", type=int, default=3, help="Abort as obstacle_blocked after N consecutive obstacle disengages (0 = unlimited)")
    parser.add_argument("--cap-floor-gj", type=float, default=75.0)
    parser.add_argument("--cap-resume-gj", type=float, default=105.0)
    parser.add_argument("--fuel-floor", type=float, default=50.0, help="Abort transit if fuel drops to or below this kg")
    parser.add_argument(
        "--allow-overheated",
        action="store_true",
        help="Allow short thermal dashes (<= --overheated-max-seconds; aborts on Shell heat grace>=0.70 / triggered / +25K)",
    )
    parser.add_argument(
        "--ignore-hostiles",
        action="store_true",
        help="Do not abort on hostile_alert (use when disengaging from combat or Leaping past aggro'd NPCs)",
    )
    parser.add_argument(
        "--ignore-thermal",
        action="store_true",
        help="Do not abort on thermal_danger (use ONLY for emergency shade-escape Leaps when already overheated in sunlight)",
    )
    parser.add_argument("--leap-verify-seconds", type=float, default=6.0, help="Abort if Leap fails to boost above sublight max_speed within N s")
    parser.add_argument("--overheated-max-seconds", type=float, default=60.0, help="Max sunlit dash duration when --allow-overheated is set (s)")
    args = parser.parse_args()

    xyz = None
    if not args.ball_id:
        if args.x is None or args.y is None or args.z is None:
            parser.error("Provide --ball-id or all of --x --y --z")
        xyz = (args.x, args.y, args.z)

    try:
        res = leap_to(
            character=args.character,
            program=args.program,
            ball_id=args.ball_id,
            xyz=xyz,
            stop_distance=args.stop_distance,
            final_distance=args.final_distance,
            max_seconds=args.max_seconds,
            cap_floor_gj=args.cap_floor_gj,
            cap_resume_gj=args.cap_resume_gj,
            fuel_floor=args.fuel_floor,
            allow_overheated=args.allow_overheated,
            ignore_hostiles=args.ignore_hostiles,
            ignore_thermal=args.ignore_thermal,
            leap_verify_seconds=max(1.0, args.leap_verify_seconds),
            overheated_max_seconds=max(5.0, args.overheated_max_seconds),
            hostile_range_m=args.hostile_range_m,
            max_obstacles=max(0, args.max_obstacles),
        )
        print(json.dumps(res, indent=2))
        abort_reason = str(res.get("abort_reason") or "")
        if abort_reason.startswith(PREFLIGHT_ABORT_PREFIXES):
            return 2
        return 0
    except GameError as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
