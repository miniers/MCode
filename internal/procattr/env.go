package procattr

import (
	"regexp"
	"strings"
)

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ParseEnv 把每行一个 KEY=VALUE 的文本解析成可追加到 exec.Cmd.Env 的列表，忽略空行，值按字面保留。
// 任一行缺少等号或变量名不合法时返回 false；变量名会拼进 shell 命令，不得放宽校验。
func ParseEnv(text string) ([]string, bool) {
	var env []string
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		name = strings.TrimSpace(name)
		if !ok || !envName.MatchString(name) {
			return nil, false
		}
		env = append(env, name+"="+strings.TrimSpace(value))
	}
	return env, true
}
