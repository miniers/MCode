package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/config"
	"mcode/internal/testenv"
)

func TestSettingsReactiveCleanRemoteProject(t *testing.T) {
	testenv.TempHome(t)
	dataDir := settingsTestDir(t)
	projDir := t.TempDir()

	fc := NewFakeClient()
	fc.SetMemorySpaces([]MemorySpace{{ID: "default", Name: "Default"}, {ID: "alpha", Name: "alpha"}})
	chat := newChatState(fc)
	t.Cleanup(chat.close)
	chat.projects = []Project{
		{ID: "proj-a", Name: "ProjectA", Path: projDir},
		{ID: "proj-b", Name: "ProjectB", Path: t.TempDir()},
	}
	chat.selectedThreadID = "th-1"
	chat.threads = []Thread{{ID: "th-1", ProjectID: "proj-a"}}

	st := NewSettingsState(dataDir, nil, chat)
	st.open = true

	reactiveFiles := []string{
		"settings_remote.go",
		"settings_remote_tailscale.go",
		"settings_remote_tls.go",
		"settings_page_remote.go",
		"settings_page_project.go",
		"settings_page_archive.go",
		"settings_archive_worktrees.go",
		"settings_page_open_in.go",
		"settings_sheet_open_in.go",
		"settings_page_workbench.go",
		"settings_sheet_workbench.go",
		"settings_workbench_data.go",
		"settings_page_quick_replies.go",
		"settings_page_storage.go",
		"settings_storage_actions.go",
		"settings_page_source_control.go",
		"settings_hosts.go",
		"settings_agy_channel.go",
		"settings_page_extensions.go",
	}

	// 1. 远程页
	st.remote.status = RemoteStatus{State: RemoteStateRunning, Port: 7878}
	ttRemote := ui.NewTester(func() { renderSettingsTreePage(st, pageRemote) }, 1000, 1400)
	ttRemote.Frame()
	st.remote.busy = true
	st.publish(settingsDomainRemote)
	ttRemote.Advance(50 * time.Millisecond)
	st.remote.busy = false
	st.publish(settingsDomainRemote)
	ttRemote.Advance(50 * time.Millisecond)
	const remoteErrMsg = "listen tcp :7878: bind failed"
	st.mu.Lock()
	st.remote.status = RemoteStatus{State: RemoteStateError, Error: remoteErrMsg}
	st.remote.err = remoteErrMsg
	st.mu.Unlock()
	st.publish(settingsDomainRemote)
	ttRemote.Advance(50 * time.Millisecond)
	if !hasText(ttRemote, remoteErrMsg) {
		t.Fatalf("远程状态变为错误后状态卡片应显示错误信息 %q", remoteErrMsg)
	}
	assertReactiveClean(t, ttRemote, reactiveFiles...)

	// 2. 项目页
	st.currentPage = "project"
	ttProject := ui.NewTester(func() { renderPageProject(st) }, 1000, 1400)
	ttProject.Frame()
	st.mu.Lock()
	st.projectPageSelectedID = "proj-b"
	st.projectPageSwitchSeq++
	st.mu.Unlock()
	st.publish(settingsDomainPage)
	ttProject.Advance(100 * time.Millisecond)
	assertReactiveClean(t, ttProject, reactiveFiles...)

	// 3. 归档页
	st.currentPage = "archive"
	ttArchive := ui.NewTester(func() { renderPageArchive(st) }, 1000, 1400)
	ttArchive.Frame()
	globalArchiveState.mu.Lock()
	globalArchiveState.loaded = true
	globalArchiveState.threads = []Thread{{ID: "arch-1", Title: "Archived 1", ProjectID: "proj-a"}}
	globalArchiveState.mu.Unlock()
	st.publish(settingsDomainPage)
	ttArchive.Advance(50 * time.Millisecond)
	setArchivePicked(st, "arch-1", true)
	ttArchive.Advance(50 * time.Millisecond)
	assertReactiveClean(t, ttArchive, reactiveFiles...)

	// 4. 存储页
	st.currentPage = "storage"
	st.mu.Lock()
	st.storagePage = &storagePageState{loaded: true}
	st.mu.Unlock()
	ttStorage := ui.NewTester(func() { renderSettingsTreePage(st, pageStorage) }, 1000, 1400)
	ttStorage.Frame()
	ttStorage.Advance(50 * time.Millisecond)
	assertReactiveClean(t, ttStorage, reactiveFiles...)

	// 5. 工作台页 + 无关信号不重建节点断言
	var docsRenderCount int
	prevHook := workbenchDocsRowRenderHook
	workbenchDocsRowRenderHook = func() { docsRenderCount++ }
	t.Cleanup(func() { workbenchDocsRowRenderHook = prevHook })

	st.currentPage = "workbench"
	ttWorkbench := ui.NewTester(func() { renderSettingsTreePage(st, pageWorkbench) }, 1000, 1400)
	ttWorkbench.Frame()
	if docsRenderCount == 0 {
		t.Fatal("工作台文档列表首次挂载应渲染至少一行")
	}
	countBefore := docsRenderCount
	commitSettingsControl(st, func(cfg *config.Config) {
		cfg.Workbench.ContextInjectCustomDocs = setContextInjectDocEnabled(cfg.Workbench.ContextInjectCustomDocs, "decisions", true)
	})
	ttWorkbench.Advance(50 * time.Millisecond)
	st.invalidate()
	ttWorkbench.Advance(50 * time.Millisecond)
	if docsRenderCount != countBefore {
		t.Fatalf("切换文档开关或无关刷新不应重建文档列表行：before=%d after=%d", countBefore, docsRenderCount)
	}
	assertReactiveClean(t, ttWorkbench, reactiveFiles...)

	// 6. 快捷回复页
	st.currentPage = "quickReplies"
	ttQuick := ui.NewTester(func() { renderPageQuickReplies(st) }, 1000, 1400)
	ttQuick.Frame()
	addQuickReplyRow(st, getQuickRepliesPage(st))
	ttQuick.Advance(50 * time.Millisecond)
	assertReactiveClean(t, ttQuick, reactiveFiles...)

	// 7. 源代码管理页
	st.currentPage = "sourceControl"
	ttSC := ui.NewTester(func() { renderSettingsTreePage(st, pageSourceControl) }, 1000, 1400)
	ttSC.Frame()
	commitSettingsControl(st, func(cfg *config.Config) {
		v := false
		cfg.SourceControl.GenerateCommitMessage = &v
	})
	ttSC.Advance(50 * time.Millisecond)
	assertReactiveClean(t, ttSC, reactiveFiles...)
}
