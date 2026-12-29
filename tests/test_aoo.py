"""Unit tests for Ghost Protocol / ARMY OF ONE CLI resolution in aoo.py."""

from __future__ import annotations

import os
import subprocess
import sys
from pathlib import Path
from typing import Iterable

import pytest

REPO_ROOT = Path(__file__).resolve().parent.parent
AOO_SCRIPT = REPO_ROOT / ".agents" / "skills" / "pilot" / "scripts" / "aoo.py"
sys.path.insert(0, str(AOO_SCRIPT.parent))

import aoo  # noqa: E402


def _make_candidates(base: Path, servers: Iterable[str], bins: Iterable[str]) -> tuple[Path, ...]:
    out: list[Path] = []
    for srv in servers:
        for b in bins:
            out.append(base / srv / "bin64" / b)
    return tuple(out)


def _clear_cli_env(monkeypatch: pytest.MonkeyPatch) -> None:
    for key in (
        "GHOSTPROTOCOL_CLI",
        "ARMYOFONE_CLI",
        "EVE_FRONTIER_SERVER",
        "FRONTIER_CLIENT_API_REGISTRY",
        "LOCALAPPDATA",
    ):
        monkeypatch.delenv(key, raising=False)


def test_default_prefers_stillness_and_falls_back_to_liminality(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    _clear_cli_env(monkeypatch)
    bins = ("ghostprotocol.exe", "armyofone.exe", "swarm.exe")
    stillness_gp = tmp_path / "stillness" / "bin64" / "ghostprotocol.exe"
    liminality_gp = tmp_path / "liminality" / "bin64" / "ghostprotocol.exe"
    liminality_gp.parent.mkdir(parents=True)
    liminality_gp.write_text("", encoding="utf-8")

    def fake_candidates(server: str | None = None) -> tuple[Path, ...]:
        srv = (server or os.environ.get("EVE_FRONTIER_SERVER") or "stillness").strip().lower() or "stillness"
        other = "liminality" if srv == "stillness" else "stillness"
        return _make_candidates(tmp_path, (srv, other), bins)

    monkeypatch.setattr(aoo, "_cli_candidates", fake_candidates)
    monkeypatch.setattr(aoo, "_which_cli", lambda: None)

    # Only liminality exists -> falls back cleanly to liminality
    assert aoo.resolve_cli() == liminality_gp

    # Both exist -> default prefers stillness
    stillness_gp.parent.mkdir(parents=True)
    stillness_gp.write_text("", encoding="utf-8")
    assert aoo.resolve_cli() == stillness_gp


def test_env_server_and_explicit_server_precedence(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    _clear_cli_env(monkeypatch)
    bins = ("ghostprotocol.exe", "armyofone.exe", "swarm.exe")
    stillness_gp = tmp_path / "stillness" / "bin64" / "ghostprotocol.exe"
    liminality_gp = tmp_path / "liminality" / "bin64" / "ghostprotocol.exe"
    custom_cli = tmp_path / "custom" / "armyofone.exe"
    for p in (stillness_gp, liminality_gp, custom_cli):
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text("", encoding="utf-8")

    def fake_candidates(server: str | None = None) -> tuple[Path, ...]:
        srv = (server or os.environ.get("EVE_FRONTIER_SERVER") or "stillness").strip().lower() or "stillness"
        other = "liminality" if srv == "stillness" else "stillness"
        return _make_candidates(tmp_path, (srv, other), bins)

    monkeypatch.setattr(aoo, "_cli_candidates", fake_candidates)
    monkeypatch.setattr(aoo, "_which_cli", lambda: None)

    # EVE_FRONTIER_SERVER=liminality prefers liminality even when stillness exists
    monkeypatch.setenv("EVE_FRONTIER_SERVER", "liminality")
    assert aoo.resolve_cli() == liminality_gp

    # Explicit server="liminality" overrides both GHOSTPROTOCOL_CLI and EVE_FRONTIER_SERVER
    monkeypatch.setenv("EVE_FRONTIER_SERVER", "stillness")
    monkeypatch.setenv("GHOSTPROTOCOL_CLI", str(custom_cli))
    assert aoo.resolve_cli(server="liminality") == liminality_gp

    # Explicit cli overrides everything
    assert aoo.resolve_cli(server="liminality", cli=str(custom_cli)) == custom_cli


def test_cli_env_override_and_binary_precedence(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    _clear_cli_env(monkeypatch)
    gp_custom = tmp_path / "gp.exe"
    aoo_custom = tmp_path / "aoo.exe"
    gp_custom.write_text("", encoding="utf-8")
    aoo_custom.write_text("", encoding="utf-8")

    monkeypatch.setenv("ARMYOFONE_CLI", str(aoo_custom))
    assert aoo.resolve_cli() == aoo_custom

    monkeypatch.setenv("GHOSTPROTOCOL_CLI", str(gp_custom))
    assert aoo.resolve_cli() == gp_custom

    # Binary precedence: ghostprotocol.exe > armyofone.exe > swarm.exe
    _clear_cli_env(monkeypatch)
    bins = ("ghostprotocol.exe", "armyofone.exe", "swarm.exe")
    bin_dir = tmp_path / "liminality" / "bin64"
    bin_dir.mkdir(parents=True)
    swarm_bin = bin_dir / "swarm.exe"
    aoo_bin = bin_dir / "armyofone.exe"
    gp_bin = bin_dir / "ghostprotocol.exe"

    monkeypatch.setattr(
        aoo,
        "_cli_candidates",
        lambda server=None: _make_candidates(tmp_path, ("stillness", "liminality"), bins),
    )
    monkeypatch.setattr(aoo, "_which_cli", lambda: None)

    swarm_bin.write_text("", encoding="utf-8")
    assert aoo.resolve_cli() == swarm_bin

    aoo_bin.write_text("", encoding="utf-8")
    assert aoo.resolve_cli() == aoo_bin

    gp_bin.write_text("", encoding="utf-8")
    assert aoo.resolve_cli() == gp_bin


def test_dashboard_cli_path_precedence(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    _clear_cli_env(monkeypatch)
    bins = ("ghostprotocol.exe", "armyofone.exe", "swarm.exe")
    stillness_gp = tmp_path / "stillness" / "bin64" / "ghostprotocol.exe"
    liminality_gp = tmp_path / "liminality" / "bin64" / "ghostprotocol.exe"
    dash_cli = tmp_path / "dashboard" / "ghostprotocol.exe"
    for p in (stillness_gp, liminality_gp, dash_cli):
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text("", encoding="utf-8")

    def fake_candidates(server: str | None = None) -> tuple[Path, ...]:
        srv = (server or os.environ.get("EVE_FRONTIER_SERVER") or "stillness").strip().lower() or "stillness"
        other = "liminality" if srv == "stillness" else "stillness"
        return _make_candidates(tmp_path, (srv, other), bins)

    monkeypatch.setattr(aoo, "_cli_candidates", fake_candidates)
    monkeypatch.setattr(aoo, "_which_cli", lambda: None)
    monkeypatch.setattr(aoo, "_dashboard_cli_path", lambda timeout=0.5: dash_cli)

    # With no env/explicit override, check_dashboard=True uses dashboard cli_path
    assert aoo.resolve_cli(check_dashboard=True) == dash_cli

    # Explicit server or EVE_FRONTIER_SERVER is NOT overridden by dashboard
    assert aoo.resolve_cli(server="liminality", check_dashboard=True) == liminality_gp
    monkeypatch.setenv("EVE_FRONTIER_SERVER", "liminality")
    assert aoo.resolve_cli(check_dashboard=True) == liminality_gp


def test_resolve_cli_subprocess_exit_codes(tmp_path: Path) -> None:
    found_bin = tmp_path / "ghostprotocol.exe"
    found_bin.write_text("", encoding="utf-8")
    missing_bin = tmp_path / "does-not-exist.exe"

    env = os.environ.copy()
    for key in ("GHOSTPROTOCOL_CLI", "ARMYOFONE_CLI", "EVE_FRONTIER_SERVER"):
        env.pop(key, None)

    ok_proc = subprocess.run(
        [sys.executable, str(AOO_SCRIPT), "--cli", str(found_bin), "--resolve-cli", "--no-dashboard"],
        capture_output=True,
        text=True,
        env=env,
        timeout=10.0,
    )
    assert ok_proc.returncode == 0
    assert ok_proc.stdout.strip() == str(found_bin)

    miss_proc = subprocess.run(
        [sys.executable, str(AOO_SCRIPT), "--cli", str(missing_bin), "--resolve-cli", "--no-dashboard"],
        capture_output=True,
        text=True,
        env=env,
        timeout=10.0,
    )
    assert miss_proc.returncode == 1
    assert "not found" in miss_proc.stderr.lower()


def test_call_caches_resolved_program_after_several_programs(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    fake_cli = tmp_path / "ghostprotocol.exe"
    fake_cli.write_text("", encoding="utf-8")
    monkeypatch.setattr(aoo, "resolve_cli", lambda **kw: fake_cli)
    monkeypatch.delenv("GHOSTPROTOCOL_PROGRAM", raising=False)
    monkeypatch.delenv("ARMYOFONE_PROGRAM", raising=False)
    aoo._RESOLVED_PROGRAM_CACHE.clear()

    invocations: list[list[str]] = []

    def fake_run(cmd: list[str], **kw: object) -> subprocess.CompletedProcess[str]:
        invocations.append(list(cmd))
        if "--program" not in cmd:
            err_payload = {
                "data": {
                    "code": "usage",
                    "detail": {"kind": "SeveralPrograms", "programs": ["other", "ghost-reaper"]},
                }
            }
            return subprocess.CompletedProcess(cmd, 2, stdout="", stderr='{"error": ' + repr(err_payload).replace("'", '"') + "}")
        return subprocess.CompletedProcess(cmd, 0, stdout='{"ok": true}', stderr="")

    monkeypatch.setattr(subprocess, "run", fake_run)

    res1 = aoo.call("get_ship_state", character="Tester")
    assert res1 == {"ok": True}
    assert len(invocations) == 2

    res2 = aoo.call("get_vitals", character="Tester")
    assert res2 == {"ok": True}
    # Second call uses cached "ghost-reaper" without double-spawning.
    assert len(invocations) == 3
    assert "--program" in invocations[2]


def test_parse_mcp_tool_response_handles_ok_and_error() -> None:
    ok = aoo._parse_mcp_tool_response(
        {
            "jsonrpc": "2.0",
            "id": 2,
            "result": {
                "content": [{"type": "text", "text": '{"external": 177.9, "state": "nominal"}'}],
                "isError": False,
            },
        }
    )
    assert ok == {"external": 177.9, "state": "nominal"}

    with pytest.raises(aoo.GameError) as exc_info:
        aoo._parse_mcp_tool_response(
            {
                "jsonrpc": "2.0",
                "id": 3,
                "result": {
                    "content": [
                        {
                            "type": "text",
                            "text": '{"code": -32000, "data": {"code": "game_error", "detail": {"reason": "unknown_object"}}, "message": "No object 1 near your ship"}',
                        }
                    ],
                    "isError": True,
                },
            }
        )
    assert "No object 1 near your ship" in str(exc_info.value)
    assert exc_info.value.data["data"]["detail"]["reason"] == "unknown_object"


def test_registry_cli_discovery_precedence_and_fallback(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    _clear_cli_env(monkeypatch)
    monkeypatch.setattr(aoo, "_cli_candidates", lambda server=None: ())
    monkeypatch.setattr(aoo, "_which_cli", lambda: None)

    reg_dir = tmp_path / "registry"
    reg_dir.mkdir()
    (reg_dir / "00_broken.json").write_text("{not-json", encoding="utf-8")

    lim_root = tmp_path / "Custom" / "liminality"
    still_root = tmp_path / "Custom" / "stillness"
    (lim_root / "bin64").mkdir(parents=True)
    (still_root / "bin64").mkdir(parents=True)

    lim_gp = lim_root / "bin64" / ("ghostprotocol.exe" if os.name == "nt" else "ghostprotocol")
    still_swarm = still_root / "bin64" / ("swarm.exe" if os.name == "nt" else "swarm")
    still_aoo = still_root / "bin64" / ("armyofone.exe" if os.name == "nt" else "armyofone")
    still_gp = still_root / "bin64" / ("ghostprotocol.exe" if os.name == "nt" else "ghostprotocol")

    lim_gp.write_text("", encoding="utf-8")
    still_swarm.write_text("", encoding="utf-8")

    (reg_dir / "10_lim.json").write_text('{"root": ' + repr(str(lim_root)).replace("'", '"') + "}", encoding="utf-8")
    (reg_dir / "20_still.json").write_text('{"root": ' + repr(str(still_root)).replace("'", '"') + "}", encoding="utf-8")

    # FRONTIER_CLIENT_API_REGISTRY prefers requested server even over higher-precedence binary on another server
    monkeypatch.setenv("FRONTIER_CLIENT_API_REGISTRY", str(reg_dir))
    assert aoo.resolve_cli(server="stillness") == still_swarm
    assert aoo.resolve_cli(server="liminality") == lim_gp

    # Within same server, ghostprotocol > armyofone > swarm
    still_aoo.write_text("", encoding="utf-8")
    assert aoo.resolve_cli(server="stillness") == still_aoo
    still_gp.write_text("", encoding="utf-8")
    assert aoo.resolve_cli(server="stillness") == still_gp

    # LOCALAPPDATA/frontier-client-api/registry fallback when FRONTIER_CLIENT_API_REGISTRY is unset
    monkeypatch.delenv("FRONTIER_CLIENT_API_REGISTRY", raising=False)
    local_app = tmp_path / "localappdata"
    fallback_reg = local_app / "frontier-client-api" / "registry"
    fallback_reg.mkdir(parents=True)
    (fallback_reg / "client.json").write_text('{"root": ' + repr(str(lim_root)).replace("'", '"') + "}", encoding="utf-8")
    monkeypatch.setenv("LOCALAPPDATA", str(local_app))
    assert aoo.resolve_cli(server="liminality") == lim_gp


def test_core_module_prefixes_exclude_headlights() -> None:
    assert "headlight" not in aoo.CORE_MODULE_PREFIXES
    assert "headlight controller" not in aoo.CORE_MODULE_PREFIXES
    mods = [
        {"module_id": 1, "type_name": "Fuel Bay"},
        {"module_id": 2, "type_name": "Headlight Controller"},
        {"module_id": 3, "type_name": "Headlight"},
        {"module_id": 4, "type_name": "Emergency Generator"},
    ]
    names = [m["type_name"] for m in aoo.iter_core_modules(mods)]
    assert names == ["Fuel Bay", "Emergency Generator"]


def test_safe_stop_tolerates_throttle_generic(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(aoo.time, "sleep", lambda _s: None)
    calls: list[str] = []

    def fake_call(cmd: str, args: dict | None = None) -> dict:
        calls.append(cmd)
        if cmd == "stop":
            raise aoo.GameError("The game refused it (ThrottleGeneric: remainingTime 1234)")
        return {}

    assert aoo.safe_stop(fake_call, retries=2, wait_s=0.1) is False
    assert calls == ["set_flight_input", "stop", "stop"]


def test_refuel_from_cargo_chunks_integer_amounts_and_skips_fractional() -> None:
    refuel_calls: list[dict] = []

    def fake_call(cmd: str, args: dict | None = None) -> dict:
        if cmd == "get_vitals":
            return {"fuel": 100.0, "fuel_capacity": 800.0}
        if cmd == "list_cargo":
            return {
                "items": [
                    {"item_id": 1, "is_fuel": True, "quantity": 0.7},
                    {"item_id": 2, "is_fuel": True, "quantity": 600.4},
                    {"item_id": 3, "is_fuel": True, "quantity": 250.0},
                ]
            }
        if cmd == "refuel":
            assert args is not None
            assert isinstance(args["amount"], int) and args["amount"] >= 1
            refuel_calls.append(dict(args))
            return {"amount": float(args["amount"])}
        raise AssertionError(f"unexpected {cmd}")

    res = aoo.refuel_from_cargo(fake_call, chunk_kg=450)
    assert res["loaded"] is True
    assert res["added_kg"] == 700.0
    assert res["method"] == "item_id"
    assert refuel_calls == [
        {"item_id": 2, "amount": 450},
        {"item_id": 2, "amount": 150},
        {"item_id": 3, "amount": 100},
    ]


def test_is_unknown_piloted_player_filters_correctly() -> None:
    assert aoo.is_unknown_piloted_player(
        {"ball_id": "1", "npc": True, "pilot_name": "Ostler"}, character="Pilot01"
    ) is False
    assert aoo.is_unknown_piloted_player(
        {"ball_id": "2", "npc": False, "owner_name": "Pilot01", "pilot_name": "Pilot01", "speed": 0.0},
        character="Pilot01",
    ) is False
    assert aoo.is_unknown_piloted_player(
        {"ball_id": "3", "npc": False, "owner_id": 101, "pilot_id": 0, "speed": 0.0},
        self_owner_id=101,
    ) is False
    assert aoo.is_unknown_piloted_player(
        {"ball_id": "4", "npc": False, "iff": "friendly", "pilot_name": "Ally"},
        character="Pilot01",
    ) is False
    # Empty unpiloted assembly (depot/wreck) must not false-positive
    assert aoo.is_unknown_piloted_player(
        {"ball_id": "5", "npc": False, "owner_id": 0, "pilot_id": None, "pilot_name": None, "iff": None},
        character="Pilot01",
    ) is False
    # Unknown piloted player ship
    assert aoo.is_unknown_piloted_player(
        {"ball_id": "6", "npc": False, "owner_id": 0, "owner_name": "", "pilot_id": 999, "pilot_name": "Raider", "speed": None, "iff": None},
        character="Pilot01",
    ) is True
    # Unfriendly IFF triggers even without pilot_name
    assert aoo.is_unknown_piloted_player(
        {"ball_id": "7", "npc": False, "owner_id": 0, "pilot_name": "", "iff": "unfriendly"},
        character="Pilot01",
    ) is True


def test_player_approach_tracker_distance_and_closing() -> None:
    tracker = aoo.PlayerApproachTracker()
    # Own parked assembly + friendly + empty ignored
    ships_safe = [
        {"ball_id": "1", "npc": False, "owner_name": "Pilot01", "pilot_name": "", "speed": 0.0, "distance": 1200.0},
        {"ball_id": "2", "npc": False, "iff": "friendly", "pilot_name": "Ally", "distance": 5000.0},
        {"ball_id": "3", "npc": False, "owner_id": 0, "pilot_name": None, "iff": None, "distance": 8000.0},
    ]
    assert tracker.check_ships(ships_safe, character="Pilot01", now=100.0) is None

    # Distant stationary player at 200 km does not trigger
    distant = [{"ball_id": "9", "npc": False, "owner_id": 0, "pilot_name": "Stalker", "type_name": "Assembly", "distance": 200_000.0}]
    assert tracker.check_ships(distant, character="Pilot01", now=100.0) is None
    assert tracker.check_ships(distant, character="Pilot01", now=110.0) is None

    # Closing from 200 km -> 180 km in 10 s (2000 m/s) triggers
    closing = [{"ball_id": "9", "npc": False, "owner_id": 0, "pilot_name": "Stalker", "type_name": "Assembly", "distance": 180_000.0}]
    alert = tracker.check_ships(closing, character="Pilot01", now=120.0)
    assert alert is not None
    assert "Stalker" in alert
    assert "closing" in alert

    # First-sight player within < 100 km triggers immediately
    t2 = aoo.PlayerApproachTracker()
    close_ship = [{"ball_id": "10", "npc": False, "owner_id": 0, "pilot_name": "Hunter", "type_name": "Assembly", "distance": 45_000.0}]
    alert2 = t2.check_ships(close_ship, character="Pilot01", now=200.0)
    assert alert2 is not None
    assert "Hunter" in alert2
    assert "45000 m" in alert2

    # Unfriendly IFF triggers even past 250 km
    t3 = aoo.PlayerApproachTracker()
    unfriendly = [{"ball_id": "11", "npc": False, "owner_id": 0, "pilot_name": "Hostile", "iff": "unfriendly", "distance": 320_000.0}]
    assert t3.check_ships(unfriendly, character="Pilot01", now=300.0) is not None
