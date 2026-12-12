// Package updater checks GitHub Releases periodically for newer versions of Ghost Reaper.
package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultRepoOwner     = "frontier-reapers"
	DefaultRepoName      = "ghost-reaper"
	DefaultRepoURL       = "https://github.com/frontier-reapers/ghost-reaper"
	DefaultReleasesURL   = "https://github.com/frontier-reapers/ghost-reaper/releases"
	DefaultAPIBaseURL    = "https://api.github.com"
	DefaultCheckInterval = 4 * time.Hour

	maxReleaseBodyBytes = 1 << 20 // 1 MiB
)

// Config configures the periodic GitHub release update checker.
type Config struct {
	CurrentVersion string
	RepoOwner      string
	RepoName       string
	RepoURL        string
	APIBaseURL     string
	Interval       time.Duration
	Enabled        bool
	HTTPClient     *http.Client
	Now            func() time.Time
	Publish        func(map[string]any)
}

// Status is the JSON-serializable release update status exposed to the dashboard.
type Status struct {
	CurrentVersion  string `json:"current_version"`
	LatestVersion   string `json:"latest_version,omitempty"`
	UpdateAvailable bool   `json:"update_available"`
	ReleaseURL      string `json:"release_url,omitempty"`
	ReleaseName     string `json:"release_name,omitempty"`
	PublishedAt     string `json:"published_at,omitempty"`
	RepoURL         string `json:"repo_url"`
	CheckedAt       string `json:"checked_at,omitempty"`
	NextCheckAt     string `json:"next_check_at,omitempty"`
	IntervalHours   int    `json:"interval_hours"`
	Enabled         bool   `json:"enabled"`
	LastError       string `json:"last_error,omitempty"`
}

// Updater polls GitHub Releases on a fixed interval and publishes status updates.
type Updater struct {
	currentVersion string
	repoOwner      string
	repoName       string
	repoURL        string
	apiBaseURL     string
	interval       time.Duration
	enabled        bool
	client         *http.Client
	now            func() time.Time
	publish        func(map[string]any)

	checkMu sync.Mutex
	mu      sync.Mutex
	status  Status

	lifecycleMu sync.Mutex
	started     bool
	cancel      context.CancelFunc
	wg          sync.WaitGroup
}

type githubRelease struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	HTMLURL     string `json:"html_url"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
	PublishedAt string `json:"published_at"`
}

// New constructs an Updater from cfg, filling zero fields with safe defaults.
func New(cfg Config) *Updater {
	curVer := strings.TrimSpace(cfg.CurrentVersion)
	if curVer == "" {
		curVer = "dev"
	}
	owner := strings.TrimSpace(cfg.RepoOwner)
	if owner == "" {
		owner = DefaultRepoOwner
	}
	repo := strings.TrimSpace(cfg.RepoName)
	if repo == "" {
		repo = DefaultRepoName
	}
	repoURL := strings.TrimSpace(cfg.RepoURL)
	if repoURL == "" {
		repoURL = DefaultRepoURL
	}
	apiBase := strings.TrimRight(strings.TrimSpace(cfg.APIBaseURL), "/")
	if apiBase == "" {
		apiBase = DefaultAPIBaseURL
	}
	interval := cfg.Interval
	if interval <= 0 {
		interval = DefaultCheckInterval
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	intervalHours := int(interval / time.Hour)
	if intervalHours <= 0 {
		intervalHours = int(DefaultCheckInterval / time.Hour)
	}

	return &Updater{
		currentVersion: curVer,
		repoOwner:      owner,
		repoName:       repo,
		repoURL:        repoURL,
		apiBaseURL:     apiBase,
		interval:       interval,
		enabled:        cfg.Enabled,
		client:         client,
		now:            nowFn,
		publish:        cfg.Publish,
		status: Status{
			CurrentVersion: curVer,
			RepoURL:        repoURL,
			ReleaseURL:     DefaultReleasesURL,
			IntervalHours:  intervalHours,
			Enabled:        cfg.Enabled,
		},
	}
}

// Enabled reports whether periodic and manual update checks are enabled.
func (u *Updater) Enabled() bool {
	return u.enabled
}

// Status returns a thread-safe snapshot of the current update check state.
func (u *Updater) Status() Status {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.status
}

// Start launches the background 4-hour update check loop. It is idempotent and a no-op if disabled.
func (u *Updater) Start() {
	if !u.enabled {
		return
	}
	u.lifecycleMu.Lock()
	defer u.lifecycleMu.Unlock()
	if u.started {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	u.cancel = cancel
	u.started = true
	u.wg.Add(1)
	go u.loop(ctx)
}

// Stop cancels the background update check loop and waits for it to exit. It is idempotent.
func (u *Updater) Stop() {
	u.lifecycleMu.Lock()
	if !u.started {
		u.lifecycleMu.Unlock()
		return
	}
	cancel := u.cancel
	u.cancel = nil
	u.started = false
	u.lifecycleMu.Unlock()

	if cancel != nil {
		cancel()
	}
	u.wg.Wait()
}

func (u *Updater) loop(ctx context.Context) {
	defer u.wg.Done()
	u.CheckNow(ctx)

	ticker := time.NewTicker(u.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			u.CheckNow(ctx)
		}
	}
}

// CheckNow queries the GitHub latest release endpoint, updates Status, and publishes an SSE update event.
func (u *Updater) CheckNow(ctx context.Context) Status {
	u.checkMu.Lock()
	defer u.checkMu.Unlock()

	if !u.enabled {
		return u.Status()
	}
	if ctx == nil {
		ctx = context.Background()
	}

	now := u.now().UTC()
	checkedAt := now.Format(time.RFC3339)
	nextCheckAt := now.Add(u.interval).Format(time.RFC3339)

	endpoint := fmt.Sprintf("%s/repos/%s/%s/releases/latest", u.apiBaseURL, url.PathEscape(u.repoOwner), url.PathEscape(u.repoName))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return u.recordError(checkedAt, nextCheckAt, fmt.Sprintf("build request: %v", err))
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "ghost-reaper/"+u.currentVersion)

	resp, err := u.client.Do(req)
	if err != nil {
		return u.recordError(checkedAt, nextCheckAt, fmt.Sprintf("request failed: %v", err))
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReleaseBodyBytes))
	if err != nil {
		return u.recordError(checkedAt, nextCheckAt, fmt.Sprintf("read response: %v", err))
	}

	if resp.StatusCode == http.StatusNotFound {
		u.mu.Lock()
		st := u.status
		st.CheckedAt = checkedAt
		st.NextCheckAt = nextCheckAt
		st.UpdateAvailable = false
		st.LatestVersion = ""
		st.ReleaseName = ""
		st.PublishedAt = ""
		st.ReleaseURL = DefaultReleasesURL
		st.LastError = ""
		u.status = st
		u.mu.Unlock()
		u.emit(st)
		return st
	}

	if resp.StatusCode != http.StatusOK {
		return u.recordError(checkedAt, nextCheckAt, fmt.Sprintf("GitHub API returned HTTP %d", resp.StatusCode))
	}

	var rel githubRelease
	if err := json.Unmarshal(body, &rel); err != nil {
		return u.recordError(checkedAt, nextCheckAt, fmt.Sprintf("decode release JSON: %v", err))
	}

	if rel.Draft || rel.Prerelease {
		u.mu.Lock()
		st := u.status
		st.CheckedAt = checkedAt
		st.NextCheckAt = nextCheckAt
		st.LastError = ""
		u.status = st
		u.mu.Unlock()
		u.emit(st)
		return st
	}

	latestTag := strings.TrimSpace(rel.TagName)
	relURL := sanitizeReleaseURL(rel.HTMLURL)
	relName := strings.TrimSpace(rel.Name)
	if relName == "" {
		relName = latestTag
	}

	u.mu.Lock()
	st := u.status
	st.CheckedAt = checkedAt
	st.NextCheckAt = nextCheckAt
	st.LatestVersion = latestTag
	st.ReleaseName = relName
	st.ReleaseURL = relURL
	st.PublishedAt = strings.TrimSpace(rel.PublishedAt)
	st.UpdateAvailable = IsNewerVersion(u.currentVersion, latestTag)
	st.LastError = ""
	u.status = st
	u.mu.Unlock()

	u.emit(st)
	return st
}

func (u *Updater) recordError(checkedAt, nextCheckAt, msg string) Status {
	u.mu.Lock()
	st := u.status
	st.CheckedAt = checkedAt
	st.NextCheckAt = nextCheckAt
	st.LastError = msg
	u.status = st
	u.mu.Unlock()

	u.emit(st)
	return st
}

func (u *Updater) emit(st Status) {
	if u.publish != nil {
		u.publish(map[string]any{
			"type":   "update_status",
			"update": st,
		})
	}
}

func sanitizeReleaseURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return DefaultReleasesURL
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return DefaultReleasesURL
	}
	if !strings.EqualFold(parsed.Scheme, "https") || !strings.EqualFold(parsed.Hostname(), "github.com") {
		return DefaultReleasesURL
	}
	return parsed.String()
}

type semver struct {
	major int
	minor int
	patch int
	pre   []string
}

func parseSemver(raw string) (semver, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return semver{}, false
	}
	if strings.HasPrefix(s, "v") || strings.HasPrefix(s, "V") {
		s = s[1:]
	}
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	var pre []string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		prePart := s[idx+1:]
		if prePart == "" {
			return semver{}, false
		}
		pre = strings.Split(prePart, ".")
		for _, p := range pre {
			if p == "" {
				return semver{}, false
			}
		}
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return semver{}, false
	}
	nums := make([]int, 3)
	for i, part := range parts {
		if part == "" {
			return semver{}, false
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return semver{}, false
		}
		nums[i] = n
	}
	return semver{
		major: nums[0],
		minor: nums[1],
		patch: nums[2],
		pre:   pre,
	}, true
}

func comparePrerelease(a, b []string) int {
	if len(a) == 0 && len(b) == 0 {
		return 0
	}
	if len(a) == 0 {
		return 1
	}
	if len(b) == 0 {
		return -1
	}
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i] == b[i] {
			continue
		}
		aNum, aErr := strconv.Atoi(a[i])
		bNum, bErr := strconv.Atoi(b[i])
		switch {
		case aErr == nil && bErr == nil:
			if aNum < bNum {
				return -1
			}
			if aNum > bNum {
				return 1
			}
		case aErr == nil && bErr != nil:
			return -1
		case aErr != nil && bErr == nil:
			return 1
		default:
			if a[i] < b[i] {
				return -1
			}
			if a[i] > b[i] {
				return 1
			}
		}
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}

// CompareVersions compares two SemVer strings (with optional leading "v" and build metadata).
// Returns -1 if a < b, 0 if a == b, 1 if a > b, and false if either string is not valid SemVer.
func CompareVersions(a, b string) (int, bool) {
	va, okA := parseSemver(a)
	vb, okB := parseSemver(b)
	if !okA || !okB {
		return 0, false
	}
	if va.major != vb.major {
		if va.major < vb.major {
			return -1, true
		}
		return 1, true
	}
	if va.minor != vb.minor {
		if va.minor < vb.minor {
			return -1, true
		}
		return 1, true
	}
	if va.patch != vb.patch {
		if va.patch < vb.patch {
			return -1, true
		}
		return 1, true
	}
	return comparePrerelease(va.pre, vb.pre), true
}

// IsNewerVersion returns true when current and latest are valid SemVer and latest > current.
// Local "dev" or non-SemVer current versions always return false.
func IsNewerVersion(current, latest string) bool {
	if strings.EqualFold(strings.TrimSpace(current), "dev") {
		return false
	}
	cmp, ok := CompareVersions(current, latest)
	return ok && cmp < 0
}
