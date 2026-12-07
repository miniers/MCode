package mcodeui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

// archivePageState 维护归档页的运行时会话缓存与弹窗交互状态。
type archivePageState struct {
	mu             sync.Mutex
	loaded         bool
	loading        bool
	attempted      bool   // 自动加载已尝试过：失败后不再逐帧重试，交给用户点「重试」
	loadErr        string // 最近一次加载失败的原因
	pendingReload  bool   // 加载中收到的刷新请求，本轮结束后补拉一次（S-112）
	threads        []Thread
	projects       map[string]string // projectID -> projectName
	deleteTarget   *Thread
	deleteModal    bool
	deleteAllModal bool

	// opErr 保存单条恢复/删除失败的原因，在「已归档会话」区块内展示（S-109）。
	opErr string
	// deletingAll 表示「全部删除」正在执行，期间禁用按钮，避免重复连点并发删除（S-111）。
	deletingAll bool
	// deleteAllResult/deleteAllDeleted/deleteAllFailed 是「全部删除」的结果汇总与逐条失败原因（S-111）。
	deleteAllResult  string
	deleteAllDeleted int
	deleteAllFailed  []string

	// query 是归档列表的搜索词（匹配标题与项目名，不区分大小写）。
	query string
	// picked 是多选状态：会话 ID → 是否选中；批量操作失败项会保持选中。
	picked map[string]bool
	// bulkRunning 表示批量恢复/删除正在执行，期间禁用批量按钮。
	bulkRunning bool
	bulkAction  string
	rowBusy     map[string]string
	// bulkResult/bulkFailed 是批量操作的结果汇总与逐条失败原因。
	bulkResult string
	bulkFailed []string
	// bulkDeleteConfirm 表示「批量删除」的确认弹窗已打开。
	bulkDeleteConfirm bool
}

var globalArchiveState archivePageState

// resetArchivePageStateForTest 重置归档页状态，供单元测试隔离使用。
func resetArchivePageStateForTest() {
	globalArchiveState.mu.Lock()
	defer globalArchiveState.mu.Unlock()
	globalArchiveState.loaded = false
	globalArchiveState.loading = false
	globalArchiveState.attempted = false
	globalArchiveState.loadErr = ""
	globalArchiveState.pendingReload = false
	globalArchiveState.threads = nil
	globalArchiveState.projects = nil
	globalArchiveState.deleteTarget = nil
	globalArchiveState.deleteModal = false
	globalArchiveState.deleteAllModal = false
	globalArchiveState.opErr = ""
	globalArchiveState.deletingAll = false
	globalArchiveState.deleteAllResult = ""
	globalArchiveState.deleteAllDeleted = 0
	globalArchiveState.deleteAllFailed = nil
	globalArchiveState.query = ""
	globalArchiveState.picked = nil
	globalArchiveState.bulkRunning = false
	globalArchiveState.bulkAction = ""
	globalArchiveState.rowBusy = nil
	globalArchiveState.bulkResult = ""
	globalArchiveState.bulkFailed = nil
	globalArchiveState.bulkDeleteConfirm = false
	resetArchiveWorktreeStateForTest()
}

// archiveClient 获取设置面板关联的 Client 实例。
func archiveClient(st *SettingsState) Client {
	if st == nil {
		return nil
	}
	st.mu.Lock()
	chat := st.chat
	st.mu.Unlock()
	if chat != nil {
		return chat.client
	}
	return nil
}

// beginArchiveLoad 在归档状态上标记「正在加载」。已有一轮在跑时记下待补拉的刷新请求并返回 false（S-112）。
func beginArchiveLoad() bool {
	globalArchiveState.mu.Lock()
	defer globalArchiveState.mu.Unlock()
	if globalArchiveState.loading {
		// 加载窗口内来的刷新请求记下来，本轮结束后补拉一次，
		// 否则删除/恢复落在加载期间时，界面会一直停在旧列表。
		globalArchiveState.pendingReload = true
		return false
	}
	globalArchiveState.loading = true
	return true
}

// loadArchivedThreads 异步或同步拉取已归档会话与项目信息。
func loadArchivedThreads(st *SettingsState) {
	client := archiveClient(st)
	if client == nil {
		globalArchiveState.mu.Lock()
		globalArchiveState.loadErr = locale.T("setExtClientUnavailable")
		globalArchiveState.mu.Unlock()
		if st != nil {
			st.invalidate()
		}
		return
	}
	if !beginArchiveLoad() {
		return
	}

	go fetchArchivedThreadsWorker(st, client)
}

// archiveThreadsFetch 是归档页的数据源：项目名表与已归档会话。测试可替换它统计加载次数。
var archiveThreadsFetch = func(ctx context.Context, client Client) ([]Thread, map[string]string, error) {
	projs, err := client.Projects(ctx)
	if err != nil {
		return nil, nil, err
	}
	pMap := make(map[string]string)
	for _, p := range projs {
		pMap[p.ID] = p.Name
	}
	threads, err := client.ArchivedThreads(ctx)
	if err != nil {
		return nil, nil, err
	}
	return threads, pMap, nil
}

// ensureArchiveLoaded 在数据为空且尚未自动尝试过时发起一次加载；失败后等用户点「重试」。
func ensureArchiveLoaded(st *SettingsState) {
	globalArchiveState.mu.Lock()
	if globalArchiveState.loaded || globalArchiveState.loading || globalArchiveState.attempted {
		globalArchiveState.mu.Unlock()
		return
	}
	globalArchiveState.attempted = true
	globalArchiveState.mu.Unlock()

	loadArchivedThreads(st)
}

// retryArchiveLoad 清掉上一次的失败记录并重新加载，由「重试」按钮触发。
func retryArchiveLoad(st *SettingsState) {
	globalArchiveState.mu.Lock()
	globalArchiveState.attempted = false
	globalArchiveState.loadErr = ""
	loaded := globalArchiveState.loaded
	globalArchiveState.mu.Unlock()
	if loaded {
		loadArchivedThreads(st)
		return
	}
	ensureArchiveLoaded(st)
}

func fetchArchivedThreadsWorker(st *SettingsState, client Client) {
	for {
		threads, projects, err := archiveThreadsFetch(context.Background(), client)

		globalArchiveState.mu.Lock()
		globalArchiveState.loading = false
		if err != nil {
			// 失败时保留上一次成功的列表，只记下原因；重试交给用户。
			globalArchiveState.loadErr = err.Error()
			globalArchiveState.pendingReload = false
			globalArchiveState.mu.Unlock()
			if st != nil {
				st.invalidate()
			}
			return
		}
		globalArchiveState.threads = threads
		globalArchiveState.projects = projects
		globalArchiveState.loaded = true
		globalArchiveState.loadErr = ""
		pending := globalArchiveState.pendingReload
		globalArchiveState.pendingReload = false
		globalArchiveState.mu.Unlock()

		if st != nil {
			st.invalidate()
		}
		if !pending {
			return
		}
	}
}

// setArchiveOpErr 记录或清除归档页写操作的失败原因，并让界面重绘（S-109）。
func setArchiveOpErr(st *SettingsState, msg string) {
	globalArchiveState.mu.Lock()
	globalArchiveState.opErr = msg
	globalArchiveState.mu.Unlock()
	if st != nil {
		st.invalidate()
	}
}

// archiveConfirmDelete 报告归档页删除是否需要二次确认（General.ConfirmBeforeDeleting）；
// 未关联设置时按开启处理，保持原有行为。
func archiveConfirmDelete(st *SettingsState) bool {
	if st == nil {
		return true
	}
	return st.cfg.Archive.ConfirmBeforeDeleting
}

func beginArchiveRow(st *SettingsState, id, action string) bool {
	globalArchiveState.mu.Lock()
	if globalArchiveState.rowBusy == nil {
		globalArchiveState.rowBusy = make(map[string]string)
	}
	if globalArchiveState.rowBusy[id] != "" {
		globalArchiveState.mu.Unlock()
		return false
	}
	globalArchiveState.rowBusy[id] = action
	globalArchiveState.mu.Unlock()
	if st != nil {
		st.invalidate()
	}
	return true
}

func endArchiveRow(st *SettingsState, id string) {
	globalArchiveState.mu.Lock()
	delete(globalArchiveState.rowBusy, id)
	globalArchiveState.mu.Unlock()
	if st != nil {
		st.invalidate()
	}
}

// deleteArchivedThread 永久删除单个已归档会话，成功后刷新列表。
func deleteArchivedThread(st *SettingsState, target *Thread) {
	if target == nil {
		return
	}
	targetID := target.ID
	client := archiveClient(st)
	if client == nil || !beginArchiveRow(st, targetID, archiveBulkDelete) {
		return
	}
	go func() {
		defer endArchiveRow(st, targetID)
		if err := client.DeleteThread(targetID); err != nil {
			setArchiveOpErr(st, locale.T("setExtDeleteFailed", "err", err.Error()))
			return
		}
		setArchiveOpErr(st, "")
		loadArchivedThreads(st)
	}()
}

// startArchiveDeleteAll 立即清空全部已归档会话（「删除前确认」关闭时跳过弹窗）。
func startArchiveDeleteAll(st *SettingsState) {
	// archiveClient 会拿 st.mu，必须先在归档状态锁之外取，避免锁序倒置。
	client := archiveClient(st)
	globalArchiveState.mu.Lock()
	if client == nil || globalArchiveState.deletingAll {
		globalArchiveState.mu.Unlock()
		return
	}
	globalArchiveState.deleteAllModal = false
	globalArchiveState.deletingAll = true
	globalArchiveState.deleteAllResult = ""
	globalArchiveState.deleteAllDeleted = 0
	globalArchiveState.deleteAllFailed = nil
	toDelete := make([]Thread, len(globalArchiveState.threads))
	copy(toDelete, globalArchiveState.threads)
	globalArchiveState.mu.Unlock()
	if st != nil {
		st.invalidate()
	}
	go deleteAllArchivedThreads(st, client, toDelete)
}

// deleteAllArchivedThreads 逐条删除全部已归档会话，完成后汇总「已删 X、失败 Y」并刷新列表（S-111）。
// 单条失败不影响其余条目，失败原因逐条列在区块内，便于用户重试。
func deleteAllArchivedThreads(st *SettingsState, client Client, targets []Thread) {
	deleted := 0
	var failed []string
	if client != nil {
		for _, th := range targets {
			if err := client.DeleteThread(th.ID); err != nil {
				failed = append(failed, fmt.Sprintf("%s：%s", archiveThreadLabel(th), err.Error()))
				continue
			}
			deleted++
		}
	}

	globalArchiveState.mu.Lock()
	globalArchiveState.deletingAll = false
	globalArchiveState.deleteAllDeleted = deleted
	globalArchiveState.deleteAllFailed = failed
	globalArchiveState.deleteAllResult = archiveDeleteAllResultText(deleted, failed)
	globalArchiveState.mu.Unlock()
	if st != nil {
		st.invalidate()
	}

	loadArchivedThreads(st)
}

// archiveThreadLabel 返回会话在失败提示里的可读名称：优先标题，没标题时用 ID。
func archiveThreadLabel(th Thread) string {
	if title := strings.TrimSpace(th.Title); title != "" {
		return title
	}
	return th.ID
}

// archiveDeleteAllResultText 汇总批量删除的结果文案。
func archiveDeleteAllResultText(deleted int, failed []string) string {
	switch {
	case len(failed) == 0:
		return locale.T("setExtArchiveDeleteAllOk", "count", deleted)
	case deleted == 0:
		return locale.T("setExtArchiveDeleteAllNone", "count", len(failed))
	default:
		return locale.T("setExtArchiveDeleteAllPartial", "deleted", deleted, "failed", len(failed))
	}
}

// renderArchiveOpError 在「已归档会话」区块内展示单条写操作的失败原因（S-109）。
func renderArchiveOpError(msg string) {
	ui.Row().Key("row-archive-op-error").
		Style(s.Padding(Space3, Space5), s.Gap(Space2), s.Align(s.Center)).
		Children(func() {
			ui.Icon(IconOctagonAlert()).Style(s.Width(IconSM), s.Height(IconSM), s.TextColor(s.Palette.Danger))
			ui.Text(msg).
				Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.Danger), s.Grow(1))
		})
}

// renderArchiveDeleteAllResult 渲染「全部删除」的结果汇总与逐条失败原因。
func renderArchiveDeleteAllResult(text string, deleted int, failed []string) {
	color := s.Palette.Success
	switch {
	case deleted == 0 && len(failed) > 0:
		color = s.Palette.Danger
	case len(failed) > 0:
		color = s.Palette.Warning
	}
	ui.Column().Key("row-archive-delete-all-result").
		Style(s.Padding(Space3, Space5), s.Gap(Space1)).
		Children(func() {
			ui.Text(text).
				Style(s.FontSize(uiFontBind(TypeFootnote)), s.FontWeight(500), s.TextColor(color))
			for _, line := range failed {
				ui.Text(line).
					Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(s.Palette.Danger))
			}
		})
}

// archiveCountLabel 读取归档数量；首次展示入口时触发一次加载，失败后不再逐帧重试。
func archiveCountLabel(st *SettingsState) string {
	ensureArchiveLoaded(st)
	globalArchiveState.mu.Lock()
	loaded, loadErr, count := globalArchiveState.loaded, globalArchiveState.loadErr, len(globalArchiveState.threads)
	globalArchiveState.mu.Unlock()
	switch {
	case !loaded && loadErr != "":
		return locale.T("setExtLoadFailedShort")
	case !loaded:
		return locale.T("setExtLoadingShort")
	}
	return locale.T("setExtArchiveCount", "count", count)
}

// archivePageView 是归档页一帧所需的全部数据快照，渲染只读这些字段。
type archivePageView struct {
	client Client

	loaded  bool
	loadErr string

	threads  []Thread
	projects map[string]string
	visible  []Thread
	groups   []archiveProjectGroup
	picked   map[string]bool

	query       string
	pickedCount int

	deleteTarget       *Thread
	deleteModalOpen    bool
	deleteAllModalOpen bool
	opErr              string
	deletingAll        bool
	deleteAllResult    string
	deleteAllDeleted   int
	deleteAllFailed    []string
	bulkRunning        bool
	bulkAction         string
	rowBusy            map[string]string
	bulkResult         string
	bulkFailed         []string
	bulkDeleteConfirm  bool
}

// archivePageData 是归档页唯一的数据入口：先确保自动加载只发起一次，
// 再一次性加锁复制状态并算好可见列表、分组与选中数；之后渲染不再取数。
func archivePageData(st *SettingsState) archivePageView {
	ensureArchiveLoaded(st)

	// archiveClient 会拿 st.mu，必须先在归档状态锁之外取，避免锁序倒置。
	var view archivePageView
	view.client = archiveClient(st)

	globalArchiveState.mu.Lock()
	view.loaded = globalArchiveState.loaded
	view.loadErr = globalArchiveState.loadErr
	view.threads = append([]Thread(nil), globalArchiveState.threads...)
	view.projects = make(map[string]string, len(globalArchiveState.projects))
	for k, v := range globalArchiveState.projects {
		view.projects[k] = v
	}
	view.deleteTarget = globalArchiveState.deleteTarget
	view.deleteModalOpen = globalArchiveState.deleteModal
	view.deleteAllModalOpen = globalArchiveState.deleteAllModal
	view.opErr = globalArchiveState.opErr
	view.deletingAll = globalArchiveState.deletingAll
	view.deleteAllResult = globalArchiveState.deleteAllResult
	view.deleteAllDeleted = globalArchiveState.deleteAllDeleted
	view.deleteAllFailed = append([]string(nil), globalArchiveState.deleteAllFailed...)
	view.query = globalArchiveState.query
	view.picked = make(map[string]bool, len(globalArchiveState.picked))
	for k, v := range globalArchiveState.picked {
		view.picked[k] = v
	}
	view.bulkRunning = globalArchiveState.bulkRunning
	view.bulkAction = globalArchiveState.bulkAction
	view.rowBusy = make(map[string]string, len(globalArchiveState.rowBusy))
	for id, action := range globalArchiveState.rowBusy {
		view.rowBusy[id] = action
	}
	view.bulkResult = globalArchiveState.bulkResult
	view.bulkFailed = append([]string(nil), globalArchiveState.bulkFailed...)
	view.bulkDeleteConfirm = globalArchiveState.bulkDeleteConfirm
	globalArchiveState.mu.Unlock()

	view.visible = archiveFilterThreads(view.threads, view.projects, view.query)
	view.groups = archiveGroupByProject(view.visible, view.projects)
	view.pickedCount = len(archivePickedThreads(view.threads, view.picked))
	return view
}

// restoreArchivedThread 恢复单条已归档会话，成功后刷新列表。
func restoreArchivedThread(st *SettingsState, client Client, target Thread) {
	if client == nil {
		return
	}
	targetID := target.ID
	if !beginArchiveRow(st, targetID, archiveBulkRestore) {
		return
	}
	go func() {
		defer endArchiveRow(st, targetID)
		if err := client.SetThreadArchived(targetID, false); err != nil {
			setArchiveOpErr(st, locale.T("setExtRestoreFailed", "err", err.Error()))
			return
		}
		setArchiveOpErr(st, "")
		loadArchivedThreads(st)
	}()
}

// requestArchiveDelete 处理删除按钮：需要确认时开弹窗，关时直接删除。
func requestArchiveDelete(st *SettingsState, target Thread) {
	if archiveConfirmDelete(st) {
		targetCopy := target
		globalArchiveState.mu.Lock()
		globalArchiveState.deleteTarget = &targetCopy
		globalArchiveState.deleteModal = true
		globalArchiveState.mu.Unlock()
		if st != nil {
			st.invalidate()
		}
		return
	}
	deleteArchivedThread(st, &target)
}

// requestArchiveDeleteAll 处理「全部删除」：需要确认时开弹窗，关时直接清空。
func requestArchiveDeleteAll(st *SettingsState) {
	if !archiveConfirmDelete(st) {
		startArchiveDeleteAll(st)
		return
	}
	globalArchiveState.mu.Lock()
	globalArchiveState.deleteAllModal = true
	globalArchiveState.mu.Unlock()
	if st != nil {
		st.invalidate()
	}
}

// requestArchiveBulkDelete 打开批量删除的二次确认弹窗。
func requestArchiveBulkDelete(st *SettingsState) {
	globalArchiveState.mu.Lock()
	globalArchiveState.bulkDeleteConfirm = true
	globalArchiveState.mu.Unlock()
	if st != nil {
		st.invalidate()
	}
}

// renderArchiveThreadRow 渲染一条归档会话：小号灰字归档时间 + 多选 + 恢复 + 删除。
func renderArchiveThreadRow(st *SettingsState, client Client, th Thread, picked map[string]bool, busy string) {
	ui.Row().Key("row-archive-actions-"+th.ID).Style(s.Gap(Space3), s.Align(s.Center)).Children(func() {
		ui.Text(th.UpdatedAt.Local().Format("2006-01-02 15:04")).
			Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))

		// 行首复选框：勾选状态存在 picked 里，批量操作失败项会保持勾选。
		checkedSig := ui.NewSignal(picked[th.ID])
		ui.Checkbox(checkedSig, "").Key("archive-check-" + th.ID).
			Label("archive-check-" + th.ID)
		watchChange(checkedSig.Get, func(next, _ bool) {
			setArchivePicked(st, th.ID, next)
		})

		Button(ButtonOpts{
			Key:      "btn-archive-restore-" + th.ID,
			Text:     locale.T("setExtRestoreBtn"),
			Disabled: func() bool { return busy != "" },
			Loading:  func() bool { return busy == archiveBulkRestore },
			Label:    locale.T("setExtRestoreChatA11y", "title", th.Title),
			Variant:  ButtonSecondary,
			Size:     ControlMD,
			OnClick:  func() { restoreArchivedThread(st, client, th) },
		})

		Button(ButtonOpts{
			Key:      "btn-archive-delete-" + th.ID,
			Text:     locale.T("commonDelete"),
			Disabled: func() bool { return busy != "" },
			Loading:  func() bool { return busy == archiveBulkDelete },
			Label:    locale.T("setExtDeleteChatA11y", "title", th.Title),
			Variant:  ButtonDanger,
			Size:     ControlMD,
			OnClick:  func() { requestArchiveDelete(st, th) },
		})
	})
}

// renderPageArchive 渲染归档面板正文，只读 archivePageData 的快照。
func renderPageArchive(st *SettingsState) {
	st.bindUI(ui.Current())
	initialView := archivePageData(st)

	// 页头与操作栏
	ui.Row().Key("archive-header-row").
		Style(s.Justify(s.SpaceBetween), s.Align(s.Center), s.Margin(0, 0, Space3, 0)).
		Children(func() {
			querySig := ui.NewSignal(initialView.query)
			ui.Watch(func() string {
				st.domainSignal(settingsDomainPage).Get()
				globalArchiveState.mu.Lock()
				q := globalArchiveState.query
				globalArchiveState.mu.Unlock()
				return q
			}, func(q, _ string) {
				querySig.Set(q)
			})
			// 搜索只过滤本地列表，不发请求；输入即过滤（不区分大小写）。
			SearchField(TextFieldProps{
				Key:         "archive-search",
				Value:       querySig,
				Placeholder: locale.T("setExtArchiveSearchPlaceholder"),
				Label:       locale.T("setExtArchiveSearchA11y"),
				Clearable:   true,
				ClearLabel:  locale.T("setExtClearSearch"),
				OnChange: func(val string) {
					globalArchiveState.mu.Lock()
					globalArchiveState.query = val
					globalArchiveState.mu.Unlock()
					if st != nil {
						st.invalidate()
					}
				},
			})

			ui.Show(func() bool {
				st.domainSignal(settingsDomainPage).Get()
				return len(archivePageData(st).threads) > 0
			}, func() {
				Button(ButtonOpts{
					Key:     "btn-archive-delete-all",
					Icon:    IconTrash2(),
					Text:    locale.T("setExtDeleteAll"),
					Variant: ButtonDanger,
					Size:    ControlMD,
					Disabled: func() bool {
						st.domainSignal(settingsDomainPage).Get()
						return archivePageData(st).deletingAll
					},
					OnClick: func() { requestArchiveDeleteAll(st) },
				})
			})
		})

	viewMemo := ui.NewMemoFunc(func() archivePageView {
		st.domainSignal(settingsDomainPage).Get()
		return archivePageData(st)
	}, nil)

	renderSettingsSection("sec-archive-list", locale.T("setExtArchivedChats"), func() {
		ui.Show(func() bool { return viewMemo.Get().deletingAll }, func() {
			ui.Row().Key("row-archive-deleting-all").
				Style(s.Padding(settingsCompactPadX, Space5), s.Gap(Space2), s.Align(s.Center)).
				Children(func() {
					LoadingIndicator(nil, locale.T("setExtArchiveDeletingAll"), IconSM)
				})
		})

		ui.DynamicOn(func() string { return viewMemo.Get().opErr }, func(opErr string) {
			if opErr != "" {
				renderArchiveOpError(opErr)
			}
		})

		ui.DynamicOn(func() string {
			v := viewMemo.Get()
			if v.deleteAllResult == "" {
				return ""
			}
			return fmt.Sprintf("%s|%d|%d", v.deleteAllResult, v.deleteAllDeleted, len(v.deleteAllFailed))
		}, func(k string) {
			if k != "" {
				v := viewMemo.Peek()
				renderArchiveDeleteAllResult(v.deleteAllResult, v.deleteAllDeleted, v.deleteAllFailed)
			}
		})

		ui.DynamicOn(func() string {
			v := viewMemo.Get()
			if v.bulkResult == "" {
				return ""
			}
			return fmt.Sprintf("%s|%d", v.bulkResult, len(v.bulkFailed))
		}, func(k string) {
			if k != "" {
				v := viewMemo.Peek()
				renderArchiveBulkResult(v.bulkResult, v.bulkFailed)
			}
		})

		bodyKey := ui.NewMemo(func() string {
			view := viewMemo.Get()
			var b strings.Builder
			fmt.Fprintf(&b, "%t|%s|%d|%d|%d|%t|%s",
				view.loaded, view.loadErr, len(view.threads), len(view.visible),
				view.pickedCount, view.bulkRunning, view.bulkAction)
			for _, g := range view.groups {
				b.WriteByte('|')
				b.WriteString(g.projectID)
				for _, th := range g.threads {
					b.WriteByte(':')
					b.WriteString(th.ID)
					if view.picked[th.ID] {
						b.WriteString("*p")
					}
					if view.rowBusy[th.ID] != "" {
						b.WriteString("*b:")
						b.WriteString(view.rowBusy[th.ID])
					}
				}
			}
			return b.String()
		})

		ui.DynamicOn(bodyKey.Get, func(_ string) {
			view := viewMemo.Peek()

			renderLoadError := func() {
				ui.Row().Key("row-archive-load-error").
					Label("row-archive-load-error").
					Style(s.Padding(Space7, Space5), s.Gap(settingsCompactPadX), s.Align(s.Center), s.Justify(s.Center)).
					Children(func() {
						ui.Text(locale.T("setExtLoadFailed", "err", view.loadErr)).
							Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.Danger), s.SingleLine(true))
						Button(ButtonOpts{
							Key:     "btn-archive-load-retry",
							Text:    locale.T("commonRetry"),
							Label:   locale.T("setExtArchiveReloadA11y"),
							Variant: ButtonSecondary,
							Size:    ControlMD,
							OnClick: func() { retryArchiveLoad(st) },
						})
					})
			}

			if !view.loaded {
				if view.loadErr == "" {
					ui.Row().Key("row-archive-loading").
						Style(s.Padding(Space7, Space5), s.Gap(Space3), s.Align(s.Center), s.Justify(s.Center)).
						Children(func() {
							LoadingIndicator(nil, locale.T("commonLoading"), IconSM)
						})
				} else {
					renderLoadError()
				}
				return
			}

			if view.loadErr != "" {
				renderLoadError()
			}

			if len(view.threads) == 0 {
				ui.Box().Style(s.Padding(Space7, Space5)).Children(func() {
					EmptyState(EmptyStateProps{Key: "row-archive-empty", Icon: IconArchive(), Title: locale.T("setExtArchiveEmpty")})
				})
				return
			}

			// 头部批量条：无论是否搜索都渲染，避免过滤后无法取消选择；无选中项时批量按钮禁用。
			renderArchiveBulkBar(st, view.threads, view.pickedCount, view.bulkRunning, view.bulkAction, view.client)
			if len(view.visible) == 0 {
				renderArchiveNoMatch()
				return
			}

			for _, group := range view.groups {
				renderArchiveProjectGroupHeader(group.projectID, group.name, len(group.threads))
				for idx, th := range group.threads {
					if idx > 0 {
						renderSettingsDivider(fmt.Sprintf("div-archive-%s", th.ID))
					}

					thVal := th
					renderSettingsTreeSetting(st, setting{
						ID:    "row-archive-" + thVal.ID,
						Title: thVal.Title,
						Control: custom(func(st *SettingsState) {
							renderArchiveThreadRow(st, view.client, thVal, view.picked, view.rowBusy[thVal.ID])
						}),
					})
				}
			}
		})
	})

	// 弹窗确认
	ui.Show(func() bool {
		v := viewMemo.Get()
		return v.deleteModalOpen && v.deleteTarget != nil
	}, func() {
		renderArchiveDeleteModal(st, viewMemo.Peek().deleteTarget, &globalArchiveState.deleteModal)
	})
	ui.Show(func() bool { return viewMemo.Get().deleteAllModalOpen }, func() {
		renderArchiveDeleteAllModal(st, &globalArchiveState.deleteAllModal, len(viewMemo.Peek().threads))
	})
	ui.Show(func() bool { return viewMemo.Get().bulkDeleteConfirm }, func() {
		v := viewMemo.Peek()
		renderArchiveBulkDeleteModal(st, v.threads, v.picked)
	})
}

type autoDormantControl struct{}

func (autoDormantControl) render(st *SettingsState, _ setting) {
	renderAutoDormantControl(st)
}

func (autoDormantControl) reset(cfg *config.Config) {
	cfg.Archive.SidebarAutoDormantDays = nil
}

func renderAutoDormantControl(st *SettingsState) {
	offLabel := locale.T("setExtOff")
	options := []string{offLabel}
	for _, d := range []int{1, 3, 7, 14, 30} {
		options = append(options, locale.T("setExtDaysCount", "count", d))
	}
	readOpt := func() (int, string) {
		st.domainSignal(settingsDomainPage).Get()
		st.cfgMu.Lock()
		days := st.cfg.Archive.AutoDormantDays()
		st.cfgMu.Unlock()
		if days > 0 {
			return days, locale.T("setExtDaysCount", "count", days)
		}
		return 0, offLabel
	}
	var days int
	var curOpt string
	ui.Untrack(func() struct{} {
		days, curOpt = readOpt()
		return struct{}{}
	})
	if days > 0 {
		known := false
		for _, opt := range options {
			if opt == curOpt {
				known = true
				break
			}
		}
		if !known {
			options = append(options, curOpt)
		}
	}
	curSig := ui.NewSignal(curOpt)
	ui.Watch(func() string {
		_, opt := readOpt()
		return opt
	}, func(next, _ string) {
		curSig.Set(next)
	})
	ui.Select(curSig, options).Key("sel-auto-dormant-days").
		Label(locale.T("setExtAutoDormantA11y")).Style(s.Width(settingsFieldWidth))
	ui.Watch(curSig.Get, func(next, _ string) {
		val := 0
		if next != offLabel {
			fmt.Sscanf(next, "%d", &val)
		}
		st.cfgMu.Lock()
		curDays := st.cfg.Archive.AutoDormantDays()
		st.cfgMu.Unlock()
		if val != curDays {
			commitSettingsControl(st, func(cfg *config.Config) {
				cfg.Archive.SidebarAutoDormantDays = &val
			})
		}
	})
}

// renderArchiveDeleteModal 渲染单个会话永久删除二次确认弹窗（统一确认组件，危险态）。
func renderArchiveDeleteModal(st *SettingsState, target *Thread, open *bool) {
	if target == nil || open == nil || !*open {
		modalDragReset(modalDragArchiveDelete)
		return
	}
	openSig := ui.NewSignal(true)
	desc := locale.T("setExtArchiveDeleteOneBody")
	if title := target.Title; title != "" {
		desc = locale.T("setExtArchiveDeleteNamedBody", "title", fmt.Sprintf("%q", title))
	}
	closeModal := func() {
		openSig.Set(false)
		globalArchiveState.mu.Lock()
		globalArchiveState.deleteModal = false
		globalArchiveState.mu.Unlock()
		if st != nil {
			st.invalidate()
		}
	}
	deleteTarget := target
	RenderConfirmDialog(ConfirmDialog{
		Key:             modalDragArchiveDelete,
		Open:            openSig,
		Tone:            ConfirmDanger,
		CancelAutoFocus: true,
		Title:           locale.T("setExtArchiveDeleteTitle"),
		Body:            desc,
		ConfirmLabel:    locale.T("commonDelete"),
		ConfirmA11y:     locale.T("setExtArchiveDeleteOneConfirmA11y"),
		OnConfirm: func() {
			closeModal()
			deleteArchivedThread(st, deleteTarget)
		},
		OnCancel: closeModal,
	})
}

// renderArchiveDeleteAllModal 渲染批量清空全部已归档会话二次确认弹窗（统一确认组件，危险态）。
func renderArchiveDeleteAllModal(st *SettingsState, open *bool, count int) {
	if open == nil || !*open {
		modalDragReset(modalDragArchiveDeleteAll)
		return
	}
	openSig := ui.NewSignal(true)
	closeModal := func() {
		openSig.Set(false)
		globalArchiveState.mu.Lock()
		globalArchiveState.deleteAllModal = false
		globalArchiveState.mu.Unlock()
		if st != nil {
			st.invalidate()
		}
	}
	RenderConfirmDialog(ConfirmDialog{
		Key:             modalDragArchiveDeleteAll,
		Open:            openSig,
		Tone:            ConfirmDanger,
		CancelAutoFocus: true,
		Title:           locale.T("setExtArchiveDeleteAllTitle"),
		Body:            locale.T("setExtArchiveDeleteAllBody", "count", count),
		ConfirmLabel:    locale.T("setExtDeleteAll"),
		// startArchiveDeleteAll 内部会复位 deleteAllModal 并起 goroutine。
		OnConfirm: func() {
			openSig.Set(false)
			startArchiveDeleteAll(st)
		},
		OnCancel: closeModal,
	})
}

// renderArchiveBulkDeleteModal 渲染批量删除的确认弹窗：标题写明条数，正文说明不可恢复。
func renderArchiveBulkDeleteModal(st *SettingsState, threads []Thread, picked map[string]bool) {
	count := len(archivePickedThreads(threads, picked))
	globalArchiveState.mu.Lock()
	open := globalArchiveState.bulkDeleteConfirm
	globalArchiveState.mu.Unlock()
	if !open {
		modalDragReset(modalDragArchiveBulkDelete)
		return
	}
	openSig := ui.NewSignal(true)

	closeModal := func() {
		openSig.Set(false)
		globalArchiveState.mu.Lock()
		globalArchiveState.bulkDeleteConfirm = false
		globalArchiveState.mu.Unlock()
		if st != nil {
			st.invalidate()
		}
	}
	RenderConfirmDialog(ConfirmDialog{
		Key:             modalDragArchiveBulkDelete,
		Open:            openSig,
		Tone:            ConfirmDanger,
		CancelAutoFocus: true,
		Title:           locale.T("setExtArchiveBulkDeleteTitle", "count", count),
		Body:            locale.T("setExtArchiveBulkDeleteBody"),
		ConfirmLabel:    locale.T("commonDelete"),
		ConfirmA11y:     locale.T("setExtArchiveBulkDeleteConfirmA11y"),
		CancelA11y:      locale.T("setExtArchiveBulkDeleteCancelA11y"),
		OnConfirm: func() {
			closeModal()
			runArchiveBulk(st, archiveClient(st), archiveBulkDelete)
		},
		OnCancel: closeModal,
	})
}

// archiveUnknownProjectName 是缺少项目信息时的分组名。
const archiveUnknownProjectName = "未关联项目"

func archiveUnknownProjectLabel() string {
	return locale.T("setExtUnassignedProject")
}

// 批量操作的动作名。
const (
	archiveBulkRestore = "restore"
	archiveBulkDelete  = "delete"
)

// modalDragArchiveBulkDelete 是批量删除确认弹窗的拖拽 key（本文件自用，不改 modal_drag.go）。
const modalDragArchiveBulkDelete = "modal-drag-archive-bulk-delete"

// archiveBulkTimeout 是批量操作单条的超时时间：一条卡住不拖住整批。
const archiveBulkTimeout = 20 * time.Second

// archiveProjectGroup 是按项目分组的归档会话。
type archiveProjectGroup struct {
	projectID string
	name      string
	threads   []Thread
}

// archiveFilterThreads 按搜索词过滤归档会话：标题或项目名包含关键字即命中（不区分大小写），
// 搜索词为空时原样返回。
func archiveFilterThreads(threads []Thread, projects map[string]string, query string) []Thread {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return threads
	}
	out := make([]Thread, 0, len(threads))
	for _, th := range threads {
		name := projects[th.ProjectID]
		if name == "" {
			name = archiveUnknownProjectLabel()
		}
		if strings.Contains(strings.ToLower(th.Title), q) || strings.Contains(strings.ToLower(name), q) {
			out = append(out, th)
		}
	}
	return out
}

type archiveGroupCacheEntry struct {
	valid  bool
	fp     fpHash
	count  int
	groups []archiveProjectGroup
}

var (
	archiveGroupCacheMu        sync.Mutex
	archiveGroupCache          archiveGroupCacheEntry
	archiveGroupCacheSortCount int64
)

func clearArchiveGroupCache() {
	archiveGroupCacheMu.Lock()
	archiveGroupCache = archiveGroupCacheEntry{}
	archiveGroupCacheSortCount = 0
	archiveGroupCacheMu.Unlock()
}

func archiveGroupFingerprint(threads []Thread, projects map[string]string) fpHash {
	h := newFPHash()
	h.str(i18n.Locale())
	h.int(len(threads))
	for _, th := range threads {
		h.str(th.ID)
		h.str(th.ProjectID)
		h.str(th.Title)
		h.time(th.UpdatedAt)
		h.time(th.LastUserMessageAt)
		h.str(th.LastStatus)
		h.str(projects[th.ProjectID])
	}
	return h
}

// archiveGroupByProject 把归档会话按项目名分组：组按项目名升序，组内按归档时间（UpdatedAt）降序；
// 缺少项目信息的会话归入「未关联项目」一组。按会话列表与项目名映射指纹缓存排序结果。
func archiveGroupByProject(threads []Thread, projects map[string]string) []archiveProjectGroup {
	fp := archiveGroupFingerprint(threads, projects)
	archiveGroupCacheMu.Lock()
	if archiveGroupCache.valid && archiveGroupCache.fp == fp && archiveGroupCache.count == len(threads) {
		cached := archiveGroupCache.groups
		archiveGroupCacheMu.Unlock()
		return cached
	}
	archiveGroupCacheMu.Unlock()

	byID := make(map[string]*archiveProjectGroup, len(threads))
	ids := make([]string, 0, len(threads))
	for _, th := range threads {
		id := th.ProjectID
		group, ok := byID[id]
		if !ok {
			name := projects[id]
			if name == "" {
				name = archiveUnknownProjectLabel()
			}
			group = &archiveProjectGroup{projectID: id, name: name}
			byID[id] = group
			ids = append(ids, id)
		}
		group.threads = append(group.threads, th)
	}
	groups := make([]archiveProjectGroup, 0, len(ids))
	for _, id := range ids {
		group := byID[id]
		sort.SliceStable(group.threads, func(i, j int) bool {
			return group.threads[i].UpdatedAt.After(group.threads[j].UpdatedAt)
		})
		groups = append(groups, *group)
	}
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].name < groups[j].name })

	archiveGroupCacheMu.Lock()
	archiveGroupCache = archiveGroupCacheEntry{valid: true, fp: fp, count: len(threads), groups: groups}
	archiveGroupCacheSortCount++
	archiveGroupCacheMu.Unlock()
	return groups
}

// renderArchiveProjectGroupHeader 渲染项目分组标题行：项目名 + 会话数量（12 号次要色）。
func renderArchiveProjectGroupHeader(projectID, name string, count int) {
	ui.Row().Key("archive-group-"+projectID).
		Label("archive-group-"+projectID).
		Style(s.Padding(settingsCompactPadX, Space5), s.Gap(Space3), s.Align(s.Center)).
		Children(func() {
			ui.Text(name).
				Style(s.FontSize(uiFontBind(TypeFootnote)), s.FontWeight(600), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			ui.Text(locale.T("setExtArchiveGroupChats", "count", count)).
				Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		})
}

// renderArchiveNoMatch 渲染「搜索无匹配」提示，避免过滤后整块空白让人以为列表丢了。
func renderArchiveNoMatch() {
	ui.Row().Key("row-archive-no-match").
		Label("row-archive-no-match").
		Style(s.Padding(Space7, Space5), s.Align(s.Center)).
		Children(func() {
			ui.Text(locale.T("setExtArchiveNoMatch")).
				Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted))
		})
}

// archivePickedThreads 返回当前选中的归档会话（保持传入列表顺序）。
func archivePickedThreads(threads []Thread, picked map[string]bool) []Thread {
	out := make([]Thread, 0, len(threads))
	for _, th := range threads {
		if picked[th.ID] {
			out = append(out, th)
		}
	}
	return out
}

// setArchivePicked 写回某一行的勾选状态并触发重绘。
func setArchivePicked(st *SettingsState, threadID string, picked bool) {
	if threadID == "" {
		return
	}
	globalArchiveState.mu.Lock()
	if globalArchiveState.picked == nil {
		globalArchiveState.picked = make(map[string]bool)
	}
	if picked {
		globalArchiveState.picked[threadID] = true
	} else {
		delete(globalArchiveState.picked, threadID)
	}
	globalArchiveState.mu.Unlock()
	if st != nil {
		st.invalidate()
	}
}

// setArchivePickedAll 对给定列表全选或清空选择。
func setArchivePickedAll(st *SettingsState, threads []Thread, selected bool) {
	globalArchiveState.mu.Lock()
	if globalArchiveState.picked == nil {
		globalArchiveState.picked = make(map[string]bool)
	}
	for _, th := range threads {
		if selected {
			globalArchiveState.picked[th.ID] = true
		} else {
			delete(globalArchiveState.picked, th.ID)
		}
	}
	globalArchiveState.mu.Unlock()
	if st != nil {
		st.invalidate()
	}
}

// renderArchiveBulkBar 渲染头部批量条：「已选 N 项」+ 全选 / 取消选择 / 恢复 / 删除。
// 没有选中项或正在批量执行时，恢复与删除禁用。
func renderArchiveBulkBar(st *SettingsState, threads []Thread, count int, running bool, action string, client Client) {
	disabled := count == 0 || running

	ui.Row().Key("archive-bulk-bar").
		Label("archive-bulk-bar").
		Style(s.Padding(Space3, Space5), s.Gap(Space3), s.Align(s.Center)).
		Children(func() {
			ui.Text(locale.T("setExtPickedCount", "count", count)).
				Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted), s.Grow(1))

			Button(ButtonOpts{
				Key:      "btn-archive-bulk-select-all",
				Text:     locale.T("setExtArchiveBulkSelectAll"),
				Label:    locale.T("setExtArchiveBulkSelectAllA11y"),
				Variant:  ButtonSecondary,
				Size:     ControlMD,
				Disabled: func() bool { return running },
				OnClick: func() {
					setArchivePickedAll(st, threads, true)
				},
			})
			Button(ButtonOpts{
				Key:      "btn-archive-bulk-clear",
				Text:     locale.T("setExtArchiveBulkClear"),
				Label:    locale.T("setExtArchiveBulkClearA11y"),
				Variant:  ButtonSecondary,
				Size:     ControlMD,
				Disabled: func() bool { return disabled },
				OnClick: func() {
					setArchivePickedAll(st, threads, false)
				},
			})
			Button(ButtonOpts{
				Key:      "btn-archive-bulk-restore",
				Text:     locale.T("setExtRestoreBtn"),
				Label:    locale.T("setExtArchiveBulkRestoreA11y"),
				Loading:  func() bool { return running && action == archiveBulkRestore },
				Variant:  ButtonPrimary,
				Size:     ControlMD,
				Disabled: func() bool { return disabled },
				OnClick: func() {
					runArchiveBulk(st, client, archiveBulkRestore)
				},
			})
			Button(ButtonOpts{
				Key:      "btn-archive-bulk-delete",
				Text:     locale.T("commonDelete"),
				Label:    locale.T("setExtArchiveBulkDeleteA11y"),
				Loading:  func() bool { return running && action == archiveBulkDelete },
				Variant:  ButtonDanger,
				Size:     ControlMD,
				Disabled: func() bool { return disabled },
				OnClick: func() {
					requestArchiveBulkDelete(st)
				},
			})
		})
}

// renderArchiveBulkResult 渲染批量恢复/删除的结果汇总与逐条失败原因。
func renderArchiveBulkResult(text string, failed []string) {
	color := s.Palette.Success
	if len(failed) > 0 {
		color = s.Palette.Warning
	}
	ui.Column().Key("row-archive-bulk-result").
		Label("row-archive-bulk-result").
		Style(s.Padding(Space3, Space5), s.Gap(Space1)).
		Children(func() {
			ui.Text(text).
				Style(s.FontSize(uiFontBind(TypeFootnote)), s.FontWeight(500), s.TextColor(color))
			for _, line := range failed {
				ui.Text(line).
					Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(s.Palette.Danger))
			}
		})
}

// archiveBulkResultText 汇总批量恢复/删除的结果文案，风格与「全部删除」保持一致。
func archiveBulkResultText(action string, done int, failed []string) string {
	if action == archiveBulkDelete {
		switch {
		case len(failed) == 0:
			return locale.T("setExtArchiveBulkDeleteOk", "count", done)
		case done == 0:
			return locale.T("setExtArchiveBulkDeleteNone", "count", len(failed))
		default:
			return locale.T("setExtArchiveBulkDeletePartial", "done", done, "failed", len(failed))
		}
	}
	switch {
	case len(failed) == 0:
		return locale.T("setExtArchiveBulkRestoreOk", "count", done)
	case done == 0:
		return locale.T("setExtArchiveBulkRestoreNone", "count", len(failed))
	default:
		return locale.T("setExtArchiveBulkRestorePartial", "done", done, "failed", len(failed))
	}
}

// runArchiveBulk 逐条执行批量恢复或删除：恢复调 SetThreadArchived(id, false)，删除调 DeleteThread(id)。
// 单条失败不影响其余条目；失败项保持选中并在 bulkFailed 里记下原因，完成后刷新列表。
func runArchiveBulk(st *SettingsState, client Client, action string) {
	if client == nil {
		return
	}
	globalArchiveState.mu.Lock()
	if globalArchiveState.bulkRunning {
		globalArchiveState.mu.Unlock()
		return
	}
	var targets []Thread
	for _, th := range globalArchiveState.threads {
		if globalArchiveState.picked[th.ID] {
			targets = append(targets, th)
		}
	}
	if len(targets) == 0 {
		globalArchiveState.mu.Unlock()
		return
	}
	globalArchiveState.bulkRunning = true
	globalArchiveState.bulkAction = action
	globalArchiveState.bulkResult = ""
	globalArchiveState.bulkFailed = nil
	globalArchiveState.bulkDeleteConfirm = false
	globalArchiveState.mu.Unlock()
	if st != nil {
		st.invalidate()
	}

	go func() {
		done := 0
		var failed []string
		failedIDs := make(map[string]bool, len(targets))
		for _, th := range targets {
			if err := runArchiveBulkItem(client, action, th.ID); err != nil {
				failed = append(failed, fmt.Sprintf("%s：%s", archiveThreadLabel(th), err.Error()))
				failedIDs[th.ID] = true
				continue
			}
			done++
		}

		globalArchiveState.mu.Lock()
		globalArchiveState.bulkRunning = false
		globalArchiveState.bulkAction = ""
		globalArchiveState.bulkResult = archiveBulkResultText(action, done, failed)
		globalArchiveState.bulkFailed = failed
		if globalArchiveState.picked == nil {
			globalArchiveState.picked = make(map[string]bool)
		}
		for _, th := range targets {
			if failedIDs[th.ID] {
				// 失败项保持选中，便于用户重试。
				globalArchiveState.picked[th.ID] = true
				continue
			}
			delete(globalArchiveState.picked, th.ID)
		}
		globalArchiveState.mu.Unlock()
		if st != nil {
			st.invalidate()
		}

		loadArchivedThreads(st)
	}()
}

// runArchiveBulkItem 执行单条批量操作，最多等 archiveBulkTimeout。
// 客户端方法不带 context，这里用 goroutine + 超时兜底，避免一条卡死拖住整批。
func runArchiveBulkItem(client Client, action, threadID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), archiveBulkTimeout)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		if action == archiveBulkDelete {
			result <- client.DeleteThread(threadID)
			return
		}
		result <- client.SetThreadArchived(threadID, false)
	}()
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		return fmt.Errorf("%s", locale.T("setExtArchiveBulkTimeout", "timeout", archiveBulkTimeout.String()))
	}
}
