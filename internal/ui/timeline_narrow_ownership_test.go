package mcodeui

import "testing"

func TestTimelineNarrowSignalsOwnedByState(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)

	s1, _ := buildRoot(NewFakeClient())
	t.Cleanup(s1.close)
	s2, _ := buildRoot(NewFakeClient())
	t.Cleanup(s2.close)

	sig1A := s1.timelineExpandedRevSignal()
	sig1B := s1.timelineExpandedRevSignal()
	if sig1A == nil || sig1A != sig1B {
		t.Fatalf("同一 chatState 两次调用 timelineExpandedRevSignal 应返回同一信号：got %p and %p", sig1A, sig1B)
	}
	if s1.timelineNarrow == nil || s1.timelineNarrow.expandedRev != sig1A {
		t.Fatalf("s1.timelineNarrow.expandedRev 应等于返回值：ns=%v", s1.timelineNarrow)
	}

	sig2 := s2.timelineExpandedRevSignal()
	if sig2 == nil || sig2 == sig1A {
		t.Fatalf("不同 chatState 应返回不同信号：sig1=%p sig2=%p", sig1A, sig2)
	}
	if s2.timelineNarrow == nil || s2.timelineNarrow.expandedRev != sig2 {
		t.Fatalf("s2.timelineNarrow.expandedRev 应等于返回值：ns=%v", s2.timelineNarrow)
	}
}
