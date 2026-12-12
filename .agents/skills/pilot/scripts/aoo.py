"""Thin Python client for the EVE Frontier Ghost Protocol / ARMY OF ONE CLI."""

from __future__ import annotations

import argparse
import json
import os
import shutil
import subprocess
import sys
import urllib.request
from pathlib import Path
from typing import Any, Iterator


def _cli_candidates(server: str | None = None) -> tuple[Path, ...]:
    srv = (server or os.environ.get("EVE_FRONTIER_SERVER") or "stillness").strip().lower() or "stillness"
    other = "liminality" if srv == "stillness" else "stillness"
    servers = (srv,) if other == srv else (srv, other)
    out: list[Path] = []
    if os.name == "nt":
        bins = ("ghostprotocol.exe", "armyofone.exe", "swarm.exe")
        for target in servers:
            for b in bins:
                out.append(Path(rf"C:\CCP\EVE Frontier\{target}\bin64\{b}"))
    elif sys.platform == "darwin":
        bins = ("ghostprotocol", "armyofone", "swarm")
        home = Path.home()
        for target in servers:
            for b in bins:
                out.append(home / "Library" / "Application Support" / "EVE Frontier" / target / "bin64" / b)
        for b in bins:
            out.append(Path("/Applications/EVE Frontier.app/Contents/Resources/bin64") / b)
    else:
        bins = ("ghostprotocol.exe", "armyofone.exe", "swarm.exe")
        for target in servers:
            for b in bins:
                out.append(Path(f"/mnt/c/CCP/EVE Frontier/{target}/bin64/{b}"))
                out.append(Path(f"/c/CCP/EVE Frontier/{target}/bin64/{b}"))
        wine_prefix = os.environ.get("WINEPREFIX", "").strip()
        if wine_prefix:
            for target in servers:
                for b in bins:
                    out.append(Path(wine_prefix) / "drive_c" / "CCP" / "EVE Frontier" / target / "bin64" / b)
    return tuple(out)


DEFAULT_CLI_CANDIDATES: tuple[Path, ...] = _cli_candidates()
DEFAULT_CLI = DEFAULT_CLI_CANDIDATES[0]

# Dependency-ordered case-insensitive prefixes for Cycle 8 module `type_name`s
# (Fuel Bays -> Generators -> Capacitors -> Command/Propulsion/Cast/Sensors -> Weapons/Repair/Industry -> Utility).
CORE_MODULE_PREFIXES: tuple[str, ...] = (
    "fuel bay",
    "emergency generator",
    "field generator",
    "crude generator",
    "power generator",
    "capacitor",
    "command pod",
    "command module",
    "propulsion engine",
    "engine",
    "thruster",
    "leap booster",
    "leap",
    "cast vector controller",
    "cast controller",
    "cast torch",
    "lantern",
    "gravity sensor",
    "directional scanner",
    "material analyzer",
    "handling room",
    "fire control unit",
    "targeting computer",
    "hull repairer",
    "section repair unit",
    "cutting laser",
    "docking clamp",
    "assembler",
    "shell stable",
    "nest",
    "emergency processor",
    "emergency printer",
    "chista",
    "headlight controller",
    "headlight",
    "hatch",
)


def iter_core_modules(
    modules: list[dict[str, Any]],
    prefixes: tuple[str, ...] = CORE_MODULE_PREFIXES,
) -> Iterator[dict[str, Any]]:
    """Yield modules in dependency order, matching `type_name` by case-insensitive prefix."""
    seen: set[Any] = set()
    for prefix in prefixes:
        for mod in modules:
            mod_id = mod.get("module_id")
            if mod_id in seen:
                continue
            type_name = str(mod.get("type_name") or "").strip().lower()
            if type_name == prefix or type_name.startswith(prefix + " "):
                seen.add(mod_id)
                yield mod


class GameError(RuntimeError):
    """Error returned by armyofone CLI or the game client."""

    def __init__(self, message: str, data: dict[str, Any] | None = None, code: int = 1):
        super().__init__(message)
        self.data = data or {}
        self.code = code


def _which_cli() -> Path | None:
    if os.name == "nt":
        names = ("ghostprotocol.exe", "ghostprotocol", "armyofone.exe", "armyofone", "swarm.exe", "swarm")
    elif sys.platform == "darwin":
        names = ("ghostprotocol", "armyofone", "swarm")
    else:
        names = ("ghostprotocol", "ghostprotocol.exe", "armyofone", "armyofone.exe", "swarm", "swarm.exe")
    for name in names:
        found = shutil.which(name)
        if found:
            p = Path(found)
            if p.is_file():
                return p
    return None


def _dashboard_cli_path(timeout: float = 0.5) -> Path | None:
    base = (os.environ.get("GHOST_REAPER_URL") or "http://127.0.0.1:8787").strip().rstrip("/")
    if not base:
        return None
    try:
        with urllib.request.urlopen(f"{base}/api/overview", timeout=timeout) as resp:
            payload = json.loads(resp.read().decode("utf-8"))
    except Exception:
        return None
    if not isinstance(payload, dict):
        return None
    candidates: list[Any] = [payload.get("cli_path")]
    collector = payload.get("collector")
    if isinstance(collector, dict):
        candidates.append(collector.get("cli_path"))
    for raw in candidates:
        if isinstance(raw, str) and raw.strip():
            p = Path(raw.strip())
            if p.is_file():
                return p
    return None


def _pick_existing_candidate(server: str) -> tuple[Path | None, tuple[Path, ...]]:
    candidates = _cli_candidates(server)
    for candidate in candidates:
        if candidate.is_file():
            return candidate, candidates
    return None, candidates


def resolve_cli(
    server: str | None = None,
    cli: str | None = None,
    *,
    check_dashboard: bool = False,
) -> Path:
    if cli and cli.strip():
        return Path(cli.strip())

    if server and server.strip():
        found, candidates = _pick_existing_candidate(server.strip())
        if found is not None:
            return found
        which = _which_cli()
        if which is not None:
            return which
        return candidates[0] if candidates else DEFAULT_CLI

    for env_key in ("GHOSTPROTOCOL_CLI", "ARMYOFONE_CLI"):
        env_path = os.environ.get(env_key, "").strip()
        if env_path:
            return Path(env_path)

    env_server = os.environ.get("EVE_FRONTIER_SERVER", "").strip()
    if env_server:
        found, candidates = _pick_existing_candidate(env_server)
        if found is not None:
            return found
        which = _which_cli()
        if which is not None:
            return which
        return candidates[0] if candidates else DEFAULT_CLI

    if check_dashboard:
        dash_cli = _dashboard_cli_path()
        if dash_cli is not None:
            return dash_cli

    found, candidates = _pick_existing_candidate("stillness")
    if found is not None:
        return found
    which = _which_cli()
    if which is not None:
        return which
    return candidates[0] if candidates else DEFAULT_CLI


def _extract_several_programs(parsed: dict[str, Any] | None, stderr: str, stdout: str) -> list[str]:
    """Return candidate program names if armyofone returned a SeveralPrograms usage error."""
    for candidate in (parsed, stderr, stdout):
        obj: Any = candidate
        if isinstance(obj, str):
            text = obj.strip()
            if not text:
                continue
            try:
                obj = json.loads(text)
            except json.JSONDecodeError:
                continue
        if not isinstance(obj, dict):
            continue
        data = obj.get("data")
        if not isinstance(data, dict) and isinstance(obj.get("error"), dict):
            data = obj["error"].get("data")
        if isinstance(data, dict) and data.get("code") == "usage":
            detail = data.get("detail")
            if isinstance(detail, dict) and detail.get("kind") == "SeveralPrograms":
                progs = detail.get("programs")
                if isinstance(progs, list):
                    return [str(p) for p in progs]
    return []


def call(
    command: str,
    arguments: dict[str, Any] | None = None,
    *,
    character: str | None = None,
    program: str | None = None,
    server: str | None = None,
    cli: str | None = None,
    timeout: float = 30.0,
) -> dict[str, Any]:
    """Execute a catalog command via `armyofone call-json` and return parsed JSON."""
    cli_path = resolve_cli(server=server, cli=cli)
    resolved_program = program or os.environ.get("GHOSTPROTOCOL_PROGRAM") or os.environ.get("ARMYOFONE_PROGRAM")
    cmd = [str(cli_path)]
    if character:
        cmd.extend(["--character", character])
    if resolved_program:
        cmd.extend(["--program", resolved_program])
    cmd.append("call-json")

    payload = json.dumps({"command": command, "arguments": arguments or {}})
    proc = subprocess.run(
        cmd,
        input=payload,
        capture_output=True,
        text=True,
        timeout=timeout,
    )
    stdout = proc.stdout.lstrip("\ufeff").strip()
    stderr = proc.stderr.strip()

    parsed: dict[str, Any] | None = None
    if stdout:
        try:
            parsed = json.loads(stdout)
        except json.JSONDecodeError:
            parsed = None

    if proc.returncode != 0:
        if resolved_program is None:
            progs = _extract_several_programs(parsed, stderr, stdout)
            if "ghost-reaper" in progs:
                return call(
                    command,
                    arguments,
                    character=character,
                    program="ghost-reaper",
                    timeout=timeout,
                )
        msg = stderr or stdout or f"armyofone exited with code {proc.returncode}"
        if isinstance(parsed, dict) and "error" in parsed:
            err = parsed["error"]
            msg = err.get("message", msg) if isinstance(err, dict) else str(err)
        raise GameError(msg, data=parsed or {}, code=proc.returncode)

    if parsed is None:
        return {"raw": stdout}
    if isinstance(parsed, dict) and "error" in parsed:
        err = parsed["error"]
        msg = err.get("message", str(err)) if isinstance(err, dict) else str(err)
        raise GameError(msg, data=parsed)
    return parsed


def stream_events(
    *,
    character: str | None = None,
    program: str | None = None,
    server: str | None = None,
    cli: str | None = None,
) -> Iterator[dict[str, Any]]:
    """Yield live JSON events from `armyofone events`."""
    cli_path = resolve_cli(server=server, cli=cli)
    cmd = [str(cli_path)]
    if character:
        cmd.extend(["--character", character])
    program = program or os.environ.get("GHOSTPROTOCOL_PROGRAM") or os.environ.get("ARMYOFONE_PROGRAM")
    if program:
        cmd.extend(["--program", program])
    cmd.append("events")

    proc = subprocess.Popen(
        cmd,
        stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        bufsize=1,
    )
    try:
        assert proc.stdout is not None
        for line in proc.stdout:
            line = line.strip()
            if not line:
                continue
            try:
                yield json.loads(line)
            except json.JSONDecodeError:
                continue
    finally:
        proc.terminate()
        try:
            proc.wait(timeout=3)
        except subprocess.TimeoutExpired:
            proc.kill()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description="Call an ARMY OF ONE command via call-json.")
    parser.add_argument("--character", default=None, help="Target character name")
    parser.add_argument("--program", default=None, help="Paired ARMY OF ONE program name")
    parser.add_argument("--server", default=None, help="EVE Frontier server (stillness|liminality)")
    parser.add_argument("--cli", default=None, help="Explicit path to ghostprotocol/armyofone/swarm binary")
    parser.add_argument("--resolve-cli", action="store_true", help="Print resolved CLI path and exit")
    parser.add_argument("--no-dashboard", action="store_true", help="Skip querying running Ghost Reaper dashboard during --resolve-cli")
    parser.add_argument("command", nargs="?", default=None, help="ARMY OF ONE command name")
    parser.add_argument("json_args", nargs="?", default="{}", help="Optional JSON object of arguments")
    args = parser.parse_args()
    if args.resolve_cli:
        resolved = resolve_cli(server=args.server, cli=args.cli, check_dashboard=not args.no_dashboard)
        if resolved.is_file():
            print(str(resolved))
            sys.exit(0)
        print(
            f"Ghost Protocol / ARMY OF ONE CLI not found (best candidate: {resolved})",
            file=sys.stderr,
        )
        sys.exit(1)
    if not args.command:
        parser.error("the following arguments are required: command")
    cmd_args = json.loads(args.json_args)
    print(
        json.dumps(
            call(
                args.command,
                cmd_args,
                character=args.character,
                program=args.program,
                server=args.server,
                cli=args.cli,
            ),
            indent=2,
        )
    )
