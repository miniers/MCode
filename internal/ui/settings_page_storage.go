package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/locale"
)

const settingsStorageHeadlineFont float32 = 24

type storageCategoryDef struct {
	cat      StorageCategory
	titleKey string
}

var storageCategories = []storageCategoryDef{
	{cat: StorageCategoryDeletedSessions, titleKey: "setExtStorageCatSessions"},
	{cat: StorageCategoryOrphanPatches, titleKey: "setExtStorageCatPatches"},
	{cat: StorageCategoryOldBackups, titleKey: "setExtStorageCatBackups"},
	{cat: StorageCategoryOldLogs, titleKey: "setExtStorageCatLogs"},
}

func (d storageCategoryDef) title() string {
	switch d.cat {
	case StorageCategoryDeletedSessions:
		return locale.T("setExtStorageCatSessions")
	case StorageCategoryOrphanPatches:
		return locale.T("setExtStorageCatPatches")
	case StorageCategoryOldBackups:
		return locale.T("setExtStorageCatBackups")
	case StorageCategoryOldLogs:
		return locale.T("setExtStorageCatLogs")
	default:
		return locale.T(d.titleKey)
	}
}

type storagePageState struct {
	gen         uint64
	loaded      bool
	scanning    bool
	attempted   bool
	scanErr     string
	report      StorageReport
	selected    map[StorageCategory]bool
	expanded    map[StorageCategory]bool
	cleaning    bool
	cleanErr    string
	confirmOpen bool
}

type storageGroupView struct {
	def   storageCategoryDef
	items []StorageItem
	bytes int64
}

type storagePageSnapshot struct {
	loaded      bool
	scanning    bool
	scanErr     string
	report      StorageReport
	selected    map[StorageCategory]bool
	expanded    map[StorageCategory]bool
	cleaning    bool
	cleanErr    string
	confirmOpen bool
}

var storageCleanupSection = settingsSection{
	ID:       "storage.cleanup",
	Title:    "存储清理",
	TitleKey: "setExtStorageCleanupSection",
	Rows: []setting{{
		ID:      "row-storage-cleanup",
		Control: customFullWidth(renderStorageCleanupSection),
	}},
}

var pageStorage = settingsPage{
	ID:    "storage",
	Title: "存储",
	Icon:  IconArchive(),
	Keywords: []string{
		"存储", "清理", "空间", "storage", "cleanup",
		"trash", "废纸篓", "日志", "补丁", "会话残留",
	},
	Sections: []settingsSection{storageCleanupSection},
}

func storageStateLocked(st *SettingsState) *storagePageState {
	if st.storagePage == nil {
		st.storagePage = &storagePageState{}
	}
	return st.storagePage
}

func resetStoragePageForEntryLocked(st *SettingsState) {
	ps := storageStateLocked(st)
	ps.gen++
	ps.loaded = false
	ps.scanning = false
	ps.attempted = false
	ps.scanErr = ""
	ps.cleaning = false
	ps.cleanErr = ""
	ps.confirmOpen = false
}

func snapshotStoragePage(st *SettingsState) storagePageSnapshot {
	st.mu.Lock()
	defer st.mu.Unlock()
	ps := storageStateLocked(st)
	selected := make(map[StorageCategory]bool, len(ps.selected))
	for k, v := range ps.selected {
		selected[k] = v
	}
	expanded := make(map[StorageCategory]bool, len(ps.expanded))
	for k, v := range ps.expanded {
		expanded[k] = v
	}
	items := append([]StorageItem(nil), ps.report.Items...)
	return storagePageSnapshot{
		loaded:      ps.loaded,
		scanning:    ps.scanning,
		scanErr:     ps.scanErr,
		report:      StorageReport{TotalBytes: ps.report.TotalBytes, Items: items},
		selected:    selected,
		expanded:    expanded,
		cleaning:    ps.cleaning,
		cleanErr:    ps.cleanErr,
		confirmOpen: ps.confirmOpen,
	}
}

func setStorageCategorySelected(st *SettingsState, cat StorageCategory, checked bool) {
	st.mu.Lock()
	ps := storageStateLocked(st)
	if ps.selected == nil {
		ps.selected = make(map[StorageCategory]bool)
	}
	ps.selected[cat] = checked
	st.mu.Unlock()
	st.invalidate()
}

func toggleStorageCategoryExpanded(st *SettingsState, cat StorageCategory) {
	st.mu.Lock()
	ps := storageStateLocked(st)
	if ps.expanded == nil {
		ps.expanded = make(map[StorageCategory]bool)
	}
	ps.expanded[cat] = !ps.expanded[cat]
	st.mu.Unlock()
	st.invalidate()
}

func openStorageConfirm(st *SettingsState) {
	st.mu.Lock()
	ps := storageStateLocked(st)
	ps.confirmOpen = true
	st.mu.Unlock()
	st.invalidate()
}

func closeStorageConfirm(st *SettingsState) {
	st.mu.Lock()
	if st.storagePage != nil {
		st.storagePage.confirmOpen = false
	}
	st.mu.Unlock()
	st.invalidate()
}

func groupStorageItems(items []StorageItem) []storageGroupView {
	byCat := make(map[StorageCategory][]StorageItem, len(storageCategories))
	bytesByCat := make(map[StorageCategory]int64, len(storageCategories))
	for _, it := range items {
		byCat[it.Category] = append(byCat[it.Category], it)
		bytesByCat[it.Category] += it.Bytes
	}
	var groups []storageGroupView
	for _, def := range storageCategories {
		catItems := byCat[def.cat]
		if len(catItems) == 0 {
			continue
		}
		groups = append(groups, storageGroupView{
			def:   def,
			items: catItems,
			bytes: bytesByCat[def.cat],
		})
	}
	return groups
}

func renderStorageCleanupSection(st *SettingsState) {
	ensureStorageScan(st)
	client := archiveClient(st)
	snap := snapshotStoragePage(st)

	groups := groupStorageItems(snap.report.Items)
	var selectedBytes int64
	var selectedIDs []string
	for _, g := range groups {
		if snap.selected[g.def.cat] {
			selectedBytes += g.bytes
			for _, it := range g.items {
				selectedIDs = append(selectedIDs, it.ID)
			}
		}
	}

	renderScanError := func() {
		ui.Row().Key("storage-scan-error-row").
			Label("storage-scan-error-row").
			Style(ui.Style{Padding: s.Pad(settingsRowPadY, settingsRowPadX), Gap: Space3, Align: s.Center}).
			Children(func() {
				ui.Text(snap.scanErr).
					Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeDanger(), Grow: 1})
				Button(ButtonOpts{
					Key:     "btn-storage-retry",
					Text:    locale.T("commonRetry"),
					Variant: ButtonSecondary,
					Size:    ControlMD,
					OnClick: func() { startStorageScan(st) },
				})
			})
	}

	ui.Column().Key("storage-cleanup-root").Style(ui.Style{Width: s.Fill}).Children(func() {
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case client == nil:
			ui.Text(locale.T("setExtClientUnavailable")).
				Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText(), Padding: s.Pad(

					settingsRowPadY, settingsRowPadX)})
		case snap.scanning && !snap.loaded:
			ui.Row().Key("storage-scanning-row").
				Style(ui.Style{Padding: s.Pad(settingsRowPadY, settingsRowPadX), Align: s.Center}).
				Children(func() {
					LoadingIndicator("storage-scanning-indicator", locale.T("setExtScanning"), IconSM)
				})
		case snap.scanErr != "" && !snap.loaded:
			renderScanError()
		case snap.loaded && len(snap.report.Items) == 0:
			if snap.scanErr != "" {
				renderScanError()
			}
			EmptyState(EmptyStateProps{
				Key:   "storage-empty-state",
				Icon:  IconArchive(),
				Title: locale.T("setExtStorageEmpty"),
			}).Style(ui.Style{Padding: s.Pad(Space7, Space5)})
		default:
			if snap.scanErr != "" {
				renderScanError()
			}
			ui.Row().Key("storage-summary-row").
				Style(ui.Style{Padding: s.Pad(settingsRowPadY, settingsRowPadX), Align: s.Center, Gap: Space3}).
				Children(func() {
					ui.Row().Key("storage-summary-numbers").
						Style(ui.Style{Align: s.Baseline, Gap: Space3, Grow: 1}).
						Children(func() {
							ui.Text(formatFileSize(selectedBytes)).
								Style(ui.Style{FontSize: uiFont(settingsStorageHeadlineFont), FontWeight: 600, TextColor: ThemePrimaryText(), MaxLines: 1})
							ui.Text(locale.T("setExtStorageTotalUsed", "size", formatFileSize(snap.report.TotalBytes))).
								Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: 1})
						})
					if snap.scanning {
						LoadingIndicator("storage-rescanning-indicator", locale.T("setExtScanning"), IconSM)
					} else if snap.cleaning {
						LoadingIndicator("storage-cleaning-indicator", locale.T("setExtMovingToTrash"), IconSM)
					}
				})

			for _, g := range groups {
				renderSettingsDivider("storage-div-" + string(g.def.cat))
				renderStorageGroup(st, g, snap.selected[g.def.cat], snap.expanded[g.def.cat], snap.cleaning)
			}

			if snap.cleanErr != "" {
				renderSettingsDivider("storage-div-clean-err")
				ui.Row().Key("storage-clean-error-row").
					Style(ui.Style{Padding: s.Pad(settingsRowPadY, settingsRowPadX)}).
					Children(func() {
						ui.Text(snap.cleanErr).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
					})
			}

			renderSettingsDivider("storage-div-actions")
			ui.Row().Key("storage-actions-row").
				Style(ui.Style{Padding: s.Pad(settingsRowPadY, settingsRowPadX), Justify: s.End, Align: s.Center}).
				Children(func() {
					btnText := locale.T("setExtMoveToTrash")
					if len(selectedIDs) > 0 {
						btnText = locale.T("setExtMoveToTrashSize", "size", formatFileSize(selectedBytes))
					}
					Button(ButtonOpts{
						Key:      "btn-storage-trash",
						Icon:     IconTrash2(),
						Text:     btnText,
						Variant:  ButtonPrimary,
						Size:     ControlMD,
						Loading:  snap.cleaning,
						Disabled: snap.scanning || snap.cleaning || len(selectedIDs) == 0,
						OnClick: func() {
							openStorageConfirm(st)
						},
					})
				})
		}
	})

	RenderConfirmDialog(ConfirmDialog{
		Key:             modalDragStorageClean,
		Open:            snap.confirmOpen && len(selectedIDs) > 0,
		Tone:            ConfirmDanger,
		CancelAutoFocus: true,
		Title:           locale.T("setExtConfirmCleanup"),
		Body:            locale.T("setExtStorageConfirmBody", "count", len(selectedIDs), "size", formatFileSize(selectedBytes)),
		ConfirmLabel:    locale.T("setExtMoveToTrash"),
		ConfirmA11y:     locale.T("setExtConfirmMoveToTrashA11y"),
		CancelLabel:     locale.T("commonCancel"),
		OnConfirm: func() {
			startStorageClean(st, selectedIDs)
		},
		OnCancel: func() {
			closeStorageConfirm(st)
		},
	})
}

func renderStorageGroup(st *SettingsState, g storageGroupView, checked, expanded, disabled bool) {
	cat := g.def.cat
	ui.Column().Key("storage-group-" + string(cat)).Style(ui.Style{Width: s.Fill}).Children(func() {
		ui.Row().Key("storage-group-row-" + string(cat)).
			Style(ui.Style{Padding: s.Pad(settingsRowPadY, settingsRowPadX), Gap: Space3, Align: s.Center}).
			Children(func() {
				catTitle := g.def.title()
				val := checked
				// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep val in a *ui.Signal and pass it
				cb := ui.Checkbox(&val, "").Key("storage-check-" + string(cat)).
					Label(locale.T("setExtSelectItem", "name", catTitle))
				if disabled {
					cb.Disabled(true)
				}
				// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
				if cb.Changed() && !disabled {
					setStorageCategorySelected(st, cat, val)
				}

				btn := ui.ButtonBase().Key("storage-expand-" + string(cat)).
					Style(ui.Style{Grow: 1, Padding: s.Pad(

						Space1, Space2), Radius: RadiusSM}).Expanded(expanded).
					Label(locale.T("setExtExpandItem", "name", catTitle))

				// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
				if btn.Hovered() {
					// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					btn.Background(ThemeHover())
				}
				btn.OnClick(func() {
					toggleStorageCategoryExpanded(st, cat)
				})
				btn.Children(func() {
					ui.Row().Key("storage-expand-inner-" + string(cat)).
						Style(ui.Style{Width: s.Fill, Gap: Space3, Align: s.Center}).
						Children(func() {
							ui.Text(catTitle).
								Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 500, TextColor: ThemePrimaryText(), Grow: 1, MaxLines: 1})
							ui.Text(locale.T("setExtStorageGroupSummary", "count", len(g.items), "size", formatFileSize(g.bytes))).
								Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: 1})
							chevron := IconChevronRight()
							if expanded {
								chevron = IconChevronDown()
							}
							ui.Icon(chevron).Style(ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), TextColor: ThemeSecondaryText()})
						})
				})
			})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if expanded {
			// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
			ui.Column().Key("storage-paths-" + string(cat)).
				Style(ui.Style{Width: s.Fill, Padding: s.Pad(
					Space0, settingsRowPadX, Space3, Space8), Gap: Space1}).
				Transition(motionCollapse()).
				Children(func() {
					for _, it := range g.items {
						ui.Row().Key("storage-item-" + it.ID).
							Style(ui.Style{Width: s.Fill, Gap: Space3, Align: s.Center}).
							Children(func() {
								ui.Text(it.ID).
									Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), Grow: 1, MaxLines: 1})
								ui.Text(formatFileSize(it.Bytes)).
									Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1})
							})
					}
				})
		}
	})
}
