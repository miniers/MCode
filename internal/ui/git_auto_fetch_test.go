package mcodeui

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"mcode/internal/config"
	"mcode/internal/git"
)

// gitAutoFetchSetup 返回带已缓存 Git 状态的窗口状态；root 每个用例唯一，避免全局节流表串扰。
func gitAutoFetchSetup(t *testing.T, remote string) (*chatState, *gitPaneFakeClient) {
	t.Helper()
	s, ps, client := gitPaneTestState(t)
	hs := getChatHeaderState(s)
	chatHeaderMu.Lock()
	hs.git[ps.threadID] = GitState{WorkDir: t.TempDir(), RemoteURL: remote}
	chatHeaderMu.Unlock()
	return s, client
}

func gitAutoFetchCalls(client *gitPaneFakeClient) int {
	client.paneMu.Lock()
	defer client.paneMu.Unlock()
	n := 0
	for _, call := range client.calls {
		if call == "fetch" {
			n++
		}
	}
	return n
}

func TestGitAutoFetchTriggersOnce(t *testing.T) {
	s, client := gitAutoFetchSetup(t, "git@example.com:a/b.git")
	if !s.gitAutoFetch() {
		t.Fatal("开关开启且有远端时应发起抓取")
	}
	gitPaneWait(t, func() bool { return gitAutoFetchCalls(client) == 1 })
}

func TestGitAutoFetchDisabled(t *testing.T) {
	s, client := gitAutoFetchSetup(t, "git@example.com:a/b.git")
	off := false
	cfg := config.Defaults()
	cfg.SourceControl.AutoFetch = &off
	setChatSettings(s, &SettingsState{cfg: cfg})
	t.Cleanup(func() { setChatSettings(s, nil) })
	if s.gitAutoFetch() || gitAutoFetchCalls(client) != 0 {
		t.Fatal("开关关闭时不应抓取")
	}
}

func TestGitAutoFetchNoRemote(t *testing.T) {
	s, client := gitAutoFetchSetup(t, "")
	if s.gitAutoFetch() || gitAutoFetchCalls(client) != 0 {
		t.Fatal("无远端时不应抓取")
	}
}

func TestGitAutoFetchThrottled(t *testing.T) {
	s, client := gitAutoFetchSetup(t, "git@example.com:a/b.git")
	if !s.gitAutoFetch() {
		t.Fatal("首次应发起抓取")
	}
	gitPaneWait(t, func() bool { return gitAutoFetchCalls(client) == 1 })
	if s.gitAutoFetch() {
		t.Fatal("5 分钟内重复触发不应再次抓取")
	}
	if got := gitAutoFetchCalls(client); got != 1 {
		t.Fatalf("GitFetch 调用 %d 次，want 1", got)
	}
}

func TestGitAutoFetchClaimWindow(t *testing.T) {
	root := t.TempDir()
	now := time.Unix(1000, 0)
	if !gitAutoFetchClaim(root, now) || gitAutoFetchClaim(root, now.Add(4*time.Minute)) || !gitAutoFetchClaim(root, now.Add(5*time.Minute)) {
		t.Fatal("节流窗口应为 5 分钟")
	}
}

func TestGitAutoFetchUnchangedSkipsPublish(t *testing.T) {
	oldNow := gitAutoFetchNow
	now := time.Unix(10000, 0)
	gitAutoFetchNow = func() time.Time { return now }
	t.Cleanup(func() { gitAutoFetchNow = oldNow })

	s, client := gitAutoFetchSetup(t, "git@example.com:a/b.git")
	s.mu.Lock()
	tid := s.selectedThreadID
	s.mu.Unlock()

	dir := s.headerGitState(tid).WorkDir
	initial := GitState{
		WorkDir:     dir,
		RemoteURL:   "git@example.com:a/b.git",
		Branch:      "main",
		HasUpstream: true,
	}
	hs := getChatHeaderState(s)
	chatHeaderMu.Lock()
	hs.git[tid] = initial
	chatHeaderMu.Unlock()

	var stateCalls atomic.Int32
	var stateErr atomic.Pointer[error]
	client.paneMu.Lock()
	client.state = initial
	client.stateHook = func(context.Context) (GitState, error) {
		stateCalls.Add(1)
		if errPtr := stateErr.Load(); errPtr != nil {
			return GitState{}, *errPtr
		}
		client.paneMu.Lock()
		defer client.paneMu.Unlock()
		return client.state, nil
	}
	client.paneMu.Unlock()

	beforeAux := s.composerAuxSignal().Peek()

	// 第一次抓取：git 状态未变，不应发布 composerAux。
	if !s.gitAutoFetch() {
		t.Fatal("第一次应发起自动抓取")
	}
	gitPaneWait(t, func() bool { return stateCalls.Load() >= 1 })
	time.Sleep(20 * time.Millisecond)
	if got := s.composerAuxSignal().Peek(); got != beforeAux {
		t.Fatalf("git 状态未变时不应发布 composerAux: got %d, want %d", got, beforeAux)
	}

	// 第二次抓取：远端领先数变化，应发布 composerAux。
	now = now.Add(git.AutoFetchInterval)
	client.paneMu.Lock()
	client.state.Behind = 2
	client.state.CanFastForward = true
	client.paneMu.Unlock()
	if !s.gitAutoFetch() {
		t.Fatal("冷却后应再次发起自动抓取")
	}
	gitPaneWait(t, func() bool {
		return s.headerGitState(tid).Behind == 2 && s.composerAuxSignal().Peek() == beforeAux+1
	})

	// 第三次抓取：状态仍为 Behind=2，不应发布 composerAux。
	now = now.Add(git.AutoFetchInterval)
	prevCalls := stateCalls.Load()
	if !s.gitAutoFetch() {
		t.Fatal("冷却后应再次发起自动抓取")
	}
	gitPaneWait(t, func() bool { return stateCalls.Load() > prevCalls })
	time.Sleep(20 * time.Millisecond)
	if got := s.composerAuxSignal().Peek(); got != beforeAux+1 {
		t.Fatalf("git 状态未变时不应发布 composerAux: got %d, want %d", got, beforeAux+1)
	}

	// 第四次抓取：获取 Git 状态出错（状态变化），应发布 composerAux。
	now = now.Add(git.AutoFetchInterval)
	boom := errors.New("git state failed")
	stateErr.Store(&boom)
	if !s.gitAutoFetch() {
		t.Fatal("冷却后应再次发起自动抓取")
	}
	gitPaneWait(t, func() bool { return s.composerAuxSignal().Peek() == beforeAux+2 })
}
