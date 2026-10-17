package api

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
)

// Sections that are not plain gpodder sections.
const (
	SectionNextcloud = "nextcloud"
	SectionV1        = "subscriptions-v1"
)

// ErrNotAPI means the path belongs to the web UI.
var ErrNotAPI = errors.New("not an API path")

// Route is a parsed API path.
type Route struct {
	Section  string
	Username string
	DeviceID string
	Format   string
	// Rest is what follows the username and device, or the NextCloud subpath.
	Rest string
}

var (
	apiPrefix   = regexp.MustCompile(`^(?:api|subscriptions|suggestions|toplist)/`)
	apiSection  = regexp.MustCompile(`^(suggestions|subscriptions|toplist|api/2/(auth|subscriptions|devices|updates|episodes|favorites|settings|lists|sync-devices|tags?|data))/`)
	apiFormat   = regexp.MustCompile(`\.(json|opml|txt|jsonp|xml)$`)
	nextcloudV2 = "index.php/login/v2"
	nextcloudGS = "index.php/apps/gpoddersync/"
)

// ParseRoute parses a path relative to the base URL, without leading slash.
func ParseRoute(path string) (Route, error) {
	path = strings.Trim(path, "/")

	if path == nextcloudV2 || path == nextcloudV2+"/poll" {
		return Route{Section: SectionNextcloud, Rest: strings.TrimPrefix(path, "index.php/")}, nil
	}
	if sub, ok := strings.CutPrefix(path, nextcloudGS); ok {
		return Route{Section: SectionNextcloud, Rest: "apps/gpoddersync/" + sub}, nil
	}

	if !apiPrefix.MatchString(path) {
		return Route{}, ErrNotAPI
	}
	m := apiSection.FindStringSubmatch(path)
	if m == nil {
		return Route{}, Errorf(http.StatusNotFound, "Unknown or malformed API request")
	}

	rt := Route{Section: m[2]}
	if rt.Section == "" {
		rt.Section = m[1]
	}
	if rt.Section == "subscriptions" && m[2] == "" {
		rt.Section = SectionV1
	}

	rest := path[len(m[0]):]
	if f := apiFormat.FindStringSubmatch(rest); f != nil {
		rt.Format = f[1]
		rest = rest[:len(rest)-len(f[0])]
	}
	switch rt.Format {
	case "json":
	case "opml", "txt":
		if rt.Section != "subscriptions" && rt.Section != SectionV1 {
			return Route{}, Errorf(http.StatusNotImplemented, "output format is not implemented")
		}
	default:
		return Route{}, Errorf(http.StatusNotImplemented, "output format is not implemented")
	}

	switch rt.Section {
	case "tag", "tags", "data", "toplist", "suggestions":
		// These carry a count, tag or podcast, not a username.
		rt.Rest = rest
		return rt, nil
	}

	parts := strings.SplitN(rest, "/", 3)
	rt.Username = parts[0]
	switch rt.Section {
	case "subscriptions", SectionV1, "devices", "updates":
		if len(parts) > 1 {
			rt.DeviceID = parts[1]
		}
		if len(parts) > 2 {
			rt.Rest = parts[2]
		}
	default:
		if _, after, ok := strings.Cut(rest, "/"); ok {
			rt.Rest = after
		}
	}
	return rt, nil
}

// Pattern returns a low cardinality label for logging and metrics.
func (rt Route) Pattern() string {
	switch rt.Section {
	case SectionNextcloud:
		switch rt.Rest {
		case "login/v2", "login/v2/poll", "apps/gpoddersync/subscriptions", "apps/gpoddersync/subscription_change/create",
			"apps/gpoddersync/episode_action", "apps/gpoddersync/episode_action/create":
			return "/index.php/" + rt.Rest
		}
		return "/index.php/{other}"
	case SectionV1:
		if rt.DeviceID != "" {
			return "/subscriptions/{user}/{device}." + rt.Format
		}
		return "/subscriptions/{user}." + rt.Format
	case "suggestions", "toplist":
		return "/" + rt.Section + "/{n}." + rt.Format
	case "tag", "tags", "data":
		return "/api/2/" + rt.Section + "/{arg}." + rt.Format
	case "auth":
		if rt.Rest == "login" || rt.Rest == "logout" {
			return "/api/2/auth/{user}/" + rt.Rest + "." + rt.Format
		}
		return "/api/2/auth/{user}/{action}." + rt.Format
	}
	p := "/api/2/" + rt.Section + "/{user}"
	if rt.DeviceID != "" {
		p += "/{device}"
	}
	return p + "." + rt.Format
}
