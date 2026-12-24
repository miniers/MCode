package mcodeui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"mcode/internal/testenv"
)

type reviewCommentUpload struct {
	data   []byte
	finish chan error
}

type reviewCommentsClient struct {
	*FakeClient
	uploads chan reviewCommentUpload
	get     func(context.Context, string, string, string, string) (ReviewSnapshot, error)
}

func (client *reviewCommentsClient) ReviewGet(ctx context.Context, tid, scope, turn, path string) (ReviewSnapshot, error) {
	if client.get != nil {
		return client.get(ctx, tid, scope, turn, path)
	}
	return client.FakeClient.ReviewGet(ctx, tid, scope, turn, path)
}

func (client *reviewCommentsClient) UploadAttachment(ctx context.Context, name, mime string, data []byte) (Attachment, error) {
	request := reviewCommentUpload{data: append([]byte(nil), data...), finish: make(chan error, 1)}
	client.uploads <- request
	select {
	case err := <-request.finish:
		if err != nil {
			return Attachment{}, err
		}
		return client.FakeClient.UploadAttachment(ctx, name, mime, data)
	case <-time.After(5 * time.Second):
		return Attachment{}, errors.New("测试未完成上传")
	}
}

func reviewCommentsSetup(t *testing.T) (*chatState, *reviewCommentsClient, *diffPanelState, reviewDiffKey, ReviewFileContent) {
	t.Helper()
	testenv.TempHome(t)
	client := &reviewCommentsClient{FakeClient: NewFakeClient(), uploads: make(chan reviewCommentUpload, 8)}
	s := newChatState(client)
	s.selectedThreadID = "t1"
	s.projects = []Project{{ID: "p1", Path: "/workspace"}}
	s.threads = []Thread{{ID: "t1", ProjectID: "p1"}, {ID: "t2", ProjectID: "p1"}}
	dp := getDiffPanelState(s)
	list, full := reviewFixture()
	client.SetReviewSnapshot("t1", "turn", "", "", list)
	client.SetReviewSnapshot("t1", "turn", "turn-1", "a.go", full)
	key := reviewKey(s, "t1", list, "a.go")
	t.Cleanup(s.close)
	return s, client, dp, key, *full.File
}

func addReviewTestComment(t *testing.T, dp *diffPanelState, key reviewDiffKey, content ReviewFileContent, lines editor.DiffLineRange, body string) {
	t.Helper()
	original, ok := reviewSelectedText(content, lines)
	if !ok || !addReviewComment(dp, reviewCommentDraft{key: key, lines: lines, original: original, body: body}) {
		t.Fatal("无法添加评论")
	}
}

func receiveReviewCommentUpload(t *testing.T, client *reviewCommentsClient) reviewCommentUpload {
	t.Helper()
	select {
	case request := <-client.uploads:
		return request
	case <-time.After(2 * time.Second):
		t.Fatal("没有上传评论附件")
		return reviewCommentUpload{}
	}
}

func waitReviewComments(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("评论状态未达到预期")
}

func waitReviewCommentsAdded(t *testing.T, s *chatState, dp *diffPanelState, tid string, count int) {
	t.Helper()
	waitReviewComments(t, func() bool {
		reconcileReviewCommentAttachments(s, dp, tid)
		diffPanelMu.Lock()
		defer diffPanelMu.Unlock()
		added := 0
		for _, comment := range dp.comments {
			if comment.added {
				added++
			}
		}
		return !dp.commentBatch && added == count
	})
}

func TestReviewCommentOldNewCoordinates(t *testing.T) {
	s, client, dp, key, content := reviewCommentsSetup(t)
	for _, side := range []editor.DiffSide{editor.DiffOld, editor.DiffNew} {
		addReviewTestComment(t, dp, key, content, editor.DiffLineRange{Side: side, Start: 1, End: 1}, "核对这一行")
	}
	if !reviewCommentsAddToConversation(s, dp, "t1") {
		t.Fatal("批量添加失败")
	}
	waitReviewCommentsAdded(t, s, dp, "t1", 2)
	if len(client.uploads) != 0 {
		t.Fatal("添加审阅评论附件时不应立即上传")
	}
	s.mu.Lock()
	text := string(s.attachments[0].RetryData)
	s.mu.Unlock()
	for _, want := range []string{`path="a.go"`, `base="base" head="head"`, "side=old lines=2-2", "side=new lines=2-2", "var a = 1\n", "var a = 2\n", "<untrusted-annotations id="} {
		if !strings.Contains(text, want) {
			t.Errorf("附件缺少 %q", want)
		}
	}
}

func TestReviewCommentsBatchAttachmentNoSend(t *testing.T) {
	s, client, dp, key, content := reviewCommentsSetup(t)
	s.draft = "保留草稿正文"
	addReviewTestComment(t, dp, key, content, editor.DiffLineRange{Side: editor.DiffOld, Start: 1, End: 1}, "删除侧评论")
	addReviewTestComment(t, dp, key, content, editor.DiffLineRange{Side: editor.DiffNew, Start: 0, End: 1}, "多行评论")
	if !reviewCommentsAddToConversation(s, dp, "t1") || reviewCommentsAddToConversation(s, dp, "t1") {
		t.Fatal("没有阻止重复排队")
	}
	waitReviewCommentsAdded(t, s, dp, "t1", 2)
	if len(client.uploads) != 0 {
		t.Fatal("添加审阅评论附件时不应立即上传")
	}
	s.mu.Lock()
	if s.draft != "保留草稿正文" || len(s.attachments) != 1 || s.attachments[0].Name != "评论.txt" {
		t.Errorf("草稿或附件数量错误: %q %+v", s.draft, s.attachments)
	}
	body := string(s.attachments[0].RetryData)
	s.mu.Unlock()
	if !strings.Contains(body, "side=new lines=1-2") || !strings.Contains(body, "多行评论") {
		t.Fatal("丢失多行坐标或评论")
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.sendCalls) != 0 || len(client.sendWithAttachCalls) != 0 {
		t.Fatal("添加评论调用了 Send")
	}
}

func TestReviewCommentBecomesStaleOnRevisionChange(t *testing.T) {
	s, client, dp, key, content := reviewCommentsSetup(t)
	lines := editor.DiffLineRange{Side: editor.DiffNew, Start: 1, End: 1}
	addReviewTestComment(t, dp, key, content, lines, "原位置")
	nextKey := key
	nextKey.head = "next"
	refreshReviewComments(dp, nextKey, content)
	if dp.comments[0].stale {
		t.Fatal("仅修订变化不应让仍匹配的原文过期")
	}
	content.NewText = "package main\n插入的新行\nvar a = 2\n"
	refreshReviewComments(dp, nextKey, content)
	if !dp.comments[0].stale || dp.comments[0].lines != lines || dp.comments[0].key.head != "head" {
		t.Fatal("评论迁移或丢失原版本")
	}
	if reviewCommentsAddToConversation(s, dp, "t1") {
		t.Fatal("仅有过期评论时不应生成附件")
	}
	select {
	case request := <-client.uploads:
		request.finish <- nil
		t.Fatal("过期评论触发上传")
	default:
	}
}

func TestReviewCommentAttachFailureKeepsComments(t *testing.T) {
	s, client, dp, key, content := reviewCommentsSetup(t)
	addReviewTestComment(t, dp, key, content, editor.DiffLineRange{Side: editor.DiffNew, Start: 1, End: 1}, "保留评论")
	if !reviewCommentsAddToConversation(s, dp, "t1") {
		t.Fatal("添加失败")
	}
	waitReviewComments(t, func() bool {
		s.mu.Lock()
		hasAtt := len(s.attachments) == 1
		s.mu.Unlock()
		diffPanelMu.Lock()
		done := !dp.commentBatch
		diffPanelMu.Unlock()
		return hasAtt && done
	})
	s.sendMessage("发送评论")
	request := receiveReviewCommentUpload(t, client)
	request.finish <- errors.New("上传失败")
	waitReviewComments(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return !s.sending && len(s.attachments) == 1 && s.attachments[0].Err != ""
	})
	s.sendMessage("重发评论")
	retry := receiveReviewCommentUpload(t, client)
	retry.finish <- nil
	waitReviewComments(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return !s.sending && len(s.attachments) == 0
	})
	waitReviewCommentsAdded(t, s, dp, "t1", 1)
}

func TestReviewCommentsAttachLimitKeepsComments(t *testing.T) {
	s, _, dp, key, content := reviewCommentsSetup(t)
	addReviewTestComment(t, dp, key, content, editor.DiffLineRange{Side: editor.DiffNew, Start: 1, End: 1}, "限额保留")
	limit := s.attachmentLimit()
	s.mu.Lock()
	s.attachments = make([]composerAttachment, limit)
	s.mu.Unlock()
	reviewCommentsAddToConversation(s, dp, "t1")
	waitReviewComments(t, func() bool { diffPanelMu.Lock(); defer diffPanelMu.Unlock(); return !dp.commentBatch })
	diffPanelMu.Lock()
	defer diffPanelMu.Unlock()
	if dp.comments[0].added || dp.comments[0].attachmentID != "" {
		t.Fatal("限额失败应保留未添加评论")
	}
}

func TestReviewCommentsStayInOriginThread(t *testing.T) {
	s, client, dp, key, content := reviewCommentsSetup(t)
	addReviewTestComment(t, dp, key, content, editor.DiffLineRange{Side: editor.DiffNew, Start: 1, End: 1}, "来源会话")
	s.selectThread("t2")
	reviewCommentsAddToConversation(s, dp, "t1")
	waitReviewCommentsAdded(t, s, dp, "t1", 1)
	if len(client.uploads) != 0 {
		t.Fatal("添加审阅评论附件时不应立即上传")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.attachments) != 0 || len(s.drafts["t1"].Attachments) != 1 {
		t.Fatal("评论附件进入了错误的会话")
	}
}

func TestReviewCommentsBatchRevalidatesUnopenedFile(t *testing.T) {
	s, client, dp, key, content := reviewCommentsSetup(t)
	addReviewTestComment(t, dp, key, content, editor.DiffLineRange{Side: editor.DiffNew, Start: 1, End: 1}, "后台变更")
	_, next := reviewFixture()
	next.HeadRevision = "next"
	next.File.NewText = "package main\nvar a = 3\nvar a = 2\n"
	client.SetReviewSnapshot("t1", "turn", "turn-1", "a.go", next)
	reviewCommentsAddToConversation(s, dp, "t1")
	waitReviewComments(t, func() bool { diffPanelMu.Lock(); defer diffPanelMu.Unlock(); return !dp.commentBatch })
	diffPanelMu.Lock()
	defer diffPanelMu.Unlock()
	if !dp.comments[0].stale || dp.comments[0].added || dp.comments[0].lines.Start != 1 {
		t.Fatal("批量添加未核对原位置")
	}
}

func TestReviewCommentsOriginChangesDuringValidation(t *testing.T) {
	for _, change := range []string{"thread", "workspace", "close"} {
		t.Run(change, func(t *testing.T) {
			s, client, dp, key, content := reviewCommentsSetup(t)
			started, release := make(chan struct{}), make(chan struct{})
			client.get = func(ctx context.Context, tid, scope, turn, path string) (ReviewSnapshot, error) {
				close(started)
				select {
				case <-release:
				case <-ctx.Done():
					return ReviewSnapshot{}, ctx.Err()
				}
				return client.FakeClient.ReviewGet(ctx, tid, scope, turn, path)
			}
			addReviewTestComment(t, dp, key, content, editor.DiffLineRange{Side: editor.DiffNew, Start: 1, End: 1}, "固定来源")
			reviewCommentsAddToConversation(s, dp, "t1")
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("没有重新校验评论")
			}
			switch change {
			case "thread":
				s.selectThread("t2")
			case "workspace":
				s.mu.Lock()
				s.projects[0].Path = "/other-workspace"
				s.mu.Unlock()
			case "close":
				s.close()
			}
			close(release)
			if change == "thread" {
				waitReviewCommentsAdded(t, s, dp, "t1", 1)
				if len(client.uploads) != 0 {
					t.Fatal("添加审阅评论附件时不应立即上传")
				}
				s.mu.Lock()
				defer s.mu.Unlock()
				if len(s.attachments) != 0 || len(s.drafts["t1"].Attachments) != 1 {
					t.Fatal("校验期间切会话导致附件串入当前会话")
				}
				return
			}
			waitReviewComments(t, func() bool { diffPanelMu.Lock(); defer diffPanelMu.Unlock(); return !dp.commentBatch })
			select {
			case request := <-client.uploads:
				request.finish <- nil
				t.Fatal("来源失效后仍上传评论")
			default:
			}
		})
	}
}

func TestReviewReadMarkerInvalidatesOnContentChange(t *testing.T) {
	key := reviewDiffKey{workspace: "/workspace", scope: "turn", path: "a.go", head: "head"}
	file := ReviewFile{Path: "a.go", NewHash: "one"}
	dp := &diffPanelState{}
	readKey := reviewReadKey(key, file)
	toggleReviewRead(dp, readKey)
	file.NewHash = "two"
	if slices.Contains(dp.readKeys, reviewReadKey(key, file)) {
		t.Fatal("新内容仍被标为已读")
	}
	file.NewHash, file.OldHash = "", "deleted-one"
	oldKey := reviewReadKey(key, file)
	file.OldHash = "deleted-two"
	if oldKey == reviewReadKey(key, file) {
		t.Fatal("删除文件未使用旧侧指纹")
	}
	otherWorkspace := key
	otherWorkspace.workspace = "/other"
	if readKey == reviewReadKey(otherWorkspace, ReviewFile{NewHash: "one"}) {
		t.Fatal("已读跨工作区串用")
	}
}

func TestReviewReadMarkerPersistsPerScope(t *testing.T) {
	s, _, dp, key, _ := reviewCommentsSetup(t)
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	WithUIStatePersistence()(s)
	file := ReviewFile{Path: "a.go", NewHash: "same"}
	turnKey := reviewReadKey(key, file)
	key.scope = "session"
	sessionKey := reviewReadKey(key, file)
	toggleReviewRead(dp, turnKey)
	rememberReviewPreference(s, dp, "t1")
	waitUIStateWrites()
	if err := saveUIState(UIState{SidebarWidth: 300}); err != nil {
		t.Fatal(err)
	}
	restored := &diffPanelState{}
	loadReviewPreference(s, restored, "t1")
	if !slices.Contains(restored.readKeys, turnKey) || slices.Contains(restored.readKeys, sessionKey) {
		t.Fatal("已读没有恢复或跨作用域串用")
	}
	toggleReviewRead(restored, turnKey)
	rememberReviewPreference(s, restored, "t1")
	waitUIStateWrites()
	again := &diffPanelState{}
	loadReviewPreference(s, again, "t1")
	if len(again.readKeys) != 0 {
		t.Fatal("取消已读未持久化")
	}
}

func TestReviewSelectedFileRestored(t *testing.T) {
	s, client, dp, _, _ := reviewCommentsSetup(t)
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	WithUIStatePersistence()(s)
	selectReviewFile(s, dp, "t1", "a.go", reviewHost{})
	waitUIStateWrites()
	restarted := newChatState(client)
	restarted.selectedThreadID = "t1"
	WithUIStatePersistence()(restarted)
	t.Cleanup(restarted.close)
	restored := getDiffPanelState(restarted)
	restarted.loadDiff("t1", "")
	waitReviewComments(t, func() bool {
		diffPanelMu.Lock()
		defer diffPanelMu.Unlock()
		return restored.requestGen > 0 && !restored.loading && restored.selectedPath == "a.go"
	})
	data, err := os.ReadFile(uiStatePath())
	if err != nil || strings.Contains(string(data), "OldText") || strings.Contains(string(data), "var a") || strings.Contains(string(data), "comments") {
		t.Fatalf("偏好保存了正文或评论: %s %v", data, err)
	}
}

func TestReviewReadMarkerEvictsOldest(t *testing.T) {
	dp := &diffPanelState{}
	for i := 0; i <= reviewReadMarkerLimit; i++ {
		toggleReviewRead(dp, fmt.Sprint(i))
	}
	if len(dp.readKeys) != reviewReadMarkerLimit || dp.readKeys[0] != "1" || dp.readKeys[len(dp.readKeys)-1] != fmt.Sprint(reviewReadMarkerLimit) {
		t.Fatal("没有按最旧顺序限制已读条目")
	}
}

func TestReviewCommentPopoverAndReadButton(t *testing.T) {
	fake := NewFakeClient()
	list, full := reviewFixture()
	fake.SetReviewSnapshot("t1", "turn", "", "", list)
	fake.SetReviewSnapshot("t1", "turn", "turn-1", "a.go", full)
	_, tt, dp := newReviewTester(t, fake)
	clickText(t, tt, "标记为已查看")
	diffPanelMu.Lock()
	selected := dp.selectedPath
	readCount := len(dp.readKeys)
	diffPanelMu.Unlock()
	if selected != "" || readCount != 1 {
		t.Fatal("勾选已读不应选择文件或读取全文")
	}
	clickText(t, tt, "a.go")
	waitFor(t, tt, func() bool { return len(dp.views) == 1 })
	tt.Advance(DurSheet + 50*time.Millisecond)
	var view *reviewDiffView
	for _, item := range dp.views {
		view = item
	}
	if !view.state.LineSelection || view.state.OnLineSelection == nil || view.state.OnGutterButton == nil {
		t.Fatal("没有开启评论行选择")
	}
	view.state.OnGutterButton(editor.DiffLineRange{Side: editor.DiffOld, Start: 1, End: 1})
	tt.Frame()
	tt.Advance(DurBase + 50*time.Millisecond)
	if err := tt.Click("评论"); err != nil {
		t.Fatal(err)
	}
	tt.Type("删除侧行内评论")
	tt.Frame()
	clickText(t, tt, "添加")
	tt.Advance(DurBase + 50*time.Millisecond)
	if !hasText(tt, "删除侧行内评论") || !hasText(tt, "添加到对话 1") {
		t.Fatal("评论注解或批量入口不可见")
	}
	diffPanelMu.Lock()
	if len(dp.comments) != 1 || dp.comments[0].lines.Side != editor.DiffOld {
		t.Error("浮层评论丢失旧侧坐标")
	}
	diffPanelMu.Unlock()
	if marks := view.state.ScrollMarks; len(marks) != 1 || marks[0].Side != editor.DiffOld || marks[0].Start != 1 || marks[0].End != 2 {
		t.Fatalf("滚动条没有标出评论行: %+v", marks)
	}
	clickText(t, tt, "展开评论")
	tt.Advance(DurBase + 50*time.Millisecond)
	if len(view.state.Annotations) != 1 || view.state.Annotations[0].Height != ControlLG*4 {
		t.Fatal("评论没有展开")
	}
	clickText(t, tt, "收起评论")
	tt.Advance(DurBase + 50*time.Millisecond)
	clickText(t, tt, "删除评论")
	if !hasText(tt, "确认删除") {
		t.Fatal("点击删除评论后应显示二次确认按钮")
	}
	clickText(t, tt, "确认删除")
	tt.Advance(DurBase + 50*time.Millisecond)
	if hasText(tt, "添加到对话 1") {
		t.Fatal("删除后批量入口应消失")
	}
	if len(view.state.ScrollMarks) != 0 {
		t.Fatal("删除评论后滚动条标记应消失")
	}
	assertReviewReactivityClean(t, tt)
}

func assertReviewReactivityClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	assertReactiveClean(t, tt, "diff_panel.go", "diff_rows.go", "review_comments.go", "review_diff_view.go", "review_scope.go", "git_pr_ui.go")
}

func TestReviewReadButtonSettles(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		t.Run(fmt.Sprint(reduce), func(t *testing.T) {
			setAppReduceMotion(t, reduce)
			read := ui.NewSignal(false)
			tt := ui.NewTesterWith(func() {
				renderReviewReadButton("a.go", read.Get, func() bool { return true }, func() { read.Set(!read.Peek()) })
			}, 320, 100, ui.TesterOptions{ReduceMotion: reduce})
			tt.Frame()
			clickText(t, tt, "标记为已查看")
			tt.Frame()
			if _, ok := tt.Find("标记为未查看"); !ok || !read.Peek() {
				t.Fatal("点击后没有变为已查看")
			}
			// 动画结束后界面静止，不得继续请求下一帧。
			tt.Advance(DurSlow)
			tt.Frame()
			if tt.FrameRequested() {
				t.Fatal("已查看动画结束后仍在请求下一帧")
			}
		})
	}
}

func TestReviewCommentEditKeepsIDAndRejectsEmpty(t *testing.T) {
	_, _, dp, key, content := reviewCommentsSetup(t)
	lines1 := editor.DiffLineRange{Side: editor.DiffNew, Start: 1, End: 1}
	lines2 := editor.DiffLineRange{Side: editor.DiffOld, Start: 1, End: 1}
	addReviewTestComment(t, dp, key, content, lines1, "第一条评论")
	addReviewTestComment(t, dp, key, content, lines2, "第二条评论")

	diffPanelMu.Lock()
	orig := *dp.comments[0]
	diffPanelMu.Unlock()

	saveReviewCommentDraft(dp, &reviewCommentDraft{key: key, lines: lines1, original: orig.original, body: "未添加的新草稿"})

	dp.commentDraft = &reviewCommentDraft{
		editID:   int(orig.id),
		key:      orig.key,
		lines:    orig.lines,
		original: orig.original,
		body:     "  \n\t ",
		open:     true,
	}
	if addReviewComment(dp, *dp.commentDraft) {
		t.Fatal("空白编辑正文不应保存")
	}

	dp.commentDraft.body = "编辑一半取消"
	saveReviewCommentDraft(dp, dp.commentDraft)
	if got := dp.commentDrafts[reviewCommentDraftKey{key: key, lines: lines1}]; got != "未添加的新草稿" {
		t.Fatalf("编辑态草稿污染了新评论草稿: %q", got)
	}

	dp.commentDraft.body = "  已修改正文  "
	if !addReviewComment(dp, *dp.commentDraft) {
		t.Fatal("编辑保存失败")
	}
	if dp.commentDraft.editID != 0 {
		t.Fatalf("保存后 editID 未清空: %d", dp.commentDraft.editID)
	}

	diffPanelMu.Lock()
	defer diffPanelMu.Unlock()
	if len(dp.comments) != 2 {
		t.Fatalf("编辑后评论数量变化: %d", len(dp.comments))
	}
	got := dp.comments[0]
	if got.id != orig.id || got.key != orig.key || got.lines != orig.lines || got.original != orig.original || got.body != "已修改正文" {
		t.Fatalf("编辑后评论状态错误: %+v (原=%+v)", *got, orig)
	}
	if dp.comments[1].body != "第二条评论" {
		t.Fatalf("无关评论被修改: %q", dp.comments[1].body)
	}
}

func TestReviewCommentEditPopover(t *testing.T) {
	fake := NewFakeClient()
	list, full := reviewFixture()
	fake.SetReviewSnapshot("t1", "turn", "", "", list)
	fake.SetReviewSnapshot("t1", "turn", "turn-1", "a.go", full)
	s, tt, dp := newReviewTester(t, fake)

	clickText(t, tt, "a.go")
	waitFor(t, tt, func() bool { return len(dp.views) == 1 })
	tt.Advance(DurSheet + 50*time.Millisecond)

	key := reviewKey(s, "t1", list, "a.go")
	addReviewTestComment(t, dp, key, *full.File, editor.DiffLineRange{Side: editor.DiffOld, Start: 1, End: 1}, "原始评论正文")
	diffPanelMu.Lock()
	origID := dp.comments[0].id
	diffPanelMu.Unlock()
	invalidateGitPaneArea(s, "pane")
	tt.Frame()
	if !hasText(tt, "原始评论正文") {
		t.Fatal("未显示原评论")
	}

	// 确认删除态不显示「编辑」按钮。
	clickText(t, tt, "删除评论")
	if _, ok := tt.AccessNamed("编辑"); ok {
		t.Fatal("确认删除状态不应显示编辑按钮")
	}
	clickText(t, tt, "取消删除")
	if _, ok := tt.AccessNamed("编辑"); !ok {
		t.Fatal("取消删除后应恢复编辑按钮")
	}

	// 点击「编辑」应打开浮层并预填原文；点外部取消则原评论不变。
	clickText(t, tt, "编辑")
	tt.Advance(DurBase + 50*time.Millisecond)
	if dp.commentDraft == nil || !dp.commentDraft.open || dp.commentDraft.editID != int(origID) || dp.commentDraft.body != "原始评论正文" {
		t.Fatalf("点击编辑后草稿预填错误: %+v", dp.commentDraft)
	}
	tt.ClickAt(ui.Point{X: 1, Y: 1})
	tt.Frame()
	tt.Advance(DurBase + 50*time.Millisecond)
	diffPanelMu.Lock()
	bodyAfterCancel := dp.comments[0].body
	diffPanelMu.Unlock()
	if bodyAfterCancel != "原始评论正文" {
		t.Fatalf("取消编辑后原评论变化: %q", bodyAfterCancel)
	}

	// 再次点击「编辑」，修改正文并点击「保存」。
	clickText(t, tt, "编辑")
	tt.Advance(DurBase + 50*time.Millisecond)
	if field, ok := tt.AccessByRole(ui.RoleTextField, "评论"); !ok || field.Value != "原始评论正文" {
		t.Fatalf("评论输入框未显示原文：%+v", field)
	}
	if err := tt.Focus("评论"); err != nil {
		t.Fatal(err)
	}
	tt.Type("·已改")
	tt.Frame()
	clickText(t, tt, "保存")
	tt.Advance(DurBase + 50*time.Millisecond)

	diffPanelMu.Lock()
	count := len(dp.comments)
	got := *dp.comments[0]
	diffPanelMu.Unlock()
	if count != 1 || got.id != origID || !strings.Contains(got.body, "原始评论正文") || !strings.Contains(got.body, "·已改") {
		t.Fatalf("保存编辑后评论异常: count=%d comment=%+v", count, got)
	}
	if dp.commentDraft != nil {
		t.Fatalf("保存编辑后草稿未清空: %+v", dp.commentDraft)
	}
}

func TestReviewLineDragDefersOpenUntilRelease(t *testing.T) {
	_, _, dp, keyA, _ := reviewCommentsSetup(t)
	keyB := keyA
	keyB.path = "b.go"

	dragging := false
	var sel editor.DiffLineRange
	selOK := false
	var opened []editor.DiffLineRange
	begin := func(lines editor.DiffLineRange) {
		opened = append(opened, lines)
	}
	selected := func() (editor.DiffLineRange, bool) { return sel, selOK }
	onSelect := reviewLineSelectionHandler(func() bool { return dragging }, selected, begin)

	// 1. 拖动中：选区多次变化与跨帧期间均不打开草稿。
	handleReviewLineDragFrame(dp, keyA, dragging, selected, begin)
	dragging = true
	sel = editor.DiffLineRange{Side: editor.DiffNew, Start: 0, End: 0}
	selOK = true
	onSelect(sel)
	handleReviewLineDragFrame(dp, keyA, dragging, selected, begin)
	handleReviewLineDragFrame(dp, keyB, false, selected, begin)

	sel = editor.DiffLineRange{Side: editor.DiffNew, Start: 0, End: 1}
	onSelect(sel)
	handleReviewLineDragFrame(dp, keyA, dragging, selected, begin)
	if len(opened) != 0 {
		t.Fatalf("拖动中不应打开草稿: %+v", opened)
	}

	// 2. 松手那一帧：用最终选区打开一次，之后静止帧不再重复打开。
	dragging = false
	handleReviewLineDragFrame(dp, keyB, false, selected, begin)
	handleReviewLineDragFrame(dp, keyA, dragging, selected, begin)
	if want := []editor.DiffLineRange{{Side: editor.DiffNew, Start: 0, End: 1}}; !slices.Equal(opened, want) {
		t.Fatalf("松手后打开选区错误: got=%+v want=%+v", opened, want)
	}
	handleReviewLineDragFrame(dp, keyA, dragging, selected, begin)
	if len(opened) != 1 {
		t.Fatalf("松手后下一帧不应重复打开: %+v", opened)
	}

	// 3. 松手时若无有效选区，仅清理拖动状态，不打开草稿。
	dragging = true
	handleReviewLineDragFrame(dp, keyA, dragging, selected, begin)
	dragging = false
	selOK = false
	handleReviewLineDragFrame(dp, keyA, dragging, selected, begin)
	if len(opened) != 1 {
		t.Fatalf("无有效选区时不应打开草稿: %+v", opened)
	}

	// 4. 单击行号（非拖动）：OnLineSelection 立即打开草稿。
	clickLine := editor.DiffLineRange{Side: editor.DiffOld, Start: 1, End: 1}
	onSelect(clickLine)
	if len(opened) != 2 || opened[1] != clickLine {
		t.Fatalf("单击行号未立即打开草稿: %+v", opened)
	}

	// 5. 清空选区回调（mygo #3150）：零值且无选区时不触发打开，真实选中旧侧第 0 行时正常触发。
	sel = editor.DiffLineRange{}
	selOK = false
	onSelect(editor.DiffLineRange{})
	if len(opened) != 2 {
		t.Fatalf("清空选区时不应打开草稿: %+v", opened)
	}
	sel = editor.DiffLineRange{Side: editor.DiffOld, Start: 0, End: 0}
	selOK = true
	onSelect(sel)
	if len(opened) != 3 || opened[2] != sel {
		t.Fatalf("选中旧侧第 0 行未打开草稿: %+v", opened)
	}
}

func TestReviewLineDragConfigureClickAndGutter(t *testing.T) {
	fake := NewFakeClient()
	list, full := reviewFixture()
	fake.SetReviewSnapshot("t1", "turn", "", "", list)
	fake.SetReviewSnapshot("t1", "turn", "turn-1", "a.go", full)
	_, tt, dp := newReviewTester(t, fake)

	clickText(t, tt, "a.go")
	waitFor(t, tt, func() bool { return len(dp.views) == 1 })
	tt.Advance(DurSheet + 50*time.Millisecond)

	var view *reviewDiffView
	for _, item := range dp.views {
		view = item
	}
	if view == nil || !view.state.LineSelection || view.state.OnLineSelection == nil || view.state.OnGutterButton == nil {
		t.Fatal("没有加载 diff 视图或行选择回调")
	}

	lineNew := editor.DiffLineRange{Side: editor.DiffNew, Start: 1, End: 1}
	view.state.OnLineSelection(lineNew)
	tt.Frame()
	tt.Advance(DurBase + 50*time.Millisecond)
	if dp.commentDraft == nil || !dp.commentDraft.open || dp.commentDraft.lines != lineNew {
		t.Fatalf("单击行选择未立即打开草稿: %+v", dp.commentDraft)
	}

	tt.ClickAt(ui.Point{X: 1, Y: 1})
	tt.Frame()
	tt.Advance(DurBase + 50*time.Millisecond)
	if dp.commentDraft != nil && dp.commentDraft.open {
		t.Fatal("点击外部后草稿未关闭")
	}

	lineOld := editor.DiffLineRange{Side: editor.DiffOld, Start: 1, End: 1}
	view.state.OnGutterButton(lineOld)
	tt.Frame()
	tt.Advance(DurBase + 50*time.Millisecond)
	if dp.commentDraft == nil || !dp.commentDraft.open || dp.commentDraft.lines != lineOld {
		t.Fatalf("点击行号加号未立即打开草稿: %+v", dp.commentDraft)
	}
}
