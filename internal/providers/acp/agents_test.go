package acp

import (
	"reflect"
	"testing"

	"mcode/internal/harness"
)

func TestAgentsMetadata(t *testing.T) {
	t.Parallel()
	agents := Agents()
	if len(agents) != 7 {
		t.Fatalf("expected 7 agents, got %d", len(agents))
	}

	// 验证可执行文件名
	expectedBinaries := map[Agent]string{
		AgentCline:    "cline",
		AgentCursor:   "cursor-agent",
		AgentOpenCode: "opencode",
		AgentGrok:     "grok",
		AgentDevin:    "devin",
		AgentVibe:     "vibe-acp",
		AgentDroid:    "droid",
	}
	for a, expected := range expectedBinaries {
		if got := DefaultBinary(a); got != expected {
			t.Errorf("DefaultBinary(%s) = %s, expected %s", a, got, expected)
		}
	}

	// 验证显示名称
	expectedNames := map[Agent]string{
		AgentCline:    "Cline",
		AgentCursor:   "Cursor",
		AgentOpenCode: "OpenCode",
		AgentGrok:     "Grok",
		AgentDevin:    "Devin",
		AgentVibe:     "Mistral Vibe",
		AgentDroid:    "Factory Droid",
	}
	for a, expected := range expectedNames {
		if got := DisplayName(a); got != expected {
			t.Errorf("DisplayName(%s) = %s, expected %s", a, got, expected)
		}
	}
}

func TestLaunchArgsMatrix(t *testing.T) {
	t.Parallel()
	tests := []struct {
		agent    Agent
		mode     harness.PermissionMode
		expected []string
	}{
		// Cline
		{AgentCline, harness.ModeReadOnly, []string{"--acp"}},
		{AgentCline, harness.ModeSupervised, []string{"--acp"}},
		{AgentCline, harness.ModeAutoAcceptEdits, []string{"--acp"}},
		{AgentCline, harness.ModeAuto, []string{"--acp"}},
		{AgentCline, harness.ModeFullAccess, []string{"--acp"}},

		// Droid
		{AgentDroid, harness.ModeReadOnly, []string{"exec", "--output-format", "acp"}},
		{AgentDroid, harness.ModeSupervised, []string{"exec", "--output-format", "acp"}},
		{AgentDroid, harness.ModeAutoAcceptEdits, []string{"exec", "--output-format", "acp"}},
		{AgentDroid, harness.ModeAuto, []string{"exec", "--output-format", "acp"}},
		{AgentDroid, harness.ModeFullAccess, []string{"exec", "--output-format", "acp"}},

		{AgentAgy, harness.ModeReadOnly, []string{"acp", "--disable-telemetry"}},
		{AgentAgy, harness.ModeSupervised, []string{"acp", "--disable-telemetry"}},
		{AgentAgy, harness.ModeAutoAcceptEdits, []string{"acp", "--disable-telemetry"}},
		{AgentAgy, harness.ModeAuto, []string{"acp", "--disable-telemetry"}},
		{AgentAgy, harness.ModeFullAccess, []string{"acp", "--disable-telemetry"}},

		// Cursor
		{AgentCursor, harness.ModeReadOnly, []string{"acp"}},
		{AgentCursor, harness.ModeSupervised, []string{"acp"}},
		{AgentCursor, harness.ModeAutoAcceptEdits, []string{"--auto-review", "acp"}},
		{AgentCursor, harness.ModeAuto, []string{"--auto-review", "acp"}},
		{AgentCursor, harness.ModeFullAccess, []string{"--force", "acp"}},

		// Grok
		{AgentGrok, harness.ModeReadOnly, []string{"--permission-mode", "default", "agent", "stdio"}},
		{AgentGrok, harness.ModeSupervised, []string{"--permission-mode", "default", "agent", "stdio"}},
		{AgentGrok, harness.ModeAutoAcceptEdits, []string{"--permission-mode", "auto", "agent", "stdio"}},
		{AgentGrok, harness.ModeAuto, []string{"--permission-mode", "auto", "agent", "stdio"}},
		{AgentGrok, harness.ModeFullAccess, []string{"agent", "--always-approve", "stdio"}},

		// Devin
		{AgentDevin, harness.ModeReadOnly, []string{"--permission-mode", "auto", "acp"}},
		{AgentDevin, harness.ModeSupervised, []string{"--permission-mode", "auto", "acp"}},
		{AgentDevin, harness.ModeAutoAcceptEdits, []string{"--permission-mode", "smart", "acp"}},
		{AgentDevin, harness.ModeAuto, []string{"--permission-mode", "smart", "acp"}},
		{AgentDevin, harness.ModeFullAccess, []string{"--permission-mode", "dangerous", "acp"}},

		// Vibe
		{AgentVibe, harness.ModeReadOnly, []string{}},
		{AgentVibe, harness.ModeSupervised, []string{}},
		{AgentVibe, harness.ModeAutoAcceptEdits, []string{}},
		{AgentVibe, harness.ModeAuto, []string{}},
		{AgentVibe, harness.ModeFullAccess, []string{}},

		// OpenCode
		{AgentOpenCode, harness.ModeReadOnly, []string{"acp"}},
		{AgentOpenCode, harness.ModeSupervised, []string{"acp"}},
		{AgentOpenCode, harness.ModeAutoAcceptEdits, []string{"acp"}},
		{AgentOpenCode, harness.ModeAuto, []string{"acp"}},
		{AgentOpenCode, harness.ModeFullAccess, []string{"acp"}},
	}

	for _, tc := range tests {
		got := LaunchArgs(tc.agent, tc.mode)
		if !reflect.DeepEqual(got, tc.expected) {
			t.Errorf("LaunchArgs(%s, %s) = %v, expected %v", tc.agent, tc.mode, got, tc.expected)
		}
	}
}

func TestAgentCapabilities(t *testing.T) {
	t.Parallel()
	tests := []struct {
		agent Agent
		want  Capabilities
	}{
		{AgentDroid, Capabilities{SupportsPlanMode: true, SupportsSubagents: true}},
		{AgentOpenCode, Capabilities{SupportsPlanMode: true, SupportsSubagents: true}},
		{AgentCursor, Capabilities{SupportsPlanMode: true, SupportsSubagents: false}},
		{AgentCline, Capabilities{SupportsPlanMode: true, SupportsSubagents: false}},
		{AgentGrok, Capabilities{SupportsPlanMode: true, SupportsSubagents: false}},
		{AgentDevin, Capabilities{SupportsPlanMode: true, SupportsSubagents: false}},
		{AgentVibe, Capabilities{SupportsPlanMode: true, SupportsSubagents: false}},
		{"unknown", Capabilities{}},
	}
	for _, tc := range tests {
		if got := AgentCapabilities(tc.agent); got != tc.want {
			t.Errorf("AgentCapabilities(%s) = %+v, expected %+v", tc.agent, got, tc.want)
		}
	}
}

func TestAgyPlanTurnLaunchArgs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		agent    Agent
		turn     harness.Turn
		wantArgs []any
	}{
		{
			name:  "agy plan turn with fullAccess exit mode",
			agent: AgentAgy,
			turn: harness.Turn{
				Mode:            harness.ModeReadOnly,
				InteractionMode: "plan",
				PlanExitMode:    harness.ModeFullAccess,
			},
			wantArgs: []any{"acp", "--disable-telemetry"},
		},
		{
			name:  "agy plan turn with auto exit mode",
			agent: AgentAgy,
			turn: harness.Turn{
				Mode:            harness.ModeReadOnly,
				InteractionMode: "plan",
				PlanExitMode:    harness.ModeAuto,
			},
			wantArgs: []any{"acp", "--disable-telemetry"},
		},
		{
			name:  "agy normal fullAccess turn",
			agent: AgentAgy,
			turn: harness.Turn{
				Mode: harness.ModeFullAccess,
			},
			wantArgs: []any{"acp", "--disable-telemetry"},
		},
		{
			name:  "devin plan turn keeps readonly launch args",
			agent: AgentDevin,
			turn: harness.Turn{
				Mode:         harness.ModeReadOnly,
				PlanExitMode: harness.ModeFullAccess,
			},
			wantArgs: []any{"--permission-mode", "auto", "acp"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			messages, _, err := runACPFeature(t, "feature_agy", tc.agent, tc.turn, func(opts *Options) {
				opts.ExtraArgs = nil
				opts.TurnArgs = nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := messages[0]["args"]; !reflect.DeepEqual(got, tc.wantArgs) {
				t.Fatalf("%s args = %v, want %v", tc.agent, got, tc.wantArgs)
			}
		})
	}
}

// 显式空数组表示该 Agent 不接受参数，不能回落到未知 agent 的默认 "acp"。
func TestAgentLaunchArgsExplicitEmpty(t *testing.T) {
	t.Parallel()
	unknown := Agent("acme")
	if got := agentLaunchArgs(unknown, Options{}, harness.ModeSupervised); !reflect.DeepEqual(got, []string{"acp"}) {
		t.Fatalf("未配置参数 = %v, 应回落到默认 acp", got)
	}
	if got := agentLaunchArgs(unknown, Options{Args: []string{}}, harness.ModeSupervised); len(got) != 0 {
		t.Fatalf("显式空数组 = %v, 应不带参数", got)
	}
	if got := agentLaunchArgs(unknown, Options{Args: []string{"--stdio"}}, harness.ModeSupervised); !reflect.DeepEqual(got, []string{"--stdio"}) {
		t.Fatalf("显式参数 = %v, 应整体替换默认值", got)
	}
}

func TestExtraEnvAgyDisablesAutoUpdate(t *testing.T) {
	t.Parallel()
	got := ExtraEnv(AgentAgy)
	for _, env := range got {
		if env == "AGY_CLI_DISABLE_AUTO_UPDATE=true" {
			return
		}
	}
	t.Fatalf("ExtraEnv(AgentAgy) = %v, want AGY_CLI_DISABLE_AUTO_UPDATE=true", got)
}
