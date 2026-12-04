package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"mcode/internal/config"
	"mcode/internal/reviewcheck"
	"mcode/internal/testenv"
)

// TestSwarmLeadCheckSettingRendersWhenReviewOff 验证关闭或人工审查档下项目页仍显示合并后检查与合并前格式化两行。
func TestSwarmLeadCheckSettingRendersWhenReviewOff(t *testing.T) {
	testenv.TempHome(t)
	for _, mode := range []string{config.ReviewModeOff, config.ReviewModeHuman} {
		st := newSwarmReviewSettingsWithProject(t, settingsTestDir(t), t.TempDir())
		st.cfg.Orchestration.ReviewMode = mode

		tt := ui.NewTester(func() { renderPageProject(st) }, 1000, 1600)
		tt.Frame()
		for _, title := range []string{"合并后检查", "合并前格式化"} {
			if !hasText(tt, title) {
				t.Fatalf("%s 档应显示 %q，实际文本：%v", mode, title, tt.Texts())
			}
		}
	}
}

// TestSwarmFormatSettingSaves 验证保存合并前格式化命令只写 FormatCommand，保留已有项目配置字段。
func TestSwarmFormatSettingSaves(t *testing.T) {
	testenv.TempHome(t)
	dataDir := settingsTestDir(t)
	projectDir := t.TempDir()
	if err := reviewcheck.SaveProjectConfig(dataDir, projectDir, reviewcheck.ProjectConfig{
		Command:          "go vet ./...",
		TimeoutSeconds:   300,
		RunTests:         true,
		LeadCheckCommand: "bash scripts/check.sh --changed",
	}); err != nil {
		t.Fatalf("准备项目配置失败: %v", err)
	}

	st := newSwarmReviewSettingsWithProject(t, dataDir, projectDir)
	st.cfg.Orchestration.ReviewMode = config.ReviewModeOff
	tt := ui.NewTester(func() { renderPageProject(st) }, 1000, 1600)
	tt.Frame()

	if err := tt.Click("编辑合并前格式化"); err != nil {
		t.Fatalf("点击合并前格式化输入框失败: %v", err)
	}
	tt.Type("gofmt -w .")
	waitFor(t, tt, func() bool { return st.formatCommand == "gofmt -w ." })

	tt.Key(0, ui.KeyEnter)
	waitFor(t, tt, func() bool { return st.formatSaved && st.formatErr == "" })

	got, err := reviewcheck.LoadProjectConfig(dataDir, projectDir)
	if err != nil {
		t.Fatalf("读回项目配置失败: %v", err)
	}
	if got.FormatCommand != "gofmt -w ." {
		t.Fatalf("保存后的 FormatCommand = %q，期望 %q", got.FormatCommand, "gofmt -w .")
	}
	if got.Command != "go vet ./..." || got.LeadCheckCommand != "bash scripts/check.sh --changed" || got.TimeoutSeconds != 300 || !got.RunTests {
		t.Fatalf("保存合并前格式化不应覆盖原有字段，读回 %+v", got)
	}
}
