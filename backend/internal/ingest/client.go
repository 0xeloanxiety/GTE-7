// Package ingest implements a polite Chess.com PubAPI client and resumable
// seed-and-snowball crawler balancing all five Elo buckets per SPEC.md §5.
package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultBaseURL is the Chess.com Published-Data API root.
	DefaultBaseURL = "https://api.chess.com"
	// DefaultMinInterval enforces polite sequential spacing between HTTP calls.
	DefaultMinInterval = 300 * time.Millisecond
	// DefaultMaxRetries limits retries on HTTP 429 and 5xx responses.
	DefaultMaxRetries = 3
	// DefaultBaseBackoff sets the initial exponential backoff delay.
	DefaultBaseBackoff = 500 * time.Millisecond

	maxResponseBytes = 20 << 20 // 20 MiB cap per PubAPI response
	maxRetryAfter    = 30 * time.Second
)

// ErrNotFound indicates the Chess.com PubAPI returned 404 or 410 for a resource.
var ErrNotFound = errors.New("chess.com resource not found")

// ArchivePlayer holds the subset of player fields needed from a Chess.com archive game.
type ArchivePlayer struct {
	Rating   int    `json:"rating"`
	Username string `json:"username"`
}

// ArchiveGame mirrors the relevant fields of one game inside a monthly PubAPI archive.
type ArchiveGame struct {
	URL         string        `json:"url"`
	PGN         string        `json:"pgn"`
	TimeControl string        `json:"time_control"`
	TimeClass   string        `json:"time_class"`
	Rules       string        `json:"rules"`
	Rated       bool          `json:"rated"`
	White       ArchivePlayer `json:"white"`
	Black       ArchivePlayer `json:"black"`
}

// ClientOptions configures the Chess.com PubAPI HTTP client.
type ClientOptions struct {
	BaseURL     string
	UserAgent   string
	HTTPClient  *http.Client
	MinInterval time.Duration
	MaxRetries  int
	BaseBackoff time.Duration
	Sleep       func(ctx context.Context, d time.Duration) error
}

// Client performs sequential, rate-limited, ETag-aware HTTP requests against Chess.com PubAPI.
type Client struct {
	baseURL     string
	userAgent   string
	httpClient  *http.Client
	minInterval time.Duration
	maxRetries  int
	baseBackoff time.Duration
	sleepFn     func(ctx context.Context, d time.Duration) error

	mu            sync.Mutex
	lastRequestAt time.Time
}

// NewClient validates opts and returns a ready Chess.com PubAPI Client.
func NewClient(opts ClientOptions) (*Client, error) {
	userAgent := strings.TrimSpace(opts.UserAgent)
	if userAgent == "" {
		return nil, errors.New("CHESSCOM_USER_AGENT must not be empty")
	}

	baseURL := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	minInterval := opts.MinInterval
	if minInterval == 0 {
		minInterval = DefaultMinInterval
	}
	maxRetries := opts.MaxRetries
	if maxRetries <= 0 {
		maxRetries = DefaultMaxRetries
	}
	baseBackoff := opts.BaseBackoff
	if baseBackoff <= 0 {
		baseBackoff = DefaultBaseBackoff
	}
	sleepFn := opts.Sleep
	if sleepFn == nil {
		sleepFn = sleepWithContext
	}

	return &Client{
		baseURL:     baseURL,
		userAgent:   userAgent,
		httpClient:  httpClient,
		minInterval: minInterval,
		maxRetries:  maxRetries,
		baseBackoff: baseBackoff,
		sleepFn:     sleepFn,
	}, nil
}

// FetchCountryPlayers retrieves starter usernames from /pub/country/{iso}/players.
func (c *Client) FetchCountryPlayers(ctx context.Context, iso string) ([]string, error) {
	url := fmt.Sprintf("%s/pub/country/%s/players", c.baseURL, strings.ToUpper(strings.TrimSpace(iso)))
	body, _, _, err := c.get(ctx, url, "")
	if err != nil {
		return nil, fmt.Errorf("fetch country %s players: %w", iso, err)
	}

	var payload struct {
		Players []string `json:"players"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("decode country %s players: %w", iso, err)
	}
	return payload.Players, nil
}

// FetchClubMembers retrieves member usernames from /pub/club/{slug}/members.
func (c *Client) FetchClubMembers(ctx context.Context, slug string) ([]string, error) {
	url := fmt.Sprintf("%s/pub/club/%s/members", c.baseURL, strings.TrimSpace(slug))
	body, _, _, err := c.get(ctx, url, "")
	if err != nil {
		return nil, fmt.Errorf("fetch club %s members: %w", slug, err)
	}

	type member struct {
		Username string `json:"username"`
	}
	var payload struct {
		Weekly  []member `json:"weekly"`
		Monthly []member `json:"monthly"`
		AllTime []member `json:"all_time"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("decode club %s members: %w", slug, err)
	}

	out := make([]string, 0, len(payload.Weekly)+len(payload.Monthly)+len(payload.AllTime))
	for _, list := range [][]member{payload.Weekly, payload.Monthly, payload.AllTime} {
		for _, m := range list {
			if m.Username != "" {
				out = append(out, m.Username)
			}
		}
	}
	return out, nil
}

// FetchPlayerArchives retrieves the ordered list of monthly archive URLs for username.
func (c *Client) FetchPlayerArchives(ctx context.Context, username string) ([]string, error) {
	url := fmt.Sprintf("%s/pub/player/%s/games/archives", c.baseURL, strings.ToLower(strings.TrimSpace(username)))
	body, _, _, err := c.get(ctx, url, "")
	if err != nil {
		return nil, fmt.Errorf("fetch player archives: %w", err)
	}

	var payload struct {
		Archives []string `json:"archives"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("decode player archives: %w", err)
	}
	return payload.Archives, nil
}

// FetchArchiveGames retrieves one monthly archive using If-None-Match when etag
// is non-empty. A 304 Not Modified response returns notModified=true with nil games.
func (c *Client) FetchArchiveGames(ctx context.Context, archiveURL, etag string) ([]ArchiveGame, string, bool, error) {
	// Reject unexpected off-origin archive URLs before issuing any HTTP request.
	if !strings.HasPrefix(archiveURL, c.baseURL+"/") {
		return nil, "", false, fmt.Errorf("archive URL outside configured base URL")
	}

	body, nextETag, notModified, err := c.get(ctx, archiveURL, etag)
	if err != nil {
		return nil, "", false, fmt.Errorf("fetch archive: %w", err)
	}
	if notModified {
		return nil, nextETag, true, nil
	}

	var payload struct {
		Games []ArchiveGame `json:"games"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, "", false, fmt.Errorf("decode archive games: %w", err)
	}
	return payload.Games, nextETag, false, nil
}

func (c *Client) get(ctx context.Context, url, etag string) ([]byte, string, bool, error) {
	var lastErr error

	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		if err := c.waitRateLimit(ctx); err != nil {
			return nil, "", false, err
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, "", false, fmt.Errorf("build request: %w", err)
		}
		req.Header.Set("User-Agent", c.userAgent)
		req.Header.Set("Accept", "application/json")
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, "", false, ctx.Err()
			}
			lastErr = err
			if attempt == c.maxRetries {
				break
			}
			if sleepErr := c.sleepFn(ctx, c.backoffDelay(attempt, "")); sleepErr != nil {
				return nil, "", false, sleepErr
			}
			continue
		}

		body, readErr := readLimitedBody(resp.Body)
		_ = resp.Body.Close()

		switch {
		case resp.StatusCode == http.StatusNotModified:
			return nil, etag, true, nil
		case resp.StatusCode == http.StatusOK:
			if readErr != nil {
				return nil, "", false, fmt.Errorf("read response body: %w", readErr)
			}
			return body, resp.Header.Get("ETag"), false, nil
		case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
			return nil, "", false, ErrNotFound
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
			lastErr = fmt.Errorf("http %d", resp.StatusCode)
			if attempt == c.maxRetries {
				break
			}
			delay := c.backoffDelay(attempt, resp.Header.Get("Retry-After"))
			if sleepErr := c.sleepFn(ctx, delay); sleepErr != nil {
				return nil, "", false, sleepErr
			}
		default:
			return nil, "", false, fmt.Errorf("unexpected http status %d", resp.StatusCode)
		}
	}

	return nil, "", false, fmt.Errorf("request failed after retries: %w", lastErr)
}

func (c *Client) waitRateLimit(ctx context.Context) error {
	c.mu.Lock()
	var wait time.Duration
	if !c.lastRequestAt.IsZero() {
		elapsed := time.Since(c.lastRequestAt)
		if elapsed < c.minInterval {
			wait = c.minInterval - elapsed
		}
	}
	c.mu.Unlock()

	if wait > 0 {
		if err := c.sleepFn(ctx, wait); err != nil {
			return err
		}
	}

	c.mu.Lock()
	c.lastRequestAt = time.Now()
	c.mu.Unlock()
	return nil
}

func (c *Client) backoffDelay(attempt int, retryAfterHeader string) time.Duration {
	if seconds, err := strconv.Atoi(strings.TrimSpace(retryAfterHeader)); err == nil && seconds > 0 {
		delay := time.Duration(seconds) * time.Second
		if delay > maxRetryAfter {
			return maxRetryAfter
		}
		return delay
	}
	delay := c.baseBackoff << attempt
	if delay > maxRetryAfter {
		return maxRetryAfter
	}
	return delay
}

func readLimitedBody(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxResponseBytes {
		return nil, errors.New("response body exceeded maximum allowed size")
	}
	return data, nil
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
