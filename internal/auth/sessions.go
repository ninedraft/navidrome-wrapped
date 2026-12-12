package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"maps"
	"net/http"
	"sync"
	"time"
)

const (
	cookieName      = "__Host-wrapped-session"
	sessionLifetime = time.Hour
	tokenSize       = 32
)

type session struct {
	username string
	expiry   time.Time
}

type sessions struct {
	mu      sync.Mutex
	entries map[[sha256.Size]byte]session
}

func (s *sessions) start(ctx context.Context) func() {
	ctx, cancel := context.WithCancel(ctx)
	ticker := time.NewTicker(time.Minute)
	var worker sync.WaitGroup
	worker.Go(func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.mu.Lock()
				now := time.Now()
				maps.DeleteFunc(s.entries, func(_ [sha256.Size]byte, entry session) bool {
					return !now.Before(entry.expiry)
				})
				s.mu.Unlock()
			}
		}
	})
	return func() {
		cancel()
		worker.Wait()
	}
}

func (s *sessions) create(username string) string {
	var token [tokenSize]byte
	rand.Read(token[:])
	digest := sha256.Sum256(token[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries[digest] = session{username: username, expiry: time.Now().Add(sessionLifetime)}
	return base64.RawURLEncoding.EncodeToString(token[:])
}

func cookieDigest(r *http.Request) ([sha256.Size]byte, bool) {
	cookie, err := r.Cookie(cookieName)
	if err != nil || len(cookie.Value) != base64.RawURLEncoding.EncodedLen(tokenSize) {
		return [sha256.Size]byte{}, false
	}
	var token [tokenSize]byte
	n, err := base64.RawURLEncoding.Strict().Decode(token[:], []byte(cookie.Value))
	if err != nil || n != tokenSize {
		return [sha256.Size]byte{}, false
	}
	return sha256.Sum256(token[:]), true
}

func (s *sessions) username(r *http.Request) string {
	digest, ok := cookieDigest(r)
	if !ok {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry, ok := s.entries[digest]; ok && time.Now().Before(entry.expiry) {
		return entry.username
	}
	return ""
}

func (s *sessions) revoke(r *http.Request) {
	if digest, ok := cookieDigest(r); ok {
		s.mu.Lock()
		delete(s.entries, digest)
		s.mu.Unlock()
	}
}

func setSessionCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: value, MaxAge: maxAge, Path: "/",
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}
