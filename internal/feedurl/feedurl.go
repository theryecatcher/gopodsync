// Package feedurl normalizes podcast feed URLs.
package feedurl

import (
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"
)

// ErrInvalid is returned for input that cannot be a feed URL.
var ErrInvalid = errors.New("invalid feed URL")

var (
	hasScheme   = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*://`)
	otherScheme = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:[^0-9]`)
)

// Normalize returns the canonical form of a feed URL.
func Normalize(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", ErrInvalid
	}

	lower := strings.ToLower(s)
	for _, p := range []string{"feed:", "itpc:", "podcast:"} {
		if rest, ok := strings.CutPrefix(lower, p); ok {
			// feed:https://host keeps its scheme, feed://host becomes http.
			if strings.HasPrefix(rest, "http://") || strings.HasPrefix(rest, "https://") {
				s = s[len(p):]
			} else if strings.HasPrefix(rest, "//") {
				s = "http:" + s[len(p):]
			}
			break
		}
	}
	if !hasScheme.MatchString(s) {
		// mailto:x or javascript:x, as opposed to host:port/path.
		if otherScheme.MatchString(s) {
			return "", ErrInvalid
		}
		s = "http://" + s
	}

	u, err := url.Parse(s)
	if err != nil {
		return "", ErrInvalid
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", ErrInvalid
	}
	if u.Opaque != "" || u.Hostname() == "" {
		return "", ErrInvalid
	}

	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host = net.JoinHostPort(strings.Trim(host, "[]"), port)
	}

	// Built by hand because URL.String percent encodes IDN hosts.
	var b strings.Builder
	b.WriteString(u.Scheme)
	b.WriteString("://")
	if u.User != nil {
		b.WriteString(u.User.String())
		b.WriteByte('@')
	}
	b.WriteString(host)
	b.WriteString(removeDotSegments(u.EscapedPath()))
	if u.RawQuery != "" {
		b.WriteByte('?')
		b.WriteString(u.RawQuery)
	}
	return b.String(), nil
}

// removeDotSegments implements RFC 3986 section 5.2.4.
func removeDotSegments(p string) string {
	if !strings.Contains(p, ".") {
		return p
	}
	var out []string
	segs := strings.Split(p, "/")
	for i, seg := range segs {
		last := i == len(segs)-1
		switch seg {
		case ".":
			if last {
				out = append(out, "")
			}
		case "..":
			if len(out) > 1 {
				out = out[:len(out)-1]
			}
			if last {
				out = append(out, "")
			}
		default:
			out = append(out, seg)
		}
	}
	r := strings.Join(out, "/")
	if strings.HasPrefix(p, "/") && !strings.HasPrefix(r, "/") {
		r = "/" + r
	}
	return r
}

// Diff returns the gpodder.net update_urls entry for orig, or nil when it is
// unchanged. Rejected URLs map to "".
func Diff(orig, norm string) []string {
	if orig == norm {
		return nil
	}
	return []string{orig, norm}
}
