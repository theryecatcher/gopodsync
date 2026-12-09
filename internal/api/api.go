// Package api implements the gpodder.net and NextCloud gPodder Sync APIs.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/theryecatcher/gopodsync/internal/auth"
	"github.com/theryecatcher/gopodsync/internal/config"
	"github.com/theryecatcher/gopodsync/internal/db"
	"github.com/theryecatcher/gopodsync/internal/reqinfo"
	"github.com/theryecatcher/gopodsync/internal/subs"
)

// API serves every gpodder and NextCloud endpoint.
type API struct {
	cfg   *config.Config
	db    *db.DB
	log   *slog.Logger
	auth  *auth.Resolver
	subs  *subs.Store
	feeds FeedQueue
}

// FeedQueue schedules fetches of newly subscribed feeds; feed.Updater
// implements it.
type FeedQueue interface {
	EnqueueNew(urls []string)
}

type noQueue struct{}

func (noQueue) EnqueueNew([]string) {}

// New returns an API handler.
func New(cfg *config.Config, d *db.DB, log *slog.Logger, rv *auth.Resolver) *API {
	return &API{cfg: cfg, db: d, log: log, auth: rv, subs: subs.NewStore(d, cfg.DeviceSyncDefault), feeds: noQueue{}}
}

// SetFeedQueue attaches the feed updater.
func (a *API) SetFeedQueue(q FeedQueue) { a.feeds = q }

// Handles reports whether path, relative to the base URL, is an API path.
func Handles(path string) bool {
	_, err := ParseRoute(path)
	return !errors.Is(err, ErrNotAPI)
}

// ServeHTTP expects r.URL.Path relative to the base URL.
func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rt, err := ParseRoute(r.URL.Path)
	if err != nil {
		reqinfo.SetRoute(r, "/api/{invalid}")
		WriteError(w, err)
		return
	}
	reqinfo.SetRoute(r, rt.Pattern())
	if err := a.dispatch(w, r, rt); err != nil {
		var e *Error
		var ae *auth.Error
		if !errors.As(err, &e) && !errors.As(err, &ae) {
			a.log.ErrorContext(r.Context(), "api request failed", "route", rt.Pattern(), "err", err)
		}
		WriteError(w, err)
	}
}

func (a *API) dispatch(w http.ResponseWriter, r *http.Request, rt Route) error {
	switch rt.Section {
	case "auth":
		return a.handleAuth(w, r, rt)
	case SectionNextcloud:
		return a.nextcloud(w, r, rt)
	case "tag", "tags", "data", "toplist":
		// Public directory endpoints on gpodder.net; there is no directory here.
		WriteJSON(w, http.StatusOK, []any{})
		return nil
	}

	res, err := a.auth.Resolve(r, rt.Username)
	if err != nil {
		return err
	}
	reqinfo.SetUser(r, res.User.Name)
	if res.Method == auth.MethodSession {
		isWeb := res.Session != nil && res.Session.Kind == auth.KindWeb
		if !sameOrigin(r, a.cfg.ResolveBaseURL(r), isWeb) {
			return Errorf(http.StatusForbidden, "Cross site request refused")
		}
		if isWeb && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			r = withReadOnlyDevice(r)
		}
	}

	switch rt.Section {
	case "devices":
		return a.devices(w, r, rt, res.User)
	case SectionV1:
		return a.subscriptionsV1(w, r, rt, res.User)
	case "subscriptions":
		return a.subscriptionsV2(w, r, rt, res.User)
	case "episodes":
		return a.episodes(w, r, res.User)
	case "sync-devices":
		return a.syncDevices(w, r, res.User)
	case "updates":
		return a.updates(w, r, rt, res.User)
	case "suggestions", "favorites":
		WriteJSON(w, http.StatusOK, []any{})
		return nil
	case "settings", "lists":
		return Errorf(http.StatusServiceUnavailable, "Not implemented")
	}
	return Errorf(http.StatusNotImplemented, "Not implemented yet")
}

type readOnlyDeviceKey struct{}

func withReadOnlyDevice(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), readOnlyDeviceKey{}, true))
}

func isReadOnlyDevice(r *http.Request) bool {
	v, _ := r.Context().Value(readOnlyDeviceKey{}).(bool)
	return v
}

// sameOrigin guards writes authenticated by a session cookie.
// SameSite=Lax stops cross site requests but not sibling subdomains, so a
// browser supplied Origin must match the server. Web UI sessions require an
// explicit Origin on writes; native API sessions may omit it.
func sameOrigin(r *http.Request, base string, requireOrigin bool) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return !requireOrigin
	}
	o, err := url.Parse(origin)
	b, berr := url.Parse(base)
	return err == nil && berr == nil && o.Scheme == b.Scheme && o.Host == b.Host
}
