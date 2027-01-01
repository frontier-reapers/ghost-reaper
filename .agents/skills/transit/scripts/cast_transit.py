#!/usr/bin/env python3
"""Guarded Cast, Sun-safe Stargate transit, and Deploy-Kit safety helper.

Supports:
  - In-system Sun-occlusion checks and automatic off-axis dogleg hops around Stars
    in small systems where a direct gate-to-gate Cast passes near the Sun.
  - Interstellar Torch Ejector (`deploy_cast`) Caustic-overshoot safety gates:
    compares `get_cast_quote(..., lanterns=3).landing_spread` against the destination
    system's bubble size (`get_map_info` `LS * 299,792,458 m`) using a conservative
    default `0.20` spread ratio (covering observed `4-5x` tail landing offsets), checks
    for intervening-star ray obstruction (`break_chance > 0` or `> 10x` clear-ray
    `3.0e-6 * distance_m` baseline), warns on unvisited `get_map_info` `LS` placeholders,
    blocks `0.0 ly` Caustic-to-parent traps (`within_system: true`), and verifies
    `arrival`, `walled`, `castable`, thermal headroom, top-3 charged Torches, and
    ship `Capacitor` recharge before spending disposable cargo Cast Torches.
"""

from __future__ import annotations

import argparse
from datetime import datetime, timezone
import json
import math
import re
import subprocess
import sys
import time
from pathlib import Path
from typing import Any

SCRIPT_DIR = Path(__file__).resolve().parent
REPO_ROOT = SCRIPT_DIR.parents[3]
PILOT_SCRIPTS = REPO_ROOT / ".agents" / "skills" / "pilot" / "scripts"
SUBLIGHT_SCRIPT = SCRIPT_DIR / "sublight_transit.py"
FUEL_LOG_PATH = REPO_ROOT / "docs" / "fuel-consumption.md"
LOCATION_LOG_PATH = REPO_ROOT / "docs" / "location_history.md"
TRILAT_SCRIPT = REPO_ROOT / ".agents" / "skills" / "trilateration" / "scripts" / "trilaterate.py"
_FUEL_LOG_HEADER = (
    "# Session Cast Fuel Consumption Log\n\n"
    "| Timestamp (UTC) | Scope | Route | Distance | Ship Mass / Payload | Fuel Type | Emitters / Mode | Quoted Fuel (kg) | Actual Burn (kg) | Other Factors |\n"
    "| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |\n"
)
_LOCATION_LOG_HEADER = (
    "# Session Cast 3D Location History (Local / Gitignored)\n\n"
    "| Timestamp (UTC) | Scope | Origin System | Dest System | Route / Label | Start Pos (x, y, z) [m] | Land Pos (x, y, z) [m] | Delta Distance | Quoted Spread | Notes |\n"
    "| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |\n"
)
_COORD_TUPLE_RE = re.compile(r"\[\s*-?\d{9,}(?:\.\d+)?(?:\s*,\s*-?\d{9,}(?:\.\d+)?){2}\s*\]")
_CALLSIGN_RE = re.compile(r"#[A-Z0-9]{2}-[A-Z0-9]{4}\b", re.IGNORECASE)
_ITEM_ID_RE = re.compile(r"\b100000\d{7,}\b")
sys.path.insert(0, str(PILOT_SCRIPTS))

import aoo  # noqa: E402

LS_METERS = 299_792_458.0
LY_METERS = 9.4607304725808e15
CLEAR_RAY_SPREAD_FRACTION = 3.0e-6
UI_TO_MCP_SPREAD_RATIO = 1.61394  # Live-verified: UI N=3 +-LS (~4.842e-6 * d) / MCP N=3 (3.000e-6 * d)
UI_DEPLOY_MIN_TORCHES = 3
UI_DEPLOY_MAX_TORCHES = 12
_LS_RE = re.compile(r"([\d,]+(?:\.\d+)?)\s*LS\b", re.IGNORECASE)


def vsub(a: list[float], b: list[float]) -> list[float]:
    return [a[0] - b[0], a[1] - b[1], a[2] - b[2]]


def vadd(a: list[float], b: list[float]) -> list[float]:
    return [a[0] + b[0], a[1] + b[1], a[2] + b[2]]


def vscale(a: list[float], s: float) -> list[float]:
    return [a[0] * s, a[1] * s, a[2] * s]


def vdot(a: list[float], b: list[float]) -> float:
    return a[0] * b[0] + a[1] * b[1] + a[2] * b[2]


def vnorm(a: list[float]) -> float:
    return math.sqrt(vdot(a, a))


def vunit(a: list[float]) -> list[float]:
    n = vnorm(a)
    if n == 0:
        return [0.0, 1.0, 0.0]
    return [a[0] / n, a[1] / n, a[2] / n]


def is_caustic_system(system_name: str | None, system_id: int | str | None = None) -> bool:
    """Return True if a solar system name or ID identifies a barren Caustic void."""
    if system_name and system_name.strip().lower().startswith("caustic "):
        return True
    if system_id is not None:
        raw = str(system_id).strip()
        if raw.isdigit() and int(raw) >= 39_000_000:
            return True
    return False


def parse_system_size_ls(map_info: dict[str, Any] | None) -> float | None:
    """Extract system bubble radius in light-seconds from `get_map_info().header`."""
    if not map_info:
        return None
    for chip in map_info.get("header") or []:
        text = str(chip.get("text") or "") if isinstance(chip, dict) else str(chip)
        match = _LS_RE.search(text)
        if match:
            try:
                val = float(match.group(1).replace(",", ""))
                if val > 0:
                    return val
            except ValueError:
                continue
    return None


def _confidence_band(mcp_ratio: float, max_spread_ratio: float) -> str:
    if mcp_ratio <= max_spread_ratio:
        return "high"
    if mcp_ratio <= 0.50:
        return "moderate"
    if mcp_ratio <= 1.00:
        return "low"
    return "very_low"


def estimate_deploy_torches(
    *,
    distance_m: float | None = None,
    distance_ly: float | None = None,
    mcp_spread_m: float | None = None,
    bubble_ls: float | None = None,
    max_spread_ratio: float = 0.20,
    max_torches: int = UI_DEPLOY_MAX_TORCHES,
    ray_obstructed: bool = False,
) -> dict[str, Any]:
    """Estimate Deploy-mode landing spread and Torch count needed (N=3..12).

    Uses the live-verified closed-form law (Cycle 8, mass-independent):
      Spread_UI(d, N) = 1.61394 * Spread_MCP(d, 3) / sqrt((N-1)(N-2)/2)
    where clear-ray `Spread_MCP(d, 3) = 3.0e-6 * d`.
    """
    max_n = max(UI_DEPLOY_MIN_TORCHES, min(UI_DEPLOY_MAX_TORCHES, int(max_torches)))
    if mcp_spread_m is not None:
        base_mcp_spread_m = float(mcp_spread_m)
    else:
        eff_dist_m = float(distance_m) if distance_m and distance_m > 0 else (
            float(distance_ly) * LY_METERS if distance_ly and distance_ly > 0 else 0.0
        )
        base_mcp_spread_m = eff_dist_m * CLEAR_RAY_SPREAD_FRACTION

    base_mcp_spread_ls = base_mcp_spread_m / LS_METERS
    ui_spread_3_ls = base_mcp_spread_ls * UI_TO_MCP_SPREAD_RATIO

    ui_spread_by_torches: dict[str, float] = {}
    mcp_spread_ls_by_torches: dict[str, float] = {}
    for n in range(UI_DEPLOY_MIN_TORCHES, max_n + 1):
        factor = math.sqrt((n - 1) * (n - 2) / 2.0)
        ui_spread_by_torches[str(n)] = round(ui_spread_3_ls / factor, 1)
        mcp_spread_ls_by_torches[str(n)] = round(base_mcp_spread_ls / factor, 1)

    factor_max = math.sqrt((max_n - 1) * (max_n - 2) / 2.0)
    min_safe_bubble_ls_3 = round(base_mcp_spread_ls / max_spread_ratio, 1) if max_spread_ratio > 0 else None
    min_safe_bubble_ls_12 = (
        round((base_mcp_spread_ls / factor_max) / max_spread_ratio, 1) if max_spread_ratio > 0 else None
    )

    recommended_torches: int | None = None
    achievable_in_mcp = False
    achievable_in_ui = False
    landing_confidence_3: str | None = None
    landing_confidence_12: str | None = None

    if bubble_ls is not None and bubble_ls > 0:
        if ray_obstructed:
            landing_confidence_3 = "very_low"
            landing_confidence_12 = "very_low"
        else:
            mcp_ratio_3 = base_mcp_spread_ls / bubble_ls
            mcp_ratio_max = (base_mcp_spread_ls / factor_max) / bubble_ls
            landing_confidence_3 = _confidence_band(mcp_ratio_3, max_spread_ratio)
            landing_confidence_12 = _confidence_band(mcp_ratio_max, max_spread_ratio)
            for n in range(UI_DEPLOY_MIN_TORCHES, max_n + 1):
                factor = math.sqrt((n - 1) * (n - 2) / 2.0)
                if (base_mcp_spread_ls / factor) / bubble_ls <= max_spread_ratio:
                    recommended_torches = n
                    break
            achievable_in_mcp = recommended_torches == UI_DEPLOY_MIN_TORCHES
            achievable_in_ui = recommended_torches is not None

    return {
        "ray_obstructed": ray_obstructed,
        "max_spread_ratio": max_spread_ratio,
        "bubble_ls": bubble_ls,
        "mcp_spread_3_ls": round(base_mcp_spread_ls, 1),
        "ui_spread_3_ls": round(ui_spread_3_ls, 1),
        "ui_spread_12_ls": ui_spread_by_torches[str(max_n)],
        "min_safe_bubble_ls_3": min_safe_bubble_ls_3,
        "min_safe_bubble_ls_12": min_safe_bubble_ls_12,
        "recommended_torches": recommended_torches,
        "achievable_in_mcp": achievable_in_mcp,
        "achievable_in_ui": achievable_in_ui,
        "landing_confidence_3": landing_confidence_3,
        "landing_confidence_12": landing_confidence_12,
        "ui_spread_by_torches": ui_spread_by_torches,
        "mcp_spread_ls_by_torches": mcp_spread_ls_by_torches,
        "note": (
            "Ghost Protocol deploy_cast caps at N=3; N=4..12 requires manual client Deploy UI. "
            "Unvisited bubble_ls is a placeholder; observed tail landings reach ~3x UI spread (~5x MCP)."
        ),
    }


def check_interstellar_safety(
    quote: dict[str, Any],
    map_info: dict[str, Any] | None,
    *,
    current_system_name: str | None = None,
    current_system_id: int | str | None = None,
    distance_ly: float | None = None,
    destination_visited: bool | None = None,
    max_spread_ratio: float = 0.20,
    min_arrival: float = 1.0,
) -> dict[str, Any]:
    """Validate an interstellar cast quote against Caustic overshoot and cast gates."""
    reasons: list[str] = []
    warnings: list[str] = []
    origin_caustic = is_caustic_system(current_system_name, current_system_id)

    if destination_visited is None and isinstance(map_info, dict):
        if "body" in map_info or "celestials" in map_info:
            destination_visited = bool(map_info.get("body") or map_info.get("celestials"))

    if destination_visited is False:
        warnings.append(
            "unvisited_destination_size_placeholder: get_map_info LS on unvisited systems "
            "is an inflated placeholder and may shrink sharply on arrival"
        )

    if origin_caustic and distance_ly is not None and distance_ly <= 0.05:
        reasons.append("caustic_zero_ly_trap")

    if quote.get("walled"):
        reasons.append("walled")

    if not quote.get("castable"):
        why = quote.get("why_not")
        reasons.append(f"not_castable: {why}" if why else "not_castable")

    arrival = quote.get("arrival")
    arrival_val = float(arrival) if arrival is not None else 0.0
    if arrival_val < min_arrival:
        reasons.append(f"low_arrival: {arrival_val:.5f} < {min_arrival:.5f}")

    break_chance = quote.get("break_chance")
    if isinstance(break_chance, (int, float)) and float(break_chance) > 0.0:
        reasons.append(f"ray_obstructed: break_chance={float(break_chance):.3g} > 0")

    temp_k = float(quote.get("temperature_k") or 0.0)
    heat_k = float(quote.get("heat_k") or 0.0)
    heat_limit_k = float(quote.get("heat_limit_k") or 800.0)
    if temp_k + heat_k > heat_limit_k:
        reasons.append(f"thermal_limit: {temp_k:.1f}+{heat_k:.1f}K > {heat_limit_k:.1f}K")

    size_ls = parse_system_size_ls(map_info)
    bubble_m = size_ls * LS_METERS if size_ls is not None else None
    spread_raw = quote.get("landing_spread")
    spread_m = float(spread_raw) if spread_raw is not None else None
    spread_ratio: float | None = None

    dist_m = float(quote.get("distance") or 0.0)
    if dist_m <= 0.0 and distance_ly is not None and distance_ly > 0.1:
        dist_m = float(distance_ly) * LY_METERS
    if dist_m >= 1e15 and spread_m is not None:
        clear_baseline = dist_m * CLEAR_RAY_SPREAD_FRACTION
        if spread_m > 10.0 * clear_baseline:
            reasons.append(
                f"ray_obstructed_spread_anomaly: spread {spread_m/1e12:.2f} Tm is "
                f"{spread_m/clear_baseline:.0f}x clear baseline"
            )

    if bubble_m is None:
        reasons.append("missing_destination_size")
    elif spread_m is not None:
        spread_ratio = spread_m / bubble_m
        if spread_m > bubble_m * max_spread_ratio:
            reasons.append(
                f"caustic_overshoot_risk: spread {spread_m/1e9:.1f} Gm > "
                f"{max_spread_ratio:.2f} x bubble {bubble_m/1e9:.1f} Gm ({spread_ratio:.2f}x)"
            )

    ray_obstructed = any(r.startswith("ray_obstructed") for r in reasons)
    torch_estimate = estimate_deploy_torches(
        distance_m=dist_m if dist_m > 0 else None,
        distance_ly=distance_ly,
        mcp_spread_m=spread_m,
        bubble_ls=size_ls,
        max_spread_ratio=max_spread_ratio,
        ray_obstructed=ray_obstructed,
    )

    return {
        "safe": len(reasons) == 0,
        "reasons": reasons,
        "warnings": warnings,
        "destination_visited": destination_visited,
        "break_chance": break_chance,
        "spread_m": spread_m,
        "bubble_ls": size_ls,
        "bubble_m": bubble_m,
        "spread_ratio": round(spread_ratio, 4) if spread_ratio is not None else None,
        "arrival": arrival_val,
        "is_caustic_origin": origin_caustic,
        "torch_estimate": torch_estimate,
    }


def seg_point_dist(a: list[float], b: list[float], p: list[float]) -> tuple[float, float]:
    """Minimum distance from point p to segment [a, b], plus t in [0, 1]."""
    ab = vsub(b, a)
    ab2 = vdot(ab, ab)
    if ab2 == 0:
        return vnorm(vsub(p, a)), 0.0
    t = max(0.0, min(1.0, vdot(vsub(p, a), ab) / ab2))
    closest = vadd(a, vscale(ab, t))
    return vnorm(vsub(p, closest)), t


def check_route_sun_clearance(
    start_pos: list[float],
    end_pos: list[float],
    suns: list[dict[str, Any]],
) -> tuple[dict[str, Any] | None, list[dict[str, Any]]]:
    """Return `(worst_dict, issues_list)` for segment `[start_pos, end_pos]` vs Stars.

    Occluded if:
      1) `0.01 < t < 0.99` and `d_min < 200 Gm` and `d_min < max(30 Gm, 0.90 * min(d_a, d_b))`
      2) OR `d_min < 15 Gm` (dangerously close to a Sun regardless of `t`).
    """
    worst = None
    issues = []
    for s in suns:
        sp = s["position"]
        d_a = vnorm(vsub(start_pos, sp))
        d_b = vnorm(vsub(end_pos, sp))
        d_min, t = seg_point_dist(start_pos, end_pos, sp)
        min_ep = min(d_a, d_b)
        interior_dip = (0.01 < t < 0.99) and (d_min < 200e9) and (d_min < max(30e9, 0.90 * min_ep))
        too_close = d_min < 15e9
        item = {
            "sun": s["name"],
            "d_min_m": d_min,
            "d_min_gm": round(d_min / 1e9, 2),
            "t": round(t, 3),
            "d_a_gm": round(d_a / 1e9, 2),
            "d_b_gm": round(d_b / 1e9, 2),
            "interior_dip": interior_dip,
            "too_close": too_close,
        }
        if worst is None or d_min < worst["d_min_m"]:
            worst = item
        if interior_dip or too_close:
            issues.append(item)
    return worst, issues


def pick_dogleg_waypoint(
    start_pos: list[float],
    end_pos: list[float],
    suns: list[dict[str, Any]],
    extra_offset_gm: float | None = None,
) -> tuple[list[float], dict[str, Any] | None, dict[str, Any] | None, float, bool]:
    """Select an off-ecliptic/radial waypoint clearing all interior Sun dips."""
    mid = vscale(vadd(start_pos, end_pos), 0.5)
    max_sun_r = 80e9
    if suns:
        max_sun_r = max(
            max(vnorm(vsub(start_pos, s["position"])), vnorm(vsub(end_pos, s["position"])))
            for s in suns
        )
    offsets = [
        60e9,
        120e9,
        200e9,
        300e9,
        500e9,
        max(1.5 * max_sun_r, 80e9),
        max(2.5 * max_sun_r, 120e9),
        max(4.0 * max_sun_r, 160e9),
    ]
    if extra_offset_gm:
        offsets.insert(0, extra_offset_gm * 1e9)
    dirs = [[0.0, 1.0, 0.0], [0.0, -1.0, 0.0]]
    if suns:
        nearest = min(suns, key=lambda s: vnorm(vsub(mid, s["position"])))
        rad = vsub(mid, nearest["position"])
        if vnorm(rad) > 1e6:
            dirs.append(vunit(rad))
        else:
            dirs.append([1.0, 0.0, 0.0])
            dirs.append([0.0, 0.0, 1.0])

    candidates = []
    for off in offsets:
        for d in dirs:
            wp = vadd(mid, vscale(d, off))
            w1, i1 = check_route_sun_clearance(start_pos, wp, suns)
            w2, i2 = check_route_sun_clearance(wp, end_pos, suns)
            min_sun_wp = min(vnorm(vsub(wp, s["position"])) for s in suns) if suns else 1e18
            has_dip = any(
                x["interior_dip"] or (0.01 < x["t"] < 0.99 and x["too_close"])
                for x in (i1 + i2)
            )
            min_clr = min(w1["d_min_m"] if w1 else 1e18, w2["d_min_m"] if w2 else 1e18, min_sun_wp)
            total_dist = vnorm(vsub(wp, start_pos)) + vnorm(vsub(end_pos, wp))
            tertiary = total_dist if not has_dip else -min_clr
            candidates.append(
                (0 if not has_dip else 1, 0 if min_clr >= 30e9 else 1, tertiary, wp, w1, w2, min_sun_wp, has_dip)
            )
    candidates.sort(key=lambda c: (c[0], c[1], c[2]))
    best = candidates[0]
    return best[3], best[4], best[5], best[6], best[7]


def list_all_cast_targets(
    char: str,
    program: str | None = None,
    *,
    max_pages: int = 10,
) -> list[dict[str, Any]]:
    """Return all cast targets across paginated `list_cast_targets` responses."""
    targets: list[dict[str, Any]] = []
    offset = 0
    for _ in range(max(1, max_pages)):
        args = {"offset": offset} if offset else {}
        page = aoo.call("list_cast_targets", args, character=char, program=program)
        if not isinstance(page, dict):
            break
        batch = page.get("targets") or []
        if not isinstance(batch, list) or not batch:
            break
        targets.extend(t for t in batch if isinstance(t, dict))
        if not page.get("truncated"):
            break
        offset += len(batch)
    return targets


def classify_cast_quote_blocker(quote: dict[str, Any] | None) -> tuple[bool, bool, str]:
    """Classify a `get_cast_quote` response as `(is_blocked, is_ship_level, reason)`.

    Ship-level blockers cannot be cleared by pointing along a different vector.
    """
    if not isinstance(quote, dict):
        return False, False, ""

    why_not = str(quote.get("why_not") or "").strip()

    if quote.get("fuel_short"):
        need = quote.get("fuel_kg")
        held = quote.get("fuel_held_kg")
        if why_not:
            return True, True, why_not
        if need is not None and held is not None:
            return True, True, f"fuel short (need {float(need):.1f} kg, held {float(held):.1f} kg)"
        return True, True, "fuel short"

    if quote.get("no_generator"):
        return True, True, why_not or "no running generator"
    if quote.get("over_capacity"):
        return True, True, why_not or "over cast mass capacity"
    if quote.get("walled"):
        return True, True, why_not or "insufficient spare generator power"

    settle = float(quote.get("settle_left_s") or 0.0)
    if settle > 0.0:
        return True, True, why_not or f"emitters settling ({settle:.1f}s)"

    cooldown = float(quote.get("cooldown_s") or 0.0)
    if cooldown > 0.0:
        return True, True, why_not or f"cast cooldown ({cooldown:.1f}s)"

    temp = quote.get("temperature_k")
    heat = quote.get("heat_k")
    hlim = quote.get("heat_limit_k")
    if temp is not None and heat is not None and hlim is not None and (float(temp) + float(heat) > float(hlim)):
        return True, True, why_not or f"thermal limit ({float(temp):.1f}+{float(heat):.1f}K > {float(hlim):.1f}K)"

    if quote.get("warning"):
        return True, False, str(quote.get("warning"))

    arrival = quote.get("arrival")
    if arrival is not None and float(arrival) <= 0.0:
        return True, False, why_not or "arrival=0 (obstructed)"

    if quote.get("castable") is False:
        return True, False, why_not or "not castable"

    return False, False, ""


def _vcross(a: list[float], b: list[float]) -> list[float]:
    return [
        a[1] * b[2] - a[2] * b[1],
        a[2] * b[0] - a[0] * b[2],
        a[0] * b[1] - a[1] * b[0],
    ]


def build_orthogonal_directions(forward: list[float]) -> list[tuple[str, list[float]]]:
    """Return 5 unit vectors orthogonal/opposite to `forward` for escape-hop probing."""
    f = vunit(forward) if vnorm(forward) > 1e-6 else [1.0, 0.0, 0.0]
    helper = [1.0, 0.0, 0.0] if abs(f[1]) > 0.9 else [0.0, 1.0, 0.0]
    right = vunit(_vcross(f, helper))
    up = vunit(_vcross(right, f))
    return [
        ("90_right", right),
        ("180_reverse", [-f[0], -f[1], -f[2]]),
        ("90_left", [-right[0], -right[1], -right[2]]),
        ("90_up", up),
        ("90_down", [-up[0], -up[1], -up[2]]),
    ]


def _vec3(raw: Any, default: list[float]) -> list[float]:
    if isinstance(raw, dict):
        return [
            float(raw.get("x", default[0])),
            float(raw.get("y", default[1])),
            float(raw.get("z", default[2])),
        ]
    if isinstance(raw, (list, tuple)) and len(raw) >= 3:
        return [float(raw[0]), float(raw[1]), float(raw[2])]
    return list(default)


def try_emergency_cargo_refuel(
    char: str,
    program: str | None = None,
) -> dict[str, Any]:
    """Attempt to top up fuel bays from cargo fuel stacks using positive integer amounts."""
    def _call(cmd: str, args: dict[str, Any] | None = None) -> dict[str, Any]:
        return aoo.call(cmd, args or {}, character=char, program=program)

    return aoo.refuel_from_cargo(_call)


def find_escape_hop_vector(
    char: str,
    distance_m: float = 1_000_000.0,
    *,
    program: str | None = None,
    auto_refuel: bool = False,
) -> dict[str, Any]:
    """Probe the current 0° heading and 5 orthogonal directions for a clear escape hop."""
    dist_m = max(1000.0, float(distance_m))
    base_args: dict[str, Any] = {"target_id": 0, "distance": dist_m}
    q0 = aoo.call("get_cast_quote", base_args, character=char, program=program)
    blocked, ship_level, reason = classify_cast_quote_blocker(q0)

    refuel_result: dict[str, Any] | None = None
    if blocked and ship_level and isinstance(q0, dict) and q0.get("fuel_short") and auto_refuel:
        refuel_result = try_emergency_cargo_refuel(char, program=program)
        if refuel_result.get("loaded"):
            time.sleep(0.5)
            q0 = aoo.call("get_cast_quote", base_args, character=char, program=program)
            blocked, ship_level, reason = classify_cast_quote_blocker(q0)

    if not blocked:
        out: dict[str, Any] = {
            "ready": True,
            "label": "heading_0",
            "ship_blocked": False,
            "plot_args": {"target_id": 0, "distance": dist_m, "align": True},
            "quote": q0,
        }
        if refuel_result is not None:
            out["refuel"] = refuel_result
        return out

    if ship_level:
        out = {
            "ready": False,
            "ship_blocked": True,
            "reason": reason,
            "quote": q0,
        }
        if refuel_result is not None:
            out["refuel"] = refuel_result
        return out

    state = aoo.call("get_ship_state", {}, character=char, program=program)
    pos = _vec3((state or {}).get("position"), [0.0, 0.0, 0.0])
    vel = _vec3((state or {}).get("velocity"), [1.0, 0.0, 0.0])
    fwd = vunit(vel) if vnorm(vel) > 1e-6 else [1.0, 0.0, 0.0]

    for label, direction in build_orthogonal_directions(fwd):
        cand_args: dict[str, Any] = {
            "target_id": 0,
            "distance": dist_m,
            "x": pos[0] + direction[0] * dist_m,
            "y": pos[1] + direction[1] * dist_m,
            "z": pos[2] + direction[2] * dist_m,
        }
        try:
            qi = aoo.call("get_cast_quote", cand_args, character=char, program=program)
        except Exception:
            continue
        iblocked, iship, _iwhy = classify_cast_quote_blocker(qi)
        if not iblocked:
            cand_args["align"] = True
            return {
                "ready": True,
                "label": label,
                "ship_blocked": False,
                "plot_args": cand_args,
                "quote": qi,
            }
        if iship:
            return {
                "ready": False,
                "ship_blocked": True,
                "reason": _iwhy,
                "quote": qi,
            }

    return {
        "ready": False,
        "ship_blocked": False,
        "reason": reason or "no clear orthogonal vector",
        "quote": q0,
    }


def exit_cast_hud_mode(char: str, program: str | None = None) -> bool:
    """Exit Cast HUD mode by toggling `ready_module` on an online armable module."""
    abilities = aoo.call("list_abilities", {}, character=char, program=program)
    mods = abilities.get("modules") if isinstance(abilities, dict) else None
    if not isinstance(mods, list):
        return False
    armable_id = None
    for m in mods:
        if (
            isinstance(m, dict)
            and m.get("online")
            and m.get("slot_mode") in ("skill_shot", "scan")
            and m.get("module_id") is not None
        ):
            armable_id = m["module_id"]
            break
    if armable_id is None:
        return False
    try:
        aoo.call("ready_module", {"module_id": armable_id, "ready": True}, character=char, program=program)
        time.sleep(0.25)
        aoo.call("ready_module", {"module_id": armable_id, "ready": False}, character=char, program=program)
        return True
    except Exception:
        return False


def find_gate_cast_target(gate: dict[str, Any], char: str, program: str | None = None) -> int | str | None:
    dest_name = gate["name"].replace("Stargate (", "").rstrip(")")
    all_targets = list_all_cast_targets(char, program=program)
    targets = [t for t in all_targets if t.get("name") == dest_name or t.get("name") == gate["name"]]
    if targets:
        return targets[0]["target_id"]
    mi = aoo.call("get_map_info", {}, character=char, program=program)
    for c in mi.get("celestials", []):
        if c.get("name") == gate["name"] or c.get("name") == dest_name:
            return c["item_id"]
    return None


def wait_for_cast_arrival(
    char: str,
    start_pos: list[float],
    timeout_s: int = 180,
    program: str | None = None,
) -> tuple[dict[str, Any], dict[str, Any]]:
    deadline = time.time() + timeout_s
    last_phase = None
    while time.time() < deadline:
        st = aoo.call("get_cast_status", {}, character=char, program=program)
        phase = st.get("phase") or {}
        pname = phase.get("name")
        pleft = phase.get("left_s")
        if pname != last_phase:
            print(f"[CAST] phase={pname} left_s={pleft}", flush=True)
            last_phase = pname
        ship = aoo.call("get_ship_state", {}, character=char, program=program)
        pos = ship.get("position")
        moved = vnorm(vsub(pos, start_pos)) if pos and start_pos else 0.0
        if pname == "landing" and (pleft is None or pleft <= 0.05) and moved > 1000:
            time.sleep(1.5)
            return ship, st
        if pname in (None, "", "idle") and moved > 10000:
            time.sleep(1.0)
            return ship, st
        if pname == "aborted":
            raise RuntimeError(f"Cast aborted: {st}")
        time.sleep(1.5)
    raise RuntimeError(f"Cast timed out after {timeout_s}s")


def _sanitize_log_text(text: Any) -> str:
    """Redact private coordinates/callsigns/item IDs and escape Markdown table pipes."""
    s = str(text if text is not None else "")
    s = s.replace("\r", " ").replace("\n", " ").replace("|", "/")
    s = _COORD_TUPLE_RE.sub("[redacted-coords]", s)
    s = _CALLSIGN_RE.sub("#REDACTED", s)
    s = _ITEM_ID_RE.sub("ID_REDACTED", s)
    s = re.sub(r"\s+", " ", s).strip()
    return s


def _capture_cast_telemetry(char: str, program: str | None = None) -> dict[str, Any]:
    """Best-effort telemetry snapshot before a Cast (never raises)."""
    snap: dict[str, Any] = {}
    for key, cmd in (
        ("vitals", "get_vitals"),
        ("stats", "get_ship_stats"),
        ("sections", "list_sections"),
        ("modules", "list_modules"),
        ("temp", "get_temperature"),
        ("ship", "get_ship_state"),
    ):
        try:
            snap[key] = aoo.call(cmd, {}, character=char, program=program)
        except Exception:
            snap[key] = None
    return snap


def _append_raw_fuel_log_row(
    *,
    scope: str,
    route: str,
    distance: str,
    mass: str,
    fuel_type: str,
    mode: str,
    quoted_fuel: str,
    actual_burn: str,
    factors: str,
    log_path: Path | None = None,
) -> None:
    target = log_path or FUEL_LOG_PATH
    try:
        ts = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
        cols = [
            ts,
            _sanitize_log_text(scope),
            _sanitize_log_text(route),
            _sanitize_log_text(distance),
            _sanitize_log_text(mass),
            _sanitize_log_text(fuel_type),
            _sanitize_log_text(mode),
            _sanitize_log_text(quoted_fuel),
            _sanitize_log_text(actual_burn),
            _sanitize_log_text(factors),
        ]
        row = "| " + " | ".join(cols) + " |\n"
        target.parent.mkdir(parents=True, exist_ok=True)
        if not target.exists() or target.stat().st_size == 0:
            target.write_text(_FUEL_LOG_HEADER + row, encoding="utf-8")
        else:
            with target.open("a", encoding="utf-8") as fh:
                fh.write(row)
    except Exception:
        pass


def append_cast_fuel_log(
    *,
    scope: str,
    route: str,
    distance_m: float | None = None,
    distance_ly: float | None = None,
    quote: dict[str, Any] | None = None,
    pre_tel: dict[str, Any] | None = None,
    post_vitals: dict[str, Any] | None = None,
    post_temp: dict[str, Any] | None = None,
    mode: str | None = None,
    note: str | None = None,
    log_path: Path | None = None,
) -> None:
    """Format and append an OPSEC-safe Cast fuel row to docs/fuel-consumption.md."""
    q = quote or {}
    pre = pre_tel or {}
    v0 = pre.get("vitals") or {}
    v1 = post_vitals or {}
    stats = pre.get("stats") or {}
    secs = pre.get("sections") or {}
    mods = (pre.get("modules") or {}).get("modules") or []
    t0 = pre.get("temp") or {}
    t1 = post_temp or {}

    # Distance formatting
    if scope.startswith("inter") and distance_ly is not None:
        dist_str = f"{distance_ly:.2f} ly"
    elif distance_m is not None:
        dist_str = f"{distance_m / 1e9:.2f} Gm ({distance_m / LS_METERS:.1f} LS)"
    elif isinstance(q.get("distance"), (int, float)):
        dm = float(q["distance"])
        dist_str = f"{dm / 1e9:.2f} Gm ({dm / LS_METERS:.1f} LS)"
    else:
        dist_str = "unknown"

    # Mass / payload formatting
    mass_parts: list[str] = []
    raw_mass = stats.get("mass")
    if isinstance(raw_mass, (int, float)) and raw_mass > 0:
        mass_t = float(raw_mass) / 1000.0 if raw_mass > 100_000 else float(raw_mass)
        mass_parts.append(f"{mass_t:.1f} t")
    else:
        sec_list = secs.get("sections") or []
        if sec_list:
            tot_load = sum(float(s.get("load_t") or 0.0) for s in sec_list if isinstance(s, dict))
            if tot_load > 0:
                mass_parts.append(f"load {tot_load:.1f} t")
    if isinstance(q.get("payload_kg"), (int, float)):
        mass_parts.append(f"payload {float(q['payload_kg']) / 1000.0:.1f} t")
    elif isinstance(v0.get("cargo_used"), (int, float)):
        mass_parts.append(f"cargo {float(v0['cargo_used']):.1f} m3")
    mass_str = "; ".join(mass_parts) if mass_parts else "unknown"

    # Fuel type / bays & emitters
    bays_on = 0
    torches_on = 0
    has_ejector = False
    gens: list[str] = []
    for m in mods:
        if not isinstance(m, dict):
            continue
        tn = str(m.get("type_name") or "")
        on = bool(m.get("online"))
        if "Fuel Bay" in tn and on:
            bays_on += 1
        elif ("Cast Torch" in tn or "Lantern" in tn) and on:
            torches_on += 1
        elif "Torch Ejector" in tn:
            has_ejector = True
        elif any(g in tn for g in ("Reactor", "Generator")) and on:
            gens.append(tn)
    fuel_label = "fuel"
    if any("C-Reactor" in g or "Crude Generator" in g for g in gens):
        fuel_label = "C-Fuel"
    elif any("D-Reactor" in g or "Field Generator" in g for g in gens):
        fuel_label = "D-Fuel"
    elif isinstance(v0.get("fuel_capacity"), (int, float)) and bays_on > 0:
        cap_per_bay = float(v0["fuel_capacity"]) / bays_on
        fuel_label = "C-Fuel" if cap_per_bay > 2000 else "D-Fuel"
    fuel_type_str = f"{fuel_label} ({bays_on} bays)" if bays_on else fuel_label
    mode_str = mode or (f"{torches_on}x fitted" + (" +ejector" if has_ejector else ""))

    # Quoted fuel
    q_tot = q.get("fuel_kg")
    q_open = q.get("fuel_open_kg")
    q_trv = q.get("fuel_travel_kg")
    if scope == "inter-deploy" or q_tot is None:
        quoted_str = "null (deploy_cast)" if scope == "inter-deploy" else "unknown"
    else:
        detail = []
        if isinstance(q_open, (int, float)):
            detail.append(f"open {float(q_open):.2f}")
        if isinstance(q_trv, (int, float)):
            detail.append(f"travel {float(q_trv):.2f}")
        quoted_str = f"{float(q_tot):.2f}" + (f" ({' + '.join(detail)})" if detail else "")

    # Actual burn delta
    f0 = v0.get("fuel")
    f1 = v1.get("fuel")
    if isinstance(f0, (int, float)) and isinstance(f1, (int, float)):
        actual_str = f"{float(f0) - float(f1):.2f} ({float(f0):.1f} -> {float(f1):.1f})"
    else:
        actual_str = "unknown"

    # Other factors
    factors: list[str] = []
    for k, fmt in (
        ("charge_s", "charge_s={:.1f}"),
        ("charge_need", "cap_need={:.1f}"),
        ("wall_mw", "wall_mw={:.2f}"),
        ("heat_k", "heat_k={:.1f}"),
        ("arrival", "arr={:.2f}"),
    ):
        val = q.get(k)
        if isinstance(val, (int, float)):
            factors.append(fmt.format(float(val)))
    if q.get("break_chance") is not None:
        factors.append(f"break={q.get('break_chance')}")
    if isinstance(t0.get("external"), (int, float)):
        factors.append(f"ext0={float(t0['external']):.1f}K")
    if isinstance(t1.get("external"), (int, float)):
        factors.append(f"ext1={float(t1['external']):.1f}K")
    if isinstance(v0.get("power_load"), (int, float)):
        factors.append(f"pwr={float(v0['power_load']):.3f}MW")
    if isinstance(v0.get("fuel_burn_per_minute"), (int, float)):
        factors.append(f"burn={float(v0['fuel_burn_per_minute']):.3f}/m")
    sec_cnt = len(secs.get("sections") or [])
    if sec_cnt:
        factors.append(f"sec={sec_cnt}")
    if note:
        factors.append(str(note))

    _append_raw_fuel_log_row(
        scope=scope,
        route=route,
        distance=dist_str,
        mass=mass_str,
        fuel_type=fuel_type_str,
        mode=mode_str,
        quoted_fuel=quoted_str,
        actual_burn=actual_str,
        factors="; ".join(factors) if factors else "-",
        log_path=log_path,
    )


def _fmt_pos3(pos: Any) -> str:
    if isinstance(pos, (list, tuple)) and len(pos) >= 3 and all(isinstance(v, (int, float)) for v in pos[:3]):
        return f"[{float(pos[0]):.1f}, {float(pos[1]):.1f}, {float(pos[2]):.1f}]"
    if isinstance(pos, str) and pos.strip():
        return pos.strip()
    return "unknown"


def _escape_md_cell(text: Any) -> str:
    s = str(text if text is not None else "")
    s = s.replace("\r", " ").replace("\n", " ").replace("|", "/")
    return re.sub(r"\s+", " ", s).strip()


def _append_raw_location_log_row(
    *,
    scope: str,
    origin_system: str,
    dest_system: str,
    route: str,
    start_pos: Any,
    land_pos: Any,
    delta_distance: str,
    quoted_spread: str,
    notes: str,
    log_path: Path | None = None,
) -> None:
    target = log_path or LOCATION_LOG_PATH
    try:
        ts = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
        cols = [
            ts,
            _escape_md_cell(scope),
            _escape_md_cell(origin_system),
            _escape_md_cell(dest_system),
            _escape_md_cell(route),
            _escape_md_cell(_fmt_pos3(start_pos)),
            _escape_md_cell(_fmt_pos3(land_pos)),
            _escape_md_cell(delta_distance),
            _escape_md_cell(quoted_spread),
            _escape_md_cell(notes),
        ]
        row = "| " + " | ".join(cols) + " |\n"
        target.parent.mkdir(parents=True, exist_ok=True)
        if not target.exists() or target.stat().st_size == 0:
            target.write_text(_LOCATION_LOG_HEADER + row, encoding="utf-8")
        else:
            with target.open("a", encoding="utf-8") as fh:
                fh.write(row)
    except Exception:
        pass


def append_cast_location_log(
    *,
    scope: str,
    origin_system: str,
    dest_system: str,
    route: str,
    start_pos: Any,
    land_pos: Any,
    distance_m: float | None = None,
    distance_ly: float | None = None,
    quote: dict[str, Any] | None = None,
    notes: str | None = None,
    log_path: Path | None = None,
) -> None:
    """Append exact 3D start/landing coordinates to gitignored docs/location_history.md."""
    q = quote or {}
    if scope.startswith("inter") and distance_ly is not None:
        delta_str = f"{distance_ly:.2f} ly"
    elif distance_m is not None:
        delta_str = f"{distance_m / 1e9:.2f} Gm ({distance_m / LS_METERS:.1f} LS)"
    elif isinstance(q.get("distance"), (int, float)):
        dm = float(q["distance"])
        delta_str = f"{dm / 1e9:.2f} Gm ({dm / LS_METERS:.1f} LS)"
    else:
        delta_str = "unknown"

    spread_m = q.get("landing_spread")
    if isinstance(spread_m, (int, float)):
        sm = float(spread_m)
        spread_str = f"{sm / LS_METERS:.1f} LS" if sm >= LS_METERS else f"{sm:.1f} m"
    else:
        spread_str = "-"

    _append_raw_location_log_row(
        scope=scope,
        origin_system=origin_system,
        dest_system=dest_system,
        route=route,
        start_pos=start_pos,
        land_pos=land_pos,
        delta_distance=delta_str,
        quoted_spread=spread_str,
        notes=notes or "-",
        log_path=log_path,
    )


def _run_post_cast_trilateration(char: str, system_id: Any = None, program: str | None = None) -> None:
    """Best-effort, non-fatal trilateration snapshot + solve after landing."""
    if not TRILAT_SCRIPT.exists():
        return
    try:
        snap_cmd = [sys.executable, str(TRILAT_SCRIPT), "snapshot", "--character", char]
        if program:
            snap_cmd.extend(["--program", program])
        subprocess.run(snap_cmd, capture_output=True, text=True, timeout=15)
        if system_id is not None and str(system_id).strip():
            subprocess.run(
                [sys.executable, str(TRILAT_SCRIPT), "solve", "--system-id", str(system_id)],
                capture_output=True,
                text=True,
                timeout=15,
            )
    except Exception:
        pass


def wait_for_settle_and_plot(
    char: str,
    args: dict[str, Any],
    label: str,
    program: str | None = None,
) -> tuple[dict[str, Any], dict[str, Any]]:
    quote: dict[str, Any] = {}
    quote_args = {k: v for k, v in args.items() if k != "align"}
    for _ in range(20):
        quote = aoo.call("get_cast_quote", quote_args, character=char, program=program)
        dist = quote.get("distance") or 0
        why_not = quote.get("why_not") or ""
        settle = float(quote.get("settle_left_s") or 0)
        cooldown = float(quote.get("cooldown_s") or 0)
        print(
            f"[QUOTE] {label}: arrival={quote.get('arrival')} fuel_kg={quote.get('fuel_kg')} "
            f"fuel_held={quote.get('fuel_held_kg')} fuel_short={quote.get('fuel_short')} "
            f"temp_k={quote.get('temperature_k')} heat_k={quote.get('heat_k')} limit={quote.get('heat_limit_k')} "
            f"dist_gm={round(dist/1e9, 2)} castable={quote.get('castable')} why_not={why_not!r}",
            flush=True,
        )
        if not quote.get("castable") and (
            settle > 0 or cooldown > 0 or "recharg" in why_not.lower() or "settl" in why_not.lower() or "cool" in why_not.lower()
        ):
            wait_s = max(settle, cooldown, 3.0) + 1.5
            print(f"[CAST] Waiting {wait_s:.1f}s for emitter settle/recharge...", flush=True)
            time.sleep(min(wait_s, 30.0))
            continue
        break
    if not quote.get("castable"):
        raise RuntimeError(f"Not castable ({label}): {quote.get('why_not')}")
    if (quote.get("arrival") or 0) < 1.0:
        raise RuntimeError(f"Unsafe arrival probability ({label}): {quote.get('arrival')}")
    if quote.get("fuel_short"):
        raise RuntimeError(f"Fuel short ({label}): {quote.get('fuel_kg')} > {quote.get('fuel_held_kg')}")
    charge_s = float(quote.get("charge_s") or 0)
    pre_tel = _capture_cast_telemetry(char, program)
    ship = pre_tel.get("ship") or aoo.call("get_ship_state", {}, character=char, program=program)
    start_pos = ship["position"]
    sys_name = str(ship.get("solar_system_name") or ship.get("solar_system_id") or "")
    route_label = f"{sys_name}: {label}" if sys_name else label
    scope = "intra" if quote.get("within_system", True) else "inter"
    plot_args = dict(args)
    plot_args.setdefault("align", True)
    plot = aoo.call("cast_plot", plot_args, character=char, program=program)
    print(f"[PLOT] {label}: {json.dumps(plot)[:280]}", flush=True)
    t0 = time.time()
    last_off_rad: float | None = None
    last_realign_ts = t0
    while time.time() - t0 < max(90, charge_s + 45):
        st = aoo.call("get_cast_status", {}, character=char, program=program)
        pinfo = st.get("plot") or {}
        if st.get("plotted") and pinfo.get("aligned") is True:
            break
        if st.get("can_commit"):
            break
        off_raw = pinfo.get("off_rad")
        off_rad = float(off_raw) if isinstance(off_raw, (int, float)) else None
        now = time.time()
        if (
            off_rad is not None
            and last_off_rad is not None
            and (now - last_realign_ts) >= 4.0
            and off_rad >= last_off_rad - 0.005
        ):
            print(f"[ALIGN] {label}: stalled at off_rad={off_rad:.4f}, re-plotting...", flush=True)
            aoo.call("cast_plot", plot_args, character=char, program=program)
            last_realign_ts = now
        last_off_rad = off_rad
        time.sleep(1.5)
    try:
        for c_attempt in range(3):
            commit = aoo.call("cast_commit", {}, character=char, program=program)
            print(f"[COMMIT] {label} (try {c_attempt+1}): {json.dumps(commit)[:280]}", flush=True)
            time.sleep(2.0)
            st = aoo.call("get_cast_status", {}, character=char, program=program)
            pname = (st.get("phase") or {}).get("name")
            if st.get("charging") or pname in ("charge", "formation", "transit"):
                break
            ship_now = aoo.call("get_ship_state", {}, character=char, program=program)
            if vnorm(vsub(ship_now["position"], start_pos)) > 10000:
                break
            print(f"[COMMIT] Still not charging/moving (phase={pname}), waiting for align & retrying...", flush=True)
            time.sleep(4.0)
        new_ship, _ = wait_for_cast_arrival(char, start_pos, timeout_s=max(120, int(charge_s + 90)), program=program)
        temp = aoo.call("get_temperature", {}, character=char, program=program)
    except Exception as exc:
        try:
            fail_vitals = aoo.call("get_vitals", {}, character=char, program=program)
            f0 = ((pre_tel.get("vitals") or {}).get("fuel"))
            f1 = fail_vitals.get("fuel")
            if isinstance(f0, (int, float)) and isinstance(f1, (int, float)) and (float(f0) - float(f1)) > 1.0:
                append_cast_fuel_log(
                    scope=scope,
                    route=route_label,
                    quote=quote,
                    pre_tel=pre_tel,
                    post_vitals=fail_vitals,
                    note=f"failed/aborted: {exc}",
                )
        except Exception:
            pass
        raise
    moved_m = vnorm(vsub(new_ship["position"], start_pos))
    try:
        post_vitals = aoo.call("get_vitals", {}, character=char, program=program)
    except Exception:
        post_vitals = None
    dest_sys = str(new_ship.get("solar_system_name") or new_ship.get("solar_system_id") or sys_name)
    append_cast_fuel_log(
        scope=scope,
        route=route_label,
        distance_m=moved_m,
        quote=quote,
        pre_tel=pre_tel,
        post_vitals=post_vitals,
        post_temp=temp,
    )
    append_cast_location_log(
        scope=scope,
        origin_system=sys_name or "?",
        dest_system=dest_sys or "?",
        route=label,
        start_pos=start_pos,
        land_pos=new_ship.get("position"),
        distance_m=moved_m,
        quote=quote,
        notes=f"ext={temp.get('external')}K" if isinstance(temp.get("external"), (int, float)) else "-",
    )
    _run_post_cast_trilateration(char, new_ship.get("solar_system_id") or ship.get("solar_system_id"), program)
    print(
        f"[ARRIVED] {label}: moved_gm={round(moved_m/1e9, 2)} "
        f"ext={temp.get('external')} int={temp.get('internal')} state={temp.get('state')} overheat_at={temp.get('overheat_at')}",
        flush=True,
    )
    return new_ship, temp


def ensure_gate_in_system(char: str, gate_name_substr: str, program: str | None = None) -> tuple[dict[str, Any], dict[str, Any]]:
    lm = aoo.call("list_landmarks", {}, character=char, program=program)
    gates = [
        x for x in lm["landmarks"]
        if x["kind"] == "Stargate" and gate_name_substr.lower() in x["name"].lower()
    ]
    if not gates:
        all_gates = [g["name"] for g in lm["landmarks"] if g["kind"] == "Stargate"]
        raise RuntimeError(f"No gate matching {gate_name_substr!r} in {lm['solar_system_name']}; gates={all_gates}")
    return lm, gates[0]


def do_cast_gate(
    char: str,
    gate_name_substr: str,
    force_dogleg: bool = False,
    dogleg_offset_gm: float | None = None,
    program: str | None = None,
) -> tuple[dict[str, Any], dict[str, Any], dict[str, Any]]:
    ship = aoo.call("get_ship_state", {}, character=char, program=program)
    lm, gate = ensure_gate_in_system(char, gate_name_substr, program=program)
    suns = [x for x in lm["landmarks"] if x["kind"] == "Sun"]
    dest_name = gate["name"].replace("Stargate (", "").rstrip(")")
    target_id = find_gate_cast_target(gate, char, program=program)

    worst, issues = check_route_sun_clearance(ship["position"], gate["position"], suns)
    print(f"[SUN-CHECK] {lm['solar_system_name']} -> {gate['name']}: worst={worst} issues={issues}", flush=True)
    if force_dogleg or issues:
        wp, w1, w2, min_sun_wp, has_dip = pick_dogleg_waypoint(
            ship["position"], gate["position"], suns, extra_offset_gm=dogleg_offset_gm
        )
        print(
            f"[DOGLEG] chosen wp={wp} sun_dist_gm={min_sun_wp/1e9:.2f} has_dip={has_dip} leg1={w1} leg2={w2}",
            flush=True,
        )
        if has_dip:
            raise RuntimeError(f"No dip-free dogleg found! leg1={w1} leg2={w2}")
        hop_dist = vnorm(vsub(wp, ship["position"]))
        ship, temp = wait_for_settle_and_plot(
            char,
            {"target_id": 0, "distance": hop_dist, "x": float(wp[0]), "y": float(wp[1]), "z": float(wp[2])},
            f"dogleg-{dest_name}",
            program=program,
        )
        if (temp.get("internal") or 0) > 480:
            raise RuntimeError(f"Arrived at dogleg HOT: {temp}")

    if target_id is not None:
        cast_args: dict[str, Any] = {"target_id": str(target_id)}
    else:
        cur_pos = ship["position"]
        gpos = gate["position"]
        gdist = vnorm(vsub(gpos, cur_pos))
        print(f"[FALLBACK] Gate not in cast_targets; open-space hop to {gdist/1e9:.2f} Gm (gate - 30 km)", flush=True)
        cast_args = {
            "target_id": 0,
            "distance": max(1000.0, gdist - 30000.0),
            "x": float(gpos[0]),
            "y": float(gpos[1]),
            "z": float(gpos[2]),
        }
    new_ship, temp = wait_for_settle_and_plot(char, cast_args, gate["name"], program=program)
    return gate, new_ship, temp


def do_cast_point(
    char: str,
    target_pos: list[float],
    label: str = "point",
    force_dogleg: bool = False,
    dogleg_offset_gm: float | None = None,
    program: str | None = None,
) -> tuple[dict[str, Any], dict[str, Any]]:
    ship = aoo.call("get_ship_state", {}, character=char, program=program)
    lm = aoo.call("list_landmarks", {}, character=char, program=program)
    suns = [x for x in lm.get("landmarks", []) if x.get("kind") == "Sun"]

    worst, issues = check_route_sun_clearance(ship["position"], target_pos, suns)
    print(f"[SUN-CHECK] {lm.get('solar_system_name')} -> {label}: worst={worst} issues={issues}", flush=True)
    if force_dogleg or issues:
        wp, w1, w2, min_sun_wp, has_dip = pick_dogleg_waypoint(
            ship["position"], target_pos, suns, extra_offset_gm=dogleg_offset_gm
        )
        print(
            f"[DOGLEG] chosen wp={wp} sun_dist_gm={min_sun_wp/1e9:.2f} has_dip={has_dip} leg1={w1} leg2={w2}",
            flush=True,
        )
        if has_dip:
            raise RuntimeError(f"No dip-free dogleg found! leg1={w1} leg2={w2}")
        hop_dist = vnorm(vsub(wp, ship["position"]))
        ship, temp = wait_for_settle_and_plot(
            char,
            {"target_id": 0, "distance": hop_dist, "x": float(wp[0]), "y": float(wp[1]), "z": float(wp[2])},
            f"dogleg-{label}",
            program=program,
        )
        if (temp.get("internal") or 0) > 480:
            raise RuntimeError(f"Arrived at dogleg HOT: {temp}")

    dist = vnorm(vsub(target_pos, ship["position"]))
    return wait_for_settle_and_plot(
        char,
        {"target_id": 0, "distance": dist, "x": float(target_pos[0]), "y": float(target_pos[1]), "z": float(target_pos[2])},
        label,
        program=program,
    )


def approach_and_jump(
    char: str,
    gate: dict[str, Any],
    program: str | None = None,
) -> tuple[dict[str, Any], dict[str, Any], dict[str, Any], dict[str, Any]]:
    try:
        aoo.call("open_view", {"view": "inflight"}, character=char, program=program)
    except Exception:
        pass
    time.sleep(2.0)
    dinfo = aoo.call("get_direction", {"ball_id": str(gate["ball_id"])}, character=char, program=program)
    dist = dinfo.get("distance") or 0
    print(f"[GATE] {gate['name']} ball_id={gate['ball_id']} dist={dist:.1f} m", flush=True)
    ships = aoo.call("list_ships", {}, character=char, program=program)
    hostiles = [s for s in ships.get("ships", []) if s.get("targeting_me") or s.get("attacking_me")]
    if hostiles:
        print(f"[WARN] Hostiles on gate grid: {len(hostiles)} -> jumping immediately!", flush=True)
    if dist > 2400:
        if dist <= 15000:
            res = subprocess.run(
                [
                    sys.executable,
                    str(SUBLIGHT_SCRIPT),
                    "--character", char,
                    "--ball-id", str(gate["ball_id"]),
                    "--stop-distance", "1800",
                    "--max-seconds", "300",
                ],
                capture_output=True, text=True,
            )
            print(f"[APPROACH] rc={res.returncode} out={res.stdout[-500:]}", flush=True)
            if res.returncode != 0:
                raise RuntimeError(f"sublight_transit failed: {res.stdout} {res.stderr}")
        else:
            res = subprocess.run(
                [
                    sys.executable,
                    str(PILOT_SCRIPTS / "leap_to.py"),
                    "--character", char,
                    "--ball-id", str(gate["ball_id"]),
                    "--final-distance", "1800",
                ],
                capture_output=True, text=True,
            )
            print(f"[LEAP] rc={res.returncode} out={res.stdout[-500:]}", flush=True)
            if res.returncode != 0:
                raise RuntimeError(f"leap_to failed: {res.stdout} {res.stderr}")

    prev_ship = aoo.call("get_ship_state", {}, character=char, program=program)
    prev_sys = prev_ship["solar_system_id"]
    jres = None
    for attempt in range(5):
        try:
            jres = aoo.call("jump", {"ball_id": str(gate["ball_id"])}, character=char, program=program)
            break
        except Exception as exc:
            if "SystemCheck_JumpFailed_Loading" in str(exc) and attempt < 4:
                print(f"[JUMP] Loading... retrying ({attempt+1}/4) in 8s", flush=True)
                time.sleep(8.0)
                continue
            raise
    print(f"[JUMP] {json.dumps(jres)[:300]}", flush=True)
    deadline = time.time() + 60
    while time.time() < deadline:
        cur = aoo.call("get_ship_state", {}, character=char, program=program)
        if cur["solar_system_id"] != prev_sys:
            time.sleep(2.5)
            temp = aoo.call("get_temperature", {}, character=char, program=program)
            vit = aoo.call("get_vitals", {}, character=char, program=program)
            lm = aoo.call("list_landmarks", {}, character=char, program=program)
            print(
                f"[JUMPED] Now in {lm['solar_system_name']} ({cur['solar_system_id']}) | "
                f"temp ext={temp.get('external')} int={temp.get('internal')} | "
                f"fuel={vit.get('fuel'):.1f}/{vit.get('fuel_capacity'):.1f} kg | "
                f"gates={[g['name'] for g in lm['landmarks'] if g['kind']=='Stargate']}",
                flush=True,
            )
            return cur, temp, vit, lm
        time.sleep(1.5)
    raise RuntimeError(f"Jump did not change solar_system_id from {prev_sys}")


def resolve_deploy_target(
    char: str,
    system_name: str,
    program: str | None = None,
) -> tuple[dict[str, Any], dict[str, Any], dict[str, Any] | None]:
    """Resolve current system, target system entry, and destination `get_map_info`."""
    ks = aoo.call("list_known_systems", {"query": system_name, "limit": 10}, character=char, program=program)
    here = ks.get("here") or {}
    matches = [s for s in ks.get("systems") or [] if str(s.get("name") or "").lower() == system_name.lower()]
    if not matches:
        matches = [s for s in ks.get("systems") or [] if system_name.lower() in str(s.get("name") or "").lower()]
    if not matches:
        raise RuntimeError(f"System {system_name!r} not found in list_known_systems")
    target = matches[0]
    target_id = target["id"]

    all_targets = list_all_cast_targets(char, program=program)
    if not any(str(t.get("target_id")) == str(target_id) for t in all_targets):
        try:
            aoo.call("clear_route", {}, character=char, program=program)
        except Exception:
            pass
        try:
            aoo.call("add_waypoint", {"system": target["name"]}, character=char, program=program)
        except Exception as exc:
            if "WaypointAlreadySet" not in str(exc):
                raise

    map_info = None
    try:
        map_info = aoo.call("get_map_info", {"system": target["name"]}, character=char, program=program)
    except Exception:
        map_info = None
    return here, target, map_info


def run_quote_deploy(
    char: str,
    system_name: str,
    lanterns: int,
    max_spread_ratio: float,
    min_arrival: float,
    program: str | None = None,
) -> dict[str, Any]:
    here, target, map_info = resolve_deploy_target(char, system_name, program=program)
    quote = aoo.call(
        "get_cast_quote",
        {"target_id": str(target["id"]), "lanterns": int(lanterns)},
        character=char,
        program=program,
    )
    safety = check_interstellar_safety(
        quote,
        map_info,
        current_system_name=here.get("name"),
        current_system_id=here.get("id"),
        distance_ly=target.get("distance_ly"),
        destination_visited=target.get("visited"),
        max_spread_ratio=max_spread_ratio,
        min_arrival=min_arrival,
    )
    return {
        "origin": here,
        "target": target,
        "lanterns": lanterns,
        "safety": safety,
        "quote": quote,
    }


def check_displacement_shield_clear(
    char: str,
    program: str | None = None,
) -> tuple[bool, str | None]:
    """Ensure Displacement Shield (99034) is neither active nor in ~70 s spin-down cooldown.

    Firing deploy_cast while list_abilities().cooldown is True fizzles the aperture
    ('The Cast Torch formation fizzled: The Displacement Shield holds this ship still')
    and permanently expends the laid cargo Cast Torches.
    """
    try:
        abilities = aoo.call("list_abilities", {}, character=char, program=program)
    except Exception:
        return True, None
    for mod in abilities.get("modules") or []:
        tid = int(mod.get("type_id") or 0)
        name = str(mod.get("name") or "").lower()
        if tid == 99034 or "displacement shield" in name:
            if mod.get("active"):
                return False, "displacement_shield_active"
            if mod.get("cooldown"):
                return False, "displacement_shield_cooldown"
    return True, None


def count_cargo_cast_torches(
    char: str,
    program: str | None = None,
) -> int | None:
    """Return total cargo Cast Torch / Lantern count, or None if unavailable."""
    try:
        cargo = aoo.call("list_cargo", {}, character=char, program=program)
    except Exception:
        return None
    if not isinstance(cargo, dict) or not isinstance(cargo.get("items"), list):
        return None
    total = 0
    for item in cargo["items"]:
        if not isinstance(item, dict):
            continue
        tid = int(item.get("type_id") or 0)
        name = str(item.get("type_name") or "").strip().lower()
        if tid == 99221 or name in ("cast torch", "lantern"):
            total += int(float(item.get("quantity") or 0.0))
    return total


def run_sweep_deploy(
    char: str,
    *,
    systems: list[str] | None = None,
    lanterns: int = 3,
    max_spread_ratio: float = 0.20,
    min_arrival: float = 1.0,
    limit: int = 25,
    program: str | None = None,
) -> dict[str, Any]:
    """Quote candidate destination systems and rank clear escape / stepping-stone routes."""
    ks = aoo.call("list_known_systems", {"limit": min(25, max(1, int(limit)))}, character=char, program=program)
    here = ks.get("here") or {}
    origin_caustic = is_caustic_system(here.get("name"), here.get("id"))
    if systems:
        names = [s.strip() for s in systems if s.strip()]
    else:
        names = []
        for s in ks.get("systems") or []:
            if not isinstance(s, dict):
                continue
            sname = str(s.get("name") or "").strip()
            if not sname or sname.lower() == str(here.get("name") or "").lower():
                continue
            dly = s.get("distance_ly")
            if origin_caustic and dly is not None and float(dly) <= 0.05:
                continue
            names.append(sname)

    results: list[dict[str, Any]] = []
    for name in names:
        try:
            rep = run_quote_deploy(
                char,
                name,
                lanterns=lanterns,
                max_spread_ratio=max_spread_ratio,
                min_arrival=min_arrival,
                program=program,
            )
            saf = rep["safety"]
            tgt = rep["target"]
            te = saf.get("torch_estimate") or {}
            results.append(
                {
                    "system": tgt.get("name") or name,
                    "system_id": tgt.get("id"),
                    "distance_ly": tgt.get("distance_ly"),
                    "visited": bool(saf.get("destination_visited")),
                    "safe": bool(saf.get("safe")),
                    "arrival": saf.get("arrival"),
                    "break_chance": saf.get("break_chance"),
                    "spread_tm": round(float(saf["spread_m"]) / 1e12, 3) if saf.get("spread_m") is not None else None,
                    "spread_ratio": saf.get("spread_ratio"),
                    "bubble_ls": saf.get("bubble_ls"),
                    "ui_spread_3_ls": te.get("ui_spread_3_ls"),
                    "ui_spread_12_ls": te.get("ui_spread_12_ls"),
                    "recommended_torches": te.get("recommended_torches"),
                    "achievable_in_ui": te.get("achievable_in_ui"),
                    "landing_confidence_3": te.get("landing_confidence_3"),
                    "landing_confidence_12": te.get("landing_confidence_12"),
                    "reasons": saf.get("reasons") or [],
                    "warnings": saf.get("warnings") or [],
                }
            )
        except Exception as exc:
            results.append(
                {
                    "system": name,
                    "safe": False,
                    "visited": False,
                    "spread_ratio": None,
                    "distance_ly": None,
                    "reasons": [str(exc)],
                }
            )

    results.sort(
        key=lambda r: (
            0 if r.get("safe") else 1,
            0 if r.get("visited") else 1,
            float(r["spread_ratio"]) if r.get("spread_ratio") is not None else 9999.0,
            float(r["distance_ly"]) if r.get("distance_ly") is not None else 9999.0,
        )
    )
    return {
        "origin": here,
        "lanterns": lanterns,
        "max_spread_ratio": max_spread_ratio,
        "count": len(results),
        "candidates": results,
    }


def prepare_transit_loadout(char: str, program: str | None = None) -> dict[str, Any]:
    """Top fuel from cargo and offline non-transit utility modules to stretch multi-gate range."""
    refuel_res = try_emergency_cargo_refuel(char, program=program)
    offlined: list[str] = []
    optional_names = {"cutting laser", "gravity sensor", "emergency printer", "emergency processor"}
    try:
        mods = (aoo.call("list_modules", {}, character=char, program=program) or {}).get("modules") or []
    except Exception:
        mods = []
    for m in mods:
        if not isinstance(m, dict) or not m.get("online"):
            continue
        tname = str(m.get("type_name") or "").strip().lower()
        if tname in optional_names and m.get("module_id") is not None:
            try:
                aoo.call("set_module_online", {"module_id": m["module_id"], "online": False}, character=char, program=program)
                offlined.append(str(m.get("type_name")))
            except Exception:
                continue
    return {"refuel": refuel_res, "offlined": offlined}


def run_deploy_cast(
    char: str,
    system_name: str,
    lanterns: int,
    max_spread_ratio: float,
    min_arrival: float,
    charge_wait_s: int,
    force: bool,
    program: str | None = None,
    min_reserve_torches: int = 3,
    allow_last_shot: bool = False,
) -> tuple[int, dict[str, Any]]:
    if int(lanterns) != 3:
        return 2, {
            "status": "refused_invalid_kit",
            "error": "deploy_cast requires lanterns=3 (game rejects any other count with not_the_kit)",
        }

    cargo_torches = count_cargo_cast_torches(char, program=program)
    if cargo_torches is not None and cargo_torches < int(lanterns):
        return 2, {
            "status": "refused_insufficient_cargo_torches",
            "cargo_torches": cargo_torches,
            "required": int(lanterns),
            "error": f"Only {cargo_torches} cargo Cast Torch(es) available; need >= {int(lanterns)}",
        }

    report = run_quote_deploy(char, system_name, lanterns, max_spread_ratio, min_arrival, program=program)
    if cargo_torches is not None:
        report["cargo_torches"] = cargo_torches
    if not report["safety"]["safe"] and not force:
        report["status"] = "refused_safety_gate"
        return 2, report

    if not allow_last_shot and not force and cargo_torches is not None:
        remaining = cargo_torches - int(lanterns)
        saf = report["safety"]
        spread_ratio = saf.get("spread_ratio")
        risky_target = (saf.get("destination_visited") is False) or (
            spread_ratio is not None and float(spread_ratio) > 0.25
        )
        if remaining < int(min_reserve_torches) and risky_target:
            report["status"] = "refused_golden_reserve"
            report["remaining_after_cast"] = remaining
            report["min_reserve_torches"] = int(min_reserve_torches)
            return 2, report

    shield_ok, shield_reason = check_displacement_shield_clear(char, program=program)
    if not shield_ok:
        report["status"] = "refused_displacement_shield"
        report["shield_blocker"] = shield_reason
        return 2, report

    target_id = str(report["target"]["id"])
    ship = aoo.call("get_ship_state", {}, character=char, program=program)
    if float(ship.get("speed") or 0.0) >= 1.0:
        aoo.call("stop", {}, character=char, program=program)
        for _ in range(15):
            time.sleep(1.0)
            ship = aoo.call("get_ship_state", {}, character=char, program=program)
            if float(ship.get("speed") or 0.0) < 1.0:
                break

    charged = aoo.call("charge_torches", {}, character=char, program=program)
    report["charge_torches"] = charged
    charged_candidates = [
        t for t in (charged.get("torches") or [])
        if isinstance(t, dict) and float(t.get("charge") or 0.0) > 0.0
    ]
    charged_candidates.sort(key=lambda t: float(t.get("charge") or 0.0), reverse=True)
    lantern_ids = [t["item_id"] for t in charged_candidates[: int(lanterns)]]
    report["selected_lantern_ids"] = lantern_ids
    report["charge_passes"] = 1
    if len(lantern_ids) < int(lanterns):
        report["status"] = "refused_insufficient_charged_torches"
        return 2, report

    deadline = time.time() + charge_wait_s
    selected_set = {str(lid) for lid in lantern_ids}
    # Top up partially charged Torches (e.g., 2x Capacitor hulls only fill 3 Torches to ~62% on pass 1).
    for _pass in range(3):
        selected_torches = [
            t for t in (charged.get("torches") or [])
            if isinstance(t, dict) and str(t.get("item_id")) in selected_set
        ]
        deficits = [
            max(0.0, float(t.get("capacity") or 0.0) - float(t.get("charge") or 0.0))
            for t in selected_torches
            if float(t.get("capacity") or 0.0) > 0.0
        ]
        remaining_deficit = sum(deficits)
        if not deficits or max(deficits) <= 1.0 or time.time() >= deadline:
            break
        target_cap = min(100.0, remaining_deficit)
        while time.time() < deadline:
            vitals = aoo.call("get_vitals", {}, character=char, program=program)
            ship_cap = float((vitals or {}).get("capacitor") or 0.0)
            if ship_cap >= target_cap:
                break
            time.sleep(5.0)
        if time.time() >= deadline:
            break
        prev_total = sum(float(t.get("charge") or 0.0) for t in selected_torches)
        charged = aoo.call(
            "charge_torches",
            {"lantern_ids": lantern_ids},
            character=char,
            program=program,
        )
        report["charge_torches"] = charged
        report["charge_passes"] += 1
        new_selected = [
            t for t in (charged.get("torches") or [])
            if isinstance(t, dict) and str(t.get("item_id")) in selected_set
        ]
        new_total = sum(float(t.get("charge") or 0.0) for t in new_selected)
        if new_total <= prev_total + 0.5:
            break

    time.sleep(2.0)
    quote = report["quote"]
    cap_ready = False
    while time.time() < deadline:
        quote = aoo.call(
            "get_cast_quote",
            {"target_id": target_id, "lanterns": int(lanterns)},
            character=char,
            program=program,
        )
        vitals = aoo.call("get_vitals", {}, character=char, program=program)
        need = float(quote.get("charge_need") or 0.0)
        held = float(quote.get("charge_held") or 0.0)
        ship_cap = float((vitals or {}).get("capacitor") or 0.0)
        if quote.get("castable") and held >= need + 10.0 and ship_cap >= need + 10.0:
            cap_ready = True
            break
        time.sleep(5.0)
    if not cap_ready:
        report["status"] = "refused_cap_recharge_timeout"
        return 2, report

    map_info = None
    try:
        map_info = aoo.call("get_map_info", {"system": report["target"]["name"]}, character=char, program=program)
    except Exception:
        map_info = None
    recheck = check_interstellar_safety(
        quote,
        map_info,
        current_system_name=report["origin"].get("name"),
        current_system_id=report["origin"].get("id"),
        distance_ly=report["target"].get("distance_ly"),
        destination_visited=report["target"].get("visited"),
        max_spread_ratio=max_spread_ratio,
        min_arrival=min_arrival,
    )
    report["recheck"] = recheck
    if not recheck["safe"] and not force:
        report["status"] = "refused_prelaunch_recheck"
        return 2, report

    pre_tel = _capture_cast_telemetry(char, program)
    deploy_res = aoo.call(
        "deploy_cast",
        {"target_id": target_id, "lantern_ids": lantern_ids},
        character=char,
        program=program,
    )
    report["deploy_cast"] = deploy_res

    landed_ship = None
    landed_status = None
    poll_deadline = time.time() + 180
    landing_seen_at: float | None = None
    while time.time() < poll_deadline:
        time.sleep(2.5)
        try:
            st = aoo.call("get_ship_state", {}, character=char, program=program)
            if not st.get("in_space"):
                continue
            cs = aoo.call("get_cast_status", {}, character=char, program=program)
            ph = cs.get("phase") or {}
            landed_ship = st
            landed_status = cs
            if str(st.get("solar_system_id")) == target_id and ph.get("name") in (None, "landing", "stopped") and float(ph.get("left_s") or 0.0) == 0.0:
                break
            if ph.get("name") == "landing" and float(ph.get("left_s") or 0.0) == 0.0:
                if landing_seen_at is None:
                    landing_seen_at = time.time()
                elif time.time() - landing_seen_at > 30.0:
                    break
        except Exception:
            continue

    arrived_sys_id = (landed_ship or {}).get("solar_system_id")
    arrived_map = None
    arrived_name = None
    if arrived_sys_id is not None:
        try:
            arrived_map = aoo.call("get_map_info", {"system": str(arrived_sys_id)}, character=char, program=program)
            arrived_name = arrived_map.get("title")
        except Exception:
            pass

    report["arrived_ship"] = landed_ship
    report["arrived_cast_status"] = landed_status
    report["arrived_system_name"] = arrived_name
    try:
        post_vitals = aoo.call("get_vitals", {}, character=char, program=program)
    except Exception:
        post_vitals = None
    try:
        post_temp = aoo.call("get_temperature", {}, character=char, program=program)
    except Exception:
        post_temp = None
    if is_caustic_system(arrived_name, arrived_sys_id):
        report["status"] = "caustic_landing"
        report["warning"] = (
            "Landed in a barren Caustic void! First sweep list_known_systems() for a clear backward-hemisphere "
            "non-0.0 ly visited system (break_chance=None, spread <= 0.20x real bubble); if none is clear, shield & "
            "preserve Torches for a Locus catch gate, or self_destruct -> sever_connection -> respawn_at works cleanly in Cycle 8."
        )
        rc = 1
    elif str(arrived_sys_id) == target_id:
        report["status"] = "arrived"
        rc = 0
    else:
        report["status"] = "unexpected_destination"
        rc = 1
    spread_m = quote.get("landing_spread")
    spread_note = f"spread_ls={float(spread_m) / LS_METERS:.1f}" if isinstance(spread_m, (int, float)) else ""
    note_parts = [p for p in (report["status"], spread_note) if p]
    origin_label = str(report["origin"].get("name") or report["origin"].get("id") or "?")
    dest_label = str(arrived_name or report["target"].get("name") or arrived_sys_id or "?")
    append_cast_fuel_log(
        scope="inter-deploy",
        route=f"{origin_label} -> {dest_label}",
        distance_ly=report["target"].get("distance_ly"),
        quote=quote,
        pre_tel=pre_tel,
        post_vitals=post_vitals,
        post_temp=post_temp,
        mode=f"{lanterns}x deploy_cast",
        note="; ".join(note_parts),
    )
    append_cast_location_log(
        scope="inter-deploy",
        origin_system=origin_label,
        dest_system=dest_label,
        route=f"{origin_label} -> {dest_label}",
        start_pos=(pre_tel.get("ship") or {}).get("position"),
        land_pos=(landed_ship or {}).get("position"),
        distance_ly=report["target"].get("distance_ly"),
        quote=quote,
        notes=report["status"],
    )
    _run_post_cast_trilateration(char, arrived_sys_id, program)
    return rc, report


def run_escape_hop(
    char: str,
    distance_km: float = 1000.0,
    *,
    quote_only: bool = False,
    auto_refuel: bool = True,
    exit_hud: bool = False,
    program: str | None = None,
) -> tuple[int, dict[str, Any]]:
    """Find a clear heading/orthogonal escape-hop vector and optionally execute it."""
    dist_m = max(1000.0, float(distance_km) * 1000.0)
    probe = find_escape_hop_vector(char, dist_m, program=program, auto_refuel=auto_refuel)
    if quote_only:
        return (0 if probe.get("ready") else 2), probe
    if not probe.get("ready"):
        probe["status"] = "blocked"
        return 2, probe

    label = str(probe.get("label") or "escape-hop")
    plot_args = dict(probe["plot_args"])
    new_ship, temp = wait_for_settle_and_plot(char, plot_args, f"escape-{label}", program=program)
    hud_exited = exit_cast_hud_mode(char, program=program) if exit_hud else False
    return 0, {
        "status": "arrived",
        "label": label,
        "distance_km": distance_km,
        "hud_exited": hud_exited,
        "ship": new_ship,
        "temperature": temp,
    }


def main() -> int:
    ap = argparse.ArgumentParser(description="Guarded Cast, Sun-safe Stargate transit, and Deploy-Kit safety helper.")
    ap.add_argument("--character", default=None)
    ap.add_argument("--program", default=None)
    sub = ap.add_subparsers(dest="cmd", required=True)

    p_et = sub.add_parser("estimate-torches", help="Estimate Deploy-mode spread (N=3..12) and required Torches offline.")
    p_et.add_argument("--distance-ly", type=float, required=True, help="Clear-ray distance in light-years")
    p_et.add_argument("--bubble-ls", type=float, default=None, help="Destination bubble radius in light-seconds (optional)")
    p_et.add_argument("--max-spread-ratio", type=float, default=0.20, help="Conservative MCP spread/bubble safety ratio")
    p_et.add_argument("--max-torches", type=int, default=UI_DEPLOY_MAX_TORCHES, help="Max UI Torches (default 12)")

    sub.add_parser("check", help="Check Sun clearance along direct routes to all Stargates.")

    p_go = sub.add_parser("cast-gate", help="Cast to a Stargate, auto-doglegging around Suns.")
    p_go.add_argument("--gate", required=True)
    p_go.add_argument("--force-dogleg", action="store_true")
    p_go.add_argument("--dogleg-offset-gm", type=float, default=None)
    p_go.add_argument("--exit-cast-hud", action="store_true", help="Exit Cast HUD mode via ready_module toggle on arrival")

    p_tr = sub.add_parser("transit-hop", help="Sun-safe cast to gate, approach, and jump.")
    p_tr.add_argument("--gate", required=True)
    p_tr.add_argument("--force-dogleg", action="store_true")
    p_tr.add_argument("--dogleg-offset-gm", type=float, default=None)

    p_pt = sub.add_parser("cast-point", help="Sun-safe open-space pinpoint cast hop to world coordinates.")
    p_pt.add_argument("--x", type=float, required=True)
    p_pt.add_argument("--y", type=float, required=True)
    p_pt.add_argument("--z", type=float, required=True)
    p_pt.add_argument("--label", default="point")
    p_pt.add_argument("--force-dogleg", action="store_true")
    p_pt.add_argument("--dogleg-offset-gm", type=float, default=None)
    p_pt.add_argument("--exit-cast-hud", action="store_true", help="Exit Cast HUD mode via ready_module toggle on arrival")

    p_eh = sub.add_parser("escape-hop", help="Probe 0° heading and orthogonal vectors for an open-space escape hop.")
    p_eh.add_argument("--distance-km", type=float, default=1000.0)
    p_eh.add_argument("--quote-only", action="store_true", help="Only probe and report the clear vector without casting")
    p_eh.add_argument("--no-refuel", action="store_true", help="Skip emergency cargo refuel when fuel_short blocks the hop")
    p_eh.add_argument("--exit-cast-hud", action="store_true", help="Exit Cast HUD mode via ready_module toggle on arrival")

    p_rt = sub.add_parser("route", help="Execute a multi-gate Sun-safe route.")
    p_rt.add_argument("--gates", required=True, help="Comma-separated gate name substrings")
    p_rt.add_argument("--fuel-floor-kg", type=float, default=870.0)
    p_rt.add_argument("--prepare-transit", action="store_true", help="Top fuel from cargo and offline non-transit utility modules")
    p_rt.add_argument("--sync", action="store_true")

    p_sw = sub.add_parser("sweep-deploy", help="Rank candidate interstellar deploy_cast targets/Caustic exits.")
    p_sw.add_argument("--systems", default=None, help="Optional comma-separated system names (defaults to list_known_systems)")
    p_sw.add_argument("--lanterns", type=int, default=3)
    p_sw.add_argument("--max-spread-ratio", type=float, default=0.20)
    p_sw.add_argument("--min-arrival", type=float, default=1.0)
    p_sw.add_argument("--limit", type=int, default=25)

    p_qd = sub.add_parser("quote-deploy", help="Read-only Torch Ejector quote with Caustic bubble-size safety gate.")
    p_qd.add_argument("--system", required=True, help="Destination solar system name")
    p_qd.add_argument("--lanterns", type=int, default=3)
    p_qd.add_argument("--max-spread-ratio", type=float, default=0.20)
    p_qd.add_argument("--min-arrival", type=float, default=1.0)

    p_dc = sub.add_parser("deploy-cast", help="Guarded Torch Ejector interstellar cast (refuses unsafe spread).")
    p_dc.add_argument("--system", required=True, help="Destination solar system name")
    p_dc.add_argument("--lanterns", type=int, default=3)
    p_dc.add_argument("--max-spread-ratio", type=float, default=0.20)
    p_dc.add_argument("--min-arrival", type=float, default=1.0)
    p_dc.add_argument("--charge-wait", type=int, default=180)
    p_dc.add_argument("--min-reserve-torches", type=int, default=3, help="Golden Reserve kept for catch-system escape")
    p_dc.add_argument("--allow-last-shot", action="store_true", help="Override Golden Reserve for unvisited/risky targets")
    p_dc.add_argument("--force", action="store_true", help="Bypass Caustic/spread safety gate (operator override only)")

    p_lc = sub.add_parser("log-cast", help="Append a Cast fuel row to docs/fuel-consumption.md (offline/standalone).")
    p_lc.add_argument("--scope", required=True, choices=["intra", "inter", "inter-deploy", "slingshot"])
    p_lc.add_argument("--route", required=True)
    p_lc.add_argument("--distance", required=True)
    p_lc.add_argument("--mass", default="unknown")
    p_lc.add_argument("--fuel-type", default="unknown")
    p_lc.add_argument("--mode", default="unknown")
    p_lc.add_argument("--quoted-fuel", default="unknown")
    p_lc.add_argument("--actual-burn", default="unknown")
    p_lc.add_argument("--factors", default="-")

    p_ll = sub.add_parser("log-location", help="Append exact 3D Cast start/landing coords to gitignored docs/location_history.md.")
    p_ll.add_argument("--scope", required=True, choices=["intra", "inter", "inter-deploy", "slingshot"])
    p_ll.add_argument("--origin-system", required=True)
    p_ll.add_argument("--dest-system", required=True)
    p_ll.add_argument("--route", required=True)
    p_ll.add_argument("--start-pos", required=True)
    p_ll.add_argument("--land-pos", required=True)
    p_ll.add_argument("--delta-distance", default="unknown")
    p_ll.add_argument("--quoted-spread", default="-")
    p_ll.add_argument("--notes", default="-")

    args = ap.parse_args()
    if args.cmd == "log-location":
        _append_raw_location_log_row(
            scope=args.scope,
            origin_system=args.origin_system,
            dest_system=args.dest_system,
            route=args.route,
            start_pos=args.start_pos,
            land_pos=args.land_pos,
            delta_distance=args.delta_distance,
            quoted_spread=args.quoted_spread,
            notes=args.notes,
        )
        return 0
    if args.cmd == "log-cast":
        _append_raw_fuel_log_row(
            scope=args.scope,
            route=args.route,
            distance=args.distance,
            mass=args.mass,
            fuel_type=args.fuel_type,
            mode=args.mode,
            quoted_fuel=args.quoted_fuel,
            actual_burn=args.actual_burn,
            factors=args.factors,
        )
        return 0
    if args.cmd == "estimate-torches":
        est = estimate_deploy_torches(
            distance_ly=args.distance_ly,
            bubble_ls=args.bubble_ls,
            max_spread_ratio=args.max_spread_ratio,
            max_torches=args.max_torches,
        )
        print(json.dumps(est, indent=2))
        return 0
    if not args.character:
        ap.error("--character is required for this command")
    if args.cmd == "check":
        ship = aoo.call("get_ship_state", {}, character=args.character, program=args.program)
        lm = aoo.call("list_landmarks", {}, character=args.character, program=args.program)
        suns = [x for x in lm["landmarks"] if x["kind"] == "Sun"]
        gates = [x for x in lm["landmarks"] if x["kind"] == "Stargate"]
        print(f"System: {lm['solar_system_name']} ({lm['solar_system_id']})")
        print(f"Ship pos: {ship['position']}")
        for s in suns:
            d = vnorm(vsub(s["position"], ship["position"]))
            print(f"  SUN {s['name']}: pos={s['position']} dist_gm={d/1e9:.2f}")
        for g in gates:
            d = vnorm(vsub(g["position"], ship["position"]))
            worst, issues = check_route_sun_clearance(ship["position"], g["position"], suns)
            flag = "BLOCKED_BY_SUN!" if issues else "clear"
            print(f"  GATE {g['name']} (ball_id={g['ball_id']}): dist_gm={d/1e9:.2f} worst_sun={worst} [{flag}]")
        return 0

    if args.cmd == "cast-point":
        do_cast_point(
            args.character,
            [args.x, args.y, args.z],
            label=args.label,
            force_dogleg=args.force_dogleg,
            dogleg_offset_gm=args.dogleg_offset_gm,
            program=args.program,
        )
        if args.exit_cast_hud:
            exit_cast_hud_mode(args.character, program=args.program)
        return 0

    if args.cmd == "cast-gate":
        do_cast_gate(args.character, args.gate, args.force_dogleg, args.dogleg_offset_gm, args.program)
        if args.exit_cast_hud:
            exit_cast_hud_mode(args.character, program=args.program)
        return 0

    if args.cmd == "escape-hop":
        rc, report = run_escape_hop(
            args.character,
            distance_km=args.distance_km,
            quote_only=args.quote_only,
            auto_refuel=not args.no_refuel,
            exit_hud=args.exit_cast_hud,
            program=args.program,
        )
        print(json.dumps(report, indent=2))
        return rc

    if args.cmd == "transit-hop":
        gate, _, _ = do_cast_gate(args.character, args.gate, args.force_dogleg, args.dogleg_offset_gm, args.program)
        approach_and_jump(args.character, gate, args.program)
        return 0

    if args.cmd == "route":
        if args.prepare_transit:
            prep = prepare_transit_loadout(args.character, args.program)
            print(f"[PREPARE] {json.dumps(prep)}", flush=True)
        hops = [g.strip() for g in args.gates.split(",") if g.strip()]
        force_next_dogleg = False
        for idx, gname in enumerate(hops, 1):
            vit = aoo.call("get_vitals", {}, character=args.character, program=args.program)
            fuel = float(vit.get("fuel") or 0)
            if fuel < args.fuel_floor_kg:
                rf = try_emergency_cargo_refuel(args.character, args.program)
                if rf.get("loaded"):
                    vit = aoo.call("get_vitals", {}, character=args.character, program=args.program)
                    fuel = float(vit.get("fuel") or 0)
                    print(f"[REFUEL] Loaded +{rf['added_kg']} kg from cargo -> {fuel:.1f} kg", flush=True)
            if fuel < args.fuel_floor_kg:
                raise RuntimeError(f"Fuel gate hit before hop {idx} ({gname}): {fuel:.1f} kg < {args.fuel_floor_kg:.1f} kg")
            print(f"\n=== HOP {idx}/{len(hops)}: -> {gname} (fuel={fuel:.1f} kg) ===", flush=True)
            subprocess.run(
                [sys.executable, str(PILOT_SCRIPTS / "activity.py"), "set", "--character", args.character, "--text", f"Transit hop {idx}/{len(hops)}: -> {gname}"],
                capture_output=True, text=True,
            )
            gate, _, _ = do_cast_gate(args.character, gname, force_next_dogleg, None, args.program)
            force_next_dogleg = False
            _, arr_temp, _, _ = approach_and_jump(args.character, gate, args.program)
            ext_k = float((arr_temp or {}).get("external") or 0.0)
            int_k = float((arr_temp or {}).get("internal") or 0.0)
            if idx < len(hops) and ext_k >= 480.0:
                print(
                    f"[HOT-SYSTEM] Arrival ext={ext_k:.1f} K int={int_k:.1f} K >= 480 K; "
                    f"{'forcing dogleg on next hop!' if int_k >= 380.0 else 'monitor heat closely.'}",
                    flush=True,
                )
                if int_k >= 380.0:
                    force_next_dogleg = True
            if args.sync:
                sres = subprocess.run(
                    [sys.executable, str(PILOT_SCRIPTS / "sync_galactic_intel.py"), "--character", args.character],
                    capture_output=True, text=True,
                )
                print(f"[SYNC] rc={sres.returncode}", flush=True)
        print("\n=== ROUTE COMPLETE ===", flush=True)
        return 0

    if args.cmd == "sweep-deploy":
        sys_list = [s.strip() for s in args.systems.split(",") if s.strip()] if args.systems else None
        report = run_sweep_deploy(
            args.character,
            systems=sys_list,
            lanterns=args.lanterns,
            max_spread_ratio=args.max_spread_ratio,
            min_arrival=args.min_arrival,
            limit=args.limit,
            program=args.program,
        )
        print(json.dumps(report, indent=2))
        return 0

    if args.cmd == "quote-deploy":
        report = run_quote_deploy(
            args.character,
            args.system,
            args.lanterns,
            args.max_spread_ratio,
            args.min_arrival,
            program=args.program,
        )
        print(json.dumps(report, indent=2))
        return 0 if report["safety"]["safe"] else 2

    if args.cmd == "deploy-cast":
        rc, report = run_deploy_cast(
            args.character,
            args.system,
            args.lanterns,
            args.max_spread_ratio,
            args.min_arrival,
            args.charge_wait,
            args.force,
            program=args.program,
            min_reserve_torches=args.min_reserve_torches,
            allow_last_shot=args.allow_last_shot,
        )
        print(json.dumps(report, indent=2))
        return rc

    return 1


if __name__ == "__main__":
    raise SystemExit(main())
