package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/0xeloanxiety/GTE-7/backend/internal/pgn"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// AllBuckets lists the five canonical Elo buckets in ascending order.
var AllBuckets = []string{"400_800", "800_1200", "1200_1600", "1600_2000", "2000_2600"}

// ChessGame represents a persisted, sanitized Chess Game record.
type ChessGame struct {
	ID                string
	ChessComURL       string
	EloBucket         string
	WhiteElo          int
	BlackElo          int
	TimeControl       string
	InitialClockSec   int
	Result            string
	TerminationReason string
	MoveCount         int
	Moves             []pgn.Ply
	CreatedAt         time.Time
}

// GameStore handles persistence and random sampling of sanitized Chess Games.
type GameStore struct {
	pool *pgxpool.Pool
}

// NewGameStore creates a GameStore backed by pool.
func NewGameStore(pool *pgxpool.Pool) *GameStore {
	return &GameStore{pool: pool}
}

// InsertIfNew inserts game unless chess_com_url already exists.
// It returns true if a new row was inserted and false if ignored as duplicate.
func (s *GameStore) InsertIfNew(ctx context.Context, game *pgn.SanitizedGame) (bool, error) {
	movesJSON, err := json.Marshal(game.Moves)
	if err != nil {
		return false, fmt.Errorf("marshal sanitized moves: %w", err)
	}

	const q = `
		INSERT INTO chess_games (
			chess_com_url, elo_bucket, white_elo, black_elo,
			time_control, initial_clock_sec, result, termination_reason,
			move_count, moves_json
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (chess_com_url) DO NOTHING`

	tag, err := s.pool.Exec(ctx, q,
		game.ChessComURL, game.EloBucket, game.WhiteElo, game.BlackElo,
		game.TimeControl, game.InitialClockSec, game.Result, game.TerminationReason,
		game.MoveCount, movesJSON,
	)
	if err != nil {
		return false, fmt.Errorf("insert chess game: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// BucketCounts returns the number of stored Chess Games for all five Elo buckets.
func (s *GameStore) BucketCounts(ctx context.Context) (map[string]int, error) {
	counts := make(map[string]int, len(AllBuckets))
	for _, b := range AllBuckets {
		counts[b] = 0
	}

	rows, err := s.pool.Query(ctx, `SELECT elo_bucket, COUNT(*) FROM chess_games GROUP BY elo_bucket`)
	if err != nil {
		return nil, fmt.Errorf("query chess game bucket counts: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var bucket string
		var count int
		if err := rows.Scan(&bucket, &count); err != nil {
			return nil, fmt.Errorf("scan bucket count: %w", err)
		}
		counts[bucket] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate bucket counts: %w", err)
	}
	return counts, nil
}

// SelectRandomGames returns count distinct Chess Games chosen uniformly at random,
// excluding usedGameIDs. If fewer than count unused games exist, it cleanly falls
// back to sampling count distinct games from the entire pool (SPEC.md §6).
func (s *GameStore) SelectRandomGames(ctx context.Context, count int, usedGameIDs []string) ([]ChessGame, error) {
	if count <= 0 {
		return nil, fmt.Errorf("count must be positive, got %d", count)
	}

	if len(usedGameIDs) > 0 {
		games, err := s.queryRandom(ctx, count, usedGameIDs)
		if err != nil {
			return nil, err
		}
		if len(games) == count {
			return games, nil
		}
		// Fewer than count unseen games remain: fall back to the full pool so
		// the match still receives count distinct games.
	}

	games, err := s.queryRandom(ctx, count, nil)
	if err != nil {
		return nil, err
	}
	if len(games) < count {
		return nil, fmt.Errorf("%w: need %d, have %d", ErrInsufficientGames, count, len(games))
	}
	return games, nil
}

// GetURLsByIDs fetches chess_com_url values keyed by game UUID for match inspection.
func (s *GameStore) GetURLsByIDs(ctx context.Context, ids []string) (map[string]string, error) {
	urls := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return urls, nil
	}

	rows, err := s.pool.Query(ctx, `SELECT id, chess_com_url FROM chess_games WHERE id = ANY($1::uuid[])`, ids)
	if err != nil {
		return nil, fmt.Errorf("query chess game URLs: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id, url string
		if err := rows.Scan(&id, &url); err != nil {
			return nil, fmt.Errorf("scan chess game URL: %w", err)
		}
		urls[id] = url
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate chess game URLs: %w", err)
	}
	return urls, nil
}

func (s *GameStore) queryRandom(ctx context.Context, count int, excludeIDs []string) ([]ChessGame, error) {
	const baseCols = `
		id, chess_com_url, elo_bucket, white_elo, black_elo,
		time_control, initial_clock_sec, result, termination_reason,
		move_count, moves_json, created_at`

	var (
		rows pgx.Rows
		err  error
	)
	if len(excludeIDs) > 0 {
		q := `SELECT ` + baseCols + ` FROM chess_games WHERE NOT (id = ANY($2::uuid[])) ORDER BY RANDOM() LIMIT $1`
		rows, err = s.pool.Query(ctx, q, count, excludeIDs)
	} else {
		q := `SELECT ` + baseCols + ` FROM chess_games ORDER BY RANDOM() LIMIT $1`
		rows, err = s.pool.Query(ctx, q, count)
	}
	if err != nil {
		return nil, fmt.Errorf("select random chess games: %w", err)
	}
	defer rows.Close()

	games := make([]ChessGame, 0, count)
	for rows.Next() {
		var g ChessGame
		var movesRaw []byte
		if err := rows.Scan(
			&g.ID, &g.ChessComURL, &g.EloBucket, &g.WhiteElo, &g.BlackElo,
			&g.TimeControl, &g.InitialClockSec, &g.Result, &g.TerminationReason,
			&g.MoveCount, &movesRaw, &g.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan chess game: %w", err)
		}
		if err := json.Unmarshal(movesRaw, &g.Moves); err != nil {
			return nil, fmt.Errorf("unmarshal chess game moves: %w", err)
		}
		games = append(games, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate chess games: %w", err)
	}
	return games, nil
}
