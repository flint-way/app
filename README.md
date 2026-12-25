<p align="center">
  <img src="frontend/public/brand.svg" width="64" height="64" alt="Flintway Logo" />
</p>

<h1 align="center">Flintway App</h1>

<p align="center">
  <strong>Native Wails v3 desktop workspace for Flintway — frameless Mica window, global hotkey, system tray & full local host power.</strong>
</p>

---

## Flintway Ecosystem

| Repository | Role | Link |
| :--- | :--- | :--- |
| **`flint-way/core`** | Pure Go agent kernel & SDK | [github.com/flint-way/core](https://github.com/flint-way/core) |
| **`flint-way/cli`** | Standalone terminal REPL & CLI | [github.com/flint-way/cli](https://github.com/flint-way/cli) |
| **`flint-way/web`** | Sandboxed Web workspace & REST/SSE server | [github.com/flint-way/web](https://github.com/flint-way/web) |
| **`flint-way/app`** | Native Wails v3 desktop app (this repo) | [github.com/flint-way/app](https://github.com/flint-way/app) |

---

## Desktop Capabilities

- **Full Local Host Power**: Unrestricted filesystem access, system shell execution, background tasks, clipboard, open-target, and `hooks.json` lifecycle hooks (`internal/runtime/runtime.go`).
- **Wails v3 Native Shell**: Frameless translucent window with Windows Mica backdrop, persisted window size/pin/workspace state (`%AppData%\flintway\config.json`), and multi-window support.
- **System Tray & Global Hotkey**: Minimize to tray on close, `Alt+Space` global toggle, dynamic tray tooltip status, and native OS toast notifications for approvals and completion.
- **Zero-Copy File Drop**: Native OS file/folder drag-and-drop passes real local paths directly to the workspace without browser upload overhead.

---

## Quick Start

```bash
# 1. Configure .env
cat > .env <<'EOF'
BASE_URL=https://openrouter.ai/api/v1
API_KEY=sk-xxx
MODEL=your_default_model
EOF

# 2. Run desktop app
go run .
```

## Frontend Development

The embedded UI lives in `frontend/` (React 19 + Vite 6 + Tailwind 4 + Radix) and compiles into `internal/ui/assets/` via `go:embed`.

```bash
cd frontend
npm install
npm run build    # Rebuild embedded assets before `go build`
```

## Verification

```bash
go vet ./...
go test ./internal/... -count=1
```