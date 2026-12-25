package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"mcode/internal/agent/llm"
)

const (
	// cacheWarmFor 是一次响应之后仍认为 provider 缓存有效的时长，取各家默认缓存寿命的下限。
	cacheWarmFor = 5 * time.Minute
	// draftTimeout 限制后台预写摘要的总时长，避免压缩时无限等待。
	draftTimeout = 5 * time.Minute
)

// draftLead 返回比触发点提前多少 token 开始预写摘要。
// 写一份摘要约 66 秒，期间上下文通常增长不到 30k；再提前，会话在触发前结束而白写的比例明显上升。
// 触发点较小时按五分之一缩短，否则压缩后很快又要预写。
func draftLead(limit int) int { return min(30000, limit/5) }

// Compactor 保存一个会话跨回合的压缩状态。同一会话同一时刻只有一轮在执行，因此不加锁。
type Compactor struct {
	cachedModel string
	cachedAt    time.Time
	draft       *summaryDraft
}

// summaryDraft 是后台预写的摘要，done 关闭后其余字段不再变化。
// shortcut: 只存内存，重启后丢失；会话不再继续时它的用量也不计入统计，需要精确计费时再持久化。
type summaryDraft struct {
	count       int
	fingerprint [sha256.Size]byte
	cancel      context.CancelFunc
	done        chan struct{}
	summary     string
	usage       llm.Usage
	err         error
}

// observe 记录最近一次响应是否命中缓存。
func (c *Compactor) observe(model string, usage llm.Usage) {
	c.cachedModel, c.cachedAt = "", time.Time{}
	if usage.CacheRead > 0 {
		c.cachedModel, c.cachedAt = model, time.Now()
	}
}

// warm 判断沿用原请求前缀能否命中缓存；没有缓存时截断后的独立请求更省。
func (c *Compactor) warm(model string) bool {
	return c.cachedModel == model && time.Since(c.cachedAt) < cacheWarmFor
}

// startDraft 在后台为 request 的全部消息预写摘要。每个压缩周期只写一次，失败后等到触发点再同步压缩。
func (c *Compactor) startDraft(ctx context.Context, client llm.Client, request llm.Request) {
	if c.draft != nil || !c.warm(request.Model) {
		return
	}
	fingerprint, ok := fingerprintMessages(request.Messages)
	if !ok {
		return
	}
	// 用户中断本轮时输入费用已经产生，让它写完，下一轮仍可使用。
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), draftTimeout)
	draft := &summaryDraft{count: len(request.Messages), fingerprint: fingerprint, cancel: cancel, done: make(chan struct{}), err: errors.New("agent: summary draft panicked")}
	c.draft = draft
	go func() {
		defer close(draft.done)
		defer cancel()
		defer func() { _ = recover() }()
		draft.summary, draft.usage, draft.err = summarizeInBand(ctx, client, request)
	}()
}

// takeDraft 取走预写的摘要，仍在写时等它写完；没有预写时返回 nil。
func (c *Compactor) takeDraft(ctx context.Context) (*summaryDraft, error) {
	if c.draft == nil {
		return nil, nil
	}
	select {
	case <-c.draft.done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	draft := c.draft
	c.draft = nil
	return draft, nil
}

func (c *Compactor) cancelDraft() {
	if c.draft != nil {
		c.draft.cancel()
	}
}

// apply 用预写的摘要替换旧消息，之后的消息原样保留。
// 预写失败、历史已变化或之后的消息过多时返回 nil，由调用方重新总结。
func (d *summaryDraft) apply(messages []llm.Message, window, overhead, limit int) *compactionResult {
	if d.err != nil || d.count > len(messages) {
		return nil
	}
	if fingerprint, ok := fingerprintMessages(messages[:d.count]); !ok || fingerprint != d.fingerprint {
		return nil
	}
	cut := min(findCut(messages, window), d.count)
	if cut <= 0 || tokensForMessages(messages[cut:]) > limit/2 {
		return nil
	}
	return applySummary(messages, cut, d.summary, overhead)
}

func fingerprintMessages(messages []llm.Message) ([sha256.Size]byte, bool) {
	data, err := json.Marshal(messages)
	return sha256.Sum256(data), err == nil
}

// summarizeInBand 沿用正常请求的系统提示、工具和消息，只在末尾追加总结指令，从而命中 provider 缓存。
func summarizeInBand(ctx context.Context, client llm.Client, request llm.Request) (string, llm.Usage, error) {
	request.Messages = append(slices.Clone(request.Messages), llm.Message{Role: "user", Content: []llm.Part{{Type: "text", Text: inBandPrefix + summaryInstruction}}})
	response, err := client.Stream(ctx, request, func(llm.Delta) {})
	summary, usage, err := summaryText(response, err)
	if err != nil {
		return "", usage, err
	}
	// 模型可能忽略总结指令而继续做任务，用必填标题识别。
	if response.StopReason == "length" || !strings.Contains(summary, summaryHeading) {
		return "", usage, errors.New("agent: compaction response is not a complete summary")
	}
	return summary, usage, nil
}
