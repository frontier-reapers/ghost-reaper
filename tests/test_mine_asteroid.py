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
