package mcodeui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
	"mcode/internal/locale"
)

// modalDragGitStash 是「贮藏列表」弹窗的拖拽 key。
const modalDragGitStash = "modal-drag-git-stash"

// gitStashCardWidth 是贮藏列表弹窗卡片的宽度。
const gitStashCardWidth float32 = 480

// gitStashClient 是贮藏列表弹窗需要的后端能力，由 app.Client 实现。
// 这里用小接口加类型断言接入，不往 ui/client.go 的大接口上加方法。
type gitStashClient interface {
	// GitStashList 列出会话所在仓库的贮藏记录，最新一条在最前。
	GitStashList(ctx context.Context, threadID string) ([]git.StashEntry, error)
	// GitStashApply 应用指定序号的贮藏，记录保留。
	GitStashApply(ctx context.Context, threadID string, index int) error
	// GitStashDrop 删除指定序号的贮藏记录。
	GitStashDrop(ctx context.Context, threadID string, index int) error
	// GitStashPopAt 应用并删除指定序号的贮藏。
	GitStashPopAt(ctx context.Context, threadID string, index int) error
}

// gitStashDialog 独立保存贮藏弹窗状态，不创建原生窗口。
type gitStashDialog struct {
	mu            sync.Mutex
	s             *chatState
	threadID      string
	open, loading bool
	err, busy     string
	entries       []git.StashEntry
	confirmAt     int
	seq           uint64
	cancel        context.CancelFunc
	message       string // 只在 UI 线程读写。
}

type gitStashPushClient interface {
	GitStashPush(ctx context.Context, threadID, message string) error
}

func (f *gitStashDialog) invalidate() { invalidateGitPaneArea(f.s, "stash") }

// stashClient 从当前会话客户端里取出贮藏能力，客户端不支持时返回 false。
func (f *gitStashDialog) stashClient() (gitStashClient, bool) {
	if f == nil || f.s == nil || f.s.client == nil {
		return nil, false
	}
	client, ok := f.s.client.(gitStashClient)
	return client, ok
}

// openStashDialog 打开贮藏列表弹窗并异步读取列表。
func (f *gitStashDialog) openStashDialog() {
	if f == nil {
		return
	}
	st := f
	st.mu.Lock()
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
	st.open = true
	st.loading = true
	st.err = ""
	st.busy = ""
	st.entries = nil
	st.confirmAt = -1
	st.seq++
	st.mu.Unlock()
	f.invalidate()
	f.fetchStashEntries()
}

// closeStashDialog 关闭贮藏列表弹窗，并丢弃在途请求的结果。
func (f *gitStashDialog) closeStashDialog() {
	if f == nil {
		return
	}
	st := f
	st.mu.Lock()
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
	st.open = false
	st.loading = false
	st.err = ""
	st.busy = ""
	st.confirmAt = -1
	st.seq++
	st.mu.Unlock()
	modalDragReset(modalDragGitStash)
	f.invalidate()
}

// fetchStashEntries 在后台读取贮藏列表；只保留最后一次请求的结果。
func (f *gitStashDialog) fetchStashEntries() {
	st := f
	client, ok := f.stashClient()
	if !ok {
		st.mu.Lock()
		st.loading = false
		st.err = locale.T("gitStashListUnsupported")
		st.mu.Unlock()
		f.invalidate()
		return
	}

	st.mu.Lock()
	if !st.open || st.busy != "" {
		st.mu.Unlock()
		return
	}
	if st.cancel != nil {
		st.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	st.cancel = cancel
	st.loading = true
	st.seq++
	seq := st.seq
	st.mu.Unlock()

	threadID := f.threadID
	go func() {
		defer cancel()
		entries, err := client.GitStashList(ctx, threadID)
		st.mu.Lock()
		if st.seq != seq {
			// 弹窗已关闭或有更新的请求：丢弃这次结果。
			st.mu.Unlock()
			return
		}
		st.loading = false
		st.cancel = nil
		if err != nil {
			st.err = locale.T("gitStashListFailed", "err", err.Error())
		} else {
			st.entries = entries
			st.err = ""
		}
		st.mu.Unlock()
		f.invalidate()
	}()
}

func gitStashFailMessage(action string, err error) string {
	msg := err.Error()
	switch action {
	case "apply":
		return locale.T("gitStashApplyFailed", "err", msg)
	case "pop":
		return locale.T("gitStashPopFailed", "err", msg)
	case "drop":
		return locale.T("gitStashDropFailed", "err", msg)
	default:
		return locale.T("gitStashFailed", "err", msg)
	}
}

// runStashOp 在后台执行一条贮藏操作，成功后刷新贮藏列表与 Git 状态。
func (f *gitStashDialog) runStashOp(action, doneToast string, op func(context.Context) error) {
	if f == nil {
		return
	}
	st := f
	st.mu.Lock()
	if !st.open || st.busy != "" {
		st.mu.Unlock()
		return
	}
	if action != "drop" && f.s.isThreadRunning(f.threadID) {
		st.err = locale.T("gitAgentBusy")
		st.mu.Unlock()
		f.invalidate()
		return
	}
	if st.cancel != nil {
		st.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	st.cancel = cancel
	st.seq++
	seq := st.seq
	st.loading = false
	st.busy = action
	st.err = ""
	st.confirmAt = -1
	st.mu.Unlock()
	f.invalidate()

	go func() {
		defer cancel()
		err := op(ctx)
		if err == nil {
			if doneToast != "" {
				f.s.setToast(doneToast)
			}
			f.s.gitChanged(f.threadID)
		}
		st.mu.Lock()
		if seq != st.seq || !st.open {
			st.mu.Unlock()
			return
		}
		st.cancel = nil
		st.busy = ""
		if err != nil {
			st.err = gitStashFailMessage(action, err)
		}
		st.mu.Unlock()
		if err != nil {
			f.invalidate()
			return
		}
		f.fetchStashEntries()
	}()
}

func (f *gitStashDialog) pushStash() {
	client, ok := f.s.client.(gitStashPushClient)
	if !ok {
		return
	}
	message := strings.TrimSpace(f.message)
	f.runStashOp("push", locale.T("gitStashPushed"), func(ctx context.Context) error {
		return client.GitStashPush(ctx, f.threadID, message)
	})
}

// applyStash 应用指定序号的贮藏，记录保留。
func (f *gitStashDialog) applyStash(index int) {
	client, ok := f.stashClient()
	if !ok {
		return
	}
	threadID := f.threadID
	f.runStashOp("apply", locale.T("gitStashApplied"), func(ctx context.Context) error {
		return client.GitStashApply(ctx, threadID, index)
	})
}

// popStash 应用并删除指定序号的贮藏。
func (f *gitStashDialog) popStash(index int) {
	client, ok := f.stashClient()
	if !ok {
		return
	}
	threadID := f.threadID
	f.runStashOp("pop", locale.T("gitStashPopped"), func(ctx context.Context) error {
		return client.GitStashPopAt(ctx, threadID, index)
	})
}

// dropStash 删除指定序号的贮藏记录。
func (f *gitStashDialog) dropStash(index int) {
	client, ok := f.stashClient()
	if !ok {
		return
	}
	threadID := f.threadID
	f.runStashOp("drop", locale.T("gitStashDropped"), func(ctx context.Context) error {
		return client.GitStashDrop(ctx, threadID, index)
	})
}

// confirmDropStash 把某一行的删除按钮切换成二次确认。
func (f *gitStashDialog) confirmDropStash(index int) {
	st := f
	st.mu.Lock()
	st.confirmAt = index
	st.mu.Unlock()
	f.invalidate()
}

// cancelDropStash 取消删除的二次确认。
func (f *gitStashDialog) cancelDropStash() {
	st := f
	st.mu.Lock()
	st.confirmAt = -1
	st.mu.Unlock()
	f.invalidate()
}

// renderGitStashDialog 渲染「贮藏列表」弹窗，必须在组件挂载时调用。
func renderGitStashDialog(f *gitStashDialog) {
	if f == nil {
		return
	}
	bindGitPaneUIContext(f.s, ui.Current())
	openSig := ui.NewSignal(false)
	msgSig := ui.NewSignal(f.message)

	ui.Watch(func() bool {
		gitPaneAreaSignal(f.s, "stash").Get()
		f.mu.Lock()
		open := f.open
		f.mu.Unlock()
		return open
	}, func(open, _ bool) {
		openSig.Set(open)
		if open && msgSig.Peek() != f.message {
			msgSig.Set(f.message)
		}
		if !open {
			modalDragReset(modalDragGitStash)
		}
	})
	ui.Watch(openSig.Get, func(open, wasOpen bool) {
		if wasOpen && !open {
			f.closeStashDialog()
		}
	})
	ui.Watch(msgSig.Get, func(v, _ string) {
		f.message = v
	})

	size := ui.Current().Size()
	modalDragModal(modalDragGitStash, openSig, func() {
		ui.Column().Key("modal-git-stash-card").
			Style(style.Dynamic(func() style.Attr {
				sz := size.Get()
				width, height := modalResizeSize(modalDragGitStash, gitStashCardWidth, max(400, sz.Height-120), 360, 240, sz.Width, sz.Height)
				return style.Of(
					style.Width(width), style.Height(height),
					style.Background(ThemeSurface()), style.BorderColor(ThemeBorder()), style.BorderWidth(Hairline),
					style.Radius(RadiusLG), style.Padding(Space5), style.Gap(Space4), motionDialog(),
				)
			})).
			Children(func() {
				// 标题行同时是弹窗的拖拽把手。
				modalDragHandle(modalDragGitStash, ui.Row().Key("modal-git-stash-title-row").Style(style.Width(style.Fill), style.Align(style.Center), modalDragHandleStyle).Children(func() {
					ui.Text(locale.T("gitStashListTitle")).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(style.FontSize(uiFont(TypeTitle)), style.FontWeight(600), style.TextColor(ThemePrimaryText()))
						}))
					ui.Spacer()
					ui.Show(func() bool {
						gitPaneAreaSignal(f.s, "stash").Get()
						f.mu.Lock()
						b := f.busy != ""
						f.mu.Unlock()
						return b
					}, func() {
						LoadingIndicator(nil, "", IconSM)
					})
				}))

				ui.Row().Key("modal-git-stash-create").Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).Children(func() {
					TextField(TextFieldProps{Key: "modal-git-stash-message", Value: msgSig, Label: locale.T("gitStashMessage"), Placeholder: locale.T("gitStashMessage"), FillWidth: true})
					pushTipMemo := ui.NewMemo(func() string {
						gitPaneAreaSignal(f.s, "stash").Get()
						f.mu.Lock()
						busy := f.busy
						f.mu.Unlock()
						_, supported := f.s.client.(gitStashPushClient)
						running := f.s.isThreadRunning(f.threadID)
						if !supported {
							return locale.T("gitStashPushUnsupported")
						}
						if running {
							return locale.T("gitAgentBusy")
						}
						if busy != "" {
							return locale.T("gitOpInProgress")
						}
						return ""
					})
					ui.DynamicOn(pushTipMemo.Get, func(tip string) {
						Button(ButtonOpts{
							Key:     "modal-git-stash-push",
							Text:    locale.T("gitStash"),
							Variant: ButtonPrimary,
							Disabled: func() bool {
								gitPaneAreaSignal(f.s, "stash").Get()
								f.mu.Lock()
								busy := f.busy
								f.mu.Unlock()
								_, supported := f.s.client.(gitStashPushClient)
								return !supported || f.s.isThreadRunning(f.threadID) || busy != ""
							},
							Tooltip: tip,
							OnClick: f.pushStash,
						})
					})
				})

				stashModeMemo := ui.NewMemo(func() string {
					gitPaneAreaSignal(f.s, "stash").Get()
					f.mu.Lock()
					loading := f.loading
					empty := len(f.entries) == 0
					f.mu.Unlock()
					if loading {
						return "loading"
					}
					if empty {
						return "empty"
					}
					return "list"
				})
				ui.DynamicOn(stashModeMemo.Get, func(mode string) {
					switch mode {
					case "loading":
						ui.Row().Key("modal-git-stash-loading").
							Style(style.Gap(Space2), style.Align(style.Center)).
							Children(func() {
								LoadingIndicator(nil, locale.T("gitStashLoading"), IconSM)
							})
					case "empty":
						ui.Text(locale.T("gitStashEmpty")).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeSecondaryText()))
							}))
					case "list":
						renderGitStashList(f)
					}
				})
				errMemo := ui.NewMemo(func() string {
					gitPaneAreaSignal(f.s, "stash").Get()
					f.mu.Lock()
					errText := f.err
					f.mu.Unlock()
					return errText
				})
				ui.Show(func() bool { return errMemo.Get() != "" }, func() {
					ui.Text(errMemo).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()), style.MaxLines(3))
						}))
				})

				ui.Row().Key("modal-git-stash-actions").
					Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Center), style.Justify(style.End)).
					Children(func() {
						Button(ButtonOpts{
							Key:     "modal-git-stash-refresh",
							Text:    locale.T("gitRefresh"),
							Variant: ButtonSecondary,
							Disabled: func() bool {
								gitPaneAreaSignal(f.s, "stash").Get()
								f.mu.Lock()
								disabled := f.loading || f.busy != ""
								f.mu.Unlock()
								return disabled
							},
							OnClick: func() {
								f.fetchStashEntries()
							},
						})
						Button(ButtonOpts{
							Key:     "modal-git-stash-close",
							Text:    locale.T("commonClose"),
							Variant: ButtonPrimary,
							OnClick: func() {
								f.closeStashDialog()
							},
						})
					})
				modalResizeGrips(modalDragGitStash, gitStashCardWidth, max(400, size.Peek().Height-120))
			})
	})
}

// renderGitStashList 渲染贮藏条目列表：消息在上，序号、分支与相对时间在下，右侧是操作按钮。
func renderGitStashList(f *gitStashDialog) {
	entriesMemo := ui.NewMemoFunc(func() []git.StashEntry {
		gitPaneAreaSignal(f.s, "stash").Get()
		f.mu.Lock()
		entries := append([]git.StashEntry(nil), f.entries...)
		f.mu.Unlock()
		return entries
	}, slices.Equal)
	ui.ScrollView().Key("modal-git-stash-scroll").
		Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).
		Children(func() {
			ui.Column().Key("modal-git-stash-list").
				Style(style.Width(style.Fill), style.Gap(Space2)).
				Children(func() {
					ui.For(entriesMemo, func(entry git.StashEntry) string {
						if entry.Ref != "" {
							return entry.Ref
						}
						return fmt.Sprintf("stash@{%d}", entry.Index)
					}, func(entry git.StashEntry) {
						renderGitStashRow(f, entry)
					})
				})
		})
}

// renderGitStashRow 渲染一条贮藏记录；待确认删除的那一行把按钮换成「确认删除 / 取消」。
func renderGitStashRow(f *gitStashDialog, entry git.StashEntry) {
	key := fmt.Sprintf("modal-git-stash-row-%d", entry.Index)
	title := strings.TrimSpace(entry.Message)
	if title == "" {
		title = entry.Ref
	}
	isBusy := func() bool {
		gitPaneAreaSignal(f.s, "stash").Get()
		f.mu.Lock()
		b := f.busy != ""
		f.mu.Unlock()
		return b
	}
	isConfirming := func() bool {
		gitPaneAreaSignal(f.s, "stash").Get()
		f.mu.Lock()
		ok := f.confirmAt == entry.Index
		f.mu.Unlock()
		return ok
	}

	ui.Row().Key(key).
		Style(style.Dynamic(func() style.Attr {
			return style.Of(
				style.Width(style.Fill), style.Padding(Space3, Space3),
				style.Radius(RadiusMD), style.Gap(Space3), style.Align(style.Center),
				style.Background(ThemeHover().Alpha(0.35)), motionListItem(),
			)
		})).
		Children(func() {
			ui.Column().Key(key+"-text").
				Style(style.Grow(1), style.Gap(Space0)).
				Children(func() {
					ui.Text(title).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemePrimaryText()), style.SingleLine(true))
						}))
					ui.Text(gitStashEntryMeta(entry)).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
						}))
				})

			ui.Show(isConfirming, func() {
				Button(ButtonOpts{
					Key:      key + "-confirm",
					Text:     locale.T("gitConfirmDelete"),
					Variant:  ButtonDanger,
					Disabled: isBusy,
					OnClick: func() {
						f.dropStash(entry.Index)
					},
				})
				Button(ButtonOpts{
					Key:      key + "-cancel",
					Text:     locale.T("commonCancel"),
					Variant:  ButtonSecondary,
					Disabled: isBusy,
					OnClick: func() {
						f.cancelDropStash()
					},
				})
			}, func() {
				tipMemo := ui.NewMemo(func() string {
					if f.s.isThreadRunning(f.threadID) {
						return locale.T("gitAgentBusy")
					}
					return ""
				})
				ui.DynamicOn(tipMemo.Get, func(tip string) {
					Button(ButtonOpts{
						Key:      key + "-apply",
						Text:     locale.T("gitStashApply"),
						Variant:  ButtonSecondary,
						Disabled: func() bool { return isBusy() || f.s.isThreadRunning(f.threadID) },
						Tooltip:  tip,
						OnClick: func() {
							f.applyStash(entry.Index)
						},
					})
					Button(ButtonOpts{
						Key:      key + "-pop",
						Text:     locale.T("gitStashPop"),
						Variant:  ButtonSecondary,
						Disabled: func() bool { return isBusy() || f.s.isThreadRunning(f.threadID) },
						Tooltip:  tip,
						OnClick: func() {
							f.popStash(entry.Index)
						},
					})
				})
				Button(ButtonOpts{
					Key:      key + "-drop",
					Text:     locale.T("commonDelete"),
					Variant:  ButtonDanger,
					Disabled: isBusy,
					OnClick: func() {
						f.confirmDropStash(entry.Index)
					},
				})
			})
		})
}

// gitStashEntryMeta 拼出条目下方的辅助信息：序号、来源分支与相对时间。
func gitStashEntryMeta(entry git.StashEntry) string {
	ref := entry.Ref
	if ref == "" {
		ref = fmt.Sprintf("stash@{%d}", entry.Index)
	}
	parts := []string{ref}
	if branch := strings.TrimSpace(entry.Branch); branch != "" {
		parts = append(parts, locale.T("gitBranchNamed", "branch", branch))
	}
	if rel := formatRelativeTime(entry.CreatedAt); rel != "" {
		parts = append(parts, rel)
	}
	return strings.Join(parts, " · ")
}
