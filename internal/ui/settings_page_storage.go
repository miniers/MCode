package mcodeui

import (
	"fmt"
	"strings"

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
		Control: customFullWidth(func(st *SettingsState) { renderStorageCleanupSection(st) }),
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
	st.publish(settingsDomainPage)
}

func toggleStorageCategoryExpanded(st *SettingsState, cat StorageCategory) {
	st.mu.Lock()
	ps := storageStateLocked(st)
	if ps.expanded == nil {
		ps.expanded = make(map[StorageCategory]bool)
	}
	ps.expanded[cat] = !ps.expanded[cat]
	st.mu.Unlock()
	st.publish(settingsDomainPage)
}

func openStorageConfirm(st *SettingsState) {
	st.mu.Lock()
	ps := storageStateLocked(st)
	ps.confirmOpen = true
	st.mu.Unlock()
	st.publish(settingsDomainPage)
}

func closeStorageConfirm(st *SettingsState) {
	st.mu.Lock()
	if st.storagePage != nil {
		st.storagePage.confirmOpen = false
	}
	st.mu.Unlock()
	st.publish(settingsDomainPage)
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
	snapMemo := ui.NewMemoFunc(func() storagePageSnapshot {
		st.domainSignal(settingsDomainPage).Get()
		return snapshotStoragePage(st)
	}, nil)
	stateKey := ui.NewMemo(func() string {
		client := archiveClient(st)
		snap := snapMemo.Get()
		if client == nil {
			return "no_client"
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%t|%t|%s|%s|%t|%d|%d",
			snap.loaded, snap.scanning, snap.scanErr, snap.cleanErr, snap.cleaning,
			snap.report.TotalBytes, len(snap.report.Items))
		for _, g := range groupStorageItems(snap.report.Items) {
			fmt.Fprintf(&b, "|%s:%d:%d:%t:%t",
				g.def.cat, len(g.items), g.bytes, snap.selected[g.def.cat], snap.expanded[g.def.cat])
		}
		return b.String()
	})
	ui.DynamicOn(stateKey.Get, func(_ string) {
		client := archiveClient(st)
		snap := snapMemo.Peek()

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
				Style(s.Padding(settingsRowPadY, settingsRowPadX), s.Gap(Space3), s.Align(s.Center)).
				Children(func() {
					ui.Text(snap.scanErr).
						Style(s.FontSize(uiFontBind(TypeBody)), s.TextColor(s.Palette.Danger), s.Grow(1))
					Button(ButtonOpts{
						Key:     "btn-storage-retry",
						Text:    locale.T("commonRetry"),
						Variant: ButtonSecondary,
						Size:    ControlMD,
						OnClick: func() { startStorageScan(st) },
					})
				})
		}

		ui.Column().Key("storage-cleanup-root").Style(s.Width(s.Fill)).Children(func() {
			switch {
			case client == nil:
				ui.Text(locale.T("setExtClientUnavailable")).
					Style(s.FontSize(uiFontBind(TypeBody)), s.TextColor(s.Palette.TextMuted), s.Padding(settingsRowPadY, settingsRowPadX))
			case snap.scanning && !snap.loaded:
				ui.Row().Key("storage-scanning-row").
					Style(s.Padding(settingsRowPadY, settingsRowPadX), s.Align(s.Center)).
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
				}).Style(s.Padding(Space7, Space5))
			default:
				if snap.scanErr != "" {
					renderScanError()
				}
				ui.Row().Key("storage-summary-row").
					Style(s.Padding(settingsRowPadY, settingsRowPadX), s.Align(s.Center), s.Gap(Space3)).
					Children(func() {
						ui.Row().Key("storage-summary-numbers").
							Style(s.Align(s.Baseline), s.Gap(Space3), s.Grow(1)).
							Children(func() {
								ui.Text(formatFileSize(selectedBytes)).
									Style(s.FontSize(uiFontBind(settingsStorageHeadlineFont)), s.FontWeight(600), s.TextColor(s.Palette.Text), s.SingleLine(true))
								ui.Text(locale.T("setExtStorageTotalUsed", "size", formatFileSize(snap.report.TotalBytes))).
									Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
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
						Style(s.Padding(settingsRowPadY, settingsRowPadX)).
						Children(func() {
							ui.Text(snap.cleanErr).
								Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.Danger))
						})
				}

				renderSettingsDivider("storage-div-actions")
				ui.Row().Key("storage-actions-row").
					Style(s.Padding(settingsRowPadY, settingsRowPadX), s.Justify(s.End), s.Align(s.Center)).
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
							Loading:  func() bool { return snap.cleaning },
							Disabled: func() bool { return snap.scanning || snap.cleaning || len(selectedIDs) == 0 },
							OnClick: func() {
								openStorageConfirm(st)
							},
						})
					})
			}
		})
	})

	ui.Show(func() bool {
		snap := snapMemo.Get()
		if !snap.confirmOpen {
			modalDragReset(modalDragStorageClean)
			return false
		}
		for _, g := range groupStorageItems(snap.report.Items) {
			if snap.selected[g.def.cat] && len(g.items) > 0 {
				return true
			}
		}
		modalDragReset(modalDragStorageClean)
		return false
	}, func() {
		snap := snapMemo.Peek()
		var selectedBytes int64
		var selectedIDs []string
		for _, g := range groupStorageItems(snap.report.Items) {
			if snap.selected[g.def.cat] {
				selectedBytes += g.bytes
				for _, it := range g.items {
					selectedIDs = append(selectedIDs, it.ID)
				}
			}
		}
		openSig := ui.NewSignal(true)
		RenderConfirmDialog(ConfirmDialog{
			Key:             modalDragStorageClean,
			Open:            openSig,
			Tone:            ConfirmDanger,
			CancelAutoFocus: true,
			Title:           locale.T("setExtConfirmCleanup"),
			Body:            locale.T("setExtStorageConfirmBody", "count", len(selectedIDs), "size", formatFileSize(selectedBytes)),
			ConfirmLabel:    locale.T("setExtMoveToTrash"),
			ConfirmA11y:     locale.T("setExtConfirmMoveToTrashA11y"),
			CancelLabel:     locale.T("commonCancel"),
			OnConfirm: func() {
				openSig.Set(false)
				startStorageClean(st, selectedIDs)
			},
			OnCancel: func() {
				openSig.Set(false)
				closeStorageConfirm(st)
			},
		})
	})
}

func renderStorageGroup(st *SettingsState, g storageGroupView, checked, expanded, disabled bool) {
	cat := g.def.cat
	ui.Column().Key("storage-group-" + string(cat)).Style(s.Width(s.Fill)).Children(func() {
		ui.Row().Key("storage-group-row-"+string(cat)).
			Style(s.Padding(settingsRowPadY, settingsRowPadX), s.Gap(Space3), s.Align(s.Center)).
			Children(func() {
				catTitle := g.def.title()
				valSig := ui.NewSignal(checked)
				ui.Checkbox(valSig, "").Key("storage-check-" + string(cat)).
					Label(locale.T("setExtSelectItem", "name", catTitle)).
					Disabled(disabled)
				mounted := false
				ui.Watch(valSig.Get, func(v, _ bool) {
					if !mounted {
						mounted = true
						return
					}
					if !disabled {
						setStorageCategorySelected(st, cat, v)
					}
				})

				btn := ui.ButtonBase().Key("storage-expand-"+string(cat)).
					Style(
						s.Grow(1),
						s.Padding(Space1, Space2),
						s.Radius(RadiusSM),
						s.Hover(s.Background(s.Palette.Text.Alpha(0.08))),
					).Expanded(expanded).
					Label(locale.T("setExtExpandItem", "name", catTitle))
				btn.OnClick(func() {
					toggleStorageCategoryExpanded(st, cat)
				})
				btn.Children(func() {
					ui.Row().Key("storage-expand-inner-"+string(cat)).
						Style(s.Width(s.Fill), s.Gap(Space3), s.Align(s.Center)).
						Children(func() {
							ui.Text(catTitle).
								Style(s.FontSize(uiFontBind(TypeBody)), s.FontWeight(500), s.TextColor(s.Palette.Text), s.Grow(1), s.SingleLine(true))
							ui.Text(locale.T("setExtStorageGroupSummary", "count", len(g.items), "size", formatFileSize(g.bytes))).
								Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
							chevron := IconChevronRight()
							if expanded {
								chevron = IconChevronDown()
							}
							ui.Icon(chevron).Style(s.Width(IconSM), s.Height(IconSM), s.TextColor(s.Palette.TextMuted))
						})
				})
			})

		if expanded {
			ui.Column().Key("storage-paths-"+string(cat)).
				Style(
					s.Width(s.Fill),
					s.Padding(Space0, settingsRowPadX, Space3, Space8),
					s.Gap(Space1), motionCollapse(),
				).
				Children(func() {
					for _, it := range g.items {
						ui.Row().Key("storage-item-"+it.ID).
							Style(s.Width(s.Fill), s.Gap(Space3), s.Align(s.Center)).
							Children(func() {
								ui.Text(it.ID).
									Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.SingleLine(true))
								ui.Text(formatFileSize(it.Bytes)).
									Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(ThemeTertiaryText), s.SingleLine(true))
							})
					}
				})
		}
	})
}
