package mcodeui

import (
	"context"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/agentconf"
	"mcode/internal/mcp"
	"mcode/internal/testenv"
)

// TestMCPToolRowsNoRepeatedLabels 覆盖：展开有多个工具的 MCP 服务后，
// 「禁用」「免审批」只在表头各出现一次，不重复出现在每个工具行；每个工具的开关读屏标签仍带工具名。
func TestMCPToolRowsNoRepeatedLabels(t *testing.T) {
	testenv.TempHome(t)
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	uiSt := getMCPUIState(st)
	srv := agentconf.MCPServer{
		Agent:     "custom",
		Scope:     "global",
		Name:      "tools-mcp",
		Transport: "stdio",
		Command:   "echo",
	}
	key := mcp.EndpointKey(srv.Agent, srv.Scope, srv.Name)
	uiSt.expandedServers[key] = true
	uiSt.toolsCache[key] = []agentconf.MCPToolInfo{
		{Name: "tool-one", Description: "first"},
		{Name: "tool-two", Description: "second"},
		{Name: "tool-three", Description: "third"},
	}

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(900)).Children(func() {
			renderMCPServerRow(st, uiSt, srv, 0, nil, nil, nil, nil, true)
			renderMCPServerToolsSection(st, uiSt, srv, 0)
		})
	}, 1000, 1000)

	disableCount := 0
	approveCount := 0
	for _, text := range tt.Texts() {
		switch text {
		case "禁用":
			disableCount++
		case "免审批":
			approveCount++
		}
	}
	if disableCount != 1 {
		t.Fatalf("「禁用」出现次数 = %d，期望 1；全部文本=%v", disableCount, tt.Texts())
	}
	if approveCount != 1 {
		t.Fatalf("「免审批」出现次数 = %d，期望 1；全部文本=%v", approveCount, tt.Texts())
	}
	for _, name := range []string{"tool-one", "tool-two", "tool-three"} {
		if _, ok := tt.Find("切换禁用 " + name); !ok {
			t.Fatalf("缺少带工具名的禁用开关读屏标签 %q", "切换禁用 "+name)
		}
		if _, ok := tt.Find("切换免审批 " + name); !ok {
			t.Fatalf("缺少带工具名的免审批开关读屏标签 %q", "切换免审批 "+name)
		}
	}
}

// TestMCPProbedNoToolsShowsEmpty 覆盖：未探测时显示「连接后可见」，
// 探测成功但工具列表为空时显示「无可用工具」而非「连接后可见」。
func TestMCPProbedNoToolsShowsEmpty(t *testing.T) {
	testenv.TempHome(t)
	useMCPToolLister(t, func(ctx context.Context, srv agentconf.MCPServer) ([]agentconf.MCPToolInfo, error) {
		return nil, nil
	})

	st := NewSettingsState(settingsTestDir(t), nil, nil)
	uiSt := getMCPUIState(st)
	srv := agentconf.MCPServer{
		Agent:     "custom",
		Scope:     "global",
		Name:      "empty-mcp",
		Transport: "stdio",
		Command:   "echo",
	}
	key := mcp.EndpointKey(srv.Agent, srv.Scope, srv.Name)
	uiSt.expandedServers[key] = true

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(900)).Children(func() {
			renderMCPServerRow(st, uiSt, srv, 0, nil, nil, nil, nil, true)
			renderMCPServerToolsSection(st, uiSt, srv, 0)
		})
	}, 1000, 800)

	if !hasText(tt, "连接后可见") || hasText(tt, "无可用工具") {
		t.Fatalf("未探测时应显示「连接后可见」，实际文本=%v", tt.Texts())
	}

	startMCPToolProbe(st, uiSt, srv)
	waitFor(t, tt, func() bool {
		return hasText(tt, "无可用工具")
	})

	if hasText(tt, "连接后可见") {
		t.Fatalf("已探测且工具为空时不应显示「连接后可见」，实际文本=%v", tt.Texts())
	}
}

// TestSkillSearchMatchesDescription 覆盖：技能搜索按全字段匹配，
// 仅出现在描述里的关键字也能命中对应技能，且支持清除搜索。
func TestSkillSearchMatchesDescription(t *testing.T) {
	testenv.TempHome(t)
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.agentConfLoaded = true
	st.skills = []agentconf.Skill{
		{Agent: "claude", Scope: "global", Name: "alpha-skill", Description: "处理数据库迁移", Enabled: true},
		{Agent: "claude", Scope: "global", Name: "beta-skill", Description: "生成单元测试", Enabled: true},
	}

	tt := ui.NewTester(func() { renderPageExtensions(st) }, 1000, 4000)
	if err := tt.Click("搜索技能"); err != nil {
		t.Fatalf("点击搜索框失败: %v", err)
	}
	tt.Type("数据库迁移")

	if !hasText(tt, "alpha-skill") {
		t.Fatalf("按描述关键字搜索应命中 alpha-skill: %v", tt.Texts())
	}
	if hasText(tt, "beta-skill") {
		t.Fatalf("不匹配描述关键字的 beta-skill 应被过滤: %v", tt.Texts())
	}

	if err := tt.Click("清除搜索"); err != nil {
		t.Fatalf("点击清除搜索失败: %v", err)
	}
	if !hasText(tt, "alpha-skill") || !hasText(tt, "beta-skill") {
		t.Fatalf("清除搜索后应恢复显示全部技能: %v", tt.Texts())
	}
}

// TestSkillBadgesDeduplicatedByGroup 覆盖：作用域不单独作为徽标而是写进副标题（插件成员显示「作用域 · Agent · 插件」），
// Agent 徽标收进「Agent (1/1)」按钮，没有项目目录的项目技能不显示；点开行菜单 ··· 后列出成员路径与 Agent 徽标，
// 且同一时刻最多开一个行菜单。
func TestSkillBadgesDeduplicatedByGroup(t *testing.T) {
	testenv.TempHome(t)
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.agentConfLoaded = true
	st.skills = []agentconf.Skill{
		{Agent: "claude", Scope: "global", Name: "g-skill", Path: "/tmp/claude/g-skill/SKILL.md", Enabled: true},
		{Agent: "codex", Scope: "project", Name: "p-skill", Path: "/tmp/proj/p-skill/SKILL.md", Enabled: true},
		{Agent: "cursor", Scope: "external", Plugin: "demo-plugin", Name: "e-skill", Path: "/tmp/cursor/e-skill/SKILL.md", Enabled: true},
	}

	tt := ui.NewTester(func() { renderSkillsContent(st) }, 1000, 2000)

	// 作用域不单独做成徽标而是写进副标题；技能页默认「全部范围」，没有项目目录的项目技能不显示。
	for _, hidden := range []string{"全局", "项目", "外部", "项目技能 (1)", "p-skill"} {
		if _, ok := tt.Find(hidden); ok {
			t.Fatalf("扩展页不应渲染 %q；全部文本=%v", hidden, tt.Texts())
		}
	}
	// 作用域与 Agent 摘要写进副标题；Agent 徽标收进「Agent (1/1)」按钮。
	for _, want := range []string{"全局技能 (2)", "全局 · Claude", "全局 · Cursor · 插件", "Agent (1/1)"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("缺少 %q；全部文本=%v", want, tt.Texts())
		}
	}

	// 全局技能菜单：显示路径与 Agent 徽标。
	if err := tt.Click("更多操作「g-skill」"); err != nil {
		t.Fatalf("点击全局技能菜单失败: %v", err)
	}
	tt.Advance(motionPop + 60*time.Millisecond)
	tt.Frame()
	if !hasText(tt, "/tmp/claude/g-skill/SKILL.md") {
		t.Fatalf("全局技能菜单应显示成员路径；全部文本=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(motionPop + 60*time.Millisecond)
	tt.Frame()

	// 插件技能菜单：显示路径与插件名，上一行菜单已关闭。
	if err := tt.Click("更多操作「e-skill」"); err != nil {
		t.Fatalf("点击外部技能菜单失败: %v", err)
	}
	tt.Advance(motionPop + 60*time.Millisecond)
	tt.Frame()
	if !hasText(tt, "/tmp/cursor/e-skill/SKILL.md") || !hasText(tt, "demo-plugin") {
		t.Fatalf("插件技能行菜单应显示路径与插件名；全部文本=%v", tt.Texts())
	}
	if hasText(tt, "/tmp/claude/g-skill/SKILL.md") {
		t.Fatalf("切换行菜单后上一行的路径不应继续显示；全部文本=%v", tt.Texts())
	}

	// 项目技能只在项目页渲染：保留 Codex 摘要、Agent (1/1) 按钮与行菜单路径。
	projTT := ui.NewTester(func() { renderProjectSkillsBody(st) }, 1000, 2000)
	if !hasText(projTT, "p-skill") || !hasText(projTT, "Codex") || !hasText(projTT, "Agent (1/1)") {
		t.Fatalf("项目技能列表缺少 p-skill、Codex 或 Agent 按钮；全部文本=%v", projTT.Texts())
	}
	if hasText(projTT, "g-skill") || hasText(projTT, "e-skill") {
		t.Fatalf("项目技能列表不应包含全局或外部技能；全部文本=%v", projTT.Texts())
	}
	if err := projTT.Click("更多操作「p-skill」"); err != nil {
		t.Fatalf("点击项目技能菜单失败: %v", err)
	}
	projTT.Advance(motionPop + 60*time.Millisecond)
	projTT.Frame()
	if !hasText(projTT, "/tmp/proj/p-skill/SKILL.md") {
		t.Fatalf("项目组行菜单应显示路径；全部文本=%v", projTT.Texts())
	}
}
