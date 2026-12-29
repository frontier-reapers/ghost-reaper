#!/usr/bin/env python3
"""Loop 1 (System Zero) guarded sublight transit script for EVE Frontier.

Prevents silent turn exits during sublight approaches and enforces strict
cost-benefit ETA caps plus real-time stall, thermal, and hostile guards:
- Evaluates ETA = max(0, dist - stop_distance) / max_speed before flying.
- Refuses sublight transits with ETA > 600 s unless --force-long is passed.
- Ensures `inflight` view and zeroed manual inputs (aborting blocking casts), and stops cleanly (`set_flight_input` zeroed + `stop()`) on arrival or abort.
- Monitors distance progress (stall detection), internal heat, and hostile
  locks at ~0.5 Hz until arrival or abort.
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
PILOT_SCRIPTS = REPO_ROOT / ".agents" / "skills" / "pilot" / "scripts"
sys.path.insert(0, str(PILOT_SCRIPTS))

from aoo import GameError, GhostSession, PlayerApproachTracker, call, safe_stop  # noqa: E402

ZERO_INPUT: dict[str, float] = {
    "pitch": 0.0,
    "yaw": 0.0,
    "roll": 0.0,
    "horizontal_strafe": 0.0,
    "vertical_strafe": 0.0,
    "brake": 0.0,
}

HARD_ETA_CAP_SECONDS = 600.0
_ACTIVE_SESSION: GhostSession | None = None


def _c(cmd: str, args: dict[str, Any] | None = None, *, character: str | None, program: str | None) -> dict[str, Any]:
    if _ACTIVE_SESSION is not None:
        return _ACTIVE_SESSION.call(cmd, args or {}, character=character, timeout=20.0)
    return call(cmd, args or {}, character=character, program=program, timeout=20.0)


_DEFAULT_C = _c


def _target_distance(
    *,
    ball_id: str | None,
    xyz: tuple[float, float, float] | None,
    character: str | None,
    program: str | None,
    ship_state: dict[str, Any] | None = None,
) -> float:
    if ball_id:
        d = _c("get_direction", {"ball_id": ball_id}, character=character, program=program)
        return float(d.get("distance") or 0.0)

    assert xyz is not None
    ship = ship_state or _c("get_ship_state", character=character, program=program)
    pos = ship.get("position") or [0.0, 0.0, 0.0]
    dx, dy, dz = xyz[0] - float(pos[0]), xyz[1] - float(pos[1]), xyz[2] - float(pos[2])
    return math.sqrt(dx * dx + dy * dy + dz * dz)


def _clear_cast_plot_if_suppressed(
    exc: GameError,
    *,
    character: str | None,
    program: str | None,
) -> bool:
    if "suppressed" not in str(exc).lower():
        return False
    try:
        st = _c("get_cast_status", character=character, program=program)
        if st.get("plotted"):
            _c("cast_abort", character=character, program=program)
            print("[sublight] Aborted active cast plot suppressing flight input", flush=True)
            return True
    except GameError:
        pass
    return False


def _hostile_alert(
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
            return f"{s.get('type_name') or 'Ship'} ({s.get('ball_id')}) locking/attacking at {float(s.get('distance') or 0.0):.0f} m"
    if player_abort_m > 0 or player_closing_m > 0:
        active_tracker = tracker if tracker is not None else PlayerApproachTracker()
        return active_tracker.check_ships(
            ships,
            character=character,
            player_abort_m=player_abort_m,
            player_closing_m=player_closing_m,
        )
    return None


def _is_no_ship_error(exc: GameError) -> bool:
    msg = str(exc).lower()
    return "no_ship" in msg or "you have no ship" in msg


def _stop_ship(*, character: str | None, program: str | None) -> None:
    safe_stop(lambda cmd, args=None: _c(cmd, args, character=character, program=program))


def _maybe_use_salve(shell: dict[str, Any], *, character: str | None, program: str | None) -> bool:
    heat_eff = next((e for e in (shell.get("effects") or []) if str(e.get("name") or "").lower() == "heat"), {})
    if heat_eff.get("immune"):
        return False
    if float(heat_eff.get("grace") or 0.0) < 0.45 and not heat_eff.get("triggered"):
        return False
    cargo = _c("list_cargo", character=character, program=program) or {}
    salve = next((it for it in (cargo.get("items") or []) if int(it.get("type_id") or 0) == 95340), None)
    if not salve or salve.get("item_id") is None:
        return False
    try:
        _c("use_item", {"item_id": salve["item_id"]}, character=character, program=program)
        print(f"[sublight] Used Thermal Salve ({salve['item_id']}) at grace={heat_eff.get('grace')}", flush=True)
        return True
    except GameError:
        return False


def sublight_transit(
    *,
    character: str | None,
    program: str | None,
    ball_id: str | None,
    xyz: tuple[float, float, float] | None,
    stop_distance: float,
    max_seconds: float,
    poll_interval: float,
    stall_seconds: float,
    heat_abort_k: float,
    go_around: bool,
    allow_overheated: bool,
    allow_hostiles: bool,
    force_long: bool,
    eta_check_only: bool,
    auto_salve: bool = True,
) -> tuple[int, dict[str, Any]]:
    global _ACTIVE_SESSION
    session_cm = GhostSession(character=character, program=program) if _c is _DEFAULT_C else None
    if session_cm is not None:
        _ACTIVE_SESSION = session_cm.__enter__()
    try:
        return _sublight_transit_impl(
            character=character,
            program=program,
            ball_id=ball_id,
            xyz=xyz,
            stop_distance=stop_distance,
            max_seconds=max_seconds,
            poll_interval=poll_interval,
            stall_seconds=stall_seconds,
            heat_abort_k=heat_abort_k,
            go_around=go_around,
            allow_overheated=allow_overheated,
            allow_hostiles=allow_hostiles,
            force_long=force_long,
            eta_check_only=eta_check_only,
            auto_salve=auto_salve,
        )
    finally:
        if session_cm is not None:
            _ACTIVE_SESSION = None
            session_cm.__exit__(None, None, None)


def _sublight_transit_impl(
    *,
    character: str | None,
    program: str | None,
    ball_id: str | None,
    xyz: tuple[float, float, float] | None,
    stop_distance: float,
    max_seconds: float,
    poll_interval: float,
    stall_seconds: float,
    heat_abort_k: float,
    go_around: bool,
    allow_overheated: bool,
    allow_hostiles: bool,
    force_long: bool,
    eta_check_only: bool,
    auto_salve: bool,
) -> tuple[int, dict[str, Any]]:
    ship = _c("get_ship_state", character=character, program=program)
    max_speed = float(ship.get("max_speed") or 45.0)
    if max_speed < 1.0:
        max_speed = 45.0

    init_dist = _target_distance(ball_id=ball_id, xyz=xyz, character=character, program=program, ship_state=ship)
    travel_m = max(0.0, init_dist - stop_distance)
    eta_s = travel_m / max_speed

    base_res: dict[str, Any] = {
        "target_ball_id": ball_id,
        "target_xyz": list(xyz) if xyz else None,
        "initial_distance_m": round(init_dist, 1),
        "stop_distance_m": round(stop_distance, 1),
        "max_speed_mps": round(max_speed, 2),
        "eta_s": round(eta_s, 1),
    }

    if init_dist <= stop_distance + 50.0:
        if not eta_check_only and float(ship.get("speed") or 0.0) >= 2.0:
            _stop_ship(character=character, program=program)
        return 0, {**base_res, "status": "arrived", "final_distance_m": round(init_dist, 1), "elapsed_s": 0.0}

    if eta_s > HARD_ETA_CAP_SECONDS and not force_long:
        res = {
            **base_res,
            "status": "eta_exceeded",
            "advice": (
                f"Sublight ETA {eta_s:.0f}s ({eta_s/60.0:.1f}m) exceeds {HARD_ETA_CAP_SECONDS:.0f}s cap; "
                "use Cast/Slingshot/Leap, choose a closer target, or execute a self-destruct reset."
            ),
        }
        return (0 if eta_check_only else 2), res

    if eta_check_only:
        return 0, {**base_res, "status": "eta_ok"}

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

    def _issue_fly_to() -> None:
        if ball_id:
            args: dict[str, Any] = {"ball_id": ball_id, "distance": stop_distance, "go_around": go_around}
        else:
            assert xyz is not None
            args = {"ball_id": 0, "x": xyz[0], "y": xyz[1], "z": xyz[2], "distance": stop_distance, "go_around": go_around}
        try:
            _c("fly_to", args, character=character, program=program)
        except GameError as exc:
            if _clear_cast_plot_if_suppressed(exc, character=character, program=program):
                _c("fly_to", args, character=character, program=program)
            else:
                raise

    effective_max = max_seconds if force_long else min(max_seconds, HARD_ETA_CAP_SECONDS)
    start_t = time.time()
    deadline = start_t + effective_max
    best_dist = init_dist
    last_progress_t = start_t
    reissued_after_drop = False
    dist = init_dist
    status = "timeout"
    abort_reason: str | None = None
    player_tracker = PlayerApproachTracker()

    print(
        f"[sublight] Starting transit dist={init_dist:.0f}m stop={stop_distance:.0f}m "
        f"max_speed={max_speed:.1f}m/s eta={eta_s:.0f}s go_around={go_around}",
        flush=True,
    )

    try:
        _issue_fly_to()
        while time.time() < deadline:
            time.sleep(poll_interval)
            now = time.time()

            if not allow_hostiles:
                alert = _hostile_alert(character=character, program=program, tracker=player_tracker)
                if alert:
                    status = "hostile_abort"
                    abort_reason = alert
                    break

            temp = _c("get_temperature", character=character, program=program)
            ext_k = float(temp.get("external") or 0.0)
            int_k = float(temp.get("internal") or 0.0)
            overheat_at = float(temp.get("overheat_at") or 500.0)
            if temp.get("state") == "critical":
                status = "overheated"
                abort_reason = f"critical temperature ext={ext_k:.1f}K int={int_k:.1f}K"
                break
            if not allow_overheated and (int_k >= min(heat_abort_k, overheat_at)):
                shell = _c("get_shell_status", character=character, program=program)
                salved = _maybe_use_salve(shell, character=character, program=program) if auto_salve else False
                heat_eff = next((e for e in (shell.get("effects") or []) if str(e.get("name") or "").lower() == "heat"), {})
                if not salved and (int_k >= heat_abort_k or heat_eff.get("triggered")):
                    status = "overheated"
                    abort_reason = f"thermal limit ext={ext_k:.1f}K int={int_k:.1f}K/{overheat_at:.0f}K triggered={heat_eff.get('triggered')}"
                    break

            ship_now = _c("get_ship_state", character=character, program=program)
            speed = float(ship_now.get("speed") or 0.0)
            dist = _target_distance(ball_id=ball_id, xyz=xyz, character=character, program=program, ship_state=ship_now)

            if dist <= stop_distance + 50.0:
                status = "arrived"
                break

            if dist <= best_dist - 20.0:
                best_dist = dist
                last_progress_t = now
                reissued_after_drop = False
            else:
                if speed < 2.0 and not reissued_after_drop:
                    fi = _c("get_flight_input", character=character, program=program)
                    if not (fi.get("guided") or {}).get("flight"):
                        print(f"[sublight] Guided flight dropped at dist={dist:.0f}m; re-issuing fly_to once", flush=True)
                        _issue_fly_to()
                        reissued_after_drop = True
                if now - last_progress_t >= stall_seconds:
                    status = "stalled"
                    abort_reason = f"no >=20m progress for {now - last_progress_t:.1f}s (dist={dist:.0f}m, speed={speed:.1f}m/s)"
                    break
    except GameError as exc:
        if _is_no_ship_error(exc):
            return 1, {**base_res, "status": "no_ship", "abort_reason": str(exc), "elapsed_s": round(time.time() - start_t, 1)}
        raise
    finally:
        _stop_ship(character=character, program=program)

    try:
        dist = _target_distance(ball_id=ball_id, xyz=xyz, character=character, program=program)
    except GameError:
        pass

    elapsed = round(time.time() - start_t, 1)
    result = {
        **base_res,
        "status": status,
        "final_distance_m": round(dist, 1),
        "elapsed_s": elapsed,
        "abort_reason": abort_reason,
    }
    return (0 if status == "arrived" else 1), result


def main() -> int:
    parser = argparse.ArgumentParser(description="Loop 1 guarded sublight transit script.")
    parser.add_argument("--character", default=None, help="Character name")
    parser.add_argument("--program", default=None, help="Paired ARMY OF ONE / Ghost Protocol program name")
    parser.add_argument("--ball-id", default=None, help="Exact 64-bit ball_id target")
    parser.add_argument("--x", type=float, default=None)
    parser.add_argument("--y", type=float, default=None)
    parser.add_argument("--z", type=float, default=None)
    parser.add_argument("--stop-distance", type=float, default=500.0, help="Desired final standoff (m)")
    parser.add_argument("--max-seconds", type=float, default=300.0, help="Max transit duration (s, capped at 600 unless --force-long)")
    parser.add_argument("--poll-interval", type=float, default=2.0, help="Telemetry poll interval (s)")
    parser.add_argument("--stall-seconds", type=float, default=25.0, help="Abort as stalled if no >=20m progress within this window (s)")
    parser.add_argument("--heat-abort-k", type=float, default=470.0, help="Internal kelvin threshold to abort before overheat")
    parser.add_argument("--no-go-around", action="store_true", help="Disable go_around obstacle avoidance (recommended inside Creche)")
    parser.add_argument("--allow-overheated", action="store_true", help="Allow transit above heat-abort-k (only abort at critical >=1500K)")
    parser.add_argument("--allow-hostiles", action="store_true", help="Do not abort when a ship targets/attacks you")
    parser.add_argument("--force-long", action="store_true", help="Override the 600s sublight ETA hard stop")
    parser.add_argument("--no-auto-salve", action="store_true", help="Disable automatic Thermal Salve use when heat grace >= 0.45")
    parser.add_argument("--eta-check-only", action="store_true", help="Compute distance/ETA and exit without flying")
    args = parser.parse_args()

    xyz = None
    if not args.ball_id:
        if args.x is None or args.y is None or args.z is None:
            parser.error("Provide --ball-id or all of --x --y --z")
        xyz = (args.x, args.y, args.z)

    try:
        code, res = sublight_transit(
            character=args.character,
            program=args.program,
            ball_id=args.ball_id,
            xyz=xyz,
            stop_distance=args.stop_distance,
            max_seconds=args.max_seconds,
            poll_interval=max(0.5, args.poll_interval),
            stall_seconds=max(5.0, args.stall_seconds),
            heat_abort_k=args.heat_abort_k,
            go_around=not args.no_go_around,
            allow_overheated=args.allow_overheated,
            allow_hostiles=args.allow_hostiles,
            force_long=args.force_long,
            eta_check_only=args.eta_check_only,
            auto_salve=not args.no_auto_salve,
        )
        print(json.dumps(res, indent=2))
        return code
    except GameError as exc:
        if _is_no_ship_error(exc):
            print(json.dumps({"status": "no_ship", "abort_reason": str(exc)}, indent=2))
            return 1
        print(f"ERROR: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
