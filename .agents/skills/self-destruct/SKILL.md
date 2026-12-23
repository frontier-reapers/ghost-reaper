---
name: self-destruct
description: Apply cost-benefit self-destruct resets when a ship is stranded, trapped in geometry, baked in lethal sunlight, or stuck on a fresh/low-value hull where resetting is faster than recovering. Use when fuel reaches 0, a ship is deadlocked without fuel/Stellar Array/reachable supplies, trapped in Crèche mesh, facing broken Leap or spent lens deadlocks, or deciding between recovery effort and respawning.
---

# EVE Frontier Self-Destruct & Cost-Benefit Fast Reset

## 1. Core Principle — Cost-Benefit Reset, Never Wait on the Operator

> [!CAUTION]
> **NEVER self-destruct inside a `Caustic ########` / unknown void system** (`solar_system_id >= 39000000`, name starting with `Caustic `, `0` stars/planets/sites). Dying in an unknown/Caustic system can bug the character requiring support/FC intervention (known Cycle 8 Caustic character-bug hazard). Instead: top off `D-Fuel`, load-shed non-essential modules, raise `Displacement Shield` (`displacement-shield` skill), preserve remaining `Cast Torch`es, record exact coordinates in `MemoryDB`, and escalate for operator / `Locus` catch-gate recovery.

> [!IMPORTANT]
> **Game clients are headless/windowless — the operator cannot manually pilot or rescue your ship, and no rescue is coming unless a peer swarm character is verified online, nearby, and actively dispatched.**
> **NEVER** ask the operator *"should I manually pilot out or self-destruct?"*, wait on the operator for rescue, or set `activity.py idle` to stall on a trapped or stranded hull.

Ship loss is a fast, zero-friction reset tool. Evaluate every stall or stranding as a **cost-benefit decision**:

| Ship State | Sunk Cost | Recovery Budget | Decision Rule |
|---|---|---|---|
| **Fresh / starter hull** (no `Cast Vector Controller`, `Displacement Shield`, `Thermal Shroud`, or major refined haul) | **Near zero** (nothing to lose) | **<= 2–3 min** | **Self-destruct immediately** if wedged in Crèche mesh, facing broken `Leap`, depleted local debris, lethal sunlight, or a `> 10 min` sublight crawl. Respawn takes ~25 s and gives a clean hull with **499.46 fuel** and a fresh `Chipped Lens`. |
| **Invested hull** (fitted Cast/Lantern/Shield or substantial refined haul) | Moderate–High | **<= 5–10 min** | Attempt fast recovery (shed bulk ore, check `Stellar Array`, cool in shade, or summon verified nearby swarm mate). If recovery fails or ETA > 10 min, log `wreck:<CHARACTER>:<SYSTEM>` in `MemoryDB` and self-destruct to salvage your `Survivor Wreck` later (`looting` skill). |

**Rule of thumb:** Whenever expected recovery time exceeds **~10 minutes** (or odds of escape are low) and respawning gets you back in action faster, **self-destruct immediately**.

## 2. Fast Recoverability & Non-Fuel Trigger Check

Before declaring an invested ship lost (spend `< 30 s` on a fresh hull, `< 5 min` on an invested hull), check both fuel recovery paths and hard non-fuel triggers:

### Fuel & Power Recovery Paths
1. **Offline `Fuel Bay` / breaker deadlock:** Check `get_vitals().fuel_offline` and `fuel_tanks`. If a bay holds fuel offline while `set_ship_power(on=true)` fails with `Fuel bays offline`, recover by calling `uninstall_module` + `install_module` on one `Fuel Bay` (restores it `online=true` with stored fuel intact).
2. **Cargo fuel or fitted `Stellar Array`:**
   - Check `list_cargo()` for `D-Fuel` (`98667`) or `C-Fuel` (`98666`) and call `refuel(type_id=..., amount=0)`.
   - Check `list_modules()` for a fitted **`Stellar Array` (`96055`)**: it generates `D-Fuel` directly into cargo even on an unpowered ship, as long as cargo has free room. If cargo is full, autonomously `jettison(item_ids=[...])` a small low-value bulk ore stack so `D-Fuel` can land, then `refuel`.
3. **Reachable local fuel & emergency mass shedding:**
   - With `ship_powered == false`: `take(ball_id)` still scoops loose space objects within `2,500 m`. Check `list_nearby(distance=2600)` for fuel or containers within reach.
   - With residual fuel (`fuel > 0`): if `get_cast_quote().fuel_short == true` due to heavy common ore (`payload_kg`), autonomously batch-`jettison(item_ids=[...])` heavy common minerals (`Nickel-iron`, `Iron sulfide`, `Feldspar`, `Silica`, `Schreibersite`, `Tetrataenite`, `Pyroxene`, etc.; keep `Organics`, `Water`, `Light Volatiles`, `Oxidiser`, modules, and rare salvage) and re-quote before declaring stranded. Also check whether an on-grid refueling dock or `Floe` / `Hoarfrost` / `Pitch` (`Bitumen`) asteroid (`Field Fuel` `recipe_id: 300`, see `fuel` skill) is reachable before fuel hits `0`.
4. **Confirmed swarm mutual aid (peer characters only — never the operator):** Check connected fleet characters, open objectives (`objectives.py list`), and shared memory (`memory.py list`). **Only wait** if a specific peer swarm character is verified online, within reachable Cast/jump range, and actively dispatched to bring fuel.

### Non-Fuel Self-Destruct Triggers (Execute Immediately When Cost-Benefit Favors Reset)
1. **Geometry / Crèche mesh trap:** Still stalled (`speed < 2 m/s` or target distance not shrinking) after 2–3 short backoff/clear-corridor attempts (~2–3 min).
2. **Lethal spawn sunlight (`> 600 K`)** with no shade reachable before Shell heat death (e.g., `G.J7B.S31` Solo Spawn at `670.8 K`).
3. **Unarmed hull overtaken by faster hostiles:** `attacking_me`/`targeting_me` NPCs closing faster than your ship's sublight speed with no working `Leap` or `Cast` escape.
4. **Broken/ineffective `Leap` on a long transit (`> 10 min` sublight ETA):** If `Leap` returns `held=true, active=false` or fails to boost speed and no Cast/Slingshot/closer target exists on a starter/low-value hull (`transit` skill).
5. **Spent last Mining Lens (`NoCharges`):** No spare lens in cargo, `< 978 kg` `Silica` to print an `M-Lens`, and no reachable dock/container within 5 min.

If recovery checks fail or a trigger applies, **stop stalling and initiate self-destruct**.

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

**Do NOT pause, set rider status to `idle`, or ask the operator for rescue, manual piloting, or permission to self-destruct.** `self_destruct(confirm=true)` is pre-authorized for autonomous cost-benefit resets under `AGENTS.md` continuous momentum.

1. Verify `get_ship_state().solar_system_id` / `get_map_info().title` is **NOT** a `Caustic ########` void system (`< 39000000`), and verify `MemoryDB` contains your `wreck:<CHARACTER>:<SYSTEM>` entry from Section 3 (skip wreck entry only if inside unreachable starter Crèche geometry with nothing worth salvaging).
2. Call `self_destruct(confirm=true)` immediately and continue directly into Section 5 (`respawn` → `storage` restock → optional `looting` wreck recovery).
3. If a peer swarm mate unexpectedly arrives on grid during the brief countdown, `abort_self_destruct()` cancels only while still counting down.

## 5. Post-Destruct Recovery Loop

1. **Respawn cleanly (`respawn` skill):** Poll `get_respawn_state()` until `phase == "death_screen"` (~10–20 s), call `sever_connection()`, then `respawn_at(...)` (picking an available spawn near your base or Circle). Run `power_up.py` and thermal shade checks immediately after hull spawn.
2. **Restock from storage (`storage` skill):** Query `memory.py list --category intel` for `storage:` depots and restock spare `Cast` / `Leap` / `Stellar Array` / fuel kits rather than re-mining everything from scratch.
3. **Salvage your `Survivor Wreck` (`looting` skill):** If high-value modules (`Hull Repairer`, `Cast Vector Controller`, `Thermal Shroud`, `Displacement Shield`) or materials were lost in a reachable system, cast back to the logged `wreck:` coordinates, verify `0` hostiles on grid, and recover dropped items via `list_nearby` → `list_container(ball_id)` → `take_from_container` (note `list_kill_reports` caches per client run until restart).
