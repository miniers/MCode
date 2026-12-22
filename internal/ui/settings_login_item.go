package mcodeui

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// 登录项的系统调用；仅供测试替换，避免碰到真实登录项。
var (
	openAtLoginPackaged = func() bool { return mygo.App.IsPackaged() }
	readOpenAtLogin     = func() bool { return mygo.App.OpenAtLogin() }
	writeOpenAtLogin    = func(open bool) error { return mygo.App.SetOpenAtLogin(open) }
)

// renderOpenAtLogin 画「登录时启动」开关。状态以系统为准、不写 config：
// 系统设置里也能改，所以每次挂载都在后台重读。
func renderOpenAtLogin(st *SettingsState) {
	c := ui.Current()
	read, write := readOpenAtLogin, writeOpenAtLogin
	show := func(v bool) {
		st.openAtLoginValue = v // 先记下，开关回调据此区分系统回读与用户点击
		st.openAtLogin.Set(v)
	}
	go func() {
		v := read()
		c.Post(func() { show(v) })
	}()
	label := locale.T("setCoreToggleLabel", "title", locale.T("setPageGenOpenAtLogin"))
	Switch("row-open-at-login-switch", st.openAtLogin, label, func(next bool) {
		if next == st.openAtLoginValue {
			return
		}
		st.openAtLoginValue = next
		go func() {
			err := write(next)
			v := read()
			c.Post(func() {
				show(v)
				if err != nil {
					st.setToast(err.Error())
				}
			})
		}()
	})
}
