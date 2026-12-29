package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestHelperProcess acts as a cross-platform mock CLI subprocess for Manager tests.
func TestHelperProcess(t *testing.T) {
	mode := os.Getenv("GHOST_REAPER_TEST_HELPER")
	if mode == "" {
		return
	}
	switch mode {
	case "stream":
		fmt.Println(`{"type":"init","model":"test-model"}`)
		fmt.Println(`{"type":"message","role":"assistant","content":"hello ","delta":true}`)
		fmt.Println(`{"type":"message","role":"assistant","content":"world","delta":true}`)
		fmt.Fprintln(os.Stderr, "warning on stderr")
		fmt.Println(`{"type":"result","status":"success"}`)
	case "model_usage":
		fmt.Println(`{"type":"init","model":"test-model"}`)
		fmt.Println(`{"type":"result","status":"success","usage":{"input_tokens":500,"output_tokens":75,"cache_read_input_tokens":100}}`)
	case "decision_turn1":
		fmt.Println(`{"event":"init","conversation_id":"conv-reply-001","init":{"cwd":"."}}`)
		fmt.Println(`{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"agent_response","duration_seconds":1.2,"usage":{"input_tokens":1000,"output_tokens":100,"cache_read_tokens":200}}}`)
		fmt.Println(`{"event":"result","result":{"status":"success","response":"Should I continue mining?","usage":{"input_tokens":1000,"output_tokens":100,"cache_read_tokens":200}}}`)
	case "decision_turn2":
		fmt.Println(`{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"agent_response","duration_seconds":0.8,"usage":{"input_tokens":400,"output_tokens":50,"cache_read_tokens":100}}}`)
		fmt.Println(`{"event":"result","result":{"status":"success","response":"Continuing mining loop now."}}`)
	case "claude_turn1":
		fmt.Println(`{"type":"system","subtype":"init","session_id":"claude-sess-001","model":"test-model"}`)
		fmt.Println(`{"type":"result","session_id":"claude-sess-001","result":"ready"}`)
	case "agy_steer_wait":
		fmt.Println(`{"event":"init","init":{"model":"steer-test"}}`)
		time.Sleep(30 * time.Second)
	case "agy_steer_tokens_t1":
		fmt.Println(`{"event":"init","conversation_id":"conv-steer-tok-1","init":{"cwd":"."}}`)
		fmt.Println(`{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"agent_response","duration_seconds":0.5,"usage":{"input_tokens":1000,"output_tokens":100,"cache_read_tokens":5000,"thinking_tokens":50}}}`)
		time.Sleep(30 * time.Second)
	case "agy_steer_tokens_t2":
		fmt.Println(`{"event":"init","conversation_id":"conv-steer-tok-1","init":{"cwd":"."}}`)
		fmt.Println(`{"event":"step_update","step_update":{"step_index":2,"state":"DONE","step_type":"agent_response","duration_seconds":0.5,"usage":{"input_tokens":400,"output_tokens":60,"cache_read_tokens":2000,"thinking_tokens":20}}}`)
		fmt.Println(`{"event":"result","result":{"status":"SUCCESS","response":"Done after steer","usage":{"input_tokens":1400,"output_tokens":160,"cache_read_tokens":7000,"thinking_tokens":70}}}`)
	case "sleep":
		fmt.Println(`{"type":"init","model":"sleep-model"}`)
		time.Sleep(30 * time.Second)
	case "agy_dedup_and_idle":
		fmt.Println(`{"event":"init","conversation_id":"conv-dedup-001","init":{"cwd":"."}}`)
		fmt.Println(`{"event":"step_update","step_update":{"step_index":1,"state":"ACTIVE","step_type":"agent_response","text_delta":"Hello "}}`)
		fmt.Println(`{"event":"step_update","step_update":{"step_index":1,"state":"ACTIVE","step_type":"agent_response","text_delta":"world"}}`)
		fmt.Println(`{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"agent_response","duration_seconds":0.5}}`)
		fmt.Fprintln(os.Stderr, "root agent idle; waiting for 1 background task(s) to finish")
		fmt.Println(`{"event":"result","result":{"status":"SUCCESS","response":"Hello world","duration_seconds":1.0}}`)
	case "agy_perm_denied":
		fmt.Println(`{"event":"init","conversation_id":"conv-perm-001","init":{"cwd":"."}}`)
		fmt.Fprintln(os.Stderr, `jetski: no output produced — a tool required the "mcp" permission that headless mode cannot prompt for, so it was auto-denied. Add an allow-rule under permissions.allow in settings`)
		fmt.Println(`{"event":"result","result":{"status":"SUCCESS","response":""}}`)
	case "agy_interrupted":
		fmt.Println(`{"event":"init","conversation_id":"conv-int-001","init":{"cwd":"."}}`)
		fmt.Fprintln(os.Stderr, "error: interrupted")
		fmt.Println(`{"event":"result","result":{"status":"ERROR","response":"partial output"}}`)
		os.Exit(1)
	case "pi_deltas":
		fmt.Println(`{"type":"session","id":"sess-pi-001"}`)
		fmt.Println(`{"type":"message_start","message":{"role":"assistant"}}`)
		fmt.Println(`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Hello "},"usage":{"input":10,"output":2}}`)
		fmt.Println(`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"world"},"usage":{"input":10,"output":4}}`)
		fmt.Println(`{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"Hello world"}]}}`)
		fmt.Println(`{"type":"agent_end"}`)
	}
	os.Exit(0)
}

func newTestManager(t *testing.T, mode string) *Manager {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	logDir := filepath.Join(t.TempDir(), "run-logs")
	mgr := NewManager(t.TempDir(), logDir, nil)
	mgr.resolveFn = func(spec RunnerSpec) (string, string, bool) {
		if spec.ID == "agy" {
			return exe, "test-1.0", true
		}
		return "", "", false
	}
	mgr.cmdFn = func(spec RunnerSpec, binPath, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		cmd := exec.Command(exe, "-test.run=TestHelperProcess", "--", prompt)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GHOST_REAPER_TEST_HELPER="+mode)
		configureCmd(cmd)
		return cmd
	}
	return mgr
}

func TestManagerStreamAndReplay(t *testing.T) {
	mgr := newTestManager(t, "stream")
	run, err := mgr.StartRun(StartRequest{
		RunnerID:        "agy",
		Prompt:          "Check {{character}}",
		CharacterName:   "Pilot01",
		SkipPermissions: true,
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	if run.Prompt != "Check Pilot01" {
		t.Fatalf("expected template substitution, got %q", run.Prompt)
	}

	// Subscribe and wait until completed
	history, ch, done, _, err := mgr.Subscribe(run.ID, 0)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	collected := append([]StreamEvent{}, history...)
	if !done && ch != nil {
		timeout := time.After(5 * time.Second)
	loop:
		for {
			select {
			case ev, ok := <-ch:
				if !ok {
					break loop
				}
				collected = append(collected, ev)
			case <-timeout:
				t.Fatalf("timed out waiting for stream completion")
			}
		}
	}

	var gotText string
	var gotStderr bool
	for _, ev := range collected {
		if ev.Kind == "text" {
			gotText += ev.Text
		}
		if ev.Kind == "stderr" {
			gotStderr = true
		}
	}
	if gotText != "hello world" {
		t.Fatalf("expected streamed text 'hello world', got %q", gotText)
	}
	if !gotStderr {
		t.Fatalf("expected stderr event to be captured")
	}

	// Verify replay after completion
	replay, ch2, done2, summary, err := mgr.Subscribe(run.ID, 0)
	if err != nil {
		t.Fatalf("Subscribe replay: %v", err)
	}
	if !done2 || ch2 != nil {
		t.Fatalf("expected done=true and nil channel on completed run")
	}
	if summary.Status != "completed" || len(replay) != len(collected) {
		t.Fatalf("unexpected replay summary=%+v len=%d vs %d", summary, len(replay), len(collected))
	}

	if summary.LogPath == "" {
		t.Fatalf("expected LogPath to be populated")
	}
	logBytes, err := os.ReadFile(summary.LogPath)
	if err != nil {
		t.Fatalf("read run log file %s: %v", summary.LogPath, err)
	}
	logContent := string(logBytes)
	if !strings.Contains(logContent, `{"type":"init","model":"test-model"}`) || !strings.Contains(logContent, "warning on stderr") || !strings.Contains(logContent, `"event":"run_end"`) {
		t.Fatalf("unexpected log file contents:\n%s", logContent)
	}
}

func TestManagerCharacterConflictAndStop(t *testing.T) {
	mgr := newTestManager(t, "sleep")
	run, err := mgr.StartRun(StartRequest{
		RunnerID:      "agy",
		Prompt:        "Hold position",
		CharacterName: "Pilot01",
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	defer mgr.StopAll()

	// Second run for same character must fail with ErrCharacterBusy
	_, err = mgr.StartRun(StartRequest{
		RunnerID:      "agy",
		Prompt:        "Second loop",
		CharacterName: "Pilot01",
	})
	if !errors.Is(err, ErrCharacterBusy) {
		t.Fatalf("expected ErrCharacterBusy, got %v", err)
	}

	if _, err := mgr.StopRun(run.ID); err != nil {
		t.Fatalf("StopRun: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cur, ok := mgr.GetRun(run.ID)
		if ok && cur.Status == "stopped" {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	cur, _ := mgr.GetRun(run.ID)
	t.Fatalf("expected run status 'stopped', got %+v", cur)
}

func TestResolveBinaryPrefersExeCmdBatOverPS1(t *testing.T) {
	dir := t.TempDir()
	// Create dummy .ps1 and .cmd files
	if err := os.WriteFile(filepath.Join(dir, "mocktool.ps1"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mocktool.cmd"), []byte("@echo off\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, ok := resolveBinaryWindows("mocktool", dir)
	if !ok {
		t.Fatalf("expected resolveBinaryWindows to find mocktool")
	}
	if filepath.Ext(got) == ".ps1" {
		t.Fatalf("resolveBinaryWindows must never return .ps1, got %s", got)
	}
	if runtime.GOOS == "windows" {
		t.Setenv("PATH", dir)
		gotWin, okWin := ResolveBinary("mocktool")
		if !okWin || filepath.Ext(gotWin) != ".cmd" {
			t.Fatalf("expected ResolveBinary on Windows to return .cmd, got (%q, %v)", gotWin, okWin)
		}
	}
}

func TestResolveBinaryCrossPlatform(t *testing.T) {
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		if err := os.WriteFile(filepath.Join(dir, "mocktool.cmd"), []byte("@echo off\r\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := os.WriteFile(filepath.Join(dir, "mocktool"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	got, ok := ResolveBinary("mocktool")
	if !ok || got == "" {
		t.Fatalf("expected ResolveBinary to locate mocktool on %s, got (%q, %v)", runtime.GOOS, got, ok)
	}
}

func TestManagerReplyAndTokenDeduplication(t *testing.T) {
	mgr := newTestManager(t, "decision_turn1")

	var recorded []TokenUsageRecord
	mgr.SetTokenUsageCallback(func(rec TokenUsageRecord) {
		recorded = append(recorded, rec)
	})

	mgr.resumeCmdFn = func(spec RunnerSpec, binPath, sessionID, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		exe, _ := os.Executable()
		cmd := exec.Command(exe, "-test.run=TestHelperProcess", "--", sessionID, prompt)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GHOST_REAPER_TEST_HELPER=decision_turn2")
		configureCmd(cmd)
		return cmd
	}

	run, err := mgr.StartRun(StartRequest{
		RunnerID:      "agy",
		Prompt:        "Check mining",
		CharacterName: "Pilot01",
		Model:         "gemini-4-neon-high",
		ThinkingLevel: "high",
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}

	// Wait for turn 1 completion
	deadline := time.Now().Add(5 * time.Second)
	var cur *RunSummary
	for time.Now().Before(deadline) {
		if r, ok := mgr.GetRun(run.ID); ok && r.Status == "completed" {
			cur = r
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if cur == nil {
		t.Fatalf("turn 1 did not complete in time")
	}
	if cur.SessionID != "conv-reply-001" {
		t.Fatalf("expected SessionID conv-reply-001, got %q", cur.SessionID)
	}
	if cur.PendingDecision == nil || cur.PendingDecision.Question != "Should I continue mining?" {
		t.Fatalf("expected PendingDecision, got %+v", cur.PendingDecision)
	}
	// Deduplication: step had 1000/100/200 and result cumulative had 1000/100/200 -> must NOT double count!
	if cur.TokensIn != 1000 || cur.TokensOut != 100 || cur.TokensCached != 200 {
		t.Fatalf("expected deduplicated turn 1 tokens 1000/100/200, got %d/%d/%d", cur.TokensIn, cur.TokensOut, cur.TokensCached)
	}

	// Send reply
	replied, err := mgr.ReplyRun(run.ID, ReplyRequest{Message: "Yes"})
	if err != nil {
		t.Fatalf("ReplyRun: %v", err)
	}
	if replied.TurnCount != 2 {
		t.Fatalf("expected TurnCount 2, got %d", replied.TurnCount)
	}

	deadline = time.Now().Add(5 * time.Second)
	cur = nil
	for time.Now().Before(deadline) {
		if r, ok := mgr.GetRun(run.ID); ok && r.Status == "completed" && r.TurnCount == 2 {
			cur = r
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if cur == nil {
		t.Fatalf("turn 2 did not complete in time")
	}
	if cur.PendingDecision != nil {
		t.Fatalf("expected nil PendingDecision after turn 2 statement, got %+v", cur.PendingDecision)
	}
	if cur.TokensIn != 1400 || cur.TokensOut != 150 || cur.TokensCached != 300 {
		t.Fatalf("expected cumulative tokens 1400/150/300 across turns, got %d/%d/%d", cur.TokensIn, cur.TokensOut, cur.TokensCached)
	}
	if len(recorded) != 2 {
		t.Fatalf("expected 2 token usage callback invocations, got %d", len(recorded))
	}
	if recorded[0].Model != "gemini-4-neon-high" || recorded[0].ThinkingLevel != "high" {
		t.Fatalf("expected model/thinking forwarded to TokenUsageRecord, got %+v", recorded[0])
	}

	// Verify log file recorded both turns and run_reply meta
	logBytes, err := os.ReadFile(cur.LogPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	if !strings.Contains(string(logBytes), `"event":"run_reply"`) || !strings.Contains(string(logBytes), "Continuing mining loop now.") {
		t.Fatalf("expected appended reply in log file:\n%s", string(logBytes))
	}
}

func TestManagerModelAutoCaptureAndInvalidThinking(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	mgr := NewManager(t.TempDir(), filepath.Join(t.TempDir(), "run-logs"), nil)
	mgr.resolveFn = func(spec RunnerSpec) (string, string, bool) {
		return exe, "test-1.0", true
	}
	mgr.cmdFn = func(spec RunnerSpec, binPath, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		cmd := exec.Command(exe, "-test.run=TestHelperProcess", "--", prompt)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GHOST_REAPER_TEST_HELPER=model_usage")
		configureCmd(cmd)
		return cmd
	}

	// Gemini rejects thinking_level via CLI
	if _, err := mgr.StartRun(StartRequest{
		RunnerID:      "gemini",
		Prompt:        "Scan",
		ThinkingLevel: "high",
	}); err == nil {
		t.Fatalf("expected error for unsupported thinking_level on gemini")
	}

	var lastRec TokenUsageRecord
	mgr.SetTokenUsageCallback(func(rec TokenUsageRecord) {
		lastRec = rec
	})
	run, err := mgr.StartRun(StartRequest{
		RunnerID:      "agy",
		Prompt:        "Scan",
		ThinkingLevel: "medium",
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	var cur *RunSummary
	for time.Now().Before(deadline) {
		if r, ok := mgr.GetRun(run.ID); ok && r.Status == "completed" {
			cur = r
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if cur == nil {
		t.Fatalf("run did not complete in time")
	}
	if cur.Model != "test-model" || cur.ThinkingLevel != "medium" {
		t.Fatalf("expected auto-captured model=test-model and thinking=medium, got model=%q thinking=%q", cur.Model, cur.ThinkingLevel)
	}
	if lastRec.Model != "test-model" || lastRec.ThinkingLevel != "medium" {
		t.Fatalf("expected token callback to record model/thinking, got %+v", lastRec)
	}
}

func TestManagerProbedThinkingValidation(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	mgr := NewManager(t.TempDir(), filepath.Join(t.TempDir(), "run-logs"), nil)
	mgr.resolveFn = func(spec RunnerSpec) (string, string, bool) {
		return exe, "test-1.0", true
	}
	mgr.probeFn = func(spec RunnerSpec, binPath string) RunnerCapabilities {
		if spec.ID == "codex" {
			return RunnerCapabilities{
				ModelsSource:   "codex app-server",
				ThinkingSource: "codex app-server",
				ThinkingLevels: []string{"low", "medium", "ultra"},
				Models: []ModelOption{
					{ID: "gpt-6.3-astra", Label: "GPT-6.3-Astra", SupportsThinking: boolPtr(true), ThinkingLevels: []string{"low", "ultra"}},
				},
			}
		}
		if spec.ID == "pi" {
			return RunnerCapabilities{
				ModelsSource:   "pi --list-models",
				ThinkingSource: "pi --help",
				ThinkingLevels: []string{"off", "low", "high"},
				Models: []ModelOption{
					{ID: "openrouter/amazon/nova-lite-v1", Label: "nova-lite-v1", Group: "openrouter", SupportsThinking: boolPtr(false)},
				},
			}
		}
		return RunnerCapabilities{}
	}
	mgr.cmdFn = func(spec RunnerSpec, binPath, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		cmd := exec.Command(exe, "-test.run=TestHelperProcess", "--", prompt)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GHOST_REAPER_TEST_HELPER=stream")
		configureCmd(cmd)
		return cmd
	}

	// Accepts dynamically probed "ultra" level for codex gpt-6.3-astra
	run, err := mgr.StartRun(StartRequest{
		RunnerID:      "codex",
		Prompt:        "Plan",
		Model:         "gpt-6.3-astra",
		ThinkingLevel: "ultra",
	})
	if err != nil {
		t.Fatalf("expected probed codex ultra level to succeed, got %v", err)
	}
	if run.ThinkingLevel != "ultra" || run.Model != "gpt-6.3-astra" {
		t.Fatalf("unexpected run metadata: %+v", run)
	}

	// Rejects thinking_level on a non-thinking Pi model
	if _, err := mgr.StartRun(StartRequest{
		RunnerID:      "pi",
		Prompt:        "Check",
		Model:         "openrouter/amazon/nova-lite-v1",
		ThinkingLevel: "high",
	}); err == nil {
		t.Fatalf("expected thinking level on non-thinking pi model to fail")
	}
}

func TestManagerEncodedThinkingInferenceAndNoFlag(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	mgr := NewManager(t.TempDir(), filepath.Join(t.TempDir(), "run-logs"), nil)
	mgr.resolveFn = func(spec RunnerSpec) (string, string, bool) {
		return exe, "test-1.0", true
	}
	mgr.probeFn = func(spec RunnerSpec, binPath string) RunnerCapabilities {
		if spec.ID == "agy" {
			return RunnerCapabilities{
				ModelsSource: "agy models",
				Models: []ModelOption{
					{ID: "gemini-4-neon-high", Label: "Gemini 4 Neon (High)"},
					{ID: "claude-opus-5-5-low", Label: "Claude Opus 5.5 (Low)"},
				},
			}
		}
		if spec.ID == "codex" {
			return RunnerCapabilities{
				ModelsSource: "codex app-server",
				Models: []ModelOption{
					{ID: "gpt-6.2-sol", Label: "GPT-6.2-Sol", ThinkingLevels: []string{"low", "high"}},
				},
			}
		}
		return RunnerCapabilities{}
	}

	var probes []RunnerInfo
	probes = mgr.DetectRunners(true)
	for _, p := range probes {
		if p.ID == "agy" && !p.ThinkingEncodedInModel {
			t.Fatalf("expected agy ThinkingEncodedInModel=true")
		}
		if p.ID == "codex" && p.ThinkingEncodedInModel {
			t.Fatalf("expected codex ThinkingEncodedInModel=false")
		}
	}

	var sawLaunchOpts RunOptions
	var sawResumeOpts RunOptions
	mgr.cmdFn = func(spec RunnerSpec, binPath, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		sawLaunchOpts = opts
		cmd := exec.Command(exe, "-test.run=TestHelperProcess", "--", prompt)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GHOST_REAPER_TEST_HELPER=decision_turn1")
		configureCmd(cmd)
		return cmd
	}
	mgr.resumeCmdFn = func(spec RunnerSpec, binPath, sessionID, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		sawResumeOpts = opts
		cmd := exec.Command(exe, "-test.run=TestHelperProcess", "--", sessionID, prompt)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GHOST_REAPER_TEST_HELPER=decision_turn2")
		configureCmd(cmd)
		return cmd
	}

	var recs []TokenUsageRecord
	mgr.SetTokenUsageCallback(func(rec TokenUsageRecord) {
		recs = append(recs, rec)
	})

	run, err := mgr.StartRun(StartRequest{
		RunnerID: "agy",
		Prompt:   "Check encoded thinking",
		Model:    "gemini-4-neon-high",
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	if sawLaunchOpts.ThinkingLevel != "" {
		t.Fatalf("expected empty CLI ThinkingLevel flag for encoded model, got %q", sawLaunchOpts.ThinkingLevel)
	}
	if run.ThinkingLevel != "high" {
		t.Fatalf("expected inferred ThinkingLevel 'high' in RunSummary, got %q", run.ThinkingLevel)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if r, ok := mgr.GetRun(run.ID); ok && r.Status == "completed" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if len(recs) != 1 || recs[0].ThinkingLevel != "high" || recs[0].Model != "gemini-4-neon-high" {
		t.Fatalf("expected inferred ThinkingLevel in TokenUsageRecord, got %+v", recs)
	}

	if _, err := mgr.ReplyRun(run.ID, ReplyRequest{Message: "Yes"}); err != nil {
		t.Fatalf("ReplyRun: %v", err)
	}
	if sawResumeOpts.ThinkingLevel != "" {
		t.Fatalf("expected empty CLI ThinkingLevel flag on ReplyRun for encoded model, got %q", sawResumeOpts.ThinkingLevel)
	}
}

func TestManagerRalphLoopCircuitBreaker(t *testing.T) {
	mgr := newTestManager(t, "stream")
	mgr.ralphRestartDelay = 10 * time.Millisecond

	run, err := mgr.StartRun(StartRequest{
		RunnerID:      "agy",
		Prompt:        "Patrol {{character}}",
		CharacterName: "Pilot01",
		RalphLoop:     true,
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	if !run.RalphLoop || !run.RalphLoopActive {
		t.Fatalf("expected RalphLoop and RalphLoopActive true initially, got %+v", run)
	}

	deadline := time.Now().Add(8 * time.Second)
	var cur *RunSummary
	for time.Now().Before(deadline) {
		if r, ok := mgr.GetRun(run.ID); ok && r.Status == "completed" {
			cur = r
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if cur == nil {
		t.Fatalf("ralph loop run did not terminate in time")
	}
	if cur.RalphLoopActive {
		t.Fatalf("expected RalphLoopActive false after circuit breaker, got %+v", cur)
	}
	if cur.RalphRestarts != 2 || cur.TurnCount != 3 {
		t.Fatalf("expected 2 restarts and 3 turns before 3rd-stop breaker, got restarts=%d turns=%d", cur.RalphRestarts, cur.TurnCount)
	}
	if !strings.Contains(cur.RalphStopReason, "3 times within 5 minutes") {
		t.Fatalf("unexpected RalphStopReason: %q", cur.RalphStopReason)
	}

	logBytes, err := os.ReadFile(cur.LogPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	logStr := string(logBytes)
	if !strings.Contains(logStr, `"event":"ralph_restart"`) || !strings.Contains(logStr, `"event":"ralph_terminated"`) {
		t.Fatalf("expected ralph_restart and ralph_terminated meta entries in log:\n%s", logStr)
	}
}

func TestManagerRalphLoopSlidingWindowAndManualStop(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	mgr := NewManager(t.TempDir(), filepath.Join(t.TempDir(), "run-logs"), nil)
	mgr.ralphRestartDelay = 10 * time.Millisecond
	mgr.resolveFn = func(spec RunnerSpec) (string, string, bool) {
		if spec.ID == "agy" {
			return exe, "test-1.0", true
		}
		return "", "", false
	}

	baseTime := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	stopCount := 0
	mgr.nowFn = func() time.Time {
		// Each stop is 3 minutes apart: at stop 3 (t+6m), stop 1 (t+0m) aged out of the 5m window!
		ts := baseTime.Add(time.Duration(stopCount) * 3 * time.Minute)
		stopCount++
		return ts
	}

	launches := 0
	fourthLaunched := make(chan struct{})
	mgr.cmdFn = func(spec RunnerSpec, binPath, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		launches++
		helperMode := "stream"
		if launches >= 4 {
			helperMode = "sleep"
			close(fourthLaunched)
		}
		cmd := exec.Command(exe, "-test.run=TestHelperProcess", "--", prompt)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GHOST_REAPER_TEST_HELPER="+helperMode)
		configureCmd(cmd)
		return cmd
	}

	run, err := mgr.StartRun(StartRequest{
		RunnerID:  "agy",
		Prompt:    "Long patrol",
		RalphLoop: true,
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}

	select {
	case <-fourthLaunched:
	case <-time.After(8 * time.Second):
		t.Fatalf("expected sliding window to allow 4th launch (3 restarts)")
	}

	// Wait until TurnCount reaches 4 and run is active, then stop manually.
	readyDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(readyDeadline) {
		if r, ok := mgr.GetRun(run.ID); ok && r.Status == "running" && r.TurnCount >= 4 && r.RalphRestarts >= 3 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	stopped, err := mgr.StopRun(run.ID)
	if err != nil {
		t.Fatalf("StopRun: %v", err)
	}
	_ = stopped

	deadline := time.Now().Add(5 * time.Second)
	var cur *RunSummary
	for time.Now().Before(deadline) {
		if r, ok := mgr.GetRun(run.ID); ok && r.Status == "stopped" {
			cur = r
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if cur == nil {
		t.Fatalf("expected manual stop to finish run as stopped")
	}
	if cur.RalphLoopActive || cur.RalphRestarts != 3 {
		t.Fatalf("expected RalphLoopActive=false and 3 restarts before manual stop, got active=%v restarts=%d", cur.RalphLoopActive, cur.RalphRestarts)
	}
}

func TestManagerAgyDedupAndIdleStderr(t *testing.T) {
	mgr := newTestManager(t, "agy_dedup_and_idle")
	run, err := mgr.StartRun(StartRequest{
		RunnerID: "agy",
		Prompt:   "Say hello",
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}

	history, ch, done, _, err := mgr.Subscribe(run.ID, 0)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	collected := append([]StreamEvent{}, history...)
	if !done && ch != nil {
		timeout := time.After(5 * time.Second)
	loop:
		for {
			select {
			case ev, ok := <-ch:
				if !ok {
					break loop
				}
				collected = append(collected, ev)
			case <-timeout:
				t.Fatalf("timed out waiting for stream completion")
			}
		}
	}

	var gotText strings.Builder
	var idleStatusOK bool
	var stderrCount int
	var gotResult bool
	for _, ev := range collected {
		if ev.Kind == "text" {
			gotText.WriteString(ev.Text)
		}
		if ev.Kind == "stderr" {
			stderrCount++
		}
		if ev.Kind == "status" && strings.HasPrefix(ev.Text, "root agent idle;") && !ev.IsError {
			idleStatusOK = true
		}
		if ev.Kind == "result" {
			gotResult = true
		}
	}
	if gotText.String() != "Hello world" {
		t.Fatalf("expected deduplicated streamed text 'Hello world', got %q", gotText.String())
	}
	if !idleStatusOK || stderrCount != 0 {
		t.Fatalf("expected benign agy idle stderr as non-error status (idleStatusOK=%v stderrCount=%d)", idleStatusOK, stderrCount)
	}
	if !gotResult {
		t.Fatalf("expected result event to be emitted")
	}
}

func waitRunDone(t *testing.T, mgr *Manager, runID string, expectedTurn int) *RunSummary {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if r, ok := mgr.GetRun(runID); ok && r.Status != "running" && r.TurnCount >= expectedTurn {
			return r
		}
		time.Sleep(20 * time.Millisecond)
	}
	cur, _ := mgr.GetRun(runID)
	t.Fatalf("timed out waiting for run %s (turn %d) to finish; last=%+v", runID, expectedTurn, cur)
	return nil
}

func TestReplyRunConcurrentReplySingleWriter(t *testing.T) {
	mgr := newTestManager(t, "decision_turn1")
	var resumes atomic.Int32
	exe, _ := os.Executable()
	mgr.resumeCmdFn = func(spec RunnerSpec, binPath, sessionID, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		resumes.Add(1)
		cmd := exec.Command(exe, "-test.run=TestHelperProcess", "--", sessionID, prompt)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GHOST_REAPER_TEST_HELPER=decision_turn2")
		configureCmd(cmd)
		return cmd
	}

	run, err := mgr.StartRun(StartRequest{
		RunnerID:      "agy",
		Prompt:        "Turn 1",
		CharacterName: "Pilot01",
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	waitRunDone(t, mgr, run.ID, 1)

	entered := make(chan struct{})
	release := make(chan struct{})
	var mcpCalls atomic.Int32
	mgr.SetMCPServersProvider(func() ([]MCPServerConfig, error) {
		if mcpCalls.Add(1) == 1 {
			close(entered)
			<-release
		}
		return nil, nil
	})

	var (
		wg   sync.WaitGroup
		errs [2]error
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, errs[0] = mgr.ReplyRun(run.ID, ReplyRequest{Message: "reply A"})
	}()
	<-entered
	go func() {
		defer wg.Done()
		_, errs[1] = mgr.ReplyRun(run.ID, ReplyRequest{Message: "reply B"})
	}()
	time.Sleep(40 * time.Millisecond)
	close(release)
	wg.Wait()

	waitRunDone(t, mgr, run.ID, 2)
	if resumes.Load() != 1 {
		t.Fatalf("expected exactly 1 child resume started, got %d (errs=%v)", resumes.Load(), errs)
	}
	if !((errs[0] == nil && errors.Is(errs[1], ErrRunStillActive)) || (errs[1] == nil && errors.Is(errs[0], ErrRunStillActive))) {
		t.Fatalf("expected one nil and one ErrRunStillActive, got errs=%v", errs)
	}
}

func TestReplyRunConcurrentWithStartRunSingleWriter(t *testing.T) {
	mgr := newTestManager(t, "decision_turn1")
	var starts atomic.Int32
	var resumes atomic.Int32
	exe, _ := os.Executable()
	origCmdFn := mgr.cmdFn
	mgr.cmdFn = func(spec RunnerSpec, binPath, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		starts.Add(1)
		return origCmdFn(spec, binPath, prompt, opts, cwd)
	}
	mgr.resumeCmdFn = func(spec RunnerSpec, binPath, sessionID, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		resumes.Add(1)
		cmd := exec.Command(exe, "-test.run=TestHelperProcess", "--", sessionID, prompt)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GHOST_REAPER_TEST_HELPER=decision_turn2")
		configureCmd(cmd)
		return cmd
	}

	run, err := mgr.StartRun(StartRequest{
		RunnerID:      "agy",
		Prompt:        "Turn 1",
		CharacterName: "Pilot01",
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	waitRunDone(t, mgr, run.ID, 1)
	starts.Store(0)

	entered := make(chan struct{})
	release := make(chan struct{})
	var mcpCalls atomic.Int32
	mgr.SetMCPServersProvider(func() ([]MCPServerConfig, error) {
		if mcpCalls.Add(1) == 1 {
			close(entered)
			<-release
		}
		return nil, nil
	})

	var (
		wg       sync.WaitGroup
		replyErr error
		startErr error
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, replyErr = mgr.ReplyRun(run.ID, ReplyRequest{Message: "continue"})
	}()
	<-entered
	go func() {
		defer wg.Done()
		_, startErr = mgr.StartRun(StartRequest{
			RunnerID:      "agy",
			Prompt:        "Competing run",
			CharacterName: "pilot01", // case-insensitive match
		})
	}()
	time.Sleep(40 * time.Millisecond)
	close(release)
	wg.Wait()

	waitRunDone(t, mgr, run.ID, 2)
	if replyErr != nil {
		t.Fatalf("expected ReplyRun to win reservation, got %v", replyErr)
	}
	if !errors.Is(startErr, ErrCharacterBusy) {
		t.Fatalf("expected competing StartRun to fail with ErrCharacterBusy, got %v", startErr)
	}
	if resumes.Load() != 1 || starts.Load() != 0 {
		t.Fatalf("expected 1 resume and 0 competing starts, got resumes=%d starts=%d", resumes.Load(), starts.Load())
	}
}

func TestReplyRunReleasesReservationOnFailure(t *testing.T) {
	mgr := newTestManager(t, "decision_turn1")
	run, err := mgr.StartRun(StartRequest{
		RunnerID:      "agy",
		Prompt:        "Turn 1",
		CharacterName: "Pilot01",
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	waitRunDone(t, mgr, run.ID, 1)

	var shouldFail atomic.Bool
	shouldFail.Store(true)
	mgr.SetMCPServersProvider(func() ([]MCPServerConfig, error) {
		if shouldFail.Load() {
			return nil, errors.New("boom")
		}
		return nil, nil
	})

	if _, err := mgr.ReplyRun(run.ID, ReplyRequest{Message: "first try"}); err == nil {
		t.Fatalf("expected ReplyRun failure when MCP provider errors")
	}

	shouldFail.Store(false)
	if _, err := mgr.ReplyRun(run.ID, ReplyRequest{Message: "retry"}); err != nil {
		t.Fatalf("expected ReplyRun retry to succeed after reservation rollback, got %v", err)
	}
	waitRunDone(t, mgr, run.ID, 2)

	// New StartRun for same character must also succeed once reply completes
	run2, err := mgr.StartRun(StartRequest{
		RunnerID:      "agy",
		Prompt:        "Fresh run",
		CharacterName: "Pilot01",
	})
	if err != nil {
		t.Fatalf("expected StartRun after finished reply to succeed, got %v", err)
	}
	waitRunDone(t, mgr, run2.ID, 1)
}

func TestManagerCurrentActivityTracking(t *testing.T) {
	var eventsMu sync.Mutex
	var events []map[string]any
	mgr := NewManager(t.TempDir(), filepath.Join(t.TempDir(), "run-logs"), func(evt map[string]any) {
		eventsMu.Lock()
		events = append(events, evt)
		eventsMu.Unlock()
	})
	rs := &runState{
		summary: RunSummary{
			ID:     "run-activity-1",
			Status: "running",
		},
	}

	// 1. Fallback MCP activity before explicit update_focus
	mgr.recordEventEffects(rs, StreamEvent{
		At:       "2026-12-12T19:00:00Z",
		Kind:     "tool_start",
		ToolName: "call_mcp_tool",
		ToolArgs: map[string]any{"ServerName": "eve-frontier", "ToolName": "start_mining"},
	})
	rs.mu.Lock()
	got := rs.summary.CurrentActivity
	rs.mu.Unlock()
	if got != "Mining asteroid" {
		t.Fatalf("expected fallback MCP activity 'Mining asteroid', got %q", got)
	}

	// 2. Explicit update_focus overrides and locks out later MCP fallback overwrites
	mgr.recordEventEffects(rs, StreamEvent{
		At:       "2026-12-12T19:00:05Z",
		Kind:     "tool_start",
		ToolName: "update_focus",
		Summary:  "Mining for Bitumen to build a Doblidoo",
	})
	mgr.recordEventEffects(rs, StreamEvent{
		At:       "2026-12-12T19:00:06Z",
		Kind:     "tool_start",
		ToolName: "call_mcp_tool",
		ToolArgs: map[string]any{"ServerName": "eve-frontier", "ToolName": "directional_scan"},
	})
	rs.mu.Lock()
	got = rs.summary.CurrentActivity
	rs.mu.Unlock()
	if got != "Mining for Bitumen to build a Doblidoo" {
		t.Fatalf("expected explicit focus to be preserved across MCP calls, got %q", got)
	}

	// 3. update_steps extracts active step title (and ignores bare "2/2 done")
	mgr.recordEventEffects(rs, StreamEvent{
		At:       "2026-12-12T19:00:10Z",
		Kind:     "tool_start",
		ToolName: "update_steps",
		Summary:  "Refining Bitumen cargo (1/2 done)",
	})
	rs.mu.Lock()
	got = rs.summary.CurrentActivity
	rs.mu.Unlock()
	if got != "Refining Bitumen cargo" {
		t.Fatalf("expected update_steps title 'Refining Bitumen cargo', got %q", got)
	}

	mgr.recordEventEffects(rs, StreamEvent{
		At:       "2026-12-12T19:00:12Z",
		Kind:     "tool_start",
		ToolName: "update_steps",
		Summary:  "2/2 done",
	})
	rs.mu.Lock()
	got = rs.summary.CurrentActivity
	rs.mu.Unlock()
	if got != "Refining Bitumen cargo" {
		t.Fatalf("expected bare '2/2 done' not to overwrite activity, got %q", got)
	}

	eventsMu.Lock()
	notifyCount := len(events)
	eventsMu.Unlock()
	if notifyCount < 3 {
		t.Fatalf("expected at least 3 run_update SSE notifications for activity changes, got %d", notifyCount)
	}

	// 4. Full subprocess run clears CurrentActivity on completion
	runMgr := newTestManager(t, "agy_dedup_and_idle")
	run, err := runMgr.StartRun(StartRequest{
		RunnerID: "agy",
		Prompt:   "Check status",
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	done := waitRunDone(t, runMgr, run.ID, 1)
	if done.CurrentActivity != "" {
		t.Fatalf("expected CurrentActivity cleared on completion, got %q", done.CurrentActivity)
	}
}

func TestManagerExtraEnvPropagationAndPrecedence(t *testing.T) {
	mgr := newTestManager(t, "decision_turn1")
	mgr.SetExtraEnv([]string{
		"EVE_FRONTIER_SERVER=liminality",
		`GHOSTPROTOCOL_CLI=C:\CCP\EVE Frontier\liminality\bin64\ghostprotocol.exe`,
		`ARMYOFONE_CLI=C:\CCP\EVE Frontier\liminality\bin64\ghostprotocol.exe`,
		"INVALID_NO_EQUALS",
		"  ",
	})

	var startExtraEnv, replyExtraEnv []string
	baseCmdFn := mgr.cmdFn
	mgr.cmdFn = func(spec RunnerSpec, binPath, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		startExtraEnv = append([]string(nil), opts.ExtraEnv...)
		return baseCmdFn(spec, binPath, prompt, opts, cwd)
	}
	mgr.resumeCmdFn = func(spec RunnerSpec, binPath, sessionID, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		replyExtraEnv = append([]string(nil), opts.ExtraEnv...)
		return baseCmdFn(spec, binPath, prompt, opts, cwd)
	}

	run, err := mgr.StartRun(StartRequest{
		RunnerID: "agy",
		Prompt:   "Test env propagation",
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	_ = waitRunDone(t, mgr, run.ID, 1)

	if len(startExtraEnv) != 3 {
		t.Fatalf("expected 3 cleaned ExtraEnv entries on StartRun, got %v", startExtraEnv)
	}
	if startExtraEnv[0] != "EVE_FRONTIER_SERVER=liminality" {
		t.Fatalf("unexpected startExtraEnv[0]: %q", startExtraEnv[0])
	}

	if _, err := mgr.ReplyRun(run.ID, ReplyRequest{Message: "Yes"}); err != nil {
		t.Fatalf("ReplyRun: %v", err)
	}
	_ = waitRunDone(t, mgr, run.ID, 2)

	if len(replyExtraEnv) != 3 || replyExtraEnv[1] != `GHOSTPROTOCOL_CLI=C:\CCP\EVE Frontier\liminality\bin64\ghostprotocol.exe` {
		t.Fatalf("expected ExtraEnv propagated to ReplyRun, got %v", replyExtraEnv)
	}

	// Verify applyCmdEnv precedence: os.Environ() < ExtraEnv < BuildEnv < MCPEnv
	cmd := exec.Command("echo")
	spec := RunnerSpec{
		BuildEnv: func(RunOptions) []string {
			return []string{"TEST_OVERRIDE=from_build", "MCP_WINS=from_build"}
		},
	}
	applyCmdEnv(cmd, spec, RunOptions{
		ExtraEnv: []string{"TEST_OVERRIDE=from_extra", "EXTRA_ONLY=liminality"},
		MCPEnv:   []string{"MCP_WINS=from_mcp"},
	})
	envMap := map[string]string{}
	for _, kv := range cmd.Env {
		if idx := strings.IndexByte(kv, '='); idx >= 0 {
			envMap[kv[:idx]] = kv[idx+1:]
		}
	}
	if envMap["EXTRA_ONLY"] != "liminality" {
		t.Fatalf("expected EXTRA_ONLY=liminality, got %q", envMap["EXTRA_ONLY"])
	}
	if envMap["TEST_OVERRIDE"] != "from_build" {
		t.Fatalf("expected BuildEnv to override ExtraEnv, got %q", envMap["TEST_OVERRIDE"])
	}
	if envMap["MCP_WINS"] != "from_mcp" {
		t.Fatalf("expected MCPEnv to override BuildEnv, got %q", envMap["MCP_WINS"])
	}
}

func TestManagerRejectsUnexpandedCharacterPlaceholder(t *testing.T) {
	mgr := newTestManager(t, "stream")
	_, err := mgr.StartRun(StartRequest{
		RunnerID: "agy",
		Prompt:   "Operate as {{character}}",
	})
	if !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("expected ErrInvalidRequest for unexpanded {{character}}, got %v", err)
	}
}

func TestManagerAgyHeadlessPermissionDeniedFails(t *testing.T) {
	mgr := newTestManager(t, "agy_perm_denied")
	mgr.ralphRestartDelay = 10 * time.Millisecond

	run, err := mgr.StartRun(StartRequest{
		RunnerID:  "agy",
		Prompt:    "Check status",
		RalphLoop: true,
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	var cur *RunSummary
	for time.Now().Before(deadline) {
		if r, ok := mgr.GetRun(run.ID); ok && r.Status != "running" {
			cur = r
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if cur == nil {
		t.Fatalf("run did not finish in time")
	}
	if cur.Status != "failed" {
		t.Fatalf("expected status=failed on headless permission denial, got %q (err=%q)", cur.Status, cur.Error)
	}
	if !strings.Contains(cur.Error, "headless mode cannot prompt for") {
		t.Fatalf("expected permission denial detail in Error, got %q", cur.Error)
	}
	if cur.RalphRestarts != 0 || cur.RalphLoopActive {
		t.Fatalf("expected no ralph restart on permission denial, got restarts=%d active=%v", cur.RalphRestarts, cur.RalphLoopActive)
	}
}

func TestManagerRalphNoRestartOnInterrupted(t *testing.T) {
	mgr := newTestManager(t, "agy_interrupted")
	mgr.ralphRestartDelay = 10 * time.Millisecond

	run, err := mgr.StartRun(StartRequest{
		RunnerID:  "agy",
		Prompt:    "Check status",
		RalphLoop: true,
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	var cur *RunSummary
	for time.Now().Before(deadline) {
		if r, ok := mgr.GetRun(run.ID); ok && r.Status != "running" {
			cur = r
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if cur == nil {
		t.Fatalf("run did not finish in time")
	}
	if cur.Status != "stopped" {
		t.Fatalf("expected status=stopped on interrupted stderr, got %q", cur.Status)
	}
	if cur.RalphRestarts != 0 || cur.RalphLoopActive {
		t.Fatalf("expected no ralph restart on interrupt, got restarts=%d active=%v", cur.RalphRestarts, cur.RalphLoopActive)
	}

	logBytes, err := os.ReadFile(cur.LogPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	if strings.Contains(string(logBytes), `"event":"ralph_restart"`) {
		t.Fatalf("expected no ralph_restart entry in log:\n%s", string(logBytes))
	}
}

func TestManagerPiLogSkipsMessageUpdateDeltas(t *testing.T) {
	mgr := newTestManager(t, "pi_deltas")
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	mgr.resolveFn = func(spec RunnerSpec) (string, string, bool) {
		if spec.ID == "pi" {
			return exe, "test-1.0", true
		}
		return "", "", false
	}

	run, err := mgr.StartRun(StartRequest{
		RunnerID: "pi",
		Prompt:   "Say hello",
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}

	history, ch, done, _, err := mgr.Subscribe(run.ID, 0)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	collected := append([]StreamEvent{}, history...)
	if !done && ch != nil {
		timeout := time.After(5 * time.Second)
	loop:
		for {
			select {
			case ev, ok := <-ch:
				if !ok {
					break loop
				}
				collected = append(collected, ev)
			case <-timeout:
				t.Fatalf("timed out waiting for pi run")
			}
		}
	}

	var deltaText strings.Builder
	for _, ev := range collected {
		if ev.Kind == "text" && ev.Delta {
			deltaText.WriteString(ev.Text)
		}
	}
	if deltaText.String() != "Hello world" {
		t.Fatalf("expected streamed deltas 'Hello world' to subscribers, got %q", deltaText.String())
	}

	cur, ok := mgr.GetRun(run.ID)
	if !ok {
		t.Fatalf("GetRun failed")
	}
	logBytes, err := os.ReadFile(cur.LogPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	logStr := string(logBytes)
	if strings.Contains(logStr, `"type":"message_update"`) {
		t.Fatalf("expected message_update deltas omitted from disk log:\n%s", logStr)
	}
	if !strings.Contains(logStr, `"type":"session"`) || !strings.Contains(logStr, `"type":"message_end"`) {
		t.Fatalf("expected session and message_end retained in disk log:\n%s", logStr)
	}
}

func TestLoopHealthAndRalphRestartClassification(t *testing.T) {
	cases := []struct {
		status   string
		exitCode int
		text     string
		want     string
	}{
		{"failed", 1, "boom", "failed (exit 1)"},
		{"completed", 0, "Please advise whether to manually pilot out.", "operator question"},
		{"completed", 0, "Moving at 59.6 m/s away from scrambler. Waiting 110s to clear.", "prose-only wait (no tool call)"},
		{"completed", 0, "Done with objective.", "completed (exit 0)"},
	}
	for _, tc := range cases {
		if got := classifyRalphRestartReason(tc.status, tc.exitCode, tc.text); got != tc.want {
			t.Fatalf("classifyRalphRestartReason(%q, %d, %q) = %q, want %q", tc.status, tc.exitCode, tc.text, got, tc.want)
		}
	}

	mgr := NewManager(t.TempDir(), "", nil)
	rs := &runState{summary: RunSummary{ID: "run-lh-1"}}
	mgr.recordEventEffects(rs, StreamEvent{Kind: "text", Text: "Waiting 300 s to confirm arrival."})
	mgr.recordEventEffects(rs, StreamEvent{Kind: "tool_end", ToolName: "schedule", DurationSec: 300.5})
	mgr.recordEventEffects(rs, StreamEvent{Kind: "tool_end", ToolName: "call_mcp_tool", DurationSec: 1.1, IsError: true})
	mgr.recordEventEffects(rs, StreamEvent{Kind: "tool_end", ToolName: "call_mcp_tool", DurationSec: 0.9})

	if rs.summary.ToolCalls != 3 || rs.summary.ToolErrors != 1 {
		t.Fatalf("expected 3 tool calls and 1 error, got calls=%d err=%d", rs.summary.ToolCalls, rs.summary.ToolErrors)
	}
	if rs.summary.WaitSeconds < 300.4 || rs.summary.WaitSeconds > 300.6 {
		t.Fatalf("expected WaitSeconds ~300.5, got %v", rs.summary.WaitSeconds)
	}
	if got := classifyRalphRestartReason("completed", 0, rs.lastTurnText); got != "prose-only wait (no tool call)" {
		t.Fatalf("unexpected classification for buffered turn text: %q", got)
	}
}

func TestSteerCharacterInterruptsRunsReflexAndResumesPreservingRalph(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	logDir := filepath.Join(t.TempDir(), "run-logs")
	mgr := NewManager(t.TempDir(), logDir, nil)
	mgr.ralphRestartDelay = 0
	mgr.resolveFn = func(spec RunnerSpec) (string, string, bool) {
		if spec.ID == "agy" {
			return exe, "test-1.0", true
		}
		return "", "", false
	}
	var seenPrompts []string
	var pmu sync.Mutex
	mgr.cmdFn = func(spec RunnerSpec, binPath, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		pmu.Lock()
		seenPrompts = append(seenPrompts, prompt)
		pmu.Unlock()
		cmd := exec.Command(exe, "-test.run=TestHelperProcess", "--", prompt)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GHOST_REAPER_TEST_HELPER=agy_steer_wait")
		configureCmd(cmd)
		return cmd
	}

	run, err := mgr.StartRun(StartRequest{
		RunnerID:        "agy",
		Prompt:          "Mine Bitumen with {{character}}",
		CharacterName:   "Pilot01",
		SkipPermissions: true,
		RalphLoop:       true,
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}

	t.Cleanup(func() { _, _ = mgr.StopRun(run.ID) })
	history, ch, done, _, err := mgr.Subscribe(run.ID, 0)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if done || ch == nil {
		t.Fatalf("expected active subscription on sleeping run")
	}
	defer mgr.Unsubscribe(run.ID, ch)

	var events []StreamEvent
	waitForTurnStart := func(turn int) {
		t.Helper()
		timeout := time.After(5 * time.Second)
		for {
			var ev StreamEvent
			if len(history) > 0 {
				ev, history = history[0], history[1:]
			} else {
				select {
				case next, ok := <-ch:
					if !ok {
						t.Fatalf("stream closed before turn %d initialized", turn)
					}
					ev = next
				case <-timeout:
					t.Fatalf("timed out waiting for turn %d to initialize", turn)
				}
			}
			events = append(events, ev)
			if ev.Kind == "status" && ev.Model == "steer-test" {
				return
			}
		}
	}
	waitForTurnStart(1)

	var reflexRan atomic.Bool
	steeredSum, err := mgr.SteerCharacter(SteerRequest{
		CharacterName: "Pilot01",
		HighestTier:   "red",
		Summary:       "RED: combat(red)",
		Prompt:        "Handle combat via combat skill.",
		RunReflex: func(ctx context.Context) (string, error) {
			reflexRan.Store(true)
			return "defend.py destroyed 1 Mycena", nil
		},
	})
	if err != nil {
		t.Fatalf("SteerCharacter: %v", err)
	}
	if !reflexRan.Load() {
		t.Fatal("expected RunReflex to execute during steer pause")
	}
	if !steeredSum.RalphLoopActive {
		t.Fatal("expected RalphLoopActive to remain true across steer interrupt")
	}

	// Stop while the resumed turn is still alive. A completed turn would
	// legitimately trigger an ordinary Ralph restart before StopRun can act.
	waitForTurnStart(2)
	if _, err := mgr.StopRun(run.ID); err != nil {
		t.Fatalf("StopRun: %v", err)
	}
	finalRun := waitRunDone(t, mgr, run.ID, 2)

	sawAlertSteer := false
	sawReflex := false
	for _, ev := range events {
		if ev.Kind == "alert_steer" {
			sawAlertSteer = true
			if strings.Contains(ev.Text, "defend.py destroyed 1 Mycena") {
				sawReflex = true
			}
		}
	}
	if !sawAlertSteer || !sawReflex {
		t.Fatalf("expected alert_steer + reflex events in stream, got %+v", events)
	}

	if finalRun.TurnCount != 2 {
		t.Fatalf("expected exactly 2 turns, got %d", finalRun.TurnCount)
	}
	if finalRun.RalphRestarts != 0 {
		t.Fatalf("expected steer interrupt NOT to increment RalphRestarts, got %d", finalRun.RalphRestarts)
	}

	pmu.Lock()
	defer pmu.Unlock()
	if len(seenPrompts) < 2 || !strings.Contains(seenPrompts[1], "defend.py destroyed 1 Mycena") {
		t.Fatalf("expected resumed turn 2 prompt to carry reflex output, got %+v", seenPrompts)
	}
}

func TestAgyNativeResumeSteerTokenDeduplication(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	logDir := filepath.Join(t.TempDir(), "run-logs")
	mgr := NewManager(t.TempDir(), logDir, nil)
	mgr.ralphRestartDelay = 0
	mgr.resolveFn = func(spec RunnerSpec) (string, string, bool) {
		if spec.ID == "agy" {
			return exe, "test-1.0", true
		}
		return "", "", false
	}
	mgr.cmdFn = func(spec RunnerSpec, binPath, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		cmd := exec.Command(exe, "-test.run=TestHelperProcess", "--", prompt)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GHOST_REAPER_TEST_HELPER=agy_steer_tokens_t1")
		configureCmd(cmd)
		return cmd
	}
	mgr.resumeCmdFn = func(spec RunnerSpec, binPath, sessionID, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		cmd := exec.Command(exe, "-test.run=TestHelperProcess", "--", prompt)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GHOST_REAPER_TEST_HELPER=agy_steer_tokens_t2")
		configureCmd(cmd)
		return cmd
	}

	var mu sync.Mutex
	var recs []TokenUsageRecord
	mgr.SetTokenUsageCallback(func(rec TokenUsageRecord) {
		mu.Lock()
		recs = append(recs, rec)
		mu.Unlock()
	})

	run, err := mgr.StartRun(StartRequest{
		RunnerID:        "agy",
		Prompt:          "Mine {{character}}",
		CharacterName:   "Pilot01",
		SkipPermissions: true,
		RalphLoop:       false,
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	t.Cleanup(func() { _, _ = mgr.StopRun(run.ID) })

	// Wait until turn 1 step usage is recorded before steering.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cur, ok := mgr.GetRun(run.ID); ok && cur.TokensIn == 1000 && cur.SessionID == "conv-steer-tok-1" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cur, ok := mgr.GetRun(run.ID)
	if !ok || cur.TokensIn != 1000 {
		t.Fatalf("expected turn 1 TokensIn=1000 before steer, got %+v", cur)
	}

	if _, err := mgr.SteerCharacter(SteerRequest{
		CharacterName: "Pilot01",
		HighestTier:   "yellow",
		Summary:       "YELLOW: heat(yellow)",
		Prompt:        "Move to shade",
	}); err != nil {
		t.Fatalf("SteerCharacter: %v", err)
	}

	finalRun := waitRunDone(t, mgr, run.ID, 1)
	if finalRun.TokensIn != 1400 || finalRun.TokensOut != 160 || finalRun.TokensCached != 7000 || finalRun.TokensThinking != 70 {
		t.Fatalf("expected deduplicated cumulative tokens 1400/160/7000/70, got %d/%d/%d/%d",
			finalRun.TokensIn, finalRun.TokensOut, finalRun.TokensCached, finalRun.TokensThinking)
	}
	mu.Lock()
	defer mu.Unlock()
	var sumIn, sumOut, sumCached, sumThink int64
	for _, r := range recs {
		sumIn += r.TokensIn
		sumOut += r.TokensOut
		sumCached += r.TokensCached
		sumThink += r.TokensThinking
	}
	if sumIn != 1400 || sumOut != 160 || sumCached != 7000 || sumThink != 70 {
		t.Fatalf("expected TokenUsageCallback deltas to sum to 1400/160/7000/70, got %d/%d/%d/%d", sumIn, sumOut, sumCached, sumThink)
	}
}

func TestManagerRalphLoopStopsWhenClientDisconnected(t *testing.T) {
	mgr := newTestManager(t, "stream")
	mgr.ralphRestartDelay = 10 * time.Millisecond
	mgr.SetClientConnectedCheck(func(charName string) bool {
		return !strings.EqualFold(charName, "Pilot01")
	})

	run, err := mgr.StartRun(StartRequest{
		RunnerID:      "agy",
		Prompt:        "Patrol {{character}}",
		CharacterName: "Pilot01",
		RalphLoop:     true,
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}

	finalRun := waitRunDone(t, mgr, run.ID, 1)
	if finalRun.RalphRestarts != 0 {
		t.Fatalf("expected 0 RalphRestarts when client disconnected, got %d", finalRun.RalphRestarts)
	}
	if finalRun.RalphLoopActive {
		t.Fatalf("expected RalphLoopActive false when client disconnected, got %+v", finalRun)
	}
	if !strings.Contains(strings.ToLower(finalRun.RalphStopReason), "disconnected") {
		t.Fatalf("expected RalphStopReason to mention disconnected, got %q", finalRun.RalphStopReason)
	}
}

func TestResolveWorkingDir(t *testing.T) {
	parent := t.TempDir()
	rootDir := filepath.Join(parent, "ws")
	nestedDir := filepath.Join(rootDir, "sub", "nested")
	outsideDir := filepath.Join(parent, "outside")
	siblingDir := rootDir + "-sibling"
	filePath := filepath.Join(rootDir, "file.txt")

	for _, dir := range []string{nestedDir, outsideDir, siblingDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", dir, err)
		}
	}
	if err := os.WriteFile(filePath, []byte("hello"), 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", filePath, err)
	}

	validCases := []struct {
		name string
		req  string
		want string
	}{
		{name: "empty defaults to root", req: "", want: rootDir},
		{name: "exact root accepted", req: rootDir, want: rootDir},
		{name: "dot accepted", req: ".", want: rootDir},
		{name: "relative subdir accepted", req: filepath.Join("sub", "nested"), want: nestedDir},
		{name: "absolute subdir accepted", req: nestedDir, want: nestedDir},
	}
	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveWorkingDir(rootDir, tc.req)
			if err != nil {
				t.Fatalf("resolveWorkingDir(%q) unexpected error: %v", tc.req, err)
			}
			if got != tc.want {
				t.Fatalf("resolveWorkingDir(%q) = %q, want %q", tc.req, got, tc.want)
			}
		})
	}

	invalidCases := []struct {
		name string
		req  string
	}{
		{name: "relative parent traversal", req: "../outside"},
		{name: "nested traversal escape", req: "sub/../../outside"},
		{name: "absolute outside dir", req: outsideDir},
		{name: "sibling prefix dir", req: siblingDir},
		{name: "nonexistent subdir", req: "does-not-exist"},
		{name: "regular file not dir", req: "file.txt"},
		{name: "nul byte rejected", req: "sub\x00nested"},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveWorkingDir(rootDir, tc.req)
			if !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("resolveWorkingDir(%q) = (%q, %v), want ErrInvalidRequest", tc.req, got, err)
			}
		})
	}

	t.Run("symlink escape rejected", func(t *testing.T) {
		escapeLink := filepath.Join(rootDir, "escape")
		if err := os.Symlink(outsideDir, escapeLink); err != nil {
			t.Skipf("os.Symlink unavailable: %v", err)
		}
		for _, req := range []string{"escape", escapeLink} {
			got, err := resolveWorkingDir(rootDir, req)
			if !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("resolveWorkingDir(%q) = (%q, %v), want ErrInvalidRequest", req, got, err)
			}
		}
	})
}

func TestStartRunWorkingDirConfinement(t *testing.T) {
	mgr := newTestManager(t, "stream")
	outsideDir := t.TempDir()

	for _, badDir := range []string{"../outside", outsideDir} {
		if _, err := mgr.StartRun(StartRequest{
			RunnerID:      "agy",
			Prompt:        "Check workspace",
			CharacterName: "Pilot01",
			WorkingDir:    badDir,
		}); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("StartRun(WorkingDir=%q) err = %v, want ErrInvalidRequest", badDir, err)
		}
	}

	workDir := filepath.Join(mgr.DefaultCwd(), "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", workDir, err)
	}
	run, err := mgr.StartRun(StartRequest{
		RunnerID:      "agy",
		Prompt:        "Check workspace",
		CharacterName: "Pilot01",
		WorkingDir:    "work",
	})
	if err != nil {
		t.Fatalf("StartRun(WorkingDir=work) unexpected error: %v", err)
	}
	if run.WorkingDir != workDir {
		t.Fatalf("run.WorkingDir = %q, want %q", run.WorkingDir, workDir)
	}
	_ = waitRunDone(t, mgr, run.ID, 1)
}

func TestArsenalPromptPrefixStartAndNativeResume(t *testing.T) {
	mgr := newTestManager(t, "claude_turn1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mgr.resolveFn = func(spec RunnerSpec) (string, string, bool) {
		if spec.ID == "claude" {
			return exe, "test-1.0", true
		}
		return "", "", false
	}
	arsenalSrv, ok := BuildManagedArsenalMCPServer(
		"http://127.0.0.1:8787/mcp/reapers-arsenal",
		"proxy-secret-never-in-prompt",
		"https://arsenal-dev.reapers.win",
		"mcp:read mcp:write",
	)
	if !ok {
		t.Fatal("BuildManagedArsenalMCPServer failed")
	}
	mgr.SetCharacterMCPServersProvider(func(charName string) ([]MCPServerConfig, error) {
		return []MCPServerConfig{arsenalSrv}, nil
	})

	var startPrompt, resumePrompt string
	mgr.cmdFn = func(spec RunnerSpec, binPath, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		startPrompt = prompt
		cmd := exec.Command(exe, "-test.run=TestHelperProcess", "--", prompt)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GHOST_REAPER_TEST_HELPER=claude_turn1")
		configureCmd(cmd)
		return cmd
	}
	mgr.resumeCmdFn = func(spec RunnerSpec, binPath, sessionID, prompt string, opts RunOptions, cwd string) *exec.Cmd {
		resumePrompt = prompt
		cmd := exec.Command(exe, "-test.run=TestHelperProcess", "--", sessionID, prompt)
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "GHOST_REAPER_TEST_HELPER=decision_turn2")
		configureCmd(cmd)
		return cmd
	}

	const userPrompt = "Scout the neighboring system"
	run, err := mgr.StartRun(StartRequest{
		RunnerID:      "claude",
		Prompt:        userPrompt,
		CharacterName: "Pilot01",
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	if run.Prompt != userPrompt {
		t.Fatalf("summary.Prompt mutated: got %q, want %q", run.Prompt, userPrompt)
	}
	cur := waitRunDone(t, mgr, run.ID, 1)
	if cur.Prompt != userPrompt {
		t.Fatalf("completed summary.Prompt mutated: got %q, want %q", cur.Prompt, userPrompt)
	}
	if !strings.Contains(startPrompt, "## Reapers Arsenal MCP (`reapers-arsenal`)") || !strings.HasSuffix(startPrompt, userPrompt) {
		t.Fatalf("expected StartRun prompt to prepend Arsenal quick guide, got:\n%s", startPrompt)
	}
	if strings.Contains(startPrompt, "proxy-secret-never-in-prompt") {
		t.Fatalf("proxy secret leaked into StartRun prompt:\n%s", startPrompt)
	}

	// Native resume (decision_turn1 emitted conversation_id conv-reply-001) must NOT re-prepend the guide.
	if _, err := mgr.ReplyRun(run.ID, ReplyRequest{Message: "Proceed"}); err != nil {
		t.Fatalf("ReplyRun: %v", err)
	}
	_ = waitRunDone(t, mgr, run.ID, 2)
	if resumePrompt != "Proceed" {
		t.Fatalf("expected native ReplyRun resume prompt untouched, got:\n%s", resumePrompt)
	}
}
