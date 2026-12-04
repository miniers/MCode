package mcodeui

import (
	"mcode/internal/locale"
	"mcode/internal/swarm"
)

// swarmModeOption 描述会话级 Swarm 工作模式菜单中的一项。
// 模式取值与内部 swarm.Mode* 常量一致。
type swarmModeOption struct {
	Mode      string
	LabelKey  string // 菜单主文案键
	DetailKey string // 菜单说明键
	ShortKey  string // 标题栏胶囊上的短文案键
	Label     string // 解析后的菜单主文案
	Detail    string // 解析后的菜单说明
	Short     string // 解析后的短文案
}

// swarmModeOptions 是四种会话级工作模式（只存键，显示时按当前语言解析）。
var swarmModeOptions = []swarmModeOption{
	{Mode: swarm.ModeInherited, LabelKey: "swmModeInheritedLabel", DetailKey: "swmModeInheritedDetail", ShortKey: "swmModeInheritedShort"},
	{Mode: swarm.ModeCollaborative, LabelKey: "swmModeCollabLabel", DetailKey: "swmModeCollabDetail", ShortKey: "swmModeCollabShort"},
	{Mode: swarm.ModeLeadPlansOnly, LabelKey: "swmModePlansOnlyLabel", DetailKey: "swmModePlansOnlyDetail", ShortKey: "swmModePlansOnlyShort"},
	{Mode: swarm.ModeAlwaysBees, LabelKey: "swmModeAlwaysBeesLabel", DetailKey: "swmModeAlwaysBeesDetail", ShortKey: "swmModeAlwaysBeesShort"},
}

func (o swarmModeOption) resolved() swarmModeOption {
	o.Label = locale.T(o.LabelKey)
	o.Detail = locale.T(o.DetailKey)
	o.Short = locale.T(o.ShortKey)
	return o
}

// swarmModeOptionFor 返回指定模式对应的菜单项，未知模式按「跟随全局设置」处理。
func swarmModeOptionFor(mode string) swarmModeOption {
	normalized := swarm.NormalizeMode(mode)
	for _, opt := range swarmModeOptions {
		if opt.Mode == normalized {
			return opt.resolved()
		}
	}
	return swarmModeOptions[0].resolved()
}

// threadSwarmMode 返回指定会话保存的 Swarm 工作模式，空值视同 inherited。
func (s *chatState) threadSwarmMode(threadID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, th := range s.threads {
		if th.ID == threadID {
			return swarm.NormalizeMode(th.SwarmMode)
		}
	}
	return swarm.ModeInherited
}

// setThreadSwarmMode 保存指定会话的 Swarm 工作模式，成功后同步本地会话列表。
func (s *chatState) setThreadSwarmMode(threadID, mode string) {
	if threadID == "" || mode == "" {
		return
	}
	go func() {
		if err := s.client.SetThreadSwarmMode(threadID, mode); err != nil {
			s.setToast(locale.T("swmErrSetMode", "err", err.Error()))
			return
		}
		s.mu.Lock()
		for i := range s.threads {
			if s.threads[i].ID == threadID {
				s.threads[i].SwarmMode = mode
				break
			}
		}
		for _, list := range s.threadsByProj {
			for i := range list {
				if list[i].ID == threadID {
					list[i].SwarmMode = mode
					break
				}
			}
		}
		s.mu.Unlock()
		s.publishCatalog()
		invalidateSwarmState(s)
	}()
}
