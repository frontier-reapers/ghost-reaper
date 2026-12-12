---
name: looting
description: Safely sweep NPC wrecks, manage cargo drop-offs, avoid Corruption hazards, and recover dropped modules from owned Survivor Wrecks in EVE Frontier. Use after clearing a combat grid, when looting containers/wrecks, or after a ship loss.
---

# EVE Frontier Looting

## Hard Safety Gate

**Never loot while hostile NPCs are on grid.** Approaching wrecks mid-fight breaks kiting range and risks losing both ship and cargo.

1. **Pre-leap 3D clearance & `list_ships` caveat:** Before leaping to any wreck or container, compute exact 3D distances from the target to every drone in `list_ships()` via `get_direction()` and require `>= 40–45 km` clearance. Note that `list_ships()` continues returning out-of-range ships with `targeting_me: true` even beyond `distance` — filter for `distance < 45000` and `(npc or targeting_me or attacking_me)`. Unnamed `Modular` hulls near starter areas may be unpiloted/player `Assembly` ships rather than hostiles.
2. Confirm `0` hostile NPCs on grid before undocking, before every wreck approach, during transit, and before every `loot(ball_id)` / `take_from_container` call.
3. If hostiles appear mid-sweep, either clear them first (when combat disposition supports it — see the `combat` skill) or abort immediately, clean up flight inputs, and break lock (`Leap` away).

## Cycle 8 Container & Dock Loot Profiles

- **`C-Container`:** `C-Salt`, `Nickel-iron`, `Silica`, `Debris` (key early `C-Salt` source near `Reliquary Husk` / `Access Dock`).
- **`Salvageable Debris` / `Salvageable Section`:** Cuttable with `Cutting Laser` for `Debris` (`Control Frame` + `Silica`).
- **`Hauler Wreck`:** High-value industrial salvage (`Control Frame`, `Debris`, `Feral Data`, `D-Fuel`, `Platinoids`, `Feldspar`, `Iron sulfide`, `Nickel-iron`).
- **`Frigate Wreck` / `Damaged Drifting Cache`:** `Feldspar`, `Iron sulfide`, `Debris`, `Control Frame`, `D-Fuel`, `Platinoids`, `Silica`, `Feral Data`.
- **`Insulated Container` / `Utility Container`:** `Directional Scanner`, `Silica`, `Nickel-iron`.
- **`Inoculation Supply Locker`:** `Psyche Inoculation` (medical supplies).
- **`Cargo` (`Mycena Wreck` near `Creche 01`):** `Signal Wiring`, `Control Frame`, `Contaminated Neuron` (player-contested; check contents before lingering).
- **`Access Dock`:** Approach, `dock(ball_id)`, call `list_dock_hold()` and `get_dock_services()` with **zero arguments** once docked (not `ball_id`), take with `take_from_dock(item_id=0)` (no `quantity` param; yields items like `Stellar Array`, `Structural Brace`), then `undock()`. Also provides `2.7–76.9 K` solar shade. Call `cancel_docking()` if `approach.state == "blocked"`, or scan/close distance if `unresolved`.

## Wreck Sweep Procedure

1. **Identify wrecks:** Query `list_nearby()` and filter to named NPC wrecks (e.g., `Mycena Wreck`, `Armilla Wreck`, `Chrysalis Wreck`), sorted nearest-first. Exclude unnamed player `Survivor Wreck` hulls unless specifically recovering your own loss.
2. **Track visited IDs:** Record every visited wreck by exact 64-bit string `ball_id` (`looted_wrecks`). `loot(ball_id)` on an already-emptied wreck still returns success with `taken: []`, so tracking prevents infinite re-visits.
3. **Approach & loot:** Close within loot range (`distance <= 2500 m` — `list_container` and `loot` fail with `too_far` beyond 2.5 km; `take(ball_id)` is for loose space objects only and returns `not_takeable` on containers/wrecks), verify `0` hostiles, and call `loot(ball_id)` (or `list_container(ball_id)` + `take_from_container` for selective recovery). Note that Cycle 8 **Mycena** actively seek wrecks and salvage to evolve, so clear/sweep promptly once safe.
4. **Cargo full & on-chain storage transfers:** Cargo is physically tied to individual bays (`list_cargo().containers`). Offload loot and spares to a storage depot (see the `storage` skill: `dock` + `activate_trade_protocol` / `put_in_storage` + `stack_all`, noting `Smart Storage Unit` requires `wallet` scope and `take_from_storage(type_id=...)`). **Warning: removing a storage module destroys its contents.**
5. **Corruption check:** Looting `Contaminated Neuron`s or lingering near `Chrysalis` sites can trigger Shell `Corruption` (`feralization`). Check `get_shell_status()` after looting and stow `Contaminated Neuron`s promptly.

## Post-Loss Module Recovery

- **`list_kill_reports` caches per client run:** Newly occurred losses do not appear in `list_kill_reports` until the client restarts.
- **Inspect owned `Survivor Wreck`s before re-crafting:** High-value fitted modules (e.g., `Hull Repairer`) frequently drop intact in your own `Survivor Wreck`. Check `MemoryDB` for any logged `wreck:` coordinates (recorded per the `self-destruct` skill), confirm the grid is clear of hostiles, check `list_nearby` + `list_container` on recent owned wrecks, and recover dropped modules via `take_from_container` before spending materials to re-craft them.
