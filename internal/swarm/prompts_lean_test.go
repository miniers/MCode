package swarm

import (
	"strings"
	"testing"

	"mcode/internal/config"
)

func TestLeanLeadPolicyVariants(t *testing.T) {
	for _, plansOnly := range []bool{false, true} {
		for _, mode := range []string{"off", "ai", "human"} {
			for _, tool := range []bool{false, true} {
				got := LeanLeadPolicy(plansOnly, mode, tool, "")
				if len(got) > 4500 {
					t.Errorf("plansOnly=%v mode=%s tool=%v: 精简策略 %d 字节，超出预算", plansOnly, mode, tool, len(got))
				}
				for _, want := range []string{"do them yourself with read-only tools", "Stop and report if:", reportStyleRule, finishRule} {
					if !strings.Contains(got, want) {
						t.Errorf("plansOnly=%v mode=%s tool=%v: 缺少 %q", plansOnly, mode, tool, want)
					}
				}
				if !strings.Contains(LeadPolicy(plansOnly, mode, tool), finishRule) {
					t.Errorf("plansOnly=%v mode=%s tool=%v: 标准策略缺少做完再停规则", plansOnly, mode, tool)
				}
				if tool != strings.Contains(got, "call swarm_delegate") {
					t.Errorf("tool=%v: swarm_delegate 说明不匹配", tool)
				}
				if tool == strings.Contains(got, "```swarm\n[") {
					t.Errorf("tool=%v: swarm 块示例不匹配", tool)
				}
				reviewed := mode != "off"
				if reviewed != strings.Contains(got, reviewMergeRule) || reviewed == strings.Contains(got, autoMergeRule) {
					t.Errorf("mode=%s: 合并规则不匹配", mode)
				}
				if (mode == "ai") != strings.Contains(got, "review concerns") {
					t.Errorf("mode=%s: AI 审查说明不匹配", mode)
				}
				if plansOnly != strings.Contains(got, "[Swarm · planning-only lead]") {
					t.Errorf("plansOnly=%v: 只规划段不匹配", plansOnly)
				}
			}
		}
	}
	if got := LeanLeadPolicy(false, "off", false, ""); !strings.Contains(got, "read each bee's diff") {
		t.Fatalf("精简策略应要求读 diff 而不是整个文件:\n%s", got)
	}
	if !strings.Contains(leanBeeReportRules(BeeConfig{ReadOnly: true}, false), "exact text of that line") {
		t.Fatal("只读 bee 的引用应附原文，供可信度核实")
	}
	if got := LeanLeadPolicy(false, "off", false, "  make check "); !strings.Contains(got, "`make check`") || strings.Contains(got, "run the full checks once") {
		t.Fatalf("check 命令未替换全量检查:\n%s", got)
	}
}

func TestLeanPromptStatesAcceptanceRules(t *testing.T) {
	got := LeanLeadPolicy(false, "off", false, "")
	for _, want := range []string{"-run", "grep -q", "timeout"} {
		if !strings.Contains(got, want) {
			t.Errorf("lean prompt missing acceptance rule %q", want)
		}
	}
}

func TestBeePromptLeanRules(t *testing.T) {
	d := Delegation{Task: "t", Prompt: "p", Acceptance: []string{"go test ./x/ -run TestX"}}
	classic := beePrompt("Aspen", d, BeeConfig{}, false)
	lean := beePrompt("Aspen", d, BeeConfig{LeanRules: true}, false)
	if strings.Contains(classic, "Failure budget") || !strings.Contains(lean, "Failure budget") {
		t.Fatal("LeanRules 未切换 bee 工作规则")
	}
	if !strings.Contains(lean, "## Acceptance") || !strings.Contains(lean, "`## Conclusion`") {
		t.Fatal("精简版丢了验收段或结论标题")
	}
	for _, cfg := range []BeeConfig{{}, {ReadOnly: true}, {WritePaths: []string{"docs/x.md"}}, {Interactive: true, SystemPrompt: "s"}} {
		cfg.LeanRules = true
		if n := len(leanBeeWorkRules(cfg, true)) + len(leanBeeReportRules(cfg, true)); n > 2400 {
			t.Errorf("%+v: 精简 bee 规则 %d 字节，超出预算", cfg, n)
		}
	}
}

func TestLeanTierPromptSection(t *testing.T) {
	t.Parallel()
	if got := LeanTierPromptSection(nil, config.DefaultSwarmTierID, nil); got != "" {
		t.Fatalf("empty tiers should return empty text, got %q", got)
	}

	var tiers []Tier
	for _, tier := range config.DefaultSwarmTiers() {
		tiers = append(tiers, Tier{
			ID: tier.ID, Name: tier.Name, Description: tier.Description,
			ReadOnly: tier.ReadOnly, SharedWorkspace: tier.SharedWorkspace,
			Interactive: tier.Interactive, WritePaths: tier.WritePaths,
			Provider: tier.Provider, Model: tier.Model, Effort: tier.Effort,
			FastMode: tier.FastMode, SystemPrompt: tier.SystemPrompt,
		})
	}

	got := LeanTierPromptSection(tiers, config.DefaultSwarmTierID, nil)
	for _, want := range []string{"$TMPDIR", "scoped go build", "- read (read-only):"} {
		if !strings.Contains(got, want) {
			t.Errorf("lean tier section missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "quoted source line") {
		t.Errorf("lean tier section includes the classic citation requirement:\n%s", got)
	}
	if len(got) >= len(TierPromptSection(tiers, config.DefaultSwarmTierID, nil)) {
		t.Errorf("lean tier section should be shorter than classic")
	}

	choreTiers := []Tier{{ID: "chore", Description: "Chore"}, {ID: "edit", Description: "Edit"}}
	base := ResolvedTier{Provider: "p", Model: "m", Effort: "medium"}
	identical := LeanTierPromptSection(choreTiers, "edit", map[string]ResolvedTier{
		"chore": base,
		"edit":  base,
	})
	if strings.Contains(identical, "- chore:") {
		t.Errorf("chore should be omitted when it resolves like the default tier:\n%s", identical)
	}
	for name, resolved := range map[string]map[string]ResolvedTier{
		"effort differs": {"chore": base, "edit": {Provider: "p", Model: "m", Effort: "high"}},
		"model differs":  {"chore": base, "edit": {Provider: "p", Model: "other", Effort: "medium"}},
	} {
		t.Run(name, func(t *testing.T) {
			if section := LeanTierPromptSection(choreTiers, "edit", resolved); !strings.Contains(section, "- chore: Chore") {
				t.Errorf("chore should be listed when %s:\n%s", name, section)
			}
		})
	}
	if section := LeanTierPromptSection(choreTiers, "edit", nil); !strings.Contains(section, "- chore: Chore") {
		t.Errorf("chore should be listed without resolved tiers:\n%s", section)
	}

	guarded := LeanTierPromptSection([]Tier{{ID: "docs", Description: "Docs", WritePaths: []string{"docs/*.md"}}}, "docs", nil)
	if !strings.Contains(guarded, tierWriteOnlyRule) {
		t.Errorf("write path rule missing:\n%s", guarded)
	}
	skippedGuarded := LeanTierPromptSection([]Tier{
		{ID: "chore", Description: "Chore", WritePaths: []string{"docs/*.md"}},
		{ID: "edit", Description: "Edit"},
	}, "edit", map[string]ResolvedTier{"chore": base, "edit": base})
	if !strings.Contains(skippedGuarded, tierWriteOnlyRule) {
		t.Errorf("write path rule missing when the guarded chore tier is omitted:\n%s", skippedGuarded)
	}
}
