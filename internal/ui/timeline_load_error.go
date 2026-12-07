package mcodeui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

func (s *chatState) withTimelineLoadError(items []timelineItem) []timelineItem {
	s.mu.Lock()
	tid := s.selectedThreadID
	message := s.timelineLoadErrors[tid]
	s.mu.Unlock()
	if tid == "" || message == "" {
		return items
	}
	return append(append([]timelineItem(nil), items...), timelineItem{kind: timelineItemLoadError, id: "load-error-" + tid, threadID: tid, msg: Message{Text: message}})
}

func renderTimelineLoadError(s *chatState, item timelineItem) {
	ui.Row().Key("timeline-load-error-"+item.threadID).Style(style.Gap(Space3), style.Align(style.Center)).Children(func() {
		ui.Text(item.msg.Text).Key("timeline-load-error-text").Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Danger))
		Button(ButtonOpts{Key: "timeline-load-error-retry-" + item.threadID, Text: locale.T("commonRetry"), Label: locale.T("commonRetry"), Variant: ButtonGhost, OnClick: func() { s.selectThread(item.threadID) }})
	})
}
