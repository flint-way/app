package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/flint-way/app/internal/store"
	"github.com/flint-way/app/internal/tools"
)

func (s *Server) newBatchTool() *tools.PCFileBatchTool {
	trashDir := filepath.Join(os.TempDir(), "flintway-batch-trash")
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		trashDir = filepath.Join(dir, "flintway", "batch_trash")
	}
	t := &tools.PCFileBatchTool{
		TrashBaseDir: trashDir,
		OnPreviewFn: func(rec store.BatchOpRecord) {
			s.emitWailsEvent("chat:batch_preview", rec)
		},
	}
	if s.assistantDB != nil {
		t.SavePlanFn = s.assistantDB.SaveBatchOp
		t.GetPlanFn = s.assistantDB.GetBatchOp
		t.UpdateStatusFn = s.assistantDB.UpdateBatchOpStatus
	}
	return t
}

func (s *Server) newSceneTool() *tools.PCSceneMacroTool {
	return &tools.PCSceneMacroTool{}
}

// --- /api/scenes* HTTP handlers ---

func (s *Server) handleScenesList(w http.ResponseWriter, r *http.Request) {
	scenes := s.newSceneTool().ListScenes()
	if scenes == nil {
		scenes = []tools.PCSceneSpec{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"scenes": scenes})
}

func (s *Server) handleSceneUpsert(w http.ResponseWriter, r *http.Request) {
	var spec tools.PCSceneSpec
	if err := readJSONBody(r, &spec); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if strings.TrimSpace(spec.ID) == "" {
		spec.ID = newPersonalID("scene")
	}
	if err := s.newSceneTool().SaveScene(spec); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "scene": spec})
}

func (s *Server) handleSceneDelete(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "id 不能为空"})
		return
	}
	if err := s.newSceneTool().DeleteScene(id); err != nil {
		writeInternalError(w, "delete scene", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleSceneRun(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "id 不能为空"})
		return
	}
	summary, prompts, err := s.newSceneTool().RunScene(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"summary":       summary,
		"agent_prompts": prompts,
	})
}

// --- /api/batch* HTTP handlers ---

func (s *Server) handleBatchList(w http.ResponseWriter, r *http.Request) {
	if s.assistantDB == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ops": []store.BatchOpRecord{}})
		return
	}
	ops, err := s.assistantDB.ListBatchOps(20)
	if err != nil {
		writeInternalError(w, "list batch ops", err)
		return
	}
	if ops == nil {
		ops = []store.BatchOpRecord{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ops": ops})
}

func (s *Server) handleBatchApply(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OpID string `json:"op_id"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	rec, err := s.newBatchTool().ApplyOp(strings.TrimSpace(req.OpID))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "op": rec})
}

func (s *Server) handleBatchUndo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OpID string `json:"op_id"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	rec, err := s.newBatchTool().UndoOp(strings.TrimSpace(req.OpID))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "op": rec})
}
