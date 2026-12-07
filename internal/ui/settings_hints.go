package mcodeui

import (
	"strings"

	"mcode/internal/locale"
)

// settingHints 保存各设置项标题悬停时显示的说明文案键（按行 ID 索引）。
var settingHints = map[string]string{
	// 通用
	"row-mode":                     "setCoreHintMode",
	"row-notify":                   "setCoreHintNotify",
	"row-notify-foreground":        "setCoreHintNotifyForeground",
	"row-notify-approval":          "setCoreHintNotifyApproval",
	"row-finish-sound":             "setCoreHintFinishSound",
	"row-chime-attention":          "setCoreHintChimeAttention",
	"row-dormant-sound":            "setCoreHintDormantSound",
	"row-notify-stalled":           "setCoreHintNotifyStalled",
	"row-stalled-minutes":          "setCoreHintStalledMinutes",
	"row-tray":                     "setCoreHintTray",
	"row-tray-quota":               "setCoreHintTrayQuota",
	"row-quit-action":              "setCoreHintQuitAction",
	"row-automation-prevent-sleep": "setCoreHintAutomationPreventSleep",
	"row-general-backup":           "setCoreHintGeneralBackup",
	"row-general-restore":          "setCoreHintGeneralRestore",
	"row-global-shortcut":          "setCoreHintGlobalShortcut",
	"backup-include-history":       "setCoreHintBackupIncludeHistory",

	// 外观
	"row-conversation-density":  "setCoreHintDensity",
	"row-content-width":         "setCoreHintContentWidth",
	"row-content-width-percent": "setCoreHintContentWidthPercent",
	"row-sidebar-compact":       "setCoreHintSidebarCompact",
	"row-sidebar-project-icons": "setCoreHintSidebarProjectIcons",
	"row-motion":                "setCoreHintMotion",
	"row-code-font":             "setCoreHintCodeFont",
	"row-theme-accent-system":   "setCoreHintThemeAccentSystem",

	// 会话
	"row-show-reasoning":            "setCoreHintShowReasoning",
	"row-auto-collapse-reasoning":   "setCoreHintAutoCollapseReasoning",
	"row-concise-replies":           "setCoreHintConciseReplies",
	"row-queue-while-running":       "setCoreHintQueueWhileRunning",
	"row-insert-into-running-turn":  "setCoreHintInsertIntoRunningTurn",
	"row-composer-send-key":         "setCoreHintComposerSendKey",
	"row-composer-attachment-limit": "setCoreHintComposerAttachmentLimit",
	"row-pin-sent-message":          "setCoreHintPinSentMessage",
	"row-auto-continue-after-limit": "setCoreHintAutoContinueAfterLimit",
	"row-auto-dormant-days":         "setCoreHintAutoDormantDays",
	"row-confirm-delete":            "setCoreHintConfirmDelete",
	"row-ask-compact-before-resume": "setCoreHintAskCompactBeforeResume",
	"row-compact-suggest-percent":   "setCoreHintCompactSuggestPercent",
	"row-compact-suggest-max":       "setCoreHintCompactSuggestMax",
	"row-bee-message-retention":     "setCoreHintBeeMessageRetention",
	"row-archived-bee-cleanup":      "setCoreHintArchivedBeeCleanup",

	// 工作台
	"row-global-instructions":            "setCoreHintGlobalInstructions",
	"row-context-guidance":               "setCoreHintContextGuidance",
	"row-context-doc-":                   "setCoreHintContextDoc",
	"row-context-inject-budget":          "setCoreHintContextInjectBudget",
	"row-kanban-default-view":            "setCoreHintKanbanDefaultView",
	"row-tasks-auto-merge-worktree":      "setCoreHintTasksAutoMergeWorktree",
	"row-kanban-auto-review":             "setCoreHintKanbanAutoReview",
	"row-kanban-run-in-worktree":         "setCoreHintKanbanRunInWorktree",
	"row-kanban-auto-start-on-create":    "setCoreHintKanbanAutoStartOnCreate",
	"row-kanban-auto-rescue-stuck":       "setCoreHintKanbanAutoRescueStuck",
	"row-kanban-stuck-nudge-timeout":     "setCoreHintKanbanStuckNudgeTimeout",
	"row-kanban-stuck-interrupt-timeout": "setCoreHintKanbanStuckInterruptTimeout",
	"row-kanban-mcp-tools":               "setCoreHintKanbanMCPTools",
	"row-kanban-entry-ordinary":          "setCoreHintKanbanEntryOrdinary",
	"row-terminal-shell":                 "setCoreHintTerminalShell",
	"row-command-shell":                  "setCoreHintCommandShell",
	"row-terminal-scrollback-lines":      "setCoreHintTerminalScrollbackLines",
	"row-browser-console-capture":        "setCoreHintBrowserConsoleCapture",
	"row-browser-quick-ports":            "setCoreHintBrowserQuickPorts",

	// 版本控制
	"row-sc-generate-commit-msg":    "setCoreHintSCGenerateCommitMsg",
	"row-sc-commit-instructions":    "setCoreHintSCCommitInstructions",
	"row-sc-default-workspace-mode": "setCoreHintSCDefaultWorkspaceMode",
	"row-sc-worktree-location":      "setCoreHintSCWorktreeLocation",
	"row-sc-auto-cleanup-delete":    "setCoreHintSCAutoCleanupDelete",
	"row-sc-auto-cleanup-merged":    "setCoreHintSCAutoCleanupMerged",
	"row-sc-show-change-badge":      "setCoreHintSCShowChangeBadge",
	"row-sc-init-submodules":        "setCoreHintSCInitSubmodules",
	"row-sc-clone-ignored":          "setCoreHintSCCloneIgnored",
	"row-sc-clone-ignored-patterns": "setCoreHintSCCloneIgnoredPatterns",

	// 编排
	"row-project-icon":                "setCoreHintProjectIcon",
	"row-swarm-enabled":               "setCoreHintSwarmEnabled",
	"row-swarm-policy-style":          "setCoreHintSwarmPolicyStyle",
	"row-swarm-workspace-mode":        "setCoreHintSwarmWorkspaceMode",
	"row-swarm-retry-failed":          "setCoreHintSwarmRetryFailed",
	"row-swarm-auto-clear-finished":   "setCoreHintSwarmAutoClearFinished",
	"row-swarm-auto-hides-idle-bees":  "setCoreHintSwarmAutoHidesIdleBees",
	"row-swarm-auto-pops-bees":        "setCoreHintSwarmAutoPopsBees",
	"row-swarm-block-compaction":      "setCoreHintSwarmBlockCompaction",
	"row-swarm-archives-codex-bees":   "setCoreHintSwarmArchivesCodexBees",
	"row-swarm-auto-delegate":         "setCoreHintSwarmAutoDelegate",
	"row-swarm-lead-plans-only":       "setCoreHintSwarmLeadPlansOnly",
	"row-swarm-send-to-bees":          "setCoreHintSwarmSendToBees",
	"row-swarm-auto-forward-question": "setCoreHintSwarmAutoForwardQuestion",
	"row-swarm-default-model":         "setCoreHintSwarmDefaultModel",
	"row-swarm-review-bees":           "setCoreHintSwarmReviewBees",
	"row-swarm-review-model":          "setCoreHintSwarmReviewModel",
	"row-swarm-format-command":        "setCoreHintSwarmFormatCommand",
	"row-swarm-review-check-command":  "setCoreHintSwarmReviewCheckCommand",
	"row-swarm-lead-check-command":    "setCoreHintSwarmLeadCheckCommand",
	"row-swarm-review-max-lines":      "setCoreHintSwarmReviewMaxLines",
	"row-swarm-auto-merge":            "setCoreHintSwarmAutoMerge",
	"row-swarm-auto-push":             "setCoreHintSwarmAutoPush",
	"row-swarm-max-bees":              "setCoreHintSwarmMaxBees",
	"row-swarm-max-rounds":            "setCoreHintSwarmMaxRounds",
	"row-swarm-bee-timeout":           "setCoreHintSwarmBeeTimeout",
	"row-swarm-request-timeout":       "setCoreHintSwarmRequestTimeout",
	"swarm-pair-lead-model":           "setCoreHintSwarmPairLeadModel",
	"swarm-pair-bee-model":            "setCoreHintSwarmPairBeeModel",
	"swarm-tiers-default":             "setCoreHintSwarmTiersDefault",
	"swarm-tier-purpose":              "setCoreHintSwarmTierPurpose",
	"swarm-tier-write-allow":          "setCoreHintSwarmTierWriteAllow",
	"swarm-tier-model":                "setCoreHintSwarmTierModel",
	"swarm-tier-requirements":         "setCoreHintSwarmTierRequirements",

	// 总管
	"row-steward-enabled":       "setCoreHintStewardEnabled",
	"row-steward-cli-fallback":  "setCoreHintStewardCLIFallback",
	"row-steward-model":         "setCoreHintStewardModel",
	"row-steward-task-model":    "setCoreHintStewardTaskModel",
	"row-steward-no-progress":   "setCoreHintStewardNoProgress",
	"row-steward-quiet-enabled": "setCoreHintStewardQuietEnabled",
	"row-steward-home-dir":      "setCoreHintStewardHomeDir",

	// 模型与供应商
	"row-provider-bin":         "setCoreHintProviderBin",
	"row-claude-bin":           "setCoreHintClaudeBin",
	"row-codex-bin":            "setCoreHintCodexBin",
	"row-provider-auth":        "setCoreHintProviderAuth",
	"row-provider-pi-cache":    "setCoreHintProviderPiCache",
	"row-provider-pi-vision":   "setCoreHintProviderPiVision",
	"row-provider-tray-quota":  "setCoreHintProviderTrayQuota",
	"row-agy-channel":          "setCoreHintAgyChannel",
	"sec-agy-routing-strategy": "setCoreHintAgyRoutingStrategy",
	"sec-agy-routing-affinity": "setCoreHintAgyRoutingAffinity",
	"sec-agy-routing-sink":     "setCoreHintAgyRoutingSink",

	// Magpie
	"row-magpie-gateway-enabled": "setCoreHintMagpieGatewayEnabled",
	"row-magpie-persona-weburl":  "setCoreHintMagpiePersonaWebURL",
	"row-magpie-persona-json":    "setCoreHintMagpiePersonaJSON",
	"row-magpie-persona-rules":   "setCoreHintMagpiePersonaRules",
	"row-magpie-gateway-quota":   "setCoreHintMagpieGatewayQuota",

	// 远程控制
	"row-remote-enabled":            "setCoreHintRemoteEnabled",
	"row-remote-push-enabled":       "setCoreHintRemotePushEnabled",
	"row-remote-port":               "setCoreHintRemotePort",
	"row-remote-hosts":              "setCoreHintRemoteHosts",
	"row-remote-tailscale-enabled":  "setCoreHintRemoteTailscaleEnabled",
	"row-remote-tailscale-hostname": "setCoreHintRemoteTailscaleHostname",
	"row-remote-tailscale-reset":    "setCoreHintRemoteTailscaleReset",
	"row-remote-tls-enabled":        "setCoreHintRemoteTLSEnabled",
	"row-remote-tls-port":           "setCoreHintRemoteTLSPort",
	"row-remote-tls-token":          "setCoreHintRemoteTLSToken",
	"row-remote-pairing-target":     "setCoreHintRemotePairingTarget",

	// 扩展（MCP、技能、记忆）
	"row-mcp-fold-tools":                    "setCoreHintMCPFoldTools",
	"row-form-transport":                    "setCoreHintFormTransport",
	"mcp-tool-disable":                      "setCoreHintMCPToolDisable",
	"mcp-tool-approve":                      "setCoreHintMCPToolApprove",
	"row-memory-backend":                    "setCoreHintMemoryBackend",
	"row-nowledge-inject-working-memory":    "setCoreHintNowledgeInjectWorkingMemory",
	"row-nowledge-working-memory-budget":    "setCoreHintNowledgeWorkingMemoryBudget",
	"row-nowledge-inject-memory-tools-note": "setCoreHintNowledgeInjectMemoryToolsNote",
	"row-nowledge-bee-recall":               "setCoreHintNowledgeBeeRecall",
	"row-nowledge-sync-threads":             "setCoreHintNowledgeSyncThreads",
	"row-nowledge-sync-helper-threads":      "setCoreHintNowledgeSyncHelperThreads",
	"row-nowledge-sync-automation-threads":  "setCoreHintNowledgeSyncAutomationThreads",
	"row-nowledge-project-spaces":           "setCoreHintNowledgeProjectSpaces",
	"row-memory-space":                      "setCoreHintMemorySpace",
	"row-project-scripts":                   "setCoreHintProjectScripts",
	"block-project-skills":                  "setCoreHintProjectSkills",
	"block-project-mcp":                     "setCoreHintProjectMCP",
	"row-about-auto-update":                 "setCoreHintAboutAutoUpdate",
	"row-about-datadir":                     "setCoreHintAboutDataDir",
}

// settingHintPrefixes 保存带动态后缀设置行的说明文案（按前缀匹配）。
var settingHintPrefixes = map[string]string{
	"row-mcp-newthread-": "打开后，新会话自动加载这个服务。关闭后，需要时手动打开。",
	"row-magpie-agent-":  "这个智能体怎样连接 Magpie 网关，以及默认模型。",
}

// settingHintSuffixes 保存带动态前缀设置行的说明文案（按后缀匹配）。
var settingHintSuffixes = map[string]string{
	"-row-tools-available": "关闭后，AI 不能调用这个服务的任何工具。",
	"-row-tools-approve":   "打开后，AI 调用这个服务的工具时不再请你批准。",
}

// settingHintKeys 是已迁入 locale 的说明：行 ID → 文案键，优先于 settingHints。
var settingHintKeys = map[string]string{
	"row-language": "settingsLanguageHint",
}

// settingHintPrefixKeys 是已迁入 locale 的前缀说明键，优先于 settingHintPrefixes。
var settingHintPrefixKeys = map[string]string{
	"row-mcp-newthread-": "setCoreHintPrefixMCPNewThread",
	"row-magpie-agent-":  "setCoreHintPrefixMagpieAgent",
}

// settingHintSuffixKeys 是已迁入 locale 的后缀说明键，优先于 settingHintSuffixes。
var settingHintSuffixKeys = map[string]string{
	"-row-tools-available": "setCoreHintSuffixToolsAvailable",
	"-row-tools-approve":   "setCoreHintSuffixToolsApprove",
}

// settingHint 按行 ID 返回悬停说明文案；未配置时返回空串。
func settingHint(key string) string {
	if key == "" {
		return ""
	}
	if k, ok := settingHintKeys[key]; ok {
		return locale.T(k)
	}
	if k, ok := settingHints[key]; ok {
		return locale.T(k)
	}
	for prefix, k := range settingHintPrefixKeys {
		if strings.HasPrefix(key, prefix) {
			return locale.T(k)
		}
	}
	for prefix, h := range settingHintPrefixes {
		if strings.HasPrefix(key, prefix) {
			return h
		}
	}
	for suffix, k := range settingHintSuffixKeys {
		if strings.HasSuffix(key, suffix) {
			return locale.T(k)
		}
	}
	for suffix, h := range settingHintSuffixes {
		if strings.HasSuffix(key, suffix) {
			return h
		}
	}
	return ""
}
