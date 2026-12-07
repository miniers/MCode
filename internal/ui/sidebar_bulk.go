package mcodeui

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

type bulkUndoOp struct {
	projectID, token string
}

const sidebarBulkCheckIconSize float32 = 10

// lastBulkInfo 记录最近一次批量或单条操作的信息，用于侧边栏撤销条与项目右键菜单。
type lastBulkInfo struct {
	projectID string
	undo      []bulkUndoOp
	kind      string // "archive"、"dormant" 或 "read"
	count     int
	at        time.Time
}

// bulkPreviewResult 记录整理浮窗的筛选结果与跳过的运行中会话数。
type bulkPreviewResult struct {
	affected       []Thread
	skippedRunning int
}

// previewBulkThreads 根据时间范围与筛选选项计算受影响的会话和跳过会话数。
func previewBulkThreads(threads []Thread, days int, includePinned, includeDormant bool) bulkPreviewResult {
	var res bulkPreviewResult
	var cutoff time.Time
	if days > 0 {
		cutoff = time.Now().AddDate(0, 0, -days)
	}

	for _, th := range threads {
		if days > 0 {
			if !th.UpdatedAt.IsZero() && !th.UpdatedAt.Before(cutoff) {
				continue
			}
		}
		if th.Pinned && !includePinned {
			continue
		}
		if th.Dormant && !includeDormant {
			continue
		}
		if th.IsRunning || th.SwarmBusy {
			res.skippedRunning++
			continue
		}
		res.affected = append(res.affected, th)
	}
	return res
}

// bulkThreadsSnapshotLocked 在持 s.mu 时克隆指定项目的会话列表，
// 使调用方解锁后读取快照时不与后台原地修改同一底层数组产生数据竞态。
func bulkThreadsSnapshotLocked(s *chatState, projectID string) []Thread {
	return slices.Clone(s.threadsByProj[projectID])
}

// renderBulkPopover 渲染整理会话浮窗，外观按性能模式无毛玻璃设计。
func renderBulkPopover(s *chatState, projectID string) {
	layoutSig := s.sidebarLayoutSignal()
	catalogSig := s.catalogSignal()
	primaryText := style.Palette.Text
	secondaryText := style.Palette.TextMuted

	ranges := []struct {
		label string
		days  int
	}{
		{locale.T("sideBulkRange1d"), 1},
		{locale.T("sideBulkRange3d"), 3},
		{locale.T("sideBulkRange7d"), 7},
		{locale.T("sideBulkRange30d"), 30},
		{locale.T("sideChatsFilterAll"), 0},
	}

	readRangeIdx := func(days int) int {
		for i, r := range ranges {
			if days == r.days {
				return i
			}
		}
		return -1
	}

	s.mu.Lock()
	initDays := s.bulkRangeDays
	s.mu.Unlock()
	rangeIdxSig := ui.NewSignal(readRangeIdx(initDays))
	ui.Watch(func() int {
		_ = layoutSig.Get()
		s.mu.Lock()
		d := s.bulkRangeDays
		s.mu.Unlock()
		return readRangeIdx(d)
	}, func(want, _ int) {
		rangeIdxSig.Set(want)
	})

	readPreview := func() bulkPreviewResult {
		_ = layoutSig.Get()
		_ = catalogSig.Get()
		s.mu.Lock()
		days := s.bulkRangeDays
		incPinned := s.bulkIncludePinned
		incDormant := s.bulkIncludeDormant
		ths := bulkThreadsSnapshotLocked(s, projectID)
		s.mu.Unlock()
		return previewBulkThreads(ths, days, incPinned, incDormant)
	}

	card := ui.Column().Key("bulk-popover-card").
		Style(style.Width(320), style.Padding(Space4), style.Gap(Space3), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Radius(RadiusMD)).
		Children(func() {
			// 标题
			ui.Text(locale.T("sideBulkTitle")).
				Style(style.FontSize(sidebarFontBind(TypeProse)), style.FontWeight(600), style.TextColor(primaryText))

			// 时间范围分段选择器
			ui.Text(locale.T("sideBulkLastActive")).
				Style(style.FontSize(sidebarFontBind(TypeFootnote)), style.TextColor(secondaryText))

			segments := make([]Segment, len(ranges))
			for i, r := range ranges {
				segments[i] = Segment{Label: r.label}
			}
			SegmentedFill("bulk-range-", rangeIdxSig, segments, func(idx int) {
				if idx < 0 || idx >= len(ranges) {
					return
				}
				s.mu.Lock()
				s.bulkRangeDays = ranges[idx].days
				s.mu.Unlock()
				s.publishSidebarLayout()
				s.invalidate()
			}).Label(locale.T("sideBulkLastActive"))

			// 包含置顶与包含已休眠复选项
			ui.Column().Key("bulk-checkboxes").
				Style(style.Gap(Space2), style.Padding(Space0, 0)).
				Children(func() {
					renderBulkCheckRow := func(key, label string, checked func() bool, toggle func()) {
						checkRow := ui.Row().Key(key).
							Style(
								style.Gap(Space3),
								style.Align(style.Center),
								style.Radius(RadiusXS),
								style.Hover(style.Background(style.Palette.Text.Alpha(0.08).Alpha(0.2))),
							).
							Label(label).
							Role(ui.RoleCheckBox).
							Checked(checked).
							Focusable()
						focusRing(checkRow)
						checkRow.OnClick(func() {
							toggle()
						})
						checkRow.Children(func() {
							ui.Box().Key(key+"-box").
								Style(
									style.Width(IconSM),
									style.Height(IconSM),
									style.Radius(RadiusXS),
									style.Align(style.Center),
									style.Justify(style.Center),
									style.When(checked, style.Background(style.Palette.Accent)),
									style.When(func() bool { return !checked() }, style.Of(
										style.BorderWidth(1),
										style.BorderColor(style.Palette.Border),
										style.Background(style.Palette.Text.Alpha(0.08).Alpha(0.1)),
									)),
								).
								Children(func() {
									ui.Show(checked, func() {
										ui.Icon(IconCheck()).
											Style(style.Width(sidebarBulkCheckIconSize), style.Height(sidebarBulkCheckIconSize), style.TextColor(style.Palette.AccentText))
									})
								})
							ui.Text(label).
								Style(style.FontSize(sidebarFontBind(TypeFootnote)), style.TextColor(primaryText))
						})
					}

					renderBulkCheckRow("bulk-check-pinned", locale.T("sideBulkIncludePinned"), func() bool {
						_ = layoutSig.Get()
						s.mu.Lock()
						v := s.bulkIncludePinned
						s.mu.Unlock()
						return v
					}, func() {
						s.mu.Lock()
						s.bulkIncludePinned = !s.bulkIncludePinned
						s.mu.Unlock()
						s.publishSidebarLayout()
						s.invalidate()
					})

					renderBulkCheckRow("bulk-check-dormant", locale.T("sideBulkIncludeDormant"), func() bool {
						_ = layoutSig.Get()
						s.mu.Lock()
						v := s.bulkIncludeDormant
						s.mu.Unlock()
						return v
					}, func() {
						s.mu.Lock()
						s.bulkIncludeDormant = !s.bulkIncludeDormant
						s.mu.Unlock()
						s.publishSidebarLayout()
						s.invalidate()
					})
				})

			// 预览文字
			ui.Text(func() string {
				preview := readPreview()
				if preview.skippedRunning > 0 {
					return locale.T("sideBulkPreviewSkipped", "count", len(preview.affected), "skipped", preview.skippedRunning)
				}
				return locale.T("sideBulkPreview", "count", len(preview.affected))
			}).
				Style(style.FontSize(sidebarFontBind(TypeFootnote)), style.TextColor(secondaryText), style.Padding(Space0, 0))

			// 底部操作按钮：标为已读与归档
			ui.Row().Key("bulk-popover-actions").
				Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(Space3)).
				Children(func() {
					Button(ButtonOpts{
						Key:      "bulk-mark-read",
						Text:     locale.T("sideBulkMarkRead"),
						Variant:  ButtonSecondary,
						Size:     ControlSM,
						Disabled: func() bool { return len(readPreview().affected) == 0 },
						OnClick: func() {
							preview := readPreview()
							var ids []string
							for _, th := range preview.affected {
								ids = append(ids, th.ID)
							}
							s.mu.Lock()
							s.bulkPopoverProjectID = ""
							s.mu.Unlock()
							s.publishSidebarLayout()
							s.bulkMarkRead(projectID, ids)
							s.invalidate()
						},
					})

					Button(ButtonOpts{
						Key:      "bulk-archive",
						Text:     locale.T("sideThreadArchive"),
						Variant:  ButtonPrimary,
						Size:     ControlSM,
						Disabled: func() bool { return len(readPreview().affected) == 0 },
						OnClick: func() {
							preview := readPreview()
							var ids []string
							for _, th := range preview.affected {
								ids = append(ids, th.ID)
							}
							s.mu.Lock()
							s.bulkPopoverProjectID = ""
							s.mu.Unlock()
							s.publishSidebarLayout()
							s.bulkArchive(projectID, ids)
							s.invalidate()
						},
					})
				})
		})
	// 阴影取统一浮层层级 ElevPopover，不再写死一档 rgba 阴影。
	card = applyElevation(card, ElevPopover)
}

func (s *chatState) lastBulkSignal() *ui.Signal[*lastBulkInfo] {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastBulkPub.sig == nil {
		s.lastBulkPub = newComparableSnapPub(s.lastBulk)
	}
	return s.lastBulkPub.sig
}

func (s *chatState) publishLastBulk() {
	s.mu.Lock()
	p := &s.lastBulkPub
	if p.sig == nil {
		s.mu.Unlock()
		return
	}
	seq, lb := p.nextLocked(), s.lastBulk
	s.mu.Unlock()
	p.post(s, seq, lb)
}

// renderBulkUndoNotice 在侧边栏底部栏上方渲染一条不透明撤销提示条。
func renderBulkUndoNotice(s *chatState) {
	sig := s.lastBulkSignal()
	ui.Show(func() bool {
		lb := sig.Get()
		return lb != nil && time.Since(lb.at) <= 10*time.Second
	}, func() {
		noticeText := func() string {
			lb := sig.Get()
			if lb == nil {
				return ""
			}
			switch lb.kind {
			case "archive":
				return locale.T("sideBulkNoticeArchive", "count", lb.count)
			case "dormant":
				return locale.T("sideBulkNoticeDormant", "count", lb.count)
			default:
				return locale.T("sideBulkNoticeRead", "count", lb.count)
			}
		}

		ui.Row().Key("sidebar-bulk-undo-notice").
			Style(style.Height(ControlLG), style.Margin(Space0, ListInset, Space1, ListInset), style.Padding(0, Space3), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Radius(RadiusSM), style.Align(style.Center)).
			Children(func() {
				ui.Text(noticeText).
					Style(style.FontSize(sidebarFontBind(TypeFootnote)), style.TextColor(style.Palette.Text), style.Grow(1), style.SingleLine(true))

				ui.Show(func() bool {
					lb := sig.Get()
					return lb != nil && len(lb.undo) > 0
				}, func() {
					Button(ButtonOpts{
						Key:     "bulk-undo",
						Text:    locale.T("sideBulkUndo"),
						Size:    ControlXS,
						Variant: ButtonSecondary,
						OnClick: func() {
							s.undoLastBulk()
						},
					})
				})
			})
	})
}

// bulkMarkRead 批量标记项目内指定会话为已读。
func (s *chatState) bulkMarkRead(projectID string, threadIDs []string) {
	if len(threadIDs) == 0 {
		return
	}
	go func() {
		ctx := context.Background()
		err := s.client.BulkMarkRead(ctx, projectID, threadIDs)
		if err != nil {
			s.setToast(locale.T("sideBulkMarkReadFailed", "err", err.Error()))
			return
		}
		s.mu.Lock()
		targetMap := make(map[string]bool, len(threadIDs))
		for _, id := range threadIDs {
			targetMap[id] = true
		}
		if list, ok := s.threadsByProj[projectID]; ok {
			for i := range list {
				if targetMap[list[i].ID] {
					list[i].HasUnread = false
				}
			}
		}
		for i := range s.threads {
			if targetMap[s.threads[i].ID] {
				s.threads[i].HasUnread = false
			}
		}
		// 「标记为已读」等同于用户已经查看过：完成小红点一并撤掉。
		for _, id := range threadIDs {
			s.clearTurnFinishedLocked(id)
		}
		s.lastBulk = &lastBulkInfo{
			projectID: projectID,
			kind:      "read",
			count:     len(threadIDs),
			at:        time.Now(),
		}
		s.mu.Unlock()
		s.scheduleLastBulkExpiry()
		s.publishCatalog()
		s.invalidate()
	}()
}

// bulkArchive 批量归档项目内指定会话。
func (s *chatState) bulkArchive(projectID string, threadIDs []string) {
	if len(threadIDs) == 0 {
		return
	}
	go func() {
		ctx := context.Background()
		token, err := s.client.BulkArchive(ctx, projectID, threadIDs)
		if err != nil {
			s.setToast(locale.T("sideBulkArchiveFailed", "err", err.Error()))
			return
		}
		s.mu.Lock()
		targetMap := make(map[string]bool, len(threadIDs))
		for _, id := range threadIDs {
			targetMap[id] = true
		}
		if list, ok := s.threadsByProj[projectID]; ok {
			var remaining []Thread
			for _, th := range list {
				if !targetMap[th.ID] {
					remaining = append(remaining, th)
				}
			}
			s.threadsByProj[projectID] = remaining
		}
		var remainingAll []Thread
		for _, th := range s.threads {
			if !targetMap[th.ID] {
				remainingAll = append(remainingAll, th)
			}
		}
		s.threads = remainingAll
		// 批量归档会从列表里删掉会话，待处理请求集合需要重算。
		s.bumpThreadsRuntimeLocked()
		clearedSelection := false
		if targetMap[s.selectedThreadID] {
			s.selectedThreadID = ""
			clearedSelection = true
			stopStewardTaskWatchLocked(s)
		}
		s.lastBulk = &lastBulkInfo{
			projectID: projectID,
			undo:      bulkUndoForToken(projectID, token),
			kind:      "archive",
			count:     len(threadIDs),
			at:        time.Now(),
		}
		s.mu.Unlock()
		if clearedSelection {
			s.afterSelectionChange()
		}
		s.scheduleLastBulkExpiry()
		s.publishCatalog()
		s.invalidate()
	}()
}

// archiveThreadWithUndo 归档单条会话：成功后记录撤销令牌，
// 10 秒内可从侧边栏撤销条或项目右键菜单撤销；归档当前选中会话时清空选中与消息态。
func (s *chatState) archiveThreadWithUndo(projectID, threadID string) {
	if threadID == "" {
		return
	}
	go func() {
		token, err := s.client.ArchiveThreadWithUndo(threadID)
		if err != nil {
			s.setToast(locale.T("sideBulkArchiveFailed", "err", err.Error()))
			return
		}
		s.mu.Lock()
		if list, ok := s.threadsByProj[projectID]; ok {
			var remaining []Thread
			for _, th := range list {
				if th.ID != threadID {
					remaining = append(remaining, th)
				}
			}
			s.threadsByProj[projectID] = remaining
		}
		var remainingAll []Thread
		for _, th := range s.threads {
			if th.ID != threadID {
				remainingAll = append(remainingAll, th)
			}
		}
		s.threads = remainingAll
		// 归档会从列表里删掉会话，待处理请求集合需要重算。
		s.bumpThreadsRuntimeLocked()
		clearedSelection := false
		if s.selectedThreadID == threadID {
			s.selectedThreadID = ""
			clearedSelection = true
			stopStewardTaskWatchLocked(s)
			s.messages = nil
			s.messagesRev++
			s.approvals = nil
			s.threadUsage = ThreadUsage{Turns: make(map[int]TokenUsage)}
			if s.watchStop != nil {
				s.watchStop()
				s.watchStop = nil
			}
		}
		// 后端未登记撤销（token 为空）时不显示撤销条，避免出现点了无效的按钮。
		if token != "" {
			s.lastBulk = &lastBulkInfo{
				projectID: projectID,
				undo:      bulkUndoForToken(projectID, token),
				kind:      "archive",
				count:     1,
				at:        time.Now(),
			}
		}
		s.mu.Unlock()
		if clearedSelection {
			s.afterSelectionChange()
			s.publishTimeline()
		}
		if token != "" {
			s.scheduleLastBulkExpiry()
		}
		s.publishCatalog()
		s.invalidate()
	}()
}

// markDormantWithUndo 休眠单条会话：成功后原地标记休眠并记录撤销令牌，
// 10 秒内可从侧边栏撤销条或项目右键菜单撤销。
func (s *chatState) markDormantWithUndo(projectID, threadID string) {
	if threadID == "" {
		return
	}
	go func() {
		token, err := s.client.MarkDormantWithUndo(threadID)
		if err != nil {
			s.setToast(locale.T("sideBulkDormantFailed", "err", err.Error()))
			return
		}
		s.mu.Lock()
		if list, ok := s.threadsByProj[projectID]; ok {
			for i := range list {
				if list[i].ID == threadID {
					list[i].Dormant = true
				}
			}
			s.threadsByProj[projectID] = SortThreads(list)
		}
		for i := range s.threads {
			if s.threads[i].ID == threadID {
				s.threads[i].Dormant = true
			}
		}
		s.threads = SortThreads(s.threads)
		// 后端未登记撤销（token 为空）时不显示撤销条，避免出现点了无效的按钮。
		if token != "" {
			s.lastBulk = &lastBulkInfo{
				projectID: projectID,
				undo:      bulkUndoForToken(projectID, token),
				kind:      "dormant",
				count:     1,
				at:        time.Now(),
			}
		}
		s.mu.Unlock()
		if token != "" {
			s.scheduleLastBulkExpiry()
		}
		s.publishCatalog()
		s.invalidate()
		s.playDormantChime()
	}()
}

func bulkUndoForToken(projectID, token string) []bulkUndoOp {
	if token == "" {
		return nil
	}
	return []bulkUndoOp{{projectID, token}}
}

// undoLastBulk 撤销最近一次批量操作。
func (s *chatState) undoLastBulk() {
	s.mu.Lock()
	lb := s.lastBulk
	if lb == nil {
		s.mu.Unlock()
		return
	}
	if time.Since(lb.at) > 10*time.Second {
		s.lastBulk = nil
		s.mu.Unlock()
		s.publishLastBulk()
		s.setToast(locale.T("sideBulkUndoExpired"))
		s.invalidate()
		return
	}
	ops := lb.undo
	if len(ops) == 0 {
		s.mu.Unlock()
		return
	}
	s.lastBulk = nil
	s.mu.Unlock()
	s.publishLastBulk()

	go func() {
		ctx := context.Background()
		var firstErr error
		var failed, retry []bulkUndoOp
		projects := make(map[string]bool)
		for _, op := range ops {
			projects[op.projectID] = true
			if err := s.client.UndoBulkOperation(ctx, op.projectID, op.token); err != nil {
				failed = append(failed, op)
				if firstErr == nil {
					firstErr = err
				}
				if !strings.Contains(strings.ToLower(err.Error()), "expire") && !strings.Contains(err.Error(), "过期") {
					retry = append(retry, op)
				}
			}
		}
		for projectID := range projects {
			threads, err := s.client.Threads(ctx, projectID)
			if err == nil {
				s.mu.Lock()
				s.threadsByProj[projectID] = SortThreads(threads)
				var all []Thread
				for _, list := range s.threadsByProj {
					all = append(all, list...)
				}
				s.threads = SortThreads(all)
				s.bumpThreadsRuntimeLocked()
				s.mu.Unlock()
			}
		}
		if len(projects) > 0 {
			s.publishCatalog()
		}
		if firstErr != nil {
			errMsg := firstErr.Error()
			expired := strings.Contains(strings.ToLower(errMsg), "expire") || strings.Contains(errMsg, "过期")
			if expired {
				errMsg = locale.T("sideBulkUndoExpired")
			}
			if len(retry) > 0 {
				s.mu.Lock()
				installed := s.lastBulk == nil
				if installed {
					next := *lb
					next.undo = retry
					next.count = len(retry)
					s.lastBulk = &next
				}
				s.mu.Unlock()
				if installed {
					s.scheduleLastBulkExpiry()
				}
			}
			if len(failed) == len(ops) {
				if expired {
					s.setToast(locale.T("sideBulkUndoExpired"))
				} else {
					s.setToast(locale.T("sideBulkUndoFailed", "err", errMsg))
				}
			} else {
				s.setToast(locale.T("sideBulkUndoPartial", "done", len(ops)-len(failed), "failed", len(failed), "err", errMsg))
			}
		}
		s.invalidate()
	}()
}

// scheduleLastBulkExpiry 调度 10 秒后自动清除撤销条。
func (s *chatState) scheduleLastBulkExpiry() {
	s.publishLastBulk()
	time.AfterFunc(10*time.Second, func() {
		s.mu.Lock()
		if s.lastBulk != nil && time.Since(s.lastBulk.at) >= 10*time.Second {
			s.lastBulk = nil
		}
		s.mu.Unlock()
		if c := s.uiContext(); c != nil {
			c.Post(func() {
				s.publishLastBulk()
				s.invalidate()
			})
		}
	})
}

// handleSearchKey 处理搜索栏中的键盘事件（上下键导航高亮，回车选中会话）。
func (s *chatState) handleSearchKey(k ui.TextKey, matches []Thread) bool {
	if len(matches) == 0 {
		return false
	}
	if k.Key == ui.KeyUp {
		s.mu.Lock()
		if s.searchHighlightIndex > 0 {
			s.searchHighlightIndex--
		} else {
			s.searchHighlightIndex = 0
		}
		s.mu.Unlock()
		s.publishSidebarLayout()
		s.invalidate()
		return true
	}
	if k.Key == ui.KeyDown {
		s.mu.Lock()
		if s.searchHighlightIndex < len(matches)-1 {
			s.searchHighlightIndex++
		} else {
			s.searchHighlightIndex = len(matches) - 1
		}
		s.mu.Unlock()
		s.publishSidebarLayout()
		s.invalidate()
		return true
	}
	if k.Key == ui.KeyEnter {
		s.mu.Lock()
		idx := s.searchHighlightIndex
		var targetID string
		if idx >= 0 && idx < len(matches) {
			targetID = matches[idx].ID
		}
		s.searchFocusInput = true
		s.mu.Unlock()
		bumpSidebarSearchFocusSignal(s)
		if targetID != "" {
			s.closeWorkspace()
			s.selectThread(targetID)
		}
		s.invalidate()
		return true
	}
	return false
}
