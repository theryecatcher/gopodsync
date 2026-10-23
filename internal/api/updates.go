package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/theryecatcher/gopodsync/internal/auth"
	"github.com/theryecatcher/gopodsync/internal/subs"
)

type podcastUpdateJSON struct {
	podcastJSON
	Subscribers int `json:"subscribers"`
}

type episodeUpdateJSON struct {
	Title        string           `json:"title"`
	URL          string           `json:"url"`
	PodcastTitle string           `json:"podcast_title"`
	PodcastURL   string           `json:"podcast_url"`
	Description  string           `json:"description"`
	Website      string           `json:"website"`
	MygpoLink    string           `json:"mygpo_link"`
	Released     *string          `json:"released"`
	Status       string           `json:"status"`
	Actions      []map[string]any `json:"actions,omitempty"`
}

func (a *API) updates(w http.ResponseWriter, r *http.Request, rt Route, u *auth.User) error {
	if r.Method != http.MethodGet {
		return Errorf(http.StatusMethodNotAllowed, "Invalid HTTP method: %s", r.Method)
	}
	if rt.DeviceID == "" {
		return Errorf(http.StatusBadRequest, "Invalid device ID")
	}
	since, err := sinceParam(r, true)
	if err != nil {
		return err
	}
	dev, err := a.device(r, rt, u)
	if err != nil {
		return err
	}
	ctx := r.Context()
	ts := time.Now().Unix()
	base := a.cfg.ResolveBaseURL(r)

	add, rem, err := a.subs.DeviceUpdates(ctx, dev.ID, since)
	if err != nil {
		return err
	}
	eps, err := a.subs.EpisodeUpdates(ctx, u.ID, dev.ID, since)
	if err != nil {
		return err
	}

	addJSON := make([]podcastUpdateJSON, 0, len(add))
	for _, p := range add {
		addJSON = append(addJSON, podcastUpdateJSON{podcastJSON{
			URL: p.URL, Title: p.Title, Description: p.Description, Website: p.Website, LogoURL: p.ImageURL,
			MygpoLink: base + "feed?id=" + strconv.FormatInt(p.ID, 10),
		}, p.Subscribers})
	}

	byEpisode := map[string][]map[string]any{}
	if r.URL.Query().Get("include_actions") == "true" && len(eps) > 0 {
		urls := make([]string, 0, len(eps))
		for _, e := range eps {
			urls = append(urls, e.URL)
		}
		acts, err := a.subs.ListActions(ctx, u.ID, subs.ActionFilter{Episodes: urls})
		if err != nil {
			return err
		}
		for _, act := range acts {
			byEpisode[act.Episode] = append(byEpisode[act.Episode], actionJSON(act))
		}
	}

	epJSON := make([]episodeUpdateJSON, 0, len(eps))
	for _, e := range eps {
		var released *string
		if e.Released > 0 {
			v := time.Unix(e.Released, 0).UTC().Format(timeLayout)
			released = &v
		}
		epJSON = append(epJSON, episodeUpdateJSON{
			Title: e.Title, URL: e.URL, PodcastTitle: e.PodcastTitle, PodcastURL: e.PodcastURL,
			Description: e.Description, Website: e.Website, Released: released, Status: e.Status,
			MygpoLink: base + "feed?id=" + strconv.FormatInt(e.SubscriptionID, 10),
			Actions:   byEpisode[e.URL],
		})
	}

	WriteJSON(w, http.StatusOK, map[string]any{"add": addJSON, "rem": rem, "updates": epJSON, "timestamp": ts})
	return nil
}
