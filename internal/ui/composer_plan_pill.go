package mcodeui

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// planPillBuilds 仅用于测试观测 buildPlanPillView 的实际构建次数。
var planPillBuilds atomic.Uint64

// 待办进度条：最新一份待办清单（TodoWrite / update_plan 工具）还没做完时，
// 在输入卡片正上方常驻一条，显示「进度环 · 完成数/总数 · 进行中那一项」，
// 点条头在原位展开完整清单（每项带状态图标，超出高度可滚动）。

const (
	// planPillBadgeSize 是进度环的边长。
	planPillBadgeSize float32 = 16
	// planPillMaxCurrentOps 是进行中待办项下最多展示的工具操作条数。
	planPillMaxCurrentOps = 1
	// planPillStatusIconSize 是已完成对勾图标的边长，宽度同时对齐待办图标槽。
	planPillStatusIconSize float32 = 11
)

// planOpItem 是待办当前步下的一次工具操作摘要。
type planOpItem struct {
	Name     string       // 工具名或动词
	Target   string       // 简短目标（文件路径或命令摘要）
	Category toolCategory // 工具类别，决定图标
	Command  bool         // 是否为命令类工具
}

// planPillView 是一帧待办进度胶囊要展示的内容。
type planPillView struct {
	Visible    bool         // 是否显示待办条（清单还没做完）
	Complete   bool         // 清单刚全部完成（Visible 为 false）：条只在已显示时停留片刻
	Items      []todoItem   // 最新一份待办清单
	Done       int          // 已完成项数
	Total      int          // 总项数
	Current    string       // 进行中那一项的正文（没有进行中项时取第一项未完成的）
	Running    bool         // 会话是否正在运行，决定进行中图标是否转动
	CurrentOps []planOpItem // 当前步开始之后的最近若干条工具操作
}

// fraction 返回完成比例，用于画进度环。
func (v planPillView) fraction() float64 {
	if v.Total <= 0 {
		return 0
	}
	return float64(v.Done) / float64(v.Total)
}

// isTodoToolMessage 判断一条消息是否为工具调用消息（待办清单只会出现在工具消息里）。
func isTodoToolMessage(m Message) bool {
	return m.Role == "tool" || m.Kind == "tool"
}

var claudeTaskIDPattern = regexp.MustCompile(`Task #([0-9]+)`)

type claudeTaskAccumulator struct {
	items         []todoItem
	ids           []string
	inProgressMsg []int
	created       int
}

func (a *claudeTaskAccumulator) add(m Message) bool {
	return a.addAt(m, -1)
}

func (a *claudeTaskAccumulator) addAt(m Message, msgIdx int) bool {
	if !isTodoToolMessage(m) {
		return false
	}
	create := strings.EqualFold(m.ToolName, "TaskCreate")
	if !create && !strings.EqualFold(m.ToolName, "TaskUpdate") {
		return false
	}
	var input struct {
		TaskID  string  `json:"taskId"`
		Subject *string `json:"subject"`
		Status  string  `json:"status"`
	}
	if json.Unmarshal([]byte(m.ToolInput), &input) != nil {
		return true
	}
	if create {
		a.created++
		id := strconv.Itoa(a.created)
		if _, output, ok := strings.Cut(m.Text, "\n"); ok {
			if match := claudeTaskIDPattern.FindStringSubmatch(output); match != nil {
				id = match[1]
			}
		}
		text := ""
		if input.Subject != nil {
			text = *input.Subject
		}
		a.ids = append(a.ids, id)
		a.items = append(a.items, todoItem{Text: text, Status: "pending"})
		a.inProgressMsg = append(a.inProgressMsg, -1)
		return true
	}
	for j, id := range a.ids {
		if id != input.TaskID {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(input.Status), "deleted") {
			a.ids = append(a.ids[:j], a.ids[j+1:]...)
			a.items = append(a.items[:j], a.items[j+1:]...)
			a.inProgressMsg = append(a.inProgressMsg[:j], a.inProgressMsg[j+1:]...)
			break
		}
		if input.Subject != nil {
			a.items[j].Text = *input.Subject
		}
		if input.Status != "" {
			st := normalizeTodoStatus(input.Status)
			a.items[j].Status = st
			if st == "in_progress" {
				a.inProgressMsg[j] = msgIdx
			} else {
				a.inProgressMsg[j] = -1
			}
		}
		break
	}
	return true
}

// claudeTaskPlanWithStarts 同时返回每条任务最近一次标为进行中的消息下标。
func claudeTaskPlanWithStarts(msgs []Message) ([]todoItem, []int, int) {
	var tasks claudeTaskAccumulator
	last := -1
	for i, m := range msgs {
		if tasks.addAt(m, i) {
			last = i
		}
	}
	return tasks.items, tasks.inProgressMsg, last
}

func mayCollapseTodoMessage(m Message) bool {
	return mayHaveTodoItems(m) || (isTodoToolMessage(m) && (strings.EqualFold(m.ToolName, "TaskCreate") || strings.EqualFold(m.ToolName, "TaskUpdate")))
}

// collapseTodoMessages 保留每轮各类待办的最后一条，Claude 任务跨轮累计。
func collapseTodoMessages(messages []Message) []Message {
	// 无任何待办或 Claude 任务工具消息时零分配直接返回原切片，避免流式帧高频拷贝整张切片。
	hasTodo := false
	for i := range messages {
		if mayCollapseTodoMessage(messages[i]) {
			hasTodo = true
			break
		}
	}
	if !hasTodo {
		return messages
	}
	result := make([]Message, 0, len(messages))
	keep := make([]bool, 0, len(messages))
	var tasks claudeTaskAccumulator
	lastPlan, lastTask := -1, -1
	flushTask := func() {
		if lastTask < 0 {
			return
		}
		if len(tasks.items) == 0 {
			keep[lastTask] = false
			return
		}
		todos := make([]map[string]string, 0, len(tasks.items))
		for _, item := range tasks.items {
			todos = append(todos, map[string]string{"content": item.Text, "status": item.Status})
		}
		input, _ := json.Marshal(map[string]any{"todos": todos})
		result[lastTask].ToolInput = string(input)
	}
	for _, m := range messages {
		if m.Role == "user" {
			flushTask()
			lastPlan, lastTask = -1, -1
		}
		result = append(result, m)
		keep = append(keep, true)
		idx := len(result) - 1
		if tasks.add(m) {
			if lastTask >= 0 {
				keep[lastTask] = false
			}
			lastTask = idx
		} else if isTodoToolMessage(m) {
			if _, ok := todoItemsFromMessage(m); ok {
				if lastPlan >= 0 {
					keep[lastPlan] = false
				}
				lastPlan = idx
			}
		}
	}
	flushTask()
	filtered := make([]Message, 0, len(result))
	for i, m := range result {
		if keep[i] {
			filtered = append(filtered, m)
		}
	}
	return filtered
}

func latestTodoPlanWithStarts(msgs []Message) (items []todoItem, latestIdx int, taskStarts []int, taskIndex int) {
	tasks, starts, taskIdx := claudeTaskPlanWithStarts(msgs)
	for i := len(msgs) - 1; i > taskIdx; i-- {
		m := msgs[i]
		if !isTodoToolMessage(m) {
			continue
		}
		if parsed, ok := todoItemsFromMessage(m); ok {
			return parsed, i, starts, taskIdx
		}
	}
	return tasks, taskIdx, starts, taskIdx
}

// todoPlanProgress 统计待办清单的已完结数与总项数（含已跳过项）。
func todoPlanProgress(items []todoItem) (done, total int) {
	for _, it := range items {
		if isTodoDoneStatus(it.Status) {
			done++
		}
	}
	return done, len(items)
}

// todoPlanCurrentText 返回当前进行中那一项的正文；没有进行中项时按 pending -> failed 回退，
// 全部完结时返回空文本。
func todoPlanCurrentText(items []todoItem) string {
	if idx := planCurrentIndex(items); idx >= 0 {
		return items[idx].Text
	}
	return ""
}

// lastUserMessageIndex 返回最后一条真正用户消息的下标，没有时返回 -1（子代理 bee 汇报不算用户消息）。
func lastUserMessageIndex(msgs []Message) int {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" && !isSwarmReportMessage(msgs[i]) {
			return i
		}
	}
	return -1
}

// buildPlanPillView 汇总一帧胶囊要展示的内容。
func buildPlanPillView(msgs []Message, running bool) planPillView {
	planPillBuilds.Add(1)
	items, idx, taskStarts, taskIndex := latestTodoPlanWithStarts(msgs)
	if len(items) == 0 || idx < 0 {
		return planPillView{}
	}
	done, total := todoPlanProgress(items)
	if !running && idx <= lastUserMessageIndex(msgs) {
		return planPillView{}
	}
	if done >= total {
		return planPillView{Complete: true, Items: items, Done: done, Total: total}
	}
	return planPillView{
		Visible:    true,
		Items:      items,
		Done:       done,
		Total:      total,
		Current:    todoPlanCurrentText(items),
		Running:    running,
		CurrentOps: planCurrentOps(msgs, items, idx, taskStarts, taskIndex),
	}
}

// overlayMergedBees 用已合入工作区的 bee 覆盖待办条里对应的未完成项：
// 复制 view.Items 后将匹配到非空 Merged bee.Task 的非 completed 项置为 completed，
// 有改动时重算进度、当前项与可见/完成状态；无改动时原样返回 view。
func overlayMergedBees(view planPillView, bees []SwarmBee) planPillView {
	if len(view.Items) == 0 || len(bees) == 0 {
		return view
	}
	var mergedTasks map[string]struct{}
	for _, b := range bees {
		if !b.Merged {
			continue
		}
		if task := strings.TrimSpace(b.Task); task != "" {
			if mergedTasks == nil {
				mergedTasks = make(map[string]struct{}, len(bees))
			}
			mergedTasks[task] = struct{}{}
		}
	}
	if len(mergedTasks) == 0 {
		return view
	}
	var items []todoItem
	changed := false
	for i, item := range view.Items {
		if isTodoDoneStatus(item.Status) {
			continue
		}
		if _, ok := mergedTasks[strings.TrimSpace(item.Text)]; !ok {
			continue
		}
		if !changed {
			items = append([]todoItem(nil), view.Items...)
			changed = true
		}
		items[i].Status = "completed"
	}
	if !changed {
		return view
	}
	done, total := todoPlanProgress(items)
	if done >= total {
		return planPillView{Complete: true, Items: items, Done: done, Total: total}
	}
	view.Visible = true
	view.Complete = false
	view.Items = items
	view.Done = done
	view.Total = total
	view.Current = todoPlanCurrentText(items)
	return view
}

// isPlanTodoTool 判断工具消息是否属于待办清单工具本身，用于从当前步操作列表里排除。
func isPlanTodoTool(m Message) bool {
	if !isTodoToolMessage(m) {
		return false
	}
	if _, ok := todoItemsFromMessage(m); ok {
		return true
	}
	switch toolNameKey(toolMessageName(m)) {
	case "todowrite", "updateplan", "updatesteps", "taskcreate", "taskupdate":
		return true
	}
	return false
}

// planCurrentOps 取最近一条把当前进行中项标为 in_progress 的待办消息，
// 收集它之后的工具调用消息（排除待办工具本身），最多保留最近 planPillMaxCurrentOps 条。
func planCurrentOps(msgs []Message, items []todoItem, latestIdx int, taskStarts []int, taskIndex int) []planOpItem {
	currentIdx := -1
	currentText := ""
	for i, it := range items {
		if it.Status == "in_progress" {
			currentIdx = i
			currentText = it.Text
			break
		}
	}
	if currentIdx < 0 {
		return nil
	}

	startIdx := -1
	if latestIdx == taskIndex {
		if currentIdx < len(taskStarts) {
			startIdx = taskStarts[currentIdx]
		}
	} else {
		for i := latestIdx; i > taskIndex; i-- {
			m := msgs[i]
			if !isTodoToolMessage(m) {
				continue
			}
			prevItems, ok := todoItemsFromMessage(m)
			if !ok {
				continue
			}
			for _, it := range prevItems {
				if it.Text == currentText && it.Status == "in_progress" {
					startIdx = i
					break
				}
			}
			if startIdx >= 0 {
				break
			}
		}
	}
	if startIdx < 0 {
		return nil
	}

	var ops []planOpItem
	for i := startIdx + 1; i < len(msgs); i++ {
		m := msgs[i]
		if !isTodoToolMessage(m) || isPlanTodoTool(m) {
			continue
		}
		ops = append(ops, buildPlanOpItem(m))
	}
	if len(ops) > planPillMaxCurrentOps {
		ops = ops[len(ops)-planPillMaxCurrentOps:]
	}
	return ops
}

// buildPlanOpItem 复用时间线工具行标题/摘要函数提取单条工具操作的工具名与简短目标。
func buildPlanOpItem(m Message) planOpItem {
	verb, target, _ := toolCallTitle(m)
	name := strings.TrimSpace(toolMessageName(m))
	category := classifyToolCategory(name)
	isCmd := parseCommandToolInfo(m).IsCommand || category == toolCategoryCommand
	shortTarget := target
	switch {
	case isCmd, category == toolCategoryRead, category == toolCategoryEdit, category == toolCategorySearch:
		shortTarget = toolChipShortTitle(m, verb, target)
	default:
		if verb != "" {
			name = verb
		}
		shortTarget = truncateCommandLine(target, 48)
	}
	if verb != "" && (category != toolCategoryOther || isCmd) {
		name = verb
	}
	if name == "" {
		name = locale.T("cmpPlanToolFallback")
	}
	return planOpItem{
		Name:     name,
		Target:   shortTarget,
		Category: category,
		Command:  isCmd,
	}
}

const (
	// planBarListMaxHeight 是展开清单的最大高度，超出部分滚动。
	planBarListMaxHeight float32 = 154
	// planBarFadeHeight 是清单滚动区上下渐隐遮罩的高度。
	planBarFadeHeight float32 = 16
	// planBarDoneHold 是全部完成后条停留的时间，之后收起消失。
	planBarDoneHold = 2400 * time.Millisecond
)

// composerAttachedTrayBg 返回输入卡片上方依附区的柔和阶梯底色，与输入编辑区形成层次区分。
func composerAttachedTrayBg() style.Color {
	return buttonOverlay(ThemeComposerBackground(), ThemeOverlayHover())
}

// resetPlanBar 把待办条的展开、停留与行展开状态复位（条消失或换会话时调用）。
func (v *composerViewState) resetPlanBar() {
	v.planPillOpen = false
	v.planBarShown = false
	v.planBarHiding = false
	v.planBarDoneAt = time.Time{}
	v.planBarRowOpen = nil
	if v.planBarScroll != nil {
		v.planBarScroll.ScrollTo(0, 0)
	}
}

// planCurrentIndex 返回当前项下标：依次取首个 in_progress、首个 pending、首个 failed；全部完结时返回 -1。
func planCurrentIndex(items []todoItem) int {
	for i, it := range items {
		if it.Status == "in_progress" {
			return i
		}
	}
	for i, it := range items {
		if it.Status == "pending" {
			return i
		}
	}
	for i, it := range items {
		if it.Status == "failed" {
			return i
		}
	}
	return -1
}

type planPillSnap struct {
	view planPillView
	ok   bool
}

func planPillSnapEqual(a, b planPillSnap) bool {
	if a.ok != b.ok {
		return false
	}
	if !a.ok {
		return true
	}
	if a.view.Visible != b.view.Visible ||
		a.view.Complete != b.view.Complete ||
		a.view.Done != b.view.Done ||
		a.view.Total != b.view.Total ||
		a.view.Current != b.view.Current ||
		len(a.view.Items) != len(b.view.Items) {
		return false
	}
	for i := range a.view.Items {
		if a.view.Items[i] != b.view.Items[i] {
			return false
		}
	}
	return true
}

type composerPlanBarHandle struct {
	visible *ui.Signal[bool]
	render  func()
}

// setupComposerPlanBar 构造待办条的可见信号与扁平内段渲染函数，供复合停靠容器拼接；
// 清单没做完时常驻，可见清单变成全部完成后停留 planBarDoneHold 再收起，打开时已全部完成则不显示。
func setupComposerPlanBar(s *chatState, threadID string) composerPlanBarHandle {
	// 浮动面板里的子代理输入框空间太小，不显示待办条。
	if s == nil || s.embeddedBee {
		return composerPlanBarHandle{visible: ui.NewSignal(false), render: func() {}}
	}
	c := ui.Current()
	var openSig *ui.Signal[bool]
	ui.Shortcut(0, ui.KeyEscape, func() {
		if s.composerView.planPillOpen {
			s.composerView.planPillOpen = false
			openSig.Set(false)
		}
	})

	planMemo := ui.NewMemoFunc(func() planPillSnap {
		_ = s.timelineSignal().Get()
		_ = s.catalogSignal().Get()
		_ = s.composerAuxSignal().Get()
		view, ok := composerPlanView(s, threadID)
		return planPillSnap{view: view, ok: ok}
	}, planPillSnapEqual)

	var showSig *ui.Signal[bool]
	var cancelHold func()
	clearHold := func() {
		if cancelHold != nil {
			cancelHold()
			cancelHold = nil
		}
	}
	ui.OnCleanup(clearHold)

	syncPlanBar := func() bool {
		v := &s.composerView
		cur := planMemo.Peek()
		view, ok := cur.view, cur.ok
		switch {
		case ok && view.Visible:
			clearHold()
			v.planBarShown, v.planBarThread, v.planBarTotal = true, threadID, view.Total
			v.planBarDoneAt, v.planBarHiding = time.Time{}, false
			return true
		case ok && view.Complete && v.planBarShown && v.planBarThread == threadID && v.planBarTotal == view.Total:
			if v.planBarDoneAt.IsZero() {
				v.planBarDoneAt = c.Now()
			}
			if rest := planBarDoneHold - c.Now().Sub(v.planBarDoneAt); rest > 0 {
				if !v.planBarHiding {
					if cancelHold == nil {
						cancelHold = c.After(rest, func() {
							cancelHold = nil
							v.planBarHiding = true
							showSig.Set(false)
						})
					}
					return true
				}
			} else {
				clearHold()
				v.planBarHiding = true
			}
		default:
			clearHold()
			if v.planBarShown || v.planPillOpen {
				v.resetPlanBar()
				if openSig != nil && openSig.Peek() {
					openSig.Set(false)
				}
			}
		}
		return false
	}
	showSig = ui.NewSignal(syncPlanBar())
	openSig = ui.NewSignal(s.composerView.planPillOpen)
	var planVer uint64
	watchChange(func() uint64 {
		_ = planMemo.Get()
		planVer++
		return planVer
	}, func(_, _ uint64) {
		visible := syncPlanBar()
		if showSig.Peek() != visible {
			showSig.Set(visible)
		}
	})

	wrapMotion := motionTransition(ui.Transition{
		Animation: ui.Animation{Duration: DurBase, Ease: motionEaseStandard},
		Opacity:   true,
	}, style.Attr{}, style.Of(
		style.Collapse(true),
		style.Opacity(0),
	))

	v := &s.composerView
	render := func() {
		ui.Show(showSig, func() {
			ui.OnCleanup(func() {
				if v.planBarHiding {
					v.resetPlanBar()
					openSig.Set(false)
				}
			})
			ui.Column().Key("composer-plan-bar").
				Style(
					style.Width(style.Fill),
					style.NoShrink(true),
					style.Overflow(style.Clip),
					wrapMotion,
				).
				Children(func() {
					ui.Column().Key("composer-plan-bar-strip").
						Style(style.Width(style.Fill), style.NoShrink(true)).
						Children(func() {
							ui.Show(func() bool { return planMemo.Get().ok }, func() {
								ui.Column().Style(style.Width(style.Fill)).Children(func() {
									renderPlanBarHead(s, planMemo, openSig)
									motionUnfoldBody("composer-plan-bar-body", openSig, func() {
										renderPlanBarList(s, planMemo)
									})
								})
							})
						})
				})
		})
	}
	return composerPlanBarHandle{visible: showSig, render: render}
}

// renderComposerPlanBar 在输入卡片正上方渲染独立待办条（供独立视图与单测复用）。
func renderComposerPlanBar(s *chatState, threadID string) {
	h := setupComposerPlanBar(s, threadID)
	trayExitMotion := motionTransition(ui.Transition{
		Animation: ui.Animation{Duration: DurBase, Ease: motionEaseStandard},
		Opacity:   true,
	}, style.Attr{}, style.Of(
		style.Collapse(true),
		style.Opacity(0),
	))
	ui.Show(h.visible, func() {
		ui.Column().Key("composer-plan-bar-standalone").
			Style(
				style.Width(style.Fill),
				style.NoShrink(true),
				style.Radius(RadiusLG, RadiusLG, 0, 0),
				style.BorderWidth(Hairline, Hairline, 0, Hairline),
				style.BorderColor(style.Palette.Border),
				style.Background(composerAttachedTrayBg),
				style.Overflow(style.Clip),
				trayExitMotion,
			).
			Children(h.render)
	})
}

// renderPlanBarHead 渲染条头：进度环、完成数、当前项与 chevron；点击展开或收起。
func renderPlanBarHead(s *chatState, planMemo *ui.Memo[planPillSnap], openSig *ui.Signal[bool]) {
	v := &s.composerView
	headMotion := motionTransition(ui.Transition{
		Animation: ui.Animation{Duration: DurFast, Ease: EaseOut},
		Colors:    true,
	}, style.Attr{}, style.Attr{})
	turn := motionAnimateTo(func() float32 {
		if openSig.Get() {
			return 0
		}
		return 1
	}, DurBase, EaseOut)

	head := ui.ButtonBase().Key("composer-plan-bar-head").
		Label(func() string {
			view := planMemo.Get().view
			return locale.T("cmpPlanProgress", "done", view.Done, "total", view.Total)
		}).
		Style(
			style.Width(style.Fill),
			style.Height(ControlLG),
			style.Padding(0, Space4),
			style.Background(style.Transparent),
			style.Hover(style.Background(style.Palette.Text.Alpha(0.05))),
			headMotion,
		).
		OnClick(func() {
			v.planPillOpen = !v.planPillOpen
			openSig.Set(v.planPillOpen)
			if v.planPillOpen {
				// 展开时让当前项落在第二行。
				view := planMemo.Peek().view
				v.planBarScrollState().ScrollTo(0, float32(max(planCurrentIndex(view.Items)-1, 0))*RowHeight)
			} else {
				v.planBarRowOpen = nil
			}
		})
	focusRing(head)
	head.Children(func() {
		ui.Row().Key("composer-plan-bar-head-content").
			Style(style.Width(style.Fill), style.Gap(composerCapsuleGap), style.Align(style.Center)).
			Children(func() {
				ui.Show(func() bool { return planMemo.Get().view.Complete }, func() {
					ui.Box().Key("composer-plan-bar-done").Style(style.Width(planPillBadgeSize), style.Height(planPillBadgeSize), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
						ui.Icon(IconCheck()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.Success))
					})
				}, func() {
					// 进度环复用输入框底栏上下文用量表的圆弧画法，尺寸缩到 16pt。
					ui.Image(func() ui.ImageSource {
						return makeContextMeterSVG(isDark(), planMemo.Get().view.fraction(), false)
					}).
						Fit(ui.Contain).
						Style(style.Width(planPillBadgeSize), style.Height(planPillBadgeSize), style.NoShrink(true))
				})
				ui.Text(func() string {
					view := planMemo.Get().view
					return fmt.Sprintf("%d/%d", view.Done, view.Total)
				}).
					Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontFeatures("tnum"), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
				ui.Text(func() string {
					view := planMemo.Get().view
					if view.Complete {
						return locale.T("cmpPlanAllDone")
					}
					return view.Current
				}).
					Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Grow(1), style.MinWidth(0), style.Ellipsis("…"))
				ui.Icon(IconChevronDown()).
					Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted), style.NoShrink(true), style.Rotate(func() float32 { return float32(180 * turn.Get()) }))
			})
	})
}

type planBarRowItem struct {
	index   int
	item    todoItem
	running bool
	withOps bool
	ops     []planOpItem
}

// renderPlanBarList 渲染展开的清单：行高 RowHeight，最高 planBarListMaxHeight，
// 滚动区上下在还有内容时画渐隐遮罩。
func renderPlanBarList(s *chatState, planMemo *ui.Memo[planPillSnap]) {
	v := &s.composerView
	scroll := v.planBarScrollState()
	rowItems := ui.NewMemoFunc(func() []planBarRowItem {
		view := planMemo.Get().view
		out := make([]planBarRowItem, len(view.Items))
		shownOps := false
		for i, it := range view.Items {
			withOps := !shownOps
			var ops []planOpItem
			if it.Status == "in_progress" {
				if withOps {
					ops = view.CurrentOps
				}
				shownOps = true
			}
			out[i] = planBarRowItem{
				index:   i,
				item:    it,
				running: view.Running,
				withOps: withOps,
				ops:     ops,
			}
		}
		return out
	}, nil)
	ui.Column().Key("composer-plan-bar-list").Style(style.Width(style.Fill), style.Padding(0, Space2, Space1, Space2)).Children(func() {
		ui.Column().Key("composer-plan-bar-list-host").Style(style.Width(style.Fill)).Children(func() {
			ui.ScrollView().Key("composer-plan-bar-scroll").
				Style(style.Width(style.Fill), style.MaxHeight(planBarListMaxHeight)).
				TrackScroll(scroll).
				Children(func() {
					ui.Column().Key("composer-plan-bar-rows").Style(style.Width(style.Fill)).Children(func() {
						ui.ForStore(rowItems, func(r planBarRowItem) int { return r.index }, func(row *ui.Store[planBarRowItem]) {
							renderPlanBarRow(s, row)
						})
					})
				})
			ui.Show(func() bool { return scroll.Y() > 2 }, func() {
				renderPlanBarFade("composer-plan-bar-fade-top", true)
			})
			ui.Show(func() bool { return scroll.MaxY()-scroll.Y() > 2 }, func() {
				renderPlanBarFade("composer-plan-bar-fade-bottom", false)
			})
		})
	})
}

// renderPlanBarFade 在滚动区的上沿或下沿画一条渐隐遮罩（不拦截点击与滚轮）。
func renderPlanBarFade(key string, top bool) {
	st := style.Of(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Height(planBarFadeHeight))
	angle := float32(0)
	if top {
		st = style.Of(st, style.Top(0))
		angle = 180
	} else {
		st = style.Of(st, style.Bottom(0))
	}
	ui.Box().Key(key).Style(st).PassThrough(true).
		Draw(func(p *ui.Painter, r ui.Rect) {
			bg := composerAttachedTrayBg()
			p.FillGradient(r, ui.LinearGradient{
				Angle: angle,
				Stops: []ui.GradientStop{{Color: bg, At: 0}, {Color: bg.Alpha(0), At: 1}},
			}, 0)
		})
}

// renderPlanBarRow 渲染清单里的一行：状态图标 + 正文，进行中项高亮并在正文下显示最近一条工具操作。
// 正文默认单行省略，点一行展开成多行，再点收回。
func renderPlanBarRow(s *chatState, rowStore *ui.Store[planBarRowItem]) {
	v := &s.composerView
	i := rowStore.Peek().index
	doing := rowStore.Select(func(r *planBarRowItem) bool { return r.item.Status == "in_progress" })
	text := rowStore.Select(func(r *planBarRowItem) string { return r.item.Text })
	status := rowStore.Select(func(r *planBarRowItem) string { return r.item.Status })
	running := rowStore.Select(func(r *planBarRowItem) bool { return r.running })
	type planBarOpEntry struct {
		idx int
		op  planOpItem
	}
	ops := ui.NewMemoFunc(func() []planBarOpEntry {
		r := rowStore.Get()
		if r.item.Status != "in_progress" || !r.withOps || len(r.ops) == 0 {
			return nil
		}
		out := make([]planBarOpEntry, len(r.ops))
		for j, op := range r.ops {
			out[j] = planBarOpEntry{idx: j, op: op}
		}
		return out
	}, nil)
	expandedSig := ui.NewSignal(v.planBarRowOpen[i])
	rowMotion := motionTransition(ui.Transition{
		Animation: ui.Animation{Duration: DurFast, Ease: EaseOut},
		Colors:    true,
	}, style.Attr{}, style.Attr{})

	row := ui.ButtonBase().Key(fmt.Sprintf("composer-plan-bar-row-%d", i)).
		Label(text).
		Tooltip(text).
		Style(
			style.Width(style.Fill),
			style.MinHeight(RowHeight),
			style.Padding(Space1, Space3),
			style.Radius(RadiusSM),
			style.Background(style.Transparent),
			style.Hover(style.Background(style.Palette.Text.Alpha(0.05))),
			style.When(doing.Get, style.Background(style.Palette.Selection)),
			rowMotion,
		).
		OnClick(func() {
			if v.planBarRowOpen == nil {
				v.planBarRowOpen = map[int]bool{}
			}
			v.planBarRowOpen[i] = !v.planBarRowOpen[i]
			expandedSig.Set(v.planBarRowOpen[i])
		})
	row.Children(func() {
		ui.Row().Key(fmt.Sprintf("composer-plan-bar-row-content-%d", i)).
			Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Start)).
			Children(func() {
				type statusKey struct {
					status  string
					running bool
				}
				ui.DynamicOn(func() statusKey {
					return statusKey{status: status.Get(), running: running.Get()}
				}, func(k statusKey) {
					renderPlanBarStatusIcon(fmt.Sprintf("composer-plan-bar-icon-%d", i), k.status, k.running)
				})
				ui.Column().Key(fmt.Sprintf("composer-plan-bar-text-%d", i)).Style(style.Grow(1), style.MinWidth(0)).Children(func() {
					ui.Text(text).
						Style(
							style.FontSize(uiFontBind(TypeFootnote)),
							style.LineHeight(1.4),
							style.TextColor(func() style.Color {
								switch status.Get() {
								case "completed", "skipped":
									return ThemeTertiaryText()
								case "failed":
									return ThemeDanger()
								case "in_progress":
									return ThemePrimaryText()
								default:
									return ThemeSecondaryText()
								}
							}),
							style.MinWidth(0),
							style.When(func() bool { return !expandedSig.Get() }, style.Of(
								style.SingleLine(true),
								style.NoWrap(true),
								style.Ellipsis("…"),
							)),
						)
					ui.For(ops, func(e planBarOpEntry) string {
						return fmt.Sprintf("%d:%s:%s", e.idx, e.op.Name, e.op.Target)
					}, func(e planBarOpEntry) {
						renderPlanBarOp(e.idx, e.op)
					})
				})
			})
	})
}

// renderPlanBarStatusIcon 渲染行首状态图标：已完成是绿色对勾（不套圆圈，与设计稿一致），
// 其余沿用时间线待办卡片的图标。
func renderPlanBarStatusIcon(key, status string, run bool) {
	if status != "completed" {
		renderTodoStatusIcon(key, status, run)
		return
	}
	ui.Box().Key(key+"-box").Style(style.Width(planPillStatusIconSize), style.Height(IconMD), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Icon(IconCheck()).Style(style.Width(planPillStatusIconSize), style.Height(planPillStatusIconSize), style.TextColor(style.Palette.Success))
	})
}

// renderPlanBarOp 渲染进行中待办项下的一条工具操作：图标/工具名 + 路径芯片目标。
func renderPlanBarOp(idx int, op planOpItem) {
	label := strings.TrimSpace(op.Name + " " + op.Target)
	ui.Row().Key(fmt.Sprintf("composer-plan-bar-op-%d", idx)).
		Label(label).
		Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).
		Children(func() {
			renderToolChipCategoryMark(op.Category, op.Command, "monospace")
			if op.Name != "" && !op.Command {
				ui.Text(op.Name).
					Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
			}
			if op.Target != "" {
				ui.Row().Key(fmt.Sprintf("composer-plan-bar-op-target-%d", idx)).
					Label(op.Target).
					Style(style.Padding(Space0, Space2), style.Radius(RadiusXS), style.Background(style.Palette.SurfaceHover), style.MinWidth(0)).
					Children(func() {
						st := style.Of(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0), style.Ellipsis("…"))
						if op.Command {
							st = style.Of(st, style.Font("monospace"))
						}
						ui.Text(op.Target).Style(st)
					})
			}
		})
}
