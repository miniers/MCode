package mcodeui

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/agentconf"
	"mcode/internal/config"
	"mcode/internal/locale"
)

// settingsShortcutSaveDebounce 是快捷键输入框的落盘防抖：输入期间只改本地草稿，
// 停手这么久或输入框失焦之后才统一写一次配置，免得每敲一个键就在 UI 线程 fsync 一次。
var settingsShortcutSaveDebounce = 500 * time.Millisecond

// 包级可替换扫描函数指针（便于单元测试中注入假实现）
var scanSkills = agentconf.ScanSkills
var scanMCP = agentconf.ScanMCP

// scanStaticAuth 是静态请求头鉴权服务集合的扫描函数，同样留出替换入口便于测试打桩。
var scanStaticAuth = agentconf.StaticAuthServerKeys

// currentProjectDir 获取设置页选中项目或当前选中会话所在项目的路径；若无或查不到则返回空字符串。
func (s *SettingsState) currentProjectDir() string {
	s.mu.Lock()
	chat := s.chat
	selectedProjectID := s.projectPageSelectedID
	s.mu.Unlock()
	if chat == nil {
		return ""
	}

	chat.mu.Lock()
	defer chat.mu.Unlock()

	if selectedProjectID != "" {
		for _, p := range chat.projects {
			if p.ID == selectedProjectID {
				return p.Path
			}
		}
	}

	if chat.selectedThreadID == "" {
		return ""
	}

	var projectID string
	for _, th := range chat.threads {
		if th.ID == chat.selectedThreadID {
			projectID = th.ProjectID
			break
		}
	}
	if projectID == "" {
		for pid, list := range chat.threadsByProj {
			for _, th := range list {
				if th.ID == chat.selectedThreadID {
					projectID = pid
					break
				}
			}
			if projectID != "" {
				break
			}
		}
	}
	if projectID == "" {
		return ""
	}

	for _, p := range chat.projects {
		if p.ID == projectID {
			return p.Path
		}
	}
	return ""
}

type projectAgentConfCache struct {
	skills     []agentconf.Skill
	mcpServers []agentconf.MCPServer
	staticAuth map[string]bool
	loading    bool
	loaded     bool
	reload     bool
	err        string
}

func filterStaticAuthByScope(src map[string]bool, scope string) map[string]bool {
	out := make(map[string]bool)
	needle := ":" + strings.ToLower(scope) + ":"
	for k, v := range src {
		if v && strings.Contains(strings.ToLower(k), needle) {
			out[k] = true
		}
	}
	return out
}

func replaceProjectSkills(all []agentconf.Skill, projectSkills []agentconf.Skill) []agentconf.Skill {
	out := make([]agentconf.Skill, 0, len(all)+len(projectSkills))
	for _, sk := range all {
		if !strings.EqualFold(sk.Scope, "project") {
			out = append(out, sk)
		}
	}
	out = append(out, projectSkills...)
	return out
}

func replaceProjectMCPServers(all []agentconf.MCPServer, projectMCPs []agentconf.MCPServer) []agentconf.MCPServer {
	out := make([]agentconf.MCPServer, 0, len(all)+len(projectMCPs))
	for _, srv := range all {
		if !strings.EqualFold(srv.Scope, "project") {
			out = append(out, srv)
		}
	}
	out = append(out, projectMCPs...)
	return out
}

func replaceProjectStaticAuth(all map[string]bool, projectAuth map[string]bool) map[string]bool {
	out := make(map[string]bool, len(all)+len(projectAuth))
	for k, v := range all {
		if v && !strings.Contains(strings.ToLower(k), ":project:") {
			out[k] = true
		}
	}
	for k, v := range projectAuth {
		if v {
			out[k] = true
		}
	}
	return out
}

// projects 返回当前会话列表所属的全部项目快照。
func (s *SettingsState) projects() []Project {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	chat := s.chat
	s.mu.Unlock()
	if chat == nil {
		return nil
	}
	chat.mu.Lock()
	out := append([]Project(nil), chat.projects...)
	chat.mu.Unlock()
	return out
}

// loadAgentConf 异步加载当前环境与项目的 Skills 和 MCP 服务配置。
// projectDir 会被记下来（agentConfProjectDir），页面展示的条目与后续写盘都以它为准。
func (s *SettingsState) loadAgentConf(projectDir string) {
	s.mu.Lock()
	if s.agentConfLoading {
		s.agentConfReload = true
		s.agentConfReloadDir = projectDir
		s.mu.Unlock()
		return
	}
	s.agentConfLoading = true
	s.agentConfActiveDir = projectDir
	s.agentConfReload = false
	s.agentConfReloadDir = ""
	s.agentConfErr = ""
	// 重扫会重建列表，旧的启停写盘错误也随之失效。
	s.agentConfWriteErr = ""
	dataDir := s.dataDir
	s.mu.Unlock()
	s.publishIfBound(settingsDomainSkills)

	go func() {
		home, _ := os.UserHomeDir()
		opts := agentconf.Options{
			Home:       home,
			ProjectDir: projectDir,
			DataDir:    dataDir,
		}

		skills, errSkills := scanSkills(opts)
		mcps, errMCP := scanMCP(opts)
		// 静态鉴权服务集合单独扫一遍带凭据的配置，只在列表扫描成功后才有意义。
		staticAuth := map[string]bool{}
		if errMCP == nil {
			staticAuth = scanStaticAuth(opts)
		}

		s.mu.Lock()
		s.agentConfLoading = false
		s.agentConfActiveDir = ""
		s.agentConfLoaded = true
		reload := s.agentConfReload
		reloadDir := s.agentConfReloadDir
		s.agentConfReload = false
		s.agentConfReloadDir = ""
		// 记下本批列表对应的项目目录：即使扫描报错也记，否则会与当前项目永远对不上而每帧重扫。
		s.agentConfProjectDir = projectDir
		if errSkills != nil {
			s.agentConfErr = errSkills.Error()
		} else if errMCP != nil {
			s.agentConfErr = errMCP.Error()
		} else {
			s.agentConfErr = ""
		}
		if errSkills == nil {
			s.skills = skills
		}
		if errMCP == nil {
			s.mcpServers = mcps
			s.mcpStaticAuth = staticAuth
		}
		projReload := false
		if projectDir != "" {
			if s.projectAgentConf == nil {
				s.projectAgentConf = make(map[string]*projectAgentConfCache)
			}
			entry := s.projectAgentConf[projectDir]
			if entry == nil {
				entry = &projectAgentConfCache{}
				s.projectAgentConf[projectDir] = entry
			}
			entry.loading = false
			entry.loaded = true
			if errSkills != nil {
				entry.err = errSkills.Error()
			} else if errMCP != nil {
				entry.err = errMCP.Error()
			} else {
				entry.err = ""
			}
			if errSkills == nil {
				entry.skills = filterSettingsSkillsByScope(skills, "project")
			}
			if errMCP == nil {
				entry.mcpServers = filterMCPServersByScope(mcps, "project")
				entry.staticAuth = filterStaticAuthByScope(staticAuth, "project")
			}
			projReload = entry.reload && (!reload || reloadDir != projectDir)
			entry.reload = false
		}
		s.mu.Unlock()

		s.publish(settingsDomainSkills)
		if reload {
			s.loadAgentConf(reloadDir)
		}
		if projReload {
			s.loadProjectAgentConf(projectDir)
		}
	}()
}

// loadProjectAgentConf 异步扫描指定项目目录的项目技能与项目 MCP 服务并写入按目录缓存。
// 若该目录同时是「项目」页当前选中目录，会同步刷新 agentConf，保持两页数据一致。
func (s *SettingsState) loadProjectAgentConf(projectDir string) {
	if s == nil || projectDir == "" {
		return
	}
	s.mu.Lock()
	if s.agentConfLoading && s.agentConfActiveDir == projectDir {
		s.agentConfReload = true
		s.agentConfReloadDir = projectDir
		s.mu.Unlock()
		return
	}
	if s.projectAgentConf == nil {
		s.projectAgentConf = make(map[string]*projectAgentConfCache)
	}
	entry := s.projectAgentConf[projectDir]
	if entry == nil {
		entry = &projectAgentConfCache{}
		s.projectAgentConf[projectDir] = entry
	}
	if entry.loading {
		entry.reload = true
		s.mu.Unlock()
		return
	}
	entry.loading = true
	entry.reload = false
	entry.err = ""
	dataDir := s.dataDir
	s.mu.Unlock()
	s.publishIfBound(settingsDomainSkills)

	go func() {
		home, _ := os.UserHomeDir()
		opts := agentconf.Options{
			Home:       home,
			ProjectDir: projectDir,
			DataDir:    dataDir,
		}

		skills, errSkills := scanSkills(opts)
		mcps, errMCP := scanMCP(opts)
		staticAuth := map[string]bool{}
		if errMCP == nil {
			staticAuth = scanStaticAuth(opts)
		}

		currentDir := s.currentProjectDir()

		s.mu.Lock()
		entry.loading = false
		entry.loaded = true
		if errSkills != nil {
			entry.err = errSkills.Error()
		} else if errMCP != nil {
			entry.err = errMCP.Error()
		} else {
			entry.err = ""
		}
		projSkills := filterSettingsSkillsByScope(skills, "project")
		projMCPs := filterMCPServersByScope(mcps, "project")
		projStaticAuth := filterStaticAuthByScope(staticAuth, "project")
		if errSkills == nil {
			entry.skills = projSkills
		}
		if errMCP == nil {
			entry.mcpServers = projMCPs
			entry.staticAuth = projStaticAuth
		}
		if (currentDir == projectDir && !s.agentConfLoading) || (s.agentConfLoaded && s.agentConfProjectDir == projectDir) {
			s.agentConfLoaded = true
			s.agentConfProjectDir = projectDir
			if errSkills == nil {
				s.skills = replaceProjectSkills(s.skills, projSkills)
			}
			if errMCP == nil {
				s.mcpServers = replaceProjectMCPServers(s.mcpServers, projMCPs)
				s.mcpStaticAuth = replaceProjectStaticAuth(s.mcpStaticAuth, projStaticAuth)
			}
		}
		needReload := entry.reload
		entry.reload = false
		s.mu.Unlock()

		s.publish(settingsDomainSkills)
		if needReload {
			s.loadProjectAgentConf(projectDir)
		}
	}()
}

// ensureProjectAgentConf 仅在指定项目尚未扫描且未在扫描中时触发一次异步扫描，避免渲染期每帧重扫。
func (s *SettingsState) ensureProjectAgentConf(projectDir string) {
	if s == nil || projectDir == "" {
		return
	}
	s.mu.Lock()
	if s.projectAgentConf == nil {
		s.projectAgentConf = make(map[string]*projectAgentConfCache)
	}
	entry := s.projectAgentConf[projectDir]
	if (s.agentConfLoading && s.agentConfActiveDir == projectDir) ||
		(s.agentConfLoaded && s.agentConfProjectDir == projectDir && entry == nil) {
		s.mu.Unlock()
		return
	}
	if entry != nil && (entry.loading || entry.loaded) {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	s.loadProjectAgentConf(projectDir)
}

// refreshAllAgentConf 手动刷新全局与全部已知项目的技能与 MCP 扫描缓存。
func (s *SettingsState) refreshAllAgentConf() {
	if s == nil {
		return
	}
	curDir := s.currentProjectDir()
	s.loadAgentConf(curDir)
	for _, p := range s.projects() {
		if p.Path == "" || p.Path == curDir {
			continue
		}
		s.loadProjectAgentConf(p.Path)
	}
}

// anyAgentConfLoading 判断全局或任意项目的技能/MCP 是否仍在后台扫描中。
func (s *SettingsState) anyAgentConfLoading() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.agentConfLoading {
		return true
	}
	for _, entry := range s.projectAgentConf {
		if entry != nil && entry.loading {
			return true
		}
	}
	return false
}

// rescanAfterWrite 在写盘成功后异步重扫对应目录；若该目录正是当前选中项目目录，同时刷新 agentConf。
func (s *SettingsState) rescanAfterWrite(projectDir string) {
	if s == nil {
		return
	}
	curDir := s.currentProjectDir()
	if projectDir == "" {
		s.loadAgentConf(curDir)
		return
	}
	if projectDir == curDir {
		s.loadAgentConf(projectDir)
		return
	}
	s.loadProjectAgentConf(projectDir)
}

func (s *SettingsState) projectSkillsSnapshot(projectDir string) (skills []agentconf.Skill, loaded, loading bool, errMsg string) {
	if s == nil {
		return nil, false, false, ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if projectDir != "" {
		if entry := s.projectAgentConf[projectDir]; entry != nil {
			out := make([]agentconf.Skill, len(entry.skills))
			copy(out, entry.skills)
			return out, entry.loaded, entry.loading, entry.err
		}
		if s.agentConfLoading && s.agentConfActiveDir == projectDir {
			return nil, false, true, ""
		}
	}
	if s.agentConfLoaded && (projectDir == "" || s.agentConfProjectDir == projectDir) {
		out := filterSettingsSkillsByScope(s.skills, "project")
		return out, true, s.agentConfLoading, s.agentConfErr
	}
	return nil, false, s.agentConfLoading && s.agentConfActiveDir == projectDir, ""
}

func (s *SettingsState) projectMCPSnapshot(projectDir string) (servers []agentconf.MCPServer, staticAuth map[string]bool, loaded, loading bool, errMsg string) {
	if s == nil {
		return nil, nil, false, false, ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if projectDir != "" {
		if entry := s.projectAgentConf[projectDir]; entry != nil {
			out := make([]agentconf.MCPServer, len(entry.mcpServers))
			copy(out, entry.mcpServers)
			auth := make(map[string]bool, len(entry.staticAuth))
			for k, v := range entry.staticAuth {
				auth[k] = v
			}
			return out, auth, entry.loaded, entry.loading, entry.err
		}
		if s.agentConfLoading && s.agentConfActiveDir == projectDir {
			return nil, nil, false, true, ""
		}
	}
	if s.agentConfLoaded && (projectDir == "" || s.agentConfProjectDir == projectDir) {
		out := filterMCPServersByScope(s.mcpServers, "project")
		auth := make(map[string]bool, len(s.mcpStaticAuth))
		for k, v := range s.mcpStaticAuth {
			auth[k] = v
		}
		return out, auth, true, s.agentConfLoading, s.agentConfErr
	}
	return nil, nil, false, s.agentConfLoading && s.agentConfActiveDir == projectDir, ""
}

const (
	extensionsScopeAll                 = "all"
	extensionsScopeGlobal              = "global"
	extensionsScopeSelectWidth float32 = 158
)

func extensionsScopeState(st *SettingsState) (currentFilter string, showGlobal bool, projsToShow []Project, labels []string, labelToFilter map[string]string, filterToLabel map[string]string) {
	st.domainSignal(settingsDomainSkills).Get()
	projects := st.projects()
	nameCounts := make(map[string]int, len(projects))
	for _, p := range projects {
		nameCounts[p.Name]++
	}

	labels = make([]string, 0, len(projects)+2)
	labelToFilter = make(map[string]string, len(projects)+2)
	filterToLabel = make(map[string]string, len(projects)+2)

	allScopesLabel := locale.T("setExtScopeAll")
	globalOnlyLabel := locale.T("setExtScopeGlobalOnly")
	labels = append(labels, allScopesLabel, globalOnlyLabel)
	labelToFilter[allScopesLabel] = extensionsScopeAll
	labelToFilter[globalOnlyLabel] = extensionsScopeGlobal
	filterToLabel[extensionsScopeAll] = allScopesLabel
	filterToLabel[extensionsScopeGlobal] = globalOnlyLabel

	for _, p := range projects {
		label := locale.T("setExtScopeProject", "name", p.Name)
		if nameCounts[p.Name] > 1 || p.Name == "" {
			label = locale.T("setExtScopeProjectWithPath", "name", p.Name, "path", p.Path)
		}
		if _, exists := labelToFilter[label]; exists {
			label = fmt.Sprintf("%s (%s)", label, p.ID)
		}
		labels = append(labels, label)
		labelToFilter[label] = p.ID
		filterToLabel[p.ID] = label
	}

	currentFilter = extensionsScopeAll
	if st != nil {
		st.mu.Lock()
		raw := st.extensionsScopeFilter
		st.mu.Unlock()
		if raw == extensionsScopeGlobal {
			currentFilter = extensionsScopeGlobal
		} else if raw != "" && raw != extensionsScopeAll {
			for _, p := range projects {
				if p.ID == raw {
					currentFilter = p.ID
					break
				}
			}
		}
	}

	showGlobal = currentFilter == extensionsScopeAll || currentFilter == extensionsScopeGlobal
	for _, p := range projects {
		if currentFilter == extensionsScopeAll || currentFilter == p.ID {
			projsToShow = append(projsToShow, p)
		}
	}
	return currentFilter, showGlobal, projsToShow, labels, labelToFilter, filterToLabel
}

func renderExtensionsScopeSelect(st *SettingsState, key, currentFilter string, labels []string, labelToFilter, filterToLabel map[string]string) {
	current := filterToLabel[currentFilter]
	if current == "" {
		current = locale.T("setExtScopeAll")
	}
	sig := ui.NewSignal(current)
	ui.Select(sig, labels).Key(key).
		Label(locale.T("setExtFilterByScope")).
		Style(style.Width(extensionsScopeSelectWidth), style.MinWidth(96), style.MaxWidth(extensionsScopeSelectWidth))
	ui.Watch(func() string {
		st.domainSignal(settingsDomainSkills).Get()
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.extensionsScopeFilter
	}, func(filter, _ string) {
		label := filterToLabel[filter]
		if label == "" {
			label = filterToLabel[extensionsScopeAll]
		}
		sig.Set(label)
	})
	mounted := false
	ui.Watch(sig.Get, func(cur, _ string) {
		if !mounted {
			mounted = true
			return
		}
		if next, ok := labelToFilter[cur]; ok {
			st.mu.Lock()
			if st.extensionsScopeFilter == next || st.extensionsScopeFilter == "" && next == extensionsScopeAll {
				st.mu.Unlock()
				return
			}
			st.extensionsScopeFilter = next
			st.extensionsJumpHighlightProjectID = ""
			st.mu.Unlock()
			st.publish(settingsDomainSkills)
		}
	})
}

func jumpProjectSkillsToExtensions(st *SettingsState) {
	if st == nil {
		return
	}
	projectID := resolveProjectPageID(st)
	st.selectSettingsPage("extensions")
	st.mu.Lock()
	st.extensionsTab = extensionsTabSkills
	if projectID != "" {
		st.extensionsScopeFilter = projectID
		st.extensionsJumpHighlightProjectID = projectID
		st.extensionsJumpHighlightSeq++
	} else {
		st.extensionsScopeFilter = extensionsScopeAll
		st.extensionsJumpHighlightProjectID = ""
	}
	st.mu.Unlock()
	st.publish(settingsDomainSkills)
}

func clearExtensionsJumpHighlight(st *SettingsState, projectID string, seq uint64) {
	if st == nil || projectID == "" {
		return
	}
	st.mu.Lock()
	if st.extensionsJumpHighlightProjectID == projectID && st.extensionsJumpHighlightSeq == seq {
		st.extensionsJumpHighlightProjectID = ""
	}
	st.mu.Unlock()
}

func renderHighlightableSectionCard(key, label string, highlightActive bool, seq uint64, onSettled func(), body func()) {
	_ = seq
	var progress *ui.Animated
	if highlightActive {
		if reduceMotionPeek() {
			if onSettled != nil {
				onSettled()
			}
		} else {
			progress = motionKeyframes([]ui.Keyframe{{Value: 1}, {At: DurBase, Value: 0, Ease: EaseOut}})
			if onSettled != nil {
				cancel := ui.Current().After(DurBase, onSettled)
				ui.OnCleanup(cancel)
			}
		}
	}
	ui.Column().Key(key).
		Style(style.Dynamic(func() style.Attr {
			borderColor := ThemeHairline()
			if progress != nil {
				if p := progress.Get(); p > 0 {
					borderColor = borderColor.Mix(ThemeAccent(), p)
				}
			}
			return style.Of(style.Width(style.Fill), style.Radius(RadiusLG), style.Background(ThemeSurfaceCard()), style.BorderWidth(Hairline), style.BorderColor(borderColor))
		})).
		Label(locale.T("setCoreSectionCard", "key", label)).
		Children(func() {
			if body != nil {
				body()
			}
		})
}

// ensureAgentConfCurrent 在扫描时的项目目录与当前项目不一致（或尚未扫过）时重扫技能与 MCP，
// 否则切项目后会继续显示上一个项目的技能与服务（J-07）。
func (s *SettingsState) ensureAgentConfCurrent() {
	dir := s.currentProjectDir()

	s.mu.Lock()
	loading, loaded, scannedDir := s.agentConfLoading, s.agentConfLoaded, s.agentConfProjectDir
	s.mu.Unlock()

	if loading || (loaded && scannedDir == dir) {
		return
	}
	s.loadAgentConf(dir)
}

// agentConfWriteOptions 返回与当前展示的技能/MCP 列表同源的扫描参数：
// 项目目录取自扫描时记下的值，避免切项目后把改动写进另一个项目的 .mcode 配置（J-07）。
func (s *SettingsState) agentConfWriteOptions() agentconf.Options {
	s.mu.Lock()
	dataDir, projectDir := s.dataDir, s.agentConfProjectDir
	s.mu.Unlock()
	home, _ := os.UserHomeDir()
	return agentconf.Options{Home: home, ProjectDir: projectDir, DataDir: dataDir}
}

// agentConfWriteOptionsFor 返回指定项目目录的写配置参数，用于多项目视图把改动写回条目所属项目。
func (s *SettingsState) agentConfWriteOptionsFor(projectDir string) agentconf.Options {
	s.mu.Lock()
	dataDir := s.dataDir
	s.mu.Unlock()
	home, _ := os.UserHomeDir()
	return agentconf.Options{Home: home, ProjectDir: projectDir, DataDir: dataDir}
}

// setAgentConfWriteErr 记录（或清空）技能启停写盘失败的原因并请求重绘。
func (s *SettingsState) setAgentConfWriteErr(msg string) {
	s.mu.Lock()
	s.agentConfWriteErr = msg
	s.mu.Unlock()
	s.publish(settingsDomainSkills)
}

// renderBadge 渲染小号圆角浅底标签
// renderBadge 渲染小号圆角浅底标签
func renderBadge(key string, text string) {
	ui.Box().Key(key).
		Style(style.Padding(Space0, Space2), style.Radius(RadiusXS), style.Background(ThemeOverlay(0.08))).
		Children(func() {
			ui.Text(text).
				Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))
		})
}

// renderGlobalShortcutControl 渲染全局快捷键的开关与组合输入框（「通用」页的一行）。
func renderGlobalShortcutControl(st *SettingsState) {
	st.bindUI(ui.Current())
	ui.Row().Key("global-shortcut-control").
		Style(style.Gap(Space4), style.Align(style.Center)).
		Children(func() {
			toggle(val(func(cfg *config.Config) *bool { return &cfg.Shortcuts.GlobalShortcutEnabled }, false)).
				render(st, setting{ID: "sw-global-shortcut", Title: locale.T("setExtGlobalShortcut")})

			// 输入框只绑稳定的草稿指针，不直接绑 st.cfg 字段；改动在锁内写回 cfg，落盘走文本防抖。
			st.cfgMu.Lock()
			draft := st.globalShortcutDraft
			var initText string
			if draft != nil {
				initText = *draft
			}
			st.cfgMu.Unlock()
			if draft == nil {
				return
			}
			sig := ui.NewSignal(initText)
			ui.Watch(func() string {
				st.domainSignal(settingsDomainSave).Get()
				st.cfgMu.Lock()
				v := *draft
				st.cfgMu.Unlock()
				return v
			}, func(v, _ string) {
				sig.Set(v)
			})
			TextField(TextFieldProps{
				Key:         "input-global-shortcut",
				Value:       sig,
				Label:       locale.T("setExtGlobalShortcutInputA11y"),
				Placeholder: globalShortcutPlaceholder(),
				Width:       settingsTextFieldWidth,
				Disabled: func() bool {
					st.domainSignal(settingsDomainSave).Get()
					st.domainSignal(settingsDomainCfg).Get()
					st.cfgMu.Lock()
					off := !st.cfg.Shortcuts.GlobalShortcutEnabled
					st.cfgMu.Unlock()
					return off
				},
				OnChange: func(text string) {
					st.setGlobalShortcutDraft(text)
				},
			})
		})
}

// globalShortcutPlaceholder 按当前平台返回全局快捷键示例，避免向 Windows 用户展示 CmdOrCtrl。
func globalShortcutPlaceholder() string {
	if shortcutGOOS == "darwin" {
		return "Cmd+Shift+Space"
	}
	return "Ctrl+Shift+Space"
}

// globalShortcutDraftText 在非 macOS 上把 CmdOrCtrl 显示为 Ctrl，只改显示。
func globalShortcutDraftText(spec string) string {
	if shortcutGOOS == "darwin" {
		return spec
	}
	parts := strings.Split(spec, "+")
	for i, part := range parts {
		if strings.EqualFold(strings.TrimSpace(part), "CmdOrCtrl") {
			parts[i] = "Ctrl"
		}
	}
	return strings.Join(parts, "+")
}

// groupAppShortcuts 按分组归并快捷键，分组顺序沿用默认表里的出现顺序。
func groupAppShortcuts(shortcuts []appShortcut) ([]string, map[string][]appShortcut) {
	var groups []string
	grouped := make(map[string][]appShortcut)
	for _, sc := range shortcuts {
		if _, ok := grouped[sc.group]; !ok {
			groups = append(groups, sc.group)
		}
		grouped[sc.group] = append(grouped[sc.group], sc)
	}
	return groups, grouped
}

// renderShortcutGroup 渲染一个功能分组的快捷键表。
func renderShortcutGroup(st *SettingsState, grp string, items []appShortcut, conflicts map[string][]string) {
	renderSettingsSection("sec-shortcuts-"+grp, grp, func() {
		for i, it := range items {
			if i > 0 {
				renderSettingsDivider("div-shortcut-" + it.id)
			}
			itVal := it
			renderSettingRow("row-shortcut-"+itVal.id, itVal.title, func() {
				if itVal.customizable {
					renderShortcutOverrideControl(st, itVal, conflicts[itVal.id])
					return
				}
				renderShortcutKeysBadge(itVal)
			})
		}
	})
}

// renderShortcutResetAll 渲染「全部恢复默认」按钮。
func renderShortcutResetAll(st *SettingsState) {
	resetAllLabel := locale.T("setExtShortcutsResetAll")
	pressed := motionPressScale(true)
	resetAll := ui.ButtonBase().Key("btn-reset-all-shortcuts").
		Label(resetAllLabel).
		Style(style.Dynamic(func() style.Attr {
			return style.Of(
				style.Radius(RadiusSM), style.Padding(settingsPillPadX, Space4),
				style.Background(ThemeHover()), style.Cursor(style.CursorPointer),
				style.Hover(style.Background(ThemeOverlay(0.15))),
				style.Pressed(pressed), motionPressScale(false),
			)
		}))
	focusRing(resetAll)
	resetAll.OnClick(func() {
		st.mu.Lock()
		st.shortcutResetConfirmOpen = true
		st.mu.Unlock()
		st.publish(settingsDomainSave)
	})
	resetAll.Children(func() {
		ui.Text(resetAllLabel).
			Style(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(500), style.TextColor(ThemePrimaryText()))
	})
}

// renderShortcutTable 渲染完整快捷键表：各分组卡片及全部恢复默认确认弹窗。
// 「全部恢复默认」按钮已移至面板 Footer；hint 非空时在顶部显示一句用法说明。
func renderShortcutTable(st *SettingsState, hint string) {
	shortcuts := appShortcuts()
	conflicts := shortcutConflicts(effectiveShortcutBindings())
	groups, grouped := groupAppShortcuts(shortcuts)

	if hint != "" {
		ui.Row().Key("shortcuts-toolbar").
			Style(style.Justify(style.SpaceBetween), style.Align(style.Center), style.Margin(Space4, 0, Space1, 0)).
			Children(func() {
				ui.Text(hint).
					Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeSecondaryText()), style.Grow(1))
			})
	}

	for _, grp := range groups {
		renderShortcutGroup(st, grp, grouped[grp], conflicts)
	}

	readConfirmOpen := func() bool {
		st.domainSignal(settingsDomainSave).Get()
		st.mu.Lock()
		open := st.shortcutResetConfirmOpen
		st.mu.Unlock()
		return open
	}
	confirmOpenSig := ui.NewSignal(ui.Untrack(readConfirmOpen))
	ui.Watch(readConfirmOpen, func(v, _ bool) {
		confirmOpenSig.Set(v)
	})
	RenderConfirmDialog(ConfirmDialog{
		Key:          "settings-shortcuts-reset-all",
		Open:         confirmOpenSig,
		Tone:         ConfirmDanger,
		Title:        locale.T("setExtShortcutsResetAllTitle"),
		Body:         locale.T("setExtShortcutsResetAllBody"),
		ConfirmLabel: locale.T("setExtRestoreDefaults"),
		CancelLabel:  locale.T("commonCancel"),
		OnConfirm: func() {
			confirmOpenSig.Set(false)
			st.mu.Lock()
			st.shortcutResetConfirmOpen = false
			st.mu.Unlock()
			st.resetShortcutOverrides()
		},
		OnCancel: func() {
			confirmOpenSig.Set(false)
			st.mu.Lock()
			st.shortcutResetConfirmOpen = false
			st.mu.Unlock()
			st.publish(settingsDomainSave)
		},
	})
}

// renderShortcutKeysBadge 渲染快捷键键位小标签。
func renderShortcutKeysBadge(sc appShortcut) {
	renderShortcutKeysBadgeText(sc.id, func() string { return sc.keys })
}

func renderShortcutKeysBadgeText(id string, keys func() string) {
	ui.Box().Key("badge-shortcut-"+id).
		Style(style.Padding(settingsBadgePadY, Space3), style.Radius(RadiusSM), style.Background(ThemeHover())).
		Children(func() {
			ui.Text(keys).
				Style(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(500), style.TextColor(ThemePrimaryText()))
		})
}

// renderShortcutOverrideControl 渲染可自定义快捷键行的输入框、当前有效键位、重置按钮与冲突/错误提示。
func renderShortcutOverrideControl(st *SettingsState, sc appShortcut, conflicts []string) {
	draft := shortcutDraftFor(sc.id)
	defaultKeys := sc.keys
	for _, item := range shortcutDefaults() {
		if item.id == sc.id {
			defaultKeys = defaultShortcutKeys(item)
			break
		}
	}
	shortcutDraftsMu.Lock()
	initVal := *draft
	shortcutDraftsMu.Unlock()
	sig := ui.NewSignal(initVal)
	ui.Watch(func() string {
		st.domainSignal(settingsDomainSave).Get()
		shortcutDraftsMu.Lock()
		v := *draft
		shortcutDraftsMu.Unlock()
		return v
	}, func(v, _ string) {
		sig.Set(v)
	})

	ui.Column().Key("ctl-shortcut-"+sc.id).
		Style(style.Gap(Space1), style.Align(style.End)).
		Children(func() {
			ui.Row().Key("ctl-shortcut-row-"+sc.id).
				Style(style.Gap(Space3), style.Align(style.Center)).
				Children(func() {
					TextField(TextFieldProps{
						Key:         "input-shortcut-" + sc.id,
						Value:       sig,
						Label:       locale.T("setExtShortcutA11y", "title", sc.title),
						Placeholder: defaultKeys,
						Width:       160,
						OnChange: func(text string) {
							shortcutDraftsMu.Lock()
							*draft = text
							shortcutDraftsMu.Unlock()
							// 输入只更新草稿；落盘推迟到失焦或防抖到期，避免每个按键都写一次盘。
							st.noteShortcutDraftEdit(sc.id)
						},
						OnFocusChange: func(focused bool) {
							// 失焦立即落盘：获得过焦点后又失去才算，避免输入框刚出现的第一帧误触发。
							if st.trackShortcutDraftFocus(sc.id, focused) {
								st.flushShortcutDrafts(true)
							}
						},
					})

					renderShortcutKeysBadgeText(sc.id, func() string {
						st.domainSignal(settingsDomainSave).Get()
						overrides := shortcutOverridesSnapshot()
						if !sc.bound {
							if overrideMods, overrideKey, err := parseShortcutSpec(overrides[sc.id]); err == nil {
								return formatShortcutKeys(overrideMods, overrideKey)
							}
							return defaultKeys
						}
						mods, key := resolveShortcutBinding(sc, overrides)
						return formatShortcutKeys(mods, key)
					})

					ui.Show(func() bool {
						st.domainSignal(settingsDomainSave).Get()
						st.domainSignal(settingsDomainCfg).Get()
						st.cfgMu.Lock()
						hasOverride := strings.TrimSpace(st.cfg.Shortcuts.ShortcutOverrides[sc.id]) != ""
						st.cfgMu.Unlock()
						return hasOverride
					}, func() {
						pressed := motionPressScale(true)
						reset := ui.ButtonBase().Key("btn-reset-shortcut-" + sc.id).
							Label(locale.T("setExtResetItem", "title", sc.title)).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(
									style.Radius(RadiusSM), style.Padding(settingsBadgePadY, settingsCompactPadX),
									style.Background(ThemeOverlay(0.06)), style.Cursor(style.CursorPointer),
									style.Hover(style.Background(ThemeHover())),
									style.Pressed(pressed), motionPressScale(false),
								)
							}))
						focusRing(reset)
						reset.OnClick(func() {
							st.applyShortcutOverride(sc.id, "")
						})
						reset.Children(func() {
							ui.Text(locale.T("setExtReset")).
								Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
						})
					})
				})

			shortcutNotice := func() (string, bool) {
				st.domainSignal(settingsDomainSave).Get()
				if msg := shortcutOverrideError(sig.Get()); msg != "" {
					return msg, true
				}
				if curConflicts := shortcutConflicts(effectiveShortcutBindings())[sc.id]; len(curConflicts) > 0 {
					return shortcutConflictMessage(curConflicts), false
				}
				if len(conflicts) > 0 && strings.TrimSpace(sig.Get()) == initVal {
					return shortcutConflictMessage(conflicts), false
				}
				return "", false
			}
			ui.Show(func() bool {
				msg, _ := shortcutNotice()
				return msg != ""
			}, func() {
				ui.Text(func() string {
					msg, _ := shortcutNotice()
					return msg
				}).Style(style.FontSize(uiFont(TypeCaption)), style.Dynamic(func() style.Attr {
					_, isErr := shortcutNotice()
					if isErr {
						return style.TextColor(ThemeDanger())
					}
					return style.TextColor(ThemeWarning())
				}))
			})
		})
}

// shortcutDraftsMu 保护设置页快捷键输入框文本。
var shortcutDraftsMu sync.Mutex

// shortcutDrafts 保存设置页输入框文本（快捷键 id -> 文本），保证输入状态跨帧稳定。
var shortcutDrafts = map[string]*string{}

// shortcutDraftFor 返回指定快捷键输入框的文本指针。
func shortcutDraftFor(id string) *string {
	shortcutDraftsMu.Lock()
	defer shortcutDraftsMu.Unlock()
	if p, ok := shortcutDrafts[id]; ok {
		return p
	}
	p := new(string)
	shortcutDrafts[id] = p
	return p
}

// syncShortcutDrafts 用已应用的覆盖刷新输入框文本；未覆盖的条目显示为空（即默认键位）。
func syncShortcutDrafts(overrides map[string]string) {
	shortcutDraftsMu.Lock()
	defer shortcutDraftsMu.Unlock()
	for _, sc := range shortcutDefaults() {
		if !sc.customizable {
			continue
		}
		p, ok := shortcutDrafts[sc.id]
		if !ok {
			p = new(string)
			shortcutDrafts[sc.id] = p
		}
		*p = overrides[sc.id]
	}
}

// setGlobalShortcutDraft 把全局快捷键输入框的草稿写回配置：只在锁内改内存，
// 落盘走设置页统一的文本防抖，避免每按一个键就在界面线程 fsync 一次（E-06）。
func (st *SettingsState) setGlobalShortcutDraft(text string) {
	st.mu.Lock()
	st.cfgMu.Lock()
	changed := st.cfg.Shortcuts.GlobalShortcut != text
	st.cfg.Shortcuts.GlobalShortcut = text
	if st.globalShortcutDraft != nil {
		*st.globalShortcutDraft = text
	}
	st.cfgMu.Unlock()
	st.mu.Unlock()
	if changed {
		st.noteTextEdit()
	}
	st.publish(settingsDomainSave, settingsDomainCfg)
}

// shortcutOverrideError 返回输入文本的提示：解析失败或属于系统保留组合时给出原因，
// 文本为空或可用时返回空串。
func shortcutOverrideError(text string) string {
	spec := normalizeShortcutSpec(text)
	if spec == "" {
		return ""
	}
	// 先判系统保留再严格解析：Tab 这类键不在可绑定键表内，严格解析只会报「不支持的按键」，
	// 但用户应看到的是「该组合为系统保留」（⌘Tab 等）。
	if mods, key, err := parseShortcutSpecReserved(spec); err == nil && isReservedShortcut(mods, key) {
		return shortcutReservedMessage()
	}
	if _, _, err := parseShortcutSpec(spec); err != nil {
		return locale.T("setExtShortcutParseErr", "err", err.Error())
	}
	return ""
}

// shortcutConflictMessage 把冲突的快捷键 id 列表格式化为提示文案。
func shortcutConflictMessage(ids []string) string {
	titles := make([]string, 0, len(ids))
	for _, id := range ids {
		titles = append(titles, shortcutTitle(id))
	}
	return locale.T("setExtShortcutConflict", "titles", strings.Join(titles, locale.T("setExtQuoteSep")))
}

// noteShortcutDraftEdit 记录一次快捷键输入：草稿本身已由输入框写进 shortcutDrafts，
// 这里只标记待落盘并重排防抖到期时间，不碰配置。落盘与文本输入一样放给界面线程执行
// （见 flushShortcutDrafts），定时器只负责叫醒它，免得后台 goroutine 读写输入框草稿。
func (st *SettingsState) noteShortcutDraftEdit(id string) {
	st.mu.Lock()
	if st.shortcutDirtyIDs == nil {
		st.shortcutDirtyIDs = make(map[string]bool)
	}
	st.shortcutDirtyIDs[id] = true
	st.shortcutSaveDue = time.Now().Add(settingsShortcutSaveDebounce)
	st.mu.Unlock()

	time.AfterFunc(settingsShortcutSaveDebounce+settingsTextSaveGrace, func() { st.publishIfBound(settingsDomainSave) })
}

// trackShortcutDraftFocus 记录输入框的焦点状态，返回是否刚刚失焦（获得过焦点后失去）。
func (st *SettingsState) trackShortcutDraftFocus(id string, focused bool) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.shortcutInputFocus == nil {
		st.shortcutInputFocus = make(map[string]bool)
	}
	if focused {
		st.shortcutInputFocus[id] = true
		return false
	}
	if !st.shortcutInputFocus[id] {
		return false
	}
	delete(st.shortcutInputFocus, id)
	return true
}

// shortcutDraftChanges 把待落盘的草稿转成规范化后的覆盖值；解析失败或系统保留的草稿跳过，
// 与 applyShortcutOverride 的校验规则一致；空文本表示恢复默认（删除该项）。
func shortcutDraftChanges(ids map[string]bool) map[string]string {
	shortcutDraftsMu.Lock()
	defer shortcutDraftsMu.Unlock()
	changes := make(map[string]string, len(ids))
	for id := range ids {
		p, ok := shortcutDrafts[id]
		if !ok || p == nil || shortcutOverrideError(*p) != "" {
			continue
		}
		changes[id] = normalizeShortcutSpec(*p)
	}
	return changes
}

// flushShortcutDrafts 在界面线程把到期的快捷键草稿一次性写进配置并落盘；force 忽略剩余
// 防抖时间（失焦、关面板）。先清掉待落盘标记再写，重复调用不会多写一次盘。
func (st *SettingsState) flushShortcutDrafts(force bool) bool {
	st.mu.Lock()
	ids, due := st.shortcutDirtyIDs, st.shortcutSaveDue
	if len(ids) == 0 || (!force && time.Now().Before(due)) {
		st.mu.Unlock()
		return true
	}
	st.mu.Unlock()

	changes := shortcutDraftChanges(ids)
	if len(changes) != len(ids) {
		st.noteError(locale.T("setExtShortcutInvalidErr"))
		return false
	}

	var next map[string]string
	st.mu.Lock()
	st.cfgMu.Lock()
	func(cfg *config.Config) {
		overrides := cfg.Shortcuts.ShortcutOverrides
		for id, normalized := range changes {
			if normalized == "" {
				delete(overrides, id)
				continue
			}
			if overrides == nil {
				overrides = make(map[string]string)
				cfg.Shortcuts.ShortcutOverrides = overrides
			}
			overrides[id] = normalized
		}
		if len(overrides) == 0 {
			cfg.Shortcuts.ShortcutOverrides = nil
		}
		next = cfg.Shortcuts.ShortcutOverrides
	}(&st.cfg)
	st.cfgMu.Unlock()
	st.mu.Unlock()
	if !st.save() {
		return false
	}
	st.mu.Lock()
	if st.shortcutSaveDue == due {
		st.shortcutDirtyIDs = nil
	}
	st.mu.Unlock()
	setShortcutOverrides(next)
	st.publish(settingsDomainSave, settingsDomainCfg)
	return true
}

// applyShortcutOverride 应用单条快捷键覆盖并立即生效、持久化；空文本恢复默认，
// 解析失败或系统保留组合不写入。行内重置按钮等显式操作直接走这里，输入框走草稿防抖
// （见 noteShortcutDraftEdit），与其它文本输入一致（E-06）。
func (st *SettingsState) applyShortcutOverride(id string, text string) {
	if shortcutOverrideError(text) != "" {
		return
	}
	// 存规范化后的写法，避免别名（如 CmdOrCtrl）在回读时解析失败而静默回退默认。
	normalized := normalizeShortcutSpec(text)

	// 统一走 updateAndSave（内部按 mu → cfgMu 顺序加锁），setShortcutOverrides 与
	// invalidate 都在锁外调。重建注册表所需的覆盖表在闭包里拍下，不能在锁外回读 st.cfg。
	var next map[string]string
	st.updateAndSave(func(cfg *config.Config) {
		overrides := cfg.Shortcuts.ShortcutOverrides
		if normalized == "" {
			delete(overrides, id)
			if len(overrides) == 0 {
				cfg.Shortcuts.ShortcutOverrides = nil
			}
		} else {
			if overrides == nil {
				overrides = make(map[string]string)
				cfg.Shortcuts.ShortcutOverrides = overrides
			}
			overrides[id] = normalized
		}
		next = cfg.Shortcuts.ShortcutOverrides
	})

	setShortcutOverrides(next)
	st.publish(settingsDomainSave, settingsDomainCfg)
}

// resetShortcutOverrides 清空全部快捷键覆盖并立即生效、持久化。
func (st *SettingsState) resetShortcutOverrides() {
	// 清掉尚未落盘的草稿：全部恢复默认后，防抖窗口里的旧输入不能再写回配置。
	st.mu.Lock()
	st.shortcutDirtyIDs = nil
	st.mu.Unlock()

	st.updateAndSave(func(cfg *config.Config) {
		cfg.Shortcuts.ShortcutOverrides = nil
	})
	setShortcutOverrides(nil)
	st.publish(settingsDomainSave, settingsDomainCfg)
}
