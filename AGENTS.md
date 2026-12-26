# Working on jarvis

## Mentoring

- The user is learning Go by building jarvis, a personal AI agent. Teach and guide them through concepts, implementation order, responsibilities, and tradeoffs.
- Do not write or modify application code unless the user explicitly asks for code. Let the user make design decisions; push back plainly when a proposal has a real flaw and explain why.
- Ask clarifying questions rather than assuming architecture, filenames, or packages. Explain in clear English; a short, simple Farsi explanation can help with difficult concepts.
- Build bottom-up and test each piece before moving to the next layer. Respect the user's chosen milestone and do not jump ahead.
- The user has authorized inspecting this project. Avoid exposing secrets and ask before reading sensitive configuration values when needed.

## Architecture decisions

- Use `internal/data/` for conversation history and state: in memory first, SQLite later. Do not propose a `memory/` folder.
- Do not suggest creating an `internal/llm/` folder. Keep LLM HTTP/JSON integration separate from the agent loop, for example in separate files under `internal/services/`. An existing `internal/llm/` directory does not change this decision; do not move or edit it without the user's direction.
- `internal/handlers/` is for transport and I/O: Telegram updates, checking the sender ID, extracting text, and sending replies.
- `internal/services/` is for core logic, including the agent loop and its interactions with permissions and tools. Keep it independent of Telegram so other interfaces can be added later.
- A permissions gatekeeper checks a user whitelist and action tiers: Tier 1 automatic, Tier 2 needs approval, Tier 3 blocked. The user will decide its exact placement.
- With local Telegram long-polling, an `api/` directory is unnecessary unless the user later adds an HTTP API or webhook. Avoid junk-drawer utility packages.

## Current direction

- The user has asked for implementation one file at a time, starting with config, then an agent and a general LLM interface in `internal/services/`. Explain the purpose of each piece as it is introduced.
- Config loads `.env.development` and validates `TELEGRAM_TOKEN` and `ALLOWED_USER_ID`. Keep secrets out of Git.
- The user wants to support Codex CLI, API-key providers, and possibly Claude Code CLI. Start from a general interface; ask before choosing a concrete backend or provider.
- The user wants permissions configured through tiers. CLI agents can perform actions internally, so enforcement must be connected to the selected backend's actual execution controls; do not assume an outer check alone covers those actions.
- A Telegram echo bot can be useful as an incremental connectivity test, but the user wants to build the actual bot and has not required an echo-only milestone.

## Changes and Git

- When the user explicitly requests code changes, keep them minimal. Ask for the user's permission before each commit, including small commits. Preserve existing work and do not commit unrelated changes.
- Never touch frontend code in `E:\work\safety_flightops\aviation_management\frontend` unless the user explicitly asks; in the safety management project act only as a backend developer.
