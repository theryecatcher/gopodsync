package auth

import (
	"sync"
	"time"
)

// RateLimiter is a token bucket per key that only failures drain.
type RateLimiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
	burst   float64
	refill  float64 // tokens per second
	now     func() time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

// NewRateLimiter allows burst failures per key, refilled over per.
func NewRateLimiter(burst int, per time.Duration) *RateLimiter {
	return &RateLimiter{
		buckets: map[string]*bucket{},
		burst:   float64(burst),
		refill:  float64(burst) / per.Seconds(),
		now:     time.Now,
	}
}

// maxKeys bounds memory under keys rotated by an attacker.
const maxKeys = 10000

func (l *RateLimiter) tokens(b *bucket, now time.Time) float64 {
	return min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.refill)
}

// Allow reports whether key may attempt to authenticate. It never allocates.
func (l *RateLimiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	return !ok || l.tokens(b, l.now()) >= 1
}

// Fail records a failed attempt for key.
func (l *RateLimiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= maxKeys {
			l.evict(now)
		}
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	b.tokens = max(0, l.tokens(b, now)-1)
	b.last = now
}

// evict drops refilled buckets, or an arbitrary one when none has refilled.
func (l *RateLimiter) evict(now time.Time) {
	for k, b := range l.buckets {
		if l.tokens(b, now) >= l.burst {
			delete(l.buckets, k)
		}
	}
	for k := range l.buckets {
		if len(l.buckets) < maxKeys {
			break
		}
		delete(l.buckets, k)
	}
}
