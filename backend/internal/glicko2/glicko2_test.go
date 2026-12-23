package glicko2

import (
	"math"
	"testing"
)

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestGlickmanCanonicalVector(t *testing.T) {
	// Canonical worked example from Mark Glickman's Glicko-2 paper:
	// Player: R=1500, RD=200, sigma=0.06, tau=0.5
	// Opponents: (1400, 30, win=1), (1550, 100, loss=0), (1700, 300, loss=0)
	// Expected: R'≈1464.06, RD'≈151.52, sigma'≈0.05999
	player := Rating{Value: 1500, RD: 200, Volatility: 0.06}
	games := []OpponentResult{
		{Opponent: Rating{Value: 1400, RD: 30, Volatility: 0.06}, Score: 1.0},
		{Opponent: Rating{Value: 1550, RD: 100, Volatility: 0.06}, Score: 0.0},
		{Opponent: Rating{Value: 1700, RD: 300, Volatility: 0.06}, Score: 0.0},
	}

	params := DefaultParams()
	params.RDMin = 0 // Verify pure paper output before GuessTheElo RD floor.

	got, err := UpdatePlayer(player, games, params)
	if err != nil {
		t.Fatalf("UpdatePlayer failed: %v", err)
	}

	if !almostEqual(got.Value, 1464.06, 0.01) {
		t.Fatalf("rating = %.4f, want ~1464.06", got.Value)
	}
	if !almostEqual(got.RD, 151.52, 0.01) {
		t.Fatalf("rd = %.4f, want ~151.52", got.RD)
	}
	if !almostEqual(got.Volatility, 0.05999, 0.00005) {
		t.Fatalf("volatility = %.6f, want ~0.05999", got.Volatility)
	}
}

func TestUpdateMatchBoundsAndSymmetry(t *testing.T) {
	params := DefaultParams()

	// Symmetry on draw between identical default Accounts.
	a, b := NewDefaultRating(), NewDefaultRating()
	aNext, bNext, err := UpdateMatch(a, b, 0.5, params)
	if err != nil {
		t.Fatalf("UpdateMatch draw failed: %v", err)
	}
	if !almostEqual(aNext.Value, 1500, 1e-6) || !almostEqual(bNext.Value, 1500, 1e-6) {
		t.Fatalf("expected draw ratings to remain 1500, got a=%v b=%v", aNext.Value, bNext.Value)
	}
	if aNext.RD >= a.RD || !almostEqual(aNext.RD, bNext.RD, 1e-9) {
		t.Fatalf("expected equal lowered RD on draw, got aRD=%v bRD=%v", aNext.RD, bNext.RD)
	}

	// Symmetry on decisive match (uses pre-match snapshots simultaneously).
	wNext, lNext, err := UpdateMatch(a, b, 1.0, params)
	if err != nil {
		t.Fatalf("UpdateMatch win failed: %v", err)
	}
	if !almostEqual(wNext.Value-1500, 1500-lNext.Value, 1e-6) {
		t.Fatalf("expected symmetric rating deltas, got win=%v loss=%v", wNext.Value, lNext.Value)
	}

	// Rating floor [400] and ceiling [4000].
	low := Rating{Value: 405, RD: 200, Volatility: 0.06}
	high := Rating{Value: 3995, RD: 200, Volatility: 0.06}
	lowAfter, err := UpdatePlayer(low, []OpponentResult{{Opponent: Rating{Value: 400, RD: 100}, Score: 0.0}}, params)
	if err != nil {
		t.Fatalf("UpdatePlayer floor test failed: %v", err)
	}
	if lowAfter.Value != 400.0 {
		t.Fatalf("expected floor clamp to 400.0, got %v", lowAfter.Value)
	}
	highAfter, err := UpdatePlayer(high, []OpponentResult{{Opponent: Rating{Value: 4000, RD: 100}, Score: 1.0}}, params)
	if err != nil {
		t.Fatalf("UpdatePlayer ceiling test failed: %v", err)
	}
	if highAfter.Value != 4000.0 {
		t.Fatalf("expected ceiling clamp to 4000.0, got %v", highAfter.Value)
	}

	// RD floor of 65: play multiple games from RD=66 so unclamped RD drops below 65.
	settled := Rating{Value: 1600, RD: 66, Volatility: 0.06}
	opp := Rating{Value: 1600, RD: 65, Volatility: 0.06}
	settledGames := []OpponentResult{
		{Opponent: opp, Score: 1.0},
		{Opponent: opp, Score: 0.5},
		{Opponent: opp, Score: 0.0},
		{Opponent: opp, Score: 1.0},
		{Opponent: opp, Score: 0.5},
	}
	settledAfter, err := UpdatePlayer(settled, settledGames, params)
	if err != nil {
		t.Fatalf("UpdatePlayer RD floor test failed: %v", err)
	}
	if settledAfter.RD != 65.0 {
		t.Fatalf("expected RD floor clamp to 65.0, got %v", settledAfter.RD)
	}
}

func TestProvisionalAndTitleBoundaries(t *testing.T) {
	if !IsProvisional(110.0, DefaultProvisionalRD) {
		t.Fatal("expected RD=110 to be provisional")
	}
	if IsProvisional(109.99, DefaultProvisionalRD) {
		t.Fatal("expected RD=109.99 not to be provisional")
	}

	cases := []struct {
		name          string
		rating        float64
		matchesPlayed int
		wantShort     string
		wantNil       bool
	}{
		{name: "zero matches even if high rating", rating: 2700, matchesPlayed: 0, wantNil: true},
		{name: "1799 untitled", rating: 1799, matchesPlayed: 5, wantNil: true},
		{name: "1800 GrM", rating: 1800, matchesPlayed: 1, wantShort: "GrM"},
		{name: "1999 GrM", rating: 1999.9, matchesPlayed: 1, wantShort: "GrM"},
		{name: "2000 M", rating: 2000, matchesPlayed: 1, wantShort: "M"},
		{name: "2199 M", rating: 2199.9, matchesPlayed: 1, wantShort: "M"},
		{name: "2200 SM", rating: 2200, matchesPlayed: 1, wantShort: "SM"},
		{name: "2399 SM", rating: 2399.9, matchesPlayed: 1, wantShort: "SM"},
		{name: "2400 IM", rating: 2400, matchesPlayed: 1, wantShort: "IM"},
		{name: "2599 IM", rating: 2599.9, matchesPlayed: 1, wantShort: "IM"},
		{name: "2600 GM", rating: 2600, matchesPlayed: 1, wantShort: "GM"},
		{name: "4000 GM", rating: 4000, matchesPlayed: 50, wantShort: "GM"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := TitleFor(tc.rating, tc.matchesPlayed)
			if tc.wantNil {
				if got != nil {
					t.Fatalf("expected nil title, got %+v", got)
				}
				return
			}
			if got == nil || got.Short != tc.wantShort {
				t.Fatalf("TitleFor(%v, %d) = %+v, want short %q", tc.rating, tc.matchesPlayed, got, tc.wantShort)
			}
		})
	}
}
