package mcodeui

import (
	"strings"

	"mcode/internal/locale"
)

// magpieEnabledRow 是「已启用」区块里的一行：端点、端点侧模型 ID 与展示用名称。
type magpieEnabledRow struct {
	Endpoint        PiMagpieEndpoint
	EndpointModelID string
	ModelName       string
}

// magpieEnabledRows 按端点顺序、端点内按 Selected 顺序列出已启用模型。
func magpieEnabledRows(catalog []ModelInfo, endpoints []PiMagpieEndpoint) []magpieEnabledRow {
	var rows []magpieEnabledRow
	for _, ep := range endpoints {
		for _, id := range ep.Selected {
			rows = append(rows, magpieEnabledRow{
				Endpoint:        ep,
				EndpointModelID: id,
				ModelName:       magpieEnabledModelName(catalog, ep, id),
			})
		}
	}
	return rows
}

// magpieEnabledModelName 返回已启用模型的展示名：端点名称优先，其次目录名称，最后用 ID。
func magpieEnabledModelName(catalog []ModelInfo, ep PiMagpieEndpoint, modelID string) string {
	for _, m := range ep.Models {
		if m.ID != modelID {
			continue
		}
		if name := strings.TrimSpace(m.Name); name != "" {
			return name
		}
		break
	}
	fullID := ep.ProviderID + "/" + modelID
	for _, m := range catalog {
		if m.ID != fullID {
			continue
		}
		if name := strings.TrimSpace(m.Name); name != "" {
			return name
		}
		break
	}
	return modelID
}

// magpieAddModelPin 把模型加入「你的模型」：与通用模型行的「+」行为保持一致。
// 这段逻辑来自 settings_page_models.go 的行内「+」，改成公共函数供新面板调用。
func magpieAddModelPin(st *SettingsState, ps *modelsPageState, client Client, pin ModelPin) {
	if client == nil || ps == nil || !ps.canEdit() || !canAddModel(ps.pins, ps.limit, pin) {
		return
	}
	ps.changePin(st, client, pin, true, nil)
}

// magpieModelFamilyRank 返回系列标题的排序权重：Claude 在前，其他在最后。
func magpieModelFamilyRank(title string) int {
	switch title {
	case "Claude":
		return 0
	case locale.T("miscOther"):
		return 2
	}
	return 1
}

// magpieModelFamily 从模型 ID 推导展示用系列名：去掉路由前缀后按开头的字母识别，
// 识别不了的归入「其他」。
func magpieModelFamily(id string) string {
	rest := strings.TrimSpace(id)
	if i := strings.Index(rest, "/"); i >= 0 {
		rest = rest[i+1:]
	}
	lower := strings.ToLower(rest)
	known := []struct {
		prefix string
		title  string
	}{
		{"claude", "Claude"},
		{"gpt", "GPT"},
		{"glm", "GLM"},
		{"gemini", "Gemini"},
		{"deepseek", "DeepSeek"},
		{"qwen", "Qwen"},
		{"mimo", "MiMo"},
		{"kimi", "Kimi"},
		{"grok", "Grok"},
	}
	for _, k := range known {
		if strings.HasPrefix(lower, k.prefix) {
			return k.title
		}
	}
	return locale.T("miscOther")
}
