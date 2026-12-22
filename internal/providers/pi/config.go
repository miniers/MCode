package pi

// 本文件读取 Pi 的登录位置、登录状态与 settings.json。
// Pi 按 provider 把登录写在 <config>/auth.json
// （<config> 默认是 <home>/.pi/agent，PI_CODING_AGENT_DIR 可覆盖）。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// ConfigDir 返回 Pi 的配置目录：PI_CODING_AGENT_DIR 优先，否则 <home>/.pi/agent。
// env 为 nil 时读进程环境；home 与 env["HOME"] 都为空时用 os.UserHomeDir。
func ConfigDir(env map[string]string, home string) string {
	if directory := strings.TrimSpace(piEnvValue(env, "PI_CODING_AGENT_DIR")); directory != "" {
		return directory
	}
	base := strings.TrimSpace(home)
	if base == "" {
		base = strings.TrimSpace(piEnvValue(env, "HOME"))
	}
	if base == "" {
		if resolved, err := os.UserHomeDir(); err == nil {
			base = resolved
		}
	}
	return filepath.Join(base, ".pi", "agent")
}

// Settings 读 <config>/settings.json 并返回顶层对象；文件缺失或无法解析成对象时返回 nil。
// 每次目录加载只读一次，供每个模型的默认思考等级共用。
func Settings(env map[string]string, home string) map[string]json.RawMessage {
	file := filepath.Join(ConfigDir(env, home), "settings.json")
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	return piRawObject(data)
}

// piEnvValue 读环境变量：env 为 nil 时读进程环境，非 nil 时只查这张表。
func piEnvValue(env map[string]string, key string) string {
	if env == nil {
		return os.Getenv(key)
	}
	return env[key]
}

// piHome 返回 Pi 子进程的工作目录：home 参数优先，其次 env["HOME"]，最后 os.UserHomeDir。
func piHome(env map[string]string, home string) string {
	if base := strings.TrimSpace(home); base != "" {
		return base
	}
	if base := strings.TrimSpace(piEnvValue(env, "HOME")); base != "" {
		return base
	}
	resolved, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return resolved
}
