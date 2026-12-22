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
