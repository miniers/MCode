package mcodeui

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
	"mcode/internal/locale"
)

type gitPRBranchClient interface {
	GitPRForBranch(context.Context, string) (*git.PRSummary, error)
}

var (
	chatHeaderMu     sync.Mutex
	chatHeaderStates = make(map[*chatState]*chatHeaderState)
)

// chatHeaderState 维护会话头部的标题编辑与 Git 胶囊状态，按 chatState 附加（同 diffPanelState）。
// editTitle、titleMenuOpen、branchMenuOpen、commitMenuOpen、openInMenuOpen、
// scriptsMenuOpen、auxMenuOpen、moreSubmenu 绑定在控件上，只在 UI 线程读写；
// 后台 goroutine 通过 closeMenus 请求下一帧关闭弹层，其余字段受 chatHeaderMu 保护。
// 提交、新建分支、切换分支与创建合并请求的输入表单在独立窗口里完成（见 git_form_windows_ui.go）。
type chatHeaderState struct {
	// 标题内联编辑
	editing      bool
	editThreadID string
	editOrig     string
	editTitle    string
	editHadFocus bool
	renameBusy   bool

	// Git 状态缓存（按 threadID），出错或不是 Git 仓库时没有条目
	gitThreadID   string
	gitGeneration uint64
	git           map[string]GitState
	gitSeq        map[string]uint64
	pr            map[string]*git.PRSummary
	notGitRepo    map[string]bool
	initBusy      map[string]bool

	titleMenuOpen   bool
	branchMenuOpen  bool
	commitMenuOpen  bool
	initConfirmOpen bool
	closeMenus      bool

	// 标题栏项目动作
	openInMenuOpen  bool
	scriptsMenuOpen bool
	auxMenuOpen     bool
	moreSubmenu     string

	// 脚本缓存（按 threadID），出错或没有脚本时没有条目
	scripts    map[string][]Script
	scriptsSeq map[string]uint64
	// 脚本拉取失败后的退避：连续失败次数与下次允许自动重试的时间。
	// 拉取失败时列表不缓存，渲染路径每帧都会补拉，没有退避就会变成按帧重试的自激循环。
	scriptsFailures map[string]int
	scriptsRetryAt  map[string]time.Time

	// 人设缓存（按 provider|model）：空列表也算已加载，避免渲染路径每帧重复拉取；
	// 失败不缓存，与脚本一样按退避控制自动重试。
	personas         map[string][]MagpiePersona
	personasLoaded   map[string]bool
	personasLoading  map[string]bool
	personasFailures map[string]int
	personasRetryAt  map[string]time.Time

	pushBusy    bool // 「推送并建 PR/MR」进行中
	pushConfirm bool // 「推送并建 PR/MR」二次确认区是否展开
}

func getChatHeaderState(s *chatState) *chatHeaderState {
	chatHeaderMu.Lock()
	defer chatHeaderMu.Unlock()
	st, ok := chatHeaderStates[s]
	if !ok {
		st = &chatHeaderState{
			git:              make(map[string]GitState),
			gitSeq:           make(map[string]uint64),
			pr:               make(map[string]*git.PRSummary),
			notGitRepo:       make(map[string]bool),
			initBusy:         make(map[string]bool),
			scripts:          make(map[string][]Script),
			scriptsSeq:       make(map[string]uint64),
			scriptsFailures:  make(map[string]int),
			scriptsRetryAt:   make(map[string]time.Time),
			personas:         make(map[string][]MagpiePersona),
			personasLoaded:   make(map[string]bool),
			personasLoading:  make(map[string]bool),
			personasFailures: make(map[string]int),
			personasRetryAt:  make(map[string]time.Time),
		}
		chatHeaderStates[s] = st
	}
	return st
}

// releaseChatHeaderState 在窗口关闭时丢弃该会话的头部状态，避免包级 map 只增不删。
func releaseChatHeaderState(s *chatState) {
	chatHeaderMu.Lock()
	defer chatHeaderMu.Unlock()
	delete(chatHeaderStates, s)
}

// syncMuBoolSignal 在保留互斥锁保护的旧 bool 字段兼容外部调用方的同时，提供双向同步的 mygo 1.0 信号。
func syncMuBoolSignal(s *chatState, mu *sync.Mutex, field *bool) *ui.Signal[bool] {
	read := func() bool {
		mu.Lock()
		v := *field
		mu.Unlock()
		return v
	}
	sig := ui.NewSignal(read())
	ui.Watch(func() bool {
		if s != nil {
			s.track()
		}
		return read()
	}, func(cur, _ bool) {
		if cur != sig.Peek() {
			sig.Set(cur)
		}
	})
	ui.Effect(func() {
		cur := sig.Get()
		mu.Lock()
		changed := *field != cur
		if changed {
			*field = cur
		}
		mu.Unlock()
		if changed && s != nil {
			s.invalidate()
		}
	})
	return sig
}

// renderChatHeaderTitle 渲染可拖动的会话标题；右键重命名后，回车或失焦提交，Esc 取消。
func renderChatHeaderTitle(s *chatState, th Thread) {
	c := ui.Current()
	hs := getChatHeaderState(s)

	ui.Effect(func() {
		if s != nil {
			s.track()
		}
		chatHeaderMu.Lock()
		switched := hs.editing && hs.editThreadID != th.ID
		chatHeaderMu.Unlock()
		if switched {
			s.commitHeaderTitle(hs)
		}
	})

	isEditing := func() bool {
		if s != nil {
			s.track()
		}
		chatHeaderMu.Lock()
		editing := hs.editing && hs.editThreadID == th.ID
		chatHeaderMu.Unlock()
		return editing
	}

	ui.Show(isEditing, func() {
		chatHeaderMu.Lock()
		curTitle := hs.editTitle
		chatHeaderMu.Unlock()
		editTitleSig := ui.NewSignal(curTitle)
		ui.WatchFunc(func() string {
			if s != nil {
				s.track()
			}
			chatHeaderMu.Lock()
			v := hs.editTitle
			chatHeaderMu.Unlock()
			return v
		}, func(v, _ string) {
			if v != editTitleSig.Peek() {
				editTitleSig.Set(v)
			}
		}, nil)
		ui.Effect(func() {
			v := editTitleSig.Get()
			chatHeaderMu.Lock()
			if hs.editTitle != v {
				hs.editTitle = v
			}
			chatHeaderMu.Unlock()
		})

		var ti *ui.TextInputElement
		ti = ui.TextInput(editTitleSig).
			Placeholder(locale.T("cmpHeaderChatTitlePlaceholder")).
			OnTextKey(func(k ui.TextKey) bool {
				if s != nil && s.isComposing {
					return false
				}
				if k.Key == ui.KeyEnter && k.Mods == 0 {
					chatHeaderMu.Lock()
					hs.editTitle = k.Text()
					chatHeaderMu.Unlock()
					s.commitHeaderTitle(hs)
					return true
				}
				if k.Key == ui.KeyEscape {
					s.cancelHeaderTitle(hs)
					return true
				}
				return false
			})
		in := ti.Key("chat-header-title-input").
			Label(locale.T("cmpHeaderChatTitle")).
			Style(ui.Style{
				FontSize:    uiFont(TypeTitle),
				TextColor:   ThemePrimaryText(),
				Background:  ThemeHover().Alpha(0.25),
				BorderColor: ThemeAccent(),
				BorderWidth: 1,
				Radius:      RadiusSM,
				Padding:     style.Pad(Space0, Space3),
				Grow:        1,
				MinWidth:    style.Px(0),
			}).
			AutoFocus()

		// 失焦提交：获得过焦点后又失去才算失焦，避免 AutoFocus 生效前的首帧误提交
		in.OnFocus(func(focused bool) {
			chatHeaderMu.Lock()
			stillEditing := hs.editing
			blurred := stillEditing && hs.editHadFocus && !focused
			titleLen := len([]rune(hs.editTitle))
			if focused {
				had := hs.editHadFocus
				hs.editHadFocus = true
				chatHeaderMu.Unlock()
				if !had {
					ti.SetTextSelection(0, titleLen)
				}
				return
			}
			chatHeaderMu.Unlock()
			if blurred {
				s.commitHeaderTitle(hs)
			}
		})
	}, func() {
		title := strings.TrimSpace(th.Title)
		textColor := ThemePrimaryText()
		if title == "" {
			title = locale.T("cmpUntitledChat")
			textColor = ThemeSecondaryText()
		}

		startEditing := func() {
			chatHeaderMu.Lock()
			if hs.renameBusy {
				chatHeaderMu.Unlock()
				return
			}
			hs.editing = true
			hs.editThreadID = th.ID
			hs.editOrig = th.Title
			hs.editTitle = strings.TrimSpace(th.Title)
			hs.editHadFocus = false
			chatHeaderMu.Unlock()
			s.invalidate()
		}

		titleArea := ui.Row().Key("chat-header-title-btn").
			Label(locale.T("cmpHeaderDragArea")).
			Style(ui.Style{
				Grow:     1,
				MinWidth: style.Px(0),
				Justify:  style.Start,
				Padding:  style.Pad(Space0, Space2),
				Overflow: style.Clip,
			}).
			DragWindow()
		titleArea.ContextMenu(func(m *ui.Menu) {
			s.mu.Lock()
			hasMessages := len(s.messages) > 0 && s.selectedThreadID == th.ID
			forwarding := s.forwardInflight[th.ID]
			s.mu.Unlock()
			m.Item(locale.T("cmpHeaderCopyName")).OnClick(func() {
				c.WriteClipboard(th.Title)
				s.setToast(locale.T("cmpHeaderCopiedName"))
			})
			m.Item(locale.T("cmpHeaderRevealInSidebar")).OnClick(func() {
				s.mu.Lock()
				collapsed := s.sidebarCollapsed
				s.mu.Unlock()
				if collapsed {
					toggleSidebarPersisted(s)
				}
				s.selectThread(th.ID)
			})
			m.Item(locale.T("commonRename")).OnClick(startEditing)
			if th.ID != "" && !stewardSelected(s, th.ID) && hasMessages {
				m.Separator()
				m.Item(locale.T("cmpChatForwardToNew")).
					Trailing(shortcutKeysDisplay("forward-thread", "⇧⌘D")).
					Disabled(forwarding).
					OnClick(func() {
						s.forwardThread(th.ProjectID, th.ID)
					})
			}
		})
		titleArea.Children(func() {
			ui.Text(title).
				Style(ui.Style{
					TextColor:  textColor,
					FontSize:   uiFont(TypeTitle),
					FontWeight: 600,
					MinWidth:   style.Px(0),
					MaxLines:   1,
					Ellipsis:   "…",
				})
		})
	})
}

// headerParentThread 返回当前会话的父会话（Swarm lead）：Swarm 面板状态已为当前选中会话
// 加载完成、lead 非空且不等于选中会话时返回 true，并从本地会话列表取 lead 对应的 Thread；
// 列表中没有该会话时用标题「主会话」兜底。面板未加载或 lead 就是当前会话时返回 false。
func (s *chatState) headerParentThread() (Thread, bool) {
	lead := s.swarmTargetLeadID()
	if lead == "" {
		return Thread{}, false
	}
	s.mu.Lock()
	selected := s.selectedThreadID
	var found Thread
	ok := false
	for _, th := range s.threads {
		if th.ID == lead {
			found = th
			ok = true
			break
		}
	}
	s.mu.Unlock()
	if lead == selected {
		return Thread{}, false
	}
	if !ok {
		found = Thread{ID: lead, Title: locale.T("cmpHeaderMainChat")}
	}
	return found, true
}

// renderChatHeaderParentChip 渲染 Swarm bee 返回父会话（lead）的胶囊芯片，放在标题栏行首。
func renderChatHeaderParentChip(s *chatState) {
	ui.Dynamic(func() {
		if s != nil {
			s.track()
		}
		parent, ok := s.headerParentThread()
		if !ok {
			return
		}
		st := ui.Style{
			Gap:        Space1,
			Padding:    style.Pad(Space1, Space3),
			Radius:     RadiusXL,
			MaxWidth:   180,
			Background: ThemeAccent().Alpha(0.12),
			Hover:      &ui.Style{Background: ThemeAccent().Alpha(0.18)},
		}.With(motionPressStyle)
		if !reduceMotionPeek() {
			st.Pressed = &ui.Style{Pose: style.Pose{Scale: 0.975}}
		}
		chip := ui.ButtonBase().Key("chat-header-parent-chip").
			Label(locale.T("cmpHeaderBackToMainChat")).
			Tooltip(locale.T("cmpHeaderBackToMainChat")).
			Style(st)
		focusRing(chip)
		chip.OnClick(func() {
			s.selectThread(parent.ID)
		})
		chip.Children(func() {
			ui.Icon(IconArrowLeft()).Style(ui.Style{Width: 10, Height: 10, TextColor: ThemeAccent()})
			ui.Text(truncateParentThreadTitle(parent.Title)).
				Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: 500, TextColor: ThemePrimaryText(), MaxLines: 1})
		})
	})
}

// truncateParentThreadTitle 规范父会话芯片的标题：空标题兜底为「主会话」，超过 16 个字符截断并加省略号。
func truncateParentThreadTitle(title string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		title = locale.T("cmpHeaderMainChat")
	}
	runes := []rune(title)
	if len(runes) > 16 {
		return string(runes[:16]) + "…"
	}
	return title
}

// cancelHeaderTitle 放弃标题编辑。
func (s *chatState) cancelHeaderTitle(hs *chatHeaderState) {
	chatHeaderMu.Lock()
	hs.editing = false
	chatHeaderMu.Unlock()
	s.invalidate()
}

// commitHeaderTitle 提交标题编辑：去掉首尾空白后非空且有变化才重命名，先乐观更新，失败时恢复原标题。
func (s *chatState) commitHeaderTitle(hs *chatHeaderState) {
	chatHeaderMu.Lock()
	if !hs.editing {
		chatHeaderMu.Unlock()
		return
	}
	hs.editing = false
	id := hs.editThreadID
	orig := hs.editOrig
	title := strings.TrimSpace(hs.editTitle)
	chatHeaderMu.Unlock()

	if id == "" || title == "" || title == strings.TrimSpace(orig) {
		s.invalidate()
		return
	}
	chatHeaderMu.Lock()
	hs.renameBusy = true
	chatHeaderMu.Unlock()
	s.setThreadTitle(id, title)
	s.invalidate()

	go func() {
		if err := s.client.RenameThread(id, title); err != nil {
			s.setThreadTitle(id, orig)
			s.setToast(locale.T("cmpHeaderRenameFailed", "err", err.Error()))
		}
		chatHeaderMu.Lock()
		hs.renameBusy = false
		chatHeaderMu.Unlock()
		s.invalidate()
	}()
}

// setThreadTitle 更新本地会话列表中指定会话的标题。
func (s *chatState) setThreadTitle(id, title string) {
	s.mu.Lock()
	for _, list := range s.threadsByProj {
		for i := range list {
			if list[i].ID == id {
				list[i].Title = title
			}
		}
	}
	for i := range s.threads {
		if s.threads[i].ID == id {
			s.threads[i].Title = title
		}
	}
	s.mu.Unlock()
	s.invalidate()
}

// loadGitState 在后台拉取会话的 Git 状态并按 threadID 缓存；出错时移除缓存，不渲染胶囊。
func (s *chatState) loadGitState(threadID string) {
	if s == nil || s.client == nil || threadID == "" {
		return
	}
	hs := getChatHeaderState(s)
	chatHeaderMu.Lock()
	hs.gitSeq[threadID]++
	seq := hs.gitSeq[threadID]
	chatHeaderMu.Unlock()

	go func() {
		st, err := s.client.GitState(context.Background(), threadID)
		chatHeaderMu.Lock()
		if hs.gitSeq[threadID] != seq {
			chatHeaderMu.Unlock()
			return
		}
		if err != nil {
			delete(hs.git, threadID)
			delete(hs.pr, threadID)
			if errors.Is(err, git.ErrNotRepo) {
				hs.notGitRepo[threadID] = true
			} else {
				delete(hs.notGitRepo, threadID)
			}
			chatHeaderMu.Unlock()
			s.invalidate()
			return
		}
		delete(hs.notGitRepo, threadID)
		prev, hadPrev := hs.git[threadID]
		branch := strings.TrimSpace(st.Branch)
		remote := strings.TrimSpace(st.RemoteURL)
		hs.git[threadID] = st
		if !hadPrev || strings.TrimSpace(prev.Branch) != branch || st.Detached || branch == "" || remote == "" {
			delete(hs.pr, threadID)
		}
		prClient, hasPRClient := s.client.(gitPRBranchClient)
		if !hasPRClient {
			delete(hs.pr, threadID)
		}
		chatHeaderMu.Unlock()
		s.invalidate()

		if !hasPRClient || st.Detached || branch == "" || remote == "" {
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		pr, prErr := prClient.GitPRForBranch(ctx, threadID)
		chatHeaderMu.Lock()
		cur, ok := hs.git[threadID]
		if hs.gitSeq[threadID] != seq || !ok || cur.Detached || strings.TrimSpace(cur.Branch) != branch || strings.TrimSpace(cur.RemoteURL) == "" {
			chatHeaderMu.Unlock()
			return
		}
		if prErr != nil {
			delete(hs.pr, threadID)
		} else {
			hs.pr[threadID] = pr
		}
		chatHeaderMu.Unlock()
		s.invalidate()
	}()
}

// headerScriptsRetryBase / headerScriptsRetryMax 是脚本列表拉取失败后的退避区间：
// 首次失败等 2 秒，之后每次翻倍，最长 60 秒。
const (
	headerScriptsRetryBase = 2 * time.Second
	headerScriptsRetryMax  = 60 * time.Second
)

// headerScriptsRetryDelay 返回第 failures 次连续失败后到下次自动重试的等待时间（指数退避，封顶 60 秒）。
func headerScriptsRetryDelay(failures int) time.Duration {
	delay := headerScriptsRetryBase
	for i := 1; i < failures && delay < headerScriptsRetryMax; i++ {
		delay *= 2
	}
	if delay > headerScriptsRetryMax {
		delay = headerScriptsRetryMax
	}
	return delay
}

// loadHeaderScripts 在后台拉取会话的脚本列表并按 threadID 缓存；出错时移除缓存，不渲染脚本菜单。
// 失败后按指数退避（2s 起、最长 60s）暂时不再自动重试：失败时没有缓存条目，渲染路径每帧都会补拉，
// 若无退避，Scripts() 持续失败就会形成按帧重试的自激循环。
func (s *chatState) loadHeaderScripts(threadID string) {
	if threadID == "" {
		return
	}
	hs := getChatHeaderState(s)
	chatHeaderMu.Lock()
	if retryAt, ok := hs.scriptsRetryAt[threadID]; ok && time.Now().Before(retryAt) {
		chatHeaderMu.Unlock()
		return
	}
	hs.scriptsSeq[threadID]++
	seq := hs.scriptsSeq[threadID]
	chatHeaderMu.Unlock()

	go func() {
		scripts, err := s.client.Scripts(context.Background(), threadID)
		chatHeaderMu.Lock()
		if hs.scriptsSeq[threadID] != seq {
			chatHeaderMu.Unlock()
			return
		}
		if err != nil {
			delete(hs.scripts, threadID)
			hs.scriptsFailures[threadID]++
			hs.scriptsRetryAt[threadID] = time.Now().Add(headerScriptsRetryDelay(hs.scriptsFailures[threadID]))
		} else {
			hs.scripts[threadID] = scripts
			delete(hs.scriptsFailures, threadID)
			delete(hs.scriptsRetryAt, threadID)
		}
		chatHeaderMu.Unlock()
		s.invalidate()
	}()
}

// headerPersonaKey 把人设缓存的键拼起来：人设列表跟着 provider 与模型走。
func headerPersonaKey(provider, model string) string {
	return provider + "|" + model
}

// loadHeaderPersonas 在后台拉取指定 provider/model 的 magpie 人设并按 provider|model 缓存。
// 空列表也算已加载：否则渲染路径每帧都会补拉；失败不缓存，按跟脚本列表相同的指数退避偶尔重试。
// force 为真时忽略已加载与退避，用于点击打开权限菜单时的强制刷新；同一 key 正在加载时不重复发起。
func (s *chatState) loadHeaderPersonas(provider, model string, force bool) {
	if s.client == nil {
		return
	}
	key := headerPersonaKey(provider, model)
	hs := getChatHeaderState(s)
	chatHeaderMu.Lock()
	if hs.personasLoading[key] {
		chatHeaderMu.Unlock()
		return
	}
	if !force {
		if hs.personasLoaded[key] {
			chatHeaderMu.Unlock()
			return
		}
		if retryAt, ok := hs.personasRetryAt[key]; ok && time.Now().Before(retryAt) {
			chatHeaderMu.Unlock()
			return
		}
	}
	hs.personasLoading[key] = true
	chatHeaderMu.Unlock()

	go func() {
		list, err := s.client.MagpiePersonas(context.Background(), provider, model)
		chatHeaderMu.Lock()
		delete(hs.personasLoading, key)
		if err != nil {
			hs.personasFailures[key]++
			hs.personasRetryAt[key] = time.Now().Add(headerScriptsRetryDelay(hs.personasFailures[key]))
		} else {
			hs.personas[key] = list
			hs.personasLoaded[key] = true
			delete(hs.personasFailures, key)
			delete(hs.personasRetryAt, key)
		}
		chatHeaderMu.Unlock()
		s.invalidate()
	}()
}

// headerPersonas 返回指定 provider/model 已缓存的人设列表；尚未加载或拉取失败时返回空列表。
func (s *chatState) headerPersonas(provider, model string) []MagpiePersona {
	hs := getChatHeaderState(s)
	chatHeaderMu.Lock()
	defer chatHeaderMu.Unlock()
	return hs.personas[headerPersonaKey(provider, model)]
}

// gitBranchLabel 返回胶囊文字：当前分支（detached 时为 HEAD），不在主工作树时附上 worktree 目录名。
func gitBranchLabel(st GitState) string {
	label := st.Branch
	if st.Detached || label == "" {
		label = st.Head
	}
	for i, wt := range st.Worktrees {
		if wt.Current && i > 0 {
			label += " · " + filepath.Base(wt.Path)
			break
		}
	}
	return label
}

// syncChatHeaderGit 检查 PR 独立窗口所属会话并按会话变更拉取 Git 状态与头部脚本；
// 若当前为有效 Git 仓库且已加载状态，返回缓存状态以供渲染分支胶囊。
func syncChatHeaderGit(s *chatState, threadID string) (*chatHeaderState, GitState, bool) {
	if threadID == "" {
		return nil, GitState{}, false
	}
	// PR 独立窗口打开时若主窗口切换了会话，PR 窗口此时不一定重绘；
	// 在这里只加锁检查一次状态，会话变化时直接关掉 PR 窗口（不做 IO）。
	if s != nil {
		st := getGitPRDialogState(s)
		st.mu.Lock()
		prOpen := st.open
		prThreadID := st.threadID
		st.mu.Unlock()
		if prOpen && prThreadID != "" && prThreadID != s.gitPRThreadID() {
			s.closeGitPRDialog()
		}
	}
	hs := getChatHeaderState(s)

	chatHeaderMu.Lock()
	needLoad := hs.gitThreadID != threadID
	if needLoad {
		hs.gitThreadID = threadID
		hs.gitGeneration++
		hs.titleMenuOpen = false
		hs.branchMenuOpen = false
		hs.commitMenuOpen = false
		hs.initConfirmOpen = false
		hs.openInMenuOpen = false
		hs.scriptsMenuOpen = false
		hs.auxMenuOpen = false
		hs.moreSubmenu = ""
		hs.pushConfirm = false
	}
	if hs.closeMenus {
		hs.closeMenus = false
		hs.titleMenuOpen = false
		hs.branchMenuOpen = false
		hs.commitMenuOpen = false
		hs.initConfirmOpen = false
		hs.openInMenuOpen = false
		hs.scriptsMenuOpen = false
		hs.auxMenuOpen = false
		hs.moreSubmenu = ""
		hs.pushConfirm = false
	}
	st, ok := hs.git[threadID]
	chatHeaderMu.Unlock()

	if needLoad {
		s.loadGitState(threadID)
		s.loadHeaderScripts(threadID)
	}
	// 分支与 HEAD 都为空视为不是 Git 仓库：只加载状态，不渲染分支胶囊
	if !ok || (st.Branch == "" && st.Head == "") {
		return hs, st, false
	}
	return hs, st, true
}

// isNotGitRepo 返回指定会话是否已被确认非 Git 仓库（区别于尚未加载或临时错误）。
func (hs *chatHeaderState) isNotGitRepo(threadID string) bool {
	if hs == nil || threadID == "" {
		return false
	}
	chatHeaderMu.Lock()
	defer chatHeaderMu.Unlock()
	return hs.notGitRepo[threadID]
}

// renderChatHeaderGit 加载 Git 状态并渲染分支胶囊或非 Git 初始化入口；提交按钮在右栏 Git 面板里。
func renderChatHeaderGit(s *chatState, threadID string) {
	hs, st, ok := syncChatHeaderGit(s, threadID)
	if !ok {
		if hs != nil && hs.isNotGitRepo(threadID) {
			renderGitInitCapsule(s, hs, threadID)
		}
		return
	}
	renderGitBranchCapsule(s, hs, threadID, st)
	renderGitPRHeaderChip(s, hs, threadID, st)
}

// formatDisplayPathHome 将位于用户主目录下的路径前缀折叠为 ~，便于在窄浮层内展示。
func formatDisplayPathHome(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return dir
	}
	home = filepath.Clean(home)
	cleanDir := filepath.Clean(dir)
	if cleanDir == home {
		return "~"
	}
	prefix := home + string(filepath.Separator)
	if strings.HasPrefix(cleanDir, prefix) {
		return "~" + string(filepath.Separator) + strings.TrimPrefix(cleanDir, prefix)
	}
	return dir
}

// threadGitSyncing 读取指定会话 Git 面板当前的同步状态，不新建检查器槽位。
func threadGitSyncing(s *chatState, threadID string) bool {
	if s == nil || threadID == "" {
		return false
	}
	s.mu.Lock()
	slot := inspectorExistingSessionLocked(s, threadID)
	var ps *gitPaneState
	if slot != nil {
		ps = slot.Git
	}
	s.mu.Unlock()
	if ps == nil {
		return false
	}
	ps.mu.Lock()
	syncing := ps.syncing
	ps.mu.Unlock()
	return syncing
}

// renderGitInitCapsule 在非 Git 仓库时于分支胶囊位置渲染「初始化 Git」按钮与确认浮层。
func renderGitInitCapsule(s *chatState, hs *chatHeaderState, threadID string) {
	if !canGitInit(s) || threadID == "" {
		return
	}
	openSig := syncMuBoolSignal(s, &chatHeaderMu, &hs.initConfirmOpen)
	hovered := ui.NewSignal(false)
	initBusyFn := func() bool {
		if s != nil {
			s.track()
		}
		return isGitInitBusy(s, threadID)
	}
	threadRunningFn := func() bool {
		if s != nil {
			s.track()
		}
		return s.isThreadRunning(threadID)
	}
	disabledFn := func() bool { return initBusyFn() || threadRunningFn() }

	const initBtnBorderStrongOpacity = 0.22
	fgColor := func() style.Color {
		disabled := disabledFn()
		if openSig.Get() || (!disabled && hovered.Get()) {
			return ThemePrimaryText()
		}
		if disabled {
			return ThemeTertiaryText()
		}
		return ThemeSecondaryText()
	}

	trigger := ui.ButtonBase().Key("chat-header-git-init-btn").
		Label(locale.T("cmpHeaderInitGit")).
		Style(func() ui.Style {
			disabled := disabledFn()
			bg := style.Transparent
			borderColor := ThemeBorder()
			borderStyle := style.Dashed
			switch {
			case openSig.Get():
				bg = ThemeOverlaySelected()
				borderColor = ThemeOverlay(initBtnBorderStrongOpacity)
				borderStyle = style.Solid
			case !disabled && hovered.Get():
				bg = ThemeOverlayHover()
				borderColor = ThemeOverlay(initBtnBorderStrongOpacity)
				borderStyle = style.Solid
			case disabled:
				borderColor = ThemeHairline()
			}
			st := ui.Style{
				Height:      style.Px(ControlMD),
				Padding:     style.Pad(0, Space2),
				Radius:      RadiusMD,
				Gap:         Space2,
				Align:       style.Center,
				NoShrink:    true,
				Background:  bg,
				BorderWidth: Hairline,
				BorderColor: borderColor,
				BorderStyle: borderStyle,
			}.With(motionCapsule())
			if !disabled && !reduceMotionPeek() {
				st.Pressed = &ui.Style{Pose: style.Pose{Scale: 0.975}}
			}
			return st
		}).
		Disabled(disabledFn).
		OnHover(func(in bool) { hovered.Set(in) })
	trigger.OnClick(func() {
		if disabledFn() {
			return
		}
		chatHeaderMu.Lock()
		hs.titleMenuOpen = false
		hs.branchMenuOpen = false
		hs.commitMenuOpen = false
		chatHeaderMu.Unlock()
		togglePopoverOpen(openSig)
		if s != nil {
			s.invalidate()
		}
	})
	if threadRunningFn() {
		trigger.Tooltip(locale.T("cmpHeaderInitGitBusy"))
	}
	focusRing(trigger)

	trigger.Children(func() {
		ui.Show(initBusyFn, func() {
			LoadingIndicator(nil, "", IconSM, fgColor())
			ui.Text(locale.T("cmpHeaderInitializing")).Style(func() ui.Style {
				return ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: fgColor(), MaxLines: 1}
			})
		}, func() {
			ui.Icon(IconGitBranch()).Style(func() ui.Style {
				return ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: fgColor()}
			})
			ui.Text(locale.T("cmpHeaderInitGit")).Style(func() ui.Style {
				return ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: fgColor(), MaxLines: 1}
			})
		})
	})

	confirmTooltip := ""
	if threadRunningFn() {
		confirmTooltip = locale.T("cmpHeaderInitGitBusy")
	}
	displayDir := formatDisplayPathHome(s.headerProjectDir(threadID))
	monoFont := "monospace"
	if cs := getChatSettings(s); cs != nil {
		monoFont = codeFontFamily(cs.cfg.Appearance)
	}
	appPopover(trigger, openSig, func() {
		openSig.Set(false)
	}, func() {
		popoverCard(ui.Column().Key("chat-header-git-init-card")).
			Style(ui.Style{Width: 248, Padding: style.Pad(Space3), Gap: Space3}).
			Children(func() {
				ui.Text(locale.T("cmpHeaderInitGitRepo")).
					Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 600, TextColor: ThemePrimaryText()})
				if displayDir != "" {
					ui.Row().Key("chat-header-git-init-path").
						Style(ui.Style{Width: style.Fill, MinWidth: style.Px(0), Padding: style.Pad(Space1, Space2), Radius: RadiusSM, Background: ThemeOverlayHover()}).
						Children(func() {
							ui.Text(displayDir).
								Style(ui.Style{Font: monoFont, FontSize: uiFont(TypeCode), TextColor: ThemeSecondaryText(), Grow: 1, MinWidth: style.Px(0), MaxLines: 1, Ellipsis: "…"})
						})
				}
				ui.Row().Key("chat-header-git-init-actions").
					Style(ui.Style{Width: style.Fill, Gap: Space2, Justify: style.End}).
					Children(func() {
						Button(ButtonOpts{
							Key:     "chat-header-git-init-cancel-btn",
							Text:    locale.T("commonCancel"),
							Variant: ButtonSecondary,
							Size:    ControlSM,
							OnClick: func() {
								openSig.Set(false)
							},
						})
						Button(ButtonOpts{
							Key:      "chat-header-git-init-confirm-btn",
							Text:     locale.T("cmpHeaderConfirmInit"),
							Variant:  ButtonPrimary,
							Size:     ControlSM,
							Disabled: threadRunningFn,
							Loading:  initBusyFn,
							Tooltip:  confirmTooltip,
							OnClick: func() {
								startGitInit(s, threadID)
							},
						})
					})
			})
	})
}

// headerGitState 返回指定会话缓存的 Git 状态；尚未加载时返回零值。
func (s *chatState) headerGitState(threadID string) GitState {
	hs := getChatHeaderState(s)
	chatHeaderMu.Lock()
	defer chatHeaderMu.Unlock()
	return hs.git[threadID]
}

// headerGitPR 返回指定会话缓存的当前分支 PR；loaded 为 false 表示尚未加载或加载出错。
func (s *chatState) headerGitPR(threadID string) (*git.PRSummary, bool) {
	hs := getChatHeaderState(s)
	chatHeaderMu.Lock()
	defer chatHeaderMu.Unlock()
	pr, ok := hs.pr[threadID]
	return pr, ok
}

// headerProjectDir 返回指定会话的项目工作目录：优先用 Git 状态里的 WorkDir（Git 会话切换
// worktree 后以它为准），为空时回退到会话的实际工作目录（非 Git 项目只有后者可用）。
func (s *chatState) headerProjectDir(threadID string) string {
	if threadID == "" {
		return ""
	}
	if dir := strings.TrimSpace(s.headerGitState(threadID).WorkDir); dir != "" {
		return dir
	}
	if s.client == nil {
		return ""
	}
	dir, ok := s.client.ThreadWorkDir(threadID)
	if !ok {
		return ""
	}
	return strings.TrimSpace(dir)
}

// headerScriptsButtonVisible 决定执行命令按钮是否显示：只要有项目工作目录就显示
// （无脚本时菜单内给出空态与「添加脚本…」入口），没有工作目录时隐藏。
func (s *chatState) headerScriptsButtonVisible(threadID string) bool {
	return threadID != "" && s.headerProjectDir(threadID) != ""
}

// renderChatHeaderActionGroup 渲染标题栏右侧的动作按钮组（「打开方式」「执行命令」）。
func renderChatHeaderActionGroup(s *chatState, threadID string) {
	hasOpenIn := s.headerProjectDir(threadID) != ""
	hasScripts := s.headerScriptsButtonVisible(threadID)
	if !hasOpenIn && !hasScripts {
		return
	}

	ui.Row().Key("chat-header-actions-group").
		Style(ui.Style{Gap: Space1, Align: style.Center}).
		Children(func() {
			if hasOpenIn {
				renderHeaderOpenInButton(s, threadID)
			}
			if hasScripts {
				renderHeaderScriptsMenuButton(s, threadID)
			}
		})
}

// renderGitBranchCapsule 渲染分支胶囊：整体是一个按钮，点开分支与同步浮层；Git 面板走右栏按钮或 ⇧⌘G。
func renderGitBranchCapsule(s *chatState, hs *chatHeaderState, threadID string, st GitState) {
	// 会话在自建 worktree 里干活时，改用该 worktree 的分支名，Tooltip 带上完整路径。
	label := gitBranchLabel(st)
	aiWT := s.aiWorktree(threadID)
	if aiWT.Path != "" {
		name := aiWT.Branch
		if name == "" {
			name = filepath.Base(aiWT.Path)
		}
		label = name
	}

	openSig := syncMuBoolSignal(s, &chatHeaderMu, &hs.branchMenuOpen)
	hovered := ui.NewSignal(false)
	pressed := ui.NewSignal(false)
	fgColor := func() style.Color {
		if pressed.Get() || openSig.Get() || hovered.Get() {
			return ThemePrimaryText()
		}
		return ThemeSecondaryText()
	}

	capsule := ui.ButtonBase().Key("chat-header-git-capsule").
		Label(locale.T("cmpHeaderBranchSync")).
		Style(func() ui.Style {
			bg := style.Transparent
			borderColor := ThemeHairline()
			switch {
			case pressed.Get():
				bg = ThemeOverlayPressed()
				borderColor = ThemeBorder()
			case openSig.Get():
				bg = ThemeOverlaySelected()
				borderColor = ThemeBorder()
			case hovered.Get():
				bg = ThemeOverlayHover()
				borderColor = ThemeBorder()
			}
			st := ui.Style{
				Height:      style.Px(ControlMD),
				Padding:     style.Pad(0, Space1, 0, Space2),
				Radius:      RadiusMD,
				Gap:         Space2,
				Align:       style.Center,
				MaxWidth:    240,
				MinWidth:    style.Px(0),
				Overflow:    style.Clip,
				Background:  bg,
				BorderWidth: Hairline,
				BorderColor: borderColor,
			}.With(motionCapsule())
			if !reduceMotionPeek() {
				st = st.With(motionPressScale(pressed.Get()))
			}
			return st
		}).
		OnHover(func(in bool) { hovered.Set(in) }).
		OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				pressed.Set(true)
			case ui.PointerRelease, ui.PointerCancel:
				pressed.Set(false)
			}
		}).
		OnClick(func() {
			opened := togglePopoverOpen(openSig)
			chatHeaderMu.Lock()
			hs.titleMenuOpen = false
			hs.commitMenuOpen = false
			hs.initConfirmOpen = false
			chatHeaderMu.Unlock()
			if opened {
				s.loadGitState(threadID)
				openBranchPopover(s, threadID)
			}
			if s != nil {
				s.invalidate()
			}
		})
	focusRing(capsule)
	if aiWT.Path != "" {
		capsule.Tooltip(label + "\n" + aiWT.Path)
	} else {
		capsule.Tooltip(label)
	}
	syncingFn := func() bool {
		if s != nil {
			s.track()
		}
		return threadGitSyncing(s, threadID)
	}
	capsule.Children(func() {
		ui.Show(syncingFn, func() {
			LoadingIndicator(nil, "", IconSM, fgColor())
		}, func() {
			ui.Icon(IconGitBranch()).Style(func() ui.Style {
				return ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: fgColor()}
			})
		})
		ui.Text(label).Style(func() ui.Style {
			return ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: fgColor(), MaxLines: 1, Ellipsis: "…", MaxWidth: 112, MinWidth: style.Px(0)}
		})
		if st.Changes > 0 && gitChangeBadgeVisible(s) {
			ui.Row().Key("chat-header-git-dirty-pill").
				Style(ui.Style{Height: style.Px(IconMD), Padding: style.Pad(0, Space1), Gap: Space0, Radius: RadiusPill, Background: ThemeOverlayHover(), Align: style.Center, NoShrink: true}).
				Tooltip(locale.T("cmpHeaderUncommittedChanges", "count", st.Changes)).
				Children(func() {
					ui.Box().Key("chat-header-git-dirty-dot").
						Style(ui.Style{Width: style.Px(Space1), Height: style.Px(Space1), Radius: RadiusPill, Background: ThemeWarning(), NoShrink: true})
					ui.Text(strconv.Itoa(st.Changes)).
						Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: 500, TextColor: ThemeSecondaryText(), MaxLines: 1})
				})
		}
		if st.Ahead > 0 {
			ui.Textf("↑%d", st.Ahead).Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: 500, TextColor: ThemeSuccess(), NoShrink: true})
		}
		if st.Behind > 0 {
			ui.Textf("↓%d", st.Behind).Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: 500, TextColor: ThemeWarning(), NoShrink: true})
		}
		ui.Icon(IconChevronDown()).Style(func() ui.Style {
			return ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: fgColor()}
		})
	})

	appPopover(capsule, openSig, func() {
		openSig.Set(false)
	}, func() {
		ui.Box().Key("chat-header-branch-popover-wrap").Style(ui.Style{Margin: style.Pad(Space2, 0, 0, 0)}).Children(func() {
			renderGitBranchPopoverBodySig(s, threadID, gitMenuWidth, openSig, true)
		})
	})
}

// renderGitPRHeaderChip 在分支胶囊右侧渲染当前分支的 PR 状态标签。
func renderGitPRHeaderChip(s *chatState, hs *chatHeaderState, threadID string, st GitState) {
	c := ui.Current()
	if s == nil || s.client == nil || threadID == "" {
		return
	}
	if _, ok := s.client.(gitPRBranchClient); !ok {
		return
	}
	branch := strings.TrimSpace(st.Branch)
	if st.Detached || branch == "" || strings.TrimSpace(st.RemoteURL) == "" {
		return
	}
	pr, loaded := s.headerGitPR(threadID)
	if !loaded || pr == nil {
		return
	}

	numText := fmt.Sprintf("#%d", pr.Number)
	chipStyle := ui.Style{
		Height:      style.Px(ControlSM),
		Padding:     style.Pad(0, Space3),
		Radius:      RadiusPill,
		Gap:         Space2,
		Align:       style.Center,
		BorderWidth: Hairline,
		BorderColor: ThemeBorder(),
		Background:  ThemeOverlay(OverlaySubtle),
		Hover:       &ui.Style{Background: ThemeHover()},
	}.With(motionFeedback()).With(motionPressStyle)
	if !reduceMotionPeek() {
		chipStyle.Pressed = &ui.Style{Pose: style.Pose{Scale: 0.975}}
	}
	chip := ui.ButtonBase().Key("chat-header-pr-chip").
		Label("PR " + numText).
		Style(chipStyle).
		OnClick(func() {
			chatHeaderMu.Lock()
			hs.titleMenuOpen = false
			hs.branchMenuOpen = false
			hs.commitMenuOpen = false
			chatHeaderMu.Unlock()
			if s != nil {
				s.invalidate()
			}
			if strings.EqualFold(strings.TrimSpace(pr.State), "open") {
				s.openGitPRDialog()
				s.selectGitPR(pr.Number)
				return
			}
			if u := strings.TrimSpace(pr.URL); u != "" {
				c.OpenURL(u)
			}
		})
	if title := strings.TrimSpace(pr.Title); title != "" {
		chip.Tooltip(title)
	}
	focusRing(chip)

	state := strings.ToLower(strings.TrimSpace(pr.State))
	dotColor := ThemeSecondaryText()
	switch {
	case state == "merged":
		dotColor = ThemePlan()
	case pr.IsDraft || state == "closed" || state == "locked":
		dotColor = ThemeSecondaryText()
	case state == "open" || state == "opened":
		dotColor = ThemeSuccess()
	}

	chip.Children(func() {
		ui.Box().Key("chat-header-pr-dot").
			Style(ui.Style{Width: style.Px(Space2), Height: style.Px(Space2), Radius: RadiusPill, Background: dotColor, NoShrink: true})
		ui.Text(numText).
			Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: ThemePrimaryText(), MaxLines: 1})
		switch strings.ToLower(strings.TrimSpace(pr.ChecksState)) {
		case "success":
			ui.Icon(IconCircleCheck()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSuccess()})
		case "failure":
			ui.Icon(IconCircleX()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeDanger()})
		case "pending":
			ui.Icon(IconClock()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeWarning()})
		}
	})
}

// renderGitCountBadge 渲染图标按钮右上角的数字角标：用 Absolute 叠在按钮容器上，
// 不占布局宽度也不撑高按钮；强调色底、白字，超过 99 显示 99+。
func renderGitCountBadge(key string, count int) {
	text := strconv.Itoa(count)
	if count > 99 {
		text = "99+"
	}
	ui.Row().Key(key).
		Style(ui.Style{Position: style.Absolute, Top: -2, Right: -4, Height: style.Px(IconSM), MinWidth: 14, Padding: style.Pad(0, Space1), Radius: RadiusPill, Align: style.Center, Justify: style.Center, Background: ThemeAccent()}).
		Children(func() {
			ui.Text(text).
				Style(ui.Style{FontSize: uiFont(TypeMicro), FontWeight: 600, TextColor: ThemeOnAccent(), MaxLines: 1}.With(motionFeedback()))
		})
}

// renderGitError 渲染 Popover 内的错误提示。
func renderGitError(key, msg string) {
	ui.Row().Key(key).
		Style(ui.Style{Padding: style.Pad(Space2, Space3), Radius: RadiusSM, MaxWidth: 320, Background: ThemeDanger().Alpha(0.12)}).
		Children(func() {
			ui.Text(msg).
				Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
		})
}

// gitChangeBadgeVisible 返回 Git 按钮是否叠改动数角标：设置页关掉后不画。
// 设置尚未注册时按默认显示，免得启动早期工具栏少一块。
func gitChangeBadgeVisible(s *chatState) bool {
	cs := getChatSettings(s)
	if cs == nil {
		return true
	}
	return cs.cfg.SourceControl.ShowChangeBadgeEnabled()
}

// renderGitPushPRConfirm 渲染「推送并建 PR/MR」的二次确认区，确认后才真正推送。
func renderGitPushPRConfirm(s *chatState, st GitState) {
	hs := getChatHeaderState(s)
	pushBusyFn := func() bool {
		if s != nil {
			s.track()
		}
		chatHeaderMu.Lock()
		v := hs.pushBusy
		chatHeaderMu.Unlock()
		return v
	}
	ui.Column().Key("chat-header-push-pr-confirm").
		Style(ui.Style{Width: style.Fill, Gap: Space2, Padding: style.Pad(Space0, Space3)}).
		Children(func() {
			ui.Text(locale.T("cmpHeaderMergeBeePRPrompt")).
				Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
			ui.Row().Key("chat-header-push-pr-confirm-actions").
				Style(ui.Style{Gap: Space2, Align: style.Center}).
				Children(func() {
					Button(ButtonOpts{
						Key:     "chat-header-push-pr-confirm-btn",
						Text:    locale.T("cmpHeaderConfirmMerge"),
						Loading: pushBusyFn,
						OnClick: func() {
							// bee 会话回到所属 lead，普通会话即当前会话
							lead := s.selectedThreadID
							if target := s.swarmTargetLeadID(); target != "" {
								lead = target
							}
							s.triggerManualPushPR(lead)
						},
						Variant: ButtonPrimary,
					})
					Button(ButtonOpts{
						Key:      "chat-header-push-pr-cancel-btn",
						Text:     locale.T("commonCancel"),
						Disabled: pushBusyFn,
						OnClick: func() {
							s.cancelPushPRConfirm()
						},
						Variant: ButtonSecondary,
					})
				})
		})
}

// isThreadRunning 返回指定会话当前是否还在运行（含名下子线程未结束）；拉取、合并与贮藏会改写工作区，运行中需要禁用。
func (s *chatState) isThreadRunning(threadID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, th := range s.threads {
		if th.ID == threadID {
			return th.IsRunning || th.SwarmBusy
		}
	}
	return false
}

// gitMenuWidth 是分支菜单宽度。
const gitMenuWidth = 320

// gitMenuDivider 是 Git 菜单内的水平分隔线。
func gitMenuDivider() {
	ui.Box().
		Style(ui.Style{Height: style.Px(Hairline), Width: style.Fill, Margin: style.Pad(

			4, 0, 4, 0), Background: ThemeBorder()})
}

// normalizeGitRemoteURL 将 ssh 或 https 格式的 Git remote URL 规范化为 https 网页仓库地址。
// 支持格式：
//   - git@host:owner/repo.git -> https://host/owner/repo
//   - git@gitlab.com:group/subgroup/repo.git -> https://gitlab.com/group/subgroup/repo
//   - https://host/owner/repo.git -> https://host/owner/repo
//   - http://host/owner/repo.git -> https://host/owner/repo
//   - ssh://git@host[:port]/owner/repo.git -> https://host/owner/repo
func normalizeGitRemoteURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}

	var host, path string

	if strings.HasPrefix(raw, "ssh://") {
		trimmed := strings.TrimPrefix(raw, "ssh://")
		if idx := strings.Index(trimmed, "@"); idx != -1 {
			trimmed = trimmed[idx+1:]
		}
		slashIdx := strings.Index(trimmed, "/")
		if slashIdx == -1 {
			return ""
		}
		hostPart := trimmed[:slashIdx]
		path = trimmed[slashIdx+1:]

		// 若 hostPart 带有 ssh 端口（如 host:2222），在 Web 链接中去除该端口
		if colonIdx := strings.Index(hostPart, ":"); colonIdx != -1 {
			host = hostPart[:colonIdx]
		} else {
			host = hostPart
		}
	} else if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		trimmed := raw
		if strings.HasPrefix(raw, "http://") {
			trimmed = strings.TrimPrefix(raw, "http://")
		} else {
			trimmed = strings.TrimPrefix(raw, "https://")
		}
		slashIdx := strings.Index(trimmed, "/")
		if slashIdx == -1 {
			return ""
		}
		hostPart := trimmed[:slashIdx]
		path = trimmed[slashIdx+1:]

		// 去除可能的用户信息 user:pass@
		if atIdx := strings.Index(hostPart, "@"); atIdx != -1 {
			hostPart = hostPart[atIdx+1:]
		}
		host = hostPart
	} else if strings.Contains(raw, "@") && strings.Contains(raw, ":") {
		// SCP 格式：git@host:owner/repo.git
		atIdx := strings.Index(raw, "@")
		colonIdx := strings.Index(raw, ":")
		if colonIdx > atIdx {
			host = raw[atIdx+1 : colonIdx]
			path = raw[colonIdx+1:]
		} else {
			return ""
		}
	} else {
		return ""
	}

	path = strings.Trim(path, "/")
	path = strings.TrimSuffix(path, ".git")
	path = strings.Trim(path, "/")

	if host == "" || path == "" {
		return ""
	}

	return "https://" + host + "/" + path
}

// gitPullRequestURL 根据规范化后的仓库地址与分支名生成创建 Pull Request / Merge Request 的 URL。
// 对 GitHub 用 /compare/<branch>?expand=1，对 GitLab 用 /-/merge_requests/new?merge_request[source_branch]=<branch>。
func gitPullRequestURL(repoURL, branch string) string {
	repoURL = strings.TrimSuffix(strings.TrimSpace(repoURL), "/")
	branch = strings.TrimSpace(branch)
	if repoURL == "" || branch == "" {
		return ""
	}

	isGitLab := strings.Contains(strings.ToLower(repoURL), "gitlab")
	if isGitLab {
		return repoURL + "/-/merge_requests/new?merge_request[source_branch]=" + url.QueryEscape(branch)
	}
	return repoURL + "/compare/" + branch + "?expand=1"
}

// isGenerateCommitMessageEnabled 检查当前配置中是否开启了 AI 生成提交信息功能。
func isGenerateCommitMessageEnabled(s *chatState) bool {
	if st := getChatSettings(s); st != nil {
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.cfg.SourceControl.GenerateCommitMessageEnabled()
	}
	return true
}

// ---------------------------------------------------------------------------
// 标题栏项目动作：在其它应用中打开与脚本菜单
// ---------------------------------------------------------------------------

// closeProjectActionMenus 关闭标题栏项目动作弹层，keep 指定的那个保持原样（"" 表示全部关闭）。
func closeProjectActionMenus(hs *chatHeaderState, keep string) {
	if keep != "openin" {
		hs.openInMenuOpen = false
	}
	if keep != "scripts" {
		hs.scriptsMenuOpen = false
	}
}

// threadRuntimeMode 返回指定会话当前的权限档位，未设置或找不到时回落到设置里的默认权限档位。
func (s *chatState) threadRuntimeMode(threadID string) string {
	s.mu.Lock()
	for _, th := range s.threads {
		if th.ID == threadID {
			if th.RuntimeMode != "" {
				mode := th.RuntimeMode
				s.mu.Unlock()
				return mode
			}
			break
		}
	}
	s.mu.Unlock()

	if st := getChatSettings(s); st != nil {
		if mode := strings.TrimSpace(st.launchPermissionMode()); mode != "" {
			return mode
		}
		st.cfgMu.Lock()
		mode := strings.TrimSpace(st.cfg.Permissions.Mode)
		st.cfgMu.Unlock()
		if mode != "" {
			return mode
		}
	}
	return "auto"
}

// threadProvider 返回指定会话的 provider ID，找不到时返回空字符串。
func (s *chatState) threadProvider(threadID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, th := range s.threads {
		if th.ID == threadID {
			return th.Provider
		}
	}
	return ""
}

// threadModel 返回指定会话的模型 ID，找不到时返回空字符串。
func (s *chatState) threadModel(threadID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, th := range s.threads {
		if th.ID == threadID {
			return th.Model
		}
	}
	return ""
}

// threadPersona 返回指定会话当前的人设值：空串表示从未设置，"none" 表示用户选了无人设。
func (s *chatState) threadPersona(threadID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, th := range s.threads {
		if th.ID == threadID {
			return th.Persona
		}
	}
	return ""
}

// personaNoneValue 是 ComposerPrefs.Persona 里表示「用户明确选了无人设」的字面量。
const personaNoneValue = "none"

// personaMenuChecked 判断人设菜单项是否显示选中勾：当前人设等于该项 id 时勾该项；
// 当前人设为空串、none 或已不在列表里时，勾在「无人设」项（id 传 personaNoneValue）上。
func personaMenuChecked(current, id string, personas []MagpiePersona) bool {
	if id == personaNoneValue {
		if current == "" || current == personaNoneValue {
			return true
		}
		for _, p := range personas {
			if p.ID == current {
				return false
			}
		}
		return true
	}
	return current == id
}

// personaMenuWriteValue 返回点击菜单项时要写入的 Persona 值。
// 返回 ok 为假表示无需写入：点「无人设」且当前从未设置过，或写入值与当前值相同。
func personaMenuWriteValue(current, id string) (string, bool) {
	if id == personaNoneValue && current == "" {
		return "", false
	}
	if id == current {
		return "", false
	}
	return id, true
}

// runtimeModeSummary 返回权限档位的说明文字，未知档位返回空字符串。
func runtimeModeSummary(mode string) string {
	for _, opt := range runtimeModeOptions {
		if opt.mode == mode {
			return opt.summary
		}
	}
	return ""
}

// headerRuntimeModeSupported 判断 provider 是否支持该档位。
func headerRuntimeModeSupported(provider, mode string) bool {
	return true
}

// setHeaderRuntimeMode 切换指定会话的权限档位并持久化。
func (s *chatState) setHeaderRuntimeMode(threadID, mode string) {
	if mode == "" {
		return
	}
	s.mu.Lock()
	var oldMode string
	for i := range s.threads {
		if s.threads[i].ID == threadID {
			oldMode = s.threads[i].RuntimeMode
			s.threads[i].RuntimeMode = mode
			break
		}
	}
	for _, list := range s.threadsByProj {
		for i := range list {
			if list[i].ID == threadID {
				list[i].RuntimeMode = mode
			}
		}
	}
	s.mu.Unlock()
	s.invalidate()
	go func() {
		if err := s.client.SetThreadRuntimeMode(threadID, mode); err != nil {
			s.mu.Lock()
			for i := range s.threads {
				if s.threads[i].ID == threadID && s.threads[i].RuntimeMode == mode {
					s.threads[i].RuntimeMode = oldMode
				}
			}
			for _, list := range s.threadsByProj {
				for i := range list {
					if list[i].ID == threadID && list[i].RuntimeMode == mode {
						list[i].RuntimeMode = oldMode
					}
				}
			}
			s.mu.Unlock()
			s.setToast(locale.T("cmpHeaderSetPermissionFailed", "err", err.Error()))
			s.invalidate()
		}
	}()
}

// openInApp 描述「在其它应用中打开」菜单中的一项；AppPath 为空表示系统文件管理器（访达/资源管理器）。
// BundleID 用于 macOS 上应用路径不存在时改用 open -b 唤起。
type openInApp struct {
	Name     string
	AppPath  string
	BundleID string
}

// openInGOOS 是打开方式分支使用的平台标识，测试中可替换。
var openInGOOS = runtime.GOOS

// openInFileManagerName 返回系统文件管理器在打开方式菜单中的名称。
func openInFileManagerName() string {
	if openInGOOS == "windows" {
		return locale.T("cmpFileManagerExplorer")
	}
	return locale.T("cmpFileManagerFinder")
}

// revealInFileManagerLabel 返回「在系统文件管理器中定位」动作在当前平台的文案。
func revealInFileManagerLabel() string {
	if openInGOOS == "windows" {
		return locale.T("cmpRevealInExplorer")
	}
	return locale.T("cmpRevealInFinder")
}

// openInRunner 执行 open 命令，测试中可替换。
var openInRunner = func(args ...string) error {
	cmd := exec.Command("open", args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// openInLaunchRunner 在 Windows 上直接启动可执行文件，测试中可替换。
var openInLaunchRunner = func(exePath string, args ...string) error {
	cmd := exec.Command(exePath, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// detectOpenInApps 返回可用的打开方式：系统文件管理器始终第一项，其余按固定顺序只保留已安装的应用。
func detectOpenInApps(statFn func(string) bool) []openInApp {
	apps := []openInApp{{Name: openInFileManagerName()}}
	var candidates []openInApp
	if openInGOOS == "windows" {
		candidates = windowsOpenInAppCandidates()
	} else {
		candidates = []openInApp{
			{Name: "Visual Studio Code", AppPath: "/Applications/Visual Studio Code.app"},
			{Name: "Cursor", AppPath: "/Applications/Cursor.app"},
			{Name: "Zed", AppPath: "/Applications/Zed.app"},
			{Name: "Xcode", AppPath: "/Applications/Xcode.app"},
			{Name: "Windsurf", AppPath: "/Applications/Windsurf.app"},
			{Name: "Sublime Text", AppPath: "/Applications/Sublime Text.app"},
		}
	}
	// Windows 上 Visual Studio Code 有两个常见安装位置，同一应用只列一次。
	seen := make(map[string]bool, len(candidates))
	for _, app := range candidates {
		if seen[app.Name] {
			continue
		}
		if statFn != nil && statFn(app.AppPath) {
			seen[app.Name] = true
			apps = append(apps, app)
		}
	}
	return apps
}

// windowsOpenInAppCandidates 返回 Windows 上默认的打开方式候选，路径来自环境变量，按可执行文件检测。
func windowsOpenInAppCandidates() []openInApp {
	localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
	programFiles := strings.TrimSpace(os.Getenv("ProgramFiles"))
	apps := make([]openInApp, 0, 6)
	add := func(name, base string, rel ...string) {
		if base == "" {
			return
		}
		apps = append(apps, openInApp{Name: name, AppPath: filepath.Join(append([]string{base}, rel...)...)})
	}
	add("Visual Studio Code", localAppData, "Programs", "Microsoft VS Code", "Code.exe")
	add("Visual Studio Code", programFiles, "Microsoft VS Code", "Code.exe")
	add("Cursor", localAppData, "Programs", "cursor", "Cursor.exe")
	add("Zed", localAppData, "Programs", "Zed", "Zed.exe")
	add("Windsurf", localAppData, "Programs", "Windsurf", "Windsurf.exe")
	add("Sublime Text", programFiles, "Sublime Text", "sublime_text.exe")
	return apps
}

// openInWithApp 在指定应用中打开目录；AppPath 与 BundleID 都为空表示系统文件管理器，直接打开目录本身。
// 应用路径不存在（或未配置）但 macOS 上有 BundleID 时，改用 open -b <bundleID> <dir> 唤起。
func openInWithApp(app openInApp, dir string) error {
	if dir == "" {
		return nil
	}
	path := strings.TrimSpace(app.AppPath)
	if openInGOOS == "windows" {
		return openInWithAppWindows(path, dir)
	}
	bundle := strings.TrimSpace(app.BundleID)
	bundleFallback := bundle != "" && runtime.GOOS == "darwin"
	if path == "" {
		if bundleFallback {
			return openInRunner("-b", bundle, dir)
		}
		return openInRunner(dir)
	}
	if !openInStatFn(path) && bundleFallback {
		return openInRunner("-b", bundle, dir)
	}
	return openInRunner("-a", path, dir)
}

// openInWithAppWindows 在 Windows 上用资源管理器或应用可执行文件打开目录。
func openInWithAppWindows(path, dir string) error {
	if path != "" && (strings.EqualFold(filepath.Ext(path), ".exe") || openInStatFn(path)) {
		return openInLaunchRunner(path, dir)
	}
	return openInLaunchRunner("explorer.exe", dir)
}

// defaultOpenInAppStat 检查应用路径是否存在；Windows 上还要求是普通文件（可执行文件）。
func defaultOpenInAppStat(path string) bool {
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	if openInGOOS == "windows" {
		return fi.Mode().IsRegular()
	}
	return true
}

// openInStatFn 检查应用是否已安装，测试中可替换。
var openInStatFn = defaultOpenInAppStat

// requestPushPRConfirm 进入「推送并建 PR/MR」的二次确认态；确认前不触发任何推送。
func (s *chatState) requestPushPRConfirm() {
	if s == nil {
		return
	}
	hs := getChatHeaderState(s)
	chatHeaderMu.Lock()
	hs.pushConfirm = true
	chatHeaderMu.Unlock()
	s.invalidate()
}

// cancelPushPRConfirm 退出「推送并建 PR/MR」的二次确认态，不触发推送。
func (s *chatState) cancelPushPRConfirm() {
	if s == nil {
		return
	}
	hs := getChatHeaderState(s)
	chatHeaderMu.Lock()
	hs.pushConfirm = false
	chatHeaderMu.Unlock()
	s.invalidate()
}

// triggerManualPushPR 异步触发当前分支的推送与 PR/MR 创建；执行中置 pushBusy 防止重复点击。
func (s *chatState) triggerManualPushPR(leadThreadID string) {
	if s == nil || s.client == nil || leadThreadID == "" {
		return
	}
	hs := getChatHeaderState(s)
	chatHeaderMu.Lock()
	if hs.pushBusy {
		chatHeaderMu.Unlock()
		return
	}
	hs.pushBusy = true
	chatHeaderMu.Unlock()
	s.invalidate()

	go func() {
		err := s.client.TriggerAutoMerge(context.Background(), leadThreadID)
		chatHeaderMu.Lock()
		hs.pushBusy = false
		hs.pushConfirm = false
		chatHeaderMu.Unlock()
		if err != nil {
			s.setToast(locale.T("cmpHeaderPushPRFailed", "err", err.Error()))
			s.invalidate()
		} else {
			s.setToast(locale.T("cmpHeaderPushPRDone"))
			s.gitChanged(leadThreadID)
		}
	}()
}

// estimateChatHeaderRightWidth 在首帧尚未量出浮动工具组宽度前估算其内容宽度，避免标题与右上角按钮重叠。
func estimateChatHeaderRightWidth(s *chatState, threadID string, collapsed bool) float32 {
	w := Hairline + 2*Space1 + ControlMD // 分隔线 + 右栏按钮
	if collapsed {
		w += ControlMD + Space1
	} else {
		if s.headerProjectDir(threadID) != "" {
			w += ControlMD + Space1
		}
		if s.headerScriptsButtonVisible(threadID) {
			w += ControlMD + Space1
		}
		w += 2 * (ControlMD + Space1) // 终端 + 更多工具
	}
	if stewardSelected(s, threadID) {
		w += ControlMD + Space1
		if !stewardBoardWide(chatAreaWidth(s)) {
			w += 100
		}
	}
	return w
}

type headerGitKey struct {
	threadID string
	notGit   bool
	hasGit   bool
	branch   string
	detached bool
	remote   string
	changes  int
	ahead    int
	behind   int
	aiPath   string
	aiBranch string
	prNum    int
	prState  string
	prTitle  string
	prURL    string
	prChecks string
	prDraft  bool
}

type headerThreadKey struct {
	id        string
	projectID string
	title     string
}

type headerActionKey struct {
	threadID   string
	hasOpenIn  bool
	hasScripts bool
}

// renderChatHeader 渲染会话头部栏。
func renderChatHeader(s *chatState, selectedID string, _ ThreadUsage, sidebarSlide float32) {
	c := ui.Current()
	sizeR := c.Size()
	ts := getChatToolbarState(s)
	hs := getChatHeaderState(s)
	threadsOpenSig := syncMuBoolSignal(s, &chatToolbarMu, &ts.threadsPopoverOpen)
	moreOpenSig := syncMuBoolSignal(s, &chatToolbarMu, &ts.morePopoverOpen)

	initCollapsed := false
	if s != nil {
		s.mu.Lock()
		initCollapsed = s.sidebarCollapsed
		s.mu.Unlock()
	}
	effectiveSlide := func(collapsed bool) float32 {
		if s == nil {
			return sidebarSlide
		}
		chatUIMu.Lock()
		hasUI := chatUIStates[s] != nil
		chatUIMu.Unlock()
		if hasUI || collapsed != initCollapsed {
			return sidebarVisibleProgress(s)
		}
		return sidebarSlide
	}
	curThreadID := func() string {
		if s == nil {
			return selectedID
		}
		s.mu.Lock()
		id := s.selectedThreadID
		s.mu.Unlock()
		if id != "" {
			return id
		}
		return selectedID
	}

	collapseLevelMemo := ui.NewMemo(func() int {
		if s != nil {
			s.track()
		}
		var sidebarWidth float32
		var collapsedFlag bool
		if s != nil {
			s.mu.Lock()
			sidebarWidth = s.sidebarWidth
			collapsedFlag = s.sidebarCollapsed
			s.mu.Unlock()
		}
		windowWidth := sizeR.Get().Width
		headerWidth := headerCollapseWidth(windowWidth, sidebarWidth, effectiveSlide(collapsedFlag))
		collapseLevel := headerCollapseLevel(headerWidth)
		if windowWidth > 0 && headerWidth <= 0 {
			collapseLevel = 2
		}
		return collapseLevel
	})
	collapsedFn := func() bool { return collapseLevelMemo.Get() > 0 }
	collapseLeftFn := func() bool { return collapseLevelMemo.Get() >= 2 }

	slot := getSidePaneHeaderSlot()
	floatingRight := slot != nil && slot.active

	header := ui.Row().Key("chat-header").DragWindow().Style(func() ui.Style {
		if s != nil {
			s.track()
		}
		tid := curThreadID()
		var inspectorOpen, collapsedFlag bool
		if s != nil {
			s.mu.Lock()
			collapsedFlag = s.sidebarCollapsed
			inspector := inspectorExistingSessionLocked(s, tid)
			inspectorOpen = inspector != nil && inspector.Open
			s.mu.Unlock()
		}
		collapsed := collapsedFn()
		rightInset := chatHeaderBaseInset
		if floatingRight {
			effectiveRightSpace := slot.rightColumnWidth.Get()
			if stewardSelected(s, tid) && stewardBoardWide(chatAreaWidth(s)) && stewardBoardCount(s.stewardBoardGroupsCached()) > 0 {
				effectiveRightSpace += stewardBoardWidth
			}
			neededRight := slot.lastRightWidth.Get()
			if neededRight <= 0 {
				neededRight = estimateChatHeaderRightWidth(s, tid, collapsed) + chatHeaderBaseInset + titleBarTrailingInset()
			}
			rightInset = max(chatHeaderBaseInset, neededRight+Space2-effectiveRightSpace)
		} else if !inspectorOpen {
			rightInset += titleBarTrailingInset()
		}
		return ui.Style{
			Width:       style.Fill,
			MinWidth:    style.Px(0),
			Height:      style.Px(HeaderHeight),
			Padding:     style.Pad(Space3, rightInset, Space3, chatHeaderLeadingInsetFrom(titleBarLeadingInset(), effectiveSlide(collapsedFlag))),
			Borders:     style.Pad(0, 0, 1, 0),
			BorderColor: ThemeBorder(),
			Align:       style.Center,
			Gap:         Space2,
		}
	})

	ui.Effect(func() {
		if s != nil {
			s.track()
		}
		if collapseLeftFn() {
			if tid := curThreadID(); tid != "" {
				syncChatHeaderGit(s, tid)
			}
		}
	})

	header.Children(func() {
		// 左侧依次是父芯片、侧栏开关、会话列表与新建会话（仅侧栏收起时）、编排与分支胶囊，
		// 之后是占满剩余宽度的标题；右侧宽屏为动作与辅助图标按钮，窄屏收成单一「…」，
		// 右栏开关始终在最右端。
		ui.Row().Key("chat-header-left").Style(ui.Style{
			Gap:      Space1,
			Align:    style.Center,
			Grow:     1,
			MinWidth: style.Px(0),
			Overflow: style.Clip,
		}).Children(func() {
			renderChatHeaderParentChip(s)
			IconButton(IconButtonProps{
				Key:     "chat-header-toggle-sidebar-btn",
				Icon:    IconPanelLeft(),
				Size:    ControlMD,
				Variant: ButtonGhost,
				Label:   locale.T("cmpHeaderToggleSidebar", "key", shortcutDisplay("⌘B")),
				OnClick: func() { toggleSidebarPersisted(s) },
			})
			ui.Show(func() bool {
				if s != nil {
					s.track()
				}
				if s == nil {
					return false
				}
				s.mu.Lock()
				v := s.sidebarCollapsed
				s.mu.Unlock()
				return v
			}, func() {
				threadsBtn := IconButton(IconButtonProps{
					Key:     "chat-header-threads-btn",
					Icon:    IconChevronDown(),
					Size:    ControlMD,
					Variant: ButtonGhost,
					Label:   locale.T("cmpHeaderChatList"),
					Active:  threadsOpenSig.Get,
					OnClick: func() { s.headerToggleThreadsPopover() },
				})
				PopoverCard(threadsBtn, PopoverProps{Key: "chat-header-threads-popover", Open: threadsOpenSig, Width: chatThreadsPopoverWidth}, func() {
					renderChatThreadsPopover(s)
				})
				IconButton(IconButtonProps{
					Key:     "chat-header-new-thread-btn",
					Icon:    IconMessageSquarePlus(),
					Size:    ControlMD,
					Variant: ButtonGhost,
					Label:   locale.T("cmpHeaderNewChatWithKey", "key", shortcutDisplay("⌘N")),
					OnClick: s.headerNewThread,
				})
			})
			renderSwarmHeaderButton(s)
			ui.Show(func() bool { return !collapseLeftFn() }, func() {
				gitMemo := ui.NewMemo(func() headerGitKey {
					if s != nil {
						s.track()
					}
					tid := curThreadID()
					if tid == "" {
						return headerGitKey{}
					}
					lhs, st, ok := syncChatHeaderGit(s, tid)
					notGit := lhs != nil && lhs.isNotGitRepo(tid)
					aiWT := s.aiWorktree(tid)
					key := headerGitKey{
						threadID: tid,
						notGit:   notGit,
						hasGit:   ok,
						branch:   st.Branch,
						detached: st.Detached,
						remote:   st.RemoteURL,
						changes:  st.Changes,
						ahead:    st.Ahead,
						behind:   st.Behind,
						aiPath:   aiWT.Path,
						aiBranch: aiWT.Branch,
					}
					if pr, prOK := s.headerGitPR(tid); prOK && pr != nil {
						key.prNum = pr.Number
						key.prState = pr.State
						key.prTitle = pr.Title
						key.prURL = pr.URL
						key.prChecks = pr.ChecksState
						key.prDraft = pr.IsDraft
					}
					return key
				})
				ui.Dynamic(func() {
					k := gitMemo.Get()
					if k.threadID == "" {
						return
					}
					renderChatHeaderGit(s, k.threadID)
				})
			})
			threadMemo := ui.NewMemo(func() headerThreadKey {
				if s != nil {
					s.track()
				}
				tid := curThreadID()
				if s == nil {
					return headerThreadKey{id: tid}
				}
				s.mu.Lock()
				var th Thread
				for _, item := range s.threads {
					if item.ID == tid {
						th = item
						break
					}
				}
				s.mu.Unlock()
				if th.ID == "" {
					th.ID = tid
				}
				return headerThreadKey{id: th.ID, projectID: th.ProjectID, title: th.Title}
			})
			ui.Dynamic(func() {
				tk := threadMemo.Get()
				renderChatHeaderTitle(s, Thread{ID: tk.id, ProjectID: tk.projectID, Title: tk.title})
			})
		})

		renderRight := func() {
			ui.Row().Key("chat-header-right").Style(ui.Style{Gap: Space1, Align: style.Center, NoShrink: true}).Children(func() {
				ui.Show(func() bool {
					if s != nil {
						s.track()
					}
					tid := curThreadID()
					return stewardSelected(s, tid) && !stewardBoardWide(chatAreaWidth(s))
				}, func() {
					renderStewardBoardBadge(s)
				})
				ui.Show(collapsedFn, func() {
					renderScriptsSheet(s)
					ui.Effect(func() {
						if s != nil {
							s.track()
						}
						s.refreshPendingMemoryCount(false)
						syncMemoryMenuLabel()
					})
					ui.Row().Key("chat-header-more-wrap").Style(ui.Style{Align: style.Center}).Children(func() {
						more := IconButton(IconButtonProps{
							Key:     "chat-header-more-btn",
							Icon:    IconMoreHorizontal(),
							Size:    ControlMD,
							Variant: ButtonGhost,
							Label:   locale.T("cmpHeaderMoreActions"),
							Tooltip: locale.T("commonMore"),
							Active:  moreOpenSig.Get,
							OnClick: func() {
								if togglePopoverOpen(moreOpenSig) {
									chatHeaderMu.Lock()
									hs.moreSubmenu = ""
									chatHeaderMu.Unlock()
									if s != nil {
										s.invalidate()
									}
								}
							},
						})
						PopoverCard(more, PopoverProps{
							Key:   "chat-header-more-popover",
							Open:  moreOpenSig,
							Align: BelowEnd,
							OnDismiss: func() {
								chatHeaderMu.Lock()
								hs.moreSubmenu = ""
								chatHeaderMu.Unlock()
								if s != nil {
									s.invalidate()
								}
							},
						}, func() {
							ui.Dynamic(func() {
								if s != nil {
									s.track()
								}
								tid := curThreadID()
								gitHS, gitST, gitOK := syncChatHeaderGit(s, tid)
								pendingProposals := memoryPendingBadgeCount(s)
								renderChatHeaderMorePopoverContent(s, hs, ts, moreOpenSig, tid, collapseLeftFn(), gitHS, gitST, gitOK, pendingProposals)
							})
						})
					})
				}, func() {
					actionMemo := ui.NewMemo(func() headerActionKey {
						if s != nil {
							s.track()
						}
						tid := curThreadID()
						return headerActionKey{
							threadID:   tid,
							hasOpenIn:  s.headerProjectDir(tid) != "",
							hasScripts: s.headerScriptsButtonVisible(tid),
						}
					})
					ui.Dynamic(func() {
						ak := actionMemo.Get()
						renderChatHeaderActionGroup(s, ak.threadID)
					})
					renderChatHeaderAuxGroup(s)
				})
				ui.Show(func() bool {
					if s != nil {
						s.track()
					}
					return stewardSelected(s, curThreadID())
				}, func() {
					nickname, _ := s.stewardIdentity()
					IconButton(IconButtonProps{
						Key:     "chat-header-steward-settings",
						Icon:    IconSettings(),
						Size:    ControlMD,
						Variant: ButtonGhost,
						Label:   locale.T("cmpHeaderStewardSettings", "name", stewardName(nickname)),
						OnClick: func() { openSettingsWindow(s, settingsPageSteward) },
					})
				})
				renderChatHeaderInspectorButtonReactive(s, func() int {
					if !collapseLeftFn() {
						return 0
					}
					_, gst, gok := syncChatHeaderGit(s, curThreadID())
					if !gok {
						return 0
					}
					return gst.Changes
				})
			})
		}
		if floatingRight {
			slot.renderTopRight = renderRight
		} else {
			renderRight()
		}
	})
	ui.Dynamic(func() {
		if s != nil {
			s.track()
		}
		renderGitBranchConfirmDialog(s, curThreadID())
	})
}

// renderChatHeaderMorePopoverContent 渲染窄屏下唯一「…」按钮的扁平弹层内容，
// 依次平铺（<560 时的 Git 分支）、外部打开、运行、终端、分隔线、项目文档与记忆；右栏开关留在标题栏最右端。
func renderChatHeaderMorePopoverContent(

	s *chatState,
	hs *chatHeaderState,
	ts *chatToolbarState,
	moreOpenSig *ui.Signal[bool],
	selectedID string,
	collapseLeft bool,
	gitHS *chatHeaderState,
	gitST GitState,
	gitOK bool,
	pendingProposals int,
) {
	dir := s.headerProjectDir(selectedID)
	hasScripts := s.headerScriptsButtonVisible(selectedID)
	closeMore := func() {
		chatToolbarMu.Lock()
		ts.morePopoverOpen = false
		chatToolbarMu.Unlock()
		chatHeaderMu.Lock()
		hs.moreSubmenu = ""
		chatHeaderMu.Unlock()
		if s != nil {
			s.invalidate()
		}
	}

	ui.Column().Key("chat-header-more-content").Style(ui.Style{MinWidth: 204, Gap: Space0}).FocusGroup(ui.Vertical).Children(func() {
		if hs.moreSubmenu == "openin" && dir != "" {
			menuRow(menuRowProps{
				Key:   "chat-header-more-back",
				Icon:  IconArrowLeft(),
				Title: locale.T("cmpHeaderOpenExternal"),
				OnClick: func() {
					hs.moreSubmenu = ""
					s.invalidate()
				},
			})
			gitMenuDivider()
			renderHeaderOpenInMenuRows(s, dir, closeMore)
			return
		}
		if hs.moreSubmenu == "scripts" && hasScripts {
			menuRow(menuRowProps{
				Key:   "chat-header-more-back",
				Icon:  IconArrowLeft(),
				Title: locale.T("cmpHeaderRun"),
				OnClick: func() {
					hs.moreSubmenu = ""
					s.invalidate()
				},
			})
			gitMenuDivider()
			renderHeaderScriptsMenuRows(s, selectedID, closeMore)
			return
		}

		if hs.moreSubmenu == "branches" && gitOK {
			menuRow(menuRowProps{
				Key:   "chat-header-more-back",
				Icon:  IconArrowLeft(),
				Title: locale.T("cmpHeaderSwitchBranch"),
				OnClick: func() {
					hs.moreSubmenu = ""
					s.invalidate()
				},
			})
			gitMenuDivider()
			renderGitBranchPopoverBodySig(s, selectedID, gitMenuWidth, moreOpenSig, false)
			return
		}

		if collapseLeft && gitOK {
			menuRow(menuRowProps{
				Key:      "chat-header-more-git-pane",
				Icon:     IconGitBranch(),
				Title:    locale.T("cmpHeaderGitPanel", "branch", gitBranchLabel(gitST)),
				Trailing: shortcutDisplay("⇧⌘G"),
				Checked:  inspectorPaneOpen(s, sidePaneGitID),
				OnClick: func() {
					closeMore()
					toggleGitPane(s)
				},
			})
			menuRow(menuRowProps{
				Key:   "chat-header-more-branches",
				Icon:  IconChevronDown(),
				Title: locale.T("cmpHeaderBranchSync"),
				OnClick: func() {
					hs.moreSubmenu = "branches"
					s.loadGitState(selectedID)
					openBranchPopover(s, selectedID)
					s.invalidate()
				},
			})
			gitMenuDivider()
		} else if collapseLeft && gitHS != nil && gitHS.isNotGitRepo(selectedID) && canGitInit(s) {
			menuRow(menuRowProps{
				Key:      "chat-header-more-git-init",
				Icon:     IconGitBranch(),
				Title:    locale.T("cmpHeaderInitGit"),
				Trailing: shortcutDisplay("⇧⌘G"),
				Disabled: isGitInitBusy(s, selectedID) || s.isThreadRunning(selectedID),
				OnClick: func() {
					closeMore()
					startGitInit(s, selectedID)
				},
			})
			gitMenuDivider()
		}
		if dir != "" {
			menuRow(menuRowProps{
				Key:   "chat-header-more-open-in",
				Icon:  IconSquareArrowOutUpRight(),
				Title: locale.T("cmpHeaderOpenExternal"),
				OnClick: func() {
					hs.moreSubmenu = "openin"
					s.invalidate()
				},
			})
		}
		if hasScripts {
			menuRow(menuRowProps{
				Key:   "chat-header-more-scripts",
				Icon:  IconPlay(),
				Title: locale.T("cmpHeaderRun"),
				OnClick: func() {
					hs.moreSubmenu = "scripts"
					s.invalidate()
				},
			})
		}

		terminalOpen := false
		if termSt := getTerminalState(s); termSt != nil {
			terminalMu.Lock()
			terminalOpen = termSt.visible
			terminalMu.Unlock()
		}
		menuRow(menuRowProps{
			Key:     "chat-header-more-terminal",
			Icon:    IconTerminal(),
			Title:   locale.T("cmpHeaderTerminal"),
			Checked: terminalOpen,
			OnClick: func() {
				closeMore()
				s.headerToggleTerminal()
			},
		})

		gitMenuDivider()
		menuRow(menuRowProps{
			Key:   "chat-header-more-context",
			Title: locale.T("cmpHeaderProjectDocs"),
			OnClick: func() {
				closeMore()
				s.headerToggleContextPanel()
			},
		})
		memDetail := ""
		if pendingProposals > 0 {
			memDetail = strconv.Itoa(pendingProposals)
		}
		menuRow(menuRowProps{
			Key:      "chat-header-more-memory",
			Title:    memoryEntryLabel(s.client),
			Trailing: memDetail,
			OnClick: func() {
				closeMore()
				s.headerToggleMemoryPanel()
			},
		})
	})
}

const chatThreadsPopoverWidth float32 = 320 // token-exempt: 会话列表需要足够宽度展示长标题。

// chatToolbarState 维护会话头部工具栏的弹层状态，按 chatState 附加（同 chatHeaderState）。
// threadsPopoverOpen 与 threadsList 绑定在会话列表 Popover 上，只在 UI 线程读写。
type chatToolbarState struct {
	threadsPopoverOpen bool
	threadsList        searchListState
	morePopoverOpen    bool
}

var (
	chatToolbarMu     sync.Mutex
	chatToolbarStates = make(map[*chatState]*chatToolbarState)
)

func getChatToolbarState(s *chatState) *chatToolbarState {
	chatToolbarMu.Lock()
	defer chatToolbarMu.Unlock()
	st, ok := chatToolbarStates[s]
	if !ok {
		st = &chatToolbarState{}
		chatToolbarStates[s] = st
	}
	return st
}

// 以下小方法把头部工具栏各按钮的动作集中到一处，便于直接调用与测试。

// headerNewThread 新建会话。
func (s *chatState) headerNewThread() {
	if s == nil {
		return
	}
	s.createNewThread()
}

// headerToggleThreadsPopover 切换会话列表 Popover 的展开状态；打开时重置搜索与键盘选中状态。
func (s *chatState) headerToggleThreadsPopover() {
	if s == nil {
		return
	}
	ts := getChatToolbarState(s)
	ts.threadsPopoverOpen = !ts.threadsPopoverOpen
	if ts.threadsPopoverOpen {
		ts.threadsList.reset()
	}
	s.invalidate()
}

// headerSelectThread 在会话列表 Popover 里选中某个会话并关闭弹层。
func (s *chatState) headerSelectThread(threadID string) {
	if s == nil {
		return
	}
	ts := getChatToolbarState(s)
	ts.threadsPopoverOpen = false
	s.selectThread(threadID)
}

// headerToggleContextPanel 切换项目文档面板。
func (s *chatState) headerToggleContextPanel() {
	if s == nil {
		return
	}
	s.toggleContextPanel()
}

// headerToggleMemoryPanel 切换记忆面板。
func (s *chatState) headerToggleMemoryPanel() {
	if s == nil {
		return
	}
	s.toggleMemoryPanel()
}

// headerToggleTerminal 切换终端面板。
func (s *chatState) headerToggleTerminal() {
	toggleTerminal(s)
}

// headerTogglePreview 切换浏览器预览面板。
func (s *chatState) headerTogglePreview() {
	togglePreview(s)
}

// headerToggleDiff 切换改动面板。
func (s *chatState) headerToggleDiff() {
	if s == nil {
		return
	}
	s.toggleDiffPanel()
}

// renderChatHeaderAuxGroup 渲染终端和更多入口；右栏按钮由 renderChatHeaderInspectorButton 单独放在最右端。
func renderChatHeaderAuxGroup(s *chatState) {
	hs := getChatHeaderState(s)
	auxOpenSig := syncMuBoolSignal(s, &chatHeaderMu, &hs.auxMenuOpen)
	pendingProposalsFn := func() int {
		if s != nil {
			s.track()
		}
		return memoryPendingBadgeCount(s)
	}
	ui.Effect(func() {
		if s != nil {
			s.track()
		}
		s.refreshPendingMemoryCount(false)
		// 原生菜单在窗口创建前安装，那时还拿不到 client，这里补一次入口文案纠正。
		syncMemoryMenuLabel()
	})

	terminalOpenFn := func() bool {
		if s != nil {
			s.track()
		}
		if termSt := getTerminalState(s); termSt != nil {
			terminalMu.Lock()
			v := termSt.visible
			terminalMu.Unlock()
			return v
		}
		return false
	}

	ui.Row().Key("chat-header-aux-group").
		Style(ui.Style{Gap: Space1, Align: style.Center}).
		Children(func() {
			IconButton(IconButtonProps{
				Key:     "chat-header-terminal-btn",
				Icon:    IconTerminal(),
				Size:    ControlMD,
				Variant: ButtonGhost,
				Label:   locale.T("cmpHeaderTerminal"),
				Tooltip: shortcutTitleWithKey("toggle-terminal", locale.T("cmpHeaderTerminal")),
				Active:  terminalOpenFn,
				OnClick: s.headerToggleTerminal,
			})
			ui.Row().Key("chat-header-aux-more-wrap").Style(ui.Style{Align: style.Center}).Children(func() {
				trigger := IconButton(IconButtonProps{
					Key:     "chat-header-aux-more-btn",
					Icon:    IconMoreHorizontal(),
					Size:    ControlMD,
					Variant: ButtonGhost,
					Label:   locale.T("cmpHeaderMoreTools"),
					Tooltip: locale.T("commonMore"),
					Active:  auxOpenSig.Get,
					OnClick: func() { togglePopoverOpen(auxOpenSig) },
				})
				ui.Show(func() bool { return pendingProposalsFn() > 0 }, func() {
					ui.Dynamic(func() {
						if count := pendingProposalsFn(); count > 0 {
							renderGitCountBadge("chat-header-memory-badge", count)
						}
					})
				})
				appPopover(trigger, auxOpenSig, nil, func() {
					popoverCard(ui.Column().Key("chat-header-aux-more-menu")).Style(ui.Style{Width: 180, Padding: style.Pad(Space1)}).FocusGroup(ui.Vertical).Children(func() {
						item := func(key, title, detail string, action func()) {
							menuRow(menuRowProps{
								Key:      key,
								Title:    title,
								Trailing: detail,
								OnClick:  func() { auxOpenSig.Set(false); action() },
							})
						}
						item("chat-header-context-btn", locale.T("cmpHeaderProjectDocs"), "", s.headerToggleContextPanel)
						detail := ""
						if count := pendingProposalsFn(); count > 0 {
							detail = strconv.Itoa(count)
						}
						item("chat-header-memory-btn", memoryEntryLabel(s.client), detail, s.headerToggleMemoryPanel)
					})
				})
			})
		})
}

// renderChatHeaderInspectorButton 渲染标题栏最右端的右栏开关，和最左端的侧栏开关对称。
// changes 只在分支胶囊收进「…」时传入，按钮右上角补一个小点，避免和胶囊里的改动数重复。
func renderChatHeaderInspectorButton(s *chatState, changes int) {
	renderChatHeaderInspectorButtonReactive(s, func() int { return changes })
}

func renderChatHeaderInspectorButtonReactive(s *chatState, changesFn func() int) {
	inspectorOpenFn := func() bool {
		if s != nil {
			s.track()
		}
		inspector := inspectorSession(s)
		return inspector != nil && inspector.Open
	}
	ui.Box().Key("chat-header-inspector-sep").Style(ui.Style{Width: style.Px(Hairline), Height: style.Px(IconMD), Margin: style.Pad(0, Space1), Background: ThemeHairline(), NoShrink: true})
	ui.Row().Key("chat-header-inspector-wrap").Style(ui.Style{Align: style.Center}).Children(func() {
		IconButton(IconButtonProps{
			Key:     "chat-header-inspector-btn",
			Icon:    IconPanelRight(),
			Size:    ControlMD,
			Variant: ButtonGhost,
			Label:   locale.T("cmpHeaderRightSidebar"),
			Tooltip: shortcutTitleWithKey("toggle-inspector", locale.T("cmpHeaderRightSidebar")),
			Active:  inspectorOpenFn,
			OnClick: func() { toggleInspector(s) },
		})
		ui.Show(func() bool {
			if s != nil {
				s.track()
			}
			return changesFn() > 0 && gitChangeBadgeVisible(s)
		}, func() {
			ui.Box().Key("chat-header-inspector-dot").
				Label(locale.T("cmpHeaderFilesChanged", "count", changesFn())).
				Style(ui.Style{
					Position:   style.Absolute,
					Top:        style.Px(Space1),
					Right:      style.Px(Space1),
					Width:      style.Px(Space2),
					Height:     style.Px(Space2),
					Radius:     RadiusPill,
					Background: ThemeWarning(),
				})
		})
	})
}

// renderChatThreadsPopover 渲染会话列表 Popover：用 searchList 列出非临时会话并支持搜索与键盘选择。
func renderChatThreadsPopover(s *chatState) {
	c := ui.Current()
	ts := getChatToolbarState(s)
	sizeR := c.Size()
	ui.Column().Key("chat-header-threads-menu").Style(ui.Style{Width: style.Fill, Gap: Space1}).Children(func() {
		ui.Dynamic(func() {
			if s != nil {
				s.track()
			}
			s.mu.Lock()
			threads := withoutProvisional(s.threads)
			selectedID := s.selectedThreadID
			s.mu.Unlock()

			items := make([]searchListItem, 0, len(threads))
			for _, th := range threads {
				title := strings.TrimSpace(th.Title)
				if title == "" {
					title = locale.T("cmpUntitledChat")
				}
				items = append(items, searchListItem{
					ID:       th.ID,
					Title:    title,
					Trailing: formatRelativeTime(threadActivityTime(th)),
					Checked:  th.ID == selectedID,
				})
			}

			height := sizeR.Peek().Height
			searchList(searchListProps{
				Key:         "chat-header-threads",
				Label:       locale.T("cmpHeaderSearchChats"),
				Placeholder: locale.T("cmpHeaderSearchChatsPlaceholder"),
				Empty:       locale.T("cmpHeaderNoMatchingChats"),
				Items:       items,
				State:       &ts.threadsList,
				MaxHeight:   max(100, height-120),
				OnSelect: func(id string) {
					s.mu.Lock()
					current := s.selectedThreadID
					s.mu.Unlock()
					if id == current {
						chatToolbarMu.Lock()
						ts.threadsPopoverOpen = false
						chatToolbarMu.Unlock()
						s.invalidate()
						return
					}
					s.headerSelectThread(id)
				},
				OnDismiss: func() {
					chatToolbarMu.Lock()
					ts.threadsPopoverOpen = false
					chatToolbarMu.Unlock()
					s.invalidate()
				},
			})
		})
	})
}
