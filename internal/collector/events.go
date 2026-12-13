package collector

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"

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
}

type eventStreamEntry struct {
	charName string
	program  string
	cancel   context.CancelFunc
}

func (c *Collector) ensureEventStream(charID, charName, program string) {
	c.mu.Lock()
	if !c.running || c.onAlertEvent == nil || c.stopCtx == nil {
		c.mu.Unlock()
		return
	}
	if _, err := os.Stat(c.cliPath); err != nil {
		c.mu.Unlock()
		return
	}
	if existing, ok := c.eventStreams[charID]; ok {
		if existing.charName == charName && existing.program == program {
			c.mu.Unlock()
			return
		}
		existing.cancel()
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

func (c *Collector) pruneInactiveEventStreams(activePaired map[string]bool) {
	c.mu.Lock()
	var toCancel []context.CancelFunc
	for cid, entry := range c.eventStreams {
		if !activePaired[cid] {
			toCancel = append(toCancel, entry.cancel)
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
	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		startedAt := time.Now()
		_ = c.streamEventsOnce(ctx, charID, charName, program)
		if ctx.Err() != nil {
			return
		}
		if time.Since(startedAt) > 30*time.Second {
			backoff = 2 * time.Second
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if backoff < 10*time.Second {
			backoff *= 2
			if backoff > 10*time.Second {
				backoff = 10 * time.Second
			}
		}
	}
}

func (c *Collector) buildEventStreamCmd(ctx context.Context, charName, program string, events []string) *exec.Cmd {
	c.mu.Lock()
	fn := c.eventCmdFn
	cliPath := c.cliPath
	c.mu.Unlock()
	if fn != nil {
		return fn(ctx, charName, program, events)
	}
	args := []string{"--character", charName}
	if program != "" {
		args = append(args, "--program", program)
	}
	args = append(args, "events", "--events", strings.Join(events, ","))
	cmd := exec.CommandContext(ctx, cliPath, args...)
	cmd.Stdin = nil
	return cmd
}

func (c *Collector) streamEventsOnce(ctx context.Context, charID, charName, program string) error {
	cmd := c.buildEventStreamCmd(ctx, charName, program, monitoredGameEvents)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}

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
			continue
		}
		c.mu.Lock()
		cb := c.onAlertEvent
		c.mu.Unlock()
		if cb != nil {
			cb(charID, charName, ev)
		}
	}
	scanErr := scanner.Err()
	waitErr := cmd.Wait()
	if scanErr != nil && !errors.Is(scanErr, os.ErrClosed) {
		return scanErr
	}
	return waitErr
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
