package ingest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/0xeloanxiety/GTE-7/backend/internal/pgn"
	"github.com/0xeloanxiety/GTE-7/backend/internal/store"
)

const (
	defaultMaxSeedsPerSource = 100
	maxArchivesPerPlayer     = 2
)

// DefaultSeedCountries lists starter country endpoints used when crawl_players is empty.
var DefaultSeedCountries = []string{"US", "IN", "GB", "DE", "BR"}

// DefaultSeedClubs lists starter casual club endpoints used when crawl_players is empty.
var DefaultSeedClubs = []string{"chess-com-developer-community", "team-usa", "team-india"}

// APIClient defines the Chess.com PubAPI methods used by Crawler.
type APIClient interface {
	FetchCountryPlayers(ctx context.Context, iso string) ([]string, error)
	FetchClubMembers(ctx context.Context, slug string) ([]string, error)
	FetchPlayerArchives(ctx context.Context, username string) ([]string, error)
	FetchArchiveGames(ctx context.Context, archiveURL, etag string) ([]ArchiveGame, string, bool, error)
}

// GameRepository defines the game persistence methods required by Crawler.
type GameRepository interface {
	BucketCounts(ctx context.Context) (map[string]int, error)
	InsertIfNew(ctx context.Context, game *pgn.SanitizedGame) (bool, error)
}

// CrawlRepository defines the queue persistence methods required by Crawler.
type CrawlRepository interface {
	Count(ctx context.Context) (int, error)
	EnqueueBatch(ctx context.Context, players []store.CrawlPlayer) (int, error)
	NextPending(ctx context.Context, preferredBuckets []string) (store.CrawlPlayer, error)
	MarkCrawled(ctx context.Context, username, eloBucket, etag string, crawledAt time.Time) error
}

// CrawlerOptions customizes seeding sources and per-run safety caps.
type CrawlerOptions struct {
	SeedCountries     []string
	SeedClubs         []string
	MaxSeedsPerSource int
	MaxPlayersPerRun  int
	Logger            *slog.Logger
	Now               func() time.Time
}

// Stats summarizes the outcome of one Crawler.Run execution.
type Stats struct {
	PlayersCrawled    int
	ArchivesFetched   int
	NotModified       int
	GamesInserted     int
	GamesSkipped      int
	GamesQuotaFull    int
	OpponentsEnqueued int
	BucketCounts      map[string]int
}

// Crawler orchestrates seed loading, opponent snowballing, anti-leak PGN
// sanitization, and balanced quota filling across all five Elo buckets.
type Crawler struct {
	api               APIClient
	games             GameRepository
	crawl             CrawlRepository
	seedCountries     []string
	seedClubs         []string
	maxSeedsPerSource int
	maxPlayersPerRun  int
	logger            *slog.Logger
	nowFn             func() time.Time
}

// NewCrawler constructs a Crawler backed by api, games, and crawl stores.
func NewCrawler(api APIClient, games GameRepository, crawl CrawlRepository, opts CrawlerOptions) *Crawler {
	countries := opts.SeedCountries
	if countries == nil {
		countries = DefaultSeedCountries
	}
	clubs := opts.SeedClubs
	if clubs == nil {
		clubs = DefaultSeedClubs
	}
	maxSeeds := opts.MaxSeedsPerSource
	if maxSeeds <= 0 {
		maxSeeds = defaultMaxSeedsPerSource
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}

	return &Crawler{
		api:               api,
		games:             games,
		crawl:             crawl,
		seedCountries:     countries,
		seedClubs:         clubs,
		maxSeedsPerSource: maxSeeds,
		maxPlayersPerRun:  opts.MaxPlayersPerRun,
		logger:            logger,
		nowFn:             nowFn,
	}
}

// Run crawls queued players until every Elo bucket reaches targetPerBucket,
// the queue is exhausted, MaxPlayersPerRun is hit, or ctx is canceled.
func (c *Crawler) Run(ctx context.Context, targetPerBucket int) (Stats, error) {
	if targetPerBucket <= 0 {
		return Stats{}, fmt.Errorf("targetPerBucket must be positive, got %d", targetPerBucket)
	}

	bucketCounts, err := c.games.BucketCounts(ctx)
	if err != nil {
		return Stats{}, err
	}
	stats := Stats{BucketCounts: bucketCounts}

	if len(underQuotaBuckets(bucketCounts, targetPerBucket)) == 0 {
		return stats, nil
	}

	queuedCount, err := c.crawl.Count(ctx)
	if err != nil {
		return stats, err
	}
	if queuedCount == 0 {
		if err := c.seedQueue(ctx, &stats); err != nil {
			return stats, err
		}
	}

	for {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		if c.maxPlayersPerRun > 0 && stats.PlayersCrawled >= c.maxPlayersPerRun {
			return stats, nil
		}

		underQuota := underQuotaBuckets(bucketCounts, targetPerBucket)
		if len(underQuota) == 0 {
			return stats, nil
		}

		player, err := c.crawl.NextPending(ctx, underQuota)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return stats, nil
			}
			return stats, err
		}

		if err := c.crawlPlayer(ctx, player, targetPerBucket, bucketCounts, &stats); err != nil {
			if ctx.Err() != nil {
				return stats, ctx.Err()
			}
			return stats, err
		}
	}
}

func (c *Crawler) seedQueue(ctx context.Context, stats *Stats) error {
	seeds := make([]store.CrawlPlayer, 0)

	for _, iso := range c.seedCountries {
		players, err := c.api.FetchCountryPlayers(ctx, iso)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			c.logger.Warn("seed country fetch failed", "country", iso, "err", err)
			continue
		}
		seeds = append(seeds, capPlayers(players, c.maxSeedsPerSource)...)
	}

	for _, slug := range c.seedClubs {
		members, err := c.api.FetchClubMembers(ctx, slug)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			c.logger.Warn("seed club fetch failed", "club", slug, "err", err)
			continue
		}
		seeds = append(seeds, capPlayers(members, c.maxSeedsPerSource)...)
	}

	if len(seeds) == 0 {
		return errors.New("seed loading produced zero starter usernames")
	}

	added, err := c.crawl.EnqueueBatch(ctx, seeds)
	if err != nil {
		return err
	}
	stats.OpponentsEnqueued += added
	c.logger.Info("seeded crawl_players queue", "added", added)
	return nil
}

func (c *Crawler) crawlPlayer(
	ctx context.Context,
	player store.CrawlPlayer,
	targetPerBucket int,
	bucketCounts map[string]int,
	stats *Stats,
) error {
	archives, err := c.api.FetchPlayerArchives(ctx, player.Username)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c.logger.Warn("fetch player archives failed", "username", player.Username, "err", err)
		return c.finishPlayer(ctx, player.Username, "", player.ETag, stats)
	}

	if len(archives) == 0 {
		return c.finishPlayer(ctx, player.Username, "", player.ETag, stats)
	}

	start := len(archives) - maxArchivesPerPlayer
	if start < 0 {
		start = 0
	}

	nextETag := player.ETag
	lastBucket := player.LastEloBucket

	// Inspect up to the latest 2 monthly archives, newest first. Only the latest
	// mutable archive uses and refreshes the player's stored ETag.
	for i := len(archives) - 1; i >= start; i-- {
		etag := ""
		isLatest := i == len(archives)-1
		if isLatest {
			etag = player.ETag
		}

		games, respETag, notModified, err := c.api.FetchArchiveGames(ctx, archives[i], etag)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			c.logger.Warn("fetch archive failed", "username", player.Username, "err", err)
			continue
		}

		stats.ArchivesFetched++
		if isLatest && respETag != "" {
			nextETag = respETag
		}
		if notModified {
			stats.NotModified++
			continue
		}

		opponents, bucket, err := c.processArchiveGames(ctx, games, targetPerBucket, bucketCounts, stats)
		if err != nil {
			return err
		}
		if bucket != "" {
			lastBucket = bucket
		}

		if len(opponents) > 0 {
			added, err := c.crawl.EnqueueBatch(ctx, opponents)
			if err != nil {
				return err
			}
			stats.OpponentsEnqueued += added
		}
	}

	return c.finishPlayer(ctx, player.Username, lastBucket, nextETag, stats)
}

func (c *Crawler) processArchiveGames(
	ctx context.Context,
	games []ArchiveGame,
	targetPerBucket int,
	bucketCounts map[string]int,
	stats *Stats,
) ([]store.CrawlPlayer, string, error) {
	opponents := make([]store.CrawlPlayer, 0, len(games)*2)
	lastBucket := ""

	for _, g := range games {
		sanitized, err := pgn.Sanitize(pgn.RawGame{
			URL:         g.URL,
			TimeClass:   g.TimeClass,
			Rules:       g.Rules,
			Rated:       g.Rated,
			TimeControl: g.TimeControl,
			WhiteRating: g.White.Rating,
			BlackRating: g.Black.Rating,
			PGN:         g.PGN,
		})
		if err != nil {
			stats.GamesSkipped++
			continue
		}

		lastBucket = sanitized.EloBucket

		// Snowball both sides even if the game's bucket is full so future pops
		// can expand into adjacent under-quota buckets.
		opponents = appendPlayerIfValid(opponents, g.White.Username, g.White.Rating, sanitized.EloBucket)
		opponents = appendPlayerIfValid(opponents, g.Black.Username, g.Black.Rating, sanitized.EloBucket)

		if bucketCounts[sanitized.EloBucket] >= targetPerBucket {
			stats.GamesQuotaFull++
			continue
		}

		inserted, err := c.games.InsertIfNew(ctx, sanitized)
		if err != nil {
			return nil, lastBucket, err
		}
		if inserted {
			bucketCounts[sanitized.EloBucket]++
			stats.GamesInserted++
		}
	}

	return opponents, lastBucket, nil
}

func (c *Crawler) finishPlayer(ctx context.Context, username, bucket, etag string, stats *Stats) error {
	stats.PlayersCrawled++
	return c.crawl.MarkCrawled(ctx, username, bucket, etag, c.nowFn())
}

func appendPlayerIfValid(dst []store.CrawlPlayer, username string, rating int, fallbackBucket string) []store.CrawlPlayer {
	if username == "" {
		return dst
	}
	bucket, err := pgn.BucketFor(rating, rating)
	if err != nil {
		bucket = fallbackBucket
	}
	return append(dst, store.CrawlPlayer{
		Username:      username,
		LastEloBucket: bucket,
	})
}

func capPlayers(usernames []string, maxCount int) []store.CrawlPlayer {
	limit := len(usernames)
	if limit > maxCount {
		limit = maxCount
	}
	out := make([]store.CrawlPlayer, 0, limit)
	for _, u := range usernames[:limit] {
		out = append(out, store.CrawlPlayer{Username: u})
	}
	return out
}

func underQuotaBuckets(counts map[string]int, target int) []string {
	under := make([]string, 0, len(store.AllBuckets))
	for _, bucket := range store.AllBuckets {
		if counts[bucket] < target {
			under = append(under, bucket)
		}
	}
	return under
}
