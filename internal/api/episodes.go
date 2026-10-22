package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/theryecatcher/gopodsync/internal/auth"
	"github.com/theryecatcher/gopodsync/internal/feedurl"
	"github.com/theryecatcher/gopodsync/internal/subs"
)

// timeLayout is how gpodder.net renders action timestamps.
const timeLayout = "2006-01-02T15:04:05"

func (a *API) episodes(w http.ResponseWriter, r *http.Request, u *auth.User) error {
	switch r.Method {
	case http.MethodGet:
		return a.listEpisodes(w, r, u)
	case http.MethodPost:
		return a.uploadEpisodes(w, r, u)
	}
	return Errorf(http.StatusMethodNotAllowed, "Invalid HTTP method: %s", r.Method)
}

func (a *API) uploadEpisodes(w http.ResponseWriter, r *http.Request, u *auth.User) error {
	b, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return err
	}
	if len(b) > maxBody {
		return Errorf(http.StatusRequestEntityTooLarge, "Request body too large")
	}
	var raw []map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(b))
	if err := dec.Decode(&raw); err != nil {
		return Errorf(http.StatusBadRequest, "No valid array found")
	}

	now := time.Now()
	updates := [][]string{}
	normalized := map[string]string{}
	actions := make([]subs.Action, 0, len(raw))

	for _, m := range raw {
		act, err := parseAction(m, now)
		if err != nil {
			return err
		}

		orig := act.Podcast
		norm, ok := normalized[orig]
		if !ok {
			n, err := feedurl.Normalize(orig)
			switch {
			case err != nil:
				updates = append(updates, []string{orig, ""})
			case n != orig:
				updates = append(updates, []string{orig, n})
			}
			normalized[orig] = n
			norm = n
		}
		if norm == "" {
			continue
		}
		act.Podcast = norm
		if act.Device != "" && !subs.ValidDeviceID(act.Device) {
			return Errorf(http.StatusBadRequest, "Invalid device ID")
		}
		actions = append(actions, act)
	}

	if err := a.subs.AddActions(r.Context(), u.ID, actions); err != nil {
		return err
	}
	WriteJSON(w, http.StatusOK, map[string]any{"timestamp": now.Unix(), "update_urls": updates})
	return nil
}

// parseAction validates one uploaded action. Keys without a column are kept in Data.
func parseAction(m map[string]json.RawMessage, now time.Time) (subs.Action, error) {
	act := subs.Action{Uploaded: now.Unix(), Timestamp: now.Unix()}
	missing := Errorf(http.StatusBadRequest, "Missing required key in action")
	str := func(key string) (string, bool) {
		v, ok := m[key]
		if !ok {
			return "", false
		}
		var s string
		if json.Unmarshal(v, &s) != nil {
			return "", false
		}
		delete(m, key)
		return strings.TrimSpace(s), true
	}

	var ok bool
	if act.Podcast, ok = str("podcast"); !ok || act.Podcast == "" {
		return act, missing
	}
	if act.Episode, ok = str("episode"); !ok || act.Episode == "" {
		return act, missing
	}
	if act.Action, ok = str("action"); !ok {
		return act, missing
	}
	act.Action = strings.ToLower(act.Action)
	if !subs.ValidAction(act.Action) {
		return act, Errorf(http.StatusBadRequest, "Invalid action: %s", act.Action)
	}
	act.Device, _ = str("device")
	act.GUID, _ = str("guid")

	if v, ok := m["timestamp"]; ok {
		delete(m, "timestamp")
		var unix float64
		var ts string
		switch {
		case json.Unmarshal(v, &unix) == nil:
			act.Timestamp = int64(unix)
		case json.Unmarshal(v, &ts) == nil && strings.TrimSpace(ts) != "":
			t, err := parseTimestamp(strings.TrimSpace(ts))
			if err != nil {
				return act, Errorf(http.StatusBadRequest, "Invalid timestamp: %s", ts)
			}
			act.Timestamp = t.Unix()
		case string(v) != "null" && string(v) != `""`:
			return act, Errorf(http.StatusBadRequest, "Invalid timestamp")
		}
	}

	for _, f := range []struct {
		key string
		dst **int64
	}{{"started", &act.Started}, {"position", &act.Position}, {"total", &act.Total}} {
		v, ok := m[f.key]
		if !ok {
			continue
		}
		delete(m, f.key)
		var n float64
		if err := json.Unmarshal(v, &n); err != nil {
			if string(v) == "null" {
				continue
			}
			return act, Errorf(http.StatusBadRequest, "Invalid %s", f.key)
		}
		i := int64(math.Trunc(n))
		*f.dst = &i
	}

	if len(m) > 0 {
		data, err := json.Marshal(m)
		if err != nil {
			return act, err
		}
		act.Data = data
	}
	return act, nil
}

// parseTimestamp accepts RFC 3339 and the zoneless gpodder.net form as UTC.
func parseTimestamp(s string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", timeLayout, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, errors.New("unknown timestamp format")
}

func (a *API) listEpisodes(w http.ResponseWriter, r *http.Request, u *auth.User) error {
	q := r.URL.Query()
	since, err := sinceParam(r, false)
	if err != nil {
		return err
	}
	f := subs.ActionFilter{Since: since, Aggregated: q.Get("aggregated") == "true"}
	if p := q.Get("podcast"); p != "" {
		if f.Podcast, err = feedurl.Normalize(p); err != nil {
			return Errorf(http.StatusBadRequest, "Invalid podcast URL: %s", p)
		}
	}
	if d := q.Get("device"); d != "" {
		dev, err := a.device(r, Route{DeviceID: d}, u)
		if err != nil {
			return err
		}
		f.DeviceID = dev.ID
	}

	// A first sync returns the whole history, so actions are streamed.
	ts := time.Now().Unix()
	w.Header().Set("Content-Type", "application/json")
	bw := bufio.NewWriter(w)
	fmt.Fprintf(bw, "{\n    \"timestamp\": %d,\n    \"actions\": [", ts)
	enc := json.NewEncoder(bw)
	enc.SetEscapeHTML(false)
	n := 0
	err = a.subs.EachAction(r.Context(), u.ID, f, func(act subs.Action) error {
		if n > 0 {
			bw.WriteString(",")
		}
		n++
		bw.WriteString("\n        ")
		return enc.Encode(actionJSON(act))
	})
	if err != nil {
		if n == 0 {
			w.Header().Del("Content-Type")
			return err
		}
		// Headers are gone; leave the body truncated so the client sees invalid JSON.
		a.log.ErrorContext(r.Context(), "streaming actions failed", "err", err)
		_ = bw.Flush()
		return nil
	}
	bw.WriteString("\n    ]\n}\n")
	return bw.Flush()
}

// actionJSON renders an action with the client's extra keys merged in.
func actionJSON(act subs.Action) map[string]any {
	m := map[string]any{}
	if len(act.Data) > 0 {
		if err := json.Unmarshal(act.Data, &m); err != nil {
			m = map[string]any{}
		}
	}
	m["podcast"] = act.Podcast
	m["episode"] = act.Episode
	m["action"] = act.Action
	m["timestamp"] = time.Unix(act.Timestamp, 0).UTC().Format(timeLayout)
	if act.Device != "" {
		m["device"] = act.Device
	}
	if act.GUID != "" {
		m["guid"] = act.GUID
	}
	for k, v := range map[string]*int64{"started": act.Started, "position": act.Position, "total": act.Total} {
		if v != nil {
			m[k] = *v
		}
	}
	return m
}
