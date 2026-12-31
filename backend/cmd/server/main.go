// Command server runs the GuessTheElo HTTP API server with graceful shutdown
// and an optional periodic Chess.com PubAPI background ingestion ticker.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"sync"
	"syscall"
	"time"

	"github.com/0xeloanxiety/GTE-7/backend/internal/auth"
	"github.com/0xeloanxiety/GTE-7/backend/internal/config"
	"github.com/0xeloanxiety/GTE-7/backend/internal/db"
	"github.com/0xeloanxiety/GTE-7/backend/internal/httpapi"
	"github.com/0xeloanxiety/GTE-7/backend/internal/ingest"
	"github.com/0xeloanxiety/GTE-7/backend/internal/store"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		logger.Error("failed to load configuration", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("failed to open database", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool); err != nil {
		logger.Error("failed to run migrations", "err", err)
		os.Exit(1)
	}

	authSvc, err := auth.NewService(cfg.JWTSecret, cfg.GuestTokenSecret, cfg.JWTTTL())
	if err != nil {
		logger.Error("failed to initialize auth service", "err", err)
		os.Exit(1)
	}

	gameStore := store.NewGameStore(pool)
	crawlStore := store.NewCrawlStore(pool)
	apiServer := httpapi.NewServer(httpapi.Deps{
		PingDB:             pool.Ping,
		Accounts:           store.NewAccountStore(pool),
		Matches:            store.NewMatchStore(pool),
		Games:              gameStore,
		Auth:               authSvc,
		Rooms:              httpapi.NewMemoryRoomRegistry(),
		ProvisionalRD:      cfg.GlickoProvisionalRD,
		CORSAllowedOrigins: cfg.CORSAllowedOrigins,
		Logger:             logger,
	})

	httpServer := &http.Server{
		Addr:              cfg.Addr(),
		Handler:           apiServer.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	var bgWG sync.WaitGroup
	if cfg.IngestIntervalHours > 0 {
		startBackgroundIngest(ctx, &bgWG, cfg, gameStore, crawlStore, logger)
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("HTTP server listening", "addr", cfg.Addr())
		if serveErr := httpServer.ListenAndServe(); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
		close(errCh)
	}()

	select {
	case serveErr := <-errCh:
		if serveErr != nil {
			logger.Error("HTTP server error", "err", serveErr)
			stop()
			bgWG.Wait()
			os.Exit(1)
		}
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful HTTP shutdown failed", "err", err)
	}

	bgWG.Wait()
	logger.Info("server stopped cleanly")
}

func startBackgroundIngest(
	ctx context.Context,
	wg *sync.WaitGroup,
	cfg config.Config,
	games *store.GameStore,
	crawl *store.CrawlStore,
	logger *slog.Logger,
) {
	client, err := ingest.NewClient(ingest.ClientOptions{
		UserAgent: cfg.ChessComUserAgent,
	})
	if err != nil {
		logger.Error("failed to initialize background ingest client", "err", err)
		return
	}
	crawler := ingest.NewCrawler(client, games, crawl, ingest.CrawlerOptions{
		Logger: logger,
	})

	wg.Add(1)
	go func() {
		defer wg.Done()
		defer func() {
			if rec := recover(); rec != nil {
				logger.Error("background ingest panic", "panic", rec, "stack", string(debug.Stack()))
			}
		}()

		ticker := time.NewTicker(cfg.IngestInterval())
		defer ticker.Stop()

		logger.Info("background ingest ticker enabled", "interval", cfg.IngestInterval(), "targetPerBucket", cfg.IngestTargetPerBucket)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				stats, runErr := crawler.Run(ctx, cfg.IngestTargetPerBucket)
				if runErr != nil {
					if ctx.Err() != nil {
						return
					}
					logger.Warn("background ingest run failed", "err", runErr)
					continue
				}
				logger.Info("background ingest run finished",
					"gamesInserted", stats.GamesInserted,
					"playersCrawled", stats.PlayersCrawled,
					"buckets", stats.BucketCounts,
				)
			}
		}
	}()
}
