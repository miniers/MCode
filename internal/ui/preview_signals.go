package mcodeui

import (
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
)

var (
	imagePreviewSignal  = ui.NewSignal(uint64(0))
	imagePreviewRev     atomic.Uint64
	mermaidInlineSignal = ui.NewSignal(uint64(0))
	mermaidInlineRev    atomic.Uint64
)

func publishImagePreview(c *ui.Context) {
	if c == nil {
		return
	}
	rev := imagePreviewRev.Add(1)
	c.Post(func() {
		if imagePreviewRev.Load() == rev {
			imagePreviewSignal.Set(rev)
		}
	})
}

func publishMermaidInline(c *ui.Context) {
	if c == nil {
		return
	}
	rev := mermaidInlineRev.Add(1)
	c.Post(func() {
		if mermaidInlineRev.Load() == rev {
			mermaidInlineSignal.Set(rev)
		}
	})
}

// previewSignalState isolates preview, attachment, artifact, Mermaid, image and table UI updates
// from unrelated chat invalidations.
type previewSignalState struct {
	mu  sync.Mutex
	rev atomic.Uint64
	sig *ui.Signal[uint64]
}

func domainSignal(p *previewSignalState) *ui.Signal[uint64] {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sig == nil {
		p.sig = ui.NewSignal(p.rev.Load())
	}
	return p.sig
}

func (s *chatState) previewSignal() *ui.Signal[uint64] {
	if s == nil {
		return ui.NewSignal(uint64(0))
	}
	return domainSignal(&s.previewPub)
}

func (s *chatState) attachmentSignal() *ui.Signal[uint64] { return domainSignal(&s.attachmentPub) }
func (s *chatState) artifactSignal() *ui.Signal[uint64]   { return domainSignal(&s.artifactPub) }
func (s *chatState) tableSignal() *ui.Signal[uint64]      { return domainSignal(&s.tablePub) }
func (s *chatState) mermaidSignal() *ui.Signal[uint64]    { return domainSignal(&s.mermaidPub) }
func (s *chatState) imageSignal() *ui.Signal[uint64]      { return domainSignal(&s.imagePub) }

func publishDomain(s *chatState, p *previewSignalState) {
	if s == nil {
		return
	}
	rev := p.rev.Add(1)
	s.invalidate()
	p.mu.Lock()
	sig := p.sig
	p.mu.Unlock()
	if sig == nil {
		return
	}
	postFileManagerUI(s, nil, func() {
		p.mu.Lock()
		stale := p.sig != sig || p.rev.Load() != rev
		p.mu.Unlock()
		if s.isClosed() || stale {
			return
		}
		sig.Set(rev)
	})
}

// previewInvalidate publishes after the business state has changed. It is safe while s.mu is held.
func (s *chatState) previewInvalidate()    { publishDomain(s, &s.previewPub) }
func (s *chatState) attachmentInvalidate() { publishDomain(s, &s.attachmentPub) }
func (s *chatState) artifactInvalidate()   { publishDomain(s, &s.artifactPub) }
func (s *chatState) tableInvalidate()      { publishDomain(s, &s.tablePub) }
func (s *chatState) mermaidInvalidate()    { publishDomain(s, &s.mermaidPub) }
func (s *chatState) imageInvalidate()      { publishDomain(s, &s.imagePub) }
