package mcodeui

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/agentconf"
	"mcode/internal/locale"
	"mcode/internal/mcp"
)

// mcpFoldEnabled 读出折叠开关；折叠关闭时 foldThreshold 为 -1。
func mcpFoldEnabled(st *SettingsState) (bool, bool) {
	uiSt := getMCPUIState(st)
	uiSt.mu.Lock()
	defer uiSt.mu.Unlock()
	return uiSt.foldThreshold >= 0, false
}

func setMCPFoldEnabled(st *SettingsState, on bool) {
	uiSt := getMCPUIState(st)
	uiSt.mu.Lock()
	prevThreshold := uiSt.foldThreshold
	if on {
		uiSt.foldThreshold = 0
	} else {
		uiSt.foldThreshold = -1
	}
	if !saveMCPToolPolicyLocked(uiSt) {
		uiSt.foldThreshold = prevThreshold
	}
	uiSt.mu.Unlock()
	st.publish(settingsDomainMCP)
}

// mcpFormTextField 把表单里的某个输入字段包装成回调控件的读写函数；
// 写入只改内存，输入事件本身会触发下一帧。
func mcpFormTextField(field func(*mcpPageUIState) *string) (func(*SettingsState) (string, bool), func(*SettingsState, string)) {
	get := func(st *SettingsState) (string, bool) {
		uiSt := getMCPUIState(st)
		uiSt.mu.Lock()
		defer uiSt.mu.Unlock()
		return *field(uiSt), false
	}
	set := func(st *SettingsState, text string) {
		uiSt := getMCPUIState(st)
		uiSt.mu.Lock()
		*field(uiSt) = text
		uiSt.mu.Unlock()
	}
	return get, set
}

// renderMCPNewThreadDefaultRow 渲染「新会话默认启用」开关行，
// 关掉的服务在新建会话时默认关闭；只读来源不会注入会话，不调用本函数。
func renderMCPNewThreadDefaultRow(st *SettingsState, uiSt *mcpPageUIState, srv agentconf.MCPServer, key string) {
	renderMCPNewThreadDefaultRowIn(st, uiSt, st.agentConfWriteOptions().ProjectDir, srv, key)
}

func mcpSmallBtnStyle() style.Attr {
	pressed := motionPressScale(true)
	return style.Of(
		style.Radius(RadiusSM),
		style.Padding(Space1, Space3),
		style.Cursor(style.CursorPointer),
		style.Hover(style.Background(ThemeHover())),
		style.Pressed(pressed), motionPressScale(false),
	)
}

func renderMCPNewThreadDefaultRowIn(st *SettingsState, uiSt *mcpPageUIState, projectDir string, srv agentconf.MCPServer, key string) {
	st.bindUI(ui.Current())
	// 渲染路径只读缓存快照，避免逐帧读盘。
	ui.Show(func() bool {
		st.domainSignal(settingsDomainMCP).Get()
		uiSt.mu.Lock()
		err := uiSt.newThreadDisabledErr
		uiSt.mu.Unlock()
		return err != ""
	}, func() {
		ui.Text(func() string {
			st.domainSignal(settingsDomainMCP).Get()
			uiSt.mu.Lock()
			defer uiSt.mu.Unlock()
			return uiSt.newThreadDisabledErr
		}).Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()), style.Margin(Space0, Space5, Space3, Space5))
	})

	srvKey := key + "-0"
	renderSettingRow("row-mcp-newthread-"+srvKey, locale.T("setExtMcpNewChatDefault"), func() {
		toggleFunc(
			func(*SettingsState) (bool, bool) {
				st.domainSignal(settingsDomainMCP).Get()
				uiSt.mu.Lock()
				enabled := !uiSt.newThreadDisabled[key]
				uiSt.mu.Unlock()
				return enabled, false
			},
			func(st *SettingsState, on bool) {
				opts := st.agentConfWriteOptionsFor(projectDir)
				uiSt.mu.Lock()
				prevOff, hadKey := uiSt.newThreadDisabled[key]
				hadMap := uiSt.newThreadDisabled != nil
				if on {
					delete(uiSt.newThreadDisabled, key)
				} else {
					if uiSt.newThreadDisabled == nil {
						uiSt.newThreadDisabled = make(map[string]bool)
					}
					uiSt.newThreadDisabled[key] = true
				}
				if !saveMCPNewThreadDisabledLocked(uiSt, opts) {
					if !hadMap {
						uiSt.newThreadDisabled = nil
					} else if hadKey {
						uiSt.newThreadDisabled[key] = prevOff
					} else {
						delete(uiSt.newThreadDisabled, key)
					}
				}
				uiSt.mu.Unlock()
				st.publish(settingsDomainMCP)
			},
		).render(st, setting{ID: "row-mcp-newthread-" + srvKey, Title: srv.Name})
	})
}

// renderMCPCustomForm 渲染新增/编辑自定义 MCP 服务的表单。
func renderMCPCustomForm(st *SettingsState, uiSt *mcpPageUIState) {
	isEditing := func() bool {
		st.domainSignal(settingsDomainMCP).Get()
		uiSt.mu.Lock()
		editing := uiSt.editingServer
		uiSt.mu.Unlock()
		return editing != ""
	}
	hasFormErr := func() bool {
		st.domainSignal(settingsDomainMCP).Get()
		uiSt.mu.Lock()
		err := uiSt.formError
		uiSt.mu.Unlock()
		return err != ""
	}
	currentTransIdx := func() int {
		st.domainSignal(settingsDomainMCP).Get()
		uiSt.mu.Lock()
		t := uiSt.transportInput
		uiSt.mu.Unlock()
		if strings.EqualFold(t, "http") || strings.EqualFold(t, "sse") {
			return 1
		}
		return 0
	}
	transSig := ui.NewSignal(ui.Untrack(currentTransIdx))
	ui.Watch(currentTransIdx, func(idx, _ int) {
		transSig.Set(idx)
	})

	ui.Column().Key("mcp-form-container").
		Children(func() {
			ui.Show(isEditing, func() {
				ui.Text(func() string {
					st.domainSignal(settingsDomainMCP).Get()
					uiSt.mu.Lock()
					editingName := uiSt.editingServer
					uiSt.mu.Unlock()
					return locale.T("setExtMcpEditServer", "name", editingName)
				}).Style(style.Padding(settingsRowPadY, settingsRowPadX), style.FontSize(uiFont(TypeProse)), style.FontWeight(600), style.TextColor(ThemePrimaryText()))
				renderSettingsDivider("div-form-title")
			})

			ui.Show(hasFormErr, func() {
				ui.Text(func() string {
					st.domainSignal(settingsDomainMCP).Get()
					uiSt.mu.Lock()
					err := uiSt.formError
					uiSt.mu.Unlock()
					return err
				}).Style(style.Padding(Space2, settingsRowPadX), style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()))
				renderSettingsDivider("div-form-err")
			})

			// 1. 服务名称
			serverNameLabel := locale.T("setExtMcpServerName")
			SettingRow("row-form-name", serverNameLabel, func() {
				get, set := mcpFormTextField(func(s *mcpPageUIState) *string { return &s.nameInput })
				textFunc(get, set, locale.T("setExtMcpServerNamePlaceholder")).render(st, setting{ID: "row-form-name", Title: serverNameLabel})
			})
			renderSettingsDivider("div-form-transport")

			// 2. 传输方式（本地命令 stdio vs 远程地址 http）
			transportLabel := locale.T("setExtMcpTransport")
			SettingRow("row-form-transport", transportLabel, func() {
				Segmented("btn-form-trans", transSig, []Segment{
					{Label: "stdio"},
					{Label: "http"},
				}, func(idx int) {
					uiSt.mu.Lock()
					if idx == 1 {
						uiSt.transportInput = "http"
					} else {
						uiSt.transportInput = "stdio"
					}
					uiSt.mu.Unlock()
					st.publish(settingsDomainMCP)
				}).Label(transportLabel)
			})

			// 3. 模式对应输入项
			ui.Show(func() bool { return transSig.Get() == 1 }, func() {
				renderSettingsDivider("div-form-url")
				urlLabel := locale.T("setExtMcpServerURL")
				SettingRow("row-form-url", urlLabel, func() {
					get, set := mcpFormTextField(func(s *mcpPageUIState) *string { return &s.urlInput })
					textFunc(get, set, locale.T("setExtMcpServerURLPlaceholder")).render(st, setting{ID: "row-form-url", Title: urlLabel})
				})

				renderSettingsDivider("div-form-headers")
				headersLabel := locale.T("setExtMcpHeaders")
				SettingRow("row-form-headers", headersLabel, func() {
					get, set := mcpFormTextField(func(s *mcpPageUIState) *string { return &s.headersInput })
					textFunc(get, set, locale.T("setExtMcpHeadersPlaceholder")).
						withSecret().
						render(st, setting{ID: "row-form-headers", Title: headersLabel})
				})
			}, func() {
				renderSettingsDivider("div-form-command")
				cmdLabel := locale.T("setExtMcpCommand")
				SettingRow("row-form-command", cmdLabel, func() {
					get, set := mcpFormTextField(func(s *mcpPageUIState) *string { return &s.commandInput })
					textFunc(get, set, locale.T("setExtMcpCommandPlaceholder")).render(st, setting{ID: "row-form-command", Title: cmdLabel})
				})

				renderSettingsDivider("div-form-args")
				argsLabel := locale.T("setExtMcpArgs")
				SettingRow("row-form-args", argsLabel, func() {
					get, set := mcpFormTextField(func(s *mcpPageUIState) *string { return &s.argsInput })
					textFunc(get, set, locale.T("setExtMcpArgsPlaceholder")).render(st, setting{ID: "row-form-args", Title: argsLabel})
				})

				renderSettingsDivider("div-form-env")
				envLabel := locale.T("setExtMcpEnv")
				SettingRow("row-form-env", envLabel, func() {
					get, set := mcpFormTextField(func(s *mcpPageUIState) *string { return &s.envInput })
					textFunc(get, set, locale.T("setExtMcpEnvPlaceholder")).
						withSecret().
						render(st, setting{ID: "row-form-env", Title: envLabel})
				})
			})

			ui.Show(isEditing, func() {
				renderSettingsDivider("div-form-actions")
				ui.Row().Key("row-form-actions").
					Style(style.Padding(settingsRowPadY, settingsRowPadX), style.Align(style.Center), style.Gap(Space4)).
					Children(func() {
						uiSt.mu.Lock()
						editingName := uiSt.editingServer
						uiSt.mu.Unlock()
						renderMCPFormActions(st, uiSt, editingName)
					})
			})
		})
}

func renderMCPFormActions(st *SettingsState, uiSt *mcpPageUIState, editingName string) {
	cancelLabel := locale.T("commonCancel")
	cancelBtn := ui.ButtonBase().Key("btn-mcp-form-cancel").
		Label(cancelLabel).
		Style(style.Dynamic(func() style.Attr {
			cancelBg := ThemeSurfaceMain()
			pressed := motionPressScale(true)
			return style.Of(
				style.Height(ControlMD),
				style.Padding(Space0, Space4, Space0, Space4),
				style.Radius(RadiusSM),
				style.BorderWidth(Hairline),
				style.BorderColor(ThemeBorder()),
				style.Cursor(style.CursorPointer),
				style.Background(cancelBg),
				style.Hover(style.Background(buttonOverlay(cancelBg, ThemeOverlayHover()))),
				style.Pressed(style.Background(buttonOverlay(cancelBg, ThemeOverlayPressed())), pressed), motionPressScale(false),
			)
		}))
	focusRing(cancelBtn)
	cancelBtn.OnClick(func() {
		uiSt.mu.Lock()
		wasEditing := editingName != "" || uiSt.editingServer != ""
		uiSt.isFormOpen = false
		uiSt.formError = ""
		uiSt.editingServer = ""
		uiSt.editingScope = ""
		uiSt.editingProjectDir = ""
		uiSt.nameInput = ""
		uiSt.transportInput = ""
		uiSt.commandInput = ""
		uiSt.argsInput = ""
		uiSt.urlInput = ""
		uiSt.envInput = ""
		uiSt.headersInput = ""
		uiSt.editBaseName = ""
		uiSt.editBaseTransport = ""
		uiSt.editBaseCommand = ""
		uiSt.editBaseArgs = ""
		uiSt.editBaseURL = ""
		uiSt.editBaseEnv = ""
		uiSt.editBaseHeaders = ""
		uiSt.mu.Unlock()
		if !wasEditing {
			closeSettingsSheet(st)
		}
		st.publish(settingsDomainMCP)
	})
	cancelBtn.Children(func() {
		ui.Text(cancelLabel).
			Style(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(500), style.TextColor(ThemePrimaryText()))
	})

	saveLabel := locale.T("commonSave")
	saveBtn := ui.ButtonBase().Key("btn-mcp-form-save").
		Label(saveLabel).
		Style(style.Dynamic(func() style.Attr {
			pressed := motionPressScale(true)
			return style.Of(
				style.Height(ControlMD),
				style.Padding(Space0, Space4, Space0, Space4),
				style.Radius(RadiusSM),
				style.Cursor(style.CursorPointer),
				style.Background(ThemeAccent()),
				style.Hover(style.Background(ThemeAccentHover())),
				style.Pressed(style.Background(ThemeAccentPressed()), pressed), motionPressScale(false),
			)
		}))
	focusRing(saveBtn)
	saveBtn.OnClick(func() {
		saveMCPCustomForm(st, uiSt)
	})
	saveBtn.Children(func() {
		ui.Text(saveLabel).
			Style(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(500), style.TextColor(ThemeOnAccent()))
	})
}

func saveMCPCustomForm(st *SettingsState, uiSt *mcpPageUIState) {
	uiSt.mu.Lock()
	trimmedName := strings.TrimSpace(uiSt.nameInput)
	cmdVal := uiSt.commandInput
	rawURLVal := uiSt.urlInput
	transVal := uiSt.transportInput
	envStrVal := uiSt.envInput
	headersStrVal := uiSt.headersInput
	argsVal := uiSt.argsInput
	editingNameVal := uiSt.editingServer
	editingScopeVal := uiSt.editingScope
	editingProjectDirVal := uiSt.editingProjectDir
	uiSt.mu.Unlock()

	if trimmedName == "" {
		uiSt.mu.Lock()
		uiSt.formError = locale.T("setExtMcpErrNameRequired")
		uiSt.mu.Unlock()
		st.publish(settingsDomainMCP)
		return
	}
	isStdio := !strings.EqualFold(transVal, "http") && !strings.EqualFold(transVal, "sse")
	if isStdio && strings.TrimSpace(cmdVal) == "" {
		uiSt.mu.Lock()
		uiSt.formError = locale.T("setExtMcpErrCmdRequired")
		uiSt.mu.Unlock()
		st.publish(settingsDomainMCP)
		return
	}
	if !isStdio && strings.TrimSpace(rawURLVal) == "" {
		uiSt.mu.Lock()
		uiSt.formError = locale.T("setExtMcpErrURLRequired")
		uiSt.mu.Unlock()
		st.publish(settingsDomainMCP)
		return
	}

	envMap := make(map[string]string)
	var envKeys []string
	tokens := strings.FieldsFunc(envStrVal, func(r rune) bool {
		return r == ',' || r == '\n' || r == ';'
	})
	for _, t := range tokens {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		parts := strings.SplitN(t, "=", 2)
		k := strings.TrimSpace(parts[0])
		v := ""
		if len(parts) == 2 {
			v = strings.TrimSpace(parts[1])
		}
		if k != "" {
			envMap[k] = v
			envKeys = append(envKeys, k)
		}
	}

	var argList []string
	if strings.TrimSpace(argsVal) != "" {
		argList = strings.Fields(argsVal)
	}

	// 编辑态沿用原服务的作用域，避免把项目级服务写成全局记录；新建服务仍落全局配置。
	saveScope := "global"
	if editingNameVal != "" && strings.TrimSpace(editingScopeVal) != "" {
		saveScope = editingScopeVal
	}

	srv := agentconf.MCPServer{
		Agent:     "custom",
		Scope:     saveScope,
		Name:      trimmedName,
		Transport: transVal,
		Command:   cmdVal,
		Args:      argList,
		URL:       rawURLVal,
		Env:       envMap,
		EnvKeys:   envKeys,
		Headers:   parseMCPHeaderLines(headersStrVal),
	}

	// 写盘目标与条目所属项目同源：编辑项目级服务时写进条目所属项目的目录；新建服务仍落全局配置。
	writeProjectDir := ""
	if editingNameVal != "" && strings.EqualFold(saveScope, "project") {
		writeProjectDir = editingProjectDirVal
	}
	opts := st.agentConfWriteOptionsFor(writeProjectDir)

	if err := agentconf.SaveMCPServer(opts, srv); err != nil {
		uiSt.mu.Lock()
		uiSt.formError = err.Error()
		uiSt.mu.Unlock()
		st.publish(settingsDomainMCP)
		return
	}

	// 编辑时改了名字：新记录已保存，再把旧名的凭据迁到新名并删掉旧记录。
	// 敏感字段回填为空时新记录里没有对应凭据键，所以不能直接按名字删旧记录。
	if editingNameVal != "" && editingNameVal != trimmedName {
		if err := agentconf.RenameMCPServer(opts, saveScope, editingNameVal, trimmedName); err != nil {
			uiSt.mu.Lock()
			uiSt.formError = locale.T("setExtMcpErrRenameFailed", "name", editingNameVal, "err", err.Error())
			uiSt.mu.Unlock()
			st.rescanAfterWrite(writeProjectDir)
			st.publish(settingsDomainMCP)
			return
		}
	}

	uiSt.mu.Lock()
	uiSt.isFormOpen = false
	uiSt.formError = ""
	uiSt.editingServer = ""
	uiSt.editingScope = ""
	uiSt.editingProjectDir = ""
	uiSt.nameInput = ""
	uiSt.transportInput = ""
	uiSt.commandInput = ""
	uiSt.argsInput = ""
	uiSt.urlInput = ""
	uiSt.envInput = ""
	uiSt.headersInput = ""
	uiSt.editBaseName = ""
	uiSt.editBaseTransport = ""
	uiSt.editBaseCommand = ""
	uiSt.editBaseArgs = ""
	uiSt.editBaseURL = ""
	uiSt.editBaseEnv = ""
	uiSt.editBaseHeaders = ""
	uiSt.mu.Unlock()
	st.markSaved()
	if editingNameVal == "" {
		closeSettingsSheet(st)
	}
	st.rescanAfterWrite(writeProjectDir)
}

// renderMCPServerRow 渲染单条 MCP 服务详情卡片内容：顶部启用开关、默认折叠的策略行、状态徽标与操作。
func renderMCPServerRow(

	st *SettingsState,
	uiSt *mcpPageUIState,
	srv agentconf.MCPServer,
	index int,
	client Client,
	authBusy map[string]bool,
	authErr map[string]string,
	staticAuth map[string]bool,
	isCustom bool,
) {
	renderMCPServerRowIn(st, uiSt, st.agentConfWriteOptions().ProjectDir, srv, index, client, authBusy, authErr, staticAuth, isCustom)
}

var mcpServerRowRenderHook func()

func renderMCPServerRowIn(

	st *SettingsState,
	uiSt *mcpPageUIState,
	projectDir string,
	srv agentconf.MCPServer,
	index int,
	client Client,
	authBusy map[string]bool,
	authErr map[string]string,
	staticAuth map[string]bool,
	isCustom bool,
) {
	st.bindUI(ui.Current())
	srvVal := srv
	// 逐帧拼接的 key 用直接拼接代替 fmt.Sprintf，减少每帧的格式化开销。
	mcpKey := "mcp-" + srvVal.Agent + "-" + srvVal.Scope + "-" + srvVal.Name + "-" + strconv.Itoa(index)

	uiSt.mu.Lock()
	serverKey := mcp.EndpointKey(srvVal.Agent, srvVal.Scope, srvVal.Name)
	probeKey := mcpProbeKey(projectDir, srvVal)
	initialAdvExpanded := uiSt.detailAdvancedExpanded[probeKey]
	uiSt.mu.Unlock()
	advSig := ui.NewSignal(initialAdvExpanded)

	if !srvVal.ReadOnly {
		toolPolicyStats := func() (allToolsAvailable, allApprove bool, toolNames []string) {
			uiSt.mu.Lock()
			tools := uiSt.toolsCache[probeKey]
			disabledFlags := uiSt.disabledTools[srvVal.Name]
			autoApproveFlags := uiSt.autoApproveTools[srvVal.Name]
			uiSt.mu.Unlock()
			allToolsAvailable = len(tools) > 0
			allApprove = len(tools) > 0
			toolNames = make([]string, 0, len(tools))
			for _, t := range tools {
				toolNames = append(toolNames, t.Name)
				if disabledFlags[t.Name] {
					allToolsAvailable = false
				}
				if !autoApproveFlags[t.Name] {
					allApprove = false
				}
			}
			return allToolsAvailable, allApprove, toolNames
		}

		SettingRow(mcpKey+"-row-enabled", locale.T("setExtEnabled"), func() {
			toggleFunc(
				func(st *SettingsState) (bool, bool) {
					st.domainSignal(settingsDomainMCP).Get()
					curSrv := srvVal
					if st != nil {
						if liveSrv, _, ok := mcpSelectedServerWithDir(st); ok && mcp.EndpointKey(liveSrv.Agent, liveSrv.Scope, liveSrv.Name) == serverKey {
							curSrv = liveSrv
						}
					}
					return !curSrv.Disabled && !curSrv.Untrusted, false
				},
				func(st *SettingsState, newEnabled bool) {
					toggleMCPServerEnabledIn(st, uiSt, projectDir, srvVal, newEnabled, false)
				},
			).render(st, setting{ID: mcpKey + "-sw", Title: locale.T("setExtEnableItem", "name", srvVal.Name)})
		})
		renderSettingsDivider(mcpKey + "-div-enabled")

		advPolicyLabel := locale.T("setExtMcpAdvancedPolicy")
		advToggleBtn := ui.ButtonBase().Key(mcpKey+"-adv-toggle").
			Label(advPolicyLabel).
			Expanded(advSig.Get).
			Style(
				style.Width(style.Fill),
				style.Padding(settingsRowPadY, settingsRowPadX),
				style.MinHeight(settingsRowMinHeight),
				style.Gap(Space4),
				style.Align(style.Center),
				style.Cursor(style.CursorPointer),
				style.Hover(style.Background(ThemeHover())),
			)
		focusRing(advToggleBtn)
		advToggleBtn.OnClick(func() {
			next := !advSig.Get()
			uiSt.mu.Lock()
			if uiSt.detailAdvancedExpanded == nil {
				uiSt.detailAdvancedExpanded = make(map[string]bool)
			}
			uiSt.detailAdvancedExpanded[probeKey] = next
			uiSt.mu.Unlock()
			advSig.Set(next)
		})
		arrowAngle := motionAnimateTo(func() float32 {
			if advSig.Get() {
				return 90
			}
			return 0
		}, DurFast, EaseOut)
		advToggleBtn.Children(func() {
			ui.Text(advPolicyLabel).
				Style(style.FontSize(uiFont(TypeBody)), style.FontWeight(400), style.TextColor(ThemePrimaryText()), style.Grow(1), style.SingleLine(true))
			ui.Icon(IconChevronRight()).Key(mcpKey + "-adv-arrow").
				Style(style.Dynamic(func() style.Attr {
					return style.Of(
						style.Width(IconSM),
						style.Height(IconSM),
						style.TextColor(ThemeSecondaryText()),
						style.NoShrink(true),
						style.Rotate(arrowAngle.Get()),
					)
				}))
		})

		motionUnfoldBody(mcpKey+"-adv-body", advSig.Get, func() {
			renderSettingsDivider(mcpKey + "-div-adv-top")
			renderMCPNewThreadDefaultRowIn(st, uiSt, projectDir, srvVal, serverKey)
			renderSettingsDivider(mcpKey + "-div-tools-available")

			allToolsAvailLabel := locale.T("setExtMcpAllToolsAvailable")
			SettingRow(mcpKey+"-row-tools-available", allToolsAvailLabel, func() {
				toggleFunc(
					func(*SettingsState) (bool, bool) {
						st.domainSignal(settingsDomainMCP).Get()
						allToolsAvailable, _, _ := toolPolicyStats()
						return allToolsAvailable, false
					},
					func(st *SettingsState, on bool) {
						_, _, toolNames := toolPolicyStats()
						setMCPToolFlags(uiSt, uiSt.disabledTools, srvVal.Name, toolNames, !on)
						st.publish(settingsDomainMCP)
					},
				).withDisabled(func(*SettingsState) bool {
					st.domainSignal(settingsDomainMCP).Get()
					_, _, toolNames := toolPolicyStats()
					return len(toolNames) == 0
				}).render(st, setting{ID: mcpKey + "-batch-available", Title: allToolsAvailLabel})
			})
			renderSettingsDivider(mcpKey + "-div-tools-approve")

			allToolsApproveLabel := locale.T("setExtMcpAllToolsApprove")
			SettingRow(mcpKey+"-row-tools-approve", allToolsApproveLabel, func() {
				toggleFunc(
					func(*SettingsState) (bool, bool) {
						st.domainSignal(settingsDomainMCP).Get()
						_, allApprove, _ := toolPolicyStats()
						return allApprove, false
					},
					func(st *SettingsState, on bool) {
						_, _, toolNames := toolPolicyStats()
						setMCPToolFlags(uiSt, uiSt.autoApproveTools, srvVal.Name, toolNames, on)
						st.publish(settingsDomainMCP)
					},
				).withDisabled(func(*SettingsState) bool {
					st.domainSignal(settingsDomainMCP).Get()
					_, _, toolNames := toolPolicyStats()
					return len(toolNames) == 0
				}).render(st, setting{ID: mcpKey + "-batch-approve", Title: allToolsApproveLabel})
			})
		})
		renderSettingsDivider(mcpKey + "-div-newthread")
	}

	ui.Column().Key(mcpKey).
		Style(style.Padding(settingsRowPadY, settingsRowPadX), style.Gap(Space1)).
		Children(func() {
			type rowStructKey struct {
				transport        string
				url              string
				command          string
				args             string
				envKeys          string
				source           string
				readOnly         bool
				disabledByEngine bool
				untrusted        bool
				signedIn         bool
				busy             bool
				staticAuth       bool
				hasClient        bool
				hasInspector     bool
				authLink         string
				userCode         string
				verifyURI        string
				hasDevice        bool
				authErr          string
				authLinkCopied   bool
				deviceCodeCopied bool
			}
			type rowResolved struct {
				curSrv         agentconf.MCPServer
				curClient      Client
				curAuthErr     map[string]string
				serverID       string
				signedIn       bool
				busy           bool
				staticAuthHere bool
				authInspector  mcpAuthInspector
				authLink       string
				userCode       string
				verifyURI      string
				hasDevice      bool
				key            rowStructKey
			}
			resolveRow := func() rowResolved {
				curSrv := srvVal
				curClient := client
				curAuthBusy := authBusy
				curAuthErr := authErr
				curStaticAuth := staticAuth
				if st != nil {
					if liveSrv, _, ok := mcpSelectedServerWithDir(st); ok && mcp.EndpointKey(liveSrv.Agent, liveSrv.Scope, liveSrv.Name) == serverKey {
						curSrv = liveSrv
						liveSnap := mcpPageSnapshot(st)
						curClient = liveSnap.client
						curAuthBusy = liveSnap.authBusy
						curAuthErr = liveSnap.authErr
						curStaticAuth = liveSnap.staticAuth
						if projectDir != "" {
							if _, pStaticAuth, pLoaded, _, _ := st.projectMCPSnapshot(projectDir); pLoaded {
								curStaticAuth = pStaticAuth
							}
						}
					}
				}

				serverID := ""
				signedIn := false
				if curSrv.URL != "" && !curSrv.ReadOnly {
					serverID = mcpCachedAuthID(uiSt, curSrv)
					signedIn = mcpServerSignedIn(st, uiSt, curSrv, curClient)
				}
				staticAuthHere := curSrv.URL != "" && curStaticAuth[curSrv.Agent+":"+curSrv.Scope+":"+curSrv.Name]
				busy := curAuthBusy[serverID]
				var authInspector mcpAuthInspector
				if inspector, ok := curClient.(mcpAuthInspector); ok {
					authInspector = inspector
				}
				authLink := ""
				userCode, verifyURI, hasDevice := "", "", false
				if busy && authInspector != nil {
					authLink = strings.TrimSpace(authInspector.MCPAuthURL(serverID))
					userCode, verifyURI, hasDevice = authInspector.MCPDeviceCode(serverID)
				}
				errStr := ""
				if curAuthErr != nil {
					errStr = curAuthErr[serverID]
				}
				authLinkCopied := authLink != "" && !hasDevice && mcpAuthURLCopyLabel(uiSt, serverID, "copy", "copied") == "copied"
				deviceCodeCopied := hasDevice && mcpAuthURLCopyLabel(uiSt, serverID+"#device", "copy", "copied") == "copied"
				return rowResolved{
					curSrv:         curSrv,
					curClient:      curClient,
					curAuthErr:     curAuthErr,
					serverID:       serverID,
					signedIn:       signedIn,
					busy:           busy,
					staticAuthHere: staticAuthHere,
					authInspector:  authInspector,
					authLink:       authLink,
					userCode:       userCode,
					verifyURI:      verifyURI,
					hasDevice:      hasDevice,
					key: rowStructKey{
						transport:        curSrv.Transport,
						url:              curSrv.URL,
						command:          curSrv.Command,
						args:             strings.Join(curSrv.Args, "\x00"),
						envKeys:          strings.Join(curSrv.EnvKeys, "\x00"),
						source:           curSrv.Source,
						readOnly:         curSrv.ReadOnly,
						disabledByEngine: curSrv.DisabledByEngine,
						untrusted:        curSrv.Untrusted,
						signedIn:         signedIn,
						busy:             busy,
						staticAuth:       staticAuthHere,
						hasClient:        curClient != nil,
						hasInspector:     authInspector != nil,
						authLink:         authLink,
						userCode:         userCode,
						verifyURI:        verifyURI,
						hasDevice:        hasDevice,
						authErr:          errStr,
						authLinkCopied:   authLinkCopied,
						deviceCodeCopied: deviceCodeCopied,
					},
				}
			}

			ui.DynamicOn(func() rowStructKey {
				st.domainSignal(settingsDomainMCP).Get()
				return resolveRow().key
			}, func(rowStructKey) {
				if mcpServerRowRenderHook != nil {
					mcpServerRowRenderHook()
				}
				r := ui.Untrack(resolveRow)
				curSrv, curClient, curAuthErr := r.curSrv, r.curClient, r.curAuthErr
				serverID, signedIn, busy, staticAuthHere := r.serverID, r.signedIn, r.busy, r.staticAuthHere
				authInspector, authLink, userCode, verifyURI, hasDevice := r.authInspector, r.authLink, r.userCode, r.verifyURI, r.hasDevice

				// 徽标与操作行：作用域徽标 + 传输方式徽标 + 授权状态/按钮 + 工具展开 + 编辑
				ui.Row().Key(mcpKey+"-header").
					Style(style.Align(style.Center), style.Gap(Space3)).
					Children(func() {
						scopeLabel := locale.T("setExtScopeGlobal")
						if strings.EqualFold(curSrv.Scope, "project") {
							scopeLabel = locale.T("setExtProject")
						}
						Badge(mcpKey+"-scope", scopeLabel, ToneNeutral)

						trans := curSrv.Transport
						if trans == "" {
							if curSrv.URL != "" {
								trans = "http"
							} else {
								trans = "stdio"
							}
						}
						Badge(mcpKey+"-trans", trans, ToneNeutral)

						// 只读来源的标记：来自外部 Agent 配置，不可编辑、不可停用、不注入会话。
						if curSrv.ReadOnly {
							Badge(mcpKey+"-readonly", locale.T("setExtMcpReadOnlyExternal"), ToneNeutral)
						}

						// 引擎侧关闭标记：Claude Code 配置里已停用该服务，仅做展示，不与 mcode 的开关联动。
						if curSrv.DisabledByEngine {
							Badge(mcpKey+"-engine-off", locale.T("setExtMcpDisabledInClaude"), ToneWarning).
								Tooltip(locale.T("setExtMcpDisabledInClaudeTip"))
						}

						// 对 URL 非空的远程服务器（http/sse），显示“已登录 / 未登录”及登录按钮
						// 只读来源不展示登录：凭据由外部 Agent 自己管理，mcode 代授权只会写错地方。
						if curSrv.URL != "" && !curSrv.ReadOnly {
							if staticAuthHere && !signedIn && !busy {
								Badge(mcpKey+"-auth-status", locale.T("setExtMcpHeaderAuth"), ToneNeutral)
							} else {
								statusLabel, statusTone := locale.T("setExtNotSignedIn"), ToneWarning
								if signedIn {
									statusLabel, statusTone = locale.T("setExtSignedIn"), ToneSuccess
								}
								Badge(mcpKey+"-auth-status", statusLabel, statusTone)

								if curClient != nil {
									if busy {
										btn := ui.ButtonBase().Key(mcpKey+"-btn-busy").
											Style(style.Radius(RadiusSM), style.Padding(Space1, Space3), motionPressScale(false)).
											Disabled(true)
										btn.Children(func() {
											busyLabel := locale.T("setExtAuthorizing")
											if hasDevice {
												busyLabel = locale.T("setExtWaitingAuth")
											}
											ui.Text(busyLabel).
												Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
										})

										// 等待中随时可以放弃：否则用户只能干等最长五分钟。
										if authInspector != nil {
											cancelBtn := ui.ButtonBase().Key(mcpKey + "-btn-auth-cancel").
												Style(mcpSmallBtnStyle())
											focusRing(cancelBtn)
											cancelBtn.OnClick(func() {
												authInspector.MCPCancelSignIn(serverID)
												st.publish(settingsDomainMCP)
											})
											cancelBtn.Children(func() {
												ui.Text(locale.T("commonCancel")).
													Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
											})
										}
									} else if !signedIn {
										btn := ui.ButtonBase().Key(mcpKey + "-btn-signin").
											Style(mcpSmallBtnStyle())
										focusRing(btn)
										btn.OnClick(func() {
											st.startMCPAuth(serverID, func() error {
												return curClient.MCPSignInWithAuth(context.Background(), serverID, curSrv.URL, curSrv.Auth)
											})
										})
										btn.Children(func() {
											ui.Text(locale.T("setExtSignIn")).
												Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeAccent()))
										})
									} else {
										reauthBtn := ui.ButtonBase().Key(mcpKey + "-btn-reauth").
											Style(mcpSmallBtnStyle())
										focusRing(reauthBtn)
										reauthBtn.OnClick(func() {
											st.startMCPAuth(serverID, func() error {
												return curClient.MCPSignInWithAuth(context.Background(), serverID, curSrv.URL, curSrv.Auth)
											})
										})
										reauthBtn.Children(func() {
											ui.Text(locale.T("setExtReauthorize")).
												Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeAccent()))
										})

										signoutBtn := ui.ButtonBase().Key(mcpKey + "-btn-signout").
											Style(mcpSmallBtnStyle())
										focusRing(signoutBtn)
										signoutBtn.OnClick(func() {
											st.startMCPAuth(serverID, func() error {
												return curClient.MCPSignOut(serverID)
											})
										})
										signoutBtn.Children(func() {
											ui.Text(locale.T("setExtSignOut")).
												Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
										})
									}
								}
							}
						}

						// 弹性占位推至右侧控制按钮
						ui.Spacer()

						// 工具列表展开/折叠按钮
						toolsToggleBtn := ui.ButtonBase().Key(mcpKey + "-btn-tools").
							Style(mcpSmallBtnStyle())
						focusRing(toolsToggleBtn)
						toolsToggleBtn.OnClick(func() {
							uiSt.mu.Lock()
							newExp := !uiSt.expandedServers[probeKey]
							uiSt.expandedServers[probeKey] = newExp
							uiSt.mu.Unlock()
							st.publish(settingsDomainMCP)

							if newExp {
								startMCPToolProbeIn(st, uiSt, projectDir, curSrv)
							}
						})
						toolsToggleBtn.Children(func() {
							ui.Text(func() string {
								st.domainSignal(settingsDomainMCP).Get()
								uiSt.mu.Lock()
								isExpanded := uiSt.expandedServers[probeKey]
								uiSt.mu.Unlock()
								if isExpanded {
									return locale.T("setExtCollapseTools")
								}
								return locale.T("setExtExpandTools")
							}).
								Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
						})

						// 编辑只适用于自定义服务。
						if isCustom && !curSrv.ReadOnly {
							editBtn := ui.ButtonBase().Key(mcpKey + "-btn-edit").
								Style(mcpSmallBtnStyle())
							focusRing(editBtn)
							editBtn.OnClick(func() {
								// 列表扫描不带凭据，编辑前按 Agent/Scope/Name 重新读一次带凭据的完整配置，
								// 否则敏感环境变量与 Authorization 头回填为空，保存时会把凭据库里的值覆盖掉。
								editSrv := curSrv
								credOpts := st.agentConfWriteOptionsFor(projectDir)
								credOpts.WithCredentials = true
								if fullList, err := scanMCP(credOpts); err == nil {
									for _, cand := range fullList {
										if cand.Agent == curSrv.Agent && cand.Scope == curSrv.Scope && cand.Name == curSrv.Name {
											editSrv = cand
											break
										}
									}
								}
								uiSt.mu.Lock()
								uiSt.isFormOpen = true
								uiSt.editingServer = curSrv.Name
								uiSt.editingScope = curSrv.Scope
								uiSt.editingProjectDir = projectDir
								uiSt.nameInput = curSrv.Name
								uiSt.transportInput = editSrv.Transport
								if uiSt.transportInput == "" {
									if editSrv.URL != "" {
										uiSt.transportInput = "http"
									} else {
										uiSt.transportInput = "stdio"
									}
								}
								uiSt.commandInput = editSrv.Command
								uiSt.argsInput = strings.Join(editSrv.Args, " ")
								uiSt.urlInput = editSrv.URL
								var envParts []string
								for _, k := range editSrv.EnvKeys {
									envParts = append(envParts, fmt.Sprintf("%s=%s", k, editSrv.Env[k]))
								}
								uiSt.envInput = strings.Join(envParts, ", ")
								var headerParts []string
								for k, v := range editSrv.Headers {
									headerParts = append(headerParts, fmt.Sprintf("%s: %s", k, v))
								}
								sort.Strings(headerParts)
								uiSt.headersInput = strings.Join(headerParts, ", ")
								uiSt.editBaseName = uiSt.nameInput
								uiSt.editBaseTransport = uiSt.transportInput
								uiSt.editBaseCommand = uiSt.commandInput
								uiSt.editBaseArgs = uiSt.argsInput
								uiSt.editBaseURL = uiSt.urlInput
								uiSt.editBaseEnv = uiSt.envInput
								uiSt.editBaseHeaders = uiSt.headersInput
								uiSt.formError = ""
								uiSt.mu.Unlock()
								st.publish(settingsDomainMCP)
							})
							editBtn.Children(func() {
								ui.Text(locale.T("commonEdit")).
									Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
							})
						}
					})

				// 详情展示（stdio 命令参数或远程 URL）
				detailLine := ""
				if strings.EqualFold(curSrv.Transport, "http") || strings.EqualFold(curSrv.Transport, "sse") || curSrv.URL != "" {
					detailLine = curSrv.URL
				} else {
					detailLine = curSrv.Command
					if len(curSrv.Args) > 0 {
						detailLine += " " + strings.Join(curSrv.Args, " ")
					}
				}
				if detailLine != "" {
					ui.Text(detailLine).
						Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
				}

				// 环境变量提示
				if len(curSrv.EnvKeys) > 0 {
					ui.Text(locale.T("setExtMcpEnvPrefix", "vars", strings.Join(curSrv.EnvKeys, ", "))).
						Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
				}

				// 仓库内配置未信任时提示用户：启用开关即代表确认信任该命令
				if curSrv.Untrusted {
					ui.Text(locale.T("setExtMcpUntrustedHint")).
						Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
				}

				// 配置文件路径
				if curSrv.Source != "" {
					ui.Text(curSrv.Source).
						Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText().Alpha(0.8)), style.SingleLine(true))
				}

				// 授权中把链接摆出来：用户要自己到浏览器里完成授权，只写「授权中…」等于干等。
				// 设备流已在下面单独展示验证码，这里隐藏链接行避免重复。
				if authLink != "" && !hasDevice {
					ui.Row().Key(mcpKey+"-auth-link-row").
						Style(style.Align(style.Center), style.Gap(Space3)).
						Children(func() {
							ui.Text(mcpAuthLinkDisplay(authLink)).
								Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))

							copiedLabel := locale.T("commonCopied")
							label := mcpAuthURLCopyLabel(uiSt, serverID, locale.T("setExtCopyLink"), copiedLabel)
							CopyButton(CopyButtonProps{
								Key:  mcpKey + "-btn-auth-copy",
								Text: label,
								Mode: CopyText,
								Copied: func() bool {
									st.domainSignal(settingsDomainMCP).Get()
									return mcpAuthURLCopyLabel(uiSt, serverID, locale.T("setExtCopyLink"), copiedLabel) == copiedLabel
								},
								Value:  func() string { return authLink },
								OnCopy: func() { markMCPAuthURLCopied(st, uiSt, serverID, time.Now()) },
							})
						})
				}

				// 设备流把验证码直接摆在行内：用户要在别的设备上输入，只写「等待授权…」等于干等。
				// 验证码用等宽字体；复制回执的缓存键加 #device，与链接复制互不影响。
				if hasDevice {
					ui.Row().Key(mcpKey+"-device-code-row").
						Style(style.Align(style.Center), style.Gap(Space3)).
						Children(func() {
							ui.Text(locale.T("setExtDeviceCode")).
								Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))

							ui.Text(userCode).
								Style(style.FontSize(uiFont(TypeBody)), style.Font(codeFontFamily(st.cfg.Appearance)), style.TextColor(ThemePrimaryText()), style.SingleLine(true))

							ui.Text(locale.T("setExtDeviceCodeEnterAt", "uri", verifyURI)).
								Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))

							copiedLabel := locale.T("commonCopied")
							label := mcpAuthURLCopyLabel(uiSt, serverID+"#device", locale.T("setExtCopyCode"), copiedLabel)
							CopyButton(CopyButtonProps{
								Key:  mcpKey + "-btn-device-copy",
								Text: label,
								Mode: CopyText,
								Copied: func() bool {
									st.domainSignal(settingsDomainMCP).Get()
									return mcpAuthURLCopyLabel(uiSt, serverID+"#device", locale.T("setExtCopyCode"), copiedLabel) == copiedLabel
								},
								Value:  func() string { return userCode },
								OnCopy: func() { markMCPAuthURLCopied(st, uiSt, serverID+"#device", time.Now()) },
							})
						})
				}

				// 错误信息展示：授权失败的原因（含上游 401 报文）通常很长，
				// 不能 SingleLine 截断，靠父列宽度自然换行，让用户能读全。
				if curAuthErr != nil {
					if errStr, ok := curAuthErr[serverID]; ok && errStr != "" {
						ui.Text(errStr).
							Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()))
					}
				}
			})
		})
}

// renderMCPServerToolsSection 在详情卡片下方渲染工具明细列表。
func renderMCPServerToolsSection(st *SettingsState, uiSt *mcpPageUIState, srv agentconf.MCPServer, index int) {
	renderMCPServerToolsSectionIn(st, uiSt, st.agentConfWriteOptions().ProjectDir, srv, index)
}

func renderMCPServerToolsSectionIn(st *SettingsState, uiSt *mcpPageUIState, projectDir string, srv agentconf.MCPServer, index int) {
	st.bindUI(ui.Current())
	srvVal := srv
	mcpKey := "mcp-" + srvVal.Agent + "-" + srvVal.Scope + "-" + srvVal.Name + "-" + strconv.Itoa(index)
	serverKey := mcpProbeKey(projectDir, srvVal)

	renderSettingsSection("sec-mcp-tools", "", func() {
		ui.Column().Key(mcpKey+"-tools-panel").
			Style(style.Padding(settingsRowPadY, settingsRowPadX), style.Gap(Space1)).
			Children(func() {
				type toolsSectionKey struct {
					mode   string
					errMsg string
				}
				toolsMemo := ui.NewMemoFunc(func() []agentconf.MCPToolInfo {
					st.domainSignal(settingsDomainMCP).Get()
					uiSt.mu.Lock()
					tools := uiSt.toolsCache[serverKey]
					uiSt.mu.Unlock()
					out := make([]agentconf.MCPToolInfo, len(tools))
					copy(out, tools)
					return out
				}, nil)
				ui.DynamicOn(func() toolsSectionKey {
					st.domainSignal(settingsDomainMCP).Get()
					uiSt.mu.Lock()
					tools, toolsProbed := uiSt.toolsCache[serverKey]
					isLoadingTools := uiSt.toolsLoading[serverKey]
					toolsErr := uiSt.toolsErr[serverKey]
					uiSt.mu.Unlock()
					switch {
					case isLoadingTools:
						return toolsSectionKey{mode: "loading"}
					case len(tools) > 0:
						return toolsSectionKey{mode: "tools"}
					case toolsErr != "":
						return toolsSectionKey{mode: "err", errMsg: toolsErr}
					case toolsProbed:
						return toolsSectionKey{mode: "probed"}
					default:
						return toolsSectionKey{mode: "idle"}
					}
				}, func(k toolsSectionKey) {
					switch k.mode {
					case "loading":
						LoadingIndicator(mcpKey+"-tools-loading", locale.T("setExtMcpProbingTools"), IconSM)
					case "tools":
						ui.Row().Key(mcpKey+"-tools-header-row").
							Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Center)).
							Children(func() {
								ui.Text(func() string {
									return locale.T("setExtMcpSupportedTools", "count", len(toolsMemo.Get()))
								}).
									Style(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(500), style.TextColor(ThemePrimaryText()))
								ui.Spacer()

								if srvVal.ReadOnly {
									return
								}
								mcpToolColumn(mcpKey+"-col-disable", func() {
									ui.Text(locale.T("setExtDisable")).
										Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText())).
										Tooltip(settingHint("mcp-tool-disable"))
								})
								mcpToolColumn(mcpKey+"-col-approve", func() {
									ui.Text(locale.T("setExtAutoApprove")).
										Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText())).
										Tooltip(settingHint("mcp-tool-approve"))
								})
							})

						ui.For(toolsMemo, func(t agentconf.MCPToolInfo) string {
							return t.Name
						}, func(t agentconf.MCPToolInfo) {
							toolKey := mcpKey + "-tool-" + t.Name
							ui.Row().Key(toolKey).
								Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Center)).
								Children(func() {
									ui.Text("• "+t.Name).
										Style(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(500), style.TextColor(ThemePrimaryText()))
									if t.Description != "" {
										ui.Text("- "+t.Description).
											Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
									}

									ui.Spacer()

									if srvVal.ReadOnly {
										return
									}
									mcpToolColumn(toolKey+"-disable-col", func() {
										toggleFunc(
											func(st *SettingsState) (bool, bool) {
												st.domainSignal(settingsDomainMCP).Get()
												uiSt.mu.Lock()
												on := uiSt.disabledTools[srvVal.Name][t.Name]
												uiSt.mu.Unlock()
												return on, false
											},
											func(st *SettingsState, on bool) {
												setMCPToolFlag(uiSt, uiSt.disabledTools, srvVal.Name, t.Name, on)
												st.publish(settingsDomainMCP)
											},
										).render(st, setting{ID: toolKey + "-disable", Title: locale.T("setExtDisableItem", "name", t.Name)})
									})

									mcpToolColumn(toolKey+"-approve-col", func() {
										toggleFunc(
											func(st *SettingsState) (bool, bool) {
												st.domainSignal(settingsDomainMCP).Get()
												uiSt.mu.Lock()
												on := uiSt.autoApproveTools[srvVal.Name][t.Name]
												uiSt.mu.Unlock()
												return on, false
											},
											func(st *SettingsState, on bool) {
												setMCPToolFlag(uiSt, uiSt.autoApproveTools, srvVal.Name, t.Name, on)
												st.publish(settingsDomainMCP)
											},
										).render(st, setting{ID: toolKey + "-approve", Title: locale.T("setExtAutoApproveItem", "name", t.Name)})
									})
								})
						})
					case "err":
						ui.Text(locale.T("setExtMcpProbeFailed", "err", k.errMsg)).
							Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()))
						ui.Row().Key(mcpKey + "-tools-retry-row").
							Children(func() {
								reprobeLabel := locale.T("setExtMcpReprobe")
								retryBtn := ui.ButtonBase().Key(mcpKey + "-btn-tools-retry").
									Label(reprobeLabel).
									Style(mcpSmallBtnStyle())
								focusRing(retryBtn)
								retryBtn.OnClick(func() {
									resetMCPToolProbe(uiSt, serverKey)
									startMCPToolProbeIn(st, uiSt, projectDir, srvVal)
									st.publish(settingsDomainMCP)
								})
								retryBtn.Children(func() {
									ui.Text(reprobeLabel).
										Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeAccent()))
								})
							})
					case "probed":
						ui.Text(locale.T("setExtMcpNoTools")).
							Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
					default:
						ui.Text(locale.T("setExtMcpVisibleAfterConnect")).
							Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
					}
				})
			})
	})
}

const mcpToolColWidth = float32(88)

// mcpToolColumn 为工具列表的表头、批量行与各工具行提供固定宽度的居中列，保证开关与表头纵向对齐。
func mcpToolColumn(key string, content func()) ui.Element {
	return ui.Row().Key(key).
		Style(style.Width(mcpToolColWidth), style.NoShrink(true), style.Justify(style.Center), style.Align(style.Center)).
		Children(content)
}

// setMCPToolFlag 更新某服务下某工具的开关状态，并把整份策略持久化到文件。
