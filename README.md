<div align="center">
  <a href="https://github.com/flint-way/app">
    <img src="docs/hero.svg" alt="Flintway App Hero Banner" width="100%" />
  </a>

  <p align="center">
    <strong>Native Wails v3 desktop workspace for Flintway — frameless Mica translucent window, global <code>Alt+Space</code> hotkey, system tray, zero-copy file drop, and full local host capabilities.</strong>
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
| **Filesystem & Shell** | Unrestricted host paths + system shell + background tasks + `hooks.json` | Confined to `WorkDir`, no shell |
| **Window & Backdrop** | Frameless translucent Wails v3 window with Windows Mica backdrop, pin-on-top & multi-window | Standard browser tab |
| **System Tray & Hotkey** | Minimize-to-tray on close, live tray tooltip, `Alt+Space` **Quick-Ask Floating Bar** (`?mode=quickbar`) & native screenshot capture | None |
| **File Drag & Drop** | Zero-copy native OS file/folder drop passing real filesystem paths (`WindowFilesDropped`) + incremental local RAG | Browser upload (20MB cap) |
| **Automation & UI** | Local Cron scheduler (`schedules.json`) with OS toast alerts, No-Code MCP Hub presets, Minimalist Assistant + **Pro Workbench** toggle | Manual session-only |
| **OS Notifications** | Native desktop toast alerts (`Flintway.Desktop`) when approvals or tasks finish in background | Browser toast only |

---

## Architecture

```mermaid
flowchart LR
    SHELL["Wails v3 Native Shell (Mica Window / Tray / Alt+Space / File Drop / Toast)"] <-->|"GET/POST /api/native/*"| BRIDGE["WithHost Native Bridge (native_bridge.go)"]
    SHELL -->|"Webview URL (127.0.0.1:0)"| SRV["Local HTTP+SSE Server (internal/server + ui)"]
    BRIDGE --> SRV
    SRV -->|"Run / Approve / Replay"| RT["Desktop Host Runtime (Unrestricted FS + Shell + OS Tools)"]
    RT -->|"EventBus & InteractionHandler"| CORE["github.com/flint-way/core"]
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

# 2. Launch native desktop app
go run .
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

### Native Bridge Actions (`/api/native/call`)

- `window.minimize` / `window.maximize` / `window.close` / `window.pin` / `window.new` / `window.quickbar` / `window.showMain` — Frameless window controls, Quick-Ask floating bar, and multi-window spawning
- `screen.capture` — Native primary-screen capture returning PNG data URL for multimodal Q&A
- `workspace.pick` — Native OS folder picker dialog
- `tray.status` — Live system tray tooltip updates for pending approvals
- `notify.send` — Native OS toast notifications when window is unfocused or scheduled jobs finish
- `clipboard.read` — Read host clipboard directly into composer

### Local Persisted State

- **Window & Last Workspace**: `%AppData%\flintway\config.json` (Windows) / `os.UserConfigDir()/flintway/config.json`
- **Local Cron Schedules**: `%AppData%\flintway\schedules.json` (Windows) / `os.UserConfigDir()/flintway/schedules.json`
- **Agent State & Config**: `~/.flintway/` (sessions, models, pricing, skills, experiences, audit & trace logs)

</details>

---

## Verification

```bash
go vet ./...
go test ./internal/... -count=1
```

## Roadmap

- [x] Frameless Wails v3 Mica window, system tray, `Alt+Space` global hotkey & multi-window support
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
