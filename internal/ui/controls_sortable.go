package mcodeui

import "github.com/egoist/mygo/ui"

type sortablePayload struct {
	Scope, ID string
}

func SortableSource(handle ui.Element, scope, id string) {
	handle.Drag(sortablePayload{Scope: scope, ID: id})
}

// SortableTarget 把 row 登记为同 scope 拖动条目的落点：
// 拖动的条目进入或离开时调用 onOver(draggedID, over)，在 row 上松手时调用 onDrop(draggedID)。
// 拖动的是 targetID 自己（非空时）或别的 scope 时不回调。
func SortableTarget(row ui.Element, scope, targetID string, onOver func(draggedID string, over bool), onDrop func(draggedID string)) {
	if onOver != nil {
		row.OnDragOver(func(p sortablePayload, over bool) {
			if id, ok := sortableAccept(p, scope, targetID); ok {
				onOver(id, over)
			}
		})
	}
	if onDrop != nil {
		row.OnDrop(func(p sortablePayload, _ ui.Point) {
			if id, ok := sortableAccept(p, scope, targetID); ok {
				onDrop(id)
			}
		})
	}
}

func sortableAccept(p sortablePayload, scope, targetID string) (string, bool) {
	if p.Scope != scope || p.ID == "" || (targetID != "" && p.ID == targetID) {
		return "", false
	}
	return p.ID, true
}
