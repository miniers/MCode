package mcodeui

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// hasText 恢复 1.0 之前 HasText 的语义：在文本与无障碍标签里做子串匹配。
func hasText(tt *ui.Tester, s string) bool {
	if _, ok := tt.Find(s); ok {
		return true
	}
	for _, x := range tt.Texts() {
		if strings.Contains(x, s) {
			return true
		}
	}
	if tree := tt.Access(); tree != nil {
		for i := range tree.Nodes {
			n := &tree.Nodes[i]
			if strings.Contains(n.Label, s) || strings.Contains(n.Value, s) {
				return true
			}
		}
	}
	return false
}
