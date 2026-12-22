package config

import (
	"strings"
	"testing"
	"time"
)

func mapLookup(values map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := values[k]
		return v, ok
	}
}

func baseEnv() map[string]string {
	return map[string]string{
		"JWT_SECRET":         "test-jwt-secret",
		"GUEST_TOKEN_SECRET": "test-guest-secret",
	}
}

func TestLoadFromDefaults(t *testing.T) {
	cfg, err := LoadFrom(mapLookup(baseEnv()))
	if err != nil {
		t.Fatalf("expected defaults to load cleanly, got error: %v", err)
	}

	if cfg.Port != 8080 || cfg.Addr() != ":8080" {
		t.Fatalf("unexpected port/addr: %d / %s", cfg.Port, cfg.Addr())
	}
	if cfg.JWTTTL() != 168*time.Hour {
		t.Fatalf("unexpected JWTTTL: %v", cfg.JWTTTL())
	}
	if cfg.IngestInterval() != 6*time.Hour {
		t.Fatalf("unexpected IngestInterval: %v", cfg.IngestInterval())
	}
	if cfg.RoundDuration() != 100*time.Second || cfg.RevealDuration() != 8*time.Second {
		t.Fatalf("unexpected durations: round=%v reveal=%v", cfg.RoundDuration(), cfg.RevealDuration())
	}
	if cfg.ReconnectGrace() != 12*time.Second || cfg.LobbyEmptyCleanup() != 60*time.Second {
		t.Fatalf("unexpected grace/cleanup: grace=%v cleanup=%v", cfg.ReconnectGrace(), cfg.LobbyEmptyCleanup())
	}
	if len(cfg.CORSAllowedOrigins) != 1 || cfg.CORSAllowedOrigins[0] != "http://localhost:5173" {
		t.Fatalf("unexpected CORS origins: %v", cfg.CORSAllowedOrigins)
	}
	if cfg.ScoringK != 400 || cfg.ScoringP != 2.0 || cfg.DrawDelta != 75 {
		t.Fatalf("unexpected scoring defaults: K=%v P=%v delta=%d", cfg.ScoringK, cfg.ScoringP, cfg.DrawDelta)
	}
	if cfg.GlickoMinRating != 400 || cfg.GlickoMaxRating != 4000 || cfg.GlickoRDMin != 65 || cfg.GlickoProvisionalRD != 110 || cfg.GlickoTau != 0.5 {
		t.Fatalf("unexpected glicko defaults: %+v", cfg)
	}
}

func TestLoadFromOverrides(t *testing.T) {
	env := baseEnv()
	env["PORT"] = "9090"
	env["CORS_ALLOWED_ORIGINS"] = "https://a.example, https://b.example ,"
	env["INGEST_INTERVAL_HOURS"] = "0"
	env["SCORING_K"] = "350.5"
	env["DRAW_DELTA"] = "0"

	cfg, err := LoadFrom(mapLookup(env))
	if err != nil {
		t.Fatalf("expected overrides to load cleanly, got error: %v", err)
	}
	if cfg.Port != 9090 {
		t.Fatalf("expected port 9090, got %d", cfg.Port)
	}
	if cfg.IngestIntervalHours != 0 || cfg.IngestInterval() != 0 {
		t.Fatalf("expected ingest interval 0 to disable ticker, got %v", cfg.IngestInterval())
	}
	if len(cfg.CORSAllowedOrigins) != 2 || cfg.CORSAllowedOrigins[1] != "https://b.example" {
		t.Fatalf("unexpected parsed CORS origins: %v", cfg.CORSAllowedOrigins)
	}
	if cfg.ScoringK != 350.5 || cfg.DrawDelta != 0 {
		t.Fatalf("unexpected scoring overrides: K=%v delta=%d", cfg.ScoringK, cfg.DrawDelta)
	}
}

func TestLoadFromValidationErrors(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(map[string]string)
		wantErr string
	}{
		{
			name:    "missing jwt secret",
			mutate:  func(e map[string]string) { delete(e, "JWT_SECRET") },
			wantErr: "JWT_SECRET is required",
		},
		{
			name:    "blank guest secret",
			mutate:  func(e map[string]string) { e["GUEST_TOKEN_SECRET"] = "   " },
			wantErr: "GUEST_TOKEN_SECRET is required",
		},
		{
			name:    "invalid port",
			mutate:  func(e map[string]string) { e["PORT"] = "70000" },
			wantErr: "PORT must be between 1 and 65535",
		},
		{
			name:    "non-integer port",
			mutate:  func(e map[string]string) { e["PORT"] = "abc" },
			wantErr: "PORT must be an integer",
		},
		{
			name:    "nan float rejected",
			mutate:  func(e map[string]string) { e["SCORING_P"] = "NaN" },
			wantErr: "SCORING_P must be a finite number",
		},
		{
			name:    "inf float rejected",
			mutate:  func(e map[string]string) { e["GLICKO_TAU"] = "+Inf" },
			wantErr: "GLICKO_TAU must be a finite number",
		},
		{
			name: "max rating must exceed min",
			mutate: func(e map[string]string) {
				e["GLICKO_MIN_RATING"] = "2000"
				e["GLICKO_MAX_RATING"] = "1500"
			},
			wantErr: "GLICKO_MAX_RATING must be > GLICKO_MIN_RATING",
		},
		{
			name: "provisional rd below min",
			mutate: func(e map[string]string) {
				e["GLICKO_RD_MIN"] = "120"
				e["GLICKO_PROVISIONAL_RD"] = "100"
			},
			wantErr: "GLICKO_PROVISIONAL_RD must be >= GLICKO_RD_MIN",
		},
		{
			name:    "negative ingest interval",
			mutate:  func(e map[string]string) { e["INGEST_INTERVAL_HOURS"] = "-1" },
			wantErr: "INGEST_INTERVAL_HOURS must be >= 0",
		},
		{
			name:    "empty cors origins list",
			mutate:  func(e map[string]string) { e["CORS_ALLOWED_ORIGINS"] = " , , " },
			wantErr: "CORS_ALLOWED_ORIGINS must contain at least one origin",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := baseEnv()
			tc.mutate(env)
			_, err := LoadFrom(mapLookup(env))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %q", tc.wantErr, err.Error())
			}
		})
	}
}
