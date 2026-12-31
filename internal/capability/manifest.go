// Package capability 是 Flintway app 能力清单（capability manifest）的
// 单一事实源：app 全部功能、入口位置与使用说明只在这里维护一份。
//
// 消费方：
//   - 系统提示稳定前缀：runtime.composeDesktopPrompt / server 启动时经
//     Ensure 注入 Prompt() 生成的清单（稳定文本，保 Prompt Cache）；
//     开关的当前状态是动态信息，不进清单，走尾注 StateNote。
//   - 前端说明：GET /api/capabilities 返回同一份清单（见
//     internal/server/handlers_capabilities.go），设置页「这是什么」类
//     说明应复用该接口，不要在前端再抄一份功能列表。
//
// 防脱节：每条 Capability 带 Anchor（前端源码中必须存在的入口标识），
// manifest_test.go 断言每个 Anchor 都能在 frontend/src 里找到；入口
// 改名/删除时测试会失败，提醒同步更新本清单。新增功能时请在此加一条。
package capability

import "strings"

// PromptMarker 标记系统提示中已注入清单，Ensure 靠它幂等。
const PromptMarker = "[flintway:capability-manifest v1]"

// Capability 一条功能：名称、入口位置、使用说明。
type Capability struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`
	// Entry 入口位置（用户在哪里点到它）。
	Entry string `json:"entry"`
	// Usage 怎么用 / 是干什么的，一句话。
	Usage string `json:"usage"`
	// Anchor 前端源码中对应的入口标识（组件名/标签 id/文案），
	// 仅供防脱节测试断言，不下发前端。
	Anchor string `json:"-"`
}

// Manifest 全部功能清单。顺序即系统提示中的展示顺序，按分类分组。
var Manifest = []Capability{
	// ---- 日常入口 ----
	{ID: "today", Name: "今天主页", Category: "日常入口", Anchor: "TodayHome",
		Entry: "左栏顶部「今天」",
		Usage: "一屏看待办、提醒与主动消息、正在运行的任务；可设为打开 app 时的默认页"},
	{ID: "projects", Name: "项目", Category: "日常入口", Anchor: "新建项目",
		Entry: "左栏上半区「项目」旁的 +；或直接在对话里让助理建（app_control 工具）",
		Usage: "把一件事（旅行、装修、季度汇报）建成项目，相关对话收拢在它下面；可绑本地文件夹（助理默认在里面干活）也可不绑，可写项目专属说明。用户让助理新建/切换/修改项目时，助理必须用 app_control 工具直接执行，绝不能说无法点击 UI、教用户自己点 +"},
	{ID: "conversations", Name: "对话", Category: "日常入口", Anchor: "新建对话",
		Entry: "左栏下半区「对话」旁的 +，或项目行上的 +；或直接在对话里让助理建/切（app_control 工具）",
		Usage: "新建/切换对话；对话可置顶、重命名、归档、移入/移出项目。用户让助理新建/切换/移动/重命名对话时，助理必须用 app_control 工具直接执行（新建/切换在本轮回复结束后自动生效），绝不能说做不了"},
	{ID: "reminders", Name: "待办与到点提醒", Category: "日常入口", Anchor: "TodayHome",
		Entry: "左栏顶部「今天」主页的待办区；或直接在对话里说「30分钟后提醒我…」",
		Usage: "待办=要做完的事，可带提醒时间（相对说法如 30分钟后/明天下午3点/周五 15:00）或周期（每天9点）；到点系统通知+铃铛+桌宠气泡三投递（免打扰时只进铃铛不丢）；可稍后提醒（snooze，默认推迟30分钟）、勾完成。用户说提醒我时必须用 manage_todo 真建并复述时间，绝不能只口头答应"},
	{ID: "calendar", Name: "本地日历", Category: "日常入口", Anchor: "今日日程",
		Entry: "「今天」主页的今日日程区；或直接在对话里说「明天下午3点开会，提前15分钟提醒我」",
		Usage: "日历=某段时间发生的日程（开会/航班/生日），有起止可有地点，开始前提前提醒（默认15分钟，可设不提醒），支持每天/每周/每月重复。与待办边界：要做完的事用待办，发生的事用日历。本地日历100%本地、不与云端同步；连 iCloud/飞书/Nextcloud 等 CalDAV 去设置→扩展/MCP 启用「个人日历同步 (CalDAV / ICS MCP)」预设，两边互不镜像"},
	{ID: "bell", Name: "铃铛任务中心", Category: "日常入口", Anchor: "BellMenu",
		Entry: "标题栏右侧铃铛图标",
		Usage: "运行中任务与完成提醒、主动消息的统一入口；有源提醒点击跳回对应对话，无源全局提醒只进铃铛、点「分析一下」才新开对话，不会插进当前对话"},
	{ID: "quick-ask", Name: "全局速问", Category: "日常入口", Anchor: "QuickBar",
		Entry: "任意界面按 Alt+Space（可在设置→快捷键改，改完重启生效）",
		Usage: "呼出悬浮速问条直接提问或拖入文件；Alt+Shift+V 打开剪贴板历史"},
	{ID: "command-palette", Name: "命令面板", Category: "日常入口", Anchor: "CommandPalette",
		Entry: "Ctrl+Shift+P（可在设置→快捷键改）",
		Usage: "搜索并直达各功能入口（右栏标签、设置分类、权限切换等）"},
	{ID: "pet", Name: "桌宠（余烬球）", Category: "日常入口", Anchor: "DesktopPet",
		Entry: "设置→桌宠里召唤/休息；桌面上透明置顶的小球",
		Usage: "随思考、干活、等审批切换火焰状态；任务完成/主动消息冒气泡，点气泡或球跳回对应对话；可拖动、右键菜单关气泡"},

	// ---- 对话与做事 ----
	{ID: "chat-tools", Name: "对话做事（工具能力）", Category: "对话与做事", Anchor: "ComposerDock",
		Entry: "中栏对话输入区直接说",
		Usage: "能读写文件、跑命令、查资料、上网搜索、操作电脑（开关软件、体检、找文件、读 Word/Excel/PPT/PDF、截屏等）；输入区可加附件、导入剪贴板、截屏提问，@ 引用文件、/ 唤出指令，底部可切换模型与权限模式"},
	{ID: "image-gen", Name: "生成图片", Category: "对话与做事", Anchor: "ComposerDock",
		Entry: "中栏对话里直接说「画一张…」（generate_image 工具）",
		Usage: "多图片源生成图片并下载保存到工作区 generated-images/，生成后自动打开右栏「预览」看图、对话内也内嵌缩略图可点开大图（不是只拼链接让用户自己开）。默认 source=auto：先走当前模型供应商的 OpenAI 兼容 images 接口，供应商不支持时自动降级 Pollinations 免费源（image.pollinations.ai，无需注册/API Key）下载出图；用户指定 Pollinations/免费源时用 source=pollinations（模型 flux/turbo，免费源有频率限制）；还支持 source=custom 自定义图片源（环境变量 IMAGE_URL_TEMPLATE 模板）。用户让助理画图时必须调用 generate_image 真正生成，绝不能说没有生成图片的工具、只能拼链接、注册不了自定义工具或做不了；失败时如实转达工具的人话错误"},
	{ID: "clipboard", Name: "剪贴板读写", Category: "对话与做事", Anchor: "ClipboardPane",
		Entry: "中栏对话里直接说「看看我复制了什么」「把这段复制到剪贴板」（clipboard 工具）；历史记录在设置→高级→剪贴板历史、Alt+Shift+V 速开",
		Usage: "clipboard action=read/write 读写剪贴板文本，read_image 把剪贴板图片存为 PNG 文件、write_image 把本地图片写入剪贴板供粘贴（Windows/macOS，Linux 图片明确降级）。用户让助理读/写剪贴板时必须直接调用，绝不能说做不了、没有剪贴板工具或让用户自己复制粘贴"},
	{ID: "open-target", Name: "打开文件/目录/链接", Category: "对话与做事", Anchor: "open_target",
		Entry: "中栏对话里直接说「打开这个文件/文件夹/链接」（open_target 工具）",
		Usage: "用系统默认应用打开本机文件、目录或 https 链接。用户让助理打开时必须直接调用 open_target，绝不能说做不了、无法打开本机文件或让用户自己去文件管理器里找"},
	{ID: "todo-reminder", Name: "待办与提醒", Category: "对话与做事", Anchor: "manage_todo",
		Entry: "中栏对话里直接说「提醒我明天下午3点开会」「每天9点提醒我吃药」（manage_todo 工具）；待办在「今天」主页与感知与记忆里看",
		Usage: "manage_todo action=create 建待办：一次性提醒填 title+due_at（如 2026-12-31 15:00），周期提醒再填 recurrence 5 段 Cron（如 0 9 * * * 每天9点），到点发系统通知并进铃铛；list 查、toggle 完成。用户让助理提醒时必须直接调用建好并复述提醒时间确认，绝不能说做不了、没有提醒功能或只口头答应"},
	{ID: "file-batch", Name: "批量整理文件", Category: "对话与做事", Anchor: "pc_file_batch",
		Entry: "中栏对话里直接说「把下载文件夹按类型整理一下」「批量重命名这些照片」（pc_file_batch 工具）",
		Usage: "批量重命名/按类型归类/重复文件清理：先 preview 出预览清单、确认后 apply 执行、随时 undo 一键撤回。用户让助理批量整理时必须直接调用 pc_file_batch，绝不能说做不了或只能一个个手动处理"},
	{ID: "notify", Name: "发送通知", Category: "对话与做事", Anchor: "发送通知",
		Entry: "中栏对话里直接说「通知我一下…」（notify 工具）；通知同时进标题栏铃铛",
		Usage: "立刻发一条系统通知（title+body）并进铃铛任务中心，免打扰时段只进铃铛不弹 toast，有限频不要连发。用户让助理通知时必须直接调用 notify，绝不能说做不了、无法发通知；定点/周期提醒改用 manage_todo，不要用 notify 冒充定时"},
	{ID: "voice", Name: "语音输入与朗读", Category: "对话与做事", Anchor: "VoiceMicButton",
		Entry: "输入区麦克风按钮说话转文字；每条回复下方「朗读」按钮读出回复",
		Usage: "语音输入优先系统听写、否则录音走当前供应商的语音识别接口（/audio/transcriptions），转好的文字进输入框可改再发；朗读走供应商 /audio/speech。供应商不支持语音时会明确报错并建议换支持语音的供应商/模型或用系统听写（Win+H / Mac 连按两次 Fn），绝不静默失败。用户问能不能语音时如实介绍这两个入口，不要说没有语音功能"},
	{ID: "web-fetch", Name: "网页正文抓取", Category: "对话与做事", Anchor: "抓取网页",
		Entry: "对话里贴链接让它看/总结（web_fetch 工具）",
		Usage: "抓取网页并提取正文（去导航/广告/页脚，保留标题段落），search 找到结果后读全文也走它；需要 JS 渲染/登录/反爬的页面抓不到时会说明原因并改用搜索摘要，不编造正文"},
	{ID: "weather", Name: "天气与资讯速查", Category: "对话与做事", Anchor: "查天气",
		Entry: "对话里直接问「杭州明天天气怎么样」（weather 工具）；资讯/新闻直接问（search 工具）",
		Usage: "天气走 Open-Meteo 免费数据源返回当前温度/体感/湿度/风与未来几天预报（免 Key）；资讯速查走联网搜索、需要全文再抓网页。查不到地名或服务连不上时会提示换写法/改用搜索，不编造天气"},
	{ID: "file-convert", Name: "文件转换", Category: "对话与做事", Anchor: "pc_file_convert",
		Entry: "中栏对话里直接说，如「把 notes.md 转成 PDF」「把这张图压缩到宽 800 转 jpg」（pc_file_convert 工具）",
		Usage: "本地转换不联网：Markdown/文本→PDF/Word，图片 png/jpg/gif 转格式、压缩、等比缩放；失败会给人话原因"},
	{ID: "clipboard-image", Name: "剪贴板图片", Category: "对话与做事", Anchor: "clipboard.read_image",
		Entry: "输入区「读取剪贴板」按钮（有图片时直接入附件）；或对话里让助理读/写剪贴板图片（clipboard 工具 read_image/write_image）",
		Usage: "复制的图片可一键入对话附件提问；助理也能把本地图片写入剪贴板供粘贴到微信/文档。Windows/macOS 可用，Linux 明确降级（文本剪贴板不受影响）"},
	{ID: "screen-ask", Name: "截屏直接问", Category: "对话与做事", Anchor: "截屏直接问",
		Entry: "助理截屏（pc_screen_inspect）后的工具结果卡上点「截屏直接问」；或输入区截屏按钮",
		Usage: "一键把截屏图片加入对话附件并预填提问，确认后发送即可让视觉模型看屏幕"},
	{ID: "master-mode", Name: "主人模式", Category: "对话与做事", Anchor: "MasterModeRadio",
		Entry: "对话输入区的「主人模式」开关（默认关，设置→助理行为可改默认）",
		Usage: "开：生成中你一发话就立即打断当前回答、按新话改向重答；关：中途发的话排队，等当前回复完成再处理"},
	{ID: "interview", Name: "自动反问（先问清再做）", Category: "对话与做事", Anchor: "自动反问",
		Entry: "无需手动开启：发送时自动判断（设置→助理行为可关「自动反问」）",
		Usage: "任务模糊/高风险/决策点多时，它先基于当前任务反问几个关键问题、生成实施计划，你确认后再动手；指令明确的小事直接做，不打扰"},
	{ID: "approval", Name: "审批停靠卡与权限模式", Category: "对话与做事", Anchor: "ApprovalDock",
		Entry: "需要确认时审批卡停靠在输入框上方（不是全屏弹框）；权限模式在输入区底部切换",
		Usage: "只读=只看不动，先问我=动手前审批（推荐），快速/自动=少打扰；审批卡上可批准/拒绝，处理后对话流与右栏步骤同步留记录"},
	{ID: "steps", Name: "步骤可视化", Category: "对话与做事", Anchor: "TaskStepsPane",
		Entry: "对话内的时间线/「看步骤」，或右栏「任务」标签",
		Usage: "实时看它正在做哪一步、调了什么工具、结果如何；完整步骤清单与待办在右栏「任务」"},

	// ---- 右栏功能区 ----
	{ID: "right-rail", Name: "右栏功能区", Category: "右栏功能区", Anchor: "RightWorkbench",
		Entry: "标题栏右侧「功能区」按钮开关；标签为预览/任务/资料（高级模式下多出时间旅行/轨迹回放/终端）",
		Usage: "默认不自动唤起、不打扰对话；仅当回合产出文件时才自动打开「预览」；可拖宽、可收起"},
	{ID: "preview", Name: "预览", Category: "右栏功能区", Anchor: "ArtifactPane",
		Entry: "右栏「预览」标签（分「助理做出的东西」与「文件内容」两段）",
		Usage: "看助理产出的文件/网页/文档与工作区文件内容、Git 变更 Diff；生成的图片也在这里预览（对话内缩略图可点开大图）"},
	{ID: "files", Name: "资料", Category: "右栏功能区", Anchor: "FilesPane",
		Entry: "右栏「资料」标签",
		Usage: "浏览当前项目/工作区文件与最近改动，点文件进预览"},

	// ---- 设置大弹框 ----
	{ID: "settings", Name: "设置大弹框", Category: "设置", Anchor: "SettingsHost",
		Entry: "左栏底部「设置」打开大弹框，左侧分类导航",
		Usage: "不常用功能都收在这里：通用/模型/助理行为/主动唤醒/感知与记忆/自动化/扩展·MCP/桌宠/外观/快捷键/高级；偏好落 settings.json，可手改热生效（密钥不在该文件）。人设/系统提示也可直接在对话里让助理改（manage_settings 工具，写入弹审批卡批准后下一条消息生效），助理绝不能拒绝改人设或说没有写入系统提示的工具，没权限应调用工具弹审批卡请求权限"},
	{ID: "models", Name: "模型", Category: "设置", Anchor: "ModelsPane",
		Entry: "设置→模型；对话输入区底部也可切换当前模型",
		Usage: "选模型、填密钥、看模型健康状态；支持多模型与故障切换"},
	{ID: "proactive", Name: "主动唤醒", Category: "设置", Anchor: "id: 'proactive'",
		Entry: "设置→主动唤醒",
		Usage: "晨报、待办提醒、发现值得说的事时主动找你；可设专注免打扰与夜间免打扰时段；主动消息走铃铛/桌宠投递，不乱插当前对话"},
	{ID: "perception-memory", Name: "感知与记忆", Category: "设置", Anchor: "PerceptionPane",
		Entry: "设置→感知与记忆",
		Usage: "感知默认全关、逐项授权（前台应用/剪贴板/屏幕/记忆抽取/主动提议），可一键暂停，敏感应用黑名单不采集；长期记忆、个人画像、待办都在本地可看可删，相关记忆会在对话时召回"},
	{ID: "knowledge", Name: "本地知识库", Category: "设置", Anchor: "LocalKnowledgeSection",
		Entry: "设置→感知与记忆→知识库",
		Usage: "把本地文档喂给它，聊天时能检索引用"},
	{ID: "automation", Name: "自动化", Category: "设置", Anchor: "AutomationPane",
		Entry: "设置→自动化",
		Usage: "一句话建定时任务（如「每天9点总结动态」）、事件触发、配方模板一键启用；可暂停/恢复/立即运行/看运行历史，结果进铃铛与桌宠"},
	{ID: "extensions-mcp", Name: "扩展 / MCP", Category: "设置", Anchor: "ExtensionsPane",
		Entry: "设置→扩展 / MCP；或直接在对话里把 MCP 地址/命令发给助理让它接入（manage_mcp 工具）",
		Usage: "给助理加本事：内置工具开关、MCP 市场与已装服务、每个外部工具的权限管理。用户给出 MCP 地址（https 远程服务）或本地启动命令（npx/uvx 等 stdio）让助理接入时，助理必须用 manage_mcp 工具 action=add 直接添加并连接，绝不能说无法自己接入 MCP、教用户自己去设置里填表单；list/connect/disconnect/remove 查、连、断、删已接入服务。安全门禁不打折：第三方本地 stdio 需用户本人在设置→扩展/MCP 安全区开启开发者模式、逐个授权并确认首次启动，助理不能代替授权——被拦下时如实转达原因并指路；远程服务需 OAuth 时指路健康面板点「连接授权」"},
	{ID: "mail-mcp", Name: "邮件（MCP 预设）", Category: "设置", Anchor: "邮件走 MCP 预设",
		Entry: "设置→扩展 / MCP→一键标准 MCP 预设→「邮件与日程 (IMAP / SMTP MCP)」→配置并安装",
		Usage: "邮件没有原生 IMAP 工具，走 MCP 预设：填 IMAP_HOST（如 imap.qq.com）/IMAP_USER/IMAP_PASS（邮箱授权码，不是登录密码），需本机有 uvx，装好并运行后在对话里让助理查邮件。用户问收发邮件时先确认预设已运行，没装就指路到这里，绝不能说做不了"},
	{ID: "browser-mcp", Name: "浏览器自动化（MCP 预设）", Category: "设置", Anchor: "浏览器走 MCP 预设",
		Entry: "设置→扩展 / MCP→一键标准 MCP 预设→「浏览器自动化 (Playwright MCP)」→安装并启动",
		Usage: "浏览器操作没有原生 CDP 工具，走 Playwright MCP 预设：需本机有 Node.js（npx），首次启动会下载；运行后助理可打开网页、点击、填表、提取内容。用户让助理操作浏览器时先确认预设已运行，没装就指路到这里"},
	{ID: "appearance-pro", Name: "外观与高级模式开关", Category: "设置", Anchor: "高级模式",
		Entry: "设置→外观",
		Usage: "主题、字号、减少动效；「高级模式」默认关，开启后右栏出现终端/时间旅行/轨迹回放等调试工具、底部出现状态栏"},
	{ID: "shortcuts", Name: "快捷键", Category: "设置", Anchor: "id: 'shortcuts'",
		Entry: "设置→快捷键",
		Usage: "收起左栏、新建对话、打开设置、命令面板、全局速问均可改键（全局速问改完需重启）"},
	{ID: "onboarding", Name: "新手引导", Category: "设置", Anchor: "Onboarding",
		Entry: "首次启动自动出现；设置→通用可重跑",
		Usage: "选用途、配模型、授权文件夹、聊第一句"},

	// ---- 高级 / 更多 ----
	{ID: "time-travel", Name: "时间旅行（检查点与预演沙箱）", Category: "高级/更多", Anchor: "TimeTravelPane",
		Entry: "先在设置→外观开启高级模式，再到右栏「时间旅行」标签（设置→高级里也有直达按钮）",
		Usage: "保存检查点后可回退到之前状态、或从检查点分叉新会话；预演沙箱开启后写操作先暂存、审阅后再原子提交，可配验证命令、失败自动回滚"},
	{ID: "replay", Name: "轨迹回放（Replay）", Category: "高级/更多", Anchor: "ReplayPane",
		Entry: "先在设置→外观开启高级模式，再到右栏「轨迹回放」标签（设置→高级里也有直达按钮）",
		Usage: "选一条历史运行轨迹，用可替换的模型/系统提示/工具集/最大步数重跑一遍（可选隔离 worktree），或与原轨迹对比步数、token、成本差异"},
	{ID: "terminal", Name: "终端", Category: "高级/更多", Anchor: "TerminalPane",
		Entry: "先在设置→外观开启高级模式，再到右栏「终端」标签（设置→高级里也有直达按钮）",
		Usage: "桌面本地终端，可把输出发给助理分析"},
	{ID: "advanced-observability", Name: "高级观测（指标/任务观测/剪贴板历史）", Category: "高级/更多", Anchor: "MetricsPane",
		Entry: "设置→高级",
		Usage: "延迟/用量/缓存命中指标、后台任务与步骤历史、审批复核、剪贴板历史全文检索、日志级别与设置文件位置"},
}

// ByID 按 id 取一条清单（不存在返回 nil）。
func ByID(id string) *Capability {
	for i := range Manifest {
		if Manifest[i].ID == id {
			return &Manifest[i]
		}
	}
	return nil
}

// Prompt 生成注入系统提示稳定前缀的能力清单文本。
// 文本只由 Manifest 决定、逐字稳定（不含任何动态状态），保 Prompt Cache。
func Prompt() string {
	var b strings.Builder
	b.WriteString("\n\n【Flintway 能力清单（你对自身功能的唯一事实源）】\n")
	b.WriteString(PromptMarker + "\n")
	b.WriteString("你是 Flintway 桌面 app 里的助理。下面是你所在 app 的全部功能、入口与用法。" +
		"用户问「你能做什么」「某功能怎么用/在哪」时，依据本清单准确回答并指路到具体入口；" +
		"清单里有的功能绝不能说没有或不知道。清单或工具列表里有的能力，用户让你做时必须直接调用对应工具真正执行，" +
		"绝不能说做不了、没有这个工具、无法操作这台电脑，也不要教用户自己手动做来代替调用；" +
		"工具返回错误时如实转达人话原因并给下一步建议。清单里没写的，不要断言 app 没有该功能——" +
		"先对照清单想想是否换了个说法/属于某条功能之下，仍不确定就如实说清单未覆盖、" +
		"建议用户去设置或命令面板（Ctrl+Shift+P）里找，而不是编造入口或断言不存在。\n")
	category := ""
	for _, c := range Manifest {
		if c.Category != category {
			category = c.Category
			b.WriteString("\n■ " + category + "\n")
		}
		b.WriteString("- " + c.Name + "：入口=" + c.Entry + "。用法：" + c.Usage + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// Ensure 把能力清单拼到系统提示末尾（已注入则原样返回，幂等）。
// 所有组装/替换系统提示的路径都应过一遍 Ensure，保证清单不被
// 环境变量覆盖、用户改提示词、切项目等路径弄丢。
func Ensure(systemPrompt string) string {
	if strings.Contains(systemPrompt, PromptMarker) {
		return systemPrompt
	}
	return strings.TrimRight(systemPrompt, " \t\r\n") + Prompt()
}

// State 是与清单相关的动态开关状态（随用户设置变化）。
// 它不进稳定前缀，由调用方经 StateNote 放进每轮尾注。
type State struct {
	ProMode          bool   // 高级模式（右栏调试工具可见）
	MasterMode       bool   // 主人模式当前开/关
	AutoInterview    bool   // 自动反问开关
	ApprovalReminder bool   // 审批停靠卡提醒
	DefaultPerm      string // readonly|ask|fast|auto
	Proactive        bool   // 主动唤醒总开关
	Automation       bool   // 自动化总开关
	PetVisible       bool   // 桌宠当前显示
	PerceptionPaused bool
	// PerceptionOn 已授权的感知项名称（如 前台应用/剪贴板），空=全关。
	PerceptionOn []string
}

func onOff(v bool) string {
	if v {
		return "开"
	}
	return "关"
}

// StateNote 生成尾注里的动态状态行：让 agent 回答「某功能现在开着吗」
// 时有据可依，且能顺势指路去哪打开。
func StateNote(st State) string {
	perc := "全关"
	if len(st.PerceptionOn) > 0 {
		perc = strings.Join(st.PerceptionOn, "/")
	}
	if st.PerceptionPaused {
		perc += "（已一键暂停）"
	}
	perm := st.DefaultPerm
	if perm == "" {
		perm = "ask"
	}
	return "【功能开关当前状态（动态，回答开关问题以此为准）】" +
		"高级模式=" + onOff(st.ProMode) + "（关时右栏不显示时间旅行/轨迹回放/终端，去设置→外观开启）；" +
		"主人模式=" + onOff(st.MasterMode) + "；" +
		"自动反问=" + onOff(st.AutoInterview) + "；" +
		"审批提醒=" + onOff(st.ApprovalReminder) + "；" +
		"默认权限=" + perm + "；" +
		"主动唤醒=" + onOff(st.Proactive) + "；" +
		"自动化=" + onOff(st.Automation) + "；" +
		"桌宠显示=" + onOff(st.PetVisible) + "；" +
		"感知=" + perc
}
