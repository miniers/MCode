package config

import (
	"maps"
	"slices"
)

func copyIntPtr(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneProviderConfig(p ProviderConfig) ProviderConfig {
	p.ResidentIdleMinutes = copyIntPtr(p.ResidentIdleMinutes)
	return p
}

func cloneConfig(c Config) Config {
	c.AutoCheckUpdate = copyBoolPtr(c.AutoCheckUpdate)
	c.QuickReplies = slices.Clone(c.QuickReplies)

	c.Session.ShowReasoning = copyBoolPtr(c.Session.ShowReasoning)
	c.Session.AutoCollapseReasoning = copyBoolPtr(c.Session.AutoCollapseReasoning)
	c.Session.PinSentMessage = copyBoolPtr(c.Session.PinSentMessage)
	c.Session.ConciseRepliesEnabled = copyBoolPtr(c.Session.ConciseRepliesEnabled)
	c.Session.ReadablePlanEnabled = copyBoolPtr(c.Session.ReadablePlanEnabled)
	c.Session.ReplyLanguage = copyStringPtr(c.Session.ReplyLanguage)
	c.Session.AskCompactBeforeResume = copyBoolPtr(c.Session.AskCompactBeforeResume)
	c.Session.SkillsInjectsPrompt = copyBoolPtr(c.Session.SkillsInjectsPrompt)

	c.Models.Pins = slices.Clone(c.Models.Pins)
	if c.Models.Preferences != nil {
		prefs := make(map[string]ModelPreference, len(c.Models.Preferences))
		for k, v := range c.Models.Preferences {
			v.Effort = copyStringPtr(v.Effort)
			prefs[k] = v
		}
		c.Models.Preferences = prefs
	}

	c.Providers.Claude = cloneProviderConfig(c.Providers.Claude)
	c.Providers.Codex = cloneProviderConfig(c.Providers.Codex)
	c.Providers.Agy = cloneProviderConfig(c.Providers.Agy)
	c.Providers.Copilot = cloneProviderConfig(c.Providers.Copilot)
	c.Providers.Pi = cloneProviderConfig(c.Providers.Pi)
	c.Providers.Mcode = cloneProviderConfig(c.Providers.Mcode)
	c.Providers.Omp = cloneProviderConfig(c.Providers.Omp)
	c.Providers.CommandCode = cloneProviderConfig(c.Providers.CommandCode)
	if c.Providers.ACP != nil {
		acp := make(map[string]ProviderConfig, len(c.Providers.ACP))
		for k, v := range c.Providers.ACP {
			acp[k] = cloneProviderConfig(v)
		}
		c.Providers.ACP = acp
	}
	if c.Providers.Presets != nil {
		c.Providers.Presets = maps.Clone(c.Providers.Presets)
	}
	if c.Providers.MagpieAgents != nil {
		ma := make(map[string]MagpieAgentConfig, len(c.Providers.MagpieAgents))
		for k, v := range c.Providers.MagpieAgents {
			if v.Selections != nil {
				sels := make([]MagpieSelection, len(v.Selections))
				for i, sel := range v.Selections {
					sel.Models = slices.Clone(sel.Models)
					sels[i] = sel
				}
				v.Selections = sels
			}
			ma[k] = v
		}
		c.Providers.MagpieAgents = ma
	}
	if c.Providers.Custom != nil {
		custom := make([]CustomEndpointConfig, len(c.Providers.Custom))
		for i, ce := range c.Providers.Custom {
			ce.PiModels = slices.Clone(ce.PiModels)
			ce.QuotaProviders = slices.Clone(ce.QuotaProviders)
			custom[i] = ce
		}
		c.Providers.Custom = custom
	}
	c.Providers.Anthropic.Enabled = copyBoolPtr(c.Providers.Anthropic.Enabled)

	c.Orchestration.Enabled = copyBoolPtr(c.Orchestration.Enabled)
	c.Orchestration.AutoDelegate = copyBoolPtr(c.Orchestration.AutoDelegate)
	if c.Orchestration.Pairs != nil {
		pairs := make([]SwarmPair, len(c.Orchestration.Pairs))
		for i, p := range c.Orchestration.Pairs {
			pairs[i] = p.clone()
		}
		c.Orchestration.Pairs = pairs
	}
	if c.Orchestration.Tiers != nil {
		tiers := make([]SwarmTier, len(c.Orchestration.Tiers))
		for i, t := range c.Orchestration.Tiers {
			t.WritePaths = slices.Clone(t.WritePaths)
			tiers[i] = t
		}
		c.Orchestration.Tiers = tiers
	}

	c.Memory.InjectWorkingMemory = copyBoolPtr(c.Memory.InjectWorkingMemory)
	c.Memory.InjectMemoryToolsNote = copyBoolPtr(c.Memory.InjectMemoryToolsNote)
	c.Memory.SyncThreads = copyBoolPtr(c.Memory.SyncThreads)
	c.Memory.SyncHelperThreads = copyBoolPtr(c.Memory.SyncHelperThreads)
	c.Memory.SyncAutomationThreads = copyBoolPtr(c.Memory.SyncAutomationThreads)
	c.Memory.BeeRecall = copyBoolPtr(c.Memory.BeeRecall)
	c.Memory.SpaceOverrides = maps.Clone(c.Memory.SpaceOverrides)

	c.Startup.TrayQuotaHidden = slices.Clone(c.Startup.TrayQuotaHidden)
	c.Notifications.ChimeWhenAttentionNeeded = copyBoolPtr(c.Notifications.ChimeWhenAttentionNeeded)
	c.Notifications.DormantSound = copyBoolPtr(c.Notifications.DormantSound)
	c.Notifications.NotifyWhenStalled = copyBoolPtr(c.Notifications.NotifyWhenStalled)

	if c.Appearance.Themes != nil {
		themes := make([]ThemeDef, len(c.Appearance.Themes))
		for i, th := range c.Appearance.Themes {
			th.Defaults = maps.Clone(th.Defaults)
			th.Colors = maps.Clone(th.Colors)
			th.Fonts = maps.Clone(th.Fonts)
			themes[i] = th
		}
		c.Appearance.Themes = themes
	}

	c.Workbench.AutoRescueStuck = copyBoolPtr(c.Workbench.AutoRescueStuck)
	c.Workbench.KanbanAutoReview = copyBoolPtr(c.Workbench.KanbanAutoReview)
	c.Workbench.TasksAutoMergeWorktree = copyBoolPtr(c.Workbench.TasksAutoMergeWorktree)
	c.Workbench.ContextInjectsGuidance = copyBoolPtr(c.Workbench.ContextInjectsGuidance)
	c.Workbench.ContextInjectCustomDocs = slices.Clone(c.Workbench.ContextInjectCustomDocs)
	c.Workbench.KanbanRunInWorktree = copyBoolPtr(c.Workbench.KanbanRunInWorktree)
	c.Workbench.KanbanMCPEnabled = copyBoolPtr(c.Workbench.KanbanMCPEnabled)
	c.Workbench.KanbanEntryOrdinary = copyBoolPtr(c.Workbench.KanbanEntryOrdinary)
	c.Workbench.BrowserConsoleCapture = copyBoolPtr(c.Workbench.BrowserConsoleCapture)
	c.Workbench.OpenInApps = slices.Clone(c.Workbench.OpenInApps)

	c.Shortcuts.ShortcutOverrides = maps.Clone(c.Shortcuts.ShortcutOverrides)
	c.Remote.ExtraHosts = slices.Clone(c.Remote.ExtraHosts)
	c.Remote.PushOn = copyBoolPtr(c.Remote.PushOn)
	c.Remote.TailscaleOn = copyBoolPtr(c.Remote.TailscaleOn)

	c.SourceControl.AutoCleanupMergedWorktrees = copyBoolPtr(c.SourceControl.AutoCleanupMergedWorktrees)
	c.SourceControl.AutoCleanupWorktreesOnDelete = copyBoolPtr(c.SourceControl.AutoCleanupWorktreesOnDelete)
	c.SourceControl.InitSubmodules = copyBoolPtr(c.SourceControl.InitSubmodules)
	c.SourceControl.CloneIgnoredOnWorktree = copyBoolPtr(c.SourceControl.CloneIgnoredOnWorktree)
	c.SourceControl.CloneIgnoredPatterns = copyStringPtr(c.SourceControl.CloneIgnoredPatterns)
	c.SourceControl.AutoCommit = copyBoolPtr(c.SourceControl.AutoCommit)
	c.SourceControl.GenerateCommitMessage = copyBoolPtr(c.SourceControl.GenerateCommitMessage)
	c.SourceControl.ShowChangeBadge = copyBoolPtr(c.SourceControl.ShowChangeBadge)
	c.SourceControl.AutoFetch = copyBoolPtr(c.SourceControl.AutoFetch)

	c.Archive.SidebarAutoDormantDays = copyIntPtr(c.Archive.SidebarAutoDormantDays)
	c.Retention.BeeMessages = copyBoolPtr(c.Retention.BeeMessages)
	c.Retention.ColdArchive = copyBoolPtr(c.Retention.ColdArchive)
	c.Retention.ArchivedBees = copyBoolPtr(c.Retention.ArchivedBees)
	c.Retention.ExternalSessions = copyBoolPtr(c.Retention.ExternalSessions)
	c.Retention.LogDays = copyIntPtr(c.Retention.LogDays)
	c.Automation.PreventSleep = copyBoolPtr(c.Automation.PreventSleep)
	return c
}
