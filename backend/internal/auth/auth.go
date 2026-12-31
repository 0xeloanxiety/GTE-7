// Package auth provides bcrypt password hashing and HMAC-SHA256 JWT signing
// and verification for registered Accounts and ephemeral Party Guests.
package auth

import (
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

const (
	// DefaultGuestTokenTTL defines how long an ephemeral Guest reconnect token stays valid.
	DefaultGuestTokenTTL = 24 * time.Hour

	tokenIssuer  = "guesstheelo"
	tokenAccount = "account"
	tokenGuest   = "guest"
)

var (
	// ErrInvalidToken indicates a malformed, untrusted, or wrong-type token.
	ErrInvalidToken = errors.New("invalid token")
	// ErrExpiredToken indicates a validly signed token has passed its expiration.
	ErrExpiredToken = errors.New("token expired")
	// ErrInvalidCredentials indicates a password did not match its stored bcrypt hash.
	ErrInvalidCredentials = errors.New("invalid credentials")
)

// AccountClaims represents the verified identity embedded in an Account JWT.
type AccountClaims struct {
	AccountID string
	Username  string
	ExpiresAt time.Time
}

// GuestClaims represents the verified ephemeral identity embedded in a Guest token.
type GuestClaims struct {
	GuestID     string
	RoomCode    string
	DisplayName string
	ExpiresAt   time.Time
}

type accountJWTClaims struct {
	Type     string `json:"typ"`
	Username string `json:"username"`
	jwt.RegisteredClaims
}

type guestJWTClaims struct {
	Type        string `json:"typ"`
	RoomCode    string `json:"roomCode"`
	DisplayName string `json:"displayName"`
	jwt.RegisteredClaims
}

// Service signs and verifies Account JWTs and Guest tokens with separate secrets.
type Service struct {
	jwtSecret   []byte
	guestSecret []byte
	jwtTTL      time.Duration
	guestTTL    time.Duration
	nowFn       func() time.Time
}

// NewService constructs a Service enforcing distinct secret parameters and positive TTLs.
func NewService(jwtSecret, guestSecret string, jwtTTL time.Duration) (*Service, error) {
	if strings.TrimSpace(jwtSecret) == "" {
		return nil, errors.New("JWT secret must not be empty")
	}
	if strings.TrimSpace(guestSecret) == "" {
		return nil, errors.New("guest token secret must not be empty")
	}
	if jwtTTL <= 0 {
		return nil, errors.New("JWT TTL must be positive")
	}

	return &Service{
		jwtSecret:   []byte(jwtSecret),
		guestSecret: []byte(guestSecret),
		jwtTTL:      jwtTTL,
		guestTTL:    DefaultGuestTokenTTL,
		nowFn:       func() time.Time { return time.Now().UTC() },
	}, nil
}

// HashPassword hashes password using bcrypt with DefaultCost.
func HashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(hash), nil
}

// VerifyPassword compares password against a stored bcrypt hash.
func VerifyPassword(hash, password string) error {
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)); err != nil {
		if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			return ErrInvalidCredentials
		}
		return fmt.Errorf("verify password: %w", err)
	}
	return nil
}

// SignAccountToken issues a signed HS256 JWT for an authenticated Account.
func (s *Service) SignAccountToken(accountID, username string) (string, error) {
	if strings.TrimSpace(accountID) == "" || strings.TrimSpace(username) == "" {
		return "", errors.New("accountID and username are required")
	}

	now := s.nowFn()
	claims := accountJWTClaims{
		Type:     tokenAccount,
		Username: username,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    tokenIssuer,
			Subject:   accountID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(s.jwtTTL)),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(s.jwtSecret)
	if err != nil {
		return "", fmt.Errorf("sign account token: %w", err)
	}
	return signed, nil
}

// VerifyAccountToken parses and validates an Account JWT.
func (s *Service) VerifyAccountToken(tokenStr string) (AccountClaims, error) {
	var claims accountJWTClaims
	if err := s.parseToken(tokenStr, s.jwtSecret, &claims); err != nil {
		return AccountClaims{}, err
	}
	// Reject wrong-purpose tokens even if both secrets were accidentally configured alike.
	if claims.Type != tokenAccount || claims.Subject == "" || claims.Username == "" {
		return AccountClaims{}, ErrInvalidToken
	}

	var exp time.Time
	if claims.ExpiresAt != nil {
		exp = claims.ExpiresAt.Time
	}
	return AccountClaims{
		AccountID: claims.Subject,
		Username:  claims.Username,
		ExpiresAt: exp,
	}, nil
}

// SignGuestToken issues an ephemeral HS256 token binding a Guest to a Party Room.
func (s *Service) SignGuestToken(guestID, roomCode, displayName string) (string, error) {
	if strings.TrimSpace(guestID) == "" || strings.TrimSpace(roomCode) == "" || strings.TrimSpace(displayName) == "" {
		return "", errors.New("guestID, roomCode, and displayName are required")
	}

	now := s.nowFn()
	claims := guestJWTClaims{
		Type:        tokenGuest,
		RoomCode:    strings.ToUpper(strings.TrimSpace(roomCode)),
		DisplayName: strings.TrimSpace(displayName),
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    tokenIssuer,
			Subject:   guestID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(s.guestTTL)),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(s.guestSecret)
	if err != nil {
		return "", fmt.Errorf("sign guest token: %w", err)
	}
	return signed, nil
}

// VerifyGuestToken parses and validates an ephemeral Guest reconnect token.
func (s *Service) VerifyGuestToken(tokenStr string) (GuestClaims, error) {
	var claims guestJWTClaims
	if err := s.parseToken(tokenStr, s.guestSecret, &claims); err != nil {
		return GuestClaims{}, err
	}
	if claims.Type != tokenGuest || claims.Subject == "" || claims.RoomCode == "" || claims.DisplayName == "" {
		return GuestClaims{}, ErrInvalidToken
	}

	var exp time.Time
	if claims.ExpiresAt != nil {
		exp = claims.ExpiresAt.Time
	}
	return GuestClaims{
		GuestID:     claims.Subject,
		RoomCode:    claims.RoomCode,
		DisplayName: claims.DisplayName,
		ExpiresAt:   exp,
	}, nil
}

// NewID generates a random RFC 4122 version-4 UUID string using crypto/rand.
func NewID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate uuid: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func (s *Service) parseToken(tokenStr string, secret []byte, claims jwt.Claims) error {
	if strings.TrimSpace(tokenStr) == "" {
		return ErrInvalidToken
	}

	parsed, err := jwt.ParseWithClaims(
		tokenStr,
		claims,
		func(_ *jwt.Token) (any, error) { return secret, nil },
		// Pin HS256 and issuer so algorithm-confusion tokens (e.g. "none") are rejected.
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(tokenIssuer),
		jwt.WithTimeFunc(s.nowFn),
	)
	if err != nil {
		if errors.Is(err, jwt.ErrTokenExpired) {
			return ErrExpiredToken
		}
		return fmt.Errorf("%w: %v", ErrInvalidToken, err)
	}
	if !parsed.Valid {
		return ErrInvalidToken
	}
	return nil
}
