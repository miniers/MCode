package mcodeui

import (
	"context"
	"sync"

	"github.com/egoist/mygo/ui"

	"mcode/internal/config"
	"mcode/internal/git"
)

var (
	kanbanMu     sync.Mutex
	kanbanStates = make(map[*chatState]*kanbanState)

	kanbanModalMu     sync.Mutex
	kanbanModalStates = make(map[*chatState]*kanbanModalState)
)

// kanbanModalState 是「任务与看板」大弹窗的本地状态，按会话保存，不使用包级开关。
type kanbanModalState struct {
	open           bool
	pickerMenuOpen bool
	pickerList     searchListState
}

func getKanbanModalState(s *chatState) *kanbanModalState {
	if s == nil {
		return nil
	}
	kanbanModalMu.Lock()
	defer kanbanModalMu.Unlock()
	st, ok := kanbanModalStates[s]
	if !ok {
		st = &kanbanModalState{}
		kanbanModalStates[s] = st
	}
	return st
}

// setKanbanPickerMenuOpen 设置「新建任务/目标」弹窗内项目下拉的展开状态（与头部菜单独立）。
func setKanbanPickerMenuOpen(s *chatState, open bool) {
	st := getKanbanModalState(s)
	if st == nil {
		return
	}
	kanbanModalMu.Lock()
	st.pickerMenuOpen = open
	kanbanModalMu.Unlock()
	if open {
		st.pickerList.reset()
	}
	s.invalidateKanban()
}

type kanbanState struct {
	uiRevision    uint64
	uiSignal      *ui.Signal[uint64]
	listScroll    *ui.ScrollState
	columnsScroll *ui.ScrollState
	columnScroll  map[string]*ui.ScrollState
	projectID     string
	scopeID       string
	initialized   bool
	loading       bool
	err           string
	board         KanbanBoard
	conflict      bool
	watchStop     func()
	loadID        int
	watchID       int
	watchLoading  bool
	watchPending  bool
	loadingScope  string
	taskBusy      map[string]bool
	goalBusy      map[string]string
	// viewMode 保存任务的展示方式，destination 独立保存窗口目的。
	viewMode                string
	viewFilter              string
	originFilter            string
	doneExpanded            bool
	detailWidth             float32
	persistTasksDetailWidth bool
	destination             string
	automationSearch        string
	goalID                  string
	newMenuOpen             bool
	goalDetailOpen          bool
	goalDetailScroll        *ui.ScrollState
	detailGoalID            string
	detailMoreOpen          bool
	detailDeleteOpen        bool
	detailCancelOpen        bool
	detailEditField         string
	detailEditTaskID        string
	detailEditTitle         string
	detailEditNotes         string
	detailEditOrigTitle     string
	detailEditOrigNotes     string
	detailEditHadFocus      bool
	// overview 为 true 时内容区显示「全部项目」概览。
	overview bool
	// searchText 按标题与备注过滤任务，看板与列表视图共用。
	searchText string

	// 待办列底部快速添加草稿
	quickAddOpen bool
	quickAddText string

	// 进行中 / 卡死卡片的行为菜单与删除、中断、取消目标确认
	rescueMenuTaskID string
	deleteTaskID     string
	interruptTaskID  string
	interruptTarget  string
	cancelGoalID     string

	// 新建任务草稿
	showNewTask      bool
	newTaskTitle     string
	newTaskNotes     string
	newTaskProjectID string
	newTaskBusy      bool
	newTaskErr       string
	newTaskVersion   int

	// 新建目标草稿
	showNewGoal      bool
	newGoalPrompt    string
	newGoalProjectID string
	newGoalBusy      bool
	newGoalErr       string
	newGoalVersion   int
	quickAddBusy     bool

	// 目标重新规划草稿
	replanGoalID   string
	replanFeedback string

	// 目标规划审查弹窗
	planReviewGoalID     string
	planReviewReplanOpen bool
	planReviewFeedback   string
	planReviewSeen       map[string]bool

	// 目标产物弹窗
	outputsGoalID string

	// 任务移动菜单状态与审查反馈
	moveMenuTaskID string
	reviewTaskID   string
	reviewFeedback string

	// 详情浮窗状态
	detailTaskID        string
	detailDecisionID    string
	detailFocusReturnID string
	detailThreadID      string
	detailRevision      int
	detailLoading       bool
	detailErr           string
	detailMessages      []Message
	detailReview        *changeReviewState
	detailFiles         []git.FileDiff
	detailDiffErr       string
	detailDiffTruncated bool
	detailLoadID        int
	detailFeedback      string
	detailConflict      bool
	detailTab           string
	detailCancel        context.CancelFunc
	detailLogLoaded     bool
	detailDiffLoaded    bool
}

// kanbanStateSignal 返回看板专用的 UI 修订信号。
func kanbanStateSignal(s *chatState) *ui.Signal[uint64] {
	ks := getKanbanState(s)
	kanbanMu.Lock()
	defer kanbanMu.Unlock()
	if ks.uiSignal == nil {
		ks.uiSignal = ui.NewSignal(ks.uiRevision)
	}
	return ks.uiSignal
}

// invalidateKanban 发布看板变化，并保留其他依赖全局修订号的界面刷新。
func (s *chatState) invalidateKanban() {
	if s == nil {
		return
	}
	ks := getKanbanState(s)
	kanbanMu.Lock()
	ks.uiRevision++
	revision, signal := ks.uiRevision, ks.uiSignal
	kanbanMu.Unlock()
	s.invalidate()
	publishStewardState(s)
	if signal == nil {
		return
	}
	postFileManagerUI(s, nil, func() {
		kanbanMu.Lock()
		current := ks.uiRevision == revision && ks.uiSignal == signal
		kanbanMu.Unlock()
		if current {
			signal.Set(revision)
		}
	})
}

func kanbanTaskBusy(ks *kanbanState, taskID string) bool {
	kanbanMu.Lock()
	defer kanbanMu.Unlock()
	return ks != nil && ks.taskBusy[taskID]
}

func beginKanbanTask(ks *kanbanState, taskID string) bool {
	kanbanMu.Lock()
	defer kanbanMu.Unlock()
	if ks.taskBusy[taskID] {
		return false
	}
	if ks.taskBusy == nil {
		ks.taskBusy = make(map[string]bool)
	}
	ks.taskBusy[taskID] = true
	return true
}

func endKanbanTask(ks *kanbanState, taskID string) {
	kanbanMu.Lock()
	delete(ks.taskBusy, taskID)
	kanbanMu.Unlock()
}

func kanbanGoalBusy(ks *kanbanState, goalID string) string {
	kanbanMu.Lock()
	defer kanbanMu.Unlock()
	return ks.goalBusy[goalID]
}

func beginKanbanGoal(ks *kanbanState, goalID, action string) bool {
	kanbanMu.Lock()
	defer kanbanMu.Unlock()
	if ks.goalBusy[goalID] != "" {
		return false
	}
	if ks.goalBusy == nil {
		ks.goalBusy = make(map[string]string)
	}
	ks.goalBusy[goalID] = action
	return true
}

func endKanbanGoal(ks *kanbanState, goalID string) {
	kanbanMu.Lock()
	delete(ks.goalBusy, goalID)
	kanbanMu.Unlock()
}

func getKanbanState(s *chatState) *kanbanState {
	if s == nil {
		return nil
	}
	kanbanMu.Lock()
	defer kanbanMu.Unlock()
	st, ok := kanbanStates[s]
	if !ok {
		st = &kanbanState{
			listScroll:       ui.NewScrollState(),
			columnsScroll:    ui.NewScrollState(),
			goalDetailScroll: ui.NewScrollState(),
		}
		kanbanStates[s] = st
	}
	return st
}

func (ks *kanbanState) listScrollState() *ui.ScrollState {
	kanbanMu.Lock()
	if ks.listScroll == nil {
		ks.listScroll = ui.NewScrollState()
	}
	scroll := ks.listScroll
	kanbanMu.Unlock()
	return scroll
}

func (ks *kanbanState) columnsScrollState() *ui.ScrollState {
	kanbanMu.Lock()
	if ks.columnsScroll == nil {
		ks.columnsScroll = ui.NewScrollState()
	}
	scroll := ks.columnsScroll
	kanbanMu.Unlock()
	return scroll
}

func (ks *kanbanState) goalDetailScrollState() *ui.ScrollState {
	kanbanMu.Lock()
	if ks.goalDetailScroll == nil {
		ks.goalDetailScroll = ui.NewScrollState()
	}
	scroll := ks.goalDetailScroll
	kanbanMu.Unlock()
	return scroll
}

// kanbanConfiguredDefaultView 返回配置中的默认视图，未知值回退到看板。
func kanbanConfiguredDefaultView(s *chatState) string {
	if st := getChatSettings(s); st != nil {
		st.mu.Lock()
		view := st.cfg.Workbench.KanbanDefaultView
		st.mu.Unlock()
		if view == config.KanbanViewList {
			return config.KanbanViewList
		}
	}
	return config.KanbanViewKanban
}

// kanbanModalOpen 报告指定会话的看板弹窗是否打开（由工作区视图 tasks 驱动）。
func kanbanModalOpen(s *chatState) bool {
	if s == nil {
		return false
	}
	ws := getWorkspaceState(s)
	if ws == nil {
		return false
	}
	workspaceMu.Lock()
	view := ws.view
	workspaceMu.Unlock()
	return view == "tasks"
}
