"""Thin Python client for the EVE Frontier Ghost Protocol / ARMY OF ONE CLI."""

from __future__ import annotations

import argparse
import json
import os
import queue
import re
import shutil
import subprocess
import sys
import threading
import time
import urllib.request
from pathlib import Path
from typing import Any, Iterator

_RESOLVED_PROGRAM_CACHE: dict[tuple[str, str], str] = {}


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


def is_missing_object_error(exc: Exception) -> bool:
    """Return True when a GameError indicates a vanished or destroyed target object."""
    low = str(exc).lower()
    data = getattr(exc, "data", None)
    code = str(data.get("error") or "").lower() if isinstance(data, dict) else ""
    combined = f"{low} {code}"
    return any(
        needle in combined
        for needle in (
            "unknown_object",
            "no object",
            "gone, or destroyed",
            "target is gone",
            "object not found",
        )
    )


def is_not_firing_error(exc: Exception) -> bool:
    """Return True when a GameError indicates an aim update arrived after firing stopped."""
    low = str(exc).lower()
    data = getattr(exc, "data", None)
    code = str(data.get("error") or "").lower() if isinstance(data, dict) else ""
    combined = f"{low} {code}"
    return any(needle in combined for needle in ("not_firing", "not firing", "not active"))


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


def _registry_cli_candidates(server: str | None = None) -> tuple[Path, ...]:
    """Return CLI candidates derived from the client API registry directory."""
    env_dir = os.environ.get("FRONTIER_CLIENT_API_REGISTRY", "").strip()
    if env_dir:
        reg_dir = Path(env_dir)
    else:
        local_app_data = os.environ.get("LOCALAPPDATA", "").strip()
        if not local_app_data:
            return ()
        reg_dir = Path(local_app_data) / "frontier-client-api" / "registry"
    if not reg_dir.is_dir():
        return ()

    srv = (server or os.environ.get("EVE_FRONTIER_SERVER") or "stillness").strip().lower() or "stillness"
    if os.name == "nt":
        bins = ("ghostprotocol.exe", "armyofone.exe", "swarm.exe")
    elif sys.platform == "darwin":
        bins = ("ghostprotocol", "armyofone", "swarm")
    else:
        bins = ("ghostprotocol", "ghostprotocol.exe", "armyofone", "armyofone.exe", "swarm", "swarm.exe")

    preferred_roots: list[Path] = []
    other_roots: list[Path] = []
    for entry in sorted(reg_dir.glob("*.json")):
        try:
            data = json.loads(entry.read_text(encoding="utf-8"))
        except Exception:
            continue
        if not isinstance(data, dict):
            continue
        raw_root = data.get("root")
        if not isinstance(raw_root, str) or not raw_root.strip():
            continue
        root_str = raw_root.strip()
        root_paths: list[Path] = [Path(root_str)]
        if os.name != "nt":
            m = re.match(r"^([A-Za-z]):[\\/](.*)$", root_str)
            if m:
                drive = m.group(1).lower()
                rest = m.group(2).replace("\\", "/")
                root_paths.append(Path(f"/mnt/{drive}/{rest}"))
                root_paths.append(Path(f"/{drive}/{rest}"))

        for rp in root_paths:
            parts_low = {p.lower() for p in rp.parts}
            if srv in parts_low:
                preferred_roots.append(rp)
            else:
                other_roots.append(rp)

    out: list[Path] = []
    seen: set[str] = set()
    for tier_roots in (preferred_roots, other_roots):
        for b in bins:
            for rp in tier_roots:
                cand = rp / "bin64" / b
                key = str(cand)
                if key not in seen:
                    seen.add(key)
                    out.append(cand)
    return tuple(out)


def _pick_existing_registry_cli(server: str | None = None) -> Path | None:
    for candidate in _registry_cli_candidates(server):
        if candidate.is_file():
            return candidate
    return None


def resolve_cli(
    server: str | None = None,
    cli: str | None = None,
    *,
    check_dashboard: bool = False,
) -> Path:
    if cli and cli.strip():
        return Path(cli.strip())

    if server and server.strip():
        srv = server.strip()
        found, candidates = _pick_existing_candidate(srv)
        if found is not None:
            return found
        reg_found = _pick_existing_registry_cli(srv)
        if reg_found is not None:
            return reg_found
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
        reg_found = _pick_existing_registry_cli(env_server)
        if reg_found is not None:
            return reg_found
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
    reg_found = _pick_existing_registry_cli("stillness")
    if reg_found is not None:
        return reg_found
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
    cache_key = (str(cli_path), (character or "").strip().lower())
    resolved_program = (
        program
        or os.environ.get("GHOSTPROTOCOL_PROGRAM")
        or os.environ.get("ARMYOFONE_PROGRAM")
        or _RESOLVED_PROGRAM_CACHE.get(cache_key)
    )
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
                _RESOLVED_PROGRAM_CACHE[cache_key] = "ghost-reaper"
                return call(
                    command,
                    arguments,
                    character=character,
                    program="ghost-reaper",
                    server=server,
                    cli=cli,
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


def _parse_mcp_tool_response(resp: dict[str, Any]) -> dict[str, Any]:
    """Decode an MCP tools/call JSON-RPC response, raising GameError on errors."""
    if not isinstance(resp, dict):
        raise GameError(f"Malformed MCP response: {resp!r}")
    if "error" in resp:
        err = resp["error"]
        msg = err.get("message", str(err)) if isinstance(err, dict) else str(err)
        raise GameError(msg, data=resp)

    result = resp.get("result")
    if not isinstance(result, dict):
        return {"raw": resp}

    is_error = bool(result.get("isError"))
    text_parts: list[str] = []
    for item in result.get("content") or []:
        if isinstance(item, dict) and isinstance(item.get("text"), str):
            text_parts.append(item["text"])
    raw_text = "\n".join(text_parts).lstrip("\ufeff").strip()

    parsed: Any = None
    if raw_text:
        try:
            parsed = json.loads(raw_text)
        except json.JSONDecodeError:
            parsed = None

    if is_error:
        msg = raw_text or "MCP tool returned isError=true"
        data: dict[str, Any] = parsed if isinstance(parsed, dict) else {"raw": raw_text}
        if isinstance(parsed, dict) and isinstance(parsed.get("message"), str) and parsed["message"]:
            msg = parsed["message"]
        raise GameError(msg, data=data)

    if isinstance(parsed, dict):
        if "error" in parsed:
            err = parsed["error"]
            msg = err.get("message", str(err)) if isinstance(err, dict) else str(err)
            raise GameError(msg, data=parsed)
        return parsed
    if raw_text:
        return {"raw": raw_text}
    return result


class GhostSession:
    """Persistent MCP stdio session (`mcp --reuse-connections`) for low-latency Loop 1 calls."""

    def __init__(
        self,
        *,
        character: str | None = None,
        program: str | None = None,
        server: str | None = None,
        cli: str | None = None,
        init_timeout: float = 10.0,
    ) -> None:
        self._character = character
        self._server = server
        self._cli = cli
        self._init_timeout = init_timeout
        cli_path = resolve_cli(server=server, cli=cli)
        self._cli_path = cli_path
        cache_key = (str(cli_path), (character or "").strip().lower())
        self._program = (
            program
            or os.environ.get("GHOSTPROTOCOL_PROGRAM")
            or os.environ.get("ARMYOFONE_PROGRAM")
            or _RESOLVED_PROGRAM_CACHE.get(cache_key)
            or "ghost-reaper"
        )
        self._proc: subprocess.Popen[str] | None = None
        self._queue: queue.Queue[str | None] = queue.Queue()
        self._reader: threading.Thread | None = None
        self._next_id = 1
        self._lock = threading.Lock()
        self.transport = "cli"

    def start(self) -> GhostSession:
        cmd = [str(self._cli_path), "--program", self._program, "mcp", "--reuse-connections"]
        try:
            self._proc = subprocess.Popen(
                cmd,
                stdin=subprocess.PIPE,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                text=True,
                bufsize=1,
            )
            self._queue = queue.Queue()
            self._reader = threading.Thread(target=self._reader_loop, daemon=True)
            self._reader.start()
            self._rpc(
                "initialize",
                {
                    "protocolVersion": "2024-11-05",
                    "capabilities": {},
                    "clientInfo": {"name": "ghost-reaper-loop1", "version": "1.0"},
                },
                timeout=self._init_timeout,
            )
            self._notify("notifications/initialized", {})
            self.transport = "mcp_reuse"
        except Exception:
            self.close()
            self.transport = "cli"
        return self

    def __enter__(self) -> GhostSession:
        return self.start()

    def close(self) -> None:
        proc = self._proc
        self._proc = None
        if proc is not None:
            try:
                if proc.stdin:
                    proc.stdin.close()
            except Exception:
                pass
            try:
                proc.terminate()
                proc.wait(timeout=2.0)
            except Exception:
                try:
                    proc.kill()
                except Exception:
                    pass

    def __exit__(self, *exc_info: Any) -> None:
        self.close()

    def _reader_loop(self) -> None:
        proc = self._proc
        if proc is None or proc.stdout is None:
            self._queue.put(None)
            return
        try:
            for line in proc.stdout:
                self._queue.put(line)
        except Exception:
            pass
        finally:
            self._queue.put(None)

    def _notify(self, method: str, params: dict[str, Any]) -> None:
        proc = self._proc
        if proc is None or proc.stdin is None or proc.poll() is not None:
            raise RuntimeError("MCP process is not running")
        proc.stdin.write(json.dumps({"jsonrpc": "2.0", "method": method, "params": params}) + "\n")
        proc.stdin.flush()

    def _rpc(self, method: str, params: dict[str, Any], timeout: float) -> dict[str, Any]:
        with self._lock:
            proc = self._proc
            if proc is None or proc.stdin is None or proc.poll() is not None:
                raise RuntimeError("MCP process is not running")
            req_id = self._next_id
            self._next_id += 1
            proc.stdin.write(
                json.dumps({"jsonrpc": "2.0", "id": req_id, "method": method, "params": params}) + "\n"
            )
            proc.stdin.flush()

            end_t = time.monotonic() + timeout
            while True:
                rem = end_t - time.monotonic()
                if rem <= 0:
                    raise TimeoutError(f"Timed out waiting for MCP response to {method}")
                try:
                    line = self._queue.get(timeout=rem)
                except queue.Empty as exc:
                    raise TimeoutError(f"Timed out waiting for MCP response to {method}") from exc
                if line is None:
                    raise RuntimeError("MCP process closed stdout unexpectedly")
                text = line.strip()
                if not text:
                    continue
                try:
                    msg = json.loads(text)
                except json.JSONDecodeError:
                    continue
                if isinstance(msg, dict) and msg.get("id") == req_id:
                    return msg

    def call(
        self,
        command: str,
        arguments: dict[str, Any] | None = None,
        *,
        character: str | None = None,
        timeout: float = 20.0,
    ) -> dict[str, Any]:
        eff_char = character or self._character
        if self._proc is None or self._proc.poll() is not None:
            self.transport = "cli"
            return call(
                command,
                arguments,
                character=eff_char,
                program=self._program,
                server=self._server,
                cli=self._cli,
                timeout=timeout,
            )

        args = dict(arguments or {})
        if eff_char and "character" not in args:
            args["character"] = eff_char
        try:
            resp = self._rpc("tools/call", {"name": command, "arguments": args}, timeout=timeout)
        except GameError:
            raise
        except Exception:
            self.close()
            self.transport = "cli"
            return call(
                command,
                arguments,
                character=eff_char,
                program=self._program,
                server=self._server,
                cli=self._cli,
                timeout=timeout,
            )
        return _parse_mcp_tool_response(resp)


ZERO_FLIGHT_INPUT: dict[str, float] = {
    "pitch": 0.0,
    "yaw": 0.0,
    "roll": 0.0,
    "horizontal_strafe": 0.0,
    "vertical_strafe": 0.0,
    "brake": 0.0,
}


def is_throttle_error(exc: Exception) -> bool:
    """Return True if an exception represents a server ThrottleGeneric cooldown."""
    return "throttlegeneric" in str(exc).lower()


def safe_stop(
    call_fn: Any,
    *,
    retries: int = 2,
    wait_s: float = 1.5,
) -> bool:
    """Zero flight inputs and call `stop()`, tolerating ThrottleGeneric cooldowns."""
    try:
        call_fn("set_flight_input", ZERO_FLIGHT_INPUT)
    except GameError:
        pass
    attempts = max(1, int(retries))
    for i in range(attempts):
        try:
            call_fn("stop")
            return True
        except GameError as exc:
            if is_throttle_error(exc) and i + 1 < attempts:
                time.sleep(wait_s)
                continue
            return False
    return False


def refuel_from_cargo(
    call_fn: Any,
    *,
    chunk_kg: int = 450,
    max_calls: int = 12,
) -> dict[str, Any]:
    """Load fuel from cargo stacks using explicit positive integer `amount` per `item_id`."""
    try:
        vit = call_fn("get_vitals") or {}
    except GameError:
        vit = {}
    before_fuel = float(vit.get("fuel") or 0.0)
    fuel_cap = float(vit.get("fuel_capacity") or 0.0)
    need_kg = (fuel_cap - before_fuel) if fuel_cap > 0 else float(chunk_kg)
    if fuel_cap > 0 and need_kg < 1.0:
        return {"loaded": False, "added_kg": 0.0, "calls": 0, "method": None}

    cargo = call_fn("list_cargo") or {}
    items = cargo.get("items") if isinstance(cargo, dict) else None
    if not isinstance(items, list):
        return {"loaded": False, "added_kg": 0.0, "calls": 0, "method": None}

    fuel_stacks = [
        it
        for it in items
        if isinstance(it, dict)
        and (it.get("is_fuel") or it.get("fuel"))
        and it.get("item_id") is not None
        and float(it.get("quantity") or 0.0) >= 1.0
    ]
    if not fuel_stacks:
        return {"loaded": False, "added_kg": 0.0, "calls": 0, "method": None}

    calls_made = 0
    total_added = 0.0
    max_chunk = max(1, int(chunk_kg))
    last_item_id: int | str | None = None

    for it in fuel_stacks:
        qty_left = int(float(it.get("quantity") or 0.0))
        iid = it["item_id"]
        while qty_left >= 1 and calls_made < max_calls:
            if fuel_cap > 0 and need_kg < 1.0:
                break
            amt = min(qty_left, max_chunk)
            if fuel_cap > 0:
                amt = min(amt, max(1, int(need_kg)))
            if amt < 1:
                break
            try:
                res = call_fn("refuel", {"item_id": iid, "amount": int(amt)})
            except GameError:
                break
            calls_made += 1
            last_item_id = iid
            reported = res.get("amount") if isinstance(res, dict) else None
            if reported is not None and float(reported) > 0.0:
                added = float(reported)
            else:
                try:
                    now_fuel = float((call_fn("get_vitals") or {}).get("fuel") or before_fuel)
                except GameError:
                    now_fuel = before_fuel + total_added
                added = max(0.0, now_fuel - (before_fuel + total_added))
            if added <= 0.0:
                break
            total_added += added
            qty_left -= max(1, int(added))
            if fuel_cap > 0:
                need_kg = max(0.0, fuel_cap - (before_fuel + total_added))
        if fuel_cap > 0 and need_kg < 1.0:
            break
        if calls_made >= max_calls:
            break

    return {
        "loaded": total_added > 0.0,
        "added_kg": round(total_added, 2),
        "calls": calls_made,
        "item_id": last_item_id if total_added > 0.0 else None,
        "method": "item_id" if total_added > 0.0 else None,
    }


def _clamp(val: float, lo: float = -1.0, hi: float = 1.0) -> float:
    return max(lo, min(hi, float(val)))


def turret_alignment_dot(facing: str | None, dir_res: dict[str, Any]) -> float:
    """Return cosine similarity between a turret's hull facing normal and target direction."""
    ahead = float(dir_res.get("ahead") or 0.0)
    right = float(dir_res.get("right") or 0.0)
    up = float(dir_res.get("up") or 0.0)
    f = (facing or "y+").strip().lower()
    if f == "y-":
        return -ahead
    if f == "x+":
        return right
    if f == "x-":
        return -right
    if f == "up":
        return up
    if f == "down":
        return -up
    return ahead


def turret_alignment_input(facing: str | None, dir_res: dict[str, Any]) -> dict[str, float]:
    """Compute manual `set_flight_input` axes to rotate `facing` normal onto the target."""
    ahead = float(dir_res.get("ahead") or 0.0)
    right = float(dir_res.get("right") or 0.0)
    up = float(dir_res.get("up") or 0.0)
    out = dict(ZERO_FLIGHT_INPUT)
    f = (facing or "y+").strip().lower()

    if f == "y-":
        out["yaw"] = 1.0 if (ahead > 0.85 and abs(right) < 0.25) else _clamp(right * 2.0)
        out["pitch"] = _clamp(up * 2.0)
    elif f == "x+":
        out["yaw"] = 1.0 if (right < -0.5 and abs(ahead) < 0.25) else _clamp(ahead * 2.0)
        out["pitch"] = 0.0
        if abs(up) > 0.20:
            out["roll"] = _clamp(-up * 2.0)
    elif f == "x-":
        out["yaw"] = -1.0 if (right > 0.5 and abs(ahead) < 0.25) else _clamp(-ahead * 2.0)
        out["pitch"] = 0.0
        if abs(up) > 0.20:
            out["roll"] = _clamp(up * 2.0)
    elif f == "up":
        out["pitch"] = 1.0 if (up < -0.5 and abs(ahead) < 0.25) else _clamp(ahead * 2.0)
        out["yaw"] = _clamp(-right * 1.5)
    elif f == "down":
        out["pitch"] = -1.0 if (up > 0.5 and abs(ahead) < 0.25) else _clamp(-ahead * 2.0)
        out["yaw"] = _clamp(-right * 1.5)
    else:
        out["yaw"] = -1.0 if (ahead < -0.85 and abs(right) < 0.25) else _clamp(-right * 2.0)
        out["pitch"] = _clamp(-up * 2.0)
    return out


def is_unknown_piloted_player(
    ship: dict[str, Any],
    *,
    character: str | None = None,
    self_owner_id: int | str | None = None,
) -> bool:
    """Return True if a `list_ships` entry represents a non-friendly piloted player ship.

    Empty unpiloted assemblies (missing `pilot_name`/`pilot_id` and null `iff`),
    NPCs, friendly-IFF ships, and your own ships are excluded to avoid depot false positives.
    """
    if not isinstance(ship, dict):
        return False
    if ship.get("npc") or ship.get("is_npc"):
        return False
    iff = str(ship.get("iff") or "").strip().lower()
    if iff == "friendly":
        return False

    owner_id = str(ship.get("owner_id") or "").strip()
    pilot_id = str(ship.get("pilot_id") or "").strip()
    owner_name = str(ship.get("owner_name") or "").strip()
    pilot_name = str(ship.get("pilot_name") or "").strip()

    char_low = (character or "").strip().lower()
    if char_low and (owner_name.lower() == char_low or pilot_name.lower() == char_low):
        return False

    self_id_str = str(self_owner_id).strip() if self_owner_id is not None else ""
    if self_id_str and self_id_str != "0" and (owner_id == self_id_str or pilot_id == self_id_str):
        return False

    # Cycle 8 `list_ships` only populates `speed` for your own ships.
    if ship.get("speed") is not None and owner_id not in ("", "0", "None"):
        return False

    if iff == "unfriendly":
        return True
    has_pilot = bool(pilot_name) or (pilot_id not in ("", "0", "None"))
    return has_pilot


class PlayerApproachTracker:
    """Track distance deltas on unknown piloted player ships to catch creeping contacts."""

    def __init__(self) -> None:
        self._samples: dict[str, tuple[float, float]] = {}

    def check_ships(
        self,
        ships: list[dict[str, Any]],
        *,
        character: str | None = None,
        self_owner_id: int | str | None = None,
        player_abort_m: float = 100_000.0,
        player_closing_m: float = 250_000.0,
        closing_mps: float = 25.0,
        min_delta_m: float = 1000.0,
        now: float | None = None,
    ) -> str | None:
        ts = time.monotonic() if now is None else float(now)
        seen: set[str] = set()
        alert: str | None = None

        for s in ships:
            if not is_unknown_piloted_player(s, character=character, self_owner_id=self_owner_id):
                continue
            bid = str(s.get("ball_id") or "").strip()
            if not bid:
                continue
            seen.add(bid)
            dist = float(s.get("distance") or 0.0)
            iff = str(s.get("iff") or "").strip().lower()
            is_closing = False
            rate = 0.0

            prev = self._samples.get(bid)
            if prev is not None:
                prev_dist, prev_ts = prev
                dt = ts - prev_ts
                if 0.5 <= dt <= 30.0:
                    delta = prev_dist - dist
                    rate = delta / dt
                    if delta >= min_delta_m and rate >= closing_mps:
                        is_closing = True
            self._samples[bid] = (dist, ts)

            if alert is not None:
                continue
            triggered = False
            if iff == "unfriendly":
                triggered = True
            elif player_abort_m > 0 and 0 < dist < player_abort_m:
                triggered = True
            elif player_closing_m > 0 and 0 < dist < player_closing_m and is_closing:
                triggered = True

            if triggered:
                pilot = str(s.get("pilot_name") or "").strip() or "unknown pilot"
                tname = str(s.get("type_name") or "Ship").strip()
                suffix = f" (closing {rate:.0f} m/s)" if is_closing else ""
                alert = f"player_threat: {pilot} ({tname}, {bid}) at {dist:.0f} m{suffix}"

        for bid in list(self._samples):
            if bid not in seen:
                del self._samples[bid]
        return alert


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
