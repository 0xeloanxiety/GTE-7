package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/0xeloanxiety/GTE-7/backend/internal/glicko2"
	"github.com/0xeloanxiety/GTE-7/backend/internal/scoring"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RoundSummary matches the matches.rounds JSONB element shape in SPEC.md §4.
type RoundSummary struct {
	Round       int    `json:"round"`
	ChessGameID string `json:"chessGameId"`
	TargetSide  string `json:"targetSide"`
	TargetElo   int    `json:"targetElo"`
	WhiteElo    int    `json:"whiteElo"`
	BlackElo    int    `json:"blackElo"`
	P1Guess     *int   `json:"p1Guess"`
	P2Guess     *int   `json:"p2Guess"`
	P1Score     int    `json:"p1Score"`
	P2Score     int    `json:"p2Score"`
}

// Match represents a completed Rated 1v1 Match record.
type Match struct {
	ID             string
	P1ID           string
	P2ID           string
	P1Username     string
	P2Username     string
	P1Total        int
	P2Total        int
	Outcome        scoring.Outcome
	P1RatingBefore float64
	P1RatingAfter  float64
	P2RatingBefore float64
	P2RatingAfter  float64
	Rounds         []RoundSummary
	CreatedAt      time.Time
}

// RecordMatchInput carries the finalized Rated 1v1 scores and rounds to persist.
type RecordMatchInput struct {
	P1ID    string
	P2ID    string
	P1Total int
	P2Total int
	Outcome scoring.Outcome
	P1Score float64
	P2Score float64
	Rounds  []RoundSummary
}

// RecordedMatch returns the persisted Match alongside both updated Account states.
type RecordedMatch struct {
	Match   Match
	P1After Account
	P2After Account
}

// MatchStore manages atomic Rated 1v1 Match recording and history queries.
type MatchStore struct {
	pool *pgxpool.Pool
}

// NewMatchStore creates a MatchStore backed by pool.
func NewMatchStore(pool *pgxpool.Pool) *MatchStore {
	return &MatchStore{pool: pool}
}

// RecordRatedMatch atomically locks both Account rows, computes simultaneous
// Glicko-2 updates from committed pre-match ratings, updates both Accounts
// (including peak_rating and W/D/L counters), and inserts the Match record.
func (s *MatchStore) RecordRatedMatch(ctx context.Context, input RecordMatchInput, params glicko2.Params) (RecordedMatch, error) {
	if input.P1ID == "" || input.P2ID == "" || input.P1ID == input.P2ID {
		return RecordedMatch{}, errors.New("match requires two distinct account IDs")
	}
	if len(input.Rounds) == 0 {
		return RecordedMatch{}, errors.New("match requires at least one round summary")
	}
	if input.Outcome != scoring.OutcomeP1Win && input.Outcome != scoring.OutcomeP2Win && input.Outcome != scoring.OutcomeDraw {
		return RecordedMatch{}, fmt.Errorf("invalid match outcome %q", input.Outcome)
	}

	roundsJSON, err := json.Marshal(input.Rounds)
	if err != nil {
		return RecordedMatch{}, fmt.Errorf("marshal match rounds: %w", err)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return RecordedMatch{}, fmt.Errorf("begin match transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()

	// Lock both rows in deterministic UUID order to avoid lock-ordering deadlocks.
	locked, err := lockMatchAccounts(ctx, tx, input.P1ID, input.P2ID)
	if err != nil {
		return RecordedMatch{}, err
	}
	p1Before, ok := locked[input.P1ID]
	if !ok {
		return RecordedMatch{}, fmt.Errorf("lock p1 account: %w", ErrNotFound)
	}
	p2Before, ok := locked[input.P2ID]
	if !ok {
		return RecordedMatch{}, fmt.Errorf("lock p2 account: %w", ErrNotFound)
	}

	p1RatingAfter, p2RatingAfter, err := glicko2.UpdateMatch(
		glicko2.Rating{Value: p1Before.Rating, RD: p1Before.RD, Volatility: p1Before.Volatility},
		glicko2.Rating{Value: p2Before.Rating, RD: p2Before.RD, Volatility: p2Before.Volatility},
		input.P1Score,
		params,
	)
	if err != nil {
		return RecordedMatch{}, fmt.Errorf("compute glicko2 update: %w", err)
	}

	p1Win, p1Draw, p1Loss, p2Win, p2Draw, p2Loss := outcomeDeltas(input.Outcome)

	p1After, err := updateAccountRating(ctx, tx, p1Before, p1RatingAfter, p1Win, p1Draw, p1Loss)
	if err != nil {
		return RecordedMatch{}, fmt.Errorf("update p1 account: %w", err)
	}
	p2After, err := updateAccountRating(ctx, tx, p2Before, p2RatingAfter, p2Win, p2Draw, p2Loss)
	if err != nil {
		return RecordedMatch{}, fmt.Errorf("update p2 account: %w", err)
	}

	const insertMatchSQL = `
		INSERT INTO matches (
			p1_id, p2_id, p1_total, p2_total, outcome,
			p1_rating_before, p1_rating_after, p2_rating_before, p2_rating_after, rounds
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING id, created_at`

	var matchID string
	var createdAt time.Time
	err = tx.QueryRow(ctx, insertMatchSQL,
		input.P1ID, input.P2ID, input.P1Total, input.P2Total, string(input.Outcome),
		p1Before.Rating, p1After.Rating, p2Before.Rating, p2After.Rating, roundsJSON,
	).Scan(&matchID, &createdAt)
	if err != nil {
		return RecordedMatch{}, fmt.Errorf("insert match: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return RecordedMatch{}, fmt.Errorf("commit match transaction: %w", err)
	}

	return RecordedMatch{
		Match: Match{
			ID:             matchID,
			P1ID:           input.P1ID,
			P2ID:           input.P2ID,
			P1Username:     p1Before.Username,
			P2Username:     p2Before.Username,
			P1Total:        input.P1Total,
			P2Total:        input.P2Total,
			Outcome:        input.Outcome,
			P1RatingBefore: p1Before.Rating,
			P1RatingAfter:  p1After.Rating,
			P2RatingBefore: p2Before.Rating,
			P2RatingAfter:  p2After.Rating,
			Rounds:         input.Rounds,
			CreatedAt:      createdAt,
		},
		P1After: p1After,
		P2After: p2After,
	}, nil
}

// GetByID fetches a completed Match by UUID along with both usernames.
func (s *MatchStore) GetByID(ctx context.Context, id string) (Match, error) {
	const q = `
		SELECT
			m.id, m.p1_id, m.p2_id, p1.username, p2.username,
			m.p1_total, m.p2_total, m.outcome,
			m.p1_rating_before, m.p1_rating_after, m.p2_rating_before, m.p2_rating_after,
			m.rounds, m.created_at
		FROM matches m
		JOIN accounts p1 ON p1.id = m.p1_id
		JOIN accounts p2 ON p2.id = m.p2_id
		WHERE m.id = $1`

	m, err := scanMatch(s.pool.QueryRow(ctx, q, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) || isPGCode(err, "22P02") {
			return Match{}, ErrNotFound
		}
		return Match{}, fmt.Errorf("get match by id: %w", err)
	}
	return m, nil
}

// ListByAccount returns recent completed Matches involving accountID, newest first.
func (s *MatchStore) ListByAccount(ctx context.Context, accountID string, limit int) ([]Match, error) {
	if limit <= 0 {
		limit = 20
	}

	const q = `
		SELECT
			m.id, m.p1_id, m.p2_id, p1.username, p2.username,
			m.p1_total, m.p2_total, m.outcome,
			m.p1_rating_before, m.p1_rating_after, m.p2_rating_before, m.p2_rating_after,
			m.rounds, m.created_at
		FROM matches m
		JOIN accounts p1 ON p1.id = m.p1_id
		JOIN accounts p2 ON p2.id = m.p2_id
		WHERE m.p1_id = $1 OR m.p2_id = $1
		ORDER BY m.created_at DESC
		LIMIT $2`

	rows, err := s.pool.Query(ctx, q, accountID, limit)
	if err != nil {
		return nil, fmt.Errorf("list matches by account: %w", err)
	}
	defer rows.Close()

	matches := make([]Match, 0)
	for rows.Next() {
		m, err := scanMatch(rows)
		if err != nil {
			return nil, fmt.Errorf("scan match row: %w", err)
		}
		matches = append(matches, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate match rows: %w", err)
	}
	return matches, nil
}

// UsedGameIDsForAccounts returns distinct Chess Game IDs previously played in
// any completed Rated 1v1 Match involving any of the given Account IDs.
func (s *MatchStore) UsedGameIDsForAccounts(ctx context.Context, accountIDs []string) ([]string, error) {
	if len(accountIDs) == 0 {
		return nil, nil
	}

	const q = `
		SELECT DISTINCT elem->>'chessGameId'
		FROM matches m, jsonb_array_elements(m.rounds) AS elem
		WHERE (m.p1_id = ANY($1::uuid[]) OR m.p2_id = ANY($1::uuid[]))
		  AND elem->>'chessGameId' IS NOT NULL
		  AND elem->>'chessGameId' <> ''`

	rows, err := s.pool.Query(ctx, q, accountIDs)
	if err != nil {
		return nil, fmt.Errorf("query used game IDs for accounts: %w", err)
	}
	defer rows.Close()

	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan used game ID: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate used game IDs: %w", err)
	}
	return ids, nil
}

func lockMatchAccounts(ctx context.Context, tx pgx.Tx, p1ID, p2ID string) (map[string]Account, error) {
	const q = `
		SELECT ` + accountSelectCols + `
		FROM accounts
		WHERE id = ANY($1::uuid[])
		ORDER BY id ASC
		FOR UPDATE`

	rows, err := tx.Query(ctx, q, []string{p1ID, p2ID})
	if err != nil {
		if isPGCode(err, "22P02") {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("lock accounts for match: %w", err)
	}
	defer rows.Close()

	locked := make(map[string]Account, 2)
	for rows.Next() {
		acct, err := scanAccount(rows)
		if err != nil {
			return nil, fmt.Errorf("scan locked account: %w", err)
		}
		locked[acct.ID] = acct
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate locked accounts: %w", err)
	}
	return locked, nil
}

func updateAccountRating(ctx context.Context, tx pgx.Tx, before Account, next glicko2.Rating, winDelta, drawDelta, lossDelta int) (Account, error) {
	peak := math.Max(before.PeakRating, next.Value)
	const q = `
		UPDATE accounts
		SET rating = $2,
		    peak_rating = $3,
		    rd = $4,
		    volatility = $5,
		    matches_played = matches_played + 1,
		    wins = wins + $6,
		    draws = draws + $7,
		    losses = losses + $8,
		    updated_at = NOW()
		WHERE id = $1
		RETURNING ` + accountSelectCols

	return scanAccount(tx.QueryRow(ctx, q,
		before.ID, next.Value, peak, next.RD, next.Volatility,
		winDelta, drawDelta, lossDelta,
	))
}

func outcomeDeltas(outcome scoring.Outcome) (p1Win, p1Draw, p1Loss, p2Win, p2Draw, p2Loss int) {
	switch outcome {
	case scoring.OutcomeP1Win:
		return 1, 0, 0, 0, 0, 1
	case scoring.OutcomeP2Win:
		return 0, 0, 1, 1, 0, 0
	default:
		return 0, 1, 0, 0, 1, 0
	}
}

func scanMatch(row pgx.Row) (Match, error) {
	var m Match
	var outcome string
	var roundsRaw []byte
	err := row.Scan(
		&m.ID, &m.P1ID, &m.P2ID, &m.P1Username, &m.P2Username,
		&m.P1Total, &m.P2Total, &outcome,
		&m.P1RatingBefore, &m.P1RatingAfter, &m.P2RatingBefore, &m.P2RatingAfter,
		&roundsRaw, &m.CreatedAt,
	)
	if err != nil {
		return Match{}, err
	}
	m.Outcome = scoring.Outcome(outcome)
	if err := json.Unmarshal(roundsRaw, &m.Rounds); err != nil {
		return Match{}, fmt.Errorf("unmarshal match rounds: %w", err)
	}
	return m, nil
}
