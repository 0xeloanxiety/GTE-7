// Package scoring implements guess validation, Gaussian decay round scoring,
// Rated 1v1 outcome resolution, and Party competition ranking per SPEC.md §6.
package scoring

import (
	"fmt"
	"math"
	"sort"
)

const (
	// MinGuess is the lowest selectable Elo guess.
	MinGuess = 400
	// MaxGuess is the highest selectable Elo guess.
	MaxGuess = 2600
	// GuessStep is the required increment between valid Elo guesses (89 stops).
	GuessStep = 25
	// MaxRoundScore is the score awarded for an exact guess (distance 0).
	MaxRoundScore = 1000

	// DefaultK is the Gaussian decay scale factor (SPEC.md §3).
	DefaultK = 400.0
	// DefaultP is the Gaussian decay exponent (SPEC.md §3).
	DefaultP = 2.0
	// DefaultDrawDelta is the 1v1 score-difference draw band (SPEC.md §3).
	DefaultDrawDelta = 75
)

// Outcome identifies the resolved result of a Rated 1v1 Match.
type Outcome string

const (
	// OutcomeP1Win indicates player 1 won beyond the draw delta.
	OutcomeP1Win Outcome = "P1_WIN"
	// OutcomeP2Win indicates player 2 won beyond the draw delta.
	OutcomeP2Win Outcome = "P2_WIN"
	// OutcomeDraw indicates both totals fell within the draw delta band.
	OutcomeDraw Outcome = "DRAW"
)

// MatchResult carries the resolved 1v1 outcome and Glicko-2 scores (1, 0.5, 0).
type MatchResult struct {
	Outcome Outcome
	P1Score float64
	P2Score float64
}

// StandingInput represents one Competitor's Match Score for Party ranking.
type StandingInput struct {
	CompetitorID string
	TotalScore   int
}

// RankedCompetitor represents a Party Competitor assigned a competition rank.
type RankedCompetitor struct {
	CompetitorID string
	TotalScore   int
	Rank         int
}

// ValidateGuess verifies that guess lies in [400, 2600] on a 25-point step.
func ValidateGuess(guess int) error {
	if guess < MinGuess || guess > MaxGuess {
		return fmt.Errorf("guess %d out of bounds [%d, %d]", guess, MinGuess, MaxGuess)
	}
	if (guess-MinGuess)%GuessStep != 0 {
		return fmt.Errorf("guess %d must be divisible by %d", guess, GuessStep)
	}
	return nil
}

// RoundScore calculates the rounded integer Gaussian decay score (0..1000) for
// one round: round(1000 * exp(-(|guess - targetElo| / k)^p)).
// A nil guess represents an unmoved slider at round expiry and always scores 0.
func RoundScore(guess *int, targetElo int, k, p float64) int {
	if guess == nil {
		return 0
	}
	if k <= 0 || p <= 0 {
		return 0
	}

	distance := math.Abs(float64(*guess - targetElo))
	// Round per-round to an integer before summing across rounds (SPEC.md §6).
	score := int(math.Round(MaxRoundScore * math.Exp(-math.Pow(distance/k, p))))
	if score < 0 {
		return 0
	}
	if score > MaxRoundScore {
		return MaxRoundScore
	}
	return score
}

// MatchScore sums already-rounded integer Round Scores into a Match Score.
func MatchScore(roundScores []int) int {
	total := 0
	for _, s := range roundScores {
		total += s
	}
	return total
}

// Resolve1v1 resolves a Rated 1v1 Match using drawDelta:
// |p1Total - p2Total| <= drawDelta is a DRAW; strictly greater awards the win.
func Resolve1v1(p1Total, p2Total, drawDelta int) MatchResult {
	diff := p1Total - p2Total
	if diff > drawDelta {
		return MatchResult{Outcome: OutcomeP1Win, P1Score: 1.0, P2Score: 0.0}
	}
	if -diff > drawDelta {
		return MatchResult{Outcome: OutcomeP2Win, P1Score: 0.0, P2Score: 1.0}
	}
	return MatchResult{Outcome: OutcomeDraw, P1Score: 0.5, P2Score: 0.5}
}

// RankParty orders Competitors descending by TotalScore and applies standard
// competition ranking (1, 1, 3) on exact ties without mutating the input slice.
func RankParty(entries []StandingInput) []RankedCompetitor {
	ranked := make([]RankedCompetitor, len(entries))
	for i, e := range entries {
		ranked[i] = RankedCompetitor{
			CompetitorID: e.CompetitorID,
			TotalScore:   e.TotalScore,
		}
	}

	// Tie-break on CompetitorID ascending so equal-score order is deterministic.
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].TotalScore != ranked[j].TotalScore {
			return ranked[i].TotalScore > ranked[j].TotalScore
		}
		return ranked[i].CompetitorID < ranked[j].CompetitorID
	})

	for i := range ranked {
		if i > 0 && ranked[i].TotalScore == ranked[i-1].TotalScore {
			ranked[i].Rank = ranked[i-1].Rank
			continue
		}
		ranked[i].Rank = i + 1
	}

	return ranked
}
