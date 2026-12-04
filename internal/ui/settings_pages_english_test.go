package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

func renderSettingsPagesEnglishCheck(t *testing.T, render func(*ui.Context, *SettingsState), setup func(*SettingsState), want, forbid []string) {
	t.Helper()
	useTestLocale(t, "en")
	chat := newChatState(NewFakeClient())
	t.Cleanup(chat.close)
	st := NewSettingsState(settingsTestDir(t), nil, chat)
	if setup != nil {
		setup(st)
	}
	tt := ui.NewTester(func() { render(st) }, 1000, 4000)
	texts := make(map[string]bool)
	for _, s := range tt.Texts() {
		texts[s] = true
	}
	for _, w := range want {
		if !texts[w] {
			t.Fatalf("英文设置页缺少 %q: %v", w, tt.Texts())
		}
	}
	for _, f := range forbid {
		if texts[f] {
			t.Fatalf("英文设置页不应出现中文 %q: %v", f, tt.Texts())
		}
	}
}

func TestSettingsPagesEnglish_Workbench(t *testing.T) {
	renderSettingsPagesEnglishCheck(t, renderPageWorkbench, nil,
		[]string{"Global Instructions", "Project Docs", "Inject Project Guidance", "Board", "Task Execution", "Board MCP Tools", "Terminal & Preview", "Advanced"},
		[]string{"全局指令", "项目文档", "注入项目说明", "看板", "任务执行", "看板 MCP 工具", "终端与预览", "高级"},
	)
}

func TestSettingsPagesEnglish_Conversation(t *testing.T) {
	renderSettingsPagesEnglishCheck(t, renderPageConversation, nil,
		[]string{"Replies & Thinking", "Show Thinking", "AI Reply Language", "Match interface language", "Messages & Queue", "Send Shortcut", "Retention & Archive", "Log Retention", "Advanced"},
		[]string{"回复与思考", "显示思考过程", "AI 回复语言", "不提醒", "跟随界面语言", "消息与排队", "发送消息快捷键", "保留与归档", "日志保留天数", "高级"},
	)
}

func TestSettingsPagesEnglish_Swarm(t *testing.T) {
	renderSettingsPagesEnglishCheck(t, renderPageSwarm, nil,
		[]string{"General", "Enable Swarm", "Model Pairs", "Bee Tiers", "Bees", "Workspace Mode", "Message Routing", "Default Bee Model", "When Bees Finish", "Review Before Merge", "Advanced"},
		[]string{"开关", "启用编排", "模型配对", "子代理档位", "工作空间模式", "消息流向", "子代理默认模型", "子代理完成时", "合并前审查", "高级"},
	)
}

func TestSettingsPagesEnglish_Remote(t *testing.T) {
	renderSettingsPagesEnglishCheck(t, renderPageRemote, func(st *SettingsState) {
		st.mu.Lock()
		st.remote.statusLoaded = true
		st.remote.devicesLoaded = true
		st.mu.Unlock()
	},
		[]string{"Service Status", "Enable Remote Control Service", "Status", "Devices", "Add Device", "No authorized devices", "Network", "Listen Port", "Allowed Extra Hosts", "Tailscale", "Node Name", "Reset Node"},
		[]string{"服务状态", "启用远程控制服务", "运行状态", "连接设备", "添加设备", "已授权设备", "暂无已授权设备", "网络端口与域名", "监听端口", "额外允许的访问域名", "节点名称", "重置节点"},
	)
}

func TestSettingsPagesEnglish_General(t *testing.T) {
	renderSettingsPagesEnglishCheck(t, renderPageGeneral, nil,
		[]string{"Permissions", "Default Permission", "Notifications & Sounds", "Notify When Finished", "Startup & Tray", "Shortcuts", "Global Shortcut", "Backup & Restore"},
		[]string{"权限", "默认权限", "通知与提示音", "完成后通知", "启动与托盘", "快捷键", "全局快捷键", "备份与恢复"},
	)
}

func TestSettingsPagesEnglish_Steward(t *testing.T) {
	renderSettingsPagesEnglishCheck(t, renderPageSteward, func(st *SettingsState) {
		st.cfg.Orchestration.Steward.Enabled = true
	},
		[]string{"Steward", "Enable Steward", "Models", "Frontdesk Model", "Task Model", "Watch & Quiet Hours", "No-Progress Alert", "Enable Quiet Hours", "Advanced", "Home Directory"},
		[]string{"启用总管", "前台模型", "任务模型", "值守与安静时段", "无进展提醒", "启用安静时段", "主目录", "高级"},
	)
}

func TestSettingsPagesEnglish_KeysAndDate(t *testing.T) {
	useTestLocale(t, "en")
	checkKey := func(key string) {
		t.Helper()
		if key == "" {
			return
		}
		if got := locale.In("en").T(key); got == "" || got == key {
			t.Errorf("en 缺少文案键 %q", key)
		}
		if got := locale.In("zh-Hans").T(key); got == "" || got == key {
			t.Errorf("zh-Hans 缺少文案键 %q", key)
		}
	}
	for _, page := range []settingsPage{pageWorkbench, pageConversation, pageSwarm, pageRemote, pageGeneral, pageSteward} {
		for _, sec := range page.Sections {
			for _, row := range sec.Rows {
				checkKey(row.TitleKey)
				if ch, ok := row.Control.(choiceControl); ok {
					for _, opt := range ch.opts {
						checkKey(opt.LabelKey)
					}
				}
			}
		}
	}
	checkKey(trayIconTitleKey("windows"))
	checkKey(trayIconTitleKey("darwin"))

	if got := formatRemotePairedAt(time.Date(2026, 12, 3, 11, 30, 0, 0, time.UTC)); got == "" {
		t.Fatal("formatRemotePairedAt 在英文下不应返回空")
	}
}
