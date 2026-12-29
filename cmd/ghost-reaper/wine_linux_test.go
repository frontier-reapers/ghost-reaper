//go:build linux

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/frontier-reapers/go-ghostprotocol"
)

func TestWineCommandUsesMatchingRuntime(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Proton's files", "files")
	bin := filepath.Join(root, "bin", "wine")
	server := filepath.Join(root, "bin", "wineserver")
	lib := filepath.Join(root, "lib", "x86_64-linux-gnu")
	for _, dir := range []string{filepath.Dir(bin), lib} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(server, nil, 0700); err != nil {
		t.Fatal(err)
	}
	prefix := t.TempDir()
	rt := ghostprotocol.WineRuntime{WineBin: bin, WinePrefix: prefix + "/", ExtraEnv: []string{"WINEFSYNC=1"}}
	gotBin, env := wineCommand(prefix, rt, []string{"WINEPREFIX=/wrong", "WINEFSYNC=0", "LD_LIBRARY_PATH=/other"})
	if gotBin != bin {
		t.Fatalf("Wine binary = %q, want %q", gotBin, bin)
	}
	for key, want := range map[string]string{
		"WINEPREFIX": prefix + "/", "WINEFSYNC": "1", "WINESERVER": server,
		"LD_LIBRARY_PATH": lib + ":/other", "WINEDEBUG": "-all",
	} {
		if got := envValue(env, key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	other := t.TempDir()
	gotBin, env = wineCommand(other, rt, nil)
	if gotBin != "wine" || envValue(env, "WINEPREFIX") != other || envValue(env, "WINEFSYNC") != "" {
		t.Fatalf("unrelated runtime affected launch: %q, %q", gotBin, env)
	}
	gotBin, _ = wineCommand(prefix, rt, []string{"GHOSTPROTOCOL_WINE=/custom/wine"})
	if gotBin != "/custom/wine" {
		t.Fatalf("explicit Wine override ignored: %q", gotBin)
	}
}

func TestWineLauncherPreservesArgumentsAndStdin(t *testing.T) {
	dir := t.TempDir()
	self := filepath.Join(dir, "ghost reaper's binary")
	fake := "#!/bin/sh\nprintf '<%s>\\n' \"$@\"\ncat\nexit 7\n"
	if err := os.WriteFile(self, []byte(fake), 0700); err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(dir, "EVE Frontier's", "ghostprotocol.exe")
	prefix := filepath.Join(dir, "prefix's dir")
	shim := filepath.Join(dir, "ghostprotocol")
	if err := os.WriteFile(shim, []byte(wineLauncherScript(self, cli, prefix)), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(shim, "--character", "A B's $name", "call-json")
	cmd.Stdin = strings.NewReader("payload\n")
	out, err := cmd.Output()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 7 {
		t.Fatalf("exit = %v, want exit status 7", err)
	}
	want := "<_wine-cli>\n<" + cli + ">\n<" + prefix + ">\n<--character>\n<A B's $name>\n<call-json>\npayload\n"
	if string(out) != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestWineLauncherPathLifecycle(t *testing.T) {
	prepare, cleanup := newWineLauncher()
	t.Cleanup(cleanup)
	for _, cli := range []ghostprotocol.ResolvedCLI{
		{Path: "/native/ghostprotocol", Exists: true},
		{Path: "/missing/ghostprotocol.exe", UseWine: true},
	} {
		if path, err := prepare(cli); err != nil || path != cli.Path {
			t.Fatalf("prepare(%+v) = %q, %v; want unchanged", cli, path, err)
		}
	}
	cli := ghostprotocol.ResolvedCLI{Path: "/game/liminality/bin64/ghostprotocol.exe", Exists: true, UseWine: true}
	path, err := prepare(cli)
	if err != nil || !isExecutable(path) || ghostprotocol.InferServer(path, "stillness") != "liminality" {
		t.Fatalf("expected an executable launcher for liminality, got %q, %v", path, err)
	}
	if again, err := prepare(cli); err != nil || again != path {
		t.Fatalf("launcher changed: %q, %v", again, err)
	}
	cleanup()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("launcher not removed: %v", err)
	}
}
