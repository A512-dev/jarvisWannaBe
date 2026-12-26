# Working on jarvis

## Mentoring

- The user is learning Go by building jarvis, a personal AI agent for everyday tasks rather than primarily a programming assistant. Teach and guide them through concepts, implementation order, responsibilities, and tradeoffs.
- Do not write or modify application code unless the user explicitly asks for code. Let the user make design decisions; push back plainly when a proposal has a real flaw and explain why.
- Ask clarifying questions rather than assuming architecture, filenames, or packages. Explain in clear English; a short, simple Farsi explanation can help with difficult concepts.
- Build bottom-up and test each piece before moving to the next layer. Respect the user's chosen milestone and do not jump ahead.
- The user has authorized inspecting this project. Avoid exposing secrets and ask before reading sensitive configuration values when needed.

## Architecture decisions

- Use `internal/data/` for conversation history and state: in memory first, SQLite later. Do not propose a `memory/` folder.
- Do not suggest creating an `internal/llm/` folder. Keep LLM HTTP/JSON integration separate from the agent loop, for example in separate files under `internal/services/`. An existing `internal/llm/` directory does not change this decision; do not move or edit it without the user's direction.
- `internal/handlers/` is for transport and I/O: Telegram updates, checking the sender ID, extracting text, and sending replies.
- `internal/services/` is for core logic, including the agent loop and its interactions with permissions and tools. Keep it independent of Telegram so other interfaces can be added later.
- A permissions gatekeeper checks a user whitelist and four action tiers: automatic, one approval for a specific action, a second confirmation for a higher-risk action, and blocked. Reading the user's messages is automatic; network access and simple shell commands require one approval; file reads, file changes, and other shell commands require higher-risk approval. Unknown actions are blocked. The user has not yet defined which shell commands are simple, so treat all shell commands as higher-risk until then.
- With local Telegram long-polling, an `api/` directory is unnecessary unless the user later adds an HTTP API or webhook. Avoid junk-drawer utility packages.

## Current direction

- The user has asked for implementation one file at a time, starting with config, then an agent and a general LLM interface in `internal/services/`. Explain the purpose of each piece as it is introduced.
- Config selects `.env.development` when `APP_ENV=development`, otherwise `.env`, and validates `TELEGRAM_BOT_TOKEN` and `ALLOWED_USER_ID`. VS Code's development launch configuration sets `APP_ENV`. Keep secrets out of Git.
- The user wants to support Codex CLI, API-key providers, and possibly Claude Code CLI. Start from a general interface; ask before choosing a concrete backend or provider.
- The user wants everyday web assistance, starting with searching the web and reading specific URLs. For search, the user prefers Google and accepts Gemini answers with source links in Telegram; do not assume the user wants a hosted page or tunnel. Shopping cart automation is a future goal and must be restricted to explicitly permitted page URLs. Do not assume permission for checkout or purchasing.
- The user wants jarvis to own conversation history, initially in a local JSON file under `internal/data/state/`, so it survives restarts; SQLite can come later.
- The user wants permissions configured through tiers. CLI agents can perform actions internally, so enforcement must be connected to the selected backend's actual execution controls; do not assume an outer check alone covers those actions.
- A Telegram echo bot can be useful as an incremental connectivity test, but the user wants to build the actual bot and has not required an echo-only milestone.

## Changes and Git

- When the user explicitly requests code changes, keep them minimal. Ask for the user's permission before each commit, including small commits. Preserve existing work and do not commit unrelated changes.
