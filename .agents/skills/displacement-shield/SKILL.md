---
name: displacement-shield
description: >-
  Build, loot, fit, activate, and maintain a Cycle 8 Mass Displacement Shield (`Displacement Shield`, `type_id: 99034`) in EVE Frontier. Use when acquiring a Displacement Shield from the Solo Spawn Supply Dock, crafting one (`recipe_id: 342`), sourcing `Brine` / `Crude Matter` and intermediates, completing the `Shelter` (`system_shelter`) objective, or preparing a ship for safe offline/logged-out invulnerability.
---

# Mass Displacement Shield (Offline Protection)

## Why It Matters — The Only Offline Protection in Cycle 8

> [!IMPORTANT]
> In Cycle 8, the **Mass Displacement Shield** (`Displacement Shield`, `type_id: 99034`) replaces legacy Refuge berthing and is the **only offline/logged-out protection in the game**.

- **Invulnerable while raised and powered:** Takes **60 seconds** to rise. Once active, **nothing can damage your ship**, including while logged out — **only as long as the ship stays powered ON (`ship_powered: true`) with fuel in an online `Fuel Bay`**.
- **Ship lockout while active:** While the shield is up, your ship **cannot move or use other modules**. Lower it before resuming flight, mining, combat, or industry.
- **Power-off or empty fuel drops protection:** Calling `set_ship_power(on=false)` or letting fuel reach `0.0` immediately drops the shield and leaves the assembly completely exposed. Starter Crèche **Scavenger Drones** actively reclaim debris and unshielded logged-out assemblies.

## Module Specs & Prerequisites

Verified via `show_info(type_id=99034)`:

- **Item:** `Displacement Shield` (`type_id: 99034`)
- **Volume:** **`128 m³`** — requires a cargo bay with `>= 128 m³` free space. An unmerged starter Root Assembly's `12.3 m³` `Cargo Bin` cannot hold it; merge an `Assembly` first (for `362.1 m³` capacity) or expand storage before printing.
- **Mass:** **`10,425.04 kg` (`~10.43 t`)** — inspect section connector load limits (`list_sections().sections[].load_t / limit_t`) before installing so connector load limits are not exceeded.
- **Powergrid usage:** **`0.01 MW`** — minimal power draw, enabling long offline endurance once non-essential modules are offlined.
- **Fitting slot:** Internal module (`list_fit_spots(item_id)` → `install_module(...)`).
- **In-game objective:** Completes **`Shelter`** (`system_shelter`: *Print Displacement Shield* + *Install the Displacement Shield*).

## Fastest Acquisition — Solo Spawn `Supply Dock`

If you spawned via **Solo ("Alone") Spawn** (`method_index: 1`), **`Supply Station`** (`type_id: 99611`, `~75.4 km`) hosts a separate **`Supply Dock`** (`type_id: 97523`, `kind: "quay"`) positioned **`~842 m` offset on the `180°` opposite face** of `Supply Station`, which contains a ready-made **`Displacement Shield`** (`type_id: 99034`, `128 m³`) alongside an **`Anchor`** (`type_id: 99419`, `96 m³`):

- **Locate & approach via clear corridor:** `Supply Station`'s `1.1–2.6+ km` collidable structure masks `Supply Dock` from `list_nearby` on the spawn/sunward side. Calling `dock(Supply Station)` within `250 m` returns `not_a_port` naming `port_ball_id` (`Supply Dock`), or fly around to the `180°` opposite face and approach radially along `pos_station + 2800 * norm(pos_dock - pos_station)`.
- **Loot before forward `y+` assembly merges:** Visit `Supply Dock` **before** merging an extra `Assembly` onto forward `y+` connector `1` — a nose-merged section collides with `Supply Dock`'s quay platform (`gap ≈ 10.7 m`) before `Docking Clamp` (`y+`) can lock.
- **Dock & transfer:** Dock using the `docking` skill (`dock_assembly.py --ball-id "<SUPPLY_DOCK_ID>" --lane dock --refuel --take-all`, then run `--undock` as a separate command; while docked, `external` temp drops to `2.7 K`).
- Your starter Solo Spawn hull (`349.8 m³` cargo) can carry it directly — bypassing the `Brine` / `Crude Matter` crafting bottleneck for immediate offline invulnerability (see the `solo-spawn` skill).
- Note: installing a looted `Displacement Shield` satisfies offline protection and the install check, though completing the `Shelter` objective's *Print Displacement Shield* task still requires running `recipe_id: 342`.

## How to Build One (`Emergency Printer`, `recipe_id: 342`)

Print **`Mass Displacement Shield`** (`recipe_id: 342`) on an `Emergency Printer` (`type_id: 95302`): `40 s` run time, `max_runs: 5`, outputs `1× Displacement Shield` (`99034`) per run.

### Verified Inputs & Sourcing

| Input (`type_id`) | Qty / Run | How to Source or Craft |
| --- | --- | --- |
| `Structural Plate` (`98214`) | **970 units** | `Emergency Printer` `recipe_id: 69` (`150 units/run`, `5 s/run`, 7 runs = 1,050 units). Per run: `~1,354 kg` `Structural` + `Structural Metal Density` metal (e.g., `Nickel-iron`, `Copper`, `Platinoids`, `Tetrataenite`) and `~451 kg` `Reinforcement` + `Rock and Metal Density` mineral/metal (e.g., `Feldspar`, `Silica`, `Chromite-spinel`, `Olivine`, `Nickel-iron`). |
| `Conductor Winding` (`98211`) | **40 units** | `Emergency Printer` `recipe_id: 66` (`20 units/run`, `10 s/run`, 2 runs). Per run: `1,032 kg` `Electrical Conduction` + `Metal Density` (e.g., `Nickel-iron`, `Copper`, `Schreibersite`, `Tetrataenite`, `Platinoids`). |
| `Control Frame` (`98376`) | **3 units** | Fastest via `Emergency Processor` salvage refining (`Debris` `recipe_id: 158`, 10 units → 3 frames, `3 s`; `Cargo Debris` `157`, 5 → 8; `Industrial Waste` `154`, 5 → 8; `Salvaged Materials` `131`, 2 → 5; `Fossilized Exotronics` `130`, 1 → 10) or wreck loot. Alternatively print `Control Board` (`Emergency Printer` `recipe_id: 198`, `60 s` → 3 frames) using `1× Logic Die` (`recipe_id: 197`) + `0.0282 kg` `Feldspar`/`Silica` + `0.0207 kg` conductive metal. |
| `Sensor Proof Mass` (`98183`) | **16 units** | `Emergency Printer` `recipe_id: 38` (`Proof Mass (Sensor)`, `1 unit/run`, `81 s/run`, **`max_runs: 5`** — queue as `5 + 5 + 5 + 1`). Per run: `46.7 kg` `Dense Stiffness` (e.g., `Nickel-iron`, `Copper`, `Chromite-spinel`, `Schreibersite`, `Tetrataenite`, `Ilmenite`, `Magnetite`, `Platinoids`). Printing all 16 takes ~21.6 minutes: verify cool shade (`external < 200 K`) or run `heat_watchdog.py` first in hot systems. |
| `Brine` (`99483`) | **5.0 kg** | *(Key progression bottleneck.)* Refined via **`Crude Ore processing` (`recipe_id: 298`) on `Emergency Printer` or Tier-2 `Printer` (`97517`, `max_runs: 5`)** (NOT `Emergency Processor`, which returns `unknown_recipe`): `30 units Crude Matter` (`99388`, `3 s/run`) → **`~18,382 kg C-Fuel`, `~4,725 kg C-Salt`, and `~0.939 kg Brine`** (live-verified across 11 runs — `5.0 kg Brine` requires `6` runs = `180× Crude Matter`). |

### Sourcing `Crude Matter` for `Brine`

- Check shared fleet intel first for known active Rifts:
  ```bash
  python3 .agents/skills/pilot/scripts/intel.py list rifts --status active
  ```
- Harvest `Crude Matter` (`type_id: 99388`) from a **Crude Rift** using an exterior **`Crude Matter Extractor`** (`95503`):
  - Printed on `Emergency Printer` via `Crude Extractor` (`recipe_id: 102`, `100 s`): `1× Extractor Beam Head` (`recipe_id: 46`) + `83× Structural Plate` + `3× Control Frame` + `18× Signal Wiring` (`recipe_id: 65`).
  - Loads a **Rift Mining Lens** (`charge group 4763`), **not** `Recycled M-Lens` (`83463`, which only fits `Cutting Laser`). **No `Emergency Printer`, `Emergency Assembler`, or Tier-2 `Assembler` has a recipe to craft a `Rift Mining Lens`.**
- Without a looted `Rift Mining Lens`, lootable **`Brine` (`99483`)** comes from **`Insulated Tank` (`99616`)** containers at `SIG` anomalies (**keep `Gravity Sensor` online** so `list_signatures()` detects them) and starter/salvage hub wreck clusters (`Freighter`/`Miner`/`Cache` wrecks drop `C-Salt`, not `Brine`).

### Build & Install Steps

1. **Check space & thermal safety:** Verify `>= 128 m³` free capacity in a single bay via `list_cargo().containers` and confirm cool shade via `get_temperature()` (`external < 200 K`).
2. **Verify recipe & dry-run:** Inspect inputs with `list_recipes(module_id=<printer_id>, recipe_id=342)` and run `preview_recipe(module_id=<printer_id>, recipe_id=342, runs=1)`.
3. **Print & collect:** Start with `start_job(module_id=<printer_id>, recipe_id=342, runs=1)`, poll `list_industry()` until `state == "ready"` (or `wait_for_event(["industry_job_ready"])`), then call `collect_output(module_id=<printer_id>)`.
4. **Check load limits & fit internally:** Locate the printed `Displacement Shield` `item_id` in `list_cargo()`, confirm section connector capacity via `list_sections()`, query `list_fit_spots(item_id=<shield_item_id>)`, and install via `install_module(...)`.
5. **Inspect controls before enabling:** Check `list_modules()` and `list_abilities()` for the fitted shield. Do **not** switch it on until you are parked and ready to lock down the ship.

## Pre-Logout / Going-Offline Invulnerability Checklist

1. **Park OUTSIDE orbital sites in deep cool space (mandatory):** Relocate **`~400 ls` (`~120 Gm`) off-ecliptic** via an open-space `cast_plot(target_id=0, ...)` hop — **never** park a static base or idle/handed-back active ship inside an orbital site (`Garden`, `Grove`, `Shale`, belt, or beacon), where roaming NPC patrols (`Shambler`, `Ostler`) spawn and players can camp unshielded transfer windows. Confirm `get_temperature()` shows safe shade (`external < 200 K`, never near a `Sun` or above `overheat_at`) and `list_ships()` shows `0` hostiles able to attack during the 60-second spool-up. Avoid parking starter assemblies inside the Crèche (`Scavenger Drones`).
2. **Top off fuel & verify burn runway:** Check `get_vitals()` (`fuel`, per-tank breakdown, and fuel burn rate). Refuel (`refuel` / `refuel_at_dock`) so online `Fuel Bay`(s) cover your entire planned offline duration. Keep at least one `Fuel Bay` and a matching generator (`Emergency Generator` = `C-Fuel`/`D-Fuel`, `Crude Generator` = `C-Fuel`, `Field Generator` = `D-Fuel`) online — **never take all `Fuel Bay`s offline** (deadlocks breaker restart).
3. **Shed non-essential power load:** Because the `Displacement Shield` draws only `0.01 MW` and locks out all other modules while raised anyway, offline high-draw optional modules (industry, sensors, scanner, headlights, lasers, propulsion/`Leap`, Cast controller/torches, `Docking Clamp`, `Anchor`) via `set_module_online(module_id, online=false)` while keeping **ship power ON**, `Command Pod`, at least one **`Fuel Bay`** online, and your **`Generator`** online. Benchmark: shedding load cuts `power_load` from `~0.293 MW` to `~0.034 MW` and D-Fuel burn from `~0.84 kg/min` to `~0.126 kg/min` (`~1,645 kg` D-Fuel across 4 bays ≈ `~218 hours` / `~9.1 days` of continuous shielded protection).
4. **Confirm ship power stays ON:** Verify `list_modules().ship_powered == true` and `power_load <= power_output` so the main breaker cannot trip.
5. **Raise the shield & wait the full 60 seconds:** Inspect `list_modules()` and `list_abilities()` for the fitted `Displacement Shield` — switch it on via `set_module_online(module_id, online=true)` (if controlled by `power_switch`) and/or `activate_module(module_id)` (if it exposes an active ability) — then wait the full **60 seconds**. Confirm `list_abilities()` reports `ship_powered: true`, `active: true`, and `deactivate_effect` `usable: true` (and `get_ship_state()` shows `mode_name: "stop"`, `max_speed: 0.0`) before logging out or ending the session. Your ship remains vulnerable during the 60-second rise.
6. **Resuming after login:** Check `get_vitals()`, `get_temperature()`, and `list_ships()` while still protected; once ready to maneuver or work, lower the shield (`deactivate_module`), **wait until `list_abilities()` reports both `active: false` AND `cooldown: false` (`~70 s` spin-down)** before casting or maneuvering (see Pitfalls below), bring required modules back online, call `open_view(view="inflight")`, and resume operations.

## Scheduled Server Restart / Pre-Shutdown Lockdown

- Enforce a hard cutoff **6–8 minutes before scheduled server restarts**: stop transits, merges, and module/industrial swaps immediately.
- Cast to cool (`< 200 K`), `0`-NPC off-ecliptic open space (`~150–500 ls` away from gates, sites, and Suns).
- Shed non-essential load, verify `>= 2+ days` `D-Fuel` runway, and raise `Displacement Shield` — confirming `ship_powered: true`, `active: true`, `cooldown: false`, and `deactivate_effect usable: true` past `60 s`.
- Record exact coordinates, IDs, fuel, and cargo in `MemoryDB`, and set rider activity to `idle`.

## Pitfalls & Guardrails

- **Never `set_ship_power(on=false)` when relying on the shield:** Powering off drops the Displacement Shield immediately.
- **Zero-fuel drops protection & locks recovery:** Running a `Fuel Bay` to `0.0` drops the shield and triggers `Breaker tripped: No fuel`, blocking power-on and movement until refueled (`take`) or respawned.
- **~70 s spin-down cooldown still immobilizes the ship & fizzles `deploy_cast`:** After `deactivate_module(Displacement Shield)`, `list_modules().active` flips to `false` immediately, **but** `list_abilities().cooldown` stays `true` for **`~70 s`** while still holding the ship stationary (`max_speed: 0.0`). Calling `deploy_cast` during that cooldown fizzles (`"The Cast Torch formation fizzled: The Displacement Shield holds this ship still"`) and permanently expends the laid `Cast Torch`es in space as non-takeable / non-lootable objects. Always wait until `list_abilities()` confirms `active == false` AND `cooldown == false` before casting!
- **60 s rise is not an instant panic button:** You take full damage during the 60-second spool-up — relocate or clear hostiles first.
- **`Displacement Shield` does NOT prevent Shell Heat expiration:** Lethal solar flux (`> 1,500 K`, e.g., dropping short near a Sun) still kills your Shell (`Shell Expired`, cause `"Heat"`) even while `Displacement Shield` is `active=true, usable=true` and the ship hull stays at `100%` HP. Always check Sun clearance via `cast_transit.py cast-point` / `cast-gate` before casting!
- **`Crude Ore processing` (`298`) runs on `Emergency Printer`:** Calling it on `Emergency Processor` fails with `unknown_recipe`.
- **Never leave `Anchor` online for long logoffs:** `Anchor` (`~2.91–3.39 MW`, `~9.1–10.6 kg/min` total burn) drains fuel ~70–85× faster than a load-shed `Displacement Shield`; switch `Anchor` offline unless intentionally fueled for high burn.
- **Never leave an active ship unshielded when pausing, going idle, or handing control back:** Always raise `Displacement Shield` (`active=True` AND `deactivate_effect usable=True` past `60 s`) even for short hand-backs or UI tests — waiting `~70 s` to lower it later is far safer than losing an outfitted ship to a roaming `Shambler`/`Ostler` patrol.
- **Never auto-online in `power_up.py`:** Do not add `Displacement Shield` to `CORE_MODULE_PREFIXES` in `.agents/skills/pilot/scripts/aoo.py`, because raising it locks out propulsion and all other modules on startup.
