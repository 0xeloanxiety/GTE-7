// Package glicko2 implements the Glicko-2 rating engine (using the Illinois
// volatility solver), provisional status check, and dynamic Title ladder per
// SPEC.md §6.
package glicko2

import (
	"fmt"
	"math"
)

const (
	// Scale converts between the Glicko rating scale and the internal Glicko-2 scale.
	Scale = 173.7178

	// DefaultRating is the starting Platform Rating for new Accounts.
	DefaultRating = 1500.0
	// DefaultRD is the starting Rating Deviation for new Accounts.
	DefaultRD = 350.0
	// DefaultVolatility is the starting Glicko-2 volatility for new Accounts.
	DefaultVolatility = 0.06

	// DefaultMinRating is the Platform Rating floor.
	DefaultMinRating = 400.0
	// DefaultMaxRating is the Platform Rating ceiling.
	DefaultMaxRating = 4000.0
	// DefaultRDMin is the Rating Deviation floor.
	DefaultRDMin = 65.0
	// DefaultProvisionalRD is the RD threshold at or above which ratings show "?".
	DefaultProvisionalRD = 110.0
	// DefaultTau constrains how quickly volatility changes per update.
	DefaultTau = 0.5
	// DefaultEpsilon is the Illinois solver convergence tolerance.
	DefaultEpsilon = 1e-6

	// maxIllinoisIterations bounds root-finding iterations on degenerate inputs.
	maxIllinoisIterations = 100
	// maxLogitMagnitude keeps math.Exp finite for extreme rating gaps.
	maxLogitMagnitude = 50.0
)

// Params configures the Glicko-2 update bounds and solver constants.
type Params struct {
	MinRating     float64
	MaxRating     float64
	RDMin         float64
	ProvisionalRD float64
	Tau           float64
	Epsilon       float64
}

// DefaultParams returns the standard GuessTheElo Glicko-2 parameters.
func DefaultParams() Params {
	return Params{
		MinRating:     DefaultMinRating,
		MaxRating:     DefaultMaxRating,
		RDMin:         DefaultRDMin,
		ProvisionalRD: DefaultProvisionalRD,
		Tau:           DefaultTau,
		Epsilon:       DefaultEpsilon,
	}
}

// Rating captures an Account's Glicko-2 triple (rating, deviation, volatility).
type Rating struct {
	Value      float64
	RD         float64
	Volatility float64
}

// NewDefaultRating returns the initial rating state for a new Account.
func NewDefaultRating() Rating {
	return Rating{
		Value:      DefaultRating,
		RD:         DefaultRD,
		Volatility: DefaultVolatility,
	}
}

// OpponentResult represents one rated game outcome against an opponent's
// pre-period Rating snapshot (Score: 1.0 win, 0.5 draw, 0.0 loss).
type OpponentResult struct {
	Opponent Rating
	Score    float64
}

// TitleInfo describes the dynamic rank Title earned by an Account.
type TitleInfo struct {
	Name  string
	Short string
}

// UpdateMatch computes simultaneous Glicko-2 updates for both Competitors using
// their pre-match Rating snapshots.
func UpdateMatch(p1, p2 Rating, p1Score float64, params Params) (Rating, Rating, error) {
	p1Next, err := UpdatePlayer(p1, []OpponentResult{{Opponent: p2, Score: p1Score}}, params)
	if err != nil {
		return Rating{}, Rating{}, fmt.Errorf("update player 1 rating: %w", err)
	}
	p2Next, err := UpdatePlayer(p2, []OpponentResult{{Opponent: p1, Score: 1.0 - p1Score}}, params)
	if err != nil {
		return Rating{}, Rating{}, fmt.Errorf("update player 2 rating: %w", err)
	}
	return p1Next, p2Next, nil
}

// UpdatePlayer executes the 6-step Glicko-2 update for one player over a rating period.
func UpdatePlayer(player Rating, games []OpponentResult, params Params) (Rating, error) {
	if params.Tau <= 0 || params.Epsilon <= 0 {
		return Rating{}, fmt.Errorf("invalid glicko2 params: tau=%v epsilon=%v", params.Tau, params.Epsilon)
	}
	if player.Volatility <= 0 || player.RD <= 0 {
		return Rating{}, fmt.Errorf("invalid player rating state: rd=%v vol=%v", player.RD, player.Volatility)
	}

	// Step 1: Convert from Glicko scale to internal Glicko-2 scale.
	mu := (player.Value - DefaultRating) / Scale
	phi := player.RD / Scale

	// An inactive rating period only increases deviation due to volatility.
	if len(games) == 0 {
		phiPrime := math.Sqrt(phi*phi + player.Volatility*player.Volatility)
		return unscaleAndClamp(mu, phiPrime, player.Volatility, params), nil
	}

	// Steps 2 & 3: Compute variance (v) and improvement (delta) across all games.
	var invVariance float64
	var deltaSum float64
	for _, game := range games {
		muOpp := (game.Opponent.Value - DefaultRating) / Scale
		phiOpp := game.Opponent.RD / Scale

		g := gFactor(phiOpp)
		expected := expectedScore(mu, muOpp, g)

		invVariance += g * g * expected * (1.0 - expected)
		deltaSum += g * (game.Score - expected)
	}
	if invVariance <= 0 || math.IsNaN(invVariance) {
		return Rating{}, fmt.Errorf("degenerate glicko2 variance: %v", invVariance)
	}

	variance := 1.0 / invVariance
	delta := variance * deltaSum

	// Step 4: Solve for the new volatility using the Illinois regula falsi method.
	newVolatility, err := solveVolatilityIllinois(phi, variance, delta, player.Volatility, params.Tau, params.Epsilon)
	if err != nil {
		return Rating{}, err
	}

	// Step 5: Advance deviation for volatility drift, then incorporate period outcomes.
	phiStar := math.Sqrt(phi*phi + newVolatility*newVolatility)
	phiPrime := 1.0 / math.Sqrt(1.0/(phiStar*phiStar)+1.0/variance)
	muPrime := mu + phiPrime*phiPrime*deltaSum

	// Step 6: Convert back to Glicko scale and enforce configured bounds.
	return unscaleAndClamp(muPrime, phiPrime, newVolatility, params), nil
}

// IsProvisional reports whether an Account's RD qualifies for the provisional "?" marker.
func IsProvisional(rd, threshold float64) bool {
	return rd >= threshold
}

// TitleFor maps an Account's current Platform Rating and match count to its
// dynamic Title, returning nil below 1800 or when matchesPlayed is zero.
func TitleFor(rating float64, matchesPlayed int) *TitleInfo {
	if matchesPlayed <= 0 || rating < 1800 {
		return nil
	}
	switch {
	case rating >= 2600:
		return &TitleInfo{Name: "Grandmaster", Short: "GM"}
	case rating >= 2400:
		return &TitleInfo{Name: "International Master", Short: "IM"}
	case rating >= 2200:
		return &TitleInfo{Name: "Senior Master", Short: "SM"}
	case rating >= 2000:
		return &TitleInfo{Name: "Master", Short: "M"}
	default:
		return &TitleInfo{Name: "Grind Master", Short: "GrM"}
	}
}

func gFactor(phi float64) float64 {
	return 1.0 / math.Sqrt(1.0+3.0*phi*phi/(math.Pi*math.Pi))
}

func expectedScore(mu, muOpp, g float64) float64 {
	arg := -g * (mu - muOpp)
	if arg > maxLogitMagnitude {
		arg = maxLogitMagnitude
	} else if arg < -maxLogitMagnitude {
		arg = -maxLogitMagnitude
	}
	return 1.0 / (1.0 + math.Exp(arg))
}

// solveVolatilityIllinois solves f(x) = 0 from Mark Glickman's Glicko-2 paper
// (step 5) using the Illinois modification of the secant/regula-falsi method.
func solveVolatilityIllinois(phi, v, delta, sigma, tau, eps float64) (float64, error) {
	a := math.Log(sigma * sigma)
	phiSq := phi * phi
	deltaSq := delta * delta
	tauSq := tau * tau

	f := func(x float64) float64 {
		ex := math.Exp(x)
		denom := phiSq + v + ex
		return (ex*(deltaSq-phiSq-v-ex))/(2.0*denom*denom) - (x-a)/tauSq
	}

	// Establish initial bracket [low, high] around the root where f(low) and f(high)
	// have opposite signs.
	low := a
	var high float64
	if deltaSq > phiSq+v {
		high = math.Log(deltaSq - phiSq - v)
	} else {
		k := 1.0
		for f(a-k*tau) < 0 {
			k++
			if k > maxIllinoisIterations {
				return 0, fmt.Errorf("failed to bracket glicko2 volatility root")
			}
		}
		high = a - k*tau
	}

	fLow := f(low)
	fHigh := f(high)

	for i := 0; i < maxIllinoisIterations && math.Abs(high-low) > eps; i++ {
		if fHigh == fLow {
			return 0, fmt.Errorf("degenerate glicko2 Illinois secant slope")
		}
		mid := low + (low-high)*fLow/(fHigh-fLow)
		fMid := f(mid)

		if fMid*fHigh <= 0 {
			low = high
			fLow = fHigh
		} else {
			// Illinois step halves the retained endpoint's value to prevent stalling.
			fLow /= 2.0
		}
		high = mid
		fHigh = fMid
	}

	if math.Abs(high-low) > eps {
		return 0, fmt.Errorf("glicko2 Illinois solver did not converge within %d iterations", maxIllinoisIterations)
	}

	return math.Exp(low / 2.0), nil
}

func unscaleAndClamp(mu, phi, volatility float64, params Params) Rating {
	value := Scale*mu + DefaultRating
	if value < params.MinRating {
		value = params.MinRating
	} else if value > params.MaxRating {
		value = params.MaxRating
	}

	rd := Scale * phi
	if rd < params.RDMin {
		rd = params.RDMin
	}

	return Rating{
		Value:      value,
		RD:         rd,
		Volatility: volatility,
	}
}
