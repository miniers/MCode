package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestMemoryAcceptRefreshesWorkingMemoryAndSearch 验证接受提议或忘掉记忆后会失效 Working Memory 缓存，
// 且接受提议在搜索关键字非空时会重跑检索。
func TestMemoryAcceptRefreshesWorkingMemoryAndSearch(t *testing.T) {
	t.Run("accept_resets_wm_and_reruns_search", func(t *testing.T) {
		fake := NewFakeClient()
		s, view := buildRoot(fake)
		t.Cleanup(s.close)

		fake.SetWorkingMemory("旧 Working Memory")
		fake.SetMemorySearchResults([]MemoryItem{{
			ID:       "mem-hit",
			Title:    "部署流程",
			Content:  "发版前先跑校验。",
			UnitType: "fact",
		}})

		tt, path := openMemoryPanel(t, fake, s, func(*ui.Context) { view() }, MemoryProposal{
			ID:       "mp-refresh",
			Title:    "新增部署约定",
			Content:  "验收前运行构建与 vet。",
			UnitType: "fact",
			Source:   "agent",
			Status:   "pending",
		})
		waitFor(t, tt, func() bool { return tt.HasText("新增部署约定") })

		// 先切到 Working Memory 加载一次，使 wmLoaded 为 true。
		s.switchMemoryTab(memoryTabWorking)
		waitFor(t, tt, func() bool {
			st := getMemoryPanelState(s)
			if st == nil {
				return false
			}
			memoryPanelMu.Lock()
			defer memoryPanelMu.Unlock()
			return st.wmLoaded && !st.wmLoading
		})

		// 设置非空查询词并切回待审页接受提议。
		s.editMemorySearchQuery("部署")
		s.switchMemoryTab(memoryTabPending)
		waitFor(t, tt, func() bool { return tt.HasText("接受并写入") })

		beforeSearchCalls := len(fake.MemorySearchCalls())
		if err := tt.Click("接受并写入"); err != nil {
			t.Fatalf("click 接受并写入 failed: %v", err)
		}

		waitFor(t, tt, func() bool {
			acceptCalls := fake.MemoryAcceptCalls()
			searchCalls := fake.MemorySearchCalls()
			st := getMemoryPanelState(s)
			if st == nil {
				return false
			}
			memoryPanelMu.Lock()
			wmLoaded := st.wmLoaded
			memoryPanelMu.Unlock()
			return len(acceptCalls) == 1 &&
				acceptCalls[0] == "mp-refresh" &&
				!wmLoaded &&
				len(searchCalls) > beforeSearchCalls &&
				searchCalls[len(searchCalls)-1] == [2]string{path, "部署"}
		})
	})

	t.Run("accept_on_working_tab_reloads_wm", func(t *testing.T) {
		fake := NewFakeClient()
		s, view := buildRoot(fake)
		t.Cleanup(s.close)

		fake.SetWorkingMemory("旧 Working Memory")
		tt, _ := openMemoryPanel(t, fake, s, func(*ui.Context) { view() }, MemoryProposal{
			ID:       "mp-wm-live",
			Title:    "立即刷新 WM",
			Content:  "当前停留在 Working Memory 页签。",
			UnitType: "fact",
			Source:   "agent",
			Status:   "pending",
		})
		waitFor(t, tt, func() bool { return tt.HasText("立即刷新 WM") })

		s.switchMemoryTab(memoryTabWorking)
		waitFor(t, tt, func() bool {
			st := getMemoryPanelState(s)
			if st == nil {
				return false
			}
			memoryPanelMu.Lock()
			defer memoryPanelMu.Unlock()
			return st.wmLoaded && st.wmText == "旧 Working Memory"
		})

		fake.SetWorkingMemory("新 Working Memory")
		s.acceptMemoryProposal("mp-wm-live")

		waitFor(t, tt, func() bool {
			st := getMemoryPanelState(s)
			if st == nil {
				return false
			}
			memoryPanelMu.Lock()
			defer memoryPanelMu.Unlock()
			return st.wmLoaded && !st.wmLoading && st.wmText == "新 Working Memory"
		})
	})

	t.Run("forget_resets_wm_loaded", func(t *testing.T) {
		fake := NewFakeClient()
		s, view := buildRoot(fake)
		t.Cleanup(s.close)

		fake.SetWorkingMemory("待失效 Working Memory")
		fake.SetMemoryListResults([]MemoryItem{{
			ID:       "mem-forget",
			Title:    "待删除记忆",
			Content:  "删除后应失效 WM 缓存。",
			UnitType: "fact",
		}})
		fake.SetMemoryForgetResult(true, nil)

		tt, _ := openMemoryPanel(t, fake, s, func(*ui.Context) { view() })
		s.switchMemoryTab(memoryTabWorking)
		waitFor(t, tt, func() bool {
			st := getMemoryPanelState(s)
			if st == nil {
				return false
			}
			memoryPanelMu.Lock()
			defer memoryPanelMu.Unlock()
			return st.wmLoaded && !st.wmLoading
		})

		s.switchMemoryTab(memoryTabSearch)
		waitFor(t, tt, func() bool { return tt.HasText("待删除记忆") })

		if err := tt.Click("忘掉记忆：待删除记忆"); err != nil {
			t.Fatalf("click 忘掉记忆 failed: %v", err)
		}
		waitFor(t, tt, func() bool { return tt.HasText("确认忘掉") })
		if err := tt.Click("忘掉记忆：待删除记忆"); err != nil {
			t.Fatalf("click 确认忘掉 failed: %v", err)
		}

		waitFor(t, tt, func() bool {
			forgetCalls := fake.MemoryForgetCalls()
			st := getMemoryPanelState(s)
			if st == nil {
				return false
			}
			memoryPanelMu.Lock()
			wmLoaded := st.wmLoaded
			memoryPanelMu.Unlock()
			return len(forgetCalls) == 1 && forgetCalls[0][1] == "mem-forget" && !wmLoaded
		})
	})
}
