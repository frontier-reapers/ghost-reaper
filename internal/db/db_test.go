package db

import (
	"path/filepath"
	"testing"
)

func TestCharacterUpsertAndDisconnect(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	err = store.UpsertCharacterState(map[string]any{
		"character_id":   "1000001",
		"character_name": "Pilot01",
		"connected":      true,
		"ship": map[string]any{
			"ship_item_id": "9223372036838449609",
			"ship_name":    "Assembly #W5-LC5X",
			"type_name":    "Assembly",
			"in_space":     true,
			"berthed":      false,
		},
		"vitals": map[string]any{
			"hull_hp":        2100.0,
			"hull_damage":    100.0,
			"fuel":           499.0,
			"fuel_capacity":  499.4584,
			"warp_scrambled": true,
		},
		"system":      map[string]any{"solar_system_id": 30000001, "solar_system_name": "SYS-001"},
		"temperature": map[string]any{"internal": 2.7, "external": 2.7, "state": "frozen"},
		"shell":       map[string]any{"condition": "Nominal", "vitality": 100},
		"ships":       map[string]any{"ships": []any{map[string]any{"name": "Mycena", "hostile": true}}},
	})
	if err != nil {
		t.Fatalf("upsert character: %v", err)
	}

	chars, err := store.ListCharacters()
	if err != nil {
		t.Fatalf("list characters: %v", err)
	}
	if len(chars) != 1 {
		t.Fatalf("expected 1 character, got %d", len(chars))
	}
	if chars[0]["ship_item_id"] != "9223372036838449609" {
		t.Fatalf("64-bit ship_item_id truncated: %v", chars[0]["ship_item_id"])
	}
	if chars[0]["hostiles_count"] != 1 {
		t.Fatalf("expected 1 hostile, got %v", chars[0]["hostiles_count"])
	}

	disc, err := store.MarkDisconnectedExcept(map[string]bool{})
	if err != nil {
		t.Fatalf("mark disconnected: %v", err)
	}
	if len(disc) != 1 || disc[0] != "Pilot01" {
		t.Fatalf("unexpected disconnected list: %v", disc)
	}
}

func TestMemoryCRUDAndKeyUpsert(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	key := "infra:30000002"
	created, err := store.CreateMemory(MemoryInput{
		Title:      "Home Base",
		Content:    "3 Refuges in SYS-002",
		Category:   "infrastructure",
		Key:        &key,
		Tags:       []string{"refuge", "network-node"},
		Confidence: "observed",
	})
	if err != nil {
		t.Fatalf("create memory: %v", err)
	}

	upserted, err := store.CreateMemory(MemoryInput{
		Title:      "Home Base Updated",
		Content:    "3 Refuges + 1 Network Node",
		Category:   "infrastructure",
		Key:        &key,
		Tags:       []string{"refuge"},
		Confidence: "operator",
	})
	if err != nil {
		t.Fatalf("upsert memory: %v", err)
	}
	if upserted["id"] != created["id"] {
		t.Fatalf("expected upsert to reuse id %v, got %v", created["id"], upserted["id"])
	}

	found, err := store.ListMemories("Network Node", "infrastructure", "", "", 50)
	if err != nil || len(found) != 1 {
		t.Fatalf("expected 1 memory match, got %d (err=%v)", len(found), err)
	}

	id := created["id"].(int64)
	updated, err := store.UpdateMemory(id, map[string]any{"content": "Updated content"})
	if err != nil || updated == nil || updated["content"] != "Updated content" {
		t.Fatalf("update memory failed: %v %v", updated, err)
	}

	deleted, err := store.DeleteMemory(id)
	if err != nil || !deleted {
		t.Fatalf("delete memory failed: %v %v", deleted, err)
	}
}

func TestDisconnectPairing(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "pairings.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	now := UTCNow()
	if _, err := store.UpsertPairing("1000001", "Pilot01", "ghost-reaper", "observe,wallet", "paired", &now, nil); err != nil {
		t.Fatalf("UpsertPairing: %v", err)
	}
	disc, err := store.DisconnectPairing("1000001", "Pilot01", "ghost-reaper")
	if err != nil {
		t.Fatalf("DisconnectPairing: %v", err)
	}
	if disc["status"] != "disconnected" || disc["paired_at"] != nil {
		t.Fatalf("expected disconnected pairing with nil paired_at, got %+v", disc)
	}
}

func TestBackupIncludesWALCommits(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "live.db")
	store, err := Open(srcPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	// Write rows while DB stays open in WAL mode (uncheckpointed commits may reside in -wal)
	if _, err := store.CreateMemory(MemoryInput{
		Title:    "WAL Committed Intel",
		Content:  "Must survive online backup without closing live DB",
		Category: "intel",
	}); err != nil {
		t.Fatalf("CreateMemory: %v", err)
	}
	if _, err := store.CreateObjective(ObjectiveInput{
		Title: "Online Backup Objective",
		Scope: "fleet",
	}); err != nil {
		t.Fatalf("CreateObjective: %v", err)
	}

	backupPath := filepath.Join(dir, "backups", "snapshot.db")
	if err := store.Backup(backupPath, false); err != nil {
		t.Fatalf("Backup: %v", err)
	}

	// Attempting to overwrite without overwrite=true must fail
	if err := store.Backup(backupPath, false); err == nil {
		t.Fatalf("expected Backup without overwrite=true to fail when file exists")
	}

	// Open standalone backup file and verify recent WAL commits are present
	restored, err := Open(backupPath)
	if err != nil {
		t.Fatalf("open restored db: %v", err)
	}

	mems, err := restored.ListMemories("WAL Committed Intel", "intel", "", "", 10)
	if err != nil || len(mems) != 1 {
		_ = restored.Close()
		t.Fatalf("expected WAL memory in backup, got %d (err=%v)", len(mems), err)
	}
	objs, err := restored.ListObjectives("fleet", "", "open", false)
	if err != nil || len(objs) != 1 || objs[0].Title != "Online Backup Objective" {
		_ = restored.Close()
		t.Fatalf("expected WAL objective in backup, got %+v (err=%v)", objs, err)
	}
	_ = restored.Close()

	// Overwrite with newer commit succeeds
	if _, err := store.CreateMemory(MemoryInput{
		Title:    "WAL Second Commit",
		Content:  "Included in overwritten backup",
		Category: "fact",
	}); err != nil {
		t.Fatalf("CreateMemory 2: %v", err)
	}
	if err := store.Backup(backupPath, true); err != nil {
		t.Fatalf("Backup overwrite: %v", err)
	}
	restored2, err := Open(backupPath)
	if err != nil {
		t.Fatalf("open restored2 db: %v", err)
	}
	defer restored2.Close()
	mems2, err := restored2.ListMemories("WAL Second Commit", "fact", "", "", 10)
	if err != nil || len(mems2) != 1 {
		t.Fatalf("expected second WAL memory in overwritten backup, got %d (err=%v)", len(mems2), err)
	}
}
