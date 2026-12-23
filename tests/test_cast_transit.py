"""Unit tests for Caustic overshoot and Sun-clearance guards in cast_transit.py."""

from __future__ import annotations

import sys
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parent.parent
TRANSIT_SCRIPTS = REPO_ROOT / ".agents" / "skills" / "transit" / "scripts"
sys.path.insert(0, str(TRANSIT_SCRIPTS))

import cast_transit  # noqa: E402


def _map_info(size_text: str) -> dict:
    return {"header": [{"caption": "", "text": "SETTLED"}, {"caption": "", "text": size_text}]}


def test_parse_system_size_ls() -> None:
    assert cast_transit.parse_system_size_ls(_map_info("2,070.248 LS")) == 2070.248
    assert cast_transit.parse_system_size_ls(_map_info("40,572.635 LS")) == 40572.635
    assert cast_transit.parse_system_size_ls({"header": [{"text": "SETTLED"}]}) is None
    assert cast_transit.parse_system_size_ls(None) is None


def test_is_caustic_system() -> None:
    assert cast_transit.is_caustic_system("Caustic 39000001", 39000001) is True
    assert cast_transit.is_caustic_system(None, "39000001") is True
    assert cast_transit.is_caustic_system("SYS-001", 30000001) is False
    assert cast_transit.is_caustic_system("SYS-002", "30000002") is False


def test_interstellar_safety_safe_large_bubble() -> None:
    quote = {
        "castable": True,
        "walled": False,
        "arrival": 1.0,
        "landing_spread": 2.89e12,
        "temperature_k": 12.0,
        "heat_k": 198.5,
        "heat_limit_k": 800.0,
    }
    res = cast_transit.check_interstellar_safety(
        quote,
        _map_info("40,572.635 LS"),
        current_system_name="SYS-001",
        current_system_id=30000001,
        distance_ly=101.9,
    )
    assert res["safe"] is True
    assert res["reasons"] == []
    assert res["spread_ratio"] is not None and res["spread_ratio"] < 0.25


def test_interstellar_safety_small_bubble_overshoot() -> None:
    quote = {
        "castable": True,
        "walled": False,
        "arrival": 1.0,
        "landing_spread": 2.89e12,
        "temperature_k": 95.5,
        "heat_k": 198.5,
        "heat_limit_k": 800.0,
    }
    res = cast_transit.check_interstellar_safety(
        quote,
        _map_info("2,070.248 LS"),
        current_system_name="SYS-002",
        current_system_id=30000002,
        distance_ly=101.9,
    )
    assert res["safe"] is False
    assert any(r.startswith("caustic_overshoot_risk") for r in res["reasons"])


def test_interstellar_safety_extreme_spread_and_low_arrival() -> None:
    q_extreme = {
        "castable": True,
        "walled": False,
        "arrival": 1.0,
        "landing_spread": 1.95e15,
        "temperature_k": 9.5,
        "heat_k": 50.5,
        "heat_limit_k": 800.0,
    }
    res_ext = cast_transit.check_interstellar_safety(
        q_extreme,
        _map_info("2,670.482 LS"),
        current_system_name="Caustic 39000001",
        current_system_id=39000001,
        distance_ly=25.5,
    )
    assert res_ext["safe"] is False
    assert any(r.startswith("caustic_overshoot_risk") for r in res_ext["reasons"])

    q_low = {
        "castable": True,
        "walled": False,
        "arrival": 0.00067,
        "landing_spread": 3.41e17,
        "temperature_k": 9.6,
        "heat_k": 50.5,
        "heat_limit_k": 800.0,
    }
    res_low = cast_transit.check_interstellar_safety(
        q_low,
        _map_info("2,670.482 LS"),
        distance_ly=25.5,
    )
    assert res_low["safe"] is False
    assert any(r.startswith("low_arrival") for r in res_low["reasons"])
    assert any(r.startswith("caustic_overshoot_risk") for r in res_low["reasons"])


def test_interstellar_safety_caustic_zero_ly_thermal_and_walled() -> None:
    quote = {
        "castable": True,
        "walled": True,
        "arrival": 1.0,
        "landing_spread": 9643.0,
        "temperature_k": 650.0,
        "heat_k": 200.0,
        "heat_limit_k": 800.0,
    }
    res = cast_transit.check_interstellar_safety(
        quote,
        _map_info("2,070.248 LS"),
        current_system_name="Caustic 39000001",
        current_system_id=39000001,
        distance_ly=0.0,
    )
    assert res["safe"] is False
    assert "caustic_zero_ly_trap" in res["reasons"]
    assert "walled" in res["reasons"]
    assert any(r.startswith("thermal_limit") for r in res["reasons"])


def test_sun_clearance_and_dogleg_waypoint() -> None:
    suns = [{"name": "SYS - S1", "position": [0.0, 0.0, 0.0]}]
    start_pos = [-100e9, 0.0, 0.0]
    end_pos = [100e9, 0.0, 0.0]
    worst, issues = cast_transit.check_route_sun_clearance(start_pos, end_pos, suns)
    assert worst is not None and worst["d_min_gm"] == 0.0
    assert len(issues) == 1 and issues[0]["interior_dip"] is True

    _, _, _, min_sun_wp, has_dip = cast_transit.pick_dogleg_waypoint(start_pos, end_pos, suns)
    assert has_dip is False
    assert min_sun_wp >= 60e9
