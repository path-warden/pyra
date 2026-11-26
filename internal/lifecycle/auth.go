// Package lifecycle contains operational controls for the intelligence plane.
package lifecycle

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/chasedputnam/pyra/internal/statepath"
)

type TokenStore struct {
	path string
	mu   sync.Mutex
}
type tokenRecord struct {
	hash      string
	expiresAt time.Time
}
type AuthState struct {
	Authenticated bool       `json:"authenticated"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
}

func NewTokenStore(path string) *TokenStore { return &TokenStore{path: path} }
func (s *TokenStore) Issue(ttl time.Duration) (string, time.Time, error) {
	if ttl <= 0 {
		return "", time.Time{}, errors.New("token ttl must be positive")
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	exp := time.Now().UTC().Add(ttl)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.save(tokenRecord{hash: hashToken(token), expiresAt: exp}); err != nil {
		return "", time.Time{}, err
	}
	return token, exp, nil
}
func (s *TokenStore) Validate(token string, at ...time.Time) bool {
	if token == "" {
		return false
	}
	now := time.Now().UTC()
	if len(at) > 0 {
		now = at[0]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.load()
	return err == nil && r.hash == hashToken(token) && now.Before(r.expiresAt)
}
func (s *TokenStore) Revoke() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := statepath.Remove(s.path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
func (s *TokenStore) State(at ...time.Time) AuthState {
	now := time.Now().UTC()
	if len(at) > 0 {
		now = at[0]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.load()
	if err != nil || !now.Before(r.expiresAt) {
		return AuthState{}
	}
	e := r.expiresAt
	return AuthState{Authenticated: true, ExpiresAt: &e}
}
func hashToken(v string) string {
	h := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// Authenticator is the high-level remote-service authentication lifecycle.
type Authenticator struct{ Store *TokenStore }

func NewAuthenticator(path string) *Authenticator { return &Authenticator{Store: NewTokenStore(path)} }
func (a *Authenticator) Login(ttl time.Duration) (string, time.Time, error) {
	return a.Store.Issue(ttl)
}
func (a *Authenticator) Logout() error { return a.Store.Revoke() }
func (a *Authenticator) Validate(token string, at ...time.Time) bool {
	return a.Store.Validate(token, at...)
}
func (a *Authenticator) Identity(at ...time.Time) AuthState { return a.Store.State(at...) }
func (s *TokenStore) load() (tokenRecord, error) {
	info, e := os.Stat(s.path)
	if e != nil {
		return tokenRecord{}, e
	}
	if info.Mode().Perm() != 0600 {
		return tokenRecord{}, errors.New("credential file permissions must be 0600")
	}
	b, e := os.ReadFile(s.path)
	if e != nil {
		return tokenRecord{}, e
	}
	var r struct {
		Hash      string    `json:"hash"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if e = json.Unmarshal(b, &r); e != nil {
		return tokenRecord{}, e
	}
	return tokenRecord{hash: r.Hash, expiresAt: r.ExpiresAt}, nil
}
func (s *TokenStore) save(r tokenRecord) error {
	return writePrivateJSON(s.path, struct {
		Hash      string    `json:"hash"`
		ExpiresAt time.Time `json:"expires_at"`
	}{r.hash, r.expiresAt})
}
