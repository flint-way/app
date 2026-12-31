package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/flint-way/core/tool"
)

// PCHealthTool 提供电脑体检（CPU/内存/磁盘）、卡顿进程排查与大文件扫描能力。
type PCHealthTool struct{}

func (t *PCHealthTool) Metadata() tool.ToolMetadata {
	return tool.ToolMetadata{
		Category:    tool.CategoryRead,
		ReadOnly:    true,
		SideEffect:  false,
		DefaultTier: "L0_SAFE",
	}
}

func (t *PCHealthTool) Definition() tool.ToolDefinition {
	return tool.ToolDefinition{
		Name:        "pc_system_info",
		Description: "电脑体检工具（仅当用户明确问电脑状态/卡顿/磁盘时才调用，问候闲聊不要调用，同一参数不要重复调用）：查看本机 CPU/内存/磁盘空间状态、占用最高的进程，或扫描指定目录中的大文件。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"health", "top_processes", "large_files"},
					"description": "操作类型：health 系统体检，top_processes 高占用进程，large_files 大文件扫描",
				},
				"dir": map[string]any{
					"type":        "string",
					"description": "large_files 扫描目录（默认扫描用户 Downloads / Desktop / Documents）",
				},
				"min_size_mb": map[string]any{
					"type":        "integer",
					"description": "large_files 最小文件大小（MB，默认 100）",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": "返回条数上限（默认 10）",
				},
			},
			"required": []string{"action"},
		},
	}
}

func (t *PCHealthTool) Execute(ctx context.Context, argument string) (string, error) {
	var args struct {
		Action    string `json:"action"`
		Dir       string `json:"dir"`
		MinSizeMB int    `json:"min_size_mb"`
		Limit     int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(argument), &args); err != nil {
		return "", err
	}
	if args.Limit <= 0 {
		args.Limit = 10
	}
	switch args.Action {
	case "health":
		return runPCHealth(ctx)
	case "top_processes":
		return runTopProcesses(ctx, args.Limit)
	case "large_files":
		if args.MinSizeMB <= 0 {
			args.MinSizeMB = 100
		}
		return scanLargeFiles(ctx, args.Dir, int64(args.MinSizeMB)*1024*1024, args.Limit)
	default:
		return "", fmt.Errorf("未知 action: %s", args.Action)
	}
}

func runPS(ctx context.Context, script string) (string, error) {
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func runPCHealth(ctx context.Context) (string, error) {
	if runtime.GOOS != "windows" {
		out, err := exec.CommandContext(ctx, "df", "-h").CombinedOutput()
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("OS: %s/%s, CPUs: %d\n%s", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), string(out)), nil
	}
	ps := `
$os = Get-CimInstance Win32_OperatingSystem
$cpu = Get-CimInstance Win32_Processor | Select-Object -First 1
$totalMemGB = [math]::Round($os.TotalVisibleMemorySize / 1MB, 2)
$freeMemGB = [math]::Round($os.FreePhysicalMemory / 1MB, 2)
$usedPct = [math]::Round((($os.TotalVisibleMemorySize - $os.FreePhysicalMemory) / $os.TotalVisibleMemorySize) * 100, 1)
$uptime = (Get-Date) - $os.LastBootUpTime
$disks = Get-CimInstance Win32_LogicalDisk -Filter "DriveType=3" | ForEach-Object {
  $tot = [math]::Round($_.Size / 1GB, 1)
  $free = [math]::Round($_.FreeSpace / 1GB, 1)
  $freePct = if ($_.Size -gt 0) { [math]::Round(($_.FreeSpace / $_.Size) * 100, 1) } else { 0 }
  $warn = if ($freePct -lt 15) { " [空间不足预警]" } else { "" }
  "$($_.DeviceID) 可用 ${free}GB / 共 ${tot}GB (剩余 ${freePct}%)$warn"
}
[PSCustomObject]@{
  os = $os.Caption
  cpu = $cpu.Name.Trim()
  cpu_load_pct = $cpu.LoadPercentage
  mem_total_gb = $totalMemGB
  mem_free_gb = $freeMemGB
  mem_used_pct = $usedPct
  uptime_hours = [math]::Round($uptime.TotalHours, 1)
  disks = $disks
} | ConvertTo-Json -Compress
`
	out, err := runPS(ctx, ps)
	if err != nil {
		return "", fmt.Errorf("获取系统体检信息失败: %w (%s)", err, out)
	}
	return out, nil
}

func runTopProcesses(ctx context.Context, limit int) (string, error) {
	if runtime.GOOS != "windows" {
		out, err := exec.CommandContext(ctx, "ps", "-eo", "pid,comm,%mem,%cpu", "--sort=-%mem").CombinedOutput()
		if err != nil {
			return "", err
		}
		lines := strings.Split(string(out), "\n")
		if len(lines) > limit+1 {
			lines = lines[:limit+1]
		}
		return strings.Join(lines, "\n"), nil
	}
	ps := fmt.Sprintf(`Get-Process | Sort-Object WorkingSet64 -Descending | Select-Object -First %d Name, Id, @{N='MemMB';E={[math]::Round($_.WorkingSet64/1MB,1)}}, @{N='CPU_Sec';E={[math]::Round($_.CPU,1)}} | ConvertTo-Json -Compress`, limit)
	out, err := runPS(ctx, ps)
	if err != nil {
		return "", fmt.Errorf("查询进程失败: %w (%s)", err, out)
	}
	return out, nil
}

type largeFileEntry struct {
	Path   string  `json:"path"`
	SizeMB float64 `json:"size_mb"`
	ModAt  string  `json:"mod_at"`
}

func defaultUserScanDirs() []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	var dirs []string
	for _, sub := range []string{"Downloads", "Desktop", "Documents"} {
		p := filepath.Join(home, sub)
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			dirs = append(dirs, p)
		}
	}
	return dirs
}

func scanLargeFiles(ctx context.Context, rawDir string, minBytes int64, limit int) (string, error) {
	var dirs []string
	if strings.TrimSpace(rawDir) != "" {
		dirs = []string{expandHomePath(rawDir)}
	} else {
		dirs = defaultUserScanDirs()
	}
	if len(dirs) == 0 {
		return "未找到可扫描的用户目录", nil
	}

	var mu sync.Mutex
	var found []largeFileEntry
	var wg sync.WaitGroup

	for _, root := range dirs {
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
					if low == ".git" || low == "node_modules" || low == "$recycle.bin" {
						return filepath.SkipDir
					}
					return nil
				}
				info, iErr := d.Info()
				if iErr != nil || info.Size() < minBytes {
					return nil
				}
				mu.Lock()
				found = append(found, largeFileEntry{
					Path:   p,
					SizeMB: float64(info.Size()) / (1024 * 1024),
					ModAt:  info.ModTime().Format("2006-01-02 15:04"),
				})
				mu.Unlock()
				return nil
			})
		}(root)
	}
	wg.Wait()

	sort.Slice(found, func(i, j int) bool { return found[i].SizeMB > found[j].SizeMB })
	if len(found) > limit {
		found = found[:limit]
	}
	b, _ := json.MarshalIndent(map[string]any{"count": len(found), "files": found}, "", "  ")
	return string(b), nil
}

func expandHomePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}
