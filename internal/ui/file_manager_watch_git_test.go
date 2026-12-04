package mcodeui

import (
	"context"
	"sync"
	"testing"
	"time"
)

// watchGitTestClient 在 watchTestClient 上补充 GitChangedFiles 调用计数。
type watchGitTestClient struct {
	*watchTestClient

	mu       sync.Mutex
	gitCalls map[string]int
}

func newWatchGitTestClient(fake *FakeClient) *watchGitTestClient {
	return &watchGitTestClient{
		watchTestClient: newWatchTestClient(fake),
		gitCalls:        make(map[string]int),
	}
}

func (f *watchGitTestClient) GitChangedFiles(ctx context.Context, threadID string) ([]GitChangedFile, error) {
	f.mu.Lock()
	f.gitCalls[threadID]++
	f.mu.Unlock()
	return f.watchTestClient.GitChangedFiles(ctx, threadID)
}

func (f *watchGitTestClient) gitChangedCalls(threadID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gitCalls[threadID]
}

// generation 变化时重新拉取 Git 改动列表并更新角标缓存，generation 不变时不重复请求。
func TestFileTreeGitReloadsOnGenerationChange(t *testing.T) {
	client := newWatchGitTestClient(treeTestBase())
	client.setChanged([]GitChangedFile{{Path: "a.go", Status: "M"}})

	s, tt := openFileTreeWatchForTest(t, client)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	st := getFileManagerState(s)
	w := fileWatchStateForTest(t, st)
	waitFor(t, tt, func() bool {
		w.mu.Lock()
		inFlight := w.inFlight
		hasGen := w.hasGen
		w.mu.Unlock()
		fileManagerMu.Lock()
		loaded := st.tree != nil && st.tree.gitLoaded
		fileManagerMu.Unlock()
		return !inFlight && hasGen && loaded
	})

	fileManagerMu.Lock()
	_, hasAGo := st.tree.git["a.go"]
	fileManagerMu.Unlock()
	if !hasAGo {
		t.Fatal("首次检查后 tree.git 应包含 a.go")
	}

	callsAfterFirst := client.gitChangedCalls("t1")
	if callsAfterFirst != 1 {
		t.Fatalf("首次检查 GitChangedFiles 调用次数 = %d，期望 1", callsAfterFirst)
	}

	// generation 不变时，第二次检查不调用 GitChangedFiles。
	genCalls := client.generationCalls("t1")
	w.mu.Lock()
	w.lastCheck = time.Now().Add(-2 * fileTreeWatchInterval)
	w.mu.Unlock()
	tt.Frame()
	waitFor(t, tt, func() bool {
		w.mu.Lock()
		inFlight := w.inFlight
		w.mu.Unlock()
		return !inFlight && client.generationCalls("t1") > genCalls
	})
	if got := client.gitChangedCalls("t1"); got != callsAfterFirst {
		t.Fatalf("generation 未变化时不应调用 GitChangedFiles：%d -> %d", callsAfterFirst, got)
	}

	// generation 加一且改动清空后，重新拉取并清除旧角标。
	client.setChanged(nil)
	client.setGeneration("t1", 2)
	genCalls = client.generationCalls("t1")
	w.mu.Lock()
	w.lastCheck = time.Now().Add(-2 * fileTreeWatchInterval)
	w.mu.Unlock()
	tt.Frame()
	waitFor(t, tt, func() bool {
		w.mu.Lock()
		inFlight := w.inFlight
		lastGen := w.lastGen
		w.mu.Unlock()
		return !inFlight && client.generationCalls("t1") > genCalls && lastGen == 2
	})

	if got := client.gitChangedCalls("t1"); got != callsAfterFirst+1 {
		t.Fatalf("generation 变化后 GitChangedFiles 调用次数 = %d，期望 %d", got, callsAfterFirst+1)
	}
	fileManagerMu.Lock()
	_, stillHasAGo := st.tree.git["a.go"]
	fileManagerMu.Unlock()
	if stillHasAGo {
		t.Fatal("generation 变化且改动清空后，tree.git 不应再包含 a.go")
	}
}
