"""Unit tests for Loop 1 combat tracking & turret-hemisphere alignment in solo_combat.py."""

from __future__ import annotations

import sys
from pathlib import Path
from typing import Any

import pytest

REPO_ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(REPO_ROOT / ".agents" / "skills" / "solo-spawn" / "scripts"))
sys.path.insert(0, str(REPO_ROOT / ".agents" / "skills" / "pilot" / "scripts"))

import aoo  # noqa: E402
import solo_combat  # noqa: E402


class FakeClock:
    def __init__(self, start: float = 1000.0) -> None:
        self.now = start

    def monotonic(self) -> float:
        return self.now

    def sleep(self, seconds: float) -> None:
        self.now += max(0.01, float(seconds))


def test_turret_alignment_dot_all_facings() -> None:
    d = {"ahead": 0.8, "right": -0.5, "up": 0.3}
    assert aoo.turret_alignment_dot("y+", d) == pytest.approx(0.8)
    assert aoo.turret_alignment_dot("y-", d) == pytest.approx(-0.8)
    assert aoo.turret_alignment_dot("x+", d) == pytest.approx(-0.5)
    assert aoo.turret_alignment_dot("x-", d) == pytest.approx(0.5)
    assert aoo.turret_alignment_dot("up", d) == pytest.approx(0.3)
    assert aoo.turret_alignment_dot("down", d) == pytest.approx(-0.3)


def test_turret_alignment_input_broadside_and_nose() -> None:
    # Starboard broadside (x+) with target ahead (ahead > 0) turns nose left (yaw > 0) to bring x+ forward
    inp_x = aoo.turret_alignment_input("x+", {"ahead": 0.9, "right": 0.1, "up": 0.0})
    assert inp_x["yaw"] > 0.0
    assert inp_x["pitch"] == 0.0

    # Starboard broadside (x+) with target directly on port (right < -0.5) spins
    inp_x_opp = aoo.turret_alignment_input("x+", {"ahead": 0.0, "right": -0.95, "up": 0.0})
    assert inp_x_opp["yaw"] == 1.0

    # Nose turret (y+) with target to right turns nose right (yaw < 0)
    inp_y = aoo.turret_alignment_input("y+", {"ahead": 0.7, "right": 0.6, "up": 0.2})
    assert inp_y["yaw"] < 0.0
    assert inp_y["pitch"] < 0.0

    # Dorsal turret (up) pitches positive when target is ahead
    inp_up = aoo.turret_alignment_input("up", {"ahead": 0.8, "right": 0.0, "up": 0.1})
    assert inp_up["pitch"] > 0.0


def test_solo_combat_broadside_aligns_fires_zero_lead_and_clears(monkeypatch: pytest.MonkeyPatch) -> None:
    clock = FakeClock()
    monkeypatch.setattr(solo_combat.time, "monotonic", clock.monotonic)
    monkeypatch.setattr(solo_combat.time, "sleep", clock.sleep)

    target_id = "9223372036829044847"
    target_alive = True
    steered_x_plus = False
    fire_vectors: list[tuple[float, float, float]] = []
    aim_vectors: list[tuple[float, float, float]] = []
    dir_calls = 0

    def fake_c(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        nonlocal target_alive, steered_x_plus, dir_calls
        args = args or {}
        if cmd == "get_view":
            return {"view": "inflight"}
        if cmd in ("cast_abort", "set_flight_input", "stop", "stop_weapon"):
            if cmd == "set_flight_input" and float(args.get("yaw") or 0.0) > 0.0:
                steered_x_plus = True
            return {}
        if cmd == "list_modules":
            return {
                "modules": [
                    {
                        "module_id": 1001,
                        "type_name": "Cutting Laser",
                        "online": True,
                        "charge": {"type_id": 99294},
                        "placement": {"facing": "x+"},
                    }
                ]
            }
        if cmd == "list_ships":
            if target_alive:
                return {"ships": [{"ball_id": target_id, "type_name": "Quarrier", "npc": True, "distance": 2000.0}]}
            return {"ships": []}
        if cmd == "get_direction":
            dir_calls += 1
            if not target_alive:
                raise aoo.GameError("unknown_object")
            if not steered_x_plus:
                # Target starts ahead (right=0.0 -> x+ turret blocked until steered)
                return {"distance": 2000.0, "direction": [0.6, 0.8, 0.0], "ahead": 1.0, "right": 0.0, "up": 0.0}
            return {"distance": 2000.0, "direction": [0.6, 0.8, 0.0], "ahead": 0.0, "right": 0.95, "up": 0.0}
        if cmd == "fire_weapon":
            fire_vectors.append((args["x"], args["y"], args["z"]))
            return {}
        if cmd == "aim_weapon":
            aim_vectors.append((args["x"], args["y"], args["z"]))
            if len(aim_vectors) >= 3:
                target_alive = False
            return {}
        if cmd == "get_beam_state":
            return {"firing": True, "hitting": True, "last_damage_at": clock.now, "heat": {"overheated": False, "level": 0.2}}
        if cmd == "get_vitals":
            return {"capacitor": 200.0, "hull_damage": 50.0, "hull_hp": 2100.0}
        if cmd == "get_temperature":
            return {"external": 470.0, "internal": 350.0, "overheat_at": 500.0, "state": "nominal"}
        return {}

    monkeypatch.setattr(solo_combat, "_c", fake_c)

    code, res = solo_combat.solo_combat(
        character="Tester",
        allow_cutting_laser=True,
        max_seconds=30.0,
    )
    assert code == 0
    assert res["status"] == "cleared"
    assert res["kills_count"] == 1
    assert res["weapon_facing"] == "x+"
    assert steered_x_plus is True
    # Zero-lead aiming sends exact get_direction vector without angular overshoot
    assert fire_vectors == [(0.6, 0.8, 0.0)]
    assert all(v == (0.6, 0.8, 0.0) for v in aim_vectors)
