// Package config loads and validates GuessTheElo backend configuration from
// environment variables matching SPEC.md section 3 and the root .env.example.
package config

import (
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	defaultPort                  = 8080
	defaultDatabaseURL           = "postgres://postgres:postgres@localhost:5432/guesstheelo?sslmode=disable"
	defaultJWTTTLHours           = 168
	defaultCORSAllowedOrigins    = "http://localhost:5173"
	defaultChessComUserAgent     = "GuessTheElo/1.0 (contact@example.com)"
	defaultIngestTargetPerBucket = 300
	defaultIngestIntervalHours   = 6
	defaultScoringK              = 400.0
	defaultScoringP              = 2.0
	defaultDrawDelta             = 75
	defaultRoundDurationSec      = 100
	defaultRevealDurationSec     = 8
	defaultReconnectGraceSec     = 12
	defaultLobbyEmptyCleanupSec  = 60
	defaultGlickoMinRating       = 400.0
	defaultGlickoMaxRating       = 4000.0
	defaultGlickoRDMin           = 65.0
	defaultGlickoProvisionalRD   = 110.0
	defaultGlickoTau             = 0.5
)

// Config holds all validated runtime settings for the backend server and CLI tools.
type Config struct {
	Port                  int
	DatabaseURL           string
	JWTSecret             string
	GuestTokenSecret      string
	JWTTTLHours           int
	CORSAllowedOrigins    []string
	ChessComUserAgent     string
	IngestTargetPerBucket int
	IngestIntervalHours   int
	ScoringK              float64
	ScoringP              float64
	DrawDelta             int
	RoundDurationSec      int
	RevealDurationSec     int
	ReconnectGraceSec     int
	LobbyEmptyCleanupSec  int
	GlickoMinRating       float64
	GlickoMaxRating       float64
	GlickoRDMin           float64
	GlickoProvisionalRD   float64
	GlickoTau             float64
}

// Addr returns the HTTP listen address derived from Port.
func (c Config) Addr() string {
	return fmt.Sprintf(":%d", c.Port)
}

// JWTTTL returns the Account JWT lifetime as a time.Duration.
func (c Config) JWTTTL() time.Duration {
	return time.Duration(c.JWTTTLHours) * time.Hour
}

// IngestInterval returns the background ingestion refresh period (0 disables it).
func (c Config) IngestInterval() time.Duration {
	return time.Duration(c.IngestIntervalHours) * time.Hour
}

// RoundDuration returns the duration of each gameplay round.
func (c Config) RoundDuration() time.Duration {
	return time.Duration(c.RoundDurationSec) * time.Second
}

// RevealDuration returns how long ROUND_REVEAL remains visible before advancing.
func (c Config) RevealDuration() time.Duration {
	return time.Duration(c.RevealDurationSec) * time.Second
}

// ReconnectGrace returns the disconnect grace window running alongside a round.
func (c Config) ReconnectGrace() time.Duration {
	return time.Duration(c.ReconnectGraceSec) * time.Second
}

// LobbyEmptyCleanup returns the delay before closing an empty Party Room.
func (c Config) LobbyEmptyCleanup() time.Duration {
	return time.Duration(c.LobbyEmptyCleanupSec) * time.Second
}

// Load reads configuration from the process environment using os.LookupEnv.
func Load() (Config, error) {
	return LoadFrom(os.LookupEnv)
}

// LoadFrom reads and validates configuration using the supplied lookup function,
// allowing isolated tests without mutating global process environment state.
func LoadFrom(lookup func(string) (string, bool)) (Config, error) {
	var errs []error
	cfg := Config{}

	cfg.Port = readInt(lookup, "PORT", defaultPort, &errs)
	cfg.DatabaseURL = readString(lookup, "DATABASE_URL", defaultDatabaseURL)
	cfg.JWTSecret = readRequired(lookup, "JWT_SECRET", &errs)
	cfg.GuestTokenSecret = readRequired(lookup, "GUEST_TOKEN_SECRET", &errs)
	cfg.JWTTTLHours = readInt(lookup, "JWT_TTL_HOURS", defaultJWTTTLHours, &errs)
	cfg.CORSAllowedOrigins = readCSV(lookup, "CORS_ALLOWED_ORIGINS", defaultCORSAllowedOrigins)
	cfg.ChessComUserAgent = readString(lookup, "CHESSCOM_USER_AGENT", defaultChessComUserAgent)
	cfg.IngestTargetPerBucket = readInt(lookup, "INGEST_TARGET_PER_BUCKET", defaultIngestTargetPerBucket, &errs)
	cfg.IngestIntervalHours = readInt(lookup, "INGEST_INTERVAL_HOURS", defaultIngestIntervalHours, &errs)
	cfg.ScoringK = readFloat(lookup, "SCORING_K", defaultScoringK, &errs)
	cfg.ScoringP = readFloat(lookup, "SCORING_P", defaultScoringP, &errs)
	cfg.DrawDelta = readInt(lookup, "DRAW_DELTA", defaultDrawDelta, &errs)
	cfg.RoundDurationSec = readInt(lookup, "ROUND_DURATION_SEC", defaultRoundDurationSec, &errs)
	cfg.RevealDurationSec = readInt(lookup, "REVEAL_DURATION_SEC", defaultRevealDurationSec, &errs)
	cfg.ReconnectGraceSec = readInt(lookup, "RECONNECT_GRACE_SEC", defaultReconnectGraceSec, &errs)
	cfg.LobbyEmptyCleanupSec = readInt(lookup, "LOBBY_EMPTY_CLEANUP_SEC", defaultLobbyEmptyCleanupSec, &errs)
	cfg.GlickoMinRating = readFloat(lookup, "GLICKO_MIN_RATING", defaultGlickoMinRating, &errs)
	cfg.GlickoMaxRating = readFloat(lookup, "GLICKO_MAX_RATING", defaultGlickoMaxRating, &errs)
	cfg.GlickoRDMin = readFloat(lookup, "GLICKO_RD_MIN", defaultGlickoRDMin, &errs)
	cfg.GlickoProvisionalRD = readFloat(lookup, "GLICKO_PROVISIONAL_RD", defaultGlickoProvisionalRD, &errs)
	cfg.GlickoTau = readFloat(lookup, "GLICKO_TAU", defaultGlickoTau, &errs)

	errs = append(errs, validate(cfg)...)
	if len(errs) > 0 {
		return Config{}, fmt.Errorf("invalid configuration: %w", errors.Join(errs...))
	}
	return cfg, nil
}

func validate(cfg Config) []error {
	var errs []error
	check := func(ok bool, msg string) {
		if !ok {
			errs = append(errs, errors.New(msg))
		}
	}

	check(cfg.Port >= 1 && cfg.Port <= 65535, "PORT must be between 1 and 65535")
	check(cfg.DatabaseURL != "", "DATABASE_URL must not be empty")
	check(cfg.JWTTTLHours > 0, "JWT_TTL_HOURS must be > 0")
	check(len(cfg.CORSAllowedOrigins) > 0, "CORS_ALLOWED_ORIGINS must contain at least one origin")
	check(cfg.ChessComUserAgent != "", "CHESSCOM_USER_AGENT must not be empty")
	check(cfg.IngestTargetPerBucket > 0, "INGEST_TARGET_PER_BUCKET must be > 0")
	check(cfg.IngestIntervalHours >= 0, "INGEST_INTERVAL_HOURS must be >= 0")
	check(cfg.ScoringK > 0, "SCORING_K must be > 0")
	check(cfg.ScoringP > 0, "SCORING_P must be > 0")
	check(cfg.DrawDelta >= 0, "DRAW_DELTA must be >= 0")
	check(cfg.RoundDurationSec > 0, "ROUND_DURATION_SEC must be > 0")
	check(cfg.RevealDurationSec > 0, "REVEAL_DURATION_SEC must be > 0")
	check(cfg.ReconnectGraceSec > 0, "RECONNECT_GRACE_SEC must be > 0")
	check(cfg.LobbyEmptyCleanupSec > 0, "LOBBY_EMPTY_CLEANUP_SEC must be > 0")
	check(cfg.GlickoMinRating > 0, "GLICKO_MIN_RATING must be > 0")
	check(cfg.GlickoMaxRating > cfg.GlickoMinRating, "GLICKO_MAX_RATING must be > GLICKO_MIN_RATING")
	check(cfg.GlickoRDMin > 0, "GLICKO_RD_MIN must be > 0")
	check(cfg.GlickoProvisionalRD >= cfg.GlickoRDMin, "GLICKO_PROVISIONAL_RD must be >= GLICKO_RD_MIN")
	check(cfg.GlickoTau > 0, "GLICKO_TAU must be > 0")

	return errs
}

func readString(lookup func(string) (string, bool), key, fallback string) string {
	val, ok := lookup(key)
	if !ok {
		return fallback
	}
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return fallback
	}
	return trimmed
}

func readRequired(lookup func(string) (string, bool), key string, errs *[]error) string {
	val, ok := lookup(key)
	trimmed := strings.TrimSpace(val)
	if !ok || trimmed == "" {
		*errs = append(*errs, fmt.Errorf("%s is required", key))
		return ""
	}
	return trimmed
}

func readInt(lookup func(string) (string, bool), key string, fallback int, errs *[]error) int {
	val, ok := lookup(key)
	if !ok || strings.TrimSpace(val) == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(val))
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s must be an integer: %w", key, err))
		return 0
	}
	return parsed
}

func readFloat(lookup func(string) (string, bool), key string, fallback float64, errs *[]error) float64 {
	val, ok := lookup(key)
	if !ok || strings.TrimSpace(val) == "" {
		return fallback
	}
	parsed, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
		*errs = append(*errs, fmt.Errorf("%s must be a finite number", key))
		return 0
	}
	return parsed
}

func readCSV(lookup func(string) (string, bool), key, fallback string) []string {
	raw := readString(lookup, key, fallback)
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
