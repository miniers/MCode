package mcodeui

import (
	"context"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/agentconf"
	"mcode/internal/locale"
	"mcode/internal/mcp"
)

// mcpMenuCacheTTL 是单个项目目录 MCP 扫描结果的缓存有效期（与技能扫描一致，1 分钟）。
const mcpMenuCacheTTL = 60 * time.Second

// 附件入口浮层的 Lucide 图标（上传、剪贴板、MCP 服务器）。
var (
	iconAttachUpload    = parseLucideSVG(`<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="17 8 12 3 7 8"/><line x1="12" y1="3" x2="12" y2="15"/>`)
	iconAttachClipboard = parseLucideSVG(`<rect width="8" height="4" x="8" y="2" rx="1" ry="1"/><path d="M16 4h2a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h2"/>`)
	iconAttachServer    = parseLucideSVG(`<rect x="2" y="2" width="20" height="8" rx="2"/><rect x="2" y="14" width="20" height="8" rx="2"/><line x1="6" y1="6" x2="6.01" y2="6"/><line x1="6" y1="18" x2="6.01" y2="18"/>`)
)

// mcpMenuCacheEntry 是单个项目目录的 MCP 扫描缓存。
type mcpMenuCacheEntry struct {
	servers  []agentconf.MCPServer
	loadedAt time.Time
	loading  bool
	err      error
}

// mcpMenuCache 按项目路径缓存 MCP 服务器列表。与技能缓存同构：磁盘扫描结果，与后端会话无关，
// 因此放包级缓存而不是 chatState 字段。
var mcpMenuCache = struct {
	mu      sync.Mutex
	entries map[string]*mcpMenuCacheEntry
}{entries: make(map[string]*mcpMenuCacheEntry)}

// scanMCPMenuServers 是 MCP 扫描入口，测试里替换成固定列表以隔离磁盘。
var scanMCPMenuServers = agentconf.ScanMCP

// resetMCPMenuCache 清空 MCP 菜单缓存，仅供测试在替换 scanMCPMenuServers 后隔离用例。
func resetMCPMenuCache() {
	mcpMenuCache.mu.Lock()
	mcpMenuCache.entries = make(map[string]*mcpMenuCacheEntry)
	mcpMenuCache.mu.Unlock()
}

// mcpMenuServersForProject 返回 projectPath 下缓存的 MCP 服务器列表，第二项表示缓存是否就绪。
// 未命中或已过期时启动一次后台扫描，扫描结束后 invalidate() 触发重绘。
func (s *chatState) mcpMenuServersForProject(projectPath string) ([]agentconf.MCPServer, bool) {
	now := time.Now()

	mcpMenuCache.mu.Lock()
	if mcpMenuCache.entries == nil {
		mcpMenuCache.entries = make(map[string]*mcpMenuCacheEntry)
	}
	if entry := mcpMenuCache.entries[projectPath]; entry != nil {
		if entry.loading || now.Sub(entry.loadedAt) < mcpMenuCacheTTL {
			servers, ready := entry.servers, !entry.loading
			mcpMenuCache.mu.Unlock()
			return servers, ready
		}
	}
	entry := &mcpMenuCacheEntry{loading: true}
	mcpMenuCache.entries[projectPath] = entry
	mcpMenuCache.mu.Unlock()

	opts := agentconf.Options{
		Home:       skillScanHome(),
		ProjectDir: projectPath,
		DataDir:    resolveDataDirFallback(),
	}

	go func() {
		servers, err := scanMCPMenuServers(opts)

		mcpMenuCache.mu.Lock()
		if cur := mcpMenuCache.entries[projectPath]; cur == entry {
			cur.loading = false
			cur.loadedAt = time.Now()
			cur.err = err
			if err == nil {
				cur.servers = servers
			}
		}
		mcpMenuCache.mu.Unlock()

		if s != nil {
			s.publishComposerMCPMenu()
			s.invalidate()
		}
	}()

	return nil, false
}

// threadMCPProviders 记录支持「按会话停用 MCP」的 provider（后端注入时会读 Thread.MCPDisabled 的那些）。
// 其余 provider 没有这条链路：菜单入口置灰并说明，不做看着生效、实际没生效的假开关。
var threadMCPProviders = map[string]bool{
	"acp":         true,
	"agy":         true,
	"claude":      true,
	"codex":       true,
	"commandcode": true,
	"copilot":     true,
	"mcode":       true,
	"openai":      true,
	"pi":          true,
}

// providerSupportsThreadMCP 判断 provider 是否支持按会话启停外部 MCP；pi 的 "pi:" 端点前缀先归一。
func providerSupportsThreadMCP(provider string) bool {
	if provider == "" {
		return false
	}
	if base, ok := strings.CutPrefix(provider, "pi:"); ok && base != "" {
		provider = "pi"
	}
	return threadMCPProviders[provider]
}

// threadSupportsThreadMCP 判断当前会话的 Agent 是否支持按会话启停外部 MCP。
func (s *chatState) threadSupportsThreadMCP(threadID string) bool {
	s.mu.Lock()
	provider := ""
	th, ok := s.threadSnapshotLocked(threadID)
	if ok {
		provider = th.Provider
	}
	s.mu.Unlock()
	return providerSupportsThreadMCP(provider)
}

// openThreadMCPMenu 进入 MCP 二级页：先把会话当前的禁用集合拷进待提交缓冲区，
// 用户勾选后点「应用」才真正下发，避免一次点击就改掉会话配置。
func (s *chatState) openThreadMCPMenu(threadID string) {
	if !s.threadSupportsThreadMCP(threadID) {
		s.setToast(locale.T("cmpMCPAgentUnsupported"))
		return
	}
	s.mu.Lock()
	th, ok := s.threadSnapshotLocked(threadID)
	s.mu.Unlock()
	pending := make(map[string]bool)
	if ok {
		for _, key := range th.MCPDisabled {
			pending[key] = true
		}
	}
	s.composerView.mcpPendingDisabled = pending
	setMCPMenuVisited(s, true)
	s.composerView.mcpMenuOpen = true
	s.publishComposerMCPMenu()
	s.invalidate()
}

// applyThreadMCPDisabled 下发会话级的 MCP 禁用集合；成功后同步本地会话记录并提示，
// 失败保留待提交状态以便重试（不假装已经生效）。
func (s *chatState) applyThreadMCPDisabled(threadID string, keys []string) {
	if threadID == "" {
		return
	}
	s.mu.Lock()
	if s.composerView.mcpSaving {
		s.mu.Unlock()
		return
	}
	s.composerView.mcpSaving = true
	s.mu.Unlock()
	s.publishComposerMCPMenu()
	s.invalidate()

	sorted := append([]string(nil), keys...)
	sort.Strings(sorted)

	go func() {
		err := s.client.SetThreadMCPDisabled(context.Background(), threadID, sorted)
		s.mu.Lock()
		s.composerView.mcpSaving = false
		if err == nil {
			for i := range s.threads {
				if s.threads[i].ID == threadID {
					s.threads[i].MCPDisabled = append([]string(nil), sorted...)
				}
			}
			for proj := range s.threadsByProj {
				list := s.threadsByProj[proj]
				for i := range list {
					if list[i].ID == threadID {
						list[i].MCPDisabled = append([]string(nil), sorted...)
					}
				}
			}
		}
		s.mu.Unlock()
		if err != nil {
			s.setToast(locale.T("cmpMCPSaveFailed", "err", err.Error()))
		} else {
			s.publishCatalog()
			s.setToast(locale.T("cmpMCPSaved"))
		}
		s.publishComposerMCPMenu()
		s.invalidate()
	}()
}

// mcpMenuSaving 返回会话 MCP 设置是否正在下发（受 s.mu 保护，供渲染路径读取）。
func (s *chatState) mcpMenuSaving() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.composerView.mcpSaving
}

// renderAttachMenuPanel 渲染附件按钮浮层的内容：
// 一级页从上到下依次为「选择文件或文件夹…」「粘贴剪贴板内容」「最近下载」（可折叠，默认展开）与「MCP 服务器」入口；
// 点「MCP 服务器」后在同一浮层切到二级页，点返回回到一级页。
func renderAttachMenuPanel(s *chatState, threadID string, onClose func()) {
	c := ui.Current()
	s.bindUIContext(c)
	ui.OnCleanup(func() {
		if !s.composerView.mcpMenuOpen {
			setMCPMenuVisited(s, false)
		}
	})

	mcpOpen := ui.NewMemo(func() bool {
		if s == nil {
			return false
		}
		_ = s.composerMCPMenuSignal().Get()
		return s.composerView.mcpMenuOpen
	})
	ui.Column().Style(style.Width(style.Fill)).Children(func() {
		ui.Show(mcpOpen, func() {
			renderMCPSelectionPanel(s, threadID, func() {
				s.composerView.mcpMenuOpen = false
				s.publishComposerMCPMenu()
				s.invalidate()
			})
		}, func() {
			renderAttachPrimaryMenuBody(s, threadID, onClose)
		})
	})
}

func renderAttachPrimaryMenuBody(s *chatState, threadID string, onClose func()) {
	var panelTrans style.Attr
	if mcpMenuVisited(s) {
		panelTrans = motionTransition(ui.Transition{
			Animation: ui.Animation{Duration: DurSnap, Ease: EaseSnap},
			Colors:    true,
			Opacity:   true,
			Pose:      true,
		}, style.Of(style.X(-motionRiseOffset*2), style.Opacity(0)), style.Attr{})
	}

	panel := ui.Column().Key("composer-attach-menu")
	if !isAppFlyoutServices(ui.Current()) {
		panel = popoverCard(panel)
	}
	panel.Style(style.Width(360), style.Padding(Space3), style.Gap(Space1), panelTrans)

	panel.Children(func() {
		// 主操作：选择文件或文件夹…
		pickBtn := ui.ButtonBase().Key("composer-attach-pick-files").
			Label(locale.T("cmpAttachPickFiles")).
			Style(style.Dynamic(func() style.Attr {
				return style.Of(
					style.Width(style.Fill), style.Height(ControlLG), style.Radius(RadiusSM),
					style.Padding(0, Space3), style.Justify(style.Start), composerHoverBgStyle(false, false),
				)
			})).
			OnClick(func() {
				promptChooseFiles(s)
				if onClose != nil {
					onClose()
				}
			})
		focusRing(pickBtn)
		pickBtn.Children(func() {
			ui.Row().Key("composer-attach-pick-files-row").
				Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space3)).
				Children(func() {
					ui.Icon(iconAttachUpload).
						Style(style.Width(IconMD), style.Height(IconMD), style.TextColor(ThemeAccent()), style.NoShrink(true))
					ui.Text(locale.T("cmpAttachPickFiles")).
						Style(style.FontSize(uiFont(TypeBody)), style.FontWeight(style.Weight(weightFor(500))), style.TextColor(ThemePrimaryText()), style.Grow(1), style.SingleLine(true))
				})
		})

		// 次操作：粘贴剪贴板内容（与 ⌘V 走相同的剪贴板附件入口）
		pasteBtn := ui.ButtonBase().Key("composer-attach-paste-clipboard").
			Label(locale.T("cmpAttachPasteClipboard")).
			Style(style.Dynamic(func() style.Attr {
				return style.Of(
					style.Width(style.Fill), style.Height(ControlLG), style.Radius(RadiusSM),
					style.Padding(0, Space3), style.Justify(style.Start), composerHoverBgStyle(false, false),
				)
			})).
			OnClick(func() {
				if s != nil {
					if !s.tryPasteImage() {
						s.setToast(locale.T("cmpAttachClipboardEmpty"))
					}
				}
				if onClose != nil {
					onClose()
				}
			})
		focusRing(pasteBtn)
		pasteBtn.Children(func() {
			ui.Row().Key("composer-attach-paste-clipboard-row").
				Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space3)).
				Children(func() {
					ui.Icon(iconAttachClipboard).
						Style(style.Width(IconMD), style.Height(IconMD), style.TextColor(ThemeSecondaryText()), style.NoShrink(true))
					ui.Text(locale.T("cmpAttachPasteClipboard")).
						Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemePrimaryText()), style.Grow(1), style.SingleLine(true))
					ui.Text(shortcutDisplay("⌘V")).
						Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeTertiaryText()), style.NoShrink(true))
				})
		})

		// 分隔线
		ui.Row().Key("composer-attach-divider-top").
			Style(style.Width(style.Fill), style.Height(Hairline), style.Background(ThemeDivider()), style.Margin(Space1, 0, Space1, 0))

		// 可折叠的「最近下载」分组
		renderDownloadsPanel(s, onClose)

		// 分隔线
		ui.Row().Key("composer-attach-divider-bottom").
			Style(style.Width(style.Fill), style.Height(Hairline), style.Background(ThemeDivider()), style.Margin(Space1, 0, Space1, 0))

		// 底部：MCP 服务器二级页入口
		renderMCPMenuEntry(s, threadID)
	})
}

// renderMCPMenuEntry 渲染附件浮层里的「MCP 服务器」入口行。
// 当前 Agent 不支持按会话启停时整行置灰并在行尾写明原因，点击只给提示。
func renderMCPMenuEntry(s *chatState, threadID string) {
	supportedMemo := ui.NewMemo(func() bool {
		if s == nil {
			return false
		}
		_ = s.catalogSignal().Get()
		return s.threadSupportsThreadMCP(threadID)
	})
	ui.Show(supportedMemo, func() {
		menuRow(menuRowProps{
			Key:      "composer-mcp-menu-entry",
			Label:    locale.T("cmpMCPTitle"),
			Icon:     iconAttachServer,
			Title:    locale.T("cmpMCPTitle"),
			Trailing: "›",
			OnClick: func() {
				s.openThreadMCPMenu(threadID)
			},
		}).Tooltip(locale.T("cmpMCPSelectTip"))
	}, func() {
		menuRow(menuRowProps{
			Key:      "composer-mcp-menu-entry",
			Label:    locale.T("cmpMCPTitle"),
			Icon:     iconAttachServer,
			Title:    locale.T("cmpMCPTitle"),
			Trailing: locale.T("cmpMCPUnsupportedBadge"),
			Disabled: true,
			OnClick: func() {
				s.openThreadMCPMenu(threadID)
			},
		}).Tooltip(locale.T("cmpMCPAgentUnsupported"))
	})
}

func mcpServersEqual(a, b []agentconf.MCPServer) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !reflect.DeepEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

// renderMCPSelectionPanel 渲染 MCP 逐会话选择页：顶部返回、中间服务器开关列表、底部「应用」。
// 只改本地待提交集合，点「应用」才调 SetThreadMCPDisabled。
func renderMCPSelectionPanel(s *chatState, threadID string, onBack func()) {
	type mcpPanelSnap struct {
		supported bool
		ready     bool
		saving    bool
		servers   []agentconf.MCPServer
	}
	snapMemo := ui.NewMemoFunc(func() mcpPanelSnap {
		if s != nil {
			_ = s.composerMCPMenuSignal().Get()
			_ = s.catalogSignal().Get()
		}
		supported := s.threadSupportsThreadMCP(threadID)
		s.mu.Lock()
		projectPath := s.projectPathForThreadLocked(threadID)
		s.mu.Unlock()
		var servers []agentconf.MCPServer
		ready := false
		if supported {
			servers, ready = s.mcpMenuServersForProject(projectPath)
		}
		return mcpPanelSnap{
			supported: supported,
			ready:     ready,
			saving:    s.mcpMenuSaving(),
			servers:   servers,
		}
	}, func(a, b mcpPanelSnap) bool {
		return a.supported == b.supported &&
			a.ready == b.ready &&
			a.saving == b.saving &&
			mcpServersEqual(a.servers, b.servers)
	})
	supportedMemo := ui.NewMemo(func() bool { return snapMemo.Get().supported })
	readyMemo := ui.NewMemo(func() bool { return snapMemo.Get().ready })
	hasServersMemo := ui.NewMemo(func() bool { return len(snapMemo.Get().servers) > 0 })
	savingMemo := ui.NewMemo(func() bool { return snapMemo.Get().saving })
	serversMemo := ui.NewMemoFunc(func() []agentconf.MCPServer { return snapMemo.Get().servers }, mcpServersEqual)

	panelTrans := motionTransition(ui.Transition{
		Animation: ui.Animation{Duration: DurSnap, Ease: EaseSnap},
		Colors:    true,
		Opacity:   true,
		Pose:      true,
	}, style.Of(style.X(motionRiseOffset*2), style.Opacity(0)), style.Attr{})

	panel := popoverCard(ui.Column().Key("composer-mcp-panel")).
		Style(style.Width(360), style.Padding(Space4), style.Gap(Space3), panelTrans)

	panel.Children(func() {
		// 标题栏：返回按钮 + 标题
		ui.Row().Key("composer-mcp-header").
			Style(style.Width(style.Fill), style.Height(ControlSM), style.Align(style.Center), style.Gap(Space2)).
			Children(func() {
				pressButton0 := ui.ButtonBase().Key("composer-mcp-back").
					Label(locale.T("cmpBack")).
					Tooltip(locale.T("cmpBack")).
					OnClick(onBack)
				pressButton0.Style(style.Dynamic(func() style.Attr {
					return style.Of(
						style.Height(ControlXS), style.Radius(RadiusPill), style.Padding(0, Space3),
						style.Background(style.Transparent),
						style.Hover(style.Background(ThemeHover())), composerPressStyle(true),
					)
				}))
				pressButton0.Children(func() {
					ui.Text(locale.T("cmpBackChevron")).
						Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
				})
				ui.Text(locale.T("cmpMCPTitle")).
					Style(style.FontSize(uiFont(TypeBody)), style.FontWeight(600), style.TextColor(ThemePrimaryText()))
			})

		ui.Show(supportedMemo, func() {
			ui.Show(readyMemo, func() {
				ui.Show(hasServersMemo, func() {
					ui.ScrollView().Key("composer-mcp-list").
						Style(style.MaxHeight(240)).
						Children(func() {
							ui.Column().Key("composer-mcp-rows").
								Style(style.Width(style.Fill), style.Gap(2)).
								FocusGroup(ui.Vertical).
								Children(func() {
									ui.For(serversMemo, func(srv agentconf.MCPServer) string {
										return mcp.EndpointKey(srv.Agent, srv.Scope, srv.Name)
									}, func(srv agentconf.MCPServer) {
										renderMCPSelectionRow(s, srv)
									})
								})
						})
				}, func() {
					ui.Text(locale.T("cmpMCPNoneFound")).
						Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.Padding(Space3, 0, Space3, 0))
				})
			}, func() {
				ui.Text(locale.T("cmpMCPLoading")).
					Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.Padding(Space3, 0, Space3, 0))
			})

			// 底部应用条：下发中置灰，避免重复提交。
			ui.Row().Key("composer-mcp-footer").
				Style(style.Width(style.Fill), style.Justify(style.End), style.Align(style.Center)).
				Children(func() {
					applyBtn := ui.ButtonBase().Key("composer-mcp-apply").
						Label(locale.T("cmpApply")).
						Tooltip(locale.T("cmpMCPApplyTip")).
						Disabled(savingMemo).
						OnClick(func() {
							s.applyThreadMCPDisabled(threadID, mcpDisabledKeys(s.composerView.mcpPendingDisabled))
						})
					applyBtn.Style(style.Dynamic(func() style.Attr {
						return style.Of(
							style.Height(ControlSM), style.Radius(RadiusLG), style.Padding(0, Space4),
							style.Background(ThemeAccent()), composerPressStyle(!savingMemo.Get()),
						)
					}))
					applyBtn.Children(func() {
						ui.Text(locale.T("cmpApply")).
							Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeOnAccent()))
					})
				})
		}, func() {
			ui.Text(locale.T("cmpMCPAgentUnsupportedPeriod")).
				Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.Padding(Space1, 0, Space1, 0))
		})
	})
}

// renderMCPSelectionRow 渲染单个 MCP 服务器的勾选行。
// 全局停用、未信任或只读的服务不可在这里改，行内直接写明原因。
func renderMCPSelectionRow(s *chatState, srv agentconf.MCPServer) {
	key := mcp.EndpointKey(srv.Agent, srv.Scope, srv.Name)
	locked, reason := mcpServerLockReason(srv)
	label := mcpServerRowLabel(srv)
	tooltip := mcpServerRowTooltip(srv, reason)
	if locked {
		menuRow(menuRowProps{
			Key:      "composer-mcp-row-" + key,
			Label:    label,
			Title:    label,
			Trailing: reason,
			Checked:  false,
			Disabled: true,
			OnClick: func() {
				s.setToast(reason)
			},
		}).Tooltip(tooltip)
		return
	}
	enabledMemo := ui.NewMemo(func() bool {
		if s != nil {
			_ = s.composerMCPMenuSignal().Get()
		}
		return !s.composerView.mcpPendingDisabled[key]
	})
	ui.Show(enabledMemo, func() {
		menuRow(menuRowProps{
			Key:     "composer-mcp-row-" + key,
			Label:   label,
			Title:   label,
			Checked: true,
			OnClick: func() {
				if s.composerView.mcpPendingDisabled == nil {
					s.composerView.mcpPendingDisabled = make(map[string]bool)
				}
				s.composerView.mcpPendingDisabled[key] = true
				s.publishComposerMCPMenu()
				s.invalidate()
			},
		}).Tooltip(tooltip)
	}, func() {
		menuRow(menuRowProps{
			Key:     "composer-mcp-row-" + key,
			Label:   label,
			Title:   label,
			Checked: false,
			OnClick: func() {
				if s.composerView.mcpPendingDisabled != nil {
					delete(s.composerView.mcpPendingDisabled, key)
				}
				s.publishComposerMCPMenu()
				s.invalidate()
			},
		}).Tooltip(tooltip)
	})
}

// mcpServerLockReason 判断服务是否被全局设置锁住，并给出可读原因。
func mcpServerLockReason(srv agentconf.MCPServer) (bool, string) {
	switch {
	case srv.ReadOnly:
		return true, locale.T("cmpReadOnly")
	case srv.Untrusted:
		return true, locale.T("cmpMCPNeedsTrust")
	case srv.Disabled:
		return true, locale.T("cmpMCPDisabledGlobally")
	}
	return false, ""
}

// mcpServerRowLabel 是列表行的显示名：名称 + 来源 Agent，避免同名服务分不清。
func mcpServerRowLabel(srv agentconf.MCPServer) string {
	name := srv.Name
	if name == "" {
		name = srv.URL
	}
	if srv.Agent == "" {
		return name
	}
	return name + " · " + srv.Agent
}

// mcpServerRowTooltip 是列表行的悬停说明：带来源与地址，锁住时补一句原因。
func mcpServerRowTooltip(srv agentconf.MCPServer, reason string) string {
	text := mcpServerRowLabel(srv)
	if srv.Source != "" {
		text += locale.T("cmpMCPSourceLine", "source", srv.Source)
	}
	if srv.URL != "" {
		text += "\n" + srv.URL
	} else if srv.Command != "" {
		text += "\n" + srv.Command
	}
	if reason != "" {
		text += locale.T("cmpMCPReasonLine", "reason", reason)
	}
	return text
}

// mcpDisabledKeys 把待提交的禁用集合展开成排序后的键列表（nil 表示全部启用）。
func mcpDisabledKeys(pending map[string]bool) []string {
	if len(pending) == 0 {
		return nil
	}
	keys := make([]string, 0, len(pending))
	for key, disabled := range pending {
		if disabled {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}
