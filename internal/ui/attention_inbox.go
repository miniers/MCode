package mcodeui

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// attentionInboxLimit 是收件箱列表一次加载的最大条数；取满时浮层底部提示只显示最近若干条。
const attentionInboxLimit = 100

const (
	// attentionInboxMinWidth 是收件箱浮层卡片的最小宽度。
	attentionInboxMinWidth float32 = 360
	// attentionInboxMaxWidth 是收件箱浮层卡片的最大宽度。
	attentionInboxMaxWidth float32 = 400
)

// attentionInboxRefreshInterval 是订阅回调触发的刷新节流间隔：事件密集时每秒最多重新拉取一次。
var attentionInboxRefreshInterval = time.Second

// attentionInboxPopoverMaxHeight 是浮层内列表的最大高度，超出后在浮层内滚动。
const attentionInboxPopoverMaxHeight float32 = 360

// attentionInboxEmptyText 是列表为空时的简短空态文案。
const attentionInboxEmptyText = "没有待处理"

// attentionInboxKindGroup 是收件箱的一个分组：切片顺序就是浮层里的展示顺序，标题复用 attentionKindTitle。
type attentionInboxKindGroup struct {
	kind string // 对应 AttentionItem.Kind
}

// attentionInboxGroups 是收件箱的分组顺序：会话相关分组在前，看板、自动化、bee 在后。
var attentionInboxGroups = []attentionInboxKindGroup{
	{kind: "thread_stalled"},
	{kind: "thread_failed"},
	{kind: "thread_quota"},
	{kind: "thread_approval"},
	{kind: "thread_land_conflict"},
	{kind: "kanban_failed"},
	{kind: "kanban_needs_approval"},
	{kind: "kanban_review"},
	{kind: "merge_review_pending"},
	{kind: "design_awaiting_finalize"},
	{kind: "kanban_plan_failed"},
	{kind: "automation_failed"},
	{kind: "automation_finished"},
	{kind: "bee_failed"},
	{kind: "thread_no_progress"},
}

// attentionInboxOtherKind 是未登记 Kind 的归组键，保证后端新增类型的事件不会从列表里消失。
const attentionInboxOtherKind = "__other__"

// attentionInboxKnownKinds 是已登记分组的 Kind 集合，供 groupAttentionItems 判断是否需要归入「其他」。
var attentionInboxKnownKinds = func() map[string]bool {
	m := make(map[string]bool, len(attentionInboxGroups))
	for _, g := range attentionInboxGroups {
		m[g.kind] = true
	}
	return m
}()

// attentionInboxState 维护侧栏「待处理」入口的数量、列表、浮层开合与订阅，按 chatState 附加。
// open 只由 UI 线程读写；列表字段由 mu 保护，后台 goroutine 也会写。
type attentionInboxState struct {
	open *ui.Signal[bool]
	view *ui.Signal[attentionInboxView]

	mu        sync.Mutex
	count     int
	items     []AttentionItem
	loaded    bool
	loading   bool
	fetchedAt time.Time
	pending   bool
	retry     *time.Timer
	resolving map[string]bool
	// err 是「标记已处理」失败后写在浮层顶部的那句话；下一次成功标记或成功拉取列表时清掉。
	err       string
	watching  bool
	watchFor  Client
	watchStop func()
}

type attentionInboxView struct {
	items  []AttentionItem
	loaded bool
	count  int
	err    string
}

func (st *attentionInboxState) openSignal() *ui.Signal[bool] {
	if st.open == nil {
		st.open = ui.NewSignal(false)
	}
	return st.open
}

// viewLocked copies the list because optimistic removal reuses the backing array.
func (st *attentionInboxState) viewLocked() attentionInboxView {
	return attentionInboxView{slices.Clone(st.items), st.loaded, st.count, st.err}
}

func (st *attentionInboxState) viewSignal() *ui.Signal[attentionInboxView] {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.view == nil {
		st.view = ui.NewSignalFunc(st.viewLocked(), func(a, b attentionInboxView) bool {
			return a.loaded == b.loaded && a.count == b.count && a.err == b.err && slices.Equal(a.items, b.items)
		})
	}
	return st.view
}

func (st *attentionInboxState) publish(s *chatState) {
	st.mu.Lock()
	sig := st.view
	st.mu.Unlock()
	if sig == nil {
		return
	}
	// Capture the latest state at delivery so an older callback cannot revert the list.
	postFileManagerUI(s, nil, func() {
		st.mu.Lock()
		view := st.viewLocked()
		st.mu.Unlock()
		sig.Set(view)
	})
}

// attentionClient 返回实现了收件箱接口的客户端；旧客户端或测试替身返回 false。
func (s *chatState) attentionClient() (AttentionClient, bool) {
	if s == nil || s.client == nil {
		return nil, false
	}
	c, ok := s.client.(AttentionClient)
	return c, ok
}

// getAttentionInboxState 返回 chatState 对应的收件箱状态，首次访问时创建。
func getAttentionInboxState(s *chatState) *attentionInboxState {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.attentionInbox == nil {
		s.attentionInbox = &attentionInboxState{}
	}
	return s.attentionInbox
}

// toggleAttentionInbox 切换侧栏「待处理」浮层的开合；快捷键「打开待处理收件箱」
// 与点击入口行走同一份 open 状态。客户端未实现 AttentionClient 时入口本来就不渲染，这里直接忽略。
func (s *chatState) toggleAttentionInbox() {
	if s == nil {
		return
	}
	if _, ok := s.attentionClient(); !ok {
		return
	}
	st := getAttentionInboxState(s)
	if st == nil {
		return
	}
	togglePopoverOpen(st.openSignal())
	s.invalidate()
}

// sameClientRef 判断两个客户端引用是否为同一实例：动态类型不可比较时按同一实例处理，
// 避免界面每帧重复注销并重建订阅。
func sameClientRef(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	ta, tb := reflect.TypeOf(a), reflect.TypeOf(b)
	if ta != tb {
		return false
	}
	if !ta.Comparable() {
		return true
	}
	return a == b
}

// refreshAttentionInbox 是渲染路径的刷新入口：只在需要时拉取，不会因为每帧调用而排队补拉。
func (s *chatState) refreshAttentionInbox() {
	s.loadAttentionInbox(false)
}

// refreshAttentionInboxFromWatch 是订阅回调的刷新入口：事件在加载途中到达时记一次待刷新，
// 避免节流或加载把变更丢掉。
func (s *chatState) refreshAttentionInboxFromWatch(refreshInterval time.Duration) {
	s.loadAttentionInboxWithInterval(true, refreshInterval)
}

// loadAttentionInbox 异步拉取未处理数量与列表，并通知界面重绘。
// 刷新按 attentionInboxRefreshInterval 节流：节流窗口内到达的请求记为待刷新，
// 窗口结束后由定时器补拉一次；queued 为 false 的渲染路径调用不会排队。
func (s *chatState) loadAttentionInbox(queued bool) {
	s.loadAttentionInboxWithInterval(queued, attentionInboxRefreshInterval)
}

// loadAttentionInboxWithInterval 使用调用前读取的节流间隔快照执行拉取，
// 避免后台 goroutine 或定时器与测试清理并发读写包级变量。
func (s *chatState) loadAttentionInboxWithInterval(queued bool, refreshInterval time.Duration) {
	client, ok := s.attentionClient()
	if !ok {
		return
	}
	st := getAttentionInboxState(s)
	if st == nil {
		return
	}

	st.mu.Lock()
	if st.loading {
		if queued {
			st.pending = true
		}
		st.mu.Unlock()
		return
	}
	if !st.fetchedAt.IsZero() {
		if wait := refreshInterval - time.Since(st.fetchedAt); wait > 0 {
			if queued {
				st.pending = true
				if st.retry == nil {
					st.retry = time.AfterFunc(wait, func() {
						st.mu.Lock()
						st.retry = nil
						pending := st.pending
						st.pending = false
						st.mu.Unlock()
						if pending {
							s.loadAttentionInboxWithInterval(true, refreshInterval)
						}
					})
				}
			}
			st.mu.Unlock()
			return
		}
	}
	st.pending = false
	st.loading = true
	st.mu.Unlock()

	go func() {
		ctx := context.Background()
		count, countErr := client.AttentionUnresolvedCount(ctx)
		items, listErr := client.ListAttention(ctx, attentionInboxLimit)

		st.mu.Lock()
		st.loading = false
		st.fetchedAt = time.Now()
		if countErr == nil {
			st.count = count
		}
		if listErr == nil {
			st.items = items
			st.loaded = true
			// 列表已经拿到，上一次标记失败的提示可以收了。
			st.err = ""
		} else {
			// 首次加载失败也要把错误交给浮层：loaded 仍为 false，浮层据此显示
			// 错误行与重试按钮，不能永远停在「加载中…」。
			st.err = locale.T("miscAttentionLoadErr", "err", listErr.Error())
		}
		pending := st.pending
		st.pending = false
		st.mu.Unlock()
		if c := s.uiContext(); c != nil {
			c.Post(func() {
				st.publish(s)
				s.invalidate()
			})
		}
		if pending {
			// 加载期间又来了变更：补拉一次，仍受节流窗口约束。
			s.loadAttentionInboxWithInterval(true, refreshInterval)
		}
	}()
}

// retryAttentionInbox 立刻重新拉取收件箱：跳过刷新节流窗口，供浮层「重试」按钮使用。
func retryAttentionInbox(s *chatState) {
	st := getAttentionInboxState(s)
	if st == nil {
		return
	}
	st.mu.Lock()
	st.fetchedAt = time.Time{}
	st.mu.Unlock()
	s.loadAttentionInbox(true)
}

// ensureAttentionWatch 建立收件箱变更订阅，只建立一次；客户端被替换时注销旧订阅再重建。
// 注销函数由 stopAttentionWatch 在关窗时调用。
func (s *chatState) ensureAttentionWatch() {
	client, ok := s.attentionClient()
	if !ok {
		return
	}
	st := getAttentionInboxState(s)
	if st == nil {
		return
	}

	st.mu.Lock()
	if st.watching && sameClientRef(st.watchFor, s.client) {
		st.mu.Unlock()
		return
	}
	old := st.watchStop
	st.watchStop = nil
	st.watching = true
	st.watchFor = s.client
	st.mu.Unlock()

	if old != nil {
		old()
	}

	refreshInterval := attentionInboxRefreshInterval
	stop := client.WatchAttention(func() {
		s.refreshAttentionInboxFromWatch(refreshInterval)
	})

	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		if stop != nil {
			stop()
		}
		return
	}

	st.mu.Lock()
	st.watchStop = stop
	st.mu.Unlock()
}

// stopAttentionWatch 注销收件箱订阅并停掉补拉定时器，关窗时调用。
func stopAttentionWatch(s *chatState) {
	if s == nil {
		return
	}
	s.mu.Lock()
	st := s.attentionInbox
	s.mu.Unlock()
	if st == nil {
		return
	}

	st.mu.Lock()
	stop := st.watchStop
	st.watchStop = nil
	st.watchFor = nil
	st.watching = false
	timer := st.retry
	st.retry = nil
	st.pending = false
	st.mu.Unlock()

	if timer != nil {
		timer.Stop()
	}
	if stop != nil {
		stop()
	}
}

// resolveAttentionItem 手动消解一条事件：本地先摘掉该条，后端成功后立即重新拉取数量与列表。
func (s *chatState) resolveAttentionItem(id string) {
	client, ok := s.attentionClient()
	if !ok || id == "" {
		return
	}
	st := getAttentionInboxState(s)
	if st == nil {
		return
	}

	st.mu.Lock()
	if st.resolving == nil {
		st.resolving = make(map[string]bool)
	}
	if st.resolving[id] {
		st.mu.Unlock()
		return
	}
	st.resolving[id] = true
	// 记住被摸掉的条目和它原来排第几：后端失败时要放回原位，而不是随便接到末尾。
	var removed AttentionItem
	removedAt := -1
	kept := st.items[:0]
	for _, item := range st.items {
		if item.ID == id && removedAt < 0 {
			removed = item
			removedAt = len(kept)
			continue
		}
		kept = append(kept, item)
	}
	st.items = kept
	if st.count > 0 {
		st.count--
	}
	st.err = ""
	st.mu.Unlock()
	st.publish(s)
	s.invalidate()

	refreshInterval := attentionInboxRefreshInterval
	go func() {
		defer func() {
			st.mu.Lock()
			delete(st.resolving, id)
			st.mu.Unlock()
		}()
		if err := client.ResolveAttention(context.Background(), id); err != nil {
			st.mu.Lock()
			// 失败就放回原处、计数加回，并在浮层顶部说一句：列表无声地少一条比报错更让人糊涂。
			if removedAt >= 0 {
				st.items = attentionInsertItem(st.items, removedAt, removed)
			}
			st.count++
			st.err = locale.T("miscAttentionResolveErr")
			st.mu.Unlock()
			st.publish(s)
			s.invalidate()
			return
		}
		// 清掉刷新时间点，绕过节流立即重新拉取。
		st.mu.Lock()
		st.fetchedAt = time.Time{}
		st.mu.Unlock()
		s.loadAttentionInboxWithInterval(true, refreshInterval)
	}()
}

// attentionInsertItem 把 item 插到 list 的 index 位置：标记失败时用它把条目放回原位。
// index 越界时接在末尾，这比丢掉条目好。
func attentionInsertItem(list []AttentionItem, index int, item AttentionItem) []AttentionItem {
	if index < 0 || index > len(list) {
		index = len(list)
	}
	list = append(list, AttentionItem{})
	copy(list[index+1:], list[index:])
	list[index] = item
	return list
}

// openAttentionItem 按事件所属对象跳转：会话直接切换，看板与自动化打开任务窗口。
// 跳转不自动标记已处理，用户处理完再手动点「标记已处理」。
func (s *chatState) openAttentionItem(item AttentionItem) {
	if st := getAttentionInboxState(s); st != nil {
		st.openSignal().Set(false)
	}
	switch item.SubjectType {
	case "steward_decision", "decision":
		s.openTasksWindowTarget(taskCenterTarget{
			Kind:      "decision",
			ID:        item.SubjectID,
			ProjectID: item.ProjectID,
			Title:     item.Title,
		})
	case "kanban_task":
		if item.SubjectID != "" {
			s.openTasksWindowTarget(taskCenterTarget{
				Kind:      "task",
				ID:        item.SubjectID,
				ProjectID: item.ProjectID,
				Title:     item.Title,
			})
		} else {
			s.openTasksWindow("tasks")
		}
	case "kanban_goal":
		if item.SubjectID != "" {
			s.openTasksWindowTarget(taskCenterTarget{
				Kind:      "goal",
				ID:        item.SubjectID,
				ProjectID: item.ProjectID,
				Title:     item.Title,
			})
		} else {
			s.openTasksWindow("tasks")
		}
	case "automation_run":
		if item.SubjectID != "" {
			s.openTasksWindowTarget(taskCenterTarget{
				Kind:      "automation_run",
				ID:        item.SubjectID,
				ProjectID: item.ProjectID,
				Title:     item.Title,
			})
		} else if item.ThreadID != "" {
			s.revealThread(item.ThreadID)
		} else {
			s.openTasksWindow("automations")
		}
	case "automation":
		if item.SubjectID != "" {
			s.openTasksWindowTarget(taskCenterTarget{
				Kind:      "automation",
				ID:        item.SubjectID,
				ProjectID: item.ProjectID,
				Title:     item.Title,
			})
		} else {
			s.openTasksWindow("automations")
		}
	default:
		// thread、bee 以及任何带会话 ID 的事件都跳到对应会话。
		if item.ThreadID != "" {
			s.revealThread(item.ThreadID)
		}
	}
	s.invalidate()
}

// groupAttentionItems 按 Kind 归组，未登记的 Kind 归入 attentionInboxOtherKind。
func groupAttentionItems(items []AttentionItem) map[string][]AttentionItem {
	groups := make(map[string][]AttentionItem, len(attentionInboxGroups))
	for _, item := range items {
		kind := item.Kind
		if !attentionInboxKnownKinds[kind] {
			kind = attentionInboxOtherKind
		}
		groups[kind] = append(groups[kind], item)
	}
	return groups
}

// attentionKindIsInformational 判断事件类型是否仅为结果通知（非阻塞，不计入角标数字）。
func attentionKindIsInformational(kind string) bool {
	return kind == "automation_finished"
}

// attentionBadgeCounts 统计收件箱中阻塞待办与仅结果通知的数量。
// 尚未拉回列表详情时回落为 (rawCount, 0)，保持仅返回计数时的兼容性。
func attentionBadgeCounts(items []AttentionItem, loaded bool, rawCount int) (actionable int, infoOnly int) {
	if !loaded {
		return rawCount, 0
	}
	for _, item := range items {
		if attentionKindIsInformational(item.Kind) {
			infoOnly++
		} else {
			actionable++
		}
	}
	return actionable, infoOnly
}

// attentionKindMark 返回事件类型对应的几何状态符号与语义色调，避免仅靠颜色区分状态。
func attentionKindMark(kind string) (symbol string, tone Tone) {
	switch kind {
	case "thread_failed", "kanban_failed", "kanban_plan_failed", "automation_failed", "bee_failed":
		return "▲", ToneDanger
	case "thread_stalled", "thread_quota":
		return "▲", ToneWarning
	case "merge_review_pending", "design_awaiting_finalize", "thread_land_conflict":
		return "●", ToneWarning
	case "automation_finished":
		return "○", ToneNeutral
	default:
		return "●", ToneAccent
	}
}

func attentionToneColor(tone Tone) style.Color {
	switch tone {
	case ToneDanger:
		return style.Palette.Danger
	case ToneWarning:
		return style.Palette.Warning
	case ToneAccent:
		return style.Palette.Accent
	default:
		return style.Palette.TextMuted
	}
}

func renderAttentionKindMark(kind string) {
	symbol, tone := attentionKindMark(kind)
	ui.Text(symbol).
		Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(attentionToneColor(tone)), style.Width(IconSM), style.TextAlign(style.Center), style.SingleLine(true), style.NoShrink(true))
}

func attentionInboxShortcutLabel() string {
	if mods, key, ok := shortcutBindingFor("open-attention-inbox"); ok {
		if s := formatShortcutKeys(mods, key); s != "" {
			return s
		}
	}
	return "⇧⌘I"
}

// renderAttentionCountBadge 渲染数量胶囊，label 是徽标的可访问性标签；count <= 0 时不渲染。
// 返回徽标元素，调用方可以再给它挂点击（总管段里的徽标就是弹浮层的按钮）。
func renderAttentionCountBadge(key, label string, count int) ui.Element {
	if count <= 0 {
		return ui.Element{}
	}
	label = strings.Replace(label, "待处理", "待你处理", 1)
	return Badge(key, strconv.Itoa(count), ToneAccent).Label(label)
}

// renderAttentionInboxEntry 渲染侧栏「待处理」固定入口行：图标、文字与未处理数量胶囊，
// 点击展开按类型分组的列表浮层。客户端未实现 AttentionClient 时整行不渲染。
func renderAttentionInboxEntry(s *chatState) {
	if _, ok := s.attentionClient(); !ok {
		return
	}
	c := ui.Current()
	s.bindUIContext(c)
	// 首次渲染拉取数量与列表并建立订阅；后续帧由节流挡住重复请求。
	s.refreshAttentionInbox()
	s.ensureAttentionWatch()

	st := getAttentionInboxState(s)
	if st == nil {
		return
	}
	openSig := st.openSignal()
	view := st.viewSignal()
	hoverSig := ui.NewSignal(false)
	type badgeCounts struct{ act, info int }
	badge := ui.NewMemo(func() badgeCounts {
		v := view.Get()
		act, info := attentionBadgeCounts(v.items, v.loaded, v.count)
		return badgeCounts{act, info}
	})
	var row ui.Element
	row = ui.Row().Key("sidebar-attention-inbox").
		OnHover(func(in bool) { hoverSig.Set(in) }).
		Style(
			style.MinHeight(HeightThreadRow),
			style.Padding(Space1, ListInset, Space1, ListInset),
			style.Margin(Space0, ListInset, 0, ListInset),
			style.Gap(Space3),
			style.Align(style.Center),
			style.Radius(RowCornerRadius),
			style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
			style.When(openSig.Get, style.Background(style.Palette.Text.Alpha(0.12))),
		).
		Label(locale.T("miscAttentionTitle")).
		Focusable()

	focusRing(row)

	row.OnClick(s.toggleAttentionInbox)

	row.Children(func() {
		ui.Icon(IconTray()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted))
		ui.Text(locale.T("miscAttentionTitle")).
			Style(style.FontSize(scaledFontBind(TypeBody)), style.TextColor(style.Palette.Text.Alpha(0.92)), style.Grow(1), style.SingleLine(true))
		ui.Show(func() bool {
			return hoverSig.Get() || row.FocusWithin()
		}, func() {
			Kbd("sidebar-attention-inbox-kbd", attentionInboxShortcutLabel()).Style(style.NoShrink(true))
		})
		ui.Dynamic(func() {
			counts := badge.Get()
			act, info := counts.act, counts.info
			if act > 0 {
				renderAttentionCountBadge("sidebar-attention-inbox-count", locale.T("miscAttentionCountLabel", "count", act), act)
			} else if info > 0 {
				ui.Row().Key("sidebar-attention-inbox-info-dot").
					Label(locale.T("miscAttentionNewResults")).
					Tooltip(locale.T("miscAttentionNewResultsTooltip")).
					Style(style.Align(style.Center), style.NoShrink(true)).
					Children(func() {
						ui.Text("○").
							Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
					})
			}
		})
	})

	appPopover(row, openSig, nil, func() { renderAttentionInboxPopover(s) })
}

// renderAttentionInboxPopover 渲染收件箱浮层：按类型分组列出未处理事件，逐条提供跳转与「标记已处理」。
func renderAttentionInboxPopover(s *chatState) {
	st := getAttentionInboxState(s)
	if st == nil {
		return
	}
	c := ui.Current()
	s.bindUIContext(c)
	view := st.viewSignal()
	groups := ui.NewMemoFunc(func() map[string][]AttentionItem {
		return groupAttentionItems(view.Get().items)
	}, func(a, b map[string][]AttentionItem) bool {
		return reflect.DeepEqual(a, b)
	})

	// 未答决策数只读缓存；答决策在任务中心，浮层里只放一行入口。
	decisions := ui.NewMemo(func() int {
		_ = stewardStateSignal(s).Get()
		dc, _ := s.stewardDecisionCount()
		return max(dc, 0)
	})

	popoverCard(ui.Column().Key("sidebar-attention-inbox-menu").
		Style(style.MinWidth(attentionInboxMinWidth), style.MaxWidth(attentionInboxMaxWidth), style.Padding(Space2), style.Gap(Space0))).
		Children(func() {
			headerHoverSig := ui.NewSignal(false)
			header := ui.Row().Key("sidebar-attention-inbox-header").
				OnHover(func(in bool) { headerHoverSig.Set(in) }).
				Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space2), style.Padding(Space0, Space2, Space1, Space2))
			header.Children(func() {
				ui.Text(locale.T("miscAttentionTitle")).
					Style(style.FontSize(scaledFontBind(TypeBody)), style.FontWeight(600), style.TextColor(style.Palette.Text), style.Grow(1))
				ui.Show(headerHoverSig.Get, func() {
					Kbd("sidebar-attention-inbox-header-kbd", attentionInboxShortcutLabel()).Style(style.NoShrink(true))
				})
				// 总管入口：只用于查看已存在的总管会话，还没有会话时不显示。
				steward := ui.NewMemo(func() string {
					s.catalogSignal().Get()
					getChatHeaderState(s).stewardSignal().Get()
					if s.stewardThreadID() == "" {
						return ""
					}
					nickname, _ := s.stewardIdentity()
					return stewardName(nickname)
				})
				ui.Dynamic(func() {
					if name := steward.Get(); name != "" {
						Button(ButtonOpts{
							Text:    name,
							Label:   locale.T("miscAttentionOpenStewardLabel", "name", name),
							Size:    ControlXS,
							Variant: ButtonSecondary,
							OnClick: func() {
								st.openSignal().Set(false)
								s.openStewardThread()
							},
						}).Style(style.Margin(0, Space2, 0, 0))
					}
				})
			})

			ui.Show(func() bool { return decisions.Get() > 0 }, func() {
				title := locale.T("miscAttentionDecisionsRow")
				row := ui.Row().Key("sidebar-attention-inbox-decisions").Label(title).
					Style(
						style.Width(style.Fill), style.Padding(Space1, Space2),
						style.Radius(RadiusSM), style.Gap(Space2), style.Align(style.Center),
						style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
					).
					Focusable()
				focusRing(row)
				row.OnClick(func() {
					st.openSignal().Set(false)
					s.openTasksWindowTarget(taskCenterTarget{Kind: "attention"})
				})
				row.Children(func() {
					ui.Text(title).
						Style(style.FontSize(scaledFontBind(TypeBody)), style.TextColor(style.Palette.Text), style.Grow(1), style.SingleLine(true))
					ui.Text(func() string { return strconv.Itoa(decisions.Get()) + " ›" }).
						Style(style.FontSize(scaledFontBind(TypeBody)), style.FontFeatures("tnum"), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				})
			})

			ui.Show(func() bool { return view.Get().err != "" }, func() {
				ui.Row().Key("sidebar-attention-inbox-error").
					Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(Space0, Space2, Space1, Space2)).
					Children(func() {
						ui.Text(func() string { return view.Get().err }).
							Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.Danger), style.Grow(1))
						Button(ButtonOpts{
							Text:    locale.T("commonRetry"),
							Label:   locale.T("miscAttentionRetryLabel"),
							Size:    ControlXS,
							Variant: ButtonSecondary,
							OnClick: func() {
								retryAttentionInbox(s)
							},
						})
					})
			})

			ui.Show(func() bool {
				v := view.Get()
				return !v.loaded && v.err == ""
			}, func() {
				renderSkeletonRows("attention-inbox-skeleton", 3, max(ControlXS, scaledFontPeek(TypeFootnote)+scaledFontPeek(TypeCaption))+2*Space1, Space0)
			})
			ui.Show(func() bool {
				v := view.Get()
				return v.loaded && len(v.items) == 0 && decisions.Get() == 0
			}, func() {
				ui.Text(locale.T("miscAttentionEmpty")).
					Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.Padding(Space2, Space2))
			})
			ui.Show(func() bool {
				v := view.Get()
				return v.loaded && len(v.items) > 0
			}, func() {
				ui.ScrollView().Key("sidebar-attention-inbox-scroll").
					Style(style.MaxHeight(attentionInboxPopoverMaxHeight)).
					Children(func() {
						ui.Column().Key("sidebar-attention-inbox-list").
							Style(style.Gap(Space0)).
							Children(func() {
								for _, group := range attentionInboxGroups {
									renderAttentionInboxGroup(s, group.kind, attentionKindTitle(group.kind), func() []AttentionItem {
										return groups.Get()[group.kind]
									})
								}
								renderAttentionInboxGroup(s, "other", locale.T("miscOther"), func() []AttentionItem {
									return groups.Get()[attentionInboxOtherKind]
								})
							})
					})
			})
			ui.Show(func() bool { return len(view.Get().items) >= attentionInboxLimit }, func() {
				ui.Text(locale.T("miscAttentionLimitHint", "limit", attentionInboxLimit)).
					Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.Padding(Space1, Space2, Space0, Space2))
			})
		})
}

// renderAttentionInboxGroup 渲染一组事件：标题行带该组条数，下面是逐条事件。
func renderAttentionInboxGroup(s *chatState, key, title string, items func() []AttentionItem) {
	list := ui.NewMemoFunc(items, slices.Equal)
	ui.Show(func() bool { return len(list.Get()) > 0 }, func() {
		ui.Row().Key("attention-group-"+key).
			Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space2), style.Padding(Space1, Space2, Space0, Space2)).
			Children(func() {
				renderAttentionKindMark(key)
				ui.Text(title).
					Style(style.FontSize(scaledFontBind(TypeCaption)), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.Grow(1))
				ui.Text(func() string { return strconv.Itoa(len(list.Get())) }).
					Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
			})
		ui.For(list, func(item AttentionItem) string { return item.ID }, func(item AttentionItem) {
			renderAttentionInboxItem(s, item)
		})
	})
}

// renderAttentionInboxItem 渲染一条事件：标题、单行详情与相对时间，右侧是「标记已处理」。
// 点击行本身按所属对象跳转，不自动标记已处理。
func renderAttentionInboxItem(s *chatState, item AttentionItem) {
	title := item.Title
	if title == "" {
		title = locale.T("miscAttentionUntitled")
	}

	hoverSig := ui.NewSignal(false)
	focusSig := ui.NewSignal(false)
	row := ui.Row().Key("attention-item-"+item.ID).
		OnHover(func(in bool) { hoverSig.Set(in) }).
		OnFocus(focusSig.Set).
		Style(
			style.Width(style.Fill), style.Padding(Space1, Space2),
			style.Radius(RadiusSM), style.Gap(Space3), style.Align(style.Center),
			style.Hover(style.Background(style.Palette.Text.Alpha(0.08))), motionListItem(),
		).
		Focusable().
		Label(locale.T("miscAttentionItemLabel", "title", title))
	focusRing(row)
	row.OnClick(func() {
		s.openAttentionItem(item)
	})

	row.Children(func() {
		renderAttentionKindMark(item.Kind)
		ui.Column().Key("attention-item-text-"+item.ID).
			Style(style.Gap(Space0), style.Grow(1)).
			Children(func() {
				ui.Text(title).
					Style(style.FontSize(scaledFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.Text), style.SingleLine(true))
				ui.Row().Key("attention-item-meta-"+item.ID).
					Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).
					Children(func() {
						if item.Detail != "" {
							ui.Text(item.Detail).
								Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.SingleLine(true))
						}
						if rel := formatRelativeTime(item.CreatedAt); rel != "" {
							ui.Text(rel).
								Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
						}
					})
			})

		ui.Show(func() bool {
			return hoverSig.Get() || focusSig.Get() || row.FocusWithin()
		}, func() {
			id := item.ID
			Button(ButtonOpts{
				Text:    locale.T("miscAttentionMarkDone"),
				Label:   locale.T("miscAttentionMarkDoneLabel", "title", title),
				Size:    ControlXS,
				Variant: ButtonSecondary,
				OnClick: func() { s.resolveAttentionItem(id) },
			})
		})
	})
}
