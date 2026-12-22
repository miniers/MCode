package cline

import (
	"testing"

	"mcode/internal/providers/acp"
)

func TestSeedModels(t *testing.T) {
	models := SeedModels()
	if len(models) != 4 {
		t.Fatalf("期望 4 个模型，实际 %+v", models)
	}
	wantIDs := []string{
		"cline-pass/deepseek-v4.1-flash",
		"cline-pass/deepseek-v4-pro",
		"cline-pass/mimo-v2.6-flash",
		"cline-pass/glm-5.3",
	}
	wantNames := []string{"DeepSeek V4.1 Flash", "DeepSeek V4 Pro", "MiMo-V2.6-Flash", "GLM-5.3"}
	for i, want := range wantIDs {
		if models[i].ID != want || models[i].Name != wantNames[i] {
			t.Errorf("第 %d 项不符: %+v", i, models[i])
		}
		if models[i].Detail == "" {
			t.Errorf("第 %d 项缺少 detail: %+v", i, models[i])
		}
	}
	for i, model := range models {
		wantDefault := i == 0
		if model.Default != wantDefault {
			t.Errorf("第 %d 项 Default = %v，期望 %v", i, model.Default, wantDefault)
		}
	}

	// 每次调用返回副本：改动一次的结果不影响下一次。
	models[0].Name = "changed"
	models[0].Default = false
	if again := SeedModels(); again[0].Name != "DeepSeek V4.1 Flash" || !again[0].Default {
		t.Errorf("返回值被共享: %+v", again[0])
	}
}

func TestProbedModelsDefault(t *testing.T) {
	got := probedModels([]acp.ProbedModel{
		{ID: "cline-pass/glm-5.3", Name: "GLM-5.3"},
		{ID: "anthropic/claude-opus-5-5", Current: true},
	})
	if len(got) != 2 || got[0].Default || !got[1].Default || got[1].Name != "claude-opus-5-5" {
		t.Fatalf("current model should be default and nameless rows use the id tail: %+v", got)
	}
	got = probedModels([]acp.ProbedModel{{ID: "a/b"}, {ID: "a/c"}})
	if !got[0].Default || got[1].Default {
		t.Fatalf("first row should default when none is current: %+v", got)
	}
}

// 标记次要模型：保留全部模型、当前渠道的主模型在前且全部非次要，默认只落在主模型上。
func TestMarkProviderModelsSecondary(t *testing.T) {
	got := markProviderModels([]Model{
		{ID: "cline-free/glm-5.3", Default: true},
		{ID: "cline-pass/deepseek-v4.1-flash"},
		{ID: "cline-free/kimi-k3"},
		{ID: "cline-pass/opus-5"},
	}, "cline-pass")
	wantIDs := []string{"cline-pass/deepseek-v4.1-flash", "cline-pass/opus-5", "cline-free/glm-5.3", "cline-free/kimi-k3"}
	if len(got) != len(wantIDs) {
		t.Fatalf("应保留全部模型: %+v", got)
	}
	for i, id := range wantIDs {
		if got[i].ID != id {
			t.Fatalf("第 %d 个模型应为 %q，实际 %+v", i, id, got)
		}
	}
	if got[0].Secondary || got[1].Secondary {
		t.Fatalf("当前渠道的模型不应标为次要: %+v", got)
	}
	if !got[2].Secondary || !got[3].Secondary {
		t.Fatalf("其他渠道的模型应标为次要: %+v", got)
	}
	// 原默认落在次要模型上：清掉，改由第一个主模型兜底。
	if !got[0].Default || got[2].Default || got[3].Default {
		t.Fatalf("默认只应落在主模型上: %+v", got)
	}

	// 主模型自带默认时保持不动。
	got = markProviderModels([]Model{
		{ID: "cline-pass/a", Default: true},
		{ID: "cline-free/b", Default: true},
	}, "cline-pass")
	if !got[0].Default || got[1].Default || got[0].Secondary || !got[1].Secondary {
		t.Fatalf("主模型的默认应保留、次要模型的默认应清掉: %+v", got)
	}

	// 没有任何主模型时原样返回，全部保持非次要。
	got = markProviderModels([]Model{{ID: "cline-free/a", Default: true}, {ID: "stealth/b"}}, "cline-pass")
	if got[0].Secondary || got[1].Secondary || !got[0].Default || got[0].ID != "cline-free/a" || got[1].ID != "stealth/b" {
		t.Fatalf("没有主模型时应原样返回: %+v", got)
	}
}
