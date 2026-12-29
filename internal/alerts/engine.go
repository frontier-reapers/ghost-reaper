package alerts

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"ghost-reaper/internal/db"
)

const (
	defaultAckTTL        = 180 * time.Second
	maxAckTTL            = 600 * time.Second
	steerDebounceWindow  = 75 * time.Second
	steerSettlingWindow  = 20 * time.Second
	sunlightSustainDur   = 10 * time.Second
	strainSustainDur     = 10 * time.Second
	strainImmediateGrace = 0.15
	shellClearHystDur    = 6 * time.Second
	combatClearHystDur   = 10 * time.Second
	fuelClearHystDur     = 6 * time.Second
	overloadClearHyst    = 6 * time.Second
	eventLatchTTL        = 25 * time.Second
	playerWarnRangeM     = 250000.0
	playerCloseRangeM    = 60000.0
	playerClosingRangeM  = 150000.0
	playerClosingMinMPS  = 25.0
	playerClosingMinDelt = 1000.0
)

type shipDistSample struct {
	dist float64
	at   time.Time
}

type steerStamp struct {
	tier string
	at   time.Time
}

type latchedEvent struct {
	tier   string
	title  string
	detail string
	at     time.Time
}

type charTracker struct {
	charID         string
	charName       string
	lastSnapshot   map[string]any
	active         map[string]ActiveAlert
	hotSince       map[string]time.Time
	clearSince     map[string]time.Time
	latched        map[string]latchedEvent
	prevHullDamage float64
	hasPrevHull    bool
	prevShipID     string
	prevSystemID   string
	prevShipDist   map[string]shipDistSample
	inDeath        bool
	acks           map[string]AckLease
	lastSteered          map[string]steerStamp
	lastSteerCompletedAt time.Time
	steerGen             uint64
	autoSteer            bool
	inFlightSteer        bool
	lastReflex     *ReflexResult
	armed          bool
	weapons        []string
	updatedAt      time.Time
}

// Engine evaluates telemetry snapshots and real-time events into tiered alerts,
// manages Ack/Release leases, triggers bounded Loop 1 reflexes, and dispatches
// coalesced steering commands to active agent runs.
type Engine struct {
	db             *db.MemoryDB
	publish        func(map[string]any)
	hasActiveRunFn func(charName string) bool
	steerFn        SteerFunc
	reflexFn       ReflexFunc
	nowFn          func() time.Time

	mu                 sync.Mutex
	chars              map[string]*charTracker
	persistedAutoSteer map[string]bool
}

// EngineConfig configures an Engine instance.
type EngineConfig struct {
	DB           *db.MemoryDB
	Publish      func(map[string]any)
	HasActiveRun func(charName string) bool
	Steer        SteerFunc
	Reflex       ReflexFunc
	NowFn        func() time.Time
}

// NewEngine constructs an alert Engine.
func NewEngine(cfg EngineConfig) *Engine {
	nowFn := cfg.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	persisted := map[string]bool{}
	if cfg.DB != nil {
		if loaded, err := cfg.DB.ListAlertAutoSteer(); err == nil && loaded != nil {
			persisted = loaded
		}
	}
	return &Engine{
		db:                 cfg.DB,
		publish:            cfg.Publish,
		hasActiveRunFn:     cfg.HasActiveRun,
		steerFn:            cfg.Steer,
		reflexFn:           cfg.Reflex,
		nowFn:              nowFn,
		chars:              map[string]*charTracker{},
		persistedAutoSteer: persisted,
	}
}

func (e *Engine) now() time.Time {
	return e.nowFn().UTC()
}

func (e *Engine) getOrCreateLocked(charID, charName string) *charTracker {
	if ct, ok := e.chars[charID]; ok {
		if charName != "" {
			ct.charName = charName
		}
		return ct
	}
	autoSteer := true
	if val, ok := e.persistedAutoSteer[charID]; ok {
		autoSteer = val
	}
	ct := &charTracker{
		charID:      charID,
		charName:    charName,
		active:      map[string]ActiveAlert{},
		hotSince:    map[string]time.Time{},
		clearSince:   map[string]time.Time{},
		latched:      map[string]latchedEvent{},
		prevShipDist: map[string]shipDistSample{},
		acks:         map[string]AckLease{},
		lastSteered: map[string]steerStamp{},
		autoSteer:   autoSteer,
	}
	e.chars[charID] = ct
	return ct
}

func (e *Engine) findTrackerLocked(identifier string) *charTracker {
	clean := strings.TrimSpace(identifier)
	if clean == "" {
		return nil
	}
	if ct, ok := e.chars[clean]; ok {
		return ct
	}
	low := strings.ToLower(clean)
	for _, ct := range e.chars {
		if strings.ToLower(strings.TrimSpace(ct.charName)) == low {
			return ct
		}
	}
	return nil
}

// HandleSnapshot evaluates a full character telemetry snapshot.
func (e *Engine) HandleSnapshot(charID, charName string, snapshot map[string]any) {
	charID = strings.TrimSpace(charID)
	charName = strings.TrimSpace(charName)
	if charID == "" || snapshot == nil {
		return
	}

	now := e.now()
	e.mu.Lock()
	ct := e.getOrCreateLocked(charID, charName)
	ct.lastSnapshot = snapshot
	e.evaluateLocked(ct, snapshot, now, "telemetry")
	e.mu.Unlock()
}

func clearCharacterAlertsLocked(ct *charTracker, now time.Time) bool {
	changed := len(ct.active) > 0 || len(ct.acks) > 0 || ct.lastReflex != nil
	ct.active = map[string]ActiveAlert{}
	ct.acks = map[string]AckLease{}
	ct.lastSteered = map[string]steerStamp{}
	ct.lastSteerCompletedAt = time.Time{}
	ct.steerGen++
	ct.hotSince = map[string]time.Time{}
	ct.clearSince = map[string]time.Time{}
	ct.latched = map[string]latchedEvent{}
	ct.prevShipDist = map[string]shipDistSample{}
	ct.hasPrevHull = false
	ct.prevHullDamage = 0
	ct.lastReflex = nil
	ct.updatedAt = now
	return changed
}

// HandleLiveEvent evaluates a real-time event from `ghostprotocol events`.
func (e *Engine) HandleLiveEvent(charID, charName string, ev LiveEvent) {
	charID = strings.TrimSpace(charID)
	charName = strings.TrimSpace(charName)
	evName := strings.ToLower(strings.TrimSpace(ev.Event))
	if charID == "" || evName == "" {
		return
	}

	now := e.now()
	e.mu.Lock()
	ct := e.getOrCreateLocked(charID, charName)

	switch evName {
	case "ship_lost", "death_screen", "respawn_map":
		ct.inDeath = true
		ct.lastSnapshot = nil
		changed := clearCharacterAlertsLocked(ct, now)
		if changed && e.publish != nil {
			state := snapshotCharStateLocked(ct)
			summary := e.summaryLocked()
			e.mu.Unlock()
			e.publish(map[string]any{
				"type":           "alerts_update",
				"character_id":   ct.charID,
				"character_name": ct.charName,
				"highest_tier":   state.HighestTier,
				"state":          state,
				"summary":        summary,
			})
			return
		}
		e.mu.Unlock()
		return
	}

	if ct.inDeath {
		e.mu.Unlock()
		return
	}

	snap := ct.lastSnapshot
	armed, _ := IsArmedForCombat(snap)

	switch evName {
	case "attacked_by":
		tier := TierRed
		if !armed {
			tier = TierBlack
		}
		attacker := strVal(ev.Payload["attacker_name"])
		if attacker == "" {
			attacker = strVal(ev.Payload["type_name"])
		}
		if attacker == "" {
			attacker = "hostile contact"
		}
		ct.latched[HazardCombat] = latchedEvent{
			tier:   tier,
			title:  "Under Attack",
			detail: fmt.Sprintf("Event attacked_by: %s", attacker),
			at:     now,
		}
		delete(ct.clearSince, HazardCombat)

	case "locked_by":
		locker := strVal(ev.Payload["name"])
		if locker == "" {
			locker = strVal(ev.Payload["type_name"])
		}
		if locker == "" {
			locker = "contact"
		}
		if existing, ok := ct.latched[HazardCombat]; !ok || TierRank(existing.tier) < TierRank(TierYellow) {
			ct.latched[HazardCombat] = latchedEvent{
				tier:   TierYellow,
				title:  "Targeted by Hostile",
				detail: fmt.Sprintf("Event locked_by: %s", locker),
				at:     now,
			}
		}
		delete(ct.clearSince, HazardCombat)

	case "hull_low":
		if hasHostileContext(snap, ct.latched[HazardCombat].at, now) {
			if existing, ok := ct.latched[HazardCombat]; !ok || TierRank(existing.tier) < TierRank(TierRed) {
				ct.latched[HazardCombat] = latchedEvent{
					tier:   TierRed,
					title:  "Hull Low Under Fire",
					detail: "Event hull_low received during combat",
					at:     now,
				}
			}
			delete(ct.clearSince, HazardCombat)
		}

	case "hull_critical":
		ct.latched[HazardCombat] = latchedEvent{
			tier:   TierBlack,
			title:  "Hull Critical",
			detail: "Event hull_critical triggered",
			at:     now,
		}
		delete(ct.clearSince, HazardCombat)

	case "fuel_low":
		ct.latched[HazardFuel] = latchedEvent{
			tier:   TierRed,
			title:  "Fuel Critical (<15%)",
			detail: "Event fuel_low triggered",
			at:     now,
		}
		delete(ct.clearSince, HazardFuel)

	case "status_effect_armed", "status_effect_triggered":
		eff := strings.ToLower(strings.TrimSpace(strVal(ev.Payload["effect"])))
		if eff == "" {
			eff = strings.ToLower(strings.TrimSpace(strVal(ev.Payload["key"])))
		}
		hazard := hazardForShellEffect(eff)
		if hazard != "" {
			tier := TierYellow
			if evName == "status_effect_triggered" {
				tier = TierBlack
			}
			if existing, ok := ct.latched[hazard]; !ok || TierRank(existing.tier) < TierRank(tier) {
				ct.latched[hazard] = latchedEvent{
					tier:   tier,
					title:  fmt.Sprintf("%s %s", titleWord(hazard), strings.TrimPrefix(evName, "status_effect_")),
					detail: fmt.Sprintf("Event %s (%s)", evName, eff),
					at:     now,
				}
			}
			delete(ct.clearSince, hazard)
		}

	case "status_effect_disarmed":
		eff := strings.ToLower(strings.TrimSpace(strVal(ev.Payload["effect"])))
		if eff == "" {
			eff = strings.ToLower(strings.TrimSpace(strVal(ev.Payload["key"])))
		}
		if hazard := hazardForShellEffect(eff); hazard != "" {
			delete(ct.latched, hazard)
			delete(ct.hotSince, hazard)
		}

	case "jumped":
		delete(ct.latched, HazardStrain)
		delete(ct.hotSince, HazardStrain)

	case "shell_injured":
		cause := strings.ToLower(strings.TrimSpace(strVal(ev.Payload["cause"])))
		if cause == "" {
			cause = strings.ToLower(strings.TrimSpace(strVal(ev.Payload["kind"])))
		}
		hazard := hazardForShellEffect(cause)
		if hazard == "" {
			hazard = HazardHeat
		}
		ct.latched[hazard] = latchedEvent{
			tier:   TierBlack,
			title:  fmt.Sprintf("Shell Injury (%s)", hazard),
			detail: fmt.Sprintf("Event shell_injured (%s)", cause),
			at:     now,
		}
		delete(ct.clearSince, hazard)

	case "game_message":
		kind := strings.ToLower(strings.TrimSpace(strVal(ev.Payload["kind"])))
		text := strings.TrimSpace(strVal(ev.Payload["text"]))
		if kind == "combat" && strings.Contains(strings.ToLower(text), " from ") {
			tier := TierRed
			if !armed {
				tier = TierBlack
			}
			ct.latched[HazardCombat] = latchedEvent{
				tier:   tier,
				title:  "Under Skill-Shot Fire",
				detail: "Combat log: " + text,
				at:     now,
			}
			delete(ct.clearSince, HazardCombat)
		}
	}

	e.evaluateLocked(ct, snap, now, "event")
	e.mu.Unlock()
}

func hasHostileContext(snap map[string]any, latchedAt, now time.Time) bool {
	if !latchedAt.IsZero() && now.Sub(latchedAt) <= eventLatchTTL {
		return true
	}
	if snap == nil {
		return false
	}
	shipsWrap, _ := snap["ships"].(map[string]any)
	list, _ := shipsWrap["ships"].([]any)
	for _, raw := range list {
		sm, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if att, _ := sm["attacking_me"].(bool); att {
			return true
		}
		if tgt, _ := sm["targeting_me"].(bool); tgt {
			return true
		}
	}
	return false
}

func hazardForShellEffect(eff string) string {
	switch eff {
	case "heat", "thermal":
		return HazardHeat
	case "temporal_drift", "strain", "temporal_strain", "phase_creep", "temporalization":
		return HazardStrain
	case "feralization", "corruption":
		return HazardCorruption
	default:
		return ""
	}
}

type candidateAlert struct {
	hazard    string
	tier      string
	title     string
	detail    string
	steerable bool
	source    string
	canClear  bool
	hystDur   time.Duration
}

func (e *Engine) evaluateLocked(ct *charTracker, snap map[string]any, now time.Time, source string) {
	// Prune expired acks and stale latched events.
	for haz, lease := range ct.acks {
		exp, err := time.Parse(time.RFC3339, lease.ExpiresAt)
		if err == nil && !now.Before(exp) {
			delete(ct.acks, haz)
		}
	}
	for haz, le := range ct.latched {
		if now.Sub(le.at) > eventLatchTTL {
			delete(ct.latched, haz)
		}
	}

	armed, weapons := IsArmedForCombat(snap)
	ct.armed = armed
	ct.weapons = weapons

	candidates, bypassHysteresis := e.computeCandidatesLocked(ct, snap, now, armed, source)

	prevActive := make(map[string]ActiveAlert, len(ct.active))
	for k, v := range ct.active {
		prevActive[k] = v
	}

	nextActive := map[string]ActiveAlert{}
	var newlyTriggered []ActiveAlert
	var stateChanged bool

	for _, cand := range candidates {
		prev, hadPrev := prevActive[cand.hazard]
		if cand.tier != TierNone {
			delete(ct.clearSince, cand.hazard)
			trigAt := now.Format(time.RFC3339)
			if hadPrev && prev.TriggeredAt != "" {
				trigAt = prev.TriggeredAt
			}
			alert := ActiveAlert{
				Hazard:      cand.hazard,
				Tier:        cand.tier,
				Title:       cand.title,
				Detail:      cand.detail,
				Skill:       SkillForHazard(cand.hazard),
				Steerable:   cand.steerable,
				TriggeredAt: trigAt,
				UpdatedAt:   now.Format(time.RFC3339),
				Source:      cand.source,
			}
			applyAckInfo(ct, &alert)
			nextActive[cand.hazard] = alert
			if !hadPrev || TierRank(cand.tier) > TierRank(prev.Tier) {
				newlyTriggered = append(newlyTriggered, alert)
				stateChanged = true
			} else if prev.Detail != alert.Detail || prev.Acked != alert.Acked || prev.Tier != alert.Tier {
				stateChanged = true
			}
			continue
		}

		// Candidate says safe/clear; apply hysteresis if previously active.
		if hadPrev {
			if !bypassHysteresis && cand.canClear {
				cs, ok := ct.clearSince[cand.hazard]
				if !ok {
					ct.clearSince[cand.hazard] = now
					cs = now
				}
				if now.Sub(cs) < cand.hystDur {
					// Hold previous alert until hysteresis window completes.
					held := prev
					held.UpdatedAt = now.Format(time.RFC3339)
					applyAckInfo(ct, &held)
					nextActive[cand.hazard] = held
					continue
				}
			}
			delete(ct.clearSince, cand.hazard)
			delete(ct.hotSince, cand.hazard)
			stateChanged = true
		} else {
			delete(ct.clearSince, cand.hazard)
		}
	}

	if len(prevActive) != len(nextActive) {
		stateChanged = true
	}
	ct.active = nextActive
	ct.updatedAt = now

	// Record DB events for new or escalated alerts, and sync ack status on existing alerts.
	for haz, al := range nextActive {
		applyAckInfo(ct, &al)
		nextActive[haz] = al
	}
	if e.db != nil {
		for _, al := range newlyTriggered {
			sev := "warn"
			if al.Tier == TierRed || al.Tier == TierBlack {
				sev = "critical"
			}
			_ = e.db.RecordEvent(
				fmt.Sprintf("alert_%s_%s", al.Tier, al.Hazard),
				sev,
				fmt.Sprintf("[%s ALERT] %s: %s (%s)", strings.ToUpper(al.Tier), ct.charName, al.Title, al.Detail),
				ct.charID,
				ct.charName,
				map[string]any{
					"hazard": al.Hazard,
					"tier":   al.Tier,
					"skill":  al.Skill,
					"acked":  al.Acked,
				},
			)
		}
	}

	// Check if we should dispatch a coalesced steering interrupt.
	e.maybeDispatchSteerLocked(ct, snap, now, armed, weapons)

	if stateChanged && e.publish != nil {
		state := snapshotCharStateLocked(ct)
		summary := e.summaryLocked()
		e.publish(map[string]any{
			"type":           "alerts_update",
			"character_id":   ct.charID,
			"character_name": ct.charName,
			"highest_tier":   state.HighestTier,
			"state":          state,
			"summary":        summary,
		})
	}
}

func applyAckInfo(ct *charTracker, alert *ActiveAlert) {
	if lease, ok := ct.acks[alert.Hazard]; ok {
		alert.Acked = true
		alert.AckBy = lease.By
		alert.AckNote = lease.Note
		alert.AckUntil = lease.ExpiresAt
		return
	}
	if lease, ok := ct.acks["all"]; ok {
		alert.Acked = true
		alert.AckBy = lease.By
		alert.AckNote = lease.Note
		alert.AckUntil = lease.ExpiresAt
	}
}

func (e *Engine) computeCandidatesLocked(ct *charTracker, snap map[string]any, now time.Time, armed bool, source string) ([]candidateAlert, bool) {
	ship, _ := snap["ship"].(map[string]any)
	vitals, _ := snap["vitals"].(map[string]any)
	temp, _ := snap["temperature"].(map[string]any)
	shell, _ := snap["shell"].(map[string]any)
	shipsWrap, _ := snap["ships"].(map[string]any)
	secWrap, _ := snap["sections"].(map[string]any)
	respawn, _ := snap["respawn"].(map[string]any)

	shipID := strVal(snap["ship_item_id"])
	if shipID == "" && ship != nil {
		shipID = strVal(ship["ship_item_id"])
		if shipID == "" {
			shipID = strVal(ship["item_id"])
		}
	}
	shipChanged := shipID != "" && ct.prevShipID != "" && shipID != ct.prevShipID
	if shipID != "" && shipID != ct.prevShipID {
		ct.prevShipID = shipID
		ct.hasPrevHull = false
		ct.prevHullDamage = 0
	}

	// Reset hull delta and stale ack/debounce leases whenever a new ship spawns or respawn enters death/selection.
	respPhase := ""
	if respawn != nil {
		respPhase = strings.ToLower(strings.TrimSpace(strVal(respawn["phase"])))
		if respPhase == "" {
			respPhase = strings.ToLower(strings.TrimSpace(strVal(respawn["state"])))
		}
	}

	sysID := strVal(snap["solar_system_id"])
	if sysID == "" && ship != nil {
		sysID = strVal(ship["solar_system_id"])
	}
	if sysID != "" && sysID != ct.prevSystemID {
		if ct.prevSystemID != "" {
			delete(ct.latched, HazardStrain)
			delete(ct.hotSince, HazardStrain)
			ct.prevShipDist = map[string]shipDistSample{}
		}
		ct.prevSystemID = sysID
	}

	// CLIENT HUNG (non-steerable dashboard alert)
	hungCand := candidateAlert{hazard: HazardClientHung, steerable: false, canClear: true, source: source}
	if hung, _ := snap["client_hung"].(bool); hung {
		hungCand.tier = TierRed
		hungCand.title = "Client Unresponsive"
		hungCand.detail = "game_tick_at stalled behind heartbeat (>15s)"
	}

	inSpace := true
	if ship != nil {
		if v, ok := ship["in_space"].(bool); ok {
			inSpace = v
		}
		if b, _ := ship["berthed"].(bool); b {
			inSpace = false
		}
	}
	if snap == nil {
		inSpace = true
	}

	vitality := 100.0
	vitVal, hasVitality := 0.0, false
	if shell != nil {
		if v, ok := toFloat(shell["vitality"]); ok {
			vitality = v
			vitVal = v
			hasVitality = true
		}
	}

	inRespawn := (respPhase != "" && respPhase != "none") ||
		(hasVitality && vitVal <= 0) ||
		(ct.inDeath && shipID == "" && !inSpace)
	if inRespawn {
		ct.inDeath = true
		ct.acks = map[string]AckLease{}
		ct.lastSteered = map[string]steerStamp{}
		ct.lastSteerCompletedAt = time.Time{}
		ct.steerGen++
		ct.hotSince = map[string]time.Time{}
		ct.clearSince = map[string]time.Time{}
		ct.latched = map[string]latchedEvent{}
		ct.prevShipDist = map[string]shipDistSample{}
		ct.hasPrevHull = false
		ct.prevHullDamage = 0
		ct.lastReflex = nil
		return []candidateAlert{
			{hazard: HazardHeat, steerable: true, canClear: true, hystDur: 0, source: source},
			{hazard: HazardStrain, steerable: true, canClear: true, hystDur: 0, source: source},
			{hazard: HazardCorruption, steerable: true, canClear: true, hystDur: 0, source: source},
			{hazard: HazardCombat, steerable: true, canClear: true, hystDur: 0, source: source},
			{hazard: HazardFuel, steerable: true, canClear: true, hystDur: 0, source: source},
			{hazard: HazardOverload, steerable: true, canClear: true, hystDur: 0, source: source},
			hungCand,
		}, true
	}

	bypassHysteresis := false
	if ct.inDeath || shipChanged {
		ct.inDeath = false
		bypassHysteresis = true
		ct.acks = map[string]AckLease{}
		ct.lastSteered = map[string]steerStamp{}
		ct.lastSteerCompletedAt = time.Time{}
		ct.steerGen++
		ct.hotSince = map[string]time.Time{}
		ct.clearSince = map[string]time.Time{}
		ct.latched = map[string]latchedEvent{}
		ct.prevShipDist = map[string]shipDistSample{}
		ct.hasPrevHull = false
		ct.prevHullDamage = 0
		ct.lastReflex = nil
	}

	// 1. HEAT
	heatCand := e.evalHeatLocked(ct, temp, shell, vitality, inSpace, now, source)

	// 2. STRAIN (temporal_drift)
	strainCand := e.evalShellEffectLocked(ct, HazardStrain, "Temporal Strain", "temporal_drift", shell, vitality, now, source)

	// 3. CORRUPTION (feralization)
	corrCand := e.evalShellEffectLocked(ct, HazardCorruption, "Shell Corruption", "feralization", shell, vitality, now, source)

	// 4. COMBAT
	combatCand := e.evalCombatLocked(ct, shipID, vitals, shipsWrap, inSpace, armed, isDisplacementShieldActive(snap), now, source)

	// 5. FUEL
	fuelCand := e.evalFuelLocked(ct, vitals, inSpace, now, source)

	// 6. SECTION OVERLOAD
	overloadCand := e.evalOverloadLocked(secWrap, source)

	return []candidateAlert{heatCand, strainCand, corrCand, combatCand, fuelCand, overloadCand, hungCand}, bypassHysteresis
}

func (e *Engine) evalHeatLocked(ct *charTracker, temp, shell map[string]any, vitality float64, inSpace bool, now time.Time, source string) candidateAlert {
	cand := candidateAlert{
		hazard:    HazardHeat,
		steerable: true,
		canClear:  true,
		hystDur:   shellClearHystDur,
		source:    source,
	}
	eff := findShellEffect(shell, "heat")
	armed, _ := eff["armed"].(bool)
	triggered, _ := eff["triggered"].(bool)
	immune, _ := eff["immune"].(bool)
	grace, _ := toFloat(eff["grace"])

	if immune {
		delete(ct.hotSince, HazardHeat)
		delete(ct.latched, HazardHeat)
		cand.hystDur = 0
		return cand
	}

	extTemp, hasExt := toFloat(temp["external"])
	intTemp, hasInt := toFloat(temp["internal"])
	overheatAt, hasOH := toFloat(temp["overheat_at"])
	if !hasOH || overheatAt <= 0 {
		overheatAt = 500.0
	}

	latched, hasLatched := ct.latched[HazardHeat]

	if !inSpace && !armed && !triggered && !hasLatched {
		delete(ct.hotSince, HazardHeat)
		return cand
	}

	// Sustained external exposure tracking (avoids interrupting brief transit spikes).
	if hasExt && extTemp >= overheatAt {
		if _, ok := ct.hotSince[HazardHeat]; !ok {
			ct.hotSince[HazardHeat] = now
		}
	} else {
		delete(ct.hotSince, HazardHeat)
	}

	effectiveArmed := armed && (grace > 0 || (!hasInt && !hasExt) || (hasInt && intTemp >= overheatAt-20.0) || (hasExt && extTemp >= overheatAt-20.0))

	switch {
	case triggered || (hasLatched && latched.tier == TierBlack) || (hasInt && intTemp >= 1000.0) || (effectiveArmed && vitality < 50.0):
		cand.tier = TierBlack
		cand.title = "Critical Thermal Injury"
		cand.detail = fmt.Sprintf("int=%.0fK ext=%.0fK limit=%.0fK grace=%.2f vit=%.0f%%", intTemp, extTemp, overheatAt, grace, vitality)
	case (effectiveArmed && grace >= 0.50) || (hasInt && intTemp >= overheatAt):
		cand.tier = TierRed
		cand.title = "Ship Overheating"
		cand.detail = fmt.Sprintf("int=%.0fK ext=%.0fK limit=%.0fK grace=%.2f", intTemp, extTemp, overheatAt, grace)
	case effectiveArmed || (hasLatched && latched.tier == TierYellow) || (hasExt && extTemp >= overheatAt && now.Sub(ct.hotSince[HazardHeat]) >= sunlightSustainDur):
		cand.tier = TierYellow
		cand.title = "Thermal Exposure Warning"
		cand.detail = fmt.Sprintf("int=%.0fK ext=%.0fK limit=%.0fK grace=%.2f", intTemp, extTemp, overheatAt, grace)
	}

	// Hold hysteresis only once truly cool (< overheatAt - 20).
	if cand.tier == TierNone {
		if (hasInt && intTemp >= overheatAt-20.0) || (hasExt && extTemp >= overheatAt-20.0) {
			cand.canClear = false
		}
	}
	return cand
}

func (e *Engine) evalShellEffectLocked(ct *charTracker, hazard, label, effectKey string, shell map[string]any, vitality float64, now time.Time, source string) candidateAlert {
	cand := candidateAlert{
		hazard:    hazard,
		steerable: true,
		canClear:  true,
		hystDur:   shellClearHystDur,
		source:    source,
	}
	eff := findShellEffect(shell, effectKey)
	armed, _ := eff["armed"].(bool)
	triggered, _ := eff["triggered"].(bool)
	immune, _ := eff["immune"].(bool)
	grace, _ := toFloat(eff["grace"])

	if immune {
		delete(ct.latched, hazard)
		cand.hystDur = 0
		return cand
	}

	latched, hasLatched := ct.latched[hazard]
	if hazard == HazardStrain {
		if source == "telemetry" && shell != nil && !armed && !triggered && hasLatched && latched.tier == TierYellow {
			delete(ct.latched, HazardStrain)
			delete(ct.hotSince, HazardStrain)
			hasLatched = false
		}
		if armed || (hasLatched && latched.tier == TierYellow) {
			if _, ok := ct.hotSince[HazardStrain]; !ok {
				ct.hotSince[HazardStrain] = now
			}
		} else {
			delete(ct.hotSince, HazardStrain)
		}
	}

	switch {
	case triggered || (hasLatched && latched.tier == TierBlack) || (armed && vitality < 50.0):
		cand.tier = TierBlack
		cand.title = label + " Critical"
		cand.detail = fmt.Sprintf("effect=%s triggered=%v grace=%.2f vit=%.0f%%", effectKey, triggered, grace, vitality)
	case armed && grace >= 0.50 || (hasLatched && latched.tier == TierRed):
		cand.tier = TierRed
		cand.title = label + " High"
		cand.detail = fmt.Sprintf("effect=%s armed=%v grace=%.2f", effectKey, armed, grace)
	case hazard == HazardStrain:
		sustained := false
		if since, ok := ct.hotSince[HazardStrain]; ok {
			sustained = now.Sub(since) >= strainSustainDur
		}
		if (armed && grace >= strainImmediateGrace) || ((armed || (hasLatched && latched.tier == TierYellow)) && sustained) {
			cand.tier = TierYellow
			cand.title = label + " Armed"
			cand.detail = fmt.Sprintf("effect=%s armed=%v grace=%.2f", effectKey, armed, grace)
		}
	case armed || hasLatched:
		cand.tier = TierYellow
		cand.title = label + " Armed"
		cand.detail = fmt.Sprintf("effect=%s armed=%v grace=%.2f", effectKey, armed, grace)
	}
	return cand
}

func isDisplacementShieldActive(snap map[string]any) bool {
	if snap == nil {
		return false
	}
	modsWrap, _ := snap["modules"].(map[string]any)
	mods, _ := modsWrap["modules"].([]any)
	for _, raw := range mods {
		sm, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if strings.Contains(strings.ToLower(strVal(sm["type_name"])), "displacement shield") {
			if act, _ := sm["active"].(bool); act {
				return true
			}
		}
	}
	return false
}

func isUnknownPilotedPlayer(sm map[string]any, charID, charName string) bool {
	if sm == nil {
		return false
	}
	if npc, _ := sm["npc"].(bool); npc {
		return false
	}
	if npc, _ := sm["is_npc"].(bool); npc {
		return false
	}
	iff := strings.ToLower(strings.TrimSpace(strVal(sm["iff"])))
	if iff == "friendly" {
		return false
	}
	ownerID := strings.TrimSpace(strVal(sm["owner_id"]))
	pilotID := strings.TrimSpace(strVal(sm["pilot_id"]))
	ownerName := strings.TrimSpace(strVal(sm["owner_name"]))
	pilotName := strings.TrimSpace(strVal(sm["pilot_name"]))

	if charID != "" && charID != "0" && (ownerID == charID || pilotID == charID) {
		return false
	}
	lowChar := strings.ToLower(strings.TrimSpace(charName))
	if lowChar != "" && (strings.ToLower(ownerName) == lowChar || strings.ToLower(pilotName) == lowChar) {
		return false
	}
	// Cycle 8 `list_ships` only populates `speed` for your own ships.
	if sm["speed"] != nil && ownerID != "" && ownerID != "0" {
		return false
	}
	if iff == "unfriendly" {
		return true
	}
	return pilotName != "" || (pilotID != "" && pilotID != "0")
}

func (e *Engine) evalCombatLocked(ct *charTracker, shipID string, vitals, shipsWrap map[string]any, inSpace, armed, dsActive bool, now time.Time, source string) candidateAlert {
	cand := candidateAlert{
		hazard:    HazardCombat,
		steerable: true,
		canClear:  true,
		hystDur:   combatClearHystDur,
		source:    source,
	}

	hullHP, _ := toFloat(vitals["hull_hp"])
	hullDmg, hasHullDmg := toFloat(vitals["hull_damage"])

	deltaHull := 0.0
	if shipID != "" && shipID != ct.prevShipID {
		ct.prevShipID = shipID
		ct.hasPrevHull = false
		ct.prevHullDamage = 0
		ct.prevShipDist = map[string]shipDistSample{}
		delete(ct.latched, HazardCombat)
	}
	if hasHullDmg {
		if ct.hasPrevHull && hullDmg > ct.prevHullDamage {
			deltaHull = hullDmg - ct.prevHullDamage
		}
		ct.prevHullDamage = hullDmg
		ct.hasPrevHull = true
	}

	if !inSpace {
		delete(ct.latched, HazardCombat)
		return cand
	}

	if ct.prevShipDist == nil {
		ct.prevShipDist = map[string]shipDistSample{}
	}

	var (
		attackingCount    int
		targetingCount    int
		closeHostiles     int
		heavyTargeting    int
		playerDangerCount int
		playerWarnCount   int
		threatNames       []string
	)
	seenPlayers := map[string]bool{}
	inCrecheSafeGrid := false
	if shipsWrap != nil {
		if list, ok := shipsWrap["ships"].([]any); ok {
			for _, raw := range list {
				sm, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				att, _ := sm["attacking_me"].(bool)
				tgt, _ := sm["targeting_me"].(bool)
				npc, _ := sm["npc"].(bool)
				if !npc {
					npc, _ = sm["is_npc"].(bool)
				}
				if npc && !att && !tgt && strings.Contains(strings.ToLower(strVal(sm["type_name"])), "silphid guard") {
					inCrecheSafeGrid = true
					break
				}
			}
			for _, raw := range list {
				sm, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				att, _ := sm["attacking_me"].(bool)
				tgt, _ := sm["targeting_me"].(bool)
				npc, _ := sm["npc"].(bool)
				if !npc {
					npc, _ = sm["is_npc"].(bool)
				}
				tname := strVal(sm["type_name"])
				lowName := strings.ToLower(tname)
				dist, hasDist := toFloat(sm["distance"])
				iff := strings.ToLower(strings.TrimSpace(strVal(sm["iff"])))

				if !att && !tgt && isUnknownPilotedPlayer(sm, ct.charID, ct.charName) {
					if inCrecheSafeGrid && iff != "unfriendly" {
						continue
					}
					bid := strings.TrimSpace(strVal(sm["ball_id"]))
					closing := false
					rate := 0.0
					if bid != "" {
						seenPlayers[bid] = true
						if prev, ok := ct.prevShipDist[bid]; ok && hasDist {
							dt := now.Sub(prev.at).Seconds()
							if dt >= 0.5 && dt <= 30.0 {
								delta := prev.dist - dist
								rate = delta / dt
								if delta >= playerClosingMinDelt && rate >= playerClosingMinMPS {
									closing = true
								}
							}
						}
						if hasDist {
							ct.prevShipDist[bid] = shipDistSample{dist: dist, at: now}
						}
					}
					isDanger := (hasDist && dist < playerCloseRangeM) ||
						(hasDist && dist < playerClosingRangeM && closing) ||
						(iff == "unfriendly" && hasDist && dist < playerCloseRangeM)
					isWarn := (hasDist && dist < playerWarnRangeM) || iff == "unfriendly"
					if isDanger || isWarn {
						if isDanger {
							playerDangerCount++
						} else {
							playerWarnCount++
						}
						pilot := strings.TrimSpace(strVal(sm["pilot_name"]))
						if pilot == "" {
							pilot = "unknown"
						}
						if len(threatNames) < 3 {
							lbl := fmt.Sprintf("PLAYER:%s (%.0fkm", pilot, dist/1000.0)
							if closing {
								lbl += fmt.Sprintf(", closing -%.0fm/s", rate)
							}
							lbl += ")"
							threatNames = append(threatNames, lbl)
						}
					}
					continue
				}

				isPassiveType := strings.Contains(lowName, "conservator drone miner") ||
					strings.Contains(lowName, "frail mycena") ||
					strings.Contains(lowName, "silphid guard")
				if !att && !tgt {
					if !npc || isPassiveType {
						continue
					}
					if hasDist && dist >= 35000.0 {
						continue
					}
				}

				if att {
					attackingCount++
				}
				if tgt {
					targetingCount++
				}
				if !att && !tgt {
					closeHostiles++
				}
				if (att || tgt) && strings.Contains(lowName, "armilla") {
					heavyTargeting++
				}
				if tname != "" && len(threatNames) < 3 {
					threatNames = append(threatNames, tname)
				}
			}
		}
	}
	for bid := range ct.prevShipDist {
		if !seenPlayers[bid] {
			delete(ct.prevShipDist, bid)
		}
	}

	hullRatio := 1.0
	if hullHP > 0 {
		hullRatio = (hullHP - hullDmg) / hullHP
	}

	latched, hasLatched := ct.latched[HazardCombat]
	underActiveThreat := attackingCount > 0 || targetingCount > 0 || closeHostiles > 0 || deltaHull > 0 || playerDangerCount > 0 || playerWarnCount > 0

	switch {
	case (hasLatched && latched.tier == TierBlack) ||
		(hullHP > 0 && hullRatio <= 0.50 && (attackingCount > 0 || targetingCount > 0 || deltaHull > 0)) ||
		heavyTargeting >= 2 ||
		(!armed && (attackingCount > 0 || deltaHull > 0)):
		cand.tier = TierBlack
		if !armed {
			cand.title = "Unarmed Under Attack"
		} else if heavyTargeting >= 2 {
			cand.title = "Heavy Hostile Pack"
		} else {
			cand.title = "Critical Hull Under Fire"
		}
		cand.detail = formatCombatDetail(attackingCount, targetingCount, closeHostiles+playerDangerCount+playerWarnCount, deltaHull, hullHP-hullDmg, hullHP, armed, threatNames)

	case (hasLatched && latched.tier == TierRed) || attackingCount > 0 || deltaHull > 0:
		cand.tier = TierRed
		cand.title = "Under Hostile Fire"
		cand.detail = formatCombatDetail(attackingCount, targetingCount, closeHostiles+playerDangerCount+playerWarnCount, deltaHull, hullHP-hullDmg, hullHP, armed, threatNames)

	case playerDangerCount > 0 && !dsActive:
		cand.tier = TierRed
		cand.title = "Player Closing In"
		cand.detail = formatCombatDetail(attackingCount, targetingCount, closeHostiles+playerDangerCount+playerWarnCount, deltaHull, hullHP-hullDmg, hullHP, armed, threatNames)

	case (hasLatched && latched.tier == TierYellow) || targetingCount > 0 || closeHostiles > 0 || (playerDangerCount > 0 && dsActive) || playerWarnCount > 0:
		cand.tier = TierYellow
		if targetingCount == 0 && closeHostiles == 0 && (playerDangerCount > 0 || playerWarnCount > 0) {
			cand.title = "Player Contact Warning"
		} else {
			cand.title = "Hostile Contact Warning"
		}
		cand.detail = formatCombatDetail(attackingCount, targetingCount, closeHostiles+playerDangerCount+playerWarnCount, deltaHull, hullHP-hullDmg, hullHP, armed, threatNames)
	}

	if cand.tier != TierNone && hasLatched && attackingCount == 0 && targetingCount == 0 && closeHostiles == 0 && deltaHull == 0 && playerDangerCount == 0 && playerWarnCount == 0 && latched.detail != "" {
		cand.detail += " (" + latched.detail + ")"
	}
	if underActiveThreat {
		cand.canClear = false
	}
	return cand
}

func formatCombatDetail(att, tgt, closeH int, deltaHull, hullRem, hullHP float64, armed bool, names []string) string {
	armLabel := "ARMED"
	if !armed {
		armLabel = "UNARMED"
	}
	who := ""
	if len(names) > 0 {
		who = " [" + strings.Join(names, ", ") + "]"
	}
	return fmt.Sprintf("%s · atk=%d tgt=%d close=%d +dmg=%.0f hull=%.0f/%.0f%s", armLabel, att, tgt, closeH, deltaHull, hullRem, hullHP, who)
}

func (e *Engine) evalFuelLocked(ct *charTracker, vitals map[string]any, inSpace bool, now time.Time, source string) candidateAlert {
	cand := candidateAlert{
		hazard:    HazardFuel,
		steerable: true,
		canClear:  true,
		hystDur:   fuelClearHystDur,
		source:    source,
	}
	fuel, okF := toFloat(vitals["fuel"])
	capVal, okC := toFloat(vitals["fuel_capacity"])
	latched, hasLatched := ct.latched[HazardFuel]

	if !okF || !okC || capVal <= 0 {
		if hasLatched {
			cand.tier = latched.tier
			cand.title = latched.title
			cand.detail = latched.detail
		}
		return cand
	}

	ratio := fuel / capVal
	switch {
	case fuel <= 0.0 || ratio < 0.05:
		cand.tier = TierBlack
		cand.title = "Fuel Exhausted"
		cand.detail = fmt.Sprintf("%.1f / %.1f (%.1f%%)", fuel, capVal, ratio*100)
	case ratio < 0.15 || hasLatched:
		cand.tier = TierRed
		cand.title = "Fuel Critical (<15%)"
		cand.detail = fmt.Sprintf("%.1f / %.1f (%.1f%%)", fuel, capVal, ratio*100)
	case ratio < 0.35 && inSpace:
		cand.tier = TierYellow
		cand.title = "Fuel Low (<35%)"
		cand.detail = fmt.Sprintf("%.1f / %.1f (%.1f%%)", fuel, capVal, ratio*100)
	}
	if cand.tier == TierNone && ratio < 0.40 {
		cand.canClear = false
	}
	return cand
}

func (e *Engine) evalOverloadLocked(secWrap map[string]any, source string) candidateAlert {
	cand := candidateAlert{
		hazard:    HazardOverload,
		steerable: true,
		canClear:  true,
		hystDur:   overloadClearHyst,
		source:    source,
	}
	if secWrap == nil {
		return cand
	}
	secList, _ := secWrap["sections"].([]any)
	maxRatio := 0.0
	hasMark := false
	for _, raw := range secList {
		sm, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if mark := strings.TrimSpace(strVal(sm["load_mark"])); mark != "" {
			hasMark = true
		}
		loadT, okL := toFloat(sm["load_t"])
		limitT, okLim := toFloat(sm["limit_t"])
		if okL && okLim && limitT > 0 {
			if r := loadT / limitT; r > maxRatio {
				maxRatio = r
			}
		}
	}
	switch {
	case hasMark || maxRatio >= 1.0:
		cand.tier = TierRed
		cand.title = "Section Load Exceeded"
		cand.detail = fmt.Sprintf("max_load=%.0f%% mark=%v", maxRatio*100, hasMark)
	case maxRatio >= 0.90:
		cand.tier = TierYellow
		cand.title = "Section Load High (>=90%)"
		cand.detail = fmt.Sprintf("max_load=%.0f%%", maxRatio*100)
	}
	if cand.tier == TierNone && maxRatio >= 0.85 {
		cand.canClear = false
	}
	return cand
}

func (e *Engine) maybeDispatchSteerLocked(ct *charTracker, snap map[string]any, now time.Time, armed bool, weapons []string) {
	if !ct.autoSteer || ct.inFlightSteer || e.steerFn == nil || e.hasActiveRunFn == nil {
		return
	}
	if !e.hasActiveRunFn(ct.charName) {
		return
	}

	var allSteerable []ActiveAlert
	var eligible []ActiveAlert
	hasUrgentEscalation := false
	for _, al := range ct.active {
		if !al.Steerable {
			continue
		}
		allSteerable = append(allSteerable, al)
		// Q3: If acked, do NOT escalate or re-interrupt!
		if al.Acked {
			continue
		}
		prevStamp, hadStamp := ct.lastSteered[al.Hazard]
		if hadStamp {
			if now.Sub(prevStamp.at) < steerDebounceWindow && TierRank(al.Tier) <= TierRank(prevStamp.tier) {
				continue
			}
		}
		if TierRank(al.Tier) >= TierRank(TierRed) && (!hadStamp || TierRank(al.Tier) > TierRank(prevStamp.tier)) {
			hasUrgentEscalation = true
		}
		eligible = append(eligible, al)
	}
	if len(eligible) == 0 {
		return
	}
	if !hasUrgentEscalation && !ct.lastSteerCompletedAt.IsZero() && now.Sub(ct.lastSteerCompletedAt) < steerSettlingWindow {
		return
	}

	sortAlerts(allSteerable)
	sortAlerts(eligible)
	highestTier := allSteerable[0].Tier
	eligibleHighestTier := eligible[0].Tier
	steeredHazards := make(map[string]string, len(allSteerable))
	for _, al := range allSteerable {
		if al.Acked {
			continue
		}
		ct.lastSteered[al.Hazard] = steerStamp{tier: al.Tier, at: now}
		steeredHazards[al.Hazard] = al.Tier
	}

	ct.inFlightSteer = true
	gen := ct.steerGen
	charID := ct.charID
	charName := ct.charName
	needsReflex := TierRank(eligibleHighestTier) >= TierRank(TierRed) && e.reflexFn != nil
	snapCopy := snap
	weaponsCopy := append([]string(nil), weapons...)
	eligibleCopy := append([]ActiveAlert(nil), eligible...)
	allSteerableCopy := append([]ActiveAlert(nil), allSteerable...)

	go func() {
		var steerErr error
		defer func() {
			completedAt := e.now()
			e.mu.Lock()
			if tracker, ok := e.chars[charID]; ok {
				tracker.inFlightSteer = false
				if steerErr == nil && tracker.steerGen == gen {
					tracker.lastSteerCompletedAt = completedAt
					for haz, tier := range steeredHazards {
						if existing, ok := tracker.lastSteered[haz]; ok {
							bestTier := tier
							if TierRank(existing.tier) > TierRank(bestTier) {
								bestTier = existing.tier
							}
							tracker.lastSteered[haz] = steerStamp{tier: bestTier, at: completedAt}
						}
					}
				}
			}
			e.mu.Unlock()
		}()

		var reflexSummary string
		var runReflexFn func(ctx context.Context) (string, error)
		if needsReflex {
			runReflexFn = func(ctx context.Context) (string, error) {
				var reflexAlerts []ActiveAlert
				reflexTier := TierNone
				e.mu.Lock()
				if tracker, ok := e.chars[charID]; ok {
					for _, al := range eligibleCopy {
						cp := al
						applyAckInfo(tracker, &cp)
						if cp.Acked {
							continue
						}
						reflexAlerts = append(reflexAlerts, cp)
						if TierRank(cp.Tier) > TierRank(reflexTier) {
							reflexTier = cp.Tier
						}
					}
				}
				e.mu.Unlock()
				if len(reflexAlerts) == 0 {
					reflexSummary = "Reflex skipped: alert already acknowledged."
					return reflexSummary, nil
				}
				res := e.reflexFn(ctx, ReflexRequest{
					CharacterID:   charID,
					CharacterName: charName,
					HighestTier:   reflexTier,
					Alerts:        reflexAlerts,
					Snapshot:      snapCopy,
					Armed:         armed,
					Weapons:       weaponsCopy,
				})
				e.mu.Lock()
				if tracker, ok := e.chars[charID]; ok {
					cp := res
					tracker.lastReflex = &cp
					if e.publish != nil {
						state := snapshotCharStateLocked(tracker)
						e.publish(map[string]any{
							"type":           "alerts_update",
							"character_id":   charID,
							"character_name": charName,
							"highest_tier":   state.HighestTier,
							"state":          state,
							"summary":        e.summaryLocked(),
						})
					}
				}
				e.mu.Unlock()
				reflexSummary = res.Summary
				return res.Summary, nil
			}
		}

		summaryLine := buildShortSummary(highestTier, allSteerableCopy)
		prompt := BuildSteeringPrompt(charName, highestTier, allSteerableCopy, armed, weaponsCopy, reflexSummary)
		steerErr = e.steerFn(SteerDispatch{
			CharacterID:   charID,
			CharacterName: charName,
			HighestTier:   highestTier,
			Summary:       summaryLine,
			Prompt:        prompt,
			Alerts:        allSteerableCopy,
			RunReflex:     runReflexFn,
		})
	}()
}

func buildShortSummary(highestTier string, alerts []ActiveAlert) string {
	parts := make([]string, 0, len(alerts))
	for _, a := range alerts {
		parts = append(parts, a.Hazard+"("+a.Tier+")")
	}
	return fmt.Sprintf("%s: %s", strings.ToUpper(highestTier), strings.Join(parts, ", "))
}

// BuildSteeringPrompt builds the coalesced steering instruction injected into the resumed agent turn.
func BuildSteeringPrompt(charName, highestTier string, alerts []ActiveAlert, armed bool, weapons []string, reflexSummary string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## IMPERATIVE %s ALERT STEERING — %s\n\n", strings.ToUpper(highestTier), charName)
	b.WriteString("Your previous turn was interrupted by Ghost Reaper's imperative safety monitor.\n\n")
	b.WriteString("### Active Hazards (Highest Priority First)\n")

	skills := map[string]bool{}
	hasHeat := false
	hasCombat := false
	for _, a := range alerts {
		ackNote := ""
		if a.Acked {
			ackNote = " [ACKED]"
		}
		skillNote := ""
		if a.Skill != "" {
			skills[a.Skill] = true
			skillNote = fmt.Sprintf(" -> **Follow skill `.agents/skills/%s/SKILL.md`**", a.Skill)
		}
		fmt.Fprintf(&b, "- **[%s] %s** (`%s`)%s: %s%s\n", strings.ToUpper(a.Tier), a.Title, a.Hazard, ackNote, a.Detail, skillNote)
		if a.Hazard == HazardHeat {
			hasHeat = true
		}
		if a.Hazard == HazardCombat {
			hasCombat = true
		}
	}

	b.WriteString("\n### Tactical Guidance & Mandatory Rules\n")
	if hasHeat && hasCombat {
		b.WriteString("- **COMPOUND HAZARD (Heat + Combat):** You cannot safely fight while overheated. Prioritize cooling down (move into rock/dock shade or apply `Thermal Salve`) before returning fire or clearing the grid.\n")
	}
	if hasCombat {
		if armed {
			fmt.Fprintf(&b, "- **Combat Armed (%s):** Bias toward aggression once thermal state is safe — finish off hostiles or kite/split large packs using `.agents/skills/combat/SKILL.md`.\n", strings.Join(weapons, ", "))
		} else {
			skills["storage"] = true
			b.WriteString("- **UNARMED UNDER THREAT:** No online combat weapon is fitted/powered. Flee/break contact immediately, re-arm from your spares cache (`.agents/skills/storage/SKILL.md` + `.agents/skills/combat/SKILL.md`), and return to clear the grid.\n")
		}
	}
	if len(skills) > 0 {
		skillList := make([]string, 0, len(skills))
		for s := range skills {
			skillList = append(skillList, "`"+s+"`")
		}
		sort.Strings(skillList)
		fmt.Fprintf(&b, "- Read and execute the named skill(s): %s.\n", strings.Join(skillList, ", "))
	}

	if strings.TrimSpace(reflexSummary) != "" {
		fmt.Fprintf(&b, "\n### Imperative Reflex Output\n%s\n", reflexSummary)
	}

	b.WriteString("\n### Alert Ack / Release Protocol\n")
	b.WriteString("**FIRST ACTION:** Acknowledge active hazard(s) immediately (before extended analysis or planning) so duplicate interrupts stay suppressed while you remediate (remember to `release` once clear):\n```bash\n")
	var unacked []ActiveAlert
	for _, a := range alerts {
		if !a.Acked && a.Steerable {
			unacked = append(unacked, a)
		}
	}
	if len(unacked) > 1 {
		names := make([]string, 0, len(unacked))
		for _, a := range unacked {
			names = append(names, a.Hazard)
		}
		note := "Handling " + strings.Join(names, "+")
		fmt.Fprintf(&b, "python .agents/skills/pilot/scripts/alerts.py ack --character %q --hazard all --ttl 180 --note %q\n", charName, note)
	} else if len(unacked) == 1 {
		a := unacked[0]
		fmt.Fprintf(&b, "python .agents/skills/pilot/scripts/alerts.py ack --character %q --hazard %s --ttl 180 --note \"Handling %s\"\n", charName, a.Hazard, a.Hazard)
	}
	b.WriteString("# When the hazard is resolved:\n")
	fmt.Fprintf(&b, "python .agents/skills/pilot/scripts/alerts.py release --character %q --hazard all\n", charName)
	b.WriteString("```\n")
	b.WriteString("After resolving or stabilizing the alert(s), immediately resume and continue executing your prior objective autonomously — do NOT stop, set idle, ask the operator, or end the turn with a status summary or \"Next steps\" list.\n")
	return b.String()
}

// IsArmedForCombat inspects a character snapshot's `modules` payload to determine whether
// the ship is powered and has at least one online combat weapon module fitted.
func IsArmedForCombat(snapshot map[string]any) (bool, []string) {
	if snapshot == nil {
		return false, nil
	}
	modsWrap, _ := snapshot["modules"].(map[string]any)
	if modsWrap == nil {
		return false, nil
	}
	if powered, ok := modsWrap["ship_powered"].(bool); ok && !powered {
		return false, nil
	}
	rawList, _ := modsWrap["modules"].([]any)
	if len(rawList) == 0 {
		return false, nil
	}

	hasOnlineHandlingRoom := false
	for _, raw := range rawList {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		tname := strings.ToLower(strings.TrimSpace(strVal(m["type_name"])))
		online, _ := m["online"].(bool)
		if online && strings.Contains(tname, "handling room") {
			hasOnlineHandlingRoom = true
			break
		}
	}

	var weapons []string
	for _, raw := range rawList {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		online, _ := m["online"].(bool)
		if !online {
			continue
		}
		tname := strings.TrimSpace(strVal(m["type_name"]))
		low := strings.ToLower(tname)
		if !isCombatWeaponName(low) {
			continue
		}
		// If charge telemetry is explicitly present and empty without an online Handling Room, require charge.
		if qty, hasQty := toFloat(m["charge_quantity"]); hasQty && qty <= 0 && !hasOnlineHandlingRoom {
			continue
		}
		weapons = append(weapons, tname)
	}
	return len(weapons) > 0, weapons
}

func isCombatWeaponName(low string) bool {
	if low == "" {
		return false
	}
	if strings.Contains(low, "cutting laser") || strings.Contains(low, "mining") || strings.Contains(low, "extractor") {
		return false
	}
	for _, kw := range []string{"needle", "railgun", "stuttergun", "turret", "autocannon", "cannon", "blaster", "beam"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// ListStates returns a snapshot map of all tracked character alert states keyed by character_id.
func (e *Engine) ListStates() map[string]CharacterAlertState {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make(map[string]CharacterAlertState, len(e.chars))
	for cid, ct := range e.chars {
		out[cid] = snapshotCharStateLocked(ct)
	}
	return out
}

// EnsureCharacter ensures a character tracker exists so settings/acks can be applied before the first telemetry poll.
func (e *Engine) EnsureCharacter(charID, charName string) {
	charID = strings.TrimSpace(charID)
	charName = strings.TrimSpace(charName)
	if charID == "" && charName == "" {
		return
	}
	if charID == "" {
		charID = charName
	}
	e.mu.Lock()
	e.getOrCreateLocked(charID, charName)
	e.mu.Unlock()
}

// GetState returns the alert state for a character identified by ID or case-insensitive name.
func (e *Engine) GetState(identifier string) (CharacterAlertState, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ct := e.findTrackerLocked(identifier)
	if ct == nil {
		return CharacterAlertState{}, false
	}
	return snapshotCharStateLocked(ct), true
}

// Summary returns aggregate fleet alert counts.
func (e *Engine) Summary() FleetAlertSummary {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.summaryLocked()
}

func (e *Engine) summaryLocked() FleetAlertSummary {
	var sum FleetAlertSummary
	for _, ct := range e.chars {
		hasCharAlert := false
		for _, al := range ct.active {
			hasCharAlert = true
			sum.TotalAlerts++
			if !al.Acked {
				sum.UnackedAlerts++
			}
			switch al.Tier {
			case TierYellow:
				sum.YellowCount++
			case TierRed:
				sum.RedCount++
			case TierBlack:
				sum.BlackCount++
			}
			if TierRank(al.Tier) > TierRank(sum.HighestTier) {
				sum.HighestTier = al.Tier
			}
		}
		if hasCharAlert {
			sum.CharactersWarn++
		}
	}
	return sum
}

// Ack acknowledges a hazard (or "all") for a character, suppressing re-interrupts and escalations until ttlSec expires or Release is called.
func (e *Engine) Ack(identifier, hazard string, ttlSec int, by, note string) (CharacterAlertState, error) {
	haz := strings.ToLower(strings.TrimSpace(hazard))
	if haz == "" {
		haz = "all"
	}
	if haz != "all" && !ValidHazards[haz] {
		return CharacterAlertState{}, fmt.Errorf("unknown hazard %q", hazard)
	}
	ttl := defaultAckTTL
	if ttlSec > 0 {
		ttl = time.Duration(ttlSec) * time.Second
		if ttl > maxAckTTL {
			ttl = maxAckTTL
		}
	}

	now := e.now()
	e.mu.Lock()
	ct := e.findTrackerLocked(identifier)
	if ct == nil {
		e.mu.Unlock()
		return CharacterAlertState{}, fmt.Errorf("character %q not found in alert tracker", identifier)
	}
	lease := AckLease{
		Hazard:    haz,
		AckedAt:   now.Format(time.RFC3339),
		ExpiresAt: now.Add(ttl).Format(time.RFC3339),
		By:        strings.TrimSpace(by),
		Note:      strings.TrimSpace(note),
	}
	ct.acks[haz] = lease
	for k, al := range ct.active {
		if haz == "all" || k == haz {
			applyAckInfo(ct, &al)
			ct.active[k] = al
		}
	}
	state := snapshotCharStateLocked(ct)
	summary := e.summaryLocked()
	e.mu.Unlock()

	if e.publish != nil {
		e.publish(map[string]any{
			"type":           "alerts_update",
			"character_id":   state.CharacterID,
			"character_name": state.CharacterName,
			"highest_tier":   state.HighestTier,
			"state":          state,
			"summary":        summary,
		})
	}
	return state, nil
}

// Release removes an active ack lease for a hazard (or "all"), allowing immediate re-evaluation/interrupts if still active.
func (e *Engine) Release(identifier, hazard string) (CharacterAlertState, error) {
	haz := strings.ToLower(strings.TrimSpace(hazard))
	if haz == "" {
		haz = "all"
	}
	if haz != "all" && !ValidHazards[haz] {
		return CharacterAlertState{}, fmt.Errorf("unknown hazard %q", hazard)
	}

	now := e.now()
	e.mu.Lock()
	ct := e.findTrackerLocked(identifier)
	if ct == nil {
		e.mu.Unlock()
		return CharacterAlertState{}, fmt.Errorf("character %q not found in alert tracker", identifier)
	}
	if haz == "all" {
		ct.acks = map[string]AckLease{}
	} else {
		delete(ct.acks, haz)
		delete(ct.acks, "all")
	}
	ct.lastSteerCompletedAt = time.Time{}
	ct.steerGen++
	for k, al := range ct.active {
		if haz == "all" || k == haz {
			al.Acked = false
			al.AckBy = ""
			al.AckNote = ""
			al.AckUntil = ""
			applyAckInfo(ct, &al)
			ct.active[k] = al
			delete(ct.lastSteered, k)
		}
	}
	e.maybeDispatchSteerLocked(ct, ct.lastSnapshot, now, ct.armed, ct.weapons)
	state := snapshotCharStateLocked(ct)
	summary := e.summaryLocked()
	e.mu.Unlock()

	if e.publish != nil {
		e.publish(map[string]any{
			"type":           "alerts_update",
			"character_id":   state.CharacterID,
			"character_name": state.CharacterName,
			"highest_tier":   state.HighestTier,
			"state":          state,
			"summary":        summary,
		})
	}
	return state, nil
}

// SetAutoSteer enables or disables automatic agent steering interrupts for a character.
func (e *Engine) SetAutoSteer(identifier string, enabled bool) (CharacterAlertState, error) {
	now := e.now()
	e.mu.Lock()
	ct := e.findTrackerLocked(identifier)
	if ct == nil {
		e.mu.Unlock()
		return CharacterAlertState{}, fmt.Errorf("character %q not found in alert tracker", identifier)
	}
	ct.autoSteer = enabled
	e.persistedAutoSteer[ct.charID] = enabled
	if e.db != nil {
		_ = e.db.SetAlertAutoSteer(ct.charID, enabled)
	}
	if enabled {
		e.maybeDispatchSteerLocked(ct, ct.lastSnapshot, now, ct.armed, ct.weapons)
	}
	state := snapshotCharStateLocked(ct)
	summary := e.summaryLocked()
	e.mu.Unlock()

	if e.publish != nil {
		e.publish(map[string]any{
			"type":           "alerts_update",
			"character_id":   state.CharacterID,
			"character_name": state.CharacterName,
			"highest_tier":   state.HighestTier,
			"state":          state,
			"summary":        summary,
		})
	}
	return state, nil
}

func snapshotCharStateLocked(ct *charTracker) CharacterAlertState {
	alerts := make([]ActiveAlert, 0, len(ct.active))
	highest := TierNone
	for _, al := range ct.active {
		alerts = append(alerts, al)
		if TierRank(al.Tier) > TierRank(highest) {
			highest = al.Tier
		}
	}
	sortAlerts(alerts)

	acks := make([]AckLease, 0, len(ct.acks))
	for _, lease := range ct.acks {
		acks = append(acks, lease)
	}
	sort.Slice(acks, func(i, j int) bool { return acks[i].Hazard < acks[j].Hazard })

	var reflexCopy *ReflexResult
	if ct.lastReflex != nil {
		cp := *ct.lastReflex
		cp.Actions = append([]string(nil), ct.lastReflex.Actions...)
		reflexCopy = &cp
	}

	return CharacterAlertState{
		CharacterID:   ct.charID,
		CharacterName: ct.charName,
		HighestTier:   highest,
		AutoSteer:     ct.autoSteer,
		Armed:         ct.armed,
		Weapons:       append([]string(nil), ct.weapons...),
		Alerts:        alerts,
		Acks:          acks,
		LastReflex:    reflexCopy,
		UpdatedAt:     ct.updatedAt.Format(time.RFC3339),
	}
}

func sortAlerts(alerts []ActiveAlert) {
	sort.Slice(alerts, func(i, j int) bool {
		ri, rj := TierRank(alerts[i].Tier), TierRank(alerts[j].Tier)
		if ri != rj {
			return ri > rj
		}
		return alerts[i].Hazard < alerts[j].Hazard
	})
}

func findShellEffect(shell map[string]any, key string) map[string]any {
	if shell == nil {
		return nil
	}
	effs, _ := shell["effects"].([]any)
	for _, raw := range effs {
		em, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if strings.EqualFold(strVal(em["key"]), key) {
			return em
		}
	}
	return nil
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

func strVal(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	if v == nil {
		return ""
	}
	return fmt.Sprintf("%v", v)
}

func nonEmpty(val, fallback string) string {
	if strings.TrimSpace(val) != "" {
		return val
	}
	return fallback
}

func titleWord(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
