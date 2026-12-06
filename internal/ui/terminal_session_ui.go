package mcodeui

import (
	"context"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// terminalSessionAgentName 返回终端会话所属代理的显示名称。
func terminalSessionAgentName(agent string) string {
	switch strings.ToLower(strings.TrimSpace(agent)) {
	case "claude", "anthropic":
		return "Claude Code"
	case "codex", "openai":
		return "Codex"
	default:
		if name := providerDisplayName(agent); name != "" {
			return name
		}
		return agent
	}
}

// terminalPreviewAgent 把会话 Provider 归一化为 nativesess 支持的代理名；不支持时返回空串。
func terminalPreviewAgent(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "claude", "anthropic":
		return "claude"
	case "codex", "openai":
		return "codex"
	default:
		return ""
	}
}

// threadProjectIDLocked 查找会话所属项目 ID；调用方需持有 s.mu。
func (s *chatState) threadProjectIDLocked(threadID string, th Thread) string {
	if th.ProjectID != "" {
		return th.ProjectID
	}
	for pid, list := range s.threadsByProj {
		for i := range list {
			if list[i].ID == threadID {
				return pid
			}
		}
	}
	return ""
}

// terminalOriginPreviewTurns 返回已缓存的原会话近期消息；缓存未命中时在后台异步加载并触发重绘。
func (s *chatState) terminalOriginPreviewTurns(threadID, projectID, agent, sessionID string) []TerminalTurn {
	if s == nil || threadID == "" || projectID == "" || agent == "" || sessionID == "" {
		return nil
	}
	tc, ok := s.client.(terminalSessionClient)
	if !ok {
		return nil
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	if turns, cached := s.terminalOriginPreview[threadID]; cached {
		var out []TerminalTurn
		if len(turns) > 0 {
			out = make([]TerminalTurn, len(turns))
			copy(out, turns)
		}
		s.mu.Unlock()
		return out
	}
	if s.terminalOriginPreviewLoading[threadID] {
		s.mu.Unlock()
		return nil
	}
	if s.terminalOriginPreviewLoading == nil {
		s.terminalOriginPreviewLoading = make(map[string]bool)
	}
	s.terminalOriginPreviewLoading[threadID] = true
	s.mu.Unlock()

	go func() {
		turns, err := tc.TerminalSessionPreview(context.Background(), projectID, agent, sessionID)
		s.mu.Lock()
		delete(s.terminalOriginPreviewLoading, threadID)
		if s.closed {
			s.mu.Unlock()
			return
		}
		if s.terminalOriginPreview == nil {
			s.terminalOriginPreview = make(map[string][]TerminalTurn)
		}
		var cloned []TerminalTurn
		if err == nil && len(turns) > 0 {
			cloned = make([]TerminalTurn, len(turns))
			copy(cloned, turns)
		}
		// 失败或空结果也写入缓存，避免后续帧反复起 goroutine。
		s.terminalOriginPreview[threadID] = cloned
		s.mu.Unlock()
		if len(cloned) > 0 {
			s.publishTimeline()
			s.invalidate()
		}
	}()
	return nil
}

func (s *chatState) publishTerminalSessions() {
	s.publishRevision(&s.terminalSessionsPub)
}

// refreshTerminalSessions 在后台刷新指定项目的终端会话列表并写入缓存。
func (s *chatState) refreshTerminalSessions(projectID string) {
	if s == nil || projectID == "" {
		return
	}
	tc, ok := s.client.(terminalSessionClient)
	if !ok {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.terminalSessionsSeq == nil {
		s.terminalSessionsSeq = make(map[string]uint64)
	}
	s.terminalSessionsSeq[projectID]++
	reqSeq := s.terminalSessionsSeq[projectID]
	s.mu.Unlock()

	go func() {
		list, err := tc.TerminalSessions(context.Background(), projectID)
		s.mu.Lock()
		if s.closed || s.terminalSessionsSeq[projectID] != reqSeq {
			s.mu.Unlock()
			return
		}
		if err == nil {
			if s.terminalSessions == nil {
				s.terminalSessions = make(map[string][]TerminalSession)
			}
			cloned := make([]TerminalSession, len(list))
			copy(cloned, list)
			s.terminalSessions[projectID] = cloned
		}
		s.mu.Unlock()
		if err == nil {
			s.publishTimeline()
			s.publishTerminalSessions()
			s.invalidate()
		}
	}()
}

// cachedTerminalSessions 返回项目缓存的终端会话副本，只在内存读取、不触发 IO。
func (s *chatState) cachedTerminalSessions(projectID string) []TerminalSession {
	if s == nil || projectID == "" {
		return nil
	}
	s.mu.Lock()
	list := s.terminalSessions[projectID]
	if len(list) == 0 {
		s.mu.Unlock()
		return nil
	}
	out := make([]TerminalSession, len(list))
	copy(out, list)
	s.mu.Unlock()
	return out
}

func (s *chatState) openTerminalSessionsModal(projectID string) {
	if s == nil || projectID == "" {
		return
	}
	s.mu.Lock()
	s.terminalSessionsAllOpen = true
	s.terminalSessionsProject = projectID
	s.mu.Unlock()
	s.publishTerminalSessions()
	s.invalidate()
	s.refreshTerminalSessions(projectID)
}

func (s *chatState) closeTerminalSessionsModal() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.terminalSessionsAllOpen = false
	s.terminalSessionsProject = ""
	s.mu.Unlock()
	s.publishTerminalSessions()
	s.invalidate()
}

// resumeTerminalSession 在后台接续选中的终端会话，成功后刷新列表并按新建会话的方式切入该会话。
func (s *chatState) resumeTerminalSession(projectID string, session TerminalSession) {
	if s == nil || projectID == "" || session.ID == "" {
		return
	}
	tc, ok := s.client.(terminalSessionClient)
	if !ok {
		return
	}
	inflightKey := projectID + "\x00" + session.ID
	s.mu.Lock()
	if s.closed || s.terminalResumeInflight[inflightKey] {
		s.mu.Unlock()
		return
	}
	if s.terminalResumeInflight == nil {
		s.terminalResumeInflight = make(map[string]bool)
	}
	s.terminalResumeInflight[inflightKey] = true
	seq := s.watchSeq
	s.mu.Unlock()
	s.publishTerminalSessions()
	s.invalidate()

	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.terminalResumeInflight, inflightKey)
			s.mu.Unlock()
			s.publishTerminalSessions()
			s.invalidate()
		}()

		ctx := context.Background()
		threadID, err := tc.ResumeTerminalSession(ctx, projectID, session)
		if err != nil {
			s.setToast(locale.T("cmpErrResumeTerminalSession", "err", err.Error()))
			return
		}

		s.mu.Lock()
		if session.Active && threadID != "" {
			if s.resumedTerminalBranches == nil {
				s.resumedTerminalBranches = make(map[string]bool)
			}
			s.resumedTerminalBranches[threadID] = true
		}
		if list := s.terminalSessions[projectID]; len(list) > 0 {
			filtered := make([]TerminalSession, 0, len(list))
			for _, item := range list {
				if item.ID != session.ID {
					filtered = append(filtered, item)
				}
			}
			s.terminalSessions[projectID] = filtered
		}
		if s.terminalSessionsAllOpen && s.terminalSessionsProject == projectID {
			s.terminalSessionsAllOpen = false
			s.terminalSessionsProject = ""
		}
		s.mu.Unlock()
		s.publishTerminalSessions()

		if err := s.refreshProjectThreads(ctx, projectID); err != nil {
			s.setToast(locale.T("cmpErrFetchChats", "err", err.Error()))
		}
		s.refreshTerminalSessions(projectID)
		if threadID != "" {
			s.selectThreadState(threadID, true, &seq)
		}
	}()
}

func renderTerminalSessionRow(s *chatState, projectID string, sess TerminalSession, scope string) {
	rowKey := "terminal-session-row-" + scope + "-" + sess.ID
	title := strings.TrimSpace(sess.Title)
	if title == "" {
		title = sess.ID
	}

	inflightKey := projectID + "\x00" + sess.ID
	s.mu.Lock()
	disabled := s.terminalResumeInflight[inflightKey]
	s.mu.Unlock()

	rowHovered := ui.NewSignal(false)
	row := ui.ButtonBase().Key(rowKey).
		Label(title).
		Tooltip(title).
		Disabled(disabled).
		Style(style.Dynamic(func() style.Attr {
			st := style.Of(
				style.Width(style.Fill),
				style.Radius(RadiusMD),
				style.Padding(Space2, Space3), motionListItem(),
			)
			if !disabled {
				pressed := motionPressScale(true)
				st = style.Of(st, motionPressScale(false))
				st = style.Of(st, style.Pressed(pressed))
				if rowHovered.Get() {
					st = style.Of(st, style.Background(ThemeHover()))
				}
			} else {
				st = style.Of(st, style.Opacity(settingsRowDisabledOpacity))
			}
			return st
		})).
		OnHover(rowHovered.Set)
	focusRing(row)
	row.OnClick(func() {
		s.resumeTerminalSession(projectID, sess)
	})

	row.Children(func() {
		ui.Row().Key(rowKey+"-content").
			Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space3)).
			Children(func() {
				ui.Box().Key(rowKey+"-icon").
					Style(style.Width(IconLG), style.Height(IconLG), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
					Children(func() {
						if sess.Active {
							renderRunningGlyph(rowKey+"-running", IconSM, ThemeAccent())
						} else {
							renderProviderIcon(sess.Agent, IconSM)
						}
					})

				ui.Column().Key(rowKey+"-main").
					Style(style.Grow(1), style.MinWidth(0), style.Gap(Space0)).
					Children(func() {
						ui.Text(title).
							Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemePrimaryText()), style.SingleLine(true), style.Ellipsis("…"))

						ui.Row().Key(rowKey+"-meta").
							Style(style.Align(style.Center), style.Gap(Space2)).
							Children(func() {
								ui.Text(terminalSessionAgentName(sess.Agent)).
									Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
								if sess.Active {
									ui.Row().Key(rowKey+"-active-tag").
										Style(style.Height(ControlKbd), style.Padding(0, Space2), style.Radius(RadiusPill), style.Background(ThemeAccentSubtle()), style.Align(style.Center)).
										Children(func() {
											ui.Text(locale.T("cmpTerminalSessionsRunningBranch")).
												Style(style.FontSize(uiFont(TypeCaption)), style.FontWeight(style.Weight(weightFor(500))), style.TextColor(ThemeAccent()), style.SingleLine(true))
										})
								}
							})
					})

				if !sess.UpdatedAt.IsZero() {
					ui.Text(formatRelativeTime(sess.UpdatedAt)).
						Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeTertiaryText()), style.SingleLine(true), style.NoShrink(true))
				}
			})
	})
}

// renderTerminalSessionsModal 渲染「全部」终端会话列表弹窗（使用 modalDragModal / ui.DialogBase）。
func renderTerminalSessionsModal(s *chatState) {
	if s == nil {
		return
	}
	if s.uiContext() == nil {
		s.bindUIContext(ui.Current())
	}
	viewSig := s.revisionSignal(&s.terminalSessionsPub)
	readOpen := func() (bool, string) {
		viewSig.Get()
		s.selectionSignal().Get()
		s.mu.Lock()
		open := s.terminalSessionsAllOpen
		projectID := s.terminalSessionsProject
		s.mu.Unlock()
		return open, projectID
	}
	s.mu.Lock()
	initOpen := s.terminalSessionsAllOpen
	s.mu.Unlock()
	if !initOpen {
		modalDragReset(modalDragTerminalSessions)
	}
	openSig := ui.NewSignal(initOpen)
	ui.Watch(func() bool {
		open, _ := readOpen()
		return open
	}, func(on, _ bool) {
		if !on {
			modalDragReset(modalDragTerminalSessions)
		}
		if openSig.Peek() != on {
			openSig.Set(on)
		}
	})
	ui.Watch(openSig.Get, func(on, prev bool) {
		if prev && !on {
			modalDragReset(modalDragTerminalSessions)
			s.closeTerminalSessionsModal()
		}
	})

	winSize := ui.Current().Size()
	modalDragModal(modalDragTerminalSessions, openSig, func() {
		ui.Column().Key("terminal-sessions-modal-card").
			Style(style.Width(settingsSheetNarrowWidth), style.Background(ThemeSurfacePopover()), style.BorderWidth(Hairline), style.BorderColor(ThemeBorder()), style.Radius(RadiusLG), style.Overflow(style.Clip), motionDialog()).
			Children(func() {
				modalDragHandle(modalDragTerminalSessions, ui.Row().Key("terminal-sessions-modal-head").
					Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Padding(Space4, Space4, Space3, Space4)).
					Children(func() {
						ui.Text(locale.T("cmpTerminalSessionsModalTitle")).
							Style(style.FontSize(uiFont(TypeTitle)), style.FontWeight(style.Weight(weightFor(600))), style.TextColor(ThemePrimaryText()), style.SingleLine(true))

						closeHovered := ui.NewSignal(false)
						closeBtn := ui.ButtonBase().Key("terminal-sessions-modal-close").
							Label(locale.T("commonClose")).
							Style(style.Dynamic(func() style.Attr {
								st := style.Of(style.Width(ControlMD), style.Height(ControlMD), style.Radius(RadiusSM), style.Align(style.Center), style.Justify(style.Center))
								if closeHovered.Get() {
									st = style.Of(st, style.Background(ThemeHover()))
								}
								return st
							})).
							OnHover(closeHovered.Set).
							OnClick(func() {
								s.closeTerminalSessionsModal()
							})
						focusRing(closeBtn)
						closeBtn.Children(func() {
							ui.Icon(IconX()).
								Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeSecondaryText()))
						})
					}))

				ui.Box().Key("terminal-sessions-modal-divider").
					Style(style.Height(Hairline), style.Width(style.Fill), style.Background(ThemeHairline()))

				ui.ScrollView().Key("terminal-sessions-modal-scroll").
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.MaxHeight(composerCardMaxHeight(winSize.Get().Height)), style.Width(style.Fill), style.Padding(Space3))
					})).
					Children(func() {
						ui.Dynamic(func() {
							_, projectID := readOpen()
							sessions := s.cachedTerminalSessions(projectID)
							ui.Column().Key("terminal-sessions-modal-list").
								Style(style.Width(style.Fill), style.Gap(Space0)).
								Children(func() {
									if len(sessions) == 0 {
										ui.Text(locale.T("cmpTerminalSessionsEmpty")).Style(style.Padding(Space3), style.TextColor(ThemeSecondaryText()))
									}
									for _, sess := range sessions {
										renderTerminalSessionRow(s, projectID, sess, "modal")
									}
								})
						})
					})
			})
	})
}
