---
name: combat
description: EVE Frontier beam combat tactics, threat profiles (Mycena, Armilla, Chrysalis), disposition and bailout guardrails, skill-shot Needle tracking, and Hull Repairer pulsing. Use when engaging or clearing hostile NPCs, deciding whether to fight or disengage, or swapping to a combat fit.
---

# EVE Frontier Combat

## Engagement & Bailout Guardrails

- **Imperative Defense Reflex (`scripts/defend.py`):** On Red/Black combat alerts, Ghost Reaper pauses the agent and runs `python .agents/skills/combat/scripts/defend.py --character "<CHARACTER>" --mode auto --max-seconds 20 --json` immediately to return fire at ~10 Hz (if armed and cool) or break lock/evade (if unarmed, overheated, or critical). Acknowledge active combat alerts via `python .agents/skills/pilot/scripts/alerts.py ack --character "<CHARACTER>" --hazard combat --ttl 180` while finishing the engagement, and `release` once clear.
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

- **Ammo Racks & Handling Rooms:** Four rack types store ammunition (**M-lens**, **C-lens**, **chemical ammo**, and **slug**). Linked **Handling Rooms** (up to `6` per assembly) feed turrets automatically (`get_room_ammo`, `set_room_ammo`, `load_turret_from_rack`, `clear_spent_charges`, `swap_worn_charges`). Without a working Handling Room, turrets are hand-loaded and only **one manual turret** can fire at a time.
- **Fire Control Unit & Targeting Computer:** Group compatible turrets into batteries (cannot mix projectile types), arm them (`ready_module`), and fire together. A linked **Targeting Computer** adds predicted impact point, track gate, and target walk-on; turrets hold fire beyond pitch limits. **Propellant Grain** in a chemical ammo rack boosts Stuttergun rate of fire by ~**20%** (quality-dependent).
- **Railgun:** **45 km** range, **600 kinetic damage per slug** (moving targets need lead). Feeds from a slug rack, heats with use, uses coolant, and crafts via digital chemistry (**50 slugs per job**).

## Threat Profiles & Tactics

| Contact | Profile | Tactic |
| --- | --- | --- |
| **Mycena** | Slow (`~55–57.5 m/s`), low HP; melts in 6–9 s of `Needle` fire (~35–45 GJ cap). Actively seek wrecks/salvage to **evolve** and retain their evolved state (stronger in deeper danger zones). Some Crèche **Frail Mycena** tolerate you until you linger too close. | Close and clear aggressively (`fly_to(..., distance=2000)`) while firing from ~24 km; stay `>= 45 km` away when unarmed and clear wrecks promptly so Mycena do not evolve. |
| **Armilla** | Fast (`~535–650 m/s`), `800 shield / 800 armor / 500 hull`, 13 km lock, 8 km weapons. | **Ranged kiting:** fly directly away (`go_around=false`) at full speed to cut closing velocity and zero transversal while firing `Needle` backward (~19–21.5 km). With 3× Capacitors (~335 GJ), kills in ~22 s with minimal/zero damage. If `hull_damage >= 550`, stop firing, trigger a clearance-checked `Leap` burst (`look_around(directions="all")`), and repair out of range. |
| **Chrysalis** | Stationary, `1,800 HP`, 35.5 km lock; inflicts Shell `Corruption` (`feralization`) at close range. | Engage from `14–19 km` and check `get_shell_status` afterward. |
| **Conservator Drones (`Ostler`, `Caird`, `Luthier`, `Wright`, `Collier`)** | Guard `Okryda Domination Cluster`, `Miner Wrecks`, `Ossuary Mill`, `Abandoned Foundry` `Cache` (`~8 km` lock/fire, `~30–44` hull dmg/hit), and select `Access Dock`s (`~45–55 m/s`; lock & fire at `~12–22 km`). Some `Conservator Drone Miner`s at peaceful docks remain passive unless provoked. | Maintain `>= 45 km` clearance when unarmed (`leap_to.py` aborts if `targeting_me == true`). To break active target lock, abort any active cast plot (`cast_abort()` if `set_throttle`/`set_flight_input` returns `commands_suppressed`/`suppressed`), align directly away (`angle_off_nose > 170°`, `go_around=false`), set `set_throttle(fraction=1.0)`, and engage `Leap` until `> 70 km` clear. |
| **Dormants & Crèche Scavengers** | **Dormants** show no brackets and do not scan until awakened. **Scavenger Drones** in the starter Crèche reclaim debris and assemblies left logged out there. | Watch proximity carefully near structures; never leave an unshielded starter assembly logged out in the Crèche. |

*(Cycle 8 NPC AI note: NPCs can strafe in manual flight, orbit nose-on toward targets, search after losing resolved signatures, and call patrol backup from resource-gathering sites.)*

## Skill-Shot Tracking & Module Rules

- **No `lock_target` needed:** `Needle` is a `skill_shot` beam (~25 km range). Track directly with exact 64-bit string `ball_id`s in Python (`get_direction(ball_id)` → `direction: [x, y, z]` → `aim_weapon` at ~10 Hz with ~0.3 s angular lead; throttle `get_vitals`/`list_ships`/`get_beam_state` to ~1 Hz).
- **Kill confirmation & cooldown:** `get_direction(ball_id)` returning `unknown_object` confirms destruction. On rapid target switches, `fire_weapon` can briefly return `game_error: cooldown` — retry on the next tick.
- **Capacitor floor (`>= 25%` / `~70 GJ`):** Pause `stop_weapon` if capacitor drops below ~70 GJ (resume ~110 GJ) so emergency `Leap` / `Cast` escape reserve is always available.
- **`Hull Repairer` rules:** Refuses with `ModuleIsBlocked` if docked/berthed — repair in open cool space. **Pulse one cycle at a time** (`activate_module` → immediate `deactivate_module`) and never run simultaneously with `Needle`.
- **`Hull Repairer` (`Section Repair Unit`, `recipe_id: 80`) crafting chain (`Emergency Printer`):** Requires `Fusion Head` (`30` ← `Propellant Grain` `71` ← `Oxidiser` `73` ← `1,125 kg Water` via `Pitch`/`Bitumen` + `Melt Containment`), `8× Heat Frame` (`31`), `Arc Shroud` (`32` ← `Magnet` `67` + `Conductor Winding` `66`), and `1,688× Structural Plate` (`69`).
- **Cleanup:** Always wrap combat loops in `try/finally` that calls `stop_weapon`, zeroes all 6 `set_flight_input` axes, and calls `stop()` (respecting its short `ThrottleGeneric` cooldown).
