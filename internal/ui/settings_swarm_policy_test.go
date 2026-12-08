package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
	"mcode/internal/testenv"
)

func TestSwarmPolicyStyle_DisplaySwitchAndReactiveClean(t *testing.T) {
	testenv.TempHome(t)
	resetRuntimeTheme(t)
	setAppReduceMotion(t, true)

	dataDir := settingsTestDir(t)
	st := NewSettingsState(dataDir, nil, nil)
	t.Cleanup(st.Close)

	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.MaxWidth(settingsContentMaxWidth)).Children(func() {
			renderPageSwarm(st)
		})
	}, 760, 3000)
	t.Cleanup(tt.Close)
	tt.Frame()

	for _, want := range []string{
		"编排策略",
		"经典",
		"精简",
		"对比差异",
		"问答、调研与改动默认都派子代理",
		"全套规则与全量引用原文核验",
		"问答与调研主代理直答，仅改动派子代理",
		"子代理同一步失败 2 次即停下汇报",
	} {
		if !hasText(tt, want) {
			t.Fatalf("编排策略设置行缺少文案 %q: %v", want, visibleTexts(tt))
		}
	}

	classicRect, okClassic := tt.Find("经典")
	leanRect, okLean := tt.Find("精简")
	if !okClassic || !okLean {
		t.Fatalf("未找到经典或精简选择卡: classic=%v lean=%v", okClassic, okLean)
	}
	if leanRect.X < classicRect.X+classicRect.W {
		t.Fatalf("760 宽窗口下两张策略选择卡应水平并排且不重叠: classic=%+v lean=%+v", classicRect, leanRect)
	}
	if !tt.Checked("经典") || tt.Checked("精简") {
		t.Fatalf("默认应选中经典卡片: classic=%v lean=%v", tt.Checked("经典"), tt.Checked("精简"))
	}

	if err := tt.Click("精简"); err != nil {
		t.Fatalf("点击精简选择卡失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return st.cfg.Orchestration.PolicyStyle == config.PolicyStyleLean
	})
	settingsSaveWriters.Wait()

	saved, err := config.Load(dataDir)
	if err != nil {
		t.Fatalf("读取保存配置失败: %v", err)
	}
	if saved.Orchestration.PolicyStyle != config.PolicyStyleLean {
		t.Fatalf("点击精简后落盘 PolicyStyle = %q，期望 %q", saved.Orchestration.PolicyStyle, config.PolicyStyleLean)
	}
	if tt.Checked("经典") || !tt.Checked("精简") {
		t.Fatalf("切到精简后卡片选中态错误: classic=%v lean=%v", tt.Checked("经典"), tt.Checked("精简"))
	}

	if err := tt.Click("经典"); err != nil {
		t.Fatalf("点击经典选择卡失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return st.cfg.Orchestration.PolicyStyle == config.PolicyStyleClassic
	})
	settingsSaveWriters.Wait()

	savedBack, err := config.Load(dataDir)
	if err != nil {
		t.Fatalf("读取切回配置失败: %v", err)
	}
	if savedBack.Orchestration.PolicyStyle != config.PolicyStyleClassic {
		t.Fatalf("切回经典后落盘 PolicyStyle = %q，期望 %q", savedBack.Orchestration.PolicyStyle, config.PolicyStyleClassic)
	}

	assertReactiveClean(t, tt, "/settings_swarm_policy.go:")
}

func TestSwarmPolicyStyle_ComparePopoverAndPlansOnlySync(t *testing.T) {
	testenv.TempHome(t)
	resetRuntimeTheme(t)
	setAppReduceMotion(t, true)

	dataDir := settingsTestDir(t)
	st := NewSettingsState(dataDir, nil, nil)
	t.Cleanup(st.Close)

	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.MaxWidth(settingsContentMaxWidth)).Children(func() {
			renderSettingsTreeSetting(st, setting{
				ID:       "row-swarm-policy-style",
				TitleKey: "setPageSwarmPolicyStyle",
				Control:  swarmPolicyStyleControl{},
			})
		})
	}, 760, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	if err := tt.Click("对比差异"); err != nil {
		t.Fatalf("点击「对比差异」按钮失败: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "策略差异对照") })

	for _, want := range []string{
		"维度",
		"问答与调研",
		"小改动与规划",
		"遇阻与偏差",
		"提示词与引用",
		"全部代码改动派子代理；范围不清先派只读调研",
		"共同不变：并发上限、合并前审查、自动合并、模型配对与档位模型配置。",
	} {
		if !hasText(tt, want) {
			t.Fatalf("对比浮层缺少 %q: %v", want, visibleTexts(tt))
		}
	}

	st.cfgMu.Lock()
	st.cfg.Orchestration.LeadPlansOnly = false
	st.cfgMu.Unlock()
	st.publish(settingsDomainCfg)

	waitFor(t, tt, func() bool {
		return hasText(tt, "仅单文件一处显而易见修改自做，其余派子代理")
	})

	if err := tt.Click("关闭"); err != nil {
		t.Fatalf("点击对比浮层关闭按钮失败: %v", err)
	}
	waitFor(t, tt, func() bool { return !hasText(tt, "策略差异对照") })
}

func TestSwarmPolicyStyle_NarrowWrapNoOverflow(t *testing.T) {
	testenv.TempHome(t)
	resetRuntimeTheme(t)
	setAppReduceMotion(t, true)

	st := NewSettingsState(settingsTestDir(t), nil, nil)
	t.Cleanup(st.Close)

	const containerWidth = 440
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(containerWidth)).Children(func() {
			renderSettingsTreeSetting(st, setting{
				ID:       "row-swarm-policy-style",
				TitleKey: "setPageSwarmPolicyStyle",
				Control:  swarmPolicyStyleControl{},
			})
		})
	}, containerWidth, 700)
	t.Cleanup(tt.Close)
	tt.Frame()

	classicRect, okClassic := tt.Find("经典")
	leanRect, okLean := tt.Find("精简")
	if !okClassic || !okLean {
		t.Fatalf("窄窗下未找到经典或精简选择卡: classic=%v lean=%v", okClassic, okLean)
	}
	if leanRect.Y < classicRect.Y+classicRect.H {
		t.Fatalf("440 宽容器内策略选择卡应自动折为上下排列: classic=%+v lean=%+v", classicRect, leanRect)
	}
	if classicRect.X+classicRect.W > containerWidth || leanRect.X+leanRect.W > containerWidth {
		t.Fatalf("窄窗下选择卡不得超出容器右边界 %d: classic=%+v lean=%+v", containerWidth, classicRect, leanRect)
	}
}

func TestSwarmPolicyStyle_LockedCannotSwitch(t *testing.T) {
	testenv.TempHome(t)
	resetRuntimeTheme(t)
	setAppReduceMotion(t, true)

	st := NewSettingsState(settingsTestDir(t), map[string]bool{"row-policy": true}, nil)
	t.Cleanup(st.Close)

	s := setting{
		ID:       "row-swarm-policy-style",
		TitleKey: "setPageSwarmPolicyStyle",
		Lock:     "row-policy",
		Control:  swarmPolicyStyleControl{},
	}.resolved()

	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.MaxWidth(settingsContentMaxWidth)).Children(func() {
			swarmPolicyStyleControl{}.renderDisabled(st, s, true)
		})
	}, 760, 500)
	t.Cleanup(tt.Close)
	tt.Frame()

	if !hasText(tt, locale.T("setCoreLocked")) {
		t.Fatalf("锁定态应显示「锁定」徽标: %v", visibleTexts(tt))
	}
	_ = tt.Click("精简")
	tt.Frame()
	if st.cfg.Orchestration.PolicyStyle == config.PolicyStyleLean {
		t.Fatalf("锁定态点击精简不应修改 PolicyStyle，当前=%q", st.cfg.Orchestration.PolicyStyle)
	}
}

func TestSwarmPolicyStyle_EnglishLocale(t *testing.T) {
	testenv.TempHome(t)
	resetRuntimeTheme(t)
	setAppReduceMotion(t, true)
	useTestLocale(t, "en")

	st := NewSettingsState(settingsTestDir(t), nil, nil)
	t.Cleanup(st.Close)

	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.MaxWidth(settingsContentMaxWidth)).Children(func() {
			renderSettingsTreeSetting(st, setting{
				ID:       "row-swarm-policy-style",
				TitleKey: "setPageSwarmPolicyStyle",
				Control:  swarmPolicyStyleControl{},
			})
		})
	}, 760, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	for _, want := range []string{"Orchestration Policy", "Classic", "Lean", "Compare"} {
		if !hasText(tt, want) {
			t.Fatalf("英文界面缺少 %q: %v", want, visibleTexts(tt))
		}
	}

	if err := tt.Click("Compare"); err != nil {
		t.Fatalf("点击 Compare 按钮失败: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "Policy Comparison") })

	for _, want := range []string{"Policy Comparison", "Q&A & Research"} {
		if !hasText(tt, want) {
			t.Fatalf("英文对比浮层缺少 %q: %v", want, visibleTexts(tt))
		}
	}
	for _, unwanted := range []string{"编排策略", "经典", "精简", "对比差异", "策略差异对照", "问答与调研"} {
		if hasText(tt, unwanted) {
			t.Fatalf("英文界面不应出现中文 %q: %v", unwanted, visibleTexts(tt))
		}
	}
}
