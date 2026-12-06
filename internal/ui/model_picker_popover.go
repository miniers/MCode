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
	btn := ui.ButtonBase().Key(popoverKey+"-button").
		Label(label).
		Style(s.Radius(RadiusXS), s.Padding(Space0, Space2))
	btn.OnClick(func() {
		if ps.openPopoverKey == popoverKey {
			ps.openPopoverKey = ""
		} else {
			ps.openPopoverKey = popoverKey
		}
		st.publish(settingsDomainProviders)
	})
	btn.Children(func() {
		ui.Row().Key(popoverKey+"-button-inner").
			Style(s.Gap(Space1), s.Align(s.Center)).
			Children(func() {
				ui.Icon(IconPlus()).
					Style(s.Width(IconSM), s.Height(IconSM), s.TextColor(ThemeAccent()))
				ui.Text(locale.T("cmpAddModel")).
					Style(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeAccent()))
			})
	})
	return btn
}

// modelPickerCustom 给「添加模型」浮层注入一条「添加自定义模型」入口；零值表示不显示。
type modelPickerCustom struct {
	Candidate func(query string) (id string, ok bool) // 返回 ok=false 时不渲染
	Add       func(id string)                         // 点击后的写入动作
}

type modelPickerPopoverData struct {
	items    []modelPickerItem
	notice   string
	onToggle func(item modelPickerItem, checked bool)
}

// renderModelPickerPopover 保留已挂载的浮层与搜索框，只在目录或搜索词变化时更新列表。
func renderModelPickerPopover(st *SettingsState, ps *modelsPageState, popoverKey string, anchor ui.Element, data func() modelPickerPopoverData, emptyHint string, custom modelPickerCustom) {
	c := ui.Current()
	open := ui.NewSignal(ps.openPopoverKey == popoverKey)
	ui.Watch(func() bool {
		st.domainSignal(settingsDomainProviders).Get()
		return ps.openPopoverKey == popoverKey
	}, func(wantOpen, _ bool) {
		open.Set(wantOpen)
	})
	// 目录的加载与操作结果留在宿主窗口，独立浮窗只订阅快照。
	latest := ui.NewSignalFunc(modelPickerPopoverData{}, nil)
	ui.WatchFunc(data, func(cur, _ modelPickerPopoverData) {
		latest.Set(cur)
	}, nil)
	key := "popover-" + popoverKey
	native := flyoutHostWindow(c) != nil
	background := ThemeSurfacePopover()
	appFlyoutPopover(key, anchor, open, func() {
		if ps.openPopoverKey == popoverKey {
			ps.openPopoverKey = ""
			st.publish(settingsDomainProviders)
		}
	}, appFlyoutProps{Width: 420, Background: &background, DisableScroll: true}, func() {
		query := ps.providerSearchInput(popoverKey)
		notice := ui.NewMemo(func() string { return latest.Get().notice })
		card := ui.Column().Key("model-picker-" + popoverKey)
		if !native {
			card = popoverCard(card)
		}
		card.Style(s.Width(420), s.Padding(Space3), s.Gap(Space3)).
			Children(func() {
				ui.Row().Key("model-picker-search-" + popoverKey).
					Style(s.Width(s.Fill)).
					Children(func() {
						renderProviderModelSearchBox(st, popoverKey, query).Style(s.Width(s.Fill), s.Margin(0))
					})
				if custom.Candidate != nil {
					ui.Dynamic(func() {
						if id, ok := custom.Candidate(strings.TrimSpace(query.Get())); ok {
							label := locale.T("cmpAddCustomModel", "id", id)
							btn := ui.ButtonBase().Key("model-picker-custom-"+popoverKey).
								Label(label).
								Style(
									s.Width(s.Fill), s.Align(s.Start), s.Padding(Space3, Space3),
									s.Radius(RadiusXS), s.Background(s.Transparent),
									s.Hover(s.Background(ThemeHover())),
								)
							btn.OnClick(func() {
								if custom.Add != nil {
									custom.Add(id)
								}
							})
							btn.Children(func() {
								ui.Text(label).
									Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeAccent())) }))
							})
						}
					})
				}
				ui.Show(func() bool { return notice.Get() != "" }, func() {
					ui.Text(notice).
						Style(s.Dynamic(func() s.Attr {
							return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeSecondaryText()), s.Padding(0, Space1))
						}))
				})
				ui.ScrollView().Key(popoverKey+"-scroll").
					Label(popoverKey+"-scroll").
					Style(s.Width(s.Fill), s.MaxHeight(360)).
					Children(func() {
						ui.Column().Key(popoverKey + "-list").Style(s.Width(s.Fill)).Children(func() {
							ui.Dynamic(func() {
								cur := latest.Get()
								renderModelPickerSections(st, ps, popoverKey, cur.items, strings.TrimSpace(query.Get()), emptyHint, cur.onToggle)
							})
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
	for _, sec := range layout.sections {
		section := sec.section
		if layout.byProvider {
			if rendered {
				renderSettingsDivider("model-picker-provider-div-" + section)
			}
			ui.Row().Key("model-picker-provider-"+section).
				Style(s.Align(s.Center), s.Gap(Space2), s.Padding(Space2, Space1, Space1, Space1)).
				Children(func() {
					ui.Box().Style(s.Width(IconSM), s.Height(IconSM), s.NoShrink(true)).Children(func() {
						renderProviderRowIcon(section, IconSM)
					})
					ui.Text(sec.sectionName).
						Style(s.FontSize(uiFont(TypeCaption)), s.FontWeight(600), s.TextColor(ThemeSecondaryText()), s.SingleLine(true))
				})
		}
		rendered = true
		if !layout.byProvider && layout.multi && section != "" {
			ui.Text(section).
				Style(s.FontSize(uiFont(TypeCaption)), s.FontWeight(600), s.TextColor(ThemeSecondaryText()), s.Padding(Space1, Space1, Space0, Space1))
		}
		for _, group := range sec.groups {
			if !layout.byProvider {
				ui.Row().
					Style(s.Align(s.Center), s.Gap(Space2), s.Padding(Space1, Space1, Space0, Space1)).
					Children(func() {
						if key := modelFamilyIconKey(group.title); key != "" {
							ui.Box().Style(s.Width(IconSM), s.Height(IconSM), s.NoShrink(true)).Children(func() {
								renderProviderRowIcon(key, IconSM)
							})
						}
						ui.Text(group.title).
							Style(s.FontSize(uiFont(TypeFootnote)), s.FontWeight(600), s.TextColor(ThemeSecondaryText()))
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
		Style(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeSecondaryText()), s.Padding(Space2, Space1))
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
	checked := ui.NewSignal(item.Checked)
	watchChange(checked.Get, func(on, _ bool) {
		if onToggle != nil {
			onToggle(item, on)
		}
		if ps.openPopoverKey == "" {
			ps.openPopoverKey = popoverKey
		}
		st.publish(settingsDomainProviders)
	})
	ui.Row().Key("row-"+item.Key).
		Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(Space2), s.Padding(Space0, Space1)).
		Children(func() {
			cb := ui.Checkbox(checked, name).Key(item.Key)
			cb.Disabled(item.Disabled)
			if strings.TrimSpace(item.ID) != "" && item.ID != name {
				ui.Text(item.ID).
					Style(s.Dynamic(func() s.Attr {
						return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeSecondaryText()), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
					}))
			}
		})
}
