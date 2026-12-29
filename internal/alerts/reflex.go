package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/frontier-reapers/go-ghostprotocol/procutil"
)

// DefaultReflexRunner executes bounded imperative Loop 1 survival actions via the
// Ghost Protocol CLI and `.agents/skills/combat/scripts/defend.py`.
type DefaultReflexRunner struct {
	cliPath   string
	program   string
	repoRoot  string
	pythonBin string
}

// resolvePythonBinary picks `python` first (safe on Windows where `python3` can hit the Store alias),
// falling back to `python3` on Linux/macOS environments without a `python` shim.
func resolvePythonBinary() string {
	for _, cand := range []string{"python", "python3"} {
		if p, err := exec.LookPath(cand); err == nil && strings.TrimSpace(p) != "" {
			return p
		}
	}
	return "python"
}

// NewDefaultReflexRunner constructs a DefaultReflexRunner rooted at repoRoot.
func NewDefaultReflexRunner(cliPath, program, repoRoot string) *DefaultReflexRunner {
	prog := strings.TrimSpace(program)
	if prog == "" {
		prog = "ghost-reaper"
	}
	return &DefaultReflexRunner{
		cliPath:   strings.TrimSpace(cliPath),
		program:   prog,
		repoRoot:  strings.TrimSpace(repoRoot),
		pythonBin: resolvePythonBinary(),
	}
}

// Run executes immediate Red/Black survival actions while the agent process tree is paused.
func (r *DefaultReflexRunner) Run(ctx context.Context, req ReflexRequest) ReflexResult {
	res := ReflexResult{
		Ran: true,
		At:  time.Now().UTC().Format(time.RFC3339),
	}
	if r == nil || r.cliPath == "" {
		res.Ran = false
		res.Outcome = "skipped"
		res.Summary = "Reflex skipped: Ghost Protocol CLI path unavailable."
		return res
	}

	hasAlert := func(hazard string) (ActiveAlert, bool) {
		for _, a := range req.Alerts {
			if a.Acked {
				continue
			}
			if a.Hazard == hazard {
				return a, true
			}
		}
		return ActiveAlert{}, false
	}

	heatAlert, hasHeat := hasAlert(HazardHeat)
	strainAlert, hasStrain := hasAlert(HazardStrain)
	combatAlert, hasCombat := hasAlert(HazardCombat)

	var actions []string

	// Abort suppressing cast_plot or active cutting laser if Red/Black hazard requires movement or combat.
	if (hasHeat && TierRank(heatAlert.Tier) >= TierRank(TierRed)) ||
		(hasStrain && TierRank(strainAlert.Tier) >= TierRank(TierRed)) ||
		(hasCombat && TierRank(combatAlert.Tier) >= TierRank(TierRed)) {
		if aborted, msg := r.abortCastIfPlotted(ctx, req.CharacterName); aborted {
			actions = append(actions, msg)
		}
		if stopped, msg := r.stopCuttingLaserIfFiring(ctx, req.CharacterName, req.Snapshot); stopped {
			actions = append(actions, msg)
		}
	}

	// Heat Red/Black reflex: pop Thermal Salve if not already immune.
	if hasHeat && TierRank(heatAlert.Tier) >= TierRank(TierRed) && !effectImmune(req.Snapshot, "heat") {
		if ok, msg := r.useCargoConsumable(ctx, req.CharacterName, "thermal salve"); ok {
			actions = append(actions, msg)
		} else if msg != "" {
			actions = append(actions, msg)
		}
	}

	// Temporal Strain Red/Black reflex: pop Phase Reagent if not already immune.
	if hasStrain && TierRank(strainAlert.Tier) >= TierRank(TierRed) && !effectImmune(req.Snapshot, "temporal_drift") {
		if ok, msg := r.useCargoConsumable(ctx, req.CharacterName, "phase reagent"); ok {
			actions = append(actions, msg)
		} else if msg != "" {
			actions = append(actions, msg)
		}
	}

	// Combat Red/Black reflex: run defend.py (fight if armed & cool, evade/Leap if unarmed or overheated).
	if hasCombat && TierRank(combatAlert.Tier) >= TierRank(TierRed) {
		if isShipPoweredOff(req.Snapshot) {
			actions = append(actions, "Combat reflex skipped: ship power is off.")
		} else {
			mode := "auto"
			if !req.Armed || (hasHeat && TierRank(heatAlert.Tier) >= TierRank(TierRed)) || combatAlert.Tier == TierBlack {
				if !req.Armed || (hasHeat && TierRank(heatAlert.Tier) >= TierRank(TierRed)) {
					mode = "evade"
				}
			}
			defSummary := r.runCombatDefend(ctx, req.CharacterName, mode)
			actions = append(actions, defSummary)
		}
	}

	if len(actions) == 0 {
		res.Outcome = "no_action"
		res.Summary = "Reflex checked ship state; no immediate consumable or script action needed."
		return res
	}
	res.Actions = actions
	res.Outcome = "executed"
	res.Summary = strings.Join(actions, " | ")
	return res
}

func isShipPoweredOff(snapshot map[string]any) bool {
	if snapshot == nil {
		return false
	}
	modsWrap, _ := snapshot["modules"].(map[string]any)
	if modsWrap == nil {
		return false
	}
	powered, ok := modsWrap["ship_powered"].(bool)
	return ok && !powered
}

func (r *DefaultReflexRunner) callCLI(ctx context.Context, character, command string, arguments map[string]any) (map[string]any, error) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	args := []string{"--character", character}
	if r.program != "" {
		args = append(args, "--program", r.program)
	}
	args = append(args, "call-json")

	if arguments == nil {
		arguments = map[string]any{}
	}
	payload, _ := json.Marshal(map[string]any{
		"command":   command,
		"arguments": arguments,
	})
	cmd := exec.CommandContext(cctx, r.cliPath, args...)
	procutil.HideWindow(cmd)
	cmd.Stdin = bytes.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("%s: %s", command, msg)
	}
	raw := strings.TrimSpace(strings.TrimPrefix(stdout.String(), "\ufeff"))
	if raw == "" {
		return map[string]any{}, nil
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var parsed map[string]any
	if err := dec.Decode(&parsed); err != nil {
		return nil, err
	}
	if errObj, ok := parsed["error"].(map[string]any); ok {
		if m, ok := errObj["message"].(string); ok && m != "" {
			return nil, fmt.Errorf("%s: %s", command, m)
		}
	}
	return parsed, nil
}

func (r *DefaultReflexRunner) abortCastIfPlotted(ctx context.Context, character string) (bool, string) {
	st, err := r.callCLI(ctx, character, "get_cast_status", nil)
	if err != nil {
		return false, ""
	}
	if plotted, _ := st["plotted"].(bool); plotted {
		if _, err := r.callCLI(ctx, character, "cast_abort", nil); err == nil {
			return true, "Aborted active cast_plot to restore flight control"
		}
	}
	return false, ""
}

func (r *DefaultReflexRunner) stopCuttingLaserIfFiring(ctx context.Context, character string, snapshot map[string]any) (bool, string) {
	modsWrap, _ := snapshot["modules"].(map[string]any)
	mods, _ := modsWrap["modules"].([]any)
	for _, raw := range mods {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		tname := strings.ToLower(strings.TrimSpace(strVal(m["type_name"])))
		active, _ := m["active"].(bool)
		if active && strings.Contains(tname, "cutting laser") && m["module_id"] != nil {
			if _, err := r.callCLI(ctx, character, "stop_mining", map[string]any{"module_id": m["module_id"]}); err == nil {
				return true, "Stopped active Cutting Laser"
			}
		}
	}
	return false, ""
}

func (r *DefaultReflexRunner) useCargoConsumable(ctx context.Context, character, itemNameLower string) (bool, string) {
	cargo, err := r.callCLI(ctx, character, "list_cargo", nil)
	if err != nil {
		return false, fmt.Sprintf("Failed to check cargo for %s (%v)", itemNameLower, err)
	}
	items, _ := cargo["items"].([]any)
	for _, raw := range items {
		it, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		tname := strings.ToLower(strings.TrimSpace(strVal(it["type_name"])))
		if tname == itemNameLower && it["item_id"] != nil {
			if _, err := r.callCLI(ctx, character, "use_item", map[string]any{"item_id": it["item_id"]}); err == nil {
				return true, fmt.Sprintf("Used %s (item_id=%v)", strVal(it["type_name"]), it["item_id"])
			} else {
				return false, fmt.Sprintf("Failed to use %s (%v)", strVal(it["type_name"]), err)
			}
		}
	}
	return false, fmt.Sprintf("No %s found in cargo", itemNameLower)
}

func (r *DefaultReflexRunner) runCombatDefend(ctx context.Context, character, mode string) string {
	if r.repoRoot == "" {
		return "Combat defend script skipped (missing repo root)"
	}
	script := filepath.Join(r.repoRoot, ".agents", "skills", "combat", "scripts", "defend.py")
	cctx, cancel := context.WithTimeout(ctx, 28*time.Second)
	defer cancel()

	args := []string{
		script,
		"--character", character,
		"--cli", r.cliPath,
		"--mode", mode,
		"--max-seconds", "20",
		"--json",
	}
	if r.program != "" {
		args = append(args, "--program", r.program)
	}
	cmd := exec.CommandContext(cctx, r.pythonBin, args...)
	procutil.HideWindow(cmd)
	cmd.Dir = r.repoRoot
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()

	outStr := strings.TrimSpace(stdout.String())
	if outStr != "" {
		var parsed map[string]any
		if json.Unmarshal([]byte(outStr), &parsed) == nil {
			summary := strVal(parsed["summary"])
			if summary != "" {
				return "defend.py: " + summary
			}
			return fmt.Sprintf("defend.py (%s): outcome=%s kills=%v", strVal(parsed["mode"]), strVal(parsed["outcome"]), parsed["kills"])
		}
	}
	if err != nil {
		errTxt := strings.TrimSpace(stderr.String())
		if errTxt == "" {
			errTxt = err.Error()
		}
		return fmt.Sprintf("defend.py error: %s", errTxt)
	}
	return "defend.py completed"
}

func effectImmune(snapshot map[string]any, key string) bool {
	if snapshot == nil {
		return false
	}
	shell, _ := snapshot["shell"].(map[string]any)
	effs, _ := shell["effects"].([]any)
	for _, raw := range effs {
		em, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if strings.EqualFold(strVal(em["key"]), key) {
			imm, _ := em["immune"].(bool)
			return imm
		}
	}
	return false
}
