package mcodeui

import (
	"testing"

	"mcode/internal/testenv"
)

// 删除按钮平时透明，但仍能按 a11y Label 找到并点击（非 hover 状态）。
func TestAttachmentRemoveButtonClickableWhileHidden(t *testing.T) {
	testenv.TempHome(t)
	s := newChatState(NewFakeClient())
	s.attachments = []composerAttachment{{
		LocalID:  "one",
		ID:       "att-1",
		Name:     "one.png",
		MimeType: "image/png",
	}}

	tt := composerTester(s)
	waitFor(t, tt, func() bool { return hasText(tt, "删除附件 one.png") })

	if err := tt.Click("删除附件 one.png"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.attachments) != 0 {
		t.Fatalf("expected hidden remove button to delete the attachment, got %d left", len(s.attachments))
	}
}
