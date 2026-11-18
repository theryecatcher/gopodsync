package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/theryecatcher/gopodsync/internal/auth"
	"github.com/theryecatcher/gopodsync/internal/export"
	"github.com/theryecatcher/gopodsync/internal/feedurl"
	"github.com/theryecatcher/gopodsync/internal/subs"
)

// podcastJSON is the gpodder.net podcast object.
type podcastJSON struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Website     string `json:"website"`
	LogoURL     string `json:"logo_url"`
	MygpoLink   string `json:"mygpo_link"`
}

// subscriptionsV1 serves the simple API: /subscriptions/{user}[/{device}].{fmt}.
func (a *API) subscriptionsV1(w http.ResponseWriter, r *http.Request, rt Route, u *auth.User) error {
	ctx := r.Context()
	switch r.Method {
	case http.MethodGet:
		var list []subs.Subscription
		var err error
		if rt.DeviceID == "" {
			list, err = a.subs.ListForUser(ctx, u.ID)
		} else {
			var dev *subs.Device
			if dev, err = a.device(r, rt, u); err != nil {
				return err
			}
			list, err = a.subs.ListForDevice(ctx, dev.ID)
		}
		if err != nil {
			return err
		}
		return a.writeSubscriptions(w, r, rt, u, list)

	case http.MethodPut:
		if rt.DeviceID == "" {
			return Errorf(http.StatusBadRequest, "Invalid device ID")
		}
		dev, err := a.device(r, rt, u)
		if err != nil {
			return err
		}
		raw, err := readURLList(r, rt.Format)
		if err != nil {
			return err
		}
		urls, updates, spelled := normalizeAll(raw)
		ts := time.Now().Unix()
		if err := a.subs.ReplaceForDevice(ctx, dev, urls, spelled, ts); err != nil {
			return err
		}
		a.feeds.EnqueueNew(urls)
		WriteJSON(w, http.StatusOK, map[string]any{"timestamp": ts, "update_urls": updates})
		return nil
	}
	return Errorf(http.StatusMethodNotAllowed, "Invalid HTTP method: %s", r.Method)
}

func (a *API) writeSubscriptions(w http.ResponseWriter, r *http.Request, rt Route, u *auth.User, list []subs.Subscription) error {
	switch rt.Format {
	case "opml":
		feeds := make([]export.Feed, 0, len(list))
		for _, s := range list {
			feeds = append(feeds, export.Feed{URL: s.URL, Title: s.Title, Website: s.Website, Description: s.Description})
		}
		w.Header().Set("Content-Type", "text/x-opml; charset=utf-8")
		return export.WriteOPML(w, u.Name+" on "+a.cfg.Title, feeds)
	case "txt":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		for _, s := range list {
			if _, err := io.WriteString(w, s.URL+"\n"); err != nil {
				return err
			}
		}
		return nil
	}
	if rt.DeviceID != "" {
		urls := make([]string, 0, len(list))
		for _, s := range list {
			urls = append(urls, s.URL)
		}
		WriteJSON(w, http.StatusOK, urls)
		return nil
	}
	base := a.cfg.ResolveBaseURL(r)
	out := make([]podcastJSON, 0, len(list))
	for _, s := range list {
		out = append(out, podcastJSON{
			URL: s.URL, Title: s.Title, Description: s.Description, Website: s.Website, LogoURL: s.ImageURL,
			MygpoLink: base + "feed?id=" + strconv.FormatInt(s.ID, 10),
		})
	}
	WriteJSON(w, http.StatusOK, out)
	return nil
}

// subscriptionsV2 serves /api/2/subscriptions/{user}/{device}.json.
func (a *API) subscriptionsV2(w http.ResponseWriter, r *http.Request, rt Route, u *auth.User) error {
	if rt.Format != "json" {
		return Errorf(http.StatusNotImplemented, "output format is not implemented")
	}
	if rt.DeviceID == "" {
		return Errorf(http.StatusBadRequest, "Invalid device ID")
	}
	dev, err := a.device(r, rt, u)
	if err != nil {
		return err
	}
	ctx := r.Context()

	switch r.Method {
	case http.MethodGet:
		since, err := sinceParam(r, false)
		if err != nil {
			return err
		}
		ts := time.Now().Unix()
		add, remove, err := a.subs.ChangesSince(ctx, dev.ID, since)
		if err != nil {
			return err
		}
		WriteJSON(w, http.StatusOK, map[string]any{"add": add, "remove": remove, "update_urls": [][]string{}, "timestamp": ts})
		return nil

	case http.MethodPost:
		var body struct {
			Add    []string `json:"add"`
			Remove []string `json:"remove"`
		}
		if err := readJSON(r, &body); err != nil {
			return err
		}
		add, updates, spelled := normalizeAll(body.Add)
		remove, more, _ := normalizeAll(body.Remove)
		updates = append(updates, more...)
		inAdd := make(map[string]bool, len(add))
		for _, u := range add {
			inAdd[u] = true
		}
		for _, u := range remove {
			if inAdd[u] {
				return Errorf(http.StatusBadRequest, "URL in both add and remove: %s", u)
			}
		}
		ts := time.Now().Unix()
		if err := a.subs.ApplyChanges(ctx, dev, add, remove, spelled, ts); err != nil {
			return err
		}
		a.feeds.EnqueueNew(add)
		WriteJSON(w, http.StatusOK, map[string]any{"timestamp": ts, "update_urls": updates})
		return nil
	}
	return Errorf(http.StatusMethodNotAllowed, "Invalid HTTP method: %s", r.Method)
}

// normalizeAll returns the valid normalized URLs, deduplicated, the
// update_urls pairs for every URL that changed or was rejected, and the
// client's spelling of each normalized URL that changed.
func normalizeAll(in []string) ([]string, [][]string, map[string]string) {
	out := make([]string, 0, len(in))
	updates := [][]string{}
	spelled := map[string]string{}
	seen := map[string]bool{}
	for _, orig := range in {
		norm, err := feedurl.Normalize(orig)
		if err != nil {
			updates = append(updates, []string{orig, ""})
			continue
		}
		if norm != orig {
			updates = append(updates, []string{orig, norm})
			spelled[norm] = orig
		}
		if !seen[norm] {
			seen[norm] = true
			out = append(out, norm)
		}
	}
	return out, updates, spelled
}

// readURLList reads a PUT body: a JSON array of URLs or of objects with a
// feed or url key, or one URL per line for txt.
func readURLList(r *http.Request, format string) ([]string, error) {
	b, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxBody {
		return nil, Errorf(http.StatusRequestEntityTooLarge, "Request body too large")
	}
	if format == "txt" {
		var out []string
		sc := bufio.NewScanner(bytes.NewReader(b))
		for sc.Scan() {
			if line := strings.TrimSpace(sc.Text()); line != "" {
				out = append(out, line)
			}
		}
		return out, sc.Err()
	}
	if format != "json" {
		return nil, Errorf(http.StatusNotImplemented, "Only JSON and txt are supported for upload")
	}
	var items []json.RawMessage
	if err := json.Unmarshal(b, &items); err != nil {
		return nil, Errorf(http.StatusBadRequest, "Invalid input: requires an array with one item per feed")
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		var s string
		if json.Unmarshal(it, &s) == nil {
			out = append(out, s)
			continue
		}
		var obj struct {
			Feed string `json:"feed"`
			URL  string `json:"url"`
		}
		if json.Unmarshal(it, &obj) != nil || (obj.Feed == "" && obj.URL == "") {
			return nil, Errorf(http.StatusBadRequest, "Invalid input: requires an array with one item per feed")
		}
		if obj.Feed != "" {
			out = append(out, obj.Feed)
		} else {
			out = append(out, obj.URL)
		}
	}
	return out, nil
}

// sinceParam parses ?since=. A missing value is 0 unless required.
func sinceParam(r *http.Request, required bool) (int64, error) {
	v := r.URL.Query().Get("since")
	if v == "" {
		if required {
			return 0, Errorf(http.StatusBadRequest, "since is required")
		}
		return 0, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0, Errorf(http.StatusBadRequest, "Invalid since value")
	}
	return n, nil
}
