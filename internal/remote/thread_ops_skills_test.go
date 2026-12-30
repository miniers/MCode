package remote

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"mcode/internal/agentconf"
	"mcode/internal/remote/wire"
	"mcode/internal/testenv"
)

// commandsForSkills 用给定的技能列表与 provider 打桩 scanSkills，调用一次 threads.commands 并返回结果。
// 复用 thread_ops_test.go 里的 fakeThreadOps 与 RPC 执行辅助，命令名集合由调用方断言。
func commandsForSkills(t *testing.T, provider string, mockSkills []agentconf.Skill) wire.ThreadsCommandsResult {
	t.Helper()
	testenv.TempHome(t)

	fake, hub := newTestFakeThreadOps()
	defer hub.Close()
	defer fake.Close()

	auth := &fakeAuth{}
	d := NewDispatcher(auth, fake)
	conn := &threadOpsRecordConn{fakeConn: fakeConn{info: ClientInfo{Authenticated: true}}}
	d.addAuthedConn(conn)

	origScanSkills := scanSkills
	defer func() { scanSkills = origScanSkills }()
	scanSkills = func(opts agentconf.Options) ([]agentconf.Skill, error) {
		return mockSkills, nil
	}

	fake.resolvedProvider = provider
	req := fmt.Sprintf(`{"jsonrpc":"2.0","method":"threads.commands","params":{"threadID":"%s"},"id":900}`, newUUID())
	resp := execThreadOpsRPC(t, d, conn, req)
	if resp.Error != nil {
		t.Fatalf("threads.commands failed: %v", resp.Error.Message)
	}

	data, err := json.Marshal(resp.Result)
	if err != nil {
		t.Fatalf("marshal commands result: %v", err)
	}
	var res wire.ThreadsCommandsResult
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatalf("unmarshal commands result: %v", err)
	}
	return res
}

// commandNames 收集结果里的命令名，便于断言包含与顺序相关的场景。
func commandNames(res wire.ThreadsCommandsResult) []string {
	names := make([]string, 0, len(res.Commands))
	for _, c := range res.Commands {
		names = append(names, c.Name)
	}
	return names
}

// commandByName 按命令名查找命令，未命中返回 nil。
func commandByName(res wire.ThreadsCommandsResult, name string) *wire.RemoteCommand {
	for i := range res.Commands {
		if res.Commands[i].Name == name {
			return &res.Commands[i]
		}
	}
	return nil
}

// TestThreadCommandsSkills_DisabledSkipped 覆盖：停用的技能不出现在斜杠命令里。
func TestThreadCommandsSkills_DisabledSkipped(t *testing.T) {
	res := commandsForSkills(t, "claude", []agentconf.Skill{
		{Agent: "claude", Scope: "global", Name: "enabled-skill", Description: "可用技能", Enabled: true},
		{Agent: "claude", Scope: "global", Name: "disabled-skill", Description: "已停用技能", Disabled: true},
	})

	if commandByName(res, "enabled-skill") == nil {
		t.Fatalf("启用的技能应出现在命令列表，实际 %v", commandNames(res))
	}
	if cmd := commandByName(res, "disabled-skill"); cmd != nil {
		t.Fatalf("停用的技能不应出现在命令列表，实际 %+v", cmd)
	}
}

// TestThreadCommandsSkills_PluginSkillPrefixed 覆盖：claude 侧的插件技能以「插件名:技能名」出现。
func TestThreadCommandsSkills_PluginSkillPrefixed(t *testing.T) {
	res := commandsForSkills(t, "claude", []agentconf.Skill{
		{
			Agent:       "claude",
			Scope:       "external",
			Plugin:      "superpowers",
			Name:        "brainstorming",
			Description: "插件里的技能",
			Enabled:     true,
		},
	})

	cmd := commandByName(res, "superpowers:brainstorming")
	if cmd == nil {
		t.Fatalf("插件技能应以「插件名:技能名」出现，实际 %v", commandNames(res))
	}
	if cmd.Kind != "skill" || cmd.IsBuiltIn {
		t.Fatalf("插件技能应按普通技能命令下发，实际 %+v", cmd)
	}
	if cmd.Detail != "插件里的技能" {
		t.Fatalf("插件技能说明应透传，实际 %q", cmd.Detail)
	}
	if commandByName(res, "brainstorming") != nil {
		t.Fatalf("插件技能不应再以裸技能名出现，实际 %v", commandNames(res))
	}
}

// TestThreadCommandsSkills_PluginSkillOnlyForClaude 覆盖：非 claude 的 provider 不出现插件技能。
func TestThreadCommandsSkills_PluginSkillOnlyForClaude(t *testing.T) {
	pluginSkill := agentconf.Skill{
		Agent:       "claude",
		Scope:       "external",
		Plugin:      "superpowers",
		Name:        "brainstorming",
		Description: "插件里的技能",
		Enabled:     true,
	}

	res := commandsForSkills(t, "codex", []agentconf.Skill{pluginSkill})
	if cmd := commandByName(res, "superpowers:brainstorming"); cmd != nil {
		t.Fatalf("codex 下不应出现 claude 插件技能，实际 %+v", cmd)
	}
	if cmd := commandByName(res, "brainstorming"); cmd != nil {
		t.Fatalf("codex 下不应出现插件技能的裸名，实际 %+v", cmd)
	}
	if strings.Contains(strings.Join(commandNames(res), ","), "superpowers") {
		t.Fatalf("codex 下不应出现任何插件命令，实际 %v", commandNames(res))
	}
}

// TestThreadCommandsSkills_ScanOptionsCarryDataDir 覆盖：扫描技能时带上后端的数据目录与用户 Home，
// 才能与设置页读到同一份停用配置。
func TestThreadCommandsSkills_ScanOptionsCarryDataDir(t *testing.T) {
	homeDir := t.TempDir()
	dataDir := t.TempDir()

	fake, hub := newTestFakeThreadOps()
	defer hub.Close()
	defer fake.Close()
	fake.SetDataDir(dataDir)

	auth := &fakeAuth{}
	d := NewDispatcher(auth, fake)
	conn := &threadOpsRecordConn{fakeConn: fakeConn{info: ClientInfo{Authenticated: true}}}
	d.addAuthedConn(conn)

	origScanSkills := scanSkills
	defer func() { scanSkills = origScanSkills }()
	var capturedOpts agentconf.Options
	scanSkills = func(opts agentconf.Options) ([]agentconf.Skill, error) {
		capturedOpts = opts
		return nil, nil
	}

	testenv.SetHome(t, homeDir)
	req := fmt.Sprintf(`{"jsonrpc":"2.0","method":"threads.commands","params":{"threadID":"%s"},"id":901}`, newUUID())
	if resp := execThreadOpsRPC(t, d, conn, req); resp.Error != nil {
		t.Fatalf("threads.commands failed: %v", resp.Error.Message)
	}

	if capturedOpts.DataDir != dataDir {
		t.Fatalf("扫描技能应带上后端数据目录 %q，实际 %q", dataDir, capturedOpts.DataDir)
	}
	if capturedOpts.Home == "" {
		t.Fatalf("扫描技能应带上用户 Home")
	}
	if capturedOpts.ProjectDir == "" {
		t.Fatalf("扫描技能应带上项目目录")
	}
}

// TestThreadCommandsSkills_ProviderAgentAliases 覆盖：provider ID 与 agentconf 来源名不一致时
// （如 agy -> antigravity/gemini、droid -> factory、mu -> pi），仍能匹配到对应技能。
func TestThreadCommandsSkills_ProviderAgentAliases(t *testing.T) {
	mockSkills := []agentconf.Skill{
		{Agent: "antigravity", Scope: "global", Name: "ag-skill", Description: "Antigravity 技能", Enabled: true},
		{Agent: "gemini", Scope: "global", Name: "gemini-skill", Description: "Gemini 技能", Enabled: true},
		{Agent: "factory", Scope: "global", Name: "factory-skill", Description: "Factory 技能", Enabled: true},
		{Agent: "pi", Scope: "global", Name: "pi-skill", Description: "Pi 技能", Enabled: true},
		{Agent: "claude", Scope: "global", Name: "claude-skill", Description: "Claude 技能", Enabled: true},
	}

	agyRes := commandsForSkills(t, "agy", mockSkills)
	if commandByName(agyRes, "ag-skill") == nil || commandByName(agyRes, "gemini-skill") == nil {
		t.Fatalf("agy 应包含 antigravity 与 gemini 技能，实际 %v", commandNames(agyRes))
	}
	if commandByName(agyRes, "claude-skill") != nil {
		t.Fatalf("agy 不应包含 claude 技能，实际 %v", commandNames(agyRes))
	}

	droidRes := commandsForSkills(t, "droid", mockSkills)
	if commandByName(droidRes, "factory-skill") == nil {
		t.Fatalf("droid 应包含 factory 技能，实际 %v", commandNames(droidRes))
	}

	muRes := commandsForSkills(t, "mu", mockSkills)
	if commandByName(muRes, "pi-skill") == nil {
		t.Fatalf("mu 应包含 pi 技能，实际 %v", commandNames(muRes))
	}
}

// TestSkillsList_ReturnsAllAgents 覆盖：skills.list 返回全部来源的技能，供 Web 端 $ 补全跨 provider 使用。
func TestSkillsList_ReturnsAllAgents(t *testing.T) {
	testenv.TempHome(t)

	fake, hub := newTestFakeThreadOps()
	defer hub.Close()
	defer fake.Close()

	auth := &fakeAuth{}
	d := NewDispatcher(auth, fake)
	conn := &threadOpsRecordConn{fakeConn: fakeConn{info: ClientInfo{Authenticated: true}}}
	d.addAuthedConn(conn)

	origScanSkills := scanSkills
	defer func() { scanSkills = origScanSkills }()
	scanSkills = func(opts agentconf.Options) ([]agentconf.Skill, error) {
		return []agentconf.Skill{
			{Agent: "claude", Scope: "global", Name: "s-claude", Description: "Claude 技能", Enabled: true},
			{Agent: "codex", Scope: "global", Name: "s-codex", Description: "Codex 技能", Enabled: true},
			{Agent: "antigravity", Scope: "global", Name: "s-agy", Description: "Antigravity 技能", Enabled: true},
			{Agent: "claude", Scope: "global", Name: "s-disabled", Description: "停用技能", Disabled: true},
		}, nil
	}

	resp := execThreadOpsRPC(t, d, conn, `{"jsonrpc":"2.0","method":"skills.list","params":{},"id":902}`)
	if resp.Error != nil {
		t.Fatalf("skills.list failed: %v", resp.Error.Message)
	}
	data, err := json.Marshal(resp.Result)
	if err != nil {
		t.Fatalf("marshal skills.list result: %v", err)
	}
	var res struct {
		Skills []struct {
			Name     string `json:"name"`
			Agent    string `json:"agent"`
			Disabled bool   `json:"disabled"`
		} `json:"skills"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatalf("unmarshal skills.list result: %v", err)
	}
	if len(res.Skills) != 4 {
		t.Fatalf("期望返回 4 条技能，实际 %d: %+v", len(res.Skills), res.Skills)
	}
}
