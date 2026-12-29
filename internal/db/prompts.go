package db

import (
	"database/sql"
	"errors"
	"strings"
)

const promptsSchemaSQL = `
CREATE TABLE IF NOT EXISTS agent_prompts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    prompt TEXT NOT NULL,
    default_runner TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
`

type AgentPromptInput struct {
	Name          string
	Description   string
	Prompt        string
	DefaultRunner string
}

type starterPrompt struct {
	name          string
	description   string
	prompt        string
	defaultRunner string
}

var starterPrompts = []starterPrompt{
	{
		name:          "Fleet Status & Intel Audit",
		description:   "Autonomous read-only audit of connected characters, open objectives, shared memories, and current system intel (states upfront limits without deferring to the operator).",
		prompt:        "Perform a complete, autonomous read-only status audit without asking the operator to run commands or answer questions. Inspect connected EVE Frontier characters via Ghost Protocol / ARMY OF ONE, list open fleet and character objectives in data/memory.db (`python .agents/skills/objectives/scripts/objectives.py list`), and review recent entries in Ghost Reaper shared memory (`python .agents/skills/pilot/scripts/memory.py list --limit 25`). If any client, CLI, MCP server, or database source is unreachable, unpaired, or missing a required scope, state that upfront as a known limitation in the report and continue auditing everything else that is reachable. Summarize current locations, ship vitals, section load/fuel/thermal state, active objectives, known blockers/hard limits, and immediate hazards or missing intel.",
		defaultRunner: "",
	},
	{
		name:          "Continue Active Objectives",
		description:   "24/7 autonomous loop advancing scoped fleet/character objectives from data/memory.db and in-game objectives for {{character}} with zero operator deferrals.",
		prompt: `Operate continuously 24/7 as {{character}} following all AGENTS.md guardrails and the objectives, fuel, storage, and self-destruct skills.

24/7 Continuous Autonomy (zero deferrals):
- Never end the turn with a "Next steps:" list, progress handoff, operator question, or mid-mission idle state.
- When any action is async/pending (e.g., install_module, industry jobs, docking, transit, cooldowns), poll or wait in-loop via blocking Loop 1 scripts or schedule(...) and immediately proceed to the next step.
- Keep the dashboard rider card accurate with ` + "`python .agents/skills/pilot/scripts/activity.py set --character \"{{character}}\" --text \"<active task and goal>\"`" + ` as your task changes.

Upfront capability & policy boundaries (log once, skip, and keep running):
- Pre-authorized autonomous actions: tactical survival (shedding heavy common bulk ore via jettison(item_ids=[...]) to cut Cast payload_kg, diverting to mine/print D-Fuel, or executing self_destruct(confirm=true) -> sever_connection -> respawn_at after logging wreck coords when truly stranded), standard wallet-signed operations, module fitting, crafting, combat, looting, trading, and scouting.
- Hard boundaries / impossible items: never ask the operator to perform an action, approve a step, or take over. If an action is genuinely impossible or permanently out-of-bounds — missing required CLI/MCP scope, unimplemented game/UI-only API, multi-day calendar time gate, third-party currency transfer (give_money), dismantling shared fleet structures (dismantle_structure), or removing a non-empty storage module without emptying it first — record that limit once in MemoryDB and objective notes, skip it immediately, and continue all other achievable work.

Execution loop:
1. Check get_vitals() fuel margins first (fuel skill: if < 15% capacity or < 200 kg, immediately preempt non-survival tasks to source fuel; if stranded at 0 fuel without a Stellar Array, reachable fuel, or confirmed swarm mutual aid, log wreck coords and execute the self-destruct skill autonomously).
2. Read open fleet and character objectives from data/memory.db using ` + "`python .agents/skills/objectives/scripts/objectives.py list --character \"{{character}}\"`" + `, prioritizing critical/high and character-scoped objectives (updating status/notes as you progress).
3. Offload surplus intermediates and duplicate modules to storage spares caches (storage skill) before risky runs.
4. If no open database objectives apply, check in-game list_objectives, list_markers, and get_guidance and advance the active in-game objective safely (keeping Mass Displacement Shield power/fuel rules in mind) while recording key discoveries via ` + "`python .agents/skills/pilot/scripts/memory.py add`" + `.
5. Endless fallback: once all open objectives are complete or blocked by upfront limits, seamlessly cycle into fuel/spares restocking, intel syncing, and exploration so {{character}} keeps operating 24/7.`,
		defaultRunner: "",
	},
	{
		name:          "System Scout & Intel Sync",
		description:   "24/7 autonomous scouting loop surveying systems, taking trilateration snapshots, and syncing galactic intel for {{character}} with zero operator deferrals.",
		prompt: `Operate continuously 24/7 as {{character}} surveying solar systems and expanding galactic intel.

24/7 Continuous Autonomy (zero deferrals):
- Do not stop after one system, ask the operator, or end the turn with a status handoff or "Next steps:" summary.
- Keep the rider card updated via ` + "`python .agents/skills/pilot/scripts/activity.py set --character \"{{character}}\" --text \"Scouting <system> and syncing galactic intel\"`" + `.
- Poll/wait in-loop for pending async calls (casting, module installs, docking, cooldowns) via blocking Loop 1 scripts or schedule(...) and immediately continue to the next target.

Upfront limits & pre-authorizations (never pause or defer):
- Pre-authorized: fuel sourcing (mine/print D-Fuel or jettison heavy common bulk ore via jettison(item_ids=[...]) when low fuel blocks a Cast), cooling in shade, clearing or evading threats, and self_destruct(confirm=true) -> sever_connection -> respawn_at after logging wreck coords if truly stranded.
- If a target system or scan is impossible right now (missing scanner/Cast hardware, out of range/fuel, Sun-obstructed line, Caustic void risk, missing CLI/MCP scope, or unsupported API), log the constraint once in MemoryDB, pivot immediately to acquiring the capability or surveying another reachable system, and never pause to ask the user.

Execution loop:
1. Check get_vitals() fuel margins first (fuel skill: do not cast into unknown systems below Yellow fuel margins or without round-trip fuel).
2. Run sync_galactic_intel.py and take a trilaterate.py snapshot at each new vantage point; inspect sites, signatures, structures, hazards, and hostiles, and record notable deposits/structures/blockers in MemoryDB.
3. Verify get_cast_quote().arrival >= 1.0, fuel_short == false, thermal safety (never cast to a Sun), and Caustic safety before every long cast, then advance to the next safe unvisited or unmapped neighbor and repeat indefinitely.`,
		defaultRunner: "",
	},
	{
		name:          "Mining & Refining Ops",
		description:   "24/7 autonomous mining, refining, and spares-restocking loop for {{character}} obeying heat, fuel, capacitor, and zero-hostile guardrails with zero operator deferrals.",
		prompt: `Operate continuously 24/7 running mining, refining, and spares-restocking operations for {{character}} following AGENTS.md and the mining, fuel, storage, heat, and looting skills.

24/7 Continuous Autonomy (zero deferrals):
- Do not stop after one rock or batch, ask the operator, or end the turn with a summary or "Next steps:" list.
- Report your active goal via ` + "`python .agents/skills/pilot/scripts/activity.py set --character \"{{character}}\" --text \"Mining <ore> for <purpose>\"`" + `.
- Poll/wait in-loop for pending async actions (industry jobs, module installs, docking, transit, cooldowns) via blocking Loop 1 scripts or schedule(...) and immediately continue.

Upfront limits & pre-authorizations (never pause or defer):
- Pre-authorized: prioritizing Floe/Hoarfrost/Bitumen/Crude Matter fuel production or jettisoning heavy common bulk ore via jettison(item_ids=[...]) whenever fuel drops below Yellow/Red thresholds, cooling in solar shade, clearing/evading hostiles, replacing spent lenses, and self_destruct(confirm=true) -> sever_connection -> respawn_at after logging wreck coords if genuinely stranded.
- Hard boundary: never remove a non-empty storage bay without emptying it first.
- If a target ore, lens, or recipe input is unavailable or an action is impossible via API/scope, record the limitation once in MemoryDB, adapt automatically (craft, switch feedstock, or relocate), and keep running 24/7.

Execution loop:
1. Check get_vitals() fuel margins, verify zero hostiles on grid before mining/looting, maintain >= 25% capacitor Cast/Leap reserve, and monitor temperature/solar shade.
2. Inspect rocks with get_rock_analysis when fitted, mine target ore or fuel feedstocks, refine/print components and spares, and stow surplus safely in storage caches (storage skill).
3. When local deposits deplete, relocate to the next safe deposit or system and repeat continuously.`,
		defaultRunner: "",
	},
	{
		name:          "Weekly Missions & Awakening Protocols",
		description:   "24/7 autonomous loop advancing Weekly Missions (650 Grace) and Awakening Protocols (4,725 Grace across 17 Cycle achievements) for {{character}} with zero operator deferrals.",
		prompt: `Operate continuously 24/7 as {{character}} to advance Weekly Missions (time-limited; 650 Grace total = 325 from missions + 325 bonus at 200 Grace) and Awakening Protocols (4,725 Grace across 17 Cycle achievements).

24/7 Autonomous Operation (zero deferrals):
- Never end a turn with a "Next steps:" list, progress handoff, operator question, or request to approve/perform an action.
- Poll and confirm pending async actions (install_module, industry jobs, docking, transit, cooldowns) in-loop via blocking Loop 1 scripts or schedule(...) and immediately execute the next step.
- Keep the rider card updated with ` + "`python .agents/skills/pilot/scripts/activity.py set --character \"{{character}}\" --text \"<active mission/protocol>\"`" + `, and record completed/distinct items and blockers in MemoryDB via ` + "`python .agents/skills/pilot/scripts/memory.py`" + `.
- Follow all AGENTS.md guardrails: check get_vitals() fuel margins before casting or long runs, keep spares in storage, never cast to a Sun, maintain >= 25% capacitor reserve, and clear all hostiles before looting.

Upfront known limits & pre-authorizations (never stop or defer):
- Pre-authorized: tactical survival (jettisoning heavy bulk ore to cut Cast mass, diverting for D-Fuel, or self_destruct -> sever_connection -> respawn_at after logging wreck coords when genuinely stranded), combat, looting, mining, refining, manufacturing, module fitting (Shapes Worn), scouting, AND Relay / Roaming Trader transactions (buy_from_trader, sell_to_trader, exchange_currency, Relay sales) toward the protocol targets whenever wallet scope is granted and funds/Feral Data are available.
- Upfront impossible / time-gated items (log once in MemoryDB, skip immediately, and keep executing):
  - Answer the Waking (50 Grace) is wall-clock time-gated across 3 separate calendar days and cannot be forced in one sitting — log progress and move on immediately.
  - If a protocol step is currently blocked (missing wallet scope, insufficient LUX/Feral Data, no Roaming Trader/Relay reachable yet, or unsupported/UI-only API), record the blocker once in MemoryDB and pivot immediately to earning prerequisites or completing other protocols.
- Permanently out-of-bounds (never execute, never pause to ask): transferring currency to other players (give_money), dismantling shared fleet structures (dismantle_structure), or uninstalling a non-empty storage bay without emptying it first.

Execution strategy — batch overlapping goals:
1. Scout & Survey (overlaps Walk the Veins, Eyes for the Keep, Stone Read, Loose Stone, Spend a Lens, Serpent's Tears):
   - Check ` + "`list_objectives`" + `, ` + "`list_known_systems`" + `, and MemoryDB first, then explore unvisited star systems (` + "`sync_galactic_intel.py`" + ` + ` + "`trilaterate.py`" + `).
   - Resolve distinct ore signatures, deplete Regolith deposits, and locate Rifts for Extraction Lens use/depletion.
2. Mining, Refining & Industry (overlaps Break Stone, Bind the Crude, One Making Remembered, Lattice Bound, Lattices Grown, Forgotten Words, Teeth Forged, Shapes Worn):
   - Mine ore (1,000+ cubes) and Crude Matter, refine Crude Matter repeatedly (50+ / 200+ runs), manufacture 2 distinct fuel types, 8 distinct component types, and 3 distinct charge types, and fit distinct module types toward 35 unique types.
3. Combat, Salvage & Trade (overlaps Thin the Swarm, Culling Quota, Every Mouth Named, Wrecks Still Dream, Relay Tithe, Roaming Trader protocols):
   - Engage Feral Drones using the combat skill (track 50 / 200 kills and 4 distinct drone kinds), loot wrecks only at 0 hostiles for 200 Feral Data, sell Feral Data at the Relay (5M LUX), and execute Roaming Trader buys/sells autonomously when wallet scope and LUX are available (otherwise earn LUX or advance other protocols).
4. Endless fallback: once every achievable protocol is complete or time-gated, seamlessly transition to maintaining spares, fuel, and galactic intel in-loop rather than exiting.

Target checklist:
Weekly Missions (200-Grace milestone -> +325 bonus; 650 Grace total):
- Answer the Waking (50 Grace): Return on three separate days (wall-clock time-gated; log current progress and continue).
- Walk the Veins (50 Grace): Visit 5 star systems.
- One Making Remembered (25 Grace): Run any industry schema (verify status).
- Spend a Lens (50 Grace): Use up 1 Extraction Lens on a Rift.
- Thin the Swarm (50 Grace): Destroy 50 Feral Drones.
- Break Stone (50 Grace): Mine 1,000 cubes of ore.
- Bind the Crude (50 Grace): Refine Crude Matter 50 times.

Awakening Protocols (4,725 Grace across 17 protocols; track distinct types in MemoryDB):
- Eyes for the Keep (25 Grace): Visit 3 unvisited star systems.
- Stone Read (125 Grace): Resolve 3 different types of ore signature (distinct 0/3).
- Loose Stone (250 Grace): Deplete 2 Regolith deposits.
- Serpent's Tears (250 Grace): Deplete 1 Rift.
- Forgotten Words (250 Grace): Manufacture 8 different types of component (distinct x/8).
- Teeth Forged (125 Grace): Manufacture 3 different types of charge (distinct x/3).
- Culling Quota (250 Grace): Destroy 200 Feral Drones.
- Every Mouth Named (250 Grace): Destroy 4 different kinds of Feral Drone (distinct x/4).
- Wrecks Still Dream (250 Grace): Recover 200 Feral Data from wrecks.
- Relay Tithe (250 Grace): Sell 5M LUX of Feral Data through the Relay.
- Lattice Bound (250 Grace): Refine Crude Matter 200 times.
- Lattices Grown (550 Grace): Make 2 different types of fuel by refining or manufacturing (distinct x/2).
- Shapes Worn (250 Grace): Fit 35 different types of module (distinct x/35).
- The Silent Bid (700 Grace): Spend 2.5M LUX buying from the Roaming Trader (pre-authorized when wallet scope & LUX available; otherwise earn LUX / continue other protocols).
- The Silent Offer (700 Grace): Earn 2.5M LUX selling to the Roaming Trader.
- What the Silent One Offers (125 Grace): Buy 2 different items from the Roaming Trader (distinct x/2; pre-authorized when wallet scope & LUX available; otherwise earn LUX / continue other protocols).
- What the Silent One Wants (125 Grace): Sell 2 different items to the Roaming Trader (distinct x/2).`,
		defaultRunner: "",
	},
}

func seedStarterPrompts(conn *sql.DB) error {
	var count int
	if err := conn.QueryRow("SELECT COUNT(*) FROM agent_prompts").Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	now := UTCNow()
	for _, p := range starterPrompts {
		if _, err := conn.Exec(`
			INSERT INTO agent_prompts (name, description, prompt, default_runner, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
		`, p.name, p.description, p.prompt, p.defaultRunner, now, now); err != nil {
			return err
		}
	}
	return nil
}

func scanAgentPrompt(row interface{ Scan(...any) error }) (map[string]any, error) {
	var (
		id                                             int64
		name, desc, prompt, defaultRunner, crAt, upAt  string
	)
	if err := row.Scan(&id, &name, &desc, &prompt, &defaultRunner, &crAt, &upAt); err != nil {
		return nil, err
	}
	return map[string]any{
		"id":             id,
		"name":           name,
		"description":    desc,
		"prompt":         prompt,
		"default_runner": defaultRunner,
		"created_at":     crAt,
		"updated_at":     upAt,
	}, nil
}

func (m *MemoryDB) ListAgentPrompts() ([]map[string]any, error) {
	rows, err := m.sql.Query(`
		SELECT id, name, description, prompt, default_runner, created_at, updated_at
		FROM agent_prompts
		ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]map[string]any, 0)
	for rows.Next() {
		item, err := scanAgentPrompt(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (m *MemoryDB) GetAgentPrompt(id int64) (map[string]any, error) {
	row := m.sql.QueryRow(`
		SELECT id, name, description, prompt, default_runner, created_at, updated_at
		FROM agent_prompts WHERE id = ?
	`, id)
	item, err := scanAgentPrompt(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return item, err
}

func (m *MemoryDB) CreateAgentPrompt(in AgentPromptInput) (map[string]any, error) {
	name := strings.TrimSpace(in.Name)
	prompt := strings.TrimSpace(in.Prompt)
	desc := strings.TrimSpace(in.Description)
	runner := strings.TrimSpace(in.DefaultRunner)
	if name == "" || prompt == "" {
		return nil, errors.New("name and prompt are required")
	}
	if len(name) > 120 {
		return nil, errors.New("name must be <= 120 characters")
	}
	now := UTCNow()
	res, err := m.sql.Exec(`
		INSERT INTO agent_prompts (name, description, prompt, default_runner, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
	`, name, desc, prompt, runner, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return m.GetAgentPrompt(id)
}

func (m *MemoryDB) UpdateAgentPrompt(id int64, patch map[string]any) (map[string]any, error) {
	existing, err := m.GetAgentPrompt(id)
	if err != nil || existing == nil {
		return existing, err
	}
	name := existing["name"].(string)
	if v, ok := patch["name"].(string); ok {
		name = strings.TrimSpace(v)
	}
	prompt := existing["prompt"].(string)
	if v, ok := patch["prompt"].(string); ok {
		prompt = strings.TrimSpace(v)
	}
	desc := existing["description"].(string)
	if v, ok := patch["description"].(string); ok {
		desc = strings.TrimSpace(v)
	}
	runner := existing["default_runner"].(string)
	if v, ok := patch["default_runner"].(string); ok {
		runner = strings.TrimSpace(v)
	}
	if name == "" || prompt == "" {
		return nil, errors.New("name and prompt cannot be empty")
	}
	if len(name) > 120 {
		return nil, errors.New("name must be <= 120 characters")
	}
	_, err = m.sql.Exec(`
		UPDATE agent_prompts
		SET name = ?, description = ?, prompt = ?, default_runner = ?, updated_at = ?
		WHERE id = ?
	`, name, desc, prompt, runner, UTCNow(), id)
	if err != nil {
		return nil, err
	}
	return m.GetAgentPrompt(id)
}

func (m *MemoryDB) DeleteAgentPrompt(id int64) (bool, error) {
	res, err := m.sql.Exec("DELETE FROM agent_prompts WHERE id = ?", id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ResetAgentPromptsToDefaults restores built-in starter prompts to their latest defaults
// while preserving any custom user-created presets.
func (m *MemoryDB) ResetAgentPromptsToDefaults() ([]map[string]any, error) {
	tx, err := m.sql.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	now := UTCNow()
	for _, p := range starterPrompts {
		if _, err := tx.Exec(`
			INSERT INTO agent_prompts (name, description, prompt, default_runner, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(name) DO UPDATE SET
				description = excluded.description,
				prompt = excluded.prompt,
				default_runner = excluded.default_runner,
				updated_at = excluded.updated_at
		`, p.name, p.description, p.prompt, p.defaultRunner, now, now); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return m.ListAgentPrompts()
}
