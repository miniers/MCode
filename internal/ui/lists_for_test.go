package mcodeui

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestPaletteFilterKeepsRowsMounted(t *testing.T) {
	s := newChatState(NewFakeClient())
	defer s.close()
	s.projects = []Project{{ID: "p1", Name: "项目一"}}
	s.threads = []Thread{{ID: "t1", ProjectID: "p1", Title: "示例会话"}}
	s.selectedThreadID = "t1"

	tt := ui.NewTester(func() {
		renderCommandPalette(s)
	}, 1000, 700)

	openPalette(s)
	waitFor(t, tt, func() bool {
		return tt.Focused("搜索会话、任务、自动化、项目或消息") && hasText(tt, "Git：提交")
	})
	if !hasText(tt, "Git：历史") || !hasText(tt, "新建会话") {
		t.Fatalf("初始命令面板缺少预期项: %v", tt.Texts())
	}

	beforeMade := tt.Stats().Made
	tt.Type("Git：")
	tt.Frame()

	if !hasText(tt, "Git：提交") || !hasText(tt, "Git：历史") {
		t.Fatalf("筛选后应保留匹配行: %v", tt.Texts())
	}
	if hasText(tt, "新建会话") {
		t.Fatalf("筛选后不应显示未匹配项: %v", tt.Texts())
	}
	if afterMade := tt.Stats().Made; afterMade != beforeMade {
		t.Fatalf("筛选后仍存在的行不应重建: before=%d after=%d", beforeMade, afterMade)
	}
}

func TestPaletteSelectionMoveKeepsRows(t *testing.T) {
	s := newChatState(NewFakeClient())
	defer s.close()

	tt := ui.NewTester(func() {
		renderCommandPalette(s)
	}, 1000, 700)

	openPalette(s)
	waitFor(t, tt, func() bool {
		return tt.Focused("搜索会话、任务、自动化、项目或消息") && hasText(tt, "Git：提交")
	})

	tt.Type("Git：")
	tt.Frame()

	p := getPaletteState(s)
	items := paletteCachedVisibleItems(s, p, p.query)
	if len(items) < 3 {
		t.Fatalf("预期至少 3 条匹配命令，实际 %d", len(items))
	}
	row0Rect, ok0 := tt.Find(items[0].title)
	row1Rect, ok1 := tt.Find(items[1].title)
	row2Rect, ok2 := tt.Find(items[2].title)
	if !ok0 || !ok1 || !ok2 {
		t.Fatalf("未找到前三行坐标: ok=(%v,%v,%v)", ok0, ok1, ok2)
	}

	beforeMade := tt.Stats().Made
	beforeImg := cloneImage(tt.Image())

	tt.Key(0, ui.KeyDown)
	tt.Frame()

	if afterMade := tt.Stats().Made; afterMade != beforeMade {
		t.Fatalf("方向键移动选中项不应重建行: before=%d after=%d", beforeMade, afterMade)
	}
	if p.selected != 1 {
		t.Fatalf("KeyDown 后 selected = %d，期望 1", p.selected)
	}

	afterImg := tt.Image()
	b0 := image.Rect(int(row0Rect.X), int(row0Rect.Y), int(row0Rect.X+row0Rect.W), int(row0Rect.Y+row0Rect.H))
	b1 := image.Rect(int(row1Rect.X), int(row1Rect.Y), int(row1Rect.X+row1Rect.W), int(row1Rect.Y+row1Rect.H))
	b2 := image.Rect(int(row2Rect.X), int(row2Rect.Y), int(row2Rect.X+row2Rect.W), int(row2Rect.Y+row2Rect.H))
	if !bandDiffers(beforeImg, afterImg, b0) {
		t.Fatal("原选中行高亮未取消")
	}
	if !bandDiffers(beforeImg, afterImg, b1) {
		t.Fatal("新选中行高亮未跟随移动")
	}
	if bandDiffers(beforeImg, afterImg, b2) {
		t.Fatal("未参与切换的第三行不应重绘变化")
	}

	// 验证再按 KeyUp 回到第 0 项也不重建行。
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if afterUpMade := tt.Stats().Made; afterUpMade != beforeMade {
		t.Fatalf("KeyUp 移动选中项不应重建行: before=%d after=%d", beforeMade, afterUpMade)
	}
	if p.selected != 0 {
		t.Fatalf("KeyUp 后 selected=%d，期望 0", p.selected)
	}
}

func TestKanbanTaskUpdateKeepsOtherCards(t *testing.T) {
	setAppReduceMotion(t, true)
	s := newChatState(NewFakeClient())
	defer s.close()
	ks := &kanbanState{scopeID: "p1"}

	var todoDef kanbanColumnDef
	for _, candidate := range kanbanColumnDefs {
		if candidate.key == "todo" {
			todoDef = candidate
			break
		}
	}

	t1 := KanbanTask{ID: "task-1", ProjectID: "p1", Title: "任务一", Status: "todo", Column: "todo"}
	t2 := KanbanTask{ID: "task-2", ProjectID: "p1", Title: "任务二", Status: "todo", Column: "todo"}
	t3 := KanbanTask{ID: "task-3", ProjectID: "p1", Title: "任务三", Status: "todo", Column: "todo"}
	tasksSig := ui.NewSignalFunc([]KanbanTask{t1, t2}, nil)

	tt := ui.NewTesterWith(func() {
		renderKanbanColumnReactive(
			s,
			ks,
			todoDef,
			tasksSig.Get,
			tasksSig.Get,
			func() bool { return false },
			func() float32 { return 280 },
			kanbanTaskCardState{},
		)
	}, 400, 600, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()

	beforeAdd := tt.Stats().Made
	tasksSig.Set([]KanbanTask{t1, t2, t3})
	tt.Frame()
	oneCardMade := tt.Stats().Made - beforeAdd
	if oneCardMade <= 0 {
		t.Fatalf("新增一张卡片应产生新节点，实际 delta=%d", oneCardMade)
	}

	beforeUpdate := tt.Stats().Made
	t2Updated := t2
	t2Updated.Title = "新标题卡片"
	tasksSig.Set([]KanbanTask{t1, t2Updated, t3})
	tt.Frame()
	updateMade := tt.Stats().Made - beforeUpdate

	if !hasText(tt, "新标题卡片") || hasText(tt, "任务二") {
		t.Fatalf("被修改的卡片应显示新标题: %v", tt.Texts())
	}
	if !hasText(tt, "任务一") || !hasText(tt, "任务三") {
		t.Fatalf("未修改的卡片应保持显示: %v", tt.Texts())
	}
	if updateMade > oneCardMade {
		t.Fatalf("修改单张卡片不应重挂载其它卡片: updateMade=%d oneCardMade=%d", updateMade, oneCardMade)
	}
}

func TestModelPickerSelectionKeepsRows(t *testing.T) {
	setAppReduceMotion(t, true)
	providers := []ProviderInfo{
		{
			ID:        "claude",
			Name:      "Claude",
			Available: true,
			Models: []ModelInfo{
				{ID: "m1", Name: "Model 1"},
				{ID: "m2", Name: "Model 2"},
				{ID: "m3", Name: "Model 3"},
				{ID: "m4", Name: "Model 4"},
				{ID: "m5", Name: "Model 5"},
				{ID: "m6", Name: "Model 6"},
			},
		},
	}
	state := &ModelPickerState{}
	scope := "selection-keeps-rows"
	state.setListOpen(scope, ModelPickerSideLead, true)
	selSig := ui.NewSignal(ModelSelection{Provider: "claude", Model: "m1"})

	tt := ui.NewTesterWith(func() {
		propsMemo := ui.NewMemoFunc(func() ModelPickerProps {
			return ModelPickerProps{
				Mode:      ModelPickerSimple,
				KeyPrefix: "sel-keep-",
				ScopeKey:  scope,
				State:     state,
				Providers: providers,
				Selection: selSig.Get(),
			}
		}, nil)
		renderModelPickerListPageWithProps(propsMemo.Peek(), state, ModelPickerSideLead, propsMemo)
	}, 330, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()

	if !tt.Checked("Model 1") || tt.Checked("Model 2") {
		t.Fatalf("初始选中态错误: m1=%v m2=%v", tt.Checked("Model 1"), tt.Checked("Model 2"))
	}

	beforeMade := tt.Stats().Made
	selSig.Set(ModelSelection{Provider: "claude", Model: "m2"})
	tt.Frame()
	afterMade := tt.Stats().Made

	if tt.Checked("Model 1") || !tt.Checked("Model 2") {
		t.Fatalf("切换后选中态错误: m1=%v m2=%v", tt.Checked("Model 1"), tt.Checked("Model 2"))
	}
	// 仅新选中行挂载对勾图标（至多 1 个节点），整列 6 行不会重建。
	if delta := afterMade - beforeMade; delta > 2 {
		t.Fatalf("移动模型选中项不应重建行: before=%d after=%d delta=%d", beforeMade, afterMade, delta)
	}
}
