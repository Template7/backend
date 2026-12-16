// Package cachetest provides an in-memory cache.Interface for tests.
package cachetest

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/Template7/backend/internal/cache"
)

// ErrMiss is the same miss error the Redis client returns.
var ErrMiss = cache.ErrMiss

type Memory struct {
	mu       sync.Mutex
	codes    map[string]string
	failures map[string]entry
	sessions map[string]session
	statuses map[string]entry
	knownIps map[string]time.Time

	// Down makes every call fail, to test behaviour without a cache.
	Down bool
}

type session struct {
	userId, current, prev     string
	prevUntil, expires, endAt time.Time
}

type entry struct {
	n       int64
	expires time.Time
}

func (e entry) live() bool { return time.Now().Before(e.expires) }

var errDown = errors.New("cache down")

var _ cache.Interface = (*Memory)(nil)

func New() *Memory {
	return &Memory{
		codes:    map[string]string{},
		failures: map[string]entry{},
		sessions: map[string]session{},
		statuses: map[string]entry{},
		knownIps: map[string]time.Time{},
	}
}

func (m *Memory) lock() (func(), error) {
	m.mu.Lock()
	if m.Down {
		m.mu.Unlock()
		return nil, errDown
	}
	return m.mu.Unlock, nil
}

func (m *Memory) SetUserActivationCode(_ context.Context, userId string, code string) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	m.codes[userId] = code
	return nil
}

func (m *Memory) GetUserActivationCode(_ context.Context, userId string) (string, error) {
	unlock, err := m.lock()
	if err != nil {
		return "", err
	}
	defer unlock()
	code, ok := m.codes[userId]
	if !ok {
		return "", ErrMiss
	}
	return code, nil
}

func (m *Memory) DeleteUserActivationCode(_ context.Context, userId string) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	delete(m.codes, userId)
	return nil
}

// Has reports whether an activation code is stored for userId.
func (m *Memory) Has(userId string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.codes[userId]
	return ok
}

func (m *Memory) IncrLoginFailures(_ context.Context, key string, window time.Duration) (int64, error) {
	unlock, err := m.lock()
	if err != nil {
		return 0, err
	}
	defer unlock()
	c := m.failures[key]
	if !c.live() {
		c = entry{expires: time.Now().Add(window)}
	}
	c.n++
	m.failures[key] = c
	return c.n, nil
}

func (m *Memory) DecrLoginFailures(_ context.Context, key string) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if c := m.failures[key]; c.live() && c.n > 0 {
		c.n--
		m.failures[key] = c
	}
	return nil
}

func (m *Memory) RememberLoginIp(_ context.Context, key string, ttl time.Duration) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	m.knownIps[key] = time.Now().Add(ttl)
	return nil
}

func (m *Memory) IsKnownLoginIp(_ context.Context, key string) (bool, error) {
	unlock, err := m.lock()
	if err != nil {
		return false, err
	}
	defer unlock()
	return time.Now().Before(m.knownIps[key]), nil
}

func (m *Memory) CountRequest(ctx context.Context, key string, window time.Duration) (int64, error) {
	return m.IncrLoginFailures(ctx, "rate:"+key, window)
}

// LoginFailures returns the live count for key.
func (m *Memory) LoginFailures(key string) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.failures[key]; c.live() {
		return c.n
	}
	return 0
}

func (m *Memory) ResetLoginFailures(_ context.Context, key string) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	delete(m.failures, key)
	return nil
}

func (m *Memory) CreateSession(_ context.Context, sid, userId, refreshHash string, lim cache.SessionLimits) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	now := time.Now()
	m.sessions[sid] = session{userId: userId, current: refreshHash,
		expires: now.Add(min(lim.Idle, lim.Max)), endAt: now.Add(lim.Max)}
	return nil
}

func (m *Memory) live(sid string) (session, bool) {
	s, ok := m.sessions[sid]
	if !ok || time.Now().After(s.expires) {
		return session{}, false
	}
	return s, true
}

func (m *Memory) GetSessionUser(_ context.Context, sid string) (string, error) {
	unlock, err := m.lock()
	if err != nil {
		return "", err
	}
	defer unlock()
	s, ok := m.live(sid)
	if !ok {
		return "", cache.ErrSessionNotFound
	}
	return s.userId, nil
}

func (m *Memory) RotateSession(_ context.Context, sid, _, oldHash, newHash string, lim cache.SessionLimits, grace time.Duration) (cache.RotateResult, time.Duration, error) {
	unlock, err := m.lock()
	if err != nil {
		return 0, 0, err
	}
	defer unlock()
	now := time.Now()
	s, ok := m.live(sid)
	if ok && !now.Before(s.endAt) {
		delete(m.sessions, sid)
		ok = false
	}
	switch {
	case !ok:
		return 0, 0, cache.ErrSessionNotFound
	case s.current == oldHash:
		ttl := min(lim.Idle, s.endAt.Sub(now))
		s.prev, s.prevUntil, s.current = oldHash, now.Add(grace), newHash
		s.expires = now.Add(ttl)
		m.sessions[sid] = s
		return cache.Rotated, ttl, nil
	case s.prev == oldHash && s.current == newHash && !now.After(s.prevUntil):
		return cache.RetriedInGrace, s.expires.Sub(now), nil
	default:
		delete(m.sessions, sid)
		return 0, 0, cache.ErrRefreshReused
	}
}

func (m *Memory) SessionExists(_ context.Context, sid string) (bool, error) {
	unlock, err := m.lock()
	if err != nil {
		return false, err
	}
	defer unlock()
	_, ok := m.live(sid)
	return ok, nil
}

func (m *Memory) DeleteSession(_ context.Context, sid string) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	delete(m.sessions, sid)
	return nil
}

func (m *Memory) DeleteUserSessions(_ context.Context, userId string, keep string) (int, error) {
	unlock, err := m.lock()
	if err != nil {
		return 0, err
	}
	defer unlock()
	n := 0
	for sid, s := range m.sessions {
		if s.userId == userId && sid != keep {
			delete(m.sessions, sid)
			n++
		}
	}
	return n, nil
}

func (m *Memory) SetUserStatus(_ context.Context, userId string, status int32, ttl time.Duration) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	m.statuses[userId] = entry{n: int64(status), expires: time.Now().Add(ttl)}
	return nil
}

func (m *Memory) GetUserStatus(_ context.Context, userId string) (int32, error) {
	unlock, err := m.lock()
	if err != nil {
		return 0, err
	}
	defer unlock()
	e, ok := m.statuses[userId]
	if !ok || !e.live() {
		return 0, ErrMiss
	}
	return int32(e.n), nil
}

func (m *Memory) DeleteUserStatus(_ context.Context, userId string) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	delete(m.statuses, userId)
	return nil
}

func (m *Memory) Ping(_ context.Context) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	unlock()
	return nil
}
