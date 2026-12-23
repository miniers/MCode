package mcodeui

import (
	"regexp"
	"slices"
	"strings"
)

// shellHeredocRe 匹配 heredoc 起始符：可选的 `-` 与可带引号的结束标记。
var shellHeredocRe = regexp.MustCompile(`^<<(-?)[ \t]*((?:'[^'\n]*'|"[^"\n]*"|\\.|[^\s;&|<>()'"\\])+)`)

// scanShell 依次回调 script 里有语法作用的字节，引号、转义、注释和 heredoc 正文不回调（注释只回调开头的 #）。
// depth 是所在括号与命令替换的层数。
// 每跳过一段 heredoc 正文回调一次 heredoc（可为 nil）：at 是 `<<` 的位置，script[start:end] 含前导换行与结束标记。
func scanShell(script string, visit func(i, depth int), heredoc func(at, start, end int)) {
	type doc struct {
		at    int
		delim string
		tabs  bool
	}
	var docs []doc
	var stack []byte // '"' 双引号，'(' 括号或命令替换，'a' 算术括号
	for i := 0; i < len(script); i++ {
		ch, top := script[i], byte(0)
		if n := len(stack); n > 0 {
			top = stack[n-1]
		}
		switch {
		case ch == '\\':
			i++
		case ch == '`':
			for i++; i < len(script) && script[i] != '`'; i++ {
				if script[i] == '\\' {
					i++
				}
			}
		case ch == '"' && top == '"':
			stack = stack[:len(stack)-1]
		case ch == '"':
			stack = append(stack, '"')
		case strings.HasPrefix(script[i:], "$("), ch == '(' && top != '"':
			kind := byte('(')
			if ch == '$' {
				i++
			} else if top == 'a' {
				kind = 'a'
			}
			if strings.HasPrefix(script[i:], "((") {
				stack = append(stack, 'a')
				kind = 'a'
				i++
			}
			stack = append(stack, kind)
		case top == '"':
		case ch == ')' && top != 0:
			stack = stack[:len(stack)-1]
		case ch == '\'':
			end := strings.IndexByte(script[i+1:], '\'')
			if end < 0 {
				return
			}
			i += end + 1
		case ch == '#' && top != 'a' && (i == 0 || strings.IndexByte(" \t\n;&|(", script[i-1]) >= 0):
			visit(i, len(stack))
			end := strings.IndexByte(script[i:], '\n')
			if end < 0 {
				return
			}
			i += end - 1
		case strings.HasPrefix(script[i:], "<<<"):
			i += 2
		case ch == '<' && top != 'a' && shellHeredocRe.MatchString(script[i:]):
			m := shellHeredocRe.FindStringSubmatch(script[i:])
			docs = append(docs, doc{at: i, delim: strings.NewReplacer("'", "", `"`, "", `\`, "").Replace(m[2]), tabs: m[1] != ""})
			i += len(m[0]) - 1
		case ch == '\n' && len(docs) > 0:
			end := i
			for _, d := range docs {
				start := end
				for end < len(script) {
					line, _, _ := strings.Cut(script[end+1:], "\n")
					end += 1 + len(line)
					if d.tabs {
						line = strings.TrimLeft(line, "\t")
					}
					if line == d.delim {
						break
					}
				}
				if heredoc != nil {
					heredoc(d.at, start, end)
				}
			}
			docs = nil
			i = end - 1
		default:
			visit(i, len(stack))
		}
	}
}

// shellNestDelta 返回一条命令对循环、条件与代码块嵌套层数的影响：打开为正，结束为负。
func shellNestDelta(command string) int {
	delta := 0
	words := strings.Fields(command)
	for _, word := range words {
		switch word {
		case "do", "then", "else", "elif", "!", "time", "function":
			continue
		case "if", "while", "until", "{":
			delta++
			continue
		case "for", "case", "select":
			return delta + 1
		case "fi", "done", "esac", "}":
			return delta - 1
		case "[[":
			if !slices.Contains(words, "]]") {
				delta++
			}
			return delta
		}
		// 函数名 `f()` 与 case 分支 `a)` 后面仍是命令开头。
		if !strings.HasSuffix(word, ")") {
			break
		}
	}
	if slices.Contains(words, "]]") && !slices.Contains(words, "[[") {
		delta--
	}
	return delta
}
