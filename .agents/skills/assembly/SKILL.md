---
name: assembly
description: Build, merge, detach, load-balance, and protect Cycle 8 modular assemblies and static modular bases in EVE Frontier. Use when planning or constructing sections with an Emergency Assembler (`plan_section`, `assign_builder`, `construct_planned_section`, `deliver_section`), fitting tipped interior modules (`tipped=true`), managing `Anchor` power/burn, siting off-ecliptic static bases, verifying load limits (`list_sections`), managing bay-tied cargo/fuel, or setting up a Mass Displacement Shield.
---

# Cycle 8 Modular Assembly & Protection

Both ships and space structures share one modular section system. Layout directly governs connector load limits, bay-tied cargo/fuel access, power balance, and whether a Cast field fits the hull.

## 1. Inspect Layout & Load Limits First

Always check `list_sections()`, `list_modules()`, `list_cargo()`, and `get_vitals()` before modifying an assembly:

- **15 exterior module cap:** `list_sections()` reports `exterior_modules` vs. `exterior_limit` (`15` across headlights, thrusters, weapons, `Cast Torch`es, `Leap Booster`s, etc.).
- **Connector load limits:** Each section reports `load_t`, `limit_t`, `load_mark`, `joints`, and `free_connectors`. Exceeding connector load limits can **forcibly shed sections**. Rearranging heavy modules or using lighter materials in digital chemistry redistributes load.

## 2. Planning, Building & Merging Sections

1. **Build a new section with `Emergency Assembler` (`type_id: 99663`, `recipe_id: 356`):**
   - Fit `Emergency Assembler` (`4×4×1` interior footprint); if `list_fit_spots` returns `no_room`, relocate smaller modules across sections via `move_module` (works across sections on the same hull) or temporarily uninstall an empty bulky module such as `Anchor` (`96 m³`). Note that `Exclave Mobility Extension 01` (`Section`, `lvl=3`) has only **one** `4×4×1` interior bay (`(-6, -3)`), shared by `Displacement Shield` (`128 m³`) and `Emergency Assembler` (`128 m³`) — deactivate `Displacement Shield` (wait for `cooldown == false`!), swap it out to fit `Emergency Assembler` (e.g., to craft `Torch Ejector` `recipe_id: 318`), then swap `Displacement Shield` back in. Also note `Emergency Assembler` (`99663`) does **not** craft `Rift Mining Lens`.
   - Run `plan_section(...)` and verify `get_build_plan()` reports `state: "ok"` and `warnings: []`.
   - Call `assign_builder(module_id=<assembler_id>, assigned=true)` (required; `construct_planned_section` fails with `not_assigned` otherwise).
   - Call `construct_planned_section(entry_id=<id>, module_id=<assembler_id>)` (returns the build `recipe_id`).
   - Call `start_job(module_id=<assembler_id>, recipe_id=<recipe_id>, runs=1)` and wait until `list_industry()` shows `state: "ready"`.
   - Call `list_deliver_ports(module_id=<assembler_id>)` → `deliver_section(module_id=<assembler_id>, port=[section_id, connector_id], item_connector=..., rotation=...)` (or `remove_planned_section` to cancel).
   - **Verified `Exclave General Root 04` (`type_id: 99225`, `recipe_id: 292`):** Costs `247× Girder` (`recipe_id: 301`), `1,200× Structural Plate` (`69`), and `2,382 kg` `Solid` (`9 s` assembly). Provides `limit_t: 5,575.2 t` (`load_t: ~139.4 t` empty) and 3 free `2×2` connectors (`[4, 5, 6]`). Its interior (`levels 0–2`) fits `Displacement Shield`, `Emergency Generator`, `Fuel Bay`, `Cargo Blister`, and `Cargo Container`, **not** `Cargo Hold` (`98308`, requires `Exclave Utility Section 01v11` level `2`) or `Anchor` (`99419`, requires `tipped=true` on `Exclave Utility Section 01v11` levels `3–4`).
2. **Merge two assemblies:** Use the `docking` skill (`python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --ball-id "<BALL_ID>" --lane dock --inspect-ports`, then `--lane dock --merge` directly — do **not** chain `--merge-preview` then `--merge`, because `--merge-preview` stays docked and causes `--merge` to return `already_docked_elsewhere`). Prefer pinning `--ship-port` to lateral `x-` (`:6`) onto target `y+` (`:1`) so both the forward `y+` `Docking Clamp` and starboard `x+` `Cutting Laser` stay unobstructed. Manually, approach within `<= 50 m`, call `dock(ball_id)` (`cancel_docking()` if stalled), confirm `get_dock_status().docked == true`, inspect `get_merge_preview()`, and call `merge_section()`.
3. **Cast field fit:** Verify all sections fit inside the `Cast Vector Controller` + `Cast Torch` (`Lantern`) field and check `get_cast_quote(target_id).arrival >= 1.0` before casting. For `Slingshot` static casts, a merged 3-section hull (`hull_radius_m: 33.2 m`) fits cleanly inside the `[136.3, 134.9, 126.8]` m field (`to_edge: 0.0`) once initiated at `<= 500 m`.

### Interior Fitting Geometry, `Anchor` & Static Modular Bases

- **Tipped interior fitting (`tipped=true`):** When `list_fit_spots(item_id)` returns `why: "only_tipped"` (for example, `Anchor` `[2,2,3]`), re-query with `tipped=true` (not `tip=true`) and pass `tip_x`/`tip_y` to `install_module` or `move_module`. If `install_module` reports an Apply refusal despite issuing, reconcile against `list_modules()` before retrying — the change may have already committed.
- **`Anchor` (`type_id: 99419`, `96 m³`) power & burn rules:** Installing `Anchor` auto-enables it `online: true` and draws `~2.91–3.39 MW` (tripping a single `1.81 MW` `Emergency Generator` — requires `>= 2× Emergency Generator`), raising total ship D-Fuel burn to `~9.1–10.6 kg/min`. Switch `Anchor` offline (`set_module_online(module_id, online=false)`) unless actively anchoring a heavily fueled station; rely on `Mass Displacement Shield` (`0.01 MW`) for unattended offline protection.
- **Off-ecliptic static modular base siting:** On builds where `Network Node` (`88092`) returns `NotAStructure`, a multi-section modular `Assembly` (`Exclave General Root 04` + storage + `Fuel Bay`s + `Emergency Generator` + `Displacement Shield`) serves as the practical static storage base. Site it a few hundred light-seconds (`~120 Gm` / `~400 ls`) off-ecliptic along a cardinal axis (e.g., `-Y` from an outer asteroid belt) using an open-space `cast_plot(target_id=0, distance, x, y, z)` for permanent cryogenic cooling (`~39 K`), zero belt traffic, and exact pinpoint Cast round-trips (`arrival: 1.0`, `~4 m` spread).

## 3. Pre-Detach Safety Checklist (`detach_section`)

Call `detach_section(section_id, connector_id, confirm=false)` (the default) for a safe dry-run returning `sections_leaving`, `modules_leaving`, `groups_lost`, and `links_cut` before committing `confirm=true`. Because cargo, fuel, and power modules live physically on specific sections:

1. **Power & fuel:** Confirm the section you are keeping (`set_root_section` / piloted command section) retains at least one generator and an online **Fuel Bay** with matching fuel (`C-Fuel` for `Crude Generator`, `D-Fuel` for `Field Generator`, either for `Emergency Generator` — see the `fuel` skill). Losing a section's generation or fuel supply trips the remaining grid's breaker.
2. **Cargo bays & `Fuel Bay` transfer:** Check `list_cargo().containers` — detaching a section removes access to its bays. **Removing a storage module destroys its contents.** By contrast, `uninstall_module` + `install_module` on a **`Fuel Bay` (`95324`) preserves 100% of stored fuel**; to move a `24.0 m³` `Fuel Bay` onto a small-cargo base (`Cargo Blister` `12.3 m³` max), use `merge_section` → `move_module` across sections → `install_module` spare bay → `detach_section`.
3. **Autonomous detached sections & Cast-bubble towing hazard:** An unpiloted detached section (e.g., an industrial refinery, aimed Cast gate, or dedicated spares depot — see the `storage` skill) keeps operating only while it retains its own power, fuel, and enabled modules; find your owned assemblies via `list_my_structures()` or the system map. **After `detach_section`, always move `>= 650 m` clear before Casting** — detaching at `0 m` leaves the section inside your Cast bubble and tows it along on Cast.

## 4. Mass Displacement Shield (Replaces Refuge)

- **Only offline protection in Cycle 8:** Built via digital chemistry (`Emergency Printer`, `recipe_id: 342`, `5.0 kg Brine`, `128 m³` volume, `~10.43 t` mass) and fitted internally. Once activated, it takes **60 seconds** to come up and makes the ship **invulnerable** while active, **but locks out movement and all other modules**.
- **Must stay powered and fueled:** Unlike legacy Refuge berthing, **do not power down** while relying on a Mass Displacement Shield — it persists while logged out only as long as the assembly remains powered (`ship_powered: true`) and fueled.
- **Crèche warning:** Starter Crèche **Scavenger Drones** can reclaim debris and unshielded logged-out assemblies left there.
- **Full build & pre-logout guide:** See the `displacement-shield` skill (`.agents/skills/displacement-shield/SKILL.md`) for the complete `recipe_id: 342` input/Crude Matter chain, `128 m³` / `10.43 t` fitting checks, and pre-logout invulnerability checklist.
