<div align="center">
  <a href="https://github.com/flint-way/app">
    <img src="docs/hero.svg" alt="Flintway App Hero Banner" width="100%" />
  </a>

  <p align="center">
    <strong>Go-First Wails v3 Personal AI Assistant — Pure Wails IPC bridge, Standard MCP Process Manager, Personal Memory &amp; Todos Hub, Clipboard &amp; Folder Auto-Archiver, and Desktop Anime Companion.</strong>
  </p>

  <p align="center">
    <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-1.27+-18181b?style=flat-square&logo=go&logoColor=white" alt="Go 1.27+" /></a>
    <a href="https://wails.io/"><img src="https://img.shields.io/badge/Wails-v3-18181b?style=flat-square" alt="Wails v3" /></a>
    <a href="https://react.dev/"><img src="https://img.shields.io/badge/React-19-18181b?style=flat-square&logo=react&logoColor=white" alt="React 19" /></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-f59e0b?style=flat-square" alt="MIT License" /></a>
    <a href="https://github.com/flint-way/app/stargazers"><img src="https://img.shields.io/github/stars/flint-way/app?style=flat-square&color=18181b&labelColor=27272a" alt="GitHub Stars" /></a>
  </p>

  <p align="center">
    <strong>English</strong> | <a href="README.zh-CN.md">简体中文</a>
  </p>

  <p align="center">
    <a href="#visual-showcase">Showcase</a> ·
    <a href="#desktop-vs-web">Desktop vs. Web</a> ·
    <a href="#architecture">Architecture</a> ·
    <a href="#quick-start">Quick Start</a> ·
    <a href="#native-bridge--storage">Native Bridge</a> ·
    <a href="#roadmap">Roadmap</a>
  </p>
</div>

---

## Visual Showcase

<p align="center">
  <img src="docs/preview-workspace.svg" alt="Flintway App — Minimalist Workspace &amp; Master Mode" width="100%" />
</p>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="docs/preview-quickbar.svg" alt="Alt+Space Quick-Ask Floating Bar" width="100%" />
      <sub><strong>Global Quick-Ask Bar (<code>Alt+Space</code>)</strong> — Instant prompt, screenshot capture, and clipboard Q&amp;A</sub>
    </td>
    <td width="50%" align="center">
      <img src="docs/preview-automation.svg" alt="Local Cron Scheduler &amp; No-Code MCP Hub" width="100%" />
      <sub><strong>Local Cron &amp; No-Code MCP Hub</strong> — Scheduled briefings with OS notifications &amp; 1-click presets</sub>
    </td>
  </tr>
</table>

---

## Flintway Ecosystem

| Repository | Role | Link |
| :--- | :--- | :--- |
| **`flint-way/core`** | Pure Go agent kernel & SDK | [github.com/flint-way/core](https://github.com/flint-way/core) |
| **`flint-way/cli`** | Standalone terminal REPL & CLI | [github.com/flint-way/cli](https://github.com/flint-way/cli) |
| **`flint-way/web`** | Sandboxed Web workspace & REST/SSE server | [github.com/flint-way/web](https://github.com/flint-way/web) |
| **`flint-way/app`** | Native Wails v3 desktop app (**this repo**) | [github.com/flint-way/app](https://github.com/flint-way/app) |

---

## Desktop vs. Web

While `flint-way/web` is strictly sandboxed for browser exposure, **`flint-way/app`** is built for full local workstation productivity:

| Capability | Flintway App (Desktop) | Flintway Web |
| :--- | :--- | :--- |
| **IPC & State Architecture** | **Pure Wails v3 Service + Events bridge** (zero local HTTP port, zero `fetch`/SSE, zero `localStorage` business state) | HTTP + SSE + browser storage |
| **Filesystem & Shell** | Unrestricted host paths + system shell + background tasks + `hooks.json` | Confined to `WorkDir`, no shell |
| **Window & Backdrop** | Frameless translucent Wails v3 Mica window, pin-on-top, multi-window, `Alt+Space` **Quick-Ask Bar**, &amp; draggable **Desktop Anime Companion** (`?mode=pet` with screen-edge half-hide &amp; titlebar toggle) | Standard browser tab |
| **Standard MCP Manager** | Go-managed `stdio` &amp; Streamable HTTP MCP lifecycle (`node`/`npx`/`python`/`uvx` detection, auto on-demand `uvx` install, 1-click presets &amp; live tool mounting) | Manual session-only |
| **Personal Hub & Automation** | Local-first Profile, Long-Term Memories, Todos + Cron reminders, **Clipboard Watcher**, &amp; **Undoable Auto Folder Archiver** | None |
| **Pure-Go PC Butler Tools** | PC Health (`pc_system_info`), App &amp; System Control (`pc_app_control` / `pc_system_control` / `pc_scene_macro`), Screen Inspect, Hybrid Everything File Search, &amp; Pure-Go `.docx`/`.xlsx`/`.pptx`/`.pdf` Reader | None |
| **File Drag & Drop** | Zero-copy native OS file/folder drop passing real filesystem paths (`WindowFilesDropped`) + incremental local RAG | Browser upload (20MB cap) |
| **OS Notifications** | Native desktop toast alerts (`Flintway.Desktop`) when approvals, archives, or scheduled jobs finish | Browser toast only |

---

## Architecture

```mermaid
flowchart LR
    UI["React Thin UI (Workspace / QuickBar / DesktopPet)"] <-->|"Wails v3 Service Bindings (IPC)"| WAILS["Wails v3 Runtime (AssetServer + Events)"]
    WAILS <--> BRIDGE["WailsBridge &amp; Go Services (internal/server + native_bridge.go)"]
    BRIDGE -->|"MCP / Cron / Memory / Archiver / Pet State"| CORE["github.com/flint-way/core"]
    BRIDGE -->|"Tray / Hotkey / Screen / Clipboard / FS Watcher"| OS["OS Native Host"]
```

---

## Quick Start

```bash
# 1. Configure .env
cat > .env <<'EOF'
BASE_URL=https://openrouter.ai/api/v1
API_KEY=sk-xxx
MODEL=your_default_model
MODELS=backup_model_1,backup_model_2
EOF

# 2. Launch native desktop app (or run start.cmd on Windows to build frontend + launch)
go run .
# Windows one-click launcher:
.\start.cmd
```

### Frontend Development

```bash
cd frontend
npm install
npm run build    # Rebuild embedded assets into ../internal/ui/assets before `go run .` or `go build`
```

---

## Native Bridge & Storage

<details>
<summary><strong>Click to expand native bridge actions &amp; persisted local paths</strong></summary>

### Native Bridge Actions (`WailsBridge.CallNative`)

- `window.minimize` / `window.maximize` / `window.close` / `window.pin` / `window.new` / `window.quickbar` / `window.pet` / `window.showMain` — Frameless window controls, Quick-Ask floating bar, transparent Desktop Anime Companion, and multi-window spawning
- `pet.dragStart` / `pet.dragMove` / `pet.dragEnd` / `pet.dock` / `pet.peek` — Direct character dragging, screen-edge snapping, and automatic half-hide with hover/activity pop-out
- `screen.capture` — Native primary-screen capture returning PNG data URL for multimodal Q&A
- `workspace.pick` / `files.pick` — Native OS folder and attachment picker dialogs
- `tray.status` — Live system tray tooltip updates for pending approvals
- `notify.send` — Native OS toast notifications when window is unfocused or scheduled/archive jobs finish
- `clipboard.read` — Read host clipboard directly into composer

### Local Persisted State (`os.UserConfigDir()/flintway/`)

- **Window & App State**: `config.json`, `app_state.json` (theme, scale, Pro mode, session tabs, approval &amp; task history)
- **Standard MCP Servers**: `mcp_servers.json`
- **Personal Hub**: `profile.json`, `memories.json`, `todos.json`
- **Automation & Companion**: `schedules.json`, `archive_rules.json`, `archive_history.json`, `pet_state.json`
- **Agent Kernel State**: `~/.flintway/` (sessions, models, pricing, skills, experiences, audit &amp; trace logs)

</details>

---

## Verification

```bash
go vet ./...
go test ./internal/... -count=1
```

## Roadmap

- [x] Frameless Wails v3 Mica window, system tray, `Alt+Space` global hotkey & multi-window support
- [x] Pure Wails v3 Service + Events IPC bridge (zero local HTTP port, zero `fetch`/SSE, zero `localStorage`)
- [x] Go Standard MCP Process Manager (`stdio` &amp; Streamable HTTP), Personal Memory/Todos Hub, Clipboard Watcher &amp; Undoable Auto Folder Archiver
- [x] Transparent Always-On-Top Desktop Anime Companion (`window.pet`) with Go behavioral state machine
- [x] Zero-copy native OS file/folder drag-and-drop & desktop toast notifications
- [x] Full local host runtime (`UnrestrictedFS`, shell, OS tools, `hooks.json`)
- [ ] Cross-platform installer packaging (Windows MSIX / macOS `.dmg` / Linux AppImage)
- [ ] Auto-updater & signed release binaries via GitHub Actions

## Contributing

Issues and Pull Requests are welcome! Please run `go vet ./...` and `go test ./internal/... -count=1` before submitting.

## License

Licensed under the [MIT License](LICENSE).

## Star History

<a href="https://star-history.com/#flint-way/app&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=flint-way/app&type=Date&theme=dark" />
    <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/svg?repos=flint-way/app&type=Date" />
    <img alt="Star History Chart" src="https://api.star-history.com/svg?repos=flint-way/app&type=Date" />
  </picture>
</a>
