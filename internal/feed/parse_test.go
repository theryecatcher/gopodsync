package feed

import (
	"errors"
	"os"
	"testing"
	"time"
)

func load(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseRSS(t *testing.T) {
	f, err := Parse(load(t, "rss.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if f.Title != "Example & Friends" || f.Language != "en" || f.GUID != "917393e3-1b1e-5cef-ace4-edaa54e1f810" ||
		f.ImageURL != "https://example.org/cover.jpg" || !f.PubDate.Equal(time.Date(2026, 10, 6, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("feed %+v", f)
	}
	if len(f.Episodes) != 2 {
		t.Fatalf("episodes %d, want 2 (item without enclosure skipped)", len(f.Episodes))
	}
	e := f.Episodes[0]
	if e.MediaURL != "https://cdn.example.org/2.mp3" || e.GUID != "ep-2" || e.Duration != 3723 ||
		e.Description != "<p>Second</p>" || e.ImageURL != "https://example.org/2.jpg" {
		t.Errorf("episode %+v", e)
	}
	if f.Episodes[1].Duration != 45*60+10 {
		t.Errorf("MM:SS duration %d", f.Episodes[1].Duration)
	}
}

func TestParseAtom(t *testing.T) {
	f, err := Parse(load(t, "atom.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if f.Title != "Atom Cast" || f.Language != "fr" || len(f.Episodes) != 1 || f.Episodes[0].MediaURL != "https://atom.example.org/1.ogg" {
		t.Errorf("feed %+v", f)
	}
}

func TestParseBrokenFallsBack(t *testing.T) {
	f, err := Parse(load(t, "broken.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if f.Title != "Broken & Unescaped" || f.Language != "de" || len(f.Episodes) != 1 {
		t.Fatalf("feed %+v", f)
	}
	e := f.Episodes[0]
	if e.MediaURL != "https://broken.example.org/1.mp3?a=1&b=2" || e.Duration != 3600 || e.Description != "Mit <b>HTML</b>" {
		t.Errorf("episode %+v", e)
	}
}

func TestParseEmptyAndGarbage(t *testing.T) {
	f, err := Parse(load(t, "empty.xml"))
	if err != nil || f.Title != "Nothing yet" || len(f.Episodes) != 0 {
		t.Errorf("empty feed %+v %v", f, err)
	}
	if _, err := Parse([]byte("<html><body>404</body></html>")); !errors.Is(err, ErrNotFeed) {
		t.Errorf("html page: %v", err)
	}
	if _, err := Parse([]byte("<!DOCTYPE html><html><head><title>Show | Podcast Addict</title></head><body><p>Not a feed</p></body></html>")); !errors.Is(err, ErrNotFeed) {
		t.Errorf("html page with title: %v", err)
	}
}

func TestParseRejectsNonHTTPURLs(t *testing.T) {
	xml := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd">
  <channel>
    <title>Sketchy Feed</title>
    <link>javascript:alert(1)</link>
    <itunes:image href="/api/2/subscriptions/current/evil-dev.json"/>
    <item>
      <title>Bad enclosure</title>
      <link>data:text/html,hi</link>
      <enclosure url="javascript:alert(2)" type="audio/mpeg"/>
    </item>
    <item>
      <title>Good enclosure</title>
      <link>https://example.org/ep1</link>
      <itunes:image href="/relative.png"/>
      <enclosure url="https://cdn.example.org/ep1.mp3" type="audio/mpeg"/>
    </item>
  </channel>
</rss>`
	f, err := Parse([]byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	if f.Website != "" || f.ImageURL != "" {
		t.Errorf("non-http feed URLs kept: website=%q image=%q", f.Website, f.ImageURL)
	}
	if len(f.Episodes) != 1 || f.Episodes[0].MediaURL != "https://cdn.example.org/ep1.mp3" || f.Episodes[0].ImageURL != "" {
		t.Errorf("unexpected episodes: %+v", f.Episodes)
	}
}

func TestParseDuration(t *testing.T) {
	for in, want := range map[string]int{
		"1:02:03": 3723, "62:03": 3723, "3723": 3723, "3723.5": 3723, " 90 ": 90,
		"20": 0, "0:15": 0, "": 0, "abc": 0, "1:2:3:4": 0, "-30": 0,
	} {
		if got := ParseDuration(in); got != want {
			t.Errorf("ParseDuration(%q) = %d, want %d", in, got, want)
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, name := range []string{"rss.xml", "atom.xml", "broken.xml", "empty.xml"} {
		b, _ := os.ReadFile("testdata/" + name)
		f.Add(b)
	}
	f.Fuzz(func(_ *testing.T, b []byte) {
		Parse(b)
	})
}
