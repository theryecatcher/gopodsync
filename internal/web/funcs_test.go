package web

import (
	"testing"
	"time"
)

func TestFormatDescription(t *testing.T) {
	for in, want := range map[string]string{
		`<p>Hello <b>world</b></p><p>Next</p>`:                               "Hello world<br>\n<br>\nNext",
		`See <a href="https://example.org/x?a=1&amp;b=2">the show notes</a>`: `See <a href="https://example.org/x?a=1&amp;b=2">the show notes</a>`,
		`Visit https://example.org/page now`:                                 `Visit <a href="https://example.org/page">https://example.org/page</a> now`,
		`<a href="https://example.org/">https://example.org/</a>`:            `<a href="https://example.org/">https://example.org/</a>`,
		`<a href="javascript:alert(1)">click</a>`:                            `click`,
		`[evil](javascript:alert(1)) 5 &lt; 6 <script>x</script>`:            `evil 5 &lt; 6 x`,
		`<a href="https://en.wikipedia.org/wiki/Go_(game)">Go</a>`:           `<a href="https://en.wikipedia.org/wiki/Go_(game)">Go</a>`,
		"a\n\n\n\n\nb": "a<br>\n<br>\nb",
	} {
		if got := string(formatDescription(in)); got != want {
			t.Errorf("formatDescription(%q)\n got %q\nwant %q", in, got, want)
		}
	}
}

func TestFormatDuration(t *testing.T) {
	for in, want := range map[int64]string{0: "0:00", -5: "0:00", 59: "00:59", 600: "10:00", 3723: "1:02:03"} {
		if got := formatDuration(in); got != want {
			t.Errorf("formatDuration(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestRelativeDate(t *testing.T) {
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	for d, want := range map[time.Duration]string{
		10 * time.Second:     "1 minute ago",
		5 * time.Minute:      "5 minutes ago",
		90 * time.Minute:     "1 hour ago",
		30 * time.Hour:       "1 day ago",
		45 * 24 * time.Hour:  "1 month ago",
		800 * 24 * time.Hour: "2 years ago",
		-3 * time.Hour:       "3 hours from now",
	} {
		if got := relativeFrom(now, now.Add(-d)); got != want {
			t.Errorf("%v ago = %q, want %q", d, got, want)
		}
	}
}
