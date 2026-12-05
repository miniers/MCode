package mcodeui

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"path"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// fileManagerSVGMaxBytes 是 SVG 内联预览的上限：超过就只显示源码。
const fileManagerSVGMaxBytes int64 = 1 << 20

// fileManagerPreviewTimeout 覆盖本地内容服务签发 URL 的本地调用，避免界面无限等待。
const fileManagerPreviewTimeout = 5 * time.Second

// inspectorPreviewClient 是 UI 可选依赖：客户端不支持时，PDF/HTML 继续走普通文件预览。
type inspectorPreviewClient interface {
	InspectorPreviewURL(ctx context.Context, threadID, relPath string) (string, error)
	RevokeInspectorPreviews(threadID string)
}

// 不扩充旧客户端接口，旧客户端仍能按会话撤销。
type inspectorPreviewURLRevoker interface {
	RevokeInspectorPreviewURL(previewURL string)
}

func isInspectorPDFPath(relPath string) bool {
	return strings.EqualFold(path.Ext(relPath), ".pdf")
}

func isInspectorHTMLPath(relPath string) bool {
	switch strings.ToLower(path.Ext(relPath)) {
	case ".html", ".htm", ".xhtml":
		return true
	default:
		return false
	}
}

func isInspectorSVGPath(relPath string) bool {
	return strings.EqualFold(path.Ext(relPath), ".svg")
}

func inspectorPreviewAvailable(s *chatState) bool {
	if s == nil || s.client == nil {
		return false
	}
	_, ok := s.client.(inspectorPreviewClient)
	return ok
}

var inspectorPreviewInflight = make(map[*chatState]map[string]bool) // guarded by previewMu

// openInspectorPreview 请求后端签发本地内容 URL，并切到浏览器目的。
// 返回 false 表示客户端不支持；调用方仍可按原有方式预览文件。
func (s *chatState) openInspectorPreview(threadID, filePath string) bool {
	if s == nil || s.client == nil || threadID == "" {
		return false
	}
	client, ok := s.client.(inspectorPreviewClient)
	if !ok {
		return false
	}
	active := getPreviewState(s)
	if active == nil {
		return false
	}
	previewMu.Lock()
	var existingID uint64
	var existingTab *browserTab
	for _, tab := range active.owner.tabs {
		if tab.localPreview && tab.previewThreadID == threadID && tab.localPath == filePath {
			existingID = tab.tabID
			existingTab = tab
			break
		}
	}
	key := threadID + "\x00" + filePath
	if existingID == 0 && inspectorPreviewInflight[s][key] {
		previewMu.Unlock()
		return true
	}
	if existingID == 0 {
		if inspectorPreviewInflight[s] == nil {
			inspectorPreviewInflight[s] = make(map[string]bool)
		}
		inspectorPreviewInflight[s][key] = true
	} else if existingTab != nil {
		existingTab.webFailed = false
		if existingTab.localPreviewURL != "" && existingTab.url != existingTab.localPreviewURL {
			existingTab.url = existingTab.localPreviewURL
			if !existingTab.addressEditing {
				existingTab.addr = existingTab.localPreviewURL
			}
		}
	}
	previewMu.Unlock()
	if existingID != 0 {
		browserActivateTab(s, active.owner, existingID)
		inspectorSelect(s, sidePanePreviewID, false)
		if existingTab != nil {
			if !ensureWebView(s, existingTab) {
				loadPreviewPage(s, existingTab)
			}
			s.previewInvalidate()
		}
		return true
	}
	s.previewInvalidate()
	go func() {
		defer func() {
			previewMu.Lock()
			delete(inspectorPreviewInflight[s], key)
			if len(inspectorPreviewInflight[s]) == 0 {
				delete(inspectorPreviewInflight, s)
			}
			previewMu.Unlock()
			s.previewInvalidate()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), fileManagerPreviewTimeout)
		defer cancel()
		target, err := client.InspectorPreviewURL(ctx, threadID, filePath)
		if err != nil {
			s.setToast(err.Error())
			return
		}
		tab := browserNewTab(s)
		if tab == nil {
			return
		}
		openPreviewLocalURL(s, threadID, target)
		previewMu.Lock()
		tab.localPath, tab.title = filePath, path.Base(filePath)
		previewMu.Unlock()
	}()
	return true
}

// renderFileManagerBrowserOpenButton 渲染文件头的「在浏览器打开」图标按钮。
func renderFileManagerBrowserOpenButton(s *chatState, tab fileManagerTabSnapshot, keyPrefix string) {
	threadID := fileManagerThreadID(s)
	isLoading := func() bool {
		if s != nil {
			s.previewSignal().Get()
		}
		previewMu.Lock()
		defer previewMu.Unlock()
		return inspectorPreviewInflight[s][threadID+"\x00"+tab.path]
	}
	btn := ui.ButtonBase().Key(keyPrefix + "file-manager-open-browser").
		Label(locale.T("sideFileOpenInBrowser")).
		Disabled(isLoading).
		Tooltip(locale.T("sideFileOpenInBrowser")).
		Style(style.Dynamic(func() style.Attr {
			st := style.Of(
				style.Width(ControlSM),
				style.Height(ControlSM),
				style.Radius(RadiusSM),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.NoShrink(true),
				style.Hover(style.Background(ThemeHover())),
			)
			if !isLoading() {
				pressed := motionPressScale(true)
				st = style.Of(st, style.Pressed(pressed))
				if !reduceMotion() {
					st = style.Of(st, style.Pose(style.Transform{Scale: 1}))
				}
			}
			return style.Of(st, motionPressScale(false))
		})).
		OnClick(func() {
			if tid := fileManagerThreadID(s); tid != "" {
				s.openInspectorPreview(tid, tab.path)
			}
		})
	btn.Children(func() {
		ui.Show(isLoading, func() {
			LoadingIndicator(nil, "", IconSM)
		}, func() {
			ui.Icon(IconExternalLink()).Style(style.Dynamic(func() style.Attr {
				return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeSecondaryText()))
			}))
		})
	})
}

// fileManagerSVGForContent 只在 SVG 完整读入且未超上限时解析；解析失败或含外链一律返回 nil。
func fileManagerSVGForContent(filePath, content string, totalSize int64, hasMore bool) *ui.SVG {
	if !isInspectorSVGPath(filePath) || hasMore || content == "" {
		return nil
	}
	if totalSize > fileManagerSVGMaxBytes || int64(len(content)) > fileManagerSVGMaxBytes {
		return nil
	}
	data := []byte(content)
	if fileManagerSVGHasExternalReference(data) {
		return nil
	}
	svg, err := ui.ParseSVG(data)
	if err != nil {
		return nil
	}
	return svg
}

// fileManagerSVGHasExternalReference 拒绝 href / xlink:href 指向 http、https、file 或 // 的文档。
// XML 解析失败也按外链处理：宁可回退源码，也不把无法确认的内容交给渲染器。
func fileManagerSVGHasExternalReference(data []byte) bool {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return false
		}
		if err != nil {
			return true
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		for _, attr := range start.Attr {
			if !strings.EqualFold(attr.Name.Local, "href") {
				continue
			}
			value := strings.TrimSpace(attr.Value)
			lower := strings.ToLower(value)
			if strings.HasPrefix(lower, "http://") ||
				strings.HasPrefix(lower, "https://") ||
				strings.HasPrefix(lower, "file:") ||
				strings.HasPrefix(value, "//") {
				return true
			}
		}
	}
}

// renderFileManagerSVGPreview 用 mygo 的 SVG 绘制能力显示矢量图，按栏宽等比缩放。
func renderFileManagerSVGPreview(tab fileManagerTabSnapshot, keyPrefix string) {
	if tab.svg == nil {
		return
	}
	ui.Column().Key(keyPrefix+"file-manager-svg-col").
		Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(Space3)).
		Children(func() {
			stImg := style.Of(style.MaxWidth(style.Percent(100)), style.MaxHeight(style.Percent(100)))
			if w, h := tab.svg.Size(); w > 0 && h > 0 {
				stImg = style.Of(stImg, style.AspectRatio(w/h))
			}
			ui.Image(tab.svg).Key(keyPrefix + "file-manager-svg").Style(stImg)
		})
}

// renderFileManagerSVGToggle 渲染 SVG 的「预览/源码」切换，与 Markdown 的切换同构。
func renderFileManagerSVGToggle(s *chatState, tab fileManagerTabSnapshot, keyPrefix string) {
	renderFileManagerPreviewToggle(keyPrefix+"file-manager-svg-toggle", tab.svgPreview, func(preview bool) {
		s.setFileManagerTabSVGPreview(tab.path, preview)
	})
}
