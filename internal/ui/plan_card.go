package mcodeui

import (
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"mcode/internal/config"
	"mcode/internal/locale"
)

// advanceFence 更新 ``` / ~~~ 代码围栏状态，并报告当前行是否为围栏开关行。
func advanceFence(trimmed string, fence byte, fenceLen int) (newFence byte, newLen int, isFence bool) {
	if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
		marker := trimmed[0]
		n := len(trimmed) - len(strings.TrimLeft(trimmed, string(marker)))
		if fence == 0 {
			return marker, n, true
		}
		if marker == fence && n >= fenceLen && strings.TrimSpace(trimmed[n:]) == "" {
			return 0, 0, true
		}
		return fence, fenceLen, true
	}
	return fence, fenceLen, false
}

// planTitle 取首个一至三级 Markdown 标题，忽略代码围栏中的标题。
func planTitle(plan string) string {
	var fence byte
	var fenceLen int
	for _, line := range strings.Split(plan, "\n") {
		line = strings.TrimSpace(line)
		var isFence bool
		if fence, fenceLen, isFence = advanceFence(line, fence, fenceLen); isFence {
			continue
		}
		if fence != 0 {
			continue
		}
		n := len(line) - len(strings.TrimLeft(line, "#"))
		if n < 1 || n > 3 || n == len(line) || (line[n] != ' ' && line[n] != '\t') {
			continue
		}
		title := strings.TrimSpace(line[n:])
		// ATX 结束标记只在前面有空白时生效。
		end := strings.TrimRight(title, "#")
		if len(end) < len(title) && (end == "" || strings.HasSuffix(end, " ") || strings.HasSuffix(end, "\t")) {
			title = strings.TrimSpace(end)
		}
		if title != "" {
			return title
		}
	}
	return locale.T("miscModePlan")
}

func isPlanDetailsHeading(line string) bool {
	return line == "## 执行细节" || line == "## Implementation details"
}

// splitPlanDetails 按首个独占一行的「## 执行细节」或「## Implementation details」（跳过代码围栏内）将计划拆分为摘要与执行细节。
// 找不到时原样返回 plan 与空字符串。
func splitPlanDetails(plan string) (summary, details string) {
	norm := strings.ReplaceAll(plan, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	var fence byte
	var fenceLen int
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		var isFence bool
		if fence, fenceLen, isFence = advanceFence(line, fence, fenceLen); isFence {
			continue
		}
		if fence != 0 {
			continue
		}
		if isPlanDetailsHeading(line) {
			return strings.TrimSpace(strings.Join(lines[:i], "\n")),
				strings.TrimSpace(strings.Join(lines[i+1:], "\n"))
		}
	}
	return plan, ""
}

// planTaskPattern 匹配任务列表项的标记部分，第一组是列表符号。
var planTaskPattern = regexp.MustCompile(`^(\s*(?:[-*+]|\d+[.)])\s+)\[[ xX]\]\s+`)

// planChecklist 取出计划里可以单独去掉的改动项（执行细节之前、代码围栏之外、顶格的「- [x] 」），
// 并返回按 excluded 去掉勾选的正文。有可选项时，其余勾选框改成普通列表，避免出现点了没用的勾选框。
func planChecklist(plan string, excluded map[string]bool) (text string, items []string) {
	lines := strings.Split(plan, "\n")
	var fence byte
	var fenceLen int
	inDetails := false
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		var isFence bool
		if fence, fenceLen, isFence = advanceFence(line, fence, fenceLen); isFence || fence != 0 {
			continue
		}
		inDetails = inDetails || isPlanDetailsHeading(line)
		if item, ok := strings.CutPrefix(raw, "- [x] "); ok && !inDetails && strings.TrimSpace(item) != "" {
			item = strings.TrimSpace(item)
			items = append(items, item)
			if excluded[item] {
				lines[i] = "- [ ] " + item
			}
			continue
		}
		lines[i] = planTaskPattern.ReplaceAllString(raw, "$1")
	}
	if len(items) == 0 {
		return plan, nil
	}
	return strings.Join(lines, "\n"), items
}

// checklist 返回历史计划的正文，用户去掉的项显示为未勾选。
func (p resolvedPlan) checklist() string {
	if p.Excluded == "" {
		return p.Plan
	}
	excluded := make(map[string]bool)
	for _, item := range strings.Split(p.Excluded, "\n") {
		excluded[item] = true
	}
	text, _ := planChecklist(p.Plan, excluded)
	return text
}

// planSelection 按计划顺序返回用户去掉的改动项，以及留下的项数。
func (s *chatState) planSelection(a Approval) (excluded []string, kept int) {
	if !a.PartialApproval {
		return nil, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, items := planChecklist(a.Detail, nil)
	for _, item := range items {
		if s.planExcluded[a.RequestID][item] {
			excluded = append(excluded, item)
		} else {
			kept++
		}
	}
	return excluded, kept
}

func (s *chatState) setPlanItem(requestID, item string, checked bool) {
	s.mu.Lock()
	if s.planExcluded == nil {
		s.planExcluded = make(map[string]map[string]bool)
	}
	if s.planExcluded[requestID] == nil {
		s.planExcluded[requestID] = make(map[string]bool)
	}
	s.planExcluded[requestID][item] = !checked
	s.mu.Unlock()
	s.planCardChanged()
}

// planCardChanged 通知时间线里的计划卡与输入框上方的裁决条重算。
func (s *chatState) planCardChanged() {
	s.mu.Lock()
	s.expandedRev++
	s.mu.Unlock()
	s.holdChatPlace()
	s.publishTimeline()
	s.invalidate()
}

// planDetailsShown 返回上次选的读法：true 为细节（全文），false 为概要。
func planDetailsShown(s *chatState) bool {
	_ = s.timelineExpandedRevSignal().Get()
	st := getChatSettings(s)
	return st != nil && st.cfg.Session.PlanDetailsShown
}

// renderPlanViewSwitch 渲染「概要｜细节」切换；计划只有其中一部分时不显示。
func renderPlanViewSwitch(s *chatState, key, plan string) {
	st := getChatSettings(s)
	if summary, details := splitPlanDetails(plan); summary == "" || details == "" || st == nil {
		return
	}
	index := func() int {
		if planDetailsShown(s) {
			return 1
		}
		return 0
	}
	selected := ui.NewSignal(ui.Untrack(index))
	ui.Watch(index, func(v, _ int) { selected.Set(v) })
	Segmented(key, selected, []Segment{{Label: locale.T("miscPlanViewSummary")}, {Label: locale.T("miscPlanViewDetails")}}, func(i int) {
		if ui.Untrack(index) == i {
			return
		}
		commitSettingsControl(st, func(cfg *config.Config) { cfg.Session.PlanDetailsShown = i == 1 })
		s.planCardChanged()
	})
}

// planTaskOptions 返回与 o 外观、钩子一致、勾选框可以点击的选项；markdown.Options 内含 sync.Map，只能逐字段赋值。
func planTaskOptions(o *markdown.Options, onTask func(line int, checked bool)) *markdown.Options {
	return &markdown.Options{
		Theme: o.Theme, Extensions: o.Extensions, PreserveLineBreaks: o.PreserveLineBreaks,
		OnLink: o.OnLink, LinkMenu: o.LinkMenu, Menu: o.Menu, Preview: o.Preview, LinkIcon: o.LinkIcon, LinkColor: o.LinkColor,
		Resolve: o.Resolve, CodeLink: o.CodeLink, LoadImage: o.LoadImage,
		CodeBlock: o.CodeBlock, Code: o.Code, WrapCode: o.WrapCode, Math: o.Math, InlineMath: o.InlineMath,
		HTML: o.HTML, Block: o.Block, Reveal: o.Reveal, ShareSelection: o.ShareSelection,
		OnTask: onTask,
	}
}

// renderPlanMarkdown 按当前读法渲染计划正文；onItem 非 nil 时勾选框可以点击，参数为改动项原文与新状态。
func renderPlanMarkdown(s *chatState, key string, plan func() string, onItem func(item string, checked bool)) {
	text := func() string {
		full := plan()
		if summary, details := splitPlanDetails(full); details != "" && summary != "" && !planDetailsShown(s) {
			return summary
		}
		return full
	}
	themedMarkdownBlock(func() {
		ensureChatMarkdown(s)
		opts := &s.mdStaticOpts
		if onItem != nil {
			opts = planTaskOptions(opts, func(line int, checked bool) {
				lines := strings.Split(ui.Untrack(text), "\n")
				if line >= 1 && line <= len(lines) {
					onItem(strings.TrimSpace(planTaskPattern.ReplaceAllString(lines[line-1], "")), checked)
				}
			})
		}
		markdown.View(text, opts).Key(key + "-md")
	})
}
