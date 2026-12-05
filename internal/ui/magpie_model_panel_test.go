package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// magpieTestHasExactText 判断页面是否存在与 want 完全相同的文本。
func magpieTestHasExactText(tt *ui.Tester, want string) bool {
	for _, text := range tt.Texts() {
		if text == want {
			return true
		}
	}
	return false
}

// magpieTestCountExactText 统计页面上与 want 完全相同的文本出现次数。
func magpieTestCountExactText(tt *ui.Tester, want string) int {
	count := 0
	for _, text := range tt.Texts() {
		if text == want {
			count++
		}
	}
	return count
}

// TestMagpieModelPanelFamily 覆盖：模型 ID 到系列名称的推导。
func TestMagpieModelPanelFamily(t *testing.T) {
	cases := []struct {
		id   string
		want string
	}{
		{"auto/claude-opus-5-5", "Claude"},
		{"auto/gpt-6-luna", "GPT"},
		{"auto/glm-5.3-flash", "GLM"},
		{"auto/mimo-v2.6-flash", "MiMo"},
		{"auto/unknown-model", "其他"},
	}
	for _, tc := range cases {
		if got := magpieModelFamily(tc.id); got != tc.want {
			t.Errorf("magpieModelFamily(%q) = %q，想要 %q", tc.id, got, tc.want)
		}
	}
}
