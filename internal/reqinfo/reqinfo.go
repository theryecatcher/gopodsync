// Package reqinfo carries per request labels from handlers back to middleware.
package reqinfo

import (
	"context"
	"net/http"
)

// Info is filled by handlers and read by logging and metrics after the response.
type Info struct {
	Route string
	User  string
}

type key struct{}

// With attaches a fresh Info to r.
func With(r *http.Request) (*http.Request, *Info) {
	info := &Info{}
	return r.WithContext(context.WithValue(r.Context(), key{}, info)), info
}

// From returns the Info attached to ctx, or a throwaway one.
func From(ctx context.Context) *Info {
	if info, ok := ctx.Value(key{}).(*Info); ok {
		return info
	}
	return &Info{}
}

// SetRoute records the route pattern that handled r.
func SetRoute(r *http.Request, pattern string) {
	From(r.Context()).Route = pattern
}

// SetUser records the authenticated user name for r.
func SetUser(r *http.Request, name string) {
	From(r.Context()).User = name
}
