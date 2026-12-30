package memspace

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"mcode/internal/nmem"
)

const spacesJSON = `{"enabled":true,"spaces":[
  {"id":"default","key":"default","name":"Default","aliases":[]},
  {"id":"mcode","key":"mcode","name":"mcode","aliases":["MyCode"]}]}`

func stub(t *testing.T, gitOut string, gitErr error, spaces string) *int {
	t.Helper()
	calls := 0
	runCmd = func(dir, name string, args ...string) ([]byte, error) {
		calls++
		if name == "git" {
			return []byte(gitOut), gitErr
		}
		return []byte(spaces), nil
	}
	cache = map[string]cacheEntry{}
	restCache = map[string]cacheEntry{}
	t.Setenv(envKey, "")
	t.Cleanup(func() {
		runCmd = defaultRunCmd
		now = time.Now
		cache = map[string]cacheEntry{}
		restCache = map[string]cacheEntry{}
	})
	return &calls
}

func TestEnvMatchesExistingSpace(t *testing.T) {
	stub(t, "/Users/x/code/MCode/.git\n", nil, spacesJSON)
	got := Env("/work")
	if want := []string{"NMEM_SPACE=mcode"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Env = %v, want %v", got, want)
	}
}

func TestEnvNilCases(t *testing.T) {
	t.Run("no matching space", func(t *testing.T) {
		stub(t, "/Users/x/code/other/.git\n", nil, spacesJSON)
		if got := Env("/work"); got != nil {
			t.Fatalf("Env = %v, want nil", got)
		}
	})
	t.Run("not a git repo", func(t *testing.T) {
		stub(t, "", errors.New("not a git repo"), spacesJSON)
		if got := Env("/work"); got != nil {
			t.Fatalf("Env = %v, want nil", got)
		}
	})
	t.Run("default is never injected", func(t *testing.T) {
		stub(t, "/Users/x/Default/.git\n", nil, spacesJSON)
		if got := Env("/work"); got != nil {
			t.Fatalf("Env = %v, want nil", got)
		}
	})
	t.Run("bad json", func(t *testing.T) {
		stub(t, "/Users/x/mcode/.git\n", nil, "not json")
		if got := Env("/work"); got != nil {
			t.Fatalf("Env = %v, want nil", got)
		}
	})
	t.Run("explicit env wins", func(t *testing.T) {
		calls := stub(t, "/Users/x/mcode/.git\n", nil, spacesJSON)
		t.Setenv(envKey, "custom")
		if got := Env("/work"); got != nil || *calls != 0 {
			t.Fatalf("Env = %v calls=%d, want nil and no commands", got, *calls)
		}
	})
	t.Run("empty workDir", func(t *testing.T) {
		stub(t, "/Users/x/mcode/.git\n", nil, spacesJSON)
		if got := Env(""); got != nil {
			t.Fatalf("Env = %v, want nil", got)
		}
	})
}

func TestEnvCachesWithinTTL(t *testing.T) {
	calls := stub(t, "/Users/x/mcode/.git\n", nil, spacesJSON)
	base := time.Now()
	now = func() time.Time { return base }
	Env("/work")
	Env("/work")
	if *calls != 2 {
		t.Fatalf("commands run = %d, want 2 (git + nmem, once)", *calls)
	}
	now = func() time.Time { return base.Add(cacheTTL + time.Second) }
	Env("/work")
	if *calls != 4 {
		t.Fatalf("commands run after TTL = %d, want 4", *calls)
	}
}

// spacesServer 启动一个模拟 GET /spaces 的服务，返回 spacesJSON，并统计请求次数。
func spacesServer(t *testing.T) (*httptest.Server, *int32) {
	t.Helper()
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/spaces" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(spacesJSON))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestResolveMatchesExistingSpace(t *testing.T) {
	srv, hits := spacesServer(t)
	stub(t, "/Users/x/code/MCode/.git\n", nil, spacesJSON)
	client := nmem.New(srv.URL, "nmem_test")

	if got := Resolve(context.Background(), client, "/work", ""); got != "mcode" {
		t.Fatalf("Resolve = %q, want mcode", got)
	}
	// 1 分钟缓存：同一 workDir 再调用不再发请求。
	Resolve(context.Background(), client, "/work", "")
	if got := atomic.LoadInt32(hits); got != 1 {
		t.Fatalf("/spaces 请求次数 = %d, want 1", got)
	}
}

func TestResolveByAliasAndOverride(t *testing.T) {
	srv, hits := spacesServer(t)
	stub(t, "/Users/x/code/mycode/.git\n", nil, spacesJSON)
	client := nmem.New(srv.URL, "nmem_test")

	if got := Resolve(context.Background(), client, "/work", ""); got != "mcode" {
		t.Fatalf("Resolve by alias = %q, want mcode", got)
	}

	// override 非空直接返回，不发请求也不读缓存。
	if got := Resolve(context.Background(), client, "/work", " team "); got != "team" {
		t.Fatalf("Resolve override = %q, want team", got)
	}
	if got := atomic.LoadInt32(hits); got != 1 {
		t.Fatalf("/spaces 请求次数 = %d, want 1", got)
	}
}

func TestResolveNilCases(t *testing.T) {
	srv, hits := spacesServer(t)
	client := nmem.New(srv.URL, "nmem_test")

	t.Run("nil client", func(t *testing.T) {
		stub(t, "/Users/x/code/mcode/.git\n", nil, spacesJSON)
		if got := Resolve(context.Background(), nil, "/work", ""); got != "" {
			t.Fatalf("Resolve = %q, want empty", got)
		}
	})
	t.Run("empty workDir", func(t *testing.T) {
		stub(t, "/Users/x/code/mcode/.git\n", nil, spacesJSON)
		if got := Resolve(context.Background(), client, "", ""); got != "" {
			t.Fatalf("Resolve = %q, want empty", got)
		}
	})
	t.Run("not a git repo", func(t *testing.T) {
		stub(t, "", errors.New("not a git repo"), spacesJSON)
		if got := Resolve(context.Background(), client, "/no-git", ""); got != "" {
			t.Fatalf("Resolve = %q, want empty", got)
		}
	})
	t.Run("no matching space", func(t *testing.T) {
		stub(t, "/Users/x/code/other/.git\n", nil, spacesJSON)
		if got := Resolve(context.Background(), client, "/other", ""); got != "" {
			t.Fatalf("Resolve = %q, want empty", got)
		}
	})
	t.Run("request failure is not cached", func(t *testing.T) {
		stub(t, "/Users/x/code/mcode/.git\n", nil, spacesJSON)
		down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer down.Close()
		broken := nmem.New(down.URL, "nmem_test")
		if got := Resolve(context.Background(), broken, "/broken", ""); got != "" {
			t.Fatalf("Resolve = %q, want empty", got)
		}
		if e, ok := restCache["/broken"]; ok {
			t.Fatalf("失败结果不应写入缓存: %+v", e)
		}
	})
	t.Run("space named default is ignored", func(t *testing.T) {
		stub(t, "/Users/x/code/Default/.git\n", nil, spacesJSON)
		if got := Resolve(context.Background(), client, "/default-dir", ""); got != "" {
			t.Fatalf("Resolve = %q, want empty", got)
		}
	})

	before := atomic.LoadInt32(hits)
	if before > 2 {
		t.Fatalf("/spaces 请求次数 = %d, 预料之外的请求过多", before)
	}
}

func TestDescribeOverride(t *testing.T) {
	srv, _ := spacesServer(t)
	stub(t, "/Users/x/code/MCode/.git\n", nil, spacesJSON)
	client := nmem.New(srv.URL, "nmem_test")

	hit := Describe(context.Background(), client, "/work", "mcode")
	if !hit.FromOverride || !hit.Hit || hit.Space != "mcode" || hit.ID != "mcode" {
		t.Fatalf("override 命中 = %+v, want {Space:mcode ID:mcode FromOverride:true Hit:true}", hit)
	}

	miss := Describe(context.Background(), client, "/work", "team")
	if !miss.FromOverride || miss.Hit || miss.Space != "team" || miss.ID != "" {
		t.Fatalf("override 未命中 = %+v, want {Space:team FromOverride:true Hit:false}", miss)
	}
}

// TestDescribeNilClient 验证没有客户端时只回候选名，不报错也不命中。
func TestDescribeNilClient(t *testing.T) {
	stub(t, "/Users/x/code/MCode/.git\n", nil, spacesJSON)
	got := Describe(context.Background(), nil, "/work", "")
	if got.Hit || got.ID != "" || got.Space != "mcode" {
		t.Fatalf("nil client = %+v, want 候选名 mcode", got)
	}
}

func TestEnsureSpaceLazyCreatesGitRepoOnly(t *testing.T) {
	var created []string
	var spacesList = []map[string]any{
		{"id": "default", "key": "default", "name": "Default"},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/spaces":
			_ = json.NewEncoder(w).Encode(map[string]any{"enabled": true, "spaces": spacesList})
		case r.Method == http.MethodPost && r.URL.Path == "/spaces":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			id, _ := body["id"].(string)
			name, _ := body["name"].(string)
			created = append(created, name)
			spacesList = append(spacesList, map[string]any{
				"id":                   id,
				"key":                  id,
				"name":                 name,
				"sharedSpaceIds":       body["sharedSpaceIds"],
				"defaultRetrievalMode": body["defaultRetrievalMode"],
			})
			_ = json.NewEncoder(w).Encode(map[string]any{"enabled": true, "spaces": spacesList})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	cl := nmem.New(srv.URL, "nmem_test")

	// 非 Git 目录不自动创建空间。
	stub(t, "", errors.New("not a git repo"), spacesJSON)
	if got, err := EnsureSpace(context.Background(), cl, "/tmp/scratch", ""); err != nil || got != "" {
		t.Fatalf("非 Git 目录 EnsureSpace = (%q, %v), want empty", got, err)
	}
	if len(created) != 0 {
		t.Fatalf("非 Git 目录不应创建空间，实际创建 %v", created)
	}

	// Git 仓库懒建时同时确保 global 存在，并创建共享 global 的项目空间。
	stub(t, "/Users/x/code/New_Proj/.git\n", nil, spacesJSON)
	got, err := EnsureSpace(context.Background(), cl, "/Users/x/code/New_Proj", "")
	if err != nil {
		t.Fatalf("EnsureSpace 失败: %v", err)
	}
	if got != "new-proj" {
		t.Fatalf("EnsureSpace = %q, want new-proj", got)
	}
	if !reflect.DeepEqual(created, []string{"global", "new_proj"}) {
		t.Fatalf("创建顺序 = %v, want [global new_proj]", created)
	}
	// Describe 验证新空间已命中且共享 global。
	desc := Describe(context.Background(), cl, "/Users/x/code/New_Proj", "")
	if !desc.Hit || !desc.SharedGlobal || desc.ID != "new-proj" {
		t.Fatalf("Describe = %+v, want Hit & SharedGlobal", desc)
	}
}

func TestCreateForProjectNonGitUnicodeSpace(t *testing.T) {
	var postBody map[string]any
	spacesList := []map[string]any{
		{"id": "default", "key": "default", "name": "Default"},
		{"id": "global", "key": "global", "name": "global"},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/spaces":
			_ = json.NewEncoder(w).Encode(map[string]any{"enabled": true, "spaces": spacesList})
		case r.Method == http.MethodPost && r.URL.Path == "/spaces":
			_ = json.NewDecoder(r.Body).Decode(&postBody)
			// 模拟 Nowledge Mem 服务端：拒绝非 ASCII 的 id/key，省略时自动生成 ASCII 存储键。
			if id, _ := postBody["id"].(string); id != "" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"detail":"Unknown space. Use an existing space name, alias, or internal storage key."}`))
				return
			}
			name, _ := postBody["name"].(string)
			spacesList = append(spacesList, map[string]any{
				"id":                   "zwrt",
				"key":                  "zwrt",
				"name":                 name,
				"sharedSpaceIds":       postBody["sharedSpaceIds"],
				"defaultRetrievalMode": postBody["defaultRetrievalMode"],
			})
			_ = json.NewEncoder(w).Encode(map[string]any{"enabled": true, "spaces": spacesList})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	cl := nmem.New(srv.URL, "nmem_test")

	workDir := "/Users/x/code/兴趣/光猫更换与ZWRT"
	stub(t, "", errors.New("not a git repo"), `{"enabled":true,"spaces":[{"id":"zwrt","key":"zwrt","name":"光猫更换与zwrt"}]}`)

	created, err := CreateForProject(context.Background(), cl, workDir)
	if err != nil {
		t.Fatalf("CreateForProject 失败: %v", err)
	}
	if _, hasID := postBody["id"]; hasID {
		t.Fatalf("中文空间名不应传递 id 字段: %+v", postBody)
	}
	if _, hasKey := postBody["key"]; hasKey {
		t.Fatalf("中文空间名不应传递 key 字段: %+v", postBody)
	}
	if created.ID != "zwrt" || created.Name != "光猫更换与zwrt" {
		t.Fatalf("CreateForProject = %+v, want ID=zwrt Name=光猫更换与zwrt", created)
	}

	// Describe 对非 Git 目录新建的空间也必须命中并报告共享 global。
	desc := Describe(context.Background(), cl, workDir, "")
	if !desc.Hit || !desc.SharedGlobal || desc.ID != "zwrt" || desc.Space != "光猫更换与zwrt" || desc.IsGitRepo {
		t.Fatalf("Describe = %+v, want Hit & SharedGlobal & ID=zwrt", desc)
	}

	// 清空缓存后（模拟重启），Resolve 与 Env 仍应解析到新建空间 ID。
	Invalidate(workDir)
	if got := Resolve(context.Background(), cl, workDir, ""); got != "zwrt" {
		t.Fatalf("重启后 Resolve = %q, want zwrt", got)
	}
	if got := Env(workDir); !reflect.DeepEqual(got, []string{"NMEM_SPACE=zwrt"}) {
		t.Fatalf("重启后 Env = %v, want [NMEM_SPACE=zwrt]", got)
	}
}

func TestSpaceSlug(t *testing.T) {
	cases := map[string]string{
		"mcode":     "mcode",
		"New_Proj":  "new-proj",
		"foo@bar":   "foo-bar",
		"光猫更换与zwrt": "",
		"双卡开发版":     "",
		"---":       "",
	}
	for in, want := range cases {
		if got := spaceSlug(in); got != want {
			t.Errorf("spaceSlug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestClassifyScopeRule(t *testing.T) {
	cases := []struct {
		name        string
		projectPath string
		title       string
		content     string
		unitType    string
		wantScope   string
		wantDecided bool
	}{
		{
			name:        "repo path signals project",
			projectPath: "/repo/mcode",
			title:       "UI 样式规范",
			content:     "internal/ui 禁止使用 style.Dynamic。",
			unitType:    "preference",
			wantScope:   ScopeProject,
			wantDecided: true,
		},
		{
			name:        "project name signals project",
			projectPath: "/repo/mcode",
			title:       "mcode 日常检查",
			content:     "运行 check.sh --changed。",
			unitType:    "procedure",
			wantScope:   ScopeProject,
			wantDecided: true,
		},
		{
			name:        "pure preference signals global",
			projectPath: "/repo/mcode",
			title:       "回复简洁直接",
			content:     "先写结论再给细节，少用套话。",
			unitType:    "preference",
			wantScope:   ScopeGlobal,
			wantDecided: true,
		},
		{
			name:        "explicit global cue signals global",
			projectPath: "/repo/mcode",
			title:       "所有项目默认简体中文回复",
			content:     "标识符与命令保持原文。",
			unitType:    "fact",
			wantScope:   ScopeGlobal,
			wantDecided: true,
		},
		{
			name:        "ambiguous falls back undecided project",
			projectPath: "/repo/mcode",
			title:       "数据库迁移策略",
			content:     "先备份再执行增量变更。",
			unitType:    "decision",
			wantScope:   ScopeProject,
			wantDecided: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scope, _, decided := ClassifyScopeRule(tc.projectPath, tc.title, tc.content, tc.unitType)
			if scope != tc.wantScope || decided != tc.wantDecided {
				t.Fatalf("got (%q, %v), want (%q, %v)", scope, decided, tc.wantScope, tc.wantDecided)
			}
		})
	}
}
