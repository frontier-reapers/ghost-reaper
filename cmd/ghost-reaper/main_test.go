package main

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestValidateLoopbackHost(t *testing.T) {
	allowed := []string{
		"127.0.0.1",
		"127.0.0.2",
		"::1",
		"[::1]",
		"localhost",
		"LOCALHOST",
	}
	for _, host := range allowed {
		if err := validateLoopbackHost(host); err != nil {
			t.Errorf("expected loopback host %q to be allowed, got: %v", host, err)
		}
	}

	rejected := []string{
		"",
		"0.0.0.0",
		"::",
		"192.168.1.50",
		"10.0.0.1",
		"evil.example.com",
		"127.0.0.1.evil.com",
	}
	for _, host := range rejected {
		if err := validateLoopbackHost(host); err == nil {
			t.Errorf("expected non-loopback host %q to be rejected", host)
		}
	}
}

func TestDefaultEVEServer(t *testing.T) {
	t.Setenv("EVE_FRONTIER_SERVER", "")
	if got := defaultEVEServer(); got != "stillness" {
		t.Fatalf("expected default server stillness, got %q", got)
	}

	t.Setenv("EVE_FRONTIER_SERVER", "  LiMiNaLiTy ")
	if got := defaultEVEServer(); got != "liminality" {
		t.Fatalf("expected EVE_FRONTIER_SERVER liminality, got %q", got)
	}
}

func TestBuildRunnerEVEEnv(t *testing.T) {
	gotWithCLI := buildRunnerEVEEnv("liminality", `C:\CCP\EVE Frontier\liminality\bin64\ghostprotocol.exe`, "ghost-reaper", true)
	wantWithCLI := []string{
		"EVE_FRONTIER_SERVER=liminality",
		`GHOSTPROTOCOL_CLI=C:\CCP\EVE Frontier\liminality\bin64\ghostprotocol.exe`,
		`ARMYOFONE_CLI=C:\CCP\EVE Frontier\liminality\bin64\ghostprotocol.exe`,
		"GHOSTPROTOCOL_PROGRAM=ghost-reaper",
		"ARMYOFONE_PROGRAM=ghost-reaper",
	}
	if !reflect.DeepEqual(gotWithCLI, wantWithCLI) {
		t.Fatalf("buildRunnerEVEEnv(exportCLI=true) = %v, want %v", gotWithCLI, wantWithCLI)
	}

	gotNoExport := buildRunnerEVEEnv("stillness", `C:\CCP\EVE Frontier\stillness\bin64\ghostprotocol.exe`, "", false)
	wantNoExport := []string{
		"EVE_FRONTIER_SERVER=stillness",
	}
	if !reflect.DeepEqual(gotNoExport, wantNoExport) {
		t.Fatalf("buildRunnerEVEEnv(exportCLI=false) = %v, want %v", gotNoExport, wantNoExport)
	}
}

func TestRunShutdownStepLogsWaitingHeartbeatAndDone(t *testing.T) {
	var (
		mu   sync.Mutex
		logs []string
	)
	logf := func(format string, args ...any) {
		mu.Lock()
		logs = append(logs, fmt.Sprintf(format, args...))
		mu.Unlock()
	}

	runShutdownStep(logf, "telemetry collector to stop", 15*time.Millisecond, func() {
		time.Sleep(55 * time.Millisecond)
	})

	mu.Lock()
	snapshot := append([]string(nil), logs...)
	mu.Unlock()

	if len(snapshot) < 3 {
		t.Fatalf("expected Waiting, Still waiting heartbeat(s), and Done logs, got %v", snapshot)
	}
	if snapshot[0] != "Waiting for telemetry collector to stop..." {
		t.Fatalf("unexpected first log: %q", snapshot[0])
	}
	hasHeartbeat := false
	for _, entry := range snapshot[1 : len(snapshot)-1] {
		if strings.HasPrefix(entry, "Still waiting for telemetry collector to stop (") {
			hasHeartbeat = true
			break
		}
	}
	if !hasHeartbeat {
		t.Fatalf("expected at least one Still waiting heartbeat log, got %v", snapshot)
	}
	last := snapshot[len(snapshot)-1]
	if !strings.HasPrefix(last, "Done: telemetry collector to stop (") {
		t.Fatalf("unexpected final log: %q", last)
	}
}
