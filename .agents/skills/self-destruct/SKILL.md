---
name: self-destruct
description: Decide decisively when a stranded or deadlocked ship cannot recover and execute `self_destruct` to respawn instead of waiting passively for rescue. Use when fuel reaches 0, a ship is deadlocked without fuel/Stellar Array/reachable supplies, trapped in a fatal state, or when deciding between swarm mutual aid and self-destruction.
---

# EVE Frontier Self-Destruct & Fast Reset

## 1. Core Principle — Do Not Wait Passively for Rescue

> [!IMPORTANT]
> **No rescue is coming unless another character in the wider swarm is actively confirmed nearby and dispatched for mutual aid.**
> Do not sit idle hoping fuel or rescue will materialize. Ship loss is an acceptable reset cost — self-destructing cleanly spawns a fresh assembly with **499.46 fuel**, lets you restock immediately from base storage (`storage` skill), and lets you return later to salvage your own `Survivor Wreck` (`looting` skill).

## 2. Fast 4-Point Recoverability Check

Before declaring the ship lost, verify all four recovery paths (takes `< 30 s`):

1. **Offline `Fuel Bay` / breaker deadlock:** Check `get_vitals().fuel_offline` and `fuel_tanks`. If a bay holds fuel offline while `set_ship_power(on=true)` fails with `Fuel bays offline`, recover by calling `uninstall_module` + `install_module` on one `Fuel Bay` (restores it `online=true` with stored fuel intact).
2. **Cargo fuel or fitted `Stellar Array`:**
   - Check `list_cargo()` for `D-Fuel` (`98667`) or `C-Fuel` (`98666`) and call `refuel(type_id=..., amount=0)`.
   - Check `list_modules()` for a fitted **`Stellar Array` (`96055`)**: it generates `D-Fuel` directly into cargo even on an unpowered ship, as long as cargo has free room. If cargo is full, autonomously `jettison(item_ids=[...])` a small low-value bulk ore stack so `D-Fuel` can land, then `refuel`.
3. **Reachable local fuel & emergency mass shedding:**
   - With `ship_powered == false`: `take(ball_id)` still scoops loose space objects within `2,500 m`. Check `list_nearby(distance=2600)` for fuel or containers within reach.
   - With residual fuel (`fuel > 0`): if `get_cast_quote().fuel_short == true` due to heavy common ore (`payload_kg`), autonomously batch-`jettison(item_ids=[...])` heavy common minerals (`Nickel-iron`, `Iron sulfide`, `Feldspar`, `Silica`, `Schreibersite`, `Tetrataenite`, `Pyroxene`, etc.; keep `Organics`, `Water`, `Light Volatiles`, `Oxidiser`, modules, and rare salvage) and re-quote before declaring stranded. Also check whether an on-grid refueling dock or `Floe` / `Hoarfrost` / `Pitch` (`Bitumen`) asteroid (`Field Fuel` `recipe_id: 300`, see `fuel` skill) is reachable before fuel hits `0`.
4. **Confirmed swarm mutual aid:** Check connected fleet characters, open objectives (`objectives.py list`), and shared memory (`memory.py list`). **Only wait** if a specific swarm mate is verified online, within reachable Cast/jump range, and actively dispatched to bring fuel.

If all four checks are negative, **stop stalling and initiate self-destruct**.

## 3. Pre-Destruct Checklist (Preserve Wreck Recovery)

1. **Record wreck location & manifest in `MemoryDB` BEFORE self-destructing:**
   - Capture `get_ship_state()` (`solar_system_id`, `position`), nearest cast target/landmark, and high-value fitted modules or cargo so you (or a swarm mate) can cast back to recover dropped modules from your `Survivor Wreck`:
   ```bash
   python .agents/skills/pilot/scripts/memory.py add --category intel --key "wreck:<CHARACTER>:<SYSTEM>" --title "Self-destruct wreck in <SYSTEM>" --content "System <SYSTEM> (<SYSTEM_ID>), pos=[x,y,z], nearest landmark <TARGET> (<DIST> m). Notable modules/cargo: ..." --character "<CHARACTER>"
   ```
2. **Update rider activity:**
   ```bash
   python .agents/skills/pilot/scripts/activity.py set --character "<CHARACTER>" --text "Stranded in <SYSTEM>; self-destructing to respawn"
   ```
3. **Check berthing state:** `self_destruct` refuses with `SelfDestructDeniedWhileBerthed` if berthed — undock/unberth first if applicable.

## 4. Autonomous Execution Protocol

**Do NOT pause, set rider status to `idle`, or ask operator permission once the 4-point recoverability check fails.** `self_destruct(confirm=true)` is pre-authorized for stranded recovery under `AGENTS.md` continuous momentum.

1. Verify `MemoryDB` contains your `wreck:<CHARACTER>:<SYSTEM>` entry from Section 3.
2. Call `self_destruct(confirm=true)` immediately and continue directly into Section 5 (`respawn` → `storage` restock → optional `looting` wreck recovery).
3. If a swarm mate unexpectedly arrives on grid during the brief countdown, `abort_self_destruct()` cancels only while still counting down.

## 5. Post-Destruct Recovery Loop

1. **Respawn cleanly (`respawn` skill):** Poll `get_respawn_state()` until `phase == "death_screen"` (~10–20 s), call `sever_connection()`, then `respawn_at(...)` (picking an available spawn near your base or Circle). Run `power_up.py` and thermal shade checks immediately after hull spawn.
2. **Restock from storage (`storage` skill):** Query `memory.py list --category intel` for `storage:` depots and restock spare `Cast` / `Leap` / `Stellar Array` / fuel kits rather than re-mining everything from scratch.
3. **Salvage your `Survivor Wreck` (`looting` skill):** If high-value modules (`Hull Repairer`, `Cast Vector Controller`, `Thermal Shroud`, `Displacement Shield`) or materials were lost in a reachable system, cast back to the logged `wreck:` coordinates, verify `0` hostiles on grid, and recover dropped items via `list_nearby` → `list_container(ball_id)` → `take_from_container` (note `list_kill_reports` caches per client run until restart).
