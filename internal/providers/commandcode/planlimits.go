package commandcode

// 本文件是请求 `/alpha/billing` 路由的依赖配置与读取辅助，供 FilterByPlan 使用。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mcode/internal/locale"
)

// commandCodeDefaultBaseURL 是 CLI 的 API 基地址。
const commandCodeDefaultBaseURL = "https://api.commandcode.ai"

// commandCodePlanLimitsPath 是 CLI 自己 /usage 读的额度路由。
const commandCodePlanLimitsPath = "/alpha/billing/credits"

// commandCodeLimitsTimeout 是一次请求的超时（15 秒）。
const commandCodeLimitsTimeout = 15 * time.Second

// PlanLimitsOptions 是一次账号读取的依赖与来源配置，测试时全部可替换。
type PlanLimitsOptions struct {
	// APIKey 是调用方直接给出的密钥，优先于环境变量与本地登录文件。
	APIKey string
	// BaseURL 覆盖默认端点地址（https://api.commandcode.ai）。
	BaseURL string
	// HTTPClient 为空时使用带 15 秒超时的默认 client。
	HTTPClient *http.Client
	// Env 是环境变量来源；为 nil 时读进程环境，非 nil 时只查这张表（测试用）。
	Env map[string]string
	// HomeDir 覆盖用户主目录；为空时用 env["HOME"] 或 os.UserHomeDir()。
	HomeDir string
}

func (o PlanLimitsOptions) client() *http.Client {
	if o.HTTPClient != nil {
		return o.HTTPClient
	}
	return &http.Client{Timeout: commandCodeLimitsTimeout}
}

func (o PlanLimitsOptions) baseURL() string {
	if base := strings.TrimSpace(o.BaseURL); base != "" {
		return strings.TrimRight(base, "/")
	}
	return commandCodeDefaultBaseURL
}

// envValue 读取环境变量：Options.Env 非 nil 时只查它，否则查进程环境。
func (o PlanLimitsOptions) envValue(key string) string {
	if o.Env != nil {
		return o.Env[key]
	}
	return os.Getenv(key)
}

// home 解析用户主目录：HomeDir、env["HOME"]、os.UserHomeDir() 依次兜底。
func (o PlanLimitsOptions) home() string {
	if home := strings.TrimSpace(o.HomeDir); home != "" {
		return home
	}
	if home := strings.TrimSpace(o.envValue("HOME")); home != "" {
		return home
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

// apiKey 按 CLI 的顺序解析密钥：
// APIKey 参数、COMMAND_CODE_API_KEY 环境变量、最后是 `~/.commandcode/auth.json`
// （`cmd login` 写入的 apiKey）。与 internal/providers/credits 的
// commandCodeAPIKey / commandCodeStoredKey 同一顺序，这里是本包可注入的版本。
func (o PlanLimitsOptions) apiKey() string {
	if key := strings.TrimSpace(o.APIKey); key != "" {
		return key
	}
	if key := strings.TrimSpace(o.envValue("COMMAND_CODE_API_KEY")); key != "" {
		return key
	}
	return o.storedKey()
}

// storedKey 读 `~/.commandcode/auth.json` 里的 apiKey；读不到时返回空串。
func (o PlanLimitsOptions) storedKey() string {
	home := o.home()
	if home == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(home, ".commandcode", "auth.json"))
	if err != nil {
		return ""
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		return ""
	}
	return strings.TrimSpace(jsonText(root["apiKey"]))
}

// getCommandCodeJSON 以 Bearer 密钥请求一条 /alpha 路由；非 200 时返回带状态码的错误。
func getCommandCodeJSON(ctx context.Context, opts PlanLimitsOptions, path, key string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, opts.baseURL()+path, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", locale.T("provCommandCodeUsageBuildReqFailed"), err)
	}
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("Accept", "application/json")
	response, err := opts.client().Do(request)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", locale.T("provCommandCodeUsageReqFailed", "path", path), err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return nil, errors.New(locale.T("provCommandCodeUsageHTTPStatus", "path", path, "status", response.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", locale.T("provCommandCodeUsageReadFailed"), err)
	}
	return body, nil
}

// jsonText 读取字符串值；缺失、null 或类型不符时返回空串。
func jsonText(raw json.RawMessage) string {
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return ""
	}
	return text
}
