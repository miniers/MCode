package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"mcode/internal/harness"
	"mcode/internal/procattr"
	"mcode/internal/procutil"
	"mcode/internal/providers/loginenv"
)

// ProbedModel 是 Agent 在 session/new 应答里广告的一个模型（ACP models.availableModels）。
type ProbedModel struct {
	ID          string
	Name        string
	Description string
	Current     bool // 会话开局时 Agent 自己选中的模型
	// Efforts 是模型可选的推理强度，按 Agent 广告的顺序排列；nil 表示 Agent 未广告。
	Efforts []string
	// DefaultEffort 是会话当前使用的强度；空表示未知。
	DefaultEffort string
}

// ProbeModels 使用当前供应商配置的可执行文件读取目录。
func (h *Harness) ProbeModels(ctx context.Context) ([]ProbedModel, error) {
	bin, err := loginenv.LookPath(h.opts.Binary)
	if err != nil {
		return nil, err
	}
	env := h.opts.Env
	if extra := ExtraEnv(h.opts.Agent); len(extra) > 0 {
		env = append(append([]string{}, extra...), env...)
	}
	return probeModels(ctx, h.opts.Agent, bin, agentLaunchArgs(h.opts.Agent, h.opts, harness.ModeSupervised), env, h.opts.DisableLaunchSpacing)
}

// ProbeModels 启动一次 ACP 会话只为读取模型目录：
// initialize、在临时目录 session/new，读出应答里的 models 后结束进程。
// 后台读取目录不触发登录（不调用 authenticate）。
func ProbeModels(ctx context.Context, agent Agent, binary string) ([]ProbedModel, error) {
	return probeModels(ctx, agent, binary, nil, nil, false)
}

// probeModels 用给定的启动参数与额外环境变量探测目录，未给定则回退到内置默认值。
func probeModels(ctx context.Context, agent Agent, binary string, args, extraEnv []string, disableLaunchSpacing bool) ([]ProbedModel, error) {
	if binary == "" {
		binary = DefaultBinary(agent)
	}
	// nil 才回退默认参数：显式空数组表示该 Agent 不接受参数，与 agentLaunchArgs 一致。
	if args == nil {
		args = LaunchArgs(agent, harness.ModeSupervised)
	}
	if len(extraEnv) == 0 {
		extraEnv = ExtraEnv(agent)
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	dir := filepath.Join(os.TempDir(), "mcode-acp-catalog")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	cmd := procattr.HideWindow(exec.Command(binary, args...))
	setProcessGroup(cmd)
	cmd.Dir = dir
	cmd.Env = buildEnv(loginenv.Environ(), dir, extraEnv, nil)
	stderrBuf := procutil.NewTailBuffer(4096)
	cmd.Stderr = stderrBuf
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	started := false
	defer func() {
		if !started {
			_ = stdin.Close()
			_ = stdout.Close()
		}
	}()
	if !disableLaunchSpacing {
		if err := waitLaunchSlot(ctx); err != nil {
			return nil, err
		}
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	started = true
	conn := NewConn(stdout, stdin)
	defer func() {
		_ = conn.Close()
		_ = killProcessGroup(cmd, syscall.SIGTERM)
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			_ = killProcessGroup(cmd, syscall.SIGKILL)
		}
	}()
	// 探测期间 Agent 不该发请求；万一发了一律拒绝，避免它卡在等待应答上。
	conn.SetRequestHandler(func(method string, _ json.RawMessage) (any, error) {
		return nil, fmt.Errorf("acp probe: %s not supported", method)
	})

	initParams := map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false},
		"clientInfo":         map[string]any{"name": "mcode", "title": "mcode", "version": "1.0.0"},
	}
	if err := conn.Call(ctx, "initialize", initParams, nil); err != nil {
		return nil, probeError("initialize", err, stderrBuf)
	}

	var res struct {
		SessionID     string            `json:"sessionId"`
		Models        *acpSessionModels `json:"models"`
		ConfigOptions []map[string]any  `json:"configOptions"`
	}
	if err := conn.Call(ctx, "session/new", map[string]any{"cwd": dir, "mcpServers": []any{}}, &res); err != nil {
		return nil, probeError("session/new", err, stderrBuf)
	}
	out := modelCatalogFromSession(res.Models, res.ConfigOptions)
	if len(out) == 0 || (res.Models != nil && len(res.Models.AvailableModels) > 0) {
		return out, nil
	}
	modelConfigID, initialModel := selectACPModelOption(res.ConfigOptions)
	effortConfigID, initialEffort, initialEfforts := selectACPEffortOption(res.ConfigOptions)
	if effortConfigID != "" && len(initialEfforts) > 0 {
		ordered := orderedEfforts(initialEfforts)
		for i := range out {
			if out[i].Current {
				out[i].Efforts = ordered
				out[i].DefaultEffort = initialEffort
			}
		}
	}
	if effortConfigID == "" || res.SessionID == "" || modelConfigID == "" {
		return out, nil
	}
	switched := false
	defer func() {
		if !switched {
			return
		}
		// Vibe 会把模型与推理强度写进全局配置，探测结束前必须切回初始值。
		restoreCtx, restoreCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer restoreCancel()
		if initialModel != "" {
			_ = conn.Call(restoreCtx, "session/set_config_option", map[string]any{
				"sessionId": res.SessionID,
				"configId":  modelConfigID,
				"value":     initialModel,
			}, nil)
		}
		if initialEffort != "" {
			_ = conn.Call(restoreCtx, "session/set_config_option", map[string]any{
				"sessionId": res.SessionID,
				"configId":  effortConfigID,
				"value":     initialEffort,
			}, nil)
		}
	}()
	for i := range out {
		if out[i].Current {
			continue
		}
		switched = true
		var setRes struct {
			ConfigOptions []map[string]any `json:"configOptions"`
		}
		if err := conn.Call(ctx, "session/set_config_option", map[string]any{
			"sessionId": res.SessionID,
			"configId":  modelConfigID,
			"value":     out[i].ID,
		}, &setRes); err != nil {
			continue
		}
		if _, curEffort, efforts := selectACPEffortOption(setRes.ConfigOptions); len(efforts) > 0 {
			out[i].Efforts = orderedEfforts(efforts)
			out[i].DefaultEffort = curEffort
		}
	}
	return out, nil
}

// acpSessionModels 是 session/new 应答里的 models 字段（ACP 标准模型目录）。
type acpSessionModels struct {
	CurrentModelID  string            `json:"currentModelId"`
	AvailableModels []acpSessionModel `json:"availableModels"`
}

type acpSessionModel struct {
	ModelID     string `json:"modelId"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// modelCatalogFromSession 从 session/new 应答里读出模型目录。
// models.availableModels 优先；有些 Agent 不广告 models，
// 而是用 configOptions 里 category/id 为 model 的 select 项列出模型。
// 两条路径都没有时返回 nil。
func modelCatalogFromSession(models *acpSessionModels, configOptions []map[string]any) []ProbedModel {
	if models != nil && len(models.AvailableModels) > 0 {
		out := make([]ProbedModel, 0, len(models.AvailableModels))
		for _, m := range models.AvailableModels {
			if strings.TrimSpace(m.ModelID) == "" {
				continue
			}
			out = append(out, ProbedModel{
				ID:          m.ModelID,
				Name:        m.Name,
				Description: m.Description,
				Current:     m.ModelID == models.CurrentModelID,
			})
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	return configOptionModels(configOptions)
}

func selectACPModelOption(options []map[string]any) (id, current string) {
	for _, option := range options {
		optID, _ := option["id"].(string)
		category, _ := option["category"].(string)
		if optID != "model" && category != "model" {
			continue
		}
		cur, _ := option["currentValue"].(string)
		return optID, cur
	}
	return "", ""
}

// configOptionModels 从 session/new 的 configOptions 中提取模型列表（支持平铺与一层分组）。
func configOptionModels(options []map[string]any) []ProbedModel {
	for _, option := range options {
		id, _ := option["id"].(string)
		category, _ := option["category"].(string)
		if id != "model" && category != "model" {
			continue
		}
		current, _ := option["currentValue"].(string)
		var out []ProbedModel
		for _, item := range flattenACPOptionItems(option) {
			val, _ := item["value"].(string)
			if strings.TrimSpace(val) == "" {
				continue
			}
			name, _ := item["name"].(string)
			desc, _ := item["description"].(string)
			out = append(out, ProbedModel{
				ID:          val,
				Name:        name,
				Description: desc,
				Current:     val == current,
			})
		}
		return out
	}
	return nil
}

func asOptionMaps(v any) []map[string]any {
	switch items := v.(type) {
	case []any:
		out := make([]map[string]any, 0, len(items))
		for _, item := range items {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	case []map[string]any:
		return items
	}
	return nil
}

func probeError(step string, err error, stderr *procutil.TailBuffer) error {
	if tail := strings.TrimSpace(stderr.String()); tail != "" {
		return fmt.Errorf("acp probe %s: %w (stderr: %s)", step, err, tail)
	}
	return fmt.Errorf("acp probe %s: %w", step, err)
}
