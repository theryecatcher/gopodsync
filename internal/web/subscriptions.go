package web

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/theryecatcher/gopodsync/internal/api"
	"github.com/theryecatcher/gopodsync/internal/feedurl"
	"github.com/theryecatcher/gopodsync/internal/subs"
)

// FeedQueue schedules feed fetches for the web UI and the API. The feed
// updater satisfies it; until one is attached nothing is fetched.
type FeedQueue interface {
	Enqueue(subscriptionID int64)
	api.FeedQueue
}

type noQueue struct{}

func (noQueue) Enqueue(int64)       {}
func (noQueue) EnqueueNew([]string) {}

// SetFeedQueue attaches the feed updater.
func (s *Server) SetFeedQueue(q FeedQueue) {
	s.feeds = q
	s.api.SetFeedQueue(q)
}

func (s *Server) subscriptionsPage(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	list, err := s.subs.ListActivity(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "subscriptions", struct {
		Subscriptions []subs.Activity
		CanUpdate     bool
	}{list, !s.cfg.DisableUserMetadataUpdate && s.isAdmin(r.Context(), u.ID)})
}

func (s *Server) updateSubscriptions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := currentUser(r)
	now := time.Now().Unix()

	switch r.PostFormValue("do") {
	case "subscribe":
		url, err := feedurl.Normalize(r.PostFormValue("feed_url"))
		if err != nil {
			s.setFlash(w, r, "This is not a valid feed URL.", true)
			break
		}
		id, err := s.subs.AddForUser(ctx, u.ID, url, now)
		if errors.Is(err, subs.ErrAlreadySubscribed) {
			s.setFlash(w, r, "You are already subscribed to this feed.", true)
			break
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		s.feeds.Enqueue(id)
		s.setFlash(w, r, "Subscribed.", false)

	case "unsubscribe":
		id, _ := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
		err := s.subs.RemoveForUser(ctx, u.ID, id, now)
		if errors.Is(err, subs.ErrNoSubscription) {
			s.setFlash(w, r, "Unknown subscription.", true)
			break
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		s.setFlash(w, r, "Unsubscribed.", false)
	}
	s.redirect(w, r, "subscriptions")
}
