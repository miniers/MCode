package mcodeui

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/projctx"
	"mcode/internal/testenv"
)

func TestGlobalInstructionsSave(t *testing.T) {
	home := t.TempDir()
	testenv.SetHome(t, home)
	path := filepath.Join(home, ".agents", "CLAUDE.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("初值"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.Open()
	if st.globalInstructions.value != "初值" {
		t.Fatal(st.globalInstructions.value)
	}
	st.globalInstructions.value = "修改"
	st.globalInstructions.dirty = true
	st.noteTextEdit()
	if !st.prepareWindowClose() {
		t.Fatal(st.errorMessage)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "修改" {
		t.Fatalf("%q: %v", data, err)
	}

	st.globalInstructions.value = "未保存"
	st.globalInstructions.dirty = true
	resetSettingsTreePage(st, pageWorkbench)
	if st.globalInstructions.value != string(data) {
		t.Fatalf("重置后内容为 %q，期望 %q", st.globalInstructions.value, data)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	st.Open()
	st.globalInstructions.dirty = true
	st.noteTextEdit()
	if !st.prepareWindowClose() {
		t.Fatal(st.errorMessage)
	}
	if _, err := os.Stat(st.globalInstructions.path); !os.IsNotExist(err) {
		t.Fatalf("空内容不应创建文件: %v", err)
	}
}

// newWorkbenchProject 在临时目录中搭建 .mcode/context：标准文档按给定内容落盘，customs 写入 docs/。
func newWorkbenchProject(t *testing.T, standards map[string]string, customs map[string]string) string {
	t.Helper()
	project := t.TempDir()
	svc, err := projctx.New(project)
	if err != nil {
		t.Fatalf("projctx.New failed: %v", err)
	}
	for name, content := range standards {
		ref, err := projctx.ParseRef(name)
		if err != nil {
			t.Fatalf("ParseRef(%q) failed: %v", name, err)
		}
		dir := svc.DocsPath()
		if ref.Standard {
			dir = svc.ContextDir()
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir failed: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, ref.Name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s failed: %v", name, err)
		}
	}
	for name, content := range customs {
		if err := os.MkdirAll(svc.DocsPath(), 0o755); err != nil {
			t.Fatalf("mkdir failed: %v", err)
		}
		if err := os.WriteFile(filepath.Join(svc.DocsPath(), name), []byte(content), 0o644); err != nil {
			t.Fatalf("write custom %s failed: %v", name, err)
		}
	}
	return project
}

// TestSettingsPageWorkbench_Tree 验证工作台页已经走声明式页面树：
// 分节和打开方式入口直接可见，快捷回复列表不再重复显示。
func TestSettingsPageWorkbench_Tree(t *testing.T) {
	fake := NewFakeClient()
	fake.SetContextDoc("decisions.md", "# Decisions")
	fake.SetContextDoc("notes.md", "# Notes")

	s := newChatState(fake)
	project := newWorkbenchProject(t, map[string]string{"instructions": "# Rules"}, map[string]string{"api-design.md": "# API"})
	s.projects = []Project{{ID: "p1", Name: "demo", Path: project}}

	st := NewSettingsState(settingsTestDir(t), nil, s)
	st.cfg.Workbench.ContextInjectMaxCharacters = 12000
	st.cfg.Workbench.StuckNudgeTimeout = 600
	st.cfg.Workbench.StuckInterruptTimeout = 1800

	tt := ui.NewTester(func() { renderPageWorkbench(st) }, 1000, 4000)
	waitFor(t, tt, func() bool { return hasText(tt, "Api Design") })

	texts := make(map[string]bool)
	for _, text := range tt.Texts() {
		texts[text] = true
	}
	for _, want := range []string{
		"项目文档", "注入项目说明", "注入文档",
		"Instructions", "Overview", "Decisions", "Notes", "Api Design",
		"看板", "任务执行", "看板 MCP 工具", "默认视图", "列表",
		"验收后自动合并工作树", "完成后自动送审", "在独立工作树中执行",
		"注册看板 MCP 工具", "普通会话可用看板", "创建后自动启动", "卡死任务自动救援", "无活动中断",
		"终端与预览", "默认终端", "捕获控制台输出",
		"打开方式", "高级", "注入字符上限", "回滚行数", "快捷端口",
	} {
		if !texts[want] {
			t.Fatalf("工作台页缺少 %q: %v", want, tt.Texts())
		}
	}

	// 旧说明句与旧折叠区文案已经删除。
	for _, gone := range []string{
		"终端字号", "编辑器字号", "快捷回复列表",
		"注入项目说明时允许使用的最大字符数",
		"暂无自定义文档，可在项目 .mcode/context/docs 目录下添加 Markdown 文档后在此选择注入",
	} {
		if hasText(tt, gone) {
			t.Fatalf("工作台页不该再有 %q", gone)
		}
	}
}

func TestSettingsPageWorkbench_SectionsKeepRows(t *testing.T) {
	want := map[string]string{
		"row-kanban-default-view":            "看板",
		"row-tasks-auto-merge-worktree":      "任务执行",
		"row-kanban-auto-review":             "任务执行",
		"row-kanban-run-in-worktree":         "任务执行",
		"row-kanban-auto-start-on-create":    "任务执行",
		"row-kanban-auto-rescue-stuck":       "任务执行",
		"row-kanban-stuck-nudge-timeout":     "任务执行",
		"row-kanban-stuck-interrupt-timeout": "任务执行",
		"row-kanban-mcp-tools":               "看板 MCP 工具",
		"row-kanban-entry-ordinary":          "看板 MCP 工具",
	}
	got := map[string]string{}
	for _, section := range pageWorkbench.Sections {
		for _, row := range section.Rows {
			if _, ok := want[row.ID]; ok {
				got[row.ID] = section.Title
			}
		}
	}
	for id, section := range want {
		if got[id] != section {
			t.Errorf("%s 位于 %q，期望 %q", id, got[id], section)
		}
	}
}

func TestSettingsWorkbenchReviewValueUnchanged(t *testing.T) {
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(NewFakeClient()))
	value := false
	st.cfg.Workbench.KanbanAutoReview = &value
	ui.NewTester(func() { renderPageWorkbench(st) }, 1000, 4000)
	if st.cfg.Workbench.KanbanAutoReview == nil || *st.cfg.Workbench.KanbanAutoReview {
		t.Fatal("渲染设置页改变了自动送审配置")
	}
}

func TestSettingsWorkbenchCommandShellPlatform(t *testing.T) {
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(NewFakeClient()))
	visible := runtime.GOOS == "windows"
	tt := ui.NewTester(func() { renderPageWorkbench(st) }, 1000, 4000)
	if got := hasText(tt, "命令 shell"); got != visible {
		t.Errorf("命令 shell 行可见性为 %v，期望 %v", got, visible)
	}
	items := settingsItems()
	found := false
	for _, item := range items {
		if item.ID != "row-command-shell" {
			continue
		}
		found = true
		if got := settingsItemVisible(st, item); got != visible {
			t.Errorf("命令 shell 搜索条目可见性为 %v，期望 %v", got, visible)
		}
	}
	if !found {
		t.Fatal("命令 shell 未注册到设置搜索树")
	}
	found = false
	for _, hit := range matchVisibleSettingsItemsIn(st, "命令 shell", items) {
		if hit.Item.ID == "row-command-shell" {
			found = true
		}
	}
	if found != visible {
		t.Errorf("命令 shell 搜索命中为 %v，期望 %v", found, visible)
	}
}

func TestSettingsWorkbenchCommandShellOptions(t *testing.T) {
	for _, tc := range []struct {
		current   string
		available []string
		options   []string
		selected  string
	}{
		{"pwsh", nil, []string{"自动"}, "自动"},
		{"pwsh", []string{"git-bash", "powershell"}, []string{"自动", "Git Bash", "Windows PowerShell"}, "自动"},
		{"pwsh", []string{"git-bash", "pwsh", "powershell"}, []string{"自动", "Git Bash", "PowerShell 7", "Windows PowerShell"}, "PowerShell 7"},
		{"", []string{"powershell"}, []string{"自动", "Windows PowerShell"}, "自动"},
	} {
		options, selected := commandShellOptions(tc.current, tc.available)
		if !slices.Equal(options, tc.options) || selected != tc.selected {
			t.Errorf("偏好 %q，可用 %q：得到 %q %q，期望 %q %q", tc.current, tc.available, options, selected, tc.options, tc.selected)
		}
	}
	for _, tc := range []struct{ label, pref string }{
		{"自动", ""}, {"Git Bash", "git-bash"}, {"PowerShell 7", "pwsh"}, {"Windows PowerShell", "powershell"},
	} {
		if got := commandShellPreference(tc.label); got != tc.pref {
			t.Errorf("选项 %q 保存为 %q，期望 %q", tc.label, got, tc.pref)
		}
	}
	cfg := config.Defaults()
	cfg.Workbench.CommandShell = "pwsh"
	cfg.Workbench.TerminalShell = "external-terminal"
	commandShellControl{}.reset(&cfg)
	if cfg.Workbench.CommandShell != "" || cfg.Workbench.TerminalShell != "external-terminal" {
		t.Fatal("恢复命令 shell 默认值影响了默认终端")
	}
}

type commandShellSettingsClient struct {
	*FakeClient
	dir         string
	reloads     int
	appliedPref string
}

func (c *commandShellSettingsClient) ReloadCommandShell() {
	c.reloads++
	if cfg, err := config.Load(c.dir); err == nil {
		c.appliedPref = cfg.Workbench.CommandShell
	}
}

func TestSettingsWorkbenchCommandShellAppliesAfterSave(t *testing.T) {
	dir := settingsTestDir(t)
	client := &commandShellSettingsClient{FakeClient: NewFakeClient(), dir: dir}
	st := NewSettingsState(dir, nil, newChatState(client))
	commitSettingsControl(st, func(cfg *config.Config) {
		cfg.Workbench.CommandShell = "pwsh"
	})
	if client.reloads != 1 || client.appliedPref != "pwsh" {
		t.Fatalf("保存后未通知应用层重读：次数 %d，偏好 %q", client.reloads, client.appliedPref)
	}
	st.cfg.Models.Provider = "unknown-provider"
	if st.save() {
		t.Fatal("非法配置不应保存成功")
	}
	if client.reloads != 1 {
		t.Fatal("保存失败仍通知了应用层")
	}
}

type syncDefaultProviderSettingsClient struct {
	*FakeClient
	calls     int
	providers []string
}

func (c *syncDefaultProviderSettingsClient) SyncDefaultProvider(provider string) {
	c.calls++
	c.providers = append(c.providers, provider)
}

func TestSettingsSaveSyncsDefaultProvider(t *testing.T) {
	dir := settingsTestDir(t)
	client := &syncDefaultProviderSettingsClient{FakeClient: NewFakeClient()}
	st := NewSettingsState(dir, nil, newChatState(client))
	if st.globalShortcutDraft == nil {
		t.Fatal("globalShortcutDraft 未初始化")
	}
	const draftText = "ctrl+shift+k"
	*st.globalShortcutDraft = draftText
	commitSettingsControl(st, func(cfg *config.Config) {
		cfg.Models.Provider = "claude"
		cfg.Models.ProviderSelected = true
	})
	if client.calls != 1 || len(client.providers) != 1 || client.providers[0] != "claude" {
		t.Fatalf("保存后未同步默认供应商：次数 %d，providers %v", client.calls, client.providers)
	}
	if *st.globalShortcutDraft != draftText {
		t.Fatalf("保存后输入草稿被重设：%q，期望 %q", *st.globalShortcutDraft, draftText)
	}
	st.cfg.Models.Provider = "unknown-provider"
	if st.save() {
		t.Fatal("非法配置不应保存成功")
	}
	if client.calls != 1 {
		t.Fatalf("保存失败不应同步默认供应商，实际次数 %d", client.calls)
	}
}

func TestSettingsDependentControls(t *testing.T) {
	findRow := func(page settingsPage, id string) setting {
		t.Helper()
		for _, section := range page.Sections {
			for _, row := range section.Rows {
				if row.ID == id {
					return row
				}
			}
		}
		t.Fatalf("找不到设置行 %s", id)
		return setting{}
	}
	s := newChatState(NewFakeClient())
	s.projects = []Project{{ID: "p1", Name: "demo", Path: newWorkbenchProject(t, nil, map[string]string{"api-design.md": "# API"})}}
	st := NewSettingsState(settingsTestDir(t), nil, s)
	kanban := findRow(pageWorkbench, "row-kanban-entry-ordinary")
	docs := findRow(pageWorkbench, "row-context-doc-")
	budget := findRow(pageWorkbench, "row-context-inject-budget")
	quit := findRow(pageGeneral, "row-quit-action")
	for _, enabled := range []bool{false, true} {
		st.cfg.Workbench.KanbanMCPEnabled = &enabled
		st.cfg.Workbench.ContextInjectsGuidance = &enabled
		st.cfg.Startup.ShowTrayIcon = enabled
		for _, row := range []setting{kanban, docs, budget, quit} {
			if row.Enabled == nil || row.Enabled(st) != enabled {
				t.Errorf("%s 的可用状态应为 %v", row.ID, enabled)
			}
		}
	}
	st.cfg.Startup.QuitAction = config.QuitActionMinimizeToTray
	st.cfg.Startup.ShowTrayIcon = false
	if got := quit.Control.(choiceControl).current(st); got != config.QuitActionQuit {
		t.Errorf("无托盘时应显示退出应用，实际 %q", got)
	}
	st.cfg.Startup.ShowTrayIcon = true
	if got := quit.Control.(choiceControl).current(st); got != config.QuitActionMinimizeToTray {
		t.Errorf("恢复托盘后应显示已保存的动作，实际 %q", got)
	}
	st.cfg.Startup.ShowTrayIcon = false
	st.cfg.Workbench.ContextInjectsGuidance = new(bool)
	st.cfg.Workbench.KanbanMCPEnabled = new(bool)
	tt := ui.NewTester(func() {
		renderPageWorkbench(st)
		renderSettingsTreeSetting(st, quit)
	}, 1000, 4000)
	waitFor(t, tt, func() bool { return hasText(tt, "Api Design") })
	if !hasText(tt, "退出应用") {
		t.Fatal("关闭窗口选项缺少退出应用")
	}
	for _, label := range []string{"切换Api Design", "切换普通会话可用看板", "退出应用"} {
		info, ok := tt.AccessNamed(label)
		if !ok || !info.Disabled || info.Offscreen {
			t.Fatalf("%q 应可见且禁用: %+v", label, info)
		}
		tt.ClickAt(info.Bounds.Center())
	}
	tt.Frame()
	if contextInjectDocEnabled(st.cfg.Workbench.ContextInjectCustomDocs, "docs/api-design.md") {
		t.Fatal("禁用的文档开关不应写入配置")
	}
	if st.cfg.Startup.QuitAction != config.QuitActionMinimizeToTray {
		t.Fatal("无托盘时不应改写已保存的关闭窗口动作")
	}
	if !st.cfg.Workbench.KanbanEntryOrdinarySessions() {
		t.Fatal("禁用的看板入口开关不应写入配置")
	}
	*st.cfg.Workbench.KanbanMCPEnabled = true
	*st.cfg.Workbench.ContextInjectsGuidance = true
	st.publish(settingsDomainCfg)
	tt.Frame()
	if err := tt.Click("切换普通会话可用看板"); err != nil {
		t.Fatalf("点击已启用的看板入口开关失败: %v", err)
	}
	waitFor(t, tt, func() bool { return !st.cfg.Workbench.KanbanEntryOrdinarySessions() })
	if err := tt.Click("切换Api Design"); err != nil {
		t.Fatalf("点击已启用的文档开关失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return contextInjectDocEnabled(st.cfg.Workbench.ContextInjectCustomDocs, "docs/api-design.md")
	})
}

func TestSettingsSheetOpenIn(t *testing.T) {
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(NewFakeClient()))
	st.cfg.Workbench.OpenInApps = []config.OpenInAppConfig{
		{Name: "Cursor", AppPath: "/Applications/Cursor.app", Enabled: true},
		{Name: "Zed", AppPath: "/Applications/Zed.app", Enabled: true},
	}
	tt := ui.NewTester(func() {
		renderPageWorkbench(st)
		renderActiveSettingsTreeSheet(st)
	}, 1000, 4000)

	count := fmt.Sprintf("%d 个应用", len(st.cfg.Workbench.OpenInApps))
	if !hasText(tt, "打开方式") || !hasText(tt, count) || hasText(tt, "Cursor") {
		t.Fatalf("打开方式入口或初始面板状态不正确: %v", tt.Texts())
	}
	if err := tt.Click("打开方式 " + count); err != nil {
		t.Fatalf("点击打开方式入口失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		open, _ := settingsTreeSheetState(st)
		return open == "open-in" && hasText(tt, "Cursor")
	})
	if err := tt.Click("关闭打开方式"); err != nil {
		t.Fatalf("关闭打开方式面板失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		open, _ := settingsTreeSheetState(st)
		return open == "" && !hasText(tt, "Cursor")
	})
}

// TestWorkbenchSettings_ToggleAndPersist 验证开关写入配置，默认视图写回配置。
func TestWorkbenchSettings_ToggleAndPersist(t *testing.T) {
	fake := NewFakeClient()
	fake.SetContextDoc("api-design.md", "# API")

	s := newChatState(fake)
	s.projects = []Project{{ID: "p1", Name: "demo", Path: newWorkbenchProject(t, nil, map[string]string{"api-design.md": "# API"})}}
	dataDir := settingsTestDir(t)
	st := NewSettingsState(dataDir, nil, s)
	tt := ui.NewTester(func() { renderPageWorkbench(st) }, 1000, 4000)
	waitFor(t, tt, func() bool { return hasText(tt, "Api Design") })

	initialGuidance := st.cfg.Workbench.ContextGuidanceEnabled()
	if err := tt.Click("切换注入项目说明"); err != nil {
		t.Fatalf("click guidance switch failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		return st.cfg.Workbench.ContextInjectsGuidance != nil &&
			*st.cfg.Workbench.ContextInjectsGuidance != initialGuidance
	})
	if !st.cfg.Workbench.ContextGuidanceEnabled() {
		if err := tt.Click("切换注入项目说明"); err != nil {
			t.Fatalf("重新开启项目说明失败: %v", err)
		}
		waitFor(t, tt, func() bool { return st.cfg.Workbench.ContextGuidanceEnabled() })
	}

	if err := tt.Click("切换Api Design"); err != nil {
		t.Fatalf("click custom doc switch failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		return slices.Contains(st.cfg.Workbench.ContextInjectCustomDocs, "docs/api-design.md")
	})

	if err := tt.Click("列表"); err != nil {
		t.Fatalf("click list view segment failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		return st.cfg.Workbench.KanbanDefaultView == config.KanbanViewList
	})

	cfg, err := config.Load(dataDir)
	if err != nil {
		t.Fatalf("load saved config failed: %v", err)
	}
	if !contextInjectDocEnabled(cfg.Workbench.ContextInjectCustomDocs, "docs/api-design.md") {
		t.Fatalf("自定义文档开关未持久化: %+v", cfg.Workbench.ContextInjectCustomDocs)
	}
	if !slices.Contains(cfg.Workbench.ContextInjectCustomDocs, "docs/api-design.md") {
		t.Fatalf("自定义文档应以 docs/<file> 作为 key 保存: %+v", cfg.Workbench.ContextInjectCustomDocs)
	}
	if cfg.Workbench.KanbanDefaultView != config.KanbanViewList {
		t.Fatalf("默认视图未持久化: %q", cfg.Workbench.KanbanDefaultView)
	}
}

// countText 统计渲染树中文本包含 text 的节点数量；长文案换行时仍按完整文本登记。
func countText(tt *ui.Tester, text string) int {
	n := 0
	for _, t := range tt.Texts() {
		if strings.Contains(t, text) {
			n++
		}
	}
	return n
}

// TestWorkbenchSettings_NoCustomDocs 验证没有自定义文档时不渲染统计行或空态说明，仍列出标准文档。
func TestWorkbenchSettings_NoCustomDocs(t *testing.T) {
	fake := NewFakeClient()
	s := newChatState(fake)
	s.projects = []Project{{ID: "p1", Name: "demo", Path: newWorkbenchProject(t, nil, nil)}}

	st := NewSettingsState(settingsTestDir(t), nil, s)
	tt := ui.NewTester(func() { renderPageWorkbench(st) }, 420, 4000)

	waitFor(t, tt, func() bool { return hasText(tt, "Notes") })
	if hasText(tt, "标准 ") || hasText(tt, " · 自定义 ") {
		t.Fatalf("不应显示文档数量统计行: %v", tt.Texts())
	}
	if hasText(tt, "暂无自定义文档") {
		t.Fatalf("没有自定义文档时不该再渲染空态说明: %v", tt.Texts())
	}
	if !hasText(tt, "Notes") {
		t.Fatalf("标准文档仍应列出: %v", tt.Texts())
	}
}

// TestWorkbenchSettings_NoManifest 验证没有建立项目文档时只在注入文档行显示一次“未建立项目文档”。
func TestWorkbenchSettings_NoManifest(t *testing.T) {
	s := newChatState(NewFakeClient())
	// 未选择任何项目，workbenchContextManifest 返回 nil。
	st := NewSettingsState(settingsTestDir(t), nil, s)
	tt := ui.NewTester(func() { renderPageWorkbench(st) }, 1000, 4000)

	if n := countText(tt, "未建立项目文档"); n != 1 {
		t.Fatalf("“未建立项目文档”应只出现一次，实际 %d 次: %v", n, tt.Texts())
	}
	if !hasText(tt, "注入文档") {
		t.Fatalf("缺少注入文档行: %v", tt.Texts())
	}
	if hasText(tt, "暂无自定义文档") {
		t.Fatalf("manifest 为 nil 时不应渲染自定义文档空态说明: %v", tt.Texts())
	}
}

// TestWorkbenchSettings_StandardDocsListed 验证四篇标准文档即使未创建也排在自定义文档之前，
// 开关按 refID 保存，并且与注入侧 BuildGuidanceWithOptions 的匹配 key 一致。
func TestWorkbenchSettings_StandardDocsListed(t *testing.T) {
	project := newWorkbenchProject(t, map[string]string{"instructions": "# Rules"}, map[string]string{"api-design.md": "# API"})
	s := newChatState(NewFakeClient())
	s.projects = []Project{{ID: "p1", Name: "demo", Path: project}}
	st := NewSettingsState(settingsTestDir(t), nil, s)

	var manifest *projctx.Manifest
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		if manifest = workbenchContextManifest(st); manifest != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	docs := workbenchContextInjectEntries(manifest)
	if len(docs) != 5 {
		t.Fatalf("expected 4 standard + 1 custom docs, got %+v", docs)
	}
	wantRefs := []string{"instructions", "overview", "decisions", "notes", "docs/api-design.md"}
	wantTitles := []string{"Instructions", "Overview", "Decisions", "Notes", "Api Design"}
	for i, doc := range docs {
		if doc.refID != wantRefs[i] || doc.title != wantTitles[i] {
			t.Fatalf("doc %d mismatch: %+v", i, doc)
		}
	}
	if !docs[0].exists || docs[1].exists {
		t.Fatalf("标准文档存在状态错误: %+v", docs[:2])
	}

	// 注入侧：标准名匹配根部文件，自定义文档用 docs/<file> 匹配；历史保存的文件名仍需被识别。
	guidance, err := projctx.BuildGuidanceWithOptions(project, projctx.GuidanceOptions{CustomDocs: []string{contextInjectDocKey("api-design.md")}})
	if err != nil {
		t.Fatalf("BuildGuidanceWithOptions failed: %v", err)
	}
	if !strings.Contains(guidance, "# Rules") || !strings.Contains(guidance, "# API") {
		t.Fatalf("注入路径未读到标准/自定义文档: %q", guidance)
	}

	// 开关渲染：标准文档开关置灰，自定义文档可切换，保存的 key 为 refID。
	tt := ui.NewTester(func() { renderPageWorkbench(st) }, 1000, 4000)
	waitFor(t, tt, func() bool { return hasText(tt, "Instructions") })
	if err := tt.Click("切换Instructions"); err != nil {
		t.Fatalf("standard doc switch should be disabled: %v", err)
	}
	if contextInjectDocEnabled(st.cfg.Workbench.ContextInjectCustomDocs, "instructions") {
		t.Fatalf("置灰的标准文档开关不应写入配置: %+v", st.cfg.Workbench.ContextInjectCustomDocs)
	}
	if err := tt.Click("切换Api Design"); err != nil {
		t.Fatalf("click custom doc switch failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		return slices.Contains(st.cfg.Workbench.ContextInjectCustomDocs, "docs/api-design.md")
	})
	if !contextInjectDocEnabled(st.cfg.Workbench.ContextInjectCustomDocs, "api-design.md") {
		t.Fatalf("历史文件名 key 应被识别: %+v", st.cfg.Workbench.ContextInjectCustomDocs)
	}
	if len(setContextInjectDocEnabled([]string{"instructions", "notes.md"}, "notes.md", false)) != 1 {
		t.Fatal("取消开关时应同时清除按文件名保存的历史 key")
	}
}

func TestSettingsWorkbench_WorktreeSheetAndSourceControl(t *testing.T) {
	resetArchiveWorktreeStateForTest()
	t.Cleanup(resetArchiveWorktreeStateForTest)
	globalArchiveWorktreeState.mu.Lock()
	globalArchiveWorktreeState.loaded = true
	globalArchiveWorktreeState.items = []archiveWorktreeItem{{Path: "/wt/example", Clean: true}}
	globalArchiveWorktreeState.mu.Unlock()
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(NewFakeClient()))
	tt := ui.NewTester(func() {
		renderPageSourceControl(st)
		renderActiveSettingsTreeSheet(st)
	}, 1000, 5000)
	wbPage, ok := settingsTreePageOf("workbench")
	if !ok {
		t.Fatal("工作台页未注册")
	}
	if len(wbPage.Sections) == 0 || wbPage.Sections[len(wbPage.Sections)-1].ID != "advanced.workbench" {
		t.Fatal("工作台页末尾应为高级设置")
	}
	page, ok := settingsTreePageOf("sourceControl")
	if !ok {
		t.Fatal("版本与存储页未注册")
	}
	rows := make(map[string]bool)
	var advSCSection *settingsSection
	for i := range page.Sections {
		section := page.Sections[i]
		if section.ID == "advanced.sourceControl" {
			advSCSection = &page.Sections[i]
		}
		for _, row := range section.Rows {
			if rows[row.ID] {
				t.Fatalf("版本与存储页行 ID 重复: %q", row.ID)
			}
			rows[row.ID] = true
		}
	}
	for _, id := range []string{
		"row-sc-generate-commit-msg", "row-sc-commit-instructions", "row-sc-commit-model",
		"row-sc-default-workspace-mode", "row-sc-auto-cleanup-delete", "row-sc-auto-cleanup-merged",
		"row-sc-worktree-cleanup", "row-storage-cleanup",
	} {
		if !rows[id] {
			t.Fatalf("版本与存储页缺少行: %q", id)
		}
	}
	if advSCSection == nil {
		t.Fatal("版本与存储页缺少版本控制高级设置分节")
	}
	if len(page.Sections) == 0 || page.Sections[len(page.Sections)-1].ID != "storage.cleanup" {
		t.Fatal("版本与存储页末尾应为存储清理")
	}
	advancedRows := make(map[string]bool)
	for _, row := range advSCSection.Rows {
		advancedRows[row.ID] = true
	}
	for _, id := range []string{"row-sc-init-submodules", "row-sc-clone-ignored", "row-sc-clone-ignored-patterns"} {
		if !advancedRows[id] {
			t.Fatalf("版本控制高级设置缺少行 %q", id)
		}
	}
	for _, text := range []string{"自动生成提交信息", "默认工作区模式", "Worktree 清理"} {
		if !hasText(tt, text) {
			t.Fatalf("版本控制页缺少 %q: %v", text, tt.Texts())
		}
	}
	if err := tt.Click("Worktree 清理 1 个"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "/wt/example") })
	if err := tt.Click("example"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("清理所选"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "清理 Worktree") && hasText(tt, "确认删除") })
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return !hasText(tt, "确认删除") })
}

func TestGlobalInstructionsEditor_StackedLayoutAndInlineControls(t *testing.T) {
	if !settingRowStacked(globalInstructionsControl{}) {
		t.Fatal("globalInstructionsControl 必须走堆叠布局")
	}

	home := t.TempDir()
	testenv.SetHome(t, home)
	path := filepath.Join(home, ".agents", "AGENTS.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("初值"), 0o644); err != nil {
		t.Fatal(err)
	}

	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.Open()
	st.selectSettingsPage("workbench")

	tt := ui.NewTesterWith(func() {
		renderSettingsWindow(st)
	}, 1000, 800, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()

	titleInfo, ok := tt.Find("AGENTS.md")
	if !ok {
		t.Fatal("缺少 AGENTS.md 标题")
	}
	inputInfo, ok := tt.AccessByRole(ui.RoleTextField, "AGENTS.md")
	if !ok {
		t.Fatal("缺少 AGENTS.md 输入框")
	}
	if inputInfo.Bounds.Y < titleInfo.Y+titleInfo.H {
		t.Fatalf("输入框应位于标题下方：title=%+v input=%+v", titleInfo, inputInfo.Bounds)
	}
	cardInfo, ok := tt.Find("设置卡片 workbench.instructions")
	if !ok || inputInfo.Bounds.W < cardInfo.W*0.8 {
		t.Fatalf("输入框应占满卡片宽度：card=%+v input=%+v", cardInfo, inputInfo.Bounds)
	}

	wantPath := filepath.Join("~", ".agents", "AGENTS.md")
	if !hasText(tt, wantPath) {
		t.Fatalf("缺少缩写路径按钮 %q: %v", wantPath, tt.Texts())
	}
	if !hasText(tt, "展开编辑") {
		t.Fatalf("缺少展开编辑按钮: %v", tt.Texts())
	}
}

func TestGlobalInstructionsEditor_SaveUpdatesDiskAndState(t *testing.T) {
	setAppReduceMotion(t, true)
	home := t.TempDir()
	testenv.SetHome(t, home)
	path := filepath.Join(home, ".agents", "AGENTS.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("# 旧指令"), 0o644); err != nil {
		t.Fatal(err)
	}

	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.Open()
	st.selectSettingsPage("workbench")

	tt := ui.NewTesterWith(func() {
		renderSettingsWindow(st)
	}, 1200, 900, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()

	if err := settingsClick(t, tt, "展开编辑"); err != nil {
		t.Fatalf("点击展开编辑失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return st.globalInstructionsEditor.open && st.globalInstructionsEditor.state != nil && hasText(tt, "保存")
	})

	if st.globalInstructionsEditor.base != "# 旧指令" {
		t.Fatalf("base = %q，期望 %q", st.globalInstructionsEditor.base, "# 旧指令")
	}
	if got := st.globalInstructionsEditor.state.Buffer.String(); got != "# 旧指令" {
		t.Fatalf("buffer = %q，期望 %q", got, "# 旧指令")
	}

	const nextText = "# 新指令\n- 保持简洁"
	st.globalInstructionsEditor.state.Buffer.Set(nextText)
	tt.Frame()
	if !hasText(tt, "未保存") {
		t.Fatalf("修改后应显示未保存标记: %v", tt.Texts())
	}

	if err := tt.Click("保存"); err != nil {
		t.Fatalf("点击保存失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return !st.globalInstructions.dirty && st.globalInstructionsEditor.base == nextText
	})

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != nextText {
		t.Fatalf("磁盘内容 = %q，期望 %q", string(data), nextText)
	}
	if st.globalInstructions.value != nextText {
		t.Fatalf("内存值 = %q，期望 %q", st.globalInstructions.value, nextText)
	}
	if hasText(tt, "未保存") {
		t.Fatalf("保存后应清除未保存标记: %v", tt.Texts())
	}

	// 关闭后若存在未落盘的行内修改，重新打开时应同步该草稿。
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("点击取消失败: %v", err)
	}
	waitFor(t, tt, func() bool { return !st.globalInstructionsEditor.open })

	st.globalInstructions.value = "行内草稿"
	st.globalInstructions.dirty = true
	if err := settingsClick(t, tt, "展开编辑"); err != nil {
		t.Fatalf("再次点击展开编辑失败: %v", err)
	}
	waitFor(t, tt, func() bool { return st.globalInstructionsEditor.open })
	if st.globalInstructionsEditor.base != "行内草稿" || st.globalInstructionsEditor.state.Buffer.String() != "行内草稿" {
		t.Fatalf("打开弹窗未同步行内改动: base=%q buf=%q", st.globalInstructionsEditor.base, st.globalInstructionsEditor.state.Buffer.String())
	}
}

func TestGlobalInstructionsEditorSurvivesThemeSwitch(t *testing.T) {
	resetRuntimeTheme(t)
	setActiveTheme(config.AppearanceConfig{Theme: config.ThemeLight, ReduceMotion: true})
	home := t.TempDir()
	testenv.SetHome(t, home)
	path := filepath.Join(home, ".agents", "AGENTS.md")

	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.Open()
	st.selectSettingsPage("workbench")
	tt := ui.NewTesterWith(func() {
		applyAppTheme()
		renderSettingsWindow(st)
	}, 1200, 900, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()

	if err := settingsClick(t, tt, "展开编辑"); err != nil {
		t.Fatalf("点击展开编辑失败: %v", err)
	}
	editorInfo := func() (ui.AccessInfo, bool) {
		return tt.AccessByRole(ui.RoleTextField, "全局指令编辑器")
	}
	typeInEditor := func(text string) {
		var info ui.AccessInfo
		waitFor(t, tt, func() bool {
			var ok bool
			info, ok = editorInfo()
			return ok && info.Bounds.W > 0 && info.Bounds.H > 0
		})
		tt.ClickAt(ui.Point{X: info.Bounds.Center().X, Y: info.Bounds.Y + min(float32(12), info.Bounds.H/2)})
		tt.Type(text)
	}
	const before, after = "切换前", "切换后"
	typeInEditor(before)

	setActiveTheme(config.AppearanceConfig{Theme: config.ThemeDark, ReduceMotion: true})
	waitFor(t, tt, func() bool { return themeDark.Load() })
	typeInEditor(after)
	const want = before + after
	waitFor(t, tt, func() bool {
		info, ok := editorInfo()
		return ok && info.Value == want
	})

	if err := tt.Click("保存"); err != nil {
		t.Fatalf("点击保存失败: %v", err)
	}
	waitFor(t, tt, func() bool { return st.globalInstructionsEditor.base == want })
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != want {
		t.Fatalf("磁盘内容 = %q，期望 %q", data, want)
	}
}

func TestGlobalInstructionsEditor_CloseConfirmAndDiscard(t *testing.T) {
	home := t.TempDir()
	testenv.SetHome(t, home)
	path := filepath.Join(home, ".agents", "AGENTS.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("初始内容"), 0o644); err != nil {
		t.Fatal(err)
	}

	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.Open()
	st.selectSettingsPage("workbench")

	tt := ui.NewTesterWith(func() {
		renderSettingsWindow(st)
	}, 1200, 900, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()

	if err := tt.Click("展开编辑"); err != nil {
		t.Fatalf("点击展开编辑失败: %v", err)
	}
	waitFor(t, tt, func() bool { return st.globalInstructionsEditor.open })

	st.globalInstructionsEditor.state.Buffer.Set("未保存改动")
	tt.Frame()

	if err := tt.Click("取消"); err != nil {
		t.Fatalf("点击取消失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return st.globalInstructionsEditor.confirm && hasText(tt, "放弃未保存修改？")
	})

	if err := tt.Click("继续编辑"); err != nil {
		t.Fatalf("点击继续编辑失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return !st.globalInstructionsEditor.confirm && st.globalInstructionsEditor.open
	})

	tt.Key(0, ui.KeyEscape)
	waitFor(t, tt, func() bool {
		return st.globalInstructionsEditor.confirm && hasText(tt, "放弃未保存修改？")
	})
	if !st.IsOpen() {
		t.Fatal("弹出放弃确认时不应关闭设置窗口")
	}

	if err := tt.Click("放弃"); err != nil {
		t.Fatalf("点击放弃失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return !st.globalInstructionsEditor.open && !st.globalInstructionsEditor.confirm
	})

	if st.globalInstructions.value != "初始内容" {
		t.Fatalf("放弃后内存值应保持不变，实际 %q", st.globalInstructions.value)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "初始内容" {
		t.Fatalf("放弃后磁盘不应被改写: %q err=%v", string(data), err)
	}
	if !st.IsOpen() {
		t.Fatal("放弃并关闭编辑器弹窗后设置窗口应保持打开")
	}
}

func TestGlobalInstructionsEditor_CloseUnmodifiedDirectly(t *testing.T) {
	home := t.TempDir()
	testenv.SetHome(t, home)

	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.Open()
	st.selectSettingsPage("workbench")

	tt := ui.NewTesterWith(func() {
		renderSettingsWindow(st)
	}, 1200, 900, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()

	if err := tt.Click("展开编辑"); err != nil {
		t.Fatalf("点击展开编辑失败: %v", err)
	}
	waitFor(t, tt, func() bool { return st.globalInstructionsEditor.open })

	if err := tt.Click("取消"); err != nil {
		t.Fatalf("点击取消失败: %v", err)
	}
	waitFor(t, tt, func() bool { return !st.globalInstructionsEditor.open })
	if st.globalInstructionsEditor.confirm || hasText(tt, "放弃未保存修改？") {
		t.Fatal("无改动关闭不应进入确认状态")
	}
	if !st.IsOpen() {
		t.Fatal("无改动关闭编辑器不应关闭设置窗口")
	}

	if err := tt.Click("展开编辑"); err != nil {
		t.Fatalf("再次点击展开编辑失败: %v", err)
	}
	waitFor(t, tt, func() bool { return st.globalInstructionsEditor.open })

	tt.Key(0, ui.KeyEscape)
	waitFor(t, tt, func() bool { return !st.globalInstructionsEditor.open })
	if st.globalInstructionsEditor.confirm || hasText(tt, "放弃未保存修改？") {
		t.Fatal("无改动按 Esc 关闭不应进入确认状态")
	}
	if !st.IsOpen() {
		t.Fatal("无改动按 Esc 关闭编辑器不应关闭设置窗口")
	}
}

func TestGlobalInstructionsEditor_MotionSettles(t *testing.T) {
	setAppReduceMotion(t, false)
	home := t.TempDir()
	testenv.SetHome(t, home)

	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.Open()
	st.selectSettingsPage("workbench")

	tt := ui.NewTesterWith(func() {
		renderSettingsWindow(st)
	}, 1200, 900, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: false}})
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("静止状态下不应请求下一帧")
	}

	if err := tt.Click("展开编辑"); err != nil {
		t.Fatalf("点击展开编辑失败: %v", err)
	}
	waitFor(t, tt, func() bool { return st.globalInstructionsEditor.open })
	tt.Advance(DurSlow + 2*time.Second)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("弹窗打开动画结束后不应继续请求下一帧")
	}

	if err := tt.Click("取消"); err != nil {
		t.Fatalf("点击取消失败: %v", err)
	}
	waitFor(t, tt, func() bool { return !st.globalInstructionsEditor.open })
	tt.Advance(DurSnap + 2*time.Second)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("弹窗关闭动画结束后不应继续请求下一帧")
	}
}
