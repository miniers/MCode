package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

func TestSettingsCoreEnglish_AppearancePage(t *testing.T) {
	useTestLocale(t, "en")
	t.Cleanup(func() { setActiveTheme(config.AppearanceConfig{}) })

	st := NewSettingsState(settingsTestDir(t), nil, newChatState(NewFakeClient()))
	st.currentPage = "appearance"
	tt := ui.NewTester(func() { renderSettingsDetail(st) }, 1000, 3000)

	for _, want := range []string{
		"Appearance",
		"Theme & Layout",
		"Fonts",
		"Language",
		"Theme",
		"Edit Themes",
		"Interface Density",
		"Content Width",
		"Proportional Width",
		"Compact Sidebar",
		"Project Icons",
		"Motion",
		"Code Font",
		"System",
		"Light",
		"Dark",
		"Colorful Light",
		"Colorful Dark",
		"Comfortable",
		"Compact",
		"Standard",
		"Wide",
		"Proportional",
		"Reset Page to Defaults",
	} {
		if !hasText(tt, want) {
			t.Fatalf("英文外观页缺少 %q: %v", want, tt.Texts())
		}
	}

	for _, unwanted := range []string{
		"外观",
		"主题与排版",
		"字体",
		"语言",
		"主题",
		"编辑主题",
		"跟随系统",
		"浅色",
		"深色",
		"多彩浅色",
		"多彩深色",
		"界面密度",
		"舒适",
		"紧凑",
		"内容宽度",
		"标准",
		"宽",
		"按比例",
		"比例宽度",
		"紧凑侧边栏",
		"项目图标",
		"动效",
		"代码字体",
		"系统默认",
		"恢复本页默认",
	} {
		if hasText(tt, unwanted) {
			t.Fatalf("英文外观页不应出现中文 %q: %v", unwanted, tt.Texts())
		}
	}
}

func TestSettingsCoreEnglish_BilingualSearch(t *testing.T) {
	hasMotionHit := func(hits []settingsItemHit, wantTitle string) bool {
		for _, h := range hits {
			if h.Item.ID == "row-motion" && h.Item.Page == "appearance" && h.Item.Title == wantTitle {
				return true
			}
		}
		return false
	}

	t.Run("zh-Hans search motion", func(t *testing.T) {
		useTestLocale(t, "zh-Hans")
		hits := matchSettingsItems("motion")
		if !hasMotionHit(hits, "动效") {
			t.Fatalf("中文界面搜 \"motion\" 未命中 row-motion: %+v", hits)
		}
	})

	t.Run("en search 动效", func(t *testing.T) {
		useTestLocale(t, "en")
		hits := matchSettingsItems("动效")
		if !hasMotionHit(hits, "Motion") {
			t.Fatalf("英文界面搜「动效」未命中 row-motion: %+v", hits)
		}
	})
}

func TestSettingsCoreEnglish_SettingHints(t *testing.T) {
	checkMap := func(name string, m map[string]string) {
		t.Helper()
		for rowID, msgKey := range m {
			zh := locale.In("zh-Hans").T(msgKey)
			en := locale.In("en").T(msgKey)
			if zh == "" || zh == msgKey {
				t.Errorf("%s[%q] 缺少中文文案 (%q)", name, rowID, msgKey)
			}
			if en == "" || en == msgKey {
				t.Errorf("%s[%q] 缺少英文文案 (%q)", name, rowID, msgKey)
			}
			if en == zh {
				t.Errorf("%s[%q] 英文文案与中文相同 (%q): %q", name, rowID, msgKey, en)
			}
		}
	}
	checkMap("settingHints", settingHints)
	checkMap("settingHintKeys", settingHintKeys)
	checkMap("settingHintPrefixKeys", settingHintPrefixKeys)
	checkMap("settingHintSuffixKeys", settingHintSuffixKeys)

	useTestLocale(t, "en")
	if got := settingHint("row-motion"); got != locale.In("en").T(settingHints["row-motion"]) {
		t.Fatalf("英文下 settingHint(row-motion) = %q", got)
	}
}

func TestSettingsCoreEnglish_DynamicMessageKeys(t *testing.T) {
	checkKey := func(source, key string) {
		t.Helper()
		if key == "" {
			return
		}
		zh := locale.In("zh-Hans").T(key)
		en := locale.In("en").T(key)
		if zh == "" || zh == key {
			t.Errorf("%s 键 %q 缺少 zh-Hans 文案", source, key)
		}
		if en == "" || en == key {
			t.Errorf("%s 键 %q 缺少 en 文案", source, key)
		}
	}

	for _, p := range settingsPages() {
		checkKey("settingsPages.titleKey", p.titleKey)
		checkKey("settingsPages.groupKey", p.groupKey)
	}
	for _, it := range settingsLegacyItemDefs {
		checkKey("settingsLegacyItemDefs.TitleKey", it.TitleKey)
		checkKey("settingsLegacyItemDefs.SectionKey", it.SectionKey)
		for _, ak := range it.AliasKeys {
			checkKey("settingsLegacyItemDefs.AliasKeys", ak)
		}
	}
	for _, sec := range colorSections {
		checkKey("colorSections.titleKey", sec.titleKey)
	}
	for _, k := range themeColorTitleKeys {
		checkKey("themeColorTitleKeys", k)
	}
	for _, k := range themeFontTitleKeys {
		checkKey("themeFontTitleKeys", k)
	}
}
