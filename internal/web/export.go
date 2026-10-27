package web

import (
	"net/http"
	"time"

	"github.com/theryecatcher/gopodsync/internal/export"
)

func (s *Server) exportJSON(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	now := time.Now()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="gopodsync-`+u.Name+"-"+now.Format("2006-01-02")+`.json"`)
	if err := export.WriteJSON(r.Context(), w, s.subs, u.ID, u.Name, now); err != nil {
		// Headers are sent; the client gets a truncated, invalid document.
		s.log.ErrorContext(r.Context(), "export failed", "user", u.Name, "err", err)
	}
}
