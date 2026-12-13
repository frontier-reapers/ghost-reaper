---
name: storage
description: Maintain spares caches, offload surplus loot and intermediates, manage Cycle 8 storage structures and ship cargo bays, and speed up post-loss recovery in EVE Frontier. Use before risky expeditions, when cargo bays fill up, when building/accessing Field Storage or Smart Storage Units or detached storage assemblies, or after respawning.
---

# EVE Frontier Storage & Spares Management

## 1. Why Maintain Spares in Storage ("One Is None, Two Is One")

Carrying all modules, intermediates, and reserves on one active ship creates four compounding risks:
- **Total-loss exposure:** One combat loss, solar overheat, or zero-fuel `self-destruct` wipes every unbanked backup.
- **Higher Cast fuel burn:** `get_cast_quote().payload_kg` scales Cast fuel cost up with carried mass — hauling hundreds of tonnes of heavy common minerals can bloat `payload_kg` enough to make even in-system Casts unaffordable in low fuel.
- **Section overload risk:** Heavy stacks push modular joints toward `list_sections().sections[].limit_t`.
- **Blocked loot & `Stellar Array` output:** Full holds block `loot` / `take` and stall passive `Stellar Array` `D-Fuel` generation.

Maintaining a stocked spares cache turns a ship loss into a 5-minute restock instead of restarting from starter equipment.

## 2. Cycle 8 Storage Mechanisms & Exact Commands

### A. Storage Structures (`Field Storage` vs. `Smart Storage Unit`)

Check `list_storage(ball_id)` to see which storage kind you are accessing:

| Kind | Structure | Auth / Online Rules | Exact Read / Transfer Calls |
| --- | --- | --- | --- |
| `cargo_bay` | `Field Storage` | Plain hold; no `wallet` scope needed | `list_storage(ball_id)` → `put_in_storage(ball_id, item_id, quantity=0)` / `take_from_storage(ball_id, item_id=..., quantity=0)` |
| `smart_storage` | `Smart Storage Unit` | Must be online (`SmartStorageOffline` otherwise); requires **`wallet` scope** to sign deposits & withdrawals (`scope_denied` without it) | `list_storage(ball_id)` returns `item_id: 0` (on-chain stacks) → `put_in_storage(ball_id, item_id, quantity=0)` / **`take_from_storage(ball_id, type_id=..., quantity=0)`** (pass `type_id`, not `item_id`) |

- **Placement rules:** Check `list_build_options()` before planning construction (`build_structure` → `deposit_items`). Note that `Network Node` (`88092`) may report `buildable: false` (`NotAStructure`) depending on server build, and structures cannot be placed near the starter Crèche (`CannotBuildNearStarterCreche`).
- **Range & warm-up:** Must be within the structure's access range (`NotInRange`), and newly built structures wait a short activation timer (`NotActiveYet`).

### B. Detached / Parked Storage Assembly (Modular Depot)

When building a dedicated depot section or parking a storage assembly (`assembly` skill):

1. Fit storage capacity (`Emergency Printer` recipes: `Cargo Hold` `type_id: 98308`, `recipe_id: 233`, `349.8 m³` capacity, `47 s`; `Cargo Container` `99029`, `recipe_id: 337`, `12.3 m³`, `23 s`; `Cargo Blister` / `Cargo Bin` `95315`, `recipe_id: 143`, `12.3 m³`, `23 s`).
2. Keep the depot section self-sustaining with power, fuel, and a powered, fueled **`Mass Displacement Shield`** (`type_id: 99034`, `displacement-shield` skill) in cool shade (`external < 200 K`), away from starter Crèche `Scavenger Drones`.
3. Locate owned assemblies via `list_my_structures()` and shared `MemoryDB` entries. Transfer cargo using `put_in_storage`/`take_from_storage` for storage structures, `list_dock_hold`/`take_from_dock` at docks (`docking` skill), or via `dock(ball_id)` + temporary `merge_section` / `move_to_container` / `detach_section` if owned and unshielded.

### C. Ship-Side Bay Management (`list_cargo().containers`)

- **Bay-tied storage:** Cargo is physically bound to specific containers (`Cargo Hold`, `Cargo Bin`, `Ore Hold`). Dedicated containers only accept matching types (`does_not_fit` otherwise).
- **Consolidate & free room:** Use `move_to_container(item_id, container_id, quantity=0)` and `stack_all` to organize bays and keep `>= 5–10 m³` free for `Stellar Array` `D-Fuel` and emergency loot.
- **Hard Safety Warnings:**
  - **Removing/uninstalling a storage module destroys its contents** — always empty a bay before uninstalling or detaching, and ask the operator before destroying a populated module.
  - `dismantle_structure(ball_id)` removes the structure and jettisons its contents into open space beside it (refused while docked or running jobs).
  - By contrast, jettisoning heavy common bulk ore via `jettison(item_ids=[...])` during a fuel emergency (to cut `payload_kg` or unblock `Stellar Array` `D-Fuel` output) is pre-authorized for autonomous execution (`fuel` skill).

## 3. Recommended Spares Cache Inventory

Stock at least **one full replacement kit** in storage before venturing into deep or hostile systems:

| Category | Priority Spares to Keep Stocked |
| --- | --- |
| **Fuel & Power** | `>= 500–1,000 kg` `D-Fuel` (`98667`) + `C-Fuel` (`98666`) if applicable, `1× Stellar Array` (`96055`, `recipe_id: 153`), `Oxidiser` (`98215`), spare `Fuel Bay` (`95324`, `recipe_id: 85`) |
| **Mobility & Scanning** | `Leap` (`recipe_id: 94`), `2× Leap Booster` (`343`), `Cast Vector Controller` (`316`), `2–3× Cast Torch / Lantern` (`315`), `Gravity Sensor`, `Directional Scanner` (`95322`) |
| **Survival & Defense** | `Thermal Salve` (`121`), `Homeostatic Inoculation` (`122`), `Thermal Shroud` (`116`), `Hull Repairer` / `Section Repair Unit` (`80`), `Mass Displacement Shield` (`342`) |
| **Mining & Combat** | Spare `Cutting Laser` lenses (`Recycled M-Lens` `83463` / synthetic `M-Lens`), `Crude Matter Extractor` (`102`) + Rift Mining Lenses, spare weapon/ammo |
| **High-Value Intermediates** | `Control Frame`, `C-Salt`, `Brine`, `Building Foam`, `Heat Frame`, `Sensor Proof Mass`, `Conductor Winding`, `Signal Wiring`, `Feral Data` |
| **Emergency Shells** | Spare printed Shells stored inside a fitted **Nest / Shell Stable** (`store_shell_in_nest`, `list_nest(module_id)` — see `respawn` skill) |

## 4. Operational Cadence & Shared `MemoryDB` Manifest

1. **Before risky runs** (new system exploration, combat grids, Rift harvesting, `> 480 K` solar zones): dock at your storage depot, deposit surplus ores/intermediates and duplicate modules, verify fuel is Green (`>= 35%`, `fuel` skill), and undock lean.
2. **After every deposit or withdrawal:** Record/update the depot location and inventory in `MemoryDB` so every character in the fleet knows where to restock after a loss:
   ```bash
   python .agents/skills/pilot/scripts/memory.py add --category intel --key "storage:<SYSTEM>:<LABEL>" --title "Spares cache in <SYSTEM>" --content "Location: <SYSTEM> (<SYSTEM_ID>), ball_id=<BALL_ID>, near <CAST_TARGET> pos=[x,y,z], shield/fuel status, stocked spares: ..." --character "<CHARACTER>"
   ```
3. **Post-loss / post-respawn restock (`respawn` / `self-destruct` skills):** Query `python .agents/skills/pilot/scripts/memory.py list --category intel` for `storage:` entries, cast/fly to the depot, equip your replacement kit, and update the manifest before resuming objectives.
