---
name: fuel
description: Monitor ship fuel margins, enforce low-fuel priority overrides, manage C-Fuel vs. D-Fuel and Fuel Bays, understand fuel burn rates, and source replacement fuel in EVE Frontier Cycle 8. Use at session start, before casting or jumping, whenever fuel drops below safety thresholds (`fuel_low`), or when planning fuel production (`Field Fuel`, `Crude Ore processing`, `Stellar Array`).
---

# EVE Frontier Fuel Management & Emergency Override

## 1. Priority Override & Safety Margins

Check `get_vitals()` (`fuel`, `fuel_capacity`, `fuel_burn_per_minute`, `fuel_minutes_left`, `fuel_offline`, `fuel_tanks`, `warp_burn_per_second`) and `get_cast_quote()` (`fuel_kg`, `fuel_travel_kg`, `fuel_held_kg`, `fuel_short`) at every checkpoint.

| Band | Condition | Required Action |
| --- | --- | --- |
| **Green (Nominal)** | `>= 35%` capacity AND `>= 400 kg` (`>= 250 kg` single-bay starter hull) AND `>= 45 min` runway | Normal operations |
| **Yellow (Caution)** | `< 35%` capacity OR `< 400 kg` (`< 200 kg` single-bay) OR `< 30 min` runway OR cannot cover round-trip Cast + 25% reserve | **Stop starting new expeditions.** Finish current safe step and refuel before any new Cast, stargate jump, combat, or long industrial job |
| **Red (Critical Emergency)** | `< 15%` capacity (matches Ghost Reaper `fuel_low` alert and client `fuel_low` event) OR `< 200 kg` multi-bay (`< 100 kg` single-bay) OR `< 15 min` runway | **Immediate autonomous priority override (do NOT pause to ask permission):** preempt all non-survival objectives, update rider status (`python .agents/skills/pilot/scripts/activity.py set --character "<CHARACTER>" --text "CRITICAL FUEL: sourcing fuel in <SYSTEM>"`), shed non-essential modules (and `jettison(item_ids=[...])` heavy common bulk ore if `payload_kg` makes a fuel-site Cast unaffordable), and make sourcing fuel the #1 goal until above Yellow |
| **Black (Zero Fuel / Stranded)** | `fuel == 0` (`Breaker tripped: No fuel`) | Run immediate dead-ship checks: cargo `refuel`, offline `Fuel Bay` recovery, fitted `Stellar Array` with free cargo space, unpowered `take` within `2.5 km`, or confirmed swarm mutual aid. If carrying valuable cargo/modules in safe cool space, `detach_section` works while unpowered at `0` fuel for zero-loss stash-and-reset recovery (`storage` skill); otherwise transition to the `self-destruct` skill |

### Mandatory Fuel Checkpoints

1. **Session start / before claiming objectives:** Check `get_vitals()` before starting work; if Red, override immediately.
2. **Before every Cast or stargate jump:** Verify `get_cast_quote(target_id)` has `arrival >= 1.0` AND `fuel_short == false`, and confirm remaining fuel covers a return Cast + `>= 25%` reserve (never cast one-way into an unverified dead-end system on fumes).
3. **Every Loop 1 tick:** `mine_asteroid.py` and `leap_to.py` poll `get_vitals()`, warn below `15%`, and abort cleanly at `--fuel-floor` (`50 kg` default).
4. **Before any `schedule` wait or `Mass Displacement Shield` activation:** Confirm fuel runway exceeds the planned offline/idle window with margin.
5. **On `fuel_low` event or dashboard alert:** Treat as an immediate Red override.

## 2. Fuel Types, Generators & Fuel Bay Rules

| Fuel (`type_id`) | Properties (`show_info`) | Compatible Generators | Source |
| --- | --- | --- | --- |
| **`D-Fuel`** (`98667`) | Basic dead fuel; Impulse `21.0`, Volatility `8.4`, Thermal Inefficiency `26.25`, Containment Burden `5.0` | `Field Generator`, `Emergency Generator`, **`D-Reactor` (`18 MW`, `98996`)** | `Emergency Printer` (`Field Fuel` `recipe_id: 300`), `Stellar Array` (`96055`), wreck loot, refueling docks |
| **`C-Fuel`** (`98666`) | Advanced active fuel; Impulse `49.48`, Volatility `54.05`, Thermal Inefficiency `50.38`, Containment Burden `50.0` | `Crude Generator`, `Emergency Generator`, **`C-Reactor` (`54 MW`, `98997`)** | `Emergency Printer` (`Crude Ore processing` `recipe_id: 298` from `Crude Matter`) |
| **Network Node Fuel** (`D1 Fuel`+) | Printed node fuels listed by `get_node_fuel()` | Player Network Nodes | Deposit from cargo via `deposit_fuel(item_id, fuel_item_id, quantity)` (wallet-signed, range-checked; `wrong_fuel` otherwise) |

### `Fuel Bay` (`type_id: 95324`, `recipe_id: 85`) Mechanics

- **One fuel type per bay & density:** Each `Fuel Bay` (`0.625 m³`) holds only **one** fuel type at a time: **`~499.5 kg` `D-Fuel`** vs. **`~18,730–18,750 kg` `C-Fuel`** (**`37.5×` more mass per bay** at **`2.36×` impulse** `49.48` vs `21.0`). Calling `refuel` with a different fuel type when all bays with room hold another type fails with `other_fuel`.
- **Safe single-bay `D-Fuel` → `C-Fuel` switchover (zero shield downtime):** **`Fuel Bay` (`95324`, `recipe_id: 85`, `228 s`, `24 m³`)** crafts on **Tier-2 `Assembler` (`98511`)** (not `Printer`), costing `1× Bay Tank Segment` (`Printer r40`, `~19.1 t` metal) + `1,084× Plate` + `9× Control Frame` (`~29 t` metal total). Installing a fresh empty `Fuel Bay` while `Emergency Generator` + `1` `D-Fuel` bay stay online lets `refuel(item_id=<C-Fuel>, amount=5000)` load `C-Fuel` directly into the empty bay with zero `other_fuel` refusal and zero `Displacement Shield` downtime, then offlining the remaining `D-Fuel` bay preserves 100% of `D-Fuel` offline. (Alternatively, offline reserve `D-Fuel` bays, drain `1` online bay to `0.0 kg` on `Emergency Generator`, and refill with `C-Fuel` in `5000 kg` integer chunks.)
- **`C-Fuel` trade-offs:** `1.92×` Thermal Inefficiency (`50.38` vs `26.25`), `10×` Containment Burden (`50` vs `5`), `~97 s` Cast emitter recharge between legs, and incompatible with `D-Reactor` (`98996`, D-Fuel only — use `Emergency Generator` or `54 MW` `C-Reactor` `r334`).
- **Live shielded `C-Fuel` endurance benchmark:** `1× Fuel Bay` (`~18,382 kg C-Fuel`) at load-shed idle (`0.0207 MW` + `Displacement Shield`) burns **`0.0263 kg/min` → `~485 days`/bay** — identical zero-penalty idle burn on both `Emergency Generator` and **`54 MW` `C-Reactor` (`98997`, `r334`)**.
- **Irreversible quality blending:** Adding fuel of the same type to a non-empty bay blends fuel quality irreversibly.
- **Reserve tanks (`fuel_offline`):** Online bays of the same fuel type drain together. Take a `Fuel Bay` offline (`set_module_online(module_id, online=false)`) to hold a protected reserve (`get_vitals().fuel_offline`), and online it when needed.
- **Never take all `Fuel Bay`s offline & fuel preservation on move:** Taking every `Fuel Bay` offline with ship power off deadlocks `set_ship_power(on=true)` (`declined: Breaker tripped: Fuel bays offline`), while `set_module_online` requires ship power. If deadlocked, `uninstall_module` + `install_module` on one `Fuel Bay` restores it `online=true` with **100% of stored fuel preserved**. You can also move a `24.0 m³` `Fuel Bay` onto a small-cargo base via `merge_section` → `move_module` → `detach_section` (`assembly` skill).

## 3. What Burns Fuel & How to Stretch Runway

A powered ship burns fuel **continuously** — while flying, parked in space, **and even while docked at a port** (`get_vitals()` notes docked ports keep the ship in space):

- **Base hull burn + generator `power_load`:** Every online module increases burn. **Capacitor recharge spikes burn** after `Cutting Laser`, `Needle`, `Hull Repairer`, or `Leap` drains, so `fuel_minutes_left` is valid only at the current load. **Live-verified reactor burn rules:** Idle fuel burn tracks active `power_load`, NOT rated `power_output` — both `18.56 MW` `D-Reactor` (`98996`, D-Fuel only, measured active slope **`~3.17 kg/min per MW`**) and `54 MW` `C-Reactor` (`98997`, C-Fuel, **`0.0263 kg/min` at `0.0207 MW` idle**) add **zero extra idle fuel burn**.
- **Phantom `Network Relay` (`98848`) burn bug:** Offlining `Transmitter` (`98849`) *before* `Network Relay` leaves `Network Relay` showing `online: false` (`Held back: linked module offline`) and `power_load` unchanged while the server **keeps billing `0.05 MW`** (`+0.1586 kg/min` D-Fuel). Always offline `Network Relay` *before* `Transmitter` (or cycle `Transmitter ON → Relay ON → Relay OFF → Transmitter OFF` to clear).
- **`Leap` / Overdrive burn:** Accelerating with `Leap` sharply increases fuel burn while active.
- **Cast / warp burn:** `warp_burn_per_second` plus `get_cast_quote().fuel_kg` / `fuel_travel_kg` (scales with ship `payload_kg` and distance). Casting with `arrival == 0.0` burns fuel while leaving the ship in place — always verify `arrival >= 1.0`.
- **Powering off (`set_ship_power(on=false)`):** Stops fuel burn completely, **but** immediately drops a `Mass Displacement Shield` and leaves starter assemblies exposed to Crèche `Scavenger Drones`. Only power down when unshielded in verified safe, cool shade (`external < 200 K`, `0` hostiles).

### Multi-Gate Sprint Fuel Budget Rule
- On a **3-bay Public Spawn hull (`1,498 kg`)**, a 10–12 NPC stargate sprint **will run dry** unless you (a) jettison/leave heavy bulk ores (`payload_kg` inflates per-hop Cast fuel), (b) run `cast_transit.py route --prepare-transit` to offline `Cutting Laser`/`Gravity Sensor`/`Emergency Printer`/`Emergency Processor`, and (c) carry `>= 500 kg` spare `D-Fuel` in cargo or plan a mid-route refuel stop (verify live asteroid/dock supply first — stale `MemoryDB`/intel asteroid entries can be depleted/empty).
- For long gate sprints and interstellar builds, a **4-bay Solo Spawn hull (`1,997.8 kg`)** clears 12 gates comfortably once `2× Leap Booster`s are fitted.

### Emergency Burn-Reduction & Mass-Shedding Checklist

1. **Emergency mass shedding (`jettison`) — autonomous:** Hauling hundreds of tonnes of heavy common minerals (`Nickel-iron`, `Iron sulfide`, `Feldspar`, `Silica`, `Schreibersite`, `Tetrataenite`, `Pyroxene`) balloons `get_cast_quote().payload_kg` and can push in-system Cast fuel cost above `140–150+ kg`. When fuel is Yellow/Red and `get_cast_quote().fuel_short == true` (or Cast fuel exceeds remaining tank), **autonomously batch-jettison heavy common bulk ores via `jettison(item_ids=[...])`** without pausing for permission (one call accepts up to `200` stacks and counts once against the game's `5` jettisons per `5` minutes limit; keep `Organics`, `Water`, `Light Volatiles`, `Oxidiser`, `C-Salt`, `Brine`, modules, lenses, and rare salvage), then re-check `get_cast_quote()` and Cast to the fuel site immediately. If a fitted `Stellar Array` is stalled by a full hold on a dead/low-fuel ship, autonomously jettison a small low-value stack so `D-Fuel` can accumulate.
2. Offline optional modules (`Cutting Laser`, weapons, scanners, `Emergency Printer`, `Emergency Processor`, `Cast Torch`es, `Leap Booster`s) via `set_module_online(module_id, online=false)` while keeping **at least one `Fuel Bay`** and your **Generator** online.
3. Avoid `Leap` bursts; use standard sublight `fly_to` for short local hops.
4. Keep `payload_kg` lean over the long term by stowing surplus materials/spares in depot storage (`storage` skill).
5. If unshielded in verified cool safe shade while waiting or planning, call `set_ship_power(on=false)` to freeze burn.

## 4. Where to Get More Fuel (Ranked Fastest → Self-Sufficient)

1. **Load from cargo or reserve bay:** Check `list_cargo()` for `D-Fuel` (`98667`) / `C-Fuel` (`98666`) and call **`refuel(item_id=<stack>, amount=<int>)`** per stack (strictly integer `amount` up to `~450 kg`; skip fractional `< 1.0 kg` stacks; do not rely on `refuel(type_id=...)`, which can return `issued/pending` and load `0 kg`). Check `get_vitals().fuel_offline` / `fuel_tanks` for offline `Fuel Bay`s.
2. **Refueling dock:** Approach an operational refueling dock (`<= 250 m`), `dock(ball_id)`, verify `get_dock_services()`, and call `refuel_at_dock(type_id=0, amount=0)`. Check `list_dock_hold()` (`take_from_dock`) for docked fuel or a `Stellar Array`.
3. **Passive `Stellar Array` (`type_id: 96055`, `recipe_id: 153`, `542 s`, `72 m³`, `28,385 kg`):**
   - Draws **0 power, 0 fuel, and 0 CPU**, turning starlight into `D-Fuel` directly into cargo (`0.2 MW` Solar Fuel Rate, up to `2×` near a star, works in shadow and warp) **even on a completely dead ship**, until cargo is full.
   - Frequently found in starter `Access Dock` holds (`take_from_dock`) or printed via `recipe_id: 153`. **Keep >= 1–2 m³ cargo free** so it does not stall. Note: `Stellar Array` (`72 m³`) returns `0` spots in `list_exterior_spots` on `Exclave Utility Section 01v11`, `Exclave Mobility Extension 01`, and `Exclave General Root 02` (even with faces cleared); verify exterior spot compatibility before printing one on a small `Exclave` hull.
4. **On-board `D-Fuel` mining & printing chain (self-sufficient anywhere with asteroids):**
   - **Step A — Mine & refine ore (`Emergency Processor` `95486`, `1 s/run`):**
     - `Floe` (`recipe_id: 23`): `375 kg Water`, `135 kg Organics`, `78 kg Light Volatiles`, `39 kg Carbon Dioxide` *(best all-in-one D-Fuel ore)*.
     - `Hoarfrost` (`recipe_id: 28`): `344 kg Light Volatiles`, `190 kg Water`, `141 kg Carbon Dioxide`.
     - `Pitch` → `Bitumen` (`recipe_id: 13`): `498 kg Organics`, `96 kg Water`, `21 kg Carbon Dioxide`, `19 kg Light Volatiles`.
     - `Evaporite` (`recipe_id: 27`): `101 kg Water` (+ `Salts`); pair with `Organics` from `Debris` (`158`), `Lampblack` (`21`), or `Mummified Corpse` (`270`).
   - **Step B — Print `Oxidiser` (`Emergency Printer` `95302`, `recipe_id: 73`, `10 s/run`):** `1,125 kg` `Electrolysis` (`Water`, **`Carbon Dioxide`** — live-verified accepted from `Bitumen`/`Floe`/`Hoarfrost` byproducts, preserving `Water` for `Coolant Gel`/`Thermal Salve` — `Magnetite`, or `Salts`) → **`100× Oxidiser` (`98215`)**.
   - **Step C — Print `Field Fuel` (`Emergency Printer` `95302`, `recipe_id: 300`, `14 s/run`, `max_runs: 5`):** `100 kg` `Combustible` (`Organics` `96697` or `Light Volatiles` `96709`) + `9× Oxidiser` → **`188.58 kg D-Fuel` (`98667`)** per run.
5. **`C-Fuel` from Crude Rifts (`Emergency Printer` `95302` or Tier-2 `Printer` `97517`, `recipe_id: 298`):**
   - Query `python .agents/skills/pilot/scripts/intel.py list rifts --status active`, harvest `Crude Matter` (`99388`) with an exterior `Crude Matter Extractor` (`95503`, Rift Mining Lens), and refine via `Crude Ore processing` (`recipe_id: 298` on **`Emergency Printer` or Tier-2 `Printer` `97517`, `max_runs: 5`**, NOT `Emergency Processor`): yields per `30× Crude Matter` (`3 s/run`) vary by Rift age/type — **`Old/Rough/Mid`**: **`~18,382 kg C-Fuel`, `~4,725 kg C-Salt`, `~0.939 kg Brine`** (live-verified across 11 runs); **`Young/Rough/Mid` (`Rough Young Fissure`, `177× CM` per full `C-Lens 60X`)**: **`~16,777 kg C-Fuel`, `~5,995 kg C-Salt`, `~1.975 kg Brine`** (**`2.1×` richer in `Brine`**).
6. **Wreck & container salvage (`looting` skill):** Once `list_ships()` confirms `0` hostiles, sweep `Hauler Wreck`, `Frigate Wreck`, and `Damaged Drifting Cache` containers (`D-Fuel` drops). Even with `ship_powered: false`, `take(ball_id)` works on loose space objects within `2,500 m`.
7. **Base spares depot or swarm mutual aid:** Retrieve stocked `D-Fuel`/`C-Fuel` from a logged storage depot (`storage` skill) or dispatch a nearby swarm mate if confirmed reachable.

## 5. Observing Fuel via MCP

- **Ship vitals & tanks:** `get_vitals()` (`fuel`, `fuel_capacity`, `fuel_burn_per_minute`, `fuel_minutes_left`, `fuel_offline`, `fuel_tanks`, `warp_burn_per_second`).
- **Cargo fuel stacks:** `list_cargo()` (check `fuel: true`, `type_id`, `quantity`, and free container `m³`).
- **Cast fuel check:** `get_cast_quote(target_id)` (`fuel_kg`, `fuel_travel_kg`, `fuel_held_kg`, `fuel_short`, `arrival`).
- **Live event:** `wait_for_event(events=["fuel_low"], timeout_s=...)`.

- **Refuel gotcha (observed):** `refuel(type_id=98667)` can return `issued/pending` while loading `0 kg`, and `amount` must be an **integer** (`< 1.0 kg` fractional stacks must be skipped). Always use `refuel(item_id=<stack>, amount=<int kg up to ~450>)` per stack, repeating until tanks are full. Field Fuel (`300`) caps at 5 runs per job.
