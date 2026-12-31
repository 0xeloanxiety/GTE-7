package httpapi

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
	"sync"
)

const (
	roomCodeAlphabet  = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	roomCodeLength    = 6
	maxPartyPlayers   = 10
	maxCodeAttempts   = 32
)

// RoomInfo summarizes the public lobby state of a Party Room (SPEC.md §8).
type RoomInfo struct {
	RoomCode        string `json:"roomCode"`
	State           string `json:"state"`
	CompetitorCount int    `json:"competitorCount"`
	MaxCompetitors  int    `json:"maxCompetitors"`
	Joinable        bool   `json:"joinable"`
}

// RoomService abstracts Party Room creation and inspection so REST handlers
// stay decoupled from the live WebSocket Room manager introduced in M4.
type RoomService interface {
	CreatePartyRoom() (string, error)
	GetPartyRoom(roomCode string) (RoomInfo, bool)
}

// MemoryRoomRegistry is an in-memory RoomService backing POST /api/rooms and
// GET /api/rooms/{code} until M4 wires the live Room actor manager.
type MemoryRoomRegistry struct {
	mu    sync.RWMutex
	rooms map[string]RoomInfo
}

// NewMemoryRoomRegistry returns an empty thread-safe MemoryRoomRegistry.
func NewMemoryRoomRegistry() *MemoryRoomRegistry {
	return &MemoryRoomRegistry{
		rooms: make(map[string]RoomInfo),
	}
}

// CreatePartyRoom allocates a unique 6-character uppercase Party Room code.
func (m *MemoryRoomRegistry) CreatePartyRoom() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for i := 0; i < maxCodeAttempts; i++ {
		code, err := GenerateRoomCode()
		if err != nil {
			return "", err
		}
		if _, exists := m.rooms[code]; exists {
			continue
		}
		m.rooms[code] = RoomInfo{
			RoomCode:        code,
			State:           "LOBBY",
			CompetitorCount: 0,
			MaxCompetitors:  maxPartyPlayers,
			Joinable:        true,
		}
		return code, nil
	}
	return "", fmt.Errorf("failed to allocate unique room code after %d attempts", maxCodeAttempts)
}

// GetPartyRoom looks up a Party Room case-insensitively by room code.
func (m *MemoryRoomRegistry) GetPartyRoom(roomCode string) (RoomInfo, bool) {
	code := strings.ToUpper(strings.TrimSpace(roomCode))
	m.mu.RLock()
	info, ok := m.rooms[code]
	m.mu.RUnlock()
	return info, ok
}

// GenerateRoomCode returns a 6-character code drawn uniformly from SPEC.md §7's
// unambiguous uppercase alphabet using crypto/rand.
func GenerateRoomCode() (string, error) {
	maxIdx := big.NewInt(int64(len(roomCodeAlphabet)))
	out := make([]byte, roomCodeLength)
	for i := range out {
		n, err := rand.Int(rand.Reader, maxIdx)
		if err != nil {
			return "", fmt.Errorf("generate room code: %w", err)
		}
		out[i] = roomCodeAlphabet[n.Int64()]
	}
	return string(out), nil
}
