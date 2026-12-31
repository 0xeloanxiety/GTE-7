package httpapi

import (
	"errors"
	"net/http"
	"net/mail"
	"regexp"
	"strings"

	"github.com/0xeloanxiety/GTE-7/backend/internal/auth"
	"github.com/0xeloanxiety/GTE-7/backend/internal/store"
)

var usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9_]{3,20}$`)

type registerRequest struct {
	Username string `json:"username"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

type loginRequest struct {
	Login    string `json:"login"`
	Password string `json:"password"`
}

type authResponse struct {
	Token   string          `json:"token"`
	Account ownerAccountDTO `json:"account"`
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req registerRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "request body must be valid JSON")
		return
	}

	username := strings.TrimSpace(req.Username)
	email := strings.TrimSpace(req.Email)
	if !usernamePattern.MatchString(username) {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "username must be 3-20 alphanumeric or underscore characters")
		return
	}
	if !isValidEmail(email) {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "email must be a valid email address")
		return
	}
	if len(req.Password) < 8 || len(req.Password) > 72 {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "password must be between 8 and 72 bytes")
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.deps.Logger.Error("hash password failed", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not process registration")
		return
	}

	acct, err := s.deps.Accounts.Create(r.Context(), username, email, hash)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeError(w, http.StatusConflict, "CONFLICT", "username or email is already registered")
			return
		}
		s.deps.Logger.Error("create account failed", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not create account")
		return
	}

	token, err := s.deps.Auth.SignAccountToken(acct.ID, acct.Username)
	if err != nil {
		s.deps.Logger.Error("sign account token failed", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not issue auth token")
		return
	}

	writeJSON(w, http.StatusCreated, authResponse{
		Token:   token,
		Account: s.toOwnerAccountDTO(acct),
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "request body must be valid JSON")
		return
	}

	login := strings.TrimSpace(req.Login)
	if login == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "login and password are required")
		return
	}

	acct, err := s.deps.Accounts.GetByLogin(r.Context(), login)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "invalid login or password")
			return
		}
		s.deps.Logger.Error("login lookup failed", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not authenticate")
		return
	}

	if err := auth.VerifyPassword(acct.PasswordHash, req.Password); err != nil {
		if errors.Is(err, auth.ErrInvalidCredentials) {
			writeError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "invalid login or password")
			return
		}
		s.deps.Logger.Error("password verify failed", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not authenticate")
		return
	}

	token, err := s.deps.Auth.SignAccountToken(acct.ID, acct.Username)
	if err != nil {
		s.deps.Logger.Error("sign account token failed", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not issue auth token")
		return
	}

	writeJSON(w, http.StatusOK, authResponse{
		Token:   token,
		Account: s.toOwnerAccountDTO(acct),
	})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	token, present := extractBearerToken(r)
	if !present || token == "" {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "missing bearer token")
		return
	}

	claims, err := s.deps.Auth.VerifyAccountToken(token)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid or expired token")
		return
	}

	acct, err := s.deps.Accounts.GetByID(r.Context(), claims.AccountID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "account no longer exists")
			return
		}
		s.deps.Logger.Error("load account failed", "err", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "could not load account")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"account": s.toOwnerAccountDTO(acct),
	})
}

func isValidEmail(raw string) bool {
	if raw == "" || len(raw) > 255 {
		return false
	}
	parsed, err := mail.ParseAddress(raw)
	if err != nil || parsed.Address != raw {
		return false
	}
	return strings.Contains(parsed.Address, "@")
}
