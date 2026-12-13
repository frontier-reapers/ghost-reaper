---
name: strain
description: Manage EVE Frontier Temporal / Gravimetric Strain (`temporal_drift` / Phase Creep) on the Shell. Use when `get_shell_status` shows `temporal_drift` armed or triggered, operating near black holes or active Rifts, building a preventive `Phase Cerement` Raiment, using a `Phase Reagent`, or curing Phase Creep trauma with `Homeostatic Inoculation`.
---

# Temporal / Gravimetric Strain (`temporal_drift` / Phase Creep)

## Mechanics & Causes

Extreme spacetime distortion forces the Rider Shell out of sync with the universal clock:
- **Sources of Strain:** Lingering near black holes (e.g. galaxy core / Trinary wells), operating around active **Rifts**, prolonged warp tunnels, and long Stargate transits.
- **Progression:** `get_shell_status()` reports `effects[]` entry `key == "temporal_drift"`. Once outside safe comfort bands, `armed: true` appears and `grace` climbs toward `1.0`. At `1.0` (`triggered: true`), the Shell accrues **Phase Creep** (*Temporalization*) injuries that drain `vitality` until cured or lethal.

## Alert Tiers & Remediation Playbook

1. **Acknowledge once handling:**
   ```bash
   python .agents/skills/pilot/scripts/alerts.py ack --character "<CHARACTER>" --hazard strain --ttl 180 --note "Clearing gravity well / Rift"
   ```
2. **Assess immediately:** Call `get_shell_status()` and `list_cargo()`. Check `temporal_drift` (`armed`, `grace`, `triggered`, `immune`) and `vitality`.
3. **Exit the distortion source (Primary Fix):**
   - Abort any plotted cast (`cast_abort()`) if it is suppressing movement.
   - Move away from active **Rifts** / black-hole gravity wells (Cast or `Leap` to a safe planet, moon, or Lagrange point). Log dangerous Rifts/orbitals via `intel.py`.
4. **Apply `Phase Reagent` (Tactical / Immobility Fix):**
   - Locate `Phase Reagent` in `list_cargo()` and call `use_item(item_id)`.
   - Immediately halts active Strain buildup and grants **180 seconds** of immunity (`immune: true`).
   - Like `Thermal Salve`, works while moving or unpowered to buy escape time.
5. **Preventive Fit — `Phase Cerement` Raiment:**
   - For planned Rift / high-strain expeditions, build and fit a **`Phase Cerement`** wearable Raiment (`Emergency Printer` / `Mini Printer`: `1× Mummified Clone`, `4× Chitinous Organics`, `4× Kerogen Tar`) via `fit_raiment(item_id)` to raise relativistic resistance.
   - **Trade-off warning:** Equipping a new Raiment **destroys** the currently worn Raiment (e.g., `Thermal Shroud`). Only swap to `Phase Cerement` when operating in cool or Rift-heavy environments where Strain outweighs Solar Heat; swap back to `Thermal Shroud` before returning to hot stars.
6. **Treat Existing Phase Creep Trauma:**
   - Escaping the Rift or popping `Phase Reagent` stops *new* Strain injuries, but accumulated trauma persists until cured with a **`Homeostatic Inoculation`** (`recipe_id: 122`, `0.6316 kg C-Salt` + `Scavenger Catalyst`) via `use_item(item_id)`.
7. **Release the alert once safe (`!armed && !triggered`):**
   ```bash
   python .agents/skills/pilot/scripts/alerts.py release --character "<CHARACTER>" --hazard strain
   ```
