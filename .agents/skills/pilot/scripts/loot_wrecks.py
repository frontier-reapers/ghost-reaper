#!/usr/bin/env python3
"""Loop 1 (System Zero) guarded wreck and container sweeper for EVE Frontier.

Enforces dual 3D NPC clearance gates (both ship-to-NPC and wreck-to-NPC),
thermal and fuel aborts, hazard exclusion (e.g. Contaminated Neuron), `--keep`
filtering, persistent `aoo.GhostSession`, dynamic Leap timeouts, container
close-in on `too_far`, and immediate escape-hop on any hostile alert (never
continuing to the next wreck in a hot grid).
"""

from __future__ import annotations

import argparse
import json
import math
import subprocess
import sys
from pathlib import Path
from typing import Any, Callable

SCRIPT_DIR = Path(__file__).resolve().parent
REPO_ROOT = SCRIPT_DIR.parents[3]
TRANSIT_SCRIPTS = REPO_ROOT / ".agents" / "skills" / "transit" / "scripts"
sys.path.insert(0, str(SCRIPT_DIR))

import aoo  # noqa: E402

DEFAULT_TYPES = (
    "Miner Wrecks,Freighter Wreck,Hauler Wreck,Damaged Drifting Cache,"
    "Frigate Wreck,C-Container,Spilled Cargo,Cargo Container"
)
DEFAULT_EXCLUDE = "Contaminated Neuron"
DEFAULT_LOCK_ALERT_RANGE_M = 80_000.0

CallFn = Callable[..., dict[str, Any]]


def _dist3(a: list[float], b: list[float]) -> float:
    return math.sqrt(
        (a[0] - b[0]) ** 2 + (a[1] - b[1]) ** 2 + (a[2] - b[2]) ** 2
    )


def _pos_from_direction(
    ship_pos: list[float], dir_info: dict[str, Any]
) -> list[float] | None:
    dvec = dir_info.get("direction")
    cdist = dir_info.get("centre_distance")
    if cdist is None:
        cdist = dir_info.get("distance")
    if (
        not isinstance(dvec, (list, tuple))
        or len(dvec) < 3
        or cdist is None
    ):
        return None
    d = float(cdist)
    return [
        float(ship_pos[0]) + float(dvec[0]) * d,
        float(ship_pos[1]) + float(dvec[1]) * d,
        float(ship_pos[2]) + float(dvec[2]) * d,
    ]


def _is_npc_object(obj: dict[str, Any]) -> bool:
    if obj.get("npc") or obj.get("attacking_me") or obj.get("targeting_me"):
        return True
    cat = str(obj.get("category_name") or "").lower()
    grp = str(obj.get("group_name") or "").lower()
    tname = str(obj.get("type_name") or "").lower()
    if "wreck" in grp or "wreck" in tname:
        return False
    if cat == "entity" and any(
        k in grp for k in ("drone", "pirate", "npc", "sleeper", "rogue", "hostile", "entity")
    ):
        return True
    return False


def collect_hostile_positions(
    call_fn: CallFn,
    ship_pos: list[float],
    scan_radius_m: float = 300_000.0,
    *,
    character: str | None = None,
) -> list[dict[str, Any]]:
    """Merge `list_ships()` and `list_nearby()` and resolve 3D NPC and unknown player positions."""
    candidates: dict[str, dict[str, Any]] = {}

    ships_resp = call_fn("list_ships") or {}
    for s in ships_resp.get("ships") or []:
        if not isinstance(s, dict):
            continue
        is_player = aoo.is_unknown_piloted_player(s, character=character)
        if not (s.get("npc") or s.get("attacking_me") or s.get("targeting_me") or is_player):
            continue
        bid = str(s.get("ball_id") or "")
        if not bid:
            continue
        entry: dict[str, Any] = {
            "ball_id": bid,
            "type_name": str(s.get("type_name") or "Ship"),
            "attacking_me": bool(s.get("attacking_me")),
            "targeting_me": bool(s.get("targeting_me")),
            "distance": float(s.get("distance") or 0.0),
        }
        if is_player:
            entry["is_player"] = True
            entry["pilot_name"] = s.get("pilot_name")
        candidates[bid] = entry

    nearby_resp = call_fn(
        "list_nearby",
        {"distance": float(scan_radius_m), "skip_group_ids": [226, 227]},
    ) or {}
    for o in nearby_resp.get("objects") or []:
        if not isinstance(o, dict) or not _is_npc_object(o):
            continue
        bid = str(o.get("ball_id") or "")
        if not bid:
            continue
        if bid not in candidates:
            candidates[bid] = {
                "ball_id": bid,
                "type_name": str(o.get("type_name") or "NPC"),
                "attacking_me": bool(o.get("attacking_me")),
                "targeting_me": bool(o.get("targeting_me")),
                "distance": float(o.get("distance") or 0.0),
            }

    out: list[dict[str, Any]] = []
    for bid, info in candidates.items():
        pos: list[float] | None = None
        dist = info["distance"]
        try:
            dinfo = call_fn("get_direction", {"ball_id": bid}) or {}
            pos = _pos_from_direction(ship_pos, dinfo)
            if dinfo.get("distance") is not None:
                dist = float(dinfo["distance"])
        except aoo.GameError:
            pass
        out.append({**info, "distance": dist, "position": pos})
    return out


def check_grid_safety(
    call_fn: CallFn,
    ship_pos: list[float],
    npcs: list[dict[str, Any]],
    *,
    min_npc_m: float = 45_000.0,
    lock_alert_range_m: float = DEFAULT_LOCK_ALERT_RANGE_M,
    max_internal_k: float = 460.0,
    fuel_floor_kg: float = 250.0,
) -> tuple[str | None, str | None]:
    """Verify ship-to-NPC clearance, active locks, temperature, and fuel."""
    for npc in npcs:
        dist = float(npc.get("distance") or 0.0)
        if npc.get("position") is not None:
            dist = _dist3(ship_pos, npc["position"])
        if npc.get("attacking_me"):
            return (
                "hostile_abort",
                f"{npc['type_name']} ({npc['ball_id']}) attacking at {dist:.0f} m",
            )
        if npc.get("targeting_me") and (dist <= 0.0 or dist <= lock_alert_range_m):
            return (
                "hostile_abort",
                f"{npc['type_name']} ({npc['ball_id']}) locking at {dist:.0f} m",
            )
        if dist < min_npc_m:
            return (
                "hostile_abort",
                f"{npc['type_name']} ({npc['ball_id']}) within ship clearance ({dist:.0f} m < {min_npc_m:.0f} m)",
            )

    temp = call_fn("get_temperature") or {}
    int_k = float(temp.get("internal") or 0.0)
    if temp.get("state") == "critical" or int_k >= max_internal_k:
        return (
            "thermal_abort",
            f"internal {int_k:.1f} K >= {max_internal_k:.1f} K (ext={temp.get('external')} K)",
        )

    vitals = call_fn("get_vitals") or {}
    fuel = float(vitals.get("fuel") or 0.0)
    if fuel <= fuel_floor_kg:
        return (
            "fuel_abort",
            f"fuel {fuel:.1f} kg <= {fuel_floor_kg:.1f} kg",
        )

    return None, None


def _item_selected(
    type_name: str,
    keep_tokens: list[str],
    exclude_tokens: list[str],
) -> bool:
    low = type_name.strip().lower()
    if any(tok in low for tok in exclude_tokens):
        return False
    if keep_tokens:
        return any(tok in low for tok in keep_tokens)
    return True


def _load_visited(path: str | None) -> set[str]:
    if not path:
        return set()
    p = Path(path)
    if not p.is_file():
        return set()
    try:
        data = json.loads(p.read_text(encoding="utf-8"))
        if isinstance(data, list):
            return {str(x) for x in data}
        if isinstance(data, dict) and isinstance(data.get("visited"), list):
            return {str(x) for x in data["visited"]}
    except (OSError, json.JSONDecodeError):
        pass
    return set()


def _save_visited(path: str | None, visited: set[str]) -> None:
    if not path:
        return
    p = Path(path)
    p.parent.mkdir(parents=True, exist_ok=True)
    p.write_text(json.dumps(sorted(visited), indent=2) + "\n", encoding="utf-8")


def _default_transit(
    character: str,
    program: str | None,
    ball_id: str,
    mode: str,
    dist_m: float,
    stop_distance: float,
    max_internal_k: float,
    fuel_floor_kg: float,
) -> dict[str, Any]:
    if mode == "leap":
        max_s = max(150, int(dist_m / 1200.0) + 90)
        cmd = [
            sys.executable,
            str(SCRIPT_DIR / "leap_to.py"),
            "--character",
            character,
            "--ball-id",
            str(ball_id),
            "--final-distance",
            str(int(stop_distance)),
            "--max-seconds",
            str(max_s),
            "--fuel-floor",
            str(fuel_floor_kg),
        ]
        if program:
            cmd.extend(["--program", program])
    else:
        max_s = min(600, max(120, int(dist_m / 45.0) + 60))
        cmd = [
            sys.executable,
            str(TRANSIT_SCRIPTS / "sublight_transit.py"),
            "--character",
            character,
            "--ball-id",
            str(ball_id),
            "--stop-distance",
            str(stop_distance),
            "--max-seconds",
            str(max_s),
            "--heat-abort-k",
            str(max_internal_k),
        ]
        if program:
            cmd.extend(["--program", program])
    proc = subprocess.run(cmd, capture_output=True, text=True)
    out = proc.stdout.strip()
    if out:
        idx = out.rfind("{")
        if idx >= 0:
            try:
                return json.loads(out[idx:])
            except json.JSONDecodeError:
                pass
    if proc.returncode != 0:
        return {"abort_reason": (proc.stderr or out or f"rc={proc.returncode}")[-240:]}
    return {"abort_reason": None}


def _default_escape(character: str, program: str | None) -> dict[str, Any]:
    cmd = [
        sys.executable,
        str(TRANSIT_SCRIPTS / "cast_transit.py"),
        "--character",
        character,
    ]
    if program:
        cmd.extend(["--program", program])
    cmd.extend(["escape-hop", "--distance-km", "1000"])
    try:
        proc = subprocess.run(cmd, capture_output=True, text=True, timeout=180)
        return {
            "attempted": True,
            "ok": proc.returncode == 0,
            "rc": proc.returncode,
            "output": (proc.stdout or proc.stderr or "")[-400:],
        }
    except Exception as exc:
        return {"attempted": True, "ok": False, "error": str(exc)}


def sweep_wrecks(
    *,
    call_fn: CallFn,
    character: str,
    program: str | None = None,
    types: set[str],
    radius_m: float = 600_000.0,
    scan_npc_radius_m: float = 300_000.0,
    mode: str = "leap",
    keep_tokens: list[str] | None = None,
    exclude_tokens: list[str] | None = None,
    min_npc_m: float = 45_000.0,
    max_internal_k: float = 460.0,
    fuel_floor_kg: float = 250.0,
    escape_on_hostile: bool = True,
    visited_file: str | None = None,
    max_wrecks: int = 0,
    transit_fn: Callable[..., dict[str, Any]] | None = None,
    escape_fn: Callable[[], dict[str, Any]] | None = None,
) -> tuple[int, dict[str, Any]]:
    keep = [t.strip().lower() for t in (keep_tokens or []) if t.strip()]
    exclude = [t.strip().lower() for t in (exclude_tokens or []) if t.strip()]
    visited = _load_visited(visited_file)
    do_transit = transit_fn or (
        lambda bid, dist_m, stop_d: _default_transit(
            character, program, bid, mode, dist_m, stop_d, max_internal_k, fuel_floor_kg
        )
    )
    do_escape = escape_fn or (lambda: _default_escape(character, program))

    looted: list[dict[str, Any]] = []
    skipped: list[dict[str, Any]] = []
    status = "complete"
    abort_reason: str | None = None
    escaped: dict[str, Any] | None = None

    while True:
        if max_wrecks > 0 and len(looted) >= max_wrecks:
            break

        ship = call_fn("get_ship_state") or {}
        ship_pos = [float(x) for x in (ship.get("position") or [0.0, 0.0, 0.0])[:3]]
        npcs = collect_hostile_positions(
            call_fn,
            ship_pos,
            scan_radius_m=max(scan_npc_radius_m, min_npc_m * 2.0),
            character=character,
        )
        bad_status, bad_reason = check_grid_safety(
            call_fn,
            ship_pos,
            npcs,
            min_npc_m=min_npc_m,
            max_internal_k=max_internal_k,
            fuel_floor_kg=fuel_floor_kg,
        )
        if bad_status:
            status = bad_status
            abort_reason = bad_reason
            if bad_status == "hostile_abort" and escape_on_hostile:
                escaped = do_escape()
            break

        nearby = call_fn(
            "list_nearby",
            {"distance": float(radius_m), "skip_group_ids": [226, 227]},
        ) or {}
        candidates = [
            o
            for o in (nearby.get("objects") or [])
            if isinstance(o, dict)
            and str(o.get("type_name") or "") in types
            and str(o.get("ball_id") or "") not in visited
        ]
        if not candidates:
            break

        candidates.sort(key=lambda o: float(o.get("distance") or 0.0))
        target = None
        for cand in candidates:
            bid = str(cand["ball_id"])
            cdist = float(cand.get("distance") or 0.0)
            wreck_pos: list[float] | None = None
            try:
                dinfo = call_fn("get_direction", {"ball_id": bid}) or {}
                wreck_pos = _pos_from_direction(ship_pos, dinfo)
                if dinfo.get("distance") is not None:
                    cdist = float(dinfo["distance"])
            except aoo.GameError:
                pass

            too_close_npc = None
            if wreck_pos is not None:
                for npc in npcs:
                    if npc.get("position") is not None:
                        sep = _dist3(wreck_pos, npc["position"])
                        if sep < min_npc_m:
                            too_close_npc = (npc["type_name"], sep)
                            break
            if too_close_npc is not None:
                visited.add(bid)
                skipped.append(
                    {
                        "ball_id": bid,
                        "type_name": cand.get("type_name"),
                        "reason": f"npc_near_wreck: {too_close_npc[0]} at {too_close_npc[1]:.0f} m",
                    }
                )
                continue
            target = (bid, str(cand.get("type_name") or ""), cdist)
            break

        if target is None:
            break

        bid, tname, dist_m = target
        visited.add(bid)
        if dist_m > 1500.0:
            tres = do_transit(bid, dist_m, 900.0)
            tr_abort = str(tres.get("abort_reason") or "")
            if tr_abort:
                low_abort = tr_abort.lower()
                if "hostile" in low_abort:
                    status = "hostile_abort"
                    abort_reason = tr_abort
                    if escape_on_hostile:
                        escaped = do_escape()
                    break
                if "thermal" in low_abort or "overheat" in low_abort:
                    status = "thermal_abort"
                    abort_reason = tr_abort
                    break
                if "fuel" in low_abort:
                    status = "fuel_abort"
                    abort_reason = tr_abort
                    break
                skipped.append({"ball_id": bid, "type_name": tname, "reason": tr_abort})
                continue

        # Re-verify ship safety immediately before inspecting/looting container
        ship = call_fn("get_ship_state") or {}
        ship_pos = [float(x) for x in (ship.get("position") or [0.0, 0.0, 0.0])[:3]]
        npcs = collect_hostile_positions(
            call_fn,
            ship_pos,
            scan_radius_m=max(scan_npc_radius_m, min_npc_m * 2.0),
            character=character,
        )
        bad_status, bad_reason = check_grid_safety(
            call_fn,
            ship_pos,
            npcs,
            min_npc_m=min_npc_m,
            max_internal_k=max_internal_k,
            fuel_floor_kg=fuel_floor_kg,
        )
        if bad_status:
            status = bad_status
            abort_reason = bad_reason
            if bad_status == "hostile_abort" and escape_on_hostile:
                escaped = do_escape()
            break

        try:
            container = call_fn("list_container", {"ball_id": bid}) or {}
        except aoo.GameError as exc:
            if "too_far" in str(exc).lower():
                tres = do_transit(bid, 1800.0, 1000.0)
                if tres.get("abort_reason"):
                    tr_abort = str(tres["abort_reason"])
                    if "hostile" in tr_abort.lower():
                        status = "hostile_abort"
                        abort_reason = tr_abort
                        if escape_on_hostile:
                            escaped = do_escape()
                        break
                    skipped.append({"ball_id": bid, "type_name": tname, "reason": tr_abort})
                    continue
                try:
                    container = call_fn("list_container", {"ball_id": bid}) or {}
                except aoo.GameError as exc2:
                    skipped.append({"ball_id": bid, "type_name": tname, "reason": str(exc2)})
                    continue
            else:
                skipped.append({"ball_id": bid, "type_name": tname, "reason": str(exc)})
                continue

        taken_items: list[dict[str, Any]] = []
        skipped_items: list[str] = []
        for item in container.get("items") or []:
            if not isinstance(item, dict):
                continue
            iname = str(item.get("type_name") or "")
            if not _item_selected(iname, keep, exclude):
                skipped_items.append(iname)
                continue
            iid = str(item.get("item_id"))
            try:
                call_fn("take_from_container", {"ball_id": bid, "item_id": iid})
                taken_items.append(
                    {"type_name": iname, "quantity": item.get("quantity"), "item_id": iid}
                )
            except aoo.GameError as exc:
                skipped_items.append(f"{iname} ({exc})")

        looted.append(
            {
                "ball_id": bid,
                "type_name": tname,
                "taken": taken_items,
                "skipped_items": skipped_items,
            }
        )
        _save_visited(visited_file, visited)

    _save_visited(visited_file, visited)
    report = {
        "status": status,
        "abort_reason": abort_reason,
        "escaped": escaped,
        "looted_count": len(looted),
        "skipped_count": len(skipped),
        "looted": looted,
        "skipped": skipped,
    }
    return (0 if status == "complete" else 1), report


def main() -> int:
    ap = argparse.ArgumentParser(
        description="Guarded Loop 1 wreck/container sweeper with dual 3D NPC gates."
    )
    ap.add_argument("--character", required=True)
    ap.add_argument("--program", default=None)
    ap.add_argument("--types", default=DEFAULT_TYPES)
    ap.add_argument("--radius", type=float, default=600_000.0)
    ap.add_argument("--mode", choices=("leap", "sublight"), default="leap")
    ap.add_argument("--keep", default="", help="Comma-separated item substrings to take")
    ap.add_argument("--exclude", default=DEFAULT_EXCLUDE, help="Comma-separated item substrings to skip")
    ap.add_argument("--min-npc-km", type=float, default=45.0)
    ap.add_argument("--max-internal-k", type=float, default=460.0)
    ap.add_argument("--fuel-floor-kg", type=float, default=250.0)
    ap.add_argument("--visited-file", default=None)
    ap.add_argument("--no-escape-on-hostile", action="store_true")
    ap.add_argument("--max-wrecks", type=int, default=0)
    args = ap.parse_args()

    types = {t.strip() for t in args.types.split(",") if t.strip()}
    keep_tokens = [t.strip() for t in args.keep.split(",") if t.strip()]
    exclude_tokens = [t.strip() for t in args.exclude.split(",") if t.strip()]

    with aoo.GhostSession(character=args.character, program=args.program) as session:
        rc, report = sweep_wrecks(
            call_fn=session.call,
            character=args.character,
            program=args.program,
            types=types,
            radius_m=args.radius,
            mode=args.mode,
            keep_tokens=keep_tokens,
            exclude_tokens=exclude_tokens,
            min_npc_m=args.min_npc_km * 1000.0,
            max_internal_k=args.max_internal_k,
            fuel_floor_kg=args.fuel_floor_kg,
            escape_on_hostile=not args.no_escape_on_hostile,
            visited_file=args.visited_file,
            max_wrecks=args.max_wrecks,
        )
    print(json.dumps(report, indent=2))
    return rc


if __name__ == "__main__":
    raise SystemExit(main())
