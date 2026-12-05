package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestRenderHotPathAllocs(t *testing.T) {
	t.Run("effectiveShortcutBindings", func(t *testing.T) {
		_ = effectiveShortcutBindings()
		allocs := testing.AllocsPerRun(100, func() {
			if len(effectiveShortcutBindings()) == 0 {
				t.Fatal("effectiveShortcutBindings 不应为空")
			}
		})
		if allocs != 0 {
			t.Fatalf("effectiveShortcutBindings 每次调用分配 %.1f 次，期望 0 次", allocs)
		}
	})

	t.Run("settingsPages", func(t *testing.T) {
		_ = settingsPages()
		allocs := testing.AllocsPerRun(100, func() {
			if len(settingsPages()) == 0 {
				t.Fatal("settingsPages 不应为空")
			}
		})
		if allocs != 0 {
			t.Fatalf("settingsPages 每次调用分配 %.1f 次，期望 0 次", allocs)
		}
	})

	t.Run("effectiveShortcutBindings_overrides", func(t *testing.T) {
		t.Cleanup(func() { setShortcutOverrides(nil) })
		setShortcutOverrides(map[string]string{
			"new-thread": "Cmd+Shift+N",
		})
		var found bool
		for _, b := range effectiveShortcutBindings() {
			if b.id == "new-thread" {
				found = true
				if b.mods != ui.Cmd|ui.Shift || b.key != ui.KeyN {
					t.Fatalf("new-thread 覆盖后绑定 = (%v, %v)，期望 (Cmd|Shift, KeyN)", b.mods, b.key)
				}
				break
			}
		}
		if !found {
			t.Fatal("effectiveShortcutBindings 中缺少 new-thread")
		}
	})

	t.Run("themeColor", func(t *testing.T) {
		resetRuntimeTheme(t)
		setAppReduceMotion(t, false)
		var (
			reduced = true
			allocs  float64
		)
		ui.NewTester(func() {
			ui.Effect(func() {
				reduced = reduceMotion()
				_ = ThemeSurfaceCanvas()
				allocs = testing.AllocsPerRun(100, func() {
					_ = ThemeSurfaceCanvas()
				})
			})
		}, 100, 100)
		if reduced {
			t.Fatal("reduceMotion 应关闭")
		}
		if allocs != 0 {
			t.Fatalf("themeColor 每次调用分配 %.1f 次，期望 0 次", allocs)
		}
	})
}
