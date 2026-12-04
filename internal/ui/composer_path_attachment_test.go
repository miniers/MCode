package mcodeui

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/testenv"
)

func TestComposerPathAttachment_AddFilesFolderTextAndPNG(t *testing.T) {
	testenv.TempHome(t)
	tmpDir := t.TempDir()

	folderPath := filepath.Join(tmpDir, "my-folder")
	if err := os.MkdirAll(filepath.Join(folderPath, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folderPath, "nested", "inner.txt"), []byte("inner"), 0o644); err != nil {
		t.Fatal(err)
	}

	txtPath := filepath.Join(tmpDir, "notes.txt")
	if err := os.WriteFile(txtPath, []byte("hello path attachment"), 0o644); err != nil {
		t.Fatal(err)
	}

	pngPath := filepath.Join(tmpDir, "pic.png")
	if err := os.WriteFile(pngPath, makeDraftTestPNG(t), 0o644); err != nil {
		t.Fatal(err)
	}

	fake := NewFakeClient()
	s := newChatState(fake)
	t.Cleanup(s.close)
	s.selectedThreadID = "t1"
	s.threads = []Thread{{ID: "t1"}}

	s.addAttachmentFiles([]string{folderPath, txtPath, pngPath})
	waitAttachmentFiles(t, s, 3, "")

	s.mu.Lock()
	atts := append([]composerAttachment(nil), s.attachments...)
	s.mu.Unlock()

	if len(atts) != 3 {
		t.Fatalf("expected 3 attachments, got %d", len(atts))
	}

	dirAtt := atts[0]
	if !dirAtt.ByPath || dirAtt.SourcePath != folderPath || dirAtt.Name != "my-folder" || dirAtt.MimeType != directoryMimeType || dirAtt.Size != 0 {
		t.Fatalf("unexpected folder attachment: %+v", dirAtt)
	}
	if len(dirAtt.RetryData) != 0 || len(dirAtt.Data) != 0 || dirAtt.Thumb != nil {
		t.Fatalf("folder path attachment should not hold bytes or thumb: %+v", dirAtt)
	}

	txtAtt := atts[1]
	if !txtAtt.ByPath || txtAtt.SourcePath != txtPath || txtAtt.Name != "notes.txt" || txtAtt.Size != len("hello path attachment") {
		t.Fatalf("unexpected txt attachment: %+v", txtAtt)
	}
	if len(txtAtt.RetryData) != 0 || len(txtAtt.Data) != 0 || txtAtt.Thumb != nil {
		t.Fatalf("txt path attachment should not hold bytes or thumb: %+v", txtAtt)
	}

	pngAtt := atts[2]
	if pngAtt.ByPath || pngAtt.MimeType != "image/png" || len(pngAtt.RetryData) == 0 || pngAtt.SourcePath != pngPath {
		t.Fatalf("unexpected png attachment: %+v", pngAtt)
	}

	fake.mu.Lock()
	if len(fake.attachPathCalls) != 0 || len(fake.uploadCalls) != 0 {
		fake.mu.Unlock()
		t.Fatalf("添加时不应上传或登记路径，got attachPath=%d upload=%d", len(fake.attachPathCalls), len(fake.uploadCalls))
	}
	fake.mu.Unlock()

	s.sendMessage("发送路径与图片")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		fake.mu.Lock()
		sent := len(fake.sendWithAttachCalls)
		fake.mu.Unlock()
		if sent > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.attachPathCalls) != 2 {
		t.Fatalf("expected 2 AttachPath calls, got %d (%+v)", len(fake.attachPathCalls), fake.attachPathCalls)
	}
	if fake.attachPathCalls[0].Path != folderPath || fake.attachPathCalls[0].Name != "my-folder" {
		t.Fatalf("unexpected first AttachPath call: %+v", fake.attachPathCalls[0])
	}
	if fake.attachPathCalls[1].Path != txtPath || fake.attachPathCalls[1].Name != "notes.txt" {
		t.Fatalf("unexpected second AttachPath call: %+v", fake.attachPathCalls[1])
	}
	if len(fake.uploadCalls) != 1 || fake.uploadCalls[0].Name != "pic.png" {
		t.Fatalf("expected 1 UploadAttachment call for pic.png, got %+v", fake.uploadCalls)
	}
}

func TestComposerPathAttachment_LargeNonImageFile(t *testing.T) {
	testenv.TempHome(t)
	tmpDir := t.TempDir()

	largePath := filepath.Join(tmpDir, "huge.bin")
	f, err := os.Create(largePath)
	if err != nil {
		t.Fatal(err)
	}
	const largeSize = 25 * 1024 * 1024
	if err := f.Truncate(largeSize); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	fake := NewFakeClient()
	s := newChatState(fake)
	t.Cleanup(s.close)
	s.selectedThreadID = "t1"
	s.threads = []Thread{{ID: "t1"}}

	s.addAttachmentFiles([]string{largePath})
	waitAttachmentFiles(t, s, 1, "")

	s.mu.Lock()
	att := s.attachments[0]
	s.mu.Unlock()
	if !att.ByPath || att.SourcePath != largePath || att.Size != largeSize {
		t.Fatalf("unexpected large path attachment: %+v", att)
	}
	if notice := s.attachmentNotice(); notice != "" {
		t.Fatalf("unexpected rejection notice for large non-image file: %q", notice)
	}

	// 路径附件不计入 50MB 上传上限，后续小图片仍可添加。
	if !s.addAttachment("small.png", "image/png", makeDraftTestPNG(t)) {
		t.Fatal("small png should not be blocked by path attachment size")
	}
	waitAttachmentFiles(t, s, 2, "")

	fake.mu.Lock()
	if len(fake.attachPathCalls) != 0 || len(fake.uploadCalls) != 0 {
		fake.mu.Unlock()
		t.Fatalf("添加时不应上传或登记路径，got attachPath=%d upload=%d", len(fake.attachPathCalls), len(fake.uploadCalls))
	}
	fake.mu.Unlock()

	s.sendMessage("发送大路径文件")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		fake.mu.Lock()
		sent := len(fake.sendWithAttachCalls)
		fake.mu.Unlock()
		if sent > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.attachPathCalls) != 1 || fake.attachPathCalls[0].Path != largePath {
		t.Fatalf("expected 1 AttachPath call for huge.bin, got %+v", fake.attachPathCalls)
	}
	if len(fake.uploadCalls) != 1 || fake.uploadCalls[0].Name != "small.png" {
		t.Fatalf("expected 1 UploadAttachment call for small.png, got %+v", fake.uploadCalls)
	}
}

func TestComposerPathAttachment_WorkspaceDragRef(t *testing.T) {
	s, client := inspectorContextSetup(t)
	_, root, _ := getSelectedThreadDirs(s)

	ref := inspectorFileReference(s, "t1", "src/main.go", 10, 20)
	s.addInspectorFileRefs([]inspectorFileRef{ref})

	wantPath := filepath.Join(root, "src", "main.go")
	if len(client.pathRequests) != 0 || len(client.requests) != 0 {
		t.Fatal("workspace drag ref must not upload or register on add")
	}

	// 同一引用重复拖入只保留一个附件。
	s.addInspectorFileRefs([]inspectorFileRef{ref})
	s.mu.Lock()
	count := len(s.attachments)
	att := s.attachments[0]
	s.mu.Unlock()
	if count != 1 || !att.ByPath || att.SourcePath != wantPath || att.Name != "src/main.go:10-20" {
		t.Fatalf("unexpected attachment state after duplicate drag: count=%d att=%+v", count, att)
	}

	s.sendMessage("发送工作区引用")
	req := inspectorPathAttach(t, client)
	if req.path != wantPath || req.name != "src/main.go:10-20" {
		t.Fatalf("unexpected workspace AttachPath args: %+v", req)
	}
	if len(client.requests) != 0 {
		t.Fatal("workspace drag ref must not call UploadAttachment")
	}
	req.finish <- nil
	waitInspectorContext(t, s, func() bool { return !s.sending && len(s.attachments) == 0 })
}

func TestComposerPathAttachment_DraftSurvivesRestart(t *testing.T) {
	dataDir := settingsTestDir(t)
	t.Setenv("MCODE_DATA", dataDir)
	t.Cleanup(waitUIStateWrites)
	testenv.TempHome(t)

	srcDir := t.TempDir()
	keepFile := filepath.Join(srcDir, "keep.go")
	if err := os.WriteFile(keepFile, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	goneFile := filepath.Join(srcDir, "gone.txt")
	if err := os.WriteFile(goneFile, []byte("temporary\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	s1 := newChatState(NewFakeClient())
	WithUIStatePersistence()(s1)
	t.Cleanup(s1.close)

	ref := &inspectorFileRef{ThreadID: "t-path-draft", Identity: srcDir + "\x00", Path: "keep.go", First: 1, Last: 1}
	s1.mu.Lock()
	s1.selectedThreadID = "t-path-draft"
	s1.draft = "含路径附件草稿"
	s1.attachments = []composerAttachment{
		{
			LocalID:      "loc-keep",
			ID:           "old-keep",
			Name:         "keep.go:1-1",
			MimeType:     "text/plain",
			Size:         13,
			ByPath:       true,
			SourcePath:   keepFile,
			InspectorRef: ref,
			ContextKind:  contextKindSelection,
		},
		{
			LocalID:    "loc-gone",
			Name:       "gone.txt",
			MimeType:   "text/plain",
			Size:       10,
			ByPath:     true,
			SourcePath: goneFile,
		},
	}
	s1.mu.Unlock()
	s1.flushComposerDrafts()

	blobDir := filepath.Join(dataDir, composerDraftAttachmentsDirName)
	if entries, err := os.ReadDir(blobDir); err == nil && len(entries) != 0 {
		t.Fatalf("path attachments must not write blob files, found %d", len(entries))
	}

	// 删除其中一个路径文件后重建草稿，只恢复仍存在的路径附件。
	if err := os.Remove(goneFile); err != nil {
		t.Fatal(err)
	}

	fake2 := NewFakeClient()
	s2 := newChatState(fake2)
	WithUIStatePersistence()(s2)
	t.Cleanup(s2.close)
	applyComposerDrafts(s2, loadComposerDrafts())

	fake2.mu.Lock()
	if len(fake2.attachPathCalls) != 0 || len(fake2.uploadCalls) != 0 {
		fake2.mu.Unlock()
		t.Fatalf("path attachment restore must not register or upload before send, got attachPath=%d upload=%d", len(fake2.attachPathCalls), len(fake2.uploadCalls))
	}
	fake2.mu.Unlock()

	s2.mu.Lock()
	restored := s2.drafts["t-path-draft"]
	s2.mu.Unlock()
	if restored.Text != "含路径附件草稿" || len(restored.Attachments) != 1 {
		t.Fatalf("unexpected restored draft: %+v", restored)
	}
	att := restored.Attachments[0]
	if !att.ByPath || att.SourcePath != keepFile || att.Name != "keep.go:1-1" || att.InspectorRef == nil || att.InspectorRef.First != 1 {
		t.Fatalf("unexpected restored path attachment: %+v", att)
	}
	if att.ID != "" {
		t.Fatalf("restored path attachment should not carry old ID, got %q", att.ID)
	}

	s2.selectThread("t-path-draft")
	s2.sendMessage("含路径附件草稿")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		fake2.mu.Lock()
		sent := len(fake2.sendWithAttachCalls)
		fake2.mu.Unlock()
		if sent > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	fake2.mu.Lock()
	defer fake2.mu.Unlock()
	if len(fake2.attachPathCalls) != 1 || fake2.attachPathCalls[0].Path != keepFile || fake2.attachPathCalls[0].Name != "keep.go:1-1" {
		t.Fatalf("expected 1 AttachPath call on send, got %+v", fake2.attachPathCalls)
	}
	if len(fake2.uploadCalls) != 0 {
		t.Fatalf("path attachment send must not call UploadAttachment, got %+v", fake2.uploadCalls)
	}
	if len(fake2.sendWithAttachCalls) != 1 || fake2.sendWithAttachCalls[0].AttachmentIDs[0] == "old-keep" {
		t.Fatalf("expected fresh ID on send, got %+v", fake2.sendWithAttachCalls)
	}
}

func TestComposerPathAttachment_PreviewReadOnlyAndFolderCard(t *testing.T) {
	testenv.TempHome(t)
	origReveal := attachPreviewRevealItem
	var revealed []string
	attachPreviewRevealItem = func(p string) {
		revealed = append(revealed, p)
	}
	t.Cleanup(func() { attachPreviewRevealItem = origReveal })

	tmpDir := t.TempDir()
	folderPath := filepath.Join(tmpDir, "docs")
	if err := os.MkdirAll(folderPath, 0o755); err != nil {
		t.Fatal(err)
	}
	mdPath := filepath.Join(tmpDir, "guide.md")
	if err := os.WriteFile(mdPath, []byte("# Path Guide\nfrom disk\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	fake := NewFakeClient()
	s := newChatState(fake)
	t.Cleanup(s.close)
	s.selectedThreadID = "t1"
	s.threads = []Thread{{ID: "t1"}}

	s.addAttachmentFiles([]string{folderPath, mdPath})
	waitAttachmentFiles(t, s, 2, "")

	tt := composerTester(s)
	waitFor(t, tt, func() bool {
		_, okDir := tt.Find("附件 docs")
		_, okMD := tt.Find("附件 guide.md")
		return okDir && okMD
	})

	if err := tt.Click("附件 docs"); err != nil {
		t.Fatal(err)
	}
	if len(revealed) != 1 || revealed[0] != folderPath {
		t.Fatalf("clicking folder chip should reveal %q, got %v", folderPath, revealed)
	}

	if err := tt.Click("附件 guide.md"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, "Path Guide") && hasText(tt, "from disk")
	})
	if hasText(tt, "查看 / 编辑原文") {
		t.Fatal("path attachment preview must not expose text editing")
	}
}

func TestComposerPathAttachment_TimelineMissingAndDirectOpen(t *testing.T) {
	testenv.TempHome(t)

	origOpenDefault := fileManagerOpenDefault
	var opened []string
	fileManagerOpenDefault = func(abs string) error {
		opened = append(opened, abs)
		return nil
	}
	t.Cleanup(func() { fileManagerOpenDefault = origOpenDefault })

	tmpDir := t.TempDir()
	dirPath := filepath.Join(tmpDir, "bundle-dir")
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	existingFile := filepath.Join(tmpDir, "live.txt")
	if err := os.WriteFile(existingFile, []byte("live content"), 0o644); err != nil {
		t.Fatal(err)
	}
	missingFile := filepath.Join(tmpDir, "deleted.txt")

	client := newAttachPreviewMediaClient()
	client.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "Proj", Path: tmpDir}},
		map[string][]Thread{"p1": {{ID: "t1", ProjectID: "p1", Title: "Timeline", UpdatedAt: time.Now()}}},
	)
	client.setMedia("med-missing", "text/plain", nil, errors.New("原文件已不存在"))
	client.messages["t1"] = []Message{
		{
			ID:        "m1",
			Role:      "user",
			Text:      "files",
			TurnIndex: 1,
			IsFinal:   true,
			Media: []MessageMedia{
				{ID: "med-dir", Name: "bundle-dir", MimeType: directoryMimeType, Path: dirPath},
				{ID: "med-live", Name: "live.txt", MimeType: "text/plain", Path: existingFile},
				{ID: "med-missing", Name: "deleted.txt", MimeType: "text/plain", Path: missingFile},
			},
		},
	}

	s, root := buildRoot(client)
	t.Cleanup(s.close)
	tt := ui.NewTester(root, 1000, 700)
	waitFor(t, tt, func() bool {
		_, okDir := tt.Find("打开文件夹 bundle-dir")
		_, okMiss := tt.Find("预览附件 deleted.txt")
		return okDir && okMiss
	})

	// 点击时间线文件夹胶囊：直接在系统文件管理器打开 Path。
	if err := tt.Click("打开文件夹 bundle-dir"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		return len(opened) == 1 && opened[0] == dirPath
	})

	// 直接用默认应用打开路径附件：不走临时目录复制。
	attachPreviewOpenDocumentAction(s, attachPreviewItem{
		ReadOnly: true,
		Media:    MessageMedia{ID: "med-live", Name: "live.txt", Path: existingFile},
	}, fileManagerOpenDefault)
	waitFor(t, tt, func() bool {
		return len(opened) == 2 && opened[1] == existingFile
	})

	// 原文件已删时点击预览：弹出预览错误且「文件已不存在」。
	if err := tt.Click("预览附件 deleted.txt"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, "读取附件失败：文件已不存在")
	})

	// 另存为与直接打开缺失路径附件时，toastMessage 均设为「文件已不存在」。
	waitToastMissing := func(trigger func()) {
		t.Helper()
		s.mu.Lock()
		s.toastMessage = ""
		s.mu.Unlock()
		trigger()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			s.mu.Lock()
			got := s.toastMessage
			s.mu.Unlock()
			if got == "文件已不存在" {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		s.mu.Lock()
		got := s.toastMessage
		s.mu.Unlock()
		t.Fatalf("toastMessage = %q, want %q", got, "文件已不存在")
	}
	waitToastMissing(func() {
		saveTimelineAttachment(s, "t1", "m1", MessageMedia{ID: "med-missing", Name: "deleted.txt", Path: missingFile})
	})
	waitToastMissing(func() {
		openTimelinePathAttachment(s, missingFile, fileManagerOpenDefault)
	})
}
