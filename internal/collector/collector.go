// Package collector polls connected EVE Frontier clients via the local
// Ghost Protocol / ARMY OF ONE CLI (ghostprotocol / armyofone / swarm) and syncs read-only telemetry to MemoryDB.
package collector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"ghost-reaper/internal/alerts"
	"ghost-reaper/internal/db"
	"github.com/frontier-reapers/go-ghostprotocol"
	"github.com/frontier-reapers/go-ghostprotocol/procutil"
	"github.com/frontier-reapers/go-ghostprotocol/procwatch"
)

const (
	DefaultProgram    = "ghost-reaper"
	DefaultPairScopes = "observe,nav,cargo,player,ship,combat,fleet,industry,build,character,social,ui,wallet"

	DefaultMaxConsecutiveFailures = 5
	DefaultBackoffInitial         = 5 * time.Second
	DefaultBackoffMax             = 60 * time.Second
)

// RequiredPairScopes returns the canonical list of ARMY OF ONE pairing scopes
// required for full Ghost Reaper automation.
func RequiredPairScopes() []string {
	parts := strings.Split(DefaultPairScopes, ",")
	out := make([]string, 0, len(parts))
	for _, s := range parts {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

const (
	telemetryMediumInterval = 20 * time.Second
	telemetrySlowInterval   = 60 * time.Second
	syncWindowMaxAge        = 30 * time.Second
	syncWindowMaxPoints     = 6
)

type syncSamplePoint struct {
	at         time.Time
	ok         int
	failed     int
	durationMs float64
	transport  string
}

type rpcCallMetric struct {
	Duration     time.Duration
	Transport    string
	OK           bool
	TransportErr bool
}

type telemetryCmd struct {
	key      string
	name     string
	interval time.Duration
}

var telemetryCommands = []telemetryCmd{
	// Fast tier (every poll): live ship, vitals, heat, shell, grid, cast, respawn.
	{"ship", "get_ship_state", 0},
	{"vitals", "get_vitals", 0},
	{"temperature", "get_temperature", 0},
	{"shell", "get_shell_status", 0},
	{"ships", "list_ships", 0},
	{"cast", "get_cast_status", 0},
	{"respawn", "get_respawn_state", 0},
	// Medium tier (every 20s or on delta/event invalidation).
	{"modules", "list_modules", telemetryMediumInterval},
	{"sections", "list_sections", telemetryMediumInterval},
	{"cargo", "list_cargo", telemetryMediumInterval},
	{"dock", "get_dock_status", telemetryMediumInterval},
	{"view", "get_view", telemetryMediumInterval},
	{"industry", "list_industry", telemetryMediumInterval},
	// Slow tier (every 60s or on system/ship change/event invalidation).
	{"system", "get_system_map", telemetrySlowInterval},
	{"my_structures", "list_my_structures", telemetrySlowInterval},
	{"objectives", "list_objectives", telemetrySlowInterval},
}

type charTelemetryCache struct {
	initialized   bool
	values        map[string]any
	lastFetched   map[string]time.Time
	dirtyKeys     map[string]bool
	lastSystemID  string
	lastShipID    string
	lastCargoUsed float64
	hasCargoUsed  bool
	lastPowerLoad float64
	lastPowerOut  float64
	hasPower      bool
	syncWindow    []syncSamplePoint
}

// ResolvedCLI describes the resolved Ghost Protocol / ARMY OF ONE CLI binary and server context.
type ResolvedCLI = ghostprotocol.ResolvedCLI

// InferServerFromCLIPath extracts the EVE Frontier server name (e.g. "liminality" or "stillness")
// from a CLI executable path, falling back to fallback (or "stillness") if unknown.
func InferServerFromCLIPath(cliPath, fallback string) string {
	return ghostprotocol.InferServer(cliPath, fallback)
}

// ResolveCLI locates the Ghost Protocol / ARMY OF ONE binary across Windows, macOS, WSL, and Linux/Wine.
func ResolveCLI(serverName string) string {
	return ResolveCLIInfo(serverName).Path
}

// ResolveCLIInfo locates the Ghost Protocol / ARMY OF ONE binary and reports server/existence metadata.
func ResolveCLIInfo(serverName string) ResolvedCLI {
	return ResolveCLIInfoForPath("", serverName)
}

// ResolveCLIInfoForPath also populates Wine metadata for explicit --cli paths.
func ResolveCLIInfoForPath(cliPath, serverName string) ResolvedCLI {
	res := ghostprotocol.ResolveCLIWithEnv(cliPath, serverName, procwatch.NewOSChecker())
	if !res.Exists && !res.Explicit {
		requested := res.RequestedServer
		if requested == "" {
			requested = strings.ToLower(strings.TrimSpace(serverName))
		}
		if requested == "" {
			requested = strings.ToLower(strings.TrimSpace(os.Getenv("EVE_FRONTIER_SERVER")))
		}
		if requested == "" {
			requested = "stillness"
		}
		isFile := func(p string) bool {
			info, err := os.Stat(p)
			return err == nil && info.Mode().IsRegular()
		}
		if regRes, ok := resolveCLIFromRegistry(runtime.GOOS, os.Getenv, isFile, requested); ok {
			resolved := ghostprotocol.ResolveCLI(regRes.Path, requested)
			resolved.Explicit = false
			return resolved
		}
	}
	return res
}

func resolveCLIFromRegistry(
	goos string,
	getenv func(string) string,
	exists func(string) bool,
	requestedServer string,
) (ResolvedCLI, bool) {
	if getenv == nil || exists == nil {
		return ResolvedCLI{}, false
	}
	regDir := strings.TrimSpace(getenv("FRONTIER_CLIENT_API_REGISTRY"))
	if regDir == "" {
		if localAppData := strings.TrimSpace(getenv("LOCALAPPDATA")); localAppData != "" {
			regDir = filepath.Join(localAppData, "frontier-client-api", "registry")
		}
	}
	if regDir == "" {
		return ResolvedCLI{}, false
	}
	entries, err := os.ReadDir(regDir)
	if err != nil {
		return ResolvedCLI{}, false
	}

	requested := strings.ToLower(strings.TrimSpace(requestedServer))
	if requested == "" {
		requested = "stillness"
	}

	var bins []string
	switch goos {
	case "windows":
		bins = []string{"ghostprotocol.exe", "armyofone.exe", "swarm.exe"}
	case "darwin":
		bins = []string{"ghostprotocol", "armyofone", "swarm"}
	default:
		bins = []string{"ghostprotocol", "ghostprotocol.exe", "armyofone", "armyofone.exe", "swarm", "swarm.exe"}
	}

	type regEntry struct {
		Root string `json:"root"`
	}

	bestPath := ""
	bestTier := 2
	bestBinIdx := len(bins)

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(regDir, entry.Name()))
		if err != nil {
			continue
		}
		var parsed regEntry
		if err := json.Unmarshal(raw, &parsed); err != nil {
			continue
		}
		root := strings.TrimSpace(parsed.Root)
		if root == "" {
			continue
		}

		roots := []string{root}
		if goos != "windows" && len(root) >= 3 && root[1] == ':' && (root[2] == '\\' || root[2] == '/') {
			drive := strings.ToLower(root[:1])
			if drive >= "a" && drive <= "z" {
				rest := strings.ReplaceAll(root[3:], `\`, "/")
				roots = append(roots, "/mnt/"+drive+"/"+rest)
			}
		}

		for _, r := range roots {
			for binIdx, bin := range bins {
				cand := filepath.Join(r, "bin64", bin)
				if goos != "windows" && strings.HasPrefix(r, "/mnt/") {
					cand = r + "/bin64/" + bin
				}
				if !exists(cand) {
					continue
				}
				inferred := InferServerFromCLIPath(cand, requested)
				tier := 1
				if strings.EqualFold(inferred, requested) {
					tier = 0
				}
				if tier < bestTier || (tier == bestTier && binIdx < bestBinIdx) {
					bestPath = cand
					bestTier = tier
					bestBinIdx = binIdx
				}
			}
		}
	}

	if bestPath == "" {
		return ResolvedCLI{}, false
	}
	return ResolvedCLI{
		Path:            bestPath,
		Server:          InferServerFromCLIPath(bestPath, requested),
		RequestedServer: requested,
		Exists:          true,
	}, true
}

// ResolveCLIFromClientExe locates a sibling Ghost Protocol CLI next to a running
// EVE Frontier client executable (e.g. exefile.exe in bin64/).
func ResolveCLIFromClientExe(clientExePath, serverName string) (ResolvedCLI, bool) {
	return ghostprotocol.ResolveCLIFromClientExe(clientExePath, serverName)
}

func resolveCLIInfoWith(
	goos string,
	getenv func(string) string,
	exists func(string) bool,
	lookPath func(string) (string, error),
	serverName string,
) ResolvedCLI {
	requested := strings.ToLower(strings.TrimSpace(serverName))
	if requested == "" && getenv != nil {
		requested = strings.ToLower(strings.TrimSpace(getenv("EVE_FRONTIER_SERVER")))
	}
	if requested == "" {
		requested = "stillness"
	}

	if getenv != nil {
		for _, envKey := range []string{"GHOSTPROTOCOL_CLI", "ARMYOFONE_CLI"} {
			if env := strings.TrimSpace(getenv(envKey)); env != "" {
				return ResolvedCLI{
					Path:            env,
					Server:          InferServerFromCLIPath(env, requested),
					RequestedServer: requested,
					Exists:          exists(env),
					Explicit:        true,
				}
			}
		}
	}

	home, _ := os.UserHomeDir()
	winePrefix := ""
	if getenv != nil {
		winePrefix = getenv("WINEPREFIX")
	}
	res := ghostprotocol.ResolveCLIWithDrives(goos, "", requested, home, winePrefix, []string{"C:"}, exists, lookPath)
	res.RequestedServer = requested
	if !res.Exists && !res.Explicit {
		if regRes, ok := resolveCLIFromRegistry(goos, getenv, exists, requested); ok {
			return regRes
		}
	}
	return res
}

func resolveCLIWith(goos string, getenv func(string) string, exists func(string) bool, serverName string) string {
	return resolveCLIInfoWith(goos, getenv, exists, nil, serverName).Path
}

type Collector struct {
	db           *db.MemoryDB
	cliPath      string
	server       string
	program      string
	pollInterval time.Duration
	onUpdate     func(map[string]any)

	pollMu sync.Mutex
	mu     sync.Mutex
	now    func() time.Time

	running       bool
	stopCh        chan struct{}
	stopCtx       context.Context
	stopCancel    context.CancelFunc
	wakeCh        chan struct{}
	forceWakePoll bool
	wg            sync.WaitGroup

	lastPollAt          string
	lastError           string
	maxFailures         int
	backoffInitial      time.Duration
	backoffMax          time.Duration
	consecutiveFailures int
	nextRetryAt         time.Time
	backoffSeconds      int
	circuitOpen         bool
	circuitError        string

	eventBackoffInitial time.Duration
	eventBackoffMax     time.Duration
	eventMaxFailures    int
	eventHealthyWindow  time.Duration

	prevConnected       map[string]bool
	prevSystems         map[string]string
	prevAlerts          map[string]map[string]bool
	pairingInFlight     map[string]bool
	statsSurveyedSystem map[string]string
	lastIntelScan       map[string]time.Time
	lastObjectWake      map[string]time.Time
	eventStreams        map[string]eventStreamEntry
	resolvedPrograms    map[string]string
	charCache           map[string]*charTelemetryCache
	transportMode       string
	mcpPool             *mcpPool
	lastTransport       string
	lastPollDurationMs  int64
	onAlertSnapshot     func(charID, charName string, snapshot map[string]any)
	onAlertEvent        func(charID, charName string, ev alerts.LiveEvent)
	procChecker         procwatch.Checker
	resolveCLI          func(server string) (ResolvedCLI, bool)
	onCLIDetected       func(eveServer, cliPath string)
	eventCmdFn          func(ctx context.Context, charName, program string, events []string) *exec.Cmd
	listClientsFn       func() ([]map[string]any, error)
	callCommandFn       func(character, program, command string, arguments map[string]any) (map[string]any, rpcCallMetric, error)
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
		program = strings.TrimSpace(os.Getenv("GHOSTPROTOCOL_PROGRAM"))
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
		now:                 time.Now,
		wakeCh:              make(chan struct{}, 1),
		maxFailures:         DefaultMaxConsecutiveFailures,
		backoffInitial:      DefaultBackoffInitial,
		backoffMax:          DefaultBackoffMax,
		eventBackoffInitial: defaultEventStreamBackoffInitial,
		eventBackoffMax:     defaultEventStreamBackoffMax,
		eventMaxFailures:    defaultEventStreamMaxFailures,
		eventHealthyWindow:  defaultEventStreamHealthyWindow,
		prevConnected:       map[string]bool{},
		prevSystems:         map[string]string{},
		prevAlerts:          map[string]map[string]bool{},
		pairingInFlight:     map[string]bool{},
		statsSurveyedSystem: map[string]string{},
		lastIntelScan:       map[string]time.Time{},
		lastObjectWake:      map[string]time.Time{},
		eventStreams:        map[string]eventStreamEntry{},
		resolvedPrograms:    map[string]string{},
		charCache:           map[string]*charTelemetryCache{},
		transportMode:       "auto",
		mcpPool:             newMCPPool(),
		procChecker:         procwatch.NewOSChecker(),
	}
}

// CLIPath returns the currently configured Ghost Protocol CLI binary path.
func (c *Collector) CLIPath() string {
	c.mu.Lock()
	p := c.cliPath
	c.mu.Unlock()
	return p
}

// SetCLIPath updates the Ghost Protocol CLI binary path safely at runtime.
func (c *Collector) SetCLIPath(cliPath string) {
	c.mu.Lock()
	c.cliPath = strings.TrimSpace(cliPath)
	c.mu.Unlock()
}

// SetProcChecker overrides the game client process detector used for lazy CLI discovery.
func (c *Collector) SetProcChecker(proc procwatch.Checker) {
	c.mu.Lock()
	c.procChecker = proc
	c.mu.Unlock()
}

// SetCLIResolver installs the application's lazy CLI resolver, including any
// platform-specific launcher setup. Without one, discover a running client's sibling CLI.
func (c *Collector) SetCLIResolver(resolve func(server string) (ResolvedCLI, bool)) {
	c.mu.Lock()
	c.resolveCLI = resolve
	c.mu.Unlock()
}

// SetOnCLIDetected registers a callback invoked when ensureCLIPath discovers a CLI.
func (c *Collector) SetOnCLIDetected(fn func(eveServer, cliPath string)) {
	c.mu.Lock()
	c.onCLIDetected = fn
	c.mu.Unlock()
}

func (c *Collector) ensureCLIPath() string {
	c.mu.Lock()
	cur := strings.TrimSpace(c.cliPath)
	proc := c.procChecker
	resolve := c.resolveCLI
	srv := c.server
	c.mu.Unlock()

	if cur != "" {
		if st, err := os.Stat(cur); err == nil && !st.IsDir() {
			return cur
		}
	}
	var resolved ResolvedCLI
	var found bool
	if resolve != nil {
		resolved, found = resolve(srv)
	} else if det, ok := proc.(procwatch.ClientDetector); ok {
		if running, exePath := det.DetectClient(); running && exePath != "" {
			resolved, found = ResolveCLIFromClientExe(exePath, srv)
		}
	}
	if !found || resolved.Path == "" {
		return cur
	}
	c.mu.Lock()
	if c.cliPath != cur && c.cliPath != "" {
		path := c.cliPath
		c.mu.Unlock()
		return path
	}
	c.cliPath = resolved.Path
	if resolved.Server != "" {
		c.server = resolved.Server
	}
	cb := c.onCLIDetected
	detectedSrv := c.server
	c.mu.Unlock()
	if cb != nil {
		cb(detectedSrv, resolved.Path)
	}
	return resolved.Path
}

// SetAlertHooks registers callbacks invoked on every collected snapshot and real-time game event.
func (c *Collector) SetAlertHooks(
	onSnapshot func(charID, charName string, snapshot map[string]any),
	onLiveEvent func(charID, charName string, ev alerts.LiveEvent),
) {
	c.mu.Lock()
	c.onAlertSnapshot = onSnapshot
	c.onAlertEvent = onLiveEvent
	c.mu.Unlock()
}

// SetServer records the active EVE Frontier server name reported in Collector.Status().
func (c *Collector) SetServer(server string) {
	c.mu.Lock()
	c.server = strings.ToLower(strings.TrimSpace(server))
	c.mu.Unlock()
}

// SetTransportMode selects the telemetry command transport: "auto" (default), "mcp", or "cli".
func (c *Collector) SetTransportMode(mode string) {
	clean := strings.ToLower(strings.TrimSpace(mode))
	switch clean {
	case "auto", "mcp", "cli":
	default:
		clean = "auto"
	}
	c.mu.Lock()
	c.transportMode = clean
	c.mu.Unlock()
}

// SetBackoffConfig overrides the exponential backoff and circuit-breaker thresholds.
func (c *Collector) SetBackoffConfig(maxFailures int, initial, max time.Duration) {
	c.mu.Lock()
	if maxFailures > 0 {
		c.maxFailures = maxFailures
	}
	if initial > 0 {
		c.backoffInitial = initial
	}
	if max > 0 {
		c.backoffMax = max
	}
	if c.backoffMax > 0 && c.backoffMax < c.backoffInitial {
		c.backoffMax = c.backoffInitial
	}
	c.mu.Unlock()
}

func (c *Collector) nowTimeLocked() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *Collector) nowTime() time.Time {
	c.mu.Lock()
	fn := c.now
	c.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return time.Now()
}

func computeBackoffDuration(failures int, initial, max time.Duration) time.Duration {
	if initial <= 0 {
		initial = DefaultBackoffInitial
	}
	if max < initial {
		max = initial
	}
	if failures <= 1 {
		return initial
	}
	d := initial
	for i := 1; i < failures; i++ {
		if d >= max/2 {
			return max
		}
		d *= 2
	}
	if d > max {
		return max
	}
	return d
}

func ceilSeconds(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	secs := int((d + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	return secs
}

func (c *Collector) resetBackoffLocked() {
	c.circuitOpen = false
	c.circuitError = ""
	c.consecutiveFailures = 0
	c.nextRetryAt = time.Time{}
	c.backoffSeconds = 0
}

func (c *Collector) recordSuccessLocked() {
	c.resetBackoffLocked()
	c.lastError = ""
}

func (c *Collector) recordFailureLocked(errMsg string) (trippedNow bool, failures int, backoffSec int) {
	wasOpen := c.circuitOpen
	c.lastError = errMsg
	c.consecutiveFailures++
	maxF := c.maxFailures
	if maxF <= 0 {
		maxF = DefaultMaxConsecutiveFailures
	}
	if c.consecutiveFailures >= maxF {
		c.circuitOpen = true
		c.circuitError = errMsg
		c.nextRetryAt = time.Time{}
		c.backoffSeconds = 0
		return !wasOpen, c.consecutiveFailures, 0
	}
	initial := c.backoffInitial
	if initial <= 0 {
		initial = DefaultBackoffInitial
	}
	maxD := c.backoffMax
	if maxD <= 0 {
		maxD = DefaultBackoffMax
	}
	delay := computeBackoffDuration(c.consecutiveFailures, initial, maxD)
	nowFn := c.now
	if nowFn == nil {
		nowFn = time.Now
	}
	c.nextRetryAt = nowFn().Add(delay)
	c.backoffSeconds = ceilSeconds(delay)
	return false, c.consecutiveFailures, c.backoffSeconds
}

func (c *Collector) signalWake(pollImmediately bool) {
	c.mu.Lock()
	if pollImmediately {
		c.forceWakePoll = true
	}
	ch := c.wakeCh
	c.mu.Unlock()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Rearm resets the collector circuit breaker, backoff state, MCP cooldowns, and
// tripped event streams, then wakes the background collector loop.
func (c *Collector) Rearm() map[string]any {
	c.mu.Lock()
	c.resetBackoffLocked()
	c.lastError = ""
	c.clearTrippedEventStreamsLocked()
	pool := c.mcpPool
	onUpdate := c.onUpdate
	c.mu.Unlock()

	if pool != nil {
		pool.ResetBackoff()
	}
	c.signalWake(true)

	st := c.Status()
	if onUpdate != nil {
		onUpdate(map[string]any{
			"type":      "collector_update",
			"collector": st,
		})
	}
	return st
}

func (c *Collector) Status() map[string]any {
	c.mu.Lock()
	var lastPoll, lastErr, nextRetry, circuitErr any
	if c.lastPollAt != "" {
		lastPoll = c.lastPollAt
	}
	if c.lastError != "" {
		lastErr = c.lastError
	}
	if !c.nextRetryAt.IsZero() {
		nextRetry = c.nextRetryAt.UTC().Format(time.RFC3339)
	}
	if c.circuitError != "" {
		circuitErr = c.circuitError
	}
	mode := c.transportMode
	if mode == "" {
		mode = "auto"
	}
	maxF := c.maxFailures
	if maxF <= 0 {
		maxF = DefaultMaxConsecutiveFailures
	}
	out := map[string]any{
		"running":               c.running,
		"cli_path":              c.cliPath,
		"poll_interval_s":       c.pollInterval.Seconds(),
		"last_poll_at":          lastPoll,
		"last_error":            lastErr,
		"transport_mode":        mode,
		"last_poll_ms":          c.lastPollDurationMs,
		"consecutive_failures":  c.consecutiveFailures,
		"max_failures":          maxF,
		"backoff_seconds":       c.backoffSeconds,
		"next_retry_at":         nextRetry,
		"circuit_open":          c.circuitOpen,
		"circuit_error":         circuitErr,
		"event_streams_tripped": c.trippedEventStreamCountLocked(),
	}
	if c.lastTransport != "" {
		out["transport"] = c.lastTransport
	}
	if c.server != "" {
		out["server"] = c.server
	}
	pool := c.mcpPool
	c.mu.Unlock()
	if pool != nil {
		out["mcp_sessions"] = pool.ActiveCount()
	} else {
		out["mcp_sessions"] = 0
	}
	return out
}

func (c *Collector) baseContext() context.Context {
	c.mu.Lock()
	ctx := c.stopCtx
	c.mu.Unlock()
	if ctx != nil {
		return ctx
	}
	return context.Background()
}

func (c *Collector) Start() {
	c.mu.Lock()
	if c.running {
		c.mu.Unlock()
		return
	}
	c.running = true
	c.stopCh = make(chan struct{})
	c.stopCtx, c.stopCancel = context.WithCancel(context.Background())
	if c.wakeCh == nil {
		c.wakeCh = make(chan struct{}, 1)
	}
	stopCh := c.stopCh
	wakeCh := c.wakeCh
	c.wg.Add(1)
	c.mu.Unlock()

	go func() {
		defer c.wg.Done()
		for {
			start := c.nowTime()
			c.PollOnce()

			c.mu.Lock()
			circuitOpen := c.circuitOpen
			nextRetry := c.nextRetryAt
			pollInt := c.pollInterval
			backoffInit := c.backoffInitial
			c.mu.Unlock()

			if circuitOpen {
				select {
				case <-stopCh:
					return
				case <-wakeCh:
					c.mu.Lock()
					force := c.forceWakePoll
					c.forceWakePoll = false
					c.mu.Unlock()
					if force {
						continue
					}
					// If woken without force (e.g., after PollNow), wait one normal interval.
					c.mu.Lock()
					nextRetry = c.nextRetryAt
					pollInt = c.pollInterval
					c.mu.Unlock()
				}
			}

			var wait time.Duration
			if !nextRetry.IsZero() {
				wait = nextRetry.Sub(c.nowTime())
				minWait := 250 * time.Millisecond
				if backoffInit > 0 && backoffInit < minWait {
					minWait = 10 * time.Millisecond
				}
				if wait < minWait {
					wait = minWait
				}
			} else {
				wait = pollInt - c.nowTime().Sub(start)
				if wait < 250*time.Millisecond {
					wait = 250 * time.Millisecond
				}
			}

			timer := time.NewTimer(wait)
			select {
			case <-stopCh:
				timer.Stop()
				return
			case <-wakeCh:
				timer.Stop()
				c.mu.Lock()
				force := c.forceWakePoll
				c.forceWakePoll = false
				c.mu.Unlock()
				if force {
					continue
				}
			case <-timer.C:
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
	cancel := c.stopCancel
	c.stopCancel = nil
	close(c.stopCh)
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	c.wg.Wait()
	if c.mcpPool != nil {
		c.mcpPool.CloseAll()
	}
}

func (c *Collector) getClients() ([]map[string]any, error) {
	c.mu.Lock()
	fn := c.listClientsFn
	c.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return c.listClients()
}

func isNotPairedError(msg string) bool {
	low := strings.ToLower(strings.TrimSpace(msg))
	if low == "" {
		return false
	}
	return strings.Contains(low, "not_paired") ||
		strings.Contains(low, "not paired") ||
		strings.Contains(low, "unpaired") ||
		strings.Contains(low, "no pairing")
}

func isGameProtocolRefusal(msg string) bool {
	low := strings.ToLower(strings.TrimSpace(msg))
	if low == "" {
		return false
	}
	for _, pat := range []string{
		"not_paired",
		"not paired",
		"unpaired",
		"no pairing",
		"severalprograms",
		"unknown character",
		"no client",
		"insufficient",
		"refused",
		"pairing denied",
		"user denied",
		"scope denied",
		"authorization denied",
		"request denied",
		"unknown command",
		"not in space",
		"notinspace",
		"invalid argument",
		"cooldown",
		"throttled",
	} {
		if strings.Contains(low, pat) {
			return true
		}
	}
	return false
}

func isCLITransportFailure(ctxErr, runErr error, parsed map[string]any, errMsg string) bool {
	if ctxErr != nil {
		return true
	}
	if parsed != nil {
		if e, ok := parsed["error"].(map[string]any); ok {
			if data, ok := e["data"].(map[string]any); ok {
				if code, _ := data["code"].(string); code == "pipe_error" {
					return true
				}
			}
		}
		if data, ok := parsed["data"].(map[string]any); ok {
			if code, _ := data["code"].(string); code == "pipe_error" {
				return true
			}
		}
		return false
	}
	if runErr != nil {
		return !isGameProtocolRefusal(errMsg)
	}
	return false
}

func (c *Collector) listClients() ([]map[string]any, error) {
	base := c.baseContext()
	if err := base.Err(); err != nil {
		return nil, err
	}
	cliPath := c.ensureCLIPath()
	if _, err := os.Stat(cliPath); err != nil {
		return nil, fmt.Errorf("Ghost Protocol / ARMY OF ONE CLI not found at %s", cliPath)
	}
	ctx, cancel := context.WithTimeout(base, 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, cliPath, "list")
	procutil.HideWindow(cmd)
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
		return nil, fmt.Errorf("ghostprotocol list failed: %s", msg)
	}

	raw := strings.TrimSpace(strings.TrimPrefix(stdout.String(), "\ufeff"))
	if raw == "" {
		return nil, nil
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var clients []map[string]any
	if err := dec.Decode(&clients); err != nil {
		return nil, fmt.Errorf("decode ghostprotocol list: %w", err)
	}
	return clients, nil
}

func resolveSeveralProgramsFallback(errMsg string) string {
	trimmed := strings.TrimSpace(errMsg)
	if trimmed == "" || !strings.Contains(trimmed, "SeveralPrograms") {
		return ""
	}
	var payload struct {
		Data struct {
			Detail struct {
				Kind     string   `json:"kind"`
				Programs []string `json:"programs"`
			} `json:"detail"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(trimmed), &payload); err == nil {
		if payload.Data.Detail.Kind == "SeveralPrograms" {
			for _, prog := range payload.Data.Detail.Programs {
				if strings.EqualFold(strings.TrimSpace(prog), DefaultProgram) {
					return strings.TrimSpace(prog)
				}
			}
		}
	}
	return ""
}

func (c *Collector) callCommand(character, program, command string) (map[string]any, error) {
	return c.callCommandWithArgs(character, program, command, map[string]any{})
}

func (c *Collector) callCommandWithArgs(character, program, command string, arguments map[string]any) (map[string]any, error) {
	res, _, err := c.callCommandWithMeta(character, program, command, arguments)
	return res, err
}

func (c *Collector) callCommandWithMeta(character, program, command string, arguments map[string]any) (map[string]any, rpcCallMetric, error) {
	base := c.baseContext()
	if err := base.Err(); err != nil {
		return nil, rpcCallMetric{}, err
	}
	c.mu.Lock()
	fn := c.callCommandFn
	c.mu.Unlock()
	if fn != nil {
		return fn(character, program, command, arguments)
	}
	ctx, cancel := context.WithTimeout(base, 15*time.Second)
	defer cancel()

	if program == "" {
		if cached := c.getResolvedProgram(character); cached != "" {
			program = cached
		}
	}

	c.mu.Lock()
	mode := c.transportMode
	pool := c.mcpPool
	c.mu.Unlock()
	if mode == "" {
		mode = "auto"
	}

	cliPath := c.ensureCLIPath()
	if mode != "cli" && pool != nil && (program != "" || mode == "mcp") {
		res, rtt, err := pool.CallCommand(ctx, cliPath, program, character, command, arguments)
		if err == nil {
			c.mu.Lock()
			c.lastTransport = "mcp"
			c.mu.Unlock()
			return res, rpcCallMetric{Duration: rtt, Transport: "mcp", OK: true}, nil
		}
		if errors.Is(err, errMCPUnavailable) || errors.Is(err, errMCPTransport) {
			if mode == "mcp" {
				return nil, rpcCallMetric{Duration: rtt, Transport: "mcp", TransportErr: true}, err
			}
		} else {
			if program == "" {
				if fallback := resolveSeveralProgramsFallback(err.Error()); fallback != "" {
					c.rememberResolvedProgram(character, fallback)
					return c.callCommandWithMeta(character, fallback, command, arguments)
				}
			}
			c.mu.Lock()
			c.lastTransport = "mcp"
			c.mu.Unlock()
			return nil, rpcCallMetric{Duration: rtt, Transport: "mcp"}, err
		}
	}

	c.mu.Lock()
	c.lastTransport = "cli"
	c.mu.Unlock()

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
	cmd := exec.CommandContext(ctx, cliPath, args...)
	procutil.HideWindow(cmd)
	cmd.Stdin = bytes.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	cliStart := time.Now()
	runErr := cmd.Run()
	cliRTT := time.Since(cliStart)
	outStr := strings.TrimSpace(strings.TrimPrefix(stdout.String(), "\ufeff"))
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
		if program == "" {
			if fallback := resolveSeveralProgramsFallback(msg); fallback != "" {
				c.rememberResolvedProgram(character, fallback)
				return c.callCommandWithMeta(character, fallback, command, arguments)
			}
		}
		return nil, rpcCallMetric{
			Duration:     cliRTT,
			Transport:    "cli",
			TransportErr: isCLITransportFailure(ctx.Err(), runErr, parsed, msg),
		}, fmt.Errorf("%s", msg)
	}
	if parsed != nil {
		if e, ok := parsed["error"]; ok && e != nil {
			if em, ok := e.(map[string]any); ok {
				if m, ok := em["message"].(string); ok {
					return nil, rpcCallMetric{Duration: cliRTT, Transport: "cli"}, fmt.Errorf("%s", m)
				}
			}
			return nil, rpcCallMetric{Duration: cliRTT, Transport: "cli"}, fmt.Errorf("%v", e)
		}
		return parsed, rpcCallMetric{Duration: cliRTT, Transport: "cli", OK: true}, nil
	}
	return map[string]any{"raw": outStr}, rpcCallMetric{Duration: cliRTT, Transport: "cli", OK: true}, nil
}

// PollOnce runs a single synchronous telemetry pass using tiered cadences.
func (c *Collector) PollOnce() map[string]any {
	return c.poll(false, false)
}

// PollNow runs a single synchronous full telemetry pass, bypassing tier caches
// and resetting any active backoff or tripped circuit breaker.
func (c *Collector) PollNow() map[string]any {
	return c.poll(true, true)
}

func (c *Collector) poll(forceFull, isManual bool) map[string]any {
	c.pollMu.Lock()
	defer c.pollMu.Unlock()

	if isManual {
		c.mu.Lock()
		c.resetBackoffLocked()
		c.lastError = ""
		c.clearTrippedEventStreamsLocked()
		pool := c.mcpPool
		c.mu.Unlock()
		if pool != nil {
			pool.ResetBackoff()
		}
		defer c.signalWake(false)
	} else {
		c.mu.Lock()
		circuitOpen := c.circuitOpen
		circuitErr := c.circuitError
		nextRetry := c.nextRetryAt
		lastErr := c.lastError
		c.mu.Unlock()
		if circuitOpen {
			return map[string]any{
				"ok":           false,
				"circuit_open": true,
				"error":        circuitErr,
				"connected":    0,
			}
		}
		if !nextRetry.IsZero() && c.nowTime().Before(nextRetry) {
			return map[string]any{
				"ok":            false,
				"backing_off":   true,
				"next_retry_at": nextRetry.UTC().Format(time.RFC3339),
				"error":         lastErr,
				"connected":     0,
			}
		}
	}

	pollStart := c.nowTime()
	clients, err := c.getClients()
	if err != nil {
		if c.baseContext().Err() != nil {
			return map[string]any{"ok": false, "error": err.Error(), "cancelled": true}
		}
		c.mu.Lock()
		c.lastPollAt = db.UTCNow()
		c.lastPollDurationMs = c.nowTimeLocked().Sub(pollStart).Milliseconds()
		tripped, fails, backoffSec := c.recordFailureLocked(err.Error())
		circuitOpen := c.circuitOpen
		onUpdate := c.onUpdate
		c.mu.Unlock()
		if tripped {
			c.stopAllEventStreams()
			if c.mcpPool != nil {
				c.mcpPool.CloseAll()
			}
		}
		if onUpdate != nil {
			onUpdate(map[string]any{
				"type":      "collector_update",
				"collector": c.Status(),
			})
		}
		return map[string]any{
			"ok":                   false,
			"error":                err.Error(),
			"connected":            0,
			"circuit_open":         circuitOpen,
			"consecutive_failures": fails,
			"backoff_seconds":      backoffSec,
		}
	}

	activeIDs := map[string]bool{}
	activeStreams := map[string]bool{}
	activePrograms := map[string]bool{}
	eligibleChars := 0
	transportFailedChars := 0
	firstTransportErr := ""

	for _, client := range clients {
		if err := c.baseContext().Err(); err != nil {
			return map[string]any{"ok": false, "error": err.Error(), "cancelled": true}
		}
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

		snapshot, outcome := c.collectCharacter(client, charID, charName, forceFull)
		disconn, _ := snapshot["pairing_disconnected"].(bool)
		hung, _ := snapshot["client_hung"].(bool)
		if !disconn && !hung && !outcome.notPaired {
			eligibleChars++
			if outcome.transportFailed && outcome.reqOK == 0 {
				transportFailedChars++
				if firstTransportErr == "" {
					firstTransportErr = outcome.transportErr
				}
			}
		}

		if c.db != nil {
			_ = c.db.UpsertCharacterState(snapshot)
		}

		c.mu.Lock()
		snapHook := c.onAlertSnapshot
		c.mu.Unlock()
		if snapHook != nil {
			snapHook(charID, charName, snapshot)
		}
		if !disconn && !outcome.transportFailed && !outcome.notPaired {
			if prog, ok := c.effectiveProgramFor(charID, charName); ok {
				activeStreams[charID] = true
				activePrograms[prog] = true
				c.ensureEventStream(charID, charName, prog)
			}
		}

		if c.db != nil {
			if sysMap, ok := snapshot["system"].(map[string]any); ok && sysMap["solar_system_id"] != nil {
				_ = c.db.UpsertSystem(sysMap, charName)
			}
		}

		curSysID := ""
		curSysName := ""
		if sysMap, ok := snapshot["system"].(map[string]any); ok {
			if sysMap["solar_system_id"] != nil {
				curSysID = fmt.Sprintf("%v", sysMap["solar_system_id"])
			}
			curSysName, _ = sysMap["solar_system_name"].(string)
		}
		if curSysID == "" && client["solar_system_id"] != nil {
			curSysID = fmt.Sprintf("%v", client["solar_system_id"])
		}

		shipPos := extractPosition(snapshot["ship"])
		orbID, orbName := "", ""
		if c.db != nil && curSysID != "" && shipPos != nil {
			orbID, orbName, _ = c.db.ResolveNearestOrbital(curSysID, shipPos[0], shipPos[1], shipPos[2])
		}

		if c.db != nil {
			if myStructs, ok := snapshot["my_structures"].(map[string]any); ok {
				if rawList, ok := myStructs["structures"].([]any); ok && len(rawList) > 0 {
					var structs []map[string]any
					for _, item := range rawList {
						if sm, ok := item.(map[string]any); ok {
							if orbID != "" {
								if _, hasOrb := sm["orbital_id"]; !hasOrb {
									sm["orbital_id"] = orbID
								}
								if _, hasOrbName := sm["orbital_name"]; !hasOrbName && orbName != "" {
									sm["orbital_name"] = orbName
								}
							}
							structs = append(structs, sm)
						}
					}
					_ = c.db.UpsertStructures(structs, charName, true, curSysID, curSysName)
				}
			}
			c.ingestSnapshotIntel(charName, curSysID, curSysName, orbID, orbName, snapshot)
			c.emitTransitionEvents(charID, charName, snapshot)
			c.recordTelemetryEvent(charID, charName, snapshot)
			_ = c.db.IngestTelemetryTick(charID, charName, snapshot, time.Now())
		}

		if curSysID != "" && !outcome.transportFailed && !outcome.notPaired {
			c.mu.Lock()
			alreadySurveyed := c.statsSurveyedSystem[charID] == curSysID
			lastScan := c.lastIntelScan[charID]
			c.mu.Unlock()
			if !alreadySurveyed {
				c.syncCharacterMapStats(charID, charName, curSysID, curSysName)
				c.mu.Lock()
				c.statsSurveyedSystem[charID] = curSysID
				c.mu.Unlock()
			}
			if !alreadySurveyed || time.Since(lastScan) >= 60*time.Second {
				c.syncCharacterGalacticIntel(charID, charName, curSysID, curSysName, shipPos)
				c.mu.Lock()
				c.lastIntelScan[charID] = time.Now()
				c.mu.Unlock()
			}
		}
	}

	if err := c.baseContext().Err(); err != nil {
		return map[string]any{"ok": false, "error": err.Error(), "cancelled": true}
	}

	if c.db != nil {
		if disconnected, err := c.db.MarkDisconnectedExcept(activeIDs); err == nil {
			for _, name := range disconnected {
				_ = c.db.RecordEvent("client_disconnected", "warn", fmt.Sprintf("%s disconnected from local client list", name), "", name, nil)
			}
		}
	}
	c.pruneInactiveEventStreams(activeStreams)
	if c.mcpPool != nil {
		c.mcpPool.PruneInactive(activePrograms)
	}

	var (
		trippedNow   bool
		fails        int
		backoffSec   int
		circuitOpen  bool
		hadTransport bool
	)
	c.mu.Lock()
	for cid := range c.charCache {
		if !activeIDs[cid] {
			delete(c.charCache, cid)
		}
	}
	c.prevConnected = activeIDs
	c.lastPollAt = db.UTCNow()
	c.lastPollDurationMs = c.nowTimeLocked().Sub(pollStart).Milliseconds()
	pollAt := c.lastPollAt
	if eligibleChars > 0 && transportFailedChars == eligibleChars {
		hadTransport = true
		trippedNow, fails, backoffSec = c.recordFailureLocked(firstTransportErr)
		circuitOpen = c.circuitOpen
	} else {
		c.recordSuccessLocked()
	}
	onUpdate := c.onUpdate
	c.mu.Unlock()

	if trippedNow {
		c.stopAllEventStreams()
		if c.mcpPool != nil {
			c.mcpPool.CloseAll()
		}
	}
	if onUpdate != nil {
		if hadTransport {
			onUpdate(map[string]any{
				"type":      "collector_update",
				"collector": c.Status(),
			})
		}
		onUpdate(map[string]any{
			"type":            "telemetry_update",
			"at":              pollAt,
			"connected_count": len(activeIDs),
		})
	}
	if hadTransport {
		return map[string]any{
			"ok":                   false,
			"error":                firstTransportErr,
			"connected":            len(activeIDs),
			"circuit_open":         circuitOpen,
			"consecutive_failures": fails,
			"backoff_seconds":      backoffSec,
		}
	}
	return map[string]any{"ok": true, "connected": len(activeIDs)}
}

// IsClientHung returns true when a client's heartbeat has advanced more than
// 15 seconds past its last game_tick_at timestamp.
func IsClientHung(heartbeatVal, gameTickVal any) bool {
	hb, okHB := toFloat(heartbeatVal)
	gt, okGT := toFloat(gameTickVal)
	if !okHB || !okGT || hb <= 0 || gt <= 0 {
		return false
	}
	return (hb - gt) > 15.0
}

func (c *Collector) getOrCreateCharCache(charID string) *charTelemetryCache {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.charCache == nil {
		c.charCache = map[string]*charTelemetryCache{}
	}
	cache := c.charCache[charID]
	if cache == nil {
		cache = &charTelemetryCache{
			values:      map[string]any{},
			lastFetched: map[string]time.Time{},
			dirtyKeys:   map[string]bool{},
		}
		c.charCache[charID] = cache
	}
	return cache
}

func (c *Collector) invalidateTiers(charID string, keys ...string) {
	if charID == "" || len(keys) == 0 {
		return
	}
	c.mu.Lock()
	cache := c.charCache[charID]
	if cache != nil {
		if cache.dirtyKeys == nil {
			cache.dirtyKeys = map[string]bool{}
		}
		for _, k := range keys {
			if k != "" {
				cache.dirtyKeys[k] = true
			}
		}
	}
	c.mu.Unlock()
}

func roundSyncVal(v float64, decimals int) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	pow := math.Pow(10, float64(decimals))
	return math.Round(v*pow) / pow
}

// computeSyncSnapshot computes instantaneous and rolling-window sync frequency (Hz)
// and RTT metrics for a character's telemetry poll. Caller must hold c.mu when passing cache.
func computeSyncSnapshot(cache *charTelemetryCache, now time.Time, reqOK, reqFailed int, totalDur time.Duration, transport string) map[string]any {
	totalReqs := reqOK + reqFailed
	if totalReqs == 0 {
		return nil
	}
	durMs := float64(totalDur) / float64(time.Millisecond)
	if durMs < 0.01 {
		durMs = 0.01
	}
	sampleHz := 0.0
	if reqOK > 0 {
		sampleHz = float64(reqOK) / (durMs / 1000.0)
	}
	sampleRttMs := durMs / float64(totalReqs)

	pt := syncSamplePoint{
		at:         now,
		ok:         reqOK,
		failed:     reqFailed,
		durationMs: durMs,
		transport:  transport,
	}

	var window []syncSamplePoint
	if cache != nil {
		if reqOK == 0 && reqFailed > 0 {
			cache.syncWindow = []syncSamplePoint{pt}
		} else {
			cutoff := now.Add(-syncWindowMaxAge)
			kept := make([]syncSamplePoint, 0, len(cache.syncWindow)+1)
			for _, old := range cache.syncWindow {
				if !old.at.Before(cutoff) {
					kept = append(kept, old)
				}
			}
			kept = append(kept, pt)
			if len(kept) > syncWindowMaxPoints {
				kept = kept[len(kept)-syncWindowMaxPoints:]
			}
			cache.syncWindow = kept
		}
		window = cache.syncWindow
	} else {
		window = []syncSamplePoint{pt}
	}

	winOK := 0
	winFailed := 0
	winDurMs := 0.0
	for _, s := range window {
		winOK += s.ok
		winFailed += s.failed
		winDurMs += s.durationMs
	}
	windowHz := 0.0
	if winOK > 0 && winDurMs > 0 {
		windowHz = float64(winOK) / (winDurMs / 1000.0)
	}
	windowRttMs := 0.0
	if winTotal := winOK + winFailed; winTotal > 0 {
		windowRttMs = winDurMs / float64(winTotal)
	}

	return map[string]any{
		"hz":              roundSyncVal(windowHz, 2),
		"sample_hz":       roundSyncVal(sampleHz, 2),
		"avg_rtt_ms":      roundSyncVal(windowRttMs, 1),
		"sample_rtt_ms":   roundSyncVal(sampleRttMs, 1),
		"requests_ok":     reqOK,
		"requests_failed": reqFailed,
		"duration_ms":     roundSyncVal(durMs, 1),
		"transport":       transport,
		"window_samples":  len(window),
		"sampled_at":      db.UTCNow(),
	}
}

type charCollectOutcome struct {
	reqOK           int
	transportFailed bool
	transportErr    string
	notPaired       bool
}

func (c *Collector) collectCharacter(client map[string]any, charID, charName string, forceFull bool) (map[string]any, charCollectOutcome) {
	errs := map[string]string{}
	snapshot := map[string]any{
		"character_id":   charID,
		"character_name": charName,
		"connected":      true,
		"instance_id":    client["instance_id"],
		"pid":            client["pid"],
		"heartbeat":      client["heartbeat"],
		"game_tick_at":   client["game_tick_at"],
		"root":           client["root"],
		"ghost":          client["ghost"],
		"collected_at":   db.UTCNow(),
		"errors":         errs,
	}
	curSysID := ""
	if client["solar_system_id"] != nil {
		curSysID = fmt.Sprintf("%v", client["solar_system_id"])
		snapshot["solar_system_id"] = curSysID
	}
	curShipID := ""
	if client["ship_item_id"] != nil {
		curShipID = fmt.Sprintf("%v", client["ship_item_id"])
		snapshot["ship_item_id"] = curShipID
	}

	effectiveProgram, ok := c.effectiveProgramFor(charID, charName)
	if !ok {
		errs["pairing"] = "disconnected"
		snapshot["pairing_disconnected"] = true
		return snapshot, charCollectOutcome{}
	}

	cache := c.getOrCreateCharCache(charID)
	now := c.nowTime()

	if IsClientHung(client["heartbeat"], client["game_tick_at"]) {
		snapshot["client_hung"] = true
		c.mu.Lock()
		cache.syncWindow = nil
		lastT := c.lastTransport
		for k, v := range cache.values {
			snapshot[k] = v
		}
		c.mu.Unlock()
		snapshot["sync"] = map[string]any{
			"hz":              0.0,
			"sample_hz":       0.0,
			"avg_rtt_ms":      0.0,
			"sample_rtt_ms":   0.0,
			"requests_ok":     0,
			"requests_failed": 0,
			"duration_ms":     0.0,
			"transport":       lastT,
			"hung":            true,
			"sampled_at":      db.UTCNow(),
		}
		return snapshot, charCollectOutcome{}
	}

	dueKeys := map[string]bool{}
	c.mu.Lock()
	for k := range cache.dirtyKeys {
		dueKeys[k] = true
		delete(cache.dirtyKeys, k)
	}
	if cache.initialized {
		if curShipID != cache.lastShipID {
			for _, k := range []string{"ship", "vitals", "modules", "sections", "cargo", "cast", "dock", "industry", "nest", "view"} {
				delete(cache.values, k)
				delete(cache.lastFetched, k)
				dueKeys[k] = true
			}
		}
		if curSysID != "" && curSysID != cache.lastSystemID {
			for _, k := range []string{"system", "my_structures", "objectives"} {
				dueKeys[k] = true
			}
		}
	}
	cache.initialized = true
	cache.lastShipID = curShipID
	if curSysID != "" {
		cache.lastSystemID = curSysID
	}
	c.mu.Unlock()

	var (
		reqOK                    int
		reqFailed                int
		totalDur                 time.Duration
		transport                string
		consecutiveTransportErrs int
		lastTransportErr         string
		shortCircuitTransport    bool
		notPaired                bool
	)
	recordMetric := func(m rpcCallMetric) {
		if m.Transport != "" {
			transport = m.Transport
		}
		if m.OK {
			reqOK++
			totalDur += m.Duration
		} else if m.TransportErr {
			reqFailed++
			totalDur += m.Duration
		}
	}

	runCmd := func(tc telemetryCmd) (map[string]any, rpcCallMetric, error) {
		res, m, err := c.callCommandWithMeta(charName, effectiveProgram, tc.name, map[string]any{})
		if err != nil {
			if effectiveProgram == "" {
				if fallback := resolveSeveralProgramsFallback(err.Error()); fallback != "" {
					c.rememberResolvedProgram(charName, fallback)
					effectiveProgram = fallback
					res, m, err = c.callCommandWithMeta(charName, effectiveProgram, tc.name, map[string]any{})
				} else if cached := c.getResolvedProgram(charName); cached != "" {
					effectiveProgram = cached
				}
			}
		} else if effectiveProgram == "" {
			if cached := c.getResolvedProgram(charName); cached != "" {
				effectiveProgram = cached
			}
		}
		recordMetric(m)
		return res, m, err
	}

	// Pass 1: fast-tier commands (interval == 0).
	for _, tc := range telemetryCommands {
		if tc.interval != 0 {
			continue
		}
		if c.baseContext().Err() != nil {
			break
		}
		res, m, err := runCmd(tc)
		c.mu.Lock()
		cache.lastFetched[tc.key] = now
		if err != nil {
			delete(cache.values, tc.key)
			c.mu.Unlock()
			errs[tc.key] = err.Error()
			if isNotPairedError(err.Error()) {
				notPaired = true
				break
			}
			if m.TransportErr {
				consecutiveTransportErrs++
				lastTransportErr = err.Error()
				if consecutiveTransportErrs >= 2 {
					shortCircuitTransport = true
					break
				}
			} else {
				consecutiveTransportErrs = 0
			}
			continue
		}
		consecutiveTransportErrs = 0
		cache.values[tc.key] = res
		c.mu.Unlock()
		snapshot[tc.key] = res
	}

	// Inspect fast-tier deltas to trigger immediate medium-tier refreshes when relevant.
	c.mu.Lock()
	if vitals, ok := snapshot["vitals"].(map[string]any); ok {
		if cargoUsed, okCargo := toFloat(vitals["cargo_used"]); okCargo {
			if cache.hasCargoUsed && cargoUsed != cache.lastCargoUsed {
				dueKeys["cargo"] = true
			}
			cache.lastCargoUsed = cargoUsed
			cache.hasCargoUsed = true
		}
		pwrLoad, okLoad := toFloat(vitals["power_load"])
		pwrOut, okOut := toFloat(vitals["power_output"])
		if okLoad && okOut {
			if cache.hasPower && (pwrLoad != cache.lastPowerLoad || pwrOut != cache.lastPowerOut) {
				dueKeys["modules"] = true
				dueKeys["sections"] = true
			}
			cache.lastPowerLoad = pwrLoad
			cache.lastPowerOut = pwrOut
			cache.hasPower = true
		}
	}
	if respawn, ok := snapshot["respawn"].(map[string]any); ok {
		phase, _ := respawn["phase"].(string)
		if phase == "" {
			phase, _ = respawn["state"].(string)
		}
		if phase != "" && phase != "none" {
			dueKeys["view"] = true
		}
	}
	c.mu.Unlock()

	modulesFetched := false

	// Pass 2: medium & slow tier commands (fetch if due, otherwise carry forward cached values).
	if !shortCircuitTransport && !notPaired {
		for _, tc := range telemetryCommands {
			if tc.interval == 0 {
				continue
			}
			if c.baseContext().Err() != nil {
				break
			}
			c.mu.Lock()
			lastAt, hasFetched := cache.lastFetched[tc.key]
			cachedVal, hasCached := cache.values[tc.key]
			c.mu.Unlock()

			isDue := forceFull || dueKeys[tc.key] || !hasFetched || now.Sub(lastAt) >= tc.interval
			if !isDue {
				if hasCached {
					snapshot[tc.key] = cachedVal
				}
				continue
			}

			res, m, err := runCmd(tc)
			c.mu.Lock()
			cache.lastFetched[tc.key] = now
			if err != nil {
				delete(cache.values, tc.key)
				c.mu.Unlock()
				errs[tc.key] = err.Error()
				if isNotPairedError(err.Error()) {
					notPaired = true
					break
				}
				if m.TransportErr {
					consecutiveTransportErrs++
					lastTransportErr = err.Error()
					if consecutiveTransportErrs >= 2 {
						shortCircuitTransport = true
						break
					}
				} else {
					consecutiveTransportErrs = 0
				}
				continue
			}
			consecutiveTransportErrs = 0
			cache.values[tc.key] = res
			c.mu.Unlock()
			snapshot[tc.key] = res
			if tc.key == "modules" {
				modulesFetched = true
			}
		}
	}

	if !shortCircuitTransport && !notPaired {
		if modsMap, ok := snapshot["modules"].(map[string]any); ok {
			if modsList, ok := modsMap["modules"].([]any); ok {
				c.mu.Lock()
				cachedNest, hasCachedNest := cache.values["nest"]
				_, hasFetchedNest := cache.lastFetched["nest"]
				nestDue := forceFull || modulesFetched || dueKeys["nest"] || !hasFetchedNest
				c.mu.Unlock()

				if !nestDue {
					if hasCachedNest {
						snapshot["nest"] = cachedNest
					}
				} else {
					var nests []map[string]any
					for _, rawMod := range modsList {
						mod, ok := rawMod.(map[string]any)
						if !ok {
							continue
						}
						tname, _ := mod["type_name"].(string)
						low := strings.ToLower(tname)
						if (strings.Contains(low, "nest") || strings.Contains(low, "shell stable")) && mod["module_id"] != nil {
							nestRes, m, err := c.callCommandWithMeta(charName, effectiveProgram, "list_nest", map[string]any{"module_id": mod["module_id"]})
							recordMetric(m)
							if err == nil && nestRes != nil {
								nests = append(nests, map[string]any{
									"module_id": mod["module_id"],
									"type_name": tname,
									"data":      nestRes,
								})
							}
						}
					}
					c.mu.Lock()
					cache.lastFetched["nest"] = now
					if len(nests) > 0 {
						cache.values["nest"] = nests
						snapshot["nest"] = nests
					} else {
						delete(cache.values, "nest")
					}
					c.mu.Unlock()
				}
			}
		}
	}
	c.mu.Lock()
	syncSnap := computeSyncSnapshot(cache, now, reqOK, reqFailed, totalDur, transport)
	c.mu.Unlock()
	if syncSnap != nil {
		snapshot["sync"] = syncSnap
	}
	return snapshot, charCollectOutcome{
		reqOK:           reqOK,
		transportFailed: shortCircuitTransport,
		transportErr:    lastTransportErr,
		notPaired:       notPaired,
	}
}

func extractPosition(obj any) *[3]float64 {
	m, ok := obj.(map[string]any)
	if !ok || m == nil {
		return nil
	}
	posList, ok := m["position"].([]any)
	if !ok || len(posList) != 3 {
		return nil
	}
	x, okX := toFloat(posList[0])
	y, okY := toFloat(posList[1])
	z, okZ := toFloat(posList[2])
	if !okX || !okY || !okZ {
		return nil
	}
	return &[3]float64{x, y, z}
}

func (c *Collector) getResolvedProgram(charName string) string {
	key := strings.ToLower(strings.TrimSpace(charName))
	if key == "" {
		return ""
	}
	c.mu.Lock()
	prog := c.resolvedPrograms[key]
	c.mu.Unlock()
	return prog
}

func (c *Collector) rememberResolvedProgram(charName, program string) {
	key := strings.ToLower(strings.TrimSpace(charName))
	prog := strings.TrimSpace(program)
	if key == "" || prog == "" {
		return
	}
	c.mu.Lock()
	if c.resolvedPrograms == nil {
		c.resolvedPrograms = map[string]string{}
	}
	c.resolvedPrograms[key] = prog
	c.mu.Unlock()
}

func (c *Collector) clearResolvedProgram(charName string) {
	key := strings.ToLower(strings.TrimSpace(charName))
	if key == "" {
		return
	}
	c.mu.Lock()
	delete(c.resolvedPrograms, key)
	c.mu.Unlock()
}

func (c *Collector) effectiveProgramFor(charID, charName string) (string, bool) {
	effectiveProgram := c.program
	if c.db != nil {
		if pairing, err := c.db.GetPairing(charID); err == nil && pairing != nil {
			if pairing["status"] == "disconnected" {
				return "", false
			}
			if pairing["status"] == "paired" {
				if p, ok := pairing["program_name"].(string); ok && p != "" {
					return p, true
				}
			}
		}
	}
	if effectiveProgram == "" {
		if cached := c.getResolvedProgram(charName); cached != "" {
			effectiveProgram = cached
		}
	}
	return effectiveProgram, true
}

// ResolveProgramForCharacter determines the Ghost Protocol paired program name
// to bind for charName:
//  1. Active "paired" row matching charName (case-insensitive) in pairings table
//  2. Explicit program override (e.g. --program / GHOSTPROTOCOL_PROGRAM)
//  3. When charName is empty, the most recently updated "paired" row in pairings
//  4. DefaultProgram ("ghost-reaper")
func ResolveProgramForCharacter(store *db.MemoryDB, explicitProgram, charName string) string {
	targetChar := strings.TrimSpace(charName)
	explicit := strings.TrimSpace(explicitProgram)
	var latestPaired string

	if store != nil {
		if pairings, err := store.ListPairings(); err == nil {
			for _, p := range pairings {
				status, _ := p["status"].(string)
				if status != "paired" {
					continue
				}
				prog, _ := p["program_name"].(string)
				prog = strings.TrimSpace(prog)
				if prog == "" {
					continue
				}
				if latestPaired == "" {
					latestPaired = prog
				}
				if targetChar != "" {
					cname, _ := p["character_name"].(string)
					if strings.EqualFold(strings.TrimSpace(cname), targetChar) {
						return prog
					}
				}
			}
		}
	}

	if explicit != "" {
		return explicit
	}
	if targetChar == "" && latestPaired != "" {
		return latestPaired
	}
	return DefaultProgram
}

// ProgramForCharacter resolves the Ghost Protocol program name for charName,
// checking persisted pairings, cached runtime resolution, collector config, and DefaultProgram.
func (c *Collector) ProgramForCharacter(charName string) string {
	if c == nil {
		return DefaultProgram
	}
	targetChar := strings.TrimSpace(charName)
	if c.db != nil && targetChar != "" {
		if pairings, err := c.db.ListPairings(); err == nil {
			for _, p := range pairings {
				status, _ := p["status"].(string)
				if status != "paired" {
					continue
				}
				cname, _ := p["character_name"].(string)
				prog, _ := p["program_name"].(string)
				prog = strings.TrimSpace(prog)
				if prog != "" && strings.EqualFold(strings.TrimSpace(cname), targetChar) {
					return prog
				}
			}
		}
	}
	if targetChar != "" {
		if cached := strings.TrimSpace(c.getResolvedProgram(targetChar)); cached != "" {
			return cached
		}
	}
	return ResolveProgramForCharacter(c.db, c.program, targetChar)
}

func (c *Collector) ingestSnapshotIntel(charName, sysID, sysName, orbID, orbName string, snapshot map[string]any) {
	if sysID == "" {
		return
	}
	if shipsWrap, ok := snapshot["ships"].(map[string]any); ok {
		if list, ok := shipsWrap["ships"].([]any); ok {
			type npcAgg struct {
				npcType  string
				npcName  string
				count    int
				attacked bool
			}
			byType := map[string]*npcAgg{}
			for _, raw := range list {
				sm, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				isNPC, _ := sm["npc"].(bool)
				if !isNPC {
					isNPC, _ = sm["is_npc"].(bool)
				}
				if !isNPC {
					continue
				}
				npcType, _ := sm["type_name"].(string)
				npcType = strings.TrimSpace(npcType)
				if npcType == "" {
					npcType, _ = sm["name"].(string)
					npcType = strings.TrimSpace(npcType)
				}
				if npcType == "" {
					npcType = "Unknown NPC"
				}
				npcName, _ := sm["name"].(string)
				npcName = strings.TrimSpace(npcName)
				attacking, _ := sm["attacking_me"].(bool)
				targeting, _ := sm["targeting_me"].(bool)
				hostile, _ := sm["hostile"].(bool)
				agg, exists := byType[npcType]
				if !exists {
					agg = &npcAgg{npcType: npcType, npcName: npcName}
					byType[npcType] = agg
				}
				agg.count++
				if attacking || targeting || hostile {
					agg.attacked = true
				}
			}
			for _, agg := range byType {
				_, _ = c.db.UpsertNPCSighting(db.NPCSightingInput{
					SolarSystemID:   sysID,
					SolarSystemName: sysName,
					OrbitalID:       orbID,
					OrbitalName:     orbName,
					NPCType:         agg.npcType,
					NPCName:         agg.npcName,
					CountOnGrid:     agg.count,
					AttackedPlayer:  agg.attacked,
					SeenBy:          charName,
				})
				if agg.attacked && orbID != "" {
					_, _ = c.db.UpsertOrbital(db.OrbitalInput{
						SolarSystemID:   sysID,
						SolarSystemName: sysName,
						OrbitalID:       orbID,
						OrbitalName:     orbName,
						SafetyStatus:    "dangerous",
						SafetyNotes:     fmt.Sprintf("Hostile NPC (%s) observed attacking/targeting", agg.npcType),
						SafetySource:    "auto",
						DiscoveredBy:    charName,
					})
				}
			}
		}
	}

	if tempWrap, ok := snapshot["temperature"].(map[string]any); ok && orbID != "" {
		tState, _ := tempWrap["state"].(string)
		if tState == "overheated" || tState == "critical" {
			_, _ = c.db.UpsertOrbital(db.OrbitalInput{
				SolarSystemID:   sysID,
				SolarSystemName: sysName,
				OrbitalID:       orbID,
				OrbitalName:     orbName,
				SafetyStatus:    "dangerous",
				SafetyNotes:     fmt.Sprintf("Thermal hazard (%s)", tState),
				SafetySource:    "auto",
				DiscoveredBy:    charName,
			})
		}
	}
}

func (c *Collector) recordRiftSighting(charID, charName string, in db.RiftInput) {
	rec, isNew, err := c.db.UpsertRift(in)
	if err != nil || !isNew {
		return
	}
	sysLabel := in.SolarSystemName
	if sysLabel == "" {
		sysLabel = in.SolarSystemID
	}
	loc := sysLabel
	if in.OrbitalName != "" {
		loc = fmt.Sprintf("%s @ %s", sysLabel, in.OrbitalName)
	}
	_ = c.db.RecordEvent("rift_sighted", "warn", fmt.Sprintf("%s sighted rift %s in %s", charName, in.RiftName, loc), charID, charName, map[string]any{
		"solar_system_id": in.SolarSystemID,
		"rift_id":         in.RiftID,
		"rift_name":       in.RiftName,
		"orbital_name":    in.OrbitalName,
		"record":          rec,
	})
	if c.onUpdate != nil {
		c.onUpdate(map[string]any{"type": "intel_update", "data_type": "rifts"})
	}
}

func isResourceNearbyObject(obj map[string]any) (string, string, bool) {
	tname, _ := obj["type_name"].(string)
	gname, _ := obj["group_name"].(string)
	oname, _ := obj["name"].(string)
	tTrim := strings.TrimSpace(tname)
	if db.RawMineableTypes[tTrim] {
		return tTrim, tTrim, true
	}
	combined := strings.ToLower(tname + " " + gname + " " + oname)
	for _, kw := range []string{"asteroid", "ore", "wreck", "salvage", "debris", "husk", "crude", "bitumen", "pitch", "cache", "cinderwrack", "floe", "hoarfrost"} {
		if strings.Contains(combined, kw) {
			resName := tTrim
			if resName == "" {
				resName = strings.TrimSpace(oname)
			}
			if resName == "" {
				resName = strings.TrimSpace(gname)
			}
			if resName != "" {
				return resName, tTrim, true
			}
		}
	}
	return "", "", false
}

func (c *Collector) syncCharacterMapStats(charID, charName, solarSystemID, solarSystemName string) {
	effectiveProgram, ok := c.effectiveProgramFor(charID, charName)
	if !ok {
		return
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
		var orbBatch []db.OrbitalInput
		if raw, ok := lm["landmarks"].([]any); ok {
			for _, item := range raw {
				if m, ok := item.(map[string]any); ok {
					landmarks = append(landmarks, m)
					oid := ""
					if v := m["ball_id"]; v != nil {
						oid = fmt.Sprintf("%v", v)
					} else if v := m["item_id"]; v != nil {
						oid = fmt.Sprintf("%v", v)
					} else if v, ok := m["name"].(string); ok {
						oid = v
					}
					oname, _ := m["name"].(string)
					okind, _ := m["kind"].(string)
					pos := extractPosition(m)
					var px, py, pz *float64
					if pos != nil {
						px, py, pz = &pos[0], &pos[1], &pos[2]
					}
					if oid != "" {
						orbBatch = append(orbBatch, db.OrbitalInput{
							SolarSystemID:   solarSystemID,
							SolarSystemName: solarSystemName,
							OrbitalID:       oid,
							OrbitalName:     oname,
							OrbitalKind:     okind,
							PosX:            px,
							PosY:            py,
							PosZ:            pz,
							DiscoveredBy:    charName,
						})
					}
					if db.IsRiftText(oname) || db.IsRiftText(okind) {
						c.recordRiftSighting(charID, charName, db.RiftInput{
							SolarSystemID:   solarSystemID,
							SolarSystemName: solarSystemName,
							RiftID:          oid,
							RiftName:        oname,
							RiftType:        okind,
							Status:          "active",
							PosX:            px,
							PosY:            py,
							PosZ:            pz,
							SeenBy:          charName,
						})
					}
				}
			}
		}
		_ = c.db.RecordOrbitals(charID, charName, solarSystemID, landmarks)
		_ = c.db.UpsertOrbitalsBatch(solarSystemID, solarSystemName, charName, orbBatch)
	}
}

func (c *Collector) syncCharacterGalacticIntel(charID, charName, solarSystemID, solarSystemName string, shipPos *[3]float64) {
	effectiveProgram, ok := c.effectiveProgramFor(charID, charName)
	if !ok || solarSystemID == "" {
		return
	}

	shipOrbID, shipOrbName := "", ""
	if shipPos != nil {
		shipOrbID, shipOrbName, _ = c.db.ResolveNearestOrbital(solarSystemID, shipPos[0], shipPos[1], shipPos[2])
	}

	if sitesRes, err := c.callCommandWithArgs(charName, effectiveProgram, "list_sites", map[string]any{}); err == nil && sitesRes != nil {
		if raw, ok := sitesRes["sites"].([]any); ok {
			var orbBatch []db.OrbitalInput
			for _, item := range raw {
				sm, ok := item.(map[string]any)
				if !ok {
					continue
				}
				sid := ""
				if sm["ball_id"] != nil {
					sid = fmt.Sprintf("%v", sm["ball_id"])
				} else if sm["site_id"] != nil {
					sid = fmt.Sprintf("%v", sm["site_id"])
				} else if n, ok := sm["name"].(string); ok {
					sid = n
				}
				sname, _ := sm["name"].(string)
				if sname == "" {
					sname, _ = sm["title"].(string)
				}
				skind, _ := sm["kind"].(string)
				if skind == "" {
					skind = "Site"
				}
				pos := extractPosition(sm)
				var px, py, pz *float64
				if pos != nil {
					px, py, pz = &pos[0], &pos[1], &pos[2]
				}
				if sid != "" {
					orbBatch = append(orbBatch, db.OrbitalInput{
						SolarSystemID:   solarSystemID,
						SolarSystemName: solarSystemName,
						OrbitalID:       sid,
						OrbitalName:     sname,
						OrbitalKind:     "Site",
						PosX:            px,
						PosY:            py,
						PosZ:            pz,
						DiscoveredBy:    charName,
					})
				}
				if db.IsRiftText(sname) || db.IsRiftText(skind) {
					var distPtr *float64
					if d, ok := toFloat(sm["distance"]); ok {
						distPtr = &d
					}
					c.recordRiftSighting(charID, charName, db.RiftInput{
						SolarSystemID:   solarSystemID,
						SolarSystemName: solarSystemName,
						OrbitalID:       shipOrbID,
						OrbitalName:     shipOrbName,
						RiftID:          sid,
						RiftName:        sname,
						RiftType:        skind,
						Status:          "active",
						PosX:            px,
						PosY:            py,
						PosZ:            pz,
						DistanceM:       distPtr,
						SeenBy:          charName,
					})
				}
			}
			_ = c.db.UpsertOrbitalsBatch(solarSystemID, solarSystemName, charName, orbBatch)
		}
	}

	if sigRes, err := c.callCommandWithArgs(charName, effectiveProgram, "list_signatures", map[string]any{}); err == nil && sigRes != nil {
		if raw, ok := sigRes["signatures"].([]any); ok {
			for _, item := range raw {
				sm, ok := item.(map[string]any)
				if !ok {
					continue
				}
				title, _ := sm["title"].(string)
				name, _ := sm["name"].(string)
				tname, _ := sm["type_name"].(string)
				kind, _ := sm["kind"].(string)
				label := title
				if label == "" {
					label = name
				}
				if db.IsRiftText(title) || db.IsRiftText(name) || db.IsRiftText(tname) || db.IsRiftText(kind) {
					rid := ""
					if sm["scan_id"] != nil {
						rid = fmt.Sprintf("%v", sm["scan_id"])
					} else if sm["ball_id"] != nil {
						rid = fmt.Sprintf("%v", sm["ball_id"])
					} else {
						rid = label
					}
					var distPtr *float64
					if d, ok := toFloat(sm["distance"]); ok {
						distPtr = &d
					}
					c.recordRiftSighting(charID, charName, db.RiftInput{
						SolarSystemID:   solarSystemID,
						SolarSystemName: solarSystemName,
						OrbitalID:       shipOrbID,
						OrbitalName:     shipOrbName,
						RiftID:          rid,
						RiftName:        label,
						RiftType:        "Signature Rift",
						Status:          "active",
						DistanceM:       distPtr,
						SeenBy:          charName,
					})
				}
			}
		}
	}

	if visRes, err := c.callCommandWithArgs(charName, effectiveProgram, "list_visible_structures", map[string]any{}); err == nil && visRes != nil {
		if raw, ok := visRes["structures"].([]any); ok && len(raw) > 0 {
			var structs []map[string]any
			for _, item := range raw {
				if sm, ok := item.(map[string]any); ok {
					orbID, orbName := shipOrbID, shipOrbName
					if stPos := extractPosition(sm); stPos != nil {
						if oid, oname, found := c.db.ResolveNearestOrbital(solarSystemID, stPos[0], stPos[1], stPos[2]); found {
							orbID, orbName = oid, oname
						}
					}
					if orbID != "" {
						sm["orbital_id"] = orbID
						sm["orbital_name"] = orbName
					}
					structs = append(structs, sm)
				}
			}
			_ = c.db.UpsertStructures(structs, charName, false, solarSystemID, solarSystemName)
		}
	}

	if nearRes, err := c.callCommandWithArgs(charName, effectiveProgram, "list_nearby", map[string]any{
		"distance":       200000,
		"skip_group_ids": []int{226, 227},
	}); err == nil && nearRes != nil {
		if raw, ok := nearRes["objects"].([]any); ok {
			for _, item := range raw {
				obj, ok := item.(map[string]any)
				if !ok {
					continue
				}
				orbID, orbName := shipOrbID, shipOrbName
				objPos := extractPosition(obj)
				if objPos != nil {
					if oid, oname, found := c.db.ResolveNearestOrbital(solarSystemID, objPos[0], objPos[1], objPos[2]); found {
						orbID, orbName = oid, oname
					}
				}
				oname, _ := obj["name"].(string)
				tname, _ := obj["type_name"].(string)
				gname, _ := obj["group_name"].(string)
				if db.IsRiftText(oname) || db.IsRiftText(tname) || db.IsRiftText(gname) {
					rid := ""
					if obj["ball_id"] != nil {
						rid = fmt.Sprintf("%v", obj["ball_id"])
					} else {
						rid = oname
					}
					var px, py, pz, distPtr *float64
					if objPos != nil {
						px, py, pz = &objPos[0], &objPos[1], &objPos[2]
					}
					if d, ok := toFloat(obj["distance"]); ok {
						distPtr = &d
					}
					label := oname
					if label == "" {
						label = tname
					}
					c.recordRiftSighting(charID, charName, db.RiftInput{
						SolarSystemID:   solarSystemID,
						SolarSystemName: solarSystemName,
						OrbitalID:       orbID,
						OrbitalName:     orbName,
						RiftID:          rid,
						RiftName:        label,
						RiftType:        tname,
						Status:          "active",
						PosX:            px,
						PosY:            py,
						PosZ:            pz,
						DistanceM:       distPtr,
						SeenBy:          charName,
					})
					continue
				}
				if resName, srcType, isRes := isResourceNearbyObject(obj); isRes {
					_, _ = c.db.UpsertResource(db.ResourceInput{
						SolarSystemID:    solarSystemID,
						SolarSystemName:  solarSystemName,
						OrbitalID:        orbID,
						OrbitalName:      orbName,
						ResourceName:     resName,
						ResourceCategory: db.ClassifyResourceCategory(resName, srcType, gname),
						SourceObjectType: srcType,
						SeenBy:           charName,
					})
				}
			}
		}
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

		cliPath := c.ensureCLIPath()
		cmd := exec.CommandContext(ctx, cliPath,
			"--character", charName,
			"--program", prog,
			"pair",
			"--scopes", safeScopes,
		)
		procutil.HideWindow(cmd)
		cmd.Stdin = nil
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr

		runErr := cmd.Run()
		if runErr == nil {
			c.clearResolvedProgram(charName)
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
	c.stopEventStream(strings.TrimSpace(characterID))
	c.clearResolvedProgram(characterName)
	charID := strings.TrimSpace(characterID)
	c.mu.Lock()
	delete(c.charCache, charID)
	c.mu.Unlock()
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
					if db.IsHostileShip(sm) {
						hostiles++
					}
				}
			}
		}
	}
	if hostiles > 0 {
		activeAlerts["hostiles_on_grid"] = true
	}
	if hung, _ := snapshot["client_hung"].(bool); hung {
		activeAlerts["client_hung"] = true
	}
	if secWrap, ok := snapshot["sections"].(map[string]any); ok {
		if secList, ok := secWrap["sections"].([]any); ok {
			for _, rawSec := range secList {
				sec, ok := rawSec.(map[string]any)
				if !ok {
					continue
				}
				mark, _ := sec["load_mark"].(string)
				loadT, okLoad := toFloat(sec["load_t"])
				limitT, okLimit := toFloat(sec["limit_t"])
				if strings.TrimSpace(mark) != "" || (okLoad && okLimit && limitT > 0 && loadT/limitT >= 0.90) {
					activeAlerts["section_overload"] = true
					break
				}
			}
		}
	}

	labels := map[string]string{
		"fuel_low":         fmt.Sprintf("%s fuel below 15%%", charName),
		"hull_damaged":     fmt.Sprintf("%s hull damage >= 25%%", charName),
		"heat_warning":     fmt.Sprintf("%s thermal state: %s", charName, tempState),
		"shell_degraded":   fmt.Sprintf("%s Shell condition: %s", charName, shellCond),
		"hostiles_on_grid": fmt.Sprintf("%s detected %d hostile(s) on grid", charName, hostiles),
		"client_hung":      fmt.Sprintf("%s client appears hung (game_tick_at stalled behind heartbeat)", charName),
		"section_overload": fmt.Sprintf("%s assembly section load >= 90%% of limit", charName),
	}

	for alert := range activeAlerts {
		if !prevAlerts[alert] {
			c.mu.Lock()
			delegatedToAlerts := c.onAlertSnapshot != nil
			c.mu.Unlock()
			if !delegatedToAlerts {
				sev := "warn"
				if alert == "hull_damaged" || alert == "heat_warning" || alert == "hostiles_on_grid" || alert == "client_hung" {
					sev = "critical"
				}
				_ = c.db.RecordEvent(alert, sev, labels[alert], charID, charName, nil)
			}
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
