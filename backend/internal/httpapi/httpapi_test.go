package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/0xeloanxiety/GTE-7/backend/internal/auth"
	"github.com/0xeloanxiety/GTE-7/backend/internal/db"
	"github.com/0xeloanxiety/GTE-7/backend/internal/glicko2"
	"github.com/0xeloanxiety/GTE-7/backend/internal/httpapi"
	"github.com/0xeloanxiety/GTE-7/backend/internal/pgn"
	"github.com/0xeloanxiety/GTE-7/backend/internal/scoring"
	"github.com/0xeloanxiety/GTE-7/backend/internal/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

const defaultTestDatabaseURL = "postgres://postgres:postgres@localhost:5432/guesstheelo?sslmode=disable"

type testEnv struct {
	server   *httptest.Server
	pool     *pgxpool.Pool
	accounts *store.AccountStore
	matches  *store.MatchStore
	games    *store.GameStore
	authSvc  *auth.Service
}

func setupTestEnv(t *testing.T) *testEnv {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = defaultTestDatabaseURL
	}

	adminPool, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open test postgres: %v", err)
	}

	// Isolate each test run in its own schema so existing ingested data in public
	// (e.g., from manual cmd/ingest smoke tests) is never modified or truncated.
	schema := fmt.Sprintf("test_httpapi_%d", time.Now().UnixNano())
	if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		adminPool.Close()
		t.Fatalf("create isolated schema %s: %v", schema, err)
	}

	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		adminPool.Close()
		t.Fatalf("parse dsn: %v", err)
	}
	poolCfg.ConnConfig.RuntimeParams["search_path"] = schema + ",public"

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		adminPool.Close()
		t.Fatalf("open isolated pool: %v", err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		pool.Close()
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		adminPool.Close()
		t.Fatalf("migrate isolated schema: %v", err)
	}

	authSvc, err := auth.NewService("test-jwt-secret", "test-guest-secret", time.Hour)
	if err != nil {
		t.Fatalf("init auth service: %v", err)
	}

	accounts := store.NewAccountStore(pool)
	matches := store.NewMatchStore(pool)
	games := store.NewGameStore(pool)

	apiSrv := httpapi.NewServer(httpapi.Deps{
		PingDB:             pool.Ping,
		Accounts:           accounts,
		Matches:            matches,
		Games:              games,
		Auth:               authSvc,
		Rooms:              httpapi.NewMemoryRoomRegistry(),
		ProvisionalRD:      glicko2.DefaultProvisionalRD,
		CORSAllowedOrigins: []string{"http://localhost:5173"},
		Logger:             slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	ts := httptest.NewServer(apiSrv.Handler())

	t.Cleanup(func() {
		ts.Close()
		pool.Close()
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		adminPool.Close()
	})

	return &testEnv{
		server:   ts,
		pool:     pool,
		accounts: accounts,
		matches:  matches,
		games:    games,
		authSvc:  authSvc,
	}
}

func doJSON(t *testing.T, method, url, bearer string, body any) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request: %v", err)
		}
		reader = bytes.NewReader(raw)
	}

	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, url, err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return resp, respBytes
}

func TestAuthRegisterLoginMeAndCORS(t *testing.T) {
	env := setupTestEnv(t)

	// Invalid username rejected with uniform error JSON.
	resp, raw := doJSON(t, http.MethodPost, env.server.URL+"/api/auth/register", "", map[string]string{
		"username": "x!",
		"email":    "bad@example.com",
		"password": "password123",
	})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(raw), `"VALIDATION_ERROR"`) {
		t.Fatalf("expected 400 VALIDATION_ERROR, got %d: %s", resp.StatusCode, raw)
	}

	// Short password rejected.
	resp, _ = doJSON(t, http.MethodPost, env.server.URL+"/api/auth/register", "", map[string]string{
		"username": "ValidUser",
		"email":    "valid@example.com",
		"password": "short",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for short password, got %d", resp.StatusCode)
	}

	// Successful registration.
	resp, raw = doJSON(t, http.MethodPost, env.server.URL+"/api/auth/register", "", map[string]string{
		"username": "Alice_One",
		"email":    "alice@example.com",
		"password": "strongpassword",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 on register, got %d: %s", resp.StatusCode, raw)
	}
	var regResp struct {
		Token   string `json:"token"`
		Account struct {
			Username    string  `json:"username"`
			Email       string  `json:"email"`
			Rating      float64 `json:"rating"`
			Provisional bool    `json:"provisional"`
			Title       *string `json:"title"`
			TitleShort  *string `json:"titleShort"`
		} `json:"account"`
	}
	if err := json.Unmarshal(raw, &regResp); err != nil {
		t.Fatalf("decode register response: %v", err)
	}
	if regResp.Token == "" || regResp.Account.Username != "Alice_One" || !regResp.Account.Provisional || regResp.Account.Title != nil {
		t.Fatalf("unexpected register response: %+v", regResp)
	}

	// Case-insensitive duplicate username returns 409 CONFLICT.
	resp, raw = doJSON(t, http.MethodPost, env.server.URL+"/api/auth/register", "", map[string]string{
		"username": "alice_one",
		"email":    "other@example.com",
		"password": "strongpassword",
	})
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(raw), `"CONFLICT"`) {
		t.Fatalf("expected 409 CONFLICT on duplicate username, got %d: %s", resp.StatusCode, raw)
	}

	// Login by email (case-insensitive) succeeds.
	resp, raw = doJSON(t, http.MethodPost, env.server.URL+"/api/auth/login", "", map[string]string{
		"login":    "ALICE@EXAMPLE.COM",
		"password": "strongpassword",
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"token"`) {
		t.Fatalf("expected 200 login by email, got %d: %s", resp.StatusCode, raw)
	}

	// Wrong password returns 401.
	resp, raw = doJSON(t, http.MethodPost, env.server.URL+"/api/auth/login", "", map[string]string{
		"login":    "Alice_One",
		"password": "wrongpassword",
	})
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(string(raw), `"INVALID_CREDENTIALS"`) {
		t.Fatalf("expected 401 INVALID_CREDENTIALS, got %d: %s", resp.StatusCode, raw)
	}

	// /api/auth/me requires valid Account JWT (rejects missing and guest tokens).
	resp, _ = doJSON(t, http.MethodGet, env.server.URL+"/api/auth/me", "", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}
	guestTok, err := env.authSvc.SignGuestToken("g-1", "ABCDEF", "Guesty")
	if err != nil {
		t.Fatalf("SignGuestToken: %v", err)
	}
	resp, _ = doJSON(t, http.MethodGet, env.server.URL+"/api/auth/me", guestTok, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 with guest token, got %d", resp.StatusCode)
	}
	resp, raw = doJSON(t, http.MethodGet, env.server.URL+"/api/auth/me", regResp.Token, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"Alice_One"`) {
		t.Fatalf("expected 200 /api/auth/me, got %d: %s", resp.StatusCode, raw)
	}

	// CORS preflight allows configured origin and omits header for unknown origins.
	preflight, err := http.NewRequest(http.MethodOptions, env.server.URL+"/api/health", nil)
	if err != nil {
		t.Fatalf("build preflight: %v", err)
	}
	preflight.Header.Set("Origin", "http://localhost:5173")
	resp, err = http.DefaultClient.Do(preflight)
	if err != nil {
		t.Fatalf("preflight failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || resp.Header.Get("Access-Control-Allow-Origin") != "http://localhost:5173" {
		t.Fatalf("unexpected CORS allowed preflight: status=%d header=%q", resp.StatusCode, resp.Header.Get("Access-Control-Allow-Origin"))
	}

	disallowed, _ := http.NewRequest(http.MethodOptions, env.server.URL+"/api/health", nil)
	disallowed.Header.Set("Origin", "https://evil.example")
	resp, err = http.DefaultClient.Do(disallowed)
	if err != nil {
		t.Fatalf("disallowed preflight failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("expected no CORS header for disallowed origin, got %q", resp.Header.Get("Access-Control-Allow-Origin"))
	}
}

func TestHealthLeaderboardProfileMatchAndRooms(t *testing.T) {
	env := setupTestEnv(t)
	ctx := context.Background()

	// Insert 3 sanitized games across two buckets.
	seedGames := []*pgn.SanitizedGame{
		{ChessComURL: "https://www.chess.com/game/live/1", EloBucket: "1200_1600", WhiteElo: 1420, BlackElo: 1395, TimeControl: "600", InitialClockSec: 600, Result: "WHITE_WIN", TerminationReason: "resignation", MoveCount: 15, Moves: []pgn.Ply{{SAN: "e4", WhiteClockSec: 599, BlackClockSec: 600}}},
		{ChessComURL: "https://www.chess.com/game/live/2", EloBucket: "1200_1600", WhiteElo: 1400, BlackElo: 1400, TimeControl: "600", InitialClockSec: 600, Result: "BLACK_WIN", TerminationReason: "timeout", MoveCount: 16, Moves: []pgn.Ply{{SAN: "d4", WhiteClockSec: 598, BlackClockSec: 600}}},
		{ChessComURL: "https://www.chess.com/game/live/3", EloBucket: "1600_2000", WhiteElo: 1850, BlackElo: 1810, TimeControl: "600", InitialClockSec: 600, Result: "DRAW", TerminationReason: "agreement", MoveCount: 20, Moves: []pgn.Ply{{SAN: "c4", WhiteClockSec: 597, BlackClockSec: 600}}},
	}
	for _, g := range seedGames {
		if _, err := env.games.InsertIfNew(ctx, g); err != nil {
			t.Fatalf("insert game: %v", err)
		}
	}

	// /api/health returns poolCounts matching inserted games.
	resp, raw := doJSON(t, http.MethodGet, env.server.URL+"/api/health", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 /api/health, got %d: %s", resp.StatusCode, raw)
	}
	var healthResp struct {
		Status     string         `json:"status"`
		DB         string         `json:"db"`
		PoolCounts map[string]int `json:"poolCounts"`
	}
	if err := json.Unmarshal(raw, &healthResp); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if healthResp.Status != "ok" || healthResp.DB != "ok" || healthResp.PoolCounts["1200_1600"] != 2 || healthResp.PoolCounts["1600_2000"] != 1 || healthResp.PoolCounts["400_800"] != 0 {
		t.Fatalf("unexpected health response: %+v", healthResp)
	}

	// Create 3 Accounts (one unplayed, two played with a completed Match).
	p1, err := env.accounts.Create(ctx, "GrandPlayer", "gp@example.com", "hash1")
	if err != nil {
		t.Fatalf("create p1: %v", err)
	}
	p2, err := env.accounts.Create(ctx, "Contender", "c@example.com", "hash2")
	if err != nil {
		t.Fatalf("create p2: %v", err)
	}
	if _, err := env.accounts.Create(ctx, "Unplayed", "u@example.com", "hash3"); err != nil {
		t.Fatalf("create unplayed: %v", err)
	}

	// Boost p1's pre-match rating to 2600/80 so leaderboard verifies GM Title and non-provisional flag.
	if _, err := env.pool.Exec(ctx, `UPDATE accounts SET rating = 2600, peak_rating = 2600, rd = 80 WHERE id = $1`, p1.ID); err != nil {
		t.Fatalf("boost p1: %v", err)
	}

	selected, err := env.games.SelectRandomGames(ctx, 3, nil)
	if err != nil {
		t.Fatalf("select games: %v", err)
	}
	g1, g2 := 1400, 1600
	recorded, err := env.matches.RecordRatedMatch(ctx, store.RecordMatchInput{
		P1ID:    p1.ID,
		P2ID:    p2.ID,
		P1Total: 2900,
		P2Total: 2000,
		Outcome: scoring.OutcomeP1Win,
		P1Score: 1.0,
		P2Score: 0.0,
		Rounds: []store.RoundSummary{
			{Round: 1, ChessGameID: selected[0].ID, TargetSide: "WHITE", TargetElo: selected[0].WhiteElo, WhiteElo: selected[0].WhiteElo, BlackElo: selected[0].BlackElo, P1Guess: &g1, P2Guess: &g2, P1Score: 980, P2Score: 700},
			{Round: 2, ChessGameID: selected[1].ID, TargetSide: "BLACK", TargetElo: selected[1].BlackElo, WhiteElo: selected[1].WhiteElo, BlackElo: selected[1].BlackElo, P1Guess: &g1, P2Guess: &g2, P1Score: 960, P2Score: 650},
			{Round: 3, ChessGameID: selected[2].ID, TargetSide: "WHITE", TargetElo: selected[2].WhiteElo, WhiteElo: selected[2].WhiteElo, BlackElo: selected[2].BlackElo, P1Guess: &g1, P2Guess: nil, P1Score: 960, P2Score: 650},
		},
	}, glicko2.DefaultParams())
	if err != nil {
		t.Fatalf("RecordRatedMatch: %v", err)
	}

	// Leaderboard excludes Unplayed, ranks GrandPlayer #1 with GM title and provisional=false.
	resp, raw = doJSON(t, http.MethodGet, env.server.URL+"/api/leaderboard?page=1&limit=50", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 leaderboard, got %d: %s", resp.StatusCode, raw)
	}
	var lb struct {
		Total   int `json:"total"`
		Entries []struct {
			Rank        int     `json:"rank"`
			Username    string  `json:"username"`
			Provisional bool    `json:"provisional"`
			Title       *string `json:"title"`
			TitleShort  *string `json:"titleShort"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(raw, &lb); err != nil {
		t.Fatalf("decode leaderboard: %v", err)
	}
	if lb.Total != 2 || len(lb.Entries) != 2 {
		t.Fatalf("expected 2 ranked accounts, got %+v", lb)
	}
	if lb.Entries[0].Username != "GrandPlayer" || lb.Entries[0].TitleShort == nil || *lb.Entries[0].TitleShort != "GM" || lb.Entries[0].Provisional {
		t.Fatalf("unexpected rank 1 entry: %+v", lb.Entries[0])
	}
	if lb.Entries[1].Username != "Contender" || lb.Entries[1].Title != nil || !lb.Entries[1].Provisional {
		t.Fatalf("unexpected rank 2 entry: %+v", lb.Entries[1])
	}

	// Public profile omits private email and omits chessComUrl from recentMatches.
	resp, raw = doJSON(t, http.MethodGet, env.server.URL+"/api/accounts/grandplayer", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 profile, got %d: %s", resp.StatusCode, raw)
	}
	if strings.Contains(string(raw), "gp@example.com") || strings.Contains(string(raw), "chessComUrl") {
		t.Fatalf("public profile leaked private email or chessComUrl: %s", raw)
	}

	// Completed match detail returns chessComUrl and revealed Elos.
	resp, raw = doJSON(t, http.MethodGet, env.server.URL+"/api/matches/"+recorded.Match.ID, "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 match detail, got %d: %s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), `"chessComUrl":"https://www.chess.com/game/live/`) {
		t.Fatalf("expected chessComUrl in completed match detail: %s", raw)
	}

	// Unknown / uncompleted match returns 404 without revealing anything.
	resp, _ = doJSON(t, http.MethodGet, env.server.URL+"/api/matches/00000000-0000-0000-0000-000000000001", "", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown/incomplete match, got %d", resp.StatusCode)
	}

	// Room creation: unauthenticated Guest receives roomCode + verifiable guestToken.
	resp, raw = doJSON(t, http.MethodPost, env.server.URL+"/api/rooms", "", map[string]string{"nickname": "A"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for short nickname, got %d", resp.StatusCode)
	}

	resp, raw = doJSON(t, http.MethodPost, env.server.URL+"/api/rooms", "", map[string]string{"nickname": "PartyHost"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 guest room create, got %d: %s", resp.StatusCode, raw)
	}
	var guestRoom struct {
		RoomCode   string `json:"roomCode"`
		GuestToken string `json:"guestToken"`
	}
	if err := json.Unmarshal(raw, &guestRoom); err != nil {
		t.Fatalf("decode guest room: %v", err)
	}
	claims, err := env.authSvc.VerifyGuestToken(guestRoom.GuestToken)
	if err != nil || claims.RoomCode != guestRoom.RoomCode || claims.DisplayName != "PartyHost" {
		t.Fatalf("unexpected guest token claims: %+v err=%v", claims, err)
	}

	// Authenticated Account creates room without guestToken.
	acctTok, err := env.authSvc.SignAccountToken(p1.ID, p1.Username)
	if err != nil {
		t.Fatalf("sign account token: %v", err)
	}
	resp, raw = doJSON(t, http.MethodPost, env.server.URL+"/api/rooms", acctTok, nil)
	if resp.StatusCode != http.StatusCreated || strings.Contains(string(raw), `"guestToken"`) {
		t.Fatalf("expected 201 account room create without guestToken, got %d: %s", resp.StatusCode, raw)
	}

	// Room inspection works case-insensitively and returns 404 for unknown code.
	resp, raw = doJSON(t, http.MethodGet, env.server.URL+"/api/rooms/"+strings.ToLower(guestRoom.RoomCode), "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"joinable":true`) {
		t.Fatalf("expected 200 room info, got %d: %s", resp.StatusCode, raw)
	}
	resp, _ = doJSON(t, http.MethodGet, env.server.URL+"/api/rooms/ZZZZZZ", "", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown room, got %d", resp.StatusCode)
	}
}
