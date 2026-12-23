// Package pgn filters, legally replays, extracts per-ply clocks, and strips
// identifying metadata from Chess.com Rapid PGNs per SPEC.md §5.
package pgn

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	chess "github.com/corentings/chess/v2"
)

const (
	// MinRating is the minimum allowed Chess.com Rapid rating for either side.
	MinRating = 400
	// MaxRating is the maximum allowed Chess.com Rapid rating for either side.
	MaxRating = 2600
	// MaxRatingDiff is the maximum allowed gap between White and Black ratings.
	MaxRatingDiff = 150
	// MinFullMoves is the minimum full move count (30 plies).
	MinFullMoves = 15
	// MinPlies is the minimum half-move count derived from MinFullMoves.
	MinPlies = MinFullMoves * 2
)

var (
	// ErrInvalidMetadata indicates the game failed rapid/chess/rated or rating checks.
	ErrInvalidMetadata = errors.New("game failed rapid rated metadata filter")
	// ErrNonStandardStart indicates the game contains FEN/SetUp tags.
	ErrNonStandardStart = errors.New("non-standard starting position rejected")
	// ErrTooShort indicates the game has fewer than 15 full moves (30 plies).
	ErrTooShort = errors.New("game has fewer than 15 full moves")
	// ErrMissingClock indicates at least one ply lacks a valid [%clk ...] annotation.
	ErrMissingClock = errors.New("missing ply clock annotation")
	// ErrUnrecognizedTermination indicates [Termination] did not match a known safe reason.
	ErrUnrecognizedTermination = errors.New("unrecognized termination reason")
)

// RawGame carries the Chess.com PubAPI metadata and raw PGN for sanitization.
type RawGame struct {
	URL         string
	TimeClass   string
	Rules       string
	Rated       bool
	TimeControl string
	WhiteRating int
	BlackRating int
	PGN         string
}

// Ply represents one sanitized half-move with both remaining clocks in seconds.
type Ply struct {
	SAN           string  `json:"san"`
	WhiteClockSec float64 `json:"whiteClockSec"`
	BlackClockSec float64 `json:"blackClockSec"`
}

// SanitizedGame is a validated, username-free Chess Game ready for persistence.
type SanitizedGame struct {
	ChessComURL       string
	EloBucket         string
	WhiteElo          int
	BlackElo          int
	TimeControl       string
	InitialClockSec   int
	Result            string
	TerminationReason string
	MoveCount         int
	Moves             []Ply
}

// Sanitize validates raw against all SPEC.md §5 rules, replays moves legally via
// corentings/chess/v2, extracts per-ply clocks, and discards all PGN headers,
// usernames, raw comments, and raw [Termination] text.
func Sanitize(raw RawGame) (*SanitizedGame, error) {
	if err := validateMetadata(raw); err != nil {
		return nil, err
	}

	initialClockSec, err := ParseInitialClockSec(raw.TimeControl)
	if err != nil {
		return nil, err
	}

	// Scan raw headers for FEN/SetUp before parsing so even empty/oddly cased
	// non-standard starting tags are rejected immediately.
	if hasNonStandardStartTag(raw.PGN) {
		return nil, ErrNonStandardStart
	}

	opt, err := chess.PGN(strings.NewReader(raw.PGN))
	if err != nil {
		// Intentionally omit raw PGN text/parser error snippets to avoid leaking usernames.
		return nil, errors.New("failed to parse PGN")
	}
	game := chess.NewGame(opt)

	if game.GetTagPair("FEN") != "" || game.GetTagPair("SetUp") != "" {
		return nil, ErrNonStandardStart
	}

	result, err := MapResult(game.GetTagPair("Result"))
	if err != nil {
		return nil, err
	}
	termination, err := MapTermination(game.GetTagPair("Termination"))
	if err != nil {
		return nil, err
	}

	history := game.MoveHistory()
	if len(history) < MinPlies {
		return nil, ErrTooShort
	}

	moves, err := extractSanitizedPlies(history, initialClockSec)
	if err != nil {
		return nil, err
	}

	bucket, err := BucketFor(raw.WhiteRating, raw.BlackRating)
	if err != nil {
		return nil, err
	}

	return &SanitizedGame{
		ChessComURL:       strings.TrimSpace(raw.URL),
		EloBucket:         bucket,
		WhiteElo:          raw.WhiteRating,
		BlackElo:          raw.BlackRating,
		TimeControl:       strings.TrimSpace(raw.TimeControl),
		InitialClockSec:   initialClockSec,
		Result:            result,
		TerminationReason: termination,
		MoveCount:         len(moves) / 2,
		Moves:             moves,
	}, nil
}

// BucketFor maps the average rating (whiteElo + blackElo)/2 to one of the five
// schema Elo buckets.
func BucketFor(whiteElo, blackElo int) (string, error) {
	avg := (whiteElo + blackElo) / 2
	switch {
	case avg < MinRating || avg > MaxRating:
		return "", fmt.Errorf("average rating %d out of bounds [%d, %d]", avg, MinRating, MaxRating)
	case avg < 800:
		return "400_800", nil
	case avg < 1200:
		return "800_1200", nil
	case avg < 1600:
		return "1200_1600", nil
	case avg < 2000:
		return "1600_2000", nil
	default:
		return "2000_2600", nil
	}
}

// ParseInitialClockSec parses the starting clock seconds from Chess.com Rapid
// time_control strings such as "600" or "900+10".
func ParseInitialClockSec(timeControl string) (int, error) {
	trimmed := strings.TrimSpace(timeControl)
	if trimmed == "" {
		return 0, errors.New("empty time_control")
	}

	parts := strings.Split(trimmed, "+")
	if len(parts) > 2 {
		return 0, fmt.Errorf("invalid time_control format %q", timeControl)
	}

	base, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil || base <= 0 {
		return 0, fmt.Errorf("invalid base clock in time_control %q", timeControl)
	}

	if len(parts) == 2 {
		inc, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil || inc < 0 {
			return 0, fmt.Errorf("invalid increment in time_control %q", timeControl)
		}
	}

	return base, nil
}

// ParseClockSec parses a PGN [%clk ...] value formatted as H:MM:SS or H:MM:SS.d.
func ParseClockSec(raw string) (float64, error) {
	trimmed := strings.TrimSpace(raw)
	fields := strings.Split(trimmed, ":")
	if len(fields) != 3 {
		return 0, errors.New("invalid clock format")
	}

	hours, err := strconv.Atoi(fields[0])
	if err != nil || hours < 0 {
		return 0, errors.New("invalid clock hours")
	}
	mins, err := strconv.Atoi(fields[1])
	if err != nil || mins < 0 || mins >= 60 {
		return 0, errors.New("invalid clock minutes")
	}
	secs, err := strconv.ParseFloat(fields[2], 64)
	if err != nil || math.IsNaN(secs) || math.IsInf(secs, 0) || secs < 0 || secs >= 60 {
		return 0, errors.New("invalid clock seconds")
	}

	total := float64(hours*3600+mins*60) + secs
	// Round to milliseconds to eliminate binary float artifacts such as 598.199999999.
	return math.Round(total*1000) / 1000, nil
}

// MapResult converts a PGN [Result] tag value to the canonical DB enum.
func MapResult(raw string) (string, error) {
	switch strings.TrimSpace(raw) {
	case "1-0":
		return "WHITE_WIN", nil
	case "0-1":
		return "BLACK_WIN", nil
	case "1/2-1/2":
		return "DRAW", nil
	default:
		return "", errors.New("unsupported or missing PGN result")
	}
}

// MapTermination maps raw Chess.com [Termination "..."] text to one of the 9
// canonical username-free reasons. Raw input is never echoed in return values
// or error messages because Chess.com embeds player usernames inside it.
func MapTermination(raw string) (string, error) {
	lower := strings.ToLower(strings.TrimSpace(raw))
	if lower == "" {
		return "", ErrUnrecognizedTermination
	}

	// Order matters: "drawn by timeout vs insufficient material" maps to "insufficient".
	switch {
	case strings.Contains(lower, "checkmate"):
		return "checkmate", nil
	case strings.Contains(lower, "resignation"), strings.Contains(lower, "resigned"):
		return "resignation", nil
	case strings.Contains(lower, "stalemate"):
		return "stalemate", nil
	case strings.Contains(lower, "repetition"):
		return "repetition", nil
	case strings.Contains(lower, "insufficient"):
		return "insufficient", nil
	case strings.Contains(lower, "agreement"):
		return "agreement", nil
	case strings.Contains(lower, "50-move"), strings.Contains(lower, "fifty-move"), strings.Contains(lower, "fifty move"):
		return "fifty_move", nil
	case strings.Contains(lower, "abandoned"):
		return "abandoned", nil
	case strings.Contains(lower, "on time"), strings.Contains(lower, "timeout"):
		return "timeout", nil
	default:
		return "", ErrUnrecognizedTermination
	}
}

func validateMetadata(raw RawGame) error {
	if strings.TrimSpace(raw.URL) == "" {
		return fmt.Errorf("%w: empty URL", ErrInvalidMetadata)
	}
	if raw.TimeClass != "rapid" || raw.Rules != "chess" || !raw.Rated {
		return fmt.Errorf("%w: requires rapid, chess, rated", ErrInvalidMetadata)
	}
	if raw.WhiteRating < MinRating || raw.WhiteRating > MaxRating ||
		raw.BlackRating < MinRating || raw.BlackRating > MaxRating {
		return fmt.Errorf("%w: ratings must be within [%d, %d]", ErrInvalidMetadata, MinRating, MaxRating)
	}
	diff := raw.WhiteRating - raw.BlackRating
	if diff < 0 {
		diff = -diff
	}
	if diff > MaxRatingDiff {
		return fmt.Errorf("%w: rating diff %d exceeds %d", ErrInvalidMetadata, diff, MaxRatingDiff)
	}
	return nil
}

func hasNonStandardStartTag(rawPGN string) bool {
	for _, line := range strings.Split(rawPGN, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "[") {
			continue
		}
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "[fen ") || strings.HasPrefix(lower, "[setup ") {
			return true
		}
	}
	return false
}

func extractSanitizedPlies(history []*chess.MoveHistory, initialClockSec int) ([]Ply, error) {
	notation := chess.AlgebraicNotation{}
	whiteClock := float64(initialClockSec)
	blackClock := float64(initialClockSec)
	moves := make([]Ply, 0, len(history))

	for i, entry := range history {
		if entry == nil || entry.Move == nil || entry.PrePosition == nil {
			return nil, fmt.Errorf("invalid move entry at ply %d", i+1)
		}

		// corentings/chess/v2 strips the leading "[%" prefix when storing command keys.
		clkRaw, ok := entry.Move.GetCommand("clk")
		if !ok {
			return nil, fmt.Errorf("%w at ply %d", ErrMissingClock, i+1)
		}
		clkSec, err := ParseClockSec(clkRaw)
		if err != nil {
			return nil, fmt.Errorf("%w at ply %d", ErrMissingClock, i+1)
		}

		if entry.PrePosition.Turn() == chess.White {
			whiteClock = clkSec
		} else {
			blackClock = clkSec
		}

		moves = append(moves, Ply{
			SAN:           notation.Encode(entry.PrePosition, entry.Move),
			WhiteClockSec: whiteClock,
			BlackClockSec: blackClock,
		})
	}

	return moves, nil
}
