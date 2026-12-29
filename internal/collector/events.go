package collector

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/frontier-reapers/go-ghostprotocol/procutil"
	"ghost-reaper/internal/alerts"
)

var monitoredGameEvents = []string{
	"attacked_by",
	"locked_by",
	"hull_low",
	"hull_critical",
	"fuel_low",
	"status_effect_armed",
	"status_effect_triggered",
	"status_effect_disarmed",
	"shell_injured",
	"ship_lost",
	"death_screen",
	"respawn_map",
	"jumped",
	"dock_changed",
	"industry_job_ready",
	"module_empty",
	"warp_finished",
	"game_message",
	"object_added",
}

func isAlertGameEvent(evName string) bool {
	switch evName {
	case "attacked_by",
		"locked_by",
		"hull_low",
		"hull_critical",
		"fuel_low",
		"status_effect_armed",
		"status_effect_triggered",
		"status_effect_disarmed",
		"shell_injured",
		"ship_lost",
		"death_screen",
		"respawn_map",
		"jumped",
		"game_message":
		return true
	default:
		return false
	}
}

const objectAddedWakeDebounce = 1500 * time.Millisecond

func shouldWakeOnObjectAdded(payload map[string]any) bool {
	if payload == nil {
		return false
	}
	catName := strings.ToLower(strings.TrimSpace(strValAny(payload["category_name"])))
	grpName := strings.ToLower(strings.TrimSpace(strValAny(payload["group_name"])))
	typeName := strings.ToLower(strings.TrimSpace(strValAny(payload["type_name"])))
	pilotName := strings.TrimSpace(strValAny(payload["pilot_name"]))
	catID := intValAny(payload["category_id"])

	combined := catName + " " + grpName + " " + typeName
	for _, skip := range []string{
		"asteroid", "ore", "regolith", "wreck", "debris", "container",
		"celestial", "commodity", "material", "charge", "cloud", "anomaly",
	} {
		if strings.Contains(combined, skip) {
			return false
		}
	}
	if catName == "ship" || catName == "entity" || catID == 6 || catID == 11 {
		return true
	}
	if strings.Contains(typeName, "assembly") || pilotName != "" {
		return true
	}
	// Unresolved new object with no category/group/type metadata yet: wake to inspect.
	return catName == "" && grpName == "" && typeName == ""
}

func strValAny(v any) string {
	s, _ := v.(string)
	return s
}

func intValAny(v any) int64 {
	switch n := v.(type) {
	case json.Number:
		i, _ := n.Int64()
		return i
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	default:
		return 0
	}
}

func (c *Collector) handleLiveEventInvalidation(charID, evName string, payload map[string]any) {
	switch evName {
	case "jumped":
		c.invalidateTiers(charID, "system", "my_structures", "objectives")
	case "dock_changed":
		c.invalidateTiers(charID, "dock", "view", "cargo", "modules", "sections")
	case "industry_job_ready":
		c.invalidateTiers(charID, "industry", "cargo")
	case "module_empty":
		c.invalidateTiers(charID, "modules", "cargo")
	case "warp_finished":
		c.invalidateTiers(charID, "cast", "ship")
	case "ship_lost", "death_screen", "respawn_map":
		c.invalidateTiers(charID, "modules", "sections", "cargo", "view", "respawn", "dock")
	case "object_added":
		if !shouldWakeOnObjectAdded(payload) {
			return
		}
		nowFn := c.now
		if nowFn == nil {
			nowFn = time.Now
		}
		now := nowFn()
		c.mu.Lock()
		if c.lastObjectWake == nil {
			c.lastObjectWake = map[string]time.Time{}
		}
		if prev, ok := c.lastObjectWake[charID]; ok && now.Sub(prev) < objectAddedWakeDebounce {
			c.mu.Unlock()
			return
		}
		c.lastObjectWake[charID] = now
		c.mu.Unlock()
		c.signalWake(true)
	}
}

const (
	defaultEventStreamBackoffInitial = 5 * time.Second
	defaultEventStreamBackoffMax     = 60 * time.Second
	defaultEventStreamMaxFailures    = 5
	defaultEventStreamHealthyWindow  = 30 * time.Second
)

type eventStreamEntry struct {
	charName string
	program  string
	cancel   context.CancelFunc
	tripped  bool
	lastErr  string
}

func (c *Collector) ensureEventStream(charID, charName, program string) {
	c.mu.Lock()
	if !c.running || c.onAlertEvent == nil || c.stopCtx == nil || c.circuitOpen {
		c.mu.Unlock()
		return
	}
	if c.eventCmdFn == nil {
		if _, err := os.Stat(c.cliPath); err != nil {
			c.mu.Unlock()
			return
		}
	}
	if existing, ok := c.eventStreams[charID]; ok {
		if existing.tripped {
			c.mu.Unlock()
			return
		}
		if existing.charName == charName && existing.program == program {
			c.mu.Unlock()
			return
		}
		if existing.cancel != nil {
			existing.cancel()
		}
		delete(c.eventStreams, charID)
	}
	ctx, cancel := context.WithCancel(c.stopCtx)
	c.eventStreams[charID] = eventStreamEntry{
		charName: charName,
		program:  program,
		cancel:   cancel,
	}
	c.wg.Add(1)
	c.mu.Unlock()

	go func() {
		defer c.wg.Done()
		c.runEventStreamLoop(ctx, charID, charName, program)
	}()
}

func (c *Collector) stopEventStream(charID string) {
	c.mu.Lock()
	entry, ok := c.eventStreams[charID]
	if ok {
		delete(c.eventStreams, charID)
	}
	c.mu.Unlock()
	if ok && entry.cancel != nil {
		entry.cancel()
	}
}

func (c *Collector) stopAllEventStreams() {
	c.mu.Lock()
	var toCancel []context.CancelFunc
	for cid, entry := range c.eventStreams {
		if entry.cancel != nil {
			toCancel = append(toCancel, entry.cancel)
		}
		delete(c.eventStreams, cid)
	}
	c.mu.Unlock()
	for _, cancel := range toCancel {
		cancel()
	}
}

func (c *Collector) clearTrippedEventStreamsLocked() {
	for cid, entry := range c.eventStreams {
		if entry.tripped {
			delete(c.eventStreams, cid)
		}
	}
}

func (c *Collector) trippedEventStreamCountLocked() int {
	n := 0
	for _, entry := range c.eventStreams {
		if entry.tripped {
			n++
		}
	}
	return n
}

func (c *Collector) pruneInactiveEventStreams(activePaired map[string]bool) {
	c.mu.Lock()
	var toCancel []context.CancelFunc
	for cid, entry := range c.eventStreams {
		if !activePaired[cid] {
			if entry.cancel != nil {
				toCancel = append(toCancel, entry.cancel)
			}
			delete(c.eventStreams, cid)
		}
	}
	c.mu.Unlock()
	for _, cancel := range toCancel {
		if cancel != nil {
			cancel()
		}
	}
}

func (c *Collector) runEventStreamLoop(ctx context.Context, charID, charName, program string) {
	c.mu.Lock()
	initial := c.eventBackoffInitial
	maxD := c.eventBackoffMax
	maxFail := c.eventMaxFailures
	healthyWin := c.eventHealthyWindow
	c.mu.Unlock()

	if initial <= 0 {
		initial = defaultEventStreamBackoffInitial
	}
	if maxD <= 0 {
		maxD = defaultEventStreamBackoffMax
	}
	if maxD < initial {
		maxD = initial
	}
	if maxFail <= 0 {
		maxFail = defaultEventStreamMaxFailures
	}
	if healthyWin <= 0 {
		healthyWin = defaultEventStreamHealthyWindow
	}

	curProgram := program
	consecutiveFailures := 0
	for {
		if ctx.Err() != nil {
			return
		}
		if curProgram == "" {
			if cached := c.getResolvedProgram(charName); cached != "" {
				curProgram = cached
				c.updateEventStreamProgram(charID, charName, curProgram)
			}
		}
		startedAt := time.Now()
		fallback, receivedEvent, runErr := c.streamEventsOnce(ctx, charID, charName, curProgram)
		if ctx.Err() != nil {
			return
		}
		if fallback != "" && curProgram == "" {
			curProgram = fallback
			c.updateEventStreamProgram(charID, charName, curProgram)
			consecutiveFailures = 0
			continue
		}
		if receivedEvent || time.Since(startedAt) >= healthyWin {
			consecutiveFailures = 0
		} else {
			consecutiveFailures++
		}
		if consecutiveFailures >= maxFail {
			errMsg := "event stream exited repeatedly"
			if runErr != nil {
				errMsg = runErr.Error()
			}
			c.mu.Lock()
			if entry, ok := c.eventStreams[charID]; ok && entry.charName == charName {
				entry.tripped = true
				entry.cancel = nil
				entry.lastErr = errMsg
				c.eventStreams[charID] = entry
			}
			onUpdate := c.onUpdate
			c.mu.Unlock()
			if onUpdate != nil {
				onUpdate(map[string]any{
					"type":      "collector_update",
					"collector": c.Status(),
				})
			}
			return
		}

		delay := computeBackoffDuration(consecutiveFailures, initial, maxD)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (c *Collector) updateEventStreamProgram(charID, charName, program string) {
	if program == "" {
		return
	}
	c.mu.Lock()
	if entry, ok := c.eventStreams[charID]; ok && entry.charName == charName {
		entry.program = program
		c.eventStreams[charID] = entry
	}
	c.mu.Unlock()
}

func (c *Collector) buildEventStreamCmd(ctx context.Context, charName, program string, events []string) *exec.Cmd {
	c.mu.Lock()
	fn := c.eventCmdFn
	c.mu.Unlock()
	if fn != nil {
		return fn(ctx, charName, program, events)
	}
	cliPath := c.CLIPath()
	args := []string{"--character", charName}
	if program != "" {
		args = append(args, "--program", program)
	}
	args = append(args, "events", "--events", strings.Join(events, ","))
	cmd := exec.CommandContext(ctx, cliPath, args...)
	procutil.HideWindow(cmd)
	cmd.Stdin = nil
	return cmd
}

func (c *Collector) streamEventsOnce(ctx context.Context, charID, charName, program string) (string, bool, error) {
	cmd := c.buildEventStreamCmd(ctx, charName, program, monitoredGameEvents)
	var stderr bytes.Buffer
	if cmd.Stderr == nil {
		cmd.Stderr = &stderr
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", false, err
	}
	if err := cmd.Start(); err != nil {
		return "", false, err
	}

	var nonEventOut strings.Builder
	const maxNonEventBytes = 4096
	receivedEvent := false

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 16*1024), 1024*1024)
	for scanner.Scan() {
		if ctx.Err() != nil {
			break
		}
		line := strings.TrimSpace(strings.TrimPrefix(scanner.Text(), "\ufeff"))
		if line == "" {
			continue
		}
		ev, ok := parseLiveEventLine(line)
		if !ok {
			if nonEventOut.Len() < maxNonEventBytes {
				if nonEventOut.Len() > 0 {
					nonEventOut.WriteByte('\n')
				}
				nonEventOut.WriteString(line)
			}
			continue
		}
		receivedEvent = true
		c.handleLiveEventInvalidation(charID, ev.Event, ev.Payload)
		if isAlertGameEvent(ev.Event) {
			c.mu.Lock()
			cb := c.onAlertEvent
			c.mu.Unlock()
			if cb != nil {
				cb(charID, charName, ev)
			}
		}
	}
	scanErr := scanner.Err()
	waitErr := cmd.Wait()
	if waitErr != nil && program == "" {
		for _, candidate := range []string{stderr.String(), nonEventOut.String()} {
			if fallback := resolveSeveralProgramsFallback(candidate); fallback != "" {
				c.rememberResolvedProgram(charName, fallback)
				return fallback, receivedEvent, waitErr
			}
		}
	}
	if scanErr != nil && !errors.Is(scanErr, os.ErrClosed) {
		return "", receivedEvent, scanErr
	}
	return "", receivedEvent, waitErr
}

func parseLiveEventLine(line string) (alerts.LiveEvent, bool) {
	dec := json.NewDecoder(strings.NewReader(line))
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil || raw == nil {
		return alerts.LiveEvent{}, false
	}
	evName, _ := raw["event"].(string)
	if strings.TrimSpace(evName) == "" {
		evName, _ = raw["name"].(string)
	}
	if strings.TrimSpace(evName) == "" {
		return alerts.LiveEvent{}, false
	}
	ts, _ := raw["time"].(string)
	payload, _ := raw["payload"].(map[string]any)
	if payload == nil {
		payload = map[string]any{}
		for k, v := range raw {
			if k == "event" || k == "name" || k == "time" {
				continue
			}
			payload[k] = v
		}
	}
	return alerts.LiveEvent{
		Event:   strings.TrimSpace(evName),
		Time:    ts,
		Payload: payload,
	}, true
}
