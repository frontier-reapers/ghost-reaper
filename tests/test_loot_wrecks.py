"""Unit tests for dual 3D NPC clearance and escape-on-hostile guards in loot_wrecks.py."""

from __future__ import annotations

import sys
from pathlib import Path
from typing import Any

REPO_ROOT = Path(__file__).resolve().parent.parent
PILOT_SCRIPTS = REPO_ROOT / ".agents" / "skills" / "pilot" / "scripts"
sys.path.insert(0, str(PILOT_SCRIPTS))

import loot_wrecks  # noqa: E402


def test_dual_npc_gate_aborts_when_ship_too_close_even_if_wreck_far() -> None:
    """Reproduces the Grave Wright loss: wreck is 280 km from NPC, but ship is 28 km away."""
    ship_pos = [0.0, 0.0, 0.0]
    npc_pos = [28_000.0, 0.0, 0.0]
    wreck_pos = [308_000.0, 0.0, 0.0]
    escaped = {"called": False}
    transited = {"called": False}

    def fake_call(cmd: str, args: dict[str, Any] | None = None) -> dict[str, Any]:
        if cmd == "get_ship_state":
            return {"position": ship_pos}
        if cmd == "list_ships":
            return {
                "ships": [
                    {
                        "ball_id": "9001",
                        "type_name": "Grave Wright",
                        "npc": True,
                        "distance": 28_000.0,
                        "targeting_me": False,
                        "attacking_me": False,
                    }
                ]
            }
        if cmd == "list_nearby":
            return {
                "objects": [
                    {
                        "ball_id": "8001",
                        "type_name": "Damaged Drifting Cache",
                        "distance": 308_000.0,
                    }
                ]
            }
        if cmd == "get_direction":
            bid = str((args or {}).get("ball_id"))
            if bid == "9001":
                return {"direction": [1.0, 0.0, 0.0], "centre_distance": npc_pos[0], "distance": npc_pos[0]}
            return {"direction": [1.0, 0.0, 0.0], "centre_distance": wreck_pos[0], "distance": wreck_pos[0]}
        if cmd == "get_temperature":
            return {"external": 10.0, "internal": 30.0, "state": "frozen"}
        if cmd == "get_vitals":
            return {"fuel": 1200.0}
        raise AssertionError(f"unexpected {cmd}")

    rc, rep = loot_wrecks.sweep_wrecks(
        call_fn=fake_call,
        character="Tester",
        types={"Damaged Drifting Cache"},
        min_npc_m=45_000.0,
        transit_fn=lambda *a, **kw: transited.__setitem__("called", True) or {"abort_reason": None},
        escape_fn=lambda: escaped.__setitem__("called", True) or {"attempted": True, "ok": True},
    )

    assert rc == 1
    assert rep["status"] == "hostile_abort"
    assert "Grave Wright" in str(rep["abort_reason"])
    assert escaped["called"] is True
    assert transited["called"] is False


def test_hostile_alert_during_transit_aborts_immediately_without_continuing() -> None:
    transit_calls: list[str] = []
    escaped = {"called": False}

    def fake_call(cmd: str, args: dict[str, Any] | None = None) -> dict[str, Any]:
        if cmd == "get_ship_state":
            return {"position": [0.0, 0.0, 0.0]}
        if cmd == "list_ships":
            return {"ships": []}
        if cmd == "list_nearby":
            return {
                "objects": [
                    {"ball_id": "101", "type_name": "Miner Wrecks", "distance": 50_000.0},
                    {"ball_id": "102", "type_name": "Freighter Wreck", "distance": 60_000.0},
                ]
            }
        if cmd == "get_direction":
            bid = str((args or {}).get("ball_id"))
            d = 50_000.0 if bid == "101" else 60_000.0
            return {"direction": [1.0, 0.0, 0.0], "centre_distance": d, "distance": d}
        if cmd == "get_temperature":
            return {"external": 10.0, "internal": 30.0, "state": "frozen"}
        if cmd == "get_vitals":
            return {"fuel": 1200.0}
        raise AssertionError(f"unexpected {cmd}")

    def fake_transit(bid: str, *_a: Any) -> dict[str, Any]:
        transit_calls.append(bid)
        return {"abort_reason": "hostile_alert: Grave Wright locking at 28000 m"}

    rc, rep = loot_wrecks.sweep_wrecks(
        call_fn=fake_call,
        character="Tester",
        types={"Miner Wrecks", "Freighter Wreck"},
        transit_fn=fake_transit,
        escape_fn=lambda: escaped.__setitem__("called", True) or {"attempted": True, "ok": True},
    )

    assert rc == 1
    assert rep["status"] == "hostile_abort"
    assert transit_calls == ["101"]
    assert escaped["called"] is True


def test_keep_and_exclude_filtering_uses_string_item_id() -> None:
    taken: list[dict[str, Any]] = []

    def fake_call(cmd: str, args: dict[str, Any] | None = None) -> dict[str, Any]:
        if cmd == "get_ship_state":
            return {"position": [0.0, 0.0, 0.0]}
        if cmd == "list_ships":
            return {"ships": []}
        if cmd == "list_nearby":
            if taken:
                return {"objects": []}
            return {"objects": [{"ball_id": "201", "type_name": "Miner Wrecks", "distance": 900.0}]}
        if cmd == "get_direction":
            return {"direction": [1.0, 0.0, 0.0], "centre_distance": 900.0, "distance": 900.0}
        if cmd == "get_temperature":
            return {"external": 10.0, "internal": 30.0, "state": "frozen"}
        if cmd == "get_vitals":
            return {"fuel": 1200.0}
        if cmd == "list_container":
            return {
                "items": [
                    {"item_id": 9000000000000001, "type_name": "C-Salt", "quantity": 9.0},
                    {"item_id": 9000000000000002, "type_name": "Contaminated Neuron", "quantity": 1},
                    {"item_id": 9000000000000003, "type_name": "Nickel-iron", "quantity": 50000.0},
                    {"item_id": 9000000000000004, "type_name": "D-Fuel", "quantity": 250.0},
                ]
            }
        if cmd == "take_from_container":
            taken.append(dict(args or {}))
            return {"ok": True}
        raise AssertionError(f"unexpected {cmd}")

    rc, rep = loot_wrecks.sweep_wrecks(
        call_fn=fake_call,
        character="Tester",
        types={"Miner Wrecks"},
        keep_tokens=["C-Salt", "D-Fuel", "Contaminated"],
        exclude_tokens=["Contaminated Neuron"],
    )

    assert rc == 0
    assert rep["status"] == "complete"
    assert taken == [
        {"ball_id": "201", "item_id": "9000000000000001"},
        {"ball_id": "201", "item_id": "9000000000000004"},
    ]
    assert "Contaminated Neuron" in rep["looted"][0]["skipped_items"]
    assert "Nickel-iron" in rep["looted"][0]["skipped_items"]


def test_thermal_and_fuel_abort_gates() -> None:
    def make_call(int_k: float, fuel: float):
        def _fn(cmd: str, args: dict[str, Any] | None = None) -> dict[str, Any]:
            if cmd == "get_ship_state":
                return {"position": [0.0, 0.0, 0.0]}
            if cmd == "list_ships":
                return {"ships": []}
            if cmd == "list_nearby":
                return {"objects": []}
            if cmd == "get_temperature":
                return {"external": 550.0, "internal": int_k, "state": "overheated"}
            if cmd == "get_vitals":
                return {"fuel": fuel}
            raise AssertionError(f"unexpected {cmd}")
        return _fn

    rc_t, rep_t = loot_wrecks.sweep_wrecks(
        call_fn=make_call(480.0, 1000.0), character="Tester", types={"Miner Wrecks"}, max_internal_k=460.0
    )
    assert rc_t == 1 and rep_t["status"] == "thermal_abort"

    rc_f, rep_f = loot_wrecks.sweep_wrecks(
        call_fn=make_call(100.0, 150.0), character="Tester", types={"Miner Wrecks"}, fuel_floor_kg=250.0
    )
    assert rc_f == 1 and rep_f["status"] == "fuel_abort"


def test_default_escape_places_program_before_subcommand(monkeypatch) -> None:
    captured: list[list[str]] = []

    class _DummyProc:
        returncode = 0
        stdout = '{"status": "arrived"}'
        stderr = ""

    def _fake_run(cmd, **_kwargs):
        captured.append(list(cmd))
        return _DummyProc()

    monkeypatch.setattr(loot_wrecks.subprocess, "run", _fake_run)
    res = loot_wrecks._default_escape("Tester", "ghost-reaper")
    assert res["ok"] is True
    assert len(captured) == 1
    cmd = captured[0]
    assert cmd.index("--program") < cmd.index("escape-hop")
    assert cmd[cmd.index("--program") + 1] == "ghost-reaper"
    assert cmd[cmd.index("--character") + 1] == "Tester"
