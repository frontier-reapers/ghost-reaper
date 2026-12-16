package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// ModelOption describes a dynamically detected or built-in model for a CLI runner.
type ModelOption struct {
	ID               string   `json:"id"`
	Label            string   `json:"label"`
	Group            string   `json:"group,omitempty"`
	IsDefault        bool     `json:"is_default,omitempty"`
	SupportsThinking *bool    `json:"supports_thinking,omitempty"`
	ThinkingLevels   []string `json:"thinking_levels,omitempty"`
	DefaultThinking  string   `json:"default_thinking,omitempty"`
	EncodedThinking  string   `json:"encoded_thinking,omitempty"`
}

// RunnerCapabilities holds live-probed model and thinking-level capabilities for a CLI binary.
type RunnerCapabilities struct {
	Models                 []ModelOption
	ModelsSource           string
	ThinkingLevels         []string
	ThinkingSource         string
	SupportsThinking       *bool
	ThinkingEncodedInModel bool
}

// RunOptions holds per-invocation flags passed when launching or resuming a CLI runner.
type RunOptions struct {
	Model           string
	ThinkingLevel   string
	SkipPermissions bool
	MCPArgs         []string
	MCPEnv          []string
	ExtraEnv        []string
}

// RunnerSpec defines how a supported CLI agent is detected and invoked in NDJSON stream mode.
type RunnerSpec struct {
	ID                      string
	Label                   string
	Binary                  string
	SkipPermissionsFlag     string
	SupportsSkipPermissions bool
	PermissionNote          string
	MCPNote                 string
	SupportsModel           bool
	ModelFlag               string
	SupportsThinking        bool
	ThinkingFlag            string
	ThinkingLevels          []string
	ThinkingNote            string
	DefaultModels           []ModelOption
	ProbeCapabilities       func(binPath string) RunnerCapabilities
	PromptViaStdin          bool
	BuildEnv                func(opts RunOptions) []string
	BuildArgs               func(prompt string, opts RunOptions) []string
	BuildResumeArgs         func(sessionID, prompt string, opts RunOptions) []string
}

// RunnerInfo is the JSON-serializable capability and detection status returned to the dashboard.
type RunnerInfo struct {
	ID                      string        `json:"id"`
	Label                   string        `json:"label"`
	Binary                  string        `json:"binary"`
	Available               bool          `json:"available"`
	Path                    string        `json:"path,omitempty"`
	Version                 string        `json:"version,omitempty"`
	SupportsSkipPermissions bool          `json:"supports_skip_permissions"`
	SkipPermissionsFlag     string        `json:"skip_permissions_flag,omitempty"`
	PermissionNote          string        `json:"permission_note,omitempty"`
	MCPNote                 string        `json:"mcp_note,omitempty"`
	SupportsModel           bool          `json:"supports_model"`
	ModelFlag               string        `json:"model_flag,omitempty"`
	ModelsSource            string        `json:"models_source,omitempty"`
	SupportsThinking        bool          `json:"supports_thinking"`
	ThinkingFlag            string        `json:"thinking_flag,omitempty"`
	ThinkingLevels          []string      `json:"thinking_levels,omitempty"`
	ThinkingSource          string        `json:"thinking_source,omitempty"`
	ThinkingEncodedInModel  bool          `json:"thinking_encoded_in_model,omitempty"`
	ThinkingNote            string        `json:"thinking_note,omitempty"`
	Models                  []ModelOption `json:"models,omitempty"`
}

// ValidateThinkingLevel checks whether level is valid against the static RunnerSpec list.
func (s RunnerSpec) ValidateThinkingLevel(level string) (string, bool) {
	return validateLevelAgainst(level, s.SupportsThinking, s.ThinkingLevels)
}

// ValidateThinkingForRunner validates level against detected RunnerInfo and selected model capabilities.
func ValidateThinkingForRunner(info RunnerInfo, spec RunnerSpec, modelID, level string) (string, bool) {
	clean := strings.ToLower(strings.TrimSpace(level))
	if clean == "" {
		return "", true
	}

	if modelID = strings.TrimSpace(modelID); modelID != "" {
		for _, m := range info.Models {
			if m.ID == modelID {
				if m.SupportsThinking != nil && !*m.SupportsThinking {
					return "", false
				}
				if len(m.ThinkingLevels) > 0 {
					return validateLevelAgainst(clean, true, m.ThinkingLevels)
				}
				break
			}
		}
	}

	levels := info.ThinkingLevels
	if len(levels) == 0 {
		levels = spec.ThinkingLevels
	}
	return validateLevelAgainst(clean, info.SupportsThinking, levels)
}

var encodedThinkingSuffixes = []string{
	"none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent",
}

// InferEncodedThinking extracts a trailing thinking/reasoning level encoded in a model ID (e.g. "-high" or ":xhigh").
func InferEncodedThinking(modelID string) string {
	lower := strings.ToLower(strings.TrimSpace(modelID))
	if lower == "" {
		return ""
	}
	for _, sep := range []string{":", "-"} {
		for _, lvl := range encodedThinkingSuffixes {
			if strings.HasSuffix(lower, sep+lvl) {
				return lvl
			}
		}
	}
	return ""
}

func annotateEncodedThinking(models []ModelOption) ([]ModelOption, bool) {
	if len(models) == 0 {
		return models, false
	}
	out := make([]ModelOption, len(models))
	encodedCount := 0
	for i, m := range models {
		enc := InferEncodedThinking(m.ID)
		if enc != "" {
			encodedCount++
			m.EncodedThinking = enc
		}
		out[i] = m
	}
	return out, encodedCount*2 >= len(out)
}

func validateLevelAgainst(level string, supported bool, allowed []string) (string, bool) {
	clean := strings.ToLower(strings.TrimSpace(level))
	if clean == "" {
		return "", true
	}
	if !supported {
		return "", false
	}
	for _, item := range allowed {
		if strings.EqualFold(item, clean) {
			return strings.ToLower(item), true
		}
	}
	return "", false
}

var catalog = []RunnerSpec{
	{
		ID:                      "agy",
		Label:                   "Antigravity CLI (agy)",
		Binary:                  "agy",
		SupportsSkipPermissions: true,
		SkipPermissionsFlag:     "--dangerously-skip-permissions",
		PermissionNote:          "Auto-approves all tool permission requests without prompting.",
		MCPNote:                 "Injected via --add-dir workspace .agents/mcp_config.json & plugin bundle (ghost-reaper-mcps_* with authoritative routing rules alongside global agy MCPs).",
		SupportsModel:           true,
		ModelFlag:               "--model",
		SupportsThinking:        true,
		ThinkingFlag:            "--effort",
		ThinkingLevels:          []string{"none", "low", "medium", "high", "xhigh", "max"},
		ProbeCapabilities:       probeAgyCapabilities,
		PromptViaStdin:          false,
		BuildArgs: func(prompt string, opts RunOptions) []string {
			args := []string{"-p", prompt, "--output-format", "stream-json"}
			if opts.Model != "" {
				args = append(args, "--model", opts.Model)
			}
			if opts.ThinkingLevel != "" {
				args = append(args, "--effort", opts.ThinkingLevel)
			}
			if opts.SkipPermissions {
				args = append(args, "--dangerously-skip-permissions")
			}
			if len(opts.MCPArgs) > 0 {
				args = append(args, opts.MCPArgs...)
			}
			return args
		},
		BuildResumeArgs: func(sessionID, prompt string, opts RunOptions) []string {
			args := []string{"--conversation", sessionID, "-p", prompt, "--output-format", "stream-json"}
			if opts.Model != "" {
				args = append(args, "--model", opts.Model)
			}
			if opts.ThinkingLevel != "" {
				args = append(args, "--effort", opts.ThinkingLevel)
			}
			if opts.SkipPermissions {
				args = append(args, "--dangerously-skip-permissions")
			}
			if len(opts.MCPArgs) > 0 {
				args = append(args, opts.MCPArgs...)
			}
			return args
		},
	},
	{
		ID:                      "pi",
		Label:                   "Pi Coding Agent (pi)",
		Binary:                  "pi",
		SupportsSkipPermissions: true,
		SkipPermissionsFlag:     "--approve",
		PermissionNote:          "Pi executes enabled tools without interactive prompts; checking this adds --approve to trust project-local files.",
		MCPNote:                 "Injected via temporary --agent-dir overlay merging your existing ~/.pi/agent/mcp.json.",
		SupportsModel:           true,
		ModelFlag:               "--model",
		SupportsThinking:        true,
		ThinkingFlag:            "--thinking",
		ThinkingLevels:          []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"},
		ProbeCapabilities:       probePiCapabilities,
		PromptViaStdin:          false,
		BuildArgs: func(prompt string, opts RunOptions) []string {
			args := []string{"-p", "--mode", "json"}
			if opts.Model != "" {
				args = append(args, "--model", opts.Model)
			}
			if opts.ThinkingLevel != "" {
				args = append(args, "--thinking", opts.ThinkingLevel)
			}
			if opts.SkipPermissions {
				args = append(args, "--approve")
			}
			if len(opts.MCPArgs) > 0 {
				args = append(args, opts.MCPArgs...)
			}
			args = append(args, "--", prompt)
			return args
		},
		BuildResumeArgs: func(sessionID, prompt string, opts RunOptions) []string {
			args := []string{"--session", sessionID, "-p", "--mode", "json"}
			if opts.Model != "" {
				args = append(args, "--model", opts.Model)
			}
			if opts.ThinkingLevel != "" {
				args = append(args, "--thinking", opts.ThinkingLevel)
			}
			if opts.SkipPermissions {
				args = append(args, "--approve")
			}
			if len(opts.MCPArgs) > 0 {
				args = append(args, opts.MCPArgs...)
			}
			args = append(args, "--", prompt)
			return args
		},
	},
	{
		ID:                      "gemini",
		Label:                   "Gemini CLI (gemini)",
		Binary:                  "gemini",
		SupportsSkipPermissions: true,
		SkipPermissionsFlag:     "--approval-mode=yolo",
		PermissionNote:          "Auto-approves all tool executions in headless stream-json mode.",
		MCPNote:                 "Injected via GEMINI_CLI_SYSTEM_SETTINGS_PATH merged with your ~/.gemini/settings.json.",
		SupportsModel:           true,
		ModelFlag:               "--model",
		SupportsThinking:        false,
		ThinkingNote:            "Gemini CLI does not expose a CLI thinking-level flag (configure custom aliases in ~/.gemini/settings.json).",
		ProbeCapabilities:       probeGeminiCapabilities,
		PromptViaStdin: false,
		BuildArgs: func(prompt string, opts RunOptions) []string {
			args := []string{"-p", prompt, "--output-format", "stream-json"}
			if opts.Model != "" {
				args = append(args, "--model", opts.Model)
			}
			if opts.SkipPermissions {
				args = append(args, "--approval-mode=yolo")
			}
			return args
		},
		BuildResumeArgs: func(sessionID, prompt string, opts RunOptions) []string {
			args := []string{"--resume", sessionID, "-p", prompt, "--output-format", "stream-json"}
			if opts.Model != "" {
				args = append(args, "--model", opts.Model)
			}
			if opts.SkipPermissions {
				args = append(args, "--approval-mode=yolo")
			}
			return args
		},
	},
	{
		ID:                      "codex",
		Label:                   "Codex CLI (codex)",
		Binary:                  "codex",
		SupportsSkipPermissions: true,
		SkipPermissionsFlag:     "--dangerously-bypass-approvals-and-sandbox",
		PermissionNote:          "Bypasses all approval prompts and sandbox restrictions.",
		MCPNote:                 "Injected via temporary 0700/0600 CODEX_HOME config.toml overlay merged with ~/.codex/config.toml.",
		SupportsModel:           true,
		ModelFlag:               "-m",
		SupportsThinking:        true,
		ThinkingFlag:            "-c model_reasoning_effort",
		ProbeCapabilities:       probeCodexCapabilities,
		PromptViaStdin: true,
		BuildArgs: func(prompt string, opts RunOptions) []string {
			args := []string{"exec", "--json"}
			if opts.Model != "" {
				args = append(args, "-m", opts.Model)
			}
			if opts.ThinkingLevel != "" {
				args = append(args, "-c", "model_reasoning_effort="+opts.ThinkingLevel)
			}
			if opts.SkipPermissions {
				args = append(args, "--dangerously-bypass-approvals-and-sandbox")
			}
			if len(opts.MCPArgs) > 0 {
				args = append(args, opts.MCPArgs...)
			}
			args = append(args, "-")
			return args
		},
		BuildResumeArgs: func(sessionID, prompt string, opts RunOptions) []string {
			args := []string{"exec", "resume", "--json"}
			if opts.Model != "" {
				args = append(args, "-m", opts.Model)
			}
			if opts.ThinkingLevel != "" {
				args = append(args, "-c", "model_reasoning_effort="+opts.ThinkingLevel)
			}
			if opts.SkipPermissions {
				args = append(args, "--dangerously-bypass-approvals-and-sandbox")
			}
			if len(opts.MCPArgs) > 0 {
				args = append(args, opts.MCPArgs...)
			}
			args = append(args, sessionID, "-")
			return args
		},
	},
	{
		ID:                      "claude",
		Label:                   "Claude Code (claude)",
		Binary:                  "claude",
		SupportsSkipPermissions: true,
		SkipPermissionsFlag:     "--dangerously-skip-permissions",
		PermissionNote:          "Auto-approves all tool calls without interactive prompts.",
		MCPNote:                 "Injected via temporary --mcp-config JSON file merged with your existing Claude MCP configs.",
		SupportsModel:           true,
		ModelFlag:               "--model",
		SupportsThinking:        true,
		ThinkingFlag:            "--effort",
		ThinkingLevels:          []string{"low", "medium", "high", "xhigh", "max"},
		ProbeCapabilities:       probeClaudeCapabilities,
		DefaultModels: []ModelOption{
			{ID: "default", Label: "Default (account default)"},
			{ID: "opus", Label: "Opus (alias)"},
			{ID: "sonnet", Label: "Sonnet (alias)"},
			{ID: "haiku", Label: "Haiku (alias)"},
			{ID: "best", Label: "Best (alias)"},
			{ID: "opusplan", Label: "OpusPlan (alias)"},
		},
		PromptViaStdin: true,
		BuildArgs: func(prompt string, opts RunOptions) []string {
			args := []string{"-p", "--output-format", "stream-json", "--verbose"}
			if opts.Model != "" {
				args = append(args, "--model", opts.Model)
			}
			if opts.ThinkingLevel != "" {
				args = append(args, "--effort", opts.ThinkingLevel)
			}
			if opts.SkipPermissions {
				args = append(args, "--dangerously-skip-permissions")
			}
			if len(opts.MCPArgs) > 0 {
				args = append(args, opts.MCPArgs...)
			}
			return args
		},
		BuildResumeArgs: func(sessionID, prompt string, opts RunOptions) []string {
			args := []string{"-r", sessionID, "-p", "--output-format", "stream-json", "--verbose"}
			if opts.Model != "" {
				args = append(args, "--model", opts.Model)
			}
			if opts.ThinkingLevel != "" {
				args = append(args, "--effort", opts.ThinkingLevel)
			}
			if opts.SkipPermissions {
				args = append(args, "--dangerously-skip-permissions")
			}
			if len(opts.MCPArgs) > 0 {
				args = append(args, opts.MCPArgs...)
			}
			return args
		},
	},
	{
		ID:                      "opencode",
		Label:                   "OpenCode (opencode)",
		Binary:                  "opencode",
		SupportsSkipPermissions: true,
		SkipPermissionsFlag:     `OPENCODE_PERMISSION={"*":"allow"}`,
		PermissionNote:          `Sets OPENCODE_PERMISSION={"*":"allow"} so OpenCode auto-approves tool execution in headless mode.`,
		MCPNote:                 "Injected via OPENCODE_CONFIG_CONTENT environment overlay merged with opencode.json.",
		SupportsModel:           true,
		ModelFlag:               "--model",
		SupportsThinking:        true,
		ThinkingFlag:            "--variant",
		ThinkingLevels:          []string{"low", "medium", "high", "max"},
		ProbeCapabilities:       probeOpenCodeCapabilities,
		PromptViaStdin:          false,
		BuildEnv: func(opts RunOptions) []string {
			if opts.SkipPermissions {
				return []string{`OPENCODE_PERMISSION={"*":"allow"}`}
			}
			return nil
		},
		BuildArgs: func(prompt string, opts RunOptions) []string {
			args := []string{"run", "--format", "json"}
			if opts.Model != "" {
				args = append(args, "--model", opts.Model)
			}
			if opts.ThinkingLevel != "" {
				args = append(args, "--variant", opts.ThinkingLevel)
			}
			args = append(args, prompt)
			return args
		},
		BuildResumeArgs: func(sessionID, prompt string, opts RunOptions) []string {
			args := []string{"run", "--session", sessionID, "--format", "json"}
			if opts.Model != "" {
				args = append(args, "--model", opts.Model)
			}
			if opts.ThinkingLevel != "" {
				args = append(args, "--variant", opts.ThinkingLevel)
			}
			args = append(args, prompt)
			return args
		},
	},
	{
		ID:                      "grok",
		Label:                   "Grok CLI (grok)",
		Binary:                  "grok",
		SupportsSkipPermissions: true,
		SkipPermissionsFlag:     "--yolo",
		PermissionNote:          "Auto-approves all tool executions without interactive prompts.",
		MCPNote:                 "Injected via GROK_CONFIG JSON overlay merged with ~/.grok/config.toml.",
		SupportsModel:           true,
		ModelFlag:               "--model",
		SupportsThinking:        true,
		ThinkingFlag:            "--effort",
		ThinkingLevels:          []string{"low", "medium", "high"},
		ProbeCapabilities:       probeGrokCapabilities,
		PromptViaStdin:          false,
		BuildArgs: func(prompt string, opts RunOptions) []string {
			args := []string{"--no-auto-update", "--no-alt-screen", "-p", prompt, "--output-format", "streaming-messages-json"}
			if opts.Model != "" {
				args = append(args, "--model", opts.Model)
			}
			if opts.ThinkingLevel != "" {
				args = append(args, "--effort", opts.ThinkingLevel)
			}
			if opts.SkipPermissions {
				args = append(args, "--yolo")
			}
			return args
		},
		BuildResumeArgs: func(sessionID, prompt string, opts RunOptions) []string {
			args := []string{"--no-auto-update", "--no-alt-screen", "--resume", sessionID, "-p", prompt, "--output-format", "streaming-messages-json"}
			if opts.Model != "" {
				args = append(args, "--model", opts.Model)
			}
			if opts.ThinkingLevel != "" {
				args = append(args, "--effort", opts.ThinkingLevel)
			}
			if opts.SkipPermissions {
				args = append(args, "--yolo")
			}
			return args
		},
	},
}

// LookupSpec returns the RunnerSpec for the given runner ID.
func LookupSpec(id string) (RunnerSpec, bool) {
	for _, s := range catalog {
		if s.ID == id {
			return s, true
		}
	}
	return RunnerSpec{}, false
}

// ResolveBinary locates a CLI executable on PATH.
// On Windows, it explicitly checks .exe, .cmd, .bat in priority order and avoids .ps1 shims.
func ResolveBinary(name string) (string, bool) {
	if strings.TrimSpace(name) == "" {
		return "", false
	}
	if runtime.GOOS != "windows" {
		p, err := exec.LookPath(name)
		if err != nil {
			return "", false
		}
		return p, true
	}
	return resolveBinaryWindows(name, os.Getenv("PATH"))
}

func resolveBinaryWindows(name, pathEnv string) (string, bool) {
	if strings.TrimSpace(name) == "" {
		return "", false
	}
	// If explicit path or already has an allowed extension
	if strings.ContainsAny(name, `/\`) {
		if st, err := os.Stat(name); err == nil && !st.IsDir() {
			return name, true
		}
		return "", false
	}

	exts := []string{".exe", ".cmd", ".bat"}
	lower := strings.ToLower(name)
	hasExt := false
	for _, ext := range exts {
		if strings.HasSuffix(lower, ext) {
			hasExt = true
			break
		}
	}

	for _, dir := range filepath.SplitList(pathEnv) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		if hasExt {
			cand := filepath.Join(dir, name)
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand, true
			}
			continue
		}
		for _, ext := range exts {
			cand := filepath.Join(dir, name+ext)
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand, true
			}
		}
	}
	return "", false
}

func probeVersion(binPath string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, binPath, "--version")
	configureCmd(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	_ = cmd.Run()

	for _, raw := range []string{stdout.String(), stderr.String()} {
		for _, line := range strings.Split(raw, "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed != "" {
				if len(trimmed) > 80 {
					return trimmed[:80]
				}
				return trimmed
			}
		}
	}
	return ""
}

func runProbeCombined(binPath string, timeout time.Duration, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, binPath, args...)
	configureCmd(cmd)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	_ = cmd.Run()
	return buf.String()
}

func boolPtr(b bool) *bool {
	return &b
}

func dedupeLowerStrings(items []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, item := range items {
		clean := strings.ToLower(strings.TrimSpace(item))
		if clean == "" || seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	return out
}

var levelTokenRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

func parseDelimitedTokens(s string) []string {
	var raw []string
	for _, part := range strings.FieldsFunc(s, func(r rune) bool {
		return r == '|' || r == ',' || r == '/' || r == ' ' || r == '\t'
	}) {
		clean := strings.ToLower(strings.Trim(strings.TrimSpace(part), "().:;[]'\""))
		if clean == "" || clean == "or" || !levelTokenRe.MatchString(clean) {
			continue
		}
		raw = append(raw, clean)
	}
	return dedupeLowerStrings(raw)
}

var parenGroupRe = regexp.MustCompile(`\(([^()]+)\)`)

func parseParenOptionsAfterFlag(raw, flag string) []string {
	for _, line := range strings.Split(raw, "\n") {
		if !strings.Contains(line, flag) {
			continue
		}
		matches := parenGroupRe.FindAllStringSubmatch(line, -1)
		for _, m := range matches {
			if strings.Contains(m[1], "|") || strings.Contains(m[1], ",") {
				if tokens := parseDelimitedTokens(m[1]); len(tokens) > 0 {
					return tokens
				}
			}
		}
	}
	return nil
}

func parseAgyModelsOutput(raw string) []ModelOption {
	var out []ModelOption
	seen := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		parts := strings.SplitN(trimmed, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		id := strings.TrimSpace(parts[0])
		label := strings.TrimSpace(parts[1])
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if label == "" {
			label = id
		}
		out = append(out, ModelOption{ID: id, Label: label})
	}
	return out
}

func parseAgyHelpThinkingLevels(raw string) []string {
	return parseParenOptionsAfterFlag(raw, "--effort")
}

func probeAgyCapabilities(binPath string) RunnerCapabilities {
	caps := RunnerCapabilities{
		Models: parseAgyModelsOutput(runProbeCombined(binPath, 6*time.Second, "models")),
	}
	if len(caps.Models) > 0 {
		caps.ModelsSource = "agy models"
	}
	if levels := parseAgyHelpThinkingLevels(runProbeCombined(binPath, 4*time.Second, "--help")); len(levels) > 0 {
		caps.ThinkingLevels = levels
		caps.ThinkingSource = "agy --help"
	}
	return caps
}

func parsePiModelsOutput(raw string) []ModelOption {
	var out []ModelOption
	seen := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if strings.EqualFold(fields[0], "provider") && strings.EqualFold(fields[1], "model") {
			continue
		}
		prov := strings.TrimSpace(fields[0])
		mod := strings.TrimSpace(fields[1])
		if prov == "" || mod == "" {
			continue
		}
		id := prov + "/" + mod
		if seen[id] {
			continue
		}
		seen[id] = true
		opt := ModelOption{
			ID:    id,
			Label: mod,
			Group: prov,
		}
		if len(fields) >= 5 {
			tVal := strings.ToLower(strings.TrimSpace(fields[4]))
			if tVal == "yes" || tVal == "true" {
				opt.SupportsThinking = boolPtr(true)
			} else if tVal == "no" || tVal == "false" {
				opt.SupportsThinking = boolPtr(false)
			}
		}
		out = append(out, opt)
	}
	return out
}

func parsePiHelpThinkingLevels(raw string) []string {
	if lvls := parseParenOptionsAfterFlag(raw, "--thinking"); len(lvls) > 0 {
		return lvls
	}
	for _, line := range strings.Split(raw, "\n") {
		if !strings.Contains(line, "--thinking") {
			continue
		}
		idx := strings.Index(line, ":")
		if idx < 0 || idx+1 >= len(line) {
			continue
		}
		if tokens := parseDelimitedTokens(line[idx+1:]); len(tokens) > 0 {
			return tokens
		}
	}
	return nil
}

func applyPiSettings(models []ModelOption, settingsBytes []byte) []ModelOption {
	var cfg struct {
		DefaultProvider      string   `json:"defaultProvider"`
		DefaultModel         string   `json:"defaultModel"`
		DefaultThinkingLevel string   `json:"defaultThinkingLevel"`
		EnabledModels        []string `json:"enabledModels"`
	}
	if err := json.Unmarshal(settingsBytes, &cfg); err != nil {
		return models
	}
	defID := ""
	if cfg.DefaultProvider != "" && cfg.DefaultModel != "" {
		defID = cfg.DefaultProvider + "/" + cfg.DefaultModel
	}
	defThink := strings.ToLower(strings.TrimSpace(cfg.DefaultThinkingLevel))
	enabledSet := map[string]bool{}
	for _, e := range cfg.EnabledModels {
		if clean := strings.TrimSpace(e); clean != "" {
			enabledSet[clean] = true
		}
	}

	var enabledTop, rest []ModelOption
	for _, m := range models {
		if m.ID == defID || (defID == "" && cfg.DefaultModel != "" && m.Label == cfg.DefaultModel) {
			m.IsDefault = true
		}
		if defThink != "" && (m.SupportsThinking == nil || *m.SupportsThinking) {
			m.DefaultThinking = defThink
		}
		if enabledSet[m.ID] {
			m.Group = "Enabled (" + m.Group + ")"
			enabledTop = append(enabledTop, m)
		} else {
			rest = append(rest, m)
		}
	}
	return append(enabledTop, rest...)
}

func probePiCapabilities(binPath string) RunnerCapabilities {
	caps := RunnerCapabilities{
		Models: parsePiModelsOutput(runProbeCombined(binPath, 6*time.Second, "--list-models")),
	}
	if len(caps.Models) > 0 {
		caps.ModelsSource = "pi --list-models"
		if home, err := os.UserHomeDir(); err == nil {
			if data, err := os.ReadFile(filepath.Join(home, ".pi", "agent", "settings.json")); err == nil {
				caps.Models = applyPiSettings(caps.Models, data)
			}
		}
	}
	if levels := parsePiHelpThinkingLevels(runProbeCombined(binPath, 4*time.Second, "--help")); len(levels) > 0 {
		caps.ThinkingLevels = levels
		caps.ThinkingSource = "pi --help"
	}
	return caps
}

func parseCodexAppServerModels(line []byte) ([]ModelOption, []string) {
	var payload struct {
		ID     int `json:"id"`
		Result struct {
			Data []struct {
				ID                        string `json:"id"`
				Model                     string `json:"model"`
				DisplayName               string `json:"displayName"`
				Hidden                    bool   `json:"hidden"`
				IsDefault                 bool   `json:"isDefault"`
				DefaultReasoningEffort    string `json:"defaultReasoningEffort"`
				SupportedReasoningEfforts []struct {
					ReasoningEffort string `json:"reasoningEffort"`
				} `json:"supportedReasoningEfforts"`
			} `json:"data"`
		} `json:"result"`
	}
	if err := json.Unmarshal(line, &payload); err != nil {
		return nil, nil
	}
	var models []ModelOption
	var unionLevels []string
	seenModels := map[string]bool{}
	for _, item := range payload.Result.Data {
		if item.Hidden {
			continue
		}
		id := strings.TrimSpace(item.ID)
		if id == "" {
			id = strings.TrimSpace(item.Model)
		}
		if id == "" || seenModels[id] {
			continue
		}
		seenModels[id] = true

		label := strings.TrimSpace(item.DisplayName)
		if label == "" {
			label = id
		}
		var levels []string
		for _, eff := range item.SupportedReasoningEfforts {
			if clean := strings.ToLower(strings.TrimSpace(eff.ReasoningEffort)); clean != "" {
				levels = append(levels, clean)
			}
		}
		levels = dedupeLowerStrings(levels)
		unionLevels = append(unionLevels, levels...)
		models = append(models, ModelOption{
			ID:               id,
			Label:            label,
			IsDefault:        item.IsDefault,
			SupportsThinking: boolPtr(len(levels) > 0),
			ThinkingLevels:   levels,
			DefaultThinking:  strings.ToLower(strings.TrimSpace(item.DefaultReasoningEffort)),
		})
	}
	return models, dedupeLowerStrings(unionLevels)
}

func parseCodexModelsCache(data []byte) ([]ModelOption, []string) {
	var payload struct {
		Models []struct {
			Slug                     string `json:"slug"`
			DisplayName              string `json:"display_name"`
			Visibility               string `json:"visibility"`
			DefaultReasoningLevel    string `json:"default_reasoning_level"`
			SupportedReasoningLevels []struct {
				Effort string `json:"effort"`
			} `json:"supported_reasoning_levels"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, nil
	}
	var models []ModelOption
	var unionLevels []string
	seen := map[string]bool{}
	for _, item := range payload.Models {
		if strings.EqualFold(strings.TrimSpace(item.Visibility), "hide") {
			continue
		}
		id := strings.TrimSpace(item.Slug)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		label := strings.TrimSpace(item.DisplayName)
		if label == "" {
			label = id
		}
		var levels []string
		for _, eff := range item.SupportedReasoningLevels {
			if clean := strings.ToLower(strings.TrimSpace(eff.Effort)); clean != "" {
				levels = append(levels, clean)
			}
		}
		levels = dedupeLowerStrings(levels)
		unionLevels = append(unionLevels, levels...)
		models = append(models, ModelOption{
			ID:               id,
			Label:            label,
			SupportsThinking: boolPtr(len(levels) > 0),
			ThinkingLevels:   levels,
			DefaultThinking:  strings.ToLower(strings.TrimSpace(item.DefaultReasoningLevel)),
		})
	}
	return models, dedupeLowerStrings(unionLevels)
}

func probeCodexAppServer(binPath string) ([]ModelOption, []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, binPath, "app-server", "--stdio")
	configureCmd(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil
	}
	if err := cmd.Start(); err != nil {
		return nil, nil
	}

	req1 := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"clientInfo":{"name":"ghost-reaper","version":"0.1"}}}` + "\n"
	req2 := `{"jsonrpc":"2.0","id":2,"method":"model/list","params":{}}` + "\n"
	_, _ = stdin.Write([]byte(req1 + req2))

	type resPair struct {
		models []ModelOption
		levels []string
	}
	doneCh := make(chan resPair, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
		for scanner.Scan() {
			raw := bytes.TrimSpace(scanner.Bytes())
			if len(raw) == 0 {
				continue
			}
			var probeID struct {
				ID *int `json:"id"`
			}
			if err := json.Unmarshal(raw, &probeID); err == nil && probeID.ID != nil && *probeID.ID == 2 {
				ms, ls := parseCodexAppServerModels(raw)
				doneCh <- resPair{ms, ls}
				return
			}
		}
		doneCh <- resPair{}
	}()

	var out resPair
	select {
	case out = <-doneCh:
	case <-ctx.Done():
	}

	_ = stdin.Close()
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	waitDone := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-time.After(500 * time.Millisecond):
	}
	return out.models, out.levels
}

func probeCodexCapabilities(binPath string) RunnerCapabilities {
	if models, levels := probeCodexAppServer(binPath); len(models) > 0 {
		return RunnerCapabilities{
			Models:           models,
			ModelsSource:     "codex app-server",
			ThinkingLevels:   levels,
			ThinkingSource:   "codex app-server",
			SupportsThinking: boolPtr(len(levels) > 0),
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		if data, err := os.ReadFile(filepath.Join(home, ".codex", "models_cache.json")); err == nil {
			if models, levels := parseCodexModelsCache(data); len(models) > 0 {
				return RunnerCapabilities{
					Models:           models,
					ModelsSource:     "~/.codex/models_cache.json",
					ThinkingLevels:   levels,
					ThinkingSource:   "~/.codex/models_cache.json",
					SupportsThinking: boolPtr(len(levels) > 0),
				}
			}
		}
	}
	return RunnerCapabilities{}
}

func parseClaudeHelpThinkingLevels(raw string) []string {
	if lvls := parseParenOptionsAfterFlag(raw, "--effort"); len(lvls) > 0 {
		return lvls
	}
	for _, line := range strings.Split(raw, "\n") {
		if !strings.Contains(line, "--effort") {
			continue
		}
		if idx := strings.Index(line, ":"); idx >= 0 && idx+1 < len(line) {
			if tokens := parseDelimitedTokens(line[idx+1:]); len(tokens) > 0 {
				return tokens
			}
		}
	}
	return nil
}

func probeClaudeCapabilities(binPath string) RunnerCapabilities {
	caps := RunnerCapabilities{
		ModelsSource: "claude aliases",
	}
	if levels := parseClaudeHelpThinkingLevels(runProbeCombined(binPath, 4*time.Second, "--help")); len(levels) > 0 {
		caps.ThinkingLevels = levels
		caps.ThinkingSource = "claude --help"
	} else {
		caps.ThinkingSource = "claude flags"
	}
	return caps
}

func parseGeminiModelsOutput(raw string) []ModelOption {
	var out []ModelOption
	seen := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		tok := strings.Trim(strings.TrimSpace(fields[0]), "•*-:")
		if !strings.HasPrefix(strings.ToLower(tok), "gemini") && !strings.EqualFold(tok, "auto") && !strings.EqualFold(tok, "pro") && !strings.EqualFold(tok, "flash") && !strings.EqualFold(tok, "flash-lite") {
			continue
		}
		if seen[tok] {
			continue
		}
		seen[tok] = true
		label := tok
		if len(fields) > 1 {
			rest := strings.TrimSpace(strings.Join(fields[1:], " "))
			if rest != "" && !strings.HasPrefix(rest, "http") {
				label = tok + " — " + rest
			}
		}
		out = append(out, ModelOption{ID: tok, Label: label})
	}
	return out
}

func parseGeminiSettingsAliases(data []byte) []ModelOption {
	var cfg struct {
		ModelConfigs struct {
			CustomAliases map[string]any `json:"customAliases"`
		} `json:"modelConfigs"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil || len(cfg.ModelConfigs.CustomAliases) == 0 {
		return nil
	}
	var out []ModelOption
	for name := range cfg.ModelConfigs.CustomAliases {
		clean := strings.TrimSpace(name)
		if clean == "" {
			continue
		}
		out = append(out, ModelOption{
			ID:    clean,
			Label: clean + " (alias)",
			Group: "Custom Aliases",
		})
	}
	return out
}

func probeGeminiCapabilities(binPath string) RunnerCapabilities {
	caps := RunnerCapabilities{
		SupportsThinking: boolPtr(false),
	}
	models := parseGeminiModelsOutput(runProbeCombined(binPath, 5*time.Second, "--list-models"))
	if len(models) > 0 {
		caps.ModelsSource = "gemini --list-models"
	} else if m2 := parseGeminiModelsOutput(runProbeCombined(binPath, 5*time.Second, "models")); len(m2) > 0 {
		models = m2
		caps.ModelsSource = "gemini models"
	}
	if home, err := os.UserHomeDir(); err == nil {
		if data, err := os.ReadFile(filepath.Join(home, ".gemini", "settings.json")); err == nil {
			aliases := parseGeminiSettingsAliases(data)
			if len(aliases) > 0 {
				models = append(models, aliases...)
				if caps.ModelsSource == "" {
					caps.ModelsSource = "~/.gemini/settings.json"
				}
			}
		}
	}
	caps.Models = models
	return caps
}

func parseOpenCodeModelsOutput(raw string) []ModelOption {
	var out []ModelOption
	seen := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		fields := strings.Fields(trimmed)
		id := fields[0]
		slash := strings.Index(id, "/")
		if slash <= 0 || slash >= len(id)-1 {
			continue
		}
		if strings.HasPrefix(strings.ToLower(id), "http") || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, ModelOption{
			ID:    id,
			Label: id[slash+1:],
			Group: id[:slash],
		})
	}
	return out
}

func parseOpenCodeHelpThinkingLevels(raw string) ([]string, bool) {
	hasVariant := strings.Contains(raw, "--variant")
	if !hasVariant {
		return nil, false
	}
	if lvls := parseParenOptionsAfterFlag(raw, "--variant"); len(lvls) > 0 {
		return lvls, true
	}
	for _, line := range strings.Split(raw, "\n") {
		if !strings.Contains(line, "--variant") {
			continue
		}
		if idx := strings.Index(line, ":"); idx >= 0 && idx+1 < len(line) {
			if tokens := parseDelimitedTokens(line[idx+1:]); len(tokens) > 0 {
				return tokens, true
			}
		}
	}
	return nil, true
}

func probeOpenCodeCapabilities(binPath string) RunnerCapabilities {
	caps := RunnerCapabilities{}
	if models := parseOpenCodeModelsOutput(runProbeCombined(binPath, 6*time.Second, "models")); len(models) > 0 {
		caps.Models = models
		caps.ModelsSource = "opencode models"
	}
	helpOut := runProbeCombined(binPath, 4*time.Second, "run", "--help")
	if strings.TrimSpace(helpOut) != "" {
		levels, hasFlag := parseOpenCodeHelpThinkingLevels(helpOut)
		caps.SupportsThinking = boolPtr(hasFlag)
		if hasFlag {
			caps.ThinkingLevels = levels
			caps.ThinkingSource = "opencode run --help"
		}
	}
	return caps
}

func parseGrokModelsOutput(raw string) []ModelOption {
	var out []ModelOption
	seen := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "fetching") || strings.HasPrefix(lower, "available") || strings.HasPrefix(lower, "usage:") {
			continue
		}
		if strings.Contains(trimmed, "\t") {
			parts := strings.SplitN(trimmed, "\t", 2)
			id := strings.TrimSpace(parts[0])
			label := strings.TrimSpace(parts[1])
			if id == "" || strings.EqualFold(id, "id") || strings.EqualFold(id, "model") || seen[id] {
				continue
			}
			seen[id] = true
			if label == "" {
				label = id
			}
			out = append(out, ModelOption{ID: id, Label: label})
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			continue
		}
		id := strings.Trim(fields[0], "•*-:")
		if id == "" || strings.EqualFold(id, "model") || strings.EqualFold(id, "id") || strings.EqualFold(id, "name") || strings.EqualFold(id, "provider") || strings.HasPrefix(id, "-") || strings.HasPrefix(strings.ToLower(id), "http") {
			continue
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		label := id
		if idx := strings.Index(id, "/"); idx > 0 && idx < len(id)-1 {
			out = append(out, ModelOption{ID: id, Label: id[idx+1:], Group: id[:idx]})
			continue
		}
		if len(fields) > 1 {
			rest := strings.TrimSpace(strings.Join(fields[1:], " "))
			if rest != "" && !strings.HasPrefix(strings.ToLower(rest), "http") {
				label = id + " — " + rest
			}
		}
		out = append(out, ModelOption{ID: id, Label: label})
	}
	return out
}

func parseGrokHelpThinkingLevels(raw string) ([]string, bool) {
	if !strings.Contains(raw, "--effort") {
		return nil, false
	}
	if lvls := parseParenOptionsAfterFlag(raw, "--effort"); len(lvls) > 0 {
		return lvls, true
	}
	for _, line := range strings.Split(raw, "\n") {
		if !strings.Contains(line, "--effort") {
			continue
		}
		if idx := strings.Index(line, ":"); idx >= 0 && idx+1 < len(line) {
			if tokens := parseDelimitedTokens(line[idx+1:]); len(tokens) > 0 {
				return tokens, true
			}
		}
	}
	return nil, true
}

func probeGrokCapabilities(binPath string) RunnerCapabilities {
	caps := RunnerCapabilities{}
	if models := parseGrokModelsOutput(runProbeCombined(binPath, 6*time.Second, "models")); len(models) > 0 {
		caps.Models = models
		caps.ModelsSource = "grok models"
	}
	helpOut := runProbeCombined(binPath, 4*time.Second, "--help")
	if strings.TrimSpace(helpOut) != "" {
		levels, hasFlag := parseGrokHelpThinkingLevels(helpOut)
		caps.SupportsThinking = boolPtr(hasFlag)
		if hasFlag {
			caps.ThinkingLevels = levels
			caps.ThinkingSource = "grok --help"
		}
	}
	return caps
}
