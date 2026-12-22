package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func tooltipHasText(tt *ui.Tester, text string) bool {
	return roleHasName(tt, ui.RoleTooltip, text)
}

// roleHasName 判断首个 role 元素是否名为 name，或其边界内有名为 name 的元素（AccessInfo 不含父子关系）。
func roleHasName(tt *ui.Tester, role ui.AccessRole, name string) bool {
	outer, ok := tt.AccessByRole(role, "")
	if !ok {
		return false
	}
	if outer.Name == name {
		return true
	}
	for _, a := range tt.AccessAll() {
		if a.Name == name && outer.UnclippedBounds.Contains(a.UnclippedBounds.Center()) {
			return true
		}
	}
	return false
}

func TestTruncatedTooltip(t *testing.T) {
	setAppReduceMotion(t, true)
	const (
		fileName    = "very_long_component_filename_that_must_truncate_in_narrow_sidebar.tsx"
		filePath    = "src/components/" + fileName
		planHeading = "Implement dynamic truncated tooltip handling for plan approval title"
		procObject  = "internal/ui/very/long/target/path/that/exceeds/narrow/command/row.go"
	)

	cases := []struct {
		name        string
		accessLabel string
		wantTip     string
		narrowW     float32
		wideW       float32
		render      func(s *chatState)
	}{
		{
			name:        "file_manager_row",
			accessLabel: fileName,
			wantTip:     filePath,
			narrowW:     120,
			wideW:       800,
			render: func(s *chatState) {
				renderFileManagerRow(s, fileManagerRowProps{
					key:   "trunc-row",
					icon:  IconFile(),
					name:  fileName,
					entry: FileEntry{Name: fileName, Path: filePath},
				})
			},
		},
		{
			name:        "plan_card_title",
			accessLabel: planHeading,
			wantTip:     planHeading,
			narrowW:     240,
			wideW:       900,
			render: func(s *chatState) {
				renderPlanCard(s, Approval{
					RequestID: "req-plan-trunc",
					Detail:    "# " + planHeading,
				}, false)
			},
		},
		{
			name:        "command_process_object",
			accessLabel: procObject,
			wantTip:     procObject,
			narrowW:     160,
			wideW:       900,
			render: func(s *chatState) {
				renderCommandProcessRow("cmd-trunc", 0, commandProcessView{
					name:   "go",
					object: procObject,
					cpu:    25,
				}, false)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runWidth := func(width float32, wantTip string) {
				t.Helper()
				s := &chatState{}
				tester := ui.NewTester(func() {
					ui.Box().Style(style.Width(width)).Children(func() {
						tc.render(s)
					})
				}, width+80, 120)
				tester.Frame()

				rect, ok := tester.Find(tc.accessLabel)
				if !ok {
					t.Fatalf("width=%g: access node %q not found: %v", width, tc.accessLabel, tester.AccessAll())
				}
				tester.MoveTo(rect.Center())
				tester.Advance(time.Second)
				tester.Frame()
				tip, found := tester.AccessByRole(ui.RoleTooltip, "")
				if found != (wantTip != "") || (found && !tooltipHasText(tester, wantTip)) {
					t.Fatalf("width=%g: Tooltip = %+v, found=%v, want %q", width, tip, found, wantTip)
				}
			}

			runWidth(tc.narrowW, tc.wantTip)
			runWidth(tc.wideW, "")
		})
	}

	t.Run("command_process_object_after_resize", func(t *testing.T) {
		tester := ui.NewTester(func() {
			ui.Box().Style(style.Width(style.Fill)).Children(func() {
				renderCommandProcessRow("cmd-resize", 0, commandProcessView{name: "go", object: procObject, cpu: 25}, false)
			})
		}, 900, 120)
		for _, tc := range []struct {
			width   float32
			wantTip bool
		}{{900, false}, {160, true}, {900, false}} {
			tester.MoveTo(ui.Point{X: 0, Y: 100})
			tester.Resize(tc.width, 120)
			tester.Frame()
			rect, ok := tester.Find(procObject)
			if !ok {
				t.Fatalf("width=%g: access node %q not found", tc.width, procObject)
			}
			tester.MoveTo(rect.Center())
			tester.Advance(time.Second)
			tester.Frame()
			if _, found := tester.AccessByRole(ui.RoleTooltip, ""); found != tc.wantTip || (found && !tooltipHasText(tester, procObject)) {
				t.Fatalf("width=%g: Tooltip found=%v, want=%v", tc.width, found, tc.wantTip)
			}
		}
	})
}
