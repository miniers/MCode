package mcodeui

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var updateUIRevBudget = flag.Bool("update-uirev-budget", false, "rewrite internal/ui/testdata/uirev_budget.txt from current counts")

var (
	uiRevTrackRe  = regexp.MustCompile(`\.track\(\)`)
	uiRevSignalRe = regexp.MustCompile(`rev\.signal\(\)`)
)

type uiRevBudgetEntry struct {
	File   string
	Actual int
	Budget int
}

func countUIRevUsages(src []byte) int {
	return len(uiRevTrackRe.FindAllIndex(src, -1)) + len(uiRevSignalRe.FindAllIndex(src, -1))
}

func parseUIRevBudget(data []byte) (map[string]int, error) {
	budget := make(map[string]int)
	for i, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("第 %d 行格式错误 %q，期望 `<次数> <文件名>`", i+1, line)
		}
		count, err := strconv.Atoi(fields[0])
		if err != nil || count < 0 {
			return nil, fmt.Errorf("第 %d 行次数无效 %q", i+1, fields[0])
		}
		name := fields[1]
		if _, dup := budget[name]; dup {
			return nil, fmt.Errorf("第 %d 行重复文件 %q", i+1, name)
		}
		budget[name] = count
	}
	return budget, nil
}

func formatUIRevBudget(counts map[string]int) []byte {
	names := make([]string, 0, len(counts))
	for name, count := range counts {
		if count > 0 {
			names = append(names, name)
		}
	}
	slices.Sort(names)

	var buf bytes.Buffer
	for _, name := range names {
		fmt.Fprintf(&buf, "%d %s\n", counts[name], name)
	}
	return buf.Bytes()
}

// compareUIRevBudget 纯函数比较实际统计与预算：
// 实际大于预算或未登记且次数>0 记为违规；实际小于预算记为可下调。
func compareUIRevBudget(actual, budget map[string]int) (violations, lowerable []uiRevBudgetEntry) {
	seen := make(map[string]struct{}, len(actual)+len(budget))
	names := make([]string, 0, len(actual)+len(budget))
	for name := range actual {
		seen[name] = struct{}{}
		names = append(names, name)
	}
	for name := range budget {
		if _, ok := seen[name]; !ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)

	for _, name := range names {
		got := actual[name]
		want, registered := budget[name]
		if !registered {
			if got > 0 {
				violations = append(violations, uiRevBudgetEntry{File: name, Actual: got, Budget: 0})
			}
			continue
		}
		if got > want {
			violations = append(violations, uiRevBudgetEntry{File: name, Actual: got, Budget: want})
		} else if got < want {
			lowerable = append(lowerable, uiRevBudgetEntry{File: name, Actual: got, Budget: want})
		}
	}
	return violations, lowerable
}

func TestUIRevBudget(t *testing.T) {
	actual := make(map[string]int)
	total := 0
	files := 0
	for _, pf := range uiProdFiles(t) {
		n := countUIRevUsages(pf.Src)
		if n > 0 {
			actual[pf.Name] = n
			total += n
			files++
		}
	}

	budgetPath := filepath.Join("testdata", "uirev_budget.txt")
	if *updateUIRevBudget {
		if err := os.MkdirAll(filepath.Dir(budgetPath), 0o755); err != nil {
			t.Fatalf("创建预算目录失败: %v", err)
		}
		if err := os.WriteFile(budgetPath, formatUIRevBudget(actual), 0o644); err != nil {
			t.Fatalf("写入预算文件失败: %v", err)
		}
	}

	data, err := os.ReadFile(budgetPath)
	if err != nil {
		t.Fatalf("读取预算文件 %s 失败: %v", budgetPath, err)
	}
	budget, err := parseUIRevBudget(data)
	if err != nil {
		t.Fatalf("解析预算文件 %s 失败: %v", budgetPath, err)
	}

	violations, lowerable := compareUIRevBudget(actual, budget)
	for _, v := range violations {
		t.Errorf("%s: 实际 .track()/rev.signal() 次数 %d 大于预算 %d；请改用原生 ui.Signal / ui.Memo 驱动 Style/Text 闭包、ui.Show、ui.For、ui.Dynamic，后台更新先取 ui.Current() 再用 c.Post 写信号", v.File, v.Actual, v.Budget)
	}
	for _, d := range lowerable {
		t.Logf("可下调 %s: actual=%d budget=%d", d.File, d.Actual, d.Budget)
	}
	t.Logf("uirev total=%d files=%d", total, files)
}

func TestUIRevBudgetCompare(t *testing.T) {
	tests := []struct {
		name           string
		actual         map[string]int
		budget         map[string]int
		wantViolations []uiRevBudgetEntry
		wantLowerable  []uiRevBudgetEntry
	}{
		{
			name:   "超预算失败",
			actual: map[string]int{"a.go": 5, "b.go": 2},
			budget: map[string]int{"a.go": 3, "b.go": 2},
			wantViolations: []uiRevBudgetEntry{
				{File: "a.go", Actual: 5, Budget: 3},
			},
		},
		{
			name:   "未登记失败",
			actual: map[string]int{"new.go": 2, "zero.go": 0},
			budget: map[string]int{},
			wantViolations: []uiRevBudgetEntry{
				{File: "new.go", Actual: 2, Budget: 0},
			},
		},
		{
			name:   "低于预算通过",
			actual: map[string]int{"a.go": 1, "b.go": 0},
			budget: map[string]int{"a.go": 4, "b.go": 2, "deleted.go": 3},
			wantLowerable: []uiRevBudgetEntry{
				{File: "a.go", Actual: 1, Budget: 4},
				{File: "b.go", Actual: 0, Budget: 2},
				{File: "deleted.go", Actual: 0, Budget: 3},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			violations, lowerable := compareUIRevBudget(tc.actual, tc.budget)
			if !slices.Equal(violations, tc.wantViolations) {
				t.Fatalf("violations = %+v, want %+v", violations, tc.wantViolations)
			}
			if !slices.Equal(lowerable, tc.wantLowerable) {
				t.Fatalf("lowerable = %+v, want %+v", lowerable, tc.wantLowerable)
			}
		})
	}
}
