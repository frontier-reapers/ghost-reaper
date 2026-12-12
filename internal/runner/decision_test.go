package runner

import "testing"

func TestDetectPendingDecisionToolCall(t *testing.T) {
	evs := []StreamEvent{
		{
			Kind:     "tool_start",
			ToolName: "ask_question",
			ToolArgs: map[string]any{
				"questions": []any{
					map[string]any{
						"question": "Proceed with self-destruct to recover fuel?",
						"options": []any{
							map[string]any{"label": "Yes, self-destruct"},
							map[string]any{"label": "No, wait"},
						},
					},
				},
			},
		},
	}
	dec := DetectPendingDecision(evs)
	if dec == nil {
		t.Fatalf("expected PendingDecision from ask_question tool call")
	}
	if dec.Source != "tool_call" {
		t.Fatalf("expected source tool_call, got %q", dec.Source)
	}
	if dec.Question != "Proceed with self-destruct to recover fuel?" {
		t.Fatalf("unexpected question: %q", dec.Question)
	}
	if len(dec.Options) != 2 || dec.Options[0] != "Yes, self-destruct" || dec.Options[1] != "No, wait" {
		t.Fatalf("unexpected options: %+v", dec.Options)
	}
}

func TestDetectPendingDecisionStructuredBlock(t *testing.T) {
	evs := []StreamEvent{
		{
			Kind: "text",
			Text: "Fuel bay is empty.\n```decision\n{\"question\":\"Authorize emergency respawn?\",\"options\":[\"Approve\",\"Abort\"],\"allow_custom\":false}\n```",
		},
	}
	dec := DetectPendingDecision(evs)
	if dec == nil {
		t.Fatalf("expected PendingDecision from fenced block")
	}
	if dec.Source != "structured_block" || dec.AllowCustom {
		t.Fatalf("unexpected structured decision metadata: %+v", dec)
	}
	if dec.Question != "Authorize emergency respawn?" || len(dec.Options) != 2 || dec.Options[0] != "Approve" {
		t.Fatalf("unexpected structured decision fields: %+v", dec)
	}
}

func TestDetectPendingDecisionHeuristicAndNil(t *testing.T) {
	evs := []StreamEvent{
		{Kind: "text", Delta: true, Text: "I found a Base Assembly nearby. "},
		{Kind: "text", Delta: true, Text: "Should I dock and power down?"},
	}
	dec := DetectPendingDecision(evs)
	if dec == nil || dec.Source != "question_heuristic" {
		t.Fatalf("expected question_heuristic decision, got %+v", dec)
	}
	if len(dec.Options) != 2 || dec.Options[0] != "Yes" || dec.Options[1] != "No" {
		t.Fatalf("expected default Yes/No options, got %+v", dec.Options)
	}

	// Statement without question must return nil
	doneEvs := []StreamEvent{
		{Kind: "text", Text: "Docking complete and ship powered down."},
	}
	if dec2 := DetectPendingDecision(doneEvs); dec2 != nil {
		t.Fatalf("expected nil decision for non-question text, got %+v", dec2)
	}
}
