---
name: docking
description: Dock with Cycle 8 assemblies, loose Sections, ships, and Access Docks/Supply Docks/Supply Stations, resolve blocked approaches or recessed clamps via port pinning, perform safe merges or dock-service transfers, and undock cleanly. Use before any docking or assembly-merge operation, when `dock` stalls or reports `blocked`/`not_a_port`, or when automating dock-and-refuel / dock-and-merge loops.
---

# EVE Frontier Cycle 8 Docking & Assembly Connection

In Cycle 8, `dock(ball_id, ship_port?, target_port?)` docks at any Creation (`Docking Clamp`, `Access Dock`, `Supply Dock`, `Supply Station`, `Section`, `Assembly`, or another ship) within **`250 m`**. Use the Loop 1 script `scripts/dock_assembly.py` so approach, `not_a_port` marker redirects, blocked-path detours, recessed-clamp port pinning, merge previews, and clean undocking run deterministically in one turn. (For Solo Spawn Supply Dock looting — `Displacement Shield` + `Anchor` — and extra-assembly merges, see the `solo-spawn` skill.)

## 1. Pre-Dock Checklist & Range Rules

Before initiating a dock:
- **Ship power & propulsion:** Verify `ship_powered == true` (`list_modules()`) and `max_speed > 0` (`get_ship_state()`). If `max_speed == 0`, `dock` fails with `cannot_move`.
- **View & clean flight state:** Ensure `open_view(view="inflight")`, zero all 6 `set_flight_input` axes, and clear any active `cast_plot` (`cast_abort()`) or engaged `Leap` (`deactivate_module`).
- **Grid safety:** Confirm zero hostiles (`list_ships()` has no `attacking_me` / `targeting_me`) and safe thermal state (`get_temperature()`).
- **Exact 64-bit IDs:** Always pass `ball_id`, `port_ball_id`, `section_id`, and `connector_id` as **exact decimal strings** (never floats).
- **Dock & merge ranges:**
  - `list_dock_ports(ball_id)` and `dock(ball_id)` require **`<= 250 m`**.
  - Assembly merges should approach to **`<= 50 m`** first so section ports align cleanly. When **both** assemblies carry `Docking Clamp`s, `--lane dock --merge` binds clamp-to-clamp and fails with `CreationError_MergeNotSectionPorts: "Docking Modules do not merge."` — use `--lane connect --merge` whenever `lanes["connect"]` is present, falling back to `--lane dock` only when `lanes["connect"]` returns `no_ready_ports`.
  - Inside `Creche 01`, use `--no-go-around` on clear straight approaches if `go_around` stalls on surrounding mesh.

## 2. Docking Lanes & Port Selection (`list_dock_ports`)

Within `250 m`, `list_dock_ports(ball_id)` groups ports by **lane**:

| Lane | What It Connects | Typical Use |
|---|---|---|
| `dock` | Your ship's `Docking Clamp` ↔ target berth, or `dock_assembly.py`'s normalized port map | `Access Dock`, `Supply Dock` (`kind: "quay"`), `Supply Station`, parked depot transfer, and Cycle 8 loose `Assembly` merges |
| `quay` | Quay-side berths (`list_dock_ports` `kind: "quay"`) | `Supply Dock` (`dock_assembly.py` exposes `Supply Dock` under `--lane dock` or `--lane quay`) and Crèche `Fueling Dock` (`97524`, requires `--lane quay`; refueling only, `list_dock_hold()` returns `no_hold`) |
| `connect` | Section-to-Section structural ports (`list_dock_ports` `kind: "connect"`) | Merging Crèche companion `Assembly` (`Exclave Mobility Extension 01`), loose `Section`s, or **two clamped assemblies** (use `--lane connect --merge` whenever `lanes["connect"]` exists; `--lane dock --merge` fails clamp-to-clamp with `CreationError_MergeNotSectionPorts`); fall back to `--lane dock` only if `--lane connect` returns `no_ready_ports` |

Each port reports `[section_id, connector_id]`, `mark` (`ready`, `offline`, or `blocked`), `facing` (`x+`, `x-`, `y+`, `y-`, `up`, `down`), and local coordinates.
- If `mark == "offline"` on your ship's `Docking Clamp`, online it with `set_module_online(module_id, online=true)` before docking.
- If auto-dock (`dock(ball_id)` with no port args) hangs a few metres off (common with recessed clamps), pin an explicit ready pair with `ship_port` and `target_port`.

## 3. Loop 1 Script (`scripts/dock_assembly.py`)

```bash
# 1. Approach and dock automatically (falls back to pinned ready pairs if stalled/blocked)
python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --ball-id "<BALL_ID>"

# 2. Approach within 250 m and inspect all lanes/ports without docking
python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --ball-id "<BALL_ID>" --inspect-ports

# 3. Approach <= 50 m, pin the dock lane, check get_merge_preview(), and merge safely
python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --ball-id "<BALL_ID>" --lane dock --merge

# 4. Dock at an Access Dock / Supply Dock / Supply Station, refuel, and take all items from dock hold
python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --ball-id "<BALL_ID>" --lane dock --refuel --take-all

# 5. Pin explicit [section_id, connector_id] ports (recessed clamp workaround)
python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --ball-id "<BALL_ID>" --ship-port "<SEC>:<CONN>" --target-port "<SEC>:<CONN>"

# 6. Undock cleanly and restore inflight view + zeroed manual inputs (standalone action — do not combine with --refuel/--take-all)
python .agents/skills/docking/scripts/dock_assembly.py --character "<CHARACTER>" --undock
```

> [!NOTE]
> `--undock` is a standalone mode: combining `--undock` with `--refuel` or `--take-all` skips docking and returns `already_undocked`. Run `--undock` as its own follow-up call after inspecting/looting the dock hold. Also, do **not** chain `--merge-preview` then `--merge`: `--merge-preview` docks and stays docked, so running `--merge` afterward fails with `already_docked_elsewhere`. Run `--inspect-ports` → `--merge` directly (`--merge` checks `get_merge_preview()` internally), or call `merge_section()` directly if already docked.

### Handling JSON `status` Results

| `status` | Exit Code | Meaning & Next Action |
|---|---|---|
| `docked` / `already_docked` | `0` | Docked cleanly (with optional `services`, `refuel_result`, `take_result`, or `merge_preview`). |
| `merged` | `0` | `get_merge_preview()` passed and `merge_section()` completed (`shed_section_ids` empty or `--allow-shed` set). |
| `ports_listed` | `0` | `--inspect-ports` returned normalized `lanes`, `candidate_pairs`, and `offline_ports`. |
| `undocked` / `already_undocked` | `0` | Ship is clear of the port with `inflight` view restored and inputs zeroed. |
| `cannot_move` / `port_offline` / `no_ready_ports` / `NotDockable` / `NoShipPorts` / `NoPortFits` | `2` | Pre-flight or capability blocker: power/fuel ship, online `Docking Clamp`, or pick a dockable target/lane. |
| `eta_exceeded` | `2` | Sublight ETA `> 600 s` (`transit` skill): Cast/Leap closer first or pass `--force-long` only if warranted. |
| `already_docked_elsewhere` | `2` | Ship is currently docked to another `ball_id`; pass `--undock-first` or run `--undock`. |
| `merge_refused` / `merge_would_shed_sections` | `2` | `get_merge_preview()` rejected merge or flagged `shed_section_ids`; verify connectors/exterior limit or pass `--allow-shed`. |
| `blocked` / `approach_blocked` / `stalled` / `dock_stalled` | `1` | Path obstruction or recessed clamp stall persisted past retries; inspect `look_around(directions="six")`, reposition manually, or pass explicit `--ship-port` / `--target-port`. |
| `dock_revoked` | `1` | Server revoked the dock before settling; re-run `dock_assembly.py`. |
| `hostile_abort` / `overheated` / `no_ship` | `1` | Tactical/survival interrupt (`combat`, `heat`, or `respawn` skill). |

## 4. Failure Modes & Recovery Playbook

- **`not_a_port` (objective marker redirect):** Objective markers (such as `Docking Point`) and station shells (`Supply Station`) are not dockable Creations; the game returns `port_ball_id` in the error payload. `dock_assembly.py` redirects automatically to `port_ball_id`, approaches if `> 240 m`, and continues.
- **Mesh-touch stall (`distance == 0.0` / `short_of_gap: "touching the dock's structure"`):** When flush against a dock, `Abandoned Wreck`, or `Supply Station` (`~4,053.5 m` bounding sphere) collision mesh, `fly_to(..., go_around=True)` can stall in place (`0 m` progress). Back clear straight outward (`~2.5 km` along `+u_dock` after `Supply Dock` `--undock`, or `~500 m` clear of `Abandoned Wreck` after `Access Dock` `--undock`, using `--no-go-around` + `stop()`) before calling `leap_to.py` or `go_around=True`. If a `Supply Dock` remains occluded on the opposite face after arriving at `Supply Station` from the `Slingshot` side, orbit `+1,400 m` in `+Y` to reveal it.
- **Forward `y+` nose section obstructing `quay` clamp (`Supply Dock`):** Merging an extra `Assembly` onto root connector `1` (`y+` forward) pushes the nose past `Docking Clamp` (`y+`) and bounces off quay platforms (`gap ≈ 10.7 m` magnet release). Either loot `Supply Dock` **before** merging forward `y+`, prefer pinning extra sections onto lateral connector **`x-` (`:6`)** (avoiding `x+` on starter hulls so the starboard `x+` `Cutting Laser` stays clear), or `detach_section` the empty nose section first.
- **`blocked` straight-line approach:** `dock` flies straight to the port and aborts as `blocked` if structure geometry intervenes. Cancel (`cancel_docking()`), clear the obstacle via `fly_to(ball_id, distance=60, go_around=True)` (or short lateral strafe inside `Creche 01`), and retry.
- **Recessed Docking Clamp stall (`gap` / `tilt` stops closing):** After magnet capture (`approach.ended == true`), `approach.gap`/`approach.tilt_degrees` freeze — read top-level `gap`, `tilt_degrees`, and `magnet` in `get_dock_status()`. If stalled, call `cancel_docking()` (note: if `MagnetCaptured` refuses cancel, wait up to `10 s` for seating or `undock()`), then re-run `dock` with an alternate ready `(ship_port, target_port)` pair from `list_dock_ports`.
- **`not_settled` / `dock_revoked` on `refuel_at_dock`:** Wait `~2 s` and retry once on `not_settled`; if `dock_revoked`, re-dock before refueling.

## 5. Post-Dock & Undock Guardrails

- **Do not open full-screen views while docked:** `open_view` / `press_key` on full-screen UI views can unexpectedly trigger `undocked: true`.
- **Never pulse `Hull Repairer` while docked:** `Hull Repairer` / `Section Repair Unit` fails with `ModuleIsBlocked` while docked/berthed — undock into cool open space first.
- **Zero-arg dock service calls:** Once docked, call `get_dock_services()` and `list_dock_hold()` with **zero arguments** (no `ball_id`), and `take_from_dock(item_id=0)` to loot all.
- **Always preview merges:** Always run `get_merge_preview(ball_id)` before `merge_section(ball_id)` and confirm `mergeable == true`, acceptable `exterior_modules` vs. `limit`, and expected `shed_section_ids`.
- **Always restore flight control after `undock`:** `undock()` takes a few seconds to lift off and often leaves `get_view()` in `free_cursor` — wait until `get_dock_status().docked == false`, call `open_view(view="inflight")`, and zero `set_flight_input`.
