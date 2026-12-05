package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestSplitPlanDetails(t *testing.T) {
	cases := []struct {
		name        string
		plan        string
		wantSummary string
		wantDetails string
	}{
		{
			name:        "有执行细节标题时拆分",
			plan:        "# 整体思路\n\n摘要说明。\n\n## 执行细节\n\n1. 第一步\n2. 第二步\n",
			wantSummary: "# 整体思路\n\n摘要说明。",
			wantDetails: "1. 第一步\n2. 第二步",
		},
		{
			name:        "无执行细节标题时原样返回",
			plan:        "# 整体思路\n\n## 改动点\n\n1. 改 UI\r\n",
			wantSummary: "# 整体思路\n\n## 改动点\n\n1. 改 UI\r\n",
			wantDetails: "",
		},
		{
			name:        "仅在反引号代码围栏内时不拆分",
			plan:        "# 整体思路\n\n```markdown\n## 执行细节\n示例\n```\n\n结尾说明",
			wantSummary: "# 整体思路\n\n```markdown\n## 执行细节\n示例\n```\n\n结尾说明",
			wantDetails: "",
		},
		{
			name:        "仅在波浪号代码围栏内时不拆分",
			plan:        "# 整体思路\n\n~~~\n## 执行细节\n示例\n~~~\n",
			wantSummary: "# 整体思路\n\n~~~\n## 执行细节\n示例\n~~~\n",
			wantDetails: "",
		},
		{
			name:        "代码围栏外首个执行细节才拆分",
			plan:        "# 整体思路\n\n```\n## 执行细节\n围栏内\n```\n\n## 执行细节\n\n真实细节",
			wantSummary: "# 整体思路\n\n```\n## 执行细节\n围栏内\n```",
			wantDetails: "真实细节",
		},
		{
			name:        "CRLF换行正确规范并拆分",
			plan:        "# 整体思路\r\n\r\n摘要内容\r\n\r\n  ## 执行细节  \r\n\r\n细节第一行\r\n细节第二行\r\n",
			wantSummary: "# 整体思路\n\n摘要内容",
			wantDetails: "细节第一行\n细节第二行",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotSummary, gotDetails := splitPlanDetails(tc.plan)
			if gotSummary != tc.wantSummary || gotDetails != tc.wantDetails {
				t.Fatalf("splitPlanDetails() = (%q, %q), want (%q, %q)",
					gotSummary, gotDetails, tc.wantSummary, tc.wantDetails)
			}
		})
	}
}

func TestSplitPlanDetailsEnglishHeading(t *testing.T) {
	cases := []struct {
		name        string
		plan        string
		wantSummary string
		wantDetails string
	}{
		{
			name:        "英文标题能拆分",
			plan:        "# Overview\n\nSummary text.\n\n  ## Implementation details  \n\n1. Step one\n2. Step two\n",
			wantSummary: "# Overview\n\nSummary text.",
			wantDetails: "1. Step one\n2. Step two",
		},
		{
			name:        "英文标题在代码围栏内不拆分",
			plan:        "# Overview\n\n```markdown\n## Implementation details\nExample\n```\n\n~~~md\n## Implementation details\n~~~\n\nTail",
			wantSummary: "# Overview\n\n```markdown\n## Implementation details\nExample\n```\n\n~~~md\n## Implementation details\n~~~\n\nTail",
			wantDetails: "",
		},
		{
			name:        "英文标题大小写不匹配时不拆分",
			plan:        "# Overview\n\n## implementation details\n\n1. Step one\n",
			wantSummary: "# Overview\n\n## implementation details\n\n1. Step one\n",
			wantDetails: "",
		},
		{
			name:        "中文标题照旧能拆分",
			plan:        "# 整体思路\n\n摘要说明。\n\n## 执行细节\n\n1. 第一步\n",
			wantSummary: "# 整体思路\n\n摘要说明。",
			wantDetails: "1. 第一步",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotSummary, gotDetails := splitPlanDetails(tc.plan)
			if gotSummary != tc.wantSummary || gotDetails != tc.wantDetails {
				t.Fatalf("splitPlanDetails() = (%q, %q), want (%q, %q)",
					gotSummary, gotDetails, tc.wantSummary, tc.wantDetails)
			}
		})
	}
}

func TestPlanMarkdownExecutionDetailsFold(t *testing.T) {
	plan := "# 整体思路\n\n这是计划摘要文字。\n\n## 执行细节\n\n这里是默认收起的执行细节正文。"

	t.Run("带展开收起动效", func(t *testing.T) {
		setAppReduceMotion(t, false)
		s := newChatState(nil)
		tt := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(Space3)).Children(func() {
				renderPlanMarkdown(s, "plan-fold-test", plan, 0)
			})
		}, 800, 600)
		tt.Frame()

		if !hasText(tt, "这是计划摘要文字。") {
			t.Fatalf("默认应显示摘要文字，texts=%v", tt.Texts())
		}
		if hasText(tt, "这里是默认收起的执行细节正文。") {
			t.Fatalf("执行细节正文默认应不可见，texts=%v", tt.Texts())
		}
		if !hasText(tt, "执行细节") {
			t.Fatalf("应存在「执行细节」开关，texts=%v", tt.Texts())
		}

		if err := tt.Click("执行细节"); err != nil {
			t.Fatalf("点击「执行细节」开关失败: %v", err)
		}
		if !tt.FrameRequested() {
			t.Fatal("点击展开后应启动动效并请求下一帧")
		}

		for i := 0; i < 20; i++ {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
		if !hasText(tt, "这里是默认收起的执行细节正文。") {
			t.Fatalf("展开动画结束后应可见执行细节正文，texts=%v", tt.Texts())
		}
		if tt.FrameRequested() {
			t.Fatal("展开动画结束后不应继续请求下一帧")
		}
	})

	t.Run("减少动效直接展开", func(t *testing.T) {
		setAppReduceMotion(t, true)
		s := newChatState(nil)
		tt := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(Space3)).Children(func() {
				renderPlanMarkdown(s, "plan-fold-reduce", plan, 0)
			})
		}, 800, 600)
		tt.Frame()

		if err := tt.Click("执行细节"); err != nil {
			t.Fatalf("点击「执行细节」开关失败: %v", err)
		}
		if !hasText(tt, "这里是默认收起的执行细节正文。") {
			t.Fatalf("减少动效开启时点击后应直接可见执行细节正文，texts=%v", tt.Texts())
		}
		if tt.FrameRequested() {
			t.Fatal("减少动效开启时不应持续请求帧")
		}
	})
}
