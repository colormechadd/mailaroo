package web

import (
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/time/rate"
)

type loginEntry struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

type ipRateLimiter struct {
	mu       sync.Mutex
	entries  map[string]*loginEntry
	interval time.Duration
	burst    int
	stop     chan struct{}
	stopOnce sync.Once
}

func newIPRateLimiter(interval time.Duration, burst int) *ipRateLimiter {
	l := &ipRateLimiter{
		entries:  make(map[string]*loginEntry),
		interval: interval,
		burst:    burst,
		stop:     make(chan struct{}),
	}
	go l.cleanup()
	return l
}

func (l *ipRateLimiter) Limiter(ip string) *rate.Limiter {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e, ok := l.entries[ip]; ok {
		e.lastSeen = time.Now()
		return e.limiter
	}
	e := &loginEntry{
		limiter:  rate.NewLimiter(rate.Every(l.interval), l.burst),
		lastSeen: time.Now(),
	}
	l.entries[ip] = e
	return e.limiter
}

func (l *ipRateLimiter) Allow(ip string) bool {
	return l.Limiter(ip).Allow()
}

func (l *ipRateLimiter) Tokens(ip string) float64 {
	return l.Limiter(ip).Tokens()
}

func (l *ipRateLimiter) cleanup() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			l.mu.Lock()
			for ip, e := range l.entries {
				if time.Since(e.lastSeen) > time.Hour {
					delete(l.entries, ip)
				}
			}
			l.mu.Unlock()
		case <-l.stop:
			return
		}
	}
}

func (l *ipRateLimiter) Close() {
	l.stopOnce.Do(func() {
		close(l.stop)
	})
}

type pendingTOTPSetup struct {
	secret  string
	expires time.Time
}

type pendingTOTPStore struct {
	mu       sync.Mutex
	entries  map[uuid.UUID]pendingTOTPSetup
	stop     chan struct{}
	stopOnce sync.Once
}

func newPendingTOTPStore() *pendingTOTPStore {
	p := &pendingTOTPStore{
		entries: make(map[uuid.UUID]pendingTOTPSetup),
		stop:    make(chan struct{}),
	}
	go p.cleanup()
	return p
}

func (p *pendingTOTPStore) Set(userID uuid.UUID, secret string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.entries[userID] = pendingTOTPSetup{
		secret:  secret,
		expires: time.Now().Add(10 * time.Minute),
	}
}

func (p *pendingTOTPStore) Get(userID uuid.UUID) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.entries[userID]
	if !ok || time.Now().After(entry.expires) {
		delete(p.entries, userID)
		return "", false
	}
	return entry.secret, true
}

func (p *pendingTOTPStore) Delete(userID uuid.UUID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.entries, userID)
}

func (p *pendingTOTPStore) cleanup() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			p.mu.Lock()
			now := time.Now()
			for id, entry := range p.entries {
				if now.After(entry.expires) {
					delete(p.entries, id)
				}
			}
			p.mu.Unlock()
		case <-p.stop:
			return
		}
	}
}

func (p *pendingTOTPStore) Close() {
	p.stopOnce.Do(func() {
		close(p.stop)
	})
}
