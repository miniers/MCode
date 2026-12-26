# mygo 1.0 迁移踩坑记录

基线范围：`b9016eaef`（迁移起点）至 `mygo-1.0` 当前提交（已同步上游 `egoist/mygo` `main` 提交 `8a76aa61df14`，对应 `v1.0.0-beta.5`+），分支 `mygo-1.0`。

---

## 1. `SingleLine` 被批量替换为 `MaxLines(1)` 导致长标题撑破容器

- **现象**：`b9016eaef` 将约 521 处 `SingleLine(` 替换为 `MaxLines(1)` 后，无空格长标题（如中文会话标题、看板卡片标题）不再截断并撑破父容器，导致相邻按钮或角标重叠。
- **根因**：上游 `#2919` 恢复 `SingleLine`，并规定 `MaxLines(1)` 保留最宽单词不截断；连续中文无空格时整段被视作单个单词。
- **正确写法**：需要省略号截断的单行文本必须使用 `SingleLine(true)` + `MinWidth(0)` + `Ellipsis("…")`（如 `internal/ui/steward_board.go:364`）；`bc25a1672` 已恢复 513 处 `SingleLine(true)`（如 `internal/ui/swarm_bee_window.go:238`、`internal/ui/swarm_bee_window.go:367`、`internal/ui/kanban_cards.go:231`）。`MaxLines(1)` 仅在确实需要保留完整单词时不启用截断的场景使用。
- **怎么验证/防回归**：运行 `internal/ui/ui_review27_swarm_narrow_test.go:23` 中的 `assertNoHorizOverlap` 检查窄窗横排元素不重叠；在沙箱实测窄窗长中文标题截断。

## 2. 静态主题色与零重建主题/字号切换

- **现象**：从固定浅色切到「跟随系统」且系统切为深色时，窗口背景、侧栏与设置导航背景停留在浅色；早期依靠 `themedRoot` 触发整窗重建会在切换主题时丢失滚动位置等瞬时状态。
- **根因**：
  1. 构建期静态调用 `ThemeXxx()` 或 `uiFont()` 会把当前帧值写死到静态样式中，调色板或系统明暗变化后不会自动刷新。
  2. `c.SetTheme` 与 `c.SetThemes` 只改变绘制主题，NSApp 原生外观由 `mygo.Theme.SetSource` 控制（`internal/ui/settings.go`）。
- **正确写法**：
  1. 彻底移除 `themedRoot` 与生产代码中的 `style.Dynamic`，改用零重建单属性绑定：语义色优先使用 `style.Palette.*`（含 `.Alpha(...)`），自定义主题色传递函数值（如 `style.Background(ThemeSurfaceMain)`、`func() style.Color`），字号与尺寸使用 `uiFontBind` / `sidebarFontBind` / `scaledFontBind` / `uiSizeBind` / `uiSizeLen`。
  2. 跟随系统自动翻转时通过 `c.SetThemes(lightTheme, darkTheme)` 保持 `themeSet=false`，不在跟随系统分支调用 `c.SetTheme`。
- **怎么验证/防回归**：`internal/ui/theme_test.go` 中的 `TestThemeAndFontSwitchZeroRebuildPreservesScroll`、`TestSystemDarkFlipZeroRebuild`、`TestSystemThemeDarkFlipUpdatesSidebarBg`，以及 `internal/ui/render_guard_test.go` 中的 `TestNoStyleDynamicGuard` 和 `TestNoStaticThemeReadInStyleGuard`。

## 3. 容器默认对齐变化导致分段控件拉伸后文字贴左

- **现象**：`SegmentedFill` 拉满整行后，分段标签文字贴在分段左侧而非水平垂直居中。
- **根因**：mygo 1.0 不再保证容器默认子项居中，元素拉宽后未声明对齐即靠左对齐。
- **正确写法**：不依赖容器默认对齐，显式声明 `s.Justify(s.Center), s.Align(s.Center)`（`internal/ui/controls_toggle.go:68`，提交 `452131448`）。
- **怎么验证/防回归**：`internal/ui/controls_segmented_style_test.go:52` `TestSegmentedFillCentersLabel`。

## 4. `ReduceMotion` 状态来源与测试预设被覆盖

- **现象**：测试传入 `ui.TesterOptions{ReduceMotion: true}` 或构建时未订阅应用内 `reduceMotion` 开关，导致组件在切换减少动效时仍播放动画或无视应用配置。
- **根因**：
  1. 启动配置同步会写入 `appReduceMotionNow` 与 `appReduceMotion`（提交 `947105908`、`255749de4`），且 `internal/ui/motion.go:53` 的 `reduceMotion()` 有意只看应用内开关不读系统偏好，直接改系统偏好测试会失败。
  2. 组件仅在构建时读一次状态而不订阅信号时，开关切换后不会更新样式。
  3. 1.0 中 `ui.Animation.Duration` 为 `0` 表示弹簧动画，而非跳过动画（`internal/ui/motion.go:63`）。
- **正确写法**：
  1. 样式按 `reduceMotion()` 开关切换时用 `style.When(func() bool { return !reduceMotion() }, motionCollapseStyle)`（`internal/ui/sidebar_bees.go:905`）；视图体和 `Draw` 中改用 `reduceMotionPeek()`（`internal/ui/motion.go:60`）。
  2. 需要随减少动效跳过过渡的动画使用 `motionAnimateTo` 或 `motion_presets.go` 封装，禁止把 `animateDuration` 的 0 值直接填进 `ui.Animation.Duration`。
  3. 测试里使用 `setAppReduceMotion(t, ...)` 与 `storeReduceMotion(...)`（`internal/ui/motion_test.go:11`）。
- **怎么验证/防回归**：`internal/ui/motion_test.go:24` `TestReduceMotionUsesAppPreference`。

## 5. `Tester.FrameRequested()` 把异步刷新误判为未收敛动效帧

- **现象**：断言 `tt.FrameRequested()` 为 `false` 的测试在切换标签页后间歇失败。
- **根因**：mygo 1.0 中 `Tester.FrameRequested()` 等于 `asked || pending()`，后台 goroutine 经 `ctx.Post` 投递的异步数据刷新同样会置位 `pending()`，被误判为动效仍在请求下一帧。
- **正确写法**：在测量动效收敛或切页 `FrameRequested()` 前，先隔离或预置异步加载状态（如 `internal/ui/settings_page_extensions_test.go:201` 预置 `spacePage.loaded = true` 与 `spacePage.load = nil`，提交 `452131448`）。
- **怎么验证/防回归**：`internal/ui/settings_page_extensions_test.go:180` 对 `MCP 服务` 与 `记忆` 切换后的 `FrameRequested()` 断言。

## 6. 全局信号残留订阅引发旧 `Tester` 串扰

- **现象**：前序测试销毁窗口不彻底时，其留在包级信号 `activeThemeSig`、`appReduceMotion` 上的订阅会被后续用例的 `setActiveTheme` 触发，用旧窗口的 `Dark` 值回写 `themeDark` 与 `openArtifactThemeSync`。
- **根因**：全局信号跨测试共享；旧 `Tester` 仅取消局部树或未卸载根 `ui.Show` 时，其 `Watch`/`Effect` 仍在信号监听列表内。
- **正确写法**：
  1. 涉及主题的测试开始前调用 `resetRuntimeTheme(t)`（`internal/ui/theme_test.go:162`，提交 `48c1780c1`），并用 `ui.Show(mounted, ...)` 在 `t.Cleanup` 中置 `false` 再跑一帧以卸载旧订阅；上游 `#2993`（`9cbeb086`）还新增了 `tt.Close()`，可在 `t.Cleanup(tt.Close)` 中立即关闭测试窗口并释放语言与全局信号订阅。
  2. 测试专测外观信号同步时显式隔离并恢复 `activeThemeSig` 与 `appReduceMotion`（`internal/ui/composer_open_artifact_test.go:491`，提交 `bc25a1672`）。
- **怎么验证/防回归**：`internal/ui/composer_open_artifact_test.go:486` `TestOpenArtifactThemeSyncDeduplicatesAndUpdates`、`internal/ui/theme_test.go:975`。

## 7. 经 UI 队列的异步刷新未就绪即触发点击

- **现象**：选中列表项或触发弹窗后立即点击详情或确认按钮，测试间歇找不到目标或状态未切换。
- **根因**：选中或数据拉取后的界面更新经 `postFileManagerUI`（`internal/ui/file_manager.go:262`）等队列投递到下一帧异步刷新；若点击时只等列表行而未等目标面板或按钮渲染出来，事件会落空。
- **正确写法**：每次点击前对目标控件或目标面板标志文案单独调用 `waitFor`（如 `internal/ui/automation_runnow_test.go:158` 等列表项，再在 `internal/ui/automation_runnow_test.go:162` 等待「配置」就绪后再打开编辑器；取消弹窗后同样 `waitFor` 弹窗消失，见 `internal/ui/automation_runnow_test.go:172`，提交 `bc25a1672`）。
- **怎么验证/防回归**：`internal/ui/automation_runnow_test.go:151` `TestAutomationRunNowDirtyChoices`。

## 8. `Tester.Texts()` 语义变化与反射辅助 `visibleTexts`

- **现象**：升级 `e4348f44b0` 后，`Tester.Texts()` 开始包含无障碍 `Label`，导致「不应出现可见文字」类断言把无障碍标签误报为可见文字，或计数偏多。
- **根因**：mygo 1.0 调整了 `Tester.Texts()` 与 `HasText` 语义：`Texts()` 包含 `Label`，而 `AccessAll` 不含按钮内部文本节点。
- **正确写法**：
  1. 仅断言可见文本节点时使用 `visibleTexts(tt)`（`internal/ui/tester_text_test.go:13`，提交 `255749de4`），并在 `internal/ui/controls_toggle_test.go:45`、`internal/ui/composer_usage_panel_test.go:816` 等处替换 `tt.Texts()`。
  2. 需要同时匹配文本与无障碍标签时使用 `hasText(tt, s)`（`internal/ui/tester_text_test.go:66`，提交 `bb0c2007f`）。
  3. 仅查按钮或控件存在时优先用 `tt.AccessByRole(...)`。
- **怎么验证/防回归**：`internal/ui/tester_text_test.go:53` `TestVisibleTextsKeepsButtonTextAndDuplicates`、`internal/ui/controls_toggle_test.go:37` `TestSwitchNoVisibleLabelText`。注意 `visibleTexts` 依赖 mygo 内部字段 `e.nodes`/`e.texts`/`e.root`/`e.layers`，每次升级 mygo 必须复查。

## 9. 为上游回归写的临时绕法必须标记 `shortcut:` 并定期清理

- **现象**：托盘刷新按钮曾因禁用态淡化在上游丢失而使用 `DimDisabled(false)` 绕过，上游 `#2920` 修复后该绕法成为冗余代码。
- **根因**：针对上游回归的临时绕法若无统一标记，上游修复合入后会长期残留并与新行为冲突。
- **正确写法**：临时绕法必须附带 `// shortcut: <限制>, <何时清理或对应的上游 issue>` 注释（如 `internal/ui/tray_quota_panel.go:147`、`internal/ui/sidebar_hover_card.go:171`）。`#2920` 修复后 `bc25a1672` 已将托盘刷新按钮改回 `Disabled(true)`（`internal/ui/tray_quota_panel.go:934`）。
- **怎么验证/防回归**：每次升级 mygo 时全局 `rg -n 'shortcut:' internal/ui` 逐条复查，已修复的立即删掉绕法。

## 10. 语言切换原地刷新覆盖范围与测试语言全局状态泄漏

- **现象**：
  1. 运行期切换语言时，mygo 内置文案会原地刷新，但 `mcode` 业务文案不会自动刷新。
  2. `-shuffle=on` 打乱顺序跑测试时，英文界面测试间歇读到中文文案。
- **根因**：
  1. 上游 `#2921` 的原地刷新只覆盖 `i18n.Say` 输出；`mcode` 自身的 `locale.T`（`internal/locale/locale.go:111`）返回纯 `string`，仍依赖视图重建或读取响应式语言状态。
  2. mygo 首次解析后会缓存语言，中途改 `MYGO_LOCALE` 不生效；若测试改写全局语言设置而未在 `t.Cleanup` 复位，会污染后续测试用例（提交 `255749de4`）。
- **正确写法**：
  1. 业务视图中的 `locale.T(...)` 需置于重建区域（`ui.Dynamic`）或绑定语言切换重建触发（`internal/ui/app_language.go:39` `WatchAppLocale`）。
  2. 测试切换语言统一使用 `useTestLocale(t, tag)`（`internal/ui/main_test.go:57`），通过 `TestMain` 注入的 `i18n.SetLocaleFunc`（`internal/ui/main_test.go:64`）在 `t.Cleanup` 自动恢复为 `"zh-Hans"`。
- **怎么验证/防回归**：`internal/ui/swarm_english_test.go:21` 等英文测试在 `go test ./internal/ui -shuffle=on -count=1` 下通过，并在沙箱实测设置页动态切换语言。

## 11. 只读输入聚焦不再报告文本输入会话

- **现象**：设置 `ReadOnly(true)` 的单行或多行输入框获得焦点时，不再像可编辑输入那样上报激活的文本输入会话（IME/文本输入会话）。
- **根因**：上游 `#2920` 修正了只读输入聚焦的语义，聚焦只读字段不再开启文本输入会话。
- **正确写法**：只读字段继续通过 `in.ReadOnly(p.ReadOnly)` 与 `area.ReadOnly(true)` 声明（`internal/ui/controls_input.go:177`、`internal/ui/controls_input.go:237`），测试中不得依赖只读输入框聚焦后存在激活文本输入会话，而应断言 `ReadOnly` 属性（如 `internal/ui/review_cards_test.go:107`）或焦点状态。
- **怎么验证/防回归**：`internal/ui/controls_input.go:177`、`internal/ui/file_manager_find_test.go:14` `TestFileManagerFind_ReadOnlyCmdFOpensAndMatches`。

---

## 12. 视图只在挂载时构建一次，点击态与筛选依赖非信号字段时不刷新（补充：`756f7d28e`、`2272439d8`）

- **现象**：
  1. 工具间思考块点击「展开/收起」按钮后界面不重绘，按钮仍停留在原状态（提交 `756f7d28e`）。
  2. 技能页第二次在搜索框输入关键词后，列表不再跟随过滤结果刷新（提交 `2272439d8`）。
- **根因**：mygo 1.0 中普通视图函数只在挂载时构建一次；若仅在函数顶部加锁读取普通 Go 字段（如 `s.expandedReasoning`、`*string`），不经 `Signal` / `Memo` + `ui.Dynamic` 订阅，后续变更不会重建该子树。
- **正确写法**：用 `ui.NewSignal` 或 `ui.NewMemo` 暴露变化键，再用 `ui.Dynamic` 包裹随状态切换的局部分支，如 `internal/ui/timeline_rows_turn_work.go:602` 与 `internal/ui/timeline_rows_turn_work.go:627`；技能页搜索词改为 `*ui.Signal[string]`（`internal/ui/settings_page_skills.go:354`）。
- **怎么验证/防回归**：`internal/ui/tool_beat_reasoning_toggle_test.go:12` `TestToolBeatReasoningToggle`。

## 13. `ui.Dynamic` 先建新树再清理旧树，复用同一 `editor.State` 会被旧树 `OnCleanup` 清空（补充：`2272439d8`）

- **现象**：主题切换或状态刷新触发重建时，代码预览或全局指令编辑器丢失光标/滚动位置，甚至内部上下文 `ed.c` 被置 `nil` 导致不可输入。
- **根因**：`ui.Dynamic` 切换时先挂载新视图再执行旧视图的 `OnCleanup`；若新旧视图复用同一个 `*editor.State` 实例，旧树清理回调会把刚挂载的新视图状态清空。
- **正确写法**：若检测到 `State` 仍处于 `mounted` 状态，先克隆一个新的 `&editor.State{...}` 保留 `Buffer` 与配置，在 `ui.Untrack` 内迁移 `Selections()`、`ScrollX()`、`ScrollY()`，再在 `ui.OnCleanup` 中比对指针确认仍为当前实例后才重置 `mounted`（`internal/ui/file_manager_code_view.go:218`、`internal/ui/settings_global_instructions_editor.go:188`）。
- **怎么验证/防回归**：`internal/ui/settings_global_instructions_editor.go:203` 与 `internal/ui/file_manager_code_view.go:231` 周围主题重建及编辑保留测试。

## 14. `ui.Dynamic` 范围过宽或隐式追踪无关全局信号导致关闭后重建 panic（补充：`c47a3cc24`、`c81ee5f5b`）

- **现象**：
  1. 会话关闭后切换 `ReduceMotion`，仍触发 Git 面板内容区重建并因已清理的会话状态空指针 panic（提交 `c47a3cc24`）。
  2. 将 `TextInput`、`ScrollView`、`List`、`WebView` 等放进 `ui.Dynamic` 内，每次重建会丢失焦点、滚动位置和原生视图状态（提交 `c81ee5f5b`）。
- **根因**：`ui.Dynamic` 会追踪其闭包执行期间读取的一切响应式信号（包括深层子组件读到的 `appReduceMotion` 等全局信号），不仅导致无关刷新整块重建，还会在宿主状态已关闭时触发重建。
- **正确写法**：
  1. 在 `ui.Dynamic` 顶部读取明确依赖的信号（如 `scopeSig.Get()`、`workDirSig.Get()`、`loadingSig.Get()`），其余子树的构建放进 `ui.Untrack(func() struct{} { ... })` 中，避免意外订阅无关信号（`internal/ui/git_pane.go:1015`）。
  2. 把输入框、列表、滚动容器和 `WebView` 移出 `ui.Dynamic`，只在 `ui.Dynamic` 内部放需要随状态变化的小区域。
- **怎么验证/防回归**：`internal/ui/git_pane_test.go:1735` `TestGitPaneContentNotRebuiltByReduceMotionAfterClose`，以及守卫测试 `internal/ui/render_guard_test.go:242` `TestDynamicRegionGuard`。

## 15. 窗口外或 `Memo` 内调用 `ui.Current()`，及后台 goroutine 直接 `Signal.Set` 引发 panic（补充：`2aabae240`、`574824224`、`2272439d8`、`255749de4`、`48c1780c1`）

- **现象**：
  1. 在窗口外、测试工具函数、或 `ui.NewMemo` 求值函数内部调用 `ui.Current()` 直接 panic（如主题页、标题栏、Git/评审视图）。
  2. 后台 goroutine 直接调用 `Signal.Set`，或前一个窗口的异步回调覆盖新窗口的 `uiContext`，引发 panic 或跨窗口错乱。
- **根因**：mygo 1.0 严格校验响应式上下文与线程归属：窗口外或纯派生 `Memo` 执行期没有当前窗口上下文；跨线程或无上下文直接写信号触发 panic。
- **正确写法**：
  1. 窗口挂载时通过 `bindUIContext(c)`（`internal/ui/root.go:81`）或 `st.bindUI(c)` 记录上下文；跨组件或兜底读取通过 `currentUIContext()` 保护（`internal/ui/theme.go:732`）。
  2. 禁止在 `ui.NewMemo` 内调用 `ui.Current()`、`ui.NewAnimated` 或 `motionKeyframes`，应在构建阶段创建动画并用 `ui.Watch` + `anim.Play`/`Jump` 驱动（`internal/ui/timeline_rows_context.go`），或取出 `c := ui.Current()` 后通过参数传入（`internal/ui/settings_sheet_themes.go:185`）。
  3. 后台回调统一通过 `postFileManagerUI(s, c, fn)`（`internal/ui/file_manager.go:262`）或 `c.Post(...)` 回到对应窗口上下文再写 `Signal.Set`。
- **怎么验证/防回归**：`internal/ui/settings_test.go:822` 验证 `bindUIContext` 的上下文绑定行为。

## 16. 持业务互斥锁期间同步修改或求值 `Signal`/`Set`/`Memo` 引发死锁（补充：`bb0c2007f`、`ee7c64f9a`、`2aabae240`）

- **现象**：在持有 `fileManagerMu` 或 `s.mu` 时修改 `*ui.Set[string]`（`tree.open`、`activeSelSet`）或读取 `Memo` 触发同步 flush，与响应回调里再次尝试获取同一把锁发生自锁/死锁。
- **根因**：mygo 1.0 写信号或修改响应式 `Set` 会同步触发订阅的 `Effect`/`Memo` 求值，若下游回调也去拿业务锁即形成重入死锁。
- **正确写法**：在锁内仅收集需要增删的计划（如 `fileTreeApplyListingPlanLocked`，`internal/ui/file_manager_tree.go:492`），释放业务互斥锁后再调用 `openSet.Add`/`Delete` 和 `notify()`；需要依赖锁统计数据的派生状态通过 `ui.Effect` 触发 `c.Post(recompute)` 异步更新信号（`internal/ui/file_manager_tree.go:1962`）。
- **怎么验证/防回归**：在 `CGO_ENABLED=0` 常规与 `-race` 下运行 `file_manager` 与 `composer` 相关并发测试。

## 17. 渲染纯度、`Effect` 内写信号与直调动效构造禁令（补充：`c81ee5f5b`、`9098b2cf0`、`255749de4`）

- **现象**：
  1. `ui.Effect` 内直接调用 `Signal.Set` 被 `go tool mygo vet` 报错拦截。
  2. 渲染闭包中执行文件/配置 IO 或直接调用 `ui.Transition`/`ui.AnimateTo`/`ui.Loop`/`ui.Keyframes`/`ui.RepeatForever`，导致卡顿或绕过 `reduceMotion`。
  3. 视图体直接读取 `c.Theme()`、`c.Preferences()`、`c.Zoom()`、`c.Modifiers()`、`c.Direction()` 会被上游 `#3005`（`c50af2ca`）纳入 `Tester.Untracked()` 与 `mygo vet` 诊断，并触发 `TestMain` 全局生产响应性门禁失败。
- **根因**：1.0 的静态检查与运行时规范要求渲染函数保持纯度、副作用写入归口到 `ui.Watch`/事件回调，动效统一由应用预设托管；窗口值同样作为响应式值追踪，视图体只运行一次因此不得直接读取。
- **正确写法**：
  1. 帧循环或跨状态同步从 `ui.Effect` 改用 `ui.Watch`（如 `internal/ui/chat.go:1137`）。
  2. 渲染闭包（`ui.Dynamic`/`Draw`/`Style`/`Text`）内不做同步 IO（`os`、`os/exec`、`database/sql`、`config.Load*`），移到后台 goroutine 后用 `c.Post` 回写信号。
  3. 业务代码不直接调用 `ui.Transition`/`AnimateTo`/`Loop`/`Keyframes`/`RepeatForever`，统一使用 `motion_presets.go` 与 `motion.go` 封装。
  4. 视图体内禁止直接读 `c.Theme()`/`c.Preferences()`/`c.Zoom()`/`c.Modifiers()`/`c.Direction()`；随外观变化的属性改用属性绑定函数（如 `style.Width(turnFileStatColumnWidth)`），构建期一次性读取用 `ui.Untrack(...)` 包裹，字号与暗色估算统一走 `*Peek` / `isDarkPeek()`（`internal/ui/theme.go`、`internal/ui/text_scale.go`、`internal/ui/tokens.go`）。
- **怎么验证/防回归**：`internal/ui/render_guard_test.go:216` `TestRenderPurityGuard`、`internal/ui/motion_guard_test.go:20` `TestMotionDirectCallGuard` 与 `go tool mygo vet ./internal/ui`。

## 18. Headless 测试主循环阻塞与浮层主题化断言变更（补充：`2e61d4a25`、`807a34d60`）

- **现象**：
  1. Headless 单测没有原生事件主循环，直接调用 `mygo.RunOnMain` 或 `mygo.Theme.SetSource` 会永久挂起。
  2. 浮层从固定深色面改成跟随主题后，依赖硬编码深色颜色值的旧测试失败。
- **根因**：1.0 原生浮窗与系统主题源 API 会向主循环派发同步调用；此外主题化浮层在浅色默认测试环境下不再返回固定深色 token。
- **正确写法**：
  1. Headless 测试入口 `TestMain` 将 `flyoutRunOnMain` 与 `applyThemeSource` 替换为空操作（`internal/ui/main_test.go:73`、`internal/ui/main_test.go:79`），专门测原生浮窗的用例再按需接管。
  2. 浮层颜色统一走语义主题函数（如 `modelPickerPanelBg()`、`ThemeBorder()`，`internal/ui/model_picker.go:1461`），测试断言同步改为比对主题语义色而非固定深色常量。
- **怎么验证/防回归**：`internal/ui/model_picker_popover_test.go`、`internal/ui/approval_test.go` 与全量 `internal/ui` headless 跑通。

## 19. `style.When` / 状态包装器 `KindPlain` 限制、文本度量常量字号与动态 `style.Pad`

- **现象**：
  1. 将 `ThemeHover`、`ThemeBorder`、`uiFontBind` 等响应式闭包或嵌套 `style.When` 传入 `style.When`、`style.Hover`、`style.GroupHover` 等状态包装器时，运行时直接 panic。
  2. 把 `uiFontBind(...)` 传给 `ui.ShapeText`、`cachedShapeText`、`cachedMeasureText*`、`style.Resolve`、`ui.Span` 时编译或运行时失败。
  3. 动态 `style.Padding(func() style.Edges { return style.Edges{} })` 在全 0 边距时不生效。
- **根因**：mygo 1.0 规定 `style.When` 和状态包装器仅接收 `KindPlain` / `KindState` 属性；文本排版与静态测量 API 需要确定字号；`style.Edges{}` 未设置内部 `set` 标志导致 `IsSet()` 为 false。
- **正确写法**：
  1. 带条件的自定义主题色改放进单属性闭包，如 `style.Background(func() style.Color { ... })`；状态包装器内只放 `style.Palette.*`、`style.Palette.*.Alpha(const)`、`style.Pose` 等 `KindPlain` 属性。
  2. `ui.ShapeText`/`cachedShapeText`/`cachedMeasureText*`/`style.Resolve`/`ui.Span` 保持使用常量字号 `uiFont(...)`/`sidebarFont(...)`。
  3. 动态内边距返回 `style.Pad(...)`（如 `style.Pad(0)`），不要直接构造 `style.Edges{}`。
- **怎么验证/防回归**：运行受影响控件测试及 `CGO_ENABLED=0 go tool mygo vet ./internal/ui`。

## 20. 零值 `style.Color{}` 静默透明与独立 `ui.NewTester` 像素对比基准不一致

- **现象**：部分边框或文本在未赋值分支出现透明失效，或独立 `ui.NewTester` 用例中 `style.Palette.Text` 等颜色像素与 `BuiltinThemeColors` 预期相差几度（例如 mygo 默认 `#18181b` 对比应用浅色 `#171717`）。
- **根因**：`style.Color{}` 在透明与未设置间静默退化，且未挂载 `applyAppTheme()` 的独立 `Tester` 使用 mygo 默认浅色调色板而非应用调色板。
- **正确写法**：明确使用 `style.Transparent` 或有效语义色替代 `style.Color{}`；对比应用调色板像素或字色的独立 `ui.NewTester` 测试在视图根调用 `applyAppTheme()`。
- **怎么验证/防回归**：`internal/ui/shortcut_help_test.go` 与 `go test ./internal/ui -shuffle=on -count=1`。

## 21. `Tester.SetLocale` 污染全局测试语言状态

- **现象**：`-shuffle=on` 下，先运行的语言测试调用 `tt.SetLocale("en")` 后，后续中文界面测试间歇读取到英文内置文案。
- **根因**：`Tester.SetLocale` 会写入全局 `i18nlink.TesterLocale`，测试结束不恢复会影响同进程后续用例。
- **正确写法**：调用 `tt.SetLocale(...)` 的测试必须在 `t.Cleanup` 中复位：`t.Cleanup(func() { tt.SetLocale("") })`。
- **怎么验证/防回归**：`CGO_ENABLED=0 go test ./internal/ui -shuffle=on -count=1`。

## 22. 提示与控件同名时不再写入 `Description`，内置控件名称随界面语言变化

- **现象**：升级到 `8ef5d0eb835d` 后，断言 `node.Description == 按钮名` 的测试拿到空串；按 `"Terminal"` 查找终端视图的测试超时。
- **根因**：上游 `#4434` 规定 `Tooltip` 文字与元素名称相同时不设无障碍描述，避免读屏重复朗读；`#4446` 把终端等内置控件的英文默认名称改为按界面语言翻译，中文下为「终端」，与顶栏按钮同名。
- **正确写法**：核对同名提示用 `hoverTooltip(t, tt, name)`（`internal/ui/tester_text_test.go`）；定位终端视图用 `trackTerminalView(t)`（`internal/ui/ui_review24_terminal_find_test.go`），不按名称查找。
- **怎么验证/防回归**：`TestGitPaneSyncButtonLabels`、`TestUIReview24_CmdFFocusTerminalOpensTerminalSearch`。

## 23. 虚拟列表平滑 `ScrollTo` 的终点依赖已测量的行高

- **现象**：时间线末行垫高后立即 `ScrollTo(row, style.Start, ui.Smooth)`，滑动途中画面变空，或停在半路再跳到位。
- **根因**：未设置 `EstimatedRowHeight` 时，未测量行取已测量行的平均高度，垫高的末行会拉高平均值，滑动坐标随之漂移；末行在视口外时不会被测量，终点按不含垫高的内容高度截断。
- **正确写法**：列表显式设置 `EstimatedRowHeight`，垫高期间用 `Keep` 挂载末行，并等末行量到垫高后再下发滑动（`internal/ui/chat.go` 的 `anchorLoop` 与 `internal/ui/chat_anchor.go` 的 `applyChatAnchor`）。
- **怎么验证/防回归**：`internal/ui/chat_list_move_test.go` 的 `TestChatListAnimatesSentMessageAnchor`、`TestChatAnchorPinsInShortChat`。

---

## 升级与验证流程

升级前只用 `repo_git` 确认目标版本与提交摘要，不在更新 `go.mod` 前逐文件审计上游源码。

每次升级 `github.com/egoist/mygo` 版本按以下顺序执行：

1. **升级依赖**：更新 `go.mod` 与 `go.sum`。
2. **编译与静态检查**：
   - `CGO_ENABLED=0 go build ./...`
   - `CGO_ENABLED=0 go vet ./...`
   - `go tool mygo vet ./internal/ui`（与 `scripts/check.sh:485` 的 `go run github.com/egoist/mygo/cmd/mygo vet .` 同源）
3. **跑受影响变更检查**：
   - `bash scripts/check.sh --changed`
4. **按失败类别归类修复**：先解决编译与 `mygo vet` 诊断（如 `Effect` 内写信号），再按主题/布局/异步刷新/文本语义归类处理批量测试失败，不在单点盲目加延时或绕法。
5. **乱序压测间歇失败**：
   - `CGO_ENABLED=0 go test ./internal/ui -shuffle=on -count=1`
   - 排查全局信号（主题、减少动效、语言）未在 `t.Cleanup` 复位导致的顺序依赖失败。
6. **沙箱 `go tool mygo dev` 真机实测**：
   - 窄窗下的中文长标题截断与按钮不重叠。
   - 浅色 / 深色 / 跟随系统三态切换及系统深色翻转。
   - 运行期切换界面语言（`zh-Hans` ↔ `en`）。
   - 开启 / 关闭「减少动效」下的折叠、浮层与侧栏头像条表现。

## 升级时必查清单

以下核对在「升级依赖（更新 `go.mod` 与 `go.sum`）」之后执行；需要查看 mygo 上游源码时，直接读取本地模块目录（`go list -m -f '{{.Dir}}' github.com/egoist/mygo`）。

- [ ] `rg -n 'shortcut:' internal/ui`：逐条复查针对上游行为或 bug 的临时绕法，上游已修复的立即删掉并恢复标准 API。
- [ ] `internal/ui/tester_text_test.go:13` `visibleTexts`：核对反射访问的 mygo 内部渲染树字段名（`e`、`nodes`、`texts`、`root`、`layers`、`flags`、`kind`、`first`、`next`）及标志位常量，若上游提供了只含可见文字的公开 API 则立即替换。
- [ ] `rg -n 'MaxLines\(' internal/ui` 与 `rg -n 'SingleLine\(' internal/ui`：检查新增用法，确认无空格长标题需要截断处使用的是 `SingleLine(true)` + `MinWidth(0)` + `Ellipsis("…")`。
- [ ] 检查新增视图容器的背景、边框、文字与字号样式：确保生产代码保持零 `style.Dynamic`、零 `.Style(...)` 内静态 `Theme*()`/`uiFont()` 读取（运行 `TestNoStyleDynamicGuard` 与 `TestNoStaticThemeReadInStyleGuard` 验证）。
