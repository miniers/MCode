package mcodeui

import (
	"fmt"
	"math"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// quotaBarSlot 是固定槽位布局中的一个子元素（槽位或时间进度竖线）。
type quotaBarSlot struct {
	key  string
	kind quotaBarSegmentKind
	grow float32
}

var quotaBarSlotKinds = [...]struct {
	kind quotaBarSegmentKind
	name string
}{
	{quotaBarSegmentNormal, "normal"},
	{quotaBarSegmentOver, "over"},
	{quotaBarSegmentGhost, "ghost"},
	{quotaBarSegmentGhostOver, "ghost-over"},
	{quotaBarSegmentEmpty, "empty"},
}

// quotaBarSlots 将分段列表映射到竖线前后各 5 个固定槽位（共 10 槽 + 1 竖线），
// 使每个槽位 key 永久绑定到固定侧别与段类型，不存在的槽位 grow 为 0。
func quotaBarSlots(keyPrefix string, segs []quotaBarSegment) []quotaBarSlot {
	var before, after [len(quotaBarSlotKinds)]float32
	afterMarker := false
	for _, seg := range segs {
		if seg.kind == quotaBarSegmentMarker {
			afterMarker = true
			continue
		}
		for i, spec := range quotaBarSlotKinds {
			if spec.kind == seg.kind {
				if afterMarker {
					after[i] += seg.grow
				} else {
					before[i] += seg.grow
				}
				break
			}
		}
	}

	slots := make([]quotaBarSlot, 0, len(quotaBarSlotKinds)*2+1)
	for i, spec := range quotaBarSlotKinds {
		slots = append(slots, quotaBarSlot{
			key:  fmt.Sprintf("%s-before-%s", keyPrefix, spec.name),
			kind: spec.kind,
			grow: before[i],
		})
	}
	slots = append(slots, quotaBarSlot{
		key:  fmt.Sprintf("%s-marker", keyPrefix),
		kind: quotaBarSegmentMarker,
	})
	for i, spec := range quotaBarSlotKinds {
		slots = append(slots, quotaBarSlot{
			key:  fmt.Sprintf("%s-after-%s", keyPrefix, spec.name),
			kind: spec.kind,
			grow: after[i],
		})
	}
	return slots
}

// quotaBarProps 是额度进度条随数据变化的输入：renderQuotaBar 接收返回它的函数，数据变化时条会动画过渡。
type quotaBarProps struct {
	Used, Elapsed        float64
	PaceKnown, Projected bool
	// Fill 是整条额度条的分档色：正常段与超出时间进度的段同色，虚影段用同色 35% 透明。
	Fill s.Color
}

// renderQuotaBar 渲染额度进度条的分段子元素（弹窗额度条使用）。
// 对 used、elapsed、ghost 三个语义标量做动画而非分别动画各槽 grow，使虚影只从单一前沿扫过竖线并保持总 grow 为 1。
// 必须在调用方进度条 Row 的 Children 里调用：固定渲染竖线前后共 10 个按「侧+类型」命名的槽位，避免段数变化时 key 复用错位；
// Marker 段用固定宽度 quotaMarkerWidth 并带 markerLabel，方便测试按文字标签定位竖线。keyPrefix 是各段 key 的前缀。
// props 在 Style 函数里读取，读到的信号变化时各槽位跟着过渡，减少动效时直接落在终点。
func renderQuotaBar(keyPrefix string, props func() quotaBarProps, markerLabel string) {
	cur := ui.NewMemo(props)
	usedAnim := motionAnimateTo(func() float32 { return float32(math.Max(0, math.Min(1, cur.Get().Used))) }, DurBase, ui.EaseOut)
	elapsedAnim := motionAnimateTo(func() float32 { return float32(math.Max(0, math.Min(1, cur.Get().Elapsed))) }, DurBase, ui.EaseOut)
	ghostAnim := motionAnimateTo(func() float32 {
		p := cur.Get()
		return float32(quotaBarGhostEnd(p.Used, p.Elapsed, p.PaceKnown, p.Projected))
	}, DurBase, ui.EaseOut)
	markerAlpha := motionAnimateTo(func() float32 {
		if cur.Get().Projected {
			return 1
		}
		return 0.72
	}, DurFast, ui.EaseOut)
	slots := ui.NewMemoFunc(func() []quotaBarSlot {
		segs := quotaBarSegmentsTo(float64(usedAnim.Get()), float64(elapsedAnim.Get()), float64(ghostAnim.Get()), cur.Get().PaceKnown)
		return quotaBarSlots(keyPrefix, segs)
	}, slices.Equal[[]quotaBarSlot])

	// 槽位的 key 与类型固定，只有 grow 与颜色随数据变化。
	for i, slot := range quotaBarSlots(keyPrefix, nil) {
		if slot.kind == quotaBarSegmentMarker {
			ui.Box().Key(slot.key).
				Label(markerLabel).
				Style(s.Width(quotaMarkerWidth), s.Height(s.Fill), s.Background(func() s.Color { return ThemePrimaryText().Alpha(markerAlpha.Get()) }))
			continue
		}
		idx := i
		slotAttrs := []s.Attr{
			s.Width(0),
			s.Height(s.Fill),
			s.Grow(func() float32 { return slots.Get()[idx].grow }),
		}
		switch slot.kind {
		case quotaBarSegmentNormal, quotaBarSegmentOver:
			slotAttrs = append(slotAttrs, s.Background(func() s.Color { return cur.Get().Fill }))
		case quotaBarSegmentGhost, quotaBarSegmentGhostOver:
			slotAttrs = append(slotAttrs, s.Background(func() s.Color { return cur.Get().Fill.Alpha(0.35) }))
		}
		ui.Box().Key(slot.key).Style(slotAttrs...)
	}
}
