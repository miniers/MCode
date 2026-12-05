package mcodeui

import "testing"

// agentMagpieCodexTestSetting 构造 codex 的 Magpie 设置：一个端点一个模型，支持写全局配置。
func agentMagpieCodexTestSetting() AgentMagpieSetting {
	return AgentMagpieSetting{
		Agent: "codex",
		Mode:  "inject",
		Endpoints: []PiMagpieEndpoint{
			{
				ID:         "jp",
				Name:       "JP 网关",
				ProviderID: "magpie-jp",
				Models:     []PiMagpieModel{{ID: "auto/gpt-5", Name: "JP GPT-5"}},
				Selected:   []string{"auto/gpt-5"},
			},
		},
		Global: AgentMagpieGlobal{
			Supported: true,
			State:     "none",
			Path:      "/home/me/.codex/config.toml",
		},
	}
}

func TestSettings_AgentMagpieCodex_InjectDescription(t *testing.T) {
	setting := agentMagpieCodexTestSetting()
	tt, st, _ := agentMagpiePageTester(t, setting)
	if value, known := magpieAgentRouteValue(st, "codex"); !known || value != "仅 mcode" {
		t.Fatalf("Codex inject 应显示仅 mcode: %q %v", value, known)
	}
	choice := magpieAgentRouteChoice("codex")
	if len(choice.options) != 3 || choice.options[1] != "仅 mcode" || choice.options[2] != "全局" {
		t.Fatalf("Codex 应有三段路由: %v", choice.options)
	}
	if idx, busy := choice.get(st); busy || idx != 1 {
		t.Fatalf("Codex inject 应选中仅 mcode: %d %v", idx, busy)
	}
	if hasText(tt, "只注入 mcode 内启动的 codex") {
		t.Fatalf("不应显示旧的注入说明: %v", tt.Texts())
	}
}

func TestSettings_AgentMagpieCodex_GlobalModeConfirm(t *testing.T) {
	setting := agentMagpieCodexTestSetting()
	setting.Mode = "off"
	tt, st, fake := agentMagpiePageTester(t, setting)
	clickMagpiePageRoute(t, tt, "Codex", "全局")
	waitFor(t, tt, func() bool { return hasText(tt, "写入全局配置") })
	if len(fake.SetAgentMagpieModeCalls()) != 0 {
		t.Fatal("确认前不得写入 Codex 全局配置")
	}
	if !hasText(tt, "Codex 会改用该 key 与 mcode-magpie provider，不再使用 ChatGPT 登录") {
		t.Fatalf("缺少 Codex 全局确认说明: %v", tt.Texts())
	}
	if err := tt.Click("写入全局配置"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		calls := fake.SetAgentMagpieModeCalls()
		value, known := magpieAgentRouteValue(st, "codex")
		return len(calls) == 1 && calls[0].Agent == "codex" && calls[0].Mode == "global" && known && value == "全局"
	})
	tt.Frame()
	waitRouteIdle(t, tt, st, "codex")
	clickMagpiePageRoute(t, tt, "Codex", "直连")
	waitFor(t, tt, func() bool {
		calls := fake.SetAgentMagpieModeCalls()
		return len(calls) == 2 && calls[1].Agent == "codex" && calls[1].Mode == "off"
	})
}

func TestSettings_AgentMagpieCodex_GlobalModeCancel(t *testing.T) {
	setting := agentMagpieCodexTestSetting()
	setting.Mode = "off"
	tt, st, fake := agentMagpiePageTester(t, setting)
	clickMagpiePageRoute(t, tt, "Codex", "全局")
	waitFor(t, tt, func() bool { return hasText(tt, "写入全局配置") })
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return !hasText(tt, "写入全局配置") })
	value, known := magpieAgentRouteValue(st, "codex")
	if !known || value != "直连" || len(fake.SetAgentMagpieModeCalls()) != 0 {
		t.Fatal("取消应保持原路由且不保存")
	}
}
