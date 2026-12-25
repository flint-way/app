package tools

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/flint-way/core/tool"
)

// ContentSearchHit 表示本地文档正文全文检索命中结果。
type ContentSearchHit struct {
	Path     string `json:"path"`
	FileName string `json:"file_name"`
	Ext      string `json:"ext"`
	Snippet  string `json:"snippet"`
	MTime    int64  `json:"mtime"`
}

// PCFileSearchTool 实现混合极速全盘检索：优先调用 Everything (es.exe)，否则并发扫描常用个人目录；
// 当配置了 ContentSearchFn 时还支持按文档正文（mode=content/hybrid）检索。
type PCFileSearchTool struct {
	ContentSearchFn func(query string, extSet map[string]bool, limit int) ([]ContentSearchHit, error)
}

func (t *PCFileSearchTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategoryRead,
		ReadOnly:    true,
		SideEffect:  false,
		DefaultTier: "L0_SAFE",
	}
}

func (t *PCFileSearchTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name:        "pc_file_search",
		Description: "全盘极速找文件（优先自动调用 Everything es.exe，未安装时并发扫描桌面/文档/下载等目录），支持关键字、后缀、最近修改天数与文件大小筛选。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "文件名关键字（如：报销单、合同、简历）",
				},
				"extensions": map[string]any{
					"type":        "string",
					"description": "可选后缀过滤，逗号分隔（如：pdf,docx,xlsx）",
				},
				"dir": map[string]any{
					"type":        "string",
					"description": "可选限定搜索目录（默认搜索桌面、文档、下载、图片及当前工作区）",
				},
				"modified_within_days": map[string]any{
					"type":        "integer",
					"description": "可选：仅匹配最近 N 天内修改的文件",
				},
				"min_size_mb": map[string]any{
					"type":        "number",
					"description": "可选：最小文件大小（MB）",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": "返回数量上限（默认 20）",
				},
				"mode": map[string]any{
					"type":        "string",
					"enum":        []string{"filename", "content", "hybrid"},
					"description": "检索模式：filename（默认，按文件名）、content（按已索引文档正文）、hybrid（同时检索文件名与正文）",
				},
			},
			"required": []string{"query"},
		},
	}
}

type pcSearchResult struct {
	Path   string  `json:"path"`
	SizeKB float64 `json:"size_kb"`
	ModAt  string  `json:"mod_at"`
	modTs  int64
}

func (t *PCFileSearchTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		Query              string  `json:"query"`
		Extensions         string  `json:"extensions"`
		Dir                string  `json:"dir"`
		ModifiedWithinDays int     `json:"modified_within_days"`
		MinSizeMB          float64 `json:"min_size_mb"`
		Limit              int     `json:"limit"`
		Mode               string  `json:"mode"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", err
	}
	if args.Limit <= 0 {
		args.Limit = 20
	}

	extSet := parseExtSet(args.Extensions)
	mode := strings.ToLower(strings.TrimSpace(args.Mode))
	if mode == "" {
		mode = "filename"
	}

	if mode == "content" {
		if t.ContentSearchFn == nil {
			b, _ := json.MarshalIndent(map[string]any{
				"engine": "fts5_content",
				"count":  0,
				"files":  []ContentSearchHit{},
				"note":   "本地文档正文索引未配置",
			}, "", "  ")
			return string(b), nil
		}
		hits, err := t.ContentSearchFn(args.Query, extSet, args.Limit)
		if err != nil {
			return "", err
		}
		b, _ := json.MarshalIndent(map[string]any{
			"engine": "fts5_content",
			"count":  len(hits),
			"files":  hits,
		}, "", "  ")
		return string(b), nil
	}

	minBytes := int64(args.MinSizeMB * 1024 * 1024)
	var cutoff time.Time
	if args.ModifiedWithinDays > 0 {
		cutoff = time.Now().AddDate(0, 0, -args.ModifiedWithinDays)
	}

	runFilename := func() (string, []pcSearchResult) {
		if args.Dir == "" {
			if esBin, err := exec.LookPath("es.exe"); err == nil {
				if results, esErr := searchWithEverything(ctx, esBin, args.Query, extSet, cutoff, minBytes, args.Limit); esErr == nil {
					return "everything", results
				}
			}
		}
		var roots []string
		if strings.TrimSpace(args.Dir) != "" {
			roots = []string{expandHomePath(args.Dir)}
		} else {
			roots = defaultSearchRoots()
		}
		return "go_concurrent_scan", searchDirsConcurrent(ctx, roots, args.Query, extSet, cutoff, minBytes, args.Limit)
	}

	engine, fileResults := runFilename()
	if mode == "hybrid" && t.ContentSearchFn != nil {
		contentHits, err := t.ContentSearchFn(args.Query, extSet, args.Limit)
		if err != nil {
			contentHits = nil
		}
		b, _ := json.MarshalIndent(map[string]any{
			"engine":           "hybrid",
			"filename_engine":  engine,
			"filename_matches": fileResults,
			"content_matches":  contentHits,
		}, "", "  ")
		return string(b), nil
	}

	b, _ := json.MarshalIndent(map[string]any{"engine": engine, "count": len(fileResults), "files": fileResults}, "", "  ")
	return string(b), nil
}

func parseExtSet(raw string) map[string]bool {
	set := make(map[string]bool)
	for _, part := range strings.Split(raw, ",") {
		p := strings.ToLower(strings.TrimSpace(part))
		if p == "" {
			continue
		}
		if !strings.HasPrefix(p, ".") {
			p = "." + p
		}
		set[p] = true
	}
	return set
}

func defaultSearchRoots() []string {
	seen := map[string]bool{}
	var roots []string
	add := func(p string) {
		if p == "" {
			return
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return
		}
		if st, err := os.Stat(abs); err != nil || !st.IsDir() {
			return
		}
		low := strings.ToLower(abs)
		if !seen[low] {
			seen[low] = true
			roots = append(roots, abs)
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		for _, sub := range []string{"Desktop", "Documents", "Downloads", "Pictures"} {
			add(filepath.Join(home, sub))
		}
	}
	if wd, err := os.Getwd(); err == nil {
		add(wd)
	}
	return roots
}

func searchWithEverything(
	ctx context.Context,
	esBin, query string,
	extSet map[string]bool,
	cutoff time.Time,
	minBytes int64,
	limit int,
) ([]pcSearchResult, error) {
	esArgs := []string{"-n", strconv.Itoa(limit * 4), "-sort", "dm-descending"}
	q := strings.TrimSpace(query)
	if len(extSet) > 0 {
		exts := make([]string, 0, len(extSet))
		for e := range extSet {
			exts = append(exts, strings.TrimPrefix(e, "."))
		}
		q = strings.TrimSpace(q + " ext:" + strings.Join(exts, ";"))
	}
	if q != "" {
		esArgs = append(esArgs, q)
	}
	out, err := exec.CommandContext(ctx, esBin, esArgs...).Output()
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n")
	var results []pcSearchResult
	for _, line := range lines {
		p := strings.TrimSpace(line)
		if p == "" {
			continue
		}
		info, sErr := os.Stat(p)
		if sErr != nil || info.IsDir() {
			continue
		}
		if minBytes > 0 && info.Size() < minBytes {
			continue
		}
		if !cutoff.IsZero() && info.ModTime().Before(cutoff) {
			continue
		}
		results = append(results, pcSearchResult{
			Path:   p,
			SizeKB: float64(info.Size()) / 1024,
			ModAt:  info.ModTime().Format("2006-01-02 15:04"),
			modTs:  info.ModTime().Unix(),
		})
		if len(results) >= limit {
			break
		}
	}
	return results, nil
}

func searchDirsConcurrent(
	ctx context.Context,
	roots []string,
	query string,
	extSet map[string]bool,
	cutoff time.Time,
	minBytes int64,
	limit int,
) []pcSearchResult {
	qLower := strings.ToLower(strings.TrimSpace(query))
	var mu sync.Mutex
	var results []pcSearchResult
	var wg sync.WaitGroup

	for _, root := range roots {
		wg.Add(1)
		go func(base string) {
			defer wg.Done()
			_ = filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if err != nil {
					return nil
				}
				if d.IsDir() {
					low := strings.ToLower(d.Name())
					if low == ".git" || low == "node_modules" || low == "appdata" || low == "$recycle.bin" {
						return filepath.SkipDir
					}
					return nil
				}
				name := d.Name()
				if qLower != "" && !strings.Contains(strings.ToLower(name), qLower) {
					return nil
				}
				if len(extSet) > 0 && !extSet[strings.ToLower(filepath.Ext(name))] {
					return nil
				}
				info, iErr := d.Info()
				if iErr != nil {
					return nil
				}
				if minBytes > 0 && info.Size() < minBytes {
					return nil
				}
				if !cutoff.IsZero() && info.ModTime().Before(cutoff) {
					return nil
				}
				mu.Lock()
				results = append(results, pcSearchResult{
					Path:   p,
					SizeKB: float64(info.Size()) / 1024,
					ModAt:  info.ModTime().Format("2006-01-02 15:04"),
					modTs:  info.ModTime().Unix(),
				})
				mu.Unlock()
				return nil
			})
		}(root)
	}
	wg.Wait()

	sort.Slice(results, func(i, j int) bool { return results[i].modTs > results[j].modTs })
	if len(results) > limit {
		results = results[:limit]
	}
	return results
}
