---
name: public-spawn
description: >-
  Operate, navigate, merge, fit Leap + Boosters + Thrusters, exit Creche 01, loot Fueling/Access Docks, and transition cleanly to galaxy exploration in a Cycle 8 Public ("Crèche") Spawn in EVE Frontier. Use when spawning or respawning via Public Spawn (method_index: 0), running tutorial objectives (`pilot_your_ship`, `merge_with_creation`, `install_leap_drive`, `leave_creche`, `dock_and_take_sensor`), escaping Crèche 01 geometry without getting wedged, or aligning a merged `Exclave Mobility Extension 01`.
---

# EVE Frontier Public ("Crèche") Spawn Playbook

## 1. Public (Crèche) Spawn vs. Solo ("Alone") Spawn

Choosing **Public Spawn** (`method: "Public Spawn"`, `method_index: 0`) places you inside an enclosed `Creche 01` starter structure (`2.7 K` interior shade, `warp_scrambled: true`) in a fresh single-section starter hull (`Exclave General Root 04`), guided by the 44-step tutorial chain.

| Feature | Public Spawn (`method_index: 0`) | Solo Spawn (`method_index: 1`) |
|---|---|---|
| **Spawn location** | Inside `Creche 01` (`2.7 K` shade, `warp_scrambled: true`) | Open space outside Crèche (`470–708 K` sunlight) |
| **Starting hull** | `1` section (`Exclave General Root 04`, `99225`), `45.0 m/s`, `12.3 m³` `Cargo Blister`, `1× Chipped Lens`, `499.46` fuel | `2` pre-merged sections (`349.8 m³` cargo, `Propulsion Engine R10`, `4× Fuel Bay`) |
| **Companion `Assembly`** | Parked inside `Creche 01` (`Exclave Mobility Extension 01`, `98830`): `349.8 m³` `Cargo Hold`, `Propulsion Engine R10`, `2× Thruster`, `Docking Clamp`, `Capacitor`, **`1× Leap` + `2× Leap Booster`** in cargo | None pre-assigned; extra `Assembly` at guarded `Abandoned Wreck` (`~49 km`) |
| **Tutorial guidance** | Full chain (`pilot_your_ship` → `merge_with_creation` → `install_leap_drive` → `leave_creche` → `dock_and_take_sensor` → `cut_and_refine_debris`); call `restart_tutorial()` if respawning on an existing character | `0 / 0` (`no` tutorial guidance) |
| **Starter docks** | Interior `Fueling Dock` (`97524`, `--lane quay`, refuel only) + exterior `Access Dock`s (`95676`, `1× Gravity Sensor` + `2× Thermal Salve` + `D-Fuel`) | `Supply Station` → `Supply Dock` (`Displacement Shield` + `Anchor`) + `Abandoned Wreck` → `Access Dock` (`2× Thermal Salve` + `Directional Scanner`) |
| **Exit & `Leap` readiness** | Free `Leap` + `2× Leap Booster` (~`2.0–2.5 km/s`) once merged, aligned, and past `Creche 01`'s `~20 km` `Warp Scramble Area Effect` | `0` `Leap Booster`s; must bore `Bloom` and craft boosters (`solo-spawn` skill) |

### Starter Hull Manifest (`Exclave General Root 04`, `type_id: 99225`)
- **Fuel & Cargo:** `1× Fuel Bay` (`95324`, `499.46` capacity, `D-Fuel`), `1× Cargo Blister` (`95315`, `12.3 m³`) holding `1× Chipped Lens` (`99294`, `2.0 m³`).
- **Core Modules (`14` total):** `Emergency Generator` (`95318`, `1.85 MW` / `1.81 MW` effective), `Emergency Processor` (`95486`), `Emergency Printer` (`95302`), `Cutting Laser` (`95317`, `0.05 MW`, `facing: "x-"`), `Command Pod` (`95323`), `Handling Room` (`95303`), `Capacitor` (`95325`, `128.6 MJ`), `Hatch` (`98838`), `CHISTA` (`99274`), `Headlight Controller` (`98613`), `2× Headlight` (`98614`).
- **Free Root Connectors (`4`):** `1` (`y+`, nose), `4` (`up`), `5` (`down`), `6` (`y-`, aft).

---

## 2. Choosing a Safe Crèche Spawn & `restart_tutorial()`

1. **Run pre-respawn hazard check (`respawn` skill):**
   ```bash
   python .agents/skills/pilot/scripts/memory.py list --category intel --q "hazard"
   python .agents/skills/pilot/scripts/intel.py list orbitals --safety dangerous
   ```
   Select an `available: true` **`Public Spawn`** (`method_index: 0`). Prefer cooler `Crèche III` systems (`~277–492 K` exterior) over high-flux `Crèche II` stars (`~747 K` sunlight outside shade); check `intel.py` / `MemoryDB` before picking.
2. **Power up & restore flight control immediately:**
   - Run `python .agents/skills/pilot/scripts/power_up.py --character "<CHARACTER>"` (sets ship power ON, loads `Chipped Lens` into `Cutting Laser`).
   - Call `open_view(view="inflight")` and zero all 6 `set_flight_input` axes (`pitch`, `yaw`, `roll`, `vertical_strafe`, `horizontal_strafe`, `brake`).
   - Run `sync_galactic_intel.py` and `trilaterate.py snapshot`.
3. **Respawning on an existing character (`restart_tutorial()`):**
   - If the character previously completed or skipped the tutorial, `respawn_at(..., method_index=0)` starts inside `Creche 01` with `list_objectives()` = `0 / 0` and `list_markers()` = `[]`.
   - Call `restart_tutorial()` (re-enables the `44`-objective guidance chain without altering ships/space) to populate `list_markers()` with the sequential Crèche exit waypoints.

---

## 3. Step 1 — Crèche Interior Navigation (`pilot_your_ship`)

`Creche 01` is an enclosed multi-room station mesh that causes two common traps for agents:

> [!IMPORTANT]
> **Trap 1 — `list_nearby` 100-Object Mesh Saturation:**
> Inside `Creche 01`, dozens of `kb_int_*` and `Shipyard Small deployable_generic_09` collision props saturate `list_nearby(distance=100000)` (`truncated: true`) within `~6.7 km`, hiding distant beacons, docks, and companion `Assembly` ships.
> **Fix:** Use `list_markers()` for active objective targets, `list_ships()` for companion `Assembly` hulls and drones, and `group_ids` filters on `list_nearby`:
> - `group_ids=[227]`: `Invisible Locator Beacon` (`56947`), `Warp Scramble Area Effect` (`95365`)
> - `group_ids=[920]`: `Creche Guide Path` (`99035`)
> - `group_ids=[885]`: `Landscape Entry Beacon` (`91302`, exterior portals)
> - `group_ids=[4890]`: `Mummified Corpse` (`88765`, salvage)
> - `group_ids=[5130]`: `Silphid` (`Allotrope Drone`, non-hostile interior NPC)
> - `group_ids=[5135]`: `Access Dock` (`95676`) / `Fueling Dock` (`97524`)

> [!IMPORTANT]
> **Trap 2 — `go_around=True` Geometry Deadlocks:**
> Calling `fly_to(..., go_around=True)` inside `Creche 01` toward distant exterior beacons (`Landscape Entry Beacon`, `17+ km`) stalls against enclosed tunnel walls.
> **Fix:** Follow `list_markers()` sequentially (`Invisible Locator Beacon` #1 → #2 → #3 → companion `Assembly` → `Creche Guide Path` → exit `Invisible Locator Beacon`) with `--stop-distance 10 --no-go-around` (`--stop-distance 10` enters each beacon's `500 m` trigger sphere cleanly).

1. Check `get_direction(marker_ball_id)` and `look_around(directions="six")` before each leg.
2. Run Loop 1 transit (`transit` skill):
   ```bash
   python .agents/skills/transit/scripts/sublight_transit.py --character "<CHARACTER>" --ball-id "<MARKER_BALL_ID>" --stop-distance 10 --no-go-around --max-seconds 120
   ```
3. If `sublight_transit.py` reports `status="stalled"` twice after short `look_around(directions="six")` backoffs (~2–3 min), apply a `self_destruct` fast reset (`self-destruct` skill) rather than fighting wedged geometry.
4. Reaching Beacon #3 (`~4.5 km` cumulative) completes `pilot_your_ship` (`1 / 44`), opens into the Crèche shipyard hall holding neutral Keeper `Assembly` ships (`owner_name: "Keeper"`), and unlocks `merge_with_creation`.

---

## 4. Step 2 — Merging the Companion `Assembly` (`merge_with_creation`)

Inside the Crèche shipyard bay, `list_markers()` and `list_ships()` show available Keeper `Assembly` hulls (`1.4–1.9 km` ahead):

1. Approach the marked companion `Assembly` to `<= 50 m` with `--stop-distance 40 --no-go-around`.
2. Inspect ports with `dock_assembly.py` (which normalizes both `connect` and `dock` lanes from `list_dock_ports`):
   ```bash
   python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --ball-id "<ASSEMBLY_BALL_ID>" --lane connect --inspect-ports --no-go-around
   ```
   - The companion `Assembly` (`Exclave Mobility Extension 01`, `type_id: 98830`) exposes one ready `connect` port: **`connector 2` (`facing: "up"`)**.
   - Your starter `Exclave General Root 04` exposes four ready `connect` ports: `1` (`y+`), `4` (`up`), `5` (`down`), and `6` (`y-`).
3. **Choose the merge port carefully (Critical Orientation Rule):**
   - **Recommended — Root `connector 5` (`down`, belly-mounted):** Joining Root `:5` (`down`) ↔ Extension `:2` (`up`) keeps `Exclave Mobility Extension 01` upright (`0°`), so its pre-fitted `2× Thruster`s (`facing: "y-"`) stay aligned ship-aft and `Leap Booster`s mount on `facing: "y-"`.
   - **Alternative — Root `connector 6` (`y-`, aft-mounted):** Joining Root `:6` (`y-`) ↔ Extension `:2` (`up`) rotates `Exclave Mobility Extension 01` by **`90°`**, so its local **`facing: "down"`** points ship-aft (and its pre-fitted `y-` `Thruster`s point sideways and go `online: false` until moved to `facing: "down"`).
   - **Avoid Root `connector 1` (`y+`, nose):** Blocks forward docking clearance on `Supply Dock` quays.
4. Execute the merge in one call (`dock_assembly.py` runs `get_merge_preview()` internally before `merge_section()`):
   ```bash
   python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --ball-id "<ASSEMBLY_BALL_ID>" --ship-port "<ROOT_SEC_ID>:5" --target-port "<EXT_SEC_ID>:2" --merge --no-go-around
   ```
   Merging expands cargo to `362.1 m³` (`349.8 m³` `Cargo Hold` + `12.3 m³` `Cargo Blister`), `Capacitor` to `257.2 MJ`, adds `Propulsion Engine R10` + `Docking Clamp` + `2× Thruster`, places `1× Leap` (`95319`, `96.0 m³`) + `2× Leap Booster` (`98872`, `22.2 m³`) in cargo, and completes `merge_with_creation` (`2 / 44`).

---

## 5. Step 3 — Fitting `Leap`, `2× Leap Booster` & `Thruster` Alignment (`install_leap_drive`)

> [!IMPORTANT]
> **Power Headroom & Ship-Aft Facing Rules:**
> 1. **Power Headroom:** On initial power-up `Emergency Generator` (`1.81–1.85 MW`) may report `0.00 MW` headroom (`1.81 / 1.81 MW`), causing newly onlined `Leap Booster`s and `Thruster`s (`0.01 MW` each) to bounce back `online: false`. Offline `Headlight Controller` (`98613`) and `Headlight`s (`98614`) first (and shed `Cutting Laser` / industry temporarily only if still tight).
> 2. **Ship-Aft Orientation:** `Leap Booster`s and `Thruster`s **only stay `online: true`** when mounted on the face pointing **ship-aft** (`facing: "y-"` if upright on Root `:5`; **`facing: "down"`** if `Exclave Mobility Extension 01` is attached via `:2` to Root `:6`). Always poll `list_modules()` `1.5 s` after `set_module_online` to confirm none tripped offline.
> 3. **Async Exterior Installs:** `install_exterior_module` returns `pending: true`; poll `list_modules()` until fitted, and page `list_exterior_spots(..., offset=0, 60, 120...)` to find all aft spots.

Run the automated Loop 1 fitter (`scripts/fit_creche_leap.py`), which inspects the section joint, fits `Leap` (`95319`), relocates any misaligned offline `Thruster`s to ship-aft (`45.0 m/s → 77.7 m/s`), fits `2× Leap Booster` (`98872`) on ship-aft spots, and verifies all stay `online: true`:

```bash
python .agents/skills/public-spawn/scripts/fit_creche_leap.py --character "<CHARACTER>" --dry-run
python .agents/skills/public-spawn/scripts/fit_creche_leap.py --character "<CHARACTER>"
```

Installing `Leap` + `2× Leap Booster` completes `install_leap_drive` (`3 / 44`) and unlocks `leave_creche`.

---

## 6. Step 4 — `Fueling Dock` & Exiting `Creche 01` (`leave_creche`)

`leave_creche` enables markers for up to `3× Fueling Dock` (`type_id: 97524`, optional) and the exit `Invisible Locator Beacon` (`~3.9–4.4 km` away):

1. **Optional `Fueling Dock` refuel (`--lane quay`, no hold):**
   - `Fueling Dock` exposes its berth on **`--lane quay`** (not `dock`) and supports `services: ["refueling"]` (`D-Fuel`, `98667`) only — passing `--take-all` errors with `no_hold`.
   - Approach to `150 m` with `--no-go-around`, dock/refuel, then undock:
     ```bash
     python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --ball-id "<FUELING_DOCK_ID>" --lane quay --refuel --no-go-around
     python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --undock
     ```
2. **Exit corridor (`Creche Guide Path` → exit `Invisible Locator Beacon`):**
   - Step through `Creche Guide Path` (`group_id: 920`, `--stop-distance 50 --no-go-around`) and then the marked exit `Invisible Locator Beacon` (`--stop-distance 10 --no-go-around`).
   - Confirm `look_around(directions="six")` reports `ahead.distance == null` (open space outside the Crèche mouth), completing `leave_creche` (`4 / 44`) and unlocking `dock_and_take_sensor`.
3. **Clear the `~20 km` `Warp Scramble Area Effect` bubble:**
   - `get_vitals().warp_scrambled` remains `true` inside and immediately outside the Crèche mouth (`~14.8–18.5 km` from `Warp Scramble Area Effect`, `95365`).
   - Fly `~2–6 km` straight outward toward the exterior `Access Dock` (`~2.1 km` outside mouth) or nearest `Landscape Entry Beacon` (`91302`, `~23.5 km` from scrambler), where `warp_scrambled` clears to `false` and `Leap` engages cleanly (`~2.0–2.5 km/s` via `leap_to.py`).

---

## 7. Step 5 — Exterior `Access Dock`, `Gravity Sensor`, Salvage & Handoff to `explore`

1. **Thermal & threat triage outside `Creche 01`:**
   - Immediately check `get_temperature()` and `list_ships()`. Inside `Creche 01` and near the exit mouth, `external` is `2.7 K` (`frozen`); farther out in open sunlight, `external` rises to system ambient (`~277–492 K` in cooler `Crèche III` systems, up to `~747 K` in hotter `Crèche II` systems). Move to `Access Dock` / `Abandoned Synod Hauler 01` shade if `>= 450 K`, and enforce `0` hostiles before looting.
2. **Complete `dock_and_take_sensor` (`5 / 44`):**
   - Fly to the marked exterior `Access Dock` (`type_id: 95676`, `~2.1 km` outside the mouth beside `Abandoned Synod Hauler 01`), dock, refuel, and take all:
     ```bash
     python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --ball-id "<ACCESS_DOCK_ID>" --refuel --take-all
     python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --undock
     ```
   - The `Access Dock` hold contains **`1× Gravity Sensor`** (`type_id: 95718`, `32.0 m³`, `0.01 MW`) and **`2× Thermal Salve`** (`95340`).
   - Fit `Gravity Sensor` internally (`list_fit_spots` → `install_module` → `set_module_online`), which immediately populates `list_signatures()` with local gravimetric signatures (`12+` signatures).
   - Call `press_key(name="OpenInventory")` (completes the UI `Open Inventory` task and advances `dock_and_take_sensor` to `5 / 44`), then restore `open_view(view="inflight")` and zero `set_flight_input`.
3. **Exterior Salvage (`cut_and_refine_debris`) & Handoff to `explore`:**
   - `cut_and_refine_debris` points to an exterior wreck/salvage cluster (`~28 km` from mouth, reachable in `1` Leap once past the scrambler): `Abandoned Synod Hauler 01` (`88450`), a second `Access Dock` (`95676`), `Salvageable Debris` / `Salvageable Section`, `Debris` (`99014`), and `Mummified Corpse` (`88765`).
   - Always check `list_ships()` for hostiles (`0`-hostile gate), mine `50 × Debris` + `Brimstone` (`Chromite-spinel`), craft a spare **`M-Lens` (`recipe_id: 112`)** before your starter `Chipped Lens` expires, and follow the **`explore` skill** (`.agents/skills/explore/SKILL.md`) to build `Cast Vector Controller` (`316`) + `Lantern` (`315`) + `Mass Displacement Shield` (`342`).
   - **Sibling `Supply Dock` & `Directional Scanner` notes (observed):** If a `Supply Dock` (`97523`) stalls at `~9 m` with `"That port is held by another ship"`, dock at a sibling `Supply Dock` on the `Supply Station` (`list_nearby(..., group_ids=[5135])`) to loot `1× Displacement Shield` + `1× Anchor` and refuel `D-Fuel`. On Cycle 8 Stillness, both `Access Dock` and `Supply Dock` use `--lane quay` (pass `--no-go-around` if `cancelled` near `160 m`), and after undocking flush (`~3.4 m`), fly `~470 m` straight out (`go_around=False`) before calling `leap_to.py`. `Directional Scanner` (`95322`, `recipe_id: 87`) is an **exterior** module that auto-links to `Gravity Sensor`.
   - Periodically run `sync_galactic_intel.py` and `trilaterate.py snapshot` at non-coplanar exterior vantage points.

---

## 8. Empirical Public Spawn Field Notes (Cycle 8 `liminality`)

### Run #1 (`Crèche III` Public Spawn — existing character)
- **Respawn & Initial State:** `self_destruct` from prior system → `death_screen` (`21 s`) → `sever_connection()` → `respawn_at(<SYSTEM_ID>, spawn_index=0, method_index=0)` spawned a starter Root `Assembly` (`Exclave General Root 04`, `99225`, `max_speed: 45.0 m/s`, `radius: 8.03 m`, `499.46` fuel, `12.3 m³` cargo with `1× Chipped Lens`, `external: 2.7 K`, `internal: 183.4 K`, `warp_scrambled: true`). Because this was an existing character, `list_objectives()` initially returned `0 / 0` and `list_markers()` returned `[]` until `restart_tutorial()` activated `44` objectives (`0 / 44`).
- **Interior Path (`pilot_your_ship`, `0 → 1 / 44`):**
  - Beacon #1 (`651.6 m` surface / `1,159.6 m` centre) → `arrived` `16.8 s` (`30.6 m`).
  - Beacon #2 (`2,346.0 m` surface) → `arrived` `60.1 s` (`14.4 m`).
  - Beacon #3 (`1,470.8 m` surface) → `arrived` `35.7 s` (`23.0 m`), completing `pilot_your_ship` and revealing 7 Keeper `Assembly` hulls + neutral `Silphid` (`group_id: 5130`, `57.5 m/s`).
- **Companion Merge & Rotation Finding (`merge_with_creation`, `1 → 2 / 44`):**
  - Approached companion `Assembly` (`1,424.0 m`, `35.2 s`) and merged via `connect` ports `Root:6 (y-)` ↔ `Extension:2 (up)` (`Attempt 1`, `23.0 s`, `gap: 28.2 m`, `tilt: 0.1°`, `sections: 2`, `modules: 20`, `cargo: 362.1 m³`, `shed_section_ids: []`).
  - **Root cause of offline boosters/thrusters:** Merging `Exclave Mobility Extension 01` via its `up` port (`:2`) onto Root's `y-` (`:6`) rotated the extension `90°`, causing `Leap Booster`s and pre-fitted `Thruster`s on local `facing: "y-"` to bounce `online: false`. Relocating both `Leap Booster`s and both `Thruster`s onto `facing: "down"` of the extension section kept all `4` modules `online: true` (`load: 0.17 / 1.81 MW`) and raised `max_speed` from **`45.0 m/s` to `77.70 m/s`**, completing `install_leap_drive` (`2 → 3 / 44`).
  - Also fixed `dock_assembly.py` `_normalize_lanes` to read `entry.get("kind")` (`"connect"` / `"dock"` / `"quay"`) before `"name"`/`"lane"`.
- **Fueling Dock & Exit (`leave_creche`, `3 → 4 / 44`):**
  - `Fueling Dock` (`97524`, `2,128 m`) docked on `--lane quay` (`gap: 23.3 m`, `tilt: 0.1°`), refueled to `498.8 / 499.5`, and returned `no_hold` on `list_dock_hold`.
  - Stepped through `Creche Guide Path` (`1,543 m`, `25.5 s`) → exit `Invisible Locator Beacon` (`2,305 m`, `35.5 s`), clearing `Creche 01` (`ahead: null`) and completing `leave_creche`.
- **`Warp Scramble Area Effect` & `Access Dock` (`dock_and_take_sensor`, `4 → 5 / 44`):**
  - `warp_scrambled` stayed `true` at `14.8 km` (exit beacon), `17.0 km` (`2.2 km` outside mouth), and `18.5 km` (`Access Dock #1`), and cleared to `false` by `23,460.3 m` (`Landscape Entry Beacon`, `2.7 K`).
  - Docked at `Access Dock #1` (`95676`, `Attempt 1`, `35.9 s`, `gap: 25.1 m`), retrieved `1× Gravity Sensor` (`95718`, `32.0 m³`) + `2× Thermal Salve` (`95340`), fitted `Gravity Sensor` (`12` gravimetric signatures revealed), and completed `dock_and_take_sensor` via `press_key(name="OpenInventory")`.
  - Executed `leap_to.py` (`23,025 m` → `Salvageable Debris` at `28 km` cluster, `1` Leap, `2,054 m/s` disengage, `99.2%` fuel, `277.2 K` sunlight, `0` hostiles), synced `26` systems / `48` orbitals / `68` resources, and staged in `2.7 K` `Access Dock` shade.
