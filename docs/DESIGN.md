# `flint-way/app` 架构设计与演进规划（Go-First 个人全能助理）

## 1. 产品定位与核心原则

**`flint-way/app`** 是基于 Wails v3 构建的**全能个人数字副驾（Local-First Personal AI Assistant）**。与 `cli`（纯终端开发）和 `web`（轻量浏览器问答）不同，`app` 面向日常个人事务、文档知识管理、定时自动化与桌面随手交互，默认以清爽克制的个人助理形态驻留系统托盘。

### 四大核心架构原则

1. **全量 Wails v3 桥接（Zero Local HTTP/SSE）**
   - 彻底移除 `127.0.0.1:0` 本地 HTTP 监听端口、`fetch()` 与 `EventSource`/SSE。
   - 前端静态资源通过 Wails v3 `AssetServer` 直接加载嵌入资源；所有前端调用 Go 的动作统一走 **Wails Go Service 方法绑定**；所有流式输出、工具审批、桌面交互与后台状态推送统一走 **Wails Events (`app.Event.Emit` / `Events.On`)**。
2. **业务逻辑 100% 归 Go，React 仅作极薄视图层**
   - 前端零 `localStorage` 业务状态、零后台调度、零消息归组、零路径/摘要拼接逻辑；所有状态持久化在 `<UserConfigDir>/flintway/*.json`（100% 本地隐私不出域）。
3. **能力生态全走标准 MCP**
   - Go 内置仅保留最基础的文件读写与个人助理核心模块（个人记忆、待办提醒、剪贴板感知、目录自动归档、本机 Cron 调度）。
   - 联网搜索、浏览器自动化、PDF/Office 文档解析、Obsidian 笔记、邮件（IMAP/SMTP）与日历等扩展能力，统一由 **Go MCP 进程管理器** 一键拉起/启停标准 MCP Server（`stdio` / `Streamable HTTP`）。
4. **高度自动化 + 可撤回安全网**
   - 支持为指定目录（如 `Downloads`、`Desktop`）开启全自动后台归档，支持剪贴板智能感知并主动弹出无抢焦点建议浮窗；同时所有文件移动/重命名均记录原子操作日志，支持一键撤回，默认禁止自动删除。

---

## 2. Phase 1：全量 Wails v3 Service + Events 桥接底座

### 2.1 整体通信架构

```mermaid
flowchart LR
    UI["React Thin UI (View Only)"] <-->|"Wails v3 Service Bindings (IPC)"| Runtime["Wails v3 Runtime"]
    Runtime -->|"Events.On (Push)"| UI
    Runtime <--> Services["app/internal/services/* (Go)"]
    Services -->|"app.Event.Emit"| Runtime
    Services <--> Core["flint-way/core (Agent / Memory / MCP / Scheduler)"]
    Services <--> OS["OS Native (Tray / Hotkey / Screen / Clipboard / FS Watcher)"]
```

### 2.2 Go Services 划分与方法契约

所有 Service 在 `app/main.go` 中通过 `application.New(application.Options{ Services: [...] })` 注册到 Wails v3：

| Service | 职责 | 核心方法签名 |
| :--- | :--- | :--- |
| **`AppService`** | 应用全局状态、元数据、指标与成本 | `GetState() AppState`, `PatchState(patch AppStatePatch) AppState`, `AddTaskHistory(name string) []TaskHistoryItem`, `GetMeta() MetaInfo`, `GetMetrics() MetricsSnapshot`, `GetCost() CostSnapshot` |
| **`ChatService`** | 对话流式触发、打断/插队、HITL 审批 | `SendMessage(req ChatRequest) error`, `StopStream()`, `Preempt(req ChatRequest) PreemptResult`, `QueueSteer(req ChatRequest) QueueResult`, `ClearQueue()`, `SubmitConfirm(req ConfirmDecisionReq) ConfirmResp`, `SubmitAskUser(req AskUserReq)`, `SubmitPlanApproval(req PlanApproveReq)`, `GetMasterMode() bool`, `SetMasterMode(enabled bool) bool` |
| **`SessionService`** | 会话生命周期、视图条目与回退 | `List() SessionListResp`, `GetEntries(id string) SessionEntriesResp`, `Create(title string) SessionInfo`, `Switch(id string) error`, `Rename(id, title string) error`, `Archive(id string, archived bool) ArchiveResp`, `Delete(id string) error`, `Rollback(turnIndex int) RollbackResp` |
| **`WorkspaceService`** | 工作区项目、目录树、文件读取与差异 | `GetProjects() ProjectsResp`, `PickAndChange() (string, error)`, `Change(path string) error`, `Remove(path string) error`, `GetTree(path string, depth int) []FSNode`, `ListFiles() []string`, `ReadFile(path string) FileContent`, `GetDiff() DiffResp`, `UploadPaths(paths []string) []Attachment` |
| **`ModelService`** | 模型切换、分组与端点健康状态 | `GetModels() ModelsResp`, `SetModel(name string) ModelsResp`, `AddModel(req AddModelReq) ModelsResp`, `RemoveModel(name string) ModelsResp`, `UpsertGroup(req ModelGroupReq) ModelsResp`, `DeleteGroup(id string) ModelsResp`, `FetchGroup(id string) []string`, `GetHealth() []ModelHealth` |
| **`DesktopService`** | 窗口控制、截屏、剪贴板、系统调起 | `WindowMinimize()`, `WindowMaximize()`, `WindowClose()`, `WindowState() WindowState`, `WindowPin(pinned *bool) bool`, `WindowNew()`, `ToggleQuickBar() bool`, `ShowMain()`, `CaptureScreen() Attachment`, `ReadClipboard() string`, `PickFiles() []Attachment`, `OpenInEditor(path string, line int)`, `RevealInFileManager(path string)`, `OpenTerminal(path string)`, `ExecCommand(cmd string) ExecResult` |
| **`WorkbenchService`** | 权限、RAG、检查点、预演、回放、后台任务 | `GetPermissions()`, `SetPermissions(req)`, `RAGStatus()`, `SetRAGDir(dir)`, `AddRAGDoc(req)`, `RemoveRAGDoc(source)`, `ListCheckpoints()`, `SaveCheckpoint(label)`, `RestoreCheckpoint(id)`, `ForkCheckpoint(id, title)`, `GetDryRun()`, `SetDryRun(enabled)`, `CommitDryRun()`, `DiscardDryRun()`, `GetVerify()`, `ReloadVerify()`, `ListReplays()`, `RunReplay(opts)`, `GetReplay(id)`, `CompareReplay(opts)`, `DiffReplay(a, b)`, `ListTasks()`, `GetTaskStatus(id)`, `KillTask(id)`, `GetCacheStats()`, `ClearCache()` |
| **`PetService`** | 桌面动漫伴侣窗口、行为状态机与皮肤管理 | `Show()`, `Hide()`, `Toggle() bool`, `GetState() PetState`, `SetPosition(x, y int)`, `ListSkins() []PetSkin`, `SetSkin(skinID string) error`, `ImportSkin(dirPath string) (PetSkin, error)`, `SetBubbleEnabled(enabled bool)` |

> 说明：`ChatService.SendMessage` 立即在后台 Goroutine 中执行 `agent.RunStreamWithAttachments`，并通过 Wails Events 异步推送流式分片与状态；前端不再维护 HTTP SSE 连接与手工分包解析。

### 2.3 Wails v3 Event 契约表

| 事件名 | 触发方 | Payload 结构摘要 |
| :--- | :--- | :--- |
| `chat:chunk` | `ChatService` | `{ text: string }` |
| `chat:reasoning` | `ChatService` | `{ text: string }` |
| `chat:tool` | `ChatService` | `{ id, name, arguments, phase, detail, brief, file_path, start_line, end_line, group_key, label, category }` |
| `chat:steps` | `ChatService` | `{ steps: TaskStep[] }` |
| `chat:injected` | `ChatService` | `{ message: string, attachments: Attachment[] }` |
| `chat:preempt` | `ChatService` | `{ new_message: string }` |
| `chat:confirm` | `ChatService` | `{ confirm_id, tool_call_id, name, arguments, tier, tier_label, reason, permission_mode, fast_l1_granted }` |
| `chat:ask_user` | `ChatService` | `{ ask_id, questions: AskQuestion[] }` |
| `chat:plan` | `ChatService` | `{ plan_id, phase, plan }` |
| `chat:metrics` | `ChatService` | `MetricsSnapshot` |
| `chat:context` | `ChatService` | `{ tokens: int, max_tokens: int }` |
| `chat:error` | `ChatService` | `{ error: string }` |
| `chat:done` | `ChatService` | `{ ok: bool }` |
| `desktop:file_drop` | `main.go` | `{ paths: string[], is_dir: bool, composer_refs: string }` |
| `desktop:clipboard_suggest` | `ClipboardWatcher` | `{ id, kind, preview, actions: SuggestAction[], created_at }` |
| `desktop:archive_event` | `ArchiveService` | `{ op_id, rule_name, moved_count, summary, can_undo: bool }` |
| `workbench:fs_changed` | `ChatService` / Watcher | `{ tool?: string }` |
| `workbench:dryrun` | `Server` / Core | `DryRunEventData` |
| `workbench:cost` | `Server` / Core | `CostEventData` |
| `workbench:schedule` | `Scheduler` | `scheduler.Event` |
| `workbench:mcp_status` | `MCPService` | `{ id, name, status: "stopped"|"starting"|"running"|"error", error?: string, tools_count: int }` |
| `pet:state` | `PetService` | `{ state: PetActionState, bubble?: string, tool_name?: string, detail?: string, skin_id: string, updated_at: int64 }` |

### 2.4 迁移清理清单

- 移除 `app/main.go` 中的 `net.Listen("tcp", "127.0.0.1:0")` 与 `http.Server`，改由 Wails v3 `application.Options.Assets` 托管 `internal/ui/assets`。
- 将 `app/internal/server/` 下的业务处理器拆分为纯 Go Service（`app/internal/services/`），不再依赖 `http.Request`/`http.ResponseWriter`。
- 前端 `app/frontend/src/lib/api.ts` 改为封装 Wails v3 生成的 Service Bindings 与 `@wailsio/runtime` 的 `Events.On`。

---

## 3. Phase 2：Go MCP 进程管理器（标准 MCP 生态一键中心）

复用 `github.com/flint-way/core/mcp`（已内置 `stdio` 与 `Streamable HTTP` 客户端及 `ToolWrapper`），在 `app/internal/services/mcp_service.go` 实现标准 MCP 生态的生命周期管理。

### 3.1 `MCPService` 接口

- `CheckRuntimes() RuntimeCheckResult`：检测本机 `node` / `npx`、`python` / `uvx` 可用性及版本号，供前端展示环境就绪状态。
- `ListPresets() []MCPPreset`：返回预置能力目录（含所需环境变量/密钥表单定义、安装状态、运行状态）。
- `InstallPreset(id string, env map[string]string) MCPServerSpec`：根据预设生成配置并写入 `mcp_servers.json`，若勾选自动启动则立即拉起。
- `ListServers() []MCPServerStatus` / `UpsertServer(spec MCPServerSpec)` / `DeleteServer(id string)`
- `StartServer(id string)` / `StopServer(id string)` / `RestartServer(id string)`
- `GetServerLogs(id string) []string`：读取该 MCP 子进程最近 200 行 `stderr` 日志，方便一键排查依赖或密钥问题。

### 3.2 持久化数据结构（`%AppData%/flintway/mcp_servers.json`）

```json
{
  "servers": [
    {
      "id": "mcp-fetch",
      "name": "联网搜索与网页抓取",
      "preset_id": "web-search",
      "transport": "stdio",
      "command": "uvx",
      "args": ["mcp-server-fetch"],
      "env": {},
      "url": "",
      "auto_start": true,
      "enabled": true
    }
  ]
}
```

### 3.3 预置能力目录

| 预设 ID | 名称 | 典型标准 MCP Server | 依赖运行时 |
| :--- | :--- | :--- | :--- |
| `web-search` | 联网搜索与网页抓取 | `mcp-server-fetch` / Brave / Tavily MCP | `uvx` 或 `npx` |
| `browser` | 浏览器自动化 | `@playwright/mcp` | `npx` |
| `documents` | 文档与办公解析（PDF/Word/Excel） | Document / Office MCP Server + Filesystem MCP | `uvx` / `npx` |
| `notes` | 本地笔记（Obsidian / Markdown） | Obsidian / Markdown MCP | `npx` |
| `mail-calendar` | 邮件与日程（IMAP/SMTP/CalDAV） | Email & Calendar MCP | `uvx` / `npx` |

### 3.4 生命周期与容错

- **动态工具热插拔**：Server 启动并完成 `RefreshTools` 后，通过 `mcp.NewToolWrapper` 实时注册到 `agent.Agent`；停止或崩溃时注销对应工具。
- **崩溃自愈**：`stdio` 子进程意外退出时采用指数退避重启（2s -> 5s -> 15s，最多 3 次），超过上限则标记为 `error` 并通过 `workbench:mcp_status` 推送给前端。

---

## 4. Phase 3：个人记忆、偏好画像与日程/待办中枢

### 4.1 `PersonalService` 接口

- **个人画像（Profile）**：`GetProfile() PersonalProfile`, `UpdateProfile(patch PersonalProfilePatch) PersonalProfile`
- **长期记忆（Memories）**：`ListMemories(category, query string) []MemoryItem`, `UpsertMemory(item MemoryItem) MemoryItem`, `DeleteMemory(id string) error`
- **待办与提醒（Todos）**：`ListTodos(filter TodoFilter) []TodoItem`, `CreateTodo(item TodoItem) TodoItem`, `UpdateTodo(item TodoItem) TodoItem`, `ToggleTodo(id string) TodoItem`, `DeleteTodo(id string) error`
- **每日简报（Briefing）**：`GetDailyBriefing() BriefingData`, `ConfigureBriefing(cfg BriefingConfig) error`

### 4.2 本地存储结构（100% 本地隐私不出域）

- `%AppData%/flintway/profile.json`：称呼、回复语言与风格偏好、作息时间、常用个人目录（桌面/下载/笔记库）。
- `%AppData%/flintway/memories.json`：每条记忆包含 `id`, `category`（偏好/事实/工作/生活）, `content`, `tags`, `weight`, `source`（manual/auto）, `updated_at`。对话前由 Go 根据相关性自动注入 Agent System Context。
- `%AppData%/flintway/todos.json`：每条待办包含 `id`, `title`, `notes`, `due_at`, `remind_at`, `priority`（low/normal/high）, `status`（pending/done）, `tags`, `recurrence`, `cron_job_id`。

### 4.3 自然语言与本机 Cron 联动

- 暴露两个 Go 内置工具：`manage_personal_memory` 与 `manage_todo`。
- 当用户用自然语言说「明天下午 3 点提醒我交报销单」或「记住我周报喜欢分三点写」时，Agent 直接调用内置工具写入 Go 存储；若包含提醒时间或周期规则，Go 端自动向 `core/scheduler` 注册/更新对应的定时任务，到点通过系统原生 Toast 通知提醒用户。

---

## 5. Phase 4：全局随手副驾与高度自动化管家

### 5.1 剪贴板智能感知与建议浮窗（`ClipboardWatcher`）

- **轻量监听与隐私过滤**：Go 后台轻量轮询系统剪贴板（去重、忽略 Flintway 自身写入、支持密码管理器/敏感正则过滤）；仅保留最近 20 条历史供 Quick-Ask 随时调用。
- **Go 端零 LLM 成本初筛**：识别以下类型并生成建议动作：
  - URL 链接 -> 「总结网页」「保存书签」
  - 英文长文（>120 字符且英文占比 >60%） -> 「一键翻译」「提炼要点」
  - 代码/报错堆栈 -> 「诊断报错」「解释代码」
  - 结构化数据（JSON/CSV/表格） -> 「格式化」「转表格分析」
- **无抢焦点悬浮建议**：命中规则后通过 `desktop:clipboard_suggest` 弹出轻量建议浮窗（支持一键暂停监听与免打扰时段）。

### 5.2 目录全自动后台归档（`FolderWatcher` & `ArchiveService`）

- **`ArchiveService` 接口**：`ListRules() []ArchiveRule`, `UpsertRule(rule ArchiveRule) ArchiveRule`, `DeleteRule(id string) error`, `RunRuleNow(id string, dryRun bool) ArchiveReport`, `ListHistory() []ArchiveOperation`, `UndoOperation(opID string) error`。
- **存储**：`%AppData%/flintway/archive_rules.json` 与 `%AppData%/flintway/archive_history.json`。
- **自动触发与防误动**：监听指定目录（如 `Downloads`、`Desktop`），自动跳过 `.crdownload`、`.part`、`.tmp` 等下载中临时文件，待文件静默稳定后再按规则（扩展名分类、文件名正则、时间阈值或 LLM 语义重命名）归档移动。
- **可撤回安全网**：每次移动/重命名写入原子操作记录（`op_id`, `src`, `dst` + 时间戳），并在系统 Toast 与 UI 历史中提供一键「撤回此次归档」；自动归档严格禁止执行文件删除。

### 5.3 Quick-Ask 悬浮速问条升级

- 支持多轮轻量追问与最近剪贴板历史一键插入。
- 提供「转入主窗口继续」按钮，通过 Wails `DesktopService.ShowMain()` 将当前速问上下文无缝接力到主会话。

---

## 6. Phase 5：桌面动漫伴侣（Desktop Anime Companion / Mascot）

### 6.1 独立透明置顶小窗

- **Wails v3 窗口配置**：`Frameless: true`、`AlwaysOnTop: true`、`BackgroundType: application.BackgroundTypeTransparent`、`BackgroundColour: application.NewRGBA(0, 0, 0, 0)`、`URL: "/?mode=pet"`，默认尺寸 `220x260` 停靠屏幕右下角。
- **桌面交互与持久化**：
  - 支持鼠标拖拽移动位置，坐标变化由 Go `PetService.SetPosition(x, y)` 持久化至 `<UserConfigDir>/flintway/app_state.json`。
  - **单击角色**：呼出 `Alt+Space` Quick-Ask 速问条；若当前处于 `waiting_approval`，则直接激活主窗口并定位到待审批卡片。
  - **双击角色**：显示并聚焦主窗口。
  - **右键菜单**：切换角色皮肤、开启/关闭动作气泡提示、隐藏/显示桌面伴侣（托盘菜单与设置页亦可随时开关）。

### 6.2 Go 端行为状态机（`PetService`）

所有状态判定、防抖（最小停留 400ms，避免工具连续调用时动作闪烁）与超时恢复均在 Go 端完成，前端仅订阅 `pet:state` 播放对应动作与气泡：

| 状态枚举（`PetActionState`） | 触发来源（Agent / 系统事件） | 角色动作与气泡表现 |
| :--- | :--- | :--- |
| `idle` | 默认待机状态 | 轻柔呼吸、随机眨眼、偶发小动作 |
| `sleeping` | 连续空闲超过 5 分钟 | 趴下打盹 + `Zzz` 气泡 |
| `listening` | 收到用户提问或呼出 Quick-Ask | 竖耳倾听、抬头注视 |
| `thinking` | `EventReasoning` 或模型等待首字期间 | 托腮沉思 + 思考气泡 |
| `reading` | `read_file`、`file_info`、`list_dir`、`find_files`、`grep_search`、`search_knowledge`、网页抓取 MCP | 翻书 / 举放大镜查看文件，气泡提示当前文件名（如「正在翻看 main.go…」） |
| `working` | `write_file`、`edit_file`、`run_command`、后台自动归档 | 敲键盘 / 忙碌干活，气泡提示执行动作 |
| `waiting_approval` | `OnConfirmTool`、`OnApprovePlan`、`OnAskUser` | 举手提醒求审批，气泡高亮显示待确认工具名 |
| `celebrating` | 任务成功完成（`chat:done`） | 开心跳跃/比耶庆祝，3 秒后自动回到 `idle` |
| `confused` | 执行异常（`chat:error`） | 流汗/疑惑提示，点击可唤起主窗口查看详情 |

### 6.3 内置形象与自定义皮肤 / Live2D 扩展协议

- **内置原创 Q 版矢量动画形象**：零外部资源依赖，开箱即用，完整覆盖上述 9 种动作与表情切换。
- **自定义皮肤包（`%AppData%/flintway/skins/<skin_id>/skin.json`）**：支持用户导入本地图片/动图包（PNG / GIF / WebP / APNG）映射各 `PetActionState`，并预留 `renderer: "live2d"` 与 `.model3.json` 入口以便后续接入标准 Live2D 模型。

---

## 7. 界面信息架构与分期实施路线

### 7.1 界面导航规划

- **默认个人助理导航（清爽克制）**：对话、今日待办与提醒、个人记忆与知识库、自动管家（归档规则 + 定时任务）、能力中心（MCP 一键启停）、设置（含桌面动漫伴侣开关与皮肤选择）。
- **Pro Workbench（可选开关展开）**：终端、时间旅行/预演、轨迹回放、风控审计、成本指标。

### 7.2 分期交付与验收标准

1. **Phase 1（Wails v3 全量桥接底座）**：零 `http.Server` 监听端口、零 `fetch`/SSE、全量 Service Bindings + Events 跑通，`npm run build` + `go test ./...` + `go build .` 全绿。
2. **Phase 2（Go MCP 进程管理器）**：可检测 `npx`/`uvx` 运行时，一键启停至少 1 个标准 MCP Server 并动态挂载工具到对话中。
3. **Phase 3（个人记忆与待办中枢）**：Profile / 记忆持久化生效，自然语言创建待办可自动创建 Cron 提醒并触发原生 Toast 通知。
4. **Phase 4（剪贴板智能浮窗 + 目录自动归档）**：剪贴板复制英文/链接/报错可弹出建议浮窗；目录自动归档可按规则移动文件并支持一键撤回。
5. **Phase 5（桌面动漫伴侣）**：透明置顶小窗可拖拽记忆位置，提问后能随思考、读文件、写文件/命令、待审批、完成等事件实时切换对应动作与气泡，并支持切换自定义皮肤。
