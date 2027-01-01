package web

import (
	"net"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/time/rate"
)

const (
	maxIPRateLimiterEntries = 10000
	ipRateLimiterIdleTTL    = 15 * time.Minute
)

func normalizeLimiterKey(key string) string {
	ip := net.ParseIP(key)
	if ip == nil {
		return key
	}
	if ip4 := ip.To4(); ip4 != nil {
		return ip4.String()
	}
	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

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
	key := normalizeLimiterKey(ip)
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if e, ok := l.entries[key]; ok {
		e.lastSeen = now
		return e.limiter
	}
	if len(l.entries) >= maxIPRateLimiterEntries {
		cutoff := now.Add(-ipRateLimiterIdleTTL)
		for k, e := range l.entries {
			if e.lastSeen.Before(cutoff) {
				delete(l.entries, k)
			}
		}
		if len(l.entries) >= maxIPRateLimiterEntries {
			var oldestKey string
			var oldestTime time.Time
			for k, e := range l.entries {
				if oldestKey == "" || e.lastSeen.Before(oldestTime) {
					oldestKey = k
					oldestTime = e.lastSeen
				}
			}
			if oldestKey != "" {
				delete(l.entries, oldestKey)
			}
		}
	}
	e := &loginEntry{
		limiter:  rate.NewLimiter(rate.Every(l.interval), l.burst),
		lastSeen: now,
	}
	l.entries[key] = e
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
				if time.Since(e.lastSeen) > ipRateLimiterIdleTTL {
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
