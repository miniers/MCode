package mcodeui

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/agentconf"
	"mcode/internal/locale"
	"mcode/internal/projctx"
)

type skillMemberLinkInfo struct {
	isSymlink bool
	realDir   string
}

const (
	skillAgentMenuMinWidth float32 = 190
	skillAgentMenuMaxWidth float32 = 280
	skillAgentChevronSize  float32 = 12
)

type skillsPageState struct {
	busy              bool
	deleteSkill       *agentconf.Skill
	deleteOpts        agentconf.Options
	deleteProjectDir  string
	deleteBrokenLinks int
	// 浮层开合状态仅在 UI 线程读写（appPopover 关闭时会写回）。
	rowMenuKey    string
	rowMenuOpen   bool
	rowMenuLinks  []skillMemberLinkInfo
	agentMenuKey  string
	agentMenuOpen bool
}

// 调用方持有 st.mu；状态跟随设置面板关闭释放。
func getSkillsPageLocked(st *SettingsState) *skillsPageState {
	if st.skillsPage == nil {
		st.skillsPage = &skillsPageState{}
	}
	return st.skillsPage
}

var pickSkillFolder = func() (string, bool, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title: locale.T("setExtSkillsChooseFolder"), Directory: true,
	})
	if err != nil || len(paths) == 0 {
		return "", false, err
	}
	return paths[0], true, nil
}

func skillOperationBusy(st *SettingsState) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.agentConfLoading || (st.skillsPage != nil && st.skillsPage.busy)
}

func importSkillFolder(st *SettingsState) {
	opts := st.agentConfWriteOptionsFor("")
	pick := pickSkillFolder
	runSkillOperationFor(st, "", func() (bool, error) {
		path, ok, err := pick()
		if err != nil || !ok {
			return false, err
		}
		_, err = agentconf.ImportSkill(opts.Home, path)
		return err == nil, err
	})
}

func runSkillOperation(st *SettingsState, operation func() (bool, error)) {
	runSkillOperationFor(st, st.currentProjectDir(), operation)
}

func runSkillOperationFor(st *SettingsState, projectDir string, operation func() (bool, error)) {
	st.mu.Lock()
	page := getSkillsPageLocked(st)
	if page.busy || st.agentConfLoading {
		st.mu.Unlock()
		return
	}
	page.busy = true
	st.agentConfWriteErr = ""
	st.mu.Unlock()
	st.publish(settingsDomainSkills)
	go func() {
		changed, err := operation()
		st.mu.Lock()
		page.busy = false
		// 关闭后到达的回调不能重新挂载页面或启动扫描。
		if st.skillsPage != page {
			st.mu.Unlock()
			return
		}
		if err != nil {
			st.agentConfWriteErr = err.Error()
		}
		st.mu.Unlock()
		if changed {
			if err == nil {
				resetSkillCache()
			}
			st.rescanAfterWrite(projectDir)
			if err != nil {
				st.setAgentConfWriteErr(err.Error())
			}
		}
		st.publish(settingsDomainSkills)
	}()
}

func renderSkillDeleteDialog(st *SettingsState) {
	st.mu.Lock()
	page := st.skillsPage
	var skill *agentconf.Skill
	var opts agentconf.Options
	var projectDir string
	var brokenLinks int
	if page != nil {
		skill = page.deleteSkill
		opts = page.deleteOpts
		projectDir = page.deleteProjectDir
		brokenLinks = page.deleteBrokenLinks
	}
	st.mu.Unlock()
	if skill == nil {
		modalDragReset("skill-delete")
		return
	}
	closeModal := func() {
		st.mu.Lock()
		page.deleteSkill = nil
		page.deleteProjectDir = ""
		page.deleteBrokenLinks = 0
		st.mu.Unlock()
		st.publish(settingsDomainSkills)
	}
	body := locale.T("setExtSkillsDeleteBody", "name", skill.Name)
	if brokenLinks > 0 {
		body += locale.T("setExtSkillsDeleteBrokenLinks", "count", brokenLinks)
	}
	openSig := ui.NewSignal(true)
	RenderConfirmDialog(ConfirmDialog{
		Key: "skill-delete", Open: openSig, Tone: ConfirmDanger,
		Title: locale.T("setExtSkillsDeleteTitle"), Body: body,
		ConfirmLabel: locale.T("setExtMoveToTrash"), ConfirmA11y: locale.T("setExtSkillsDeleteConfirmA11y"),
		CancelLabel: locale.T("commonCancel"), CancelA11y: locale.T("setExtSkillsDeleteCancelA11y"),
		OnConfirm: func() {
			openSig.Set(false)
			closeModal()
			runSkillOperationFor(st, projectDir, func() (bool, error) {
				return true, agentconf.DeleteSkill(opts, *skill)
			})
		},
		OnCancel: func() {
			openSig.Set(false)
			closeModal()
		},
	})
}

// openItemInFinder 在系统访达中定位并高亮显示指定文件或目录。
func openItemInFinder(path string) {
	if path == "" {
		return
	}
	mygo.Shell.ShowItemInFolder(path)
}

// openDirectoryPath 在系统文件管理器中打开指定目录。
func openDirectoryPath(path string) {
	if path == "" {
		return
	}
	_ = mygo.Shell.OpenPath(path)
}

// getGlobalSkillsDir 返回全局统一 Skills 目录路径（若不存在则自动创建）。
func getGlobalSkillsDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	dir := filepath.Join(home, ".agents", "skills")
	_ = os.MkdirAll(dir, 0755)
	return dir
}

// skillAgentLabel 返回 Agent 徽标的可读名称；未知 Agent 回退为首字母大写。
func skillAgentLabel(agent string) string {
	switch strings.ToLower(agent) {
	case "":
		return ""
	case "claude":
		return "Claude"
	case "codex":
		return "Codex"
	case "cursor":
		return "Cursor"
	case "factory":
		return "Factory"
	case "gemini":
		return "Gemini"
	case "antigravity":
		return "Antigravity"
	case "pi":
		return "Pi"
	default:
		// 按 rune 取首字再大写：按字节切 agent[:1] 会把中文或 emoji 的 UTF-8 序列切成破字节。
		return capitalizeFirstRune(agent)
	}
}

// capitalizeFirstRune 把首个 rune 转成大写再拼上剩余部分，空串直接返回空串。
// 不能按字节切 agent[:1]：中文首字等多字节字符会被切碎成乱码。
func capitalizeFirstRune(s string) string {
	if s == "" {
		return ""
	}
	r, size := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError && size == 1 {
		// 非法 UTF-8：没有可转的 rune，原样返回，避免把坏字节换成替换字符。
		return s
	}
	return string(unicode.ToUpper(r)) + s[size:]
}

// skillEntry 表示按「小写名称 + 内容摘要」归并后的一条技能展示行。
type skillEntry struct {
	Name        string
	Description string
	Members     []agentconf.Skill
}

type skillAgentOption struct {
	agent string
	label string
}

// mergeSkills 按 strings.ToLower(Name)+"\x00"+Digest 将多 Agent 重复扫描的技能归并为一行，
// 保持首次出现顺序；同名不同内容分拆成多行时改用成员目录名区分（目录名也相同则照旧）。
func mergeSkills(list []agentconf.Skill) []skillEntry {
	var entries []skillEntry
	index := make(map[string]int, len(list))
	for _, sk := range list {
		key := strings.ToLower(sk.Name) + "\x00" + sk.Digest
		if idx, ok := index[key]; ok {
			entries[idx].Members = append(entries[idx].Members, sk)
			if entries[idx].Description == "" && sk.Description != "" {
				entries[idx].Description = sk.Description
			}
			continue
		}
		index[key] = len(entries)
		entries = append(entries, skillEntry{
			Name:        sk.Name,
			Description: sk.Description,
			Members:     []agentconf.Skill{sk},
		})
	}

	nameGroups := make(map[string][]int, len(entries))
	for i, e := range entries {
		k := strings.ToLower(e.Name)
		nameGroups[k] = append(nameGroups[k], i)
	}
	for _, idxs := range nameGroups {
		if len(idxs) <= 1 {
			continue
		}
		dirs := make([]string, len(idxs))
		unique := make(map[string]bool, len(idxs))
		allValid := true
		for j, idx := range idxs {
			p := entries[idx].Members[0].Path
			if p == "" {
				allValid = false
				break
			}
			d := filepath.Base(filepath.Dir(p))
			if d == "" || d == "." || d == string(filepath.Separator) {
				allValid = false
				break
			}
			dirs[j] = d
			unique[d] = true
		}
		if !allValid || len(unique) <= 1 {
			continue
		}
		for j, idx := range idxs {
			entries[idx].Name = dirs[j]
		}
	}
	return entries
}

func isSkillMemberEnabled(sk agentconf.Skill) bool {
	return sk.Enabled || !sk.Disabled
}

func skillMemberAgentLabel(sk agentconf.Skill) string {
	label := skillAgentLabel(sk.Agent)
	if sk.Plugin != "" {
		if label != "" {
			return locale.T("setExtPluginAgent", "agent", label)
		}
		return locale.T("setExtPlugin")
	}
	return label
}

// skillMatchesQuery 判断归并后的技能条目是否匹配搜索关键字：任一成员命中即可保留该行。
func skillMatchesQuery(entry skillEntry, query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	if strings.Contains(strings.ToLower(entry.Name), q) || strings.Contains(strings.ToLower(entry.Description), q) {
		return true
	}
	for _, m := range entry.Members {
		fields := []string{m.Name, m.Description, m.Scope, m.Path, m.Plugin, skillAgentLabel(m.Agent), skillMemberAgentLabel(m)}
		for _, f := range fields {
			if strings.Contains(strings.ToLower(f), q) {
				return true
			}
		}
	}
	return false
}

func filterSkillEntries(entries []skillEntry, query string) []skillEntry {
	var out []skillEntry
	for _, e := range entries {
		if skillMatchesQuery(e, query) {
			out = append(out, e)
		}
	}
	return out
}

// getSkillsSearchText 返回输入框和列表共享的搜索信号。SettingsState.Close 会清空该信号的引用。
func getSkillsSearchText(st *SettingsState) *ui.Signal[string] {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.skillsSearch == nil {
		st.skillsSearch = ui.NewSignal("")
	}
	return st.skillsSearch
}

var sectionSkills = settingsSection{
	ID:       "skills.list",
	Title:    "技能",
	TitleKey: "setExtTabSkills",
	Rows: []setting{{
		ID:      "block-skills",
		Aliases: []string{"skill", "启用", "停用", "项目", "全局", "外部", "插件", "SKILL.md", "领域规则", "工作流", "提示词", "斜杠命令", "Claude", "Codex", "Cursor", "Antigravity", "自动发现", "搜索", "目录"},
		Control: custom(func(st *SettingsState) { renderSkillsContent(st) }),
	}},
}

type skillsSnapshot struct {
	page       *skillsPageState
	loaded     bool
	loading    bool
	operating  bool
	errMsg     string
	writeErr   string
	scannedDir string
	skills     []agentconf.Skill
}

func snapshotSkillsState(st *SettingsState) skillsSnapshot {
	st.ensureAgentConfCurrent()
	st.mu.Lock()
	page := getSkillsPageLocked(st)
	snap := skillsSnapshot{
		page:       page,
		loaded:     st.agentConfLoaded,
		loading:    st.agentConfLoading,
		errMsg:     st.agentConfErr,
		writeErr:   st.agentConfWriteErr,
		operating:  page.busy,
		scannedDir: st.agentConfProjectDir,
		skills:     make([]agentconf.Skill, len(st.skills)),
	}
	copy(snap.skills, st.skills)
	st.mu.Unlock()

	if !snap.loaded && !snap.loading {
		st.loadAgentConf(st.currentProjectDir())
		// 起扫后重读一次，免得本帧先闪出「未发现技能」的空态。
		st.mu.Lock()
		snap.loading = st.agentConfLoading
		st.mu.Unlock()
	}
	return snap
}

func filterSettingsSkillsByScope(skills []agentconf.Skill, scope string) []agentconf.Skill {
	wantProject := strings.EqualFold(scope, "project")
	var out []agentconf.Skill
	for _, sk := range skills {
		if strings.EqualFold(sk.Scope, "project") == wantProject {
			out = append(out, sk)
		}
	}
	return out
}

type projectSkillsSnapshotItem struct {
	proj    Project
	raw     []agentconf.Skill
	entries []skillEntry
	loaded  bool
	loading bool
	errMsg  string
}

func renderSkillsContent(st *SettingsState) {
	st.bindUI(ui.Current())
	searchText := getSkillsSearchText(st)

	ui.DynamicOn(func() string {
		st.domainSignal(settingsDomainSkills).Get()
		st.mu.Lock()
		page := st.skillsPage
		var key string
		if page != nil && page.deleteSkill != nil {
			key = page.deleteSkill.Name + "|" + page.deleteSkill.Path + "|" + page.deleteProjectDir + "|" + strconv.Itoa(page.deleteBrokenLinks)
		}
		st.mu.Unlock()
		return key
	}, func(string) {
		renderSkillDeleteDialog(st)
	})

	ui.Column().Key("skills-content").Style(style.Width(style.Fill), style.Gap(settingsSectionGap)).Children(func() {
		// 工具栏：搜索框（占满剩余宽度）、范围 Select、「导入」。
		ui.Row().Key("skills-search-row").
			Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space2)).
			Children(func() {
				renderSkillsSearchBox(searchText)
				type scopeOptions struct {
					currentFilter                string
					labels                       []string
					labelToFilter, filterToLabel map[string]string
				}
				options := ui.NewMemoFunc(func() *scopeOptions {
					currentFilter, _, _, labels, labelToFilter, filterToLabel := extensionsScopeState(st)
					return &scopeOptions{currentFilter, labels, labelToFilter, filterToLabel}
				}, func(a, b *scopeOptions) bool {
					return slices.Equal(a.labels, b.labels) && maps.Equal(a.labelToFilter, b.labelToFilter)
				})
				ui.DynamicOn(options.Get, func(o *scopeOptions) {
					renderExtensionsScopeSelect(st, "sel-skills-scope", o.currentFilter, o.labels, o.labelToFilter, o.filterToLabel)
				})
				importLabel := locale.T("setExtImport")
				Button(ButtonOpts{
					Key:     "btn-skills-import",
					Text:    importLabel,
					Label:   importLabel,
					Variant: ButtonSecondary,
					Size:    ControlMD,
					Disabled: func() bool {
						st.domainSignal(settingsDomainSkills).Get()
						return skillOperationBusy(st)
					},
					OnClick: func() {
						importSkillFolder(st)
					},
				})
			})

		ui.Dynamic(func() {
			st.domainSignal(settingsDomainSkills).Get()
			snap := snapshotSkillsState(st)
			page := snap.page

			filterNow, showGlobal, projsToShow, _, _, _ := extensionsScopeState(st)
			for _, p := range projsToShow {
				st.ensureProjectAgentConf(p.Path)
			}

			globalRaw := filterSettingsSkillsByScope(snap.skills, "global")
			globalEntries := mergeSkills(globalRaw)

			projSnaps := make([]projectSkillsSnapshotItem, 0, len(projsToShow))
			anyProjLoading := false
			for _, p := range projsToShow {
				pRaw, pLoaded, pLoading, pErr := st.projectSkillsSnapshot(p.Path)
				pEntries := mergeSkills(pRaw)
				if pLoading && !pLoaded {
					anyProjLoading = true
				}
				projSnaps = append(projSnaps, projectSkillsSnapshotItem{
					proj:    p,
					raw:     pRaw,
					entries: pEntries,
					loaded:  pLoaded,
					loading: pLoading,
					errMsg:  pErr,
				})
			}

			st.mu.Lock()
			jumpProjectID := st.extensionsJumpHighlightProjectID
			jumpSeq := st.extensionsJumpHighlightSeq
			st.mu.Unlock()

			searchQuery := strings.TrimSpace(searchText.Get())

			if snap.loading || snap.operating || (anyProjLoading && filterNow != extensionsScopeAll) {
				LoadingIndicator("skills-loading", "", IconSM)
			}
			if snap.errMsg != "" {
				ui.Text(snap.errMsg).
					Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Danger))
			}
			if snap.writeErr != "" {
				ui.Text(snap.writeErr).
					Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Danger))
			}

			isFiltered := searchQuery != ""
			if showGlobal {
				filteredGlobal := filterSkillEntries(globalEntries, searchQuery)
				globalTitle := locale.T("setExtSkillsGlobalCount", "count", len(filteredGlobal))
				ui.Column().Key("sec-skills-global").Style(style.Width(style.Fill), style.Gap(settingsSectionTitleGap)).Children(func() {
					renderSettingsSectionHeading("sec-skills-global-title", globalTitle)
					SectionCard("skills.list-card", "", func() {
						if len(filteredGlobal) == 0 && !snap.loading {
							emptyTitle := locale.T("setExtSkillsEmpty")
							if isFiltered {
								emptyTitle = locale.T("setExtSkillsGlobalNoMatch")
							}
							EmptyState(EmptyStateProps{
								Key:     "skills-empty",
								Icon:    IconSparkles(),
								Title:   emptyTitle,
								Compact: true,
							}).Style(style.Width(style.Fill), style.Padding(Space5, settingsRowPadX))
							return
						}
						if len(filteredGlobal) > 0 {
							renderSkillList(st, page, "global", "", locale.T("setExtScopeGlobal"), filteredGlobal)
						}
					}).Label(locale.T("setCoreSectionCard", "key", "skills.list"))
				})
			}

			for _, ps := range projSnaps {
				psVal := ps
				filteredProj := filterSkillEntries(psVal.entries, searchQuery)
				if filterNow == extensionsScopeAll {
					if psVal.loading && !psVal.loaded {
						continue
					}
					if len(filteredProj) == 0 && psVal.errMsg == "" {
						continue
					}
				}
				groupKey := "project-" + psVal.proj.ID
				title := locale.T("setExtScopeProjectCount", "name", psVal.proj.Name, "count", len(filteredProj))
				highlightActive := jumpProjectID != "" && jumpProjectID == psVal.proj.ID

				ui.Column().Key("sec-skills-"+groupKey).Style(style.Width(style.Fill), style.Gap(settingsSectionTitleGap)).Children(func() {
					renderSettingsSectionHeading("sec-skills-"+groupKey+"-title", title)
					renderHighlightableSectionCard(
						"sec-skills-"+groupKey+"-card",
						"sec-skills-"+groupKey,
						highlightActive,
						jumpSeq,
						func() { clearExtensionsJumpHighlight(st, psVal.proj.ID, jumpSeq) },
						func() {
							if psVal.loading && !psVal.loaded {
								LoadingIndicator("skills-loading-"+groupKey, "", IconSM).Style(style.Margin(settingsRowPadY, settingsRowPadX))
								return
							}
							if psVal.errMsg != "" {
								ui.Text(psVal.errMsg).
									Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Danger), style.Margin(settingsRowPadY, settingsRowPadX))
								return
							}
							if len(filteredProj) == 0 {
								emptyTitle := locale.T("setExtSkillsProjectEmpty")
								if len(psVal.entries) > 0 && isFiltered {
									emptyTitle = locale.T("setExtSkillsNoMatch")
								}
								ui.Row().Key("skills-empty-"+groupKey).
									Style(style.Width(style.Fill), style.MinHeight(settingsRowMinHeight), style.Padding(settingsRowPadY, settingsRowPadX), style.Align(style.Center)).
									Children(func() {
										EmptyState(EmptyStateProps{
											Key:     "skills-empty-state-" + groupKey,
											Title:   emptyTitle,
											Compact: true,
										})
									})
								return
							}
							renderSkillList(st, page, groupKey, psVal.proj.Path, locale.T("setExtScopeProject", "name", psVal.proj.Name), filteredProj)
						},
					)
				})
			}
			if filterNow == extensionsScopeAll && anyProjLoading {
				LoadingIndicator("skills-projects-loading", locale.T("setExtScanningProjects"), IconSM, ThemeSecondaryText()).Style(style.Padding(settingsRowPadY, settingsRowPadX))
			}
		})
	})
}

func renderProjectSkillsBody(st *SettingsState) {
	st.bindUI(ui.Current())
	ui.Dynamic(func() {
		st.domainSignal(settingsDomainSkills).Get()
		snap := snapshotSkillsState(st)
		renderSkillDeleteDialog(st)

		currentDir := st.currentProjectDir()
		projSkills, projLoaded, projLoading, projErr := st.projectSkillsSnapshot(currentDir)
		staleProject := currentDir != "" && !projLoaded && snap.scannedDir != currentDir

		if snap.loading || snap.operating || projLoading || staleProject {
			LoadingIndicator("project-skills-loading", "", IconSM).Style(style.Margin(Space3, settingsRowPadX, Space1, settingsRowPadX))
		}
		errMsg := snap.errMsg
		if errMsg == "" {
			errMsg = projErr
		}
		if errMsg != "" {
			ui.Text(errMsg).
				Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Danger), style.Margin(Space3, settingsRowPadX, Space1, settingsRowPadX))
		}
		if snap.writeErr != "" {
			ui.Text(snap.writeErr).
				Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Danger), style.Margin(Space3, settingsRowPadX, Space1, settingsRowPadX))
		}
		if staleProject {
			return
		}

		projectEntries := mergeSkills(projSkills)
		if len(projectEntries) == 0 {
			if !snap.loading && !projLoading {
				ui.Row().Key("project-skills-empty").
					Style(style.Width(style.Fill), style.MinHeight(settingsRowMinHeight), style.Padding(settingsRowPadY, settingsRowPadX), style.Align(style.Center)).
					Children(func() {
						EmptyState(EmptyStateProps{
							Key:     "project-skills-empty-state",
							Title:   locale.T("setExtSkillsThisProjectEmpty"),
							Compact: true,
						})
					})
			}
			return
		}

		renderSkillList(st, snap.page, "project-page", currentDir, "", projectEntries)
	})
}

// renderSkillGroupTitle 渲染卡片内的来源标题。
func renderSkillGroupTitle(title string) {
	SectionHeading(nil, title).
		Style(style.Margin(Space3, Space0, Space0, settingsRowPadX))
}

// setSkillsEnabled 批量设置一组技能的启用状态：沿用默认写选项，供测试和单项目入口调用。
func setSkillsEnabled(st *SettingsState, list []agentconf.Skill, enabled bool) {
	setSkillsEnabledIn(st, st.agentConfWriteOptions().ProjectDir, list, enabled)
}

// setSkillsEnabledIn 按指定项目目录批量设置一组技能的启用状态：逐个复用单项开关的 SetSkillEnabled 持久化，
// 只把写盘成功的条目同步进内存列表；有失败时保留原状态并把原因汇总到页面错误区（S-113）。
func setSkillsEnabledIn(st *SettingsState, projectDir string, list []agentconf.Skill, enabled bool) {
	opts := st.agentConfWriteOptionsFor(projectDir)
	changed := make([]agentconf.Skill, 0, len(list))
	failed := 0
	var firstErr error
	for _, sk := range list {
		if err := agentconf.SetSkillEnabled(opts, sk, enabled); err != nil {
			failed++
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		changed = append(changed, sk)
	}

	if len(changed) > 0 {
		resetSkillCache()
		st.mu.Lock()
		updateSkillsEnabledInMemoryLocked(st, projectDir, changed, enabled)
		st.mu.Unlock()
	}

	if failed > 0 {
		st.setAgentConfWriteErr(locale.T("setExtSkillsToggleManyErr", "count", failed, "err", firstErr.Error()))
	} else {
		st.setAgentConfWriteErr("")
	}
	if len(changed) > 0 {
		st.rescanAfterWrite(projectDir)
	}
}

// applySkillEnabled 单个技能启停：沿用默认写选项。
func applySkillEnabled(st *SettingsState, sk agentconf.Skill, enabled bool) {
	applySkillEnabledIn(st, st.agentConfWriteOptions().ProjectDir, sk, enabled)
}

// applySkillEnabledIn 按指定项目目录切换单个技能成员的启用状态：写盘成功后才改内存列表与项目缓存，并触发重扫。
func applySkillEnabledIn(st *SettingsState, projectDir string, sk agentconf.Skill, enabled bool) {
	if err := agentconf.SetSkillEnabled(st.agentConfWriteOptionsFor(projectDir), sk, enabled); err != nil {
		st.setAgentConfWriteErr(locale.T("setExtSkillsToggleOneErr", "name", sk.Name, "err", err.Error()))
		return
	}
	resetSkillCache()

	st.mu.Lock()
	updateSkillsEnabledInMemoryLocked(st, projectDir, []agentconf.Skill{sk}, enabled)
	st.mu.Unlock()

	st.setAgentConfWriteErr("")
	st.rescanAfterWrite(projectDir)
}

func updateSkillsEnabledInMemoryLocked(st *SettingsState, projectDir string, changed []agentconf.Skill, enabled bool) {
	updateList := func(list []agentconf.Skill) {
		for _, sk := range changed {
			for idx := range list {
				if sameSkill(list[idx], sk) {
					list[idx].Enabled = enabled
					list[idx].Disabled = !enabled
				}
			}
		}
	}
	if projectDir == "" || st.agentConfProjectDir == projectDir {
		updateList(st.skills)
	}
	if projectDir != "" {
		if entry := st.projectAgentConf[projectDir]; entry != nil {
			updateList(entry.skills)
		}
	}
}

// sameSkill 判断内存里的两条记录是否指向同一条技能：停用键按 Agent + 作用域 + 插件 + 名字生成，
// 乐观更新与失败回滚必须按同一粒度匹配，不能只用名字，否则同名跨 Agent（或跨插件）的技能会被一起改掉（S-114）。
func sameSkill(a, b agentconf.Skill) bool {
	return strings.EqualFold(strings.TrimSpace(a.Agent), strings.TrimSpace(b.Agent)) &&
		strings.EqualFold(strings.TrimSpace(a.Scope), strings.TrimSpace(b.Scope)) &&
		strings.EqualFold(strings.TrimSpace(a.Plugin), strings.TrimSpace(b.Plugin)) &&
		a.ID() == b.ID()
}

// injectedBase 返回本页列表对应的项目目录与家目录，用于判断某条技能是否落在 mcode 注入提示词的
// 根目录之下。两个值取自与扫描同源的 agentConfWriteOptions，避免切项目后徽章与列表错位。
func (s *SettingsState) injectedBase() (projectDir, home string) {
	opts := s.agentConfWriteOptions()
	return opts.ProjectDir, opts.Home
}

func entryInjected(projectDir, home string, members []agentconf.Skill) bool {
	for _, m := range members {
		if projctx.IsSkillInjectedPath(projectDir, home, m.Path) {
			return true
		}
	}
	return false
}

func skillDirSymlinkInfo(skillPath string) (isSymlink bool, realDir string) {
	if skillPath == "" {
		return false, ""
	}
	dir := filepath.Clean(filepath.Dir(skillPath))
	fi, err := os.Lstat(dir)
	if err != nil {
		return false, ""
	}
	isSymlink = fi.Mode()&os.ModeSymlink != 0
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		if isSymlink {
			return true, ""
		}
		return false, dir
	}
	return isSymlink, filepath.Clean(resolved)
}

func countSkillBrokenSymlinks(target agentconf.Skill, members []agentconf.Skill) int {
	if target.Path == "" {
		return 0
	}
	isLink, targetReal := skillDirSymlinkInfo(target.Path)
	if isLink || targetReal == "" {
		return 0
	}
	targetDir := filepath.Clean(filepath.Dir(target.Path))
	count := 0
	for _, other := range members {
		if sameSkill(other, target) || other.Path == "" {
			continue
		}
		if filepath.Clean(filepath.Dir(other.Path)) == targetDir {
			continue
		}
		_, otherReal := skillDirSymlinkInfo(other.Path)
		if otherReal != "" && (otherReal == targetReal || strings.HasPrefix(otherReal, targetReal+string(filepath.Separator))) {
			count++
		}
	}
	return count
}

// renderSkillAgentMenu 渲染技能行右侧「Agent (启用数/总数)」幽灵按钮及浮层，列出每个 Agent 的启停状态并支持单独切换。
func renderSkillAgentMenu(st *SettingsState, page *skillsPageState, skillKey, projectDir string, entryVal skillEntry) {
	total := len(entryVal.Members)
	if total == 0 {
		return
	}
	enabledCount := 0
	for _, m := range entryVal.Members {
		if isSkillMemberEnabled(m) {
			enabledCount++
		}
	}
	btnText := locale.T("setExtSkillsAgentCount", "enabled", enabledCount, "total", total)
	agentOpenSig := ui.NewSignal(page.agentMenuKey == skillKey && page.agentMenuOpen)
	baseBg := style.Transparent
	if page.agentMenuOpen && page.agentMenuKey == skillKey {
		baseBg = ThemeOverlaySelected()
	}
	btn := ui.ButtonBase().Key(skillKey+"-btn-agent").
		Style(
			style.Height(ControlSM),
			style.Padding(Space0, Space2),
			style.Radius(RadiusSM),
			style.Gap(Space1),
			style.Align(style.Center),
			style.Cursor(style.CursorPointer),
			style.Background(baseBg),
			style.Hover(style.Background(style.Palette.SurfaceHover)),
			style.Pressed(style.Background(style.Palette.SurfacePressed), style.Scale(buttonPressScale)), motionFeedback(), motionPressScale(false),
		).
		Label(locale.T("setExtSkillsAgentMenuA11y", "name", entryVal.Name)).
		Tooltip(locale.T("setExtSkillsAgentMenuTip"))
	focusRing(btn)
	btn.OnClick(func() {
		page.rowMenuOpen = false
		page.rowMenuLinks = nil
		if page.agentMenuKey == skillKey {
			togglePopoverOpen(agentOpenSig)
			page.agentMenuOpen = agentOpenSig.Peek()
		} else {
			page.agentMenuKey = skillKey
			page.agentMenuOpen = true
			agentOpenSig.Set(true)
		}
		st.publish(settingsDomainSkills)
	})
	btn.Children(func() {
		ui.Text(btnText).
			Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		ui.Icon(IconChevronDown()).
			Style(style.Width(skillAgentChevronSize), style.Height(skillAgentChevronSize), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
	})
	if page.agentMenuKey != skillKey {
		return
	}
	appPopover(btn, agentOpenSig, func() {
		page.agentMenuOpen = false
		st.publish(settingsDomainSkills)
	}, func() {
		popoverCard(ui.Column().Key(skillKey+"-agent-menu")).
			Style(style.MinWidth(skillAgentMenuMinWidth), style.MaxWidth(skillAgentMenuMaxWidth), style.Padding(Space1), style.Gap(Space0)).
			FocusGroup(ui.Vertical).
			Children(func() {
				for j, m := range entryVal.Members {
					mVal := m
					agentText := skillMemberAgentLabel(mVal)
					if agentText == "" {
						continue
					}
					enabled := isSkillMemberEnabled(mVal)
					stateText := locale.T("setExtDisabled")
					tone := ToneNeutral
					if enabled {
						stateText = locale.T("setExtEnabledState")
						tone = ToneSuccess
					}
					a11yLabel := locale.T("setExtSkillsAgentItemA11y", "agent", agentText, "state", stateText, "name", entryVal.Name)
					optKey := fmt.Sprintf("%s-agent-%d-%s-%s-%s", skillKey, j, mVal.Agent, mVal.Scope, mVal.Plugin)
					optBtn := ui.ButtonBase().Key(optKey).
						Label(a11yLabel).
						Style(
							style.Padding(Space2, Space3),
							style.Radius(RadiusSM),
							style.Width(style.Fill),
							style.Justify(style.SpaceBetween),
							style.Align(style.Center),
							style.Gap(Space3),
							style.Cursor(style.CursorPointer),
							style.Hover(style.Background(style.Palette.Text.Alpha(0.08))), motionFeedback(),
						)
					focusRing(optBtn)
					optBtn.OnClick(func() {
						applySkillEnabledIn(st, projectDir, mVal, !enabled)
					})
					optBtn.Children(func() {
						ui.Text(agentText).
							Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Text), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))

						Badge(optKey+"-state", stateText, tone)
					})
				}
			})
	})
}

// skillRowSubText 组装技能行副标题：依次用「 · 」连接作用域、「mcode 注入」（只在注入时显示）与各 Agent 状态摘要。
func skillRowSubText(scopeLabel, projectDir, home string, members []agentconf.Skill) string {
	var parts []string
	if scopeLabel != "" {
		parts = append(parts, scopeLabel)
	}
	if entryInjected(projectDir, home, members) {
		parts = append(parts, locale.T("setExtSkillsMcodeInjected"))
	}
	var agents []string
	for _, m := range members {
		lbl := skillMemberAgentLabel(m)
		if lbl == "" {
			continue
		}
		if !isSkillMemberEnabled(m) {
			lbl = locale.T("setExtLabelDisabled", "label", lbl)
		}
		agents = append(agents, lbl)
	}
	if len(agents) > 0 {
		parts = append(parts, strings.Join(agents, " · "))
	}
	return strings.Join(parts, " · ")
}

// renderSkillList 渲染一组归并后的技能行（行间细分隔线）；项目与全局组共用。
func renderSkillList(st *SettingsState, page *skillsPageState, groupKey, projectDir, scopeLabel string, entries []skillEntry) {
	opts := st.agentConfWriteOptionsFor(projectDir)
	for i, entry := range entries {
		if i > 0 {
			renderSettingsDivider(fmt.Sprintf("div-skill-%s-%d", groupKey, i))
		}
		entryVal := entry
		digest := ""
		if len(entryVal.Members) > 0 {
			digest = entryVal.Members[0].Digest
		}
		skillKey := fmt.Sprintf("skill-%s-%s-%s-%d", groupKey, entryVal.Name, digest, i)
		subText := skillRowSubText(scopeLabel, opts.ProjectDir, opts.Home, entryVal.Members)

		ui.Row().Key(skillKey).
			Style(style.Width(style.Fill), style.MinHeight(settingsRowMinHeight), style.Padding(settingsRowPadY, settingsRowPadX), style.Align(style.Center), style.Gap(Space3)).
			Children(func() {
				// 左侧展示技能名与精简状态摘要，窄窗下自动截断。
				ui.Column().Key(skillKey+"-main").
					Style(style.Grow(1), style.MinWidth(0), style.Gap(Space0)).
					Children(func() {
						ui.Text(entryVal.Name).
							Style(style.FontSize(uiFontBind(TypeProse)), style.FontWeight(500), style.TextColor(style.Palette.Text), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…")).
							Tooltip(entryVal.Name)
						if subText != "" {
							ui.Text(subText).
								Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
						}
					})

				settingRowRight(skillKey+"-actions", func() {
					ui.Row().Key(skillKey+"-controls").
						Style(style.NoShrink(true), style.Align(style.Center), style.Gap(Space2)).
						Children(func() {
							renderSkillAgentMenu(st, page, skillKey, projectDir, entryVal)
							renderSkillRowMenu(st, page, skillKey, projectDir, entryVal)
							renderSkillToggleIn(st, skillKey, projectDir, entryVal.Name, entryVal.Members)
						})
				})
			})
	}
}

// renderSkillRowMenu 渲染技能行右侧 ··· 按钮及其浮层菜单（逐成员列出 Agent 来源、路径、真实目录、在访达中显示、移到废纸篓）。
func renderSkillRowMenu(st *SettingsState, page *skillsPageState, skillKey, projectDir string, entryVal skillEntry) {
	rowOpenSig := ui.NewSignal(page.rowMenuKey == skillKey && page.rowMenuOpen)
	moreBtn := IconButton(IconButtonProps{
		Key:     skillKey + "-btn-more",
		Icon:    IconMoreHorizontal(),
		Label:   locale.T("setExtMoreActionsItem", "name", entryVal.Name),
		Tooltip: locale.T("setExtMoreActions"),
		Variant: ButtonGhost,
		Size:    ControlSM,
		OnClick: func() {
			page.agentMenuOpen = false
			if page.rowMenuKey == skillKey {
				togglePopoverOpen(rowOpenSig)
				page.rowMenuOpen = rowOpenSig.Peek()
			} else {
				page.rowMenuKey = skillKey
				page.rowMenuOpen = true
				rowOpenSig.Set(true)
			}
			if page.rowMenuOpen {
				links := make([]skillMemberLinkInfo, len(entryVal.Members))
				for j, m := range entryVal.Members {
					isLink, realDir := skillDirSymlinkInfo(m.Path)
					if isLink && realDir != "" {
						links[j] = skillMemberLinkInfo{isSymlink: true, realDir: realDir}
					}
				}
				page.rowMenuLinks = links
			} else {
				page.rowMenuLinks = nil
			}
			st.publish(settingsDomainSkills)
		},
	})
	if page.rowMenuKey != skillKey {
		return
	}
	appPopover(moreBtn, rowOpenSig, func() {
		page.rowMenuOpen = false
		page.rowMenuLinks = nil
		st.publish(settingsDomainSkills)
	}, func() {
		popoverCard(ui.Column().Key(skillKey+"-menu")).
			Style(style.MinWidth(240), style.MaxWidth(360), style.Padding(Space1), style.Gap(Space0)).
			FocusGroup(ui.Vertical).
			Children(func() {
				hasMeta := false
				for _, m := range entryVal.Members {
					if skillMemberAgentLabel(m) != "" || m.Path != "" {
						hasMeta = true
						break
					}
				}
				if hasMeta {
					ui.Column().Key(skillKey+"-menu-meta").
						Style(style.Width(style.Fill), style.Padding(Space1, Space3), style.Gap(Space2)).
						Children(func() {
							for j, m := range entryVal.Members {
								agentText := skillMemberAgentLabel(m)
								hasLink := j < len(page.rowMenuLinks) && page.rowMenuLinks[j].isSymlink && page.rowMenuLinks[j].realDir != ""
								if agentText == "" && m.Path == "" && !hasLink {
									continue
								}
								ui.Column().Key(fmt.Sprintf("%s-menu-meta-%d", skillKey, j)).
									Style(style.Width(style.Fill), style.Gap(Space0)).
									Children(func() {
										if agentText != "" || m.Plugin != "" {
											ui.Row().Key(fmt.Sprintf("%s-menu-agent-%d", skillKey, j)).
												Style(style.Align(style.Center), style.Gap(Space1)).
												Children(func() {
													if agentText != "" {
														settingBadge(fmt.Sprintf("%s-menu-badge-%d", skillKey, j), agentText)
													}
													if m.Plugin != "" {
														ui.Text(m.Plugin).
															Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
													}
												})
										}
										if m.Path != "" {
											ui.Text(m.Path).
												Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(ThemeTertiaryText), style.Width(style.Fill))
										}
										if hasLink {
											ui.Text(locale.T("setExtSkillsRealDir", "dir", page.rowMenuLinks[j].realDir)).
												Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(ThemeTertiaryText), style.Width(style.Fill))
										}
									})
							}
						})
					ui.Box().Key(skillKey+"-menu-div").
						Style(style.Width(style.Fill), style.Height(Hairline), style.Background(style.Palette.Text.Alpha(0.10)), style.Margin(Space1, Space0))
				}

				for j, m := range entryVal.Members {
					mVal := m
					agentText := skillMemberAgentLabel(mVal)
					revealTitle := revealInFileManagerLabel()
					if agentText != "" {
						revealTitle += " · " + agentText
					}
					menuRow(menuRowProps{
						Key:   fmt.Sprintf("%s-menu-reveal-%d", skillKey, j),
						Icon:  IconFolderOpen(),
						Title: revealTitle,
						OnClick: func() {
							page.rowMenuOpen = false
							page.rowMenuLinks = nil
							st.publish(settingsDomainSkills)
							openItemInFinder(mVal.Path)
						},
					})

					if mVal.Plugin == "" {
						deleteTitle := locale.T("setExtMoveToTrash")
						if agentText != "" {
							deleteTitle += " · " + agentText
						}
						deleteLabel := locale.T("setExtSkillsDeleteA11y", "name", entryVal.Name)
						if len(entryVal.Members) > 1 && agentText != "" {
							deleteLabel += " · " + agentText
						}
						menuRow(menuRowProps{
							Key:      fmt.Sprintf("%s-menu-delete-%d", skillKey, j),
							Icon:     IconTrash2(),
							Title:    deleteTitle,
							Label:    deleteLabel,
							Danger:   true,
							Disabled: skillOperationBusy(st),
							OnClick: func() {
								page.rowMenuOpen = false
								page.rowMenuLinks = nil
								opts := st.agentConfWriteOptionsFor(projectDir)
								broken := countSkillBrokenSymlinks(mVal, entryVal.Members)
								st.mu.Lock()
								p := getSkillsPageLocked(st)
								p.deleteSkill = &mVal
								p.deleteOpts = opts
								p.deleteProjectDir = projectDir
								p.deleteBrokenLinks = broken
								st.mu.Unlock()
								st.publish(settingsDomainSkills)
							},
						})
					}
				}
			})
	})
}
