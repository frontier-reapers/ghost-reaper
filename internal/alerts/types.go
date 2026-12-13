package alerts

import (
	"context"
	"strings"
)

const (
	TierNone   = ""
	TierYellow = "yellow"
	TierRed    = "red"
	TierBlack  = "black"
)

const (
	HazardHeat       = "heat"
	HazardStrain     = "strain"
	HazardCorruption = "corruption"
	HazardCombat     = "combat"
	HazardFuel       = "fuel"
	HazardOverload   = "overload"
	HazardRespawn    = "respawn"
	HazardClientHung = "client_hung"
)

// ValidHazards enumerates every hazard identifier managed by the alert engine.
var ValidHazards = map[string]bool{
	HazardHeat:       true,
	HazardStrain:     true,
	HazardCorruption: true,
	HazardCombat:     true,
	HazardFuel:       true,
	HazardOverload:   true,
	HazardRespawn:    true,
	HazardClientHung: true,
}

// TierRank returns a sortable numeric severity rank (0=none, 1=yellow, 2=red, 3=black).
func TierRank(tier string) int {
	switch strings.ToLower(strings.TrimSpace(tier)) {
	case TierYellow:
		return 1
	case TierRed:
		return 2
	case TierBlack:
		return 3
	default:
		return 0
	}
}

// SkillForHazard maps a hazard name to the primary Agent Skill directory name.
func SkillForHazard(hazard string) string {
	switch strings.ToLower(strings.TrimSpace(hazard)) {
	case HazardHeat:
		return "heat"
	case HazardStrain:
		return "strain"
	case HazardCorruption:
		return "corruption"
	case HazardCombat:
		return "combat"
	case HazardFuel:
		return "fuel"
	case HazardOverload:
		return "assembly"
	case HazardRespawn:
		return "respawn"
	default:
		return ""
	}
}

// ActiveAlert describes a single active hazard alert on a character.
type ActiveAlert struct {
	Hazard      string `json:"hazard"`
	Tier        string `json:"tier"` // yellow | red | black
	Title       string `json:"title"`
	Detail      string `json:"detail"`
	Skill       string `json:"skill,omitempty"`
	Steerable   bool   `json:"steerable"`
	Acked       bool   `json:"acked"`
	AckBy       string `json:"ack_by,omitempty"`
	AckNote     string `json:"ack_note,omitempty"`
	AckUntil    string `json:"ack_until,omitempty"`
	TriggeredAt string `json:"triggered_at"`
	UpdatedAt   string `json:"updated_at"`
	Source      string `json:"source,omitempty"` // telemetry | event
}

// AckLease records a suppression lease preventing re-interrupts/escalations for a hazard.
type AckLease struct {
	Hazard    string `json:"hazard"`
	AckedAt   string `json:"acked_at"`
	ExpiresAt string `json:"expires_at"`
	By        string `json:"by,omitempty"`
	Note      string `json:"note,omitempty"`
}

// ReflexResult summarizes an imperative Loop 1 reflex executed on Red/Black alerts.
type ReflexResult struct {
	Ran     bool     `json:"ran"`
	Outcome string   `json:"outcome"`
	Actions []string `json:"actions,omitempty"`
	Summary string   `json:"summary"`
	At      string   `json:"at"`
}

// CharacterAlertState represents the complete current alert state for one character.
type CharacterAlertState struct {
	CharacterID   string        `json:"character_id"`
	CharacterName string        `json:"character_name"`
	HighestTier   string        `json:"highest_tier"` // "" | yellow | red | black
	AutoSteer     bool          `json:"auto_steer"`
	Armed         bool          `json:"armed"`
	Weapons       []string      `json:"weapons,omitempty"`
	Alerts        []ActiveAlert `json:"alerts"`
	Acks          []AckLease    `json:"acks,omitempty"`
	LastReflex    *ReflexResult `json:"last_reflex,omitempty"`
	UpdatedAt     string        `json:"updated_at"`
}

// FleetAlertSummary aggregates active alert counts across all tracked characters.
type FleetAlertSummary struct {
	TotalAlerts    int    `json:"total_alerts"`
	UnackedAlerts  int    `json:"unacked_alerts"`
	YellowCount    int    `json:"yellow_count"`
	RedCount       int    `json:"red_count"`
	BlackCount     int    `json:"black_count"`
	HighestTier    string `json:"highest_tier"`
	CharactersWarn int    `json:"characters_warn"`
}

// LiveEvent represents a real-time event emitted by `ghostprotocol events`.
type LiveEvent struct {
	Event   string         `json:"event"`
	Time    string         `json:"time,omitempty"`
	Payload map[string]any `json:"payload,omitempty"`
}

// ReflexRequest passes active alert context to the imperative Loop 1 reflex handler.
type ReflexRequest struct {
	CharacterID   string
	CharacterName string
	HighestTier   string
	Alerts        []ActiveAlert
	Snapshot      map[string]any
	Armed         bool
	Weapons       []string
}

// ReflexFunc executes bounded imperative Loop 1 survival actions before resuming the LLM.
type ReflexFunc func(ctx context.Context, req ReflexRequest) ReflexResult

// SteerDispatch describes a coalesced steering interrupt sent to an active agent runner.
type SteerDispatch struct {
	CharacterID   string
	CharacterName string
	HighestTier   string
	Summary       string
	Prompt        string
	Alerts        []ActiveAlert
	RunReflex     func(ctx context.Context) (string, error)
}

// SteerFunc interrupts an active run for CharacterName, optionally runs RunReflex while paused,
// and resumes the session with Prompt.
type SteerFunc func(req SteerDispatch) error
