package server

// 事件触发：文件变化（轮询快照 + 防抖）/ 剪贴板变化（类型过滤）/
// 应用启动。触发后统一走 runAutomationTask（免打扰门控 + 冷却 +
// 铃铛/桌宠/proactive 门控投递）。
//
// 平台说明：文件 watch 用目录快照轮询而非 fsnotify，Win/Mac 行为一致、
// 无新依赖，代价是秒级延迟（默认 5s 轮询 + 任务防抖）；剪贴板依赖既有
// watcher 的宿主读函数（桌面端注入），web 模式无宿主时不触发。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// fileSnapshot 目录一层快照：文件名 -> size/mtime 指纹。
type fileSnapshot map[string]string

func snapshotDir(dir string) fileSnapshot {
	snap := fileSnapshot{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return snap
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue // 隐藏文件/临时文件不触发
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		snap[e.Name()] = fmt.Sprintf("%d/%d/%v", info.Size(), info.ModTime().UnixNano(), e.IsDir())
	}
	return snap
}

// diffSnapshots 返回新增/修改/删除的文件名（排序、封顶）。
func diffSnapshots(old, cur fileSnapshot) []string {
	var changed []string
	for name, fp := range cur {
		if oldFp, ok := old[name]; !ok {
			changed = append(changed, "新增 "+name)
		} else if oldFp != fp {
			changed = append(changed, "修改 "+name)
		}
	}
	for name := range old {
		if _, ok := cur[name]; !ok {
			changed = append(changed, "删除 "+name)
		}
	}
	sort.Strings(changed)
	if len(changed) > 20 {
		changed = append(changed[:20], fmt.Sprintf("…等共 %d 处变化", len(changed)))
	}
	return changed
}

// debouncer 文件变化防抖：变化持续到来时只累积，静默满 quiet 后触发一次。
type debouncer struct {
	quiet   time.Duration
	pending []string
	lastAt  time.Time
}

func (d *debouncer) feed(changes []string, now time.Time) {
	if len(changes) == 0 {
		return
	}
	seen := map[string]bool{}
	for _, c := range d.pending {
		seen[c] = true
	}
	for _, c := range changes {
		if !seen[c] {
			d.pending = append(d.pending, c)
		}
	}
	d.lastAt = now
}

// due 静默期满则返回累积变化并清空。
func (d *debouncer) due(now time.Time) ([]string, bool) {
	if len(d.pending) == 0 || now.Sub(d.lastAt) < d.quiet {
		return nil, false
	}
	out := d.pending
	d.pending = nil
	return out, true
}

type fileWatcherState struct {
	dir      string
	baseline fileSnapshot
	debounce *debouncer
	primed   bool // 首轮只建基线不触发
}

// pollFileWatchers 一轮轮询（单测可直接调用，now 注入）。
func (s *Server) pollFileWatchers(now time.Time) {
	st := s.automation()
	st.mu.Lock()
	s.loadAutomationTasksLocked(st)
	var tasks []AutomationTask
	for _, t := range st.tasks {
		if t.Kind == "file" && t.Enabled {
			tasks = append(tasks, t)
		}
	}
	st.mu.Unlock()

	for _, t := range tasks {
		quiet := time.Duration(t.DebounceSec) * time.Second
		if quiet <= 0 {
			quiet = 10 * time.Second
		}
		st.mu.Lock()
		ws := st.watchers[t.ID]
		if ws == nil || ws.dir != t.WatchDir {
			ws = &fileWatcherState{dir: t.WatchDir, debounce: &debouncer{quiet: quiet}}
			st.watchers[t.ID] = ws
		}
		ws.debounce.quiet = quiet
		st.mu.Unlock()

		cur := snapshotDir(t.WatchDir)
		st.mu.Lock()
		if !ws.primed {
			ws.baseline, ws.primed = cur, true
			st.mu.Unlock()
			continue
		}
		changes := diffSnapshots(ws.baseline, cur)
		ws.baseline = cur
		ws.debounce.feed(changes, now)
		due, fire := ws.debounce.due(now)
		st.mu.Unlock()
		if fire {
			ctx := fmt.Sprintf("目录 %s 发生变化：\n%s", t.WatchDir, strings.Join(due, "\n"))
			s.runAutomationTaskAsync(t, "file", ctx)
		}
	}
}

func (s *Server) fileWatchLoop(ctx context.Context) {
	interval := 5 * time.Second
	if s.automationPollOverride > 0 {
		interval = s.automationPollOverride
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.pollFileWatchers(now)
		}
	}
}

// classifyClipboardAutomationKind 在既有分类上补 code 识别（供类型过滤）。
func classifyClipboardAutomationKind(text string) string {
	kind, _ := ClassifyClipboardText(text)
	if kind != "text" {
		return kind
	}
	low := strings.ToLower(text)
	codeHints := []string{"func ", "function ", "def ", "class ", "import ", "package ", "#include", "const ", "let ", "var ", "=>", "public static", "fn "}
	hits := 0
	for _, h := range codeHints {
		if strings.Contains(low, h) {
			hits++
		}
	}
	if hits >= 2 || (hits >= 1 && strings.Contains(text, "{") && strings.Contains(text, "}")) {
		return "code"
	}
	return kind
}

// onClipboardAutomation 剪贴板新内容钩子（ProcessClipboardTextWithSource
// 入库后调用；敏感内容已在上游过滤）。类型命中 + 内容去重后触发任务。
func (s *Server) onClipboardAutomation(entry ClipboardEntry) {
	kind := classifyClipboardAutomationKind(entry.Text)
	sum := sha256.Sum256([]byte(entry.Text))
	hash := hex.EncodeToString(sum[:8])

	st := s.automation()
	st.mu.Lock()
	s.loadAutomationTasksLocked(st)
	if st.lastClipHash == hash {
		st.mu.Unlock()
		return
	}
	st.lastClipHash = hash
	var matched []AutomationTask
	for _, t := range st.tasks {
		if t.Kind != "clipboard" || !t.Enabled {
			continue
		}
		if len(t.ClipboardKinds) == 0 {
			matched = append(matched, t)
			continue
		}
		for _, k := range t.ClipboardKinds {
			if k == kind {
				matched = append(matched, t)
				break
			}
		}
	}
	st.mu.Unlock()

	for _, t := range matched {
		s.runAutomationTaskAsync(t, "clipboard", truncateRunes(entry.Text, 4000))
	}
}

// fireAppStartTasks 应用启动触发（startAutomation 延迟后调用一次）。
func (s *Server) fireAppStartTasks() {
	st := s.automation()
	st.mu.Lock()
	s.loadAutomationTasksLocked(st)
	var tasks []AutomationTask
	for _, t := range st.tasks {
		if t.Kind == "app_start" && t.Enabled {
			tasks = append(tasks, t)
		}
	}
	st.mu.Unlock()
	for _, t := range tasks {
		s.runAutomationTaskAsync(t, "app_start", "应用刚启动。")
	}
}

// downloadsDigest 下载文件夹整理建议（direct，无需模型）：按既有归档
// 分类统计顶层文件，只给建议不移动。目录不存在时明示降级。
func downloadsDigest(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("下载目录不可读（%s）：%w", dir, err)
	}
	cats := DefaultArchiveCategories()
	type agg struct {
		count int
		bytes int64
		names []string
	}
	byCat := map[string]*agg{}
	var total int
	var totalBytes int64
	var stale []string
	now := time.Now()
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		total++
		totalBytes += info.Size()
		cat := cats[strings.ToLower(filepath.Ext(e.Name()))]
		if cat == "" {
			cat = "其他"
		}
		a := byCat[cat]
		if a == nil {
			a = &agg{}
			byCat[cat] = a
		}
		a.count++
		a.bytes += info.Size()
		if len(a.names) < 3 {
			a.names = append(a.names, e.Name())
		}
		if now.Sub(info.ModTime()) > 90*24*time.Hour && len(stale) < 5 {
			stale = append(stale, e.Name())
		}
	}
	if total == 0 {
		return fmt.Sprintf("下载文件夹（%s）很干净，没有待整理文件。", dir), nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "下载文件夹整理建议（%s，共 %d 个文件，%s）：\n", dir, total, humanBytes(totalBytes))
	names := make([]string, 0, len(byCat))
	for n := range byCat {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool { return byCat[names[i]].count > byCat[names[j]].count })
	for _, n := range names {
		a := byCat[n]
		fmt.Fprintf(&b, "· %s %d 个（%s），如 %s → 建议归档到「%s」子目录\n",
			n, a.count, humanBytes(a.bytes), strings.Join(a.names, "、"), n)
	}
	if len(stale) > 0 {
		fmt.Fprintf(&b, "· 超过 90 天未动：%s，可考虑删除或归档。\n", strings.Join(stale, "、"))
	}
	b.WriteString("（仅建议，未移动任何文件；可在自动化页用归档规则一键执行。）")
	return b.String(), nil
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
