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

func TestRateLimiterEvictsOldestBatch(t *testing.T) {
	now := time.Unix(1000, 0)
	l := NewRateLimiter(10, time.Hour)
	l.now = func() time.Time { return now }

	for i := range maxKeys {
		now = now.Add(time.Millisecond)
		l.Fail("k" + string(rune(i)))
	}
	// Fresh attacker bucket right before eviction trigger must survive.
	now = now.Add(time.Second)
	for range 10 {
		l.Fail("attacker")
	}
	if l.Allow("attacker") {
		t.Fatal("attacker should be blocked after batch eviction")
	}
	if len(l.buckets) > maxKeys-maxKeys/10+2 {
		t.Errorf("eviction did not free batch: %d buckets", len(l.buckets))
	}
}

func TestClientBucketIPv6Prefix(t *testing.T) {
	a := ClientBucket("[2001:db8:abcd:1234::1]:54321")
	b := ClientBucket("[2001:db8:abcd:1234:ffff:ffff:ffff:9999]:12345")
	if a != "2001:db8:abcd:1234::/64" || a != b {
		t.Errorf("IPv6 /64 bucketing failed: a=%q b=%q", a, b)
	}
	if got := ClientBucket("[::ffff:198.51.100.7]:443"); got != "198.51.100.7" {
		t.Errorf("IPv4-mapped IPv6 = %q", got)
	}
	if got := ClientBucket("198.51.100.7:443"); got != "198.51.100.7" {
		t.Errorf("IPv4 = %q", got)
	}
}
