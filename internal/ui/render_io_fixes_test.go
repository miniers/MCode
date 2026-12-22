package mcodeui

import (
	"bytes"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/config"
)

func testGoroutineID() uint64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	line := buf[:n]
	const prefix = "goroutine "
	if !bytes.HasPrefix(line, []byte(prefix)) {
		return 0
	}
	rest := line[len(prefix):]
	end := bytes.IndexByte(rest, ' ')
	if end <= 0 {
		return 0
	}
	id, err := strconv.ParseUint(string(rest[:end]), 10, 64)
	if err != nil {
		return 0
	}
	return id
}

func TestRenderDoesNotLoadConfigSync(t *testing.T) {
	dataDir := settingsTestDir(t)
	t.Setenv("MCODE_DATA", dataDir)

	oldLoad := loadFallbackConfigFunc
	oldNow := fallbackConfigNow
	oldSnap := fallbackConfigCache.Swap(nil)
	t.Cleanup(func() {
		deadline := time.Now().Add(2 * time.Second)
		for fallbackConfigInFlight.Load() && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		loadFallbackConfigFunc = oldLoad
		fallbackConfigNow = oldNow
		fallbackConfigCache.Store(oldSnap)
	})

	var (
		clockMu sync.Mutex
		curNow  = time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	)
	fallbackConfigNow = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curNow
	}

	var (
		renderGID  atomic.Uint64
		syncCalls  atomic.Int32
		totalCalls atomic.Int32
	)
	loadCh := make(chan struct{}, 8)
	loadFallbackConfigFunc = func(dir string) (config.Config, error) {
		if gid := renderGID.Load(); gid != 0 && testGoroutineID() == gid {
			syncCalls.Add(1)
		}
		call := totalCalls.Add(1)
		select {
		case loadCh <- struct{}{}:
		default:
		}
		cfg := config.Defaults()
		cfg.Session.ComposerSendKey = config.ComposerSendKeyEnter
		if call == 1 {
			cfg.Session.ComposerSendKey = config.ComposerSendKeyShiftEnter
		}
		return cfg, nil
	}

	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)

	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		renderGID.Store(testGoroutineID())
		snap := &composerSnapCache{s: s}
		ui.Text(func() string {
			return snap.Get().sendKey
		})
	}, 1000, 700)

	select {
	case <-loadCh:
	case <-time.After(2 * time.Second):
		t.Fatal("等待首次后台加载配置超时")
	}
	waitFor(t, tt, func() bool {
		return tt.HasText(config.ComposerSendKeyShiftEnter) && !fallbackConfigInFlight.Load()
	})

	s.publishComposerAux()
	tt.Frame()
	if got := totalCalls.Load(); got != 1 || fallbackConfigInFlight.Load() {
		t.Fatalf("缓存到期前应复用首次加载的配置，got %d 次加载", got)
	}

	// 推进缓存时钟，再通过信号让已挂载的输入框重新读取配置。
	clockMu.Lock()
	curNow = curNow.Add(2500 * time.Millisecond)
	clockMu.Unlock()
	s.publishComposerAux()
	tt.Advance(2500 * time.Millisecond)

	select {
	case <-loadCh:
	case <-time.After(2 * time.Second):
		t.Fatal("推进时钟超过 2 秒后等待后台重新加载配置超时")
	}
	waitFor(t, tt, func() bool {
		return tt.HasText(config.ComposerSendKeyEnter) && !fallbackConfigInFlight.Load()
	})

	if got := syncCalls.Load(); got != 0 {
		t.Fatalf("渲染线程不应同步调用 config.Load，got %d 次", got)
	}
	if got := totalCalls.Load(); got < 2 {
		t.Fatalf("推进时钟超过 2 秒后应触发至少 2 次后台加载，got %d 次", got)
	}
}

func TestToolDiffStatCached(t *testing.T) {
	toolParseCacheReset()
	toolDiffStatCacheMu.Lock()
	toolDiffStatCache = make(map[toolDiffStatCacheKey]toolDiffStatCacheEntry, 128)
	toolDiffStatCacheMu.Unlock()

	oldCompute := toolCallDiffStatCompute
	t.Cleanup(func() {
		toolCallDiffStatCompute = oldCompute
		toolDiffStatCacheMu.Lock()
		toolDiffStatCache = make(map[toolDiffStatCacheKey]toolDiffStatCacheEntry, 128)
		toolDiffStatCacheMu.Unlock()
	})

	var parseCalls atomic.Int32
	toolCallDiffStatCompute = func(m Message) (int, int) {
		parseCalls.Add(1)
		return toolCallDiffStatUncached(m)
	}

	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	m := Message{
		ID:        "diff-cache-1",
		Role:      "tool",
		ToolName:  "edit_file",
		ToolInput: `{"file_path":"a.go","old_string":"a","new_string":"a\nb\nc"}`,
	}

	var renderCount int
	refresh := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		ui.Dynamic(func() {
			_ = refresh.Get()
			renderCount++
			renderToolChip(s, m, nil)
		})
	}, 800, 600)

	refresh.Set(true)
	tt.Frame()

	if renderCount < 2 {
		t.Fatalf("应至少渲染 2 次工具胶囊，got %d", renderCount)
	}
	if got := parseCalls.Load(); got != 1 {
		t.Fatalf("同一条消息连续渲染两帧时 diff 解析应只发生 1 次，got %d", got)
	}
	if !hasText(tt, "+2") {
		t.Fatalf("应渲染缓存的 diff 统计 +2，got %q", tt.Texts())
	}
}

func TestToolOutputExpandTruncated(t *testing.T) {
	// 构造刚好超过折叠阈值与展开上限的最小载荷：
	// 1) 字节上限用例采用带空格的多行文本，避免单行无空格在 CoreText 逐行断词与校验路径上耗时数秒；
	// 2) 行数上限用例采用短行多行文本，单独覆盖行数截断。
	wordLine := strings.Repeat("aaaaaaaa ", 110) + "\n"
	byteTarget := toolOutputExpandedMaxBytes + 1024
	byteLines := (byteTarget + len(wordLine) - 1) / len(wordLine)
	cases := []struct {
		name string
		text string
	}{
		{
			name: "bytes",
			text: strings.Repeat(wordLine, byteLines)[:byteTarget],
		},
		{
			name: "lines",
			text: strings.Repeat("a\n", toolOutputExpandedMaxLines+10),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newChatState(NewFakeClient())
			t.Cleanup(s.close)
			m := Message{ID: "expand-trunc-" + tc.name, Role: "tool", Text: tc.text}

			tt := ui.NewTester(func() {
				s.bindUIContext(ui.Current())
				renderToolDetail(s, m)
			}, 800, 600)

			if !hasText(tt, "展开全部") {
				t.Fatalf("超长输出折叠时应显示「展开全部」，got %q", tt.Texts())
			}
			clickText(t, tt, "展开全部")
			waitFor(t, tt, func() bool {
				return hasText(tt, toolOutputTruncatedNotice)
			})

			for _, txt := range tt.Texts() {
				if len(txt) > toolOutputExpandedMaxBytes {
					t.Fatalf("展开后渲染文本字节数 %d 超过上限 %d", len(txt), toolOutputExpandedMaxBytes)
				}
				if lines := strings.Count(txt, "\n") + 1; lines > toolOutputExpandedMaxLines {
					t.Fatalf("展开后渲染文本行数 %d 超过上限 %d", lines, toolOutputExpandedMaxLines)
				}
			}
		})
	}
}

func TestToolOutputExpandLongUnbrokenLine(t *testing.T) {
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	m := Message{
		ID:   "expand-long-unbroken",
		Role: "tool",
		Text: strings.Repeat("a", 500_000),
	}

	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		renderToolDetail(s, m)
	}, 800, 600)

	if !hasText(tt, "展开全部") {
		t.Fatalf("超长输出折叠时应显示「展开全部」，got %q", tt.Texts())
	}
	clickText(t, tt, "展开全部")
	waitFor(t, tt, func() bool {
		return hasText(tt, toolOutputTruncatedNotice)
	})
}

func TestToolOutputLongRunCopiesOriginal(t *testing.T) {
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	want := "输出：\n" + strings.Repeat("abcdefghij", 500)
	m := Message{ID: "expand-copy-long-run", Role: "tool", Text: want}

	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		renderToolDetail(s, m)
	}, 800, 600)

	clickText(t, tt, "展开全部")
	waitFor(t, tt, func() bool {
		return !hasText(tt, "展开全部")
	})

	r, ok := tt.Find(want)
	if !ok {
		t.Fatalf("展开后应渲染不含多余换行的原文，got %q", tt.Texts())
	}
	// 高度超过两行说明长串确实换行了，而不是单行溢出后被裁掉。
	if r.X < 0 || r.X+r.W > 800 || r.H < 60 {
		t.Fatalf("长串应在容器宽度内换行，got %+v", r)
	}

	tt.ClickAt(ui.Point{X: r.X + 2, Y: r.Y + 2})
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(ui.Cmd, ui.KeyC)
	if got := tt.Clipboard(); got != want {
		t.Fatalf("复制内容应等于原文，got %d 字节 %q", len(got), got)
	}
	assertReactiveClean(t, tt, "timeline_rows_tool")
}
