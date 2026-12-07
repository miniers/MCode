package harness

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// platformPath rewrites a Unix-style absolute path into the path shape the
// running platform really uses. Windows users have drive-letter paths, so
// those tests feed such paths instead of Unix paths that filepath.IsAbs
// rejects there.
func platformPath(p string) string {
	if runtime.GOOS != "windows" {
		return p
	}
	return filepath.FromSlash("C:" + p)
}

func TestFormatResumeCommand(t *testing.T) {
	cases := []struct{ provider, binary, session, want string }{
		{"omp", "/usr/local/bin/omp", "/tmp/a.jsonl", "/usr/local/bin/omp --resume /tmp/a.jsonl"},
		{"pi", "pi", "/tmp/b.json", "pi --session /tmp/b.json"},
		{"omp", "/usr/local/bin/omp", "a b.jsonl", "/usr/local/bin/omp --resume 'a b.jsonl'"},
		{"claude", "claude", "sess-1", "claude --resume sess-1"},
		{"commandcode", "cc", "sess-2", "cc --resume sess-2"},
		{"codex", "/usr/local/bin/codex", "01a1d5e6-8759-7cf3-a032-6ee06dfae989", "/usr/local/bin/codex resume 01a1d5e6-8759-7cf3-a032-6ee06dfae989"},
		{"droid", "droid", "sess-d", "droid --resume sess-d"},
		{"devin", "devin", "sess-v", "devin --resume sess-v"},
		{"OMP", "omp", "/tmp/a.jsonl", "omp --resume /tmp/a.jsonl"},
		{"copilot", "copilot", "sess-c", ""},
		{"cursor", "cursor-agent", "chat-1", "cursor-agent --resume chat-1"},
		{"cline", "cline", "sess-cl", "cline --id sess-cl"},
		{"opencode", "opencode", "ses_1", "opencode --session ses_1"},
		{"grok", "grok", "sess-g", "grok --resume sess-g"},
		{"agy", "agy", "conv-1", "agy --conversation conv-1"},
		{"acme", "acme", "abc", ""},
		{"omp", "", "/tmp/a.jsonl", ""},
		{"omp", "/usr/local/bin/omp", "", ""},
	}
	for _, c := range cases {
		if got := FormatResumeCommand(c.provider, c.binary, c.session); got != c.want {
			t.Errorf("FormatResumeCommand(%q, %q, %q) = %q, want %q", c.provider, c.binary, c.session, got, c.want)
		}
	}
}

func TestRegisterResumeTemplateOverridesDefault(t *testing.T) {
	RegisterResumeTemplate("acme", "--resume sessionid")
	RegisterResumeTemplate("claude", "--resume sessionid --fork")
	t.Cleanup(func() {
		RegisterResumeTemplate("acme", "")
		RegisterResumeTemplate("claude", "")
	})
	if got := FormatResumeCommand("acme", "acme", "abc"); got != "acme --resume abc" {
		t.Fatalf("override = %q", got)
	}
	if got := FormatResumeCommand("claude", "claude", "sess-1"); got != "claude --resume sess-1 --fork" {
		t.Fatalf("claude override = %q", got)
	}
	RegisterResumeTemplate("claude", "")
	if got := FormatResumeCommand("claude", "claude", "sess-1"); got != "claude --resume sess-1" {
		t.Fatalf("cleared override = %q", got)
	}
}

func TestFormatResumeCommandIn(t *testing.T) {
	RegisterResumeTemplate("acme", "--resume sessionid")
	t.Cleanup(func() {
		RegisterResumeTemplate("acme", "")
	})
	cases := []struct {
		dir, provider, binary, session string
		powershell                     bool
		want                           string
	}{
		{platformPath("/tmp/proj"), "acme", "acme", "sess-1", false, "cd " + shellQuote(platformPath("/tmp/proj")) + " && acme --resume sess-1"},
		{platformPath("/Users/me/My Project"), "omp", "omp", "sess", false, "cd " + shellQuote(platformPath("/Users/me/My Project")) + " && omp --resume sess"},
		{platformPath("/Users/admin/dev/MCode"), "omp", platformPath("/Users/admin/.local/bin/omp"), platformPath("/Users/admin/.omp/agent/sessions/-dev-MCode/2026-11-14T19-40-31-657Z_01a1db93-6229-72c9-859f-f853c3d99352.jsonl"), false, "cd " + shellQuote(platformPath("/Users/admin/dev/MCode")) + " && " + shellQuote(platformPath("/Users/admin/.local/bin/omp")) + " --resume 01a1db93-6229-72c9-859f-f853c3d99352"},
		{platformPath("/tmp"), "omp", "omp", platformPath("/tmp/a.jsonl"), false, "cd " + shellQuote(platformPath("/tmp")) + " && omp --resume " + shellQuote(platformPath("/tmp/a.jsonl"))},
		{"", "omp", "omp", "sess", false, "omp --resume sess"},
		{platformPath("/tmp"), "copilot", "copilot", "sess", false, ""},
		{platformPath("/tmp/proj"), "acme", "acme", "sess-1", true, "cd " + powershellQuote(platformPath("/tmp/proj")) + "; acme --resume sess-1"},
		{platformPath("/Users/me/My Project"), "omp", "omp", "sess", true, "cd " + powershellQuote(platformPath("/Users/me/My Project")) + "; omp --resume sess"},
		{platformPath("/Users/me/O'Reilly"), "omp", "omp", "sess", true, "cd " + powershellQuote(platformPath("/Users/me/O'Reilly")) + "; omp --resume sess"},
		{platformPath("/tmp/proj"), "omp", platformPath("/a b/omp"), "sess", true, "cd " + powershellQuote(platformPath("/tmp/proj")) + "; & " + powershellQuote(platformPath("/a b/omp")) + " --resume sess"},
		{platformPath("/tmp/proj"), "omp", "omp", "a'b.jsonl", true, "cd " + powershellQuote(platformPath("/tmp/proj")) + "; omp --resume 'a''b.jsonl'"},
		{"", "omp", "omp", "sess", true, "omp --resume sess"},
		{"", "omp", platformPath("/a b/omp"), "sess", true, "& " + powershellQuote(platformPath("/a b/omp")) + " --resume sess"},
		{platformPath("/tmp"), "copilot", "copilot", "sess", true, ""},
	}
	for _, c := range cases {
		if got := FormatResumeCommandIn(c.dir, c.provider, c.binary, c.session, c.powershell); got != c.want {
			t.Errorf("FormatResumeCommandIn(%q, %q, %v) = %q, want %q", c.dir, c.provider, c.powershell, got, c.want)
		}
	}
}

func TestFormatResumeCommandQuotesBinary(t *testing.T) {
	cases := []struct{ provider, binary, session, want string }{
		{"claude", "/Users/me/Application Support/bin/claude", "sess-1", "'/Users/me/Application Support/bin/claude' --resume sess-1"},
		{"omp", "/Users/me/My Tools/omp", "a b.jsonl", "'/Users/me/My Tools/omp' --resume 'a b.jsonl'"},
		{"claude", "/usr/local/bin/claude", "sess-1", "/usr/local/bin/claude --resume sess-1"},
		{"claude", "claude", "sess-1", "claude --resume sess-1"},
	}
	for _, c := range cases {
		if got := FormatResumeCommand(c.provider, c.binary, c.session); got != c.want {
			t.Errorf("FormatResumeCommand(%q, %q, %q) = %q, want %q", c.provider, c.binary, c.session, got, c.want)
		}
	}
}

func TestFormatResumeCommandVibe(t *testing.T) {
	if got, want := FormatResumeCommand("vibe", platformPath("/Users/x/.local/bin/vibe-acp"), "abc"), shellQuote(platformPath("/Users/x/.local/bin/vibe"))+" --resume abc"; got != want {
		t.Errorf("FormatResumeCommand(vibe, /Users/x/.local/bin/vibe-acp, abc) = %q, want %q", got, want)
	}
	if got, want := FormatResumeCommand("vibe", platformPath("/Users/x/My Tools/vibe-acp"), "abc"), shellQuote(platformPath("/Users/x/My Tools/vibe"))+" --resume abc"; got != want {
		t.Errorf("FormatResumeCommand(vibe, /Users/x/My Tools/vibe-acp, abc) = %q, want %q", got, want)
	}
	got := FormatResumeCommand("vibe", "vibe-acp", "abc")
	if !strings.HasPrefix(got, "vibe ") || got != "vibe --resume abc" {
		t.Errorf("FormatResumeCommand(vibe, vibe-acp, abc) = %q, want vibe --resume abc", got)
	}
}

func TestAgyIsolatedResumeOptions(t *testing.T) {
	if got := AgyIsolatedResumeOptions("", false); len(got.Env) != 0 || len(got.ExtraArgs) != 0 {
		t.Fatalf("空目录应返回零值 ResumeOptions，实际 %+v", got)
	}

	posix := AgyIsolatedResumeOptions("/Users/me/.mcode/agy-accounts/acc-1/home", false)
	if len(posix.Env) != 1 || posix.Env[0] != (EnvVar{Key: "HOME", Value: "/Users/me/.mcode/agy-accounts/acc-1/home"}) {
		t.Fatalf("POSIX Env = %+v", posix.Env)
	}
	wantGemini := filepath.Join("/Users/me/.mcode/agy-accounts/acc-1/home", ".gemini")
	if len(posix.ExtraArgs) != 2 || posix.ExtraArgs[0] != "--gemini_dir" || posix.ExtraArgs[1] != wantGemini {
		t.Fatalf("POSIX ExtraArgs = %+v, want [--gemini_dir %s]", posix.ExtraArgs, wantGemini)
	}

	ps := AgyIsolatedResumeOptions(`C:\Users\me\.mcode\agy-accounts\acc-1\home`, true)
	if len(ps.Env) != 2 ||
		ps.Env[0] != (EnvVar{Key: "HOME", Value: `C:\Users\me\.mcode\agy-accounts\acc-1\home`}) ||
		ps.Env[1] != (EnvVar{Key: "USERPROFILE", Value: `C:\Users\me\.mcode\agy-accounts\acc-1\home`}) {
		t.Fatalf("PowerShell Env = %+v", ps.Env)
	}
	if len(ps.ExtraArgs) != 2 || ps.ExtraArgs[0] != "--gemini_dir" || ps.ExtraArgs[1] != `C:\Users\me\.mcode\agy-accounts\acc-1\home\.gemini` {
		t.Fatalf("PowerShell ExtraArgs = %+v", ps.ExtraArgs)
	}
}

func TestFormatResumeCommandInWithOptions(t *testing.T) {
	// 1. POSIX 无空格路径
	home1 := "/Users/me/.mcode/agy-accounts/acc-1/home"
	got1 := FormatResumeCommandInWithOptions(platformPath("/tmp/proj"), "agy", "agy", "conv-1", false, AgyIsolatedResumeOptions(home1, false))
	want1 := "cd " + shellQuote(platformPath("/tmp/proj")) + " && HOME=" + home1 + " agy --gemini_dir " + filepath.Join(home1, ".gemini") + " --conversation conv-1"
	if got1 != want1 {
		t.Fatalf("POSIX plain = %q, want %q", got1, want1)
	}

	// 2. POSIX 含空格与单引号
	home2 := "/Users/me/O'Reilly Data/home"
	got2 := FormatResumeCommandInWithOptions(platformPath("/Users/me/My Proj"), "agy", "/Users/me/My Bin/agy", "conv-2", false, AgyIsolatedResumeOptions(home2, false))
	want2 := "cd " + shellQuote(platformPath("/Users/me/My Proj")) + " && HOME=" + shellQuote(home2) + " '/Users/me/My Bin/agy' --gemini_dir " + shellQuote(filepath.Join(home2, ".gemini")) + " --conversation conv-2"
	if got2 != want2 {
		t.Fatalf("POSIX quoted = %q, want %q", got2, want2)
	}

	// 3. PowerShell 无空格路径（右侧赋值依然必须单引号包裹）与含空格/& 调用符
	psHomePlain := "/tmp/acc/home"
	got3 := FormatResumeCommandInWithOptions("", "agy", "agy", "conv-3", true, AgyIsolatedResumeOptions(psHomePlain, true))
	want3 := "$env:HOME = '/tmp/acc/home'; $env:USERPROFILE = '/tmp/acc/home'; agy --gemini_dir " + filepath.Join(psHomePlain, ".gemini") + " --conversation conv-3"
	if got3 != want3 {
		t.Fatalf("PowerShell plain = %q, want %q", got3, want3)
	}

	psHomeWin := `C:\Users\O'Brien\My Home`
	got4 := FormatResumeCommandInWithOptions(platformPath("/tmp/proj"), "agy", platformPath("/My Tools/agy"), "conv-4", true, AgyIsolatedResumeOptions(psHomeWin, true))
	want4 := "cd " + powershellQuote(platformPath("/tmp/proj")) + "; $env:HOME = 'C:\\Users\\O''Brien\\My Home'; $env:USERPROFILE = 'C:\\Users\\O''Brien\\My Home'; & " + powershellQuote(platformPath("/My Tools/agy")) + ` --gemini_dir 'C:\Users\O''Brien\My Home\.gemini' --conversation conv-4`
	if got4 != want4 {
		t.Fatalf("PowerShell quoted = %q, want %q", got4, want4)
	}

	// 4. 空会话 ID 时返回空串，不遗留 cd 或环境变量
	if got := FormatResumeCommandInWithOptions(platformPath("/tmp/proj"), "agy", "agy", "", false, AgyIsolatedResumeOptions(home1, false)); got != "" {
		t.Fatalf("empty sessionID = %q, want empty", got)
	}
}
