package runner

import (
	"strings"
	"testing"
)

func TestNormalizeLineAllCLIs(t *testing.T) {
	// 1. Gemini / Agy stream-json
	evs := NormalizeLine("gemini", `{"type":"init","model":"gemini-2.5-pro"}`)
	if len(evs) != 1 || evs[0].Kind != "status" {
		t.Fatalf("gemini init unexpected: %+v", evs)
	}
	evs = NormalizeLine("gemini", `{"type":"message","role":"assistant","content":"Hello ","delta":true}`)
	if len(evs) != 1 || evs[0].Kind != "text" || !evs[0].Delta || evs[0].Text != "Hello " {
		t.Fatalf("gemini delta unexpected: %+v", evs)
	}
	evs = NormalizeLine("gemini", `{"type":"tool_use","tool_name":"Bash","tool_id":"t1","parameters":{"command":"ls"}}`)
	if len(evs) != 1 || evs[0].Kind != "tool_start" || evs[0].ToolName != "Bash" || evs[0].ToolID != "t1" {
		t.Fatalf("gemini tool_use unexpected: %+v", evs)
	}
	evs = NormalizeLine("gemini", `{"type":"tool_result","tool_id":"t1","status":"success","output":"ok"}`)
	if len(evs) != 1 || evs[0].Kind != "tool_end" || evs[0].Text != "ok" || evs[0].IsError {
		t.Fatalf("gemini tool_result unexpected: %+v", evs)
	}
	evs = NormalizeLine("agy", `{"type":"result","status":"success"}`)
	if len(evs) != 1 || evs[0].Kind != "result" || evs[0].IsError {
		t.Fatalf("agy result unexpected: %+v", evs)
	}

	// 2. Claude Code stream-json
	evs = NormalizeLine("claude", `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"hmm"},{"type":"text","text":"hi"},{"type":"tool_use","id":"c1","name":"Read","input":{"file":"a"}}]}}`)
	if len(evs) != 3 || evs[0].Kind != "thinking" || evs[1].Kind != "text" || evs[2].Kind != "tool_start" {
		t.Fatalf("claude assistant blocks unexpected: %+v", evs)
	}
	evs = NormalizeLine("claude", `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"c1","content":"file contents","is_error":false}]}}`)
	if len(evs) != 1 || evs[0].Kind != "tool_end" || evs[0].ToolID != "c1" || evs[0].Text != "file contents" {
		t.Fatalf("claude user tool_result unexpected: %+v", evs)
	}

	// 3. Codex exec --json
	evs = NormalizeLine("codex", `{"type":"thread.started","thread_id":"th_123"}`)
	if len(evs) != 1 || evs[0].Kind != "status" {
		t.Fatalf("codex thread.started unexpected: %+v", evs)
	}
	evs = NormalizeLine("codex", `{"type":"item.started","item":{"id":"i1","type":"command_execution","command":"go test"}}`)
	if len(evs) != 1 || evs[0].Kind != "tool_start" || evs[0].ToolName != "bash" {
		t.Fatalf("codex item.started unexpected: %+v", evs)
	}
	evs = NormalizeLine("codex", `{"type":"item.completed","item":{"id":"i1","type":"command_execution","aggregated_output":"PASS","exit_code":0}}`)
	if len(evs) != 1 || evs[0].Kind != "tool_end" || evs[0].Text != "PASS" || evs[0].IsError {
		t.Fatalf("codex command_execution completed unexpected: %+v", evs)
	}
	evs = NormalizeLine("codex", `{"type":"item.completed","item":{"id":"i2","type":"agent_message","text":"All done"}}`)
	if len(evs) != 1 || evs[0].Kind != "text" || evs[0].Text != "All done" {
		t.Fatalf("codex agent_message unexpected: %+v", evs)
	}
	evs = NormalizeLine("codex", `{"type":"turn.completed","usage":{"input_tokens":10}}`)
	if len(evs) != 1 || evs[0].Kind != "result" {
		t.Fatalf("codex turn.completed unexpected: %+v", evs)
	}

	// 4. Pi --mode json
	evs = NormalizeLine("pi", `{"type":"session","id":"s1"}`)
	if len(evs) != 1 || evs[0].Kind != "status" {
		t.Fatalf("pi session unexpected: %+v", evs)
	}
	evs = NormalizeLine("pi", `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"tok"}}`)
	if len(evs) != 1 || evs[0].Kind != "text" || !evs[0].Delta || evs[0].Text != "tok" {
		t.Fatalf("pi text_delta unexpected: %+v", evs)
	}
	evs = NormalizeLine("pi", `{"type":"tool_execution_start","toolCallId":"p1","toolName":"bash","args":{"command":"ls"}}`)
	if len(evs) != 1 || evs[0].Kind != "tool_start" || evs[0].ToolName != "bash" {
		t.Fatalf("pi tool_execution_start unexpected: %+v", evs)
	}
	evs = NormalizeLine("pi", `{"type":"tool_execution_end","toolCallId":"p1","toolName":"bash","result":"ok","isError":false}`)
	if len(evs) != 1 || evs[0].Kind != "tool_end" || evs[0].Text != "ok" {
		t.Fatalf("pi tool_execution_end unexpected: %+v", evs)
	}

	// 5. Plain text fallback
	evs = NormalizeLine("agy", "plain text output")
	if len(evs) != 1 || evs[0].Kind != "text" || evs[0].Text != "plain text output" {
		t.Fatalf("plain text fallback unexpected: %+v", evs)
	}
}

func TestNormalizeAgyStanzas(t *testing.T) {
	// init
	evs := NormalizeLine("agy", `{"event":"init","conversation_id":"cb75828f-65ad-4e09-bd8f-28e9d40f8ea5","init":{"cwd":"C:\\workspace\\project","tools":["read_file","run_command"],"permission_mode":"always-proceed"}}`)
	if len(evs) != 1 || evs[0].Kind != "status" || evs[0].Summary != `C:\workspace\project` {
		t.Fatalf("agy init unexpected: %+v", evs)
	}

	// user_input
	evs = NormalizeLine("agy", `{"event":"step_update","step_update":{"conversation_id":"cb75","step_index":0,"state":"DONE","step_type":"user_input"}}`)
	if len(evs) != 1 || evs[0].Kind != "status" || evs[0].StepIndex == nil || *evs[0].StepIndex != 0 {
		t.Fatalf("agy user_input unexpected: %+v", evs)
	}

	// agent_response with duration and usage
	evs = NormalizeLine("agy", `{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"agent_response","duration_seconds":8.6,"usage":{"input_tokens":17016,"output_tokens":926,"thinking_tokens":681,"cache_read_tokens":0,"total_tokens":17942}}}`)
	if len(evs) != 1 || evs[0].Kind != "status" || evs[0].DurationSec != 8.6 {
		t.Fatalf("agy agent_response unexpected: %+v", evs)
	}

	// agent_response text_delta
	evs = NormalizeLine("agy", `{"event":"step_update","step_update":{"step_index":1,"state":"ACTIVE","step_type":"agent_response","text_delta":"Checking "}}`)
	if len(evs) != 1 || evs[0].Kind != "text" || !evs[0].Delta || evs[0].Text != "Checking " {
		t.Fatalf("agy text_delta unexpected: %+v", evs)
	}

	// tool ACTIVE
	evs = NormalizeLine("agy", `{"event":"step_update","step_update":{"step_index":2,"state":"ACTIVE","step_type":"tool","tool_name":"read_file","tool_info":{"name":"read_file","parameters":{"Path":"C:\\workspace\\project\\.agents\\skills\\pilot\\SKILL.md"}}}}`)
	if len(evs) != 1 || evs[0].Kind != "tool_start" || evs[0].ToolName != "read_file" || evs[0].Summary != "SKILL.md" {
		t.Fatalf("agy tool ACTIVE unexpected: %+v", evs)
	}

	// tool DONE
	evs = NormalizeLine("agy", `{"event":"step_update","step_update":{"step_index":2,"state":"DONE","step_type":"tool","tool_name":"read_file","duration_seconds":1.4,"tool_info":{"name":"read_file","parameters":{"Path":"C:\\workspace\\project\\.agents\\skills\\pilot\\SKILL.md"},"output":"46 lines, 4088 bytes"}}}`)
	if len(evs) != 1 || evs[0].Kind != "tool_end" || evs[0].IsError || evs[0].Text != "46 lines, 4088 bytes" || evs[0].DurationSec != 1.4 {
		t.Fatalf("agy tool DONE unexpected: %+v", evs)
	}

	// tool ERROR
	evs = NormalizeLine("agy", `{"event":"step_update","step_update":{"step_index":7,"state":"ERROR","step_type":"tool","tool_name":"call_mcp_tool","duration_seconds":2.48,"tool_info":{"name":"call_mcp_tool","parameters":{"ServerName":"eve-frontier","ToolName":"use_character"},"output":"{\"message\":\"character not paired\"}","error":{"type":"TOOL_ERROR","message":"{\"message\":\"character not paired\"}"}}}}`)
	if len(evs) != 1 || evs[0].Kind != "tool_end" || !evs[0].IsError || evs[0].ToolName != "call_mcp_tool" {
		t.Fatalf("agy tool ERROR unexpected: %+v", evs)
	}

	// agy result event
	evs = NormalizeLine("agy", `{"event":"result","result":{"status":"success","response":"All systems nominal.","duration_seconds":12.1,"usage":{"total_tokens":500}}}`)
	if len(evs) != 2 || evs[0].Kind != "text" || evs[0].Text != "All systems nominal." || evs[1].Kind != "result" || evs[1].IsError {
		t.Fatalf("agy result unexpected: %+v", evs)
	}

	// unknown event falls back to raw for collapsible JSON tree
	evs = NormalizeLine("agy", `{"event":"custom_telemetry_ping","foo":"bar"}`)
	if len(evs) != 1 || evs[0].Kind != "raw" || evs[0].Text != "custom_telemetry_ping" {
		t.Fatalf("agy unknown event unexpected: %+v", evs)
	}

	// system_message maps to status rather than raw
	evs = NormalizeLine("agy", `{"event":"step_update","step_update":{"conversation_id":"conv-1","step_index":73,"state":"DONE","step_type":"system_message","duration_seconds":0.002}}`)
	if len(evs) != 1 || evs[0].Kind != "status" || evs[0].Text != "System notification" || evs[0].StepIndex == nil || *evs[0].StepIndex != 73 {
		t.Fatalf("agy system_message unexpected: %+v", evs)
	}

	// update_steps, schedule, and direct call_mcp_tool summaries
	evs = NormalizeLine("agy", `{"event":"step_update","step_update":{"step_index":10,"state":"ACTIVE","step_type":"tool","tool_name":"update_steps","tool_info":{"name":"update_steps","parameters":{"steps":[{"status":"done","title":"Step A"},{"status":"in_progress","title":"Step B"}]}}}}`)
	if len(evs) != 1 || evs[0].Kind != "tool_start" || evs[0].Summary != "Step B (1/2 done)" {
		t.Fatalf("agy update_steps summary unexpected: %+v", evs)
	}
	evs = NormalizeLine("agy", `{"event":"step_update","step_update":{"step_index":11,"state":"ACTIVE","step_type":"tool","tool_name":"schedule","tool_info":{"name":"schedule","parameters":{"DurationSeconds":20,"Prompt":"Check cast landing"}}}}`)
	if len(evs) != 1 || evs[0].Kind != "tool_start" || evs[0].Summary != "20s — Check cast landing" {
		t.Fatalf("agy schedule summary unexpected: %+v", evs)
	}
	evs = NormalizeLine("agy", `{"event":"step_update","step_update":{"step_index":12,"state":"ACTIVE","step_type":"tool","tool_name":"call_mcp_tool","tool_info":{"name":"call_mcp_tool","parameters":{"ServerName":"eve-frontier","ToolName":"get_cast_quote","Arguments":{"target_id":901323971}}}}}`)
	if len(evs) != 1 || evs[0].Kind != "tool_start" || evs[0].Summary != "eve-frontier/get_cast_quote (target=901323971)" {
		t.Fatalf("agy direct mcp summary unexpected: %+v", evs)
	}

	// run_command non-zero exit code in DONE output sets IsError=true, exit 0 stays false
	evs = NormalizeLine("agy", `{"event":"step_update","step_update":{"step_index":13,"state":"DONE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"python bad.py"},"output":"Duration: 14s\nCommand exited with code 1.\nTraceback..."}}}`)
	if len(evs) != 1 || evs[0].Kind != "tool_end" || !evs[0].IsError {
		t.Fatalf("agy run_command exit code 1 should set IsError=true: %+v", evs)
	}
	evs = NormalizeLine("agy", `{"event":"step_update","step_update":{"step_index":14,"state":"DONE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"python ok.py"},"output":"Command exited with code 0.\nok"}}}`)
	if len(evs) != 1 || evs[0].Kind != "tool_end" || evs[0].IsError {
		t.Fatalf("agy run_command exit code 0 should keep IsError=false: %+v", evs)
	}

	// agy ERROR result includes finished_reason and num_turns
	evs = NormalizeLine("agy", `{"event":"result","result":{"status":"ERROR","finished_reason":"interrupted","error":"interrupted","num_turns":2,"response":"Partial","duration_seconds":10.5}}`)
	if len(evs) != 2 || evs[1].Kind != "result" || !evs[1].IsError || !strings.Contains(evs[1].Text, "interrupted") || !strings.Contains(evs[1].Text, "2 turns") {
		t.Fatalf("agy ERROR result unexpected: %+v", evs)
	}
}

func TestNormalizeUsageAndSessionExtraction(t *testing.T) {
	// Agy init + step_update + result
	evs := NormalizeLine("agy", `{"event":"init","conversation_id":"conv-1234-abcd","init":{"cwd":"C:\\repo"}}`)
	if len(evs) != 1 || evs[0].SessionID != "conv-1234-abcd" {
		t.Fatalf("expected full conversation_id in SessionID, got %+v", evs)
	}
	evs = NormalizeLine("agy", `{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"agent_response","usage":{"input_tokens":1000,"output_tokens":250,"cache_read_tokens":400,"thinking_tokens":50}}}`)
	if len(evs) != 1 || evs[0].Usage == nil || evs[0].Usage.Cumulative || evs[0].Usage.InputTokens != 1000 || evs[0].Usage.OutputTokens != 250 || evs[0].Usage.CachedTokens != 400 {
		t.Fatalf("agy step usage mismatch: %+v", evs)
	}

	// Codex thread.started + turn.completed
	evs = NormalizeLine("codex", `{"type":"thread.started","thread_id":"th_999"}`)
	if len(evs) != 1 || evs[0].SessionID != "th_999" {
		t.Fatalf("codex SessionID mismatch: %+v", evs)
	}
	evs = NormalizeLine("codex", `{"type":"turn.completed","usage":{"input_tokens":500,"cached_input_tokens":200,"output_tokens":80}}`)
	if len(evs) != 1 || evs[0].Usage == nil || !evs[0].Usage.Cumulative || evs[0].Usage.CachedTokens != 200 {
		t.Fatalf("codex usage mismatch: %+v", evs)
	}

	// Claude assistant + result
	evs = NormalizeLine("claude", `{"type":"assistant","session_id":"cl_1","message":{"usage":{"input_tokens":300,"output_tokens":40,"cache_read_input_tokens":120},"content":[{"type":"text","text":"ok"}]}}`)
	if len(evs) != 1 || evs[0].SessionID != "cl_1" || evs[0].Usage == nil || evs[0].Usage.CachedTokens != 120 {
		t.Fatalf("claude usage/session mismatch: %+v", evs)
	}

	// Pi session + message_end
	evs = NormalizeLine("pi", `{"type":"session","id":"pi_sess_1"}`)
	if len(evs) != 1 || evs[0].SessionID != "pi_sess_1" {
		t.Fatalf("pi SessionID mismatch: %+v", evs)
	}
	evs = NormalizeLine("pi", `{"type":"message_end","message":{"usage":{"input":150,"output":30,"cacheRead":60}}}`)
	if len(evs) != 1 || evs[0].Usage == nil || evs[0].Usage.InputTokens != 150 || evs[0].Usage.CachedTokens != 60 {
		t.Fatalf("pi message_end usage mismatch: %+v", evs)
	}
}

func TestNormalizeOpenCodeAndGrok(t *testing.T) {
	// OpenCode events
	evs := NormalizeLine("opencode", `{"type":"step_start","sessionID":"ses_abc123"}`)
	if len(evs) != 1 || evs[0].Kind != "status" || evs[0].SessionID != "ses_abc123" {
		t.Fatalf("opencode step_start mismatch: %+v", evs)
	}
	evs = NormalizeLine("opencode", `{"type":"text","sessionID":"ses_abc123","part":{"type":"text","text":"Scanning asteroid belt"}}`)
	if len(evs) != 1 || evs[0].Kind != "text" || evs[0].Text != "Scanning asteroid belt" {
		t.Fatalf("opencode text mismatch: %+v", evs)
	}
	evs = NormalizeLine("opencode", `{"type":"tool_use","sessionID":"ses_abc123","part":{"tool":"bash","callID":"call_1","state":{"status":"completed","title":"Run unit tests","input":{"command":"go test"},"output":"ok","time":{"start":1000,"end":2500}}}}`)
	if len(evs) != 2 || evs[0].Kind != "tool_start" || evs[0].ToolName != "bash" || evs[1].Kind != "tool_end" || evs[1].DurationSec != 1.5 {
		t.Fatalf("opencode tool_use mismatch: %+v", evs)
	}
	evs = NormalizeLine("opencode", `{"type":"step_finish","sessionID":"ses_abc123","part":{"reason":"stop","tokens":{"input":1200,"output":95,"reasoning":30,"cache":{"read":400,"write":0}}}}`)
	if len(evs) != 1 || evs[0].Kind != "result" || evs[0].Usage == nil || evs[0].Usage.InputTokens != 1200 || evs[0].Usage.OutputTokens != 95 || evs[0].Usage.ThinkingTokens != 30 || evs[0].Usage.CachedTokens != 400 {
		t.Fatalf("opencode step_finish mismatch: %+v", evs)
	}

	// Grok streaming-messages-json events
	evs = NormalizeLine("grok", `{"type":"message_start","session_id":"grok_sess_1","message":{"model":"grok-4.6","usage":{"input_tokens":800,"cache_read_input_tokens":200}}}`)
	if len(evs) != 1 || evs[0].Kind != "status" || evs[0].SessionID != "grok_sess_1" || evs[0].Model != "grok-4.6" || evs[0].Usage == nil || evs[0].Usage.InputTokens != 800 || evs[0].Usage.CachedTokens != 200 {
		t.Fatalf("grok message_start mismatch: %+v", evs)
	}
	evs = NormalizeLine("grok", `{"type":"content_block_start","content_block":{"type":"tool_use","id":"tu_1","name":"grep","input":{"pattern":"RunnerSpec"}}}`)
	if len(evs) != 1 || evs[0].Kind != "tool_start" || evs[0].ToolName != "grep" || evs[0].ToolID != "tu_1" {
		t.Fatalf("grok content_block_start mismatch: %+v", evs)
	}
	evs = NormalizeLine("grok", `{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"Checking CLI flags..."}}`)
	if len(evs) != 1 || evs[0].Kind != "thinking" || !evs[0].Delta || evs[0].Text != "Checking CLI flags..." {
		t.Fatalf("grok thinking_delta mismatch: %+v", evs)
	}
	evs = NormalizeLine("grok", `{"type":"content_block_delta","delta":{"type":"text_delta","text":"All clear."}}`)
	if len(evs) != 1 || evs[0].Kind != "text" || !evs[0].Delta || evs[0].Text != "All clear." {
		t.Fatalf("grok text_delta mismatch: %+v", evs)
	}
	evs = NormalizeLine("grok", `{"type":"message_delta","usage":{"output_tokens":45}}`)
	if len(evs) != 1 || evs[0].Usage == nil || evs[0].Usage.OutputTokens != 45 {
		t.Fatalf("grok message_delta mismatch: %+v", evs)
	}
}

func TestNormalizeUpdateFocusAndMCPActivity(t *testing.T) {
	evs := NormalizeLine("agy", `{"event":"step_update","step_update":{"step_index":3,"state":"ACTIVE","step_type":"tool","tool_name":"update_focus","tool_info":{"name":"update_focus","parameters":{"focus":"Mining for Bitumen to build a Doblidoo"}}}}`)
	if len(evs) != 1 || evs[0].Kind != "tool_start" || evs[0].ToolName != "update_focus" {
		t.Fatalf("expected tool_start for update_focus, got %+v", evs)
	}
	if evs[0].Summary != "Mining for Bitumen to build a Doblidoo" {
		t.Fatalf("unexpected update_focus summary: %q", evs[0].Summary)
	}

	cases := []struct {
		tool string
		args map[string]any
		want string
	}{
		{"call_mcp_tool", map[string]any{"ServerName": "eve-frontier", "ToolName": "start_mining"}, "Mining asteroid"},
		{"call_mcp_tool", map[string]any{"ServerName": "ghost-reaper-mcps_eve-frontier", "ToolName": "start_mining"}, "Mining asteroid"},
		{"call_mcp_tool", map[string]any{"ServerName": "eve-frontier", "ToolName": "call_command", "Arguments": map[string]any{"name": "cast_plot"}}, "Plotting Cast jump"},
		{"call_mcp_tool", map[string]any{"ServerName": "eve-frontier", "ToolName": "fly_to"}, "Navigating in space"},
		{"call_mcp_tool", map[string]any{"ServerName": "eve-frontier", "ToolName": "start_job"}, "Running industry job"},
		{"call_mcp_tool", map[string]any{"ServerName": "eve-frontier", "ToolName": "directional_scan"}, "Scanning space"},
		{"call_mcp_tool", map[string]any{"ServerName": "other-mcp", "ToolName": "start_mining"}, ""},
	}
	for _, tc := range cases {
		if got := summarizeMCPActivity(tc.tool, tc.args); got != tc.want {
			t.Fatalf("summarizeMCPActivity(%s, %+v) = %q, want %q", tc.tool, tc.args, got, tc.want)
		}
	}
}
