// Package cline 提供 Cline 的模型目录：
// 模型来自 ACP 探测，尚未探测到时用包内置的初始列表（Cline 没有 HTTP 模型列表端点）。
package cline

import (
	"context"
	"strings"

	"mcode/internal/providers/acp"
	"mcode/internal/providers/loginenv"
	"mcode/internal/providers/modelcache"
)

// Model 是模型列表里的一行。
type Model struct {
	ID            string
	Name          string
	Detail        string
	Default       bool
	ContextWindow int
	// Secondary 表示该模型不属于当前登录渠道，默认收进“更多模型”。
	Secondary bool
}

// SeedModels 返回 Cline 的初始模型列表（每次调用返回新切片）。
func SeedModels() []Model {
	return []Model{
		{
			ID:      "cline-pass/deepseek-v4.1-flash",
			Name:    "DeepSeek V4.1 Flash",
			Detail:  "Smarter and more efficient, with 1M context window",
			Default: true,
		},
		{
			ID:     "cline-pass/deepseek-v4-pro",
			Name:   "DeepSeek V4 Pro",
			Detail: "Frontier reasoning and coding with 1M context window",
		},
		{
			ID:     "cline-pass/mimo-v2.6-flash",
			Name:   "MiMo-V2.6-Flash",
			Detail: "Mixture-of-Experts architecture with 309B total parameters",
		},
		{
			ID:     "cline-pass/glm-5.3",
			Name:   "GLM-5.3",
			Detail: "Z-AI's new top open-weights model",
		},
	}
}

// lastPathComponent 取 "cline-pass/deepseek-v4.1-flash" 的最后一段。
func lastPathComponent(value string) string {
	if index := strings.LastIndex(value, "/"); index >= 0 {
		return value[index+1:]
	}
	return value
}

var modelCache modelcache.Cache[Model]

// CachedModels 返回 Cline 经 ACP 探测到的模型目录；
// 目录保留账号的全部渠道模型，不属于当前渠道的标为 Secondary 交给界面折叠。
// 尚未探测到时返回 SeedModels，并在后台起一次 `cline --acp` 会话读取目录
// （找不到 CLI、未登录或失败后 10 分钟内不再重试）。
func CachedModels() []Model {
	if models := modelCache.Get(fetchCachedModels); len(models) > 0 {
		return models
	}
	return SeedModels()
}

// RefreshModels 强制重新探测 Cline 的模型目录。
func RefreshModels(ctx context.Context, binary string) error {
	return modelCache.Refresh(ctx, func(ctx context.Context) ([]Model, error) {
		return fetchModelsWithBinary(ctx, binary)
	})
}

func fetchCachedModels(ctx context.Context) ([]Model, error) {
	return fetchModelsWithBinary(ctx, acp.DefaultBinary(acp.AgentCline))
}

func fetchModelsWithBinary(ctx context.Context, binary string) ([]Model, error) {
	if binary == "" {
		binary = acp.DefaultBinary(acp.AgentCline)
	}
	var models []Model
	bin, err := loginenv.LookPath(binary)
	if err == nil {
		var probed []acp.ProbedModel
		probed, err = acp.ProbeModels(ctx, acp.AgentCline, bin)
		models = probedModels(probed)
		if provider := acp.ClineProviderID(); provider != "" {
			models = markProviderModels(models, provider)
		}
	}
	return models, err
}

// markProviderModels 标记 id 不属于 provider（形如 cline-pass/…）的模型为次要模型：
// 账号走 ClinePass 订阅时，cline-free 等其他渠道的模型默认收进界面上的“更多模型”。
// 主模型排在前、次要模型排在后，各组内保持原顺序；没有任何主模型时原样返回，全部保持非次要。
// Default 只落在主模型上：原来的 Default 若是次要模型就清掉，主模型里没有 Default 时取第一个主模型。
func markProviderModels(models []Model, provider string) []Model {
	prefix := provider + "/"
	primary := make([]Model, 0, len(models))
	secondary := make([]Model, 0, len(models))
	for _, m := range models {
		if strings.HasPrefix(m.ID, prefix) {
			primary = append(primary, m)
			continue
		}
		m.Secondary = true
		secondary = append(secondary, m)
	}
	if len(primary) == 0 {
		return models
	}
	hasDefault := false
	for _, m := range primary {
		hasDefault = hasDefault || m.Default
	}
	for i := range secondary {
		secondary[i].Default = false
	}
	if !hasDefault {
		primary[0].Default = true
	}
	return append(primary, secondary...)
}

// probedModels 把 ACP 广告的模型转成目录行：Agent 当前选中的模型为默认，没有时取第一行。
func probedModels(probed []acp.ProbedModel) []Model {
	out := make([]Model, 0, len(probed))
	hasDefault := false
	for _, p := range probed {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			name = lastPathComponent(p.ID)
		}
		out = append(out, Model{ID: p.ID, Name: name, Detail: p.Description, Default: p.Current && !hasDefault})
		hasDefault = hasDefault || p.Current
	}
	if !hasDefault && len(out) > 0 {
		out[0].Default = true
	}
	return out
}
