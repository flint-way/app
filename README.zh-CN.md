<div align="center">
  <img src="docs/hero.svg" alt="flintway app" width="100%" />

  <p>
    <strong>基于 Wails v3 的原生个人 AI 桌面工作站 —— 全量 IPC 桥接、标准 MCP 进程管理、本地记忆与自动化中枢、桌面伴侣。</strong>
  </p>

  <p>
    <a href="README.md">English</a> · <strong>简体中文</strong> · <a href="docs/DESIGN.md">设计文档</a>
  </p>
</div>

## 快速开始

需要 Go 1.27+（如需重新构建内嵌前端，需要 Node.js 20+）。

```bash
cat > .env <<'EOF'
BASE_URL=<your-openai-compatible-endpoint>
API_KEY=sk-xxx
MODEL=your_default_model
MODELS=backup_model_1,backup_model_2
EOF

go run .
```

Windows 下也可直接运行 `.\start.cmd`，一键构建前端资源并启动桌面端。

## 核心能力

| 能力 | 说明 |
| :--- | :--- |
| **全量 Wails v3 IPC** | 纯 Wails v3 Service + Events 桥接，零本地 HTTP 端口、零 `fetch`/SSE、零 `localStorage` 业务状态。 |
| **原生桌面交互** | 无边框 Mica 半透明窗口、置顶与多开、`Alt+Space` Quick-Ask 悬浮速问条、系统托盘、原生系统 Toast 通知，以及零拷贝原生文件/文件夹拖拽。 |
| **标准 MCP 管理器** | Go 进程管理器直连 `stdio` 与 Streamable HTTP MCP，自动探测 `node`/`npx`/`python`/`uvx`、按需安装 `uvx`、支持一键预设与工具热插拔。 |
| **个人中枢与自动管家** | 本地个人画像、长期记忆、待办联动本地 Cron 提醒、剪贴板智能感知浮窗，以及可撤回目录自动归档。 |
| **纯 Go 电脑管家工具** | 电脑体检（`pc_system_info`）、软件/系统控制与场景宏（`pc_app_control`、`pc_system_control`、`pc_scene_macro`）、一键截屏、Everything 混合全盘搜索、纯 Go 读取 `.docx`/`.xlsx`/`.pptx`/`.pdf`。 |
| **桌面伴侣** | 透明置顶桌面动漫伴侣（`?mode=pet`），由 Go 行为状态机驱动，支持直接拖拽、屏幕边缘吸附与靠边半隐藏探头。 |

## 原生桥接与本地存储

| 维度 | 说明 |
| :--- | :--- |
| **窗口与桌宠控制** | `window.minimize` / `maximize` / `close` / `pin` / `new` / `quickbar` / `pet` / `showMain`，以及 `pet.drag*` / `dock` / `peek`。 |
| **宿主原生能力** | 通过 `WailsBridge.CallNative` 提供 `screen.capture`、`workspace.pick`、`files.pick`、`tray.status`、`notify.send`、`clipboard.read`。 |
| **应用持久化状态** | `os.UserConfigDir()/flintway/`：`config.json`、`app_state.json`、`mcp_servers.json`、`profile.json`、`memories.json`、`todos.json`、`schedules.json`、`archive_*.json`、`pet_state.json`。 |
| **内核运行状态** | `~/.flintway/`：会话记录、模型与价目配置、Skills、经验库、审计与轨迹日志。 |

完整架构与阶段设计见 [设计文档](docs/DESIGN.md)。

## 开发与验证

```bash
go vet ./...
go test ./internal/... -count=1

cd frontend && npm install && npm run build
```

## 开源协议

[MIT](LICENSE)
