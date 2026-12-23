package scoring

import "testing"

func intPtr(v int) *int {
	return &v
}

func TestValidateGuess(t *testing.T) {
	validCount := 0
	for g := MinGuess; g <= MaxGuess; g += GuessStep {
		if err := ValidateGuess(g); err != nil {
			t.Fatalf("expected %d to be valid, got error: %v", g, err)
		}
		validCount++
	}
	if validCount != 89 {
		t.Fatalf("expected 89 discrete guess stops, got %d", validCount)
	}

	invalid := []int{375, 399, 401, 1410, 2601, 2625, 0, -25}
	for _, g := range invalid {
		if err := ValidateGuess(g); err == nil {
			t.Errorf("expected %d to be rejected", g)
		}
	}
}

func TestRoundScoreTableAndNil(t *testing.T) {
	cases := []struct {
		name      string
		guess     *int
		targetElo int
		want      int
	}{
		{name: "exact guess d=0", guess: intPtr(1400), targetElo: 1400, want: 1000},
		{name: "spec jsonb example d=20", guess: intPtr(1400), targetElo: 1420, want: 998},
		{name: "d=50", guess: intPtr(1450), targetElo: 1400, want: 984},
		{name: "d=-50 symmetric", guess: intPtr(1350), targetElo: 1400, want: 984},
		{name: "d=100", guess: intPtr(1500), targetElo: 1400, want: 939},
		{name: "d=400", guess: intPtr(1800), targetElo: 1400, want: 368},
		{name: "unmoved nil guess", guess: nil, targetElo: 1400, want: 0},
		{name: "extreme distance", guess: intPtr(400), targetElo: 2600, want: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RoundScore(tc.guess, tc.targetElo, DefaultK, DefaultP)
			if got != tc.want {
				t.Fatalf("RoundScore(%v, %d) = %d, want %d", tc.guess, tc.targetElo, got, tc.want)
			}
		})
	}
}

func TestRoundBeforeSumExactness(t *testing.T) {
	// Each round with d=50 yields 984.4964... unrounded.
	// Rounded individually before summing: 984 + 984 + 984 = 2952 (NOT round(2953.489) = 2953).
	r1 := RoundScore(intPtr(1450), 1400, DefaultK, DefaultP)
	r2 := RoundScore(intPtr(1450), 1400, DefaultK, DefaultP)
	r3 := RoundScore(intPtr(1450), 1400, DefaultK, DefaultP)

	total := MatchScore([]int{r1, r2, r3})
	if total != 2952 {
		t.Fatalf("expected round-before-sum total 2952, got %d (rounds: %d, %d, %d)", total, r1, r2, r3)
	}
}

func TestResolve1v1Boundaries(t *testing.T) {
	cases := []struct {
		name      string
		p1, p2    int
		drawDelta int
		want      MatchResult
	}{
		{
			name:      "exact tie",
			p1:        2000,
			p2:        2000,
			drawDelta: DefaultDrawDelta,
			want:      MatchResult{Outcome: OutcomeDraw, P1Score: 0.5, P2Score: 0.5},
		},
		{
			name:      "p1 ahead by exactly 75 is draw",
			p1:        2075,
			p2:        2000,
			drawDelta: DefaultDrawDelta,
			want:      MatchResult{Outcome: OutcomeDraw, P1Score: 0.5, P2Score: 0.5},
		},
		{
			name:      "p2 ahead by exactly 75 is draw",
			p1:        2000,
			p2:        2075,
			drawDelta: DefaultDrawDelta,
			want:      MatchResult{Outcome: OutcomeDraw, P1Score: 0.5, P2Score: 0.5},
		},
		{
			name:      "p1 ahead by 76 wins",
			p1:        2076,
			p2:        2000,
			drawDelta: DefaultDrawDelta,
			want:      MatchResult{Outcome: OutcomeP1Win, P1Score: 1.0, P2Score: 0.0},
		},
		{
			name:      "p2 ahead by 76 wins",
			p1:        2000,
			p2:        2076,
			drawDelta: DefaultDrawDelta,
			want:      MatchResult{Outcome: OutcomeP2Win, P1Score: 0.0, P2Score: 1.0},
		},
		{
			name:      "zero draw delta",
			p1:        2001,
			p2:        2000,
			drawDelta: 0,
			want:      MatchResult{Outcome: OutcomeP1Win, P1Score: 1.0, P2Score: 0.0},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Resolve1v1(tc.p1, tc.p2, tc.drawDelta)
			if got != tc.want {
				t.Fatalf("Resolve1v1(%d, %d, %d) = %+v, want %+v", tc.p1, tc.p2, tc.drawDelta, got, tc.want)
			}
		})
	}
}

func TestRankPartyCompetitionRanking(t *testing.T) {
	input := []StandingInput{
		{CompetitorID: "c", TotalScore: 1800},
		{CompetitorID: "b", TotalScore: 2400},
		{CompetitorID: "a", TotalScore: 2400},
		{CompetitorID: "d", TotalScore: 1200},
	}

	ranked := RankParty(input)
	want := []RankedCompetitor{
		{CompetitorID: "a", TotalScore: 2400, Rank: 1},
		{CompetitorID: "b", TotalScore: 2400, Rank: 1},
		{CompetitorID: "c", TotalScore: 1800, Rank: 3},
		{CompetitorID: "d", TotalScore: 1200, Rank: 4},
	}

	if len(ranked) != len(want) {
		t.Fatalf("len(ranked) = %d, want %d", len(ranked), len(want))
	}
	for i := range want {
		if ranked[i] != want[i] {
			t.Fatalf("ranked[%d] = %+v, want %+v", i, ranked[i], want[i])
		}
	}

	// Ensure caller input slice was not mutated.
	if input[0].CompetitorID != "c" {
		t.Fatalf("expected input slice to remain untouched, got first element %+v", input[0])
	}

	if empty := RankParty(nil); len(empty) != 0 {
		t.Fatalf("expected empty result for nil input, got %+v", empty)
	}
}
