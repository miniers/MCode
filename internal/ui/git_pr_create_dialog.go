package mcodeui

import (
	"context"
	"errors"
	"net/url"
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

const (
	modalDragGitPRCreate                = "modal-drag-git-pr-create"
	gitPRCreateWidth            float32 = 560
	gitPRCreateSuccessBadgeSize float32 = 44
)

type gitPRCreateClient interface {
	GitPRCreate(context.Context, string, string, string, string) (string, error)
}

type gitPRBranchListClient interface {
	GitBranches(context.Context, string) ([]git.BranchInfo, error)
}

// 输入和生成结果共用锁，关闭后取消生成并丢弃迟到结果。
type gitPRCreateDialog struct {
	mu                         sync.Mutex
	s                          *chatState
	threadID                   string
	state                      GitState
	open, generating, pushing  bool
	creating                   bool
	base                       string
	basePicked                 bool
	baseMenuOpen               bool
	branches                   []string
	title, body, err, readyURL string
	createdURL                 string
	createdNumber              int
	revision                   uint64
	cancel                     context.CancelFunc
	branchCancel               context.CancelFunc
}

func openGitPRCreateDialog(s *chatState, threadID string) {
	if s == nil || s.client == nil || threadID == "" {
		return
	}
	ps := getGitPaneState(s)
	if ps == nil || ps.threadID != threadID {
		return
	}
	if ps.prCreate != nil {
		ps.prCreate.close()
	}
	ps.mu.Lock()
	state := ps.state
	ps.mu.Unlock()
	if state.WorkDir == "" {
		state = s.headerGitState(threadID)
	}
	branches := filterPRBaseBranches(state.Branches, state.Branch)
	d := &gitPRCreateDialog{
		s:        s,
		threadID: threadID,
		state:    state,
		open:     true,
		branches: branches,
		base:     defaultPRBaseBranch(branches),
	}
	ps.prCreate = d
	d.loadBranches()
	d.generate()
	invalidateGitPaneArea(s, "pr-create")
}

func (d *gitPRCreateDialog) close() {
	d.mu.Lock()
	d.open = false
	d.revision++
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
	if d.branchCancel != nil {
		d.branchCancel()
		d.branchCancel = nil
	}
	d.generating, d.pushing, d.creating, d.baseMenuOpen = false, false, false, false
	d.mu.Unlock()
	modalDragReset(modalDragGitPRCreate)
	invalidateGitPaneArea(d.s, "pr-create")
}

func (d *gitPRCreateDialog) loadBranches() {
	client, ok := d.s.client.(gitPRBranchListClient)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	d.mu.Lock()
	if !d.open {
		d.mu.Unlock()
		cancel()
		return
	}
	d.branchCancel = cancel
	head := d.state.Branch
	d.mu.Unlock()
	go func() {
		defer cancel()
		infos, err := client.GitBranches(ctx, d.threadID)
		if err != nil || ctx.Err() != nil {
			return
		}
		names := make([]string, 0, len(infos))
		for _, b := range infos {
			if !b.Remote {
				names = append(names, b.Name)
			}
		}
		filtered := filterPRBaseBranches(names, head)
		if len(filtered) == 0 {
			return
		}
		d.mu.Lock()
		if !d.open || ctx.Err() == context.Canceled {
			d.mu.Unlock()
			return
		}
		d.branchCancel = nil
		d.branches = filtered
		if !d.basePicked {
			d.base = defaultPRBaseBranch(filtered)
		}
		d.mu.Unlock()
		invalidateGitPaneArea(d.s, "pr-create")
	}()
}

func (d *gitPRCreateDialog) generate() {
	if !isGenerateCommitMessageEnabled(d.s) {
		return
	}
	d.mu.Lock()
	if !d.open || d.generating || d.pushing || d.creating {
		d.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	d.cancel, d.generating = cancel, true
	d.err = ""
	revision := d.revision
	d.mu.Unlock()
	go func() {
		defer cancel()
		message, err := d.s.client.GeneratePRDescription(ctx, d.threadID)
		if err == nil {
			err = ctx.Err()
		}
		d.mu.Lock()
		if !d.open || ctx.Err() == context.Canceled {
			d.mu.Unlock()
			return
		}
		d.cancel, d.generating = nil, false
		if err != nil {
			d.err = locale.T("gitAIGenerateFailed", "err", err.Error())
		} else if d.revision == revision {
			title, body, _ := strings.Cut(strings.TrimSpace(message), "\n")
			d.title, d.body = strings.TrimSpace(title), strings.TrimSpace(body)
		}
		d.mu.Unlock()
		invalidateGitPaneArea(d.s, "pr-create")
	}()
}

func (d *gitPRCreateDialog) submit() {
	c := ui.Current()
	d.mu.Lock()
	if !d.open || d.generating || d.pushing || d.creating || strings.TrimSpace(d.title) == "" {
		d.mu.Unlock()
		return
	}
	title := strings.TrimSpace(d.title)
	body := d.body
	base := strings.TrimSpace(d.base)
	state := d.state
	needsPush := !state.HasUpstream || state.Ahead > 0
	prClient, hasPRCreate := d.s.client.(gitPRCreateClient)
	if !hasPRCreate {
		target := gitPullRequestFormURL(normalizeGitRemoteURL(state.RemoteURL), state.Branch, d.title, d.body)
		if target == "" {
			d.err = locale.T("gitNoRecognizedRemoteURL")
			d.mu.Unlock()
			invalidateGitPaneArea(d.s, "pr-create")
			return
		}
		if !needsPush {
			d.mu.Unlock()
			c.OpenURL(target)
			d.close()
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		d.cancel, d.pushing, d.err = cancel, true, ""
		d.mu.Unlock()
		invalidateGitPaneArea(d.s, "pr-create")
		go func() {
			defer cancel()
			err := d.s.client.GitPush(ctx, d.threadID)
			d.mu.Lock()
			if !d.open || ctx.Err() == context.Canceled {
				d.mu.Unlock()
				return
			}
			d.cancel, d.pushing = nil, false
			pushed := false
			if err != nil {
				d.err = git.ClassifyError(err).Title
			} else if ctx.Err() != nil {
				d.err = git.ClassifyError(ctx.Err()).Title
			} else {
				d.readyURL = target
				pushed = true
			}
			d.mu.Unlock()
			if pushed {
				invalidateGitPaneArea(d.s, "pr-create")
				d.s.gitChanged(d.threadID)
			} else {
				invalidateGitPaneArea(d.s, "pr-create")
			}
		}()
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	d.cancel = cancel
	d.err = ""
	d.baseMenuOpen = false
	if needsPush {
		d.pushing = true
	} else {
		d.creating = true
	}
	d.mu.Unlock()
	invalidateGitPaneArea(d.s, "pr-create")

	go func() {
		defer cancel()
		if needsPush {
			err := d.s.client.GitPush(ctx, d.threadID)
			if err == nil {
				err = ctx.Err()
			}
			if err != nil {
				d.mu.Lock()
				if !d.open || ctx.Err() == context.Canceled {
					d.mu.Unlock()
					return
				}
				d.cancel, d.pushing, d.creating = nil, false, false
				d.err = git.ClassifyError(err).Title
				d.mu.Unlock()
				invalidateGitPaneArea(d.s, "pr-create")
				return
			}
			d.mu.Lock()
			if !d.open || ctx.Err() == context.Canceled {
				d.mu.Unlock()
				return
			}
			d.pushing = false
			d.creating = true
			d.state.HasUpstream = true
			d.state.Ahead = 0
			d.mu.Unlock()
			invalidateGitPaneArea(d.s, "pr-create")
		}

		prURL, err := prClient.GitPRCreate(ctx, d.threadID, title, body, base)
		if err == nil {
			err = ctx.Err()
		}
		d.mu.Lock()
		if !d.open || ctx.Err() == context.Canceled {
			d.mu.Unlock()
			return
		}
		d.cancel, d.pushing, d.creating = nil, false, false
		if err != nil {
			if errors.Is(err, git.ErrForgeUnsupported) {
				target := gitPullRequestFormURL(normalizeGitRemoteURL(state.RemoteURL), state.Branch, d.title, d.body)
				if target == "" {
					d.err = locale.T("gitNoRecognizedRemoteURL")
				} else {
					d.readyURL = target
				}
			} else {
				d.err = err.Error()
			}
			d.mu.Unlock()
			invalidateGitPaneArea(d.s, "pr-create")
			return
		}

		d.createdURL = strings.TrimSpace(prURL)
		d.createdNumber = parsePRNumberFromURL(d.createdURL)
		d.mu.Unlock()
		invalidateGitPaneArea(d.s, "pr-create")
		d.s.gitChanged(d.threadID)
	}()
}

func renderGitPRCreateDialog(d *gitPRCreateDialog) {
	if d == nil {
		return
	}
	c := ui.Current()
	d.s.bindUIContext(c)
	if ps := getGitPaneState(d.s); ps != nil {
		ps.mu.Lock()
		ps.uiContext = c
		ps.mu.Unlock()
	}
	openSig := ui.NewSignal(false)
	titleSig := ui.NewSignal("")
	bodySig := ui.NewSignal("")
	baseSig := ui.NewSignal("")
	branchesSig := ui.NewSignalFunc([]string(nil), slices.Equal)
	baseMenuOpenSig := ui.NewSignal(false)

	ui.Watch(func() uint64 {
		gitPaneAreaSignal(d.s, "pr-create").Get()
		return d.s.invalidateGen.Load()
	}, func(_, _ uint64) {
		d.mu.Lock()
		open := d.open
		readyURL := d.readyURL
		d.readyURL = ""
		title, body := d.title, d.body
		base := d.base
		branches := append([]string(nil), d.branches...)
		menuOpen := d.baseMenuOpen
		d.mu.Unlock()
		if readyURL != "" {
			c.OpenURL(readyURL)
			d.close()
			return
		}
		openSig.Set(open)
		baseMenuOpenSig.Set(menuOpen)
		if open {
			if titleSig.Peek() != title {
				titleSig.Set(title)
			}
			if bodySig.Peek() != body {
				bodySig.Set(body)
			}
			baseSig.Set(base)
			branchesSig.Set(branches)
		}
	})
	ui.Watch(openSig.Get, func(open, wasOpen bool) {
		if wasOpen && !open {
			d.close()
		}
	})
	ui.Watch(baseMenuOpenSig.Get, func(open, wasOpen bool) {
		if wasOpen != open {
			d.mu.Lock()
			d.baseMenuOpen = open
			d.mu.Unlock()
		}
	})
	ui.Watch(bodySig.Get, func(value, _ string) {
		d.mu.Lock()
		if d.body != value {
			d.body = value
			d.revision++
		}
		d.mu.Unlock()
	})

	monoFont := "monospace"
	if st := getChatSettings(d.s); st != nil {
		st.mu.Lock()
		monoFont = codeFontFamily(st.cfg.Appearance)
		st.mu.Unlock()
	}

	size := ui.Current().Size()
	modalDragModal(modalDragGitPRCreate, openSig, func() {
		ui.Column().Key("git-pr-create-card").Style(style.Dynamic(func() style.Attr {
			sz := size.Get()
			width := min(gitPRCreateWidth, max(0, sz.Width-modalDragPanelInset))
			return style.Of(
				style.Width(width), style.Padding(Space5), style.Gap(Space4),
				style.Radius(RadiusLG), style.Background(ThemeSurface()), style.BorderWidth(Hairline), style.BorderColor(ThemeBorder()), motionDialog(),
			)
		})).Children(func() {
			hasCreated := func() bool {
				gitPaneAreaSignal(d.s, "pr-create").Get()
				d.mu.Lock()
				ok := d.createdURL != "" || d.createdNumber > 0
				d.mu.Unlock()
				return ok
			}
			ui.Show(hasCreated, func() {
				type createdInfo struct {
					url    string
					number int
				}
				createdMemo := ui.NewMemo(func() createdInfo {
					gitPaneAreaSignal(d.s, "pr-create").Get()
					d.mu.Lock()
					info := createdInfo{url: d.createdURL, number: d.createdNumber}
					d.mu.Unlock()
					return info
				})
				ui.DynamicOn(createdMemo.Get, func(info createdInfo) {
					statusText := locale.T("gitPRCreated")
					if info.number > 0 {
						statusText = locale.T("gitPRNumberCreated", "number", info.number)
					}
					modalDragHandle(modalDragGitPRCreate, ui.Column().Key("git-pr-create-success").
						Style(style.Width(style.Fill), style.MinHeight(200), style.Align(style.Center), style.Justify(style.Center), style.Gap(Space4), motionFeedback()).
						Children(func() {
							ui.Box().Key("git-pr-create-success-badge").
								Style(style.Dynamic(func() style.Attr {
									return style.Of(style.Width(gitPRCreateSuccessBadgeSize), style.Height(gitPRCreateSuccessBadgeSize), style.Radius(RadiusPill), style.Align(style.Center), style.Justify(style.Center), style.Background(ThemeSuccess().Alpha(0.14)))
								})).
								Children(func() {
									ui.Icon(IconCheck()).Style(style.Dynamic(func() style.Attr {
										return style.Of(style.Width(IconLG), style.Height(IconLG), style.TextColor(ThemeSuccess()))
									}))
								})
							ui.Text(statusText).
								Style(style.Dynamic(func() style.Attr {
									return style.Of(style.FontSize(uiFont(TypeTitle)), style.TextColor(ThemePrimaryText()))
								}))
							ui.Row().Key("git-pr-create-success-actions").
								Style(style.Align(style.Center), style.Justify(style.Center), style.Gap(Space3)).
								Children(func() {
									Button(ButtonOpts{
										Key:     "git-pr-create-success-close",
										Text:    locale.T("commonClose"),
										Variant: ButtonSecondary,
										OnClick: d.close,
									})
									Button(ButtonOpts{
										Key:     "git-pr-create-success-view",
										Text:    locale.T("gitView"),
										Variant: ButtonPrimary,
										OnClick: func() {
											if info.number > 0 {
												s := d.s
												d.close()
												s.openGitPRDialog()
												s.selectGitPR(info.number)
												return
											}
											if info.url != "" {
												c.OpenURL(info.url)
											}
											d.close()
										},
									})
								})
						}))
				})
			}, func() {
				isBusy := func() bool {
					gitPaneAreaSignal(d.s, "pr-create").Get()
					d.mu.Lock()
					b := d.pushing || d.creating
					d.mu.Unlock()
					return b
				}
				isGenerating := func() bool {
					gitPaneAreaSignal(d.s, "pr-create").Get()
					d.mu.Lock()
					g := d.generating
					d.mu.Unlock()
					return g
				}
				ui.Column().Key("git-pr-create-form").Style(style.Width(style.Fill), style.Gap(Space4), motionFeedback()).Children(func() {
					headDisplay := func() string {
						gitPaneAreaSignal(d.s, "pr-create").Get()
						d.mu.Lock()
						st := d.state
						d.mu.Unlock()
						h := st.Branch
						if h == "" {
							h = st.Head
						}
						if h == "" {
							h = "HEAD"
						}
						return h
					}
					baseDisplay := func() string {
						b := baseSig.Get()
						if b == "" {
							return locale.T("gitSelectBranch")
						}
						return b
					}

					modalDragHandle(modalDragGitPRCreate, ui.Row().Key("git-pr-create-header").
						Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space2), modalDragHandleStyle).
						Children(func() {
							ui.Text(headDisplay).
								Style(style.Dynamic(func() style.Attr {
									return style.Of(style.Font(monoFont), style.FontSize(uiFont(TypeCode)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true), style.Ellipsis("…"))
								}))
							ui.Text("→").
								Style(style.Dynamic(func() style.Attr {
									return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.NoShrink(true))
								}))
							baseBtn := ui.ButtonBase().Key("git-pr-create-base-btn").
								Label(locale.T("gitTargetBranch")).
								Style(style.Dynamic(func() style.Attr {
									st := style.Of(
										style.Height(ControlSM), style.Padding(0, Space2), style.Gap(Space1),
										style.Radius(RadiusSM), style.Align(style.Center), style.NoShrink(true),
										style.BorderWidth(Hairline), style.BorderColor(ThemeBorder()), style.Background(ThemeOverlay(OverlaySubtle)), motionFeedback(),
									)
									if !isBusy() {
										st = style.Of(st, style.Hover(style.Background(ThemeHover())))
									}
									return st
								})).
								Disabled(isBusy).
								OnClick(func() {
									togglePopoverOpen(baseMenuOpenSig)
								})
							focusRing(baseBtn)
							baseBtn.Children(func() {
								ui.Text(baseDisplay).
									Style(style.Dynamic(func() style.Attr {
										return style.Of(style.Font(monoFont), style.FontSize(uiFont(TypeCode)), style.TextColor(ThemePrimaryText()), style.SingleLine(true), style.Ellipsis("…"))
									}))
								ui.Icon(IconChevronDown()).
									Style(style.Dynamic(func() style.Attr {
										return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeSecondaryText()))
									}))
							})
							appPopover(baseBtn, baseMenuOpenSig, func() {
								invalidateGitPaneArea(d.s, "pr-create")
							}, func() {
								popoverCard(ui.Column().Key("git-pr-create-base-menu")).
									Style(style.Width(220), style.Padding(Space1), style.Gap(Space0)).
									FocusGroup(ui.Vertical).
									Children(func() {
										type baseBranchOpt struct {
											branch  string
											checked bool
										}
										baseOptsMemo := ui.NewMemoFunc(func() []baseBranchOpt {
											branches := branchesSig.Get()
											base := baseSig.Get()
											out := make([]baseBranchOpt, len(branches))
											for i, b := range branches {
												out[i] = baseBranchOpt{branch: b, checked: b == base}
											}
											return out
										}, slices.Equal)
										ui.Show(func() bool { return len(branchesSig.Get()) == 0 }, func() {
											ui.Text(locale.T("gitNoBranchesAvailable")).
												Style(style.Dynamic(func() style.Attr {
													return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeTertiaryText()), style.Padding(Space2, Space3))
												}))
										}, func() {
											ui.ScrollView().Key("git-pr-create-base-scroll").Style(style.Width(style.Fill), style.MaxHeight(240)).Children(func() {
												ui.Column().Key("git-pr-create-base-list").Style(style.Width(style.Fill)).Children(func() {
													ui.For(baseOptsMemo, func(it baseBranchOpt) string { return it.branch }, func(it baseBranchOpt) {
														menuRow(menuRowProps{
															Key:     "git-pr-create-base-opt-" + it.branch,
															Title:   it.branch,
															Checked: it.checked,
															OnClick: func() {
																d.mu.Lock()
																d.base = it.branch
																d.basePicked = true
																d.baseMenuOpen = false
																d.mu.Unlock()
																baseMenuOpenSig.Set(false)
																invalidateGitPaneArea(d.s, "pr-create")
															},
														})
													})
												})
											})
										})
									})
							})
						}))

					TextField(TextFieldProps{
						Key:         "git-pr-create-title",
						Value:       titleSig,
						Placeholder: locale.T("gitPRTitlePlaceholder"),
						FillWidth:   true,
						AutoFocus:   true,
						Disabled:    isBusy,
						OnChange: func(value string) {
							d.mu.Lock()
							if d.title != value {
								d.title = value
								d.revision++
							}
							d.mu.Unlock()
						},
					})

					ui.Column().Key("git-pr-create-body-wrap").Style(style.Width(style.Fill)).Children(func() {
						const bodyRightPadding = ControlSM + Space3
						bodyFont := uiFont(TypeBody)
						bodyPad := 2 * Space2
						ui.TextArea(bodySig).
							Placeholder(locale.T("gitPRBodyPlaceholder")).
							Key("git-pr-create-body").
							Style(style.Dynamic(func() style.Attr {
								return style.Of(
									style.FontSize(bodyFont), style.TextColor(ThemePrimaryText()),
									style.Background(ThemeHover()), style.BorderWidth(Hairline), style.BorderColor(ThemeBorder()),
									style.Radius(RadiusSM), style.Padding(Space2, bodyRightPadding, Space2, Space3),
									style.Width(style.Fill), style.LineHeight(textAreaLineHeight),
									style.MinHeight(4*bodyFont*textAreaLineHeight+bodyPad),
									style.MaxHeight(10*bodyFont*textAreaLineHeight+bodyPad),
								)
							})).
							Disabled(isBusy)
						IconButton(IconButtonProps{
							Key:      "git-pr-create-ai",
							Icon:     IconSparkles(),
							Label:    locale.T("gitAIGenerate"),
							Tooltip:  locale.T("gitAIGenerate"),
							Variant:  ButtonGhost,
							Size:     ControlSM,
							Loading:  isGenerating,
							Disabled: func() bool { return isBusy() || !isGenerateCommitMessageEnabled(d.s) },
							OnClick:  d.generate,
						}).Style(style.Position(style.Absolute), style.Top(Space2), style.Right(Space2))
					})

					errMemo := ui.NewMemo(func() string {
						gitPaneAreaSignal(d.s, "pr-create").Get()
						d.mu.Lock()
						errText := d.err
						d.mu.Unlock()
						return errText
					})
					ui.Show(func() bool { return errMemo.Get() != "" }, func() {
						ui.Text(errMemo).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeDanger()), style.Width(style.Fill), style.MaxLines(3))
							}))
					})

					FormActions("git-pr-create-actions", func() {
						Button(ButtonOpts{
							Key:     "git-pr-create-cancel",
							Text:    locale.T("commonCancel"),
							Variant: ButtonSecondary,
							OnClick: d.close,
						})
						type submitBtnKey struct {
							needsPush  bool
							generating bool
						}
						submitKeyMemo := ui.NewMemo(func() submitBtnKey {
							gitPaneAreaSignal(d.s, "pr-create").Get()
							d.mu.Lock()
							st := d.state
							d.mu.Unlock()
							return submitBtnKey{
								needsPush:  !st.HasUpstream || st.Ahead > 0,
								generating: isGenerating(),
							}
						})
						ui.DynamicOn(submitKeyMemo.Get, func(k submitBtnKey) {
							submitText := locale.T("gitCreate")
							if k.needsPush {
								submitText = locale.T("gitPushAndCreate")
							}
							tip := ""
							if k.generating {
								tip = locale.T("gitGeneratingPRContent")
							}
							Button(ButtonOpts{
								Key:      "git-pr-create-submit",
								Text:     submitText,
								Variant:  ButtonPrimary,
								Disabled: func() bool { return strings.TrimSpace(titleSig.Get()) == "" || isGenerating() || isBusy() },
								Loading:  isBusy,
								Tooltip:  tip,
								OnClick:  func() { d.submit() },
							})
						})
					})
				})
			})
		})
	})
}

func filterPRBaseBranches(candidates []string, head string) []string {
	seen := make(map[string]struct{}, len(candidates))
	out := make([]string, 0, len(candidates))
	for _, b := range candidates {
		b = strings.TrimSpace(b)
		if b == "" || b == head {
			continue
		}
		if _, ok := seen[b]; ok {
			continue
		}
		seen[b] = struct{}{}
		out = append(out, b)
	}
	return out
}

func defaultPRBaseBranch(branches []string) string {
	hasMaster := false
	for _, b := range branches {
		if b == "main" {
			return "main"
		}
		if b == "master" {
			hasMaster = true
		}
	}
	if hasMaster {
		return "master"
	}
	if len(branches) > 0 {
		return branches[0]
	}
	return ""
}

func parsePRNumberFromURL(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	path := raw
	if u, err := url.Parse(raw); err == nil && u.Path != "" {
		path = u.Path
	} else if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	path = strings.TrimRight(path, "/")
	if path == "" {
		return 0
	}
	idx := strings.LastIndex(path, "/")
	seg := path[idx+1:]
	if seg == "" {
		return 0
	}
	n, err := strconv.Atoi(seg)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// GitPullRequestCreateURL 按桌面端「创建合并请求」的规则，把远端地址与分支名拼成
// 创建 PR/MR 的网页地址；remoteURL 可以是 ssh / https / SCP 等任意 git remote 形式。
// 供远程协议（git.pr.createUrl）复用，避免另一处再实现一套规则；
// 地址为空或识别不到托管平台时返回空串。
func GitPullRequestCreateURL(remoteURL, branch string) string {
	return gitPullRequestFormURL(normalizeGitRemoteURL(remoteURL), branch, "", "")
}

// gitPullRequestFormURL 在创建合并请求的地址上追加标题与正文，让浏览器预填两者的表单。
func gitPullRequestFormURL(repoURL, branch, title, body string) string {
	base := gitPullRequestURL(repoURL, branch)
	if base == "" {
		return ""
	}
	title = strings.TrimSpace(title)
	body = strings.TrimSpace(body)
	if title == "" && body == "" {
		return base
	}

	values := url.Values{}
	if strings.Contains(strings.ToLower(repoURL), "gitlab") {
		if title != "" {
			values.Set("merge_request[title]", title)
		}
		if body != "" {
			values.Set("merge_request[description]", body)
		}
	} else {
		if title != "" {
			values.Set("title", title)
		}
		if body != "" {
			values.Set("body", body)
		}
	}

	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	return base + sep + values.Encode()
}
