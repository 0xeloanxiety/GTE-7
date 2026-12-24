// Command ingest runs the resumable Chess.com PubAPI seed-and-snowball crawler
// to populate sanitized Chess Games across all five Elo buckets.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/0xeloanxiety/GTE-7/backend/internal/db"
	"github.com/0xeloanxiety/GTE-7/backend/internal/ingest"
	"github.com/0xeloanxiety/GTE-7/backend/internal/store"
)

const (
	defaultDatabaseURL     = "postgres://postgres:postgres@localhost:5432/guesstheelo?sslmode=disable"
	defaultUserAgent       = "GuessTheElo/1.0 (contact@example.com)"
	defaultTargetPerBucket = 300
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	defaultTarget := envInt("INGEST_TARGET_PER_BUCKET", defaultTargetPerBucket)
	targetPerBucket := flag.Int("target-per-bucket", defaultTarget, "target sanitized Chess Games per Elo bucket")
	maxPlayers := flag.Int("max-players", 0, "optional limit on players crawled in this run (0 = unlimited)")
	flag.Parse()

	dsn := envString("DATABASE_URL", defaultDatabaseURL)
	userAgent := envString("CHESSCOM_USER_AGENT", defaultUserAgent)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, dsn)
	if err != nil {
		logger.Error("failed to open database", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool); err != nil {
		logger.Error("failed to run migrations", "err", err)
		os.Exit(1)
	}

	client, err := ingest.NewClient(ingest.ClientOptions{
		UserAgent: userAgent,
	})
	if err != nil {
		logger.Error("failed to create Chess.com client", "err", err)
		os.Exit(1)
	}

	crawler := ingest.NewCrawler(client, store.NewGameStore(pool), store.NewCrawlStore(pool), ingest.CrawlerOptions{
		MaxPlayersPerRun: *maxPlayers,
		Logger:           logger,
	})

	logger.Info("starting Chess.com ingestion", "targetPerBucket", *targetPerBucket, "maxPlayers", *maxPlayers)
	stats, err := crawler.Run(ctx, *targetPerBucket)
	logger.Info("ingestion finished",
		"playersCrawled", stats.PlayersCrawled,
		"archivesFetched", stats.ArchivesFetched,
		"notModified", stats.NotModified,
		"gamesInserted", stats.GamesInserted,
		"gamesSkipped", stats.GamesSkipped,
		"gamesQuotaFull", stats.GamesQuotaFull,
		"opponentsEnqueued", stats.OpponentsEnqueued,
		"buckets", stats.BucketCounts,
	)
	if err != nil {
		logger.Error("ingestion ended with error", "err", err)
		os.Exit(1)
	}
}

func envString(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}

func envInt(key string, fallback int) int {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}
