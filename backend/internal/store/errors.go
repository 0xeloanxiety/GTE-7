// Package store provides pgx/v5 PostgreSQL repositories for Accounts, Matches,
// Chess Games, and the resumable snowball crawler queue.
package store

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

var (
	// ErrNotFound indicates the requested record does not exist.
	ErrNotFound = errors.New("record not found")
	// ErrConflict indicates a unique constraint violation (e.g., duplicate username/email).
	ErrConflict = errors.New("record already exists")
	// ErrInsufficientGames indicates the game pool has fewer distinct games than requested.
	ErrInsufficientGames = errors.New("insufficient chess games in pool")
)

func isPGCode(err error, code string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code
}
