package mcodeui

import "github.com/egoist/mygo/ui"

// ui.Watch runs apply at mount with a zero prev; watchChange reacts to user changes only.
func watchChange[T comparable](get func() T, apply func(v, prev T)) {
	mounted := false
	ui.Watch(get, func(v, prev T) {
		if !mounted {
			mounted = true
			return
		}
		if v != prev {
			apply(v, prev)
		}
	})
}
