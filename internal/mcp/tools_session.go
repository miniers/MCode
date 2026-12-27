package mcp

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"mcode/internal/store"
)

func (r *Registry) registerSessionTools(s *Server) {
	r.Register(ToolDefinition{
		Name:        "session_get",
		Description: "Read session metadata and messages using the mcode session ID copied from the sidebar. Returns the latest page by default; use before_seq to page backwards. session.related_sessions lists the other sessions of the same project on the same fork chain (forked or carried over from each other).",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_id": map[string]any{"type": "string", "description": "mcode session ID copied from the sidebar."},
				"before_seq": map[string]any{"type": "integer", "description": "Return messages before this sequence; use next_before_seq from the previous page."},
				"limit":      map[string]any{"type": "integer", "description": "Number of messages, default 50, clamped to 1–200."},
			},
			"required": []string{"session_id"},
		},
		IsWrite: false,
		Handler: handleSessionGet,
	})
	r.Register(ToolDefinition{
		Name: "session_move",
		Description: "Move temporary chats (sessions in the built-in chats project) into a project, creating the project when the folder is not one yet. Use it only when the user asks to turn temporary chats into a project or move them. " +
			"Sessions cannot be moved back. Check session_get's related_sessions first and pass only the sessions that belong to the topic. " +
			"A running session, including this one, moves automatically when its turn ends. Files are not moved; move them yourself.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"project_path": map[string]any{"type": "string", "description": "Absolute path of the existing project folder. Create the folder first if needed."},
				"session_ids":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "mcode session IDs to move."},
			},
			"required": []string{"project_path", "session_ids"},
		},
		IsWrite: true,
		Handler: handleSessionMove,
	})
}

// SessionMoveResult 是 session_move 的结果：pending 为运行中、待本轮结束后移动的会话，failed 为会话 ID 到原因。
type SessionMoveResult struct {
	ProjectID   string            `json:"project_id"`
	ProjectName string            `json:"project_name"`
	Moved       []string          `json:"moved,omitempty"`
	Pending     []string          `json:"pending,omitempty"`
	Failed      map[string]string `json:"failed,omitempty"`
}

func handleSessionMove(tc ToolContext, args map[string]any) ToolResult {
	path, _ := args["project_path"].(string)
	path = strings.TrimSpace(path)
	if !filepath.IsAbs(path) {
		return toolError(CodeInvalidArguments, "'project_path' must be an absolute path.", false)
	}
	raw, _ := args["session_ids"].([]any)
	ids := make([]string, 0, len(raw))
	for _, v := range raw {
		if id, _ := v.(string); strings.TrimSpace(id) != "" {
			ids = append(ids, strings.TrimSpace(id))
		}
	}
	if len(ids) == 0 {
		return toolError(CodeInvalidArguments, "'session_ids' must contain at least one session ID.", false)
	}
	if tc.Server == nil || tc.Server.opts.Store == nil || tc.Server.opts.MoveSessions == nil {
		return toolError(CodeInternal, "Moving sessions is unavailable.", false)
	}
	// 先确认会话都存在，避免写错 ID 时留下一个空项目。
	for _, id := range ids {
		if _, err := tc.Server.opts.Store.GetThread(tc.Context, id); errors.Is(err, store.ErrNotFound) {
			return toolError(CodeNotFound, fmt.Sprintf("Session %q not found.", id), false)
		} else if err != nil {
			return toolError(CodeInternal, "Failed to read session: "+err.Error(), false)
		}
	}
	result, err := tc.Server.opts.MoveSessions(tc.Context, path, ids)
	if err != nil {
		return toolError(CodeInvalidArguments, err.Error(), false)
	}
	return toolSuccess(result)
}

func handleSessionGet(tc ToolContext, args map[string]any) ToolResult {
	id, _ := args["session_id"].(string)
	id = strings.TrimSpace(id)
	if id == "" {
		return toolError(CodeInvalidArguments, "Missing required argument: 'session_id'.", false)
	}
	if tc.Server == nil || tc.Server.opts.Store == nil {
		return toolError(CodeInternal, "Session store is unavailable.", false)
	}
	ctx := tc.Context
	if ctx == nil {
		ctx = context.Background()
	}
	st := tc.Server.opts.Store
	thread, err := st.GetThread(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return toolError(CodeNotFound, fmt.Sprintf("Session %q not found.", id), false)
	}
	if err != nil {
		return toolError(CodeInternal, "Failed to read session: "+err.Error(), false)
	}
	var before int64
	if n, ok := args["before_seq"].(float64); ok && n > 0 {
		if n >= float64(1<<63) {
			before = 1<<63 - 1
		} else {
			before = int64(n)
		}
	}
	messages, hasMore, warnings, err := st.ListMessagesTolerant(ctx, id, before, clampIntArg(args["limit"], 50, 1, 200))
	if err != nil {
		return toolError(CodeInternal, "Failed to read session messages: "+err.Error(), false)
	}
	session := map[string]any{"id": thread.ID, "archived": thread.Archived}
	for key, value := range map[string]string{
		"title": thread.Title, "project_id": thread.ProjectID, "provider": thread.Provider,
		"model": thread.Model, "session_id": thread.SessionID, "runtime_mode": thread.RuntimeMode,
		"interaction_mode": thread.InteractionMode, "effort": thread.Effort,
		"worktree_path": thread.WorktreePath, "branch": thread.Branch,
	} {
		if value != "" {
			session[key] = value
		}
	}
	if !thread.CreatedAt.IsZero() {
		session["created_at"] = thread.CreatedAt.Format(time.RFC3339)
	}
	if !thread.UpdatedAt.IsZero() {
		session["updated_at"] = thread.UpdatedAt.Format(time.RFC3339)
	}
	if projects, err := st.ListProjects(ctx); err == nil {
		for _, project := range projects {
			if project.ID == thread.ProjectID {
				if project.Name != "" {
					session["project_name"] = project.Name
				}
				if project.Path != "" {
					session["project_path"] = project.Path
				}
				break
			}
		}
	}
	related, err := st.ListForkFamily(ctx, id)
	if err != nil {
		return toolError(CodeInternal, "Failed to read related sessions: "+err.Error(), false)
	}
	if len(related) > 0 {
		session["related_sessions"] = related
	}
	items := make([]map[string]any, 0, len(messages))
	for _, message := range messages {
		item := map[string]any{
			"seq": message.Seq, "role": message.Role, "kind": message.Kind,
			"turn_index": message.TurnIndex, "created_at": message.CreatedAt.Format(time.RFC3339),
			"text": truncateSessionText(message.Text),
		}
		if message.Role == "tool" {
			if message.ToolName != nil {
				item["tool_name"] = *message.ToolName
			}
			if message.ToolStatus != nil {
				item["tool_status"] = *message.ToolStatus
			}
			if message.ToolInput != nil {
				item["tool_input"] = truncateSessionText(*message.ToolInput)
			}
		}
		if message.ErrKind != nil && *message.ErrKind != "" {
			item["err_kind"] = *message.ErrKind
		}
		items = append(items, item)
	}
	result := map[string]any{"session": session, "messages": items, "has_more": hasMore}
	if hasMore && len(messages) > 0 {
		result["next_before_seq"] = messages[0].Seq
	}
	if len(warnings) > 0 {
		result["warnings"] = warnings
	}
	return toolSuccess(result)
}

func truncateSessionText(s string) string {
	runes := []rune(s)
	if len(runes) > 4000 {
		return string(runes[:4000]) + "…(truncated)"
	}
	return s
}
