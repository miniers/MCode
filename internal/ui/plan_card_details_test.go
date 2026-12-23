package mcodeui

import (
	"context"
	"slices"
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

// 「概要｜细节」切换正文并写进配置，下一张计划卡沿用上次的选择。
func TestPlanViewSwitchRemembersChoice(t *testing.T) {
	plan := "# 整体思路\n\n这是计划摘要文字。\n\n## 执行细节\n\n这里是执行细节正文。"
	s := newChatState(nil)
	st := NewSettingsState(settingsTestDir(t), nil, s)
	setChatSettings(s, st)
	t.Cleanup(func() { setChatSettings(s, nil) })
	mount := func() *ui.Tester {
		tt := ui.NewTester(func() {
			s.bindUIContext(ui.Current())
			st.bindUI(ui.Current())
			ui.Column().Style(style.Width(style.Fill)).Children(func() {
				renderTimelinePlanCard(s, resolvedPlan{ID: "p1", Plan: plan}, true)
			})
		}, 800, 600)
		tt.Frame()
		return tt
	}

	tt := mount()
	if !hasText(tt, "这是计划摘要文字。") || hasText(tt, "这里是执行细节正文。") {
		t.Fatalf("默认应只显示概要，texts=%v", tt.Texts())
	}
	if err := tt.Click("细节"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if !hasText(tt, "这是计划摘要文字。") || !hasText(tt, "这里是执行细节正文。") {
		t.Fatalf("细节应显示全文，texts=%v", tt.Texts())
	}
	assertReactiveClean(t, tt, "plan_card")
	if !st.cfg.Session.PlanDetailsShown {
		t.Fatal("选择没有写进配置")
	}
	if tt = mount(); !hasText(tt, "这里是执行细节正文。") {
		t.Fatalf("新卡片没有沿用上次的选择，texts=%v", tt.Texts())
	}
}

func TestPlanChecklist(t *testing.T) {
	plan := "# 标题\n\n- [x] 改文案\n- [x] 改图标\r\n- [ ] 手动验证\n  - [x] 子项\n\n```\n- [x] 示例\n```\n\n## 执行细节\n- [x] 改 a.go"
	text, items := planChecklist(plan, map[string]bool{"改图标": true})
	if !slices.Equal(items, []string{"改文案", "改图标"}) {
		t.Fatalf("items = %q", items)
	}
	want := "# 标题\n\n- [x] 改文案\n- [ ] 改图标\n- 手动验证\n  - 子项\n\n```\n- [x] 示例\n```\n\n## 执行细节\n- 改 a.go"
	if text != want {
		t.Fatalf("text = %q, want %q", text, want)
	}
	native := "- [ ] 第一步\n- [ ] 第二步"
	if text, items := planChecklist(native, nil); text != native || items != nil {
		t.Fatalf("没有可选项时应原样返回：%q %q", text, items)
	}
}

type planRespondClient struct {
	*FakeClient
	answers chan map[string][]string
}

func (c *planRespondClient) RespondAnswers(_ context.Context, _ Approval, _ string, answers map[string][]string, _ bool) error {
	c.answers <- answers
	return nil
}

// 去掉一项后批准，只把去掉的项交给后端；全部去掉时不能批准。
func TestPlanPartialApproval(t *testing.T) {
	client := &planRespondClient{FakeClient: NewFakeClient(), answers: make(chan map[string][]string, 1)}
	s := newChatState(client)
	s.selectedThreadID = "t1"
	a := Approval{
		ThreadID: "t1", RequestID: "r1", Kind: ApprovalKindPlan, PartialApproval: true,
		Detail:  "# 标题\n\n- [x] 改文案\n- [x] 改图标",
		Options: []ApprovalOption{{ID: "allow", Role: "approve"}, {ID: "deny", Role: "decline"}},
	}
	s.approvals = []Approval{a}
	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		ui.Column().Style(style.Width(style.Fill)).Children(func() {
			renderTimelinePlanCard(s, resolvedPlan{ID: "r1", Plan: a.Detail}, true)
			renderPlanCard(s, a, false)
		})
	}, 800, 600)
	settle := func() {
		for range 3 {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
	}
	settle()
	toggle := func(item string) {
		t.Helper()
		box, ok := tt.AccessByRole(ui.RoleCheckBox, item)
		if !ok {
			t.Fatalf("找不到勾选框 %q", item)
		}
		tt.ClickAt(ui.Point{X: box.Bounds.X + box.Bounds.W/2, Y: box.Bounds.Y + box.Bounds.H/2})
		settle()
	}

	toggle("改图标")
	if !hasText(tt, "已选 1/2") {
		t.Fatalf("应显示已选数量，texts=%v", tt.Texts())
	}
	toggle("改文案")
	s.respondApproval(a, "allow")
	select {
	case got := <-client.answers:
		t.Fatalf("全部去掉时不应提交：%v", got)
	default:
	}
	toggle("改文案")
	s.respondApproval(a, "allow")
	select {
	case got := <-client.answers:
		if len(got) != 1 || !slices.Equal(got["excluded"], []string{"改图标"}) {
			t.Fatalf("answers = %v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("没有提交批准")
	}
	assertReactiveClean(t, tt, "plan_card")
}

func TestResolvedPlanShowsExcluded(t *testing.T) {
	p, ok := parsePlanDecisionMessage(Message{Kind: planDecisionMessageKind, Text: `{"requestID":"r1","plan":"- [x] 甲\n- [x] 乙","approved":true,"excluded":["乙"]}`})
	if !ok || p.checklist() != "- [x] 甲\n- [ ] 乙" {
		t.Fatalf("checklist = %q ok=%v", p.checklist(), ok)
	}
}
