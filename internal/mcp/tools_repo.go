package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"mcode/internal/repocache"
)

const repoGitMaxArgs = 64
const repoGitTruncationHint = "Output truncated. Narrow it: git grep -n PATTERN REV -- PATH, or git blame -L START,END REV -- PATH."

func (r *Registry) registerRepoTools(s *Server) {
	r.Register(ToolDefinition{
		Name:        "repo_git",
		Description: "Run a read-only git command (log, show, diff, grep, ls-tree, rev-parse, rev-list, cat-file, blame, shortlog) on a shared local mirror of an external repository such as github.com/owner/repo. Use this instead of git clone or GitHub API calls to read external code and history.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"repo": map[string]any{
					"type":        "string",
					"description": "External repository identifier such as github.com/owner/repo.",
				},
				"args": map[string]any{
					"type":        "array",
					"description": "Read-only git command and arguments.",
					"minItems":    1,
					"maxItems":    repoGitMaxArgs,
					"items": map[string]any{
						"type": "string",
					},
				},
				"fetch": map[string]any{
					"type":        "boolean",
					"description": "Optional. Force fetching from origin before running the command.",
				},
			},
			"required": []string{"repo", "args"},
		},
		IsWrite: false,
		Handler: handleRepoGit,
	})
}

func handleRepoGit(tc ToolContext, args map[string]any) ToolResult {
	if tc.Server == nil || tc.Server.opts.RepoCache == nil {
		return toolError(CodeInternal, "Repo cache is not configured.", false)
	}

	rawRepo, ok := args["repo"].(string)
	if !ok || strings.TrimSpace(rawRepo) == "" {
		return toolError(CodeInvalidArguments, "Argument 'repo' must be a non-empty string.", false)
	}

	rawArgs, ok := args["args"].([]any)
	if !ok || len(rawArgs) < 1 || len(rawArgs) > repoGitMaxArgs {
		return toolError(CodeInvalidArguments, fmt.Sprintf("Argument 'args' must contain 1 to %d items.", repoGitMaxArgs), false)
	}
	gitArgs := make([]string, len(rawArgs))
	for i, item := range rawArgs {
		s, ok := item.(string)
		if !ok {
			return toolError(CodeInvalidArguments, fmt.Sprintf("args[%d] must be a string.", i), false)
		}
		gitArgs[i] = s
	}

	var forceFetch bool
	if rawFetch, exists := args["fetch"]; exists {
		b, ok := rawFetch.(bool)
		if !ok {
			return toolError(CodeInvalidArguments, "Argument 'fetch' must be a boolean.", false)
		}
		forceFetch = b
	}

	ctx := tc.Context
	if ctx == nil {
		ctx = context.Background()
	}

	outBytes, err := tc.Server.opts.RepoCache.Run(ctx, rawRepo, gitArgs, forceFetch)
	if err != nil {
		code := CodeInternal
		if errors.Is(err, repocache.ErrInvalidInput) {
			code = CodeInvalidArguments
		}
		return toolError(code, err.Error(), false)
	}

	out := strings.TrimRight(string(outBytes), "\n")
	if out == "" {
		return toolSuccess("(no output)")
	}
	return toolSuccess(truncateRepoGitOutput(out))
}

func truncateRepoGitOutput(out string) string {
	if len(out) <= workspaceInlineMaxBytes {
		return out
	}
	reserve := len(repoGitTruncationHint) + 1
	return truncateWorkspaceOutput(out, workspaceInlineMaxBytes-reserve) + "\n" + repoGitTruncationHint
}
