package runner

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	maxRunsKept              = 50
	maxEventsPerRun          = 5000
	subBufferSize            = 256
	maxScannerToken          = 4 * 1024 * 1024
	initScannerToken         = 64 * 1024
	defaultRalphWindow       = 5 * time.Minute
	defaultRalphMaxStops     = 3
	defaultRalphRestartDelay = 2 * time.Second
)

var (
	ErrCharacterBusy     = errors.New("another active run is already targeting this character")
	ErrRunNotFound       = errors.New("run not found")
	ErrRunnerUnavailable = errors.New("requested CLI runner is not available")
	ErrInvalidRequest    = errors.New("invalid run request")
	ErrRunStillActive    = errors.New("run is still active; wait or stop before replying")
)

// StartRequest defines the payload to launch an unattended CLI agent run.
type StartRequest struct {
	RunnerID        string `json:"runner_id"`
	Prompt          string `json:"prompt"`
	CharacterName   string `json:"character_name"`
	WorkingDir      string `json:"working_dir"`
	SkipPermissions bool   `json:"skip_permissions"`
	RalphLoop       bool   `json:"ralph_loop"`
	PromptName      string `json:"prompt_name"`
	Model           string `json:"model"`
	ThinkingLevel   string `json:"thinking_level"`
}

// ReplyRequest defines a follow-up answer or decision sent to a finished agent run.
type ReplyRequest struct {
	Message         string `json:"message"`
	SkipPermissions *bool  `json:"skip_permissions,omitempty"`
}

// SteerRequest interrupts an active run, optionally runs an imperative survival reflex while paused,
// and resumes the agent session with a coalesced steering prompt.
type SteerRequest struct {
	CharacterName string
	HighestTier   string
	Summary       string
	Prompt        string
	RunReflex     func(ctx context.Context) (string, error)
}

type steerResumeMsg struct {
	Summary   string
	Prompt    string
	Cancel    bool
	ResumedCh chan error
}

// TokenUsageRecord captures incremental token usage emitted by a run turn.
type TokenUsageRecord struct {
	RunID          string
	RunnerID       string
	CharacterName  string
	Model          string
	ThinkingLevel  string
	TokensIn       int64
	TokensOut      int64
	TokensCached   int64
	TokensThinking int64
	Turns          int
}

// RunSummary represents metadata and lifecycle state for a single agent run.
type RunSummary struct {
	ID              string           `json:"id"`
	RunnerID        string           `json:"runner_id"`
	RunnerLabel     string           `json:"runner_label"`
	CharacterName   string           `json:"character_name,omitempty"`
	PromptName      string           `json:"prompt_name,omitempty"`
	Model           string           `json:"model,omitempty"`
	ThinkingLevel   string           `json:"thinking_level,omitempty"`
	Prompt          string           `json:"prompt"`
	WorkingDir      string           `json:"working_dir"`
	SkipPermissions bool             `json:"skip_permissions"`
	RalphLoop       bool             `json:"ralph_loop"`
	RalphLoopActive bool             `json:"ralph_loop_active"`
	RalphRestarts   int              `json:"ralph_restarts"`
	RalphStopReason string           `json:"ralph_stop_reason,omitempty"`
	CommandPreview  string           `json:"command_preview"`
	Status          string           `json:"status"` // running | completed | failed | stopped
	ExitCode        *int             `json:"exit_code,omitempty"`
	Error           string           `json:"error,omitempty"`
	StartedAt       string           `json:"started_at"`
	FinishedAt      string           `json:"finished_at,omitempty"`
	EventCount      int              `json:"event_count"`
	LogPath         string           `json:"log_path,omitempty"`
	TokensIn        int64            `json:"tokens_in"`
	TokensOut       int64            `json:"tokens_out"`
	TokensCached    int64            `json:"tokens_cached"`
	TokensThinking  int64            `json:"tokens_thinking"`
	TurnCount       int              `json:"turn_count"`
	SessionID       string           `json:"session_id,omitempty"`
	CanResume         bool             `json:"can_resume"`
	MCPServers          []string         `json:"mcp_servers,omitempty"`
	PendingDecision     *PendingDecision `json:"pending_decision,omitempty"`
	CurrentActivity     string           `json:"current_activity,omitempty"`
	CurrentActivityAt   string           `json:"current_activity_at,omitempty"`
	ToolCalls           int              `json:"tool_calls,omitempty"`
	ToolErrors          int              `json:"tool_errors,omitempty"`
	WaitSeconds         float64          `json:"wait_seconds,omitempty"`
	RalphLastReason     string           `json:"ralph_last_reason,omitempty"`
	RalphRestartReasons []string         `json:"ralph_restart_reasons,omitempty"`
}

type runState struct {
	mu                sync.Mutex
	summary           RunSummary
	cliThinking       string
	hasExplicitFocus  bool
	lastTurnText      string
	events            []StreamEvent
	truncated         bool
	nextSeq           int64
	subs              map[chan StreamEvent]struct{}
	done              bool
	busy              bool
	stopManually      bool
	cmd               *exec.Cmd
	mcpCleanup        func()
	ralphCancelCh     chan struct{}
	ralphCancelClosed bool
	ralphStopTimes    []time.Time
	ralphBinPath      string
	ralphOpts         RunOptions
	steering          bool
	steeredInterrupt  bool
	steerPausedCh     chan struct{}
	steerPausedClosed bool
	steerResumeCh     chan steerResumeMsg
	steerCancel       context.CancelFunc

	turnStartIdx int
	turnIn       int64
	turnOut      int64
	turnCached   int64
	turnThinking int64

	logMu   sync.Mutex
	logFile *os.File
}

func classifyRalphRestartReason(status string, exitCode int, lastText string) string {
	if status == "failed" || exitCode != 0 {
		return fmt.Sprintf("failed (exit %d)", exitCode)
	}
	low := strings.ToLower(lastText)
	for _, q := range []string{"please advise", "should i", "would you like", "do you want", "let me know if"} {
		if strings.Contains(low, q) {
			return "operator question"
		}
	}
	for _, w := range []string{"waiting ", "wait ", "in transit", "en route", "check in ", "checking in"} {
		if strings.Contains(low, w) {
			return "prose-only wait (no tool call)"
		}
	}
	return "completed (exit 0)"
}

func cloneSummary(s RunSummary) RunSummary {
	if len(s.MCPServers) > 0 {
		cp := make([]string, len(s.MCPServers))
		copy(cp, s.MCPServers)
		s.MCPServers = cp
	}
	if len(s.RalphRestartReasons) > 0 {
		cp := make([]string, len(s.RalphRestartReasons))
		copy(cp, s.RalphRestartReasons)
		s.RalphRestartReasons = cp
	}
	return s
}

func (rs *runState) cancelRalphLocked(reason string) {
	rs.summary.RalphLoopActive = false
	if rs.summary.RalphLoop && rs.summary.RalphStopReason == "" && reason != "" {
		rs.summary.RalphStopReason = reason
	}
	if rs.ralphCancelCh != nil && !rs.ralphCancelClosed {
		rs.ralphCancelClosed = true
		close(rs.ralphCancelCh)
	}
}

// Manager detects installed CLI runners, manages subprocess lifecycles, and streams NDJSON events.
type Manager struct {
	defaultCwd        string
	logDir            string
	publish           func(map[string]any)
	onTokenUsage      func(TokenUsageRecord)
	mcpProvider       func() ([]MCPServerConfig, error)
	mcpCharProvider   func(characterName string) ([]MCPServerConfig, error)
	clientConnectedFn func(charName string) bool

	mu            sync.Mutex
	closing       bool
	cachedRunners []RunnerInfo
	runs          map[string]*runState
	runOrder      []string
	activeChars   map[string]string
	extraEnv      []string

	ralphWindow       time.Duration
	ralphMaxStops     int
	ralphRestartDelay time.Duration
	nowFn             func() time.Time

	// Test hooks (nil in production)
	resolveFn   func(spec RunnerSpec) (string, string, bool)
	probeFn     func(spec RunnerSpec, binPath string) RunnerCapabilities
	cmdFn       func(spec RunnerSpec, binPath, prompt string, opts RunOptions, cwd string) *exec.Cmd
	resumeCmdFn func(spec RunnerSpec, binPath, sessionID, prompt string, opts RunOptions, cwd string) *exec.Cmd
}

// SetTokenUsageCallback registers a handler invoked whenever a run reports incremental token usage.
func (m *Manager) SetTokenUsageCallback(fn func(TokenUsageRecord)) {
	m.mu.Lock()
	m.onTokenUsage = fn
	m.mu.Unlock()
}

// SetMCPServersProvider registers a callback returning enabled MCP server configs for newly started/resumed runs.
func (m *Manager) SetMCPServersProvider(fn func() ([]MCPServerConfig, error)) {
	m.mu.Lock()
	m.mcpProvider = fn
	m.mu.Unlock()
}

// SetCharacterMCPServersProvider registers a character-aware callback returning
// enabled MCP server configs (including managed bindings) for newly started/resumed runs.
func (m *Manager) SetCharacterMCPServersProvider(fn func(characterName string) ([]MCPServerConfig, error)) {
	m.mu.Lock()
	m.mcpCharProvider = fn
	m.mu.Unlock()
}

// SetClientConnectedCheck registers a predicate reporting whether the game client for charName is currently connected.
func (m *Manager) SetClientConnectedCheck(fn func(charName string) bool) {
	m.mu.Lock()
	m.clientConnectedFn = fn
	m.mu.Unlock()
}

func (m *Manager) getClientConnectedCheck() func(charName string) bool {
	m.mu.Lock()
	fn := m.clientConnectedFn
	m.mu.Unlock()
	return fn
}

// SetExtraEnv configures environment variable overrides (KEY=VALUE) injected into all runner subprocesses.
func (m *Manager) SetExtraEnv(env []string) {
	cleaned := make([]string, 0, len(env))
	for _, kv := range env {
		kv = strings.TrimSpace(kv)
		if kv == "" || !strings.Contains(kv, "=") {
			continue
		}
		cleaned = append(cleaned, kv)
	}
	m.mu.Lock()
	m.extraEnv = cleaned
	m.mu.Unlock()
}

func (m *Manager) extraEnvCopyLocked() []string {
	if len(m.extraEnv) == 0 {
		return nil
	}
	out := make([]string, len(m.extraEnv))
	copy(out, m.extraEnv)
	return out
}

func (m *Manager) extraEnvCopy() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.extraEnvCopyLocked()
}

func (m *Manager) prepareMCP(runnerID, charName string) (*PreparedMCP, error) {
	m.mu.Lock()
	charProvider := m.mcpCharProvider
	provider := m.mcpProvider
	m.mu.Unlock()

	var (
		servers []MCPServerConfig
		err     error
	)
	if charProvider != nil {
		servers, err = charProvider(charName)
	} else if provider != nil {
		servers, err = provider()
	} else {
		return &PreparedMCP{}, nil
	}
	if err != nil {
		return nil, err
	}
	return prepareMCPForRunnerWithContext(runnerID, servers, charName)
}

func applyPreparedMCP(opts *RunOptions, prep *PreparedMCP) {
	if opts == nil || prep == nil {
		return
	}
	opts.MCPArgs = prep.ExtraArgs
	opts.MCPEnv = prep.ExtraEnv
	if len(prep.ProgramEnv) > 0 {
		opts.ExtraEnv = mergeEnv(opts.ExtraEnv, prep.ProgramEnv)
	}
}

func applyMCPPromptPrefix(prompt string, prep *PreparedMCP) string {
	if prep == nil {
		return prompt
	}
	prefix := strings.TrimSpace(prep.PromptPrefix)
	if prefix == "" {
		return prompt
	}
	if strings.TrimSpace(prompt) == "" {
		return prefix
	}
	return prefix + "\n\n---\n\n" + prompt
}

// NewManager creates a runner Manager rooted at defaultCwd and writing run logs to logDir (if non-empty).
func NewManager(defaultCwd, logDir string, publish func(map[string]any)) *Manager {
	if strings.TrimSpace(defaultCwd) == "" {
		if wd, err := os.Getwd(); err == nil {
			defaultCwd = wd
		}
	}
	if abs, err := filepath.Abs(defaultCwd); err == nil {
		defaultCwd = abs
	}
	logDir = strings.TrimSpace(logDir)
	if logDir != "" {
		if abs, err := filepath.Abs(logDir); err == nil {
			logDir = abs
		}
	}
	return &Manager{
		defaultCwd:        defaultCwd,
		logDir:            logDir,
		publish:           publish,
		runs:              map[string]*runState{},
		activeChars:       map[string]string{},
		ralphWindow:       defaultRalphWindow,
		ralphMaxStops:     defaultRalphMaxStops,
		ralphRestartDelay: defaultRalphRestartDelay,
		nowFn:             time.Now,
	}
}

// DefaultCwd returns the workspace default working directory.
func (m *Manager) DefaultCwd() string {
	return m.defaultCwd
}

// DetectRunners checks all supported CLIs and caches results unless forceRefresh is true.
func (m *Manager) DetectRunners(forceRefresh bool) []RunnerInfo {
	m.mu.Lock()
	if !forceRefresh && len(m.cachedRunners) > 0 {
		out := make([]RunnerInfo, len(m.cachedRunners))
		copy(out, m.cachedRunners)
		m.mu.Unlock()
		return out
	}
	resolve := m.resolveFn
	probe := m.probeFn
	m.mu.Unlock()

	results := make([]RunnerInfo, len(catalog))
	var wg sync.WaitGroup
	for idx, spec := range catalog {
		wg.Add(1)
		go func(i int, sp RunnerSpec) {
			defer wg.Done()
			var (
				binPath string
				ver     string
				ok      bool
				caps    RunnerCapabilities
			)
			if resolve != nil {
				binPath, ver, ok = resolve(sp)
				if ok && probe != nil {
					caps = probe(sp, binPath)
				}
			} else {
				binPath, ok = ResolveBinary(sp.Binary)
				if ok {
					ver = probeVersion(binPath)
					if sp.ProbeCapabilities != nil {
						caps = sp.ProbeCapabilities(binPath)
					}
				}
			}

			models := caps.Models
			modelsSrc := caps.ModelsSource
			if len(models) == 0 && len(sp.DefaultModels) > 0 {
				models = make([]ModelOption, len(sp.DefaultModels))
				copy(models, sp.DefaultModels)
			}
			models, encodedInModel := annotateEncodedThinking(models)

			supportsThinking := sp.SupportsThinking
			if caps.SupportsThinking != nil {
				supportsThinking = *caps.SupportsThinking
			}
			thinkingLevels := caps.ThinkingLevels
			if len(thinkingLevels) == 0 && supportsThinking && len(sp.ThinkingLevels) > 0 {
				thinkingLevels = make([]string, len(sp.ThinkingLevels))
				copy(thinkingLevels, sp.ThinkingLevels)
			}

			results[i] = RunnerInfo{
				ID:                      sp.ID,
				Label:                   sp.Label,
				Binary:                  sp.Binary,
				Available:               ok,
				Path:                    binPath,
				Version:                 ver,
				SupportsSkipPermissions: sp.SupportsSkipPermissions,
				SkipPermissionsFlag:     sp.SkipPermissionsFlag,
				PermissionNote:          sp.PermissionNote,
				MCPNote:                 sp.MCPNote,
				SupportsModel:           sp.SupportsModel,
				ModelFlag:               sp.ModelFlag,
				ModelsSource:            modelsSrc,
				SupportsThinking:        supportsThinking,
				ThinkingFlag:            sp.ThinkingFlag,
				ThinkingLevels:          thinkingLevels,
				ThinkingSource:          caps.ThinkingSource,
				ThinkingEncodedInModel:  caps.ThinkingEncodedInModel || encodedInModel,
				ThinkingNote:            sp.ThinkingNote,
				Models:                  models,
			}
		}(idx, spec)
	}
	wg.Wait()

	m.mu.Lock()
	m.cachedRunners = results
	out := make([]RunnerInfo, len(results))
	copy(out, results)
	m.mu.Unlock()
	return out
}

func newRunID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("run-%d-%s", time.Now().UTC().UnixMilli(), hex.EncodeToString(b[:]))
}

func applyCmdEnv(cmd *exec.Cmd, spec RunnerSpec, opts RunOptions) {
	var extra []string
	if len(opts.ExtraEnv) > 0 {
		extra = append(extra, opts.ExtraEnv...)
	}
	if spec.BuildEnv != nil {
		extra = append(extra, spec.BuildEnv(opts)...)
	}
	if len(opts.MCPEnv) > 0 {
		extra = append(extra, opts.MCPEnv...)
	}
	if len(extra) > 0 {
		cmd.Env = mergeEnv(os.Environ(), extra)
	}
}

func defaultBuildCmd(spec RunnerSpec, binPath, prompt string, opts RunOptions, cwd string) *exec.Cmd {
	args := spec.BuildArgs(prompt, opts)
	cmd := exec.Command(binPath, args...)
	cmd.Dir = cwd
	configureCmd(cmd)
	applyCmdEnv(cmd, spec, opts)
	if spec.PromptViaStdin {
		cmd.Stdin = strings.NewReader(prompt)
	}
	return cmd
}

func defaultBuildResumeCmd(spec RunnerSpec, binPath, sessionID, prompt string, opts RunOptions, cwd string) *exec.Cmd {
	var args []string
	if sessionID != "" && spec.BuildResumeArgs != nil {
		args = spec.BuildResumeArgs(sessionID, prompt, opts)
	} else {
		args = spec.BuildArgs(prompt, opts)
	}
	cmd := exec.Command(binPath, args...)
	cmd.Dir = cwd
	configureCmd(cmd)
	applyCmdEnv(cmd, spec, opts)
	if spec.PromptViaStdin {
		cmd.Stdin = strings.NewReader(prompt)
	}
	return cmd
}

func redactedRunOptions(opts RunOptions, prep *PreparedMCP) RunOptions {
	cp := opts
	cp.MCPEnv = nil
	cp.ExtraEnv = nil
	if prep != nil {
		cp.MCPArgs = prep.RedactedArgs
	} else {
		cp.MCPArgs = nil
	}
	return cp
}

func buildCommandPreview(spec RunnerSpec, opts RunOptions) string {
	args := spec.BuildArgs("<prompt>", opts)
	return spec.Binary + " " + strings.Join(args, " ")
}

func buildResumePreview(spec RunnerSpec, sessionID string, opts RunOptions) string {
	if sessionID != "" && spec.BuildResumeArgs != nil {
		return spec.Binary + " " + strings.Join(spec.BuildResumeArgs(sessionID, "<reply>", opts), " ")
	}
	return buildCommandPreview(spec, opts)
}

func normalizeCharKey(charName string) string {
	return strings.ToLower(strings.TrimSpace(charName))
}

func (m *Manager) reserveCharLocked(charName, runID string) error {
	key := normalizeCharKey(charName)
	if key == "" {
		return nil
	}
	if owner, exists := m.activeChars[key]; exists && owner != "" {
		return fmt.Errorf("%w: %s", ErrCharacterBusy, charName)
	}
	m.activeChars[key] = runID
	return nil
}

func (m *Manager) releaseCharLocked(charName, runID string) {
	key := normalizeCharKey(charName)
	if key == "" {
		return
	}
	if owner, exists := m.activeChars[key]; exists && owner == runID {
		delete(m.activeChars, key)
	}
}

// resolveWorkingDir confines requested working_dir to baseDir using canonical
// prefix checks and os.OpenRoot containment to prevent path traversal and
// symlink escapes.
func resolveWorkingDir(baseDir, requested string) (string, error) {
	base := strings.TrimSpace(baseDir)
	if base == "" {
		return "", fmt.Errorf("%w: workspace root is not configured", ErrInvalidRequest)
	}
	rootDir, err := filepath.Abs(base)
	if err != nil {
		return "", fmt.Errorf("%w: invalid workspace root: %v", ErrInvalidRequest, err)
	}
	rootDir = filepath.Clean(rootDir)

	req := strings.TrimSpace(requested)
	var candidate string
	if req == "" {
		candidate = rootDir
	} else {
		if strings.ContainsRune(req, 0) {
			return "", fmt.Errorf("%w: invalid working_dir: contains NUL byte", ErrInvalidRequest)
		}
		if filepath.IsAbs(req) {
			candidate = filepath.Clean(req)
		} else {
			if filepath.VolumeName(req) != "" {
				return "", fmt.Errorf("%w: invalid working_dir: drive-relative path not allowed", ErrInvalidRequest)
			}
			candidate = filepath.Clean(filepath.Join(rootDir, req))
		}
	}

	absCandidate, err := filepath.Abs(candidate)
	if err != nil {
		return "", fmt.Errorf("%w: invalid working_dir: %v", ErrInvalidRequest, err)
	}
	rel, err := filepath.Rel(rootDir, absCandidate)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%w: working_dir must be within workspace %s", ErrInvalidRequest, rootDir)
	}

	safePath := rootDir
	if rel != "." {
		safePath = filepath.Join(rootDir, rel)
		rootPrefix := rootDir
		if !strings.HasSuffix(rootPrefix, string(os.PathSeparator)) {
			rootPrefix += string(os.PathSeparator)
		}
		if !strings.HasPrefix(safePath, rootPrefix) {
			return "", fmt.Errorf("%w: working_dir must be within workspace %s", ErrInvalidRequest, rootDir)
		}
	}

	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return "", fmt.Errorf("%w: workspace root does not exist or is not a directory: %s", ErrInvalidRequest, rootDir)
	}
	defer root.Close()
	st, err := root.Stat(rel)
	if err != nil || !st.IsDir() {
		return "", fmt.Errorf("%w: working_dir does not exist or is not a directory: %s", ErrInvalidRequest, safePath)
	}
	return safePath, nil
}

// StartRun validates parameters, enforces the single-writer character guard, and starts the CLI subprocess.
func (m *Manager) StartRun(req StartRequest) (*RunSummary, error) {
	runnerID := strings.TrimSpace(req.RunnerID)
	spec, ok := LookupSpec(runnerID)
	if !ok {
		return nil, fmt.Errorf("%w: unknown runner %q", ErrInvalidRequest, runnerID)
	}

	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return nil, fmt.Errorf("%w: prompt is required", ErrInvalidRequest)
	}

	model := strings.TrimSpace(req.Model)

	charName := strings.TrimSpace(req.CharacterName)
	if charName != "" {
		prompt = strings.ReplaceAll(prompt, "{{character}}", charName)
	} else if strings.Contains(prompt, "{{character}}") {
		return nil, fmt.Errorf("%w: prompt contains {{character}} placeholder; select a character before launching", ErrInvalidRequest)
	}

	absCwd, err := resolveWorkingDir(m.defaultCwd, req.WorkingDir)
	if err != nil {
		return nil, err
	}

	// Detect binary & live capabilities (use cached detection or probe now)
	var (
		binPath   string
		foundInfo RunnerInfo
	)
	for _, info := range m.DetectRunners(false) {
		if info.ID == runnerID && info.Available {
			binPath = info.Path
			foundInfo = info
			break
		}
	}
	if binPath == "" {
		// Re-scan once in case CLI was installed after startup
		for _, info := range m.DetectRunners(true) {
			if info.ID == runnerID && info.Available {
				binPath = info.Path
				foundInfo = info
				break
			}
		}
	}
	if binPath == "" {
		return nil, fmt.Errorf("%w: %s not found on PATH", ErrRunnerUnavailable, spec.Binary)
	}

	thinkingLevel, validThinking := ValidateThinkingForRunner(foundInfo, spec, model, req.ThinkingLevel)
	if !validThinking {
		if !foundInfo.SupportsThinking {
			return nil, fmt.Errorf("%w: %s does not support a CLI thinking-level flag", ErrInvalidRequest, spec.ID)
		}
		return nil, fmt.Errorf("%w: invalid thinking_level %q for %s (model %q)", ErrInvalidRequest, req.ThinkingLevel, spec.ID, model)
	}

	baseOpts := RunOptions{
		Model:           model,
		ThinkingLevel:   thinkingLevel,
		SkipPermissions: req.SkipPermissions,
		ExtraEnv:        m.extraEnvCopy(),
	}

	runID := newRunID()

	// Atomically reserve the character slot before MCP preparation so concurrent StartRun/ReplyRun calls cannot race.
	m.mu.Lock()
	if err := m.reserveCharLocked(charName, runID); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	m.mu.Unlock()

	committed := false
	defer func() {
		if !committed {
			m.mu.Lock()
			m.releaseCharLocked(charName, runID)
			m.mu.Unlock()
		}
	}()

	prepMCP, err := m.prepareMCP(spec.ID, charName)
	if err != nil {
		return nil, fmt.Errorf("prepare mcp config: %w", err)
	}
	opts := baseOpts
	applyPreparedMCP(&opts, prepMCP)

	m.mu.Lock()
	cmdBuilder := m.cmdFn
	if cmdBuilder == nil {
		cmdBuilder = defaultBuildCmd
	}
	launchPrompt := applyMCPPromptPrefix(prompt, prepMCP)
	cmd := cmdBuilder(spec, binPath, launchPrompt, opts, absCwd)

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		m.mu.Unlock()
		prepMCP.Cleanup()
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		m.mu.Unlock()
		prepMCP.Cleanup()
		return nil, fmt.Errorf("stderr pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		m.mu.Unlock()
		prepMCP.Cleanup()
		return nil, fmt.Errorf("start %s: %w", spec.Binary, err)
	}
	var (
		logPath string
		logFile *os.File
	)
	if m.logDir != "" {
		if mkErr := os.MkdirAll(m.logDir, 0o700); mkErr == nil {
			cand := filepath.Join(m.logDir, runID+".jsonl")
			if f, openErr := os.OpenFile(cand, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); openErr == nil {
				logPath = cand
				logFile = f
			}
		}
	}

	recordedThinking := thinkingLevel
	if recordedThinking == "" && model != "" {
		recordedThinking = InferEncodedThinking(model)
	}

	previewOpts := redactedRunOptions(opts, prepMCP)
	summary := RunSummary{
		ID:              runID,
		RunnerID:        spec.ID,
		RunnerLabel:     spec.Label,
		CharacterName:   charName,
		PromptName:      strings.TrimSpace(req.PromptName),
		Model:           model,
		ThinkingLevel:   recordedThinking,
		Prompt:          prompt,
		WorkingDir:      absCwd,
		SkipPermissions: req.SkipPermissions,
		RalphLoop:       req.RalphLoop,
		RalphLoopActive: req.RalphLoop,
		CommandPreview:  buildCommandPreview(spec, previewOpts),
		Status:          "running",
		StartedAt:       nowUTC(),
		LogPath:         logPath,
		TurnCount:       1,
		CanResume:       spec.BuildResumeArgs != nil,
		MCPServers:      prepMCP.ServerNames,
	}

	rs := &runState{
		summary:       summary,
		cliThinking:   thinkingLevel,
		events:        make([]StreamEvent, 0, 64),
		subs:          map[chan StreamEvent]struct{}{},
		busy:          true,
		cmd:           cmd,
		mcpCleanup:    prepMCP.Cleanup,
		ralphCancelCh: make(chan struct{}),
		ralphBinPath:  binPath,
		ralphOpts:     baseOpts,
		logFile:       logFile,
	}

	rs.writeLogJSON(map[string]any{
		"_ghost_reaper_meta": true,
		"event":              "run_start",
		"run_id":             runID,
		"runner_id":          spec.ID,
		"character_name":     charName,
		"model":              model,
		"thinking_level":     recordedThinking,
		"ralph_loop":         req.RalphLoop,
		"mcp_servers":        prepMCP.ServerNames,
		"command":            summary.CommandPreview,
		"cwd":                absCwd,
		"started_at":         summary.StartedAt,
	})

	m.runs[runID] = rs
	m.runOrder = append(m.runOrder, runID)
	m.pruneOldRunsLocked()
	committed = true
	m.mu.Unlock()

	rs.appendEvent(StreamEvent{
		At:   summary.StartedAt,
		Kind: "status",
		Text: fmt.Sprintf("Started %s (%s)", spec.Label, summary.CommandPreview),
	})
	m.notifyRunUpdate(runID, "running")

	go m.waitAndStream(rs, spec.ID, cmd, stdoutPipe, stderrPipe)

	cp := summary
	return &cp, nil
}

func (m *Manager) pruneOldRunsLocked() {
	if len(m.runOrder) <= maxRunsKept {
		return
	}
	kept := make([]string, 0, len(m.runOrder))
	toDrop := len(m.runOrder) - maxRunsKept
	for _, id := range m.runOrder {
		if toDrop > 0 {
			if r, ok := m.runs[id]; ok {
				r.mu.Lock()
				isDone := r.done && !r.busy
				r.mu.Unlock()
				if isDone {
					delete(m.runs, id)
					toDrop--
					continue
				}
			}
		}
		kept = append(kept, id)
	}
	m.runOrder = kept
}

func (rs *runState) appendEvent(ev StreamEvent) {
	rs.mu.Lock()
	defer rs.mu.Unlock()

	if rs.truncated {
		return
	}
	if len(rs.events) >= maxEventsPerRun {
		rs.truncated = true
		rs.nextSeq++
		notice := StreamEvent{
			Seq:  rs.nextSeq,
			At:   nowUTC(),
			Kind: "status",
			Text: fmt.Sprintf("Output truncated after %d events (process continues running).", maxEventsPerRun),
		}
		rs.events = append(rs.events, notice)
		rs.summary.EventCount = len(rs.events)
		rs.broadcastLocked(notice)
		return
	}

	rs.nextSeq++
	ev.Seq = rs.nextSeq
	if ev.At == "" {
		ev.At = nowUTC()
	}
	rs.events = append(rs.events, ev)
	rs.summary.EventCount = len(rs.events)
	rs.broadcastLocked(ev)
}

func (rs *runState) broadcastLocked(ev StreamEvent) {
	for ch := range rs.subs {
		select {
		case ch <- ev:
		default:
			// Slow subscriber: drop oldest buffered item so we don't block pipe reader
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- ev:
			default:
			}
		}
	}
}

func (rs *runState) writeLogRawLine(line string) {
	rs.logMu.Lock()
	defer rs.logMu.Unlock()
	if rs.logFile == nil {
		return
	}
	_, _ = rs.logFile.WriteString(line)
	if !strings.HasSuffix(line, "\n") {
		_, _ = rs.logFile.WriteString("\n")
	}
}

func (rs *runState) writeLogJSON(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	rs.writeLogRawLine(string(b))
}

func (rs *runState) closeLog() {
	rs.logMu.Lock()
	defer rs.logMu.Unlock()
	if rs.logFile != nil {
		_ = rs.logFile.Close()
		rs.logFile = nil
	}
}

func formatDurationShort(d time.Duration) string {
	if d >= time.Minute && d%time.Minute == 0 {
		mins := int(d / time.Minute)
		if mins == 1 {
			return "1 minute"
		}
		return fmt.Sprintf("%d minutes", mins)
	}
	return d.String()
}

func (m *Manager) ralphConfig() (time.Duration, int, time.Duration) {
	w := m.ralphWindow
	if w <= 0 {
		w = defaultRalphWindow
	}
	maxStops := m.ralphMaxStops
	if maxStops <= 0 {
		maxStops = defaultRalphMaxStops
	}
	delay := m.ralphRestartDelay
	if delay < 0 {
		delay = 0
	}
	return w, maxStops, delay
}

func (m *Manager) now() time.Time {
	if m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

func shouldPersistRawLogLine(runnerID, trimmed string) bool {
	if runnerID == "pi" && strings.Contains(trimmed, `"message_update"`) {
		var env struct {
			Type string `json:"type"`
		}
		if json.Unmarshal([]byte(trimmed), &env) == nil && env.Type == "message_update" {
			return false
		}
	}
	return true
}

func (m *Manager) isClosing() bool {
	m.mu.Lock()
	c := m.closing
	m.mu.Unlock()
	return c
}

func (m *Manager) waitAndStream(rs *runState, runnerID string, cmd *exec.Cmd, stdoutPipe, stderrPipe io.ReadCloser) {
	var (
		turnMu            sync.Mutex
		permDeniedMsg     string
		interruptedStderr bool
	)
	readPipe := func(wg *sync.WaitGroup, r io.Reader, isStderr bool) {
		defer wg.Done()
		scanner := bufio.NewScanner(r)
		scanner.Buffer(make([]byte, initScannerToken), maxScannerToken)
		for scanner.Scan() {
			line := scanner.Text()
			if isStderr {
				trimmed := strings.TrimSpace(line)
				if trimmed != "" {
					if strings.Contains(strings.ToLower(trimmed), "error: interrupted") {
						turnMu.Lock()
						interruptedStderr = true
						turnMu.Unlock()
					}
					if runnerID == "agy" && (strings.Contains(trimmed, "headless mode cannot prompt for") || strings.Contains(trimmed, "jetski: no output produced")) {
						turnMu.Lock()
						if permDeniedMsg == "" {
							permDeniedMsg = trimmed
						}
						turnMu.Unlock()
					}
					ts := nowUTC()
					rs.writeLogJSON(map[string]any{
						"_ghost_reaper_meta": true,
						"stream":             "stderr",
						"at":                 ts,
						"text":               line,
					})
					if runnerID == "agy" && strings.HasPrefix(trimmed, "root agent idle;") {
						rs.appendEvent(StreamEvent{
							At:      ts,
							Kind:    "status",
							Text:    line,
							IsError: false,
						})
					} else {
						rs.appendEvent(StreamEvent{
							At:      ts,
							Kind:    "stderr",
							Text:    line,
							IsError: true,
						})
					}
				}
				continue
			}
			trimmed := strings.TrimSpace(line)
			if trimmed != "" {
				if json.Valid([]byte(trimmed)) {
					if shouldPersistRawLogLine(runnerID, trimmed) {
						rs.writeLogRawLine(trimmed)
					}
				} else {
					rs.writeLogJSON(map[string]any{
						"_ghost_reaper_meta": true,
						"stream":             "stdout",
						"at":                 nowUTC(),
						"text":               line,
					})
				}
			}
			evs := NormalizeLine(runnerID, line)
			hasResult := false
			for _, ev := range evs {
				if ev.Kind == "result" {
					hasResult = true
					break
				}
			}
			for _, ev := range evs {
				if hasResult && ev.Kind == "text" && !ev.Delta && rs.hasTurnText(ev.Text) {
					continue
				}
				m.recordEventEffects(rs, ev)
				rs.appendEvent(ev)
			}
		}
		if err := scanner.Err(); err != nil && !errors.Is(err, os.ErrClosed) {
			rs.appendEvent(StreamEvent{
				At:      nowUTC(),
				Kind:    "error",
				Text:    fmt.Sprintf("stream read error: %v", err),
				IsError: true,
			})
		}
	}

	for {
		turnMu.Lock()
		permDeniedMsg = ""
		interruptedStderr = false
		turnMu.Unlock()

		var wg sync.WaitGroup
		wg.Add(2)
		go readPipe(&wg, stdoutPipe, false)
		go readPipe(&wg, stderrPipe, true)

		wg.Wait()
		waitErr := cmd.Wait()

		turnMu.Lock()
		turnPermDenied := permDeniedMsg
		turnInterrupted := interruptedStderr
		turnMu.Unlock()

		rs.mu.Lock()
		turnCleanup := rs.mcpCleanup
		rs.mcpCleanup = nil
		pausedCh := rs.steerPausedCh
		alreadyClosedPaused := rs.steerPausedClosed
		rs.mu.Unlock()
		if turnCleanup != nil {
			turnCleanup()
		}
		if pausedCh != nil && !alreadyClosedPaused {
			rs.mu.Lock()
			if rs.steerPausedCh == pausedCh && !rs.steerPausedClosed {
				rs.steerPausedClosed = true
				close(pausedCh)
			}
			rs.mu.Unlock()
		}

		exitCode := 0
		if waitErr != nil {
			var exitErr *exec.ExitError
			if errors.As(waitErr, &exitErr) {
				exitCode = exitErr.ExitCode()
			} else {
				exitCode = -1
			}
		}

		window, maxStops, restartDelay := m.ralphConfig()
		closing := m.isClosing()
		clientCheck := m.getClientConnectedCheck()

		rs.mu.Lock()
		wasStopped := rs.stopManually || closing
		status := "completed"
		errMsg := ""
		var (
			shouldRestart      bool
			terminatedByRalph  bool
			ralphStopsInWindow int
			nextRestartNum     int
			ralphTermReason    string
			restartReason      string
			origPrompt         string
			ralphCharName      string
			cwd                string
			binPath            string
			opts               RunOptions
			cancelCh           chan struct{}
			runID              = rs.summary.ID
			skipRalph          bool
		)
		steered := rs.steeredInterrupt && !wasStopped
		if steered {
			rs.steeredInterrupt = false
			resumeCh := rs.steerResumeCh
			cancelCh := rs.ralphCancelCh
			origPrompt := rs.summary.Prompt
			charName := rs.summary.CharacterName
			cwd := rs.summary.WorkingDir
			binPath := rs.ralphBinPath
			opts := rs.ralphOpts
			sessionID := rs.summary.SessionID
			prevTurnStart := rs.turnStartIdx
			if prevTurnStart < 0 || prevTurnStart > len(rs.events) {
				prevTurnStart = 0
			}
			prevTurnText := collectTurnText(rs.events[prevTurnStart:])
			runID := rs.summary.ID
			rs.mu.Unlock()

			var resumeMsg steerResumeMsg
			steerCancelled := false
			if resumeCh == nil {
				steerCancelled = true
			} else {
				select {
				case resumeMsg = <-resumeCh:
					if resumeMsg.Cancel {
						steerCancelled = true
					}
				case <-cancelCh:
					steerCancelled = true
				}
			}
			notifyResumed := func(err error) {
				if resumeMsg.ResumedCh != nil {
					select {
					case resumeMsg.ResumedCh <- err:
					default:
					}
				}
			}

			if !steerCancelled {
				spec, ok := LookupSpec(runnerID)
				if !ok {
					notifyResumed(fmt.Errorf("unknown runner %q", runnerID))
					rs.mu.Lock()
					rs.cancelRalphLocked("Runner spec missing on steer resume")
					status = "failed"
					errMsg = fmt.Sprintf("unknown runner %q", runnerID)
				} else {
					prepMCP, prepErr := m.prepareMCP(runnerID, charName)
					if prepErr != nil {
						notifyResumed(fmt.Errorf("steer mcp config failed: %v", prepErr))
						rs.mu.Lock()
						rs.cancelRalphLocked(fmt.Sprintf("Steer resume MCP config failed: %v", prepErr))
						status = "failed"
						errMsg = fmt.Sprintf("steer mcp config failed: %v", prepErr)
					} else {
						restartOpts := opts
						restartOpts.ExtraEnv = m.extraEnvCopy()
						applyPreparedMCP(&restartOpts, prepMCP)

						promptArg := resumeMsg.Prompt
						usedNativeResume := sessionID != "" && spec.BuildResumeArgs != nil
						if !usedNativeResume {
							if len(prevTurnText) > 2000 {
								prevTurnText = prevTurnText[len(prevTurnText)-2000:]
							}
							promptArg = applyMCPPromptPrefix(fmt.Sprintf(
								"Continue from the interrupted run.\nOriginal goal: %s\nLast agent output:\n%s\n\n%s",
								origPrompt, prevTurnText, resumeMsg.Prompt,
							), prepMCP)
						}

						m.mu.Lock()
						var nextCmd *exec.Cmd
						if m.resumeCmdFn != nil {
							nextCmd = m.resumeCmdFn(spec, binPath, sessionID, promptArg, restartOpts, cwd)
						} else if m.cmdFn != nil {
							nextCmd = m.cmdFn(spec, binPath, promptArg, restartOpts, cwd)
						} else if usedNativeResume {
							nextCmd = defaultBuildResumeCmd(spec, binPath, sessionID, promptArg, restartOpts, cwd)
						} else {
							nextCmd = defaultBuildCmd(spec, binPath, promptArg, restartOpts, cwd)
						}
						m.mu.Unlock()

						nextOut, outErr := nextCmd.StdoutPipe()
						var nextErr io.ReadCloser
						var errPipeErr error
						if outErr == nil {
							nextErr, errPipeErr = nextCmd.StderrPipe()
						}
						var startErr error
						if outErr != nil {
							startErr = fmt.Errorf("stdout pipe: %w", outErr)
						} else if errPipeErr != nil {
							startErr = fmt.Errorf("stderr pipe: %w", errPipeErr)
						} else {
							startErr = nextCmd.Start()
						}

						if startErr != nil {
							prepMCP.Cleanup()
							notifyResumed(fmt.Errorf("steer resume failed: %v", startErr))
							rs.mu.Lock()
							rs.cancelRalphLocked(fmt.Sprintf("Steer resume failed: %v", startErr))
							status = "failed"
							errMsg = fmt.Sprintf("steer resume failed: %v", startErr)
						} else {
							rs.mu.Lock()
							if rs.stopManually || m.isClosing() {
								rs.mu.Unlock()
								killProcessTree(nextCmd)
								_ = nextCmd.Wait()
								prepMCP.Cleanup()
								notifyResumed(ErrRunNotFound)
								rs.mu.Lock()
								status = "stopped"
								errMsg = ""
							} else {
								ts := nowUTC()
								previewOpts := redactedRunOptions(restartOpts, prepMCP)
								cmdPreview := buildCommandPreview(spec, previewOpts)
								if usedNativeResume {
									cmdPreview = buildResumePreview(spec, sessionID, previewOpts)
								}
								rs.cmd = nextCmd
								rs.mcpCleanup = prepMCP.Cleanup
								rs.summary.Status = "running"
								rs.summary.ExitCode = nil
								rs.summary.Error = ""
								rs.summary.PendingDecision = nil
								rs.summary.CurrentActivity = "ALERT STEER: " + resumeMsg.Summary
								rs.summary.CurrentActivityAt = ts
								rs.hasExplicitFocus = false
								rs.summary.MCPServers = prepMCP.ServerNames
								rs.summary.CommandPreview = cmdPreview
								rs.summary.TurnCount++
								rs.turnStartIdx = len(rs.events)
								if !(usedNativeResume && spec.ID == "agy") {
									rs.turnIn = 0
									rs.turnOut = 0
									rs.turnCached = 0
									rs.turnThinking = 0
								}
								turnNum := rs.summary.TurnCount
								rs.mu.Unlock()
								notifyResumed(nil)

								rs.writeLogJSON(map[string]any{
									"_ghost_reaper_meta": true,
									"event":              "alert_steer",
									"turn":               turnNum,
									"session_id":         sessionID,
									"native_resume":      usedNativeResume,
									"summary":            resumeMsg.Summary,
									"prompt":             resumeMsg.Prompt,
									"at":                 ts,
								})
								rs.appendEvent(StreamEvent{
									At:      ts,
									Kind:    "alert_steer",
									Summary: resumeMsg.Summary,
									Text:    resumeMsg.Prompt,
								})
								m.notifyRunUpdate(runID, "running")

								cmd = nextCmd
								stdoutPipe = nextOut
								stderrPipe = nextErr
								continue
							}
						}
					}
				}
			} else {
				notifyResumed(ErrRunNotFound)
				rs.mu.Lock()
				status = "stopped"
				errMsg = ""
			}
			// If steer resume failed or was cancelled, fall through to finalization with rs.mu held.
			skipRalph = true
		}

		if !skipRalph && wasStopped {
			status = "stopped"
			if closing && rs.summary.RalphLoopActive {
				rs.cancelRalphLocked("Stopped on shutdown")
			}
		} else if !skipRalph && turnInterrupted && (waitErr != nil || exitCode != 0) {
			status = "stopped"
			if rs.summary.RalphLoopActive {
				rs.cancelRalphLocked("Interrupted")
			}
		} else if !skipRalph && turnPermDenied != "" {
			status = "failed"
			errMsg = turnPermDenied
			if rs.summary.RalphLoopActive {
				rs.cancelRalphLocked("Headless permission denied")
			}
		} else if !skipRalph && (waitErr != nil || exitCode != 0) {
			status = "failed"
			if waitErr != nil {
				errMsg = waitErr.Error()
			}
		}

		if !skipRalph && !wasStopped && !turnInterrupted && turnPermDenied == "" && rs.summary.RalphLoopActive {
			if clientCheck != nil && strings.TrimSpace(rs.summary.CharacterName) != "" && !clientCheck(rs.summary.CharacterName) {
				ralphTermReason = fmt.Sprintf("Terminated: game client for %s is disconnected", rs.summary.CharacterName)
				rs.cancelRalphLocked(ralphTermReason)
				terminatedByRalph = true
			} else {
				now := m.now()
				pruned := rs.ralphStopTimes[:0]
				for _, t := range rs.ralphStopTimes {
					if now.Sub(t) <= window {
						pruned = append(pruned, t)
					}
				}
				pruned = append(pruned, now)
				rs.ralphStopTimes = pruned
				ralphStopsInWindow = len(pruned)

				if ralphStopsInWindow >= maxStops {
					ralphTermReason = fmt.Sprintf(
						"Terminated: agent stopped %d times within %s",
						ralphStopsInWindow,
						formatDurationShort(window),
					)
					rs.cancelRalphLocked(ralphTermReason)
					terminatedByRalph = true
				} else {
					shouldRestart = true
					nextRestartNum = rs.summary.RalphRestarts + 1
					restartReason = classifyRalphRestartReason(status, exitCode, rs.lastTurnText)
					rs.summary.RalphLastReason = restartReason
					reasons := append(rs.summary.RalphRestartReasons, restartReason)
					if len(reasons) > 10 {
						reasons = reasons[len(reasons)-10:]
					}
					rs.summary.RalphRestartReasons = reasons
					rs.lastTurnText = ""
					origPrompt = rs.summary.Prompt
					ralphCharName = rs.summary.CharacterName
					cwd = rs.summary.WorkingDir
					binPath = rs.ralphBinPath
					opts = rs.ralphOpts
					cancelCh = rs.ralphCancelCh
				}
			}
		}

		if shouldRestart {
			rs.mu.Unlock()

			schedAt := nowUTC()
			schedMsg := fmt.Sprintf(
				"Agent exited (%s, code %d, reason: %s). Ralph Loop restarting (#%d, %d/%d stops in %s)...",
				status, exitCode, restartReason, nextRestartNum, ralphStopsInWindow, maxStops, formatDurationShort(window),
			)
			rs.appendEvent(StreamEvent{
				At:   schedAt,
				Kind: "status",
				Text: schedMsg,
			})
			rs.writeLogJSON(map[string]any{
				"_ghost_reaper_meta": true,
				"event":              "ralph_restart_scheduled",
				"restart":            nextRestartNum,
				"stops_in_window":    ralphStopsInWindow,
				"exit_code":          exitCode,
				"previous_status":    status,
				"reason":             restartReason,
				"at":                 schedAt,
			})

			cancelled := false
			if restartDelay > 0 {
				timer := time.NewTimer(restartDelay)
				select {
				case <-timer.C:
				case <-cancelCh:
					if !timer.Stop() {
						select {
						case <-timer.C:
						default:
						}
					}
					cancelled = true
				}
			} else {
				select {
				case <-cancelCh:
					cancelled = true
				default:
				}
			}

			if cancelled {
				rs.mu.Lock()
				status = "stopped"
				errMsg = ""
				// Fall through to finalization below.
			} else {
				spec, ok := LookupSpec(runnerID)
				if !ok {
					rs.mu.Lock()
					rs.cancelRalphLocked("Runner spec missing on restart")
					status = "failed"
					errMsg = fmt.Sprintf("unknown runner %q", runnerID)
				} else {
					prepMCP, prepErr := m.prepareMCP(runnerID, ralphCharName)
					if prepErr != nil {
						rs.mu.Lock()
						rs.cancelRalphLocked(fmt.Sprintf("Restart MCP config failed: %v", prepErr))
						status = "failed"
						errMsg = fmt.Sprintf("ralph mcp config failed: %v", prepErr)
					} else {
						restartOpts := opts
						restartOpts.ExtraEnv = m.extraEnvCopy()
						applyPreparedMCP(&restartOpts, prepMCP)

						m.mu.Lock()
						cmdBuilder := m.cmdFn
						m.mu.Unlock()
						if cmdBuilder == nil {
							cmdBuilder = defaultBuildCmd
						}
						nextCmd := cmdBuilder(spec, binPath, applyMCPPromptPrefix(origPrompt, prepMCP), restartOpts, cwd)
						nextOut, outErr := nextCmd.StdoutPipe()
						var nextErr io.ReadCloser
						var errPipeErr error
						if outErr == nil {
							nextErr, errPipeErr = nextCmd.StderrPipe()
						}
						var startErr error
						if outErr != nil {
							startErr = fmt.Errorf("stdout pipe: %w", outErr)
						} else if errPipeErr != nil {
							startErr = fmt.Errorf("stderr pipe: %w", errPipeErr)
						} else {
							startErr = nextCmd.Start()
						}

						if startErr != nil {
							prepMCP.Cleanup()
							rs.mu.Lock()
							rs.cancelRalphLocked(fmt.Sprintf("Restart failed: %v", startErr))
							status = "failed"
							errMsg = fmt.Sprintf("ralph restart failed: %v", startErr)
						} else {
							rs.mu.Lock()
							if rs.stopManually || !rs.summary.RalphLoopActive {
								rs.mu.Unlock()
								killProcessTree(nextCmd)
								_ = nextCmd.Wait()
								prepMCP.Cleanup()
								rs.mu.Lock()
								status = "stopped"
								errMsg = ""
							} else {
								rs.cmd = nextCmd
								rs.mcpCleanup = prepMCP.Cleanup
								rs.summary.Status = "running"
								rs.summary.ExitCode = nil
								rs.summary.Error = ""
								rs.summary.SessionID = ""
								rs.summary.PendingDecision = nil
								rs.summary.CurrentActivity = ""
								rs.summary.CurrentActivityAt = ""
								rs.hasExplicitFocus = false
								rs.summary.MCPServers = prepMCP.ServerNames
								rs.summary.CommandPreview = buildCommandPreview(spec, redactedRunOptions(restartOpts, prepMCP))
								rs.summary.RalphRestarts++
								rs.summary.TurnCount++
								rs.turnStartIdx = len(rs.events)
								rs.turnIn = 0
								rs.turnOut = 0
								rs.turnCached = 0
								rs.turnThinking = 0
								turnNum := rs.summary.TurnCount
								restartNum := rs.summary.RalphRestarts
								rs.mu.Unlock()

								ts := nowUTC()
								rs.writeLogJSON(map[string]any{
									"_ghost_reaper_meta": true,
									"event":              "ralph_restart",
									"restart":            restartNum,
									"turn":               turnNum,
									"mcp_servers":        prepMCP.ServerNames,
									"at":                 ts,
								})
								rs.appendEvent(StreamEvent{
									At:   ts,
									Kind: "status",
									Text: fmt.Sprintf("Ralph Loop restart #%d started with same prompt", restartNum),
								})
								m.notifyRunUpdate(runID, "running")

								cmd = nextCmd
								stdoutPipe = nextOut
								stderrPipe = nextErr
								continue
							}
						}
					}
				}
			}
		}

		// Finalize run (no further restarts).
		var decision *PendingDecision
		if status == "completed" {
			startIdx := rs.turnStartIdx
			if startIdx < 0 || startIdx > len(rs.events) {
				startIdx = 0
			}
			decision = DetectPendingDecision(rs.events[startIdx:])
		}
		rs.summary.Status = status
		rs.summary.ExitCode = &exitCode
		rs.summary.Error = errMsg
		rs.summary.FinishedAt = nowUTC()
		rs.summary.PendingDecision = decision
		rs.summary.CurrentActivity = ""
		rs.summary.CurrentActivityAt = ""
		rs.hasExplicitFocus = false
		rs.done = true
		finishedAt := rs.summary.FinishedAt
		charName := rs.summary.CharacterName
		rs.mu.Unlock()

		// Release single-writer reservations under m.mu -> rs.mu lock order.
		m.mu.Lock()
		rs.mu.Lock()
		rs.busy = false
		m.releaseCharLocked(charName, runID)
		rs.mu.Unlock()
		m.mu.Unlock()

		if terminatedByRalph {
			rs.appendEvent(StreamEvent{
				At:      finishedAt,
				Kind:    "status",
				Text:    fmt.Sprintf("Ralph Loop %s", ralphTermReason),
				IsError: true,
			})
			rs.writeLogJSON(map[string]any{
				"_ghost_reaper_meta": true,
				"event":              "ralph_terminated",
				"reason":             ralphTermReason,
				"stops_in_window":    ralphStopsInWindow,
				"finished_at":        finishedAt,
			})
		}

		rs.appendEvent(StreamEvent{
			At:      finishedAt,
			Kind:    "status",
			Text:    fmt.Sprintf("Run %s (exit code %d)", status, exitCode),
			IsError: status == "failed",
		})

		rs.writeLogJSON(map[string]any{
			"_ghost_reaper_meta": true,
			"event":              "run_end",
			"status":             status,
			"exit_code":          exitCode,
			"finished_at":        finishedAt,
		})
		rs.closeLog()

		rs.mu.Lock()
		for ch := range rs.subs {
			close(ch)
			delete(rs.subs, ch)
		}
		rs.mu.Unlock()

		m.notifyRunUpdate(runID, status)
		return
	}
}

func (rs *runState) hasTurnText(candidate string) bool {
	trimmed := strings.TrimSpace(candidate)
	if trimmed == "" {
		return false
	}
	rs.mu.Lock()
	startIdx := rs.turnStartIdx
	if startIdx < 0 || startIdx > len(rs.events) {
		startIdx = 0
	}
	var buf strings.Builder
	for _, ev := range rs.events[startIdx:] {
		if ev.Kind == "text" && ev.Text != "" {
			buf.WriteString(ev.Text)
		}
	}
	rs.mu.Unlock()
	streamed := strings.TrimSpace(buf.String())
	if streamed == "" {
		return false
	}
	return streamed == trimmed || strings.Contains(streamed, trimmed)
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func extractActiveStepTitle(summary string) string {
	s := strings.TrimSpace(summary)
	if s == "" {
		return ""
	}
	// Ignore pure "N/M done" without an active step title
	if idx := strings.LastIndex(s, " ("); idx > 0 && strings.HasSuffix(s, " done)") {
		return strings.TrimSpace(s[:idx])
	}
	if strings.HasSuffix(s, " done") && strings.Contains(s, "/") {
		return ""
	}
	return s
}

func (m *Manager) recordEventEffects(rs *runState, ev StreamEvent) {
	var (
		rec             TokenUsageRecord
		shouldEmit      bool
		activityChanged bool
		runID           string
	)

	rs.mu.Lock()
	runID = rs.summary.ID
	if ev.SessionID != "" {
		if rs.summary.SessionID == "" {
			rs.summary.SessionID = ev.SessionID
		} else if ev.SessionID != rs.summary.SessionID {
			rs.summary.SessionID = ev.SessionID
			rs.turnIn = 0
			rs.turnOut = 0
			rs.turnCached = 0
			rs.turnThinking = 0
		}
	}
	if ev.Model != "" && rs.summary.Model == "" {
		rs.summary.Model = ev.Model
		if rs.summary.ThinkingLevel == "" {
			rs.summary.ThinkingLevel = InferEncodedThinking(ev.Model)
		}
	}
	if ev.Kind == "text" && ev.Text != "" {
		rs.lastTurnText += ev.Text
		if len(rs.lastTurnText) > 500 {
			rs.lastTurnText = rs.lastTurnText[len(rs.lastTurnText)-500:]
		}
	}
	if ev.Kind == "tool_end" {
		rs.summary.ToolCalls++
		if ev.IsError {
			rs.summary.ToolErrors++
		}
		if strings.EqualFold(ev.ToolName, "schedule") && ev.DurationSec > 0 {
			rs.summary.WaitSeconds += ev.DurationSec
		}
	}
	if ev.Kind == "tool_start" {
		switch ev.ToolName {
		case "update_focus":
			if f := strings.TrimSpace(ev.Summary); f != "" {
				rs.hasExplicitFocus = true
				if rs.summary.CurrentActivity != f {
					rs.summary.CurrentActivity = f
					rs.summary.CurrentActivityAt = ev.At
					activityChanged = true
				}
			}
		case "update_steps":
			if title := extractActiveStepTitle(ev.Summary); title != "" {
				rs.hasExplicitFocus = true
				if rs.summary.CurrentActivity != title {
					rs.summary.CurrentActivity = title
					rs.summary.CurrentActivityAt = ev.At
					activityChanged = true
				}
			}
		case "call_mcp_tool":
			if !rs.hasExplicitFocus {
				if act := summarizeMCPActivity(ev.ToolName, ev.ToolArgs); act != "" {
					if rs.summary.CurrentActivity != act {
						rs.summary.CurrentActivity = act
						rs.summary.CurrentActivityAt = ev.At
						activityChanged = true
					}
				}
			}
		}
	}
	if ev.Usage != nil {
		var dIn, dOut, dCached, dThink int64
		if !ev.Usage.Cumulative {
			dIn = ev.Usage.InputTokens
			dOut = ev.Usage.OutputTokens
			dCached = ev.Usage.CachedTokens
			dThink = ev.Usage.ThinkingTokens
		} else {
			dIn = maxInt64(0, ev.Usage.InputTokens-rs.turnIn)
			dOut = maxInt64(0, ev.Usage.OutputTokens-rs.turnOut)
			dCached = maxInt64(0, ev.Usage.CachedTokens-rs.turnCached)
			dThink = maxInt64(0, ev.Usage.ThinkingTokens-rs.turnThinking)
		}
		rs.turnIn += dIn
		rs.turnOut += dOut
		rs.turnCached += dCached
		rs.turnThinking += dThink

		rs.summary.TokensIn += dIn
		rs.summary.TokensOut += dOut
		rs.summary.TokensCached += dCached
		rs.summary.TokensThinking += dThink

		if dIn > 0 || dOut > 0 || dCached > 0 || dThink > 0 {
			shouldEmit = true
			rec = TokenUsageRecord{
				RunID:          rs.summary.ID,
				RunnerID:       rs.summary.RunnerID,
				CharacterName:  rs.summary.CharacterName,
				Model:          rs.summary.Model,
				ThinkingLevel:  rs.summary.ThinkingLevel,
				TokensIn:       dIn,
				TokensOut:      dOut,
				TokensCached:   dCached,
				TokensThinking: dThink,
				Turns:          rs.summary.TurnCount,
			}
		}
	}
	rs.mu.Unlock()

	if shouldEmit {
		m.mu.Lock()
		cb := m.onTokenUsage
		m.mu.Unlock()
		if cb != nil {
			cb(rec)
		}
	}
	if activityChanged {
		m.notifyRunUpdate(runID, "running")
	}
}

// ReplyRun continues a finished/stopped run by resuming its native session (or carrying forward context).
func (m *Manager) ReplyRun(id string, req ReplyRequest) (*RunSummary, error) {
	msg := strings.TrimSpace(req.Message)
	if msg == "" {
		return nil, fmt.Errorf("%w: reply message is required", ErrInvalidRequest)
	}

	m.mu.Lock()
	rs, ok := m.runs[id]
	if !ok {
		m.mu.Unlock()
		return nil, ErrRunNotFound
	}

	rs.mu.Lock()
	if !rs.done || rs.busy || rs.summary.Status == "running" {
		rs.mu.Unlock()
		m.mu.Unlock()
		return nil, ErrRunStillActive
	}
	charName := rs.summary.CharacterName
	if err := m.reserveCharLocked(charName, id); err != nil {
		rs.mu.Unlock()
		m.mu.Unlock()
		return nil, err
	}
	rs.busy = true
	runnerID := rs.summary.RunnerID
	sessionID := rs.summary.SessionID
	model := rs.summary.Model
	thinkingLevel := rs.cliThinking
	cwd := rs.summary.WorkingDir
	origPrompt := rs.summary.Prompt
	skip := rs.summary.SkipPermissions
	if req.SkipPermissions != nil {
		skip = *req.SkipPermissions
	}
	opts := RunOptions{
		Model:           model,
		ThinkingLevel:   thinkingLevel,
		SkipPermissions: skip,
		ExtraEnv:        m.extraEnvCopyLocked(),
	}
	prevTurnStart := rs.turnStartIdx
	if prevTurnStart < 0 || prevTurnStart > len(rs.events) {
		prevTurnStart = 0
	}
	prevTurnText := collectTurnText(rs.events[prevTurnStart:])
	logPath := rs.summary.LogPath
	rs.mu.Unlock()
	m.mu.Unlock()

	committed := false
	var prepMCP *PreparedMCP
	defer func() {
		if !committed {
			if prepMCP != nil {
				prepMCP.Cleanup()
			}
			m.mu.Lock()
			rs.mu.Lock()
			rs.busy = false
			m.releaseCharLocked(charName, id)
			rs.mu.Unlock()
			m.mu.Unlock()
		}
	}()

	spec, ok := LookupSpec(runnerID)
	if !ok {
		return nil, fmt.Errorf("%w: unknown runner %q", ErrInvalidRequest, runnerID)
	}

	var binPath string
	for _, info := range m.DetectRunners(false) {
		if info.ID == runnerID && info.Available {
			binPath = info.Path
			break
		}
	}
	if binPath == "" {
		return nil, fmt.Errorf("%w: %s not found on PATH", ErrRunnerUnavailable, spec.Binary)
	}

	promptArg := msg
	usedNativeResume := sessionID != "" && spec.BuildResumeArgs != nil
	if !usedNativeResume {
		if len(prevTurnText) > 2000 {
			prevTurnText = prevTurnText[len(prevTurnText)-2000:]
		}
		promptArg = fmt.Sprintf(
			"Continue from the previous run.\nOriginal goal: %s\nLast agent output:\n%s\n\nOperator reply / decision: %s",
			origPrompt, prevTurnText, msg,
		)
	}

	prepMCP, err := m.prepareMCP(spec.ID, charName)
	if err != nil {
		return nil, fmt.Errorf("prepare mcp config: %w", err)
	}
	applyPreparedMCP(&opts, prepMCP)
	if !usedNativeResume {
		promptArg = applyMCPPromptPrefix(promptArg, prepMCP)
	}

	m.mu.Lock()
	var cmd *exec.Cmd
	if m.resumeCmdFn != nil {
		cmd = m.resumeCmdFn(spec, binPath, sessionID, promptArg, opts, cwd)
	} else if m.cmdFn != nil {
		cmd = m.cmdFn(spec, binPath, promptArg, opts, cwd)
	} else if usedNativeResume {
		cmd = defaultBuildResumeCmd(spec, binPath, sessionID, promptArg, opts, cwd)
	} else {
		cmd = defaultBuildCmd(spec, binPath, promptArg, opts, cwd)
	}

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("stderr pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("start %s: %w", spec.Binary, err)
	}

	if logPath != "" {
		if f, openErr := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); openErr == nil {
			rs.logMu.Lock()
			if rs.logFile != nil {
				_ = rs.logFile.Close()
			}
			rs.logFile = f
			rs.logMu.Unlock()
		}
	}

	previewOpts := redactedRunOptions(opts, prepMCP)
	cmdPreview := buildCommandPreview(spec, previewOpts)
	if usedNativeResume {
		cmdPreview = buildResumePreview(spec, sessionID, previewOpts)
	}

	now := nowUTC()
	rs.mu.Lock()
	rs.done = false
	rs.stopManually = false
	rs.cmd = cmd
	rs.mcpCleanup = prepMCP.Cleanup
	if !(usedNativeResume && spec.ID == "agy") {
		rs.turnIn = 0
		rs.turnOut = 0
		rs.turnCached = 0
		rs.turnThinking = 0
	}
	rs.summary.TurnCount++
	rs.summary.Status = "running"
	rs.summary.SkipPermissions = skip
	rs.summary.CommandPreview = cmdPreview
	rs.summary.MCPServers = prepMCP.ServerNames
	rs.summary.ExitCode = nil
	rs.summary.Error = ""
	rs.summary.FinishedAt = ""
	rs.summary.PendingDecision = nil
	rs.summary.CurrentActivity = ""
	rs.summary.CurrentActivityAt = ""
	rs.hasExplicitFocus = false
	committed = true
	rs.mu.Unlock()
	m.mu.Unlock()

	rs.writeLogJSON(map[string]any{
		"_ghost_reaper_meta": true,
		"event":              "run_reply",
		"turn":               rs.summary.TurnCount,
		"session_id":         sessionID,
		"native_resume":      usedNativeResume,
		"mcp_servers":        prepMCP.ServerNames,
		"message":            msg,
		"at":                 now,
	})
	rs.appendEvent(StreamEvent{
		At:   now,
		Kind: "user_reply",
		Text: msg,
	})

	rs.mu.Lock()
	rs.turnStartIdx = len(rs.events)
	cp := rs.summary
	rs.mu.Unlock()

	m.notifyRunUpdate(id, "running")
	go m.waitAndStream(rs, spec.ID, cmd, stdoutPipe, stderrPipe)
	return &cp, nil
}

func (m *Manager) notifyRunUpdate(runID, status string) {
	if m.publish != nil {
		m.publish(map[string]any{
			"type":   "run_update",
			"run_id": runID,
			"status": status,
		})
	}
}

// ActiveRunForCharacter reports whether the given character currently has an active running agent session.
func (m *Manager) ActiveRunForCharacter(charName string) bool {
	key := normalizeCharKey(charName)
	if key == "" {
		return false
	}
	m.mu.Lock()
	runID := m.activeChars[key]
	rs := m.runs[runID]
	m.mu.Unlock()
	if runID == "" || rs == nil {
		return false
	}
	rs.mu.Lock()
	active := !rs.done && rs.busy && rs.summary.Status == "running"
	rs.mu.Unlock()
	return active
}

// SteerCharacter interrupts an active agent run for CharacterName, optionally executes RunReflex
// while the old process tree is stopped (guaranteeing single-writer control), and resumes the
// session with the steering prompt without triggering Ralph Loop crash penalties.
func (m *Manager) SteerCharacter(req SteerRequest) (*RunSummary, error) {
	key := normalizeCharKey(req.CharacterName)
	if key == "" {
		return nil, fmt.Errorf("%w: character_name is required", ErrInvalidRequest)
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return nil, fmt.Errorf("%w: steering prompt is required", ErrInvalidRequest)
	}

	m.mu.Lock()
	runID := m.activeChars[key]
	rs := m.runs[runID]
	m.mu.Unlock()
	if runID == "" || rs == nil {
		return nil, ErrRunNotFound
	}

	pausedCh := make(chan struct{})
	resumeCh := make(chan steerResumeMsg, 1)
	reflexCtx, reflexCancel := context.WithCancel(context.Background())

	rs.mu.Lock()
	if rs.done || !rs.busy || rs.summary.Status != "running" {
		rs.mu.Unlock()
		reflexCancel()
		return nil, ErrRunNotFound
	}
	if rs.steering {
		rs.mu.Unlock()
		reflexCancel()
		return nil, fmt.Errorf("steer already in progress for %s", req.CharacterName)
	}
	rs.steering = true
	rs.steeredInterrupt = true
	rs.steerPausedCh = pausedCh
	rs.steerPausedClosed = false
	rs.steerResumeCh = resumeCh
	rs.steerCancel = reflexCancel
	cmd := rs.cmd
	cancelCh := rs.ralphCancelCh
	rs.summary.CurrentActivity = "ALERT STEER: " + req.Summary
	rs.summary.CurrentActivityAt = nowUTC()
	rs.mu.Unlock()

	defer func() {
		reflexCancel()
		rs.mu.Lock()
		rs.steering = false
		rs.steerCancel = nil
		rs.mu.Unlock()
	}()

	rs.appendEvent(StreamEvent{
		At:      nowUTC(),
		Kind:    "alert_steer",
		Summary: req.Summary,
		Text:    fmt.Sprintf("Interrupting active turn for %s ALERT (%s)", strings.ToUpper(req.HighestTier), req.Summary),
	})
	m.notifyRunUpdate(runID, "running")

	killProcessTree(cmd)

	// Wait until waitAndStream confirms the previous process tree & MCP cleanup exited.
	select {
	case <-pausedCh:
	case <-time.After(15 * time.Second):
	}

	rs.mu.Lock()
	aborted := rs.stopManually || rs.done || m.isClosing()
	rs.mu.Unlock()
	if aborted {
		select {
		case resumeCh <- steerResumeMsg{Cancel: true}:
		default:
		}
		rs.mu.Lock()
		cp := cloneSummary(rs.summary)
		rs.mu.Unlock()
		return &cp, ErrRunNotFound
	}

	finalPrompt := req.Prompt
	if req.RunReflex != nil {
		reflexOut, reflexErr := req.RunReflex(reflexCtx)
		if reflexErr != nil && strings.TrimSpace(reflexOut) == "" {
			reflexOut = fmt.Sprintf("Reflex error: %v", reflexErr)
		}
		if strings.TrimSpace(reflexOut) != "" {
			rs.appendEvent(StreamEvent{
				At:      nowUTC(),
				Kind:    "alert_steer",
				Summary: "IMPERATIVE REFLEX",
				Text:    reflexOut,
			})
			finalPrompt += "\n### Imperative Reflex Output\n" + reflexOut + "\n"
		}
	}

	rs.mu.Lock()
	aborted = rs.stopManually || rs.done || m.isClosing()
	rs.mu.Unlock()
	if aborted {
		select {
		case resumeCh <- steerResumeMsg{Cancel: true}:
		default:
		}
		rs.mu.Lock()
		cp := cloneSummary(rs.summary)
		rs.mu.Unlock()
		return &cp, ErrRunNotFound
	}

	resumedCh := make(chan error, 1)
	resumeCh <- steerResumeMsg{
		Summary:   req.Summary,
		Prompt:    finalPrompt,
		ResumedCh: resumedCh,
	}

	select {
	case resumeErr := <-resumedCh:
		if resumeErr != nil {
			rs.mu.Lock()
			cp := cloneSummary(rs.summary)
			rs.mu.Unlock()
			return &cp, resumeErr
		}
	case <-cancelCh:
		rs.mu.Lock()
		cp := cloneSummary(rs.summary)
		rs.mu.Unlock()
		return &cp, ErrRunNotFound
	case <-time.After(15 * time.Second):
	}

	rs.mu.Lock()
	cp := cloneSummary(rs.summary)
	rs.mu.Unlock()
	return &cp, nil
}

// StopRun terminates a running agent process tree.
func (m *Manager) StopRun(id string) (*RunSummary, error) {
	m.mu.Lock()
	rs, ok := m.runs[id]
	m.mu.Unlock()
	if !ok {
		return nil, ErrRunNotFound
	}

	rs.mu.Lock()
	if !rs.done {
		rs.stopManually = true
		rs.cancelRalphLocked("Stopped by operator")
		if rs.steerCancel != nil {
			rs.steerCancel()
		}
		if rs.steerResumeCh != nil {
			select {
			case rs.steerResumeCh <- steerResumeMsg{Cancel: true}:
			default:
			}
		}
		cmd := rs.cmd
		rs.mu.Unlock()
		killProcessTree(cmd)
	} else {
		rs.mu.Unlock()
	}

	rs.mu.Lock()
	cp := cloneSummary(rs.summary)
	rs.mu.Unlock()
	return &cp, nil
}

// StopAll terminates all currently active agent runs (called on server shutdown).
func (m *Manager) StopAll() {
	m.mu.Lock()
	m.closing = true
	runs := make([]*runState, 0, len(m.runs))
	for _, r := range m.runs {
		runs = append(runs, r)
	}
	m.mu.Unlock()

	for _, r := range runs {
		r.mu.Lock()
		if !r.done {
			r.stopManually = true
			r.cancelRalphLocked("Stopped on shutdown")
			if r.steerCancel != nil {
				r.steerCancel()
			}
			if r.steerResumeCh != nil {
				select {
				case r.steerResumeCh <- steerResumeMsg{Cancel: true}:
				default:
				}
			}
			cmd := r.cmd
			r.mu.Unlock()
			killProcessTree(cmd)
		} else {
			r.mu.Unlock()
		}
	}
}

// ListRuns returns all tracked runs ordered newest first.
func (m *Manager) ListRuns() []RunSummary {
	m.mu.Lock()
	order := make([]string, len(m.runOrder))
	copy(order, m.runOrder)
	runsMap := make(map[string]*runState, len(m.runs))
	for k, v := range m.runs {
		runsMap[k] = v
	}
	m.mu.Unlock()

	out := make([]RunSummary, 0, len(order))
	for i := len(order) - 1; i >= 0; i-- {
		if rs, ok := runsMap[order[i]]; ok {
			rs.mu.Lock()
			out = append(out, cloneSummary(rs.summary))
			rs.mu.Unlock()
		}
	}
	return out
}

// GetRun returns the RunSummary for a single run ID.
func (m *Manager) GetRun(id string) (*RunSummary, bool) {
	m.mu.Lock()
	rs, ok := m.runs[id]
	m.mu.Unlock()
	if !ok {
		return nil, false
	}
	rs.mu.Lock()
	cp := cloneSummary(rs.summary)
	rs.mu.Unlock()
	return &cp, true
}

// Subscribe atomically returns historical events after `afterSeq`, an optional live channel (nil if done), and done flag.
func (m *Manager) Subscribe(id string, afterSeq int64) ([]StreamEvent, chan StreamEvent, bool, RunSummary, error) {
	m.mu.Lock()
	rs, ok := m.runs[id]
	m.mu.Unlock()
	if !ok {
		return nil, nil, false, RunSummary{}, ErrRunNotFound
	}

	rs.mu.Lock()
	defer rs.mu.Unlock()

	history := make([]StreamEvent, 0, len(rs.events))
	for _, ev := range rs.events {
		if ev.Seq > afterSeq {
			history = append(history, ev)
		}
	}
	if rs.done {
		return history, nil, true, cloneSummary(rs.summary), nil
	}
	ch := make(chan StreamEvent, subBufferSize)
	rs.subs[ch] = struct{}{}
	return history, ch, false, cloneSummary(rs.summary), nil
}

// Unsubscribe removes a live subscriber channel from a run.
func (m *Manager) Unsubscribe(id string, ch chan StreamEvent) {
	if ch == nil {
		return
	}
	m.mu.Lock()
	rs, ok := m.runs[id]
	m.mu.Unlock()
	if !ok {
		return
	}
	rs.mu.Lock()
	delete(rs.subs, ch)
	rs.mu.Unlock()
}
