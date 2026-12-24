# GuessTheElo — Execution Plan (`M0`–`M6`)

Execute **one milestone at a time**. At the end of each milestone, verify every gate passes, check `[x]` only for verified items, print a **Checkpoint Report**, and **stop without running `git commit` or `git push`** so the human can review and commit.

---

## M0: Monorepo Scaffold, Docker Postgres & SQL Migrations

**Read first:** [SPEC.md §2, §3, §4](file:///home/divyanshtech/Web2/Chess/GTE-7/SPEC.md), [GLOSSARY.md](file:///home/divyanshtech/Web2/Chess/GTE-7/GLOSSARY.md), [docs/adr/0001-stateful-ec2-postgres-over-serverless.md](file:///home/divyanshtech/Web2/Chess/GTE-7/docs/adr/0001-stateful-ec2-postgres-over-serverless.md).

### Deliverables
- [x] Create root `.env.example` covering all variables in SPEC §3 and `.gitignore` entries for build artifacts / `node_modules`.
- [x] Create `docker-compose.yml` running `postgres:16` with healthcheck.
- [x] Initialize `backend/go.mod` (Go `1.26+`, approved dependencies) and `backend/internal/config` env loader + validation.
- [x] Implement `backend/internal/db` with `pgxpool` connection setup and embedded SQL migration runner (`internal/db/migrations/0001_init.sql`) implementing all 4 tables (`accounts`, `matches`, `chess_games`, `crawl_players`).
- [x] Initialize `frontend/` with Vite + React + TypeScript + Tailwind CSS (`chess.js`, `react-chessboard`, `react-router-dom`) and a placeholder health view.

### Verification Gates
- [x] `docker compose up -d postgres` starts cleanly and passes healthcheck.
- [x] Integration test in `backend/internal/db` applies `0001_init.sql` against real Docker PostgreSQL idempotently (running twice succeeds) and verifies table/constraint creation.
- [x] `cd backend && go test -race ./... && go vet ./...` passes.
- [x] `cd frontend && npx tsc --noEmit && npm run build` passes.

---

## M1: Pure Domain Engines (Scoring, Glicko-2, Titles & PGN Anti-Leak Sanitizer)

**Read first:** [SPEC.md §5, §6](file:///home/divyanshtech/Web2/Chess/GTE-7/SPEC.md), [GLOSSARY.md](file:///home/divyanshtech/Web2/Chess/GTE-7/GLOSSARY.md).

### Deliverables
- [x] Implement `backend/internal/scoring`: guess validation (`400..2600`, step `25`), Gaussian decay (`K=400`, `P=2.0`, round-per-round before summing), 1v1 $\Delta = 75$ outcome resolution, and Party competition ranking (`1, 1, 3`).
- [x] Implement `backend/internal/glicko2`: exact 6-step Illinois solver ($\epsilon = 10^{-6}$, $\tau = 0.5$, `RD_min = 65`), rating clamp `[400, 4000]`, provisional flag (`RD >= 110`), and **Title** mapper (`GrM`, `M`, `SM`, `IM`, `GM`, `null` below `1800` or `matches_played == 0`).
- [x] Implement `backend/internal/pgn`: strict Chess.com Rapid game filter (`rapid`, `chess`, `rated`, `[400,2600]`, `|white-black| <= 150`, `>= 15` full moves, no `FEN`/`SetUp`), `corentings/chess/v2` move parser, `[%clk ...]` extractor into `{ san, whiteClockSec, blackClockSec }`, `initialClockSec` parser, and username-free `(result, terminationReason)` mapper.

### Verification Gates
- [x] `scoring` unit tests verify exact table outputs (`d=0 -> 1000`, `50 -> 984`, `100 -> 939`, `400 -> 368`), round-before-sum exactness, $\Delta = 75$ boundary (`75` = Draw, `76` = Win), and Party tie rankings (`1, 1, 3`).
- [x] `glicko2` unit tests verify Mark Glickman's canonical numerical example vector, `[400, 4000]` bounds, `RD_min = 65`, and every **Title** boundary (`1799 -> null`, `1800 -> GrM`, `2000 -> M`, `2200 -> SM`, `2400 -> IM`, `2600 -> GM`).
- [x] `pgn` unit tests verify real Chess.com PGNs containing `[Termination "SomeUsername won by resignation"]` and `{[%clk 0:09:58.2]}` strip all usernames/headers, reject games missing `[%clk]`, reject `|white-black| > 150`, and reject `< 15` moves.
- [x] `cd backend && go test -race ./... && go vet ./...` passes.

---

## M2: PostgreSQL Stores & Chess.com Snowball Ingestion

**Read first:** [SPEC.md §4, §5, §6](file:///home/divyanshtech/Web2/Chess/GTE-7/SPEC.md).

### Deliverables
- [x] Implement `backend/internal/store`: `pgx/v5` repositories for `AccountStore`, `MatchStore` (transactional Glicko-2 + match history insert), `GameStore` (bucket counts, `InsertIfNew`, random unseen 3-game selector), and `CrawlStore` (`crawl_players` queue & ETag persistence).
- [x] Implement `backend/internal/ingest`: Chess.com PubAPI HTTP client (`User-Agent`, `ETag` / `If-None-Match`, sequential rate-limiter, `429` backoff), country/club seed loader, opponent snowball crawler prioritizing under-quota Elo buckets (`400_800`..`2000_2600`), and `cmd/ingest/main.go` CLI (`--target-per-bucket`).

### Verification Gates
- [x] Integration tests against real Docker PostgreSQL verify `MatchStore` atomic Glicko-2 transaction updates, `GameStore` duplicate URL ignoring, and `SelectRandomGames` excluding `usedGameIDs` with clean fallback.
- [x] Crawler unit/mock-HTTP tests (`httptest.Server`) verify `User-Agent` header, `304 Not Modified` `ETag` handling, opponent snowball insertion, and bucket quota balancing.
- [ ] Manual smoke check (optional if online): `go run ./cmd/ingest --target-per-bucket 5` populates all 5 buckets cleanly in Docker Postgres.
- [x] `cd backend && go test -race ./... && go vet ./...` passes.

---

## M3: Auth, Accounts, Leaderboard & Room REST API

**Read first:** [SPEC.md §2, §3, §8](file:///home/divyanshtech/Web2/Chess/GTE-7/SPEC.md), [docs/adr/0002-custom-go-jwt-over-cognito.md](file:///home/divyanshtech/Web2/Chess/GTE-7/docs/adr/0002-custom-go-jwt-over-cognito.md).

### Deliverables
- [ ] Implement `backend/internal/auth`: `bcrypt` password hashing, **Account** JWT sign/verify (`golang-jwt/jwt/v5`), and ephemeral **Guest** token sign/verify.
- [ ] Implement `backend/internal/httpapi`: stdlib `net/http` handlers, CORS middleware, uniform `{ error: { code, message } }` helper, and endpoints: `GET /api/health`, `POST /api/auth/register`, `POST /api/auth/login`, `GET /api/auth/me`, `GET /api/leaderboard`, `GET /api/accounts/{username}`, `GET /api/matches/{id}`, `POST /api/rooms`, `GET /api/rooms/{code}`.
- [ ] Wire `backend/cmd/server/main.go` with graceful shutdown and configurable background ingestion ticker (`INGEST_INTERVAL_HOURS`).

### Verification Gates
- [ ] HTTP integration tests against real Docker PostgreSQL cover: register/login validation (case-insensitive username uniqueness, `409` conflict, JWT auth guard), leaderboard ranking + **Title** fields, profile/match detail responses (including `chessComUrl` only on completed matches), and `/api/health` pool counts.
- [ ] `cd backend && go test -race ./... && go vet ./...` passes.

---

## M4: Room State Machine, 1v1 Matchmaking & WebSocket Hub

**Read first:** [SPEC.md §7, §8](file:///home/divyanshtech/Web2/Chess/GTE-7/SPEC.md).

### Deliverables
- [ ] Implement `backend/internal/room`: goroutine-per-Room actor supporting both `1V1` and `PARTY` (`LOBBY`, `ROUND_PLAYING`, `ROUND_REVEAL`, `MATCH_COMPLETE`), `100s` round timer, `8s` reveal timer, `12s` concurrent reconnect grace, grace-aware early round finish, `PLAY_AGAIN` rematch reset, Host auto-transfer, `60s` empty-Room cleanup, 1v1 `FORFEIT`, and 1v1 double-AFK unrated abort.
- [ ] Implement `backend/internal/matchmaking`: `1s` ticker queue with expanding windows (`±150` to uncapped at `40s`), soft anti-rematch, and single active session/queue guard per **Account**.
- [ ] Implement `backend/internal/ws`: `gorilla/websocket` upgrade, `5s` `AUTH` first-frame handshake, panic-safe read/write pumps, ping/pong heartbeats, and `SYNC_STATE` snapshot recovery.

### Verification Gates
- [ ] Deterministic unit/actor tests (using fast injectable clock/durations) verify: `ROUND_START` never serializes `whiteElo`, `blackElo`, `targetElo`, or `chessComUrl`; `ROUND_REVEAL` reveals them; early finish waits if a Competitor is inside `12s` grace; `12s` expiry forfeits 1v1; double-AFK aborts unrated; Party Host transfers and `PLAY_AGAIN` resets scores while avoiding repeated **Chess Games**.
- [ ] Matchmaking tests verify expanding windows, soft anti-rematch preference when 4 waiters exist + immediate rematch when only 2 exist, and duplicate-tab rejection.
- [ ] End-to-end WebSocket test (`httptest.Server` + `gorilla/websocket` client) exercises full 3-round 1v1 and Party Room flows including mid-round disconnect + `SYNC_STATE` reconnect.
- [ ] `cd backend && go test -race ./... && go vet ./...` passes.

---

## M5: React Frontend & Chessboard Gameplay UI

**Read first:** [SPEC.md §8, §9](file:///home/divyanshtech/Web2/Chess/GTE-7/SPEC.md), [GLOSSARY.md](file:///home/divyanshtech/Web2/Chess/GTE-7/GLOSSARY.md).

### Deliverables
- [ ] Implement `frontend/src/api`: typed REST client, `localStorage` JWT + `sessionStorage` `guestToken` handling, and auto-reconnecting WebSocket client (`AUTH` handshake + `SYNC_STATE` hydration).
- [ ] Implement gameplay components:
  - Chessboard oriented to `Target Side`, opponent clock above and `Target Side` clock below synced dynamically to viewed ply, `|< < > >|` controls, clickable 2-column SAN move list on the right.
  - Round header (`Round r/3`, `100s` countdown, target prompt, `timeControl`, sanitized `result + terminationReason`).
  - Guess panel (`null` initial state, quick chips `600/1000/1400/1800/2200`, `400–2600` step-`25` slider, `-25`/`+25`, `Lock Guess`, `←`/`→` move stepping + `[`/`]`/`A`/`D` Elo adjustment).
  - `ROUND_REVEAL` card (`Target Elo`, both player Elos, error, round/cumulative scores, `"View on Chess.com"` link, `8s` timer) & `MATCH_END` summary (with `Play Again` for Party Host).
- [ ] Implement all routes: `/`, `/login`, `/register`, `/play/1v1`, `/party/:code`, `/leaderboard`, `/profile/:username`, `/matches/:id`.

### Verification Gates
- [ ] Frontend unit tests (Vitest) verify clock formatting, ply-to-clock sync, keyboard shortcut isolation (when slider focused vs unfocused), and score/Title display formatting.
- [ ] `cd frontend && npx tsc --noEmit && npm run build` passes cleanly with zero errors.

---

## M6: End-to-End Integration, Docker Compose & AWS Deployment Prep

**Read first:** [SPEC.md §2, §3](file:///home/divyanshtech/Web2/Chess/GTE-7/SPEC.md), [docs/adr/0001-stateful-ec2-postgres-over-serverless.md](file:///home/divyanshtech/Web2/Chess/GTE-7/docs/adr/0001-stateful-ec2-postgres-over-serverless.md).

### Deliverables
- [ ] Add multi-stage `backend/Dockerfile`, `frontend/Dockerfile` (or static preview), full `docker-compose.yml`, and `deploy/Caddyfile` for EC2 HTTPS/WSS reverse proxy.
- [ ] Add `README.md` with local quickstart (`docker compose`, `cmd/ingest` seeding) and EC2 + RDS PostgreSQL + AWS Amplify deployment guide.
- [ ] Run full-stack smoke verification (backend + real Postgres + seeded games + WS 1v1 & Party matches + production frontend build).

### Verification Gates
- [ ] `cd backend && go test -race ./... && go vet ./...` passes.
- [ ] `cd frontend && npx tsc --noEmit && npm run build` passes.
- [ ] `docker compose config` validates cleanly and full local stack serves `/api/health` and frontend bundle.
