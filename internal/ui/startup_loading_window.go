package mcodeui

import (
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// 启动时的加载小窗：首次升级会整理数据库（几秒到几十秒），主窗口出来之前先给用户
// 一个带提示文字与进度的窗口，整理完由调用方关闭。
const (
	startupLoadingWindowWidth  = 360
	startupLoadingWindowHeight = 150
	// startupCardPaddingX 是启动小窗卡片的横向内边距。
	startupCardPaddingX float32 = 28
)

// StartupLoadingWindow 是启动加载窗口的句柄。进度由 app.Open 所在的后台 goroutine
// 写入，因此状态用 mu 保护，重绘通过 ui.Context.Post 更新信号。
type StartupLoadingWindow struct {
	mu       sync.Mutex
	win      *mygo.Window
	ctx      *ui.Context
	doneSig  *ui.Signal[int64]
	totalSig *ui.Signal[int64]
	done     int64
	total    int64
	closed   bool
}

// OpenStartupLoadingWindow 在主线程创建并显示加载窗口，返回可跨 goroutine 更新进度、
// 关闭窗口的句柄。窗口尺寸固定、居中显示（X、Y 为 0 时 mygo 自动居中）。
func OpenStartupLoadingWindow() *StartupLoadingWindow {
	w := &StartupLoadingWindow{}
	mygo.RunOnMain(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:           "MCode",
			Width:           startupLoadingWindowWidth,
			Height:          startupLoadingWindowHeight,
			DisableResize:   true,
			DisableMaximize: true,
			Content:         ui.View(func() { w.render() }),
		})
		w.mu.Lock()
		w.win = win
		w.mu.Unlock()
		win.OnClosed(func() {
			w.mu.Lock()
			w.closed = true
			if w.win == win {
				w.win = nil
			}
			w.mu.Unlock()
		})
	})
	return w
}

// SetProgress 记录最新进度并请求更新；任意 goroutine 都可以调用。
func (w *StartupLoadingWindow) SetProgress(done, total int64) {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.done, w.total = done, total
	c, closed := w.ctx, w.closed
	w.mu.Unlock()
	if closed || c == nil {
		return
	}
	c.Post(func() {
		w.mu.Lock()
		d, t, isClosed := w.done, w.total, w.closed
		doneSig, totalSig := w.doneSig, w.totalSig
		w.mu.Unlock()
		if isClosed {
			return
		}
		if doneSig != nil {
			doneSig.Set(d)
		}
		if totalSig != nil {
			totalSig.Set(t)
		}
	})
}

// Close 关闭加载窗口；窗口已经关掉或还没创建时什么也不做。任意 goroutine 都可以调用
// （mygo.Window.Close 内部会转到主线程）。
func (w *StartupLoadingWindow) Close() {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.closed = true
	win := w.win
	w.win = nil
	w.mu.Unlock()
	if win != nil {
		win.Close()
	}
}

// render 是窗口的内容构建入口：记下本窗口的 *ui.Context 供 SetProgress 投递信号更新，并随进度动态重绘。
func (w *StartupLoadingWindow) render() {
	c := ui.Current()
	applyAppTheme()
	w.mu.Lock()
	w.ctx = c
	if w.doneSig == nil {
		w.doneSig = ui.NewSignal(w.done)
	}
	if w.totalSig == nil {
		w.totalSig = ui.NewSignal(w.total)
	}
	doneSig, totalSig := w.doneSig, w.totalSig
	w.mu.Unlock()

	ui.Dynamic(func() {
		renderStartupLoading(doneSig.Get(), totalSig.Get())
	})
}

// startupMB 把字节换成 MB 并四舍五入到整数：进度文字里的用量只保留到 MB。
func startupMB(bytes int64) int64 {
	if bytes <= 0 {
		return 0
	}
	const mb = int64(1024 * 1024)
	return (bytes + mb/2) / mb
}

// startupProgressLabel 生成进度条下面一行的文字：total>0 时显示百分比与已用/总量，
// 拿不到总量（total<=0）时只提示稍候。
func startupProgressLabel(done, total int64) string {
	if total <= 0 {
		return locale.T("miscStartupPleaseWait")
	}
	if done < 0 {
		done = 0
	}
	percent := int(float64(done) / float64(total) * 100)
	if percent > 100 {
		percent = 100
	}
	return locale.T("miscStartupProgressDetail", "percent", percent, "doneMB", startupMB(done), "totalMB", startupMB(total))
}

// renderStartupLoading 渲染加载窗口内容：主文字、副文字、进度条与进度文字。
// 抽成不依赖窗口对象的函数，方便测试直接构建内容树。
func renderStartupLoading(done, total int64) {
	// total 未知时进度条保持空：不确定状态靠「请稍候…」说明，不做动画，避免额外定时器。
	ratio := float32(0)
	if total > 0 && done > 0 {
		ratio = float32(float64(done) / float64(total))
		if ratio > 1 {
			ratio = 1
		}
	}

	ui.Column().Key("startup-loading-root").
		Style(ui.Style{Width: s.Fill, Height: s.Fill, Background: ThemeWindowBg(), Padding: s.Pad(

			Space6, startupCardPaddingX), Justify: s.Center}).
		Children(func() {
			ui.Column().Key("startup-loading-text").
				Style(ui.Style{Width: s.Fill, Gap: Space1}).
				Children(func() {
					ui.Text(locale.T("miscStartupCompactingDB")).Style(ui.Style{FontSize: uiFont(TypeProse), FontWeight: 600, TextColor: ThemePrimaryText()})
					ui.Text(locale.T("miscStartupUpgradeHint")).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
				})

			// 进度条：高 6、圆角 3，轨道是低透明度主文本色，填充用强调色。
			ProgressBar(ProgressBarProps{
				Key: "startup-loading-bar", Label: locale.T("miscStartupProgressLabel"), Ratio: func() float32 { return ratio }, Height: Space2,
				Track: ThemeOverlay(0.1), Fill: ThemeAccent(),
			}).Style(ui.Style{Margin: s.Pad(12, 0, 12, 0), Overflow: s.Clip})

			ui.Text(startupProgressLabel(done, total)).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
		})
}
