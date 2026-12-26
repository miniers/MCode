// Package toolview 是工具调用消息的共用识别规则：工具归类、失败与拦截、待办清单、规划交接。
// 桌面端直接调用，网页端用宿主按同一套规则写好的结果。
package toolview

import "strings"

// Category 是工具类别。
type Category string

const (
	Other   Category = "other"
	Command Category = "command"
	Edit    Category = "edit"
	Read    Category = "read"
	Search  Category = "search"
)

// commandNames 为算作命令行执行的工具名（已转小写并去掉 _ 与 -）。
var commandNames = map[string]bool{
	"bash":         true,
	"shell":        true,
	"exec_command": true,
	"execcommand":  true,
	"command":      true,
	"runcommand":   true,
	"run_command":  true,
	"terminal":     true,
	"localshell":   true,
	"local_shell":  true,
	"exec":         true,
	"execute":      true,
}

// readNames 与 searchNames 为读取与搜索类工具名（已转小写并去掉 _ 与 -）。
var readNames = map[string]bool{
	"read":              true,
	"readfile":          true,
	"fileread":          true,
	"readfiles":         true,
	"readtextfile":      true,
	"readmultiplefiles": true,
	"readfilecontent":   true,
	"getfilecontents":   true,
	"getfilecontent":    true,
	"view":              true,
	"viewfile":          true,
	"openfile":          true,
	"cat":               true,
}

var searchNames = map[string]bool{
	"grep":           true,
	"rg":             true,
	"ripgrep":        true,
	"grepsearch":     true,
	"search":         true,
	"searchfiles":    true,
	"filesearch":     true,
	"find":           true,
	"findfiles":      true,
	"glob":           true,
	"codebasesearch": true,
}

// editNames 为算作文件修改的工具名（已转小写并去掉 _ 与 -）。
var editNames = map[string]bool{
	"edit":                    true,
	"multiedit":               true,
	"write":                   true,
	"writefile":               true,
	"editfile":                true,
	"createfile":              true,
	"writetofile":             true,
	"applypatch":              true,
	"patch":                   true,
	"strreplace":              true,
	"strreplaceeditor":        true,
	"strreplacebasededittool": true,
	"filechange":              true,
	"notebookedit":            true,
	"editnotebook":            true,
	"replacefilecontent":      true,
	"multireplacefilecontent": true,
}

var nameKeyStripper = strings.NewReplacer("_", "", "-", "", " ", "")

// Name 返回工具名。优先用结构化的 name，为空时从正文「工具名 输入JSON\n输出」里提取。
func Name(name, text string) string {
	if name != "" {
		return name
	}
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if idx := strings.IndexAny(line, " \t{"); idx != -1 {
		line = line[:idx]
	}
	return line
}

// NameKey 规整工具名：小写、去掉 MCP 前缀与命名空间、去掉分隔符，用于归类。
func NameKey(name string) string {
	key := strings.ToLower(strings.TrimSpace(name))
	if idx := strings.LastIndex(key, "__"); idx != -1 {
		key = key[idx+2:]
	}
	if idx := strings.LastIndexAny(key, "./:"); idx != -1 {
		key = key[idx+1:]
	}
	key = nameKeyStripper.Replace(key)
	switch key {
	case "readfile":
		return "read"
	case "writefile":
		return "write"
	case "editfile":
		return "edit"
	default:
		return key
	}
}

// Classify 按工具名归类。
func Classify(name string) Category {
	key := NameKey(name)
	switch {
	case readNames[key]:
		return Read
	case searchNames[key]:
		return Search
	case editNames[key]:
		return Edit
	case commandNames[key]:
		return Command
	default:
		return Other
	}
}

// Blocked 判断工具结果是否由 PreToolUse hook 拦截或改道而来，这是主动拦截而不是工具故障。
// 新数据以 status 为 blocked 为准；老数据仍是 failed，正文里单独一行 hook 错误，
// 因此逐行嗅探兜底，避免正文里零散的提及造成误判。
func Blocked(status, text string) bool {
	if strings.EqualFold(strings.TrimSpace(status), "blocked") {
		return true
	}
	// 先做廉价子串预判，避免流式更新时反复逐行扫描整段正文。
	if !strings.Contains(text, "PreToolUse:") {
		return false
	}
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "PreToolUse:") && strings.Contains(line, " hook error:") {
			return true
		}
	}
	return false
}

// Failed 判断工具执行是否失败：status 非空时以它是否为 failed 为准，避免工具返回的历史正文里
// 旧 [failed] 标记误报；空状态的老消息按正文 [failed] 兜底。被 hook 拦截不算失败。
func Failed(status, text string) bool {
	if Blocked(status, text) {
		return false
	}
	if status != "" {
		return status == "failed"
	}
	return strings.Contains(text, "[failed]")
}
