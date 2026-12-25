package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode"

	"mcode/internal/agent/llm"
	"mcode/internal/agent/session"
	"mcode/internal/agent/tools"
	"mcode/internal/harness"
)

func appendHistory(t *testing.T, store *session.Store, id string, messages ...llm.Message) {
	t.Helper()
	for _, message := range messages {
		if err := store.Append(id, messageEntry{Type: "message", Message: message}); err != nil {
			t.Fatal(err)
		}
	}
}

func summaryResponse(text string) *llm.Response {
	return &llm.Response{Message: llm.Message{Role: "assistant", Content: []llm.Part{{Type: "text", Text: text}}}, StopReason: "stop"}
}

func isSummaryRequest(req llm.Request) bool {
	return req.System == summaryInstruction
}

func textMessage(role, text string) llm.Message {
	return llm.Message{Role: role, Content: []llm.Part{{Type: "text", Text: text}}}
}

func compactionEntries(t *testing.T, store *session.Store, id string) []compactionEntry {
	t.Helper()
	entries, err := store.Load(id)
	if err != nil {
		t.Fatal(err)
	}
	var found []compactionEntry
	for _, raw := range entries {
		var entry compactionEntry
		if json.Unmarshal(raw, &entry) == nil && entry.Type == compactionEntryType {
			found = append(found, entry)
		}
	}
	return found
}

func TestCompactThreshold(t *testing.T) {
	for _, tc := range []struct{ window, want int }{
		{8192, 6144},
		{200000, 183616},
		{4096, 3072},
		{128000, 111616},
	} {
		if got := compactThreshold(tc.window); got != tc.want {
			t.Fatalf("compactThreshold(%d) = %d, want %d", tc.window, got, tc.want)
		}
	}
}

func TestRunCompactsOnlyNearWindowByDefault(t *testing.T) {
	for _, tc := range []struct {
		name    string
		window  int
		chars   int
		compact bool
	}{
		{"large-window-190k", 1000000, 95000, false},
		{"128k-window-100k", 128000, 50000, false},
		{"128k-window-112k", 128000, 56000, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := session.NewStore(t.TempDir())
			const id = "legacy"
			appendHistory(t, store, id, textMessage("user", "first"))
			for i := 0; i < 8; i++ {
				appendHistory(t, store, id, textMessage("assistant", strings.Repeat("a", tc.chars)))
			}
			steps := []scriptStep{{response: reply("stop")}}
			if tc.compact {
				steps = append([]scriptStep{{response: summaryResponse("summary")}}, steps...)
			}
			client := &scriptClient{steps: steps}
			err := Run(context.Background(), Options{Client: client, Store: store, SessionID: id, ContextWindow: tc.window, System: "main system", Tools: []tools.Tool{testTool("read")}}, "continue", nil)
			if err != nil {
				t.Fatal(err)
			}
			entries := compactionEntries(t, store, id)
			if !tc.compact {
				if len(entries) != 0 || len(client.requests) != 1 {
					t.Fatalf("entries=%+v requests=%d", entries, len(client.requests))
				}
				return
			}
			if len(entries) != 1 || entries[0].KeepFrom <= 0 || entries[0].FromSeq != 0 || len(client.requests) != 2 {
				t.Fatalf("entries=%+v requests=%d", entries, len(client.requests))
			}
			if req := client.requests[0]; req.System != summaryInstruction || len(req.Tools) != 0 {
				t.Fatalf("summary system=%q tools=%d", req.System, len(req.Tools))
			}
			raw, err := store.Load(id)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range raw {
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(entry, &fields); err != nil {
					t.Fatal(err)
				}
				if string(fields["type"]) == `"compaction"` {
					if _, ok := fields["from_seq"]; ok {
						t.Fatal("整段压缩记录不应包含 from_seq")
					}
				}
			}
		})
	}
}

type noSavingsClient struct {
	requests []llm.Request
	steps    int
}

func (c *noSavingsClient) Stream(_ context.Context, req llm.Request, _ func(llm.Delta)) (*llm.Response, error) {
	c.requests = append(c.requests, req)
	if isSummaryRequest(req) {
		return summaryResponse(strings.Repeat("s", 100000)), nil
	}
	c.steps++
	if c.steps <= 2 {
		return reply("tool_use", call(fmt.Sprint(c.steps), "read", `{}`)), nil
	}
	return reply("stop"), nil
}

type permissionClient struct {
	path     string
	requests []llm.Request
}

func (c *permissionClient) Stream(_ context.Context, req llm.Request, _ func(llm.Delta)) (*llm.Response, error) {
	c.requests = append(c.requests, req)
	if isSummaryRequest(req) {
		if err := os.Chmod(c.path, 0400); err != nil {
			return nil, err
		}
		return summaryResponse("summary"), nil
	}
	if err := os.Chmod(c.path, 0600); err != nil {
		return nil, err
	}
	return reply("stop"), nil
}

func TestFindCutCanStartAfterInitialUser(t *testing.T) {
	messages := []llm.Message{textMessage("user", "start")}
	for i := 0; i < 40; i++ {
		messages = append(messages, llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{call("id", "read", `{}`)}, Content: []llm.Part{{Type: "text", Text: strings.Repeat("a", 1000)}}}, toolMessage("id", strings.Repeat("x", 2000), false))
	}
	cut := findCut(messages, 12000)
	if cut <= 0 || messages[cut].Role != "assistant" {
		t.Fatalf("cut = %d", cut)
	}
	if keep := keepRecentTokens(12000); keep > 3000 {
		t.Fatalf("keep = %d, want <= 3000", keep)
	}
}

func TestCompactionTruncatesLargeToolResult(t *testing.T) {
	messages := []llm.Message{textMessage("user", strings.Repeat("u", 50000)), {Role: "assistant", ToolCalls: []llm.ToolCall{call("id", "read", `{}`)}}, toolMessage("id", strings.Repeat("x", 10000), false), textMessage("user", "next"), textMessage("assistant", strings.Repeat("recent", 2000)), textMessage("user", "current")}
	client := &scriptClient{steps: []scriptStep{{response: summaryResponse("summary")}}}
	if _, err := compactMessages(context.Background(), client, "test", messages, 12000, 0); err != nil {
		t.Fatal(err)
	}
	if client.requests[0].System != summaryInstruction {
		t.Fatal("预期走截断回退")
	}
	for _, message := range client.requests[0].Messages {
		if message.Role == "tool" {
			text := message.Content[0].Text
			if len([]rune(text)) >= 4000 || !strings.Contains(text, "characters truncated") {
				t.Fatalf("tool result length=%d", len([]rune(text)))
			}
			return
		}
	}
	t.Fatalf("summary request omitted tool result: %+v", client.requests[0].Messages)
}

func TestCompactionPreservesSummaryWhenDroppingOldMessages(t *testing.T) {
	oldSummary := "old detail " + strings.Repeat("s", 20000)
	messages := []llm.Message{summaryMessage(oldSummary)}
	for i := 0; i < 30; i++ {
		messages = append(messages,
			textMessage("user", strings.Repeat("u", 2500)),
			llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{call("id", "read", `{}`)}},
			toolMessage("id", strings.Repeat("t", 2500), false),
		)
	}
	messages = append(messages, textMessage("assistant", strings.Repeat("recent", 4000)), textMessage("user", "continue"))
	client := &scriptClient{steps: []scriptStep{{response: summaryResponse("summary")}}}
	if _, err := compactMessages(context.Background(), client, "test", messages, 12000, 0); err != nil {
		t.Fatal(err)
	}
	if client.requests[0].System != summaryInstruction {
		t.Fatal("预期走截断回退")
	}
	summarized := client.requests[0].Messages
	if len(summarized) >= 91 || !isSummaryMessage(summarized[0]) || !strings.Contains(messageText(summarized[0]), "old detail") || !strings.Contains(messageText(summarized[0]), "characters truncated") {
		t.Fatalf("summary request did not preserve and truncate the old summary: %+v", summarized)
	}
	if messageText(messages[0]) != summaryPrefix+"\n\n"+oldSummary {
		t.Fatal("compaction modified the original summary")
	}
	for i, message := range summarized {
		if message.Role == "tool" && (i == 0 || len(summarized[i-1].ToolCalls) != 1 || summarized[i-1].ToolCalls[0].ID != message.ToolCallID) {
			t.Fatalf("orphaned tool message at %d", i)
		}
		if len(message.ToolCalls) > 0 && (i+1 == len(summarized) || summarized[i+1].Role != "tool" || summarized[i+1].ToolCallID != message.ToolCalls[0].ID) {
			t.Fatalf("tool call without result at %d", i)
		}
	}
}

func TestCompactionPrependsUserBeforeAssistant(t *testing.T) {
	messages := []llm.Message{textMessage("assistant", "earlier"), textMessage("user", "continue")}
	client := &scriptClient{steps: []scriptStep{{response: summaryResponse("summary")}}}
	if _, err := compactMessages(context.Background(), client, "test", messages, 12000, 0); err != nil {
		t.Fatal(err)
	}
	if client.requests[0].System != summaryInstruction {
		t.Fatal("预期走截断回退")
	}
	summarized := client.requests[0].Messages
	if len(summarized) != 3 || summarized[0].Role != "user" || messageText(summarized[0]) != "(Earlier conversation omitted)" || summarized[1].Role != "assistant" || summarized[2].Role != "user" || !strings.Contains(messageText(summarized[2]), "summarize the conversation above") {
		t.Fatalf("summary request = %+v", summarized)
	}
}

func TestCompactionAppendsInstructionToUser(t *testing.T) {
	messages := []llm.Message{textMessage("user", "old"), textMessage("assistant", "recent")}
	client := &scriptClient{steps: []scriptStep{{response: summaryResponse("summary")}}}
	if _, err := compactMessages(context.Background(), client, "test", messages, 12000, 0); err != nil {
		t.Fatal(err)
	}
	got := client.requests[0].Messages
	if len(got) != 1 || len(got[0].Content) != 2 || !reflect.DeepEqual(got[0].Content[0], messages[0].Content[0]) || !isSummaryRequest(client.requests[0]) {
		t.Fatalf("summary request = %+v", got)
	}
	if len(messages[0].Content) != 1 {
		t.Fatal("original message was modified")
	}
}

func TestCompactionReplayRepairsBeforeKeepFrom(t *testing.T) {
	callMessage := llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{call("missing", "read", `{}`)}}
	encode := func(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
	entries := []json.RawMessage{
		encode(messageEntry{Type: "message", Message: textMessage("user", "old")}),
		encode(messageEntry{Type: "message", Message: callMessage}),
		encode(messageEntry{Type: "message", Message: textMessage("assistant", "after compaction")}),
		encode(compactionEntry{Type: compactionEntryType, Summary: "summary", KeepFrom: 3}),
		encode(messageEntry{Type: "message", Message: textMessage("assistant", "new")}),
	}
	got := historyFromEntries(entries)
	if len(got) != 3 || !isSummaryMessage(got[0]) || got[1].Content[0].Text != "after compaction" || got[2].Content[0].Text != "new" {
		t.Fatalf("history = %+v", got)
	}
}

func TestRepairToolPairs(t *testing.T) {
	messages := []llm.Message{
		textMessage("user", "start"),
		toolMessage("stale", "old result", false),
		{Role: "assistant", ToolCalls: []llm.ToolCall{call("1", "read", `{}`), call("2", "read", `{}`)}},
		toolMessage("1", "ok", false),
		{Role: "assistant", ToolCalls: []llm.ToolCall{call("3", "read", `{}`)}},
		toolMessage("3", "ok", false),
		toolMessage("gone", "orphan", true),
	}
	repaired := repairToolPairs(messages)
	if len(repaired) != 6 {
		t.Fatalf("repaired = %+v", repaired)
	}
	if repaired[0].Role != "user" || repaired[1].Role != "assistant" || repaired[2].ToolCallID != "1" {
		t.Fatalf("repaired = %+v", repaired)
	}
	interrupted := repaired[3]
	if interrupted.Role != "tool" || interrupted.ToolCallID != "2" || !interrupted.IsError || interrupted.Content[0].Text != "Tool call was interrupted." {
		t.Fatalf("interrupted = %+v", interrupted)
	}
	if repaired[4].Role != "assistant" || repaired[5].ToolCallID != "3" {
		t.Fatalf("repaired = %+v", repaired)
	}
}

func replayTestEntries(values ...any) []json.RawMessage {
	var entries []json.RawMessage
	for _, value := range values {
		b, _ := json.Marshal(value)
		entries = append(entries, b)
	}
	return entries
}

func TestReplayBlocks(t *testing.T) {
	a, b, c, d, e, f := textMessage("user", "a"), textMessage("assistant", "b"), textMessage("user", "c"), textMessage("assistant", "d"), textMessage("user", "e"), textMessage("assistant", "f")
	entries := replayTestEntries(messageEntry{Type: "message", Message: a}, messageEntry{Type: "message", Message: b}, messageEntry{Type: "message", Message: c}, messageEntry{Type: "message", Message: d}, messageEntry{Type: "message", Message: e}, messageEntry{Type: "message", Message: f}, compactionEntry{Type: compactionEntryType, Summary: "B1", FromSeq: 2, ToSeq: 3}, compactionEntry{Type: compactionEntryType, Summary: "B2", FromSeq: 5, ToSeq: 5})
	want := []llm.Message{a, summaryMessage("B1"), d, summaryMessage("B2"), f}
	if got := historyFromEntries(entries); !reflect.DeepEqual(got, want) {
		t.Fatalf("history = %+v", got)
	}
	if got := foldedItemsFromEntries(entries); !reflect.DeepEqual(got, []foldedMessage{{2, b}, {3, c}, {5, e}}) {
		t.Fatalf("folded = %+v", got)
	}
	if history := historyFromEntries(entries); !isSummaryMessage(history[1]) || !isSummaryMessage(history[3]) {
		t.Fatal("块摘要位置错误")
	}
	x, y := replayEntries(entries)
	x2, y2 := replayEntries(entries)
	if !reflect.DeepEqual(x, x2) || !reflect.DeepEqual(y, y2) {
		t.Fatal("重放结果不一致")
	}
}

func TestReplayLegacyThenBlock(t *testing.T) {
	a, b, c, d := textMessage("user", "a"), textMessage("assistant", "b"), textMessage("user", "c"), textMessage("assistant", "d")
	entries := replayTestEntries(messageEntry{Type: "message", Message: a}, messageEntry{Type: "message", Message: b}, messageEntry{Type: "message", Message: c}, messageEntry{Type: "message", Message: d}, compactionEntry{Type: compactionEntryType, Summary: "old", KeepFrom: 2})
	if got := historyFromEntries(entries); !reflect.DeepEqual(got, []llm.Message{summaryMessage("old"), c, d}) {
		t.Fatalf("legacy history = %+v", got)
	}
	if got := foldedFromEntries(entries); !reflect.DeepEqual(got, []llm.Message{a, b}) {
		t.Fatalf("legacy folded = %+v", got)
	}
	entries = append(entries, replayTestEntries(compactionEntry{Type: compactionEntryType, Summary: "block", FromSeq: 3, ToSeq: 3}, compactionEntry{Type: compactionEntryType, Summary: "new", KeepFrom: 2})...)
	if got := historyFromEntries(entries); !reflect.DeepEqual(got, []llm.Message{summaryMessage("new"), d}) {
		t.Fatalf("history = %+v", got)
	}
	if got := foldedItemsFromEntries(entries); !reflect.DeepEqual(got, []foldedMessage{{1, a}, {2, b}, {3, c}}) {
		t.Fatalf("folded = %+v", got)
	}
	if history := historyFromEntries(entries); !isSummaryMessage(history[0]) || isSummaryMessage(history[1]) {
		t.Fatal("整段摘要位置错误")
	}
}

func TestReplayCompactionCacheSharingCompatibility(t *testing.T) {
	a := textMessage("user", "a")
	b := textMessage("assistant", "b")
	c := textMessage("user", "c")
	d := textMessage("assistant", "d")
	const records = `{"type":"message","message":{"role":"user","content":[{"type":"text","text":"a"}]}}
{"type":"message","message":{"role":"assistant","content":[{"type":"text","text":"b"}]}}
{"type":"message","message":{"role":"user","content":[{"type":"text","text":"c"}]}}
{"type":"message","message":{"role":"assistant","content":[{"type":"text","text":"d"}]}}`
	parse := func(s string) []json.RawMessage {
		var result []json.RawMessage
		for _, line := range strings.Split(s, "\n") {
			result = append(result, json.RawMessage(line))
		}
		return result
	}
	for _, tc := range []struct {
		name, extra string
		visible     []llm.Message
		folded      []foldedMessage
	}{
		{"legacy", `{"type":"compaction","summary":"old","keep_from":2}`, []llm.Message{summaryMessage("old"), c, d}, []foldedMessage{{1, a}, {2, b}}},
		{"multiple", "{\"type\":\"compaction\",\"summary\":\"old\",\"keep_from\":2}\n{\"type\":\"compaction\",\"summary\":\"new\",\"keep_from\":2}", []llm.Message{summaryMessage("new"), d}, []foldedMessage{{1, a}, {2, b}, {3, c}}},
		{"mixed", "{\"type\":\"compaction\",\"summary\":\"old\",\"keep_from\":2}\n{\"type\":\"compaction\",\"summary\":\"block\",\"from_seq\":3,\"to_seq\":3}", []llm.Message{summaryMessage("old"), summaryMessage("block"), d}, []foldedMessage{{1, a}, {2, b}, {3, c}}},
		{"invalid", `{"type":"compaction","summary":"bad","from_seq":3,"to_seq":99}`, []llm.Message{a, b, c, d}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries := parse(records + "\n" + tc.extra)
			if got := historyFromEntries(entries); !reflect.DeepEqual(got, tc.visible) {
				t.Fatalf("history = %+v", got)
			}
			if got := foldedItemsFromEntries(entries); !reflect.DeepEqual(got, tc.folded) {
				t.Fatalf("folded = %+v", got)
			}
		})
	}
	rewritten := parse(`{"type":"compaction","summary":"old","keep_from":1}` + "\n" + `{"type":"message","message":{"role":"user","content":[{"type":"text","text":"c"}]}}`)
	if got := historyFromEntries(rewritten); !reflect.DeepEqual(got, []llm.Message{summaryMessage("old"), c}) {
		t.Fatalf("rewrite = %+v", got)
	}
	missing := parse(`{"type":"message","message":{"role":"user","content":[{"type":"text","text":"a"}]}}` + "\n" + `{"type":"message","message":{"role":"assistant","tool_calls":[{"id":"1","name":"read","arguments":{}}]}}`)
	want := []llm.Message{a, {Role: "assistant", ToolCalls: []llm.ToolCall{call("1", "read", `{}`)}}, toolMessage("1", "Tool call was interrupted.", true)}
	if got := historyFromEntries(missing); !reflect.DeepEqual(got, want) {
		t.Fatalf("repair = %+v", got)
	}
}

func TestReplayInvalidBlocks(t *testing.T) {
	entries := replayTestEntries(messageEntry{Type: "message", Message: textMessage("user", "a")}, messageEntry{Type: "message", Message: textMessage("assistant", "b")}, messageEntry{Type: "message", Message: llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{call("id", "read", `{}`)}}}, messageEntry{Type: "message", Message: toolMessage("id", "ok", false)}, messageEntry{Type: "message", Message: textMessage("user", "e")}, compactionEntry{Type: compactionEntryType, Summary: "existing", FromSeq: 2, ToSeq: 2})
	for _, tc := range []struct {
		name  string
		entry compactionEntry
	}{
		{"empty", compactionEntry{FromSeq: 3, ToSeq: 4}}, {"reversed", compactionEntry{Summary: "x", FromSeq: 4, ToSeq: 3}}, {"future", compactionEntry{Summary: "x", FromSeq: 3, ToSeq: 6}}, {"first", compactionEntry{Summary: "x", FromSeq: 1, ToSeq: 1}}, {"overlap", compactionEntry{Summary: "x", FromSeq: 2, ToSeq: 4}}, {"call only", compactionEntry{Summary: "x", FromSeq: 3, ToSeq: 3}}, {"result only", compactionEntry{Summary: "x", FromSeq: 4, ToSeq: 4}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.entry.Type = compactionEntryType
			before, folded := replayEntries(entries)
			after, foldedAfter := replayEntries(append(append([]json.RawMessage(nil), entries...), replayTestEntries(tc.entry)...))
			if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(folded, foldedAfter) {
				t.Fatalf("invalid block changed replay: %+v", after)
			}
		})
	}
}

func TestAutoCompactionFailureStopsRetrying(t *testing.T) {
	store := session.NewStore(t.TempDir())
	appendHistory(t, store, "compact-fail",
		textMessage("user", strings.Repeat("a", 40000)),
		textMessage("assistant", "done"),
	)
	client := &scriptClient{steps: []scriptStep{
		{err: errors.New("summary unavailable")},
		{response: reply("tool_use", call("1", "read", `{}`))},
		{response: reply("stop")},
	}}
	var errorEvents int
	err := Run(context.Background(), Options{Client: client, Store: store, SessionID: "compact-fail", ContextWindow: 12000, Tools: []tools.Tool{testTool("read")}, Emit: func(event harness.Event) {
		if event.Type == harness.EventError {
			errorEvents++
		}
	}}, "continue", nil)
	if err != nil {
		t.Fatal(err)
	}
	if errorEvents != 0 {
		t.Fatalf("error events = %d, want 0", errorEvents)
	}
	var summaryRequests int
	for _, request := range client.requests {
		if isSummaryRequest(request) {
			summaryRequests++
		}
	}
	if summaryRequests != 1 {
		t.Fatalf("summary requests = %d, want 1", summaryRequests)
	}
	if len(client.requests) != 3 {
		t.Fatalf("requests = %d, want 3", len(client.requests))
	}
}

func TestCompactionBeforeRequest(t *testing.T) {
	dir := t.TempDir()
	store := session.NewStore(dir)
	appendHistory(t, store, "compact",
		textMessage("user", strings.Repeat("a", 40000)),
		textMessage("assistant", "done"),
	)
	client := &scriptClient{steps: []scriptStep{{response: summaryResponse("earlier work summary")}, {response: reply("stop")}}}
	var compactions []harness.Event
	err := Run(context.Background(), Options{Client: client, Model: "test", System: strings.Repeat("s", 400), Tools: []tools.Tool{testTool("read")}, Store: store, SessionID: "compact", ContextWindow: 12000, Emit: func(event harness.Event) {
		if event.Type == harness.EventContextCompacted {
			compactions = append(compactions, event)
		}
	}}, "continue", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(client.requests) != 2 {
		t.Fatalf("requests = %d, want 2", len(client.requests))
	}
	summaryRequest := client.requests[0]
	if summaryRequest.System != summaryInstruction || len(summaryRequest.Tools) != 0 || len(summaryRequest.Messages) != 3 {
		t.Fatalf("summary request = %+v", summaryRequest)
	}
	if summaryRequest.Messages[0].Role != "user" || !strings.Contains(messageText(summaryRequest.Messages[0]), "characters truncated") {
		t.Fatalf("first summary message = %+v", summaryRequest.Messages[0])
	}
	last := summaryRequest.Messages[len(summaryRequest.Messages)-1]
	if last.Role != "user" || !strings.Contains(messageText(last), "summarize the conversation above") {
		t.Fatalf("last summary message = %+v", last)
	}
	messages := client.requests[1].Messages
	if len(messages) != 2 || !isSummaryMessage(messages[0]) || !strings.Contains(messages[0].Content[0].Text, "earlier work summary") || messages[1].Content[0].Text != "continue" {
		t.Fatalf("messages = %+v", messages)
	}
	if len(compactions) != 1 || compactions[0].CompactTokensBefore == 0 || compactions[0].CompactTokensAfter == 0 {
		t.Fatalf("compaction events = %+v", compactions)
	}
	beforeMessages := []llm.Message{textMessage("user", strings.Repeat("a", 40000)), textMessage("assistant", "done"), textMessage("user", "continue")}
	if compactions[0].CompactTokensBefore <= int64(tokensForMessages(beforeMessages)) {
		t.Fatalf("compaction event lacks overhead: %+v", compactions[0])
	}
	entries := compactionEntries(t, store, "compact")
	if len(entries) != 1 || entries[0].Summary != "earlier work summary" || entries[0].KeepFrom <= 0 {
		t.Fatalf("compaction entries = %+v", entries)
	}
	data, err := os.ReadFile(filepath.Join(dir, "compact.jsonl"))
	if err != nil || !strings.Contains(string(data), strings.Repeat("a", 100)) {
		t.Fatalf("session lost old messages: %v", err)
	}
	raw, err := store.Load("compact")
	if err != nil {
		t.Fatal(err)
	}
	var lastEntry compactionEntry
	if err := json.Unmarshal(raw[len(raw)-2], &lastEntry); err != nil || lastEntry.Type != compactionEntryType || lastEntry.KeepFrom <= 0 {
		t.Fatalf("last entry before response = %+v, %v", lastEntry, err)
	}
	if got := historyFromEntries(raw[:len(raw)-1]); !reflect.DeepEqual(got, messages) {
		t.Fatalf("history at compaction = %+v, want %+v", got, messages)
	}
	want := append(append([]llm.Message(nil), messages...), reply("stop").Message)
	if got := historyFromEntries(raw); !reflect.DeepEqual(got, want) {
		t.Fatalf("history = %+v, want %+v", got, want)
	}
}

func TestCompactionKeepsToolPairs(t *testing.T) {
	store := session.NewStore(t.TempDir())
	appendHistory(t, store, "tools",
		textMessage("user", strings.Repeat("a", 60000)),
		llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{call("call-1", "read", `{}`)}},
		llm.Message{Role: "tool", ToolCallID: "call-1", Content: []llm.Part{{Type: "text", Text: "file body"}}},
		textMessage("user", "next step"),
		textMessage("assistant", strings.Repeat("b", 100000)),
	)
	client := &scriptClient{steps: []scriptStep{{response: summaryResponse("summary")}, {response: reply("stop")}}}
	if err := Run(context.Background(), Options{Client: client, Store: store, SessionID: "tools", ContextWindow: 12000}, "continue", nil); err != nil {
		t.Fatal(err)
	}
	if len(client.requests) != 2 {
		t.Fatalf("requests = %d, want 2", len(client.requests))
	}
	summarized := client.requests[0].Messages
	paired := false
	for i := 0; i+1 < len(summarized); i++ {
		if len(summarized[i].ToolCalls) == 1 && summarized[i+1].Role == "tool" && summarized[i+1].ToolCallID == "call-1" {
			paired = true
		}
	}
	if !paired {
		t.Fatalf("summarized messages = %+v", summarized)
	}
	messages := client.requests[1].Messages
	if len(messages) != 3 || !isSummaryMessage(messages[0]) || messageText(messages[len(messages)-1]) != "continue" {
		t.Fatalf("messages = %+v", messages)
	}
	for _, message := range messages[1:] {
		if message.Role == "tool" {
			t.Fatalf("retained tool message without its call: %+v", messages)
		}
	}
}

func TestCompactionSkippedWithoutCut(t *testing.T) {
	store := session.NewStore(t.TempDir())
	client := &scriptClient{steps: []scriptStep{{response: reply("stop")}}}
	if err := Run(context.Background(), Options{Client: client, Store: store, SessionID: "nocut", ContextWindow: 8000}, strings.Repeat("a", 40000), nil); err != nil {
		t.Fatal(err)
	}
	if len(client.requests) != 1 {
		t.Fatalf("requests = %d, want 1", len(client.requests))
	}
	if entries := compactionEntries(t, store, "nocut"); len(entries) != 0 {
		t.Fatalf("compaction entries = %+v", entries)
	}
}

func TestOverflowCompactsAndRetries(t *testing.T) {
	store := session.NewStore(t.TempDir())
	appendHistory(t, store, "overflow", textMessage("user", "earlier question"), textMessage("assistant", "earlier answer"))
	overflow := &llm.APIError{Status: 400, Body: "prompt is too long: 200000 tokens"}
	client := &scriptClient{steps: []scriptStep{
		{err: overflow},
		{response: summaryResponse("compact summary")},
		{response: reply("stop")},
	}}
	var compactions int
	err := Run(context.Background(), Options{Client: client, Store: store, SessionID: "overflow", Emit: func(event harness.Event) {
		if event.Type == harness.EventContextCompacted {
			compactions++
		}
	}}, "next", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(client.requests) != 3 {
		t.Fatalf("requests = %d, want 3", len(client.requests))
	}
	if !isSummaryRequest(client.requests[1]) || !isSummaryMessage(client.requests[2].Messages[0]) {
		t.Fatalf("requests = %+v", client.requests)
	}
	if compactions != 1 {
		t.Fatalf("compactions = %d, want 1", compactions)
	}
	raw, err := store.Load("overflow")
	if err != nil {
		t.Fatal(err)
	}
	want := append(append([]llm.Message(nil), client.requests[2].Messages...), reply("stop").Message)
	if got := historyFromEntries(raw); !reflect.DeepEqual(got, want) {
		t.Fatalf("history = %+v, want %+v", got, want)
	}
}

func TestOverflowTwiceReturnsError(t *testing.T) {
	store := session.NewStore(t.TempDir())
	appendHistory(t, store, "overflow2", textMessage("user", "earlier question"), textMessage("assistant", "earlier answer"))
	overflow := &llm.APIError{Status: 400, Body: "prompt is too long: 200000 tokens"}
	client := &scriptClient{steps: []scriptStep{
		{err: overflow},
		{response: summaryResponse("compact summary")},
		{err: overflow},
	}}
	err := Run(context.Background(), Options{Client: client, Store: store, SessionID: "overflow2"}, "next", nil)
	if !llm.IsContextOverflow(err) {
		t.Fatalf("error = %v", err)
	}
	if len(client.requests) != 3 {
		t.Fatalf("requests = %d, want 3", len(client.requests))
	}
}

func TestCompactionUsageCountsTowardTurn(t *testing.T) {
	store := session.NewStore(t.TempDir())
	appendHistory(t, store, "usage",
		textMessage("user", strings.Repeat("a", 40000)),
		textMessage("assistant", "done"),
	)
	summary := summaryResponse("earlier work summary")
	summary.Usage = llm.Usage{Input: 100, Output: 10, CacheRead: 20, CacheWrite: 30}
	final := reply("stop")
	final.Usage = llm.Usage{Input: 1, Output: 2}
	client := &scriptClient{steps: []scriptStep{{response: summary}, {response: final}}}
	var usage *harness.Usage
	err := Run(context.Background(), Options{Client: client, Store: store, SessionID: "usage", ContextWindow: 12000, Emit: func(event harness.Event) {
		if event.Type == harness.EventUsage {
			usage = event.Usage
		}
	}}, "continue", nil)
	if err != nil {
		t.Fatal(err)
	}
	if usage == nil || usage.InputTokens != 151 || usage.OutputTokens != 12 || usage.CachedTokens != 20 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestReloadUsesSummary(t *testing.T) {
	dir := t.TempDir()
	store := session.NewStore(dir)
	appendHistory(t, store, "reload",
		textMessage("user", strings.Repeat("a", 40000)),
		textMessage("assistant", "done"),
	)
	first := &scriptClient{steps: []scriptStep{{response: summaryResponse("first summary")}, {response: reply("stop")}}}
	if err := Run(context.Background(), Options{Client: first, Store: store, SessionID: "reload", ContextWindow: 12000}, "first prompt", nil); err != nil {
		t.Fatal(err)
	}
	second := &scriptClient{steps: []scriptStep{{response: reply("stop")}}}
	if err := Run(context.Background(), Options{Client: second, Store: session.NewStore(dir), SessionID: "reload"}, "second prompt", nil); err != nil {
		t.Fatal(err)
	}
	messages := second.requests[0].Messages
	if len(messages) != 4 || !isSummaryMessage(messages[0]) || !strings.Contains(messages[0].Content[0].Text, "first summary") || messages[1].Content[0].Text != "first prompt" || messages[3].Content[0].Text != "second prompt" {
		t.Fatalf("messages = %+v", messages)
	}
}

func TestMultipleCompactionsKeepLatest(t *testing.T) {
	store := session.NewStore(t.TempDir())
	appendHistory(t, store, "multi", textMessage("user", strings.Repeat("a", 40000)))
	oldSummary := "old summary " + strings.Repeat("old detail ", 5000)
	first := &scriptClient{steps: []scriptStep{{response: summaryResponse(oldSummary)}, {response: reply("stop")}}}
	if err := Run(context.Background(), Options{Client: first, Store: store, SessionID: "multi", ContextWindow: 12000}, "first prompt", nil); err != nil {
		t.Fatal(err)
	}
	second := &scriptClient{steps: []scriptStep{{response: summaryResponse("new summary")}, {response: reply("stop")}}}
	if err := Run(context.Background(), Options{Client: second, Store: store, SessionID: "multi", ContextWindow: 12000}, "second prompt", nil); err != nil {
		t.Fatal(err)
	}
	if len(second.requests) != 2 {
		t.Fatalf("requests = %d, want 2", len(second.requests))
	}
	summarized := second.requests[0].Messages
	if len(summarized) != 4 || !isSummaryMessage(summarized[0]) || !strings.Contains(summarized[0].Content[0].Text, "old detail") {
		t.Fatalf("summarized messages = %+v", summarized)
	}
	if entries := compactionEntries(t, store, "multi"); len(entries) != 2 {
		t.Fatalf("compaction entries = %+v", entries)
	}
	entries, err := store.Load("multi")
	if err != nil {
		t.Fatal(err)
	}
	messages := historyFromEntries(entries)
	if len(messages) == 0 || !isSummaryMessage(messages[0]) || !strings.Contains(messages[0].Content[0].Text, "new summary") || strings.Contains(messages[0].Content[0].Text, "old summary") {
		t.Fatalf("history = %+v", messages)
	}
}

func TestDefaultContextWindow(t *testing.T) {
	store := session.NewStore(t.TempDir())
	appendHistory(t, store, "default",
		textMessage("user", strings.Repeat("a", 500000)),
		textMessage("assistant", "ok"),
	)
	client := &scriptClient{steps: []scriptStep{{response: summaryResponse("summary")}, {response: reply("stop")}}}
	if err := Run(context.Background(), Options{Client: client, Store: store, SessionID: "default"}, "go", nil); err != nil {
		t.Fatal(err)
	}
	if len(client.requests) != 2 || !isSummaryMessage(client.requests[1].Messages[0]) {
		t.Fatalf("requests = %+v", client.requests)
	}
}

func TestModelFacingTextIsEnglish(t *testing.T) {
	assertNoHan := func(label, s string) {
		t.Helper()
		for _, r := range s {
			if unicode.Is(unicode.Han, r) {
				t.Fatalf("%s contains Han character %q: %q", label, r, s)
			}
		}
	}
	assertNoHan("summaryPrefix", summaryPrefix)
	assertNoHan("summaryInstruction", summaryInstruction)

	// leading assistant + >4000 rune tool output.
	fallbackClient := &scriptClient{steps: []scriptStep{{response: summaryResponse("ok")}}}
	_, _, err := summarizeTruncated(context.Background(), fallbackClient, "model", []llm.Message{
		textMessage("assistant", "earlier"),
		toolMessage("1", strings.Repeat("x", 4500), false),
	}, 12000)
	if err != nil {
		t.Fatal(err)
	}
	assertNoHan("fallback system", fallbackClient.requests[0].System)
	for _, msg := range fallbackClient.requests[0].Messages {
		assertNoHan("fallback summarize message", messageText(msg))
	}
}

// 触发点决定何时自动压缩；没有触发点时大窗口模型不压缩。
func TestRunCompactsAtTrigger(t *testing.T) {
	for _, tc := range []struct {
		name    string
		at      int
		compact bool
	}{
		{"未设置", 0, false},
		{"未到触发点", 240000, false},
		{"超过触发点", 100000, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := session.NewStore(t.TempDir())
			const id = "trigger"
			appendHistory(t, store, id, textMessage("user", "first"))
			for i := 0; i < 8; i++ {
				appendHistory(t, store, id, textMessage("assistant", strings.Repeat("a", 80000)))
			}
			client := &scriptClient{steps: []scriptStep{{response: summaryResponse("summary")}, {response: reply("stop")}}}
			if err := Run(context.Background(), Options{Client: client, Store: store, SessionID: id, ContextWindow: 1000000, CompactAt: func() int { return tc.at }}, "continue", nil); err != nil {
				t.Fatal(err)
			}
			if got := len(compactionEntries(t, store, id)); (got == 1) != tc.compact {
				t.Fatalf("compactions = %d, want compact = %v", got, tc.compact)
			}
		})
	}
}

// 触发点低于压缩后的保留量时不能每轮重复压缩。
func TestLowTriggerDoesNotCompactEveryRound(t *testing.T) {
	store := session.NewStore(t.TempDir())
	const id = "low"
	appendHistory(t, store, id, textMessage("user", "first"))
	for i := 0; i < 8; i++ {
		appendHistory(t, store, id, textMessage("assistant", strings.Repeat("a", 40000)))
	}
	client := &scriptClient{steps: []scriptStep{
		{response: summaryResponse("summary")},
		{response: reply("tool_use", call("1", "read", `{}`))},
		{response: reply("tool_use", call("2", "read", `{}`))},
		{response: reply("stop")},
	}}
	if err := Run(context.Background(), Options{Client: client, Store: store, SessionID: id, ContextWindow: 1000000, CompactAt: func() int { return 10000 }, Tools: []tools.Tool{testTool("read")}}, "continue", nil); err != nil {
		t.Fatal(err)
	}
	if got := len(compactionEntries(t, store, id)); got != 1 {
		t.Fatalf("compactions = %d, want 1", got)
	}
}

// 运行中的手动请求在下一次模型调用前压缩，本轮继续完成。
func TestCompactRequestedDuringRun(t *testing.T) {
	store := session.NewStore(t.TempDir())
	const id = "requested"
	appendHistory(t, store, id, textMessage("user", "old"), textMessage("assistant", "answer"))
	client := &scriptClient{steps: []scriptStep{
		{response: reply("tool_use", call("1", "read", `{}`))},
		{response: summaryResponse("summary")},
		{response: reply("stop")},
	}}
	checks, usageDuringRun := 0, false
	err := Run(context.Background(), Options{Client: client, Store: store, SessionID: id, Tools: []tools.Tool{testTool("read")},
		CompactRequested: func() bool { checks++; return checks == 2 },
		Emit: func(event harness.Event) {
			if event.Type == harness.EventUsage && len(client.requests) == 1 {
				usageDuringRun = true
			}
		}}, "continue", nil)
	if err != nil || len(client.requests) != 3 || !isSummaryRequest(client.requests[1]) {
		t.Fatalf("err=%v requests=%d", err, len(client.requests))
	}
	if !usageDuringRun {
		t.Fatal("运行中应上报用量")
	}
}

func TestCompactOnly(t *testing.T) {
	store := session.NewStore(t.TempDir())
	const id = "only"
	appendHistory(t, store, id, textMessage("user", "old"), textMessage("assistant", "answer"))
	client := &scriptClient{steps: []scriptStep{{response: summaryResponse("summary")}}}
	var events []harness.Event
	opts := Options{Client: client, Store: store, SessionID: id, CompactOnly: true, Emit: func(event harness.Event) { events = append(events, event) }}
	if err := Run(context.Background(), opts, "/compact", nil); err != nil {
		t.Fatal(err)
	}
	if len(client.requests) != 1 || len(compactionEntries(t, store, id)) != 1 {
		t.Fatalf("requests=%d", len(client.requests))
	}
	entries, err := store.Load(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range historyFromEntries(entries) {
		if messageText(message) == "/compact" {
			t.Fatal("命令不应写入会话")
		}
	}

	// 没有可压缩内容时给出说明，也不请求模型。
	events, opts.SessionID = nil, "empty"
	if err := Run(context.Background(), opts, "/compact", nil); err != nil || len(client.requests) != 1 {
		t.Fatalf("err=%v requests=%d", err, len(client.requests))
	}
	if !slices.ContainsFunc(events, func(e harness.Event) bool { return e.Type == harness.EventText }) {
		t.Fatal("缺少说明文字")
	}
}
