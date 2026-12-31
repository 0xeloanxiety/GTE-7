package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/0xeloanxiety/GTE-7/backend/internal/auth"
	"github.com/0xeloanxiety/GTE-7/backend/internal/glicko2"
	"github.com/0xeloanxiety/GTE-7/backend/internal/store"
)

// Deps bundles the dependencies required by the GuessTheElo HTTP API server.
type Deps struct {
	PingDB             func(ctx context.Context) error
	Accounts           *store.AccountStore
	Matches            *store.MatchStore
	Games              *store.GameStore
	Auth               *auth.Service
	Rooms              RoomService
	ProvisionalRD      float64
	CORSAllowedOrigins []string
	Logger             *slog.Logger
}

// Server holds wired REST handlers and middleware configuration.
type Server struct {
	deps Deps
}

// NewServer constructs a Server from deps.
func NewServer(deps Deps) *Server {
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if deps.Rooms == nil {
		deps.Rooms = NewMemoryRoomRegistry()
	}
	if deps.ProvisionalRD <= 0 {
		deps.ProvisionalRD = glicko2.DefaultProvisionalRD
	}
	return &Server{deps: deps}
}

// Handler returns the fully wrapped http.Handler with all REST routes registered.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("POST /api/auth/register", s.handleRegister)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("GET /api/auth/me", s.handleMe)
	mux.HandleFunc("GET /api/leaderboard", s.handleLeaderboard)
	mux.HandleFunc("GET /api/accounts/{username}", s.handleGetAccount)
	mux.HandleFunc("GET /api/matches/{id}", s.handleGetMatch)
	mux.HandleFunc("POST /api/rooms", s.handleCreateRoom)
	mux.HandleFunc("GET /api/rooms/{code}", s.handleGetRoom)

	// Wrap order: logging -> recovery -> CORS -> mux.
	h := withCORS(s.deps.CORSAllowedOrigins, mux)
	h = withRecovery(s.deps.Logger, h)
	h = withLogging(s.deps.Logger, h)
	return h
}

type ownerAccountDTO struct {
	ID            string    `json:"id"`
	Username      string    `json:"username"`
	Email         string    `json:"email"`
	Rating        float64   `json:"rating"`
	PeakRating    float64   `json:"peakRating"`
	RD            float64   `json:"rd"`
	Provisional   bool      `json:"provisional"`
	Title         *string   `json:"title"`
	TitleShort    *string   `json:"titleShort"`
	MatchesPlayed int       `json:"matchesPlayed"`
	Wins          int       `json:"wins"`
	Draws         int       `json:"draws"`
	Losses        int       `json:"losses"`
	CreatedAt     time.Time `json:"createdAt"`
}

type publicAccountDTO struct {
	Username      string    `json:"username"`
	Rating        float64   `json:"rating"`
	PeakRating    float64   `json:"peakRating"`
	RD            float64   `json:"rd"`
	Provisional   bool      `json:"provisional"`
	Title         *string   `json:"title"`
	TitleShort    *string   `json:"titleShort"`
	MatchesPlayed int       `json:"matchesPlayed"`
	Wins          int       `json:"wins"`
	Draws         int       `json:"draws"`
	Losses        int       `json:"losses"`
	CreatedAt     time.Time `json:"createdAt"`
}

func titleFields(rating float64, matchesPlayed int) (title, short *string) {
	info := glicko2.TitleFor(rating, matchesPlayed)
	if info == nil {
		return nil, nil
	}
	name := info.Name
	abbr := info.Short
	return &name, &abbr
}

func (s *Server) toOwnerAccountDTO(a store.Account) ownerAccountDTO {
	title, short := titleFields(a.Rating, a.MatchesPlayed)
	return ownerAccountDTO{
		ID:            a.ID,
		Username:      a.Username,
		Email:         a.Email,
		Rating:        a.Rating,
		PeakRating:    a.PeakRating,
		RD:            a.RD,
		Provisional:   glicko2.IsProvisional(a.RD, s.deps.ProvisionalRD),
		Title:         title,
		TitleShort:    short,
		MatchesPlayed: a.MatchesPlayed,
		Wins:          a.Wins,
		Draws:         a.Draws,
		Losses:        a.Losses,
		CreatedAt:     a.CreatedAt,
	}
}

func (s *Server) toPublicAccountDTO(a store.Account) publicAccountDTO {
	title, short := titleFields(a.Rating, a.MatchesPlayed)
	return publicAccountDTO{
		Username:      a.Username,
		Rating:        a.Rating,
		PeakRating:    a.PeakRating,
		RD:            a.RD,
		Provisional:   glicko2.IsProvisional(a.RD, s.deps.ProvisionalRD),
		Title:         title,
		TitleShort:    short,
		MatchesPlayed: a.MatchesPlayed,
		Wins:          a.Wins,
		Draws:         a.Draws,
		Losses:        a.Losses,
		CreatedAt:     a.CreatedAt,
	}
}
