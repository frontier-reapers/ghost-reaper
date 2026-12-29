"""Unit tests for Leap and Leap Booster pre-flight checks in leap_to.py."""

from __future__ import annotations

import json
import sys
from pathlib import Path
from typing import Any

import pytest

REPO_ROOT = Path(__file__).resolve().parent.parent
PILOT_SCRIPTS = REPO_ROOT / ".agents" / "skills" / "pilot" / "scripts"
sys.path.insert(0, str(PILOT_SCRIPTS))

import leap_to  # noqa: E402


def _solo_spawn_modules() -> list[dict[str, Any]]:
    return [
        {"module_id": 1001, "type_name": "Propulsion Engine R10", "online": True},
        {"module_id": 1002, "type_name": "Leap", "online": True},
    ]


def test_check_leap_readiness_missing_boosters_solo_spawn(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(leap_to, "_c", lambda cmd, args=None, **kw: {"modules": _solo_spawn_modules()})
    leap_id, err = leap_to._check_leap_readiness(character="Tester", program="ghost-reaper")
    assert leap_id is None
    assert err is not None and err.startswith("missing_leap_boosters:")


def test_check_leap_readiness_offline_boosters(monkeypatch: pytest.MonkeyPatch) -> None:
    mods = _solo_spawn_modules() + [
        {"module_id": 2001, "type_name": "Leap Booster", "online": False, "placement": {"facing": "x-"}},
        {"module_id": 2002, "type_name": "Leap Booster", "online": False, "placement": {"facing": "y-"}},
    ]
    monkeypatch.setattr(leap_to, "_c", lambda cmd, args=None, **kw: {"modules": mods})
    leap_id, err = leap_to._check_leap_readiness(character="Tester", program="ghost-reaper")
    assert leap_id is None
    assert err is not None and err.startswith("leap_boosters_offline:")
    assert "facing=x-" in err


def test_check_leap_readiness_missing_or_offline_leap(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(leap_to, "_c", lambda cmd, args=None, **kw: {"modules": []})
    leap_id, err = leap_to._check_leap_readiness(character="Tester", program="ghost-reaper")
    assert leap_id is None
    assert err is not None and err.startswith("no_leap_module:")

    monkeypatch.setattr(
        leap_to,
        "_c",
        lambda cmd, args=None, **kw: {"modules": [{"module_id": 1002, "type_name": "Leap", "online": False}]},
    )
    leap_id, err = leap_to._check_leap_readiness(character="Tester", program="ghost-reaper")
    assert leap_id is None
    assert err is not None and err.startswith("leap_offline:")


def test_check_leap_readiness_ready(monkeypatch: pytest.MonkeyPatch) -> None:
    mods = _solo_spawn_modules() + [
        {"module_id": 2001, "type_name": "Leap Booster", "online": True, "placement": {"facing": "y-"}},
        {"module_id": 2002, "type_name": "Leap Booster", "online": True, "placement": {"facing": "y-"}},
    ]
    monkeypatch.setattr(leap_to, "_c", lambda cmd, args=None, **kw: {"modules": mods})
    leap_id, err = leap_to._check_leap_readiness(character="Tester", program="ghost-reaper")
    assert leap_id == 1002
    assert err is None


def test_leap_to_aborts_preflight_without_moving_when_boosters_missing(monkeypatch: pytest.MonkeyPatch) -> None:
    calls: list[str] = []

    def fake_c(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        calls.append(cmd)
        if cmd == "get_view":
            return {"view": "inflight"}
        if cmd == "get_direction":
            return {"distance": 48000.0, "angle_off_nose": 5.0}
        if cmd == "list_modules":
            return {"modules": _solo_spawn_modules()}
        if cmd == "get_vitals":
            return {"fuel": 1950.0, "fuel_capacity": 1997.8}
        return {}

    monkeypatch.setattr(leap_to, "_c", fake_c)

    res = leap_to.leap_to(
        character="Tester",
        program="ghost-reaper",
        ball_id="9223372036800000001",
        xyz=None,
        stop_distance=5000.0,
        final_distance=250.0,
        max_seconds=180,
        cap_floor_gj=65.0,
        cap_resume_gj=150.0,
    )

    assert res["leaps_used"] == 0
    assert str(res["abort_reason"]).startswith("missing_leap_boosters:")
    assert "fly_to" not in calls
    assert "activate_module" not in calls
    assert "stop" not in calls


def test_leap_to_short_distance_allows_final_fly_to_without_boosters(monkeypatch: pytest.MonkeyPatch) -> None:
    calls: list[str] = []
    dist = 2000.0

    def fake_c(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        nonlocal dist
        calls.append(cmd)
        if cmd == "get_view":
            return {"view": "inflight"}
        if cmd == "get_direction":
            return {"distance": dist, "angle_off_nose": 0.0}
        if cmd == "list_modules":
            return {"modules": _solo_spawn_modules()}
        if cmd == "get_ship_state":
            return {"speed": 0.0}
        if cmd == "fly_to":
            dist = 500.0
            return {"issued": True}
        if cmd == "get_flight_input":
            return {"guided": {"flight": None, "last_end": "arrived"}}
        if cmd == "get_vitals":
            return {"fuel": 1950.0, "fuel_capacity": 1997.8}
        return {}

    monkeypatch.setattr(leap_to, "_c", fake_c)

    res = leap_to.leap_to(
        character="Tester",
        program="ghost-reaper",
        ball_id="9223372036800000002",
        xyz=None,
        stop_distance=5000.0,
        final_distance=500.0,
        max_seconds=60,
        cap_floor_gj=65.0,
        cap_resume_gj=150.0,
    )

    assert res["abort_reason"] is None
    assert res["leaps_used"] == 0
    assert res["final_distance_m"] == 500.0
    assert "fly_to" in calls
    assert "activate_module" not in calls


def test_main_returns_exit_code_2_on_preflight_failure(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    monkeypatch.setattr(
        leap_to,
        "leap_to",
        lambda **kw: {
            "target_ball_id": "9223372036800000001",
            "target_xyz": None,
            "leaps_used": 0,
            "final_distance_m": 48000.0,
            "fuel": 1950.0,
            "fuel_pct": 97.6,
            "abort_reason": "missing_leap_boosters: Leap is online but 0 Leap Boosters are fitted",
        },
    )
    monkeypatch.setattr(sys, "argv", ["leap_to.py", "--ball-id", "9223372036800000001"])

    rc = leap_to.main()
    captured = capsys.readouterr()
    payload = json.loads(captured.out)

    assert rc == 2
    assert payload["abort_reason"].startswith("missing_leap_boosters:")


def test_leap_to_sets_timeout_abort_reason_when_deadline_expires(monkeypatch: pytest.MonkeyPatch) -> None:
    now = {"t": 1000.0}

    def fake_time() -> float:
        return now["t"]

    def fake_sleep(secs: float) -> None:
        now["t"] += max(0.5, float(secs))

    monkeypatch.setattr(leap_to.time, "time", fake_time)
    monkeypatch.setattr(leap_to.time, "sleep", fake_sleep)

    def fake_c(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        if cmd == "get_view":
            return {"view": "inflight"}
        if cmd == "get_direction":
            return {"distance": 559886.9, "angle_off_nose": 0.0}
        if cmd == "list_modules":
            return {
                "ship_powered": True,
                "modules": [
                    {"module_id": 10, "type_name": "Leap", "online": True, "active": False},
                    {"module_id": 11, "type_name": "Leap Booster", "online": True, "active": False},
                ],
            }
        if cmd == "get_ship_state":
            return {"speed": 0.0, "max_speed": 77.7}
        if cmd == "list_ships":
            return {"ships": []}
        if cmd == "get_temperature":
            return {"external": 150.0, "internal": 200.0, "overheat_at": 500.0, "state": "nominal"}
        if cmd == "get_vitals":
            return {"capacitor": 90.0, "fuel": 478.2, "fuel_capacity": 499.5}
        if cmd == "get_flight_input":
            return {"guided": {"flight": True}}
        return {}

    monkeypatch.setattr(leap_to, "_c", fake_c)

    res = leap_to.leap_to(
        character="Pilot01",
        program="ghost-reaper",
        ball_id="9223372036800000003",
        xyz=None,
        stop_distance=5000.0,
        final_distance=1000.0,
        max_seconds=3,
        cap_floor_gj=75.0,
        cap_resume_gj=105.0,
    )

    assert res["abort_reason"] is not None
    assert str(res["abort_reason"]).startswith("timeout:")
    assert "559887 m remaining" in str(res["abort_reason"])


def test_hostile_alert_filters_phantom_locks_beyond_range(monkeypatch: pytest.MonkeyPatch) -> None:
    ships = [
        {"ball_id": "1", "type_name": "Watcher", "targeting_me": True, "attacking_me": False, "distance": 160_000.0}
    ]
    monkeypatch.setattr(leap_to, "_c", lambda cmd, args=None, **kw: {"ships": ships})
    assert leap_to._hostile_alert(character="P", program="g", hostile_range_m=80_000.0) is None

    # attacking_me always aborts regardless of distance
    ships[0]["attacking_me"] = True
    alert = leap_to._hostile_alert(character="P", program="g", hostile_range_m=80_000.0)
    assert alert is not None and "attacking" in alert

    # targeting_me within hostile_range_m aborts
    ships[0]["attacking_me"] = False
    ships[0]["distance"] = 30_000.0
    alert2 = leap_to._hostile_alert(character="P", program="g", hostile_range_m=80_000.0)
    assert alert2 is not None and "locking" in alert2


def test_leap_to_aborts_after_max_consecutive_obstacles(monkeypatch: pytest.MonkeyPatch) -> None:
    now = {"t": 100.0}
    monkeypatch.setattr(leap_to.time, "time", lambda: now["t"])
    monkeypatch.setattr(leap_to.time, "sleep", lambda s: now.__setitem__("t", now["t"] + max(0.5, float(s))))

    look_state = {"calls": 0}

    def fake_c(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        if cmd == "get_view":
            return {"view": "inflight"}
        if cmd == "get_direction":
            return {"distance": 200_000.0, "angle_off_nose": 0.0}
        if cmd == "list_modules":
            return {
                "ship_powered": True,
                "modules": [
                    {"module_id": 10, "type_name": "Leap", "online": True},
                    {"module_id": 11, "type_name": "Leap Booster", "online": True},
                ],
            }
        if cmd == "get_ship_state":
            return {"speed": 0.0, "max_speed": 77.7}
        if cmd == "list_ships":
            return {"ships": []}
        if cmd == "get_temperature":
            return {"external": 50.0, "internal": 100.0, "overheat_at": 500.0, "state": "frozen"}
        if cmd == "get_vitals":
            return {"capacitor": 250.0, "fuel": 1000.0, "fuel_capacity": 1997.8}
        if cmd == "look_around":
            look_state["calls"] += 1
            # Odd calls clear (engage Leap), even calls blocked (disengage Leap)
            if look_state["calls"] % 2 == 1:
                return {"looks": [{"name": "ahead", "distance": None}]}
            return {"looks": [{"name": "ahead", "distance": 500.0, "type_name": "Inferno Tube"}]}
        if cmd == "activate_module":
            return {"held": True, "active": True}
        if cmd == "get_flight_input":
            return {"guided": {"flight": True}}
        return {}

    monkeypatch.setattr(leap_to, "_c", fake_c)
    res = leap_to.leap_to(
        character="Pilot01",
        program="ghost-reaper",
        ball_id="9223372036800000009",
        xyz=None,
        stop_distance=5000.0,
        final_distance=1000.0,
        max_seconds=180,
        cap_floor_gj=75.0,
        cap_resume_gj=105.0,
        max_obstacles=3,
    )
    assert res["leaps_used"] == 3
    assert str(res["abort_reason"]).startswith("obstacle_blocked: 3 consecutive")


def test_leap_to_rearms_when_leap_burst_ends_automatically(monkeypatch: pytest.MonkeyPatch) -> None:
    now = {"t": 100.0}
    monkeypatch.setattr(leap_to.time, "time", lambda: now["t"])
    monkeypatch.setattr(leap_to.time, "sleep", lambda s: now.__setitem__("t", now["t"] + max(0.5, float(s))))

    state = {"dist": 140_000.0, "speed": 0.0, "leaps": 0, "phase": 0}

    def fake_c(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        if cmd == "get_view":
            return {"view": "inflight"}
        if cmd == "get_direction":
            return {"distance": state["dist"], "angle_off_nose": 0.0}
        if cmd == "list_modules":
            return {
                "ship_powered": True,
                "modules": [
                    {"module_id": 10, "type_name": "Leap", "online": True},
                    {"module_id": 11, "type_name": "Leap Booster", "online": True},
                ],
            }
        if cmd == "get_ship_state":
            return {"speed": state["speed"], "max_speed": 77.7}
        if cmd == "list_ships":
            return {"ships": []}
        if cmd == "get_temperature":
            return {"external": 30.0, "internal": 40.0, "overheat_at": 500.0, "state": "frozen"}
        if cmd == "get_vitals":
            # Progress state each tick once Leap #1 / #2 activates
            if state["phase"] == 1:
                state["dist"] = 78_000.0
                state["speed"] = 2500.0
                state["phase"] = 2
            elif state["phase"] == 2:
                # Leap #1 ends automatically back to sublight speed
                state["speed"] = 77.7
                state["phase"] = 3
            elif state["phase"] == 4:
                state["dist"] = 850.0
                state["speed"] = 2500.0
                state["phase"] = 5
            return {"capacitor": 250.0, "fuel": 1000.0, "fuel_capacity": 1997.8}
        if cmd == "look_around":
            return {"looks": [{"name": "ahead", "distance": None}]}
        if cmd == "activate_module":
            state["leaps"] += 1
            state["phase"] = 1 if state["leaps"] == 1 else 4
            return {"held": True, "active": True}
        if cmd == "deactivate_module":
            state["speed"] = 0.0
            return {"active": False}
        if cmd == "get_flight_input":
            return {"guided": {"flight": False}}
        return {}

    monkeypatch.setattr(leap_to, "_c", fake_c)
    res = leap_to.leap_to(
        character="Pilot01",
        program="ghost-reaper",
        ball_id="9223372036800000009",
        xyz=None,
        stop_distance=2000.0,
        final_distance=850.0,
        max_seconds=180,
        cap_floor_gj=75.0,
        cap_resume_gj=105.0,
    )
    assert res["leaps_used"] >= 2
    assert res["final_distance_m"] == 850.0
    assert res["abort_reason"] is None


def test_leap_to_ignore_thermal_completes_escape_when_triggered(monkeypatch: pytest.MonkeyPatch) -> None:
    now = {"t": 100.0}
    monkeypatch.setattr(leap_to.time, "time", lambda: now["t"])
    monkeypatch.setattr(leap_to.time, "sleep", lambda s: now.__setitem__("t", now["t"] + max(0.5, float(s))))

    state = {"pos": [0.0, 0.0, 0.0], "speed": 0.0, "leaps": 0}

    def fake_c(cmd: str, args: dict[str, Any] | None = None, **kw: Any) -> dict[str, Any]:
        if cmd == "get_view":
            return {"view": "inflight"}
        if cmd == "list_modules":
            return {
                "ship_powered": True,
                "modules": [
                    {"module_id": 10, "type_name": "Leap", "online": True},
                    {"module_id": 11, "type_name": "Leap Booster", "online": True},
                ],
            }
        if cmd == "get_ship_state":
            return {"position": state["pos"], "speed": state["speed"], "max_speed": 77.7}
        if cmd == "list_ships":
            return {"ships": []}
        if cmd == "get_temperature":
            return {"external": 678.7, "internal": 686.4, "overheat_at": 500.0, "state": "overheated"}
        if cmd == "get_shell_status":
            return {
                "effects": [
                    {"name": "Heat", "armed": True, "triggered": True, "grace": 1.0, "immune": False}
                ]
            }
        if cmd == "get_vitals":
            if state["leaps"] >= 1:
                state["pos"] = [55_471.0, 0.0, 0.0]
                state["speed"] = 2500.0
            return {"capacitor": 250.0, "fuel": 1895.0, "fuel_capacity": 1997.8}
        if cmd == "look_around":
            return {"looks": [{"name": "ahead", "distance": None}]}
        if cmd == "activate_module":
            state["leaps"] += 1
            return {"held": True, "active": True}
        if cmd == "deactivate_module":
            state["speed"] = 0.0
            return {"active": False}
        if cmd == "get_flight_input":
            return {"forward": [1.0, 0.0, 0.0], "guided": {"flight": False}}
        return {}

    monkeypatch.setattr(leap_to, "_c", fake_c)

    # Without ignore_thermal, --allow-overheated still aborts on triggered shell heat.
    res_blocked = leap_to.leap_to(
        character="Vortecs",
        program="ghost-reaper",
        ball_id=None,
        xyz=(55_571.0, 0.0, 0.0),
        stop_distance=1500.0,
        final_distance=100.0,
        max_seconds=60,
        cap_floor_gj=75.0,
        cap_resume_gj=105.0,
        allow_overheated=True,
        ignore_hostiles=True,
    )
    assert res_blocked["leaps_used"] == 0
    assert str(res_blocked["abort_reason"]).startswith("thermal_danger: shell_heat triggered=True")

    # With ignore_thermal=True, emergency shade escape completes.
    res_escape = leap_to.leap_to(
        character="Vortecs",
        program="ghost-reaper",
        ball_id=None,
        xyz=(55_571.0, 0.0, 0.0),
        stop_distance=1500.0,
        final_distance=100.0,
        max_seconds=60,
        cap_floor_gj=75.0,
        cap_resume_gj=105.0,
        allow_overheated=True,
        ignore_hostiles=True,
        ignore_thermal=True,
    )
    assert res_escape["abort_reason"] is None
    assert res_escape["leaps_used"] == 1
    assert res_escape["final_distance_m"] == 100.0
