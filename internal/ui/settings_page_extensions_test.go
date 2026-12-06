package mcodeui

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/agentconf"
	"mcode/internal/testenv"
)

func TestSettingsExtensions_SectionsAndPageOwnership(t *testing.T) {
	want := []struct{ id, title string }{
		{"skills.list", "技能"},
		{"mcp.custom", "MCP 服务"},
		{"mcp.policy", "工具策略"},
		{"nowledge.memory", "记忆"},
		{"nowledge.spaces", "项目记忆空间"},
		{"advanced.memory", "高级设置"},
	}
	page, ok := settingsTreePageOf("extensions")
	if !ok || len(page.Sections) != len(want) {
		t.Fatalf("扩展页或节数量不正确: %+v", page.Sections)
	}
	for i, expected := range want {
		if section := page.Sections[i]; section.ID != expected.id || section.Title != expected.title {
			t.Errorf("第 %d 节 = %s / %s，期望 %s / %s", i, section.ID, section.Title, expected.id, expected.title)
		}
	}
	for _, id := range []string{"skills", "mcp", "nowledge"} {
		if _, ok := settingsTreePageOf(id); ok {
			t.Errorf("旧页面 %s 仍然注册", id)
		}
	}
	seen := make(map[string]string)
	for _, page := range settingsTreePages() {
		for _, section := range page.Sections {
			for _, row := range section.Rows {
				if previous, ok := seen[row.ID]; ok {
					t.Errorf("行 %s 同时属于 %s 和 %s", row.ID, previous, page.ID)
				}
				seen[row.ID] = page.ID
			}
		}
	}
}

func TestExtensionsTab_DefaultOnlySkills(t *testing.T) {
	testenv.TempHome(t)
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.agentConfLoaded = true
	st.selectSettingsPage("extensions")

	tt := ui.NewTester(func() { renderSettingsDetail(st) }, 1000, 2000)
	tt.Frame()

	for _, label := range []string{"技能", "MCP 服务", "记忆"} {
		rect, ok := tt.Find(label)
		if !ok {
			t.Fatalf("缺少分段按钮 %q: %v", label, tt.Texts())
		}
		if rect.H != ControlSM {
			t.Errorf("分段 %q 高度 = %.1f，期望 %.1f", label, rect.H, ControlSM)
		}
	}
	skillsRect, _ := tt.Find("技能")
	mcpRect, _ := tt.Find("MCP 服务")
	memRect, _ := tt.Find("记忆")
	if diff := skillsRect.W - mcpRect.W; diff < -1.5 || diff > 1.5 {
		t.Errorf("分段未等分宽度：技能=%.1f MCP 服务=%.1f", skillsRect.W, mcpRect.W)
	}
	if diff := mcpRect.W - memRect.W; diff < -1.5 || diff > 1.5 {
		t.Errorf("分段未等分宽度：MCP 服务=%.1f 记忆=%.1f", mcpRect.W, memRect.W)
	}

	if _, ok := tt.Find("设置卡片 skills.list"); !ok {
		t.Fatalf("默认应渲染技能段卡片: %v", tt.Texts())
	}
	for _, absent := range []string{"设置卡片 mcp.custom", "设置卡片 mcp.policy", "设置卡片 nowledge.memory", "设置卡片 nowledge.spaces", "设置卡片 advanced.memory"} {
		if _, ok := tt.Find(absent); ok {
			t.Errorf("默认技能段不应渲染 %q", absent)
		}
	}
	for _, text := range []string{"折叠大量工具", "记忆后端", "Working Memory 字数上限"} {
		if hasText(tt, text) {
			t.Errorf("默认技能段不应渲染 %q", text)
		}
	}
}

func TestExtensionsTab_SwitchTabsAndMotionSettles(t *testing.T) {
	testenv.TempHome(t)

	t.Run("切换MCP与记忆仅渲染对应段且动效收敛", func(t *testing.T) {
		setAppReduceMotion(t, false)
		setSettingsSectionExpanded(advancedMemory.ID, false)
		t.Cleanup(func() { setSettingsSectionExpanded(advancedMemory.ID, false) })
		chat := newChatState(NewFakeClient())
		t.Cleanup(chat.close)
		st := NewSettingsState(settingsTestDir(t), nil, chat)
		st.agentConfLoaded = true
		st.selectSettingsPage("extensions")

		tt := ui.NewTester(func() { renderSettingsDetail(st) }, 1000, 2400)
		tt.Frame()

		if err := tt.Click("MCP 服务"); err != nil {
			t.Fatalf("点击 MCP 服务失败: %v", err)
		}
		tt.Advance(DurSnap + 50*time.Millisecond)
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatal("切换到 MCP 服务后动画未停止")
		}
		if _, ok := tt.Find("设置卡片 mcp.custom"); !ok || !hasText(tt, "折叠大量工具") {
			t.Fatalf("切换到 MCP 服务后未渲染 MCP section: %v", tt.Texts())
		}
		for _, absent := range []string{"设置卡片 skills.list", "设置卡片 nowledge.memory", "设置卡片 nowledge.spaces", "设置卡片 advanced.memory"} {
			if _, ok := tt.Find(absent); ok {
				t.Errorf("MCP 段不应渲染 %q", absent)
			}
		}

		if err := tt.Click("记忆"); err != nil {
			t.Fatalf("点击 记忆失败: %v", err)
		}
		tt.Advance(DurSnap + 50*time.Millisecond)
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatal("切换到记忆后动画未停止")
		}
		if _, ok := tt.Find("设置卡片 nowledge.memory"); !ok || !hasText(tt, "记忆后端") {
			t.Fatalf("切换到记忆后未渲染 nowledgeSections: %v", tt.Texts())
		}
		if _, ok := tt.Find("设置卡片 nowledge.spaces"); !ok || !hasText(tt, "项目记忆空间") {
			t.Fatalf("切换到记忆后未渲染 nowledge.spaces: %v", tt.Texts())
		}
		if _, ok := tt.Find("设置卡片 advanced.memory"); !ok || !hasText(tt, "高级设置") {
			t.Fatalf("切换到记忆后未渲染 advancedMemory: %v", tt.Texts())
		}
		if err := tt.Click("高级设置"); err != nil {
			t.Fatalf("展开高级设置失败: %v", err)
		}
		tt.Advance(DurBase + time.Second)
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatal("展开高级设置后动画未停止")
		}
		if !hasText(tt, "Working Memory 字数上限") {
			t.Fatalf("展开高级设置后未渲染 Working Memory 字数上限: %v", tt.Texts())
		}
		for _, absent := range []string{"设置卡片 skills.list", "设置卡片 mcp.custom"} {
			if _, ok := tt.Find(absent); ok {
				t.Errorf("记忆段不应渲染 %q", absent)
			}
		}

		if err := tt.Click("技能"); err != nil {
			t.Fatalf("点击 技能失败: %v", err)
		}
		tt.Advance(DurSnap + 50*time.Millisecond)
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatal("切回技能后动画未停止")
		}
		if _, ok := tt.Find("设置卡片 skills.list"); !ok {
			t.Fatalf("切回技能后未渲染技能卡片: %v", tt.Texts())
		}
		for _, absent := range []string{"设置卡片 mcp.custom", "设置卡片 mcp.policy", "设置卡片 nowledge.memory", "设置卡片 nowledge.spaces", "设置卡片 advanced.memory"} {
			if _, ok := tt.Find(absent); ok {
				t.Errorf("技能段不应渲染 %q", absent)
			}
		}
	})

	t.Run("ReduceMotion开启时切段立即收敛", func(t *testing.T) {
		setAppReduceMotion(t, true)
		st := NewSettingsState(settingsTestDir(t), nil, nil)
		st.agentConfLoaded = true
		st.selectSettingsPage("extensions")

		tt := ui.NewTesterWith(func() { renderPageExtensions(st) }, 1000, 2000, ui.TesterOptions{
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.Frame()

		if err := tt.Click("MCP 服务"); err != nil {
			t.Fatalf("点击 MCP 服务失败: %v", err)
		}
		if tt.FrameRequested() {
			t.Fatal("ReduceMotion 开启时切换到 MCP 服务不应请求后续帧")
		}
		if _, ok := tt.Find("设置卡片 mcp.custom"); !ok {
			t.Fatalf("切换到 MCP 服务后未渲染 MCP 卡片: %v", tt.Texts())
		}

		// 预置加载完成状态，避免 FrameRequested 把异步刷新误计为动效帧。
		spacePage := getNowledgeSpacePageState(st)
		spacePage.loaded = true
		spacePage.load = nil
		if err := tt.Click("记忆"); err != nil {
			t.Fatalf("点击记忆失败: %v", err)
		}
		if tt.FrameRequested() {
			t.Fatal("ReduceMotion 开启时切换到记忆不应请求后续帧")
		}
		if _, ok := tt.Find("设置卡片 nowledge.memory"); !ok {
			t.Fatalf("切换到记忆后未渲染记忆卡片: %v", tt.Texts())
		}
	})
}

func TestExtensionsTab_SearchJumpAutoSwitches(t *testing.T) {
	testenv.TempHome(t)
	chat := newChatState(NewFakeClient())
	t.Cleanup(chat.close)
	st := NewSettingsState(settingsTestDir(t), nil, chat)
	st.open = true
	st.agentConfLoaded = true

	tt := ui.NewTester(func() { renderSettingsDetail(st) }, 1000, 2400)

	findHit := func(query, wantID string) settingsItemHit {
		for _, hit := range matchVisibleSettingsItemsIn(st, query, settingsItems()) {
			if hit.Item.ID == wantID {
				return hit
			}
		}
		t.Fatalf("搜索 %q 未命中 %s", query, wantID)
		return settingsItemHit{}
	}

	mcpHit := findHit("折叠大量工具", "row-mcp-fold-tools")
	st.focusSettingsItem(mcpHit)
	tt.Frame()
	if st.currentPage != "extensions" || st.extensionsTab != extensionsTabMCP {
		t.Fatalf("命中 MCP 行后 page=%q tab=%v", st.currentPage, st.extensionsTab)
	}
	if !hasText(tt, "折叠大量工具") {
		t.Fatalf("命中 MCP 行后未渲染目标行: %v", tt.Texts())
	}
	if _, ok := tt.Find("设置卡片 skills.list"); ok {
		t.Fatal("命中 MCP 行后不应渲染技能卡片")
	}

	memHit := findHit("同步编排子代理会话", "row-nowledge-sync-helper-threads")
	st.focusSettingsItem(memHit)
	tt.Frame()
	if st.currentPage != "extensions" || st.extensionsTab != extensionsTabMemory {
		t.Fatalf("命中记忆行后 page=%q tab=%v", st.currentPage, st.extensionsTab)
	}
	if !hasText(tt, "同步编排子代理会话") {
		t.Fatalf("命中记忆行后未渲染目标行: %v", tt.Texts())
	}
	if _, ok := tt.Find("设置卡片 mcp.custom"); ok {
		t.Fatal("命中记忆行后不应渲染 MCP 卡片")
	}

	// 直接写入 jumpToItemID / highlightItemID 时，渲染前也应切到对应段。
	st.mu.Lock()
	st.extensionsTab = extensionsTabSkills
	st.jumpToItemID = "row-mcp-fold-tools"
	st.highlightItemID = ""
	st.mu.Unlock()
	st.publish(settingsDomainShell, settingsDomainPage)
	tt.Frame()
	if st.extensionsTab != extensionsTabMCP || !hasText(tt, "折叠大量工具") {
		t.Fatalf("jumpToItemID 未在渲染前切到 MCP 段: tab=%v", st.extensionsTab)
	}

	st.mu.Lock()
	st.extensionsTab = extensionsTabSkills
	st.jumpToItemID = ""
	st.highlightItemID = "row-nowledge-working-memory-budget"
	st.mu.Unlock()
	st.publish(settingsDomainShell, settingsDomainPage)
	tt.Frame()
	if st.extensionsTab != extensionsTabMemory || !hasText(tt, "Working Memory 字数上限") {
		t.Fatalf("highlightItemID 未在渲染前切到记忆段: tab=%v", st.extensionsTab)
	}
}

func TestExtensionsTab_ManualSwitchDuringHighlight(t *testing.T) {
	testenv.TempHome(t)
	chat := newChatState(NewFakeClient())
	t.Cleanup(chat.close)
	st := NewSettingsState(settingsTestDir(t), nil, chat)
	st.open = true
	st.agentConfLoaded = true
	st.selectSettingsPage("extensions")
	startedAt := time.Now()
	st.mu.Lock()
	st.highlightItemID = "row-mcp-fold-tools"
	st.highlightStartedAt = startedAt
	st.mu.Unlock()

	tt := ui.NewTester(func() { renderSettingsDetail(st) }, 1000, 2400)
	tt.Frame()
	if st.extensionsTab != extensionsTabMCP || !hasText(tt, "折叠大量工具") {
		t.Fatalf("高亮 MCP 行时应切到 MCP 段: tab=%v", st.extensionsTab)
	}

	if err := tt.Click("技能"); err != nil {
		t.Fatalf("点击技能失败: %v", err)
	}
	for range 3 {
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}
	if time.Since(startedAt) >= settingsItemHighlightDuration {
		t.Fatalf("测试帧渲染耗时超出高亮窗口: %v", time.Since(startedAt))
	}
	if st.extensionsTab != extensionsTabSkills {
		t.Fatalf("高亮期间手动切到技能段后被切回: tab=%v", st.extensionsTab)
	}
	if _, ok := tt.Find("设置卡片 skills.list"); !ok {
		t.Fatalf("高亮期间切到技能段后未渲染技能卡片: %v", tt.Texts())
	}
	if _, ok := tt.Find("设置卡片 mcp.custom"); ok {
		t.Fatal("高亮期间切到技能段后不应继续渲染 MCP 卡片")
	}
}

func TestExtensionsTab_LegacyDeepLinks(t *testing.T) {
	testenv.TempHome(t)
	for _, tc := range []struct {
		legacy   string
		wantTab  extensionsTab
		wantCard string
		absent   string
	}{
		{"mcp", extensionsTabMCP, "设置卡片 mcp.custom", "设置卡片 skills.list"},
		{"nowledge", extensionsTabMemory, "设置卡片 nowledge.memory", "设置卡片 mcp.custom"},
		{"skills", extensionsTabSkills, "设置卡片 skills.list", "设置卡片 nowledge.memory"},
	} {
		t.Run(tc.legacy, func(t *testing.T) {
			st := NewSettingsState(settingsTestDir(t), nil, nil)
			st.agentConfLoaded = true
			tt := ui.NewTester(func() { renderSettingsDetail(st) }, 1000, 2400)
			st.OpenPage(tc.legacy)
			tt.Frame()
			if st.currentPage != "extensions" || st.extensionsTab != tc.wantTab {
				t.Fatalf("OpenPage(%q) page=%q tab=%v，期望 extensions / %v", tc.legacy, st.currentPage, st.extensionsTab, tc.wantTab)
			}
			if _, ok := tt.Find(tc.wantCard); !ok {
				t.Fatalf("OpenPage(%q) 缺少卡片 %q", tc.legacy, tc.wantCard)
			}
			if _, ok := tt.Find(tc.absent); ok {
				t.Errorf("OpenPage(%q) 不应渲染 %q", tc.legacy, tc.absent)
			}
		})
	}
}

func TestSettingsExtensionsScopeFilter(t *testing.T) {
	setAppReduceMotion(t, true)
	home := testenv.TempHome(t)
	dataDir := settingsTestDir(t)
	dirA := t.TempDir()
	dirB := t.TempDir()
	dirEmpty := t.TempDir()

	writeSkill := func(root, name string) agentconf.Skill {
		dir := filepath.Join(root, ".claude", "skills", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "SKILL.md")
		if err := os.WriteFile(p, []byte("---\nname: "+name+"\ndescription: test "+name+"\n---\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return agentconf.Skill{Agent: "claude", Scope: "project", Name: name, Path: p}
	}
	writeSkill(home, "global-ext-skill")
	writeSkill(dirA, "skill-alpha")
	skillB := writeSkill(dirB, "skill-beta")

	if err := agentconf.SaveMCPServer(agentconf.Options{Home: home, DataDir: dataDir}, agentconf.MCPServer{
		Agent: "custom", Scope: "global", Name: "global-ext-mcp", Transport: "stdio", Command: "echo",
	}); err != nil {
		t.Fatal(err)
	}
	if err := agentconf.SaveMCPServer(agentconf.Options{Home: home, ProjectDir: dirB, DataDir: dataDir}, agentconf.MCPServer{
		Agent: "custom", Scope: "project", Name: "proj-b-mcp", Transport: "stdio", Command: "echo",
	}); err != nil {
		t.Fatal(err)
	}

	fc := NewFakeClient()
	chat := newChatState(fc)
	t.Cleanup(chat.close)
	chat.projects = []Project{
		{ID: "proj-a", Name: "ProjectA", Path: dirA},
		{ID: "proj-b", Name: "ProjectB", Path: dirB},
		{ID: "proj-c", Name: "ProjectEmpty", Path: dirEmpty},
	}
	chat.selectedThreadID = "th-a"
	chat.threads = []Thread{{ID: "th-a", ProjectID: "proj-a"}}

	st := NewSettingsState(dataDir, nil, chat)
	st.open = true
	st.currentPage = "extensions"

	tt := ui.NewTester(func() { renderSettingsDetail(st) }, 1000, 4000)

	// 默认「全部范围」：显示全局分组和有内容的项目分组，隐藏空项目分组，作用域写在行副标题里。
	waitFor(t, tt, func() bool {
		return !st.anyAgentConfLoading() &&
			hasText(tt, "全局技能 (1)") &&
			hasText(tt, "global-ext-skill") &&
			hasText(tt, "全局 · Claude") &&
			hasText(tt, "项目 · ProjectA (1)") &&
			hasText(tt, "skill-alpha") &&
			hasText(tt, "项目 · ProjectA · Claude") &&
			hasText(tt, "项目 · ProjectB (1)") &&
			hasText(tt, "skill-beta") &&
			hasText(tt, "项目 · ProjectB · Claude")
	})
	if hasText(tt, "项目 · ProjectEmpty (0)") || hasText(tt, "暂无项目技能") {
		t.Fatalf("全部范围下不应显示空项目分组或空态: %v", tt.Texts())
	}

	// 选「仅全局」后，只剩全局分组。
	if err := tt.Click("按范围筛选"); err != nil {
		t.Fatalf("打开范围筛选下拉框失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("仅全局"); err != nil {
		t.Fatalf("选择仅全局失败: %v", err)
	}
	tt.Frame()
	if !hasText(tt, "全局技能 (1)") || !hasText(tt, "global-ext-skill") {
		t.Fatalf("选仅全局后缺少全局分组: %v", tt.Texts())
	}
	for _, hidden := range []string{"项目 · ProjectA (1)", "项目 · ProjectB (1)", "skill-alpha", "skill-beta"} {
		if hasText(tt, hidden) {
			t.Fatalf("选仅全局后不应再显示 %q: %v", hidden, tt.Texts())
		}
	}

	// 切回「全部范围」并在扩展页关闭 B 项目的技能：写入 B 的目录，不影响 A。
	if err := tt.Click("按范围筛选"); err != nil {
		t.Fatalf("打开范围筛选下拉框失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("全部范围"); err != nil {
		t.Fatalf("切回全部范围失败: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "skill-beta") })

	if err := tt.Click("切换skill-beta"); err != nil {
		t.Fatalf("切换 B 项目技能失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return !agentconf.IsSkillActive(agentconf.Options{DataDir: dataDir, ProjectDir: dirB}, skillB)
	})

	// 切到 MCP 页签也支持按范围筛选，作用域写在副标题里。
	if err := tt.Click("MCP 服务"); err != nil {
		t.Fatalf("切到 MCP 页签失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, "全局 MCP 服务 (1)") &&
			hasText(tt, "global-ext-mcp") &&
			hasText(tt, "mcode · 全局") &&
			hasText(tt, "项目 · ProjectB (1)") &&
			hasText(tt, "proj-b-mcp") &&
			hasText(tt, "mcode · 项目 · ProjectB")
	})
	if err := tt.Click("按范围筛选"); err != nil {
		t.Fatalf("打开 MCP 范围筛选失败: %v", err)
	}
	waitFor(t, tt, func() bool { _, ok := tt.Find("仅全局"); return ok })
	// 模拟扩展扫描完成时发布的刷新，确认打开的菜单仍可选择。
	st.publish(settingsDomainSkills)
	tt.Frame()
	if err := tt.Click("仅全局"); err != nil {
		t.Fatalf("扩展扫描刷新后 MCP 选仅全局失败: %v", err)
	}
	tt.Frame()
	if !hasText(tt, "global-ext-mcp") || hasText(tt, "proj-b-mcp") {
		t.Fatalf("MCP 选仅全局后结果不符: %v", tt.Texts())
	}

	// 切到记忆页签并切回「全部范围」，验证范围筛选与项目记忆空间数量标题。
	if err := tt.Click("按范围筛选"); err != nil {
		t.Fatalf("打开 MCP 范围筛选失败: %v", err)
	}
	waitFor(t, tt, func() bool { _, ok := tt.Find("全部范围"); return ok })
	if err := tt.Click("全部范围"); err != nil {
		t.Fatalf("MCP 切回全部范围失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("记忆"); err != nil {
		t.Fatalf("切到记忆页签失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, "全局记忆设置") && hasText(tt, "项目记忆空间 (3)")
	})
	if err := tt.Click("按范围筛选"); err != nil {
		t.Fatalf("打开记忆范围筛选失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("项目 · ProjectA"); err != nil {
		t.Fatalf("记忆页签选择 ProjectA 失败: %v", err)
	}
	tt.Frame()
	if hasText(tt, "全局记忆设置") || !hasText(tt, "项目记忆空间 (1)") || !hasText(tt, "ProjectA") || hasText(tt, "ProjectB") {
		t.Fatalf("记忆页签筛选 ProjectA 后结果不符: %v", tt.Texts())
	}

	// 切到「项目」页并选中 ProjectB，应能看到已关闭的新状态。
	st.selectSettingsPage("project")
	st.mu.Lock()
	st.projectPageSelectedID = "proj-b"
	st.mu.Unlock()
	waitFor(t, tt, func() bool {
		st.mu.Lock()
		ready := !st.agentConfLoading && st.agentConfProjectDir == dirB
		st.mu.Unlock()
		return ready && hasText(tt, "skill-beta") && !hasText(tt, "skill-alpha")
	})
	st.mu.Lock()
	var foundDisabled bool
	for _, sk := range st.skills {
		if sk.Name == "skill-beta" && sk.Disabled && !sk.Enabled {
			foundDisabled = true
		}
	}
	st.mu.Unlock()
	if !foundDisabled {
		t.Fatal("项目页选中 B 后应同步显示 skill-beta 为停用状态")
	}
}

func TestExtensionsNoDuplicateScanOnRender(t *testing.T) {
	home := testenv.TempHome(t)
	dataDir := settingsTestDir(t)
	dirA := t.TempDir()
	dirB := t.TempDir()
	_ = os.MkdirAll(filepath.Join(home, ".agents", "skills"), 0o755)

	origScanSkills, origScanMCP, origScanStaticAuth := scanSkills, scanMCP, scanStaticAuth
	t.Cleanup(func() {
		scanSkills = origScanSkills
		scanMCP = origScanMCP
		scanStaticAuth = origScanStaticAuth
	})

	var scansGlobal, scansA, scansB atomic.Int32
	scanSkills = func(opts agentconf.Options) ([]agentconf.Skill, error) {
		switch opts.ProjectDir {
		case dirA:
			scansA.Add(1)
			return []agentconf.Skill{{Agent: "claude", Scope: "project", Name: "skill-a", Enabled: true}}, nil
		case dirB:
			scansB.Add(1)
			return []agentconf.Skill{{Agent: "claude", Scope: "project", Name: "skill-b", Enabled: true}}, nil
		default:
			scansGlobal.Add(1)
			return []agentconf.Skill{{Agent: "claude", Scope: "global", Name: "skill-g", Enabled: true}}, nil
		}
	}
	scanMCP = func(opts agentconf.Options) ([]agentconf.MCPServer, error) { return nil, nil }
	scanStaticAuth = func(opts agentconf.Options) map[string]bool { return map[string]bool{} }

	fc := NewFakeClient()
	chat := newChatState(fc)
	t.Cleanup(chat.close)
	chat.projects = []Project{
		{ID: "proj-a", Name: "ProjectA", Path: dirA},
		{ID: "proj-b", Name: "ProjectB", Path: dirB},
	}
	chat.selectedThreadID = "th-a"
	chat.threads = []Thread{{ID: "th-a", ProjectID: "proj-a"}}

	st := NewSettingsState(dataDir, nil, chat)
	st.open = true
	st.currentPage = "extensions"

	tt := ui.NewTester(func() { renderSettingsDetail(st) }, 1000, 3000)
	waitFor(t, tt, func() bool {
		return hasText(tt, "skill-a") && hasText(tt, "skill-b") && !st.anyAgentConfLoading()
	})

	beforeA, beforeB, beforeG := scansA.Load(), scansB.Load(), scansGlobal.Load()
	if beforeA != 1 || beforeB != 1 || beforeG != 0 {
		t.Fatalf("首次渲染扫描次数异常: A=%d B=%d global=%d", beforeA, beforeB, beforeG)
	}

	// 连续渲染多帧与切换页签，不应再次触发扫描。
	for range 20 {
		tt.Frame()
	}
	if err := tt.Click("MCP 服务"); err != nil {
		t.Fatalf("切换 MCP 页签失败: %v", err)
	}
	tt.Advance(DurSnap + 50*time.Millisecond)
	for range 10 {
		tt.Frame()
	}
	if scansA.Load() != beforeA || scansB.Load() != beforeB || scansGlobal.Load() != beforeG {
		t.Fatalf("渲染过程中触发了重复扫描: A=%d->%d B=%d->%d global=%d->%d",
			beforeA, scansA.Load(), beforeB, scansB.Load(), beforeG, scansGlobal.Load())
	}
}

func TestProjectSkillsJumpToExtensions(t *testing.T) {
	setupJump := func(t *testing.T, reduce bool) (*SettingsState, *ui.Tester) {
		t.Helper()
		setAppReduceMotion(t, reduce)
		testenv.TempHome(t)
		dataDir := settingsTestDir(t)
		dirA := t.TempDir()
		dirB := t.TempDir()
		writeTestProjectSkill(t, dirA, "jump-skill-a")
		writeTestProjectSkill(t, dirB, "jump-skill-b")

		origScanMCP := scanMCP
		t.Cleanup(func() { scanMCP = origScanMCP })
		scanMCP = func(agentconf.Options) ([]agentconf.MCPServer, error) { return nil, nil }

		fc := NewFakeClient()
		chat := newChatState(fc)
		t.Cleanup(chat.close)
		chat.projects = []Project{
			{ID: "proj-a", Name: "ProjectA", Path: dirA},
			{ID: "proj-b", Name: "ProjectB", Path: dirB},
		}
		chat.selectedThreadID = "th-a"
		chat.threads = []Thread{{ID: "th-a", ProjectID: "proj-a"}}

		st := NewSettingsState(dataDir, nil, chat)
		st.open = true
		st.selectSettingsPage("project")
		st.mu.Lock()
		st.projectPageSelectedID = "proj-b"
		st.extensionsTab = extensionsTabMemory
		st.mu.Unlock()

		tt := ui.NewTesterWith(func() { renderSettingsDetail(st) }, 1000, 3000, ui.TesterOptions{
			Preferences: ui.Preferences{ReduceMotion: reduce},
		})
		waitFor(t, tt, func() bool {
			return hasText(tt, "jump-skill-b") && hasText(tt, "在扩展页集中看 →")
		})
		return st, tt
	}

	t.Run("跳转后选中当前项目且高亮淡出后停止请求下一帧", func(t *testing.T) {
		st, tt := setupJump(t, false)
		if err := tt.Click("在扩展页集中看 →"); err != nil {
			t.Fatalf("点击跳转按钮失败: %v", err)
		}
		waitFor(t, tt, func() bool {
			return st.currentPage == "extensions" &&
				st.extensionsTab == extensionsTabSkills &&
				st.extensionsScopeFilter == "proj-b" &&
				hasText(tt, "项目 · ProjectB (1)") &&
				hasText(tt, "jump-skill-b")
		})
		if hasText(tt, "全局技能") || hasText(tt, "jump-skill-a") {
			t.Fatalf("跳到扩展页后应只筛选当前项目: %v", tt.Texts())
		}
		tt.Advance(DurBase + 50*time.Millisecond)
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatal("跳转高亮结束后不应继续请求下一帧")
		}
		if st.extensionsJumpHighlightProjectID != "" {
			t.Fatalf("高亮结束后应清空高亮目标，实际 %q", st.extensionsJumpHighlightProjectID)
		}
	})

	t.Run("开启减少动效时不播放高亮且不请求下一帧", func(t *testing.T) {
		st, tt := setupJump(t, true)
		if err := tt.Click("在扩展页集中看 →"); err != nil {
			t.Fatalf("点击跳转按钮失败: %v", err)
		}
		waitFor(t, tt, func() bool {
			return st.currentPage == "extensions" &&
				st.extensionsTab == extensionsTabSkills &&
				st.extensionsScopeFilter == "proj-b" &&
				hasText(tt, "项目 · ProjectB (1)")
		})
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatal("ReduceMotion 开启时跳转后不应请求下一帧")
		}
		if st.extensionsJumpHighlightProjectID != "" {
			t.Fatalf("ReduceMotion 开启时不应保留高亮目标，实际 %q", st.extensionsJumpHighlightProjectID)
		}
	})
}

func TestExtensionsAllScopeHidesEmptyProjects(t *testing.T) {
	setAppReduceMotion(t, true)
	home := testenv.TempHome(t)
	dataDir := settingsTestDir(t)
	dirSkill := t.TempDir()
	dirMCP := t.TempDir()
	dirEmpty := t.TempDir()

	writeTestProjectSkill(t, dirSkill, "proj-only-skill")
	if err := agentconf.SaveMCPServer(agentconf.Options{Home: home, ProjectDir: dirMCP, DataDir: dataDir}, agentconf.MCPServer{
		Agent: "custom", Scope: "project", Name: "proj-only-mcp", Transport: "stdio", Command: "echo",
	}); err != nil {
		t.Fatal(err)
	}

	fc := NewFakeClient()
	chat := newChatState(fc)
	t.Cleanup(chat.close)
	chat.projects = []Project{
		{ID: "proj-skill", Name: "SkillProj", Path: dirSkill},
		{ID: "proj-mcp", Name: "MCPProj", Path: dirMCP},
		{ID: "proj-empty", Name: "EmptyProj", Path: dirEmpty},
	}

	st := NewSettingsState(dataDir, nil, chat)
	st.open = true
	st.currentPage = "extensions"

	tt := ui.NewTester(func() { renderSettingsDetail(st) }, 1000, 4000)

	// 技能页签：全部范围只显示有技能的项目分组，隐藏空项目和正在扫描提示。
	waitFor(t, tt, func() bool {
		return !st.anyAgentConfLoading() &&
			hasText(tt, "项目 · SkillProj (1)") &&
			hasText(tt, "proj-only-skill")
	})
	for _, hidden := range []string{"项目 · MCPProj (0)", "项目 · EmptyProj (0)", "暂无项目技能", "正在扫描项目…"} {
		if hasText(tt, hidden) {
			t.Fatalf("全部范围下技能页签不应显示 %q: %v", hidden, tt.Texts())
		}
	}

	// 切到空项目：显示该项目分组和紧凑单行空态。
	if err := tt.Click("按范围筛选"); err != nil {
		t.Fatalf("打开技能范围筛选失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("项目 · EmptyProj"); err != nil {
		t.Fatalf("选择 EmptyProj 失败: %v", err)
	}
	tt.Frame()
	if !hasText(tt, "项目 · EmptyProj (0)") || !hasText(tt, "暂无项目技能") {
		t.Fatalf("单项目筛选后应显示 EmptyProj 分组与紧凑空态: %v", tt.Texts())
	}

	// 切回全部范围，再到 MCP 页签：只显示有 MCP 的项目分组，隐藏空项目和「暂无项目级 MCP 服务」。
	if err := tt.Click("按范围筛选"); err != nil {
		t.Fatalf("打开技能范围筛选失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("全部范围"); err != nil {
		t.Fatalf("切回全部范围失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("MCP 服务"); err != nil {
		t.Fatalf("切到 MCP 页签失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return !st.anyAgentConfLoading() &&
			hasText(tt, "项目 · MCPProj (1)") &&
			hasText(tt, "proj-only-mcp")
	})
	for _, hidden := range []string{"项目 · SkillProj (0)", "项目 · EmptyProj (0)", "暂无项目级 MCP 服务", "正在扫描项目…"} {
		if hasText(tt, hidden) {
			t.Fatalf("全部范围下 MCP 页签不应显示 %q: %v", hidden, tt.Texts())
		}
	}

	// MCP 切到空项目：显示该项目分组和紧凑单行空态。
	if err := tt.Click("按范围筛选"); err != nil {
		t.Fatalf("打开 MCP 范围筛选失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("项目 · EmptyProj"); err != nil {
		t.Fatalf("MCP 选择 EmptyProj 失败: %v", err)
	}
	tt.Frame()
	if !hasText(tt, "项目 · EmptyProj (0)") || !hasText(tt, "暂无项目级 MCP 服务") {
		t.Fatalf("单项目筛选后应显示 EmptyProj 分组与紧凑空态: %v", tt.Texts())
	}
}
