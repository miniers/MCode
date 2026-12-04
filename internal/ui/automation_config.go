package mcodeui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

func automationConfigLines(a Automation) []string {
	lines := []string{a.Prompt}
	schedule := automationScheduleText(a.Schedule)
	if a.Schedule.Timezone != "" {
		schedule += " · " + a.Schedule.Timezone
	}
	lines = append(lines, schedule)
	for _, field := range []struct {
		key, value string
		permission bool
	}{
		{"swmAutoFieldRunMode", a.RunMode, false}, {"swmAutoFieldProvider", a.Provider, false}, {"swmAutoFieldModel", a.Model, false},
		{"swmAutoFieldEffort", a.Effort, false}, {"swmAutoFieldPermission", a.RuntimeMode, true}, {"swmAutoFieldStopWhen", a.StopWhen, false},
	} {
		if strings.TrimSpace(field.value) != "" {
			value := field.value
			if field.permission {
				value = automationRuntimeModeLabel(value)
			}
			lines = append(lines, locale.T("swmFieldKV", "name", locale.T(field.key), "value", value))
		}
	}
	maxRuns := a.MaxRuns
	if maxRuns == 0 {
		maxRuns = a.MaxIterations
	}
	if maxRuns == 0 {
		lines = append(lines, locale.T("swmAutoUnlimited"))
	} else {
		lines = append(lines, locale.T("swmAutoMaxRunsCount", "count", maxRuns))
	}
	if a.CatchUp {
		lines = append(lines, locale.T("swmAutoCatchUpOn"))
	} else {
		lines = append(lines, locale.T("swmAutoCatchUpOff"))
	}
	if a.MaxConsecutiveFailures > 0 {
		lines = append(lines, locale.T("swmAutoPauseAfterFailures", "count", a.MaxConsecutiveFailures))
	}
	return lines
}

func renderAutomationConfig(a Automation) {
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	// TODO(mygo 1.0): ui.Motion is not in 1.0: see docs/ui/migration.md
	ui.Column().Key("automation-config").Style(ui.Style{Width: s.Fill, Gap: Space7}).Transition(motionTransition(ui.ElementTransition{Duration: DurBase, Enter: &ui.Motion{Opacity: 0}})).Children(func() {
		ui.Text(a.Prompt).Style(ui.Style{FontSize: uiFont(TypeBody), Width: s.Fill, TextColor: ThemePrimaryText()}).Selectable()
		section := func(key, title string, body func()) {
			ui.Column().Key(key).Style(ui.Style{Width: s.Fill, Gap: Space3}).Children(func() {
				ui.Text(title).Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 500, TextColor: ThemePrimaryText()})
				body()
			})
		}
		field := func(name, value string) {
			if strings.TrimSpace(value) != "" {
				ui.Text(locale.T("swmFieldKV", "name", name, "value", value)).Style(ui.Style{FontSize: uiFont(TypeFootnote), Width: s.Fill, TextColor: ThemePrimaryText()}).Selectable()
			}
		}
		section("automation-config-schedule", locale.T("swmAutoSectionSchedule"), func() {
			schedule := automationScheduleText(a.Schedule)
			if a.Schedule.Timezone != "" {
				schedule += " · " + a.Schedule.Timezone
			}
			field(locale.T("swmAutoFieldSchedule"), schedule)
			status := locale.T("swmAutoStatusPaused")
			if a.Enabled {
				status = locale.T("swmAutoStatusEnabled")
			}
			field(locale.T("swmAutoFieldStatus"), status)
		})
		section("automation-config-execution", locale.T("swmAutoSectionExecution"), func() {
			field(locale.T("swmAutoFieldRunMode"), a.RunMode)
			field(locale.T("swmAutoFieldProvider"), a.Provider)
			field(locale.T("swmAutoFieldModel"), a.Model)
			field(locale.T("swmAutoFieldEffort"), a.Effort)
			if a.RuntimeMode != "" {
				field(locale.T("swmAutoFieldPermission"), automationRuntimeModeLabel(a.RuntimeMode))
			}
		})
		section("automation-config-limits", locale.T("swmAutoSectionLimits"), func() {
			field(locale.T("swmAutoFieldStopWhen"), a.StopWhen)
			maxRuns := a.MaxRuns
			if maxRuns == 0 {
				maxRuns = a.MaxIterations
			}
			limit := locale.T("swmAutoUnlimited")
			if maxRuns != 0 {
				limit = locale.T("swmAutoMaxRunsCount", "count", maxRuns)
			}
			field(locale.T("swmAutoFieldRunLimit"), limit)
			catchUp := locale.T("swmAutoSwitchOff")
			if a.CatchUp {
				catchUp = locale.T("swmAutoSwitchOn")
			}
			field(locale.T("swmAutoFieldCatchUp"), catchUp)
			if a.MaxConsecutiveFailures > 0 {
				field(locale.T("swmAutoFieldPause"), locale.T("swmAutoPauseAfterFailures", "count", a.MaxConsecutiveFailures))
			}
		})
	})
}
