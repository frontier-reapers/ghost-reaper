package runner

import (
	"reflect"
	"strings"
	"testing"
)

func TestCatalogBuildArgsModelAndThinking(t *testing.T) {
	tests := []struct {
		runnerID string
		opts     RunOptions
		want     []string
		wantRes  []string
	}{
		{
			runnerID: "agy",
			opts:     RunOptions{Model: "gemini-4-neon-high", ThinkingLevel: "high", SkipPermissions: true},
			want:     []string{"-p", "scan", "--output-format", "stream-json", "--model", "gemini-4-neon-high", "--effort", "high", "--dangerously-skip-permissions"},
			wantRes:  []string{"--conversation", "sess-1", "-p", "yes", "--output-format", "stream-json", "--model", "gemini-4-neon-high", "--effort", "high", "--dangerously-skip-permissions"},
		},
		{
			runnerID: "pi",
			opts:     RunOptions{Model: "anthropic/claude-sonnet-4", ThinkingLevel: "xhigh", SkipPermissions: true},
			want:     []string{"-p", "--mode", "json", "--model", "anthropic/claude-sonnet-4", "--thinking", "xhigh", "--approve", "--", "scan"},
			wantRes:  []string{"--session", "sess-1", "-p", "--mode", "json", "--model", "anthropic/claude-sonnet-4", "--thinking", "xhigh", "--approve", "--", "yes"},
		},
		{
			runnerID: "codex",
			opts:     RunOptions{Model: "gpt-5.4", ThinkingLevel: "medium", SkipPermissions: true},
			want:     []string{"exec", "--json", "-m", "gpt-5.4", "-c", "model_reasoning_effort=medium", "--dangerously-bypass-approvals-and-sandbox", "-"},
			wantRes:  []string{"exec", "resume", "--json", "-m", "gpt-5.4", "-c", "model_reasoning_effort=medium", "--dangerously-bypass-approvals-and-sandbox", "sess-1", "-"},
		},
		{
			runnerID: "claude",
			opts:     RunOptions{Model: "sonnet", ThinkingLevel: "max", SkipPermissions: false},
			want:     []string{"-p", "--output-format", "stream-json", "--verbose", "--model", "sonnet", "--effort", "max"},
			wantRes:  []string{"-r", "sess-1", "-p", "--output-format", "stream-json", "--verbose", "--model", "sonnet", "--effort", "max"},
		},
		{
			runnerID: "gemini",
			opts:     RunOptions{Model: "gemini-2.5-pro", SkipPermissions: false},
			want:     []string{"-p", "scan", "--output-format", "stream-json", "--model", "gemini-2.5-pro"},
			wantRes:  []string{"--resume", "sess-1", "-p", "yes", "--output-format", "stream-json", "--model", "gemini-2.5-pro"},
		},
		{
			runnerID: "opencode",
			opts:     RunOptions{Model: "anthropic/claude-sonnet-5-5", ThinkingLevel: "high", SkipPermissions: true},
			want:     []string{"run", "--format", "json", "--model", "anthropic/claude-sonnet-5-5", "--variant", "high", "scan"},
			wantRes:  []string{"run", "--session", "sess-1", "--format", "json", "--model", "anthropic/claude-sonnet-5-5", "--variant", "high", "yes"},
		},
		{
			runnerID: "grok",
			opts:     RunOptions{Model: "grok-4.6", ThinkingLevel: "high", SkipPermissions: true},
			want:     []string{"--no-auto-update", "--no-alt-screen", "-p", "scan", "--output-format", "streaming-messages-json", "--model", "grok-4.6", "--effort", "high", "--yolo"},
			wantRes:  []string{"--no-auto-update", "--no-alt-screen", "--resume", "sess-1", "-p", "yes", "--output-format", "streaming-messages-json", "--model", "grok-4.6", "--effort", "high", "--yolo"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.runnerID, func(t *testing.T) {
			spec, ok := LookupSpec(tc.runnerID)
			if !ok {
				t.Fatalf("missing runner spec %q", tc.runnerID)
			}
			got := spec.BuildArgs("scan", tc.opts)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("BuildArgs mismatch:\ngot:  %#v\nwant: %#v", got, tc.want)
			}
			if spec.BuildResumeArgs != nil {
				gotRes := spec.BuildResumeArgs("sess-1", "yes", tc.opts)
				if !reflect.DeepEqual(gotRes, tc.wantRes) {
					t.Fatalf("BuildResumeArgs mismatch:\ngot:  %#v\nwant: %#v", gotRes, tc.wantRes)
				}
			}
		})
	}
}

func TestValidateThinkingLevel(t *testing.T) {
	agySpec, _ := LookupSpec("agy")
	if got, ok := agySpec.ValidateThinkingLevel("HIGH"); !ok || got != "high" {
		t.Fatalf("expected (high, true), got (%q, %v)", got, ok)
	}
	if _, ok := agySpec.ValidateThinkingLevel("ultra"); ok {
		t.Fatalf("expected invalid thinking level for agy")
	}

	gemSpec, _ := LookupSpec("gemini")
	if got, ok := gemSpec.ValidateThinkingLevel(""); !ok || got != "" {
		t.Fatalf("expected empty thinking level allowed for gemini, got (%q, %v)", got, ok)
	}
	if _, ok := gemSpec.ValidateThinkingLevel("high"); ok {
		t.Fatalf("expected gemini to reject CLI thinking level")
	}
}

func TestParseAgyAndPiModelsOutput(t *testing.T) {
	agyRaw := strings.Join([]string{
		"gemini-4-neon-high\tGemini 4 Neon (High)",
		"claude-sonnet-4\tClaude Sonnet 4",
		"  ",
		"gemini-4-neon-high\tDuplicate Ignored",
	}, "\n")
	agyModels := parseAgyModelsOutput(agyRaw)
	if len(agyModels) != 2 {
		t.Fatalf("expected 2 deduplicated agy models, got %d: %+v", len(agyModels), agyModels)
	}
	if agyModels[0].ID != "gemini-4-neon-high" || agyModels[0].Label != "Gemini 4 Neon (High)" {
		t.Fatalf("unexpected first agy model: %+v", agyModels[0])
	}

	piRaw := strings.Join([]string{
		"provider       model                     context  max-out  thinking  images",
		"anthropic      claude-sonnet-4           200K     64K      yes       yes",
		"openai         gpt-5.4                   272K     128K     yes       yes",
		"openrouter     amazon/nova-lite-v1       300K     5.1K     no        yes",
		"anthropic      claude-sonnet-4           200K     64K      yes       yes",
	}, "\n")
	piModels := parsePiModelsOutput(piRaw)
	if len(piModels) != 3 {
		t.Fatalf("expected 3 deduplicated pi models, got %d: %+v", len(piModels), piModels)
	}
	if piModels[0].ID != "anthropic/claude-sonnet-4" || piModels[0].Group != "anthropic" || piModels[0].SupportsThinking == nil || !*piModels[0].SupportsThinking {
		t.Fatalf("unexpected first pi model: %+v", piModels[0])
	}
	if piModels[2].ID != "openrouter/amazon/nova-lite-v1" || piModels[2].SupportsThinking == nil || *piModels[2].SupportsThinking {
		t.Fatalf("expected non-thinking pi model flag false, got %+v", piModels[2])
	}
}

func TestParseHelpAndCodexCapabilities(t *testing.T) {
	agyHelp := "  --effort  Reasoning effort for the current CLI session (none|low|medium|high|xhigh|max)\n"
	if got := parseAgyHelpThinkingLevels(agyHelp); !reflect.DeepEqual(got, []string{"none", "low", "medium", "high", "xhigh", "max"}) {
		t.Fatalf("parseAgyHelpThinkingLevels = %#v", got)
	}

	piHelp := "  --thinking <level>  Set thinking level: off, minimal, low, medium, high, xhigh, max\n"
	if got := parsePiHelpThinkingLevels(piHelp); !reflect.DeepEqual(got, []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}) {
		t.Fatalf("parsePiHelpThinkingLevels = %#v", got)
	}

	rpcLine := []byte(`{"id":2,"result":{"data":[
		{"id":"gpt-6.3-astra","displayName":"GPT-6.3-Astra","hidden":false,"isDefault":true,"defaultReasoningEffort":"low","supportedReasoningEfforts":[{"reasoningEffort":"low"},{"reasoningEffort":"ultra"},{"reasoningEffort":"persistent"}]},
		{"id":"hidden-model","displayName":"Hidden","hidden":true,"supportedReasoningEfforts":[{"reasoningEffort":"low"}]},
		{"id":"gpt-no-think","displayName":"GPT No Think","hidden":false,"supportedReasoningEfforts":[]}
	]}}`)
	models, union := parseCodexAppServerModels(rpcLine)
	if len(models) != 2 {
		t.Fatalf("expected 2 visible codex models, got %d: %+v", len(models), models)
	}
	if models[0].ID != "gpt-6.3-astra" || !models[0].IsDefault || models[0].DefaultThinking != "low" {
		t.Fatalf("unexpected primary codex model: %+v", models[0])
	}
	if models[1].SupportsThinking == nil || *models[1].SupportsThinking {
		t.Fatalf("expected non-thinking codex model false: %+v", models[1])
	}
	if !reflect.DeepEqual(union, []string{"low", "ultra", "persistent"}) {
		t.Fatalf("unexpected codex union levels: %#v", union)
	}

	cacheJSON := []byte(`{"models":[
		{"slug":"gpt-6.2-sol","display_name":"GPT-6.2-Sol","visibility":"list","default_reasoning_level":"medium","supported_reasoning_levels":[{"effort":"low"},{"effort":"medium"},{"effort":"ultra"}]},
		{"slug":"gpt-secret","display_name":"Secret","visibility":"hide","supported_reasoning_levels":[{"effort":"max"}]}
	]}`)
	cModels, cUnion := parseCodexModelsCache(cacheJSON)
	if len(cModels) != 1 || cModels[0].ID != "gpt-6.2-sol" || !reflect.DeepEqual(cUnion, []string{"low", "medium", "ultra"}) {
		t.Fatalf("unexpected cache parse: models=%+v union=%+v", cModels, cUnion)
	}

	// Per-model validation
	codexSpec, _ := LookupSpec("codex")
	codexInfo := RunnerInfo{
		ID:               "codex",
		SupportsThinking: true,
		ThinkingLevels:   union,
		Models:           models,
	}
	if got, ok := ValidateThinkingForRunner(codexInfo, codexSpec, "gpt-6.3-astra", "PERSISTENT"); !ok || got != "persistent" {
		t.Fatalf("expected persistent valid for gpt-6.3-astra, got (%q, %v)", got, ok)
	}
	if _, ok := ValidateThinkingForRunner(codexInfo, codexSpec, "gpt-no-think", "low"); ok {
		t.Fatalf("expected thinking rejected for non-thinking model")
	}
}

func TestInferAndAnnotateEncodedThinking(t *testing.T) {
	cases := []struct {
		modelID string
		want    string
	}{
		{"gemini-4-neon-high", "high"},
		{"claude-opus-5-5-low", "low"},
		{"claude-sonnet-5-5-xhigh", "xhigh"},
		{"openai/gpt-5:medium", "medium"},
		{"gpt-6.2-sol", ""},
		{"gemini-pro-orchestrator-neon", ""},
	}
	for _, tc := range cases {
		if got := InferEncodedThinking(tc.modelID); got != tc.want {
			t.Fatalf("InferEncodedThinking(%q) = %q, want %q", tc.modelID, got, tc.want)
		}
	}

	agyAnnotated, agyEncoded := annotateEncodedThinking([]ModelOption{
		{ID: "gemini-4-neon-high", Label: "Gemini 4 Neon (High)"},
		{ID: "claude-opus-5-5-low", Label: "Claude Opus 5.5 (Low)"},
		{ID: "gemini-pro-orchestrator-neon", Label: "Orchestrator (Neon)"},
	})
	if !agyEncoded || agyAnnotated[0].EncodedThinking != "high" || agyAnnotated[1].EncodedThinking != "low" || agyAnnotated[2].EncodedThinking != "" {
		t.Fatalf("unexpected agy annotation: encoded=%v models=%+v", agyEncoded, agyAnnotated)
	}

	_, codexEncoded := annotateEncodedThinking([]ModelOption{
		{ID: "gpt-6.2-sol", Label: "GPT-6.2-Sol"},
		{ID: "gpt-6.2-astra", Label: "GPT-6.2-Astra"},
	})
	if codexEncoded {
		t.Fatalf("expected codex models not to report thinking_encoded_in_model")
	}
}

func TestOpenCodeAndGrokCapabilities(t *testing.T) {
	ocSpec, ok := LookupSpec("opencode")
	if !ok || ocSpec.BuildEnv == nil {
		t.Fatalf("expected opencode spec with BuildEnv")
	}
	if env := ocSpec.BuildEnv(RunOptions{SkipPermissions: true}); len(env) != 1 || env[0] != `OPENCODE_PERMISSION={"*":"allow"}` {
		t.Fatalf("unexpected opencode BuildEnv(skip=true): %#v", env)
	}
	if env := ocSpec.BuildEnv(RunOptions{SkipPermissions: false}); len(env) != 0 {
		t.Fatalf("expected empty opencode BuildEnv when skip=false, got %#v", env)
	}

	ocModels := parseOpenCodeModelsOutput("Usage: opencode models\nanthropic/claude-sonnet-5-5\nopenai/gpt-5\nanthropic/claude-sonnet-5-5\n")
	if len(ocModels) != 2 || ocModels[0].Group != "anthropic" || ocModels[0].Label != "claude-sonnet-5-5" {
		t.Fatalf("unexpected parseOpenCodeModelsOutput: %+v", ocModels)
	}
	if lvls, hasFlag := parseOpenCodeHelpThinkingLevels("  --variant  provider reasoning variant (low, medium, high, max)\n"); !hasFlag || !reflect.DeepEqual(lvls, []string{"low", "medium", "high", "max"}) {
		t.Fatalf("unexpected parseOpenCodeHelpThinkingLevels: has=%v lvls=%#v", hasFlag, lvls)
	}

	grokModels := parseGrokModelsOutput("Fetching models...\ngrok-4.6\tGrok 4.6\nxai/grok-4.7\ngrok-4.6\tDuplicate\n")
	if len(grokModels) != 2 || grokModels[0].ID != "grok-4.6" || grokModels[1].Group != "xai" {
		t.Fatalf("unexpected parseGrokModelsOutput: %+v", grokModels)
	}
	if lvls, hasFlag := parseGrokHelpThinkingLevels("  --effort  reasoning level (low|medium|high)\n"); !hasFlag || !reflect.DeepEqual(lvls, []string{"low", "medium", "high"}) {
		t.Fatalf("unexpected parseGrokHelpThinkingLevels: has=%v lvls=%#v", hasFlag, lvls)
	}
	if _, hasFlag := parseGrokHelpThinkingLevels("  -m, --model <MODEL>  Model to use\n"); hasFlag {
		t.Fatalf("expected hasFlag=false when --effort is absent from help")
	}
}
