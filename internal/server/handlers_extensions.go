package server

import (
	"net/http"
	"sort"
	"strings"
)

// ExtensionPreset 描述一个无代码 MCP / 能力预设。
type ExtensionPreset struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Desc    string `json:"desc"`
	Icon    string `json:"icon"`
	Guide   string `json:"guide"`
	Enabled bool   `json:"enabled"`
}

// ExtensionToolItem 描述扩展中心中展示的工具条目。
type ExtensionToolItem struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	Label       string `json:"label"`
	Category    string `json:"category"`
	Hidden      bool   `json:"hidden"`
}

var builtinExtensionPresets = []ExtensionPreset{
	{
		ID:    "web-search",
		Name:  "联网搜索 (Web Search)",
		Desc:  "实时检索公开网页与最新资讯，适合事实核查与资料收集",
		Icon:  "globe",
		Guide: "请帮我配置并启用联网搜索 MCP 服务，以便在回答时检索实时网页资料。",
	},
	{
		ID:    "browser",
		Name:  "浏览器助手 (Browser)",
		Desc:  "自动打开网页、填写表单与提取页面内容",
		Icon:  "compass",
		Guide: "请帮我检查或接入无头浏览器 MCP 扩展，支持网页抓取与自动化操作。",
	},
	{
		ID:    "notes",
		Name:  "本地笔记 (Notes / Obsidian)",
		Desc:  "读写个人 Markdown 笔记库与知识卡片",
		Icon:  "file-text",
		Guide: "请帮我把我的本地笔记目录接入知识库或 MCP 文件服务。",
	},
	{
		ID:    "email",
		Name:  "邮件收发 (Email)",
		Desc:  "草拟、摘要与整理重要邮件",
		Icon:  "mail",
		Guide: "请帮我生成安全只读优先的邮件 MCP 接入引导配置。",
	},
	{
		ID:    "calendar",
		Name:  "日程日历 (Calendar)",
		Desc:  "读取今日日程、创建会议提醒与时间规划",
		Icon:  "calendar",
		Guide: "请帮我配置本地或云端日历 MCP 能力，并结合定时任务做每日提醒。",
	},
}

func classifyToolSource(name string) string {
	low := strings.ToLower(strings.TrimSpace(name))
	if strings.HasPrefix(low, "mcp_") || strings.HasPrefix(low, "mcp.") {
		return "MCP"
	}
	if strings.HasPrefix(low, "sub_agent") || strings.HasPrefix(low, "subagent") ||
		strings.HasPrefix(low, "agent_") || strings.HasPrefix(low, "spawn") {
		return "子代理"
	}
	return "内置"
}

func (s *Server) buildExtensionsPayload() map[string]any {
	st := s.snapshotAppState()
	enabledSet := make(map[string]bool, len(st.EnabledPresets))
	for _, id := range st.EnabledPresets {
		enabledSet[id] = true
	}
	hiddenSet := make(map[string]bool, len(st.HiddenExtensions))
	for _, name := range st.HiddenExtensions {
		hiddenSet[name] = true
	}

	presets := make([]ExtensionPreset, 0, len(builtinExtensionPresets))
	for _, p := range builtinExtensionPresets {
		p.Enabled = enabledSet[p.ID]
		presets = append(presets, p)
	}

	toolsList := make([]ExtensionToolItem, 0)
	if s.agent != nil {
		defs := s.agent.GetAllToolDefinitions()
		for _, d := range defs {
			label, category := ToolMeta(d.Function.Name)
			toolsList = append(toolsList, ExtensionToolItem{
				Name:        d.Function.Name,
				Description: d.Function.Description,
				Source:      classifyToolSource(d.Function.Name),
				Label:       label,
				Category:    category,
				Hidden:      hiddenSet[d.Function.Name],
			})
		}
		sort.Slice(toolsList, func(i, j int) bool {
			return toolsList[i].Name < toolsList[j].Name
		})
	}

	return map[string]any{
		"presets":         presets,
		"tools":           toolsList,
		"hidden":          st.HiddenExtensions,
		"enabled_presets": st.EnabledPresets,
	}
}

func (s *Server) handleExtensionsGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildExtensionsPayload())
}

func (s *Server) handleExtensionPresetToggle(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少预设 id"})
		return
	}
	valid := false
	for _, p := range builtinExtensionPresets {
		if p.ID == id {
			valid = true
			break
		}
	}
	if !valid {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未知预设: " + id})
		return
	}

	s.appStateMu.Lock()
	s.loadAppStateLocked()
	next := make([]string, 0, len(s.appState.EnabledPresets)+1)
	found := false
	for _, cur := range s.appState.EnabledPresets {
		if cur == id {
			found = true
			continue
		}
		next = append(next, cur)
	}
	enabled := !found
	if enabled {
		next = append(next, id)
	}
	s.appState.EnabledPresets = next
	s.saveAppStateLocked()
	enabledOut := append([]string(nil), s.appState.EnabledPresets...)
	s.appStateMu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"id":              id,
		"enabled":         enabled,
		"enabled_presets": enabledOut,
	})
}

func (s *Server) handleExtensionToolToggle(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少工具名称"})
		return
	}

	s.appStateMu.Lock()
	s.loadAppStateLocked()
	next := make([]string, 0, len(s.appState.HiddenExtensions)+1)
	found := false
	for _, cur := range s.appState.HiddenExtensions {
		if cur == name {
			found = true
			continue
		}
		next = append(next, cur)
	}
	hidden := !found
	if hidden {
		next = append(next, name)
	}
	s.appState.HiddenExtensions = next
	s.saveAppStateLocked()
	hiddenOut := append([]string(nil), s.appState.HiddenExtensions...)
	s.appStateMu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"name":              name,
		"hidden":            hidden,
		"hidden_extensions": hiddenOut,
	})
}
