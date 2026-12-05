package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSettingsDomainSignals(t *testing.T) {
	var zero SettingsState
	zero.domainSignal(settingsDomainShell)
	zero.publish(settingsDomainProviders)

	var shellBuilds int
	var st SettingsState
	tt := ui.NewTester(func() {
		st.bindUI(ui.Current())
		ui.Dynamic(func() {
			st.domainSignal(settingsDomainShell).Get()
			shellBuilds++
		})
	}, 400, 300)
	tt.Frame()
	before := shellBuilds
	done := make(chan struct{})
	go func() {
		defer close(done)
		st.publish(settingsDomainProviders)
	}()
	<-done
	tt.Frame()
	if shellBuilds != before {
		t.Fatalf("provider publish rebuilt shell subscriber: before=%d after=%d", before, shellBuilds)
	}
	var cfgUpdates int
	tt2 := ui.NewTester(func() {
		st.bindUI(ui.Current())
		ui.Dynamic(func() {
			st.domainSignal(settingsDomainCfg).Get()
			cfgUpdates++
		})
	}, 400, 300)
	tt2.Frame()
	before = cfgUpdates
	st.invalidate()
	tt2.Frame()
	if cfgUpdates <= before {
		t.Fatalf("legacy invalidate did not update cfg subscriber: before=%d after=%d", before, cfgUpdates)
	}
}

func TestSettingsPublishDefersDomainsAndDependentsToUI(t *testing.T) {
	chat := newChatState(NewFakeClient())
	st := NewSettingsState(settingsTestDir(t), nil, chat)
	var builds int
	tt := ui.NewTester(func() {
		st.bindUI(ui.Current())
		ui.Dynamic(func() {
			st.domainSignal(settingsDomainProviders).Get()
			st.domainSignal(settingsDomainCfg).Get()
			sidebarSettingsSignal(chat).Get()
			builds++
		})
	}, 400, 300)
	tt.Frame()

	beforeBuilds := builds
	beforeProv := st.domainSignal(settingsDomainProviders).Peek()
	beforeCfg := st.domainSignal(settingsDomainCfg).Peek()
	beforeSidebar := sidebarSettingsSignal(chat).Peek()

	done := make(chan struct{})
	go func() {
		defer close(done)
		st.publish(settingsDomainProviders, settingsDomainCfg)
		st.publish(settingsDomainProviders, settingsDomainCfg)
	}()
	<-done

	if got := st.domainSignal(settingsDomainProviders).Peek(); got != beforeProv {
		t.Fatalf("providers signal updated off UI thread: got=%d want=%d", got, beforeProv)
	}
	if got := st.domainSignal(settingsDomainCfg).Peek(); got != beforeCfg {
		t.Fatalf("cfg signal updated off UI thread: got=%d want=%d", got, beforeCfg)
	}
	if got := sidebarSettingsSignal(chat).Peek(); got != beforeSidebar {
		t.Fatalf("dependent sidebar signal updated off UI thread: got=%d want=%d", got, beforeSidebar)
	}

	tt.Frame()
	if got := st.domainSignal(settingsDomainProviders).Peek(); got != beforeProv+2 {
		t.Fatalf("providers signal after Frame = %d, want %d", got, beforeProv+2)
	}
	if got := st.domainSignal(settingsDomainCfg).Peek(); got != beforeCfg+2 {
		t.Fatalf("cfg signal after Frame = %d, want %d", got, beforeCfg+2)
	}
	if got := sidebarSettingsSignal(chat).Peek(); got <= beforeSidebar {
		t.Fatalf("dependent sidebar signal did not advance after Frame: before=%d after=%d", beforeSidebar, got)
	}
	if builds <= beforeBuilds {
		t.Fatalf("subscriber did not rebuild after Frame: before=%d after=%d", beforeBuilds, builds)
	}
}

func TestProviderSheetViewsBindUIContext(t *testing.T) {
	newState := func() *SettingsState {
		st := NewSettingsState(settingsTestDir(t), nil, newChatState(NewFakeClient()))
		st.presets.loaded = true
		st.endpoints.loaded = true
		st.providerRows.loaded = true
		st.presets.items = []ProviderSetting{{ID: "deepseek", Name: "DeepSeek", Kind: "api"}}
		st.endpoints.endpoints = []CustomEndpoint{{ID: "ep-1", Name: "端点", BaseURL: "https://example.com/v1"}}
		return st
	}

	// cliProviderSheetSections 在视图外只读取分节定义时不得 panic，也不绑定上下文。
	outside := newState()
	defs := cliProviderSheetSections(outside, "claude", nil)
	if len(defs) == 0 {
		t.Fatal("cliProviderSheetSections returned no sections")
	}
	outside.uiContextMu.Lock()
	outsideCtx := outside.uiContext
	outside.uiContextMu.Unlock()
	if outsideCtx != nil {
		t.Fatal("cliProviderSheetSections bound UI context outside view")
	}

	cases := []struct {
		name   string
		render func(*SettingsState)
	}{
		{
			name: "apiProviderSheetSections",
			render: func(st *SettingsState) {
				renderAPIProviderSheetSections(st, "custom", "ep-1")
			},
		},
		{
			name: "apiProviderSheetFooter",
			render: func(st *SettingsState) {
				renderAPIProviderSheetFooter(st, "custom", "ep-1")
			},
		},
		{
			name: "providerAddSheetBody",
			render: func(st *SettingsState) {
				renderProviderAddSheetBody(st, nil)
			},
		},
		{
			name: "providerAddSheetFooter",
			render: func(st *SettingsState) {
				renderProviderAddSheetFooter(st)
			},
		},
		{
			name: "pageCustomEndpoints",
			render: func(st *SettingsState) {
				renderPageCustomEndpoints(st)
			},
		},
		{
			name: "providersCard",
			render: func(st *SettingsState) {
				renderProvidersCard(st, nil)
			},
		},
		{
			name: "cliProviderSheetSections",
			render: func(st *SettingsState) {
				for _, def := range cliProviderSheetSections(st, "claude", nil) {
					def.Render(st)
				}
			},
		},
		{
			name: "providerCLIExpanded",
			render: func(st *SettingsState) {
				renderProviderCLIExpanded(st, "copilot", false, false)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := newState()
			tt := ui.NewTester(func() {
				tc.render(st)
			}, 1000, 1200)
			tt.Frame()
			st.uiContextMu.Lock()
			ctx := st.uiContext
			st.uiContextMu.Unlock()
			if ctx == nil {
				t.Fatalf("%s did not bind UI context", tc.name)
			}
		})
	}
}
