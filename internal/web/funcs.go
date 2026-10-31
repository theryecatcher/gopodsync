package web

import (
	"fmt"
	"html"
	"html/template"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
)

var (
	anchorTag  = regexp.MustCompile(`(?is)<a[^>]*href=("[^"]*"|'[^']*'|\S+)[^>]*>(.*?)</a>`)
	anyTag     = regexp.MustCompile(`(?s)<[^>]*>`)
	manyBreaks = regexp.MustCompile(`(?:\r?\n){3,}`)
	linkOrURL  = regexp.MustCompile(`\[([^\]]+)\]\(((?:[^()\s]|\([^()\s]*\))+)\)|https?://[^\s<]+`)
)

// formatDescription turns feed HTML into safe text with paragraphs and links.
// Anchors become [text](url) before tags are stripped, then links are
// rebuilt from that markup and from bare URLs. Only http and https links
// survive, so feeds cannot inject javascript: URLs.
func formatDescription(s string) template.HTML {
	s = strings.ReplaceAll(s, "</p>", "\n\n")
	s = anchorTag.ReplaceAllStringFunc(s, func(m string) string {
		sub := anchorTag.FindStringSubmatch(m)
		href := strings.Trim(sub[1], `"'`)
		text := anyTag.ReplaceAllString(sub[2], "")
		if text == href {
			return href
		}
		return "[" + text + "](" + href + ")"
	})
	s = anyTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = manyBreaks.ReplaceAllString(strings.TrimSpace(s), "\n\n")

	var b strings.Builder
	last := 0
	for _, loc := range linkOrURL.FindAllStringSubmatchIndex(s, -1) {
		b.WriteString(template.HTMLEscapeString(s[last:loc[0]]))
		last = loc[1]
		text, href := s[loc[0]:loc[1]], s[loc[0]:loc[1]]
		if loc[2] >= 0 {
			text, href = s[loc[2]:loc[3]], s[loc[4]:loc[5]]
		}
		if !strings.HasPrefix(href, "http://") && !strings.HasPrefix(href, "https://") {
			b.WriteString(template.HTMLEscapeString(text))
			continue
		}
		fmt.Fprintf(&b, `<a href="%s">%s</a>`, template.HTMLEscapeString(href), template.HTMLEscapeString(text))
	}
	b.WriteString(template.HTMLEscapeString(s[last:]))
	return template.HTML(strings.ReplaceAll(b.String(), "\n", "<br>\n")) // #nosec G203 every piece is escaped above
}

// formatDuration renders seconds as MM:SS or H:MM:SS, and 0:00 when unknown.
func formatDuration(sec int64) string {
	if sec <= 0 {
		return "0:00"
	}
	h, m, s := sec/3600, sec%3600/60, sec%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

// relativeDate renders how long ago t is, in the largest unit.
func relativeDate(t time.Time) string {
	return relativeFrom(time.Now(), t)
}

func relativeFrom(now, t time.Time) string {
	d := now.Sub(t)
	suffix := " ago"
	if d < 0 {
		d, suffix = -d, " from now"
	}
	return span(d) + suffix
}

func span(d time.Duration) string {
	days := int(d.Hours() / 24)
	plural := func(n int, unit string) string {
		if n == 1 {
			return "1 " + unit
		}
		return fmt.Sprintf("%d %ss", n, unit)
	}
	switch {
	case days >= 365:
		return plural(days/365, "year")
	case days >= 30:
		return plural(days/30, "month")
	case days >= 1:
		return plural(days, "day")
	case d >= time.Hour:
		return plural(int(d.Hours()), "hour")
	}
	return plural(max(1, int(d.Minutes())), "minute")
}

// episodeTitle falls back to the media file name.
func episodeTitle(title, mediaURL string) string {
	if title != "" {
		return title
	}
	if u, err := url.Parse(mediaURL); err == nil && path.Base(u.Path) != "/" && path.Base(u.Path) != "." {
		return path.Base(u.Path)
	}
	return mediaURL
}

// hours renders seconds as hours and minutes.
func hours(sec int64) string {
	if sec < 60 {
		return "0 min"
	}
	if sec < 3600 {
		return fmt.Sprintf("%d min", sec/60)
	}
	return fmt.Sprintf("%d h %02d min", sec/3600, sec%3600/60)
}

var funcs = template.FuncMap{
	"hours":             hours,
	"megabytes":         func(b int64) string { return fmt.Sprintf("%.1f MB", float64(b)/(1<<20)) },
	"episodeTitle":      episodeTitle,
	"sub":               func(a, b int64) int64 { return max(0, a-b) },
	"formatDescription": formatDescription,
	"formatDuration":    formatDuration,
	"relativeDate":      relativeDate,
	"unix":              func(n int64) time.Time { return time.Unix(n, 0) },
	"isoDate":           func(t time.Time) string { return t.UTC().Format(time.RFC3339) },
}
