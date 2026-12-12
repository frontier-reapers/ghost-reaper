//go:build !windows

package runner

import (
	"os"
	"runtime"
)

const envCaseInsensitive = false

func linkDir(src, dst string) error {
	return os.Symlink(src, dst)
}

func defaultGeminiSystemSettingsPath() string {
	if runtime.GOOS == "darwin" {
		return "/Library/Application Support/GeminiCli/settings.json"
	}
	return "/etc/gemini-cli/settings.json"
}
