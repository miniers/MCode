package mcodeui

var sheetOpenIn = settingsSheet{
	ID:       "open-in",
	Title:    "打开方式",
	TitleKey: "setCoreSheetOpenIn",
	Body: func(st *SettingsState) {
		renderPageOpenIn(st)
	},
}

func init() { settingsTreeSheetDefs = append(settingsTreeSheetDefs, sheetOpenIn) }
