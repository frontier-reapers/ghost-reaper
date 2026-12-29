---
name: mining
description: Gather ore and regolith in EVE Frontier with asteroid analysis, strata cutting, loose-ore scooping, capacitor cycling, lens management, and directional scanning. Use when prospecting asteroids, mining resources, or automating a mining loop.
---

# EVE Frontier Mining

## Prospecting & Approach

1. **Scan before sweeping:** On arrival at a site with visible geometry or beacons, fire `directional_scan(module_id, x, y, z)` along `get_direction(ball_id)` toward the geometry before doing wide 3D sweeps.
2. **Pre-flight settle:** After `cast_commit`, `undock`, or `respawn_at`, verify `open_view(view="inflight")`, zero `set_flight_input` axes, and wait until `speed < 2 m/s` before guided approach. When positioning manually in asteroid shade, call `stop()` once settled so residual drift does not carry the ship back into sunlight.
3. **Analyze & approach:** Select a target asteroid by exact 64-bit string `ball_id` from `list_nearby(category_ids=[25])`. Hold a **Material Analyzer** (`get_rock_analysis`) on composite asteroids, assembly wrecks, or salvage to read color-coded surface composition and deeper material pockets before cutting, then approach to ~850 m surface standoff (`400–2000 m`).
4. **Post-Leap capacitor & thermal wait:** If using `Leap` to close distance, wait until `capacitor >= 150 GJ` (or `>= 180 GJ` and `internal < 180 K` before sustained borehole mining) before calling `start_mining`, or the beam fails immediately with `NotEnoughEnergy`.

## Automated Mining Script (Loop 1)

Use `scripts/mine_asteroid.py` for autonomous standoff adjustment, beam aiming, capacitor duty cycling, thermal safety aborts, hostile alerts, live **Shell Strain/Corruption/Heat aborts** (`get_shell_status()` polled every tick; `--allow-strain` bypasses `temporal_drift` only when covered by active `Phase Reagent`), `CreationError_ChargeFedByRack` `M-Lens Rack` fallback, transient `NoCharges` rack auto-swap retries, `TooHot` `18 s` cooldown cycling, `--dry-sweep-s` (`24 s` default) dry-spot auto-sweep, and loose-ore scooping:

```bash
python3 .agents/skills/mining/scripts/mine_asteroid.py --character "<CHARACTER>" --target-ball-id "<BALL_ID>" --target-ore Bitumen --target-qty 10 --max-seconds 90
```

## Cutting, Strata Aiming & Scooping

1. **Lens management & `M-Lens Rack` (`99059`, `r302`):** Check `list_charges(module_id)` on `Cutting Laser` and load a lens from cargo via `load_charge(module_id, type_id)` (takes `type_id`, not `item_id`; carry at least 1 spare lens and abort cleanly if `loaded` becomes `null` mid-run). `Recycled M-Lens` (`83463`) fits `Cutting Laser` (`95317`) but is rejected by `Crude Matter Extractor` (`95503`, `list_charges` returns `available: []`). Once an **`M-Lens Rack` (`99059`, `r302`, `24 m³`, `19.95 t`, `0.01 MW`)** links to `Handling Room → Cutting Laser`, `load_charge` targeting `Cutting Laser` fails with **`CreationError_ChargeFedByRack`** — target the **`M-Lens Rack` `module_id`** instead. Loading **`Coolant` (`99200`)** into `M-Lens Rack` feeds `Handling Room` for sustained **`heat = 0.00`** boring; without `Coolant`, `Cutting Laser` hits `TooHot` and needs an `~18 s` beam-off cooldown cycle.
2. **Mineable targets:** Mineable objects are `Asteroid` (`group_id: 5012`) and `Cuttable Container Debris` (`5133`). `DynamicVolumetricClouds` (`Landscape cloud 05`) and `Wreck, Ruin & Debris` return `not_a_rock` / `not_mineable`.
3. **Strata cutting:** Call `start_mining(module_id, ball_id, x, y, z)` (`x, y, z` are metre offsets relative to the rock's centre `(0, 0, 0)` in world axes) and poll `get_beam_state(module_id=...)` (`module_id` is required; active beam status is `firing: true`, not `active`). Hold any `hit: true` aim point that yields drops to cut into inner strata; cycle `aim_mining(module_id, x, y, z)` across a face grid if `hit` is `false` for 2 consecutive ticks **or** if a `hit: true` spot at `(0, 0, 0)` yields zero ore drops across a full cycle (sweeping off-center offsets such as `(±40, ±40, 0)` or `--aim-x 120 --aim-y 80` avoids boring straight through the `(0, 0, 0)` core into background rock). Switch asteroids if inner-core target ore stops dropping across full cycles.
4. **Scoop loose drops:** `Cutting Laser` ejects loose ore chunks into space rather than auto-depositing them. Poll `list_nearby` every tick and scoop matching drops within `2,500 m` via `take(ball_id)`. **Gotcha:** loose regolith chunks (e.g., `Inkstone`, `group_id: 5146` `Carbonaceous Regoliths`) still carry **`category_id: 25` (`Asteroid`)** — custom scoop filters must skip `group_id == 5012` (the asteroid body), **not** `category_id == 25` (or prefer `mine_asteroid.py`).

## Verified Cycle 8 Refining Yields (`Emergency Processor`)

- **`Soot` / `Shocked Bone` (`type_id: 98858`) → `Lampblack` (`21`, per unit):** **`863 kg Carbon`**, `388 kg Olivine`, `232 kg Organics`, `185 kg Iron sulfide`, `75 kg Serpentine` *(best all-in-one source for Tier-2 `Assembler` `r312`: `~34–36` units cover BOTH `Electric Heat` `Carbon` for `Heating Element` `r68` AND `20 t` `Olivine` for `Heat and Wear Resistance` in a single haul!)*
- **`Noble` (`24`, per unit):** **`1,488 kg Platinoids`** *(highest `Electric Heat` density per unit)*; **`Adamant` (`15`, per unit):** **`1,078 kg Silicon carbide`**, `276 kg Carbon`.
- **`Hollow Flint` → `Fieldstone` (`16`, per unit):** `357 kg Nickel-iron`, `1,523 kg Olivine`, `1,115 kg Pyroxene`, `214 kg Feldspar`, `196 kg Iron sulfide` *(reliable local structural-metal fallback when `Bloom` is scarce)*.
- **`Pitch` → `Bitumen` (`recipe_id: 13`, per unit):** `498 kg Organics`, `156 kg Olivine`, `96 kg Water`, `54 kg Carbon`, `40 kg Iron sulfide`, `21 kg Carbon Dioxide`, `19 kg Light Volatiles` *(too low in `Carbon` to farm `Heating Element`s — use `Lampblack`/`Adamant`/`Noble` instead)*.
- **`Prime Grist` / `Grist` → `Floe` (`23`, per unit):** `375 kg Water`, `154 kg Olivine`, `135 kg Organics` (loses `Adhesion`), `78 kg Light Volatiles`, `49 kg Pyroxene`, `39 kg Carbon Dioxide`, `17 kg Iron sulfide`. *(Strata note: off-center `Bitumen` pockets sit around `(±80, 0, 0)`, while center `(0, 0, 0)` yields `Inkstone`, `Floe`, and `Brimstone`.)*
- **`Basalt` (`20`, per unit):** `1,545 kg Pyroxene`, `1,107 kg Feldspar`, `152 kg Silica`, `60 kg Ilmenite` *(highest `Glass Formation` yield per unit)*.
- **`Shocked Spar` → `Pyroxenite` (`18`, per unit):** `2,070 kg Pyroxene`, `467 kg Nickel-iron`, `211 kg Iron sulfide`, `161 kg Feldspar`, `153 kg Olivine` *(recipe lists `98 kg Silica`, though live `Shocked Spar` drops yielded those 5 outputs — verify actual yields from `collect_output`)*.
- **`Bone` → `Inkstone` (`12`, per unit):** `1,346 kg Olivine`, `437 kg Pyroxene`, `365 kg Chromite-spinel` (`Resonance`), `142 kg Iron sulfide`, `134 kg Serpentine`, `96 kg Feldspar` (`Resonance` + `Glass Formation`), `49 kg Carbon`.
- **`Clinker` (`17`, per unit):** `1,376 kg Nickel-iron`, `1,104 kg Pyroxene`, `858 kg Olivine`, `230 kg Tetrataenite`, `223 kg Feldspar`, `168 kg Iron sulfide`, `112 kg Silica`, `84 kg Schreibersite`.
- **`Shocked Ingot` → `Bloom` (`22`, per unit):** `6,664 kg Nickel-iron`, `293 kg Iron sulfide`, `287 kg Schreibersite`, `177 kg Tetrataenite`; **`Brimstone` (`19`, per unit):** `1,717 kg Iron sulfide`, `612 kg Pyroxene`, `510 kg Nickel-iron`, `292 kg Chromite-spinel`, `261 kg Olivine`, `163 kg Copper`.
- **`Debris` (`158`, per 10 units):** `3 Control Frame`, `1,089.2 kg Organics`, `830.55 kg Silica`, `604.2 kg Nickel-iron`, `392 kg Copper`.
- **`Mummified Corpse` (`270`, per unit):** `1 Phase-Stable Wrap`, `11 kg Organics`, `3 kg Water`.
- **`Peridotite` (`r26`, per unit):** `2,666 kg Olivine`, `412 kg Pyroxene`, `332 kg Chromite-spinel`, `93 kg Feldspar` *(fast bulk source for `Olivine` + `Chromite-spinel`)*.
- **`Crude Matter` (`298` on `Emergency Printer` or Tier-2 `Printer` `97517`, `max_runs: 5`, not `Emergency Processor`, per 30 units):** **`~18,382 kg C-Fuel`, `~4,725 kg C-Salt`, `~0.939 kg Brine`** (live-verified across 11 runs; sole refining source of `C-Salt` and `Brine`; `Greenstone` `14` and `Evaporite` `27` yield `Salts`, not `C-Salt`). **Storage tip:** keep raw `Crude Matter` (`99388`, `0.0451 m³/unit`) unrefined until needed — **`2.22×` more compact** than refined outputs (`r298` runs in `3 s`).
- **`Coolant` (`99200`, `r285`):** `10 kg Coolant Gel` (`r63`) → `10` units `Coolant` (`0.001 m³`/u). Linking `Handling Room → Crude Matter Extractor` consumes **`~40–43` `Coolant` per full `C-Lens 60X`**.
- **`Girder` (`r301`) real yield:** outputs only **`3` Girders/run** for `1,350.1 kg NiFe + 199.0 kg Olivine` (**`450 kg NiFe` per `Girder`**, unlike `Structural Plate` `r69` at `150/run`).
- **Batch cap, runnable filtering, single-material rule & dual-input `NotEnoughMaterial` workaround:** `Emergency Processor` ore refining caps at `max_runs: 25` (`too_many_runs` above 25). When batch-refining runnable ore automatically, query `list_recipes(module_id, only_runnable=True)` (filter `kind == "refine"` and `runs_covered >= 1`) and call `start_job(..., runs=0)` to run all covered batches — always skip `component` categories/groups and denylist names matching `mummified`, `exotronic`, `corpse`, `body`, `exclave`, or `component` so salvage and ship parts are not ground down unintentionally. **Single-material trait rule:** trait-based crafting slots (e.g., `Glass Formation`, `Heat and Wear Resistance`, `Resonance`) **cannot mix** different qualifying material types across one slot (e.g., `Silica` + `Feldspar` will not combine for `Glass Formation`) — supply the full required mass from a single qualifying type. For dual-input `Structural` + `Reinforcement` recipes (`Structural Plate` `69` and `Girder` `301`), auto-pick can fail with `DigitalChemistryInputError_NotEnoughMaterial` by assigning all `Nickel-iron` to slot 0 and picking a short leftover stack (e.g., `Tetrataenite` `< 471 kg`) for slot 1. Fix by either refining `Pyroxenite`/`Inkstone`/`Floe` (`Pyroxene` draws `~190 kg/run`, `Olivine` `~208 kg/run`) or passing `item_ids=[<one_NiFe_stack_id>]` so the remaining `Nickel-iron` stacks fill slot 1 (`~451 kg/run`, minor Strength trade-off).

## Cycle 8 Fuel Bays, Generators & Stellar Array

- **See the `fuel` skill** for safety margin bands (`< 15%` triggers an immediate priority override to source fuel), burn rates, and full refueling procedures.
- **`C-Fuel` vs. `D-Fuel`:** Each **Fuel Bay** holds only **one** fuel type at a time; adding fuel of the same type blends quality irreversibly. Active bays of the same type drain together — take a Fuel Bay offline (`power_switch`) to hold a reserve (always keep at least one bay online when powering up).
- **Generator compatibility:** `Field Generator` takes `D-Fuel`; `Crude Generator` takes `C-Fuel` and handles dirty fuel better; `Emergency Generator` accepts either.
- **Self-sustaining `D-Fuel` ore chain:** Mine `Floe` (`23`), `Hoarfrost` (`28`), `Pitch`/`Bitumen` (`13`), or `Evaporite` (`27`) for `Water`/`Organics`/`Light Volatiles` → print `Oxidiser` (`recipe_id: 73`) → print `Field Fuel` (`recipe_id: 300`, `188.58 kg D-Fuel/run`).
- **Stellar Array (replaces Blackstart Cell):** Draws `0` power/fuel/CPU when fitted and produces `D-Fuel` directly as cargo until the hold is full (even on an unpowered ship).

## Guardrails & Return

- **Capacitor duty cycle:** Pause `stop_mining` whenever `capacitor < 75 GJ` (preserving the `>= 25%` / `~56 GJ` emergency Cast/Leap reserve) and resume at `~120–165 GJ`.
- **Threat, fuel & hull floors:** Check `list_ships` every `5–8 s` (dynamic `4× Ostler` patrols can spawn at mining sites/beacons after `~2–3 min`; abort immediately on any lock/attack or hostile inside `60 km` and bail out above `50–75%` HP) and `get_vitals` (`fuel`, `hull_damage`, `cargo_used / cargo_capacity`) every loop tick (`mine_asteroid.py` warns below `15%` fuel and aborts at `--fuel-floor`). Remember cargo is tied to individual bays (`list_cargo().containers`).
- **Safe cleanup & return:** Always run `stop_mining`, zero `set_flight_input`, and `stop()` (do not spam `stop()` — `ThrottleGeneric` cooldown) in `finally`. Scoop remaining nearby drops if cargo space allows, then `Cast` / `Leap` to a safe site or docked storage assembly (`storage` skill: `dock` + `activate_trade_protocol` / `put_in_storage` + `stack_all`). When relying on a **Mass Displacement Shield** (`60 s` activation), keep power ON and fuel topped off rather than powering down.

## Idle watchdog & debris fields (learned 2026-12-20)
- `mine_asteroid.py --idle-expected-s 20` (default): if no target-ore cargo gain or scoop occurs within 3x that time (60 s) it stops the beam, prints `idle_error: ...` in `abort_reason` and exits with code 3. `0` disables. Typical cause: `get_beam_state().failures` shows `MiningTargetYieldsNothing` (rock/debris piece exhausted).
- `Salvageable Debris` pieces (group 5133, radius ~26-43 m) yield only ~2-11 `Debris` each and then vanish. Use `scripts/mine_debris_field.py --character NAME --target 60` to hop piece to piece (nearest first). Verify progress with `list_cargo`, not script output.
