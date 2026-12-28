package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"ghost-reaper/internal/collector"
)

var (
	radarBallIDRe = regexp.MustCompile(`^[0-9]{1,24}$`)
	radarSlotRe   = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,16}$`)
	radarColorRe  = regexp.MustCompile(`^#[0-9a-fA-F]{6}([0-9a-fA-F]{2})?$`)
)

func (s *Server) handleRadarScan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.Collector == nil {
		writeErr(w, http.StatusServiceUnavailable, "collector unavailable")
		return
	}

	q := r.URL.Query()
	character := strings.TrimSpace(q.Get("character"))
	if character == "" || len(character) > 120 {
		writeErr(w, http.StatusBadRequest, "character query parameter is required")
		return
	}

	opts := collector.RadarScanOptions{
		Distance:          collector.DefaultRadarDistance,
		IncludeDirections: true,
		MaxDirections:     collector.DefaultRadarMaxDirections,
	}

	if rawDist := strings.TrimSpace(q.Get("distance")); rawDist != "" {
		d, err := strconv.ParseFloat(rawDist, 64)
		if err != nil || d < collector.MinRadarDistance || d > collector.MaxRadarDistance {
			writeErr(w, http.StatusBadRequest, "distance must be between 1000 and 5000000 metres")
			return
		}
		opts.Distance = d
	}

	if rawSkip := strings.ToLower(strings.TrimSpace(q.Get("skip_asteroids"))); rawSkip == "1" || rawSkip == "true" {
		opts.SkipAsteroids = true
	}

	if rawDir := strings.ToLower(strings.TrimSpace(q.Get("directions"))); rawDir == "0" || rawDir == "false" {
		opts.IncludeDirections = false
	}

	if rawMax := strings.TrimSpace(q.Get("max_directions")); rawMax != "" {
		n, err := strconv.Atoi(rawMax)
		if err != nil || n < 0 || n > collector.MaxRadarMaxDirections {
			writeErr(w, http.StatusBadRequest, "max_directions must be between 0 and 100")
			return
		}
		opts.MaxDirections = n
	}

	res, err := s.Collector.ScanRadar(character, opts)
	if err != nil {
		if errors.Is(err, collector.ErrNotInSpace) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error": "Character is not currently in space.",
				"code":  "not_in_space",
			})
			return
		}
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRadarHighlight(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.Collector == nil {
		writeErr(w, http.StatusServiceUnavailable, "collector unavailable")
		return
	}

	body, err := readJSONBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	character := strings.TrimSpace(bodyStr(body, "character"))
	if character == "" || len(character) > 120 {
		writeErr(w, http.StatusBadRequest, "character is required")
		return
	}

	ballID := extractRadarBallID(body["ball_id"])
	if !radarBallIDRe.MatchString(ballID) {
		writeErr(w, http.StatusBadRequest, "ball_id must be a decimal integer string")
		return
	}

	slot := strings.TrimSpace(bodyStr(body, "slot"))
	if slot == "" {
		slot = "0"
	}
	if !radarSlotRe.MatchString(slot) {
		writeErr(w, http.StatusBadRequest, "invalid highlight slot")
		return
	}

	color := strings.TrimSpace(bodyStr(body, "color"))
	if color == "" {
		color = collector.DefaultHighlightColor
	}
	if !radarColorRe.MatchString(color) {
		writeErr(w, http.StatusBadRequest, "color must be #rrggbb or #rrggbbaa")
		return
	}

	seconds := collector.DefaultHighlightSeconds
	if rawSec, ok := body["seconds"]; ok && rawSec != nil {
		switch v := rawSec.(type) {
		case float64:
			seconds = v
		case json.Number:
			if f, convErr := v.Float64(); convErr == nil {
				seconds = f
			} else {
				writeErr(w, http.StatusBadRequest, "seconds must be a number")
				return
			}
		case string:
			f, convErr := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if convErr != nil {
				writeErr(w, http.StatusBadRequest, "seconds must be a number")
				return
			}
			seconds = f
		default:
			writeErr(w, http.StatusBadRequest, "seconds must be a number")
			return
		}
		if seconds < 0.5 || seconds > collector.MaxHighlightSeconds {
			writeErr(w, http.StatusBadRequest, "seconds must be between 0.5 and 30")
			return
		}
	}

	res, err := s.Collector.HighlightRadarTarget(character, ballID, slot, color, seconds)
	if err != nil {
		switch {
		case errors.Is(err, collector.ErrDebugLinesOff):
			writeJSON(w, http.StatusConflict, map[string]any{
				"error": "Debug lines are disabled in EVE Frontier. Enable \"Let programs draw debug lines\" in Settings → External Programs (Ghost Protocol).",
				"code":  "debug_lines_off",
			})
		case errors.Is(err, collector.ErrUnknownObject):
			writeJSON(w, http.StatusNotFound, map[string]any{
				"error": "Target is no longer on grid or in range.",
				"code":  "unknown_object",
			})
		case errors.Is(err, collector.ErrNotInSpace):
			writeJSON(w, http.StatusConflict, map[string]any{
				"error": "Character is not currently in space.",
				"code":  "not_in_space",
			})
		default:
			writeErr(w, http.StatusBadGateway, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRadarClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.Collector == nil {
		writeErr(w, http.StatusServiceUnavailable, "collector unavailable")
		return
	}

	body, err := readJSONBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	character := strings.TrimSpace(bodyStr(body, "character"))
	if character == "" || len(character) > 120 {
		writeErr(w, http.StatusBadRequest, "character is required")
		return
	}

	if err := s.Collector.ClearRadarLines(character); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"character": character,
	})
}

func extractRadarBallID(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case json.Number:
		return strings.TrimSpace(t.String())
	case float64:
		return strconv.FormatInt(int64(t), 10)
	default:
		return ""
	}
}
