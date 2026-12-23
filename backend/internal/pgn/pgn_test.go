package pgn

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// sampleRapidPGN is a realistic 16-move Chess.com Rapid game carrying
// identifying headers, raw [Termination], and per-ply [%clk] annotations.
const sampleRapidPGN = `[Event "Live Chess"]
[Site "Chess.com"]
[Date "2026.12.10"]
[Round "-"]
[White "SecretPlayerOne"]
[Black "SecretPlayerTwo"]
[Result "1-0"]
[WhiteElo "1420"]
[BlackElo "1395"]
[TimeControl "600"]
[Termination "SecretPlayerOne won by resignation"]
[Link "https://www.chess.com/game/live/987654321"]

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
15. a4 {[%clk 0:08:40.0]} 15... c5 {[%clk 0:08:35.5]}
16. d5 {[%clk 0:08:30.0]} 16... c4 {[%clk 0:08:28.0]} 1-0
`

func validRawGame(pgnText string) RawGame {
	return RawGame{
		URL:         "https://www.chess.com/game/live/987654321",
		TimeClass:   "rapid",
		Rules:       "chess",
		Rated:       true,
		TimeControl: "600",
		WhiteRating: 1420,
		BlackRating: 1395,
		PGN:         pgnText,
	}
}

func TestSanitizeValidGameStripsUsernamesAndTracksClocks(t *testing.T) {
	got, err := Sanitize(validRawGame(sampleRapidPGN))
	if err != nil {
		t.Fatalf("Sanitize failed: %v", err)
	}

	if got.EloBucket != "1200_1600" {
		t.Fatalf("bucket = %q, want 1200_1600", got.EloBucket)
	}
	if got.InitialClockSec != 600 {
		t.Fatalf("initialClockSec = %d, want 600", got.InitialClockSec)
	}
	if got.Result != "WHITE_WIN" {
		t.Fatalf("result = %q, want WHITE_WIN", got.Result)
	}
	if got.TerminationReason != "resignation" {
		t.Fatalf("termination = %q, want resignation", got.TerminationReason)
	}
	if got.MoveCount != 16 || len(got.Moves) != 32 {
		t.Fatalf("got MoveCount=%d len(Moves)=%d, want 16 / 32", got.MoveCount, len(got.Moves))
	}

	// Ply 0 (1. e4): White clock drops, Black stays at initial 600.0.
	if got.Moves[0] != (Ply{SAN: "e4", WhiteClockSec: 598.2, BlackClockSec: 600.0}) {
		t.Fatalf("unexpected ply 0: %+v", got.Moves[0])
	}
	// Ply 1 (1... e5): White clock stays 598.2, Black drops to 597.1.
	if got.Moves[1] != (Ply{SAN: "e5", WhiteClockSec: 598.2, BlackClockSec: 597.1}) {
		t.Fatalf("unexpected ply 1: %+v", got.Moves[1])
	}
	// Castling ply (5. O-O -> index 8).
	if got.Moves[8].SAN != "O-O" {
		t.Fatalf("expected O-O at ply index 8, got %q", got.Moves[8].SAN)
	}

	// Strict anti-leak verification on serialized move JSON and termination reason.
	movesJSON, err := json.Marshal(got.Moves)
	if err != nil {
		t.Fatalf("marshal moves: %v", err)
	}
	combined := string(movesJSON) + " " + got.TerminationReason + " " + got.Result
	for _, secret := range []string{"SecretPlayerOne", "SecretPlayerTwo", "WhiteElo", "BlackElo", "clk"} {
		if strings.Contains(combined, secret) {
			t.Fatalf("sanitized payload leaked forbidden substring %q", secret)
		}
	}
}

func TestSanitizeExact15MovesAndIncrementTimeControl(t *testing.T) {
	pgn15 := strings.Replace(sampleRapidPGN, "16. d5 {[%clk 0:08:30.0]} 16... c4 {[%clk 0:08:28.0]} ", "", 1)
	raw := validRawGame(pgn15)
	raw.TimeControl = "900+10"
	raw.WhiteRating = 1550
	raw.BlackRating = 1400 // exactly 150 diff allowed

	got, err := Sanitize(raw)
	if err != nil {
		t.Fatalf("expected 15-move increment game with diff=150 to pass, got: %v", err)
	}
	if got.InitialClockSec != 900 || got.MoveCount != 15 || len(got.Moves) != 30 {
		t.Fatalf("unexpected game stats: initial=%d moves=%d plies=%d", got.InitialClockSec, got.MoveCount, len(got.Moves))
	}
	// Black hasn't moved on ply 0 so Black's clock starts at 900.0.
	if got.Moves[0].BlackClockSec != 900.0 {
		t.Fatalf("expected initial Black clock 900.0, got %v", got.Moves[0].BlackClockSec)
	}
}

func TestSanitizeRejections(t *testing.T) {
	t.Run("missing clk rejected", func(t *testing.T) {
		noClk := strings.Replace(sampleRapidPGN, "{[%clk 0:09:44.0]}", "", 1)
		_, err := Sanitize(validRawGame(noClk))
		if !errors.Is(err, ErrMissingClock) {
			t.Fatalf("expected ErrMissingClock, got: %v", err)
		}
	})

	t.Run("rating diff over 150 rejected", func(t *testing.T) {
		raw := validRawGame(sampleRapidPGN)
		raw.WhiteRating = 1551
		raw.BlackRating = 1400
		_, err := Sanitize(raw)
		if !errors.Is(err, ErrInvalidMetadata) {
			t.Fatalf("expected ErrInvalidMetadata, got: %v", err)
		}
	})

	t.Run("fewer than 15 moves rejected", func(t *testing.T) {
		shortPGN := strings.Replace(sampleRapidPGN,
			"15. a4 {[%clk 0:08:40.0]} 15... c5 {[%clk 0:08:35.5]}\n16. d5 {[%clk 0:08:30.0]} 16... c4 {[%clk 0:08:28.0]} ",
			"", 1)
		_, err := Sanitize(validRawGame(shortPGN))
		if !errors.Is(err, ErrTooShort) {
			t.Fatalf("expected ErrTooShort, got: %v", err)
		}
	})

	t.Run("non-rapid unrated non-chess rejected", func(t *testing.T) {
		for _, mutate := range []func(*RawGame){
			func(r *RawGame) { r.TimeClass = "blitz" },
			func(r *RawGame) { r.Rules = "chess960" },
			func(r *RawGame) { r.Rated = false },
			func(r *RawGame) { r.WhiteRating = 399 },
			func(r *RawGame) { r.BlackRating = 2601 },
		} {
			raw := validRawGame(sampleRapidPGN)
			mutate(&raw)
			if _, err := Sanitize(raw); !errors.Is(err, ErrInvalidMetadata) {
				t.Fatalf("expected ErrInvalidMetadata, got: %v", err)
			}
		}
	})

	t.Run("FEN and SetUp tags rejected", func(t *testing.T) {
		withFEN := "[SetUp \"1\"]\n[FEN \"rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1\"]\n" + sampleRapidPGN
		_, err := Sanitize(validRawGame(withFEN))
		if !errors.Is(err, ErrNonStandardStart) {
			t.Fatalf("expected ErrNonStandardStart, got: %v", err)
		}
	})

	t.Run("unknown termination does not leak username in error", func(t *testing.T) {
		weird := strings.Replace(sampleRapidPGN, "SecretPlayerOne won by resignation", "SecretPlayerOne won by mystery", 1)
		_, err := Sanitize(validRawGame(weird))
		if !errors.Is(err, ErrUnrecognizedTermination) {
			t.Fatalf("expected ErrUnrecognizedTermination, got: %v", err)
		}
		if strings.Contains(err.Error(), "SecretPlayerOne") {
			t.Fatalf("error message leaked username: %v", err)
		}
	})

	t.Run("illegal move rejected", func(t *testing.T) {
		illegal := strings.Replace(sampleRapidPGN, "1. e4 ", "1. e5 ", 1)
		if _, err := Sanitize(validRawGame(illegal)); err == nil {
			t.Fatal("expected illegal move PGN to fail")
		}
	})
}

func TestMapTerminationAndBucketsAndInitialClock(t *testing.T) {
	termCases := []struct {
		raw  string
		want string
	}{
		{"Alice won by checkmate", "checkmate"},
		{"Bob won by resignation", "resignation"},
		{"Carol won on time", "timeout"},
		{"Game drawn by stalemate", "stalemate"},
		{"Game drawn by repetition", "repetition"},
		{"Game drawn by insufficient material", "insufficient"},
		{"Game drawn by timeout vs insufficient material", "insufficient"},
		{"Game drawn by agreement", "agreement"},
		{"Game drawn by 50-move rule", "fifty_move"},
		{"Dave won - game abandoned", "abandoned"},
	}
	for _, tc := range termCases {
		got, err := MapTermination(tc.raw)
		if err != nil || got != tc.want {
			t.Fatalf("MapTermination(%q) = (%q, %v), want %q", tc.raw, got, err, tc.want)
		}
	}

	bucketCases := []struct {
		w, b int
		want string
	}{
		{400, 400, "400_800"},
		{799, 799, "400_800"},
		{800, 800, "800_1200"},
		{1200, 1200, "1200_1600"},
		{1600, 1600, "1600_2000"},
		{2000, 2000, "2000_2600"},
		{2600, 2600, "2000_2600"},
	}
	for _, tc := range bucketCases {
		got, err := BucketFor(tc.w, tc.b)
		if err != nil || got != tc.want {
			t.Fatalf("BucketFor(%d, %d) = (%q, %v), want %q", tc.w, tc.b, got, err, tc.want)
		}
	}

	if _, err := ParseInitialClockSec("1/86400"); err == nil {
		t.Fatal("expected daily time_control to be rejected")
	}
	if _, err := ParseInitialClockSec("900+bad"); err == nil {
		t.Fatal("expected malformed increment to be rejected")
	}
	if _, err := ParseClockSec("0:60:00"); err == nil {
		t.Fatal("expected invalid minutes to be rejected")
	}
}
