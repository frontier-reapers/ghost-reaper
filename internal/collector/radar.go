package collector

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultRadarDistance      = 250_000.0
	MinRadarDistance          = 1_000.0
	MaxRadarDistance          = 5_000_000.0
	DefaultRadarMaxDirections = 40
	MaxRadarMaxDirections     = 100
	DefaultHighlightSeconds   = 20.0
	MinHighlightSeconds       = 0.05
	MaxHighlightSeconds       = 30.0
	DefaultHighlightColor     = "#ff4700"
	radarWorkerConcurrency    = 4
)

var (
	// ErrDebugLinesOff indicates the game client's "Let programs draw debug lines" setting is disabled.
	ErrDebugLinesOff = errors.New("debug_lines_off")
	// ErrNotInSpace indicates the character has no ship ball in space.
	ErrNotInSpace = errors.New("not_in_space")
	// ErrUnknownObject indicates the target ball_id is no longer in range or resolved.
	ErrUnknownObject = errors.New("unknown_object")
)

// RadarScanOptions configures a spatial radar sweep around a character's ship.
type RadarScanOptions struct {
	Distance          float64
	SkipAsteroids     bool
	IncludeDirections bool
	MaxDirections     int
}

// RadarContact describes a nearby object enriched with optional ship-relative direction and hostility.
type RadarContact struct {
	BallID         string     `json:"ball_id"`
	ItemID         string     `json:"item_id,omitempty"`
	Name           string     `json:"name"`
	TypeID         string     `json:"type_id,omitempty"`
	TypeName       string     `json:"type_name,omitempty"`
	GroupID        string     `json:"group_id,omitempty"`
	GroupName      string     `json:"group_name,omitempty"`
	CategoryID     string     `json:"category_id,omitempty"`
	CategoryName   string     `json:"category_name,omitempty"`
	OwnerName      string     `json:"owner_name,omitempty"`
	Distance       float64    `json:"distance"`
	CentreDistance float64    `json:"centre_distance,omitempty"`
	Emptied        bool       `json:"emptied,omitempty"`
	Static         bool       `json:"static,omitempty"`
	Resolved       bool       `json:"resolved"`
	Category       string     `json:"category"`
	Hostile        bool       `json:"hostile,omitempty"`
	AttackingMe    bool       `json:"attacking_me,omitempty"`
	HasDirection   bool       `json:"has_direction"`
	Direction      [3]float64 `json:"direction,omitempty"`
	Ahead          float64    `json:"ahead"`
	Right          float64    `json:"right"`
	Up             float64    `json:"up"`
	AngleOffNose   float64    `json:"angle_off_nose"`
}

// RadarScanResult holds the full snapshot of a single radar sweep.
type RadarScanResult struct {
	Character       string         `json:"character"`
	ScannedAt       string         `json:"scanned_at"`
	RangeMeters     float64        `json:"range_meters"`
	Truncated       bool           `json:"truncated"`
	ShipPosition    [3]float64     `json:"ship_position"`
	ShipRadius      float64        `json:"ship_radius"`
	ShipSpeed       float64        `json:"ship_speed"`
	HasShipPosition bool           `json:"has_ship_position"`
	Contacts        []RadarContact `json:"contacts"`
	Counts          map[string]int `json:"counts"`
}

// DebugLineSpec describes a single Ghost Protocol draw_line call.
type DebugLineSpec struct {
	X1      float64 `json:"x1"`
	Y1      float64 `json:"y1"`
	Z1      float64 `json:"z1"`
	X2      float64 `json:"x2"`
	Y2      float64 `json:"y2"`
	Z2      float64 `json:"z2"`
	Color   string  `json:"color"`
	Width   float64 `json:"width"`
	Seconds float64 `json:"seconds"`
	Key     string  `json:"key"`
}

// RadarHighlightResult summarizes the 3D wireframe box and pointer line drawn for a target.
type RadarHighlightResult struct {
	Character       string     `json:"character"`
	BallID          string     `json:"ball_id"`
	Slot            string     `json:"slot"`
	Color           string     `json:"color"`
	Seconds         float64    `json:"seconds"`
	LinesDrawn      int        `json:"lines_drawn"`
	TargetCenter    [3]float64 `json:"target_center"`
	BoxHalfExtent   float64    `json:"box_half_extent"`
	CentreDistance  float64    `json:"centre_distance"`
	SurfaceDistance float64    `json:"surface_distance"`
}

// BuildHighlightLines computes 13 debug lines: 1 pointer line (index 0, drawn first so
// debug_lines_off aborts on the first RPC) followed by 12 edges of an axis-aligned 3D
// wireframe box surrounding the target center.
func BuildHighlightLines(
	shipPos [3]float64,
	shipRadius float64,
	dirVec [3]float64,
	centreDist, surfaceDist float64,
	slot, color string,
	seconds float64,
) (lines []DebugLineSpec, targetCenter [3]float64, halfExtent float64) {
	if shipRadius <= 0 || math.IsNaN(shipRadius) || math.IsInf(shipRadius, 0) {
		shipRadius = 50.0
	}
	if surfaceDist < 0 || math.IsNaN(surfaceDist) || math.IsInf(surfaceDist, 0) {
		surfaceDist = 0
	}
	if centreDist <= 0 || math.IsNaN(centreDist) || math.IsInf(centreDist, 0) {
		centreDist = surfaceDist + shipRadius
	}

	dx, dy, dz := dirVec[0], dirVec[1], dirVec[2]
	norm := math.Sqrt(dx*dx + dy*dy + dz*dz)
	if norm < 1e-9 || math.IsNaN(norm) || math.IsInf(norm, 0) {
		dx, dy, dz = 0, 0, 1
	} else {
		dx, dy, dz = dx/norm, dy/norm, dz/norm
	}

	if seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		seconds = DefaultHighlightSeconds
	}
	if seconds < MinHighlightSeconds {
		seconds = MinHighlightSeconds
	} else if seconds > MaxHighlightSeconds {
		seconds = MaxHighlightSeconds
	}

	color = strings.TrimSpace(color)
	if color == "" {
		color = DefaultHighlightColor
	}
	slot = strings.TrimSpace(slot)
	if slot == "" {
		slot = "0"
	}

	targetCenter = [3]float64{
		shipPos[0] + centreDist*dx,
		shipPos[1] + centreDist*dy,
		shipPos[2] + centreDist*dz,
	}

	targetRadius := math.Max(10.0, centreDist-surfaceDist-shipRadius)
	angularHalf := math.Min(centreDist*0.015, 2500.0)
	halfExtent = math.Max(20.0, math.Max(targetRadius*1.15, angularHalf))
	if centreDist > 0 {
		maxHalf := math.Max(10.0, centreDist*0.45)
		if halfExtent > maxHalf {
			halfExtent = maxHalf
		}
	}

	startOff := math.Min(shipRadius+15.0, centreDist*0.20)
	endOff := math.Min(halfExtent*1.05, centreDist*0.45)
	var ptrStart, ptrEnd [3]float64
	if centreDist <= startOff+endOff+1.0 {
		ptrStart = [3]float64{
			shipPos[0] + 0.1*centreDist*dx,
			shipPos[1] + 0.1*centreDist*dy,
			shipPos[2] + 0.1*centreDist*dz,
		}
		ptrEnd = targetCenter
	} else {
		ptrStart = [3]float64{
			shipPos[0] + startOff*dx,
			shipPos[1] + startOff*dy,
			shipPos[2] + startOff*dz,
		}
		ptrEnd = [3]float64{
			targetCenter[0] - endOff*dx,
			targetCenter[1] - endOff*dy,
			targetCenter[2] - endOff*dz,
		}
	}

	lines = make([]DebugLineSpec, 0, 13)
	// Line 0: pointer from ship toward the target box.
	lines = append(lines, DebugLineSpec{
		X1: ptrStart[0], Y1: ptrStart[1], Z1: ptrStart[2],
		X2: ptrEnd[0], Y2: ptrEnd[1], Z2: ptrEnd[2],
		Color:   color,
		Width:   3.0,
		Seconds: seconds,
		Key:     fmt.Sprintf("gr_radar:%s:ptr", slot),
	})

	cx, cy, cz := targetCenter[0], targetCenter[1], targetCenter[2]
	h := halfExtent
	corners := [8][3]float64{
		{cx - h, cy - h, cz - h}, // 0: bottom-back-left
		{cx + h, cy - h, cz - h}, // 1: bottom-back-right
		{cx + h, cy - h, cz + h}, // 2: bottom-front-right
		{cx - h, cy - h, cz + h}, // 3: bottom-front-left
		{cx - h, cy + h, cz - h}, // 4: top-back-left
		{cx + h, cy + h, cz - h}, // 5: top-back-right
		{cx + h, cy + h, cz + h}, // 6: top-front-right
		{cx - h, cy + h, cz + h}, // 7: top-front-left
	}
	edges := [12][2]int{
		// Bottom face
		{0, 1}, {1, 2}, {2, 3}, {3, 0},
		// Top face
		{4, 5}, {5, 6}, {6, 7}, {7, 4},
		// Vertical pillars
		{0, 4}, {1, 5}, {2, 6}, {3, 7},
	}
	for i, e := range edges {
		a, b := corners[e[0]], corners[e[1]]
		lines = append(lines, DebugLineSpec{
			X1: a[0], Y1: a[1], Z1: a[2],
			X2: b[0], Y2: b[1], Z2: b[2],
			Color:   color,
			Width:   2.5,
			Seconds: seconds,
			Key:     fmt.Sprintf("gr_radar:%s:e%d", slot, i),
		})
	}
	return lines, targetCenter, halfExtent
}

// ScanRadar executes a nearby object sweep, merges ship hostility from list_ships,
// and optionally fetches ship-relative directions via get_direction.
func (c *Collector) ScanRadar(character string, opts RadarScanOptions) (*RadarScanResult, error) {
	character = strings.TrimSpace(character)
	if character == "" {
		return nil, fmt.Errorf("character is required")
	}
	if opts.Distance <= 0 {
		opts.Distance = DefaultRadarDistance
	}
	if opts.Distance < MinRadarDistance {
		opts.Distance = MinRadarDistance
	} else if opts.Distance > MaxRadarDistance {
		opts.Distance = MaxRadarDistance
	}
	if opts.MaxDirections == 0 && opts.IncludeDirections {
		opts.MaxDirections = DefaultRadarMaxDirections
	}
	if opts.MaxDirections < 0 {
		opts.MaxDirections = 0
	} else if opts.MaxDirections > MaxRadarMaxDirections {
		opts.MaxDirections = MaxRadarMaxDirections
	}

	program := c.ProgramForCharacter(character)

	shipState, err := c.callCommandWithArgs(character, program, "get_ship_state", map[string]any{})
	if err != nil {
		return nil, wrapRadarError(err)
	}

	nearbyArgs := map[string]any{
		"distance": opts.Distance,
	}
	if opts.SkipAsteroids {
		nearbyArgs["skip_category_ids"] = []int{25}
	}
	nearbyRes, err := c.callCommandWithArgs(character, program, "list_nearby", nearbyArgs)
	if err != nil {
		return nil, wrapRadarError(err)
	}

	// Best-effort hostility enrichment from list_ships.
	shipInfoByBall, shipInfoByItem := map[string]shipMeta{}, map[string]shipMeta{}
	if shipsRes, shipErr := c.callCommandWithArgs(character, program, "list_ships", map[string]any{}); shipErr == nil && shipsRes != nil {
		shipInfoByBall, shipInfoByItem = indexListShips(shipsRes)
	}

	res := &RadarScanResult{
		Character:   character,
		ScannedAt:   c.nowTime().UTC().Format(time.RFC3339),
		RangeMeters: opts.Distance,
		Counts:      map[string]int{},
	}

	if pos := extractPosition(shipState); pos != nil {
		res.ShipPosition = *pos
		res.HasShipPosition = true
	}
	if r, ok := toFloat(shipState["ship_radius"]); ok && r > 0 {
		res.ShipRadius = r
	} else if r, ok := toFloat(shipState["radius"]); ok && r > 0 {
		res.ShipRadius = r
	}
	if sp, ok := toFloat(shipState["speed"]); ok {
		res.ShipSpeed = sp
	}

	if trunc, ok := nearbyRes["truncated"].(bool); ok {
		res.Truncated = trunc
	}

	rawObjs := extractNearbyObjects(nearbyRes)
	contacts := make([]RadarContact, 0, len(rawObjs))
	for _, m := range rawObjs {
		ballID := formatExactID(m["ball_id"])
		if ballID == "" {
			continue
		}
		itemID := formatExactID(m["item_id"])
		name := firstNonEmpty(asCleanString(m["name"]), asCleanString(m["type_name"]), asCleanString(m["group_name"]), ballID)
		typeID := formatExactID(m["type_id"])
		typeName := asCleanString(m["type_name"])
		groupID := formatExactID(m["group_id"])
		groupName := asCleanString(m["group_name"])
		catID := formatExactID(m["category_id"])
		catName := asCleanString(m["category_name"])
		ownerName := asCleanString(m["owner_name"])
		if ownerName == "" {
			ownerName = asCleanString(m["owner"])
		}
		dist, _ := toFloat(m["distance"])
		if dist < 0 {
			dist = 0
		}
		emptied, _ := m["emptied"].(bool)
		isStatic, _ := m["static"].(bool)
		resolved := typeID != "" || typeName != "" || catID != "" || catName != ""

		var meta shipMeta
		if sm, ok := shipInfoByBall[ballID]; ok {
			meta = sm
		} else if itemID != "" {
			if sm, ok := shipInfoByItem[itemID]; ok {
				meta = sm
			}
		}
		if ownerName == "" && meta.OwnerName != "" {
			ownerName = meta.OwnerName
		}

		contact := RadarContact{
			BallID:       ballID,
			ItemID:       itemID,
			Name:         name,
			TypeID:       typeID,
			TypeName:     typeName,
			GroupID:      groupID,
			GroupName:    groupName,
			CategoryID:   catID,
			CategoryName: catName,
			OwnerName:    ownerName,
			Distance:     dist,
			Emptied:      emptied,
			Static:       isStatic,
			Resolved:     resolved,
			Hostile:      meta.Hostile,
			AttackingMe:  meta.AttackingMe,
		}
		contact.Category = classifyRadarContact(contact)
		contacts = append(contacts, contact)
	}

	sort.Slice(contacts, func(i, j int) bool {
		if contacts[i].Distance != contacts[j].Distance {
			return contacts[i].Distance < contacts[j].Distance
		}
		return contacts[i].BallID < contacts[j].BallID
	})

	if opts.IncludeDirections && opts.MaxDirections > 0 && len(contacts) > 0 {
		limit := len(contacts)
		if limit > opts.MaxDirections {
			limit = opts.MaxDirections
		}
		jobs := make(chan int, limit)
		for i := 0; i < limit; i++ {
			jobs <- i
		}
		close(jobs)

		workers := radarWorkerConcurrency
		if workers > limit {
			workers = limit
		}
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range jobs {
					ballID := contacts[idx].BallID
					dirRes, dErr := c.callCommandWithArgs(character, program, "get_direction", map[string]any{
						"ball_id": ballID,
					})
					if dErr != nil || dirRes == nil {
						continue
					}
					applyDirection(&contacts[idx], dirRes)
				}
			}()
		}
		wg.Wait()
	}

	res.Counts["total"] = len(contacts)
	for _, ct := range contacts {
		res.Counts[ct.Category]++
	}
	res.Contacts = contacts
	return res, nil
}

// HighlightRadarTarget fetches fresh ship position and target direction, computes a 13-line
// 3D wireframe box + pointer line, and draws it via Ghost Protocol draw_line.
// Line 0 (the pointer) is drawn synchronously first so debug_lines_off aborts on the first RPC.
func (c *Collector) HighlightRadarTarget(character, ballID, slot, color string, seconds float64) (*RadarHighlightResult, error) {
	character = strings.TrimSpace(character)
	if character == "" {
		return nil, fmt.Errorf("character is required")
	}
	ballID = strings.TrimSpace(ballID)
	if ballID == "" {
		return nil, fmt.Errorf("ball_id is required")
	}

	program := c.ProgramForCharacter(character)

	shipState, err := c.callCommandWithArgs(character, program, "get_ship_state", map[string]any{})
	if err != nil {
		return nil, wrapRadarError(err)
	}
	shipPosPtr := extractPosition(shipState)
	if shipPosPtr == nil {
		return nil, fmt.Errorf("%w: ship position unavailable", ErrNotInSpace)
	}
	shipRadius := 50.0
	if r, ok := toFloat(shipState["ship_radius"]); ok && r > 0 {
		shipRadius = r
	} else if r, ok := toFloat(shipState["radius"]); ok && r > 0 {
		shipRadius = r
	}

	dirRes, err := c.callCommandWithArgs(character, program, "get_direction", map[string]any{
		"ball_id": ballID,
	})
	if err != nil {
		return nil, wrapRadarError(err)
	}
	dirVec, ok := extractDirectionVector(dirRes)
	if !ok {
		return nil, fmt.Errorf("get_direction missing direction vector")
	}
	surfaceDist, _ := toFloat(dirRes["distance"])
	centreDist, ok := toFloat(dirRes["centre_distance"])
	if !ok || centreDist <= 0 {
		if cd, okAlt := toFloat(dirRes["center_distance"]); okAlt && cd > 0 {
			centreDist = cd
		} else {
			centreDist = surfaceDist + shipRadius
		}
	}

	lines, targetCenter, halfExtent := BuildHighlightLines(
		*shipPosPtr,
		shipRadius,
		dirVec,
		centreDist,
		surfaceDist,
		slot,
		color,
		seconds,
	)

	// Draw pointer line first synchronously to fail fast on debug_lines_off.
	if _, err := c.drawRadarLine(character, program, lines[0]); err != nil {
		return nil, wrapRadarError(err)
	}

	// Draw remaining 12 box edges with bounded concurrency and early abort on error.
	var (
		firstErr error
		errMu    sync.Mutex
		drawn    = 1
		drawnMu  sync.Mutex
	)
	jobs := make(chan DebugLineSpec, len(lines)-1)
	for _, spec := range lines[1:] {
		jobs <- spec
	}
	close(jobs)

	var wg sync.WaitGroup
	for w := 0; w < radarWorkerConcurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for spec := range jobs {
				errMu.Lock()
				aborted := firstErr != nil
				errMu.Unlock()
				if aborted {
					return
				}
				if _, dErr := c.drawRadarLine(character, program, spec); dErr != nil {
					wrapped := wrapRadarError(dErr)
					errMu.Lock()
					if firstErr == nil {
						firstErr = wrapped
					}
					errMu.Unlock()
					return
				}
				drawnMu.Lock()
				drawn++
				drawnMu.Unlock()
			}
		}()
	}
	wg.Wait()

	if firstErr != nil {
		return nil, firstErr
	}

	return &RadarHighlightResult{
		Character:       character,
		BallID:          ballID,
		Slot:            strings.TrimSpace(defaultString(slot, "0")),
		Color:           lines[0].Color,
		Seconds:         lines[0].Seconds,
		LinesDrawn:      drawn,
		TargetCenter:    targetCenter,
		BoxHalfExtent:   halfExtent,
		CentreDistance:  centreDist,
		SurfaceDistance: surfaceDist,
	}, nil
}

// ClearRadarLines removes all debug lines drawn by this Ghost Protocol program on the client.
func (c *Collector) ClearRadarLines(character string) error {
	character = strings.TrimSpace(character)
	if character == "" {
		return fmt.Errorf("character is required")
	}
	program := c.ProgramForCharacter(character)
	_, err := c.callCommandWithArgs(character, program, "clear_lines", map[string]any{})
	return wrapRadarError(err)
}

func (c *Collector) drawRadarLine(character, program string, spec DebugLineSpec) (map[string]any, error) {
	return c.callCommandWithArgs(character, program, "draw_line", map[string]any{
		"x1":      spec.X1,
		"y1":      spec.Y1,
		"z1":      spec.Z1,
		"x2":      spec.X2,
		"y2":      spec.Y2,
		"z2":      spec.Z2,
		"color":   spec.Color,
		"width":   spec.Width,
		"seconds": spec.Seconds,
		"key":     spec.Key,
	})
}

func wrapRadarError(err error) error {
	if err == nil {
		return nil
	}
	low := strings.ToLower(err.Error())
	switch {
	case strings.Contains(low, "debug_lines_off") || strings.Contains(low, "debug lines"):
		return fmt.Errorf("%w: %v", ErrDebugLinesOff, err)
	case strings.Contains(low, "not_in_space") || strings.Contains(low, "not in space"):
		return fmt.Errorf("%w: %v", ErrNotInSpace, err)
	case strings.Contains(low, "unknown_object") || strings.Contains(low, "unknown object"):
		return fmt.Errorf("%w: %v", ErrUnknownObject, err)
	default:
		return err
	}
}

type shipMeta struct {
	Hostile     bool
	AttackingMe bool
	OwnerName   string
}

func indexListShips(res map[string]any) (byBall, byItem map[string]shipMeta) {
	byBall = map[string]shipMeta{}
	byItem = map[string]shipMeta{}
	list, ok := res["ships"].([]any)
	if !ok {
		return byBall, byItem
	}
	for _, raw := range list {
		sm, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		meta := shipMeta{
			OwnerName: asCleanString(sm["owner_name"]),
		}
		if meta.OwnerName == "" {
			meta.OwnerName = asCleanString(sm["owner"])
		}
		if v, ok := sm["attacking_me"].(bool); ok && v {
			meta.AttackingMe = true
			meta.Hostile = true
		}
		if v, ok := sm["hostile"].(bool); ok && v {
			meta.Hostile = true
		}
		if v, ok := sm["is_hostile"].(bool); ok && v {
			meta.Hostile = true
		}
		if v, ok := sm["npc"].(bool); ok && v && !meta.Hostile {
			// Leave neutral/friendly NPC classification to explicit hostile/attacking_me flags unless flagged.
			_ = v
		}
		if bid := formatExactID(sm["ball_id"]); bid != "" {
			byBall[bid] = meta
		}
		if iid := formatExactID(sm["item_id"]); iid != "" {
			byItem[iid] = meta
		}
	}
	return byBall, byItem
}

func extractNearbyObjects(res map[string]any) []map[string]any {
	if res == nil {
		return nil
	}
	var rawList []any
	if list, ok := res["objects"].([]any); ok {
		rawList = list
	} else if list, ok := res["items"].([]any); ok {
		rawList = list
	}
	out := make([]map[string]any, 0, len(rawList))
	for _, entry := range rawList {
		if m, ok := entry.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func applyDirection(contact *RadarContact, dirRes map[string]any) {
	if contact == nil || dirRes == nil {
		return
	}
	if vec, ok := extractDirectionVector(dirRes); ok {
		contact.Direction = vec
		contact.HasDirection = true
	}
	if cd, ok := toFloat(dirRes["centre_distance"]); ok && cd > 0 {
		contact.CentreDistance = cd
	} else if cd, ok := toFloat(dirRes["center_distance"]); ok && cd > 0 {
		contact.CentreDistance = cd
	}
	if d, ok := toFloat(dirRes["distance"]); ok && d >= 0 && contact.Distance == 0 {
		contact.Distance = d
	}

	// Ship-frame coordinates may sit at top level or under ship_frame / ship / frame.
	frame := dirRes
	for _, key := range []string{"ship_frame", "ship", "frame"} {
		if sub, ok := dirRes[key].(map[string]any); ok {
			frame = sub
			break
		}
	}
	if ahead, ok := toFloat(frame["ahead"]); ok {
		contact.Ahead = ahead
		contact.HasDirection = true
	}
	if right, ok := toFloat(frame["right"]); ok {
		contact.Right = right
		contact.HasDirection = true
	}
	if up, ok := toFloat(frame["up"]); ok {
		contact.Up = up
		contact.HasDirection = true
	}
	if ang, ok := toFloat(dirRes["angle_off_nose"]); ok {
		contact.AngleOffNose = ang
	} else if ang, ok := toFloat(dirRes["angle_deg"]); ok {
		contact.AngleOffNose = ang
	}
}

func extractDirectionVector(dirRes map[string]any) ([3]float64, bool) {
	for _, key := range []string{"direction", "world", "unit_vector"} {
		raw, exists := dirRes[key]
		if !exists {
			continue
		}
		switch v := raw.(type) {
		case []any:
			if len(v) == 3 {
				x, okX := toFloat(v[0])
				y, okY := toFloat(v[1])
				z, okZ := toFloat(v[2])
				if okX && okY && okZ {
					return [3]float64{x, y, z}, true
				}
			}
		case map[string]any:
			x, okX := toFloat(v["x"])
			y, okY := toFloat(v["y"])
			z, okZ := toFloat(v["z"])
			if okX && okY && okZ {
				return [3]float64{x, y, z}, true
			}
		}
	}
	return [3]float64{}, false
}

func classifyRadarContact(c RadarContact) string {
	if c.Hostile || c.AttackingMe {
		return "hostile"
	}
	text := strings.ToLower(strings.Join([]string{c.CategoryName, c.GroupName, c.TypeName, c.Name}, " "))
	if strings.Contains(text, "rift") || strings.Contains(text, "wormhole") || strings.Contains(text, "fault") {
		return "rift"
	}
	if c.GroupID == "12" || strings.Contains(text, "wreck") || strings.Contains(text, "container") || strings.Contains(text, "cargo") {
		return "container"
	}
	switch c.CategoryID {
	case "6":
		return "ship"
	case "25":
		return "asteroid"
	case "22", "23", "65":
		return "structure"
	}
	if strings.Contains(text, "asteroid") || strings.Contains(text, "rock") || strings.Contains(text, "ice") {
		return "asteroid"
	}
	if strings.Contains(text, "assembly") || strings.Contains(text, "structure") || strings.Contains(text, "dock") || strings.Contains(text, "gate") || strings.Contains(text, "station") || strings.Contains(text, "relay") {
		return "structure"
	}
	if strings.Contains(text, "ship") {
		return "ship"
	}
	if c.CategoryID == "2" || strings.Contains(text, "planet") || strings.Contains(text, "moon") || strings.Contains(text, "star") || strings.Contains(text, "sun") {
		return "celestial"
	}
	return "other"
}

// formatExactID converts an ID field to an exact decimal string without float64 precision loss.
func formatExactID(v any) string {
	if v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case json.Number:
		return strings.TrimSpace(t.String())
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case uint64:
		return strconv.FormatUint(t, 10)
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return ""
		}
		return strconv.FormatInt(int64(t), 10)
	default:
		s := strings.TrimSpace(fmt.Sprintf("%v", v))
		if s == "<nil>" {
			return ""
		}
		return s
	}
}

func asCleanString(v any) string {
	if v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

func defaultString(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
