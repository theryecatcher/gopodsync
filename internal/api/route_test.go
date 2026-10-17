package api

import (
	"errors"
	"testing"
)

func TestParseRoute(t *testing.T) {
	tests := []struct {
		path string
		want Route
		code int
	}{
		{"api/2/auth/bob/login.json", Route{Section: "auth", Username: "bob", Format: "json", Rest: "login"}, 0},
		{"/api/2/auth/bob/logout.json/", Route{Section: "auth", Username: "bob", Format: "json", Rest: "logout"}, 0},
		{"api/2/devices/bob.json", Route{Section: "devices", Username: "bob", Format: "json"}, 0},
		{"api/2/devices/bob/my.phone-1.json", Route{Section: "devices", Username: "bob", DeviceID: "my.phone-1", Format: "json"}, 0},
		{"api/2/subscriptions/current/default.json", Route{Section: "subscriptions", Username: "current", DeviceID: "default", Format: "json"}, 0},
		{"api/2/subscriptions/bob/d.opml", Route{Section: "subscriptions", Username: "bob", DeviceID: "d", Format: "opml"}, 0},
		{"subscriptions/bob/d.txt", Route{Section: SectionV1, Username: "bob", DeviceID: "d", Format: "txt"}, 0},
		{"subscriptions/bob.opml", Route{Section: SectionV1, Username: "bob", Format: "opml"}, 0},
		{"api/2/episodes/bob__abcdef0123.json", Route{Section: "episodes", Username: "bob__abcdef0123", Format: "json"}, 0},
		{"api/2/updates/bob/d.json", Route{Section: "updates", Username: "bob", DeviceID: "d", Format: "json"}, 0},
		{"api/2/sync-devices/bob.json", Route{Section: "sync-devices", Username: "bob", Format: "json"}, 0},
		{"api/2/tags/10.json", Route{Section: "tags", Format: "json", Rest: "10"}, 0},
		{"api/2/data/podcast.json", Route{Section: "data", Format: "json", Rest: "podcast"}, 0},
		{"toplist/50.json", Route{Section: "toplist", Format: "json", Rest: "50"}, 0},
		{"suggestions/10.json", Route{Section: "suggestions", Format: "json", Rest: "10"}, 0},
		{"api/2/favorites/bob.json", Route{Section: "favorites", Username: "bob", Format: "json"}, 0},
		{"api/2/subscriptions/bob.json", Route{Section: "subscriptions", Username: "bob", Format: "json"}, 0},
		{"index.php/apps/gpoddersync/subscriptions", Route{Section: SectionNextcloud, Rest: "apps/gpoddersync/subscriptions"}, 0},
		{"api/2/settings/bob/account.json", Route{Section: "settings", Username: "bob", Format: "json", Rest: "account"}, 0},
		{"index.php/login/v2", Route{Section: SectionNextcloud, Rest: "login/v2"}, 0},
		{"index.php/login/v2/poll", Route{Section: SectionNextcloud, Rest: "login/v2/poll"}, 0},
		{"index.php/apps/gpoddersync/episode_action/create", Route{Section: SectionNextcloud, Rest: "apps/gpoddersync/episode_action/create"}, 0},

		{"api/2/devices/bob.jsonp", Route{}, 501},
		{"api/2/devices/bob.xml", Route{}, 501},
		{"api/2/devices/bob", Route{}, 501},
		{"api/2/episodes/bob.opml", Route{}, 501},
		{"api/2/episodes/bob.txt", Route{}, 501},
		{"api/2/nope/bob.json", Route{}, 404},
		{"api/2/", Route{}, 404},
		{"api/1/devices/bob.json", Route{}, 404},
	}
	for _, tt := range tests {
		got, err := ParseRoute(tt.path)
		if tt.code != 0 {
			var e *Error
			if !errors.As(err, &e) || e.Code != tt.code {
				t.Errorf("%s: err %v, want %d", tt.path, err, tt.code)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tt.path, err)
			continue
		}
		if got != tt.want {
			t.Errorf("%s:\n got %+v\nwant %+v", tt.path, got, tt.want)
		}
	}
}

func TestParseRouteWebPaths(t *testing.T) {
	for _, p := range []string{"", "subscriptions", "login", "feed", "static/style.css", "index.php", "apixyz/foo.json", "API/2/devices/bob.json"} {
		if _, err := ParseRoute(p); !errors.Is(err, ErrNotAPI) {
			t.Errorf("%q: %v, want ErrNotAPI", p, err)
		}
	}
}

func TestPatternIsBounded(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range []string{
		"api/2/auth/a/whatever.json", "api/2/auth/b/other.json",
		"index.php/apps/gpoddersync/x", "index.php/apps/gpoddersync/y/z",
		"api/2/devices/a/1.json", "api/2/devices/b/2.json",
	} {
		rt, err := ParseRoute(p)
		if err != nil {
			t.Fatal(p, err)
		}
		seen[rt.Pattern()] = true
	}
	if len(seen) != 3 {
		t.Errorf("patterns %v", seen)
	}
}
