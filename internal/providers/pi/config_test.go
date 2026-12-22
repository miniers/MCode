package pi

import (
	"path/filepath"
	"testing"
)

func TestConfigDir(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		home string
		want string
	}{
		{
			name: "PI_CODING_AGENT_DIR 优先",
			env:  map[string]string{"PI_CODING_AGENT_DIR": "/tmp/pi-agent", "HOME": "/tmp/home"},
			home: "/tmp/other-home",
			want: "/tmp/pi-agent",
		},
		{
			name: "home 参数优先于 env 的 HOME",
			env:  map[string]string{"HOME": "/tmp/home"},
			home: "/tmp/other-home",
			want: filepath.Join("/tmp/other-home", ".pi", "agent"),
		},
		{
			name: "home 为空时用 env 的 HOME",
			env:  map[string]string{"HOME": "/tmp/home"},
			home: "",
			want: filepath.Join("/tmp/home", ".pi", "agent"),
		},
		{
			name: "空白的 PI_CODING_AGENT_DIR 不算设置",
			env:  map[string]string{"PI_CODING_AGENT_DIR": "  ", "HOME": "/tmp/home"},
			home: "",
			want: filepath.Join("/tmp/home", ".pi", "agent"),
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := ConfigDir(testCase.env, testCase.home); got != testCase.want {
				t.Errorf("ConfigDir(%v, %q) = %q，期望 %q", testCase.env, testCase.home, got, testCase.want)
			}
		})
	}

	// env 与 home 都取不到时退到进程主目录，只核对结尾。
	got := ConfigDir(map[string]string{}, "")
	if suffix := filepath.Join(".pi", "agent"); got == suffix || filepath.Base(filepath.Dir(got)) != ".pi" {
		t.Errorf("ConfigDir 的回退结果不像 <home>/.pi/agent: %q", got)
	}
}

func TestSettings(t *testing.T) {
	dir := writeConfigDir(t, map[string][]byte{"settings.json": loadPiTestdata(t, "settings.json")})
	settings := Settings(map[string]string{"PI_CODING_AGENT_DIR": dir}, dir)
	if settings == nil {
		t.Fatal("settings.json 应能读出")
	}
	if got := piString(settings, "defaultThinkingLevel"); got != "high" {
		t.Errorf("defaultThinkingLevel = %q，期望 high", got)
	}

	emptyDir := t.TempDir()
	if settings := Settings(map[string]string{"PI_CODING_AGENT_DIR": emptyDir}, emptyDir); settings != nil {
		t.Errorf("缺 settings.json 时应返回 nil，实际 %v", settings)
	}
}
