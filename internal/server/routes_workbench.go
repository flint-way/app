package server

// workbench 域路由：工作台：文件树、缓存、经验、检查点、dry-run、回放、验证、后台任务、指标。
// 路由注册行自 Server.Handler() 机械搬入（行为不变）；handler 实现
// 仍在各 handlers_*.go；域状态与锁归各域 service 结构体
// （嵌入 Server），Server 只做装配。

import (
	"net/http"
)

// registerWorkbenchRoutes 注册 workbench 域全部路由（Server.Handler 装配调用）。
func (s *Server) registerWorkbenchRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/metrics", s.handleMetrics)
	mux.HandleFunc("GET /api/cost", s.handleCost)
	mux.HandleFunc("GET /api/tools", s.handleTools)
	mux.HandleFunc("GET /api/fs/tree", s.handleFSTree)
	mux.HandleFunc("GET /api/fs/files", s.handleFSFiles)
	mux.HandleFunc("GET /api/fs/read", s.handleFSRead)
	mux.HandleFunc("GET /api/fs/image", s.handleFSImage)
	mux.HandleFunc("GET /api/fs/diff", s.handleFSDiff)
	mux.HandleFunc("GET /api/cache/stats", s.handleCacheStats)
	mux.HandleFunc("DELETE /api/cache", s.handleCacheClear)
	mux.HandleFunc("GET /api/experiences", s.handleExperiencesGet)
	mux.HandleFunc("POST /api/experiences", s.handleExperiencesAdd)
	mux.HandleFunc("DELETE /api/experiences/{id}", s.handleExperiencesDelete)
	mux.HandleFunc("GET /api/checkpoints", s.handleCheckpointsList)
	mux.HandleFunc("POST /api/checkpoints", s.handleCheckpointsSave)
	mux.HandleFunc("POST /api/checkpoints/restore", s.handleCheckpointsRestore)
	mux.HandleFunc("POST /api/checkpoints/fork", s.handleCheckpointsFork)
	mux.HandleFunc("GET /api/dryrun", s.handleDryRunGet)
	mux.HandleFunc("POST /api/dryrun", s.handleDryRunSet)
	mux.HandleFunc("POST /api/dryrun/commit", s.handleDryRunCommit)
	mux.HandleFunc("POST /api/dryrun/discard", s.handleDryRunDiscard)
	mux.HandleFunc("GET /api/replay/list", s.handleReplayList)
	mux.HandleFunc("POST /api/replay/run", s.handleReplayRun)
	mux.HandleFunc("GET /api/replay/get", s.handleReplayGet)
	mux.HandleFunc("POST /api/replay/compare", s.handleReplayCompare)
	mux.HandleFunc("POST /api/replay/diff", s.handleReplayDiff)
	mux.HandleFunc("GET /api/verify", s.handleVerifyGet)
	mux.HandleFunc("POST /api/verify/reload", s.handleVerifyReload)
	mux.HandleFunc("GET /api/tasks", s.handleTasksList)
	mux.HandleFunc("GET /api/tasks/{id}", s.handleTaskStatus)
	mux.HandleFunc("DELETE /api/tasks/{id}", s.handleTaskKill)
	mux.HandleFunc("GET /api/mode", s.handleModeGet)
	mux.HandleFunc("POST /api/mode", s.handleModeSet)
	mux.HandleFunc("GET /api/policy/replay", s.handlePolicyReplay)
}
