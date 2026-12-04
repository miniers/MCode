package mcodeui

import (
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
)

type domainRevision struct {
	revision atomic.Uint64
	signal   *ui.Signal[uint64]
}

var (
	swarmRevisionMu   sync.Mutex
	swarmRevisions    = make(map[*chatState]*domainRevision)
	stewardRevisionMu sync.Mutex
	stewardRevisions  = make(map[*chatState]*domainRevision)
)

func domainRevisionSignal(states map[*chatState]*domainRevision, mu *sync.Mutex, s *chatState) *ui.Signal[uint64] {
	if s == nil {
		return ui.NewSignal(uint64(0))
	}
	mu.Lock()
	defer mu.Unlock()
	state := states[s]
	if state == nil {
		state = &domainRevision{}
		states[s] = state
	}
	if state.signal == nil {
		state.signal = ui.NewSignal(state.revision.Load())
	}
	return state.signal
}

func publishDomainRevision(states map[*chatState]*domainRevision, mu *sync.Mutex, s *chatState) {
	if s == nil {
		return
	}
	mu.Lock()
	state := states[s]
	if state == nil {
		state = &domainRevision{}
		states[s] = state
	}
	revision := state.revision.Add(1)
	signal := state.signal
	mu.Unlock()
	if signal == nil {
		return
	}
	postFileManagerUI(s, nil, func() {
		mu.Lock()
		current := state.revision.Load() == revision && state.signal == signal
		mu.Unlock()
		if current {
			signal.Set(revision)
		}
	})
}

func swarmStateSignal(s *chatState) *ui.Signal[uint64] {
	return domainRevisionSignal(swarmRevisions, &swarmRevisionMu, s)
}

func publishSwarmState(s *chatState) {
	publishDomainRevision(swarmRevisions, &swarmRevisionMu, s)
}

func invalidateSwarmState(s *chatState) {
	publishSwarmState(s)
	if s != nil {
		s.invalidate()
	}
}

func stewardStateSignal(s *chatState) *ui.Signal[uint64] {
	return domainRevisionSignal(stewardRevisions, &stewardRevisionMu, s)
}

func publishStewardState(s *chatState) {
	publishDomainRevision(stewardRevisions, &stewardRevisionMu, s)
}

func invalidateStewardState(s *chatState) {
	publishStewardState(s)
	if s != nil {
		s.invalidate()
	}
}
