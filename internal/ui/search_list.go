package mcodeui

import (
	"slices"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// searchListItem 是 searchList 中的单条可选项。
type searchListItem struct {
	ID       string
	Title    string
	Trailing string // Trailing 是行右侧的次要文字（如相对时间），为空则不画
	Checked  bool
}

// searchListState 保存搜索列表的查询词、选中行与是否要把选中行滚进视野。
// 零值可用：信号在第一次使用时创建。
type searchListState struct {
	once     sync.Once
	query    *ui.Signal[string]
	selected *ui.Signal[int]
	scroll   *ui.Signal[bool]
}

func (st *searchListState) init() {
	st.once.Do(func() {
		st.query = ui.NewSignal("")
		st.selected = ui.NewSignal(0)
		st.scroll = ui.NewSignal(false)
	})
}

// reset 清空搜索列表的所有交互状态。
func (st *searchListState) reset() {
	st.init()
	st.query.Set("")
	st.selected.Set(0)
	st.scroll.Set(false)
}

// searchListProps 配置 searchList 的文案、数据源、状态与回调。
type searchListProps struct {
	Key         string
	Label       string
	Placeholder string
	Empty       string
	Items       []searchListItem
	State       *searchListState
	Disabled    bool
	MaxHeight   float32
	OnSelect    func(id string)
	OnDismiss   func()
}

// searchList 渲染浮层卡片内部的搜索框与可键盘/指针导航的滚动列表。
// Items 按构建时的值生成；状态都在 State 的信号里，输入、键盘与指针只改信号。
func searchList(p searchListProps) {
	st := p.State
	if st == nil {
		return
	}
	st.init()

	filtered := ui.NewMemoFunc(func() []searchListItem {
		query := st.query.Get()
		out := make([]searchListItem, 0, len(p.Items))
		for _, item := range p.Items {
			if branchMatches(item.Title, query) {
				out = append(out, item)
			}
		}
		return out
	}, slices.Equal[[]searchListItem])
	// selected 是越界时回到 0 的选中行下标。
	selected := ui.NewMemo(func() int {
		if i := st.selected.Get(); i >= 0 && i < len(filtered.Get()) {
			return i
		}
		return 0
	})

	// TODO(mygo 1.0): 等待 controls_input.go 迁移：TextFieldProps.Value 改为 *ui.Signal[string] 后直接传 st.query
	query := st.query.Peek()
	SearchField(TextFieldProps{
		Key:         p.Key + "-search",
		Value:       &query,
		Label:       p.Label,
		Placeholder: p.Placeholder,
		FillWidth:   true,
		AutoFocus:   true,
		OnChange: func(v string) {
			st.query.Set(v)
			st.selected.Set(0)
			st.scroll.Set(false)
		},
		OnKeyDown: func(k ui.TextKey) bool {
			switch k.Key {
			case ui.KeyEscape:
				if p.OnDismiss != nil {
					p.OnDismiss()
				}
				return true
			case ui.KeyUp:
				st.selected.Set(max(0, selected.Peek()-1))
				st.scroll.Set(true)
				return true
			case ui.KeyDown:
				if n := len(filtered.Peek()); n > 0 {
					st.selected.Set(min(selected.Peek()+1, n-1))
				}
				st.scroll.Set(true)
				return true
			case ui.KeyEnter:
				if items := filtered.Peek(); len(items) > 0 && !p.Disabled && p.OnSelect != nil {
					p.OnSelect(items[selected.Peek()].ID)
				}
				return true
			}
			return false
		},
	})

	maxHeight := p.MaxHeight
	if maxHeight <= 0 {
		maxHeight = 360
	}
	ui.ScrollView().Key(p.Key + "-scroll").Style(ui.Style{Width: s.Fill, MaxHeight: s.Px(maxHeight)}).Children(func() {
		ui.Column().Key(p.Key + "-list").Style(ui.Style{Width: s.Fill}).Children(func() {
			ui.Show(func() bool { return len(filtered.Get()) == 0 }, func() {
				ui.Row().Key(p.Key + "-empty").Style(ui.Style{Width: s.Fill, Padding: s.Pad(Space2, Space3)}).Children(func() {
					ui.Text(p.Empty).
						Style(func() ui.Style {
							return ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText(), MaxLines: 1}
						})
				})
			})
			ui.For(filtered, func(entry searchListItem) string { return entry.ID }, func(entry searchListItem) {
				highlighted := func() bool {
					items := filtered.Get()
					i := selected.Get()
					return i < len(items) && items[i].ID == entry.ID
				}
				item := menuRow(menuRowProps{
					Key:         p.Key + "-item-" + entry.ID,
					Title:       entry.Title,
					Trailing:    entry.Trailing,
					Checked:     entry.Checked,
					Disabled:    p.Disabled,
					Highlighted: highlighted,
					OnClick: func() {
						if p.OnSelect != nil {
							p.OnSelect(entry.ID)
						}
					},
				})
				// 只在指针实际移动时按悬停切换选中，静止悬停在滚动或键盘导航时不会抢回选中。
				item.OnPointerMove(func(_, _ float32) {
					if p.Disabled || highlighted() {
						return
					}
					for i, it := range filtered.Peek() {
						if it.ID == entry.ID {
							st.selected.Set(i)
							st.scroll.Set(false)
							return
						}
					}
				})
				ui.Watch(func() bool { return highlighted() && st.scroll.Get() }, func(on, _ bool) {
					if on {
						item.ScrollIntoView(ui.ScrollIntoViewOptions{})
					}
				})
			})
		})
	})
}
