---
name: solo-spawn
description: Operate, loot, expand, and clear sites in a Cycle 8 Solo ("Alone") Spawn in EVE Frontier. Use when spawning via Solo Spawn (method_index: 1), looting the Solo Spawn Supply Dock (Displacement Shield and Anchor), docking and attaching extra assemblies (merge_section), fighting local Solo Spawn NPCs, or deciding whether to build out locally vs. reset.
---

# EVE Frontier Solo ("Alone") Spawn Playbook

## 1. What Is Achievable in a Solo Spawn

Choosing **Solo Spawn** (`method: "Solo Spawn"`, `method_index: 1`) places you outside the Crèche in a pre-merged hull (`Propulsion Engine R10`, `4× Fuel Bay`, `349.8 m³` cargo, **`Leap` online**, and **`0` `Leap Booster`s** fitted). While unboosted travel starts at sublight speed (`~77.7 m/s`), Solo Spawn grids are rich self-contained bootstrap arenas:

- **Supply Dock (`Displacement Shield` + `Anchor`):** The Solo Spawn **Supply Dock** (`Supply Dock` / `Supply Station` / `Access Dock`) holds a ready-made **`Displacement Shield`** (`type_id: 99034`, `128 m³`, `~10.43 t`) and an **`Anchor`**, plus dock refueling/services — bypassing the `Brine` / `Crude Matter` crafting bottleneck for offline protection (`displacement-shield` skill).
- **Extra Assemblies to Dock & Attach:** Loose/abandoned `Assembly` hulls sit in the Solo Spawn area and can be docked with and attached (`merge_section`) to expand cargo/fuel bays, power, propulsion, or module capacity and recover fitted/stored modules (`docking` & `assembly` skills).
- **Local NPCs & Salvage Sites:** Guarded signatures/POIs around Solo Spawns host hostile NPCs (e.g., `Quarrier`, `Caird`, and `Luthier` Conservator Drones observed at Solo Spawn sites such as `9QMPK` in `J51|221` and `1KG0C` in `GES|V11`) alongside salvageable debris, `Mummified Corpses`, and extra `Assembly` hulls (`combat` & `looting` skills).
- **Local Asteroids & Shade:** Nearby asteroids (e.g., `Shocked Ingot`) provide `2.7–77 K` solar shade (`heat` skill) and raw materials for local digital chemistry (`Emergency Processor` / `Emergency Printer`).

## 2. Immediate Post-Spawn Triage

1. **Thermal & threat check first:** Immediately call `get_temperature()` and `list_ships()`.
   - If spawning in lethal sunlight (`> 600 K`, e.g., `G.J7B.S31` at `670.8 K`) with no reachable shade before Shell heat death, execute an immediate `self_destruct` reset (`self-destruct` skill).
   - Otherwise, note nearby asteroid/dock shade (`external < 200 K`).
2. **Power up & restore flight control:** Run `.agents/skills/pilot/scripts/power_up.py` (or `set_ship_power(on=true)`), call `open_view(view="inflight")`, and zero all 6 `set_flight_input` axes (`pitch`, `yaw`, `roll`, `vertical_strafe`, `horizontal_strafe`, `brake`).
3. **Survey the full grid before moving:** Because `list_nearby` truncates at 60 objects, run `list_nearby(distance=100000)`, `list_markers()`, `list_sites()`, `list_signatures()`, and query `MemoryDB`:
   ```bash
   python .agents/skills/pilot/scripts/memory.py list --category intel --q "<SYSTEM>"
   ```
   Map the **Supply Dock**, **extra `Assembly` hulls**, shaded asteroids, and any hostile NPCs (`attacking_me` / `targeting_me` / `npc`).

## 3. Priority 1 — Dock & Loot the Supply Dock (`Displacement Shield` & `Anchor`)

1. **Safety & ETA gate:** Confirm `0` hostiles around the dock (`list_ships()`) and verify sublight ETA via `sublight_transit.py --eta-check-only` (`<= 300 s` soft cap / `<= 600 s` hard cap per the `transit` skill).
2. **Dock, refuel & loot (`docking` skill):**
   ```bash
   python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --ball-id "<DOCK_BALL_ID>" --refuel --take-all
   ```
   *(If driving manually once docked, call `get_dock_services()`, `list_dock_hold()`, and `take_from_dock(item_id=0)` with zero args on the inspect calls.)*
3. **Inspect & verify cargo:** The pre-merged `349.8 m³` bay easily holds the **`Displacement Shield`** (`128 m³`) and **`Anchor`**. Inspect the `Anchor` via `list_cargo()` and `show_info(type_id=<ANCHOR_TYPE_ID>)` and record its exact `type_id`, volume, mass, and capabilities in `MemoryDB` if not yet documented.
4. **Fit the `Displacement Shield` (`displacement-shield` skill):** Check connector load limits (`list_sections().sections[].load_t / limit_t`), query `list_fit_spots(item_id=<SHIELD_ITEM_ID>)`, and `install_module(...)`. Keep it **inactive** until parked in a cool, clear spot for offline lockdown (raising it locks out propulsion and all other modules).

## 4. Priority 2 — Dock With & Attach Extra Assemblies

1. **Clear or confirm `0` hostiles:** Never dock/merge under fire; clear guarding NPCs first or pick an unguarded `Assembly`.
2. **Inspect ports & preview merge (`docking` + `assembly` skills):** Approach within `<= 50 m`, inspect connector capacity (`list_sections()` vs. the **15 exterior module** limit), and merge via `dock_assembly.py`:
   ```bash
   python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --ball-id "<ASSEMBLY_BALL_ID>" --inspect-ports
   python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --ball-id "<ASSEMBLY_BALL_ID>" --lane connect --merge
   ```
   `--merge` verifies `get_merge_preview(ball_id)` (`mergeable == true`, acceptable `exterior_modules`, and `shed_section_ids`) before calling `merge_section()`.
3. **Post-merge audit & `Leap Booster` recovery:** Check `list_modules()` and `list_cargo()` for newly gained modules (weapons, `Leap Booster`s, bays, generators):
   - Mount any `Leap Booster`s on **`facing: "y-"` (aft)** exterior spots (`list_exterior_spots` paged via `offset=60, 120, ...`) and online them to unlock full `~2.5 km/s` Leap speed.
   - Balance power load (`power_load <= power_output`) so the main breaker cannot trip, and verify all `Fuel Bay`s / cargo bays.

## 5. Priority 3 — Fighting Solo Spawn NPCs & Clearing Guarded Sites

1. **Pre-combat readiness (`combat` skill):**
   - Fit and online a real combat weapon (`Needle` or loaded turret — not `Cutting Laser`), charge capacitor (`>= 75%`), and bring a `Hull Repairer` if available.
   - Secure high-value Supply Dock loot (`Displacement Shield`, `Anchor`) by fitting or caching it (`storage` skill) before engaging packs.
   - Check thermal headroom (`external < 250 K` preferred; Solo Spawn grids like `J51|221` / `GES|V11` often sit at `470–495 K` in sunlight) and remember your sublight speed (`~77.7 m/s`) if `Leap Booster`s are not yet fitted.
2. **Engage & pulse repairs safely:** Use `defend.py` / `combat` tactics, keep a `>= 25%` capacitor escape reserve, and pulse `Hull Repairer` one cycle at a time only in open cool space (never while docked or firing).
3. **Enforce the `0` hostiles gate (`looting` skill):** Only loot `Salvageable Debris/Scrap/Section`, `Mummified Corpses`, or dock with newly freed `Assembly` hulls once `list_ships()` confirms `0` hostiles on grid.

## 6. Mobility & Reset Decision Rule

- **Never slow-boat past `> 600 s`:** Do not bypass `leap_to.py` (`missing_leap_boosters`) aborts with raw `fly_to` + long `schedule(...)` slowboats (`transit` skill).
- **Do not blindly self-destruct out of a viable Solo Spawn:** Check for the Supply Dock (`Displacement Shield` + `Anchor`), reachable extra assemblies, and local rocks/shade first.
- **When to reset (`self-destruct` skill):** Reset to a **Crèche Public Spawn** (`method_index: 0`) only if spawning in lethal unavoidable sunlight (`> 600 K`) or genuinely deadlocked with no reachable Supply Dock, extra assemblies, or local materials within safe sublight range.
