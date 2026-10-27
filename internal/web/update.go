package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/theryecatcher/gopodsync/internal/api"
	"github.com/theryecatcher/gopodsync/internal/feed"
)

// FeedRunner runs and reports feed updates; feed.Updater implements it.
type FeedRunner interface {
	RunAll(ctx context.Context) (int, error)
	Status() feed.Status
}

// SetFeedRunner attaches the updater behind the update page.
func (s *Server) SetFeedRunner(fr FeedRunner) { s.runner = fr }

func (s *Server) updatePage(w http.ResponseWriter, r *http.Request) {
	if s.cfg.DisableUserMetadataUpdate || s.runner == nil {
		s.renderError(w, r, http.StatusForbidden, "Feed updates are disabled on this server.")
		return
	}
	s.render(w, r, http.StatusOK, "update", nil)
}

func (s *Server) runUpdate(w http.ResponseWriter, r *http.Request) {
	if s.cfg.DisableUserMetadataUpdate || s.runner == nil {
		s.renderError(w, r, http.StatusForbidden, "Feed updates are disabled on this server.")
		return
	}
	// The run outlives the request; it stops when the server shuts down.
	go func() {
		if _, err := s.runner.RunAll(s.bgCtx); err != nil && !errors.Is(err, feed.ErrRunning) {
			s.log.Error("feed update failed", "err", err)
		}
	}()
	s.redirect(w, r, "update")
}

func (s *Server) updateStatus(w http.ResponseWriter, _ *http.Request) {
	var st feed.Status
	if s.runner != nil {
		st = s.runner.Status()
	}
	api.WriteJSON(w, http.StatusOK, st)
}
