package gateway

import (
	"sync"
	"time"
)

// loginLimiter giới hạn số lần đăng nhập sai theo IP trong một cửa sổ thời gian.
type loginLimiter struct {
	mu       sync.Mutex
	attempts map[string]*limitEntry
	max      int
	window   time.Duration
}

type limitEntry struct {
	count   int
	resetAt time.Time
}

func newLoginLimiter(max int, window time.Duration) *loginLimiter {
	return &loginLimiter{attempts: map[string]*limitEntry{}, max: max, window: window}
}

func (l *loginLimiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.attempts[key]
	if !ok || time.Now().After(e.resetAt) {
		return true
	}
	return e.count < l.max
}

func (l *loginLimiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.attempts) > 1024 {
		for k, e := range l.attempts {
			if now.After(e.resetAt) {
				delete(l.attempts, k)
			}
		}
	}
	e, ok := l.attempts[key]
	if !ok || now.After(e.resetAt) {
		l.attempts[key] = &limitEntry{count: 1, resetAt: now.Add(l.window)}
		return
	}
	e.count++
}

func (l *loginLimiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, key)
}
