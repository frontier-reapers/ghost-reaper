---
name: solo-spawn
description: >-
  Operate, bootstrap Leap Boosters, deep-bore asteroids, dock at both Supply Station (Supply Dock: Displacement Shield and Anchor) and Abandoned Wreck (Access Dock: Thermal Salve and Directional Scanner), fight NPC groups via Loop 1 combat, attach extra assemblies, and reset cleanly in a Cycle 8 Solo ("Alone") Spawn in EVE Frontier. Use when spawning via Solo Spawn (method_index: 1), crafting starter Leap Boosters, mining deep asteroid strata, looting Supply Dock or Access Dock, merging extra assemblies, or clearing Solo Spawn NPCs.
---

# EVE Frontier Solo ("Alone") Spawn Playbook

## 1. What Is Achievable in a Solo Spawn

Choosing **Solo Spawn** (`method: "Solo Spawn"`, `method_index: 1`) places you outside the Crèche in a pre-merged 2-section hull (`Exclave General Root 02` + `Exclave Utility Section 01v11` propulsion section, `Propulsion Engine R10`, `4× Fuel Bay`, `349.8 m³` cargo, **`Leap` online**, **`0` `Leap Booster`s** fitted, expandable to 3 sections via nearby abandoned `Assembly` hulls such as `Exclave Utility Section 01v07`).

While `list_objectives()` shows `0 / 0` (no tutorial guidance) and unboosted flight is capped at sublight (`~77.7 m/s`), Solo Spawn grids are self-contained bootstrap arenas with distinct landmarks and two separate docks:

### Solo Spawn Grid Landmarks

| Landmark (`type_id`) | Typical Offset | Hostiles / Thermal Notes | Assets & Services |
| --- | --- | --- | --- |
| **Asteroid** (`Shocked Ingot` / `Shocked Mire`) | `~2.5 km` | Unguarded; `2.7–77.0 K` solar umbra behind rock opposite nearest `Sun` | Deep single-spot borehole yields `Bloom` (plus deeper strata ores) to refine & print `Conductor Winding` + `2 × Leap Booster`. |
| **`Supply Station`** (`99611`) → **`Supply Dock`** (`97523`, `kind: "quay"`) | `~75.4 km` | Unguarded; asymmetric `1.1–2.6+ km` collision mesh; `Supply Dock` sits **`~842 m` offset on the `180°` opposite face** (occluded from spawn/sunward side); `2.7 K` docked shade | **`1 × Displacement Shield`** (`99034`, `128.0 m³`, `~10.43 t`), **`1 × Anchor`** (`99419`, `96.0 m³`), and `D-Fuel` refueling (`24.9 m` capture when `y+` nose is unblocked). |
| **`Abandoned Wreck`** (`98664`) → **`Access Dock`** (`99591`, `kind: "dock"`) | `~48–49 km` | Guarded by **`3 × Quarrier`** Conservator Drones (and a second `Abandoned` / loose **`Assembly`**); `Access Dock` / wreck shadow offers `2.7 K` shade once clear | **`Access Dock`**: `2 × Thermal Salve`, `1 × Directional Scanner`, `D-Fuel` refueling. **Salvage**: `Mummified Corpse`s (`take`), `Cuttable Container Debris` (`Salvageable Section`/`Scrap`/`Debris`), plus loose **`Assembly`** (`--lane dock` merge). |
| **`Slingshot`** | `~98.8 km` | Static keeper Assembly | Outer grid anchor & transit landmark. |

### When to Pick Solo Spawn Over Public Spawn
Solo Spawn starts with **`4× Fuel Bay` (`1,997.8 kg`)** and a free **`Displacement Shield` (`99034`)** at `Supply Dock`, making it strictly better than a 3-bay (`1,498 kg`) Public Spawn for **long 10–12 gate transits + interstellar builds** once `2× Leap Booster`s are bootstrapped (~5 min). On Cycle 8 Stillness, both `Access Dock` and `Supply Dock` expose berths on `--lane quay` (pass `--no-go-around` if `cancelled` near `160 m`); after undocking flush (`3.4 m`), fly `~470 m` straight out (`go_around=False`) before calling `leap_to.py`.

### Recommended Run Order

1. **Triage & bore-mine in asteroid umbra (`~2.5 km`):** Cool `< 150 K`, bore `Bloom`, run `bootstrap_boosters.py` (`2 × Leap Booster` on propulsion `y-`).
2. **Visit unguarded `Supply Station` → `Supply Dock` first:** Dock cleanly with your unobstructed 2-section hull (`y+` `Docking Clamp` clear) to loot **`Displacement Shield`** (`99034`) + **`Anchor`** (`99419`) and top off `D-Fuel` **before** merging any extra `Assembly` forward onto `y+`.
3. **Clear `Abandoned Wreck` (`~49 km`), loot `Access Dock` & salvage, then merge extra `Assembly`:** Use pre-cooled umbra combat sorties (`< 120–150 K`), enforce `0` hostiles, loot `Access Dock` (`2 × Thermal Salve`, `1 × Directional Scanner`), scoop salvage, and merge the extra `Assembly` (`--lane dock`, preferring `x+`/`x-` side connectors if keeping `y+` clear for `quay` docks).

---

## 2. Immediate Post-Spawn Triage

1. **Thermal & threat check first:** Call `get_temperature()` and `list_ships()`.
   - If spawning in lethal sunlight (`> 600 K`, e.g., high-flux Solo Spawns at `~670 K`) with no reachable shade before Shell heat death, execute an immediate `self_destruct` reset (`self-destruct` skill).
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

Run the automated Loop 1 bootstrap script (if `get_vitals()` shows `0.00 MW` headroom, e.g., `0.78 / 0.78 MW`, offline optional `Headlight`s and `Headlight Controller` via `set_module_online(..., online=false)` for `0.01 MW` headroom first):

```bash
python .agents/skills/solo-spawn/scripts/bootstrap_boosters.py --character "<CHARACTER>"
```

Once verified (`Leap` + `2 × Leap Booster` all `online: true`), use `.agents/skills/pilot/scripts/leap_to.py` for ~2.5 km/s grid transit. Note: if manually releasing `Leap` via `deactivate_module` / `stop()`, poll `list_modules()` until `Leap` reports `active: false` (`~0.5–1.5 s`) before calling `fly_to` (calling `fly_to` immediately fails with `The Leap is engaged`).

---

## 5. Step 3 — `Abandoned Wreck`: Combat, `Access Dock`, Salvage & Extra `Assembly` (`scripts/solo_combat.py`)

1. **Standoff Leap to the `Abandoned Wreck` (`98664`) cluster (`~49 km`):** Launch from cooled asteroid umbra (`internal < 150 K`) using `leap_to.py --stop-distance 7500 --final-distance 3500` targeting the cluster's `Assembly` or landmark (`--stop-distance 7500` prevents `2.5 km/s` coast overshoot into melee), verify thermal safety, and check `list_ships()`.
2. **Clear all hostiles via Loop 1 combat (`solo_combat.py`):** Starter Solo Spawn hulls carry an exterior `Cutting Laser` mounted **`facing: "x+"`** (starboard broadside) unless you have printed/looted another turret. `scripts/solo_combat.py` uses a persistent `GhostSession` (`mcp --reuse-connections`) for **zero-lead hitscan** `aim_weapon` tracking, steers the `x+` hemisphere via `turret_alignment_input` + `stop()`, handles MCP human-readable missing-object/not-firing responses (`is_missing_object_error` / `is_not_firing_error`, calling `_stop_fire()` to chain targets cleanly), enforces capacitor floors (`70 GJ` / `110 GJ`), and guards hull/heat ceilings:
   ```bash
   python .agents/skills/solo-spawn/scripts/solo_combat.py --character "<CHARACTER>" --allow-cutting-laser --engage-distance 2500 --use-thermal-salve --max-seconds 180 --max-search-range 30000 --bail-hull-damage 1450
   ```
   - In sunlit `470–495 K` systems, continuous `Cutting Laser` fire warms `internal` heat toward `500 K` after ~`20–35 s`: if `solo_combat.py` aborts at the thermal or hull guardrail, Leap back to asteroid umbra (`< 120 K`) using `leap_to.py --ignore-hostiles` to cool between sorties until `list_ships()` confirms `0` hostiles.
3. **Enforce the `0` hostiles gate, loot `Access Dock` (`99591`) & salvage (`looting` + `corruption` skills):**
   - **Never loot while hostiles remain on grid.** Once `list_ships()` shows `0` NPCs:
   - Dock at the cluster's **`Access Dock`** (`type_id: 99591`) via `dock_assembly.py --ball-id "<ACCESS_DOCK_ID>" --lane dock --refuel --take-all` to top off `D-Fuel` and retrieve **`2 × Thermal Salve`** + **`1 × Directional Scanner`**, then `--undock` (note: `Access Dock` / `Abandoned Wreck` also provides `2.7 K` local shade behind the wreck structure).
   - Scoop loose `Mummified Corpse`s and salvage within `2.5 km` via `take(ball_id)`. To harvest `Cuttable Container Debris` (`Salvageable Section` / `Salvageable Scrap` / `Salvageable Debris`), cut with `start_mining(ball_id, ...)` and `take` ejected pieces; skip `Contaminated Neuron`s unless ready to handle Shell `Corruption` (`corruption` skill).
4. **Inspect & attach the extra `Assembly` (`docking` + `assembly` skills):**
   - Solo Spawn cluster `Assembly` hulls expose structural connectors on **`--lane dock`** (not `connect`). Inspect ports first, check `list_sections()` against the **15 exterior module cap** and connector `load_t / limit_t`, and merge directly (do **not** chain `--merge-preview` then `--merge` — `--merge-preview` stays docked, causing `--merge` to fail with `already_docked_elsewhere`; `--merge` checks `get_merge_preview()` internally):
   ```bash
   python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --ball-id "<ASSEMBLY_BALL_ID>" --lane dock --inspect-ports
   python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --ball-id "<ASSEMBLY_BALL_ID>" --lane dock --merge --ship-port "<X_MINUS_ROOT_CONNECTOR_ID>:6" --target-port "<TARGET_CONNECTOR_ID>:1"
   ```
   - **Nose & broadside clearance:** Merging onto root connector `1` (`y+` forward) extends the hull ahead of `Docking Clamp` (`y+`) and blocks docking at `Supply Dock`'s quay. Prefer pinning `--ship-port` onto the lateral `x-` root connector (`6`, targeting `y+` / `1` on the extra section) so both the forward `y+` `Docking Clamp` and broadside `x+` `Cutting Laser` remain clear. If a forward merge is already attached before looting `Supply Dock`, loot `Supply Dock` first or detach the empty nose section via `detach_section(..., confirm=True)`. Audit `list_modules()` and `list_cargo()` afterward and verify `power_load <= power_output`.

---

## 6. Step 4 — `Supply Station` & `Supply Dock`: `Displacement Shield`, `Anchor` & Corridor Approach

> [!IMPORTANT]
> **`Supply Station` (`type_id: 99611`) is not itself dockable — its **`Supply Dock`** (`type_id: 97523`, `kind: "quay"`) sits `~842 m` offset on the `180°` opposite face:**
> 1. **Occluded from the spawn side:** Approaching `Supply Station` from spawn or side vectors often leaves `Supply Dock` absent from `list_nearby`, while its asymmetric `1.1–2.6+ km` collidable structure blocks straight-through `fly_to`. Calling `dock(ball_id=<SUPPLY_STATION_ID>)` from `< 250 m` fails with `not_a_port` whose `detail.port_ball_id` names `<SUPPLY_DOCK_ID>`.
> 2. **Loot `Supply Dock` BEFORE forward `y+` merges:** Any section attached forward of `Docking Clamp` (`y+`) collides with `Supply Dock`'s quay platform at `gap ≈ 10.7 m` before the magnetic clamp seats. Detach an empty nose section via `detach_section(..., confirm=True)` if needed, or loot `Supply Dock` prior to Step 3 merges.

1. **Reach the open-space `Supply Dock` corridor (cooled `< 150 K`, `0` hostiles):**
   - If `<SUPPLY_DOCK_ID>` is not yet known, Leap to `Slingshot` first and then Leap back to `Supply Station` (putting you on the `180°` opposite face from spawn); if `Supply Dock` (`group_id: 5135`, `~842–848 m` offset on `+Y/+Z`) is still occluded, orbit `+1,400 m` in `+Y` to reveal it, then call `get_direction` on both `Supply Station` and `Supply Dock` to compute `u_dock = norm(pos_dock - pos_station)`.
   - Fly or Leap to the unobstructed radial corridor point `pos_dock + 300 * u_dock` (using `--no-go-around` + explicit `stop()`), staying clear of `Supply Station`'s `~4,053.5 m` bounding sphere until aligned straight on `Supply Dock`'s face.
2. **Dock, refuel, inspect & take all (`docking` + `displacement-shield` skills):**
   ```bash
   python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --ball-id "<SUPPLY_DOCK_BALL_ID>" --lane quay --refuel --take-all
   ```
   *(On `Supply Dock`, `list_dock_ports()` reports `kind: "quay"`, which Stillness Ghost Protocol `1.0.0+` exposes under `--lane quay`; older builds exposed it under `--lane dock`. Expect `2.7 K` external shade while docked.)*
3. **Inspect, fit & back clear:** Check `list_cargo()` and `show_info(type_id=...)` for **`Displacement Shield`** (`type_id: 99034`, `128.0 m³`, `~10.43 t`) and **`Anchor`** (`type_id: 99419`, `96.0 m³`). Fit `Displacement Shield` internally via `list_fit_spots` → `install_module` when ready (keep it **inactive** until parked in cool shade for offline protection). Undock cleanly (`dock_assembly.py --undock`) and back `~2.5 km` clear along `+u_dock` before Leaping.

---

## 7. Step 5 — `Slingshot` Static Cast Exit

Once all extra `Assembly` sections are merged, both `Supply Dock` and `Access Dock` are looted, and all local NPCs are destroyed:

1. **Approach `Slingshot` closely (`<= 500 m`):** Leap to `Slingshot` and close to `<= 500 m`, then call `stop()`. Do **not** initiate from farther away — initiating at `4,401 m` returned `initiated: true` while leaving `get_cast_status().static == null` until re-initiated at `501.7 m`.
2. **Initiate static cast:** Call `initiate_static_cast(ball_id="<SLINGSHOT_BALL_ID>")` and inspect `get_cast_status().static` (destination `"Ossuary Mill"`, `distance`, `temperature_k`, `field.centre`, `field.semi_axes_m`). Static field `semi_axes_m` are `[136.3, 134.9, 126.8]` m — a merged 3-section hull (`hull_radius_m: 33.2 m`) fits cleanly inside (`to_edge: 0.0`).
3. **Center & commit:** Fly to `static.field.centre` via `sublight_transit.py --stop-distance 10 --no-go-around` (which now calls `_stop_ship()` on arrival to eliminate coast drift). Confirm `inside: true` and `ready: true` in `get_cast_status()`, call `stop()` if still coasting, and execute `cast_commit()` (`charge_s: ~4.36 s`, `transit_s: ~3.04–3.05 s`).
4. **Secure arrival at `Ossuary Mill`:** Check `get_temperature()` and `list_ships()` immediately (`external` is often `~465–502 K` in sunlight on arrival; move/Leap into `Ossuary Mill` shade for `2.7 K` protection before idling or activating `Displacement Shield`), run `sync_galactic_intel.py`, and run `trilaterate.py snapshot`.

---

## 8. Step 6 — Completion & Reset Loop (`self-destruct` + `respawn`)

Once the Solo Spawn area is cleared and cataloged (deep asteroid ores, NPCs, salvage, extra assembly, and Supply Dock loot) and you are ready to run another drill:
1. Record notable intel/findings in `MemoryDB` (`memory.py add`) and `intel.py`.
2. Call `self_destruct(confirm=true)` → poll `get_respawn_state()` until `death_screen` → `sever_connection()` → `respawn_at(..., method_index=1)` (excluding known `> 600 K` lethal spawns), then `power_up.py` to start the next Solo Spawn cycle.

---

## 9. Empirical Solo Spawn Field Notes (Cycle 8 `liminality`)

*(Updated continuously across live Solo Spawn validation runs.)*

### Recon Run (`Crèche II` Solo Spawn)
- **Thermal profile:** Spawns in **`708.7 K` external sunlight** (`overheat_at: 500.0 K`), with `Shocked Ingot` (`2.5 km` away) and `Supply Station` (`75.4 km` away) both casting **`2.7 K` solar shade**. Flying `~3.6 km` into `Shocked Ingot` umbra took `~46 s` and cooled `internal` below `400 K` (`7` Shell Heat points).
- **Deep single-spot borehole (`Shocked Ingot`):** Holding `(0, 0, 0)` from `278 m` in `2.7 K` umbra revealed clear vertical stratification:
  - `t=11.2–43.6 s` (outer crust, 4 drops): **`36 × Brimstone`** (`9/drop` → `Chromite-spinel` `Resonance` + `Iron sulfide`/`Pyroxene`/`Nickel-iron`/`Copper`).
  - `t=54.3–63.8 s` (deeper stratum, 2 drops): **`12 × Bloom`** (`6/drop` → `6,664 kg Nickel-iron`/unit).
- **`Leap Booster` bootstrap (`bootstrap_boosters.py`):** Refined `1 × Bloom`, printed `20 × Conductor Winding` (`66`) and `2 × Leap Booster` (`343`), mounted both on propulsion section `facing: "y-"`, and verified `~2.5 km/s` Leap speed (`64 s` end-to-end).
- **`Supply Station` vs. `Access Dock`:** In this `Crèche II` system, `Supply Station` (`Large Collidable Object`) returned `NotDockable` when probed only on its sunward face (serving as a `2.7 K` shade landmark; its opposite-face `Supply Dock` was discovered in Run #2), while the dockable **`Access Dock`** sat `27.5 km` away inside the NPC/salvage cluster (`3 × Quarrier` + extra `Assembly` + `Abandoned Wreck` + `Salvageable Section`).
- **Combat & script fixes learned:**
  - `leap_to.py` previously compared `speed` to live `get_ship_state().max_speed` while `Leap` was active (which rises to `2,527 m/s`), causing false `leap_ineffective` aborts; fixed to compare against pre-Leap `sublight_max_speed`.
  - `Cutting Laser` (`range: 11,708 m`, `Beam Ramp Peak: ×2.3` over `16 s`) is a **hitscan beam** — applying angular velocity lead (`lead_seconds = 0.25`) while flying at `77 m/s` caused `aim_weapon` to miss; zeroing lead (`lead_seconds = 0.0`) and stopping steady at `~2.5 km` fixes tracking and lets the beam ramp.

### Run #1 Summary (`Crèche III` Solo Spawn, cool)
- **Thermal profile & grid layout:** Spawned in `470.4 K` sunlight (`overheat_at: 500.0 K`), with `Shocked Ingot` at `2.56 km` (`2.7–177.9 K` umbra), the NPC/salvage cluster (`3 × Quarrier` + extra `Assembly` + salvage) at `49.0 km`, `Supply Station` at `75.4 km`, and `Slingshot` at `98.8 km`.
- **Deep single-spot borehole (`Shocked Ingot`):** `90 s` bore at `(0, 0, 0)` revealed a second crust variant: `t=9.9 s` yielded **`7 × Clinker`**, then `t=16.4–76.7 s` (9 drops) yielded **`54 × Bloom`**.
- **Boosters & Leap (`bootstrap_boosters.py` + `leap_to.py`):** Offlined `Headlight`s/`Headlight Controller` (`0.01 MW` each), crafted and fitted `2 × Leap Booster` on propulsion section `facing: "y-"`, and completed a single-hop `46.9 km` Leap to the NPC/salvage cluster (`2,521 m/s`, `365.8 m` arrival).
- **10 Hz Combat validation (`solo_combat.py` + `GhostSession` `mcp_reuse`):**
  - Starter `Cutting Laser` is mounted **`facing: "x+"`** (starboard broadside). Aligning the `x+` hemisphere via `turret_alignment_input` + `stop()` + zero-lead hitscan `aim_weapon` (`3.9 Hz` steady loop via persistent `mcp --reuse-connections` pipe) held continuous lock and ramped damage **`15 → 20 → 24 → 28 → 31 → 39` dmg/hit** (`~0.4 s`/tick), destroying a `Quarrier`.
  - **Operational limit observed:** Firing `Cutting Laser` continuously in `470.4 K` sunlight drove ship `internal` heat to `950.3 K` after `Thermal Salve` expired (`35.4 s`), and tanking multiple `Quarrier`s (`31–86` dmg/hit) pushed `hull_damage` to `1,877.6 / 2,100` across the fight and retreat — bail out to asteroid umbra to cool between kills when fighting with `Cutting Laser` without a `Hull Repairer`.

### Run #2 Summary (`Crèche III` Solo Spawn, warm)
- **Thermal profile & grid layout:** Spawned in `492.3 K` external sunlight (`internal: 306.9 K`, `overheat_at: 500.0 K`, nearest star `S2` at `7.468 × 10⁶ km`). `Shocked Ingot` (`Ingot`, `R ≈ 701.7 m`) sits `2.54 km` away (`77.0 K` solar umbra); the `Abandoned Wreck` (`98664`) NPC/salvage cluster (`3 × Quarrier`, extra `Assembly`, dockable `Access Dock` `99591` with `2.7 K` local shade, `Salvageable Section`/`Scrap`/`Debris`, and `10 × Mummified Corpse`) lies at `48.2–49.3 km`; `Supply Station` (`99611`, asymmetric `1.1–2.6+ km` structure housing `Supply Dock` `842 m` on its opposite face) sits at `75.37 km`; `Slingshot` sits at `98.82 km`.
- **Borehole & Boosters (`bore_mine.py` + `bootstrap_boosters.py`):** Offlined optional `Headlight`s and `Headlight Controller` (`0.01 MW` power headroom), cooled in `Shocked Ingot`'s `77.0 K` umbra, and ran a `91.9 s` borehole (`360.3 m` standoff, `48` hit ticks) yielding **`30 × Bloom`** (`5` scoops). Refined `Bloom` → `Conductor Winding` → crafted, fitted, and onlined **`2 × Leap Booster`** on the propulsion section (`facing: "y-"`, `internal: 108.5 K`).
- **Standoff Leap & 3-pass chained combat (`leap_to.py` + `solo_combat.py`):**
  - Standoff Leap (`--stop-distance 7500 --final-distance 3500`) arrived at `1,310.8 m` (Pass 1) and `977.7 m` (Pass 2) instead of overshooting into melee.
  - Updated `aoo.py`, `solo_combat.py`, and `defend.py` (`is_missing_object_error` / `is_not_firing_error`, calling `_stop_fire()` before switching) after Pass 1 revealed MCP returns `"No object <id> near your ship (gone, or destroyed)"` rather than `"unknown_object"`.
  - Cleared all **3 × `Quarrier`s** across three `108–120 K` umbra-cooled sorties (`Cutting Laser` `facing: "x+"`, `2.82–4.60 Hz` via `mcp_reuse`, `0` occlusion events): Pass 1 killed `Quarrier` #1 (`~11 s`, `17 → 45` dmg/hit, `36.4 / 2,100` hull dmg); Pass 2 chained `Quarrier` #2 (`12.5 s`, `15 → 45` dmg/hit) into `Quarrier` #3 (`4,182 m`) and aborted cleanly at thermal ceiling (`488.6 K / 500.0 K`, `167.9 / 2,100` cumulative hull dmg); Pass 3 finished `Quarrier` #3 (`18.0 s`, `11 → 51` dmg/hit, `0` hostiles remaining, `582.4 / 2,100` final hull dmg).
- **`Access Dock`, `Supply Dock`, Salvage & Extra Assembly Merge (`dock_assembly.py`):**
  - This `Crèche III` system contains **both** docks:
    1. **`Access Dock` (`99591`)** inside the `49 km` NPC/salvage cluster (`2.7 K` shade): docked on `lane: "dock"` attempt 1 (`26.5 s`, `gap: 24.9 m`, `tilt: 0.1°`), refueled `D-Fuel`, and transferred **`2 × Thermal Salve`** + **`1 × Directional Scanner`**, plus collected **`10 × Mummified Corpse`** via `take`.
    2. **`Supply Dock` (`97523`, `kind: "quay"`)** at `Supply Station` (`75.4 km`), located **`842 m` offset on the `180°` opposite face** of `Supply Station` (masked from `list_nearby` on the spawn/sunward side; `dock(Supply Station)` returns a `not_a_port` redirect naming `port_ball_id`).
  - Extra `Assembly` exposed structural connectors only on **`lane: "dock"`** (no `connect` lane); `dock_assembly.py --lane dock --merge-preview` confirmed `mergeable: true`, `shed_section_ids: []`, and `merge_section` attached `Exclave Utility Section 01v07` cleanly onto `Section #2` connector `1` (`y+`).
  - **Quay collision finding:** Merging the extra section forward onto `y+` (`radius: 24.06 m → 34.18 m`) blocked `Docking Clamp` (`y+`) at `Supply Dock`'s quay (`gap: 10.7 m` bounce, `17.8 m` stall). Detaching the empty nose section (`detach_section`, `0` modules lost) restored `radius: 24.06 m`, and `dock_assembly.py --lane dock` docked at `Supply Dock` on Attempt 1 (`26.7 s`, `gap: 24.9 m`, `tilt: 0.1°`, `2.7 K` docked shade), refueling `D-Fuel` and collecting **`1 × Displacement Shield` (`99034`, `128.0 m³`)** + **`1 × Anchor` (`99419`, `96.0 m³`)**.
### Drill 1 (`Crèche III` warm — Run #2 completion + `Slingshot` validation)
  - Merged extra `Assembly` onto lateral `x-` root connector `6` (`sections: 3`, `modules: 26`, `shed_section_ids: []`, `hull_radius_m: 33.2 m`).
  - Initiating `Slingshot` at `4,401 m` left `get_cast_status().static == null`; closing to `501.7 m` before `initiate_static_cast` succeeded, flying to `field.centre` (`--stop-distance 10 --no-go-around`), and calling `stop()` + `cast_commit()` (`charge_s: 4.36 s`, `transit_s: 3.04 s`) landed cleanly at `Ossuary Mill` (`external: 501.9 K`, `0` hostiles).
### Run #3 Summary (`Crèche III` cool — Drill 2 full loop)
  - Bore-mined `6 × Bloom` in `Shocked Ingot` `178.0 K` umbra (`hit_ticks: 65`, `1` scoop at `t=52.9 s`); crafted and fitted `2 × Leap Booster` on propulsion `y-`.
  - Leaped to `Slingshot` → `Supply Station` (`180°` opposite), approached `pos_dock + 300 * u_dock`, docked Attempt 1 (`gap: 23.2 m`, `tilt: 0.0°`, `2.7 K` shade), refueled (`1957.5/1997.8`), looted **`1 × Displacement Shield` (`99034`)** + **`1 × Anchor` (`99419`)**, and backed `2.5 km` clear along `+u_dock`.
  - Destroyed all `3 × Quarrier`s across 3 sorties (cooling at `Slingshot` `2.7 K` shade between passes; `1,172.9/2,100` hull dmg), docked Attempt 1 at `Access Dock` (`gap: 28.6 m`, `tilt: 0.1°`, `2.7 K` shade), refueled, looted **`1 × Directional Scanner` (`95322`)** + **`2 × Thermal Salve` (`95340`)**, scooped `Mummified Corpse`, merged extra `Assembly` onto `x-` root connector `6` (`sections: 3`, `modules: 26`), and Slingshot-casted `425,507 km` (`charge_s: 4.36 s`, `transit_s: 3.05 s`) to `Ossuary Mill` (`external: 464.8 K`, `0` hostiles).
### Run #4 Summary (`Crèche III` warm — Drill 3 full loop, kept intact)
  - **Umbra drift & borehole aim:** `sublight_transit.py` previously zeroed `set_flight_input` on `arrived` without calling `stop()`, causing slow drift out of asteroid shade during idle capacitor waits (subsequently fixed in `sublight_transit.py` to call `_stop_ship()` on `arrived`). Waiting for `capacitor >= 180 GJ` and `internal < 180 K`, borehole aim `(0, 0, 0)` at `220.7 m` standoff yielded `0` drops while offsetting (`--aim-x 120 --aim-y 80`) yielded **`60 × Bloom` (`10` scoops)** starting at `t=7.9 s`.
  - Docked `Supply Dock` Attempt 1 (`gap: 25.0 m`, `tilt: 0.0°`, `2.7 K` shade) after orbiting `+1,400 m` in `+Y` to reveal it on the `+Y/+Z` face (`1,702 m` away); looted **`1 × Displacement Shield`** + **`1 × Anchor`**.
  - Cleared all `3 × Quarrier`s in a **single `99.1 s` sortie** (`231.6/2,100` hull dmg, `0` remaining), docked `Access Dock` Attempt 1 (`gap: 27.8 m`, `tilt: 0.1°`), looted **`1 × Directional Scanner`** + **`2 × Thermal Salve`**, scooped `Mummified Corpse`, backed `500 m` clear of `Abandoned Wreck` (`distance: 0.0` otherwise stalls approach), and merged extra `Assembly` onto lateral `x-` root connector `6` (`sections: 3`, `modules: 26`).
  - Slingshot-casted `455,194 km` (`charge_s: 4.36 s`, `transit_s: 3.04 s`) to `Ossuary Mill` (`0` hostiles within `57 km`; `Collier` at `58.0 km`, `Ostler`s at `273–380 km`) and settled in `2.7 K` shade.
