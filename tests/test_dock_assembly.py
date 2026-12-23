"""Unit tests for Loop 1 docking automation in dock_assembly.py."""

from __future__ import annotations

import sys
from pathlib import Path
from typing import Any

import pytest

REPO_ROOT = Path(__file__).resolve().parent.parent
DOCKING_SCRIPTS = REPO_ROOT / ".agents" / "skills" / "docking" / "scripts"
sys.path.insert(0, str(DOCKING_SCRIPTS))

import dock_assembly  # noqa: E402
from aoo import GameError  # noqa: E402


class FakeClock:
    def __init__(self, start: float = 1000.0) -> None:
        self.now = start

    def time(self) -> float:
        return self.now

    def sleep(self, seconds: float) -> None:
        self.now += max(0.0, float(seconds))


def _patch_clock(monkeypatch: pytest.MonkeyPatch) -> FakeClock:
    clock = FakeClock()
    monkeypatch.setattr(dock_assembly.time, "time", clock.time)
    monkeypatch.setattr(dock_assembly.time, "sleep", clock.sleep)
    return clock


def _sample_ports() -> dict[str, Any]:
    return {
        "lanes": {
            "dock": {
                "ship": [
                    {"port": ["101", "1"], "mark": "ready", "facing": "y+"},
                    {"port": ["101", "2"], "mark": "ready", "facing": "x+"},
                ],
                "target": [
                    {"port": ["202", "10"], "mark": "ready", "facing": "y-"},
                ],
            },
            "connect": {
                "ship": [
                    {"section_id": "101", "connector_id": "3", "mark": "ready", "facing": "y+"},
                ],
                "target": [
                    {"section_id": "303", "connector_id": "4", "mark": "ready", "facing": "y-"},
                ],
            },
        }
    }


def test_preflight_cannot_move_exits_2(monkeypatch: pytest.MonkeyPatch) -> None:
    _patch_clock(monkeypatch)
    calls: list[str] = []

    def fake_c(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        calls.append(cmd)
        if cmd == "get_dock_status":
            return {"docked": False, "docking_mode": False}
        if cmd == "get_ship_state":
            return {"max_speed": 0.0}
        return {}

    monkeypatch.setattr(dock_assembly, "_c", fake_c)

    code, res = dock_assembly.dock_assembly(ball_id="9223372036800000001", character="Tester")
    assert code == 2
    assert res["status"] == "cannot_move"
    assert "fly_to" not in calls
    assert "dock" not in calls


def test_preflight_eta_exceeded_exits_2(monkeypatch: pytest.MonkeyPatch) -> None:
    _patch_clock(monkeypatch)
    calls: list[str] = []

    def fake_c(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        calls.append(cmd)
        if cmd == "get_dock_status":
            return {"docked": False, "docking_mode": False}
        if cmd == "get_ship_state":
            return {"max_speed": 40.0}
        if cmd == "list_ships":
            return {"ships": []}
        if cmd == "get_temperature":
            return {"external": 120.0, "internal": 300.0, "overheat_at": 500.0, "state": "nominal"}
        if cmd == "get_direction":
            return {"distance": 60000.0}
        return {}

    monkeypatch.setattr(dock_assembly, "_c", fake_c)

    code, res = dock_assembly.dock_assembly(ball_id="9223372036800000001", character="Tester")
    assert code == 2
    assert res["status"] == "eta_exceeded"
    assert "fly_to" not in calls
    assert "dock" not in calls


def test_not_a_port_redirects_to_port_ball_id(monkeypatch: pytest.MonkeyPatch) -> None:
    _patch_clock(monkeypatch)
    marker_id = "9223372036800000002"
    port_id = "9223372036800000003"
    dock_calls: list[str] = []
    dock_status_polls = 0

    def fake_c(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        nonlocal dock_status_polls
        args = args or {}
        if cmd == "get_dock_status":
            dock_status_polls += 1
            if dock_status_polls == 1:
                return {"docked": False, "docking_mode": False}
            return {"docked": True, "target_id": port_id, "gap": 0.2, "tilt_degrees": 0.4}
        if cmd == "get_ship_state":
            return {"max_speed": 60.0}
        if cmd == "list_ships":
            return {"ships": []}
        if cmd == "get_temperature":
            return {"external": 100.0, "internal": 300.0, "overheat_at": 500.0, "state": "nominal"}
        if cmd == "get_direction":
            return {"distance": 120.0}
        if cmd == "get_view":
            return {"view": "inflight"}
        if cmd == "set_flight_input":
            return {}
        if cmd == "list_dock_ports":
            if str(args.get("ball_id")) == marker_id:
                raise GameError(
                    "not_a_port: marker has nearby port",
                    data={"error": {"data": {"code": "not_a_port", "port_ball_id": port_id}}},
                )
            return _sample_ports()
        if cmd == "dock":
            dock_calls.append(str(args.get("ball_id")))
            return {"ship_port": ["101", "1"], "target_port": ["202", "10"]}
        return {}

    monkeypatch.setattr(dock_assembly, "_c", fake_c)

    code, res = dock_assembly.dock_assembly(ball_id=marker_id, character="Tester")
    assert code == 0
    assert res["status"] == "docked"
    assert res["target_ball_id"] == port_id
    assert dock_calls == [port_id]


def test_happy_path_approach_and_dock(monkeypatch: pytest.MonkeyPatch) -> None:
    _patch_clock(monkeypatch)
    target_id = "9223372036800000001"
    dist = 900.0
    dock_poll_stage = 0
    calls: list[tuple[str, dict[str, Any]]] = []

    def fake_c(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        nonlocal dist, dock_poll_stage
        args = args or {}
        calls.append((cmd, args))
        if cmd == "get_dock_status":
            if not any(c == "dock" for c, _ in calls):
                return {"docked": False, "docking_mode": False}
            dock_poll_stage += 1
            if dock_poll_stage == 1:
                return {"docked": False, "docking_mode": True, "gap": 25.0, "tilt_degrees": 12.0, "magnet": None, "approach": {"state": "approaching"}}
            if dock_poll_stage == 2:
                return {"docked": False, "docking_mode": True, "gap": 4.0, "tilt_degrees": 2.5, "magnet": "captured", "approach": {"state": "captured", "ended": True}}
            return {"docked": True, "docking_mode": False, "target_id": target_id, "gap": 0.1, "tilt_degrees": 0.2, "approach": {"state": "docked", "ended": True}}
        if cmd == "get_ship_state":
            return {"max_speed": 80.0}
        if cmd == "list_ships":
            return {"ships": []}
        if cmd == "get_temperature":
            return {"external": 90.0, "internal": 295.0, "overheat_at": 500.0, "state": "nominal"}
        if cmd == "get_direction":
            if any(c == "fly_to" for c, _ in calls):
                dist = max(140.0, dist - 400.0)
            return {"distance": dist}
        if cmd == "get_view":
            return {"view": "free_cursor"}
        if cmd == "open_view":
            return {"view": args.get("view")}
        if cmd == "set_flight_input":
            return {}
        if cmd == "fly_to":
            return {"issued": True}
        if cmd == "get_flight_input":
            if dist <= 160.0:
                return {"guided": {"flight": None, "last_end": "arrived: in dock range"}}
            return {"guided": {"flight": "fly_to", "last_end": None}}
        if cmd == "list_dock_ports":
            return _sample_ports()
        if cmd == "dock":
            return {"ship_port": ["101", "1"], "target_port": ["202", "10"]}
        return {}

    monkeypatch.setattr(dock_assembly, "_c", fake_c)

    code, res = dock_assembly.dock_assembly(ball_id=target_id, character="Tester")
    assert code == 0
    assert res["status"] == "docked"
    assert res["attempts"] == 1
    assert any(c == "open_view" and a == {"view": "inflight"} for c, a in calls)
    assert any(c == "fly_to" and a["ball_id"] == target_id for c, a in calls)
    assert any(c == "dock" and a == {"ball_id": target_id} for c, a in calls)


def test_blocked_approach_recovers_with_go_around(monkeypatch: pytest.MonkeyPatch) -> None:
    _patch_clock(monkeypatch)
    target_id = "9223372036800000001"
    dock_attempt = 0
    fly_calls: list[dict[str, Any]] = []
    cancels = 0

    def fake_c(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        nonlocal dock_attempt, cancels
        args = args or {}
        if cmd == "get_dock_status":
            if dock_attempt == 0:
                return {"docked": False, "docking_mode": False}
            if dock_attempt == 1:
                return {"docked": False, "docking_mode": True, "gap": 18.0, "tilt_degrees": 9.0, "approach": {"state": "blocked", "ended": True}}
            return {"docked": True, "target_id": target_id, "gap": 0.1, "tilt_degrees": 0.3, "approach": {"state": "docked", "ended": True}}
        if cmd == "get_ship_state":
            return {"max_speed": 60.0}
        if cmd == "list_ships":
            return {"ships": []}
        if cmd == "get_temperature":
            return {"external": 100.0, "internal": 300.0, "overheat_at": 500.0, "state": "nominal"}
        if cmd == "get_direction":
            return {"distance": 120.0 if not fly_calls else 60.0}
        if cmd == "get_view":
            return {"view": "inflight"}
        if cmd == "set_flight_input":
            return {}
        if cmd == "fly_to":
            fly_calls.append(args)
            return {"issued": True}
        if cmd == "list_dock_ports":
            return _sample_ports()
        if cmd == "cancel_docking":
            cancels += 1
            return {"cancelled": True}
        if cmd == "dock":
            dock_attempt += 1
            return {"ship_port": ["101", "1"], "target_port": ["202", "10"]}
        return {}

    monkeypatch.setattr(dock_assembly, "_c", fake_c)

    code, res = dock_assembly.dock_assembly(ball_id=target_id, character="Tester", max_attempts=3)
    assert code == 0
    assert res["status"] == "docked"
    assert res["attempts"] == 2
    assert cancels >= 1
    assert any(fc.get("go_around") is True for fc in fly_calls)


def test_stalled_recessed_clamp_falls_back_to_pinned_port_pair(monkeypatch: pytest.MonkeyPatch) -> None:
    _patch_clock(monkeypatch)
    target_id = "9223372036800000001"
    dock_calls: list[dict[str, Any]] = []
    cancels = 0

    def fake_c(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        nonlocal cancels
        args = args or {}
        if cmd == "get_dock_status":
            if not dock_calls:
                return {"docked": False, "docking_mode": False}
            if len(dock_calls) == 1:
                return {
                    "docked": False,
                    "docking_mode": True,
                    "gap": 6.2,
                    "tilt_degrees": 18.0,
                    "magnet": None,
                    "approach": {"state": "approaching", "ended": False},
                }
            return {"docked": True, "target_id": target_id, "gap": 0.2, "tilt_degrees": 0.5}
        if cmd == "get_ship_state":
            return {"max_speed": 60.0}
        if cmd == "list_ships":
            return {"ships": []}
        if cmd == "get_temperature":
            return {"external": 100.0, "internal": 300.0, "overheat_at": 500.0, "state": "nominal"}
        if cmd == "get_direction":
            return {"distance": 110.0}
        if cmd == "get_view":
            return {"view": "inflight"}
        if cmd == "set_flight_input":
            return {}
        if cmd == "list_dock_ports":
            return _sample_ports()
        if cmd == "cancel_docking":
            cancels += 1
            return {"cancelled": True}
        if cmd == "dock":
            dock_calls.append(args)
            return {}
        return {}

    monkeypatch.setattr(dock_assembly, "_c", fake_c)

    code, res = dock_assembly.dock_assembly(
        ball_id=target_id,
        character="Tester",
        dock_stall_seconds=10.0,
        max_attempts=3,
    )
    assert code == 0
    assert res["status"] == "docked"
    assert res["attempts"] == 2
    assert cancels >= 1
    assert dock_calls[0] == {"ball_id": target_id}
    assert dock_calls[1] == {"ball_id": target_id, "ship_port": ["101", "1"], "target_port": ["202", "10"]}


def test_inspect_ports_lists_lanes_without_moving(monkeypatch: pytest.MonkeyPatch) -> None:
    _patch_clock(monkeypatch)
    target_id = "9223372036800000001"
    calls: list[str] = []

    def fake_c(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        calls.append(cmd)
        if cmd == "get_dock_status":
            return {"docked": False, "docking_mode": False}
        if cmd == "get_ship_state":
            return {"max_speed": 50.0}
        if cmd == "list_ships":
            return {"ships": []}
        if cmd == "get_temperature":
            return {"external": 90.0, "internal": 295.0, "overheat_at": 500.0, "state": "nominal"}
        if cmd == "get_direction":
            return {"distance": 140.0}
        if cmd == "list_dock_ports":
            return _sample_ports()
        return {}

    monkeypatch.setattr(dock_assembly, "_c", fake_c)

    code, res = dock_assembly.dock_assembly(ball_id=target_id, character="Tester", inspect_ports=True)
    assert code == 0
    assert res["status"] == "ports_listed"
    assert len(res["candidate_pairs"]) == 3
    assert "dock" not in calls
    assert "fly_to" not in calls


def test_merge_checks_preview_blocks_shed_and_merges_when_safe(monkeypatch: pytest.MonkeyPatch) -> None:
    _patch_clock(monkeypatch)
    target_id = "9223372036800000001"
    shed_ids = [901]
    merge_calls: list[dict[str, Any]] = []

    def fake_c(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        args = args or {}
        if cmd == "get_dock_status":
            return {"docked": True, "target_id": target_id}
        if cmd == "get_merge_preview":
            return {"mergeable": True, "shed_section_ids": list(shed_ids)}
        if cmd == "merge_section":
            merge_calls.append(args)
            return {"merged_ball_id": target_id, "shed_section_ids": list(shed_ids)}
        return {}

    monkeypatch.setattr(dock_assembly, "_c", fake_c)

    code_block, res_block = dock_assembly.dock_assembly(ball_id=target_id, character="Tester", merge=True)
    assert code_block == 2
    assert res_block["status"] == "merge_would_shed_sections"
    assert merge_calls == []

    shed_ids.clear()
    code_ok, res_ok = dock_assembly.dock_assembly(ball_id=target_id, character="Tester", merge=True)
    assert code_ok == 0
    assert res_ok["status"] == "merged"
    assert merge_calls == [{"ball_id": target_id}]


def test_dock_services_refuel_and_take_all(monkeypatch: pytest.MonkeyPatch) -> None:
    _patch_clock(monkeypatch)
    target_id = "9223372036800000001"
    calls: list[tuple[str, dict[str, Any]]] = []
    refuel_attempts = 0

    def fake_c(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        nonlocal refuel_attempts
        args = args or {}
        calls.append((cmd, args))
        if cmd == "get_dock_status":
            return {"docked": True, "target_id": target_id}
        if cmd == "get_dock_services":
            return {"cargo_access": True, "refueling": True, "fuel_types": [98667]}
        if cmd == "refuel_at_dock":
            refuel_attempts += 1
            if refuel_attempts == 1:
                raise GameError("not_settled", data={"error": {"data": {"code": "not_settled"}}})
            return {"fuel": 1997.8}
        if cmd == "list_dock_hold":
            return {"items": [{"item_id": "555", "type_name": "Gravity Sensor", "quantity": 1}]}
        if cmd == "take_from_dock":
            return {"taken": 1}
        return {}

    monkeypatch.setattr(dock_assembly, "_c", fake_c)

    code, res = dock_assembly.dock_assembly(
        ball_id=target_id,
        character="Tester",
        refuel=True,
        take_all=True,
    )
    assert code == 0
    assert res["refuel_result"] == {"fuel": 1997.8}
    assert res["take_result"] == {"taken": 1}
    assert ("get_dock_services", {}) in calls
    assert ("list_dock_hold", {}) in calls
    assert ("take_from_dock", {"item_id": 0}) in calls


def test_undock_waits_and_restores_inflight_view(monkeypatch: pytest.MonkeyPatch) -> None:
    _patch_clock(monkeypatch)
    polls = 0
    calls: list[tuple[str, dict[str, Any]]] = []

    def fake_c(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        nonlocal polls
        args = args or {}
        calls.append((cmd, args))
        if cmd == "get_dock_status":
            polls += 1
            if polls < 3:
                return {"docked": True, "docking_mode": False, "target_id": "9223372036800000001"}
            return {"docked": False, "docking_mode": False}
        if cmd == "undock":
            return {"undocked": True}
        if cmd == "get_view":
            return {"view": "free_cursor"}
        if cmd == "open_view":
            return {"view": "inflight"}
        if cmd == "set_flight_input":
            return {}
        return {}

    monkeypatch.setattr(dock_assembly, "_c", fake_c)

    code, res = dock_assembly.undock_ship(character="Tester")
    assert code == 0
    assert res["status"] == "undocked"
    assert ("undock", {}) in calls
    assert ("open_view", {"view": "inflight"}) in calls
    assert ("set_flight_input", dock_assembly.ZERO_INPUT) in calls


def test_hostile_abort_cancels_docking(monkeypatch: pytest.MonkeyPatch) -> None:
    _patch_clock(monkeypatch)
    target_id = "9223372036800000001"
    hostile_tick = False
    calls: list[str] = []

    def fake_c(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        nonlocal hostile_tick
        calls.append(cmd)
        if cmd == "get_dock_status":
            return {"docked": False, "docking_mode": hostile_tick}
        if cmd == "get_ship_state":
            return {"max_speed": 60.0}
        if cmd == "list_ships":
            if hostile_tick:
                return {"ships": [{"ball_id": "777", "type_name": "Conservator Drone", "targeting_me": True, "distance": 14000.0}]}
            return {"ships": []}
        if cmd == "get_temperature":
            return {"external": 90.0, "internal": 300.0, "overheat_at": 500.0, "state": "nominal"}
        if cmd == "get_direction":
            return {"distance": 120.0}
        if cmd == "get_view":
            return {"view": "inflight"}
        if cmd == "set_flight_input":
            return {}
        if cmd == "list_dock_ports":
            return _sample_ports()
        if cmd == "dock":
            hostile_tick = True
            return {}
        if cmd == "cancel_docking":
            return {"cancelled": True}
        return {}

    monkeypatch.setattr(dock_assembly, "_c", fake_c)

    code, res = dock_assembly.dock_assembly(ball_id=target_id, character="Tester")
    assert code == 1
    assert res["status"] == "hostile_abort"
    assert "cancel_docking" in calls
    assert "stop" in calls
