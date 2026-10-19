package auth

import (
	"testing"
	"time"
)

func TestRateLimiterRefills(t *testing.T) {
	now := time.Unix(0, 0)
	l := NewRateLimiter(10, time.Minute)
	l.now = func() time.Time { return now }

	for range 10 {
		l.Fail("k")
	}
	if l.Allow("k") {
		t.Fatal("allowed after burst")
	}
	if !l.Allow("other") {
		t.Fatal("keys share a bucket")
	}
	now = now.Add(6 * time.Second)
	if !l.Allow("k") {
		t.Fatal("no token after one refill interval")
	}
	l.Fail("k")
	if l.Allow("k") {
		t.Fatal("refilled more than one token")
	}
}

func TestRateLimiterBounded(t *testing.T) {
	l := NewRateLimiter(10, time.Minute)
	for i := range maxKeys + 500 {
		l.Fail(string(rune(i)) + "user")
	}
	if n := len(l.buckets); n > maxKeys {
		t.Fatalf("%d buckets", n)
	}
	l.Allow("never seen")
	if _, ok := l.buckets["never seen"]; ok {
		t.Fatal("Allow allocated a bucket")
	}
}
