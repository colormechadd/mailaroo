package pipeline

import (
	"context"
	"net"
	"time"

	"golang.org/x/time/rate"
)

const maxRateLimitEntries = 50000

// rateLimitKey normalizes IPv4/IPv6 addresses for rate-limit accounting.
// IPv6 clients are bucketed by /64 prefix to prevent trivial rotation bypasses
// and unbounded memory growth from a single /64 allocation.
func rateLimitKey(ip net.IP) string {
	if ip == nil {
		return ""
	}
	if ip4 := ip.To4(); ip4 != nil {
		return ip4.String()
	}
	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

func CheckRateLimit(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
	if ictx.RemoteIP == nil || ictx.RemoteIP.IsLoopback() {
		return StatusSkipped, nil, nil
	}

	rc := p.cfg.RateLimit
	if rc.SMTPConnectionsPerMinute <= 0 {
		return StatusSkipped, nil, nil
	}

	ip := rateLimitKey(ictx.RemoteIP)

	p.mu.Lock()
	now := time.Now()
	limiter, ok := p.limiters[ip]
	if ok {
		p.limiterLastSeen[ip] = now
	} else {
		p.cleanupTick++
		if p.cleanupTick >= limiterCleanupInterval || len(p.limiters) >= maxRateLimitEntries {
			p.cleanupTick = 0
			threshold := now.Add(-limiterStaleAge)
			for k, last := range p.limiterLastSeen {
				if last.Before(threshold) {
					delete(p.limiters, k)
					delete(p.limiterLastSeen, k)
					delete(p.violations, k)
				}
			}
			// Hard cap: evict oldest entry if still full
			if len(p.limiters) >= maxRateLimitEntries {
				var oldestKey string
				var oldestTime time.Time
				for k, last := range p.limiterLastSeen {
					if oldestKey == "" || last.Before(oldestTime) {
						oldestKey = k
						oldestTime = last
					}
				}
				if oldestKey != "" {
					delete(p.limiters, oldestKey)
					delete(p.limiterLastSeen, oldestKey)
					delete(p.violations, oldestKey)
				}
			}
		}

		r := rate.Every(time.Minute / time.Duration(rc.SMTPConnectionsPerMinute))
		limiter = rate.NewLimiter(r, rc.SMTPConnectionsPerMinute)
		p.limiters[ip] = limiter
		p.limiterLastSeen[ip] = now
	}
	p.mu.Unlock()

	if !limiter.Allow() {
		p.mu.Lock()
		p.violations[ip]++
		violations := p.violations[ip]
		p.mu.Unlock()

		p.logger.Warn("rate limit exceeded", "ip", ip, "violations", violations)

		if rc.SMTPAutoBlockThreshold > 0 && violations >= rc.SMTPAutoBlockThreshold {
			until := time.Now().Add(rc.SMTPAutoBlockDuration)
			if err := p.db.AddIPBlock(ctx, ictx.RemoteIP, "auto-blocked: rate limit exceeded", &until); err != nil {
				p.logger.Error("failed to auto-block ip", "ip", ip, "error", err)
			} else {
				p.logger.Warn("ip auto-blocked", "ip", ip, "until", until)
				p.mu.Lock()
				delete(p.violations, ip)
				p.mu.Unlock()
			}
		}

		return StatusFail, nil, &RejectError{
			Code:    421,
			Message: "Too many connections from your IP, please try again later",
		}
	}

	return StatusPass, nil, nil
}
