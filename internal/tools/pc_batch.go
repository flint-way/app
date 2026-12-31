package tools

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/flint-way/app/internal/store"
	"github.com/flint-way/core/localtools"
	"github.com/flint-way/core/tool"
)

// PCFileBatchTool 提供两阶段（preview -> apply -> undo）的安全文件批处理能力。
type PCFileBatchTool struct {
	SavePlanFn     func(rec store.BatchOpRecord) error
	GetPlanFn      func(opID string) (*store.BatchOpRecord, error)
	UpdateStatusFn func(opID, status string) error
	OnPreviewFn    func(rec store.BatchOpRecord)
	TrashBaseDir   string
}

func (t *PCFileBatchTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategoryWrite,
		ReadOnly:    false,
		SideEffect:  true,
		DefaultTier: "L2_CRITICAL",
	}
}

func (t *PCFileBatchTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name:        "pc_file_batch",
		Description: "安全文件批处理（支持批量重命名 rename、按类型归类 organize、重复文件清理 dedupe）：必须先 preview 生成预览清单，再 apply 执行，支持随时 undo 一键撤回。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"phase": map[string]any{
					"type":        "string",
					"enum":        []string{"preview", "apply", "undo"},
					"description": "阶段：preview 生成变更预览；apply 执行已预览的 op_id；undo 撤回已执行的 op_id",
				},
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"rename", "organize", "dedupe"},
					"description": "批处理类型（preview 时必填）：rename 批量重命名，organize 按扩展名归类，dedupe 重复文件清理",
				},
				"dir": map[string]any{
					"type":        "string",
					"description": "目标目录路径（preview 时必填）",
				},
				"prefix": map[string]any{
					"type":        "string",
					"description": "rename 可选统一前缀",
				},
				"replace_from": map[string]any{
					"type":        "string",
					"description": "rename 可选替换原字符串",
				},
				"replace_to": map[string]any{
					"type":        "string",
					"description": "rename 可选替换目标字符串",
				},
				"op_id": map[string]any{
					"type":        "string",
					"description": "操作批次 ID（apply / undo 时必填）",
				},
			},
			"required": []string{"phase"},
		},
	}
}

func newBatchOpID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return "batch_" + hex.EncodeToString(b[:])
}

func (t *PCFileBatchTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		Phase       string `json:"phase"`
		Action      string `json:"action"`
		Dir         string `json:"dir"`
		Prefix      string `json:"prefix"`
		ReplaceFrom string `json:"replace_from"`
		ReplaceTo   string `json:"replace_to"`
		OpID        string `json:"op_id"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", err
	}

	switch strings.ToLower(strings.TrimSpace(args.Phase)) {
	case "preview":
		dir, err := localtools.ValidateSafeDirectoryOp(args.Dir)
		if err != nil {
			return "", err
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			return "", fmt.Errorf("目录不存在: %s", dir)
		}
		opID := newBatchOpID()
		var items []store.BatchOpItem
		var title string
		switch strings.ToLower(strings.TrimSpace(args.Action)) {
		case "rename":
			title = fmt.Sprintf("批量重命名 (%s)", filepath.Base(dir))
			items, err = planBatchRename(dir, args.Prefix, args.ReplaceFrom, args.ReplaceTo)
		case "organize":
			title = fmt.Sprintf("按类型整理目录 (%s)", filepath.Base(dir))
			items, err = planBatchOrganize(dir)
		case "dedupe":
			title = fmt.Sprintf("清理重复文件 (%s)", filepath.Base(dir))
			items, err = planBatchDedupe(dir, t.resolveTrashDir(dir), opID)
		default:
			return "", fmt.Errorf("未知 action: %s", args.Action)
		}
		if err != nil {
			return "", err
		}
		rec := store.BatchOpRecord{
			OpID:      opID,
			Title:     title,
			Items:     items,
			Status:    "pending",
			CreatedAt: time.Now().Unix(),
		}
		if t.SavePlanFn != nil && len(items) > 0 {
			if err := t.SavePlanFn(rec); err != nil {
				return "", err
			}
		}
		if t.OnPreviewFn != nil && len(items) > 0 {
			t.OnPreviewFn(rec)
		}
		b, _ := json.MarshalIndent(rec, "", "  ")
		return string(b), nil

	case "apply":
		rec, err := t.ApplyOp(strings.TrimSpace(args.OpID))
		if err != nil {
			return "", err
		}
		b, _ := json.MarshalIndent(rec, "", "  ")
		return string(b), nil

	case "undo":
		rec, err := t.UndoOp(strings.TrimSpace(args.OpID))
		if err != nil {
			return "", err
		}
		b, _ := json.MarshalIndent(rec, "", "  ")
		return string(b), nil

	default:
		return "", fmt.Errorf("未知 phase: %s", args.Phase)
	}
}

func (t *PCFileBatchTool) resolveTrashDir(targetDir string) string {
	if strings.TrimSpace(t.TrashBaseDir) != "" {
		return t.TrashBaseDir
	}
	return filepath.Join(targetDir, ".flintway-trash")
}

// ApplyOp 执行已预览的批处理计划并更新状态为 applied。
func (t *PCFileBatchTool) ApplyOp(opID string) (*store.BatchOpRecord, error) {
	if opID == "" || t.GetPlanFn == nil {
		return nil, fmt.Errorf("op_id 无效或批处理存储未初始化")
	}
	rec, err := t.GetPlanFn(opID)
	if err != nil {
		return nil, err
	}
	if rec.Status == "applied" {
		return rec, nil
	}
	for _, it := range rec.Items {
		dst := it.Dst
		if it.Action == "trash" && it.BackupPath != "" {
			dst = it.BackupPath
		}
		if dst == "" {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return nil, err
		}
		if err := moveFileSafe(it.Src, dst); err != nil {
			return nil, err
		}
	}
	if t.UpdateStatusFn != nil {
		_ = t.UpdateStatusFn(opID, "applied")
	}
	rec.Status = "applied"
	return rec, nil
}

// UndoOp 撤回已执行的批处理计划并将文件恢复原位。
func (t *PCFileBatchTool) UndoOp(opID string) (*store.BatchOpRecord, error) {
	if opID == "" || t.GetPlanFn == nil {
		return nil, fmt.Errorf("op_id 无效或批处理存储未初始化")
	}
	rec, err := t.GetPlanFn(opID)
	if err != nil {
		return nil, err
	}
	if rec.Status == "undone" {
		return rec, nil
	}
	for i := len(rec.Items) - 1; i >= 0; i-- {
		it := rec.Items[i]
		current := it.Dst
		if it.Action == "trash" && it.BackupPath != "" {
			current = it.BackupPath
		}
		if current == "" {
			continue
		}
		if _, err := os.Stat(current); err != nil {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(it.Src), 0o755); err != nil {
			return nil, err
		}
		if err := moveFileSafe(current, it.Src); err != nil {
			return nil, err
		}
	}
	if t.UpdateStatusFn != nil {
		_ = t.UpdateStatusFn(opID, "undone")
	}
	rec.Status = "undone"
	return rec, nil
}

func moveFileSafe(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	_ = in.Close()
	return os.Remove(src)
}

func planBatchRename(dir, prefix, replaceFrom, replaceTo string) ([]store.BatchOpItem, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var items []store.BatchOpItem
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		name := e.Name()
		next := name
		if replaceFrom != "" {
			next = strings.ReplaceAll(next, replaceFrom, replaceTo)
		}
		if prefix != "" && !strings.HasPrefix(next, prefix) {
			next = prefix + next
		}
		if next == name || next == "" {
			continue
		}
		src := filepath.Join(dir, name)
		dst := filepath.Join(dir, next)
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		items = append(items, store.BatchOpItem{
			Action: "rename",
			Src:    src,
			Dst:    dst,
			Reason: "重命名",
		})
	}
	return items, nil
}

func planBatchOrganize(dir string) ([]store.BatchOpItem, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	catMap := map[string]string{
		".pdf": "文档", ".doc": "文档", ".docx": "文档", ".xlsx": "表格", ".csv": "表格",
		".pptx": "演示文稿", ".md": "笔记", ".txt": "文本",
		".png": "图片", ".jpg": "图片", ".jpeg": "图片", ".webp": "图片", ".gif": "图片",
		".zip": "压缩包", ".rar": "压缩包", ".7z": "压缩包",
	}
	var items []store.BatchOpItem
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		cat := catMap[ext]
		if cat == "" {
			continue
		}
		src := filepath.Join(dir, e.Name())
		dst := filepath.Join(dir, cat, e.Name())
		items = append(items, store.BatchOpItem{
			Action: "move",
			Src:    src,
			Dst:    dst,
			Reason: "归类到 " + cat,
		})
	}
	return items, nil
}

func planBatchDedupe(dir, trashBase, opID string) ([]store.BatchOpItem, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	seen := make(map[string]string)
	var items []store.BatchOpItem
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		src := filepath.Join(dir, e.Name())
		fi, err := e.Info()
		if err != nil || fi.Size() == 0 {
			continue
		}
		h, err := hashFileSHA256(src)
		if err != nil {
			continue
		}
		if orig, ok := seen[h]; ok {
			items = append(items, store.BatchOpItem{
				Action:     "trash",
				Src:        src,
				BackupPath: filepath.Join(trashBase, opID, e.Name()),
				SizeBytes:  fi.Size(),
				Reason:     "与 " + filepath.Base(orig) + " 内容完全重复",
			})
		} else {
			seen[h] = src
		}
	}
	return items, nil
}

func hashFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
