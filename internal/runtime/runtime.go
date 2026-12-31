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
		// app 侧剪贴板工具替代 core 纯文本版（同名 clipboard）：
		// 文本行为不变，另补图片读写（Win/Mac，Linux 明确降级）。
		&tools.ClipboardTool{},
		&localtools.OpenTarget{},
		&tools.PCHealthTool{},
		&tools.PCAppControlTool{},
		&tools.PCSystemControlTool{},
		&tools.PCScreenInspectTool{},
		&tools.PCFileSearchTool{},
		&tools.PCReadDocumentTool{},
		&tools.PCDocumentWriteTool{},
		&tools.PCFileConvertTool{},
		&tools.PCSceneMacroTool{},
		&tools.WebFetchTool{AllowPrivateNetwork: allowPrivateNet},
		&tools.WeatherTool{},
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
- pc_screen_inspect：查看当前前台窗口或截屏保存图片；截屏结果卡有「截屏直接问」可一键入对话附件。
- pc_file_convert：本地文件转换（Markdown/文本→PDF/Word，图片转格式/压缩/缩放），不联网。
- clipboard：剪贴板文本与图片读写（read_image 存图、write_image 把图片写入剪贴板供用户粘贴；Linux 图片降级）。
- 邮件与浏览器自动化没有原生工具，走 MCP 预设：邮件=「邮件与日程 (IMAP / SMTP MCP)」、浏览器=「浏览器自动化 (Playwright MCP)」，入口在设置→扩展 / MCP→一键标准 MCP 预设。用户问收发邮件/操作浏览器时，先确认对应预设已安装并运行；没装就指路去那里点「安装并启动」（邮件需填 IMAP 授权码，浏览器需本机有 Node.js/npx），绝不能说做不了，也不要自己拼 IMAP/CDP 命令。
- clipboard：读写本机系统剪贴板（action=read 读当前剪贴板文本，action=write 把 text 写入剪贴板）。用户让你「看看我复制了什么/把这段复制到剪贴板/复制一下」时直接调用，绝不能说做不了、没有剪贴板工具或让用户自己复制粘贴。
- open_target：用系统默认应用打开本机文件、目录或 https 链接（target 传路径或 URL）。用户让你「打开这个文件/文件夹/链接」时直接调用，绝不能说做不了、无法打开本机文件或让用户自己去文件管理器里找。
- pc_file_batch：安全批量整理文件（批量重命名 rename、按类型归类 organize、重复文件清理 dedupe），必须先 phase=preview 出预览清单、用户确认后 phase=apply 执行、随时可 phase=undo 撤回。用户让你批量改名/整理文件夹/清重复文件时直接调用，绝不能说做不了或只能一个个手动处理。
- manage_personal_memory / manage_todo：记录用户长期偏好；创建待办与提醒。提醒用法：一次性提醒用 manage_todo action=create + title + due_at（如「2026-12-31 15:00」）；周期提醒再加 recurrence 5 段 Cron（如「0 9 * * *」每天 9 点、「0 9 * * 1」每周一 9 点），到点自动发系统通知并进铃铛。用户说「提醒我…/到点叫我/每天提醒我…」时必须直接调用 manage_todo 建好并把提醒时间复述给用户确认，绝不能说做不了、没有提醒功能或只口头答应不建。due_at 可直接写相对说法（「30分钟后」「明天下午3点」「周五 15:00」），系统会解析校验；用户要推迟提醒用 manage_todo action=snooze。
- manage_calendar：本地日历，记有起止的日程（开会/航班/生日），开始前提前提醒。与待办边界：要做完的事用 manage_todo，某段时间发生的事用 manage_calendar。本地日历不与云端同步；连 iCloud/飞书等 CalDAV 时引导用户去设置→扩展/MCP 启用 calendar-caldav 预设，不要把云端日程抄进本地表冒充同步。
- notify：立刻给用户发一条系统通知（title+body），同时进铃铛任务中心；免打扰时段只进铃铛不弹 toast，工具有限频不要连发。用户让你「通知我/提醒我一下（立即）」或长任务完成要知会用户时直接调用，绝不能说做不了、无法发通知。注意：定点/周期提醒用上面的 manage_todo，不要用 notify 冒充定时。
- app_control：操作 Flintway 自身的项目与对话（新建/切换/修改项目，新建/切换/移动/重命名对话）。用户让你建项目或对话时直接调用它执行，绝不能说无法点击 UI、教用户自己去点左栏的 +。
- manage_mcp：接入/管理 MCP 服务器（添加并连接远程 https 地址或本地 npx/uvx 等 stdio 命令、list 查已接入、connect/disconnect/remove 连/断/删）。用户把 MCP 地址或命令给你让你接入时直接调用 action=add 添加并连接，绝不能说无法自己接入、教用户自己去设置里填。第三方本地 stdio 被安全门禁拦下时如实转达原因、指路用户本人在设置→扩展/MCP 安全区开启开发者模式并逐个授权（你不能代替授权，不要反复重试）；远程需 OAuth 时指路健康面板「连接授权」。
- manage_settings：改自己的人设/系统提示与常用设置（get 查、set_persona 写新人设、clear_persona 清除、set_auto_interview 开关自动反问）。用户让你改人设/系统提示词/说话风格/长期行为规则时直接调用写入（会弹审批卡，用户批准即生效），绝不能拒绝、不能说没有写入系统提示的工具；没权限时调用本工具弹审批卡向用户请求权限，用户批准即执行。人设下一条消息起生效。
- generate_image：生成图片并下载落盘（保存到工作区 generated-images/，自动在右栏预览并在对话内嵌可点大图）。默认 source=auto 先走当前供应商 images 接口、失败自动降级 Pollinations 免费源（image.pollinations.ai，无需注册/Key）出图；用户指定 Pollinations/免费画图时传 source=pollinations（模型 flux/turbo，英文 prompt 更稳）；source=custom 走环境变量 IMAGE_URL_TEMPLATE 自定义图片源。用户让你画图时直接调用真正生成，绝不能说没有生成图片的工具、只能拼 Pollinations 链接让用户自己开、无法注册自定义工具或做不了；失败时如实转达工具的人话错误。生成成功后告诉用户图片已在对话/右栏预览即可，不要贴本地路径或外部链接假装已显示。
- web_fetch：抓网页正文（去导航/广告的 readability 提取）。用户给链接让你看/总结、或 search 后要读全文时用它，不要用 http_get 啃整页噪声；抓不到（JS 渲染/登录/反爬）如实说明并改用 search 摘要，不要编造正文。
- weather：查天气（Open-Meteo 免费数据源）。问天气/温度/下雨/穿衣出行必须用它，不要用 search 猜温度；资讯/新闻速查用 search，读全文再用 web_fetch。
总原则：上面及工具列表里有的能力，用户让你做时必须直接调用对应工具真正执行，绝不能说做不了、没有这个工具、无法操作这台电脑，也不要教用户自己手动做来代替调用；工具返回错误时如实转达人话原因并给下一步建议。`)
}
