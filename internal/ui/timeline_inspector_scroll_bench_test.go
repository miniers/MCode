package mcodeui

import (
	"fmt"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/testenv"
)

func benchInspectorScrollMessages(b *testing.B) []Message {
	b.Helper()
	msgs := benchTimelineMessages(b)
	// benchTimelineMessages 返回 241 条消息；再追加 60 条长文本与工具消息，使总消息数 >= 300。
	const extra = 60
	out := make([]Message, 0, len(msgs)+extra)
	out = append(out, msgs[:len(msgs)-1]...)
	baseTurn := benchTimelineToolCount + 1
	for i := 0; i < extra; i++ {
		turn := baseTurn + i
		if i%2 == 0 {
			out = append(out, Message{
				ID:        "tl-extra-asst-" + strconv.Itoa(i),
				Role:      "assistant",
				Kind:      "text",
				TurnIndex: turn,
				IsFinal:   true,
				Text:      benchTimelineAssistantText(benchTimelineToolCount+i) + "\n" + benchTimelineBlob("正文 ", 1024),
			})
		} else {
			out = append(out, Message{
				ID:         "tl-extra-tool-" + strconv.Itoa(i),
				Role:       "tool",
				Kind:       "tool",
				TurnIndex:  turn,
				IsFinal:    true,
				ToolName:   "bash",
				ToolStatus: "completed",
				ToolInput:  fmt.Sprintf(`{"command":"go test ./internal/ui/ -run TestSidePane -count=%d"}`, i%3+1),
				Text:       benchTimelineBlob("ok  ", 2048) + "exit code: 0\n",
			})
		}
	}
	out = append(out, msgs[len(msgs)-1])
	return out
}

func newInspectorScrollBenchState(b *testing.B, paneID string) (*chatState, *ui.Tester) {
	b.Helper()
	testenv.TempHome(b)

	lastModelSelectionMu.Lock()
	old := lastSelectionStatInterval
	lastSelectionStatInterval = time.Second
	lastModelSelectionMu.Unlock()
	b.Cleanup(func() {
		lastModelSelectionMu.Lock()
		lastSelectionStatInterval = old
		lastModelSelectionMu.Unlock()
	})
	aiWorktreeRedetectInterval = 5 * time.Second
	b.Cleanup(func() {
		aiWorktreeRedetectInterval = 0
	})

	fake := NewFakeClient()
	workDir := filepath.Join(b.TempDir(), "workspace")
	fake.SetThreadWorkDir(workDir)
	fake.SetFileTree(fileManagerTestTree())
	fake.SetFileContents(map[string]FileContent{
		"a.txt": {Path: "a.txt", Kind: "text", Text: "hello\nworld\n", TotalSize: 12},
	})
	fake.SetProviders(benchSwarmProviders())
	fake.SetMessages(benchTimelineThreadID, benchInspectorScrollMessages(b))

	s, view := buildRoot(fake)
	b.Cleanup(s.close)
	st := NewSettingsState(b.TempDir(), nil, s)
	setChatSettings(s, st)

	frozen := func() {
		c := ui.Current()
		c.DisableAnimations()
		view()
	}
	tt := ui.NewTester(frozen, 1440, 900)

	waitBench(b, "会话选中与时间线消息加载", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.selectedThreadID == benchTimelineThreadID && len(s.messages) >= 300
	})

	if paneID != "" {
		if !inspectorSelect(s, paneID, false) {
			b.Fatalf("无法打开右栏页签 %q", paneID)
		}
		waitBench(b, "右栏页签打开", func() bool {
			return inspectorPaneOpen(s, paneID)
		})
	}

	tt.Frame()
	tt.Frame()
	if s.chatScroll.MaxY() <= 0 {
		b.Fatalf("时间线应溢出视口：MaxY=%v", s.chatScroll.MaxY())
	}

	// 先脱离吸底状态，确保后续每帧滚动都稳定产生位移。
	scrollPt := ui.Point{X: 500, Y: 450}
	tt.Scroll(scrollPt, 0, -200)
	tt.Frame()

	return s, tt
}

// BenchmarkTimelineScrollInspector 测量右栏关闭/打开与整数/小数位移下，长时间线每帧滚动并渲染的开销。
func BenchmarkTimelineScrollInspector(b *testing.B) {
	panes := []struct {
		name   string
		paneID string
	}{
		{name: "closed", paneID: ""},
		{name: "files", paneID: sidePaneFileID},
		{name: "git", paneID: sidePaneGitID},
	}
	deltas := []struct {
		name string
		step float32
	}{
		{name: "int_40px", step: 40},
		{name: "frac_0.37px", step: 0.37},
	}

	for _, pane := range panes {
		for _, delta := range deltas {
			b.Run(pane.name+"/"+delta.name, func(b *testing.B) {
				s, tt := newInspectorScrollBenchState(b, pane.paneID)
				scrollPt := ui.Point{X: 500, Y: 450}
				dir := float32(-1)

				b.ReportAllocs()
				before := tt.Stats()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					y := s.chatScroll.Y()
					maxY := s.chatScroll.MaxY()
					if y <= delta.step {
						dir = 1
					} else if y >= maxY-delta.step {
						dir = -1
					}
					tt.Scroll(scrollPt, 0, dir*delta.step)
					tt.Frame()
				}
				b.StopTimer()
				after := tt.Stats()

				n := float64(b.N)
				b.ReportMetric(float64(after.Made-before.Made)/n, "made/op")
				b.ReportMetric(float64(after.Measured-before.Measured)/n, "measured/op")
				b.ReportMetric(float64(after.Arranged-before.Arranged)/n, "arranged/op")
				b.ReportMetric(float64(after.Shaped-before.Shaped)/n, "shaped/op")
				b.ReportMetric(float64(after.Painted-before.Painted)/n, "painted/op")
				b.ReportMetric(float64(after.Reused-before.Reused)/n, "reused/op")
				b.ReportMetric(float64(after.Moved-before.Moved)/n, "moved/op")
				b.ReportMetric(float64(after.Bindings-before.Bindings)/n, "bindings/op")
				b.ReportMetric(float64(after.Restyled-before.Restyled)/n, "restyled/op")
				b.ReportMetric(float64(after.Layers-before.Layers)/n, "layers/op")
			})
		}
	}
}
