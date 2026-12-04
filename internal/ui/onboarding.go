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
	go func() {
		node, npm := probeOnboardingPrerequisites()
		u.mu.Lock()
		if u.generation == generation {
			u.nodeOK, u.npmOK, u.probing = node, npm, false
		}
		u.mu.Unlock()
		s.invalidate()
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
	openSettingsWindow(s, page)
	st = currentSettingsWindowState()
	if st == nil {
		u.mu.Lock()
		u.suspendedForSettings = false
		u.mu.Unlock()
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
func onboardingProviderRow(s *chatState, st *SettingsState, id string, index int) {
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
	row := ui.Column().Key("onboarding-provider-" + id).Style(ui.Style{Width: style.Fill, Gap: Space1, Padding: style.Pad(Space3), Radius: RadiusMD, Background: ThemeSurfaceCard()})
	onboardingEntry(row, index)
	row.Children(func() {
		ui.Row().Style(ui.Style{Width: style.Fill, Gap: Space3, Align: style.Center}).Children(func() {
			renderProviderRowIcon(id, IconMD)
			ui.Text(providerDisplayName(id)).Style(ui.Style{FontSize: uiFont(TypeBody), Grow: 1})
			onboardingBadge("onboarding-status-"+id, status.Summary, onboardingStatusTone(status, missing))
			if !status.Ready {
				action, label := "settings", locale.T("miscOnboardingOpenSettings")
				if missing {
					action, label = "install", locale.T("miscOnboardingInstall")
				} else if id == "agy" && !isChecking && !isDetectFailed {
					action, label = "login", locale.T("miscOnboardingSignIn")
				}
				Button(ButtonOpts{Key: "onboarding-action-" + id, Text: label, Variant: ButtonSecondary, Size: ControlSM, Disabled: st == nil || (action == "install" && onboardingInstallDisabled(id, node, npm, probing)), OnClick: func() {
					if action == "settings" {
						onboardingSuspend(s, "providers", false)
					} else {
						launchProviderTerminalAction(st, id, action)
					}
				}})
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if msg != "" {
			ui.Text(msg).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if missing && onboardingNeedsNode(id) && !probing && (!node || !npm) {
			ui.Text(locale.T("miscOnboardingNeedNode")).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeWarning()})
		}
	})
}

// onboardingMagpieRow 渲染引导列表中的 Magpie 就绪状态行。
func onboardingMagpieRow(s *chatState, st *SettingsState, index int) {
	status, connected := onboardingMagpieStatus(st)
	row := ui.Column().Key("onboarding-magpie-row").Style(ui.Style{Width: style.Fill, Gap: Space1, Padding: style.Pad(Space3), Radius: RadiusMD, Background: ThemeSurfaceCard()})
	onboardingEntry(row, index)
	row.Children(func() {
		ui.Row().Style(ui.Style{Width: style.Fill, Gap: Space3, Align: style.Center}).Children(func() {
			ui.Icon(IconNetwork()).Style(ui.Style{Width: style.Px(IconMD), Height: style.Px(IconMD), TextColor: ThemeSecondaryText()})
			ui.Text("Magpie").Style(ui.Style{FontSize: uiFont(TypeBody), Grow: 1})
			tone := onboardingStatusTone(providerRowStatus{Ready: connected, Summary: status}, status == locale.T("miscOnboardingDisconnected"))
			onboardingBadge("onboarding-magpie-status", status, tone)
			if !connected {
				Button(ButtonOpts{
					Key:      "onboarding-action-magpie",
					Text:     locale.T("miscOnboardingOpenSettings"),
					Variant:  ButtonSecondary,
					Size:     ControlSM,
					Disabled: st == nil,
					OnClick:  func() { onboardingSuspend(s, "magpie", true) },
				})
			}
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
	c := ui.Current()
	if s == nil {
		return
	}
	st := getChatSettings(s)
	if !onboardingResume(s, st) {
		return
	}
	u := onboardingState(s)
	u.mu.Lock()
	saveError := u.saveError
	u.mu.Unlock()
	open := true
	width, height := c.Size()
	width = min(float32(640), max(float32(0), width-32))
	height = max(float32(0), height-32)
	// TODO(mygo 1.0): ui.DialogBase takes a signal in 1.0, not a pointer: keep open in a *ui.Signal and pass it
	ui.DialogBase(&open, func(backdrop, panel ui.Element) {
		backdrop.Background(style.Color{}.Alpha(ScrimOpacity))
		panel.MaxWidth(width).MaxHeight(height)
		card := applyElevation(ui.Column().Key("onboarding-card").Label(locale.T("miscOnboardingCardLabel")).Style(ui.Style{Width: style.Px(width), MaxHeight: style.Px(height), Radius: RadiusLG, Background: ThemeWindowBg(), BorderWidth: Hairline, BorderColor: ThemeBorder(), Overflow: style.Clip}), ElevDialog)
		u.mu.Lock()
		animateOpen := u.animateOpen
		u.animateOpen = false
		u.mu.Unlock()
		if animateOpen && !reduceMotion() {
			// TODO(mygo 1.0): .Jump is not in 1.0: see docs/ui/migration.md
			card.Jump("onboarding-open", 0)
		}
		pop := float32(1)
		if reduceMotion() {
			card.Jump("onboarding-open", 1)
		} else {
			// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
			pop = card.AnimateTo("onboarding-open", 1, springSnappy)
		}
		// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
		card.Scale(0.96+0.04*pop, 0.96+0.04*pop).Opacity(pop)
		panel.Children(func() {
			card.Children(func() {
				ui.Row().Key("onboarding-header").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space4, Space5, 0, Space5), Align: style.Center, Justify: style.End}).Children(func() {
					IconButton(IconButtonProps{Key: "onboarding-close", Icon: IconX(), Label: locale.T("commonClose"), Variant: ButtonGhost, OnClick: func() { closeOnboarding(s, true) }})
				})
				ui.ScrollView().Key("onboarding-scroll").Style(ui.Style{Grow: 1, Padding: style.Pad(Space4, Space5)}).Children(func() {
					ui.Column().Key("onboarding-body").Style(ui.Style{Width: style.Fill, Gap: Space4}).Children(func() {
						renderOnboardingHero()
						ui.Text(locale.T("miscOnboardingWelcome")).Style(ui.Style{FontSize: uiFont(TypePageTitle), TextColor: ThemePrimaryText()})
						ui.Column().Key("onboarding-list").Style(ui.Style{Width: style.Fill, Gap: Space2}).Children(func() {
							onboardingProviderRow(s, st, "claude", 0)
							onboardingProviderRow(s, st, "codex", 1)
							onboardingProviderRow(s, st, "agy", 2)
							onboardingMagpieRow(s, st, 3)
						})
					})
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if saveError != "" {
					ui.Text(saveError).Style(ui.Style{Padding: style.Pad(0, Space5, Space2, Space5), FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
				}
				readyCount := onboardingReadyCount(st)
				ui.Row().Key("onboarding-footer").Style(ui.Style{Width: style.Fill, Gap: Space2, Padding: style.Pad(Space3, Space5, Space5, Space5), Align: style.Center}).Children(func() {
					ui.Box().Style(ui.Style{Grow: 1})
					ui.Text(locale.T("miscOnboardingReadyCount", "count", readyCount)).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
					onboardingButton("onboarding-start", locale.T("miscOnboardingGetStarted"), true, func() { closeOnboarding(s, true) })
				})
			})
		})
	})
	if !open {
		closeOnboarding(s, true)
	}
}
