package web

import (
	"net/http"
	"time"

	"github.com/theryecatcher/gopodsync/internal/stats"
)

func (s *Server) statsPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := currentUser(r)
	us, err := stats.ForUser(ctx, s.db, u.ID, time.Now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// The first account is the admin by convention and sees the server box.
	var in *stats.Instance
	var first int64
	if err := s.db.R.QueryRowContext(ctx, "SELECT min(id) FROM users").Scan(&first); err == nil && first == u.ID {
		if in, err = stats.ForInstance(ctx, s.db); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.render(w, r, http.StatusOK, "stats", struct {
		User     *stats.User
		Instance *stats.Instance
	}{us, in})
}
