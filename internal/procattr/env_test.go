package procattr

import (
	"slices"
	"testing"
)

func TestParseEnv(t *testing.T) {
	env, ok := ParseEnv("A=1\r\n\n  B = x=y z \nEMPTY=\n")
	if want := []string{"A=1", "B=x=y z", "EMPTY="}; !ok || !slices.Equal(env, want) {
		t.Fatalf("ParseEnv = %q, %v, want %q", env, ok, want)
	}
	if env, ok := ParseEnv(" \n"); !ok || len(env) != 0 {
		t.Fatalf("空文本应合法且无变量: %q, %v", env, ok)
	}
	for _, bad := range []string{"A", "=1", "1A=1", "A-B=1", "A;rm -rf x=1", "A=1\nB"} {
		if env, ok := ParseEnv(bad); ok {
			t.Errorf("ParseEnv(%q) 应不合法，实际 %q", bad, env)
		}
	}
}
