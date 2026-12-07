package ui

import (
	"slices"
	"testing"
)

type layerPopFitter struct {
	called bool
	onFit  func()
}

func (f *layerPopFitter) fit(float32, float32) {
	if f.called {
		return
	}
	f.called = true
	if f.onFit != nil {
		f.onFit()
	}
}

// TestLayoutLayerPoppedDuringLayout verifies that engine.layout does not
// panic when laying out one layer pops another layer via popLayer, and that
// remaining layers still finish layout.
func TestLayoutLayerPoppedDuringLayout(t *testing.T) {
	d0, d1, d2 := NewSignal(true), NewSignal(true), NewSignal(true)
	var hookID nodeID
	tt := NewTester(func() {
		Dialog(d0, func(panel Element) {
			panel.Children(func() {
				hookID = Box().id
			})
		})
		Dialog(d1, func(panel Element) {
			panel.Children(func() { Text("second") })
		})
		Dialog(d2, func(panel Element) {
			panel.Children(func() { Text("third") })
		})
	}, 400, 400)

	tt.Frame()
	if got := len(tt.e.layers); got != 3 {
		t.Fatalf("expected 3 layers, got %d", got)
	}
	if hookID == 0 {
		t.Fatal("expected hookID to be set")
	}

	l0, l1, l2 := tt.e.layers[0], tt.e.layers[1], tt.e.layers[2]
	fitter := &layerPopFitter{
		onFit: func() {
			tt.e.popLayer(l1)
		},
	}
	tt.e.x(hookID).widget = fitter
	tt.e.mark(hookID, dirtyLayout)

	tt.Resize(440, 440)

	if !fitter.called {
		t.Fatal("expected fitter hook to run during layoutLayer")
	}
	if slices.Contains(tt.e.layers, l1) {
		t.Fatal("expected popped layer to be removed from e.layers")
	}
	if !slices.Contains(tt.e.layers, l0) || !slices.Contains(tt.e.layers, l2) {
		t.Fatalf("expected remaining layers l0 and l2 in e.layers, got %d layers", len(tt.e.layers))
	}
	for name, l := range map[string]*layer{"l0": l0, "l2": l2} {
		n := tt.e.n(l.root)
		if !n.laid || n.w != 440 || n.h != 440 {
			t.Errorf("%s not laid out at resized size: laid=%v w=%v h=%v", name, n.laid, n.w, n.h)
		}
	}
}
