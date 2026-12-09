package web

import (
	"net/http"

	"github.com/theryecatcher/gopodsync/internal/api"
	"github.com/theryecatcher/gopodsync/internal/feed"
)

// FeedRunner starts and reports feed updates; feed.Updater implements it.
type FeedRunner interface {
	Trigger()
	Status() feed.Status
}

// SetFeedRunner attaches the updater behind the update page.
func (s *Server) SetFeedRunner(fr FeedRunner) { s.runner = fr }

func (s *Server) updatesEnabled(w http.ResponseWriter, r *http.Request) bool {
	if s.cfg.DisableUserMetadataUpdate || s.runner == nil || !s.isAdmin(r.Context(), currentUser(r).ID) {
		s.renderError(w, r, http.StatusForbidden, "Feed updates are disabled on this server.")
		return false
	}
	return true
}

func (s *Server) updatePage(w http.ResponseWriter, r *http.Request) {
	if s.updatesEnabled(w, r) {
		s.render(w, r, http.StatusOK, "update", nil)
	}
}

func (s *Server) runUpdate(w http.ResponseWriter, r *http.Request) {
	if s.updatesEnabled(w, r) {
		s.runner.Trigger()
		s.redirect(w, r, "update")
	}
}

func (s *Server) updateStatus(w http.ResponseWriter, r *http.Request) {
	if s.updatesEnabled(w, r) {
		api.WriteJSON(w, http.StatusOK, s.runner.Status())
	}
}
