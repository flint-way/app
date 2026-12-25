<div align="center">
  <a href="https://github.com/flint-way/app">
    <img src="docs/hero.svg" alt="Flintway App Hero Banner" width="100%" />
  </a>

  <p align="center">
    <strong>Go-First Wails v3 全能个人数字副驾 —— 全量 Wails IPC 桥接、标准 MCP 进程管理器、个人记忆与待办中枢、剪贴板与目录自动归档管家、桌面动漫伴侣。</strong>
  </p>

  <p align="center">
    <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-1.27+-18181b?style=flat-square&logo=go&logoColor=white" alt="Go 1.27+" /></a>
    <a href="https://wails.io/"><img src="https://img.shields.io/badge/Wails-v3-18181b?style=flat-square" alt="Wails v3" /></a>
    <a href="https://react.dev/"><img src="https://img.shields.io/badge/React-19-18181b?style=flat-square&logo=react&logoColor=white" alt="React 19" /></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-f59e0b?style=flat-square" alt="MIT License" /></a>
    <a href="https://github.com/flint-way/app/stargazers"><img src="https://img.shields.io/github/stars/flint-way/app?style=flat-square&color=18181b&labelColor=27272a" alt="GitHub Stars" /></a>
  </p>

  <p align="center">
    <a href="README.md">English</a> | <strong>简体中文</strong>
  </p>

  <p align="center">
    <a href="#界面与核心场景预览">场景预览</a> ·
    <a href="#桌面端与-web-端差异">桌面端 vs Web</a> ·
    <a href="#系统架构">系统架构</a> ·
    <a href="#快速开始">快速开始</a> ·
    <a href="#原生宿主桥与持久化">原生宿主桥</a> ·
    <a href="#路线图">路线图</a>
  </p>
</div>

---

## 界面与核心场景预览

<p align="center">
  <img src="docs/preview-workspace.svg" alt="Flintway App — 极简个人助手与主人模式" width="100%" />
</p>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="docs/preview-quickbar.svg" alt="Alt+Space Quick-Ask 悬浮速问条" width="100%" />
      <sub><strong>全局悬浮速问条（<code>Alt+Space</code>）</strong> — 随时呼出提问、一键截屏与剪贴板直读</sub>
    </td>
    <td width="50%" align="center">
      <img src="docs/preview-automation.svg" alt="本地 Cron 定时任务与无代码 MCP 中心" width="100%" />
      <sub><strong>本地 Cron 调度 &amp; 无代码 MCP 中心</strong> — 定时任务完成桌面通知与一键能力开关</sub>
    </td>
  </tr>
</table>

---

## Flintway 四仓生态

| 仓库 | 定位 | 仓库地址 |
| :--- | :--- | :--- |
| **`flint-way/core`** | 纯 Go 多智能体内核与 SDK | [github.com/flint-way/core](https://github.com/flint-way/core) |
| **`flint-way/cli`** | 独立纯终端 REPL 与 CLI | [github.com/flint-way/cli](https://github.com/flint-way/cli) |
| **`flint-way/web`** | 沙箱隔离 Web 工作台与 REST/SSE 服务 | [github.com/flint-way/web](https://github.com/flint-way/web) |
| **`flint-way/app`** | Wails v3 原生桌面工作站（**本仓库**） | [github.com/flint-way/app](https://github.com/flint-way/app) |

---

## 桌面端与 Web 端差异

`flint-way/web` 面向浏览器与远程访问做了严格沙箱锁死，而 **`flint-way/app`** 面向本机日常开发，解锁完整桌面与宿主生产力：

| 能力维度 | Flintway App（桌面端） | Flintway Web |
| :--- | :--- | :--- |
| **IPC 与状态架构** | **全量 Wails v3 Service + Events 桥接**（零本地 HTTP 端口、零 `fetch`/SSE、零 `localStorage` 业务状态） | HTTP + SSE + 浏览器存储 |
| **文件系统与 Shell** | 开放全机路径 + 系统 Shell + 后台任务 + 7 阶段 `hooks.json` | 严格锁死在 `WorkDir`，禁用 Shell |
| **窗口质感与交互** | 无边框 Wails v3 Mica 窗口、置顶与多开、`Alt+Space` **Quick-Ask 悬浮条**、可拖拽 **桌面动漫伴侣**（`?mode=pet`，支持靠边隐藏一半与标题栏开关） | 普通浏览器标签页 |
| **标准 MCP 管理器** | Go 进程管理器直连 `stdio` / Streamable HTTP MCP（自动探测 `node`/`npx`/`python`/`uvx`、按需自动安装 `uvx`、一键预设与工具热插拔） | 仅会话内交互 |
| **个人中枢与自动管家** | 本地个人画像、长期记忆、待办联动 Cron 提醒、**剪贴板智能感知浮窗**、**可撤回目录自动归档** | 无 |
| **纯 Go 电脑管家工具** | 电脑体检（`pc_system_info`）、软件与系统控制（`pc_app_control` / `pc_system_control` / `pc_scene_macro`）、屏幕感知、Everything 混合全盘搜文件、纯 Go 读取 `.docx`/`.xlsx`/`.pptx`/`.pdf` | 无 |
| **文件与目录拖拽** | 零拷贝原生系统拖拽（`WindowFilesDropped`），直传真实本地路径 + 增量本地 RAG 知识投喂 | 浏览器上传（限 20MB） |
| **原生系统通知** | 后台等待审批、自动归档或定时任务完成时弹出系统原生 Toast 通知（`Flintway.Desktop`） | 仅页面内提示 |

---

## 系统架构

```mermaid
flowchart LR
    UI["React 极薄视图层 (主界面 / QuickBar / DesktopPet)"] <-->|"Wails v3 Service Bindings (IPC)"| WAILS["Wails v3 Runtime (AssetServer + Events)"]
    WAILS <--> BRIDGE["WailsBridge &amp; Go Services (internal/server + native_bridge.go)"]
    BRIDGE -->|"MCP / Cron / 个人记忆 / 自动归档 / 桌宠状态机"| CORE["github.com/flint-way/core"]
    BRIDGE -->|"托盘 / 热键 / 截屏 / 剪贴板 / 目录监听"| OS["OS 原生宿主"]
```

---

## 快速开始

```bash
# 1. 配置 .env
cat > .env <<'EOF'
BASE_URL=https://openrouter.ai/api/v1
API_KEY=sk-xxx
MODEL=your_default_model
MODELS=backup_model_1,backup_model_2
EOF

# 2. 启动原生桌面应用（Windows 也可直接运行 start.cmd 一键构建前端并启动）
go run .
# Windows 一键启动：
.\start.cmd
```

### 前端开发与构建

```bash
cd frontend
npm install
npm run build    # 构建内嵌产物至 ../internal/ui/assets（供 go run . / go build 使用）
```

---

## 原生宿主桥与持久化

<details>
<summary><strong>点击展开原生桥接能力与本地持久化路径</strong></summary>

### 原生桥接能力（`WailsBridge.CallNative`）

- `window.minimize` / `window.maximize` / `window.close` / `window.pin` / `window.new` / `window.quickbar` / `window.pet` / `window.showMain` — 无边框窗口控制、Quick-Ask 悬浮条、透明置顶桌面动漫伴侣与多开窗口
- `pet.dragStart` / `pet.dragMove` / `pet.dragEnd` / `pet.dock` / `pet.peek` — 角色本体拖拽、屏幕边缘吸附及靠边半隐藏（悬停/任务触发自动探头）
- `screen.capture` — 原生一键截屏并返回 PNG 数据直传多模态提问
- `workspace.pick` / `files.pick` — 调用系统原生目录与附件选择弹窗
- `tray.status` — 根据审批状态实时更新系统托盘悬浮提示
- `notify.send` — 窗口失焦、自动归档或定时任务完成时发送原生系统通知
- `clipboard.read` — 一键读取系统剪贴板到输入框

### 本地持久化路径（`os.UserConfigDir()/flintway/`）

- **窗口与全局应用状态**：`config.json`、`app_state.json`（主题、字号、Pro 模式、会话标签、审批与任务历史）
- **标准 MCP 服务配置**：`mcp_servers.json`
- **个人画像、记忆与待办**：`profile.json`、`memories.json`、`todos.json`
- **自动管家与桌面伴侣**：`schedules.json`、`archive_rules.json`、`archive_history.json`、`pet_state.json`
- **Agent 运行状态与配置**：`~/.flintway/`（会话记录、模型与价目配置、Skills、经验库、审计与轨迹日志）

</details>

---

## 测试与验证

```bash
go vet ./...
go test ./internal/... -count=1
```

## 路线图

- [x] Wails v3 无边框 Mica 半透明窗口、系统托盘、`Alt+Space` 全局热键与多窗口
- [x] 全量 Wails v3 Service + Events IPC 桥接（零本地 HTTP 端口、零 `fetch`/SSE、零 `localStorage`）
- [x] Go 标准 MCP 进程管理器（`stdio` / Streamable HTTP）、个人记忆与待办中枢、剪贴板智能感知与可撤回目录自动归档
- [x] 透明置顶桌面动漫伴侣（`window.pet`）与 Go 行为状态机
- [x] 零拷贝原生文件/文件夹拖拽与原生系统 Toast 通知
- [x] 完整本地宿主运行时（全机路径、Shell、系统工具、`hooks.json`）
- [ ] 跨平台安装包构建（Windows MSIX / macOS `.dmg` / Linux AppImage）
- [ ] GitHub Actions 自动签名发布与端内更新检查

## 参与贡献

欢迎提交 Issue 与 Pull Request！提交前请确保运行通过 `go vet ./...` 与 `go test ./internal/... -count=1`。

## 开源协议

基于 [MIT License](LICENSE) 开源。

## Star History

<a href="https://star-history.com/#flint-way/app&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=flint-way/app&type=Date&theme=dark" />
    <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/svg?repos=flint-way/app&type=Date" />
    <img alt="Star History Chart" src="https://api.star-history.com/svg?repos=flint-way/app&type=Date" />
  </picture>
</a>
