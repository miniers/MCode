package mcodeui

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/agentconf"
	"mcode/internal/fsutil"
	"mcode/internal/testenv"
)

func TestSkillsDeleteButtonAndConfirm(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("仅 macOS 使用替换的废纸篓目录")
	}
	home := testenv.TempHome(t)
	dir := filepath.Join(home, ".agents", "skills", "local-skill")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: local-skill\n---"), 0o644); err != nil {
		t.Fatal(err)
	}
	trash := t.TempDir()
	previous := fsutil.TrashDir
	fsutil.TrashDir = func() (string, error) { return trash, nil }
	t.Cleanup(func() { fsutil.TrashDir = previous })
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.agentConfLoaded = true
	st.skills = []agentconf.Skill{
		{Agent: "codex", Scope: "global", Name: "local-skill", Path: filepath.Join(dir, "SKILL.md"), Enabled: true},
		{Agent: "claude", Scope: "external", Plugin: "plugin", Name: "plugin-skill", Enabled: true},
	}
	tt := ui.NewTester(func() { renderSkillsContent(st) }, 1200, 1000)
	if _, ok := tt.Find("删除技能「local-skill」"); ok {
		t.Fatal("主行不应直接露出删除按钮")
	}
	if err := tt.Click("更多操作「plugin-skill」"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(motionPop + 60*time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("删除技能「plugin-skill」"); ok {
		t.Fatal("插件技能菜单不应有删除按钮")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(motionPop + 60*time.Millisecond)
	tt.Frame()
	if err := tt.Click("更多操作「local-skill」"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(motionPop + 60*time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("删除技能「local-skill」"); !ok {
		t.Fatal("非插件技能菜单缺少删除按钮")
	}
	if err := tt.Click("删除技能「local-skill」"); err != nil {
		t.Fatal(err)
	}
	if !hasText(tt, "将把 local-skill 移到废纸篓。") {
		t.Fatal("缺少删除确认正文")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("确认前不能删除技能")
	}
	if err := tt.Click("取消删除技能"); err != nil {
		t.Fatal(err)
	}
	if hasText(tt, "将把 local-skill 移到废纸篓。") {
		t.Fatal("取消后确认框仍在")
	}
	if err := tt.Click("更多操作「local-skill」"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(motionPop + 60*time.Millisecond)
	tt.Frame()
	if err := tt.Click("删除技能「local-skill」"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("确认删除技能"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return !st.agentConfLoading && len(st.skills) == 0 && st.skillsPage != nil && !st.skillsPage.busy
	})
	if _, err := os.Stat(filepath.Join(trash, "local-skill", "SKILL.md")); err != nil {
		t.Fatalf("技能未移到测试废纸篓：%v", err)
	}
}

func TestSkillsImportPicker(t *testing.T) {
	home := testenv.TempHome(t)
	source := filepath.Join(t.TempDir(), "imported-skill")
	if err := os.Mkdir(source, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "SKILL.md"), []byte("---\nname: imported-skill\n---"), 0o644); err != nil {
		t.Fatal(err)
	}
	previous := pickSkillFolder
	t.Cleanup(func() { pickSkillFolder = previous })
	var calls atomic.Int32
	release := make(chan struct{})
	pickSkillFolder = func() (string, bool, error) {
		calls.Add(1)
		<-release
		return source, true, nil
	}
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.agentConfLoaded = true
	tt := ui.NewTester(func() { renderSkillsContent(st) }, 1200, 800)
	if err := tt.Click("导入"); err != nil {
		t.Fatal(err)
	}
	// 选择器还未返回，渲染和重复点击都应可完成，且只启动一次操作。
	importSkillFolder(st)
	close(release)
	waitFor(t, tt, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return !st.agentConfLoading && st.skillsPage != nil && !st.skillsPage.busy && len(st.skills) == 1
	})
	if calls.Load() != 1 {
		t.Fatalf("选择器调用次数：%d", calls.Load())
	}
	if !hasText(tt, "imported-skill") {
		t.Fatal("导入后未刷新技能列表")
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "skills", "imported-skill", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
}

func TestSkillsImportPickerErrorAndCancel(t *testing.T) {
	testenv.TempHome(t)
	previous := pickSkillFolder
	t.Cleanup(func() { pickSkillFolder = previous })
	pickSkillFolder = func() (string, bool, error) { return "", false, errors.New("选择失败") }
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.agentConfLoaded = true
	tt := ui.NewTester(func() { renderSkillsContent(st) }, 1200, 800)
	if err := tt.Click("导入"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "选择失败") })
	pickSkillFolder = func() (string, bool, error) { return "", false, nil }
	if err := tt.Click("导入"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.skillsPage != nil && !st.skillsPage.busy && st.agentConfWriteErr == ""
	})
}

func TestSkillsOperationCompletionAfterClose(t *testing.T) {
	testenv.TempHome(t)
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.agentConfLoaded = true
	release := make(chan struct{})
	runSkillOperation(st, func() (bool, error) {
		<-release
		return true, errors.New("关闭后的错误")
	})
	st.mu.Lock()
	page := st.skillsPage
	st.mu.Unlock()
	st.Close()
	close(release)
	tt := ui.NewTester(func() {}, 100, 100)
	waitFor(t, tt, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return !page.busy
	})
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.skillsPage != nil || st.agentConfLoading || st.agentConfWriteErr != "" {
		t.Fatal("关闭后的回调修改了设置页状态")
	}
}

// TestSettings_SkillToggle 测试技能启停开关的 UI 交互与持久化
func TestSettings_SkillToggle(t *testing.T) {
	testenv.TempHome(t)
	origScanSkills := scanSkills
	origScanMCP := scanMCP
	defer func() {
		scanSkills = origScanSkills
		scanMCP = origScanMCP
	}()

	testSkill := agentconf.Skill{
		Agent:       "claude",
		Scope:       "global",
		Name:        "toggleable-skill",
		Description: "可切换启用的技能说明",
		Path:        "/dummy/path/to/toggleable-skill/SKILL.md",
		Enabled:     true,
	}

	scanSkills = func(opts agentconf.Options) ([]agentconf.Skill, error) {
		sk := testSkill
		sk.Enabled = agentconf.IsSkillActive(opts, sk)
		sk.Disabled = !sk.Enabled
		return []agentconf.Skill{sk}, nil
	}
	scanMCP = func(opts agentconf.Options) ([]agentconf.MCPServer, error) {
		return nil, nil
	}

	dataDir := settingsTestDir(t)
	st := NewSettingsState(dataDir, nil, nil)
	tt := ui.NewTester(func() { renderPageExtensions(st) }, 1000, 2000)

	// 确认技能名称与行更多操作按钮存在
	waitFor(t, tt, func() bool {
		_, moreOK := tt.Find("更多操作「toggleable-skill」")
		return hasText(tt, "toggleable-skill") && moreOK
	})

	// 点击技能启停开关
	switchKey := "切换toggleable-skill"
	if err := tt.Click(switchKey); err != nil {
		t.Fatalf("click switch failed: %v", err)
	}

	// 验证持久化层中该技能已变为非激活状态
	opts := agentconf.Options{DataDir: dataDir}
	waitFor(t, tt, func() bool {
		return !agentconf.IsSkillActive(opts, testSkill)
	})
}

func TestSkills_SingleCard(t *testing.T) {
	testenv.TempHome(t)
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.agentConfLoaded = true
	st.skills = []agentconf.Skill{
		{Scope: "project", Name: "project-skill", Enabled: true},
		{Agent: "claude", Scope: "global", Name: "global-skill", Enabled: true},
		{Scope: "external", Name: "external-skill", Enabled: true},
	}
	tt := ui.NewTester(func() { renderPageExtensions(st) }, 1000, 2000)
	for _, text := range []string{"设置卡片 skills.list", "全局技能 (2)", "导入", "全部范围"} {
		if _, ok := tt.Find(text); !ok {
			t.Fatalf("缺少 %q", text)
		}
	}
	for _, removed := range []string{"项目技能 (1)", "project-skill", "Claude 全局技能 (1)", "外部与插件技能 (1)"} {
		if hasText(tt, removed) {
			t.Fatalf("扩展页技能列表不应再出现 %q", removed)
		}
	}
	if err := tt.Click("搜索技能"); err != nil {
		t.Fatalf("点击搜索框失败: %v", err)
	}
	tt.Type("global-skill")
	if !hasText(tt, "global-skill") || hasText(tt, "project-skill") || hasText(tt, "external-skill") {
		t.Fatalf("搜索过滤结果不正确: %v", tt.Texts())
	}
}

func TestSettingsPageSkills_Tree(t *testing.T) {
	testenv.TempHome(t)
	dataDir := settingsTestDir(t)
	st := NewSettingsState(dataDir, nil, nil)
	st.agentConfLoaded = true
	first := agentconf.Skill{Agent: "claude", Scope: "global", Name: "first-skill", Enabled: true}
	second := agentconf.Skill{Agent: "claude", Scope: "global", Name: "second-skill", Enabled: true}
	st.skills = []agentconf.Skill{first, second}
	tt := ui.NewTester(func() { renderPageExtensions(st) }, 1000, 1000)
	if !hasText(tt, "技能") {
		t.Fatal("缺少技能标题")
	}
	a, ok := tt.Find("first-skill")
	if !ok {
		t.Fatal("缺少第一项技能")
	}
	b, ok := tt.Find("second-skill")
	if !ok || b.Y <= a.Y || b.X != a.X {
		t.Fatalf("技能应纵向排列: first=%+v second=%+v found=%v", a, b, ok)
	}
	for _, old := range []string{"技能通过标准 SKILL.md 文件定义说明", "停用仅影响 mcode 注入的技能提示和斜杠命令"} {
		if hasText(tt, old) {
			t.Fatalf("旧说明仍然可见: %s", old)
		}
	}
	if err := tt.Click("切换first-skill"); err != nil {
		t.Fatalf("切换技能失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return !agentconf.IsSkillActive(agentconf.Options{DataDir: dataDir}, first)
	})
}

// TestSkillAgentLabel 测试 Agent 徽标可读名称映射：非 ASCII 首字按 rune 大写，空串保持空。
func TestSkillAgentLabel(t *testing.T) {
	cases := []struct {
		name  string
		agent string
		want  string
	}{
		{"empty", "", ""},
		{"known", "antigravity", "Antigravity"},
		{"ascii", "mcode", "Mcode"},
		{"chinese", "中文", "中文"},
		{"emoji", "🤖bot", "🤖bot"},
		{"accented", "éclair", "Éclair"},
		{"invalid-utf8", "\xffbot", "\xffbot"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := skillAgentLabel(tc.agent); got != tc.want {
				t.Fatalf("skillAgentLabel(%q) = %q, want %q", tc.agent, got, tc.want)
			}
		})
	}
}

// TestCapitalizeFirstRune 测试按 rune 首字母大写：空串、ASCII、中文首字与多字节符号都不能被切碎。
func TestCapitalizeFirstRune(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"空串", "", ""},
		{"ascii", "claude", "Claude"},
		{"首字中文", "中文技能", "中文技能"},
		{"首字多字节符号", "★技能", "★技能"},
		{"拉丁重音", "émile", "Émile"},
		{"首字大写已大写", "Mcode", "Mcode"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := capitalizeFirstRune(tc.in); got != tc.want {
				t.Fatalf("capitalizeFirstRune(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestSkillMatchesQuery 测试技能搜索匹配：按 entry 任一成员的名称、描述、作用域、Agent 标签与路径均可命中。
func TestSkillMatchesQuery(t *testing.T) {
	entry := skillEntry{
		Name:        "find-skills",
		Description: "发现技能",
		Members: []agentconf.Skill{
			{
				Agent:       "cursor",
				Scope:       "global",
				Name:        "find-skills",
				Description: "发现技能",
				Path:        "/tmp/cursor-skills/find-skills/SKILL.md",
			},
			{
				Agent:       "codex",
				Scope:       "global",
				Name:        "find-skills",
				Description: "发现技能",
				Path:        "/tmp/agents-skills/find-skills/SKILL.md",
			},
		},
	}
	cases := []struct {
		query string
		want  bool
	}{
		{"", true},
		{"find", true},
		{"CURSOR", true},
		{"codex", true},
		{"发现", true},
		{"global", true},
		{"/tmp/cursor", true},
		{"/tmp/agents-skills", true},
		{"antigravity", false},
	}
	for _, c := range cases {
		if got := skillMatchesQuery(entry, c.query); got != c.want {
			t.Errorf("skillMatchesQuery(%q) = %v, want %v", c.query, got, c.want)
		}
	}
}

// TestApplySkillEnabledRollsBackOnWriteError 覆盖：技能启停写盘失败时不改内存状态（开关即回弹）
// 并把原因写进页面错误区，批量切换失败汇总条数（S-113）。
func TestApplySkillEnabledRollsBackOnWriteError(t *testing.T) {
	dataDir := settingsTestDir(t)
	// 用同名目录占住 skills.json，让写盘必然失败。
	if err := os.MkdirAll(filepath.Join(dataDir, "skills.json"), 0o755); err != nil {
		t.Fatal(err)
	}

	st := NewSettingsState(dataDir, nil, nil)
	sk := agentconf.Skill{Agent: "claude", Scope: "global", Name: "demo-skill", Enabled: true}
	st.skills = []agentconf.Skill{sk}

	applySkillEnabled(st, sk, false)

	if !st.skills[0].Enabled || st.skills[0].Disabled {
		t.Fatalf("写盘失败时不应改内存状态，实际 Enabled=%v Disabled=%v", st.skills[0].Enabled, st.skills[0].Disabled)
	}
	if !strings.Contains(st.agentConfWriteErr, "demo-skill") {
		t.Fatalf("写盘失败应写进页面错误区，实际 %q", st.agentConfWriteErr)
	}

	st.setAgentConfWriteErr("")
	setSkillsEnabled(st, []agentconf.Skill{sk}, false)
	if !strings.Contains(st.agentConfWriteErr, "1 个技能切换失败") {
		t.Fatalf("批量切换失败应汇总条数，实际 %q", st.agentConfWriteErr)
	}
	if !st.skills[0].Enabled {
		t.Fatalf("批量切换失败时也不应改内存状态")
	}
}

// TestSameSkillDistinguishesPlugin 覆盖：同名同作用域但插件不同的两条技能不是同一条，
// 否则停用一个插件里的技能会把其他插件里的同名技能一起改掉。
func TestSameSkillDistinguishesPlugin(t *testing.T) {
	base := agentconf.Skill{Agent: "claude", Scope: "external", Plugin: "superpowers", Name: "brainstorming"}
	other := agentconf.Skill{Agent: "claude", Scope: "external", Plugin: "qa", Name: "brainstorming"}

	if !sameSkill(base, base) {
		t.Fatalf("完全相同的一条记录应判定为同一条技能")
	}
	if sameSkill(base, other) {
		t.Fatalf("仅插件名不同不应判定为同一条技能")
	}
	if sameSkill(other, base) {
		t.Fatalf("仅插件名不同不应判定为同一条技能（反向）")
	}
}

// TestRenderSkillListShowsPluginBadge 覆盖：插件成员在主行显示「Claude · 插件」徽标。
func TestRenderSkillListShowsPluginBadge(t *testing.T) {
	testenv.TempHome(t)
	origScanSkills := scanSkills
	origScanMCP := scanMCP
	defer func() {
		scanSkills = origScanSkills
		scanMCP = origScanMCP
	}()

	scanSkills = func(opts agentconf.Options) ([]agentconf.Skill, error) {
		return []agentconf.Skill{{
			Agent:       "claude",
			Scope:       "external",
			Plugin:      "superpowers",
			Name:        "brainstorming",
			Description: "插件里的技能",
			Path:        "/dummy/path/to/brainstorming/SKILL.md",
			Enabled:     true,
		}}, nil
	}
	scanMCP = func(opts agentconf.Options) ([]agentconf.MCPServer, error) {
		return nil, nil
	}

	st := NewSettingsState(settingsTestDir(t), nil, nil)
	tt := ui.NewTester(func() { renderPageExtensions(st) }, 1000, 2000)

	waitFor(t, tt, func() bool {
		return hasText(tt, "Claude · 插件") && hasText(tt, "brainstorming")
	})
	if hasText(tt, "停用仅影响 mcode 注入的技能提示和斜杠命令") {
		t.Fatalf("技能页不应显示旧说明")
	}
}

// TestRenderSkillListShowsInjectBadge 覆盖：列表按路径标注技能是否会被 mcode 注入——
// 全局 .agents/skills 下的技能显示「mcode 注入」，.claude/skills 下的显示「Agent 自行加载」，
// 即使两者的 Agent 标签都不是注入主力也不按 Agent 判定（M-301）。
func TestRenderSkillListShowsInjectBadge(t *testing.T) {
	home := t.TempDir()
	testenv.SetHome(t, home)
	origScanSkills := scanSkills
	origScanMCP := scanMCP
	defer func() {
		scanSkills = origScanSkills
		scanMCP = origScanMCP
	}()

	scanSkills = func(opts agentconf.Options) ([]agentconf.Skill, error) {
		return []agentconf.Skill{
			{
				Agent:       "codex",
				Scope:       "global",
				Name:        "injected-skill",
				Description: "由 mcode 注入的技能",
				Path:        filepath.Join(home, ".agents", "skills", "injected-skill", "SKILL.md"),
				Enabled:     true,
			},
			{
				Agent:       "claude",
				Scope:       "global",
				Name:        "agent-loaded-skill",
				Description: "由 Agent 自行加载的技能",
				Path:        filepath.Join(home, ".claude", "skills", "agent-loaded-skill", "SKILL.md"),
				Enabled:     true,
			},
		}, nil
	}
	scanMCP = func(opts agentconf.Options) ([]agentconf.MCPServer, error) {
		return nil, nil
	}

	st := NewSettingsState(settingsTestDir(t), nil, nil)
	tt := ui.NewTester(func() { renderPageExtensions(st) }, 1000, 2000)

	waitFor(t, tt, func() bool {
		return hasText(tt, "mcode 注入") && !hasText(tt, "Agent 自行加载") && hasText(tt, "injected-skill")
	})
	if hasText(tt, "标记为\"mcode 注入\"的技能会进入提示词") {
		t.Fatalf("技能页不应显示旧说明")
	}
}

// TestSettingsPageSkills_SearchFiltersByTitle 覆盖顶部搜索框：按标题过滤、无匹配时给空态提示。
// 直接更新 SettingsState 中的搜索信号也能驱动过滤。
func TestSettingsPageSkills_SearchFiltersByTitle(t *testing.T) {
	testenv.TempHome(t)
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.agentConfLoaded = true
	st.skills = []agentconf.Skill{
		{Agent: "claude", Scope: "global", Name: "first-skill", Enabled: true},
		{Agent: "claude", Scope: "global", Name: "second-skill", Enabled: true},
	}
	tt := ui.NewTester(func() { renderPageExtensions(st) }, 1000, 4000)
	if !hasText(tt, "first-skill") || !hasText(tt, "second-skill") {
		t.Fatalf("未过滤时应列出全部技能: %v", tt.Texts())
	}

	// 点搜索框再输入：Tester 认 Label「搜索技能」，不认 c.Key。
	if err := tt.Click("搜索技能"); err != nil {
		t.Fatalf("点击搜索框失败: %v", err)
	}
	tt.Type("FIRST")
	if !hasText(tt, "first-skill") {
		t.Fatalf("命中搜索词的技能应保留: %v", tt.Texts())
	}
	if hasText(tt, "second-skill") {
		t.Fatalf("不匹配搜索词的技能应被过滤: %v", tt.Texts())
	}

	// 换一个不存在的关键字：只剩空态提示。
	if !tt.Command("selectAll") {
		t.Fatal("搜索框未响应全选")
	}
	tt.Type("不存在的技能")
	search := getSkillsSearchText(st)
	if got := search.Peek(); got != "不存在的技能" {
		t.Fatalf("替换后的搜索文本 = %q，期望不存在的技能", got)
	}
	if hasText(tt, "first-skill") || hasText(tt, "second-skill") {
		t.Fatalf("无匹配时不应列出技能: %v", tt.Texts())
	}
	if !hasText(tt, "无匹配的全局技能") {
		t.Fatalf("无匹配时应给空态提示: %v", tt.Texts())
	}

	search.Set("second")
	tt.Frame()
	if hasText(tt, "first-skill") || !hasText(tt, "second-skill") || hasText(tt, "无匹配的全局技能") {
		t.Fatalf("直接更新搜索信号后应只列出 second-skill: %v", tt.Texts())
	}
}

func TestSkillsEmptyAndSheetClose(t *testing.T) {
	testenv.TempHome(t)
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.agentConfLoaded = true
	sh := settingsSheet{ID: "skills-test", Title: "技能", Body: renderSkillsContent}
	openSettingsSheet(st, sh.ID, "")
	t.Cleanup(func() { closeSettingsSheet(st) })
	tt := ui.NewTester(func() { renderSettingsTreeSheet(st, sh) }, 1000, 800)
	if _, ok := tt.Find("未发现技能"); !ok {
		t.Fatal("无技能时应显示空态")
	}
	count := 0
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == "关闭技能" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("关闭按钮数量 = %d，期望 1", count)
	}
	if err := tt.Click("关闭技能"); err != nil {
		t.Fatal(err)
	}
	if id, _ := settingsTreeSheetState(st); id != "" {
		t.Fatalf("关闭后仍打开面板 %q", id)
	}
}

// TestSettingsPageSkills_StateLivesOnSettingsState 覆盖页面状态收口：同一 st 两次取 getter 拿到同一个指针，
// 关面板后 skillsSearch 与 nowledgePage 清空，再打开时新建。
func TestSettingsPageSkills_StateLivesOnSettingsState(t *testing.T) {
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	search := getSkillsSearchText(st)
	if search != getSkillsSearchText(st) {
		t.Fatal("同一 st 两次取搜索文本应返回同一指针")
	}
	search.Set("first")
	space := getNowledgeSpacePageState(st)
	if space != getNowledgeSpacePageState(st) {
		t.Fatal("同一 st 两次取记忆空间页状态应返回同一指针")
	}

	st.Close()

	st.mu.Lock()
	searchField, spaceField := st.skillsSearch, st.nowledgePage
	st.mu.Unlock()
	if searchField != nil || spaceField != nil {
		t.Fatalf("Close 应清空页面状态，实际 skillsSearch=%v nowledgePage=%v", searchField, spaceField)
	}
	if getSkillsSearchText(st) == search {
		t.Fatal("重新打开应新建搜索文本，不复用已清空的对象")
	}
	if getNowledgeSpacePageState(st) == space {
		t.Fatal("重新打开应新建记忆空间页状态，不复用已清空的对象")
	}
}

// TestApplySkillEnabledOnlyTouchesSameAgent 覆盖 S-114：开关的乐观更新按 Agent + 作用域 + 名字匹配，
// 停用 claude 下的 foo 不应把 cursor 下的同名 foo 也改掉。
func TestApplySkillEnabledOnlyTouchesSameAgent(t *testing.T) {
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	claudeSkill := agentconf.Skill{Agent: "claude", Scope: "global", Name: "foo", Enabled: true}
	cursorSkill := agentconf.Skill{Agent: "cursor", Scope: "global", Name: "foo", Enabled: true}
	st.skills = []agentconf.Skill{claudeSkill, cursorSkill}

	applySkillEnabled(st, claudeSkill, false)

	if st.agentConfWriteErr != "" {
		t.Fatalf("写盘应成功，实际错误 %q", st.agentConfWriteErr)
	}
	if st.skills[0].Enabled || !st.skills[0].Disabled {
		t.Fatalf("claude 的 foo 应被停用，实际 Enabled=%v Disabled=%v", st.skills[0].Enabled, st.skills[0].Disabled)
	}
	if !st.skills[1].Enabled || st.skills[1].Disabled {
		t.Fatalf("cursor 的 foo 不应受影响，实际 Enabled=%v Disabled=%v", st.skills[1].Enabled, st.skills[1].Disabled)
	}
}

func TestSettingsPageSkills_Narrow640NoOverflow(t *testing.T) {
	longName := "very-long-skill-name-for-narrow-640-window-layout-check"
	tt, _ := newUIReview25SettingsTester(t, "extensions", 640, 700, func(_ *FakeClient, _ *chatState, st *SettingsState) {
		st.agentConfLoaded = true
		st.skills = []agentconf.Skill{
			{
				Agent:   "codex",
				Scope:   "global",
				Name:    longName,
				Path:    "/tmp/.agents/skills/" + longName + "/SKILL.md",
				Enabled: true,
			},
			{
				Agent:   "claude",
				Scope:   "external",
				Plugin:  "superpowers-marketplace-plugin",
				Name:    longName + "-plugin",
				Path:    "/tmp/.claude/plugins/" + longName + "/SKILL.md",
				Enabled: true,
			},
		}
	})
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("更多操作「" + longName + "」")
		return ok
	})
	assertUIReview25DetailBounds(t, tt, 640, "设置卡片 skills.list")
}

// TestSkillsRowMenu 覆盖技能列表行瘦身与 ··· 菜单：主行只留名称、副标题摘要与启停开关，
// 路径/在访达中显示/移到废纸篓收进行菜单，同一时刻最多开一个行菜单。
func TestSkillsRowMenu(t *testing.T) {
	testenv.TempHome(t)
	skill1 := agentconf.Skill{
		Agent:   "claude",
		Scope:   "global",
		Name:    "menu-skill-one",
		Path:    "/tmp/skills/menu-skill-one/SKILL.md",
		Enabled: true,
	}
	skill2 := agentconf.Skill{
		Agent:   "codex",
		Scope:   "external",
		Plugin:  "qa-plugin",
		Name:    "menu-skill-two",
		Path:    "/tmp/skills/menu-skill-two/SKILL.md",
		Enabled: true,
	}

	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.agentConfLoaded = true
	st.skills = []agentconf.Skill{skill1, skill2}
	tt := ui.NewTester(func() { renderSkillsContent(st) }, 1000, 900)

	// 主行不直接露出路径、访达入口、移到废纸篓。
	for _, hidden := range []string{skill1.Path, skill2.Path, revealInFileManagerLabel() + " · Claude", "移到废纸篓 · Claude"} {
		if hasText(tt, hidden) {
			t.Fatalf("未展开菜单时不应出现 %q", hidden)
		}
	}

	// 点击第一行 ···：显示第一行路径、在访达中显示 · Claude、移到废纸篓 · Claude。
	if err := tt.Click("更多操作「menu-skill-one」"); err != nil {
		t.Fatalf("点击第一行菜单失败: %v", err)
	}
	tt.Advance(motionPop + 60*time.Millisecond)
	tt.Frame()
	for _, want := range []string{skill1.Path, revealInFileManagerLabel() + " · Claude", "移到废纸篓 · Claude"} {
		if !hasText(tt, want) {
			t.Fatalf("第一行菜单缺少 %q，当前文本=%v", want, tt.Texts())
		}
	}
	if st.skillsPage == nil || !st.skillsPage.rowMenuOpen || st.skillsPage.rowMenuKey == "" {
		t.Fatalf("第一行菜单打开后行菜单状态异常: %+v", st.skillsPage)
	}
	firstMenuKey := st.skillsPage.rowMenuKey

	// 先按 Escape 关闭第一行菜单，再点第二行 ···（浮层打开时点别处先收起浮层；同一时刻最多开一个行菜单）。
	tt.Key(0, ui.KeyEscape)
	tt.Advance(motionPop + 60*time.Millisecond)
	tt.Frame()
	if st.skillsPage.rowMenuOpen || hasText(tt, skill1.Path) {
		t.Fatalf("按 Escape 后第一行菜单应关闭，rowMenuOpen=%v", st.skillsPage.rowMenuOpen)
	}

	// 点击第二行 ···：打开第二行菜单，行菜单状态切换且第一行菜单不重现；插件技能无移到废纸篓。
	if err := tt.Click("更多操作「menu-skill-two」"); err != nil {
		t.Fatalf("点击第二行菜单失败: %v", err)
	}
	tt.Advance(motionPop + 60*time.Millisecond)
	tt.Frame()
	if !st.skillsPage.rowMenuOpen || st.skillsPage.rowMenuKey == "" || st.skillsPage.rowMenuKey == firstMenuKey {
		t.Fatalf("第二行菜单打开后状态应切换（同一时刻最多开一个行菜单），first=%q got=%+v", firstMenuKey, st.skillsPage)
	}
	if hasText(tt, skill1.Path) {
		t.Fatalf("切换行菜单后第一行菜单应关闭，仍见 %q", skill1.Path)
	}
	if !hasText(tt, skill2.Path) || !hasText(tt, revealInFileManagerLabel()+" · Codex · 插件") {
		t.Fatalf("第二行菜单应显示路径与访达入口，当前文本=%v", tt.Texts())
	}
	if hasText(tt, "移到废纸篓") || hasText(tt, "移到废纸篓 · Codex · 插件") {
		t.Fatalf("插件技能行菜单不应显示「移到废纸篓」")
	}

	// 再次点击第二行 ···：菜单收起。
	if err := tt.Click("更多操作「menu-skill-two」"); err != nil {
		t.Fatalf("再次点击第二行菜单失败: %v", err)
	}
	tt.Advance(motionPop + 60*time.Millisecond)
	tt.Frame()
	if hasText(tt, skill2.Path) {
		t.Fatalf("再次点击后第二行菜单应关闭")
	}
}

func TestMergeSkills(t *testing.T) {
	list := []agentconf.Skill{
		{Agent: "claude", Scope: "global", Name: "brainstorming", Description: "head-desc", Digest: "aaaa1111", Path: "/home/.claude/skills/brainstorming/SKILL.md"},
		{Agent: "codex", Scope: "global", Name: "Surge", Digest: "bbbb2222", Path: "/home/.codex/skills/surge-cli/SKILL.md"},
		{Agent: "codex", Scope: "global", Name: "Brainstorming", Digest: "aaaa1111", Path: "/home/.codex/skills/brainstorming/SKILL.md"},
		{Agent: "claude", Scope: "external", Plugin: "my-plugin", Name: "brainstorming", Digest: "aaaa1111", Path: "/home/.claude/plugins/my-plugin/skills/brainstorming/SKILL.md"},
		{Agent: "cursor", Scope: "global", Name: "surge", Digest: "cccc3333", Path: "/home/.cursor/skills/surge-proxy/SKILL.md"},
		{Agent: "pi", Scope: "global", Name: "same-dir", Digest: "dddd4444", Path: "/home/.pi/agent/skills/same-dir/SKILL.md"},
		{Agent: "gemini", Scope: "global", Name: "same-dir", Digest: "eeee5555", Path: "/home/.gemini/config/skills/same-dir/SKILL.md"},
	}

	got := mergeSkills(list)
	if len(got) != 5 {
		t.Fatalf("mergeSkills count = %d, want 5: %+v", len(got), got)
	}

	// 1. 保持首次出现顺序，同名同 Digest 跨 Agent 与插件合并。
	if got[0].Name != "brainstorming" || len(got[0].Members) != 3 {
		t.Fatalf("got[0] = %+v, want brainstorming with 3 members", got[0])
	}
	if got[0].Members[0].Agent != "claude" || got[0].Members[1].Agent != "codex" || got[0].Members[2].Plugin != "my-plugin" {
		t.Fatalf("got[0] members order/content wrong: %+v", got[0].Members)
	}

	// 2. 同名不同 Digest 分两行，目录名不同时改用目录名区分。
	if got[1].Name != "surge-cli" || len(got[1].Members) != 1 {
		t.Fatalf("got[1] = %+v, want surge-cli", got[1])
	}
	if got[2].Name != "surge-proxy" || len(got[2].Members) != 1 {
		t.Fatalf("got[2] = %+v, want surge-proxy", got[2])
	}

	// 3. 同名不同 Digest 但目录名也相同时保持原名。
	if got[3].Name != "same-dir" || got[4].Name != "same-dir" {
		t.Fatalf("same-dir entries should keep original name, got %q and %q", got[3].Name, got[4].Name)
	}
}

func TestSkillAgentBadgeTogglesOnlyThatAgent(t *testing.T) {
	testenv.TempHome(t)
	origScanSkills, origScanMCP := scanSkills, scanMCP
	t.Cleanup(func() {
		scanSkills = origScanSkills
		scanMCP = origScanMCP
	})

	dataDir := settingsTestDir(t)
	claudeSkill := agentconf.Skill{Agent: "claude", Scope: "global", Name: "brainstorming", Digest: "abcd1234", Path: "/tmp/claude/brainstorming/SKILL.md", Enabled: true}
	codexSkill := agentconf.Skill{Agent: "codex", Scope: "global", Name: "brainstorming", Digest: "abcd1234", Path: "/tmp/codex/brainstorming/SKILL.md", Enabled: true}
	baseSkills := []agentconf.Skill{claudeSkill, codexSkill}
	scanSkills = func(opts agentconf.Options) ([]agentconf.Skill, error) {
		out := make([]agentconf.Skill, len(baseSkills))
		for i, sk := range baseSkills {
			sk.Enabled = agentconf.IsSkillActive(opts, sk)
			sk.Disabled = !sk.Enabled
			out[i] = sk
		}
		return out, nil
	}
	scanMCP = func(agentconf.Options) ([]agentconf.MCPServer, error) { return nil, nil }

	st := NewSettingsState(dataDir, nil, nil)
	st.agentConfLoaded = true
	st.skills = append([]agentconf.Skill(nil), baseSkills...)

	tt := ui.NewTester(func() { renderSkillsContent(st) }, 1000, 800)

	if !hasText(tt, "Agent (2/2)") {
		t.Fatalf("技能行缺少 Agent (2/2) 幽灵按钮: %v", tt.Texts())
	}
	if err := tt.Click("Agent「brainstorming」"); err != nil {
		t.Fatalf("打开 Agent 浮层失败: %v", err)
	}
	tt.Advance(motionPop + 60*time.Millisecond)
	tt.Frame()

	if err := tt.Click("Codex：已启用「brainstorming」"); err != nil {
		t.Fatalf("点击 Codex 浮层项失败: %v", err)
	}

	opts := agentconf.Options{DataDir: dataDir}
	waitFor(t, tt, func() bool {
		st.mu.Lock()
		loading := st.agentConfLoading
		st.mu.Unlock()
		return !loading && !agentconf.IsSkillActive(opts, codexSkill) && hasText(tt, "Agent (1/2)")
	})
	if !agentconf.IsSkillActive(opts, claudeSkill) {
		t.Fatal("点击 Codex 浮层项不应影响 Claude 成员")
	}
	if _, ok := tt.Find("Codex：已停用「brainstorming」"); !ok {
		t.Fatal("Codex 浮层项应更新为已停用标签")
	}
	if _, ok := tt.Find("Claude：已启用「brainstorming」"); !ok {
		t.Fatal("Claude 浮层项应保持已启用标签")
	}
}

func TestSkillRowToggleAffectsAllMembers(t *testing.T) {
	testenv.TempHome(t)
	origScanSkills, origScanMCP := scanSkills, scanMCP
	t.Cleanup(func() {
		scanSkills = origScanSkills
		scanMCP = origScanMCP
	})

	dataDir := settingsTestDir(t)
	claudeSkill := agentconf.Skill{Agent: "claude", Scope: "global", Name: "row-toggle-skill", Digest: "d1", Path: "/tmp/claude/row-toggle-skill/SKILL.md", Enabled: true}
	codexSkill := agentconf.Skill{Agent: "codex", Scope: "global", Name: "row-toggle-skill", Digest: "d1", Path: "/tmp/codex/row-toggle-skill/SKILL.md", Enabled: true}
	baseSkills := []agentconf.Skill{claudeSkill, codexSkill}
	scanSkills = func(opts agentconf.Options) ([]agentconf.Skill, error) {
		out := make([]agentconf.Skill, len(baseSkills))
		for i, sk := range baseSkills {
			sk.Enabled = agentconf.IsSkillActive(opts, sk)
			sk.Disabled = !sk.Enabled
			out[i] = sk
		}
		return out, nil
	}
	scanMCP = func(agentconf.Options) ([]agentconf.MCPServer, error) { return nil, nil }

	st := NewSettingsState(dataDir, nil, nil)
	st.agentConfLoaded = true
	st.skills = append([]agentconf.Skill(nil), baseSkills...)

	tt := ui.NewTester(func() { renderSkillsContent(st) }, 1000, 800)

	if err := tt.Click("切换row-toggle-skill"); err != nil {
		t.Fatalf("点击整行开关失败: %v", err)
	}
	opts := agentconf.Options{DataDir: dataDir}
	waitFor(t, tt, func() bool {
		st.mu.Lock()
		loading := st.agentConfLoading
		st.mu.Unlock()
		return !loading && !agentconf.IsSkillActive(opts, claudeSkill) && !agentconf.IsSkillActive(opts, codexSkill)
	})

	if err := tt.Click("切换row-toggle-skill"); err != nil {
		t.Fatalf("再次点击整行开关失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		st.mu.Lock()
		loading := st.agentConfLoading
		st.mu.Unlock()
		return !loading && agentconf.IsSkillActive(opts, claudeSkill) && agentconf.IsSkillActive(opts, codexSkill)
	})
}

func TestSkillBatchEnableOnlyThatAgent(t *testing.T) {
	testenv.TempHome(t)
	origScanSkills, origScanMCP := scanSkills, scanMCP
	t.Cleanup(func() {
		scanSkills = origScanSkills
		scanMCP = origScanMCP
	})

	dataDir := settingsTestDir(t)
	sharedClaude := agentconf.Skill{Agent: "claude", Scope: "global", Name: "shared-skill", Digest: "s1", Path: "/tmp/claude/shared-skill/SKILL.md", Enabled: true}
	sharedCodex := agentconf.Skill{Agent: "codex", Scope: "global", Name: "shared-skill", Digest: "s1", Path: "/tmp/codex/shared-skill/SKILL.md", Enabled: true}
	onlyClaude := agentconf.Skill{Agent: "claude", Scope: "global", Name: "claude-only-skill", Digest: "c1", Path: "/tmp/claude/claude-only-skill/SKILL.md", Enabled: true}
	baseSkills := []agentconf.Skill{sharedClaude, sharedCodex, onlyClaude}
	scanSkills = func(opts agentconf.Options) ([]agentconf.Skill, error) {
		out := make([]agentconf.Skill, len(baseSkills))
		for i, sk := range baseSkills {
			sk.Enabled = agentconf.IsSkillActive(opts, sk)
			sk.Disabled = !sk.Enabled
			out[i] = sk
		}
		return out, nil
	}
	scanMCP = func(agentconf.Options) ([]agentconf.MCPServer, error) { return nil, nil }

	st := NewSettingsState(dataDir, nil, nil)
	st.agentConfLoaded = true
	st.skills = append([]agentconf.Skill(nil), baseSkills...)

	opts := agentconf.Options{DataDir: dataDir}
	setSkillsEnabledIn(st, "", []agentconf.Skill{sharedCodex}, false)
	if agentconf.IsSkillActive(opts, sharedCodex) {
		t.Fatal("批量禁用 Codex 成员后应为停用")
	}
	if !agentconf.IsSkillActive(opts, sharedClaude) || !agentconf.IsSkillActive(opts, onlyClaude) {
		t.Fatal("批量禁用 Codex 不应影响 Claude 成员")
	}

	setSkillsEnabledIn(st, "", []agentconf.Skill{sharedCodex}, true)
	if !agentconf.IsSkillActive(opts, sharedCodex) {
		t.Fatal("批量开启 Codex 成员后应恢复启用")
	}
}

func TestSkillBadgeAnimationSettles(t *testing.T) {
	stubSkills := func(t *testing.T, dataDir string, base []agentconf.Skill) {
		origScanSkills, origScanMCP := scanSkills, scanMCP
		t.Cleanup(func() {
			scanSkills = origScanSkills
			scanMCP = origScanMCP
		})
		scanSkills = func(opts agentconf.Options) ([]agentconf.Skill, error) {
			out := make([]agentconf.Skill, len(base))
			for i, sk := range base {
				if sk.Disabled {
					out[i] = sk
					continue
				}
				sk.Enabled = agentconf.IsSkillActive(opts, sk)
				sk.Disabled = !sk.Enabled
				out[i] = sk
			}
			return out, nil
		}
		scanMCP = func(agentconf.Options) ([]agentconf.MCPServer, error) { return nil, nil }
	}

	t.Run("正常动效结束后不再请求下一帧", func(t *testing.T) {
		setAppReduceMotion(t, false)
		testenv.TempHome(t)
		dataDir := settingsTestDir(t)
		base := []agentconf.Skill{
			{Agent: "claude", Scope: "global", Name: "anim-skill", Digest: "a1", Enabled: true},
			{Agent: "codex", Scope: "global", Name: "anim-skill", Digest: "a1", Enabled: false, Disabled: true},
			{Agent: "cursor", Scope: "global", Name: "anim-skill", Digest: "a1", Enabled: false, Disabled: true},
		}
		_ = agentconf.SetSkillEnabled(agentconf.Options{DataDir: dataDir}, base[1], false)
		_ = agentconf.SetSkillEnabled(agentconf.Options{DataDir: dataDir}, base[2], false)
		stubSkills(t, dataDir, base)

		st := NewSettingsState(dataDir, nil, nil)
		st.agentConfLoaded = true
		st.skills = append([]agentconf.Skill(nil), base...)

		tt := ui.NewTester(func() { renderSkillsContent(st) }, 1000, 600)
		tt.Frame()

		if err := tt.Click("Agent「anim-skill」"); err != nil {
			t.Fatalf("打开 Agent 浮层失败: %v", err)
		}
		tt.Advance(motionPop + 60*time.Millisecond)
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatal("Agent 浮层展开后不应继续请求下一帧")
		}

		if err := tt.Click("Codex：已停用「anim-skill」"); err != nil {
			t.Fatalf("点击 Codex 浮层项失败: %v", err)
		}
		waitFor(t, tt, func() bool {
			st.mu.Lock()
			loading := st.agentConfLoading
			st.mu.Unlock()
			return !loading
		})
		tt.Advance(DurBase + 50*time.Millisecond)
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatal("Agent 浮层过渡结束后不应继续请求下一帧")
		}
	})

	t.Run("ReduceMotion开启时立即到终点", func(t *testing.T) {
		setAppReduceMotion(t, true)
		testenv.TempHome(t)
		dataDir := settingsTestDir(t)
		base := []agentconf.Skill{
			{Agent: "claude", Scope: "global", Name: "anim-skill", Digest: "a1", Enabled: true},
			{Agent: "codex", Scope: "global", Name: "anim-skill", Digest: "a1", Enabled: false, Disabled: true},
			{Agent: "cursor", Scope: "global", Name: "anim-skill", Digest: "a1", Enabled: false, Disabled: true},
		}
		_ = agentconf.SetSkillEnabled(agentconf.Options{DataDir: dataDir}, base[1], false)
		_ = agentconf.SetSkillEnabled(agentconf.Options{DataDir: dataDir}, base[2], false)
		stubSkills(t, dataDir, base)

		st := NewSettingsState(dataDir, nil, nil)
		st.agentConfLoaded = true
		st.skills = append([]agentconf.Skill(nil), base...)

		tt := ui.NewTesterWith(func() { renderSkillsContent(st) }, 1000, 600, ui.TesterOptions{
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.Frame()

		if err := tt.Click("Agent「anim-skill」"); err != nil {
			t.Fatalf("打开 Agent 浮层失败: %v", err)
		}
		if tt.FrameRequested() {
			t.Fatal("ReduceMotion 开启时打开 Agent 浮层不应请求后续帧")
		}
		if err := tt.Click("Codex：已停用「anim-skill」"); err != nil {
			t.Fatalf("点击 Codex 浮层项失败: %v", err)
		}
		waitFor(t, tt, func() bool {
			st.mu.Lock()
			loading := st.agentConfLoading
			st.mu.Unlock()
			return !loading
		})
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatal("ReduceMotion 开启时切换 Agent 项不应请求后续帧")
		}
	})
}
