package feedurl

import (
	"errors"
	"testing"
)

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{
		"HTTP://Example.COM:80/a/../b#x?":         "http://example.com/b",
		"  https://example.com/feed.xml \n":       "https://example.com/feed.xml",
		"https://example.com:443/feed":            "https://example.com/feed",
		"https://example.com:8443/feed":           "https://example.com:8443/feed",
		"http://example.com:443/feed":             "http://example.com:443/feed",
		"example.com/feed":                        "http://example.com/feed",
		"localhost:8080/feed":                     "http://localhost:8080/feed",
		"feed://example.com/rss":                  "http://example.com/rss",
		"feed:https://example.com/rss":            "https://example.com/rss",
		"FEED://Example.com/RSS":                  "http://example.com/RSS",
		"itpc://example.com/rss":                  "http://example.com/rss",
		"podcast://example.com/rss":               "http://example.com/rss",
		"http://example.com/a/./b/../c":           "http://example.com/a/c",
		"http://example.com/a/b/..":               "http://example.com/a/",
		"http://example.com/../../a":              "http://example.com/a",
		"http://example.com/feed?":                "http://example.com/feed",
		"http://example.com/feed?a=1&b=2#top":     "http://example.com/feed?a=1&b=2",
		"http://example.com/Feed%20Name.xml":      "http://example.com/Feed%20Name.xml",
		"http://example.com/a%2Fb/../c":           "http://example.com/c",
		"http://ÉXAMPLE.com/flux":                 "http://éxample.com/flux",
		"http://user:pw@Example.com/private":      "http://user:pw@example.com/private",
		"http://[2001:DB8::1]:80/feed":            "http://[2001:db8::1]/feed",
		"http://[2001:db8::1]:8080/feed":          "http://[2001:db8::1]:8080/feed",
		"http://example.com":                      "http://example.com",
		"https://example.com/feed.xml?format=mp3": "https://example.com/feed.xml?format=mp3",
	} {
		got, err := Normalize(in)
		if err != nil || got != want {
			t.Errorf("Normalize(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestNormalizeRejects(t *testing.T) {
	for _, in := range []string{
		"", "   ", "ftp://example.com/feed", "mailto:me@example.com", "javascript:alert(1)",
		"http://", "http:///feed", "file:///etc/passwd", "http://exa mple.com/",
	} {
		if got, err := Normalize(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("Normalize(%q) = %q, %v; want ErrInvalid", in, got, err)
		}
	}
}

func TestNormalizeIdempotent(t *testing.T) {
	for _, in := range []string{"HTTP://Example.COM:80/a/../b#x?", "feed:https://example.com/rss", "http://example.com/a/b/.."} {
		once, _ := Normalize(in)
		twice, _ := Normalize(once)
		if once != twice {
			t.Errorf("%q: %q then %q", in, once, twice)
		}
	}
}
