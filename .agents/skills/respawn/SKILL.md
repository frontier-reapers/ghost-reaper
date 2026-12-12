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

Each entry in `locations` provides `solar_system_id`, `solar_system_name` (`"Unknown"` for unvisited systems), `title` (e.g., Crèche tier or `Wrecked Vessel`), `method` (e.g., `Public Spawn`, `Solo Spawn`), `spawn_index`, `method_index`, `available`, and `ship_type_id`:

- Filter to `available: true` entries.
- Call `respawn_at(solar_system_id, spawn_index, method_index)` (omitting `spawn_index`/`method_index` picks the first available method on the marker's first spawn).
- Unavailable entries (e.g., `Wrecked Vessel` with `available: false`) cannot be selected.

## Post-Respawn Checklist

Respawning places you in a fresh ship and fresh Shell (`vitality: 100`, `shell_points: 0`, `condition: "Nominal"`):

1. **Wait for hull spawn & thermal check** — After `respawn_at` returns `phase == "none"`, `get_ship_state()` may briefly return `no_ship` until the new hull spawns; poll `get_ship_state()` for up to 60 s. You may spawn powered off in direct sunlight with `internal` temperature climbing rapidly toward `external` — immediately check `get_temperature()`.
2. **Power up** — Call `set_ship_power(on=true)` (or run `.agents/skills/pilot/scripts/power_up.py` from the `pilot` skill), bring the generator and propulsion/core modules online via `set_module_online`, and load any lens from `list_cargo` into the `Cutting Laser` via `load_charge`.
3. **Restore flight view & zero inputs** — Call `open_view(view="inflight")` (spawning often leaves `get_view()` in `free_cursor`) and zero all 6 `set_flight_input` axes (`pitch`, `yaw`, `roll`, `vertical_strafe`, `horizontal_strafe`, `brake`) before issuing guided flight.
4. **Move to cover** — If `external >= overheat_at`, move into shade or away from the star before `heat` arms (see the `heat` skill).

## Corruption Death (Intact-Ship Recovery)

When `get_respawn_state` reports `Shell Expired` with `cause: "Corruption"` (`feralization`, from lingering near a `Chrysalis` or carrying `Contaminated Neuron`s), **your ship stays alive and intact in space**. Respawn promptly, warp back to the grid, and re-board it before hostiles destroy it.

## Intentional Recovery (Self-Destruct)

Always obtain explicit operator approval before calling `self_destruct(confirm=true)`. After confirmation, wait for `get_respawn_state().phase == "death_screen"` (~10–20 s), then run `sever_connection()` → `respawn_at(...)`.
