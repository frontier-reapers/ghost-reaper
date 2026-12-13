#!/usr/bin/env python3
"""Loop 1 deep single-point borehole asteroid mining script for EVE Frontier.

Drills one fixed point on an asteroid (holding `(aim_x, aim_y, aim_z)` while
`hitting: true`) to penetrate outer crust into deeper, higher-value strata,
logging a chronological `ore_timeline` of every scooped chunk. Only probes a
tight micro-ring around the borehole if `hitting` remains `false` for several
consecutive ticks (punched through / face depleted).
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

ZERO_INPUT: dict[str, float] = {
    "pitch": 0.0,
    "yaw": 0.0,
    "roll": 0.0,
    "horizontal_strafe": 0.0,
    "vertical_strafe": 0.0,
    "brake": 0.0,
}

# Tight micro-offsets (m) around the primary borehole point if it punches through.
MICRO_OFFSETS: tuple[tuple[float, float, float], ...] = (
    (0.0, 0.0, 0.0),
    (35.0, 0.0, 0.0),
    (-35.0, 0.0, 0.0),
    (0.0, 35.0, 0.0),
    (0.0, -35.0, 0.0),
    (0.0, 0.0, 35.0),
    (0.0, 0.0, -35.0),
    (65.0, 35.0, 0.0),
    (-65.0, -35.0, 0.0),
)


def _c(
    cmd: str,
    args: dict[str, Any] | None = None,
    *,
    character: str | None,
    program: str | None,
    server: str | None = None,
    cli: str | None = None,
) -> dict[str, Any]:
    return call(cmd, args or {}, character=character, program=program, server=server, cli=cli, timeout=20.0)


def _log(msg: str) -> None:
    print(f"[bore] {msg}", file=sys.stderr, flush=True)


def _find_cutting_laser(character: str | None, program: str | None, server: str | None, cli: str | None) -> dict[str, Any]:
    mods = _c("list_modules", character=character, program=program, server=server, cli=cli).get("modules", [])
    for m in mods:
        if "cutting laser" in str(m.get("type_name") or "").lower():
            return m
    raise GameError("No Cutting Laser fitted on ship")


def _ensure_lens_loaded(
    laser: dict[str, Any],
    *,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
) -> bool:
    if laser.get("charge"):
        return True
    cargo = _c("list_cargo", character=character, program=program, server=server, cli=cli).get("items", [])
    for item in cargo:
        if "lens" in str(item.get("type_name") or "").lower():
            _c(
                "load_charge",
                {"module_id": laser["module_id"], "type_id": item["type_id"]},
                character=character,
                program=program,
                server=server,
                cli=cli,
            )
            _log(f"Loaded {item['type_name']} into Cutting Laser")
            return True
    return False


def _ensure_inflight_and_settle(*, character: str | None, program: str | None, server: str | None, cli: str | None) -> None:
    view = _c("get_view", character=character, program=program, server=server, cli=cli)
    if view.get("view") != "inflight":
        _c("open_view", {"view": "inflight"}, character=character, program=program, server=server, cli=cli)
    try:
        _c("set_flight_input", ZERO_INPUT, character=character, program=program, server=server, cli=cli)
    except GameError:
        pass
    ship = _c("get_ship_state", character=character, program=program, server=server, cli=cli)
    if float(ship.get("speed") or 0.0) >= 2.0:
        try:
            _c("stop", character=character, program=program, server=server, cli=cli)
        except GameError:
            pass
        for _ in range(15):
            time.sleep(0.5)
            ship = _c("get_ship_state", character=character, program=program, server=server, cli=cli)
            if float(ship.get("speed") or 0.0) < 2.0:
                break


def _wait_guided_done(*, character: str | None, program: str | None, server: str | None, cli: str | None, timeout_s: float = 120.0) -> str | None:
    deadline = time.time() + timeout_s
    while time.time() < deadline:
        fi = _c("get_flight_input", character=character, program=program, server=server, cli=cli)
        guided = fi.get("guided") or {}
        if not guided.get("flight"):
            return guided.get("last_end")
        time.sleep(1.0)
    try:
        _c("stop", character=character, program=program, server=server, cli=cli)
    except GameError:
        pass
    return "timeout"


def _position_standoff(
    ball_id: str,
    *,
    standoff_m: float,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
) -> float:
    d = _c("get_direction", {"ball_id": ball_id}, character=character, program=program, server=server, cli=cli)
    dist = float(d.get("distance") or 0.0)
    if 150.0 <= dist <= 1600.0:
        _log(f"Standoff already good: surface_dist={dist:.1f} m")
        return dist
    if dist > 1600.0:
        _log(f"Approaching asteroid {ball_id} from {dist:.1f} m to {standoff_m:.0f} m")
        _c(
            "fly_to",
            {"ball_id": ball_id, "distance": standoff_m, "go_around": True},
            character=character,
            program=program,
            server=server,
            cli=cli,
        )
        end_reason = _wait_guided_done(character=character, program=program, server=server, cli=cli)
        _log(f"Approach ended: {end_reason}")
        d2 = _c("get_direction", {"ball_id": ball_id}, character=character, program=program, server=server, cli=cli)
        return float(d2.get("distance") or dist)

    # Back off if inside 150 m envelope
    ship = _c("get_ship_state", character=character, program=program, server=server, cli=cli)
    pos = ship.get("position")
    vec = d.get("direction")
    centre_dist = float(d.get("centre_distance") or 600.0)
    if pos and vec:
        target_centre_dist = max(centre_dist - dist + standoff_m, centre_dist + 400.0)
        cx = pos[0] + vec[0] * centre_dist
        cy = pos[1] + vec[1] * centre_dist
        cz = pos[2] + vec[2] * centre_dist
        tx = cx - vec[0] * target_centre_dist
        ty = cy - vec[1] * target_centre_dist
        tz = cz - vec[2] * target_centre_dist
        _log(f"Backing off from {dist:.1f} m to ~{standoff_m:.0f} m")
        _c(
            "fly_to",
            {"ball_id": 0, "x": tx, "y": ty, "z": tz, "distance": 50.0, "go_around": False},
            character=character,
            program=program,
            server=server,
            cli=cli,
        )
        _wait_guided_done(character=character, program=program, server=server, cli=cli, timeout_s=45.0)
    d2 = _c("get_direction", {"ball_id": ball_id}, character=character, program=program, server=server, cli=cli)
    return float(d2.get("distance") or dist)


def _select_nearest_asteroid(*, character: str | None, program: str | None, server: str | None, cli: str | None) -> str:
    nearby = _c("list_nearby", {"category_ids": [25], "distance": 100000}, character=character, program=program, server=server, cli=cli)
    objs = nearby.get("objects") or []
    asteroids = [o for o in objs if o.get("group_id") == 5012 or "asteroid" in str(o.get("group_name") or "").lower()]
    pool = asteroids or objs
    if not pool:
        raise GameError("No nearby asteroids found within 100 km")
    pool.sort(key=lambda o: float(o.get("distance") or 1e12))
    chosen = pool[0]
    _log(f"Selected asteroid {chosen.get('name') or chosen.get('type_name')} ({chosen['ball_id']}) at {float(chosen.get('distance') or 0):.1f} m")
    return str(chosen["ball_id"])


def _cargo_snapshot(cargo: dict[str, Any]) -> dict[str, float]:
    totals: dict[str, float] = {}
    for item in cargo.get("items", []):
        name = str(item.get("type_name") or f"type_{item.get('type_id')}")
        totals[name] = totals.get(name, 0.0) + float(item.get("quantity") or 0.0)
    return totals


def _scoop_all_ore_drops(
    *,
    scooped_ids: set[str],
    elapsed_s: float,
    hit_streak: int,
    ore_timeline: list[dict[str, Any]],
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
) -> int:
    nearby = _c("list_nearby", {"distance": 2600}, character=character, program=program, server=server, cli=cli).get("objects", [])
    scooped_now = 0
    for obj in nearby:
        bid = str(obj.get("ball_id") or "")
        if not bid or bid in scooped_ids:
            continue
        dist = float(obj.get("distance") or 1e9)
        if dist > 2450.0:
            continue
        gname = str(obj.get("group_name") or "").lower()
        cat_name = str(obj.get("category_name") or "").lower()
        if gname in ("asteroid", "cuttable container debris", "cosmic anomaly", "modular", "conservator drone"):
            continue
        if cat_name in ("ship", "structure", "celestial"):
            continue
        if int(obj.get("group_id") or 0) in (5012, 5133, 4890, 226):
            continue
        tname = str(obj.get("type_name") or obj.get("name") or "")
        try:
            res = _c("take", {"ball_id": bid}, character=character, program=program, server=server, cli=cli)
            scooped_ids.add(bid)
            scooped_now += 1
            qty = res.get("quantity") or res.get("taken") or 1
            entry = {
                "elapsed_s": round(elapsed_s, 1),
                "type_name": tname,
                "ball_id": bid,
                "quantity": qty,
                "hit_streak": hit_streak,
            }
            ore_timeline.append(entry)
            _log(f"t={elapsed_s:.1f}s streak={hit_streak}: scooped {tname} qty={qty}")
        except GameError as exc:
            msg = str(exc).lower()
            if "not_takeable" in msg or "unknown_object" in msg:
                scooped_ids.add(bid)
    return scooped_now


def bore_mine(
    *,
    character: str | None = None,
    program: str | None = None,
    server: str | None = None,
    cli: str | None = None,
    target_ball_id: str | None = None,
    standoff_m: float = 650.0,
    aim_xyz: tuple[float, float, float] = (0.0, 0.0, 0.0),
    max_seconds: float = 180.0,
    cap_floor_gj: float = 75.0,
    cap_resume_gj: float = 130.0,
    poll_interval: float = 0.5,
    heat_abort_k: float = 470.0,
    cargo_reserve_m3: float = 10.0,
    allow_hostiles: bool = False,
) -> tuple[int, dict[str, Any]]:
    _ensure_inflight_and_settle(character=character, program=program, server=server, cli=cli)

    laser = _find_cutting_laser(character, program, server, cli)
    if not laser.get("online"):
        _c("set_module_online", {"module_id": laser["module_id"], "online": True}, character=character, program=program, server=server, cli=cli)
    if not _ensure_lens_loaded(laser, character=character, program=program, server=server, cli=cli):
        return 2, {"status": "no_lens", "abort_reason": "Cutting Laser has no charge and no lens in cargo"}
    laser_id = laser["module_id"]

    ball_id = target_ball_id or _select_nearest_asteroid(character=character, program=program, server=server, cli=cli)
    rock_analysis: dict[str, Any] | None = None
    try:
        rock_analysis = _c("get_rock_analysis", {"ball_id": ball_id}, character=character, program=program, server=server, cli=cli)
    except GameError:
        rock_analysis = None

    final_dist = _position_standoff(ball_id, standoff_m=standoff_m, character=character, program=program, server=server, cli=cli)

    start_cargo = _cargo_snapshot(_c("list_cargo", character=character, program=program, server=server, cli=cli))
    start_t = time.time()
    deadline = start_t + max_seconds
    run_start_unix = start_t - 1.0

    scooped_ids: set[str] = set()
    ore_timeline: list[dict[str, Any]] = []
    beam_held = False
    paused_for_cap = False
    cool_until = 0.0
    hit_streak = 0
    miss_streak = 0
    offset_idx = 0
    last_seq = 0
    last_drop_t = start_t
    last_diag_t = start_t
    abort_reason: str | None = None
    status = "completed"

    try:
        while time.time() < deadline:
            now = time.time()
            elapsed = now - start_t

            if not allow_hostiles:
                ships = _c("list_ships", character=character, program=program, server=server, cli=cli).get("ships", [])
                for s in ships:
                    if s.get("attacking_me") or s.get("targeting_me"):
                        status = "hostile_abort"
                        abort_reason = f"{s.get('type_name')} ({s.get('ball_id')}) locking/attacking at {float(s.get('distance') or 0):.0f}m"
                        break
                if abort_reason:
                    break

            temp = _c("get_temperature", character=character, program=program, server=server, cli=cli)
            int_k = float(temp.get("internal") or 0.0)
            ext_k = float(temp.get("external") or 0.0)
            overheat_at = float(temp.get("overheat_at") or 500.0)
            if temp.get("state") in ("overheated", "critical") or int_k >= min(heat_abort_k, overheat_at):
                status = "overheated"
                abort_reason = f"thermal limit ext={ext_k:.1f}K int={int_k:.1f}K/{overheat_at:.0f}K"
                break

            vitals = _c("get_vitals", character=character, program=program, server=server, cli=cli)
            cap = float(vitals.get("capacitor") or 0.0)
            cargo_free = float(vitals.get("cargo_capacity") or 0.0) - float(vitals.get("cargo_used") or 0.0)
            if cargo_free < cargo_reserve_m3:
                status = "cargo_reserve_reached"
                abort_reason = f"cargo free {cargo_free:.2f} m3 < reserve {cargo_reserve_m3:.1f} m3"
                break

            if beam_held and cap < cap_floor_gj:
                _log(f"Cap {cap:.1f} GJ < {cap_floor_gj:.0f} GJ; pausing beam")
                try:
                    _c("stop_mining", {"module_id": laser_id}, character=character, program=program, server=server, cli=cli)
                except GameError:
                    pass
                beam_held = False
                paused_for_cap = True
            elif paused_for_cap and cap >= cap_resume_gj:
                paused_for_cap = False

            if not beam_held and not paused_for_cap and now >= cool_until:
                cur_laser = _find_cutting_laser(character, program, server, cli)
                if not _ensure_lens_loaded(cur_laser, character=character, program=program, server=server, cli=cli):
                    status = "lens_depleted"
                    abort_reason = "Cutting Laser lens depleted and no spare lens in cargo"
                    break
                dx, dy, dz = MICRO_OFFSETS[offset_idx % len(MICRO_OFFSETS)]
                ax, ay, az = aim_xyz[0] + dx, aim_xyz[1] + dy, aim_xyz[2] + dz
                try:
                    _c(
                        "start_mining",
                        {"module_id": laser_id, "ball_id": ball_id, "x": ax, "y": ay, "z": az},
                        character=character,
                        program=program,
                        server=server,
                        cli=cli,
                    )
                    beam_held = True
                    miss_streak = 0
                    _log(f"Started borehole beam on {ball_id} aim=({ax:.1f}, {ay:.1f}, {az:.1f})")
                except GameError as exc:
                    low = str(exc).lower()
                    if "stopping" in low:
                        time.sleep(0.8)
                        continue
                    if "active" in low:
                        beam_held = True
                    else:
                        status = "start_failed"
                        abort_reason = str(exc)
                        break

            if beam_held:
                bs = _c(
                    "get_beam_state",
                    {"module_id": laser_id, "failures_since": last_seq},
                    character=character,
                    program=program,
                    server=server,
                    cli=cli,
                )
                if bs.get("last_seq"):
                    last_seq = int(bs["last_seq"])
                yields_nothing = False
                for f in bs.get("failures") or []:
                    if float(f.get("at") or 0.0) >= run_start_unix:
                        _log(f"Beam failure: {f}")
                        if "miningtargetyieldsnothing" in str(f.get("reason") or "").lower():
                            yields_nothing = True

                heat_info = bs.get("heat") or {}
                if heat_info.get("overheated"):
                    rel_s = float(heat_info.get("release_in_s") or 5.0)
                    _log(f"Laser overheated; cooling {rel_s:.1f}s")
                    try:
                        _c("stop_mining", {"module_id": laser_id}, character=character, program=program, server=server, cli=cli)
                    except GameError:
                        pass
                    beam_held = False
                    cool_until = time.time() + max(2.0, rel_s)
                    continue

                hitting = bs.get("hitting")
                if yields_nothing:
                    offset_idx += 1
                    dx, dy, dz = MICRO_OFFSETS[offset_idx % len(MICRO_OFFSETS)]
                    ax, ay, az = aim_xyz[0] + dx, aim_xyz[1] + dy, aim_xyz[2] + dz
                    try:
                        _c(
                            "aim_mining",
                            {"module_id": laser_id, "x": ax, "y": ay, "z": az},
                            character=character,
                            program=program,
                            server=server,
                            cli=cli,
                        )
                        _log(f"YieldsNothing; nudged borehole aim to ({ax:.1f}, {ay:.1f}, {az:.1f})")
                    except GameError:
                        beam_held = False
                    miss_streak = 0
                elif hitting is True:
                    hit_streak += 1
                    miss_streak = 0
                elif hitting is False:
                    miss_streak += 1
                    # Keep boring the exact same spot until >=4 consecutive misses (punched through)
                    if miss_streak >= 4:
                        offset_idx += 1
                        dx, dy, dz = MICRO_OFFSETS[offset_idx % len(MICRO_OFFSETS)]
                        ax, ay, az = aim_xyz[0] + dx, aim_xyz[1] + dy, aim_xyz[2] + dz
                        try:
                            _c(
                                "aim_mining",
                                {"module_id": laser_id, "x": ax, "y": ay, "z": az},
                                character=character,
                                program=program,
                                server=server,
                                cli=cli,
                            )
                            _log(f"Borehole missed 4x; nudged aim to ({ax:.1f}, {ay:.1f}, {az:.1f})")
                        except GameError:
                            beam_held = False
                        miss_streak = 0
                elif not bs.get("firing") and not bs.get("stopping"):
                    beam_held = False

                if now - last_drop_t >= 20.0 and now - last_diag_t >= 20.0:
                    last_diag_t = now
                    cur_laser = _find_cutting_laser(character, program, server, cli)
                    lens_hp = (cur_laser.get("charge") or {}).get("health")
                    _log(
                        f"beam state t={elapsed:.1f}s firing={bs.get('firing')} hitting={hitting} "
                        f"hit_ball_id={bs.get('hit_ball_id')} heat={heat_info.get('level')} cap={cap:.1f}GJ lens={lens_hp}"
                    )

            if _scoop_all_ore_drops(
                scooped_ids=scooped_ids,
                elapsed_s=elapsed,
                hit_streak=hit_streak,
                ore_timeline=ore_timeline,
                character=character,
                program=program,
                server=server,
                cli=cli,
            ) > 0:
                last_drop_t = now

            time.sleep(max(0.25, poll_interval))
    finally:
        if beam_held:
            try:
                _c("stop_mining", {"module_id": laser_id}, character=character, program=program, server=server, cli=cli)
            except GameError:
                pass
        # Final sweep of any remaining drops before exiting
        for _ in range(2):
            time.sleep(0.5)
            _scoop_all_ore_drops(
                scooped_ids=scooped_ids,
                elapsed_s=time.time() - start_t,
                hit_streak=hit_streak,
                ore_timeline=ore_timeline,
                character=character,
                program=program,
                server=server,
                cli=cli,
            )

    end_cargo = _cargo_snapshot(_c("list_cargo", character=character, program=program, server=server, cli=cli))
    cargo_delta = {
        k: round(end_cargo[k] - start_cargo.get(k, 0.0), 3)
        for k in end_cargo
        if end_cargo[k] - start_cargo.get(k, 0.0) > 1e-6
    }

    return (0 if status in ("completed", "cargo_reserve_reached") else 1), {
        "status": status,
        "target_ball_id": ball_id,
        "standoff_distance_m": round(final_dist, 1),
        "elapsed_s": round(time.time() - start_t, 1),
        "hit_ticks": hit_streak,
        "micro_offset_steps": offset_idx,
        "scoops_count": len(scooped_ids),
        "cargo_delta": cargo_delta,
        "ore_timeline": ore_timeline,
        "rock_analysis": rock_analysis,
        "abort_reason": abort_reason,
    }


def main() -> int:
    parser = argparse.ArgumentParser(description="Loop 1 single-spot deep borehole asteroid mining script.")
    parser.add_argument("--character", default=None, help="Character name")
    parser.add_argument("--program", default=None, help="Paired Ghost Protocol / ARMY OF ONE program name")
    parser.add_argument("--server", default=None, help="EVE Frontier server (stillness|liminality)")
    parser.add_argument("--cli", default=None, help="Explicit CLI binary path")
    parser.add_argument("--target-ball-id", default=None, help="Exact 64-bit asteroid ball_id")
    parser.add_argument("--standoff-m", type=float, default=650.0, help="Mining surface standoff (m)")
    parser.add_argument("--aim-x", type=float, default=0.0, help="Fixed aim offset X (m)")
    parser.add_argument("--aim-y", type=float, default=0.0, help="Fixed aim offset Y (m)")
    parser.add_argument("--aim-z", type=float, default=0.0, help="Fixed aim offset Z (m)")
    parser.add_argument("--max-seconds", type=float, default=180.0, help="Max borehole duration (s)")
    parser.add_argument("--cap-floor", type=float, default=75.0, help="Capacitor pause floor (GJ)")
    parser.add_argument("--cap-resume", type=float, default=130.0, help="Capacitor resume floor (GJ)")
    parser.add_argument("--poll-interval", type=float, default=0.5, help="Beam/scoop poll interval (s)")
    parser.add_argument("--heat-abort-k", type=float, default=470.0, help="Internal kelvin abort threshold")
    parser.add_argument("--cargo-reserve-m3", type=float, default=10.0, help="Keep at least this many m3 free")
    parser.add_argument("--allow-hostiles", action="store_true", help="Do not abort if hostiles lock")
    args = parser.parse_args()

    try:
        code, res = bore_mine(
            character=args.character,
            program=args.program,
            server=args.server,
            cli=args.cli,
            target_ball_id=args.target_ball_id,
            standoff_m=args.standoff_m,
            aim_xyz=(args.aim_x, args.aim_y, args.aim_z),
            max_seconds=args.max_seconds,
            cap_floor_gj=args.cap_floor,
            cap_resume_gj=args.cap_resume,
            poll_interval=args.poll_interval,
            heat_abort_k=args.heat_abort_k,
            cargo_reserve_m3=args.cargo_reserve_m3,
            allow_hostiles=args.allow_hostiles,
        )
        print(json.dumps(res, indent=2))
        return code
    except GameError as exc:
        print(json.dumps({"status": "error", "error": str(exc)}, indent=2))
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
