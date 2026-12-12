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

Each entry in `locations` provides `solar_system_id`, `solar_system_name` (`"Unknown"` for unvisited systems), `title` (e.g., Crèche tier or `Wrecked Vessel`), `method` (e.g., `Public Spawn` / **Crèche**, `Solo Spawn` / **Wilderness**), `spawn_index`, `method_index`, `available`, and `ship_type_id`:

- Filter to `available: true` entries.
- Call `respawn_at(solar_system_id, spawn_index, method_index)` (omitting `spawn_index`/`method_index` picks the first available method on the marker's first spawn).
- Unavailable entries (e.g., `Wrecked Vessel` with `available: false`) cannot be selected.

### Crèche, Wilderness & Circle Keys

- **Crèche vs. Wilderness:** The **Crèche** starts you alongside other new Riders with the full tutorial (`pilot_your_ship` → `merge_with_creation` → `install_leap_drive` → `leave_creche`). The **Wilderness** spawns you away from starter crowds with minimal hand-holding (still a shared universe, not single-player).
- **Circle Keys (replaces fleet starts):** Entering a **Circle Key** during character creation within its **1-hour** window starts the new Rider nearby and already inside that Circle.

## Shell Stable / Nest (Emergency Shells)

- Print spare Shells via digital chemistry and store them inside a fitted **Nest** / **Shell Stable** module (`store_shell_in_nest`, `list_nest(module_id)` — **`module_id` is required**).
- Designate an **emergency shell** (`activate_shell`, `awaken_shell`, `sedate_shell`) **before** depending on it as a respawn fallback.
- Switching shells while alive requires being inside the same assembly (not fast travel between distant ships).

## Post-Respawn Checklist

Respawning places you in a fresh ship and fresh Shell (`vitality: 100`, `shell_points: 0`, `condition: "Nominal"`):

1. **Wait for hull spawn & thermal check** — After `respawn_at` returns `phase == "none"`, `get_ship_state()` may briefly return `no_ship` until the new hull spawns; poll `get_ship_state()` for up to 60 s. You may spawn powered off in direct sunlight with `internal` temperature climbing rapidly toward `external` — immediately check `get_temperature()`.
2. **Power up** — Call `set_ship_power(on=true)` (or run `.agents/skills/pilot/scripts/power_up.py` from the `pilot` skill), bring the generator and propulsion/core modules online via `set_module_online`, and load any lens from `list_cargo` into the `Cutting Laser` via `load_charge`.
3. **Restore flight view & zero inputs** — Call `open_view(view="inflight")` (spawning often leaves `get_view()` in `free_cursor`) and zero all 6 `set_flight_input` axes (`pitch`, `yaw`, `roll`, `vertical_strafe`, `horizontal_strafe`, `brake`) before issuing guided flight.
4. **Move to cover & restock spares** — If `external >= overheat_at`, move into shade or away from the star before `heat` arms (see the `heat` skill). Once safe, restock spare modules, fuel, and consumables from your logged spares cache (see the `storage` skill) instead of rebuilding everything from scratch.

## Corruption Death (Intact-Ship Recovery)

When `get_respawn_state` reports `Shell Expired` with `cause: "Corruption"` (`feralization`, from lingering near a `Chrysalis` or carrying `Contaminated Neuron`s), **your ship stays alive and intact in space**. Respawn promptly, Cast back to the grid, and re-board (`board_ship`) before hostiles destroy it.

## Intentional Recovery (Self-Destruct)

Do not wait passively for rescue when stranded — no rescue is coming unless a swarm mate is actively confirmed nearby for mutual aid. Run the 4-point recoverability check, log wreck coordinates in `MemoryDB`, and request/confirm `self_destruct(confirm=true)` per the `self-destruct` skill (always obtain explicit operator approval unless pre-authorized). After confirmation, wait for `get_respawn_state().phase == "death_screen"` (~10–20 s), then run `sever_connection()` → `respawn_at(...)`.
