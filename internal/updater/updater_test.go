package updater

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCompareVersionsAndIsNewerVersion(t *testing.T) {
	cases := []struct {
		name      string
		a         string
		b         string
		wantCmp   int
		wantValid bool
		wantNewer bool
	}{
		{"patch bump", "v0.1.0", "v0.1.1", -1, true, true},
		{"equal", "v0.1.0", "0.1.0", 0, true, false},
		{"minor bump", "v0.1.9", "v0.2.0", -1, true, true},
		{"prerelease older than stable", "v1.0.0-rc.1", "v1.0.0", -1, true, true},
		{"prerelease numeric ordering", "v1.0.0-alpha.2", "v1.0.0-alpha.10", -1, true, true},
		{"build metadata ignored", "v0.1.0+build.1", "v0.1.0+build.2", 0, true, false},
		{"ahead of release", "v0.3.0", "v0.2.0", 1, true, false},
		{"dev current never newer", "dev", "v0.1.0", 0, false, false},
		{"invalid latest", "v0.1.0", "nightly", 0, false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmp, ok := CompareVersions(tc.a, tc.b)
			if ok != tc.wantValid || cmp != tc.wantCmp {
				t.Fatalf("CompareVersions(%q, %q) = (%d, %v), want (%d, %v)", tc.a, tc.b, cmp, ok, tc.wantCmp, tc.wantValid)
			}
			if got := IsNewerVersion(tc.a, tc.b); got != tc.wantNewer {
				t.Fatalf("IsNewerVersion(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.wantNewer)
			}
		})
	}
}

func TestUpdaterCheckNowScenarios(t *testing.T) {
	fixedNow := time.Date(2026, 12, 12, 18, 0, 0, 0, time.UTC)

	t.Run("newer release available and publishes SSE event", func(t *testing.T) {
		var gotHeaders http.Header
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotHeaders = r.Header.Clone()
			if r.URL.Path != "/repos/frontier-reapers/ghost-reaper/releases/latest" {
				t.Fatalf("unexpected path: %s", r.URL.Path)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name":     "v0.2.0",
				"name":         "Ghost Reaper v0.2.0",
				"html_url":     "https://github.com/frontier-reapers/ghost-reaper/releases/tag/v0.2.0",
				"published_at": "2026-12-12T17:00:00Z",
			})
		}))
		defer srv.Close()

		var published []map[string]any
		u := New(Config{
			CurrentVersion: "v0.1.0",
			APIBaseURL:     srv.URL,
			Enabled:        true,
			Now:            func() time.Time { return fixedNow },
			Publish: func(evt map[string]any) {
				published = append(published, evt)
			},
		})

		st := u.CheckNow(context.Background())
		if !st.UpdateAvailable || st.LatestVersion != "v0.2.0" || st.LastError != "" {
			t.Fatalf("unexpected status: %+v", st)
		}
		if st.ReleaseURL != "https://github.com/frontier-reapers/ghost-reaper/releases/tag/v0.2.0" {
			t.Fatalf("unexpected ReleaseURL: %q", st.ReleaseURL)
		}
		if st.CheckedAt != "2026-12-12T18:00:00Z" || st.NextCheckAt != "2026-12-12T22:00:00Z" {
			t.Fatalf("unexpected check timestamps: checked=%q next=%q", st.CheckedAt, st.NextCheckAt)
		}
		if gotHeaders.Get("Accept") != "application/vnd.github+json" || gotHeaders.Get("X-GitHub-Api-Version") != "2022-11-28" {
			t.Fatalf("missing GitHub API headers: %+v", gotHeaders)
		}
		if len(published) != 1 || published[0]["type"] != "update_status" {
			t.Fatalf("expected 1 update_status event, got %+v", published)
		}
	})

	t.Run("already up to date", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.2.0",
				"html_url": "https://github.com/frontier-reapers/ghost-reaper/releases/tag/v0.2.0",
			})
		}))
		defer srv.Close()

		u := New(Config{CurrentVersion: "v0.2.0", APIBaseURL: srv.URL, Enabled: true})
		st := u.CheckNow(context.Background())
		if st.UpdateAvailable || st.LatestVersion != "v0.2.0" || st.LastError != "" {
			t.Fatalf("expected up-to-date status, got %+v", st)
		}
	})

	t.Run("dev build sees latest release without update banner", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.2.0",
				"html_url": "https://github.com/frontier-reapers/ghost-reaper/releases/tag/v0.2.0",
			})
		}))
		defer srv.Close()

		u := New(Config{CurrentVersion: "dev", APIBaseURL: srv.URL, Enabled: true})
		st := u.CheckNow(context.Background())
		if st.UpdateAvailable || st.LatestVersion != "v0.2.0" || st.LastError != "" {
			t.Fatalf("expected dev build to keep UpdateAvailable=false while recording LatestVersion, got %+v", st)
		}
	})

	t.Run("404 repo not migrated yet is graceful", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		}))
		defer srv.Close()

		u := New(Config{CurrentVersion: "v0.1.0", APIBaseURL: srv.URL, Enabled: true})
		st := u.CheckNow(context.Background())
		if st.UpdateAvailable || st.LastError != "" || st.LatestVersion != "" || st.ReleaseURL != DefaultReleasesURL {
			t.Fatalf("expected graceful 404 status, got %+v", st)
		}
	})

	t.Run("500 error preserves previously discovered release", func(t *testing.T) {
		var fail atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if fail.Load() {
				http.Error(w, "upstream failure", http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.3.0",
				"html_url": "https://github.com/frontier-reapers/ghost-reaper/releases/tag/v0.3.0",
			})
		}))
		defer srv.Close()

		u := New(Config{CurrentVersion: "v0.1.0", APIBaseURL: srv.URL, Enabled: true})
		st1 := u.CheckNow(context.Background())
		if !st1.UpdateAvailable || st1.LatestVersion != "v0.3.0" {
			t.Fatalf("expected initial success, got %+v", st1)
		}

		fail.Store(true)
		st2 := u.CheckNow(context.Background())
		if st2.LastError == "" || st2.LatestVersion != "v0.3.0" || !st2.UpdateAvailable {
			t.Fatalf("expected error to preserve previous LatestVersion, got %+v", st2)
		}
	})

	t.Run("non-github html_url falls back to DefaultReleasesURL", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.2.0",
				"html_url": "https://evil.example.com/phishing",
			})
		}))
		defer srv.Close()

		u := New(Config{CurrentVersion: "v0.1.0", APIBaseURL: srv.URL, Enabled: true})
		st := u.CheckNow(context.Background())
		if st.ReleaseURL != DefaultReleasesURL {
			t.Fatalf("expected malicious URL to fall back to %q, got %q", DefaultReleasesURL, st.ReleaseURL)
		}
	})

	t.Run("ignores draft and prerelease payloads", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name":   "v0.9.0-rc.1",
				"prerelease": true,
				"html_url":   "https://github.com/frontier-reapers/ghost-reaper/releases/tag/v0.9.0-rc.1",
			})
		}))
		defer srv.Close()

		u := New(Config{CurrentVersion: "v0.1.0", APIBaseURL: srv.URL, Enabled: true})
		st := u.CheckNow(context.Background())
		if st.UpdateAvailable || st.LatestVersion != "" || st.LastError != "" {
			t.Fatalf("expected prerelease payload to be ignored, got %+v", st)
		}
	})
}

func TestUpdaterPeriodicLoopAndConcurrency(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v0.2.0",
			"html_url": "https://github.com/frontier-reapers/ghost-reaper/releases/tag/v0.2.0",
		})
	}))
	defer srv.Close()

	u := New(Config{
		CurrentVersion: "v0.1.0",
		APIBaseURL:     srv.URL,
		Interval:       20 * time.Millisecond,
		Enabled:        true,
	})
	u.Start()
	u.Start() // idempotent

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && hits.Load() < 3 {
		time.Sleep(10 * time.Millisecond)
	}
	if hits.Load() < 3 {
		u.Stop()
		t.Fatalf("expected periodic ticker to trigger >= 3 checks, got %d", hits.Load())
	}

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_ = u.CheckNow(context.Background())
		}()
		go func() {
			defer wg.Done()
			st := u.Status()
			if st.RepoURL != DefaultRepoURL {
				t.Errorf("unexpected RepoURL: %q", st.RepoURL)
			}
		}()
	}
	wg.Wait()

	u.Stop()
	u.Stop() // idempotent
}
