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

// claudeTaskPlan 按创建顺序聚合 Claude 的增量任务消息。
func claudeTaskPlan(msgs []Message) ([]todoItem, int) {
	items, _, last := claudeTaskPlanWithStarts(msgs)
	return items, last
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

// collapseTodoMessages 保留每轮各类待办的最后一条，Claude 任务跨轮累计。
func collapseTodoMessages(messages []Message) []Message {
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

// latestTodoPlan 返回最新的整份清单或增量任务聚合结果及其下标。
func latestTodoPlan(msgs []Message) ([]todoItem, int) {
	items, idx, _, _ := latestTodoPlanWithStarts(msgs)
	return items, idx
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

// todoPlanProgress 统计待办清单的已完成数与总项数。
func todoPlanProgress(items []todoItem) (done, total int) {
	for _, it := range items {
		if it.Status == "completed" {
			done++
		}
	}
	return done, len(items)
}

// todoPlanCurrentText 返回当前进行中那一项的正文；没有进行中项时取第一项未完成的，
// 全部完成时返回空文本。
func todoPlanCurrentText(items []todoItem) string {
	for _, it := range items {
		if it.Status == "in_progress" {
			return it.Text
		}
	}
	for _, it := range items {
		if it.Status != "completed" {
			return it.Text
		}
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

// shouldShowPlanPill 决定是否显示待办进度胶囊：有待办、未全部完成，
// 而且会话正在运行，或最新待办出现在最后一条用户消息之后（这一轮的新进度）。
// 全部完成或没有待办时都不显示。
func shouldShowPlanPill(msgs []Message, running bool) bool {
	items, idx := latestTodoPlan(msgs)
	if len(items) == 0 || idx < 0 {
		return false
	}
	done, total := todoPlanProgress(items)
	if done >= total {
		return false
	}
	if running {
		return true
	}
	return idx > lastUserMessageIndex(msgs)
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
		if item.Status == "completed" {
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
	case "todowrite", "updateplan", "taskcreate", "taskupdate":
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
	// planBarOverlap 是待办条被输入卡片盖住的高度：条像从卡片后面露出来。
	planBarOverlap float32 = 8
	// planBarListMaxHeight 是展开清单的最大高度，超出部分滚动。
	planBarListMaxHeight float32 = 154
	// planBarFadeHeight 是清单滚动区上下渐隐遮罩的高度。
	planBarFadeHeight float32 = 16
	// planBarDoneHold 是全部完成后条停留的时间，之后收起消失。
	planBarDoneHold = 2400 * time.Millisecond
)

// resetPlanBar 把待办条的展开、停留与行展开状态复位（条消失或换会话时调用）。
func (v *composerViewState) resetPlanBar() {
	v.planPillOpen = false
	v.planBarShown = false
	v.planBarHiding = false
	v.planBarDoneAt = time.Time{}
	v.planBarRowOpen = nil
	// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
	v.planBarScroll = ui.ScrollState{}
}

// planCurrentIndex 返回当前项下标：进行中的那一项，没有时取第一项未完成的，全部完成时返回 -1。
func planCurrentIndex(items []todoItem) int {
	for i, it := range items {
		if it.Status == "in_progress" {
			return i
		}
	}
	for i, it := range items {
		if it.Status != "completed" {
			return i
		}
	}
	return -1
}

// renderComposerPlanBar 在输入卡片正上方渲染待办条：清单没做完时常驻；
// 可见的清单变成全部完成后，条显示「全部完成」停留 planBarDoneHold 再收起。
// 打开线程时清单本来就已全部完成的不显示。
func renderComposerPlanBar(s *chatState, threadID string) {
	// 浮动面板里的子代理输入框空间太小，不显示待办条。
	c := ui.Current()
	if s == nil || s.embeddedBee {
		return
	}
	v := &s.composerView
	view, ok := composerPlanView(s, threadID)
	switch {
	case ok && view.Visible:
		v.planBarShown, v.planBarThread, v.planBarTotal = true, threadID, view.Total
		v.planBarDoneAt, v.planBarHiding = time.Time{}, false
	case ok && view.Complete && v.planBarShown && v.planBarThread == threadID && v.planBarTotal == view.Total:
		if v.planBarDoneAt.IsZero() {
			v.planBarDoneAt = c.Now()
		}
		if rest := planBarDoneHold - c.Now().Sub(v.planBarDoneAt); rest > 0 {
			c.After(rest)
		} else {
			v.planBarHiding = true
		}
	default:
		if v.planBarShown || v.planPillOpen {
			v.resetPlanBar()
		}
		return
	}
	// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
	if v.planPillOpen && c.Shortcut(0, ui.KeyEscape) {
		v.planPillOpen = false
	}

	wrap := ui.Column().Key("composer-plan-bar").Style(ui.Style{Width: style.Fill, NoShrink: true, Padding: style.Pad(0, Space4)})
	show := float32(1)
	if v.planBarHiding {
		show = 0
	}
	// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
	k := wrap.AnimateTo("composer-plan-bar/show", show, ui.Animation{Duration: animateDuration(DurBase), Ease: motionEaseStandard})
	if v.planBarHiding && k == 0 {
		wrap.Hidden(true)
		v.resetPlanBar()
		return
	}
	// 负下边距抵掉列间距并让输入卡片盖住条的最后 planBarOverlap；收起过程中随 k 收到只抵间距。
	// TODO(mygo 1.0): .Margin is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	wrap.Margin(0, 0, -(Space3 + planBarOverlap*k), 0)
	wrap.Children(func() {
		strip := ui.Column().Key("composer-plan-bar-strip").
			Style(ui.Style{Width: style.Fill, NoShrink: true, Padding: style.Pad(

				0, 0, planBarOverlap, 0), Corners: style.Round(

				RadiusLG, RadiusLG, 0, 0), BorderWidth: Hairline, BorderColor: ThemeBorder(), Borders: style.Pad(

				Hairline, Hairline, 0, Hairline), Background: ThemeOverlayHover().Over(ThemeSurface())})
		strip.Children(func() {
			renderPlanBarHead(s, view)
			motionUnfoldBody("composer-plan-bar-body", v.planPillOpen, func() {
				renderPlanBarList(s, view)
			})
		})
		if h := strip.LayoutBounds().H; h > 0 && k < 1 {
			// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .Height is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .ClipY is not in 1.0: see docs/ui/migration.md
			wrap.ClipY().Height(k * h).Opacity(k)
		}
	})
}

// renderPlanBarHead 渲染条头：进度环、完成数、当前项与 chevron；点击展开或收起。
func renderPlanBarHead(s *chatState, view planPillView) {
	v := &s.composerView
	open := v.planPillOpen
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	head := ui.ButtonBase().Key("composer-plan-bar-head").
		Label(locale.T("cmpPlanProgress", "done", view.Done, "total", view.Total)).
		Style(ui.Style{Width: style.Fill, Height: style.Px(
			ControlLG), Padding: style.Pad(

			0, Space3, 0, Space4), Corners: style.Round(

			RadiusLG, RadiusLG, 0, 0)}).
		Transition(motionTransition(ui.ElementTransition{Duration: DurFast, Ease: EaseOut, Colors: true})).
		OnClick(func() {
			v.planPillOpen = !v.planPillOpen
			if v.planPillOpen {
				// 展开时让当前项落在第二行。
				v.planBarScroll.Y = float32(max(planCurrentIndex(view.Items)-1, 0)) * RowHeight
			} else {
				v.planBarRowOpen = nil
			}
		})
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if head.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		head.Background(ThemeOverlayHover())
	} else {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		head.Background(style.Transparent)
	}
	turn := float32(1)
	if open {
		turn = 0
	}
	// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
	turn = head.AnimateTo("composer-plan-bar/chevron", turn, ui.Animation{Duration: animateDuration(DurBase), Ease: EaseOut})
	head.Children(func() {
		ui.Row().Key("composer-plan-bar-head-content").
			Style(ui.Style{Width: style.Fill, Gap: composerCapsuleGap, Align: style.Center}).
			Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if view.Complete {
					ui.Box().Key("composer-plan-bar-done").Style(ui.Style{Width: style.Px(planPillBadgeSize), Height: style.Px(planPillBadgeSize), Align: style.Center, Justify: style.Center, NoShrink: true}).Children(func() {
						ui.Icon(IconCheck()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSuccess()})
					})
				} else {
					// 进度环复用输入框底栏上下文用量表的圆弧画法，尺寸缩到 16pt。
					ui.Image(makeContextMeterSVG(isDark(), view.fraction(), false)).
						Style(ui.Style{Width: style.Px(planPillBadgeSize), Height: style.Px(planPillBadgeSize), NoShrink: true}).Fit(ui.Contain)

				}
				ui.Textf("%d/%d", view.Done, view.Total).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), FontFeatures: "tnum", TextColor: ThemeSecondaryText(), MaxLines: 1, NoShrink: true})
				current := view.Current
				if view.Complete {
					current = locale.T("cmpPlanAllDone")
				}
				ui.Text(current).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText(), MaxLines: 1, Grow: 1, MinWidth: style.Px(

						0), Ellipsis: "…"})
				// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
				ui.Icon(IconChevronDown()).
					Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSecondaryText(), NoShrink: true}).Rotate(180 * turn)

			})
	})
}

// renderPlanBarList 渲染展开的清单：行高 RowHeight，最高 planBarListMaxHeight，
// 滚动区上下在还有内容时画渐隐遮罩。
func renderPlanBarList(s *chatState, view planPillView) {
	v := &s.composerView
	bg := ThemeOverlayHover().Over(ThemeSurface())
	ui.Column().Key("composer-plan-bar-list").Style(ui.Style{Width: style.Fill, Padding: style.Pad(0, Space2, Space1, Space2)}).Children(func() {
		ui.Column().Key("composer-plan-bar-list-host").Style(ui.Style{Width: style.Fill}).Children(func() {
			ui.ScrollView().Key("composer-plan-bar-scroll").
				Style(ui.Style{Width: style.Fill, MaxHeight: style.Px(
					planBarListMaxHeight)}).
				TrackScroll(&v.planBarScroll).
				Children(func() {
					ui.Column().Key("composer-plan-bar-rows").Style(ui.Style{Width: style.Fill}).Children(func() {
						shownOps := false
						for i := range view.Items {
							renderPlanBarRow(s, view, i, !shownOps)
							if view.Items[i].Status == "in_progress" {
								shownOps = true
							}
						}
					})
				})
			if v.planBarScroll.Y > 2 {
				renderPlanBarFade("composer-plan-bar-fade-top", bg, true)
			}
			if v.planBarScroll.MaxY-v.planBarScroll.Y > 2 {
				renderPlanBarFade("composer-plan-bar-fade-bottom", bg, false)
			}
		})
	})
}

// renderPlanBarFade 在滚动区的上沿或下沿画一条渐隐遮罩（不拦截点击与滚轮）。
func renderPlanBarFade(key string, bg style.Color, top bool) {
	box := ui.Box().Key(key).Style(ui.Style{Position: style.Absolute, Left: style.Px(0), Right: style.Px(0), Height: style.Px(planBarFadeHeight)}).PassThrough()
	angle := float32(0)
	if top {
		// TODO(mygo 1.0): .Top is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		box.Top(0)
		angle = 180
	} else {
		// TODO(mygo 1.0): .Bottom is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		box.Bottom(0)
	}
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		p.FillGradient(r, ui.LinearGradient{
			Angle: angle,
			Stops: []ui.GradientStop{{Color: bg, At: 0}, {Color: bg.Alpha(0), At: 1}},
		}, 0)
	})
}

// renderPlanBarRow 渲染清单里的一行：状态图标 + 正文，进行中项高亮并在正文下显示最近一条工具操作。
// 正文默认单行省略，点一行展开成多行，再点收回。
func renderPlanBarRow(s *chatState, view planPillView, i int, withOps bool) {
	v := &s.composerView
	it := view.Items[i]
	doing := it.Status == "in_progress"
	expanded := v.planBarRowOpen[i]
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	row := ui.ButtonBase().Key(fmt.Sprintf("composer-plan-bar-row-%d", i)).
		Label(it.Text).
		Tooltip(it.Text).
		Style(ui.Style{Width: style.Fill, MinHeight: style.Px(
			RowHeight), Padding: style.Pad(

			Space1, Space3), Radius: RadiusSM}).
		Transition(motionTransition(ui.ElementTransition{Duration: DurFast, Ease: EaseOut, Colors: true})).
		OnClick(func() {
			if v.planBarRowOpen == nil {
				v.planBarRowOpen = map[int]bool{}
			}
			v.planBarRowOpen[i] = !v.planBarRowOpen[i]
		})
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	switch {
	case doing:
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		row.Background(ThemeAccentSubtle())
	case row.Hovered():
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		row.Background(ThemeOverlayHover())
	default:
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		row.Background(style.Transparent)
	}
	row.Children(func() {
		ui.Row().Key(fmt.Sprintf("composer-plan-bar-row-content-%d", i)).
			Style(ui.Style{Width: style.Fill, Gap: Space3, Align: style.Start}).
			Children(func() {
				renderPlanBarStatusIcon(fmt.Sprintf("composer-plan-bar-icon-%d", i), it.Status, view.Running)
				textColor := ThemeSecondaryText()
				switch it.Status {
				case "completed":
					textColor = ThemeTertiaryText()
				case "in_progress":
					textColor = ThemePrimaryText()
				}
				ui.Column().Key(fmt.Sprintf("composer-plan-bar-text-%d", i)).Style(ui.Style{Grow: 1, MinWidth: style.Px(0)}).Children(func() {
					text := ui.Text(it.Text).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), LineHeight: 1.4, TextColor: textColor, MinWidth: style.Px(

							0)})
					if !expanded {
						// TODO(mygo 1.0): .Ellipsis is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						// TODO(mygo 1.0): .SingleLine is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						text.SingleLine().Ellipsis("…")
					}
					if doing && withOps {
						for j, op := range view.CurrentOps {
							renderPlanBarOp(j, op)
						}
					}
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
	ui.Box().Key(key + "-box").Style(ui.Style{Width: 11, Height: 16, Align: style.Center, Justify: style.Center}).Children(func() {
		ui.Icon(IconCheck()).Style(ui.Style{Width: 11, Height: 11, TextColor: ThemeSuccess()})
	})
}

// renderPlanBarOp 渲染进行中待办项下的一条工具操作：图标/工具名 + 路径芯片目标。
func renderPlanBarOp(idx int, op planOpItem) {
	label := strings.TrimSpace(op.Name + " " + op.Target)
	ui.Row().Key(fmt.Sprintf("composer-plan-bar-op-%d", idx)).
		Label(label).
		Style(ui.Style{Width: style.Fill, Gap: Space2, Align: style.Center}).
		Children(func() {
			renderToolChipCategoryMark(op.Category, op.Command, "monospace")
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if op.Name != "" && !op.Command {
				ui.Text(op.Name).
					Style(ui.Style{FontSize: scaledFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxLines: 1, NoShrink: true})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if op.Target != "" {
				// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				ui.Row().Key(fmt.Sprintf("composer-plan-bar-op-target-%d", idx)).
					Label(op.Target).
					Style(ui.Style{Padding: style.Pad(Space0, Space2), Radius: RadiusXS, Background: ThemeOverlayHover(), MinWidth: style.Px(

						0)}).Shrink(1).
					Children(func() {
						// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						targetText := ui.Text(op.Target).
							Style(ui.Style{FontSize: scaledFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxLines: 1, MinWidth: style.Px(

								0), Ellipsis: "…"}).Shrink(1)

						if op.Command {
							// TODO(mygo 1.0): .Font is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							targetText.Font("monospace")
						}
					})
			}
		})
}
