package mcodeui

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
	"mcode/internal/procattr"
)

// terminalViewMounted is set by tests to observe terminal view lifetimes.
var terminalViewMounted func(ui.Element)

const terminalActionIconSize float32 = 12

var (
	terminalMu     sync.Mutex
	terminalStates = make(map[*chatState]*terminalState)
	newTerminal    = terminal.New
	// closeTerminal 供测试替换，避免关闭零值终端。
	closeTerminal = func(t *terminal.Terminal) error { return t.Close() }
	// terminalDone 供测试替换，获取终端退出通知 channel。
	terminalDone = func(t *terminal.Terminal) <-chan struct{} { return t.Done() }
	sendTerminal = func(t *terminal.Terminal, data []byte) { t.Send(data) }
	// terminalDir 供测试替换，返回终端通过 OSC 7 报告的工作目录。
	terminalDir = func(t *terminal.Terminal) string { return t.Dir() }
)

// 终端 dock 高度相关常量：默认高度、最小高度、拖拽条高度，以及 dock 之上聊天区至少保留的高度。
const (
	TerminalDockDefaultHeight float32 = 260
	TerminalDockMinHeight     float32 = 120
	// terminalDockResizerHeight 是 dock 上边缘拖拽条的高度（pt）。
	terminalDockResizerHeight float32 = 5
	// terminalHeaderHeight 是 dock 顶栏高度：比 ControlLG 高 4pt，容纳 14pt 图标与标签页。
	terminalHeaderHeight float32 = 36
	// terminalDockChatMinHeight 是 dock 之上聊天区至少保留的高度，用于计算高度上限。
	terminalDockChatMinHeight float32 = 200
)

// clampTerminalDockHeight 把终端 dock 高度夹取到合法范围：下限 TerminalDockMinHeight，
// 上限为窗口高度减去聊天区保留高度，且不低于下限。winH 未知（<=0）时只做下限钳制。
func clampTerminalDockHeight(h, winH float32) float32 {
	if h < TerminalDockMinHeight {
		h = TerminalDockMinHeight
	}
	if winH <= 0 {
		return h
	}
	maxHeight := winH - terminalDockChatMinHeight
	if maxHeight < TerminalDockMinHeight {
		maxHeight = TerminalDockMinHeight
	}
	if h > maxHeight {
		h = maxHeight
	}
	return h
}

// terminalDockPrefs 保存每个窗口的 dock 高度偏好，独立于 terminalState 存放：
// 关闭终端会删掉 terminalState，偏好仍要保留，供下次打开终端与写盘时使用。
var terminalDockPrefs = make(map[*chatState]float32)

// setTerminalDockHeightPreference 记录 dock 高度偏好（来自 ui-state.json）；
// h<=0 表示没有偏好，打开终端时用 TerminalDockDefaultHeight。
func setTerminalDockHeightPreference(s *chatState, h float32) {
	if s == nil {
		return
	}
	terminalMu.Lock()
	terminalDockPrefs[s] = h
	st := terminalStates[s]
	if st != nil && h > 0 {
		st.height = h
	}
	terminalMu.Unlock()
	if st != nil && h > 0 {
		publishTerminalState(s, st)
	}
}

// terminalDockHeightForPersist 返回写盘用的 dock 高度：优先当前终端状态的高度，
// 没有终端状态时回落到上次加载的偏好值；都没有返回 0（表示按默认高度）。
func terminalDockHeightForPersist(s *chatState) float32 {
	if s == nil {
		return 0
	}
	terminalMu.Lock()
	defer terminalMu.Unlock()
	if st, ok := terminalStates[s]; ok && st.height > 0 {
		return st.height
	}
	return terminalDockPrefs[s]
}

// releaseTerminalDockPreference 在窗口关闭时清掉 dock 高度偏好，避免按 chatState 累积。
func releaseTerminalDockPreference(s *chatState) {
	if s == nil {
		return
	}
	terminalMu.Lock()
	delete(terminalDockPrefs, s)
	terminalMu.Unlock()
}

// terminalTab 表示单个终端标签页实例。
type terminalTab struct {
	id   int
	term *terminal.Terminal
	dir  string
	main bool
	err  string
	// lastOutput 在进程退出置空 term 前保留最近一次回滚输出，避免快照丢失输出内容。
	lastOutput string
	// fontSize 记录已经应用到该终端上的字号，用于发现设置里的字号变化。
	fontSize int
}

// terminalSearchState 是终端搜索条的状态。它是纯数据值类型，变换都用值方法返回新值，
// 方便单测直接覆盖打开、改词、收状态、关窗等切换。
type terminalSearchState struct {
	open      bool
	tabID     int
	text      string
	total     int
	selected  int
	searching bool
}

// opened 打开搜索条：绑定到 tabID 标签，清空上一次的搜索词与匹配计数。
func (ss terminalSearchState) opened(tabID int) terminalSearchState {
	return terminalSearchState{open: true, tabID: tabID}
}

// closed 关闭搜索条，同时清空匹配计数与绑定标签。
func (ss terminalSearchState) closed() terminalSearchState {
	return terminalSearchState{text: ss.text}
}

// withText 设置搜索词；词变了就重置计数等待新的搜索状态，清空则回到未搜索状态。
func (ss terminalSearchState) withText(text string) terminalSearchState {
	if ss.text == text {
		return ss
	}
	ss.text = text
	ss.total, ss.selected, ss.searching = 0, 0, text != ""
	return ss
}

// withStatus 写入 mygo 回报的搜索状态；与当前搜索词不一致的旧状态（用户已经改了词）忽略。
func (ss terminalSearchState) withStatus(text string, total, selected int, searching bool) terminalSearchState {
	if text != ss.text {
		return ss
	}
	ss.total, ss.selected, ss.searching = total, selected, searching
	return ss
}

// matchLabel 返回匹配计数文案：无词时为空，搜索中提示进度，无匹配时明说，否则显示「第几个/共几个」。
func (ss terminalSearchState) matchLabel() string {
	switch {
	case ss.text == "":
		return ""
	case ss.searching && ss.total == 0:
		return locale.T("sideTermSearching")
	case ss.total == 0:
		return locale.T("sideTermNoMatch")
	case ss.selected <= 0:
		return locale.T("sideTermMatchesCount", "count", ss.total)
	default:
		return fmt.Sprintf("%d/%d", ss.selected, ss.total)
	}
}

// terminalState 维护单个聊天会话视图下的内嵌终端状态。
type terminalState struct {
	visible    bool
	focused    bool
	height     float32
	tabs       map[string][]*terminalTab
	active     map[string]int
	nextTabID  int
	newTabOpen bool
	errors     map[string]string
	restoring  map[string]bool
	restored   map[string]bool
	closed     bool
	// search 是终端搜索条的状态，作用于 active 标签。
	search  terminalSearchState
	viewPub snapPub[uint64]
}

func publishTerminalState(s *chatState, st *terminalState) {
	publishViewRevision(s, &terminalMu, &st.viewPub)
}

func invalidateTerminalState(s *chatState, st *terminalState) {
	publishTerminalState(s, st)
	s.invalidate()
}

// getTerminalState 获取或初始化当前 chatState 的终端面板状态。
func getTerminalState(s *chatState) *terminalState {
	if s == nil {
		return nil
	}
	terminalMu.Lock()
	defer terminalMu.Unlock()
	st, ok := terminalStates[s]
	if !ok {
		// 新建状态沿用上次持久化的高度偏好，没有偏好时用默认高度。
		height := TerminalDockDefaultHeight
		if pref := terminalDockPrefs[s]; pref > 0 {
			height = pref
		}
		st = &terminalState{
			height:     height,
			tabs:       make(map[string][]*terminalTab),
			active:     make(map[string]int),
			errors:     make(map[string]string),
			restoring:  make(map[string]bool),
			restored:   make(map[string]bool),
			nextTabID:  1,
			newTabOpen: false,
		}
		terminalStates[s] = st
	}
	return st
}

// getSelectedThreadDirs 获取当前选中会话的 threadID、工作目录与主项目目录。
// workDir 优先使用 s.client.ThreadWorkDir(threadID)，否则使用主项目 Path。
// mainDir 始终为 s.threads 里该会话所属 ProjectID 对应的 s.projects[].Path。
// 读写 s 字段时持有 s.mu。
func getSelectedThreadDirs(s *chatState) (threadID, workDir, mainDir string) {
	if s == nil {
		return "", "", ""
	}
	s.mu.Lock()
	threadID = s.selectedThreadID
	var projectID string
	if threadID != "" {
		for _, th := range s.threads {
			if th.ID == threadID {
				projectID = th.ProjectID
				break
			}
		}
	}
	if projectID != "" {
		for _, p := range s.projects {
			if p.ID == projectID {
				mainDir = p.Path
				break
			}
		}
	}
	s.mu.Unlock()

	if threadID != "" && s.client != nil {
		if dir, ok := s.client.ThreadWorkDir(threadID); ok {
			workDir = dir
		}
	}
	if workDir == "" {
		workDir = mainDir
	}
	return threadID, workDir, mainDir
}

// getSelectedThreadWorkDir 获取当前选中会话所属的 threadID 与工作目录。
func getSelectedThreadWorkDir(s *chatState) (threadID string, workDir string) {
	tid, wdir, _ := getSelectedThreadDirs(s)
	return tid, wdir
}

// getTerminalScrollbackLines 从 chatState 关联的设置状态读取当前配置的终端缓冲行数。
func getTerminalScrollbackLines(s *chatState) int {
	if s != nil {
		if st := getChatSettings(s); st != nil {
			st.mu.Lock()
			lines := st.cfg.Workbench.TerminalScrollbackLines
			st.mu.Unlock()
			if lines > 0 {
				return lines
			}
		}
	}
	return config.DefaultTerminalScrollback
}

// getTerminalFontSize 为终端启动和后台恢复读取主题快照。
func getTerminalFontSize(s *chatState) int { return currentThemeFontsPeek().terminal }

// getTerminalConfiguredShell 从 chatState 关联的设置状态读取当前配置的终端 Shell。
func getTerminalConfiguredShell(s *chatState) string {
	if s != nil {
		if st := getChatSettings(s); st != nil {
			st.mu.Lock()
			sh := st.cfg.Workbench.TerminalShell
			st.mu.Unlock()
			return sh
		}
	}
	return ""
}

// defaultFallbackShell 返回系统默认 shell。
func defaultFallbackShell() string {
	if runtime.GOOS == "darwin" {
		return "/bin/zsh"
	}
	if runtime.GOOS == "windows" {
		if _, err := exec.LookPath("pwsh.exe"); err == nil {
			return "pwsh.exe"
		}
		return "powershell.exe"
	}
	return "/bin/sh"
}

// shellPathExists 检查指定路径或可执行文件是否存在且不为目录。
func shellPathExists(path string) bool {
	if fi, err := os.Stat(path); err == nil {
		return !fi.IsDir()
	}
	if lp, err := exec.LookPath(path); err == nil {
		if fi, err := os.Stat(lp); err == nil && !fi.IsDir() {
			return true
		}
	}
	return false
}

// resolveTerminalShell 根据配置与环境变量解析终端启动所使用的 shell。
// 若 configured 去掉首尾空白后非空且对应路径存在，则优先采用配置；
// 为空或路径不存在时退回默认 shell（$SHELL 或系统默认值），保证终端不启动失败。
func resolveTerminalShell(configured, envShell string) string {
	defShell := strings.TrimSpace(envShell)
	if defShell == "" || !shellPathExists(defShell) {
		defShell = defaultFallbackShell()
	}

	conf := strings.TrimSpace(configured)
	if conf == "" {
		return defShell
	}

	// 配置值是外部终端应用名（Terminal、iTerm、WezTerm 等）时，内嵌终端仍用系统默认 shell，
	// 避免把终端应用本身当成 shell 启动。
	if _, ok := resolveTerminalApp(conf); ok {
		return defShell
	}

	if shellPathExists(conf) {
		return conf
	}
	return defShell
}

// terminalAppCandidate 描述一个可选的外部终端应用：Name 是配置里保存与下拉中显示的名字，Bundle 是 macOS 上的 .app 名称，
// WinExe 是 Windows 上的可执行文件名。
type terminalAppCandidate struct {
	Name   string
	Bundle string
	WinExe string
	// System 表示系统自带应用，始终列入选项。
	System bool
}

// terminalAppCandidates 按固定顺序列出 macOS 支持的外部终端应用。
var terminalAppCandidates = []terminalAppCandidate{
	{Name: "Terminal", Bundle: "Terminal.app", System: true},
	{Name: "iTerm", Bundle: "iTerm.app"},
	{Name: "Ghostty", Bundle: "Ghostty.app"},
	{Name: "Warp", Bundle: "Warp.app"},
	{Name: "WezTerm", Bundle: "WezTerm.app"},
	{Name: "Alacritty", Bundle: "Alacritty.app"},
	{Name: "kitty", Bundle: "kitty.app"},
}

// windowsTerminalAppCandidates 按固定顺序列出 Windows 支持的外部终端应用；
// Windows Terminal 需要能在 PATH 中找到，PowerShell 与命令提示符系统自带，始终可用。
var windowsTerminalAppCandidates = []terminalAppCandidate{
	{Name: "Windows Terminal", WinExe: "wt.exe"},
	{Name: "PowerShell", WinExe: "powershell.exe", System: true},
	{Name: "命令提示符", WinExe: "cmd.exe", System: true},
}

// terminalGOOS 是终端分支使用的平台标识，测试中可替换。
var terminalGOOS = runtime.GOOS

// terminalAppLookPath 在 PATH 中查找可执行文件，测试中可替换。
var terminalAppLookPath = exec.LookPath

// defaultTerminalAppName 是未配置或配置无法识别时用于外部打开目录的终端应用（macOS）。
const defaultTerminalAppName = "Terminal"

// terminalAppCandidatesForGOOS 返回当前平台支持的终端应用候选。
func terminalAppCandidatesForGOOS() []terminalAppCandidate {
	if terminalGOOS == "windows" {
		return windowsTerminalAppCandidates
	}
	return terminalAppCandidates
}

// terminalAppInstalled 检查应用路径是否为已安装的 .app，测试中可替换。
var terminalAppInstalled = func(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// terminalAppCandidatePaths 返回应用可能的安装位置：系统自带应用在 /System/Applications/Utilities，其余在 /Applications 与 ~/Applications。
func terminalAppCandidatePaths(app terminalAppCandidate) []string {
	if app.System {
		return []string{filepath.Join("/System/Applications/Utilities", app.Bundle)}
	}
	paths := []string{filepath.Join("/Applications", app.Bundle)}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		paths = append(paths, filepath.Join(home, "Applications", app.Bundle))
	}
	return paths
}

// detectInstalledTerminalApps 按固定顺序返回已安装的终端应用名；系统自带的应用始终列举。
func detectInstalledTerminalApps(installed func(string) bool) []string {
	if terminalGOOS == "windows" {
		return detectWindowsTerminalApps(terminalAppLookPath)
	}
	apps := make([]string, 0, len(terminalAppCandidates))
	for _, app := range terminalAppCandidates {
		if app.System {
			apps = append(apps, app.Name)
			continue
		}
		for _, path := range terminalAppCandidatePaths(app) {
			if installed != nil && installed(path) {
				apps = append(apps, app.Name)
				break
			}
		}
	}
	return apps
}

// detectWindowsTerminalApps 返回 Windows 上可用的终端应用：Windows Terminal 需在 PATH 中找到 wt.exe，
// PowerShell 与命令提示符系统自带，始终列出。
func detectWindowsTerminalApps(lookPath func(string) (string, error)) []string {
	apps := make([]string, 0, len(windowsTerminalAppCandidates))
	for _, app := range windowsTerminalAppCandidates {
		if app.System {
			apps = append(apps, app.Name)
			continue
		}
		if lookPath == nil {
			continue
		}
		if _, err := lookPath(app.WinExe); err == nil {
			apps = append(apps, app.Name)
		}
	}
	return apps
}

var (
	terminalAppsOnce  sync.Once
	terminalAppsCache []string
)

// installedTerminalApps 返回已安装的终端应用名，按固定顺序排列；只检测一次并缓存结果。
func installedTerminalApps() []string {
	terminalAppsOnce.Do(func() {
		terminalAppsCache = detectInstalledTerminalApps(terminalAppInstalled)
	})
	return append([]string(nil), terminalAppsCache...)
}

// terminalAppDisplayName 返回终端应用在下拉菜单中的本地化显示名称，同时保持配置里保存的规范标识不变。
func terminalAppDisplayName(name string) string {
	if name == "命令提示符" {
		return locale.T("miscTerminalCmdPrompt")
	}
	return name
}

// terminalAppOptions 返回「默认终端」下拉的选项与选中项：已安装的终端应用按固定顺序排列，
// 当前配置值不在其中时（旧版本保存的 shell 路径等）也作为一项保留。
func terminalAppOptions(current string) (options []string, selected string) {
	raw := installedTerminalApps()
	options = make([]string, len(raw))
	for i, opt := range raw {
		options[i] = terminalAppDisplayName(opt)
	}
	cur := strings.TrimSpace(current)
	if cur == "" {
		if len(options) > 0 {
			return options, options[0]
		}
		return options, ""
	}
	if cur == "命令提示符" || strings.EqualFold(cur, locale.In("en").T("miscTerminalCmdPrompt")) {
		cur = terminalAppDisplayName("命令提示符")
	}
	for _, opt := range options {
		if opt == cur {
			return options, cur
		}
	}
	return append(options, cur), cur
}

// resolveTerminalApp 把配置值解析为终端应用：接受应用名、macOS 的 .app 名称或路径、Windows 的可执行文件名，忽略大小写与首尾空白。
func resolveTerminalApp(configured string) (terminalAppCandidate, bool) {
	v := strings.TrimSpace(configured)
	if v == "" {
		return terminalAppCandidate{}, false
	}
	base := strings.TrimSuffix(filepath.Base(v), ".app")
	for _, app := range terminalAppCandidatesForGOOS() {
		if strings.EqualFold(v, app.Name) || (app.Name == "命令提示符" && strings.EqualFold(v, locale.In("en").T("miscTerminalCmdPrompt"))) {
			return app, true
		}
		if app.Bundle != "" && strings.EqualFold(base, strings.TrimSuffix(app.Bundle, ".app")) {
			return app, true
		}
		if app.WinExe != "" && (strings.EqualFold(base, app.WinExe) || strings.EqualFold(base, strings.TrimSuffix(app.WinExe, ".exe"))) {
			return app, true
		}
	}
	return terminalAppCandidate{}, false
}

// externalTerminalRunner 执行打开外部终端的命令，测试中可替换。
var externalTerminalRunner = func(args ...string) error {
	cmd := exec.Command("open", args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// externalTerminalExecRunner 在 Windows 上直接启动外部终端命令，测试中可替换。
var externalTerminalExecRunner = func(name string, args ...string) error {
	cmd := procattr.HideWindow(exec.Command(name, args...))
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// windowsDefaultTerminalApp 返回 Windows 上的默认终端应用：装了 Windows Terminal 就用它，否则用 PowerShell。
func windowsDefaultTerminalApp() terminalAppCandidate {
	if _, err := terminalAppLookPath("wt.exe"); err == nil {
		return terminalAppCandidate{Name: "Windows Terminal", WinExe: "wt.exe"}
	}
	return terminalAppCandidate{Name: "PowerShell", WinExe: "powershell.exe"}
}

// windowsTerminalCommand 返回在 Windows 上用指定终端打开 dir 的命令名与参数。
// Windows Terminal 直接以 -d 指定目录；PowerShell 与命令提示符借 cmd /c start /D 切换工作目录。
func windowsTerminalCommand(app terminalAppCandidate, dir string) (string, []string) {
	switch app.Name {
	case "Windows Terminal":
		return "wt.exe", []string{"-d", dir}
	case "命令提示符":
		return "cmd", []string{"/c", "start", "", "/D", dir, "cmd.exe"}
	default:
		return "cmd", []string{"/c", "start", "", "/D", dir, "powershell.exe", "-NoExit"}
	}
}

// openDirInExternalTerminal 用配置的终端应用在 dir 打开外部终端窗口。
// macOS 上用 open -a <App名> <目录> 打开；Windows 上直接启动对应终端命令。
// 未配置或配置值不是已知终端应用时，分别退回 Terminal 与 Windows Terminal（未安装则 PowerShell）。
func openDirInExternalTerminal(dir, configured string) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New(locale.T("sideTermErrNoWorkDir"))
	}
	if terminalGOOS == "windows" {
		app, ok := resolveTerminalApp(configured)
		if !ok {
			app = windowsDefaultTerminalApp()
		}
		name, args := windowsTerminalCommand(app, dir)
		return externalTerminalExecRunner(name, args...)
	}
	app := defaultTerminalAppName
	if resolved, ok := resolveTerminalApp(configured); ok {
		app = resolved.Name
	}
	return externalTerminalRunner("-a", app, dir)
}

// startTerminalProcess 根据指定目录启动底层终端实例，缓冲行数、字体字号与终端 Shell 读取当前配置。
func startTerminalProcess(s *chatState, dir string) (*terminal.Terminal, error) {
	var termRef atomic.Pointer[terminal.Terminal]
	// LinkAt 在终端持锁时回调，不能调用 terminalDir，工作目录由 OnDirChange 记在这里。
	var liveDir atomic.Pointer[string]
	liveDir.Store(&dir)
	opts := terminal.Options{
		Dir:        dir,
		Scrollback: getTerminalScrollbackLines(s),
		// 字体族里带上 Nerd Font 回退，否则 oh-my-zsh 等主题的图标会显示成方块。
		Font: terminal.Font{Family: terminalFontFamily(), Size: float32(getTerminalFontSize(s))},
		// 减少动效时禁用终端光标闪烁，避免每 600ms 触发一次重绘。
		NoBlink: reduceMotionPeek(),
		// 搜索状态回报给搜索条的匹配计数；按键里处理 ⌘F 打开搜索条。
		OnTitle: func(string) {
			terminalMu.Lock()
			st := terminalStates[s]
			terminalMu.Unlock()
			if st != nil {
				publishTerminalState(s, st)
			}
		},
		OnDirChange: func(newDir string) {
			if d := strings.TrimSpace(newDir); d != "" {
				liveDir.Store(&d)
			}
			updateTerminalTabDir(s, termRef.Load(), newDir)
		},
		OnSearch: func(status terminal.SearchStatus) { handleTerminalSearchStatus(s, status) },
		OnKey:    func(mods ui.Modifiers, key ui.Key) bool { return handleTerminalSearchKey(s, mods, key) },
		// Command+click 打开链接：URL 交回 mygo 用系统浏览器打开，文件路径在 handleTerminalOpenLink 里处理。
		OpenLink: func(link string) bool {
			cwd := dir
			if t := termRef.Load(); t != nil {
				if live := strings.TrimSpace(terminalDir(t)); live != "" {
					cwd = live
				}
			}
			return handleTerminalOpenLink(s, cwd, link)
		},
		LinkAt: func(screen terminal.LinkScreen, col, row int) (terminal.Link, bool) {
			return wrappedTerminalPathAt(screen, *liveDir.Load(), col, row)
		},
		// 列数变化时先按旧宽度清掉 zsh 提示符，避免右提示符重排后留下错位残行。
		ShellIntegration: true,
	}
	if shellCmd := resolveTerminalShell(getTerminalConfiguredShell(s), os.Getenv("SHELL")); shellCmd != "" {
		opts.Command = []string{shellCmd}
	}
	if os.Getenv("LANG") == "" && os.Getenv("LC_ALL") == "" {
		opts.Env = append(opts.Env, "LANG=en_US.UTF-8")
	}
	term, err := newTerminal(opts)
	if err == nil && term != nil {
		termRef.Store(term)
	}
	return term, err
}

// updateTerminalTabDir 在 shell 通过 OSC 7 报告工作目录变化时同步 tab.dir 并更新快照。
func updateTerminalTabDir(s *chatState, term *terminal.Terminal, newDir string) {
	newDir = strings.TrimSpace(newDir)
	if s == nil || term == nil || newDir == "" {
		return
	}
	terminalMu.Lock()
	st := terminalStates[s]
	var persistTID string
	if st != nil && !st.closed {
		for tid, tabs := range st.tabs {
			for _, tb := range tabs {
				if tb != nil && tb.term == term {
					if tb.dir != newDir {
						tb.dir = newDir
						persistTID = tid
					}
					break
				}
			}
			if persistTID != "" {
				break
			}
		}
	}
	terminalMu.Unlock()
	if persistTID != "" {
		persistTerminalState(s, persistTID)
	}
}

// attachTerminalListener 监听终端退出事件并在退出后标记标签状态。
func attachTerminalListener(s *chatState, threadID string, tab *terminalTab, term *terminal.Terminal) <-chan struct{} {
	if term == nil {
		return nil
	}
	doneCh := terminalDone(term)
	if doneCh == nil {
		return nil
	}
	finished := make(chan struct{})
	closeTerm := closeTerminal
	go func(tid string, t *terminal.Terminal, targetTab *terminalTab) {
		defer close(finished)
		<-doneCh
		// 置空 term 前先在锁外抓一次回滚输出，之后 persistTerminalState 会沿用这份 lastOutput。
		lastOut := captureTerminalOutput(t)
		terminalMu.Lock()
		owned := false
		curSt := terminalStates[s]
		if curSt != nil {
			for _, tb := range curSt.tabs[tid] {
				if tb == targetTab && tb.term == t {
					tb.lastOutput = lastOut
					tb.term = nil
					tb.err = locale.T("sideTermExited")
					owned = true
					break
				}
			}
		}
		terminalMu.Unlock()
		if owned {
			persistTerminalState(s, tid)
			_ = closeTerm(t)
			invalidateTerminalState(s, curSt)
		}
	}(threadID, term, tab)
	return finished
}

// createTerminalTab 为会话新建一个终端标签页。
func createTerminalTab(s *chatState, st *terminalState, dir string, main bool) (*terminalTab, error) {
	if dir == "" {
		return nil, errors.New(locale.T("sideTermErrNoWorkDir"))
	}
	threadID, _ := getSelectedThreadWorkDir(s)
	if threadID == "" {
		return nil, errors.New(locale.T("sideTermErrNoChat"))
	}
	terminalMu.Lock()
	if st.closed {
		terminalMu.Unlock()
		return nil, errors.New(locale.T("sideTermErrWindowClosed"))
	}
	terminalMu.Unlock()

	term, err := startTerminalProcess(s, dir)
	if err != nil {
		terminalMu.Lock()
		st.errors[threadID] = err.Error()
		terminalMu.Unlock()
		publishTerminalState(s, st)
		return nil, err
	}

	// 字号在拿 terminalMu 之前读，避免与设置侧的加锁顺序交叉。
	fontSize := getTerminalFontSize(s)
	if term != nil {
		if liveDir := strings.TrimSpace(terminalDir(term)); liveDir != "" {
			dir = liveDir
		}
	}

	terminalMu.Lock()
	if st.closed {
		terminalMu.Unlock()
		if term != nil {
			_ = closeTerminal(term)
		}
		return nil, errors.New(locale.T("sideTermErrWindowClosed"))
	}

	tabID := st.nextTabID
	st.nextTabID++
	tab := &terminalTab{
		id:   tabID,
		term: term,
		dir:  dir,
		main: main,
		// 记录已应用的字号，避免首帧再把同样的字号写一遍。
		fontSize: fontSize,
	}
	st.tabs[threadID] = append(st.tabs[threadID], tab)
	st.active[threadID] = tabID
	st.restored[threadID] = true
	delete(st.restoring, threadID)
	delete(st.errors, threadID)
	terminalMu.Unlock()

	attachTerminalListener(s, threadID, tab, term)
	if term != nil {
		updateTerminalTabDir(s, term, terminalDir(term))
	}
	persistTerminalState(s, threadID)
	publishTerminalState(s, st)
	return tab, nil
}

// activeTerminalTab 返回 active id 对应的标签，找不到时返回 nil。调用方需持有 terminalMu。
func activeTerminalTab(st *terminalState, threadID string) *terminalTab {
	if st == nil || threadID == "" {
		return nil
	}
	activeID, ok := st.active[threadID]
	if !ok {
		return nil
	}
	for _, tab := range st.tabs[threadID] {
		if tab.id == activeID {
			return tab
		}
	}
	return nil
}

// switchTerminalTab 切换当前会话的活动标签页。
func switchTerminalTab(s *chatState, st *terminalState, threadID string, id int) {
	if s == nil || st == nil || threadID == "" {
		return
	}
	terminalMu.Lock()
	found := false
	for _, tab := range st.tabs[threadID] {
		if tab.id == id {
			found = true
			break
		}
	}
	if found {
		st.active[threadID] = id
	}
	terminalMu.Unlock()
	if found {
		persistTerminalState(s, threadID)
		invalidateTerminalState(s, st)
	}
}

// closeTerminalTab 关闭指定终端标签页并清理底层终端进程。
func closeTerminalTab(s *chatState, st *terminalState, threadID string, id int) {
	if s == nil || st == nil || threadID == "" {
		return
	}
	terminalMu.Lock()
	tabs := st.tabs[threadID]
	idx := -1
	for i, tab := range tabs {
		if tab.id == id {
			idx = i
			break
		}
	}
	if idx == -1 {
		terminalMu.Unlock()
		return
	}

	targetTab := tabs[idx]
	termToClose := targetTab.term
	wasActive := st.active[threadID] == id

	newTabs := make([]*terminalTab, 0, len(tabs)-1)
	newTabs = append(newTabs, tabs[:idx]...)
	newTabs = append(newTabs, tabs[idx+1:]...)
	st.tabs[threadID] = newTabs

	if len(newTabs) == 0 {
		delete(st.active, threadID)
		delete(st.errors, threadID)
		delete(st.restored, threadID)
		st.visible = false
		st.focused = false
		st.newTabOpen = false
	} else if wasActive {
		if idx < len(newTabs) {
			st.active[threadID] = newTabs[idx].id
		} else {
			st.active[threadID] = newTabs[len(newTabs)-1].id
		}
	}
	terminalMu.Unlock()

	if termToClose != nil {
		_ = closeTerminal(termToClose)
	}
	persistTerminalState(s, threadID)
	publishHeaderTerminalVisible(s)
	invalidateTerminalState(s, st)
}

// restartTerminalTab 对已退出的标签重新启动终端。
func restartTerminalTab(s *chatState, st *terminalState, threadID string, id int) (*terminal.Terminal, error) {
	if s == nil || st == nil || threadID == "" {
		return nil, errors.New(locale.T("sideTermErrNoChat"))
	}
	terminalMu.Lock()
	if st.closed {
		terminalMu.Unlock()
		return nil, errors.New(locale.T("sideTermErrWindowClosed"))
	}
	var targetTab *terminalTab
	for _, tb := range st.tabs[threadID] {
		if tb.id == id {
			targetTab = tb
			break
		}
	}
	if targetTab == nil {
		terminalMu.Unlock()
		return nil, errors.New(locale.T("sideTermErrTabClosed"))
	}
	if targetTab.term != nil {
		term := targetTab.term
		terminalMu.Unlock()
		return term, nil
	}
	dir := targetTab.dir
	terminalMu.Unlock()

	term, err := startTerminalProcess(s, dir)
	if err != nil {
		terminalMu.Lock()
		if targetTab.term == nil {
			targetTab.err = err.Error()
		}
		terminalMu.Unlock()
		invalidateTerminalState(s, st)
		return nil, err
	}

	liveDir := ""
	if term != nil {
		liveDir = strings.TrimSpace(terminalDir(term))
	}

	terminalMu.Lock()
	found := false
	for _, tab := range st.tabs[threadID] {
		if tab == targetTab {
			found = true
			break
		}
	}
	if st.closed || !found || targetTab.term != nil {
		existing := targetTab.term
		closed := st.closed
		terminalMu.Unlock()
		if term != nil {
			_ = closeTerminal(term)
		}
		if existing != nil && !closed && found {
			return existing, nil
		}
		return nil, errors.New(locale.T("sideTermErrTabClosed"))
	}
	targetTab.term = term
	if liveDir != "" {
		targetTab.dir = liveDir
	}
	targetTab.err = ""
	targetTab.lastOutput = ""
	terminalMu.Unlock()

	attachTerminalListener(s, threadID, targetTab, term)
	if term != nil {
		updateTerminalTabDir(s, term, terminalDir(term))
	}
	invalidateTerminalState(s, st)
	return term, nil
}

// getOrCreateTerminal 为当前会话获取或创建终端实例。
// 已退出的活动标签在原目录重启；没有标签时才创建。
func getOrCreateTerminal(s *chatState, st *terminalState, workDir string) (*terminal.Terminal, error) {
	threadID, _ := getSelectedThreadWorkDir(s)
	if threadID == "" {
		return nil, errors.New(locale.T("sideTermErrNoChat"))
	}
	terminalMu.Lock()
	closed := st.closed
	actTab := activeTerminalTab(st, threadID)
	if !closed && actTab != nil && actTab.term != nil {
		term := actTab.term
		terminalMu.Unlock()
		return term, nil
	}
	terminalMu.Unlock()
	if closed {
		return nil, errors.New(locale.T("sideTermErrWindowClosed"))
	}
	if actTab != nil {
		return restartTerminalTab(s, st, threadID, actTab.id)
	}

	// 没有标签：有持久化记录时按记录重建（含历史输出），否则新建一个默认标签。
	restored := restoreTerminalTabs(s, st, threadID, workDir)
	if len(restored) == 0 {
		return nil, errors.New(locale.T("sideTermErrCreateFailed"))
	}
	terminalMu.Lock()
	active := activeTerminalTab(st, threadID)
	var term *terminal.Terminal
	if active != nil {
		term = active.term
	}
	terminalMu.Unlock()
	if term == nil {
		return nil, errors.New(locale.T("sideTermErrCreateFailed"))
	}
	return term, nil
}

// toggleTerminal 切换终端面板的显示状态。
func toggleTerminal(s *chatState) {
	if s == nil {
		return
	}
	st := getTerminalState(s)
	terminalMu.Lock()
	st.visible = !st.visible
	if !st.visible {
		st.focused = false
	}
	terminalMu.Unlock()
	publishHeaderTerminalVisible(s)
	invalidateTerminalState(s, st)
}

// runTerminalSearch 把搜索词交给 mygo 终端搜索：高亮匹配并滚动到最新的一个；空词表示结束搜索。
func runTerminalSearch(term *terminal.Terminal, text string) {
	if term == nil {
		return
	}
	if text == "" {
		term.EndSearch()
		return
	}
	term.Search(text)
}

// terminalSearchStep 切到下一个（back=false）或上一个（back=true）匹配。
// mygo 的 SearchNext 朝更早的输出走，SearchPrevious 相反。
func terminalSearchStep(term *terminal.Terminal, back bool) {
	if term == nil {
		return
	}
	if back {
		term.SearchPrevious()
		return
	}
	term.SearchNext()
}

// handleTerminalSearchStatus 记录 mygo 回报的搜索状态（匹配总数、当前第几个），供搜索条显示。
// 它在渲染终端时由 mygo 在主线程回调，因此这里只改状态并请求重绘。
func handleTerminalSearchStatus(s *chatState, status terminal.SearchStatus) {
	if s == nil {
		return
	}
	terminalMu.Lock()
	st, ok := terminalStates[s]
	if !ok {
		terminalMu.Unlock()
		return
	}
	next := st.search.withStatus(status.Text, status.Total, status.Selected, status.Searching)
	changed := next != st.search
	st.search = next
	terminalMu.Unlock()
	if changed {
		invalidateTerminalState(s, st)
	}
}

// terminalFocused 在终端视图可见、聚焦且当前会话存在活动终端标签时返回 true。
func terminalFocused(s *chatState) bool {
	if s == nil {
		return false
	}
	// 取 threadID 要先拿 s.mu，不能在持有 terminalMu 时取，避免与别处的加锁顺序相反。
	threadID, _ := getSelectedThreadWorkDir(s)
	terminalMu.Lock()
	defer terminalMu.Unlock()
	st, ok := terminalStates[s]
	if !ok || !st.visible || !st.focused {
		return false
	}
	tab := activeTerminalTab(st, threadID)
	return tab != nil && tab.term != nil
}

// terminalClearScreen 供测试替换，避免对零值终端调用真实清屏。
var terminalClearScreen = func(t *terminal.Terminal) bool { return t.ClearScreen() }

// clearFocusedTerminal 在终端视图可见、聚焦且存在活动标签时清屏并返回 true。
func clearFocusedTerminal(s *chatState) bool {
	if s == nil {
		return false
	}
	// 取 threadID 要先拿 s.mu，不能在持有 terminalMu 时取，避免与别处的加锁顺序相反。
	threadID, _ := getSelectedThreadWorkDir(s)
	terminalMu.Lock()
	st, ok := terminalStates[s]
	if !ok || !st.visible || !st.focused {
		terminalMu.Unlock()
		return false
	}
	tab := activeTerminalTab(st, threadID)
	if tab == nil || tab.term == nil {
		terminalMu.Unlock()
		return false
	}
	term := tab.term
	terminalMu.Unlock()
	terminalClearScreen(term)
	return true
}

// openTerminalSearchIfFocused 在终端视图聚焦且存在活动标签时打开终端搜索条并返回 true。
func openTerminalSearchIfFocused(s *chatState) bool {
	return openTerminalSearch(s, true)
}

func openTerminalSearch(s *chatState, requireFocus bool) bool {
	if s == nil {
		return false
	}
	if requireFocus && !terminalFocused(s) {
		return false
	}
	// 取 threadID 要先拿 s.mu，不能在持有 terminalMu 时取，避免与别处的加锁顺序相反。
	threadID, _ := getSelectedThreadWorkDir(s)
	terminalMu.Lock()
	st, ok := terminalStates[s]
	if !ok {
		terminalMu.Unlock()
		return false
	}
	tab := activeTerminalTab(st, threadID)
	if tab == nil || tab.term == nil {
		terminalMu.Unlock()
		return false
	}
	st.search = st.search.opened(tab.id)
	term := tab.term
	terminalMu.Unlock()
	// 重新打开时清掉上一次的高亮，搜索词从空开始。
	term.EndSearch()
	invalidateTerminalState(s, st)
	return true
}

// handleTerminalSearchKey 在终端聚焦时处理搜索快捷键：打开搜索条与关闭搜索条。
// OnKey 只能在终端视图拿到键盘焦点时被调用，所以这里是终端范围内的局部按键处理。
func handleTerminalSearchKey(s *chatState, mods ui.Modifiers, key ui.Key) bool {
	if s == nil {
		return false
	}
	// macOS 用 ⌘F；其他平台用 Ctrl+Shift+F，把 Ctrl+F（shell 的前移一个字符）留给终端。
	openKey := mods == ui.Cmd && key == ui.KeyF
	if runtime.GOOS != "darwin" {
		openKey = mods == ui.Ctrl|ui.Shift && key == ui.KeyF
	}
	if !openKey && !(key == ui.KeyEscape && mods == 0) {
		return false
	}
	if openKey {
		return openTerminalSearch(s, false)
	}
	// 取 threadID 要先拿 s.mu，不能在持有 terminalMu 时取，避免与别处的加锁顺序相反。
	threadID, _ := getSelectedThreadWorkDir(s)
	terminalMu.Lock()
	st, ok := terminalStates[s]
	if !ok || !st.search.open {
		terminalMu.Unlock()
		return false
	}
	tabID := st.search.tabID
	st.search = st.search.closed()
	var term *terminal.Terminal
	for _, tab := range st.tabs[threadID] {
		if tab.id == tabID && tab.term != nil {
			term = tab.term
		}
	}
	terminalMu.Unlock()
	if term != nil {
		term.EndSearch()
	}
	invalidateTerminalState(s, st)
	return true
}

// closeTerminalSearch 关闭搜索条，并清掉对应终端上的高亮。
func closeTerminalSearch(s *chatState, st *terminalState) {
	if st == nil {
		return
	}
	terminalMu.Lock()
	tabID := st.search.tabID
	st.search = st.search.closed()
	var term *terminal.Terminal
	for _, tabs := range st.tabs {
		for _, tab := range tabs {
			if tab.id == tabID && tab.term != nil {
				term = tab.term
			}
		}
	}
	terminalMu.Unlock()
	if term != nil {
		term.EndSearch()
	}
	if s != nil {
		invalidateTerminalState(s, st)
	}
}

// syncTerminalFontSize 把配置里的终端字号应用到 threadID 下已打开的终端：mygo 的 SetFont
// 支持运行时改字号，所以设置改完不必重开标签。只在记录的已应用字号不同时才调用，
// 避免每帧覆盖用户用滚轮临时缩放的字号。
func syncTerminalFontSize(st *terminalState, threadID string, size int) {
	if st == nil || threadID == "" {
		return
	}
	type pendingFont struct {
		term *terminal.Terminal
		size int
	}
	var pending []pendingFont
	terminalMu.Lock()
	for _, tab := range st.tabs[threadID] {
		if tab.term != nil && tab.fontSize != size {
			tab.fontSize = size
			pending = append(pending, pendingFont{term: tab.term, size: size})
		}
	}
	terminalMu.Unlock()
	for _, p := range pending {
		p.term.SetFont(terminal.Font{Family: terminalFontFamily(), Size: float32(p.size)})
	}
}

// renderTerminalSearchBar 渲染终端搜索条：输入框、匹配计数、上一个/下一个、大小写开关与关闭按钮。
// 样式跟 dock 顶栏保持一致：底部一条分隔线、12 号文本，颜色全部取自主题。
func renderTerminalSearchBar(s *chatState, st *terminalState, getActTab func() *terminalTab) {
	viewSig := headerUint64Signal(&terminalMu, &st.viewPub)
	readSearch := func() terminalSearchState {
		viewSig.Get()
		terminalMu.Lock()
		search := st.search
		terminalMu.Unlock()
		return search
	}
	initSearch := ui.Untrack(readSearch)
	textSig := ui.NewSignal(initSearch.text)
	lastText := initSearch.text
	ui.Watch(func() string {
		return readSearch().text
	}, func(t, _ string) {
		if t != lastText {
			lastText = t
			if textSig.Peek() != t {
				textSig.Set(t)
			}
		}
	})
	watchChange(textSig.Get, func(t, _ string) {
		if t == lastText {
			return
		}
		lastText = t
		terminalMu.Lock()
		st.search = st.search.withText(t)
		current := st.search.text
		terminalMu.Unlock()
		if tab := getActTab(); tab != nil && tab.term != nil {
			runTerminalSearch(tab.term, current)
		}
		invalidateTerminalState(s, st)
	})

	ui.Row().Key("terminal-search-bar").
		Style(style.Width(style.Fill), style.Height(ControlLG), style.Padding(0, Space4), style.Gap(Space3), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Icon(IconSearch()).
				Style(style.Width(terminalActionIconSize), style.Height(terminalActionIconSize), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))

			in := ui.TextInput(textSig)
			in.Placeholder(locale.T("sideTermSearchLabel")).
				OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEscape {
						closeTerminalSearch(s, st)
						return true
					}
					if k.Key != ui.KeyEnter {
						return false
					}
					// Shift+Enter 与「上一个」一致，直接回车即「下一个」。
					if tab := getActTab(); tab != nil && tab.term != nil {
						terminalSearchStep(tab.term, k.Mods&ui.Shift != 0)
					}
					invalidateTerminalState(s, st)
					return true
				}).
				AutoFocus()
			in.Key("terminal-search-input").
				Label(locale.T("sideTermSearchLabel")).
				Style(
					style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Text),
					style.Background(style.Transparent), style.BorderColor(style.Transparent),
					style.Padding(0), style.Grow(1), style.MaxWidth(220), style.MinWidth(0),
				)

			ui.Show(func() bool { return readSearch().matchLabel() != "" }, func() {
				ui.Text(func() string { return readSearch().matchLabel() }).
					Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.MaxWidth(72), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
			})

			Button(ButtonOpts{
				Key:   "terminal-search-prev",
				Text:  locale.T("sideTermPrevShort"),
				Label: locale.T("sidePreviewFindPrev"),
				OnClick: func() {
					if tab := getActTab(); tab != nil && tab.term != nil {
						terminalSearchStep(tab.term, true)
					}
					invalidateTerminalState(s, st)
				},
				Variant: ButtonSecondary,
			}).Style(style.NoShrink(true))
			Button(ButtonOpts{
				Key:   "terminal-search-next",
				Text:  locale.T("sideTermNextShort"),
				Label: locale.T("sidePreviewFindNext"),
				OnClick: func() {
					if tab := getActTab(); tab != nil && tab.term != nil {
						terminalSearchStep(tab.term, false)
					}
					invalidateTerminalState(s, st)
				},
				Variant: ButtonSecondary,
			}).Style(style.NoShrink(true))

			// 不提供「区分大小写」开关：mygo 终端搜索固定忽略 ASCII 大小写，上游支持后再加。

			ui.Spacer()

			IconButton(IconButtonProps{
				Key:   "terminal-search-close",
				Icon:  IconX(),
				Label: locale.T("sideTermCloseSearch"),
				OnClick: func() {
					closeTerminalSearch(s, st)
				},
				Variant: ButtonGhost,
			}).Style(style.NoShrink(true))
		})
}

// renderTerminalDockResizer 渲染 dock 上边缘的拖拽条：它位于 dock 列最顶部、横跨整宽。
// 指针移动只算增量，向上拖 dy 为负而 dock 应变高，所以 height -= dy；
// 写入后立即钳制并触发重绘。拖拽结束时写盘，重启后沿用同一高度。
func renderTerminalDockResizer(s *chatState, st *terminalState, winHeight func() float32) {
	c := ui.Current()
	hovered := ui.NewSignal(false)
	held := ui.NewSignal(false)
	armed := ui.NewSignal(false)
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(stop)
	ui.Watch(hovered.Get, func(in, _ bool) {
		stop()
		armed.Set(false)
		if in {
			cancel = c.After(motionHoverDelay, func() {
				cancel = nil
				armed.Set(true)
			})
		}
	})
	ink := motionAnimateTo(func() float32 {
		var elapsed time.Duration
		if armed.Get() {
			elapsed = motionHoverDelay
		}
		return sidePaneHandleInkTarget(hovered.Get(), held.Get(), elapsed)
	}, motionFast, motionEaseStandard)

	var lastY float32
	moved := false
	resizer := ui.Box().Key("terminal-dock-resizer").
		Style(style.Width(style.Fill), style.Height(terminalDockResizerHeight), style.NoShrink(true), style.Cursor(style.CursorResizeNS)).
		Label(locale.T("sideTermDragHeight")).
		OnHover(hovered.Set).
		OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button != 0 {
					return
				}
				lastY = ev.Window.Y
				moved = false
				held.Set(true)
			case ui.PointerMove:
				if !held.Peek() {
					return
				}
				dy := ev.Window.Y - lastY
				lastY = ev.Window.Y
				if dy != 0 {
					moved = true
					winH := winHeight()
					terminalMu.Lock()
					next := clampTerminalDockHeight(st.height-dy, winH)
					changed := next != st.height
					st.height = next
					terminalMu.Unlock()
					if changed {
						invalidateTerminalState(s, st)
					}
				}
			case ui.PointerRelease, ui.PointerCancel:
				if !held.Peek() {
					return
				}
				held.Set(false)
				if moved {
					moved = false
					persistUIState(s)
				}
			}
		}).
		Draw(func(p *ui.Painter, r ui.Rect) {
			if a := ink.Peek(); a > 0 {
				p.Fill(ui.Rect{X: r.X, Y: r.Y + (r.H-1)/2, W: r.W, H: 1}, ThemeAccent().Alpha(a), 0)
			}
		})
	ui.Effect(func() {
		_ = ink.Get()
		_ = ThemeAccent()
		resizer.Repaint()
	})
}

// terminalDockOccupiedHeight 是终端 dock 当前在窗口底部实际占用的高度，供浮窗等窗口级布局避让。
// 拖拽条和顶栏都是 dock 的子元素，dock 的 Height 按 border-box 计算（边框含在内），
// 因此占用高度就是高度本身，不用额外加上边框或拖拽条。只读：钳制后的写回仍由 renderTerminalDock 负责。
func terminalDockOccupiedHeight(s *chatState, winHeight float32) float32 {
	if s == nil {
		return 0
	}
	// 直接读状态表而不调用 getTerminalState：布局计算不该顺手创建一个终端状态。
	terminalMu.Lock()
	st, ok := terminalStates[s]
	if !ok {
		terminalMu.Unlock()
		return 0
	}
	visible, height := st.visible, st.height
	terminalMu.Unlock()
	if !visible {
		return 0
	}
	return clampTerminalDockHeight(height, winHeight)
}

// renderTerminalDock 未显示时什么都不渲染。显示时渲染一个高度为 height 的面板，背景取 ThemeWindowBg、上边框取 ThemeBorder。
func renderTerminalDock(s *chatState) {
	if s == nil {
		return
	}
	st := getTerminalState(s)
	if st == nil {
		return
	}

	viewSig := headerUint64Signal(&terminalMu, &st.viewPub)
	c := ui.Current()
	if s.uiContext() == nil {
		s.bindUIContext(c)
	}
	winSize := c.Size()
	type terminalDirs struct{ threadID, workDir, mainDir string }
	dirs := ui.NewMemo(func() terminalDirs {
		s.selectionSignal().Get()
		s.catalogSignal().Get()
		getChatHeaderState(s).gitSignal().Get()
		threadID, workDir, mainDir := getSelectedThreadDirs(s)
		return terminalDirs{threadID, workDir, mainDir}
	})
	ui.Show(func() bool {
		viewSig.Get()
		terminalMu.Lock()
		defer terminalMu.Unlock()
		return st.visible
	}, func() {
		ui.Watch(func() terminalDirs {
			viewSig.Get()
			dir := dirs.Get()
			terminalMu.Lock()
			defer terminalMu.Unlock()
			id := dir.threadID
			if st.closed || len(st.tabs[id]) != 0 || st.errors[id] != "" || st.restoring[id] || st.restored[id] {
				return terminalDirs{}
			}
			return dir
		}, func(dir, _ terminalDirs) {
			if dir.workDir == "" || dir.threadID == "" {
				return
			}
			terminalMu.Lock()
			st.restoring[dir.threadID] = true
			terminalMu.Unlock()
			c.Post(func() { publishTerminalState(s, st) })
			startTerminalRestoreAsync(s, st, dir.threadID, dir.workDir)
		})
		ui.Effect(func() {
			viewSig.Get()
			syncTerminalFontSize(st, dirs.Get().threadID, terminalFontSize())
		})

		type terminalDockSnap struct {
			threadID  string
			workDir   string
			mainDir   string
			tabs      []terminalTab
			actTab    *terminalTab
			errText   string
			restoring bool
			search    terminalSearchState
		}
		readSnap := func() terminalDockSnap {
			viewSig.Get()
			dir := dirs.Get()
			threadID := dir.threadID
			terminalMu.Lock()
			tabs := make([]terminalTab, len(st.tabs[threadID]))
			var actTab *terminalTab
			for i, tab := range st.tabs[threadID] {
				tabs[i] = *tab
				if tab.id == st.active[threadID] {
					actTab = &tabs[i]
				}
			}
			errText := st.errors[threadID]
			restoring := st.restoring[threadID]
			search := st.search
			terminalMu.Unlock()
			return terminalDockSnap{
				threadID:  threadID,
				workDir:   dir.workDir,
				mainDir:   dir.mainDir,
				tabs:      tabs,
				actTab:    actTab,
				errText:   errText,
				restoring: restoring,
				search:    search,
			}
		}

		dockHeight := func() float32 {
			viewSig.Get()
			winHeight := winSize.Get().Height
			terminalMu.Lock()
			height := st.height
			if clamped := clampTerminalDockHeight(height, winHeight); clamped != height {
				height = clamped
				st.height = clamped
			}
			terminalMu.Unlock()
			return height
		}

		ui.Column().Key("terminal-dock").
			Style(
				style.Width(style.Fill), style.Height(dockHeight),
				style.Background(style.Palette.Background), style.BorderColor(style.Palette.Border), style.BorderWidth(1, 0, 0, 0), motionCollapse(),
			).
			Children(func() {
				renderTerminalDockResizer(s, st, func() float32 { return winSize.Get().Height })

				// 标签栏只订阅标签、目录和标题，搜索与拖拽时保留按钮锚点。
				type terminalHeader struct {
					dir    terminalDirs
					tabs   []terminalTab
					titles []string
					active int
				}
				header := ui.NewMemoFunc(func() terminalHeader {
					snap := readSnap()
					value := terminalHeader{dir: terminalDirs{snap.threadID, snap.workDir, snap.mainDir}, tabs: snap.tabs, titles: make([]string, len(snap.tabs))}
					if snap.actTab != nil {
						value.active = snap.actTab.id
					}
					for i, tab := range snap.tabs {
						if tab.term != nil {
							value.titles[i] = tab.term.Title()
						}
					}
					return value
				}, func(a, b terminalHeader) bool {
					return a.dir == b.dir && a.active == b.active && slices.Equal(a.tabs, b.tabs) && slices.Equal(a.titles, b.titles)
				})

				// 顶栏
				ui.Row().Key("terminal-dock-header").
					Style(style.Width(style.Fill), style.Height(terminalHeaderHeight), style.Padding(0, Space4), style.BorderColor(style.Palette.Border), style.Align(style.Center), style.Gap(Space3), style.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						ui.Icon(IconTerminal()).
							Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted))

						// 标签栏水平滚动容器
						ui.Row().Key("terminal-tabs-scroll").
							Style(style.Grow(1), style.MinWidth(0), style.Overflow(style.ScrollX)).
							Children(func() {
								ui.Dynamic(func() {
									snap := header.Get()
									ui.Row().Key("terminal-tabs").
										Style(style.Gap(Space1), style.Align(style.Center)).
										Children(func() {
											for i, tab := range snap.tabs {
												idx := i
												tb := tab
												isActive := tb.id == snap.active

												tabTitle := snap.titles[i]
												if tabTitle == "" {
													if tb.dir != "" {
														tabTitle = filepath.Base(tb.dir)
													} else {
														tabTitle = locale.T("sideTermTitle")
													}
												}
												if tb.main {
													tabTitle += locale.T("sideTermMainDirSuffix")
												}
												label := fmt.Sprintf("%d %s", idx+1, tabTitle)

												textColor := ThemePrimaryText()
												if tb.err != "" || tb.term == nil {
													textColor = ThemeSecondaryText()
												}

												TabButton(TabButtonProps{
													Key: fmt.Sprintf("terminal-tab-%d", tb.id), Label: label, Tooltip: tb.dir, Active: func() bool { return isActive },
												}, func() {
													ui.Row().Key(fmt.Sprintf("terminal-tab-inner-%d", tb.id)).
														Style(style.Gap(Space1), style.Align(style.Center)).
														Children(func() {
															ui.Text(label).
																Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(textColor))

															IconButton(IconButtonProps{
																Key:     fmt.Sprintf("terminal-tab-close-%d", tb.id),
																Icon:    IconX(),
																Label:   locale.T("sideTermCloseTab"),
																Variant: ButtonGhost,
																OnClick: func() {
																	closeTerminalTab(s, st, snap.dir.threadID, tb.id)
																},
															})
														})
												}).OnClick(func() {
													switchTerminalTab(s, st, snap.dir.threadID, tb.id)
												})
											}

											// 新建按钮（+）
											isWorktree := snap.dir.workDir != "" && snap.dir.mainDir != "" && snap.dir.workDir != snap.dir.mainDir
											if isWorktree {
												newTabOpenSig := ui.NewSignal(false)
												ui.Watch(func() bool {
													viewSig.Get()
													terminalMu.Lock()
													open := st.newTabOpen
													terminalMu.Unlock()
													return open
												}, func(on, _ bool) {
													if newTabOpenSig.Peek() != on {
														newTabOpenSig.Set(on)
													}
												})
												ui.Watch(newTabOpenSig.Get, func(on, prev bool) {
													if on != prev {
														terminalMu.Lock()
														st.newTabOpen = on
														terminalMu.Unlock()
													}
												})

												trigger := ui.ButtonBase().Key("terminal-tab-new").
													Label(locale.T("sideTermNew")).
													Tooltip(locale.T("sideTermNew")).
													Style(
														style.Radius(RowCornerRadius),
														style.Padding(Space1, Space1),
														style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
														composerPressStyle(true),
													).
													OnClick(func() {
														terminalMu.Lock()
														st.newTabOpen = !st.newTabOpen
														open := st.newTabOpen
														terminalMu.Unlock()
														newTabOpenSig.Set(open)
														s.invalidate()
													})
												trigger.Children(func() {
													ui.Icon(IconPlus()).
														Style(style.Width(terminalActionIconSize), style.Height(terminalActionIconSize), style.TextColor(style.Palette.TextMuted))
												})

												appPopover(trigger, newTabOpenSig, func() {
													terminalMu.Lock()
													st.newTabOpen = false
													terminalMu.Unlock()
												}, func() {
													popoverCard(ui.Column().Key("terminal-tab-new-menu")).
														Style(style.Gap(Space0), style.Padding(Space1), style.MinWidth(140)).
														FocusGroup(ui.Vertical).
														Children(func() {
															menuRow(menuRowProps{
																Key:   "terminal-tab-new-worktree",
																Label: locale.T("sideTermWorktreeDir"),
																Title: locale.T("sideTermWorktreeDir"),
																OnClick: func() {
																	terminalMu.Lock()
																	st.newTabOpen = false
																	terminalMu.Unlock()
																	newTabOpenSig.Set(false)
																	_, _ = createTerminalTab(s, st, snap.dir.workDir, false)
																	s.invalidate()
																},
															})
															menuRow(menuRowProps{
																Key:   "terminal-tab-new-main",
																Label: locale.T("sideTermMainProjectDir"),
																Title: locale.T("sideTermMainProjectDir"),
																OnClick: func() {
																	terminalMu.Lock()
																	st.newTabOpen = false
																	terminalMu.Unlock()
																	newTabOpenSig.Set(false)
																	_, _ = createTerminalTab(s, st, snap.dir.mainDir, true)
																	s.invalidate()
																},
															})
														})
												})
											} else {
												newBtn := ui.ButtonBase().Key("terminal-tab-new").
													Label(locale.T("sideTermNew")).
													Tooltip(locale.T("sideTermNew")).
													Style(
														style.Radius(RowCornerRadius),
														style.Padding(Space1, Space1),
														style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
													).
													OnClick(func() {
														targetDir := snap.dir.workDir
														if targetDir == "" {
															targetDir = snap.dir.mainDir
														}
														_, _ = createTerminalTab(s, st, targetDir, false)
														s.invalidate()
													})
												newBtn.Children(func() {
													ui.Icon(IconPlus()).
														Style(style.Width(terminalActionIconSize), style.Height(terminalActionIconSize), style.TextColor(style.Palette.TextMuted))
												})
											}
										})
								})
							})

						ui.Spacer()

						// 收起按钮
						IconButton(IconButtonProps{
							Key:   "terminal-dock-close",
							Icon:  IconX(),
							Label: locale.T("sideTermCollapse"),
							OnClick: func() {
								toggleTerminal(s)
							},
							Variant: ButtonGhost,
						})
					})

				// 搜索条：绑定在打开时的标签上；切到别的标签或该终端已退出时收起。
				searchOpenMemo := ui.NewMemo(func() bool {
					snap := readSnap()
					if !snap.search.open {
						return false
					}
					return snap.actTab != nil && snap.actTab.id == snap.search.tabID && snap.actTab.term != nil
				})
				ui.Watch(func() bool { return readSnap().search.open && !searchOpenMemo.Get() }, func(closeSearch, _ bool) {
					if closeSearch {
						closeTerminalSearch(s, st)
					}
				})
				ui.Show(searchOpenMemo.Get, func() {
					renderTerminalSearchBar(s, st, func() *terminalTab {
						return readSnap().actTab
					})
				})

				ui.Show(func() bool {
					snap := readSnap()
					return snap.errText != "" && snap.actTab != nil
				}, func() {
					ui.Text(func() string {
						return locale.T("sideTermNewFailedPrefix", "err", readSnap().errText)
					}).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger), style.Padding(Space1, Space4))
				})

				// 主体只随当前终端实例或占位状态切换。
				type terminalBody struct {
					threadID  string
					tabID     int
					term      *terminal.Terminal
					errText   string
					tabErr    string
					restoring bool
				}
				body := ui.NewMemo(func() terminalBody {
					snap := readSnap()
					if tab := snap.actTab; tab != nil {
						return terminalBody{threadID: snap.threadID, tabID: tab.id, term: tab.term, tabErr: tab.err, restoring: tab.term == nil && tab.err == "" && snap.restoring}
					}
					return terminalBody{threadID: snap.threadID, errText: snap.errText, restoring: snap.restoring && snap.errText == ""}
				})
				ui.For(func() []terminalBody { return []terminalBody{body.Get()} }, func(terminalBody) int { return 0 }, func(snap terminalBody) {
					switch {
					case snap.threadID == "":
						ui.Column().Key("terminal-dock-empty").
							Style(style.Grow(1), style.Width(style.Fill), style.Justify(style.Center), style.Align(style.Center)).
							Children(func() {
								EmptyState(EmptyStateProps{Icon: IconTerminal(), Title: locale.T("sideTermErrNoChat"), Compact: true})
							})
					case snap.errText != "":
						ui.Column().Key("terminal-dock-error").
							Style(style.Grow(1), style.Width(style.Fill), style.Justify(style.Center), style.Align(style.Center)).
							Children(func() {
								ui.Text(snap.errText).
									Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Danger))
								Button(ButtonOpts{
									Key:   "terminal-retry",
									Text:  locale.T("commonRetry"),
									Label: locale.T("sideTermRecreate"),
									OnClick: func() {
										terminalMu.Lock()
										delete(st.errors, snap.threadID)
										terminalMu.Unlock()
										invalidateTerminalState(s, st)
									},
									Variant: ButtonSecondary,
								})
							})
					case snap.tabErr != "":
						ui.Column().Key("terminal-dock-tab-error").
							Style(style.Grow(1), style.Width(style.Fill), style.Justify(style.Center), style.Align(style.Center), style.Gap(Space3)).
							Children(func() {
								ui.Text(snap.tabErr).
									Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Danger))
								ui.Row().Key("terminal-dock-tab-actions").
									Style(style.Gap(Space3)).
									Children(func() {
										Button(ButtonOpts{
											Key:   "terminal-tab-restart",
											Text:  locale.T("sideTermRestart"),
											Label: locale.T("sideTermRestartLabel"),
											OnClick: func() {
												restartTerminalTab(s, st, snap.threadID, snap.tabID)
											},
											Variant: ButtonSecondary,
										})
										Button(ButtonOpts{
											Key:   "terminal-tab-close-exited",
											Text:  locale.T("commonClose"),
											Label: locale.T("sideTermCloseTab"),
											OnClick: func() {
												closeTerminalTab(s, st, snap.threadID, snap.tabID)
											},
											Variant: ButtonSecondary,
										})
									})
							})
					case snap.term != nil:
						termView := terminal.View(snap.term).
							Key(fmt.Sprintf("terminal-view-%d", snap.tabID)).
							Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0))
						if terminalViewMounted != nil {
							terminalViewMounted(termView)
						}
						ui.Watch(func() bool { return termView.Focused() || termView.FocusWithin() }, func(focused, _ bool) {
							terminalMu.Lock()
							focusedChanged := st.focused != focused
							if focusedChanged {
								st.focused = focused
							}
							terminalMu.Unlock()
							if focusedChanged {
								s.invalidate()
							}
						})
					case snap.restoring:
						ui.Column().Key("terminal-dock-restoring").
							Style(style.Grow(1), style.Width(style.Fill))
					default:
						ui.Column().Key("terminal-dock-empty-dir").
							Style(style.Grow(1), style.Width(style.Fill), style.Justify(style.Center), style.Align(style.Center)).
							Children(func() {
								ui.Text(locale.T("sideTermNoWorkspaceDir")).
									Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted))
							})
					}
				})
			})
	})
}

// runScriptInTerminal 确保当前工作目录的终端存在并可见，然后发送脚本命令行。
func (s *chatState) runScriptInTerminal(sc Script) {
	if s == nil {
		return
	}
	// 项目级脚本直接用用户填写的命令；package.json 脚本用包管理器 runner 执行脚本名。
	isProject := sc.Kind == "project"
	if !isProject && sc.Runner != "npm" && sc.Runner != "pnpm" && sc.Runner != "yarn" && sc.Runner != "bun" {
		s.setToast(locale.T("sideTermUnsupportedRunner"))
		return
	}
	st := getTerminalState(s)
	terminalMu.Lock()
	st.visible = true
	terminalMu.Unlock()
	publishHeaderTerminalVisible(s)
	publishTerminalState(s, st)

	threadID, workDir := getSelectedThreadWorkDir(s)
	if workDir == "" {
		s.setToast(locale.T("sideTermNoAvailableWorkDir"))
		s.invalidate()
		return
	}

	term, err := getOrCreateTerminal(s, st, workDir)
	if err != nil || term == nil {
		message := locale.T("sideTermOpenFailed")
		if err != nil {
			message = locale.T("sideTermOpenFailedErr", "err", err.Error())
		}
		s.setToast(message)
		s.invalidate()
		return
	}
	terminalMu.Lock()
	if tab := activeTerminalTab(st, threadID); tab != nil && tab.term == term {
		workDir = tab.dir
	}
	terminalMu.Unlock()

	var command string
	if isProject {
		// 命令原样写入终端，不当作脚本名转义。
		scriptCommand := withTerminalScriptEnv(sc.Command, sc.Env)
		command = "cd -- " + quoteTerminalArg(workDir) + " && " + scriptCommand
		if runtime.GOOS == "windows" {
			command = "Set-Location -LiteralPath " + quoteTerminalArg(workDir) + "; if ($?) { " + scriptCommand + " }"
		}
	} else {
		command = sc.Runner + " run " + quoteTerminalArg(sc.Name)
		// 用户可能已在交互 shell 中切换目录，脚本仍须回到活动标签选择的目录。
		command = "cd -- " + quoteTerminalArg(workDir) + " && " + command
		if runtime.GOOS == "windows" {
			command = "Set-Location -LiteralPath " + quoteTerminalArg(workDir) + "; if ($?) { " + sc.Runner + " run " + quoteTerminalArg(sc.Name) + " }"
		}
	}
	sendTerminal(term, []byte(command+"\r"))
	s.invalidate()
}

// withTerminalScriptEnv 让环境变量只对本次脚本生效，不留在交互终端里。
func withTerminalScriptEnv(command, envText string) string {
	env, _ := procattr.ParseEnv(envText) // 保存时已校验
	if len(env) == 0 {
		return command
	}
	if runtime.GOOS == "windows" {
		// PowerShell 的 $env: 作用于整个进程，运行后须还原。
		var save, set, restore strings.Builder
		for i, kv := range env {
			name, value, _ := strings.Cut(kv, "=")
			fmt.Fprintf(&save, "$mcodeEnv%d = $env:%s; ", i, name)
			fmt.Fprintf(&set, "$env:%s = %s; ", name, quoteTerminalArg(value))
			fmt.Fprintf(&restore, "$env:%s = $mcodeEnv%d; ", name, i)
		}
		return save.String() + "try { " + set.String() + command + " } finally { " + restore.String() + "}"
	}
	// 用 env 启动 /bin/sh：zsh、bash、fish 都支持，复合命令也整体生效，与后台运行使用同一 shell。
	var b strings.Builder
	b.WriteString("env ")
	for _, kv := range env {
		b.WriteString(quoteTerminalArg(kv) + " ")
	}
	return b.String() + "/bin/sh -c " + quoteTerminalArg(command)
}

func quoteTerminalArg(arg string) string {
	if runtime.GOOS == "windows" {
		return "'" + strings.ReplaceAll(arg, "'", "''") + "'"
	}
	return "'" + strings.ReplaceAll(arg, "'", "'\\''") + "'"
}

// closeThreadTerminals 关闭指定会话下的全部终端标签与底层进程，并从 terminalStates 移除该会话记录。
// removeSnapshot 为 false（如归档）时先落盘保留快照再关闭；为 true（如删除）时关闭后删除磁盘快照。
func closeThreadTerminals(s *chatState, threadID string, removeSnapshot bool) {
	if s == nil || threadID == "" {
		return
	}
	if !removeSnapshot {
		terminalMu.Lock()
		hasTabs := false
		if st, ok := terminalStates[s]; ok && len(st.tabs[threadID]) > 0 {
			hasTabs = true
		}
		terminalMu.Unlock()
		if hasTabs {
			persistTerminalState(s, threadID)
		}
	}

	terminalMu.Lock()
	var terms []*terminal.Terminal
	st := terminalStates[s]
	if st != nil {
		for _, tab := range st.tabs[threadID] {
			if tab == nil {
				continue
			}
			if st.search.open && st.search.tabID == tab.id {
				st.search = st.search.closed()
			}
			if tab.term != nil {
				terms = append(terms, tab.term)
				tab.term = nil
			}
		}
		delete(st.tabs, threadID)
		delete(st.active, threadID)
		delete(st.errors, threadID)
		delete(st.restoring, threadID)
		delete(st.restored, threadID)
	}
	terminalMu.Unlock()
	if st != nil {
		publishTerminalState(s, st)
	}

	for _, term := range terms {
		_ = closeTerminal(term)
	}
	if removeSnapshot {
		terminalPersistMu.Lock()
		_ = removeTerminalSnapshot(threadID)
		terminalPersistMu.Unlock()
	}
}

// closeTerminals Close 掉该 chatState 的全部终端，并从 map 里删掉这条记录。
func closeTerminals(s *chatState) {
	if s == nil {
		return
	}
	// 关闭前把各会话的标签与回滚输出落盘，下次启动才能恢复。
	persistAllTerminalSnapshots(s)
	terminalMu.Lock()
	st, ok := terminalStates[s]
	var terms []*terminal.Terminal
	if ok {
		st.closed = true
		delete(terminalStates, s)
		for _, tabList := range st.tabs {
			for _, tab := range tabList {
				if tab.term != nil {
					terms = append(terms, tab.term)
					tab.term = nil
				}
			}
		}
	}
	terminalMu.Unlock()
	for _, term := range terms {
		_ = closeTerminal(term)
	}
}
