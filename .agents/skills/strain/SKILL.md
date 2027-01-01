---
name: strain
description: Manage EVE Frontier Temporal / Gravimetric Strain (`temporal_drift` / Phase Creep) on the Shell. Use when `get_shell_status` shows `temporal_drift` armed or triggered, operating near black holes or active Rifts, building a preventive `Phase Cerement` Raiment, using a `Phase Reagent`, or curing Phase Creep trauma with `Homeostatic Inoculation`.
---

# Temporal / Gravimetric Strain (`temporal_drift` / Phase Creep)

## Mechanics & Causes

Extreme spacetime distortion forces the Rider Shell out of sync with the universal clock:
- **Sources of Strain:** Lingering near black holes (e.g. galaxy core / Trinary wells), operating around active **Rifts** / **Faults** (live-verified: Crude Rifts like `Rough Old Fissure` and `Rough Old Fault` project Strain out to **`>= 56.5–65 km+`**), prolonged warp tunnels, and long Stargate transits.
- **Progression:** `get_shell_status()` reports `effects[]` entry `key == "temporal_drift"`. Once outside safe comfort bands, `armed: true` appears and `grace` climbs toward `1.0` (observed **`~+0.033/s`**, only `~30 s` to `triggered` — **faster than a `~26 s` Cast-out**!). At `1.0` (`triggered: true`), the Shell accrues **Phase Creep** (*Temporalization*) injuries that drain `vitality` until cured or lethal.

## Alert Tiers & Remediation Playbook

1. **Acknowledge once handling:**
   ```bash
   python .agents/skills/pilot/scripts/alerts.py ack --character "<CHARACTER>" --hazard strain --ttl 180 --note "Clearing gravity well / Rift"
   ```
2. **Assess immediately:** Call `get_shell_status()` and `list_cargo()`. Check `temporal_drift` (`armed`, `grace`, `triggered`, `immune`) and `vitality`.
3. **Exit the distortion source (Primary Fix):**
   - Abort any plotted cast (`cast_abort()`) if it is suppressing movement.
   - Move away from active **Rifts** / black-hole gravity wells (Cast or `Leap` to a safe planet, moon, or Lagrange point). Log dangerous Rifts/orbitals via `intel.py`.
4. **Apply `Phase Reagent` (Tactical / Immobility Fix) & Crafting Chain:**
   - Locate `Phase Reagent` (`96035`) in `list_cargo()` and call `use_item(item_id)`.
   - Immediately halts active Strain buildup and grants **180 seconds** of immunity (`immune: true`).
   - Like `Thermal Salve`, works while moving or unpowered to buy escape time. Pop **proactively** at `grace >= 0.15` when operating in Rift/Fault zones, and always **reserve `>= 1×` strictly for Cast-out** (live-verified: a full `177× CM` `Young/Rough/Mid` `C-Lens 60X` harvest consumes `~4× Phase Reagent`).
   - **Crafting chain (Tier-2 `Printer`, `97517`):** `Depot Carrier (Phase grade)` (`r62`, `10 s`, `Organics` → `0.1008 kg Phase Carrier` `98207`) → **`Phase Reagent` (`r120`, `75 s`, `max_runs: 5`, `Phase Carrier` + `C-Salt` `83839`)**. Works even while `Displacement Shield` is active.
5. **Preventive Fit — `Phase Cerement` Raiment:**
   - For planned Rift / high-strain expeditions, build and fit a **`Phase Cerement`** wearable Raiment (**`recipe_id: 118` on Tier-2 `Printer` `97517`**, crafted from `Phase-Stable Wrap` refined from `Mummified Corpse` `r270`) via `fit_raiment(item_id)` to raise relativistic resistance.
   - **Trade-off warning:** Equipping a new Raiment **destroys** the currently worn Raiment (e.g., `Thermal Shroud`). Only swap to `Phase Cerement` when operating in cool or Rift-heavy environments where Strain outweighs Solar Heat; swap back to `Thermal Shroud` before returning to hot stars.
6. **Treat Existing Phase Creep Trauma:**
   - Escaping the Rift or popping `Phase Reagent` stops *new* Strain injuries, but accumulated trauma persists until cured with a **`Homeostatic Inoculation` (`95339`)** via `use_item(item_id)`.
   - **Full crafting chain (`Printer` `97517` / `Emergency Printer`):** `Scavenger Catalyst` (`r64`, `10 s`, `0.0184 kg` `Catalysis` metal + `0.0736 kg` `Inert Support` mineral → `0.0828 kg`) → `Homeostatic Inoculation` (`r122`, `30 s`, `0.0816 kg Scavenger Catalyst` + `0.6316 kg C-Salt`). Works while `Displacement Shield` is active.
7. **Release the alert once safe (`!armed && !triggered`):**
   ```bash
   python .agents/skills/pilot/scripts/alerts.py release --character "<CHARACTER>" --hazard strain
   ```
