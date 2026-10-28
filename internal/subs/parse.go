package subs

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// ParseAction validates one uploaded gpodder action. Keys without a column
// are kept in Data. Errors are meant for the client.
func ParseAction(m map[string]json.RawMessage, now time.Time) (Action, error) {
	act := Action{Uploaded: now.Unix(), Timestamp: now.Unix()}
	missing := errors.New("missing required key in action")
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
	if !ValidAction(act.Action) {
		return act, fmt.Errorf("invalid action %q", act.Action)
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
				return act, fmt.Errorf("invalid timestamp %q", ts)
			}
			act.Timestamp = t.Unix()
		case string(v) != "null" && string(v) != `""`:
			return act, errors.New("invalid timestamp")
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
			return act, fmt.Errorf("invalid %s", f.key)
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
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, errors.New("unknown timestamp format")
}
