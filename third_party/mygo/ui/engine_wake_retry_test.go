package ui

import (
	"testing"
	"time"
)

func TestWakeRerequestsStalledFrame(t *testing.T) {
	label := NewSignal("initial")
	tt := NewTester(func() { Text(label) }, 200, 100)

	label.Set("requested")
	if !tt.e.asked || !tt.h.asked {
		t.Fatal("signal change did not request a frame")
	}
	tt.h.asked = false // Drop the host request without drawing a frame.
	requestedAt := tt.h.clock

	tt.h.clock = requestedAt.Add(499 * time.Millisecond)
	label.Set("before timeout")
	if tt.h.asked {
		t.Fatal("frame requested again before the timeout")
	}

	tt.h.clock = requestedAt.Add(500 * time.Millisecond)
	label.Set("at timeout")
	if tt.h.asked {
		t.Fatal("frame requested again at the timeout")
	}

	tt.h.clock = requestedAt.Add(501 * time.Millisecond)
	tt.e.inFrame = true
	label.Set("during frame")
	tt.e.inFrame = false
	if tt.h.asked {
		t.Fatal("frame requested again while drawing")
	}

	label.Set("after timeout")
	if !tt.e.asked || !tt.h.asked {
		t.Fatal("stalled frame was not requested again after the timeout")
	}

	tt.h.asked = false
	label.Set("after retry")
	if tt.h.asked {
		t.Fatal("frame requested again immediately after retrying")
	}
}
