//go:build linux

package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/frontier-reapers/go-ghostprotocol"
)

// Give all CLI consumers (including external agent runners and Python skills)
// one ordinary executable path. The shim re-detects the runtime at execution
// time so it also works if the game starts or changes Proton versions later.
func newWineLauncher() (func(ghostprotocol.ResolvedCLI) (string, error), func()) {
	var mu sync.Mutex
	var dir string
	paths := make(map[string]string)
	prepare := func(cli ghostprotocol.ResolvedCLI) (string, error) {
		if !cli.Exists || !cli.UseWine {
			return cli.Path, nil
		}
		path, err := filepath.Abs(cli.Path)
		if err != nil {
			return "", err
		}
		mu.Lock()
		defer mu.Unlock()
		if p := paths[cli.Path]; p != "" {
			return p, nil
		}
		if dir == "" {
			var err error
			dir, err = os.MkdirTemp("", "ghost-reaper-cli-")
			if err != nil {
				return "", err
			}
		}
		self, err := os.Executable()
		if err != nil {
			return "", err
		}
		// Keep the server in the path for existing server inference by agents.
		server := ghostprotocol.InferServer(cli.Path, cli.Server)
		if server != "liminality" {
			server = "stillness"
		}
		p := filepath.Join(dir, fmt.Sprint(len(paths)), server, "ghostprotocol")
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			return "", err
		}
		if err := os.WriteFile(p, []byte(wineLauncherScript(self, path, cli.WinePrefix)), 0700); err != nil {
			return "", err
		}
		paths[cli.Path] = p
		return p, nil
	}
	cleanup := func() {
		mu.Lock()
		defer mu.Unlock()
		if dir != "" {
			_ = os.RemoveAll(dir)
		}
	}
	return prepare, cleanup
}

func wineLauncherScript(self, cli, prefix string) string {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
	return "#!/bin/sh\nexec " + quote(self) + " _wine-cli " + quote(cli) + " " + quote(prefix) + " \"$@\"\n"
}

func wineCommand(prefix string, rt ghostprotocol.WineRuntime, env []string) (string, []string) {
	// The library can return the first running game even when none match the
	// requested prefix. Never use that other installation's runtime.
	if prefix != "" && !ghostprotocol.SamePrefix(prefix, rt.WinePrefix) {
		rt = ghostprotocol.WineRuntime{}
	}
	if rt.WinePrefix != "" {
		prefix = rt.WinePrefix
	}
	bin := rt.WineBin
	for _, key := range []string{"GHOSTPROTOCOL_WINE", "REAPERS_HELPER_WINE"} {
		if value := strings.TrimSpace(envValue(env, key)); value != "" {
			bin = value
			break
		}
	}
	if bin == "" {
		if root := envValue(env, "PROTONPATH"); root != "" {
			candidate := filepath.Join(root, "files", "bin", "wine")
			if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
				bin = candidate
			}
		}
		if bin == "" {
			bin = "wine"
		}
	}
	updates := []string{"WINEDEBUG=-all"}
	updates = append(updates, rt.ExtraEnv...)
	if prefix != "" {
		updates = append(updates, "WINEPREFIX="+prefix)
	}
	if filepath.IsAbs(bin) {
		binDir := filepath.Dir(bin)
		if server := filepath.Join(binDir, "wineserver"); isExecutable(server) {
			updates = append(updates, "WINESERVER="+server)
		}
		// GE-Proton's matched Wine needs its own libraries when launched
		// directly, outside Steam's pressure-vessel runtime.
		files := filepath.Dir(binDir)
		if filepath.Base(files) == "files" {
			var libs []string
			for _, arch := range []string{"x86_64-linux-gnu", "i386-linux-gnu", "aarch64-linux-gnu"} {
				p := filepath.Join(files, "lib", arch)
				if info, err := os.Stat(p); err == nil && info.IsDir() {
					libs = append(libs, p)
				}
			}
			if len(libs) > 0 {
				if inherited := envValue(env, "LD_LIBRARY_PATH"); inherited != "" {
					libs = append(libs, inherited)
				}
				updates = append(updates, "LD_LIBRARY_PATH="+strings.Join(libs, ":"))
			}
		}
	}
	// Cmd.Environ deduplicates environment keys, keeping the last value.
	cmd := exec.Cmd{Env: append(append([]string(nil), env...), updates...)}
	return bin, cmd.Environ()
}

func envValue(env []string, key string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if value, ok := strings.CutPrefix(env[i], key+"="); ok {
			return value
		}
	}
	return ""
}

func isExecutable(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0111 != 0
}

func runWineCLI(args []string, stderr io.Writer) int {
	if len(args) < 2 {
		fmt.Fprintln(stderr, "Ghost Protocol Wine launcher: expected CLI path and Wine prefix")
		return 2
	}
	cli, prefix := args[0], args[1]
	bin, env := wineCommand(prefix, ghostprotocol.DetectRunningWineRuntime(prefix), os.Environ())
	path, err := exec.LookPath(bin)
	if err == nil {
		// Replace ourselves so cancellation, stdio, and Wine's exit status
		// work exactly like invoking the original CLI.
		err = syscall.Exec(path, append([]string{bin, cli}, args[2:]...), env)
	}
	fmt.Fprintf(stderr, "Ghost Protocol Wine launcher: %v\n", err)
	return 1
}
