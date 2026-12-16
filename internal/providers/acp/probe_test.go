package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestConfigOptionModels(t *testing.T) {
	got := configOptionModels([]map[string]any{groupedModelOption("dewuopenai/kimi-k2")})
	want := []ProbedModel{
		{ID: "dewuopenai/deepseek-v4-flash", Name: "deepseek-v4-flash", Description: "1000000 tokens"},
		{ID: "dewuopenai/kimi-k2", Name: "kimi-k2", Description: "256000 tokens", Current: true},
		{ID: "dewuai/glm-5", Name: "glm-5"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("configOptionModels() = %+v, want %+v", got, want)
	}
	if got := configOptionModels(nil); got != nil {
		t.Fatalf("空 configOptions 应返回 nil，got %+v", got)
	}
}

func TestProbeModelsConfigOptionEfforts(t *testing.T) {
	trace := filepath.Join(t.TempDir(), "trace.jsonl")
	h := New(Options{
		Agent:                AgentVibe,
		Binary:               os.Args[0],
		DisableLaunchSpacing: true,
		Env:                  []string{fakeACPEnv + "=feature_probe_config_efforts", "MCODE_TEST_ACP_TRACE=" + trace},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	got, err := h.ProbeModels(ctx)
	if err != nil {
		t.Fatalf("ProbeModels failed: %v", err)
	}
	want := []ProbedModel{
		{
			ID:            "model-a",
			Name:          "Model A",
			Efforts:       []string{"off", "low", "high", "max"},
			DefaultEffort: "max",
			Current:       true,
		},
		{
			ID:            "model-b",
			Name:          "Model B",
			Efforts:       []string{"low", "medium", "high"},
			DefaultEffort: "medium",
			Current:       false,
		},
		{
			ID:      "model-c",
			Name:    "Model C",
			Current: false,
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ProbeModels() = %#v, want %#v", got, want)
	}

	data, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	var messages []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			t.Fatal(err)
		}
		messages = append(messages, msg)
	}
	configs := featureParams(messages, "session/set_config_option")
	if len(configs) != 4 {
		t.Fatalf("session/set_config_option count = %d, want 4: %v", len(configs), configs)
	}
	if configs[2]["configId"] != "model" || configs[2]["value"] != "model-a" {
		t.Fatalf("restore model call = %v, want model=model-a", configs[2])
	}
	if configs[3]["configId"] != "thinking" || configs[3]["value"] != "max" {
		t.Fatalf("restore thinking call = %v, want thinking=max", configs[3])
	}
}
func TestModelCatalogFromSession(t *testing.T) {
	standard := []ProbedModel{
		{ID: "claude-sonnet", Name: "Claude Sonnet", Description: "default choice", Current: false},
		{ID: "claude-opus", Name: "Claude Opus", Current: true},
	}

	tests := []struct {
		name string
		in   func() (*acpSessionModels, []map[string]any)
		want func(t *testing.T, got []ProbedModel)
	}{
		{
			name: "availableModels only",
			in: func() (*acpSessionModels, []map[string]any) {
				return &acpSessionModels{
					CurrentModelID: "claude-opus",
					AvailableModels: []acpSessionModel{
						{ModelID: "claude-sonnet", Name: "Claude Sonnet", Description: "default choice"},
						{ModelID: "claude-opus", Name: "Claude Opus"},
						{ModelID: "  "},
					},
				}, nil
			},
			want: func(t *testing.T, got []ProbedModel) {
				if len(got) != 2 {
					t.Fatalf("got %d models, want 2", len(got))
				}
				if !reflect.DeepEqual(got, standard) {
					t.Fatalf("got %+v, want %+v", got, standard)
				}
			},
		},
		{
			name: "configOptions only",
			in: func() (*acpSessionModels, []map[string]any) {
				return nil, configOptionsOnlySession("dewuopenai/deepseek-v4.1-flash")
			},
			want: func(t *testing.T, got []ProbedModel) {
				if len(got) != 30 {
					t.Fatalf("got %d models, want 30", len(got))
				}
				if got[0].ID != "google/gemini-2.5-pro" || got[0].Name != "google/gemini-2.5-pro" {
					t.Fatalf("first model = %+v", got[0])
				}
				if got[1].ID != "google/gemini-2.5-flash" {
					t.Fatalf("second model = %+v", got[1])
				}
				if got[2].ID != "dewuopenai/deepseek-v4.1-flash" || !got[2].Current {
					t.Fatalf("current model = %+v", got[2])
				}
				current := 0
				for _, m := range got {
					if m.Current {
						current++
						if m.ID != "dewuopenai/deepseek-v4.1-flash" {
							t.Fatalf("unexpected current model %q", m.ID)
						}
					}
				}
				if current != 1 {
					t.Fatalf("got %d current models, want 1", current)
				}
			},
		},
		{
			name: "availableModels wins over configOptions",
			in: func() (*acpSessionModels, []map[string]any) {
				return &acpSessionModels{
					CurrentModelID:  "claude-opus",
					AvailableModels: []acpSessionModel{{ModelID: "claude-sonnet", Name: "Claude Sonnet", Description: "default choice"}, {ModelID: "claude-opus", Name: "Claude Opus"}},
				}, configOptionsOnlySession("dewuopenai/deepseek-v4.1-flash")
			},
			want: func(t *testing.T, got []ProbedModel) {
				if len(got) != 2 || !reflect.DeepEqual(got, standard) {
					t.Fatalf("got %+v, want %+v", got, standard)
				}
			},
		},
		{
			name: "neither source",
			in: func() (*acpSessionModels, []map[string]any) {
				return &acpSessionModels{}, nil
			},
			want: func(t *testing.T, got []ProbedModel) {
				if got != nil {
					t.Fatalf("got %+v, want nil", got)
				}
			},
		},
		{
			name: "configOptions without a model option",
			in: func() (*acpSessionModels, []map[string]any) {
				return nil, []map[string]any{{
					"id":       "thought_level",
					"category": "thought_level",
					"type":     "select",
					"options":  []any{map[string]any{"value": "low"}, map[string]any{"value": "high"}},
				}}
			},
			want: func(t *testing.T, got []ProbedModel) {
				if got != nil {
					t.Fatalf("got %+v, want nil", got)
				}
			},
		},
		{
			name: "grouped model options",
			in: func() (*acpSessionModels, []map[string]any) {
				return nil, []map[string]any{groupedModelOption("dewuopenai/deepseek-v4-flash")}
			},
			want: func(t *testing.T, got []ProbedModel) {
				want := []ProbedModel{
					{ID: "dewuopenai/deepseek-v4-flash", Name: "deepseek-v4-flash", Description: "1000000 tokens", Current: true},
					{ID: "dewuopenai/kimi-k2", Name: "kimi-k2", Description: "256000 tokens"},
					{ID: "dewuai/glm-5", Name: "glm-5"},
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("got %+v, want %+v", got, want)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			models, options := tc.in()
			tc.want(t, modelCatalogFromSession(models, options))
		})
	}
}

// TestProbeModelsUsesConfiguredLaunchAndEnv 保证探测用的启动参数与环境变量与真实会话一致：
// 自定义 Agent 的 ACP 入口往往不是默认的 "acp" 子命令（有些用 --acp），也可能需要额外环境变量。
func TestProbeModelsUsesConfiguredLaunchAndEnv(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "probe.log")
	h := New(Options{
		Agent:  Agent("custom-probe-agent"),
		Binary: os.Args[0],
		Args:   []string{"-test.run=^$", "acp-flag"},
		Env: []string{
			fakeACPEnv + "=catalog",
			"MCODE_TEST_FAKE_ACP_ARGS_LOG=" + logPath,
			"MCODE_TEST_FAKE_ACP_ENV_MARKER=env-marker",
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	models, err := h.ProbeModels(ctx)
	if err != nil {
		t.Fatalf("ProbeModels: %v", err)
	}
	if len(models) != 1 || models[0].ID != "vendor/probed-model" || !models[0].Current {
		t.Fatalf("unexpected catalog: %+v", models)
	}

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("读取探测子进程记录失败: %v", err)
	}
	record := string(data)
	if !strings.Contains(record, "acp-flag") {
		t.Fatalf("探测未使用配置的启动参数: %s", record)
	}
	if !strings.Contains(record, "env-marker") {
		t.Fatalf("探测未传递配置的环境变量: %s", record)
	}
}

// 显式空参数不能被 probeModels 的 len==0 判断重新塞回默认 "acp"。
func TestProbeModelsKeepsExplicitEmptyArgs(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "probe.log")
	h := New(Options{
		Agent:  Agent("custom-probe-agent"),
		Binary: os.Args[0],
		Args:   []string{"-test.run=^$"},
		Env: []string{
			fakeACPEnv + "=catalog",
			"MCODE_TEST_FAKE_ACP_ARGS_LOG=" + logPath,
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := h.ProbeModels(ctx); err != nil {
		t.Fatalf("ProbeModels: %v", err)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("读取探测子进程记录失败: %v", err)
	}
	want := "argv=" + os.Args[0] + " -test.run=^$\n"
	if !strings.HasPrefix(string(data), want) {
		t.Fatalf("显式空参数被补回了默认参数: %s", data)
	}
}

// configOptionsOnlySession 复刻只有 configOptions 的 session/new 应答形状：
// 不返回 models，而是用 category 为 model 的 select 配置项广告 30 个模型。
func configOptionsOnlySession(current string) []map[string]any {
	entries := make([]any, 0, 30)
	for i := 0; i < 30; i++ {
		value := fmt.Sprintf("vendor/model-%02d", i)
		switch i {
		case 0:
			value = "google/gemini-2.5-pro"
		case 1:
			value = "google/gemini-2.5-flash"
		case 2:
			value = "dewuopenai/deepseek-v4.1-flash"
		}
		entries = append(entries, map[string]any{"value": value, "name": value})
	}
	return []map[string]any{{
		"id":           "model",
		"name":         "Model",
		"category":     "model",
		"type":         "select",
		"currentValue": current,
		"options":      entries,
	}}
}

// groupedModelOption 复刻一层分组的模型项：组对象没有 value，
// 真正的条目在组的 options 里。
func groupedModelOption(current string) map[string]any {
	return map[string]any{
		"id":           "model",
		"name":         "Model",
		"category":     "model",
		"type":         "select",
		"currentValue": current,
		"options": []any{
			map[string]any{
				"group": "dewuopenai",
				"name":  "dewuopenai",
				"options": []any{
					map[string]any{"value": "dewuopenai/deepseek-v4-flash", "name": "deepseek-v4-flash", "description": "1000000 tokens"},
					map[string]any{"value": "dewuopenai/kimi-k2", "name": "kimi-k2", "description": "256000 tokens"},
				},
			},
			map[string]any{
				"group": "dewuai",
				"name":  "dewuai",
				"options": []any{
					map[string]any{"value": "dewuai/glm-5", "name": "glm-5"},
				},
			},
		},
	}
}
