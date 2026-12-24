package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Account represents a persisted registered player identity and Glicko-2 state.
type Account struct {
	ID            string
	Username      string
	Email         string
	PasswordHash  string
	Rating        float64
	PeakRating    float64
	RD            float64
	Volatility    float64
	MatchesPlayed int
	Wins          int
	Draws         int
	Losses        int
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// AccountStore handles persistence for registered Accounts and leaderboard queries.
type AccountStore struct {
	pool *pgxpool.Pool
}

// NewAccountStore creates an AccountStore backed by pool.
func NewAccountStore(pool *pgxpool.Pool) *AccountStore {
	return &AccountStore{pool: pool}
}

const accountSelectCols = `
	id, username, email, password_hash, rating, peak_rating, rd, volatility,
	matches_played, wins, draws, losses, created_at, updated_at`

func scanAccount(row pgx.Row) (Account, error) {
	var a Account
	err := row.Scan(
		&a.ID, &a.Username, &a.Email, &a.PasswordHash,
		&a.Rating, &a.PeakRating, &a.RD, &a.Volatility,
		&a.MatchesPlayed, &a.Wins, &a.Draws, &a.Losses,
		&a.CreatedAt, &a.UpdatedAt,
	)
	return a, err
}

// Create inserts a new Account with default Glicko-2 rating values.
// Returns ErrConflict if username or email collides case-insensitively.
func (s *AccountStore) Create(ctx context.Context, username, email, passwordHash string) (Account, error) {
	const q = `
		INSERT INTO accounts (username, email, password_hash)
		VALUES ($1, $2, $3)
		RETURNING ` + accountSelectCols

	acct, err := scanAccount(s.pool.QueryRow(ctx, q, strings.TrimSpace(username), strings.TrimSpace(email), passwordHash))
	if err != nil {
		if isPGCode(err, "23505") {
			return Account{}, ErrConflict
		}
		return Account{}, fmt.Errorf("create account: %w", err)
	}
	return acct, nil
}

// GetByID fetches an Account by UUID, mapping missing or malformed IDs to ErrNotFound.
func (s *AccountStore) GetByID(ctx context.Context, id string) (Account, error) {
	const q = `SELECT ` + accountSelectCols + ` FROM accounts WHERE id = $1`
	acct, err := scanAccount(s.pool.QueryRow(ctx, q, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) || isPGCode(err, "22P02") {
			return Account{}, ErrNotFound
		}
		return Account{}, fmt.Errorf("get account by id: %w", err)
	}
	return acct, nil
}

// GetByUsername fetches an Account matching username case-insensitively.
func (s *AccountStore) GetByUsername(ctx context.Context, username string) (Account, error) {
	const q = `SELECT ` + accountSelectCols + ` FROM accounts WHERE LOWER(username) = LOWER($1)`
	acct, err := scanAccount(s.pool.QueryRow(ctx, q, strings.TrimSpace(username)))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Account{}, ErrNotFound
		}
		return Account{}, fmt.Errorf("get account by username: %w", err)
	}
	return acct, nil
}

// GetByEmail fetches an Account matching email case-insensitively.
func (s *AccountStore) GetByEmail(ctx context.Context, email string) (Account, error) {
	const q = `SELECT ` + accountSelectCols + ` FROM accounts WHERE LOWER(email) = LOWER($1)`
	acct, err := scanAccount(s.pool.QueryRow(ctx, q, strings.TrimSpace(email)))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Account{}, ErrNotFound
		}
		return Account{}, fmt.Errorf("get account by email: %w", err)
	}
	return acct, nil
}

// GetByLogin fetches an Account matching either email or username case-insensitively.
func (s *AccountStore) GetByLogin(ctx context.Context, login string) (Account, error) {
	const q = `
		SELECT ` + accountSelectCols + `
		FROM accounts
		WHERE LOWER(email) = LOWER($1) OR LOWER(username) = LOWER($1)
		LIMIT 1`
	acct, err := scanAccount(s.pool.QueryRow(ctx, q, strings.TrimSpace(login)))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Account{}, ErrNotFound
		}
		return Account{}, fmt.Errorf("get account by login: %w", err)
	}
	return acct, nil
}

// ListLeaderboard returns Accounts with at least one completed Match sorted by
// descending Platform Rating along with the total count of ranked Accounts.
func (s *AccountStore) ListLeaderboard(ctx context.Context, limit, offset int) ([]Account, int, error) {
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	var total int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM accounts WHERE matches_played >= 1`).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count leaderboard accounts: %w", err)
	}

	const q = `
		SELECT ` + accountSelectCols + `
		FROM accounts
		WHERE matches_played >= 1
		ORDER BY rating DESC, created_at ASC
		LIMIT $1 OFFSET $2`

	rows, err := s.pool.Query(ctx, q, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("query leaderboard: %w", err)
	}
	defer rows.Close()

	accounts := make([]Account, 0)
	for rows.Next() {
		acct, err := scanAccount(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("scan leaderboard account: %w", err)
		}
		accounts = append(accounts, acct)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate leaderboard rows: %w", err)
	}
	return accounts, total, nil
}
