package mcodeui

import (
	"math"
	"time"

	"mcode/internal/quotaview"
)

// quotaBarSegmentKind 是额度进度条分段的类型。
type quotaBarSegmentKind int

const (
	// quotaBarSegmentNormal 是正常填充（未超出时间进度）。
	quotaBarSegmentNormal quotaBarSegmentKind = iota
	// quotaBarSegmentOver 是超过时间进度的部分。
	quotaBarSegmentOver
	// quotaBarSegmentGhost 是按当前配速预测的虚影。
	quotaBarSegmentGhost
	// quotaBarSegmentGhostOver 是会在重置前用尽、一直延伸到末端的虚影。
	quotaBarSegmentGhostOver
	// quotaBarSegmentEmpty 是空轨道。
	quotaBarSegmentEmpty
	// quotaBarSegmentMarker 是时间进度竖线，grow 为 0。
	quotaBarSegmentMarker
)

// quotaBarSegment 是额度进度条的一段：kind 决定颜色，grow 决定该段占整条宽度的比例。
type quotaBarSegment struct {
	kind quotaBarSegmentKind
	grow float32
}

// quotaBarGhostEnd 计算配速预测虚影的终点比例（0 到 1）。
// 不满足 projected && paceKnown && elapsed > 0 时返回 used（即不显示虚影）；
// 未超速返回 min(1, used/elapsed)，超速返回 1。
func quotaBarGhostEnd(used, elapsed float64, paceKnown, projected bool) float64 {
	used = math.Max(0, math.Min(1, used))
	elapsed = math.Max(0, math.Min(1, elapsed))
	if !(projected && paceKnown && elapsed > 0) {
		return used
	}
	if used <= elapsed {
		return math.Min(1, used/elapsed)
	}
	return 1
}

// quotaBarSegments 把额度进度条拆成按顺序渲染的段。
// used 是已用比例，elapsed 是时间已过比例（两者都限制在 0 到 1）。竖线永远落在 elapsed 处；
// paceKnown 为 false 时不区分超速段，0 到 used 都是正常填充；projected 为真时再叠加预测虚影：
// 未超速时虚影覆盖 used 到 min(1, used/elapsed)，超速时虚影延伸到末端。
// 返回的各段 grow 之和为 1，可直接放进同一行按比例排布；长度为 0 的段会被丢弃。
func quotaBarSegments(used, elapsed float64, paceKnown, projected bool) []quotaBarSegment {
	return quotaBarSegmentsTo(used, elapsed, quotaBarGhostEnd(used, elapsed, paceKnown, projected), paceKnown)
}

// quotaBarSegmentsTo 按给定的已用、时间进度与虚影终点拆出额度进度条各段。
// ghostEnd <= used 时不生成虚影；超速（paceKnown && used > elapsed）时虚影类型为 GhostOver，否则为 Ghost。
func quotaBarSegmentsTo(used, elapsed, ghostEnd float64, paceKnown bool) []quotaBarSegment {
	used = math.Max(0, math.Min(1, used))
	elapsed = math.Max(0, math.Min(1, elapsed))
	ghostEnd = math.Max(0, math.Min(1, ghostEnd))

	// 先按区间收集非空段，再由补空轨道与竖线拆分统一处理。
	type span struct {
		kind     quotaBarSegmentKind
		from, to float64
	}
	var spans []span
	addSpan := func(kind quotaBarSegmentKind, from, to float64) {
		from = math.Max(0, from)
		to = math.Min(1, to)
		if to > from {
			spans = append(spans, span{kind: kind, from: from, to: to})
		}
	}

	over := paceKnown && used > elapsed
	fillEnd := used
	if over {
		fillEnd = elapsed
	}
	addSpan(quotaBarSegmentNormal, 0, fillEnd)
	if over {
		addSpan(quotaBarSegmentOver, elapsed, used)
	}
	if ghostEnd > used {
		ghostKind := quotaBarSegmentGhost
		if over {
			ghostKind = quotaBarSegmentGhostOver
		}
		addSpan(ghostKind, used, ghostEnd)
	}

	// 段与段之间的空隙就是空轨道。
	filled := make([]span, 0, len(spans)+2)
	cursor := 0.0
	for _, s := range spans {
		if s.from > cursor {
			filled = append(filled, span{kind: quotaBarSegmentEmpty, from: cursor, to: s.from})
		}
		filled = append(filled, s)
		cursor = s.to
	}
	if cursor < 1 {
		filled = append(filled, span{kind: quotaBarSegmentEmpty, from: cursor, to: 1})
	}

	// 竖线按 elapsed 的位置插入；穿过某段时把该段拆成前后两段，保证竖线仍落在时间进度上。
	segs := make([]quotaBarSegment, 0, len(filled)+1)
	inserted := false
	push := func(kind quotaBarSegmentKind, grow float64) {
		if grow <= 0 {
			return
		}
		segs = append(segs, quotaBarSegment{kind: kind, grow: float32(grow)})
	}
	for _, s := range filled {
		if !inserted && elapsed <= s.from {
			segs = append(segs, quotaBarSegment{kind: quotaBarSegmentMarker})
			inserted = true
		}
		if !inserted && elapsed < s.to {
			push(s.kind, elapsed-s.from)
			segs = append(segs, quotaBarSegment{kind: quotaBarSegmentMarker})
			inserted = true
			push(s.kind, s.to-elapsed)
			continue
		}
		push(s.kind, s.to-s.from)
	}
	if !inserted {
		segs = append(segs, quotaBarSegment{kind: quotaBarSegmentMarker})
	}
	return segs
}

// quotaAccountCompactAndDetail 汇总账号下所有窗口的右列紧凑状态词与悬停完整详情。
func quotaAccountCompactAndDetail(now time.Time, windows []trayQuotaWindowModel, noReadings []trayQuotaNoReadingItem) (compact string, tone quotaview.Tone, detailLeft, detailRight, detailFull string, detailTone quotaview.Tone) {
	statuses := make([]quotaview.Status, len(windows))
	for i, win := range windows {
		statuses[i] = quotaview.Status{
			Compact: win.CompactStatus, Tone: win.statusTone, Priority: win.statusPriority,
			UsedPercent: win.UsedPercent, ResetsAt: win.resetsAt,
			DetailLeft: win.hoverLeft, DetailRight: win.hoverRight, DetailTone: win.hoverTone,
		}
	}
	notes := make([]string, len(noReadings))
	for i, nr := range noReadings {
		notes[i] = quotaview.NoReadingNote(nr.Label, nr.Value)
	}
	a := quotaview.AccountStatus(now, statuses, notes)
	return a.Compact, a.Tone, a.DetailLeft, a.DetailRight, a.Detail, a.DetailTone
}
