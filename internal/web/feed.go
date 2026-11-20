package web

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/theryecatcher/gopodsync/internal/subs"
)

func (s *Server) feedPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := currentUser(r)
	id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	sub, err := s.subs.Get(ctx, u.ID, id)
	if errors.Is(err, subs.ErrNoSubscription) {
		s.renderError(w, r, http.StatusNotFound, "Feed not found.")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}

	if r.URL.Query().Has("actions") {
		actions, err := s.subs.ActionLog(ctx, u.ID, sub.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		s.render(w, r, http.StatusOK, "feed_actions", struct {
			Subscription *subs.Subscription
			Actions      []subs.LogEntry
			Limit        int
		}{sub, actions, subs.ActionLogLimit})
		return
	}

	episodes, err := s.subs.Episodes(ctx, u.ID, sub)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "feed", struct {
		Subscription *subs.Subscription
		Episodes     []subs.EpisodeView
		CanRefresh   bool
	}{sub, episodes, !s.cfg.DisableUserMetadataUpdate})
}

// refreshFeed fetches one feed now, even when the schedule sees no reason to.
func (s *Server) refreshFeed(w http.ResponseWriter, r *http.Request) {
	if s.cfg.DisableUserMetadataUpdate {
		s.renderError(w, r, http.StatusForbidden, "Feed updates are disabled on this server.")
		return
	}
	id, _ := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
	sub, err := s.subs.Get(r.Context(), currentUser(r).ID, id)
	if errors.Is(err, subs.ErrNoSubscription) {
		s.renderError(w, r, http.StatusNotFound, "Feed not found.")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.feeds.Enqueue(sub.ID)
	s.setFlash(w, r, "Refreshing. Reload the page in a few seconds to see new episodes.", false)
	s.redirect(w, r, "feed?id="+strconv.FormatInt(sub.ID, 10))
}
