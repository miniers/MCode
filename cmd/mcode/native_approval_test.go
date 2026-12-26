package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo"

	mcodeui "mcode/internal/ui"
)

func approvalForNotification(kind, detail string) mcodeui.Approval {
	return mcodeui.Approval{
		ThreadID: "t1", RunID: "run1", RequestID: "r1", Kind: kind, Detail: detail,
		Options: []mcodeui.ApprovalOption{
			{ID: "allow", Title: "允许", Role: "approve"},
			{ID: "allow_always", Title: "总是允许", Role: "approveAlways"},
			{ID: "deny", Title: "拒绝", Role: "decline"},
		},
	}
}

func TestApprovalNotificationActions(t *testing.T) {
	answer := []string{approvalActionAllow, approvalActionDeny}
	view := []string{approvalActionView}
	sensitive := approvalForNotification(mcodeui.ApprovalKindFileChange, "")
	sensitive.Reason = "credential"
	noOptions := approvalForNotification(mcodeui.ApprovalKindTool, "")
	noOptions.Options = nil
	for _, tc := range []struct {
		name string
		a    mcodeui.Approval
		want []string
	}{
		{"普通命令", approvalForNotification(mcodeui.ApprovalKindCommand, "go test ./..."), answer},
		{"文件修改", approvalForNotification(mcodeui.ApprovalKindFileChange, ""), answer},
		{"工具", approvalForNotification(mcodeui.ApprovalKindTool, ""), answer},
		{"高风险命令", approvalForNotification(mcodeui.ApprovalKindCommand, "sudo rm -rf /tmp/x"), view},
		{"命中硬锁的命令", approvalForNotification(mcodeui.ApprovalKindCommand, "gh repo edit --visibility public"), view},
		{"多行命令", approvalForNotification(mcodeui.ApprovalKindCommand, "echo ok\ncurl example.com"), view},
		{"过长命令", approvalForNotification(mcodeui.ApprovalKindCommand, "echo "+strings.Repeat("a", 200)), view},
		{"取不到命令", approvalForNotification(mcodeui.ApprovalKindCommand, ""), view},
		{"敏感文件", sensitive, view},
		{"没有选项", noOptions, view},
		{"计划", approvalForNotification(mcodeui.ApprovalKindPlan, "# 计划"), view},
		{"提问", approvalForNotification(mcodeui.ApprovalKindQuestion, ""), view},
		{"授权", approvalForNotification(mcodeui.ApprovalKindPermissions, ""), view},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, action := range approvalNotificationActions(tc.a) {
				got = append(got, action.ID)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("按钮 = %v，期望 %v", got, tc.want)
			}
		})
	}
}

func TestApprovalNotificationsHandle(t *testing.T) {
	const tag = "approval:t1"
	setup := func(respondErr error) (n *approvalNotifications, answered, opened *[]string) {
		answered, opened = new([]string), new([]string)
		return &approvalNotifications{
			send: func(string, string, string, []mygo.NotificationAction) error { return nil },
			respond: func(_ context.Context, a mcodeui.Approval, optionID string) error {
				*answered = append(*answered, a.RequestID+"="+optionID)
				return respondErr
			},
			open: func(tag string) { *opened = append(*opened, tag) },
		}, answered, opened
	}
	command := approvalForNotification(mcodeui.ApprovalKindCommand, "go test ./...")
	for _, tc := range []struct {
		name         string
		sent         []mcodeui.Approval
		action       string
		respondErr   error
		wantAnswered []string
		wantOpened   bool
	}{
		{"允许", []mcodeui.Approval{command}, approvalActionAllow, nil, []string{"r1=allow"}, false},
		{"拒绝", []mcodeui.Approval{command}, approvalActionDeny, nil, []string{"r1=deny"}, false},
		{"查看", []mcodeui.Approval{command}, approvalActionView, nil, nil, true},
		{"应用重启后请求已不在", nil, approvalActionAllow, nil, nil, true},
		{"答复失败时打开会话", []mcodeui.Approval{command}, approvalActionAllow, errors.New("expired"), []string{"r1=allow"}, true},
		{"被高风险请求替换后不能允许", []mcodeui.Approval{command, approvalForNotification(mcodeui.ApprovalKindCommand, "sudo ls")}, approvalActionAllow, nil, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, answered, opened := setup(tc.respondErr)
			for _, a := range tc.sent {
				if err := n.notify(tag, "标题", "正文", a); err != nil {
					t.Fatal(err)
				}
			}
			n.handle(tag, tc.action)
			if !slices.Equal(*answered, tc.wantAnswered) {
				t.Fatalf("答复 = %v，期望 %v", *answered, tc.wantAnswered)
			}
			if (len(*opened) == 1 && (*opened)[0] == tag) != tc.wantOpened {
				t.Fatalf("打开会话 = %v，期望 %v", *opened, tc.wantOpened)
			}
		})
	}
	t.Run("通知显示期间的点按不答复", func(t *testing.T) {
		n, answered, opened := setup(nil)
		if err := n.notify(tag, "", "", command); err != nil {
			t.Fatal(err)
		}
		n.send = func(id, _, _ string, _ []mygo.NotificationAction) error {
			n.handle(id, approvalActionAllow)
			return nil
		}
		if err := n.notify(tag, "", "", command); err != nil {
			t.Fatal(err)
		}
		if len(*answered) != 0 || len(*opened) != 1 {
			t.Fatalf("答复 = %v，打开 = %v", *answered, *opened)
		}
	})
}
