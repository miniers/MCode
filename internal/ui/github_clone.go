package mcodeui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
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
	s.invalidate()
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
	s.invalidate()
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
	results := cs.results
	go func() {
		repos, err := listGitHubRepos(context.Background())
		results <- githubCloneResult{kind: "repos", repos: repos, err: err}
		s.invalidate()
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
		s.invalidate()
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
		s.invalidate()
		return
	}
	parentDir := strings.TrimSpace(cs.parentDir)
	if parentDir == "" {
		cs.errMsg = locale.T("miscCloneSelectDir")
		s.invalidate()
		return
	}
	dir := cloneTargetDir(parentDir, fullName)
	if dir == "" {
		cs.errMsg = locale.T("miscCloneParseFailed")
		s.invalidate()
		return
	}
	if _, err := os.Stat(dir); err == nil {
		cs.errMsg = locale.T("miscCloneDirExists", "dir", dir)
		s.invalidate()
		return
	}

	cs.cloning = true
	cs.cloningName = fullName
	cs.errMsg = ""
	results := cs.results
	s.invalidate()

	go func() {
		ctx := context.Background()
		if err := runGitClone(ctx, githubCloneURL(fullName), dir); err != nil {
			results <- githubCloneResult{kind: "error", err: err, fullName: fullName}
			s.invalidate()
			return
		}
		proj, err := s.client.AddProject(ctx, dir)
		if err != nil {
			results <- githubCloneResult{kind: "error", err: err, fullName: fullName, dir: dir}
			s.invalidate()
			return
		}
		results <- githubCloneResult{kind: "cloned", dir: dir, fullName: fullName, project: proj}
		s.invalidate()
	}()
}

// drainGitHubCloneResults 在渲染时消费后台结果，保证界面状态只在 UI 线程更新。
func drainGitHubCloneResults(s *chatState, cs *githubCloneState) {
	if cs == nil {
		return
	}
	// 克隆完成后需要按项目名切换，这里缓存 AddProject 的返回值。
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
			return
		}
	}
}

// renderGitHubClonePanel 渲染 GitHub 克隆面板：
// 居中不透明浮动卡片（宽 460），支持粘贴 Git URL 或从 gh 仓库列表选择，选择目录后克隆。
func renderGitHubClonePanel(s *chatState) {
	c := ui.Current()
	if s == nil {
		return
	}
	cs := getGitHubCloneState(s)
	if cs == nil {
		return
	}
	drainGitHubCloneResults(s, cs)
	if !cs.open {
		modalDragReset(modalDragGitHubClone)
		return
	}

	winW, winH := c.Size()
	width, height := modalResizeSize(modalDragGitHubClone, githubCloneCardWidth, 500, 360, 240, winW, winH)
	modalDragModal(modalDragGitHubClone, &cs.open, func() {
		ui.Column().Key("github-clone-card").
			Style(ui.Style{Width: style.Px(width), Height: style.Px(
				height), Background: ThemeSurface(), BorderWidth: Hairline, BorderColor: ThemeBorder(), Radius: RadiusXL, Padding: style.Pad(

				Space5), Gap: Space4}).
			Children(func() {
				// 标题行：GitHub 图标 + 标题说明 + 关闭按钮，整行兼作弹窗的拖拽把手
				modalDragHandle(modalDragGitHubClone, ui.Row().Key("github-clone-header").
					Style(ui.Style{Width: style.Fill, Gap: Space3, Align: style.Center}).
					Children(func() {
						ui.Icon(IconGitFork()).Style(ui.Style{Width: style.Px(IconMD), Height: style.Px(IconMD), TextColor: ThemePrimaryText()})
						ui.Text(locale.T("miscCloneTitle")).
							Style(ui.Style{Grow: 1, FontSize: uiFont(TypeProse), FontWeight: 600, TextColor: ThemePrimaryText(), MaxLines: 1})
						// TODO(mygo 1.0): IconButton no longer takes a context: give the key to the element it makes with .Key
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

				// 输入框：粘贴 Git URL 或输入 owner/repo，也可用于过滤 gh 仓库列表
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep cs.search in a *ui.Signal and pass it
				in := ui.TextInput(&cs.search).Key("github-clone-search").
					Placeholder(locale.T("miscCloneSearchPlaceholder")).
					Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText(), Background: ThemeHover().Alpha(0.25), BorderColor: ThemeBorder(), BorderWidth: Hairline, Radius: RadiusMD, Padding: style.Pad(

						Space3, Space3), Width: style.Fill}).
					AutoFocus()
				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter {
						startGitHubClone(s, cs)
						return true
					}
					return false
				})

				// 仓库候选列表（gh 可用时），高度固定，避免面板跳动
				ui.Column().Key("github-clone-repos").
					Style(ui.Style{Width: style.Fill, Grow: 1, MinHeight: style.Px(

						0), BorderWidth: Hairline, BorderColor: ThemeBorder(), Radius: RadiusMD, Overflow: style.Clip}).
					Children(func() {
						ui.ScrollView().Key("github-clone-repos-scroll").Style(ui.Style{Width: style.Fill, Height: style.Fill}).Children(func() {
							ui.Column().Key("github-clone-repos-col").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space1), Gap: Space0}).Children(func() {
								query := strings.TrimSpace(cs.search)
								hasPasted, _ := parseGitHubRepo(query)
								matches := 0
								if hasPasted != "" {
									renderGitHubRepoRow(s, cs, hasPasted, locale.T("miscCloneRepoPrefix", "repo", hasPasted))
									matches++
								}
								if !cs.reposLoaded {
									LoadingIndicator("github-clone-repos-loading", "", IconSM)
									return
								}
								for _, repo := range cs.repos {
									if query != "" && !strings.Contains(strings.ToLower(repo), strings.ToLower(query)) {
										continue
									}
									if repo == hasPasted {
										continue
									}
									renderGitHubRepoRow(s, cs, repo, repo)
									matches++
								}
								// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
								if matches == 0 {
									hint := locale.T("miscCloneEmptyHint")
									if cs.reposErr != "" {
										hint = locale.T("miscCloneListErrPasteURL", "err", cs.reposErr)
									}
									ui.Text(hint).
										Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), Padding: style.Pad(

											Space3)})
								}
							})
						})
					})

				// 克隆目标目录 + 底部操作
				ui.Row().Key("github-clone-footer").
					Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space3}).
					Children(func() {
						ui.Column().Key("github-clone-dir-col").
							Style(ui.Style{Grow: 1, Gap: Space0}).
							Children(func() {
								ui.Text(locale.T("miscCloneTo")).
									Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText()})
								dirText := cs.parentDir
								if dirText == "" {
									dirText = locale.T("miscCloneNoDir")
								}
								ui.Text(dirText).
									Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxLines: 1})
							})
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						Button(ButtonOpts{
							Text: locale.T("miscChangeEllipsis"),
							OnClick: func() {
								pickGitHubCloneDir(s, cs)
							},
							Variant: ButtonSecondary,
						})
					})

				ui.Row().Key("github-clone-actions").
					Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space3}).
					Children(func() {
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if cs.errMsg != "" {
							ui.Text(cs.errMsg).
								Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), Grow: 1, MaxLines: 1})
						} else {
							ui.Spacer()
						}
						if cs.errMsg != "" && showGitInstallButton(cs.gitMissing, providerTerminalGOOS) {
							// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
							Button(ButtonOpts{
								Text:    locale.T("miscInstallGit"),
								Variant: ButtonSecondary,
								OnClick: func() {
									go func() {
										if err := openTerminalScript("install-git", "winget install -e --id Git.Git --accept-source-agreements --accept-package-agreements"); err != nil {
											cs.results <- githubCloneResult{kind: "install-error", err: err}
											s.invalidate()
										}
									}()
								},
							})
						}

						cloneLabel := locale.T("miscClone")
						if cs.cloning {
							cloneLabel = locale.T("miscCloning")
						}
						canClone := !cs.cloning && strings.TrimSpace(cs.search) != "" && strings.TrimSpace(cs.parentDir) != ""
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						Button(ButtonOpts{
							Text:     cloneLabel,
							Disabled: !canClone,
							Loading:  cs.cloning,
							OnClick: func() {
								startGitHubClone(s, cs)
							},
							Variant: ButtonPrimary,
						})
					})
				modalResizeGrips(modalDragGitHubClone, width, height)
			})
	})
	// DialogBase 已经把遮罩点击与 Esc 写回 cs.open，这里同步清理面板状态。
	if !cs.open {
		modalDragReset(modalDragGitHubClone)
		closeGitHubClonePanel(s)
	}
}

// renderGitHubRepoRow 渲染仓库列表中的一行：单击选中（写入输入框），双击直接克隆。
func renderGitHubRepoRow(s *chatState, cs *githubCloneState, fullName, title string) {
	selected := cloneNameFromInput(cs.search) == fullName
	row := ui.ButtonBase().Key("github-clone-repo-" + fullName).
		Label(title).
		Style(ui.Style{Padding: style.Pad(Space2, Space3), Radius: RadiusSM, Width: style.Fill}).
		Disabled(cs.cloning)
	// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
	scale := motionPressScale(row, "button-press-scale", !cs.cloning && row.Pressed())
	// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
	row.Scale(scale, scale)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if selected {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		row.Background(ThemeSelected().Alpha(0.4))
	} else if row.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		row.Background(ThemeHover())
	}
	// TODO(mygo 1.0): this handler changes cs.search, cs.errMsg, cs.gitMissing, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	row.OnClick(func() {
		cs.search = fullName
		cs.errMsg = ""
		cs.gitMissing = false
		s.invalidate()
	})
	// TODO(mygo 1.0): DoubleClicked() is gone: use .OnPointer and the event's click count
	if row.DoubleClicked() {
		cs.search = fullName
		startGitHubClone(s, cs)
	}
	row.Children(func() {
		ui.Text(title).
			Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText(), MaxLines: 1})
	})
}
