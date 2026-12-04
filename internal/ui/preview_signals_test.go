package mcodeui

import (
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestPreviewNotRebuiltByUnrelatedInvalidate(t *testing.T) {
	s, _ := artifactsPaneTestState(t, artifactsPaneTestItems())
	var builds atomic.Int32
	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		ui.Dynamic(func() {
			s.artifactSignal().Get()
			builds.Add(1)
			renderArtifactsPane(s)
		})
	}, 420, 600)
	waitFor(t, tt, func() bool { return hasText(tt, "报告A") })
	before := builds.Load()
	if before == 0 {
		t.Fatal("作品面板没有渲染")
	}

	s.invalidate()
	tt.Frame()
	if got := builds.Load(); got != before {
		t.Fatalf("无关 invalidate 重建了作品面板：before=%d after=%d", before, got)
	}

	s.artifactsSetQuery("报告")
	waitFor(t, tt, func() bool { return builds.Load() > before })
}
