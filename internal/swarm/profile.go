package swarm

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// ProfilesFileName 是旧版遗留的 Profile 文件名（hydra-profiles.json），仅用于导入旧数据；
// 编排现在从配置里的档位读取执行配置，不再写这个文件。
const ProfilesFileName = "hydra-profiles.json"

// BeeProfile 是一份用途定制的 bee 配置（如 "quick"、"deep"）：Lead 在委派里按名字
// 指名它，该 bee 就跑在 Profile 的模型与强度上。空字段表示继承配对的 bee 字段。
type BeeProfile struct {
	Name         string   `json:"name"`
	Provider     string   `json:"provider,omitempty"`
	Model        string   `json:"model,omitempty"`
	Effort       string   `json:"effort,omitempty"`
	SystemPrompt string   `json:"system_prompt,omitempty"`
	AllowedTools []string `json:"allowed_tools,omitempty"`
	DeniedTools  []string `json:"denied_tools,omitempty"`
}

// LoadProfiles 从 path 读取 Profile 数组：path 为空或文件不存在时返回 nil, nil；
// 文件内容是 BeeProfile 的 JSON 数组；Name 为空的条目会被丢弃。
func LoadProfiles(path string) ([]BeeProfile, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	var raw []BeeProfile
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}

	var out []BeeProfile
	for _, p := range raw {
		if strings.TrimSpace(p.Name) == "" {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

// FindProfile 按名字查找 Profile：name 先去除首尾空白，为空时返回 false；
// 之后大小写不敏感地匹配 Profile 的名字。
func FindProfile(ps []BeeProfile, name string) (BeeProfile, bool) {
	want := strings.TrimSpace(name)
	if want == "" {
		return BeeProfile{}, false
	}
	for _, p := range ps {
		if strings.EqualFold(strings.TrimSpace(p.Name), want) {
			return p, true
		}
	}
	return BeeProfile{}, false
}

// BeeConfig 是一次 bee 派发最终生效的执行配置。
type BeeConfig struct {
	Provider string
	Model    string
	Effort   string
	// FallbackEffort 保存未指定模型的档位自带推理强度：不直接写进 Effort，交给 resolveBeeRuntime 在默认 Effort 之后兜底。
	FallbackEffort  string
	FastMode        bool
	SystemPrompt    string
	Profile         string
	PairID          string
	Tier            string
	ReadOnly        bool
	SharedWorkspace bool
	Interactive     bool
	// WritePaths 非空时该 bee 只能把匹配这些 glob 的改动合并回主工作区。
	WritePaths  []string
	DirectModel bool
	// LeanRules 为 true 时工作与汇报规则用精简版（设置「编排策略 · 精简」）。
	LeanRules bool
}

// ResolveInput 是解析一次 bee 派发所需的全部输入。
type ResolveInput struct {
	NormalizeBee    func(provider, model string) (string, string)
	Delegation      Delegation
	Profiles        []BeeProfile
	Pairs           []Pair
	Tiers           []Tier
	DefaultTier     string
	PairID          string
	ThreadOverrides map[string]TierOverride
	UserMessage     string
	ProviderEnabled func(string) bool
	// SessionBeeProvider/SessionBeeModel 是会话里选的子代理模型；档位自带模型时优先用档位模型，否则用会话模型。
	SessionBeeProvider string
	SessionBeeModel    string
	// SessionBeeEffort 跟随会话模型生效；会话只选强度时，仍可覆盖档位强度。
	SessionBeeEffort string
}

// ResolveBeeConfig 按「档位/Profile 模型优先于会话子代理模型 → 配对覆盖 → 线程覆盖 → 委派直属指定」的顺序逐层覆盖
// （非空才覆盖），返回最终配置以及给 Lead 的中文提示。这里不套用任何全局默认 Provider。
func ResolveBeeConfig(in ResolveInput) (BeeConfig, []string) {
	var cfg BeeConfig
	apply := func(provider, model, effort string) {
		if in.NormalizeBee != nil {
			provider, model = in.NormalizeBee(provider, model)
		}
		applyBeeFields(&cfg, provider, model, effort)
	}
	var notes []string
	d := in.Delegation
	tierHasModel := false

	// a. 确定档位引用
	ref := strings.TrimSpace(d.Tier)
	if ref == "" {
		ref = strings.TrimSpace(d.Profile)
	}
	if ref == "" {
		ref = strings.TrimSpace(in.DefaultTier)
	}

	applyTier := func(tier Tier) {
		tierHasModel = strings.TrimSpace(tier.Provider) != "" || strings.TrimSpace(tier.Model) != ""
		tierEffort := tier.Effort
		if !tierHasModel {
			// 档位自身未指定模型时，自带 Effort 降为兜底：最终用默认模型且配了 DefaultEffort 时让位。
			cfg.FallbackEffort = tierEffort
			tierEffort = ""
		}
		apply(tier.Provider, tier.Model, tierEffort)
		cfg.FastMode = tier.FastMode
		if _, sys := tier.promptTexts(); sys != "" {
			cfg.SystemPrompt = sys
		}
		cfg.ReadOnly = tier.ReadOnly
		cfg.SharedWorkspace = tier.SharedWorkspace && !tier.ReadOnly
		cfg.Interactive = tier.Interactive && !tier.ReadOnly
		if !cfg.SharedWorkspace {
			cfg.WritePaths = append([]string(nil), tier.WritePaths...)
		}
		cfg.Tier = tier.ID
	}

	// b. 匹配档位或降级匹配 legacy Profile
	if tier, ok := FindTier(in.Tiers, ref); ok {
		applyTier(tier)
	} else if ref != "" {
		if p, ok := FindProfile(in.Profiles, ref); ok {
			tierHasModel = strings.TrimSpace(p.Provider) != "" || strings.TrimSpace(p.Model) != ""
			apply(p.Provider, p.Model, p.Effort)
			cfg.SystemPrompt = p.SystemPrompt
			cfg.Profile = p.Name
		} else if len(in.Tiers) == 0 {
			notes = append(notes, fmt.Sprintf("Profile %q not found; dispatched with the default configuration", ref))
		} else {
			notes = append(notes, fmt.Sprintf("Tier %q not found; dispatched with the default tier %q", ref, in.DefaultTier))
			if defTier, ok := FindTier(in.Tiers, in.DefaultTier); ok {
				applyTier(defTier)
			}
		}
	}

	// b2. 档位/Profile 自带模型时优先于会话模型；无模型时会话模型生效。
	// 会话只选强度时仍可覆盖档位强度；配对/线程覆盖与委派明确授权的直属模型仍在后面覆盖。
	sessionApplied := false
	if in.SessionBeeModel != "" && !tierHasModel {
		apply(in.SessionBeeProvider, in.SessionBeeModel, in.SessionBeeEffort)
		sessionApplied = true
	} else if in.SessionBeeModel == "" && in.SessionBeeEffort != "" {
		// 只选了强度没选模型时，仅沿用档位模型覆盖强度，不算会话模型生效。
		apply("", "", in.SessionBeeEffort)
	}

	// c. Pair 覆盖（针对当前 lead 线程配对）
	if in.PairID != "" {
		if p, ok := FindPair(in.Pairs, in.PairID); ok {
			cfg.PairID = p.ID
			if p.BeeTiers != nil && cfg.Tier != "" {
				if ov, exists := p.BeeTiers[cfg.Tier]; exists {
					apply(ov.Provider, ov.Model, ov.Effort)
					if ov.FastMode != nil {
						cfg.FastMode = *ov.FastMode
					}
				}
			}
		}
	}

	// d. Thread 覆盖
	if in.ThreadOverrides != nil && cfg.Tier != "" {
		if ov, exists := in.ThreadOverrides[cfg.Tier]; exists {
			apply(ov.Provider, ov.Model, ov.Effort)
			if ov.FastMode != nil {
				cfg.FastMode = *ov.FastMode
			}
		}
	}

	// e. 委派自带直属字段
	if d.Pair != "" {
		if p, ok := FindPair(in.Pairs, d.Pair); ok {
			if MentionsInMessage(in.UserMessage, p.ID) || MentionsInMessage(in.UserMessage, p.Name) {
				cfg.PairID = p.ID
				cfg.DirectModel = true
				if p.BeeTiers != nil && cfg.Tier != "" {
					if ov, exists := p.BeeTiers[cfg.Tier]; exists {
						apply(ov.Provider, ov.Model, ov.Effort)
						if ov.FastMode != nil {
							cfg.FastMode = *ov.FastMode
						}
					} else {
						apply(p.BeeProvider, p.BeeModel, p.BeeEffort)
						cfg.FastMode = p.BeeFastMode
					}
				} else {
					apply(p.BeeProvider, p.BeeModel, p.BeeEffort)
					cfg.FastMode = p.BeeFastMode
				}
			} else {
				notes = append(notes, fmt.Sprintf("The user's message did not authorize pair %q; dispatched with tier %q", d.Pair, cfg.Tier))
			}
		} else {
			notes = append(notes, fmt.Sprintf("Pair %q not found; dispatched with the default configuration", d.Pair))
		}
	}

	if d.Provider != "" || d.Model != "" {
		if AuthorizeDirectModel(in.UserMessage, d.Provider, d.Model, in.ProviderEnabled) {
			apply(d.Provider, d.Model, "")
			cfg.DirectModel = true
		} else {
			target := d.Model
			if target == "" {
				target = d.Provider
			}
			notes = append(notes, fmt.Sprintf("The user's message did not authorize model %q; dispatched with tier %q", target, cfg.Tier))
		}
	}

	// 仅在委派明确授权的直属模型（含授权配对）覆盖会话模型时提示；
	// 配对和线程覆盖是用户配置，档位列表已显示实际模型。
	if sessionApplied && cfg.DirectModel && cfg.Model != in.SessionBeeModel {
		notes = append(notes, fmt.Sprintf("Session bee model %s was overridden by a later setting; %s is used instead", providerModelLabel(in.SessionBeeProvider, in.SessionBeeModel), providerModelLabel(cfg.Provider, cfg.Model)))
	}

	return cfg, notes
}

// providerModelLabel 把 provider 与 model 拼成一条可读标签：provider 为空时只显示 model，避免出现「/gpt-5」。
func providerModelLabel(provider, model string) string {
	if provider == "" {
		return model
	}
	if model == "" {
		return provider
	}
	return provider + "/" + model
}

// applyBeeFields 用一层解析结果覆盖配置：只在值非空时覆盖；
// Provider 被改成不同值时，若该层没给 Model，则清空 Model，避免二者错配。
func applyBeeFields(cfg *BeeConfig, provider, model, effort string) {
	if provider != "" {
		if provider != cfg.Provider && model == "" {
			cfg.Model = ""
		}
		cfg.Provider = provider
	}
	if model != "" {
		cfg.Model = model
	}
	if effort != "" {
		cfg.Effort = effort
	}
}
