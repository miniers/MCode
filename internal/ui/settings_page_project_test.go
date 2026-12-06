package mcodeui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/agentconf"
	"mcode/internal/config"
	"mcode/internal/reviewcheck"
	"mcode/internal/testenv"
)

func newProjectPageTestState(t *testing.T, dataDir string, projects []Project, selectedThreadProjID string) *SettingsState {
	t.Helper()
	fc := NewFakeClient()
	fc.SetMemorySpaces([]MemorySpace{{ID: "default", Name: "Default"}, {ID: "alpha", Name: "alpha"}, {ID: "beta", Name: "beta"}})
	chat := newChatState(fc)
	t.Cleanup(chat.close)
	chat.projects = append([]Project(nil), projects...)
	if selectedThreadProjID != "" {
		chat.selectedThreadID = "th-current"
		chat.threads = []Thread{{ID: "th-current", ProjectID: selectedThreadProjID}}
	}
	st := NewSettingsState(dataDir, nil, chat)
	st.open = true
	st.currentPage = "project"
	return st
}

func TestSettingsProjectPage_DefaultSelectsCurrentThreadProject(t *testing.T) {
	testenv.TempHome(t)
	dataDir := settingsTestDir(t)
	dirA := t.TempDir()
	dirB := t.TempDir()
	if err := reviewcheck.SaveProjectConfig(dataDir, dirA, reviewcheck.ProjectConfig{FormatCommand: "fmt-a"}); err != nil {
		t.Fatal(err)
	}
	if err := reviewcheck.SaveProjectConfig(dataDir, dirB, reviewcheck.ProjectConfig{FormatCommand: "fmt-b"}); err != nil {
		t.Fatal(err)
	}

	projects := []Project{
		{ID: "proj-a", Name: "ProjectA", Path: dirA},
		{ID: "proj-b", Name: "ProjectB", Path: dirB},
	}
	st := newProjectPageTestState(t, dataDir, projects, "proj-b")
	tt := ui.NewTester(func() { renderPageProject(st) }, 1000, 1600)
	tt.Frame()

	if !hasText(tt, "ProjectB") {
		t.Fatalf("默认应选中当前会话所属项目 ProjectB，实际文本：%v", tt.Texts())
	}
	if got := st.currentProjectDir(); got != dirB {
		t.Fatalf("currentProjectDir() = %q，期望 %q", got, dirB)
	}
	if st.formatCommand != "fmt-b" {
		t.Fatalf("默认应加载 ProjectB 的格式化命令 fmt-b，实际 %q", st.formatCommand)
	}
}

func TestSettingsProjectPage_SwitchFlushesDraftAndLoadsTarget(t *testing.T) {
	testenv.TempHome(t)
	dataDir := settingsTestDir(t)
	dirA := t.TempDir()
	dirB := t.TempDir()
	if err := reviewcheck.SaveProjectConfig(dataDir, dirA, reviewcheck.ProjectConfig{
		FormatCommand: "old-fmt-a",
	}); err != nil {
		t.Fatal(err)
	}
	if err := reviewcheck.SaveProjectConfig(dataDir, dirB, reviewcheck.ProjectConfig{
		FormatCommand:    "fmt-b",
		Command:          "vet-b",
		LeadCheckCommand: "check-b",
	}); err != nil {
		t.Fatal(err)
	}

	projects := []Project{
		{ID: "proj-a", Name: "ProjectA", Path: dirA},
		{ID: "proj-b", Name: "ProjectB", Path: dirB},
	}
	st := newProjectPageTestState(t, dataDir, projects, "proj-a")
	st.cfg.Orchestration.ReviewMode = config.ReviewModeAI
	tt := ui.NewTester(func() { renderPageProject(st) }, 1000, 1600)
	tt.Frame()

	if err := tt.Click("编辑合并前格式化"); err != nil {
		t.Fatalf("聚焦合并前格式化输入框失败: %v", err)
	}
	tt.Command("selectAll")
	tt.Type("gofmt -w ./...")
	waitFor(t, tt, func() bool { return st.formatCommand == "gofmt -w ./..." && st.formatDirty })

	// 在防抖窗口内直接切到 ProjectB，旧项目草稿必须立即写盘且 B 显示 B 的值。
	if err := tt.Click("切换项目"); err != nil {
		t.Fatalf("打开项目选择器失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("ProjectB"); err != nil {
		t.Fatalf("切换到 ProjectB 失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return st.currentProjectDir() == dirB && st.formatCommand == "fmt-b"
	})

	cfgA, err := reviewcheck.LoadProjectConfig(dataDir, dirA)
	if err != nil {
		t.Fatalf("读取 ProjectA 配置失败: %v", err)
	}
	if cfgA.FormatCommand != "gofmt -w ./..." {
		t.Fatalf("切换后 ProjectA 草稿未写入磁盘: %q", cfgA.FormatCommand)
	}
	if st.reviewCheckCommand != "vet-b" || st.leadCheckCommand != "check-b" {
		t.Fatalf("切换到 ProjectB 后命令值未同步加载: review=%q lead=%q", st.reviewCheckCommand, st.leadCheckCommand)
	}
}

func TestSettingsProjectPage_NonAIModeDisablesReviewCheckAndJumpsToSwarm(t *testing.T) {
	testenv.TempHome(t)
	dataDir := settingsTestDir(t)
	dirA := t.TempDir()
	projects := []Project{{ID: "proj-a", Name: "ProjectA", Path: dirA}}

	for _, mode := range []string{config.ReviewModeOff, config.ReviewModeHuman} {
		t.Run(mode, func(t *testing.T) {
			st := newProjectPageTestState(t, dataDir, projects, "proj-a")
			st.cfg.Orchestration.ReviewMode = mode
			tt := ui.NewTester(func() { renderSettingsDetail(st) }, 1000, 1600)
			tt.Frame()

			if !hasText(tt, "未开启 AI 审查") || !hasText(tt, "前往开启") {
				t.Fatalf("%s 档应显示「未开启 AI 审查」标签与「前往开启」按钮: %v", mode, tt.Texts())
			}

			// 审查检查命令输入框处于禁用态，尝试点击并输入不应改动状态。
			_ = tt.Click("编辑审查检查命令")
			tt.Type("should-not-write")
			tt.Frame()
			if st.reviewCheckCommand != "" {
				t.Fatalf("非 AI 审查档下输入框应禁用，实际写入了 %q", st.reviewCheckCommand)
			}

			if err := tt.Click("前往开启"); err != nil {
				t.Fatalf("点击「前往开启」失败: %v", err)
			}
			tt.Frame()
			if st.currentPage != "swarm" {
				t.Fatalf("点击后当前页应变为 swarm，实际 %q", st.currentPage)
			}
		})
	}
}

func TestSettingsProjectPage_EmptyState(t *testing.T) {
	testenv.TempHome(t)
	st := newProjectPageTestState(t, settingsTestDir(t), nil, "")
	tt := ui.NewTester(func() { renderPageProject(st) }, 1000, 1600)
	tt.Frame()

	if !hasText(tt, "还没有项目") {
		t.Fatalf("无项目时应显示「还没有项目」，实际文本：%v", tt.Texts())
	}
	for _, hidden := range []string{"子代理完成时检查", "记忆空间", "合并前格式化", "项目脚本", "项目技能", "项目 MCP 服务"} {
		if hasText(tt, hidden) {
			t.Fatalf("无项目空态不应显示 %q", hidden)
		}
	}
}

func TestSettingsProjectPage_SwarmPageNoLongerRendersProjectCommands(t *testing.T) {
	testenv.TempHome(t)
	dataDir := settingsTestDir(t)
	for _, mode := range []string{config.ReviewModeAI, config.ReviewModeOff} {
		st := newSwarmReviewSettingsWithProject(t, dataDir, t.TempDir())
		st.cfg.Orchestration.ReviewMode = mode
		st.currentPage = "swarm"
		tt := newSwarmPageTester(st)
		for _, removed := range []string{
			"合并后检查",
			"合并前格式化",
			"合并后检查（本项目）",
			"合并前格式化（本项目）",
			"检查命令（本项目）",
			"审查检查命令",
		} {
			if hasText(tt, removed) {
				t.Fatalf("编排页（%s）不应再出现 %q: %v", mode, removed, tt.Texts())
			}
		}
	}
}

func TestSettingsProjectPage_SwitchAnimationSettles(t *testing.T) {
	testenv.TempHome(t)
	setAppReduceMotion(t, false)
	origSkills, origMCP := scanSkills, scanMCP
	t.Cleanup(func() { scanSkills, scanMCP = origSkills, origMCP })
	scanSkills = func(agentconf.Options) ([]agentconf.Skill, error) { return nil, nil }
	scanMCP = func(agentconf.Options) ([]agentconf.MCPServer, error) { return nil, nil }

	dataDir := settingsTestDir(t)
	dirA := t.TempDir()
	dirB := t.TempDir()
	projects := []Project{
		{ID: "proj-a", Name: "ProjectA", Path: dirA},
		{ID: "proj-b", Name: "ProjectB", Path: dirB},
	}
	st := newProjectPageTestState(t, dataDir, projects, "proj-a")
	tt := ui.NewTester(func() { renderPageProject(st) }, 1000, 1600)
	tt.Frame()
	waitFor(t, tt, func() bool {
		ps := getNowledgeSpacePageState(st)
		st.mu.Lock()
		confReady := st.agentConfLoaded && !st.agentConfLoading && st.agentConfProjectDir == dirA
		st.mu.Unlock()
		return ps.loaded && confReady
	})

	if err := tt.Click("切换项目"); err != nil {
		t.Fatalf("打开项目选择器失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("ProjectB"); err != nil {
		t.Fatalf("切换到 ProjectB 失败: %v", err)
	}
	tt.Frame()
	if !tt.FrameRequested() {
		t.Fatal("标准动效下切换项目后应播放入场过渡")
	}

	// 等后台 agentConf 重扫完成后再推进时钟到切换动画结束，确保加载指示器不会残留重绘。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st.mu.Lock()
		done := !st.agentConfLoading && st.agentConfProjectDir == dirB
		st.mu.Unlock()
		if done {
			break
		}
		time.Sleep(time.Millisecond)
	}

	tt.Advance(DurBase + 50*time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("切换动画推进时钟到结束后不应继续请求下一帧")
	}
}

func writeTestProjectSkill(t *testing.T, projectDir, name string) agentconf.Skill {
	t.Helper()
	dir := filepath.Join(projectDir, ".claude", "skills", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	skillPath := filepath.Join(dir, "SKILL.md")
	content := "---\nname: " + name + "\ndescription: test skill " + name + "\n---\n"
	if err := os.WriteFile(skillPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return agentconf.Skill{Agent: "claude", Scope: "project", Name: name, Path: skillPath}
}

func writeTestGlobalSkill(t *testing.T, home, name string) {
	t.Helper()
	dir := filepath.Join(home, ".claude", "skills", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "---\nname: " + name + "\ndescription: global skill " + name + "\n---\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsProjectPage_ScopeSeparationAndMCPDetail(t *testing.T) {
	setAppReduceMotion(t, true)
	home := testenv.TempHome(t)
	dataDir := settingsTestDir(t)
	dirA := t.TempDir()
	writeTestProjectSkill(t, dirA, "proj-only-skill")
	writeTestGlobalSkill(t, home, "global-only-skill")

	memSecrets := config.NewMemorySecretStore()
	agentconf.SetSecretStore(memSecrets)
	t.Cleanup(func() { agentconf.SetSecretStore(config.NewMemorySecretStore()) })

	if err := agentconf.SaveMCPServer(agentconf.Options{Home: home, ProjectDir: dirA, DataDir: dataDir}, agentconf.MCPServer{
		Agent: "custom", Scope: "project", Name: "proj-mcp-srv", Transport: "stdio", Command: "echo",
	}); err != nil {
		t.Fatal(err)
	}
	if err := agentconf.SaveMCPServer(agentconf.Options{Home: home, DataDir: dataDir}, agentconf.MCPServer{
		Agent: "custom", Scope: "global", Name: "global-mcp-srv", Transport: "stdio", Command: "echo",
	}); err != nil {
		t.Fatal(err)
	}

	projects := []Project{{ID: "proj-a", Name: "ProjectA", Path: dirA}}
	st := newProjectPageTestState(t, dataDir, projects, "proj-a")
	tt := ui.NewTester(func() { renderSettingsWindow(st) }, 1100, 2000)
	waitFor(t, tt, func() bool {
		return hasText(tt, "proj-only-skill") && hasText(tt, "proj-mcp-srv")
	})

	if hasText(tt, "global-only-skill") || hasText(tt, "global-mcp-srv") {
		t.Fatalf("项目页不应显示全局技能或全局 MCP：%v", tt.Texts())
	}
	if hasText(tt, "+ 添加服务") || hasText(tt, "添加服务") {
		t.Fatalf("项目页 MCP 分组不应显示添加服务按钮：%v", tt.Texts())
	}

	// 点行在项目页打开 MCP 详情弹窗，应保留「项目」作用域徽标并支持编辑保存。
	if err := tt.Click("打开 MCP 服务 custom:project:proj-mcp-srv"); err != nil {
		t.Fatalf("打开项目 MCP 详情失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, "启用") && hasText(tt, "项目") && hasText(tt, "删除服务")
	})
	if err := tt.Click("编辑"); err != nil {
		t.Fatalf("点击编辑失败: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "编辑执行命令") })
	if err := tt.Click("编辑执行命令"); err != nil {
		t.Fatal(err)
	}
	tt.Command("selectAll")
	tt.Type("cat")
	// 详情弹窗高度受限且编辑表单默认展开带动画，滚动弹窗内容直到「保存」按钮进入可视区域。
	clickedSave := false
	for range 40 {
		sheet, ok := tt.Find("设置面板 MCP 服务")
		if !ok {
			t.Fatalf("找不到 MCP 详情面板: %v", tt.Texts())
		}
		if r, found := tt.Find("保存"); found && r.W > 0 && r.H > 0 {
			y := r.Y + r.H/2
			if y >= sheet.Y+50 && y <= sheet.Y+sheet.H-20 {
				if err := tt.Click("保存"); err != nil {
					t.Fatal(err)
				}
				clickedSave = true
				break
			}
		}
		tt.Scroll(ui.Point{X: sheet.X + sheet.W/2, Y: sheet.Y + sheet.H/2}, 0, 160)
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}
	if !clickedSave {
		t.Fatalf("MCP 详情面板中「保存」按钮始终不可见: %v", tt.Texts())
	}
	waitFor(t, tt, func() bool {
		servers, err := agentconf.ScanMCP(agentconf.Options{Home: home, ProjectDir: dirA, DataDir: dataDir})
		if err != nil {
			return false
		}
		for _, srv := range servers {
			if srv.Name == "proj-mcp-srv" && srv.Scope == "project" && srv.Command == "cat" {
				return true
			}
		}
		return false
	})
	if err := tt.Click("关闭MCP 服务"); err != nil {
		t.Fatalf("关闭 MCP 详情失败: %v", err)
	}

	// 切到扩展页：默认「全部范围」能看到项目技能和项目 MCP；选「仅全局」后看不到项目技能和项目 MCP。
	st.selectSettingsPage("extensions")
	waitFor(t, tt, func() bool {
		return hasText(tt, "global-only-skill") && hasText(tt, "proj-only-skill")
	})
	if err := tt.Click("按范围筛选"); err != nil {
		t.Fatalf("打开技能范围筛选下拉框失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("仅全局"); err != nil {
		t.Fatalf("技能页签选择仅全局失败: %v", err)
	}
	tt.Frame()
	if !hasText(tt, "global-only-skill") {
		t.Fatalf("技能页签选仅全局后缺少全局技能：%v", tt.Texts())
	}
	if hasText(tt, "proj-only-skill") {
		t.Fatalf("技能页签选仅全局后不应显示项目技能：%v", tt.Texts())
	}
	if err := tt.Click("按范围筛选"); err != nil {
		t.Fatalf("打开技能范围筛选下拉框失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("全部范围"); err != nil {
		t.Fatalf("切回全部范围失败: %v", err)
	}
	tt.Frame()

	if err := tt.Click("MCP 服务"); err != nil {
		t.Fatalf("切换 MCP 页签失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, "global-mcp-srv") && hasText(tt, "proj-mcp-srv")
	})
	if err := tt.Click("按范围筛选"); err != nil {
		t.Fatalf("打开 MCP 范围筛选下拉框失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("仅全局"); err != nil {
		t.Fatalf("MCP 页签选择仅全局失败: %v", err)
	}
	tt.Frame()
	if !hasText(tt, "global-mcp-srv") {
		t.Fatalf("MCP 页签选仅全局后缺少全局 MCP：%v", tt.Texts())
	}
	if hasText(tt, "proj-mcp-srv") {
		t.Fatalf("MCP 页签选仅全局后不应显示项目 MCP：%v", tt.Texts())
	}
}

func TestSettingsProjectPage_EmptySkillsAndMCP(t *testing.T) {
	testenv.TempHome(t)
	dataDir := settingsTestDir(t)
	projects := []Project{{ID: "proj-empty", Name: "EmptyProj", Path: t.TempDir()}}
	st := newProjectPageTestState(t, dataDir, projects, "proj-empty")
	tt := ui.NewTester(func() { renderPageProject(st) }, 1000, 1600)
	waitFor(t, tt, func() bool {
		return hasText(tt, "此项目暂无项目技能") && hasText(tt, "暂无项目级 MCP 服务")
	})
}

func TestSettingsProjectPage_SwitchProjectAndToggleSkillWritesSelected(t *testing.T) {
	testenv.TempHome(t)
	dataDir := settingsTestDir(t)
	dirA := t.TempDir()
	dirB := t.TempDir()
	skillA := writeTestProjectSkill(t, dirA, "skill-alpha")
	skillB := writeTestProjectSkill(t, dirB, "skill-beta")

	projects := []Project{
		{ID: "proj-a", Name: "ProjectA", Path: dirA},
		{ID: "proj-b", Name: "ProjectB", Path: dirB},
	}
	st := newProjectPageTestState(t, dataDir, projects, "proj-a")
	tt := ui.NewTester(func() { renderPageProject(st) }, 1000, 1600)
	waitFor(t, tt, func() bool {
		return hasText(tt, "skill-alpha")
	})

	if err := tt.Click("切换项目"); err != nil {
		t.Fatalf("打开项目选择器失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("ProjectB"); err != nil {
		t.Fatalf("切换到 ProjectB 失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return st.currentProjectDir() == dirB && hasText(tt, "skill-beta") && !hasText(tt, "skill-alpha")
	})

	if err := tt.Click("切换skill-beta"); err != nil {
		t.Fatalf("切换 skill-beta 开关失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return !agentconf.IsSkillActive(agentconf.Options{DataDir: dataDir, ProjectDir: dirB}, skillB)
	})
	if !agentconf.IsSkillActive(agentconf.Options{DataDir: dataDir, ProjectDir: dirA}, skillA) {
		t.Fatal("ProjectA 的技能不应受 ProjectB 开关影响")
	}
}

func TestSettingsProjectPage_ScriptsSectionAndSheet(t *testing.T) {
	setAppReduceMotion(t, true)
	t.Cleanup(func() { modalDragReset(modalDragScriptsSheet) })
	t.Cleanup(resetSettingsWindowForTest)
	countSaveButtons := func(tt *ui.Tester) int {
		count := 0
		for _, info := range tt.AccessAll() {
			if info.Role == ui.RoleButton && info.Name == "保存脚本" {
				count++
			}
		}
		return count
	}

	t.Run("无会话时不显示项目脚本分组", func(t *testing.T) {
		testenv.TempHome(t)
		dataDir := settingsTestDir(t)
		projects := []Project{{ID: "proj-no-threads", Name: "NoThreads", Path: t.TempDir()}}
		st := newProjectPageTestState(t, dataDir, projects, "")
		tt := ui.NewTester(func() { renderSettingsWindow(st) }, 1000, 1600)
		tt.Frame()
		if hasText(tt, "项目脚本") || hasText(tt, "编辑脚本…") {
			t.Fatalf("无会话项目不应显示项目脚本分组：%v", tt.Texts())
		}
	})

	t.Run("有会话时显示并在设置窗口打开脚本弹窗", func(t *testing.T) {
		testenv.TempHome(t)
		dataDir := settingsTestDir(t)
		fc := NewFakeClient()
		if err := fc.SetProjectScripts(context.Background(), "th-p1", []ProjectScript{
			{ID: "sc-1", Name: "lint", Command: "go vet ./..."},
		}); err != nil {
			t.Fatal(err)
		}
		chat := newChatState(fc)
		t.Cleanup(chat.close)
		chat.projects = []Project{{ID: "proj-1", Name: "ProjWithThreads", Path: t.TempDir()}}
		chat.threadsByProj = map[string][]Thread{
			"proj-1": {{ID: "th-p1", ProjectID: "proj-1", UpdatedAt: time.Now()}},
		}
		st := NewSettingsState(dataDir, nil, chat)
		st.open = true
		st.currentPage = "project"

		tt := ui.NewTester(func() { renderSettingsWindow(st) }, 1000, 1600)
		waitFor(t, tt, func() bool {
			return hasText(tt, "项目脚本 (1)") && hasText(tt, "编辑脚本…") && hasText(tt, "lint") && hasText(tt, "go vet ./...")
		})
		if err := tt.Click("编辑脚本…"); err != nil {
			t.Fatalf("点击编辑脚本失败: %v", err)
		}
		waitFor(t, tt, func() bool {
			return hasText(tt, "添加脚本") && hasText(tt, "保存脚本")
		})
		if got := countSaveButtons(tt); got != 1 {
			t.Fatalf("脚本弹窗在设置窗口应只渲染一次，实际保存脚本按钮数量=%d", got)
		}
	})

	t.Run("有会话但无脚本时显示空状态并在保存后刷新预览", func(t *testing.T) {
		testenv.TempHome(t)
		dataDir := settingsTestDir(t)
		fc := NewFakeClient()
		chat := newChatState(fc)
		t.Cleanup(chat.close)
		chat.projects = []Project{{ID: "proj-empty-sc", Name: "EmptyScriptsProj", Path: t.TempDir()}}
		chat.threadsByProj = map[string][]Thread{
			"proj-empty-sc": {{ID: "th-empty-sc", ProjectID: "proj-empty-sc", UpdatedAt: time.Now()}},
		}
		st := NewSettingsState(dataDir, nil, chat)
		st.open = true
		st.currentPage = "project"

		tt := ui.NewTester(func() { renderSettingsWindow(st) }, 1000, 1600)
		waitFor(t, tt, func() bool {
			return hasText(tt, "暂无项目脚本") && hasText(tt, "添加脚本…")
		})
		if err := tt.Click("添加脚本…"); err != nil {
			t.Fatalf("点击添加脚本失败: %v", err)
		}
		waitFor(t, tt, func() bool {
			_, ok := tt.Find("添加脚本")
			return ok
		})
		if err := tt.Click("添加脚本"); err != nil {
			t.Fatalf("点击添加脚本失败: %v", err)
		}
		waitFor(t, tt, func() bool {
			_, ok := tt.Find("脚本命令")
			return ok
		})
		if err := tt.Click("脚本命令"); err != nil {
			t.Fatalf("点击脚本命令输入框失败: %v", err)
		}
		tt.Type("make test")
		tt.Frame()
		if err := tt.Click("保存脚本"); err != nil {
			t.Fatalf("点击保存脚本失败: %v", err)
		}
		waitFor(t, tt, func() bool {
			return hasText(tt, "项目脚本 (1)") && hasText(tt, "新建脚本") && hasText(tt, "make test")
		})
	})

	t.Run("内联设置模式下只渲染一次", func(t *testing.T) {
		testenv.TempHome(t)
		dataDir := settingsTestDir(t)
		fc := NewFakeClient()
		projDir := t.TempDir()
		fc.mu.Lock()
		fc.projects = []Project{{ID: "proj-inline", Name: "InlineProj", Path: projDir}}
		fc.threads = map[string][]Thread{
			"proj-inline": {{ID: "th-inline", ProjectID: "proj-inline", UpdatedAt: time.Now()}},
		}
		fc.mu.Unlock()
		if err := fc.SetProjectScripts(context.Background(), "th-inline", []ProjectScript{
			{ID: "sc-inline", Name: "lint", Command: "go vet ./..."},
		}); err != nil {
			t.Fatal(err)
		}
		tt := ui.NewTester(Root(fc, WithSettings(dataDir, nil), func(s *chatState) {
			s.mu.Lock()
			s.projects = []Project{{ID: "proj-inline", Name: "InlineProj", Path: projDir}}
			s.threadsByProj = map[string][]Thread{
				"proj-inline": {{ID: "th-inline", ProjectID: "proj-inline", UpdatedAt: time.Now()}},
			}
			s.selectedThreadID = "th-inline"
			s.mu.Unlock()
		}), 1100, 1800)

		waitFor(t, tt, func() bool { return hasText(tt, "设置") })
		if err := tt.Click("设置"); err != nil {
			t.Fatalf("点击设置失败: %v", err)
		}
		waitFor(t, tt, func() bool { return hasText(tt, "项目") })
		if err := tt.Click("项目"); err != nil {
			t.Fatalf("点击项目失败: %v", err)
		}
		waitFor(t, tt, func() bool { return hasText(tt, "编辑脚本…") })
		if err := tt.Click("编辑脚本…"); err != nil {
			t.Fatalf("点击编辑脚本失败: %v", err)
		}
		waitFor(t, tt, func() bool { return hasText(tt, "保存脚本") })
		if got := countSaveButtons(tt); got != 1 {
			t.Fatalf("内联设置模式下脚本弹窗应只渲染一次，实际保存脚本按钮数量=%d", got)
		}
	})
}

func TestSettingsProjectPageHeader(t *testing.T) {
	testenv.TempHome(t)
	setAppReduceMotion(t, false)
	origSkills, origMCP := scanSkills, scanMCP
	t.Cleanup(func() { scanSkills, scanMCP = origSkills, origMCP })
	scanSkills = func(agentconf.Options) ([]agentconf.Skill, error) { return nil, nil }
	scanMCP = func(agentconf.Options) ([]agentconf.MCPServer, error) { return nil, nil }

	dataDir := settingsTestDir(t)
	dirA := t.TempDir()
	dirB := t.TempDir()

	fc := NewFakeClient()
	fc.SetMemorySpaces([]MemorySpace{{ID: "default", Name: "Default"}})
	chat := newChatState(fc)
	t.Cleanup(chat.close)
	chat.projects = []Project{
		{ID: "proj-a", Name: "AlphaProj", Path: dirA},
		{ID: "proj-b", Name: "BetaProj", Path: dirB},
	}
	chat.selectedThreadID = "th-a"
	chat.threads = []Thread{
		{ID: "th-a", ProjectID: "proj-a", UpdatedAt: time.Now()},
		{ID: "th-b", ProjectID: "proj-b", UpdatedAt: time.Now()},
	}
	hs := getChatHeaderState(chat)
	chatHeaderMu.Lock()
	hs.git["th-a"] = GitState{WorkDir: dirA, Branch: "feat/header"}
	chatHeaderMu.Unlock()

	st := NewSettingsState(dataDir, nil, chat)
	st.open = true
	st.currentPage = "project"

	tt := ui.NewTester(func() { renderPageProject(st) }, 1000, 1600)
	waitFor(t, tt, func() bool {
		ps := getNowledgeSpacePageState(st)
		st.mu.Lock()
		confReady := st.agentConfLoaded && !st.agentConfLoading && st.agentConfProjectDir == dirA
		st.mu.Unlock()
		return ps.loaded && confReady
	})

	if !hasText(tt, "AlphaProj") || !hasText(tt, "feat/header") || !hasText(tt, dirA) {
		t.Fatalf("信息头应显示项目名、缓存分支和路径，实际文本：%v", tt.Texts())
	}

	// 点「切换项目」打开浮层，推进时钟到浮层动画结束并断言不再重绘。
	if err := tt.Click("切换项目"); err != nil {
		t.Fatalf("点击切换项目失败: %v", err)
	}
	tt.Frame()
	if !hasText(tt, "BetaProj") || !hasText(tt, dirB) {
		t.Fatalf("浮层应列出所有项目，实际文本：%v", tt.Texts())
	}
	tt.Advance(DurBase + 50*time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("浮层升起动画结束后不应继续请求下一帧")
	}

	// 点击浮层中的 BetaProj 切换项目，等待异步扫描和过渡动画完成。
	if err := tt.Click("BetaProj"); err != nil {
		t.Fatalf("点击浮层项目 BetaProj 失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		st.mu.Lock()
		confReady := !st.agentConfLoading && st.agentConfProjectDir == dirB
		st.mu.Unlock()
		return st.currentProjectDir() == dirB && confReady
	})
	if !hasText(tt, "BetaProj") || !hasText(tt, dirB) {
		t.Fatalf("切换后信息头应显示 BetaProj 和路径，实际文本：%v", tt.Texts())
	}
	if hasText(tt, "feat/header") {
		t.Fatalf("无缓存分支的 BetaProj 不应显示旧分支：%v", tt.Texts())
	}

	tt.Advance(DurBase + 50*time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("切换项目与浮层收起动画结束后不应继续请求下一帧")
	}
}

func TestProjectPageDesignFidelity(t *testing.T) {
	setAppReduceMotion(t, true)
	testenv.TempHome(t)
	dataDir := settingsTestDir(t)
	dirA := t.TempDir()
	dirB := t.TempDir()

	writeTestProjectSkill(t, dirA, "fidelity-skill")
	memSecrets := config.NewMemorySecretStore()
	agentconf.SetSecretStore(memSecrets)
	t.Cleanup(func() { agentconf.SetSecretStore(config.NewMemorySecretStore()) })
	if err := agentconf.SaveMCPServer(agentconf.Options{DataDir: dataDir, ProjectDir: dirA}, agentconf.MCPServer{
		Agent: "custom", Scope: "project", Name: "fidelity-mcp", Transport: "stdio", Command: "echo",
	}); err != nil {
		t.Fatal(err)
	}

	fc := NewFakeClient()
	fc.SetMemorySpaces([]MemorySpace{{ID: "default", Name: "Default"}})
	if err := fc.SetProjectScripts(context.Background(), "th-a", []ProjectScript{
		{ID: "s1", Name: "check", Command: "go vet ./..."},
		{ID: "s2", Name: "test", Command: "go test ./...", RunOnWorktreeCreate: true},
	}); err != nil {
		t.Fatal(err)
	}

	chat := newChatState(fc)
	t.Cleanup(chat.close)
	chat.projects = []Project{
		{ID: "proj-a", Name: "AlphaProj", Path: dirA},
		{ID: "proj-b", Name: "BetaProj", Path: dirB},
	}
	chat.selectedThreadID = "th-a"
	chat.threadsByProj = map[string][]Thread{
		"proj-a": {{ID: "th-a", ProjectID: "proj-a", UpdatedAt: time.Now()}},
		"proj-b": {{ID: "th-b", ProjectID: "proj-b", UpdatedAt: time.Now()}},
	}
	chat.threads = []Thread{
		{ID: "th-a", ProjectID: "proj-a", UpdatedAt: time.Now()},
		{ID: "th-b", ProjectID: "proj-b", UpdatedAt: time.Now()},
	}

	st := NewSettingsState(dataDir, nil, chat)
	st.cfg.Orchestration.ReviewMode = config.ReviewModeOff
	st.open = true
	st.currentPage = "project"

	tt := ui.NewTester(func() { renderPageProject(st) }, 1000, 2000)
	waitFor(t, tt, func() bool {
		return hasText(tt, "项目脚本 (2)") && hasText(tt, "项目技能 (1)") && hasText(tt, "项目 MCP 服务 (1)")
	})

	for _, want := range []string{"切换项目", "当前会话", "未开启 AI 审查", "前往开启", "编辑脚本…", "worktree 时运行"} {
		if !hasText(tt, want) {
			t.Fatalf("项目页缺少 %q: %v", want, tt.Texts())
		}
	}

	if err := tt.Click("切换项目"); err != nil {
		t.Fatalf("打开项目选择器失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("BetaProj"); err != nil {
		t.Fatalf("切换到 BetaProj 失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return st.currentProjectDir() == dirB && hasText(tt, "暂无项目脚本")
	})
	if hasText(tt, "当前会话") {
		t.Fatalf("非当前会话项目不应显示「当前会话」: %v", tt.Texts())
	}
	if !hasText(tt, "项目脚本") || hasText(tt, "项目脚本 (0)") {
		t.Fatalf("空脚本分组标题不应显示 (0): %v", tt.Texts())
	}
}
