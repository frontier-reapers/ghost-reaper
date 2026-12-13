---
name: corruption
description: Handle EVE Frontier Shell Corruption (`feralization`) alerts caused by `Chrysalis` proximity or carrying `Contaminated Neuron`s. Use when `get_shell_status` shows `feralization` armed/triggered, looting bio-hazards, or recovering an intact ship after a Corruption Shell death.
---

# Shell Corruption (`feralization`)

## Mechanics & Causes

- **Sources of Corruption:** Lingering within close range of a **`Chrysalis`** (`< 14 km`) or carrying **`Contaminated Neuron`s** in cargo.
- **Silent Danger:** `feralization` can arm and kill your Shell even when `0` hostile NPCs are attacking your ship.
- **Observation:** `get_shell_status()` reports `effects[]` entry `key == "feralization"` (`armed`, `grace`, `triggered`, `immune`) alongside `vitality` (`shell_points` vs `shell_points_cap`).

## Alert Tiers & Remediation Playbook

1. **Acknowledge while remediating:**
   ```bash
   python .agents/skills/pilot/scripts/alerts.py ack --character "<CHARACTER>" --hazard corruption --ttl 180 --note "Clearing Corruption source"
   ```
2. **Inspect cargo & grid immediately:**
   - Check `list_cargo()` for `Contaminated Neuron`s (or other feral bio-items). **Stow them in a storage structure** or **`jettison(item_ids=[...])`** immediately if exposed in space.
   - Check `list_ships()` for a nearby **`Chrysalis`** — back off to **`14–19 km`** (engage from range if armed, or break away).
3. **Medical treatment:**
   - Check `list_cargo()` for **`Psyche Inoculation`** or **`Homeostatic Inoculation`** (`recipe_id: 122`) and apply via `use_item(item_id)` to clear Corruption trauma and restore Shell vitality.
4. **If Shell Expires from Corruption (Intact-Ship Recovery):**
   - Unlike combat destruction, a Corruption Shell death **leaves your ship alive and intact in space** (see `.agents/skills/respawn/SKILL.md`).
   - Run `get_respawn_state()` → `sever_connection()` → `respawn_at(...)`, Cast back to the saved grid coordinates, and call `board_ship` before hostiles or scavengers claim the hull.
5. **Release the alert once clear (`!armed && !triggered`):**
   ```bash
   python .agents/skills/pilot/scripts/alerts.py release --character "<CHARACTER>" --hazard corruption
   ```
