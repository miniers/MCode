package memspace

import (
	"path/filepath"
	"strings"
)

const (
	// ScopeProject 表示记忆归属当前项目独立空间。
	ScopeProject = "project"
	// ScopeGlobal 表示记忆归属跨项目全局空间。
	ScopeGlobal = "global"
)

// projectPathMarkers 表示典型的仓库内路径或配置文件线索，命中则强信号归属当前项目。
var projectPathMarkers = []string{
	"internal/", "cmd/", "pkg/", "src/", "web/", "scripts/", "docs/", "migrations/",
	"go.mod", "go.sum", "package.json", "cargo.toml", "pyproject.toml", "dockerfile",
	"makefile", "agents.md", "claude.md",
	".go", ".ts", ".tsx", ".jsx", ".py", ".rs", ".sql", ".yaml", ".yml",
}

// globalCueMarkers 表示明确的跨项目/个人通用习惯线索。
var globalCueMarkers = []string{
	"所有项目", "跨项目", "全局", "通用偏好", "通用习惯", "默认用简体中文", "简体中文回复",
	"回复语言", "回复风格", "回答风格", "不要客套", "代码保持原文",
	"across all projects", "all projects", "global preference", "general preference",
}

// projectCueMarkers 表示明确指向当前仓库/项目的语境线索。
var projectCueMarkers = []string{
	"本项目", "本仓库", "当前项目", "当前仓库", "这个项目", "该仓库",
	"this repo", "this repository", "this project", "this codebase",
}

// ClassifyScopeRule 使用零延迟本地规则判断一条记忆应归属当前项目（project）还是全局（global）。
// decided 为 false 表示规则无法确定，可交由轻量模型进一步判断或安全回落到 project。
func ClassifyScopeRule(projectPath, title, content, unitType string) (scope, reason string, decided bool) {
	combined := strings.ToLower(strings.TrimSpace(title) + "\n" + strings.TrimSpace(content))
	if combined == "" {
		return ScopeProject, "默认归属当前项目空间", false
	}

	// 1. 强项目信号：命中当前项目目录名、仓库相对路径或项目专属语境。
	if projectPath != "" {
		base := strings.ToLower(strings.TrimSpace(filepath.Base(filepath.Clean(projectPath))))
		if len(base) >= 3 && !isReservedSpaceName(base) && strings.Contains(combined, base) {
			return ScopeProject, "包含当前项目名 " + base, true
		}
		if repo, err := repoSpaceName(projectPath); err == nil && len(repo) >= 3 && repo != base && strings.Contains(combined, repo) {
			return ScopeProject, "包含当前仓库名 " + repo, true
		}
	}
	for _, marker := range projectCueMarkers {
		if strings.Contains(combined, marker) {
			return ScopeProject, "明确指向当前项目或仓库", true
		}
	}
	for _, marker := range projectPathMarkers {
		if strings.Contains(combined, marker) {
			return ScopeProject, "包含仓库代码路径或工程文件标识", true
		}
	}

	// 2. 强全局信号：显式跨项目措辞，或纯偏好类记忆且不含项目线索。
	for _, marker := range globalCueMarkers {
		if strings.Contains(combined, marker) {
			return ScopeGlobal, "明确为跨项目通用规则或偏好", true
		}
	}
	if strings.EqualFold(strings.TrimSpace(unitType), "preference") {
		return ScopeGlobal, "属于个人偏好且未绑定具体项目路径", true
	}

	// 3. 其余类型交由模型进一步判断，安全默认回落为 project。
	return ScopeProject, "默认归属当前项目，避免项目细节进入全局", false
}
