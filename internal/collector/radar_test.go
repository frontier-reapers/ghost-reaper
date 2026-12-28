package collector

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sync"
	"testing"
	"time"
)

func TestBuildHighlightLinesGeometry(t *testing.T) {
	shipPos := [3]float64{1000, 2000, 3000}
	shipRadius := 60.0
	dirVec := [3]float64{1, 0, 0}
	centreDist := 100000.0
	surfaceDist := 99800.0

	lines, center, half := BuildHighlightLines(shipPos, shipRadius, dirVec, centreDist, surfaceDist, "2", "#7dd3fc", 99.0)
	if len(lines) != 13 {
		t.Fatalf("expected 13 lines (1 ptr + 12 edges), got %d", len(lines))
	}
	wantCenter := [3]float64{101000, 2000, 3000}
	if center != wantCenter {
		t.Fatalf("center = %v, want %v", center, wantCenter)
	}
	// angularHalf = 100000 * 0.015 = 1500, targetRadius = 140 -> half = 1500
	if math.Abs(half-1500.0) > 1e-6 {
		t.Fatalf("halfExtent = %v, want 1500", half)
	}
	ptr := lines[0]
	if ptr.Key != "gr_radar:2:ptr" {
		t.Fatalf("ptr key = %q, want gr_radar:2:ptr", ptr.Key)
	}
	if ptr.Seconds != MaxHighlightSeconds {
		t.Fatalf("seconds = %v, want clamped %v", ptr.Seconds, MaxHighlightSeconds)
	}
	if ptr.Color != "#7dd3fc" {
		t.Fatalf("color = %q, want #7dd3fc", ptr.Color)
	}
	// Pointer starts outside ship radius (1000 + 60 + 15 = 1075) and stops outside box (101000 - 1500*1.05 = 99425)
	if math.Abs(ptr.X1-1075.0) > 1e-6 {
		t.Fatalf("ptr.X1 = %v, want 1075", ptr.X1)
	}
	if math.Abs(ptr.X2-99425.0) > 1e-6 {
		t.Fatalf("ptr.X2 = %v, want 99425", ptr.X2)
	}
	// Verify all 12 edge keys and bounds centered at targetCenter +/- halfExtent.
	for i := 0; i < 12; i++ {
		edge := lines[i+1]
		wantKey := fmt.Sprintf("gr_radar:2:e%d", i)
		if edge.Key != wantKey {
			t.Fatalf("edge %d key = %q, want %q", i, edge.Key, wantKey)
		}
		for _, pt := range [2][3]float64{{edge.X1, edge.Y1, edge.Z1}, {edge.X2, edge.Y2, edge.Z2}} {
			if math.Abs(math.Abs(pt[0]-center[0])-half) > 1e-6 ||
				math.Abs(math.Abs(pt[1]-center[1])-half) > 1e-6 ||
				math.Abs(math.Abs(pt[2]-center[2])-half) > 1e-6 {
				t.Fatalf("edge %d corner %v not on box surface centered at %v half %v", i, pt, center, half)
			}
		}
	}

	// Close target clamp: box should never envelope own ship.
	closeLines, _, closeHalf := BuildHighlightLines(shipPos, 50, [3]float64{0, 0, 1}, 40, 10, "0", "", 0.01)
	if closeHalf > 40*0.45+1e-6 {
		t.Fatalf("close halfExtent = %v exceeded anti-envelope clamp %v", closeHalf, 40*0.45)
	}
	if closeLines[0].Seconds != MinHighlightSeconds {
		t.Fatalf("close seconds = %v, want clamped %v", closeLines[0].Seconds, MinHighlightSeconds)
	}
}

func TestScanRadarEnrichmentAndExactIDs(t *testing.T) {
	c := New(nil, "", "ghost-reaper", time.Second, nil)
	var mu sync.Mutex
	var sawSkipAsteroids bool

	c.callCommandFn = func(character, program, command string, arguments map[string]any) (map[string]any, rpcCallMetric, error) {
		switch command {
		case "get_ship_state":
			return map[string]any{
				"position":    []any{json.Number("10"), json.Number("20"), json.Number("30")},
				"ship_radius": json.Number("45"),
				"speed":       json.Number("12.5"),
			}, rpcCallMetric{OK: true}, nil
		case "list_nearby":
			if ids, ok := arguments["skip_category_ids"].([]int); ok && len(ids) == 1 && ids[0] == 25 {
				mu.Lock()
				sawSkipAsteroids = true
				mu.Unlock()
			}
			return map[string]any{
				"truncated": false,
				"objects": []any{
					map[string]any{
						"ball_id":       "9007199254740999001",
						"item_id":       "100000999888777",
						"name":          "Rift - Old/Rough",
						"category_id":   json.Number("22"),
						"category_name": "Deployable",
						"distance":      json.Number("12500"),
					},
					map[string]any{
						"ball_id":       json.Number("555111"),
						"item_id":       json.Number("666222"),
						"name":          "Raider Alpha",
						"category_id":   json.Number("6"),
						"category_name": "Ship",
						"distance":      json.Number("4500"),
					},
					map[string]any{
						"ball_id":  json.Number("777333"),
						"name":     "Gone Object",
						"distance": json.Number("8000"),
					},
					map[string]any{
						"ball_id":       "9007199254740999002",
						"name":          "Cargo Container",
						"group_id":      json.Number("12"),
						"group_name":    "Cargo Container",
						"category_id":   json.Number("2"),
						"category_name": "Celestial",
						"distance":      json.Number("15000"),
					},
				},
			}, rpcCallMetric{OK: true}, nil
		case "list_ships":
			return map[string]any{
				"ships": []any{
					map[string]any{
						"ball_id":      json.Number("555111"),
						"item_id":      json.Number("666222"),
						"hostile":      true,
						"attacking_me": true,
						"owner_name":   "PirateCorp",
					},
				},
			}, rpcCallMetric{OK: true}, nil
		case "get_direction":
			bid, _ := arguments["ball_id"].(string)
			switch bid {
			case "9007199254740999001":
				return map[string]any{
					"direction":       []any{0.0, 1.0, 0.0},
					"ahead":           0.8,
					"right":           -0.3,
					"up":              0.5,
					"angle_off_nose":  36.8,
					"centre_distance": 12550.0,
				}, rpcCallMetric{OK: true}, nil
			case "555111":
				return map[string]any{
					"direction":       []any{1.0, 0.0, 0.0},
					"ahead":           0.2,
					"right":           0.95,
					"up":              -0.1,
					"angle_off_nose":  78.4,
					"centre_distance": 4560.0,
				}, rpcCallMetric{OK: true}, nil
			default:
				return nil, rpcCallMetric{}, errors.New("unknown_object: gone")
			}
		default:
			return map[string]any{}, rpcCallMetric{OK: true}, nil
		}
	}

	res, err := c.ScanRadar("Pilot01", RadarScanOptions{
		Distance:          100000,
		SkipAsteroids:     true,
		IncludeDirections: true,
		MaxDirections:     10,
	})
	if err != nil {
		t.Fatalf("ScanRadar failed: %v", err)
	}
	if !sawSkipAsteroids {
		t.Fatalf("expected skip_category_ids=[25] to be forwarded to list_nearby")
	}
	if len(res.Contacts) != 4 {
		t.Fatalf("expected 4 contacts, got %d", len(res.Contacts))
	}
	// Sorted nearest-first: Raider Alpha (4500), Gone Object (8000), Rift (12500), Cargo Container (15000)
	if res.Contacts[0].BallID != "555111" || res.Contacts[0].Category != "hostile" || !res.Contacts[0].AttackingMe {
		t.Fatalf("expected hostile Raider Alpha first, got %+v", res.Contacts[0])
	}
	if res.Contacts[0].OwnerName != "PirateCorp" || !res.Contacts[0].HasDirection || math.Abs(res.Contacts[0].Right-0.95) > 1e-6 {
		t.Fatalf("unexpected Raider Alpha enrichment: %+v", res.Contacts[0])
	}
	if res.Contacts[1].BallID != "777333" || res.Contacts[1].HasDirection {
		t.Fatalf("expected failed get_direction contact to survive without HasDirection, got %+v", res.Contacts[1])
	}
	if res.Contacts[2].BallID != "9007199254740999001" || res.Contacts[2].Category != "rift" {
		t.Fatalf("expected exact 64-bit Rift ball_id preserved, got %+v", res.Contacts[2])
	}
	if res.Contacts[3].BallID != "9007199254740999002" || res.Contacts[3].Category != "container" {
		t.Fatalf("expected Cargo Container (category 2, group 12) classified as container, got %+v", res.Contacts[3])
	}
	if res.Counts["hostile"] != 1 || res.Counts["rift"] != 1 || res.Counts["container"] != 1 || res.Counts["total"] != 4 {
		t.Fatalf("unexpected counts: %+v", res.Counts)
	}
}

func TestHighlightRadarTargetSuccessAndDebugLinesOff(t *testing.T) {
	c := New(nil, "", "ghost-reaper", time.Second, nil)
	var mu sync.Mutex
	var drawnKeys []string
	var failDebugOff bool

	c.callCommandFn = func(character, program, command string, arguments map[string]any) (map[string]any, rpcCallMetric, error) {
		switch command {
		case "get_ship_state":
			return map[string]any{
				"position":    []any{0.0, 0.0, 0.0},
				"ship_radius": 50.0,
			}, rpcCallMetric{OK: true}, nil
		case "get_direction":
			return map[string]any{
				"direction":       []any{0.0, 0.0, 1.0},
				"distance":        5000.0,
				"centre_distance": 5100.0,
			}, rpcCallMetric{OK: true}, nil
		case "draw_line":
			mu.Lock()
			key, _ := arguments["key"].(string)
			drawnKeys = append(drawnKeys, key)
			shouldFail := failDebugOff
			mu.Unlock()
			if shouldFail {
				return nil, rpcCallMetric{}, errors.New("game_error: debug_lines_off")
			}
			return map[string]any{"ok": true}, rpcCallMetric{OK: true}, nil
		case "clear_lines":
			return map[string]any{"ok": true}, rpcCallMetric{OK: true}, nil
		default:
			return map[string]any{}, rpcCallMetric{OK: true}, nil
		}
	}

	res, err := c.HighlightRadarTarget("Pilot01", "9007199254740999001", "1", "#facc15", 15)
	if err != nil {
		t.Fatalf("HighlightRadarTarget failed: %v", err)
	}
	if res.LinesDrawn != 13 {
		t.Fatalf("expected 13 lines drawn, got %d", res.LinesDrawn)
	}
	if len(drawnKeys) != 13 || drawnKeys[0] != "gr_radar:1:ptr" {
		t.Fatalf("expected ptr drawn first and 13 total keys, got len=%d first=%q", len(drawnKeys), drawnKeys[0])
	}

	// Now simulate debug_lines_off: must abort on the very first draw_line call.
	mu.Lock()
	drawnKeys = nil
	failDebugOff = true
	mu.Unlock()
	_, err = c.HighlightRadarTarget("Pilot01", "9007199254740999001", "1", "#facc15", 15)
	if !errors.Is(err, ErrDebugLinesOff) {
		t.Fatalf("expected ErrDebugLinesOff, got %v", err)
	}
	if len(drawnKeys) != 1 {
		t.Fatalf("expected fail-fast after 1 draw_line RPC, got %d", len(drawnKeys))
	}

	if err := c.ClearRadarLines("Pilot01"); err != nil {
		t.Fatalf("ClearRadarLines failed: %v", err)
	}
}
