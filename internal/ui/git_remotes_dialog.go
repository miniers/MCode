package mcodeui

import (
	"context"
	"slices"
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
	states map[*ui.Signal[bool]]*gitRemotesState
}{states: make(map[*ui.Signal[bool]]*gitRemotesState)}

func gitRemotesStateFor(open *ui.Signal[bool]) *gitRemotesState {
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
	invalidateGitPaneArea(s, "remotes")
	time.AfterFunc(150*time.Millisecond, func() {
		st.mu.Lock()
		show := st.active && st.loading && st.seq == seq
		st.mu.Unlock()
		if show {
			invalidateGitPaneArea(s, "remotes")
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
		invalidateGitPaneArea(s, "remotes")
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
	invalidateGitPaneArea(s, "remotes")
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
		invalidateGitPaneArea(s, "remotes")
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
			invalidateGitPaneArea(s, "remotes")
		}
	})
	invalidateGitPaneArea(s, "remotes")
}

func renderGitRemotesDialog(s *chatState, threadID string, open *ui.Signal[bool]) {
	if open == nil || s == nil {
		return
	}
	bindGitPaneUIContext(s, ui.Current())
	st := gitRemotesStateFor(open)
	client, supported := s.client.(gitRemotesClient)
	ui.Watch(open.Get, func(isOpen, wasOpen bool) {
		if !isOpen {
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
		st.mu.Lock()
		first := !st.active
		if first {
			st.active = true
		}
		st.mu.Unlock()
		if first && supported {
			st.fetch(s, client, threadID)
		}
	})

	modalDragModal(modalDragGitRemotes, open, func() {
		entriesSig := ui.NewSignalFunc([]git.RemoteInfo(nil), slices.Equal)
		busySig := ui.NewSignal(false)
		loadingSig := ui.NewSignal(false)
		showLoadingSig := ui.NewSignal(false)
		errSig := ui.NewSignal("")
		confirmSig := ui.NewSignal("")
		editingSig := ui.NewSignal("")
		addingSig := ui.NewSignal(false)
		nameSig := ui.NewSignal("")
		urlSig := ui.NewSignal("")

		ui.Watch(func() uint64 {
			return gitPaneAreaSignal(s, "remotes").Get()
		}, func(_, _ uint64) {
			st.mu.Lock()
			entries := append([]git.RemoteInfo(nil), st.entries...)
			busy, loading, errText, confirm := st.busy, st.loading, st.err, st.confirm
			showLoading := loading && time.Since(st.loadingSince) >= 150*time.Millisecond
			completed := st.completed
			st.completed = false
			st.mu.Unlock()
			if completed {
				editingSig.Set("")
				addingSig.Set(false)
			}
			entriesSig.Set(entries)
			busySig.Set(busy)
			loadingSig.Set(loading)
			showLoadingSig.Set(showLoading)
			errSig.Set(errText)
			confirmSig.Set(confirm)
		})

		ui.Column().Key("git-remotes-card").Style(style.Dynamic(func() style.Attr {
			return style.Of(style.Width(gitStashCardWidth), style.Background(ThemeSurface()), style.BorderColor(ThemeBorder()), style.BorderWidth(Hairline), style.Radius(RadiusLG), style.Padding(Space5), style.Gap(Space4))
		})).Children(func() {
			modalDragHandle(modalDragGitRemotes, ui.Row().Key("git-remotes-title").Style(style.Width(style.Fill), style.Align(style.Center), modalDragHandleStyle).Children(func() {
				ui.Text(locale.T("gitRemotesTitle")).Style(style.Dynamic(func() style.Attr {
					return style.Of(style.FontSize(uiFont(TypeTitle)), style.FontWeight(600), style.TextColor(ThemePrimaryText()))
				}))
				ui.Spacer()
				ui.Show(busySig, func() {
					LoadingIndicator(nil, "", IconSM)
				})
			}))
			ui.Show(func() bool {
				return showLoadingSig.Get() && len(entriesSig.Get()) == 0
			}, func() {
				LoadingIndicator(nil, "", IconSM)
			})
			ui.Show(func() bool {
				return len(entriesSig.Get()) == 0 && !loadingSig.Get()
			}, func() {
				ui.Text(locale.T("gitRemotesEmpty")).Style(style.Dynamic(func() style.Attr {
					return style.Of(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeSecondaryText()))
				}))
			})
			ui.ScrollView().Key("git-remotes-scroll").Style(style.Width(style.Fill), style.MaxHeight(gitRemotesListMaxHeight)).Children(func() {
				ui.Column().Key("git-remotes-list").Style(style.Width(style.Fill), style.Gap(Space1)).Children(func() {
					ui.For(entriesSig, func(entry git.RemoteInfo) string {
						return entry.Name + "\x00" + entry.FetchURL + "\x00" + entry.PushURL
					}, func(entry git.RemoteInfo) {
						key := "git-remotes-" + entry.Name
						rowHovered := ui.NewSignal(false)
						editFocused := ui.NewSignal(false)
						delFocused := ui.NewSignal(false)
						row := ui.Row().Key(key).Style(style.Width(style.Fill), style.Height(RowHeight), style.Gap(Space2), style.Align(style.Center), motionListItem())
						row.OnHover(func(in bool) { rowHovered.Set(in) })
						row.Children(func() {
							ui.Show(func() bool { return editingSig.Get() == entry.Name }, func() {
								gitRemoteInputs(nameSig, urlSig, key, busySig.Get, func() {
									editingSig.Set("")
									addingSig.Set(false)
								}, func() {
									name, url := nameSig.Peek(), urlSig.Peek()
									if gitRemoteValid(name, url) {
										st.run(s, client, threadID, locale.T("gitRemoteUpdated", "name", name), func(ctx context.Context) error { return gitRemoteSave(ctx, client, threadID, entry, name, url) })
									}
								})
							}, func() {
								ui.Text(entry.Name).Style(style.Dynamic(func() style.Attr {
									return style.Of(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemePrimaryText()), style.SingleLine(true))
								}))
								tip := entry.FetchURL
								if entry.PushURL != entry.FetchURL {
									tip = "Fetch: " + entry.FetchURL + "\nPush: " + entry.PushURL
								}
								urlRunes := []rune(entry.FetchURL)
								shown := entry.FetchURL
								if len(urlRunes) > 42 {
									shown = "…" + string(urlRunes[len(urlRunes)-41:])
								}
								ui.Text(shown).Tooltip(tip).Style(style.Dynamic(func() style.Attr {
									return style.Of(style.Font("monospace"), style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeTertiaryText()), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
								}))
								edit := ui.ButtonBase().Key(key + "-edit").Label(locale.T("commonEdit")).Tooltip(locale.T("commonEdit")).Disabled(busySig).Style(style.Dynamic(func() style.Attr {
									st := style.Of(style.Height(ControlSM), style.Padding(Space0, Space2), motionFeedback())
									if !rowHovered.Get() && !editFocused.Get() && confirmSig.Get() != entry.Name {
										st = style.Of(st, style.Opacity(0))
									}
									return st
								}))
								edit.OnFocus(func(on bool) { editFocused.Set(on) })
								edit.Children(func() {
									ui.Text(locale.T("commonEdit")).Style(style.Dynamic(func() style.Attr {
										return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))
									}))
								})
								edit.OnClick(func() {
									editingSig.Set(entry.Name)
									nameSig.Set(entry.Name)
									urlSig.Set(entry.FetchURL)
									addingSig.Set(false)
								})
								delLabel := func() string {
									if confirmSig.Get() == entry.Name {
										return locale.T("gitConfirmDelete")
									}
									return locale.T("commonDelete")
								}
								del := ui.ButtonBase().Key(key + "-delete").Label(delLabel).Disabled(busySig).Style(style.Dynamic(func() style.Attr {
									st := style.Of(style.Height(ControlSM), style.Padding(Space0, Space2), motionFeedback())
									if !rowHovered.Get() && !delFocused.Get() && confirmSig.Get() != entry.Name {
										st = style.Of(st, style.Opacity(0))
									}
									return st
								}))
								del.OnFocus(func(on bool) { delFocused.Set(on) })
								del.Children(func() {
									ui.Text(delLabel).Style(style.Dynamic(func() style.Attr {
										return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeDanger()))
									}))
								})
								del.OnClick(func() {
									st.deleteClick(s, client, threadID, entry.Name)
								})
							})
						})
					})
				})
			})
			if supported {
				ui.Show(addingSig, func() {
					ui.Row().Key("git-remotes-add-form").Style(style.Width(style.Fill), style.Height(RowHeight), style.Gap(Space2), style.Align(style.Center)).Children(func() {
						gitRemoteInputs(nameSig, urlSig, "git-remotes-add", busySig.Get, func() {
							editingSig.Set("")
							addingSig.Set(false)
						}, func() {
							name, url := nameSig.Peek(), urlSig.Peek()
							if gitRemoteValid(name, url) {
								st.run(s, client, threadID, locale.T("gitRemoteAdded", "name", name), func(ctx context.Context) error { return client.GitRemoteAdd(ctx, threadID, name, url) })
							}
						})
						Button(ButtonOpts{
							Key:      "git-remotes-add-submit",
							Text:     locale.T("commonAdd"),
							Variant:  ButtonPrimary,
							Disabled: func() bool { return busySig.Get() || !gitRemoteValid(nameSig.Get(), urlSig.Get()) },
							OnClick: func() {
								name, url := nameSig.Peek(), urlSig.Peek()
								st.run(s, client, threadID, locale.T("gitRemoteAdded", "name", name), func(ctx context.Context) error { return client.GitRemoteAdd(ctx, threadID, name, url) })
							},
						})
					})
				}, func() {
					Button(ButtonOpts{
						Key:      "git-remotes-add",
						Text:     locale.T("gitRemoteAddButton"),
						Variant:  ButtonSecondary,
						Disabled: busySig.Get,
						OnClick: func() {
							addingSig.Set(true)
							editingSig.Set("")
							nameSig.Set("")
							urlSig.Set("")
						},
					})
				})
			}
			ui.Show(func() bool { return errSig.Get() != "" }, func() {
				ui.Text(errSig).Style(style.Dynamic(func() style.Attr {
					return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()), style.SingleLine(true))
				}))
			})
		})
	})
}

func gitRemoteInputs(nameSig, urlSig *ui.Signal[string], key string, busy func() bool, onCancel, submit func()) {
	keyHandler := func(sig *ui.Signal[string]) func(ui.TextKey) bool {
		return func(k ui.TextKey) bool {
			if k.Key == ui.KeyEscape {
				onCancel()
				return true
			}
			if k.Key == ui.KeyEnter && !busy() {
				sig.Set(k.Text())
				submit()
				return true
			}
			return false
		}
	}
	ui.TextInput(nameSig).Placeholder("origin").OnTextKey(keyHandler(nameSig)).Key(key+"-name").Label(locale.T("gitName")).Style(style.Grow(1), style.MinWidth(0)).Disabled(busy)
	ui.TextInput(urlSig).Placeholder(locale.T("gitRemoteURLPlaceholder")).OnTextKey(keyHandler(urlSig)).Key(key+"-url").Label("URL").Style(style.Grow(2), style.MinWidth(0)).Disabled(busy)
}

func init() { gitPaneRemotesDialog = renderGitRemotesDialog }
