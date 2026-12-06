package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/testenv"
)

func TestModelPickerReactiveClean(t *testing.T) {
	testenv.TempHome(t)
	providers := modelPickerTestProviders()
	state := &ModelPickerState{}
	sel := ui.NewSignal(ModelSelection{Provider: "claude", Model: "claude-3-7-sonnet"})
	capsule := ui.NewSignal("Claude 3.7 Sonnet")

	propsFn := func() ModelPickerProps {
		return ModelPickerProps{
			Mode:         ModelPickerSimple,
			KeyPrefix:    "reactive-picker-",
			ScopeKey:     "reactive-picker",
			State:        state,
			Providers:    providers,
			Selection:    sel.Get(),
			CapsuleLabel: capsule.Get(),
			OnPickModel: func(_ ModelPickerSide, prov ProviderInfo, m ModelInfo) {
				sel.Set(ModelSelection{Provider: prov.ID, Model: m.ID})
				capsule.Set(m.Name)
				state.MenuOpen = false
				state.setMenuOpen(false)
				state.bump()
			},
		}
	}

	tt := ui.NewTester(func() {
		live := ui.NewMemoFunc(propsFn, nil)
		renderModelPickerWithProps(live.Peek(), live)
	}, 600, 700)
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	if !hasText(tt, "Claude 3.7 Sonnet") {
		t.Fatalf("初始按钮文字应包含 Claude 3.7 Sonnet: %v", tt.Texts())
	}
	if err := tt.Click("选择模型"); err != nil {
		t.Fatalf("打开模型菜单失败: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	if err := tt.Click("选择其他模型"); err != nil {
		t.Fatalf("进入模型列表页失败: %v", err)
	}
	for i := 0; i < 20; i++ {
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
		if tt.Click("model-list-search-input") == nil {
			break
		}
	}

	tt.Type("Haiku")
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if state.searchQuery != "Haiku" {
		t.Fatalf("搜索框未保留输入: %q", state.searchQuery)
	}
	sonnetCount := 0
	for _, txt := range tt.Texts() {
		if txt == "Claude 3.7 Sonnet" {
			sonnetCount++
		}
	}
	if !hasText(tt, "Claude 3.5 Haiku") || hasText(tt, "Codex") || sonnetCount != 1 {
		t.Fatalf("搜索过滤结果异常 (sonnetCount=%d): %v", sonnetCount, tt.Texts())
	}

	tt.Key(0, ui.KeyDown)
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	if err := tt.Click("Claude 3.5 Haiku"); err != nil {
		t.Fatalf("选择模型失败: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	if state.MenuOpen {
		t.Fatal("选择模型后菜单应关闭")
	}
	if !hasText(tt, "Claude 3.5 Haiku") {
		t.Fatalf("选中模型后按钮文字未更新: %v", tt.Texts())
	}

	assertReactiveClean(t, tt, "model_picker.go", "model_picker_list.go", "model_picker_popover.go")
}
