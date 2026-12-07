package mcodeui

import (
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// onboardingUI 保存新手引导所需的状态。
type onboardingUI struct {
	mu                     sync.Mutex
	open                   bool
	suspendedForSettings   bool
	nodeOK, npmOK, probing bool
	lastRefresh            time.Time
	saveError              string
	generation             uint64
	animateOpen            bool
}

var onboardingStates = struct {
	sync.Mutex
	states map[*chatState]*onboardingUI
}{states: make(map[*chatState]*onboardingUI)}
var onboardingComplete = CompleteOnboarding

func (s *chatState) publishOnboarding() { s.publishRevision(&s.onboardingPub) }

// onboardingState 处理新手引导中的对应流程。
func onboardingState(s *chatState) *onboardingUI {
	onboardingStates.Lock()
	defer onboardingStates.Unlock()
	if onboardingStates.states[s] == nil {
		onboardingStates.states[s] = &onboardingUI{}
	}
	return onboardingStates.states[s]
}

// openOnboarding 处理新手引导中的对应流程。
func openOnboarding(s *chatState) {
	if s == nil {
		return
	}
	u := onboardingState(s)
	u.mu.Lock()
	u.open = true
	u.suspendedForSettings, u.saveError, u.animateOpen = false, "", true
	u.mu.Unlock()
	refreshOnboarding(s)
}

// closeOnboarding 处理新手引导中的对应流程。
func closeOnboarding(s *chatState, complete bool) {
	if s == nil {
		return
	}
	u := onboardingState(s)
	if complete {
		if err := onboardingComplete(); err != nil {
			u.mu.Lock()
			u.saveError = locale.T("miscOnboardingSaveErr")
			u.mu.Unlock()
			s.publishOnboarding()
			s.invalidate()
			return
		}
	}
	u.mu.Lock()
	u.open = false
	u.suspendedForSettings = false
	u.mu.Unlock()
	onboardingStates.Lock()
	delete(onboardingStates.states, s)
	onboardingStates.Unlock()
	s.publishOnboarding()
	s.invalidate()
}

// refreshOnboarding 处理新手引导中的对应流程。
func refreshOnboarding(s *chatState) {
	st := getChatSettings(s)
	if st != nil {
		st.loadProviderRows()
		st.loadAgy(false)
		loadCustomEndpoints(st)
		magpieLoadFor(st, "pi")()
	}
	u := onboardingState(s)
	u.mu.Lock()
	u.generation++
	generation := u.generation
	u.probing = true
	u.lastRefresh = time.Now()
	u.mu.Unlock()
	s.publishOnboarding()
	go func() {
		node, npm := probeOnboardingPrerequisites()
		u.mu.Lock()
		current := u.generation == generation
		if current {
			u.nodeOK, u.npmOK, u.probing = node, npm, false
		}
		u.mu.Unlock()
		if current {
			s.publishOnboarding()
			s.invalidate()
		}
	}()
	s.invalidate()
}

// onboardingSuspend 处理新手引导中的对应流程。
func onboardingSuspend(s *chatState, page string, gateway bool) {
	st := getChatSettings(s)
	if st == nil {
		return
	}
	u := onboardingState(s)
	u.mu.Lock()
	u.suspendedForSettings = true
	u.mu.Unlock()
	s.publishOnboarding()
	openSettingsWindow(s, page)
	st = currentSettingsWindowState()
	if st == nil {
		u.mu.Lock()
		u.suspendedForSettings = false
		u.mu.Unlock()
		s.publishOnboarding()
		return
	}
	if gateway && st != nil {
		gateways, _ := magpieGateways(st)
		if len(gateways) > 0 {
			openMagpieGatewaySheet(st, gateways[0].ID)
		}
	}
}

// onboardingResume 处理新手引导中的对应流程。
func onboardingResume(s *chatState, st *SettingsState) bool {
	onboardingStates.Lock()
	u := onboardingStates.states[s]
	onboardingStates.Unlock()
	if u == nil {
		return false
	}
	settingsOpen := st != nil && st.IsOpen()
	u.mu.Lock()
	resume := u.open && u.suspendedForSettings && !settingsOpen
	if resume {
		u.suspendedForSettings = false
	}
	visible := u.open && !u.suspendedForSettings
	u.mu.Unlock()
	if resume {
		refreshOnboarding(s)
	}
	return visible && !settingsOpen
}

// onboardingInstallDisabled 处理新手引导中的对应流程。
func onboardingInstallDisabled(id string, node, npm, probing bool) bool {
	return onboardingNeedsNode(id) && (probing || !node || !npm)
}

// onboardingMagpieStatus 处理新手引导中的对应流程。
func onboardingMagpieStatus(st *SettingsState) (string, bool) {
	if st == nil {
		return locale.T("miscOnboardingChecking"), false
	}
	st.mu.Lock()
	endpointsLoading := st.endpoints.loading
	endpointsErr := st.endpoints.err
	piLoading := st.piMagpie.loading
	piErr := st.piMagpie.err
	st.mu.Unlock()
	if (!endpointsLoading && endpointsErr != "") || (!piLoading && piErr != "") {
		return locale.T("miscOnboardingConnFailed"), false
	}
	connected, known := magpieConnected(st)
	if connected {
		return locale.T("miscOnboardingConnected"), true
	}
	if !known {
		return locale.T("miscOnboardingChecking"), false
	}
	gateways, _ := magpieGateways(st)
	for _, gateway := range gateways {
		if gateway.Enabled && !gateway.HasAPIKey {
			return locale.T("miscOnboardingMissingAPIKey"), false
		}
	}
	return locale.T("miscOnboardingDisconnected"), false
}

// onboardingProviderStatus 处理新手引导中的对应流程。
func onboardingProviderStatus(st *SettingsState, id string) providerRowStatus {
	if st == nil {
		return providerRowStatus{Summary: locale.T("miscOnboardingChecking")}
	}
	st.mu.Lock()
	loaded := st.providerRows.loaded
	loading := st.providerRows.loading
	loadErr := st.providerRows.loadErr
	st.mu.Unlock()
	if loading {
		return providerRowStatus{Summary: locale.T("miscOnboardingChecking")}
	}
	if loadErr != "" {
		return providerRowStatus{Summary: locale.T("miscOnboardingDetectFailed")}
	}
	if !loaded {
		return providerRowStatus{Summary: locale.T("miscOnboardingChecking")}
	}
	return providerStatusFor(st, id)
}

// onboardingStatusTone 按就绪状态返回药丸色调：就绪绿、未安装灰、失败红、其余（需要登录或检查中）琥珀。
func onboardingStatusTone(status providerRowStatus, missing bool) Tone {
	if status.Ready {
		return ToneSuccess
	}
	if status.Summary == locale.T("miscOnboardingDetectFailed") || status.Summary == locale.T("miscOnboardingConnFailed") {
		return ToneDanger
	}
	if missing {
		return ToneNeutral
	}
	return ToneWarning
}

// onboardingProviderRow 处理新手引导中的对应流程。
func onboardingProviderRow(s *chatState, readSettings func() *SettingsState, id string, index int) {
	onboardingSig := s.revisionSignal(&s.onboardingPub)
	row := ui.Column().Key("onboarding-provider-" + id).
		Style(onboardingEntryStyle(style.Of(style.Width(style.Fill), style.Gap(Space1), style.Padding(Space3), style.Radius(RadiusMD), style.Background(style.Palette.Surface)), index))
	readRow := func() (*SettingsState, providerRowStatus, bool, bool, bool, bool, bool, bool, string) {
		_ = onboardingSig.Get()
		st := readSettings()
		status := onboardingProviderStatus(st, id)
		isChecking := status.Summary == locale.T("miscOnboardingChecking") || status.Summary == locale.T("setExtChecking")
		isDetectFailed := status.Summary == locale.T("miscOnboardingDetectFailed")
		missing := !isChecking && !isDetectFailed && st != nil && providerRowNotInstalled(st, id)
		u := onboardingState(s)
		u.mu.Lock()
		node, npm, probing := u.nodeOK, u.npmOK, u.probing
		u.mu.Unlock()
		msg := ""
		if st != nil {
			st.mu.Lock()
			msg = st.providerRows.updateMsg[id]
			st.mu.Unlock()
		}
		return st, status, isChecking, isDetectFailed, missing, node, npm, probing, msg
	}
	row.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Center)).Children(func() {
			renderProviderRowIcon(id, IconMD)
			ui.Text(providerDisplayName(id)).Style(style.FontSize(uiFontBind(TypeBody)), style.Grow(1))
			ui.Dynamic(func() {
				st, status, isChecking, isDetectFailed, missing, node, npm, probing, _ := readRow()
				onboardingBadge("onboarding-status-"+id, status.Summary, onboardingStatusTone(status, missing))
				if !status.Ready {
					action, label := "settings", locale.T("miscOnboardingOpenSettings")
					if missing {
						action, label = "install", locale.T("miscOnboardingInstall")
					} else if id == "agy" && !isChecking && !isDetectFailed {
						action, label = "login", locale.T("miscOnboardingSignIn")
					}
					Button(ButtonOpts{
						Key:     "onboarding-action-" + id,
						Text:    label,
						Variant: ButtonSecondary,
						Size:    ControlSM,
						Disabled: func() bool {
							return st == nil || (action == "install" && onboardingInstallDisabled(id, node, npm, probing))
						},
						OnClick: func() {
							if action == "settings" {
								onboardingSuspend(s, "providers", false)
							} else {
								launchProviderTerminalAction(st, id, action)
							}
						},
					})
				}
			})
		})
		ui.Dynamic(func() {
			_, _, _, _, missing, node, npm, probing, msg := readRow()
			if msg != "" {
				ui.Text(msg).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger))
			}
			if missing && onboardingNeedsNode(id) && !probing && (!node || !npm) {
				ui.Text(locale.T("miscOnboardingNeedNode")).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Warning))
			}
		})
	})
}

// onboardingMagpieRow 渲染引导列表中的 Magpie 就绪状态行。
func onboardingMagpieRow(s *chatState, readSettings func() *SettingsState, index int) {
	row := ui.Column().Key("onboarding-magpie-row").
		Style(onboardingEntryStyle(style.Of(style.Width(style.Fill), style.Gap(Space1), style.Padding(Space3), style.Radius(RadiusMD), style.Background(style.Palette.Surface)), index))
	row.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Center)).Children(func() {
			ui.Icon(IconNetwork()).Style(style.Width(IconMD), style.Height(IconMD), style.TextColor(style.Palette.TextMuted))
			ui.Text("Magpie").Style(style.FontSize(uiFontBind(TypeBody)), style.Grow(1))
			ui.Dynamic(func() {
				st := readSettings()
				status, connected := onboardingMagpieStatus(st)
				tone := onboardingStatusTone(providerRowStatus{Ready: connected, Summary: status}, status == locale.T("miscOnboardingDisconnected"))
				onboardingBadge("onboarding-magpie-status", status, tone)
				if !connected {
					Button(ButtonOpts{
						Key:      "onboarding-action-magpie",
						Text:     locale.T("miscOnboardingOpenSettings"),
						Variant:  ButtonSecondary,
						Size:     ControlSM,
						Disabled: func() bool { return readSettings() == nil },
						OnClick:  func() { onboardingSuspend(s, "magpie", true) },
					})
				}
			})
		})
	})
}

// onboardingReadyCount 统计 claude、codex、agy 与 Magpie 中已就绪的项数。
func onboardingReadyCount(st *SettingsState) int {
	count := 0
	for _, id := range []string{"claude", "codex", "agy"} {
		if onboardingProviderStatus(st, id).Ready {
			count++
		}
	}
	if _, connected := onboardingMagpieStatus(st); connected {
		count++
	}
	return count
}

// onboardingButton 处理新手引导中的对应流程。
func onboardingButton(key, text string, primary bool, fn func()) {
	variant := ButtonSecondary
	if primary {
		variant = ButtonPrimary
	}
	Button(ButtonOpts{Key: key, Text: text, Variant: variant, OnClick: fn})
}

// renderOnboardingDialog 处理新手引导中的对应流程。
func renderOnboardingDialog(s *chatState) {
	if s == nil {
		return
	}
	s.bindUIContext(ui.Current())
	onboardingSig := s.revisionSignal(&s.onboardingPub)
	settingsSig := sidebarSettingsSignal(s)
	readSettings := func() *SettingsState {
		_ = settingsSig.Get()
		return getChatSettings(s)
	}
	openSig := ui.NewSignal(onboardingResume(s, getChatSettings(s)))
	ui.Watch(func() [2]uint64 {
		return [2]uint64{onboardingSig.Get(), settingsSig.Get()}
	}, func(_, _ [2]uint64) {
		on := onboardingResume(s, getChatSettings(s))
		if openSig.Peek() != on {
			openSig.Set(on)
		}
	})
	ui.Watch(openSig.Get, func(on, prev bool) {
		if prev && !on && onboardingResume(s, getChatSettings(s)) {
			closeOnboarding(s, true)
		}
	})

	winSize := ui.Current().Size()
	ui.DialogBase(openSig, func(backdrop, panel ui.Element) {
		backdrop.Style(
			style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
			style.Align(style.Center), style.Justify(style.Center), style.Background(style.RGBA(0, 0, 0, ScrimOpacity)),
		)
		panel.Style(
			style.MaxWidth(func() float32 { return min(float32(640), max(float32(0), winSize.Get().Width-32)) }),
			style.MaxHeight(func() float32 { return max(float32(0), winSize.Get().Height-32) }),
		)

		u := onboardingState(s)
		u.mu.Lock()
		animateOpen := u.animateOpen
		u.animateOpen = false
		u.mu.Unlock()
		var pop *ui.Animated
		if animateOpen && !reduceMotionPeek() {
			pop = ui.NewAnimated(0, springSnappy)
			ui.Watch(func() bool { return true }, func(on, _ bool) {
				if on {
					pop.Set(1)
				}
			})
		} else {
			pop = ui.NewAnimated(1, springSnappy)
		}

		card := ui.Column().Key("onboarding-card").Label(locale.T("miscOnboardingCardLabel")).
			Style(
				style.Width(func() float32 { return min(float32(640), max(float32(0), winSize.Get().Width-32)) }),
				style.MaxHeight(func() float32 { return max(float32(0), winSize.Get().Height-32) }),
				style.Radius(RadiusLG),
				style.Background(style.Palette.Background),
				style.BorderWidth(Hairline),
				style.BorderColor(style.Palette.Border),
				style.Overflow(style.Clip),
				ui.LiveOpacity(pop),
				style.Scale(func() float32 { return 0.96 + 0.04*pop.Get() }),
				elevationShadowAttr(ElevDialog),
			)
		panel.Children(func() {
			card.Children(func() {
				ui.Row().Key("onboarding-header").Style(style.Width(style.Fill), style.Padding(Space4, Space5, 0, Space5), style.Align(style.Center), style.Justify(style.End)).Children(func() {
					IconButton(IconButtonProps{Key: "onboarding-close", Icon: IconX(), Label: locale.T("commonClose"), Variant: ButtonGhost, OnClick: func() { closeOnboarding(s, true) }})
				})
				ui.ScrollView().Key("onboarding-scroll").Style(style.Grow(1), style.Padding(Space4, Space5)).Children(func() {
					ui.Column().Key("onboarding-body").Style(style.Width(style.Fill), style.Gap(Space4)).Children(func() {
						renderOnboardingHero()
						ui.Text(locale.T("miscOnboardingWelcome")).Style(style.FontSize(uiFontBind(TypePageTitle)), style.TextColor(style.Palette.Text))
						ui.Column().Key("onboarding-list").Style(style.Width(style.Fill), style.Gap(Space2)).Children(func() {
							onboardingProviderRow(s, readSettings, "claude", 0)
							onboardingProviderRow(s, readSettings, "codex", 1)
							onboardingProviderRow(s, readSettings, "agy", 2)
							onboardingMagpieRow(s, readSettings, 3)
						})
					})
				})
				saveError := ui.NewMemo(func() string {
					_ = onboardingSig.Get()
					u.mu.Lock()
					defer u.mu.Unlock()
					return u.saveError
				})
				ui.Show(func() bool { return saveError.Get() != "" }, func() {
					ui.Text(saveError.Get).Style(style.Padding(0, Space5, Space2, Space5), style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger))
				})
				ui.Row().Key("onboarding-footer").Style(style.Width(style.Fill), style.Gap(Space2), style.Padding(Space3, Space5, Space5, Space5), style.Align(style.Center)).Children(func() {
					ui.Box().Style(style.Grow(1))
					ui.Text(func() string {
						readyCount := onboardingReadyCount(readSettings())
						return locale.T("miscOnboardingReadyCount", "count", readyCount)
					}).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
					onboardingButton("onboarding-start", locale.T("miscOnboardingGetStarted"), true, func() { closeOnboarding(s, true) })
				})
			})
		})
	})
}
