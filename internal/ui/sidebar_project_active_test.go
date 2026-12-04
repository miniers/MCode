package mcodeui

import (
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/locale"
	"mcode/internal/testenv"
)

func TestSidebarProjectActiveSelection(t *testing.T) {
	visible := []Thread{
		{ID: "t1", ProjectID: "p1"},
		{ID: "t2", ProjectID: "p1"},
	}
	dormant := []Thread{
		{ID: "t3", ProjectID: "p1", Dormant: true},
	}
	bees := map[string][]Thread{
		"t1": {{ID: "b1", ProjectID: "p1", ParentThreadID: "t1", IsHelper: true}},
		"t3": {{ID: "b3", ProjectID: "p1", ParentThreadID: "t3", IsHelper: true}},
	}

	cases := []struct {
		name              string
		projectID         string
		selectedID        string
		selectedProjectID string
		isCollapsed       bool
		inFocusZone       bool
		visible           []Thread
		dormant           []Thread
		dormantOpen       bool
		bees              map[string][]Thread
		want              bool
	}{
		{
			name:              "belongs to project but absent from list",
			projectID:         "p1",
			selectedID:        "t-provisional",
			selectedProjectID: "p1",
			visible:           visible,
			bees:              bees,
			want:              true,
		},
		{
			name:              "present in expanded list",
			projectID:         "p1",
			selectedID:        "t1",
			selectedProjectID: "p1",
			visible:           visible,
			bees:              bees,
			want:              false,
		},
		{
			name:              "present in list while project collapsed",
			projectID:         "p1",
			selectedID:        "t1",
			selectedProjectID: "p1",
			isCollapsed:       true,
			visible:           visible,
			bees:              bees,
			want:              true,
		},
		{
			name:              "belongs to another project",
			projectID:         "p1",
			selectedID:        "t-other",
			selectedProjectID: "p2",
			visible:           visible,
			bees:              bees,
			want:              false,
		},
		{
			name:              "no selection",
			projectID:         "p1",
			selectedID:        "",
			selectedProjectID: "p1",
			visible:           visible,
			bees:              bees,
			want:              false,
		},
		{
			name:              "bee visible under expanded parent",
			projectID:         "p1",
			selectedID:        "b1",
			selectedProjectID: "p1",
			visible:           visible,
			bees:              bees,
			want:              false,
		},
		{
			name:              "bee hidden when project collapsed",
			projectID:         "p1",
			selectedID:        "b1",
			selectedProjectID: "p1",
			isCollapsed:       true,
			visible:           visible,
			bees:              bees,
			want:              true,
		},
		{
			name:              "dormant thread hidden when dormant group collapsed",
			projectID:         "p1",
			selectedID:        "t3",
			selectedProjectID: "p1",
			visible:           visible,
			dormant:           dormant,
			dormantOpen:       false,
			bees:              bees,
			want:              true,
		},
		{
			name:              "dormant thread visible when dormant group expanded",
			projectID:         "p1",
			selectedID:        "t3",
			selectedProjectID: "p1",
			visible:           visible,
			dormant:           dormant,
			dormantOpen:       true,
			bees:              bees,
			want:              false,
		},
		{
			name:              "rendered in top focus zone avoids duplicate highlight",
			projectID:         "p1",
			selectedID:        "t1",
			selectedProjectID: "p1",
			isCollapsed:       true,
			inFocusZone:       true,
			visible:           visible,
			bees:              bees,
			want:              false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := projectHoldsSidebarSelection(
				tc.projectID,
				tc.selectedID,
				tc.selectedProjectID,
				tc.isCollapsed,
				tc.inFocusZone,
				tc.visible,
				tc.dormant,
				tc.dormantOpen,
				tc.bees,
			)
			if got != tc.want {
				t.Fatalf("projectHoldsSidebarSelection() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSidebarProjectActiveRender(t *testing.T) {
	testenv.TempHome(t)
	resetSidebarHoverCardForTest()
	fake := NewFakeClient()
	now := time.Now()
	fake.SetProjectsAndThreads(
		[]Project{
			{ID: "p1", Name: "项目一"},
			{ID: "p2", Name: "项目二"},
		},
		map[string][]Thread{
			"p1": {{ID: "t1", ProjectID: "p1", Title: "会话一", UpdatedAt: now}},
			"p2": {{ID: "t2", ProjectID: "p2", Title: "会话二", UpdatedAt: now.Add(-time.Minute)}},
		},
	)

	state, view := buildRoot(fake)
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)

	waitSidebarSnapshotSettled(t, tt, state, 2, func() bool {
		return hasText(tt, "会话一") && hasText(tt, "会话二")
	})

	state.selectThread("t1")
	waitFor(t, tt, func() bool {
		state.mu.Lock()
		sel := state.selectedThreadID
		state.mu.Unlock()
		return sel == "t1"
	})
	tt.MoveTo(ui.Point{X: 900, Y: 600})
	tt.Frame()

	p1CollapseLabel := locale.T("sideProjCollapseNamed", "name", "项目一")
	p1ExpandLabel := locale.T("sideProjExpandNamed", "name", "项目一")
	p2CollapseLabel := locale.T("sideProjCollapseNamed", "name", "项目二")

	sampleHeaderBg := func(label string) (color.RGBA, ui.AccessInfo) {
		t.Helper()
		info, ok := tt.AccessNamed(label)
		if !ok {
			t.Fatalf("找不到项目标题无障碍节点: %q", label)
		}
		img := tt.Image()
		x := int(info.Bounds.X - 3)
		y := int(info.Bounds.Y + info.Bounds.H/2)
		return img.RGBAAt(x, y), info
	}

	// 1. 项目一展开且 t1 可见：项目一标题行不高亮，背景色与未选中的项目二一致。
	p1BgExpanded, p1InfoExpanded := sampleHeaderBg(p1CollapseLabel)
	p2Bg, p2Info := sampleHeaderBg(p2CollapseLabel)
	if p1InfoExpanded.Current != ui.CurrentNone || p2Info.Current != ui.CurrentNone {
		t.Fatalf("展开可见时不应设置 Current: p1=%v p2=%v", p1InfoExpanded.Current, p2Info.Current)
	}
	if p1BgExpanded != p2Bg {
		t.Fatalf("展开可见时项目一背景 %v 应与未选中项目二 %v 一致", p1BgExpanded, p2Bg)
	}

	// 2. 折叠项目一：t1 不可见，项目一标题行应显示选中背景并设置 CurrentItem。
	if err := tt.Click(p1CollapseLabel); err != nil {
		t.Fatalf("折叠项目一失败: %v", err)
	}
	tt.MoveTo(ui.Point{X: 900, Y: 600})
	tt.Advance(motionUnfold + 50*time.Millisecond)
	tt.Frame()

	p1BgCollapsed, p1InfoCollapsed := sampleHeaderBg(p1ExpandLabel)
	p2BgAfter, _ := sampleHeaderBg(p2CollapseLabel)
	if p1InfoCollapsed.Current != ui.CurrentItem {
		t.Fatalf("折叠后项目一应设置 CurrentItem，实际为 %v", p1InfoCollapsed.Current)
	}
	if p1BgCollapsed == p2BgAfter {
		t.Fatalf("折叠后项目一应显示选中背景，当前仍与未选中背景 %v 相同", p2BgAfter)
	}

	// 3. 重新展开项目一：选中背景回到会话行，项目一恢复普通背景。
	if err := tt.Click(p1ExpandLabel); err != nil {
		t.Fatalf("展开项目一失败: %v", err)
	}
	tt.MoveTo(ui.Point{X: 900, Y: 600})
	tt.Advance(motionUnfold + 50*time.Millisecond)
	tt.Frame()

	p1BgReexpanded, p1InfoReexpanded := sampleHeaderBg(p1CollapseLabel)
	p2BgReexpanded, _ := sampleHeaderBg(p2CollapseLabel)
	if p1InfoReexpanded.Current != ui.CurrentNone {
		t.Fatalf("重新展开后项目一不应保留 Current，实际为 %v", p1InfoReexpanded.Current)
	}
	if p1BgReexpanded != p2BgReexpanded {
		t.Fatalf("重新展开后项目一背景 %v 应恢复与 %v 一致", p1BgReexpanded, p2BgReexpanded)
	}

	// 4. 展开状态下新建未发消息的临时会话：不在侧栏列表内，项目一标题行应显示选中背景。
	state.createThread("p1")
	waitFor(t, tt, func() bool {
		state.mu.Lock()
		sel := state.selectedThreadID
		state.mu.Unlock()
		info, ok := tt.AccessNamed(p1CollapseLabel)
		return sel != "" && sel != "t1" && ok && info.Current == ui.CurrentItem
	})
	tt.MoveTo(ui.Point{X: 900, Y: 600})
	tt.Frame()

	p1BgProvisional, p1InfoProvisional := sampleHeaderBg(p1CollapseLabel)
	p2BgProvisional, _ := sampleHeaderBg(p2CollapseLabel)
	if p1InfoProvisional.Current != ui.CurrentItem {
		t.Fatalf("选中临时会话时项目一应设置 CurrentItem，实际为 %v", p1InfoProvisional.Current)
	}
	if p1BgProvisional == p2BgProvisional {
		t.Fatalf("选中临时会话时项目一应显示选中背景，当前仍与未选中背景 %v 相同", p2BgProvisional)
	}
}
