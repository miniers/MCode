package remote

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mcode/internal/projctx"
	"mcode/internal/testenv"
)

// writeBeeGuidanceSkill 在 home 下写一个全局技能，供技能清单注入用例使用。
func writeBeeGuidanceSkill(t *testing.T, home, name, description string) {
	t.Helper()
	dir := filepath.Join(home, ".agents", "skills", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: " + name + "\ndescription: " + description + "\n---\n正文"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// 普通会话（lead）注入技能目录且描述上限 200 个字符，子代理线程（bee）上限 100 个字符。
func TestBuildGuidance_CompactSkillIndexLimits(t *testing.T) {
	home := t.TempDir()
	workDir := t.TempDir()
	testenv.SetHome(t, home)
	longDescription := strings.Repeat("很长的技能描述", 40)
	writeBeeGuidanceSkill(t, home, "demo", longDescription)

	backend := NewMemoryBackend(nil)
	t.Cleanup(backend.Close)

	runes := []rune(longDescription)
	if len(runes) <= projctx.LeadSkillIndexDescriptionMaxRunes {
		t.Fatalf("前置条件失败：描述只有 %d 个字符", len(runes))
	}
	leadDescription := string(runes[:projctx.LeadSkillIndexDescriptionMaxRunes]) + "…"
	beeDescription := string(runes[:beeSkillIndexDescriptionMaxRunes]) + "…"

	lead := backend.buildGuidance(workDir, projctx.LeadSkillIndexDescriptionMaxRunes, false)
	if !strings.Contains(lead, "[mcode skill catalog]") {
		t.Fatalf("普通会话应注入技能目录，got %q", lead)
	}
	if !strings.Contains(lead, leadDescription) {
		t.Fatalf("普通会话的技能描述应截断为 %d 个字符，got %q", projctx.LeadSkillIndexDescriptionMaxRunes, lead)
	}
	if strings.Contains(lead, longDescription) {
		t.Fatalf("普通会话不应带完整描述，got %q", lead)
	}
	if !strings.Contains(lead, filepath.Join(home, ".agents", "skills", "demo", "SKILL.md")) {
		t.Fatalf("技能目录应包含技能 path，got %q", lead)
	}
	if strings.Contains(lead, "[mcode enabled skills]") {
		t.Fatalf("普通会话不应再注入全量清单标题，got %q", lead)
	}

	compact := backend.buildGuidance(workDir, beeSkillIndexDescriptionMaxRunes, true)
	if !strings.Contains(compact, "[mcode skill catalog]") {
		t.Fatalf("子代理引导词应带精简技能目录，got %q", compact)
	}
	if !strings.Contains(compact, "demo") {
		t.Fatalf("精简目录应包含 demo，got %q", compact)
	}
	if !strings.Contains(compact, filepath.Join(home, ".agents", "skills", "demo", "SKILL.md")) {
		t.Fatalf("精简目录应包含技能 path，got %q", compact)
	}
	if !strings.Contains(compact, beeDescription) {
		t.Fatalf("子代理技能描述应截断为 %d 个字符，got %q", beeSkillIndexDescriptionMaxRunes, compact)
	}
	if strings.Contains(compact, leadDescription) {
		t.Fatalf("子代理技能描述不应超过 %d 个字符，got %q", beeSkillIndexDescriptionMaxRunes, compact)
	}
	if strings.Contains(compact, longDescription) {
		t.Fatalf("精简目录不应带完整描述，got %q", compact)
	}
	if strings.Contains(compact, "[mcode enabled skills]") {
		t.Fatalf("子代理引导词不应包含全量清单标题，got %q", compact)
	}

	// maxSkillRunes 为 0 时仍走带完整描述的全量清单分支。
	full := backend.buildGuidance(workDir, 0, false)
	if !strings.Contains(full, "[mcode enabled skills]") {
		t.Fatalf("maxSkillRunes 为 0 时应注入全量技能清单，got %q", full)
	}
	if !strings.Contains(full, longDescription) {
		t.Fatalf("maxSkillRunes 为 0 时应带完整描述，got %q", full)
	}

	if got := backend.defaultGuidanceBuilder(workDir); got != lead {
		t.Fatalf("defaultGuidanceBuilder 应与 buildGuidance(workDir, %d, false) 一致：\ngot  %q\nwant %q", projctx.LeadSkillIndexDescriptionMaxRunes, got, lead)
	}
	if got := backend.beeGuidanceBuilder(workDir); got != compact {
		t.Fatalf("beeGuidanceBuilder 应与 buildGuidance(workDir, %d, true) 一致：\ngot  %q\nwant %q", beeSkillIndexDescriptionMaxRunes, got, compact)
	}
}

// provider 自行加载的技能（符号链接到同一文件）不再列出；同名但内容不同的技能仍保留。
func TestBuildGuidance_SkipsNativeSkills(t *testing.T) {
	home := t.TempDir()
	workDir := t.TempDir()
	testenv.SetHome(t, home)
	for _, name := range []string{"linked", "copied", "extra"} {
		writeBeeGuidanceSkill(t, home, name, name+" description")
	}
	native := filepath.Join(home, ".claude", "skills")
	if err := os.MkdirAll(filepath.Join(native, "copied"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(native, "copied", "SKILL.md"), []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, ".agents", "skills", "linked"), filepath.Join(native, "linked")); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}

	backend := NewMemoryBackend(nil)
	t.Cleanup(backend.Close)

	got := backend.defaultGuidanceBuilder(workDir, native)
	if strings.Contains(got, "- linked (") {
		t.Fatalf("原生已加载的技能不应重复列出: %q", got)
	}
	for _, name := range []string{"copied", "extra"} {
		if !strings.Contains(got, "- "+name+" (") {
			t.Fatalf("技能 %s 应保留: %q", name, got)
		}
	}
	if got := backend.defaultGuidanceBuilder(workDir); !strings.Contains(got, "- linked (") {
		t.Fatalf("没有原生技能目录时应全部列出: %q", got)
	}
}
