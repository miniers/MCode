// Package memspace 为 agent 子进程与宿主解析 Nowledge Mem 的记忆空间（NMEM_SPACE）。
//
// 读取路径只做「按项目目录匹配已存在的空间」：仓库根目录名（worktree 取主仓库）小写后，
// 与 nmem 中已有空间的 name/key/alias 比对，命中才返回；写入与会话同步路径可通过
// EnsureSpace 为 Git 仓库懒建独立空间（自动关联 global 共享检索）。
package memspace

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"mcode/internal/nmem"
	"mcode/internal/procattr"
	"mcode/internal/providers/loginenv"
)

const (
	envKey   = "NMEM_SPACE"
	cacheTTL = time.Minute
	cmdLimit = 3 * time.Second
)

type cacheEntry struct {
	value string
	at    time.Time
}

var (
	mu    sync.Mutex
	cache = map[string]cacheEntry{}
	// restCache 缓存 Resolve 的结果（值为 space ID），key 为 workDir；
	// 与 Env 用的 cache（值为小写空间名）分开，避免两种取值互相污染。
	restCache = map[string]cacheEntry{}

	// 包级可替换钩子，方便测试注入。
	runCmd = defaultRunCmd
	now    = time.Now
)

// Env 返回需要追加到 agent 子进程环境的 NMEM_SPACE=<space>；
// 用户已在环境中显式设置 NMEM_SPACE、workDir 不在 git 仓库内、或没有同名空间时返回 nil。
func Env(workDir string) []string {
	if workDir == "" || explicitlySet() {
		return nil
	}
	if space := resolve(workDir); space != "" {
		return []string{envKey + "=" + space}
	}
	return nil
}

func explicitlySet() bool {
	if strings.TrimSpace(os.Getenv(envKey)) != "" {
		return true
	}
	for _, kv := range loginenv.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok && k == envKey && strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

func resolve(workDir string) string {
	mu.Lock()
	if e, ok := cache[workDir]; ok && now().Sub(e.at) < cacheTTL {
		mu.Unlock()
		return e.value
	}
	mu.Unlock()

	value := lookup(workDir)

	mu.Lock()
	cache[workDir] = cacheEntry{value: value, at: now()}
	mu.Unlock()
	return value
}

// Resolve 返回 workDir 对应的 Nowledge 记忆空间 ID（用于 REST 接口的 space_id）。
//
// override 非空时直接返回该值（人工覆盖的空间名）；否则沿用 Env 的规则取仓库根目录名
// （worktree 取主仓库）小写后，与 c 列出的已有空间比对，命中返回 Space.ID。
// 未命中、c 为 nil、不在 git 仓库内或任何请求失败都返回空串，由调用方回落到 Default 空间。
func Resolve(ctx context.Context, c *nmem.Client, workDir, override string) string {
	if v := strings.TrimSpace(override); v != "" {
		return v
	}
	if c == nil || workDir == "" {
		return ""
	}

	mu.Lock()
	if e, ok := restCache[workDir]; ok && now().Sub(e.at) < cacheTTL {
		mu.Unlock()
		return e.value
	}
	mu.Unlock()

	value, ok := lookupREST(ctx, c, workDir)

	// 请求失败时不写缓存，下一次调用还能重试；确定性的「没有同名空间」照常缓存。
	if ok {
		mu.Lock()
		restCache[workDir] = cacheEntry{value: value, at: now()}
		mu.Unlock()
	}
	return value
}

// Invalidate 清理指定项目路径（为空则清空全部）的解析缓存，在新建或切换空间后调用。
func Invalidate(workDir string) {
	mu.Lock()
	defer mu.Unlock()
	if strings.TrimSpace(workDir) == "" {
		cache = map[string]cacheEntry{}
		restCache = map[string]cacheEntry{}
		return
	}
	delete(cache, workDir)
	delete(restCache, workDir)
}

// isReservedSpaceName 判断候选名是否与系统保留空间冲突。
func isReservedSpaceName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", ".", string(filepath.Separator), nmem.DefaultSpace, nmem.GlobalSpace, "team":
		return true
	default:
		return false
	}
}

// spaceSlug 仅对纯 ASCII 名称生成稳定的空间 ID/Key（小写、空白与符号转连字符）。
// 含非 ASCII 字符（如中文）时返回空串，由 Nowledge Mem 服务端自动生成并去重内部 ID。
func spaceSlug(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if r > 127 {
			return ""
		}
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		default:
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

// CandidateName 返回项目的候选空间名：优先 Git 主仓库根目录名，非 Git 目录回落到目录基名。
// 第二个返回值表示该目录是否为 Git 仓库。
func CandidateName(workDir string) (name string, isGit bool) {
	if workDir == "" {
		return "", false
	}
	if repo, err := repoSpaceName(workDir); err == nil {
		return repo, true
	}
	base := strings.ToLower(strings.TrimSpace(filepath.Base(filepath.Clean(workDir))))
	if isReservedSpaceName(base) {
		return "", false
	}
	return base, false
}

// EnsureSpace 在首次写入记忆或同步会话时为 Git 仓库懒建独立空间。
// override 非空直接返回；非 Git 目录不自动创建并返回空串（由调用方回落 Default）；
// 已有同名空间时直接返回其 ID；不存在时先确保 global 空间存在，再创建共享 global 的项目空间。
func EnsureSpace(ctx context.Context, c *nmem.Client, workDir, override string) (string, error) {
	if v := strings.TrimSpace(override); v != "" {
		return v, nil
	}
	if c == nil || workDir == "" {
		return "", nil
	}
	if existing := Resolve(ctx, c, workDir, ""); existing != "" {
		return existing, nil
	}
	want, err := repoSpaceName(workDir)
	if err != nil || want == "" {
		return "", nil
	}
	space, err := ensureNamedSpace(ctx, c, want)
	if err != nil {
		return "", err
	}
	mu.Lock()
	restCache[workDir] = cacheEntry{value: space.ID, at: now()}
	cache[workDir] = cacheEntry{value: space.ID, at: now()}
	mu.Unlock()
	return space.ID, nil
}

// CreateForProject 为任意项目目录（含非 Git 目录）显式创建独立空间并关联 global 共享检索。
func CreateForProject(ctx context.Context, c *nmem.Client, workDir string) (nmem.Space, error) {
	if c == nil || strings.TrimSpace(workDir) == "" {
		return nmem.Space{}, nmem.ErrNotConfigured
	}
	want, _ := CandidateName(workDir)
	if want == "" {
		return nmem.Space{}, os.ErrInvalid
	}
	space, err := ensureNamedSpace(ctx, c, want)
	if err != nil {
		return nmem.Space{}, err
	}
	mu.Lock()
	restCache[workDir] = cacheEntry{value: space.ID, at: now()}
	cache[workDir] = cacheEntry{value: space.ID, at: now()}
	mu.Unlock()
	return space, nil
}

// ensureNamedSpace 确保 global 空间与目标项目空间都存在，返回目标空间。
func ensureNamedSpace(ctx context.Context, c *nmem.Client, name string) (nmem.Space, error) {
	spaces, err := listSpaces(ctx, c)
	if err != nil {
		return nmem.Space{}, err
	}
	if matched, ok := nmem.ResolveSpace(spaces, name); ok {
		return matched, nil
	}
	if _, hasGlobal := nmem.ResolveSpace(spaces, nmem.GlobalSpace); !hasGlobal {
		// global 空间不存在时先补建；并发创建冲突忽略，由后续读取兜底。
		_, _ = c.CreateSpace(ctx, nmem.SpaceInput{
			ID:                   nmem.GlobalSpace,
			Key:                  nmem.GlobalSpace,
			Name:                 nmem.GlobalSpace,
			Description:          "跨项目通用记忆（所有项目空间共享检索）",
			Icon:                 "folder",
			DefaultRetrievalMode: "strict",
		})
	}
	slug := spaceSlug(name)
	if isReservedSpaceName(slug) {
		slug = ""
	}
	// slug 已被其它空间占用时也交由服务端自动生成去重 ID。
	if slug != "" {
		if _, taken := nmem.ResolveSpace(spaces, slug); taken {
			slug = ""
		}
	}
	created, err := c.CreateSpace(ctx, nmem.SpaceInput{
		ID:                   slug,
		Key:                  slug,
		Name:                 name,
		Description:          name + " 项目专用记忆空间",
		Icon:                 "code",
		SharedSpaceIDs:       []string{nmem.GlobalSpace},
		DefaultRetrievalMode: "shared",
	})
	if err != nil {
		// 并发下可能已被另一请求创建：重查一次命中即可。
		if refreshed, rerr := listSpaces(ctx, c); rerr == nil {
			if matched, ok := nmem.ResolveSpace(refreshed, name); ok {
				return matched, nil
			}
		}
		return nmem.Space{}, err
	}
	return created, nil
}

// Resolution 是项目路径解析记忆空间的结果，供设置页与记忆窗口展示。
type Resolution struct {
	// Space 是候选或命中的空间名：override 非空时是 override，否则是仓库目录名（小写）。
	Space string
	// ID 是命中空间的 ID；未命中时为空。
	ID string
	// FromOverride 表示本次解析用的是人工覆盖的空间名。
	FromOverride bool
	// Hit 表示在已有空间列表里按 name/key/alias 找到了匹配的空间。
	Hit bool
	// SharedGlobal 表示命中的空间已以 shared 模式共享 global 空间。
	SharedGlobal bool
	// DefaultRetrievalMode 是命中空间的默认检索模式。
	DefaultRetrievalMode string
	// Usage 是命中空间的使用统计。
	Usage nmem.SpaceUsage
	// IsGitRepo 表示 workDir 是否在 Git 仓库内。
	IsGitRepo bool
}

// Describe 解析 workDir 对应的记忆空间并带上命中详情，供设置页与记忆窗口展示。
//
// override 非空时按它匹配（FromOverride 为 true）；否则沿用 Env 的规则取仓库目录名
// （worktree 取主仓库）小写后匹配。命中时 Space/ID 填命中空间的名称与 ID；未命中时
// Space 仍是候选名、ID 为空。c 为 nil、不在 git 仓库内或请求失败时只返回候选名，不报错。
func Describe(ctx context.Context, c *nmem.Client, workDir, override string) Resolution {
	want := strings.TrimSpace(override)
	res := Resolution{Space: want, FromOverride: want != ""}
	if want == "" {
		if workDir == "" {
			return res
		}
		name, isGit := CandidateName(workDir)
		if name == "" {
			return res
		}
		want = name
		res.Space = want
		res.IsGitRepo = isGit
	} else if workDir != "" {
		if _, err := repoSpaceName(workDir); err == nil {
			res.IsGitRepo = true
		}
	}
	if c == nil {
		return res
	}
	spaces, err := listSpaces(ctx, c)
	if err != nil {
		return res
	}
	if space, ok := nmem.ResolveSpace(spaces, want); ok {
		res.Space = space.Name
		res.ID = space.ID
		res.Hit = true
		res.DefaultRetrievalMode = space.DefaultRetrievalMode
		res.Usage = space.Usage
		if strings.EqualFold(space.DefaultRetrievalMode, "shared") || strings.EqualFold(space.DefaultRetrievalMode, "all") {
			for _, sid := range space.SharedSpaceIDs {
				if strings.EqualFold(sid, nmem.GlobalSpace) {
					res.SharedGlobal = true
					break
				}
			}
		}
	}
	return res
}

// listSpaces 拉取空间列表，复用 Env 的 3 秒超时；调用方已有更早的截止时间时沿用调用方的。
func listSpaces(ctx context.Context, c *nmem.Client) ([]nmem.Space, error) {
	reqCtx, cancel := context.WithTimeout(ctx, cmdLimit)
	defer cancel()
	return c.Spaces(reqCtx)
}

// lookupREST 用 REST 客户端解析空间 ID；第二个返回值表示该结果是否可以缓存
// （请求失败时为 false）。
func lookupREST(ctx context.Context, c *nmem.Client, workDir string) (string, bool) {
	want, _ := CandidateName(workDir)
	if want == "" {
		return "", true
	}

	spaces, err := listSpaces(ctx, c)
	if err != nil {
		return "", false
	}
	if space, ok := nmem.ResolveSpace(spaces, want); ok {
		return space.ID, true
	}
	return "", true
}

// repoSpaceName 返回 workDir 对应的仓库目录名（小写，worktree 取主仓库），
// 不在 git 仓库内或目录名不可用时返回空串。
func repoSpaceName(workDir string) (string, error) {
	out, err := runCmd(workDir, "git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	common := strings.TrimSpace(string(out))
	if common == "" {
		return "", nil
	}
	want := strings.ToLower(filepath.Base(filepath.Dir(common)))
	if isReservedSpaceName(want) {
		return "", nil
	}
	return want, nil
}

func lookup(workDir string) string {
	want, _ := CandidateName(workDir)
	if want == "" {
		return ""
	}

	out, err := runCmd(workDir, "nmem", "--json", "spaces", "list")
	if err != nil {
		return ""
	}
	var list struct {
		Spaces []struct {
			ID      string   `json:"id"`
			Name    string   `json:"name"`
			Key     string   `json:"key"`
			Aliases []string `json:"aliases"`
		} `json:"spaces"`
	}
	if json.Unmarshal(out, &list) != nil {
		return ""
	}
	for _, s := range list.Spaces {
		names := append([]string{s.ID, s.Name, s.Key}, s.Aliases...)
		for _, n := range names {
			if strings.ToLower(n) == want {
				if s.ID != "" {
					return s.ID
				}
				if s.Key != "" {
					return s.Key
				}
				return want
			}
		}
	}
	return ""
}

func defaultRunCmd(dir, name string, args ...string) ([]byte, error) {
	path, err := loginenv.LookPath(name)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), cmdLimit)
	defer cancel()
	cmd := procattr.HideWindow(exec.CommandContext(ctx, path, args...))
	cmd.Dir = dir
	cmd.Env = loginenv.Environ()
	return cmd.Output()
}
