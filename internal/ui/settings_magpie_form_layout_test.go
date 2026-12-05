package mcodeui

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

func TestMagpiePersonaFormLayout(t *testing.T) {
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.endpoints.loaded = true
	st.endpoints.endpoints = []CustomEndpoint{{ID: "gw", Name: "网关", Magpie: true, Enabled: true, PersonaWebURL: "https://example.com"}}
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Gap(Space6)).Children(func() { renderMagpiePersonasSheetBody(st) })
	}, 600, 2000)
	tt.Frame()

	find := func(label string) ui.Rect {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("找不到 %q: %v", label, tt.Texts())
		}
		return r
	}
	card := find("设置卡片 sec-magpie-form-persona")
	address := find(locale.T("setExtEditItem", "name", locale.T("setExtMagpiePersonaWebURLA11y")))
	key := find(locale.T("setExtEditItem", "name", locale.T("setExtMagpiePersonaWebKeyA11y")))
	for name, r := range map[string]ui.Rect{"地址": address, "密钥": key} {
		if r.X < card.X || r.X+r.W > card.X+card.W || r.Y < card.Y || r.Y+r.H > card.Y+card.H {
			t.Errorf("%s 输入框不在卡片内: %+v, 卡片 %+v", name, r, card)
		}
	}
	// 输入框居中于设置行，中心距减去行高（最小行高与控件加内边距取大）得到行间隙。
	rowH := max(settingsRowMinHeight, ControlMD+2*settingsRowPadY)
	gap := (key.Y + key.H/2) - (address.Y + address.H/2) - rowH
	if gap > Hairline+1 || gap < 0 {
		t.Errorf("地址和密钥行间隙 = %v", gap)
	}
	area := find("手动人设列表 JSON")
	if area.W < card.W-2*settingsRowPadX-2 {
		t.Errorf("手动列表宽度 = %v，卡片宽度 = %v", area.W, card.W)
	}
	rules := find("已在 magpie 部署 persona-rules")
	if rules.X+rules.W > card.X+card.W {
		t.Errorf("人设规则超出卡片: %+v, 卡片 %+v", rules, card)
	}
}
