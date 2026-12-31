package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/flint-way/app/internal/store"
	"github.com/flint-way/app/internal/tools"
	"github.com/flint-way/core/localtools"
	"github.com/flint-way/core/tool"
)

func (s *Server) resolveAssistantDBPath() string {
	if s.assistantDBPath != "" {
		return s.assistantDBPath
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		// 不回退 TempDir：个人数据落临时目录等于静默丢数据。
		// 返回空由调用方明确报错，保存路径回 500。
		return ""
	}
	return filepath.Join(dir, "flintway", "assistant.db")
}

func (s *Server) initAssistantStore() {
	dbPath := s.resolveAssistantDBPath()
	if dbPath == "" {
		slog.Error("用户配置目录不可用，assistant.db 未初始化，个人数据保存将明确报错")
		return
	}
	db, err := store.OpenAssistantDB(dbPath)
	if err != nil {
		slog.Error("初始化 assistant.db 失败，本地检索与个人数据持久化将不可用", "path", dbPath, "err", err)
		return
	}
	s.assistantDB = db
	s.assistantDBOpenedPath = dbPath
	s.assistantDBClosed = false
	s.indexer = NewPersonalIndexer(db)
	// 启动一次性迁移：旧 JSON 个人数据 -> SQLite（已迁移为空操作；
	// 失败只记 Error 并保持 JSON 只读回退，首次个人数据访问/保存时
	// 重试，绝不静默）。不标记 personalLoaded：缓存仍懒加载，
	// 目录被改指时按新目录重新判定。
	s.migratePersonalAtStartup()

	if s.agent != nil {
		_ = s.agent.Register(&tools.PCFileSearchTool{
			ContentSearchFn: s.searchIndexedDocsForTool,
		})
		_ = s.agent.Register(&clipboardSearchTool{srv: s})
		_ = s.agent.Register(&personalKnowledgeSearchTool{srv: s})
		_ = s.agent.Register(&personalNoteWriteTool{srv: s})
		_ = s.agent.Register(s.newBatchTool())
	}
}

func (s *Server) searchIndexedDocsForTool(query string, extSet map[string]bool, limit int) ([]tools.ContentSearchHit, error) {
	if s.assistantDB == nil {
		return nil, nil
	}
	fetchLimit := limit
	if len(extSet) > 0 && fetchLimit < 50 {
		fetchLimit = 50
	}
	hits, err := s.assistantDB.SearchDocs(query, "", fetchLimit)
	if err != nil {
		return nil, err
	}
	out := make([]tools.ContentSearchHit, 0, len(hits))
	for _, h := range hits {
		if len(extSet) > 0 && !extSet[strings.ToLower(h.Ext)] {
			continue
		}
		out = append(out, tools.ContentSearchHit{
			Path:     h.Path,
			FileName: h.FileName,
			Ext:      h.Ext,
			Snippet:  h.Snippet,
			MTime:    h.MTime,
		})
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

// --- /api/knowledge/* HTTP handlers ---

func (s *Server) handleKnowledgeSourcesList(w http.ResponseWriter, r *http.Request) {
	if s.assistantDB == nil {
		writeJSON(w, http.StatusOK, map[string]any{"sources": []store.DocSource{}})
		return
	}
	sources, err := s.assistantDB.ListDocSources()
	if err != nil {
		writeInternalError(w, "list knowledge sources", err)
		return
	}
	if sources == nil {
		sources = []store.DocSource{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": sources})
}

func (s *Server) handleKnowledgeSourceUpsert(w http.ResponseWriter, r *http.Request) {
	if s.assistantDB == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "本地索引库未初始化"})
		return
	}
	var req struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		RootPath   string `json:"root_path"`
		SourceType string `json:"source_type"`
		Enabled    *bool  `json:"enabled"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	root, err := localtools.ValidateSafeDirectoryOp(req.RootPath)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "目录不存在或不可访问"})
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = filepath.Base(root)
	}
	srcType := strings.TrimSpace(req.SourceType)
	if srcType != "notes" && srcType != "personal_dir" {
		srcType = "notes"
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = newPersonalID("src")
	}

	src := store.DocSource{
		ID:         id,
		Name:       name,
		RootPath:   root,
		SourceType: srcType,
		Enabled:    enabled,
	}
	if err := s.assistantDB.UpsertDocSource(src); err != nil {
		writeInternalError(w, "upsert knowledge source", err)
		return
	}

	// 取出最终落盘的 source（如果按 root_path 命中冲突可能保留了原 ID）
	sources, _ := s.assistantDB.ListDocSources()
	for _, item := range sources {
		if strings.EqualFold(filepath.Clean(item.RootPath), root) {
			src = item
			break
		}
	}
	if src.Enabled && s.indexer != nil {
		go func(sourceID string) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			_, _ = s.indexer.IndexSource(ctx, sourceID)
		}(src.ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "source": src})
}

func (s *Server) handleKnowledgeSourceDelete(w http.ResponseWriter, r *http.Request) {
	if s.assistantDB == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "本地索引库未初始化"})
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "id 不能为空"})
		return
	}
	if err := s.assistantDB.DeleteDocSource(id); err != nil {
		writeInternalError(w, "delete knowledge source", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleKnowledgeReindex(w http.ResponseWriter, r *http.Request) {
	if s.assistantDB == nil || s.indexer == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "本地索引库未初始化"})
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	_ = readJSONBody(r, &req)
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()

	if strings.TrimSpace(req.ID) != "" {
		st, err := s.indexer.IndexSource(ctx, strings.TrimSpace(req.ID))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "stats": []IndexStats{st}})
		return
	}
	stats, err := s.indexer.IndexAllEnabled(ctx)
	if err != nil {
		writeInternalError(w, "reindex all sources", err)
		return
	}
	if stats == nil {
		stats = []IndexStats{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "stats": stats})
}

func (s *Server) handleKnowledgeSearch(w http.ResponseWriter, r *http.Request) {
	if s.assistantDB == nil {
		writeJSON(w, http.StatusOK, map[string]any{"hits": []store.DocSearchHit{}})
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	sourceType := strings.TrimSpace(r.URL.Query().Get("source_type"))
	limit := 20
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	hits, err := s.assistantDB.SearchDocs(q, sourceType, limit)
	if err != nil {
		writeInternalError(w, "search knowledge", err)
		return
	}
	if hits == nil {
		hits = []store.DocSearchHit{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"hits": hits})
}

// --- /api/clipboard/* HTTP handlers ---

func (s *Server) handleClipboardSearch(w http.ResponseWriter, r *http.Request) {
	if s.assistantDB == nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": []store.ClipboardItem{}})
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	pinnedOnly := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("pinned")), "true")
	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	items, err := s.assistantDB.SearchClipboard(q, kind, pinnedOnly, limit)
	if err != nil {
		writeInternalError(w, "search clipboard", err)
		return
	}
	if items == nil {
		items = []store.ClipboardItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleClipboardPin(w http.ResponseWriter, r *http.Request) {
	if s.assistantDB == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "本地索引库未初始化"})
		return
	}
	var req struct {
		ID     string `json:"id"`
		Pinned bool   `json:"pinned"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if strings.TrimSpace(req.ID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "id 不能为空"})
		return
	}
	if err := s.assistantDB.PinClipboard(strings.TrimSpace(req.ID), req.Pinned); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleClipboardDelete(w http.ResponseWriter, r *http.Request) {
	if s.assistantDB == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "本地索引库未初始化"})
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := readJSONBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if strings.TrimSpace(req.ID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "id 不能为空"})
		return
	}
	if err := s.assistantDB.DeleteClipboard(strings.TrimSpace(req.ID)); err != nil {
		writeInternalError(w, "delete clipboard", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleClipboardClear(w http.ResponseWriter, r *http.Request) {
	if s.assistantDB == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "本地索引库未初始化"})
		return
	}
	var req struct {
		KeepPinned *bool `json:"keep_pinned"`
	}
	_ = readJSONBody(r, &req)
	keepPinned := true
	if req.KeepPinned != nil {
		keepPinned = *req.KeepPinned
	}
	if err := s.assistantDB.ClearClipboard(keepPinned); err != nil {
		writeInternalError(w, "clear clipboard", err)
		return
	}
	s.autoMu.Lock()
	s.clipHistory = nil
	s.lastClipHash = ""
	s.autoMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Agent Built-in Tools ---

type clipboardSearchTool struct {
	srv *Server
}

func (t *clipboardSearchTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategoryRead,
		ReadOnly:    true,
		SideEffect:  false,
		DefaultTier: "L0_SAFE",
	}
}

func (t *clipboardSearchTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name:        "search_clipboard_history",
		Description: "按关键词或类型检索本地剪贴板历史记录（支持中文、代码、链接、报错等历史复制内容找回）。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "搜索关键词（留空则返回最近剪贴板记录）",
				},
				"kind": map[string]any{
					"type":        "string",
					"enum":        []string{"all", "url", "code", "error", "json", "text"},
					"description": "可选分类过滤",
				},
				"pinned_only": map[string]any{
					"type":        "boolean",
					"description": "是否仅返回置顶项",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": "返回条数上限（默认 15）",
				},
			},
		},
	}
}

func (t *clipboardSearchTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		Query      string `json:"query"`
		Kind       string `json:"kind"`
		PinnedOnly bool   `json:"pinned_only"`
		Limit      int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", err
	}
	if args.Limit <= 0 {
		args.Limit = 15
	}
	if t.srv.assistantDB == nil {
		return `{"items":[],"note":"剪贴板历史库未初始化"}`, nil
	}
	items, err := t.srv.assistantDB.SearchClipboard(args.Query, args.Kind, args.PinnedOnly, args.Limit)
	if err != nil {
		return "", err
	}
	b, _ := json.MarshalIndent(map[string]any{"count": len(items), "items": items}, "", "  ")
	return string(b), nil
}

type personalKnowledgeSearchTool struct {
	srv *Server
}

func (t *personalKnowledgeSearchTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategoryRead,
		ReadOnly:    true,
		SideEffect:  false,
		DefaultTier: "L0_SAFE",
	}
}

func (t *personalKnowledgeSearchTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name:        "search_personal_knowledge",
		Description: "跨本地多目录个人知识库与已索引文档（Markdown、Word、Excel、PPT、PDF）按正文关键词全文检索。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "检索关键词",
				},
				"source_type": map[string]any{
					"type":        "string",
					"enum":        []string{"all", "notes", "personal_dir"},
					"description": "限定知识库类型（notes 笔记库 / personal_dir 个人文档目录）",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": "返回结果上限（默认 10）",
				},
			},
			"required": []string{"query"},
		},
	}
}

func (t *personalKnowledgeSearchTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		Query      string `json:"query"`
		SourceType string `json:"source_type"`
		Limit      int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", err
	}
	if strings.TrimSpace(args.Query) == "" {
		return "", errors.New("query 不能为空")
	}
	if args.Limit <= 0 {
		args.Limit = 10
	}
	if t.srv.assistantDB == nil {
		return `{"hits":[],"note":"个人知识库索引未初始化"}`, nil
	}
	hits, err := t.srv.assistantDB.SearchDocs(args.Query, args.SourceType, args.Limit)
	if err != nil {
		return "", err
	}
	b, _ := json.MarshalIndent(map[string]any{"count": len(hits), "hits": hits}, "", "  ")
	return string(b), nil
}

type personalNoteWriteTool struct {
	srv *Server
}

func (t *personalNoteWriteTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategoryWrite,
		ReadOnly:    false,
		SideEffect:  true,
		DefaultTier: "L1_ELEVATED",
	}
}

func (t *personalNoteWriteTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name:        "write_personal_note",
		Description: "将总结、调研或会议纪要以 Markdown 笔记形式写入已配置的本地笔记知识库（如 Obsidian Vault），并自动更新检索索引。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"relative_path": map[string]any{
					"type":        "string",
					"description": "相对笔记库根目录的路径（如 '会议纪要/2026-12-25.md'，自动补全 .md 后缀）",
				},
				"content": map[string]any{
					"type":        "string",
					"description": "Markdown 正文内容",
				},
				"mode": map[string]any{
					"type":        "string",
					"enum":        []string{"overwrite", "append"},
					"description": "写入模式：overwrite（新建/覆盖，默认）或 append（追加到末尾）",
				},
				"source_id": map[string]any{
					"type":        "string",
					"description": "可选目标知识库 ID（默认写入第一个启用的 notes 类型知识库）",
				},
			},
			"required": []string{"relative_path", "content"},
		},
	}
}

func (t *personalNoteWriteTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		RelativePath string `json:"relative_path"`
		Content      string `json:"content"`
		Mode         string `json:"mode"`
		SourceID     string `json:"source_id"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", err
	}
	if t.srv.assistantDB == nil {
		return "", errors.New("本地知识库尚未初始化")
	}
	rel := strings.TrimSpace(args.RelativePath)
	if rel == "" {
		return "", errors.New("relative_path 不能为空")
	}
	if !strings.HasSuffix(strings.ToLower(rel), ".md") {
		rel += ".md"
	}

	sources, err := t.srv.assistantDB.ListDocSources()
	if err != nil {
		return "", err
	}
	var target *store.DocSource
	for i := range sources {
		s := &sources[i]
		if args.SourceID != "" && s.ID == args.SourceID {
			target = s
			break
		}
		if args.SourceID == "" && s.Enabled && s.SourceType == "notes" {
			target = s
			break
		}
	}
	if target == nil {
		return "", errors.New("未找到可用的笔记知识库（请先在知识库设置中添加至少一个 notes 目录）")
	}

	root := filepath.Clean(target.RootPath)
	dest := filepath.Clean(filepath.Join(root, rel))
	relCheck, err := filepath.Rel(root, dest)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) || filepath.IsAbs(relCheck) {
		return "", fmt.Errorf("非法路径，禁止越出知识库目录: %s", rel)
	}

	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", err
	}
	mode := strings.ToLower(strings.TrimSpace(args.Mode))
	if mode == "append" {
		f, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return "", err
		}
		_, wErr := f.WriteString("\n" + args.Content)
		_ = f.Close()
		if wErr != nil {
			return "", wErr
		}
	} else {
		if err := os.WriteFile(dest, []byte(args.Content), 0o644); err != nil {
			return "", err
		}
	}

	if t.srv.indexer != nil {
		_ = t.srv.indexer.IndexFile(ctx, target.ID, dest)
	}
	b, _ := json.Marshal(map[string]any{
		"ok":        true,
		"source_id": target.ID,
		"path":      dest,
		"mode":      mode,
	})
	return string(b), nil
}
