package modelname

import "testing"

// TestShort 验证胶囊短名：去「 · 」后的附加说明、去 ID 前缀与 (auto)/(latest) 后缀、
// 去上下文窗口后缀、去品牌前缀，数字开头的名字与其他括号（如 (Thinking)）保持不变。
func TestShort(t *testing.T) {
	cases := []struct {
		name, brand, want string
	}{
		{"Claude Opus 5.5", "claude", "Opus 5.5"},
		{"DeepSeek V4.1 Flash (auto)", "deepseek", "V4.1 Flash"},
		{"Claude 3.7 Sonnet", "claude", "Claude 3.7 Sonnet"},
		{"Gemini 3.8 Flash", "gemini", "Gemini 3.8 Flash"},
		{"GPT-5.5", "codex", "GPT-5.5"},
		{"Claude Sonnet 4.6 (Thinking)", "claude", "Sonnet 4.6 (Thinking)"},
		{"cline-pass/glm-5.3-flash", "zai", "GLM-5.3 Flash"},
		{"  Meta Llama 4.1 (latest) ", "meta", "Llama 4.1"},
		{"Claude Opus 5.5 (1M context)", "claude", "Opus 5.5"},
		{"Opus 5.5 (1M context)", "claude", "Opus 5.5"},
		{"Sonnet 5.5 (200K Context Window)", "claude", "Sonnet 5.5"},
		{"claude-opus-5-5[1m]", "claude", "Opus 5.5"},
		{"claude-opus-5-5 (auto)", "claude", "Opus 5.5"},
		{"deepseek-v4.1-flash", "deepseek", "V4.1 Flash"},
		{"gpt-5.6-luna", "codex", "GPT-5.6 Luna"},
		{"claude-sonnet-4-5-20250929", "claude", "Sonnet 4.5"},
		{"auto/claude-sonnet-5-5", "claude", "Sonnet 5.5"},
		{"DeepSeek V4.1 Flash (1M context) (auto)", "deepseek", "V4.1 Flash"},
		{"Foo (context)", "codex", "Foo (context)"},
		{"Claude Opus 5.5 · routing group", "claude", "Opus 5.5"},
		{"Claude Sonnet 5.5 · routing group · jp", "claude", "Sonnet 5.5"},
		{"DeepSeek V4.1 Flash (1M context) · routing group · jp", "deepseek", "V4.1 Flash"},
		{"GPT-5.5 · routing group", "codex", "GPT-5.5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Short(tc.name, tc.brand); got != tc.want {
				t.Fatalf("Short(%q, %q) = %q, want %q", tc.name, tc.brand, got, tc.want)
			}
		})
	}
}

// TestPrettifyKebabID 验证 kebab 模型 ID 的排版：8 位日期段丢弃、连续短数字段合成版本号、
// 缩写段全大写、v 版本段首字母大写、数字开头的段保持原样；含空格或无连字符的输入原样返回。
func TestPrettifyKebabID(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"claude-opus-5-5", "Claude Opus 5.5"},
		{"claude-sonnet-4-5-20250929", "Claude Sonnet 4.5"},
		{"gpt-5.6-luna", "GPT-5.6 Luna"},
		{"glm-5.3-flash", "GLM-5.3 Flash"},
		{"deepseek-v4.1-flash", "Deepseek V4.1 Flash"},
		{"claude--opus", "Claude Opus"},
		{"Claude Opus 5.5", "Claude Opus 5.5"},
		{"DeepSeek V4.1 Flash", "DeepSeek V4.1 Flash"},
		{"Opus55", "Opus55"},
		{"", ""},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			if got := prettifyKebabID(tc.in); got != tc.want {
				t.Fatalf("prettifyKebabID(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestIsAutoPairName(t *testing.T) {
	const lead, worker = "Claude Opus 5.5", "DeepSeek V4.1 Flash"
	cases := []struct {
		name, lead, worker string
		want               bool
	}{
		{lead + " + " + worker, lead, worker, true},
		{lead, lead, "", true},
		{worker, "", worker, true},
		{"模型配对", "", "", true},
		{"任意模型 + 跟随主代理", "", "", true},
		{"我的组合", lead, worker, false},
		{"", "", "", false},
	}
	for _, tc := range cases {
		if got := IsAutoPairName(tc.name, tc.lead, tc.worker); got != tc.want {
			t.Errorf("IsAutoPairName(%q, %q, %q) = %v, want %v", tc.name, tc.lead, tc.worker, got, tc.want)
		}
	}
}
