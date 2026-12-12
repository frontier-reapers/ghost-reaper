package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

const objectivesSchemaSQL = `
CREATE TABLE IF NOT EXISTS objectives (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    title TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    scope TEXT NOT NULL DEFAULT 'fleet',
    character_name TEXT NOT NULL DEFAULT '',
    priority TEXT NOT NULL DEFAULT 'normal',
    status TEXT NOT NULL DEFAULT 'active',
    notes TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_objectives_scope_char ON objectives(scope, character_name);
CREATE INDEX IF NOT EXISTS idx_objectives_status ON objectives(status);
`

var (
	ValidObjectiveScopes = map[string]bool{
		"fleet":     true,
		"character": true,
	}
	ValidObjectivePriorities = map[string]bool{
		"critical": true,
		"high":     true,
		"normal":   true,
		"low":      true,
	}
	ValidObjectiveStatuses = map[string]bool{
		"active":      true,
		"in_progress": true,
		"completed":   true,
		"paused":      true,
	}
)

// Objective represents a scoped fleet-wide or per-character objective stored in SQLite.
type Objective struct {
	ID            int64  `json:"id"`
	Title         string `json:"title"`
	Description   string `json:"description"`
	Scope         string `json:"scope"`
	CharacterName string `json:"character_name"`
	Priority      string `json:"priority"`
	Status        string `json:"status"`
	Notes         string `json:"notes"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

// ObjectiveInput holds fields for creating a scoped objective.
type ObjectiveInput struct {
	Title         string `json:"title"`
	Description   string `json:"description"`
	Scope         string `json:"scope"`
	CharacterName string `json:"character_name"`
	Priority      string `json:"priority"`
	Status        string `json:"status"`
	Notes         string `json:"notes"`
}

func normalizeAndValidateObjective(
	title, description, scope, characterName, priority, status, notes string,
) (Objective, error) {
	cleanTitle := strings.TrimSpace(title)
	if cleanTitle == "" {
		return Objective{}, errors.New("title is required")
	}
	if len(cleanTitle) > 160 {
		return Objective{}, errors.New("title must be <= 160 characters")
	}

	cleanDesc := strings.TrimSpace(description)
	if len(cleanDesc) > 4000 {
		return Objective{}, errors.New("description must be <= 4000 characters")
	}

	cleanNotes := strings.TrimSpace(notes)
	if len(cleanNotes) > 4000 {
		return Objective{}, errors.New("notes must be <= 4000 characters")
	}

	cleanChar := strings.TrimSpace(characterName)
	cleanScope := strings.ToLower(strings.TrimSpace(scope))
	if cleanScope == "" {
		if cleanChar != "" {
			cleanScope = "character"
		} else {
			cleanScope = "fleet"
		}
	}
	if !ValidObjectiveScopes[cleanScope] {
		return Objective{}, errors.New("scope must be one of: fleet, character")
	}
	if cleanScope == "fleet" {
		cleanChar = ""
	} else {
		if cleanChar == "" {
			return Objective{}, errors.New("character_name is required for character-scoped objectives")
		}
		if len(cleanChar) > 80 {
			return Objective{}, errors.New("character_name must be <= 80 characters")
		}
	}

	cleanPriority := strings.ToLower(strings.TrimSpace(priority))
	if cleanPriority == "" {
		cleanPriority = "normal"
	}
	if !ValidObjectivePriorities[cleanPriority] {
		return Objective{}, errors.New("priority must be one of: critical, high, normal, low")
	}

	cleanStatus := strings.ToLower(strings.TrimSpace(status))
	if cleanStatus == "" {
		cleanStatus = "active"
	}
	if !ValidObjectiveStatuses[cleanStatus] {
		return Objective{}, errors.New("status must be one of: active, in_progress, completed, paused")
	}

	return Objective{
		Title:         cleanTitle,
		Description:   cleanDesc,
		Scope:         cleanScope,
		CharacterName: cleanChar,
		Priority:      cleanPriority,
		Status:        cleanStatus,
		Notes:         cleanNotes,
	}, nil
}

func scanObjective(row interface{ Scan(...any) error }) (*Objective, error) {
	var o Objective
	if err := row.Scan(
		&o.ID, &o.Title, &o.Description, &o.Scope, &o.CharacterName,
		&o.Priority, &o.Status, &o.Notes, &o.CreatedAt, &o.UpdatedAt,
	); err != nil {
		return nil, err
	}
	return &o, nil
}

const objectivesOrderBySQL = `
ORDER BY
  CASE status WHEN 'in_progress' THEN 0 WHEN 'active' THEN 1 WHEN 'paused' THEN 2 WHEN 'completed' THEN 3 ELSE 4 END ASC,
  CASE priority WHEN 'critical' THEN 0 WHEN 'high' THEN 1 WHEN 'normal' THEN 2 WHEN 'low' THEN 3 ELSE 4 END ASC,
  CASE scope WHEN 'character' THEN 0 ELSE 1 END ASC,
  updated_at DESC, id ASC
`

// ListObjectives returns scoped objectives ordered by actionability, priority, and character specificity.
// When includeFleetForChar is true and characterName is non-empty, both fleet-wide objectives and
// objectives targeting characterName are returned.
func (m *MemoryDB) ListObjectives(scope, characterName, status string, includeFleetForChar bool) ([]Objective, error) {
	var clauses []string
	var args []any

	cleanChar := strings.TrimSpace(characterName)
	cleanScope := strings.ToLower(strings.TrimSpace(scope))
	cleanStatus := strings.ToLower(strings.TrimSpace(status))

	if includeFleetForChar && cleanChar != "" {
		clauses = append(clauses, `(scope = 'fleet' OR (scope = 'character' AND LOWER(character_name) = LOWER(?)))`)
		args = append(args, cleanChar)
	} else {
		if cleanScope != "" && cleanScope != "all" {
			if !ValidObjectiveScopes[cleanScope] {
				return nil, fmt.Errorf("invalid scope %q", scope)
			}
			clauses = append(clauses, `scope = ?`)
			args = append(args, cleanScope)
		}
		if cleanChar != "" {
			clauses = append(clauses, `LOWER(character_name) = LOWER(?)`)
			args = append(args, cleanChar)
		}
	}

	if cleanStatus != "" && cleanStatus != "all" {
		if cleanStatus == "open" {
			clauses = append(clauses, `status IN ('active', 'in_progress')`)
		} else if !ValidObjectiveStatuses[cleanStatus] {
			return nil, fmt.Errorf("invalid status %q", status)
		} else {
			clauses = append(clauses, `status = ?`)
			args = append(args, cleanStatus)
		}
	}

	query := `
		SELECT id, title, description, scope, character_name, priority, status, notes, created_at, updated_at
		FROM objectives
	`
	if len(clauses) > 0 {
		query += `WHERE ` + strings.Join(clauses, ` AND `) + ` `
	}
	query += objectivesOrderBySQL

	rows, err := m.sql.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Objective, 0)
	for rows.Next() {
		obj, err := scanObjective(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *obj)
	}
	return out, rows.Err()
}

// GetObjective returns a single objective by ID, or nil if not found.
func (m *MemoryDB) GetObjective(id int64) (*Objective, error) {
	row := m.sql.QueryRow(`
		SELECT id, title, description, scope, character_name, priority, status, notes, created_at, updated_at
		FROM objectives WHERE id = ?
	`, id)
	obj, err := scanObjective(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return obj, err
}

// CreateObjective validates and inserts a new scoped objective.
func (m *MemoryDB) CreateObjective(in ObjectiveInput) (*Objective, error) {
	norm, err := normalizeAndValidateObjective(
		in.Title, in.Description, in.Scope, in.CharacterName, in.Priority, in.Status, in.Notes,
	)
	if err != nil {
		return nil, err
	}
	now := UTCNow()
	res, err := m.sql.Exec(`
		INSERT INTO objectives (
			title, description, scope, character_name, priority, status, notes, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		norm.Title, norm.Description, norm.Scope, norm.CharacterName,
		norm.Priority, norm.Status, norm.Notes, now, now,
	)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return m.GetObjective(id)
}

// UpdateObjective partially or fully updates an existing objective by ID.
func (m *MemoryDB) UpdateObjective(id int64, patch map[string]any) (*Objective, error) {
	existing, err := m.GetObjective(id)
	if err != nil || existing == nil {
		return existing, err
	}

	title := existing.Title
	if v, ok := patch["title"]; ok {
		s, ok := v.(string)
		if !ok {
			return nil, errors.New("title must be a string")
		}
		title = s
	}
	desc := existing.Description
	if v, ok := patch["description"]; ok {
		if v == nil {
			desc = ""
		} else if s, ok := v.(string); ok {
			desc = s
		} else {
			return nil, errors.New("description must be a string")
		}
	}
	scope := existing.Scope
	if v, ok := patch["scope"]; ok {
		s, ok := v.(string)
		if !ok {
			return nil, errors.New("scope must be a string")
		}
		scope = s
	}
	charName := existing.CharacterName
	if v, ok := patch["character_name"]; ok {
		if v == nil {
			charName = ""
		} else if s, ok := v.(string); ok {
			charName = s
		} else {
			return nil, errors.New("character_name must be a string")
		}
	}
	priority := existing.Priority
	if v, ok := patch["priority"]; ok {
		s, ok := v.(string)
		if !ok {
			return nil, errors.New("priority must be a string")
		}
		priority = s
	}
	status := existing.Status
	if v, ok := patch["status"]; ok {
		s, ok := v.(string)
		if !ok {
			return nil, errors.New("status must be a string")
		}
		status = s
	}
	notes := existing.Notes
	if v, ok := patch["notes"]; ok {
		if v == nil {
			notes = ""
		} else if s, ok := v.(string); ok {
			notes = s
		} else {
			return nil, errors.New("notes must be a string")
		}
	}

	norm, err := normalizeAndValidateObjective(title, desc, scope, charName, priority, status, notes)
	if err != nil {
		return nil, err
	}

	_, err = m.sql.Exec(`
		UPDATE objectives
		SET title = ?, description = ?, scope = ?, character_name = ?,
		    priority = ?, status = ?, notes = ?, updated_at = ?
		WHERE id = ?
	`,
		norm.Title, norm.Description, norm.Scope, norm.CharacterName,
		norm.Priority, norm.Status, norm.Notes, UTCNow(), id,
	)
	if err != nil {
		return nil, err
	}
	return m.GetObjective(id)
}

// DeleteObjective deletes an objective by ID.
func (m *MemoryDB) DeleteObjective(id int64) (bool, error) {
	res, err := m.sql.Exec("DELETE FROM objectives WHERE id = ?", id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
