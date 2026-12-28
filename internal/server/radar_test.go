package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ghost-reaper/internal/collector"
	"ghost-reaper/internal/db"
	"ghost-reaper/internal/runner"
)

func writeFakeRadarCLI(t *testing.T, mode string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell fake CLI test runs on POSIX platforms")
	}
	script := `#!/bin/sh
payload="$(cat)"
case "$payload" in
  *'"command":"get_ship_state"'*)
    echo '{"position":[100,200,300],"ship_radius":50,"speed":0}'
    ;;
  *'"command":"list_nearby"'*)
    echo '{"truncated":false,"objects":[{"ball_id":"9007199254740999001","name":"Test Rift","category_id":22,"category_name":"Deployable","distance":12000},{"ball_id":12345,"name":"Test Ship","category_id":6,"category_name":"Ship","distance":4000}]}'
    ;;
  *'"command":"list_ships"'*)
    echo '{"ships":[{"ball_id":12345,"hostile":true,"attacking_me":true,"owner_name":"Raiders"}]}'
    ;;
  *'"command":"get_direction"'*)
    case "$payload" in
      *'"ball_id":"999999"'*)
        echo '{"error":{"message":"game_error: unknown_object"}}'
        ;;
      *)
        echo '{"direction":[1,0,0],"ahead":0.5,"right":0.866,"up":0.0,"angle_off_nose":60,"distance":12000,"centre_distance":12080}'
        ;;
    esac
    ;;
  *'"command":"draw_line"'*)
    if [ "` + mode + `" = "debug_lines_off" ]; then
      echo '{"error":{"message":"game_error: debug_lines_off"}}'
    else
      echo '{"ok":true}'
    fi
    ;;
  *'"command":"clear_lines"'*)
    echo '{"ok":true}'
    ;;
  *)
    echo '{}'
    ;;
esac
`
	p := filepath.Join(t.TempDir(), "fake-ghostprotocol")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake cli: %v", err)
	}
	return p
}

func TestRadarEndpointsAndValidation(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "radar.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	// Without collector -> 503
	srvNoCol := New(store, nil, NewBroker(), runner.NewManager(t.TempDir(), t.TempDir(), nil))
	srvNoCol.SetAllowedPort(8787)
	rec := httptest.NewRecorder()
	srvNoCol.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/api/radar/scan?character=Pilot01", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when collector nil, got %d", rec.Code)
	}

	fakeCLI := writeFakeRadarCLI(t, "ok")
	col := collector.New(store, fakeCLI, "ghost-reaper", time.Second, nil)
	col.SetTransportMode("cli")
	srv := New(store, col, NewBroker(), runner.NewManager(t.TempDir(), t.TempDir(), nil))
	srv.SetAllowedPort(8787)

	// Missing character -> 400
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/api/radar/scan", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing character, got %d", rec.Code)
	}

	// Valid scan -> 200 with exact 64-bit string ID and hostile enrichment
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/api/radar/scan?character=Pilot01&distance=100000", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for scan, got %d: %s", rec.Code, rec.Body.String())
	}
	var scanResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &scanResp); err != nil {
		t.Fatalf("decode scan: %v", err)
	}
	contacts, _ := scanResp["contacts"].([]any)
	if len(contacts) != 2 {
		t.Fatalf("expected 2 contacts, got %d", len(contacts))
	}
	c0 := contacts[0].(map[string]any)
	c1 := contacts[1].(map[string]any)
	if c0["ball_id"] != "12345" || c0["category"] != "hostile" {
		t.Fatalf("unexpected first contact: %+v", c0)
	}
	if c1["ball_id"] != "9007199254740999001" || c1["category"] != "rift" {
		t.Fatalf("unexpected second contact: %+v", c1)
	}

	// Highlight validation errors -> 400
	for _, body := range []string{
		`{"character":"Pilot01","ball_id":"not-digits"}`,
		`{"character":"Pilot01","ball_id":"12345","color":"red"}`,
		`{"character":"Pilot01","ball_id":"12345","seconds":99}`,
	} {
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, newLocalRequest(http.MethodPost, "/api/radar/highlight", bytes.NewBufferString(body)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for body %s, got %d: %s", body, rec.Code, rec.Body.String())
		}
	}

	// Valid highlight -> 200 with 13 lines drawn
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodPost, "/api/radar/highlight", bytes.NewBufferString(`{"character":"Pilot01","ball_id":"9007199254740999001","slot":"0","color":"#ff4700","seconds":20}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for highlight, got %d: %s", rec.Code, rec.Body.String())
	}
	var hlResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &hlResp); err != nil {
		t.Fatalf("decode highlight: %v", err)
	}
	if hlResp["lines_drawn"] != float64(13) {
		t.Fatalf("expected 13 lines_drawn, got %v", hlResp["lines_drawn"])
	}

	// Unknown object -> 404
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodPost, "/api/radar/highlight", bytes.NewBufferString(`{"character":"Pilot01","ball_id":"999999"}`)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown_object, got %d: %s", rec.Code, rec.Body.String())
	}

	// Clear lines -> 200
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodPost, "/api/radar/clear", bytes.NewBufferString(`{"character":"Pilot01"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for clear, got %d: %s", rec.Code, rec.Body.String())
	}

	// Missing character on clear -> 400
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodPost, "/api/radar/clear", bytes.NewBufferString(`{}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for clear missing char, got %d", rec.Code)
	}

	// debug_lines_off -> 409 with code debug_lines_off
	offCLI := writeFakeRadarCLI(t, "debug_lines_off")
	colOff := collector.New(store, offCLI, "ghost-reaper", time.Second, nil)
	colOff.SetTransportMode("cli")
	srvOff := New(store, colOff, NewBroker(), runner.NewManager(t.TempDir(), t.TempDir(), nil))
	srvOff.SetAllowedPort(8787)
	rec = httptest.NewRecorder()
	srvOff.ServeHTTP(rec, newLocalRequest(http.MethodPost, "/api/radar/highlight", bytes.NewBufferString(`{"character":"Pilot01","ball_id":"12345"}`)))
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for debug_lines_off, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"debug_lines_off"`) {
		t.Fatalf("expected debug_lines_off code in response, got %s", rec.Body.String())
	}
}

func TestRadarEmbeddedAssets(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "radar-assets.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	srv := New(store, nil, NewBroker(), runner.NewManager(t.TempDir(), t.TempDir(), nil))
	srv.SetAllowedPort(8787)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / expected 200, got %d", rec.Code)
	}
	html := rec.Body.String()
	for _, tok := range []string{`data-tab="radar"`, `id="tab-radar"`, `id="radarCanvas"`, `/static/radar.js`} {
		if !strings.Contains(html, tok) {
			t.Fatalf("expected %q in index.html", tok)
		}
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/static/radar.js", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /static/radar.js expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "setupRadar") {
		t.Fatalf("expected setupRadar in /static/radar.js")
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/static/styles.css", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /static/styles.css expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), ".radar-layout") {
		t.Fatalf("expected .radar-layout in /static/styles.css")
	}
}
