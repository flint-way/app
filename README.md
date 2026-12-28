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

### 🔥 The ember-orb pet: the agent itself, on your desktop

A single floating amber ember lives on your desktop — no face, no limbs, not a decorative skin but **the agent's own avatar**: a glowing core, fire-grain slowly flowing across its surface, breathing light. Thinking stretches its flame, working throws rising sparks, waiting for your approval flares it tall with an amber blink, done bursts a ring of sparks, failure cools it to dark red. Proactive messages pop up as glass speech bubbles; click a bubble (or the orb) to open the main window at the right conversation. Close the window — it stays. Draggable with squash-and-rebound physics, edge-snapping, peeking.

### 🖐️ Interrupt anytime: master-mode preemption

Mid-task, one sentence redirects or stops it — no waiting for the run to finish. `Alt+Space` summons the Quick-Ask floating bar from any app: ask, get an answer, move on.

### 🛡️ Safe to let it act: plain-language approvals + policy & rollback

It can genuinely operate your computer: PC tools (system health, app/system control, scene macros, screenshots, full-disk search, pure-Go docx/xlsx/pptx/pdf reading), MCP tools, and file archiving. Risky actions ask first — approval cards speak plain language, not raw JSON; four-level policy gates execution, writes can be dry-run and rolled back. Generated Markdown / HTML previews inline, no copy-pasting elsewhere.

### 🔒 Local-first: memory and data stay on your machine

Long-term memory, profile, todos, sessions, and audit logs live locally (SQLite + your config directory); model APIs are called directly from your machine to the endpoint you configure. Clipboard watching and undoable folder archiving happen locally too. No account, no relay server touching your conversations.

### 🧩 MCP ecosystem: market, OAuth, per-tool permissions

Standard MCP process management over stdio and Streamable HTTP, with automatic `node`/`npx`/`python`/`uvx` detection and hot-pluggable tools — plus a market (search, categories, risk labels, one-click install), remote-server OAuth (PKCE, tokens encrypted locally), per-tool permissions (allow / ask-first / disabled, enforced before the model ever sees a disabled tool), and health checks with auto-reconnect. Services arrive through community MCP servers; the slot is the ecosystem.

### ⏰ Automation: say it once, it runs itself

"Every day at 9, summarize my GitHub activity" — natural-language schedules with an editable parse preview, event triggers (file changes, clipboard, app launch), and one-click recipes (morning brief, downloads cleanup suggestions, clipboard digest, GitHub digest). Tasks run in the background with your memory in tow; results land in the bell and the pet bubble, gated by quiet hours.

### 👁️ Perception + memory: it knows what you're doing — only if you let it

Opt-in, off by default, per-signal switches: foreground app, clipboard context, and screen-look on explicit request, with a sensitive-app blacklist (password managers, banking) and one-tap pause. What it learns goes through a review queue you can inspect, correct, or delete; recalled memory rides the message tail, never the stable prefix, so editing memory doesn't break prompt cache.

## vs. chat-only agents

| | Chat-only agent (web/chat window) | **flint-way/app** |
| :--- | :--- | :--- |
| After you close the window | Gone — tasks and reminders with it | ✅ Resident in tray, keeps working, reaches you on time |
| Initiative | Waits for you to speak | ✅ cron/event/task-done wake-ups via toast/tray/bubbles |
| Unclear requests | Starts immediately, redo if wrong | ✅ Interview + plan checklist, runs after your OK |
| Goes off track | Wait it out or kill & restart | ✅ Interrupt, redirect, or stop anytime |
| Background task visibility | No idea where it stands | ✅ Top-right bell: running + completion alerts |
| Desktop presence | A browser tab | ✅ Ember-orb pet avatar, live status sync |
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
- [ ] Automation: foreground-app triggers, visual file-watch picker, per-task gate overrides
- [ ] More pet interactions (ember-orb state machine is ready: 10 states in flame & light)
- [ ] Scenario templates: one-click project templates (trip / renovation / quarterly report / moving) with instructions, todos and automations ready to go
- [ ] Data export & privacy page: export all local data (chats/memory/todos/settings) in one click, see exactly what is stored and delete any of it
- [ ] Auto-update + crash recovery: background update checks; restore unfinished tasks and chat state after a crash
- [ ] MCP ecosystem polish: macOS Keychain for OAuth tokens (today: 0600 file; Windows uses DPAPI), provider revoke on disconnect, core tool-registry unregister so disabled tools vanish without restart
- [ ] Perception + memory: verify macOS foreground/screen permissions on real hardware; pet-menu / global-hotkey screen-look trigger (panel button ships first)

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
