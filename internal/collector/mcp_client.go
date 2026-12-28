package collector

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/frontier-reapers/go-ghostprotocol/procutil"
)

var (
	errMCPUnavailable = errors.New("mcp transport unavailable")
	errMCPTransport   = errors.New("mcp transport failure")
)

type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcErrorObj    `json:"error,omitempty"`
}

type rpcErrorObj struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpToolResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

type mcpSession struct {
	program string
	cliPath string
	cmd     *exec.Cmd
	stdin   io.WriteCloser

	writeMu sync.Mutex
	pendMu  sync.Mutex
	pending map[int64]chan rpcEnvelope
	closed  bool
	nextID  atomic.Int64
	done    chan struct{}

	stderrMu sync.Mutex
	stderr   strings.Builder
}

func startMCPSession(ctx context.Context, cliPath, program string) (*mcpSession, error) {
	args := make([]string, 0, 6)
	if program != "" {
		args = append(args, "--program", program)
	}
	args = append(args, "mcp", "--meta", "--reuse-connections")

	cmd := exec.Command(cliPath, args...)
	procutil.HideWindow(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("%w: stdin pipe: %v", errMCPTransport, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("%w: stdout pipe: %v", errMCPTransport, err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("%w: stderr pipe: %v", errMCPTransport, err)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%w: start mcp: %v", errMCPTransport, err)
	}

	sess := &mcpSession{
		program: program,
		cliPath: cliPath,
		cmd:     cmd,
		stdin:   stdin,
		pending: map[int64]chan rpcEnvelope{},
		done:    make(chan struct{}),
	}

	go sess.readStderrLoop(stderrPipe)
	go sess.readStdoutLoop(stdout)

	initCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if err := sess.initialize(initCtx); err != nil {
		errTxt := sess.stderrSummary()
		sess.Close()
		if isMCPUsageUnsupported(errTxt) || isMCPUsageUnsupported(err.Error()) {
			return nil, fmt.Errorf("mcp unsupported: %s", firstNonEmpty(errTxt, err.Error()))
		}
		if errTxt != "" {
			return nil, fmt.Errorf("%w: %v (%s)", errMCPTransport, err, errTxt)
		}
		return nil, fmt.Errorf("%w: %v", errMCPTransport, err)
	}

	return sess, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func isMCPUsageUnsupported(msg string) bool {
	low := strings.ToLower(msg)
	return strings.Contains(low, "unexpected argument") ||
		strings.Contains(low, "unrecognized") ||
		strings.Contains(low, "unknown flag") ||
		strings.Contains(low, "unknown option")
}

func (s *mcpSession) stderrSummary() string {
	s.stderrMu.Lock()
	defer s.stderrMu.Unlock()
	return strings.TrimSpace(s.stderr.String())
}

func (s *mcpSession) readStderrLoop(r io.Reader) {
	const maxStderrBytes = 4096
	buf := make([]byte, 1024)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			s.stderrMu.Lock()
			if s.stderr.Len() < maxStderrBytes {
				remain := maxStderrBytes - s.stderr.Len()
				if n > remain {
					n = remain
				}
				s.stderr.Write(buf[:n])
			}
			s.stderrMu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

func (s *mcpSession) readStdoutLoop(r io.Reader) {
	defer func() {
		_ = s.cmd.Wait()
		s.failAllPending()
		close(s.done)
	}()

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(scanner.Text(), "\ufeff"))
		if line == "" {
			continue
		}
		var env rpcEnvelope
		if err := json.Unmarshal([]byte(line), &env); err != nil {
			continue
		}
		if env.ID == nil {
			continue
		}
		s.pendMu.Lock()
		ch, ok := s.pending[*env.ID]
		if ok {
			delete(s.pending, *env.ID)
		}
		s.pendMu.Unlock()
		if ok {
			ch <- env
		}
	}
}

func (s *mcpSession) failAllPending() {
	s.pendMu.Lock()
	s.closed = true
	pending := s.pending
	s.pending = map[int64]chan rpcEnvelope{}
	s.pendMu.Unlock()
	for _, ch := range pending {
		close(ch)
	}
}

func (s *mcpSession) isAlive() bool {
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}

func (s *mcpSession) sendNotification(method string, params any) error {
	payload := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
	}
	if params != nil {
		payload["params"] = params
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if !s.isAlive() {
		return errMCPTransport
	}
	if _, err := s.stdin.Write(raw); err != nil {
		return fmt.Errorf("%w: write: %v", errMCPTransport, err)
	}
	return nil
}

func (s *mcpSession) roundTrip(ctx context.Context, method string, params any) (rpcEnvelope, error) {
	id := s.nextID.Add(1)
	ch := make(chan rpcEnvelope, 1)

	s.pendMu.Lock()
	if s.closed {
		s.pendMu.Unlock()
		return rpcEnvelope{}, errMCPTransport
	}
	s.pending[id] = ch
	s.pendMu.Unlock()

	cleanup := func() {
		s.pendMu.Lock()
		delete(s.pending, id)
		s.pendMu.Unlock()
	}

	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}
	raw, err := json.Marshal(req)
	if err != nil {
		cleanup()
		return rpcEnvelope{}, err
	}
	raw = append(raw, '\n')

	s.writeMu.Lock()
	_, writeErr := s.stdin.Write(raw)
	s.writeMu.Unlock()
	if writeErr != nil {
		cleanup()
		return rpcEnvelope{}, fmt.Errorf("%w: write: %v", errMCPTransport, writeErr)
	}

	select {
	case env, ok := <-ch:
		if !ok {
			return rpcEnvelope{}, fmt.Errorf("%w: mcp session closed", errMCPTransport)
		}
		return env, nil
	case <-s.done:
		cleanup()
		return rpcEnvelope{}, fmt.Errorf("%w: mcp session exited", errMCPTransport)
	case <-ctx.Done():
		cleanup()
		return rpcEnvelope{}, fmt.Errorf("%w: %v", errMCPTransport, ctx.Err())
	}
}

func (s *mcpSession) initialize(ctx context.Context) error {
	env, err := s.roundTrip(ctx, "initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    "ghost-reaper",
			"version": "1.0",
		},
	})
	if err != nil {
		return err
	}
	if env.Error != nil {
		return fmt.Errorf("initialize failed: %s", env.Error.Message)
	}
	return s.sendNotification("notifications/initialized", nil)
}

func (s *mcpSession) CallCommand(ctx context.Context, character, command string, arguments map[string]any) (map[string]any, error) {
	if arguments == nil {
		arguments = map[string]any{}
	}
	callArgs := map[string]any{
		"name":   command,
		"params": arguments,
	}
	if strings.TrimSpace(character) != "" {
		callArgs["character"] = character
	}

	env, err := s.roundTrip(ctx, "tools/call", map[string]any{
		"name":      "call_command",
		"arguments": callArgs,
	})
	if err != nil {
		return nil, err
	}
	if env.Error != nil {
		return nil, fmt.Errorf("%w: rpc error %d: %s", errMCPTransport, env.Error.Code, env.Error.Message)
	}

	var toolRes mcpToolResult
	if err := json.Unmarshal(env.Result, &toolRes); err != nil {
		return nil, fmt.Errorf("%w: decode tool result: %v", errMCPTransport, err)
	}

	var text string
	for _, c := range toolRes.Content {
		if c.Text != "" {
			text = strings.TrimSpace(strings.TrimPrefix(c.Text, "\ufeff"))
			break
		}
	}

	if toolRes.IsError {
		if text == "" {
			return nil, fmt.Errorf("mcp tool call failed")
		}
		var errPayload map[string]any
		dec := json.NewDecoder(strings.NewReader(text))
		dec.UseNumber()
		if err := dec.Decode(&errPayload); err == nil && errPayload != nil {
			var errCode string
			if dataMap, ok := errPayload["data"].(map[string]any); ok {
				errCode, _ = dataMap["code"].(string)
				errCode = strings.TrimSpace(errCode)
				if errCode == "pipe_error" {
					msg, _ := errPayload["message"].(string)
					return nil, fmt.Errorf("%w: %s", errMCPTransport, firstNonEmpty(msg, text))
				}
				if detail, ok := dataMap["detail"].(map[string]any); ok {
					if kind, _ := detail["kind"].(string); kind == "SeveralPrograms" {
						return nil, fmt.Errorf("%s", text)
					}
				}
			}
			if msg, ok := errPayload["message"].(string); ok && msg != "" {
				if errCode != "" && !strings.Contains(strings.ToLower(msg), strings.ToLower(errCode)) {
					return nil, fmt.Errorf("%s: %s", errCode, msg)
				}
				return nil, fmt.Errorf("%s", msg)
			}
			if errCode != "" && !strings.Contains(strings.ToLower(text), strings.ToLower(errCode)) {
				return nil, fmt.Errorf("%s: %s", errCode, text)
			}
		}
		return nil, fmt.Errorf("%s", text)
	}

	if text == "" {
		return map[string]any{}, nil
	}
	var parsed map[string]any
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	if err := dec.Decode(&parsed); err == nil && parsed != nil {
		if e, ok := parsed["error"]; ok && e != nil {
			if em, ok := e.(map[string]any); ok {
				if m, ok := em["message"].(string); ok && m != "" {
					return nil, fmt.Errorf("%s", m)
				}
			}
			return nil, fmt.Errorf("%v", e)
		}
		return parsed, nil
	}
	return map[string]any{"raw": text}, nil
}

func (s *mcpSession) Close() {
	if s == nil {
		return
	}
	s.writeMu.Lock()
	if s.stdin != nil {
		_ = s.stdin.Close()
	}
	s.writeMu.Unlock()

	select {
	case <-s.done:
		return
	case <-time.After(500 * time.Millisecond):
	}
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	select {
	case <-s.done:
	case <-time.After(500 * time.Millisecond):
	}
}

type mcpPool struct {
	mu                  sync.Mutex
	now                 func() time.Time
	sessions            map[string]*mcpSession
	failures            []time.Time
	consecutiveTrips    int
	disabledUntil       time.Time
	permanentlyDisabled bool
}

func newMCPPool() *mcpPool {
	return &mcpPool{
		now:      time.Now,
		sessions: map[string]*mcpSession{},
	}
}

func (p *mcpPool) nowTime() time.Time {
	if p != nil && p.now != nil {
		return p.now()
	}
	return time.Now()
}

func (p *mcpPool) CallCommand(ctx context.Context, cliPath, program, character, command string, arguments map[string]any) (map[string]any, time.Duration, error) {
	if p == nil || strings.TrimSpace(cliPath) == "" {
		return nil, 0, errMCPUnavailable
	}

	now := p.nowTime()
	p.mu.Lock()
	if p.permanentlyDisabled {
		p.mu.Unlock()
		return nil, 0, errMCPUnavailable
	}
	if !p.disabledUntil.IsZero() && now.Before(p.disabledUntil) {
		p.mu.Unlock()
		return nil, 0, errMCPUnavailable
	}
	sess := p.sessions[program]
	if sess != nil && (!sess.isAlive() || sess.cliPath != cliPath) {
		delete(p.sessions, program)
		old := sess
		sess = nil
		go old.Close()
	}
	p.mu.Unlock()

	if sess == nil {
		started, err := startMCPSession(ctx, cliPath, program)
		if err != nil {
			p.mu.Lock()
			if strings.Contains(err.Error(), "mcp unsupported:") {
				p.permanentlyDisabled = true
			} else {
				p.recordFailureLocked(p.nowTime())
			}
			p.mu.Unlock()
			return nil, 0, fmt.Errorf("%w: %v", errMCPUnavailable, err)
		}
		p.mu.Lock()
		if existing := p.sessions[program]; existing != nil && existing.isAlive() && existing.cliPath == cliPath {
			sess = existing
			go started.Close()
		} else {
			p.sessions[program] = started
			sess = started
		}
		p.mu.Unlock()
	}

	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	callStart := time.Now()
	res, err := sess.CallCommand(callCtx, character, command, arguments)
	rtt := time.Since(callStart)
	if err != nil && errors.Is(err, errMCPTransport) {
		p.mu.Lock()
		if cur := p.sessions[program]; cur == sess {
			delete(p.sessions, program)
		}
		p.recordFailureLocked(p.nowTime())
		p.mu.Unlock()
		sess.Close()
		return nil, rtt, err
	}
	if err == nil {
		p.mu.Lock()
		p.consecutiveTrips = 0
		p.failures = nil
		p.disabledUntil = time.Time{}
		p.mu.Unlock()
	}
	return res, rtt, err
}

func (p *mcpPool) recordFailureLocked(now time.Time) {
	cutoff := now.Add(-60 * time.Second)
	kept := p.failures[:0]
	for _, ts := range p.failures {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	kept = append(kept, now)
	p.failures = kept
	if len(p.failures) >= 2 {
		p.consecutiveTrips++
		cooldown := computeBackoffDuration(p.consecutiveTrips, 30*time.Second, 5*time.Minute)
		p.disabledUntil = now.Add(cooldown)
		p.failures = nil
	}
}

// ResetBackoff clears transient MCP cooldown state without clearing permanentlyDisabled.
func (p *mcpPool) ResetBackoff() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.failures = nil
	p.disabledUntil = time.Time{}
	p.consecutiveTrips = 0
	p.mu.Unlock()
}

func (p *mcpPool) PruneInactive(activePrograms map[string]bool) {
	if p == nil {
		return
	}
	p.mu.Lock()
	var toClose []*mcpSession
	for prog, sess := range p.sessions {
		if !activePrograms[prog] || !sess.isAlive() {
			toClose = append(toClose, sess)
			delete(p.sessions, prog)
		}
	}
	p.mu.Unlock()
	for _, sess := range toClose {
		sess.Close()
	}
}

func (p *mcpPool) CloseAll() {
	if p == nil {
		return
	}
	p.mu.Lock()
	toClose := make([]*mcpSession, 0, len(p.sessions))
	for prog, sess := range p.sessions {
		toClose = append(toClose, sess)
		delete(p.sessions, prog)
	}
	p.mu.Unlock()
	for _, sess := range toClose {
		sess.Close()
	}
}

func (p *mcpPool) ActiveCount() int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, sess := range p.sessions {
		if sess.isAlive() {
			n++
		}
	}
	return n
}
