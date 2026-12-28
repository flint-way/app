<div align="center">
  <img src="docs/hero.svg" alt="flint-way/app — a personal assistant that lives on your desktop" width="100%" />

  <h1>Why does your AI assistant clock out when you close the window?</h1>

  <p><strong>flint-way/app is an always-on desktop assistant: close the main window and it stays in your tray and desktop pet — asking first, reaching out proactively, interruptible anytime.</strong></p>
  <p>Native Windows / macOS desktop app (Wails v3), powered by the <a href="https://github.com/flint-way/core">flint-way/core</a> kernel, with data kept on your machine.</p>

  <p>
    <strong>English</strong> · <a href="README.zh-CN.md">简体中文</a> · <a href="https://github.com/flint-way/core">core kernel</a> · <a href="docs/DESIGN.md">Design</a> · <a href="#quick-start">Quick Start</a>
  </p>
</div>

---

## Where chat-only agents fall short

- **Close the window, and it's gone.** Did the task finish? Was something due? Nobody's keeping track — you have to come back and check.
- **It starts before the request is clear.** One vague sentence from you, and it confidently builds the wrong thing.
- **When it goes off track, you wait.** Either let it run to the end, or kill it and start over.
- **It never speaks first.** Task done, morning brief due, something important copied to your clipboard — silence.
- **Your memory lives on someone else's server.** What it remembers about you isn't yours to control.

flint-way/app turns the agent from "a chat window" into "a partner living on your desktop": always running in the background, visibly working, able to reach you — and kept on a leash.

## What it does

### ❓ Asks first, then acts

Turn on "ask first" and it won't jump straight in: it breaks your vague request into open decisions and asks one question at a time — with options, plain-language explanations, and why it's asking. Then it sums up a requirements brief and a **plan checklist**; execution starts only after your OK. In a hurry? Hit "just do it" to skip. Unfamiliar territory becomes navigable, one question at a time.

### 📣 Reaches out to you: always-on + proactive wake-up

Closing the main window doesn't quit the app — it stays resident in the tray. Schedules (cron), events, and finished background tasks can wake it up to work; results pass a disturbance gate (quiet hours, dedup, rate limits) and are delivered via **native toast, tray, pet speech bubbles**, and the chat stream. Add the morning brief, health checks, and todo-linked reminders: this is an assistant that keeps things in mind.

### 🔔 The bell, top-right: task status at a glance

What's running in the background, for how long, and what just finished — one click on the bell shows it. Running tasks can be cancelled; clicking jumps to the conversation. No bloated notification center — just the two questions you actually ask: **is it still running? Is it done?**

### 🔥 The spark-blob pet: the agent itself, on your desktop

A round little spark blob lives on your desktop — not a decorative skin, but **the agent's own avatar**: thinking, working, waiting for your approval, done or failed, its face and flame sync in real time. Proactive messages pop up as its speech bubbles; click a bubble (or the blob) to open the main window at the right conversation. Close the window — it stays. Draggable, edge-snapping, peeking.

### 🖐️ Interrupt anytime: master-mode preemption

Mid-task, one sentence redirects or stops it — no waiting for the run to finish. `Alt+Space` summons the Quick-Ask floating bar from any app: ask, get an answer, move on.

### 🛡️ Safe to let it act: plain-language approvals + policy & rollback

It can genuinely operate your computer: PC tools (system health, app/system control, scene macros, screenshots, full-disk search, pure-Go docx/xlsx/pptx/pdf reading), MCP tools, and file archiving. Risky actions ask first — approval cards speak plain language, not raw JSON; four-level policy gates execution, writes can be dry-run and rolled back. Generated Markdown / HTML previews inline, no copy-pasting elsewhere.

### 🔒 Local-first: memory and data stay on your machine

Long-term memory, profile, todos, sessions, and audit logs live locally (SQLite + your config directory); model APIs are called directly from your machine to the endpoint you configure. Clipboard watching and undoable folder archiving happen locally too. No account, no relay server touching your conversations.

### 🧩 MCP manager: plug in tools as you go

Standard MCP process management over stdio and Streamable HTTP, with automatic `node`/`npx`/`python`/`uvx` detection, one-click presets, and hot-pluggable tools. Want a new capability? Plug in an MCP server.

## vs. chat-only agents

| | Chat-only agent (web/chat window) | **flint-way/app** |
| :--- | :--- | :--- |
| After you close the window | Gone — tasks and reminders with it | ✅ Resident in tray, keeps working, reaches you on time |
| Initiative | Waits for you to speak | ✅ cron/event/task-done wake-ups via toast/tray/bubbles |
| Unclear requests | Starts immediately, redo if wrong | ✅ Interview + plan checklist, runs after your OK |
| Goes off track | Wait it out or kill & restart | ✅ Interrupt, redirect, or stop anytime |
| Background task visibility | No idea where it stands | ✅ Top-right bell: running + completion alerts |
| Desktop presence | A browser tab | ✅ Spark-blob pet avatar, live status sync |
| Ability to act | Mostly read-only Q&A | ✅ PC tools + MCP, plain-language approvals, rollback |
| Where data lives | The provider's servers | ✅ Local SQLite + config dir, direct model calls |

Siblings: [web](https://github.com/flint-way/web) (zero-install in browser), [cli](https://github.com/flint-way/cli) (terminal engineering), [core](https://github.com/flint-way/core) (embeddable Go kernel). The app is the only one that **stays resident and pushes proactively**.

## Architecture

<img src="docs/architecture.svg" alt="flint-way/app layered architecture: desktop surfaces, Wails shell, core kernel, external & local data" width="100%" />

Surfaces (main window/bell, Quick-Ask, pet, tray/toast) talk over Wails v3 IPC (zero local HTTP port) to the Go desktop shell: the local personal hub (memory/todos/cron/clipboard/morning brief), MCP manager, and PC tools live there; interview, proactive wake-up, preemption, and policy come from the core kernel; model APIs are called directly, data lands in local SQLite. The UI shares the web app's dark-zinc + amber design language. See the [design doc](docs/DESIGN.md) for details.

## Quick Start

Requires Go 1.27+; Node.js 20+ if you rebuild the embedded frontend. Runs on Windows and macOS.

Create `.env` in the repo root (any OpenAI-compatible endpoint):

```bash
cat > .env <<'EOF'
BASE_URL=<your-openai-compatible-endpoint>
API_KEY=sk-xxx
MODEL=your_default_model
MODELS=backup_model_1,backup_model_2
EOF

go run .
```

On Windows, the one-step script builds the frontend and launches the app:

```bat
.\start.cmd
```

Build the frontend manually:

```bash
cd frontend && npm install && npm run build
```

After launch: `Alt+Space` for Quick-Ask; closing the main window leaves it in the tray with the pet on your desktop; the top-right bell shows running tasks.

## Who it's for / not for

**For you, if:**

- you want an assistant that keeps working after the window closes and reaches out on schedule;
- your requests are often fuzzy, and you'd rather it ask and plan before acting;
- you're willing to let it operate your machine (files, apps, MCP tools) with approvals and rollback as guardrails;
- you care that memory and data stay on your machine, not behind a third party.

**Not for you, if:**

- you just want a zero-install web experience — see [web](https://github.com/flint-way/web);
- you mainly do terminal engineering and CI integration — see [cli](https://github.com/flint-way/cli);
- you need multi-user accounts or team collaboration — this is a single-machine personal assistant;
- you don't want any resident process — proactive wake-up requires it to stay running.

## TODO

- [ ] Prebuilt Windows / macOS installers (no Go toolchain needed)
- [ ] macOS tray, toast, and global-hotkey polish on real hardware (parity with Windows)
- [ ] Resume interrupted interviews; browse proactive-message history
- [ ] Visual config for proactive triggers/gates (quiet hours, rate limits)
- [ ] More pet expressions and interactions (state-machine interface is ready)

### Candidate features (unscheduled directions)

> The app today centers on chat + automation hub. These are candidate directions, not commitments — open an issue to vote:

- [ ] Calendar / email: schedule awareness, mail summaries, todo extraction
- [ ] File butler: downloads cleanup, duplicate removal, visual archiving rules
- [ ] Meeting notes: transcription, decisions and action items into todos
- [ ] Goal tracking: long-term goal breakdown, periodic reviews, proactive follow-ups
- [ ] Knowledge base: local document indexing and cross-session retrieval, tied into memory
- [ ] Browser companion: ask about the current page (Quick-Ask enhanced)
- [ ] Multi-device sync: memory/todos across your own devices (still no third party)

## Development

```bash
go vet ./...
go test ./internal/... -count=1

cd frontend && npm install && npm run build
```

> Full desktop builds need the Wails v3 platform environment (local Windows/macOS); the `internal` packages compile and test anywhere.

## License

[MIT](LICENSE)
