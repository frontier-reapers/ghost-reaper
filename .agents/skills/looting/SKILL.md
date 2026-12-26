---
name: looting
description: Safely sweep NPC wrecks, manage cargo drop-offs, avoid Corruption hazards, and recover dropped modules from owned Survivor Wrecks in EVE Frontier. Use after clearing a combat grid, when looting containers/wrecks, or after a ship loss.
---

# EVE Frontier Looting

## Hard Safety Gate

**Never loot while hostile NPCs are on grid.** Approaching wrecks mid-fight breaks kiting range and risks losing both ship and cargo.

1. **Dual 3D clearance gate (`ship` AND `wreck`) & `list_ships` caveat:** Before leaping to any wreck or container, merge `list_ships()` with `list_nearby(distance=300000, skip_group_ids=[226, 227])` (up to `600000` for distant wrecks), compute exact 3D distances via `get_direction(ball_id=...)` (**parameter is `ball_id`, not `target_id`**), and require `>= 45 km` clearance from **both** your **ship** AND the **target wreck** to every NPC (`npc`, `targeting_me`, or `attacking_me`). Checking only wreck-to-NPC clearance allows an NPC parked close to your ship (e.g. `28 km`) to destroy you mid-sweep.
2. Confirm `0` hostile NPCs within `45 km` before undocking, before every wreck approach, during transit, and before every `loot(ball_id)` / `take_from_container` call.
3. **Hard rule — immediate site abort on `hostile_alert`:** On ANY `hostile_alert` (or NPC entering `< 45 km`) during a sweep, **immediately abort the entire site and Cast/escape out** — NEVER `continue` to the next wreck in the same grid. Use the guarded `.agents/skills/pilot/scripts/loot_wrecks.py` Loop 1 sweeper instead of ad-hoc inline Python loops:
   ```bash
   python .agents/skills/pilot/scripts/loot_wrecks.py --character "<CHARACTER>" --mode leap --keep "C-Salt,Brine,D-Fuel,Control Frame" --min-npc-km 45 --visited-file /tmp/looted.json
   ```
   (`--exclude` defaults to `"Contaminated Neuron"`; pass `--no-escape-on-hostile` only when intentionally staying on grid to fight.)

## Cycle 8 Container & Dock Loot Profiles

- **`C-Container`:** `C-Salt`, `Nickel-iron`, `Silica`, `Debris` (key early `C-Salt` source near `Reliquary Husk` / `Access Dock`).
- **`Salvageable Debris` / `Salvageable Section`:** Cuttable with `Cutting Laser` for `Debris` (`Control Frame` + `Silica`).
- **`Hauler Wreck` / `Miner Wreck` / `Freighter Wreck`:** High-value industrial salvage (`Control Frame` `50–350`, `Debris`, `Feral Data`, `D-Fuel`, `C-Salt` `6–11 kg`, bulk `Water` / `Nickel-iron` `40–92 t`, `Platinoids`, `Feldspar`, `Iron sulfide`). Check `Shale` / `Grove` / `Abandoned Foundry` / `Blue Drift` sites when clear of hostiles. **Drops `C-Salt`, NOT `Brine`** (`0.00 kg Brine` across 25+ wrecks/caches) — skip when specifically hunting `Brine`.
- **`Frigate Wreck` / `Damaged Drifting Cache`:** `Feldspar`, `Iron sulfide`, `Debris`, `Control Frame`, `D-Fuel`, `Platinoids`, `Silica`, `Feral Data` (**not `Brine`**).
- **`Insulated Tank` (`type_id: 99616`):** Primary lootable container source for **`Brine` (`99483`)** (found at `SIG` anomalies and starter/salvage hub wreck clusters). **Keep `Gravity Sensor` online** so `list_signatures()` detects anomalies (`list_signatures()` returns `[]` when `Gravity Sensor` is offlined for transit).
- **`Insulated Container` / `Utility Container`:** `Directional Scanner`, `Silica`, `Nickel-iron`.
- **`Inoculation Supply Locker`:** `Psyche Inoculation` (medical supplies).
- **`Cargo` (`Mycena Wreck` near `Creche 01`):** `Signal Wiring`, `Control Frame`, `Contaminated Neuron` (player-contested; check contents before lingering).
- **`Access Dock`:** Approach, `dock(ball_id)`, call `list_dock_hold()` and `get_dock_services()` with **zero arguments** once docked (not `ball_id`), take with `take_from_dock(item_id=0)` (no `quantity` param; yields items like `Stellar Array`, `Structural Brace`), then `undock()`. Also provides `2.7–76.9 K` solar shade. Call `cancel_docking()` if `approach.state == "blocked"`, or scan/close distance if `unresolved`.

## Wreck Sweep Procedure

1. **Identify wrecks:** Query `list_nearby()` and filter to named NPC wrecks (e.g., `Mycena Wreck`, `Armilla Wreck`, `Chrysalis Wreck`), sorted nearest-first. Exclude unnamed player `Survivor Wreck` hulls unless specifically recovering your own loss.
2. **Track visited IDs:** Record every visited wreck by exact 64-bit string `ball_id` (`looted_wrecks`). `loot(ball_id)` on an already-emptied wreck still returns success with `taken: []`, so tracking prevents infinite re-visits.
3. **Approach & loot:** Close within loot range (`distance <= 1500 m` preferred — `list_container` occasionally refuses around `2,080 m` and always fails with `too_far` beyond `2.5 km`; `take(ball_id)` is for loose space objects only and returns `not_takeable` on containers/wrecks), verify `0` hostiles within `45 km`, and call `loot(ball_id)` (accepts **only `ball_id`**, no `item_id` parameter) or `list_container(ball_id)` + `take_from_container(ball_id, item_id=str(...))` for single-item pulls (pass `item_id` as a decimal string). Note that Cycle 8 **Mycena** actively seek wrecks and salvage to evolve, so clear/sweep promptly once safe.
4. **Cargo full & on-chain storage transfers:** Cargo is physically tied to individual bays (`list_cargo().containers`). Offload loot and spares to a storage depot (see the `storage` skill: `dock` + `activate_trade_protocol` / `put_in_storage` + `stack_all`, noting `Smart Storage Unit` requires `wallet` scope and `take_from_storage(type_id=...)`). **Warning: removing a storage module destroys its contents.**
5. **Corruption check:** Looting `Contaminated Neuron`s or lingering near `Chrysalis` sites can trigger Shell `Corruption` (`feralization`). Check `get_shell_status()` after looting and stow `Contaminated Neuron`s promptly.

## Post-Loss Module & Wreck-First Recovery

- **`list_kill_reports` caches per client run:** Newly occurred losses do not appear in `list_kill_reports` until the client restarts.
- **Wreck-First Recovery Workflow (run BEFORE re-mining from scratch):**
  1. Immediately after respawn and power-up, query logged owned wrecks:
     ```bash
     python .agents/skills/pilot/scripts/memory.py list --category intel --q "wreck:"
     ```
  2. Prioritize owned `Survivor Wreck`s logged in cool shade (`2.7–77 K`) near reachable landmarks (`Slingshot`, `Access Dock`, `Landscape Entry Beacon`) holding crafted intermediates (`Structural Plate`, `Control Frame`, `Signal Wiring`, `Conductor Winding`, `M-Lens`) or high-value fitted modules (`Hull Repairer`, `Cast Vector Controller`, `Thermal Shroud`, `Displacement Shield`).
  3. Confirm `0` hostiles on grid, close within `2,500 m`, inspect via `list_container(ball_id)`, recover items via `take_from_container`, and update or delete the `MemoryDB` `wreck:` entry once cleared so you do not revisit an emptied wreck.
