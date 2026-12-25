package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/testenv"
)

func reorgFindRow(t *testing.T, pageID, rowID string) (settingsSection, setting) {
	t.Helper()
	page, ok := settingsTreePageOf(pageID)
	if !ok {
		t.Fatalf("未注册设置页 %q", pageID)
	}
	for _, sec := range page.Sections {
		for _, row := range sec.Rows {
			if row.ID == rowID {
				return sec, row
			}
		}
	}
	t.Fatalf("设置页 %q 缺少行 %q", pageID, rowID)
	return settingsSection{}, setting{}
}

func reorgFindSection(t *testing.T, pageID, secID string) settingsSection {
	t.Helper()
	page, ok := settingsTreePageOf(pageID)
	if !ok {
		t.Fatalf("未注册设置页 %q", pageID)
	}
	for _, sec := range page.Sections {
		if sec.ID == secID {
			return sec
		}
	}
	t.Fatalf("设置页 %q 缺少分节 %q", pageID, secID)
	return settingsSection{}
}

// TestSettingsReorg_MergedControls 验证四组融合控件的双向读写与重置逻辑，以及紧凑密度联动侧栏指标。
func TestSettingsReorg_MergedControls(t *testing.T) {
	cfg := config.Defaults()

	// 1. row-running-send-mode -> QueueWhileRunning & InsertIntoRunningTurn
	_, sendRow := reorgFindRow(t, "conversation", "row-running-send-mode")
	sendCtrl := sendRow.Control.(choiceControl)
	if got := sendCtrl.b.value(&cfg); got != "insert" {
		t.Fatalf("默认发消息模式 = %q，期望 insert", got)
	}
	sendCtrl.b.write(&cfg, "queue")
	if cfg.Session.InsertIntoRunningTurn || !cfg.Session.QueueWhileRunning {
		t.Fatalf("queue 写入错误: %+v", cfg.Session)
	}
	sendCtrl.b.write(&cfg, "interrupt")
	if cfg.Session.InsertIntoRunningTurn || cfg.Session.QueueWhileRunning {
		t.Fatalf("interrupt 写入错误: %+v", cfg.Session)
	}
	sendCtrl.reset(&cfg)
	if !cfg.Session.InsertIntoRunningTurn || !cfg.Session.QueueWhileRunning {
		t.Fatalf("reset 后应回到 insert: %+v", cfg.Session)
	}

	// 2. row-swarm-collab-mode -> LeadPlansOnly & AlwaysBees
	_, collabRow := reorgFindRow(t, "swarm", "row-swarm-collab-mode")
	collabCtrl := collabRow.Control.(choiceControl)
	if got := collabCtrl.b.value(&cfg); got != "plans_only" {
		t.Fatalf("默认协作模式 = %q，期望 plans_only", got)
	}
	collabCtrl.b.write(&cfg, "collaborative")
	if cfg.Orchestration.LeadPlansOnly || cfg.Orchestration.AlwaysBees {
		t.Fatalf("collaborative 写入错误: %+v", cfg.Orchestration)
	}
	collabCtrl.b.write(&cfg, "always_bees")
	if cfg.Orchestration.LeadPlansOnly || !cfg.Orchestration.AlwaysBees {
		t.Fatalf("always_bees 写入错误: %+v", cfg.Orchestration)
	}
	collabCtrl.reset(&cfg)
	if !cfg.Orchestration.LeadPlansOnly || cfg.Orchestration.AlwaysBees {
		t.Fatalf("reset 后应回到 plans_only: %+v", cfg.Orchestration)
	}

	// 3. row-kanban-mcp-tools -> KanbanMCPEnabled & KanbanEntryOrdinary
	_, mcpRow := reorgFindRow(t, "sourceControl", "row-kanban-mcp-tools")
	mcpCtrl := mcpRow.Control.(toggleControl)
	mcpCtrl.b.write(&cfg, false)
	if cfg.Workbench.KanbanMCPEnabled == nil || *cfg.Workbench.KanbanMCPEnabled ||
		cfg.Workbench.KanbanEntryOrdinary == nil || *cfg.Workbench.KanbanEntryOrdinary {
		t.Fatalf("关闭允许 AI 操作看板未同步两字段: mcp=%v ord=%v", cfg.Workbench.KanbanMCPEnabled, cfg.Workbench.KanbanEntryOrdinary)
	}
	mcpCtrl.reset(&cfg)
	if cfg.Workbench.KanbanMCPEnabled != nil || cfg.Workbench.KanbanEntryOrdinary != nil {
		t.Fatalf("reset 后两指针应回 nil: mcp=%v ord=%v", cfg.Workbench.KanbanMCPEnabled, cfg.Workbench.KanbanEntryOrdinary)
	}

	// 4. row-conversation-density -> SidebarCompact & currentSidebarMetrics
	_, densRow := reorgFindRow(t, "appearance", "row-conversation-density")
	densCtrl := densRow.Control.(choiceControl)
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	st := NewSettingsState(settingsTestDir(t), nil, s)
	setChatSettings(s, st)
	t.Cleanup(func() { setChatSettings(s, nil) })

	densCtrl.b.write(&st.cfg, config.DensityCompact)
	if !st.cfg.Appearance.SidebarCompact {
		t.Fatal("选择紧凑密度后 SidebarCompact 应为 true")
	}
	if m := currentSidebarMetrics(s); !m.compact || m.padX != DensityCompact.PadX {
		t.Fatalf("紧凑密度下侧栏指标未联动: %+v", m)
	}
	densCtrl.b.write(&st.cfg, config.DensityComfortable)
	if st.cfg.Appearance.SidebarCompact {
		t.Fatal("恢复舒适密度后 SidebarCompact 应为 false")
	}
	if m := currentSidebarMetrics(s); m.compact {
		t.Fatalf("恢复舒适密度后侧栏不应仍为紧凑: %+v", m)
	}
}

// TestSettingsReorg_KanbanTimeoutsInMinutes 验证看板卡死超时的分钟/秒互转与下限联动。
func TestSettingsReorg_KanbanTimeoutsInMinutes(t *testing.T) {
	cfg := config.Defaults()
	cfg.Workbench.StuckNudgeTimeout = 600
	cfg.Workbench.StuckInterruptTimeout = 1800

	nudge := nudgeTimeoutMinutesBind()
	interrupt := interruptTimeoutMinutesBind()
	if got := nudge.value(&cfg); got != 10 {
		t.Fatalf("提醒分钟 = %d，期望 10", got)
	}
	if got := interrupt.value(&cfg); got != 30 {
		t.Fatalf("中断分钟 = %d，期望 30", got)
	}

	// 把提醒调大到 35 分钟（>= 原中断 30 分钟），中断阈值应自动上推到 36 分钟。
	nudge.write(&cfg, 35)
	if cfg.Workbench.StuckNudgeTimeout != 35*60 {
		t.Fatalf("提醒秒数 = %d，期望 %d", cfg.Workbench.StuckNudgeTimeout, 35*60)
	}
	if cfg.Workbench.StuckInterruptTimeout != 36*60 {
		t.Fatalf("中断秒数未自动上推: got=%d want=%d", cfg.Workbench.StuckInterruptTimeout, 36*60)
	}

	interrupt.write(&cfg, 45)
	if cfg.Workbench.StuckInterruptTimeout != 45*60 {
		t.Fatalf("中断秒数 = %d，期望 %d", cfg.Workbench.StuckInterruptTimeout, 45*60)
	}
}

// TestSettingsReorg_ProgressiveDisclosure 验证各页主开关或模式切换时的附属项显隐控制。
func TestSettingsReorg_ProgressiveDisclosure(t *testing.T) {
	bptr := func(v bool) *bool { return &v }
	client := &fakeOpenArtifactClient{FakeClient: NewFakeClient()}
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(client))

	checkRow := func(pageID, rowID string, want bool) {
		t.Helper()
		_, row := reorgFindRow(t, pageID, rowID)
		if row.Visible == nil {
			t.Fatalf("%s/%s 缺少 Visible 条件", pageID, rowID)
		}
		if got := row.Visible(st); got != want {
			t.Errorf("%s/%s Visible=%v, want %v", pageID, rowID, got, want)
		}
	}
	checkSec := func(pageID, secID string, want bool) {
		t.Helper()
		sec := reorgFindSection(t, pageID, secID)
		if sec.Visible == nil {
			t.Fatalf("%s/%s 缺少 Visible 条件", pageID, secID)
		}
		if got := sec.Visible(st); got != want {
			t.Errorf("%s/%s Visible=%v, want %v", pageID, secID, got, want)
		}
	}

	// general
	st.cfg.Notifications.NotifyWhenStalled = bptr(false)
	st.cfg.Startup.ShowTrayIcon = false
	checkRow("general", "row-stalled-minutes", false)
	checkRow("general", "row-quit-action", false)
	st.cfg.Notifications.NotifyWhenStalled = bptr(true)
	st.cfg.Startup.ShowTrayIcon = true
	checkRow("general", "row-stalled-minutes", true)
	checkRow("general", "row-quit-action", true)

	// appearance
	st.cfg.Appearance.ContentWidth = config.ContentWidthStandard
	checkRow("appearance", "row-content-width-percent", false)
	st.cfg.Appearance.ContentWidth = config.ContentWidthFull
	checkRow("appearance", "row-content-width-percent", true)

	// conversation
	st.cfg.Session.ShowReasoning = bptr(false)
	st.cfg.Workbench.ContextInjectsGuidance = bptr(false)
	checkRow("conversation", "row-auto-collapse-reasoning", false)
	checkRow("conversation", "row-context-doc-", false)
	checkRow("conversation", "row-context-inject-budget", false)
	st.cfg.Session.ShowReasoning = bptr(true)
	st.cfg.Workbench.ContextInjectsGuidance = bptr(true)
	checkRow("conversation", "row-auto-collapse-reasoning", true)
	checkRow("conversation", "row-context-doc-", true)
	checkRow("conversation", "row-context-inject-budget", true)

	// swarm & steward
	st.cfg.Orchestration.Enabled = bptr(false)
	st.cfg.Orchestration.Steward.Enabled = false
	st.cfg.Orchestration.Steward.QuietStart = ""
	st.cfg.Orchestration.Steward.QuietEnd = ""
	checkSec("swarm", "swarm.pairs", false)
	checkRow("swarm", "row-swarm-review-model", false)
	checkSec("swarm", "sec-steward-model", false)
	checkRow("swarm", "row-steward-quiet-range", false)
	st.cfg.Orchestration.Enabled = bptr(true)
	st.cfg.Orchestration.ReviewMode = config.ReviewModeAI
	st.cfg.Orchestration.Steward.Enabled = true
	st.cfg.Orchestration.Steward.QuietStart = stewardQuietDefaultStart
	st.cfg.Orchestration.Steward.QuietEnd = stewardQuietDefaultEnd
	checkSec("swarm", "swarm.pairs", true)
	checkRow("swarm", "row-swarm-review-model", true)
	checkSec("swarm", "sec-steward-model", true)
	checkRow("swarm", "row-steward-quiet-range", true)

	// sourceControl (Git + Kanban)
	st.cfg.SourceControl.GenerateCommitMessage = bptr(false)
	st.cfg.SourceControl.CloneIgnoredOnWorktree = bptr(false)
	st.cfg.Workbench.AutoRescueStuck = bptr(false)
	checkRow("sourceControl", "row-sc-commit-instructions", false)
	checkRow("sourceControl", "row-sc-clone-ignored-patterns", false)
	checkRow("sourceControl", "row-kanban-stuck-nudge-timeout", false)
	st.cfg.SourceControl.GenerateCommitMessage = bptr(true)
	st.cfg.SourceControl.CloneIgnoredOnWorktree = bptr(true)
	st.cfg.Workbench.AutoRescueStuck = bptr(true)
	checkRow("sourceControl", "row-sc-commit-instructions", true)
	checkRow("sourceControl", "row-sc-clone-ignored-patterns", true)
	checkRow("sourceControl", "row-kanban-stuck-nudge-timeout", true)

	// remote & extensions Artifact
	st.cfg.Remote.Enabled = false
	st.cfg.OpenArtifact.Enabled = false
	checkSec("remote", "remote.devices", false)
	checkSec("remote", "advanced.remote", false)
	checkRow("extensions", "row-artifact-node", false)
	checkSec("extensions", "advanced.artifact", false)
	st.cfg.Remote.Enabled = true
	st.cfg.OpenArtifact.Enabled = true
	checkSec("remote", "remote.devices", true)
	checkSec("remote", "advanced.remote", true)
	checkRow("extensions", "row-artifact-node", true)
	checkSec("extensions", "advanced.artifact", true)
}

// TestSettingsReorg_CollapsedSectionIsolationAndSearchExpand 验证折叠区按实例隔离以及搜索跳转自动展开。
func TestSettingsReorg_CollapsedSectionIsolationAndSearchExpand(t *testing.T) {
	stA := NewSettingsState(settingsTestDir(t), nil, nil)
	stB := NewSettingsState(settingsTestDir(t), nil, nil)
	advGen := reorgFindSection(t, "general", "advanced.general")

	setSettingsSectionExpandedFor(stA, "advanced.general", true)
	if !isSettingsSectionExpandedFor(stA, advGen) {
		t.Fatal("stA 展开 advanced.general 失败")
	}
	if isSettingsSectionExpandedFor(stB, advGen) {
		t.Fatal("stA 的折叠状态不应污染 stB")
	}

	for _, tc := range []struct {
		rowID, wantPage, secID string
	}{
		{"row-terminal-scrollback-lines", "general", "advanced.general"},
		{"row-kanban-stuck-nudge-timeout", "sourceControl", "advanced.kanban"},
		{"row-bee-message-retention", "data", "advanced.data"},
	} {
		stB.focusSettingsItem(settingsItemHit{Item: settingsItem{ID: tc.rowID}})
		if stB.currentPage != tc.wantPage || stB.jumpToItemID != tc.rowID {
			t.Fatalf("跳转 %s 得到 page=%q jump=%q", tc.rowID, stB.currentPage, stB.jumpToItemID)
		}
		sec := reorgFindSection(t, tc.wantPage, tc.secID)
		if !isSettingsSectionExpandedFor(stB, sec) {
			t.Fatalf("搜索跳转到 %s 后应自动展开折叠分节 %s", tc.rowID, tc.secID)
		}
	}
}

// TestSettingsReorg_NavAndDeepLinks 验证 12 项分组导航、独立 Magpie 入口、页签映射与旧页面兼容跳转。
func TestSettingsReorg_NavAndDeepLinks(t *testing.T) {
	pages := settingsPages()
	if len(pages) != 12 {
		t.Fatalf("导航总数 = %d，期望 12", len(pages))
	}
	var magpieGroup string
	for _, p := range pages {
		if p.id == "magpie" {
			magpieGroup = p.group
		}
	}
	if magpieGroup != "AI 与代理" {
		t.Fatalf("Magpie 分组 = %q，期望 AI 与代理", magpieGroup)
	}

	st := NewSettingsState(settingsTestDir(t), nil, newChatState(NewFakeClient()))

	st.OpenPage("steward")
	if st.currentPage != "swarm" || syncSwarmTab(st) != swarmTabSteward {
		t.Fatalf("OpenPage(steward) -> page=%q tab=%v", st.currentPage, syncSwarmTab(st))
	}

	for _, id := range []string{"workbench", "kanban"} {
		st.OpenPage(id)
		if st.currentPage != "sourceControl" || syncSourceControlTab(st) != sourceControlTabKanban {
			t.Fatalf("OpenPage(%q) -> page=%q tab=%v", id, st.currentPage, syncSourceControlTab(st))
		}
	}

	st.OpenPage("storage")
	if st.currentPage != "data" || st.jumpToItemID != "row-storage-cleanup" {
		t.Fatalf("OpenPage(storage) -> page=%q jump=%q", st.currentPage, st.jumpToItemID)
	}

	st.OpenPage("openIn")
	if sheet, _ := settingsTreeSheetState(st); st.currentPage != "general" || sheet != "open-in" {
		t.Fatalf("OpenPage(openIn) -> page=%q sheet=%q", st.currentPage, sheet)
	}
}

// TestSettingsReorg_CodexProviderSheetArchivesCodexBees 验证 Codex 供应商详情面板渲染并读写 Codex 子会话历史开关。
func TestSettingsReorg_CodexProviderSheetArchivesCodexBees(t *testing.T) {
	setAppReduceMotion(t, true)
	testenv.TempHome(t)
	dir := settingsTestDir(t)
	st := NewSettingsState(dir, nil, newChatState(NewFakeClient()))
	st.OpenPage("models")
	openProviderSheet(st, "cli", "codex")
	if open, _ := settingsTreeSheetState(st); open != "provider" {
		t.Fatalf("期望打开 provider 面板，实际 %q", open)
	}

	tt := ui.NewTesterWith(func() {
		renderCLIProviderSheetSections(st, "codex", nil)
	}, 1200, 1400, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	waitFor(t, tt, func() bool { return hasText(tt, "Codex 子会话历史") && hasText(tt, "自动归档") })
	if err := tt.Click("自动归档"); err != nil {
		t.Fatalf("点击自动归档失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		cfg, err := config.Load(dir)
		return err == nil && st.cfg.Orchestration.ArchivesCodexBees && cfg.Orchestration.ArchivesCodexBees
	})
}
