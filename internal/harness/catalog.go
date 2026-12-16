package harness

import (
	"strings"
	"sync"
)

// dynamicCatalogProviders 保存运行期注册的 provider。IsCLICatalogProvider 的 switch 是内置 CLI 的
// 编译期枚举；自定义 ACP agent 只存在于配置里，启动时由 app 层注册进来。
var dynamicCatalogProviders sync.Map

// RegisterCLICatalogProvider 把 provider 标记为目录由 CLI 动态列出的 provider。
// 并发安全；空 id 忽略。
func RegisterCLICatalogProvider(provider string) {
	id := normalizeCatalogProvider(provider)
	if id == "" {
		return
	}
	dynamicCatalogProviders.Store(id, struct{}{})
}

// UnregisterCLICatalogProvider 去掉运行期注册的动态目录标记，只供测试清理。
func UnregisterCLICatalogProvider(provider string) {
	dynamicCatalogProviders.Delete(normalizeCatalogProvider(provider))
}

func normalizeCatalogProvider(provider string) string {
	return strings.ToLower(strings.TrimSpace(provider))
}

// IsCLICatalogProvider 判断模型目录是否由 CLI 动态列出。
func IsCLICatalogProvider(provider string) bool {
	switch normalizeCatalogProvider(provider) {
	case "commandcode", "cline", "pi", "omp", "copilot", "droid", "cursor", "opencode", "grok", "devin", "vibe":
		return true
	}
	_, ok := dynamicCatalogProviders.Load(normalizeCatalogProvider(provider))
	return ok
}
