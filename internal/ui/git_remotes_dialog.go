package mcodeui

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
	"mcode/internal/locale"
)

const modalDragGitRemotes = "modal-drag-git-remotes"
const gitRemotesListMaxHeight float32 = 320

type gitRemotesClient interface {
	GitRemotes(context.Context, string) ([]git.RemoteInfo, error)
	GitRemoteAdd(context.Context, string, string, string) error
	GitRemoteRemove(context.Context, string, string) error
	GitRemoteRename(context.Context, string, string, string) error
	GitRemoteSetURL(context.Context, string, string, string) error
}

type gitRemotesState struct {
	mu                    sync.Mutex
	active, loading, busy bool
	seq                   uint64
	entries               []git.RemoteInfo
	err                   string
	confirm               string
	confirmUntil          time.Time
	loadingSince          time.Time
	completed             bool
	editing, name, url    string
	adding                bool
}

var gitRemotesStates = struct {
	sync.Mutex
	states map[*bool]*gitRemotesState
}{states: make(map[*bool]*gitRemotesState)}

func gitRemotesStateFor(open *bool) *gitRemotesState {
	gitRemotesStates.Lock()
	defer gitRemotesStates.Unlock()
	st := gitRemotesStates.states[open]
	if st == nil {
		st = &gitRemotesState{}
		gitRemotesStates.states[open] = st
	}
	return st
}

func (st *gitRemotesState) fetch(s *chatState, client gitRemotesClient, threadID string) {
	st.mu.Lock()
	st.loading = true
	st.loadingSince = time.Now()
	st.seq++
	seq := st.seq
	st.mu.Unlock()
	time.AfterFunc(150*time.Millisecond, func() {
		st.mu.Lock()
		show := st.active && st.loading && st.seq == seq
		st.mu.Unlock()
		if show {
			s.invalidate()
		}
	})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		entries, err := client.GitRemotes(ctx, threadID)
		st.mu.Lock()
		if !st.active || st.seq != seq {
			st.mu.Unlock()
			return
		}
		st.loading = false
		if err != nil {
			st.err = git.ClassifyError(err).Title
		} else {
			st.entries = entries
		}
		st.mu.Unlock()
		s.invalidate()
	}()
}

func (st *gitRemotesState) run(s *chatState, client gitRemotesClient, threadID, toast string, op func(context.Context) error) {
	st.mu.Lock()
	if st.busy {
		st.mu.Unlock()
		return
	}
	st.busy = true
	st.loading = false
	st.err = ""
	st.confirm = ""
	st.seq++
	seq := st.seq
	st.mu.Unlock()
	s.invalidate()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := op(ctx)
		if err == nil {
			if toast != "" {
				s.setToast(toast)
			}
			s.gitChanged(threadID)
		}
		entries, loadErr := client.GitRemotes(ctx, threadID)
		st.mu.Lock()
		if !st.active || st.seq != seq {
			st.mu.Unlock()
			return
		}
		st.busy = false
		if loadErr == nil {
			st.entries = entries
		}
		if err != nil {
			st.err = git.ClassifyError(err).Title
		} else if loadErr != nil {
			st.err = git.ClassifyError(loadErr).Title
		} else {
			st.completed = true
		}
		st.mu.Unlock()
		s.invalidate()
	}()
}

func gitRemoteSave(ctx context.Context, client gitRemotesClient, threadID string, old git.RemoteInfo, name, url string) error {
	if name != old.Name {
		if err := client.GitRemoteRename(ctx, threadID, old.Name, name); err != nil {
			return err
		}
	}
	if url != old.FetchURL {
		return client.GitRemoteSetURL(ctx, threadID, name, url)
	}
	return nil
}

func gitRemoteValid(name, url string) bool {
	return strings.TrimSpace(name) != "" && strings.TrimSpace(url) != ""
}

func (st *gitRemotesState) deleteClick(s *chatState, client gitRemotesClient, threadID, name string) {
	st.mu.Lock()
	if st.busy {
		st.mu.Unlock()
		return
	}
	confirmed := st.confirm == name && time.Now().Before(st.confirmUntil)
	if !confirmed {
		st.confirm = name
		st.confirmUntil = time.Now().Add(3 * time.Second)
	}
	deadline := st.confirmUntil
	st.mu.Unlock()
	if confirmed {
		st.run(s, client, threadID, locale.T("gitRemoteDeleted", "name", name), func(ctx context.Context) error { return client.GitRemoteRemove(ctx, threadID, name) })
		return
	}
	time.AfterFunc(3*time.Second, func() {
		st.mu.Lock()
		changed := st.confirm == name && st.confirmUntil == deadline
		if changed {
			st.confirm = ""
		}
		st.mu.Unlock()
		if changed {
			s.invalidate()
		}
	})
	s.invalidate()
}

func renderGitRemotesDialog(s *chatState, threadID string, open *bool) {
	if open == nil || s == nil {
		return
	}
	st := gitRemotesStateFor(open)
	if !*open {
		st.mu.Lock()
		st.active = false
		st.seq++
		st.loading, st.busy, st.completed = false, false, false
		st.editing, st.name, st.url, st.confirm, st.err = "", "", "", "", ""
		st.adding = false
		st.confirmUntil = time.Time{}
		st.mu.Unlock()
		modalDragReset(modalDragGitRemotes)
		return
	}
	client, supported := s.client.(gitRemotesClient)
	st.mu.Lock()
	first := !st.active
	if first {
		st.active = true
	}
	st.mu.Unlock()
	if first && supported {
		st.fetch(s, client, threadID)
	}
	st.mu.Lock()
	entries := append([]git.RemoteInfo(nil), st.entries...)
	busy, loading, errText, confirm := st.busy, st.loading, st.err, st.confirm
	showLoading := loading && time.Since(st.loadingSince) >= 150*time.Millisecond
	completed := st.completed
	st.completed = false
	st.mu.Unlock()
	if completed {
		st.editing = ""
		st.adding = false
	}
	modalDragModal(modalDragGitRemotes, open, func() {
		ui.Column().Key("git-remotes-card").Style(ui.Style{Width: style.Px(gitStashCardWidth), Background: ThemeSurface(), BorderColor: ThemeBorder(), BorderWidth: Hairline, Radius: RadiusLG, Padding: style.Pad(Space5), Gap: Space4}).Children(func() {
			modalDragHandle(modalDragGitRemotes, ui.Row().Key("git-remotes-title").Style(ui.Style{Width: style.Fill, Align: style.Center}).Children(func() {
				ui.Text(locale.T("gitRemotesTitle")).Style(ui.Style{FontSize: uiFont(TypeTitle), FontWeight: 600, TextColor: ThemePrimaryText()})
				ui.Spacer()
				if busy {
					LoadingIndicator(nil, "", IconSM)
				}
			}))
			if showLoading && len(entries) == 0 {
				LoadingIndicator(nil, "", IconSM)
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(entries) == 0 && !loading {
				ui.Text(locale.T("gitRemotesEmpty")).Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText()})
			}
			ui.ScrollView().Key("git-remotes-scroll").Style(ui.Style{Width: style.Fill, MaxHeight: style.Px(gitRemotesListMaxHeight)}).Children(func() {
				ui.Column().Key("git-remotes-list").Style(ui.Style{Width: style.Fill, Gap: Space1}).Children(func() {
					// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					for _, entry := range entries {
						entry := entry
						key := "git-remotes-" + entry.Name
						// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
						row := ui.Row().Key(key).Style(ui.Style{Width: style.Fill, Height: style.Px(RowHeight), Gap: Space2, Align: style.Center}).Transition(motionListItem())
						row.Children(func() {
							if st.editing == entry.Name {
								gitRemoteInputs(st, key, busy, func() {
									if gitRemoteValid(st.name, st.url) {
										name, url := st.name, st.url
										st.run(s, client, threadID, locale.T("gitRemoteUpdated", "name", name), func(ctx context.Context) error { return gitRemoteSave(ctx, client, threadID, entry, name, url) })
									}
								})
								return
							}
							ui.Text(entry.Name).Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText(), MaxLines: 1})
							tip := entry.FetchURL
							if entry.PushURL != entry.FetchURL {
								tip = "Fetch: " + entry.FetchURL + "\nPush: " + entry.PushURL
							}
							url := []rune(entry.FetchURL)
							shown := entry.FetchURL
							if len(url) > 42 {
								shown = "…" + string(url[len(url)-41:])
							}
							// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							ui.Text(shown).Tooltip(tip).Style(ui.Style{Font: "monospace", FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1, Grow: 1, MinWidth: style.Px(0)}).Shrink(1)
							edit := ui.ButtonBase().Key(key + "-edit").Label(locale.T("commonEdit")).Tooltip(locale.T("commonEdit")).Style(ui.Style{Height: style.Px(ControlSM), Padding: style.Pad(Space0, Space2)}).Disabled(busy).Transition(motionFeedback())
							// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
							if !row.Hovered() && !edit.Focused() && confirm != entry.Name {
								// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
								edit.Opacity(0)
							}
							edit.Children(func() {
								ui.Text(locale.T("commonEdit")).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
							})
							// TODO(mygo 1.0): this handler changes st.editing, st.name, st.url, st.adding, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
							edit.OnClick(func() {
								st.editing = entry.Name
								st.name = entry.Name
								st.url = entry.FetchURL
								st.adding = false
							})
							label := locale.T("commonDelete")
							if confirm == entry.Name {
								label = locale.T("gitConfirmDelete")
							}
							del := ui.ButtonBase().Key(key + "-delete").Label(label).Style(ui.Style{Height: style.Px(ControlSM), Padding: style.Pad(Space0, Space2)}).Disabled(busy).Transition(motionFeedback())
							// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
							if !row.Hovered() && !del.Focused() && confirm != entry.Name {
								// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
								del.Opacity(0)
							}
							del.Children(func() { ui.Text(label).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeDanger()}) })
							del.OnClick(func() {
								st.deleteClick(s, client, threadID, entry.Name)
							})
						})
					}
				})
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if supported {
				if st.adding {
					ui.Row().Key("git-remotes-add-form").Style(ui.Style{Width: style.Fill, Height: style.Px(RowHeight), Gap: Space2, Align: style.Center}).Children(func() {
						gitRemoteInputs(st, "git-remotes-add", busy, func() {
							if gitRemoteValid(st.name, st.url) {
								name, url := st.name, st.url
								st.run(s, client, threadID, locale.T("gitRemoteAdded", "name", name), func(ctx context.Context) error { return client.GitRemoteAdd(ctx, threadID, name, url) })
							}
						})
						Button(ButtonOpts{Key: "git-remotes-add-submit", Text: locale.T("commonAdd"), Variant: ButtonPrimary, Disabled: busy || !gitRemoteValid(st.name, st.url), OnClick: func() {
							name, url := st.name, st.url
							st.run(s, client, threadID, locale.T("gitRemoteAdded", "name", name), func(ctx context.Context) error { return client.GitRemoteAdd(ctx, threadID, name, url) })
						}})
					})
				} else {
					Button(ButtonOpts{Key: "git-remotes-add", Text: locale.T("gitRemoteAddButton"), Variant: ButtonSecondary, Disabled: busy, OnClick: func() { st.adding = true; st.editing = ""; st.name = ""; st.url = "" }})
				}
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if errText != "" {
				ui.Text(errText).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), MaxLines: 1})
			}
		})
	})
}

func gitRemoteInputs(st *gitRemotesState, key string, busy bool, submit func()) {
	keyHandler := func(value *string) func(ui.TextKey) bool {
		return func(k ui.TextKey) bool {
			if k.Key == ui.KeyEscape {
				st.editing = ""
				st.adding = false
				return true
			}
			if k.Key == ui.KeyEnter && !busy {
				*value = k.Text()
				submit()
				return true
			}
			return false
		}
	}
	// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep st.name in a *ui.Signal and pass it
	ui.TextInput(&st.name).Key(key + "-name").Label(locale.T("gitName")).Placeholder("origin").Style(ui.Style{Grow: 1, MinWidth: style.Px(0)}).Disabled(busy).OnTextKey(keyHandler(&st.name))
	// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep st.url in a *ui.Signal and pass it
	ui.TextInput(&st.url).Key(key + "-url").Label("URL").Placeholder(locale.T("gitRemoteURLPlaceholder")).Style(ui.Style{Grow: 2, MinWidth: style.Px(0)}).Disabled(busy).OnTextKey(keyHandler(&st.url))
}

func init() { gitPaneRemotesDialog = renderGitRemotesDialog }
