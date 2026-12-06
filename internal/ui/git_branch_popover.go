package mcodeui

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
	"mcode/internal/locale"
)

type gitBranchClient interface {
	GitBranches(context.Context, string) ([]git.BranchInfo, error)
	GitRecentBranches(context.Context, string, int) ([]string, error)
	GitBranchRename(context.Context, string, string, string) error
	GitBranchDelete(context.Context, string, string, bool) error
	GitCreateBranchAt(context.Context, string, string, string, bool) error
	GitCheckoutRemoteBranch(context.Context, string, string) (string, error)
	GitTags(context.Context, string) ([]git.TagInfo, error)
	GitTagDelete(context.Context, string, string) error
	GitPushTag(context.Context, string, string, string) error
	GitRebase(context.Context, string, string) error
}

const (
	branchTabLocal  = "local"
	branchTabRemote = "remote"
	branchTabTag    = "tag"
	branchTabWT     = "wt"

	branchPopoverListMaxHeight  float32 = 248
	branchPopoverDirtyBgAlpha   float32 = 0.14
	branchPopoverDirtyLineAlpha float32 = 0.30
)

type gitBranchPopupState struct {
	mu                                   sync.Mutex
	query, edit, editName, confirm, menu string
	createOpen                           bool
	createBase, createName               string
	dirtyTarget, dirtyKind               string
	err                                  git.Failure
	retryBranch, busyName                string
	branches                             []git.BranchInfo
	recent                               []string
	tags                                 []git.TagInfo
	loaded, loading, busy                bool
	loadStarted, busyStarted             time.Time
	tab                                  string
	selected                             int
	seq                                  uint64
}

var gitBranchPopups sync.Map

func branchPopoverKey(s *chatState, id string) any {
	return struct {
		s  *chatState
		id string
	}{s, id}
}

func branchPopoverFor(s *chatState, id string) *gitBranchPopupState {
	v, _ := gitBranchPopups.LoadOrStore(branchPopoverKey(s, id), &gitBranchPopupState{tab: branchTabLocal})
	return v.(*gitBranchPopupState)
}

func reloadBranchPopoverIfLoaded(s *chatState, id string) {
	if s == nil || id == "" {
		return
	}
	v, ok := gitBranchPopups.Load(branchPopoverKey(s, id))
	if !ok {
		return
	}
	p := v.(*gitBranchPopupState)
	p.mu.Lock()
	loaded := p.loaded
	p.mu.Unlock()
	if loaded {
		loadBranchPopover(s, id, p)
	}
}

func loadBranchPopover(s *chatState, id string, p *gitBranchPopupState) {
	client, ok := s.client.(gitBranchClient)
	if !ok {
		return
	}
	p.mu.Lock()
	p.seq++
	seq := p.seq
	p.loading = true
	p.loadStarted = time.Now()
	p.err = git.Failure{}
	p.mu.Unlock()
	time.AfterFunc(150*time.Millisecond, func() { invalidateGitPaneArea(s, "branch") })
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		branches, err := client.GitBranches(ctx, id)
		var recent []string
		var tags []git.TagInfo
		if err == nil {
			recent, err = client.GitRecentBranches(ctx, id, 5)
		}
		if err == nil {
			tags, err = client.GitTags(ctx, id)
		}
		p.mu.Lock()
		if seq == p.seq {
			p.retryBranch = ""
			p.loading = false
			if err != nil {
				p.err = git.ClassifyError(err)
			} else {
				p.loaded = true
				p.branches = branches
				p.recent = recent
				p.tags = tags
				p.err = git.Failure{}
			}
		}
		p.mu.Unlock()
		invalidateGitPaneArea(s, "branch")
	}()
}

func openBranchPopover(s *chatState, id string) {
	p := branchPopoverFor(s, id)
	p.mu.Lock()
	p.query = ""
	p.selected = 0
	p.edit = ""
	p.editName = ""
	p.menu = ""
	p.confirm = ""
	p.createOpen = false
	p.createBase = ""
	p.createName = ""
	p.dirtyTarget = ""
	p.dirtyKind = ""
	p.err = git.Failure{}
	p.retryBranch = ""
	p.tab = branchTabLocal
	p.mu.Unlock()
	publishHeaderBranchConfirm(s)
	loadBranchPopover(s, id, p)
}

func branchDeleteNeedsForce(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "not fully merged")
}

func branchMatches(name, query string) bool {
	return strings.Contains(strings.ToLower(name), strings.ToLower(strings.TrimSpace(query)))
}

func branchOtherWorktree(b git.BranchInfo, dir string) bool {
	return b.WorktreePath != "" && filepath.Clean(b.WorktreePath) != filepath.Clean(dir)
}

type branchPopoverItem struct {
	name, kind string
	branch     git.BranchInfo
}

func branchPopoverDivider() {
	ui.Box().Style(style.Height(Hairline), style.Width(style.Fill), style.Background(ThemeHairline()))
}

func branchPopoverGitPane(s *chatState, threadID string) *gitPaneState {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	if threadID == "" {
		threadID = s.selectedThreadID
	}
	slot := inspectorSessionLocked(s, threadID)
	if slot.Git == nil {
		slot.Git = &gitPaneState{owner: s, threadID: threadID, progress: git.Progress{Percent: -1}}
	}
	return slot.Git
}

func branchPopoverMonoFont(s *chatState) string {
	if st := getChatSettings(s); st != nil {
		return codeFontFamily(st.cfg.Appearance)
	}
	return "monospace"
}

// renderGitBranchPopoverContent 是给旧测试签名（*bool）使用的适配入口。
func renderGitBranchPopoverContent(s *chatState, threadID string, width float32, open *bool) {
	openSig := ui.NewSignal(open != nil && *open)
	if s != nil {
		ui.Watch(func() uint64 { return gitPaneAreaSignal(s, "branch").Get() }, func(_, _ uint64) {
			if open != nil && openSig.Peek() != *open {
				openSig.Set(*open)
			}
		})
	}
	ui.Watch(openSig.Get, func(v, _ bool) {
		if open != nil {
			*open = v
		}
		if !v && s != nil {
			invalidateGitPaneArea(s, "branch")
		}
	})
	renderGitBranchPopoverBodySig(s, threadID, width, openSig, false)
}

func renderGitBranchPopoverBodySig(s *chatState, threadID string, width float32, openSig *ui.Signal[bool], withCard bool) {
	c := ui.Current()
	bindGitPaneUIContext(s, c)
	p := branchPopoverFor(s, threadID)
	client, advanced := s.client.(gitBranchClient)

	querySig := ui.NewSignal("")
	createOpenSig := ui.NewSignal(false)
	createNameSig := ui.NewSignal("")
	createBaseSig := ui.NewSignal("")
	editSig := ui.NewSignal("")
	editNameSig := ui.NewSignal("")
	tabSig := ui.NewSignal(branchTabLocal)
	selectedSig := ui.NewSignal(0)
	busySig := ui.NewSignal(false)
	syncingSig := ui.NewSignal(false)
	listRevSig := ui.NewSignal(uint64(0))
	footerRevSig := ui.NewSignal(uint64(0))

	type branchSnap struct {
		state        GitState
		query        string
		failure      git.Failure
		retryBranch  string
		edit         string
		editName     string
		confirm      string
		menu         string
		createOpen   bool
		createBase   string
		createName   string
		dirtyTarget  string
		dirtyKind    string
		branches     []git.BranchInfo
		recent       []string
		tags         []git.TagInfo
		loaded       bool
		busy         bool
		tab          string
		selected     int
		loading      bool
		busyName     string
		showBusy     bool
		syncing      bool
		items        []branchPopoverItem
		recentItems  []branchPopoverItem
		otherLocals  []branchPopoverItem
		remotes      []branchPopoverItem
		tagItems     []branchPopoverItem
		wtItems      []branchPopoverItem
		localsCount  int
		remotesCount int
		tagsCount    int
		wtCount      int
		needle       string
	}
	var curSnap branchSnap

	buildSnap := func() branchSnap {
		state := s.headerGitState(threadID)
		p.mu.Lock()
		query, failure, retryBranch, edit, editName, confirm, menu := p.query, p.err, p.retryBranch, p.edit, p.editName, p.confirm, p.menu
		createOpen, createBase, createName := p.createOpen, p.createBase, p.createName
		dirtyTarget, dirtyKind := p.dirtyTarget, p.dirtyKind
		branches := append([]git.BranchInfo(nil), p.branches...)
		recent := append([]string(nil), p.recent...)
		tags := append([]git.TagInfo(nil), p.tags...)
		loaded, busy, tab, selected := p.loaded, p.busy, p.tab, p.selected
		loading := p.loading && time.Since(p.loadStarted) >= 150*time.Millisecond
		busyName := p.busyName
		showBusy := p.busy && time.Since(p.busyStarted) >= 150*time.Millisecond
		p.mu.Unlock()

		if tab == "" {
			tab = branchTabLocal
		}
		if !advanced || !loaded {
			branches = nil
			for _, name := range state.Branches {
				branches = append(branches, git.BranchInfo{Name: name, Head: name == state.Branch})
			}
		}

		ps := branchPopoverGitPane(s, threadID)
		syncing := false
		if ps != nil {
			ps.mu.Lock()
			syncing = ps.syncing
			ps.mu.Unlock()
		}

		needle := strings.TrimSpace(query)
		exists := false
		var localsAll, remotesAll, wtAll []git.BranchInfo
		var locals, remotes, tagItems, wtItems, recentItems, otherLocals []branchPopoverItem
		byName := map[string]git.BranchInfo{}
		for _, b := range branches {
			if b.Name == needle {
				exists = true
			}
			if !b.Remote {
				byName[b.Name] = b
				localsAll = append(localsAll, b)
			} else {
				remotesAll = append(remotesAll, b)
			}
			if b.WorktreePath != "" {
				wtAll = append(wtAll, b)
			}
			if !branchMatches(b.Name, needle) {
				continue
			}
			item := branchPopoverItem{name: b.Name, kind: "local", branch: b}
			if b.Remote {
				item.kind = "remote"
				remotes = append(remotes, item)
			} else {
				locals = append(locals, item)
				if b.WorktreePath != "" {
					wtItems = append(wtItems, item)
				}
			}
		}
		if needle == "" {
			seenRecent := make(map[string]bool, len(recent))
			for _, name := range recent {
				if seenRecent[name] {
					continue
				}
				if b, ok := byName[name]; ok {
					seenRecent[name] = true
					recentItems = append(recentItems, branchPopoverItem{name: name, kind: "local", branch: b})
				}
			}
			for _, item := range locals {
				if !seenRecent[item.name] {
					otherLocals = append(otherLocals, item)
				}
			}
		}
		for _, t := range tags {
			if branchMatches(t.Name, needle) {
				tagItems = append(tagItems, branchPopoverItem{name: t.Name, kind: "tag"})
			}
		}

		var items []branchPopoverItem
		if needle != "" {
			if !exists {
				items = append(items, branchPopoverItem{name: needle, kind: "create"})
			}
			items = append(items, locals...)
			items = append(items, remotes...)
			items = append(items, tagItems...)
		} else {
			switch tab {
			case branchTabRemote:
				items = append(items, remotes...)
			case branchTabTag:
				items = append(items, tagItems...)
			case branchTabWT:
				items = append(items, wtItems...)
			default:
				items = append(items, recentItems...)
				items = append(items, otherLocals...)
			}
		}
		if selected >= len(items) {
			selected = 0
		}
		return branchSnap{
			state: state, query: query, failure: failure, retryBranch: retryBranch,
			edit: edit, editName: editName, confirm: confirm, menu: menu,
			createOpen: createOpen, createBase: createBase, createName: createName,
			dirtyTarget: dirtyTarget, dirtyKind: dirtyKind, branches: branches,
			recent: recent, tags: tags, loaded: loaded, busy: busy, tab: tab,
			selected: selected, loading: loading, busyName: busyName, showBusy: showBusy,
			syncing: syncing, items: items, recentItems: recentItems, otherLocals: otherLocals,
			remotes: remotes, tagItems: tagItems, wtItems: wtItems,
			localsCount: len(localsAll), remotesCount: len(remotesAll), tagsCount: len(tags), wtCount: len(wtAll),
			needle: needle,
		}
	}

	syncSignals := func() {
		sn := buildSnap()
		curSnap = sn
		if sn.confirm == "close" {
			openSig.Set(false)
			p.mu.Lock()
			p.confirm = ""
			p.mu.Unlock()
			publishHeaderBranchConfirm(s)
			return
		}
		if querySig.Peek() != sn.query {
			querySig.Set(sn.query)
		}
		createOpenSig.Set(sn.createOpen)
		if createNameSig.Peek() != sn.createName {
			createNameSig.Set(sn.createName)
		}
		createBaseSig.Set(sn.createBase)
		editSig.Set(sn.edit)
		if editNameSig.Peek() != sn.editName {
			editNameSig.Set(sn.editName)
		}
		tabSig.Set(sn.tab)
		selectedSig.Set(sn.selected)
		busySig.Set(sn.busy)
		syncingSig.Set(sn.syncing)
		listRevSig.Set(listRevSig.Peek() + 1)
		footerRevSig.Set(footerRevSig.Peek() + 1)
	}

	if s != nil {
		hs := getChatHeaderState(s)
		ui.Watch(func() struct{ pane, git uint64 } {
			return struct{ pane, git uint64 }{
				pane: gitPaneAreaSignal(s, "branch").Get(),
				git:  hs.gitSignal().Get(),
			}
		}, func(_, _ struct{ pane, git uint64 }) { syncSignals() })
	}

	runWithBranch := func(closeOnSuccess bool, branch, kind, toast string, op func(context.Context) error) {
		p.mu.Lock()
		if p.busy {
			p.mu.Unlock()
			return
		}
		p.busy = true
		p.busyName = branch
		p.busyStarted = time.Now()
		p.err = git.Failure{}
		p.retryBranch = ""
		p.mu.Unlock()
		invalidateGitPaneArea(s, "branch")
		time.AfterFunc(150*time.Millisecond, s.invalidate)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			err := op(ctx)
			p.mu.Lock()
			p.busy = false
			p.busyName = ""
			if err != nil {
				p.err = git.ClassifyError(err)
				if p.err.Kind == git.FailureWorktree {
					p.retryBranch = branch
					p.dirtyTarget = branch
					p.dirtyKind = kind
				}
			} else {
				p.dirtyTarget = ""
				p.dirtyKind = ""
				if closeOnSuccess {
					p.confirm = "close"
				}
			}
			p.mu.Unlock()
			if closeOnSuccess && err == nil {
				publishHeaderBranchConfirm(s)
			}
			if err == nil {
				if toast != "" {
					s.setToast(toast)
				}
				s.gitChanged(threadID)
				if !closeOnSuccess {
					loadBranchPopover(s, threadID, p)
				}
			}
			invalidateGitPaneArea(s, "branch")
		}()
	}

	applyChoose := func(item branchPopoverItem) {
		state := curSnap.state
		switch item.kind {
		case "create":
			runWithBranch(true, item.name, "local", locale.T("gitBranchCreated", "name", item.name), func(ctx context.Context) error {
				return s.client.GitCreateBranch(ctx, threadID, item.name)
			})
		case "remote":
			runWithBranch(true, item.name, item.kind, locale.T("gitBranchSwitched", "name", item.name), func(ctx context.Context) error {
				_, err := client.GitCheckoutRemoteBranch(ctx, threadID, item.name)
				return err
			})
		case "tag":
			runWithBranch(true, item.name, item.kind, locale.T("gitBranchSwitched", "name", item.name), func(ctx context.Context) error {
				return s.client.GitCheckout(ctx, threadID, item.name)
			})
		default:
			if branchOtherWorktree(item.branch, state.WorkDir) {
				runWithBranch(true, item.name, item.kind, locale.T("gitBranchSwitched", "name", item.name), func(ctx context.Context) error {
					return s.client.GitSwitchWorktree(ctx, threadID, item.branch.WorktreePath)
				})
			} else {
				runWithBranch(true, item.name, item.kind, locale.T("gitBranchSwitched", "name", item.name), func(ctx context.Context) error {
					return s.client.GitCheckout(ctx, threadID, item.name)
				})
			}
		}
	}

	choose := func(item branchPopoverItem) {
		sn := curSnap
		if sn.busy {
			return
		}
		if item.kind == "create" {
			applyChoose(item)
			return
		}
		current := item.kind == "local" && (item.branch.Head || item.name == sn.state.Branch)
		if current {
			p.mu.Lock()
			p.dirtyTarget = ""
			p.dirtyKind = ""
			p.retryBranch = ""
			p.err = git.Failure{}
			p.mu.Unlock()
			openSig.Set(false)
			return
		}
		if sn.state.Changes > 0 {
			p.mu.Lock()
			p.dirtyTarget = item.name
			p.dirtyKind = item.kind
			p.retryBranch = ""
			p.err = git.Failure{}
			p.mu.Unlock()
			invalidateGitPaneArea(s, "branch")
			return
		}
		applyChoose(item)
	}

	submitCreate := func(raw string) {
		sn := curSnap
		name := strings.TrimSpace(raw)
		if name == "" || sn.busy {
			return
		}
		base := sn.createBase
		p.mu.Lock()
		p.createOpen = false
		p.createBase = ""
		p.createName = ""
		p.mu.Unlock()
		syncSignals()
		if base != "" && advanced {
			runWithBranch(true, name, "local", locale.T("gitBranchCreated", "name", name), func(ctx context.Context) error {
				return client.GitCreateBranchAt(ctx, threadID, name, base, true)
			})
			return
		}
		runWithBranch(true, name, "local", locale.T("gitBranchCreated", "name", name), func(ctx context.Context) error {
			return s.client.GitCreateBranch(ctx, threadID, name)
		})
	}

	col := ui.Column().Key("git-branch-content")
	if withCard {
		col = popoverCard(col).Style(style.Width(max(280, min(width, 360))), style.MaxWidth(style.Percent(100)), style.BorderWidth(Hairline), style.BorderColor(ThemeBorder()))
	} else {
		col.Style(style.Dynamic(func() style.Attr {
			winW := c.Size().Get().Width
			w := width
			if winW > 0 {
				w = max(240, min(width, winW-Space6))
			}
			return style.Of(style.Width(w), style.MaxWidth(style.Percent(100)))
		}))
	}

	monoFont := branchPopoverMonoFont(s)
	col.Label(locale.T("gitBranchList")).Children(func() {
		// a. 搜索栏
		ui.Row().Key("git-branch-search-bar").Style(style.Width(style.Fill), style.Padding(Space2), style.Gap(Space1), style.Align(style.Center)).Children(func() {
			SearchField(TextFieldProps{
				Key:         "git-branch-search",
				Value:       querySig,
				Label:       locale.T("gitBranchSearchLabel"),
				Placeholder: locale.T("gitBranchSearchPlaceholder"),
				Grow:        true,
				AutoFocus:   !curSnap.createOpen && curSnap.edit == "",
				OnChange: func(v string) {
					p.mu.Lock()
					p.query = v
					p.selected = 0
					p.mu.Unlock()
					syncSignals()
				},
				OnKeyDown: func(k ui.TextKey) bool {
					switch k.Key {
					case ui.KeyEscape:
						openSig.Set(false)
						return true
					case ui.KeyUp:
						p.mu.Lock()
						if p.selected > 0 {
							p.selected--
						}
						sel := p.selected
						p.mu.Unlock()
						selectedSig.Set(sel)
						return true
					case ui.KeyDown:
						p.mu.Lock()
						if p.selected+1 < len(curSnap.items) {
							p.selected++
						}
						sel := p.selected
						p.mu.Unlock()
						selectedSig.Set(sel)
						return true
					case ui.KeyEnter:
						sel := selectedSig.Peek()
						if sel >= 0 && sel < len(curSnap.items) {
							choose(curSnap.items[sel])
						}
						return true
					}
					return false
				},
			}).Style(style.Radius(RadiusSM), style.MinWidth(0))
			ui.Box().Style(style.NoShrink(true)).Children(func() {
				IconButton(IconButtonProps{
					Key:      "git-branch-create-toggle",
					Icon:     IconPlus(),
					Label:    locale.T("gitBranchNew"),
					Tooltip:  locale.T("gitBranchNew"),
					Size:     ControlMD,
					Variant:  ButtonGhost,
					Active:   createOpenSig.Get,
					Disabled: busySig.Get,
					OnClick: func() {
						p.mu.Lock()
						p.createOpen = !p.createOpen
						p.createBase = ""
						if !p.createOpen {
							p.createName = ""
						}
						p.menu = ""
						p.mu.Unlock()
						syncSignals()
					},
				})
			})
		})
		branchPopoverDivider()

		// b. 内联新建表单（展开时渲染）
		ui.Show(createOpenSig.Get, func() {
			ui.Column().Key("git-branch-inline-create").Style(style.Width(style.Fill), style.Padding(Space2), style.Gap(Space2), style.Background(ThemeSurfaceMain())).Children(func() {
				TextField(TextFieldProps{
					Key:         "git-branch-create-input",
					Value:       createNameSig,
					Icon:        IconGitBranch(),
					Label:       locale.T("gitBranchNewNameLabel"),
					Placeholder: locale.T("gitBranchNewNamePlaceholder"),
					FillWidth:   true,
					AutoFocus:   true,
					Disabled:    busySig.Get,
					OnChange: func(v string) {
						p.mu.Lock()
						p.createName = v
						p.mu.Unlock()
					},
					OnKeyDown: func(k ui.TextKey) bool {
						switch k.Key {
						case ui.KeyEscape:
							p.mu.Lock()
							p.createOpen = false
							p.createBase = ""
							p.createName = ""
							p.mu.Unlock()
							syncSignals()
							return true
						case ui.KeyEnter:
							submitCreate(k.Text())
							return true
						}
						return false
					},
				}).Style(style.Radius(RadiusSM))
				ui.Row().Key("git-branch-create-actions").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space2)).Children(func() {
					ui.Text(func() string {
						baseLabel := createBaseSig.Get()
						if baseLabel == "" {
							baseLabel = curSnap.state.Branch
						}
						if baseLabel == "" {
							baseLabel = curSnap.state.Head
						}
						return locale.T("gitBranchBasedOn", "base", baseLabel)
					}).Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
					ui.Row().Key("git-branch-create-buttons").Style(style.Gap(Space1), style.NoShrink(true)).Children(func() {
						Button(ButtonOpts{
							Key:      "git-branch-create-cancel",
							Text:     locale.T("commonCancel"),
							Variant:  ButtonSecondary,
							Size:     ControlSM,
							Disabled: busySig.Get,
							OnClick: func() {
								p.mu.Lock()
								p.createOpen = false
								p.createBase = ""
								p.createName = ""
								p.mu.Unlock()
								syncSignals()
							},
						})
						Button(ButtonOpts{
							Key:      "git-branch-create-submit",
							Text:     locale.T("gitBranchCreateAndSwitch"),
							Variant:  ButtonPrimary,
							Size:     ControlSM,
							Disabled: func() bool { return busySig.Get() || strings.TrimSpace(createNameSig.Get()) == "" },
							OnClick:  func() { submitCreate(createNameSig.Peek()) },
						})
					})
				})
			})
			branchPopoverDivider()
		})

		// c. 当前分支同步条
		curBranchFn := func() string {
			listRevSig.Get()
			state := curSnap.state
			if state.Detached || state.Branch == "" {
				return state.Head
			}
			return state.Branch
		}
		syncStatusFn := func() string {
			listRevSig.Get()
			state := curSnap.state
			switch {
			case !state.HasUpstream && state.Changes > 0:
				return locale.T("gitBranchUnpublishedChanges", "count", state.Changes)
			case !state.HasUpstream:
				return locale.T("gitBranchUnpublished")
			case state.Ahead == 0 && state.Behind == 0 && state.Changes > 0:
				return locale.T("gitBranchUpToDateChanges", "count", state.Changes)
			case state.Ahead == 0 && state.Behind == 0:
				return locale.T("gitBranchUpToDate")
			case state.Changes > 0:
				return locale.T("gitBranchAheadBehindChanges", "ahead", state.Ahead, "behind", state.Behind, "count", state.Changes)
			default:
				return locale.T("gitBranchAheadBehind", "ahead", state.Ahead, "behind", state.Behind)
			}
		}
		syncBtnTextFn := func() string {
			listRevSig.Get()
			sn := curSnap
			if sn.syncing {
				return locale.T("gitSyncing")
			}
			syncLabel, _ := gitPaneSyncAction(sn.state)
			if !sn.state.HasUpstream {
				syncLabel = locale.T("gitBranchPublish")
			}
			return syncLabel
		}
		ui.Row().Key("git-branch-sync-strip").Style(style.Width(style.Fill), style.Padding(Space2, Space3), style.Gap(Space2), style.Align(style.Center), style.Background(ThemeOverlayHover())).Children(func() {
			ui.Column().Key("git-branch-sync-meta").Style(style.Grow(1), style.MinWidth(0), style.Gap(Space0)).Children(func() {
				ui.Row().Key("git-branch-sync-branch-row").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space1)).Children(func() {
					ui.Text(curBranchFn).Style(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(style.Weight(weightFor(600))), style.TextColor(ThemePrimaryText()), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
					ui.Box().Style(style.NoShrink(true)).Children(func() {
						IconButton(IconButtonProps{
							Key:      "git-branch-copy-current",
							Icon:     IconCopy(),
							Label:    locale.T("gitBranchCopyCurrent"),
							Tooltip:  locale.T("gitBranchCopyName"),
							Size:     ControlXS,
							Variant:  ButtonGhost,
							Disabled: func() bool { return curBranchFn() == "" },
							OnClick: func() {
								b := ui.Untrack(curBranchFn)
								c.WriteClipboard(b)
								s.setToast(locale.T("gitBranchCopied"))
							},
						})
					})
				})
				ui.Text(syncStatusFn).Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true), style.Ellipsis("…"))
			})
			ui.Box().Style(style.NoShrink(true)).Children(func() {
				ui.DynamicOn(syncBtnTextFn, func(syncBtnText string) {
					Button(ButtonOpts{
						Key:     "git-branch-sync-btn",
						Text:    syncBtnText,
						Icon:    IconRefreshCw(),
						Variant: ButtonPrimary,
						Size:    ControlSM,
						Loading: syncingSig.Get,
						Disabled: func() bool {
							listRevSig.Get()
							state := curSnap.state
							return busySig.Get() || state.WorkDir == "" || state.Detached
						},
						OnClick: func() {
							ps := branchPopoverGitPane(s, threadID)
							if ps != nil {
								_, syncAction := gitPaneSyncAction(curSnap.state)
								ps.run(syncAction)
							}
						},
					})
				})
			})
		})
		branchPopoverDivider()

		// d. 分段 Tab（搜索词为空时显示）
		ui.Show(func() bool { return strings.TrimSpace(querySig.Get()) == "" }, func() {
			tabs := []struct {
				id, label string
				countFn   func() int
			}{
				{branchTabLocal, locale.T("gitBranchTabLocal"), func() int { listRevSig.Get(); return curSnap.localsCount }},
				{branchTabRemote, locale.T("gitBranchTabRemote"), func() int { listRevSig.Get(); return curSnap.remotesCount }},
				{branchTabTag, locale.T("gitBranchTabTag"), func() int { listRevSig.Get(); return curSnap.tagsCount }},
				{branchTabWT, "Worktree", func() int { listRevSig.Get(); return curSnap.wtCount }},
			}
			ui.Row().Key("git-branch-tabs").Role(ui.RoleTabList).Style(style.Width(style.Fill), style.Padding(Space1, Space2), style.Gap(Space0), style.Align(style.Center)).Children(func() {
				for _, t := range tabs {
					tb := t
					tabBtn := ui.ButtonBase().Key("git-branch-tab-" + tb.id).
						Role(ui.RoleTab).
						Label(tb.label).
						Style(style.Dynamic(func() style.Attr {
							active := tabSig.Get() == tb.id
							st := style.Of(
								style.Height(ControlXS),
								style.Padding(0, Space2),
								style.Radius(RadiusSM),
								style.Gap(Space1),
								style.Align(style.Center), motionFeedback(),
							)
							if active {
								st = style.Of(st, style.Background(ThemeOverlaySelected()))
							} else {
								st = style.Of(st, style.Hover(style.Background(ThemeOverlayHover())))
							}
							return st
						})).
						OnClick(func() {
							p.mu.Lock()
							p.tab = tb.id
							p.selected = 0
							p.menu = ""
							p.mu.Unlock()
							syncSignals()
						})
					focusRing(tabBtn)
					tabBtn.Children(func() {
						ui.Text(tb.label).Style(style.Dynamic(func() style.Attr {
							active := tabSig.Get() == tb.id
							fg := ThemeSecondaryText()
							st := style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(fg), style.SingleLine(true))
							if active {
								st = style.Of(st, style.TextColor(ThemePrimaryText()))
								st = style.Of(st, style.FontWeight(style.Weight(weightFor(500))))
							}
							return st
						}))
						ui.Text(func() string { return strconv.Itoa(tb.countFn()) }).Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeTertiaryText()), style.SingleLine(true))
					})
				}
			})
			branchPopoverDivider()
		})

		// e. 列表
		type branchListEntry struct {
			isLabel  bool
			title    string
			item     branchPopoverItem
			idx      int
			current  bool
			editing  bool
			showBusy bool
			busy     bool
			menuOpen bool
			workDir  string
			needle   string
		}
		listModeMemo := ui.NewMemo(func() string {
			listRevSig.Get()
			sn := curSnap
			if sn.loading && !sn.loaded {
				return "loading"
			}
			if len(sn.items) == 0 && sn.needle == "" {
				return "empty"
			}
			return "list"
		})
		listEntriesMemo := ui.NewMemoFunc(func() []branchListEntry {
			listRevSig.Get()
			sn := curSnap
			if (sn.loading && !sn.loaded) || (len(sn.items) == 0 && sn.needle == "") {
				return nil
			}
			state := sn.state
			var out []branchListEntry
			idx := 0
			addItem := func(item branchPopoverItem) {
				key := fmt.Sprintf("branch-%s-%s-%d", item.kind, item.name, idx)
				out = append(out, branchListEntry{
					item:     item,
					idx:      idx,
					current:  item.kind == "local" && (item.branch.Head || item.name == state.Branch),
					editing:  item.kind == "local" && sn.edit == "rename:"+item.name,
					showBusy: sn.showBusy && sn.busyName == item.name,
					busy:     sn.busy,
					menuOpen: sn.menu == key,
					workDir:  state.WorkDir,
					needle:   sn.needle,
				})
				idx++
			}
			if sn.needle == "" && sn.tab == branchTabLocal {
				if len(sn.recentItems) > 0 {
					out = append(out, branchListEntry{isLabel: true, title: locale.T("gitBranchRecent")})
					for _, item := range sn.recentItems {
						addItem(item)
					}
					if len(sn.otherLocals) > 0 {
						out = append(out, branchListEntry{isLabel: true, title: locale.T("gitBranchAllLocal")})
					}
				}
				for _, item := range sn.otherLocals {
					addItem(item)
				}
			} else {
				for _, item := range sn.items {
					addItem(item)
				}
			}
			return out
		}, slices.Equal)

		ui.ScrollView().Key("git-branch-list-scroll").Label(locale.T("gitBranch")).Style(style.Width(style.Fill), style.MaxHeight(branchPopoverListMaxHeight)).Children(func() {
			ui.Column().Key("git-branch-list").Style(style.Width(style.Fill), style.Padding(Space1), style.Gap(Space0)).Children(func() {
				ui.Show(func() bool { return listModeMemo.Get() == "loading" }, func() {
					ui.Row().Key("git-branch-loading").Style(style.Width(style.Fill), style.Padding(Space2), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						LoadingIndicator(nil, locale.T("gitLoadingDots"), IconSM)
					})
				})
				ui.Show(func() bool { return listModeMemo.Get() == "empty" }, func() {
					ui.Row().Key("git-branch-empty").Style(style.Width(style.Fill), style.Padding(Space4), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						ui.Text(locale.T("gitNoMatches")).Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeTertiaryText()))
					})
				})
				ui.For(listEntriesMemo, func(e branchListEntry) string {
					if e.isLabel {
						return "label:" + e.title
					}
					return e.item.kind + ":" + e.item.name
				}, func(e branchListEntry) {
					if e.isLabel {
						ui.Row().Key("branch-group-label-"+e.title).Style(style.Width(style.Fill), style.Padding(Space1, Space2)).Children(func() {
							ui.Text(e.title).Style(style.FontSize(uiFont(TypeCaption)), style.FontWeight(style.Weight(weightFor(500))), style.TextColor(ThemeTertiaryText()), style.SingleLine(true))
						})
						return
					}
					item := e.item
					idx := e.idx
					key := fmt.Sprintf("branch-%s-%s-%d", item.kind, item.name, idx)
					if item.kind == "create" {
						menuRow(menuRowProps{
							Key:         key,
							Label:       locale.T("gitBranchCreateNamed", "name", item.name),
							Icon:        IconPlus(),
							Title:       locale.T("gitBranchCreateQuoted", "name", item.name),
							Trailing:    "Enter",
							Highlighted: func() bool { return idx == selectedSig.Get() },
							Disabled:    e.busy,
							OnClick:     func() { choose(item) },
						})
						return
					}
					if e.editing {
						ui.Row().Key(key+"-rename").Style(style.Width(style.Fill), style.Padding(Space0, Space1)).Children(func() {
							TextField(TextFieldProps{
								Key:         "branch-rename-input",
								Value:       editNameSig,
								Label:       locale.T("gitBranchRenameLabel", "name", item.name),
								Placeholder: locale.T("gitBranchNewNameLabel"),
								FillWidth:   true,
								AutoFocus:   true,
								Disabled:    busySig.Get,
								OnChange: func(v string) {
									p.mu.Lock()
									p.editName = v
									p.mu.Unlock()
								},
								OnKeyDown: func(k ui.TextKey) bool {
									if k.Key == ui.KeyEscape {
										p.mu.Lock()
										p.edit = ""
										p.mu.Unlock()
										syncSignals()
										return true
									}
									if k.Key == ui.KeyEnter {
										next := strings.TrimSpace(k.Text())
										if next != "" {
											oldName := item.name
											p.mu.Lock()
											p.edit = ""
											p.mu.Unlock()
											syncSignals()
											runWithBranch(false, oldName, "local", locale.T("gitBranchRenamed", "name", next), func(ctx context.Context) error {
												return client.GitBranchRename(ctx, threadID, oldName, next)
											})
										}
										return true
									}
									return false
								},
							}).Style(style.Radius(RadiusSM))
						})
						return
					}
					current := e.current
					type rowAction struct {
						label  string
						danger bool
						run    func()
					}
					var actions []rowAction
					if item.kind == "local" && advanced {
						actions = append(actions,
							rowAction{label: locale.T("gitBranchNewFromHere"), run: func() {
								p.mu.Lock()
								p.createOpen = true
								p.createBase = item.name
								p.createName = item.name + "-copy"
								p.menu = ""
								p.mu.Unlock()
								syncSignals()
							}},
							rowAction{label: locale.T("gitBranchCopyName"), run: func() {
								c.WriteClipboard(item.name)
								s.setToast(locale.T("gitBranchCopied"))
							}},
							rowAction{label: locale.T("commonRename"), run: func() {
								p.mu.Lock()
								p.edit = "rename:" + item.name
								p.editName = item.name
								p.menu = ""
								p.mu.Unlock()
								syncSignals()
							}},
						)
						if !current {
							actions = append(actions,
								rowAction{label: locale.T("gitDeleteDots"), danger: true, run: func() {
									p.mu.Lock()
									p.menu = ""
									p.confirm = "delete-branch:" + item.name
									p.mu.Unlock()
									openSig.Set(false)
									publishHeaderBranchConfirm(s)
									invalidateGitPaneArea(s, "branch")
								}},
								rowAction{label: locale.T("gitBranchMergeIntoCurrent"), run: func() {
									runWithBranch(false, item.name, item.kind, locale.T("gitBranchMerged", "name", item.name), func(ctx context.Context) error {
										return s.client.GitMergeFrom(ctx, threadID, item.name)
									})
								}},
								rowAction{label: locale.T("gitBranchRebaseCurrentOnto"), run: func() {
									runWithBranch(false, item.name, item.kind, locale.T("gitBranchRebased", "name", item.name), func(ctx context.Context) error {
										return client.GitRebase(ctx, threadID, item.name)
									})
								}},
							)
						}
					}

					rowHoverSig := ui.NewSignal(false)
					moreHoverSig := ui.NewSignal(false)
					menuOpenSig := ui.NewSignal(e.menuOpen)
					row := ui.Row().Key(key + "-row").Style(style.Dynamic(func() style.Attr {
						sel := idx == selectedSig.Get()
						st := style.Of(
							style.Width(style.Fill),
							style.Height(RowHeight),
							style.Align(style.Center),
							style.Radius(RadiusSM), motionFeedback(),
						)
						switch {
						case sel && e.needle != "":
							st = style.Of(st, style.Background(ThemeHover()))
						case current:
							st = style.Of(st, style.Background(ThemeSelected()))
						case sel:
							st = style.Of(st, style.Background(ThemeHover()))
						default:
							st = style.Of(st, style.Hover(style.Background(ThemeHover())))
						}
						return st
					})).OnHover(rowHoverSig.Set)
					row.Children(func() {
						btn := ui.ButtonBase().Key(key).Label(locale.T("gitBranchSwitchTo", "name", item.name)).Disabled(busySig.Get).Style(style.Dynamic(func() style.Attr {
							off := busySig.Get()
							st := style.Of(
								style.Grow(1),
								style.MinWidth(0),
								style.Height(RowHeight),
								style.Padding(0, Space2),
								style.Justify(style.Start),
							)
							still := reduceMotion()
							if !still {
								st = style.Of(st, motionStyle(buttonMotionStyle))
								st = style.Of(st, style.Pose(style.Transform{Scale: 1}))
							}
							if !off && !still {
								st = style.Of(st, style.Pressed(style.Scale(buttonPressScale)))
							}
							return st
						}))
						btn.OnClick(func() { choose(item) })
						if len(actions) > 0 {
							btn.ContextMenu(func(m *ui.Menu) {
								for _, a := range actions {
									act := a
									m.Item(act.label).Disabled(busySig.Peek()).OnClick(act.run)
								}
							})
						}
						btn.Children(func() {
							ui.Row().Key(key+"-text").Style(style.Width(style.Fill), style.MinWidth(0), style.Align(style.Center), style.Gap(Space2)).Children(func() {
								ui.Box().Key(key+"-check-slot").Style(style.Width(IconSM), style.Height(IconSM), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
									if current {
										ui.Icon(IconCheck()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeAccent()))
									}
								})
								ui.Text(item.name).Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemePrimaryText()), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
								if e.showBusy {
									LoadingIndicator(nil, "", IconSM)
								}
								if branchOtherWorktree(item.branch, e.workDir) {
									ui.Row().Key(key+"-wt-badge").Style(style.Padding(0, Space1), style.Radius(RadiusXS), style.Background(ThemeOverlayHover()), style.NoShrink(true)).Tooltip(item.branch.WorktreePath).Children(func() {
										ui.Text("WT").Style(style.Font(monoFont), style.FontSize(uiFont(TypeMicro)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
									})
								}
								if item.branch.Ahead > 0 {
									ui.Textf("↑%d", item.branch.Ahead).Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSuccess()), style.NoShrink(true))
								}
								if item.branch.Behind > 0 {
									ui.Textf("↓%d", item.branch.Behind).Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeWarning()), style.NoShrink(true))
								}
								if item.branch.UpstreamGone {
									ui.Icon(IconAlertTriangle()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeWarning())).Tooltip(locale.T("gitBranchUpstreamGone"))
								}
							})
						})
						if len(actions) > 0 {
							ui.Watch(menuOpenSig.Get, func(on, _ bool) {
								p.mu.Lock()
								if on {
									p.menu = key
								} else if p.menu == key {
									p.menu = ""
								}
								p.mu.Unlock()
							})
							moreWrap := ui.Box().Style(style.Dynamic(func() style.Attr {
								st := style.NoShrink(true)
								if !rowHoverSig.Get() && !moreHoverSig.Get() && !menuOpenSig.Get() {
									st = style.Of(st, style.Opacity(0))
								}
								return st
							})).OnHover(moreHoverSig.Set)
							var moreBtn ui.Element
							moreWrap.Children(func() {
								moreBtn = IconButton(IconButtonProps{Key: key + "-more", Icon: IconMoreHorizontal(), Label: locale.T("gitBranchActionsFor", "name", item.name), Disabled: busySig.Get, Variant: ButtonGhost, Size: ControlSM, OnClick: func() {
									menuOpenSig.Set(true)
								}})
							})
							appPopover(moreBtn, menuOpenSig, func() {
								menuOpenSig.Set(false)
							}, func() {
								popoverCard(ui.Column().Key(key+"-menu-content")).Style(style.Padding(Space1), style.Gap(Space0)).FocusGroup(ui.Vertical).Children(func() {
									for _, a := range actions {
										act := a
										menuRow(menuRowProps{
											Key:      key + act.label,
											Label:    a.label,
											Title:    a.label,
											Danger:   a.danger,
											Disabled: e.busy,
											OnClick:  func() { menuOpenSig.Set(false); act.run() },
										})
									}
								})
							})
						}
					})
				})
			})
		})

		// f. 脏工作区提示条
		dirtyTargetFn := func() (string, string) {
			listRevSig.Get()
			sn := curSnap
			target := sn.dirtyTarget
			kind := sn.dirtyKind
			if target == "" && sn.failure.Kind == git.FailureWorktree {
				target = sn.retryBranch
			}
			return target, kind
		}
		ui.Show(func() bool {
			target, _ := dirtyTargetFn()
			return target != ""
		}, func() {
			push, canPush := s.client.(gitStashPushClient)
			stash, canPop := s.client.(gitStashClient)
			ui.Column().Key("git-branch-dirty-alert").Style(style.Width(style.Fill), style.Padding(Space1)).Children(func() {
				ui.Column().Key("git-branch-dirty-box").
					Style(style.Width(style.Fill), style.Padding(Space2), style.Gap(Space2), style.Radius(RadiusMD), style.Background(ThemeWarning().Alpha(branchPopoverDirtyBgAlpha)), style.BorderWidth(Hairline), style.BorderColor(ThemeWarning().Alpha(branchPopoverDirtyLineAlpha))).
					Children(func() {
						ui.Text(func() string {
							target, _ := dirtyTargetFn()
							changes := curSnap.state.Changes
							if changes > 0 {
								return locale.T("gitBranchDirtyAlertCount", "count", changes, "target", target)
							}
							return locale.T("gitBranchDirtyAlert", "target", target)
						}).Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemePrimaryText()))
						ui.Row().Key("git-branch-dirty-actions").Style(style.Gap(Space2), style.Align(style.Center)).Children(func() {
							Button(ButtonOpts{
								Key:      "branch-stash-switch",
								Text:     locale.T("gitBranchStashAndSwitch"),
								Variant:  ButtonPrimary,
								Size:     ControlSM,
								Disabled: func() bool { return busySig.Get() || !canPush || !canPop },
								OnClick: func() {
									pair := ui.Untrack(func() struct{ target, kind string } {
										t, k := dirtyTargetFn()
										return struct{ target, kind string }{t, k}
									})
									alertTarget, alertKind := pair.target, pair.kind
									runWithBranch(true, alertTarget, alertKind, "", func(ctx context.Context) error {
										if err := push.GitStashPush(ctx, threadID, gitSwitchStashMarker); err != nil {
											return err
										}
										var checkoutErr error
										if alertKind == "remote" && advanced {
											_, checkoutErr = client.GitCheckoutRemoteBranch(ctx, threadID, alertTarget)
										} else {
											checkoutErr = s.client.GitCheckout(ctx, threadID, alertTarget)
										}
										if checkoutErr != nil {
											if popErr := stash.GitStashPopAt(ctx, threadID, 0); popErr != nil {
												s.setToast(locale.T("gitBranchStashRestoreFailed"))
											}
											return checkoutErr
										}
										s.setToast(locale.T("gitBranchStashedAndSwitched"))
										return nil
									})
								},
							})
							Button(ButtonOpts{
								Key:      "branch-dirty-view-changes",
								Text:     locale.T("gitViewChanges"),
								Variant:  ButtonSecondary,
								Size:     ControlSM,
								Disabled: busySig.Get,
								OnClick: func() {
									p.mu.Lock()
									p.dirtyTarget = ""
									p.dirtyKind = ""
									p.retryBranch = ""
									p.err = git.Failure{}
									p.mu.Unlock()
									openSig.Set(false)
									inspectorSelect(s, sidePaneGitID, false)
								},
							})
						})
					})
			})
		})
		ui.Show(func() bool {
			target, _ := dirtyTargetFn()
			return target == "" && curSnap.failure.Title != "" && curSnap.failure.Kind != git.FailureWorktree
		}, func() {
			errTitleMemo := ui.NewMemo(func() string {
				listRevSig.Get()
				return curSnap.failure.Title
			})
			errHintMemo := ui.NewMemo(func() string {
				listRevSig.Get()
				return curSnap.failure.Hint
			})
			ui.Column().Key("git-branch-error-wrap").Style(style.Width(style.Fill), style.Padding(Space1, Space2), style.Gap(Space1)).Children(func() {
				ui.DynamicOn(errTitleMemo.Get, func(title string) {
					renderGitError("branch-error", title)
				})
				ui.Show(func() bool { return errHintMemo.Get() != "" }, func() {
					ui.Text(errHintMemo).Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))
				})
			})
		})

		// g. 底部
		branchPopoverDivider()
		showPRRowMemo := ui.NewMemo(func() bool {
			footerRevSig.Get()
			_, prOK := s.prClient()
			return prOK && strings.TrimSpace(curSnap.state.RemoteURL) != ""
		})
		prTrailingMemo := ui.NewMemo(func() string {
			footerRevSig.Get()
			pr, prLoaded := s.headerGitPR(threadID)
			if prLoaded && pr != nil && strings.EqualFold(strings.TrimSpace(pr.State), "open") {
				return fmt.Sprintf("#%d", pr.Number)
			}
			return ""
		})
		ui.Column().Key("git-branch-footer").Style(style.Width(style.Fill), style.Padding(Space1)).Children(func() {
			// 客户端不支持 PR 时点击只会打开报错的空弹窗，所以不渲染
			ui.Show(showPRRowMemo, func() {
				ui.DynamicOn(prTrailingMemo.Get, func(trailing string) {
					menuRow(menuRowProps{
						Key:      "git-branch-open-pr",
						Icon:     IconGitPullRequest(),
						Title:    locale.T("gitViewPR"),
						Trailing: trailing,
						OnClick: func() {
							pr, prLoaded := s.headerGitPR(threadID)
							openPR := prLoaded && pr != nil && strings.EqualFold(strings.TrimSpace(pr.State), "open")
							openSig.Set(false)
							s.openGitPRDialog()
							if openPR {
								s.selectGitPR(pr.Number)
							}
						},
					})
				})
			})
			menuRow(menuRowProps{
				Key:      "git-branch-open-pane",
				Icon:     IconPanelRight(),
				Title:    locale.T("gitOpenPane"),
				Trailing: "⇧⌘G",
				OnClick: func() {
					openSig.Set(false)
					inspectorSelect(s, sidePaneGitID, false)
				},
			})
		})
	})
}

// renderGitBranchConfirmDialog 在浮层外部渲染分支删除确认框，保证关闭浮层后 DialogBase 仍能显示。
func renderGitBranchConfirmDialog(s *chatState, threadID string) {
	if s == nil || threadID == "" {
		return
	}
	client, advanced := s.client.(gitBranchClient)
	if !advanced {
		return
	}
	p := branchPopoverFor(s, threadID)
	p.mu.Lock()
	confirm := p.confirm
	p.mu.Unlock()

	var kind, name, confirmLabel, confirmTitle string
	switch {
	case strings.HasPrefix(confirm, "delete-branch:"):
		kind = "delete-branch"
		name = strings.TrimPrefix(confirm, "delete-branch:")
		confirmLabel = locale.T("commonDelete")
		confirmTitle = locale.T("gitBranchDeleteConfirmTitle", "name", name)
	case strings.HasPrefix(confirm, "force-branch:"):
		kind = "force-branch"
		name = strings.TrimPrefix(confirm, "force-branch:")
		confirmLabel = locale.T("gitForceDelete")
		confirmTitle = locale.T("gitBranchForceDeleteConfirmTitle", "name", name)
	case strings.HasPrefix(confirm, "tag:"):
		kind = "tag"
		name = strings.TrimPrefix(confirm, "tag:")
		confirmLabel = locale.T("commonDelete")
		confirmTitle = locale.T("gitTagDeleteConfirmTitle", "name", name)
	}

	if kind == "" {
		RenderConfirmDialog(ConfirmDialog{Key: "git-branch-confirm"})
		return
	}
	dialogOpen := ui.NewSignal(true)
	cancelConfirm := func() {
		dialogOpen.Set(false)
		p.mu.Lock()
		p.confirm = ""
		p.mu.Unlock()
		publishHeaderBranchConfirm(s)
		invalidateGitPaneArea(s, "branch")
	}

	RenderConfirmDialog(ConfirmDialog{
		Key:             "git-branch-confirm",
		Open:            dialogOpen,
		Tone:            ConfirmDanger,
		Title:           confirmTitle,
		ConfirmLabel:    confirmLabel,
		CancelLabel:     locale.T("commonCancel"),
		CancelAutoFocus: true,
		OnConfirm: func() {
			cancelConfirm()
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				var err error
				switch kind {
				case "delete-branch":
					err = client.GitBranchDelete(ctx, threadID, name, false)
					if branchDeleteNeedsForce(err) {
						p.mu.Lock()
						p.confirm = "force-branch:" + name
						p.mu.Unlock()
						publishHeaderBranchConfirm(s)
						invalidateGitPaneArea(s, "branch")
						return
					}
				case "force-branch":
					err = client.GitBranchDelete(ctx, threadID, name, true)
				case "tag":
					err = client.GitTagDelete(ctx, threadID, name)
				}
				if err != nil {
					s.setToast(locale.T("gitDeleteFailed", "err", err.Error()))
				} else {
					s.setToast(locale.T("gitDeletedItem", "name", name))
					s.gitChanged(threadID)
					loadBranchPopover(s, threadID, p)
				}
				invalidateGitPaneArea(s, "branch")
			}()
		},
		OnCancel: cancelConfirm,
	})
}

func init() {
	gitPaneBranchPopover = func(s *chatState, threadID string, width float32, open *ui.Signal[bool]) {
		renderGitBranchPopoverBodySig(s, threadID, width, open, true)
	}
}
