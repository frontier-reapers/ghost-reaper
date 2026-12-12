package collector

import (
	"path/filepath"
	"testing"
)

func TestResolveCLIEnvAndPrecedence(t *testing.T) {
	noEnv := func(string) string { return "" }
	noneExist := func(string) bool { return false }

	// Explicit env override takes precedence: GHOSTPROTOCOL_CLI > ARMYOFONE_CLI
	got := resolveCLIWith(
		"windows",
		func(k string) string {
			if k == "GHOSTPROTOCOL_CLI" {
				return `D:\custom\ghostprotocol.exe`
			}
			if k == "ARMYOFONE_CLI" {
				return `D:\custom\armyofone.exe`
			}
			return ""
		},
		noneExist,
		"stillness",
	)
	if got != `D:\custom\ghostprotocol.exe` {
		t.Fatalf("expected GHOSTPROTOCOL_CLI override, got %q", got)
	}

	gotLegacy := resolveCLIWith(
		"windows",
		func(k string) string {
			if k == "ARMYOFONE_CLI" {
				return `D:\custom\armyofone.exe`
			}
			return ""
		},
		noneExist,
		"liminality",
	)
	if gotLegacy != `D:\custom\armyofone.exe` {
		t.Fatalf("expected ARMYOFONE_CLI fallback override, got %q", gotLegacy)
	}

	// Prefer ghostprotocol.exe over armyofone.exe on the requested server
	wantStillnessGP := filepath.Join(`C:\CCP\EVE Frontier`, "stillness", "bin64", "ghostprotocol.exe")
	wantStillnessAOO := filepath.Join(`C:\CCP\EVE Frontier`, "stillness", "bin64", "armyofone.exe")
	gotStillness := resolveCLIWith(
		"windows",
		noEnv,
		func(p string) bool { return p == wantStillnessGP || p == wantStillnessAOO },
		"stillness",
	)
	if gotStillness != wantStillnessGP {
		t.Fatalf("expected %q, got %q", wantStillnessGP, gotStillness)
	}

	// Fall back to other server when requested server is absent
	wantLiminalityGP := filepath.Join(`C:\CCP\EVE Frontier`, "liminality", "bin64", "ghostprotocol.exe")
	gotFallback := resolveCLIWith(
		"windows",
		noEnv,
		func(p string) bool { return p == wantLiminalityGP },
		"stillness",
	)
	if gotFallback != wantLiminalityGP {
		t.Fatalf("expected fallback %q, got %q", wantLiminalityGP, gotFallback)
	}

	// Empty serverName defaults to stillness over liminality
	gotDefault := resolveCLIWith(
		"windows",
		noEnv,
		func(p string) bool { return p == wantStillnessGP || p == wantLiminalityGP },
		"",
	)
	if gotDefault != wantStillnessGP {
		t.Fatalf("expected default empty serverName to prefer %q, got %q", wantStillnessGP, gotDefault)
	}
}

func TestIsClientHung(t *testing.T) {
	if IsClientHung(1010.0, 1000.0) {
		t.Fatal("10s delta should not be flagged hung")
	}
	if !IsClientHung(1020.0, 1000.0) {
		t.Fatal("20s heartbeat-over-game_tick delta should be flagged hung")
	}
	if IsClientHung(nil, 1000.0) || IsClientHung(1020.0, 0.0) {
		t.Fatal("missing or zero timestamps should not flag hung")
	}
}
