// Package tray manages the cross-platform system tray icon and browser launcher.
package tray

import (
	"fmt"
	"os/exec"
	"runtime"

	"fyne.io/systray"
)

// OpenBrowser opens url in the OS default web browser.
func OpenBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}

type Callbacks struct {
	DashboardURL   string
	RepoURL        string
	OnPollNow      func()
	OnCheckUpdates func()
	OnQuit         func()
}

// Run blocks on the native system tray event loop until Quit is selected or systray.Quit() is called.
func Run(cb Callbacks) {
	systray.Run(func() {
		systray.SetIcon(BuildIcon())
		systray.SetTitle("Ghost Reaper")
		systray.SetTooltip(fmt.Sprintf("Ghost Reaper Dashboard (%s)", cb.DashboardURL))

		mHeader := systray.AddMenuItem(fmt.Sprintf("Ghost Reaper — %s", cb.DashboardURL), "Dashboard URL")
		mHeader.Disable()
		systray.AddSeparator()

		mOpen := systray.AddMenuItem("Open Dashboard", "Open the Ghost Reaper web dashboard in your browser")
		mPoll := systray.AddMenuItem("Poll Telemetry Now", "Trigger an immediate telemetry poll")
		var mCheck *systray.MenuItem
		if cb.OnCheckUpdates != nil {
			mCheck = systray.AddMenuItem("Check for Updates", "Check GitHub Releases for a newer version of Ghost Reaper")
		}
		var mRepo *systray.MenuItem
		if cb.RepoURL != "" {
			mRepo = systray.AddMenuItem("Open GitHub Repository", cb.RepoURL)
		}
		systray.AddSeparator()
		mQuit := systray.AddMenuItem("Quit", "Stop the Ghost Reaper dashboard server and exit")

		var checkCh <-chan struct{}
		if mCheck != nil {
			checkCh = mCheck.ClickedCh
		}
		var repoCh <-chan struct{}
		if mRepo != nil {
			repoCh = mRepo.ClickedCh
		}

		go func() {
			for {
				select {
				case <-mOpen.ClickedCh:
					_ = OpenBrowser(cb.DashboardURL)
				case <-mPoll.ClickedCh:
					if cb.OnPollNow != nil {
						go cb.OnPollNow()
					}
				case <-checkCh:
					if cb.OnCheckUpdates != nil {
						go cb.OnCheckUpdates()
					}
				case <-repoCh:
					if cb.RepoURL != "" {
						_ = OpenBrowser(cb.RepoURL)
					}
				case <-mQuit.ClickedCh:
					systray.Quit()
					return
				}
			}
		}()
	}, func() {
		if cb.OnQuit != nil {
			cb.OnQuit()
		}
	})
}

func Quit() {
	systray.Quit()
}
