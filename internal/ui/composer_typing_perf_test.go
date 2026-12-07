package mcodeui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestComposerTypingSkipsTextIntrinsicMeasure(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	fake := NewFakeClient()
	fake.SetProviders(benchSwarmProviders())
	s, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(s.close)
	tt := ui.NewTester(func() {
		ui.Current().DisableAnimations()
		view()
	}, 1920, 1080)
	waitForThreadReady(t, tt, s)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("消息输入框"); err != nil {
		t.Fatalf("点击消息输入框失败: %v", err)
	}
	tt.Frame()
	draft := strings.Repeat("A short paragraph for typing.\n", 49) + "Last paragraph."
	tt.Type(draft)
	stable := false
	for i := 0; i < 10; i++ {
		before := tt.Stats().Measured
		tt.Frame()
		if tt.Stats().Measured == before {
			stable = true
			break
		}
	}
	if !stable {
		t.Fatal("输入多段草稿后测量次数未稳定")
	}
	var measured []int
	for _, ch := range []string{"a", "b", "c", "d", "e"} {
		before := tt.Stats().Measured
		tt.Type(ch)
		tt.Frame()
		measured = append(measured, tt.Stats().Measured-before)
	}
	t.Logf("每次按键的 Measured 增量: %v", measured)
	// 保留修复时每键测量 19 次；去掉 composer-text-col 的 Basis/MinWidth 后为 21 次。
	const maxMeasuredPerKey = 20
	for i, delta := range measured {
		if delta > maxMeasuredPerKey {
			t.Errorf("输入框按键触发内在宽度测量: 第 %d 次按键 Measured 增量 = %d，上限 = %d", i+1, delta, maxMeasuredPerKey)
		}
	}
	s.mu.Lock()
	got := s.draft
	s.mu.Unlock()
	if got != draft+"abcde" {
		t.Fatalf("多段草稿输入结果不符: got %q, want %q", got, draft+"abcde")
	}
	assertReactiveClean(t, tt, "composer")
}

func TestComposerTypingKeepsModelPicker(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	fake := NewFakeClient()
	fake.SetProviders(benchSwarmProviders())
	s, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(s.close)
	var renders int
	oldHook := modelPickerBodyRenderHook
	modelPickerBodyRenderHook = func() { renders++ }
	t.Cleanup(func() { modelPickerBodyRenderHook = oldHook })
	tt := ui.NewTester(func() {
		ui.Current().DisableAnimations()
		view()
	}, 1920, 1080)
	waitForThreadReady(t, tt, s)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("消息输入框"); err != nil {
		t.Fatalf("点击消息输入框失败: %v", err)
	}
	tt.Frame()
	before := renders
	for _, ch := range []string{"a", "b", "c"} {
		tt.Type(ch)
		tt.Frame()
		tt.Frame()
		if renders != before {
			t.Fatalf("输入时模型选择器重建: %d -> %d", before, renders)
		}
	}

	s.mu.Lock()
	for i := range s.threads {
		if s.threads[i].ID == s.selectedThreadID {
			s.threads[i].Provider = "provider-0"
			s.threads[i].Model = "model-0-1"
		}
	}
	s.mu.Unlock()
	s.publishCatalog()
	waitFor(t, tt, func() bool { return renders > before })
}
