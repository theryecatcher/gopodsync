package api

import (
	"os"
	"testing"
	"time"
)

type actionsReply struct {
	Timestamp int64            `json:"timestamp"`
	Actions   []map[string]any `json:"actions"`
}

func TestEpisodesRoundTrip(t *testing.T) {
	e := newEnv(t)
	body, err := os.ReadFile("testdata/episodes.json")
	if err != nil {
		t.Fatal(err)
	}
	if w := e.basic("POST", "api/2/episodes/alice.json", string(body)); w.Code != 200 {
		t.Fatalf("post: %d %s", w.Code, w.Body)
	}
	got := decode[actionsReply](t, e.basic("GET", "api/2/episodes/alice.json?since=0", ""))
	if len(got.Actions) != 2 {
		t.Fatalf("actions %v", got.Actions)
	}
	first, second := got.Actions[0], got.Actions[1]
	if first["timestamp"] != "2009-12-12T09:00:00" || first["device"] != "test-device" || first["action"] != "download" {
		t.Errorf("first %v", first)
	}
	if second["position"] != 120.0 || second["started"] != 15.0 || second["total"] != 500.0 {
		t.Errorf("second %v", second)
	}

	var n int
	e.api.db.R.QueryRow("SELECT count(*) FROM episode_actions WHERE device IS NOT NULL").Scan(&n)
	if n != 2 {
		t.Errorf("device FK stored on %d actions", n)
	}
	subs := decode[[]string](t, e.basic("GET", "subscriptions/alice/test-device.json", ""))
	if len(subs) != 2 {
		t.Errorf("unknown podcasts not subscribed on the device: %v", subs)
	}
}

func TestEpisodesFilters(t *testing.T) {
	e := newEnv(t)
	e.basic("POST", "api/2/episodes/alice.json", `[
		{"podcast":"https://a/feed","episode":"https://a/1.mp3","action":"download","timestamp":"2026-01-01T10:00:00","device":"phone"},
		{"podcast":"https://a/feed","episode":"https://a/1.mp3","action":"PLAY","timestamp":"2026-01-01T11:00:00Z","position":10,"device":"tablet","custom":"kept"},
		{"podcast":"https://b/feed","episode":"https://b/1.mp3","action":"new","timestamp":"2026-01-01T09:00:00"}
	]`)

	agg := decode[actionsReply](t, e.basic("GET", "api/2/episodes/alice.json?aggregated=true", ""))
	if len(agg.Actions) != 2 || agg.Actions[1]["action"] != "play" || agg.Actions[1]["custom"] != "kept" {
		t.Errorf("aggregated %v", agg.Actions)
	}
	byPodcast := decode[actionsReply](t, e.basic("GET", "api/2/episodes/alice.json?podcast=HTTPS://A/feed", ""))
	byDevice := decode[actionsReply](t, e.basic("GET", "api/2/episodes/alice.json?device=phone", ""))
	if len(byPodcast.Actions) != 2 || len(byDevice.Actions) != 1 {
		t.Errorf("podcast filter %d, device filter %d", len(byPodcast.Actions), len(byDevice.Actions))
	}

	// An action recorded long ago but uploaded now reaches devices syncing from now.
	e.api.db.W.Exec("UPDATE episode_actions SET uploaded = uploaded - 100")
	since := time.Now().Unix()
	e.basic("POST", "api/2/episodes/alice.json", `[{"podcast":"https://a/feed","episode":"https://a/2.mp3","action":"play","timestamp":"2020-05-05T05:05:05"}]`)
	late := decode[actionsReply](t, e.basic("GET", "api/2/episodes/alice.json?since="+itoa(since), ""))
	if len(late.Actions) != 1 || late.Actions[0]["timestamp"] != "2020-05-05T05:05:05" {
		t.Errorf("late upload %v", late.Actions)
	}
}

func TestEpisodesValidation(t *testing.T) {
	e := newEnv(t)
	for body, code := range map[string]int{
		`{"podcast":"x"}`: 400,
		`[{"podcast":"https://a/feed","action":"play"}]`:                                                 400,
		`[{"podcast":"https://a/feed","episode":"https://a/1","action":"flattr"}]`:                       400,
		`[{"podcast":"https://a/feed","episode":"https://a/1","action":"play","timestamp":"yesterday"}]`: 400,
		`[{"podcast":"https://a/feed","episode":"https://a/1","action":"play","device":"bad/id"}]`:       400,
		`[{"podcast":"ftp://a/feed","episode":"https://a/1","action":"play"}]`:                           200,
	} {
		if w := e.basic("POST", "api/2/episodes/alice.json", body); w.Code != code {
			t.Errorf("%s: %d, want %d", body, w.Code, code)
		}
	}
}

func TestActionFromNewDeviceJoinsGroup(t *testing.T) {
	e := newEnv(t)
	e.basic("POST", "api/2/subscriptions/alice/phone.json", `{"add":["https://a/feed"]}`)
	e.basic("POST", "api/2/subscriptions/alice/tablet.json", `{"add":[]}`)
	e.basic("POST", "api/2/episodes/alice.json", `[{"podcast":"https://new/feed","episode":"https://new/1.mp3","action":"download","device":"watch"}]`)

	for _, dev := range []string{"phone", "tablet", "watch"} {
		got := decode[[]string](t, e.basic("GET", "subscriptions/alice/"+dev+".json", ""))
		if len(got) != 2 {
			t.Errorf("%s has %v, want the group's feed and the new one", dev, got)
		}
	}
}
