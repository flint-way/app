package server

// automation 域路由：自动化：任务中枢、剪贴板、场景/批处理、目录归档。
// 路由注册行自 Server.Handler() 机械搬入（行为不变）；handler 实现
// 仍在各 handlers_*.go；域状态与锁归各域 service 结构体
// （嵌入 Server），Server 只做装配。

import (
	"net/http"
)

// registerAutomationRoutes 注册 automation 域全部路由（Server.Handler 装配调用）。
func (s *Server) registerAutomationRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/automation/clipboard", s.handleClipboardGet)
	mux.HandleFunc("POST /api/automation/clipboard/toggle", s.handleClipboardToggle)
	mux.HandleFunc("GET /api/clipboard/search", s.handleClipboardSearch)
	mux.HandleFunc("POST /api/clipboard/pin", s.handleClipboardPin)
	mux.HandleFunc("POST /api/clipboard/delete", s.handleClipboardDelete)
	mux.HandleFunc("POST /api/clipboard/clear", s.handleClipboardClear)
	mux.HandleFunc("GET /api/scenes", s.handleScenesList)
	mux.HandleFunc("POST /api/scenes", s.handleSceneUpsert)
	mux.HandleFunc("DELETE /api/scenes/{id}", s.handleSceneDelete)
	mux.HandleFunc("POST /api/scenes/{id}/run", s.handleSceneRun)
	mux.HandleFunc("GET /api/batch", s.handleBatchList)
	mux.HandleFunc("POST /api/batch/apply", s.handleBatchApply)
	mux.HandleFunc("POST /api/batch/undo", s.handleBatchUndo)
	mux.HandleFunc("GET /api/automation/archive/rules", s.handleArchiveRulesList)
	mux.HandleFunc("POST /api/automation/archive/rules", s.handleArchiveRuleUpsert)
	mux.HandleFunc("DELETE /api/automation/archive/rules/{id}", s.handleArchiveRuleDelete)
	mux.HandleFunc("POST /api/automation/archive/rules/{id}/run", s.handleArchiveRuleRun)
	mux.HandleFunc("POST /api/automation/archive/undo/{id}", s.handleArchiveUndo)
	// 自动化任务中枢（原 automation_tasks.go registerAutomationRoutes）
	mux.HandleFunc("GET /api/automation/tasks", s.handleAutomationTasksList)
	mux.HandleFunc("POST /api/automation/tasks", s.handleAutomationTaskUpsert)
	mux.HandleFunc("POST /api/automation/parse", s.handleAutomationParse)
	mux.HandleFunc("POST /api/automation/tasks/nl", s.handleAutomationTaskNL)
	mux.HandleFunc("PUT /api/automation/tasks/{id}", s.handleAutomationTaskUpsert)
	mux.HandleFunc("DELETE /api/automation/tasks/{id}", s.handleAutomationTaskDelete)
	mux.HandleFunc("POST /api/automation/tasks/{id}/toggle", s.handleAutomationTaskToggle)
	mux.HandleFunc("POST /api/automation/tasks/{id}/run", s.handleAutomationTaskRun)
	mux.HandleFunc("GET /api/automation/runs", s.handleAutomationRunsList)
	mux.HandleFunc("POST /api/automation/recipes/{id}/enable", s.handleAutomationRecipeEnable)
}
