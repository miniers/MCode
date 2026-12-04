package mcodeui

import (
	"errors"
	"testing"
)

func TestFileManagerOpsDraftSurvivesBackgroundFinish(t *testing.T) {
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	st := getFileManagerState(s)

	s.openFileManagerOpsDialog(fileManagerOpsNewFile, "", "")
	const draft = "user-typing.txt"
	st.opsNameDraftSignal().Set(draft)

	op := st.opsSignal().Peek()

	staleOp := op
	staleOp.gen = op.gen - 1
	s.finishFileManagerOps(staleOp, "stale.txt", nil)
	if got := st.opsNameDraftSignal().Peek(); got != draft {
		t.Fatalf("不匹配 gen 的后台完成回调改动了 opsNameDraft：got %q, want %q", got, draft)
	}

	s.finishFileManagerOps(op, "user-typing.txt", errors.New("创建失败"))
	if got := st.opsNameDraftSignal().Peek(); got != draft {
		t.Fatalf("失败的后台完成回调改动了 opsNameDraft：got %q, want %q", got, draft)
	}
}
