package mcodeui

var sheetQuickReplies = settingsSheet{
	ID:       "quick-replies",
	Title:    "快捷回复",
	TitleKey: "setCoreSheetQuickReplies",
	Body: func(st *SettingsState) {
		renderPageQuickReplies(st)
	},
}

var sheetArchive = settingsSheet{
	ID:       "archive",
	Title:    "已归档会话",
	TitleKey: "setCoreSheetArchive",
	Body: func(st *SettingsState) {
		renderPageArchive(st)
	},
}

func init() {
	settingsTreeSheetDefs = append(settingsTreeSheetDefs, sheetQuickReplies, sheetArchive)
}
