package server

import (
	"net/http"

	"github.com/flint-way/app/internal/capability"
)

// handleCapabilities 下发能力清单（单一事实源 internal/capability）。
// 前端设置页/高级功能「这是什么」等说明应复用此接口渲染，不要在
// 前端再抄一份功能列表；系统提示里的清单也由同一数据源生成。
func (s *Server) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"capabilities": capability.Manifest,
		"state_note":   capability.StateNote(s.capabilityState(s.perceptionSettings())),
	})
}

// capabilityState 汇总清单相关开关的当前状态（动态信息，只进尾注、
// 不进系统提示稳定前缀）。settings 未加载时用默认值，不在尾注路径
// 上触发设置文件生成/迁移等副作用；前端启动即拉 settings，实际
// 对话时已是加载后的真实值。
func (s *Server) capabilityState(perc PerceptionSettings) capability.State {
	s.settingsMu.Lock()
	st := defaultSettings()
	if s.settingsLoaded {
		st = s.settings
	}
	s.settingsMu.Unlock()

	var on []string
	if perc.ForegroundEnabled {
		on = append(on, "前台应用")
	}
	if perc.ClipboardEnabled {
		on = append(on, "剪贴板")
	}
	if perc.ScreenEnabled {
		on = append(on, "屏幕")
	}
	if perc.MemoryExtractEnabled {
		on = append(on, "记忆抽取")
	}
	if perc.ProactiveEnabled {
		on = append(on, "主动提议")
	}
	return capability.State{
		ProMode:          st.Appearance.ProMode,
		MasterMode:       s.agent != nil && s.agent.IsMasterMode(),
		InterviewDefault: st.Agent.InterviewDefault,
		ApprovalReminder: st.Agent.ApprovalReminder,
		DefaultPerm:      st.Agent.DefaultPerm,
		Proactive:        st.Proactive.Enabled,
		Automation:       st.Automation.Enabled,
		PetVisible:       st.Pet.Visible,
		PerceptionPaused: perc.Paused,
		PerceptionOn:     on,
	}
}
