package app

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"mcode/internal/config"
	"mcode/internal/memspace"
	"mcode/internal/store"
	"mcode/internal/textgen"
)

const memoryScopeClassifyTimeout = 12 * time.Second

// classifyMemoryScope 先用零延迟规则判断记忆范围（project / global），
// 规则未决时调用轻量 textgen 模型分类，出错或超时一律安全回落到 project。
func (c *Client) classifyMemoryScope(ctx context.Context, projectPath, title, content, unitType string) (scope, reason string) {
	if s, r, decided := memspace.ClassifyScopeRule(projectPath, title, content, unitType); decided {
		return s, r
	}
	if c == nil || (strings.TrimSpace(title) == "" && strings.TrimSpace(content) == "") {
		return store.MemoryProposalScopeProject, "默认归属当前项目空间"
	}

	cfg, ok := c.loadConfig()
	if !ok {
		cfg = config.Defaults()
	}
	provider, model, effort := textgenModelSelection(cfg)
	if strings.TrimSpace(provider) == "" {
		return store.MemoryProposalScopeProject, "默认归属当前项目空间"
	}

	projectName := ""
	if strings.TrimSpace(projectPath) != "" {
		projectName = filepath.Base(filepath.Clean(projectPath))
	}
	prompt := textgen.MemoryScopePrompt(projectName, title, content, unitType)

	callCtx, cancel := context.WithTimeout(ctx, memoryScopeClassifyTimeout)
	defer cancel()
	callCtx = withTextgenGlobalSelection(callCtx, cfg)

	out, err := generateText(callCtx, cfg, c.textgenSecrets(), provider, model, effort, prompt)
	if err != nil {
		return store.MemoryProposalScopeProject, "默认归属当前项目空间"
	}
	scope, reason = textgen.ParseMemoryScope(out)
	if scope != store.MemoryProposalScopeGlobal {
		scope = store.MemoryProposalScopeProject
	}
	if reason == "" {
		if scope == store.MemoryProposalScopeGlobal {
			reason = "跨项目通用知识或偏好"
		} else {
			reason = "当前项目专属知识"
		}
	}
	return scope, reason
}
