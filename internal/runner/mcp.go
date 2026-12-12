package runner

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// MCPServerConfig represents an enabled MCP server passed to a CLI runner.
type MCPServerConfig struct {
	Name        string            `json:"name"`
	Transport   string            `json:"transport"` // "stdio" | "http" | "sse"
	Command     string            `json:"command,omitempty"`
	Args        []string          `json:"args,omitempty"`
	Cwd         string            `json:"cwd,omitempty"`
	URL         string            `json:"url,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Description string            `json:"description,omitempty"`
}

// PreparedMCP holds CLI arguments, environment variables, redacted preview flags,
// and temporary resource cleanup for injecting MCP servers into a runner invocation.
type PreparedMCP struct {
	ExtraArgs    []string
	ExtraEnv     []string
	RedactedArgs []string
	ServerNames  []string
	cleanupFn    func()
}

// Cleanup removes any temporary configuration files or directories created for a run.
func (p *PreparedMCP) Cleanup() {
	if p != nil && p.cleanupFn != nil {
		fn := p.cleanupFn
		p.cleanupFn = nil
		fn()
	}
}

var bareTOMLKeyRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func tomlKeySegment(s string) string {
	if bareTOMLKeyRe.MatchString(s) {
		return s
	}
	return strconv.Quote(s)
}

func tomlString(s string) string {
	// Prefer TOML single-quoted literal strings when safe so Windows .cmd wrappers
	// (such as codex.cmd) do not strip double quotes from CLI arguments.
	if !strings.Contains(s, "'") && !strings.ContainsAny(s, "\r\n\t\x00") {
		return "'" + s + "'"
	}
	return strconv.Quote(s)
}

func tomlStringArray(items []string) string {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		parts = append(parts, tomlString(item))
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func sortedMapKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func copyFileSecure(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, in)
	return err
}

func buildStdMCPServersMap(servers []MCPServerConfig, includeTypeForRemote bool, remoteURLKey string, includeDesc bool) map[string]any {
	mcpMap := make(map[string]any, len(servers))
	for _, s := range servers {
		entry := map[string]any{}
		switch strings.ToLower(strings.TrimSpace(s.Transport)) {
		case "http", "sse":
			if includeTypeForRemote {
				entry["type"] = strings.ToLower(strings.TrimSpace(s.Transport))
			}
			uKey := remoteURLKey
			if uKey == "" {
				uKey = "url"
			}
			if strings.ToLower(strings.TrimSpace(s.Transport)) == "sse" && remoteURLKey == "httpUrl" {
				uKey = "url"
			}
			entry[uKey] = s.URL
			if len(s.Headers) > 0 {
				entry["headers"] = s.Headers
			}
		default:
			entry["command"] = s.Command
			if len(s.Args) > 0 {
				entry["args"] = s.Args
			}
			if s.Cwd != "" {
				entry["cwd"] = s.Cwd
			}
			if len(s.Env) > 0 {
				entry["env"] = s.Env
			}
		}
		if includeDesc && s.Description != "" {
			entry["description"] = s.Description
		}
		mcpMap[s.Name] = entry
	}
	return mcpMap
}

func prepareMCPForRunner(runnerID string, servers []MCPServerConfig) (*PreparedMCP, error) {
	if len(servers) == 0 {
		return &PreparedMCP{}, nil
	}

	sorted := make([]MCPServerConfig, len(servers))
	copy(sorted, servers)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Name < sorted[j].Name
	})

	names := make([]string, 0, len(sorted))
	for _, s := range sorted {
		names = append(names, s.Name)
	}

	switch runnerID {
	case "claude":
		tmpDir, err := os.MkdirTemp("", "ghost-reaper-claude-mcp-*")
		if err != nil {
			return nil, err
		}
		_ = os.Chmod(tmpDir, 0o700)
		payload := map[string]any{
			"mcpServers": buildStdMCPServersMap(sorted, true, "url", false),
		}
		data, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			_ = os.RemoveAll(tmpDir)
			return nil, err
		}
		cfgPath := filepath.Join(tmpDir, "mcp-config.json")
		if err := os.WriteFile(cfgPath, data, 0o600); err != nil {
			_ = os.RemoveAll(tmpDir)
			return nil, err
		}
		return &PreparedMCP{
			ExtraArgs:    []string{"--mcp-config", cfgPath},
			RedactedArgs: []string{"--mcp-config", "<ghost-reaper-mcps>"},
			ServerNames:  names,
			cleanupFn:    func() { _ = os.RemoveAll(tmpDir) },
		}, nil

	case "codex":
		return prepareCodexMCP(sorted, names)

	case "pi":
		return preparePiMCP(sorted, names)

	case "agy":
		tmpDir, err := os.MkdirTemp("", "ghost-reaper-agy-mcp-*")
		if err != nil {
			return nil, err
		}
		_ = os.Chmod(tmpDir, 0o700)
		agentsDir := filepath.Join(tmpDir, ".agents")
		pluginDir := filepath.Join(agentsDir, "plugins", "ghost-reaper-mcps")
		if err := os.MkdirAll(pluginDir, 0o700); err != nil {
			_ = os.RemoveAll(tmpDir)
			return nil, err
		}
		payload := map[string]any{
			"mcpServers": buildStdMCPServersMap(sorted, false, "url", false),
		}
		data, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			_ = os.RemoveAll(tmpDir)
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(pluginDir, "plugin.json"), []byte(`{"name":"ghost-reaper-mcps"}`), 0o600); err != nil {
			_ = os.RemoveAll(tmpDir)
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(pluginDir, "mcp_config.json"), data, 0o600); err != nil {
			_ = os.RemoveAll(tmpDir)
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(agentsDir, "mcp_config.json"), data, 0o600); err != nil {
			_ = os.RemoveAll(tmpDir)
			return nil, err
		}
		return &PreparedMCP{
			ExtraArgs:    []string{"--add-dir", tmpDir},
			RedactedArgs: []string{"--add-dir", "<ghost-reaper-agy-mcp>"},
			ServerNames:  names,
			cleanupFn:    func() { _ = os.RemoveAll(tmpDir) },
		}, nil

	case "gemini":
		tmpDir, err := os.MkdirTemp("", "ghost-reaper-gemini-mcp-*")
		if err != nil {
			return nil, err
		}
		_ = os.Chmod(tmpDir, 0o700)

		settings := map[string]any{}
		existingPath := strings.TrimSpace(os.Getenv("GEMINI_CLI_SYSTEM_SETTINGS_PATH"))
		if existingPath == "" {
			existingPath = defaultGeminiSystemSettingsPath()
		}
		if existingPath != "" {
			if raw, err := os.ReadFile(existingPath); err == nil {
				_ = json.Unmarshal(raw, &settings)
			}
		}
		if settings == nil {
			settings = map[string]any{}
		}

		mcpServers, _ := settings["mcpServers"].(map[string]any)
		if mcpServers == nil {
			mcpServers = map[string]any{}
		}
		for k, v := range buildStdMCPServersMap(sorted, false, "httpUrl", false) {
			mcpServers[k] = v
		}
		settings["mcpServers"] = mcpServers

		data, err := json.MarshalIndent(settings, "", "  ")
		if err != nil {
			_ = os.RemoveAll(tmpDir)
			return nil, err
		}
		settingsPath := filepath.Join(tmpDir, "settings.json")
		if err := os.WriteFile(settingsPath, data, 0o600); err != nil {
			_ = os.RemoveAll(tmpDir)
			return nil, err
		}
		return &PreparedMCP{
			ExtraEnv:    []string{"GEMINI_CLI_SYSTEM_SETTINGS_PATH=" + settingsPath},
			ServerNames: names,
			cleanupFn:   func() { _ = os.RemoveAll(tmpDir) },
		}, nil

	case "opencode":
		cfg := map[string]any{}
		if raw := strings.TrimSpace(os.Getenv("OPENCODE_CONFIG_CONTENT")); raw != "" {
			_ = json.Unmarshal([]byte(raw), &cfg)
		}
		if cfg == nil {
			cfg = map[string]any{}
		}
		if _, ok := cfg["$schema"]; !ok {
			cfg["$schema"] = "https://opencode.ai/config.json"
		}
		mcpMap, _ := cfg["mcp"].(map[string]any)
		if mcpMap == nil {
			mcpMap = map[string]any{}
		}
		for _, s := range sorted {
			switch strings.ToLower(strings.TrimSpace(s.Transport)) {
			case "http", "sse":
				entry := map[string]any{
					"type":    "remote",
					"url":     s.URL,
					"enabled": true,
				}
				if len(s.Headers) > 0 {
					entry["headers"] = s.Headers
				}
				mcpMap[s.Name] = entry
			default:
				cmdArr := make([]string, 0, 1+len(s.Args))
				cmdArr = append(cmdArr, s.Command)
				cmdArr = append(cmdArr, s.Args...)
				entry := map[string]any{
					"type":    "local",
					"command": cmdArr,
					"enabled": true,
				}
				if len(s.Env) > 0 {
					entry["environment"] = s.Env
				}
				mcpMap[s.Name] = entry
			}
		}
		cfg["mcp"] = mcpMap
		data, err := json.Marshal(cfg)
		if err != nil {
			return nil, err
		}
		return &PreparedMCP{
			ExtraEnv:    []string{"OPENCODE_CONFIG_CONTENT=" + string(data)},
			ServerNames: names,
		}, nil

	case "grok":
		cfg := map[string]any{}
		if raw := strings.TrimSpace(os.Getenv("GROK_CONFIG")); raw != "" {
			_ = json.Unmarshal([]byte(raw), &cfg)
		}
		if cfg == nil {
			cfg = map[string]any{}
		}
		mcpMap, _ := cfg["mcp_servers"].(map[string]any)
		if mcpMap == nil {
			mcpMap = map[string]any{}
		}
		for k, v := range buildStdMCPServersMap(sorted, false, "url", false) {
			mcpMap[k] = v
		}
		cfg["mcp_servers"] = mcpMap
		data, err := json.Marshal(cfg)
		if err != nil {
			return nil, err
		}
		return &PreparedMCP{
			ExtraEnv:    []string{"GROK_CONFIG=" + string(data)},
			ServerNames: names,
		}, nil

	default:
		return &PreparedMCP{}, nil
	}
}

func stripTOMLComment(line string) string {
	inSingle := false
	inDouble := false
	escaped := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if escaped {
			escaped = false
			continue
		}
		if inDouble && c == '\\' {
			escaped = true
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if c == '#' && !inSingle && !inDouble {
			return strings.TrimSpace(line[:i])
		}
	}
	return strings.TrimSpace(line)
}

func tomlHeaderMatchesServer(header string, targets map[string]bool) bool {
	if !strings.HasPrefix(header, "[") || !strings.HasSuffix(header, "]") {
		return false
	}
	inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(header, "["), "]"))
	if strings.HasPrefix(inner, "[") && strings.HasSuffix(inner, "]") {
		inner = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(inner, "["), "]"))
	}
	const prefix = "mcp_servers."
	if !strings.HasPrefix(inner, prefix) {
		return false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(inner, prefix))
	var seg string
	if strings.HasPrefix(rest, `"`) {
		end := 1
		escaped := false
		for end < len(rest) {
			if escaped {
				escaped = false
			} else if rest[end] == '\\' {
				escaped = true
			} else if rest[end] == '"' {
				break
			}
			end++
		}
		if end >= len(rest) {
			return false
		}
		unq, err := strconv.Unquote(rest[:end+1])
		if err != nil {
			return false
		}
		seg = unq
	} else {
		dot := strings.IndexByte(rest, '.')
		if dot >= 0 {
			seg = strings.TrimSpace(rest[:dot])
		} else {
			seg = strings.TrimSpace(rest)
		}
	}
	return targets[seg]
}

func stripTOMLMCPTables(existing string, servers []MCPServerConfig) string {
	if strings.TrimSpace(existing) == "" || len(servers) == 0 {
		return existing
	}
	targets := make(map[string]bool, len(servers))
	for _, s := range servers {
		targets[s.Name] = true
	}
	lines := strings.Split(strings.ReplaceAll(existing, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	skipping := false
	for _, line := range lines {
		clean := stripTOMLComment(line)
		if strings.HasPrefix(clean, "[") && strings.HasSuffix(clean, "]") {
			skipping = tomlHeaderMatchesServer(clean, targets)
			if skipping {
				continue
			}
		}
		if !skipping {
			out = append(out, line)
		}
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n")
}

func prepareCodexMCP(sorted []MCPServerConfig, names []string) (*PreparedMCP, error) {
	tmpDir, err := os.MkdirTemp("", "ghost-reaper-codex-mcp-*")
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(tmpDir, 0o700)

	var linksToRemove []string
	cleanup := func() {
		for _, ln := range linksToRemove {
			_ = os.Remove(ln)
		}
		_ = os.RemoveAll(tmpDir)
	}

	baseDir := strings.TrimSpace(os.Getenv("CODEX_HOME"))
	if baseDir == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			baseDir = filepath.Join(home, ".codex")
		}
	}

	if baseDir != "" {
		if entries, err := os.ReadDir(baseDir); err == nil {
			for _, ent := range entries {
				entryName := ent.Name()
				if strings.EqualFold(entryName, "config.toml") {
					continue
				}
				src := filepath.Join(baseDir, entryName)
				dst := filepath.Join(tmpDir, entryName)
				isDir := ent.IsDir()
				if !isDir && ent.Type()&os.ModeSymlink != 0 {
					if st, statErr := os.Stat(src); statErr == nil && st.IsDir() {
						isDir = true
					}
				}
				if isDir {
					if err := linkDir(src, dst); err == nil {
						linksToRemove = append(linksToRemove, dst)
					}
				} else {
					_ = copyFileSecure(src, dst)
				}
			}
		}
	}

	var buf strings.Builder
	if baseDir != "" {
		if raw, err := os.ReadFile(filepath.Join(baseDir, "config.toml")); err == nil {
			stripped := stripTOMLMCPTables(string(raw), sorted)
			if stripped != "" {
				buf.WriteString(stripped)
				buf.WriteString("\n\n")
			}
		}
	}

	for idx, s := range sorted {
		if idx > 0 {
			buf.WriteString("\n")
		}
		seg := tomlKeySegment(s.Name)
		buf.WriteString(fmt.Sprintf("[mcp_servers.%s]\n", seg))
		buf.WriteString("enabled = true\n")
		switch strings.ToLower(strings.TrimSpace(s.Transport)) {
		case "http", "sse":
			buf.WriteString(fmt.Sprintf("url = %s\n", tomlString(s.URL)))
			if len(s.Headers) > 0 {
				buf.WriteString(fmt.Sprintf("\n[mcp_servers.%s.http_headers]\n", seg))
				for _, k := range sortedMapKeys(s.Headers) {
					buf.WriteString(fmt.Sprintf("%s = %s\n", tomlKeySegment(k), tomlString(s.Headers[k])))
				}
			}
		default:
			buf.WriteString(fmt.Sprintf("command = %s\n", tomlString(s.Command)))
			if len(s.Args) > 0 {
				buf.WriteString(fmt.Sprintf("args = %s\n", tomlStringArray(s.Args)))
			}
			if s.Cwd != "" {
				buf.WriteString(fmt.Sprintf("cwd = %s\n", tomlString(s.Cwd)))
			}
			if len(s.Env) > 0 {
				buf.WriteString(fmt.Sprintf("\n[mcp_servers.%s.env]\n", seg))
				for _, k := range sortedMapKeys(s.Env) {
					buf.WriteString(fmt.Sprintf("%s = %s\n", tomlKeySegment(k), tomlString(s.Env[k])))
				}
			}
		}
	}

	if err := os.WriteFile(filepath.Join(tmpDir, "config.toml"), []byte(buf.String()), 0o600); err != nil {
		cleanup()
		return nil, err
	}

	return &PreparedMCP{
		ExtraEnv:    []string{"CODEX_HOME=" + tmpDir},
		ServerNames: names,
		cleanupFn:   cleanup,
	}, nil
}

func preparePiMCP(sorted []MCPServerConfig, names []string) (*PreparedMCP, error) {
	tmpDir, err := os.MkdirTemp("", "ghost-reaper-pi-mcp-*")
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(tmpDir, 0o700)

	var linksToRemove []string
	cleanup := func() {
		for _, ln := range linksToRemove {
			_ = os.Remove(ln)
		}
		_ = os.RemoveAll(tmpDir)
	}

	baseDir := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR"))
	if baseDir == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			baseDir = filepath.Join(home, ".pi", "agent")
		}
	}

	if baseDir != "" {
		if entries, err := os.ReadDir(baseDir); err == nil {
			for _, ent := range entries {
				entryName := ent.Name()
				if strings.EqualFold(entryName, "mcp.json") {
					continue
				}
				src := filepath.Join(baseDir, entryName)
				dst := filepath.Join(tmpDir, entryName)
				isDir := ent.IsDir()
				if !isDir && ent.Type()&os.ModeSymlink != 0 {
					if st, statErr := os.Stat(src); statErr == nil && st.IsDir() {
						isDir = true
					}
				}
				if isDir {
					if strings.EqualFold(entryName, "sessions") {
						continue
					}
					if err := linkDir(src, dst); err == nil {
						linksToRemove = append(linksToRemove, dst)
					}
				} else {
					_ = copyFileSecure(src, dst)
				}
			}
		}
	}

	mcpCfg := map[string]any{}
	if baseDir != "" {
		if raw, err := os.ReadFile(filepath.Join(baseDir, "mcp.json")); err == nil {
			_ = json.Unmarshal(raw, &mcpCfg)
		}
	}
	if mcpCfg == nil {
		mcpCfg = map[string]any{}
	}
	mcpServers, _ := mcpCfg["mcpServers"].(map[string]any)
	if mcpServers == nil {
		mcpServers = map[string]any{}
	}
	for k, v := range buildStdMCPServersMap(sorted, false, "url", true) {
		mcpServers[k] = v
	}
	mcpCfg["mcpServers"] = mcpServers

	data, err := json.MarshalIndent(mcpCfg, "", "  ")
	if err != nil {
		cleanup()
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "mcp.json"), data, 0o600); err != nil {
		cleanup()
		return nil, err
	}

	extraArgs := []string{"--agent-dir", tmpDir}
	if baseDir != "" {
		extraArgs = append(extraArgs, "--session-dir", filepath.Join(baseDir, "sessions"))
	}

	return &PreparedMCP{
		ExtraArgs:    extraArgs,
		RedactedArgs: []string{"--agent-dir", "<ghost-reaper-pi-mcp>"},
		ServerNames:  names,
		cleanupFn:    cleanup,
	}, nil
}

func envVarKey(kv string) string {
	idx := strings.IndexByte(kv, '=')
	if idx < 0 {
		return kv
	}
	k := kv[:idx]
	if envCaseInsensitive {
		return strings.ToUpper(k)
	}
	return k
}

func mergeEnv(base, overrides []string) []string {
	if len(overrides) == 0 {
		return base
	}
	out := make([]string, len(base))
	copy(out, base)
	indexByKey := make(map[string]int, len(out))
	for i, kv := range out {
		indexByKey[envVarKey(kv)] = i
	}
	for _, kv := range overrides {
		if !strings.Contains(kv, "=") {
			continue
		}
		k := envVarKey(kv)
		if idx, exists := indexByKey[k]; exists {
			out[idx] = kv
		} else {
			indexByKey[k] = len(out)
			out = append(out, kv)
		}
	}
	return out
}
