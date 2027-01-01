---
name: self-destruct
description: Apply cost-benefit self-destruct resets when a ship is stranded, trapped in geometry, baked in lethal sunlight, or stuck on a fresh/low-value hull where resetting is faster than recovering. Use when fuel reaches 0, a ship is deadlocked without fuel/Stellar Array/reachable supplies, trapped in Crèche mesh, facing broken Leap or spent lens deadlocks, or deciding between recovery effort and respawning.
---

# EVE Frontier Self-Destruct & Cost-Benefit Fast Reset

## 1. Core Principle — Prefer `ascend()` Over `self_destruct()`, Never Wait on the Operator

> [!IMPORTANT]
> **Prefer `ascend()` over `self_destruct(confirm=true)`:** Before destroying a hull with `self_destruct`, **check `get_character_sheet()` (`ascend_offered`) and try `ascend()` first**. Ascending leaves your **ship intact in space** (instead of destroying it into a wreck), banks this incarnation's Memories into `character_memories`, and still lets you respawn in a fresh shell. (Requires `ascend_offered` and, per the MCP schema, `near_own_hangar` — an active Smart Hangar such as a Refuge or Nest within `5 km`.) Fall back to `self_destruct(confirm=true)` → `sever_connection()` → `respawn_at(...)` only when `ascend()` is refused (`NotOffered`, `NotNearAHangar`, `NoMemoriesToAscend`, `MemoriesUnavailable`).

> [!NOTE]
> **Stranded in a `Caustic ########` void (`solar_system_id >= 39000000`):** Casting back to the `0.0 ly` parent runs `within_system: true`, and forward casts past the parent star are ray-obstructed (`614×–2,430×` bubble spread). **First sweep `list_known_systems()`** for a clear backward-hemisphere non-`0.0 ly` visited catch system (`break_chance: None`, `landing_spread <= 0.20 × real_bubble`) — escaping intact without a `Locus` IS possible when the Caustic lies on the clear side of its parent star! Only if no clear large catch system exists, shield up and wait for a **`Locus`** catch gate if planned; otherwise **prefer `ascend()` first** (to keep the hull intact if available), falling back to **`self_destruct(confirm=true)` → `sever_connection()` → `respawn_at(...)` (live-verified clean in Cycle 8, ~31 s, no character-lock bug)**. Note that `self_destruct` shows a 60 s in-game confirmation popup unless **Settings → GHOST PROTOCOL → Allow self-destruct without asking** is enabled.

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
2. **Lethal spawn sunlight (`> 600 K`)** with no shade reachable before Shell heat death (e.g., high-flux Solo Spawns at `~670 K`).
3. **Unarmed hull overtaken by faster hostiles:** `attacking_me`/`targeting_me` NPCs closing faster than your ship's sublight speed with no working `Leap` or `Cast` escape.
4. **Broken/ineffective `Leap` on a long transit (`> 10 min` sublight ETA):** If `Leap` returns `held=true, active=false` or fails to boost speed and no Cast/Slingshot/closer target exists on a starter/low-value hull (`transit` skill).
5. **Spent last Mining Lens (`NoCharges`):** No spare lens in cargo, `< 978 kg` `Silica` to print an `M-Lens`, and no reachable dock/container within 5 min.

If recovery checks fail or a trigger applies, **stop stalling and initiate self-destruct**.

## 3. Pre-Reset Checklist (Preserve Ship or Wreck Recovery)

1. **Record ship/wreck location & manifest in `MemoryDB` BEFORE resetting:**
   - Capture `get_ship_state()` (`solar_system_id`, `position`), nearest cast target/landmark, and high-value fitted modules or cargo so you (or a swarm mate) can cast back to re-board your intact ship (if using `ascend()`) or recover dropped modules from your `Survivor Wreck` (if falling back to `self_destruct`):
   ```bash
   python .agents/skills/pilot/scripts/memory.py add --category intel --key "wreck:<CHARACTER>:<SYSTEM>" --title "Self-destruct/ascend ship in <SYSTEM>" --content "System <SYSTEM> (<SYSTEM_ID>), pos=[x,y,z], nearest landmark <TARGET> (<DIST> m). Notable modules/cargo: ..." --character "<CHARACTER>"
   ```
   - If preserving an invested ship via `ascend()` and not in lethal solar heat, raise `Displacement Shield` (`active=true, usable=true` past `60 s`) first if fitted and fueled.
2. **Update rider activity:**
   ```bash
   python .agents/skills/pilot/scripts/activity.py set --character "<CHARACTER>" --text "Stranded in <SYSTEM>; ascending/self-destructing to respawn"
   ```
3. **Check berthing state:** `self_destruct` refuses with `SelfDestructDeniedWhileBerthed` if berthed — undock/unberth first if applicable.

## 4. Autonomous Execution Protocol

**Do NOT pause, set rider status to `idle`, or ask the operator for rescue, manual piloting, or permission to reset.** Both `ascend()` and `self_destruct(confirm=true)` are pre-authorized for autonomous cost-benefit resets under `AGENTS.md` continuous momentum.

1. Verify `MemoryDB` contains your `wreck:<CHARACTER>:<SYSTEM>` entry from Section 3 (skip only if inside unreachable starter Crèche geometry with nothing worth salvaging; for an invested hull inside a `Caustic ########` void, confirm no `Locus` rescue is planned first).
2. **Try `ascend()` first:** Check `get_character_sheet()` (`ascend_offered`, `near_own_hangar`) and call `ascend()` to respawn in a fresh shell while leaving the ship intact in space.
3. **Fall back to `self_destruct(confirm=true)`** only if `ascend()` is refused (`NotOffered`, `NotNearAHangar`, `NoMemoriesToAscend`, `MemoriesUnavailable`), then continue directly into Section 5 (`respawn` → `storage` restock → optional `looting` wreck recovery).
4. If a peer swarm mate unexpectedly arrives on grid during a self-destruct countdown, `abort_self_destruct()` cancels only while still counting down.

## 5. Post-Destruct Recovery Loop

1. **Respawn cleanly (`respawn` skill):** Poll `get_respawn_state()` until `phase == "death_screen"` (~10–20 s), call `sever_connection()`, then `respawn_at(...)` (picking an available spawn near your base or Circle). Run `power_up.py` and thermal shade checks immediately after hull spawn.
2. **Restock from storage (`storage` skill):** Query `memory.py list --category intel` for `storage:` depots and restock spare `Cast` / `Leap` / `Stellar Array` / fuel kits rather than re-mining everything from scratch.
3. **Salvage your `Survivor Wreck` (`looting` skill):** If high-value modules (`Hull Repairer`, `Cast Vector Controller`, `Thermal Shroud`, `Displacement Shield`) or materials were lost in a reachable system, cast back to the logged `wreck:` coordinates, verify `0` hostiles on grid, and recover dropped items via `list_nearby` → `list_container(ball_id)` → `take_from_container` (note `list_kill_reports` caches per client run until restart).
