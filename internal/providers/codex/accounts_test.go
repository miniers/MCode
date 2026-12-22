package codex

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestReadAccountEmail(t *testing.T) {
	home := t.TempDir()
	if got := ReadAccountEmail(home); got != "" {
		t.Fatalf("auth.json 缺失应返回空串，得到 %q", got)
	}
	if got := ReadAccountEmail(""); got != "" {
		t.Fatalf("空 home 应返回空串，得到 %q", got)
	}

	if _, ok := idTokenClaimsFromToken("not-a-jwt"); ok {
		t.Fatal("非法 token 不应解析成功")
	}

	// 手工拼出的未签名 JWT：header.payload.sig。
	payload, err := json.Marshal(map[string]string{"email": "a@b.c"})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	token := "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(payload) + ".sig"
	auth := map[string]any{"tokens": map[string]string{"id_token": token}}
	blob, err := json.Marshal(auth)
	if err != nil {
		t.Fatalf("marshal auth: %v", err)
	}
	if err := os.WriteFile(filepath.Join(home, "auth.json"), blob, 0o600); err != nil {
		t.Fatalf("写 auth.json: %v", err)
	}
	if got := ReadAccountEmail(home); got != "a@b.c" {
		t.Fatalf("期望 a@b.c，得到 %q", got)
	}

	// 带 padding 的 payload 走 URLEncoding 回退分支。
	padded := base64.URLEncoding.EncodeToString(payload)
	if got, ok := idTokenClaimsFromToken("h." + padded + ".s"); !ok || got.Email != "a@b.c" {
		t.Fatalf("padding 回退分支期望 a@b.c，得到 %q", got.Email)
	}
}

func TestReadAccountPlan(t *testing.T) {
	home := t.TempDir()
	if got := ReadAccountPlan(home); got != "" {
		t.Fatalf("auth.json 缺失应返回空串，得到 %q", got)
	}
	if got := ReadAccountPlan(""); got != "" {
		t.Fatalf("空 home 应返回空串，得到 %q", got)
	}

	// 手工拼出的未签名 JWT：claims 同时带邮箱与 https://api.openai.com/auth.chatgpt_plan_type。
	payload, err := json.Marshal(map[string]any{
		"email": "a@b.c",
		"https://api.openai.com/auth": map[string]string{
			"chatgpt_plan_type": "self_serve_business_prolite",
		},
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	token := "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(payload) + ".sig"
	auth := map[string]any{"tokens": map[string]string{"id_token": token}}
	blob, err := json.Marshal(auth)
	if err != nil {
		t.Fatalf("marshal auth: %v", err)
	}
	if err := os.WriteFile(filepath.Join(home, "auth.json"), blob, 0o600); err != nil {
		t.Fatalf("写 auth.json: %v", err)
	}
	if got := ReadAccountPlan(home); got != "Business Premium" {
		t.Fatalf("期望 Business Premium，得到 %q", got)
	}
	if got := ReadAccountEmail(home); got != "a@b.c" {
		t.Fatalf("邮箱期望 a@b.c，得到 %q", got)
	}

	// 未知计划标识按 FormatCodexPlanName 的兜底规则首字母大写。
	other, err := json.Marshal(map[string]any{
		"https://api.openai.com/auth": map[string]string{"chatgpt_plan_type": "plus"},
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	otherToken := "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(other) + ".sig"
	otherAuth, err := json.Marshal(map[string]any{"tokens": map[string]string{"id_token": otherToken}})
	if err != nil {
		t.Fatalf("marshal auth: %v", err)
	}
	if err := os.WriteFile(filepath.Join(home, "auth.json"), otherAuth, 0o600); err != nil {
		t.Fatalf("写 auth.json: %v", err)
	}
	if got := ReadAccountPlan(home); got != "Plus" {
		t.Fatalf("期望 Plus，得到 %q", got)
	}
}
