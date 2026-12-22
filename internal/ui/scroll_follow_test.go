package mcodeui

import (
	"testing"
)

func TestScrollFollowThresholds(t *testing.T) {
	for _, tc := range []struct {
		name     string
		atEnd    bool
		distance float32
		want     bool
	}{
		{"at end distance 40", true, 40, false},
		{"40", false, 40, false},
		{"120", false, 120, false},
		{"121", false, 121, true},
		{"unknown not at end", false, -1, true},
		{"unknown at end", true, -1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldShowJumpToLatest(tc.atEnd, tc.distance); got != tc.want {
				t.Errorf("shouldShowJumpToLatest(%v, %v) = %v, want %v", tc.atEnd, tc.distance, got, tc.want)
			}
		})
	}
}
