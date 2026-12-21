# GuessTheElo — System Specification

Authoritative technical contract for **GuessTheElo** (`GTE-7`). Use canonical terms defined in [GLOSSARY.md](file:///home/divyanshtech/Web2/Chess/GTE-7/GLOSSARY.md). Architectural rationales live in [docs/adr/0001-stateful-ec2-postgres-over-serverless.md](file:///home/divyanshtech/Web2/Chess/GTE-7/docs/adr/0001-stateful-ec2-postgres-over-serverless.md) and [docs/adr/0002-custom-go-jwt-over-cognito.md](file:///home/divyanshtech/Web2/Chess/GTE-7/docs/adr/0002-custom-go-jwt-over-cognito.md).

---

## 1. Product Overview & Modes

GuessTheElo is a real-time multiplayer web application where **Competitors** inspect anonymized **Chess Games** (Chess.com Rapid, `400–2600`) and estimate the **Target Elo** of a designated **Target Side** (`WHITE` or `BLACK`). Every **Match** consists of **3 rounds × 100 seconds**.

| Dimension | Mode 1: Rated 1v1 | Mode 2: Unrated Party Room |
| :--- | :--- | :--- |
| **Authentication** | Required (**Account** JWT) | Optional (**Guest** ephemeral token or logged-in **Account**) |
| **Competitors** | `2` (server rating-window matchmaking) | `2–10` (6-char room code / `/party/:code` link) |
| **Match Lifecycle** | Single **Match** per **Room** | Multi-**Match** **Room** (`Play Again` returns to `LOBBY`) |
| **Round Format** | `3` rounds × `100s` + `8s` reveal | `3` rounds × `100s` + `8s` reveal |
| **Scoring** | Gaussian decay (`0–1000`/round, `3000` max) | Identical Gaussian decay (`0–1000`/round, `3000` max) |
| **Resolution** | `Win / Draw / Loss` with $\Delta = 75$ draw band | Competition ranking (`1, 1, 3`) descending by **Match Score** |
| **Rating Impact** | Updates **Platform Rating** (Glicko-2) + **Title** | None (unrated) |

---

## 2. Monorepo Layout & Tech Stack

### Deployment Target (AWS Hackathon)
- **Local Development:** Docker Compose (`postgres:16`, Go backend, Vite frontend).
- **Production / AWS:** **Amazon EC2** (Go binary/container behind **Caddy** for automatic HTTPS/WSS) + **Amazon RDS (PostgreSQL)** + **AWS Amplify** (React SPA).

### Repository Structure
```text
GTE-7/
├── AGENTS.md
├── GLOSSARY.md
├── SPEC.md
├── PLAN.md
├── .env.example
├── docker-compose.yml
├── docs/adr/
├── deploy/
│   └── Caddyfile
├── backend/
│   ├── go.mod
│   ├── cmd/
│   │   ├── server/main.go        # HTTP + WebSocket entrypoint + periodic ingest ticker
│   │   └── ingest/main.go        # One-shot CLI crawler (--target-per-bucket)
│   └── internal/
│       ├── config/               # Env loader & validation
│       ├── db/                   # pgxpool setup & embedded SQL migration runner
│       │   └── migrations/       # Numbered .sql migration files
│       ├── store/                # PostgreSQL repositories (Account, Match, Game, Crawl)
│       ├── auth/                 # Password bcrypt, Account JWT, ephemeral Guest token
│       ├── scoring/              # Gaussian decay scorer & 1v1 / Party match resolver
│       ├── glicko2/              # Glicko-2 Illinois solver (400..4000) + Title calculator
│       ├── pgn/                  # Chess.com PGN validator, [%clk] parser, anti-leak sanitizer
│       ├── ingest/               # Seed + Snowball Chess.com PubAPI crawler
│       ├── matchmaking/          # Rated 1v1 rating-window queue goroutine
│       ├── room/                 # Unified Room actor state machine (1v1 & Party)
│       ├── ws/                   # WebSocket hub, AUTH handshake, read/write pumps
│       └── httpapi/              # Stdlib net/http router, CORS, REST handlers, error JSON
└── frontend/
    ├── package.json
    ├── vite.config.ts
    └── src/
        ├── api/                  # REST client + WebSocket manager + types
        ├── state/                # Auth & session state
        ├── components/           # Chessboard, clocks, move list, Elo slider, scoreboards
        └── pages/                # Route pages
```

### Approved Dependencies
- **Backend (Go `1.26+`):** stdlib `net/http` + `log/slog`, `github.com/gorilla/websocket`, `github.com/jackc/pgx/v5`, `github.com/golang-jwt/jwt/v5`, `golang.org/x/crypto/bcrypt`, `github.com/corentings/chess/v2`.
- **Frontend:** React + TypeScript + Vite + Tailwind CSS + `chess.js` + `react-chessboard` + `react-router-dom`.

---

## 3. Environment Configuration

All secrets, origins, and gameplay constants must load from environment variables (documented in `.env.example`):

| Variable | Default (Dev) | Purpose |
| :--- | :--- | :--- |
| `PORT` | `8080` | Go HTTP/WS listen port |
| `DATABASE_URL` | `postgres://postgres:postgres@localhost:5432/guesstheelo?sslmode=disable` | PostgreSQL connection string |
| `JWT_SECRET` | *(required in prod)* | HMAC-SHA256 key for **Account** JWTs |
| `GUEST_TOKEN_SECRET` | *(required in prod)* | HMAC-SHA256 key for ephemeral **Guest** reconnect tokens |
| `JWT_TTL_HOURS` | `168` | **Account** JWT expiration (`7` days) |
| `CORS_ALLOWED_ORIGINS` | `http://localhost:5173` | Comma-separated allowed frontend origins |
| `CHESSCOM_USER_AGENT` | `GuessTheElo/1.0 (contact@example.com)` | Mandatory PubAPI `User-Agent` header |
| `INGEST_TARGET_PER_BUCKET` | `300` | Target **Chess Games** per Elo bucket |
| `INGEST_INTERVAL_HOURS` | `6` | Background ingestion refresh interval (`0` disables ticker) |
| `SCORING_K` | `400` | Gaussian decay scale factor |
| `SCORING_P` | `2.0` | Gaussian decay exponent |
| `DRAW_DELTA` | `75` | 1v1 draw threshold (`|T1 - T2| <= 75`) |
| `ROUND_DURATION_SEC` | `100` | Round timer seconds |
| `REVEAL_DURATION_SEC` | `8` | `ROUND_REVEAL` display seconds |
| `RECONNECT_GRACE_SEC` | `12` | Concurrent disconnect grace window seconds |
| `LOBBY_EMPTY_CLEANUP_SEC` | `60` | Delay before closing an empty Party **Room** |
| `GLICKO_MIN_RATING` | `400` | Minimum **Platform Rating** floor |
| `GLICKO_MAX_RATING` | `4000` | Maximum **Platform Rating** ceiling |
| `GLICKO_RD_MIN` | `65` | Minimum Rating Deviation floor |
| `GLICKO_PROVISIONAL_RD` | `110` | Provisional `?` threshold (`RD >= 110`) |
| `GLICKO_TAU` | `0.5` | Glicko-2 system volatility constant |
| `VITE_API_URL` | `http://localhost:8080` | Frontend REST base URL |
| `VITE_WS_URL` | `ws://localhost:8080/ws` | Frontend WebSocket URL |

---

## 4. PostgreSQL Schema (SQL DDL)

Embedded SQL migrations in `backend/internal/db/migrations/` run automatically at server/CLI startup using `pgx/v5`.

```sql
CREATE EXTENSION IF NOT EXISTS pgcrypto;

-- 1. Registered Accounts (Rated 1v1 identity + Glicko-2 profile)
CREATE TABLE accounts (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username        VARCHAR(20) NOT NULL,
    email           VARCHAR(255) NOT NULL,
    password_hash   TEXT NOT NULL,
    rating          DOUBLE PRECISION NOT NULL DEFAULT 1500.0,
    peak_rating     DOUBLE PRECISION NOT NULL DEFAULT 1500.0,
    rd              DOUBLE PRECISION NOT NULL DEFAULT 350.0,
    volatility      DOUBLE PRECISION NOT NULL DEFAULT 0.06,
    matches_played  INTEGER NOT NULL DEFAULT 0,
    wins            INTEGER NOT NULL DEFAULT 0,
    draws           INTEGER NOT NULL DEFAULT 0,
    losses          INTEGER NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT chk_accounts_username CHECK (username ~ '^[a-zA-Z0-9_]{3,20}$'),
    CONSTRAINT chk_accounts_rating   CHECK (rating >= 400.0 AND rating <= 4000.0)
);

CREATE UNIQUE INDEX uq_accounts_username_lower ON accounts (LOWER(username));
CREATE UNIQUE INDEX uq_accounts_email_lower    ON accounts (LOWER(email));
CREATE INDEX idx_accounts_leaderboard          ON accounts (rating DESC) WHERE matches_played >= 1;

-- 2. Completed Rated 1v1 Matches (Double-AFK unrated aborts are not stored)
CREATE TABLE matches (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    p1_id             UUID NOT NULL REFERENCES accounts(id),
    p2_id             UUID NOT NULL REFERENCES accounts(id),
    p1_total          INTEGER NOT NULL,
    p2_total          INTEGER NOT NULL,
    outcome           VARCHAR(16) NOT NULL CHECK (outcome IN ('P1_WIN', 'P2_WIN', 'DRAW')),
    p1_rating_before  DOUBLE PRECISION NOT NULL,
    p1_rating_after   DOUBLE PRECISION NOT NULL,
    p2_rating_before  DOUBLE PRECISION NOT NULL,
    p2_rating_after   DOUBLE PRECISION NOT NULL,
    rounds            JSONB NOT NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_matches_p1_created ON matches (p1_id, created_at DESC);
CREATE INDEX idx_matches_p2_created ON matches (p2_id, created_at DESC);

-- 3. Pre-fetched & Sanitized Chess Games
CREATE TABLE chess_games (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    chess_com_url       TEXT NOT NULL UNIQUE,
    elo_bucket          VARCHAR(16) NOT NULL CHECK (elo_bucket IN ('400_800', '800_1200', '1200_1600', '1600_2000', '2000_2600')),
    white_elo           INTEGER NOT NULL CHECK (white_elo BETWEEN 400 AND 2600),
    black_elo           INTEGER NOT NULL CHECK (black_elo BETWEEN 400 AND 2600),
    time_control        VARCHAR(32) NOT NULL,
    initial_clock_sec   INTEGER NOT NULL,
    result              VARCHAR(16) NOT NULL CHECK (result IN ('WHITE_WIN', 'BLACK_WIN', 'DRAW')),
    termination_reason  VARCHAR(32) NOT NULL,
    move_count          INTEGER NOT NULL CHECK (move_count >= 15),
    moves_json          JSONB NOT NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_chess_games_bucket ON chess_games (elo_bucket);

-- 4. Resumable Snowball Crawler Queue
CREATE TABLE crawl_players (
    username         TEXT PRIMARY KEY,
    last_crawled_at  TIMESTAMPTZ,
    last_elo_bucket  VARCHAR(16),
    etag             TEXT,
    queued_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_crawl_players_pending ON crawl_players (queued_at ASC) WHERE last_crawled_at IS NULL;
```

### JSONB Shapes
- `chess_games.moves_json`: Ordered array of half-moves (plies):
  ```json
  [
    { "san": "e4", "whiteClockSec": 599.4, "blackClockSec": 600.0 },
    { "san": "e5", "whiteClockSec": 599.4, "blackClockSec": 598.1 }
  ]
  ```
- `matches.rounds`: Array of 3 round summaries:
  ```json
  [
    {
      "round": 1,
      "chessGameId": "uuid",
      "targetSide": "WHITE",
      "targetElo": 1420,
      "whiteElo": 1420,
      "blackElo": 1395,
      "p1Guess": 1400,
      "p2Guess": 1600,
      "p1Score": 998,
      "p2Score": 817
    }
  ]
  ```

---

## 5. Chess.com Ingestion & Anti-Leak PGN Pipeline

### Seed & Snowball Discovery (`internal/ingest`)
Chess.com PubAPI exposes no global random-game feed. The crawler discovers players and balances all 5 Elo buckets (`400_800`, `800_1200`, `1200_1600`, `1600_2000`, `2000_2600`) as follows:
1. **Seeds:** When `crawl_players` is empty, pull starter usernames from `/pub/country/{iso}/players` (e.g., `US`, `IN`, `GB`, `DE`, `BR`) and large casual `/pub/club/{slug}/members` endpoints.
2. **Sequential Archive Fetch:** Pop uncrawled usernames (prioritizing `last_elo_bucket` belonging to under-quota Elo buckets), call `/pub/player/{username}/games/archives`, and inspect up to the **latest 2 monthly archives**.
3. **Polite Rate Limiting:** Include `User-Agent: <CHESSCOM_USER_AGENT>`, pass `If-None-Match` when an `ETag` exists, wait `>= 300ms` between HTTP requests, and apply exponential backoff on HTTP `429` / `5xx`.
4. **Snowball Opponents:** Enqueue `white.username` and `black.username` from valid games into `crawl_players` (`ON CONFLICT DO NOTHING`) tagged with their `last_elo_bucket`, naturally expanding coverage across all rating bands.
5. **Quota Balancing:** Compute `elo_bucket` from `(white_elo + black_elo) / 2` (`400_800` for `[400,800)`, ..., `2000_2600` for `[2000,2600]`). Stop inserting into a bucket once it reaches `INGEST_TARGET_PER_BUCKET` during seeding (while still enqueueing under-quota opponents).

### Strict Game Filters & Sanitization (`internal/pgn`)
A game is stored **only** if every rule passes:
1. `time_class == "rapid"`, `rules == "chess"`, `rated == true`.
2. Both `white.rating` and `black.rating` are within `[400, 2600]`.
3. `|white.rating - black.rating| <= 150`.
4. Standard chess starting position (reject games with `FEN` / `SetUp` tags) and legal move replay via `corentings/chess/v2`.
5. `move_count >= 15` full moves (`>= 30` plies).
6. **Mandatory per-ply clocks:** Every ply comment must contain `[%clk H:MM:SS(.d)]`. Track `whiteClockSec` and `blackClockSec` after every ply (starting both from `initial_clock_sec` parsed from `time_control`, e.g., `"600"` or `"900+10"` $\rightarrow$ `600` / `900`).
7. **Anti-Leak Sanitization:**
   - **Never store or forward** player usernames or raw `[Termination "..."]` text (Chess.com embeds usernames inside `[Termination "<username> won by resignation"]`).
   - Map `[Result]` to `WHITE_WIN` (`1-0`), `BLACK_WIN` (`0-1`), or `DRAW` (`1/2-1/2`).
   - Map `[Termination]` case-insensitively to a strict enum/reason string: `"checkmate"`, `"resignation"`, `"timeout"`, `"stalemate"`, `"repetition"`, `"insufficient"`, `"agreement"`, `"fifty_move"`, `"abandoned"` (skip game if unrecognized).
   - Strip all other PGN headers (`White`, `Black`, `WhiteElo`, `BlackElo`, `Site`, `Date`, `Link`, titles) and raw comments.
   - `chess_com_url`, `white_elo`, `black_elo`, and `targetElo` must **never** leave the server until `ROUND_REVEAL` (or `GET /api/matches/{id}` for completed matches).

---

## 6. Sampling, Scoring, Glicko-2 & Titles

### Random Sampling & Target Side (`internal/store`, `internal/room`)
- Each **Match** selects **3 distinct Chess Games** uniformly at random (`ORDER BY RANDOM() LIMIT 3`), excluding `usedGameIDs`:
  - **Party Room:** `usedGameIDs` tracks all **Chess Games** played across consecutive **Matches** inside that **Room** (if `< 3` unused games exist in the pool, reset exclusion for that Room while still keeping the 3 games inside a single **Match** distinct).
  - **Rated 1v1:** `usedGameIDs` excludes games already recorded in `matches` for either **Account** (falling back to global distinct random if `< 3` unseen games remain).
- Per round, pick `targetSide` (`"WHITE"` or `"BLACK"`) with `50/50` probability; `targetElo` equals `white_elo` for `"WHITE"` or `black_elo` for `"BLACK"`.

### Guess Validation & Gaussian Decay (`internal/scoring`)
- Valid guesses: integers in `[400, 2600]` divisible by `25` (`89` discrete stops). Initial guess per round is `null` (`Lock Guess` disabled until moved).
- For round $r \in \{1,2,3\}$ with submitted/auto-locked guess:
  $$d_r = |\text{guess}_r - \text{targetElo}_r|, \qquad S_r = \text{round}\left(1000 \cdot e^{-(d_r / K)^P}\right)$$
  Defaults: $K = 400$, $P = 2.0$. Unmoved guesses at `0s` expiry score `S_r = 0`.
- Round `S_r` to `int` **before** summing $T_i = S_{i,1} + S_{i,2} + S_{i,3}$ (`0..3000`).

### Match Resolution
- **Rated 1v1 ($\Delta = 75$):**
  - $|T_1 - T_2| \le 75 \implies$ `DRAW` ($s_1 = 0.5, s_2 = 0.5$)
  - $T_1 - T_2 > 75 \implies$ `P1_WIN` ($s_1 = 1.0, s_2 = 0.0$)
  - $T_2 - T_1 > 75 \implies$ `P2_WIN` ($s_1 = 0.0, s_2 = 1.0$)
- **Party Mode:** Sort descending by $T_i$ with standard competition ranking (`1, 1, 3`) on exact ties.

### Glicko-2 Rating Engine (`internal/glicko2`)
Run simultaneously per completed Rated 1v1 **Match** using pre-match `(R, RD, σ)` for both **Accounts** ($R_0 = 1500$, $RD_0 = 350$, $\sigma_0 = 0.06$, $\tau = 0.5$, $\epsilon = 10^{-6}$):
1. Scale: $\mu = (R - 1500)/173.7178$, $\phi = RD/173.7178$.
2. Opponent factor & expectation:
   $$g(\phi_B) = \frac{1}{\sqrt{1 + \frac{3\phi_B^2}{\pi^2}}}, \qquad E(\mu_A, \mu_B, \phi_B) = \frac{1}{1 + e^{-g(\phi_B)(\mu_A - \mu_B)}}$$
3. Variance & delta:
   $$v = \frac{1}{g(\phi_B)^2 E(1 - E)}, \qquad \delta = v \cdot g(\phi_B) \cdot (s_A - E)$$
4. Illinois volatility solver ($a = \ln(\sigma_A^2)$) solving $f(x) = 0$ to tolerance $10^{-6}$:
   $$f(x) = \frac{e^x(\delta^2 - \phi_A^2 - v - e^x)}{2(\phi_A^2 + v + e^x)^2} - \frac{x - a}{\tau^2}, \qquad \sigma'_A = e^{x/2}$$
5. Deviation & rating:
   $$\phi^* = \sqrt{\phi_A^2 + {\sigma'_A}^2}, \quad \phi'_A = \frac{1}{\sqrt{\frac{1}{{\phi^*}^2} + \frac{1}{v}}}, \quad \mu'_A = \mu_A + {\phi'_A}^2 g(\phi_B)(s_A - E)$$
6. Unscale & clamp:
   $$R'_A = \text{clamp}(173.7178 \cdot \mu'_A + 1500,\; 400,\; 4000), \qquad RD'_A = \max(65,\; 173.7178 \cdot \phi'_A)$$
7. Update `peak_rating = max(peak_rating, R'_A)`. Display `?` next to **Platform Rating** while `RD >= 110`.

### Dynamic `Title` Ladder
Computed dynamically from current **Platform Rating** for **Accounts** with `matches_played >= 1` (`null` below `1800` or if `matches_played == 0`):

| Platform Rating | Title | Short Badge |
| :--- | :--- | :--- |
| `< 1800` | *(none)* | `null` |
| `1800 – 1999` | **Grind Master** | `GrM` |
| `2000 – 2199` | **Master** | `M` |
| `2200 – 2399` | **Senior Master** | `SM` |
| `2400 – 2599` | **International Master** | `IM` |
| `2600+` | **Grandmaster** | `GM` |

---

## 7. Real-Time Matchmaking & Room State Machine

### Rated 1v1 Matchmaking (`internal/matchmaking`)
- Ticker scans queue every `1s`.
- Per-waiter rating radius: `0–10s`: `±150`; `10–20s`: `±225`; `20–30s`: `±300`; `30–40s`: `±375`; `40s+`: uncapped.
- Candidate pair `(A, B)` is compatible if either is uncapped or `|A.rating - B.rating| <= max(A.radius, B.radius)`.
- **Soft anti-rematch:** When multiple valid candidates exist for `A`, prefer opponents where `B.accountID != A.lastOpponentID`; if only `lastOpponentID` is valid, pair immediately.
- **Single-session guard:** An **Account** may hold at most one active queue entry or active 1v1 **Match** across connections (reject duplicate `QUEUE_JOIN` with `ALREADY_IN_MATCH` / `ALREADY_QUEUED`).

### Room Actor State Machine (`internal/room`)
- **States:** `LOBBY` *(Party only)* $\rightarrow$ `ROUND_PLAYING` (`1..3`, `100s`) $\rightarrow$ `ROUND_REVEAL` (`8s`) $\rightarrow$ `MATCH_COMPLETE`.
- **Party Room Lifecycle:**
  - Room code: `6` uppercase characters from `ABCDEFGHJKLMNPQRSTUVWXYZ23456789`.
  - **Join rules:** New joins allowed **only in `LOBBY`** (reject mid-**Match** joins with `MATCH_IN_PROGRESS`; reconnecting existing **Competitors** are allowed mid-**Match**). Max `10` **Competitors**; **Guest** nicknames (`2–20` chars) must be unique (case-insensitive) among active **Competitors** in that **Room**. Host can call `ROOM_START` only when `2–10` **Competitors** are connected.
  - **Play Again:** From `MATCH_COMPLETE`, Host sends `PLAY_AGAIN` to return all connected **Competitors** to `LOBBY` (retaining `roomCode` and `usedGameIDs`, resetting scores to `0`).
  - **Host transfer & cleanup:** If Host leaves or exceeds the `12s` disconnect grace, promote the longest-connected remaining **Competitor** and broadcast `HOST_CHANGED`. If `0` **Competitors** remain connected for `60s`, close and delete the **Room**.
- **Round Timers & Edge Cases:**
  - **Early finish:** Advance from `ROUND_PLAYING` to `ROUND_REVEAL` immediately when every currently connected **Competitor** has locked a guess **AND** zero **Competitors** are currently inside an active `12s` reconnect grace window.
  - **Timeout (`0s`):** Auto-lock `lastSliderGuess` if non-null; otherwise score `0`.
  - **1v1 `12s` reconnect grace:** Runs concurrently with the `100s` round clock. If expired without reconnect, leaver loses `0.0 / 1.0` (rated), unless both **Competitors** are simultaneously disconnected when grace expires (abort as unrated).
  - **1v1 anytime `FORFEIT`:** Immediately ends the **Match** as a rated `0.0` loss / `1.0` win regardless of round.
  - **1v1 double-AFK:** If zero guesses are locked by *both* **Competitors** across all 3 rounds, abort the **Match** as unrated (no DB `matches` insert, no Glicko-2 change).
  - **Party disconnect:** After `12s`, disconnected **Competitors** remain in the match roster scoring `0` for missed rounds (or auto-lock `lastSliderGuess` if moved before dropping) without blocking early finish for active players.

---

## 8. REST API & WebSocket Contracts

### Uniform Error Format
- **REST errors:** `{ "error": { "code": "UPPER_SNAKE_CODE", "message": "Human readable detail" } }`
- **WebSocket errors:** `{ "type": "ERROR", "payload": { "code": "UPPER_SNAKE_CODE", "message": "..." } }`

### REST Endpoints (`internal/httpapi`)
1. `GET /api/health` $\rightarrow$ `200 { "status": "ok", "db": "ok", "poolCounts": { "400_800": 300, ... } }`
2. `POST /api/auth/register` `{ username, email, password }` $\rightarrow$ `201 { token, account }` (validates `username` regex, unique email/username, password `>= 8` chars)
3. `POST /api/auth/login` `{ login, password }` (`login` accepts email or username) $\rightarrow$ `200 { token, account }`
4. `GET /api/auth/me` *(Bearer JWT)* $\rightarrow$ `200 { account }`
5. `GET /api/leaderboard?page=1&limit=50` $\rightarrow$ `200 { entries: [{ rank, username, rating, rd, provisional, title, titleShort, matchesPlayed, wins, draws, losses }], page, limit, total }`
6. `GET /api/accounts/{username}` $\rightarrow$ `200 { account: { username, rating, peakRating, rd, provisional, title, titleShort, matchesPlayed, wins, draws, losses, createdAt }, recentMatches: [...] }`
7. `GET /api/matches/{id}` $\rightarrow$ `200 { match: { id, createdAt, outcome, p1, p2, rounds: [...] } }` *(includes `chessComUrl` + revealed Elos)*
8. `POST /api/rooms` *(Optional Bearer JWT; if unauthenticated, body `{ nickname }`)* $\rightarrow$ `201 { roomCode, guestToken? }`
9. `GET /api/rooms/{code}` $\rightarrow$ `200 { roomCode, state, competitorCount, maxCompetitors: 10, joinable }`

### WebSocket Protocol (`/ws`)
All frames follow `{ "type": "<EVENT>", "payload": { ... } }`.

**Handshake:** Server waits up to `5s` for `AUTH`:
- Client $\rightarrow$ Server: `AUTH { "token"?: string, "guestToken"?: string }`
- Server $\rightarrow$ Client: `AUTH_OK { "identityType": "ACCOUNT"|"GUEST"|"ANON", "accountId"?: string, "username"?: string }`

**Client $\rightarrow$ Server Actions:**
- `QUEUE_JOIN {}` / `QUEUE_LEAVE {}` *(Account required)*
- `ROOM_JOIN { "roomCode": string, "nickname"?: string, "guestToken"?: string }` *(issues/returns `guestToken` for Guests)*
- `ROOM_START {}` *(Party Host only, `2–10` connected Competitors)*
- `PLAY_AGAIN {}` *(Party Host only, from `MATCH_COMPLETE`)*
- `SLIDER_UPDATE { "round": number, "guess": number }` *(throttled client-side ~250ms; validated `400..2600`, `% 25 == 0`)*
- `GUESS_LOCK { "round": number, "guess": number }`
- `FORFEIT {}` *(Rated 1v1 only)*
- `PING {}`

**Server $\rightarrow$ Client Events:**
- `QUEUE_JOINED { "queuedAt": string }` / `QUEUE_LEFT {}`
- `MATCH_FOUND { "matchId": string, "mode": "1V1"|"PARTY", "roomCode"?: string, "competitors": [...] }`
- `LOBBY_UPDATED { "roomCode": string, "hostId": string, "competitors": [{ id, displayName, isAccount, rating?, titleShort?, connected }] }`
- `ROUND_START`:
  ```json
  {
    "round": 1,
    "totalRounds": 3,
    "durationSec": 100,
    "serverEndsAt": "2026-12-20T16:01:40Z",
    "targetSide": "WHITE",
    "timeControl": "600",
    "initialClockSec": 600,
    "result": "WHITE_WIN",
    "terminationReason": "resignation",
    "moves": [{ "san": "e4", "whiteClockSec": 599.2, "blackClockSec": 600.0 }]
  }
  ```
- `SYNC_STATE`: Sent on reconnect (including `guestToken` when reissuing/confirming):
  ```json
  {
    "mode": "1V1",
    "roomCode": "K7M4XP",
    "state": "ROUND_PLAYING",
    "hostId": "...",
    "round": 2,
    "serverEndsAt": "2026-12-20T16:03:20Z",
    "competitors": [{ "id": "...", "displayName": "...", "score": 939, "locked": false, "connected": true }],
    "currentRound": { "/* same payload as ROUND_START without Target Elo */" },
    "myCurrentGuess": 1450,
    "myLocked": false,
    "lastReveal": null
  }
  ```
- `PLAYER_LOCKED { "competitorId": string }`
- `COMPETITOR_DISCONNECTED { "competitorId": string, "graceEndsAt": string }`
- `COMPETITOR_RECONNECTED { "competitorId": string }`
- `HOST_CHANGED { "hostId": string }`
- `ROUND_REVEAL`:
  ```json
  {
    "round": 1,
    "targetSide": "WHITE",
    "targetElo": 1420,
    "whiteElo": 1420,
    "blackElo": 1395,
    "chessComUrl": "https://www.chess.com/game/live/...",
    "nextRoundAt": "2026-12-20T16:01:48Z",
    "results": [{ "competitorId": "...", "displayName": "...", "guess": 1400, "error": 20, "roundScore": 998, "cumulativeScore": 998 }]
  }
  ```
- `MATCH_END`:
  ```json
  {
    "mode": "1V1",
    "matchId": "uuid",
    "outcome": "P1_WIN",
    "aborted": false,
    "standings": [{ "rank": 1, "competitorId": "...", "displayName": "...", "totalScore": 2540, "ratingBefore": 1500, "ratingAfter": 1662, "ratingDelta": 162, "rd": 291, "provisional": true, "title": null, "titleShort": null }]
  }
  ```

---

## 9. Frontend Routes & Gameplay UI (`frontend/`)

### Routes
- `/` — Landing page: Play Rated 1v1 CTA, Create Party Room + Join Party Room by 6-char code, quick rules & scoring summary.
- `/login`, `/register` — **Account** auth forms.
- `/play/1v1` — Queue waiting screen (`elapsed`, expanding rating window indicator) + live 1v1 **Match** view.
- `/party/:code` — Shareable Party invite check (`GET /api/rooms/:code`), **Guest** nickname prompt if logged out, Lobby view (with copy-invite button & Host **Start Match** / **Play Again**), and live Party **Match** view.
- `/leaderboard` — Global Top 50 **Accounts** (`#Rank`, **Title** badge, username, **Platform Rating** + `?`, W/D/L).
- `/profile/:username` — Public **Account** profile, peak rating, **Title**, stats, and Rated 1v1 **Match** history list.
- `/matches/:id` — Full 3-round post-match inspection with **Target Elos**, guesses, scores, and Chess.com links.

### Board & Controls Layout During `ROUND_PLAYING`
- **Center/Left Column:**
  - Opponent’s remaining clock directly **above** the chessboard; **Target Side**’s remaining clock directly **below** the chessboard.
  - Both clocks update live to `{ whiteClockSec, blackClockSec }` for the currently viewed ply (showing `initialClockSec` at ply `0`).
  - Board automatically oriented from the **Target Side**’s perspective (`white` or `black`).
  - Scrub controls directly under board: `|<` (start), `<` (prev), `>` (next), `>|` (end).
- **Right Column:**
  - Round header: `Round r/3`, live `100s` countdown bar, prompt (`"Guess White's Elo"` / `"Guess Black's Elo"`), `timeControl` badge, and sanitized `result + terminationReason` badge (e.g., `"White won by resignation"`).
  - Scrollable 2-column SAN move list (`1. e4 e5`) where clicking any move jumps directly to that ply.
  - Competitor status strip (showing who has `Locked In` vs thinking, plus `1v1` `Forfeit` button).
  - Guess panel: `null` initially (no default thumb bias), quick-jump chips (`600`, `1000`, `1400`, `1800`, `2200`), `400–2600` (`step=25`) slider, `-25` / `+25` buttons, and **Lock Guess** (disabled until first selection).
- **Keyboard Shortcuts:**
  - `←` / `→` step backward/forward through board moves whenever the Elo `<input type="range">` does not have focus.
  - `[` / `]` and `A` / `D` adjust the Elo guess by `-25` / `+25` (initializing at `1500` on first key press if still `null`).
