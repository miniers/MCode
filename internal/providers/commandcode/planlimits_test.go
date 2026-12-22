package commandcode

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// 密钥按 APIKey 参数、COMMAND_CODE_API_KEY、~/.commandcode/auth.json 的顺序解析。
func TestPlanLimitsOptionsAPIKey(t *testing.T) {
	home := t.TempDir()
	opts := PlanLimitsOptions{Env: map[string]string{}, HomeDir: home}
	if got := opts.apiKey(); got != "" {
		t.Fatalf("没有密钥时应为空，得到 %q", got)
	}
	if err := os.MkdirAll(filepath.Join(home, ".commandcode"), 0o700); err != nil {
		t.Fatal(err)
	}
	auth := `{"apiKey":"file-key","userName":"miniers"}`
	if err := os.WriteFile(filepath.Join(home, ".commandcode", "auth.json"), []byte(auth), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := opts.apiKey(); got != "file-key" {
		t.Fatalf("应读 auth.json，得到 %q", got)
	}
	opts.Env["COMMAND_CODE_API_KEY"] = "env-key"
	if got := opts.apiKey(); got != "env-key" {
		t.Fatalf("环境变量应优先于 auth.json，得到 %q", got)
	}
	opts.APIKey = "arg-key"
	if got := opts.apiKey(); got != "arg-key" {
		t.Fatalf("APIKey 参数应最优先，得到 %q", got)
	}
}

func TestGetCommandCodeJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()
	opts := PlanLimitsOptions{BaseURL: server.URL + "/", HTTPClient: server.Client()}

	body, err := getCommandCodeJSON(context.Background(), opts, commandCodePlanLimitsPath, "test-key")
	if err != nil || string(body) != `{"ok":true}` {
		t.Fatalf("body=%q err=%v", body, err)
	}
	if _, err := getCommandCodeJSON(context.Background(), opts, commandCodePlanLimitsPath, "bad"); err == nil {
		t.Fatal("非 200 应返回错误")
	}
}
