package store_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"testing"
	"time"

	"github.com/0xeloanxiety/GTE-7/backend/internal/db"
	"github.com/0xeloanxiety/GTE-7/backend/internal/glicko2"
	"github.com/0xeloanxiety/GTE-7/backend/internal/pgn"
	"github.com/0xeloanxiety/GTE-7/backend/internal/scoring"
	"github.com/0xeloanxiety/GTE-7/backend/internal/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

const defaultTestDatabaseURL = "postgres://postgres:postgres@localhost:5432/guesstheelo?sslmode=disable"

func openMigratedPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = defaultTestDatabaseURL
	}

	pool, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open test postgres: %v", err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		pool.Close()
		t.Fatalf("migrate test postgres: %v", err)
	}

	// Clean all application tables so every test starts from a deterministic state.
	if _, err := pool.Exec(ctx, `TRUNCATE matches, accounts, chess_games, crawl_players RESTART IDENTITY CASCADE`); err != nil {
		pool.Close()
		t.Fatalf("truncate tables: %v", err)
	}

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `TRUNCATE matches, accounts, chess_games, crawl_players RESTART IDENTITY CASCADE`)
		pool.Close()
	})
	return pool
}

func sampleGame(idSuffix, bucket string, whiteElo, blackElo int) *pgn.SanitizedGame {
	return &pgn.SanitizedGame{
		ChessComURL:       fmt.Sprintf("https://www.chess.com/game/live/test-%s", idSuffix),
		EloBucket:         bucket,
		WhiteElo:          whiteElo,
		BlackElo:          blackElo,
		TimeControl:       "600",
		InitialClockSec:   600,
		Result:            "WHITE_WIN",
		TerminationReason: "resignation",
		MoveCount:         15,
		Moves: []pgn.Ply{
			{SAN: "e4", WhiteClockSec: 599.0, BlackClockSec: 600.0},
			{SAN: "e5", WhiteClockSec: 599.0, BlackClockSec: 598.5},
		},
	}
}

func TestAccountAndMatchStoreAtomicGlicko2(t *testing.T) {
	pool := openMigratedPool(t)
	ctx := context.Background()

	accounts := store.NewAccountStore(pool)
	matches := store.NewMatchStore(pool)
	games := store.NewGameStore(pool)

	p1, err := accounts.Create(ctx, "Alice_Test", "alice@example.com", "hash1")
	if err != nil {
		t.Fatalf("create p1: %v", err)
	}
	if _, err := accounts.Create(ctx, "alice_test", "other@example.com", "hash"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("expected ErrConflict on duplicate username, got: %v", err)
	}
	p2, err := accounts.Create(ctx, "Bob_Test", "bob@example.com", "hash2")
	if err != nil {
		t.Fatalf("create p2: %v", err)
	}

	// Case-insensitive login lookups.
	if got, err := accounts.GetByLogin(ctx, "ALICE@EXAMPLE.COM"); err != nil || got.ID != p1.ID {
		t.Fatalf("GetByLogin email failed: %+v err=%v", got, err)
	}
	if got, err := accounts.GetByUsername(ctx, "bob_test"); err != nil || got.ID != p2.ID {
		t.Fatalf("GetByUsername failed: %+v err=%v", got, err)
	}
	if _, err := accounts.GetByID(ctx, "not-a-uuid"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for invalid UUID, got: %v", err)
	}

	// Insert 3 games to reference in match rounds.
	for i := 1; i <= 3; i++ {
		if _, err := games.InsertIfNew(ctx, sampleGame(fmt.Sprintf("m-%d", i), "1200_1600", 1400, 1420)); err != nil {
			t.Fatalf("insert game %d: %v", i, err)
		}
	}
	selected, err := games.SelectRandomGames(ctx, 3, nil)
	if err != nil {
		t.Fatalf("select games: %v", err)
	}

	guess1, guess2 := 1400, 1600
	rounds := []store.RoundSummary{
		{Round: 1, ChessGameID: selected[0].ID, TargetSide: "WHITE", TargetElo: 1400, WhiteElo: 1400, BlackElo: 1420, P1Guess: &guess1, P2Guess: &guess2, P1Score: 1000, P2Score: 779},
		{Round: 2, ChessGameID: selected[1].ID, TargetSide: "BLACK", TargetElo: 1420, WhiteElo: 1400, BlackElo: 1420, P1Guess: &guess1, P2Guess: nil, P1Score: 998, P2Score: 0},
		{Round: 3, ChessGameID: selected[2].ID, TargetSide: "WHITE", TargetElo: 1400, WhiteElo: 1400, BlackElo: 1420, P1Guess: &guess1, P2Guess: &guess2, P1Score: 1000, P2Score: 779},
	}

	recorded, err := matches.RecordRatedMatch(ctx, store.RecordMatchInput{
		P1ID:    p1.ID,
		P2ID:    p2.ID,
		P1Total: 2998,
		P2Total: 1558,
		Outcome: scoring.OutcomeP1Win,
		P1Score: 1.0,
		P2Score: 0.0,
		Rounds:  rounds,
	}, glicko2.DefaultParams())
	if err != nil {
		t.Fatalf("RecordRatedMatch failed: %v", err)
	}

	// Verify rating updates were symmetric from identical 1500/350/0.06 starting states.
	if recorded.P1After.Rating <= 1500 || recorded.P2After.Rating >= 1500 {
		t.Fatalf("unexpected rating movement: p1=%v p2=%v", recorded.P1After.Rating, recorded.P2After.Rating)
	}
	if math.Abs((recorded.P1After.Rating-1500)-(1500-recorded.P2After.Rating)) > 1e-6 {
		t.Fatalf("expected symmetric deltas: p1=%v p2=%v", recorded.P1After.Rating, recorded.P2After.Rating)
	}
	if recorded.P1After.MatchesPlayed != 1 || recorded.P1After.Wins != 1 || recorded.P1After.PeakRating != recorded.P1After.Rating {
		t.Fatalf("unexpected p1 counters: %+v", recorded.P1After)
	}
	if recorded.P2After.MatchesPlayed != 1 || recorded.P2After.Losses != 1 || recorded.P2After.PeakRating != 1500 {
		t.Fatalf("unexpected p2 counters: %+v", recorded.P2After)
	}

	// Verify Match read, history listing, leaderboard, and UsedGameIDsForAccounts.
	fetched, err := matches.GetByID(ctx, recorded.Match.ID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if fetched.P1Username != "Alice_Test" || fetched.P2Username != "Bob_Test" || len(fetched.Rounds) != 3 {
		t.Fatalf("unexpected fetched match: %+v", fetched)
	}
	if fetched.Rounds[1].P2Guess != nil {
		t.Fatalf("expected nil P2Guess preserved in JSONB, got %v", *fetched.Rounds[1].P2Guess)
	}

	history, err := matches.ListByAccount(ctx, p2.ID, 10)
	if err != nil || len(history) != 1 || history[0].ID != recorded.Match.ID {
		t.Fatalf("unexpected match history for p2: %+v err=%v", history, err)
	}

	board, total, err := accounts.ListLeaderboard(ctx, 50, 0)
	if err != nil || total != 2 || len(board) != 2 || board[0].ID != p1.ID {
		t.Fatalf("unexpected leaderboard: total=%d board=%+v err=%v", total, board, err)
	}

	usedIDs, err := matches.UsedGameIDsForAccounts(ctx, []string{p1.ID})
	if err != nil || len(usedIDs) != 3 {
		t.Fatalf("expected 3 used game IDs for p1, got %v err=%v", usedIDs, err)
	}

	// Verify failed transaction leaves accounts untouched (e.g., unknown opponent).
	if _, err := matches.RecordRatedMatch(ctx, store.RecordMatchInput{
		P1ID:    p1.ID,
		P2ID:    "00000000-0000-0000-0000-000000000099",
		P1Total: 1000,
		P2Total: 500,
		Outcome: scoring.OutcomeP1Win,
		P1Score: 1.0,
		P2Score: 0.0,
		Rounds:  rounds,
	}, glicko2.DefaultParams()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing p2, got: %v", err)
	}
	p1Check, err := accounts.GetByID(ctx, p1.ID)
	if err != nil || p1Check.MatchesPlayed != 1 {
		t.Fatalf("expected p1 unchanged after aborted tx, got: %+v err=%v", p1Check, err)
	}
}

func TestGameStoreDeduplicationAndRandomFallback(t *testing.T) {
	pool := openMigratedPool(t)
	ctx := context.Background()
	games := store.NewGameStore(pool)

	// Insert duplicate URL: second call must return false, nil.
	g := sampleGame("dup-1", "800_1200", 1000, 1020)
	inserted, err := games.InsertIfNew(ctx, g)
	if err != nil || !inserted {
		t.Fatalf("first insert failed: inserted=%v err=%v", inserted, err)
	}
	inserted, err = games.InsertIfNew(ctx, g)
	if err != nil || inserted {
		t.Fatalf("duplicate insert expected (false, nil), got (%v, %v)", inserted, err)
	}

	// Insert 4 more games (5 total).
	for i := 2; i <= 5; i++ {
		if _, err := games.InsertIfNew(ctx, sampleGame(fmt.Sprintf("dup-%d", i), "1200_1600", 1400, 1410)); err != nil {
			t.Fatalf("insert game %d: %v", i, err)
		}
	}

	counts, err := games.BucketCounts(ctx)
	if err != nil {
		t.Fatalf("BucketCounts failed: %v", err)
	}
	if counts["800_1200"] != 1 || counts["1200_1600"] != 4 || counts["400_800"] != 0 || len(counts) != 5 {
		t.Fatalf("unexpected bucket counts: %+v", counts)
	}

	firstPick, err := games.SelectRandomGames(ctx, 3, nil)
	if err != nil || len(firstPick) != 3 {
		t.Fatalf("first random pick failed: len=%d err=%v", len(firstPick), err)
	}
	used := []string{firstPick[0].ID, firstPick[1].ID, firstPick[2].ID}

	// Only 2 unused games remain (< 3), so selector must cleanly fall back to full pool of 5.
	fallbackPick, err := games.SelectRandomGames(ctx, 3, used)
	if err != nil || len(fallbackPick) != 3 {
		t.Fatalf("fallback pick failed: len=%d err=%v", len(fallbackPick), err)
	}

	// Add 1 more game (6 total, 3 unused): now selector must exclude all 3 used IDs.
	if _, err := games.InsertIfNew(ctx, sampleGame("dup-6", "1600_2000", 1700, 1750)); err != nil {
		t.Fatalf("insert game 6: %v", err)
	}
	unseenPick, err := games.SelectRandomGames(ctx, 3, used)
	if err != nil || len(unseenPick) != 3 {
		t.Fatalf("unseen pick failed: len=%d err=%v", len(unseenPick), err)
	}
	usedSet := map[string]bool{used[0]: true, used[1]: true, used[2]: true}
	for _, picked := range unseenPick {
		if usedSet[picked.ID] {
			t.Fatalf("expected used game %s to be excluded when >= 3 unseen games exist", picked.ID)
		}
	}

	urls, err := games.GetURLsByIDs(ctx, used)
	if err != nil || len(urls) != 3 {
		t.Fatalf("GetURLsByIDs failed: urls=%v err=%v", urls, err)
	}
}

func TestCrawlStorePriorityAndETag(t *testing.T) {
	pool := openMigratedPool(t)
	ctx := context.Background()
	crawl := store.NewCrawlStore(pool)

	count, err := crawl.Count(ctx)
	if err != nil || count != 0 {
		t.Fatalf("expected empty crawl_players, got count=%d err=%v", count, err)
	}

	// Enqueue an older player in a full bucket, then a newer player in an under-quota bucket.
	if inserted, err := crawl.Enqueue(ctx, "FullBucketPlayer", "1200_1600"); err != nil || !inserted {
		t.Fatalf("enqueue first: inserted=%v err=%v", inserted, err)
	}
	time.Sleep(5 * time.Millisecond)
	if inserted, err := crawl.Enqueue(ctx, "UnderQuotaPlayer", "400_800"); err != nil || !inserted {
		t.Fatalf("enqueue second: inserted=%v err=%v", inserted, err)
	}
	if inserted, err := crawl.Enqueue(ctx, "underquotaplayer", "400_800"); err != nil || inserted {
		t.Fatalf("expected duplicate case-insensitive enqueue ignored, got (%v, %v)", inserted, err)
	}

	next, err := crawl.NextPending(ctx, []string{"400_800"})
	if err != nil || next.Username != "underquotaplayer" {
		t.Fatalf("expected under-quota player prioritized, got %+v err=%v", next, err)
	}

	now := time.Now().UTC()
	if err := crawl.MarkCrawled(ctx, next.Username, "400_800", `"etag-v1"`, now); err != nil {
		t.Fatalf("MarkCrawled failed: %v", err)
	}
	var savedETag string
	if err := pool.QueryRow(ctx, `SELECT etag FROM crawl_players WHERE username = $1`, next.Username).Scan(&savedETag); err != nil {
		t.Fatalf("verify saved etag: %v", err)
	}
	if savedETag != `"etag-v1"` {
		t.Fatalf("expected persisted etag \"etag-v1\", got %q", savedETag)
	}

	// Verify next pending is now fullbucketplayer.
	next, err = crawl.NextPending(ctx, []string{"400_800"})
	if err != nil || next.Username != "fullbucketplayer" {
		t.Fatalf("expected remaining player fullbucketplayer, got %+v err=%v", next, err)
	}

	// Verify batch enqueue deduplicates and ignores empty usernames.
	batchAdded, err := crawl.EnqueueBatch(ctx, []store.CrawlPlayer{
		{Username: "BatchOne", LastEloBucket: "2000_2600"},
		{Username: "batchone", LastEloBucket: "2000_2600"},
		{Username: "  "},
		{Username: "BatchTwo", LastEloBucket: "1600_2000"},
	})
	if err != nil || batchAdded != 2 {
		t.Fatalf("expected 2 players added by batch, got %d err=%v", batchAdded, err)
	}
}
