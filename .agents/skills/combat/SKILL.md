---
name: combat
description: EVE Frontier beam combat tactics, threat profiles (Mycena, Armilla, Chrysalis), disposition and bailout guardrails, skill-shot Needle tracking, and Hull Repairer pulsing. Use when engaging or clearing hostile NPCs, deciding whether to fight or disengage, or swapping to a combat fit.
---

# EVE Frontier Combat

## Engagement & Bailout Guardrails

- **Imperative Defense Reflex (`scripts/defend.py`):** On Red/Black combat alerts, Ghost Reaper pauses the agent and runs `python .agents/skills/combat/scripts/defend.py --character "<CHARACTER>" --mode auto --max-seconds 20 --json` immediately to return fire at ~10 Hz (if armed and cool) or break lock/evade (if unarmed, overheated, or critical). Acknowledge active combat alerts via `python .agents/skills/pilot/scripts/alerts.py ack --character "<CHARACTER>" --hazard combat --ttl 180` while finishing the engagement, and `release` once clear.
- **In-Loop `Leap`-First Escape Reflex (`0 s` Charge):** Never hand hostile detection across an LLM turn (`~6 s+` lost), pause for housekeeping (`list_ships`/offlining modules), or sit stationary charging a `~15–48 s` Cast under fire (live-verified: `4× Feral Drones` — `2× Luthier`, `1× Ostler`, `1× Wright` at `105–1,769 m` — dealt **`988 HP` in `48 s`** during a stationary Cast attempt). On the **first tick** any hostile/unknown player appears or `hull_damage` ticks up, the Loop 1 script itself must immediately call `cast_abort()` (if plotting), stop mining/weapons, engage **`Leap` (`~2,000 m/s`, `0 s` charge)** + `set_throttle(fraction=1.0)` away from the grid, break range `> 50–100 km`, and **only then** Cast out or pulse `SRU`.
- **Unarmed or Overheated Under Fire:** If no online combat weapon is fitted/powered (excluding `Cutting Laser`) or the ship is overheated (`internal >= overheat_at`), **flee/Leap clear first**, cool down or re-arm from your spares cache (`storage` skill), and return to clear the grid.
- **Fight when disposition supports it:** With an online combat weapon (`Needle` or equivalent) + `Hull Repairer`, `fuel > 200`, cool grid (`external < 250 K`), and healthy margins (`hull_damage < 450` and `capacitor >= 65%` for a lone `Armilla`; `hull_damage < 600` and `capacitor >= 45%` for `Mycena`), clear aggressors on-site instead of retreating (split/kite large packs to isolate targets).
- **Bail out immediately** on any of: `hull_damage >= 600–750` (of `2,100` HP), `fuel <= 150` (`fuel` skill — transition to emergency refueling), hot zone (`> 250 K`), `2+` simultaneous `Armilla`s in a starter hull, or unarmed/uncharged fit.
- **Stow valuables first:** Deposit high-value components (`Heat Frame`, `Building Foam`, `Control Board`, spare modules) in a docked storage assembly or spares depot before engaging hostiles (see the `storage` skill).
- **Never loot mid-fight:** Clear the grid to `0` hostiles first, then switch to the `looting` skill.

## Pre-Combat Fitting & Launch (Cycle 8)

1. **Power on & online modules:** Call `set_ship_power(on=true)` and `set_module_online` starting with `Fuel Bay`s, generator(s), `Capacitor`s, `Command Pod`, `Propulsion Engine`, `Handling Room` / `Fire Control Unit` / weapon modules, `Hull Repairer`, `Leap`, `Cast Vector Controller` + `Cast Torch`es, and `Gravity Sensor`. Wait until `capacitor >= 75%`.
2. **Swapping `Cutting Laser` → `Needle`:** `unload_charge` (recover lens) → `uninstall_module` → `list_exterior_spots` (respecting the **15 exterior module** limit) → `install_exterior_module(item_id, section_id, x, y, level, facing, quarter_turns)` → `list_charges` → `load_charge`.
3. **Post-undock & escape vector:** Call `open_view(view="inflight")` immediately after `undock` so `free_cursor` does not suppress flight input, and keep a pre-verified cool escape target ready (`cast_plot` / `Leap` to a cool Lagrange point or `Access Dock`; never a Sun). Use **Mass Displacement Shield** (`60 s` activation; requires ship power and fuel to persist) when holding position rather than Refuge berthing.

## Turret Batteries, Ammo Racks & Railgun (Cycle 8)

- **Ammo Racks & Handling Rooms:** Four rack types store ammunition (**M-lens**, **C-lens**, **chemical ammo**, and **slug**). Linked **Handling Rooms** (up to `6` per assembly; **`max_links: 2` turrets per `Handling Room`**, so `6× Stuttergun` requires `3× Handling Room`) feed turrets automatically (`get_room_ammo`, `set_room_ammo`, `load_turret_from_rack`, `clear_spent_charges`, `swap_worn_charges`). Once linked to a rack, `load_charge` targeting the turret fails with **`CreationError_ChargeFedByRack`** — target the linked rack `module_id` instead (loading **`Coolant` (`99200`)** into an `M-Lens Rack` feeds `Handling Room` for sustained `heat = 0.00` firing). Without a working Handling Room, turrets are hand-loaded and only **one manual turret** can fire at a time. **Ammo rack compatibility:** `Slug Rack` + `Railgun` ONLY accepts **`Railgun Slug` (`98687`)** (rejects `Slug Round` `82128`); `Chemical Ammo Rack` + `Stuttergun` accepts **both `Pyro Round` (`82126`) and `Slug Round` (`82128`)** (plus `Sanguine`/`Stalker`/`Tainted Slug Round`; holds `60` rounds across `6/6` slots).
- **Fire Control Unit & Targeting Computer:** Group compatible turrets into batteries (**one `Fire Control Unit` (`99061`, `r306`) cannot mix turret classes** — linking a `Chemical Ammo Rack` `Handling Room` to an `FCU` already linked to `Railgun` forces all `Stuttergun`s into **`not_linkable (role: hidden)`**; assign a dedicated `FCU` per turret class), arm them (`ready_module`), and fire together. A linked **Targeting Computer** adds predicted impact point, track gate, and target walk-on; turrets hold fire beyond pitch limits. **Propellant Grain** in a chemical ammo rack boosts Stuttergun rate of fire by ~**20%** (quality-dependent).
- **Railgun:** **45 km** range, **600 kinetic damage per slug** (moving targets need lead). Feeds from a slug rack, heats with use, uses coolant, and crafts via digital chemistry (**50 slugs per job**).
- **`EM Scrambler` (`95763`, `r83`):** **Self-EM signature suppression** (masks the ship's own EM signature to reduce detectability/tracking — **NOT** warp tackle). Its **`Still Knot` (`r128`)** input requires `1,077.7 kg C-Salt` + salvage-only **`1× Feral Echo`** (no `Matter Processor` recipe). Countered by stacking **`Gravity Sensor` (`95718`)** for stronger active detection.
- **`Structural Brace` (`95759`, `r149`):** Interior raw hull HP buffer (`+8×` braces ≈ **`+3,000 HP`**, `~375 HP`/brace).
- **Live `Stuttergun` PvP TTK benchmark:** `~381–383 dmg/hit`, `6` hits in **`3.45 s`** (`2,100 HP`) — unbraced miners cannot out-cast once locked/shot; abort on player arrival/closing.

## Cycle 8 PvP Combat Ship Archetype (`35 km` C-Fuel Kiter)

> [!IMPORTANT]
> Because the **`15` exterior module cap is fixed** while **interior volume scales with section count**, competitive Cycle 8 PvP ships are **`30–31` section, `~5,000–5,140 t`, `~192–193` module bricks** — never expect a lean `2–3` section ship (`~2,100 HP`) to survive a `6× Stuttergun` volley. Keep **Exploration/Scouting** hulls strictly separate from shipyard **PvP Combat** hulls.

Two active meta variants share a 93% identical core (`179` identical modules, `15/15` externals):

- **Shared Core Loadout:**
  - **Weapons & Fire Control:** `6× Stuttergun` (`95753`, `35 km` range — returns `0` exterior spots on `Root 04` and `Utility 01v11`; requires **`Exclave Utility Section 01v10` `r331`** or **`01v07` `r328`**), `2× Fire Control Unit` (`99061`)
  - **Propulsion & Handling:** `1× Propulsion Engine R10` (`95320` — `r90` requires **`10× Catalytic Dust`**, not craftable on `Printer`, plus `53.5 t Olivine`), `4–5× Leap` (`95319`), `5× Leap Twin Booster` (`98873`), `3–4× Handling Room` (`95303`)
  - **Fuel & Capacitor:** `5× Fuel Bay` on **`C-Fuel`** (`98666`), `33–38× Capacitor` (`95325`)
  - **Defense & Hull:** `104–112× Structural Brace` (`95759`), `6× SRU` (`95316`), `1× Displacement Shield` (`99034`)
  - **Logistics & Casting:** `3× Cargo Hold` (`98308`) + `Hatch` (`98838`), `2× Cast Torch` (`99221`), **`0× Quench`** (`~5,000 t` thermal mass + `Handling Room` Coolant absorb heat), full command & sensor suite.
- **Variant A — Signature Suppression & Hull Buffer (`30` sections | `193` modules | `~5,002 t` | `2× C-Reactor`, `~101 MW`):**
  - Deltas vs. Variant B: **`+3× EM Scrambler` (`95763`)** (self-EM stealth), **`+8× Structural Brace` (`112` total, `+3,000 HP`)**, **`+1× Targeting Computer` (`99420`, `2` total)**.
  - Trade-off: lower power headroom, capacitor depth, and mobility in exchange for lower mass, higher raw HP, and signature suppression.
- **Variant B — Power, Mobility & Active Detection (`31` sections | `192` modules | `~5,138 t` | `3× C-Reactor`, `~140 MW`):**
  - Deltas vs. Variant A: **`+1× C-Reactor` (`3` total, `+39 MW`)**, **`+5× Capacitor` (`38` total)**, **`+1× Leap` (`5` total)**, **`+1× Handling Room` (`4` total)**, **`+3× Gravity Sensor` (`4` total)**, **`+1× Emergency Printer` (`95302`)**.
  - Secondary config: twin 31-section hull swapping `1× Stuttergun` → `1× Cutting Laser` (`95317`).
  - Trade-off: slightly higher mass and lower raw HP/stealth for sustained capacitor/power output, mobility, and active detection.

## Threat Profiles & Tactics

| Contact | Profile | Tactic |
| --- | --- | --- |
| **Mycena** | Slow (`~55–57.5 m/s`), low HP; melts in 6–9 s of `Needle` fire (~35–45 GJ cap). Actively seek wrecks/salvage to **evolve** and retain their evolved state (stronger in deeper danger zones). Some Crèche **Frail Mycena** tolerate you until you linger too close. | Close and clear aggressively (`fly_to(..., distance=2000)`) while firing from ~24 km; stay `>= 45 km` away when unarmed and clear wrecks promptly so Mycena do not evolve. |
| **Armilla** | Fast (`~535–650 m/s`), `800 shield / 800 armor / 500 hull`, 13 km lock, 8 km weapons. | **Ranged kiting:** fly directly away (`go_around=false`) at full speed to cut closing velocity and zero transversal while firing `Needle` backward (~19–21.5 km). With 3× Capacitors (~335 GJ), kills in ~22 s with minimal/zero damage. If `hull_damage >= 550`, stop firing, trigger a clearance-checked `Leap` burst (`look_around(directions="all")`), and repair out of range. |
| **Chrysalis** | Stationary, `1,800 HP`, 35.5 km lock; inflicts Shell `Corruption` (`feralization`) at close range. | Engage from `14–19 km` and check `get_shell_status` afterward. |
| **Conservator Drones (`Ostler`, `Caird`, `Luthier`, `Wright`, `Collier`)** | Guard `Okryda Domination Cluster`, `Miner Wrecks`, `Ossuary Mill`, `Abandoned Foundry` `Cache` (`~8 km` lock/fire, `~30–44` hull dmg/hit), and select `Access Dock`s (`~45–55 m/s`; lock & fire at `~12–22 km`). Dynamic `4× Feral Drone` patrols (`Luthier`, `Ostler`, `Wright`) can also spawn directly on top of miners (`105–1,769 m`) after `~2–3 min` in high-value metal grids. Some `Conservator Drone Miner`s at peaceful docks remain passive unless provoked. | Maintain `>= 45 km` clearance when unarmed (`leap_to.py` aborts if `targeting_me == true`). Execute **`Leap` immediately** rather than charging a stationary Cast under fire: abort any active cast plot (`cast_abort()` if `set_throttle`/`set_flight_input` returns `commands_suppressed`/`suppressed`), align directly away (`angle_off_nose > 170°`, `go_around=false`), set `set_throttle(fraction=1.0)`, and engage `Leap` (`~2,000 m/s`, `0 s` charge) until `> 50–100 km` clear before Casting out or pulsing `SRU`. |
| **Dormants & Crèche Scavengers** | **Dormants** show no brackets and do not scan until awakened. **Scavenger Drones** in the starter Crèche reclaim debris and assemblies left logged out there. | Watch proximity carefully near structures; never leave an unshielded starter assembly logged out in the Crèche. |

*(Cycle 8 NPC AI note: NPCs can strafe in manual flight, orbit nose-on toward targets, search after losing resolved signatures, and call patrol backup from resource-gathering sites.)*

## Skill-Shot Tracking & Module Rules

- **No `lock_target` needed & skill-shot detection gap:** `Needle`, `Stuttergun`, and `Railgun` are skill-shot weapons that set **no target lock** and do not fire `attacked_by`/`locked_by` events — incoming hits appear in `game_message` (`kind="combat"`, `"from ... - Hits"`), and shooters appear in `list_ships()` as piloted non-friendly ships (`npc == false`, `owner_id == 0`, `pilot_name != null`, `speed == null`). Ghost Reaper's alert engine now watches both `game_message` combat hits and creeping/close unknown player ships (`< 250 km` Yellow `Player Contact Warning`; `< 60 km` or `< 150 km` closing Red `Player Closing In`, capped at Yellow while `Displacement Shield` is active). Track `Needle` directly with exact 64-bit string `ball_id`s in Python (`get_direction(ball_id)` → `direction: [x, y, z]` → `aim_weapon` at ~10 Hz with ~0.3 s angular lead; throttle `get_vitals`/`list_ships`/`get_beam_state` to ~1 Hz).
- **Kill confirmation & cooldown:** `get_direction(ball_id)` returning `unknown_object` confirms destruction. On rapid target switches, `fire_weapon` can briefly return `game_error: cooldown` — retry on the next tick.
- **Capacitor floor (`>= 25%` / `~70 GJ`):** Pause `stop_weapon` if capacitor drops below ~70 GJ (resume ~110 GJ) so emergency `Leap` / `Cast` escape reserve is always available.
- **`Hull Repairer` rules:** Refuses with `ModuleIsBlocked` if docked/berthed — repair in open cool space. **Pulse one cycle at a time** (`activate_module` → immediate `deactivate_module`) and never run simultaneously with `Needle`.
- **`Hull Repairer` (`Section Repair Unit`, `recipe_id: 80`) crafting chain (`Emergency Printer`):** Requires `Fusion Head` (`30` ← `Propellant Grain` `71` ← `Oxidiser` `73` ← `1,125 kg Water` via `Pitch`/`Bitumen` + `Melt Containment`), `8× Heat Frame` (`31`), `Arc Shroud` (`32` ← `Magnet` `67` + `Conductor Winding` `66`), and `1,688× Structural Plate` (`69`).
- **Cleanup:** Always wrap combat loops in `try/finally` that calls `stop_weapon`, zeroes all 6 `set_flight_input` axes, and calls `stop()` (respecting its short `ThrottleGeneric` cooldown).
