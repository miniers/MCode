package mcodeui

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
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
		if line == "## 执行细节" || line == "## Implementation details" {
			return strings.TrimSpace(strings.Join(lines[:i], "\n")),
				strings.TrimSpace(strings.Join(lines[i+1:], "\n"))
		}
	}
	return plan, ""
}

// renderPlanMarkdown 渲染计划正文；maxHeight > 0 时放进限高滚动区，否则整篇铺开。
func renderPlanMarkdown(s *chatState, key, plan string, maxHeight float32) {
	if plan == "" {
		return
	}
	summary, details := splitPlanDetails(plan)
	renderBody := func() {
		if details == "" {
			themedMarkdownBlock(func() {
				ensureChatMarkdown(s)
				markdown.View(plan, &s.mdStaticOpts).Key(key + "-md")
			})
			return
		}
		if summary != "" {
			themedMarkdownBlock(func() {
				ensureChatMarkdown(s)
				markdown.View(summary, &s.mdStaticOpts).Key(key + "-md")
			})
		}
		s.mu.Lock()
		open := s.planDetailsOpen[key]
		s.mu.Unlock()
		renderDetailFold(key+"-details", locale.T("miscPlanDetails"), open, func(next bool) {
			s.mu.Lock()
			if s.planDetailsOpen == nil {
				s.planDetailsOpen = make(map[string]bool)
			}
			s.planDetailsOpen[key] = next
			s.mu.Unlock()
		}, func() {
			themedMarkdownBlock(func() {
				ensureChatMarkdown(s)
				markdown.View(details, &s.mdStaticOpts).Key(key + "-details-md")
			})
		})
	}
	if maxHeight <= 0 {
		renderBody()
		return
	}
	ui.ScrollView().Key(key).Style(style.Width(style.Fill), style.MaxHeight(maxHeight)).Children(renderBody)
}
