"""Unit tests for Caustic overshoot and Sun-clearance guards in cast_transit.py."""

from __future__ import annotations

import math
import sys
from pathlib import Path

import pytest

REPO_ROOT = Path(__file__).resolve().parent.parent
TRANSIT_SCRIPTS = REPO_ROOT / ".agents" / "skills" / "transit" / "scripts"
sys.path.insert(0, str(TRANSIT_SCRIPTS))

import cast_transit  # noqa: E402


def _map_info(size_text: str, *, visited: bool | None = None) -> dict:
    info: dict = {"header": [{"caption": "", "text": "SETTLED"}, {"caption": "", "text": size_text}]}
    if visited is True:
        info["celestials"] = [{"name": "S1"}]
    elif visited is False:
        info["body"] = []
        info["celestials"] = []
    return info


def test_parse_system_size_ls() -> None:
    assert cast_transit.parse_system_size_ls(_map_info("2,000.0 LS")) == 2000.0
    assert cast_transit.parse_system_size_ls(_map_info("40,000.0 LS")) == 40000.0
    assert cast_transit.parse_system_size_ls({"header": [{"text": "SETTLED"}]}) is None
    assert cast_transit.parse_system_size_ls(None) is None


def test_is_caustic_system() -> None:
    assert cast_transit.is_caustic_system("Caustic 39000001", 39000001) is True
    assert cast_transit.is_caustic_system(None, "39000001") is True
    assert cast_transit.is_caustic_system("SYS-001", 30000001) is False
    assert cast_transit.is_caustic_system("SYS-002", "30000002") is False


def test_interstellar_safety_safe_large_bubble() -> None:
    # Safe <= 0.20x visited bubble hop (e.g. 34.6 ly clear ray: 0.98 Tm / 10.99 Tm ~= 0.089)
    quote = {
        "castable": True,
        "walled": False,
        "arrival": 1.0,
        "break_chance": None,
        "distance": 3.27e17,
        "landing_spread": 0.98e12,
        "temperature_k": 12.0,
        "heat_k": 198.5,
        "heat_limit_k": 800.0,
    }
    res = cast_transit.check_interstellar_safety(
        quote,
        _map_info("35,000.0 LS", visited=True),
        current_system_name="SYS-001",
        current_system_id=30000001,
        distance_ly=34.6,
    )
    assert res["safe"] is True
    assert res["reasons"] == []
    assert res["warnings"] == []
    assert res["spread_ratio"] is not None and res["spread_ratio"] <= 0.20

    # 0.24x spread is blocked by the default 0.20 ratio, passes only with explicit override
    quote_mid = {
        "castable": True,
        "walled": False,
        "arrival": 1.0,
        "distance": 101.9 * cast_transit.LY_METERS,
        "landing_spread": 2.89e12,
        "temperature_k": 12.0,
        "heat_k": 198.5,
        "heat_limit_k": 800.0,
    }
    res_default = cast_transit.check_interstellar_safety(
        quote_mid,
        _map_info("40,000.0 LS", visited=True),
        current_system_name="SYS-001",
        current_system_id=30000001,
        distance_ly=101.9,
    )
    assert res_default["safe"] is False
    assert any(r.startswith("caustic_overshoot_risk") for r in res_default["reasons"])

    res_override = cast_transit.check_interstellar_safety(
        quote_mid,
        _map_info("40,000.0 LS", visited=True),
        current_system_name="SYS-001",
        current_system_id=30000001,
        distance_ly=101.9,
        max_spread_ratio=0.25,
    )
    assert res_override["safe"] is True
    assert res_override["spread_ratio"] is not None and res_override["spread_ratio"] < 0.25


def test_interstellar_safety_ray_obstructed() -> None:
    q_break = {
        "castable": True,
        "walled": False,
        "arrival": 1.0,
        "break_chance": 3e-9,
        "distance": 49.5 * cast_transit.LY_METERS,
        "landing_spread": 1.4e12,
        "temperature_k": 12.0,
        "heat_k": 100.0,
        "heat_limit_k": 800.0,
    }
    res_break = cast_transit.check_interstellar_safety(
        q_break,
        _map_info("40,000.0 LS", visited=True),
        distance_ly=49.5,
    )
    assert res_break["safe"] is False
    assert any(r.startswith("ray_obstructed:") for r in res_break["reasons"])

    q_anomaly = {
        "castable": True,
        "walled": False,
        "arrival": 1.0,
        "break_chance": None,
        "distance": 31.5 * cast_transit.LY_METERS,
        "landing_spread": 2.99e15,
        "temperature_k": 12.0,
        "heat_k": 100.0,
        "heat_limit_k": 800.0,
    }
    res_anomaly = cast_transit.check_interstellar_safety(
        q_anomaly,
        _map_info("45,000.0 LS", visited=True),
        distance_ly=31.5,
    )
    assert res_anomaly["safe"] is False
    assert any(r.startswith("ray_obstructed_spread_anomaly:") for r in res_anomaly["reasons"])


def test_interstellar_safety_unvisited_placeholder_warning() -> None:
    quote = {
        "castable": True,
        "walled": False,
        "arrival": 1.0,
        "break_chance": None,
        "distance": 3.27e17,
        "landing_spread": 0.98e12,
        "temperature_k": 12.0,
        "heat_k": 100.0,
        "heat_limit_k": 800.0,
    }
    res_explicit = cast_transit.check_interstellar_safety(
        quote,
        _map_info("35,000.0 LS"),
        distance_ly=34.6,
        destination_visited=False,
    )
    assert res_explicit["safe"] is True
    assert res_explicit["destination_visited"] is False
    assert any(w.startswith("unvisited_destination_size_placeholder") for w in res_explicit["warnings"])

    res_inferred = cast_transit.check_interstellar_safety(
        quote,
        _map_info("35,000.0 LS", visited=False),
        distance_ly=34.6,
    )
    assert res_inferred["safe"] is True
    assert res_inferred["destination_visited"] is False
    assert any(w.startswith("unvisited_destination_size_placeholder") for w in res_inferred["warnings"])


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
        _map_info("2,000.0 LS"),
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
        _map_info("2,500.0 LS"),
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
        _map_info("2,500.0 LS"),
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
        _map_info("2,000.0 LS"),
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


def test_list_all_cast_targets_paginates(monkeypatch: pytest.MonkeyPatch) -> None:
    calls: list[dict] = []

    def fake_call(cmd: str, args: dict, **kw: object) -> dict:
        assert cmd == "list_cast_targets"
        calls.append(dict(args))
        if not args:
            return {"targets": [{"target_id": 1}, {"target_id": 2}], "truncated": True}
        assert args == {"offset": 2}
        return {"targets": [{"target_id": 3}], "truncated": False}

    monkeypatch.setattr(cast_transit.aoo, "call", fake_call)
    got = cast_transit.list_all_cast_targets("Pilot")
    assert [t["target_id"] for t in got] == [1, 2, 3]
    assert len(calls) == 2


def test_classify_cast_quote_blocker() -> None:
    assert cast_transit.classify_cast_quote_blocker(None) == (False, False, "")
    assert cast_transit.classify_cast_quote_blocker({"castable": True, "arrival": 1.0}) == (False, False, "")

    for quote in (
        {"fuel_short": True, "fuel_kg": 120.0, "fuel_held_kg": 40.0},
        {"no_generator": True},
        {"over_capacity": True},
        {"walled": True},
        {"settle_left_s": 5.0},
        {"cooldown_s": 12.0},
        {"temperature_k": 450.0, "heat_k": 400.0, "heat_limit_k": 800.0},
    ):
        blocked, ship_level, reason = cast_transit.classify_cast_quote_blocker(quote)
        assert blocked is True and ship_level is True and reason

    for quote in (
        {"warning": "Line intersects Sun"},
        {"arrival": 0.0},
        {"castable": False, "why_not": "Obstructed"},
    ):
        blocked, ship_level, reason = cast_transit.classify_cast_quote_blocker(quote)
        assert blocked is True and ship_level is False and reason


def test_build_orthogonal_directions() -> None:
    for fwd in ([1.0, 0.0, 0.0], [0.0, 1.0, 0.0], [0.0, -1.0, 0.0], [1.0, 2.0, -2.0]):
        fn = cast_transit.vunit(fwd)
        dirs = cast_transit.build_orthogonal_directions(fwd)
        assert [name for name, _ in dirs] == ["90_right", "180_reverse", "90_left", "90_up", "90_down"]
        for name, vec in dirs:
            assert math.isclose(cast_transit.vnorm(vec), 1.0, abs_tol=1e-6)
            dot = cast_transit.vdot(fn, vec)
            if name == "180_reverse":
                assert math.isclose(dot, -1.0, abs_tol=1e-6)
            else:
                assert math.isclose(dot, 0.0, abs_tol=1e-6)


def test_find_escape_hop_vector_heading_and_fallback(monkeypatch: pytest.MonkeyPatch) -> None:
    # 1. Clear 0° heading omits x/y/z
    seen_args: list[dict] = []

    def fake_clear(cmd: str, args: dict, **kw: object) -> dict:
        if cmd == "get_cast_quote":
            seen_args.append(dict(args))
            return {"castable": True, "arrival": 1.0}
        raise AssertionError(f"unexpected {cmd}")

    monkeypatch.setattr(cast_transit.aoo, "call", fake_clear)
    res = cast_transit.find_escape_hop_vector("Pilot", 500_000.0)
    assert res["ready"] is True and res["label"] == "heading_0"
    assert "x" not in seen_args[0] and "y" not in seen_args[0] and "z" not in seen_args[0]
    assert res["plot_args"] == {"target_id": 0, "distance": 500_000.0, "align": True}

    # 2. Directional block falls back to orthogonal probe
    quote_seq = [
        {"castable": False, "arrival": 0.0, "why_not": "blocked"},
        {"castable": True, "arrival": 1.0},
    ]

    def fake_ortho(cmd: str, args: dict, **kw: object) -> dict:
        if cmd == "get_cast_quote":
            return quote_seq.pop(0)
        if cmd == "get_ship_state":
            return {"position": [10.0, 20.0, 30.0], "velocity": [100.0, 0.0, 0.0]}
        raise AssertionError(f"unexpected {cmd}")

    monkeypatch.setattr(cast_transit.aoo, "call", fake_ortho)
    res2 = cast_transit.find_escape_hop_vector("Pilot", 200_000.0)
    assert res2["ready"] is True and res2["label"] == "90_right"
    assert "x" in res2["plot_args"] and res2["plot_args"]["align"] is True

    # 3. Ship-level fuel_short triggers emergency cargo refuel with positive integer amount
    refuel_calls: list[dict] = []
    q_fuel = [{"fuel_short": True, "fuel_kg": 100.0, "fuel_held_kg": 0.0}, {"castable": True, "arrival": 1.0}]

    def fake_refuel(cmd: str, args: dict, **kw: object) -> dict:
        if cmd == "get_cast_quote":
            return q_fuel.pop(0)
        if cmd == "get_vitals":
            return {"fuel": 0.0, "fuel_capacity": 1000.0}
        if cmd == "list_cargo":
            return {"items": [{"is_fuel": True, "type_id": 98667, "item_id": 42, "quantity": 200.0}]}
        if cmd == "refuel":
            refuel_calls.append(dict(args))
            return {"amount": 200.0}
        raise AssertionError(f"unexpected {cmd}")

    monkeypatch.setattr(cast_transit.time, "sleep", lambda _s: None)
    monkeypatch.setattr(cast_transit.aoo, "call", fake_refuel)
    res3 = cast_transit.find_escape_hop_vector("Pilot", 200_000.0, auto_refuel=True)
    assert res3["ready"] is True and res3["refuel"]["loaded"] is True
    assert refuel_calls == [{"item_id": 42, "amount": 200}]

    # 4. Ship-level blocker without auto_refuel aborts without probing orthogonal vectors
    def fake_ship_block(cmd: str, args: dict, **kw: object) -> dict:
        if cmd == "get_cast_quote":
            return {"no_generator": True}
        raise AssertionError(f"should not call {cmd}")

    monkeypatch.setattr(cast_transit.aoo, "call", fake_ship_block)
    res4 = cast_transit.find_escape_hop_vector("Pilot", 200_000.0, auto_refuel=False)
    assert res4["ready"] is False and res4["ship_blocked"] is True


def test_wait_for_settle_and_plot_replots_on_off_rad_stall(monkeypatch: pytest.MonkeyPatch) -> None:
    now = [100.0]
    plot_calls: list[dict] = []
    status_seq = [
        {"plotted": True, "plot": {"aligned": False, "off_rad": 0.80}},
        {"plotted": True, "plot": {"aligned": False, "off_rad": 0.80}},
        {"plotted": True, "plot": {"aligned": True, "off_rad": 0.01}},
    ]

    def fake_time() -> float:
        return now[0]

    def fake_sleep(s: float) -> None:
        now[0] += max(s, 5.0)

    def fake_call(cmd: str, args: dict, **kw: object) -> dict:
        if cmd == "get_cast_quote":
            return {"castable": True, "arrival": 1.0, "charge_s": 5.0, "distance": 10000.0}
        if cmd == "get_ship_state":
            return {"position": [0.0, 0.0, 0.0]}
        if cmd == "cast_plot":
            plot_calls.append(dict(args))
            return {"plotted": True}
        if cmd == "get_cast_status":
            if status_seq:
                return status_seq.pop(0)
            return {"phase": {"name": "transit", "left_s": 1.0}}
        if cmd == "cast_commit":
            return {"committed": True}
        raise AssertionError(f"unexpected {cmd}")

    monkeypatch.setattr(cast_transit.time, "time", fake_time)
    monkeypatch.setattr(cast_transit.time, "sleep", fake_sleep)
    monkeypatch.setattr(cast_transit.aoo, "call", fake_call)
    monkeypatch.setattr(
        cast_transit,
        "wait_for_cast_arrival",
        lambda char, start_pos, timeout_s=180, program=None: ({"position": [10000.0, 0.0, 0.0]}, {}),
    )
    monkeypatch.setattr(
        cast_transit.aoo,
        "call",
        lambda cmd, args, **kw: {"external": 10.0, "internal": 20.0} if cmd == "get_temperature" else fake_call(cmd, args, **kw),
    )

    cast_transit.wait_for_settle_and_plot("Pilot", {"target_id": 0, "distance": 10000.0}, "test-hop")
    assert len(plot_calls) == 2
    assert all(c.get("align") is True for c in plot_calls)


def test_exit_cast_hud_mode(monkeypatch: pytest.MonkeyPatch) -> None:
    calls: list[tuple[str, dict]] = []

    def fake_call(cmd: str, args: dict, **kw: object) -> dict:
        calls.append((cmd, dict(args)))
        if cmd == "list_abilities":
            return {
                "modules": [
                    {"module_id": 10, "online": True, "slot_mode": "active"},
                    {"module_id": 20, "online": False, "slot_mode": "scan"},
                    {"module_id": 30, "online": True, "slot_mode": "skill_shot"},
                ]
            }
        return {"armed": args.get("ready", False)}

    monkeypatch.setattr(cast_transit.time, "sleep", lambda _s: None)
    monkeypatch.setattr(cast_transit.aoo, "call", fake_call)
    assert cast_transit.exit_cast_hud_mode("Pilot") is True
    assert calls[1] == ("ready_module", {"module_id": 30, "ready": True})
    assert calls[2] == ("ready_module", {"module_id": 30, "ready": False})


def test_check_displacement_shield_clear(monkeypatch: pytest.MonkeyPatch) -> None:
    def _mock(modules: list[dict]):
        monkeypatch.setattr(cast_transit.aoo, "call", lambda cmd, args, **kw: {"modules": modules})

    _mock([{"type_id": 99034, "name": "Displacement Shield", "active": True, "cooldown": False}])
    assert cast_transit.check_displacement_shield_clear("Pilot") == (False, "displacement_shield_active")

    _mock([{"type_id": 99034, "name": "Displacement Shield", "active": False, "cooldown": True}])
    assert cast_transit.check_displacement_shield_clear("Pilot") == (False, "displacement_shield_cooldown")

    _mock([{"type_id": 99034, "name": "Displacement Shield", "active": False, "cooldown": False}])
    assert cast_transit.check_displacement_shield_clear("Pilot") == (True, None)


def test_dogleg_prefers_shortest_dip_free_waypoint() -> None:
    suns = [{"name": "SYS - S1", "position": [0.0, 0.0, 0.0]}]
    start_pos = [-300e9, 0.0, 0.0]
    end_pos = [625e9, 0.0, 0.0]
    wp, _w1, _w2, min_sun_wp, has_dip = cast_transit.pick_dogleg_waypoint(start_pos, end_pos, suns)
    assert has_dip is False
    assert min_sun_wp >= 30e9
    assert cast_transit.vnorm(wp) < 1500e9


def test_resolve_deploy_target_clears_route_and_tolerates_waypoint_already_set(monkeypatch: pytest.MonkeyPatch) -> None:
    calls: list[str] = []

    def fake_call(cmd: str, args: dict, **kw: object) -> dict:
        calls.append(cmd)
        if cmd == "list_known_systems":
            return {
                "here": {"id": 30000001, "name": "SYS-A"},
                "systems": [{"id": 30000002, "name": "SYS-B", "distance_ly": 34.6, "visited": True}],
            }
        if cmd == "list_cast_targets":
            return {"targets": [], "truncated": False}
        if cmd == "clear_route":
            return {"cleared": True}
        if cmd == "add_waypoint":
            raise RuntimeError("game_error: WaypointAlreadySet")
        if cmd == "get_map_info":
            return _map_info("35,000.0 LS", visited=True)
        raise AssertionError(f"unexpected {cmd}")

    monkeypatch.setattr(cast_transit.aoo, "call", fake_call)
    here, target, map_info = cast_transit.resolve_deploy_target("Pilot", "SYS-B")
    assert here["name"] == "SYS-A"
    assert target["name"] == "SYS-B"
    assert map_info is not None
    assert calls.index("clear_route") < calls.index("add_waypoint")


def test_run_deploy_cast_rejects_non_three_lanterns() -> None:
    for bad in (2, 4):
        rc, report = cast_transit.run_deploy_cast("Pilot", "SYS-B", bad, 0.20, 1.0, 10, False)
        assert rc == 2
        assert report["status"] == "refused_invalid_kit"


def test_run_deploy_cast_selects_charged_torches_and_waits_for_vitals_cap(monkeypatch: pytest.MonkeyPatch) -> None:
    torches = [
        {"item_id": 100 + i, "charge": 85.0 if i in (0, 1, 9) else 0.0}
        for i in range(10)
    ]
    vitals_seq = [{"capacitor": 5.9}, {"capacitor": 240.0}]
    deploy_calls: list[dict] = []

    def fake_call(cmd: str, args: dict, **kw: object) -> dict:
        if cmd == "list_cargo":
            return {"items": [{"type_id": 99221, "type_name": "Cast Torch", "quantity": 6}]}
        if cmd == "list_known_systems":
            return {
                "here": {"id": 30000001, "name": "SYS-A"},
                "systems": [{"id": 30000002, "name": "SYS-B", "distance_ly": 34.6, "visited": True}],
            }
        if cmd == "list_cast_targets":
            return {"targets": [{"target_id": 30000002}], "truncated": False}
        if cmd == "get_map_info":
            return _map_info("35,000.0 LS", visited=True)
        if cmd == "get_cast_quote":
            return {
                "castable": True,
                "walled": False,
                "arrival": 1.0,
                "break_chance": None,
                "distance": 3.27e17,
                "landing_spread": 0.98e12,
                "charge_need": 195.0,
                "charge_held": 240.0,
                "temperature_k": 12.0,
                "heat_k": 100.0,
                "heat_limit_k": 800.0,
            }
        if cmd == "list_abilities":
            return {"modules": []}
        if cmd == "get_ship_state":
            return {"speed": 0.0, "in_space": True, "solar_system_id": 30000002}
        if cmd == "charge_torches":
            return {"torches": torches}
        if cmd == "get_vitals":
            return vitals_seq.pop(0) if vitals_seq else {"capacitor": 240.0}
        if cmd == "deploy_cast":
            deploy_calls.append(dict(args))
            return {"launched": True}
        if cmd == "get_cast_status":
            return {"phase": {"name": "landing", "left_s": 0.0}}
        raise AssertionError(f"unexpected {cmd}")

    monkeypatch.setattr(cast_transit.time, "sleep", lambda _s: None)
    monkeypatch.setattr(cast_transit.aoo, "call", fake_call)
    rc, report = cast_transit.run_deploy_cast("Pilot", "SYS-B", 3, 0.20, 1.0, 30, False)
    assert rc == 0
    assert report["status"] == "arrived"
    assert deploy_calls == [{"target_id": "30000002", "lantern_ids": [100, 101, 109]}]
    assert vitals_seq == []


def test_run_deploy_cast_aborts_on_cap_recharge_timeout(monkeypatch: pytest.MonkeyPatch) -> None:
    now = [0.0]
    deploy_called = False

    def fake_time() -> float:
        return now[0]

    def fake_sleep(s: float) -> None:
        now[0] += s

    def fake_call(cmd: str, args: dict, **kw: object) -> dict:
        nonlocal deploy_called
        if cmd == "list_cargo":
            return {"items": [{"type_id": 99221, "type_name": "Cast Torch", "quantity": 6}]}
        if cmd == "list_known_systems":
            return {
                "here": {"id": 30000001, "name": "SYS-A"},
                "systems": [{"id": 30000002, "name": "SYS-B", "distance_ly": 34.6, "visited": True}],
            }
        if cmd == "list_cast_targets":
            return {"targets": [{"target_id": 30000002}], "truncated": False}
        if cmd == "get_map_info":
            return _map_info("35,000.0 LS", visited=True)
        if cmd == "get_cast_quote":
            return {
                "castable": True,
                "walled": False,
                "arrival": 1.0,
                "break_chance": None,
                "distance": 3.27e17,
                "landing_spread": 0.98e12,
                "charge_need": 195.0,
                "charge_held": 240.0,
                "temperature_k": 12.0,
                "heat_k": 100.0,
                "heat_limit_k": 800.0,
            }
        if cmd == "list_abilities":
            return {"modules": []}
        if cmd == "get_ship_state":
            return {"speed": 0.0, "in_space": True, "solar_system_id": 30000001}
        if cmd == "charge_torches":
            return {"torches": [{"item_id": 1, "charge": 80.0}, {"item_id": 2, "charge": 80.0}, {"item_id": 3, "charge": 80.0}]}
        if cmd == "get_vitals":
            return {"capacitor": 5.0}
        if cmd == "deploy_cast":
            deploy_called = True
            return {"launched": True}
        raise AssertionError(f"unexpected {cmd}")

    monkeypatch.setattr(cast_transit.time, "time", fake_time)
    monkeypatch.setattr(cast_transit.time, "sleep", fake_sleep)
    monkeypatch.setattr(cast_transit.aoo, "call", fake_call)
    rc, report = cast_transit.run_deploy_cast("Pilot", "SYS-B", 3, 0.20, 1.0, 10, False)
    assert rc == 2
    assert report["status"] == "refused_cap_recharge_timeout"
    assert deploy_called is False


def test_run_deploy_cast_insufficient_cargo_torches_and_golden_reserve(monkeypatch: pytest.MonkeyPatch) -> None:
    # 1. < 3 cargo Torches fails cleanly before quoting (avoids confusing not_the_kit)
    def fake_low(cmd: str, args: dict, **kw: object) -> dict:
        if cmd == "list_cargo":
            return {"items": [{"type_id": 99221, "type_name": "Cast Torch", "quantity": 2}]}
        raise AssertionError(f"should not call {cmd}")

    monkeypatch.setattr(cast_transit.aoo, "call", fake_low)
    rc, rep = cast_transit.run_deploy_cast("Pilot", "SYS-TGT", 3, 0.20, 1.0, 10, False)
    assert rc == 2
    assert rep["status"] == "refused_insufficient_cargo_torches"
    assert rep["cargo_torches"] == 2

    # 2. Golden Reserve blocks last-shot on unvisited target (remaining 2 < 3)
    def _mock_target(*, visited: bool, bubble_ls: str, spread_m: float):
        def _fn(cmd: str, args: dict, **kw: object) -> dict:
            if cmd == "list_cargo":
                return {"items": [{"type_id": 99221, "type_name": "Cast Torch", "quantity": 5}]}
            if cmd == "list_known_systems":
                return {
                    "here": {"id": 39000001, "name": "Caustic 39000001"},
                    "systems": [{"id": 30000101, "name": "TGT", "distance_ly": 31.5, "visited": visited}],
                }
            if cmd == "list_cast_targets":
                return {"targets": [{"target_id": 30000101}], "truncated": False}
            if cmd == "get_map_info":
                return _map_info(bubble_ls, visited=visited)
            if cmd == "get_cast_quote":
                return {
                    "castable": True,
                    "walled": False,
                    "arrival": 1.0,
                    "break_chance": None,
                    "distance": 31.5 * cast_transit.LY_METERS,
                    "landing_spread": spread_m,
                    "charge_need": 100.0,
                    "charge_held": 200.0,
                    "temperature_k": 12.0,
                    "heat_k": 80.0,
                    "heat_limit_k": 800.0,
                }
            if cmd == "list_abilities":
                return {"modules": []}
            if cmd == "get_ship_state":
                return {"speed": 0.0, "in_space": True, "solar_system_id": 30000101}
            if cmd == "charge_torches":
                return {"torches": [{"item_id": 1, "charge": 80.0}, {"item_id": 2, "charge": 80.0}, {"item_id": 3, "charge": 80.0}]}
            if cmd == "get_vitals":
                return {"capacitor": 240.0}
            if cmd == "deploy_cast":
                return {"launched": True}
            if cmd == "get_cast_status":
                return {"phase": {"name": "landing", "left_s": 0.0}}
            raise AssertionError(f"unexpected {cmd}")
        return _fn

    monkeypatch.setattr(cast_transit.time, "sleep", lambda _s: None)
    monkeypatch.setattr(cast_transit.aoo, "call", _mock_target(visited=False, bubble_ls="40,000.0 LS", spread_m=0.89e12))
    rc_gr, rep_gr = cast_transit.run_deploy_cast("Pilot", "TGT", 3, 0.20, 1.0, 10, False)
    assert rc_gr == 2 and rep_gr["status"] == "refused_golden_reserve"

    # 3. Same 5 Torches ARE allowed to escape to a visited <= 0.25x catch system
    monkeypatch.setattr(cast_transit.aoo, "call", _mock_target(visited=True, bubble_ls="40,000.0 LS", spread_m=0.89e12))
    rc_ok, rep_ok = cast_transit.run_deploy_cast("Pilot", "TGT", 3, 0.20, 1.0, 10, False)
    assert rc_ok == 0 and rep_ok["status"] == "arrived"

    # 4. --allow-last-shot overrides Golden Reserve on unvisited target
    monkeypatch.setattr(cast_transit.aoo, "call", _mock_target(visited=False, bubble_ls="40,000.0 LS", spread_m=0.89e12))
    rc_ov, rep_ov = cast_transit.run_deploy_cast("Pilot", "TGT", 3, 0.20, 1.0, 10, False, allow_last_shot=True)
    assert rc_ov == 0 and rep_ov["status"] == "arrived"


def test_run_sweep_deploy_skips_zero_ly_caustic_parent_and_sorts(monkeypatch: pytest.MonkeyPatch) -> None:
    def fake_call(cmd: str, args: dict, **kw: object) -> dict:
        if cmd == "list_known_systems":
            q = args.get("query")
            all_sys = [
                {"id": 30000100, "name": "PARENT", "distance_ly": 0.0, "visited": True},
                {"id": 30000101, "name": "UNVISITED", "distance_ly": 31.5, "visited": False},
                {"id": 30000102, "name": "CATCH", "distance_ly": 95.1, "visited": True},
                {"id": 30000103, "name": "BLOCKED", "distance_ly": 40.0, "visited": True},
            ]
            if q:
                return {"here": {"id": 39000001, "name": "Caustic 39000001"}, "systems": [s for s in all_sys if s["name"] == q]}
            return {"here": {"id": 39000001, "name": "Caustic 39000001"}, "systems": all_sys}
        if cmd == "list_cast_targets":
            return {"targets": [{"target_id": 30000101}, {"target_id": 30000102}, {"target_id": 30000103}], "truncated": False}
        if cmd == "get_map_info":
            name = args.get("system")
            return _map_info("40,000.0 LS", visited=(name != "UNVISITED"))
        if cmd == "get_cast_quote":
            tid = str(args.get("target_id"))
            if tid == "30000103":
                return {"castable": True, "walled": False, "arrival": 1.0, "break_chance": 0.2, "distance": 40.0 * cast_transit.LY_METERS, "landing_spread": 5.0e14, "temperature_k": 10.0, "heat_k": 50.0, "heat_limit_k": 800.0}
            spread = 0.89e12 if tid == "30000101" else 1.5e12
            return {"castable": True, "walled": False, "arrival": 1.0, "break_chance": None, "distance": 35.0 * cast_transit.LY_METERS, "landing_spread": spread, "temperature_k": 10.0, "heat_k": 50.0, "heat_limit_k": 800.0}
        raise AssertionError(f"unexpected {cmd}")

    monkeypatch.setattr(cast_transit.aoo, "call", fake_call)
    rep = cast_transit.run_sweep_deploy("Pilot", max_spread_ratio=0.20)
    names = [c["system"] for c in rep["candidates"]]
    assert "PARENT" not in names
    assert names == ["CATCH", "UNVISITED", "BLOCKED"]


def test_run_deploy_cast_tops_up_partially_charged_torches(monkeypatch: pytest.MonkeyPatch) -> None:
    charge_calls: list[dict] = []
    cap_seq = iter([250.0, 250.0, 250.0])

    def fake_call(cmd: str, args: dict, **kw: object) -> dict:
        if cmd == "list_cargo":
            return {"items": [{"type_id": 99221, "type_name": "Cast Torch", "quantity": 6}]}
        if cmd == "list_known_systems":
            return {
                "here": {"id": 30000001, "name": "ORIGIN"},
                "systems": [{"id": 30000002, "name": "CATCH", "distance_ly": 35.0, "visited": True}],
            }
        if cmd == "list_cast_targets":
            return {"targets": [{"target_id": 30000002}], "truncated": False}
        if cmd == "get_map_info":
            return _map_info("40,000.0 LS", visited=True)
        if cmd == "get_cast_quote":
            return {
                "castable": True,
                "walled": False,
                "arrival": 1.0,
                "break_chance": None,
                "distance": 35.0 * cast_transit.LY_METERS,
                "landing_spread": 0.99e12,
                "charge_need": 100.0,
                "charge_held": 250.0,
                "temperature_k": 12.0,
                "heat_k": 80.0,
                "heat_limit_k": 800.0,
            }
        if cmd == "list_abilities":
            return {"modules": []}
        if cmd == "get_ship_state":
            return {"speed": 0.0, "in_space": True, "solar_system_id": 30000002}
        if cmd == "charge_torches":
            charge_calls.append(dict(args))
            if len(charge_calls) == 1:
                return {
                    "torches": [
                        {"item_id": 101, "charge": 85.7, "capacity": 137.88},
                        {"item_id": 102, "charge": 85.7, "capacity": 137.88},
                        {"item_id": 103, "charge": 85.7, "capacity": 137.88},
                    ]
                }
            return {
                "torches": [
                    {"item_id": 101, "charge": 137.88, "capacity": 137.88},
                    {"item_id": 102, "charge": 137.88, "capacity": 137.88},
                    {"item_id": 103, "charge": 137.88, "capacity": 137.88},
                ]
            }
        if cmd == "get_vitals":
            return {"capacitor": next(cap_seq, 250.0)}
        if cmd == "deploy_cast":
            assert len(charge_calls) == 2
            return {"launched": True}
        if cmd == "get_cast_status":
            return {"phase": {"name": "landing", "left_s": 0.0}}
        raise AssertionError(f"unexpected {cmd}")

    monkeypatch.setattr(cast_transit.time, "sleep", lambda _s: None)
    monkeypatch.setattr(cast_transit.aoo, "call", fake_call)
    rc, rep = cast_transit.run_deploy_cast("Pilot", "CATCH", 3, 0.20, 1.0, 30, False)
    assert rc == 0
    assert rep["status"] == "arrived"
    assert rep["charge_passes"] == 2
    assert charge_calls == [{}, {"lantern_ids": [101, 102, 103]}]


def test_do_cast_point_auto_doglegs_around_sun(monkeypatch: pytest.MonkeyPatch) -> None:
    calls: list[tuple[str, dict]] = []

    def fake_aoo(cmd: str, args: dict, **kw: object) -> dict:
        if cmd == "get_ship_state":
            return {"position": [50e9, 0.0, 0.0]}
        if cmd == "list_landmarks":
            return {
                "solar_system_name": "SYS-001",
                "landmarks": [{"kind": "Sun", "name": "SYS-001", "position": [0.0, 0.0, 0.0]}],
            }
        raise AssertionError(f"unexpected {cmd}")

    def fake_plot(char: str, plot_args: dict, label: str, program: str | None = None):
        calls.append((label, dict(plot_args)))
        return {"position": [plot_args["x"], plot_args["y"], plot_args["z"]]}, {"internal": 90.0}

    monkeypatch.setattr(cast_transit.aoo, "call", fake_aoo)
    monkeypatch.setattr(cast_transit, "wait_for_settle_and_plot", fake_plot)

    # Blocked across [0,0,0] Sun -> dogleg first, then target
    cast_transit.do_cast_point("Pilot", [-75e9, -10e9, 0.0], label="base")
    assert [c[0] for c in calls] == ["dogleg-base", "base"]

    # Clear path -> single direct hop
    calls.clear()

    def fake_aoo_clear(cmd: str, args: dict, **kw: object) -> dict:
        if cmd == "get_ship_state":
            return {"position": [0.0, 100e9, 0.0]}
        if cmd == "list_landmarks":
            return {
                "solar_system_name": "SYS-001",
                "landmarks": [{"kind": "Sun", "name": "SYS-001", "position": [0.0, 0.0, 0.0]}],
            }
        raise AssertionError(f"unexpected {cmd}")

    monkeypatch.setattr(cast_transit.aoo, "call", fake_aoo_clear)
    cast_transit.do_cast_point("Pilot", [50e9, 100e9, 0.0], label="base")
    assert [c[0] for c in calls] == ["base"]


def test_estimate_deploy_torches_scaling_law() -> None:
    d_long = 100.0
    expected_ui_3_long = (
        d_long * cast_transit.LY_METERS * cast_transit.CLEAR_RAY_SPREAD_FRACTION
        / cast_transit.LS_METERS
        * cast_transit.UI_TO_MCP_SPREAD_RATIO
    )
    expected_ui_12_long = expected_ui_3_long / math.sqrt(55.0)
    long_est = cast_transit.estimate_deploy_torches(distance_ly=d_long)
    assert abs(long_est["ui_spread_3_ls"] - expected_ui_3_long) <= 0.2
    assert abs(long_est["ui_spread_12_ls"] - expected_ui_12_long) <= 0.2
    assert long_est["recommended_torches"] is None
    assert long_est["min_safe_bubble_ls_3"] is not None
    assert long_est["min_safe_bubble_ls_12"] is not None

    half_est = cast_transit.estimate_deploy_torches(distance_ly=d_long / 2.0)
    assert abs(half_est["ui_spread_3_ls"] - long_est["ui_spread_3_ls"] * 0.5) <= 0.2
    assert abs(half_est["ui_spread_12_ls"] - long_est["ui_spread_12_ls"] * 0.5) <= 0.2


def test_estimate_deploy_torches_small_bubble_and_obstructed() -> None:
    small = cast_transit.estimate_deploy_torches(
        distance_ly=30.0,
        bubble_ls=3000.0,
        max_spread_ratio=0.20,
    )
    assert small["recommended_torches"] == 9
    assert small["achievable_in_mcp"] is False
    assert small["achievable_in_ui"] is True
    assert small["landing_confidence_3"] == "low"
    assert small["landing_confidence_12"] == "high"

    blocked = cast_transit.estimate_deploy_torches(
        distance_ly=30.0,
        bubble_ls=3000.0,
        ray_obstructed=True,
    )
    assert blocked["recommended_torches"] is None
    assert blocked["achievable_in_mcp"] is False
    assert blocked["achievable_in_ui"] is False
    assert blocked["landing_confidence_3"] == "very_low"
    assert blocked["landing_confidence_12"] == "very_low"


def test_interstellar_safety_includes_torch_estimate() -> None:
    quote = {
        "castable": True,
        "walled": False,
        "arrival": 1.0,
        "break_chance": None,
        "distance": 30.0 * cast_transit.LY_METERS,
        "landing_spread": 30.0 * cast_transit.LY_METERS * cast_transit.CLEAR_RAY_SPREAD_FRACTION,
        "temperature_k": 12.0,
        "heat_k": 100.0,
        "heat_limit_k": 800.0,
    }
    res = cast_transit.check_interstellar_safety(
        quote,
        _map_info("3,000.0 LS", visited=True),
        distance_ly=30.0,
    )
    assert res["safe"] is False
    te = res["torch_estimate"]
    assert te["recommended_torches"] == 9
    assert te["achievable_in_ui"] is True
    assert te["landing_confidence_12"] == "high"

