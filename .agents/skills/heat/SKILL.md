---
name: heat
description: Manage ship overheating, solar thermal exposure, and Shell heat injuries in EVE Frontier. Use when temperature rises near a star, `get_temperature` reports overheated/critical, `get_shell_status` shows armed/triggered Heat, deciding when to move into shade or use a Thermal Salve, or evaluating destinations near a Sun (never warp/cast to a Sun).
---

# Heat & Thermal Survival

## Never Warp or Cast to a Sun

> [!CAUTION]
> **Warping or casting directly to a Sun (`Sun` landmark) is almost always death — never do it**, including for scouting or trilateration vantage points.

- **Cannot cast out:** You cannot cast out once stranded at the sun, leaving no escape before heat kills the Shell.
- **`list_cast_targets` labels stars as `"kind": "site"`:** Stars (e.g., `<SYSTEM> - S1`, `- S2`) appear in `list_cast_targets` with `"kind": "site"` and are often returned first (`targets[0]`). Always filter out `- S\d+$` / `Sun` targets and verify `get_cast_quote()` thermal fields (`temperature_k`, `heat_k`, `heat_limit_k`) before plotting or committing any cast.
- **`get_cast_quote().temperature_k` is NOT destination solar temperature:** It only measures ship/cast-charge temperature, not solar flux at the landing point. Sites orbiting within a few Gm of a star (compare target distance vs. star distance in `list_cast_targets` / `list_landmarks`) can drop you into `> 650 K` sunlight even when `get_cast_quote().temperature_k` reads `~110 K`. Always check `get_temperature()` immediately on arrival and be ready to Cast back out.
- **No shelter:** There are no asteroids, docks, or shade cover at the star warp-in point to block solar flux, so external and internal temperature spike rapidly to fatal levels (also throttling generator output and destroying the Shell).
- **Use safe destinations instead:** Always cast to planets, moons, Lagrange points, stargates, sites, or structures — never a star.

## Mechanics & Thresholds

Direct sunlight near a star heats the ship's external and internal temperature; shadow (e.g., behind an asteroid or farther from the star) cools it.

`get_temperature` reports `external` and `internal` temperatures in kelvin, `overheat_at`, and `state`:

| State        | Temperature band  | Effect                                            |
| ------------ | ----------------- | ------------------------------------------------- |
| `frozen`     | `< 150 K`         | Cold                                              |
| `nominal`    | `150 K` – `499 K` | Safe                                              |
| `overheated` | `>= 500 K`        | Heat builds on the Shell once above `overheat_at` |
| `critical`   | `>= 1500 K`       | Severe thermal exposure                           |

- `overheat_at` defaults to `500 K` and is raised while a heat raiment is worn (so `state` can read `overheated` even while below `overheat_at`).
- Above `overheat_at`, the `heat` status effect in `get_shell_status` arms (`armed: true`), its `grace` counter climbs from `0` to `1`, and at `1` it triggers (`triggered: true`) and begins adding **Heat** injuries (`shell_points` toward `shell_points_cap`, typically `100`; reaching the cap destroys the Shell).

## Response Playbook

1. **Assess** — Call `get_temperature` and `get_shell_status` to check `internal` vs `overheat_at`, `grace`, `immune`, and `vitality` (`shell_points_cap - shell_points`).
2. **Move into cover (preferred)** — Fly into shade (behind a large `Shocked Ingot` asteroid, `Abandoned Wreck` / `Salvageable Wreckage`, or `Access Dock`, where `external` drops to `2.7–76.9 K`) or move farther from the star until `internal < overheat_at`.
   - **Directional umbra & mesh clearance:** Stopping at `distance: 0.0` on the **sunward** side of a wreck or asteroid still reads full solar flux (e.g., `~680 K` around a G-class star); verify `get_direction()` and maneuver onto the **anti-sun side** so the object sits between the ship and the Sun (`2.7 K` umbra). Before calling `leap_to.py` from `0 m` umbra, manually strafe/fly `~200–300+ m` clear (`set_flight_input` + `stop()`) so `fly_to` does not wedge (`blocked_by` / `FlightKeysHeld`).
   - **`Leap` heating budget in `> 650 K` sunlight:** `Leap` plus `680.9 K` sunlight heats internal temperature at `~8.3 K/s`, so even from `10 K` (`frozen`) a single `> ~55–60 km` (`> 58 s`) Leap reaches `500 K` (`leap_to.py` thermal abort at `510 K`). Break long high-flux transits into `< 55 km` shade-to-shade hops or cover them with a `Thermal Salve`.
   - **Already overheated shade-escape:** If `heat` is already `triggered: true` in sunlight (so `leap_to.py --allow-overheated` self-aborts on tick 0), pass `--ignore-thermal` (and `--ignore-hostiles` if disengaging) to `leap_to.py` so the escape Leap back into shade completes instead of stranding the ship.
   - **Binary & multi-star systems:** Do not assume the heat source is at `(0, 0, 0)` (binary systems can have `S1` far out and `S2` much closer). Query `list_nearby(distance=1e14, group_ids=[6])` and call `get_direction` to the closest `Sun` (`d_sun`), then move to `rock_centre - d_sun * (radius + 250 m)` directly behind a `Shocked Ingot` for `2.7 K` total umbra.
   - **Post-Slingshot arrivals:** `Slingshot` / static-cast drop-ins (e.g., `Ossuary Mill`) frequently land in `~465–502 K` direct sunlight — immediately check `get_temperature()`, move or Leap into nearby structure / `Dungeon Decor` `2.7 K` shade, and call `stop()` once shaded so residual drift does not carry you back into sunlight.
   - **Low-vitality (`< 25%`) sunlight hard stop & hot-system pre-cool:** Below `25%` Shell vitality, **never** enter or linger in `> 480 K` sunlight (e.g., high-flux inner-star systems) without active `Thermal Salve` immunity or verified `external < 200 K` shade checked on every loop tick (`ThrottleGeneric` on `stop()` can otherwise let the ship drift back into sunlight). Pre-cool `< 150 K` before jumping into hot systems (`> 480 K`), and immediately dogleg via cool outer Lagrange points (e.g., outer `L4`/`L5` Lagrange points).
3. **Use a Thermal Salve (emergency / immobile)** — Find a `Thermal Salve` in `list_cargo` and call `use_item(item_id)`.
   - Grants temporary heat immunity (`immune: true`, disarms `heat`) for roughly a minute, halting new Heat injuries.
   - **Works while ship power is off** (`ship_powered: false`): if propulsion is unavailable (e.g., ship cannot power on yet due to post-spawn network sync refusal), Thermal Salve is the immediate defense against Shell loss.
   - Once immunity expires, `heat` re-arms immediately if still exposed above `overheat_at`.
   - **Crafting & limits:** `Thermal Salve` (`recipe_id: 121`, capped at `5` runs per batch) requires `Coolant Gel` (`63`: `Water` + `Silica`) + `Organics` carrying the `Adhesion` trait (`Debris` / `Mummified Corpse` `Organics` keeps `Adhesion`, whereas `Bitumen`-refined `Organics` loses `Adhesion`).
   - **Wearable `Thermal Shroud` Raiment:** `Thermal Shroud` (`type_id: 93629`, `recipe_id: 116`, requires `Heat Reflector Layer` `recipe_id: 58`) is a wearable Shell Raiment fitted via `fit_raiment(item_id)` that raises heat tolerance (keeping `heat` disarmed past `500 K` in high-flux sunlight).
   - **Never schedule long waits in direct sunlight:** Check `get_temperature()` before any `schedule` sleep. Move into shade (`external < 200 K`) or start `heat_watchdog.py` before waiting on multi-minute printer jobs in `> 480 K` systems.
4. **Power throttling & trauma treatment** — Extreme overheating (`internal > ~1000 K`) or sustained hot sunlight (`~470 K` + low capacitor) throttles generator `power_output` (e.g., `1.81 MW` → `1.00 MW` or `0.56 MW`) and can stall capacitor recharge (`~+0.013 GJ/s`) even after offlining modules. Cycling ship power (`set_ship_power(False)` → `True`) restores capacitor recharge rate (`~+1.0 GJ/s`) immediately, and cooling in `2.7 K` shade restores full `1.81 MW` generator output. Cooling down or using a Thermal Salve stops _new_ injuries; existing Heat injuries persist on the Shell until treated with a **Homeostatic Inoculation** (`recipe_id: 122`, needs `0.6316 kg C-Salt` + `Scavenger Catalyst`) via `use_item` (restores Shell to `100/100 Nominal`). Do not let Shell `vitality` erode below `<= 15–20` when `C-Salt` / `Homeostatic Inoculation` is unavailable; prioritize escaping to a cool outer orbital (`Cast`) or resetting cleanly.

## Observing Heat via MCP

- **Instant state**: `get_temperature()` (kelvin readings, band, `overheat_at`) and `get_shell_status()` (condition, vitality, `heat` armed/grace/triggered/immune flags, injury count).
- **Consumables**: `list_cargo()` to locate `Thermal Salve` or `Homeostatic Inoculation` `item_id`s.
- **Cover & sun position**: `list_landmarks()` (Sun distance/position) and `list_nearby()` (nearby asteroids/objects for shade).
- **Live events**: `wait_for_event` on `status_effect_armed`, `status_effect_triggered`, `status_effect_disarmed`, and `shell_injured`.

## Automated Thermal Watchdog (Loop 1)

Run `scripts/heat_watchdog.py` as a background daemon during active operations so overheating is caught automatically before Shell damage occurs:

```bash
python .agents/skills/heat/scripts/heat_watchdog.py --character "<CHARACTER>" --interval 3 --grace-salve 0.40 --grace-evac 0.95
```

The watchdog continuously polls `get_temperature()` and `get_shell_status()`, remembers the last confirmed cool-space position (`external < 200 K`), automatically applies a `Thermal Salve` from cargo once `heat` triggers or `grace >= --grace-salve` (`0.40`), and flies back to the last cool-space position if `grace >= --grace-evac` (`0.95`).

## Observed Field Gotchas (Cycle 8)
- **`get_cast_quote().temperature_k` can wildly underestimate `INNER ASTEROID BELT` heat:** Around hot stars (e.g., a `G4`, `5,795 K` star), `get_cast_quote(<BELT_SITE_ID>)` reported `temperature_k: 82.9 K` / `heat_k: 0.5 K`, while actual arrival external temperature at `Stone Cluster` (`INNER ASTEROID BELT`) was **`2,482.4 K`** (fatal before an evacuation cast completed). **Prefer `OUTER ASTEROID BELT` sites** (`Shale`, `Grove`) over `INNER ASTEROID BELT` sites around G/F stars.
- **Generator thermal throttling:** Above `~600 K` internal temperature, `Emergency Generator` (`1.81 MW`) throttles to `~0.59 MW`, slowing capacitor recharge until cooled in `2.7 K` umbra.
