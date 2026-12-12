//go:build windows

package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const envCaseInsensitive = true

func linkDir(src, dst string) error {
	if err := os.Symlink(src, dst); err == nil {
		return nil
	}
	cmd := exec.Command("cmd", "/c", "mklink", "/J", dst, src)
	configureCmd(cmd)
	return cmd.Run()
}

func defaultGeminiSystemSettingsPath() string {
	pd := strings.TrimSpace(os.Getenv("ProgramData"))
	if pd == "" {
		pd = `C:\ProgramData`
	}
	return filepath.Join(pd, "gemini-cli", "settings.json")
}
