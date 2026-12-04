package mcodeui

import "github.com/egoist/mygo/ui"

// containScroll 让 el 这层滚动容器在滚到内容边界后不再把滚轮交给外层，
// 等价于 CSS 的 overscroll-behavior: contain。
//
// mygo 会先把滚动事件交给 OnScroll 处理器，处理器返回 true 就终止传递，
// 滚动容器也都不再动。这里只在「已经到头」时吃掉滚轮，其余情况返回 false，
// 让容器自己滚动；指针、点击与悬停不走这条路径，照常工作。
// s 为 nil 时原样返回，调用方无法跟踪滚动位置。
func containScroll(el ui.Element, s *ui.ScrollState) ui.Element {
	if s == nil {
		return el
	}
	el = el.TrackScroll(s)
	return el.OnScroll(func(ev ui.ScrollEvent) bool {
		// 按住 Shift 且没有横向分量时，mygo 会把滚轮转成横向滚动，交给容器处理。
		if ev.Mods&ui.Shift != 0 && ev.DX == 0 {
			return false
		}
		// 内容没有溢出时没有可滚的边界，照常交给外层。
		maxY := s.MaxY()
		if ev.DY == 0 || maxY <= 0 {
			return false
		}
		// 正的 DY 表示向下滚（看后面的内容）：已经到底就拦住，返回负值则相反。
		y := s.Y()
		if ev.DY > 0 && y >= maxY-0.5 {
			return true
		}
		if ev.DY < 0 && y <= 0.5 {
			return true
		}
		return false
	})
}
