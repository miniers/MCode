package remote

import (
	"context"
	"errors"
	"time"

	"mcode/internal/harness"
	"mcode/internal/store"
)

// PruneExternalSession 在二次校验仍满足清理条件且无其他会话共用 session_id 后，
// 清理外部 CLI 持久化会话并清空内存与存储中的 session_id。
func (b *MemoryBackend) PruneExternalSession(ctx context.Context, c store.ExternalSessionCandidate, helperCutoff, archivedMainCutoff time.Time) (bool, error) {
	if c.SessionID == "" {
		return false, nil
	}

	b.mu.Lock()
	cleaner, ok := b.threadHarnessLocked(c.Provider).(harness.ExternalSessionCleaner)
	if !ok || cleaner == nil {
		b.mu.Unlock()
		return false, nil
	}
	evictor, _ := b.threadHarnessLocked(c.Provider).(harness.ThreadEvictor)

	if td, exists := b.threads[c.ThreadID]; exists && td != nil {
		if td.deleting || td.summary.IsRunning || td.sessionID == "" || td.sessionID != c.SessionID {
			b.mu.Unlock()
			return false, nil
		}
		if !c.IsHelper && !td.summary.IsArchived {
			b.mu.Unlock()
			return false, nil
		}
		cutoff := archivedMainCutoff
		if c.IsHelper {
			cutoff = helperCutoff
		}
		if td.summary.UpdatedAt != "" {
			updatedAt, err := parseTime(td.summary.UpdatedAt)
			if err != nil || !updatedAt.Before(cutoff) {
				b.mu.Unlock()
				return false, nil
			}
		}
	}

	for id, other := range b.threads {
		if id != c.ThreadID && other != nil && other.sessionID == c.SessionID {
			b.mu.Unlock()
			return false, nil
		}
	}
	s := b.store
	b.mu.Unlock()

	if s != nil {
		shared, err := s.HasOtherThreadSession(ctx, c.ThreadID, c.SessionID)
		if err != nil || shared {
			return false, err
		}
	}

	if evictor != nil {
		evictor.EvictThread(c.ThreadID)
	}
	if err := cleaner.DeleteExternalSession(ctx, c.SessionID, c.Account); err != nil {
		return false, err
	}

	b.mu.Lock()
	if td, exists := b.threads[c.ThreadID]; exists && td != nil && !td.summary.IsRunning && td.sessionID == c.SessionID {
		td.sessionID = ""
		td.sessionEpoch++
		td.continuationSent = false
	}
	b.mu.Unlock()

	if s != nil {
		if err := s.UpdateThreadSession(ctx, c.ThreadID, ""); err != nil && !errors.Is(err, store.ErrNotFound) {
			return false, err
		}
	}
	return true, nil
}
