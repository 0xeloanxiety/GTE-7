package ingest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xeloanxiety/GTE-7/backend/internal/pgn"
	"github.com/0xeloanxiety/GTE-7/backend/internal/store"
)

const testRapidPGN = `[Event "Live Chess"]
[Site "Chess.com"]
[White "WhiteUser"]
[Black "BlackUser"]
[Result "1-0"]
[TimeControl "600"]
[Termination "WhiteUser won by resignation"]

1. e4 {[%clk 0:09:58.2]} 1... e5 {[%clk 0:09:57.1]}
2. Nf3 {[%clk 0:09:55.0]} 2... Nc6 {[%clk 0:09:54.5]}
3. Bb5 {[%clk 0:09:50.2]} 3... a6 {[%clk 0:09:51.0]}
4. Ba4 {[%clk 0:09:48.8]} 4... Nf6 {[%clk 0:09:46.2]}
5. O-O {[%clk 0:09:44.0]} 5... Be7 {[%clk 0:09:41.5]}
6. Re1 {[%clk 0:09:40.0]} 6... b5 {[%clk 0:09:37.0]}
7. Bb3 {[%clk 0:09:36.2]} 7... d6 {[%clk 0:09:32.4]}
8. c3 {[%clk 0:09:30.0]} 8... O-O {[%clk 0:09:28.1]}
9. h3 {[%clk 0:09:25.0]} 9... Nb8 {[%clk 0:09:20.0]}
10. d4 {[%clk 0:09:18.5]} 10... Nbd7 {[%clk 0:09:14.2]}
11. Nbd2 {[%clk 0:09:10.0]} 11... Bb7 {[%clk 0:09:05.0]}
12. Bc2 {[%clk 0:09:01.0]} 12... Re8 {[%clk 0:08:58.0]}
13. Nf1 {[%clk 0:08:54.3]} 13... Bf8 {[%clk 0:08:50.1]}
14. Ng3 {[%clk 0:08:48.0]} 14... g6 {[%clk 0:08:42.7]}
15. a4 {[%clk 0:08:40.0]} 15... c5 {[%clk 0:08:35.5]} 1-0
`

type memGameRepo struct {
	byURL  map[string]*pgn.SanitizedGame
	counts map[string]int
}

func newMemGameRepo() *memGameRepo {
	counts := make(map[string]int, len(store.AllBuckets))
	for _, b := range store.AllBuckets {
		counts[b] = 0
	}
	return &memGameRepo{
		byURL:  make(map[string]*pgn.SanitizedGame),
		counts: counts,
	}
}

func (m *memGameRepo) BucketCounts(context.Context) (map[string]int, error) {
	cp := make(map[string]int, len(m.counts))
	for k, v := range m.counts {
		cp[k] = v
	}
	return cp, nil
}

func (m *memGameRepo) InsertIfNew(_ context.Context, g *pgn.SanitizedGame) (bool, error) {
	if _, exists := m.byURL[g.ChessComURL]; exists {
		return false, nil
	}
	m.byURL[g.ChessComURL] = g
	m.counts[g.EloBucket]++
	return true, nil
}

type memCrawlRepo struct {
	players map[string]store.CrawlPlayer
	order   []string
}

func newMemCrawlRepo() *memCrawlRepo {
	return &memCrawlRepo{players: make(map[string]store.CrawlPlayer)}
}

func (m *memCrawlRepo) Count(context.Context) (int, error) {
	return len(m.players), nil
}

func (m *memCrawlRepo) EnqueueBatch(_ context.Context, players []store.CrawlPlayer) (int, error) {
	added := 0
	for _, p := range players {
		u := strings.ToLower(strings.TrimSpace(p.Username))
		if u == "" {
			continue
		}
		if _, exists := m.players[u]; exists {
			continue
		}
		p.Username = u
		m.players[u] = p
		m.order = append(m.order, u)
		added++
	}
	return added, nil
}

func (m *memCrawlRepo) NextPending(_ context.Context, preferred []string) (store.CrawlPlayer, error) {
	prefSet := make(map[string]bool, len(preferred))
	for _, b := range preferred {
		prefSet[b] = true
	}
	for _, u := range m.order {
		p := m.players[u]
		if p.LastCrawledAt == nil && prefSet[p.LastEloBucket] {
			return p, nil
		}
	}
	for _, u := range m.order {
		p := m.players[u]
		if p.LastCrawledAt == nil {
			return p, nil
		}
	}
	return store.CrawlPlayer{}, store.ErrNotFound
}

func (m *memCrawlRepo) MarkCrawled(_ context.Context, username, eloBucket, etag string, crawledAt time.Time) error {
	u := strings.ToLower(username)
	p, ok := m.players[u]
	if !ok {
		return store.ErrNotFound
	}
	t := crawledAt
	p.LastCrawledAt = &t
	if eloBucket != "" {
		p.LastEloBucket = eloBucket
	}
	if etag != "" {
		p.ETag = etag
	}
	m.players[u] = p
	return nil
}

func TestClientUserAgentETagAnd429Backoff(t *testing.T) {
	var seenUA string
	var seenIfNoneMatch string
	var attempts atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenUA = r.Header.Get("User-Agent")
		switch r.URL.Path {
		case "/pub/player/alice/games/2026/12":
			seenIfNoneMatch = r.Header.Get("If-None-Match")
			if seenIfNoneMatch == `"v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			if attempts.Add(1) == 1 {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.Header().Set("ETag", `"v1"`)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"games": []ArchiveGame{
					{
						URL:         "https://www.chess.com/game/live/1",
						PGN:         testRapidPGN,
						TimeControl: "600",
						TimeClass:   "rapid",
						Rules:       "chess",
						Rated:       true,
						White:       ArchivePlayer{Username: "alice", Rating: 1400},
						Black:       ArchivePlayer{Username: "bob", Rating: 1410},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var sleeps []time.Duration
	client, err := NewClient(ClientOptions{
		BaseURL:     srv.URL,
		UserAgent:   "GuessTheEloTest/1.0 (test@example.com)",
		MinInterval: time.Millisecond,
		MaxRetries:  2,
		BaseBackoff: 10 * time.Millisecond,
		Sleep: func(_ context.Context, d time.Duration) error {
			sleeps = append(sleeps, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	// First request hits 429, backs off 1s via Retry-After, then succeeds with ETag "v1".
	archiveURL := srv.URL + "/pub/player/alice/games/2026/12"
	games, etag, notMod, err := client.FetchArchiveGames(context.Background(), archiveURL, "")
	if err != nil {
		t.Fatalf("first FetchArchiveGames failed: %v", err)
	}
	if notMod || etag != `"v1"` || len(games) != 1 {
		t.Fatalf("unexpected first response: notMod=%v etag=%q len=%d", notMod, etag, len(games))
	}
	if seenUA != "GuessTheEloTest/1.0 (test@example.com)" {
		t.Fatalf("expected mandatory User-Agent header, got %q", seenUA)
	}
	if len(sleeps) == 0 || sleeps[0] != time.Second {
		t.Fatalf("expected Retry-After backoff of 1s, got sleeps=%v", sleeps)
	}

	// Second request sends If-None-Match: "v1" and receives 304 Not Modified.
	games, etag, notMod, err = client.FetchArchiveGames(context.Background(), archiveURL, `"v1"`)
	if err != nil {
		t.Fatalf("second FetchArchiveGames failed: %v", err)
	}
	if !notMod || len(games) != 0 || etag != `"v1"` || seenIfNoneMatch != `"v1"` {
		t.Fatalf("unexpected 304 handling: notMod=%v etag=%q sentHeader=%q", notMod, etag, seenIfNoneMatch)
	}
}

func TestCrawlerSnowballAndQuotaBalancing(t *testing.T) {
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/pub/country/US/players":
			_ = json.NewEncoder(w).Encode(map[string]any{"players": []string{"seed_one"}})
		case "/pub/player/seed_one/games/archives":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"archives": []string{
					srvURL + "/pub/player/seed_one/games/2026/10", // older than latest 2 -> ignored
					srvURL + "/pub/player/seed_one/games/2026/11",
					srvURL + "/pub/player/seed_one/games/2026/12",
				},
			})
		case "/pub/player/seed_one/games/2026/12":
			w.Header().Set("ETag", `"seed-etag"`)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"games": []ArchiveGame{
					{
						URL:         "https://www.chess.com/game/live/101",
						PGN:         testRapidPGN,
						TimeControl: "600",
						TimeClass:   "rapid",
						Rules:       "chess",
						Rated:       true,
						White:       ArchivePlayer{Username: "seed_one", Rating: 1400},
						Black:       ArchivePlayer{Username: "opp_mid", Rating: 1420},
					},
					{
						// Quota already reached for 1200_1600 (target=1) after game 101;
						// opp_mid2 must still be snowballed even though game 102 is skipped for quota.
						URL:         "https://www.chess.com/game/live/102",
						PGN:         testRapidPGN,
						TimeControl: "600",
						TimeClass:   "rapid",
						Rules:       "chess",
						Rated:       true,
						White:       ArchivePlayer{Username: "seed_one", Rating: 1410},
						Black:       ArchivePlayer{Username: "opp_mid2", Rating: 1430},
					},
				},
			})
		case "/pub/player/seed_one/games/2026/11":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"games": []ArchiveGame{
					{
						URL:         "https://www.chess.com/game/live/103",
						PGN:         testRapidPGN,
						TimeControl: "600",
						TimeClass:   "rapid",
						Rules:       "chess",
						Rated:       true,
						White:       ArchivePlayer{Username: "seed_one", Rating: 650},
						Black:       ArchivePlayer{Username: "opp_low", Rating: 680},
					},
				},
			})
		case "/pub/player/seed_one/games/2026/10":
			t.Errorf("crawler fetched archive older than the latest 2 monthly archives")
			w.WriteHeader(http.StatusInternalServerError)
		case "/pub/player/opp_low/games/archives":
			_ = json.NewEncoder(w).Encode(map[string]any{"archives": []string{}})
		case "/pub/player/opp_mid/games/archives", "/pub/player/opp_mid2/games/archives":
			_ = json.NewEncoder(w).Encode(map[string]any{"archives": []string{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	client, err := NewClient(ClientOptions{
		BaseURL:     srv.URL,
		UserAgent:   "GuessTheEloTest/1.0",
		MinInterval: time.Millisecond,
		Sleep:       func(context.Context, time.Duration) error { return nil },
	})
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	games := newMemGameRepo()
	crawl := newMemCrawlRepo()
	crawler := NewCrawler(client, games, crawl, CrawlerOptions{
		SeedCountries: []string{"US"},
		SeedClubs:     []string{},
	})

	stats, err := crawler.Run(context.Background(), 1)
	if err != nil {
		t.Fatalf("Crawler.Run failed: %v", err)
	}

	if stats.GamesInserted != 2 {
		t.Fatalf("expected 2 inserted games (one per bucket), got %d (%+v)", stats.GamesInserted, stats)
	}
	if stats.GamesQuotaFull != 1 {
		t.Fatalf("expected 1 game skipped due to quota full, got %d", stats.GamesQuotaFull)
	}
	if stats.BucketCounts["1200_1600"] != 1 || stats.BucketCounts["400_800"] != 1 {
		t.Fatalf("unexpected bucket counts: %+v", stats.BucketCounts)
	}
	for _, wantUser := range []string{"opp_mid", "opp_mid2", "opp_low"} {
		if _, ok := crawl.players[wantUser]; !ok {
			t.Fatalf("expected snowballed opponent %q in queue, got %v", wantUser, fmt.Sprint(crawl.order))
		}
	}
	if crawl.players["seed_one"].ETag != `"seed-etag"` {
		t.Fatalf("expected seed_one ETag persisted, got %q", crawl.players["seed_one"].ETag)
	}
}
