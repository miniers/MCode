package mcodeui

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// TrayQuotaGroup 包含某个提供方的全部额度信息与状态。
type TrayQuotaGroup struct {
	Provider string
	Title    string
	Windows  []ProviderQuotaWindow
	Err      string
}

// TrayQuotaPanelOptions 配置托盘额度面板的运行选项与回调。
type TrayQuotaPanelOptions struct {
	Tray            *mygo.Tray
	Fetch           func(ctx context.Context) []TrayQuotaGroup
	Subscribe       func(func(provider string)) func()
	RefreshAgyQuota func(ctx context.Context) error
	OnShowWindow    func()
	OnQuit          func()
	OnSummary       func(text string)
}

type trayFlyoutWindow interface {
	IsDestroyed() bool
	Close()
	Invalidate()
}

// 测试替换此边界，避免创建原生窗口和依赖事件循环。
var (
	trayPanelRunOnMain = mygo.RunOnMain
	trayPanelNewFlyout = func(opts mygo.FlyoutOptions, onClosed func()) trayFlyoutWindow {
		w := mygo.NewFlyout(opts)
		w.OnClosed(onClosed)
		return w
	}
)

const trayAgyOpenRefreshTimeout = 60 * time.Second

// TrayQuotaPanel 控制系统托盘的全部账号额度浮动面板。
type TrayQuotaPanel struct {
	opts TrayQuotaPanelOptions

	mu                  sync.Mutex
	groups              []TrayQuotaGroup
	refreshedAt         time.Time
	loading             bool
	agyRefreshing       bool
	pendingForceRefresh bool
	// lastErr 是上一次刷新没拿到数据时的提示；groups 仍保留上次的数据。
	lastErr string

	panel           trayFlyoutWindow
	dataSignal      *ui.Signal[uint64]
	loadingSignal   *ui.Signal[bool]
	publishedGroups []TrayQuotaGroup
	publishedErr    string

	ticker           *time.Ticker
	stopCh           chan struct{}
	stopOnce         sync.Once
	quotaReloadTimer *time.Timer
	stopQuotaWatch   func()
}

// NewTrayQuotaPanel 创建托盘额度面板实例。
func NewTrayQuotaPanel(opts TrayQuotaPanelOptions) *TrayQuotaPanel {
	p := &TrayQuotaPanel{
		opts:          opts,
		stopCh:        make(chan struct{}),
		dataSignal:    ui.NewSignal(uint64(0)),
		loadingSignal: ui.NewSignal(false),
	}
	if opts.Subscribe != nil {
		p.stopQuotaWatch = opts.Subscribe(p.queueQuotaReload)
	}
	return p
}

func (p *TrayQuotaPanel) queueQuotaReload(string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.isStopped() || p.quotaReloadTimer != nil || p.pendingForceRefresh {
		return
	}
	p.quotaReloadTimer = time.AfterFunc(quotaChangeReadDelay, func() {
		p.mu.Lock()
		p.quotaReloadTimer = nil
		p.mu.Unlock()
		p.Refresh(true)
	})
}

// Start 启动后台定时刷新：立即在后台刷新一次，之后每 5 分钟刷新一次。
func (p *TrayQuotaPanel) Start() {
	p.mu.Lock()
	select {
	case <-p.stopCh:
		p.mu.Unlock()
		return
	default:
	}
	if p.ticker != nil {
		p.mu.Unlock()
		return
	}
	p.ticker = time.NewTicker(5 * time.Minute)
	ticker := p.ticker
	stopCh := p.stopCh
	p.mu.Unlock()

	p.Refresh(false)

	go func() {
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				p.Refresh(true)
			}
		}
	}()
}

// Stop 停止定时器并关闭面板。
func (p *TrayQuotaPanel) Stop() {
	p.stopOnce.Do(func() {
		p.mu.Lock()
		if p.ticker != nil {
			p.ticker.Stop()
		}
		if p.quotaReloadTimer != nil {
			p.quotaReloadTimer.Stop()
			p.quotaReloadTimer = nil
		}
		close(p.stopCh)
		p.mu.Unlock()
		if p.stopQuotaWatch != nil {
			p.stopQuotaWatch()
		}
	})
	p.Close()
}

// Toggle 打开或关闭面板：面板开着就关，关着就用 NewFlyout 打开。
// 打开时先显示缓存数据，如果缓存超过 1 分钟或为空就调用 Refresh(false)；
// 若当前包含 agy 区块，同时异步触发 AgyRefreshRecentQuota（只刷近期用过的账号）并在完成后重拉数据。
func (p *TrayQuotaPanel) Toggle() {
	trayPanelRunOnMain(func() {
		p.mu.Lock()
		if p.panel != nil && !p.panel.IsDestroyed() {
			panel := p.panel
			p.panel = nil
			p.mu.Unlock()
			panel.Close()
			return
		}
		p.mu.Unlock()

		var panel trayFlyoutWindow
		// shortcut: mygo 的 Popover 模式在 macOS 上不监听应用外点击，故用普通 Focusable 浮窗；mygo 修复后可改回 Popover。
		panel = trayPanelNewFlyout(mygo.FlyoutOptions{
			Tray:         p.opts.Tray,
			Placement:    mygo.PlacementBottom,
			Gap:          4,
			Width:        trayQuotaPanelWidth,
			Height:       480,
			MaxHeight:    480,
			Focusable:    true,
			Shadow:       true,
			Vibrancy:     mygo.VibrancyPopover,
			CornerRadius: int(RadiusLG),
			Content:      ui.View(p.renderView),
		}, func() {
			p.mu.Lock()
			if p.panel == panel {
				p.panel = nil
			}
			p.mu.Unlock()
		})

		p.mu.Lock()
		p.panel = panel
		now := time.Now()
		needsRefresh := len(p.groups) == 0 || p.refreshedAt.IsZero() || now.Sub(p.refreshedAt) > time.Minute
		hasAgy := trayQuotaGroupsHaveAgy(p.groups)
		p.mu.Unlock()

		if needsRefresh {
			p.Refresh(false)
		}
		if hasAgy {
			p.refreshAgyOnOpen()
		}
	})
}

// Close 关闭面板。
func (p *TrayQuotaPanel) Close() {
	p.mu.Lock()
	panel := p.panel
	p.panel = nil
	p.mu.Unlock()

	if panel == nil {
		return
	}
	trayPanelRunOnMain(func() {
		if !panel.IsDestroyed() {
			panel.Close()
		}
	})
}

func (p *TrayQuotaPanel) invalidatePanel() {
	trayPanelRunOnMain(p.publishPanel)
}

func trayQuotaGroupEqual(a, b TrayQuotaGroup) bool {
	return a.Provider == b.Provider &&
		a.Title == b.Title &&
		a.Err == b.Err &&
		providerQuotaWindowsEqual(a.Windows, b.Windows)
}

func trayQuotaGroupsEqual(a, b []TrayQuotaGroup) bool {
	return slices.EqualFunc(a, b, trayQuotaGroupEqual)
}

func cloneTrayQuotaGroups(groups []TrayQuotaGroup) []TrayQuotaGroup {
	if groups == nil {
		return nil
	}
	out := make([]TrayQuotaGroup, len(groups))
	for i, g := range groups {
		g.Windows = slices.Clone(g.Windows)
		out[i] = g
	}
	return out
}

// publishPanel runs on the main thread after quota state has been updated.
func (p *TrayQuotaPanel) publishPanel() {
	if p.isStopped() {
		return
	}
	p.mu.Lock()
	dataChanged := p.lastErr != p.publishedErr || !trayQuotaGroupsEqual(p.groups, p.publishedGroups)
	if dataChanged {
		p.publishedGroups = cloneTrayQuotaGroups(p.groups)
		p.publishedErr = p.lastErr
	}
	loading := p.loading
	panel := p.panel
	p.mu.Unlock()

	loadingChanged := p.loadingSignal != nil && p.loadingSignal.Peek() != loading
	if loadingChanged {
		p.loadingSignal.Set(loading)
	}
	if dataChanged {
		p.dataSignal.Set(p.dataSignal.Peek() + 1)
	}
	if (dataChanged || loadingChanged) && panel != nil && !panel.IsDestroyed() {
		panel.Invalidate()
	}
}

func trayQuotaGroupsHaveAgy(groups []TrayQuotaGroup) bool {
	for _, g := range groups {
		if strings.EqualFold(g.Provider, "agy") {
			return true
		}
	}
	return false
}

func (p *TrayQuotaPanel) isStopped() bool {
	select {
	case <-p.stopCh:
		return true
	default:
		return false
	}
}

// refreshAgyOnOpen 在打开包含 agy 的托盘面板时异步触发 AgyRefreshRecentQuota（只刷近期用过的账号），完成后强制重拉面板数据。
func (p *TrayQuotaPanel) refreshAgyOnOpen() {
	if p.opts.RefreshAgyQuota == nil || p.isStopped() {
		return
	}
	p.mu.Lock()
	if p.agyRefreshing || !trayQuotaGroupsHaveAgy(p.groups) {
		p.mu.Unlock()
		return
	}
	p.agyRefreshing = true
	p.mu.Unlock()

	p.invalidatePanel()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), trayAgyOpenRefreshTimeout)
		defer cancel()
		_ = p.opts.RefreshAgyQuota(ctx)

		p.mu.Lock()
		p.agyRefreshing = false
		p.mu.Unlock()

		p.invalidatePanel()
		if !p.isStopped() {
			p.Refresh(true)
		}
	}()
}

// Refresh 在后台读取额度，带 30 秒超时。读取期间的强制请求合并为一次补读。
func (p *TrayQuotaPanel) Refresh(force bool) {
	p.mu.Lock()
	if p.isStopped() {
		p.mu.Unlock()
		return
	}
	if !force {
		now := time.Now()
		if len(p.groups) > 0 && !p.refreshedAt.IsZero() && now.Sub(p.refreshedAt) <= time.Minute {
			p.mu.Unlock()
			return
		}
	}
	if p.loading {
		if force {
			p.pendingForceRefresh = true
		}
		p.mu.Unlock()
		return
	}
	p.loading = true
	p.mu.Unlock()

	p.invalidatePanel()

	go func() {
		defer func() {
			p.mu.Lock()
			p.loading = false
			rerun := p.pendingForceRefresh
			p.pendingForceRefresh = false
			p.mu.Unlock()

			p.invalidatePanel()
			if rerun && !p.isStopped() {
				p.Refresh(true)
			}
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		var groups []TrayQuotaGroup
		if p.opts.Fetch != nil {
			groups = p.opts.Fetch(ctx)
		}

		now := time.Now()
		p.mu.Lock()
		if p.isStopped() {
			p.mu.Unlock()
			return
		}
		p.mergeTrayQuotaFetch(groups, now)
		// 空结果且旧数据非空时 groups 还是上次的数据，摘要也按它计算。
		groups = p.groups
		p.mu.Unlock()

		summary := trayQuotaSummary(groups)

		trayPanelRunOnMain(func() {
			if p.isStopped() {
				return
			}
			if p.opts.OnSummary != nil {
				p.opts.OnSummary(summary)
			}
			p.publishPanel()
		})
	}()
}

const (
	trayQuotaPanelWidth          = 456
	trayQuotaFallbackSortMinutes = 100 * quotaMonthMinutes
)

// mergeTrayQuotaFetch 合并一次拉取结果：拿到空数据而手里已有旧数据时，保留旧数据与刷新时间，
// 记下「显示的是上次数据」；否则接受新数据与时间并清掉提示。调用方须持有 p.mu。
func (p *TrayQuotaPanel) mergeTrayQuotaFetch(groups []TrayQuotaGroup, now time.Time) {
	if len(groups) == 0 && len(p.groups) > 0 {
		p.lastErr = locale.T("miscQuotaStaleNote")
		return
	}
	p.groups = groups
	p.refreshedAt = now
	p.lastErr = ""
}

// trayQuotaWindowDrawsBar 判断额度窗口是否绘制进度条。
// Text、Balance（余额且用量为 0）、Unlimited 窗口不绘制额度条，也不参与托盘摘要百分比计算。
func trayQuotaWindowDrawsBar(w ProviderQuotaWindow) bool {
	if w.Text || w.Unlimited {
		return false
	}
	if w.Balance != nil && w.UsedPercent == 0 {
		return false
	}
	return true
}

func trayQuotaFallbackLabel(label string) string {
	clean := strings.TrimSpace(label)
	if strings.EqualFold(clean, "credits") {
		return locale.T("miscQuotaCreditsFallback")
	}
	return truncateRunes(clean, 8)
}

func localizeQuotaShortLabel(label string) string {
	switch label {
	case "日":
		return locale.T("miscQuotaDay")
	case "周":
		return locale.T("miscQuotaWeek")
	case "月":
		return locale.T("miscQuotaMonth")
	}
	return label
}

func formatTrayQuotaBalance(balance float64, unit string) string {
	val := strconv.FormatFloat(math.Round(balance*100)/100, 'f', -1, 64)
	unit = strings.TrimSpace(unit)
	if unit != "" {
		return locale.T("miscQuotaBalanceUnit", "val", val, "unit", unit)
	}
	return locale.T("miscQuotaBalance", "val", val)
}

// trayQuotaSummary 从各 Provider 额度组中提炼托盘摘要文字（如 "58%"）。
func trayQuotaSummary(groups []TrayQuotaGroup) string {
	var allWindows []ProviderQuotaWindow
	for _, g := range groups {
		if strings.TrimSpace(g.Err) != "" {
			continue
		}
		isAgy := strings.EqualFold(g.Provider, "agy")
		accGroups := groupQuotaWindowsByAccount(g.Windows)
		var groupMainWindows []ProviderQuotaWindow
		for _, acc := range accGroups {
			if acc.disabled {
				continue
			}
			for _, w := range acc.windows {
				if quotaWindowIsAuxiliary(w) {
					continue
				}
				if !trayQuotaWindowDrawsBar(w) {
					continue
				}
				if isAgy {
					if _, ok := agyQuotaStripWindowKey(w.Label); !ok {
						continue
					}
				}
				groupMainWindows = append(groupMainWindows, w)
			}
		}

		if len(groupMainWindows) == 0 {
			continue
		}

		var activeWindows []ProviderQuotaWindow
		for _, w := range groupMainWindows {
			if w.Active && w.Source != "magpie" {
				activeWindows = append(activeWindows, w)
			}
		}
		if len(activeWindows) > 0 {
			allWindows = append(allWindows, activeWindows...)
		} else {
			allWindows = append(allWindows, groupMainWindows...)
		}
	}

	if len(allWindows) == 0 {
		return ""
	}

	maxUsed := allWindows[0].UsedPercent
	for _, w := range allWindows[1:] {
		if w.UsedPercent > maxUsed {
			maxUsed = w.UsedPercent
		}
	}

	clamped := math.Max(0, math.Min(100, maxUsed))
	return fmt.Sprintf("%d%%", int(math.Round(clamped)))
}

type trayQuotaPanelModel struct {
	UpdatedText string
	IsStale     bool
	Loading     bool
	Groups      []trayQuotaGroupModel
	// StaleNote 非空时在内容上方用次要文字提示：当前展示的是上次刷新的数据。
	StaleNote string
}

type trayQuotaColumn struct {
	ShortLabel  string
	sortMinutes int
}

type trayQuotaNoReadingItem struct {
	Account string
	Label   string
	Value   string
}

type trayQuotaGroupModel struct {
	Provider string
	IconID   string
	Title    string
	// Plan 是该供应商的套餐名；多账号时不展示，避免把不同账号的套餐混在一起。
	Plan         string
	HeadText     string
	HeadWarn     bool
	MultiAccount bool
	HasErr       bool
	ErrText      string
	ErrFull      string
	Columns      []trayQuotaColumn
	NoReadings   []trayQuotaNoReadingItem
	Accounts     []trayQuotaAccountModel
}

type trayQuotaAccountModel struct {
	Account      string
	DisplayName  string
	RefreshState string
	// Plan 是该账号的套餐名（取组内第一个非空 Plan）。
	Plan     string
	IsActive bool
	// IsRecent 表示这是 Magpie 记录的、该 provider 最近应答过请求的账号。
	// 托盘没有会话上下文，只能说明「最近使用」，不代表当前会话在用。
	IsRecent bool
	// HeadText 是该账号的头部文案，多账号时显示在账号名行右侧。
	HeadText string
	// HeadWarn 表示 HeadText 是提前用尽提示（需要警示色）。
	HeadWarn bool
	// CompactStatus 是紧凑表格右侧状态列词（如「周四用尽」「周 80%」「4h59m 重置」）。
	CompactStatus string
	// HoverDetail 是悬停或聚焦该账号行时展示的完整重置/用尽详情文案。
	HoverDetail string
	statusTone  quotaStatusTone
	hoverLeft   string
	hoverRight  string
	hoverTone   quotaStatusTone
	Windows     []trayQuotaWindowModel
}

// trayQuotaAccountDisplayName 去掉账号名里与提供方重名的前缀，例如 "codex · a@b.c" 只保留 "a@b.c"。
// 前缀与 Provider、IconID 或 Title 大小写不敏感地相等时才去掉；为空时回退到『默认账号』。
func trayQuotaAccountDisplayName(name, provider, iconID, title string) string {
	trimmed := strings.TrimSpace(name)
	if before, after, ok := strings.Cut(trimmed, " · "); ok {
		prefix := strings.TrimSpace(before)
		named := prefix != "" && (strings.EqualFold(prefix, provider) ||
			strings.EqualFold(prefix, iconID) ||
			strings.EqualFold(prefix, title))
		if named {
			trimmed = strings.TrimSpace(after)
		}
	}
	if trimmed == "" {
		return locale.T("miscQuotaDefaultAccount")
	}
	return trimmed
}

type trayQuotaWindowModel struct {
	ShortLabel     string
	UsedPercent    float64
	RightText      string
	ResetDayText   string
	CompactStatus  string
	HoverDetail    string
	IsEarlyRunOut  bool
	Wide           bool
	Tooltip        string
	resetsAt       time.Time
	sortMinutes    int
	statusTone     quotaStatusTone
	statusPriority int
	hoverLeft      string
	hoverRight     string
	hoverTone      quotaStatusTone
	// elapsedRatio/hasElapsed 是时间已过比例及其是否可信；paceKnown 表示配速可判定。
	elapsedRatio float64
	hasElapsed   bool
	paceKnown    bool

	NoBar       bool
	Text        bool
	Unlimited   bool
	BalanceText string
	Display     string
}

// deriveTrayQuotaColumns 从组内各账号的画条窗口提取表头列集合（最多保留 2 列，按出现频次与周期短优先排序，最终按周期从短到长排列）。
func deriveTrayQuotaColumns(accounts []trayQuotaAccountModel) []trayQuotaColumn {
	type colStat struct {
		label       string
		sortMinutes int
		count       int
	}
	byLabel := make(map[string]*colStat)
	var stats []*colStat
	for _, acc := range accounts {
		seenInAcc := make(map[string]bool)
		for _, win := range acc.Windows {
			if win.NoBar || win.ShortLabel == "" {
				continue
			}
			st, ok := byLabel[win.ShortLabel]
			if !ok {
				st = &colStat{label: win.ShortLabel, sortMinutes: win.sortMinutes}
				byLabel[win.ShortLabel] = st
				stats = append(stats, st)
			} else if win.sortMinutes < st.sortMinutes {
				st.sortMinutes = win.sortMinutes
			}
			if !seenInAcc[win.ShortLabel] {
				seenInAcc[win.ShortLabel] = true
				st.count++
			}
		}
	}
	if len(stats) == 0 {
		return nil
	}
	slices.SortStableFunc(stats, func(a, b *colStat) int {
		if a.count != b.count {
			return b.count - a.count
		}
		return a.sortMinutes - b.sortMinutes
	})
	if len(stats) > 2 {
		stats = stats[:2]
	}
	slices.SortStableFunc(stats, func(a, b *colStat) int {
		return a.sortMinutes - b.sortMinutes
	})
	cols := make([]trayQuotaColumn, len(stats))
	for i, st := range stats {
		cols[i] = trayQuotaColumn{ShortLabel: st.label, sortMinutes: st.sortMinutes}
	}
	return cols
}

// trayQuotaLabeledText 为文案添加非空窗口标签。
func trayQuotaLabeledText(label, text string) string {
	label = strings.TrimSpace(label)
	if label == "" {
		return text
	}
	return label + ": " + text
}

// trayQuotaHead 汇总账号窗口的带标签倒计时文案。
// 第一个提前用尽提示优先并返回 warn=true；否则取晚于 now 的最早重置窗口。
func trayQuotaHead(windows []trayQuotaWindowModel, now time.Time) (text string, warn bool) {
	var earliest trayQuotaWindowModel
	for _, win := range windows {
		if win.IsEarlyRunOut {
			return trayQuotaLabeledText(win.ShortLabel, win.RightText), true
		}
		if !win.resetsAt.IsZero() && win.resetsAt.After(now) {
			if earliest.resetsAt.IsZero() || win.resetsAt.Before(earliest.resetsAt) {
				earliest = win
			}
		}
	}
	if !earliest.resetsAt.IsZero() {
		return trayQuotaLabeledText(earliest.ShortLabel, formatLimitReset(now, earliest.resetsAt)), false
	}
	return "", false
}

// buildTrayQuotaModel 将快照转换为行模型（纯函数，方便独立测试）。
func buildTrayQuotaModel(groups []TrayQuotaGroup, refreshedAt, now time.Time, loading bool) trayQuotaPanelModel {
	m := trayQuotaPanelModel{
		Loading: loading,
	}

	if !refreshedAt.IsZero() && !now.IsZero() {
		diff := now.Sub(refreshedAt)
		if diff > usageStaleAfter {
			m.IsStale = true
		}
		m.UpdatedText = locale.T("miscQuotaUpdatedAt", "time", formatRelativeTimeAt(refreshedAt, now))
	}

	for _, g := range groups {
		iconID := g.Provider
		if after, ok := strings.CutPrefix(g.Provider, "magpie:"); ok {
			iconID = after
		}
		gm := trayQuotaGroupModel{
			Provider: g.Provider,
			IconID:   iconID,
			Title:    g.Title,
		}

		if rawErr := strings.TrimSpace(g.Err); rawErr != "" {
			gm.HasErr = true
			gm.ErrFull = rawErr
			if isUsageAuthError(g.Err) {
				gm.ErrText = locale.T("miscQuotaReauthNeeded")
			} else {
				gm.ErrText = truncateRunes(rawErr, 24)
			}
			m.Groups = append(m.Groups, gm)
			continue
		}

		accGroups := groupQuotaWindowsByAccount(g.Windows)
		for _, acc := range accGroups {
			if acc.disabled {
				continue
			}
			cleanDisplayName := trayQuotaAccountDisplayName(acc.account, g.Provider, iconID, g.Title)
			am := trayQuotaAccountModel{
				Account:      acc.account,
				DisplayName:  cleanDisplayName,
				RefreshState: acc.refreshState,
				Plan:         quotaGroupPlan(acc.windows),
			}
			if acc.active && !quotaWindowsFromMagpie(acc.windows) {
				am.IsActive = true
			}
			// Magpie 卡片没有 Active 标记，账号组里任一窗口的 Last 表示最近应答过请求。
			if quotaWindowsFromMagpie(acc.windows) {
				for _, w := range acc.windows {
					if w.Last {
						am.IsRecent = true
						break
					}
				}
			}
			if am.IsRecent {
				am.DisplayName += locale.T("miscQuotaRecentSuffix")
			}

			var accNoReadings []trayQuotaNoReadingItem
			isAgy := strings.EqualFold(g.Provider, "agy")
			for _, w := range acc.windows {
				if quotaWindowIsAuxiliary(w) {
					continue
				}
				if isAgy {
					if _, ok := agyQuotaStripWindowKey(w.Label); !ok {
						continue
					}
				}
				if quotaWindowHasNoReading(w) {
					val := strings.TrimSpace(w.Display)
					if val == "" {
						val = "Unknown"
					}
					nr := trayQuotaNoReadingItem{
						Account: cleanDisplayName,
						Label:   strings.TrimSpace(w.Label),
						Value:   val,
					}
					accNoReadings = append(accNoReadings, nr)
					gm.NoReadings = append(gm.NoReadings, nr)
					continue
				}

				var shortLabel string
				var sortMinutes int
				if isAgy {
					key, _ := agyQuotaStripWindowKey(w.Label)
					switch key {
					case "5h":
						sortMinutes = 5 * quotaHourMinutes
					case "周":
						sortMinutes = quotaWeekMinutes
					}
					shortLabel = localizeQuotaShortLabel(key)
				} else {
					key, minutes, ok := quotaStripWindowKey(w)
					if ok {
						shortLabel = localizeQuotaShortLabel(key)
						sortMinutes = minutes
					} else {
						shortLabel = localizeQuotaShortLabel(trayQuotaFallbackLabel(w.Label))
						sortMinutes = trayQuotaFallbackSortMinutes
					}
				}

				isWeek := sortMinutes == quotaWeekMinutes
				state, runOutAt := quotaPace(now, w)
				rightText := quotaPaceRunOutText(now, runOutAt, w.ResetsAt, state, isWeek)
				elapsedRatio, hasElapsed := quotaElapsedRatio(now, w)
				isEarly := false
				if rightText != "" {
					isEarly = true
				} else {
					rightText = formatLimitReset(now, w.ResetsAt)
				}
				resetDayText := ""
				if isWeek && !w.ResetsAt.IsZero() {
					resetDayText = quotaResetDayLabel(now, w.ResetsAt)
				}

				compactStatus, statusTone, statusPriority := quotaWindowCompactStatus(now, w, shortLabel, sortMinutes)
				hoverLeft, hoverRight, hoverTone := quotaWindowHoverDetail(now, w, shortLabel, sortMinutes)
				hoverDetail := hoverLeft
				if hoverLeft != "" && hoverRight != "" {
					hoverDetail = hoverLeft + " · " + hoverRight
				} else if hoverRight != "" {
					hoverDetail = hoverRight
				}

				winModel := trayQuotaWindowModel{
					ShortLabel:     shortLabel,
					UsedPercent:    w.UsedPercent,
					RightText:      rightText,
					ResetDayText:   resetDayText,
					CompactStatus:  compactStatus,
					HoverDetail:    hoverDetail,
					IsEarlyRunOut:  isEarly,
					resetsAt:       w.ResetsAt,
					sortMinutes:    sortMinutes,
					statusTone:     statusTone,
					statusPriority: statusPriority,
					hoverLeft:      hoverLeft,
					hoverRight:     hoverRight,
					hoverTone:      hoverTone,
					elapsedRatio:   elapsedRatio,
					hasElapsed:     hasElapsed,
					paceKnown:      state != paceStateUnknown,
				}
				switch {
				case w.Text:
					winModel.NoBar = true
					winModel.Text = true
					winModel.Display = truncateRunes(strings.TrimSpace(w.Display), 24)
				case w.Balance != nil && w.UsedPercent == 0:
					winModel.NoBar = true
					winModel.BalanceText = truncateRunes(formatTrayQuotaBalance(*w.Balance, w.Unit), 24)
				case w.Unlimited:
					winModel.NoBar = true
					winModel.Unlimited = true
				default:
					if d := strings.TrimSpace(w.Display); d != "" {
						winModel.Display = truncateRunes(d, 32)
					}
				}
				winModel.Wide = winModel.NoBar || winModel.Display != ""

				resetText := formatLimitReset(now, w.ResetsAt)
				var tipParts []string
				if winModel.ShortLabel != "" {
					tipParts = append(tipParts, winModel.ShortLabel)
				}
				if resetText != "" {
					tipParts = append(tipParts, resetText)
				}
				if winModel.IsEarlyRunOut && winModel.RightText != "" {
					tipParts = append(tipParts, winModel.RightText)
				}
				winModel.Tooltip = strings.Join(tipParts, " · ")

				am.Windows = append(am.Windows, winModel)
			}

			slices.SortStableFunc(am.Windows, func(a, b trayQuotaWindowModel) int {
				return a.sortMinutes - b.sortMinutes
			})

			am.HeadText, am.HeadWarn = trayQuotaHead(am.Windows, now)
			am.CompactStatus, am.statusTone, am.hoverLeft, am.hoverRight, am.HoverDetail, am.hoverTone = quotaAccountCompactAndDetail(now, am.Windows, accNoReadings)

			gm.Accounts = append(gm.Accounts, am)
		}

		if len(accGroups) > 0 && len(gm.Accounts) == 0 {
			continue
		}

		gm.MultiAccount = len(gm.Accounts) > 1
		if !gm.MultiAccount && len(gm.Accounts) == 1 {
			gm.Plan = gm.Accounts[0].Plan
		}
		gm.Columns = deriveTrayQuotaColumns(gm.Accounts)

		// 多账号时倒计时按账号分别显示，组头部不再汇总。
		if !gm.MultiAccount {
			for _, am := range gm.Accounts {
				gm.HeadText = am.HeadText
				gm.HeadWarn = am.HeadWarn
				break
			}
		}

		m.Groups = append(m.Groups, gm)
	}

	return m
}

func (p *TrayQuotaPanel) renderView() {
	applyAppTheme()
	c := ui.Current()
	c.Root().Style(s.Background(func() s.Color { return trayPanelRootBackground(runtime.GOOS) }))
	render := func() {
		p.dataSignal.Get()
		p.mu.Lock()
		groups := make([]TrayQuotaGroup, len(p.groups))
		copy(groups, p.groups)
		refreshedAt := p.refreshedAt
		loading := p.loading
		lastErr := p.lastErr
		p.mu.Unlock()

		now := time.Now()
		m := buildTrayQuotaModel(groups, refreshedAt, now, loading)
		m.StaleNote = lastErr
		p.renderModelView(m)
	}
	ui.Dynamic(render)
}

func trayPanelRootBackground(goos string) s.Color {
	if goos == "darwin" {
		return s.Transparent
	}
	return ThemeSurface()
}

func renderTrayQuotaRefreshSpin() {
	color := ThemeSecondaryText()
	iconStyle := s.Of(s.Width(IconSM), s.Height(IconSM))
	if reduceMotion() {
		ui.Icon(IconRefreshCw()).Style(iconStyle, s.TextColor(color))
		return
	}
	c := ui.Current()
	var spin ui.Element
	spin = ui.Box().Key("tray-quota-refresh-spin").Style(iconStyle).Draw(func(p *ui.Painter, r ui.Rect) {
		const period = 900
		angle := float32(p.Now().UnixMilli()%period) / float32(period) * 360
		p.Transform(ui.Rotation(angle).Around(r.X+r.W/2, r.Y+r.H/2), func() {
			p.Icon(IconRefreshCw(), r, color)
		})
		if !p.ReduceMotion() {
			requestMotionRepaint(c, spin, 30)
		}
	})
	ui.OnCleanup(func() {
		cancelMotionRepaint(c, spin)
	})
}

func (p *TrayQuotaPanel) renderModelView(m trayQuotaPanelModel) {
	ui.Column().Key("tray-quota-panel-root").
		Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(Space4, 0), s.Gap(Space3)).
		Children(func() {
			// 顶部：标题『额度』，右侧更新时间与纯图标刷新按钮
			ui.Row().Key("tray-quota-header").
				Style(s.Width(s.Fill), s.Padding(0, Space4), s.Align(s.Center), s.Gap(Space2)).
				Children(func() {
					ui.Text(locale.T("miscQuotaTitle")).
						Style(s.FontSize(uiFontBind(TypeBody)), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))

					ui.Spacer()

					if m.UpdatedText != "" {
						textColor := ThemeSecondaryText()
						if m.IsStale {
							textColor = ThemeWarning()
						}
						ui.Text(m.UpdatedText).
							Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(textColor))
					}

					renderRefreshBtn := func(isLoading bool) {
						refreshLabel := locale.T("miscQuotaRefresh")
						if isLoading {
							ui.ButtonBase().Key("tray-quota-refresh-btn").
								Style(s.Width(Space7), s.Height(Space7), s.Radius(RadiusSM), s.Align(s.Center), s.Justify(s.Center)).
								Disabled(true).
								Label(refreshLabel).
								Tooltip(locale.T("miscQuotaRefreshing")).
								Children(func() {
									renderTrayQuotaRefreshSpin()
								})
						} else {
							IconButton(IconButtonProps{
								Key:     "tray-quota-refresh-btn",
								Icon:    IconRefreshCw(),
								Label:   refreshLabel,
								Tooltip: locale.T("miscQuotaRefreshTooltip"),
								Size:    Space7,
								Variant: ButtonGhost,
								OnClick: func() {
									p.Refresh(true)
								},
							})
						}
					}
					if p.loadingSignal != nil {
						ui.Dynamic(func() {
							renderRefreshBtn(p.loadingSignal.Get())
						})
					} else {
						renderRefreshBtn(m.Loading)
					}
				})

			// 顶部与列表的分隔线
			ui.Row().Key("tray-quota-header-divider-wrap").
				Style(s.Width(s.Fill), s.Padding(0, Space4)).
				Children(func() {
					ui.Row().Key("tray-quota-header-divider").
						Style(s.Width(s.Fill), s.Height(Hairline), s.Background(s.Palette.BorderStrong))
				})

			// 上次刷新失败时保留旧数据，这里用次要文字提示数据不是最新的
			if m.StaleNote != "" {
				ui.Text(m.StaleNote).
					Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(s.Palette.TextMuted), s.Padding(0, Space4))
			}

			// 内容区域（超高滚动）
			ui.ScrollView().Key("tray-quota-scroll").
				Style(s.Grow(1), s.Width(s.Fill)).
				Children(func() {
					if len(m.Groups) == 0 {
						ui.Row().Key("tray-quota-empty").
							Style(s.Width(s.Fill), s.Padding(Space8, Space4), s.Align(s.Center)).
							Children(func() {
								ui.Spacer()
								ui.Text(locale.T("miscQuotaEmpty")).
									Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted))
								ui.Spacer()
							})
						return
					}

					renderQuotaGroupList("tray-quota-", m.Groups, quotaGroupListOptions{})
				})

			// 底部与列表的分隔线
			ui.Row().Key("tray-quota-footer-divider-wrap").
				Style(s.Width(s.Fill), s.Padding(0, Space4)).
				Children(func() {
					ui.Row().Key("tray-quota-footer-divider").
						Style(s.Width(s.Fill), s.Height(Hairline), s.Background(s.Palette.BorderStrong))
				})

			// 底部操作按钮
			ui.Row().Key("tray-quota-footer").
				Style(s.Width(s.Fill), s.Padding(0, Space4), s.Align(s.Center)).
				Children(func() {
					showLabel := locale.T("miscQuotaShowWindow")
					Button(ButtonOpts{
						Key:     "tray-quota-btn-show-window",
						Text:    showLabel,
						Label:   showLabel,
						Size:    ControlSM,
						Variant: ButtonGhost,
						OnClick: func() {
							p.Close()
							if p.opts.OnShowWindow != nil {
								p.opts.OnShowWindow()
							}
						},
					})

					ui.Spacer()

					quitLabel := locale.T("miscQuotaQuit")
					Button(ButtonOpts{
						Key:     "tray-quota-btn-quit",
						Text:    quitLabel,
						Label:   quitLabel,
						Size:    ControlSM,
						Variant: ButtonGhost,
						OnClick: func() {
							if p.opts.OnQuit != nil {
								p.opts.OnQuit()
							}
						},
					})
				})
		})
}
