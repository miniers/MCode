package mcodeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/locale"
)

const (
	projectHeroAvatarSize     float32 = 36
	projectHeroAvatarIconSize float32 = 18
	// 项目图标图片比文件夹图标略大，仍留出头像容器的内边距。
	projectHeroAvatarImageSize float32 = 24
	projectBranchIconSize      float32 = 11
	projectPopoverMinWidth     float32 = 240
	projectPopoverMaxWidth     float32 = 380
	projectPopoverMaxH         float32 = 320
)

var pageProject = settingsPage{
	ID:       "project",
	Title:    "项目",
	TitleKey: "setCoreNavProject",
	Icon:     IconFolder(),
	Keywords: []string{"project", "projects", "项目", "格式化", "检查", "命令", "记忆空间", "nowledge", "space", "脚本", "scripts", "技能", "skills", "mcp"},
	Sections: []settingsSection{
		{
			ID: "project.icon",
			Rows: []setting{
				{
					ID:       "row-project-icon",
					TitleKey: "setExtProjectIcon",
					Aliases:  []string{"图标", "头像", "favicon", "logo", "图片", "侧边栏"},
					Control:  custom(renderProjectIconRow),
				},
			},
		},
		{
			ID:       "project.commands",
			Title:    "子代理完成时检查",
			TitleKey: "setExtProjectSecCommands",
			Rows: []setting{
				{
					ID:       "row-swarm-format-command",
					TitleKey: "setExtSwarmFormatCmd",
					Aliases:  []string{"合并子代理改动前在其工作副本里运行的格式化命令。留空时 Go 项目会自动格式化改过的 .go 文件，其他项目不格式化。", "格式化", "合并前"},
					Control:  swarmProjectCommandControl{spec: formatProjectSpec},
				},
				{
					ID:       "row-swarm-review-check-command",
					TitleKey: "setExtSwarmReviewCheckCmd",
					Lock:     "swarm-review-bees",
					Aliases:  []string{"检查命令", "构建检查", "驳回", "工作副本", "合并前在子代理工作副本里运行，失败直接驳回；留空用全局默认，全局也为空时 Go 项目自动跑 go build 和 go vet"},
					Control:  swarmProjectCommandControl{spec: reviewCheckProjectSpec},
				},
				{
					ID:       "row-swarm-lead-check-command",
					TitleKey: "setExtSwarmLeadCheckCmd",
					Aliases:  []string{"主代理在最后一个子代理合并后要跑的命令，例如 bash scripts/check.sh --changed。留空表示保持现在的行为。", "合并后"},
					Control:  swarmProjectCommandControl{spec: leadCheckProjectSpec},
				},
			},
		},
		{
			ID:       "project.memory",
			Title:    "记忆空间",
			TitleKey: "setExtProjectSecMemory",
			Visible:  memoryBackendNmem,
			Rows: []setting{
				{
					ID:       "row-memory-space",
					TitleKey: "setExtProjectMemorySpace",
					Aliases:  []string{"记忆空间", "项目记忆空间", "Nowledge", "自动匹配", "空间", "项目"},
					Control:  projectMemorySpaceControl{},
				},
			},
		},
		{
			ID:           "project.scripts",
			Title:        "项目脚本",
			TitleKey:     "setExtProjectScripts",
			TitleFunc:    projectScriptsSectionTitle,
			HeaderAction: func(st *SettingsState) { renderProjectScriptsHeaderAction(st) },
			Visible:      projectHasThreads,
			Rows: []setting{
				{
					ID:      "row-project-scripts",
					Aliases: []string{"项目脚本", "脚本", "启动脚本", "worktree", "scripts", "编辑脚本"},
					Control: projectScriptsControl{},
				},
			},
		},
		{
			ID:        "project.skills",
			Title:     "项目技能",
			TitleKey:  "setExtProjectSkills",
			TitleFunc: projectSkillsSectionTitle,
			Rows: []setting{
				{
					ID:      "block-project-skills",
					Aliases: []string{"技能", "skill", "项目技能", "SKILL.md", "启用", "停用", "注入"},
					Control: customFullWidth(renderProjectSkillsBody),
				},
			},
		},
		{
			ID:        "project.mcp",
			Title:     "项目 MCP 服务",
			TitleKey:  "setExtProjectMCP",
			TitleFunc: projectMCPSectionTitle,
			Rows: []setting{
				{
					ID:      "block-project-mcp",
					Aliases: []string{"mcp", "项目 MCP", "服务器", "stdio", "http", "工具"},
					Control: customFullWidth(renderProjectMCPBody),
				},
			},
		},
	},
}

func init() {
	settingsTreePageDefs = append(settingsTreePageDefs, pageProject)
}

func chatCurrentThreadProjectIDLocked(chat *chatState) string {
	if chat == nil || chat.selectedThreadID == "" {
		return ""
	}
	for _, th := range chat.threads {
		if th.ID == chat.selectedThreadID {
			return th.ProjectID
		}
	}
	for pid, list := range chat.threadsByProj {
		for _, th := range list {
			if th.ID == chat.selectedThreadID {
				return pid
			}
		}
	}
	return ""
}

// projectPageSelection 解析项目页当前项目列表、选中项目、当前会话所属项目与客户端。
// 当没有显式选中且当前会话未绑定项目时，回退到首个项目并记录，保证 currentProjectDir() 同步指向它。
func projectPageSelection(st *SettingsState) (projects []Project, selected Project, client Client, ok bool) {
	if st == nil {
		return nil, Project{}, nil, false
	}
	st.mu.Lock()
	chat := st.chat
	selectedID := st.projectPageSelectedID
	st.mu.Unlock()
	if chat == nil {
		return nil, Project{}, nil, false
	}

	chat.mu.Lock()
	projects = append([]Project(nil), chat.projects...)
	client = chat.client
	threadProjID := chatCurrentThreadProjectIDLocked(chat)
	chat.mu.Unlock()

	if len(projects) == 0 {
		return nil, Project{}, client, false
	}

	if selectedID != "" {
		for _, p := range projects {
			if p.ID == selectedID {
				return projects, p, client, true
			}
		}
	}
	if threadProjID != "" {
		for _, p := range projects {
			if p.ID == threadProjID {
				if selectedID != "" {
					st.mu.Lock()
					st.projectPageSelectedID = ""
					st.mu.Unlock()
				}
				return projects, p, client, true
			}
		}
	}

	selected = projects[0]
	st.mu.Lock()
	st.projectPageSelectedID = selected.ID
	st.mu.Unlock()
	return projects, selected, client, true
}

func projectPickerOptions(projects []Project) (labels []string, labelToID map[string]string, idToLabel map[string]string) {
	nameCounts := make(map[string]int, len(projects))
	for _, p := range projects {
		nameCounts[p.Name]++
	}
	labels = make([]string, 0, len(projects))
	labelToID = make(map[string]string, len(projects))
	idToLabel = make(map[string]string, len(projects))
	for _, p := range projects {
		label := p.Name
		if nameCounts[p.Name] > 1 || label == "" {
			label = fmt.Sprintf("%s (%s)", p.Name, p.Path)
		}
		if _, exists := labelToID[label]; exists {
			label = fmt.Sprintf("%s (%s)", label, p.ID)
		}
		labels = append(labels, label)
		labelToID[label] = p.ID
		idToLabel[p.ID] = label
	}
	return labels, labelToID, idToLabel
}

func switchProjectPageSelection(st *SettingsState, chat *chatState, currentID, nextID string) {
	if st == nil || nextID == "" || nextID == currentID {
		return
	}
	// 先把旧项目尚未防抖落盘的命令草稿写回磁盘，避免目录切换时被清掉。
	st.flushTextSave(true)
	st.mu.Lock()
	st.projectPageSelectedID = nextID
	st.projectPageSwitchSeq++
	st.mu.Unlock()
	st.ensureAgentConfCurrent()
	ensureProjectScriptsPreview(chat, nextID, true, func() { st.publish(settingsDomainPage) })
	st.publish(settingsDomainPage)
}

func renderProjectInfoHeader(st *SettingsState, chat *chatState, projects []Project, selected Project) {
	monoFont := codeFontFamily(st.cfg.Appearance)
	displayName := strings.TrimSpace(selected.Name)
	if displayName == "" {
		displayName = selected.Path
	}

	var currentThreadProjID string
	if chat != nil {
		chat.mu.Lock()
		currentThreadProjID = chatCurrentThreadProjectIDLocked(chat)
		chat.mu.Unlock()
	}
	isCurrentSession := currentThreadProjID != "" && selected.ID == currentThreadProjID

	openSig := projectPickerOpenSignal(chat)
	_, _, idToLabel := projectPickerOptions(projects)

	ui.Row().Key("project-info-header").
		Style(ui.Style{Width: style.Fill, Padding: style.Pad(
			Space4, Space5), Radius: RadiusLG, Background: ThemeSurfaceCard(), BorderWidth: Hairline, BorderColor: ThemeHairline(), Align: style.Center, Gap: Space4}).
		Children(func() {
			ui.Row().Key("project-info-left").
				Style(ui.Style{Grow: 1, MinWidth: style.Px(
					0), Align: style.Center, Gap: Space3}).
				Children(func() {
					ui.Row().Key("project-info-avatar").
						Style(ui.Style{Width: style.Px(projectHeroAvatarSize), Height: style.Px(projectHeroAvatarSize), Radius: RadiusMD, Background: ThemeAccentSubtle(), Justify: style.Center, Align: style.Center, NoShrink: true}).
						Children(func() {
							ui.Dynamic(func() {
								st.domainSignal(settingsDomainPage).Get()
								if icon := projectIconOf(chat, selected.ID); icon != nil {
									ui.Image(func() ui.ImageSource { return icon }).
										Fit(ui.Contain).
										Style(ui.Style{Width: style.Px(projectHeroAvatarImageSize), Height: style.Px(projectHeroAvatarImageSize)})
									return
								}
								ui.Icon(IconFolder()).Style(ui.Style{Width: style.Px(projectHeroAvatarIconSize), Height: style.Px(projectHeroAvatarIconSize), TextColor: ThemeAccent()})
							})
						})

					ui.Column().Key("project-info-meta").Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Gap: Space1}).Children(func() {
						ui.Text(displayName).
							Style(ui.Style{FontSize: uiFont(TypeTitle), FontWeight: 600, TextColor: ThemePrimaryText(), MaxLines: 1})

						ui.Row().Key("project-info-sub-row").
							Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space2}).
							Children(func() {
								ui.Dynamic(func() {
									st.domainSignal(settingsDomainPage).Get()
									curBranch := cachedProjectBranch(chat, selected.ID)
									if curBranch != "" {
										ui.Row().Key("project-info-branch").
											Style(ui.Style{Align: style.Center, Gap: Space1, Padding: style.Pad(Space0, Space2), Radius: RadiusXS, Background: ThemeHover(), NoShrink: true}).
											Children(func() {
												ui.Icon(IconGitBranch()).Style(ui.Style{Width: style.Px(projectBranchIconSize), Height: style.Px(projectBranchIconSize), TextColor: ThemeTertiaryText()})
												ui.Text(curBranch).
													Style(ui.Style{Font: monoFont, FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxLines: 1})
											})
									}
								})
								if isCurrentSession {
									Badge("project-info-current-session", locale.T("setExtCurrentChat"), ToneAccent)
								}
								ui.Text(selected.Path).
									Style(ui.Style{Font: monoFont, FontSize: uiFont(TypeFootnote), TextColor: ThemeTertiaryText(), MaxLines: 1, Grow: 1, MinWidth: style.Px(

										0)})
							})
					})
				})

			switchProjLabel := locale.T("setExtSwitchProject")
			winActive := ui.Current().WindowActive()
			pickerBtn := ui.ButtonBase().Key("btn-project-picker").
				Style(func() ui.Style {
					colors := buttonColors{
						accent: ThemeAccent(), accentHover: ThemeAccentHover(), accentPressed: ThemeAccentPressed(),
						tertiary: ThemeTertiaryText(), overlaySelected: ThemeOverlaySelected(),
						overlayHover: ThemeOverlayHover(), overlayPressed: ThemeOverlayPressed(), danger: ThemeDanger(),
					}
					win := winActive.Get()
					active := openSig.Get()
					pressed := motionPressScale(true)
					pressed.Background = buttonBackground(ButtonSecondary, active, win, 1, 1, colors)
					return ui.Style{
						Height:      style.Px(ControlMD),
						Radius:      RadiusMD,
						Padding:     style.Pad(0, Space3, 0, Space3),
						Gap:         Space2,
						Align:       style.Center,
						NoShrink:    true,
						BorderWidth: Hairline,
						BorderColor: ThemeBorder(),
						Cursor:      style.CursorPointer,
						Background:  buttonBackground(ButtonSecondary, active, win, 0, 0, colors),
						Hover:       &ui.Style{Background: buttonBackground(ButtonSecondary, active, win, 1, 0, colors)},
						Pressed:     &pressed,
					}.With(motionPressScale(false))
				}).Label(switchProjLabel)

			focusRing(pickerBtn)
			pickerBtn.OnClick(func() {
				togglePopoverOpen(openSig)
				st.publish(settingsDomainPage)
			})
			pickerBtn.Children(func() {
				ui.Text(switchProjLabel).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText(), MaxLines: 1})
				ui.Icon(IconChevronDown()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSecondaryText(), NoShrink: true})
			})

			anchoredPopover(pickerBtn, anchoredPopoverProps{
				Key:       "project-picker-popover",
				Open:      openSig,
				Align:     BelowEnd,
				OnDismiss: func() { st.publish(settingsDomainPage) },
			}, func(_ ui.Element) {
				popoverCard(ui.Column().Key("project-picker-menu")).
					Style(ui.Style{MinWidth: style.Px(projectPopoverMinWidth), MaxWidth: style.Px(
						projectPopoverMaxWidth), Padding: style.Pad(

						Space1), Gap: Space0}).
					FocusGroup(ui.Vertical).
					Children(func() {
						ui.ScrollView().Key("project-picker-scroll").
							Style(ui.Style{Width: style.Fill, MaxHeight: style.Px(
								projectPopoverMaxH)}).
							Children(func() {
								ui.Column().Key("project-picker-list").Style(ui.Style{Width: style.Fill, Gap: Space0}).Children(func() {
									for _, p := range projects {
										proj := p
										isSelected := proj.ID == selected.ID
										optLabel := idToLabel[proj.ID]
										optBranch := cachedProjectBranch(chat, proj.ID)

										opt := ui.ButtonBase().Key("project-picker-opt-" + proj.ID).
											Style(func() ui.Style {
												st := ui.Style{
													Width:   style.Fill,
													Radius:  RadiusMD,
													Padding: style.Pad(Space2, Space3),
													Gap:     Space2,
													Align:   style.Center,
													Cursor:  style.CursorPointer,
												}
												if isSelected {
													st.Background = ThemeSelected()
												} else {
													st.Hover = &ui.Style{Background: ThemeHover()}
												}
												return st
											}).Label(optLabel)

										focusRing(opt)
										opt.OnClick(func() {
											openSig.Set(false)
											switchProjectPageSelection(st, chat, selected.ID, proj.ID)
										})
										opt.Children(func() {
											ui.Column().Key("project-picker-opt-main-" + proj.ID).
												Style(ui.Style{Grow: 1, MinWidth: style.Px(
													0), Gap: Space0}).
												Children(func() {
													ui.Row().Key("project-picker-opt-top-" + proj.ID).
														Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space2}).
														Children(func() {
															name := strings.TrimSpace(proj.Name)
															if name == "" {
																name = proj.Path
															}
															ui.Text(name).
																Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 500, TextColor: ThemePrimaryText(), MaxLines: 1})
															if optBranch != "" {
																Badge("project-picker-opt-branch-"+proj.ID, optBranch, ToneNeutral)
															}
															if currentThreadProjID != "" && proj.ID == currentThreadProjID {
																Badge("project-picker-opt-current-"+proj.ID, locale.T("setExtCurrent"), ToneAccent)
															}
														})
													ui.Text(proj.Path).
														Style(ui.Style{Font: monoFont, FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1})
												})
											if isSelected {
												ui.Icon(IconCheck()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeAccent(), NoShrink: true})
											}
										})
									}
								})
							})
					})
			})
		})
}

func renderPageProject(st *SettingsState) {
	st.bindUI(ui.Current())
	stateKey := func() string {
		st.domainSignal(settingsDomainPage).Get()
		_, selected, _, hasProjects := projectPageSelection(st)
		if !hasProjects {
			return ""
		}
		st.mu.Lock()
		switchSeq := st.projectPageSwitchSeq
		st.mu.Unlock()
		return fmt.Sprintf("%s#%d", selected.ID, switchSeq)
	}
	stateSig := ui.NewSignal(ui.Untrack(stateKey))
	ui.Watch(stateKey, func(next, _ string) {
		stateSig.Set(next)
	})

	ui.Dynamic(func() {
		st.domainSignal(settingsDomainCfg).Get()
		if stateSig.Get() == "" {
			SectionCard("project-empty-card", "", func() {
				ui.Box().Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space8, Space5)}).Children(func() {
					EmptyState(EmptyStateProps{
						Key:   "project-empty",
						Icon:  IconFolder(),
						Title: locale.T("setExtNoProjectsYet"),
					})
				})
			}).Label(locale.T("setCoreSectionCard", "key", "project.empty"))
			return
		}
		projects, selected, _, hasProjects := projectPageSelection(st)
		if !hasProjects {
			return
		}
		st.ensureAgentConfCurrent()

		st.mu.Lock()
		chat := st.chat
		switchSeq := st.projectPageSwitchSeq
		st.mu.Unlock()

		ui.Column().Key("project-page").Style(ui.Style{Width: style.Fill, Gap: settingsSectionGap}).Children(func() {
			renderProjectInfoHeader(st, chat, projects, selected)

			var enterAnim *ui.Animated
			if switchSeq > 0 {
				enterAnim = motionEnter(0)
			}
			content := ui.Column().Key("project-page-content").Style(func() ui.Style {
				colStyle := ui.Style{Width: style.Fill, Gap: settingsSectionGap}
				if enterAnim != nil {
					alpha := enterAnim.Get()
					if alpha < 1 {
						colStyle.Opacity = style.Frac(alpha)
						colStyle.Pose = style.Pose{Y: (1 - alpha) * motionRiseOffset}
					}
				}
				return colStyle
			})
			content.Children(func() {
				renderSettingsTreePage(st, pageProject)
			})
		})
	})
}

func chatProjectHasThreadsLocked(chat *chatState, projectID string) bool {
	if chat == nil || projectID == "" {
		return false
	}
	for i := range chat.threadsByProj[projectID] {
		if chat.threadsByProj[projectID][i].ID != "" {
			return true
		}
	}
	for i := range chat.threads {
		th := &chat.threads[i]
		if th.ProjectID == projectID && th.ID != "" {
			return true
		}
	}
	return false
}

func resolveProjectPageID(st *SettingsState) string {
	if st == nil {
		return ""
	}
	st.mu.Lock()
	chat := st.chat
	selectedID := st.projectPageSelectedID
	st.mu.Unlock()
	if chat == nil {
		return ""
	}
	chat.mu.Lock()
	defer chat.mu.Unlock()
	if len(chat.projects) == 0 {
		return ""
	}
	if selectedID != "" {
		for _, p := range chat.projects {
			if p.ID == selectedID {
				return p.ID
			}
		}
	}
	if threadProjID := chatCurrentThreadProjectIDLocked(chat); threadProjID != "" {
		for _, p := range chat.projects {
			if p.ID == threadProjID {
				return p.ID
			}
		}
	}
	return chat.projects[0].ID
}

func projectHasThreads(st *SettingsState) bool {
	projectID := resolveProjectPageID(st)
	if projectID == "" {
		return false
	}
	st.mu.Lock()
	chat := st.chat
	st.mu.Unlock()
	if chat == nil {
		return false
	}
	chat.mu.Lock()
	defer chat.mu.Unlock()
	return chatProjectHasThreadsLocked(chat, projectID)
}

func formatProjectCountTitle(base string, count int) string {
	if count <= 0 {
		return base
	}
	return fmt.Sprintf("%s (%d)", base, count)
}

func projectScriptsSectionTitle(st *SettingsState) string {
	_, selected, _, ok := projectPageSelection(st)
	if !ok {
		return locale.T("setExtProjectScripts")
	}
	st.mu.Lock()
	chat := st.chat
	st.mu.Unlock()
	scripts, _, _ := ensureProjectScriptsPreview(chat, selected.ID, false, func() { st.publish(settingsDomainPage) })
	if len(scripts) <= 0 {
		return locale.T("setExtProjectScripts")
	}
	return locale.T("setExtProjectScriptsCount", "count", len(scripts))
}

func projectSkillsSectionTitle(st *SettingsState) string {
	currentDir := st.currentProjectDir()
	projSkills, projLoaded, _, _ := st.projectSkillsSnapshot(currentDir)
	st.mu.Lock()
	scannedDir := st.agentConfProjectDir
	st.mu.Unlock()
	if currentDir != "" && !projLoaded && scannedDir != currentDir {
		return locale.T("setExtProjectSkills")
	}
	count := len(mergeSkills(projSkills))
	if count <= 0 {
		return locale.T("setExtProjectSkills")
	}
	return locale.T("setExtProjectSkillsCount", "count", count)
}

func projectMCPSectionTitle(st *SettingsState) string {
	currentDir := st.currentProjectDir()
	projServers, _, projLoaded, _, _ := st.projectMCPSnapshot(currentDir)
	st.mu.Lock()
	scannedDir := st.agentConfProjectDir
	st.mu.Unlock()
	if currentDir != "" && !projLoaded && scannedDir != currentDir {
		return locale.T("setExtProjectMCP")
	}
	if len(projServers) <= 0 {
		return locale.T("setExtProjectMCP")
	}
	return locale.T("setExtProjectMCPCount", "count", len(projServers))
}

func renderProjectScriptsHeaderAction(st *SettingsState) {
	_, selected, _, ok := projectPageSelection(st)
	if !ok {
		return
	}
	st.mu.Lock()
	chat := st.chat
	st.mu.Unlock()
	scripts, _, _ := ensureProjectScriptsPreview(chat, selected.ID, false, func() { st.publish(settingsDomainPage) })
	btnText := locale.T("setExtProjectAddScript")
	if len(scripts) > 0 {
		btnText = locale.T("setExtProjectEditScripts")
	}
	Button(ButtonOpts{
		Key:     "btn-project-scripts-header",
		Text:    btnText,
		Label:   btnText,
		Variant: ButtonSecondary,
		Size:    ControlSM,
		OnClick: func() {
			openScriptsSheetForProject(chat, selected.ID)
		},
	})
}

type projectScriptsControl struct{}

func (projectScriptsControl) render(st *SettingsState, s setting) {
	renderProjectScriptsControl(st, s.ID)
}

func renderProjectScriptsControl(st *SettingsState, rowID string) {
	col := ui.Column().Key(rowID).Style(ui.Style{Width: style.Fill})
	applySettingsRowFocus(col, rowID).Children(func() {
		ui.Dynamic(func() {
			st.domainSignal(settingsDomainPage).Get()
			st.domainSignal(settingsDomainCfg).Get()
			_, selected, _, ok := projectPageSelection(st)
			if !ok {
				return
			}
			st.mu.Lock()
			chat := st.chat
			st.mu.Unlock()

			scripts, loading, errText := ensureProjectScriptsPreview(chat, selected.ID, false, func() { st.publish(settingsDomainPage) })
			monoFont := codeFontFamily(st.cfg.Appearance)

			openEditor := func() {
				openScriptsSheetForProject(chat, selected.ID)
			}

			if loading && len(scripts) == 0 {
				ui.Row().Key("project-scripts-loading-row").
					Style(ui.Style{Width: style.Fill, Padding: style.Pad(settingsRowPadY, settingsRowPadX), MinHeight: style.Px(settingsRowMinHeight), Align: style.Center}).
					Children(func() {
						LoadingIndicator("project-scripts-loading", locale.T("setExtReading"), IconSM, ThemeSecondaryText())
					})
				return
			}
			if errText != "" && len(scripts) == 0 {
				ui.Row().Key("project-scripts-error-row").
					Style(ui.Style{Width: style.Fill, Padding: style.Pad(settingsRowPadY, settingsRowPadX), MinHeight: style.Px(settingsRowMinHeight), Align: style.Center, Gap: Space3}).
					Children(func() {
						ui.Text(errText).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), Grow: 1, MinWidth: style.Px(0)})
						editScriptsLabel := locale.T("setExtProjectEditScripts")
						Button(ButtonOpts{
							Key:     "btn-project-edit-scripts",
							Text:    editScriptsLabel,
							Label:   editScriptsLabel,
							Variant: ButtonSecondary,
							Size:    ControlSM,
							OnClick: openEditor,
						})
					})
				return
			}
			if len(scripts) == 0 {
				ui.Row().Key("project-scripts-empty").
					Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space5, settingsRowPadX), Align: style.Center, Justify: style.SpaceBetween, Gap: Space3}).
					Children(func() {
						ui.Row().Key("project-scripts-empty-left").
							Style(ui.Style{Align: style.Center, Gap: Space3}).
							Children(func() {
								ui.Icon(IconTerminal()).Style(ui.Style{Width: style.Px(IconMD), Height: style.Px(IconMD), TextColor: ThemeTertiaryText()})
								ui.Text(locale.T("setExtNoProjectScripts")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeTertiaryText()})
							})
						addLabel := locale.T("commonAdd")
						Button(ButtonOpts{
							Key:     "btn-project-add-script-empty",
							Icon:    IconPlus(),
							Text:    addLabel,
							Label:   addLabel,
							Variant: ButtonSecondary,
							Size:    ControlSM,
							OnClick: openEditor,
						})
					})
				return
			}

			for i, sc := range scripts {
				if i > 0 {
					renderSettingsDivider(fmt.Sprintf("project-script-divider-%d", i))
				}
				name := strings.TrimSpace(sc.Name)
				if name == "" {
					name = locale.T("setExtUnnamedScript")
				}
				rowBtn := ui.ButtonBase().Key(fmt.Sprintf("project-script-row-%d", i)).
					Style(ui.Style{
						Width:     style.Fill,
						Padding:   style.Pad(settingsRowPadY, settingsRowPadX),
						MinHeight: style.Px(settingsRowMinHeight),
						Align:     style.Center,
						Gap:       Space4,
						Cursor:    style.CursorPointer,
						Hover:     &ui.Style{Background: ThemeHover()},
					}).Label(name)

				focusRing(rowBtn)
				rowBtn.OnClick(openEditor)
				rowBtn.Children(func() {
					ui.Column().Key(fmt.Sprintf("project-script-left-%d", i)).
						Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Gap: Space0}).
						Children(func() {
							ui.Row().Key(fmt.Sprintf("project-script-top-%d", i)).
								Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space2}).
								Children(func() {
									ui.Text(name).
										Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 500, TextColor: ThemePrimaryText(), MaxLines: 1})
									if sc.RunOnWorktreeCreate {
										Badge(fmt.Sprintf("project-script-wt-%d", i), locale.T("setExtRunOnWorktreeCreate"), ToneAccent)
									}
								})
							ui.Text(sc.Command).
								Style(ui.Style{Font: monoFont, FontSize: uiFont(TypeCode), TextColor: ThemeSecondaryText(), MaxLines: 1})
						})
					ui.Icon(IconChevronRight()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeTertiaryText(), NoShrink: true})
				})
			}
		})
	})
}

type projectMemorySpaceControl struct{}

func (projectMemorySpaceControl) render(st *SettingsState, s setting) {
	row := ui.Row().Key(s.ID).
		Style(ui.Style{Width: style.Fill, Padding: style.Pad(settingsRowPadY, settingsRowPadX), MinHeight: style.Px(settingsRowMinHeight), Gap: Space5, Align: style.Center}).Label(s.ID)

	applySettingsRowFocus(row, s.ID).Children(func() {
		ui.Dynamic(func() {
			st.domainSignal(settingsDomainPage).Get()
			st.domainSignal(settingsDomainCfg).Get()
			ps := getNowledgeSpacePageState(st)

			st.mu.Lock()
			overrides := make(map[string]string, len(st.cfg.Memory.SpaceOverrides))
			for path, space := range st.cfg.Memory.SpaceOverrides {
				overrides[path] = space
			}
			st.mu.Unlock()

			projects, selected, client, hasSelected := projectPageSelection(st)
			syncNowledgeSpaceState(st, ps, client, projects, overrides)

			if ps.loadErr != "" {
				ui.Text(ps.loadErr).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), Grow: 1})
				Button(ButtonOpts{
					Key:     "btn-nowledge-space-retry",
					Text:    locale.T("commonRetry"),
					Variant: ButtonGhost,
					Size:    ControlSM,
					OnClick: func() {
						ps.loaded = false
						ps.loadErr = ""
						ps.load = nil
						st.publish(settingsDomainPage)
					},
				})
				return
			}
			rowTitle := s.resolved().Title
			if !ps.loaded {
				ui.Column().Key(s.ID + "-left").Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Gap: settingsBadgePadY}).Children(func() {
					ui.Text(rowTitle).
						Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 400, TextColor: ThemePrimaryText()}).
						Tooltip(settingHint(s.ID))
					LoadingIndicator("memory-space-loading", locale.T("setExtMatchingMemorySpace"), IconSM, ThemeSecondaryText())
				})
				return
			}
			if !hasSelected {
				ui.Text(locale.T("setExtNoProjectsYet")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
				return
			}

			override := strings.TrimSpace(overrides[selected.Path])
			res, ok := ps.resolutions[selected.Path]
			if !ok {
				res = MemorySpaceResolution{Space: override, FromOverride: override != ""}
			}
			subtitle := memorySpaceSubtitle(res)
			if msg := ps.resolveErrs[selected.Path]; msg != "" {
				subtitle = locale.T("setExtResolveFailed", "err", msg)
			}

			current := memorySpaceAutoLabel()
			if override != "" {
				current = override
			}
			options := make([]string, 0, len(ps.spaces)+1)
			options = append(options, memorySpaceAutoLabel())
			for _, sp := range ps.spaces {
				options = append(options, sp.Name)
			}
			if override != "" && !containsString(options, override) {
				options = append(options, override)
			}

			ui.Column().Key(s.ID + "-left").
				Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Gap: settingsBadgePadY}).
				Children(func() {
					ui.Text(rowTitle).
						Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 400, TextColor: ThemePrimaryText()}).
						Tooltip(settingHint(s.ID))
					ui.Text(subtitle).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
				})
			ui.Row().Key(s.ID + "-right").
				Style(ui.Style{MinWidth: style.Px(0), Align: style.Center}).
				Children(func() {
					initial := current
					curSig := ui.NewSignal(current)
					ui.Select(curSig, options).Key("sel-project-memory-space").
						Label(rowTitle).
						Style(ui.Style{Width: style.Px(settingsFieldMediumWidth), MinWidth: 96, MaxWidth: style.Px(settingsFieldMediumWidth)})
					ui.Watch(curSig.Get, func(next, _ string) {
						if next != initial {
							st.setProjectSpaceOverride(selected.Path, next)
							ps.loaded = false
							ps.load = nil
							st.publish(settingsDomainPage)
						}
					})
				})
		})
	})
}
