package feed

import (
	"bytes"
	"errors"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mmcdole/gofeed"
	ext "github.com/mmcdole/gofeed/extensions"
)

// Feed is the parsed metadata of a podcast feed.
type Feed struct {
	Title       string
	Description string
	Website     string
	ImageURL    string
	Language    string
	GUID        string
	PubDate     time.Time
	Episodes    []Episode
}

// Episode is one item with a media enclosure.
type Episode struct {
	MediaURL    string
	GUID        string
	URL         string
	Title       string
	Description string
	ImageURL    string
	Duration    int // seconds, 0 when unknown
	PubDate     time.Time
}

// ErrNotFeed is returned when the body is neither a feed nor salvageable.
var ErrNotFeed = errors.New("not a podcast feed")

// maxEpisodes caps how many items one feed can store so hostile or runaway
// feeds cannot lock SQLite or exhaust web UI memory.
const maxEpisodes = 10000

// Parse parses body with gofeed, falling back to a tolerant extractor for
// the many feeds that are not well formed XML.
func Parse(body []byte) (*Feed, error) {
	gf, err := gofeed.NewParser().Parse(bytes.NewReader(body))
	if err != nil {
		return parseLoose(body)
	}
	return fromGofeed(gf), nil
}

func httpURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return raw
	}
	return ""
}

func fromGofeed(gf *gofeed.Feed) *Feed {
	f := &Feed{
		Title:       strings.TrimSpace(gf.Title),
		Description: strings.TrimSpace(gf.Description),
		Website:     httpURL(gf.Link),
		Language:    language(gf.Language),
		GUID:        extValue(gf.Extensions, "podcast", "guid"),
	}
	if gf.Image != nil {
		f.ImageURL = httpURL(gf.Image.URL)
	}
	if gf.ITunesExt != nil && gf.ITunesExt.Image != "" {
		if u := httpURL(gf.ITunesExt.Image); u != "" {
			f.ImageURL = u
		}
	}
	if t := firstTime(gf.PublishedParsed, gf.UpdatedParsed); t != nil {
		f.PubDate = t.UTC()
	}

	for _, it := range gf.Items {
		if len(f.Episodes) >= maxEpisodes {
			break
		}
		media := ""
		for _, enc := range it.Enclosures {
			if u := httpURL(enc.URL); u != "" {
				media = u
				break
			}
		}
		if media == "" {
			continue
		}
		ep := Episode{
			MediaURL:    media,
			GUID:        strings.TrimSpace(it.GUID),
			URL:         httpURL(it.Link),
			Title:       strings.TrimSpace(it.Title),
			Description: strings.TrimSpace(it.Description),
		}
		if ep.Description == "" {
			ep.Description = strings.TrimSpace(it.Content)
		}
		if it.Image != nil {
			ep.ImageURL = httpURL(it.Image.URL)
		}
		if it.ITunesExt != nil {
			if u := httpURL(it.ITunesExt.Image); u != "" {
				ep.ImageURL = u
			}
			ep.Duration = ParseDuration(it.ITunesExt.Duration)
		}
		if t := firstTime(it.PublishedParsed, it.UpdatedParsed); t != nil {
			ep.PubDate = t.UTC()
		}
		f.Episodes = append(f.Episodes, ep)
	}
	return f
}

func firstTime(ts ...*time.Time) *time.Time {
	for _, t := range ts {
		if t != nil && !t.IsZero() {
			return t
		}
	}
	return nil
}

func extValue(exts ext.Extensions, ns, name string) string {
	if v := exts[ns][name]; len(v) > 0 {
		return strings.TrimSpace(v[0].Value)
	}
	return ""
}

func language(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) < 2 {
		return ""
	}
	return s[:2]
}

// ParseDuration accepts HH:MM:SS, MM:SS or seconds. Values of 20 seconds or
// less are almost always bogus and return 0.
func ParseDuration(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	parts := strings.Split(s, ":")
	if len(parts) > 3 {
		return 0
	}
	total := 0
	for _, p := range parts {
		p, _, _ = strings.Cut(p, ".")
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return 0
		}
		total = total*60 + n
	}
	if total <= 20 {
		return 0
	}
	return total
}

var (
	looseHTML  = regexp.MustCompile(`(?i)^\s*(?:<!--[\s\S]*?-->\s*)*(?:<!doctype\s+html|<html[\s>])`)
	looseRoot  = regexp.MustCompile(`(?i)<(?:rss|channel|feed|rdf:rdf)[\s>]`)
	looseItem  = regexp.MustCompile(`(?is)<item[^>]*>(.+?)</item>`)
	cdata      = strings.NewReplacer("<![CDATA[", "", "]]>", "")
	tagCache   = map[string]*regexp.Regexp{}
	attrCache  = map[string]*regexp.Regexp{}
	looseTags  = []string{"title", "link", "description", "content:encoded", "language", "pubDate", "itunes:duration", "guid", "podcast:guid", "url", "image"}
	looseAttrs = [][2]string{{"enclosure", "url"}, {"itunes:image", "href"}}
)

func init() {
	for _, t := range looseTags {
		tagCache[t] = regexp.MustCompile(`(?is)<` + regexp.QuoteMeta(t) + `(?:\s[^>]*)?>(.*?)</` + regexp.QuoteMeta(t) + `>`)
	}
	for _, a := range looseAttrs {
		attrCache[a[0]+"@"+a[1]] = regexp.MustCompile(`(?is)<` + regexp.QuoteMeta(a[0]) + `\s[^>]*?` + a[1] + `\s*=\s*("[^"]*"|'[^']*'|[^\s>]+)`)
	}
}

func tag(s, name string) string {
	m := tagCache[name].FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(html.UnescapeString(cdata.Replace(m[1])))
}

func attr(s, name, a string) string {
	m := attrCache[name+"@"+a].FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(html.UnescapeString(strings.Trim(m[1], `"'`)))
}

func looseTime(s string) time.Time {
	for _, layout := range []string{time.RFC1123Z, time.RFC1123, "Mon, 2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 MST", time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// parseLoose extracts what it can with regular expressions for feeds that
// break XML parsers.
func parseLoose(body []byte) (*Feed, error) {
	s := string(body)
	if looseHTML.MatchString(s[:min(len(s), 2048)]) || !looseRoot.MatchString(s) {
		return nil, ErrNotFeed
	}
	items := looseItem.FindAllStringSubmatch(s, -1)
	channel := looseItem.ReplaceAllString(s, "")

	f := &Feed{
		Title:       tag(channel, "title"),
		Description: tag(channel, "description"),
		Website:     httpURL(tag(channel, "link")),
		Language:    language(tag(channel, "language")),
		GUID:        tag(channel, "podcast:guid"),
		PubDate:     looseTime(tag(channel, "pubDate")),
		ImageURL:    httpURL(attr(channel, "itunes:image", "href")),
	}
	if f.ImageURL == "" {
		f.ImageURL = httpURL(tag(tag(channel, "image"), "url"))
	}
	if f.Title == "" {
		return nil, ErrNotFeed
	}

	for _, m := range items {
		if len(f.Episodes) >= maxEpisodes {
			break
		}
		it := m[1]
		media := httpURL(attr(it, "enclosure", "url"))
		if media == "" {
			continue
		}
		ep := Episode{
			MediaURL:    media,
			GUID:        tag(it, "guid"),
			URL:         httpURL(tag(it, "link")),
			Title:       tag(it, "title"),
			Description: tag(it, "description"),
			ImageURL:    httpURL(attr(it, "itunes:image", "href")),
			Duration:    ParseDuration(tag(it, "itunes:duration")),
			PubDate:     looseTime(tag(it, "pubDate")),
		}
		if ep.Description == "" {
			ep.Description = tag(it, "content:encoded")
		}
		f.Episodes = append(f.Episodes, ep)
	}
	return f, nil
}
