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

    target_id = "9223372036800000001"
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


def test_solo_combat_chains_kills_on_mcp_gone_or_destroyed_error(monkeypatch):
    """MCP's human-readable 'No object ... (gone, or destroyed)' must advance to the next target cleanly."""
    import solo_combat

    class DummySession:
        def __init__(self, **_kwargs):
            self.transport = "mcp_reuse"

        def __enter__(self):
            return self

        def __exit__(self, *_exc):
            return None

    monkeypatch.setattr(solo_combat, "GhostSession", DummySession)
    monkeypatch.setattr(solo_combat.time, "sleep", lambda _s: None)

    alive = {"901", "902"}
    aim_calls = {"901": 0, "902": 0}
    cur_target = {"id": "901"}

    def fake_c(command, args=None, **_kwargs):
        if command == "get_view":
            return {"view": "inflight"}
        if command == "list_modules":
            return {
                "ship_powered": True,
                "modules": [
                    {
                        "module_id": 1001,
                        "type_name": "Cutting Laser",
                        "online": True,
                        "charge": {"quantity": 1},
                        "placement": {"facing": "x+", "section_id": 1},
                    }
                ],
            }
        if command == "get_vitals":
            return {"capacitor": 250.0, "capacitor_capacity": 260.0, "hull_damage": 0.0, "hull_hp": 2100.0}
        if command == "get_temperature":
            return {"external": 490.0, "internal": 300.0, "overheat_at": 500.0, "state": "nominal"}
        if command == "list_cargo":
            return {"items": []}
        if command == "get_ship_state":
            return {"position": [0.0, 0.0, 0.0], "speed": 0.0}
        if command == "list_ships":
            return {
                "ships": [
                    {
                        "ball_id": bid,
                        "npc": True,
                        "type_name": "Quarrier",
                        "distance": 1200.0,
                        "targeting_me": True,
                        "attacking_me": True,
                    }
                    for bid in sorted(alive)
                ]
            }
        if command == "get_direction":
            bid = str((args or {}).get("ball_id"))
            cur_target["id"] = bid
            if bid not in alive:
                raise solo_combat.GameError(
                    f"No object {bid} near your ship (gone, or destroyed): use a ball_id from list_nearby"
                )
            return {"distance": 1200.0, "direction": [0.0, 1.0, 0.0], "ahead": 0.0, "right": 1.0, "up": 0.0}
        if command == "fire_weapon":
            return {"firing": True}
        if command == "aim_weapon":
            tid = cur_target["id"]
            aim_calls[tid] += 1
            if aim_calls[tid] >= 2:
                alive.discard(tid)
            return {"ok": True}
        if command == "get_beam_state":
            return {"firing": True, "hitting": True, "hit_ball_id": cur_target["id"], "heat": 0.1}
        if command == "show_info":
            return {"attributes": [{"name": "Range", "raw": 11710.0, "value": "11,710 m"}]}
        if command == "get_shell_status":
            return {"effects": []}
        if command in ("open_view", "cast_abort", "stop_mining", "set_flight_input", "stop", "stop_weapon"):
            return {"ok": True}
        raise AssertionError(f"Unexpected command: {command}")

    monkeypatch.setattr(solo_combat, "_c", fake_c)

    code, res = solo_combat.solo_combat(
        character="Tester",
        allow_cutting_laser=True,
        max_seconds=30.0,
    )
    assert code == 0
    assert res["status"] == "cleared"
    assert res["kills_count"] == 2
    assert [k["ball_id"] for k in res["kills"]] == ["901", "902"]


def test_weapon_range_m_parses_show_info_and_falls_back(monkeypatch: pytest.MonkeyPatch) -> None:
    def fake_raw(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        return {"attributes": [{"name": "Range", "raw": 11710.0, "value": "11,710 m"}]}

    monkeypatch.setattr(solo_combat, "_c", fake_raw)
    assert solo_combat._weapon_range_m(1001, is_cutting_laser=True, character=None, program=None, server=None, cli=None, session=None) == pytest.approx(11410.0)

    def fake_err(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        raise aoo.GameError("not_found")

    monkeypatch.setattr(solo_combat, "_c", fake_err)
    assert solo_combat._weapon_range_m(1001, is_cutting_laser=True, character=None, program=None, server=None, cli=None, session=None) == pytest.approx(11000.0)
    assert solo_combat._weapon_range_m(1002, is_cutting_laser=False, character=None, program=None, server=None, cli=None, session=None) == pytest.approx(24500.0)


def test_solo_combat_uses_thermal_salve_at_470k_and_gates_initial_tdot(monkeypatch: pytest.MonkeyPatch) -> None:
    clock = FakeClock()
    monkeypatch.setattr(solo_combat.time, "monotonic", clock.monotonic)
    monkeypatch.setattr(solo_combat.time, "sleep", clock.sleep)

    target_id = "9223372036800000002"
    alive = True
    salve_used = False
    dots_seen: list[float] = []
    fired_at_dot: list[float] = []
    step = {"n": 0}

    def fake_c(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        nonlocal alive, salve_used
        args = args or {}
        if cmd == "get_view":
            return {"view": "inflight"}
        if cmd == "get_ship_state":
            return {"ship_item_id": "1", "speed": 0.0}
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
        if cmd == "show_info":
            return {"attributes": [{"name": "Range", "raw": 11710.0, "value": "11,710 m"}]}
        if cmd == "list_ships":
            if alive:
                return {"ships": [{"ball_id": target_id, "type_name": "Caird", "npc": True, "distance": 10200.0, "attacking_me": True}]}
            return {"ships": []}
        if cmd == "get_temperature":
            return {"external": 480.0, "internal": 472.0, "overheat_at": 500.0, "state": "nominal"}
        if cmd == "get_shell_status":
            return {"effects": [{"name": "Heat", "immune": salve_used}]}
        if cmd == "list_cargo":
            return {"items": [{"item_id": 555, "type_id": 95340, "type_name": "Thermal Salve"}]}
        if cmd == "use_item":
            assert args.get("item_id") == 555
            salve_used = True
            return {"used": True}
        if cmd == "get_vitals":
            return {"capacitor": 240.0, "hull_damage": 100.0, "hull_hp": 2100.0}
        if cmd == "get_direction":
            if not alive:
                raise aoo.GameError("unknown_object")
            step["n"] += 1
            # Start misaligned (right=0.45 < 0.65 gate), then align (right=0.80 >= 0.65)
            right = 0.45 if step["n"] <= 3 else 0.80
            dots_seen.append(right)
            return {"distance": 10200.0, "direction": [0.0, 1.0, 0.0], "ahead": 0.2, "right": right, "up": 0.0}
        if cmd == "fire_weapon":
            fired_at_dot.append(dots_seen[-1])
            return {}
        if cmd == "aim_weapon":
            if len(fired_at_dot) >= 1 and salve_used:
                alive = False
            return {}
        if cmd == "get_beam_state":
            return {"firing": True, "hitting": True, "last_damage_at": clock.now, "heat": {"overheated": False, "level": 0.1}}
        return {}

    monkeypatch.setattr(solo_combat, "_c", fake_c)

    code, res = solo_combat.solo_combat(
        character="Tester",
        allow_cutting_laser=True,
        engage_distance_m=10300.0,
        use_thermal_salve=True,
        heat_abort_k=470.0,
        max_seconds=30.0,
    )
    assert code == 0
    assert res["status"] == "cleared"
    assert res["salves_used"] == 1
    assert res["fire_max_dist_m"] == pytest.approx(11410.0)
    assert fired_at_dot and all(d >= 0.65 for d in fired_at_dot)


def test_defend_run_evade_releases_active_leap_and_retries_on_leap_engaged(monkeypatch: pytest.MonkeyPatch) -> None:
    """defend._run_evade must disengage active Leap before calling set_flight_input/fly_to."""
    sys.path.insert(0, str(REPO_ROOT / ".agents" / "skills" / "combat" / "scripts"))
    import defend  # noqa: E402

    clock = FakeClock()
    monkeypatch.setattr(defend.time, "monotonic", clock.monotonic)
    monkeypatch.setattr(defend.time, "sleep", clock.sleep)

    # Case 1: mods reports Leap active=True -> deactivate_module called before set_flight_input/fly_to
    calls: list[str] = []
    leap_active = True

    def fake_c1(cmd: str, args: dict[str, Any] | None = None, **_kw: Any) -> dict[str, Any]:
        nonlocal leap_active
        calls.append(cmd)
        if cmd == "list_modules":
            return {"ship_powered": True, "modules": [{"module_id": 9001, "type_name": "Leap", "online": True, "active": leap_active}]}
        if cmd == "deactivate_module":
            assert (args or {}).get("module_id") == 9001
            leap_active = False
            return {"active": False}
        if cmd == "get_ship_state":
            return {"position": [0.0, 0.0, 0.0]}
        if cmd == "get_direction":
            return {"direction": [1.0, 0.0, 0.0], "ahead": -1.0, "angle_off_nose": 180.0}
        if cmd in ("set_flight_input", "fly_to"):
            assert leap_active is False, f"{cmd} called while Leap still active"
            return {}
        if cmd == "get_vitals":
            return {"capacitor": 200.0}
        if cmd == "look_around":
            return {"looks": []}
        if cmd == "list_ships":
            return {"ships": []}
        return {}

    monkeypatch.setattr(defend, "_c", fake_c1)
    res1 = defend._run_evade(
        character="Pilot01",
        program="ghost-reaper",
        cli=None,
        leap_id=9001,
        ships=[{"ball_id": "777", "type_name": "Caird", "attacking_me": True, "distance": 13000.0}],
        max_seconds=5.0,
        mods={"ship_powered": True, "modules": [{"module_id": 9001, "type_name": "Leap", "online": True, "active": True}]},
    )
    assert res1["outcome"] == "escaped"
    assert "released active Leap before evade" in res1["notes"]
    assert calls.index("deactivate_module") < calls.index("set_flight_input")

    # Case 2: stale mods had active=False, but game raises "The Leap is engaged" on set_flight_input -> releases & retries
    leap_active2 = True
    flight_attempts = 0
    fly_to_calls = 0

    def fake_c2(cmd: str, args: dict[str, Any] | None = None, **_kw: Any) -> dict[str, Any]:
        nonlocal leap_active2, flight_attempts, fly_to_calls
        if cmd == "list_modules":
            return {"ship_powered": True, "modules": [{"module_id": 9001, "type_name": "Leap", "online": True, "active": leap_active2}]}
        if cmd == "deactivate_module":
            leap_active2 = False
            return {"active": False}
        if cmd == "get_ship_state":
            return {"position": [0.0, 0.0, 0.0]}
        if cmd == "get_direction":
            return {"direction": [1.0, 0.0, 0.0], "ahead": -1.0, "angle_off_nose": 180.0}
        if cmd == "set_flight_input":
            flight_attempts += 1
            if leap_active2:
                raise aoo.GameError("The Leap is engaged: release it with stop or deactivate_module")
            return {}
        if cmd == "fly_to":
            fly_to_calls += 1
            assert leap_active2 is False
            return {}
        if cmd == "list_ships":
            return {"ships": []}
        return {}

    monkeypatch.setattr(defend, "_c", fake_c2)
    res2 = defend._run_evade(
        character="Pilot01",
        program="ghost-reaper",
        cli=None,
        leap_id=9001,
        ships=[{"ball_id": "777", "type_name": "Caird", "attacking_me": True, "distance": 13000.0}],
        max_seconds=5.0,
        mods={"ship_powered": True, "modules": [{"module_id": 9001, "type_name": "Leap", "online": True, "active": False}]},
    )
    assert res2["outcome"] == "escaped"
    assert flight_attempts == 3  # initial failure + retry + finally cleanup
    assert fly_to_calls == 1
    assert "released active Leap before evade" in res2["notes"]
