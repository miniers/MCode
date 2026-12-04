package mcodeui

import (
	"context"
	"fmt"
	"path/filepath"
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
	time.AfterFunc(150*time.Millisecond, s.invalidate)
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
		s.invalidate()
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
	ui.Box().Style(ui.Style{Height: style.Px(Hairline), Width: style.Fill, Background: ThemeHairline()})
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

func renderGitBranchPopoverContent(s *chatState, threadID string, width float32, open *bool) {
	renderGitBranchPopoverBody(s, threadID, width, open, false)
}

func renderGitBranchPopoverBody(s *chatState, threadID string, width float32, open *bool, withCard bool) {
	c := ui.Current()
	p := branchPopoverFor(s, threadID)
	client, advanced := s.client.(gitBranchClient)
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
		s.invalidate()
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
			if err == nil {
				if toast != "" {
					s.setToast(toast)
				}
				s.gitChanged(threadID)
				if !closeOnSuccess {
					loadBranchPopover(s, threadID, p)
				}
			}
			s.invalidate()
		}()
	}

	if confirm == "close" {
		*open = false
		p.mu.Lock()
		p.confirm = ""
		p.mu.Unlock()
		return
	}

	applyChoose := func(item branchPopoverItem) {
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
		if busy {
			return
		}
		if item.kind == "create" {
			applyChoose(item)
			return
		}
		current := item.kind == "local" && (item.branch.Head || item.name == state.Branch)
		if current {
			p.mu.Lock()
			p.dirtyTarget = ""
			p.dirtyKind = ""
			p.retryBranch = ""
			p.err = git.Failure{}
			p.mu.Unlock()
			*open = false
			return
		}
		if state.Changes > 0 {
			p.mu.Lock()
			p.dirtyTarget = item.name
			p.dirtyKind = item.kind
			p.retryBranch = ""
			p.err = git.Failure{}
			p.mu.Unlock()
			s.invalidate()
			return
		}
		applyChoose(item)
	}

	submitCreate := func(raw string) {
		name := strings.TrimSpace(raw)
		if name == "" || busy {
			return
		}
		base := createBase
		p.mu.Lock()
		p.createOpen = false
		p.createBase = ""
		p.createName = ""
		p.mu.Unlock()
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

	_, winW := c.Size()
	col := ui.Column().Key("git-branch-content")
	if withCard {
		col = popoverCard(col).Style(ui.Style{Width: style.Px(max(280, min(width, 360))), BorderWidth: Hairline, BorderColor: ThemeBorder()})
	} else {
		w := width
		if winW > 0 {
			w = max(240, min(width, winW-Space6))
		}
		// TODO(mygo 1.0): .Width is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		col.Width(w)
	}

	monoFont := branchPopoverMonoFont(s)
	// TODO(mygo 1.0): .MaxWidthPercent is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	col.Label(locale.T("gitBranchList")).MaxWidthPercent(100).Children(func() {
		// a. 搜索栏
		ui.Row().Key("git-branch-search-bar").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space2), Gap: Space1, Align: style.Center}).Children(func() {
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			SearchField(TextFieldProps{
				Key:         "git-branch-search",
				Value:       &query,
				Label:       locale.T("gitBranchSearchLabel"),
				Placeholder: locale.T("gitBranchSearchPlaceholder"),
				Grow:        true,
				AutoFocus:   !createOpen && edit == "",
				OnChange: func(v string) {
					p.mu.Lock()
					p.query = v
					p.selected = 0
					p.mu.Unlock()
				},
				OnKeyDown: func(k ui.TextKey) bool {
					switch k.Key {
					case ui.KeyEscape:
						*open = false
						return true
					case ui.KeyUp:
						p.mu.Lock()
						if p.selected > 0 {
							p.selected--
						}
						p.mu.Unlock()
						return true
					case ui.KeyDown:
						p.mu.Lock()
						if p.selected+1 < len(items) {
							p.selected++
						}
						p.mu.Unlock()
						return true
					case ui.KeyEnter:
						if len(items) > 0 {
							choose(items[selected])
						}
						return true
					}
					return false
				},
			}).Style(ui.Style{Radius: RadiusSM, MinWidth: style.Px(0)}).Shrink(1)
			IconButton(IconButtonProps{
				Key:      "git-branch-create-toggle",
				Icon:     IconPlus(),
				Label:    locale.T("gitBranchNew"),
				Tooltip:  locale.T("gitBranchNew"),
				Size:     ControlMD,
				Variant:  ButtonGhost,
				Active:   createOpen,
				Disabled: busy,
				OnClick: func() {
					p.mu.Lock()
					p.createOpen = !p.createOpen
					p.createBase = ""
					if !p.createOpen {
						p.createName = ""
					}
					p.menu = ""
					p.mu.Unlock()
				},
			}).Style(ui.Style{NoShrink: true})
		})
		branchPopoverDivider()

		// b. 内联新建表单（展开时渲染）
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if createOpen {
			ui.Column().Key("git-branch-inline-create").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space2), Gap: Space2, Background: ThemeSurfaceMain()}).Children(func() {
				TextField(TextFieldProps{
					Key:         "git-branch-create-input",
					Value:       &createName,
					Icon:        IconGitBranch(),
					Label:       locale.T("gitBranchNewNameLabel"),
					Placeholder: locale.T("gitBranchNewNamePlaceholder"),
					FillWidth:   true,
					AutoFocus:   true,
					Disabled:    busy,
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
							return true
						case ui.KeyEnter:
							submitCreate(k.Text())
							return true
						}
						return false
					},
				}).Style(ui.Style{Radius: RadiusSM})
				ui.Row().Key("git-branch-create-actions").Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space2}).Children(func() {
					baseLabel := createBase
					if baseLabel == "" {
						baseLabel = state.Branch
					}
					if baseLabel == "" {
						baseLabel = state.Head
					}
					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					ui.Text(locale.T("gitBranchBasedOn", "base", baseLabel)).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxLines: 1, Ellipsis: "…", Grow: 1, MinWidth: style.Px(0)}).Shrink(1)
					ui.Row().Key("git-branch-create-buttons").Style(ui.Style{Gap: Space1, NoShrink: true}).Children(func() {
						Button(ButtonOpts{
							Key:      "git-branch-create-cancel",
							Text:     locale.T("commonCancel"),
							Variant:  ButtonSecondary,
							Size:     ControlSM,
							Disabled: busy,
							OnClick: func() {
								p.mu.Lock()
								p.createOpen = false
								p.createBase = ""
								p.createName = ""
								p.mu.Unlock()
							},
						})
						Button(ButtonOpts{
							Key:      "git-branch-create-submit",
							Text:     locale.T("gitBranchCreateAndSwitch"),
							Variant:  ButtonPrimary,
							Size:     ControlSM,
							Disabled: busy || strings.TrimSpace(createName) == "",
							OnClick:  func() { submitCreate(createName) },
						})
					})
				})
			})
			branchPopoverDivider()
		}

		// c. 当前分支同步条
		curBranch := state.Branch
		if state.Detached || curBranch == "" {
			curBranch = state.Head
		}
		syncLabel, syncAction := gitPaneSyncAction(state)
		if !state.HasUpstream {
			syncLabel = locale.T("gitBranchPublish")
		}
		ps := branchPopoverGitPane(s, threadID)
		syncing := false
		if ps != nil {
			ps.mu.Lock()
			syncing = ps.syncing
			ps.mu.Unlock()
		}
		syncBtnText := syncLabel
		if syncing {
			syncBtnText = locale.T("gitSyncing")
		}
		var syncStatus string
		switch {
		case !state.HasUpstream && state.Changes > 0:
			syncStatus = locale.T("gitBranchUnpublishedChanges", "count", state.Changes)
		case !state.HasUpstream:
			syncStatus = locale.T("gitBranchUnpublished")
		case state.Ahead == 0 && state.Behind == 0 && state.Changes > 0:
			syncStatus = locale.T("gitBranchUpToDateChanges", "count", state.Changes)
		case state.Ahead == 0 && state.Behind == 0:
			syncStatus = locale.T("gitBranchUpToDate")
		case state.Changes > 0:
			syncStatus = locale.T("gitBranchAheadBehindChanges", "ahead", state.Ahead, "behind", state.Behind, "count", state.Changes)
		default:
			syncStatus = locale.T("gitBranchAheadBehind", "ahead", state.Ahead, "behind", state.Behind)
		}
		ui.Row().Key("git-branch-sync-strip").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space2, Space3), Gap: Space2, Align: style.Center, Background: ThemeOverlayHover()}).Children(func() {
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			ui.Column().Key("git-branch-sync-meta").Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Gap: Space0}).Shrink(1).Children(func() {
				ui.Row().Key("git-branch-sync-branch-row").Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space1}).Children(func() {
					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					ui.Text(curBranch).Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: style.Weight(weightFor(600)), TextColor: ThemePrimaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: style.Px(0)}).Shrink(1)
					IconButton(IconButtonProps{
						Key:      "git-branch-copy-current",
						Icon:     IconCopy(),
						Label:    locale.T("gitBranchCopyCurrent"),
						Tooltip:  locale.T("gitBranchCopyName"),
						Size:     ControlXS,
						Variant:  ButtonGhost,
						Disabled: curBranch == "",
						OnClick: func() {
							c.WriteClipboard(curBranch)
							s.setToast(locale.T("gitBranchCopied"))
						},
					}).Style(ui.Style{NoShrink: true})
				})
				ui.Text(syncStatus).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxLines: 1, Ellipsis: "…"})
			})
			Button(ButtonOpts{
				Key:      "git-branch-sync-btn",
				Text:     syncBtnText,
				Icon:     IconRefreshCw(),
				Variant:  ButtonPrimary,
				Size:     ControlSM,
				Loading:  syncing,
				Disabled: busy || state.WorkDir == "" || state.Detached,
				OnClick: func() {
					if ps != nil {
						ps.run(syncAction)
					}
				},
			}).Style(ui.Style{NoShrink: true})
		})
		branchPopoverDivider()

		// d. 分段 Tab（搜索词为空时显示）
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if needle == "" {
			tabs := []struct {
				id, label string
				count     int
			}{
				{branchTabLocal, locale.T("gitBranchTabLocal"), len(localsAll)},
				{branchTabRemote, locale.T("gitBranchTabRemote"), len(remotesAll)},
				{branchTabTag, locale.T("gitBranchTabTag"), len(tags)},
				{branchTabWT, "Worktree", len(wtAll)},
			}
			ui.Row().Key("git-branch-tabs").Role(ui.RoleTabList).Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space1, Space2), Gap: Space0, Align: style.Center}).Children(func() {
				for _, tb := range tabs {
					tb := tb
					active := tab == tb.id
					// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
					// TODO(mygo 1.0): .Selected is not in 1.0: see docs/ui/migration.md
					tabBtn := ui.ButtonBase().Key("git-branch-tab-" + tb.id).
						Role(ui.RoleTab).
						Label(tb.label).
						Selected(active).
						Style(ui.Style{Height: style.Px(ControlXS), Padding: style.Pad(
							0, Space2), Radius: RadiusSM, Gap: Space1, Align: style.Center}).
						Transition(motionFeedback()).
						OnClick(func() {
							p.mu.Lock()
							p.tab = tb.id
							p.selected = 0
							p.menu = ""
							p.mu.Unlock()
						})
					fg := ThemeSecondaryText()
					// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
					if active {
						// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						tabBtn.Background(ThemeOverlaySelected())
						fg = ThemePrimaryText()
					} else if tabBtn.Hovered() {
						// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						tabBtn.Background(ThemeOverlayHover())
						fg = ThemePrimaryText()
					}
					focusRing(tabBtn)
					tabBtn.Children(func() {
						label := ui.Text(tb.label).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: fg, MaxLines: 1})
						if active {
							// TODO(mygo 1.0): .FontWeight is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							label.FontWeight(weightFor(500))
						}
						ui.Text(strconv.Itoa(tb.count)).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1})
					})
				}
			})
			branchPopoverDivider()
		}

		// e. 列表
		ui.ScrollView().Key("git-branch-list-scroll").Label(locale.T("gitBranch")).Style(ui.Style{Width: style.Fill, MaxHeight: style.Px(branchPopoverListMaxHeight)}).Children(func() {
			ui.Column().Key("git-branch-list").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space1), Gap: Space0}).Children(func() {
				index := 0
				renderGroupLabel := func(title string) {
					ui.Row().Key("branch-group-label-" + title).Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space1, Space2)}).Children(func() {
						ui.Text(title).Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: style.Weight(weightFor(500)), TextColor: ThemeTertiaryText(), MaxLines: 1})
					})
				}
				renderItem := func(item branchPopoverItem) {
					idx := index
					index++
					key := fmt.Sprintf("branch-%s-%s-%d", item.kind, item.name, idx)
					if item.kind == "create" {
						menuRow(menuRowProps{
							Key:         key,
							Label:       locale.T("gitBranchCreateNamed", "name", item.name),
							Icon:        IconPlus(),
							Title:       locale.T("gitBranchCreateQuoted", "name", item.name),
							Trailing:    "Enter",
							Highlighted: idx == selected,
							Disabled:    busy,
							OnClick:     func() { choose(item) },
						})
						return
					}
					if item.kind == "local" && edit == "rename:"+item.name {
						ui.Row().Key(key + "-rename").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space0, Space1)}).Children(func() {
							TextField(TextFieldProps{
								Key:         "branch-rename-input",
								Value:       &editName,
								Label:       locale.T("gitBranchRenameLabel", "name", item.name),
								Placeholder: locale.T("gitBranchNewNameLabel"),
								FillWidth:   true,
								AutoFocus:   true,
								Disabled:    busy,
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
										return true
									}
									if k.Key == ui.KeyEnter {
										next := strings.TrimSpace(k.Text())
										if next != "" {
											oldName := item.name
											p.mu.Lock()
											p.edit = ""
											p.mu.Unlock()
											runWithBranch(false, oldName, "local", locale.T("gitBranchRenamed", "name", next), func(ctx context.Context) error {
												return client.GitBranchRename(ctx, threadID, oldName, next)
											})
										}
										return true
									}
									return false
								},
							}).Style(ui.Style{Radius: RadiusSM})
						})
						return
					}
					current := item.kind == "local" && (item.branch.Head || item.name == state.Branch)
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
							}},
						)
						if !current {
							actions = append(actions,
								rowAction{label: locale.T("gitDeleteDots"), danger: true, run: func() {
									p.mu.Lock()
									p.menu = ""
									p.confirm = "delete-branch:" + item.name
									p.mu.Unlock()
									*open = false
									s.invalidate()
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

					row := ui.Row().Key(key + "-row").Style(ui.Style{Width: style.Fill, Height: style.Px(RowHeight), Align: style.Center, Radius: RadiusSM}).Transition(motionFeedback())
					// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
					if idx == selected && needle != "" {
						// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						row.Background(ThemeHover())
					} else if current {
						// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						row.Background(ThemeSelected())
					} else if idx == selected {
						// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						row.Background(ThemeHover())
					} else if row.Hovered() {
						// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						row.Background(ThemeHover())
					}
					row.Children(func() {
						// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						btn := ui.ButtonBase().Key(key).Label(locale.T("gitBranchSwitchTo", "name", item.name)).Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Height: style.Px(RowHeight), Padding: style.Pad(0, Space2), Justify: style.Start}).Shrink(1).Disabled(busy)
						// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
						scale := motionPressScale(btn, "button-press-scale", !busy && btn.Pressed())
						// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
						btn.Scale(scale, scale)
						btn.OnClick(func() { choose(item) })
						if len(actions) > 0 {
							btn.ContextMenu(func(m *ui.Menu) {
								for _, a := range actions {
									entry := m.Item(a.label).Disabled(busy)
									if entry.Chosen() {
										a.run()
									}
								}
							})
						}
						btn.Children(func() {
							ui.Row().Key(key + "-text").Style(ui.Style{Width: style.Fill, MinWidth: style.Px(0), Align: style.Center, Gap: Space2}).Children(func() {
								ui.Box().Key(key + "-check-slot").Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), Align: style.Center, Justify: style.Center, NoShrink: true}).Children(func() {
									if current {
										ui.Icon(IconCheck()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeAccent()})
									}
								})
								// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
								ui.Text(item.name).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText(), Grow: 1, MinWidth: style.Px(0), MaxLines: 1, Ellipsis: "…"}).Shrink(1)
								if showBusy && busyName == item.name {
									LoadingIndicator(nil, "", IconSM)
								}
								if branchOtherWorktree(item.branch, state.WorkDir) {
									ui.Row().Key(key + "-wt-badge").Style(ui.Style{Padding: style.Pad(0, Space1), Radius: RadiusXS, Background: ThemeOverlayHover(), NoShrink: true}).Tooltip(item.branch.WorktreePath).Children(func() {
										ui.Text("WT").Style(ui.Style{Font: monoFont, FontSize: uiFont(TypeMicro), TextColor: ThemeSecondaryText(), MaxLines: 1})
									})
								}
								if item.branch.Ahead > 0 {
									ui.Textf("↑%d", item.branch.Ahead).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSuccess(), NoShrink: true})
								}
								if item.branch.Behind > 0 {
									ui.Textf("↓%d", item.branch.Behind).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeWarning(), NoShrink: true})
								}
								if item.branch.UpstreamGone {
									ui.Icon(IconAlertTriangle()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeWarning()}).Tooltip(locale.T("gitBranchUpstreamGone"))
								}
							})
						})
						if len(actions) > 0 {
							more := IconButton(IconButtonProps{Key: key + "-more", Icon: IconMoreHorizontal(), Label: locale.T("gitBranchActionsFor", "name", item.name), Disabled: busy, Variant: ButtonGhost, Size: ControlSM, OnClick: func() {
								p.mu.Lock()
								p.menu = key
								p.mu.Unlock()
							}}).Style(ui.Style{NoShrink: true})
							// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
							if !row.Hovered() && !more.Hovered() && menu != key {
								// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
								more.Opacity(0)
							}
							menuOpen := menu == key
							// TODO(mygo 1.0): appPopover no longer takes a context: give the key to the element it makes with .Key
							appPopover(more, &menuOpen, func() {
								p.mu.Lock()
								if p.menu == key {
									p.menu = ""
								}
								p.mu.Unlock()
							}, func() {
								popoverCard(ui.Column().Key(key + "-menu-content")).Style(ui.Style{Padding: style.Pad(Space1), Gap: Space0}).FocusGroup(ui.Vertical).Children(func() {
									for _, a := range actions {
										a := a
										menuRow(menuRowProps{
											Key:      key + a.label,
											Label:    a.label,
											Title:    a.label,
											Danger:   a.danger,
											Disabled: busy,
											OnClick:  func() { p.mu.Lock(); p.menu = ""; p.mu.Unlock(); a.run() },
										})
									}
								})
							})
						}
					})
				}

				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if loading && !loaded {
					ui.Row().Key("git-branch-loading").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space2), Align: style.Center, Justify: style.Center}).Children(func() {
						LoadingIndicator(nil, locale.T("gitLoadingDots"), IconSM)
					})
				} else if len(items) == 0 && needle == "" {
					ui.Row().Key("git-branch-empty").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space4), Align: style.Center, Justify: style.Center}).Children(func() {
						ui.Text(locale.T("gitNoMatches")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeTertiaryText()})
					})
				} else if needle != "" {
					for _, item := range items {
						renderItem(item)
					}
				} else if tab == branchTabLocal {
					if len(recentItems) > 0 {
						renderGroupLabel(locale.T("gitBranchRecent"))
						for _, item := range recentItems {
							renderItem(item)
						}
						if len(otherLocals) > 0 {
							renderGroupLabel(locale.T("gitBranchAllLocal"))
						}
					}
					for _, item := range otherLocals {
						renderItem(item)
					}
				} else {
					for _, item := range items {
						renderItem(item)
					}
				}
			})
		})

		// f. 脏工作区提示条
		alertTarget := dirtyTarget
		alertKind := dirtyKind
		if alertTarget == "" && failure.Kind == git.FailureWorktree {
			alertTarget = retryBranch
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if alertTarget != "" {
			push, canPush := s.client.(gitStashPushClient)
			stash, canPop := s.client.(gitStashClient)
			alertMsg := locale.T("gitBranchDirtyAlert", "target", alertTarget)
			if state.Changes > 0 {
				alertMsg = locale.T("gitBranchDirtyAlertCount", "count", state.Changes, "target", alertTarget)
			}
			ui.Column().Key("git-branch-dirty-alert").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space1)}).Children(func() {
				ui.Column().Key("git-branch-dirty-box").
					Style(ui.Style{Width: style.Fill, Padding: style.Pad(
						Space2), Gap: Space2, Radius: RadiusMD, Background: ThemeWarning().Alpha(branchPopoverDirtyBgAlpha), BorderWidth: Hairline, BorderColor: ThemeWarning().Alpha(branchPopoverDirtyLineAlpha)}).
					Children(func() {
						ui.Text(alertMsg).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText()})
						ui.Row().Key("git-branch-dirty-actions").Style(ui.Style{Gap: Space2, Align: style.Center}).Children(func() {
							Button(ButtonOpts{
								Key:      "branch-stash-switch",
								Text:     locale.T("gitBranchStashAndSwitch"),
								Variant:  ButtonPrimary,
								Size:     ControlSM,
								Disabled: busy || !canPush || !canPop,
								OnClick: func() {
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
								Disabled: busy,
								OnClick: func() {
									p.mu.Lock()
									p.dirtyTarget = ""
									p.dirtyKind = ""
									p.retryBranch = ""
									p.err = git.Failure{}
									p.mu.Unlock()
									*open = false
									inspectorSelect(s, sidePaneGitID, false)
								},
							})
						})
					})
			})
		} else if failure.Title != "" && failure.Kind != git.FailureWorktree {
			ui.Column().Key("git-branch-error-wrap").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space1, Space2), Gap: Space1}).Children(func() {
				renderGitError("branch-error", failure.Title)
				if failure.Hint != "" {
					ui.Text(failure.Hint).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
				}
			})
		}

		// g. 底部
		branchPopoverDivider()
		ui.Column().Key("git-branch-footer").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space1)}).Children(func() {
			// 客户端不支持 PR 时点击只会打开报错的空弹窗，所以不渲染
			if _, prOK := s.prClient(); prOK && strings.TrimSpace(state.RemoteURL) != "" {
				pr, prLoaded := s.headerGitPR(threadID)
				openPR := prLoaded && pr != nil && strings.EqualFold(strings.TrimSpace(pr.State), "open")
				trailing := ""
				if openPR {
					trailing = fmt.Sprintf("#%d", pr.Number)
				}
				menuRow(menuRowProps{
					Key:      "git-branch-open-pr",
					Icon:     IconGitPullRequest(),
					Title:    locale.T("gitViewPR"),
					Trailing: trailing,
					OnClick: func() {
						*open = false
						s.openGitPRDialog()
						if openPR {
							s.selectGitPR(pr.Number)
						}
					},
				})
			}
			menuRow(menuRowProps{
				Key:      "git-branch-open-pane",
				Icon:     IconPanelRight(),
				Title:    locale.T("gitOpenPane"),
				Trailing: "⇧⌘G",
				OnClick: func() {
					*open = false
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

	dialogOpen := kind != ""
	cancelConfirm := func() {
		p.mu.Lock()
		p.confirm = ""
		p.mu.Unlock()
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
						s.invalidate()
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
				s.invalidate()
			}()
		},
		OnCancel: cancelConfirm,
	})
}

func init() {
	gitPaneBranchPopover = func(s *chatState, threadID string, width float32, open *bool) {
		renderGitBranchPopoverBody(s, threadID, width, open, true)
	}
}
