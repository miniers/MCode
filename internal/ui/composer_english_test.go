package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
	"mcode/internal/testenv"
)

func TestComposerEnglish_MainUI(t *testing.T) {
	useTestLocale(t, "en")
	testenv.TempHome(t)
	t.Cleanup(lastSelectionWriteWG.Wait)
	resetComposerModelPickerForTest(t)

	t.Run("header hero and select model trigger", func(t *testing.T) {
		fake := NewFakeClient()
		fake.SetProjectsAndThreads(
			[]Project{{ID: "p1", Name: "mcode-test", Path: "/tmp/mcode-test"}},
			map[string][]Thread{
				"p1": {{ID: "t1", ProjectID: "p1", UpdatedAt: time.Now()}},
			},
		)

		s, view := buildRoot(fake, WithInitialThread("t1"))
		t.Cleanup(s.close)
		tt := ui.NewTester(view, 1100, 760)
		waitFor(t, tt, func() bool {
			return hasText(tt, "Chat title drag area") && hasText(tt, "Select Model")
		})

		for _, want := range []string{"Untitled Chat", "What to build in ", "Select Model"} {
			if !hasText(tt, want) {
				t.Fatalf("英文主界面缺少 %q: %v", want, tt.Texts())
			}
		}
		for _, access := range []string{"Terminal", "Right Sidebar", "Switch Project", "Select Model"} {
			if _, ok := tt.AccessNamed(access); !ok {
				t.Fatalf("英文主界面缺少无障碍标签 %q", access)
			}
		}
		for _, unwanted := range []string{"未命名会话", "要构建什么？", " 中构建什么？", "选择模型", "终端", "右栏", "切换项目"} {
			if hasText(tt, unwanted) {
				t.Fatalf("英文主界面不应出现中文 %q: %v", unwanted, tt.Texts())
			}
			if _, ok := tt.AccessNamed(unwanted); ok {
				t.Fatalf("英文主界面不应出现中文无障碍标签 %q", unwanted)
			}
		}
	})

	t.Run("effort card and context draft tray", func(t *testing.T) {
		fake := NewFakeClient()
		fake.SetProviders([]ProviderInfo{
			{
				ID:        "claude",
				Name:      "Claude",
				Available: true,
				Models: []ModelInfo{
					{
						ID:            "claude-sonnet-4",
						Name:          "Claude Sonnet 4",
						IsDefault:     true,
						Efforts:       []string{"low", "medium", "high"},
						DefaultEffort: "medium",
						SupportsFast:  true,
					},
				},
			},
		})
		fake.SetProjectsAndThreads(
			[]Project{{ID: "p1", Name: "mcode-test", Path: "/tmp/mcode-test"}},
			map[string][]Thread{
				"p1": {{ID: "t1", ProjectID: "p1", Title: "Demo", Provider: "claude", Model: "claude-sonnet-4", UpdatedAt: time.Now()}},
			},
		)

		s, view := buildRoot(fake, WithInitialThread("t1"))
		t.Cleanup(s.close)
		tt := ui.NewTester(view, 1100, 760)
		waitFor(t, tt, func() bool {
			return hasText(tt, "Chat title drag area") && hasText(tt, "Sonnet 4")
		})

		if !s.addAttachmentToThread("t1", "notes.md", "text/markdown", []byte("hello"), nil) ||
			!s.addAttachmentToThread("t1", "notes2.md", "text/markdown", []byte("world"), nil) {
			t.Fatal("添加附件失败")
		}
		tt.Frame()

		for _, want := range []string{"Drafts", "Clear", "Sonnet 4"} {
			if !hasText(tt, want) {
				t.Fatalf("英文附件栏缺少 %q: %v", want, tt.Texts())
			}
		}
		for _, unwanted := range []string{"草稿区", "清空", "清空附件"} {
			if hasText(tt, unwanted) {
				t.Fatalf("英文附件栏不应出现中文 %q: %v", unwanted, tt.Texts())
			}
		}

		if err := tt.Click("Select Model"); err != nil {
			t.Fatalf("点击模型胶囊失败: %v", err)
		}
		settleModelPickerPage(tt)

		for _, want := range []string{"Select Other Model", "Fast Mode"} {
			if !hasText(tt, want) {
				t.Fatalf("英文模型弹层缺少 %q: %v", want, tt.Texts())
			}
		}
		for _, access := range []string{"Reasoning Effort", "Reset effort and fast mode"} {
			if _, ok := tt.AccessNamed(access); !ok {
				t.Fatalf("英文模型弹层缺少无障碍标签 %q", access)
			}
		}
		for _, unwanted := range []string{"选择其他模型", "快速模式", "推理强度", "重置强度与快速模式"} {
			if hasText(tt, unwanted) {
				t.Fatalf("英文模型弹层不应出现中文 %q: %v", unwanted, tt.Texts())
			}
		}
	})
}

func TestComposerEnglish_ContextDraftPlural(t *testing.T) {
	useTestLocale(t, "en")

	if got := formatContextTextStats("a"); got != "1 char · 1 line" {
		t.Fatalf("单数字数行数 = %q，期望 %q", got, "1 char · 1 line")
	}
	if got := formatContextTextStats("a\n"); got != "2 chars · 2 lines" {
		t.Fatalf("复数字数行数 = %q，期望 %q", got, "2 chars · 2 lines")
	}
	if got := locale.T("cmpFilesCount", "count", 1); got != "1 file" {
		t.Fatalf("单数文件数 = %q，期望 %q", got, "1 file")
	}
	if got := locale.T("cmpFilesCount", "count", 2); got != "2 files" {
		t.Fatalf("复数文件数 = %q，期望 %q", got, "2 files")
	}
}

func TestComposerEnglish_DynamicKeys(t *testing.T) {
	checkKey := func(key string) {
		t.Helper()
		if got := locale.In("en").T(key); got == "" || got == key {
			t.Errorf("en 缺少文案键 %q", key)
		}
		if got := locale.In("zh-Hans").T(key); got == "" || got == key {
			t.Errorf("zh-Hans 缺少文案键 %q", key)
		}
	}
	for _, key := range slashCommandArgHintKeys {
		checkKey(key)
	}
	for _, key := range artifactTypeLabelKeys {
		checkKey(key)
	}
	for _, tab := range skillScopeTabSpecs {
		checkKey(tab.LabelKey)
	}
	for _, tab := range mentionTabSpecs {
		checkKey(tab.LabelKey)
	}
	for _, step := range composerPRMergeSteps {
		checkKey(step.labelKey)
	}
}
