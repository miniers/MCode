package mcodeui

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/testenv"
)

func TestChatHeaderActionsStayTopRightWithInspectorOnWindows(t *testing.T) {
	testenv.TempHome(t)
	stubTerminals(t)
	stubSidePanePanelRender(t, sidePaneFileID)

	t.Run("windows", func(t *testing.T) {
		withTitleBarGOOS(t, "windows")
		fake := newGitFakeClient()
		s, root := buildRoot(fake)
		t.Cleanup(func() {
			closeTerminals(s)
			s.close()
		})

		const winW = 1200
		const trailing = float32(138)
		tt := ui.NewTester(root, winW, 700)
		tt.SetTitleBar(ui.TitleBar{Height: HeaderHeight, Right: trailing})
		waitFor(t, tt, func() bool {
			_, hasOpenIn := tt.Find("在其它应用中打开")
			_, hasScripts := tt.Find("运行项目脚本")
			_, hasInspector := tt.Find("右栏")
			return hasOpenIn && hasScripts && hasInspector && hasText(tt, "feature/login")
		})
		tt.Advance(time.Second)
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatalf("右栏关闭动画结束后不应再请求下一帧")
		}

		wantGroupRight := float32(winW) - trailing - chatHeaderBaseInset
		closedOpenIn, _ := tt.Find("在其它应用中打开")
		closedScripts, _ := tt.Find("运行项目脚本")
		closedTerm, _ := tt.Find("终端")
		closedMore, _ := tt.Find("更多工具")
		closedInspector, _ := tt.Find("右栏")
		if math.Abs(float64(closedInspector.X+closedInspector.W-wantGroupRight)) > 0.5 {
			t.Fatalf("右栏关闭时工具组右缘 = %v，期望 %v", closedInspector.X+closedInspector.W, wantGroupRight)
		}

		if err := tt.Click("右栏"); err != nil {
			t.Fatalf("点击右栏按钮打开右栏失败: %v", err)
		}
		waitFor(t, tt, func() bool {
			_, hasTab := tt.Find("文件")
			return hasTab
		})
		tt.Advance(DurSheet + 100*time.Millisecond)
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatalf("右栏打开动画结束后不应再请求下一帧")
		}

		openOpenIn, ok := tt.Find("在其它应用中打开")
		if !ok {
			t.Fatal("打开右栏后缺少「在其它应用中打开」按钮")
		}
		openScripts, ok := tt.Find("运行项目脚本")
		if !ok {
			t.Fatal("打开右栏后缺少「运行项目脚本」按钮")
		}
		openTerm, ok := tt.Find("终端")
		if !ok {
			t.Fatal("打开右栏后缺少「终端」按钮")
		}
		openMore, ok := tt.Find("更多工具")
		if !ok {
			t.Fatal("打开右栏后缺少「更多工具」按钮")
		}
		openInspector, ok := tt.Find("右栏")
		if !ok {
			t.Fatal("打开右栏后缺少「右栏」按钮")
		}
		if math.Abs(float64(openInspector.X+openInspector.W-wantGroupRight)) > 0.5 {
			t.Fatalf("右栏打开时工具组右缘 = %v，期望 %v", openInspector.X+openInspector.W, wantGroupRight)
		}

		for name, pair := range map[string][2]ui.Rect{
			"在其它应用中打开": {closedOpenIn, openOpenIn},
			"运行项目脚本":   {closedScripts, openScripts},
			"终端":       {closedTerm, openTerm},
			"更多工具":     {closedMore, openMore},
			"右栏":       {closedInspector, openInspector},
		} {
			c, o := pair[0], pair[1]
			if math.Abs(float64(c.X-o.X)) > 0.5 || math.Abs(float64(c.Y-o.Y)) > 0.5 ||
				math.Abs(float64(c.W-o.W)) > 0.5 || math.Abs(float64(c.H-o.H)) > 0.5 {
				t.Fatalf("开关右栏后按钮 %s 位置或尺寸变化: closed=%+v open=%+v", name, c, o)
			}
		}

		handle, ok := tt.Find(sidePaneHandleLabel)
		if !ok {
			t.Fatal("找不到分栏手柄")
		}
		if openOpenIn.X < handle.X {
			t.Fatalf("Windows 打开右栏时工具组应在右栏上方空白条内: openIn=%+v handle=%+v", openOpenIn, handle)
		}
		titleRect, ok := tt.Find("会话标题拖动区")
		if !ok {
			t.Fatal("找不到会话标题拖动区")
		}
		if titleRect.X+titleRect.W > handle.X+0.5 || titleRect.X+titleRect.W > openOpenIn.X+0.5 {
			t.Fatalf("会话标题不应超出主区或与工具组重叠: title=%+v handle=%+v openIn=%+v", titleRect, handle, openOpenIn)
		}

		// 右栏上方空白条存在顶部分割线且高度与标题栏齐平。
		divider, ok := tt.Find(sidePaneTopDividerLabel)
		if !ok {
			t.Fatal("Windows 打开右栏时应存在右栏顶部分割线")
		}
		if math.Abs(float64(divider.Y+divider.H-HeaderHeight)) > 0.5 {
			t.Fatalf("右栏顶部分割线底缘 = %v，期望与标题栏底缘 %v 对齐", divider.Y+divider.H, HeaderHeight)
		}

		// 工具组按钮可点击，再次点击右栏按钮可关闭右栏。
		if err := tt.Click("运行项目脚本"); err != nil {
			t.Fatalf("点击工具组内「运行项目脚本」失败: %v", err)
		}
		waitFor(t, tt, func() bool { return hasText(tt, "添加脚本…") || hasText(tt, "暂无可用脚本") })

		// 开关右栏时已打开的工具组弹层不丢失。
		toggleInspector(s)
		tt.Advance(DurSheet + 100*time.Millisecond)
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatalf("关闭右栏动画结束后不应再请求下一帧")
		}
		if _, ok := tt.Find("文件"); ok {
			t.Fatal("右栏应已关闭")
		}
		if !hasText(tt, "添加脚本…") && !hasText(tt, "暂无可用脚本") {
			t.Fatal("关闭右栏后工具组弹层状态不应丢失")
		}

		tt.Key(0, ui.KeyEscape)
		tt.Advance(DurBase + 50*time.Millisecond)
		tt.Frame()

		// 侧栏收起、窗口 1000px 打开右栏时，工具组与分支胶囊不过早折叠，标题也不与工具组重叠。
		s.mu.Lock()
		s.sidebarCollapsed = true
		s.mu.Unlock()
		s.publishSidebarLayout()
		tt.Resize(1000, 700)
		tt.SetTitleBar(ui.TitleBar{Height: HeaderHeight, Right: trailing})
		tt.Advance(sidebarSlideDuration + 50*time.Millisecond)
		if err := tt.Click("右栏"); err != nil {
			t.Fatalf("窄窗点击右栏按钮失败: %v", err)
		}
		waitFor(t, tt, func() bool {
			_, hasTab := tt.Find("文件")
			return hasTab
		})
		tt.Advance(DurSheet + 100*time.Millisecond)
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatalf("窄窗右栏动画结束后不应再请求下一帧")
		}
		narrowOpenIn, ok := tt.Find("在其它应用中打开")
		if !ok {
			t.Fatal("1000px 打开右栏时「在其它应用中打开」不应过早折叠")
		}
		if _, ok := tt.Find("切换分支与同步"); !ok {
			t.Fatal("1000px 打开右栏时分支胶囊不应过早折叠")
		}
		narrowTitle, ok := tt.Find("会话标题拖动区")
		if !ok {
			t.Fatal("找不到窄窗会话标题拖动区")
		}
		narrowHandle, ok := tt.Find(sidePaneHandleLabel)
		if !ok {
			t.Fatal("找不到窄窗分栏手柄")
		}
		if narrowTitle.X+narrowTitle.W > narrowHandle.X+0.5 || narrowTitle.X+narrowTitle.W > narrowOpenIn.X+0.5 {
			t.Fatalf("窄窗标题不应越过手柄或与工具组重叠: title=%+v handle=%+v openIn=%+v", narrowTitle, narrowHandle, narrowOpenIn)
		}
		if err := tt.Click("右栏"); err != nil {
			t.Fatalf("点击右栏按钮关闭右栏失败: %v", err)
		}
		tt.Advance(DurSheet + 100*time.Millisecond)
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatalf("再次关闭右栏动画结束后不应再请求下一帧")
		}
		if _, ok := tt.Find("文件"); ok {
			t.Fatal("再次点击右栏按钮后右栏应关闭")
		}
		tt.SetTitleBar(ui.TitleBar{})
		tt.Advance(DurSheet + 100*time.Millisecond)
		fullScreenInspector, ok := tt.Find("右栏")
		if !ok || math.Abs(float64(fullScreenInspector.X+fullScreenInspector.W-(1000-chatHeaderBaseInset))) > 0.5 {
			t.Fatalf("全屏时工具组应贴到标题栏右侧: %+v, ok=%v", fullScreenInspector, ok)
		}
	})

	t.Run("darwin", func(t *testing.T) {
		withTitleBarGOOS(t, "darwin")
		fake := newGitFakeClient()
		s, root := buildRoot(fake)
		t.Cleanup(func() {
			closeTerminals(s)
			s.close()
		})

		tt := ui.NewTester(root, 1200, 700)
		tt.SetTitleBar(ui.TitleBar{Height: 32, Left: TrafficLightInset})
		waitFor(t, tt, func() bool {
			_, hasInspector := tt.Find("右栏")
			return hasInspector
		})
		if err := tt.Click("右栏"); err != nil {
			t.Fatalf("点击右栏按钮失败: %v", err)
		}
		waitFor(t, tt, func() bool {
			_, hasTab := tt.Find("文件")
			return hasTab
		})
		tt.Advance(DurSheet + 100*time.Millisecond)
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatalf("macOS 右栏动画结束后不应再请求下一帧")
		}

		handle, ok := tt.Find(sidePaneHandleLabel)
		if !ok {
			t.Fatal("找不到分栏手柄")
		}
		inspectorBtn, ok := tt.Find("右栏")
		if !ok {
			t.Fatal("找不到右栏按钮")
		}
		if inspectorBtn.X+inspectorBtn.W > handle.X+0.5 {
			t.Fatalf("macOS 打开右栏时工具组应留在主区右侧: inspector=%+v handle=%+v", inspectorBtn, handle)
		}
	})
}
