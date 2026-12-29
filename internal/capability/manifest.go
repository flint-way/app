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
		Entry: "左栏上半区「项目」旁的 +",
		Usage: "把一件事（旅行、装修、季度汇报）建成项目，相关对话收拢在它下面；可绑本地文件夹（助理默认在里面干活）也可不绑，可写项目专属说明"},
	{ID: "conversations", Name: "对话", Category: "日常入口", Anchor: "新建对话",
		Entry: "左栏下半区「对话」旁的 +，或项目行上的 +",
		Usage: "新建/切换对话；对话可置顶、重命名、归档、移入/移出项目"},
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
		Usage: "看助理产出的文件/网页/文档与工作区文件内容、Git 变更 Diff"},
	{ID: "files", Name: "资料", Category: "右栏功能区", Anchor: "FilesPane",
		Entry: "右栏「资料」标签",
		Usage: "浏览当前项目/工作区文件与最近改动，点文件进预览"},

	// ---- 设置大弹框 ----
	{ID: "settings", Name: "设置大弹框", Category: "设置", Anchor: "SettingsHost",
		Entry: "左栏底部「设置」打开大弹框，左侧分类导航",
		Usage: "不常用功能都收在这里：通用/模型/助理行为/主动唤醒/感知与记忆/自动化/扩展·MCP/桌宠/外观/快捷键/高级；偏好落 settings.json，可手改热生效（密钥不在该文件）"},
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
		Entry: "设置→扩展 / MCP",
		Usage: "给助理加本事：内置工具开关、MCP 市场与已装服务、每个外部工具的权限管理"},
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
		"清单里有的功能绝不能说没有或不知道。清单里没写的，不要断言 app 没有该功能——" +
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
