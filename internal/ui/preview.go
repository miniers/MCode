package mcodeui

import (
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/config"
	"mcode/internal/locale"
)

const (
	PreviewPanelDefaultWidth float32 = 480
	PreviewPanelMinWidth     float32 = 280
	PreviewPanelMaxWidth     float32 = 800

	// PreviewTabletWidth / PreviewMobileWidth 是平板与手机视口的宽度。
	PreviewTabletWidth       float32 = 820
	PreviewMobileWidth       float32 = 390
	previewAddressStatusSize float32 = 12
)

// previewConsolePollInterval 是 drain 页面控制台与拾取队列的最小间隔。
var previewConsolePollInterval = 700 * time.Millisecond

// previewViewportMode 是 Web 预览的视口模式。
type previewViewportMode string

// 预览面板的固定尺寸：顶栏高度、导航胶囊高度与控制台抽屉高度。
const (
	previewToolbarHeight       float32 = 38
	previewNavCapsuleHeight    float32 = ControlSM + Space0
	previewConsoleDrawerHeight float32 = 160
)

const (
	previewViewportDesktop previewViewportMode = "desktop"
	previewViewportTablet  previewViewportMode = "tablet"
	previewViewportMobile  previewViewportMode = "mobile"
)

// previewConsoleError 描述页面里捕获到的一条控制台或未处理异常记录。
type previewConsoleError struct {
	Sequence uint64 `json:"sequence"`
	Time     string `json:"time"`
	Kind     string `json:"kind"`
	Message  string `json:"message"`
	Source   string `json:"source"`
	Line     int    `json:"line"`
	Column   int    `json:"column"`
}

// previewViewportModes 返回视口分段选择器的顺序。
func previewViewportModes() []previewViewportMode {
	return []previewViewportMode{previewViewportDesktop, previewViewportTablet, previewViewportMobile}
}

// previewViewportWidth 返回视口模式的宽度约束；桌面模式返回 0，表示铺满面板。
func previewViewportWidth(mode previewViewportMode) float32 {
	switch mode {
	case previewViewportTablet:
		return PreviewTabletWidth
	case previewViewportMobile:
		return PreviewMobileWidth
	default:
		return 0
	}
}

// previewViewportLabel 返回视口模式的中文名称。
func previewViewportLabel(mode previewViewportMode) string {
	switch mode {
	case previewViewportTablet:
		return locale.T("sidePreviewViewportTablet")
	case previewViewportMobile:
		return locale.T("sidePreviewViewportMobile")
	default:
		return locale.T("sidePreviewViewportDesktop")
	}
}

// previewConsoleEntryLine 把一条控制台错误格式化为单行文本。
func previewConsoleEntryLine(entry previewConsoleError) string {
	kind := entry.Kind
	if kind == "" {
		kind = "error"
	}
	location := ""
	if entry.Source != "" {
		location = fmt.Sprintf(" (%s:%d)", entry.Source, entry.Line)
	}
	return kind + ": " + entry.Message + location
}

// previewConsoleErrorsEqual 比较两次轮询到的错误列表是否一致。
func previewConsoleErrorsEqual(a, b []previewConsoleError) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

var (
	previewMu                  sync.Mutex
	previewStates              = make(map[*chatState]*previewState)
	previewNextPageID          uint64
	previewLocalPathBees       = make(map[string]string) // guarded by previewMu
	previewLocalPathBeesLoaded bool                      // guarded by previewMu
)

func ensurePreviewLocalPathBeesLoaded() {
	previewMu.Lock()
	loaded := previewLocalPathBeesLoaded
	previewMu.Unlock()
	if loaded {
		return
	}
	records := loadPreviewDesignBees()
	previewMu.Lock()
	mergePreviewDesignBeesLocked(records)
	previewMu.Unlock()
}

func ensurePreviewLocalPathBeesLoadedLocked() {
	if previewLocalPathBeesLoaded {
		return
	}
	records := loadPreviewDesignBees()
	mergePreviewDesignBeesLocked(records)
}

func mergePreviewDesignBeesLocked(records map[string]string) {
	previewLocalPathBeesLoaded = true
	if previewLocalPathBees == nil {
		previewLocalPathBees = make(map[string]string, len(records))
	}
	for localPath, beeID := range records {
		localPath = strings.TrimSpace(localPath)
		beeID = strings.TrimSpace(beeID)
		if localPath == "" || beeID == "" {
			continue
		}
		if _, exists := previewLocalPathBees[localPath]; !exists {
			previewLocalPathBees[localPath] = beeID
		}
	}
}

func mergePreviewDesignBeesMemory(records map[string]string) {
	previewMu.Lock()
	mergePreviewDesignBeesLocked(records)
	previewMu.Unlock()
}

func recordPreviewLocalPathBeeLocked(localPath, previewThreadID, ownerThreadID string) (map[string]string, bool) {
	ensurePreviewLocalPathBeesLoadedLocked()
	localPath = strings.TrimSpace(localPath)
	previewThreadID = strings.TrimSpace(previewThreadID)
	ownerThreadID = strings.TrimSpace(ownerThreadID)
	if localPath == "" || previewThreadID == "" || ownerThreadID == "" || previewThreadID == ownerThreadID {
		return nil, false
	}
	if previewLocalPathBees[localPath] == previewThreadID {
		return nil, false
	}
	if previewLocalPathBees == nil {
		previewLocalPathBees = make(map[string]string)
	}
	previewLocalPathBees[localPath] = previewThreadID
	return copyStringMap(previewLocalPathBees), true
}

func recordPreviewLocalPathBee(localPath, previewThreadID, ownerThreadID string) {
	ensurePreviewLocalPathBeesLoaded()
	previewMu.Lock()
	snapshot, changed := recordPreviewLocalPathBeeLocked(localPath, previewThreadID, ownerThreadID)
	previewMu.Unlock()
	if changed {
		savePreviewDesignBees(snapshot)
	}
}

// newPreviewWebView 是创建原生 WebView 的唯一入口；测试替换它来检查创建选项。
var newPreviewWebView = func(win *mygo.Window, opts mygo.WebViewOptions) (*mygo.WebView, error) {
	return win.NewWebView(opts)
}

// previewWorkbenchSettings 返回当前会话使用的工作台设置；设置尚未初始化时返回零值。
func previewWorkbenchSettings(s *chatState) config.WorkbenchConfig {
	if st := getChatSettings(s); st != nil {
		st.mu.Lock()
		wb := st.cfg.Workbench
		st.mu.Unlock()
		return wb
	}
	return config.WorkbenchConfig{}
}

// previewConsoleCaptureEnabled 返回预览面板是否启用控制台采集。
func previewConsoleCaptureEnabled(s *chatState) bool {
	return previewWorkbenchSettings(s).BrowserConsoleCaptureEnabled()
}

// getPreviewState 保留活动页面访问入口，容器状态由 Inspector 会话槽持有。
func getPreviewState(s *chatState) *browserTab {
	if s == nil {
		return nil
	}
	slot := inspectorSession(s)
	if slot == nil {
		return nil
	}
	s.mu.Lock()
	threadID := s.selectedThreadID
	s.mu.Unlock()
	previewMu.Lock()
	defer previewMu.Unlock()
	st := slot.Browser
	if st.threadID == "" {
		st.threadID = threadID
	}
	previewStates[s] = st
	return browserActiveTabLocked(st)
}

// setPreviewViewport 切换视口模式并请求重绘。
func setPreviewViewport(s *chatState, st *browserTab, mode previewViewportMode) {
	if st == nil {
		return
	}
	previewMu.Lock()
	st.viewport = mode
	previewMu.Unlock()
	if s != nil {
		s.previewInvalidate()
	}
}

// previewMaybePollConsoleErrors 按最小间隔读取预装收集器的增量记录。
// force 为真时忽略间隔（用于页面加载完成后的首次读取）。
func previewMaybePollConsoleErrors(s *chatState, st *browserTab, force bool) {
	if st == nil || !previewConsoleCaptureEnabled(s) {
		return
	}
	previewMu.Lock()
	if !st.visible || st.loading || st.consolePolling || st.page == nil {
		previewMu.Unlock()
		return
	}
	if !force && time.Since(st.consoleLastPoll) < previewConsolePollInterval {
		previewMu.Unlock()
		return
	}
	st.consoleLastPoll = time.Now()
	st.consolePolling = true
	page, token := st.page, previewPageTokenLocked(st)
	previewMu.Unlock()

	go previewPollConsoleErrors(s, token, page)
}

// clearPreviewConsoleErrors 清空页面与本地收集的控制台错误。
func clearPreviewConsoleErrors(s *chatState, st *browserTab) {
	if st == nil || !previewConsoleCaptureEnabled(s) {
		return
	}
	previewMu.Lock()
	page := st.page
	st.consoleRevision++
	st.consoleClearPending = true
	token := previewPageTokenLocked(st)
	st.consolePolling = false
	// 清空脚本完成前暂停新轮询，避免再读到页面侧尚未清掉的数据。
	if page != nil {
		st.consolePolling = true
	}
	st.consoleErrors = nil
	st.consoleSelected = nil
	st.consoleResetSeq++
	previewMu.Unlock()

	if page != nil {
		go previewPollConsoleErrors(s, token, page)
	}
	if s != nil {
		s.previewInvalidate()
	}
}

// normalizePreviewURL 规范化用户输入或传入的 URL 地址：
// 去除首尾空白；若没有 scheme，localhost、127.0.0.1、以数字和端口开头的地址补 http://，其他补 https://。
func normalizePreviewURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		if strings.HasPrefix(raw, ":") {
			raw = "localhost" + raw
		}
		host := strings.SplitN(raw, "/", 2)[0]
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		scheme := "https://"
		if strings.EqualFold(host, "localhost") || net.ParseIP(strings.Trim(host, "[]")) != nil {
			scheme = "http://"
		}
		raw = scheme + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return u.String()
}

// ParseQuickPorts 从配置字符串中解析快捷端口列表，按逗号、空格或换行分隔，去重并过滤非空项。
// 若无有效端口，返回默认端口列表 ["3000", "5173", "8080", "4321"]。
func ParseQuickPorts(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	var result []string
	seen := make(map[string]bool)
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			result = append(result, p)
		}
	}
	if len(result) == 0 {
		return []string{"3000", "5173", "8080", "4321"}
	}
	return result
}

func getBrowserQuickPorts(s *chatState) []string {
	raw := ""
	if s != nil {
		if st := getChatSettings(s); st != nil {
			st.mu.Lock()
			raw = st.cfg.Workbench.BrowserQuickPorts
			st.mu.Unlock()
		}
	}
	return ParseQuickPorts(raw)
}

// ensureWebView 保证网页标签的 WebView 实例已初始化。
// 创建失败后置 webFailed 并停手：本函数在渲染路径里每帧调用，若失败还继续尝试就会以帧率重试。
func ensureWebView(s *chatState, st *browserTab) bool {
	capture := previewConsoleCaptureEnabled(s)
	previewMu.Lock()
	web, pageExists, generation := st.web, st.page != nil, st.generation
	untrustedMismatch := pageExists && st.pageUntrusted != st.untrusted
	captureMismatch := pageExists && st.consoleConfigured && st.pageConsoleCapture != capture
	blocked := st.webFailed || st.webCreating
	previewMu.Unlock()
	if blocked {
		return false
	}
	if pageExists && !untrustedMismatch && !captureMismatch && (web == nil || !web.IsDestroyed()) {
		return false
	}
	previewMu.Lock()
	if st.web != web || st.generation != generation || st.webCreating {
		previewMu.Unlock()
		return false
	}
	if st.page != nil && (st.pageUntrusted != st.untrusted || captureMismatch) {
		// 信任或采集配置变化必须重建，旧回包由 generation 丢弃。
		page, off, oldWeb := st.page, st.pageOff, st.web
		st.page, st.pageOff, st.web = nil, nil, nil
		previewAdvanceGenerationLocked(st)
		previewMu.Unlock()
		if off != nil {
			off()
		}
		if page != nil {
			page.Destroy()
		} else if oldWeb != nil {
			oldWeb.Destroy()
		}
		return ensureWebView(s, st)
	}
	untrusted := st.untrusted
	previewAdvanceGenerationLocked(st)
	previewNextPageID++
	st.pageID = previewNextPageID
	st.consoleDocument = ""
	st.consoleWatermark, st.locationSequence = 0, 0
	st.consoleAvailable, st.consoleClearPending = false, false
	st.consoleSelected = nil
	token := previewPageTokenLocked(st)
	off := st.pageOff
	st.pageOff = nil
	st.web = nil
	st.page = nil
	st.webCreating = true
	previewMu.Unlock()
	if off != nil {
		off()
	}

	var win *mygo.Window
	if s != nil && s.window != nil {
		win = s.window()
	}
	var wv *mygo.WebView
	var page *mygo.Page
	var message string
	if win != nil {
		var err error
		wv, err = newPreviewWebView(win, previewWebViewOptions(untrusted, capture))
		if err != nil {
			message = locale.T("sidePreviewCreateWebViewErr", "err", err.Error())
		} else {
			page = wv.Page()
		}
	} else {
		message = locale.T("sidePreviewNoHostWindow")
	}
	previewMu.Lock()
	if previewStateForTokenLocked(s, token) == nil {
		previewMu.Unlock()
		if wv != nil {
			wv.Destroy()
		}
		return false
	}
	st.webCreating = false
	st.web = wv
	st.pageUntrusted = untrusted
	st.pageConsoleCapture, st.consoleConfigured = capture, true
	if page != nil {
		st.page = &nativePreviewPage{Page: page, web: wv}
	}
	st.err = message
	st.webFailed = message != ""
	previewMu.Unlock()
	if page != nil {
		loadPreviewPage(s, st)
	}
	return page != nil
}

func loadPreviewPage(s *chatState, st *browserTab) {
	previewMu.Lock()
	page, ok := st.page.(previewNavigablePage)
	if !ok {
		previewMu.Unlock()
		return
	}
	// 页面一换，旧的 selector 就指向不了任何元素：退出标注模式并清空已选元素。
	previewAdvanceGenerationLocked(st)
	token := previewPageTokenLocked(st)
	target, addr, html := st.url, st.addr, st.html
	off := st.pageOff
	st.pageOff = nil
	st.err = ""
	st.loading = true
	previewMu.Unlock()
	if off != nil {
		off()
	}
	if events, ok := page.(previewPageEvents); ok {
		previewBindPageCallbacks(s, token, events)
	}
	if target != "" {
		if err := page.LoadURL(target); err != nil {
			previewMu.Lock()
			if current := previewStateForTokenLocked(s, token); current != nil {
				current.err = locale.T("sidePreviewLoadErr", "err", err.Error())
				current.loading = false
			}
			previewMu.Unlock()
		}
	} else if addr == "html-preview" {
		page.LoadHTML(html, "")
	}
}

// openPreviewURL 打开指定 URL 并显示预览面板。
func openPreviewURL(s *chatState, raw string) {
	openPreviewURLForThread(s, "", raw)
}

func openPreviewURLForThread(s *chatState, previewThreadID, raw string) {
	if s == nil {
		return
	}
	target := normalizePreviewURL(raw)
	if target == "" {
		s.setToast(locale.T("sidePreviewInvalidHTTPURL"))
		return
	}
	st := getPreviewState(s)
	if st == nil {
		return
	}

	previewMu.Lock()
	var revokeURL, revokeThreadID string
	if st.localPreview {
		revokeURL, revokeThreadID = releaseLocalPreviewLocked(st)
	}
	browserPromoteTabLocked(st)
	previewAdvanceGenerationLocked(st)
	st.webCreating = false
	st.url = target
	st.addr = target
	st.addressEditing = false
	st.html = ""
	st.untrusted = false
	st.localPreview = false
	st.previewThreadID = previewThreadID
	// 用户重新打开/改地址时重置失败标记，允许再试一次创建 WebView。
	st.webFailed = false
	previewMu.Unlock()

	revokeLocalPreview(s, revokeURL, revokeThreadID)

	inspectorSelect(s, sidePanePreviewID, false)

	if !ensureWebView(s, st) {
		loadPreviewPage(s, st)
	}
	s.previewInvalidate()
}

// openPreviewHTML 载入指定 HTML 字符串并显示预览面板。
func openPreviewHTML(s *chatState, html string) {
	openPreviewHTMLWith(s, html, false)
}

// openPreviewHTMLWith 载入指定 HTML 字符串并按指定信任级别显示预览面板。
func openPreviewHTMLWith(s *chatState, html string, untrusted bool) {
	if s == nil {
		return
	}
	st := getPreviewState(s)
	if st == nil {
		return
	}

	previewMu.Lock()
	var revokeURL, revokeThreadID string
	if st.localPreview {
		revokeURL, revokeThreadID = releaseLocalPreviewLocked(st)
	}
	browserPromoteTabLocked(st)
	previewAdvanceGenerationLocked(st)
	st.webCreating = false
	st.html = html
	st.url = ""
	st.addr = "html-preview"
	st.addressEditing = false
	st.untrusted = untrusted
	st.localPreview = false
	st.previewThreadID = ""
	// 用户重新打开时重置失败标记，允许再试一次创建 WebView。
	st.webFailed = false
	previewMu.Unlock()

	revokeLocalPreview(s, revokeURL, revokeThreadID)

	inspectorSelect(s, sidePanePreviewID, false)

	if !ensureWebView(s, st) {
		loadPreviewPage(s, st)
	}
	s.previewInvalidate()
}

// openPreviewLocalURL 打开后端签发的本地内容 URL。
// 这个页面以 Untrusted 创建：不注册 Go 绑定，也不因监听在 loopback 上获得应用权限。
func openPreviewLocalURL(s *chatState, threadID, raw string) {
	if s == nil {
		return
	}
	target := normalizePreviewURL(raw)
	if target == "" {
		s.setToast(locale.T("sidePreviewInvalidLocalURL"))
		return
	}
	st := getPreviewState(s)
	if st == nil {
		return
	}

	ensurePreviewLocalPathBeesLoaded()
	var (
		beeSnapshot map[string]string
		beeChanged  bool
	)
	previewMu.Lock()
	browserPromoteTabLocked(st)
	previewAdvanceGenerationLocked(st)
	st.webCreating = false
	st.url = target
	st.addr = target
	st.addressEditing = false
	st.html = ""
	st.untrusted = true
	st.localPreview = true
	st.previewThreadID = threadID
	st.localPreviewURL = target
	if st.owner != nil {
		beeSnapshot, beeChanged = recordPreviewLocalPathBeeLocked(st.localPath, threadID, st.owner.threadID)
	}
	// 用户重新打开时重置失败标记，允许再试一次创建 WebView。
	st.webFailed = false
	previewMu.Unlock()
	if beeChanged {
		savePreviewDesignBees(beeSnapshot)
	}

	inspectorSelect(s, sidePanePreviewID, false)

	if !ensureWebView(s, st) {
		loadPreviewPage(s, st)
	}
	s.previewInvalidate()
}

// closePreview 关闭预览面板并销毁 WebView。
func closePreview(s *chatState) {
	if s == nil {
		return
	}
	st := getPreviewState(s)
	if st == nil {
		return
	}

	if inspectorPaneOpen(s, sidePanePreviewID) {
		inspectorClose(s)
	}
	disposePreviewState(s, st.owner)
	s.previewInvalidate()
}

// disposePreviewState 只用于关闭网页、删除会话和关闭窗口。
func disposePreviewState(s *chatState, st *previewState) {
	if st == nil {
		return
	}
	previewMu.Lock()
	tabs := append([]*browserTab(nil), st.tabs...)
	if st.empty != nil {
		tabs = append(tabs, st.empty)
	}
	st.visible = false
	previewMu.Unlock()
	for _, tab := range tabs {
		disposeBrowserTab(s, tab)
	}
	previewMu.Lock()
	st.tabs, st.empty, st.activeTabID = nil, nil, 0
	previewMu.Unlock()
}

// releaseLocalPreviewLocked 在 previewMu 内清理标签的本地预览状态，并返回需要撤销的 URL 与会话 ID。
func releaseLocalPreviewLocked(st *browserTab) (previewURL, threadID string) {
	if st == nil {
		return "", ""
	}
	// 本地标签释放后清掉地址，避免再次加载已撤销的 URL。
	threadID = st.previewThreadID
	previewURL = st.localPreviewURL
	wasLocal := st.localPreview
	st.localPreviewURL = ""
	st.previewThreadID = ""
	// 现有接口按会话撤销，等最后一个同会话本地标签释放，避免使兄弟页失效。
	if st.owner != nil && threadID != "" {
		for _, tab := range st.owner.tabs {
			if tab != st && tab.localPreview && tab.previewThreadID == threadID {
				threadID = ""
				break
			}
		}
	}
	if st.localPreview {
		st.localPreview = false
		st.url = ""
		st.html = ""
		st.addr = ""
	}
	if !wasLocal {
		threadID = ""
	}
	return previewURL, threadID
}

// revokeLocalPreview 在 previewMu 外通知后端撤销本地预览 URL 与会话 Token。
func revokeLocalPreview(s *chatState, previewURL, threadID string) {
	if s == nil {
		return
	}
	if previewURL != "" {
		if client, ok := s.client.(inspectorPreviewURLRevoker); ok {
			client.RevokeInspectorPreviewURL(previewURL)
		}
	}
	if threadID != "" {
		if client, ok := s.client.(inspectorPreviewClient); ok {
			client.RevokeInspectorPreviews(threadID)
		}
	}
}

func disposeBrowserTab(s *chatState, st *browserTab) {
	if st == nil {
		return
	}
	browserReleaseView(st)
	previewMu.Lock()
	previewURL, threadID := releaseLocalPreviewLocked(st)
	st.feedbackText = ""
	st.feedbackSending = false
	previewMu.Unlock()

	revokeLocalPreview(s, previewURL, threadID)
}

// togglePreview 切换预览面板的可见状态。
func togglePreview(s *chatState) {
	if s == nil {
		return
	}
	st := getPreviewState(s)
	if st == nil {
		return
	}
	visible := inspectorSelect(s, sidePanePreviewID, true)
	previewMu.Lock()
	if visible {
		// 重新打开面板时重置创建失败标记，给 WebView 一次新的创建机会。
		st.webFailed = false
	}
	previewMu.Unlock()

	s.previewInvalidate()
}

var (
	previewScreenshotIcon = parseLucideSVG(`<path d="M14.5 4h-5L7 7H4a2 2 0 0 0-2 2v10a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V9a2 2 0 0 0-2-2h-3z"/><circle cx="12" cy="13" r="4"/>`)
	previewMonitorIcon    = parseLucideSVG(`<rect x="2" y="3" width="20" height="14" rx="2"/><path d="M8 21h8"/><path d="M12 17v4"/>`)
	previewTabletIcon     = parseLucideSVG(`<rect width="16" height="20" x="4" y="2" rx="2" ry="2"/><line x1="12" x2="12.01" y1="18" y2="18"/>`)
)

func previewViewportIcon(mode previewViewportMode) *ui.SVG {
	switch mode {
	case previewViewportTablet:
		return previewTabletIcon
	case previewViewportMobile:
		return IconSmartphone()
	default:
		return previewMonitorIcon
	}
}

type previewBadgeButtonProps struct {
	Key     string
	Icon    *ui.SVG
	Label   string
	Tooltip string
	Count   int
	Active  bool
	Danger  bool
	OnClick func()
}

func renderPreviewBadgeButton(p previewBadgeButtonProps) ui.Element {
	hovered := ui.NewSignal(false)
	pressed := ui.NewSignal(false)
	hover := motionAnimateTo(func() float32 {
		if hovered.Get() {
			return 1
		}
		return 0
	}, DurSnap, EaseSnap)
	press := motionAnimateTo(func() float32 {
		if pressed.Get() {
			return 1
		}
		return 0
	}, DurFast, EaseSnap)
	prevCount := p.Count
	numAnim := newMotionNumber()
	if prevCount != p.Count {
		prevCount = p.Count
		numAnim.Play()
	}

	fgColor := func() style.Color {
		if p.Danger {
			return ThemeDanger()
		}
		if p.Active {
			return ThemeAccent()
		}
		return ThemeSecondaryText().Mix(ThemePrimaryText(), hover.Get())
	}

	winActive := ui.Current().WindowActive()
	btn := ui.ButtonBase().Key(p.Key).
		Label(p.Label).
		Tooltip(p.Tooltip).
		Style(style.Dynamic(func() style.Attr {
			hv, pr := hover.Get(), press.Get()
			bg := buttonBackground(ButtonGhost, false, winActive.Get(), hv, pr, buttonColors{
				accent: ThemeAccent(), accentHover: ThemeAccentHover(), accentPressed: ThemeAccentPressed(),
				tertiary: ThemeTertiaryText(), overlaySelected: ThemeOverlaySelected(),
				overlayHover: ThemeOverlayHover(), overlayPressed: ThemeOverlayPressed(), danger: ThemeDanger(),
			})
			switch {
			case p.Danger:
				bg = ThemeDanger().Alpha(0.14).
					Mix(ThemeDanger().Alpha(0.20), hv).
					Mix(ThemeDanger().Alpha(0.26), pr)
			case p.Active:
				base := ThemeAccentSubtle()
				bg = base.Mix(buttonOverlay(base, ThemeOverlayHover()), hv).
					Mix(buttonOverlay(base, ThemeOverlayPressed()), pr)
			}
			st := style.Of(
				style.Height(ControlSM),
				style.Radius(RadiusSM),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.NoShrink(true),
				style.Background(bg),
			)
			if p.Count > 0 {
				st = style.Of(st, style.Padding(0, Space2))
				st = style.Of(st, style.Gap(Space1))
			} else {
				st = style.Of(st, style.Width(ControlSM))
			}
			pressStyle := motionPressScale(true)
			st = style.Of(st, style.Pressed(pressStyle))
			if !reduceMotion() {
				st = style.Of(st, style.Pose(style.Transform{Scale: 1}))
			}
			return style.Of(st, motionPressScale(false))
		})).
		OnHover(hovered.Set).
		OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button == 0 {
					pressed.Set(true)
				}
			case ui.PointerRelease, ui.PointerCancel:
				pressed.Set(false)
			}
		})
	focusRing(btn)
	if p.OnClick != nil {
		btn.OnClick(p.OnClick)
	}

	btn.Children(func() {
		ui.Icon(p.Icon).Style(style.Dynamic(func() style.Attr {
			return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(fgColor()))
		}))
		if p.Count > 0 {
			ui.Text(fmt.Sprint(p.Count)).
				Style(style.Dynamic(func() style.Attr {
					return style.Of(
						style.FontSize(uiFont(TypeCaption)),
						style.FontWeight(style.Weight(weightFor(600))),
						style.FontFeatures("tnum"),
						style.TextColor(fgColor().Alpha(numAnim.fade.Get())),
					)
				}))
		}
	})
	return btn
}

func previewExternalURL(snap previewSnapshot) string {
	if snap.url != "" {
		return snap.url
	}
	if snap.addr != "html-preview" {
		return normalizePreviewURL(snap.addr)
	}
	return ""
}

// renderPreviewPanel 渲染右侧 Web 预览面板。
func renderPreviewPanel(s *chatState) {
	c := ui.Current()
	if s == nil {
		return
	}
	s.bindUIContext(c)
	s.mu.Lock()
	threadID := s.selectedThreadID
	s.mu.Unlock()
	st := getPreviewState(s)
	if st == nil {
		return
	}
	ensurePreviewLocalPathBeesLoaded()

	readTab := func() (*browserTab, previewSnapshot, bool) {
		s.previewSignal().Get()
		captureConsole := previewConsoleCaptureEnabled(s)
		cur := getPreviewState(s)
		if cur == nil {
			return nil, previewSnapshot{}, captureConsole
		}
		previewMu.Lock()
		snap := previewSnapshotLocked(cur)
		previewMu.Unlock()
		return cur, snap, captureConsole
	}

	// 首次挂载时保证已有 URL/HTML 立即创建 WebView；之后随状态变化在 Effect 中补建与启停轮询。
	previewMu.Lock()
	initHasContent := st.url != "" || st.html != ""
	previewMu.Unlock()
	if initHasContent {
		ensureWebView(s, st)
	}
	browserStartPolling(s, st)

	ui.Effect(func() {
		cur, snap, _ := readTab()
		if cur == nil {
			return
		}
		if snap.url != "" || snap.html != "" {
			if ensureWebView(s, cur) {
				s.previewInvalidate()
			}
		}
		browserStartPolling(s, cur)
	})

	initSnap := ui.Untrack(func() previewSnapshot {
		_, snap, _ := readTab()
		return snap
	})
	addrSig := ui.NewSignal(initSnap.addr)
	lastSyncedAddr := initSnap.addr
	addrFocusedSig := ui.NewSignal(false)
	viewportMenuOpen := ui.NewSignal(false)
	captureMenuOpen := ui.NewSignal(false)

	type previewWebKey struct {
		web *mygo.WebView
	}
	activeWeb := ui.NewMemo(func() previewWebKey {
		cur, snap, _ := readTab()
		if cur == nil || snap.web == nil || !snap.visible {
			return previewWebKey{}
		}
		return previewWebKey{web: snap.web}
	})

	panel := ui.Column().Key("preview-panel").
		Style(style.Dynamic(func() style.Attr {
			return style.Of(
				style.Grow(1),
				style.Height(style.Fill),
				style.Background(ThemeWindowBg()),
				style.BorderColor(ThemeBorder()),
				style.BorderWidth(0, 0, 0, Hairline),
			)
		}))
	previewMu.Lock()
	if st.owner != nil {
		st.owner.panel = panel
	}
	previewMu.Unlock()
	ui.OnCleanup(func() {
		previewMu.Lock()
		if st.owner != nil && st.owner.panel == panel {
			st.owner.panel = ui.Element{}
			st.owner.focused = false
		}
		previewMu.Unlock()
	})
	panel.OnFocusLeave(func() {
		previewMu.Lock()
		if st.owner != nil {
			st.owner.focused = false
		}
		previewMu.Unlock()
	})
	panel.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods == previewFindOpenMods() && k.Key == ui.KeyF {
			return handlePreviewFindKey(s, previewFindOpenMods(), ui.KeyF)
		}
		if k.Mods == 0 && k.Key == ui.KeyEscape {
			cur, snap, _ := readTab()
			_ = cur
			if snap.findOpen {
				return handlePreviewFindKey(s, 0, ui.KeyEscape)
			}
		}
		for _, sc := range browserPanelShortcuts {
			if k.Mods == sc.mods && k.Key == sc.key {
				return handleBrowserShortcut(s, sc.mods, sc.key)
			}
		}
		return false
	})

	panel.Children(func() {
		renderBrowserTabs(s, st.owner)
		// 顶栏 Toolbar
		ui.Row().Key("preview-toolbar").
			Style(style.Dynamic(func() style.Attr {
				return style.Of(
					style.Height(previewToolbarHeight),
					style.Padding(0, Space2),
					style.Gap(Space1),
					style.NoShrink(true),
					style.Align(style.Center),
					style.Background(ThemeSurfaceMain()),
					style.BorderColor(ThemeHairline()),
					style.BorderWidth(0, 0, Hairline, 0),
				)
			})).
			Children(func() {
				// 导航与地址栏合成一体化胶囊
				capsule := ui.Row().Key("preview-nav-capsule").
					Style(style.Dynamic(func() style.Attr {
						capsuleBg := ThemeSurfaceCanvas()
						capsuleBorder := ThemeHairline()
						var hover style.Attr
						if addrFocusedSig.Get() {
							capsuleBg = ThemeSurfaceCard()
							capsuleBorder = ThemeAccent()
						} else {
							hover = style.BorderColor(ThemeBorder())
						}
						return style.Of(
							style.Grow(1),
							style.MinWidth(0),
							style.Height(previewNavCapsuleHeight),
							style.Padding(0, Space2, 0, Space1),
							style.Gap(Space1),
							style.Align(style.Center),
							style.Radius(RadiusMD),
							style.Background(capsuleBg),
							style.BorderWidth(Hairline),
							style.BorderColor(capsuleBorder),
							style.Hover(hover),
						)
					}))
				capsule.Children(func() {
					ui.Row().Key("preview-nav-group").
						Style(style.Gap(Space0), style.Align(style.Center), style.NoShrink(true)).
						Children(func() {
							renderBrowserHistory(s, st, initSnap)
						})
					ui.Box().Style(style.Dynamic(func() style.Attr {
						return style.Of(style.Width(Hairline), style.Height(IconSM), style.Background(ThemeHairline()), style.NoShrink(true))
					}))
					ui.Icon(IconGlobe()).Style(style.Dynamic(func() style.Attr {
						_, snap, _ := readTab()
						statusColor := ThemeTertiaryText()
						switch {
						case snap.err != "":
							statusColor = ThemeDanger()
						case snap.loading:
							statusColor = ThemeAccent()
						case snap.url != "" || snap.html != "":
							statusColor = ThemeSuccess()
						}
						return style.Of(style.Width(previewAddressStatusSize), style.Height(previewAddressStatusSize), style.TextColor(statusColor), style.NoShrink(true))
					}))
					in := ui.TextInput(addrSig).
						Placeholder(locale.T("sidePreviewAddressPlaceholder")).
						OnSubmit(func() {
							openPreviewURL(s, addrSig.Peek())
						})
					in.Key(fmt.Sprintf("preview-addr-input-%p-%d", st.owner, st.tabID)).
						Label(locale.T("sidePreviewAddressLabel")).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(
								style.PlaceholderColor(ThemeTertiaryText()),
								style.FontSize(uiFont(TypeCaption)),
								style.TextColor(ThemePrimaryText()),
								style.Background(style.Transparent),
								style.Padding(0),
								style.MinWidth(0),
								style.Grow(1),
								style.BorderWidth(0),
							)
						})).
						OnFocus(func(on bool) {
							addrFocusedSig.Set(on)
							_, snap, _ := readTab()
							previewMu.Lock()
							if current := previewStateForTokenLocked(s, snap.token); current != nil {
								current.addressEditing = on
							}
							if st.owner != nil && on {
								st.owner.focused = true
							}
							previewMu.Unlock()
						})
					previewMu.Lock()
					st.addressInput = in
					previewMu.Unlock()
					watchChange(addrSig.Get, func(addr, _ string) {
						if addr == lastSyncedAddr {
							return
						}
						lastSyncedAddr = addr
						_, snap, _ := readTab()
						previewMu.Lock()
						if current := previewStateForTokenLocked(s, snap.token); current != nil {
							current.addr = addr
						}
						previewMu.Unlock()
					})
					type previewAddrSync struct {
						ok   bool
						addr string
					}
					ui.WatchFunc(func() previewAddrSync {
						cur, snap, _ := readTab()
						if cur == nil {
							return previewAddrSync{}
						}
						return previewAddrSync{ok: true, addr: snap.addr}
					}, func(v, _ previewAddrSync) {
						if !v.ok {
							return
						}
						if v.addr != lastSyncedAddr {
							lastSyncedAddr = v.addr
							if addrSig.Peek() != v.addr {
								addrSig.Set(v.addr)
							}
						}
					}, nil)
					ui.Effect(func() {
						cur, snap, _ := readTab()
						if cur == nil {
							return
						}
						previewMu.Lock()
						cur.addressInput = in
						previewMu.Unlock()
						if snap.addressFocusPending {
							in.Focus()
							in.SetTextSelection(0, len([]rune(addrSig.Peek())))
							previewMu.Lock()
							if current := previewStateForTokenLocked(s, snap.token); current != nil {
								current.addressFocusPending = false
							}
							previewMu.Unlock()
						}
					})
				})

				ui.Box().Style(style.Dynamic(func() style.Attr {
					return style.Of(style.Width(Hairline), style.Height(IconSM), style.Background(ThemeHairline()), style.NoShrink(true))
				}))

				background := ThemeSurfacePopover()
				native := flyoutHostWindow(c) != nil

				ui.Row().Key("preview-tool-group").
					Style(style.Gap(Space0), style.Align(style.Center), style.NoShrink(true)).
					Children(func() {
						// 1. 视口切换
						vpBtn := IconButton(IconButtonProps{
							Key:     "preview-viewport-btn",
							Icon:    previewViewportIcon(initSnap.viewport),
							Label:   locale.T("sidePreviewViewportSize"),
							Tooltip: locale.T("sidePreviewViewportSize"),
							Size:    ControlSM,
							Variant: ButtonGhost,
							Active: func() bool {
								_, snap, _ := readTab()
								return viewportMenuOpen.Get() || snap.viewport != previewViewportDesktop
							},
							OnClick: func() {
								if togglePopoverOpen(viewportMenuOpen) {
									captureMenuOpen.Set(false)
								}
							},
						}).Style(style.NoShrink(true))
						appFlyoutPopover("preview-viewport-menu", vpBtn, viewportMenuOpen, nil, appFlyoutProps{Width: 168, Background: &background}, func() {
							card := ui.Column().Key("preview-viewport-menu-panel")
							if !native {
								card = popoverCard(card)
							}
							card.Style(style.Padding(Space1), style.Gap(Space0), motionPopover(motionRiseOffset)).Children(func() {
								ui.Dynamic(func() {
									cur, snap, _ := readTab()
									for _, mode := range previewViewportModes() {
										m := mode
										selected := snap.viewport == m
										menuRow(menuRowProps{
											Key:         "preview-viewport-" + string(m),
											Icon:        previewViewportIcon(m),
											Title:       previewViewportLabel(m),
											Checked:     selected,
											Highlighted: func() bool { return selected },
											OnClick: func() {
												viewportMenuOpen.Set(false)
												setPreviewViewport(s, cur, m)
											},
										}).Checked(selected)
									}
								})
							})
						})

						// 2. 标注模式
						ui.Dynamic(func() {
							cur, snap, _ := readTab()
							annotLabel := locale.T("sidePreviewSelectElement")
							if snap.annotating {
								annotLabel = locale.T("sidePreviewExitSelect")
							}
							renderPreviewBadgeButton(previewBadgeButtonProps{
								Key:     "preview-annotate-btn",
								Icon:    IconHighlighter(),
								Label:   annotLabel,
								Tooltip: annotLabel,
								Count:   len(snap.annotations),
								Active:  snap.annotating,
								OnClick: func() {
									togglePreviewAnnotate(s, cur)
								},
							})
						})

						// 3. 控制台（常驻）
						ui.Dynamic(func() {
							_, snap, captureConsole := readTab()
							if !captureConsole {
								return
							}
							errorCount := previewConsoleErrorCount(snap.consoleErrors)
							renderPreviewBadgeButton(previewBadgeButtonProps{
								Key:     "preview-console-badge",
								Icon:    IconTerminal(),
								Label:   locale.T("sidePreviewConsole"),
								Tooltip: locale.T("sidePreviewConsoleTip"),
								Count:   errorCount,
								Active:  snap.consoleOpen,
								Danger:  errorCount > 0,
								OnClick: func() {
									previewMu.Lock()
									if current := previewStateForTokenLocked(s, snap.token); current != nil {
										current.consoleOpen = !snap.consoleOpen
									}
									previewMu.Unlock()
									s.previewInvalidate()
								},
							})
						})

						// 4. 整页截图
						IconButton(IconButtonProps{
							Key:     "preview-screenshot-btn",
							Icon:    previewScreenshotIcon,
							Label:   locale.T("sidePreviewScreenshot"),
							Tooltip: locale.T("sidePreviewScreenshotTip"),
							Size:    ControlSM,
							Variant: ButtonGhost,
							OnClick: func() {
								cur, _, _ := readTab()
								previewCaptureScreenshot(s, cur)
							},
						}).Style(style.NoShrink(true))

						// 5. 页内查找
						ui.Show(func() bool {
							_, snap, _ := readTab()
							return previewSnapshotCanSearch(snap)
						}, func() {
							IconButton(IconButtonProps{
								Key:     "preview-find-btn",
								Icon:    IconSearch(),
								Label:   locale.T("sidePreviewFindInPage"),
								Tooltip: locale.T("sidePreviewFindInPageTip", "keys", previewFindShortcutLabel()),
								Size:    ControlSM,
								Variant: ButtonGhost,
								Active: func() bool {
									_, snap, _ := readTab()
									return snap.findOpen
								},
								OnClick: func() {
									cur, _, _ := readTab()
									togglePreviewFind(s, cur)
								},
							}).Style(style.NoShrink(true))
						})

						// 6. 更多菜单
						menuBtn := IconButton(IconButtonProps{
							Key:     "preview-capture-menu-btn",
							Icon:    IconMoreHorizontal(),
							Label:   locale.T("commonMore"),
							Tooltip: locale.T("commonMore"),
							Size:    ControlSM,
							Variant: ButtonGhost,
							Active:  captureMenuOpen.Get,
							OnClick: func() {
								if togglePopoverOpen(captureMenuOpen) {
									viewportMenuOpen.Set(false)
								}
							},
						}).Style(style.NoShrink(true))
						appFlyoutPopover("preview-capture-menu", menuBtn, captureMenuOpen, nil, appFlyoutProps{Width: 216, Background: &background}, func() {
							fc := ui.Current()
							card := ui.Column().Key("preview-capture-menu-panel")
							if !native {
								card = popoverCard(card)
							}
							card.Style(style.Padding(Space1), style.Gap(Space0), motionPopover(motionRiseOffset)).Children(func() {
								ui.Dynamic(func() {
									cur, snap, _ := readTab()
									menuRow(menuRowProps{
										Key:   "browser-new-tab",
										Icon:  IconPlus(),
										Title: locale.T("sidePreviewNewTab"),
										OnClick: func() {
											captureMenuOpen.Set(false)
											browserNewTab(s)
										},
									})
									if target := previewExternalURL(snap); target != "" {
										menuRow(menuRowProps{
											Key:   "preview-open-external-btn",
											Icon:  IconExternalLink(),
											Title: locale.T("sidePreviewOpenExternal"),
											OnClick: func() {
												captureMenuOpen.Set(false)
												fc.OpenURL(target)
											},
										})
										menuRow(menuRowProps{
											Key:   "preview-copy-url-btn",
											Icon:  IconCopy(),
											Title: locale.T("sidePreviewCopyURL"),
											OnClick: func() {
												captureMenuOpen.Set(false)
												fc.WriteClipboard(target)
												s.setToast(locale.T("sidePreviewCopiedURL"))
											},
										})
									}
									if len(snap.annotations) > 0 {
										ui.Box().Style(style.Dynamic(func() style.Attr {
											return style.Of(style.Width(style.Fill), style.Height(Hairline), style.Background(ThemeHairline()), style.Margin(Space1, 0))
										}))
										menuRow(menuRowProps{
											Key:    "preview-clear-annotations-menu-btn",
											Icon:   IconTrash2(),
											Title:  locale.T("sidePreviewClearAnnotations"),
											Danger: true,
											OnClick: func() {
												captureMenuOpen.Set(false)
												previewClearAnnotations(s, cur)
											},
										})
									}
								})
							})
						})
					})
			})

		renderPreviewFindBar(s, st, initSnap)

		// 主体区域
		ui.Show(func() bool {
			_, snap, _ := readTab()
			return snap.err != "" && snap.web != nil
		}, func() {
			ui.Row().Key("preview-err-bar").
				Style(style.Padding(Space3), style.Gap(Space2), style.Align(style.Center)).
				Children(func() {
					ui.Text(func() string {
						_, snap, _ := readTab()
						return snap.err
					}).Style(style.Dynamic(func() style.Attr {
						return style.Of(style.TextColor(ThemeDanger()), style.FontSize(uiFont(TypeFootnote)), style.Grow(1), style.MinWidth(0))
					}))
					Button(ButtonOpts{
						Key:     "preview-retry-btn",
						Text:    locale.T("commonRetry"),
						Size:    ControlXS,
						Variant: ButtonSecondary,
						OnClick: func() {
							cur, _, _ := readTab()
							browserReloadOrStop(s, cur)
						},
					})
				})
		})

		ui.Show(func() bool {
			_, snap, _ := readTab()
			return snap.web == nil
		}, func() {
			ui.Column().Key("preview-empty-state").
				Style(style.Grow(1), style.Height(style.Fill), style.Justify(style.Center), style.Align(style.Center)).
				Children(func() {
					ui.Dynamic(func() {
						_, snap, _ := readTab()
						if snap.url == "" && snap.html == "" {
							ui.Column().Key("preview-server-candidates").Style(style.Gap(Space2), style.Align(style.Center)).Children(func() {
								renderBrowserServerCandidates(s, threadID, getBrowserQuickPorts(s))
							})
							return
						}
						msg := snap.err
						if msg == "" {
							msg = locale.T("sidePreviewNoPageOpen")
						}
						var retryAction func()
						if snap.err != "" {
							retryAction = func() {
								Button(ButtonOpts{
									Key:     "preview-empty-retry-btn",
									Text:    locale.T("commonRetry"),
									Size:    ControlXS,
									Variant: ButtonSecondary,
									OnClick: func() {
										cur, _, _ := readTab()
										browserReloadOrStop(s, cur)
									},
								})
							}
						}
						EmptyState(EmptyStateProps{Icon: IconGlobe(), Title: msg, Action: retryAction})
					})
				})
		})

		ui.Dynamic(func() {
			k := activeWeb.Get()
			if k.web == nil {
				return
			}
			renderPreviewViewport(s, k.web)
		})
		ui.Show(func() bool {
			_, snap, _ := readTab()
			return snap.hasPage && snap.visible && len(snap.annotations) > 0
		}, func() {
			snap := ui.Untrack(func() previewSnapshot {
				_, s, _ := readTab()
				return s
			})
			renderPreviewAnnotateDrawer(s, snap)
		})
		ui.Show(func() bool {
			_, snap, captureConsole := readTab()
			return snap.web != nil && snap.visible && captureConsole
		}, func() {
			type consoleInit struct {
				cur  *browserTab
				snap previewSnapshot
			}
			init := ui.Untrack(func() consoleInit {
				cur, snap, _ := readTab()
				return consoleInit{cur: cur, snap: snap}
			})
			renderPreviewConsoleDrawer(s, init.cur, init.snap)
		})
		ui.Show(func() bool {
			_, snap, _ := readTab()
			return snap.feedbackThreadID != ""
		}, func() {
			snap := ui.Untrack(func() previewSnapshot {
				_, s, _ := readTab()
				return s
			})
			renderPreviewFeedbackBar(s, snap)
		})
	})
}

// renderPreviewViewport 渲染 Web 视图：桌面铺满面板，平板与手机居中并限制宽度。
func renderPreviewViewport(s *chatState, web *mygo.WebView) {
	readViewport := func() previewViewportMode {
		if s != nil {
			s.previewSignal().Get()
		}
		cur := getPreviewState(s)
		if cur == nil {
			return previewViewportDesktop
		}
		previewMu.Lock()
		defer previewMu.Unlock()
		return cur.viewport
	}
	ui.Row().Key("preview-viewport-row").
		Style(style.Dynamic(func() style.Attr {
			mode := readViewport()
			st := style.Of(style.Grow(1), style.Width(style.Fill))
			if previewViewportWidth(mode) > 0 {
				st = style.Of(st, style.Justify(style.Center))
				st = style.Of(st, style.Background(ThemeSidebarBg()))
			}
			return st
		})).
		Children(func() {
			ui.WebView(web).Style(style.Dynamic(func() style.Attr {
				width := previewViewportWidth(readViewport())
				if width <= 0 {
					return style.Grow(1)
				}
				return style.Of(style.Width(width), style.NoShrink(true))
			}))
		})
}
