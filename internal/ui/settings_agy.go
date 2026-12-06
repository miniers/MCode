package mcodeui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
	"mcode/internal/providers/agy/accounts"
	"mcode/internal/providers/agy/quota"
	"mcode/internal/providers/multiaccount"
)

// agyPageState 维护设置面板中 agy 账号管理页面的全部交互状态。
type agyPageState struct {
	loading       bool
	loaded        bool
	err           string
	accounts      []accounts.Account
	defaultID     string
	routing       multiaccount.Config
	routingLoaded bool
	// localLogin 表示宿主环境已有 agy 登录凭证（钥匙串或 antigravity-oauth-token）。
	// 账号管理器未接线（例如以 memory provider 启动）时，界面据此显示已登录而不是「未登录」。
	localLogin bool

	// 顶部刷新额度状态
	refreshBusy bool
	refreshErr  string

	// 删除与行级操作状态
	deleteConfirmID string            // 正在等待二次确认的账号 ID
	deleteBoundInfo string            // 确认文案中的会话绑定提示
	deleteBusyID    string            // 正在异步删除的账号 ID
	deleteErr       map[string]string // 账号 ID -> 删除错误信息
	rowErr          map[string]string // 账号 ID -> 启用/设为默认等单项错误

	// 浏览器登录状态
	loginBrowserBusy bool
	loginBrowserErr  string
	loginCancel      context.CancelFunc
	loginSeq         uint64

	// 终端登录状态
	terminalLoginID   string
	terminalLoginEnv  []string
	terminalLoginArgs []string
	terminalLoginBusy bool
	terminalLoginErr  string

	// clipboardKey/clipboardAt 记录最近一次复制的目标与时间，复制按钮据此短暂显示「已复制」。
	clipboardKey string
	clipboardAt  time.Time

	// 路由配置保存错误
	routingErr  string
	routingBusy bool
}

type settingsQuotaSync struct {
	mu          sync.Mutex
	pending     map[string]chan struct{}
	done        chan struct{}
	unsubscribe func()
}

func (st *SettingsState) subscribeSettingsQuota() {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.quotaSync != nil || st.chat == nil || st.chat.client == nil {
		return
	}
	client := st.chat.client
	syncer := &settingsQuotaSync{pending: make(map[string]chan struct{}), done: make(chan struct{})}
	st.quotaSync = syncer
	syncer.unsubscribe = client.SubscribeQuotaChanges(func(provider string) {
		syncer.mu.Lock()
		defer syncer.mu.Unlock()
		select {
		case <-syncer.done:
			return
		default:
		}
		ch := syncer.pending[provider]
		if ch == nil {
			ch = make(chan struct{}, 1)
			syncer.pending[provider] = ch
			providerStatusCacheWriters.Add(1)
			go func() {
				defer providerStatusCacheWriters.Done()
				for {
					select {
					case <-syncer.done:
						return
					case <-ch:
					}
					timer := time.NewTimer(200 * time.Millisecond)
					select {
					case <-syncer.done:
						timer.Stop()
						return
					case <-timer.C:
					}
					select {
					case <-ch:
					default:
					}
					st.reloadSettingsQuota(syncer, client, provider)
					syncer.mu.Lock()
					if len(ch) == 0 {
						delete(syncer.pending, provider)
						syncer.mu.Unlock()
						return
					}
					syncer.mu.Unlock()
				}
			}()
		}
		select {
		case ch <- struct{}{}:
		default:
		}
	})
}

func (s *settingsQuotaSync) stop() {
	s.mu.Lock()
	close(s.done)
	s.mu.Unlock()
	s.unsubscribe()
}

func (st *SettingsState) reloadSettingsQuota(syncer *settingsQuotaSync, client Client, provider string) {
	if provider == "agy" {
		accs, err := client.AgyAccounts()
		if err == nil {
			st.mu.Lock()
			active := st.quotaSync == syncer
			if active {
				st.agy.accounts = accs
			}
			st.mu.Unlock()
			if active {
				updateProviderStatusCache(st.dataDir, func(cache *providerStatusCache) { cache.AgyAccounts = accs })
				st.publish(settingsDomainAgy)
			}
		}
	}
	st.mu.Lock()
	_, hasQuota := st.providerRows.quota[provider]
	_, hasError := st.providerRows.quotaErr[provider]
	_, hasSetting := st.providerRows.settings[provider]
	_, hasAvailable := st.providerRows.available[provider]
	loaded := st.quotaSync == syncer && st.providerRows.loaded && (hasQuota || hasError || hasSetting || hasAvailable)
	st.mu.Unlock()
	if !loaded {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), providerRowsLoadTimeout)
	defer cancel()
	windows, err := client.ProviderQuota(ctx, provider)
	if err != nil {
		return
	}
	st.mu.Lock()
	active := st.quotaSync == syncer
	if active {
		if st.providerRows.quota == nil {
			st.providerRows.quota = make(map[string][]ProviderQuotaWindow)
		}
		st.providerRows.quota[provider] = windows
		delete(st.providerRows.quotaErr, provider)
	}
	st.mu.Unlock()
	if active {
		updateProviderStatusCache(st.dataDir, func(cache *providerStatusCache) {
			if cache.Quota == nil {
				cache.Quota = make(map[string][]ProviderQuotaWindow)
			}
			cache.Quota[provider] = windows
		})
		st.publish(settingsDomainProviders)
	}
}

// agyClient 获取关联的 Client 实例；未关联时返回 nil。
func (st *SettingsState) agyClient() Client {
	st.mu.Lock()
	chat := st.chat
	st.mu.Unlock()
	if chat != nil {
		return chat.client
	}
	return nil
}

// loadAgy 异步拉取账号列表、默认账号 ID 与路由配置，并在需要时刷新额度快照。
func (st *SettingsState) loadAgy(refreshQuota bool) {
	client := st.agyClient()
	if client == nil {
		return
	}

	if refreshQuota {
		st.refreshAgyQuota(false)
	}

	st.mu.Lock()
	if st.agy.loading {
		st.mu.Unlock()
		return
	}
	// 页面打开时先用缓存里的账号快照立即渲染，随后在后台刷新。
	if !st.agy.loaded {
		if cached, ok := loadProviderStatusCache(st.dataDir); ok {
			if len(cached.AgyAccounts) > 0 {
				st.agy.accounts = cached.AgyAccounts
				st.agy.defaultID = cached.AgyDefaultID
				st.agy.loaded = true
			}
			st.agy.localLogin = cached.AgyLocalLogin
		}
	}
	st.agy.loading = true
	st.agy.err = ""
	st.mu.Unlock()
	st.publishIfBound(settingsDomainAgy)

	providerStatusCacheWriters.Add(1)
	go func() {
		defer providerStatusCacheWriters.Done()
		accs, errAccounts := client.AgyAccounts()
		defID := client.AgyDefaultAccountID()
		cfg, errRouting := client.AgyRouting()
		// 本机登录状态：只看宿主凭证（钥匙串 / antigravity-oauth-token），
		// 账号管理器未接线时也能正确报告 Antigravity 已登录。
		ctx, cancel := context.WithTimeout(context.Background(), settingsRPCTimeout)
		localLogin := accounts.SystemLoginAvailable(ctx)
		cancel()

		st.mu.Lock()
		st.agy.loading = false
		st.agy.loaded = true
		st.agy.localLogin = localLogin
		if errAccounts != nil {
			st.agy.err = errAccounts.Error()
		} else {
			st.agy.err = ""
			st.agy.accounts = accs
			st.agy.defaultID = defID
			if errRouting == nil {
				st.agy.routing = cfg
				st.agy.routingLoaded = true
				st.agy.routingErr = ""
			} else {
				st.agy.routingLoaded = false
				st.agy.routingErr = errRouting.Error()
			}
		}
		st.mu.Unlock()

		// 账号快照写回缓存，供下次打开页面时立即渲染（供应商行状态由 loadProviderRows 写入）。
		updateProviderStatusCache(st.dataDir, func(cache *providerStatusCache) {
			if errAccounts == nil {
				cache.AgyAccounts = accs
				cache.AgyDefaultID = defID
			}
			cache.AgyLocalLogin = localLogin
		})

		st.publish(settingsDomainAgy)
	}()
}

// refreshAgyQuota 刷新额度：all 为 true（手动点按钮）刷新全部有效账号，false（打开页面）只刷近期用过的。
func (st *SettingsState) refreshAgyQuota(all bool) {
	client := st.agyClient()
	if client == nil {
		return
	}

	st.mu.Lock()
	if st.agy.refreshBusy {
		st.mu.Unlock()
		return
	}
	st.agy.refreshBusy = true
	st.agy.refreshErr = ""
	st.mu.Unlock()
	st.publishIfBound(settingsDomainAgy)

	go func() {
		var err error
		if all {
			err = st.refreshAgyQuotaAll(client)
		} else {
			err = client.AgyRefreshRecentQuota(context.Background())
		}
		updatedAccs, listErr := client.AgyAccounts()
		if err == nil {
			err = listErr
		}

		st.mu.Lock()
		st.agy.refreshBusy = false
		if err != nil {
			st.agy.refreshErr = err.Error()
		} else {
			st.agy.refreshErr = ""
		}
		if updatedAccs != nil {
			st.agy.accounts = updatedAccs
		}
		st.mu.Unlock()
		st.publish(settingsDomainAgy)
	}()
}

// refreshAgyQuotaAll 刷新额度：本机没有系统凭证时跳过系统账号，
// 避免把「找不到 token 文件」的原始路径错误直接展示给用户。
func (st *SettingsState) refreshAgyQuotaAll(client Client) error {
	st.mu.Lock()
	localLogin := st.agy.localLogin
	accs := append([]accounts.Account(nil), st.agy.accounts...)
	st.mu.Unlock()

	ctx := context.Background()
	if localLogin {
		return client.AgyRefreshQuota(ctx, "")
	}

	var errs []error
	for _, acc := range accs {
		if acc.ID == accounts.SystemAccountID {
			continue
		}
		if acc.Status == accounts.StatusDisabled || acc.Status == accounts.StatusForbidden {
			continue
		}
		if err := client.AgyRefreshQuota(ctx, acc.ID); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// updateAgyRouting 原子更新并保存全局路由配置。
func (st *SettingsState) updateAgyRouting(mutate func(cfg *multiaccount.Config)) {
	client := st.agyClient()
	if client == nil {
		return
	}

	st.mu.Lock()
	if !st.agy.routingLoaded || st.agy.routingBusy {
		st.mu.Unlock()
		return
	}
	newCfg := st.agy.routing
	mutate(&newCfg)
	st.agy.routingBusy = true
	st.mu.Unlock()
	st.publish(settingsDomainAgy)

	go func() {
		err := client.AgySetRouting(newCfg)
		st.mu.Lock()
		st.agy.routingBusy = false
		if err != nil {
			st.agy.routingErr = err.Error()
		} else {
			st.agy.routingErr = ""
			st.agy.routing = newCfg
		}
		st.mu.Unlock()
		st.publish(settingsDomainAgy)
	}()
}

// renderAgyRefreshQuota 渲染顶部说明与“刷新额度”行及刷新错误提示。
func renderAgyRefreshQuota(st *SettingsState) {
	st.bindUI(ui.Current())
	isBusy := func() bool {
		st.domainSignal(settingsDomainAgy).Get()
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.agy.refreshBusy
	}
	errFn := func() string {
		st.domainSignal(settingsDomainAgy).Get()
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.agy.refreshErr
	}

	// “刷新额度”行：动作靠右，错误原文接在下方。
	ui.Row().Key("sec-agy-top-bar").
		Style(style.Align(style.Center), style.Margin(0, 0, Space1, 0), style.Gap(Space3)).
		Children(func() {
			ui.Spacer()

			refreshLabel := locale.T("setExtAgyRefreshQuota")
			btnText := func() string {
				if isBusy() {
					return locale.T("setExtAgyRefreshingQuota")
				}
				return refreshLabel
			}
			refreshQuotaBtn := ui.ButtonBase().Key("agy-top-refresh-quota-btn").
				Label(btnText).
				Disabled(isBusy).
				Style(style.Dynamic(func() style.Attr {
					st := style.Of(style.Radius(RadiusSM), style.Padding(Space1, Space4))
					if !isBusy() {
						st = style.Of(st, style.Hover(style.Background(ThemeHover())))
					}
					return st
				}))
			refreshQuotaBtn.OnClick(func() {
				if !isBusy() {
					st.refreshAgyQuota(true)
				}
			})
			refreshQuotaBtn.Children(func() {
				ui.Text(btnText).
					Style(style.Dynamic(func() style.Attr { return style.Of(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeAccent())) }))
			})
		})

	ui.Show(func() bool { return errFn() != "" }, func() {
		ui.Text(func() string {
			return locale.T("setExtAgyRefreshQuotaErr", "err", errFn())
		}).Style(style.Dynamic(func() style.Attr {
			return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()), style.Margin(0, 0, Space1, 0))
		}))
	})
}

// renderAgyAccountsSection 渲染 agy 账号列表、删除与登录（添加账号）区。
func renderAgyAccountsSection(st *SettingsState) {
	c := ui.Current()
	st.bindUI(c)
	client := st.agyClient()

	// 1. 账号列表部分
	renderSettingsSection("sec-agy-accounts", locale.T("setExtAgySecAccounts"), func() {
		ui.Dynamic(func() {
			st.domainSignal(settingsDomainAgy).Get()
			st.mu.Lock()
			loaded := st.agy.loaded
			loading := st.agy.loading
			errMsg := st.agy.err
			accs := make([]accounts.Account, len(st.agy.accounts))
			copy(accs, st.agy.accounts)
			defaultID := st.agy.defaultID
			deleteConfirmID := st.agy.deleteConfirmID
			deleteBoundInfo := st.agy.deleteBoundInfo
			deleteBusyID := st.agy.deleteBusyID

			deleteErr := make(map[string]string, len(st.agy.deleteErr))
			for k, v := range st.agy.deleteErr {
				deleteErr[k] = v
			}
			rowErr := make(map[string]string, len(st.agy.rowErr))
			for k, v := range st.agy.rowErr {
				rowErr[k] = v
			}

			loginBrowserBusy := st.agy.loginBrowserBusy
			localLogin := st.agy.localLogin
			st.mu.Unlock()

			if !loaded && !loading {
				st.loadAgy(true)
				loading = true
			}

			if loading && !loaded {
				ui.Row().Key("agy-accounts-loading").
					Style(style.Padding(settingsRowPadY, settingsRowPadX)).
					Children(func() {
						ui.Text(locale.T("setExtAgyLoadingAccounts")).
							Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeSecondaryText()))
					})
				return
			}

			if errMsg != "" {
				ui.Column().Key("agy-accounts-error").
					Style(style.Padding(settingsRowPadY, settingsRowPadX), style.Gap(Space3)).
					Children(func() {
						ui.Text(errMsg).
							Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeDanger()))

						retryLabel := locale.T("commonRetry")
						retryBtn := ui.ButtonBase().Key("agy-retry-btn").
							Label(retryLabel).
							Style(style.Radius(RadiusSM), style.Padding(Space1, Space4), style.Hover(style.Background(ThemeHover())))
						retryBtn.OnClick(func() {
							st.loadAgy(true)
						})
						retryBtn.Children(func() {
							ui.Text(retryLabel).
								Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeAccent()))
						})
					})
				if len(accs) == 0 {
					return
				}
			}

			if len(accs) == 0 {
				EmptyState(EmptyStateProps{
					Key:   "agy-accounts-empty",
					Title: locale.T("setExtAgyNoAccounts"),
					Action: func() {
						Button(ButtonOpts{
							Key:     "agy-btn-empty-login",
							Text:    locale.T("setExtAgyLoginAccount"),
							Label:   locale.T("setExtAddAccount"),
							Variant: ButtonSecondary,
							OnClick: func() {
								if client != nil {
									st.startBrowserLogin("")
								}
							},
						})
					},
				}).Style(style.Padding(settingsRowPadY, settingsRowPadX))
				return
			}

			now := time.Now()
			for i, acc := range accs {
				if i > 0 {
					renderSettingsDivider(fmt.Sprintf("div-agy-acc-%d", i))
				}

				accVal := acc
				accKey := fmt.Sprintf("agy-acc-%s-%d", accVal.ID, i)
				isSystem := accVal.ID == accounts.SystemAccountID
				isDefault := accVal.ID == defaultID

				ui.Column().Key(accKey).
					Style(style.Padding(settingsRowPadY, settingsRowPadX), style.Gap(Space3)).
					Children(func() {
						displayName := accVal.Label
						if displayName == "" {
							displayName = accVal.Email
						}
						if displayName == "" {
							displayName = accVal.ID
						}

						// 顶部：账号名称/邮箱 + 徽章
						ui.Row().Key(accKey+"-header").
							Style(style.Align(style.Center), style.Gap(Space3)).
							Children(func() {
								ui.Text(displayName).
									Style(style.FontSize(uiFont(TypeProse)), style.FontWeight(600), style.TextColor(ThemePrimaryText()), style.SingleLine(true))

								if accVal.Label != "" && accVal.Email != "" && accVal.Label != accVal.Email {
									ui.Text("("+accVal.Email+")").
										Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
								}

								if isSystem {
									Badge(accKey+"-badge-system", locale.T("setExtAgySystemBadge"), ToneNeutral)
								}
								if isDefault {
									Badge(accKey+"-badge-default", locale.T("setExtDefault"), ToneNeutral)
								}
								if accVal.Tier != "" {
									Badge(accKey+"-badge-tier", accVal.Tier, ToneNeutral)
								}

								statusText, statusTone := locale.T("setExtUnknown"), ToneNeutral
								switch accVal.Status {
								case accounts.StatusActive:
									if isSystem && !localLogin {
										statusText, statusTone = locale.T("setExtNotSignedIn"), ToneWarning
									} else if accVal.On {
										statusText, statusTone = locale.T("setExtAgyStatusActive"), ToneSuccess
									} else {
										statusText = locale.T("setExtDisabled")
									}
								case accounts.StatusDisabled:
									statusText = locale.T("setExtDisabled")
								case accounts.StatusInvalid:
									statusText, statusTone = locale.T("setExtAgyStatusInvalid"), ToneDanger
								case accounts.StatusForbidden:
									statusText, statusTone = locale.T("setExtAgyStatusForbidden"), ToneDanger
								default:
									if accVal.Status != "" {
										statusText = accVal.Status
									}
								}
								Badge(accKey+"-badge-status", statusText, statusTone)
							})

						// 启用/停用开关：只写 On，卡片内的错误由 rowErr 统一展示。
						accOn := accVal.On
						toggleFunc(
							func(*SettingsState) (bool, bool) { return accOn, false },
							func(_ *SettingsState, on bool) {
								if client == nil {
									return
								}
								go func(id string, on bool) {
									err := client.AgyUpdate(id, accounts.UpdatePatch{On: &on})
									st.mu.Lock()
									if st.agy.rowErr == nil {
										st.agy.rowErr = make(map[string]string)
									}
									if err != nil {
										st.agy.rowErr[id] = err.Error()
									} else {
										delete(st.agy.rowErr, id)
										for idx := range st.agy.accounts {
											if st.agy.accounts[idx].ID == id {
												st.agy.accounts[idx].On = on
												break
											}
										}
									}
									st.mu.Unlock()
									if err == nil {
										st.loadProviderRows()
										refreshCustomEndpointProviders(st, client)
									}
									st.publish(settingsDomainAgy)
								}(accVal.ID, on)
							},
						).render(st, setting{ID: accKey + "-enable", Title: locale.T("setExtAgyEnableAccountA11y", "name", displayName)})

						if isSystem && !localLogin {
							ui.Text(locale.T("setExtAgyNoLocalCreds")).
								Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeWarning()))
						}

						if accVal.StatusReason != "" {
							ui.Text(accVal.StatusReason).
								Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
						}
						if accVal.CoolingUntil.After(now) {
							ui.Text(locale.T("setExtAgyRoutingCoolingUntil", "time", accVal.CoolingUntil.Local().Format("15:04:05"))).
								Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()))
						}

						// 额度展示区
						ui.Column().Key(accKey + "-quota-box").
							Style(style.Gap(Space1)).
							Children(func() {
								var refreshText string
								switch accVal.QuotaRefresh {
								case accounts.QuotaRefreshWaiting:
									refreshText = locale.T("setExtAgyQuotaRefreshWaiting")
								case accounts.QuotaRefreshRunning:
									refreshText = locale.T("setExtAgyQuotaRefreshRunning")
								case accounts.QuotaRefreshFailed:
									refreshText = locale.T("setExtAgyQuotaRefreshFailed")
								}
								if refreshText != "" {
									ui.Text(refreshText).Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
								}
								if accVal.QuotaReadAt == "" {
									ui.Text(locale.T("setExtAgyQuotaNotFetched")).
										Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
								} else {
									if accVal.QuotaStale {
										ui.Text(locale.T("setExtAgyQuotaStale")).
											Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()))
									}

									quotaKeys := []struct {
										key   string
										label string
									}{
										{quota.GroupGemini, "Gemini"},
										{quota.GroupGemini + " 7d", locale.T("setExtAgyGeminiWeekly")},
									}

									for _, qk := range quotaKeys {
										qg, ok := accVal.Quota[qk.key]
										if !ok {
											continue
										}
										qg = accounts.EffectiveQuota(qg, accVal.QuotaReadAt, now)

										resetStr := ""
										isCooling := false
										coolingUntilStr := ""
										if qg.ResetAt != "" {
											if t, err := time.Parse(time.RFC3339, qg.ResetAt); err == nil {
												loc := t.Local()
												if loc.Year() == now.Year() && loc.YearDay() == now.YearDay() {
													resetStr = loc.Format("15:04")
												} else {
													resetStr = loc.Format(locale.T("setExtDateTimeFmt"))
												}
												if qg.UsedPercent >= 100 && t.After(now) {
													isCooling = true
													coolingUntilStr = loc.Format("15:04")
												}
											}
										}

										ui.Row().Key(fmt.Sprintf("%s-q-%s", accKey, qk.key)).
											Style(style.Gap(Space3), style.Align(style.Center)).
											Children(func() {
												ui.Text(qk.label+":").
													Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))

												usedText := locale.T("setExtUsedPct", "pct", fmt.Sprintf("%.0f", qg.UsedPercent))
												ui.Text(usedText).
													Style(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(500), style.TextColor(ThemePrimaryText()))

												if resetStr != "" {
													ui.Text(locale.T("setExtAgyResetTimeParen", "time", resetStr)).
														Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))
												}

												if isCooling {
													ui.Text(locale.T("setExtCoolingUntil", "time", coolingUntilStr)).
														Style(style.FontSize(uiFont(TypeCaption)), style.FontWeight(500), style.TextColor(ThemeDanger()))
												}
											})
									}
								}
							})

						// 操作按钮行：设为默认、重新登录、删除
						ui.Row().Key(accKey+"-actions").
							Style(style.Align(style.Center), style.Gap(Space3), style.Margin(Space1, 0, 0, 0)).
							Children(func() {
								if !isDefault {
									setDefaultLabel := locale.T("setExtSetDefault")
									defBtn := ui.ButtonBase().Key(accKey+"-btn-setdefault").
										Label(setDefaultLabel).
										Style(style.Radius(RadiusSM), style.Padding(Space1, Space3), style.Hover(style.Background(ThemeHover())))
									defBtn.OnClick(func() {
										if client == nil {
											return
										}
										go func(id string) {
											err := client.AgySetDefault(id)
											st.mu.Lock()
											if st.agy.rowErr == nil {
												st.agy.rowErr = make(map[string]string)
											}
											if err != nil {
												st.agy.rowErr[id] = err.Error()
											} else {
												delete(st.agy.rowErr, id)
												st.agy.defaultID = id
											}
											st.mu.Unlock()
											st.publish(settingsDomainAgy)
										}(accVal.ID)
									})
									defBtn.Children(func() {
										ui.Text(setDefaultLabel).
											Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeAccent()))
									})
								}

								if !isSystem {
									reSignInLabel := locale.T("setExtReSignIn")
									reloginBtn := ui.ButtonBase().Key(accKey + "-btn-relogin").
										Label(reSignInLabel).
										Disabled(loginBrowserBusy).
										Style(style.Dynamic(func() style.Attr {
											s := style.Of(style.Radius(RadiusSM), style.Padding(Space1, Space3))
											if !loginBrowserBusy {
												s = style.Of(s, style.Hover(style.Background(ThemeHover())))
											}
											return s
										}))
									reloginBtn.OnClick(func() {
										if !loginBrowserBusy && client != nil {
											st.mu.Lock()
											st.jumpToItemID = "row-agy-browser-login"
											st.mu.Unlock()
											st.startBrowserLogin(accVal.ID)
										}
									})
									reloginBtn.Children(func() {
										ui.Text(reSignInLabel).
											Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeAccent()))
									})
								}

								ui.Spacer()

								if isSystem {
									sysDelLabel := locale.T("setExtAgySystemCannotDelete")
									delBtn := ui.ButtonBase().Key(accKey+"-btn-del-sys").
										Label(sysDelLabel).
										Style(style.Radius(RadiusSM), style.Padding(Space1, Space3)).
										Disabled(true)
									delBtn.Children(func() {
										ui.Text(sysDelLabel).
											Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText().Alpha(0.6)))
									})
								} else if deleteConfirmID == accVal.ID {
									confirmPrompt := locale.T("setExtAgyDeleteConfirm")
									if deleteBoundInfo != "" {
										confirmPrompt = deleteBoundInfo
									}

									ui.Text(confirmPrompt).
										Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()))

									confirmDelLabel := locale.T("setExtConfirmDelete")
									confirmBtn := ui.ButtonBase().Key("btn-del-confirm-"+accVal.ID).
										Label(confirmDelLabel).
										Style(
											style.Radius(RadiusSM), style.Padding(Space1, Space3),
											style.Background(ThemeDanger().Alpha(0.15)),
											style.Hover(style.Background(ThemeDanger().Alpha(0.25))),
										)
									confirmBtn.OnClick(func() {
										if client == nil {
											return
										}
										st.mu.Lock()
										st.agy.deleteBusyID = accVal.ID
										st.agy.deleteConfirmID = ""
										st.agy.deleteBoundInfo = ""
										st.mu.Unlock()
										st.publish(settingsDomainAgy)

										go func(id string) {
											err := client.AgyRemove(id)
											st.mu.Lock()
											st.agy.deleteBusyID = ""
											if st.agy.deleteErr == nil {
												st.agy.deleteErr = make(map[string]string)
											}
											if err != nil {
												st.agy.deleteErr[id] = err.Error()
											} else {
												delete(st.agy.deleteErr, id)
											}
											st.mu.Unlock()

											if err == nil {
												st.loadAgy(false)
												st.loadProviderRows()
												refreshCustomEndpointProviders(st, client)
											} else {
												st.publish(settingsDomainAgy)
											}
										}(accVal.ID)
									})
									confirmBtn.Children(func() {
										ui.Text(confirmDelLabel).
											Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()))
									})

									cancelLabel := locale.T("commonCancel")
									cancelBtn := ui.ButtonBase().Key(accKey+"-btn-del-cancel").
										Label(cancelLabel).
										Style(style.Radius(RadiusSM), style.Padding(Space1, Space3), style.Hover(style.Background(ThemeHover())))
									cancelBtn.OnClick(func() {
										st.mu.Lock()
										st.agy.deleteConfirmID = ""
										st.agy.deleteBoundInfo = ""
										st.mu.Unlock()
										st.publish(settingsDomainAgy)
									})
									cancelBtn.Children(func() {
										ui.Text(cancelLabel).
											Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
									})
								} else if deleteBusyID == accVal.ID {
									ui.Text(locale.T("setExtDeleting")).
										Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
								} else {
									delBtn := ui.ButtonBase().Key("btn-del-"+accVal.ID).
										Label(locale.T("setExtAgyDeleteAccountA11y", "name", displayName)).
										Style(style.Radius(RadiusSM), style.Padding(Space1, Space3), style.Hover(style.Background(ThemeHover())))
									delBtn.OnClick(func() {
										if client == nil {
											return
										}
										bound := client.AgyBoundConversations(accVal.ID)
										prompt := locale.T("setExtAgyDeleteConfirm")
										if len(bound) > 0 {
											prompt = locale.T("setExtAgyDeleteConfirmBound", "count", len(bound))
										}

										st.mu.Lock()
										st.agy.deleteConfirmID = accVal.ID
										st.agy.deleteBoundInfo = prompt
										if st.agy.deleteErr != nil {
											delete(st.agy.deleteErr, accVal.ID)
										}
										st.mu.Unlock()
										st.publish(settingsDomainAgy)
									})
									delBtn.Children(func() {
										ui.Text(locale.T("commonDelete")).
											Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()))
									})
								}
							})

						if errStr, ok := deleteErr[accVal.ID]; ok && errStr != "" {
							ui.Text(locale.T("setExtDeleteFailedColon", "err", errStr)).
								Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()))
						}
						if errStr, ok := rowErr[accVal.ID]; ok && errStr != "" {
							ui.Text(errStr).
								Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()))
						}
					})
			}
		})
	})

	// 2. 登录与添加账号区
	renderSettingsTreeSection(st, agyLoginSection, true)
}

// agyLoginSection 是「添加账号」卡片：浏览器一键登录入口。
var agyLoginSection = settingsSection{
	ID:       "sec-agy-login",
	Title:    "添加账号",
	TitleKey: "setExtAgySecAddAccount",
	Rows: []setting{{
		ID:       "row-agy-browser-login",
		TitleKey: "setExtAgyBrowserAuthLogin",
		Aliases:  []string{"浏览器登录", "供应商", "登录", "账号", "浏览器"},
		Control:  customFullWidth(renderAgyBrowserLoginBody),
	}},
}

// renderAgyBrowserLoginBody 画浏览器一键登录块：发起与取消按钮及错误原文。
func renderAgyBrowserLoginBody(st *SettingsState) {
	client := st.agyClient()
	isBusy := func() bool {
		st.domainSignal(settingsDomainAgy).Get()
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.agy.loginBrowserBusy
	}
	errFn := func() string {
		st.domainSignal(settingsDomainAgy).Get()
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.agy.loginBrowserErr
	}

	ui.Column().Key("col-agy-browser-login").
		Style(style.Gap(Space3), style.Width(style.Fill)).
		Children(func() {
			ui.Row().Key("row-agy-browser-btns").
				Style(style.Gap(Space3), style.Align(style.Center)).
				Children(func() {
					browserLoginLabel := locale.T("setExtAgyBrowserLogin")
					btnText := func() string {
						if isBusy() {
							return locale.T("setExtAgyWaitingBrowserLogin")
						}
						return browserLoginLabel
					}
					startBtn := ui.ButtonBase().Key("agy-btn-browser-start").
						Label(browserLoginLabel).
						Disabled(isBusy).
						Style(style.Dynamic(func() style.Attr {
							s := style.Of(style.Radius(RadiusSM), style.Padding(Space2, Space4), style.Background(ThemeAccent().Alpha(0.12)))
							if !isBusy() {
								s = style.Of(s, style.Hover(style.Background(ThemeAccent().Alpha(0.20))))
							}
							return s
						}))
					startBtn.OnClick(func() {
						if !isBusy() && client != nil {
							st.startBrowserLogin("")
						}
					})
					startBtn.Children(func() {
						ui.Text(btnText).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontSize(uiFont(TypeBody)), style.FontWeight(500), style.TextColor(ThemeAccent()))
							}))
					})

					ui.Show(isBusy, func() {
						cancelLabel := locale.T("commonCancel")
						cancelBtn := ui.ButtonBase().Key("agy-btn-browser-cancel").
							Label(cancelLabel).
							Style(style.Radius(RadiusSM), style.Padding(Space2, Space4), style.Hover(style.Background(ThemeHover())))
						cancelBtn.OnClick(func() {
							st.mu.Lock()
							cancel := st.agy.loginCancel
							st.agy.loginCancel = nil
							st.agy.loginBrowserBusy = false
							st.agy.loginBrowserErr = ""
							st.mu.Unlock()
							if cancel != nil {
								cancel()
							}
							st.publish(settingsDomainAgy)
						})
						cancelBtn.Children(func() {
							ui.Text(cancelLabel).
								Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeSecondaryText()))
						})
					})
				})

			ui.Show(func() bool { return errFn() != "" }, func() {
				ui.Text(errFn).
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()))
					}))
			})
		})
}

// agyClipboardNoticeDuration 是复制按钮显示「已复制」的时长。
const agyClipboardNoticeDuration = 2 * time.Second

// renderAgyCopyButton 画复制按钮：把 text 写进剪贴板，短暂显示「已复制」作为反馈。
func renderAgyCopyButton(st *SettingsState, key, text, label string) {
	ui.DynamicOn(func() bool {
		st.domainSignal(settingsDomainAgy).Get()
		return agyClipboardCopied(st, key)
	}, func(copied bool) {
		shown := label
		if copied {
			shown = locale.T("commonCopied")
		}
		CopyButton(CopyButtonProps{
			Key: "agy-btn-copy-" + key, Label: label, Text: shown, Mode: CopyText,
			Copied: func() bool { st.domainSignal(settingsDomainAgy).Get(); return agyClipboardCopied(st, key) },
			Value:  func() string { return text }, OnCopy: func() { st.markAgyClipboardCopied(key) },
		})
	})
}

// markAgyClipboardCopied 记下这次复制的目标并安排一次重绘，让按钮文案在提示时长后恢复。
func (st *SettingsState) markAgyClipboardCopied(key string) {
	st.mu.Lock()
	st.agy.clipboardKey = key
	st.agy.clipboardAt = time.Now()
	st.mu.Unlock()
	st.publish(settingsDomainAgy)
	time.AfterFunc(agyClipboardNoticeDuration, func() { st.publishIfBound(settingsDomainAgy) })
}

// agyClipboardCopied 判断 key 对应的复制提示是否还在有效期内。
func agyClipboardCopied(st *SettingsState, key string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.agy.clipboardKey == key && time.Since(st.agy.clipboardAt) < agyClipboardNoticeDuration
}

// agyStrategySection 是调度策略分节。
var agyStrategySection = settingsSection{
	ID:       "sec-agy-strategy",
	Title:    "调度策略",
	TitleKey: "setExtAgySecStrategy",
	Rows: []setting{{
		ID:       "sec-agy-routing-strategy",
		TitleKey: "setExtAgySecStrategy",
		Aliases:  []string{"账号", "负载均衡", "轮换"},
		Control:  customFullWidth(renderAgyStrategyBody),
	}},
}

// agyAffinitySection 是会话保持模式分节。
var agyAffinitySection = settingsSection{
	ID:       "sec-agy-affinity",
	Title:    "会话保持模式",
	TitleKey: "setExtAgySecAffinity",
	Rows: []setting{{
		ID:       "sec-agy-routing-affinity",
		TitleKey: "setExtAgySecAffinity",
		Aliases:  []string{"账号", "负载均衡", "会话"},
		Control:  customFullWidth(renderAgyAffinityBody),
	}},
}

// agyRoutingSection 是「调度」卡：配置保存失败的原因挂在对应开关行下方。
var agyRoutingSection = settingsSection{
	ID:       "sec-agy-routing",
	Title:    "调度",
	TitleKey: "setExtAgySecRouting",
	Rows: []setting{
		{
			ID:       "sec-agy-routing-sink",
			TitleKey: "setExtAgySetSink",
			Aliases:  []string{"冷却账号", "账号", "额度", "队列", "冷却"},
			Control: toggleFunc(agyRoutingSinkValue, func(st *SettingsState, on bool) {
				st.updateAgyRouting(func(cfg *multiaccount.Config) {
					cfg.Sink = on
				})
			}),
			Status: agyRoutingStatus,
		},
	},
}

// agyRoutingSinkValue 读冷却账号开关；路由配置没加载完时接受不了切换。
func agyRoutingSinkValue(st *SettingsState) (on bool, busy bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.agy.routing.Sink, !st.agy.routingLoaded || st.agy.routingBusy
}

// agyRoutingStatus 把路由保存失败的原因显示在开关行下方。
func agyRoutingStatus(st *SettingsState, _ bool) string {
	if st == nil {
		return ""
	}
	st.domainSignal(settingsDomainAgy).Get()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.agy.routingErr == "" {
		return ""
	}
	return locale.T("setExtAgyRoutingSaveErr", "err", st.agy.routingErr)
}

// renderAgyStrategyBody 画调度策略选择器与当前策略的取舍说明。
func renderAgyStrategyBody(st *SettingsState) {
	stratOptions := []visualPickerOption{
		{value: string(multiaccount.StrategySmart), label: locale.T("setExtAgyStratSmart"), icon: IconBrain()},
		{value: string(multiaccount.StrategyOrder), label: locale.T("setExtAgyStratOrder"), icon: IconListOrdered()},
		{value: string(multiaccount.StrategyRotate), label: locale.T("setExtAgyStratRotate"), icon: IconRepeat()},
		{value: string(multiaccount.StrategyUsage), label: locale.T("setExtAgyStratUsage"), icon: IconBatteryLow()},
		{value: string(multiaccount.StrategyPace), label: locale.T("setExtAgyStratPace"), icon: IconEqual()},
		{value: string(multiaccount.StrategyWeight), label: locale.T("setExtAgyStratWeight"), icon: IconScale()},
	}
	type pickerKey struct {
		val      string
		disabled bool
	}
	ui.Column().Key("agy-strategy-control").
		Style(style.Width(style.Fill), style.Gap(Space4)).
		Children(func() {
			ui.DynamicOn(func() pickerKey {
				st.domainSignal(settingsDomainAgy).Get()
				st.mu.Lock()
				strategyStr := string(st.agy.routing.Strategy)
				disabled := !st.agy.routingLoaded || st.agy.routingBusy
				st.mu.Unlock()
				if strategyStr == "" {
					strategyStr = string(multiaccount.StrategySmart)
				}
				return pickerKey{val: strategyStr, disabled: disabled}
			}, func(k pickerKey) {
				strategyStr := k.val
				renderVisualPicker("picker-agy-strategy", &strategyStr, stratOptions, k.disabled, func(val string) {
					st.updateAgyRouting(func(cfg *multiaccount.Config) {
						cfg.Strategy = multiaccount.Strategy(val)
					})
				})
			})
		})
}

// renderAgyAffinityBody 画会话保持模式选择器。
func renderAgyAffinityBody(st *SettingsState) {
	affOptions := []visualPickerOption{
		{value: string(multiaccount.AffinitySession), label: locale.T("setExtAgyAffSession"), icon: IconMagnet()},
		{value: string(multiaccount.AffinityTurn), label: locale.T("setExtAgyAffTurn"), icon: IconShuffle()},
		{value: string(multiaccount.AffinityStrict), label: locale.T("setExtAgyAffStrict"), icon: IconAnchor()},
	}
	type pickerKey struct {
		val      string
		disabled bool
	}
	ui.Column().Key("agy-affinity-control").
		Style(style.Width(style.Fill), style.Gap(Space4)).
		Children(func() {
			ui.DynamicOn(func() pickerKey {
				st.domainSignal(settingsDomainAgy).Get()
				st.mu.Lock()
				affStr := string(st.agy.routing.Affinity)
				disabled := !st.agy.routingLoaded || st.agy.routingBusy
				st.mu.Unlock()
				if affStr == "" {
					affStr = string(multiaccount.AffinitySession)
				}
				return pickerKey{val: affStr, disabled: disabled}
			}, func(k pickerKey) {
				affStr := k.val
				renderVisualPicker("picker-agy-affinity", &affStr, affOptions, k.disabled, func(val string) {
					st.updateAgyRouting(func(cfg *multiaccount.Config) {
						cfg.Affinity = multiaccount.Affinity(val)
					})
				})
			})
		})
}

// noteAgyQuotaRefresh 把登录/采纳后的额度刷新失败记录到行级错误：账号已添加但额度没拉到，
// 不能让界面只显示「尚未拉取额度」而不说明原因。
func (st *SettingsState) noteAgyQuotaRefresh(accID string, err error) {
	if err == nil {
		return
	}
	st.mu.Lock()
	if st.agy.rowErr == nil {
		st.agy.rowErr = make(map[string]string)
	}
	st.agy.rowErr[accID] = locale.T("setExtAgyQuotaFetchAfterAddErr", "err", err.Error())
	st.mu.Unlock()
}

// startBrowserLogin 封装 agy 一键登录流程及后台等待；targetID 非空时表示重新登录已有账号。
func (st *SettingsState) startBrowserLogin(targetID string) {
	client := st.agyClient()
	if client == nil {
		return
	}

	st.mu.Lock()
	if st.agy.loginBrowserBusy {
		st.mu.Unlock()
		return
	}
	st.agy.loginBrowserBusy = true
	st.agy.loginBrowserErr = ""
	ctx, cancel := context.WithCancel(context.Background())
	st.agy.loginCancel = cancel
	st.agy.loginSeq++
	seq := st.agy.loginSeq
	st.mu.Unlock()
	st.publish(settingsDomainAgy)

	go func() {
		defer cancel()
		_, err := client.AgyLogin(ctx, targetID)
		canceled := ctx.Err() != nil || errors.Is(err, context.Canceled)

		st.mu.Lock()
		if st.agy.loginSeq == seq {
			st.agy.loginBrowserBusy = false
			st.agy.loginCancel = nil
			if err != nil && !canceled {
				st.agy.loginBrowserErr = err.Error()
			} else {
				st.agy.loginBrowserErr = ""
			}
		}
		st.mu.Unlock()

		if err == nil {
			st.loadAgy(false)
			st.loadProviderRows()
			refreshCustomEndpointProviders(st, client)
		} else {
			st.publish(settingsDomainAgy)
		}
	}()
}

func agyTerminalCommand(binary string, env, args []string) string {
	quote := func(s string) string {
		return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
	}
	parts := []string{"env"}
	for _, entry := range env {
		parts = append(parts, quote(entry))
	}
	if binary == "" {
		binary = "agy"
	}
	parts = append(parts, quote(binary))
	for _, arg := range args {
		parts = append(parts, quote(arg))
	}
	return strings.Join(parts, " ")
}

// agyProviderSheetSections 返回 agy 供应商面板的分节定义：账号、调度策略、会话保持模式、
// 调度、终端登录。后四节直接复用设置树的 section，与行展开区保持同一渲染路径。
func agyProviderSheetSections(st *SettingsState) []providerSheetSection {
	return []providerSheetSection{
		{
			ID:    "sec-agy-accounts",
			Title: locale.T("setExtAgySecAccounts"),
			Render: func(st *SettingsState) {
				renderAgyRefreshQuota(st)
				renderAgyAccountsSection(st)
				renderProviderTrayQuotaRow(st, "agy")
			},
		},
		{
			ID:    "sec-agy-channel",
			Title: locale.T("setExtAgySecChannel"),
			Render: func(st *SettingsState) {
				renderSettingsSection("sec-agy-channel", locale.T("setExtAgySecChannel"), func() {
					renderAgyChannelRow(st, st.isLocked("agy-enabled"))
				})
			},
		},
		{
			ID:    "sec-agy-strategy",
			Title: locale.T("setExtAgySecStrategy"),
			Render: func(st *SettingsState) {
				renderSettingsTreeSection(st, agyStrategySection, true)
			},
		},
		{
			ID:    "sec-agy-affinity",
			Title: locale.T("setExtAgySecAffinity"),
			Render: func(st *SettingsState) {
				renderSettingsTreeSection(st, agyAffinitySection, true)
			},
		},
		{
			ID:    "sec-agy-routing",
			Title: locale.T("setExtAgySecRouting"),
			Render: func(st *SettingsState) {
				renderSettingsTreeSection(st, agyRoutingSection, true)
			},
		},
		{
			ID:    "sec-agy-advanced-login",
			Title: locale.T("setExtAgySecTerminalLogin"),
			Render: func(st *SettingsState) {
				renderSettingsTreeSection(st, agyTerminalLoginSection, true)
			},
		},
	}
}

// renderAgyProviderSheetSections 把各节整块堆叠，仅供测试与调试；生产路径走 renderProviderSheetBody。
func renderAgyProviderSheetSections(st *SettingsState) {
	st.bindUI(ui.Current())
	for _, def := range agyProviderSheetSections(st) {
		def.Render(st)
	}
}

// agyTerminalLoginSection 是终端登录（备用）分节：整块内容，按钮自己写着文案。
var agyTerminalLoginSection = settingsSection{
	ID:    "sec-agy-advanced-login",
	Title: "",
	Rows: []setting{{
		ID:       "row-agy-terminal-login",
		TitleKey: "setExtAgyTerminalLogin",
		Aliases:  []string{"终端登录（备用）", "供应商", "登录", "账号", "终端", "回调"},
		Control:  customFullWidth(renderAgyTerminalLoginBody),
	}},
}

// agyProviderIndexSections 是供应商面板里 agy 行的索引来源：面板本身用 Body 渲染，
// Sections 只为搜索与跳转提供行标题和别名，不会产生第二条渲染路径。
func agyProviderIndexSections() []settingsSection {
	return []settingsSection{agyLoginSection, agyRoutingSection, agyStrategySection, agyAffinitySection, agyTerminalLoginSection}
}

// registerAgyProviderSheetSections 在供应商面板注册之后调用，把 agy 行登记进 settingsTreeSheetDefs。
func registerAgyProviderSheetSections() {
	for i := range settingsTreeSheetDefs {
		if settingsTreeSheetDefs[i].ID == "provider" {
			settingsTreeSheetDefs[i].Sections = agyProviderIndexSections()
		}
	}
}

// renderAgyTerminalLoginBody 画终端登录块：生成命令、复制命令、采纳登录与错误原文。
func renderAgyTerminalLoginBody(st *SettingsState) {
	client := st.agyClient()
	termLoginIDMemo := ui.NewMemo(func() string {
		st.domainSignal(settingsDomainAgy).Get()
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.agy.terminalLoginID
	})
	termBusyMemo := ui.NewMemo(func() bool {
		st.domainSignal(settingsDomainAgy).Get()
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.agy.terminalLoginBusy
	})
	termErrMemo := ui.NewMemo(func() string {
		st.domainSignal(settingsDomainAgy).Get()
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.agy.terminalLoginErr
	})

	ui.Column().Key("col-agy-terminal-login").
		Style(style.Gap(Space3), style.Width(style.Fill)).
		Children(func() {
			termLoginLabel := locale.T("setExtAgyTerminalLogin")
			startTermBtn := ui.ButtonBase().Key("agy-btn-terminal-start").
				Label(termLoginLabel).
				Disabled(termBusyMemo.Get).
				Style(style.Dynamic(func() style.Attr {
					s := style.Of(style.Radius(RadiusSM), style.Padding(Space2, Space4), style.Background(ThemeHover()))
					if !termBusyMemo.Get() {
						s = style.Of(s, style.Hover(style.Background(ThemeOverlay(0.12))))
					}
					return s
				}))
			startTermBtn.OnClick(func() {
				if client == nil {
					return
				}
				id, env, args, err := client.AgyTerminalLogin()
				st.mu.Lock()
				if err != nil {
					st.agy.terminalLoginErr = err.Error()
				} else {
					st.agy.terminalLoginErr = ""
					st.agy.terminalLoginID = id
					st.agy.terminalLoginEnv = env
					st.agy.terminalLoginArgs = args
				}
				st.mu.Unlock()
				st.publish(settingsDomainAgy)
			})
			startTermBtn.Children(func() {
				ui.Text(termLoginLabel).
					Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemePrimaryText()))
			})

			ui.DynamicOn(termLoginIDMemo.Get, func(terminalLoginID string) {
				if terminalLoginID == "" {
					return
				}
				st.mu.Lock()
				terminalLoginEnv := append([]string(nil), st.agy.terminalLoginEnv...)
				terminalLoginArgs := append([]string(nil), st.agy.terminalLoginArgs...)
				st.cfgMu.Lock()
				terminalBinary := st.cfg.Providers.Agy.Bin
				st.cfgMu.Unlock()
				st.mu.Unlock()

				fullCmd := agyTerminalCommand(terminalBinary, terminalLoginEnv, terminalLoginArgs)

				ui.Column().Key("col-agy-terminal-cmd-box").
					Style(style.Gap(Space2)).
					Children(func() {
						ui.Text(fullCmd).
							Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))

						ui.Row().Key("row-agy-terminal-adopt").
							Style(style.Align(style.Center), style.Gap(Space3)).
							Children(func() {
								renderAgyCopyButton(st, "terminal-cmd", fullCmd, locale.T("setExtCopyCommand"))

								completeLoginLabel := locale.T("setExtAgyCompleteLogin")
								adoptBtn := ui.ButtonBase().Key("agy-btn-terminal-adopt").
									Label(completeLoginLabel).
									Disabled(termBusyMemo.Get).
									Style(style.Dynamic(func() style.Attr {
										s := style.Of(style.Radius(RadiusSM), style.Padding(Space2, Space4), style.Background(ThemeAccent().Alpha(0.12)))
										if !termBusyMemo.Get() {
											s = style.Of(s, style.Hover(style.Background(ThemeAccent().Alpha(0.20))))
										}
										return s
									}))
								adoptBtn.OnClick(func() {
									if termBusyMemo.Peek() || client == nil {
										return
									}
									st.mu.Lock()
									st.agy.terminalLoginBusy = true
									st.mu.Unlock()
									st.publish(settingsDomainAgy)

									go func(tid string) {
										acc, err := client.AgyAdoptTerminalLogin(context.Background(), tid)
										st.mu.Lock()
										st.agy.terminalLoginBusy = false
										if err != nil {
											st.agy.terminalLoginErr = err.Error()
										} else {
											st.agy.terminalLoginErr = ""
											st.agy.terminalLoginID = ""
											st.agy.terminalLoginEnv = nil
											st.agy.terminalLoginArgs = nil
										}
										st.mu.Unlock()
										st.publish(settingsDomainAgy)

										if err == nil {
											st.noteAgyQuotaRefresh(acc.ID, client.AgyRefreshQuota(context.Background(), acc.ID))
											st.loadAgy(false)
											st.loadProviderRows()
											refreshCustomEndpointProviders(st, client)
										}
									}(terminalLoginID)
								})
								adoptBtn.Children(func() {
									ui.Text(completeLoginLabel).
										Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeAccent()))
								})

								ui.Show(termBusyMemo.Get, func() {
									ui.Text(locale.T("setExtAgyVerifyingLogin")).
										Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
								})
							})
					})
			})

			ui.Show(func() bool { return termErrMemo.Get() != "" }, func() {
				ui.Text(termErrMemo.Get).
					Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()))
			})
		})
}
