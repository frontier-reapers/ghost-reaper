---
name: respawn
description: Handle ship destruction, Shell death, and respawning in EVE Frontier. Use when Shell vitality reaches 0, `get_respawn_state` leaves `none`, recovering via `sever_connection` and `respawn_at`, or intentionally self-destructing to recover from an unrecoverable state.
---

# Respawn Loop

## Death Loop State Machine

Poll `get_respawn_state()` to track `phase`:

| Phase | Meaning | Action |
| --- | --- | --- |
| `none` | Alive in-game | Normal operations |
| `dying` | Ship or Shell lost; death scene playing (~5–20 s) | Poll `get_respawn_state()` until `death_screen` |
| `death_screen` | Death message displayed (`death.title`, `cause`, `solar_system_name`) | Call `sever_connection()` |
| `choosing_location` | Respawn map open; `locations` lists candidate spawns | Choose an available entry and call `respawn_at(...)` |

## Choosing a Spawn Location

> [!IMPORTANT]
> **Pre-Respawn Hazard Check (MANDATORY before calling `respawn_at`):**
> Query `MemoryDB` and `Intel DB` first so you never spawn straight into lethal solar heat or hostile camps:
> ```bash
> python .agents/skills/pilot/scripts/memory.py list --category intel --q "hazard"
> python .agents/skills/pilot/scripts/intel.py list orbitals --safety dangerous
> ```
> Exclude systems/Solo Spawns flagged with lethal solar heat (e.g., high-flux Solo Spawns at `> 600 K`).

Each entry in `locations` provides `solar_system_id`, `solar_system_name` (`"Unknown"` for unvisited systems), `title` (e.g., Crèche tier or `Wrecked Vessel`), `method` (e.g., `Public Spawn` / **Crèche**, `Solo Spawn` / **Wilderness**), `spawn_index`, `method_index`, `available`, and `ship_type_id`:

- Filter to `available: true` entries.
- Call `respawn_at(solar_system_id, spawn_index, method_index)` (omitting `spawn_index`/`method_index` picks the first available method on the marker's first spawn).
- Unavailable entries (e.g., `Wrecked Vessel` with `available: false`) cannot be selected.

### Crèche, Wilderness & Circle Keys

- **Crèche Public Spawn (`method_index: 0`, recommended for bootstrap):** Starts inside `Creche 01` with the full tutorial (`pilot_your_ship` → `merge_with_creation` → `install_leap_drive` → `leave_creche` → `dock_and_take_sensor`). Follow the **`public-spawn` skill** (`.agents/skills/public-spawn/SKILL.md`, and run `restart_tutorial()` if respawning on an existing character with `0 / 0` objectives): merging with the companion `Assembly` grants `349.8 m³` cargo, `Propulsion Engine R10`, **`Leap`**, and **`2× Leap Booster`s** (`fit_creche_leap.py` aligns boosters and `Thruster`s to ship-aft for `77.7 m/s` sublight and full Leap speed).
- **Solo / "Alone" Spawn (`method: "Solo Spawn"`, `method_index: 1`):** Spawns outside the Crèche in a pre-merged hull (`Propulsion Engine R10`, `4× Fuel Bay`, `349.8 m³` cargo, and **`Leap` online**), **but with `0` `Leap Booster`s fitted**. Without `Leap Booster`s, `Leap` returns `held=true, active=false` and cannot exceed sublight speed (`~77.7 m/s`). Follow the **`solo-spawn` skill** (`.agents/skills/solo-spawn/SKILL.md`):
  1. Check `get_temperature()` / `list_ships()` immediately, move to local shade (`< 200 K`), and query `MemoryDB` / `intel.py` (`memory.py list --category intel --q "<SYSTEM>"`) plus `list_nearby(distance=100000)` to locate the **Supply Dock**, **extra `Assembly` hulls**, and hostile NPCs.
  2. Dock at the Solo Spawn **Supply Dock** (`docking` skill) to refuel and loot its **`Displacement Shield`** (`type_id: 99034`) and **`Anchor`**, dock and attach nearby extra `Assembly` hulls (`merge_section`) to expand bays/modules, and fight/clear local NPCs (`combat` skill) for guarded assemblies and salvage — rather than slowboating across grid (`> 10 min` ETA is prohibited by the `transit` skill).
  3. Only execute a `self_destruct` reset to a **Crèche Public Spawn** (`method_index: 0`) if spawning in lethal unavoidable sunlight (`> 600 K`) or genuinely deadlocked with no reachable Supply Dock, extra assemblies, or local materials.
- **Wilderness & Circle Keys:** Wilderness spawns away from starter crowds without hand-holding (still a shared universe). Entering a **Circle Key** during character creation within its **1-hour** window starts the new Rider nearby and already inside that Circle.

## Shell Stable / Nest (Emergency Shells)

- Print spare Shells via digital chemistry and store them inside a fitted **Nest** / **Shell Stable** module (`store_shell_in_nest`, `list_nest(module_id)` — **`module_id` is required**).
- Designate an **emergency shell** (`activate_shell`, `awaken_shell`, `sedate_shell`) **before** depending on it as a respawn fallback.
- Switching shells while alive requires being inside the same assembly (not fast travel between distant ships).

## Post-Respawn Checklist

Respawning places you in a fresh ship and fresh Shell (`vitality: 100`, `shell_points: 0`, `condition: "Nominal"`):

1. **Wait for hull spawn & thermal check** — After `respawn_at` returns `phase == "none"`, `get_ship_state()` may briefly return `no_ship` until the new hull spawns; poll `get_ship_state()` for up to 60 s. You may spawn powered off in direct sunlight with `internal` temperature climbing rapidly toward `external` — immediately check `get_temperature()`.
2. **Power up** — Call `set_ship_power(on=true)` (or run `.agents/skills/pilot/scripts/power_up.py` from the `pilot` skill), bring the generator and propulsion/core modules online via `set_module_online`, and load any lens from `list_cargo` into the `Cutting Laser` via `load_charge`.
3. **Restore flight view & zero inputs** — Call `open_view(view="inflight")` (spawning often leaves `get_view()` in `free_cursor`) and zero all 6 `set_flight_input` axes (`pitch`, `yaw`, `roll`, `vertical_strafe`, `horizontal_strafe`, `brake`) before issuing guided flight.
4. **Move to cover, check owned wrecks first, & restock spares** — If `external >= overheat_at`, move into shade or away from the star before `heat` arms (see the `heat` skill). Once safe, query `python .agents/skills/pilot/scripts/memory.py list --category intel --q "wreck:"` — if a recent owned `Survivor Wreck` sits in cool shade (`2.7–77 K`) near a reachable landmark with crafted parts (`Structural Plate`, `Control Frame`, `Wiring`, `M-Lens`) or fitted modules, recover it first (`looting` skill) and restock from your logged spares cache (`storage` skill) before mining everything from scratch.

## Corruption Death (Intact-Ship Recovery)

When `get_respawn_state` reports `Shell Expired` with `cause: "Corruption"` (`feralization`, from lingering near a `Chrysalis` or carrying `Contaminated Neuron`s), **your ship stays alive and intact in space**. Respawn promptly, Cast back to the grid, and re-board (`board_ship`) before hostiles destroy it.

## Intentional Recovery (Prefer `ascend()` Over Self-Destruct)

Do not wait passively on the operator or for rescue when stranded — clients are headless and no rescue is coming unless a peer swarm mate is actively confirmed nearby for mutual aid. Run the cost-benefit & recoverability check, log ship/wreck coordinates in `MemoryDB`, and **prefer `ascend()` over `self_destruct(confirm=true)`** (do not pause, ask the operator for manual piloting, or set rider status to `idle`):

1. **Try `ascend()` first:** Check `get_character_sheet()` (`ascend_offered`, `near_own_hangar`). Ascending leaves the **ship intact in space** (instead of destroying it into a wreck), banks incarnation Memories into `character_memories`, and still lets you respawn in a fresh shell. If preserving an invested ship (and not in lethal solar heat), raise `Displacement Shield` (`active=true, usable=true` past `60 s`) first if fitted and fueled, and record its coordinates in `MemoryDB`.
2. **Fall back to `self_destruct(confirm=true)`** only when `ascend()` is refused (`NotOffered`, `NotNearAHangar`, `NoMemoriesToAscend`, `MemoriesUnavailable`). Wait for `get_respawn_state().phase == "death_screen"` (~10–30 s), then run `sever_connection()` → `respawn_at(...)`.

**Caustic note (Cycle 8 live-verified):** Inside a `Caustic ########` void (`solar_system_id >= 39000000`), first sweep `list_known_systems()` for a clear backward-hemisphere non-`0.0 ly` visited catch system (`break_chance: None`, `landing_spread <= 0.20 × real_bubble`); if no clear catch system exists, preserve the hull under `Displacement Shield` only if a `Locus` catch-gate rescue is feasible, otherwise try `ascend()` first or fall back to `self_destruct(confirm=true)` → `sever_connection()` → `respawn_at(...)` (~31 s, no character-lock bug). Note: enable **Settings → GHOST PROTOCOL → Allow self-destruct without asking** for unattended API self-destructs (otherwise a 60 s in-game confirmation box appears).
