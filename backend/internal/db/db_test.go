package db_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/0xeloanxiety/GTE-7/backend/internal/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const defaultTestDatabaseURL = "postgres://postgres:postgres@localhost:5432/guesstheelo?sslmode=disable"

func testDatabaseURL() string {
	if url := os.Getenv("DATABASE_URL"); url != "" {
		return url
	}
	return defaultTestDatabaseURL
}

func expectPGCode(t *testing.T, ctx context.Context, tx pgx.Tx, savepoint, wantCode, query string, args ...any) {
	t.Helper()

	if _, err := tx.Exec(ctx, "SAVEPOINT "+savepoint); err != nil {
		t.Fatalf("create savepoint %s: %v", savepoint, err)
	}
	_, err := tx.Exec(ctx, query, args...)
	if err == nil {
		t.Fatalf("%s: expected PostgreSQL error code %s, got nil", savepoint, wantCode)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != wantCode {
		t.Fatalf("%s: expected PostgreSQL error code %s, got: %v", savepoint, wantCode, err)
	}
	// Roll back only the failing statement so the outer transaction remains usable.
	if _, rbErr := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT "+savepoint); rbErr != nil {
		t.Fatalf("rollback to savepoint %s: %v", savepoint, rbErr)
	}
}

func TestMigrateIdempotentAndSchemaConstraints(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pool, err := db.Open(ctx, testDatabaseURL())
	if err != nil {
		t.Fatalf("open test postgres (is `docker compose up -d postgres` running?): %v", err)
	}
	defer pool.Close()

	// Running Migrate twice verifies idempotency against real PostgreSQL.
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("first Migrate failed: %v", err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("second Migrate failed: %v", err)
	}

	var appliedCount int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM schema_migrations WHERE version = '0001_init.sql'").Scan(&appliedCount); err != nil {
		t.Fatalf("query schema_migrations: %v", err)
	}
	if appliedCount != 1 {
		t.Fatalf("expected 0001_init.sql applied exactly once, got %d", appliedCount)
	}

	for _, table := range []string{"accounts", "matches", "chess_games", "crawl_players"} {
		var exists bool
		err := pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM information_schema.tables
				WHERE table_schema = 'public' AND table_name = $1
			)`, table).Scan(&exists)
		if err != nil {
			t.Fatalf("check table %s: %v", table, err)
		}
		if !exists {
			t.Fatalf("expected table %s to exist", table)
		}
	}

	expectedIndexes := []string{
		"uq_accounts_username_lower",
		"uq_accounts_email_lower",
		"idx_accounts_leaderboard",
		"idx_matches_p1_created",
		"idx_matches_p2_created",
		"idx_chess_games_bucket",
		"idx_crawl_players_pending",
	}
	for _, idx := range expectedIndexes {
		var exists bool
		err := pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM pg_indexes
				WHERE schemaname = 'public' AND indexname = $1
			)`, idx).Scan(&exists)
		if err != nil {
			t.Fatalf("check index %s: %v", idx, err)
		}
		if !exists {
			t.Fatalf("expected index %s to exist", idx)
		}
	}

	// Verify constraints inside a transaction that is always rolled back.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()

	var p1ID, p2ID string
	if err := tx.QueryRow(ctx,
		`INSERT INTO accounts (username, email, password_hash) VALUES ('Alice_1', 'alice@example.com', 'hash1') RETURNING id`,
	).Scan(&p1ID); err != nil {
		t.Fatalf("insert valid account p1: %v", err)
	}
	if err := tx.QueryRow(ctx,
		`INSERT INTO accounts (username, email, password_hash) VALUES ('Bob_2', 'bob@example.com', 'hash2') RETURNING id`,
	).Scan(&p2ID); err != nil {
		t.Fatalf("insert valid account p2: %v", err)
	}

	expectPGCode(t, ctx, tx, "sp_dup_username_ci", "23505",
		`INSERT INTO accounts (username, email, password_hash) VALUES ('alice_1', 'other@example.com', 'hash')`)
	expectPGCode(t, ctx, tx, "sp_dup_email_ci", "23505",
		`INSERT INTO accounts (username, email, password_hash) VALUES ('Charlie', 'ALICE@example.com', 'hash')`)
	expectPGCode(t, ctx, tx, "sp_bad_username", "23514",
		`INSERT INTO accounts (username, email, password_hash) VALUES ('a!', 'bad@example.com', 'hash')`)
	expectPGCode(t, ctx, tx, "sp_rating_low", "23514",
		`INSERT INTO accounts (username, email, password_hash, rating) VALUES ('LowUser', 'low@example.com', 'hash', 399.9)`)
	expectPGCode(t, ctx, tx, "sp_rating_high", "23514",
		`INSERT INTO accounts (username, email, password_hash, rating) VALUES ('HighUser', 'high@example.com', 'hash', 4000.1)`)

	if _, err := tx.Exec(ctx, `
		INSERT INTO matches (p1_id, p2_id, p1_total, p2_total, outcome, p1_rating_before, p1_rating_after, p2_rating_before, p2_rating_after, rounds)
		VALUES ($1, $2, 2400, 2200, 'P1_WIN', 1500, 1650, 1500, 1350, '[]'::jsonb)
	`, p1ID, p2ID); err != nil {
		t.Fatalf("insert valid match: %v", err)
	}
	expectPGCode(t, ctx, tx, "sp_bad_outcome", "23514", `
		INSERT INTO matches (p1_id, p2_id, p1_total, p2_total, outcome, p1_rating_before, p1_rating_after, p2_rating_before, p2_rating_after, rounds)
		VALUES ($1, $2, 2400, 2200, 'FORFEIT', 1500, 1650, 1500, 1350, '[]'::jsonb)
	`, p1ID, p2ID)
	expectPGCode(t, ctx, tx, "sp_bad_match_fk", "23503", `
		INSERT INTO matches (p1_id, p2_id, p1_total, p2_total, outcome, p1_rating_before, p1_rating_after, p2_rating_before, p2_rating_after, rounds)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, 2400, 2200, 'P1_WIN', 1500, 1650, 1500, 1350, '[]'::jsonb)
	`, p2ID)

	if _, err := tx.Exec(ctx, `
		INSERT INTO chess_games (chess_com_url, elo_bucket, white_elo, black_elo, time_control, initial_clock_sec, result, termination_reason, move_count, moves_json)
		VALUES ('https://www.chess.com/game/live/123', '1200_1600', 1420, 1395, '600', 600, 'WHITE_WIN', 'resignation', 20, '[]'::jsonb)
	`); err != nil {
		t.Fatalf("insert valid chess_game: %v", err)
	}
	expectPGCode(t, ctx, tx, "sp_dup_game_url", "23505", `
		INSERT INTO chess_games (chess_com_url, elo_bucket, white_elo, black_elo, time_control, initial_clock_sec, result, termination_reason, move_count, moves_json)
		VALUES ('https://www.chess.com/game/live/123', '1200_1600', 1420, 1395, '600', 600, 'WHITE_WIN', 'resignation', 20, '[]'::jsonb)
	`)
	expectPGCode(t, ctx, tx, "sp_bad_bucket", "23514", `
		INSERT INTO chess_games (chess_com_url, elo_bucket, white_elo, black_elo, time_control, initial_clock_sec, result, termination_reason, move_count, moves_json)
		VALUES ('https://www.chess.com/game/live/124', '2600_3000', 1420, 1395, '600', 600, 'WHITE_WIN', 'resignation', 20, '[]'::jsonb)
	`)
	expectPGCode(t, ctx, tx, "sp_bad_white_elo", "23514", `
		INSERT INTO chess_games (chess_com_url, elo_bucket, white_elo, black_elo, time_control, initial_clock_sec, result, termination_reason, move_count, moves_json)
		VALUES ('https://www.chess.com/game/live/125', '400_800', 350, 400, '600', 600, 'WHITE_WIN', 'resignation', 20, '[]'::jsonb)
	`)
	expectPGCode(t, ctx, tx, "sp_bad_move_count", "23514", `
		INSERT INTO chess_games (chess_com_url, elo_bucket, white_elo, black_elo, time_control, initial_clock_sec, result, termination_reason, move_count, moves_json)
		VALUES ('https://www.chess.com/game/live/126', '1200_1600', 1420, 1395, '600', 600, 'WHITE_WIN', 'resignation', 14, '[]'::jsonb)
	`)
	expectPGCode(t, ctx, tx, "sp_bad_result", "23514", `
		INSERT INTO chess_games (chess_com_url, elo_bucket, white_elo, black_elo, time_control, initial_clock_sec, result, termination_reason, move_count, moves_json)
		VALUES ('https://www.chess.com/game/live/127', '1200_1600', 1420, 1395, '600', 600, 'TIE', 'resignation', 20, '[]'::jsonb)
	`)

	if _, err := tx.Exec(ctx, `
		INSERT INTO crawl_players (username, last_elo_bucket) VALUES ('sample_player', '1200_1600')
	`); err != nil {
		t.Fatalf("insert valid crawl_player: %v", err)
	}
	expectPGCode(t, ctx, tx, "sp_dup_crawl_player", "23505", `
		INSERT INTO crawl_players (username, last_elo_bucket) VALUES ('sample_player', '1200_1600')
	`)
}
