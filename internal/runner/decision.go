package runner

import (
	"encoding/json"
	"regexp"
	"strings"
)

// PendingDecision represents a structured prompt/question detected when a turn finishes.
type PendingDecision struct {
	Question    string   `json:"question"`
	Options     []string `json:"options,omitempty"`
	AllowCustom bool     `json:"allow_custom"`
	Source      string   `json:"source"` // tool_call | structured_block | question_heuristic
}

var decisionFenceRe = regexp.MustCompile("(?s)```(?:ghost-decision|decision)\\s*\\r?\\n(.*?)\\r?\\n```")
var fencedCodeRe = regexp.MustCompile("(?s)```.*?```")

func isDecisionToolName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return false
	}
	for _, target := range []string{
		"ask_question",
		"askuserquestion",
		"ask_permission",
		"ask_custom_permission",
		"request_decision",
	} {
		if low == target || strings.HasSuffix(low, "__"+target) {
			return true
		}
	}
	return false
}

func extractOptionLabels(raw any) []string {
	arr, ok := raw.([]any)
	if !ok {
		if sArr, ok := raw.([]string); ok {
			var out []string
			for _, s := range sArr {
				if t := strings.TrimSpace(s); t != "" {
					out = append(out, t)
					if len(out) >= 6 {
						break
					}
				}
			}
			return out
		}
		return nil
	}
	var out []string
	for _, item := range arr {
		switch v := item.(type) {
		case string:
			if t := strings.TrimSpace(v); t != "" {
				out = append(out, t)
			}
		case map[string]any:
			for _, k := range []string{"label", "title", "name", "value", "text"} {
				if s := strField(v, k); strings.TrimSpace(s) != "" {
					out = append(out, strings.TrimSpace(s))
					break
				}
			}
		}
		if len(out) >= 6 {
			break
		}
	}
	return out
}

func decisionFromToolArgs(args any) *PendingDecision {
	pm, ok := args.(map[string]any)
	if !ok || len(pm) == 0 {
		return nil
	}
	if qs := sliceField(pm, "questions"); len(qs) > 0 {
		for _, rawQ := range qs {
			if qm, ok := rawQ.(map[string]any); ok {
				if q := strings.TrimSpace(strField(qm, "question")); q != "" {
					opts := extractOptionLabels(qm["options"])
					if len(opts) == 0 {
						opts = []string{"Yes", "No"}
					}
					return &PendingDecision{
						Question:    q,
						Options:     opts,
						AllowCustom: true,
						Source:      "tool_call",
					}
				}
			}
		}
	}
	for _, k := range []string{"question", "prompt", "message", "title", "reason"} {
		if q := strings.TrimSpace(strField(pm, k)); q != "" {
			opts := extractOptionLabels(pm["options"])
			if len(opts) == 0 {
				opts = extractOptionLabels(pm["choices"])
			}
			if len(opts) == 0 {
				opts = []string{"Yes", "No"}
			}
			return &PendingDecision{
				Question:    q,
				Options:     opts,
				AllowCustom: true,
				Source:      "tool_call",
			}
		}
	}
	return nil
}

func collectTurnText(turnEvents []StreamEvent) string {
	var b strings.Builder
	for _, ev := range turnEvents {
		if ev.Kind != "text" || ev.Text == "" {
			continue
		}
		if ev.Delta {
			b.WriteString(ev.Text)
		} else {
			if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
				b.WriteByte('\n')
			}
			b.WriteString(ev.Text)
		}
	}
	return strings.TrimSpace(b.String())
}

// DetectPendingDecision inspects a finished turn's events for an explicit tool call,
// a fenced ```decision JSON block, or a trailing decision question.
func DetectPendingDecision(turnEvents []StreamEvent) *PendingDecision {
	// 1. Tool call detection (latest first)
	for i := len(turnEvents) - 1; i >= 0; i-- {
		ev := turnEvents[i]
		if (ev.Kind == "tool_start" || ev.Kind == "tool_end") && isDecisionToolName(ev.ToolName) {
			if dec := decisionFromToolArgs(ev.ToolArgs); dec != nil {
				return dec
			}
			if ev.Kind == "tool_start" {
				return &PendingDecision{
					Question:    "Agent requested a decision via " + ev.ToolName,
					Options:     []string{"Yes", "No"},
					AllowCustom: true,
					Source:      "tool_call",
				}
			}
		}
	}

	fullText := collectTurnText(turnEvents)
	if fullText == "" {
		return nil
	}

	// 2. Structured fenced ```decision / ```ghost-decision JSON block (last match wins)
	matches := decisionFenceRe.FindAllStringSubmatch(fullText, -1)
	for i := len(matches) - 1; i >= 0; i-- {
		rawJSON := strings.TrimSpace(matches[i][1])
		var parsed map[string]any
		if json.Unmarshal([]byte(rawJSON), &parsed) != nil || parsed == nil {
			continue
		}
		q := strings.TrimSpace(strField(parsed, "question"))
		if q == "" {
			q = strings.TrimSpace(strField(parsed, "prompt"))
		}
		if q == "" {
			continue
		}
		opts := extractOptionLabels(parsed["options"])
		if len(opts) == 0 {
			opts = []string{"Yes", "No"}
		}
		allowCustom := true
		if ac, exists := parsed["allow_custom"].(bool); exists {
			allowCustom = ac
		}
		return &PendingDecision{
			Question:    q,
			Options:     opts,
			AllowCustom: allowCustom,
			Source:      "structured_block",
		}
	}

	// 3. Trailing question heuristic (strip fenced code blocks first)
	prose := strings.TrimSpace(fencedCodeRe.ReplaceAllString(fullText, ""))
	if prose == "" {
		return nil
	}
	var nonEmpty []string
	for _, ln := range strings.Split(prose, "\n") {
		t := strings.TrimSpace(ln)
		if t != "" {
			nonEmpty = append(nonEmpty, t)
		}
	}
	if len(nonEmpty) == 0 {
		return nil
	}
	start := len(nonEmpty) - 4
	if start < 0 {
		start = 0
	}
	tail := nonEmpty[start:]
	for i := len(tail) - 1; i >= 0; i-- {
		cand := strings.TrimSpace(tail[i])
		cleaned := strings.TrimRight(cand, "*_`\"')")
		low := strings.ToLower(cleaned)
		hasCue := strings.Contains(low, "would you like") ||
			strings.Contains(low, "should i") ||
			strings.Contains(low, "do you want") ||
			strings.Contains(low, "shall i") ||
			strings.Contains(low, "please confirm") ||
			strings.Contains(low, "(yes/no)") ||
			strings.Contains(low, "[y/n]")
		if strings.HasSuffix(cleaned, "?") || (i == len(tail)-1 && hasCue) {
			return &PendingDecision{
				Question:    strings.Trim(cand, "*_` "),
				Options:     []string{"Yes", "No"},
				AllowCustom: true,
				Source:      "question_heuristic",
			}
		}
	}

	return nil
}
