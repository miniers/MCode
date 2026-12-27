package mcodeui

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"mcode/internal/testenv"
)

// messageMediaClient 在 FakeClient 上补一个可读回附件原始字节的 ReadMessageMedia。
type messageMediaClient struct {
	*FakeClient
	data []byte
	err  error
	// onRecall 在撤回请求期间执行，用于模拟用户切换会话。
	onRecall func()
}

func (c *messageMediaClient) ReadMessageMedia(context.Context, string, string, string, string) (string, []byte, error) {
	return "image/png", c.data, c.err
}

func (c *messageMediaClient) RecallTurn(ctx context.Context, threadID, messageID string) (string, error) {
	if c.onRecall != nil {
		c.onRecall()
	}
	return c.FakeClient.RecallTurn(ctx, threadID, messageID)
}

var mediaMessage = Message{ID: "u1", Role: "user", Text: "看这张图", Media: []MessageMedia{
	{ID: "m1", Name: "shot.png", MimeType: "image/png"},
	{ID: "m2", Name: "docs", MimeType: directoryMimeType, Path: "/tmp/docs"},
}}

func newRecallMediaState(t *testing.T, client *messageMediaClient) *chatState {
	t.Helper()
	testenv.TempHome(t)
	client.recallTurnText = mediaMessage.Text
	s := newChatState(client)
	t.Cleanup(s.close)
	s.mu.Lock()
	s.selectedThreadID = "t1"
	s.threads = []Thread{{ID: "t1", IsRunning: true}}
	s.messages = []Message{mediaMessage}
	s.mu.Unlock()
	return s
}

// waitState 轮询等待后台停止流程落到指定状态；cond 在持锁时求值。
func waitState(t *testing.T, s *chatState, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		ok := cond()
		s.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("等待停止流程超时")
}

func assertRestoredMedia(t *testing.T, atts []composerAttachment, data []byte) {
	t.Helper()
	if len(atts) != 2 || atts[0].Name != "shot.png" || !bytes.Equal(atts[0].RetryData, data) {
		t.Fatalf("图片没有完整回到输入框: %+v", atts)
	}
	if !atts[1].ByPath || atts[1].SourcePath != "/tmp/docs" {
		t.Fatalf("路径附件没有回到输入框: %+v", atts[1])
	}
}

func TestStopRecallRestoresAttachments(t *testing.T) {
	client := &messageMediaClient{FakeClient: NewFakeClient(), data: []byte("png-bytes")}
	s := newRecallMediaState(t, client)
	s.stopOrRecall()
	waitState(t, s, func() bool { return s.pendingDraftFill != nil })

	s.mu.Lock()
	text, atts := *s.pendingDraftFill, s.attachments
	s.mu.Unlock()
	if text != mediaMessage.Text {
		t.Fatalf("回填文字 = %q", text)
	}
	assertRestoredMedia(t, atts, client.data)

	// 编辑后重新发送时附件必须真的上传。
	ids, err := s.uploadPendingAttachments(context.Background(), "t1", []string{atts[0].LocalID, atts[1].LocalID})
	if err != nil || len(ids) != 2 {
		t.Fatalf("重新上传附件: ids=%v err=%v", ids, err)
	}
}

// TestStopKeepsMessageWhenAttachmentsCannotReturn 验证附件放不回输入框时只停止、不删消息。
func TestStopKeepsMessageWhenAttachmentsCannotReturn(t *testing.T) {
	for name, setup := range map[string]func(*messageMediaClient, *chatState){
		"读取失败":   func(c *messageMediaClient, _ *chatState) { c.err = errors.New("读取失败") },
		"输入框有内容": func(_ *messageMediaClient, s *chatState) { s.draft = "新的草稿" },
	} {
		t.Run(name, func(t *testing.T) {
			client := &messageMediaClient{FakeClient: NewFakeClient(), data: []byte("png-bytes")}
			s := newRecallMediaState(t, client)
			setup(client, s)
			s.stopOrRecall()
			waitState(t, s, func() bool { return s.interrupted["t1"] })
			client.mu.Lock()
			defer client.mu.Unlock()
			if len(client.recallTurnCalls) != 0 || len(client.interruptCalls) != 1 {
				t.Fatalf("应只停止不撤回: recall=%v interrupt=%v", client.recallTurnCalls, client.interruptCalls)
			}
		})
	}
}

func TestStopRecallAfterThreadSwitchKeepsDraft(t *testing.T) {
	client := &messageMediaClient{FakeClient: NewFakeClient(), data: []byte("png-bytes")}
	s := newRecallMediaState(t, client)
	client.onRecall = func() { s.selectThread("t2") }
	s.stopOrRecall()
	waitState(t, s, func() bool { return s.drafts["t1"].Text == mediaMessage.Text })
	s.mu.Lock()
	defer s.mu.Unlock()
	assertRestoredMedia(t, s.drafts["t1"].Attachments, client.data)
	if len(s.attachments) != 0 {
		t.Fatalf("附件串到了别的会话: %+v", s.attachments)
	}
}

func TestInlineEditResendsAttachments(t *testing.T) {
	fake := NewFakeClient()
	client := &messageMediaClient{FakeClient: fake, data: []byte("png-bytes")}
	s := newRecallMediaState(t, client)
	s.mu.Lock()
	s.threads = []Thread{{ID: "t1", ProjectID: "p1"}}
	s.mu.Unlock()
	s.submitInlineEdit("u1", "改过的文字")
	waitState(t, s, func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.sendWithAttachCalls) == 1
	})
	fake.mu.Lock()
	defer fake.mu.Unlock()
	call := fake.sendWithAttachCalls[0]
	if call.Text != "改过的文字" || len(call.AttachmentIDs) != 2 {
		t.Fatalf("编辑重发丢了附件: %+v", call)
	}
	if len(fake.uploadCalls) != 1 || !bytes.Equal(fake.uploadCalls[0].Data, client.data) || len(fake.attachPathCalls) != 1 {
		t.Fatalf("附件没有重新上传: %+v %+v", fake.uploadCalls, fake.attachPathCalls)
	}
}
