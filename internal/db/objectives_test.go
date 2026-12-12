package db

import (
	"path/filepath"
	"testing"
)

func TestScopedObjectivesCRUDAndOrdering(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "objectives.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	// Empty initially
	all, err := store.ListObjectives("", "", "", false)
	if err != nil {
		t.Fatalf("ListObjectives: %v", err)
	}
	if len(all) != 0 {
		t.Fatalf("expected 0 objectives, got %d", len(all))
	}

	// Create fleet objective (normal priority, active)
	fleetNorm, err := store.CreateObjective(ObjectiveInput{
		Title:       "Survey neighboring gates",
		Description: "Map jump links and sync to intel MCP",
		Scope:       "fleet",
		Priority:    "normal",
	})
	if err != nil {
		t.Fatalf("CreateObjective fleet: %v", err)
	}
	if fleetNorm.Scope != "fleet" || fleetNorm.CharacterName != "" || fleetNorm.Status != "active" {
		t.Fatalf("unexpected fleet objective: %+v", fleetNorm)
	}

	// Create character-specific objective (high priority, active)
	charHigh, err := store.CreateObjective(ObjectiveInput{
		Title:         "Mine Bitumen in SYS|001",
		Description:   "Harvest 50 units of Bitumen for Thermal Salve water",
		Scope:         "character",
		CharacterName: "Pilot01",
		Priority:      "high",
	})
	if err != nil {
		t.Fatalf("CreateObjective charHigh: %v", err)
	}

	// Create character-specific objective for another pilot (must be excluded for Pilot01)
	otherChar, err := store.CreateObjective(ObjectiveInput{
		Title:         "Guard Base Assembly",
		Scope:         "character",
		CharacterName: "Pilot02",
		Priority:      "critical",
	})
	if err != nil {
		t.Fatalf("CreateObjective otherChar: %v", err)
	}

	// Create paused fleet objective (excluded from status=open)
	pausedFleet, err := store.CreateObjective(ObjectiveInput{
		Title:  "Wait for fleet rally",
		Scope:  "fleet",
		Status: "paused",
	})
	if err != nil {
		t.Fatalf("CreateObjective pausedFleet: %v", err)
	}

	// Query open objectives for Pilot01 including fleet
	forChar, err := store.ListObjectives("", "pilot01", "open", true)
	if err != nil {
		t.Fatalf("ListObjectives includeFleetForChar: %v", err)
	}
	if len(forChar) != 2 {
		t.Fatalf("expected 2 open objectives for Pilot01 (charHigh + fleetNorm), got %d: %+v", len(forChar), forChar)
	}
	if forChar[0].ID != charHigh.ID || forChar[1].ID != fleetNorm.ID {
		t.Fatalf("expected charHigh before fleetNorm, got %+v", forChar)
	}
	_ = otherChar
	_ = pausedFleet

	// Partial update: mark fleetNorm as in_progress with notes -> moves to top ahead of active charHigh
	updated, err := store.UpdateObjective(fleetNorm.ID, map[string]any{
		"status": "in_progress",
		"notes":  "Scouted 2 gates so far",
	})
	if err != nil {
		t.Fatalf("UpdateObjective status/notes: %v", err)
	}
	if updated.Status != "in_progress" || updated.Notes != "Scouted 2 gates so far" {
		t.Fatalf("unexpected updated objective: %+v", updated)
	}

	forChar, err = store.ListObjectives("", "Pilot01", "open", true)
	if err != nil {
		t.Fatalf("ListObjectives after in_progress: %v", err)
	}
	if len(forChar) != 2 || forChar[0].ID != fleetNorm.ID {
		t.Fatalf("expected in_progress fleetNorm first, got %+v", forChar)
	}

	// Scope switch from character -> fleet clears character_name
	switched, err := store.UpdateObjective(charHigh.ID, map[string]any{"scope": "fleet"})
	if err != nil {
		t.Fatalf("UpdateObjective switch scope: %v", err)
	}
	if switched.Scope != "fleet" || switched.CharacterName != "" {
		t.Fatalf("expected character_name cleared when switched to fleet, got %+v", switched)
	}

	// Validation errors
	invalid := []ObjectiveInput{
		{Title: "", Scope: "fleet"},
		{Title: "Missing char", Scope: "character", CharacterName: ""},
		{Title: "Bad scope", Scope: "squad"},
		{Title: "Bad priority", Scope: "fleet", Priority: "urgent"},
		{Title: "Bad status", Scope: "fleet", Status: "done"},
	}
	for i, tc := range invalid {
		if _, err := store.CreateObjective(tc); err == nil {
			t.Fatalf("case %d (%+v) expected validation error", i, tc)
		}
	}

	// Delete existing & missing
	deleted, err := store.DeleteObjective(otherChar.ID)
	if err != nil || !deleted {
		t.Fatalf("DeleteObjective existing failed: deleted=%v err=%v", deleted, err)
	}
	deletedMissing, err := store.DeleteObjective(999999)
	if err != nil || deletedMissing {
		t.Fatalf("DeleteObjective missing expected false, got deleted=%v err=%v", deletedMissing, err)
	}
}
