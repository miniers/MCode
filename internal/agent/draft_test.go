package agent

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"mcode/internal/agent/llm"
	"mcode/internal/agent/session"
	"mcode/internal/agent/tools"
	"mcode/internal/harness"
)

// draftClient 区分正常请求与两种总结请求；后台预写会并发调用，需要加锁。
type draftClient struct {
	mu         sync.Mutex
	replies    []*llm.Response
	summary    func(context.Context) (*llm.Response, error)
	turns      []llm.Request
	inBand     []llm.Request
	standalone []llm.Request
}

func isInBandRequest(req llm.Request) bool {
	return strings.HasPrefix(messageText(req.Messages[len(req.Messages)-1]), inBandPrefix)
}

func (c *draftClient) Stream(ctx context.Context, req llm.Request, _ func(llm.Delta)) (*llm.Response, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case isSummaryRequest(req):
		c.standalone = append(c.standalone, req)
		return summaryResponse("standalone"), nil
	case isInBandRequest(req):
		c.inBand = append(c.inBand, req)
		c.mu.Unlock()
		defer c.mu.Lock()
		return c.summary(ctx)
	}
	c.turns = append(c.turns, req)
	response := c.replies[0]
	c.replies = c.replies[1:]
	return response, nil
}

// cachedReply 返回命中缓存、上下文为 tokens 的响应。
func cachedReply(tokens int, reason string, calls ...llm.ToolCall) *llm.Response {
	response := reply(reason, calls...)
	response.Usage = llm.Usage{Input: 1000, CacheRead: tokens - 1000}
	return response
}

func goodSummary(context.Context) (*llm.Response, error) {
	response := summaryResponse(summaryHeading + "\nship it")
	response.Usage = llm.Usage{Input: 10, CacheRead: 100, Output: 5}
	return response, nil
}

func draftOptions(client llm.Client, store *session.Store, compactor *Compactor, events *[]harness.Event) Options {
	return Options{Client: client, Model: "m", Effort: "high", System: "main system", Store: store, SessionID: "draft", ContextWindow: 1000000,
		CompactAt: func() int { return 100000 }, Compactor: compactor, Tools: []tools.Tool{testTool("read")},
		Emit: func(event harness.Event) { *events = append(*events, event) }}
}

func TestDraftLead(t *testing.T) {
	for _, tc := range []struct{ limit, want int }{{240000, 30000}, {160000, 30000}, {102400, 20480}, {48000, 9600}} {
		if got := draftLead(tc.limit); got != tc.want {
			t.Fatalf("draftLead(%d) = %d, want %d", tc.limit, got, tc.want)
		}
	}
}

// 接近触发点时后台预写，到触发点直接换上，预写之后的消息原样保留，用量只计一次。
func TestDraftSwappedInAtTrigger(t *testing.T) {
	store, compactor := session.NewStore(t.TempDir()), &Compactor{}
	client := &draftClient{summary: goodSummary, replies: []*llm.Response{
		cachedReply(85000, "tool_use", call("1", "read", `{}`)),
		cachedReply(110000, "tool_use", call("2", "read", `{}`)),
		cachedReply(30000, "stop"),
	}}
	appendHistory(t, store, "draft", textMessage("user", "old"), textMessage("assistant", strings.Repeat("a", 120000)))
	var events []harness.Event
	if err := Run(context.Background(), draftOptions(client, store, compactor, &events), "go", nil); err != nil {
		t.Fatal(err)
	}
	if len(client.inBand) != 1 || len(client.standalone) != 0 || len(client.turns) != 3 {
		t.Fatalf("inBand=%d standalone=%d turns=%d", len(client.inBand), len(client.standalone), len(client.turns))
	}
	// 总结请求必须与同一时刻的正常请求前缀完全一致，否则命中不了缓存。
	draft, normal := client.inBand[0], client.turns[1]
	if draft.System != normal.System || draft.Effort != normal.Effort || !reflect.DeepEqual(draft.Tools, normal.Tools) ||
		!reflect.DeepEqual(draft.Messages[:len(draft.Messages)-1], normal.Messages) {
		t.Fatalf("预写请求没有沿用原前缀")
	}
	last := client.turns[2].Messages
	if !isSummaryMessage(last[0]) || !strings.Contains(messageText(last[0]), "ship it") || last[len(last)-1].ToolCallID != "2" {
		t.Fatalf("messages = %+v", last)
	}
	entries, err := store.Load("draft")
	if err != nil {
		t.Fatal(err)
	}
	if got := historyFromEntries(entries); !reflect.DeepEqual(got[:len(got)-1], last) {
		t.Fatalf("重建的历史与实际发送的不一致：%+v", got)
	}
	var usage *harness.Usage
	for _, event := range events {
		if event.Type == harness.EventUsage {
			usage = event.Usage
		}
	}
	if usage.InputTokens != 85000+110000+30000+110 || usage.OutputTokens != 5 {
		t.Fatalf("usage = %+v", usage)
	}
}

// 回合结束时开始预写，下一轮到触发点直接使用；用户中断不影响已经开始的预写。
func TestDraftSurvivesTurns(t *testing.T) {
	store, compactor := session.NewStore(t.TempDir()), &Compactor{}
	release := make(chan struct{})
	client := &draftClient{replies: []*llm.Response{cachedReply(105000, "stop"), cachedReply(5000, "stop")}, summary: func(ctx context.Context) (*llm.Response, error) {
		select {
		case <-release:
			return goodSummary(ctx)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
	var events []harness.Event
	ctx, cancel := context.WithCancel(context.Background())
	opts := draftOptions(client, store, compactor, &events)
	if err := Run(ctx, opts, strings.Repeat("a", 120000), nil); err != nil {
		t.Fatal(err)
	}
	cancel()
	close(release)
	// 新一轮读回历史，估算值要超过触发点才会压缩。
	opts.CompactAt = func() int { return 1 }
	opts.ContextWindow = 40000
	if err := Run(context.Background(), opts, strings.Repeat("b", 4000), nil); err != nil {
		t.Fatal(err)
	}
	if len(client.inBand) != 1 || len(client.standalone) != 0 || !isSummaryMessage(client.turns[1].Messages[0]) {
		t.Fatalf("inBand=%d standalone=%d", len(client.inBand), len(client.standalone))
	}
}

// 会话不再继续时，回合结束后不预写。
func TestNoDraftAfterTransientTurn(t *testing.T) {
	client := &draftClient{summary: goodSummary, replies: []*llm.Response{cachedReply(95000, "stop")}}
	var events []harness.Event
	if err := Run(context.Background(), draftOptions(client, session.NewStore(t.TempDir()), nil, &events), "go", nil); err != nil {
		t.Fatal(err)
	}
	if len(client.inBand) != 0 {
		t.Fatalf("inBand = %d", len(client.inBand))
	}
}

// 预写不可用时同步压缩仍要完成：先沿用前缀，再退回独立请求。
func TestDraftFallsBack(t *testing.T) {
	bad := map[string]func(context.Context) (*llm.Response, error){
		"请求失败":  func(context.Context) (*llm.Response, error) { return nil, errors.New("boom") },
		"继续做任务": func(context.Context) (*llm.Response, error) { return summaryResponse("I will keep working"), nil },
		"调用工具": func(context.Context) (*llm.Response, error) {
			return reply("tool_use", call("x", "read", `{}`)), nil
		},
		"被截断": func(context.Context) (*llm.Response, error) {
			response := summaryResponse(summaryHeading)
			response.StopReason = "length"
			return response, nil
		},
	}
	for name, summary := range bad {
		t.Run(name, func(t *testing.T) {
			store := session.NewStore(t.TempDir())
			appendHistory(t, store, "draft", textMessage("user", "old"), textMessage("assistant", "answer"))
			client := &draftClient{summary: summary, replies: []*llm.Response{
				cachedReply(85000, "tool_use", call("1", "read", `{}`)),
				cachedReply(110000, "tool_use", call("2", "read", `{}`)),
				cachedReply(30000, "stop"),
			}}
			var events []harness.Event
			if err := Run(context.Background(), draftOptions(client, store, &Compactor{}, &events), "go", nil); err != nil {
				t.Fatal(err)
			}
			if len(client.inBand) != 2 || len(client.standalone) != 1 || !strings.Contains(messageText(client.turns[2].Messages[0]), "standalone") {
				t.Fatalf("inBand=%d standalone=%d", len(client.inBand), len(client.standalone))
			}
		})
	}
}

// 历史变化或之后的消息过多时，预写的摘要不能使用。
func TestDraftApply(t *testing.T) {
	messages := []llm.Message{textMessage("user", "a"), textMessage("assistant", "b"), textMessage("user", "c"), textMessage("assistant", "d")}
	fingerprint, _ := fingerprintMessages(messages[:2])
	draft := &summaryDraft{count: 2, fingerprint: fingerprint, summary: "s"}
	if result := draft.apply(messages, 100000, 0, 80000); result == nil || result.Entry.KeepFrom != 2 {
		t.Fatalf("result = %+v", result)
	}
	changed := append([]llm.Message{textMessage("user", "edited")}, messages[1:]...)
	long := append(append([]llm.Message(nil), messages...), textMessage("assistant", strings.Repeat("x", 200000)))
	if draft.apply(changed, 100000, 0, 80000) != nil || draft.apply(messages[:1], 100000, 0, 80000) != nil || draft.apply(long, 100000, 0, 80000) != nil {
		t.Fatal("不匹配的预写摘要不应使用")
	}
}
