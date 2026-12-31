package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/0xeloanxiety/GTE-7/backend/internal/auth"
	"github.com/0xeloanxiety/GTE-7/backend/internal/glicko2"
	"github.com/0xeloanxiety/GTE-7/backend/internal/store"
)

const (
	defaultLeaderboardLimit = 50
	maxLeaderboardLimit     = 100
	recentMatchesLimit      = 20
	minGuestNicknameLen     = 2
	maxGuestNicknameLen     = 20
)

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.PingDB(r.Context()); err != nil {
		s.deps.Logger.Error("health ping failed", "err", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status":     "degraded",
			"db":         "error",
			"poolCounts": map[string]int{},
		})
		return
	}

	counts, err := s.deps.Games.BucketCounts(r.Context())
	if err != nil {
		s.deps.Logger.Error("health bucket counts failed", "err", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status":     "degraded",
			"db":         "error",
			"poolCounts": map[string]int{},
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"db":         "ok",
		"poolCounts": counts,
	})
}

type leaderboardEntryDTO struct {
	Rank          int     `json:"rank"`
	Username      string  `json:"username"`
	Rating        float64 `json:"rating"`
	RD            float64 `json:"rd"`
	Provisional   bool    `json:"provisional"`
	Title         *string `json:"title"`
	TitleShort    *string `json:"titleShort"`
	MatchesPlayed int     `json:"matchesPlayed"`
	Wins          int     `json:"wins"`
	Draws         int     `json:"draws"`
	Losses        int     `json:"losses"`
}

func (s *Server) handleLeaderboard(w http.ResponseWriter, r *http.Request) {
	page, err := parsePositiveIntQuery(r, "page", 1)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "page must be a positive integer")
		return
	}
	limit, err := parsePositiveIntQuery(r, "limit", defaultLeaderboardLimit)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "limit must be a positive integer")
		return
	}
	if limit > maxLeaderboardLimit {
		limit = maxLeaderboardLimit
	}

	offset := (page - 1) * limit
	accounts, total, err := s.deps.Accounts.ListLeaderboard(r.Context(), limit, offset)
	if err != nil {
		s.deps.Logger.Error("leaderboard query failed", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not load leaderboard")
		return
	}

	entries := make([]leaderboardEntryDTO, len(accounts))
	for i, a := range accounts {
		title, short := titleFields(a.Rating, a.MatchesPlayed)
		entries[i] = leaderboardEntryDTO{
			Rank:          offset + i + 1,
			Username:      a.Username,
			Rating:        a.Rating,
			RD:            a.RD,
			Provisional:   glicko2.IsProvisional(a.RD, s.deps.ProvisionalRD),
			Title:         title,
			TitleShort:    short,
			MatchesPlayed: a.MatchesPlayed,
			Wins:          a.Wins,
			Draws:         a.Draws,
			Losses:        a.Losses,
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"entries": entries,
		"page":    page,
		"limit":   limit,
		"total":   total,
	})
}

type recentMatchDTO struct {
	ID             string    `json:"id"`
	CreatedAt      time.Time `json:"createdAt"`
	Outcome        string    `json:"outcome"`
	P1Username     string    `json:"p1Username"`
	P2Username     string    `json:"p2Username"`
	P1Total        int       `json:"p1Total"`
	P2Total        int       `json:"p2Total"`
	P1RatingBefore float64   `json:"p1RatingBefore"`
	P1RatingAfter  float64   `json:"p1RatingAfter"`
	P2RatingBefore float64   `json:"p2RatingBefore"`
	P2RatingAfter  float64   `json:"p2RatingAfter"`
}

func (s *Server) handleGetAccount(w http.ResponseWriter, r *http.Request) {
	username := strings.TrimSpace(r.PathValue("username"))
	if username == "" {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "username is required")
		return
	}

	acct, err := s.deps.Accounts.GetByUsername(r.Context(), username)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "account not found")
			return
		}
		s.deps.Logger.Error("get account failed", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not load account")
		return
	}

	matches, err := s.deps.Matches.ListByAccount(r.Context(), acct.ID, recentMatchesLimit)
	if err != nil {
		s.deps.Logger.Error("list account matches failed", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not load match history")
		return
	}

	recent := make([]recentMatchDTO, len(matches))
	for i, m := range matches {
		recent[i] = recentMatchDTO{
			ID:             m.ID,
			CreatedAt:      m.CreatedAt,
			Outcome:        string(m.Outcome),
			P1Username:     m.P1Username,
			P2Username:     m.P2Username,
			P1Total:        m.P1Total,
			P2Total:        m.P2Total,
			P1RatingBefore: m.P1RatingBefore,
			P1RatingAfter:  m.P1RatingAfter,
			P2RatingBefore: m.P2RatingBefore,
			P2RatingAfter:  m.P2RatingAfter,
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"account":       s.toPublicAccountDTO(acct),
		"recentMatches": recent,
	})
}

type matchPlayerDTO struct {
	Username     string  `json:"username"`
	TotalScore   int     `json:"totalScore"`
	RatingBefore float64 `json:"ratingBefore"`
	RatingAfter  float64 `json:"ratingAfter"`
	RatingDelta  float64 `json:"ratingDelta"`
}

type matchRoundDetailDTO struct {
	Round       int    `json:"round"`
	ChessGameID string `json:"chessGameId"`
	TargetSide  string `json:"targetSide"`
	TargetElo   int    `json:"targetElo"`
	WhiteElo    int    `json:"whiteElo"`
	BlackElo    int    `json:"blackElo"`
	ChessComURL string `json:"chessComUrl"`
	P1Guess     *int   `json:"p1Guess"`
	P2Guess     *int   `json:"p2Guess"`
	P1Score     int    `json:"p1Score"`
	P2Score     int    `json:"p2Score"`
}

func (s *Server) handleGetMatch(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	// Only completed matches are persisted in PostgreSQL, so in-progress or
	// missing matches always return 404 without revealing Target Elos or URLs.
	m, err := s.deps.Matches.GetByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "match not found")
			return
		}
		s.deps.Logger.Error("get match failed", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not load match")
		return
	}

	gameIDs := make([]string, 0, len(m.Rounds))
	for _, round := range m.Rounds {
		gameIDs = append(gameIDs, round.ChessGameID)
	}
	urls, err := s.deps.Games.GetURLsByIDs(r.Context(), gameIDs)
	if err != nil {
		s.deps.Logger.Error("load match game URLs failed", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not load match details")
		return
	}

	rounds := make([]matchRoundDetailDTO, len(m.Rounds))
	for i, round := range m.Rounds {
		rounds[i] = matchRoundDetailDTO{
			Round:       round.Round,
			ChessGameID: round.ChessGameID,
			TargetSide:  round.TargetSide,
			TargetElo:   round.TargetElo,
			WhiteElo:    round.WhiteElo,
			BlackElo:    round.BlackElo,
			ChessComURL: urls[round.ChessGameID],
			P1Guess:     round.P1Guess,
			P2Guess:     round.P2Guess,
			P1Score:     round.P1Score,
			P2Score:     round.P2Score,
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"match": map[string]any{
			"id":        m.ID,
			"createdAt": m.CreatedAt,
			"outcome":   string(m.Outcome),
			"p1": matchPlayerDTO{
				Username:     m.P1Username,
				TotalScore:   m.P1Total,
				RatingBefore: m.P1RatingBefore,
				RatingAfter:  m.P1RatingAfter,
				RatingDelta:  m.P1RatingAfter - m.P1RatingBefore,
			},
			"p2": matchPlayerDTO{
				Username:     m.P2Username,
				TotalScore:   m.P2Total,
				RatingBefore: m.P2RatingBefore,
				RatingAfter:  m.P2RatingAfter,
				RatingDelta:  m.P2RatingAfter - m.P2RatingBefore,
			},
			"rounds": rounds,
		},
	})
}

type createRoomRequest struct {
	Nickname string `json:"nickname"`
}

func (s *Server) handleCreateRoom(w http.ResponseWriter, r *http.Request) {
	token, present := extractBearerToken(r)
	if present {
		if token == "" {
			writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid bearer token")
			return
		}
		if _, err := s.deps.Auth.VerifyAccountToken(token); err != nil {
			writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid or expired token")
			return
		}
		roomCode, err := s.deps.Rooms.CreatePartyRoom()
		if err != nil {
			s.deps.Logger.Error("create party room failed", "err", err)
			writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not create room")
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"roomCode": roomCode})
		return
	}

	var req createRoomRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "request body must be valid JSON")
		return
	}
	nickname := strings.TrimSpace(req.Nickname)
	nameLen := utf8.RuneCountInString(nickname)
	if nameLen < minGuestNicknameLen || nameLen > maxGuestNicknameLen {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "nickname must be 2-20 characters")
		return
	}

	roomCode, err := s.deps.Rooms.CreatePartyRoom()
	if err != nil {
		s.deps.Logger.Error("create guest party room failed", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not create room")
		return
	}

	guestID, err := auth.NewID()
	if err != nil {
		s.deps.Logger.Error("generate guest id failed", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not create guest identity")
		return
	}

	guestToken, err := s.deps.Auth.SignGuestToken(guestID, roomCode, nickname)
	if err != nil {
		s.deps.Logger.Error("sign guest token failed", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not issue guest token")
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"roomCode":   roomCode,
		"guestToken": guestToken,
	})
}

func (s *Server) handleGetRoom(w http.ResponseWriter, r *http.Request) {
	code := strings.ToUpper(strings.TrimSpace(r.PathValue("code")))
	info, ok := s.deps.Rooms.GetPartyRoom(code)
	if !ok {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "room not found")
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func parsePositiveIntQuery(r *http.Request, key string, fallback int) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return fallback, nil
	}
	val, err := strconv.Atoi(raw)
	if err != nil || val < 1 {
		return 0, errors.New("invalid positive integer")
	}
	return val, nil
}
