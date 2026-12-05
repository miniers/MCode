package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestKanbanModal_Resize(t *testing.T) {
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	ks := getKanbanState(s)
	ks.showNewTask = true
	st := modalDragStateFor(modalDragKanbanNewTask)
	st.rw.Set(600)
	st.rh.Set(500)
	t.Cleanup(func() { modalDragReset(modalDragKanbanNewTask) })
	tt := ui.NewTester(func() { renderKanbanNewTaskSheet(s) }, 1200, 1000)
	tt.Frame()
	bounds, ok := tt.Find("kanban-new-task-card")
	if !ok || bounds.W != 600 || bounds.H != 500 {
		t.Fatalf("任务弹窗尺寸 = %v，找到 = %v", bounds, ok)
	}
	if _, ok := tt.Find("调整弹窗大小"); !ok {
		t.Fatal("未找到缩放抓手")
	}
}

func TestContextAndMemoryDialogs_Resize(t *testing.T) {
	setAppReduceMotion(t, true)
	for _, tc := range []struct {
		name, key, label string
		render           func(*chatState)
		open             func(*chatState)
	}{
		{"context", modalDragContextPanel, "context-modal-card", renderContextModal, func(s *chatState) { getContextPanelState(s).open = true }},
		{"memory", modalDragMemoryPanel, "memory-modal-card", renderMemoryModal, func(s *chatState) { getMemoryPanelState(s).open = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newChatState(NewFakeClient())
			t.Cleanup(s.close)
			tc.open(s)
			st := modalDragStateFor(tc.key)
			st.rw.Set(700)
			st.rh.Set(650)
			t.Cleanup(func() { modalDragReset(tc.key) })
			tt := ui.NewTester(func() { tc.render(s) }, 1200, 1000)
			tt.Frame()
			bounds, ok := tt.Find(tc.label)
			if !ok || bounds.W != 700 || bounds.H != 650 {
				t.Fatalf("面板尺寸 = %v，找到 = %v", bounds, ok)
			}
			if _, ok := tt.Find("调整弹窗大小"); !ok {
				t.Fatal("未找到缩放抓手")
			}
			st.rw.Set(730)
			st.rh.Set(680)
			tt.Frame()
			resized, ok := tt.Find(tc.label)
			if !ok || resized.W != 730 || resized.H != 680 {
				t.Fatalf("更新后面板尺寸 = %v，找到 = %v", resized, ok)
			}
			tt.Resize(640, 560)
			tt.Frame()
			clamped, ok := tt.Find(tc.label)
			if !ok || clamped.W != 640-modalDragPanelInset || clamped.H != 560-modalDragPanelInset {
				t.Fatalf("窗口缩小后面板尺寸 = %v，找到 = %v", clamped, ok)
			}
		})
	}
}
