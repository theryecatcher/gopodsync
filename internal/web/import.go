package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/theryecatcher/gopodsync/internal/export"
	"github.com/theryecatcher/gopodsync/internal/subs"
)

const maxImport = 10 << 20

func (s *Server) importFile(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxImport)
	f, _, err := r.FormFile("file")
	if err != nil {
		s.setFlash(w, r, "Choose a file of at most 10 MB.", true)
		s.redirect(w, r, "subscriptions")
		return
	}
	defer f.Close()

	var load func(context.Context, *subs.Store, int64, io.Reader, func(int64)) (export.Result, error)
	switch r.FormValue("type") {
	case "opml":
		load = export.ImportOPML
	case "json":
		load = export.ImportJSON
	default:
		s.setFlash(w, r, "Unknown import type.", true)
		s.redirect(w, r, "subscriptions")
		return
	}
	res, err := load(r.Context(), s.subs, currentUser(r).ID, f, s.feeds.Enqueue)
	switch {
	case errors.Is(err, export.ErrFormat):
		s.setFlash(w, r, "This file could not be read.", true)
	case err != nil:
		s.fail(w, r, err)
		return
	default:
		s.setFlash(w, r, fmt.Sprintf("Imported %d subscriptions, %d devices and %d actions, skipped %d.",
			res.Subscriptions, res.Devices, res.Actions, res.Skipped), false)
	}
	s.redirect(w, r, "subscriptions")
}
