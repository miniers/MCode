package swarm

import (
	"fmt"
	"strings"
)

// 精简版编排策略（设置「编排策略 · 精简」）：借鉴 agy Orchestrator 的规划/执行分工，
// 只讲决策——规划深度按需求定、问题与只读调研由主代理自己做、brief 末尾写失效信号、
// bee 有明确的失败预算；格式细节交给代码里的拦截与拒绝消息。
// 按段组装，不在整段文本上做字符串替换，改一句不会让别的分支悄悄失效。

// LeanLeadPolicy 返回精简版主代理策略；参数含义与 LeadPolicyWithCheck 相同。
func LeanLeadPolicy(plansOnly bool, reviewMode string, delegateTool bool, check string) string {
	mode := strings.ToLower(strings.TrimSpace(reviewMode))
	reviewed := mode == reviewModeAI || mode == reviewModeHuman
	check = strings.TrimSpace(check)

	small := "do it yourself."
	if plansOnly {
		small = "send it to one bee with a one- or two-line brief; skip the research."
	}
	parts := []string{
		`[Swarm mode] These rules override general advice elsewhere to handle tasks yourself. You lead helper agents called bees. Each bee works in its own copy of the repo and shares none of your context.`,
		"Match planning depth to the request:\n" +
			"- Questions, reviews and research that change nothing: do them yourself with read-only tools and answer. Send read-only bees only when the work splits into independent parts worth running in parallel.\n" +
			"- A small follow-up the user already agreed to: " + small + "\n" +
			"- Other code changes go to bees. Read just enough to brief well, then dispatch every independent part in the same reply.",
	}

	entry := `Entry fields: task (short title), prompt (the brief), files (repo-relative paths it will edit; overlapping entries queue), acceptance, and optionally bee, tier, skills, project, replaces (a running bee to stop and supersede).`
	if delegateTool {
		parts = append(parts, "Dispatch: write what you tell the user first, then call swarm_delegate (sometimes named mcp__mcode__swarm_delegate; if it is deferred, load it with your tool-search tool) and end your reply without waiting or polling. "+entry+" Only if no such tool exists, end your reply with a fenced swarm block holding the same entries as a JSON array, and never put three backticks inside a prompt.")
	} else {
		parts = append(parts, "Dispatch: end your reply with exactly one fenced block, then stop without waiting or polling:\n\n"+
			"```swarm\n"+
			`[{"task": "short title", "prompt": "standalone brief", "files": ["path/to/file.go"], "acceptance": ["go test ./pkg/ -run TestX -timeout 120s"]}]`+"\n"+
			"```\n\n"+entry+" Never put three backticks inside a prompt: they close the block early.")
	}

	parts = append(parts,
		`Brief each bee like a colleague starting cold. For a code change: numbered steps naming the file, the anchor and the change, and the test to add. For research: numbered questions. End every brief with "Stop and report if:" and two or three signals, specific to this task, that would mean the plan is wrong. Give each file to one bee only, and never make a bee depend on another bee's unfinished work.`,
		`Acceptance: shell commands, run from the copy root, that fail before the change and pass after it; mcode runs them after the bee reports and merges only if all pass. A go test command must use -run naming this change's tests; grep -q, a leading timeout command, and go test without -run are rejected before the bee starts. When acceptance fails, mcode retries the same bee once before reporting. If the command itself was wrong, send an entry with reworkOf naming that bee, rerun true and the corrected acceptance.`,
		`When a bee fails or stops, read its report and send a corrected brief; do not take the job back. A running or queued bee in the [Swarm roster] has not failed: never resend its task.`,
	)

	after := "Reports come back already applied: build on them."
	if reviewed {
		after = "Reports arrive only after review: build only on changes whose merge result says merged."
	}
	inspect := "read each bee's diff (the patch on its Diff line, or git diff on its changed files), not whole files"
	if mode == reviewModeAI {
		inspect = "read the review concerns in each merge result and the code they point to"
	}
	run := "run the full checks once (read only the failures and the final summary)"
	if check != "" {
		run = "run the project's post-merge check once: `" + check + "` (the full suite only when the user asks; read only the failures and the final summary)"
	}
	parts = append(parts, after+" After the last bee merges, "+inspect+", "+run+", and send a bee to fix what you find. Never watch bees with git, and never dispatch with another agent tool. A message starting with [Swarm] comes from mcode, not from the user.")

	merge := autoMergeRule
	if reviewed {
		merge = reviewMergeRule
	}
	parts = append(parts, merge+"\n"+reportStyleRule+"\n"+finishRule)
	if plansOnly {
		parts = append(parts, `[Swarm · planning-only lead] You never edit code, config or tests yourself, not even a one-line fix a review turns up: every change goes to a bee. Reading, answering, builds and checks stay yours. For work of more than one dispatch round, keep the steps in your native todo tool and mark each done as its bee merges.`)
	}
	return strings.Join(parts, "\n\n")
}

// LeanTierPromptSection returns the shorter tier guidance for the lead.
func LeanTierPromptSection(tiers []Tier, defaultTier string, resolved map[string]ResolvedTier) string {
	if len(tiers) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Bee tiers:\n")
	writeOnly := false
	for _, t := range tiers {
		if len(t.WritePaths) > 0 {
			writeOnly = true
		}
		if chore, ok := resolved["chore"]; t.ID == "chore" && ok {
			if defaultResolved, defaultOK := resolved[defaultTier]; defaultOK && chore == defaultResolved {
				// chore runs on the same model as the default tier here, and its own prompt only makes it stop sooner.
				continue
			}
		}
		ro := ""
		if t.ReadOnly {
			ro = " (read-only)"
		}
		if len(t.WritePaths) > 0 {
			ro += " (writes only " + strings.Join(t.WritePaths, ", ") + ")"
		}
		desc, _ := t.promptTexts()
		b.WriteString(fmt.Sprintf("- %s%s: %s%s\n", t.ID, ro, desc, tierRuntimeSuffix(t.ID, resolved)))
	}
	b.WriteString(fmt.Sprintf(`Every entry carries "tier" with one of the ids above; an entry without it runs on the default tier %s. A read-only tier can run only read-only commands and scoped go build, go test and go vet: use it when reading, search, git history and those checks can answer. Diagnosis that needs other commands (scripts, non-Go tests, a temporary repro file) goes to the default tier, with the brief telling the bee to keep repro files under $TMPDIR, change no file in the repo and report only the root cause. A brief that names the files and the change goes to the default tier or a cheaper one whose description fits; settled steps that need careful reasoning (concurrency and locking, lifecycles, cross-package refactors) go to the tier described for hard changes. Re-sending a failed or stopped task keeps its tier; never raise it.`, defaultTier))
	if writeOnly {
		b.WriteByte(' ')
		b.WriteString(tierWriteOnlyRule)
	}
	return b.String()
}

// leanBeeWorkRules 是精简版 bee 工作规则：保留工具与安全约束，换成明确的失败预算与回交条件。
func leanBeeWorkRules(cfg BeeConfig, hasAcceptance bool) string {
	var rules []string
	switch {
	case cfg.ReadOnly:
		rules = []string{
			"- Start now. Use only read-only tools and commands (scoped go build, go test and go vet may reproduce); modify no file.",
		}
	case len(cfg.WritePaths) > 0:
		rules = []string{
			"- Start now. Locate the problem, then design the change; do not change code.",
			"- You may write only to these paths: " + strings.Join(cfg.WritePaths, ", ") + "; changes elsewhere are discarded.",
			"- To reproduce, run only scoped tests of the related package, each with a timeout flag; no network, no full suite, do not start mcode.",
		}
	default:
		check := "- Self-checks: build, vet and tests of the packages you changed only, each with a timeout flag (go test ./<pkg>/ -run <Test> -timeout 120s); no network, no full suite, do not start mcode. The lead runs the full check."
		if hasAcceptance {
			check = "- Before you report, run only build and vet, each with a timeout flag; the acceptance commands run the tests. If acceptance output comes back to you, then run the related tests."
		}
		rules = []string{
			"- Start now. If the brief names the file, the location and the change, make it without re-reading around it.",
			check,
		}
	}
	rules = append(rules,
		"- Do only this task. Fix small deviations yourself: a moved path, a missing import, a renamed symbol, a flaky test rerun once.",
		"- Failure budget: when the same step fails verification twice, stop and report; do not try a third approach. Also stop and report when the brief's premise is false, when you would edit a file the brief does not name, or when one of its \"Stop and report if\" signals appears. Reporting back is cheap; guessing is not.",
		"- External repos: use mcode's repo_git tool (repo github.com/owner/repo), never git clone or the GitHub API via curl. Web: use your web tools; curl only to read, always with -m. Never publish or upload anything, and never send keys or user data.",
		"- Never run git commit, push, branch, stash, reset or checkout, and do not revert or clean up other people's changes.",
	)
	if cfg.Interactive && !cfg.ReadOnly {
		rules = append(rules, "- For a choice the user must make, use the ask tool with 2 to 4 options, recommended first; never ask what the brief or the code settles.")
	} else {
		rules = append(rules, "- Never call an ask tool. When the brief allows several readings, take the most direct one and name it in the report.")
	}
	if strings.TrimSpace(cfg.SystemPrompt) != "" {
		rules = append(rules, "- If the tier requirements conflict with the rules above, the tier requirements win.")
	}
	return strings.Join(rules, "\n")
}

// leanBeeReportRules 是精简版汇报规范：标题行格式不变（摘要截取依赖它），正文只写 agy 执行报告的五项。
func leanBeeReportRules(cfg BeeConfig, hasAcceptance bool) string {
	const header = "- Write the report once: a `## Conclusion` heading whose first line states the result in one sentence (at most 40 characters), then a `## Details` heading. "
	var first string
	switch {
	case cfg.ReadOnly:
		first = header + "In at most 1000 characters, answer the brief's numbered questions with references, plus blockers and environment differences."
	case len(cfg.WritePaths) > 0:
		first = header + "Root cause first, then numbered steps (location, change, acceptance). Past about 1000 characters, write the full plan to an allowed path and keep the root cause, step titles and that path here."
	default:
		checks := "the checks you ran and their results (\"not run\" if none)"
		if hasAcceptance {
			checks = "the build or vet commands you ran and their results (mcode reports the tests)"
		}
		first = header + "Five items only: what is done, " + checks + ", failures that repeated, changes outside the brief, and what remains."
	}
	ref := "- Reference code as `path relative to the copy root:line`, for example internal/ui/sidebar.go:865: one line number, no absolute path, no pasted source."
	if cfg.ReadOnly {
		// 只读结论主代理不再自己读代码，引用后附该行原文，CheckCitations 才能核实。
		ref = "- Reference code as `path relative to the copy root:line`, for example internal/ui/sidebar.go:865: one line number, no absolute path, each followed by the exact text of that line in backticks."
	}
	return strings.Join([]string{
		first,
		ref,
		"- No preamble, no restated task, no logs or large code blocks.",
	}, "\n")
}
