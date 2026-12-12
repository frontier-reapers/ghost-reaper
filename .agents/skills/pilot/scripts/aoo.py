"""Thin Python client for the EVE Frontier ARMY OF ONE CLI (armyofone.exe)."""

from __future__ import annotations

import argparse
import json
import os
import subprocess
import sys
from pathlib import Path
from typing import Any, Iterator

DEFAULT_CLI_CANDIDATES: tuple[Path, ...] = (
    Path(r"C:\CCP\EVE Frontier\liminality\bin64\armyofone.exe"),
    Path(r"C:\CCP\EVE Frontier\liminality\bin64\swarm.exe"),
    Path("/mnt/c/CCP/EVE Frontier/liminality/bin64/armyofone.exe"),
    Path("/mnt/c/CCP/EVE Frontier/liminality/bin64/swarm.exe"),
)
DEFAULT_CLI = DEFAULT_CLI_CANDIDATES[0] if os.name == "nt" else DEFAULT_CLI_CANDIDATES[2]

# Dependency-ordered case-insensitive prefixes for Cycle 8 module `type_name`s
# (e.g. "Propulsion Engine R10", "Command Pod", "CHISTA", "Leap Booster").
CORE_MODULE_PREFIXES: tuple[str, ...] = (
    "emergency generator",
    "power generator",
    "capacitor",
    "command pod",
    "command module",
    "propulsion engine",
    "engine",
    "thruster",
    "leap booster",
    "leap",
    "gravity sensor",
    "handling room",
    "hull repairer",
    "cutting laser",
    "chista",
    "docking clamp",
    "emergency processor",
    "emergency printer",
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


def resolve_cli() -> Path:
    env_path = os.environ.get("ARMYOFONE_CLI")
    if env_path:
        return Path(env_path)
    for candidate in DEFAULT_CLI_CANDIDATES:
        if candidate.exists():
            return candidate
    return DEFAULT_CLI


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
    timeout: float = 30.0,
) -> dict[str, Any]:
    """Execute a catalog command via `armyofone call-json` and return parsed JSON."""
    cli = resolve_cli()
    resolved_program = program or os.environ.get("ARMYOFONE_PROGRAM")
    cmd = [str(cli)]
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
    stdout = proc.stdout.strip()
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
) -> Iterator[dict[str, Any]]:
    """Yield live JSON events from `armyofone events`."""
    cli = resolve_cli()
    cmd = [str(cli)]
    if character:
        cmd.extend(["--character", character])
    program = program or os.environ.get("ARMYOFONE_PROGRAM")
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
    parser.add_argument("command", help="ARMY OF ONE command name")
    parser.add_argument("json_args", nargs="?", default="{}", help="Optional JSON object of arguments")
    args = parser.parse_args()
    cmd_args = json.loads(args.json_args)
    print(json.dumps(call(args.command, cmd_args, character=args.character, program=args.program), indent=2))
