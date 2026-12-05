package mcodeui

import (
	"slices"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
)

// uiRev 是从 immediate 模式过渡到 mygo 1.0 的粗粒度桥接：业务状态仍由后台 goroutine
// 加锁修改并调用 invalidate()，invalidate() 递增修订号，读状态的 Dynamic/Style/Text 先 track()。
// 零值可用。
type uiRev struct {
	n     atomic.Uint64
	bound atomic.Bool

	// sig 只在主线程读写（track 与 flush），按需创建。
	sig *ui.Signal[uint64]

	mu      sync.Mutex
	ctxs    []*ui.Context // 最近绑定的在后；窗口关闭后 Post 会被静默丢弃，所以向全部登记的上下文投递
	pending bool
}

// maxUIRevContexts 限制登记数量，防止反复开关窗口后无限增长。
const maxUIRevContexts = 8

func (r *uiRev) signal() *ui.Signal[uint64] {
	if r.sig == nil {
		r.sig = ui.NewSignal(r.n.Load())
	}
	return r.sig
}

// subscribe 追踪修订号；只在绑定区内、窗口线程上调用。
// 尚未绑定上下文时自动绑定当前上下文；若信号已存在且落后于修订号，用 Post 安排一次刷新。
func (r *uiRev) subscribe() {
	if !r.bound.Load() {
		r.bind(ui.Current())
	}
	sig := r.signal()
	if sig.Peek() < r.n.Load() {
		r.postFlush()
	}
	sig.Get()
}

// bump 可在任意 goroutine、持有业务锁时调用：不阻塞、不取业务锁。
// 递增修订号；若已绑定上下文，连续的 bump 合并为一次投递，尚未绑定时只递增，由首次 track 同步。
func (r *uiRev) bump() {
	r.n.Add(1)
	r.postFlush()
}

func (r *uiRev) postFlush() {
	r.mu.Lock()
	if r.pending || len(r.ctxs) == 0 {
		r.mu.Unlock()
		return
	}
	r.pending = true
	ctxs := slices.Clone(r.ctxs)
	r.mu.Unlock()
	// 信号是全局图上的节点，不绑窗口；同一修订号重复 Set 会被相等判断吞掉。
	for _, c := range ctxs {
		c.Post(r.flush)
	}
}

// flush 在主线程运行：把最新修订号写入信号。
func (r *uiRev) flush() {
	r.mu.Lock()
	r.pending = false
	r.mu.Unlock()
	r.signal().Set(r.n.Load())
}

// bind 登记用于投递的上下文。重复登记只把它移到最近位置。
func (r *uiRev) bind(c *ui.Context) {
	if c == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if i := slices.Index(r.ctxs, c); i >= 0 {
		r.ctxs = slices.Delete(r.ctxs, i, i+1)
	}
	r.ctxs = append(r.ctxs, c)
	if len(r.ctxs) > maxUIRevContexts {
		r.ctxs = r.ctxs[len(r.ctxs)-maxUIRevContexts:]
	}
	// 之前的投递可能因窗口已关闭被丢弃，pending 不能一直挂着。
	r.pending = false
	r.bound.Store(true)
}

// context 返回最近绑定的上下文，未绑定时为 nil。
func (r *uiRev) context() *ui.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.ctxs) == 0 {
		return nil
	}
	return r.ctxs[len(r.ctxs)-1]
}
