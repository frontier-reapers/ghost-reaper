---
name: solo-spawn
description: Operate, bootstrap Leap Boosters, deep-bore asteroids, fight NPC groups at 10 Hz, loot the Supply Dock (Displacement Shield and Anchor), attach extra assemblies, and reset cleanly in a Cycle 8 Solo ("Alone") Spawn in EVE Frontier. Use when spawning via Solo Spawn (method_index: 1), crafting starter Leap Boosters, mining deep asteroid strata, looting the Solo Spawn Supply Dock, merging extra assemblies, or clearing Solo Spawn NPCs.
---

# EVE Frontier Solo ("Alone") Spawn Playbook

## 1. What Is Achievable in a Solo Spawn

Choosing **Solo Spawn** (`method: "Solo Spawn"`, `method_index: 1`) places you outside the Crèche in a pre-merged 3-section hull (`Exclave General Root 02` + `Exclave Utility Section 01v11` propulsion section + `Exclave Utility Section 01v07` utility section, `Propulsion Engine R10`, `4× Fuel Bay`, `349.8 m³` cargo, **`Leap` online**, and **`0` `Leap Booster`s** fitted).

While `list_objectives()` shows `0 / 0` (no tutorial guidance) and unboosted flight is capped at sublight (`~77.7 m/s`), Solo Spawn grids are self-contained bootstrap arenas with four core assets:

1. **Pre-Seeded `Leap Booster` Materials + Local Asteroid Strata:**
   - Your starter hold is pre-seeded with `80 × Structural Plate` (`98214`), `592.0 kg Silicon carbide` (`96715`), and `2 × Thermal Salve` (`95340`).
   - Mining a local asteroid (`Shocked Mire` / `Shocked Ingot`) yields `Bloom` (plus deeper strata ores when drilling one spot straight down) — refining just **`1 × Bloom`** gives enough `Nickel-iron` to print `Conductor Winding` (`66`) and **`2 × Leap Booster`** (`343`).
2. **Local NPC Group, Salvage & Extra `Assembly`:**
   - Guarded sites/signatures near Solo Spawns host small NPC groups (e.g., Conservator Drones such as `Quarrier`, `Caird`, `Luthier`), salvageable wrecks/debris, `Mummified Corpses`, and loose/abandoned **`Assembly`** hulls you can dock with and attach (`merge_section`).
3. **Supply Dock (`Displacement Shield` + `Anchor`):**
   - The Solo Spawn **Supply Dock** (`Supply Dock` / `Supply Station` / `Access Dock`) holds a ready-made **`Displacement Shield`** (`type_id: 99034`, `128 m³`, `~10.43 t`) and **`Anchor`**, plus refueling/dock services — bypassing the `Brine` / `Crude Matter` crafting chain (`displacement-shield` skill).
4. **Solar Shade (`2.7–77 K`):**
   - Large local asteroids (`Shocked Ingot` / `Shocked Mire`) and docks cast deep umbra for safe crafting and cooling (`heat` skill).

---

## 2. Immediate Post-Spawn Triage

1. **Thermal & threat check first:** Call `get_temperature()` and `list_ships()`.
   - If spawning in lethal sunlight (`> 600 K`, e.g., `G.J7B.S31` at `670.8 K`) with no reachable shade before Shell heat death, execute an immediate `self_destruct` reset (`self-destruct` skill).
   - Otherwise, note nearby asteroid/dock shade (`external < 200 K`).
2. **Power up & restore flight control:** Run `.agents/skills/pilot/scripts/power_up.py` (or `set_ship_power(on=true)`), call `open_view(view="inflight")`, and zero all 6 `set_flight_input` axes (`pitch`, `yaw`, `roll`, `vertical_strafe`, `horizontal_strafe`, `brake`).
3. **Survey the full grid before moving:** Because `list_nearby` truncates at `60–100` objects, query:
   - `list_nearby(distance=100000)` (also filter `category_ids=[25]` for asteroids and `group_ids=[6]` for Suns),
   - `list_sites()`, `list_signatures()`, `list_markers()`, `list_ships()`,
   - `python .agents/skills/pilot/scripts/sync_galactic_intel.py` and `python .agents/skills/trilateration/scripts/trilaterate.py snapshot`.

---

## 3. Step 1 — Deep Single-Spot Borehole Mining (`scripts/bore_mine.py`)

Do **not** skim blindly across an asteroid's surface. Composite asteroids (`Shocked Mire`, `Shocked Ingot`, etc.) are cut along the crosshair ray (`start_mining` / `aim_mining`), and deeper pockets can hold higher-value materials beneath the outer crust:

- If a `Material Analyzer` is fitted, inspect `get_rock_analysis(ball_id)` first.
- Hold **one fixed aim point** (default `(0, 0, 0)` toward rock centre) with `Cutting Laser` while `hitting == true` to bore a single deep hole straight into the interior strata; only step in a tight micro-ring (`±35 m`) if `hitting` stays `false` for `>= 4` consecutive ticks (punched through / face cleared).
- Scoop every ejected chunk within `2,500 m` via `take(ball_id)` and watch the chronological `ore_timeline` to catch transitions from outer crust (e.g., `Bloom`) to deeper strata ores.

```bash
python .agents/skills/solo-spawn/scripts/bore_mine.py --character "<CHARACTER>" --target-ball-id "<ASTEROID_BALL_ID>" --max-seconds 180
```

*(Keep `>= 10 m³` cargo headroom and preserve capacitor `>= 75 GJ`; always craft a spare `M-Lens` `recipe_id: 112` once you refine `Debris` `Silica` so your `Chipped Lens` never strands you mid-run.)*

---

## 4. Step 2 — Solo Spawn Starter Kit: Crafting & Fitting `2 × Leap Booster` (`scripts/bootstrap_boosters.py`)

Your Solo Spawn starter hold (`Cargo Hold`) is **pre-seeded** with exact intermediates for **`2 × Leap Booster`**:
- **`80 × Structural Plate`** (`98214`) = `2 × 40`
- **`592.0 kg Silicon carbide`** (`96715`, `Hot Pressure Strength`) = `2 × 296.0 kg`
- **`2 × Thermal Salve`** (`95340`)

You only need **`14 × Conductor Winding`** (`98211`, `7` per booster) to finish both boosters.

### Exact Manufacturing Chain
1. **Refine `1 × Bloom`** (`Emergency Processor`, `recipe_id: 22`, `1 s`) → yields **`6,664.0 kg Nickel-iron`** (`Electrical Conduction · Metal Density`), plus `Iron sulfide` and `Tetrataenite`.
2. **Print `1` run of `Conductor Winding`** (`Emergency Printer`, `recipe_id: 66`, `10 s`, consumes `1,032.0 kg Nickel-iron`) → outputs **`20 × Conductor Winding`** (`14` used, `6` left over).
3. **Print `2` runs of `Booster` (`Leap Booster`, `type_id: 98872`)** (`Emergency Printer`, `recipe_id: 343`, `2 × 15 s = 30 s`) → consumes `80 × Structural Plate` + `14 × Conductor Winding` + `592.0 kg Silicon carbide` → outputs **`2 × Leap Booster`**.

### Critical Fitting Rule: Propulsion Section `facing: "y-"` Only
> [!IMPORTANT]
> Solo Spawn hulls have 3 sections (`Exclave General Root 02`, `Exclave Utility Section 01v11` holding `Leap` / `Propulsion Engine R10` / `Thruster`s, and `Exclave Utility Section 01v07`).
> **Always mount both `Leap Booster`s on `facing: "y-"` of the propulsion section (`Exclave Utility Section 01v11`)!**
> Live testing proved that mounting a `Leap Booster` on `facing: "y-"` of the secondary utility section (`Exclave Utility Section 01v07`) can leave it stuck **`online: false`** even after `set_module_online(..., online=true)` returns `issued: true, changed: true`. Uninstalling and reinstalling onto the propulsion section's `facing: "y-"` immediately lets both boosters come **`online: true`**.

Run the automated Loop 1 bootstrap script:

```bash
python .agents/skills/solo-spawn/scripts/bootstrap_boosters.py --character "<CHARACTER>"
```

Once verified (`Leap` + `2 × Leap Booster` all `online: true`), use `.agents/skills/pilot/scripts/leap_to.py` for ~2.5 km/s grid transit.

---

## 5. Step 3 — 10 Hz Combat, Salvage & Attaching Extra Assemblies (`scripts/solo_combat.py`)

1. **Transit to the NPC site:** Use `leap_to.py` stopping at safe engagement standoff (`~20–25 km`, or `~5–8 km` if engaging with `Cutting Laser`), verify thermal safety (`external < 250 K` preferred), and check `list_ships()`.
2. **Clear all hostiles at 10 Hz:** Solo Spawn starter hulls only carry a `Cutting Laser` (`skill_shot` beam) unless you have printed/looted a `Needle` or turret. `scripts/solo_combat.py` runs `get_direction` + finite-difference angular lead + `aim_weapon` at **`10 Hz`** (throttling `get_vitals`/`list_ships`/`get_beam_state` to `1 Hz`), respects capacitor floors (`70 GJ` / `110 GJ`), and bails out with `Leap` if hull damage exceeds threshold:
   ```bash
   python .agents/skills/solo-spawn/scripts/solo_combat.py --character "<CHARACTER>" --allow-cutting-laser --max-seconds 120
   ```
   - If hull damage climbs or capacitor/heat gets tight, let `solo_combat.py` bail out, cool/recharge (or pulse `Hull Repairer` in open cool space), and re-engage until `list_ships()` shows `0` hostiles.
3. **Enforce the `0` hostiles gate & salvage (`looting` + `corruption` skills):**
   - Only loot wrecks (`list_nearby`, `list_container`, `loot` / `take_from_container`) once `0` hostiles remain on grid.
   - Avoid looting `Contaminated Neuron`s unless ready to manage Shell `Corruption` (`corruption` skill).
4. **Inspect & attach any extra `Assembly` (`docking` + `assembly` skills):**
   - Check `list_sections()` against the **15 exterior module cap** and connector `load_t / limit_t`, preview first, then merge:
   ```bash
   python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --ball-id "<ASSEMBLY_BALL_ID>" --lane connect --merge-preview
   python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --ball-id "<ASSEMBLY_BALL_ID>" --lane connect --merge
   ```
   - Audit `list_modules()` and `list_cargo()` afterward for recovered weapons, `Cast` parts, extra bays, or lenses, and verify `power_load <= power_output`.

---

## 6. Step 4 — Supply Dock: `Displacement Shield`, `Anchor` & Services

1. **Leap to the Supply Dock** (`leap_to.py --stop-distance 500 --final-distance 200`). Confirm `0` hostiles around the dock.
2. **Dock, refuel, inspect & take all (`docking` + `displacement-shield` skills):**
   ```bash
   python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --ball-id "<DOCK_BALL_ID>" --refuel --take-all
   ```
3. **Inspect & fit loot:** Check `list_cargo()` and `show_info(type_id=...)` for `Displacement Shield` (`type_id: 99034`, `128 m³`, `~10.43 t`), `Anchor` (`type_id: 99419`), and any bonus items. Fit `Displacement Shield` internally via `list_fit_spots` → `install_module` (keep it **inactive** until parked in cool shade for offline protection), then undock cleanly (`dock_assembly.py --undock`).

---

## 7. Step 5 — Completion & Reset Loop (`self-destruct` + `respawn`)

Once the Solo Spawn area is cleared and cataloged (deep asteroid ores, NPCs, salvage, extra assembly, and Supply Dock loot):
1. Record notable intel/findings in `MemoryDB` (`memory.py add`) and `intel.py`.
2. Call `self_destruct(confirm=true)` → poll `get_respawn_state()` until `death_screen` → `sever_connection()` → `respawn_at(..., method_index=1)` (excluding known `> 600 K` lethal spawns like `G.J7B.S31`), then `power_up.py` to start the next Solo Spawn cycle.

---

## 8. Empirical Solo Spawn Field Notes (Cycle 8 `liminality`)

*(Updated continuously across live Solo Spawn validation runs.)*

### Recon Run (`F5K|221`, `30019815`, `Crèche II` Solo Spawn)
- **Thermal profile:** Spawns in **`708.7 K` external sunlight** (`overheat_at: 500.0 K`), with `Shocked Ingot` (`2.5 km` away) and `Supply Station` (`75.4 km` away) both casting **`2.7 K` solar shade**. Flying `~3.6 km` into `Shocked Ingot` umbra took `~46 s` and cooled `internal` below `400 K` (`7` Shell Heat points).
- **Deep single-spot borehole (`Shocked Ingot` `9223372036834444123`):** Holding `(0, 0, 0)` from `278 m` in `2.7 K` umbra revealed clear vertical stratification:
  - `t=11.2–43.6 s` (outer crust, 4 drops): **`36 × Brimstone`** (`9/drop` → `Chromite-spinel` `Resonance` + `Iron sulfide`/`Pyroxene`/`Nickel-iron`/`Copper`).
  - `t=54.3–63.8 s` (deeper stratum, 2 drops): **`12 × Bloom`** (`6/drop` → `6,664 kg Nickel-iron`/unit).
- **`Leap Booster` bootstrap (`bootstrap_boosters.py`):** Refined `1 × Bloom`, printed `20 × Conductor Winding` (`66`) and `2 × Leap Booster` (`343`), mounted both on propulsion section `facing: "y-"`, and verified `~2.5 km/s` Leap speed (`64 s` end-to-end).
- **`Supply Station` vs. `Access Dock`:** In `F5K|221`, `Supply Station` (`9223372036821367893`, `~4 km` radius `Large Collidable Object`) returned `NotDockable` and served as a `2.7 K` shade landmark, while the dockable **`Access Dock` (`9223372036853181286`)** sat `27.5 km` away inside the `1C77B` cluster (`3 × Quarrier` + `Assembly #O6-ULQ5` + `Abandoned Wreck` + `Salvageable Section`).
- **Combat & script fixes learned:**
  - `leap_to.py` previously compared `speed` to live `get_ship_state().max_speed` while `Leap` was active (which rises to `2,527 m/s`), causing false `leap_ineffective` aborts; fixed to compare against pre-Leap `sublight_max_speed`.
  - `Cutting Laser` (`range: 11,708 m`, `Beam Ramp Peak: ×2.3` over `16 s`) is a **hitscan beam** — applying angular velocity lead (`lead_seconds = 0.25`) while flying at `77 m/s` caused `aim_weapon` to miss; zeroing lead (`lead_seconds = 0.0`) and stopping steady at `~2.5 km` fixes tracking and lets the beam ramp.

### Run #1 Summary (`J51|221`, `30019794`, `Crèche III` Solo Spawn)
- **Thermal profile & grid layout:** Spawned in `470.4 K` sunlight (`overheat_at: 500.0 K`), with `Shocked Ingot` at `2.56 km` (`2.7–177.9 K` umbra), `252LV` (`3 × Quarrier` + `Assembly #WN-2QEF` + salvage) at `49.0 km`, `Supply Station` at `75.4 km`, and `Slingshot` at `98.8 km`.
- **Deep single-spot borehole (`Shocked Ingot` `9223372036840482594`):** `90 s` bore at `(0, 0, 0)` revealed a second crust variant: `t=9.9 s` yielded **`7 × Clinker`**, then `t=16.4–76.7 s` (9 drops) yielded **`54 × Bloom`**.
- **Boosters & Leap (`bootstrap_boosters.py` + `leap_to.py`):** Offlined `Headlight`s/`Headlight Controller` (`0.01 MW` each), crafted and fitted `2 × Leap Booster` on propulsion section `facing: "y-"`, and completed a single-hop `46.9 km` Leap to `252LV` (`2,521 m/s`, `365.8 m` arrival).
- **10 Hz Combat validation (`solo_combat.py` + `GhostSession` `mcp_reuse`):**
  - Starter `Cutting Laser` is mounted **`facing: "x+"`** (starboard broadside). Aligning the `x+` hemisphere via `turret_alignment_input` + `stop()` + zero-lead hitscan `aim_weapon` (`3.9 Hz` steady loop via persistent `mcp --reuse-connections` pipe) held continuous lock and ramped damage **`15 → 20 → 24 → 28 → 31 → 39` dmg/hit** (`~0.4 s`/tick), destroying `Quarrier` `9223372036845204943`.
  - **Operational limit observed:** Firing `Cutting Laser` continuously in `470.4 K` sunlight drove ship `internal` heat to `950.3 K` after `Thermal Salve` expired (`35.4 s`), and tanking multiple `Quarrier`s (`31–86` dmg/hit) pushed `hull_damage` to `1,877.6 / 2,100` across the fight and retreat — bail out to asteroid umbra to cool between kills when fighting with `Cutting Laser` without a `Hull Repairer`.

### Run #2 Summary (`GES|V11`)
- *Pending validation run.*
