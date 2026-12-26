package main

import (
	"context"
	"log"
	"sync"

	"github.com/egoist/mygo"

	"mcode/internal/agent/gate"
	"mcode/internal/locale"
	mcodeui "mcode/internal/ui"
)

// 审批通知的按钮 ID。固定取值：macOS 按按钮组合登记通知类别，不能带请求 ID。
const (
	approvalActionAllow = "allow"
	approvalActionDeny  = "deny"
	approvalActionView  = "view"
)

// approvalNotifications 发送带按钮的审批通知，并把按钮点按交回对应的审批请求。
type approvalNotifications struct {
	send    func(id, title, body string, actions []mygo.NotificationAction) error
	respond func(ctx context.Context, a mcodeui.Approval, optionID string) error
	// open 打开通知对应的会话，与点击通知本身相同。
	open func(tag string)

	// sendMu 让同一会话的通知逐条显示，保证 pending 记的就是屏幕上那一条。
	sendMu  sync.Mutex
	mu      sync.Mutex
	pending map[string]mcodeui.Approval
}

// approvalNotificationActions 返回审批通知的按钮：能在通知里看全的低风险请求给允许与拒绝，其余只给查看。
func approvalNotificationActions(a mcodeui.Approval) []mygo.NotificationAction {
	_, _, ok := mcodeui.ApprovalNotificationOptions(a)
	if ok && a.Kind == mcodeui.ApprovalKindCommand {
		_, locked := gate.CheckHardLock(a.Detail, "")
		ok = !locked
	}
	if !ok {
		return []mygo.NotificationAction{{ID: approvalActionView, Title: locale.T("miscAlertActionView"), Foreground: true}}
	}
	return []mygo.NotificationAction{
		{ID: approvalActionAllow, Title: locale.T("miscAlertActionAllow")},
		{ID: approvalActionDeny, Title: locale.T("miscAlertActionDeny"), Destructive: true},
	}
}

func (n *approvalNotifications) notify(id, title, body string, a mcodeui.Approval) error {
	n.sendMu.Lock()
	defer n.sendMu.Unlock()
	// 同一会话的新通知会替换旧通知：显示完成后才登记请求，期间的点按只打开会话，不会答复没看到的请求。
	n.take(id)
	if err := n.send(id, title, body, approvalNotificationActions(a)); err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.pending == nil {
		n.pending = make(map[string]mcodeui.Approval)
	}
	n.pending[id] = a
	return nil
}

func (n *approvalNotifications) take(id string) (mcodeui.Approval, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	a, ok := n.pending[id]
	delete(n.pending, id)
	return a, ok
}

// handle 处理按钮点按；查看、请求已不在（如应用重启过）或答复失败时打开会话。
func (n *approvalNotifications) handle(id, action string) {
	a, ok := n.take(id)
	approve, decline, answerable := mcodeui.ApprovalNotificationOptions(a)
	option := ""
	switch action {
	case approvalActionAllow:
		option = approve
	case approvalActionDeny:
		option = decline
	}
	if !ok || !answerable || option == "" {
		n.open(id)
		return
	}
	if err := n.respond(context.Background(), a, option); err != nil {
		log.Printf("failed to answer approval from notification: %v", err)
		n.open(id)
	}
}
