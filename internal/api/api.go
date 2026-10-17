// Package api implements the gpodder.net and NextCloud gPodder Sync APIs.
package api

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/theryecatcher/gopodsync/internal/config"
	"github.com/theryecatcher/gopodsync/internal/db"
	"github.com/theryecatcher/gopodsync/internal/reqinfo"
)

// API serves every gpodder and NextCloud endpoint.
type API struct {
	cfg *config.Config
	db  *db.DB
	log *slog.Logger
}

// New returns an API handler.
func New(cfg *config.Config, d *db.DB, log *slog.Logger) *API {
	return &API{cfg: cfg, db: d, log: log}
}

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
		if !errors.As(err, &e) {
			a.log.ErrorContext(r.Context(), "api request failed", "route", rt.Pattern(), "err", err)
		}
		WriteError(w, err)
	}
}

func (a *API) dispatch(w http.ResponseWriter, _ *http.Request, rt Route) error {
	switch rt.Section {
	case "tag", "tags", "data", "toplist", "suggestions", "favorites":
		WriteJSON(w, http.StatusOK, []any{})
		return nil
	case "settings", "lists":
		return Errorf(http.StatusServiceUnavailable, "Not implemented")
	}
	return Errorf(http.StatusNotImplemented, "Not implemented yet")
}
