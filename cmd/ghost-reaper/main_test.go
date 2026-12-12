package main

import (
	"reflect"
	"testing"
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
