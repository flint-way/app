<div align="center">
  <img src="docs/hero.svg" alt="flintway app" width="100%" />

  <p>
    <strong>A native Wails v3 personal AI workstation — pure IPC bridge, standard MCP manager, local memory &amp; automation hub, and desktop companion.</strong>
  </p>

  <p>
    <strong>English</strong> · <a href="README.zh-CN.md">简体中文</a> · <a href="docs/DESIGN.md">Design</a>
  </p>
</div>

## Quick Start

Requires Go 1.27+ (and Node.js 20+ for rebuilding the embedded frontend).

```bash
cat > .env <<'EOF'
BASE_URL=<your-openai-compatible-endpoint>
API_KEY=sk-xxx
MODEL=your_default_model
MODELS=backup_model_1,backup_model_2
EOF

go run .
```

On Windows, run `.\start.cmd` to build the frontend assets and launch in one step.

## Capabilities

| Capability | Details |
| :--- | :--- |
| **Pure Wails v3 IPC** | Full Wails v3 Service + Events bridge with zero local HTTP port, zero `fetch`/SSE, and zero `localStorage` business state. |
| **Native Desktop UX** | Frameless Mica translucent window, pin-on-top, multi-window, `Alt+Space` Quick-Ask floating bar, system tray, native OS toast alerts, and zero-copy OS file/folder drag-and-drop. |
| **Standard MCP Manager** | Go-managed `stdio` and Streamable HTTP MCP lifecycle with automatic `node`/`npx`/`python`/`uvx` detection, on-demand `uvx` install, 1-click presets, and live tool mounting. |
| **Personal Hub & Automation** | Local-first profile, long-term memories, todos linked to local Cron reminders, clipboard watcher, and undoable auto folder archiver. |
| **Pure-Go PC Tools** | System health (`pc_system_info`), app/system control & scene macros (`pc_app_control`, `pc_system_control`, `pc_scene_macro`), screen capture, hybrid Everything file search, and pure-Go `.docx`/`.xlsx`/`.pptx`/`.pdf` reader. |
| **Desktop Companion** | Transparent always-on-top anime companion (`?mode=pet`) driven by a Go behavioral state machine with direct dragging, screen-edge snapping, and hover peek. |

## Native Bridge & Storage

| Surface | Details |
| :--- | :--- |
| **Window & Companion** | `window.minimize`, `window.maximize`, `window.close`, `window.pin`, `window.new`, `window.quickbar`, `window.pet`, `window.showMain`, plus `pet.drag*`, `pet.dock`, `pet.peek`. |
| **Host OS Actions** | `screen.capture`, `workspace.pick`, `files.pick`, `tray.status`, `notify.send`, `clipboard.read` via `WailsBridge.CallNative`. |
| **App State** | `os.UserConfigDir()/flintway/`: `config.json`, `app_state.json`, `mcp_servers.json`, `profile.json`, `memories.json`, `todos.json`, `schedules.json`, `archive_*.json`, `pet_state.json`. |
| **Kernel State** | `~/.flintway/`: sessions, models, pricing, skills, experiences, audit, and trace logs. |

See [Design](docs/DESIGN.md) for architecture and phase specifications.

## Development

```bash
go vet ./...
go test ./internal/... -count=1

cd frontend && npm install && npm run build
```

## License

[MIT](LICENSE)
