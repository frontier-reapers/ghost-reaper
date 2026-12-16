"""Unit tests for fit_creche_leap.py facing fallback and duplicate booster guard."""

from __future__ import annotations

import sys
from pathlib import Path
from typing import Any

import pytest

REPO_ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(REPO_ROOT / ".agents" / "skills" / "public-spawn" / "scripts"))

import fit_creche_leap  # noqa: E402


def test_fit_creche_leap_rotated_merge_fallback_and_distinct_boosters(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(fit_creche_leap.time, "sleep", lambda _s: None)

    prop_sec = 1000000104902
    root_sec = 1000000106008
    true_aft_facing = "x-"

    modules: list[dict[str, Any]] = [
        {
            "module_id": 1000000104901,
            "type_id": fit_creche_leap.TYPE_PROPULSION_ENGINE,
            "type_name": "Propulsion Engine R10",
            "online": True,
            "placement": {"section_id": prop_sec},
        },
        {
            "module_id": 1000000104908,
            "type_id": fit_creche_leap.TYPE_LEAP,
            "type_name": "Leap",
            "online": True,
            "placement": {"section_id": prop_sec},
        },
        {
            "module_id": 1000000104899,
            "type_id": fit_creche_leap.TYPE_THRUSTER,
            "type_name": "Thruster",
            "online": False,
            "placement": {"section_id": prop_sec, "facing": "y-", "level": 3, "x": 1, "y": 1},
        },
    ]
    cargo: list[dict[str, Any]] = [
        {
            "item_id": 1000000104915,
            "type_id": fit_creche_leap.TYPE_LEAP_BOOSTER,
            "type_name": "Leap Booster",
            "quantity": 1,
        },
        {
            "item_id": 1000000108633,
            "type_id": fit_creche_leap.TYPE_LEAP_BOOSTER,
            "type_name": "Leap Booster",
            "quantity": 1,
        },
    ]

    installed_boosters: list[Any] = []
    spot_counter = 10

    def fake_c(cmd: str, args: dict[str, Any] | None = None, **_kw: Any) -> dict[str, Any]:
        nonlocal spot_counter
        args = args or {}
        if cmd == "list_sections":
            return {
                "sections": [
                    {
                        "section_id": prop_sec,
                        "type_id": fit_creche_leap.TYPE_MOBILITY_EXTENSION,
                        "type_name": "Exclave Mobility Extension 01",
                        "joints": [{"connector": 2, "their_connector": 5}],
                    },
                    {
                        "section_id": root_sec,
                        "root": True,
                        "type_name": "Root",
                        "joints": [],
                    },
                ]
            }
        if cmd == "list_modules":
            return {"ship_powered": True, "modules": list(modules)}
        if cmd == "list_cargo":
            return {"items": list(cargo)}
        if cmd == "get_vitals":
            return {"power_load": 0.5, "power_output": 1.81}
        if cmd == "get_ship_state":
            thr_ok = sum(1 for m in modules if m["type_id"] == fit_creche_leap.TYPE_THRUSTER and m["online"])
            return {"max_speed": 77.7 if thr_ok else 45.0}
        if cmd == "list_exterior_spots":
            sec = args.get("section_id")
            spots = []
            for f in ("x-", "y-", "down"):
                spot_counter += 1
                spots.append({"section_id": sec, "facing": f, "level": 3, "x": spot_counter, "y": 2, "quarter_turns": 0})
            return {"spots": spots}
        if cmd == "uninstall_module":
            mid = args["module_id"]
            for idx, m in enumerate(modules):
                if m["module_id"] == mid:
                    removed = modules.pop(idx)
                    cargo.append(
                        {
                            "item_id": removed["module_id"],
                            "type_id": removed["type_id"],
                            "type_name": removed["type_name"],
                            "quantity": 1,
                        }
                    )
                    break
            return {"issued": True}
        if cmd == "install_exterior_module":
            iid = args["item_id"]
            found = next(it for it in cargo if it["item_id"] == iid)
            cargo.remove(found)
            if found["type_id"] == fit_creche_leap.TYPE_LEAP_BOOSTER:
                installed_boosters.append(iid)
            modules.append(
                {
                    "module_id": iid,
                    "type_id": found["type_id"],
                    "type_name": found["type_name"],
                    "online": False,
                    "placement": {
                        "section_id": args["section_id"],
                        "facing": args["facing"],
                        "level": args["level"],
                        "x": args["x"],
                        "y": args["y"],
                    },
                }
            )
            return {"issued": True, "pending": True}
        if cmd == "set_module_online":
            mid = args["module_id"]
            want = bool(args["online"])
            for m in modules:
                if m["module_id"] == mid:
                    facing = (m.get("placement") or {}).get("facing")
                    sec = (m.get("placement") or {}).get("section_id")
                    # Rotated extension only stays online on x- (or root y-)
                    if want and ((sec == prop_sec and facing == true_aft_facing) or (sec == root_sec and facing == "y-")):
                        m["online"] = True
                    else:
                        m["online"] = False
            return {"issued": True, "online": want}
        raise AssertionError(f"Unexpected command: {cmd}")

    monkeypatch.setattr(fit_creche_leap, "_c", fake_c)

    code, res = fit_creche_leap.fit_creche_leap(character="Scetrov", program="ghost-reaper")
    assert code == 0
    assert res["status"] == "ready"
    assert res["aft_facing"] == "x-"
    assert res["boosters_online"] == 2
    assert res["thrusters_online"] == 1
    assert res["max_speed"] == 77.7
    # Both distinct boosters from cargo were installed without duplicating the first item_id
    assert installed_boosters[:2] == [1000000104915, 1000000108633]
