#!/usr/bin/env python3
"""Loop 1 (System Zero) guarded docking & assembly-merge script for EVE Frontier.

Automates the full Cycle 8 docking lifecycle via ARMY OF ONE / Ghost Protocol:
- Pre-flight checks (propulsion readiness, hostiles, thermal safety, ETA cap).
- Guarded sublight approach into `<= 250 m` dock range (`<= 50 m` for merges).
- `not_a_port` marker redirect (`port_ball_id`) and `list_dock_ports` lane inspection.
- Auto-dock with fallback to pinned `(ship_port, target_port)` pairs when a
  recessed clamp stalls or a straight-line approach ends `blocked`.
- Safe post-dock actions: `get_merge_preview` + `merge_section`, `get_dock_services`,
  `refuel_at_dock`, `list_dock_hold` + `take_from_dock`, and clean `--undock`.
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

HARD_ETA_CAP_SECONDS = 600.0
DOCK_RANGE_METERS = 250.0

KNOWN_ERROR_CODES: tuple[str, ...] = (
    "not_a_port",
    "NotDockable",
    "NoShipPorts",
    "NoPortFits",
    "PortPairBlocked",
    "port_not_ready",
    "DockingModeRefused",
    "DockControlsNotSupported",
    "too_far",
    "docked",
    "not_docked",
    "MagnetCaptured",
    "dock_revoked",
    "not_settled",
    "leap_engaged",
    "no_ship",
    "suppressed",
    "system_loading",
)


def _log(msg: str) -> None:
    print(f"[dock] {msg}", file=sys.stderr, flush=True)


def _c(
    cmd: str,
    args: dict[str, Any] | None = None,
    *,
    character: str | None = None,
    program: str | None = None,
    server: str | None = None,
    cli: str | None = None,
    timeout: float = 25.0,
) -> dict[str, Any]:
    return call(
        cmd,
        args or {},
        character=character,
        program=program,
        server=server,
        cli=cli,
        timeout=timeout,
    )


def _extract_error_detail(exc: GameError) -> tuple[str, dict[str, Any]]:
    """Extract normalized error code and detail dict from a GameError."""
    raw = exc.data if isinstance(exc.data, dict) else {}
    err_obj = raw.get("error") if isinstance(raw.get("error"), dict) else raw
    detail: dict[str, Any] = {}
    if isinstance(err_obj.get("data"), dict):
        detail.update(err_obj["data"])
    if isinstance(raw.get("data"), dict):
        for k, v in raw["data"].items():
            detail.setdefault(k, v)
    for key in ("code", "game_reason", "reason", "port_ball_id", "detail"):
        if key in err_obj and key not in detail:
            detail[key] = err_obj[key]
        if key in raw and key not in detail:
            detail[key] = raw[key]
    if isinstance(detail.get("detail"), dict):
        nested = detail["detail"]
        for k, v in nested.items():
            detail.setdefault(k, v)

    msg = str(exc)
    candidates: list[str] = []
    for key in ("game_reason", "code", "reason"):
        val = detail.get(key)
        if isinstance(val, str) and val.strip():
            candidates.append(val.strip())
    candidates.append(msg)

    matched_code = ""
    for text in candidates:
        for known in KNOWN_ERROR_CODES:
            if known.lower() in text.lower():
                matched_code = known
                break
        if matched_code:
            break

    if not matched_code:
        for key in ("game_reason", "code", "reason"):
            val = detail.get(key)
            if isinstance(val, str) and val.strip():
                matched_code = val.strip()
                break
        if not matched_code:
            matched_code = msg

    return matched_code, detail


def _is_no_ship_error(exc: GameError) -> bool:
    code, _ = _extract_error_detail(exc)
    msg = str(exc).lower()
    return code == "no_ship" or "no_ship" in msg or "you have no ship" in msg


def _parse_port_spec(spec: str) -> list[str]:
    """Parse 'section_id:connector_id' or 'section_id,connector_id' into [str, str]."""
    raw = spec.strip()
    sep = ":" if ":" in raw else ("," if "," in raw else "")
    if not sep:
        raise ValueError(f"Invalid port spec {spec!r}; expected '<section_id>:<connector_id>'")
    parts = [p.strip() for p in raw.split(sep)]
    if len(parts) != 2 or not parts[0] or not parts[1]:
        raise ValueError(f"Invalid port spec {spec!r}; expected '<section_id>:<connector_id>'")
    for part in parts:
        if not part.lstrip("-").isdigit():
            raise ValueError(f"Port IDs must be integer strings, got {part!r}")
    return [parts[0], parts[1]]


def _extract_port_id(port: dict[str, Any]) -> list[str] | None:
    if isinstance(port.get("port"), (list, tuple)) and len(port["port"]) == 2:
        return [str(port["port"][0]), str(port["port"][1])]
    if "section_id" in port and "connector_id" in port:
        return [str(port["section_id"]), str(port["connector_id"])]
    return None


def _normalize_lanes(ports_resp: dict[str, Any]) -> dict[str, dict[str, list[dict[str, Any]]]]:
    """Normalize list_dock_ports response into {lane: {'ship': [...], 'target': [...]}}."""
    out: dict[str, dict[str, list[dict[str, Any]]]] = {}

    def _add_lane(name: str, entry: Any) -> None:
        if not isinstance(entry, dict):
            return
        ship_list = entry.get("ship")
        if not isinstance(ship_list, list):
            ship_list = entry.get("ship_ports")
        target_list = entry.get("target")
        if not isinstance(target_list, list):
            target_list = entry.get("target_ports")
        out[name] = {
            "ship": [p for p in (ship_list or []) if isinstance(p, dict)],
            "target": [p for p in (target_list or []) if isinstance(p, dict)],
        }

    lanes = ports_resp.get("lanes")
    if isinstance(lanes, dict):
        for lane_name, entry in lanes.items():
            _add_lane(str(lane_name), entry)
    elif isinstance(lanes, list):
        for entry in lanes:
            if isinstance(entry, dict):
                lane_name = str(entry.get("kind") or entry.get("name") or entry.get("lane") or "dock")
                _add_lane(lane_name, entry)

    for lane_name in ("dock", "quay", "connect"):
        if lane_name not in out and isinstance(ports_resp.get(lane_name), dict):
            _add_lane(lane_name, ports_resp[lane_name])

    if not out and (isinstance(ports_resp.get("ship_ports"), list) or isinstance(ports_resp.get("target_ports"), list)):
        _add_lane("dock", ports_resp)

    return out


def _candidate_port_pairs(
    lanes_map: dict[str, dict[str, list[dict[str, Any]]]],
    preferred_lane: str | None = None,
) -> tuple[list[tuple[str, list[str], list[str]]], list[str]]:
    """Return ready (lane, ship_port, target_port) pairs and offline ship port descriptions."""
    if preferred_lane:
        lane_order = [preferred_lane] if preferred_lane in lanes_map else []
    else:
        lane_order = [l for l in ("dock", "quay", "connect") if l in lanes_map]
        for l in lanes_map:
            if l not in lane_order:
                lane_order.append(l)

    pairs: list[tuple[str, list[str], list[str]]] = []
    offline_ports: list[str] = []

    for lane_name in lane_order:
        lane_data = lanes_map.get(lane_name) or {}
        ship_ports = lane_data.get("ship") or []
        target_ports = lane_data.get("target") or []

        ready_ships: list[list[str]] = []
        for sp in ship_ports:
            pid = _extract_port_id(sp)
            if not pid:
                continue
            mark = str(sp.get("mark") or "ready").lower()
            if mark == "ready":
                ready_ships.append(pid)
            elif mark == "offline":
                facing = sp.get("facing") or "?"
                offline_ports.append(f"{lane_name}:{pid[0]}:{pid[1]} (facing={facing})")

        ready_targets: list[list[str]] = []
        for tp in target_ports:
            pid = _extract_port_id(tp)
            if not pid:
                continue
            mark = str(tp.get("mark") or "ready").lower()
            if mark == "ready":
                ready_targets.append(pid)

        for sp_id in ready_ships:
            for tp_id in ready_targets:
                pairs.append((lane_name, sp_id, tp_id))

    return pairs, offline_ports


def _clear_cast_plot_if_suppressed(
    exc: GameError,
    *,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
) -> bool:
    code, _ = _extract_error_detail(exc)
    if code != "suppressed" and "suppressed" not in str(exc).lower():
        return False
    try:
        st = _c("get_cast_status", character=character, program=program, server=server, cli=cli)
        if st.get("plotted"):
            _c("cast_abort", character=character, program=program, server=server, cli=cli)
            _log("Aborted active cast plot suppressing flight input")
            return True
    except GameError:
        pass
    return False


def _clear_leap_if_engaged(
    exc: GameError,
    *,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
) -> bool:
    code, _ = _extract_error_detail(exc)
    if code != "leap_engaged" and "leap_engaged" not in str(exc).lower():
        return False
    deactivated = False
    try:
        mods = _c("list_modules", character=character, program=program, server=server, cli=cli).get("modules", [])
        for mod in mods:
            tname = str(mod.get("type_name") or "").strip().lower()
            if (tname == "leap" or tname.startswith("leap ")) and "booster" not in tname and mod.get("active"):
                _c(
                    "deactivate_module",
                    {"module_id": mod.get("module_id")},
                    character=character,
                    program=program,
                    server=server,
                    cli=cli,
                )
                deactivated = True
    except GameError:
        pass
    if not deactivated:
        try:
            _c("stop", character=character, program=program, server=server, cli=cli)
            deactivated = True
        except GameError:
            pass
    if deactivated:
        _log("Released engaged Leap before flight")
    return deactivated


def _ensure_inflight_and_zero(
    *,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
) -> None:
    view = _c("get_view", character=character, program=program, server=server, cli=cli)
    if view.get("view") != "inflight":
        _c("open_view", {"view": "inflight"}, character=character, program=program, server=server, cli=cli)
    try:
        _c("set_flight_input", ZERO_INPUT, character=character, program=program, server=server, cli=cli)
    except GameError as exc:
        if _clear_cast_plot_if_suppressed(exc, character=character, program=program, server=server, cli=cli):
            try:
                _c("set_flight_input", ZERO_INPUT, character=character, program=program, server=server, cli=cli)
            except GameError:
                pass


def _stop_ship(
    *,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
) -> None:
    try:
        _c("set_flight_input", ZERO_INPUT, character=character, program=program, server=server, cli=cli)
    except GameError:
        pass
    try:
        _c("stop", character=character, program=program, server=server, cli=cli)
    except GameError:
        pass


def _safe_cancel_docking(
    *,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
) -> tuple[bool, str | None]:
    try:
        res = _c("cancel_docking", character=character, program=program, server=server, cli=cli)
        return bool(res.get("cancelled", True)), None
    except GameError as exc:
        code, _ = _extract_error_detail(exc)
        if code == "MagnetCaptured":
            return False, "magnet_captured"
        return False, code


def _hostile_alert(
    *,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
) -> str | None:
    ships = _c("list_ships", character=character, program=program, server=server, cli=cli).get("ships", [])
    for s in ships:
        if s.get("attacking_me") or s.get("targeting_me"):
            return (
                f"{s.get('type_name') or 'Ship'} ({s.get('ball_id')}) "
                f"locking/attacking at {float(s.get('distance') or 0.0):.0f} m"
            )
    return None


def _thermal_alert(
    *,
    heat_abort_k: float,
    allow_overheated: bool,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
) -> str | None:
    temp = _c("get_temperature", character=character, program=program, server=server, cli=cli)
    ext_k = float(temp.get("external") or 0.0)
    int_k = float(temp.get("internal") or 0.0)
    overheat_at = float(temp.get("overheat_at") or 500.0)
    if temp.get("state") == "critical":
        return f"critical temperature ext={ext_k:.1f}K int={int_k:.1f}K"
    if not allow_overheated and int_k >= min(heat_abort_k, overheat_at):
        shell = _c("get_shell_status", character=character, program=program, server=server, cli=cli)
        heat_eff = next((e for e in (shell.get("effects") or []) if str(e.get("name") or "").lower() == "heat"), {})
        if int_k >= heat_abort_k or heat_eff.get("triggered"):
            return f"thermal limit ext={ext_k:.1f}K int={int_k:.1f}K/{overheat_at:.0f}K triggered={heat_eff.get('triggered')}"
    return None


def _issue_fly_to(
    *,
    ball_id: str,
    distance: float,
    go_around: bool,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
) -> None:
    args: dict[str, Any] = {"ball_id": ball_id, "distance": distance, "go_around": go_around}
    for _ in range(2):
        try:
            _c("fly_to", args, character=character, program=program, server=server, cli=cli)
            return
        except GameError as exc:
            if _clear_cast_plot_if_suppressed(exc, character=character, program=program, server=server, cli=cli):
                continue
            if _clear_leap_if_engaged(exc, character=character, program=program, server=server, cli=cli):
                continue
            raise


def _approach_into_range(
    *,
    ball_id: str,
    approach_distance: float,
    max_speed: float,
    max_seconds: float,
    poll_interval: float,
    stall_seconds: float,
    heat_abort_k: float,
    go_around: bool,
    allow_overheated: bool,
    allow_hostiles: bool,
    force_long: bool,
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
) -> tuple[str | None, float, str | None]:
    """Approach target into dock range. Returns (failure_status, final_dist, reason)."""
    dir_info = _c("get_direction", {"ball_id": ball_id}, character=character, program=program, server=server, cli=cli)
    init_dist = float(dir_info.get("distance") or 0.0)
    if init_dist <= min(approach_distance + 25.0, DOCK_RANGE_METERS - 10.0):
        return None, init_dist, None

    eta_s = max(0.0, init_dist - approach_distance) / max(1.0, max_speed)
    if init_dist > DOCK_RANGE_METERS and eta_s > HARD_ETA_CAP_SECONDS and not force_long:
        return (
            "eta_exceeded",
            init_dist,
            f"Sublight ETA {eta_s:.0f}s ({eta_s/60.0:.1f}m) exceeds {HARD_ETA_CAP_SECONDS:.0f}s cap; use Cast/Leap or --force-long.",
        )

    _ensure_inflight_and_zero(character=character, program=program, server=server, cli=cli)
    current_go_around = go_around
    retried_go_around = False
    _log(f"Approaching {ball_id} from {init_dist:.0f}m to {approach_distance:.0f}m (eta={eta_s:.0f}s, go_around={current_go_around})")
    _issue_fly_to(
        ball_id=ball_id,
        distance=approach_distance,
        go_around=current_go_around,
        character=character,
        program=program,
        server=server,
        cli=cli,
    )

    start_t = time.time()
    deadline = start_t + (max_seconds if force_long else min(max_seconds, HARD_ETA_CAP_SECONDS))
    best_dist = init_dist
    last_progress_t = start_t
    dist = init_dist

    while time.time() < deadline:
        time.sleep(poll_interval)
        now = time.time()

        if not allow_hostiles:
            alert = _hostile_alert(character=character, program=program, server=server, cli=cli)
            if alert:
                _stop_ship(character=character, program=program, server=server, cli=cli)
                return "hostile_abort", dist, alert

        therm = _thermal_alert(
            heat_abort_k=heat_abort_k,
            allow_overheated=allow_overheated,
            character=character,
            program=program,
            server=server,
            cli=cli,
        )
        if therm:
            _stop_ship(character=character, program=program, server=server, cli=cli)
            return "overheated", dist, therm

        d = _c("get_direction", {"ball_id": ball_id}, character=character, program=program, server=server, cli=cli)
        dist = float(d.get("distance") or 0.0)
        if dist <= min(approach_distance + 25.0, DOCK_RANGE_METERS - 10.0):
            return None, dist, None

        fi = _c("get_flight_input", character=character, program=program, server=server, cli=cli)
        guided = fi.get("guided") or {}
        last_end = str(guided.get("last_end") or "")
        if guided.get("flight") is None and last_end:
            low_end = last_end.lower()
            if low_end.startswith("arrived: in dock range"):
                return None, dist, None
            if "propulsion blocked" in low_end:
                _stop_ship(character=character, program=program, server=server, cli=cli)
                return "cannot_move", dist, last_end
            if low_end.startswith("blocked") or low_end.startswith("timed out"):
                if not current_go_around and not retried_go_around:
                    retried_go_around = True
                    current_go_around = True
                    _log(f"Approach ended ({last_end}); retrying with go_around=True")
                    _issue_fly_to(
                        ball_id=ball_id,
                        distance=approach_distance,
                        go_around=True,
                        character=character,
                        program=program,
                        server=server,
                        cli=cli,
                    )
                    last_progress_t = now
                    continue
                if dist <= DOCK_RANGE_METERS - 10.0:
                    return None, dist, None
                _stop_ship(character=character, program=program, server=server, cli=cli)
                return "approach_blocked", dist, last_end

        if dist <= best_dist - 15.0:
            best_dist = dist
            last_progress_t = now
        elif now - last_progress_t >= stall_seconds:
            if not current_go_around and not retried_go_around:
                retried_go_around = True
                current_go_around = True
                _log(f"Approach stalled at {dist:.0f}m; retrying with go_around=True")
                _issue_fly_to(
                    ball_id=ball_id,
                    distance=approach_distance,
                    go_around=True,
                    character=character,
                    program=program,
                    server=server,
                    cli=cli,
                )
                last_progress_t = now
                continue
            if dist <= DOCK_RANGE_METERS - 10.0:
                return None, dist, None
            _stop_ship(character=character, program=program, server=server, cli=cli)
            return "stalled", dist, f"No >=15m progress for {now - last_progress_t:.1f}s at dist={dist:.0f}m"

    _stop_ship(character=character, program=program, server=server, cli=cli)
    if dist <= DOCK_RANGE_METERS - 10.0:
        return None, dist, None
    return "timeout", dist, f"Approach exceeded {max_seconds:.0f}s at dist={dist:.0f}m"


def undock_ship(
    *,
    character: str | None = None,
    program: str | None = None,
    server: str | None = None,
    cli: str | None = None,
    undock_timeout: float = 20.0,
    poll_interval: float = 0.5,
) -> tuple[int, dict[str, Any]]:
    """Cleanly undock from any Creation and restore inflight view + zero flight input."""
    st = _c("get_dock_status", character=character, program=program, server=server, cli=cli)
    if not st.get("docked") and not st.get("docking_mode"):
        _ensure_inflight_and_zero(character=character, program=program, server=server, cli=cli)
        return 0, {"status": "already_undocked", "dock_status": st}

    if st.get("docking_mode") and not st.get("docked"):
        cancelled, cancel_err = _safe_cancel_docking(character=character, program=program, server=server, cli=cli)
        if cancelled:
            _ensure_inflight_and_zero(character=character, program=program, server=server, cli=cli)
            return 0, {"status": "undocked", "cancelled_pending_dock": True}
        if cancel_err == "magnet_captured":
            _log("Magnet already captured; waiting briefly before calling undock")

    prev_target = st.get("target_id")
    try:
        _c("undock", character=character, program=program, server=server, cli=cli)
    except GameError as exc:
        code, _ = _extract_error_detail(exc)
        if code == "not_docked":
            _ensure_inflight_and_zero(character=character, program=program, server=server, cli=cli)
            return 0, {"status": "already_undocked"}
        raise

    deadline = time.time() + max(2.0, undock_timeout)
    final_st = st
    while time.time() < deadline:
        time.sleep(max(0.25, min(poll_interval, 1.0)))
        final_st = _c("get_dock_status", character=character, program=program, server=server, cli=cli)
        if not final_st.get("docked") and not final_st.get("docking_mode"):
            break

    if final_st.get("docked"):
        return 1, {"status": "undock_timeout", "previous_target_id": prev_target, "dock_status": final_st}

    time.sleep(1.0)
    _ensure_inflight_and_zero(character=character, program=program, server=server, cli=cli)
    return 0, {"status": "undocked", "previous_target_id": prev_target, "dock_status": final_st}


def _execute_post_dock_actions(
    *,
    target_id: str,
    merge_preview: bool,
    merge: bool,
    allow_shed: bool,
    list_services: bool,
    refuel: bool,
    fuel_type_id: int,
    fuel_amount: int,
    take_all: bool,
    base_res: dict[str, Any],
    character: str | None,
    program: str | None,
    server: str | None,
    cli: str | None,
) -> tuple[int, dict[str, Any]]:
    res = dict(base_res)

    if merge_preview or merge:
        preview = _c(
            "get_merge_preview",
            {"ball_id": target_id},
            character=character,
            program=program,
            server=server,
            cli=cli,
        )
        res["merge_preview"] = preview
        if merge:
            if not preview.get("mergeable"):
                return 2, {
                    **res,
                    "status": "merge_refused",
                    "abort_reason": preview.get("refusal_text") or preview.get("refusal") or "Merge not allowed",
                }
            shed = preview.get("shed_section_ids") or []
            if shed and not allow_shed:
                return 2, {
                    **res,
                    "status": "merge_would_shed_sections",
                    "shed_section_ids": shed,
                    "advice": "Pass --allow-shed to confirm merging despite shed sections.",
                }
            merge_res = _c(
                "merge_section",
                {"ball_id": target_id},
                character=character,
                program=program,
                server=server,
                cli=cli,
            )
            res["merge_result"] = merge_res
            res["status"] = "merged"
            return 0, res

    if list_services or refuel or take_all:
        services = _c("get_dock_services", character=character, program=program, server=server, cli=cli)
        res["services"] = services

        if refuel:
            refuel_res: dict[str, Any] | None = None
            for attempt in range(2):
                try:
                    refuel_res = _c(
                        "refuel_at_dock",
                        {"type_id": fuel_type_id, "amount": fuel_amount},
                        character=character,
                        program=program,
                        server=server,
                        cli=cli,
                        timeout=35.0,
                    )
                    break
                except GameError as exc:
                    code, detail = _extract_error_detail(exc)
                    if code == "not_settled" and attempt == 0:
                        time.sleep(2.0)
                        continue
                    if code == "dock_revoked":
                        return 1, {
                            **res,
                            "status": "dock_revoked",
                            "abort_reason": detail.get("game_reason") or str(exc),
                        }
                    if code == "tank_full":
                        refuel_res = {"status": "tank_full"}
                        break
                    raise
            res["refuel_result"] = refuel_res

        if take_all:
            hold = _c("list_dock_hold", character=character, program=program, server=server, cli=cli)
            res["dock_hold"] = hold
            items = hold.get("items") or hold.get("contents") or []
            if items:
                res["take_result"] = _c(
                    "take_from_dock",
                    {"item_id": 0},
                    character=character,
                    program=program,
                    server=server,
                    cli=cli,
                )
            else:
                res["take_result"] = {"taken": 0, "reason": "hold_empty"}

    return 0, res


def dock_assembly(
    *,
    ball_id: str,
    character: str | None = None,
    program: str | None = None,
    server: str | None = None,
    cli: str | None = None,
    inspect_ports: bool = False,
    lane: str | None = None,
    ship_port: list[str] | None = None,
    target_port: list[str] | None = None,
    approach_distance: float | None = None,
    max_seconds: float = 240.0,
    poll_interval: float = 1.0,
    stall_seconds: float = 25.0,
    dock_stall_seconds: float = 20.0,
    max_attempts: int = 3,
    heat_abort_k: float = 470.0,
    go_around: bool = True,
    allow_overheated: bool = False,
    allow_hostiles: bool = False,
    force_long: bool = False,
    undock_first: bool = False,
    merge_preview: bool = False,
    merge: bool = False,
    allow_shed: bool = False,
    list_services: bool = False,
    refuel: bool = False,
    fuel_type_id: int = 0,
    fuel_amount: int = 0,
    take_all: bool = False,
) -> tuple[int, dict[str, Any]]:
    """Approach, discover/select ports, dock (with fallback port pinning), and run post-dock actions."""
    target_id = str(ball_id)
    eff_approach_dist = approach_distance if approach_distance is not None else (50.0 if (lane == "connect" or merge or merge_preview) else 150.0)
    eff_approach_dist = max(10.0, min(eff_approach_dist, 230.0))

    start_t = time.time()
    base_res: dict[str, Any] = {
        "requested_ball_id": str(ball_id),
        "target_ball_id": target_id,
        "lane": lane,
    }

    st = _c("get_dock_status", character=character, program=program, server=server, cli=cli)
    if st.get("docked"):
        docked_target = str(st.get("target_id") or "")
        if docked_target == target_id:
            if inspect_ports:
                return 0, {**base_res, "status": "already_docked", "dock_status": st}
            return _execute_post_dock_actions(
                target_id=target_id,
                merge_preview=merge_preview,
                merge=merge,
                allow_shed=allow_shed,
                list_services=list_services,
                refuel=refuel,
                fuel_type_id=fuel_type_id,
                fuel_amount=fuel_amount,
                take_all=take_all,
                base_res={**base_res, "status": "already_docked", "dock_status": st, "elapsed_s": 0.0},
                character=character,
                program=program,
                server=server,
                cli=cli,
            )
        if undock_first:
            ucode, ures = undock_ship(character=character, program=program, server=server, cli=cli, poll_interval=poll_interval)
            if ucode != 0:
                return ucode, {**base_res, "status": "undock_failed", "undock_result": ures}
        else:
            return 2, {
                **base_res,
                "status": "already_docked_elsewhere",
                "docked_target_id": docked_target,
                "advice": "Pass --undock-first or run with --undock before docking at a new target.",
            }

    ship = _c("get_ship_state", character=character, program=program, server=server, cli=cli)
    max_speed = float(ship.get("max_speed") or 0.0)
    if max_speed < 0.5:
        return 2, {
            **base_res,
            "status": "cannot_move",
            "max_speed_mps": max_speed,
            "advice": "Ship has no propulsion/top speed; check ship power, fuel, and engines.",
        }

    if not allow_hostiles:
        alert = _hostile_alert(character=character, program=program, server=server, cli=cli)
        if alert:
            return 1, {**base_res, "status": "hostile_abort", "abort_reason": alert}

    therm = _thermal_alert(
        heat_abort_k=heat_abort_k,
        allow_overheated=allow_overheated,
        character=character,
        program=program,
        server=server,
        cli=cli,
    )
    if therm:
        return 1, {**base_res, "status": "overheated", "abort_reason": therm}

    # Approach into <= 250 m dock range.
    fail_status, cur_dist, fail_reason = _approach_into_range(
        ball_id=target_id,
        approach_distance=eff_approach_dist,
        max_speed=max_speed,
        max_seconds=max_seconds,
        poll_interval=poll_interval,
        stall_seconds=stall_seconds,
        heat_abort_k=heat_abort_k,
        go_around=go_around,
        allow_overheated=allow_overheated,
        allow_hostiles=allow_hostiles,
        force_long=force_long,
        character=character,
        program=program,
        server=server,
        cli=cli,
    )
    if fail_status is not None:
        exit_code = 2 if fail_status in ("eta_exceeded", "cannot_move") else 1
        return exit_code, {
            **base_res,
            "status": fail_status,
            "final_distance_m": round(cur_dist, 1),
            "abort_reason": fail_reason,
            "elapsed_s": round(time.time() - start_t, 1),
        }

    # Discover ports & resolve not_a_port redirects.
    lanes_map: dict[str, dict[str, list[dict[str, Any]]]] = {}
    candidate_pairs: list[tuple[str, list[str], list[str]]] = []
    offline_ports: list[str] = []

    for _ in range(2):
        try:
            ports_resp = _c("list_dock_ports", {"ball_id": target_id}, character=character, program=program, server=server, cli=cli)
            lanes_map = _normalize_lanes(ports_resp)
            candidate_pairs, offline_ports = _candidate_port_pairs(lanes_map, preferred_lane=lane)
            break
        except GameError as exc:
            code, detail = _extract_error_detail(exc)
            if code == "not_a_port" and detail.get("port_ball_id"):
                target_id = str(detail["port_ball_id"])
                base_res["target_ball_id"] = target_id
                _log(f"Redirected marker {ball_id} -> port_ball_id {target_id}")
                fail_status, cur_dist, fail_reason = _approach_into_range(
                    ball_id=target_id,
                    approach_distance=eff_approach_dist,
                    max_speed=max_speed,
                    max_seconds=max_seconds,
                    poll_interval=poll_interval,
                    stall_seconds=stall_seconds,
                    heat_abort_k=heat_abort_k,
                    go_around=go_around,
                    allow_overheated=allow_overheated,
                    allow_hostiles=allow_hostiles,
                    force_long=force_long,
                    character=character,
                    program=program,
                    server=server,
                    cli=cli,
                )
                if fail_status is not None:
                    exit_code = 2 if fail_status in ("eta_exceeded", "cannot_move") else 1
                    return exit_code, {**base_res, "status": fail_status, "abort_reason": fail_reason}
                continue
            if code == "NotDockable":
                return 2, {**base_res, "status": "not_dockable", "abort_reason": str(exc)}
            if code == "too_far":
                fail_status, cur_dist, fail_reason = _approach_into_range(
                    ball_id=target_id,
                    approach_distance=min(eff_approach_dist, 100.0),
                    max_speed=max_speed,
                    max_seconds=max_seconds,
                    poll_interval=poll_interval,
                    stall_seconds=stall_seconds,
                    heat_abort_k=heat_abort_k,
                    go_around=go_around,
                    allow_overheated=allow_overheated,
                    allow_hostiles=allow_hostiles,
                    force_long=force_long,
                    character=character,
                    program=program,
                    server=server,
                    cli=cli,
                )
                if fail_status is not None:
                    return 1, {**base_res, "status": fail_status, "abort_reason": fail_reason}
                continue
            raise

    if inspect_ports:
        return 0, {
            **base_res,
            "status": "ports_listed",
            "distance_m": round(cur_dist, 1),
            "lanes": lanes_map,
            "candidate_pairs": [
                {"lane": ln, "ship_port": sp, "target_port": tp} for ln, sp, tp in candidate_pairs
            ],
            "offline_ports": offline_ports,
            "elapsed_s": round(time.time() - start_t, 1),
        }

    if lane and not candidate_pairs and not (ship_port and target_port):
        if offline_ports:
            return 2, {
                **base_res,
                "status": "port_offline",
                "offline_ports": offline_ports,
                "advice": "Online your Docking Clamp / port module via set_module_online first.",
            }
        return 2, {
            **base_res,
            "status": "no_ready_ports",
            "lanes": lanes_map,
            "advice": f"No ready port pairs found in lane {lane!r}.",
        }

    # Build ordered attempt queue.
    attempt_queue: list[tuple[str, list[str] | None, list[str] | None]] = []
    if ship_port and target_port:
        attempt_queue.append(("pinned", ship_port, target_port))
        for ln, sp, tp in candidate_pairs:
            if [sp, tp] != [ship_port, target_port]:
                attempt_queue.append((ln, sp, tp))
    elif lane:
        for ln, sp, tp in candidate_pairs:
            attempt_queue.append((ln, sp, tp))
    else:
        attempt_queue.append(("auto", None, None))
        for ln, sp, tp in candidate_pairs:
            attempt_queue.append((ln, sp, tp))

    attempts_used = 0
    last_failure_status = "dock_failed"
    last_failure_reason: str | None = None
    docked = False
    used_pair: dict[str, Any] | None = None
    final_dock_status: dict[str, Any] = {}

    deadline = start_t + max(30.0, max_seconds)
    dock_poll = max(0.3, min(poll_interval, 1.0))

    for attempt_lane, sp_id, tp_id in attempt_queue:
        if attempts_used >= max_attempts or time.time() >= deadline:
            break
        attempts_used += 1

        dock_args: dict[str, Any] = {"ball_id": target_id}
        if sp_id is not None and tp_id is not None:
            dock_args["ship_port"] = sp_id
            dock_args["target_port"] = tp_id
            _log(f"Attempt {attempts_used}/{max_attempts} pinning {attempt_lane} ship={sp_id} target={tp_id}")
        else:
            _log(f"Attempt {attempts_used}/{max_attempts} auto-docking at {target_id}")

        _ensure_inflight_and_zero(character=character, program=program, server=server, cli=cli)

        try:
            dock_plan = _c("dock", dock_args, character=character, program=program, server=server, cli=cli)
            used_pair = {
                "mode": attempt_lane,
                "ship_port": sp_id or dock_plan.get("ship_port"),
                "target_port": tp_id or dock_plan.get("target_port"),
            }
        except GameError as exc:
            code, detail = _extract_error_detail(exc)
            last_failure_reason = str(exc)
            if code == "not_a_port" and detail.get("port_ball_id"):
                target_id = str(detail["port_ball_id"])
                base_res["target_ball_id"] = target_id
                _log(f"Redirected to port_ball_id {target_id} during dock()")
                attempts_used -= 1
                continue
            if code == "docked":
                final_dock_status = _c("get_dock_status", character=character, program=program, server=server, cli=cli)
                if final_dock_status.get("docked"):
                    docked = True
                    break
            if code in ("NotDockable", "NoShipPorts", "NoPortFits"):
                return 2, {
                    **base_res,
                    "status": code,
                    "abort_reason": str(exc),
                    "attempts": attempts_used,
                    "elapsed_s": round(time.time() - start_t, 1),
                }
            if code in ("PortPairBlocked", "port_not_ready"):
                last_failure_status = "port_pair_blocked"
                _log(f"Pair rejected ({code}); trying next port pair")
                continue
            if code == "too_far":
                _log("dock() reported too_far; closing distance")
                _approach_into_range(
                    ball_id=target_id,
                    approach_distance=min(eff_approach_dist, 100.0),
                    max_speed=max_speed,
                    max_seconds=min(90.0, max(15.0, deadline - time.time())),
                    poll_interval=poll_interval,
                    stall_seconds=stall_seconds,
                    heat_abort_k=heat_abort_k,
                    go_around=go_around,
                    allow_overheated=allow_overheated,
                    allow_hostiles=allow_hostiles,
                    force_long=force_long,
                    character=character,
                    program=program,
                    server=server,
                    cli=cli,
                )
                last_failure_status = "too_far"
                continue
            last_failure_status = code or "dock_refused"
            continue

        # Poll get_dock_status until docked, blocked, failed, or stalled.
        best_gap: float | None = None
        best_tilt: float | None = None
        last_dock_progress_t = time.time()

        while time.time() < deadline:
            time.sleep(dock_poll)
            now = time.time()

            if not allow_hostiles:
                alert = _hostile_alert(character=character, program=program, server=server, cli=cli)
                if alert:
                    _safe_cancel_docking(character=character, program=program, server=server, cli=cli)
                    _stop_ship(character=character, program=program, server=server, cli=cli)
                    return 1, {
                        **base_res,
                        "status": "hostile_abort",
                        "abort_reason": alert,
                        "attempts": attempts_used,
                        "elapsed_s": round(time.time() - start_t, 1),
                    }

            therm = _thermal_alert(
                heat_abort_k=heat_abort_k,
                allow_overheated=allow_overheated,
                character=character,
                program=program,
                server=server,
                cli=cli,
            )
            if therm:
                _safe_cancel_docking(character=character, program=program, server=server, cli=cli)
                _stop_ship(character=character, program=program, server=server, cli=cli)
                return 1, {
                    **base_res,
                    "status": "overheated",
                    "abort_reason": therm,
                    "attempts": attempts_used,
                    "elapsed_s": round(time.time() - start_t, 1),
                }

            st = _c("get_dock_status", character=character, program=program, server=server, cli=cli)
            final_dock_status = st
            if st.get("docked"):
                docked = True
                break

            approach = st.get("approach") or {}
            app_state = str(approach.get("state") or "").lower()
            magnet = st.get("magnet")
            gap = st.get("gap")
            tilt = st.get("tilt_degrees")

            if app_state == "cannot_move":
                _safe_cancel_docking(character=character, program=program, server=server, cli=cli)
                return 2, {
                    **base_res,
                    "status": "cannot_move",
                    "abort_reason": "Propulsion blocked during dock approach (check power/fuel)",
                    "dock_status": st,
                    "attempts": attempts_used,
                    "elapsed_s": round(time.time() - start_t, 1),
                }

            if app_state == "blocked":
                _safe_cancel_docking(character=character, program=program, server=server, cli=cli)
                last_failure_status = "blocked"
                last_failure_reason = f"Dock approach blocked at gap={gap}m tilt={tilt}deg"
                if attempts_used < max_attempts and go_around:
                    _log(f"Dock approach blocked; running go_around repositioning around {target_id}")
                    _approach_into_range(
                        ball_id=target_id,
                        approach_distance=60.0,
                        max_speed=max_speed,
                        max_seconds=min(45.0, max(15.0, deadline - time.time())),
                        poll_interval=poll_interval,
                        stall_seconds=15.0,
                        heat_abort_k=heat_abort_k,
                        go_around=True,
                        allow_overheated=allow_overheated,
                        allow_hostiles=allow_hostiles,
                        force_long=force_long,
                        character=character,
                        program=program,
                        server=server,
                        cli=cli,
                    )
                break

            if app_state in ("timed_out", "failed", "plan_ended", "cancelled") and magnet != "captured":
                last_failure_status = app_state
                last_failure_reason = f"Dock approach ended with state={app_state} gap={gap}m tilt={tilt}deg"
                _log(last_failure_reason)
                break

            progressed = False
            if isinstance(gap, (int, float)):
                gval = float(gap)
                if best_gap is None or gval <= best_gap - 0.5:
                    best_gap = gval
                    progressed = True
            if isinstance(tilt, (int, float)):
                tval = float(tilt)
                if best_tilt is None or tval <= best_tilt - 2.0:
                    best_tilt = tval
                    progressed = True
            if progressed:
                last_dock_progress_t = now
            else:
                eff_dock_stall = dock_stall_seconds + (10.0 if magnet == "captured" else 0.0)
                if now - last_dock_progress_t >= eff_dock_stall:
                    _log(f"Dock stalled for {now - last_dock_progress_t:.1f}s at gap={gap}m tilt={tilt}deg magnet={magnet}")
                    cancelled, cancel_err = _safe_cancel_docking(
                        character=character, program=program, server=server, cli=cli
                    )
                    if not cancelled and cancel_err == "magnet_captured":
                        # Wait briefly for captured magnet to seat before giving up.
                        cap_wait_until = min(deadline, time.time() + 10.0)
                        while time.time() < cap_wait_until:
                            time.sleep(dock_poll)
                            st = _c("get_dock_status", character=character, program=program, server=server, cli=cli)
                            final_dock_status = st
                            if st.get("docked"):
                                docked = True
                                break
                        if docked:
                            break
                    last_failure_status = "dock_stalled"
                    last_failure_reason = f"Stalled at gap={gap}m tilt={tilt}deg magnet={magnet}"
                    break

        if docked:
            break

    if not docked:
        _safe_cancel_docking(character=character, program=program, server=server, cli=cli)
        return 1, {
            **base_res,
            "status": last_failure_status,
            "abort_reason": last_failure_reason or "Failed to dock within max attempts/timeout",
            "attempts": attempts_used,
            "dock_status": final_dock_status,
            "elapsed_s": round(time.time() - start_t, 1),
        }

    success_res: dict[str, Any] = {
        **base_res,
        "status": "docked",
        "attempts": attempts_used,
        "port_pair": used_pair,
        "dock_status": final_dock_status,
        "elapsed_s": round(time.time() - start_t, 1),
    }
    return _execute_post_dock_actions(
        target_id=target_id,
        merge_preview=merge_preview,
        merge=merge,
        allow_shed=allow_shed,
        list_services=list_services,
        refuel=refuel,
        fuel_type_id=fuel_type_id,
        fuel_amount=fuel_amount,
        take_all=take_all,
        base_res=success_res,
        character=character,
        program=program,
        server=server,
        cli=cli,
    )


def main() -> int:
    parser = argparse.ArgumentParser(description="Loop 1 guarded docking & assembly-merge script.")
    parser.add_argument("--character", default=None, help="Character name")
    parser.add_argument("--program", default=None, help="Paired Ghost Protocol / ARMY OF ONE program name")
    parser.add_argument("--server", default=None, help="EVE Frontier server (stillness|liminality)")
    parser.add_argument("--cli", default=None, help="Explicit path to ghostprotocol/armyofone CLI")
    parser.add_argument("--ball-id", default=None, help="Exact 64-bit ball_id of target Creation")
    parser.add_argument("--undock", action="store_true", help="Undock cleanly and restore inflight view")
    parser.add_argument("--undock-first", action="store_true", help="Undock if currently docked elsewhere")
    parser.add_argument("--undock-timeout", type=float, default=20.0, help="Seconds to wait for undock settle")
    parser.add_argument("--inspect-ports", action="store_true", help="Approach if needed, list dock ports, and exit")
    parser.add_argument("--lane", choices=["dock", "quay", "connect"], default=None, help="Preferred/required port lane")
    parser.add_argument("--ship-port", default=None, help="Pin ship port as '<section_id>:<connector_id>'")
    parser.add_argument("--target-port", default=None, help="Pin target port as '<section_id>:<connector_id>'")
    parser.add_argument("--approach-distance", type=float, default=None, help="Sublight standoff before dock() (m)")
    parser.add_argument("--max-seconds", type=float, default=240.0, help="Total time budget (s)")
    parser.add_argument("--poll-interval", type=float, default=1.0, help="Telemetry poll interval (s)")
    parser.add_argument("--stall-seconds", type=float, default=25.0, help="Approach stall threshold (s)")
    parser.add_argument("--dock-stall-seconds", type=float, default=20.0, help="Docking clamp stall threshold (s)")
    parser.add_argument("--max-attempts", type=int, default=3, help="Max dock/port-pair attempts")
    parser.add_argument("--heat-abort-k", type=float, default=470.0, help="Internal kelvin thermal abort limit")
    parser.add_argument("--no-go-around", action="store_true", help="Disable go_around obstacle avoidance")
    parser.add_argument("--allow-overheated", action="store_true", help="Only abort at critical thermal state")
    parser.add_argument("--allow-hostiles", action="store_true", help="Do not abort on targeting/attacking ships")
    parser.add_argument("--force-long", action="store_true", help="Override 600s sublight ETA cap")
    parser.add_argument("--merge-preview", action="store_true", help="Fetch get_merge_preview() once docked")
    parser.add_argument("--merge", action="store_true", help="Preview and call merge_section() once docked")
    parser.add_argument("--allow-shed", action="store_true", help="Allow merge_section() even if sections will shed")
    parser.add_argument("--list-services", action="store_true", help="Fetch get_dock_services() once docked")
    parser.add_argument("--refuel", action="store_true", help="Call refuel_at_dock() once docked")
    parser.add_argument("--fuel-type-id", type=int, default=0, help="Fuel type_id for refuel_at_dock (0=auto)")
    parser.add_argument("--fuel-amount", type=int, default=0, help="Fuel amount for refuel_at_dock (0=fill)")
    parser.add_argument("--take-all", action="store_true", help="Take all items from dock hold once docked")
    args = parser.parse_args()

    if args.undock:
        try:
            code, res = undock_ship(
                character=args.character,
                program=args.program,
                server=args.server,
                cli=args.cli,
                undock_timeout=args.undock_timeout,
                poll_interval=args.poll_interval,
            )
            print(json.dumps(res, indent=2))
            return code
        except GameError as exc:
            if _is_no_ship_error(exc):
                print(json.dumps({"status": "no_ship", "abort_reason": str(exc)}, indent=2))
                return 1
            print(f"ERROR: {exc}", file=sys.stderr)
            return 1

    if not args.ball_id:
        parser.error("--ball-id is required unless --undock is passed without a target")

    if bool(args.ship_port) != bool(args.target_port):
        parser.error("--ship-port and --target-port must be provided together")

    ship_port = None
    target_port = None
    if args.ship_port and args.target_port:
        try:
            ship_port = _parse_port_spec(args.ship_port)
            target_port = _parse_port_spec(args.target_port)
        except ValueError as exc:
            parser.error(str(exc))

    try:
        code, res = dock_assembly(
            ball_id=args.ball_id,
            character=args.character,
            program=args.program,
            server=args.server,
            cli=args.cli,
            inspect_ports=args.inspect_ports,
            lane=args.lane,
            ship_port=ship_port,
            target_port=target_port,
            approach_distance=args.approach_distance,
            max_seconds=args.max_seconds,
            poll_interval=max(0.25, args.poll_interval),
            stall_seconds=max(5.0, args.stall_seconds),
            dock_stall_seconds=max(5.0, args.dock_stall_seconds),
            max_attempts=max(1, args.max_attempts),
            heat_abort_k=args.heat_abort_k,
            go_around=not args.no_go_around,
            allow_overheated=args.allow_overheated,
            allow_hostiles=args.allow_hostiles,
            force_long=args.force_long,
            undock_first=args.undock_first,
            merge_preview=args.merge_preview,
            merge=args.merge,
            allow_shed=args.allow_shed,
            list_services=args.list_services,
            refuel=args.refuel,
            fuel_type_id=args.fuel_type_id,
            fuel_amount=args.fuel_amount,
            take_all=args.take_all,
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
