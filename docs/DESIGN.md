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

---

## 8. Phase 6：进化为“个人电脑助理”详细设计（16 项核心升级）

### 8.1 升级目标、技术路线与边界

针对当前版本偏“开发者工具工作台”的短板，Phase 6 围绕 **真实动手能力 + 主动管家感知 + 日常信息流打通 + 桌面随手入口** 四大维度，将 `app` 升级为贴身个人电脑助理：

- **底层技术路线**：
  - **本地统一检索库**：引入纯 Go 无 CGO 嵌入式 SQLite（`modernc.org/sqlite` + FTS5 全文索引），统一承接剪贴板历史、多目录个人知识库与常用个人目录文档正文检索，单文件持久化在 `<UserConfigDir>/flintway/assistant.db`。
  - **外部能力生态**：邮件（IMAP/SMTP）与日历（CalDAV / `.ics`）继续沿用内置 `MCPService` 标准 MCP 进程管理器，重点补齐向导式一键预设、Windows DPAPI 凭据加密与晨报/待办联动，避免重复造轮子。
- **明确不做（本阶段边界）**：
  - 不做盲点模拟键鼠操控（Computer Use GUI 自动点击/拖拽）。
  - 不做本地浏览器书签、浏览历史与下载数据库直读。

---

### 8.2 本地统一索引底座（`assistant.db` · SQLite FTS5）

新增模块：`app/internal/store/assistant_db.go`

```sql
-- 1. 剪贴板历史库 + FTS5 全文检索
CREATE TABLE clipboard_items (
    id          TEXT PRIMARY KEY,
    hash        TEXT UNIQUE NOT NULL,
    kind        TEXT NOT NULL,          -- url | code | error | json | text
    content     TEXT NOT NULL,
    preview     TEXT NOT NULL,
    source_app  TEXT DEFAULT '',        -- 复制时的前台进程名
    pinned      INTEGER DEFAULT 0,
    created_at  INTEGER NOT NULL,
    used_at     INTEGER NOT NULL
);
CREATE VIRTUAL TABLE clipboard_fts USING fts5(content, preview, content='clipboard_items', content_rowid='rowid', tokenize='unicode61');

-- 2. 多目录个人知识库 & 常用个人目录文档正文索引
CREATE TABLE doc_sources (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    root_path   TEXT UNIQUE NOT NULL,
    source_type TEXT NOT NULL,          -- notes | personal_dir
    enabled     INTEGER DEFAULT 1,
    last_scan   INTEGER DEFAULT 0
);
CREATE TABLE doc_files (
    path        TEXT PRIMARY KEY,
    source_id   TEXT NOT NULL,
    file_name   TEXT NOT NULL,
    ext         TEXT NOT NULL,
    mtime       INTEGER NOT NULL,
    size_bytes  INTEGER NOT NULL,
    content     TEXT NOT NULL           -- 抽取的纯文本（截断保护）
);
CREATE VIRTUAL TABLE doc_files_fts USING fts5(file_name, content, content='doc_files', content_rowid='rowid', tokenize='unicode61');

-- 3. 对话自动沉淀的待审核记忆
CREATE TABLE memory_candidates (
    id          TEXT PRIMARY KEY,
    category    TEXT NOT NULL,          -- preference | fact | work | life
    content     TEXT NOT NULL,
    session_id  TEXT NOT NULL,
    status      TEXT NOT NULL,          -- pending | accepted | dismissed
    created_at  INTEGER NOT NULL
);

-- 4. 文件批处理原子操作日志（支持一键撤回）
CREATE TABLE batch_ops (
    op_id       TEXT PRIMARY KEY,
    title       TEXT NOT NULL,
    items_json  TEXT NOT NULL,          -- [{action, src, dst, backup_path}]
    status      TEXT NOT NULL,          -- applied | undone
    created_at  INTEGER NOT NULL
);
```

---

### 8.3 模块一：动手能力升级（3 项）

涉及文件：`internal/tools/pc_screen.go`、`internal/tools/pc_control.go`、`internal/tools/pc_scene.go`、`internal/tools/pc_document.go`、`internal/tools/pc_batch.go`（新增）

1. **真·看懂屏幕（多模态直连 + Windows UIA 控件树）**
   - 升级 `pc_screen_inspect`：
     - 新增 `action="capture_context"`：截取当前主屏或活动窗口并自动生成多模态 `Attachment`（可直连对话模型看懂画面，不再只吐临时文件路径）。
     - 新增 `action="ui_tree"`：通过 Windows UI Automation 读取当前前台窗口的语义控件树（窗口标题、按钮、标签、输入框文本与层级，限制深度/节点数防止噪音），让助理在不盲点屏幕的前提下精准理解用户当前看到的内容。
2. **窗口分屏排版 + 增强版场景宏**
   - `pc_app_control` 新增 `action="arrange"`：支持按进程名/窗口标题一键调整窗口布局（`left` 左半屏、`right` 右半屏、`center` 居中、`maximize` 最大化、指定 `monitor` 显示器编号）。
   - `pc_scene_macro` 扩展步骤类型（兼容既有 `launch_app` / `open_url` / `mute` / `lock`）：
     - `wait_window`：等待指定应用窗口就绪（带超时）；
     - `arrange_window`：将目标窗口排列到指定分屏位置；
     - `open_path`：用系统默认程序打开指定文件夹或文档；
     - `send_hotkey`：向已聚焦窗口发送安全组合快捷键；
     - `agent_prompt`：场景启动后自动触发一段助理指令（如自动播报今日晨报）。
3. **办公文档生成与文件批处理（预览 + 可撤回）**
   - 新增 `pc_document_write`：纯 Go 生成与汇总 `.xlsx`（如批量提取目录内发票/账单 PDF 生成汇总表）、生成结构化 `.docx` 与 `.pdf`，以及 PDF 合并/按页拆分。
   - 新增 `pc_file_batch`：支持批量智能重命名、按规则整理分类、重复大文件扫描清理：
     - **两阶段安全机制**：`phase="preview"` 先返回结构化变更清单 `BatchPreviewPlan`（原路径 → 目标路径/释放空间），前端渲染预览确认卡；用户批准后执行 `phase="apply"`，同时记录 `batch_ops` 原子日志（清理文件移入回收站或可恢复暂存区），支持随时一键撤回。

---

### 8.4 模块二：主动管家与个人记忆（4 项）

涉及文件：`internal/server/handlers_automation.go`、`internal/server/proactive.go`（新增）、`internal/server/handlers_personal.go`、`autostart_windows.go`（新增）

4. **本地剪贴板历史库 + 全文/语义找回**
   - 升级 `ClipboardWatcher`：每次捕获新文本后同步写入 `assistant.db`（记录复制时的前台应用名、自动分类 `url`/`code`/`error`/`json`/`text`、按内容哈希去重刷新时间、保留置顶项）。
   - 隐私防护：内置密码管理器进程黑名单与常见密钥/银行卡正则过滤，支持托盘与面板一键暂停监听、一键清空历史。
   - 暴露内置工具 `search_clipboard_history`，支持自然语言直接找回历史复制内容。
5. **事件驱动主动管家（晨报 + 系统健康预警）**
   - 新增后台 `ProactiveEngine`：
     - **每日晨报触发**：当天首次开机或解锁桌面时自动汇总「今日待办 + 日历/重要未读邮件摘要（通过已启用的 MCP）+ 电脑健康状态 + 昨日自动归档回执」，推送原生 Toast 并在个人看板展示。
     - **系统健康预警**：后台低频巡检（如每 5 分钟）磁盘剩余空间（如系统盘 <10%）、内存/CPU 持续高占用，命中阈值且带冷却时间时弹出原生 Toast，点击直接打开对话定位占用源。
6. **对话自动沉淀记忆（带审核/可遗忘）**
   - 每轮有效对话完成后，在后台异步抽取可复用的长期个人事实与习惯（称呼、常用目录、文档风格、长期目标），写入 `memory_candidates(status='pending')`。
   - 前端展示轻量化「待审核记忆」气泡，用户可一键「采纳」（转入正式长期记忆并在后续对话自动按相关性召回）或「忽略」，并支持在记忆页随时搜索与一键遗忘。
7. **Windows 开机自启与免打扰时段**
   - 新增 `autostart_windows.go`：通过注册表 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` 写入/移除自启项（带 `--silent` 参数启动直接最小化到托盘，全程免管理员权限）。
   - 在 `app_state.json` 增加 `quiet_hours`（如 `22:30–08:00` 及手动「专注免打扰」开关），免打扰期间静默所有非紧急 Toast、剪贴板浮窗与健康预警。

---

### 8.5 模块三：日常信息流与本地知识源（3 项）

涉及文件：`internal/server/indexer.go`（新增）、`internal/tools/pc_filesearch.go`、`internal/server/handlers_mcp.go`

8. **多目录本地个人知识库（Obsidian / Markdown）**
   - 在个人知识页允许绑定多个常驻本地目录（如 Obsidian Vault、工作笔记库、参考资料库），由后台 `PersonalIndexer` 按文件 `mtime` 增量索引至 `doc_files_fts`。
   - 暴露工具 `search_personal_knowledge`（跨库秒级检索）与 `write_personal_note`（支持将对话总结/调研结果直接生成或追加为 Markdown 笔记写回指定库）。
9. **常用个人目录文档正文检索**
   - 升级 `pc_file_search`：在保留 Everything 极速文件名搜索的基础上，新增 `mode="content"` 与 `mode="hybrid"`，利用 `PersonalIndexer` 后台异步抽取常用个人目录（桌面 / 文档 / 下载）下 `.docx` / `.xlsx` / `.pptx` / `.pdf` / `.md` 的正文存入 `doc_files_fts`，支持直接按文档内部关键词定位文件。
10. **邮件与日历 MCP 预设增强与晨报/待办联动**
    - 增强 `MCPService` 预置目录中的邮件（IMAP/SMTP）与日历（CalDAV / `.ics`）预设：提供主流邮箱（Gmail / Outlook / QQ / 163）参数模板与表单向导；敏感环境变量（应用专用密码 / Token）在 Windows 上采用 **DPAPI (`CryptProtectData`)** 加密后落盘，避免 `mcp_servers.json` 明文暴露。
    - `ProactiveEngine` 检测到邮件/日历 MCP 处于 `running` 状态时，在生成「今日晨报」时自动拉取当日日程与重要未读摘要，并支持一键把邮件事项转为本地待办。

---

### 8.6 模块四：前端交互、组织模型与审批卡片重构（6 项）

涉及文件：`main.go`、`internal/server/handlers_sessions.go`、`frontend/src/components/LeftSidebar.tsx`、`frontend/src/components/ComposerDock.tsx`、`frontend/src/components/QuickBar.tsx`、`frontend/src/components/workbench/PersonalPane.tsx`、`frontend/src/components/workbench/ClipboardPane.tsx`（新增）、`frontend/src/components/workbench/SchedulesPane.tsx`、`frontend/src/components/ChatPane.tsx`、`hotkey_windows.go`

11. **Project + Conversation 双轨组织模型（类 Antigravity）**
    - **默认零绑定启动**：移除 `main.go` 启动时自动把程序当前目录作为默认项目的行为；首次启动默认进入无目录绑定的「个人助理对话（Conversation）」，不污染工作区列表。
    - **双轨侧边栏**：重构 `LeftSidebar.tsx`，将原本割裂的扁平项目表和会话表升级为两层结构：
      - **Projects（项目）**：用户通过系统目录选择器主动导入（支持自定义项目名、图标、项目级专属 System Prompt / 知识库）；点击展开该项目下挂载的专属对话列表，新建或切换项目对话时自动同步工作区目录与上下文。
      - **Conversations（独立对话）**：不绑定具体项目目录的日常问答、电脑管家与临时任务，支持新建、置顶、归档、重命名，以及右键「移入某个 Project」。
    - **按需临时挂载目录**：独立 Conversation 内仍支持临时拖入文件/文件夹或 `@` 引用路径，仅对当前会话生效，不强制创建全局项目。
12. **审批与交互卡片体系重构（参考 Antigravity / ChatGPT Desktop / Workbuddy）**
    - 彻底重构 `ComposerDock.tsx` 中调试感过重的 `ConfirmCard`，对齐主流桌面 AI 助理的克制精致视觉：
      - **人话意图摘要优先**：新增 Go/前端工具意图格式化器，把原始工具名与 JSON 参数转译为一句清晰人话（如「运行命令 `go test ./...`」「编辑文件 `main.go`」「关闭软件 微信」），仅高亮核心目标参数；原始 JSON 与风控细则默认折叠进「查看详情」。
      - **轻盈卡片质感**：取消扎眼全框彩边与堆叠状态徽章，改用柔和层次浮层 + 左侧 3px 风险色条（L1 琥珀 / L2 绯红）+ 右上角单一极简风险标签。
      - **主次分明的操作栏**：移除常驻“拒绝原因”输入框；底部仅保留主按钮「允许」（`Enter` 快捷触发，非 L2 时附带轻量下拉项「本会话记住同类 / 放行全部非高危」）与柔和幽灵按钮「拒绝」（`Esc` 触发，点击「拒绝并说明」时才平滑展开一行原因输入）。
      - **卡片家族统一**：同步将 `AskUserCard`（结构化反问）、`PlanCard`（规划审批）与 `BatchPreviewCard`（批处理预览）统一到同一套圆角、留白、字号与键盘交互规范。
13. **QuickBar 升级为桌面速查/启动器（Raycast 风格）**
    - 保留 `Alt+Space` 全局呼出，顶部增加紧凑模式切换与前缀快捷键：
      - 默认直接提问；输入 `>` 快速筛选并一键运行**场景宏**；输入 `v ` 或切 Tab 实时搜索**剪贴板历史**；输入 `@` 或切 Tab 秒搜**本地文档正文与笔记**。
    - 呼出瞬间由 Go 捕获呼出前的前台活动窗口标题并展示在 QuickBar 顶栏，提供一键勾选「附带当前屏幕与窗口上下文」，真正做到“所见即所问”。
14. **「今日总览 / 晨报」看板**
    - 置于「个人中枢」顶部（并在设置中支持开启“启动默认进入今日总览”），一屏聚合：
      - 今日晨报摘要（今日待办、日历与重要邮件摘要、昨日自动归档回执）；
      - 电脑健康状态胶囊（CPU / 内存 / 磁盘剩余，异常时高亮并可一键排查）；
      - 待审核自动记忆卡片（一键「采纳」或「忽略」）。
15. **剪贴板历史面板 + 独立全局热键（`Alt+Shift+V`）**
    - 新增剪贴板历史视图与独立快捷浮窗触发热键 `Alt+Shift+V`（在 `hotkey_windows.go` 注册）。
    - 支持按分类标签（全部 / 置顶 / 链接 / 代码 / 报错 / 文本）过滤、FTS5 实时关键词搜索、一键复制回系统剪贴板、置顶/删除以及一键「发给助理处理」。
16. **批处理预览确认卡 & 场景宏可视化卡片**
    - **对话内批处理卡片（`BatchPreviewCard`）**：当 Agent 调用 `pc_file_batch`（预览阶段）时，在对话流内渲染变更前后对比清单与统计，提供「确认执行」/「取消」按钮；执行完成后展示「一键撤回」按钮。
    - **场景宏卡片**：在「定时任务与自动化」页新增场景宏区块，以可视化卡片呈现「上班 / 专注 / 分屏 / 下班」等场景，支持一键触发、拖拽/增删步骤与自定义场景。

---

### 8.7 新增 Wails Service 契约与事件清单

| 维度 | 新增接口 / 事件 | 说明 |
| :--- | :--- | :--- |
| **ProjectService** | `ListProjects()`, `ImportProject(path, name, instructions string)`, `UpdateProject(spec)`, `RemoveProject(id string)`, `CreateConversation(projectID, title string)`, `MoveConversation(sessionID, projectID string)` | Project + Conversation 双轨管理与上下文自动切换 |
| **ClipboardService** | `SearchClipboard(query, kind string, pinnedOnly bool, limit int)`, `PinClipboard(id string, pinned bool)`, `CopyClipboardItem(id string)`, `DeleteClipboardItem(id string)`, `ClearClipboard()` | 剪贴板历史库 CRUD 与快速回填 |
| **KnowledgeIndexService** | `ListDocSources()`, `AddDocSource(path, sourceType string)`, `RemoveDocSource(id string)`, `ReindexSource(id string)`, `SearchLocalDocs(query string, limit int)` | 多目录知识库与文档正文索引管理 |
| **ProactiveService** | `GetMorningBriefing(refresh bool)`, `ListMemoryCandidates()`, `ResolveMemoryCandidate(id, action string)`, `GetAutostart() bool`, `SetAutostart(enabled bool)`, `GetQuietHours()`, `SetQuietHours(cfg)` | 晨报、候选记忆审核、开机自启与免打扰 |
| **Scene & Batch** | `ListScenes()`, `SaveScene(spec)`, `DeleteScene(id)`, `RunScene(id)`, `ApplyBatchOp(opID string)`, `UndoBatchOp(opID string)` | 场景宏可视化管理与文件批处理确认/撤回 |
| **新增 Wails Events** | `desktop:proactive_alert`、`desktop:briefing_ready`、`personal:memory_candidate`、`chat:batch_preview`、`desktop:active_context` | 主动预警、晨报就绪、候选记忆、批处理预览与前台窗口上下文推送 |

---

### 8.8 分阶段实施路线与验收标准

1. **Phase 6A（本地统一检索与双轨底座）**：接入纯 Go `modernc.org/sqlite` + FTS5（`assistant.db`），完成剪贴板历史库、多目录知识库 & 常用目录文档正文增量索引器，以及 `Project + Conversation` 双轨元数据与零绑定启动改造。
2. **Phase 6B（动手能力升级）**：升级 `pc_screen_inspect`（多模态 + Windows UIA 控件树）、`pc_app_control` 分屏排版与增强版 `pc_scene_macro`、新增 `pc_document_write` 与可预览可撤回的 `pc_file_batch`。
3. **Phase 6C（主动管家与 MCP 信息流）**：落地 `ProactiveEngine`（开机晨报 + 健康预警）、对话自动沉淀记忆审核流、Windows 开机自启与免打扰时段、邮件/日历 MCP 预设向导与 DPAPI 凭据加密。
4. **Phase 6D（前端交互与卡片体系重构）**：Project + Conversation 侧边栏、主流风格审批/提问/规划/批处理卡片体系、QuickBar Raycast 化、「今日总览」看板、剪贴板历史面板 + `Alt+Shift+V` 热键与场景宏卡片；最终完成 `npm run build`、`go vet ./...`、`go test ./internal/... -count=1` 全绿验收。
