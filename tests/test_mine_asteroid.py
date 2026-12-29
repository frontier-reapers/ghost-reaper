"""Unit tests for Shell hazard guards in mine_asteroid.py."""

from __future__ import annotations

import importlib.util
from pathlib import Path
from unittest import mock


SCRIPT_PATH = (
    Path(__file__).resolve().parent.parent
    / ".agents"
    / "skills"
    / "mining"
    / "scripts"
    / "mine_asteroid.py"
)
SPEC = importlib.util.spec_from_file_location("mine_asteroid", SCRIPT_PATH)
assert SPEC and SPEC.loader
mine_asteroid = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(mine_asteroid)


def _shell_payload(
    *,
    vitality: int = 90,
    drift: dict | None = None,
    feral: dict | None = None,
    heat: dict | None = None,
) -> dict:
    return {
        "vitality": vitality,
        "effects": [
            drift
            or {
                "key": "temporal_drift",
                "armed": False,
                "triggered": False,
                "immune": False,
                "grace": 0.0,
            },
            feral
            or {
                "key": "feralization",
                "armed": False,
                "triggered": False,
                "immune": False,
                "grace": 0.0,
            },
            heat
            or {
                "key": "heat",
                "armed": False,
                "triggered": False,
                "immune": False,
                "grace": 0.0,
            },
        ],
    }


def test_nominal_shell_returns_none() -> None:
    with mock.patch.object(mine_asteroid, "_c", return_value=_shell_payload(vitality=100)):
        assert mine_asteroid._has_shell_hazard(character="Pilot01", program="ghost-reaper") is None


def test_temporal_drift_armed_aborts() -> None:
    payload = _shell_payload(
        vitality=82,
        drift={
            "key": "temporal_drift",
            "armed": True,
            "triggered": False,
            "immune": False,
            "grace": 0.25,
        },
    )
    with mock.patch.object(mine_asteroid, "_c", return_value=payload):
        reason = mine_asteroid._has_shell_hazard(character="Pilot01", program="ghost-reaper")
    assert reason is not None
    assert reason.startswith("shell_strain:")
    assert "grace=0.25" in reason
    assert "vitality=82" in reason


def test_temporal_drift_immune_does_not_abort() -> None:
    payload = _shell_payload(
        vitality=98,
        drift={
            "key": "temporal_drift",
            "armed": True,
            "triggered": False,
            "immune": True,
            "grace": 0.9,
        },
    )
    with mock.patch.object(mine_asteroid, "_c", return_value=payload):
        assert mine_asteroid._has_shell_hazard(character="Pilot01", program="ghost-reaper") is None


def test_temporal_drift_allow_strain_does_not_abort() -> None:
    payload = _shell_payload(
        vitality=80,
        drift={
            "key": "temporal_drift",
            "armed": True,
            "triggered": True,
            "immune": False,
            "grace": 1.0,
        },
    )
    with mock.patch.object(mine_asteroid, "_c", return_value=payload):
        assert (
            mine_asteroid._has_shell_hazard(
                character="Pilot01",
                program="ghost-reaper",
                allow_strain=True,
            )
            is None
        )


def test_feralization_armed_aborts() -> None:
    payload = _shell_payload(
        vitality=95,
        feral={
            "key": "feralization",
            "armed": True,
            "triggered": False,
            "immune": False,
            "grace": 0.05,
        },
    )
    with mock.patch.object(mine_asteroid, "_c", return_value=payload):
        reason = mine_asteroid._has_shell_hazard(character="Pilot01", program="ghost-reaper")
    assert reason is not None
    assert reason.startswith("shell_corruption:")


def test_heat_grace_aborts_at_threshold() -> None:
    payload = _shell_payload(
        vitality=91,
        heat={
            "key": "heat",
            "armed": True,
            "triggered": False,
            "immune": False,
            "grace": 0.55,
        },
    )
    with mock.patch.object(mine_asteroid, "_c", return_value=payload):
        reason = mine_asteroid._has_shell_hazard(character="Pilot01", program="ghost-reaper")
    assert reason is not None
    assert reason.startswith("shell_heat:")


def test_shell_status_game_error_is_ignored() -> None:
    with mock.patch.object(mine_asteroid, "_c", side_effect=mine_asteroid.GameError("unsupported")):
        assert mine_asteroid._has_shell_hazard(character="Pilot01", program="ghost-reaper") is None


def test_ensure_lens_loaded_falls_back_to_m_lens_rack() -> None:
    calls: list[tuple[str, dict]] = []

    def fake_c(cmd: str, args: dict | None = None, **_: object) -> dict:
        calls.append((cmd, args or {}))
        if cmd == "list_cargo":
            return {"items": [{"type_id": 95639, "type_name": "M-Lens", "quantity": 2}]}
        if cmd == "load_charge" and (args or {}).get("module_id") == 101:
            raise mine_asteroid.GameError("CreationError_ChargeFedByRack")
        if cmd == "list_modules":
            return {
                "modules": [
                    {"module_id": 101, "type_name": "Cutting Laser"},
                    {"module_id": 202, "type_name": "M-Lens Rack"},
                ]
            }
        if cmd == "load_charge" and (args or {}).get("module_id") == 202:
            return {"loaded": True}
        raise AssertionError(f"Unexpected call: {cmd} {args}")

    with mock.patch.object(mine_asteroid, "_c", side_effect=fake_c):
        mine_asteroid._ensure_lens_loaded(
            {"module_id": 101, "type_name": "Cutting Laser", "charge": None},
            character="Pilot01",
            program="ghost-reaper",
        )

    assert ("load_charge", {"module_id": 101, "type_id": 95639}) in calls
    assert ("load_charge", {"module_id": 202, "type_id": 95639}) in calls


def _base_loop_mocks(fake_c):
    return (
        mock.patch.object(mine_asteroid, "_c", side_effect=fake_c),
        mock.patch.object(mine_asteroid, "_ensure_inflight_and_settle"),
        mock.patch.object(mine_asteroid, "_position_standoff"),
        mock.patch.object(mine_asteroid, "_scoop_nearby_drops", return_value=0),
        mock.patch.object(mine_asteroid.time, "sleep"),
    )


def test_mine_loop_retries_transient_no_charges() -> None:
    start_attempts = 0
    cargo_qty = 0.0

    def fake_c(cmd: str, args: dict | None = None, **_: object) -> dict:
        nonlocal start_attempts, cargo_qty
        if cmd == "list_modules":
            return {"modules": [{"module_id": 101, "type_name": "Cutting Laser", "online": True, "charge": {"type_id": 95639}}]}
        if cmd == "list_cargo":
            return {"items": [{"type_id": 1, "type_name": "Fieldstone", "quantity": cargo_qty}]}
        if cmd == "get_shell_status":
            return _shell_payload(vitality=100)
        if cmd == "get_temperature":
            return {"external": 50.0, "internal": 60.0, "overheat_at": 500.0, "state": "nominal"}
        if cmd == "get_vitals":
            return {"capacitor": 200.0, "fuel": 5000.0, "fuel_capacity": 18000.0, "cargo_used": 10.0, "cargo_capacity": 100.0}
        if cmd == "start_mining":
            start_attempts += 1
            if start_attempts <= 2:
                raise mine_asteroid.GameError("NoCharges")
            return {"ok": True}
        if cmd == "get_beam_state":
            cargo_qty = 10.0
            return {"firing": True, "hitting": True, "heat": {"overheated": False}, "failures": [], "last_seq": 1}
        if cmd in ("stop_mining", "set_flight_input", "stop"):
            return {"ok": True}
        if cmd == "list_ships":
            return {"ships": []}
        raise AssertionError(f"Unexpected call: {cmd} {args}")

    m1, m2, m3, m4, m5 = _base_loop_mocks(fake_c)
    with m1, m2, m3, m4, m5:
        res = mine_asteroid.mine_loop(
            character="Pilot01",
            program="ghost-reaper",
            target_ball_id="999",
            target_ore="Fieldstone",
            target_qty=5.0,
            max_seconds=30,
            standoff_m=650.0,
            cap_floor_gj=75.0,
            cap_resume_gj=130.0,
        )

    assert start_attempts == 3
    assert res["abort_reason"] is None
    assert res["gained_qty"] == 10.0


def test_mine_loop_handles_toohot_on_start_and_beam_failure() -> None:
    clock = [1000.0]
    start_attempts = 0
    stop_calls = 0
    cargo_qty = 0.0

    def fake_time() -> float:
        return clock[0]

    def fake_sleep(dt: float) -> None:
        clock[0] += dt

    def fake_c(cmd: str, args: dict | None = None, **_: object) -> dict:
        nonlocal start_attempts, stop_calls, cargo_qty
        if cmd == "list_modules":
            return {"modules": [{"module_id": 101, "type_name": "Cutting Laser", "online": True, "charge": {"type_id": 95639}}]}
        if cmd == "list_cargo":
            return {"items": [{"type_id": 1, "type_name": "Fieldstone", "quantity": cargo_qty}]}
        if cmd == "get_shell_status":
            return _shell_payload(vitality=100)
        if cmd == "get_temperature":
            return {"external": 50.0, "internal": 60.0, "overheat_at": 500.0, "state": "nominal"}
        if cmd == "get_vitals":
            return {"capacitor": 200.0, "fuel": 5000.0, "fuel_capacity": 18000.0, "cargo_used": 10.0, "cargo_capacity": 100.0}
        if cmd == "start_mining":
            start_attempts += 1
            if start_attempts == 1:
                raise mine_asteroid.GameError("TooHot")
            return {"ok": True}
        if cmd == "get_beam_state":
            if start_attempts == 2:
                return {
                    "firing": True,
                    "hitting": True,
                    "heat": {"overheated": False},
                    "failures": [{"seq": 1, "at": clock[0], "reason": "TooHot"}],
                    "last_seq": 1,
                }
            cargo_qty = 5.0
            return {"firing": True, "hitting": True, "heat": {"overheated": False}, "failures": [], "last_seq": 2}
        if cmd == "stop_mining":
            stop_calls += 1
            return {"ok": True}
        if cmd in ("set_flight_input", "stop"):
            return {"ok": True}
        if cmd == "list_ships":
            return {"ships": []}
        raise AssertionError(f"Unexpected call: {cmd} {args}")

    m1, m2, m3, m4, _ = _base_loop_mocks(fake_c)
    with m1, m2, m3, m4, mock.patch.object(mine_asteroid.time, "time", side_effect=fake_time), mock.patch.object(mine_asteroid.time, "sleep", side_effect=fake_sleep):
        res = mine_asteroid.mine_loop(
            character="Pilot01",
            program="ghost-reaper",
            target_ball_id="999",
            target_ore="Fieldstone",
            target_qty=5.0,
            max_seconds=120,
            standoff_m=650.0,
            cap_floor_gj=75.0,
            cap_resume_gj=130.0,
        )

    assert start_attempts == 3
    assert stop_calls >= 3  # start TooHot + failure TooHot + finally
    assert res["abort_reason"] is None
    assert res["gained_qty"] == 5.0


def test_mine_loop_dry_spot_auto_sweeps_aim() -> None:
    clock = [1000.0]
    aim_calls: list[dict] = []
    cargo_qty = 0.0

    def fake_time() -> float:
        return clock[0]

    def fake_sleep(dt: float) -> None:
        clock[0] += dt

    def fake_c(cmd: str, args: dict | None = None, **_: object) -> dict:
        nonlocal cargo_qty
        if cmd == "list_modules":
            return {"modules": [{"module_id": 101, "type_name": "Cutting Laser", "online": True, "charge": {"type_id": 95639}}]}
        if cmd == "list_cargo":
            return {"items": [{"type_id": 1, "type_name": "Fieldstone", "quantity": cargo_qty}]}
        if cmd == "get_shell_status":
            return _shell_payload(vitality=100)
        if cmd == "get_temperature":
            return {"external": 50.0, "internal": 60.0, "overheat_at": 500.0, "state": "nominal"}
        if cmd == "get_vitals":
            return {"capacitor": 200.0, "fuel": 5000.0, "fuel_capacity": 18000.0, "cargo_used": 10.0, "cargo_capacity": 100.0}
        if cmd == "start_mining":
            return {"ok": True}
        if cmd == "get_beam_state":
            return {"firing": True, "hitting": True, "heat": {"overheated": False}, "failures": [], "last_seq": 1}
        if cmd == "aim_mining":
            aim_calls.append(args or {})
            cargo_qty = 5.0
            return {"ok": True}
        if cmd in ("stop_mining", "set_flight_input", "stop"):
            return {"ok": True}
        if cmd == "list_ships":
            return {"ships": []}
        raise AssertionError(f"Unexpected call: {cmd} {args}")

    m1, m2, m3, m4, _ = _base_loop_mocks(fake_c)
    with m1, m2, m3, m4, mock.patch.object(mine_asteroid.time, "time", side_effect=fake_time), mock.patch.object(mine_asteroid.time, "sleep", side_effect=fake_sleep):
        res = mine_asteroid.mine_loop(
            character="Pilot01",
            program="ghost-reaper",
            target_ball_id="999",
            target_ore="Fieldstone",
            target_qty=5.0,
            max_seconds=90,
            standoff_m=650.0,
            cap_floor_gj=75.0,
            cap_resume_gj=130.0,
            idle_expected_s=30.0,
            dry_sweep_s=10.0,
        )

    assert len(aim_calls) == 1
    expected_x, expected_y, expected_z = mine_asteroid.AIM_OFFSETS[1]
    assert aim_calls[0] == {"module_id": 101, "x": expected_x, "y": expected_y, "z": expected_z}
    assert res["abort_reason"] is None
    assert res["gained_qty"] == 5.0


def test_has_hostile_threat_aborts_on_unknown_player_and_ignores_own_or_friendly() -> None:
    safe_ships = {
        "ships": [
            {"ball_id": "1", "npc": False, "owner_name": "Pilot01", "speed": 0.0, "distance": 1500.0},
            {"ball_id": "2", "npc": False, "iff": "friendly", "pilot_name": "Ally", "distance": 8000.0},
            {"ball_id": "3", "npc": False, "owner_id": 0, "pilot_name": None, "iff": None, "distance": 12000.0},
        ]
    }
    with mock.patch.object(mine_asteroid, "_c", return_value=safe_ships):
        assert mine_asteroid._has_hostile_threat(character="Pilot01", program="ghost-reaper") is None

    close_player = {
        "ships": [
            {"ball_id": "77", "npc": False, "owner_id": 0, "pilot_name": "Raider", "type_name": "Assembly", "distance": 55_000.0},
        ]
    }
    with mock.patch.object(mine_asteroid, "_c", return_value=close_player):
        reason = mine_asteroid._has_hostile_threat(character="Pilot01", program="ghost-reaper")
    assert reason is not None
    assert "Raider" in reason

    tracker = mine_asteroid.PlayerApproachTracker()
    far_1 = {"ships": [{"ball_id": "88", "npc": False, "owner_id": 0, "pilot_name": "Creeper", "type_name": "Assembly", "distance": 210_000.0}]}
    far_2 = {"ships": [{"ball_id": "88", "npc": False, "owner_id": 0, "pilot_name": "Creeper", "type_name": "Assembly", "distance": 185_000.0}]}
    with mock.patch.object(mine_asteroid, "_c", return_value=far_1), mock.patch.object(mine_asteroid.time, "monotonic", return_value=10.0):
        assert mine_asteroid._has_hostile_threat(character="Pilot01", program="ghost-reaper", tracker=tracker) is None
    with mock.patch.object(mine_asteroid, "_c", return_value=far_2), mock.patch.object(mine_asteroid.time, "monotonic", return_value=20.0):
        reason2 = mine_asteroid._has_hostile_threat(character="Pilot01", program="ghost-reaper", tracker=tracker)
    assert reason2 is not None
    assert "Creeper" in reason2
    assert "closing" in reason2


def test_c_uses_active_ghost_session_when_present() -> None:
    fake_session = mock.Mock()
    fake_session.call.return_value = {"ok": True}
    with mock.patch.object(mine_asteroid, "_ACTIVE_SESSION", fake_session):
        res = mine_asteroid._c("list_ships", {"distance": 1000}, character="Pilot01", program="ghost-reaper")
    assert res == {"ok": True}
    fake_session.call.assert_called_once_with("list_ships", {"distance": 1000}, character="Pilot01", timeout=20.0)
