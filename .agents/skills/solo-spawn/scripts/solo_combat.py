#!/usr/bin/env python3
"""Loop 1 (10 Hz) Solo Spawn NPC combat & skill-shot tracking script.

Supports dedicated combat weapons (`Needle`, turrets) and starter fallback to
`Cutting Laser` (`--allow-cutting-laser`) using `fire_weapon` + 10 Hz
finite-difference angular lead `aim_weapon` while maintaining engagement range,
capacitor floors, thermal safety, and Leap bailout on critical hull damage.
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

from aoo import GameError, call  # noqa: E402

ZERO_INPUT: dict[str, float] = {
    "pitch": 0.0,
    "yaw": 0.0,
    "roll": 0.0,
    "horizontal_strafe": 0.0,
    "vertical_strafe": 0.0,
    "brake": 0.0,
}

WEAPON_KEYWORDS = ("needle", "railgun", "stuttergun", "turret", "autocannon", "cannon", "blaster", "beam")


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


def _ensure_inflight(*, character: str | None, program: str | None, server: str | None, cli: str | None) -> None:
    view = _c("get_view", character=character, program=program, server=server, cli=cli)
    if view.get("view") != "inflight":
        _c("open_view", {"view": "inflight"}, character=character, program=program, server=server, cli=cli)
    try:
        _c("cast_abort", character=character, program=program, server=server, cli=cli)
    except GameError:
        pass
    try:
        _c("set_flight_input", ZERO_INPUT, character=character, program=program, server=server, cli=cli)
    except GameError:
        pass


def _pulse_repairer(modules: list[dict[str, Any]], *, character: str | None, program: str | None, server: str | None, cli: str | None) -> None:
    rep = next((m for m in modules if "repair" in str(m.get("type_name") or "").lower() and m.get("online")), None)
    if not rep:
        return
    try:
        _c("activate_module", {"module_id": rep["module_id"]}, character=character, program=program, server=server, cli=cli)
        time.sleep(0.2)
        _c("deactivate_module", {"module_id": rep["module_id"]}, character=character, program=program, server=server, cli=cli)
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
) -> None:
    try:
        ship = _c("get_ship_state", character=character, program=program, server=server, cli=cli)
        pos = ship.get("position") or [0.0, 0.0, 0.0]
        away = [1.0, 0.0, 0.0]
        if target_id:
            try:
                d = _c("get_direction", {"ball_id": target_id}, character=character, program=program, server=server, cli=cli)
                v = d.get("direction") or []
                if len(v) == 3:
                    mag = math.sqrt(v[0] ** 2 + v[1] ** 2 + v[2] ** 2) or 1.0
                    away = [-v[0] / mag, -v[1] / mag, -v[2] / mag]
            except GameError:
                pass
        pt = [pos[0] + away[0] * 100000.0, pos[1] + away[1] * 100000.0, pos[2] + away[2] * 100000.0]
        _c("fly_to", {"ball_id": 0, "x": pt[0], "y": pt[1], "z": pt[2], "distance": 100.0, "go_around": False}, character=character, program=program, server=server, cli=cli)
        leap = next((m for m in modules if str(m.get("type_name") or "").strip().lower() == "leap" and m.get("online")), None)
        if leap:
            _c("set_throttle", {"fraction": 1.0}, character=character, program=program, server=server, cli=cli)
            _c("activate_module", {"module_id": leap["module_id"]}, character=character, program=program, server=server, cli=cli)
            time.sleep(8.0)
            _c("deactivate_module", {"module_id": leap["module_id"]}, character=character, program=program, server=server, cli=cli)
    except GameError:
        pass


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
    use_thermal_salve: bool = False,
    lead_seconds: float = 0.0,
) -> tuple[int, dict[str, Any]]:
    _ensure_inflight(*[], character=character, program=program, server=server, cli=cli)

    mods = _c("list_modules", character=character, program=program, server=server, cli=cli).get("modules", [])
    weapon, is_cutting_laser = _select_weapon(mods, allow_cutting_laser=allow_cutting_laser)
    if not weapon:
        return 2, {"status": "no_weapon", "abort_reason": "No weapon fitted (pass --allow-cutting-laser for starter fallback)"}
    if not weapon.get("online"):
        _c("set_module_online", {"module_id": weapon["module_id"], "online": True}, character=character, program=program, server=server, cli=cli)
    if is_cutting_laser and not weapon.get("charge"):
        cargo = _c("list_cargo", character=character, program=program, server=server, cli=cli).get("items", [])
        lens = next((it for it in cargo if "lens" in str(it.get("type_name") or "").lower()), None)
        if not lens:
            return 2, {"status": "no_charge", "abort_reason": "Cutting Laser has no lens loaded"}
        _c("load_charge", {"module_id": weapon["module_id"], "type_id": lens["type_id"]}, character=character, program=program, server=server, cli=cli)

    weapon_id = weapon["module_id"]
    eff_engage_dist = engage_distance_m if engage_distance_m is not None else (2500.0 if is_cutting_laser else 16000.0)
    fire_max_dist = 9500.0 if is_cutting_laser else 24500.0

    start_t = time.monotonic()
    deadline = start_t + max_seconds
    kills: list[dict[str, Any]] = []
    firing = False
    paused_for_cap = False
    cool_until = 0.0
    fly_active = False
    last_hitting: bool | None = None
    target_id: str | None = None
    target_name: str = ""
    prev_vec: tuple[float, float, float] | None = None
    prev_vec_t: float = 0.0
    last_slow_poll = 0.0
    last_fly_issue = 0.0
    status = "timeout"
    abort_reason: str | None = None

    try:
        while time.monotonic() < deadline:
            now = time.monotonic()

            if now - last_slow_poll >= 1.0 or target_id is None:
                last_slow_poll = now
                temp = _c("get_temperature", character=character, program=program, server=server, cli=cli)
                int_k = float(temp.get("internal") or 0.0)
                overheat_at = float(temp.get("overheat_at") or 500.0)
                if temp.get("state") == "critical":
                    status = "overheated"
                    abort_reason = f"thermal critical int={int_k:.1f}K/{overheat_at:.0f}K"
                    break
                if temp.get("state") == "overheated" or int_k >= min(heat_abort_k, overheat_at):
                    shell = _c("get_shell_status", character=character, program=program, server=server, cli=cli)
                    heat_eff = next((e for e in (shell.get("effects") or []) if str(e.get("name") or "").lower() == "heat"), {})
                    if not heat_eff.get("immune"):
                        used_salve = False
                        if use_thermal_salve and int_k >= overheat_at - 10.0:
                            cargo = _c("list_cargo", character=character, program=program, server=server, cli=cli).get("items", [])
                            salve = next(
                                (i for i in cargo if i.get("type_id") == 95340 or "thermal salve" in str(i.get("type_name") or "").lower()),
                                None,
                            )
                            if salve:
                                _c("use_item", {"item_id": salve["item_id"]}, character=character, program=program, server=server, cli=cli)
                                _log("Used Thermal Salve for heat immunity")
                                used_salve = True
                        if not used_salve:
                            status = "overheated"
                            abort_reason = f"thermal limit int={int_k:.1f}K/{overheat_at:.0f}K"
                            break

                vitals = _c("get_vitals", character=character, program=program, server=server, cli=cli)
                cap = float(vitals.get("capacitor") or 0.0)
                hull_dmg = float(vitals.get("hull_damage") or 0.0)
                if hull_dmg >= bail_hull_damage:
                    status = "bailed_hull_damage"
                    abort_reason = f"hull_damage={hull_dmg:.0f} >= {bail_hull_damage:.0f}"
                    if firing:
                        try:
                            _c("stop_weapon", {"module_id": weapon_id}, character=character, program=program, server=server, cli=cli)
                        except GameError:
                            pass
                        firing = False
                    _bail_out(target_id, modules=mods, character=character, program=program, server=server, cli=cli)
                    break

                if firing and cap < cap_floor_gj:
                    try:
                        _c("stop_weapon", {"module_id": weapon_id}, character=character, program=program, server=server, cli=cli)
                    except GameError:
                        pass
                    firing = False
                    paused_for_cap = True
                    _log(f"Paused fire at cap={cap:.1f} GJ (<{cap_floor_gj:.0f} GJ)")
                elif paused_for_cap and cap >= cap_resume_gj:
                    paused_for_cap = False

                if firing:
                    try:
                        bs = _c("get_beam_state", {"module_id": weapon_id}, character=character, program=program, server=server, cli=cli)
                        heat_info = bs.get("heat") or {}
                        if heat_info.get("overheated"):
                            rel_s = float(heat_info.get("release_in_s") or 5.0)
                            _log(f"Weapon overheated; cooling {rel_s:.1f}s")
                            try:
                                _c("stop_weapon", {"module_id": weapon_id}, character=character, program=program, server=server, cli=cli)
                            except GameError:
                                pass
                            firing = False
                            cool_until = now + max(2.0, rel_s)
                        else:
                            hitting = bs.get("hitting")
                            if hitting != last_hitting:
                                _log(f"Beam hitting={hitting} hit_ball_id={bs.get('hit_ball_id')} last_damage_at={bs.get('last_damage_at')}")
                                last_hitting = hitting
                            if not bs.get("firing"):
                                firing = False
                    except GameError:
                        pass

                ships = _c("list_ships", character=character, program=program, server=server, cli=cli).get("ships", [])
                prio = _select_target(ships, max_range_m=max_search_range_m)
                if prio is None:
                    status = "cleared"
                    break

                cand_id = str(prio.get("ball_id") or "")
                if cand_id != target_id:
                    target_id = cand_id
                    target_name = str(prio.get("type_name") or prio.get("name") or cand_id)
                    prev_vec = None
                    if firing:
                        try:
                            _c("stop_weapon", {"module_id": weapon_id}, character=character, program=program, server=server, cli=cli)
                        except GameError:
                            pass
                        firing = False
                    _log(f"Engaging {target_name} ({target_id}) at {float(prio.get('distance') or 0):.0f} m")

            if not target_id:
                time.sleep(0.2)
                continue

            try:
                dir_res = _c("get_direction", {"ball_id": target_id}, character=character, program=program, server=server, cli=cli)
            except GameError as exc:
                if "unknown_object" in str(exc).lower():
                    _log(f"Destroyed {target_name} ({target_id})")
                    kills.append({"ball_id": target_id, "type_name": target_name, "elapsed_s": round(now - start_t, 1)})
                    target_id = None
                    prev_vec = None
                    firing = False
                    _pulse_repairer(mods, character=character, program=program, server=server, cli=cli)
                    continue
                raise

            dist = float(dir_res.get("distance") or 0.0)
            vec = dir_res.get("direction") or []
            if len(vec) != 3:
                time.sleep(0.1)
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

            if dist > eff_engage_dist + 500.0:
                if now - last_fly_issue >= 4.0:
                    last_fly_issue = now
                    try:
                        _c(
                            "fly_to",
                            {"ball_id": target_id, "distance": eff_engage_dist, "go_around": False},
                            character=character,
                            program=program,
                            server=server,
                            cli=cli,
                        )
                        fly_active = True
                    except GameError:
                        pass
            elif fly_active:
                fly_active = False
                try:
                    _c("stop", character=character, program=program, server=server, cli=cli)
                except GameError:
                    pass

            if not paused_for_cap and now >= cool_until and dist <= fire_max_dist:
                if not firing:
                    try:
                        _c(
                            "fire_weapon",
                            {"module_id": weapon_id, "x": aim_x, "y": aim_y, "z": aim_z},
                            character=character,
                            program=program,
                            server=server,
                            cli=cli,
                        )
                        firing = True
                    except GameError as exc:
                        low = str(exc).lower()
                        if "cooldown" in low:
                            time.sleep(0.12)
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
                        )
                    except GameError as exc:
                        low = str(exc).lower()
                        if "not_firing" in low:
                            firing = False
                        elif "unknown_object" in low:
                            kills.append({"ball_id": target_id, "type_name": target_name, "elapsed_s": round(now - start_t, 1)})
                            target_id = None
                            firing = False

            time.sleep(0.1)
    finally:
        if firing:
            try:
                _c("stop_weapon", {"module_id": weapon_id}, character=character, program=program, server=server, cli=cli)
            except GameError:
                pass
        try:
            _c("set_flight_input", ZERO_INPUT, character=character, program=program, server=server, cli=cli)
        except GameError:
            pass
        try:
            _c("stop", character=character, program=program, server=server, cli=cli)
        except GameError:
            pass

    final_vitals = _c("get_vitals", character=character, program=program, server=server, cli=cli)
    final_ships = _c("list_ships", character=character, program=program, server=server, cli=cli).get("ships", [])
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
        "weapon": weapon.get("type_name"),
        "is_cutting_laser": is_cutting_laser,
        "kills": kills,
        "kills_count": len(kills),
        "elapsed_s": round(time.monotonic() - start_t, 1),
        "hull_damage": final_vitals.get("hull_damage"),
        "armor_damage": final_vitals.get("armor_damage"),
        "shield": final_vitals.get("shield"),
        "remaining_hostiles": remaining_hostiles,
        "abort_reason": abort_reason,
    }


def main() -> int:
    parser = argparse.ArgumentParser(description="Loop 1 10 Hz Solo Spawn NPC combat script.")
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
    parser.add_argument("--use-thermal-salve", action="store_true", help="Auto-use Thermal Salve on overheat")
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
            use_thermal_salve=args.use_thermal_salve,
        )
        print(json.dumps(res, indent=2))
        return code
    except GameError as exc:
        print(json.dumps({"status": "error", "error": str(exc)}, indent=2))
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
