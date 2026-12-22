package mcodeui

import (
	"time"

	"mcode/internal/locale"
)

const automationEditorMaxWidth float32 = 700

type automationVisualRow struct {
	Name, Schedule, Next, Plan, Result, Kind string
}

func automationLocalizedCardStatus(auto Automation, running bool) (text string, kind string) {
	switch {
	case running || auto.LastRunStatus == "running":
		return locale.T("swmAutoRunStatusRunning"), "running"
	case auto.Status == "completed":
		return locale.T("swmAutoCompleted"), "succeeded"
	case !auto.Enabled && auto.Status == "failed" && auto.ConsecutiveFailures > 0:
		return locale.T("swmAutoPausedFailures"), "failed"
	case !auto.Enabled:
		return locale.T("swmAutoStatusPaused"), "paused"
	case auto.LastRunStatus == "failed":
		return locale.T("swmAutoLastFailed"), "failed"
	case auto.LastRunStatus == "succeeded":
		return locale.T("swmAutoLastSucceeded"), "succeeded"
	case auto.LastRunStatus == "stopped", auto.LastRunStatus == "canceled", auto.LastRunStatus == "cancelled":
		return locale.T("swmAutoRunStatusStopped"), "stopped"
	}
	return "", ""
}

func automationVisualTime(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	at, now = at.Local(), now.Local()
	if at.Year() != now.Year() {
		return at.Format("2006-01-02 15:04")
	}
	return automationShortTime(at, now)
}

func automationVisualRowFields(a Automation, projectName, scopeID string, running bool, now time.Time) automationVisualRow {
	row := automationVisualRow{Name: a.Name, Schedule: automationScheduleText(a.Schedule)}
	if scopeID == "" && projectName != "" {
		row.Schedule = projectName + " · " + row.Schedule
	}
	if a.Status == "completed" {
		row.Plan = locale.T("swmAutoCompleted")
	} else if !a.Enabled {
		var planKind string
		row.Plan, planKind = automationLocalizedCardStatus(a, false)
		// LastRunStatus can be running even when the schedule is paused.
		if planKind == "running" {
			row.Plan = locale.T("swmAutoStatusPaused")
			if a.Status == "failed" && a.ConsecutiveFailures > 0 {
				row.Plan = locale.T("swmAutoPausedFailures")
			}
		}
	} else {
		row.Next = automationVisualTime(a.NextRunAt, now)
	}
	status, kind := automationRunStatus(a.LastRunStatus)
	if running || a.LastRunStatus == "running" {
		row.Result, row.Kind = locale.T("swmAutoRunStatusRunning"), "running"
	} else if a.LastRunStatus != "" {
		row.Kind = kind
		switch kind {
		case "succeeded":
			if a.Status != "completed" {
				row.Result = locale.T("swmAutoLastSucceeded")
			}
		case "failed":
			row.Result = locale.T("swmAutoLastFailed")
		default:
			row.Result = status
		}
	}
	return row
}
