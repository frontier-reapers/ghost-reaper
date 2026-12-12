// Package collector polls connected EVE Frontier clients via the local
// ARMY OF ONE CLI (armyofone / swarm) and syncs read-only telemetry to MemoryDB.
package collector

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"ghost-reaper/internal/db"
)

const (
	DefaultProgram    = "ghost-reaper"
	DefaultPairScopes = "observe,nav,cargo,player,ship,combat,fleet,industry,build,character,social,ui,wallet"
)

type telemetryCmd struct {
	key  string
	name string
}

var telemetryCommands = []telemetryCmd{
	{"view", "get_view"},
	{"ship", "get_ship_state"},
	{"vitals", "get_vitals"},
	{"shell", "get_shell_status"},
	{"temperature", "get_temperature"},
	{"system", "get_system_map"},
	{"modules", "list_modules"},
	{"cargo", "list_cargo"},
	{"ships", "list_ships"},
	{"my_structures", "list_my_structures"},
	{"objectives", "list_objectives"},
	{"respawn", "get_respawn_state"},
}

// ResolveCLI locates the ARMY OF ONE binary across Windows, macOS, WSL, and Linux/Wine.
func ResolveCLI(serverName string) string {
	if env := strings.TrimSpace(os.Getenv("ARMYOFONE_CLI")); env != "" {
		return env
	}
	if serverName == "" {
		serverName = "liminality"
	}

	var candidates []string
	home, _ := os.UserHomeDir()

	switch runtime.GOOS {
	case "windows":
		candidates = append(candidates,
			filepath.Join(`C:\CCP\EVE Frontier`, serverName, "bin64", "armyofone.exe"),
			filepath.Join(`C:\CCP\EVE Frontier`, serverName, "bin64", "swarm.exe"),
			filepath.Join(`C:\CCP\EVE Frontier\stillness\bin64\armyofone.exe`),
			filepath.Join(`C:\CCP\EVE Frontier\liminality\bin64\armyofone.exe`),
		)
	case "darwin":
		candidates = append(candidates,
			filepath.Join(home, "Library", "Application Support", "EVE Frontier", serverName, "bin64", "armyofone"),
			filepath.Join(home, "Library", "Application Support", "EVE Frontier", serverName, "bin64", "swarm"),
			"/Applications/EVE Frontier.app/Contents/Resources/bin64/armyofone",
			"/Applications/EVE Frontier.app/Contents/Resources/bin64/swarm",
		)
	default: // linux / WSL
		candidates = append(candidates,
			filepath.Join("/mnt/c/CCP/EVE Frontier", serverName, "bin64", "armyofone.exe"),
			filepath.Join("/mnt/c/CCP/EVE Frontier", serverName, "bin64", "swarm.exe"),
			"/mnt/c/CCP/EVE Frontier/liminality/bin64/armyofone.exe",
			"/mnt/c/CCP/EVE Frontier/stillness/bin64/armyofone.exe",
		)
		if wp := strings.TrimSpace(os.Getenv("WINEPREFIX")); wp != "" {
			candidates = append(candidates,
				filepath.Join(wp, "drive_c", "CCP", "EVE Frontier", serverName, "bin64", "armyofone.exe"),
			)
		}
	}

	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	if len(candidates) > 0 {
		return candidates[0]
	}
	return "armyofone"
}

type Collector struct {
	db           *db.MemoryDB
	cliPath      string
	program      string
	pollInterval time.Duration
	onUpdate     func(map[string]any)

	mu            sync.Mutex
	running       bool
	stopCh        chan struct{}
	wg            sync.WaitGroup
	lastPollAt    string
	lastError     string
	prevConnected       map[string]bool
	prevSystems         map[string]string
	prevAlerts          map[string]map[string]bool
	pairingInFlight     map[string]bool
	statsSurveyedSystem map[string]string
}

func New(
	store *db.MemoryDB,
	cliPath string,
	program string,
	pollInterval time.Duration,
	onUpdate func(map[string]any),
) *Collector {
	if pollInterval < time.Second {
		pollInterval = time.Second
	}
	if program == "" {
		program = strings.TrimSpace(os.Getenv("ARMYOFONE_PROGRAM"))
	}
	return &Collector{
		db:                  store,
		cliPath:             cliPath,
		program:             program,
		pollInterval:        pollInterval,
		onUpdate:            onUpdate,
		prevConnected:       map[string]bool{},
		prevSystems:         map[string]string{},
		prevAlerts:          map[string]map[string]bool{},
		pairingInFlight:     map[string]bool{},
		statsSurveyedSystem: map[string]string{},
	}
}

func (c *Collector) Status() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	var lastPoll, lastErr any
	if c.lastPollAt != "" {
		lastPoll = c.lastPollAt
	}
	if c.lastError != "" {
		lastErr = c.lastError
	}
	return map[string]any{
		"running":         c.running,
		"cli_path":        c.cliPath,
		"poll_interval_s": c.pollInterval.Seconds(),
		"last_poll_at":    lastPoll,
		"last_error":      lastErr,
	}
}

func (c *Collector) Start() {
	c.mu.Lock()
	if c.running {
		c.mu.Unlock()
		return
	}
	c.running = true
	c.stopCh = make(chan struct{})
	c.wg.Add(1)
	c.mu.Unlock()

	go func() {
		defer c.wg.Done()
		for {
			start := time.Now()
			c.PollOnce()
			wait := c.pollInterval - time.Since(start)
			if wait < 250*time.Millisecond {
				wait = 250 * time.Millisecond
			}
			select {
			case <-c.stopCh:
				return
			case <-time.After(wait):
			}
		}
	}()
}

func (c *Collector) Stop() {
	c.mu.Lock()
	if !c.running {
		c.mu.Unlock()
		return
	}
	c.running = false
	close(c.stopCh)
	c.mu.Unlock()
	c.wg.Wait()
}

func (c *Collector) listClients() ([]map[string]any, error) {
	if _, err := os.Stat(c.cliPath); err != nil {
		return nil, fmt.Errorf("ARMY OF ONE CLI not found at %s", c.cliPath)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, c.cliPath, "list")
	cmd.Stdin = nil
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
		return nil, fmt.Errorf("armyofone list failed: %s", msg)
	}

	raw := strings.TrimSpace(stdout.String())
	if raw == "" {
		return nil, nil
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var clients []map[string]any
	if err := dec.Decode(&clients); err != nil {
		return nil, fmt.Errorf("decode armyofone list: %w", err)
	}
	return clients, nil
}

func (c *Collector) callCommand(character, program, command string) (map[string]any, error) {
	return c.callCommandWithArgs(character, program, command, map[string]any{})
}

func (c *Collector) callCommandWithArgs(character, program, command string, arguments map[string]any) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	args := []string{"--character", character}
	if program != "" {
		args = append(args, "--program", program)
	}
	args = append(args, "call-json")

	if arguments == nil {
		arguments = map[string]any{}
	}
	payload, _ := json.Marshal(map[string]any{
		"command":   command,
		"arguments": arguments,
	})
	cmd := exec.CommandContext(ctx, c.cliPath, args...)
	cmd.Stdin = bytes.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	outStr := strings.TrimSpace(stdout.String())
	errStr := strings.TrimSpace(stderr.String())

	var parsed map[string]any
	if outStr != "" {
		dec := json.NewDecoder(strings.NewReader(outStr))
		dec.UseNumber()
		_ = dec.Decode(&parsed)
	}

	if runErr != nil {
		msg := errStr
		if msg == "" {
			msg = outStr
		}
		if parsed != nil {
			if e, ok := parsed["error"].(map[string]any); ok {
				if m, ok := e["message"].(string); ok && m != "" {
					msg = m
				}
			}
		}
		if msg == "" {
			msg = runErr.Error()
		}
		return nil, fmt.Errorf("%s", msg)
	}
	if parsed != nil {
		if e, ok := parsed["error"]; ok && e != nil {
			if em, ok := e.(map[string]any); ok {
				if m, ok := em["message"].(string); ok {
					return nil, fmt.Errorf("%s", m)
				}
			}
			return nil, fmt.Errorf("%v", e)
		}
		return parsed, nil
	}
	return map[string]any{"raw": outStr}, nil
}

// PollOnce runs a single synchronous telemetry pass across all connected clients.
func (c *Collector) PollOnce() map[string]any {
	clients, err := c.listClients()
	if err != nil {
		c.mu.Lock()
		c.lastError = err.Error()
		c.lastPollAt = db.UTCNow()
		c.mu.Unlock()
		return map[string]any{"ok": false, "error": err.Error(), "connected": 0}
	}

	c.mu.Lock()
	c.lastError = ""
	c.mu.Unlock()

	activeIDs := map[string]bool{}
	for _, client := range clients {
		if client["character_id"] == nil || client["character_name"] == nil {
			continue
		}
		charID := strings.TrimSpace(fmt.Sprintf("%v", client["character_id"]))
		charName, _ := client["character_name"].(string)
		charName = strings.TrimSpace(charName)
		if charID == "" || charID == "<nil>" || charName == "" || charName == "Unknown" {
			continue
		}
		activeIDs[charID] = true

		snapshot := c.collectCharacter(client, charID, charName)
		_ = c.db.UpsertCharacterState(snapshot)

		if sysMap, ok := snapshot["system"].(map[string]any); ok && sysMap["solar_system_id"] != nil {
			_ = c.db.UpsertSystem(sysMap, charName)
		}

		if myStructs, ok := snapshot["my_structures"].(map[string]any); ok {
			if rawList, ok := myStructs["structures"].([]any); ok && len(rawList) > 0 {
				var structs []map[string]any
				for _, item := range rawList {
					if sm, ok := item.(map[string]any); ok {
						structs = append(structs, sm)
					}
				}
				sysID := ""
				sysName := ""
				if sysMap, ok := snapshot["system"].(map[string]any); ok {
					if sysMap["solar_system_id"] != nil {
						sysID = fmt.Sprintf("%v", sysMap["solar_system_id"])
					}
					sysName, _ = sysMap["solar_system_name"].(string)
				}
				_ = c.db.UpsertStructures(structs, charName, true, sysID, sysName)
			}
		}

		c.emitTransitionEvents(charID, charName, snapshot)
		c.recordTelemetryEvent(charID, charName, snapshot)

		_ = c.db.IngestTelemetryTick(charID, charName, snapshot, time.Now())
		curSysID := ""
		if sysMap, ok := snapshot["system"].(map[string]any); ok && sysMap["solar_system_id"] != nil {
			curSysID = fmt.Sprintf("%v", sysMap["solar_system_id"])
		} else if client["solar_system_id"] != nil {
			curSysID = fmt.Sprintf("%v", client["solar_system_id"])
		}
		if curSysID != "" {
			c.mu.Lock()
			alreadySurveyed := c.statsSurveyedSystem[charID] == curSysID
			c.mu.Unlock()
			if !alreadySurveyed {
				c.syncCharacterMapStats(charID, charName, curSysID)
				c.mu.Lock()
				c.statsSurveyedSystem[charID] = curSysID
				c.mu.Unlock()
			}
		}
	}

	if disconnected, err := c.db.MarkDisconnectedExcept(activeIDs); err == nil {
		for _, name := range disconnected {
			_ = c.db.RecordEvent("client_disconnected", "warn", fmt.Sprintf("%s disconnected from local client list", name), "", name, nil)
		}
	}

	c.mu.Lock()
	c.prevConnected = activeIDs
	c.lastPollAt = db.UTCNow()
	pollAt := c.lastPollAt
	c.mu.Unlock()

	if c.onUpdate != nil {
		c.onUpdate(map[string]any{
			"type":            "telemetry_update",
			"at":              pollAt,
			"connected_count": len(activeIDs),
		})
	}
	return map[string]any{"ok": true, "connected": len(activeIDs)}
}

func (c *Collector) collectCharacter(client map[string]any, charID, charName string) map[string]any {
	errs := map[string]string{}
	snapshot := map[string]any{
		"character_id":   charID,
		"character_name": charName,
		"connected":      true,
		"instance_id":    client["instance_id"],
		"pid":            client["pid"],
		"heartbeat":      client["heartbeat"],
		"collected_at":   db.UTCNow(),
		"errors":         errs,
	}
	if client["solar_system_id"] != nil {
		snapshot["solar_system_id"] = fmt.Sprintf("%v", client["solar_system_id"])
	}
	if client["ship_item_id"] != nil {
		snapshot["ship_item_id"] = fmt.Sprintf("%v", client["ship_item_id"])
	}

	effectiveProgram := c.program
	if pairing, err := c.db.GetPairing(charID); err == nil && pairing != nil {
		if pairing["status"] == "disconnected" {
			errs["pairing"] = "disconnected"
			snapshot["pairing_disconnected"] = true
			return snapshot
		}
		if pairing["status"] == "paired" {
			if p, ok := pairing["program_name"].(string); ok && p != "" {
				effectiveProgram = p
			}
		}
	}

	for _, tc := range telemetryCommands {
		res, err := c.callCommand(charName, effectiveProgram, tc.name)
		if err != nil {
			errs[tc.key] = err.Error()
			continue
		}
		snapshot[tc.key] = res
	}
	return snapshot
}

func (c *Collector) syncCharacterMapStats(charID, charName, solarSystemID string) {
	effectiveProgram := c.program
	if pairing, err := c.db.GetPairing(charID); err == nil && pairing != nil {
		if pairing["status"] == "disconnected" {
			return
		}
		if pairing["status"] == "paired" {
			if p, ok := pairing["program_name"].(string); ok && p != "" {
				effectiveProgram = p
			}
		}
	}

	if known, err := c.callCommandWithArgs(charName, effectiveProgram, "list_known_systems", map[string]any{"limit": 25}); err == nil && known != nil {
		here, _ := known["here"].(map[string]any)
		var sysList []map[string]any
		if raw, ok := known["systems"].([]any); ok {
			for _, item := range raw {
				if sm, ok := item.(map[string]any); ok {
					sysList = append(sysList, sm)
				}
			}
		}
		_ = c.db.RecordKnownSystems(charID, charName, here, sysList)
	}

	if lm, err := c.callCommandWithArgs(charName, effectiveProgram, "list_landmarks", map[string]any{}); err == nil && lm != nil {
		var landmarks []map[string]any
		if raw, ok := lm["landmarks"].([]any); ok {
			for _, item := range raw {
				if m, ok := item.(map[string]any); ok {
					landmarks = append(landmarks, m)
				}
			}
		}
		_ = c.db.RecordOrbitals(charID, charName, solarSystemID, landmarks)
	}
}

// StartPairing runs `armyofone pair` asynchronously so the operator can approve in-game.
func (c *Collector) StartPairing(characterID, characterName, programName, scopes string) (map[string]any, error) {
	charID := strings.TrimSpace(characterID)
	charName := strings.TrimSpace(characterName)
	if charID == "" || charName == "" {
		return nil, fmt.Errorf("character_id and character_name are required")
	}

	prog := strings.TrimSpace(programName)
	if prog == "" {
		prog = c.program
	}
	if prog == "" {
		prog = DefaultProgram
	}

	rawScopes := strings.TrimSpace(scopes)
	if rawScopes == "" {
		rawScopes = DefaultPairScopes
	}
	var safeParts []string
	for _, s := range strings.Split(rawScopes, ",") {
		t := strings.TrimSpace(s)
		if t != "" {
			safeParts = append(safeParts, t)
		}
	}
	if len(safeParts) == 0 {
		safeParts = []string{"observe"}
	}
	safeScopes := strings.Join(safeParts, ",")

	c.mu.Lock()
	if c.pairingInFlight[charID] {
		c.mu.Unlock()
		if existing, err := c.db.GetPairing(charID); err == nil && existing != nil {
			return existing, nil
		}
		return map[string]any{
			"character_id":   charID,
			"character_name": charName,
			"program_name":   prog,
			"scopes":         safeScopes,
			"status":         "pending",
		}, nil
	}
	c.pairingInFlight[charID] = true
	c.mu.Unlock()

	rec, err := c.db.UpsertPairing(charID, charName, prog, safeScopes, "pending", nil, nil)
	if err != nil {
		c.mu.Lock()
		delete(c.pairingInFlight, charID)
		c.mu.Unlock()
		return nil, err
	}
	if c.onUpdate != nil {
		c.onUpdate(map[string]any{"type": "pairing_update", "character_id": charID, "status": "pending"})
	}

	go func() {
		defer func() {
			c.mu.Lock()
			delete(c.pairingInFlight, charID)
			c.mu.Unlock()
			if c.onUpdate != nil {
				c.onUpdate(map[string]any{"type": "pairing_update", "character_id": charID})
			}
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()

		cmd := exec.CommandContext(ctx, c.cliPath,
			"--character", charName,
			"--program", prog,
			"pair",
			"--scopes", safeScopes,
		)
		cmd.Stdin = nil
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr

		runErr := cmd.Run()
		if runErr == nil {
			now := db.UTCNow()
			_, _ = c.db.UpsertPairing(charID, charName, prog, safeScopes, "paired", &now, nil)
			_ = c.db.RecordEvent("character_paired", "info", fmt.Sprintf("Paired %s with program '%s'", charName, prog), charID, charName, nil)
			c.PollOnce()
			return
		}

		errMsg := strings.TrimSpace(stderr.String())
		if errMsg == "" {
			errMsg = strings.TrimSpace(stdout.String())
		}
		if errMsg == "" {
			errMsg = runErr.Error()
		}
		status := "error"
		if strings.Contains(strings.ToLower(errMsg), "denied") {
			status = "denied"
		}
		_, _ = c.db.UpsertPairing(charID, charName, prog, safeScopes, status, nil, &errMsg)
		_ = c.db.RecordEvent("pairing_failed", "warn", fmt.Sprintf("Pairing %s failed: %s", charName, errMsg), charID, charName, nil)
	}()

	return rec, nil
}

// DisconnectPairing pauses local Ghost Reaper telemetry for a character until paired again.
func (c *Collector) DisconnectPairing(characterID, characterName string) (map[string]any, error) {
	charID := strings.TrimSpace(characterID)
	charName := strings.TrimSpace(characterName)
	if charID == "" {
		return nil, fmt.Errorf("character_id is required")
	}
	prog := c.program
	if prog == "" {
		prog = DefaultProgram
	}
	rec, err := c.db.DisconnectPairing(charID, charName, prog)
	if err != nil {
		return nil, err
	}
	display := charName
	if display == "" {
		display = charID
	}
	_ = c.db.RecordEvent("character_disconnected", "info", fmt.Sprintf("Disconnected %s from Ghost Reaper", display), charID, charName, nil)
	if c.onUpdate != nil {
		c.onUpdate(map[string]any{"type": "pairing_update", "character_id": charID, "status": "disconnected"})
	}
	return rec, nil
}

func toFloat(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case json.Number:
		f, err := t.Float64()
		return f, err == nil
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	default:
		return 0, false
	}
}

func (c *Collector) emitTransitionEvents(charID, charName string, snapshot map[string]any) {
	c.mu.Lock()
	wasConnected := c.prevConnected[charID]
	prevSys := c.prevSystems[charID]
	prevAlerts := c.prevAlerts[charID]
	if prevAlerts == nil {
		prevAlerts = map[string]bool{}
	}
	c.mu.Unlock()

	sysMap, _ := snapshot["system"].(map[string]any)
	sysID := ""
	sysName := ""
	if sysMap != nil {
		if sysMap["solar_system_id"] != nil {
			sysID = fmt.Sprintf("%v", sysMap["solar_system_id"])
		}
		sysName, _ = sysMap["solar_system_name"].(string)
	}
	if sysID == "" {
		sysID, _ = snapshot["solar_system_id"].(string)
	}
	if sysName == "" {
		sysName = sysID
	}

	if !wasConnected {
		_ = c.db.RecordEvent("client_connected", "info", fmt.Sprintf("%s online in %s", charName, sysName), charID, charName, nil)
	}
	if prevSys != "" && sysID != "" && prevSys != sysID {
		_ = c.db.RecordEvent("system_changed", "info", fmt.Sprintf("%s entered %s (%s)", charName, sysName, sysID), charID, charName, map[string]any{
			"from_system_id": prevSys,
			"to_system_id":   sysID,
			"to_system_name": sysName,
		})
	}

	activeAlerts := map[string]bool{}
	vitals, _ := snapshot["vitals"].(map[string]any)
	temp, _ := snapshot["temperature"].(map[string]any)
	shell, _ := snapshot["shell"].(map[string]any)
	shipsMap, _ := snapshot["ships"].(map[string]any)

	if vitals != nil {
		if fuel, ok := toFloat(vitals["fuel"]); ok {
			if capVal, ok := toFloat(vitals["fuel_capacity"]); ok && capVal > 0 && fuel/capVal < 0.15 {
				activeAlerts["fuel_low"] = true
			}
		}
		if hp, ok := toFloat(vitals["hull_hp"]); ok && hp > 0 {
			if dmg, ok := toFloat(vitals["hull_damage"]); ok && dmg/hp >= 0.25 {
				activeAlerts["hull_damaged"] = true
			}
		}
	}
	tempState := ""
	if temp != nil {
		tempState, _ = temp["state"].(string)
		if tempState == "overheated" || tempState == "critical" {
			activeAlerts["heat_warning"] = true
		}
	}
	shellCond := ""
	if shell != nil {
		shellCond, _ = shell["condition"].(string)
		if shellCond == "Degraded" || shellCond == "Critical" {
			activeAlerts["shell_degraded"] = true
		}
	}
	hostiles := 0
	if shipsMap != nil {
		if list, ok := shipsMap["ships"].([]any); ok {
			for _, item := range list {
				if sm, ok := item.(map[string]any); ok {
					h, _ := sm["hostile"].(bool)
					npc, _ := sm["is_npc"].(bool)
					disp, _ := sm["disposition"].(string)
					if h || npc || disp == "hostile" || disp == "enemy" {
						hostiles++
					}
				}
			}
		}
	}
	if hostiles > 0 {
		activeAlerts["hostiles_on_grid"] = true
	}

	labels := map[string]string{
		"fuel_low":         fmt.Sprintf("%s fuel below 15%%", charName),
		"hull_damaged":     fmt.Sprintf("%s hull damage >= 25%%", charName),
		"heat_warning":     fmt.Sprintf("%s thermal state: %s", charName, tempState),
		"shell_degraded":   fmt.Sprintf("%s Shell condition: %s", charName, shellCond),
		"hostiles_on_grid": fmt.Sprintf("%s detected %d hostile(s) on grid", charName, hostiles),
	}

	for alert := range activeAlerts {
		if !prevAlerts[alert] {
			sev := "warn"
			if alert == "hull_damaged" || alert == "heat_warning" || alert == "hostiles_on_grid" {
				sev = "critical"
			}
			_ = c.db.RecordEvent(alert, sev, labels[alert], charID, charName, nil)
		}
	}

	c.mu.Lock()
	if sysID != "" {
		c.prevSystems[charID] = sysID
	}
	c.prevAlerts[charID] = activeAlerts
	c.mu.Unlock()
}

func (c *Collector) recordTelemetryEvent(charID, charName string, snapshot map[string]any) {
	ship, _ := snapshot["ship"].(map[string]any)
	vitals, _ := snapshot["vitals"].(map[string]any)
	temp, _ := snapshot["temperature"].(map[string]any)
	shell, _ := snapshot["shell"].(map[string]any)
	sysMap, _ := snapshot["system"].(map[string]any)
	viewMap, _ := snapshot["view"].(map[string]any)
	modsMap, _ := snapshot["modules"].(map[string]any)
	shipsMap, _ := snapshot["ships"].(map[string]any)
	respawnMap, _ := snapshot["respawn"].(map[string]any)

	sysName := ""
	if sysMap != nil {
		sysName, _ = sysMap["solar_system_name"].(string)
	}
	if sysName == "" {
		sysName, _ = snapshot["solar_system_id"].(string)
	}
	viewName := "unknown"
	if viewMap != nil {
		if v, ok := viewMap["view"].(string); ok && v != "" {
			viewName = v
		}
	}
	respawnState := "none"
	if respawnMap != nil {
		if rs, ok := respawnMap["phase"].(string); ok && rs != "" {
			respawnState = rs
		} else if rs, ok := respawnMap["state"].(string); ok && rs != "" {
			respawnState = rs
		}
	}

	inSpace := false
	shipName := "No Ship"
	speed := 0.0
	maxSpeed := 0.0
	if ship != nil {
		inSpace, _ = ship["in_space"].(bool)
		if sn, ok := ship["ship_name"].(string); ok && sn != "" {
			shipName = sn
		}
		speed, _ = toFloat(ship["speed"])
		maxSpeed, _ = toFloat(ship["max_speed"])
	}

	hullHP, _ := toFloat(vitals["hull_hp"])
	hullDmg, _ := toFloat(vitals["hull_damage"])
	fuel, _ := toFloat(vitals["fuel"])
	fuelCap, _ := toFloat(vitals["fuel_capacity"])
	capVal, _ := toFloat(vitals["capacitor"])
	capCap, _ := toFloat(vitals["capacitor_capacity"])
	pwrLoad, _ := toFloat(vitals["power_load"])
	pwrOut, _ := toFloat(vitals["power_output"])
	cargoUsed, _ := toFloat(vitals["cargo_used"])
	cargoCap, _ := toFloat(vitals["cargo_capacity"])
	scrambled, _ := vitals["warp_scrambled"].(bool)

	shipPowered := pwrOut > 0
	if modsMap != nil {
		if sp, ok := modsMap["ship_powered"].(bool); ok && sp {
			shipPowered = true
		}
	}

	tempInt, _ := toFloat(temp["internal"])
	tempState := ""
	if temp != nil {
		tempState, _ = temp["state"].(string)
	}

	shellCond := "--"
	shellVit := 0.0
	if shell != nil {
		if sc, ok := shell["condition"].(string); ok && sc != "" {
			shellCond = sc
		}
		shellVit, _ = toFloat(shell["vitality"])
	}

	shipsCount := 0
	if shipsMap != nil {
		if list, ok := shipsMap["ships"].([]any); ok {
			shipsCount = len(list)
		}
	}

	var summary string
	if !inSpace {
		summary = fmt.Sprintf("System %s | View %s | Respawn %s | Not in space", sysName, viewName, respawnState)
	} else {
		pwrLabel := "OFF"
		if shipPowered {
			pwrLabel = fmt.Sprintf("%.2f/%.2fMW", pwrLoad, pwrOut)
		}
		scramLabel := ""
		if scrambled {
			scramLabel = " | SCRAMBLED"
		}
		summary = fmt.Sprintf(
			"%s (%s) | View %s | Pwr %s | Hull %.0f/%.0f | Fuel %.1f/%.1f | Cap %.1f/%.1f | Cargo %.1f/%.1fm3 | Temp %.1fK %s | Shell %s %.0f%% | Spd %.1f/%.1fm/s | Grid %d%s",
			sysName, shipName, viewName, pwrLabel,
			hullHP-hullDmg, hullHP, fuel, fuelCap, capVal, capCap,
			cargoUsed, cargoCap, tempInt, tempState, shellCond, shellVit,
			speed, maxSpeed, shipsCount, scramLabel,
		)
	}

	payload := map[string]any{
		"system":         sysName,
		"ship":           shipName,
		"in_space":       inSpace,
		"view":           viewName,
		"respawn_state":  respawnState,
		"powered":        shipPowered,
		"hull_remaining": hullHP - hullDmg,
		"hull_hp":        hullHP,
		"fuel":           fuel,
		"fuel_capacity":  fuelCap,
		"capacitor":      capVal,
		"capacitor_cap":  capCap,
		"power_load":     pwrLoad,
		"power_output":   pwrOut,
		"cargo_used":     cargoUsed,
		"cargo_capacity": cargoCap,
		"temp_internal":  tempInt,
		"temp_state":     tempState,
		"shell_cond":     shellCond,
		"shell_vitality": shellVit,
		"speed":          speed,
		"max_speed":      maxSpeed,
		"warp_scrambled": scrambled,
		"ships_on_grid":  shipsCount,
	}
	_ = c.db.RecordEvent("telemetry", "info", summary, charID, charName, payload)
}
