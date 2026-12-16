package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"mcode/internal/apisource"
	"mcode/internal/config"
	"mcode/internal/locale"
	"mcode/internal/providers/acp"
	mcodeui "mcode/internal/ui"
)

// droidAPIKeyAccount 是 keyring 中 Droid API Key 的账号名。
const droidAPIKeyAccount = "droid.apiKey"

// providerSettingSpec 描述设置页中单个 Provider 的静态元信息。
type providerSettingSpec struct {
	id   string
	name string
	kind string // "cli" 或 "api"
}

// providerSettingSpecs 是设置页 Provider 列表的固定顺序。
// ACP Agent（droid/cline/cursor/opencode/grok/devin/vibe）与 CLI 家族按 Kind=cli，
// Anthropic 与 OpenAI 兼容预设按 Kind=api。
var providerSettingSpecs = []providerSettingSpec{
	{id: "agy", name: "Antigravity", kind: "native"},
	{id: "copilot", name: "GitHub Copilot", kind: "cli"},
	{id: "pi", name: "Pi", kind: "cli"},
	{id: "omp", name: "Omp", kind: "cli"},
	{id: "commandcode", name: "Command Code", kind: "cli"},
	{id: "droid", name: "Droid", kind: "cli"},
	{id: "cline", name: "Cline", kind: "cli"},
	{id: "cursor", name: "Cursor", kind: "cli"},
	{id: "opencode", name: "OpenCode", kind: "cli"},
	{id: "grok", name: "Grok", kind: "cli"},
	{id: "devin", name: "Devin", kind: "cli"},
	{id: "vibe", name: "Mistral Vibe", kind: "cli"},
	{id: "anthropic", name: "Anthropic", kind: "api"},
	{id: "openai", name: "OpenAI", kind: "api"},
	{id: "deepseek", name: "DeepSeek", kind: "api"},
	{id: "zai", name: "Z.ai", kind: "api"},
	{id: "meta", name: "Meta", kind: "api"},
}

func providerSettingSpecByID(id string) (providerSettingSpec, bool) {
	for _, spec := range providerSettingSpecs {
		if spec.id == id {
			return spec, true
		}
	}
	return providerSettingSpec{}, false
}

// providerSettingIsACP 判断该 Provider 是否按 ACP Agent 处理：
// 内置枚举（见 acp.Agents）或 providers.acp 里手写的任意 id。
func providerSettingIsACP(cfg config.Config, id string) bool {
	if _, ok := config.ACPProviderConfig(cfg.Providers.ACP, id); ok {
		return true
	}
	for _, a := range acp.Agents() {
		if string(a) == id {
			return true
		}
	}
	return false
}

// fillACPProviderSetting 用 providers.acp 里的一条配置填充设置项。
// 缺省时视为启用，与 registerExtraProviders 的注册逻辑一致。
func fillACPProviderSetting(s *mcodeui.ProviderSetting, cfg config.Config, secrets config.SecretStore) {
	pc, ok := config.ACPProviderConfig(cfg.Providers.ACP, s.ID)
	s.Enabled = !ok || pc.Enabled
	s.Bin = pc.Bin
	if s.ID == "droid" {
		s.Auth = pc.Auth
		s.HasAPIKey = hasProviderSecret(secrets, droidAPIKeyAccount)
	}
}

// providerSettingSecretAccount 返回 Provider 对应的 keyring 账号名；不支持 API Key 的返回空串。
func providerSettingSecretAccount(id string) string {
	if id == "droid" {
		return droidAPIKeyAccount
	}
	if id == "anthropic" {
		return "anthropic.apiKey"
	}
	if id == "openai" {
		return "openai.apiKey"
	}
	if preset, ok := apisource.PresetByID(id); ok {
		return preset.APIKeyAccount
	}
	return ""
}

// optionalTruePtr 在值为 true 时返回 nil，省略该项即视为开启。
func optionalTruePtr(enabled bool) *bool {
	if enabled {
		return nil
	}
	off := false
	return &off
}

// hasProviderSecret 判断 keyring 中是否已保存该账号的非空密钥。
func hasProviderSecret(secrets config.SecretStore, account string) bool {
	if secrets == nil || account == "" {
		return false
	}
	val, err := secrets.Get(account)
	return err == nil && strings.TrimSpace(val) != ""
}

// buildProviderSetting 由配置与凭据存储组装单个 Provider 的设置项。
func buildProviderSetting(cfg config.Config, secrets config.SecretStore, spec providerSettingSpec) mcodeui.ProviderSetting {
	s := mcodeui.ProviderSetting{
		ID:   spec.id,
		Name: spec.name,
		Kind: spec.kind,
	}

	switch spec.id {
	case "agy":
		s.Enabled = cfg.Providers.Agy.Enabled
		s.Bin = cfg.Providers.Agy.Bin
		s.AgyPrintModeConfirmed = cfg.Providers.Agy.AgyPrintModeConfirmed
	case "copilot":
		s.Enabled = cfg.Providers.Copilot.Enabled
		s.Bin = cfg.Providers.Copilot.Bin
	case "anthropic":
		// Anthropic 来源同时看配置开关与 Key：没有 Key 时仍显示为关闭。
		hasKey := hasProviderSecret(secrets, providerSettingSecretAccount(spec.id)) || hasProviderSecret(secrets, mcodeAnthropicAPIKeyAccount) || apisource.AnthropicAPIKey(nil) != ""
		s.HasAPIKey = hasKey
		s.Enabled = cfg.Providers.Anthropic.IsEnabled() && hasKey
	case "openai":
		s.Enabled = cfg.Providers.OpenAI.Enabled
		s.BaseURL = cfg.Providers.OpenAI.BaseURL
		s.Model = cfg.Providers.OpenAI.Model
		s.HasAPIKey = hasProviderSecret(secrets, providerSettingSecretAccount(spec.id))
	case "pi":
		s.Enabled = cfg.Providers.Pi.Enabled
		s.Bin = cfg.Providers.Pi.Bin
		s.PiCacheLong = cfg.Providers.Pi.PiCacheLong
		s.PiVisionModel = cfg.Providers.Pi.PiVisionModel
	case "omp":
		s.Enabled = cfg.Providers.Omp.Enabled
		s.Bin = cfg.Providers.Omp.Bin
	case "commandcode":
		s.Enabled = cfg.Providers.CommandCode.Enabled
		s.Bin = cfg.Providers.CommandCode.Bin
	case "droid", "cline", "cursor", "opencode", "grok", "devin", "vibe":
		fillACPProviderSetting(&s, cfg, secrets)
	default:
		if providerSettingIsACP(cfg, spec.id) {
			fillACPProviderSetting(&s, cfg, secrets)
			return s
		}
		preset, ok := apisource.PresetByID(spec.id)
		if !ok {
			return s
		}
		pc := cfg.Providers.Presets[spec.id]
		s.Enabled = pc.Enabled
		s.BaseURL = pc.BaseURL
		s.Model = pc.Model
		s.DefaultBaseURL = preset.DefaultBaseURL
		s.DefaultModel = preset.DefaultModel
		s.HasAPIKey = hasProviderSecret(secrets, preset.APIKeyAccount)
	}
	return s
}

// applyACPProviderSetting 把设置写回 providers.acp 的对应条目；
// 只覆盖 Enabled/Bin（droid 另加 Auth），保留 Args/Env 等设置页不展示的字段。
func applyACPProviderSetting(cfg *config.Config, id string, s mcodeui.ProviderSetting) {
	// 写回用户原来的 key：大小写不同时另存一条会让同一 agent 出现两份配置。
	key := id
	for k := range cfg.Providers.ACP {
		if strings.EqualFold(strings.TrimSpace(k), id) {
			key = k
			break
		}
	}
	pc := cfg.Providers.ACP[key]
	pc.Enabled = s.Enabled
	pc.Bin = strings.TrimSpace(s.Bin)
	if id == "droid" {
		pc.Auth = strings.TrimSpace(s.Auth)
	}
	if cfg.Providers.ACP == nil {
		cfg.Providers.ACP = make(map[string]config.ProviderConfig)
	}
	cfg.Providers.ACP[key] = pc
}

// applyProviderSetting 把设置页提交的单个 Provider 配置写回配置结构体。
func applyProviderSetting(cfg *config.Config, id string, s mcodeui.ProviderSetting) {
	switch id {
	case "agy":
		cfg.Providers.Agy.AgyPrintModeConfirmed = s.AgyPrintModeConfirmed
	case "copilot":
		cfg.Providers.Copilot.Enabled = s.Enabled
		cfg.Providers.Copilot.Bin = strings.TrimSpace(s.Bin)
	case "anthropic":
		cfg.Providers.Anthropic.Enabled = optionalTruePtr(s.Enabled)
	case "openai":
		cfg.Providers.OpenAI.Enabled = s.Enabled
		cfg.Providers.OpenAI.BaseURL = strings.TrimSpace(s.BaseURL)
		cfg.Providers.OpenAI.Model = strings.TrimSpace(s.Model)
	case "pi":
		cfg.Providers.Pi.Enabled = s.Enabled
		cfg.Providers.Pi.Bin = strings.TrimSpace(s.Bin)
		cfg.Providers.Pi.PiCacheLong = s.PiCacheLong
		cfg.Providers.Pi.PiVisionModel = strings.TrimSpace(s.PiVisionModel)
	case "omp":
		cfg.Providers.Omp.Enabled = s.Enabled
		cfg.Providers.Omp.Bin = strings.TrimSpace(s.Bin)
	case "commandcode":
		cfg.Providers.CommandCode.Enabled = s.Enabled
		cfg.Providers.CommandCode.Bin = strings.TrimSpace(s.Bin)
	case "droid", "cline", "cursor", "opencode", "grok", "devin", "vibe":
		applyACPProviderSetting(cfg, id, s)
	default:
		if providerSettingIsACP(*cfg, id) {
			applyACPProviderSetting(cfg, id, s)
			return
		}
		pc := cfg.Providers.Presets[id]
		pc.Enabled = s.Enabled
		pc.BaseURL = strings.TrimSpace(s.BaseURL)
		pc.Model = strings.TrimSpace(s.Model)
		if cfg.Providers.Presets == nil {
			cfg.Providers.Presets = make(map[string]config.PresetProviderConfig)
		}
		cfg.Providers.Presets[id] = pc
	}
}

// ProviderSettings 读取设置页的 Provider 配置列表（桌面专用，不走 RPC）。
// 静态名单在前；providers.acp 里不在名单上的自定义 id 按字母序追加在后。
// API Key 不回传明文，只用 HasAPIKey 表示是否已保存。
func (c *Client) ProviderSettings(ctx context.Context) ([]mcodeui.ProviderSetting, error) {
	c.providersMu.Lock()
	dataDir := c.dataDir
	secrets := c.secrets
	c.providersMu.Unlock()

	cfg, err := config.Load(dataDir)
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}

	res := make([]mcodeui.ProviderSetting, 0, len(providerSettingSpecs)+len(cfg.Providers.ACP))
	known := make(map[string]bool, len(providerSettingSpecs))
	for _, spec := range providerSettingSpecs {
		known[spec.id] = true
		res = append(res, buildProviderSetting(cfg, secrets, spec))
	}
	for _, id := range customACPProviderIDs(cfg, known) {
		res = append(res, buildProviderSetting(cfg, secrets, providerSettingSpec{id: id, name: id, kind: "cli"}))
	}
	return res, nil
}

// customACPProviderIDs 返回 providers.acp 里不在静态名单上的 id，按 id 排序。
func customACPProviderIDs(cfg config.Config, known map[string]bool) []string {
	ids := make([]string, 0)
	for id := range cfg.Providers.ACP {
		id = strings.ToLower(strings.TrimSpace(id))
		if id == "" || known[id] {
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// releaseReplacedHarness 注销即将被替换的 harness，先让它放掉空闲驻留的子进程。
// 正在执行的轮次不受影响（只支持 CloseIdle 的 harness 才做这步）；用接口探测，避免 app 层依赖具体 provider。
func (c *Client) releaseReplacedHarness(kind string) {
	if c.backend == nil {
		return
	}
	if old := c.backend.RegisteredHarness(kind); old != nil {
		if closer, ok := old.(interface{ CloseIdle() }); ok {
			closer.CloseIdle()
		}
	}
	c.backend.UnregisterHarness(kind)
}

// SaveProviderSetting 保存单个 Provider 的配置并热更新运行时 harness（桌面专用，不走 RPC）；
// apiKey 为空表示保留已保存的 Key。
func (c *Client) SaveProviderSetting(ctx context.Context, s mcodeui.ProviderSetting, apiKey string) (mcodeui.ProviderSetting, error) {
	c.providersMu.Lock()
	defer c.providersMu.Unlock()

	id := strings.TrimSpace(s.ID)
	spec, ok := providerSettingSpecByID(id)
	if !ok {
		// providers.acp 里手写的自定义 ACP Agent 同样可保存：展示名用 id，Kind 固定为 cli。
		cfg, err := config.Load(c.dataDir)
		if err != nil {
			return mcodeui.ProviderSetting{}, fmt.Errorf("load config: %w", err)
		}
		if !providerSettingIsACP(cfg, id) {
			return mcodeui.ProviderSetting{}, errors.New(locale.T("appUnknownProviderID", "id", fmt.Sprintf("%q", s.ID)))
		}
		spec = providerSettingSpec{id: id, name: id, kind: "cli"}
	}

	trimmedKey := strings.TrimSpace(apiKey)
	var account, oldKey string
	var oldKeyExists bool
	if trimmedKey != "" {
		account = providerSettingSecretAccount(spec.id)
		if account == "" {
			return mcodeui.ProviderSetting{}, errors.New(locale.T("appProviderAPIKeyUnsupported", "id", spec.id))
		}
		if c.secrets == nil {
			return mcodeui.ProviderSetting{}, errors.New(locale.T("appSecretStoreUnavailableSaveKey"))
		}
		var err error
		oldKey, err = c.secrets.Get(account)
		if err != nil && !errors.Is(err, config.ErrSecretNotFound) {
			return mcodeui.ProviderSetting{}, fmt.Errorf("read api key from secrets: %w", err)
		}
		oldKeyExists = err == nil
		if err := c.secrets.Set(account, trimmedKey); err != nil {
			return mcodeui.ProviderSetting{}, fmt.Errorf("save api key to secrets: %w", err)
		}
	}

	if err := config.Update(c.dataDir, func(latest *config.Config) error {
		applyProviderSetting(latest, spec.id, s)
		return nil
	}); err != nil {
		if trimmedKey != "" {
			var restoreErr error
			if oldKeyExists {
				restoreErr = c.secrets.Set(account, oldKey)
			} else {
				restoreErr = c.secrets.Delete(account)
			}
			err = errors.Join(err, restoreErr)
		}
		return mcodeui.ProviderSetting{}, fmt.Errorf("save config: %w", err)
	}

	cfg, err := config.Load(c.dataDir)
	if err != nil {
		return mcodeui.ProviderSetting{}, fmt.Errorf("load config: %w", err)
	}

	// 热更新运行时注册：先注销旧 harness，启用时按新配置重建并注册。
	// ACP（droid/cline/cursor/opencode/grok/devin/vibe）的 harness 由启动时的 ACP 循环构造（含 droid 认证环境变量），
	// 此处只写配置，启用/停用与 Bin、Auth 变更均需重启后生效。
	if c.backend != nil && spec.id != "agy" && !providerSettingIsACP(cfg, spec.id) {
		c.releaseReplacedHarness(spec.id)
		if spec.id == "anthropic" {
			// 先注销后重建：保存了新 Key 时按最新来源重新注册，没有 Key 时保持注销。
			if _, ok := findAPISource(apisource.Resolve(cfg, c.secrets), anthropicEngineKind); ok {
				c.backend.RegisterHarness(newAnthropicEngineHarness(cfg, c.secrets, c.dataDir, c.mcp))
			}
		} else if h, ok := buildProviderHarness(cfg, c.secrets, spec.id, c.mcp); ok {
			c.backend.RegisterHarness(h)
		}
	}

	return buildProviderSetting(cfg, c.secrets, spec), nil
}
