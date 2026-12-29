---
name: pilot
description: Loop 1 (System Zero) real-time Python automation scripts for EVE Frontier via the ARMY OF ONE CLI (`armyofone.exe`). Use for ship power-up, module management, system scouting, mining, and flight control loops.
---

# EVE Frontier Pilot (Loop 1 — System Zero)

Python scripts that call the local `armyofone.exe` CLI (`call-json` and `events`) directly so real-time loops run in code rather than manual agent turns.

## Objectives First

Before dispatching flight, mining, or scouting loops for `<CHARACTER>`, read open fleet-wide and character-specific objectives from `data/memory.db` (see the `objectives` skill):

```bash
python .agents/skills/objectives/scripts/objectives.py list --character "<CHARACTER>"
```

Execute open database objectives first (updating `status`/`notes` as you progress), and fall back to active in-game objectives (`list_objectives`, `list_markers`, `get_guidance`) when none are open.

## Scripts

- `scripts/aoo.py`: Thin Python client for Ghost Protocol / ARMY OF ONE (`GhostSession`, `call()`, `stream_events()`, `resolve_cli()`, `iter_core_modules()`, `safe_stop()`, and `refuel_from_cargo()`).
  ```python
  import sys; sys.path.insert(0, ".agents/skills/pilot/scripts")
  import aoo
  with aoo.GhostSession(character="<CHARACTER>", program="ghost-reaper") as s:
      state = s.call("get_ship_state")
  ```
  Respects `--cli`/`--server`/`--resolve-cli`, `GHOSTPROTOCOL_CLI`/`ARMYOFONE_CLI`, `GHOSTPROTOCOL_PROGRAM`/`ARMYOFONE_PROGRAM` (auto-selecting `ghost-reaper` if multiple programs are paired and `--program` was omitted), `EVE_FRONTIER_SERVER` (default `stillness`, falling back to `liminality`), running dashboard `/api/overview` (with `--resolve-cli`), client API registry JSONs (`FRONTIER_CLIENT_API_REGISTRY` or `%LOCALAPPDATA%\frontier-client-api\registry`), and `PATH`; auto-resolves native Windows (`C:\CCP\EVE Frontier\<server>\bin64\ghostprotocol.exe` / `armyofone.exe` / `swarm.exe`), macOS, WSL, and Wine paths.
- `scripts/power_up.py`: Powers on the ship (retrying through post-spawn network sync), brings the generator and core modules online in dependency order (skipping headlights unless `--include-headlights` is passed), loads any lens in cargo into the `Cutting Laser`, and prints ship readiness plus `temperature` and `shell_vitality`.
- `scripts/loot_wrecks.py`: Guarded Loop 1 wreck/container sweeper (`GhostSession`, dual 45 km 3D NPC ship+wreck gates, immediate escape-hop on `hostile_alert`, `--mode leap|sublight`, `--keep`/`--exclude`, `--visited-file`, dynamic Leap timeout, close-in retry on `too_far`).
- `scripts/print_chain.py`: Sequential printer/processor runner via `GhostSession` with `--item-ids` (for dual-input `recipe_id: 69`) and `--max-internal-k` thermal abort guard.
- `scripts/scout_system.py`: Runs a fast tactical recon snapshot of the current solar system, ship vitals/cargo, nearby objects, structures, gates, and sites.
- `scripts/leap_to.py`: Loop 1 multi-hop `Leap` transit controller with pre-flight `Leap` + `Leap Booster` readiness validation (exiting code `2` on Solo/Alone Spawn or unboosted hulls so you never accidentally slowboat), `inflight` view setup, alignment, `look_around` obstacle avoidance, capacitor reserve floor (`--cap-floor-gj` / `--cap-resume-gj`), fuel safety floor (`--fuel-floor`, warning below 15% per the `fuel` skill), hostile abort guard, and `--allow-overheated` thermal evacuation override.
- `scripts/sync_galactic_intel.py`: Persists current-system telemetry, orbitals/locations, orbital-attributed resources, NPC sightings, structures, any sighted Rifts, and all visible star-map systems (`list_known_systems`, `get_map_info`, `get_system_map`) into `data/memory.db`.
- `scripts/intel.py`: Query and record structured Galactic Intel (`summary`, paginated/filterable/sortable `list` across `systems|orbitals|resources|npcs|rifts|structures|safety`, `record-orbital`, `record-resource`, `record-npc`, `record-rift`, and `set-safety`).
- `scripts/activity.py`: Set, mark idle, inspect, or clear prominent per-rider activity text on the Ghost Reaper dashboard (`set`, `idle`, `clear`, `show`).
- `scripts/alerts.py`: Inspect, acknowledge, release, and configure Ghost Reaper imperative alerts (`status`, `ack`, `release`, `config --auto-steer on|off`).
- `scripts/memory.py`: Read, search, create/upsert, update, and delete shared MemoryDB entries (`list`, `get`, `add`/`upsert`, `update`, `delete`) with automatic UTC timestamps and schema validation.
- `scripts/fleet_explore.py`: Runs parallel control verification, optional flight-pulse test, and system recon across all connected characters, persisting discovered system intel into `data/memory.db`.

## Usage

```bash
# Resolve the active Ghost Protocol / ARMY OF ONE executable path (pass --server liminality to force test server)
python .agents/skills/pilot/scripts/aoo.py --resolve-cli

# Direct command call (pass --program or set ARMYOFONE_PROGRAM when multiple programs are paired)
python .agents/skills/pilot/scripts/aoo.py --character "<CHARACTER>" --program ghost-reaper get_ship_state

# Power up a ship and online core modules
python .agents/skills/pilot/scripts/power_up.py --character "<CHARACTER>" --program ghost-reaper --max-wait 300 --poll-interval 20

# Multi-hop Leap transit to an object or coordinates
python .agents/skills/pilot/scripts/leap_to.py --character "<CHARACTER>" --program ghost-reaper --ball-id "<BALL_ID>" --final-distance 750

# Scout the current system & sync star-map intel
python .agents/skills/pilot/scripts/scout_system.py --character "<CHARACTER>" --program ghost-reaper
python .agents/skills/pilot/scripts/sync_galactic_intel.py --character "<CHARACTER>" --program ghost-reaper

# Query & record Galactic Intel (orbitals, resources, NPCs, rifts, safety)
python .agents/skills/pilot/scripts/intel.py summary
python .agents/skills/pilot/scripts/intel.py list rifts --status active
python .agents/skills/pilot/scripts/intel.py list resources --system "<SYSTEM_ID>" --sort observed_count --dir desc
python .agents/skills/pilot/scripts/intel.py set-safety --type orbital --id "<ORBITAL_ID>" --safety dangerous --notes "Hostile drone patrol"

# Parallel fleet recon across all connected clients
python .agents/skills/pilot/scripts/fleet_explore.py --program ghost-reaper --no-flight

# Report prominent rider activity status to the dashboard
python .agents/skills/pilot/scripts/activity.py set --character "<CHARACTER>" --text "Mining for Bitumen to build a Doblidoo"
python .agents/skills/pilot/scripts/activity.py idle --character "<CHARACTER>"

# Manage imperative alert leases when handling an alert steering command
python .agents/skills/pilot/scripts/alerts.py ack --character "<CHARACTER>" --hazard combat --ttl 180 --note "Engaging hostiles"
python .agents/skills/pilot/scripts/alerts.py release --character "<CHARACTER>" --hazard all

# Read and record shared MemoryDB entries
python .agents/skills/pilot/scripts/memory.py list --limit 10
python .agents/skills/pilot/scripts/memory.py get --key "status:<CHARACTER>:summary"
python .agents/skills/pilot/scripts/memory.py add --category note --key "status:<CHARACTER>:summary" --title "Status update" --content "..." --character "<CHARACTER>"
```

## Cycle 8 Scanning, Casting & Client Diagnostics

- **`leap_to.py` edge cases:**
  - `leap_to.py` checks pre-flight (`list_modules`) that both `Leap` and at least one `Leap Booster` are fitted and online whenever `distance > --stop-distance`, exiting with code `2` (`missing_leap_boosters` / `leap_boosters_offline` / `no_leap_module` / `leap_offline`) without moving on Solo/Alone Spawn or unboosted hulls. Never bypass this abort with raw `fly_to` + long `schedule` slowboats — check `sublight_transit.py --eta-check-only`, fit `Leap Booster`s on `facing: "y-"`, use local rocks/docks (`Supply Station` / `Access Dock`), or respawn at a Crèche Public Spawn.
  - If resting at `distance == 0 m` against an asteroid or structure that blocks sightline to the target, `fly_to` `~1.5 km` laterally clear (`go_around=false`) before invoking `leap_to.py`.
  - `leap_to.py` aborts immediately whenever any ship has `targeting_me: true` (including out-of-range pursuers). For emergency combat escape under lock, check `get_cast_status()` and call `cast_abort()` first if `set_throttle`/`set_flight_input` fails with `commands_suppressed`/`suppressed`, then align directly away (`go_around=false`) and engage `Leap` manually (`set_throttle(fraction=1.0)` + `activate_module`).
  - For Slingshot static casts or tight markers, pass `fly_to(..., distance=10)` (`distance=0` defaults to `500 m`).
- **`Directional Scanner` (`95322`):** Fits on an exterior spot, links to `Gravity Sensor`, and needs no charge. Calling `directional_scan(module_id, scan_id|x,y,z, angle=2.5..45)` emits `object_added` events followed by `scan_finished` (resolved signatures are removed from `list_signatures()`). Use a 6-direction `angle=45.0` sweep (`±X, ±Y, ±Z`) for full-sky local discovery.
- **`Cast Vector Controller` (`99222`) & Emitters (`Cast Torch`/`Lantern`, `99221`):** `install_exterior_module` is asynchronous (`pending: true`) — poll `list_modules()` before `link_module` / `set_module_online`. Check `list_module_links()` to verify linked Emitters before `cast_plot`; preview range, charge, and landing spread without fitted Emitters via `get_cast_quote(target_id, lanterns=N)`. On a 3-section hull, `2× Cast Torch` placed adjacent on `Root 04` can hit `RefuseShipOutsideField` (relocate one to `Utility 01v09`); a Torch stuck `online=False, slot_online=False` also triggers `RefuseShipOutsideField` and clears via `set_module_online(module_id, False)` → `True`. **Always filter out `- S1`/`- S2` stars** (even though `list_cast_targets` labels them `"kind": "site"`) and **verify `get_cast_quote().arrival >= 1.0` plus thermal safety (`temperature_k` / `heat_k < heat_limit_k`)** before committing (`arrival == 0.0` burns fuel and leaves the ship in place).
- **Safe module deactivation & PowerShell 5.1:** `deactivate_module` returns `game_error: not_active` if already stopped — check `active` in `list_modules()` or catch `not_active`. On Windows PowerShell 5.1, run inline Python via `@' ... '@ | python -` (never `python -c "..."` containing `|` or nested quotes).
- **Client hang detection:** Run `armyofone.exe list` to compare `game_tick_at` and `heartbeat`. If `heartbeat` advances while `game_tick_at` remains frozen (`exefile.exe` `Responding: False`, pipe commands returning `pipe_error: timeout`), the game client is deadlocked and must be restarted by the operator.

## Common MCP Argument Cheat-Sheet

Avoid schema/argument retries by checking these exact parameter names:

| Tool | Required / Exact Arguments | Common Mistake to Avoid |
|---|---|---|
| `list_recipes` | `module_id` (optional `recipe_id`, `only_runnable`) | Omitting `module_id` or passing output `type_id` |
| `preview_recipe` | `module_id`, `recipe_id` | Omitting `module_id` |
| `start_job` | `module_id`, `recipe_id`, `runs` (`0` = all covered refine runs), optional `item_ids` | Passing `input_items` instead of `item_ids` |
| `directional_scan` | `module_id`, `scan_id` OR `x, y, z`, `angle` (`2.5..45`) | Passing `direction` |
| `describe_command` | `name` | Passing `command` |
| `set_throttle` | `fraction` (`0.0..1.0`) | Passing `throttle` |
| `list_nearby` | `distance`, optional `group_ids` / `category_ids` | Passing `max_distance` |
| `list_dock_hold` / `get_dock_services` | *(zero arguments while docked)* | Passing `ball_id` |
| `load_charge` | `module_id`, `type_id` | Passing `item_id` instead of `type_id` |
| `list_fit_spots` / `list_exterior_spots` | `item_id` (plus `tipped` on `list_fit_spots`) | Passing `type_id` instead of cargo `item_id`, passing an already-installed `module_id` (must be uninstalled cargo item), or `tip` instead of `tipped` |
| `fly_to` | `ball_id`, `distance` (or `ball_id=0, x, y, z`) | Passing `stop_distance` instead of `distance` |
| `list_cast_targets` | optional `offset` (60/page when `truncated` is true) | Passing `limit` (unknown) or ignoring pagination in crowded systems |
| `get_direction` | `ball_id` | Passing `target_id` instead of `ball_id` |
| `cast_plot` (open-space hop) | `target_id=0`, `distance`, optional absolute world coords `x`, `y`, `z` (omitted = current heading) | Omitting `target_id=0`, passing coordinates as a list, or passing unit vectors (aims at `(0,0,0)` — the Sun!) |
| `link_modules` | `source_id`, `target_id` | Passing `from_module_id` / `to_module_id` |
| `wait_for_event` | `events`, `timeout_s` | Passing `timeout_seconds` |
| `list_nearby` | `distance`, optional `group_ids` / `category_ids` / `skip_group_ids` | Passing `type_ids` or `max_distance` |
| `list_modules()` return | keys are `module_id`, `type_name` | Reading `item_id` instead of `module_id` |
| `intel.py list` | `--system <ID>` | Passing `--system-id` |
| `memory.py get` / `update` | `--id <ID>` or `--key <KEY>` (`add` uses `--content`) | Passing ID positionally or `--body` |
| `aoo.py` Python API | `aoo.GhostSession(...)` and `aoo.call(...)` | Calling `aoo.Client` or `aoo.call_tool` |
| `set_flight_input` | `pitch, yaw, roll, horizontal_strafe, vertical_strafe, brake` | Passing `forward` / `strafe` / `vertical` |
| `look_around` | `directions: "six"` or `"all"` | Passing `"ahead"` |
