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

- **Placement rules:** Check `list_build_options()` before planning construction (`build_structure` → `deposit_items`). On builds where `Network Node` (`88092`) reports `buildable: false` (`NotAStructure`) and monoliths (`SEER`/`HARBINGER`/`RAINMAKER`, `2,400× Building Foam`) require node range, use a modular shielded `Assembly` (Section 2B / `assembly` skill) as the live static storage base. Structures also cannot be placed near the starter Crèche (`CannotBuildNearStarterCreche`).
- **Range & warm-up:** Must be within the structure's access range (`NotInRange`), and newly built structures wait a short activation timer (`NotActiveYet`).

### B. Detached / Parked Storage Assembly (Modular Depot)

When building a dedicated depot section or parking a storage assembly (`assembly` skill):

1. Fit storage capacity (`Emergency Assembler` / `Emergency Printer` recipes: `Cargo Hold` `type_id: 98308`, `recipe_id: 233`, `349.8 m³` capacity, `47 s`, `389× Structural Plate` + `7,647 kg` `Glass Formation`; `Cargo Container` `99029`, `recipe_id: 337`, `12.3 m³`, `23 s`, `5,844 kg`; `Cargo Blister` / `Cargo Bin` `95315`, `recipe_id: 143`, `12.3 m³` capacity, **`16.0 m³` crafted item volume**, `23 s`, `5,334 kg`, `212× Plate` + `4,155 kg` `Glass Formation`).
   - **`Cargo Blister` (`r143`) `16.0 m³` item-size trap:** Although a fitted `Cargo Blister` holds `12.3 m³`, the crafted item itself occupies **`16.0 m³`** — `collect_output` requires `>= 16.0 m³` free in one bay, and Blisters cannot be looted into a `12.3 m³` Blister bay. Transfer onto small-bay hulls via `--lane connect --merge` → `move_module` → `detach_section`. Lighter than `Cargo Container` (`5,334 kg` vs `5,844 kg`), and **`Exclave Utility Section 01v11` holds `50+` interior Blisters (`650+ m³` without risking `r233`)**.
   - **`Cargo Hold` (`98308`, `r233`) & `Ore Hold` (`98833`, `r335`) `384 m³` single-bay collection blocker (with `F5 → I → E` floating-can workaround):** Although `Cargo Hold` (`349.8 m³` capacity) and `Ore Hold` (`352.9 m³` capacity) offer huge storage, each crafted output item itself occupies **`384.0 m³`** in cargo. `collect_output` checks **single-bay** free space, not aggregate ship free space — even with `393.41 m³` free across 5 fitted containers, `collect_output` refuses with `DigitalChemistryJobError_DestinationFull: free 393.409, required 384`. **Never call `collect_output` on `r233`/`r335`**; instead, **calling `jettison_industry_items(module_id)` ejects the finished `Cargo Hold` intact (NOT destroyed!) into a floating `Cargo Container` right beside the ship (`20 m`)**. In the **game client UI**, open `F5` (Assembly) → `I` (Install) → press **`E`** to cycle containers until you reach the floating `Cargo Container` and install it directly. **This works even while `Displacement Shield` is active** (zero shield drop); an empty `Exclave Utility Section 01v11` (`level 2`) fits up to **`2×` `349.8 m³` `Cargo Hold`s**, and delivering a new `Utility 01v11` via `r332` `deliver_section` also succeeds behind an active `Displacement Shield`. **⚠️ Jetcan expiry warning (`~2 h`):** Floating `r233` cans despawn after `~2 h` if not installed (live-verified) — only jettison/print `r233` when the operator is ready to install right away. *(Ghost Protocol MCP limitation, live-verified: `list_fit_spots` / `install_module` both reject `item_id` inside floating cans with `not_an_interior_module: "is not an interior module in your cargo"` — so autonomous MCP-only expansion should use `Cargo Blister` `r143`.)*
   - **Section compatibility & off-ecliptic siting:** On `Exclave General Root 04` (`99225`), interiors fit `Cargo Blister`/`Cargo Container`, `Fuel Bay`, `Emergency Generator`, and `Displacement Shield`, whereas `Cargo Hold` (`98308`) requires `Exclave Utility Section 01v11`. See the `assembly` skill for off-ecliptic `~400 ls` cardinal-axis siting (`cast_plot` open-space hop) and `Exclave General Root 04` construction.
2. Keep the depot section **outside orbital sites** (`~400 ls` / `~120 Gm` off-ecliptic open space, never parked inside a `Garden`/`Grove`/`Shale`/belt/beacon grid where players camp and roaming `Shambler`/`Ostler` patrols spawn) and self-sustaining with power, fuel, and a powered, fueled **`Mass Displacement Shield`** (`type_id: 99034`, `displacement-shield` skill) in cool shade (`external < 200 K`), away from starter Crèche `Scavenger Drones`. Unmanned unshielded parked assemblies near sites/gates can be destroyed by players **without generating a pilot `list_kill_reports` entry** (verify via `list_my_structures()` / revisit). When accessing a depot via temporary `merge_section` → `detach_section`, note that the **detached assembly receives a new `ball_id`, `ship_item_id`, and name** — immediately update its `MemoryDB` `storage:` record with the new IDs and verify its shield is active (`active=True, usable=True` past `60 s`) before departing.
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
2. **After every deposit or withdrawal (upsert hygiene):** Use **one canonical key per base** (`storage:<SYSTEM>:<BASE_NAME>`) so stale manifests never linger after a rename, rebuild, or withdrawal. Immediately update or delete (`memory.py delete --id <ID>`) any superseded `storage:` entry so every character in the fleet sees accurate inventory:
   ```bash
   python .agents/skills/pilot/scripts/memory.py add --category intel --key "storage:<SYSTEM>:<LABEL>" --title "Spares cache in <SYSTEM>" --content "Location: <SYSTEM> (<SYSTEM_ID>), ball_id=<BALL_ID>, near <CAST_TARGET> pos=[x,y,z], shield/fuel status, stocked spares: ..." --character "<CHARACTER>"
   ```
3. **Post-loss / post-respawn restock (`respawn` / `self-destruct` skills):** Query `python .agents/skills/pilot/scripts/memory.py list --category intel` for `storage:` entries, cast/fly to the depot, equip your replacement kit, and update the manifest before resuming objectives.

## 5. Stash, Detach, Reset & Re-Merge Workflow (Building Larger Ships Across Resets)

When a hull is heavily damaged, thermally trapped, or stuck on a bad state (e.g., `arrival: 0.0`) **while in cool shade (`2.7 K`) with `0` hostiles**, do **not** lose your hard-earned modules and cargo in a `self_destruct`:

1. **Consolidate cargo onto a detachable section:**
   - Use `list_sections()` and `list_cargo()` to pick a non-root section holding a `Cargo Hold` (`container_id`, `349.8 m³`).
   - Move all high-value items from the root `Cargo Blister` into that `Cargo Hold` via `move_to_container(item_id, container_id, quantity=0)`.
2. **Detach the section intact (works even unpowered at `0` fuel):**
   - Record `get_ship_state().position` first.
   - Call `detach_section(section_id=<SEC_ID>, connector_id=<CONN_ID>, confirm=true)`. All fitted modules and bay contents stay attached to the detached `Assembly`. This succeeds even when `ship_powered == false` (`0` fuel), letting you preserve a loaded `Utility` section intact and self-destruct only the empty bare root pod.
   - Call `list_ships()` to capture the detached assembly's `ball_id` and name (e.g., `Assembly #AA-0001`, owned by you).
3. **Log coordinates in `MemoryDB` and expedition log:**
   - `python .agents/skills/pilot/scripts/memory.py add --category intel --key "storage:<SYSTEM>:<LABEL>" --title "..." --content "pos=[x,y,z], ball_id=..., inventory: ..."`
4. **Reset cleanly:**
   - `self_destruct(confirm=true)` → wait for `death_screen` → `sever_connection()` → `respawn_at(<SYSTEM_ID>, 0, 0)` (Crèche Public Spawn).
   - Exit Crèche via `creche_exit.py` + `fit_creche_leap.py` (`Leap` + `2× Leap Booster` + `349.8 m³` fresh companion section).
5. **Re-merge to build a larger ship (instead of just looting):**
   - Return via `Slingshot` / `Leap` to the parked assembly's coordinates.
   - Check the **`15` exterior module limit** (`list_sections().exterior_limit`). If the merged total exceeds `15` (e.g., `16 / 15`), uninstall a low-value exterior module (`Headlight`) first.
   - Inspect ports via `dock_assembly.py --lane connect --inspect-ports` and merge inline (`--merge` or `merge_section()` once docked).
   - Result: a fresh `100%` HP **3+ section ship** with stacked cargo (`~712 m³`), extra `Fuel Bay`s, extra `Capacitor`s, and all previous modules/materials preserved.
