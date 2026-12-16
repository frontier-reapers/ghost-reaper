package runner

import (
	"encoding/json"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"
)

// TokenUsage captures normalized token counts from a CLI step or turn summary.
type TokenUsage struct {
	InputTokens    int64 `json:"input_tokens"`
	OutputTokens   int64 `json:"output_tokens"`
	CachedTokens   int64 `json:"cached_tokens"`
	ThinkingTokens int64 `json:"thinking_tokens,omitempty"`
	Cumulative     bool  `json:"-"`
}

// StreamEvent is the unified NDJSON event shape streamed to the web UI.
type StreamEvent struct {
	Seq         int64           `json:"seq"`
	At          string          `json:"at"`
	Kind        string          `json:"kind"` // status | text | thinking | tool_start | tool_end | result | error | stderr | user_reply | raw
	Delta       bool            `json:"delta,omitempty"`
	Text        string          `json:"text,omitempty"`
	Summary     string          `json:"summary,omitempty"`
	StepIndex   *int            `json:"step_index,omitempty"`
	DurationSec float64         `json:"duration_seconds,omitempty"`
	ToolName    string          `json:"tool_name,omitempty"`
	ToolID      string          `json:"tool_id,omitempty"`
	ToolArgs    any             `json:"tool_args,omitempty"`
	IsError     bool            `json:"is_error,omitempty"`
	SessionID   string          `json:"session_id,omitempty"`
	Model       string          `json:"model,omitempty"`
	Usage       *TokenUsage     `json:"usage,omitempty"`
	Raw         json.RawMessage `json:"raw,omitempty"`
}

func nowUTC() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func strField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}

func boolField(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	b, _ := m[key].(bool)
	return b
}

func mapField(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	sub, _ := m[key].(map[string]any)
	return sub
}

func sliceField(m map[string]any, key string) []any {
	if m == nil {
		return nil
	}
	arr, _ := m[key].([]any)
	return arr
}

func floatField(m map[string]any, key string) float64 {
	if m == nil {
		return 0
	}
	switch v := m[key].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case json.Number:
		if f, err := v.Float64(); err == nil {
			return f
		}
	}
	return 0
}

func intPtrField(m map[string]any, key string) *int {
	if m == nil {
		return nil
	}
	switch v := m[key].(type) {
	case float64:
		i := int(v)
		return &i
	case int:
		i := v
		return &i
	case int64:
		i := int(v)
		return &i
	case json.Number:
		if i, err := v.Int64(); err == nil {
			iv := int(i)
			return &iv
		}
	}
	return nil
}

func formatIntCommas(n int64) string {
	s := strconv.FormatInt(n, 10)
	if len(s) <= 3 {
		return s
	}
	var out []byte
	rem := len(s) % 3
	if rem > 0 {
		out = append(out, s[:rem]...)
	}
	for i := rem; i < len(s); i += 3 {
		if len(out) > 0 {
			out = append(out, ',')
		}
		out = append(out, s[i:i+3]...)
	}
	return string(out)
}

func firstInt64(m map[string]any, keys ...string) int64 {
	if m == nil {
		return 0
	}
	for _, k := range keys {
		if v, exists := m[k]; exists && v != nil {
			switch t := v.(type) {
			case float64:
				if t > 0 {
					return int64(t)
				}
			case int:
				if t > 0 {
					return int64(t)
				}
			case int64:
				if t > 0 {
					return t
				}
			case json.Number:
				if i, err := t.Int64(); err == nil && i > 0 {
					return i
				}
				if f, err := t.Float64(); err == nil && f > 0 {
					return int64(f)
				}
			}
		}
	}
	return 0
}

func extractUsage(m map[string]any, cumulative bool) *TokenUsage {
	if m == nil {
		return nil
	}
	inTok := firstInt64(m, "input_tokens", "prompt_tokens", "prompt", "input")
	outTok := firstInt64(m, "output_tokens", "completion_tokens", "completion", "output")
	cachedTok := firstInt64(m, "cache_read_tokens", "cache_read_input_tokens", "cached_input_tokens", "cached_tokens", "cacheRead", "cached")
	thinkTok := firstInt64(m, "thinking_tokens", "reasoning_output_tokens", "reasoning_tokens")
	if inTok == 0 && outTok == 0 && cachedTok == 0 && thinkTok == 0 {
		return nil
	}
	return &TokenUsage{
		InputTokens:    inTok,
		OutputTokens:   outTok,
		CachedTokens:   cachedTok,
		ThinkingTokens: thinkTok,
		Cumulative:     cumulative,
	}
}

func formatUsageStruct(u *TokenUsage) string {
	if u == nil {
		return ""
	}
	var parts []string
	if u.InputTokens > 0 {
		parts = append(parts, formatIntCommas(u.InputTokens)+" in")
	}
	if u.OutputTokens > 0 {
		parts = append(parts, formatIntCommas(u.OutputTokens)+" out")
	}
	if u.ThinkingTokens > 0 {
		parts = append(parts, formatIntCommas(u.ThinkingTokens)+" think")
	}
	if u.CachedTokens > 0 {
		parts = append(parts, formatIntCommas(u.CachedTokens)+" cached")
	}
	return strings.Join(parts, " / ")
}

func formatUsage(usage map[string]any) string {
	if usage == nil {
		return ""
	}
	if u := extractUsage(usage, false); u != nil {
		return formatUsageStruct(u)
	}
	if totalTok := firstInt64(usage, "total_tokens"); totalTok > 0 {
		return formatIntCommas(totalTok) + " tokens"
	}
	return ""
}

func summarizeToolCall(toolName string, params any) string {
	pm, ok := params.(map[string]any)
	if !ok || len(pm) == 0 {
		return ""
	}
	switch toolName {
	case "read_file", "view_file", "write_file", "write_to_file", "edit_file", "replace_file_content", "multi_replace_file_content":
		for _, k := range []string{"Path", "path", "file", "file_path", "TargetFile"} {
			if p := strField(pm, k); p != "" {
				return path.Base(strings.ReplaceAll(p, "\\", "/"))
			}
		}
	case "run_command", "bash", "powershell":
		for _, k := range []string{"CommandLine", "command", "cmd"} {
			if cmd := strField(pm, k); cmd != "" {
				first := strings.TrimSpace(strings.Split(cmd, "\n")[0])
				if len(first) > 90 {
					return first[:87] + "..."
				}
				return first
			}
		}
	case "update_focus":
		if f := strings.TrimSpace(strField(pm, "focus")); f != "" {
			if len(f) > 120 {
				return f[:117] + "..."
			}
			return f
		}
	case "update_steps":
		steps := sliceField(pm, "steps")
		if len(steps) > 0 {
			doneCount := 0
			activeTitle := ""
			for _, item := range steps {
				sm, ok := item.(map[string]any)
				if !ok {
					continue
				}
				st := strField(sm, "status")
				if st == "done" {
					doneCount++
				} else if st == "in_progress" && activeTitle == "" {
					activeTitle = strField(sm, "title")
				}
			}
			suffix := fmt.Sprintf("%d/%d done", doneCount, len(steps))
			if activeTitle != "" {
				out := fmt.Sprintf("%s (%s)", activeTitle, suffix)
				if len(out) > 90 {
					return out[:87] + "..."
				}
				return out
			}
			return suffix
		}
	case "schedule":
		timing := ""
		if d := floatField(pm, "DurationSeconds"); d > 0 {
			timing = fmt.Sprintf("%.0fs", d)
		} else if cron := strField(pm, "CronExpression"); cron != "" {
			timing = cron
		}
		prompt := strings.TrimSpace(strings.Split(strField(pm, "Prompt"), "\n")[0])
		if timing != "" && prompt != "" {
			out := timing + " — " + prompt
			if len(out) > 90 {
				return out[:87] + "..."
			}
			return out
		}
		if timing != "" {
			return timing
		}
		if prompt != "" {
			if len(prompt) > 90 {
				return prompt[:87] + "..."
			}
			return prompt
		}
	case "call_mcp_tool":
		srv := strField(pm, "ServerName")
		tool := strField(pm, "ToolName")
		if srv != "" && tool != "" {
			if args, ok := pm["Arguments"].(map[string]any); ok {
				if cmdName := strField(args, "name"); cmdName != "" {
					return fmt.Sprintf("%s/%s (%s)", srv, tool, cmdName)
				}
				if ch := strField(args, "character"); ch != "" {
					return fmt.Sprintf("%s/%s (%s)", srv, tool, ch)
				}
				if hint := summarizeMCPArgs(args); hint != "" {
					return fmt.Sprintf("%s/%s (%s)", srv, tool, hint)
				}
			}
			return srv + "/" + tool
		}
	}
	for _, k := range []string{"query", "url", "Path", "path", "name", "tool_name"} {
		if v := strField(pm, k); v != "" {
			if len(v) > 80 {
				return v[:77] + "..."
			}
			return v
		}
	}
	return ""
}

func isEVEFrontierMCPServer(serverName string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(serverName))
	return trimmed == "" || trimmed == ManagedEVEMCPName || trimmed == agyMCPPluginName+"_"+ManagedEVEMCPName
}

// summarizeMCPActivity translates common eve-frontier MCP tool invocations into concise,
// human-readable activity phrases suitable for fallback live runner status display.
func summarizeMCPActivity(toolName string, params any) string {
	pm, ok := params.(map[string]any)
	if !ok {
		return ""
	}
	mcpTool := ""
	switch toolName {
	case "call_mcp_tool":
		srv := strField(pm, "ServerName")
		if !isEVEFrontierMCPServer(srv) {
			return ""
		}
		mcpTool = strField(pm, "ToolName")
		if mcpTool == "call_command" {
			if args, ok := pm["Arguments"].(map[string]any); ok {
				if cmd := strField(args, "name"); cmd != "" {
					mcpTool = cmd
				}
			}
		}
	default:
		mcpTool = toolName
	}
	low := strings.ToLower(strings.TrimSpace(mcpTool))
	switch low {
	case "":
		return ""
	case "start_mining", "aim_mining", "get_rock_analysis", "get_beam_state":
		return "Mining asteroid"
	case "cast_plot", "cast_commit", "initiate_static_cast", "get_cast_quote":
		return "Plotting Cast jump"
	case "fly_to", "leap", "align_to", "approach", "orbit":
		return "Navigating in space"
	case "start_job", "collect_output", "list_recipes":
		return "Running industry job"
	case "directional_scan", "look_around", "list_signatures":
		return "Scanning space"
	case "dock", "take_from_dock":
		return "Docking / transferring cargo"
	case "list_objectives", "list_markers", "get_guidance":
		return "Reviewing objectives"
	case "plan_section", "construct_planned_section", "merge_section", "install_module", "install_exterior_module":
		return "Configuring assembly"
	default:
		return ""
	}
}

func summarizeMCPArgs(args map[string]any) string {
	type keyLabel struct {
		key   string
		short string
	}
	for _, kl := range []keyLabel{
		{"target_id", "target"},
		{"ball_id", "ball"},
		{"module_id", "mod"},
		{"item_id", "item"},
		{"recipe_id", "recipe"},
		{"view", "view"},
		{"solar_system_id", "sys"},
		{"system", "sys"},
	} {
		v, ok := args[kl.key]
		if !ok || v == nil {
			continue
		}
		var s string
		switch val := v.(type) {
		case string:
			s = strings.TrimSpace(val)
		case float64:
			if val == float64(int64(val)) {
				s = strconv.FormatInt(int64(val), 10)
			} else {
				s = strconv.FormatFloat(val, 'f', -1, 64)
			}
		case int:
			s = strconv.Itoa(val)
		case int64:
			s = strconv.FormatInt(val, 10)
		case json.Number:
			s = val.String()
		}
		if s != "" {
			out := kl.short + "=" + s
			if len(out) > 48 {
				out = out[:45] + "..."
			}
			return out
		}
	}
	return ""
}

func hasNonZeroCommandExit(outText string) bool {
	if outText == "" {
		return false
	}
	lines := strings.Split(outText, "\n")
	limit := len(lines)
	if limit > 3 {
		limit = 3
	}
	const prefix = "Command exited with code "
	for i := 0; i < limit; i++ {
		trimmed := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trimmed, prefix) {
			rest := strings.TrimPrefix(trimmed, prefix)
			rest = strings.TrimSuffix(rest, ".")
			if code, err := strconv.Atoi(strings.TrimSpace(rest)); err == nil && code != 0 {
				return true
			}
		}
	}
	return false
}

func anyText(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		var parts []string
		for _, item := range t {
			if s := anyText(item); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n")
	case map[string]any:
		if s := strField(t, "text"); s != "" {
			return s
		}
		if s := strField(t, "content"); s != "" {
			return s
		}
		if s := strField(t, "message"); s != "" {
			return s
		}
	}
	return ""
}

// NormalizeLine parses a single stdout line from a runner CLI into one or more StreamEvents.
func NormalizeLine(runnerID, line string) []StreamEvent {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return nil
	}
	ts := nowUTC()

	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil || obj == nil {
		return []StreamEvent{{
			At:   ts,
			Kind: "text",
			Text: line,
		}}
	}

	raw := json.RawMessage([]byte(trimmed))
	evType := strField(obj, "type")
	evName := strField(obj, "event")

	if evName != "" || (runnerID == "agy" && evType == "") {
		return normalizeAgy(obj, evName, ts, raw)
	}

	switch runnerID {
	case "codex":
		return normalizeCodex(obj, evType, ts, raw)
	case "pi":
		return normalizePi(obj, evType, ts, raw)
	case "opencode":
		return normalizeOpenCode(obj, evType, ts, raw)
	case "grok":
		return normalizeGrok(obj, evType, ts, raw)
	default: // claude, gemini share stream-json style shapes
		return normalizeStandardStreamJSON(obj, evType, ts, raw)
	}
}

func normalizeAgy(obj map[string]any, evName, ts string, raw json.RawMessage) []StreamEvent {
	switch evName {
	case "init":
		initObj := mapField(obj, "init")
		fullConvID := strField(obj, "conversation_id")
		convID := fullConvID
		if len(convID) > 8 {
			convID = convID[:8]
		}
		cwd := strField(initObj, "cwd")
		permMode := strField(initObj, "permission_mode")
		model := strField(initObj, "model")
		if model == "" {
			model = strField(obj, "model")
		}
		tools := sliceField(initObj, "tools")

		parts := []string{"Session initialized"}
		if model != "" {
			parts = append(parts, "model: "+model)
		}
		if permMode != "" {
			parts = append(parts, "mode: "+permMode)
		}
		if len(tools) > 0 {
			parts = append(parts, fmt.Sprintf("%d tools", len(tools)))
		}
		if convID != "" {
			parts = append(parts, "conv: "+convID)
		}
		return []StreamEvent{{
			At:        ts,
			Kind:      "status",
			Text:      strings.Join(parts, " · "),
			Summary:   cwd,
			SessionID: fullConvID,
			Model:     model,
			Raw:       raw,
		}}

	case "step_update":
		su := mapField(obj, "step_update")
		if su == nil {
			return []StreamEvent{{At: ts, Kind: "raw", Text: "step_update", Raw: raw}}
		}
		convID := strField(su, "conversation_id")
		if convID == "" {
			convID = strField(obj, "conversation_id")
		}
		stepIdx := intPtrField(su, "step_index")
		state := strings.ToUpper(strField(su, "state"))
		stepType := strField(su, "step_type")
		stepModel := strField(su, "model")
		if stepModel == "" {
			stepModel = strField(obj, "model")
		}
		dur := floatField(su, "duration_seconds")
		usage := mapField(su, "usage")
		stepUsage := extractUsage(usage, false)

		var out []StreamEvent
		if td := strField(su, "text_delta"); td != "" {
			out = append(out, StreamEvent{
				At:        ts,
				Kind:      "text",
				Delta:     true,
				Text:      td,
				StepIndex: stepIdx,
				Raw:       raw,
			})
		}
		if thd := strField(su, "thinking_delta"); thd != "" {
			out = append(out, StreamEvent{
				At:        ts,
				Kind:      "thinking",
				Delta:     true,
				Text:      thd,
				StepIndex: stepIdx,
				Raw:       raw,
			})
		}

		switch stepType {
		case "user_input":
			out = append(out, StreamEvent{
				At:        ts,
				Kind:      "status",
				StepIndex: stepIdx,
				Text:      "User prompt received",
				Raw:       raw,
			})
			return out

		case "system_message":
			out = append(out, StreamEvent{
				At:          ts,
				Kind:        "status",
				StepIndex:   stepIdx,
				DurationSec: dur,
				Text:        "System notification",
				SessionID:   convID,
				Raw:         raw,
			})
			return out

		case "agent_response":
			if th := strField(su, "thinking"); th != "" {
				out = append(out, StreamEvent{At: ts, Kind: "thinking", Text: th, StepIndex: stepIdx})
			}
			for _, k := range []string{"response", "text", "content", "output"} {
				if txt := strField(su, k); txt != "" {
					out = append(out, StreamEvent{At: ts, Kind: "text", Text: txt, StepIndex: stepIdx})
					break
				}
			}
			if state == "DONE" || dur > 0 || usage != nil {
				parts := []string{"Agent turn"}
				if dur > 0 {
					parts = append(parts, fmt.Sprintf("%.1fs", dur))
				}
				if uStr := formatUsage(usage); uStr != "" {
					parts = append(parts, uStr)
				}
				out = append(out, StreamEvent{
					At:          ts,
					Kind:        "status",
					StepIndex:   stepIdx,
					DurationSec: dur,
					Text:        strings.Join(parts, " · "),
					SessionID:   convID,
					Model:       stepModel,
					Usage:       stepUsage,
					Raw:         raw,
				})
			}
			if len(out) == 0 {
				out = append(out, StreamEvent{At: ts, Kind: "status", StepIndex: stepIdx, Text: "Agent turn (" + state + ")", SessionID: convID, Model: stepModel, Usage: stepUsage, Raw: raw})
			}
			return out

		case "tool":
			ti := mapField(su, "tool_info")
			toolName := strField(ti, "name")
			if toolName == "" {
				toolName = strField(su, "tool_name")
			}
			if toolName == "" {
				toolName = "tool"
			}
			var params any
			if ti != nil {
				params = ti["parameters"]
				if params == nil {
					params = ti["args"]
				}
				if params == nil {
					params = ti["input"]
				}
			}
			summary := summarizeToolCall(toolName, params)
			toolID := ""
			if stepIdx != nil {
				toolID = fmt.Sprintf("step #%d", *stepIdx)
			}

			switch state {
			case "ACTIVE", "RUNNING", "PENDING":
				out = append(out, StreamEvent{
					At:        ts,
					Kind:      "tool_start",
					StepIndex: stepIdx,
					ToolName:  toolName,
					ToolID:    toolID,
					ToolArgs:  params,
					Summary:   summary,
					Raw:       raw,
				})
				return out

			case "DONE", "ERROR", "FAILED":
				outText := ""
				var errVal any
				if ti != nil {
					outText = strField(ti, "output")
					if outText == "" {
						outText = anyText(ti["output"])
					}
					errVal = ti["error"]
				}
				errMsg := ""
				if em, ok := errVal.(map[string]any); ok {
					errMsg = strField(em, "message")
					if errMsg == "" {
						errMsg = anyText(em)
					}
				} else if errVal != nil {
					errMsg = anyText(errVal)
				}
				isErr := state == "ERROR" || state == "FAILED" || errVal != nil
				if !isErr && toolName == "run_command" && hasNonZeroCommandExit(outText) {
					isErr = true
				}
				if errMsg != "" && (outText == "" || errMsg != outText) {
					if outText == "" {
						outText = errMsg
					}
				}
				// If output itself is a JSON error object with a concise "message", extract it for Summary.
				if isErr {
					var parsedOut map[string]any
					if json.Unmarshal([]byte(strings.TrimSpace(outText)), &parsedOut) == nil {
						if msg := strField(parsedOut, "message"); msg != "" {
							if len(msg) > 120 {
								msg = msg[:117] + "..."
							}
							if summary != "" {
								summary = summary + " — " + msg
							} else {
								summary = msg
							}
						}
					}
				}
				out = append(out, StreamEvent{
					At:          ts,
					Kind:        "tool_end",
					StepIndex:   stepIdx,
					DurationSec: dur,
					ToolName:    toolName,
					ToolID:      toolID,
					Text:        outText,
					Summary:     summary,
					IsError:     isErr,
					Raw:         raw,
				})
				return out
			}
			out = append(out, StreamEvent{
				At:        ts,
				Kind:      "raw",
				StepIndex: stepIdx,
				Text:      fmt.Sprintf("step_update:tool:%s", state),
				Raw:       raw,
			})
			return out

		default:
			if len(out) > 0 {
				return out
			}
			label := "step_update"
			if stepType != "" {
				label += ":" + stepType
			}
			return []StreamEvent{{At: ts, Kind: "raw", StepIndex: stepIdx, Text: label, Raw: raw}}
		}

	case "result":
		resObj := mapField(obj, "result")
		if resObj == nil {
			resObj = obj
		}
		convID := strField(resObj, "conversation_id")
		if convID == "" {
			convID = strField(obj, "conversation_id")
		}
		status := strField(resObj, "status")
		if status == "" {
			status = strField(obj, "status")
		}
		dur := floatField(resObj, "duration_seconds")
		usage := mapField(resObj, "usage")
		if usage == nil {
			usage = mapField(obj, "usage")
		}
		resUsage := extractUsage(usage, true)
		var out []StreamEvent
		for _, k := range []string{"response", "text", "result"} {
			if txt := strField(resObj, k); txt != "" {
				out = append(out, StreamEvent{At: ts, Kind: "text", Text: txt})
				break
			}
		}
		isErr := strings.EqualFold(status, "error") || strings.EqualFold(status, "failed") || resObj["error"] != nil || boolField(obj, "is_error")
		finishedReason := strField(resObj, "finished_reason")
		errTxt := anyText(resObj["error"])
		numTurns := intPtrField(resObj, "num_turns")
		parts := []string{"Result"}
		if status != "" {
			parts = append(parts, strings.ToUpper(status))
		}
		if finishedReason != "" && !strings.EqualFold(finishedReason, status) {
			parts = append(parts, finishedReason)
		}
		if errTxt != "" && !strings.EqualFold(errTxt, finishedReason) && !strings.EqualFold(errTxt, status) {
			if len(errTxt) > 80 {
				errTxt = errTxt[:77] + "..."
			}
			parts = append(parts, errTxt)
		}
		if numTurns != nil && *numTurns > 1 {
			parts = append(parts, fmt.Sprintf("%d turns", *numTurns))
		}
		if dur > 0 {
			parts = append(parts, fmt.Sprintf("%.1fs", dur))
		}
		if uStr := formatUsage(usage); uStr != "" {
			parts = append(parts, uStr)
		}
		resModel := strField(resObj, "model")
		if resModel == "" {
			resModel = strField(obj, "model")
		}
		out = append(out, StreamEvent{
			At:          ts,
			Kind:        "result",
			DurationSec: dur,
			Text:        strings.Join(parts, " · "),
			IsError:     isErr,
			SessionID:   convID,
			Model:       resModel,
			Usage:       resUsage,
			Raw:         raw,
		})
		return out

	case "error":
		msg := strField(obj, "message")
		if msg == "" {
			msg = anyText(obj["error"])
		}
		if msg == "" {
			msg = "agy error"
		}
		return []StreamEvent{{At: ts, Kind: "error", Text: msg, IsError: true, Raw: raw}}

	default:
		label := evName
		if label == "" {
			label = "json"
		}
		return []StreamEvent{{At: ts, Kind: "raw", Text: label, Raw: raw}}
	}
}

func normalizeStandardStreamJSON(obj map[string]any, evType, ts string, raw json.RawMessage) []StreamEvent {
	switch evType {
	case "init", "system":
		subtype := strField(obj, "subtype")
		model := strField(obj, "model")
		sid := strField(obj, "session_id")
		label := "session initialized"
		if subtype != "" {
			label = subtype
		}
		if model != "" {
			label = fmt.Sprintf("%s (%s)", label, model)
		}
		return []StreamEvent{{At: ts, Kind: "status", Text: label, SessionID: sid, Model: model, Raw: raw}}

	case "message":
		role := strField(obj, "role")
		content := strField(obj, "content")
		if content == "" {
			content = anyText(obj["content"])
		}
		if role == "user" {
			return []StreamEvent{{At: ts, Kind: "status", Text: "prompt submitted", Raw: raw}}
		}
		if content != "" {
			return []StreamEvent{{
				At:    ts,
				Kind:  "text",
				Delta: boolField(obj, "delta"),
				Text:  content,
				Raw:   raw,
			}}
		}
		return []StreamEvent{{At: ts, Kind: "raw", Text: evType, Raw: raw}}

	case "assistant":
		msg := mapField(obj, "message")
		msgUsage := extractUsage(mapField(msg, "usage"), false)
		msgModel := strField(msg, "model")
		if msgModel == "" {
			msgModel = strField(obj, "model")
		}
		sid := strField(obj, "session_id")
		blocks := sliceField(msg, "content")
		if len(blocks) == 0 {
			if txt := anyText(msg["content"]); txt != "" {
				return []StreamEvent{{At: ts, Kind: "text", Text: txt, SessionID: sid, Model: msgModel, Usage: msgUsage, Raw: raw}}
			}
			return []StreamEvent{{At: ts, Kind: "raw", Text: evType, SessionID: sid, Model: msgModel, Usage: msgUsage, Raw: raw}}
		}
		var out []StreamEvent
		for i, rawBlk := range blocks {
			blk, ok := rawBlk.(map[string]any)
			if !ok {
				continue
			}
			var blkRaw json.RawMessage
			var blkUsage *TokenUsage
			if i == 0 {
				blkRaw = raw
				blkUsage = msgUsage
			}
			bType := strField(blk, "type")
			switch bType {
			case "text":
				if txt := strField(blk, "text"); txt != "" {
					out = append(out, StreamEvent{At: ts, Kind: "text", Text: txt, SessionID: sid, Model: msgModel, Usage: blkUsage, Raw: blkRaw})
				}
			case "thinking":
				txt := strField(blk, "thinking")
				if txt == "" {
					txt = strField(blk, "text")
				}
				if txt != "" {
					out = append(out, StreamEvent{At: ts, Kind: "thinking", Text: txt, SessionID: sid, Model: msgModel, Usage: blkUsage, Raw: blkRaw})
				}
			case "tool_use":
				out = append(out, StreamEvent{
					At:        ts,
					Kind:      "tool_start",
					ToolName:  strField(blk, "name"),
					ToolID:    strField(blk, "id"),
					ToolArgs:  blk["input"],
					SessionID: sid,
					Model:     msgModel,
					Usage:     blkUsage,
					Raw:       blkRaw,
				})
			}
		}
		if len(out) == 0 {
			out = append(out, StreamEvent{At: ts, Kind: "raw", Text: evType, SessionID: sid, Model: msgModel, Usage: msgUsage, Raw: raw})
		}
		return out

	case "user":
		msg := mapField(obj, "message")
		blocks := sliceField(msg, "content")
		var out []StreamEvent
		for i, rawBlk := range blocks {
			blk, ok := rawBlk.(map[string]any)
			if !ok {
				continue
			}
			var blkRaw json.RawMessage
			if i == 0 {
				blkRaw = raw
			}
			if strField(blk, "type") == "tool_result" {
				out = append(out, StreamEvent{
					At:      ts,
					Kind:    "tool_end",
					ToolID:  strField(blk, "tool_use_id"),
					Text:    anyText(blk["content"]),
					IsError: boolField(blk, "is_error"),
					Raw:     blkRaw,
				})
			}
		}
		if len(out) == 0 {
			return []StreamEvent{{At: ts, Kind: "status", Text: "user turn", Raw: raw}}
		}
		return out

	case "stream_event":
		inner := mapField(obj, "event")
		if inner != nil {
			innerType := strField(inner, "type")
			if innerType == "content_block_delta" {
				return normalizeContentBlockDelta(inner, ts, raw)
			}
			if innerType == "content_block_start" {
				cb := mapField(inner, "content_block")
				if strField(cb, "type") == "tool_use" {
					return []StreamEvent{{
						At:       ts,
						Kind:     "tool_start",
						ToolName: strField(cb, "name"),
						ToolID:   strField(cb, "id"),
						Raw:      raw,
					}}
				}
			}
		}
		return []StreamEvent{{At: ts, Kind: "raw", Text: evType, Raw: raw}}

	case "content_block_delta":
		return normalizeContentBlockDelta(obj, ts, raw)

	case "tool_use":
		args := obj["parameters"]
		if args == nil {
			args = obj["input"]
		}
		if args == nil {
			args = obj["args"]
		}
		name := strField(obj, "tool_name")
		if name == "" {
			name = strField(obj, "name")
		}
		id := strField(obj, "tool_id")
		if id == "" {
			id = strField(obj, "id")
		}
		return []StreamEvent{{
			At:       ts,
			Kind:     "tool_start",
			ToolName: name,
			ToolID:   id,
			ToolArgs: args,
			Raw:      raw,
		}}

	case "tool_result":
		id := strField(obj, "tool_id")
		if id == "" {
			id = strField(obj, "tool_use_id")
		}
		txt := anyText(obj["output"])
		if txt == "" {
			txt = anyText(obj["content"])
		}
		errTxt := strField(obj, "error")
		isErr := boolField(obj, "is_error") || strings.EqualFold(strField(obj, "status"), "error") || errTxt != ""
		if errTxt != "" && txt == "" {
			txt = errTxt
		}
		return []StreamEvent{{
			At:       ts,
			Kind:     "tool_end",
			ToolName: strField(obj, "tool_name"),
			ToolID:   id,
			Text:     txt,
			IsError:  isErr,
			Raw:      raw,
		}}

	case "result":
		sid := strField(obj, "session_id")
		isErr := boolField(obj, "is_error")
		summary := strField(obj, "result")
		payload := mapField(obj, "payload")
		if summary == "" && payload != nil {
			if st := strField(payload, "status"); st != "" {
				summary = "result: " + st
				if strings.EqualFold(st, "error") {
					isErr = true
				}
			}
		}
		if summary == "" {
			if st := strField(obj, "status"); st != "" {
				summary = "result: " + st
			} else {
				summary = "turn complete"
			}
		}
		usageMap := mapField(obj, "usage")
		if usageMap == nil {
			usageMap = mapField(obj, "stats")
		}
		if usageMap == nil && payload != nil {
			usageMap = mapField(payload, "tokens_used")
		}
		resUsage := extractUsage(usageMap, true)
		if uStr := formatUsage(usageMap); uStr != "" {
			summary = summary + " · " + uStr
		}
		return []StreamEvent{{At: ts, Kind: "result", Text: summary, IsError: isErr, SessionID: sid, Usage: resUsage, Raw: raw}}

	case "error":
		msg := strField(obj, "message")
		if msg == "" {
			msg = anyText(obj["error"])
		}
		if msg == "" {
			msg = "runner error"
		}
		return []StreamEvent{{At: ts, Kind: "error", Text: msg, IsError: true, Raw: raw}}

	default:
		label := evType
		if label == "" {
			label = "json"
		}
		return []StreamEvent{{At: ts, Kind: "raw", Text: label, Raw: raw}}
	}
}

func normalizeContentBlockDelta(obj map[string]any, ts string, raw json.RawMessage) []StreamEvent {
	delta := mapField(obj, "delta")
	if delta == nil {
		return []StreamEvent{{At: ts, Kind: "raw", Text: "content_block_delta", Raw: raw}}
	}
	dType := strField(delta, "type")
	switch dType {
	case "text_delta":
		return []StreamEvent{{At: ts, Kind: "text", Delta: true, Text: strField(delta, "text"), Raw: raw}}
	case "thinking_delta":
		txt := strField(delta, "thinking")
		if txt == "" {
			txt = strField(delta, "text")
		}
		return []StreamEvent{{At: ts, Kind: "thinking", Delta: true, Text: txt, Raw: raw}}
	default:
		return []StreamEvent{{At: ts, Kind: "raw", Text: dType, Raw: raw}}
	}
}

func normalizeCodex(obj map[string]any, evType, ts string, raw json.RawMessage) []StreamEvent {
	switch evType {
	case "thread.started":
		tid := strField(obj, "thread_id")
		model := strField(obj, "model")
		txt := "thread started"
		if tid != "" {
			txt = "thread started (" + tid + ")"
		}
		return []StreamEvent{{At: ts, Kind: "status", Text: txt, SessionID: tid, Model: model, Raw: raw}}
	case "turn.started":
		return []StreamEvent{{At: ts, Kind: "status", Text: "turn started", Raw: raw}}
	case "item.started", "item.updated", "item.completed":
		item := mapField(obj, "item")
		if item == nil {
			return []StreamEvent{{At: ts, Kind: "raw", Text: evType, Raw: raw}}
		}
		iType := strField(item, "type")
		iID := strField(item, "id")
		switch iType {
		case "agent_message":
			if evType == "item.started" {
				return nil
			}
			return []StreamEvent{{
				At:    ts,
				Kind:  "text",
				Delta: evType == "item.updated",
				Text:  strField(item, "text"),
				Raw:   raw,
			}}
		case "reasoning":
			if evType == "item.started" {
				return nil
			}
			return []StreamEvent{{
				At:    ts,
				Kind:  "thinking",
				Delta: evType == "item.updated",
				Text:  strField(item, "text"),
				Raw:   raw,
			}}
		case "command_execution":
			cmd := strField(item, "command")
			if evType == "item.started" {
				return []StreamEvent{{
					At:       ts,
					Kind:     "tool_start",
					ToolName: "bash",
					ToolID:   iID,
					ToolArgs: map[string]any{"command": cmd},
					Raw:      raw,
				}}
			}
			if evType == "item.completed" {
				out := strField(item, "aggregated_output")
				isErr := strings.EqualFold(strField(item, "status"), "failed")
				if code, ok := item["exit_code"].(float64); ok && code != 0 {
					isErr = true
				}
				return []StreamEvent{{
					At:       ts,
					Kind:     "tool_end",
					ToolName: "bash",
					ToolID:   iID,
					Text:     out,
					IsError:  isErr,
					Raw:      raw,
				}}
			}
			return nil
		case "mcp_tool_call":
			tool := strField(item, "tool")
			if tool == "" {
				tool = strField(item, "name")
			}
			if evType == "item.started" {
				return []StreamEvent{{
					At:       ts,
					Kind:     "tool_start",
					ToolName: tool,
					ToolID:   iID,
					ToolArgs: item["arguments"],
					Raw:      raw,
				}}
			}
			if evType == "item.completed" {
				return []StreamEvent{{
					At:       ts,
					Kind:     "tool_end",
					ToolName: tool,
					ToolID:   iID,
					Text:     anyText(item["result"]),
					IsError:  item["error"] != nil,
					Raw:      raw,
				}}
			}
			return nil
		case "file_change":
			if evType == "item.completed" {
				return []StreamEvent{{
					At:       ts,
					Kind:     "tool_end",
					ToolName: "file_change",
					ToolID:   iID,
					Text:     fmt.Sprintf("file changes (%s)", strField(item, "status")),
					Raw:      raw,
				}}
			}
			return nil
		default:
			return []StreamEvent{{At: ts, Kind: "raw", Text: evType + ":" + iType, Raw: raw}}
		}
	case "turn.completed":
		usageMap := mapField(obj, "usage")
		resUsage := extractUsage(usageMap, true)
		txt := "turn completed"
		if uStr := formatUsage(usageMap); uStr != "" {
			txt = txt + " · " + uStr
		}
		return []StreamEvent{{At: ts, Kind: "result", Text: txt, Usage: resUsage, Raw: raw}}
	case "turn.failed", "error":
		msg := strField(obj, "message")
		if msg == "" {
			msg = anyText(obj["error"])
		}
		if msg == "" {
			msg = "turn failed"
		}
		return []StreamEvent{{At: ts, Kind: "error", Text: msg, IsError: true, Raw: raw}}
	default:
		return []StreamEvent{{At: ts, Kind: "raw", Text: evType, Raw: raw}}
	}
}

func normalizePi(obj map[string]any, evType, ts string, raw json.RawMessage) []StreamEvent {
	switch evType {
	case "session":
		sid := strField(obj, "id")
		if sid == "" {
			sid = strField(obj, "sessionFile")
		}
		if sid == "" {
			sid = strField(obj, "path")
		}
		model := strField(obj, "model")
		return []StreamEvent{{At: ts, Kind: "status", Text: evType, SessionID: sid, Model: model, Raw: raw}}
	case "agent_start", "turn_start":
		return []StreamEvent{{At: ts, Kind: "status", Text: evType, Raw: raw}}
	case "message_end":
		msg := mapField(obj, "message")
		msgModel := strField(msg, "model")
		if u := extractUsage(mapField(msg, "usage"), false); u != nil {
			return []StreamEvent{{
				At:    ts,
				Kind:  "status",
				Text:  "Message usage · " + formatUsageStruct(u),
				Model: msgModel,
				Usage: u,
				Raw:   raw,
			}}
		}
		if msgModel != "" {
			return []StreamEvent{{At: ts, Kind: "status", Text: "model: " + msgModel, Model: msgModel, Raw: raw}}
		}
		return nil
	case "message_update":
		ame := mapField(obj, "assistantMessageEvent")
		if ame == nil {
			return []StreamEvent{{At: ts, Kind: "raw", Text: evType, Raw: raw}}
		}
		aType := strField(ame, "type")
		switch aType {
		case "text_delta":
			return []StreamEvent{{At: ts, Kind: "text", Delta: true, Text: strField(ame, "delta"), Raw: raw}}
		case "thinking_delta":
			return []StreamEvent{{At: ts, Kind: "thinking", Delta: true, Text: strField(ame, "delta"), Raw: raw}}
		default:
			return nil
		}
	case "tool_execution_start":
		return []StreamEvent{{
			At:       ts,
			Kind:     "tool_start",
			ToolName: strField(obj, "toolName"),
			ToolID:   strField(obj, "toolCallId"),
			ToolArgs: obj["args"],
			Raw:      raw,
		}}
	case "tool_execution_end":
		return []StreamEvent{{
			At:       ts,
			Kind:     "tool_end",
			ToolName: strField(obj, "toolName"),
			ToolID:   strField(obj, "toolCallId"),
			Text:     anyText(obj["result"]),
			IsError:  boolField(obj, "isError"),
			Raw:      raw,
		}}
	case "agent_end", "turn_end":
		usageMap := mapField(obj, "usage")
		resUsage := extractUsage(usageMap, true)
		txt := evType
		if uStr := formatUsage(usageMap); uStr != "" {
			txt = txt + " · " + uStr
		}
		return []StreamEvent{{At: ts, Kind: "result", Text: txt, Usage: resUsage, Raw: raw}}
	case "error":
		msg := strField(obj, "message")
		if msg == "" {
			msg = anyText(obj["error"])
		}
		if msg == "" {
			msg = "pi error"
		}
		return []StreamEvent{{At: ts, Kind: "error", Text: msg, IsError: true, Raw: raw}}
	default:
		if evType == "message_start" || evType == "tool_execution_update" {
			return nil
		}
		return []StreamEvent{{At: ts, Kind: "raw", Text: evType, Raw: raw}}
	}
}

func normalizeOpenCode(obj map[string]any, evType, ts string, raw json.RawMessage) []StreamEvent {
	part := mapField(obj, "part")
	sid := strField(obj, "sessionID")
	if sid == "" {
		sid = strField(obj, "session_id")
	}
	if sid == "" {
		sid = strField(part, "sessionID")
	}

	switch evType {
	case "step_start":
		return []StreamEvent{{
			At:        ts,
			Kind:      "status",
			Text:      "Step started",
			SessionID: sid,
			Model:     strField(part, "model"),
			Raw:       raw,
		}}

	case "text":
		txt := strField(part, "text")
		if txt == "" {
			txt = anyText(obj["text"])
		}
		if txt == "" {
			return nil
		}
		return []StreamEvent{{At: ts, Kind: "text", Text: txt, SessionID: sid, Raw: raw}}

	case "reasoning", "thinking":
		txt := strField(part, "text")
		if txt == "" {
			txt = anyText(obj["text"])
		}
		if txt == "" {
			return nil
		}
		return []StreamEvent{{At: ts, Kind: "thinking", Text: txt, SessionID: sid, Raw: raw}}

	case "tool_use":
		toolName := strField(part, "tool")
		if toolName == "" {
			toolName = strField(obj, "tool")
		}
		callID := strField(part, "callID")
		state := mapField(part, "state")
		stStatus := strings.ToLower(strField(state, "status"))
		title := strField(state, "title")

		out := []StreamEvent{{
			At:        ts,
			Kind:      "tool_start",
			ToolName:  toolName,
			ToolID:    callID,
			ToolArgs:  state["input"],
			Summary:   title,
			SessionID: sid,
			Raw:       raw,
		}}

		if stStatus == "completed" || stStatus == "error" || stStatus == "failed" {
			var dur float64
			if tMap := mapField(state, "time"); tMap != nil {
				startMs := floatField(tMap, "start")
				endMs := floatField(tMap, "end")
				if endMs > startMs {
					dur = (endMs - startMs) / 1000.0
				}
			}
			isErr := stStatus == "error" || stStatus == "failed"
			resTxt := anyText(state["output"])
			if isErr {
				if errStr := strField(state, "error"); errStr != "" {
					resTxt = errStr
				}
			}
			out = append(out, StreamEvent{
				At:          ts,
				Kind:        "tool_end",
				ToolName:    toolName,
				ToolID:      callID,
				Text:        resTxt,
				IsError:     isErr,
				DurationSec: dur,
				SessionID:   sid,
			})
		}
		return out

	case "step_finish":
		tokensMap := mapField(part, "tokens")
		if tokensMap == nil {
			tokensMap = mapField(obj, "tokens")
		}
		var usage *TokenUsage
		if tokensMap != nil {
			inTok := firstInt64(tokensMap, "input", "input_tokens")
			outTok := firstInt64(tokensMap, "output", "output_tokens")
			thinkTok := firstInt64(tokensMap, "reasoning", "thinking_tokens")
			var cachedTok int64
			if cacheMap := mapField(tokensMap, "cache"); cacheMap != nil {
				cachedTok = firstInt64(cacheMap, "read", "cache_read_tokens")
			}
			if cachedTok == 0 {
				cachedTok = firstInt64(tokensMap, "cache_read_tokens", "cacheRead")
			}
			if inTok > 0 || outTok > 0 || cachedTok > 0 || thinkTok > 0 {
				usage = &TokenUsage{
					InputTokens:    inTok,
					OutputTokens:   outTok,
					CachedTokens:   cachedTok,
					ThinkingTokens: thinkTok,
					Cumulative:     false,
				}
			}
		}
		reason := strField(part, "reason")
		kind := "status"
		txt := "Step finished"
		if reason != "" {
			txt = fmt.Sprintf("Step finished (%s)", reason)
			if reason == "stop" {
				kind = "result"
			}
		}
		if uStr := formatUsageStruct(usage); uStr != "" {
			txt = txt + " · " + uStr
		}
		return []StreamEvent{{
			At:        ts,
			Kind:      kind,
			Text:      txt,
			Summary:   formatUsageStruct(usage),
			SessionID: sid,
			Usage:     usage,
			Raw:       raw,
		}}

	case "error":
		msg := strField(obj, "message")
		if msg == "" {
			msg = strField(part, "error")
		}
		if msg == "" {
			msg = anyText(obj["error"])
		}
		if msg == "" {
			msg = "opencode error"
		}
		return []StreamEvent{{At: ts, Kind: "error", Text: msg, IsError: true, SessionID: sid, Raw: raw}}

	default:
		label := evType
		if label == "" {
			label = "json"
		}
		return []StreamEvent{{At: ts, Kind: "raw", Text: label, SessionID: sid, Raw: raw}}
	}
}

func normalizeGrok(obj map[string]any, evType, ts string, raw json.RawMessage) []StreamEvent {
	sid := strField(obj, "session_id")
	if sid == "" {
		sid = strField(obj, "sessionID")
	}

	switch evType {
	case "message_start":
		msg := mapField(obj, "message")
		model := strField(msg, "model")
		usage := extractUsage(mapField(msg, "usage"), false)
		txt := "Response started"
		if model != "" {
			txt = "Response started (" + model + ")"
		}
		return []StreamEvent{{
			At:        ts,
			Kind:      "status",
			Text:      txt,
			SessionID: sid,
			Model:     model,
			Usage:     usage,
			Raw:       raw,
		}}

	case "content_block_start":
		cb := mapField(obj, "content_block")
		cbType := strField(cb, "type")
		switch cbType {
		case "tool_use":
			return []StreamEvent{{
				At:        ts,
				Kind:      "tool_start",
				ToolName:  strField(cb, "name"),
				ToolID:    strField(cb, "id"),
				ToolArgs:  cb["input"],
				SessionID: sid,
				Raw:       raw,
			}}
		case "text":
			if txt := strField(cb, "text"); txt != "" {
				return []StreamEvent{{At: ts, Kind: "text", Delta: true, Text: txt, SessionID: sid, Raw: raw}}
			}
			return nil
		case "thinking":
			txt := strField(cb, "thinking")
			if txt == "" {
				txt = strField(cb, "text")
			}
			if txt != "" {
				return []StreamEvent{{At: ts, Kind: "thinking", Delta: true, Text: txt, SessionID: sid, Raw: raw}}
			}
			return nil
		default:
			return nil
		}

	case "content_block_delta":
		delta := mapField(obj, "delta")
		if strField(delta, "type") == "input_json_delta" {
			return nil
		}
		evs := normalizeContentBlockDelta(obj, ts, raw)
		for i := range evs {
			evs[i].SessionID = sid
		}
		return evs

	case "content_block_stop":
		return nil

	case "message_delta":
		usage := extractUsage(mapField(obj, "usage"), false)
		if usage != nil {
			return []StreamEvent{{
				At:        ts,
				Kind:      "status",
				Text:      "Usage · " + formatUsageStruct(usage),
				SessionID: sid,
				Usage:     usage,
				Raw:       raw,
			}}
		}
		return nil

	case "message_stop":
		return []StreamEvent{{At: ts, Kind: "status", Text: "Turn completed", SessionID: sid, Raw: raw}}

	default:
		return normalizeStandardStreamJSON(obj, evType, ts, raw)
	}
}
