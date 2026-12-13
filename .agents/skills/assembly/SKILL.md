---
name: assembly
description: Build, merge, detach, load-balance, and protect Cycle 8 modular assemblies in EVE Frontier. Use when planning or constructing sections (`plan_section`, `construct_planned_section`), merging or detaching sections (`merge_section`, `detach_section`), verifying load limits (`list_sections`), managing bay-tied cargo/fuel, or setting up a Mass Displacement Shield.
---

# Cycle 8 Modular Assembly & Protection

Both ships and space structures share one modular section system. Layout directly governs connector load limits, bay-tied cargo/fuel access, power balance, and whether a Cast field fits the hull.

## 1. Inspect Layout & Load Limits First

Always check `list_sections()`, `list_modules()`, `list_cargo()`, and `get_vitals()` before modifying an assembly:

- **15 exterior module cap:** `list_sections()` reports `exterior_modules` vs. `exterior_limit` (`15` across headlights, thrusters, weapons, `Cast Torch`es, `Leap Booster`s, etc.).
- **Connector load limits:** Each section reports `load_t`, `limit_t`, `load_mark`, `joints`, and `free_connectors`. Exceeding connector load limits can **forcibly shed sections**. Rearranging heavy modules or using lighter materials in digital chemistry redistributes load.

## 2. Planning, Building & Merging Sections

1. **Build a new section:** Use the internal **Assembler** (`plan_section` → `get_build_plan` → `construct_planned_section` → `deliver_section` via `list_deliver_ports`, or `remove_planned_section` to cancel).
2. **Merge two assemblies:** Use the `docking` skill (`python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --ball-id "<BALL_ID>" --lane dock --inspect-ports`, then `--lane dock --merge` directly — do **not** chain `--merge-preview` then `--merge`, because `--merge-preview` stays docked and causes `--merge` to return `already_docked_elsewhere`). Prefer pinning `--ship-port` to lateral `x-` (`:6`) onto target `y+` (`:1`) so both the forward `y+` `Docking Clamp` and starboard `x+` `Cutting Laser` stay unobstructed. Manually, approach within `<= 50 m`, call `dock(ball_id)` (`cancel_docking()` if stalled), confirm `get_dock_status().docked == true`, inspect `get_merge_preview()`, and call `merge_section()`.
3. **Cast field fit:** Verify all sections fit inside the `Cast Vector Controller` + `Cast Torch` (`Lantern`) field and check `get_cast_quote(target_id).arrival >= 1.0` before casting. For `Slingshot` static casts, a merged 3-section hull (`hull_radius_m: 33.2 m`) fits cleanly inside the `[136.3, 134.9, 126.8]` m field (`to_edge: 0.0`) once initiated at `<= 500 m`.

## 3. Pre-Detach Safety Checklist (`detach_section`)

Because cargo, fuel, and power modules live physically on specific sections:

1. **Power & fuel:** Confirm the section you are keeping (`set_root_section` / piloted command section) retains at least one generator and an online **Fuel Bay** with matching fuel (`C-Fuel` for `Crude Generator`, `D-Fuel` for `Field Generator`, either for `Emergency Generator` — see the `fuel` skill). Losing a section's generation or fuel supply trips the remaining grid's breaker.
2. **Cargo bays:** Check `list_cargo().containers` — detaching a section removes access to its bays. **Removing a storage module destroys its contents.**
3. **Autonomous detached sections:** An unpiloted detached section (e.g., an industrial refinery, aimed Cast gate, or dedicated spares depot — see the `storage` skill) keeps operating only while it retains its own power, fuel, and enabled modules; find your owned assemblies via `list_my_structures()` or the system map.

## 4. Mass Displacement Shield (Replaces Refuge)

- **Only offline protection in Cycle 8:** Built via digital chemistry (`Emergency Printer`, `recipe_id: 342`, `5.0 kg Brine`, `128 m³` volume, `~10.43 t` mass) and fitted internally. Once activated, it takes **60 seconds** to come up and makes the ship **invulnerable** while active, **but locks out movement and all other modules**.
- **Must stay powered and fueled:** Unlike legacy Refuge berthing, **do not power down** while relying on a Mass Displacement Shield — it persists while logged out only as long as the assembly remains powered (`ship_powered: true`) and fueled.
- **Crèche warning:** Starter Crèche **Scavenger Drones** can reclaim debris and unshielded logged-out assemblies left there.
- **Full build & pre-logout guide:** See the `displacement-shield` skill (`.agents/skills/displacement-shield/SKILL.md`) for the complete `recipe_id: 342` input/Crude Matter chain, `128 m³` / `10.43 t` fitting checks, and pre-logout invulnerability checklist.
