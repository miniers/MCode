package scripts_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"mcode/internal/store"
	"mcode/internal/swarm"
)

var (
	seedBinOnce sync.Once
	seedBinPath string
	seedBinDir  string
	seedBinErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if seedBinDir != "" {
		_ = os.RemoveAll(seedBinDir)
	}
	os.Exit(code)
}

func prebuiltSeedBin(t *testing.T) string {
	t.Helper()
	seedBinOnce.Do(func() {
		dir, err := os.MkdirTemp("", "mcode-ui-dev-seed-")
		if err != nil {
			seedBinErr = err
			return
		}
		seedBinDir = dir
		binName := "ui_dev_seed"
		if runtime.GOOS == "windows" {
			binName += ".exe"
		}
		bin := filepath.Join(dir, binName)
		cmd := exec.Command("go", "build", "-o", bin, "./ui_dev_seed")
		if out, err := cmd.CombinedOutput(); err != nil {
			seedBinErr = fmt.Errorf("编译 ui_dev_seed 失败: %v\n%s", err, out)
			return
		}
		seedBinPath = bin
	})
	if seedBinErr != nil {
		t.Fatal(seedBinErr)
	}
	return seedBinPath
}

func TestAutomationPluginOnlyInSandboxBuild(t *testing.T) {
	t.Parallel()
	const plugin = "github.com/egoist/mygo/plugins/automation"
	// 正式构建也显式传 -tags=，避免环境里的 GOFLAGS（沙箱内会设置）影响结果。
	for tags, want := range map[string]bool{"": false, "mcode_automation": true} {
		cmd := exec.Command("go", "list", "-tags="+tags, "-deps", "./cmd/mcode")
		cmd.Dir = ".."
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go list -tags=%q 失败: %v", tags, err)
		}
		if got := slices.Contains(strings.Fields(string(out)), plugin); got != want {
			t.Errorf("-tags=%q 时依赖含 %s = %v，期望 %v", tags, plugin, got, want)
		}
	}
}

func TestUISandboxSeedIsIdle(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("ui_dev_sandbox.sh 是 macOS/Linux 的 bash 脚本")
	}
	dir := t.TempDir()
	cmd := exec.Command("bash", "ui_dev_sandbox.sh", "--seed-only")
	cmd.Env = append(os.Environ(), "MCODE_UI_SANDBOX_DIR="+dir, "MCODE_UI_DEV_SEED_BIN="+prebuiltSeedBin(t))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("灌数据失败: %v\n%s", err, out)
	}
	ctx := context.Background()
	db, err := store.Open(filepath.Join(dir, "mcode.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	turns, err := db.ListUnfinishedTurns(ctx)
	if err != nil || len(turns) != 0 {
		t.Fatalf("存在未完成轮次: %v, %v", turns, err)
	}
	orphans, err := db.ListOrphanRunningToolMessages(ctx, nil)
	if err != nil || len(orphans) != 0 {
		t.Fatalf("存在运行中的工具消息: %v, %v", orphans, err)
	}
	threads, err := db.ListThreads(ctx, "ui-demo", true)
	if err != nil || len(threads) == 0 {
		t.Fatalf("读取演示会话失败: %v, %v", threads, err)
	}
	for _, thread := range threads {
		if thread.LastStatus == "running" || thread.LastStatus == "starting" {
			t.Errorf("会话 %s 状态为 %s", thread.ID, thread.LastStatus)
		}
		followUps, err := db.ListFollowUps(ctx, thread.ID)
		if err != nil || len(followUps) != 0 {
			t.Errorf("会话 %s 存在排队消息: %v, %v", thread.ID, followUps, err)
		}
	}
	leads, err := db.ListSwarmLeads(ctx)
	if err != nil || len(leads) == 0 {
		t.Fatalf("读取主会话失败: %v, %v", leads, err)
	}
	for _, lead := range leads {
		var queue []json.RawMessage
		if err := json.Unmarshal([]byte(lead.QueueJSON), &queue); err != nil || len(queue) != 0 {
			t.Errorf("主会话 %s 存在排队任务: %v, %v", lead.LeadThreadID, queue, err)
		}
		var bees []swarm.Bee
		if err := json.Unmarshal([]byte(lead.BeesJSON), &bees); err != nil || len(bees) == 0 {
			t.Fatalf("读取子代理失败: %v, %v", bees, err)
		}
		for _, bee := range bees {
			if bee.Status != swarm.StatusCompleted || !bee.Reported || bee.Interrupted || bee.PendingMerge || bee.ReviewState != "" || bee.ReviewStage != "" || (bee.Merged && !bee.Delivered) {
				t.Errorf("子代理 %s 未处于安全的完成状态: %+v", bee.ThreadID, bee)
			}
		}
	}
}

func TestUISandboxShowcaseSeed(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("ui_dev_sandbox.sh 是 macOS/Linux 的 bash 脚本")
	}
	dir := t.TempDir()
	seedBin := prebuiltSeedBin(t)
	for i := 0; i < 2; i++ {
		cmd := exec.Command("bash", "ui_dev_sandbox.sh", "--showcase", "--seed-only")
		cmd.Env = append(os.Environ(), "MCODE_UI_SANDBOX_DIR="+dir, "MCODE_UI_DEV_SEED_BIN="+seedBin)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("第 %d 次灌展示数据失败: %v\n%s", i+1, err, out)
		}
	}
	ctx := context.Background()
	db, err := store.Open(filepath.Join(dir, "mcode.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	projects, err := db.ListProjects(ctx)
	if err != nil || len(projects) != 3 {
		t.Fatalf("项目数=%d，错误=%v", len(projects), err)
	}
	const (
		orbitProjectID  = "7b0c2e1a-4f3d-4c8e-9a51-000000000001"
		lumenProjectID  = "7b0c2e1a-4f3d-4c8e-9a51-000000000002"
		pocketProjectID = "7b0c2e1a-4f3d-4c8e-9a51-000000000003"
		paginationID    = "7b0c2e1a-4f3d-4c8e-9a51-000000000011"
		swarmID         = "7b0c2e1a-4f3d-4c8e-9a51-000000000012"
		birchThreadID   = "7b0c2e1a-4f3d-4c8e-9a51-000000000042"
	)
	uuidPattern := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	projectIDs := map[string]bool{orbitProjectID: true, lumenProjectID: true, pocketProjectID: true}
	for _, project := range projects {
		if !uuidPattern.MatchString(project.ID) || !projectIDs[project.ID] {
			t.Errorf("项目 ID 不是预期 UUID: %s", project.ID)
		}
	}
	messages, _, err := db.ListMessages(ctx, paginationID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var hasUser, hasAssistant, hasTool, hasCode, hasEdit bool
	for _, msg := range messages {
		switch msg.Role {
		case "user":
			hasUser = true
		case "assistant":
			hasAssistant = true
			hasCode = hasCode || strings.Contains(msg.Text, "```go")
		case "tool":
			hasTool = true
			hasEdit = hasEdit || msg.ToolName != nil && *msg.ToolName == "Edit"
		}
	}
	if !hasUser || !hasAssistant || !hasTool || !hasCode || !hasEdit {
		t.Fatalf("主角线程消息不完整: user=%v assistant=%v tool=%v code=%v edit=%v", hasUser, hasAssistant, hasTool, hasCode, hasEdit)
	}
	leads, err := db.ListSwarmLeads(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var foundLead bool
	for _, lead := range leads {
		if lead.LeadThreadID != swarmID {
			continue
		}
		foundLead = true
		var bees []swarm.Bee
		if err := json.Unmarshal([]byte(lead.BeesJSON), &bees); err != nil {
			t.Fatal(err)
		}
		if len(bees) < 3 {
			t.Fatalf("子代理不足: %d", len(bees))
		}
		for _, bee := range bees {
			if bee.Status != swarm.StatusCompleted || !bee.Reported {
				t.Errorf("子代理未完成汇报: %+v", bee)
			}
			if !uuidPattern.MatchString(bee.ThreadID) || !uuidPattern.MatchString(bee.ProjectID) {
				t.Errorf("子代理 ID 不是 UUID: %+v", bee)
			}
		}
		for i, name := range []string{"Aspen", "Birch", "Cedar"} {
			if bees[i].Name != name {
				t.Errorf("子代理 %d 名称=%q，期望=%q", i+1, bees[i].Name, name)
			}
		}
		for _, bee := range bees {
			usages, err := db.ListTurnUsage(ctx, bee.ThreadID)
			if err != nil {
				t.Fatal(err)
			}
			var tokens int64
			for _, u := range usages {
				tokens += u.InputTokens + u.OutputTokens
			}
			if tokens <= 0 {
				t.Errorf("子代理 %s 缺少累计 token 用量", bee.Name)
			}
		}
	}
	if !foundLead {
		t.Fatal("缺少编排主线程记录")
	}
	birchMessages, _, err := db.ListMessages(ctx, birchThreadID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	birchToolCount := 0
	birchHasEdit := false
	for _, msg := range birchMessages {
		if msg.Role != "tool" {
			continue
		}
		birchToolCount++
		birchHasEdit = birchHasEdit || msg.ToolName != nil && *msg.ToolName == "Edit"
	}
	if birchToolCount < 3 || !birchHasEdit {
		t.Fatalf("Birch 子线程工具消息不完整: count=%d edit=%v", birchToolCount, birchHasEdit)
	}
	if value, ok, err := db.GetSetting(ctx, "demo_seeded"); err != nil || !ok || value != "1" {
		t.Fatalf("demo_seeded 设置异常: value=%q, ok=%v, err=%v", value, ok, err)
	}
	hits, err := db.SearchMessages(ctx, "分页", 100)
	if err != nil {
		t.Fatal(err)
	}
	threadsWithPagination := map[string]bool{}
	for _, hit := range hits {
		threadsWithPagination[hit.ThreadID] = true
	}
	if len(threadsWithPagination) < 3 {
		t.Fatalf("分页消息分布在线程数=%d", len(threadsWithPagination))
	}
	var cfg struct {
		Remote struct {
			Enabled bool   `json:"enabled"`
			Listen  string `json:"listen"`
		} `json:"remote"`
	}
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if !cfg.Remote.Enabled || cfg.Remote.Listen != "127.0.0.1:43117" {
		t.Fatalf("remote 配置异常: %+v", cfg.Remote)
	}
	turns, err := db.ListUnfinishedTurns(ctx)
	if err != nil || len(turns) != 0 {
		t.Fatalf("存在未完成轮次: %v, %v", turns, err)
	}
	orphans, err := db.ListOrphanRunningToolMessages(ctx, nil)
	if err != nil || len(orphans) != 0 {
		t.Fatalf("存在运行中的工具消息: %v, %v", orphans, err)
	}
	for _, projectID := range []string{orbitProjectID, lumenProjectID, pocketProjectID} {
		threads, err := db.ListThreads(ctx, projectID, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, thread := range threads {
			if !uuidPattern.MatchString(thread.ID) || !uuidPattern.MatchString(thread.ProjectID) || (thread.ParentThreadID != "" && !uuidPattern.MatchString(thread.ParentThreadID)) {
				t.Errorf("线程 ID 不是 UUID: %+v", thread)
			}
			if thread.LastStatus == "running" || thread.LastStatus == "starting" {
				t.Errorf("线程 %s 状态为 %s", thread.ID, thread.LastStatus)
			}
			followUps, err := db.ListFollowUps(ctx, thread.ID)
			if err != nil || len(followUps) != 0 {
				t.Errorf("线程 %s 有排队消息: %v, %v", thread.ID, followUps, err)
			}
		}
	}
}

func TestUISandboxShowcaseTheme(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("ui_dev_sandbox.sh 是 macOS/Linux 的 bash 脚本")
	}
	seedBin := prebuiltSeedBin(t)
	dir := t.TempDir()
	cmd := exec.Command("bash", "ui_dev_sandbox.sh", "--showcase", "--theme", "light", "--seed-only")
	cmd.Env = append(os.Environ(), "MCODE_UI_SANDBOX_DIR="+dir, "MCODE_UI_DEV_SEED_BIN="+seedBin)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("灌数据失败: %v\n%s", err, out)
	}
	var cfg struct {
		Appearance struct {
			Theme string `json:"theme"`
		} `json:"appearance"`
	}
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Appearance.Theme != "light" {
		t.Fatalf("主题=%q，期望 light", cfg.Appearance.Theme)
	}
	cmd = exec.Command("bash", "ui_dev_sandbox.sh", "--theme", "bogus", "--seed-only")
	cmd.Env = append(os.Environ(), "MCODE_UI_SANDBOX_DIR="+t.TempDir(), "MCODE_UI_DEV_SEED_BIN="+seedBin)
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("非法主题应失败: %s", out)
	}
}

func TestUISandboxAllowsSystemTemp(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows 没有 /tmp")
	}
	dir, err := os.MkdirTemp("/tmp", "mcode-ui-sandbox-test.")
	if err != nil {
		t.Fatalf("创建 /tmp 目录失败: %v", err)
	}
	defer os.RemoveAll(dir)
	cmd := exec.Command("bash", "ui_dev_sandbox.sh", "--seed-only")
	cmd.Env = append(os.Environ(), "MCODE_UI_SANDBOX_DIR="+dir, "MCODE_UI_DEV_SEED_BIN="+prebuiltSeedBin(t))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("在 /tmp 下灌数据失败: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "mcode.db")); err != nil {
		t.Fatalf("缺少数据库: %v", err)
	}
}

func TestUISandboxRejectsUnknownArgument(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("ui_dev_sandbox.sh 是 macOS/Linux 的 bash 脚本")
	}
	cmd := exec.Command("bash", "ui_dev_sandbox.sh", "--unknown")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("未知参数应失败: %s", out)
	}
	if !strings.Contains(string(out), "--background") {
		t.Fatalf("usage 缺少 --background: %s", out)
	}
}

func TestUISandboxBackgroundFlag(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("ui_dev_sandbox.sh 是 macOS/Linux 的 bash 脚本")
	}
	seedBin := prebuiltSeedBin(t)
	dir := t.TempDir()
	cmd := exec.Command("bash", "ui_dev_sandbox.sh", "--background", "--seed-only")
	cmd.Env = append(os.Environ(), "MCODE_UI_SANDBOX_DIR="+dir, "MCODE_UI_DEV_SEED_BIN="+seedBin)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("--background 参数解析失败: %v\n%s", err, out)
	}
	cmd = exec.Command("bash", "ui_dev_sandbox.sh", "--background", "--background", "--seed-only")
	cmd.Env = append(os.Environ(), "MCODE_UI_SANDBOX_DIR="+t.TempDir(), "MCODE_UI_DEV_SEED_BIN="+seedBin)
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("重复 --background 应失败: %s", out)
	}
}

func TestUISandbox(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("ui_dev_sandbox.sh 是 macOS/Linux 的 bash 脚本")
	}
	seedBin := prebuiltSeedBin(t)
	script, err := filepath.Abs("ui_dev_sandbox.sh")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("bash", "-n", script).CombinedOutput(); err != nil {
		t.Fatalf("语法检查失败: %v\n%s", err, out)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	// 用户主目录可能本身就在临时目录内（例如隔离测试环境），因此用临时目录的父目录
	// 构造一个确实位于临时目录之外的路径。macOS 的 TMPDIR 带尾斜杠，需先 Clean，
	// 否则 filepath.Dir 只会去掉末尾的空段。
	outside := filepath.Join(filepath.Dir(filepath.Clean(os.TempDir())), "mcode-ui-sandbox-test-not-created")
	for _, dir := range []string{filepath.Join(home, ".mcode"), outside} {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			before, statErr := os.Stat(dir)
			cmd := exec.Command("bash", script, "--seed-only")
			cmd.Env = append(os.Environ(), "MCODE_UI_SANDBOX_DIR="+dir, "MCODE_UI_DEV_SEED_BIN="+seedBin)
			if out, err := cmd.CombinedOutput(); err == nil {
				t.Fatalf("应拒绝目录 %s: %s", dir, out)
			}
			after, afterErr := os.Stat(dir)
			if os.IsNotExist(statErr) && !os.IsNotExist(afterErr) {
				t.Fatalf("意外创建目录 %s", dir)
			}
			if statErr == nil && (afterErr != nil || !before.ModTime().Equal(after.ModTime())) {
				t.Fatalf("目录发生改变: %s", dir)
			}
		})
	}
	dir := t.TempDir()
	cmd := exec.Command("bash", script, "--seed-only")
	cmd.Env = append(os.Environ(), "MCODE_UI_SANDBOX_DIR="+dir, "MCODE_UI_DEV_SEED_BIN="+seedBin)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("灌数据失败: %v", err)
	}
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(out)) != want {
		t.Fatalf("输出目录 = %q，期望 %q", out, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "mcode.db")); err != nil {
		t.Fatalf("缺少数据库: %v", err)
	}

	cmd = exec.Command(seedBin, "-data", outside)
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("种子程序应拒绝非临时目录: %s", out)
	}
}

func TestUIDevSandboxReusesPrebuiltSeed(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("ui_dev_sandbox.sh 是 macOS/Linux 的 bash 脚本")
	}
	tmp := t.TempDir()
	binDir := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	goLog := filepath.Join(tmp, "go.log")
	fakeGo := filepath.Join(binDir, "go")
	if err := os.WriteFile(fakeGo, []byte("#!/bin/bash\nprintf '%s\\n' \"$*\" >> \"$TEST_GO_LOG\"\nexit 99\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	argsLog := filepath.Join(tmp, "seed.args")
	fakeSeed := filepath.Join(tmp, "fake-seed")
	if err := os.WriteFile(fakeSeed, []byte("#!/bin/bash\nprintf '%s\\n' \"$*\" > \"$TEST_SEED_ARGS\"\nprintf '%s\\n' \"$TEST_SEED_OUT\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	sandboxDir := filepath.Join(tmp, "sandbox")
	cmd := exec.Command("bash", "ui_dev_sandbox.sh", "--showcase", "--theme", "light", "--seed-only")
	cmd.Env = append(os.Environ(),
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"MCODE_UI_SANDBOX_DIR="+sandboxDir,
		"MCODE_UI_DEV_SEED_BIN="+fakeSeed,
		"TEST_GO_LOG="+goLog,
		"TEST_SEED_ARGS="+argsLog,
		"TEST_SEED_OUT="+sandboxDir,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("使用预编译二进制应当成功且不回退 go run: %v\n%s", err, out)
	}
	if strings.TrimSpace(string(out)) != sandboxDir {
		t.Fatalf("输出目录 = %q，期望 %q", out, sandboxDir)
	}
	if _, err := os.Stat(goLog); !os.IsNotExist(err) {
		data, _ := os.ReadFile(goLog)
		t.Fatalf("不应调用 go run，但收到调用:\n%s", data)
	}
	gotArgs, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatal(err)
	}
	wantArgs := "-data " + sandboxDir + " -showcase -theme light"
	if strings.TrimSpace(string(gotArgs)) != wantArgs {
		t.Fatalf("种子参数 = %q，期望 %q", strings.TrimSpace(string(gotArgs)), wantArgs)
	}
}
