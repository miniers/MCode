package codex

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// ReadAccountEmail 从 home/auth.json 的 tokens.id_token 中解出邮箱；任何失败都返回空字符串。
func ReadAccountEmail(home string) string {
	claims, ok := idTokenClaimsFromToken(readAuthIDToken(home))
	if !ok {
		return ""
	}
	return claims.Email
}

// ReadAccountPlan 从 home/auth.json 的 tokens.id_token 中解出套餐类型并转成展示名；
// 取值路径为：claims["https://api.openai.com/auth"].chatgpt_plan_type。任何失败都返回空字符串。
func ReadAccountPlan(home string) string {
	claims, ok := idTokenClaimsFromToken(readAuthIDToken(home))
	if !ok {
		return ""
	}
	return FormatCodexPlanName(claims.Auth.ChatGPTPlanType)
}

// readAuthIDToken 读取 home/auth.json 中的 tokens.id_token；任何失败都返回空字符串。
func readAuthIDToken(home string) string {
	if home == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(home, "auth.json"))
	if err != nil {
		return ""
	}
	var auth struct {
		Tokens struct {
			IDToken string `json:"id_token"`
		} `json:"tokens"`
	}
	if err := json.Unmarshal(data, &auth); err != nil {
		return ""
	}
	return auth.Tokens.IDToken
}

// idTokenClaims 是 Codex 登录 ID Token 中与账号身份相关的声明。
type idTokenClaims struct {
	Email string `json:"email"`
	Auth  struct {
		ChatGPTPlanType string `json:"chatgpt_plan_type"`
	} `json:"https://api.openai.com/auth"`
}

// idTokenClaimsFromToken 解析 JWT 的 payload 段并取出声明；token 非法时 ok 为 false。
func idTokenClaimsFromToken(token string) (idTokenClaims, bool) {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return idTokenClaims{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		// 部分签发方带 padding，补齐后再试一次。
		padded := parts[1] + strings.Repeat("=", (4-len(parts[1])%4)%4)
		payload, err = base64.URLEncoding.DecodeString(padded)
		if err != nil {
			return idTokenClaims{}, false
		}
	}
	var claims idTokenClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return idTokenClaims{}, false
	}
	return claims, true
}
