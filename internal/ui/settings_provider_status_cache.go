package mcodeui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"mcode/internal/fsutil"
	"mcode/internal/providers/agy/accounts"
)

// providerStatusCacheFileName 是模型供应商状态缓存的文件名，保存在 mcode 数据目录下
// （与 ui-state.json 同目录，见 ui_state.go 的 uiStatePath）。
const providerStatusCacheFileName = "provider-status-cache.json"

// providerStatusCacheVersion 是缓存文件的结构版本；读到其他版本时视为没有缓存。
const providerStatusCacheVersion = 2

// providerStatusCache 是模型供应商页最近一次成功加载的结果快照：页面打开时先同步读它立即渲染，
// 再在后台刷新并在完成后写回。嵌套结构复用 UI 侧的类型，字段名即 Go 字段名。
type providerStatusCache struct {
	Version    int                              `json:"version"`
	SavedAt    string                           `json:"savedAt"`
	Available  map[string]bool                  `json:"available,omitempty"`
	Versions   map[string]ProviderVersionInfo   `json:"versions,omitempty"`
	VersionErr map[string]string                `json:"versionErr,omitempty"`
	Account    map[string]ProviderAccountInfo   `json:"account,omitempty"`
	Quota      map[string][]ProviderQuotaWindow `json:"quota,omitempty"`
	Credits    map[string]ProviderCredits       `json:"credits,omitempty"`
	Settings   map[string]ProviderSetting       `json:"settings,omitempty"`
	CLIIDs     []string                         `json:"cliIDs,omitempty"`

	// agy（Antigravity）账号快照：账号列表、默认账号与「本机已登录」状态。
	AgyAccounts   []accounts.Account `json:"agyAccounts,omitempty"`
	AgyDefaultID  string             `json:"agyDefaultID,omitempty"`
	AgyLocalLogin bool               `json:"agyLocalLogin,omitempty"`
}

// providerStatusCachePath 返回缓存文件路径：优先用设置页的数据目录，缺失时沿用
// ui_state.go 的 resolveDataDirFallback（MCODE_DATA 或 ~/.mcode）；都取不到时返回空串。
func providerStatusCachePath(dataDir string) string {
	if dataDir == "" {
		dataDir = resolveDataDirFallback()
	}
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, providerStatusCacheFileName)
}

// loadProviderStatusCache 读取缓存；文件缺失、损坏或版本不符时返回 false。
func loadProviderStatusCache(dataDir string) (providerStatusCache, bool) {
	path := providerStatusCachePath(dataDir)
	if path == "" {
		return providerStatusCache{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return providerStatusCache{}, false
	}
	var cache providerStatusCache
	if err := json.Unmarshal(data, &cache); err != nil {
		return providerStatusCache{}, false
	}
	if cache.Version != providerStatusCacheVersion {
		return providerStatusCache{}, false
	}
	return cache, true
}

// providerStatusCacheMu 串行化缓存文件的读改写，避免供应商行与 agy 账号两个刷新流程互相覆盖。
var providerStatusCacheMu sync.Mutex

// providerStatusCacheWriters 跟踪可能写供应商状态缓存的后台 goroutine，测试删除数据目录前据此等待写完。
var providerStatusCacheWriters sync.WaitGroup

// updateProviderStatusCache 读入现有缓存、交给 mutate 修改后原子写回；写盘失败静默。
func updateProviderStatusCache(dataDir string, mutate func(*providerStatusCache)) {
	providerStatusCacheMu.Lock()
	defer providerStatusCacheMu.Unlock()

	path := providerStatusCachePath(dataDir)
	if path == "" {
		return
	}
	cache, _ := loadProviderStatusCache(dataDir)
	cache.Version = providerStatusCacheVersion
	mutate(&cache)
	cache.SavedAt = time.Now().UTC().Format(time.RFC3339)
	_ = saveProviderStatusCache(path, cache)
}

// saveProviderStatusCache 原子写入缓存文件：先写同目录临时文件再重命名覆盖，
// 与 ui_state.go 的 saveUIStateFile 同一套落盘方式。
func saveProviderStatusCache(path string, cache providerStatusCache) error {
	data, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, data, 0o600)
}

// applyProviderStatusCache 用缓存快照填充供应商行状态，供页面打开时立即渲染（调用方需持有 st.mu）。
func applyProviderStatusCache(st *SettingsState, cache providerStatusCache) {
	st.providerRows.loaded = true
	st.providerRows.available = cache.Available
	st.providerRows.versions = cache.Versions
	st.providerRows.versionErr = cache.VersionErr
	st.providerRows.account = cache.Account
	st.providerRows.quota = cache.Quota
	st.providerRows.credits = cache.Credits
	st.providerRows.settings = cache.Settings
	st.providerRows.cliIDs = cache.CLIIDs
	if st.providerRows.binDraft == nil {
		st.providerRows.binDraft = make(map[string]string)
	}
	for _, id := range cache.CLIIDs {
		st.providerRows.binDraft[id] = cache.Settings[id].Bin
	}
	if st.providerRows.visionDraft == nil {
		st.providerRows.visionDraft = make(map[string]string)
	}
	for _, id := range cache.CLIIDs {
		st.providerRows.visionDraft[id] = cache.Settings[id].PiVisionModel
	}
	if st.providerRows.saveErr == nil {
		st.providerRows.saveErr = make(map[string]string)
	}
	if st.providerRows.saving == nil {
		st.providerRows.saving = make(map[string]bool)
	}
	if st.providerRows.updateBusy == nil {
		st.providerRows.updateBusy = make(map[string]bool)
	}
	if st.providerRows.updateMsg == nil {
		st.providerRows.updateMsg = make(map[string]string)
	}
}

// providerVersionResolved 表示版本探测已经解析到可执行文件：即使 --version 执行失败
// （例如命令不支持该参数），路径解析成功也说明该 Provider 已安装。
