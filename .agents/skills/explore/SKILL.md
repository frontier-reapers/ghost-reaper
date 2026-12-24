---
name: explore
description: Cycle 8 galaxy exploration bootstrap guide — spawning safely, exiting Crèche 01, recovering owned wrecks first, building a Cast Vector Controller, Lanterns, and spare M-Lens with exact recipes and material sourcing, fitting/linking Cast modules, and running the multi-system exploration loop.
---

# EVE Frontier Cycle 8 Exploration Bootstrap

## 1. Spawn-to-Stargate Sequence (Fastest Path)

1. **Pick a safe spawn (`respawn` skill):**
   - Check `intel.py` and `memory.py list --category intel --q "hazard"` before choosing a respawn target. Avoid known lethal-sunlight Solo Spawns (e.g., high-flux G-class Solo Spawns at `> 600 K`).
   - **Crèche II / III Public Spawn (`method_index: 0`, preferred):** Merging with the companion `Assembly` gives `Leap` + `2× Leap Booster`s + `349.8 m³` cargo; follow the **`public-spawn` skill** (`.agents/skills/public-spawn/SKILL.md`) for interior beacon navigation, merge orientation, `fit_creche_leap.py`, and `Warp Scramble` exit.
   - **Solo / "Alone" Spawn (`method_index: 1`):** Spawns with `Leap` online **but `0` `Leap Booster`s** (sublight `~77.7 m/s`), yet provides a **Supply Dock** containing a **`Displacement Shield`** (`type_id: 99034`) and **`Anchor`**, **extra `Assembly` hulls** to dock and attach (`merge_section`), and **local NPCs/salvage sites** to clear. Follow the **`solo-spawn` skill** (`.agents/skills/solo-spawn/SKILL.md`), do not slowboat `> 10 min` (`transit` skill), and only reset to a Crèche Public Spawn if thermally lethal or genuinely deadlocked (`self-destruct` skill).
2. **Exit the Crèche cleanly:**
   - Follow `list_markers()` (`fly_to(..., distance=10)`) to the `Creche Guide Path` / `Landscape Entry Beacon`, dock & `merge_section()` with the companion `Assembly`, and fit `Leap` (interior) + `2× Leap Booster` on `facing: "y-"` (exterior).
   - If wedged in `Creche 01` mesh after 2–3 short `--no-go-around` backoffs (~2–3 min), **do not fight it** — apply a `self-destruct` cost-benefit reset immediately.
3. **Check owned wrecks BEFORE re-mining (`looting` skill):**
   - Query `python .agents/skills/pilot/scripts/memory.py list --category intel --q "wreck:"`.
   - If a recent owned `Survivor Wreck` sits in `77 K` shade near a reachable landmark (e.g., `Slingshot`, `Access Dock`, or `Landscape Entry Beacon`) with crafted `Structural Plate`, `Control Frame`, `Signal Wiring`, `M-Lens`, or `Cast` modules, Leap/transit there and recover it first instead of re-mining from zero.
4. **Stage in verified solar shade (`heat` skill):**
   - Craft and refine in `2.7–77 K` shade (`Shocked Ingot` umbra, `Access Dock`, or `Slingshot` shade). In binary star systems, align behind a large asteroid opposite the **nearest** `Sun` (`list_nearby(distance=1e14, group_ids=[6])`).
5. **Print a spare `M-Lens` FIRST:**
   - The starter `Chipped Lens` burns out mid-bootstrap (`NoCharges`). Always craft at least `1× M-Lens` (`recipe_id: 112`) from your first `Debris` `Silica` before your `Chipped Lens` expires.
6. **Build & fit `Cast Vector Controller` + `1–2× Lantern`, then cache surplus (`storage` skill):**
   - Fit `Cast Vector Controller` (`99222`) + `1× Lantern` (`99221`) for intra-system casting (`>= 2–3× Lantern` for neighboring stars), link them (`link_modules`), and verify `get_cast_quote()` before casting.
   - Offload surplus plates/frames/lenses to a persistent depot (`Smart Storage Unit` / `Field Storage`) before risky runs.

---

## 2. Verified Bill of Materials (1× Cast Vector Controller + 1× Lantern + 1× Spare M-Lens)

Target minimums to become Cast-capable with a fresh mining lens:

| Material / Intermediate | Required | Recommended Craft / Source |
|---|---:|---|
| **Structural Plate** (`98214`) | `637` units | `5` runs of `recipe_id: 69` → `750` units (add `+97` per extra Lantern) |
| **Control Frame** (`98376`) | `13` units | `5` runs of `recipe_id: 158` (`50 Debris`) → `15` frames (add `+1` per extra Lantern) |
| **Signal Wiring** (`98210`) | `9` units | `1` run of `recipe_id: 65` → `20` units |
| **Conductor Winding** (`98211`) | `4` units | `1` run of `recipe_id: 66` → `20` units (covers up to `5` Lanterns) |
| **`Resonance`-trait mineral** | `44.93 kg` | `42.12 kg` (CVC) + `2.81 kg` (Lantern); mine `Brimstone` → **`Chromite-spinel`** |
| **`C-Salt`** | `3.17 kg` | `C-Container`s, `Access Dock` holds, `Hauler Wreck`s, or `Crude Matter` (`298`) |
| **`Silica`** (`Optical Transmission`) | `977.94 kg` | `960 kg` (`24` Optics) + `17.94 kg` (`M-Lens`); `2` runs of `Debris` (`158`) yields `1,661 kg` |

---

## 3. Exact Cycle 8 Recipe Reference (`Emergency Processor` & `Emergency Printer`)

> [!NOTE]
> `list_recipes` and `preview_recipe` **require `module_id`** (the `Emergency Processor` or `Emergency Printer` ID from `list_modules()`). Always preview with `preview_recipe(module_id, recipe_id=...)` to verify exact qualifying stacks in cargo.

### Refining (`Emergency Processor`)

| `recipe_id` | Input (per run) | Time | Verified Outputs (per run) |
|---:|---|---:|---|
| **`158`** | `10` `Debris` (`99014`) | `3 s` | `3` `Control Frame` (`98376`) + `604.2 kg` `Nickel-iron` + `830.55 kg` `Silica` + `1,089.2 kg` `Organics` (`Adhesion`) + `392 kg` `Copper` |
| **`130`** | `Fossilized Exotronics` | `~300 s` | Caps at `max_runs: 5` — do not block the `Emergency Processor` when quick `1 s` refines are needed |
| **`22`** | `1` `Bloom` | `3 s` | Bulk `Nickel-iron`, `Iron sulfide`, `Tetrataenite`, `Schreibersite` |
| **`19`** | `1` `Brimstone` | `3 s` | `Iron sulfide`, `Pyroxene`, **`Chromite-spinel`** (carries **`Resonance`**!) |
| **`12`** | `1` `Inkstone` (`Bone`) | `1 s` | `Olivine`, `Pyroxene`, **`Chromite-spinel`** (`Resonance`), **`Feldspar`** (`Resonance` + `Glass Formation`), `Iron sulfide`, `Serpentine`, `Carbon` |
| **`270`** | `1` `Mummified Corpse` (`88765`) | `3 s` | `1` `Phase-Stable Wrap` (`98205`) + `11 kg` `Organics` (`Adhesion`) + `3 kg` `Water` (for `Thermal Salve`) |

### Printing (`Emergency Printer`)

| `recipe_id` | Output (per run) | Time | Exact Inputs (per run) |
|---:|---|---:|---|
| **`298`** | `C-Fuel` + **`C-Salt`** + `Brine` | — | `Crude Matter` |
| **`69`** | `150` `Structural Plate` (`98214`) | `5 s` | `1,366.45 kg` `Structural · Structural Metal Density` (`Nickel-iron`/`Copper`/`Platinoids`/`Tetrataenite`) + `150.57 kg` `Reinforcement · Rock and Metal Density` (`Nickel-iron`/`Copper`/`Chromite-spinel`/`Feldspar`/`Ilmenite`/`Platinoids`) |
| **`65`** | `20` `Signal Wiring` (`98210`) | `10 s` | `1,032.0 kg` `Signal Conduction · Solid Density` (`Nickel-iron`/`Copper`/`Iron sulfide`/`Carbon`/`Platinoids`/`Schreibersite`/`Tetrataenite`/`Magnetite`) |
| **`66`** | `20` `Conductor Winding` (`98211`) | `10 s` | `1,032.0 kg` `Electrical Conduction · Metal Density` (`Nickel-iron`/`Copper`/metal) |
| **`70`** | `12` `Optic` (`98216`) | `10 s` | `480.0 kg` `Optical Transmission · Mineral Density` (`Silica`) |
| **`54`** | `1` `Synthetic Lens Blank` (`98199`) | — | `24` `Optic` (`98216`) |
| **`112`** | `1` `M-Lens` (`95639`) | — | `1` `Synthetic Lens Blank` (`98199`) + `17.94 kg` `Optical Transmission` (`Silica`) — load with `load_charge(module_id, type_id=95639)` |
| **`316`** | `1` `Cast Vector Controller` (`Torchlighter`, `99222`) | `67 s` | `540` `Structural Plate` + `12` `Control Frame` + `42.12 kg` `Resonance` (`Chromite-spinel`/`Feldspar`/`Silica`/`Salts`) + `9` `Signal Wiring` |
| **`315`** | `1` `Lantern` (`Cast Torch`, `99221`) | `40 s` | `97` `Structural Plate` + `4` `Conductor Winding` + `2.81 kg` `Resonance` + `1` `Control Frame` + `4.0 kg` `Entanglement · Light Material Density · Quick Signal` (`C-Salt` — live preview value; earlier builds quoted `3.17 kg`) |

---

## 4. Sourcing Bottleneck Materials & Common Traps

1. **`Resonance` Trait Trap:** `Debris`-refined `Silica` often does **not** carry the `Resonance` trait! Never assume cargo `Silica` satisfies `315`/`316`; check `preview_recipe(module_id, recipe_id=316)` (`you_have >= 42.12`). Reliable sources of `Resonance` are **`Chromite-spinel`** from **`Brimstone`** (`recipe_id: 19`) on `Shocked Ingot` asteroids (`mining` skill) and **`Bone` → `Inkstone`** (`recipe_id: 12`, yielding both `Chromite-spinel` and `Feldspar` carrying `Resonance`).
2. **High-Efficiency `Debris` Run:** Mining `50 Debris` (`5` runs of `158`) gives all `15 Control Frames` plus `~4,153 kg Silica` (`4` spare `M-Lens`es worth) and `~4,981 kg` combined `Nickel-iron` + `Copper` for plates and wiring. Mine `Debris` + `Brimstone` first; only supplement with `Bloom` if short on structural metal.
3. **`C-Salt` Sourcing & Dock Checks:** Check `C-Container`s near Crèche exteriors/salvage fields, `Access Dock` / `Supply Station` `dock_hold`s (`dock` → `list_dock_hold()` → `take_from_dock(item_id=0)`), `Hauler Wreck`s (0 hostiles only), or extract/refine `Crude Matter` (`recipe_id: 298`). Note that `list_nearby(distance=10000)` at standoff can miss an `Access Dock` or `Supply Station` just outside `10 km` or still resolving — query `MemoryDB` + `list_nearby(distance=100000)` before concluding no dock exists, and never attempt to dock at a `Quarrier`-guarded `Access Dock` without clearing hostiles first (`0` hostiles gate).
4. **Keep `Cutting Laser` Loaded:** `load_charge(module_id, type_id=95639)` takes **`type_id`** (`95639` for `M-Lens`, `83463` for `Recycled M-Lens`), not `item_id`.

---

## 5. Fitting, Linking, Casting & System Exploration Loop

### Fitting & Linking
1. **`Cast Vector Controller` (`Torchlighter`, `99222`) is an INTERIOR module**, whereas **`Lantern` (`Cast Torch`, `99221`) is an EXTERIOR module**:
   - Fit `Cast Vector Controller` with `list_fit_spots(item_id=<CVC_ITEM_ID>)` → `install_module(...)`.
   - Fit each `Lantern` with `list_exterior_spots(item_id=<LANTERN_ITEM_ID>)` → `install_exterior_module(...)`.
2. Check section load limits via `list_sections()` (`load_t / limit_t`, max `15` exterior modules).
3. `install_exterior_module` is asynchronous (`pending: true`) — poll `list_modules()` until each module appears fitted before calling `link_modules` or `set_module_online`.
4. Link each `Lantern` (`Cast Torch`) to the `Cast Vector Controller`, link any `Directional Scanner` (`95322`) to `Gravity Sensor`, bring them online, and verify with `list_module_links()`.

### Safe Casting & System Survey Loop
1. **Cast Safety Gate:** Call `list_cast_targets()`, filter out star landmarks (`- S1`, `- S2`, `Sun` even when labeled `"kind": "site"`), and verify `get_cast_quote(target_id)` shows:
   - `arrival >= 1.0` (`arrival == 0.0` burns fuel and strands you in place!)
   - `fuel_short == false` and round-trip fuel margin (`>= 35%` per `fuel` skill)
   - `temperature_k < heat_limit_k` — **IMPORTANT:** `get_cast_quote().temperature_k` reports **ship/cast-charge heat only, NOT destination solar temperature**. Also compare the target's distance against the system star(s) in `list_cast_targets` / `list_landmarks`: sites within a few Gm of a star (e.g., `Tallyport` orbiting near the primary star) can land in `> 650 K` sunlight despite a cold cast quote, so always run `get_temperature()` immediately on arrival and be ready to Cast out.
2. **Plot & Commit (including open-space hops & Sun-blocked gates):** `cast_plot` → wait until aligned → `cast_commit()`. In small systems where the Star lies directly between two gates, run `.agents/skills/transit/scripts/cast_transit.py check` / `cast-gate` (or `transit-hop`) so it automatically doglegs off-axis around the Sun. For arbitrary deep-space coordinates (e.g., off-ecliptic bases), pass `cast_plot(target_id=0, distance=<m>, x=..., y=..., z=...)` (`~4 m` pinpoint accuracy). `get_cast_status().arrival.outcome == "arrived"` retains the *previous* cast's outcome while a new cast is charging — confirm arrival via `phase.name == "landing"` with `phase.left_s == 0.0` (and verify `get_ship_state().position` changed). Note that `cast_commit()` immediately enters flight suppression (`suppressed` error if calling `stop()`/`set_flight_input` right after); if aborted or needing `Leap`/`fly_to`, call `cast_abort()` first so flight commands are not suppressed.
3. **Per-System Exploration Routine:**
   - Jump Stargate (`jump_gate`) or Cast to Stargates/sites.
   - Run `sync_galactic_intel.py` to record the system, celestials, gates, and star-map neighborhood.
   - Run `trilaterate.py snapshot` at non-coplanar vantage points (`solve` once `>= 4` measurements pass confidence gates).
   - Log orbital hazards (`dangerous`/`caution`/`safe`), `Rift`s, `Brimstone`/`Crude Matter` nodes, and `Access Dock`s via `intel.py`.
   - Keep `objectives.py` and `activity.py` updated at each milestone.

### Interstellar Cast Gates & Multi-Torch Trade-offs
1. **Stargate Islands:** `get_topology_snapshot` can confirm closed Stargate components (e.g., closed ~29-system starter Stargate islands); escaping them requires an **interstellar Cast** (`get_cast_quote(target_id=<SYSTEM_ID>)`).
2. **Interstellar Cast Ship Requirements (~16–20 ly baseline):**
   - **Power (`wall_mw >= 9.9 MW`):** Starter `Emergency Generator`s (`recipe_id: 93`, `1.85 MW` — note `recipe_id: 93` `"Power Generator"` prints `Emergency Generator`, not an `18 MW` `D-Reactor`) are insufficient alone without `6+` units across extra sections or a `D-Reactor`.
   - **Capacitor (`>= 327 MJ`):** Fit `3+` `Capacitor`s (`129`) — `2×` starter `Capacitor`s (`257 MJ`) fall short.
   - **Fuel (`>= 6,502 kg` D-Fuel):** Fit `13–14×` `Fuel Bay`s (`85`); starter `4×` (`1,998 kg`) only supports in-system Casts.
   - **Accuracy & Emitter Geometry (`3×` `Cast Torch`):** `2×` torches yield `~26.2 ly` `landing_spread`; `3×` torches tighten spread `~94,600×` (`~2.62e12 m`), but double in-system `fuel_open_kg` (`66.5 kg → 133.2 kg`). Moving `2× Cast Torch` closer together **increases** `fuel_open_kg` (`108.8 → 173.5 kg`) and risks `RefuseShipOutsideField ("Your ship does not fit inside its own field")`; mount them on **opposite ends** of the hull (e.g., `Root y+` vs `Extension down/y-`). A collinear linear row of `3×` `Cast Torch` gives `arrival: 1.0` along cardinal axes (`±X, ±Y, ±Z`) and aligned targets, yet can return `arrival: 0.0` on off-axis diagonal vectors — arrange `3×` torches in a non-collinear triangle when optimizing multi-axis coverage and interstellar `landing_spread`. **Offline the 3rd `Cast Torch`** via `set_module_online(module_id, false)` for routine in-system hops, and re-online it before interstellar Casts.
3. **Thermal Generator Throttling:** Above `~600 K` internal temperature, `Emergency Generator` (`1.81 MW`) throttles to `~0.59 MW`, stalling capacitor recharge until cooled in `2.7 K` umbra.
4. **Cargo vs. Fixed Interstellar Cast Costs (Observed):** Jettisoning `170.97 m³` of bulk ore/debris (`payload_kg: 3.13M → 2.76M kg`) reduced `wall_mw` (`12.31 → 11.32 MW`) and `fuel_travel_kg` (`7,610.6 → 6,503.5 kg`) on a `~26 ly` interstellar hop, while `fuel_open_kg` (`8,849.7 kg`) and `charge_need` (`1,258.7 MJ`) stayed fixed.

### `Torch Ejector` (`deploy_cast`, `99464`) & Caustic Bubble-Size Gate
1. **Build & Kit Rules:** Interior **`Torch Ejector`** (`recipe_id: 318` on `Emergency Assembler`, `281 s`, **`8.0 m³`**, `0.0 MW` passive — fits in dozens of small interior spots with **zero bay conflict** with a `128 m³` `Displacement Shield`) requires `28 Girder`, `10 Conductor Winding`, `45 Control Frame`, `12.8 kg Resonance`, and **`40.0 kg Brine` (`Chirality`)**. It bypasses interstellar `wall_mw` and direct fuel bills (`walled: false, fuel_kg: null`) even while fitted Torches remain on the hull. **Trade-off:** `get_cast_quote(..., lanterns=N)` requires strictly `lanterns=min(3, cargo_torches)` (`not_the_kit` otherwise), and cargo `Cast Torch`es are **permanently consumed** when `deploy_cast` starts. `charge_torches()` drains ship `Capacitor` into **3 non-contiguous cargo Torches** (sort `charged["torches"]` by `charge` desc and select `charge > 0` `item_id`s), and `deploy_cast()` still requires ship `Capacitor >= charge_need` (`RefuseReachCharge` if fired before recharging — `cast_transit.py deploy-cast` polls `get_vitals().capacitor`).
2. **Ray obstruction, `LS` placeholders & Caustic overshoot (`arrival: 1.0` is NOT enough):** Clear interstellar rays scale at exact `landing_spread = 3.000e-6 × distance_m`. Passing within `~12–20 ly` of an intervening star triggers `break_chance > 0` (even `1e-15`) and inflates spread **`1,400×–8,000×`** (even `break_chance: None` can outlier at `1,645×`; bypass intervening stars via free NPC stargate hops). Unvisited `get_map_info` `LS` bubble sizes are **inflated placeholders** (e.g., `~35,000 LS → ~8,000 LS` on visit), and live `deploy_cast` landing offsets reach **`4–5×`** quoted `landing_spread`. Always run `cast_transit.py quote-deploy --system "<NAME>" --lanterns 3` (or `sweep-deploy` to rank candidates) first and require `break_chance` `None`/`0` AND **`landing_spread <= 0.20 × visited_bubble_m`** (`0.20` conservative default).
3. **Golden Reserve Rule & Repeated-Miss Stop-Loss:** Never gamble your last `3–5` cargo Torches on an unvisited or small-bubble target (`spread_ratio > 0.25`) if a verified large catch system (e.g., `ECC-DKL`, `0.23×`) is clear — `cast_transit.py deploy-cast` enforces `--min-reserve-torches 3` by default (override only with `--allow-last-shot`). If a `1.00×` clear-ray unvisited target misses `>= 2–3` times (e.g., `E04-SHL` missed `3/3` at `31.5 ly / 0.89 Tm`), **stop repeating the same blind shot** and escalate to a closer stepping-stone system (`< 15–20 ly`) or a **`Locus` (`99418`)** catch gate.
4. **Prefer `Locus` (`99418`) for small-bubble targets & Caustic recovery:** Systems with small bubbles (e.g., `~2,000 LS` = `0.62 Tm`) need a **`Locus`** catch gate rather than blind `deploy_cast`. Inside a Caustic, casting to its `0.0 ly` parent runs `within_system: true` without exiting, and forward casts past the parent star are ray-obstructed (`614×–2,430×`; a `10 Tm` perpendicular hop inside a Caustic changes `landing_spread` by `0.0000 Tm`). First run `cast_transit.py sweep-deploy` to find a **clear backward-hemisphere non-`0.0 ly` visited catch system** (`break_chance: None`, `landing_spread <= 0.20 × real_bubble`, live-verified escape without a `Locus`); if none is clear/large enough, preserve the ship under `Displacement Shield` for a `Locus` rescue, or use `self_destruct` → `sever_connection` → `respawn_at` (live-verified clean in Cycle 8). Always wait for `Displacement Shield`'s `~70 s` spin-down `cooldown == false` (`list_abilities`) before calling `deploy_cast`, or the formation fizzles and permanently expends the laid Torches.

### Gate & Reapers Arsenal MCP Gotchas (Observed)
- **NPC Stargates use `jump`, not `jump_gate`:** `jump_gate` is only for Smart Gates and fails with `not_a_gate` on NPC Stargates.
- **`reapers-arsenal` `search_systems` & `get_system_details`:** `search_systems` filter param is **`search`** (not `q`), and `get_system_details` takes `<worldId>:<solarSystemId>`.
- **`create_systems` → `submit_system_survey` ID format:** Newly registered systems require `<worldId>:<solarSystemId>` (bare numeric IDs return `not_found`).
- **`submit_sitrep` `assemblyId`:** Client `ball_id`s are rejected with `invalid_assembly_id`; put them in `observedFact` / `evidenceNote`.
- **White Dwarf spectral classes (`DA5`, `DC6`, `DC7`):** `reapers-arsenal` `submit_system_survey` rejects these values against its `spectralClass` enum; omit `spectralClass` (`partially_reported`) when submitting surveys for those systems.
- **`list_objectives` requires `worldId`:** Omitting `worldId` returns `invalid_world_id`; pass the configured world ID explicitly.
