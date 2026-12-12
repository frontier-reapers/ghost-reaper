---
name: objectives
description: Read, prioritize, and update scoped fleet-wide and character-specific objectives stored in Ghost Reaper's shared SQLite database (`data/memory.db`), and coordinate them with EVE Frontier's in-game objectives. Use before starting autonomous loops, when following active objectives, or when recording objective progress/completion.
---

# Scoped Fleet & Character Objectives

Ghost Reaper stores operator-assigned objectives in `data/memory.db` (`objectives` table), each scoped either to the entire **fleet** (`scope="fleet"`) or to an **individual character** (`scope="character"`, `character_name="<CHARACTER>"`).

## 1. Read Both Fleet & Character Objectives First

Before choosing work or starting an autonomous loop for `<CHARACTER>`, query `data/memory.db` so both character-specific and fleet-wide directives are loaded:

```bash
# List open (active + in_progress) objectives for <CHARACTER> AND all open fleet-wide objectives
python3 .agents/skills/objectives/scripts/objectives.py list --character "<CHARACTER>"

# JSON output (for scripts or structured inspection)
python3 .agents/skills/objectives/scripts/objectives.py list --character "<CHARACTER>" --json

# Fleet-wide objectives only
python3 .agents/skills/objectives/scripts/objectives.py list --scope fleet
```

*(If the dashboard is running at `http://127.0.0.1:8787`, the same data is also exposed at `GET /api/objectives?character=<CHARACTER>&include_fleet=1&status=open`.)*

## 2. Priority & Precedence Rules

`objectives.py list` returns results pre-sorted by actionability and priority:

1. **Status**: `in_progress` before `active` (`paused` and `completed` are excluded by default `--status open`).
2. **Priority**: `critical` → `high` → `normal` → `low`.
3. **Scope tie-breaker**: At equal status and priority, **`character`-scoped objectives take precedence over `fleet`-wide objectives**.
4. **In-game fallback**: If no open database objectives apply to `<CHARACTER>` (or after completing them), read active in-game objectives via `list_objectives`, HUD waypoints via `list_markers`, and UI hints via `get_guidance`.

## 3. Update Progress & Completion in SQLite

Keep the dashboard **OBJECTIVES** tab accurate as you execute:

```bash
# Claim / mark an objective in progress with brief status notes
python3 .agents/skills/objectives/scripts/objectives.py update --id <ID> --status in_progress --notes "Working in SYS|001"

# Mark completed when acceptance criteria are met
python3 .agents/skills/objectives/scripts/objectives.py update --id <ID> --status completed --notes "Deposited 50 Bitumen in Field Storage"

# Pause if blocked (explain blocker in --notes so the operator sees it)
python3 .agents/skills/objectives/scripts/objectives.py update --id <ID> --status paused --notes "Blocked: missing Cutting Laser lens"
```

- **Shared fleet objectives**: Before starting an `active` fleet objective, check its `notes` and `status` so two characters do not duplicate the same single-shot task unless parallel work is intended; set `status=in_progress` and record your character name in `notes` when claiming it.
