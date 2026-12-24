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

// CrawlPlayer represents one entry in the resumable Chess.com snowball queue.
type CrawlPlayer struct {
	Username      string
	LastCrawledAt *time.Time
	LastEloBucket string
	ETag          string
	QueuedAt      time.Time
}

// CrawlStore persists the crawl_players queue and conditional-GET ETags.
type CrawlStore struct {
	pool *pgxpool.Pool
}

// NewCrawlStore creates a CrawlStore backed by pool.
func NewCrawlStore(pool *pgxpool.Pool) *CrawlStore {
	return &CrawlStore{pool: pool}
}

// Count returns the total number of rows currently stored in crawl_players.
func (s *CrawlStore) Count(ctx context.Context) (int, error) {
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM crawl_players`).Scan(&count); err != nil {
		return 0, fmt.Errorf("count crawl players: %w", err)
	}
	return count, nil
}

// Enqueue inserts username (lowercased) if absent, returning true when newly added.
func (s *CrawlStore) Enqueue(ctx context.Context, username, eloBucket string) (bool, error) {
	norm := strings.ToLower(strings.TrimSpace(username))
	if norm == "" {
		return false, nil
	}

	const q = `
		INSERT INTO crawl_players (username, last_elo_bucket)
		VALUES ($1, NULLIF($2, ''))
		ON CONFLICT (username) DO NOTHING`

	tag, err := s.pool.Exec(ctx, q, norm, strings.TrimSpace(eloBucket))
	if err != nil {
		return false, fmt.Errorf("enqueue crawl player: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// EnqueueBatch inserts multiple players using a single pgx batch round trip,
// ignoring duplicates and returning the number of newly inserted players.
func (s *CrawlStore) EnqueueBatch(ctx context.Context, players []CrawlPlayer) (int, error) {
	if len(players) == 0 {
		return 0, nil
	}

	const q = `
		INSERT INTO crawl_players (username, last_elo_bucket)
		VALUES ($1, NULLIF($2, ''))
		ON CONFLICT (username) DO NOTHING`

	batch := &pgx.Batch{}
	queued := 0
	for _, p := range players {
		norm := strings.ToLower(strings.TrimSpace(p.Username))
		if norm == "" {
			continue
		}
		batch.Queue(q, norm, strings.TrimSpace(p.LastEloBucket))
		queued++
	}
	if queued == 0 {
		return 0, nil
	}

	br := s.pool.SendBatch(ctx, batch)
	defer func() {
		_ = br.Close()
	}()

	inserted := 0
	for i := 0; i < queued; i++ {
		tag, err := br.Exec()
		if err != nil {
			return inserted, fmt.Errorf("batch enqueue crawl player: %w", err)
		}
		if tag.RowsAffected() == 1 {
			inserted++
		}
	}
	return inserted, nil
}

// NextPending returns the oldest uncrawled player, prioritizing players tagged
// with one of preferredBuckets (under-quota Elo buckets).
func (s *CrawlStore) NextPending(ctx context.Context, preferredBuckets []string) (CrawlPlayer, error) {
	if preferredBuckets == nil {
		preferredBuckets = []string{}
	}

	const q = `
		SELECT username, last_crawled_at, COALESCE(last_elo_bucket, ''), COALESCE(etag, ''), queued_at
		FROM crawl_players
		WHERE last_crawled_at IS NULL
		ORDER BY
			CASE WHEN last_elo_bucket = ANY($1::text[]) THEN 0 ELSE 1 END ASC,
			queued_at ASC
		LIMIT 1`

	var p CrawlPlayer
	err := s.pool.QueryRow(ctx, q, preferredBuckets).Scan(
		&p.Username, &p.LastCrawledAt, &p.LastEloBucket, &p.ETag, &p.QueuedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CrawlPlayer{}, ErrNotFound
		}
		return CrawlPlayer{}, fmt.Errorf("next pending crawl player: %w", err)
	}
	return p, nil
}

// MarkCrawled records completion time and preserves existing bucket/ETag values
// when the caller passes empty strings.
func (s *CrawlStore) MarkCrawled(ctx context.Context, username, eloBucket, etag string, crawledAt time.Time) error {
	norm := strings.ToLower(strings.TrimSpace(username))
	const q = `
		UPDATE crawl_players
		SET last_crawled_at = $2,
		    last_elo_bucket = COALESCE(NULLIF($3, ''), last_elo_bucket),
		    etag = COALESCE(NULLIF($4, ''), etag)
		WHERE username = $1`

	tag, err := s.pool.Exec(ctx, q, norm, crawledAt, strings.TrimSpace(eloBucket), strings.TrimSpace(etag))
	if err != nil {
		return fmt.Errorf("mark crawl player crawled: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
