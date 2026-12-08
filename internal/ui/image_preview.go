package mcodeui

import (
	"errors"

	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"mcode/internal/fsutil"
	"mcode/internal/locale"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// imagePreviewMaxBytes 是本地图片允许的最大字节数，超过后不加载。
const imagePreviewMaxBytes = 20 << 20

// imagePreviewExts 是允许预览的图片扩展名。
var imagePreviewExts = map[string]bool{
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".gif":  true,
	".webp": true,
	".svg":  true,
}

// errImageUnsupported 表示地址不是可加载的本地图片。
var errImageUnsupported = errors.New("unsupported image address")

// 图片预览浮层的固定尺寸：翻页按钮边长与箭头字号。
const (
	imagePreviewNavSize      float32 = 32
	imagePreviewNavGlyphSize float32 = 20
)

// loadLocalImage 加载本地图片文件：只接受 file:// URL 或绝对路径，
// http、https、相对路径与其他地址一律返回错误，Markdown 会照旧显示替代文字。
func loadLocalImage(url string) (ui.ImageSource, error) {
	path, data, err := loadLocalImageData(url)
	if err != nil {
		return nil, err
	}
	// SVG 与位图分开解码，与 markdown 包 FileImages 的做法一致。
	if strings.EqualFold(filepath.Ext(path), ".svg") {
		svg, parseErr := ui.ParseSVG(data)
		if parseErr != nil || svg == nil {
			return nil, parseErr
		}
		return svg, nil
	}
	bmp, decErr := ui.DecodeBitmap(data)
	if decErr != nil || bmp == nil {
		return nil, decErr
	}
	return bmp, nil
}

// loadLocalImageData 校验本地图片地址与文件上限后读取原始字节。
func loadLocalImageData(url string) (string, []byte, error) {
	path, err := localImagePath(url)
	if err != nil {
		return "", nil, err
	}
	if !imagePreviewExts[strings.ToLower(filepath.Ext(path))] {
		return "", nil, errImageUnsupported
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", nil, err
	}
	if info.IsDir() || info.Size() > imagePreviewMaxBytes {
		return "", nil, errImageUnsupported
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", nil, err
	}
	return path, data, nil
}

// localImagePath 把地址解析成本地绝对路径：file:// URL、绝对路径与 ~/ 开头的路径。
// 其他地址（含 http、https、相对路径与 data:）返回错误。
func localImagePath(url string) (string, error) {
	url = strings.TrimSpace(url)
	if url == "" {
		return "", errImageUnsupported
	}
	if strings.HasPrefix(url, "~"+string(filepath.Separator)) || strings.HasPrefix(url, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, filepath.FromSlash(url[2:])), nil
	}
	if strings.HasPrefix(strings.ToLower(url), "file://") {
		path, ok := fsutil.PathFromFileURL(url)
		if !ok || !filepath.IsAbs(path) {
			return "", errImageUnsupported
		}
		return path, nil
	}
	// 带其他 scheme 的地址（http、https、data 等）都不加载。
	if strings.Contains(url, "://") || strings.HasPrefix(strings.ToLower(url), "data:") {
		return "", errImageUnsupported
	}
	if !filepath.IsAbs(url) {
		return "", errImageUnsupported
	}
	return filepath.FromSlash(url), nil
}

// resolveMarkdownImage 把文档里的相对图片路径按基准目录解析成绝对路径：
// baseDir 非空、地址不含 scheme（://）、不以 data:/~/file: 开头且不是绝对路径时，
// 去掉 ?query 与 #fragment 后拼接到 baseDir；其余地址原样返回。
func resolveMarkdownImage(baseDir, rawURL string) string {
	baseDir = strings.TrimSpace(baseDir)
	url := strings.TrimSpace(rawURL)
	if baseDir == "" || url == "" {
		return rawURL
	}
	lower := strings.ToLower(url)
	if strings.Contains(url, "://") ||
		strings.HasPrefix(lower, "data:") ||
		strings.HasPrefix(lower, "file:") ||
		strings.HasPrefix(url, "~") ||
		strings.HasPrefix(url, "/") ||
		filepath.IsAbs(filepath.FromSlash(url)) {
		return rawURL
	}
	clean := url
	if i := strings.IndexAny(clean, "?#"); i >= 0 {
		clean = clean[:i]
	}
	if clean == "" {
		return rawURL
	}
	return filepath.Join(baseDir, filepath.FromSlash(clean))
}

// previewImageEntry 是一张图片的加载状态，异步加载完成后由重绘读取。
type previewImageEntry struct {
	mu      sync.Mutex
	src     ui.ImageSource
	gifData []byte
	done    bool
	err     error
}

// markdownImageItem 是图片段落或 HTML 图片块中要绘制的单张图片。
type markdownImageItem struct {
	url     string
	alt     string
	title   string
	pending bool
}

// imagePreviewCache 按 url 缓存图片加载状态，避免每帧重新解码。
var imagePreviewCache sync.Map // url → *previewImageEntry

// imagePreviewHooksInstalled 记录已装过钩子的 Markdown 选项，避免重复包装 Block。
var imagePreviewHooksInstalled sync.Map // *markdown.Options → struct{}

// ensurePreviewImageEntry 返回 url 对应的缓存条目，首次调用时在独立 goroutine 中开始加载，
// 加载完成后触发重绘（与 markdown 包 viewState.image 的写法一致）。
func ensurePreviewImageEntry(url string) *previewImageEntry {
	return ensurePreviewImageEntryWith(nil, url)
}

func ensurePreviewImageEntryWith(c *ui.Context, url string) *previewImageEntry {
	imagePreviewSignal.Get()
	if url == "" {
		return nil
	}
	v, loaded := imagePreviewCache.LoadOrStore(url, &previewImageEntry{})
	e := v.(*previewImageEntry)
	if !loaded {
		if c == nil {
			c = ui.Current()
		}
		go func() {
			src, gifData, err := decodePreviewLocalImage(url)
			e.mu.Lock()
			e.src = src
			e.gifData = gifData
			e.err = err
			e.done = true
			e.mu.Unlock()
			publishImagePreview(c)
		}()
	}
	return e
}

// cachedPreviewImage 返回已加载的图片，首次调用时在独立 goroutine 中开始加载，
// 加载完成后触发重绘（与 markdown 包 viewState.image 的写法一致）。
func cachedPreviewImage(url string) ui.ImageSource {
	return cachedPreviewImageWith(nil, url)
}

func cachedPreviewImageWith(c *ui.Context, url string) ui.ImageSource {
	e := ensurePreviewImageEntryWith(c, url)
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.src
}

// installImagePreviewHooks 给 Markdown 选项装上本地图片加载与点击放大的块钩子。
// 选项原有的 Block 钩子会被包一层并优先调用，保持链式；每个选项只安装一次。
func installImagePreviewHooks(o *markdown.Options, s *chatState) {
	installImagePreviewHooksWithBaseDir(o, s, "")
}

// installImagePreviewHooksWithBaseDir 在 installImagePreviewHooks 基础上为相对图片路径绑定基准目录。
func installImagePreviewHooksWithBaseDir(o *markdown.Options, s *chatState, baseDir string) {
	if o == nil || s == nil {
		return
	}
	if _, done := imagePreviewHooksInstalled.LoadOrStore(o, struct{}{}); done {
		return
	}
	if o.LoadImage == nil {
		if baseDir == "" {
			o.LoadImage = loadLocalImage
		} else {
			o.LoadImage = func(url string) (ui.ImageSource, error) {
				return loadLocalImage(resolveMarkdownImage(baseDir, url))
			}
		}
	}
	o.Block = imagePreviewBlockHookWithBaseDir(s, baseDir, o.Block)
}

// imagePreviewBlockHook 把原 Block 钩子包一层：只有「整段仅含图片」且其中有可加载的本地图片
// （或含行内 <img> HTML）时才交给自己渲染，其余块先交给原钩子，仍不接管时返回 false 交给默认渲染。
func imagePreviewBlockHook(s *chatState, prev func(d *parser.Document, i int) bool) func(d *parser.Document, i int) bool {
	return imagePreviewBlockHookWithBaseDir(s, "", prev)
}

func imagePreviewBlockHookWithBaseDir(s *chatState, baseDir string, prev func(d *parser.Document, i int) bool) func(d *parser.Document, i int) bool {
	return func(d *parser.Document, i int) bool {
		if prev != nil && prev(d, i) {
			return true
		}
		if s == nil {
			return false
		}
		items, hasInlineHTML, ok := collectParagraphImages(d, i, baseDir, isDarkPeek())
		if !ok || len(items) == 0 {
			return false
		}
		// 预加载并检查是否至少有一张本地图片可用；若全是 Markdown 图片且暂无可用本地图片，交给默认渲染。
		if !hasLoadedImageItems(items) && !hasInlineHTML {
			return false
		}
		renderMarkdownImages(s, items)
		return true
	}
}

// hasLoadedImageItems 报告图片列表是否至少有一张已加载好，同时触发异步加载。
func hasLoadedImageItems(items []markdownImageItem) bool {
	loaded := false
	for _, it := range items {
		if it.pending {
			continue
		}
		if cachedPreviewImage(it.url) != nil {
			loaded = true
		}
	}
	return loaded
}

// collectParagraphImages 判断第 i 块是否整段只有图片（parser.Image、空白文本、换行与只含图片的
// 行内 HTML，含单行 <picture> 与 <img>），并按出现顺序提取解析后的图片列表与是否包含行内 HTML 图片。
func collectParagraphImages(d *parser.Document, i int, baseDir string, dark bool) (items []markdownImageItem, hasInlineHTML bool, ok bool) {
	if d == nil || i < 0 || i >= d.Len() || d.Block(i).Kind != parser.Paragraph {
		return nil, false, false
	}
	in := d.Inlines(i)
	if len(in) == 0 {
		return nil, false, false
	}
	var htmlBuf strings.Builder
	flushHTML := func() bool {
		if htmlBuf.Len() == 0 {
			return true
		}
		extracted, valid := extractInlineHTMLImageItems(htmlBuf.String(), dark)
		htmlBuf.Reset()
		if !valid {
			return false
		}
		if len(extracted) > 0 {
			hasInlineHTML = true
			for _, it := range extracted {
				it.url = resolveMarkdownImage(baseDir, it.url)
				items = append(items, it)
			}
		}
		return true
	}
	for k := 0; k < len(in); k = in[k].Next {
		n := &in[k]
		switch n.Kind {
		case parser.Image:
			if !flushHTML() {
				return nil, false, false
			}
			alt := parser.PlainText(in[k+1 : n.Next])
			items = append(items, markdownImageItem{
				url:     resolveMarkdownImage(baseDir, n.Dest),
				alt:     alt,
				title:   n.Title,
				pending: n.Pending,
			})
		case parser.SoftBreak, parser.LineBreak:
			if htmlBuf.Len() > 0 {
				htmlBuf.WriteByte('\n')
			}
		case parser.Text:
			if strings.TrimSpace(n.Text) != "" {
				return nil, false, false
			}
			if htmlBuf.Len() > 0 {
				htmlBuf.WriteString(n.Text)
			}
		case parser.HTML:
			if n.Pending {
				return nil, false, false
			}
			htmlBuf.WriteString(n.Text)
		default:
			return nil, false, false
		}
	}
	if !flushHTML() {
		return nil, false, false
	}
	return items, hasInlineHTML, len(items) > 0
}

// renderImageParagraph 渲染只有图片的段落：提取段落内图片后复用 renderMarkdownImages 绘制。
func renderImageParagraph(s *chatState, d *parser.Document, i int) {
	items, _, ok := collectParagraphImages(d, i, "", isDarkPeek())
	if !ok {
		return
	}
	renderMarkdownImages(s, items)
}

// renderMarkdownImages 渲染一组图片：与 markdown 包 images 一致（Wrap 的 Row、
// 最大宽度 100%、保持宽高比、未加载时显示替代文字），并给已加载的图片加上点击放大。
func renderMarkdownImages(s *chatState, items []markdownImageItem) {
	if len(items) == 0 {
		return
	}
	c := ui.Current()
	ui.Row().Style(style.Wrap(true), style.Gap(Space2), style.AlignSelf(style.Stretch)).Children(func() {
		for _, item := range items {
			item := item
			readyMemo := ui.NewMemo(func() bool {
				return !item.pending && cachedPreviewImageWith(c, item.url) != nil
			})
			ui.Dynamic(func() {
				ready := readyMemo.Get()
				src := cachedPreviewImageWith(c, item.url)
				if !ready || src == nil {
					label := item.alt
					if label == "" {
						label = locale.T("miscImageFallback")
					}
					ph := ui.Row().Style(style.Padding(Space1, Space2), style.Radius(RadiusXS), style.Background(func() style.Color { return ThemeOverlay(0.06) }))
					ph.Role(ui.RoleImage).Label(item.alt)
					ph.Children(func() {
						ui.Text(label).Style(style.TextColor(ThemeSecondaryText), style.FontSize(uiFontBind(TypeBody)))
					})
					return
				}
				imgStyle := style.Of(style.Radius(RadiusXS), style.MaxWidth(style.Percent(100)))
				var w, h float32
				switch v := src.(type) {
				case *ui.Bitmap:
					iw, ih := v.Size()
					w, h = float32(iw), float32(ih)
				case *ui.SVG:
					w, h = v.Size()
				}
				if w > 0 && h > 0 {
					imgStyle = style.Of(imgStyle, style.AspectRatio(w/h))
				}
				if s != nil {
					imgStyle = style.Of(imgStyle, style.Cursor(style.CursorPointer))
				}
				img := ui.Image(func() ui.ImageSource { return src }).Style(imgStyle).Label(item.alt)
				if item.title != "" {
					img.Tooltip(item.title)
				}
				if s == nil {
					return
				}
				// 点击看大图：记录图片来源、解析后地址与替代文字，再由重绘画出浮层。
				previewSrc, previewAlt, previewURL := src, item.alt, item.url
				img.OnClick(func() {
					setImagePreview(s, &imagePreviewState{src: previewSrc, alt: previewAlt, url: previewURL})
				})
			})
		}
	})
}

// imagePreviewState 是正在放大的图片：图片源、替代文字与缩放平移状态。
// full 不为 nil 时表示这张图来自用户消息附件：原图加载好之后替换缩略图。
// url 是正文图片的原始地址（附件为空），画廊按它定位当前图片。
type imagePreviewState struct {
	src  ui.ImageSource
	alt  string
	url  string
	full *messageMediaRef

	gifPlayer    *ui.VideoPlayer
	gifAttempted bool

	// zoom 是 1x–8x 的缩放比例，零值按 1x 处理；offsetX/offsetY 是屏幕坐标系里的平移量。
	zoom    float32
	offsetX float32
	offsetY float32
}

// previewImageSource 返回浮层应当显示的图片源：原图已加载好时用原图，否则用当前图片。
func previewImageSource(s *chatState, pv *imagePreviewState) ui.ImageSource {
	if pv == nil {
		return nil
	}
	if pv.full != nil {
		// 首次调用会启动原图加载，加载完成后重绘再换成原图。
		if full := cachedMessageMedia(s, pv.full.threadID, pv.full.messageID, pv.full.mediaID, "full"); full != nil {
			return full
		}
	}
	if pv.src == nil && pv.url != "" {
		var c *ui.Context
		if s != nil {
			c = s.uiContext()
		}
		return cachedPreviewImageWith(c, pv.url)
	}
	return pv.src
}

func previewImageError(url string) error {
	v, ok := imagePreviewCache.Load(url)
	if !ok {
		return nil
	}
	e := v.(*previewImageEntry)
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.err
}

// renderImagePreviewOverlay 渲染大图浮层：全窗口半透明遮罩、可缩放平移的图片、
// 翻页按钮与底部动作条。点击遮罩或按 Esc 关闭，方向键左右翻页。
func renderImagePreviewOverlay(s *chatState) {
	if s == nil {
		return
	}
	readPreview := func() (*imagePreviewState, imagePreviewState) {
		s.imageSignal().Get()
		imagePreviewSignal.Get()
		s.mu.Lock()
		pv := s.imagePreview
		if pv == nil {
			s.mu.Unlock()
			return nil, imagePreviewState{}
		}
		// 缩放与平移会被输入回调在锁内改写，这里只读一份快照。
		snap := *pv
		snap.zoom = previewClampZoom(snap.zoom)
		s.mu.Unlock()
		return pv, snap
	}
	readSnap := func() (imagePreviewState, bool) {
		pv, snap := readPreview()
		return snap, pv != nil
	}

	initOpen := ui.Untrack(func() bool {
		_, on := readSnap()
		return on
	})
	openSig := ui.NewSignal(initOpen)
	ui.Watch(func() bool {
		_, on := readSnap()
		return on
	}, func(on, _ bool) {
		if openSig.Peek() != on {
			openSig.Set(on)
		}
	})
	ui.Watch(openSig.Get, func(on, prev bool) {
		if prev && !on {
			closeImagePreview(s)
		}
	})

	c := ui.Current()
	s.bindUIContext(c)
	winSize := c.Size()
	ui.DialogBase(openSig, func(backdrop, panel ui.Element) {
		// 半透明遮罩铺满窗口；点击遮罩与 Esc 由 DialogBase 写回 openSig。
		backdrop.Style(
			style.Position(style.Absolute),
			style.Left(0),
			style.Top(0),
			style.Right(0),
			style.Bottom(0),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Background(imagePreviewScrimColor),
		)

		goTo := func(i int) {
			snap, ok := readSnap()
			if !ok {
				return
			}
			items := previewGalleryFor(s)
			if i < 0 || i >= len(items) || previewGalleryIndex(items, &snap) < 0 {
				return
			}
			next := previewGalleryState(s, items[i])
			if next == nil {
				return
			}
			setImagePreview(s, next)
		}

		// 面板不加外观，图片与说明文字直接居中显示。
		panel.Key("image-preview-panel").
			Style(style.Padding(0), style.Gap(Space3)).
			OverlayShortcut(0, ui.KeyLeft, func() {
				snap, ok := readSnap()
				if !ok {
					return
				}
				items := previewGalleryFor(s)
				index := previewGalleryIndex(items, &snap)
				if len(items) > 1 && index >= 0 {
					goTo(index - 1)
				}
			}).
			OverlayShortcut(0, ui.KeyRight, func() {
				snap, ok := readSnap()
				if !ok {
					return
				}
				items := previewGalleryFor(s)
				index := previewGalleryIndex(items, &snap)
				if len(items) > 1 && index >= 0 {
					goTo(index + 1)
				}
			})

		panel.Children(func() {
			type stageKey struct {
				url, alt string
				hasFull  bool
				src      ui.ImageSource
				player   *ui.VideoPlayer
				dispW    float32
				dispH    float32
				index    int
				total    int
			}
			stageMemo := ui.NewMemo(func() stageKey {
				pv, snap := readPreview()
				if pv == nil {
					return stageKey{}
				}
				src, player := previewImageMedia(s, pv, &snap)
				sz := winSize.Get()
				maxW, maxH := sz.Width*0.9, sz.Height*0.9
				dispW, dispH := previewDisplaySize(maxW, maxH, src, player)
				items := previewGalleryFor(s)
				index := previewGalleryIndex(items, &snap)
				return stageKey{
					url:     snap.url,
					alt:     snap.alt,
					hasFull: snap.full != nil,
					src:     src,
					player:  player,
					dispW:   dispW,
					dispH:   dispH,
					index:   index,
					total:   len(items),
				}
			})

			ui.Dynamic(func() {
				sk := stageMemo.Get()
				snap, ok := readSnap()
				if !ok {
					return
				}
				hasGallery := sk.total > 1 && sk.index >= 0
				sz := winSize.Get()
				maxW := sz.Width * 0.9

				ui.Column().Key("image-preview-content").
					Label("image-preview-content").
					Style(style.Align(style.Center), style.Justify(style.Center), style.Gap(Space3)).
					Children(func() {
						if hasGallery {
							ui.Textf("%d / %d", sk.index+1, sk.total).Key("image-preview-counter").
								Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(imagePreviewMutedTextColor))
						}
						renderImagePreviewStage(s, readSnap, &snap, sk.src, sk.player, sk.dispW, sk.dispH, sk.index, sk.total, goTo)
						if sk.alt != "" {
							ui.Text(sk.alt).Key("image-preview-caption").
								Style(style.MaxWidth(maxW), style.MaxLines(2), style.FontSize(uiFontBind(TypeBody)), style.TextColor(imagePreviewTextColor))
						}
						renderImagePreviewActions(s, &snap)
					})
			})
		})
	})
}

// renderImagePreviewStage 渲染图片区：滚轮与捏合缩放、双击切换 1x/2x、放大后拖动平移；
// 画廊有多张时在两侧叠加上一张与下一张按钮。
func renderImagePreviewStage(s *chatState, readSnap func() (imagePreviewState, bool), pv *imagePreviewState, src ui.ImageSource, player *ui.VideoPlayer, dispW, dispH float32, index, total int, goTo func(int)) {
	stage := ui.Box().Key("image-preview-stage").
		Style(style.Width(dispW), style.Height(dispH), style.Overflow(style.Clip), style.Align(style.Center), style.Justify(style.Center))
	stage.Children(func() {
		if src == nil && player == nil {
			if pv.url != "" && previewImageError(pv.url) != nil {
				ui.Column().Key("image-preview-error").Style(style.Align(style.Center), style.Gap(Space3)).Children(func() {
					ui.Text(locale.T("miscImageLoadFailed")).Key("image-preview-error-text").Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Danger))
					closeText := locale.T("commonClose")
					previewActionButton("image-preview-close", closeText, closeText, func() { closeImagePreview(s) })
				})
				return
			}
			// 原图或缩略图还没加载好，先给一行提示，加载完成后由重绘换成图片。
			ui.Text(locale.T("miscImageLoading")).Key("image-preview-loading").
				Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(imagePreviewWeakTextColor))
			return
		}
		var dragging bool
		var lastX, lastY float32
		img := previewStageElement(src, player).
			Style(
				style.Width(dispW), style.Height(dispH), style.Cursor(style.CursorPointer),
				ui.LivePose(func() style.Transform {
					cur, ok := readSnap()
					zoom := previewMinZoom
					var ox, oy float32
					if ok {
						zoom = previewClampZoom(cur.zoom)
						ox, oy = cur.offsetX, cur.offsetY
					}
					return style.Transform{OriginX: style.Frac(0.5), OriginY: style.Frac(0.5), Scale: zoom, X: ox, Y: oy}
				}),
			).Label(pv.alt).
			// 空点击处理器让图片本身成为点击目标，点图片不会落到遮罩上关掉浮层。
			OnClick(func() {}).
			OnPinch(func(p ui.Pinch) {
				if !(p.Scale > 0) {
					return
				}
				previewZoomStep(s, dispW, dispH, p.Scale)
			}).
			OnScroll(func(ev ui.ScrollEvent) bool {
				// 只有按住 Cmd（或 Ctrl）时滚轮才是缩放，其余的滚动留给外层。
				if ev.Mods&(ui.Cmd|ui.Ctrl) == 0 {
					return false
				}
				factor := previewScrollZoomFactor(ev.DY, ev.Precise)
				if factor == 1 {
					return false
				}
				previewZoomStep(s, dispW, dispH, factor)
				return true
			}).
			OnPointer(func(ev ui.PointerEvent) {
				cur, ok := readSnap()
				zoom := previewMinZoom
				if ok {
					zoom = previewClampZoom(cur.zoom)
				}
				switch ev.Kind {
				case ui.PointerPress:
					if ev.Button == 0 {
						lastX, lastY = ev.Window.X, ev.Window.Y
						dragging = true
					}
				case ui.PointerMove:
					if dragging && zoom > previewMinZoom {
						dx, dy := ev.Window.X-lastX, ev.Window.Y-lastY
						lastX, lastY = ev.Window.X, ev.Window.Y
						panPreviewImage(s, dispW, dispH, dx, dy)
					}
				case ui.PointerRelease, ui.PointerCancel:
					if ev.Button == 0 && dragging {
						dragging = false
					}
					if ev.Kind == ui.PointerRelease && ev.Button == 0 && ev.Clicks >= 2 {
						// 双击在 1x 与 2x 之间切换。
						target := float32(2)
						if zoom > previewMinZoom {
							target = previewMinZoom
						}
						previewZoomStep(s, dispW, dispH, target/zoom)
					}
				}
			})
		_ = img
		if index > 0 {
			renderImagePreviewNavButton("image-preview-prev", "‹", locale.T("miscPrevImage"), true, dispH, func() {
				goTo(index - 1)
			})
		}
		if index >= 0 && index+1 < total {
			renderImagePreviewNavButton("image-preview-next", "›", locale.T("miscNextImage"), false, dispH, func() {
				goTo(index + 1)
			})
		}
	})
}

// renderImagePreviewNavButton 在图片两侧渲染半透明的上一张/下一张按钮。
func renderImagePreviewNavButton(key, glyph, tip string, left bool, dispH float32, onClick func()) {
	top := dispH/2 - imagePreviewNavSize/2
	if top < 0 {
		top = 0
	}
	pressed := motionPressScale(true)
	st := style.Of(
		style.Position(style.Absolute),
		style.Top(top),
		style.Width(imagePreviewNavSize),
		style.Height(imagePreviewNavSize),
		style.Radius(RadiusPill),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Background(imagePreviewNavBgColor),
		style.Cursor(style.CursorPointer),
		style.Hover(style.Background(imagePreviewNavHoverBg)),
		style.Pressed(pressed), motionPressScale(false),
	)
	if left {
		st = style.Of(st, style.Left(Space3))
	} else {
		st = style.Of(st, style.Right(Space3))
	}
	btn := ui.ButtonBase().Key(key).
		Style(st).Label(tip).
		Tooltip(tip)
	btn.Children(func() {
		ui.Text(glyph).Style(style.FontSize(imagePreviewNavGlyphSize), style.TextColor(imagePreviewTextColor))
	})
	btn.OnClick(onClick)
}

// renderImagePreviewActions 渲染底部动作条：在访达中显示、另存为、发送到对话。
// 输入框附件既没有本地路径也没有消息引用，拿不到原文件时整条不显示。
func renderImagePreviewActions(s *chatState, pv *imagePreviewState) {
	if pv == nil {
		return
	}
	localPath := previewLocalPath(pv)
	if localPath == "" && pv.full == nil {
		return
	}
	ui.Row().Key("image-preview-actions").Style(style.Gap(Space3), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		if localPath != "" {
			previewActionButton("image-preview-reveal", revealInFileManagerLabel(), revealInFileManagerLabel(), func() {
				openItemInFinder(localPath)
			})
		}
		previewActionButton("image-preview-save", locale.T("miscSaveAs"), locale.T("miscSaveAsEllipsis"), func() {
			savePreviewImage(s, pv)
		})
		previewActionButton("image-preview-send", locale.T("miscSendToChat"), "", func() {
			sendPreviewToComposer(s, pv)
		})
	})
}

// previewActionButton 渲染动作条上的一枚小按钮。
func previewActionButton(key, label, tip string, onClick func()) {
	pressed := motionPressScale(true)
	btn := ui.ButtonBase().Key(key).
		Style(
			style.Height(RowHeightCompact),
			style.Padding(0, Space3),
			style.Radius(RadiusSM),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Background(imagePreviewBtnBgColor),
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(imagePreviewBtnHoverBg)),
			style.Pressed(pressed), motionPressScale(false),
		).Label(label).
		Tooltip(tip)
	btn.Children(func() {
		ui.Text(label).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(imagePreviewTextColor))
	})
	btn.OnClick(onClick)
}

// imageSourceSize 返回图片的原始宽高，未知时返回 0。
func imageSourceSize(src ui.ImageSource) (float32, float32) {
	switch v := src.(type) {
	case *ui.Bitmap:
		if v != nil {
			w, h := v.Size()
			return float32(w), float32(h)
		}
	case *ui.SVG:
		if v != nil {
			return v.Size()
		}
	}
	return 0, 0
}

// previewMinZoom 与 previewMaxZoom 是大图浮层的缩放范围。
const (
	previewMinZoom float32 = 1
	previewMaxZoom float32 = 8
)

// previewClampZoom 把缩放比例限制在 1x 到 8x；零值与无效值按 1x 处理。
func previewClampZoom(zoom float32) float32 {
	if !(zoom > previewMinZoom) {
		return previewMinZoom
	}
	if zoom > previewMaxZoom {
		return previewMaxZoom
	}
	return zoom
}

// previewFitSize 把图片等比缩放进最大可视区域，图片更小时保持原尺寸；
// 尺寸未知的图片直接占满最大可视区域。
func previewFitSize(maxW, maxH float32, src ui.ImageSource) (float32, float32) {
	natW, natH := imageSourceSize(src)
	return previewFitDimensions(maxW, maxH, natW, natH)
}

func previewFitDimensions(maxW, maxH, natW, natH float32) (float32, float32) {
	if natW <= 0 || natH <= 0 || maxW <= 0 || maxH <= 0 {
		return maxW, maxH
	}
	scale := maxW / natW
	if s := maxH / natH; s < scale {
		scale = s
	}
	if scale > 1 {
		scale = 1
	}
	return natW * scale, natH * scale
}

// previewPanLimit 返回单轴允许的最大平移量：缩放后多出来的部分最多各分一半。
func previewPanLimit(viewport, zoom float32) float32 {
	zoom = previewClampZoom(zoom)
	if viewport <= 0 || zoom <= previewMinZoom {
		return 0
	}
	return viewport * (zoom - 1) / 2
}

// previewClampPanOffset 把单轴平移量夹到“图片始终盖住视口”的范围内，
// 缩放为 1x 时只能是 0。
func previewClampPanOffset(offset, viewport, zoom float32) float32 {
	limit := previewPanLimit(viewport, zoom)
	if offset > limit {
		return limit
	}
	if offset < -limit {
		return -limit
	}
	return offset
}

// previewScrollZoomFactor 把一次带修饰键的滚轮位移换算成缩放倍数：
// 触控板按像素微调，鼠标滚轮按刻度放大，向上滚动放大。
func previewScrollZoomFactor(dy float32, precise bool) float32 {
	if dy == 0 {
		return 1
	}
	base, unit := 1.15, float32(1)
	if precise {
		base, unit = 1.01, 10
	}
	return float32(math.Pow(base, float64(-dy/unit)))
}

// previewZoomStep 按倍数缩放浮层图片，平移量等比例调整后重新夹取；
// 缩到 1x 时平移归零。
func previewZoomStep(s *chatState, viewportW, viewportH, factor float32) {
	if s == nil || !(factor > 0) || factor == 1 {
		return
	}
	s.mu.Lock()
	pv := s.imagePreview
	if pv == nil {
		s.mu.Unlock()
		return
	}
	zoom := previewClampZoom(pv.zoom)
	target := previewClampZoom(zoom * factor)
	if target <= previewMinZoom {
		pv.zoom, pv.offsetX, pv.offsetY = previewMinZoom, 0, 0
	} else {
		pv.zoom = target
		pv.offsetX = previewClampPanOffset(pv.offsetX*target/zoom, viewportW, target)
		pv.offsetY = previewClampPanOffset(pv.offsetY*target/zoom, viewportH, target)
	}
	s.mu.Unlock()
	s.imageInvalidate()
}

// panPreviewImage 按本地位移平移当前图片：缩放为 1x 时不动，偏移始终夹在视口内。
// 拖动位移是图片本地坐标，换算成屏幕位移要乘以缩放比例。
func panPreviewImage(s *chatState, viewportW, viewportH, dx, dy float32) {
	if s == nil || (dx == 0 && dy == 0) {
		return
	}
	s.mu.Lock()
	pv := s.imagePreview
	if pv == nil {
		s.mu.Unlock()
		return
	}
	zoom := previewClampZoom(pv.zoom)
	if zoom <= previewMinZoom {
		pv.zoom, pv.offsetX, pv.offsetY = previewMinZoom, 0, 0
		s.mu.Unlock()
		return
	}
	pv.offsetX = previewClampPanOffset(pv.offsetX+dx*zoom, viewportW, zoom)
	pv.offsetY = previewClampPanOffset(pv.offsetY+dy*zoom, viewportH, zoom)
	s.mu.Unlock()
	s.imageInvalidate()
}

// closeImagePreview 关闭大图浮层、关闭 GIF 播放器并请求重绘。
func closeImagePreview(s *chatState) {
	setImagePreview(s, nil)
}
