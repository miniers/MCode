package mcodeui

import (
	"context"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/agentconf"
	"mcode/internal/locale"
	"mcode/internal/mcp"
)

// mcpCatalogUIState 维护「预设」分区的交互状态：搜索关键词、当前展开填表的条目与用户已填的值。
// values 以「条目ID.字段名」为键保存字符串指针，保证多次重绘后输入框绑定同一个地址；
// plan 缓存当前搜索词与服务列表下的分组结果，只在两者之一变化时重建。
type mcpCatalogUIState struct {
	mu sync.Mutex

	search    string
	openEntry string
	dirty     bool
	values    map[string]*string
	errs      map[string]string
	plan      *mcpCatalogPlan
}

func getMCPCatalogUIState(st *SettingsState) *mcpCatalogUIState {
	if st == nil {
		return &mcpCatalogUIState{
			values: make(map[string]*string),
			errs:   make(map[string]string),
		}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.mcpCatalogPage == nil {
		st.mcpCatalogPage = &mcpCatalogUIState{
			values: make(map[string]*string),
			errs:   make(map[string]string),
		}
	}
	return st.mcpCatalogPage
}

// valuePtrLocked 返回某字段的输入值指针，首次使用时按字段默认值预填；调用方需持有锁。
func (s *mcpCatalogUIState) valuePtrLocked(entryID, fieldKey, def string) *string {
	key := entryID + "." + fieldKey
	ptr, ok := s.values[key]
	if !ok {
		val := def
		ptr = &val
		s.values[key] = ptr
	}
	return ptr
}

// mcpCatalogNormalizeName 归一化服务名，用于判断某预设是否已安装。
func mcpCatalogNormalizeName(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	n = strings.ReplaceAll(n, "_", "-")
	return strings.ReplaceAll(n, " ", "-")
}

// mcpCatalogOptions 构造写配置用的 Options，与自定义服务表单保持一致。
func mcpCatalogOptions(st *SettingsState) agentconf.Options {
	if st == nil {
		home, _ := os.UserHomeDir()
		return agentconf.Options{Home: home}
	}
	return st.agentConfWriteOptions()
}

// renderMCPCatalogSection 渲染「预设」分区：搜索框 + 按分类分组的可一键添加服务卡片。
func renderMCPCatalogBody(st *SettingsState) {
	catSt := getMCPCatalogUIState(st)
	uiSt := getMCPUIState(st)

	rowKey := "row-mcp-catalog-search"
	searchTitle := locale.T("setExtMcpSearchPresets")
	renderSettingRow(rowKey, searchTitle, func() {
		textFunc(
			func(*SettingsState) (string, bool) {
				catSt.mu.Lock()
				defer catSt.mu.Unlock()
				return catSt.search, false
			},
			func(st *SettingsState, text string) {
				catSt.mu.Lock()
				catSt.search = text
				catSt.mu.Unlock()
				st.publish(settingsDomainMCP)
			},
			locale.T("setExtMcpSearchPlaceholder"),
		).withWidth(settingsTextFieldWidth).render(st, setting{ID: rowKey, Title: searchTitle})
	})

	ui.Dynamic(func() {
		st.domainSignal(settingsDomainMCP).Get()
		snap := mcpPageSnapshot(st)
		servers, client := snap.servers, snap.client

		// 分组、搜索与已安装判定全部走缓存计划，仅在相关状态变更时重算。
		catSt.mu.Lock()
		plan := catSt.planLocked(catSt.search, servers)
		catSt.mu.Unlock()

		mcpCatalogPageLoad(st, uiSt, plan, client)

		for _, group := range plan.groups {
			renderSettingsDivider("div-mcp-catalog-cat-" + group.category)
			ui.Row().Key("row-mcp-catalog-cat-" + group.category).
				Style(style.Padding(Space1, Space5)).
				Children(func() {
					ui.Text(group.category).
						Style(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(600), style.TextColor(ThemeSecondaryText()))
				})

			for i, row := range group.rows {
				if i > 0 {
					renderSettingsDivider("div-mcp-catalog-" + group.category + "-" + strconv.Itoa(i))
				}
				renderMCPCatalogCard(st, catSt, uiSt, row, client)
			}
		}

		if len(plan.groups) == 0 {
			renderSettingsDivider("div-mcp-catalog-empty-sep")
			ui.Row().Key("mcp-catalog-empty").
				Style(style.Padding(Space5, Space5)).
				Children(func() {
					ui.Text(locale.T("setExtMcpNoMatchingPresets")).
						Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeSecondaryText()))
				})
		}
	})
}

// renderMCPCatalogCard 渲染单条预设卡片：名称、厂商、说明、示例工具、文档/密钥链接与添加表单。
// 已安装的条目在右侧展示连接状态与工具数，并允许手动重新检测。
func renderMCPCatalogCard(
	st *SettingsState,
	catSt *mcpCatalogUIState,
	uiSt *mcpPageUIState,
	row mcpCatalogRow,
	client Client,
) {
	c := ui.Current()
	st.bindUI(c)
	entryVal := row.view.entry
	key := row.view.key

	isOpenFn := func() bool {
		st.domainSignal(settingsDomainMCP).Get()
		catSt.mu.Lock()
		defer catSt.mu.Unlock()
		return catSt.openEntry == entryVal.ID
	}
	errMsgFn := func() string {
		st.domainSignal(settingsDomainMCP).Get()
		catSt.mu.Lock()
		defer catSt.mu.Unlock()
		return catSt.errs[entryVal.ID]
	}

	// 已安装时汇总连接状态（必要时触发首次自动探测）
	var (
		statusLabel string
		statusColor style.Color
		probeErr    string
		canReprobe  bool
	)
	saved := row.saved
	installed := row.installed && saved.Name != ""
	if installed {
		statusLabel, statusColor, probeErr, canReprobe = resolveMCPCatalogStatus(st, uiSt, saved, client)
	}

	pressed := motionPressScale(true)
	ui.Column().Key(key).
		Style(style.Padding(settingsRowPadY, settingsRowPadX), style.Gap(Space1)).
		Children(func() {
			ui.Row().Key(key+"-header").
				Style(style.Align(style.Center), style.Gap(Space3)).
				Children(func() {
					ui.Text(entryVal.Name).
						Style(style.FontSize(uiFont(TypeProse)), style.FontWeight(500), style.TextColor(ThemePrimaryText()), style.SingleLine(true))

					renderBadge(key+"-badge-vendor", entryVal.Vendor)

					ui.Spacer()

					if installed {
						renderMCPCatalogStatusBadge(key+"-badge-status", statusLabel, statusColor)

						if canReprobe {
							reprobeBtn := ui.ButtonBase().Key(key + "-btn-reprobe").
								Style(style.Dynamic(func() style.Attr {
									return style.Of(
										style.Radius(RadiusSM), style.Padding(Space0, Space3),
										style.Hover(style.Background(ThemeHover())),
										style.Pressed(pressed), motionPressScale(false),
									)
								}))
							reprobeBtn.OnClick(func() {
								resetMCPToolProbe(uiSt, mcp.EndpointKey(saved.Agent, saved.Scope, saved.Name))
								startMCPToolProbe(st, uiSt, saved)
								st.publish(settingsDomainMCP)
							})
							reprobeBtn.Children(func() {
								ui.Text(locale.T("setExtMcpReprobe")).
									Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))
							})
						}
						return
					}

					addBtn := ui.ButtonBase().Key(key + "-btn-add").
						Style(style.Dynamic(func() style.Attr {
							return style.Of(
								style.Radius(RadiusSM), style.Padding(settingsBadgePadY, settingsCompactPadX),
								style.Background(ThemeOverlay(0.06)),
								style.Hover(style.Background(ThemeHover())),
								style.Pressed(pressed), motionPressScale(false),
							)
						}))
					addBtn.OnClick(func() {
						if len(entryVal.Fields) == 0 {
							addMCPCatalogEntry(st, catSt, entryVal, client)
						} else {
							catSt.mu.Lock()
							if catSt.openEntry == entryVal.ID {
								catSt.openEntry = ""
							} else {
								catSt.openEntry = entryVal.ID
							}
							delete(catSt.errs, entryVal.ID)
							catSt.mu.Unlock()
							st.publish(settingsDomainMCP)
						}
					})
					addBtn.Children(func() {
						ui.Text(func() string {
							if len(entryVal.Fields) > 0 && isOpenFn() {
								return locale.T("setExtCollapse")
							}
							return locale.T("commonAdd")
						}).Style(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(500), style.TextColor(ThemeAccent()))
					})
				})

			ui.Text(entryVal.Summary).
				Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.MaxLines(2))

			// 探测失败时在卡片内补充一行错误详情，过长截断
			if installed && probeErr != "" {
				ui.Text(probeErr).
					Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()), style.SingleLine(true))
			}

			if len(entryVal.SampleTools) > 0 {
				ui.Text(locale.T("setExtMcpSampleTools", "tools", strings.Join(entryVal.SampleTools, locale.T("setExtListSep")))).
					Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText().Alpha(0.8)), style.SingleLine(true))
			}

			if entryVal.DocsURL != "" || entryVal.KeysURL != "" {
				ui.Row().Key(key+"-links").
					Style(style.Align(style.Center), style.Gap(Space4), style.Margin(Space0, 0, 0, 0)).
					Children(func() {
						if entryVal.DocsURL != "" {
							docsBtn := ui.ButtonBase().Key(key + "-btn-docs").
								Style(style.Dynamic(func() style.Attr {
									return style.Of(
										style.Radius(RadiusSM), style.Padding(Space0, Space2),
										style.Hover(style.Background(ThemeHover())),
										style.Pressed(pressed), motionPressScale(false),
									)
								}))
							docsBtn.OnClick(func() {
								c.OpenURL(entryVal.DocsURL)
							})
							docsBtn.Children(func() {
								ui.Text(locale.T("setExtDocs")).
									Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
							})
						}
						if entryVal.KeysURL != "" {
							keysBtn := ui.ButtonBase().Key(key + "-btn-keys").
								Style(style.Dynamic(func() style.Attr {
									return style.Of(
										style.Radius(RadiusSM), style.Padding(Space0, Space2),
										style.Hover(style.Background(ThemeHover())),
										style.Pressed(pressed), motionPressScale(false),
									)
								}))
							keysBtn.OnClick(func() {
								c.OpenURL(entryVal.KeysURL)
							})
							keysBtn.Children(func() {
								ui.Text(locale.T("setExtGetKey")).
									Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeAccent()))
							})
						}
					})
			}

			motionUnfoldBody(key+"-form-unfold", func() bool {
				return isOpenFn() && len(entryVal.Fields) > 0
			}, func() {
				ui.Column().Key(key+"-form").
					Style(style.Padding(settingsCompactPadX, Space4), style.Margin(Space1, 0, 0, 0), style.Radius(RadiusSM), style.Gap(Space3), style.Background(ThemeOverlay(0.04))).
					Children(func() {
						for _, field := range entryVal.Fields {
							fieldVal := field
							renderStackedSettingRow(key+"-row-"+fieldVal.Key, fieldVal.Label, func() {
								get := func(*SettingsState) (string, bool) {
									catSt.mu.Lock()
									defer catSt.mu.Unlock()
									return *catSt.valuePtrLocked(entryVal.ID, fieldVal.Key, fieldVal.Default), false
								}
								set := func(_ *SettingsState, text string) {
									catSt.mu.Lock()
									ptr := catSt.valuePtrLocked(entryVal.ID, fieldVal.Key, fieldVal.Default)
									if *ptr != text {
										*ptr = text
										catSt.dirty = true
									}
									catSt.mu.Unlock()
								}
								ctl := textFunc(get, set, fieldVal.Placeholder)
								if fieldVal.Kind == agentconf.MCPCatalogFieldSecret {
									ctl = ctl.withSecret()
								}
								ctl.render(st, setting{ID: key + "-row-" + fieldVal.Key, Title: fieldVal.Label})
							})

							if fieldVal.Help != "" {
								ui.Text(fieldVal.Help).
									Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText().Alpha(0.8)))
							}
						}

						ui.Show(func() bool { return errMsgFn() != "" }, func() {
							ui.Text(errMsgFn).
								Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()))
						})

						ui.Row().Key(key+"-actions").
							Style(style.Align(style.Center), style.Gap(settingsCompactPadX), style.Margin(Space0, 0, 0, 0)).
							Children(func() {
								saveBtn := ui.ButtonBase().Key(key + "-btn-save").
									Style(style.Dynamic(func() style.Attr {
										return style.Of(
											style.Radius(RadiusSM), style.Padding(Space1, Space4),
											style.Background(ThemeAccent()),
											style.Pressed(pressed), motionPressScale(false),
										)
									}))
								saveBtn.OnClick(func() {
									addMCPCatalogEntry(st, catSt, entryVal, client)
								})
								saveBtn.Children(func() {
									ui.Text(locale.T("commonSave")).
										Style(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(500), style.TextColor(ThemeOnAccent()))
								})

								cancelBtn := ui.ButtonBase().Key(key + "-btn-cancel").
									Style(style.Dynamic(func() style.Attr {
										return style.Of(
											style.Radius(RadiusSM), style.Padding(Space1, Space4),
											style.Background(ThemeOverlay(0.06)),
											style.Pressed(pressed), motionPressScale(false),
										)
									}))
								cancelBtn.OnClick(func() {
									catSt.mu.Lock()
									catSt.openEntry = ""
									catSt.dirty = false
									delete(catSt.errs, entryVal.ID)
									for _, field := range entryVal.Fields {
										delete(catSt.values, entryVal.ID+"."+field.Key)
									}
									catSt.mu.Unlock()
									st.publish(settingsDomainMCP)
								})
								cancelBtn.Children(func() {
									ui.Text(locale.T("commonCancel")).
										Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
								})
							})
					})
			})
		})
}

// addMCPCatalogEntry 套用用户填写的字段，保存为自定义服务并刷新列表。
// 条目声明了登录方式时，保存成功后自动发起一次登录；登录失败只写错误，不撤销安装。
func addMCPCatalogEntry(st *SettingsState, catSt *mcpCatalogUIState, entry agentconf.MCPCatalogEntry, client Client) {
	entryVal := entry

	catSt.mu.Lock()
	values := make(map[string]string, len(entryVal.Fields))
	for _, field := range entryVal.Fields {
		if ptr, ok := catSt.values[entryVal.ID+"."+field.Key]; ok && ptr != nil {
			values[field.Key] = *ptr
		}
	}
	catSt.mu.Unlock()

	srv, _, err := entryVal.Resolve(values)
	if err != nil {
		catSt.mu.Lock()
		catSt.errs[entryVal.ID] = err.Error()
		catSt.openEntry = entryVal.ID
		catSt.mu.Unlock()
		st.publish(settingsDomainMCP)
		return
	}

	if err := agentconf.SaveMCPServer(mcpCatalogOptions(st), srv); err != nil {
		catSt.mu.Lock()
		catSt.errs[entryVal.ID] = err.Error()
		catSt.openEntry = entryVal.ID
		catSt.mu.Unlock()
		st.publish(settingsDomainMCP)
		return
	}

	catSt.mu.Lock()
	delete(catSt.errs, entryVal.ID)
	catSt.openEntry = ""
	catSt.dirty = false
	for _, field := range entryVal.Fields {
		delete(catSt.values, entryVal.ID+"."+field.Key)
	}
	catSt.mu.Unlock()

	st.markSaved()
	st.rescanAfterWrite("")

	// 目录声明了登录方式时自动发起登录：device 走设备流，auto/loopback 走授权码 + PKCE。
	// 登录与工具探测并发是已知现象：登录会作废登录态缓存，探测可能先拿到 401，
	// 不影响保存结果；登录失败只写 mcpAuthErr，不撤销安装。
	if srv.Auth != nil && srv.Auth.Mode != "" && srv.URL != "" && client != nil {
		authID := srv.AuthID()
		auth := srv.Auth
		st.startMCPAuth(authID, func() error {
			return client.MCPSignInWithAuth(context.Background(), authID, srv.URL, auth)
		})
	}

	// 保存成功后立即探测新服务的工具列表，预设卡片上直接显示连接状态与工具数。
	startMCPToolProbe(st, getMCPUIState(st), srv)
}

// renderMCPCatalogStatusBadge 渲染预设卡片的连接状态徽标，按状态取主题色。
func renderMCPCatalogStatusBadge(key, text string, color style.Color) {
	ui.Box().Key(key).
		Style(style.Padding(Space0, Space2), style.Radius(RadiusXS), style.Background(color.Alpha(0.15))).
		Children(func() {
			ui.Text(text).
				Style(style.FontSize(uiFont(TypeCaption)), style.FontWeight(500), style.TextColor(color))
		})
}

// mcpCatalogPageLoad 在渲染前为已安装预设补齐登录状态与首次工具探测，
// 让卡片渲染只读缓存，不在渲染路径里发起网络请求。
func mcpCatalogPageLoad(st *SettingsState, uiSt *mcpPageUIState, plan mcpCatalogPlan, client Client) {
	for _, group := range plan.groups {
		for _, row := range group.rows {
			if !row.installed || row.saved.Name == "" {
				continue
			}
			srv := row.saved
			if srv.URL != "" && (client == nil || !mcpServerSignedIn(st, uiSt, srv, client)) {
				continue
			}
			uiSt.mu.Lock()
			key := mcp.EndpointKey(srv.Agent, srv.Scope, srv.Name)
			_, hasTools := uiSt.toolsCache[key]
			probing := uiSt.toolsLoading[key]
			probeErr := uiSt.toolsErr[key]
			uiSt.mu.Unlock()
			if !hasTools && !probing && probeErr == "" {
				startMCPToolProbe(st, uiSt, srv)
			}
		}
	}
}

// resolveMCPCatalogStatus 汇总已安装预设的连接状态，返回徽标文案、配色、错误详情与「重新检测」是否可用。
// 登录状态与工具探测都由 mcpCatalogPageLoad 在渲染前准备好，这里只读缓存。
func resolveMCPCatalogStatus(

	st *SettingsState,
	uiSt *mcpPageUIState,
	srv agentconf.MCPServer,
	client Client,
) (label string, color style.Color, detail string, canReprobe bool) {
	if srv.URL != "" && client != nil && !mcpServerSignedIn(st, uiSt, srv, client) {
		return locale.T("setExtNotSignedIn"), ThemeWarning(), "", false
	}

	uiSt.mu.Lock()
	key := mcp.EndpointKey(srv.Agent, srv.Scope, srv.Name)
	tools := uiSt.toolsCache[key]
	probing := uiSt.toolsLoading[key]
	probeErr := uiSt.toolsErr[key]
	uiSt.mu.Unlock()

	switch {
	case probing:
		return locale.T("setExtConnecting"), ThemeAccent(), "", false
	case tools != nil:
		return locale.T("setExtMcpConnectedTools", "count", len(tools)), ThemeSuccess(), "", true
	case probeErr != "":
		return locale.T("setExtConnectFailed"), ThemeDanger(), probeErr, true
	}

	return locale.T("setExtConnecting"), ThemeAccent(), "", false
}
