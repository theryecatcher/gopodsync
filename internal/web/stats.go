package web

import (
	"context"
	"net/http"
	"time"

	"github.com/theryecatcher/gopodsync/internal/stats"
)

// isAdmin reports whether userID is the first account (admin by convention).
func (s *Server) isAdmin(ctx context.Context, userID int64) bool {
	var first int64
	return s.db.R.QueryRowContext(ctx, "SELECT min(id) FROM users").Scan(&first) == nil && first == userID
}

func (s *Server) statsPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := currentUser(r)
	us, err := stats.ForUser(ctx, s.db, u.ID, time.Now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in *stats.Instance
	if s.isAdmin(ctx, u.ID) {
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
