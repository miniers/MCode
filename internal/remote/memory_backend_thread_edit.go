// 本文件包含 MemoryBackend 的会话创建、更新与删除方法。
package remote

import (
	"context"
	"errors"
	"fmt"
	"log"
	"mcode/internal/agentconf"
	"mcode/internal/harness"
	"mcode/internal/locale"
	"mcode/internal/remote/wire"
	"mcode/internal/store"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// CreateThread 创建新线程，支持按 ActionID 幂等。
func (b *MemoryBackend) CreateThread(ctx context.Context, params wire.ThreadCreateParams) (wire.ThreadCreateResult, error) {
	return b.createThread(ctx, params, true, threadInit{})
}

func (b *MemoryBackend) validateExplicitAccountLocked(provider, accountID string) *wire.RPCError {
	if provider != "agy" {
		return &wire.RPCError{
			Code:    wire.InvalidParams,
			Message: fmt.Sprintf("account can only be set for agy provider, got %q", provider),
		}
	}
	if b.agyAccounts == nil {
		return &wire.RPCError{
			Code:    wire.InvalidParams,
			Message: "agy accounts manager is not configured",
		}
	}
	if _, exists := b.agyAccounts.Get(accountID); !exists {
		return &wire.RPCError{
			Code:    wire.InvalidParams,
			Message: fmt.Sprintf("unknown agy account %q", accountID),
		}
	}
	return nil
}

type threadInit struct {
	parentThreadID string
	isHelper       bool
	title          string
}

// createThread 创建新线程；userInitiated 表示用户主动新建（threads.create）。
// 用户主动新建时会用宿主记忆补齐没传的选择；编排子代理、看板任务与自动化会话
// 走的是 StartSession 这条系统路径，不读也不写这份记忆。记忆只由用户主动操作
// （providers.rememberSelection）写入，建会话绝不回写。
func (b *MemoryBackend) createThread(ctx context.Context, params wire.ThreadCreateParams, userInitiated bool, init threadInit) (wire.ThreadCreateResult, error) {
	// 客户端没传（nil）时套用全局「新会话默认停用」名单；读盘必须在持锁前完成。
	// 空数组表示明确要求全部启用，不套默认。
	if params.MCPDisabled == nil {
		b.mu.Lock()
		dataDir := b.dataDir
		b.mu.Unlock()
		params.MCPDisabled = agentconf.NewThreadDisabledServers(agentconf.Options{DataDir: dataDir})
	}

	b.mu.Lock()

	if params.ActionID != "" {
		if tid, ok := b.actionThreads[params.ActionID]; ok {
			b.mu.Unlock()
			b.actions.record(wire.ActionStatusResult{
				ActionID: params.ActionID,
				State:    wire.ActionStateAccepted,
				ThreadID: &tid,
			})
			return wire.ThreadCreateResult{
				ActionID: params.ActionID,
				ThreadID: tid,
			}, nil
		}
	}

	proj, ok := b.projects[params.ProjectID]
	if !ok {
		b.mu.Unlock()
		rpcErr := &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("project %s not found", params.ProjectID),
		}
		if params.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID: params.ActionID,
				State:    wire.ActionStateFailed,
				Error: &wire.ActionError{
					Code:    rpcErr.Code,
					Message: rpcErr.Message,
				},
			})
		}
		return wire.ThreadCreateResult{}, rpcErr
	}

	if init.parentThreadID != "" {
		parent, hasParent := b.threads[init.parentThreadID]
		if !hasParent || parent.deleting {
			b.mu.Unlock()
			if params.ActionID != "" {
				b.actions.record(wire.ActionStatusResult{
					ActionID: params.ActionID,
					State:    wire.ActionStateFailed,
					Error: &wire.ActionError{
						Code:    wire.ErrCodeResourceNotFound,
						Message: fmt.Sprintf("parent thread %s not found", init.parentThreadID),
					},
				})
			}
			return wire.ThreadCreateResult{}, store.ErrNotFound
		}
	}

	threadID := newUUID()
	nowTime := time.Now()
	now := nowTime.UTC().Format(time.RFC3339Nano)

	// 用户主动新建时才用宿主记忆补齐没传的选择；只读记忆，不写记忆。
	if userInitiated {
		b.fillThreadCreateDefaultsLocked(&params)
	}

	provider := "memory"
	if b.defaultProvider != "" {
		provider = b.defaultProvider
	}
	if params.Options != nil && params.Options.Provider != nil {
		reqProvider := *params.Options.Provider
		if _, ok := b.harnesses[reqProvider]; !ok {
			b.mu.Unlock()
			rpcErr := &wire.RPCError{
				Code:    wire.InvalidParams,
				Message: fmt.Sprintf("unknown provider %q", reqProvider),
			}
			if params.ActionID != "" {
				b.actions.record(wire.ActionStatusResult{
					ActionID: params.ActionID,
					State:    wire.ActionStateFailed,
					Error: &wire.ActionError{
						Code:    rpcErr.Code,
						Message: rpcErr.Message,
					},
				})
			}
			return wire.ThreadCreateResult{}, rpcErr
		}
		provider = reqProvider
	}

	var reqRuntimeMode string
	if params.RuntimeMode != nil && *params.RuntimeMode != "" {
		reqRuntimeMode = *params.RuntimeMode
	} else if params.Options != nil && params.Options.RuntimeMode != nil && *params.Options.RuntimeMode != "" {
		reqRuntimeMode = *params.Options.RuntimeMode
	}

	runtimeMode := b.defaultRuntimeModeLocked()
	if reqRuntimeMode != "" {
		if !isValidRuntimeMode(reqRuntimeMode) {
			b.mu.Unlock()
			rpcErr := &wire.RPCError{
				Code:    wire.InvalidParams,
				Message: fmt.Sprintf("invalid runtimeMode %q", reqRuntimeMode),
			}
			if params.ActionID != "" {
				b.actions.record(wire.ActionStatusResult{
					ActionID: params.ActionID,
					State:    wire.ActionStateFailed,
					Error: &wire.ActionError{
						Code:    rpcErr.Code,
						Message: rpcErr.Message,
					},
				})
			}
			return wire.ThreadCreateResult{}, rpcErr
		}
		runtimeMode = harness.NormalizeMode(reqRuntimeMode)
	}

	var reqModel *string
	if params.Model != nil {
		reqModel = params.Model
	} else if params.Options != nil && params.Options.Model != nil {
		reqModel = params.Options.Model
	}

	modelVal := DefaultModel(provider)
	if reqModel != nil {
		if !b.validModel(provider, *reqModel) {
			b.mu.Unlock()
			rpcErr := &wire.RPCError{
				Code:    wire.InvalidParams,
				Message: fmt.Sprintf("invalid model %q for provider %q", *reqModel, provider),
			}
			if params.ActionID != "" {
				b.actions.record(wire.ActionStatusResult{
					ActionID: params.ActionID,
					State:    wire.ActionStateFailed,
					Error: &wire.ActionError{
						Code:    rpcErr.Code,
						Message: rpcErr.Message,
					},
				})
			}
			return wire.ThreadCreateResult{}, rpcErr
		}
		modelVal = *reqModel
	}

	var accountVal string
	if params.Options != nil && params.Options.Account != nil {
		reqAccount := *params.Options.Account
		if reqAccount != "" {
			if rpcErr := b.validateExplicitAccountLocked(provider, reqAccount); rpcErr != nil {
				b.mu.Unlock()
				if params.ActionID != "" {
					b.actions.record(wire.ActionStatusResult{
						ActionID: params.ActionID,
						State:    wire.ActionStateFailed,
						Error: &wire.ActionError{
							Code:    rpcErr.Code,
							Message: rpcErr.Message,
						},
					})
				}
				return wire.ThreadCreateResult{}, rpcErr
			}
			accountVal = reqAccount
		}
	}

	swarmEnabled := false
	if b.swarmEnabledFor != nil {
		swarmEnabled = b.swarmEnabledFor(threadID)
	}
	// 编排开关为 true（显式传入或从记忆补齐）时在创建时就开启编排，
	// 与 threads.swarm.set 走同一后端实现，否则首轮会按普通会话执行、不派子代理。
	swarmEnabler := b.swarmEnablerFunc
	wantSwarm := userInitiated && params.Options != nil && params.Options.SwarmEnabled != nil && *params.Options.SwarmEnabled

	var (
		hasExisting bool
		minSort     int64
	)
	for _, t := range b.threads {
		if t.summary.ProjectID == params.ProjectID {
			if !hasExisting || t.sortOrder < minSort {
				minSort = t.sortOrder
				hasExisting = true
			}
		}
	}
	var sortOrder int64
	if hasExisting {
		sortOrder = minSort - 1
	} else {
		sortOrder = 0
	}

	isProvisional := params.Provisional != nil && *params.Provisional
	title := init.title
	if title == "" {
		title = defaultThreadTitle
	}
	summary := wire.ThreadSummary{
		ID:                threadID,
		ProjectID:         params.ProjectID,
		Title:             title,
		ParentThreadID:    optionalString(init.parentThreadID),
		IsHelper:          init.isHelper,
		Provider:          provider,
		Model:             &modelVal,
		Account:           accountVal,
		IsRunning:         false,
		IsArchived:        false,
		IsPinned:          false,
		IsDormant:         false,
		HasUnread:         false,
		Attention:         "normal",
		Section:           "recent",
		OrderKey:          formatOrderKey(sortOrder),
		UpdatedAt:         now,
		RuntimeMode:       runtimeMode,
		InteractionMode:   "build",
		FastMode:          false,
		MCPDisabled:       params.MCPDisabled,
		WorktreeRequested: false,
		SwarmEnabled:      swarmEnabled,
		IsProvisional:     isProvisional,
	}
	if params.Options != nil {
		summary.SwarmBeesProvider = optionalString(derefString(params.Options.SwarmBeesProvider))
		summary.SwarmBeesModel = optionalString(derefString(params.Options.SwarmBeesModel))
		if params.Options.SwarmBeesEffort != nil {
			summary.SwarmBeesEffort = optionalString(*params.Options.SwarmBeesEffort)
		}
		if params.Options.Effort != nil {
			summary.Effort = optionalString(*params.Options.Effort)
		}
		if params.Options.SwarmPairID != nil {
			summary.SwarmPairID = optionalString(*params.Options.SwarmPairID)
		}
		if params.Options.FastMode != nil {
			summary.FastMode = *params.Options.FastMode
		}
	}

	b.threads[threadID] = &memoryThread{
		summary:        summary,
		createdAt:      nowTime,
		sortOrder:      sortOrder,
		queueRevision:  1,
		messages:       []wire.ThreadMessage{},
		messagesLoaded: true,
		persisted:      make(map[string]bool),
		pending:        make(map[string]*pendingRequest),
		alwaysAllow:    make(map[string]bool),
		parentThreadID: init.parentThreadID,
		isHelper:       init.isHelper,
		dormantAt:      nil,
	}
	if params.ActionID != "" {
		b.actionThreads[params.ActionID] = threadID
	}
	proj.ThreadCount++
	b.projects[params.ProjectID] = proj

	s := b.store
	b.mu.Unlock()

	if s != nil {
		storeThread := threadToStore(summary, "", sortOrder)
		storeThread.IsProvisional = isProvisional
		if err := s.CreateThread(ctx, storeThread); err != nil {
			b.mu.Lock()
			delete(b.threads, threadID)
			if params.ActionID != "" {
				delete(b.actionThreads, params.ActionID)
			}
			if p, ok := b.projects[params.ProjectID]; ok {
				p.ThreadCount--
				b.projects[params.ProjectID] = p
			}
			b.mu.Unlock()

			rpcErr := &wire.RPCError{
				Code:    wire.InternalError,
				Message: fmt.Sprintf("failed to persist thread: %v", err),
			}
			if params.ActionID != "" {
				b.actions.record(wire.ActionStatusResult{
					ActionID: params.ActionID,
					State:    wire.ActionStateFailed,
					Error: &wire.ActionError{
						Code:    rpcErr.Code,
						Message: rpcErr.Message,
					},
				})
			}
			return wire.ThreadCreateResult{}, rpcErr
		}
	}

	b.hub.Publish(threadID, nil, nil, summary)

	if wantSwarm && swarmEnabler != nil {
		swarmEnabler(threadID, true)
	}

	b.mu.Lock()
	hook := b.threadsChangedHook
	b.mu.Unlock()
	if hook != nil {
		hook(wire.ThreadsChanged{
			Threads: []wire.ThreadSummary{summary},
		})
	}

	if params.ActionID != "" {
		b.actions.record(wire.ActionStatusResult{
			ActionID: params.ActionID,
			State:    wire.ActionStateAccepted,
			ThreadID: &threadID,
		})
	}

	return wire.ThreadCreateResult{
		ActionID: params.ActionID,
		ThreadID: threadID,
	}, nil
}

// UpdateThread 更新指定会话的属性（支持 runtimeMode、title、provider、model），并通过 StreamHub 推送更新。
func (b *MemoryBackend) UpdateThread(ctx context.Context, params wire.ThreadUpdateParams) (wire.ThreadUpdateResult, error) {
	if params.RuntimeMode != nil && !isValidRuntimeMode(*params.RuntimeMode) {
		return wire.ThreadUpdateResult{}, &wire.RPCError{
			Code:    wire.InvalidParams,
			Message: fmt.Sprintf("invalid runtimeMode %q", *params.RuntimeMode),
		}
	}
	if params.Title != nil && len(*params.Title) == 0 {
		return wire.ThreadUpdateResult{}, &wire.RPCError{
			Code:    wire.InvalidParams,
			Message: "title cannot be empty",
		}
	}

	b.mu.Lock()
	td, ok := b.threads[params.ThreadID]
	if !ok {
		b.mu.Unlock()
		return wire.ThreadUpdateResult{}, &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("thread %s not found", params.ThreadID),
		}
	}

	titleChanged := false
	runtimeModeChanged := false
	providerChanged := false
	modelChanged := false
	pinnedChanged := false
	archivedChanged := false
	dormantChanged := false
	unreadChanged := false

	targetProvider := td.summary.Provider
	if params.Provider != nil && *params.Provider != "" && *params.Provider != td.summary.Provider {
		newProvider := *params.Provider
		if td.summary.IsRunning || td.takingBack {
			b.mu.Unlock()
			return wire.ThreadUpdateResult{}, &wire.RPCError{
				Code:    wire.InvalidParams,
				Message: locale.T("rpcThreadEditProviderBusy"),
			}
		}
		if _, exists := b.harnesses[newProvider]; !exists {
			b.mu.Unlock()
			return wire.ThreadUpdateResult{}, &wire.RPCError{
				Code:    wire.InvalidParams,
				Message: fmt.Sprintf("unknown or unregistered provider %q", newProvider),
			}
		}
		targetProvider = newProvider
		providerChanged = true
	}

	var targetModel string
	if params.Model != nil {
		reqModel := *params.Model
		if !b.validModel(targetProvider, reqModel) {
			b.mu.Unlock()
			return wire.ThreadUpdateResult{}, &wire.RPCError{
				Code:    wire.InvalidParams,
				Message: fmt.Sprintf("invalid model %q for provider %q", reqModel, targetProvider),
			}
		}
		targetModel = reqModel
		var currentModel string
		if td.summary.Model != nil {
			currentModel = *td.summary.Model
		}
		if td.summary.Model == nil || targetModel != currentModel || providerChanged {
			modelChanged = true
		}
	} else if providerChanged {
		targetModel = DefaultModel(targetProvider)
		modelChanged = true
	}

	if params.Effort != nil {
		model := targetModel
		if !modelChanged {
			model = derefString(td.summary.Model)
		}
		if !effortAllowed(*params.Effort, targetProvider, model) {
			b.mu.Unlock()
			return wire.ThreadUpdateResult{}, &wire.RPCError{Code: wire.InvalidParams, Message: fmt.Sprintf("invalid effort %q", *params.Effort)}
		}
	}

	accountChanged := false
	targetAccount := td.summary.Account
	if params.Account != nil {
		if td.summary.IsRunning || td.takingBack {
			b.mu.Unlock()
			return wire.ThreadUpdateResult{}, &wire.RPCError{
				Code:    wire.InvalidParams,
				Message: locale.T("rpcThreadEditAccountBusy"),
			}
		}
		reqAccount := *params.Account
		if reqAccount != "" {
			if rpcErr := b.validateExplicitAccountLocked(targetProvider, reqAccount); rpcErr != nil {
				b.mu.Unlock()
				return wire.ThreadUpdateResult{}, rpcErr
			}
		}
		if reqAccount != td.summary.Account {
			targetAccount = reqAccount
			accountChanged = true
		}
	} else if providerChanged && targetProvider != "agy" && td.summary.Account != "" {
		// 离开 agy 供应商时清空原指定的 agy 账号，避免非 agy 会话残留脏账号。
		targetAccount = ""
		accountChanged = true
	}

	beesAccountChanged := false
	if params.SwarmBeesAccount != nil {
		prevBeesAccount := derefString(td.summary.SwarmBeesAccount)
		if err := b.setThreadBeesAccountLocked(ctx, td, params.ThreadID, *params.SwarmBeesAccount); err != nil {
			b.mu.Unlock()
			return wire.ThreadUpdateResult{}, err
		}
		beesAccountChanged = *params.SwarmBeesAccount != prevBeesAccount
	}

	effortChanged := params.Effort != nil && *params.Effort != derefString(td.summary.Effort)
	if effortChanged && b.store != nil {
		if err := b.store.UpdateThreadComposerPrefs(ctx, params.ThreadID, td.summary.InteractionMode, *params.Effort, derefString(td.summary.SwarmBeesProvider), derefString(td.summary.SwarmBeesModel), derefString(td.summary.SwarmBeesEffort), td.summary.Persona); err != nil {
			b.mu.Unlock()
			return wire.ThreadUpdateResult{}, err
		}
	}

	var (
		cascadedArchived  []wire.ThreadSummary
		cascadedDormant   []wire.ThreadSummary
		cascadedDormantAt *time.Time
	)

	prevRuntimeMode := td.summary.RuntimeMode
	if params.Title != nil && *params.Title != "" && *params.Title != td.summary.Title {
		td.summary.Title = *params.Title
		titleChanged = true
	}
	if params.RuntimeMode != nil && *params.RuntimeMode != "" && harness.NormalizeMode(*params.RuntimeMode) != td.summary.RuntimeMode {
		td.summary.RuntimeMode = harness.NormalizeMode(*params.RuntimeMode)
		runtimeModeChanged = true
	}
	if params.Pinned != nil && *params.Pinned != td.summary.IsPinned {
		td.summary.IsPinned = *params.Pinned
		pinnedChanged = true
	}
	if params.Archived != nil {
		if *params.Archived {
			// 对该线程整个家族（递归子线程及 helper 会话）全部归档，同时取消置顶、清除休眠；
			// 先撤掉家族内的待处理卡片，正在运行的成员再中断。
			familyIDs := b.familyThreadIDsLocked(params.ThreadID)
			type runningTarget struct {
				id     string
				turnID string
			}
			var toInterrupt []runningTarget
			var withdrew []*withdrawBatch
			for _, fid := range familyIDs {
				ftd, ok := b.threads[fid]
				if !ok {
					continue
				}
				if batch := b.takeWithdrawBatchLocked(ftd, withdrawArchive); batch != nil {
					withdrew = append(withdrew, batch)
				}
				if ftd.summary.IsRunning {
					toInterrupt = append(toInterrupt, runningTarget{id: fid, turnID: ftd.runTurnID})
				}
			}
			if len(withdrew) > 0 || len(toInterrupt) > 0 {
				b.mu.Unlock()
				// 先把卡片已撤销的消息发出去，再中断运行中的成员，避免被中断入口写成"已中断"。
				for _, batch := range withdrew {
					b.finishWithdraw(batch, withdrawArchive)
				}
				for _, target := range toInterrupt {
					_, _ = b.Interrupt(ctx, wire.InterruptParams{
						ThreadID: target.id,
						TurnID:   target.turnID,
					})
				}
				b.mu.Lock()
				td, ok = b.threads[params.ThreadID]
				if !ok {
					b.mu.Unlock()
					return wire.ThreadUpdateResult{}, &wire.RPCError{
						Code:    wire.ErrCodeResourceNotFound,
						Message: fmt.Sprintf("thread %s not found", params.ThreadID),
					}
				}
				familyIDs = b.familyThreadIDsLocked(params.ThreadID)
			}

			nowTime := b.nowLocked()
			nowStr := nowTime.Format(time.RFC3339Nano)
			for _, fid := range familyIDs {
				if ftd, ok := b.threads[fid]; ok {
					ftd.summary.IsArchived = true
					ftd.summary.IsPinned = false
					ftd.summary.IsDormant = false
					ftd.dormantAt = nil
					ftd.summary.UpdatedAt = nowStr
					if fid != params.ThreadID {
						cascadedArchived = append(cascadedArchived, ftd.summary)
					}
				}
			}
			archivedChanged = true
			pinnedChanged = true
			dormantChanged = true
		} else {
			if td.summary.IsArchived {
				// C-ST-07：取消归档时按需回载消息，让会话恢复为可完整访问的状态。
				if err := b.ensureMessagesLocked(td, params.ThreadID); err != nil {
					b.mu.Unlock()
					return wire.ThreadUpdateResult{}, err
				}
				b.touchThreadLocked(td)
				td.summary.IsArchived = false
				archivedChanged = true
			}
		}
	}
	if params.Dormant != nil {
		if *params.Dormant {
			// 休眠不撤卡：会话只是暂时收起，待处理卡片在唤醒后仍需要可答。
			nowTime := b.nowLocked()
			nowStr := nowTime.Format(time.RFC3339Nano)
			td.summary.IsDormant = true
			td.dormantAt = &nowTime
			td.summary.IsPinned = false
			td.summary.HasUnread = false
			td.summary.UpdatedAt = nowStr
			dormantChanged = true
			pinnedChanged = true
			cascadedDormantAt = &nowTime

			// 级联到 helper 子线程
			familyIDs := b.familyThreadIDsLocked(params.ThreadID)
			for _, fid := range familyIDs {
				if fid == params.ThreadID {
					continue
				}
				if ftd, ok := b.threads[fid]; ok && ftd.isHelper {
					ftd.summary.IsDormant = true
					ftd.dormantAt = &nowTime
					ftd.summary.IsPinned = false
					ftd.summary.HasUnread = false
					ftd.summary.UpdatedAt = nowStr
					cascadedDormant = append(cascadedDormant, ftd.summary)
				}
			}
		} else {
			nowStr := b.nowLocked().Format(time.RFC3339Nano)
			td.summary.IsDormant = false
			td.dormantAt = nil
			dormantChanged = true

			// 取消休眠同步级联到 helper 子线程，避免父子会话休眠状态不一致
			familyIDs := b.familyThreadIDsLocked(params.ThreadID)
			for _, fid := range familyIDs {
				if fid == params.ThreadID {
					continue
				}
				if ftd, ok := b.threads[fid]; ok && ftd.isHelper {
					ftd.summary.IsDormant = false
					ftd.dormantAt = nil
					ftd.summary.UpdatedAt = nowStr
					cascadedDormant = append(cascadedDormant, ftd.summary)
				}
			}
		}
	}
	if params.Read != nil {
		targetUnread := !*params.Read
		if td.summary.HasUnread != targetUnread {
			td.summary.HasUnread = targetUnread
			unreadChanged = true
		}
	}
	if providerChanged {
		td.summary.Provider = targetProvider
		td.sessionID = ""
		td.sessionEpoch++
		// 会话被替换，转发上下文需要在新会话里重新送达。
		td.continuationSent = false
		td.needsHandoff = true
	}
	if modelChanged {
		m := targetModel
		td.summary.Model = &m
	}
	if effortChanged {
		td.summary.Effort = optionalString(*params.Effort)
	}
	if accountChanged {
		td.summary.Account = targetAccount
	}

	var (
		autoAllowed  []*preparedRequestResponse
		staleCleared *stalePendingUpdate
	)
	if runtimeModeChanged &&
		prevRuntimeMode != string(harness.ModeFullAccess) &&
		td.summary.RuntimeMode == string(harness.ModeFullAccess) &&
		b.harnessMode != harness.ModeReadOnly && b.harnessMode != "readonly" &&
		turnInteractionModeLocked(td) != "plan" &&
		len(td.pending) > 0 {
		optAllow := "allow"
		for requestID, pr := range td.pending {
			if pr.handled && pr.req.DeliveryError == nil {
				continue
			}
			if !fullAccessAutoAllow(harness.RequestKind(pr.req.Kind), harness.ApprovalRequest{Sensitive: derefString(pr.req.Reason)}) {
				continue
			}
			prep, stale, rpcErr := b.prepareRespondRequestLocked(td, wire.RequestsRespondParams{
				ThreadID:  params.ThreadID,
				RunID:     pr.req.RunID,
				RequestID: requestID,
				OptionID:  &optAllow,
			}, nil, false)
			if stale != nil {
				staleCleared = stale
			}
			if rpcErr == nil && prep != nil {
				autoAllowed = append(autoAllowed, prep)
			}
		}
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if titleChanged || runtimeModeChanged || providerChanged || modelChanged || effortChanged || accountChanged || beesAccountChanged || pinnedChanged || archivedChanged || dormantChanged || unreadChanged {
		td.summary.UpdatedAt = now
	}

	currentSummary := b.summaryForPublishLocked(td)
	currentDormantAt := td.dormantAt
	hook := b.threadsChangedHook
	b.mu.Unlock()

	if titleChanged {
		b.persistThreadTitle(params.ThreadID, currentSummary.Title)
	}
	if runtimeModeChanged {
		b.persistThreadRuntimeMode(params.ThreadID, currentSummary.RuntimeMode)
	}
	if providerChanged {
		b.persistThreadProvider(params.ThreadID, currentSummary.Provider)
		b.persistThreadSessionReset(params.ThreadID)
	}
	if modelChanged {
		var m string
		if currentSummary.Model != nil {
			m = *currentSummary.Model
		}
		b.persistThreadModel(params.ThreadID, m)
	}
	if accountChanged {
		b.persistThreadAccount(params.ThreadID, currentSummary.Account)
	}
	if pinnedChanged {
		b.persistThreadPinned(params.ThreadID, currentSummary.IsPinned)
	}
	if archivedChanged {
		b.persistThreadArchived(params.ThreadID, currentSummary.IsArchived)
	}
	if unreadChanged {
		b.persistThreadUnread(params.ThreadID, currentSummary.HasUnread)
	}
	if dormantChanged {
		b.persistThreadLifecycle(params.ThreadID, currentSummary.IsDormant, currentDormantAt, currentSummary.IsProvisional, currentSummary.HasUnread)
	}

	if staleCleared != nil {
		b.hub.Notify(params.ThreadID, "requests.changed", wire.RequestsChangedParams{
			ThreadID: params.ThreadID,
			Requests: staleCleared.pending,
		})
	}
	for _, prep := range autoAllowed {
		if _, err := b.finishRespondRequest(ctx, prep); err != nil {
			log.Printf("auto-allow pending request %s on fullAccess switch failed: %v", prep.requestID, err)
		} else if !prep.confirmsDelivery && prep.done != nil {
			// 非送达确认模式下 Interact 自己清理 td.pending，等 done 关闭确保返回前卡片已撤下。
			select {
			case <-prep.done:
			case <-ctx.Done():
			}
		}
	}
	if len(autoAllowed) > 0 {
		b.mu.Lock()
		if td, ok := b.threads[params.ThreadID]; ok {
			currentSummary = b.summaryForPublishLocked(td)
		}
		b.mu.Unlock()
	}

	for _, sum := range cascadedArchived {
		b.persistThreadArchived(sum.ID, true)
		b.persistThreadPinned(sum.ID, false)
		b.persistThreadLifecycle(sum.ID, false, nil, sum.IsProvisional, sum.HasUnread)
		b.hub.Publish(sum.ID, nil, nil, sum)
	}
	for _, sum := range cascadedDormant {
		b.persistThreadPinned(sum.ID, sum.IsPinned)
		b.persistThreadLifecycle(sum.ID, sum.IsDormant, cascadedDormantAt, sum.IsProvisional, sum.HasUnread)
		b.hub.Publish(sum.ID, nil, nil, sum)
	}

	b.hub.Publish(params.ThreadID, nil, nil, currentSummary)

	if hook != nil {
		allChanged := []wire.ThreadSummary{currentSummary}
		allChanged = append(allChanged, cascadedArchived...)
		allChanged = append(allChanged, cascadedDormant...)
		hook(wire.ThreadsChanged{Threads: allChanged})
	}

	return wire.ThreadUpdateResult{
		Thread: currentSummary,
	}, nil
}

// SetThreadComposerPrefs 更新会话级 composer 偏好并写穿到 store。仅供桌面端直接调用，不注册为 RPC。
func (b *MemoryBackend) SetThreadComposerPrefs(ctx context.Context, threadID string, p ThreadComposerPrefs) (wire.ThreadSummary, error) {
	if p.InteractionMode == "" {
		p.InteractionMode = "build"
	}
	if p.InteractionMode != "build" && p.InteractionMode != "plan" {
		return wire.ThreadSummary{}, &wire.RPCError{
			Code:    wire.InvalidParams,
			Message: fmt.Sprintf("invalid interactionMode %q", p.InteractionMode),
		}
	}
	if !isValidPersona(p.Persona) {
		return wire.ThreadSummary{}, &wire.RPCError{
			Code:    wire.InvalidParams,
			Message: fmt.Sprintf("invalid persona %q", p.Persona),
		}
	}

	b.mu.Lock()
	td, ok := b.threads[threadID]
	if !ok {
		b.mu.Unlock()
		return wire.ThreadSummary{}, &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("thread %s not found", threadID),
		}
	}
	if !effortAllowed(p.Effort, td.summary.Provider, derefString(td.summary.Model)) {
		b.mu.Unlock()
		return wire.ThreadSummary{}, &wire.RPCError{
			Code:    wire.InvalidParams,
			Message: fmt.Sprintf("invalid effort %q", p.Effort),
		}
	}
	beeProvider, beeModel := p.BeesProvider, p.BeesModel
	if beeProvider == "" {
		beeProvider, beeModel = td.summary.Provider, derefString(td.summary.Model)
	} else if beeModel == "" {
		beeModel = DefaultModel(beeProvider)
	}
	if !effortAllowed(p.BeesEffort, beeProvider, beeModel) {
		b.mu.Unlock()
		return wire.ThreadSummary{}, &wire.RPCError{
			Code:    wire.InvalidParams,
			Message: fmt.Sprintf("invalid bees effort %q", p.BeesEffort),
		}
	}
	// 先落盘再更新内存，保存失败不得向界面报告成功；锁内写入保证并发更新顺序一致。
	if b.store != nil {
		if err := b.store.UpdateThreadComposerPrefs(ctx, threadID, p.InteractionMode, p.Effort, p.BeesProvider, p.BeesModel, p.BeesEffort, p.Persona); err != nil {
			b.mu.Unlock()
			return wire.ThreadSummary{}, err
		}
	}
	td.summary.InteractionMode = p.InteractionMode
	td.summary.Effort = optionalString(p.Effort)
	td.summary.Persona = p.Persona
	td.summary.SwarmBeesProvider = optionalString(p.BeesProvider)
	td.summary.SwarmBeesModel = optionalString(p.BeesModel)
	td.summary.SwarmBeesEffort = optionalString(p.BeesEffort)
	currentSummary := b.summaryForPublishLocked(td)
	b.mu.Unlock()

	b.hub.Publish(threadID, nil, nil, currentSummary)

	return currentSummary, nil
}

// setThreadBeesAccountLocked 在持有 b.mu 时校验并更新会话的 SwarmBeesAccount；先写穿 store 再改内存。
func (b *MemoryBackend) setThreadBeesAccountLocked(ctx context.Context, td *memoryThread, threadID, accountID string) error {
	if accountID != "" {
		if rpcErr := b.validateExplicitAccountLocked("agy", accountID); rpcErr != nil {
			return rpcErr
		}
	}
	// 先落盘再更新内存，保存失败不得向界面报告成功；锁内写入保证并发更新顺序一致。
	if b.store != nil {
		if err := b.store.UpdateThreadBeesAccount(ctx, threadID, accountID); err != nil {
			return err
		}
	}
	td.summary.SwarmBeesAccount = optionalString(accountID)
	return nil
}

// SetThreadBeesAccount 更新会话为子代理显式指定的 agy 账号 ID 并写穿到 store；空串表示沿用自动路由。
// 主会话在运行中也允许设置，仅影响此后新建的 agy 子代理。桌面端直接调用，远程端也可通过 threads.update 更新。
func (b *MemoryBackend) SetThreadBeesAccount(ctx context.Context, threadID, accountID string) (wire.ThreadSummary, error) {
	b.mu.Lock()
	td, ok := b.threads[threadID]
	if !ok {
		b.mu.Unlock()
		return wire.ThreadSummary{}, &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("thread %s not found", threadID),
		}
	}
	if err := b.setThreadBeesAccountLocked(ctx, td, threadID, accountID); err != nil {
		b.mu.Unlock()
		return wire.ThreadSummary{}, err
	}
	currentSummary := b.summaryForPublishLocked(td)
	b.mu.Unlock()

	b.hub.Publish(threadID, nil, nil, currentSummary)

	return currentSummary, nil
}

// SetThreadMCPDisabled 更新会话级外部 MCP 禁用名单（agent:scope:name 键）并广播会话摘要。
// 空名单表示恢复为「沿用全局设置」。名单写穿到 store，重启后由 AttachStore 还原。
func (b *MemoryBackend) SetThreadMCPDisabled(ctx context.Context, threadID string, keys []string) (wire.ThreadSummary, error) {
	cleaned := make([]string, 0, len(keys))
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		key = strings.TrimSpace(key)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		cleaned = append(cleaned, key)
	}

	b.mu.Lock()
	td, ok := b.threads[threadID]
	if !ok {
		b.mu.Unlock()
		return wire.ThreadSummary{}, &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("thread %s not found", threadID),
		}
	}
	// 先落盘再更新内存，保存失败不得向界面报告成功；锁内写入保证并发更新顺序一致。
	if b.store != nil {
		if err := b.store.SetThreadMCPDisabled(ctx, threadID, cleaned); err != nil {
			b.mu.Unlock()
			return wire.ThreadSummary{}, err
		}
	}
	td.summary.MCPDisabled = cleaned
	currentSummary := b.summaryForPublishLocked(td)
	b.mu.Unlock()

	b.hub.Publish(threadID, nil, nil, currentSummary)

	return currentSummary, nil
}

// ThreadMCPDisabled 返回会话级外部 MCP 禁用名单的副本；会话不存在时返回 nil。
// 注入外部 MCP 时用它判断哪些服务被本会话关掉。
func (b *MemoryBackend) ThreadMCPDisabled(threadID string) []string {
	if threadID == "" {
		return nil
	}
	b.mu.Lock()
	td, ok := b.threads[threadID]
	if !ok {
		b.mu.Unlock()
		return nil
	}
	keys := append([]string(nil), td.summary.MCPDisabled...)
	b.mu.Unlock()
	return keys
}

// SetThreadFastMode 更新会话的快速模式与速率档位并写穿到 store。仅供桌面端直接调用，不注册为 RPC。
func (b *MemoryBackend) SetThreadFastMode(ctx context.Context, threadID string, fastMode bool, speedTier string) (wire.ThreadSummary, error) {
	// 关闭快速模式时速率档位无意义，强制置空避免残留陈旧档位。
	if !fastMode {
		speedTier = ""
	}

	b.mu.Lock()
	td, ok := b.threads[threadID]
	if !ok {
		b.mu.Unlock()
		return wire.ThreadSummary{}, &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("thread %s not found", threadID),
		}
	}
	// 先落盘再更新内存，保存失败不得向界面报告成功；锁内写入保证并发更新顺序一致。
	if b.store != nil {
		if err := b.store.UpdateThreadFastMode(ctx, threadID, fastMode, speedTier); err != nil {
			b.mu.Unlock()
			return wire.ThreadSummary{}, err
		}
	}
	td.summary.FastMode = fastMode
	td.summary.SpeedTier = optionalString(speedTier)
	currentSummary := b.summaryForPublishLocked(td)
	b.mu.Unlock()

	b.hub.Publish(threadID, nil, nil, currentSummary)

	return currentSummary, nil
}

// SetThreadsChangedHook 设置会话列表变动的基础钩子函数（不影响已注册的监听器）。
func (b *MemoryBackend) SetThreadsChangedHook(fn func(wire.ThreadsChanged)) {
	b.mu.Lock()
	b.threadsChangedBase = fn
	b.rebuildThreadsChangedHookLocked()
	b.mu.Unlock()
}

// AddThreadsChangedListener 追加一个会话列表变动监听（不覆盖已有钩子与其他监听），返回幂等注销函数。
func (b *MemoryBackend) AddThreadsChangedListener(fn func(wire.ThreadsChanged)) (remove func()) {
	if fn == nil {
		return func() {}
	}
	b.mu.Lock()
	if b.threadsChangedListeners == nil {
		b.threadsChangedListeners = make(map[int]func(wire.ThreadsChanged))
	}
	id := b.nextThreadsListenerID
	b.nextThreadsListenerID++
	b.threadsChangedListeners[id] = fn
	b.rebuildThreadsChangedHookLocked()
	b.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.threadsChangedListeners, id)
			b.rebuildThreadsChangedHookLocked()
			b.mu.Unlock()
		})
	}
}

// rebuildThreadsChangedHookLocked 用基础钩子与按 id 升序排列的全部监听重新组合 threadsChangedHook。
// 调用方必须持有 b.mu。
func (b *MemoryBackend) rebuildThreadsChangedHookLocked() {
	if b.threadsChangedBase == nil && len(b.threadsChangedListeners) == 0 {
		b.threadsChangedHook = nil
		return
	}
	base := b.threadsChangedBase
	var listeners []func(wire.ThreadsChanged)
	if len(b.threadsChangedListeners) > 0 {
		ids := make([]int, 0, len(b.threadsChangedListeners))
		for id := range b.threadsChangedListeners {
			ids = append(ids, id)
		}
		sort.Ints(ids)
		listeners = make([]func(wire.ThreadsChanged), 0, len(ids))
		for _, id := range ids {
			listeners = append(listeners, b.threadsChangedListeners[id])
		}
	}
	b.threadsChangedHook = func(tc wire.ThreadsChanged) {
		if base != nil {
			base(tc)
		}
		for _, fn := range listeners {
			fn(tc)
		}
	}
}

// SetThreadDeletedHook 设置会话被删除前的钩子函数。
func (b *MemoryBackend) SetThreadDeletedHook(fn func(ctx context.Context, threadID string)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.threadDeletedHook = fn
}

// isSafeRelID 检查 ID 是否可安全作为单级路径名（非空、非 "."/".."、不含路径分隔符或 ".."）。
func isSafeRelID(id string) bool {
	if id == "" || id == "." || id == ".." {
		return false
	}
	if strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return false
	}
	return true
}

// removeThreadFiles 清理单个会话的 tool-outputs、media 目录及未共享的 mcode/sessions/<sessionID>.jsonl（含 .jsonl.zst）。
// 失败仅记录日志，不中断删除流程。
func removeThreadFiles(dataDir, threadID, sessionID string) {
	if dataDir == "" {
		return
	}
	if isSafeRelID(threadID) {
		if err := os.RemoveAll(filepath.Join(dataDir, "tool-outputs", threadID)); err != nil {
			log.Printf("delete tool outputs for thread %s failed: %v", threadID, err)
		}
		if err := os.RemoveAll(filepath.Join(dataDir, "media", threadID)); err != nil {
			log.Printf("delete media for thread %s failed: %v", threadID, err)
		}
	}
	if isSafeRelID(sessionID) {
		for _, ext := range []string{".jsonl", ".jsonl.zst"} {
			sessionPath := filepath.Join(dataDir, "mcode", "sessions", sessionID+ext)
			if err := os.Remove(sessionPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Printf("delete session file %s for thread %s failed: %v", sessionID+ext, threadID, err)
			}
		}
	}
}

func (b *MemoryBackend) isSessionInUse(ctx context.Context, sessionID string) bool {
	if !isSafeRelID(sessionID) {
		return true
	}
	b.mu.Lock()
	for _, td := range b.threads {
		if td != nil && td.sessionID == sessionID {
			b.mu.Unlock()
			return true
		}
	}
	s := b.store
	b.mu.Unlock()

	if s != nil {
		used, err := s.HasThreadSession(ctx, sessionID)
		if err != nil {
			log.Printf("check session %s references failed: %v", sessionID, err)
			return true
		}
		return used
	}
	return false
}

const externalSessionDeleteTimeout = 30 * time.Second

func (b *MemoryBackend) externalSessionCleaner(provider string) harness.ExternalSessionCleaner {
	b.mu.Lock()
	defer b.mu.Unlock()
	cleaner, _ := b.threadHarnessLocked(provider).(harness.ExternalSessionCleaner)
	return cleaner
}

func (b *MemoryBackend) cleanupThreadFiles(ctx context.Context, dataDir, threadID, provider, sessionID, account string, syncExternal bool) {
	if sessionID != "" && b.isSessionInUse(ctx, sessionID) {
		sessionID = ""
	}
	if dataDir != "" {
		removeThreadFiles(dataDir, threadID, sessionID)
	}
	if sessionID == "" {
		return
	}
	cleaner := b.externalSessionCleaner(provider)
	if cleaner == nil {
		return
	}
	clean := func(callCtx context.Context) {
		cleanCtx, cancel := context.WithTimeout(callCtx, externalSessionDeleteTimeout)
		defer cancel()
		if err := cleaner.DeleteExternalSession(cleanCtx, sessionID, account); err != nil {
			log.Printf("delete external session %s (%s) for thread %s failed: %v", sessionID, provider, threadID, err)
		}
	}
	if syncExternal {
		clean(ctx)
		return
	}
	baseCtx := b.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		clean(baseCtx)
	}()
}

// DeleteThread 删除指定会话及其整个家族子会话：从叶子到根递归删除、触发删除钩子、清理临时定时器、中断运行轮次，并发出 threads.changed 通知。
func (b *MemoryBackend) DeleteThread(ctx context.Context, threadID string) error {
	removed, err := b.deleteThreads(ctx, threadID, true, false, time.Time{})
	if err != nil {
		return err
	}
	b.notifyThreadsRemoved(threadID, removed)
	return nil
}

// DeleteArchivedThread 删除已归档/后台清理的会话：跳过 Nowledge 同步，且在会话不在内存缓存时仍回退删除 store 行与磁盘文件。
// 当 idleBefore 非零时，会复查会话是否仍为已归档的子代理会话且更新时间早于 idleBefore，不满足则返回 store.ErrNotFound。
func (b *MemoryBackend) DeleteArchivedThread(ctx context.Context, threadID string, idleBefore time.Time) error {
	return b.deleteThread(ctx, threadID, false, true, idleBefore)
}

func archivedHelperEligible(isHelper, isArchived bool, updatedAt, idleBefore time.Time) bool {
	return isHelper && isArchived && !updatedAt.IsZero() && updatedAt.Before(idleBefore)
}

func (b *MemoryBackend) deleteThread(ctx context.Context, threadID string, syncNowledge, fallbackToStore bool, idleBefore time.Time) error {
	removed, err := b.deleteThreads(ctx, threadID, syncNowledge, fallbackToStore, idleBefore)
	if err != nil {
		return err
	}
	b.notifyThreadsRemoved(threadID, removed)
	return nil
}

// notifyThreadsRemoved 广播被删会话的线程号。必须在删除钩子之后发出：
// 宿主在钩子里停掉子代理时还会按该 lead 推送一次编排状态，前端要看到删除通知才能丢弃它。
func (b *MemoryBackend) notifyThreadsRemoved(threadID string, removed []string) {
	b.mu.Lock()
	payload := wire.ThreadsChanged{RemovedThreadIDs: removed}
	if payload.RemovedThreadIDs == nil {
		payload.RemovedThreadIDs = []string{}
	}
	hub := b.hub
	hook := b.threadsChangedHook
	b.mu.Unlock()

	if hub != nil {
		hub.Notify(threadID, "threads.changed", payload)
	}
	if hook != nil {
		hook(payload)
	}
}

// deleteThreads 执行删除，返回从内存与存储里去掉的线程号（家族删除时为全部成员），不广播。
func (b *MemoryBackend) deleteThreads(ctx context.Context, threadID string, syncNowledge, fallbackToStore bool, idleBefore time.Time) ([]string, error) {
	b.mu.Lock()
	td, ok := b.threads[threadID]
	if !ok {
		if !fallbackToStore {
			b.mu.Unlock()
			return nil, store.ErrNotFound
		}
		s := b.store
		delHook := b.threadDeletedHook
		gitRunner := b.git
		dataDir := b.dataDir
		b.mu.Unlock()

		if s == nil {
			return nil, store.ErrNotFound
		}
		th, err := s.GetThread(ctx, threadID)
		if err != nil {
			return nil, err
		}
		if !idleBefore.IsZero() && !archivedHelperEligible(th.IsHelper, th.Archived, th.UpdatedAt, idleBefore) {
			return nil, store.ErrNotFound
		}
		if delHook != nil {
			delHook(ctx, threadID)
		}
		if gitRunner != nil && th.WorktreePath != "" {
			if root, err := gitRunner.RepoRoot(ctx, th.WorktreePath); err == nil && root != "" {
				if err := gitRunner.DeleteCheckpoints(ctx, root, threadID); err != nil {
					log.Printf("delete checkpoints for thread %s failed: %v", threadID, err)
				}
			}
		}
		if err := s.DeleteThread(ctx, threadID); err != nil {
			return nil, err
		}
		b.cleanupThreadFiles(ctx, dataDir, threadID, th.Provider, th.SessionID, th.Account, fallbackToStore)
		b.forgetNowledgeSync(threadID)
		return []string{threadID}, nil
	}
	if !idleBefore.IsZero() {
		updatedAt, err := parseTime(td.summary.UpdatedAt)
		isHelper := td.isHelper || td.summary.IsHelper
		if err != nil || !archivedHelperEligible(isHelper, td.summary.IsArchived, updatedAt, idleBefore) {
			b.mu.Unlock()
			return nil, store.ErrNotFound
		}
	}
	familyIDs := b.familyThreadIDsLocked(threadID)
	for _, id := range familyIDs {
		if ftd, ok := b.threads[id]; ok {
			ftd.deleting = true
		}
	}
	rootDelHook := b.threadDeletedHook
	b.mu.Unlock()

	// 先让主会话清空排队，防止删除子代理时触发 processQueue 启动新的子代理。
	if rootDelHook != nil {
		rootDelHook(ctx, threadID)
	}

	// 从叶子到根（familyThreadIDsLocked 返回根在前，因此反向遍历）
	deleteOrder := make([]string, len(familyIDs))
	for i, id := range familyIDs {
		deleteOrder[len(familyIDs)-1-i] = id
	}

	var removedIDs []string
	for _, targetID := range deleteOrder {
		b.mu.Lock()
		td, ok := b.threads[targetID]
		if !ok {
			b.mu.Unlock()
			continue
		}
		isRunning := td.summary.IsRunning
		runTurnID := td.runTurnID
		// 删除前先撤掉待处理卡片：会话即将消失，不写时间线提示，只在锁外广播空列表。
		withdrawnBatch := b.takeWithdrawBatchLocked(td, withdrawDelete)
		delHook := b.threadDeletedHook
		// 先在锁内取出 harness 引用，EvictThread 可能阻塞，必须放到锁外调用。
		evictor, _ := b.threadHarnessLocked(td.summary.Provider).(harness.ThreadEvictor)
		workDir := b.harnessWorkDir
		if td.workDir != "" {
			workDir = td.workDir
		} else if dir := b.projectWorkDirLocked(td); dir != "" {
			workDir = dir
		}
		gitRunner := b.git
		b.mu.Unlock()

		b.publishWithdrawn(withdrawnBatch)

		if isRunning {
			_, _ = b.Interrupt(ctx, wire.InterruptParams{
				ThreadID: targetID,
				TurnID:   runTurnID,
			})
		}

		// 每个被删线程在移除前调用 hook（不能持锁调用）；根会话已在循环前调用过。
		if delHook != nil && targetID != threadID {
			delHook(ctx, targetID)
		}

		// C-GIT-11：删除线程前清理其检查点 ref，失败仅记录日志，不阻断删除
		if gitRunner != nil && workDir != "" {
			if root, err := gitRunner.RepoRoot(ctx, workDir); err == nil && root != "" {
				if err := gitRunner.DeleteCheckpoints(ctx, root, targetID); err != nil {
					log.Printf("delete checkpoints for thread %s failed: %v", targetID, err)
				}
			}
		}

		b.mu.Lock()
		var sessionID, provider, account string
		if curTD := b.threads[targetID]; curTD != nil {
			sessionID = curTD.sessionID
			provider = curTD.summary.Provider
			account = curTD.summary.Account
		}
		// 取消该线程的临时清理定时器
		if timer, hasTimer := b.provisionalTimers[targetID]; hasTimer {
			timer.Stop()
			delete(b.provisionalTimers, targetID)
		}
		delete(b.threads, targetID)
		delete(b.usage, targetID)
		b.readPathsMu.Lock()
		delete(b.readPaths, targetID)
		b.readPathsMu.Unlock()
		for aid, tid := range b.actionThreads {
			if tid == targetID {
				delete(b.actionThreads, aid)
			}
		}
		s := b.store
		dataDir := b.dataDir
		b.mu.Unlock()

		// 会话已从内存移除，顺手释放该 thread 空闲常驻的后端进程（不能持锁调用）。
		if evictor != nil {
			evictor.EvictThread(targetID)
		}

		// 删除消息之前先把会话同步到 Nowledge：删除后本地不再有可导入的正文。
		if syncNowledge {
			b.syncNowledgeThread(targetID, nowledgeSyncDeleteTimeout)
		}

		if s != nil {
			if sessionID == "" || provider == "" || account == "" {
				if th, err := s.GetThread(ctx, targetID); err == nil {
					if sessionID == "" {
						sessionID = th.SessionID
					}
					if provider == "" {
						provider = th.Provider
					}
					if account == "" {
						account = th.Account
					}
				}
			}
			if err := s.DeleteThread(ctx, targetID); err != nil && !errors.Is(err, store.ErrNotFound) {
				return nil, err
			}
		}
		b.cleanupThreadFiles(ctx, dataDir, targetID, provider, sessionID, account, fallbackToStore)
		// 正文已删除：清掉该会话的同步状态与持久待同步标记。删除前同步失败的不再补传。
		b.forgetNowledgeSync(targetID)

		removedIDs = append(removedIDs, targetID)
	}

	return removedIDs, nil
}

// RemoveProject 从内存与 store 中移除指定项目行，并清理其下属会话的磁盘文件。
// store 删除项目时会在同一事务里按外键级联删除该项目的会话，因此内存中也同步移除这些会话
// （含以会话 ID 为键的用量、审批、定时器等缓存），否则它们会以悬挂项目分组的形式留在内存里。
func (b *MemoryBackend) RemoveProject(ctx context.Context, projectID string) error {
	b.mu.Lock()
	if _, ok := b.projects[projectID]; !ok {
		b.mu.Unlock()
		return store.ErrNotFound
	}
	delete(b.projects, projectID)

	// 先按 DeleteThread 的方式中断该项目下正在运行的会话，再统一移除。
	// evictors 记录各会话所属的后端 harness，移除后要在锁外释放它们的空闲常驻进程。
	var removedIDs []string
	removedSet := make(map[string]bool)
	evictors := make(map[string]harness.ThreadEvictor)
	for id, td := range b.threads {
		if td.summary.ProjectID != projectID {
			continue
		}
		td.deleting = true
		removedIDs = append(removedIDs, id)
		removedSet[id] = true
		if ev, ok := b.threadHarnessLocked(td.summary.Provider).(harness.ThreadEvictor); ok {
			evictors[id] = ev
		}
		if td.summary.IsRunning {
			// 会话随项目一起被移除，撤下的卡片无需再广播或写时间线提示。
			_, _, _ = b.interruptLocked(td, td.runTurnID)
		}
	}
	hook := b.threadDeletedHook
	var hookOrder []string
	if hook != nil && len(removedIDs) > 0 {
		hookOrder = parentFirstOrderLocked(removedIDs, removedSet, b.threads)
	}
	b.mu.Unlock()

	// 先让主会话清空排队，防止先删子代理时触发 processQueue 启动新的子代理（不能持锁调用）。
	if hook != nil {
		for _, id := range hookOrder {
			hook(ctx, id)
		}
	}

	type threadFileTarget struct {
		threadID  string
		provider  string
		sessionID string
		account   string
	}
	fileTargets := make([]threadFileTarget, 0, len(removedIDs))
	seenTargets := make(map[string]int, len(removedIDs))

	b.mu.Lock()
	for _, id := range removedIDs {
		td := b.threads[id]
		if td == nil {
			continue
		}
		seenTargets[id] = len(fileTargets)
		fileTargets = append(fileTargets, threadFileTarget{
			threadID:  id,
			provider:  td.summary.Provider,
			sessionID: td.sessionID,
			account:   td.summary.Account,
		})
		// 中断后残留的取消函数与看门狗定时器一并关闭，避免它们继续引用已移除的会话。
		if td.runCancel != nil {
			td.runCancel()
			td.runCancel = nil
		}
		if td.watchdogStop != nil {
			td.watchdogStop()
			td.watchdogStop = nil
		}
		if timer, hasTimer := b.provisionalTimers[id]; hasTimer {
			timer.Stop()
			delete(b.provisionalTimers, id)
		}
		delete(b.threads, id)
		delete(b.usage, id)
		delete(b.guidanceDelivered, id)
		delete(b.autoContinueWaits, id)
		b.readPathsMu.Lock()
		delete(b.readPaths, id)
		b.readPathsMu.Unlock()
		for aid, tid := range b.actionThreads {
			if tid == id {
				delete(b.actionThreads, aid)
			}
		}
	}
	s := b.store
	dataDir := b.dataDir
	changedHook := b.threadsChangedHook
	b.mu.Unlock()

	// 会话已从内存移除，释放它们空闲常驻的后端进程（EvictThread 可能阻塞，不能持锁调用）。
	for _, id := range removedIDs {
		if ev, ok := evictors[id]; ok {
			ev.EvictThread(id)
		}
	}

	// 与 DeleteThread 一致：会话已从内存移除后广播 threads.changed（不能持锁回调），
	// 否则 web 端等远程客户端会把这些会话一直留在列表里。
	if len(removedIDs) > 0 {
		payload := wire.ThreadsChanged{RemovedThreadIDs: removedIDs}
		for _, id := range removedIDs {
			b.hub.Notify(id, "threads.changed", payload)
		}
		if changedHook != nil {
			changedHook(payload)
		}
	}

	if s != nil {
		if storeThreads, err := s.ListThreads(ctx, projectID, true); err != nil {
			log.Printf("list store threads for removed project %s failed: %v", projectID, err)
		} else {
			for _, th := range storeThreads {
				if idx, ok := seenTargets[th.ID]; ok {
					if fileTargets[idx].sessionID == "" {
						fileTargets[idx].sessionID = th.SessionID
					}
					if fileTargets[idx].provider == "" {
						fileTargets[idx].provider = th.Provider
					}
					if fileTargets[idx].account == "" {
						fileTargets[idx].account = th.Account
					}
					continue
				}
				seenTargets[th.ID] = len(fileTargets)
				fileTargets = append(fileTargets, threadFileTarget{
					threadID:  th.ID,
					provider:  th.Provider,
					sessionID: th.SessionID,
					account:   th.Account,
				})
			}
		}
		if err := s.DeleteProject(ctx, projectID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	for _, target := range fileTargets {
		b.cleanupThreadFiles(ctx, dataDir, target.threadID, target.provider, target.sessionID, target.account, false)
	}
	return nil
}

// parentFirstOrderLocked 按父会话优先（根到叶）排列待删线程，保证主会话钩子先于子会话执行。调用方需持有 b.mu。
func parentFirstOrderLocked(ids []string, inSet map[string]bool, threads map[string]*memoryThread) []string {
	children := make(map[string][]string, len(ids))
	var queue []string
	for _, id := range ids {
		parentID := threads[id].parentThreadID
		if parentID == "" || !inSet[parentID] {
			queue = append(queue, id)
		} else {
			children[parentID] = append(children[parentID], id)
		}
	}
	order := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		if seen[curr] {
			continue
		}
		seen[curr] = true
		order = append(order, curr)
		queue = append(queue, children[curr]...)
	}
	for _, id := range ids {
		if !seen[id] {
			order = append(order, id)
		}
	}
	return order
}
