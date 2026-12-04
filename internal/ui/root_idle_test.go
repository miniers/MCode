package mcodeui

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/testenv"
)

func idleWorldLongBlob(seed string, lines int) string {
	var b strings.Builder
	b.Grow(lines * 64)
	for i := 0; i < lines; i++ {
		b.WriteString(seed)
		b.WriteString(" line ")
		b.WriteString(strconv.Itoa(i + 1))
		b.WriteString(": ok  mcode/internal/ui  0.0")
		b.WriteString(strconv.Itoa(i % 10))
		b.WriteString("s\n")
	}
	return b.String()
}

func TestRootIdleStopsRedraw(t *testing.T) {
	testenv.TempHome(t)
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)

	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	now := base
	oldNow := usagePanelNow
	usagePanelNow = func() time.Time { return now }
	t.Cleanup(func() { usagePanelNow = oldNow })

	fake := NewFakeClient()
	fake.SetProviders([]ProviderInfo{
		{
			ID:        "claude",
			Name:      "Claude",
			Available: true,
			Models: []ModelInfo{
				{ID: "claude-sonnet-4-6", Name: "Claude Sonnet 4.6", ContextLimit: 200_000},
			},
		},
	})

	const (
		projectCount    = 5
		threadsPerProj  = 20
		turnsInTimeline = 20
	)
	realNow := time.Now()
	projects := make([]Project, 0, projectCount)
	threads := make(map[string][]Thread, projectCount)
	for p := 0; p < projectCount; p++ {
		pid := fmt.Sprintf("p%d", p+1)
		projects = append(projects, Project{
			ID:   pid,
			Name: fmt.Sprintf("项目%d", p+1),
			Path: fmt.Sprintf("/tmp/idle-project-%d", p+1),
		})
		list := make([]Thread, 0, threadsPerProj)
		for j := 0; j < threadsPerProj; j++ {
			tid := fmt.Sprintf("%s-t%d", pid, j+1)
			list = append(list, Thread{
				ID:        tid,
				ProjectID: pid,
				Title:     fmt.Sprintf("空闲会话 %d-%d", p+1, j+1),
				Provider:  "claude",
				Model:     "claude-sonnet-4-6",
				UpdatedAt: realNow.Add(-time.Duration(p*threadsPerProj+j) * time.Minute),
			})
		}
		threads[pid] = list
	}
	fake.SetProjectsAndThreads(projects, threads)

	const openThreadID = "p1-t1"
	msgs := make([]Message, 0, turnsInTimeline*6)
	turnUsage := make(map[int]TokenUsage, turnsInTimeline)
	for turn := 1; turn <= turnsInTimeline; turn++ {
		start := base.Add(time.Duration(turn) * time.Minute)
		done := start.Add(1500 * time.Millisecond)

		msgs = append(msgs, Message{
			ID:        fmt.Sprintf("u-%d", turn),
			Role:      "user",
			Kind:      "text",
			Text:      fmt.Sprintf("第 %d 轮：请检查工作区状态并总结改动。", turn),
			TurnIndex: turn,
			IsFinal:   true,
			CreatedAt: start.Format(time.RFC3339Nano),
		})

		msgs = append(msgs, Message{
			ID:              fmt.Sprintf("bash-%d", turn),
			Role:            "tool",
			Kind:            "tool",
			ToolName:        "bash",
			ToolStatus:      "completed",
			ToolInput:       fmt.Sprintf(`{"command":"go vet ./internal/ui/ # turn %d"}`, turn),
			Text:            idleWorldLongBlob("PASS", 40) + "exit code: 0\n",
			TurnIndex:       turn,
			IsFinal:         true,
			CreatedAt:       start.Add(100 * time.Millisecond).Format(time.RFC3339Nano),
			ToolCompletedAt: done.Format(time.RFC3339Nano),
		})

		msgs = append(msgs, Message{
			ID:         fmt.Sprintf("read-%d", turn),
			Role:       "tool",
			Kind:       "tool",
			ToolName:   "read_file",
			ToolStatus: "completed",
			ToolInput:  fmt.Sprintf(`{"file_path":"internal/ui/composer_usage_panel.go","offset":%d,"limit":80}`, turn*10),
			Text:       idleWorldLongBlob("code", 40),
			TurnIndex:  turn,
			IsFinal:    true,
			CreatedAt:  start.Add(300 * time.Millisecond).Format(time.RFC3339Nano),
		})

		patchRaw, err := json.Marshal(map[string]string{
			"file_path": "internal/ui/root.go",
			"patch": fmt.Sprintf(
				"diff --git a/internal/ui/root.go b/internal/ui/root.go\n--- a/internal/ui/root.go\n+++ b/internal/ui/root.go\n@@ -%d,3 +%d,4 @@\n // context line\n+// added line %d\n return\n",
				turn+10, turn+10, turn,
			),
		})
		if err != nil {
			t.Fatalf("marshal patch input: %v", err)
		}
		msgs = append(msgs, Message{
			ID:         fmt.Sprintf("patch-%d", turn),
			Role:       "tool",
			Kind:       "tool",
			ToolName:   "apply_patch",
			ToolStatus: "completed",
			ToolInput:  string(patchRaw),
			Text:       idleWorldLongBlob("+", 12),
			TurnIndex:  turn,
			IsFinal:    true,
			CreatedAt:  start.Add(500 * time.Millisecond).Format(time.RFC3339Nano),
		})

		msgs = append(msgs, Message{
			ID:        fmt.Sprintf("asst-mid-%d", turn),
			Role:      "assistant",
			Kind:      "text",
			TurnIndex: turn,
			IsFinal:   true,
			CreatedAt: start.Add(800 * time.Millisecond).Format(time.RFC3339Nano),
			Text: fmt.Sprintf("### 第 %d 轮核对\n\n- 已完成命令输出与文件读取。\n- 使用 `quotaBarSegments` 对齐像素。\n\n```go\nfunc step%d(v float64) float64 {\n\treturn v\n}\n```",
				turn, turn),
		})

		msgs = append(msgs, Message{
			ID:        fmt.Sprintf("asst-end-%d", turn),
			Role:      "assistant",
			Kind:      "text",
			TurnIndex: turn,
			IsFinal:   true,
			CreatedAt: done.Format(time.RFC3339Nano),
			Text:      fmt.Sprintf("第 %d 轮全部检查完成，无未决事项。", turn),
		})

		turnUsage[turn] = TokenUsage{
			Input:         2400 + int64(turn)*100,
			Output:        420 + int64(turn)*10,
			Cached:        1200,
			ContextTokens: 32_000,
			ContextWindow: 200_000,
			DurationMs:    1500,
		}
	}
	fake.SetMessages(openThreadID, msgs)
	fake.SetThreadUsage(openThreadID, ThreadUsage{
		Turns: turnUsage,
		Total: TokenUsage{
			Input:         69_000,
			Output:        10_500,
			Cached:        24_000,
			ContextTokens: 32_000,
			ContextWindow: 200_000,
		},
	})

	fake.providerQuotaResult = []ProviderQuotaWindow{
		{
			Label:       "claude · 5 hours",
			Account:     "idle@example.com",
			Period:      "5h",
			UsedPercent: 42.0,
			Active:      true,
			ResetsAt:    base.Add(150 * time.Minute),
		},
		{
			Label:       "claude · 7 days",
			Account:     "idle@example.com",
			Period:      "7d",
			UsedPercent: 28.0,
			Active:      true,
			ResetsAt:    base.Add(84 * time.Hour),
		},
	}

	var state *chatState
	tt := ui.NewTester(Root(fake, func(s *chatState) {
		state = s
	}), 1000, 700)
	t.Cleanup(func() {
		if state != nil {
			state.close()
		}
	})

	waitFor(t, tt, func() bool {
		if state == nil || !threadReady(state) {
			return false
		}
		_, hasMiniGauge := tt.Find("composer-quota-gauge-claude-5h")
		return hasMiniGauge && hasText(tt, "会话统计")
	})

	// 推进足够时长让入场和进度条动画彻底收敛，验证整窗静止后不再请求下一帧。
	tt.Advance(2 * time.Second)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatalf("整窗空闲 2s 后仍继续请求下一帧")
	}

	// 在同一像素内连续推进假时钟（5h 窗口 18000s / 17px ≈ 1058s/px，30 步共 3s 远小于 1px），不应触发重绘。
	for i := 0; i < 30; i++ {
		now = now.Add(100 * time.Millisecond)
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatalf("假时钟在同一像素内推进后整窗仍请求下一帧 (step=%d)", i)
		}
	}

	// 打开额度详情面板（覆盖 renderQuotaGroupList 的时间进度条像素取整），同样验证动画收敛且推进时钟不重绘。
	if err := tt.Click("额度 " + state.providerDisplayName("claude")); err != nil {
		t.Fatalf("打开额度详情面板失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, "额度列表")
	})
	tt.Advance(2 * time.Second)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatalf("额度详情面板空闲 2s 后仍继续请求下一帧")
	}

	for i := 0; i < 30; i++ {
		now = now.Add(100 * time.Millisecond)
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatalf("假时钟在同一像素内推进后额度详情面板仍请求下一帧 (step=%d)", i)
		}
	}
}
