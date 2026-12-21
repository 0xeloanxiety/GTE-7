# GuessTheElo (`GTE-7`) — Agent Operating Contract

This repository is an **active software engineering build** for **GuessTheElo** (Go backend + PostgreSQL + React/TypeScript SPA), superseding any generic audit-only defaults.

## Source-of-Truth Pointers

Load only what the current milestone requires:

- **Domain terms:** Read [GLOSSARY.md](file:///home/divyanshtech/Web2/Chess/GTE-7/GLOSSARY.md) before naming packages, structs, SQL tables/columns, TypeScript types, or JSON fields. Use canonical terms (`Account`, `Guest`, `Competitor`, `Chess Game`, `Target Side`, `Room`, `Match`, `Target Elo`, `Platform Rating`, `Round Score`, `Match Score`, `Title`).
- **System contract:** Read [SPEC.md](file:///home/divyanshtech/Web2/Chess/GTE-7/SPEC.md) for the exact SQL DDL, formulas, crawler filters, REST endpoints, WebSocket payloads, frontend routes, and environment variables.
- **Execution roadmap:** Read [PLAN.md](file:///home/divyanshtech/Web2/Chess/GTE-7/PLAN.md) before editing to identify the single active milestone (`M0`–`M6`) and its verification gates.
- **Architectural constraints:** Read [docs/adr/](file:///home/divyanshtech/Web2/Chess/GTE-7/docs/adr/) (`0001`, `0002`) before altering infrastructure, database, or auth architecture.

## Milestone & Checkpoint Workflow

1. **One milestone at a time:** Work strictly on the first incomplete milestone in [PLAN.md](file:///home/divyanshtech/Web2/Chess/GTE-7/PLAN.md). Leave future milestones untouched until the current one is verified and approved.
2. **Test-verified delivery:** Write unit tests alongside or before core business logic (`scoring`, `glicko2`, `pgn` sanitization, `room` state machine, `matchmaking`). Run repository and migration tests against real Docker PostgreSQL rather than mocked SQL.
3. **Mandatory verification gates:** Before completing any backend milestone, pass `go test -race ./...` and `go vet ./...`. Before completing any frontend milestone, pass `npx tsc --noEmit` and `npm run build`.
4. **Strict no-Git-write rule:** Never run `git commit`, `git push`, `git reset`, `git checkout`, or rewrite git history. The human reviews and commits after each checkpoint.
5. **Stop at every checkpoint:** Once all deliverables and verification gates for the active milestone pass, mark verified items `[x]` in [PLAN.md](file:///home/divyanshtech/Web2/Chess/GTE-7/PLAN.md), output a concise **Checkpoint Report** (files created/modified, exact commands run, observed test counts/results, and any manual steps), and **wait for user approval** before starting the next milestone.

## Code Readability & Engineering Invariants

- **Readable, well-commented code:** Give every Go package, exported type/function, and React component/hook a concise docstring. Inside non-trivial code (Glicko-2 Illinois solver, Gaussian decay, PGN sanitization, room `select` timers, WS reconnect hydration, React move/clock sync), write clear step-by-step and "why" comments explaining invariants so any developer can follow the flow easily.
- **Clean structure:** Keep functions small, single-purpose, and shallowly nested using early returns; extract shared helpers instead of duplicating logic.
- **Explicit errors & concurrency safety:** Wrap Go errors with `%w` (`fmt.Errorf`), recover panics inside WebSocket and Room goroutines using `log/slog`, and return uniform REST `{ "error": { "code", "message" } }` and WS `ERROR` payloads.
- **Strict anti-leak invariant:** Sanitize every **Chess Game** server-side by stripping all headers and raw `[Termination]` text (which embeds Chess.com usernames). Transmit `whiteElo`, `blackElo`, `targetElo`, and `chessComUrl` exclusively in `ROUND_REVEAL` or completed `GET /api/matches/{id}` responses.
- **Environment-driven config:** Read all secrets, DSNs, CORS origins, and tuning constants (`K`, `P`, `DRAW_DELTA`, timers, rating bounds) from environment variables matching `.env.example`.
