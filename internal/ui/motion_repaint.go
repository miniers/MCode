package mcodeui

import (
	"math"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
)

// shortcut: mygo ui.(*engine).pace 未对滚轮/输入解除 AnimationFrameRate 的 DisplayLink 降帧，
// 改用共享 c.After + Element.Repaint 绕行；上游修复 framerate.go 后恢复 p.AnimationFrameRate。

type motionRepaintBucketKey struct {
	ctx      *ui.Context
	interval time.Duration
}

type motionRepaintBucket struct {
	targets map[ui.Element]struct{}
	cancel  func()
	gen     uint64
}

var (
	motionRepaintMu      sync.Mutex
	motionRepaintBuckets = make(map[motionRepaintBucketKey]*motionRepaintBucket)
	motionRepaintElems   = make(map[ui.Element]time.Duration)
)

const minMotionRepaintInterval = 16 * time.Millisecond

func motionRepaintInterval(fps float32) time.Duration {
	if fps <= 0 {
		return minMotionRepaintInterval
	}
	ms := math.Round(1000.0 / float64(fps))
	d := time.Duration(ms) * time.Millisecond
	if d < minMotionRepaintInterval {
		return minMotionRepaintInterval
	}
	return d
}

// requestMotionRepaint 在不修改帧率上限的前提下按目标 fps 调度下一轮局部重绘，
// 同一窗口同一采样间隔的元素共享单个一次性定时器。
func requestMotionRepaint(c *ui.Context, el ui.Element, fps float32) {
	if c == nil || !el.Valid() || fps <= 0 || reduceMotionPeek() {
		return
	}
	interval := motionRepaintInterval(fps)
	key := motionRepaintBucketKey{ctx: c, interval: interval}

	var staleCancel func()
	var needTimer bool
	var gen uint64

	motionRepaintMu.Lock()
	if oldInterval, ok := motionRepaintElems[el]; ok && oldInterval != interval {
		staleCancel = detachMotionRepaintLocked(motionRepaintBucketKey{ctx: c, interval: oldInterval}, el)
	}
	b := motionRepaintBuckets[key]
	if b == nil {
		b = &motionRepaintBucket{
			targets: make(map[ui.Element]struct{}, 4),
		}
		motionRepaintBuckets[key] = b
	}
	b.targets[el] = struct{}{}
	motionRepaintElems[el] = interval
	if b.cancel == nil {
		b.gen++
		gen = b.gen
		needTimer = true
	}
	motionRepaintMu.Unlock()

	if staleCancel != nil {
		staleCancel()
	}
	if !needTimer {
		return
	}

	cancel := c.After(interval, func() {
		fireMotionRepaintBucket(key, gen)
	})

	var dropCancel func()
	motionRepaintMu.Lock()
	if cur := motionRepaintBuckets[key]; cur == b && cur.gen == gen && len(cur.targets) > 0 {
		cur.cancel = cancel
	} else {
		dropCancel = cancel
	}
	motionRepaintMu.Unlock()
	if dropCancel != nil {
		dropCancel()
	}
}

// cancelMotionRepaint 取消指定元素排队中的定时重绘，并在桶为空时回收定时器。
func cancelMotionRepaint(c *ui.Context, el ui.Element) {
	if c == nil || el == (ui.Element{}) {
		return
	}
	motionRepaintMu.Lock()
	interval, ok := motionRepaintElems[el]
	if !ok {
		motionRepaintMu.Unlock()
		return
	}
	delete(motionRepaintElems, el)
	cancel := detachMotionRepaintLocked(motionRepaintBucketKey{ctx: c, interval: interval}, el)
	motionRepaintMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func detachMotionRepaintLocked(key motionRepaintBucketKey, el ui.Element) func() {
	b := motionRepaintBuckets[key]
	if b == nil {
		return nil
	}
	delete(b.targets, el)
	if len(b.targets) > 0 {
		return nil
	}
	cancel := b.cancel
	b.cancel = nil
	b.gen++
	delete(motionRepaintBuckets, key)
	return cancel
}

func fireMotionRepaintBucket(key motionRepaintBucketKey, gen uint64) {
	motionRepaintMu.Lock()
	b := motionRepaintBuckets[key]
	if b == nil || b.gen != gen {
		motionRepaintMu.Unlock()
		return
	}
	targets := b.targets
	b.targets = nil
	b.cancel = nil
	delete(motionRepaintBuckets, key)
	for el := range targets {
		delete(motionRepaintElems, el)
	}
	motionRepaintMu.Unlock()

	if reduceMotionPeek() {
		return
	}
	for el := range targets {
		if el.Valid() {
			el.Repaint()
		}
	}
}
