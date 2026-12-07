package mcodeui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// 项目图标：侧栏与项目设置页用项目自己的图标代替文件夹图标。
// 手动选的图片存在 <数据目录>/project-icons/<项目ID><扩展名>；没有手动图标时，
// 在项目根目录按固定顺序找 favicon / logo。mcode 不往用户仓库写任何文件。
// 查找与解码都只在后台 goroutine 里做，渲染函数只读 chatState.projectIcons 缓存。

const (
	// 超过 2 MB 的文件不解码：避免大图解码占内存。
	projectIconMaxBytes = 2 << 20
	// 图标最多显示在 24×24，48 像素足够清晰（含 2x 屏）。
	projectIconMaxSide = 48
)

// projectIconExts 是允许的图片扩展名（小写）；不支持 .ico。
var projectIconExts = []string{".png", ".jpg", ".jpeg", ".webp", ".gif", ".svg"}

// projectIconCandidates 是项目根目录下的自动查找顺序，只做 os.Stat，不遍历目录。
var projectIconCandidates = []string{
	"favicon.svg", "favicon.png",
	"public/favicon.svg", "public/favicon.png",
	"web/public/favicon.svg", "web/public/favicon.png",
	"public/icon.svg", "public/icon.png",
	"web/public/icon.svg", "web/public/icon-192.png",
	"public/icon-192.png", "static/favicon.png",
	"assets/icon.svg", "assets/icon.png",
	"assets/logo.svg", "assets/logo.png",
	"resources/icon.png", "resources/icon.svg",
	"logo.svg", "logo.png", "icon.svg", "icon.png",
	".github/logo.svg", ".github/logo.png",
}

// projectIconDir 返回手动图标目录；数据目录取值与 ui-state.json 相同。
func projectIconDir() string {
	uiStateDataDir.RLock()
	dir := uiStateDataDir.dir
	uiStateDataDir.RUnlock()
	if dir == "" {
		dir = resolveDataDirFallback()
	}
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "project-icons")
}

// validProjectIconID 防止项目 ID 带路径分隔符，逃出 project-icons 目录。
func validProjectIconID(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.ContainsAny(id, `/\`)
}

// isProjectIconFile 判断 path 是否是普通文件。
func isProjectIconFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// manualProjectIconFile 返回项目的手动图标路径；没有则返回空串。
func manualProjectIconFile(projectID string) string {
	dir := projectIconDir()
	if dir == "" || !validProjectIconID(projectID) {
		return ""
	}
	for _, ext := range projectIconExts {
		if p := filepath.Join(dir, projectID+ext); isProjectIconFile(p) {
			return p
		}
	}
	return ""
}

// findProjectIconFile 在项目根目录按固定顺序返回第一个存在的图标文件；没有则返回空串。
func findProjectIconFile(root string) string {
	if root == "" {
		return ""
	}
	for _, rel := range projectIconCandidates {
		if p := filepath.Join(root, filepath.FromSlash(rel)); isProjectIconFile(p) {
			return p
		}
	}
	return ""
}

// resolveProjectIconFile 手动图标优先，其次自动查找。
func resolveProjectIconFile(projectID, root string) string {
	if p := manualProjectIconFile(projectID); p != "" {
		return p
	}
	return findProjectIconFile(root)
}

// readProjectIconFile 读取图标文件；不是普通文件或超过大小上限时返回错误。
func readProjectIconFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New(locale.T("sideProjIconNotRegular"))
	}
	if info.Size() > projectIconMaxBytes {
		return nil, errors.New(locale.T("sideProjIconTooLarge"))
	}
	return os.ReadFile(path)
}

// decodeProjectIcon 按扩展名解码图标；失败返回 nil（显式 nil，避免带类型的 nil 接口）。
func decodeProjectIcon(ext string, data []byte) ui.ImageSource {
	if ext == ".svg" {
		svg, err := ui.ParseSVG(data)
		if err != nil || svg == nil {
			return nil
		}
		return svg
	}
	bmp, err := ui.DecodeBitmapScaled(data, projectIconMaxSide)
	if err != nil || bmp == nil {
		return nil
	}
	return bmp
}

// loadProjectIcon 读取并解码图标文件；过大、不存在或解码失败返回 nil。
func loadProjectIcon(path string) ui.ImageSource {
	if path == "" {
		return nil
	}
	data, err := readProjectIconFile(path)
	if err != nil {
		return nil
	}
	return decodeProjectIcon(strings.ToLower(filepath.Ext(path)), data)
}

// setProjectIcon 把 src 复制为项目的手动图标，替换旧文件（含扩展名不同的旧文件）。
func setProjectIcon(projectID, src string) error {
	dir := projectIconDir()
	if dir == "" || !validProjectIconID(projectID) {
		return errors.New(locale.T("sideProjIconDirMissing"))
	}
	ext := strings.ToLower(filepath.Ext(src))
	if !slices.Contains(projectIconExts, ext) {
		return errors.New(locale.T("sideProjIconUnsupportedExt"))
	}
	data, err := readProjectIconFile(src)
	if err != nil {
		return fmt.Errorf("%s%w", locale.T("sideProjIconReadFailed"), err)
	}
	if decodeProjectIcon(ext, data) == nil {
		return errors.New(locale.T("sideProjIconDecodeFailed"))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	dst := filepath.Join(dir, projectID+ext)
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	removeProjectIconFiles(dir, projectID, ext)
	return nil
}

// clearProjectIcon 删除项目的手动图标，回到自动查找。
func clearProjectIcon(projectID string) error {
	dir := projectIconDir()
	if dir == "" || !validProjectIconID(projectID) {
		return errors.New(locale.T("sideProjIconDirMissing"))
	}
	return removeProjectIconFiles(dir, projectID, "")
}

// removeProjectIconFiles 删除项目除 keepExt 外所有扩展名的手动图标。
func removeProjectIconFiles(dir, projectID, keepExt string) error {
	var first error
	for _, ext := range projectIconExts {
		if ext == keepExt {
			continue
		}
		if err := os.Remove(filepath.Join(dir, projectID+ext)); err != nil && !errors.Is(err, os.ErrNotExist) && first == nil {
			first = err
		}
	}
	return first
}

// projectIconsEnabled 读取「侧边栏显示项目图标」开关；设置状态不存在时按默认开启。
func projectIconsEnabled(s *chatState) bool {
	st := getChatSettings(s)
	if st == nil {
		return true
	}
	st.cfgMu.Lock()
	defer st.cfgMu.Unlock()
	return st.cfg.Appearance.ProjectIcons
}

// projectIcon 返回缓存里项目的图标；没有则返回 nil。可在渲染路径调用。
func (s *chatState) projectIcon(projectID string) ui.ImageSource {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.projectIcons[projectID]
}

// projectIconOf 与 projectIcon 相同，chat 为 nil 时返回 nil。
func projectIconOf(s *chatState, projectID string) ui.ImageSource {
	if s == nil {
		return nil
	}
	return s.projectIcon(projectID)
}

// reloadProjectIcon 手动设置或清除图标后，只重新加载该项目并写入缓存。
// projectIconEdit 计数让更晚的重载或整体刷新不被更早的结果覆盖。
func (s *chatState) reloadProjectIcon(projectID string) {
	s.mu.Lock()
	var path string
	found := false
	for _, p := range s.projects {
		if p.ID == projectID {
			path, found = p.Path, true
			break
		}
	}
	if s.projectIconEdit == nil {
		s.projectIconEdit = make(map[string]uint64)
	}
	s.projectIconEdit[projectID]++
	edit := s.projectIconEdit[projectID]
	s.mu.Unlock()
	if !found {
		return
	}
	go func() {
		manual := manualProjectIconFile(projectID) != ""
		var src ui.ImageSource
		if projectIconsEnabled(s) && !projectPathMissing(path) {
			src = loadProjectIcon(resolveProjectIconFile(projectID, path))
		}
		s.mu.Lock()
		if s.closed || s.projectIconEdit[projectID] != edit {
			s.mu.Unlock()
			return
		}
		if s.projectIconManual == nil {
			s.projectIconManual = make(map[string]bool)
		}
		if manual {
			s.projectIconManual[projectID] = true
		} else {
			delete(s.projectIconManual, projectID)
		}
		if src != nil {
			if s.projectIcons == nil {
				s.projectIcons = make(map[string]ui.ImageSource)
			}
			s.projectIcons[projectID] = src
		} else {
			delete(s.projectIcons, projectID)
		}
		s.mu.Unlock()
		s.publishCatalog()
		s.invalidate()
	}()
}

// pickProjectIconDialog 唤起系统文件选择框，只允许图片；测试时可替换。
var pickProjectIconDialog = func() (string, bool, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:   locale.T("sideProjIconPickerTitle"),
		Filters: []mygo.FileFilter{{Name: locale.T("miscImageFallback"), Extensions: []string{"png", "jpg", "jpeg", "webp", "gif", "svg"}}},
	})
	if err != nil || len(paths) == 0 {
		return "", false, err
	}
	return paths[0], true, nil
}

// setProjectIconError 记录或清除项目设置页里的选图错误，并请求重绘。
func (s *chatState) setProjectIconError(projectID, msg string) {
	s.mu.Lock()
	if msg == "" {
		delete(s.projectIconErr, projectID)
	} else {
		if s.projectIconErr == nil {
			s.projectIconErr = make(map[string]string)
		}
		s.projectIconErr[projectID] = msg
	}
	s.mu.Unlock()
	s.publishCatalog()
	s.invalidate()
}

// chooseProjectIcon 选图并设置为项目图标；对话框会阻塞，必须在后台 goroutine 里调用。
func (s *chatState) chooseProjectIcon(projectID string) {
	path, ok, err := pickProjectIconDialog()
	if err == nil && ok {
		err = setProjectIcon(projectID, path)
	}
	if err != nil {
		s.setProjectIconError(projectID, err.Error())
		return
	}
	if !ok {
		return
	}
	s.setProjectIconError(projectID, "")
	s.reloadProjectIcon(projectID)
}

// resetProjectIcon 清除手动图标，回到自动查找。
func (s *chatState) resetProjectIcon(projectID string) {
	if err := clearProjectIcon(projectID); err != nil {
		s.setProjectIconError(projectID, err.Error())
		return
	}
	s.setProjectIconError(projectID, "")
	s.reloadProjectIcon(projectID)
}

// renderProjectIconRow 是项目设置页「项目图标」行右侧：选择图片，有手动图标时可恢复自动。
// 只读 chatState 缓存，不做文件 IO。
func renderProjectIconRow(st *SettingsState) {
	ui.Row().Key("project-icon-actions").Style(style.Align(style.Center), style.Gap(Space2)).Children(func() {
		ui.Dynamic(func() {
			st.domainSignal(settingsDomainPage).Get()
			st.mu.Lock()
			chat := st.chat
			st.mu.Unlock()
			if chat == nil {
				return
			}
			chat.catalogSignal().Get()
			chat.selectionSignal().Get()
			_, selected, _, ok := projectPageSelection(st)
			if !ok {
				return
			}
			chat.mu.Lock()
			manual := chat.projectIconManual[selected.ID]
			errText := chat.projectIconErr[selected.ID]
			chat.mu.Unlock()
			if errText != "" {
				ui.Text(errText).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger), style.SingleLine(true))
			}
			if manual {
				Button(ButtonOpts{
					Key:     "btn-project-icon-reset",
					Text:    locale.T("sideProjIconReset"),
					Variant: ButtonGhost,
					Size:    ControlSM,
					OnClick: func() { go chat.resetProjectIcon(selected.ID) },
				})
			}
		})
		Button(ButtonOpts{
			Key:     "btn-project-icon-choose",
			Text:    locale.T("sideProjIconChoose"),
			Variant: ButtonSecondary,
			Size:    ControlSM,
			OnClick: func() {
				_, selected, _, ok := projectPageSelection(st)
				st.mu.Lock()
				chat := st.chat
				st.mu.Unlock()
				if ok && chat != nil {
					go chat.chooseProjectIcon(selected.ID)
				}
			},
		})
	})
}
