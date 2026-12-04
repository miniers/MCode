package mcodeui

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"mcode/internal/locale"
)

var localFileLineFragment = regexp.MustCompile(`^L([0-9]+)(?:-L([0-9]+))?$`)

// localFileLinkLineRange 从链接地址或片段提取从 1 开始的闭区间：
// 支持 #L12[-L20]、:line、:line:column 与 :start-end，统一反向范围归一化。
func localFileLinkLineRange(dest string) (int, int) {
	_, fragment, ok := strings.Cut(dest, "#")
	if !ok {
		return inlinePathLineRange(dest)
	}
	m := localFileLineFragment.FindStringSubmatch(fragment)
	if m == nil {
		return 0, 0
	}
	first, err := strconv.Atoi(m[1])
	if err != nil || first < 1 {
		return 0, 0
	}
	last := first
	if m[2] != "" {
		last, err = strconv.Atoi(m[2])
		if err != nil || last < 1 {
			return 0, 0
		}
	}
	if first > last {
		first, last = last, first
	}
	return first, last
}

// riskyOpenExts 是直接交给系统默认程序可能执行代码的扩展名：点击时只在访达中定位，不直接打开。
var riskyOpenExts = map[string]bool{
	".app": true, ".command": true, ".sh": true, ".zsh": true, ".bash": true, ".terminal": true,
	".workflow": true, ".action": true, ".pkg": true, ".dmg": true, ".scpt": true, ".jar": true,
	".tool": true, ".webloc": true, ".url": true,
}

// expandLocalFileCandidates 从本地路径展开可能的候选路径：
// 兼容 #/? 后缀、百分号编码以及末尾冒号行号后缀，不访问文件系统。
func expandLocalFileCandidates(path string) []string {
	bases := []string{path}
	if i := strings.IndexAny(path, "#?"); i > 0 {
		bases = append(bases, path[:i])
	}
	var candidates []string
	appendUnique := func(p string) {
		if p != "" && !slices.Contains(candidates, p) {
			candidates = append(candidates, p)
		}
	}
	for _, p := range bases {
		appendUnique(p)
		if dec, err := url.PathUnescape(p); err == nil && dec != p {
			appendUnique(dec)
		}
	}
	for _, p := range slices.Clone(candidates) {
		if suffix := inlinePathSuffix.FindString(p); strings.HasPrefix(suffix, ":") {
			stripped := p[:len(p)-len(suffix)]
			appendUnique(stripped)
			if dec, err := url.PathUnescape(stripped); err == nil && dec != stripped {
				appendUnique(dec)
			}
		}
	}
	return candidates
}

// cleanAbsCandidate 把候选路径规范成可用于缓存键的清理后绝对路径。
func cleanAbsCandidate(p string) string {
	p = filepath.Clean(p)
	if !filepath.IsAbs(p) {
		if abs, err := filepath.Abs(p); err == nil {
			return filepath.Clean(abs)
		}
	}
	return p
}

// localFileLinkCandidates 把 Markdown 链接地址解析成可能的本地路径：
// 接受 file:// URL、绝对路径与 ~/ 路径，兼容百分号编码与 #L12 这类位置后缀以及冒号行号；其他地址返回 nil。
// 这里只做字符串解析，不访问文件系统，可以在每次构建视图时调用。
func localFileLinkCandidates(dest string) []string {
	path, err := localImagePath(dest)
	if err != nil {
		return nil
	}
	return expandLocalFileCandidates(path)
}

// isNonFileURIScheme 判断去除锚点与行号后缀后的地址是否带非文件 URI scheme（如 mailto:、data:）。
func isNonFileURIScheme(raw string) bool {
	clean := raw
	if i := strings.IndexAny(clean, "#?"); i > 0 {
		clean = clean[:i]
	}
	clean = inlinePathSuffix.ReplaceAllString(clean, "")
	scheme, rest, ok := strings.Cut(clean, ":")
	return ok && len(scheme) > 1 && !strings.ContainsAny(scheme, `/\.`) && rest != ""
}

// localFileLinkCandidatesWithBase 在 localFileLinkCandidates 基础上支持相对路径按 baseDir 解析为绝对路径。
// 外链、锚点、其他 URI scheme 与无 baseDir 的相对路径返回 nil；纯字符串解析，不访问文件系统。
func localFileLinkCandidatesWithBase(dest, baseDir string) []string {
	if abs := localFileLinkCandidates(dest); len(abs) > 0 {
		out := make([]string, 0, len(abs))
		for _, p := range abs {
			cp := cleanAbsCandidate(p)
			if !slices.Contains(out, cp) {
				out = append(out, cp)
			}
		}
		return out
	}
	raw := strings.TrimSpace(dest)
	if raw == "" || strings.HasPrefix(raw, "#") || strings.HasPrefix(raw, "?") || strings.Contains(raw, "://") {
		return nil
	}
	if isNonFileURIScheme(raw) {
		return nil
	}
	baseDir = strings.TrimSpace(baseDir)
	if baseDir == "" {
		return nil
	}
	rels := expandLocalFileCandidates(raw)
	out := make([]string, 0, len(rels))
	for _, rel := range rels {
		joined := cleanAbsCandidate(filepath.Join(baseDir, filepath.FromSlash(rel)))
		if !slices.Contains(out, joined) {
			out = append(out, joined)
		}
	}
	return out
}

// localFileLinkPath 把 Markdown 链接地址解析成已存在的本地文件或目录路径：
// 候选路径由 localFileLinkCandidates 给出，这里逐个 stat，第一个存在的为准。
func localFileLinkPath(dest string) (string, bool) {
	return localFileLinkPathWithBase(dest, "")
}

// localFileLinkPathWithBase 按可选的基准目录解析本地文件链接，返回第一个存在的清理后路径。
func localFileLinkPathWithBase(dest, baseDir string) (string, bool) {
	for _, p := range localFileLinkCandidatesWithBase(dest, baseDir) {
		if _, err := os.Stat(p); err == nil {
			return filepath.Clean(p), true
		}
	}
	return "", false
}

type localFileExistState uint8

const (
	localFileExistPending localFileExistState = iota
	localFileExistYes
	localFileExistNo
	localFileExistError
)

// localFileExistCache 按规范化绝对路径缓存本地文件存在性，避免渲染路径同步执行 os.Stat。
var localFileExistCache = struct {
	mu sync.Mutex
	m  map[string]localFileExistState
}{m: make(map[string]localFileExistState)}

// lookupLocalFileMissing 查询链接目标是否确定为“不存在的本地文件”；
// 未命中缓存时异步执行 stat，写回缓存并触发 onDone，本次先返回 false。
func lookupLocalFileMissing(dest, baseDir string, onDone func()) bool {
	return lookupLocalFileMissingWithStat(dest, baseDir, os.Stat, onDone)
}

func lookupLocalFileMissingWithStat(dest, baseDir string, statFn func(string) (os.FileInfo, error), onDone func()) bool {
	candidates := localFileLinkCandidatesWithBase(dest, baseDir)
	if len(candidates) == 0 {
		return false
	}

	var toStat []string
	allNo := true

	localFileExistCache.mu.Lock()
	for _, p := range candidates {
		if localFileExistCache.m[p] == localFileExistYes {
			localFileExistCache.mu.Unlock()
			return false
		}
	}
	for _, p := range candidates {
		st, ok := localFileExistCache.m[p]
		if !ok {
			localFileExistCache.m[p] = localFileExistPending
			toStat = append(toStat, p)
			allNo = false
			continue
		}
		if st != localFileExistNo {
			allNo = false
		}
	}
	localFileExistCache.mu.Unlock()

	if len(toStat) > 0 {
		go func() {
			for _, p := range toStat {
				_, err := statFn(p)
				var st localFileExistState
				switch {
				case err == nil:
					st = localFileExistYes
				case errors.Is(err, os.ErrNotExist):
					st = localFileExistNo
				default:
					st = localFileExistError
				}
				localFileExistCache.mu.Lock()
				localFileExistCache.m[p] = st
				localFileExistCache.mu.Unlock()
			}
			if onDone != nil {
				onDone()
			}
		}()
		return false
	}
	return allNo
}

type localFileLinkOptionsState struct {
	mu           sync.RWMutex
	baseDir      string
	missingColor style.Color
}

var localFileLinkOptsStates sync.Map // *markdown.Options -> *localFileLinkOptionsState

func getOrCreateLocalFileLinkOptionsState(o *markdown.Options) *localFileLinkOptionsState {
	if o == nil {
		return nil
	}
	if v, ok := localFileLinkOptsStates.Load(o); ok {
		return v.(*localFileLinkOptionsState)
	}
	st := &localFileLinkOptionsState{}
	actual, _ := localFileLinkOptsStates.LoadOrStore(o, st)
	return actual.(*localFileLinkOptionsState)
}

func setMarkdownMissingLinkColor(o *markdown.Options, color style.Color) {
	st := getOrCreateLocalFileLinkOptionsState(o)
	if st == nil {
		return
	}
	st.mu.Lock()
	st.missingColor = color
	st.mu.Unlock()
}

func setMarkdownLocalFileBaseDir(o *markdown.Options, baseDir string) {
	st := getOrCreateLocalFileLinkOptionsState(o)
	if st == nil {
		return
	}
	st.mu.Lock()
	st.baseDir = baseDir
	st.mu.Unlock()
}

func effectiveLocalFileLinkBaseDir(o *markdown.Options, s *chatState) string {
	if st := getOrCreateLocalFileLinkOptionsState(o); st != nil {
		st.mu.RLock()
		dir := st.baseDir
		st.mu.RUnlock()
		if dir != "" {
			return dir
		}
	}
	if s != nil {
		_, workDir := getSelectedThreadWorkDir(s)
		return workDir
	}
	return ""
}

func localFileMissingLinkColor(o *markdown.Options, s *chatState, dest string) (style.Color, bool) {
	st := getOrCreateLocalFileLinkOptionsState(o)
	if st == nil {
		return style.Color{}, false
	}
	st.mu.RLock()
	color := st.missingColor
	st.mu.RUnlock()
	if color.A == 0 {
		return style.Color{}, false
	}
	baseDir := effectiveLocalFileLinkBaseDir(o, s)
	var onDone func()
	if s != nil {
		onDone = s.invalidate
	}
	if lookupLocalFileMissing(dest, baseDir, onDone) {
		return color, true
	}
	return style.Color{}, false
}

// openLocalFile 用系统默认程序打开文件；可能执行代码的类型改为在访达中定位。
func openLocalFile(path string) {
	if riskyOpenExts[strings.ToLower(filepath.Ext(path))] {
		openItemInFinder(path)
		return
	}
	_ = mygo.Shell.OpenPath(path)
}

// chatLinkHTMLPreviewPath 判断聊天文件链接是否应在右侧浏览器直接预览，
// 并在满足条件（无行号、属于 HTML 类型且位于当前工作区内）时返回相对工作区的 slash 路径。
func chatLinkHTMLPreviewPath(path, workDir string, first int) (rel string, ok bool) {
	if first != 0 || strings.TrimSpace(workDir) == "" || !isInspectorHTMLPath(filepath.ToSlash(strings.TrimSpace(path))) {
		return "", false
	}
	_, rel = resolveFileJumpPaths(workDir, path)
	if rel == "" {
		return "", false
	}
	return rel, true
}

// openLocalFilePreview 在有会话工作目录时把工作区内的文件开在右侧预览：
// 不带行号的 HTML 文件直接切到右侧浏览器预览，其余与带行号的链接打开文件面板，
// 目录、工作区外的文件与无会话时沿用原有打开方式。
func openLocalFilePreview(s *chatState, path string, first, last int) {
	path = filepath.Clean(path)
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		openItemInFinder(path)
		return
	}
	if s != nil {
		if threadID, workDir := getSelectedThreadWorkDir(s); threadID != "" {
			if rel, ok := chatLinkHTMLPreviewPath(path, workDir, first); ok && s.openInspectorPreview(threadID, rel) {
				return
			}
		}
		if s.openFileAtLocation(fileJumpRequest{
			Path:    path,
			Line:    first,
			EndLine: last,
			Target:  fileJumpBuiltIn,
		}) {
			return
		}
	}
	openLocalFile(path)
}

// installLocalFileLinkHook 接管 Markdown 链接点击：本地文件在工作区内预览、否则用默认程序打开，
// http、https、mailto 交给系统浏览器，其余地址（含不存在的文件）给出提示。
func installLocalFileLinkHook(o *markdown.Options, s *chatState) {
	installLocalFileLinkHookWithBaseDir(o, s, "")
}

// installLocalFileLinkHookWithBaseDir 在 installLocalFileLinkHook 基础上把相对路径链接绑定到 baseDir。
func installLocalFileLinkHookWithBaseDir(o *markdown.Options, s *chatState, baseDir string) {
	if o == nil || s == nil {
		return
	}
	setMarkdownLocalFileBaseDir(o, baseDir)
	if o.OnLink == nil {
		o.OnLink = func(dest string) {
			dir := effectiveLocalFileLinkBaseDir(o, s)
			if path, ok := localFileLinkPathWithBase(dest, dir); ok {
				first, last := localFileLinkLineRange(dest)
				openLocalFilePreview(s, path, first, last)
				return
			}
			if ui.SafeToOpen(dest) {
				_ = mygo.Shell.OpenExternal(dest)
				return
			}
			if len(localFileLinkCandidatesWithBase(dest, dir)) > 0 {
				s.setToast(locale.T("miscFileNotFound"))
			}
		}
	}
	if o.Preview == nil {
		o.Preview = localFileLinkPreview
	}
	if o.LinkMenu == nil {
		o.LinkMenu = func(menu *ui.Menu, dest string) {
			menu.EditItems()
			dir := effectiveLocalFileLinkBaseDir(o, s)
			if path, ok := localFileLinkPathWithBase(dest, dir); ok {
				menu.Separator()
				first, last := localFileLinkLineRange(dest)
				localFileLinkItems(s, menu, path, first, last)
			} else if ui.SafeToOpen(dest) {
				menu.Separator()
				menu.Item(locale.T("miscOpenLink")).OnClick(func() {
					_ = mygo.Shell.OpenExternal(dest)
				})
				menu.Item(locale.T("miscCopyLink")).OnClick(func() {
					mygo.Clipboard.WriteText(dest)
					s.setToast(locale.T("commonCopied"))
				})
			}
		}
	}
	if o.LinkColor == nil {
		o.LinkColor = func(dest string) (style.Color, bool) {
			return localFileMissingLinkColor(o, s, dest)
		}
	}
}

// localRelativePath 返回路径相对当前会话工作目录的路径；不在工作目录内时返回空。
func localRelativePath(s *chatState, path string) string {
	_, workDir := getSelectedThreadWorkDir(s)
	p := filepath.Clean(path)
	return turnFilePreviewPath(workDir, turnEditedFile{path: p, abs: p})
}

func openFileWithAppAtLine(app openInApp, path string, line int) {
	if line > 0 {
		if link, ok := editorLineURL(app, path, line, 0); ok && openEditorURLRunner(link) == nil {
			return
		}
	}
	_ = openInWithApp(app, path)
}

func localFileLinkItems(s *chatState, menu *ui.Menu, path string, first, last int) {
	menu.Item(locale.T("miscPreviewInSidebar")).OnClick(func() {
		openLocalFilePreview(s, path, first, last)
	})
	apps := installedOpenInApps(currentWorkbenchConfig(s), openInStatFn)
	menu.Submenu(locale.T("miscOpenWith"), func(sub *ui.Menu) {
		for _, app := range apps {
			app := app
			sub.Item(app.Name).OnClick(func() {
				openFileWithAppAtLine(app, path, first)
			})
		}
		sub.Item(locale.T("miscDefaultApp")).OnClick(func() {
			openLocalFile(path)
		})
	})
	menu.Item(revealInFileManagerLabel()).OnClick(func() {
		openItemInFinder(path)
	})
	menu.Item(locale.T("miscCopyPath")).OnClick(func() {
		mygo.Clipboard.WriteText(path)
		if s != nil {
			s.setToast(locale.T("commonCopied"))
		}
	})
	if rel := localRelativePath(s, path); rel != "" {
		menu.Item(locale.T("miscCopyRelativePath")).OnClick(func() {
			mygo.Clipboard.WriteText(rel)
			if s != nil {
				s.setToast(locale.T("commonCopied"))
			}
		})
	}
}
