package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ExternalSessionCandidate 描述一条可清理外部 CLI 持久化会话文件的候选记录。
type ExternalSessionCandidate struct {
	ThreadID  string
	Provider  string
	SessionID string
	Account   string
	IsHelper  bool
	Archived  bool
	UpdatedAt time.Time
}

// HasOtherThreadSession 报告除 excludeThreadID 外，是否仍有存活或已归档的会话行引用 sessionID。
func (s *Store) HasOtherThreadSession(ctx context.Context, excludeThreadID, sessionID string) (bool, error) {
	if s == nil || s.db == nil || sessionID == "" {
		return false, nil
	}
	var exists int
	err := s.db.QueryRowContext(ctx, "SELECT 1 FROM threads WHERE session_id = ? AND id != ? LIMIT 1", sessionID, excludeThreadID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check other thread session %s: %w", sessionID, err)
	}
	return true, nil
}

// ExternalSessionCleanupCandidates 返回满足外部会话清理条件的候选会话（含已冷归档进 thread_archives 的会话）。
// 子代理（is_helper=1）按 helperCutoff 判定，并复用 beeRetentionSkipReason 过滤未终态、冲突或 worktree 仍在磁盘上的会话；
// 归档主会话（is_helper=0 AND archived=1）按 archivedMainCutoff 判定；活跃主会话永远不选中。
func (s *Store) ExternalSessionCleanupCandidates(ctx context.Context, helperCutoff, archivedMainCutoff time.Time, limit int, pathExists func(string) bool) ([]ExternalSessionCandidate, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("store is not initialized")
	}
	if limit <= 0 {
		return nil, nil
	}
	if pathExists == nil {
		pathExists = defaultBeeWorktreeExists
	}

	// 全进程 MaxOpenConns(1)：必须在开启候选游标前读完 bee 权威状态快照。
	states, err := s.beeRetentionStates(ctx)
	if err != nil {
		return nil, err
	}

	helperCutoffStr := formatTime(helperCutoff)
	mainCutoffStr := formatTime(archivedMainCutoff)
	rows, err := s.db.QueryContext(ctx, `
	SELECT t.id, t.provider, t.session_id, COALESCE(t.account, ''), t.is_helper, t.archived, COALESCE(t.last_status, ''), t.updated_at
	FROM threads t
	WHERE t.is_provisional = 0
	  AND t.session_id != ''
	  AND NOT EXISTS (SELECT 1 FROM turns tn WHERE tn.thread_id = t.id AND tn.status IN ('running', 'starting'))
	  AND (
	    (t.is_helper = 1
	      AND t.updated_at < ?
	      AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.thread_id = t.id AND m.created_at >= ?)
	      AND NOT EXISTS (SELECT 1 FROM hydra_leads l WHERE l.lead_thread_id = t.id))
	    OR
	    (t.is_helper = 0 AND t.archived = 1
	      AND t.updated_at < ?
	      AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.thread_id = t.id AND m.created_at >= ?))
	  )
	ORDER BY t.updated_at ASC
	`, helperCutoffStr, helperCutoffStr, mainCutoffStr, mainCutoffStr)
	if err != nil {
		return nil, fmt.Errorf("query external session cleanup candidates: %w", err)
	}
	defer rows.Close()

	var candidates []ExternalSessionCandidate
	for rows.Next() {
		var (
			c             ExternalSessionCandidate
			isHelperInt   int
			archivedInt   int
			lastStatus    string
			updatedAtText string
		)
		if err := rows.Scan(&c.ThreadID, &c.Provider, &c.SessionID, &c.Account, &isHelperInt, &archivedInt, &lastStatus, &updatedAtText); err != nil {
			return nil, fmt.Errorf("scan external session cleanup candidate: %w", err)
		}
		c.IsHelper = isHelperInt == 1
		c.Archived = archivedInt == 1
		if parsed, parseErr := parseTime(updatedAtText); parseErr == nil {
			c.UpdatedAt = parsed
		}

		if c.IsHelper {
			st, found := states[c.ThreadID]
			if reason := beeRetentionSkipReason(st, found, lastStatus, helperCutoff, pathExists); reason != "" {
				continue
			}
		}

		candidates = append(candidates, c)
		if len(candidates) >= limit {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate external session cleanup candidates: %w", err)
	}
	return candidates, nil
}
