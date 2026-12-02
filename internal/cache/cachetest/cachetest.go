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

	// Down makes every call fail, to test behaviour without a cache.
	Down bool
}

type session struct {
	userId, current string
	expires         time.Time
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

func (m *Memory) CreateSession(_ context.Context, sid, userId, refreshHash string, ttl time.Duration) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	m.sessions[sid] = session{userId: userId, current: refreshHash, expires: time.Now().Add(ttl)}
	return nil
}

func (m *Memory) RotateSession(_ context.Context, sid, oldHash, newHash string, ttl time.Duration) (string, error) {
	unlock, err := m.lock()
	if err != nil {
		return "", err
	}
	defer unlock()
	s, ok := m.sessions[sid]
	if !ok || time.Now().After(s.expires) {
		return "", cache.ErrSessionNotFound
	}
	if s.current != oldHash {
		delete(m.sessions, sid)
		return "", cache.ErrRefreshReused
	}
	s.current, s.expires = newHash, time.Now().Add(ttl)
	m.sessions[sid] = s
	return s.userId, nil
}

func (m *Memory) SessionExists(_ context.Context, sid string) (bool, error) {
	unlock, err := m.lock()
	if err != nil {
		return false, err
	}
	defer unlock()
	s, ok := m.sessions[sid]
	return ok && time.Now().Before(s.expires), nil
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
