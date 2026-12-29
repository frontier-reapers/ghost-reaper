# Ghost Reaper

**Ghost Reaper** is a local web dashboard, shared SQLite long-term memory notebook, and optional local CLI agent runner for **EVE Frontier**. It monitors your running EVE Frontier characters side by side in your browser, indexes discovered systems and structures locally, and lets you launch and monitor local coding-agent CLIs against your fleet.

- **Repository:** https://github.com/frontier-reapers/ghost-reaper
- **Releases:** https://github.com/frontier-reapers/ghost-reaper/releases

![Ghost Reaper Fleet Telemetry Dashboard](docs/images/dashboard-screenshot.jpg)

---

## Security, Privacy & Data Flows

Ghost Reaper separates **local telemetry/memory** from **optional agent execution**:

### 1. Local Telemetry & Shared Memory (No External Uploads)
- **Loopback-only HTTP server:** Refuses non-loopback `--host` bindings and enforces loopback `RemoteAddr`, strict `Host` + port allowlisting, `Origin`/`Sec-Fetch-Site` checks, and CSRF guards across all routes (`http://127.0.0.1:8787` by default).
- **Local storage permissions:** Stores SQLite state (`memory.db`) and run transcripts (`run-logs/*.jsonl`) inside `0700` directories with `0600` file permissions on Unix.
- **No telemetry uploads:** Telemetry polling only invokes EVE Frontier's official local **Ghost Protocol** (formerly **ARMY OF ONE**) CLI (`ghostprotocol` / `armyofone` / `swarm`) and writes to your local SQLite database.
- **Optional read-only release update check:** Every 4 hours (and on manual **CHECK**), Ghost Reaper queries `https://api.github.com/repos/frontier-reapers/ghost-reaper/releases/latest` (sending only a `ghost-reaper/<version>` `User-Agent`; no game, telemetry, or SQLite data is transmitted). Pass `--no-update-check` to disable it.

### 2. Agent Runner & External MCPs (Operator-Configured Destinations)
- **External model CLIs:** When you launch a run in the **AGENT RUNNER** tab, Ghost Reaper spawns your locally installed CLI (`agy`, `pi`, `gemini`, `codex`, `claude`, `opencode`, or `grok`). Those CLIs send prompts, working-directory context, and tool outputs to whichever model provider/API you configured them with.
- **User-configured MCP servers:** Any servers you add in the **MCPS** tab (local stdio commands or remote HTTP/SSE endpoints) are injected into launched runs. Stored `env` values, `headers`, and sensitive URL query/password parameters are masked (`••••••••`) in API responses and UI forms.
- **Opt-in permission bypass:** Per-run `skip_permissions` flags (`--dangerously-skip-permissions`, `--approval-mode=yolo`, etc.) allow unattended tool execution without interactive prompts. Only enable this when you trust the prompt, workspace, and MCP servers.
- **Local run transcripts:** Run streams are logged as JSONL files under `<db-dir>/run-logs/<run-id>.jsonl` (`0600` permissions; e.g., `%APPDATA%\ghost-reaper\run-logs\` or `./data/run-logs/`). Inspect or delete files in that folder at any time to purge conversation transcripts.

### 3. Pairing Scopes & In-Game Control
- **No passwords or seed phrases:** Ghost Reaper never asks for or stores game passwords or private keys. Keys stay inside EVE Frontier's own local Ghost Protocol / ARMY OF ONE registry.
- **Why full scopes (including `wallet`) are requested:** Clicking **PAIR** (or **RE-PAIR**) requests `observe,nav,cargo,player,ship,combat,fleet,industry,build,character,social,ui,wallet`. The `wallet` scope allows headless/windowless game clients to sign ship power-on and on-chain in-space actions programmatically; all other scopes enable telemetry, flight, cargo, industry, and combat automation.
- **Explicit consent & revocation:** Pairing always opens an **Allow / Deny** dialog inside EVE Frontier. Use **DISCONNECT** in the dashboard to pause Ghost Reaper telemetry locally, and revoke access permanently at any time inside EVE Frontier under **Settings → GHOST PROTOCOL** (or **ARMY OF ONE / External Programs**).

---

## Supported Platforms

- **Windows (64-bit):** Primary tested platform.
- **macOS & Linux / Wine:** Community/best-effort builds are provided, but runtime behavior and native tray/pairing flows are not actively tested on macOS or Linux.

---

## Quick Start

### Step 1 — Enable External Programs in EVE Frontier

1. Open **EVE Frontier** and log into one or more characters.
2. Go to **Settings → GHOST PROTOCOL** (or **ARMY OF ONE / External Programs**) and turn on **Allow external programs**.

### Step 2 — Download Ghost Reaper (or Run from Source)

Download the binary for your OS plus `SHA256SUMS.txt` and `SHA3-256SUMS.txt` from the GitHub **Releases** page into the same folder:

- **Windows (64-bit):** `ghost-reaper-windows-amd64.exe`
- **macOS (Intel build; also runs on Apple Silicon via Rosetta 2, best-effort):** `ghost-reaper-darwin-amd64`
- **Linux (x86_64, best-effort):** `ghost-reaper-linux-amd64`
- **Linux (ARM64, best-effort):** `ghost-reaper-linux-arm64`

*(Or clone this repo and run from source with Go 1.27.5+; see [Building from Source](#building-from-source).)*

### Step 3 — Verify Your Download & Provenance

> [!IMPORTANT]
> Confirm both **SHA-256** and **SHA3-256** hashes match `SHA256SUMS.txt` and `SHA3-256SUMS.txt` before running, and optionally verify the GitHub SLSA build provenance attestation. If any check fails, delete the file.

**Windows (PowerShell):**
```powershell
cd "$env:USERPROFILE\Downloads"
Get-FileHash .\ghost-reaper-windows-amd64.exe -Algorithm SHA256
Get-Content .\SHA256SUMS.txt | Select-String "ghost-reaper-windows-amd64.exe"
python -c "import hashlib; print(hashlib.sha3_256(open('ghost-reaper-windows-amd64.exe','rb').read()).hexdigest())"
Get-Content .\SHA3-256SUMS.txt | Select-String "ghost-reaper-windows-amd64.exe"
```

**macOS / Linux:**
```bash
# macOS
shasum -a 256 ghost-reaper-darwin-amd64 && grep ghost-reaper-darwin-amd64 SHA256SUMS.txt
openssl dgst -sha3-256 ghost-reaper-darwin-amd64 && grep ghost-reaper-darwin-amd64 SHA3-256SUMS.txt

# Linux
sha256sum --ignore-missing -c SHA256SUMS.txt
openssl dgst -sha3-256 ghost-reaper-linux-amd64 && grep ghost-reaper-linux-amd64 SHA3-256SUMS.txt
```

**Verify GitHub SLSA Build Provenance (with [GitHub CLI](https://cli.github.com/)):**
```bash
gh attestation verify ./ghost-reaper-windows-amd64.exe --repo Scetrov/ghost-reaper
```

### Step 4 — Start Ghost Reaper

- **Windows:** Double-click `ghost-reaper-windows-amd64.exe` (if SmartScreen prompts for an unsigned binary, verify hashes/provenance first, then click **More info → Run anyway**).
- **macOS / Linux:**
  ```bash
  binary=./ghost-reaper-darwin-amd64   # use ./ghost-reaper-linux-amd64 on Linux
  chmod +x "$binary"
  "$binary"
  ```
  *(On macOS, Gatekeeper will prompt for unsigned binaries under **System Settings → Privacy & Security**.)*

Ghost Reaper starts at **http://127.0.0.1:8787**, opens your browser, and adds a tray/menu bar icon (**Open Dashboard**, **Poll Telemetry Now**, **Quit**). It defaults to `stillness` (falling back to `liminality` if `stillness` has no CLI installed); if you play on the `liminality` test server, launch with `--server liminality` (or set `EVE_FRONTIER_SERVER=liminality` / `--cli` / `GHOSTPROTOCOL_CLI` / `ARMYOFONE_CLI`). Ghost Reaper automatically propagates the active server and resolved CLI path (`EVE_FRONTIER_SERVER`, `GHOSTPROTOCOL_CLI`, `ARMYOFONE_CLI`) to all Agent Runner subprocesses and exposes them on `/api/overview`.

**Linux (Wine / Proton):** Run Ghost Reaper as the same Linux user as EVE Frontier. It locates the Windows CLI and uses the running game’s Wine/Proton runtime and prefix, including for managed MCP and Agent Runner commands. You normally don’t need a wrapper or `WINEPREFIX`. For a custom installation, `--cli /path/to/ghostprotocol.exe` overrides the binary, and `GHOSTPROTOCOL_WINE=/path/to/wine` overrides the Wine executable. `/api/overview` reports the managed launcher path while the dashboard is running.

### Step 5 — Pair Your Characters

Before clicking **PAIR**, verify you are ready to grant the full Ghost Protocol scopes (including `wallet` for headless ship power-on and agent actions):

1. Under **LIVE CHARACTERS**, unpaired characters show a **`NOT PAIRED`** badge and a **`PAIR`** button.
2. Click **`PAIR`**, then switch to that EVE Frontier window and click **Allow** on the pairing popup.
3. The card updates to **`PAIRED`** (or red **`TOO FEW SCOPES`** if paired with fewer permissions than required) and begins streaming telemetry, showing **`RE-PAIR`** and **`DISCONNECT`** actions.

> [!TIP]
> Denying or closing the in-game popup triggers a ~3-minute cooldown; the card displays a live countdown timer until pairing is available again.

---

## Using the Dashboard

- **LIVE CHARACTERS:** Real-time bars for Hull, Fuel, Capacitor, Power, Cargo, and Shell Vitality, plus status badges (`ONLINE`, `BERTHED`, `POWERED` / `POWER OFF`, `MODE`, `WARP SCRAMBLED`, `HOSTILE`, thermal state), **`PAIR` / `RE-PAIR` / `DISCONNECT`**, and **`INSPECT MODULES & CARGO`**.
- **OBJECTIVES:** Fleet-wide and character-scoped objectives read by agent skills and the runner.
- **SHARED MEMORY:** Persistent SQLite notebook shared across characters and scripts (`intel`, `threat`, `infrastructure`, `goal`, `fact`, `incident`, `note`) with search, category filtering, edit, and delete.
- **GALACTIC INTEL:** Auto-indexed solar systems (resources, infestation, crude, composition) and structures.
- **STATISTICS:** Per-character and fleet lifetime metrics (combat, mining, manufacturing, exploration, playtime, token usage).
- **EVENT FEED:** UTC-timestamped audit timeline of connections, system jumps, pairing results, and alerts.
- **SKILLS:** Use **New Skill** to save instructions locally without signing in. Then preview the saved skill and optionally post a copy to Reapers Arsenal. You can also browse, preview and install catalog skills, or update Arsenal entries you own.
- **MCPS:** Connect **Reapers Arsenal MCP** via OAuth to automatically inject Arsenal intel tools into every agent run, and manage additional local stdio or remote HTTP/SSE MCP servers (stored secrets are masked in UI/API responses).
- **AGENT RUNNER:** Auto-detects local CLI agents (`agy`, `pi`, `gemini`, `codex`, `claude`, `opencode`, `grok`), manages saved prompt presets, supports per-run unattended permission bypass, enforces single-writer character safety, and streams live normalized or raw NDJSON output.

**Arsenal setup.** Skills and Reapers Arsenal MCP default to `https://arsenal-dev.reapers.win`. Set `GHOST_REAPER_ARSENAL_ORIGIN` to another Arsenal HTTPS origin before launching Ghost Reaper to use a different deployment. In **SKILLS**, **Connect to Arsenal** requests `skills:read` and `skills:write` (or use **Enable Arsenal publishing** to upgrade a read-only grant). In **MCPS**, **Connect Reapers Arsenal MCP** requests `mcp:read` and `mcp:write` for `<origin>/api/mcp` and proxies requests through Ghost Reaper's authenticated loopback endpoint (`/mcp/reapers-arsenal`), injecting `reapers-arsenal` into every Agent Runner session with automatic token refresh (add a custom `reapers-arsenal` entry to override or suppress it). Arsenal handles sign-in, character selection and consent; posting skills requires contributor access. Ghost Reaper keeps tokens in server memory; connect again after restarting. Disconnect attempts to revoke the active grant; you can also revoke it in Arsenal under **Account → Connections**.

**Local installs.** Ghost Reaper writes `.agents/skills/<id>/SKILL.md` under the directory it was launched from, the default Agent Runner workspace. Start a new run there or in a project subdirectory with a runner that discovers `.agents/skills` (such as Pi). Install only skills you trust: the Markdown can give instructions to agents. Saving or installing never fetches linked repositories, overwrites existing skills, or publishes anything. Authoring also writes a `.ghost-reaper.json` metadata file beside `SKILL.md` so the dashboard can preview and post the saved skill later. Posting creates a copy on Arsenal, and a remote edit does not change the local file.

---

## Where Is My Data Stored & Backups

- **Windows (Go binary):** `%APPDATA%\ghost-reaper\memory.db` (logs in `%APPDATA%\ghost-reaper\run-logs\`)
- **macOS (Go binary):** `~/Library/Application Support/ghost-reaper/memory.db`
- **Linux (Go binary):** `~/.config/ghost-reaper/memory.db`
- **Inside a repo checkout (when `AGENTS.md` is present, and Python skill scripts):** `./data/memory.db` (logs in `./data/run-logs/`)

> [!WARNING]
> Ghost Reaper uses SQLite **WAL mode** (`memory.db-wal` / `memory.db-shm`). Copying `memory.db` alone while Ghost Reaper is running can omit recent committed writes.

Create a consistent online backup at any time using:

```bash
ghost-reaper backup ./memory-backup.db
```

*(Pass `--overwrite` to replace an existing destination, or cleanly stop Ghost Reaper before copying `memory.db` manually.)*

---

## Advanced / Developer Usage

### Go Binary CLI Options

```bash
# Serve against 'liminality' on a custom loopback port or with an explicit CLI path
ghost-reaper serve --server liminality --port 8787
ghost-reaper serve --cli "/path/to/ghostprotocol" --program ghost-reaper

# Run headless (no tray icon, do not auto-open browser)
ghost-reaper serve --no-tray --no-open

# Disable periodic 4-hour GitHub release update checks
ghost-reaper serve --no-update-check

# Consistent online SQLite backup (WAL-safe)
ghost-reaper backup ./backups/memory-snapshot.db

# Check version
ghost-reaper --version

# Write or query shared memory (flags must come BEFORE positional arguments)
ghost-reaper remember --category intel --tags "mining,silicate" "System Intel" "Plentiful silicate asteroids"
ghost-reaper recall --query "silicate"
```

> [!NOTE]
> Release Windows binaries are built with `-H=windowsgui` (no console window), so CLI stdout (`--version`, `backup`, `remember`, `recall`) does not print in PowerShell/cmd. Build without `-H=windowsgui` when you need terminal output on Windows.

### Building & Testing from Source

Requires **Go 1.27.5+** and **Python 3** with **`pytest`** (`pip install pytest`) for the Python test suite:

```bash
# Run from source
go run ./cmd/ghost-reaper serve --host 127.0.0.1 --port 8787 --no-tray --no-open

# Run Go vet, Go tests, and full Python test suite (8 tests via pytest)
go vet ./...
go test -count=1 ./...
python -m pytest -q

# Windows (PowerShell) — console build (add -ldflags="-s -w -H=windowsgui" for windowless tray mode)
go build -o ghost-reaper.exe ./cmd/ghost-reaper
```

*(On Linux/macOS with `bash` and `python3`, `./scripts/build.sh` builds target binaries plus `SHA256SUMS.txt` and `SHA3-256SUMS.txt` into `dist/`.)*
