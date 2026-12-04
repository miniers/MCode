package mcodeui

import (
	"sort"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// modelPickerItem 是通用模型选择浮层里的一行。Section 为分段名，可空；
// 未指定 ProviderID 时只有出现多个不同分段才渲染段头。Detail 只参与搜索匹配，不单独展示。
type modelPickerItem struct {
	Section string
	// ProviderID 非空时按供应商分组，组头显示供应商图标和 Section 文字，组内不再显示模型系列小标题。
	ProviderID string
	Key        string
	Name       string
	ID         string
	Detail     string
	Checked    bool
	Disabled   bool
}

// modelPickerGroup 是同一模型系列下的一组选择行，组内保持传入顺序。
type modelPickerGroup struct {
	title string
	items []modelPickerItem
}

// renderModelPickerAddButton 渲染模型区的「添加模型」按钮，返回按钮元素作为浮层锚点。
// label 是按钮的无障碍名称，可见文字仍是「添加模型」。
func renderModelPickerAddButton(st *SettingsState, ps *modelsPageState, popoverKey, label string) ui.Element {
	btn := ui.ButtonBase().Key(popoverKey + "-button").
		Label(label).
		Style(ui.Style{Radius: RadiusXS, Padding: s.Pad(
			Space0, Space2)})
	btn.OnClick(func() {
		if ps.openPopoverKey == popoverKey {
			ps.openPopoverKey = ""
		} else {
			ps.openPopoverKey = popoverKey
		}
		st.invalidate()
	})
	btn.Children(func() {
		ui.Row().Key(popoverKey + "-button-inner").
			Style(ui.Style{Gap: Space1, Align: s.Center}).
			Children(func() {
				ui.Icon(IconPlus()).
					Style(ui.Style{Width: 14, Height: 14, TextColor: ThemeAccent()})
				ui.Text(locale.T("cmpAddModel")).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeAccent()})
			})
	})
	return btn
}

// modelPickerCustom 给「添加模型」浮层注入一条「添加自定义模型」入口；零值表示不显示。
type modelPickerCustom struct {
	Candidate func(query string) (id string, ok bool) // 返回 ok=false 时不渲染
	Add       func(id string)                         // 点击后的写入动作
}

// renderModelPickerPopover 渲染通用模型选择浮层：搜索、分段、按系列分组、勾选切换。
func renderModelPickerPopover(st *SettingsState, ps *modelsPageState, popoverKey string, anchor ui.Element, items []modelPickerItem, emptyHint string, onToggle func(item modelPickerItem, checked bool), custom modelPickerCustom) {
	renderModelPickerPopoverWithNotice(st, ps, popoverKey, anchor, items, emptyHint, "", onToggle, custom)
}

// renderModelPickerPopoverWithNotice 与 renderModelPickerPopover 相同，额外在列表上方
// 显示一条提示（例如模型数量已达上限）。
func renderModelPickerPopoverWithNotice(st *SettingsState, ps *modelsPageState, popoverKey string, anchor ui.Element, items []modelPickerItem, emptyHint, notice string, onToggle func(item modelPickerItem, checked bool), custom modelPickerCustom) {
	c := ui.Current()
	open := ps.openPopoverKey == popoverKey
	key := "popover-" + popoverKey
	// TODO(mygo 1.0): c.Services is not in 1.0's *ui.Context
	host := c.Services()
	native := flyoutHostWindow(host) != nil
	background := ThemeSurfacePopover()
	appFlyoutPopover(key, anchor, &open, func() {
		if ps.openPopoverKey == popoverKey {
			ps.openPopoverKey = ""
		}
	}, appFlyoutProps{Width: 420, Background: &background}, func() {
		query := ps.providerSearchInput(popoverKey)
		card := ui.Column().Key("model-picker-" + popoverKey).Style(ui.Style{Width: 420, Padding: s.Pad(Space3), Gap: Space3})
		if !native {
			card = popoverCard(card)
		}
		card.
			Children(func() {
				ui.Row().Key("model-picker-search-" + popoverKey).
					Style(ui.Style{Width: s.Fill}).
					Children(func() {
						renderProviderModelSearchBox(st, popoverKey, query).Style(ui.Style{Width: s.Fill})
					})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if custom.Candidate != nil {
					if id, ok := custom.Candidate(strings.TrimSpace(*query)); ok {
						label := locale.T("cmpAddCustomModel", "id", id)
						btn := ui.ButtonBase().Key("model-picker-custom-" + popoverKey).
							Label(label).
							Style(ui.Style{Width: s.Fill, Align: s.Start, Padding: s.Pad(

								Space3, Space3), Radius: RadiusXS})
						// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
						if btn.Hovered() {
							// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							btn.Background(ThemeHover())
						}
						btn.OnClick(func() {
							if custom.Add != nil {
								custom.Add(id)
							}
						})
						btn.Children(func() {
							ui.Text(label).
								Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeAccent()})
						})
					}
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if notice != "" {
					ui.Text(notice).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), Padding: s.Pad(

							0, Space1)})
				}
				ui.ScrollView().Key(popoverKey + "-scroll").
					Label(popoverKey + "-scroll").
					Style(ui.Style{Width: s.Fill, MaxHeight: 360}).
					Children(func() {
						ui.Column().Key(popoverKey + "-list").Style(ui.Style{Width: s.Fill}).Children(func() {
							renderModelPickerSections(st, ps, popoverKey, items, strings.TrimSpace(*query), emptyHint, onToggle)
						})
					})
			})
	})
}

type modelPickerSectionGroup struct {
	section     string
	sectionName string
	groups      []*modelPickerGroup
}

type modelPickerSortedSections struct {
	byProvider bool
	multi      bool
	sections   []modelPickerSectionGroup
}

type modelPickerCacheEntry struct {
	fp    fpHash
	count int
	query string
	res   modelPickerSortedSections
}

var (
	modelPickerCacheMu        sync.Mutex
	modelPickerCache          = make(map[string]modelPickerCacheEntry)
	modelPickerCacheSortCount int64
)

func clearModelPickerCache() {
	modelPickerCacheMu.Lock()
	modelPickerCache = make(map[string]modelPickerCacheEntry)
	modelPickerCacheSortCount = 0
	modelPickerCacheMu.Unlock()
}

func modelPickerItemsFingerprint(popoverKey string, items []modelPickerItem, query string) fpHash {
	h := newFPHash()
	h.str(popoverKey)
	h.str(query)
	h.int(len(items))
	for _, item := range items {
		h.str(item.Section)
		h.str(item.ProviderID)
		h.str(item.Key)
		h.str(item.Name)
		h.str(item.ID)
		h.str(item.Detail)
		h.bool(item.Checked)
		h.bool(item.Disabled)
	}
	return h
}

func getSortedModelPickerSections(popoverKey string, items []modelPickerItem, query string) modelPickerSortedSections {
	fp := modelPickerItemsFingerprint(popoverKey, items, query)
	modelPickerCacheMu.Lock()
	if entry, ok := modelPickerCache[popoverKey]; ok && entry.fp == fp && entry.count == len(items) && entry.query == query {
		res := entry.res
		modelPickerCacheMu.Unlock()
		return res
	}
	modelPickerCacheMu.Unlock()

	byProvider := false
	for _, item := range items {
		if item.ProviderID != "" {
			byProvider = true
			break
		}
	}
	var sections []string
	bySection := make(map[string][]modelPickerItem, 4)
	sectionNames := make(map[string]string, 4)
	for _, item := range items {
		section := item.Section
		if byProvider {
			section = item.ProviderID
			if _, ok := sectionNames[section]; !ok {
				name := item.Section
				if name == "" {
					name = section
				}
				sectionNames[section] = name
				sections = append(sections, section)
			}
		}
		if query != "" && !modelMatchesQuery(item.Name, item.ID, item.Detail, query) {
			continue
		}
		if !byProvider {
			if _, ok := bySection[section]; !ok {
				sections = append(sections, section)
			}
		}
		bySection[section] = append(bySection[section], item)
	}

	res := modelPickerSortedSections{
		byProvider: byProvider,
		multi:      len(sections) > 1,
		sections:   make([]modelPickerSectionGroup, 0, len(sections)),
	}
	for _, section := range sections {
		list := bySection[section]
		if len(list) == 0 {
			continue
		}
		// 段内按模型系列归组，组的排序沿用 Magpie 面板的规则。
		var groups []*modelPickerGroup
		byTitle := make(map[string]*modelPickerGroup, 8)
		for _, item := range list {
			title := magpieModelFamily(item.ID)
			group := byTitle[title]
			if group == nil {
				group = &modelPickerGroup{title: title}
				byTitle[title] = group
				groups = append(groups, group)
			}
			group.items = append(group.items, item)
		}
		sort.SliceStable(groups, func(i, j int) bool {
			ri, rj := magpieModelFamilyRank(groups[i].title), magpieModelFamilyRank(groups[j].title)
			if ri != rj {
				return ri < rj
			}
			return groups[i].title < groups[j].title
		})
		res.sections = append(res.sections, modelPickerSectionGroup{
			section:     section,
			sectionName: sectionNames[section],
			groups:      groups,
		})
	}

	modelPickerCacheMu.Lock()
	if len(modelPickerCache) >= 32 {
		modelPickerCache = make(map[string]modelPickerCacheEntry)
	}
	modelPickerCache[popoverKey] = modelPickerCacheEntry{fp: fp, count: len(items), query: query, res: res}
	modelPickerCacheSortCount++
	modelPickerCacheMu.Unlock()
	return res
}

// renderModelPickerSections 按供应商或分段和模型系列渲染选择行；搜索词为空时展示全部。
func renderModelPickerSections(st *SettingsState, ps *modelsPageState, popoverKey string, items []modelPickerItem, query, emptyHint string, onToggle func(item modelPickerItem, checked bool)) {
	layout := getSortedModelPickerSections(popoverKey, items, query)

	rendered := false
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, sec := range layout.sections {
		section := sec.section
		if layout.byProvider {
			if rendered {
				renderSettingsDivider("model-picker-provider-div-" + section)
			}
			ui.Row().Key("model-picker-provider-" + section).
				Style(ui.Style{Align: s.Center, Gap: Space2, Padding: s.Pad(

					Space2, Space1, Space1, Space1)}).
				Children(func() {
					ui.Box().Style(ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), NoShrink: true}).Children(func() {
						renderProviderRowIcon(section, IconSM)
					})
					ui.Text(sec.sectionName).
						Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: 600, TextColor: ThemeSecondaryText(), MaxLines: 1})
				})
		}
		rendered = true
		if !layout.byProvider && layout.multi && section != "" {
			ui.Text(section).
				Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: 600, TextColor: ThemeSecondaryText(), Padding: s.Pad(

					Space1, Space1, Space0, Space1)})
		}
		for _, group := range sec.groups {
			if !layout.byProvider {
				ui.Row().
					Style(ui.Style{Align: s.Center, Gap: Space2, Padding: s.Pad(

						Space1, Space1, Space0, Space1)}).
					Children(func() {
						if key := modelFamilyIconKey(group.title); key != "" {
							ui.Box().Style(ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), NoShrink: true}).Children(func() {
								renderProviderRowIcon(key, IconSM)
							})
						}
						ui.Text(group.title).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 600, TextColor: ThemeSecondaryText()})
					})
			}
			for _, item := range group.items {
				renderModelPickerRow(st, ps, popoverKey, item, onToggle)
			}
		}
	}
	if rendered {
		return
	}
	text := locale.T("cmpNoMatchingModel")
	if query == "" {
		text = emptyHint
	}
	ui.Text(text).
		Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), Padding: s.Pad(

			Space2, Space1)})
}

func modelFamilyIconKey(title string) string {
	switch title {
	case "Claude":
		return "claude"
	case "GPT":
		return "codex"
	case "GLM":
		return "zai"
	case "DeepSeek":
		return "deepseek"
	case "Grok":
		return "grok"
	default:
		return ""
	}
}

// renderModelPickerRow 渲染单个可勾选的模型行。
func renderModelPickerRow(st *SettingsState, ps *modelsPageState, popoverKey string, item modelPickerItem, onToggle func(item modelPickerItem, checked bool)) {
	name := strings.TrimSpace(item.Name)
	if name == "" {
		name = item.ID
	}
	checked := item.Checked
	ui.Row().Key("row-" + item.Key).
		Style(ui.Style{Width: s.Fill, Align: s.Center, Gap: Space2, Padding: s.Pad(

			Space0, Space1)}).
		Children(func() {
			// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep checked in a *ui.Signal and pass it
			cb := ui.Checkbox(&checked, name).Key(item.Key)
			cb.Disabled(item.Disabled)
			// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
			if cb.Changed() {
				if onToggle != nil {
					onToggle(item, checked)
				}
				if ps.openPopoverKey == "" {
					ps.openPopoverKey = popoverKey
				}
				st.invalidate()
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if strings.TrimSpace(item.ID) != "" && item.ID != name {
				// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				ui.Text(item.ID).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: s.Px(

						0)}).Shrink(1)

			}
		})
}
