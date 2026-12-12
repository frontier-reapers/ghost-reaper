package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// SecretMask is the sentinel value returned by redacted API responses for stored MCP secrets.
const SecretMask = "••••••••"

const mcpsSchemaSQL = `
CREATE TABLE IF NOT EXISTS mcp_servers (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    transport TEXT NOT NULL DEFAULT 'stdio',
    command TEXT NOT NULL DEFAULT '',
    args_json TEXT NOT NULL DEFAULT '[]',
    cwd TEXT NOT NULL DEFAULT '',
    url TEXT NOT NULL DEFAULT '',
    env_json TEXT NOT NULL DEFAULT '{}',
    headers_json TEXT NOT NULL DEFAULT '{}',
    description TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
`

var validMCPNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// MCPServer represents a persisted MCP server configuration in SQLite.
type MCPServer struct {
	ID          int64             `json:"id"`
	Name        string            `json:"name"`
	Transport   string            `json:"transport"`
	Command     string            `json:"command"`
	Args        []string          `json:"args"`
	Cwd         string            `json:"cwd"`
	URL         string            `json:"url"`
	Env         map[string]string `json:"env"`
	Headers     map[string]string `json:"headers"`
	Description string            `json:"description"`
	Enabled     bool              `json:"enabled"`
	CreatedAt   string            `json:"created_at"`
	UpdatedAt   string            `json:"updated_at"`
}

func isSensitiveQueryKey(k string) bool {
	lk := strings.ToLower(strings.TrimSpace(k))
	for _, needle := range []string{"token", "key", "secret", "auth", "pass", "sig", "credential", "bearer"} {
		if strings.Contains(lk, needle) {
			return true
		}
	}
	return false
}

// MaskURLSecrets replaces URL passwords and secret-like query parameters with "REDACTED".
func MaskURLSecrets(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return trimmed
	}
	if u.User != nil {
		if _, hasPass := u.User.Password(); hasPass {
			u.User = url.UserPassword(u.User.Username(), "REDACTED")
		}
	}
	if u.RawQuery != "" {
		q := u.Query()
		keys := make([]string, 0, len(q))
		for k := range q {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		changed := false
		for _, k := range keys {
			if isSensitiveQueryKey(k) {
				q.Set(k, "REDACTED")
				changed = true
			}
		}
		if changed {
			u.RawQuery = q.Encode()
		}
	}
	return u.String()
}

// Redacted returns a copy of the MCPServer safe for API responses, masking secret values.
func (s MCPServer) Redacted() MCPServer {
	cp := s
	cp.Args = append([]string{}, s.Args...)
	cp.URL = MaskURLSecrets(s.URL)

	cp.Env = make(map[string]string, len(s.Env))
	for k, v := range s.Env {
		if v == "" {
			cp.Env[k] = ""
		} else {
			cp.Env[k] = SecretMask
		}
	}

	cp.Headers = make(map[string]string, len(s.Headers))
	for k, v := range s.Headers {
		if v == "" {
			cp.Headers[k] = ""
		} else {
			cp.Headers[k] = SecretMask
		}
	}
	return cp
}

// MCPServerInput represents fields for creating a new MCP server configuration.
type MCPServerInput struct {
	Name        string            `json:"name"`
	Transport   string            `json:"transport"`
	Command     string            `json:"command"`
	Args        []string          `json:"args"`
	Cwd         string            `json:"cwd"`
	URL         string            `json:"url"`
	Env         map[string]string `json:"env"`
	Headers     map[string]string `json:"headers"`
	Description string            `json:"description"`
	Enabled     *bool             `json:"enabled,omitempty"`
}

func normalizeStringSlice(in []string) []string {
	out := make([]string, 0, len(in))
	for _, item := range in {
		out = append(out, item)
	}
	return out
}

func normalizeStringMap(in map[string]string, label string) (map[string]string, error) {
	out := make(map[string]string, len(in))
	for k, v := range in {
		trimmed := strings.TrimSpace(k)
		if trimmed == "" {
			return nil, fmt.Errorf("%s keys cannot be empty", label)
		}
		out[trimmed] = v
	}
	return out, nil
}

func normalizeAndValidateMCP(
	name, transport, command string,
	args []string,
	cwd, rawURL string,
	env, headers map[string]string,
	description string,
	enabled bool,
) (MCPServer, error) {
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		return MCPServer{}, errors.New("name is required")
	}
	if len(cleanName) > 64 {
		return MCPServer{}, errors.New("name must be <= 64 characters")
	}
	if !validMCPNameRe.MatchString(cleanName) {
		return MCPServer{}, errors.New("name must start with an alphanumeric character and contain only letters, digits, '.', '_', or '-'")
	}

	cleanCommand := strings.TrimSpace(command)
	cleanURL := strings.TrimSpace(rawURL)
	cleanCwd := strings.TrimSpace(cwd)
	cleanDesc := strings.TrimSpace(description)
	if len(cleanDesc) > 500 {
		return MCPServer{}, errors.New("description must be <= 500 characters")
	}

	cleanTransport := strings.ToLower(strings.TrimSpace(transport))
	if cleanTransport == "" {
		if cleanURL != "" && cleanCommand == "" {
			cleanTransport = "http"
		} else {
			cleanTransport = "stdio"
		}
	}

	switch cleanTransport {
	case "stdio":
		if cleanCommand == "" {
			return MCPServer{}, errors.New("command is required for stdio transport")
		}
		normArgs := normalizeStringSlice(args)
		normEnv, err := normalizeStringMap(env, "env")
		if err != nil {
			return MCPServer{}, err
		}
		return MCPServer{
			Name:        cleanName,
			Transport:   "stdio",
			Command:     cleanCommand,
			Args:        normArgs,
			Cwd:         cleanCwd,
			URL:         "",
			Env:         normEnv,
			Headers:     map[string]string{},
			Description: cleanDesc,
			Enabled:     enabled,
		}, nil

	case "http", "sse":
		if cleanURL == "" {
			return MCPServer{}, fmt.Errorf("url is required for %s transport", cleanTransport)
		}
		parsed, err := url.Parse(cleanURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return MCPServer{}, errors.New("url must be a valid http or https URL with a host")
		}
		normHeaders, err := normalizeStringMap(headers, "header")
		if err != nil {
			return MCPServer{}, err
		}
		return MCPServer{
			Name:        cleanName,
			Transport:   cleanTransport,
			Command:     "",
			Args:        []string{},
			Cwd:         "",
			URL:         cleanURL,
			Env:         map[string]string{},
			Headers:     normHeaders,
			Description: cleanDesc,
			Enabled:     enabled,
		}, nil

	default:
		return MCPServer{}, errors.New("transport must be one of: stdio, http, sse")
	}
}

func scanMCPServer(row interface{ Scan(...any) error }) (*MCPServer, error) {
	var (
		id                                                            int64
		name, transport, command, argsJSON, cwd, rawURL               string
		envJSON, headersJSON, description, createdAt, updatedAt       string
		enabledInt                                                    int
	)
	if err := row.Scan(
		&id, &name, &transport, &command, &argsJSON, &cwd, &rawURL,
		&envJSON, &headersJSON, &description, &enabledInt, &createdAt, &updatedAt,
	); err != nil {
		return nil, err
	}

	args := []string{}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil || args == nil {
		args = []string{}
	}
	env := map[string]string{}
	if err := json.Unmarshal([]byte(envJSON), &env); err != nil || env == nil {
		env = map[string]string{}
	}
	headers := map[string]string{}
	if err := json.Unmarshal([]byte(headersJSON), &headers); err != nil || headers == nil {
		headers = map[string]string{}
	}

	return &MCPServer{
		ID:          id,
		Name:        name,
		Transport:   transport,
		Command:     command,
		Args:        args,
		Cwd:         cwd,
		URL:         rawURL,
		Env:         env,
		Headers:     headers,
		Description: description,
		Enabled:     enabledInt != 0,
		CreatedAt:   createdAt,
		UpdatedAt:   updatedAt,
	}, nil
}

// ListMCPServers returns all configured MCP servers, optionally filtered to enabled only.
func (m *MemoryDB) ListMCPServers(onlyEnabled bool) ([]MCPServer, error) {
	query := `
		SELECT id, name, transport, command, args_json, cwd, url,
		       env_json, headers_json, description, enabled, created_at, updated_at
		FROM mcp_servers
	`
	if onlyEnabled {
		query += `WHERE enabled = 1 `
	}
	query += `ORDER BY enabled DESC, LOWER(name) ASC, id ASC`

	rows, err := m.sql.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]MCPServer, 0)
	for rows.Next() {
		srv, err := scanMCPServer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *srv)
	}
	return out, rows.Err()
}

// GetMCPServer returns a single MCP server by ID, or nil if not found.
func (m *MemoryDB) GetMCPServer(id int64) (*MCPServer, error) {
	row := m.sql.QueryRow(`
		SELECT id, name, transport, command, args_json, cwd, url,
		       env_json, headers_json, description, enabled, created_at, updated_at
		FROM mcp_servers WHERE id = ?
	`, id)
	srv, err := scanMCPServer(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return srv, err
}

// GetMCPServerByName returns a single MCP server by case-insensitive name, or nil if not found.
func (m *MemoryDB) GetMCPServerByName(name string) (*MCPServer, error) {
	clean := strings.TrimSpace(name)
	if clean == "" {
		return nil, nil
	}
	row := m.sql.QueryRow(`
		SELECT id, name, transport, command, args_json, cwd, url,
		       env_json, headers_json, description, enabled, created_at, updated_at
		FROM mcp_servers WHERE LOWER(name) = LOWER(?)
	`, clean)
	srv, err := scanMCPServer(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return srv, err
}

// CreateMCPServer validates and inserts a new MCP server configuration.
func (m *MemoryDB) CreateMCPServer(in MCPServerInput) (*MCPServer, error) {
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	norm, err := normalizeAndValidateMCP(
		in.Name, in.Transport, in.Command, in.Args, in.Cwd,
		in.URL, in.Env, in.Headers, in.Description, enabled,
	)
	if err != nil {
		return nil, err
	}

	argsBytes, err := json.Marshal(norm.Args)
	if err != nil {
		return nil, err
	}
	envBytes, err := json.Marshal(norm.Env)
	if err != nil {
		return nil, err
	}
	headersBytes, err := json.Marshal(norm.Headers)
	if err != nil {
		return nil, err
	}
	enabledInt := 0
	if norm.Enabled {
		enabledInt = 1
	}
	now := UTCNow()

	res, err := m.sql.Exec(`
		INSERT INTO mcp_servers (
			name, transport, command, args_json, cwd, url,
			env_json, headers_json, description, enabled, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		norm.Name, norm.Transport, norm.Command, string(argsBytes), norm.Cwd, norm.URL,
		string(envBytes), string(headersBytes), norm.Description, enabledInt, now, now,
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, fmt.Errorf("an MCP server named %q already exists", norm.Name)
		}
		return nil, err
	}
	id, _ := res.LastInsertId()
	return m.GetMCPServer(id)
}

func parsePatchStringSlice(v any) ([]string, error) {
	switch t := v.(type) {
	case nil:
		return []string{}, nil
	case []string:
		return normalizeStringSlice(t), nil
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			s, ok := item.(string)
			if !ok {
				return nil, errors.New("args must be an array of strings")
			}
			out = append(out, s)
		}
		return out, nil
	default:
		return nil, errors.New("args must be an array of strings")
	}
}

func parsePatchStringMap(v any, label string) (map[string]string, error) {
	switch t := v.(type) {
	case nil:
		return map[string]string{}, nil
	case map[string]string:
		return normalizeStringMap(t, label)
	case map[string]any:
		out := make(map[string]string, len(t))
		for k, val := range t {
			trimmed := strings.TrimSpace(k)
			if trimmed == "" {
				return nil, fmt.Errorf("%s keys cannot be empty", label)
			}
			s, ok := val.(string)
			if !ok {
				return nil, fmt.Errorf("%s values must be strings", label)
			}
			out[trimmed] = s
		}
		return out, nil
	default:
		return nil, fmt.Errorf("%s must be an object mapping strings to strings", label)
	}
}

// UpdateMCPServer partially or fully updates an existing MCP server by ID.
func (m *MemoryDB) UpdateMCPServer(id int64, patch map[string]any) (*MCPServer, error) {
	existing, err := m.GetMCPServer(id)
	if err != nil || existing == nil {
		return existing, err
	}

	name := existing.Name
	if v, ok := patch["name"]; ok {
		s, ok := v.(string)
		if !ok {
			return nil, errors.New("name must be a string")
		}
		name = s
	}
	transport := existing.Transport
	if v, ok := patch["transport"]; ok {
		s, ok := v.(string)
		if !ok {
			return nil, errors.New("transport must be a string")
		}
		transport = s
	}
	command := existing.Command
	if v, ok := patch["command"]; ok {
		if v == nil {
			command = ""
		} else if s, ok := v.(string); ok {
			command = s
		} else {
			return nil, errors.New("command must be a string")
		}
	}
	args := existing.Args
	if v, ok := patch["args"]; ok {
		parsed, err := parsePatchStringSlice(v)
		if err != nil {
			return nil, err
		}
		args = parsed
	}
	cwd := existing.Cwd
	if v, ok := patch["cwd"]; ok {
		if v == nil {
			cwd = ""
		} else if s, ok := v.(string); ok {
			cwd = s
		} else {
			return nil, errors.New("cwd must be a string")
		}
	}
	rawURL := existing.URL
	if v, ok := patch["url"]; ok {
		if v == nil {
			rawURL = ""
		} else if s, ok := v.(string); ok {
			if existing.URL != "" && strings.TrimSpace(s) == MaskURLSecrets(existing.URL) {
				rawURL = existing.URL
			} else {
				rawURL = s
			}
		} else {
			return nil, errors.New("url must be a string")
		}
	}
	env := existing.Env
	if v, ok := patch["env"]; ok {
		parsed, err := parsePatchStringMap(v, "env")
		if err != nil {
			return nil, err
		}
		for k, val := range parsed {
			if val == SecretMask {
				if prev, exists := existing.Env[k]; exists {
					parsed[k] = prev
				}
			}
		}
		env = parsed
	}
	headers := existing.Headers
	if v, ok := patch["headers"]; ok {
		parsed, err := parsePatchStringMap(v, "header")
		if err != nil {
			return nil, err
		}
		for k, val := range parsed {
			if val == SecretMask {
				if prev, exists := existing.Headers[k]; exists {
					parsed[k] = prev
				}
			}
		}
		headers = parsed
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
	enabled := existing.Enabled
	if v, ok := patch["enabled"]; ok {
		b, ok := v.(bool)
		if !ok {
			return nil, errors.New("enabled must be a boolean")
		}
		enabled = b
	}

	norm, err := normalizeAndValidateMCP(name, transport, command, args, cwd, rawURL, env, headers, desc, enabled)
	if err != nil {
		return nil, err
	}

	argsBytes, err := json.Marshal(norm.Args)
	if err != nil {
		return nil, err
	}
	envBytes, err := json.Marshal(norm.Env)
	if err != nil {
		return nil, err
	}
	headersBytes, err := json.Marshal(norm.Headers)
	if err != nil {
		return nil, err
	}
	enabledInt := 0
	if norm.Enabled {
		enabledInt = 1
	}

	_, err = m.sql.Exec(`
		UPDATE mcp_servers
		SET name = ?, transport = ?, command = ?, args_json = ?, cwd = ?, url = ?,
		    env_json = ?, headers_json = ?, description = ?, enabled = ?, updated_at = ?
		WHERE id = ?
	`,
		norm.Name, norm.Transport, norm.Command, string(argsBytes), norm.Cwd, norm.URL,
		string(envBytes), string(headersBytes), norm.Description, enabledInt, UTCNow(), id,
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, fmt.Errorf("an MCP server named %q already exists", norm.Name)
		}
		return nil, err
	}
	return m.GetMCPServer(id)
}

// DeleteMCPServer removes an MCP server by ID.
func (m *MemoryDB) DeleteMCPServer(id int64) (bool, error) {
	res, err := m.sql.Exec("DELETE FROM mcp_servers WHERE id = ?", id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
