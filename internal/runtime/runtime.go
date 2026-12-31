package runtime

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/flint-way/app/internal/capability"
	"github.com/flint-way/app/internal/tools"
	agent2 "github.com/flint-way/core/agent"
	"github.com/flint-way/core/localtools"
	"github.com/flint-way/core/tool"

	"github.com/charmbracelet/log"
	"github.com/joho/godotenv"
)

type Options struct {
	WorkDir          string
	EnableMemory     bool
	EnableRAG        bool
	EnableMultiAgent bool
	EnableMCP        bool
	AllowShell       bool
	UnrestrictedFS   bool
}

func DefaultOptions() Options {
	return Options{
		EnableMemory:     true,
		EnableRAG:        false,
		EnableMultiAgent: true,
		EnableMCP:        true,
		AllowShell:       true,
		UnrestrictedFS:   false,
	}
}

func parseEnvIntDefault(key string, def int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

// NewAgent 构造 agent 并返回 app 侧后台任务管理器（进程树清理与
// 任务表回收见 tools.BackgroundTasks；调用方须交给 server 关闭）。
func NewAgent(ctx context.Context, opts Options) (*agent2.Agent, *tools.BackgroundTasks, error) {
	_ = godotenv.Load()

	ag := agent2.NewAgent()
	ag.Profile = "desktop"
	if v := parseEnvIntDefault("SUBAGENT_MAX_CONCURRENT", 4); v > 0 {
		ag.SubAgentConcurrent = v
	}
	if v := parseEnvIntDefault("SUBAGENT_MAX_DEPTH", 2); v >= 0 {
		ag.SubAgentMaxDepth = v
	}
	allowPrivateNet := strings.TrimSpace(os.Getenv("HTTP_ALLOW_PRIVATE_NETWORK")) == "1"
	if err := ag.EnableModelStore(""); err != nil {
		log.Warn("模型持久化配置加载失败，将仅使用环境变量模型配置", "err", err)
	}
	if opts.WorkDir != "" {
		ag.WorkDir = opts.WorkDir
	}
	applySystemPrompt(ag, ag.WorkDir)

	toolsCfg := LoadToolsConfig(ag.WorkDir, os.Getenv("TOOLS_CONFIG"))
	if opts.EnableMemory {
		if err := ag.EnableMemorySupport(""); err != nil {
			log.Warn("记忆功能初始化失败，将以无记忆模式运行", "err", err)
		}
	}
	if opts.EnableRAG || strings.TrimSpace(os.Getenv("ENABLE_RAG")) == "1" {
		go func() {
			ragCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			if err := ag.EnableRAGSupport(ragCtx, ""); err != nil {
				log.Warn("RAG 后台异步初始化失败，将以无知识库模式运行", "err", err)
			}
		}()
	}
	if opts.EnableMCP {
		if cmd := os.Getenv("MCP_COMMAND"); cmd != "" {
			args := strings.Fields(os.Getenv("MCP_ARGS"))
			if err := ag.EnableMCP(cmd, args...); err != nil {
				log.Warn("MCP 接入失败，将以无 MCP 工具模式运行", "err", err)
			}
		}
		if cfgs := agent2.LoadMCPConfigs(ag.WorkDir); len(cfgs) > 0 {
			ag.EnableMCPServers(cfgs)
		}
	}

	sandbox := localtools.NewFileSandbox(ag.WorkDir)
	sandbox.Unrestricted = opts.UnrestrictedFS
	ag.UndoLastFileChange = sandbox.History.UndoLast
	ag.FileHistoryMark = sandbox.History.Mark
	ag.FileHistoryUndoTo = sandbox.History.UndoTo

	ag.ReloadVerifier = func() bool {
		cfg := agent2.LoadVerifyConfig(ag.WorkDir)
		if cfg == nil {
			ag.Verifier = nil
			return false
		}
		ag.Verifier = &agent2.CommandVerifier{Config: *cfg}
		return true
	}
	ag.ReloadVerifier()

	runCmd := localtools.NewRunCommand(ag.WorkDir)
	runCmd.AllowShell = opts.AllowShell
	runCmd.Unrestricted = sandbox.Unrestricted

	gitInspect := &localtools.GitInspect{WorkDir: ag.WorkDir}
	sysInspect := &localtools.SysInspect{WorkDir: ag.WorkDir}

	ag.ChangeWorkDir = func(dir string) (string, error) {
		target := strings.TrimSpace(dir)
		if target == "" {
			return "", fmt.Errorf("目录不能为空")
		}
		if target == "~" || strings.HasPrefix(target, "~/") || strings.HasPrefix(target, `~\`) {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				if target == "~" {
					target = home
				} else {
					target = filepath.Join(home, target[2:])
				}
			}
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(ag.WorkDir, target)
		}
		abs, err := filepath.Abs(target)
		if err != nil {
			return "", err
		}
		info, err := os.Stat(abs)
		if err != nil || !info.IsDir() {
			return "", fmt.Errorf("目标不是有效目录: %s", abs)
		}
		ag.WorkDir = abs
		sandbox.WorkDir = abs
		runCmd.WorkDir = abs
		gitInspect.WorkDir = abs
		sysInspect.WorkDir = abs
		applySystemPrompt(ag, abs)
		ag.EnableExperiences("", abs)
		ag.EnableSkills()
		if ag.ReloadVerifier != nil {
			ag.ReloadVerifier()
		}
		if ag.ToolCache != nil {
			ag.ToolCache.InvalidateAll("chdir")
		}
		return abs, nil
	}

	standardTools := []tool.Tool{
		&localtools.Time{},
		&localtools.ListDir{FileSandbox: sandbox},
		&localtools.ReadFile{FileSandbox: sandbox},
		&localtools.WriteFile{FileSandbox: sandbox},
		&localtools.EditFile{FileSandbox: sandbox},
		&localtools.MultiEdit{FileSandbox: sandbox},
		&localtools.MoveFile{FileSandbox: sandbox},
		&localtools.CopyFile{FileSandbox: sandbox},
		&localtools.DeleteFile{FileSandbox: sandbox},
		&localtools.Mkdir{FileSandbox: sandbox},
		&localtools.FileInfo{FileSandbox: sandbox},
		&localtools.GrepSearch{FileSandbox: sandbox},
		&localtools.FindFiles{FileSandbox: sandbox},
		gitInspect,
		agent2.NewUpdateStepsTool(ag),
		agent2.NewTodoWriteTool(ag),
		agent2.NewExitPlanModeTool(ag),
		agent2.NewAskUserTool(ag),
		&localtools.HttpClient{AllowPrivateNetwork: allowPrivateNet},
		&localtools.HttpRequest{AllowPrivateNetwork: allowPrivateNet},
		&localtools.Search{},
		runCmd,
		sysInspect,
		&localtools.Clipboard{},
		&localtools.OpenTarget{},
		&tools.PCHealthTool{},
		&tools.PCAppControlTool{},
		&tools.PCSystemControlTool{},
		&tools.PCScreenInspectTool{},
		&tools.PCFileSearchTool{},
		&tools.PCReadDocumentTool{},
		&tools.PCDocumentWriteTool{},
		&tools.PCSceneMacroTool{},
	}
	// 后台任务用 app 侧管理器替代 core 工具：Windows Job Object /
	// Unix 进程组整树清理 + 终态任务表回收（core 版 Windows 只杀
	// 根进程、任务表无界）。工具名/schema 与 core 一致。
	bgTasks := tools.NewBackgroundTasks()
	if runCmd.AllowShell {
		standardTools = append(standardTools,
			&tools.RunBackgroundTaskTool{Tasks: bgTasks, WorkDir: func() string { return ag.WorkDir }},
			&tools.ManageTaskTool{Tasks: bgTasks},
		)
	}
	for _, t := range standardTools {
		if toolsCfg.IsDisabled(t.Definition().Name) {
			continue
		}
		_ = ag.Register(t)
	}
	if toolsCfg.Risky != nil {
		ag.SetRiskyTools(*toolsCfg.Risky)
	}
	if opts.EnableMultiAgent {
		_ = ag.EnableMultiAgent()
	}
	ag.EnableSkills()
	ag.EnableExperiences("", ag.WorkDir)
	ag.EnableModelFailover(60 * time.Second)
	ag.EnableOTLPFromEnv()
	ag.Hooks = agent2.NewHookEngine(ag.WorkDir, agent2.LoadHooksConfig(ag.WorkDir))
	return ag, bgTasks, nil
}

// applySystemPrompt 组装系统提示：默认桌面提示，或用户 SYSTEM_PROMPT
// 覆盖；两条路径都经 capability.Ensure 注入能力清单（稳定前缀），
// 保证 agent 始终知道 app 有哪些功能、入口在哪。
func applySystemPrompt(ag *agent2.Agent, workDir string) {
	if os.Getenv("SYSTEM_PROMPT") == "" {
		_ = ag.SetSystemPrompt(composeDesktopPrompt(workDir))
		return
	}
	_ = ag.SetSystemPrompt(capability.Ensure(ag.SystemPrompt))
}

func composeDesktopPrompt(workDir string) string {
	return capability.Ensure(agent2.ComposeSystemPrompt(workDir) + `

【个人电脑助理能力说明】
你是用户的贴身个人电脑全能助理（而不仅是代码助手）。问候、闲聊和简单问题直接简短回答，不要调用工具、不要先体检/巡检电脑。当用户询问电脑状态、找文件、看文档、开关软件或调节系统时，请优先使用专属工具：
- pc_system_info：电脑体检（CPU/内存/磁盘）、高占用进程排查、大文件扫描。
- pc_file_search：全盘极速找文件（优先 Everything，自动回退并发目录扫描）。
- pc_read_document：原生读取 Word (.docx)、Excel (.xlsx)、PPT (.pptx)、PDF 与本地文本。
- pc_app_control / pc_system_control / pc_scene_macro：开关或切换软件、音量/锁屏/关机/打开网页、执行「上班/专注/下班」场景模式。
- pc_screen_inspect：查看当前前台窗口或截屏保存图片。
- manage_personal_memory / manage_todo：记录用户长期偏好、创建待办与绑定 Cron 定时提醒。`)
}
