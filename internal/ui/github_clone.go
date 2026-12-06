package mcodeui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/locale"
	"mcode/internal/procattr"
	"mcode/internal/providers/loginenv"
)

// githubReposLimit 是 gh repo list 拉取的仓库数量上限。
const githubReposLimit = 50

var errGitMissing = errors.New("未找到 git 命令")

func showGitInstallButton(gitMissing bool, goos string) bool {
	return gitMissing && goos == "windows"
}

// GitHub 克隆面板的卡片宽度与仓库列表高度。
const (
	githubCloneCardWidth   float32 = 460
	githubCloneReposHeight float32 = 220
)

// githubCloneResult 是后台任务（gh 列仓库、目录选择、git clone）回传给 UI 线程的结果，
// 界面状态只在 UI 线程写入，后台只投递结果。
type githubCloneResult struct {
	kind     string // "repos"、"dir"、"cloned"、"error"
	repos    []string
	dir      string
	fullName string
	project  Project
	err      error
}

// githubCloneState 是 GitHub 克隆面板的界面状态，仅 UI 线程读写；
// 后台 goroutine 通过 results 通道回传结果。
type githubCloneState struct {
	open         bool
	search       string // 输入框：Git URL 或 owner/repo
	parentDir    string // 克隆到的父目录
	repos        []string
	reposLoaded  bool
	reposLoading bool
	reposErr     string
	cloning      bool
	cloningName  string
	errMsg       string
	gitMissing   bool
	results      chan githubCloneResult
}

// getGitHubCloneState 返回 chatState 上的克隆面板状态。
func getGitHubCloneState(s *chatState) *githubCloneState {
	st := getChatUIState(s)
	if st == nil {
		return nil
	}
	return &st.clone
}

// openGitHubClonePanel 打开克隆面板（侧边栏入口、空态项目浮层入口与测试共用）。
func openGitHubClonePanel(s *chatState) {
	cs := getGitHubCloneState(s)
	if cs == nil {
		return
	}
	if strings.TrimSpace(cs.parentDir) == "" && uiStatePersistenceEnabled(s) {
		if dir := loadLastCloneDir(); dir != "" {
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				cs.parentDir = dir
			}
		}
	}
	cs.open = true
	cs.errMsg = ""
	cs.gitMissing = false
	if !cs.reposLoaded {
		loadGitHubRepos(s, cs)
	}
	invalidateGitPaneArea(s, "clone")
}

// closeGitHubClonePanel 关闭克隆面板。
func closeGitHubClonePanel(s *chatState) {
	cs := getGitHubCloneState(s)
	if cs == nil {
		return
	}
	cs.open = false
	cs.errMsg = ""
	cs.gitMissing = false
	invalidateGitPaneArea(s, "clone")
}

// validateGitHubSegment 校验 owner 或仓库名只含 GitHub 允许的字符。
func validateGitHubSegment(seg string) bool {
	if seg == "" {
		return false
	}
	for _, r := range seg {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}

// parseGitHubRepo 解析用户输入的 Git URL 或 owner/repo，返回规范的 owner/repo。
// 支持 git@github.com:owner/repo.git、ssh://git@github.com/owner/repo.git、
// https://github.com/owner/repo(.git)、github.com/owner/repo 以及 owner/repo。
func parseGitHubRepo(input string) (string, bool) {
	path := strings.TrimSpace(input)
	if path == "" {
		return "", false
	}
	allowsExtraPath := false
	switch {
	case strings.HasPrefix(path, "git@github.com:"):
		path = strings.TrimPrefix(path, "git@github.com:")
	case strings.HasPrefix(path, "ssh://git@github.com/"):
		path = strings.TrimPrefix(path, "ssh://git@github.com/")
		allowsExtraPath = true
	case strings.HasPrefix(path, "https://"):
		rest := strings.TrimPrefix(path, "https://")
		host, tail, ok := strings.Cut(rest, "/")
		if !ok || host != "github.com" {
			return "", false
		}
		path, allowsExtraPath = tail, true
	case strings.HasPrefix(path, "http://"):
		rest := strings.TrimPrefix(path, "http://")
		host, tail, ok := strings.Cut(rest, "/")
		if !ok || host != "github.com" {
			return "", false
		}
		path, allowsExtraPath = tail, true
	case strings.HasPrefix(path, "github.com/"):
		path = strings.TrimPrefix(path, "github.com/")
		allowsExtraPath = true
	}
	// 去掉查询串与锚点，避免把 ?tab=readme 之类当成路径。
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	segments := make([]string, 0, 2)
	for _, seg := range strings.Split(path, "/") {
		if seg != "" {
			segments = append(segments, seg)
		}
	}
	if len(segments) < 2 {
		return "", false
	}
	if len(segments) > 2 && !allowsExtraPath {
		return "", false
	}
	owner := segments[0]
	repo := strings.TrimSuffix(segments[1], ".git")
	if !validateGitHubSegment(owner) || !validateGitHubSegment(repo) {
		return "", false
	}
	return owner + "/" + repo, true
}

// githubCloneURL 把 owner/repo 转换为 https 克隆地址。
func githubCloneURL(fullName string) string {
	return "https://github.com/" + fullName + ".git"
}

// repoDirName 从 Git URL 或 owner/repo 提取克隆目录名（仓库名）。
func repoDirName(input string) string {
	if fullName, ok := parseGitHubRepo(input); ok {
		return fullName[strings.Index(fullName, "/")+1:]
	}
	trimmed := strings.TrimSpace(input)
	if i := strings.IndexAny(trimmed, "?#"); i >= 0 {
		trimmed = trimmed[:i]
	}
	trimmed = strings.TrimSuffix(trimmed, "/")
	trimmed = strings.TrimSuffix(trimmed, ".git")
	if i := strings.LastIndex(trimmed, "/"); i >= 0 {
		trimmed = trimmed[i+1:]
	} else if i := strings.LastIndex(trimmed, ":"); i >= 0 {
		trimmed = trimmed[i+1:]
	}
	return trimmed
}

// cloneTargetDir 拼接克隆目标目录：父目录 + 仓库名。
func cloneTargetDir(parentDir, input string) string {
	name := repoDirName(input)
	if name == "" {
		return ""
	}
	return filepath.Join(parentDir, name)
}

// cloneNameFromInput 返回用于展示与解析的规范 owner/repo，解析失败时返回去掉空白的原文。
func cloneNameFromInput(input string) string {
	if fullName, ok := parseGitHubRepo(input); ok {
		return fullName
	}
	return strings.TrimSpace(input)
}

// listGitHubRepos 调用本机 gh 命令列出仓库（gh repo list --limit 50 --json nameWithOwner）。
// 未安装 gh 或命令失败时返回错误，由界面提示用户直接粘贴 URL。
func listGitHubRepos(ctx context.Context) ([]string, error) {
	// GUI 进程的 PATH 不带登录 Shell 的目录，用登录环境查找 gh。
	ghPath, err := loginenv.LookPath("gh")
	if err != nil {
		return nil, errors.New(locale.T("miscGhNotFound"))
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := procattr.HideWindow(exec.CommandContext(ctx, ghPath, "repo", "list", "--limit", "50", "--json", "nameWithOwner"))
	// gh 需要登录环境里的配置与凭据环境变量。
	cmd.Env = loginenv.Environ()
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var parsed []struct {
		NameWithOwner string `json:"nameWithOwner"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, err
	}
	repos := make([]string, 0, len(parsed))
	for _, r := range parsed {
		if r.NameWithOwner != "" {
			repos = append(repos, r.NameWithOwner)
		}
	}
	return repos, nil
}

// runGitClone 执行 git clone <url> <dir>（os/exec，不引入 cgo）。
func runGitClone(ctx context.Context, url, dir string) error {
	// GUI 进程的 PATH 不带登录 Shell 的目录，用登录环境查找 git。
	gitPath, err := loginenv.LookPath("git")
	if err != nil {
		return errGitMissing
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := procattr.HideWindow(exec.CommandContext(ctx, gitPath, "clone", "--", url, dir))
	// git 依赖登录环境里的 GIT_* 变量与 credentials 配置。
	cmd.Env = loginenv.Environ()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			if idx := strings.IndexByte(msg, '\n'); idx >= 0 {
				msg = msg[:idx]
			}
			return errors.New(msg)
		}
		return err
	}
	return nil
}

// loadGitHubRepos 在后台用 gh 列出仓库，结果通过 results 通道回到 UI 线程。
func loadGitHubRepos(s *chatState, cs *githubCloneState) {
	if cs == nil || cs.reposLoaded || cs.reposLoading {
		return
	}
	cs.reposLoading = true
	invalidateGitPaneArea(s, "clone")
	results := cs.results
	go func() {
		repos, err := listGitHubRepos(context.Background())
		results <- githubCloneResult{kind: "repos", repos: repos, err: err}
		invalidateGitPaneArea(s, "clone")
	}()
}

// pickGitHubCloneDir 在后台弹出目录选择框，结果通过 results 通道回到 UI 线程。
// 复用 promptAddProject 的选择器注入方式（WithPickFolder）。
func pickGitHubCloneDir(s *chatState, cs *githubCloneState) {
	if cs == nil {
		return
	}
	s.mu.Lock()
	pickFn := s.pickFolder
	s.mu.Unlock()

	results := cs.results
	go func() {
		var (
			path string
			ok   bool
			err  error
		)
		switch {
		case pickFn != nil:
			path, ok = pickFn()
		case pickFolderDialog != nil:
			path, ok, err = pickFolderDialog()
		default:
			path, ok, err = defaultPickFolder()
		}
		if err != nil {
			results <- githubCloneResult{kind: "error", err: err}
		} else if ok && path != "" {
			results <- githubCloneResult{kind: "dir", dir: path}
		}
		invalidateGitPaneArea(s, "clone")
	}()
}

// startGitHubClone 校验输入并启动后台克隆：git clone 成功后把目录添加为项目并切换过去。
func startGitHubClone(s *chatState, cs *githubCloneState) {
	if cs == nil || cs.cloning {
		return
	}
	cs.gitMissing = false
	fullName, ok := parseGitHubRepo(cs.search)
	if !ok {
		cs.errMsg = locale.T("miscCloneEnterRepo")
		invalidateGitPaneArea(s, "clone")
		return
	}
	parentDir := strings.TrimSpace(cs.parentDir)
	if parentDir == "" {
		cs.errMsg = locale.T("miscCloneSelectDir")
		invalidateGitPaneArea(s, "clone")
		return
	}
	dir := cloneTargetDir(parentDir, fullName)
	if dir == "" {
		cs.errMsg = locale.T("miscCloneParseFailed")
		invalidateGitPaneArea(s, "clone")
		return
	}
	if _, err := os.Stat(dir); err == nil {
		cs.errMsg = locale.T("miscCloneDirExists", "dir", dir)
		invalidateGitPaneArea(s, "clone")
		return
	}

	cs.cloning = true
	cs.cloningName = fullName
	cs.errMsg = ""
	results := cs.results
	invalidateGitPaneArea(s, "clone")

	go func() {
		ctx := context.Background()
		if err := runGitClone(ctx, githubCloneURL(fullName), dir); err != nil {
			results <- githubCloneResult{kind: "error", err: err, fullName: fullName}
			invalidateGitPaneArea(s, "clone")
			return
		}
		proj, err := s.client.AddProject(ctx, dir)
		if err != nil {
			results <- githubCloneResult{kind: "error", err: err, fullName: fullName, dir: dir}
			invalidateGitPaneArea(s, "clone")
			return
		}
		results <- githubCloneResult{kind: "cloned", dir: dir, fullName: fullName, project: proj}
		invalidateGitPaneArea(s, "clone")
	}()
}

// drainGitHubCloneResults 在渲染时消费后台结果，保证界面状态只在 UI 线程更新。
func drainGitHubCloneResults(s *chatState, cs *githubCloneState) {
	if cs == nil {
		return
	}
	// 克隆完成后需要按项目名切换，这里缓存 AddProject 的返回值。
	reposChanged := false
	for {
		select {
		case res := <-cs.results:
			switch res.kind {
			case "repos":
				cs.reposLoading = false
				cs.reposLoaded = true
				if res.err != nil {
					cs.reposErr = res.err.Error()
				} else {
					cs.reposErr = ""
					cs.repos = res.repos
				}
				reposChanged = true
			case "dir":
				cs.parentDir = res.dir
				persistLastCloneDir(s, res.dir)
			case "cloned":
				cs.cloning = false
				cs.cloningName = ""
				cs.open = false
				cs.search = ""
				cs.errMsg = ""
				// 添加项目并切换到该项目下的新会话
				s.loadProjects()
				if res.project.ID != "" {
					s.createThread(res.project.ID)
				}
				s.setToast(locale.T("miscCloneSucceeded", "repo", res.fullName))
			case "error":
				cs.cloning = false
				cs.cloningName = ""
				cs.gitMissing = errors.Is(res.err, errGitMissing)
				errText := res.err.Error()
				if cs.gitMissing {
					errText = locale.T("miscGitNotFound")
				}
				cs.errMsg = locale.T("miscCloneFailed", "err", errText)
			case "install-error":
				cs.errMsg = locale.T("miscCloneOpenTerminalErr", "err", res.err.Error())
				cs.gitMissing = false
			}
		default:
			if reposChanged {
				publishGitPaneArea(getGitPaneState(s), "clone")
			}
			return
		}
	}
}

func gitHubCloneTrack(s *chatState) {
	s.selectionSignal().Get()
	gitPaneAreaSignal(s, "clone").Get()
}

// renderGitHubClonePanel 渲染 GitHub 克隆面板：
// 居中不透明浮动卡片（宽 460），支持粘贴 Git URL 或从 gh 仓库列表选择，选择目录后克隆。
func renderGitHubClonePanel(s *chatState) {
	if s == nil {
		return
	}
	bindGitPaneUIContext(s, ui.Current())
	cs := getGitHubCloneState(s)
	if cs == nil {
		return
	}
	openSig := ui.NewSignal(cs.open)
	searchSig := ui.NewSignal(cs.search)
	type cloneRevision struct {
		tid string
		rev uint64
	}
	ui.Watch(func() cloneRevision {
		return cloneRevision{s.selectionSignal().Get(), gitPaneAreaSignal(s, "clone").Get()}
	}, func(_, _ cloneRevision) {
		drainGitHubCloneResults(s, cs)
		openSig.Set(cs.open)
		if cs.open && searchSig.Peek() != cs.search {
			searchSig.Set(cs.search)
		}
	})
	ui.Watch(openSig.Get, func(open, wasOpen bool) {
		if wasOpen && !open {
			modalDragReset(modalDragGitHubClone)
			closeGitHubClonePanel(s)
		}
	})
	ui.Watch(searchSig.Get, func(v, _ string) {
		cs.search = v
	})

	size := ui.Current().Size()
	modalDragModal(modalDragGitHubClone, openSig, func() {
		ui.Column().Key("github-clone-card").
			Style(style.Dynamic(func() style.Attr {
				sz := size.Get()
				width, height := modalResizeSize(modalDragGitHubClone, githubCloneCardWidth, 500, 360, 240, sz.Width, sz.Height)
				return style.Of(
					style.Width(width), style.Height(height),
					style.Background(ThemeSurface()), style.BorderWidth(Hairline), style.BorderColor(ThemeBorder()),
					style.Radius(RadiusXL), style.Padding(Space5), style.Gap(Space4), motionDialog(),
				)
			})).
			Children(func() {
				// 标题行：GitHub 图标 + 标题说明 + 关闭按钮，整行兼作弹窗的拖拽把手
				modalDragHandle(modalDragGitHubClone, ui.Row().Key("github-clone-header").
					Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Center), modalDragHandleStyle).
					Children(func() {
						ui.Icon(IconGitFork()).Style(style.Dynamic(func() style.Attr {
							return style.Of(style.Width(IconMD), style.Height(IconMD), style.TextColor(ThemePrimaryText()))
						}))
						ui.Text(locale.T("miscCloneTitle")).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.Grow(1), style.FontSize(uiFont(TypeProse)), style.FontWeight(600), style.TextColor(ThemePrimaryText()), style.SingleLine(true))
							}))
						IconButton(IconButtonProps{
							Icon:  IconX(),
							Label: locale.T("commonClose"),
							OnClick: func() {
								closeGitHubClonePanel(s)
							},
							Variant: ButtonGhost,
							Size:    ControlMD,
						})
					}))

				in := ui.TextInput(searchSig).
					Placeholder(locale.T("miscCloneSearchPlaceholder")).
					OnTextKey(func(k ui.TextKey) bool {
						if k.Key == ui.KeyEnter {
							startGitHubClone(s, cs)
							return true
						}
						return false
					}).
					AutoFocus()
				in.Key("github-clone-search").
					Style(style.Dynamic(func() style.Attr {
						return style.Of(
							style.FontSize(uiFont(TypeBody)), style.TextColor(ThemePrimaryText()),
							style.Background(ThemeHover().Alpha(0.25)), style.BorderColor(ThemeBorder()),
							style.BorderWidth(Hairline), style.Radius(RadiusMD),
							style.Padding(Space3, Space3), style.Width(style.Fill),
						)
					}))

				// 仓库候选列表（gh 可用时），高度固定，避免面板跳动
				ui.Column().Key("github-clone-repos").
					Style(style.Dynamic(func() style.Attr {
						return style.Of(
							style.Width(style.Fill), style.Grow(1), style.MinHeight(0),
							style.BorderWidth(Hairline), style.BorderColor(ThemeBorder()),
							style.Radius(RadiusMD), style.Overflow(style.Clip),
						)
					})).
					Children(func() {
						ui.ScrollView().Key("github-clone-repos-scroll").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
							ui.Column().Key("github-clone-repos-col").Style(style.Width(style.Fill), style.Padding(Space1), style.Gap(Space0)).Children(func() {
								type githubCloneRowItem struct {
									fullName string
									title    string
									pasted   bool
								}
								reposLoadedMemo := ui.NewMemo(func() bool {
									gitHubCloneTrack(s)
									return cs.reposLoaded
								})
								repoRowsMemo := ui.NewMemoFunc(func() []githubCloneRowItem {
									gitHubCloneTrack(s)
									query := strings.TrimSpace(searchSig.Get())
									hasPasted, _ := parseGitHubRepo(query)
									var out []githubCloneRowItem
									if hasPasted != "" {
										out = append(out, githubCloneRowItem{
											fullName: hasPasted,
											title:    locale.T("miscCloneRepoPrefix", "repo", hasPasted),
											pasted:   true,
										})
									}
									if !cs.reposLoaded {
										return out
									}
									for _, repo := range cs.repos {
										if query != "" && !strings.Contains(strings.ToLower(repo), strings.ToLower(query)) {
											continue
										}
										if repo == hasPasted {
											continue
										}
										out = append(out, githubCloneRowItem{fullName: repo, title: repo})
									}
									return out
								}, slices.Equal)
								ui.For(repoRowsMemo, func(it githubCloneRowItem) string {
									if it.pasted {
										return "pasted:" + it.fullName
									}
									return it.fullName
								}, func(it githubCloneRowItem) {
									renderGitHubRepoRow(s, cs, searchSig, it.fullName, it.title)
								})
								ui.Show(func() bool { return !reposLoadedMemo.Get() }, func() {
									LoadingIndicator("github-clone-repos-loading", "", IconSM)
								})
								ui.Show(func() bool { return reposLoadedMemo.Get() && len(repoRowsMemo.Get()) == 0 }, func() {
									ui.Text(func() string {
										gitHubCloneTrack(s)
										if cs.reposErr != "" {
											return locale.T("miscCloneListErrPasteURL", "err", cs.reposErr)
										}
										return locale.T("miscCloneEmptyHint")
									}).
										Style(style.Dynamic(func() style.Attr {
											return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.Padding(Space3))
										}))
								})
							})
						})
					})

				// 克隆目标目录 + 底部操作
				ui.Row().Key("github-clone-footer").
					Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space3)).
					Children(func() {
						ui.Column().Key("github-clone-dir-col").
							Style(style.Grow(1), style.Gap(Space0)).
							Children(func() {
								ui.Text(locale.T("miscCloneTo")).
									Style(style.Dynamic(func() style.Attr {
										return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemePrimaryText()))
									}))
								ui.Text(func() string {
									gitHubCloneTrack(s)
									if cs.parentDir == "" {
										return locale.T("miscCloneNoDir")
									}
									return cs.parentDir
								}).
									Style(style.Dynamic(func() style.Attr {
										return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
									}))
							})
						Button(ButtonOpts{
							Text: locale.T("miscChangeEllipsis"),
							OnClick: func() {
								pickGitHubCloneDir(s, cs)
							},
							Variant: ButtonSecondary,
						})
					})

				ui.Row().Key("github-clone-actions").
					Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space3)).
					Children(func() {
						errMsgMemo := ui.NewMemo(func() string {
							gitHubCloneTrack(s)
							return cs.errMsg
						})
						showInstallMemo := ui.NewMemo(func() bool {
							gitHubCloneTrack(s)
							return cs.errMsg != "" && showGitInstallButton(cs.gitMissing, providerTerminalGOOS)
						})
						ui.Show(func() bool { return errMsgMemo.Get() != "" }, func() {
							ui.Text(errMsgMemo).
								Style(style.Dynamic(func() style.Attr {
									return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()), style.Grow(1), style.SingleLine(true))
								}))
						}, func() {
							ui.Spacer()
						})
						ui.Show(showInstallMemo, func() {
							Button(ButtonOpts{
								Text:    locale.T("miscInstallGit"),
								Variant: ButtonSecondary,
								OnClick: func() {
									go func() {
										if err := openTerminalScript("install-git", "winget install -e --id Git.Git --accept-source-agreements --accept-package-agreements"); err != nil {
											cs.results <- githubCloneResult{kind: "install-error", err: err}
											invalidateGitPaneArea(s, "clone")
										}
									}()
								},
							})
						})

						canClone := func() bool {
							gitHubCloneTrack(s)
							return !cs.cloning && strings.TrimSpace(searchSig.Get()) != "" && strings.TrimSpace(cs.parentDir) != ""
						}
						isCloning := func() bool {
							gitHubCloneTrack(s)
							return cs.cloning
						}
						ui.Show(isCloning, func() {
							Button(ButtonOpts{
								Text:     locale.T("miscCloning"),
								Disabled: func() bool { return true },
								Loading:  func() bool { return true },
								Variant:  ButtonPrimary,
							})
						}, func() {
							Button(ButtonOpts{
								Text:     locale.T("miscClone"),
								Disabled: func() bool { return !canClone() },
								OnClick: func() {
									startGitHubClone(s, cs)
								},
								Variant: ButtonPrimary,
							})
						})
					})
				modalResizeGrips(modalDragGitHubClone, githubCloneCardWidth, 500)
			})
	})
}

// renderGitHubRepoRow 渲染仓库列表中的一行：单击选中（写入输入框），双击直接克隆。
func renderGitHubRepoRow(s *chatState, cs *githubCloneState, searchSig *ui.Signal[string], fullName, title string) {
	row := ui.ButtonBase().Key("github-clone-repo-" + fullName).
		Label(title).
		Style(style.Dynamic(func() style.Attr {
			gitHubCloneTrack(s)
			selected := cloneNameFromInput(searchSig.Get()) == fullName
			st := style.Of(style.Padding(Space2, Space3), style.Radius(RadiusSM), style.Width(style.Fill))
			if selected {
				st = style.Of(st, style.Background(ThemeSelected().Alpha(0.4)))
			} else {
				st = style.Of(st, style.Hover(style.Background(ThemeHover())))
			}
			if !reduceMotion() {
				st = style.Of(st, motionStyle(buttonMotionStyle))
				st = style.Of(st, style.Pose(style.Transform{Scale: 1}))
				if !cs.cloning {
					st = style.Of(st, style.Pressed(style.Scale(buttonPressScale)))
				}
			}
			return st
		})).
		Disabled(func() bool {
			gitHubCloneTrack(s)
			return cs.cloning
		})
	row.OnClick(func() {
		searchSig.Set(fullName)
		cs.search = fullName
		cs.errMsg = ""
		cs.gitMissing = false
		invalidateGitPaneArea(s, "clone")
	})
	row.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 && ev.Clicks == 2 && !cs.cloning {
			searchSig.Set(fullName)
			cs.search = fullName
			startGitHubClone(s, cs)
		}
	})
	row.Children(func() {
		ui.Text(title).
			Style(style.Dynamic(func() style.Attr {
				return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemePrimaryText()), style.SingleLine(true))
			}))
	})
}
