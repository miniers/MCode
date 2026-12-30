package mcodeui

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// openMemoryPanel 用测试替身打开记忆面板：先写入测试数据，再切换面板并等待渲染。
func openMemoryPanel(t *testing.T, fake *FakeClient, s *chatState, view func(), proposals ...MemoryProposal) (*ui.Tester, string) {
	t.Helper()
	tt := ui.NewTester(view, 1000, 700)
	// 面板按「当前选中会话所属项目」的路径过滤提议。项目与会话是异步加载的，
	// 必须等路径就绪再写入测试数据，否则替身会把提议挂在空路径下，面板按真实路径查不到。
	waitFor(t, tt, func() bool { return s.getSelectedProjectPath() != "" })
	path := s.getSelectedProjectPath()
	for _, p := range proposals {
		if p.ProjectPath == "" {
			p.ProjectPath = path
		}
		fake.SetMemoryProposal(p)
	}
	s.toggleMemoryPanel()
	return tt, path
}

// 待审列表：标题、内容摘要、类型、重要度、来源与线程都要渲染出来。
func TestMemoryPanelRendersPendingProposal(t *testing.T) {
	fake := NewFakeClient()
	s, view := buildRoot(fake)
	t.Cleanup(s.close)

	tt, _ := openMemoryPanel(t, fake, s, view, MemoryProposal{
		ID:         "mp-1",
		ThreadID:   "t9",
		Title:      "项目统一使用 WAL 模式",
		Content:    "所有 SQLite 连接都开启 WAL 与 busy_timeout。",
		UnitType:   "fact",
		Importance: 0.8,
		Source:     "agent",
		Status:     "pending",
	})

	waitFor(t, tt, func() bool {
		return hasText(tt, "项目统一使用 WAL 模式") &&
			hasText(tt, "所有 SQLite 连接都开启 WAL 与 busy_timeout。") &&
			hasText(tt, "事实") &&
			hasText(tt, "重要度 0.8") &&
			hasText(tt, "来自 Agent") &&
			hasText(tt, "线程 t9")
	})
}

// 点「接受并写入」调用 AcceptMemoryProposal，成功后从待审列表移除。
func TestMemoryPanelAcceptProposal(t *testing.T) {
	fake := NewFakeClient()
	s, view := buildRoot(fake)
	t.Cleanup(s.close)

	tt, _ := openMemoryPanel(t, fake, s, view, MemoryProposal{
		ID:       "mp-accept",
		Title:    "接口一律走 Client",
		Content:  "UI 层不得直接访问 store。",
		UnitType: "preference",
		Source:   "agent",
		Status:   "pending",
	})

	waitFor(t, tt, func() bool { return hasText(tt, "接口一律走 Client") })
	if err := tt.Click("接受并写入"); err != nil {
		t.Fatalf("click 接受并写入 failed: %v", err)
	}

	waitFor(t, tt, func() bool {
		calls := fake.MemoryAcceptCalls()
		return len(calls) == 1 && calls[0] == "mp-accept" && hasText(tt, "暂无待审记忆")
	})
}

// 点「拒绝」调用 RejectMemoryProposal，成功后从待审列表移除。
func TestMemoryPanelRejectProposal(t *testing.T) {
	fake := NewFakeClient()
	s, view := buildRoot(fake)
	t.Cleanup(s.close)

	tt, _ := openMemoryPanel(t, fake, s, view, MemoryProposal{
		ID:       "mp-reject",
		Title:    "临时调试开关",
		Content:  "debug=true 仅用于本地。",
		UnitType: "fact",
		Source:   "agent",
		Status:   "pending",
	})

	waitFor(t, tt, func() bool { return hasText(tt, "临时调试开关") })
	if err := tt.Click("拒绝"); err != nil {
		t.Fatalf("click 拒绝 failed: %v", err)
	}

	waitFor(t, tt, func() bool {
		calls := fake.MemoryRejectCalls()
		return len(calls) == 1 && calls[0] == "mp-reject" && hasText(tt, "暂无待审记忆")
	})
}

// 写入远端失败时卡片上要显示红色错误条，提议仍留在待审列表里。
func TestMemoryPanelShowsProposalError(t *testing.T) {
	fake := NewFakeClient()
	s, view := buildRoot(fake)
	t.Cleanup(s.close)

	tt, _ := openMemoryPanel(t, fake, s, view, MemoryProposal{
		ID:       "mp-error",
		Title:    "需要远端写入的记忆",
		Content:  "写入会失败。",
		UnitType: "fact",
		Source:   "agent",
		Status:   "pending",
	})
	fake.SetMemoryErrors(nil, errors.New("未配置 Nowledge Mem"))

	waitFor(t, tt, func() bool { return hasText(tt, "需要远端写入的记忆") })
	if err := tt.Click("接受并写入"); err != nil {
		t.Fatalf("click 接受并写入 failed: %v", err)
	}

	waitFor(t, tt, func() bool {
		return hasText(tt, "未配置 Nowledge Mem") && hasText(tt, "需要远端写入的记忆")
	})
}

// 写入空间二选一：两个选项同时可见，点「全局」后提议 scope 切换为 global。
func TestMemoryPanelProposalScopeOptions(t *testing.T) {
	fake := NewFakeClient()
	s, view := buildRoot(fake)
	t.Cleanup(s.close)

	tt, _ := openMemoryPanel(t, fake, s, view, MemoryProposal{
		ID:       "mp-scope",
		Title:    "部署流程",
		Content:  "先跑测试再发版。",
		UnitType: "procedure",
		Source:   "agent",
		Status:   "pending",
	})

	waitFor(t, tt, func() bool {
		return hasText(tt, "当前项目") && hasText(tt, "全局")
	})
	if err := tt.Click("全局"); err != nil {
		t.Fatalf("click 全局 failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		st := getMemoryPanelState(s)
		if st == nil {
			return false
		}
		memoryPanelMu.Lock()
		defer memoryPanelMu.Unlock()
		for _, p := range st.proposals {
			if p.ID == "mp-scope" {
				return p.Scope == memoryScopeGlobal
			}
		}
		return false
	})
}

// 点「查看 / 编辑」进入详情编辑区：字数提示、固定类型选项，选中类型写入草稿。
func TestMemoryPanelProposalEditToggle(t *testing.T) {
	fake := NewFakeClient()
	s, view := buildRoot(fake)
	t.Cleanup(s.close)

	tt, _ := openMemoryPanel(t, fake, s, view, MemoryProposal{
		ID:       "mp-edit",
		Title:    "编辑入口可发现",
		Content:  strings.Repeat("字", 601),
		UnitType: "fact",
		Source:   "agent",
		Status:   "pending",
	})

	waitFor(t, tt, func() bool { return hasText(tt, "编辑入口可发现") })
	if err := tt.Click("查看 / 编辑"); err != nil {
		t.Fatalf("click 查看 / 编辑 failed: %v", err)
	}
	tt.Advance(motionUnfold + time.Second)
	waitFor(t, tt, func() bool {
		return hasText(tt, "保存修改") &&
			hasText(tt, "601 字") &&
			hasText(tt, "建议精简到 600 字以内：检索摘要只取前 400 字")
	})
	for _, label := range []string{"事实", "偏好", "决策", "计划", "流程", "经验", "背景", "事件"} {
		if !hasText(tt, label) {
			t.Fatalf("编辑区缺少类型选项 %q", label)
		}
	}

	// 展开后的编辑区高于可视区，先滚动到底部再点类型选项。
	tt.Scroll(ui.Point{X: 176, Y: 300}, 0, 600)
	if err := tt.Click("决策"); err != nil {
		t.Fatalf("click 决策 failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		st := getMemoryPanelState(s)
		if st == nil {
			return false
		}
		memoryPanelMu.Lock()
		defer memoryPanelMu.Unlock()
		return st.editUnitType == "decision"
	})
}

// 搜索页：输入关键字后点「搜索」调用 SearchMemories 并渲染结果。
func TestMemoryPanelSearch(t *testing.T) {
	fake := NewFakeClient()
	s, view := buildRoot(fake)
	t.Cleanup(s.close)

	tt, path := openMemoryPanel(t, fake, s, view)
	fake.SetMemorySearchResults([]MemoryItem{{
		ID:         "mem-1",
		Title:      "部署流程约定",
		Content:    "发版前先跑 make test。",
		UnitType:   "insight",
		Importance: 0.6,
	}})
	s.switchMemoryTab(memoryTabSearch)
	waitFor(t, tt, func() bool { return hasText(tt, "当前项目还没有记忆") })

	if err := tt.Click("搜索记忆"); err != nil {
		t.Fatalf("focus 搜索记忆 input failed: %v", err)
	}
	tt.Type("部署")
	if calls := fake.MemorySearchCalls(); len(calls) != 0 {
		t.Fatalf("输入时不应搜索，实际调用 %v", calls)
	}
	if err := tt.Click("执行搜索"); err != nil {
		t.Fatalf("click 执行搜索 failed: %v", err)
	}

	waitFor(t, tt, func() bool {
		return hasText(tt, "部署流程约定") && hasText(tt, "洞见") && hasText(tt, "重要度 0.6")
	})
	calls := fake.MemorySearchCalls()
	if len(calls) != 1 || calls[0][0] != path || calls[0][1] != "部署" {
		t.Fatalf("SearchMemories calls = %v, want one call with %q/部署", calls, path)
	}
}

// Working Memory 页：切到该标签后加载正文，正文只读展示。
func TestMemoryPanelWorkingMemory(t *testing.T) {
	fake := NewFakeClient()
	s, view := buildRoot(fake)
	t.Cleanup(s.close)

	tt, _ := openMemoryPanel(t, fake, s, view)
	fake.SetWorkingMemory("## 今日要点\n\n- 完成记忆面板\n")
	s.switchMemoryTab(memoryTabWorking)

	waitFor(t, tt, func() bool {
		st := getMemoryPanelState(s)
		if st == nil {
			return false
		}
		memoryPanelMu.Lock()
		text := st.wmText
		memoryPanelMu.Unlock()
		return strings.Contains(text, "今日要点") && hasText(tt, "今日 Working Memory（只读）")
	})
}

// 展开提议时按标题检索相似记忆：结果渲染出「合并到这条」，点击后记录合并目标。
func TestMemoryPanelSimilarMemoriesTarget(t *testing.T) {
	fake := NewFakeClient()
	s, view := buildRoot(fake)
	t.Cleanup(s.close)

	tt, path := openMemoryPanel(t, fake, s, view, MemoryProposal{
		ID:       "mp-similar",
		Title:    "部署流程约定",
		Content:  "发版前先跑 make test。",
		UnitType: "procedure",
		Source:   "agent",
		Status:   "pending",
	})
	fake.SetMemorySearchResults([]MemoryItem{{
		ID:       "mem-a",
		Title:    "发布前跑全量测试",
		Content:  "所有发版都必须先跑 make test 再打标签。",
		UnitType: "procedure",
	}})

	waitFor(t, tt, func() bool { return hasText(tt, "查看 / 编辑") })
	if err := tt.Click("查看 / 编辑"); err != nil {
		t.Fatalf("click 查看 / 编辑 failed: %v", err)
	}
	tt.Advance(motionUnfold + time.Second)

	// 展开后异步按提议标题检索，回来后渲染相似记忆与「合并到这条」。
	waitFor(t, tt, func() bool {
		calls := fake.MemorySearchCalls()
		return len(calls) == 1 &&
			calls[0][0] == path &&
			calls[0][1] == "部署流程约定" &&
			hasText(tt, "相似的已有记忆") &&
			hasText(tt, "发布前跑全量测试") &&
			hasText(tt, "合并到这条")
	})

	// 相似记忆区块在编辑区下方，先滚到可见位置再点击。
	tt.Scroll(ui.Point{X: 176, Y: 300}, 0, 10000)
	if err := tt.Click("合并到这条"); err != nil {
		t.Fatalf("click 合并到这条 failed: %v", err)
	}

	waitFor(t, tt, func() bool {
		calls := fake.MemoryTargetCalls()
		return len(calls) == 1 && calls[0] == [2]string{"mp-similar", "mem-a"}
	})
}

// 点「AI 精简」调用 CondenseMemory，结果只回填编辑草稿，不自动保存。
func TestMemoryPanelCondenseDraft(t *testing.T) {
	fake := NewFakeClient()
	s, view := buildRoot(fake)
	t.Cleanup(s.close)

	tt, _ := openMemoryPanel(t, fake, s, view, MemoryProposal{
		ID:       "mp-condense",
		Title:    "很长的记忆标题",
		Content:  strings.Repeat("啰嗦的内容。", 80),
		UnitType: "fact",
		Source:   "agent",
		Status:   "pending",
	})

	waitFor(t, tt, func() bool { return hasText(tt, "查看 / 编辑") })
	if err := tt.Click("查看 / 编辑"); err != nil {
		t.Fatalf("click 查看 / 编辑 failed: %v", err)
	}
	tt.Advance(motionUnfold + time.Second)
	waitFor(t, tt, func() bool { return hasText(tt, "AI 精简") })

	fake.SetMemoryCondenseResult("精简后的标题", "发版前先跑 make test。", nil)
	if err := tt.Click("AI 精简"); err != nil {
		t.Fatalf("click AI 精简 failed: %v", err)
	}

	waitFor(t, tt, func() bool {
		st := getMemoryPanelState(s)
		if st == nil {
			return false
		}
		memoryPanelMu.Lock()
		defer memoryPanelMu.Unlock()
		return st.editTitle == "精简后的标题" && st.editContent == "发版前先跑 make test。"
	})

	calls := fake.MemoryCondenseCalls()
	if len(calls) != 1 {
		t.Fatalf("CondenseMemory calls = %v, want one call", calls)
	}
	// 未设合并目标时 mergeWith 应为空。
	if calls[0][3] != "" {
		t.Fatalf("mergeWith = %q, want empty", calls[0][3])
	}
	// 精简结果只进草稿，不自动保存：用户仍需点「保存修改」。
	fake.mu.Lock()
	updates := len(fake.memoryUpdateCalls)
	fake.mu.Unlock()
	if updates != 0 {
		t.Fatalf("AI 精简不应自动保存，UpdateMemoryProposal 调用了 %d 次", updates)
	}
}

// openMemorySearchResults 切到搜索页并检索一次，等到给定标题都渲染出来。
func openMemorySearchResults(t *testing.T, fake *FakeClient, s *chatState, tt *ui.Tester, items ...MemoryItem) {
	t.Helper()
	fake.SetMemorySearchResults(items)
	s.switchMemoryTab(memoryTabSearch)
	waitFor(t, tt, func() bool { return hasText(tt, "当前项目还没有记忆") })
	s.editMemorySearchQuery("部署")
	if err := tt.Click("执行搜索"); err != nil {
		t.Fatalf("click 执行搜索 failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		for _, item := range items {
			if !hasText(tt, item.Title) {
				return false
			}
		}
		return true
	})
}

// 点「取消」后回到单步的「忘掉」，且仍不发起请求。
func TestMemoryPanelForgetCancel(t *testing.T) {
	fake := NewFakeClient()
	s, view := buildRoot(fake)
	t.Cleanup(s.close)

	tt, _ := openMemoryPanel(t, fake, s, view)
	openMemorySearchResults(t, fake, s, tt, MemoryItem{
		ID:       "mem-forget-cancel",
		Title:    "部署流程约定",
		Content:  "发版前先跑 make test。",
		UnitType: "procedure",
	})

	if err := tt.Click("忘掉记忆：部署流程约定"); err != nil {
		t.Fatalf("click 忘掉记忆 failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "确认忘掉") })
	if err := tt.Click("取消忘掉记忆：部署流程约定"); err != nil {
		t.Fatalf("click 取消 failed: %v", err)
	}
	waitFor(t, tt, func() bool { return !hasText(tt, "确认忘掉") })
	if calls := fake.MemoryForgetCalls(); len(calls) != 0 {
		t.Fatalf("取消后不应调用 ForgetMemory，实际 %v", calls)
	}
}

// 第二次点击才调用 ForgetMemory：参数带上当前项目路径与记忆 ID，这一行从结果里消失。
func TestMemoryPanelForgetConfirmed(t *testing.T) {
	fake := NewFakeClient()
	// 模拟服务端支持真删除。
	fake.SetMemoryForgetResult(true, nil)
	s, view := buildRoot(fake)
	t.Cleanup(s.close)

	tt, path := openMemoryPanel(t, fake, s, view)
	openMemorySearchResults(t, fake, s, tt,
		MemoryItem{ID: "mem-del", Title: "要删掉的约定", Content: "旧约定。", UnitType: "fact"},
		MemoryItem{ID: "mem-keep", Title: "保留的约定", Content: "新约定。", UnitType: "fact"},
	)

	if err := tt.Click("忘掉记忆：要删掉的约定"); err != nil {
		t.Fatalf("click 忘掉记忆 failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "确认忘掉") })
	if err := tt.Click("忘掉记忆：要删掉的约定"); err != nil {
		t.Fatalf("click 确认忘掉 failed: %v", err)
	}

	waitFor(t, tt, func() bool {
		calls := fake.MemoryForgetCalls()
		return len(calls) == 1 && calls[0] == [2]string{path, "mem-del"} && hasText(tt, "已删除这条记忆") && !hasText(tt, "要删掉的约定")
	})
	if !hasText(tt, "保留的约定") {
		t.Fatalf("其它搜索结果不应被移除")
	}
}

// 服务端不支持删除时 deleted=false，提示已标记为废弃，这一行同样移除。
func TestMemoryPanelForgetFallsBackToDeprecated(t *testing.T) {
	fake := NewFakeClient()
	s, view := buildRoot(fake)
	t.Cleanup(s.close)

	tt, _ := openMemoryPanel(t, fake, s, view)
	openMemorySearchResults(t, fake, s, tt, MemoryItem{
		ID:       "mem-deprecate",
		Title:    "只能标记废弃的约定",
		Content:  "服务端不支持删除。",
		UnitType: "fact",
	})
	fake.SetMemoryForgetResult(false, nil)

	if err := tt.Click("忘掉记忆：只能标记废弃的约定"); err != nil {
		t.Fatalf("click 忘掉记忆 failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "确认忘掉") })
	if err := tt.Click("忘掉记忆：只能标记废弃的约定"); err != nil {
		t.Fatalf("click 确认忘掉 failed: %v", err)
	}

	waitFor(t, tt, func() bool {
		return hasText(tt, "已标记为已废弃") && !hasText(tt, "只能标记废弃的约定")
	})
}

// 点「导出」调用一次 ExportMemories，保存对话框取消时不留文件。
func TestMemoryPanelExportMemories(t *testing.T) {
	fake := NewFakeClient()
	s, view := buildRoot(fake)
	t.Cleanup(s.close)

	old := saveMemoryExportDialog
	// 保存对话框在后台 goroutine 里调用，用带缓冲 channel 传默认路径，避免数据竞争。
	saved := make(chan string, 1)
	saveMemoryExportDialog = func(p string) (string, error) {
		saved <- p
		return "", nil // 模拟用户取消
	}
	t.Cleanup(func() { saveMemoryExportDialog = old })

	tt, _ := openMemoryPanel(t, fake, s, view)
	fake.SetMemoryExport("# 记忆\n\n- 一条记忆\n", nil)
	openMemorySearchResults(t, fake, s, tt)

	if err := tt.Click("导出记忆"); err != nil {
		t.Fatalf("click 导出记忆 failed: %v", err)
	}
	waitFor(t, tt, func() bool { return len(fake.MemoryExportCalls()) == 1 })

	var defaultPath string
	select {
	case defaultPath = <-saved:
	case <-time.After(2 * time.Second):
		t.Fatalf("保存对话框未被调用")
	}
	if !strings.HasPrefix(filepath.Base(defaultPath), "mcode-memories-") || filepath.Ext(defaultPath) != ".md" {
		t.Fatalf("默认文件名 = %q, want mcode-memories-*.md", defaultPath)
	}
}

// memoryExportFileName 按 YYYYMMDD-HHMMSS 拼出默认文件名。
func TestMemoryExportFileName(t *testing.T) {
	got := memoryExportFileName(time.Date(2026, 11, 1, 9, 46, 50, 0, time.UTC))
	if got != "mcode-memories-20261101-094650.md" {
		t.Fatalf("memoryExportFileName = %q", got)
	}
}

func TestMemoryPanelBackendTabs(t *testing.T) {
	for _, backend := range []string{"nmem", "local"} {
		t.Run(backend, func(t *testing.T) {
			fake := NewFakeClient()
			fake.memoryBackend = backend
			s := newChatState(fake)
			t.Cleanup(s.close)
			st := getMemoryPanelState(s)
			st.tab = memoryTabWorking
			tt := ui.NewTester(func() {
				s.bindUIContext(ui.Current())
				viewSig := headerUint64Signal(&memoryPanelMu, &st.viewPub)
				renderMemoryTabs(s, func() memoryPanelSnapshot {
					viewSig.Get()
					return snapshotMemoryPanel(s)
				})
			}, 800, 200)
			if !hasText(tt, "待审") || !hasText(tt, "全部记忆") {
				t.Fatal("缺少待审或全部记忆标签")
			}
			if got := hasText(tt, "Working Memory"); got != (backend == "nmem") {
				t.Fatalf("Working Memory 标签显示状态错误: %v", got)
			}
			if backend == "local" && snapshotMemoryPanel(s).tab != memoryTabPending {
				t.Fatal("本地后端没有回退到待审标签")
			}
		})
	}
}

// 旧收件箱一次性迁入的提议用专门的来源文案，不能退回显示原始 source。
func TestMemorySourceLabelInboxMigration(t *testing.T) {
	for _, source := range []string{"inbox-migration", " inbox-migration "} {
		if got := memorySourceLabel(source); got != "旧收件箱迁移" {
			t.Fatalf("来源 %q 的标签错误：%q", source, got)
		}
	}
}

// 本地记忆后端下标题栏入口只显示「记忆」，不再带 Nowledge 后缀。
func TestMemoryHeaderEntryLabelLocalBackend(t *testing.T) {
	fake := NewFakeClient()
	fake.memoryBackend = "local"
	s, view := buildRoot(fake)
	t.Cleanup(s.close)

	tt := ui.NewTester(view, 1200, 700)
	waitChatReady(t, tt)
	if err := tt.Click("更多工具"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(DurBase + 50*time.Millisecond)
	waitFor(t, tt, func() bool {
		for _, text := range tt.Texts() {
			if text == memoryEntryLabelLocal() {
				return true
			}
		}
		return false
	})
	if hasText(tt, memoryEntryLabelDefault()) {
		t.Fatalf("本地后端不应显示 Nowledge 文案：%v", tt.Texts())
	}
}

// 记忆面板待审与搜索列表虚拟化：仅渲染视口及缓冲区域内的卡片，且编辑与两步忘掉交互正常。
func TestMemoryPanelVirtualListP1(t *testing.T) {
	t.Run("pending_virtualized", func(t *testing.T) {
		fake := NewFakeClient()
		s, view := buildRoot(fake)
		t.Cleanup(s.close)

		tt := ui.NewTester(view, 760, 480)
		waitFor(t, tt, func() bool { return s.getSelectedProjectPath() != "" })
		path := s.getSelectedProjectPath()

		const total = 125
		for i := 1; i <= total; i++ {
			fake.SetMemoryProposal(MemoryProposal{
				ID:          fmt.Sprintf("mp-virt-%03d", i),
				ProjectPath: path,
				ThreadID:    "t1",
				Title:       fmt.Sprintf("待审提议-%03d", i),
				Content:     fmt.Sprintf("待审内容-%03d", i),
				UnitType:    "fact",
				Importance:  0.7,
				Source:      "agent",
				Status:      "pending",
			})
		}

		s.toggleMemoryPanel()
		waitFor(t, tt, func() bool { return hasText(tt, "待审提议-001") })
		if hasText(tt, "待审提议-115") {
			t.Fatalf("远在视口外的第 115 条提议不应被渲染")
		}

		if err := tt.Click("待审提议-001"); err != nil {
			t.Fatalf("click 待审提议-001 failed: %v", err)
		}
		tt.Advance(motionUnfold + time.Second)
		waitFor(t, tt, func() bool { return hasText(tt, "保存修改") })

		if err := tt.Click("标题"); err != nil {
			t.Fatalf("focus 标题 failed: %v", err)
		}
		tt.Type("-已改")
		waitFor(t, tt, func() bool {
			st := getMemoryPanelState(s)
			if st == nil {
				return false
			}
			memoryPanelMu.Lock()
			defer memoryPanelMu.Unlock()
			return st.expanded == "mp-virt-001" && strings.Contains(st.editTitle, "已改")
		})
		if hasText(tt, "待审提议-115") {
			t.Fatalf("展开编辑可见提议后，远在视口外的第 115 条提议仍不应被渲染")
		}
	})

	t.Run("search_virtualized", func(t *testing.T) {
		fake := NewFakeClient()
		s, view := buildRoot(fake)
		t.Cleanup(s.close)

		tt := ui.NewTester(view, 760, 480)
		waitFor(t, tt, func() bool { return s.getSelectedProjectPath() != "" })

		const total = 125
		items := make([]MemoryItem, 0, total)
		for i := 1; i <= total; i++ {
			items = append(items, MemoryItem{
				ID:         fmt.Sprintf("mem-virt-%03d", i),
				Title:      fmt.Sprintf("搜索结果-%03d", i),
				Content:    fmt.Sprintf("搜索正文-%03d", i),
				UnitType:   "fact",
				Importance: 0.6,
			})
		}
		fake.SetMemorySearchResults(items)

		s.toggleMemoryPanel()
		s.switchMemoryTab(memoryTabSearch)
		waitFor(t, tt, func() bool { return hasText(tt, "当前项目还没有记忆") })
		s.editMemorySearchQuery("搜索")
		if err := tt.Click("执行搜索"); err != nil {
			t.Fatalf("click 执行搜索 failed: %v", err)
		}

		waitFor(t, tt, func() bool { return hasText(tt, "搜索结果-001") })
		if hasText(tt, "搜索结果-115") {
			t.Fatalf("远在视口外的第 115 条搜索结果不应被渲染")
		}

		if err := tt.Click("忘掉记忆：搜索结果-001"); err != nil {
			t.Fatalf("click 忘掉记忆 failed: %v", err)
		}
		waitFor(t, tt, func() bool { return hasText(tt, "确认忘掉") })
		if calls := fake.MemoryForgetCalls(); len(calls) != 0 {
			t.Fatalf("第一次点击不应调用 ForgetMemory，实际 %v", calls)
		}

		if err := tt.Click("忘掉记忆：搜索结果-001"); err != nil {
			t.Fatalf("click 确认忘掉 failed: %v", err)
		}
		waitFor(t, tt, func() bool {
			calls := fake.MemoryForgetCalls()
			return len(calls) == 1 && calls[0][1] == "mem-virt-001" && !hasText(tt, "搜索结果-001")
		})
		if !hasText(tt, "搜索结果-002") {
			t.Fatalf("其它可见搜索结果应保持渲染")
		}
		if hasText(tt, "搜索结果-115") {
			t.Fatalf("远在视口外的第 115 条搜索结果不应被渲染")
		}
	})
}

// 切到「全部记忆」免搜索自动列出当前项目全部记忆，搜索后显示搜索结果，清空回到全部列表，空项目显示空态。
func TestMemoryPanelListsProjectMemoriesWithoutQuery(t *testing.T) {
	fake := NewFakeClient()
	s, view := buildRoot(fake)
	t.Cleanup(s.close)

	olderTime := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	newerTime := time.Date(2026, 11, 25, 16, 40, 0, 0, time.UTC)
	fake.SetMemoryListResults([]MemoryItem{
		{
			ID:         "mem-old",
			Title:      "较早的项目约定",
			Content:    "提交前先运行全量校验。",
			UnitType:   "fact",
			Importance: 0.7,
			CreatedAt:  olderTime,
		},
		{
			ID:         "mem-new",
			Title:      "最新的设计规范",
			Content:    "弹窗外层必须使用 DialogBase。",
			UnitType:   "decision",
			Importance: 0.9,
			CreatedAt:  newerTime,
		},
	})
	fake.SetMemorySearchResults([]MemoryItem{
		{
			ID:         "mem-search-hit",
			Title:      "语义命中结果",
			Content:    "只出现在搜索结果中的记忆。",
			UnitType:   "insight",
			Importance: 0.8,
		},
	})

	tt, path := openMemoryPanel(t, fake, s, view)
	waitFor(t, tt, func() bool { return hasText(tt, "全部记忆") })
	if err := tt.Click("全部记忆"); err != nil {
		t.Fatalf("click 全部记忆 failed: %v", err)
	}

	waitFor(t, tt, func() bool {
		return hasText(tt, "最新的设计规范") && hasText(tt, "较早的项目约定")
	})
	listCalls := fake.MemoryListCalls()
	if len(listCalls) != 1 || listCalls[0] != path {
		t.Fatalf("ListMemories calls = %v, want [%q]", listCalls, path)
	}
	if searchCalls := fake.MemorySearchCalls(); len(searchCalls) != 0 {
		t.Fatalf("未搜索时不应调用 SearchMemories，实际 %v", searchCalls)
	}
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Index(texts, "最新的设计规范") > strings.Index(texts, "较早的项目约定") {
		t.Fatalf("全部记忆未按创建时间倒序排列：%v", tt.Texts())
	}

	if err := tt.Click("搜索记忆"); err != nil {
		t.Fatalf("focus 搜索记忆 input failed: %v", err)
	}
	tt.Type("语义")
	if err := tt.Click("执行搜索"); err != nil {
		t.Fatalf("click 执行搜索 failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, "语义命中结果") && !hasText(tt, "最新的设计规范")
	})

	if err := tt.Click("清空"); err != nil {
		t.Fatalf("click 清空 failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, "最新的设计规范") && hasText(tt, "较早的项目约定") && !hasText(tt, "语义命中结果")
	})
	if listCalls := fake.MemoryListCalls(); len(listCalls) < 2 {
		t.Fatalf("清空搜索框后应重载 ListMemories，实际调用 %v", listCalls)
	}

	// 项目没有记忆时显示空态。
	fake.SetMemoryListResults(nil)
	if err := tt.Click("刷新"); err != nil {
		t.Fatalf("click 刷新 failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "当前项目还没有记忆") })
}

type blockingMemoryClient struct {
	*FakeClient
	mu            sync.Mutex
	proposalsGate func()
	workingGate   func()
}

func (c *blockingMemoryClient) MemoryProposals(projectPath, status string) ([]MemoryProposal, error) {
	c.mu.Lock()
	gate := c.proposalsGate
	c.mu.Unlock()
	if gate != nil {
		gate()
	}
	return c.FakeClient.MemoryProposals(projectPath, status)
}

func (c *blockingMemoryClient) WorkingMemory(projectPath string) (string, error) {
	c.mu.Lock()
	gate := c.workingGate
	c.mu.Unlock()
	if gate != nil {
		gate()
	}
	return c.FakeClient.WorkingMemory(projectPath)
}

func TestMemoryPanel_RefreshButtonLoadingState(t *testing.T) {
	fake := NewFakeClient()
	client := &blockingMemoryClient{FakeClient: fake}
	s, view := buildRoot(client)
	t.Cleanup(s.close)

	tt := ui.NewTester(view, 1000, 700)
	waitFor(t, tt, func() bool { return s.getSelectedProjectPath() != "" })
	projPath := s.getSelectedProjectPath()
	fake.SetMemoryProposal(MemoryProposal{
		ID:          "mp-refresh",
		ProjectPath: projPath,
		Title:       "刷新测试提议",
		Content:     "内容",
		UnitType:    "fact",
		Status:      "pending",
	})
	fake.SetWorkingMemory("## Working Memory\n\n- 刷新验证\n")

	s.toggleMemoryPanel()
	waitFor(t, tt, func() bool { return hasText(tt, "刷新测试提议") && hasText(tt, "刷新") })

	// 1. 待审页顶栏刷新按钮进入加载禁用态，完成后恢复。
	pStarted := make(chan struct{})
	pRelease := make(chan struct{})
	var pStartOnce, pReleaseOnce sync.Once
	releaseProposals := func() { pReleaseOnce.Do(func() { close(pRelease) }) }
	t.Cleanup(releaseProposals)

	client.mu.Lock()
	client.proposalsGate = func() {
		pStartOnce.Do(func() { close(pStarted) })
		<-pRelease
	}
	client.mu.Unlock()

	if err := tt.Click("刷新"); err != nil {
		t.Fatalf("点击待审刷新失败: %v", err)
	}
	select {
	case <-pStarted:
	case <-time.After(time.Second):
		t.Fatal("MemoryProposals 刷新未发起")
	}
	waitFor(t, tt, func() bool {
		btn, ok := tt.AccessByRole(ui.RoleButton, "刷新")
		return ok && btn.Disabled
	})
	releaseProposals()
	client.mu.Lock()
	client.proposalsGate = nil
	client.mu.Unlock()
	waitFor(t, tt, func() bool {
		btn, ok := tt.AccessByRole(ui.RoleButton, "刷新")
		return ok && !btn.Disabled
	})

	// 2. Working Memory 页同时存在顶栏与正文两个刷新按钮，刷新中均呈禁用态。
	s.switchMemoryTab(memoryTabWorking)
	waitFor(t, tt, func() bool { return hasText(tt, "刷新验证") })

	wStarted := make(chan struct{})
	wRelease := make(chan struct{})
	var wStartOnce, wReleaseOnce sync.Once
	releaseWorking := func() { wReleaseOnce.Do(func() { close(wRelease) }) }
	t.Cleanup(releaseWorking)

	client.mu.Lock()
	client.workingGate = func() {
		wStartOnce.Do(func() { close(wStarted) })
		<-wRelease
	}
	client.mu.Unlock()

	var refreshButtons []ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == "刷新" {
			refreshButtons = append(refreshButtons, info)
		}
	}
	if len(refreshButtons) != 2 {
		t.Fatalf("Working Memory 页应有 2 个刷新按钮，实际 %d 个", len(refreshButtons))
	}
	target := refreshButtons[0]
	if refreshButtons[1].Bounds.Y > target.Bounds.Y {
		target = refreshButtons[1]
	}
	tt.ClickAt(ui.Point{X: target.Bounds.X + target.Bounds.W/2, Y: target.Bounds.Y + target.Bounds.H/2})
	select {
	case <-wStarted:
	case <-time.After(time.Second):
		t.Fatal("WorkingMemory 刷新未发起")
	}
	waitFor(t, tt, func() bool {
		disabledCount := 0
		for _, info := range tt.AccessAll() {
			if info.Role == ui.RoleButton && info.Name == "刷新" && info.Disabled {
				disabledCount++
			}
		}
		return disabledCount == 2
	})
	releaseWorking()
	client.mu.Lock()
	client.workingGate = nil
	client.mu.Unlock()
	waitFor(t, tt, func() bool {
		enabledCount := 0
		for _, info := range tt.AccessAll() {
			if info.Role == ui.RoleButton && info.Name == "刷新" && !info.Disabled {
				enabledCount++
			}
		}
		return enabledCount == 2
	})
}

// TestMemoryPanelSmartDefaultAndDualPaneActions 验证重构后的双栏记忆工作台核心交互：
// 0 待审智能落地记忆库、空间筛选、原地编辑、跨空间迁移、一键创建独立空间与直接保存记忆。
func TestMemoryPanelSmartDefaultAndDualPaneActions(t *testing.T) {
	fake := NewFakeClient()
	fake.SetMemorySpaceInfo(MemorySpaceInfo{
		Space:     "default",
		Candidate: "demo",
		IsDefault: true,
		CanCreate: true,
	}, nil)
	fake.SetMemoryListResults([]MemoryItem{
		{
			ID:         "mem-proj",
			Title:      "项目专用规范",
			Content:    "提交前运行 check.sh --changed。",
			UnitType:   "procedure",
			Importance: 0.8,
			Scope:      memoryScopeProject,
			Space:      "default",
			CreatedAt:  time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC),
		},
		{
			ID:         "mem-glob",
			Title:      "全局回复习惯",
			Content:    "默认使用简体中文。",
			UnitType:   "preference",
			Importance: 0.9,
			Scope:      memoryScopeGlobal,
			Space:      "global",
			CreatedAt:  time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC),
		},
	})
	s, view := buildRoot(fake)
	t.Cleanup(s.close)

	tt, _ := openMemoryPanel(t, fake, s, view)
	// 待审为 0 时智能切换至记忆库，展示双栏与未独立空间提示条。
	waitFor(t, tt, func() bool {
		return hasText(tt, "项目专用规范") &&
			hasText(tt, "全局回复习惯") &&
			hasText(tt, "创建空间 demo")
	})

	// 一键创建项目独立空间。
	if err := tt.Click("创建空间 demo"); err != nil {
		t.Fatalf("click 创建空间 demo failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		return len(fake.MemoryCreateSpaceCalls()) == 1 && hasText(tt, "demo · 共享 global")
	})

	// 一键将选中项目记忆迁移至全局空间。
	if err := tt.Click("移至全局"); err != nil {
		t.Fatalf("click 移至全局 failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		calls := fake.MemoryMoveCalls()
		return len(calls) == 1 && calls[0][1] == "mem-proj" && calls[0][2] == memoryScopeGlobal
	})

	// 进入原地编辑并保存。
	if err := tt.Click("编辑"); err != nil {
		t.Fatalf("click 编辑 failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "保存修改") })
	if err := tt.Click("保存修改"); err != nil {
		t.Fatalf("click 保存修改 failed: %v", err)
	}
	waitFor(t, tt, func() bool { return len(fake.MemoryEditCalls()) == 1 })

	// 直接新建并写入记忆库。
	if err := tt.Click("新建记忆"); err != nil {
		t.Fatalf("click 新建记忆 failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "保存记忆") })
	if err := tt.Click("标题"); err != nil {
		t.Fatalf("focus 标题 failed: %v", err)
	}
	tt.Type("直接写入的新记忆")
	if err := tt.Click("保存记忆"); err != nil {
		t.Fatalf("click 保存记忆 failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		return len(fake.MemoryDirectCalls()) == 1 && hasText(tt, "直接写入的新记忆")
	})

	assertReactiveClean(t, tt, "memory_panel")
}
