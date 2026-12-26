package mcodeui

import (
	"math"
	"testing"
)

// quotaBarSegments 按顺序拆出正常填充、超速段、预测虚影、空轨道与时间竖线。
func TestQuotaBarSegments(t *testing.T) {
	tests := []struct {
		name      string
		used      float64
		elapsed   float64
		paceKnown bool
		projected bool
		want      []quotaBarSegment
	}{
		{
			// 已用 40%、时间过了 60%，不悬停：只有正常填充和空轨道，竖线落在 0.6。
			name: "未超速且不悬停", used: 0.4, elapsed: 0.6, paceKnown: true,
			want: []quotaBarSegment{
				{kind: quotaBarSegmentNormal, grow: 0.4},
				{kind: quotaBarSegmentEmpty, grow: 0.2},
				{kind: quotaBarSegmentMarker},
				{kind: quotaBarSegmentEmpty, grow: 0.4},
			},
		},
		{
			// 已用 70%、时间过了 50%：50% 之后到 70% 是超速段，竖线在 0.5。
			name: "超速", used: 0.7, elapsed: 0.5, paceKnown: true,
			want: []quotaBarSegment{
				{kind: quotaBarSegmentNormal, grow: 0.5},
				{kind: quotaBarSegmentMarker},
				{kind: quotaBarSegmentOver, grow: 0.2},
				{kind: quotaBarSegmentEmpty, grow: 0.3},
			},
		},
		{
			// 已用 40%、时间过了 60%，预测到重置时用 40/60 ≈ 66.7%：虚影正好止于 p。
			name: "未超速且悬停", used: 0.4, elapsed: 0.6, paceKnown: true, projected: true,
			want: []quotaBarSegment{
				{kind: quotaBarSegmentNormal, grow: 0.4},
				{kind: quotaBarSegmentGhost, grow: 0.2},
				{kind: quotaBarSegmentMarker},
				{kind: quotaBarSegmentGhost, grow: 1.0 / 15.0},
				{kind: quotaBarSegmentEmpty, grow: 1.0 / 3.0},
			},
		},
		{
			// 已用 70%、时间过了 50%：预测到重置时会用 140%，虚影以危险色延伸到末端。
			name: "超速且悬停", used: 0.7, elapsed: 0.5, paceKnown: true, projected: true,
			want: []quotaBarSegment{
				{kind: quotaBarSegmentNormal, grow: 0.5},
				{kind: quotaBarSegmentMarker},
				{kind: quotaBarSegmentOver, grow: 0.2},
				{kind: quotaBarSegmentGhostOver, grow: 0.3},
			},
		},
		{
			// 数据不足不判断节奏：即使已用超过时间进度也全部按正常填充处理，竖线仍在 0.1。
			name: "paceKnown 为 false", used: 0.8, elapsed: 0.1, paceKnown: false, projected: true,
			want: []quotaBarSegment{
				{kind: quotaBarSegmentNormal, grow: 0.1},
				{kind: quotaBarSegmentMarker},
				{kind: quotaBarSegmentNormal, grow: 0.7},
				{kind: quotaBarSegmentEmpty, grow: 0.2},
			},
		},
		{
			name: "已用为零", used: 0, elapsed: 0.5, paceKnown: true, projected: true,
			want: []quotaBarSegment{
				{kind: quotaBarSegmentEmpty, grow: 0.5},
				{kind: quotaBarSegmentMarker},
				{kind: quotaBarSegmentEmpty, grow: 0.5},
			},
		},
		{
			// 已用满：时间进度之前是正常填充，之后全是超速段。
			name: "已用满", used: 1, elapsed: 0.5, paceKnown: true,
			want: []quotaBarSegment{
				{kind: quotaBarSegmentNormal, grow: 0.5},
				{kind: quotaBarSegmentMarker},
				{kind: quotaBarSegmentOver, grow: 0.5},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := quotaBarSegments(tt.used, tt.elapsed, tt.paceKnown, tt.projected)
			if len(got) != len(tt.want) {
				t.Fatalf("段数应为 %d，得到 %d：%+v", len(tt.want), len(got), got)
			}
			for i := range tt.want {
				if got[i].kind != tt.want[i].kind {
					t.Fatalf("第 %d 段的类型应为 %v，得到 %v", i, tt.want[i].kind, got[i].kind)
				}
				if math.Abs(float64(got[i].grow-tt.want[i].grow)) > 1e-5 {
					t.Fatalf("第 %d 段的 grow 应为 %v，得到 %v", i, tt.want[i].grow, got[i].grow)
				}
			}
		})
	}
}
