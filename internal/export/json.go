package export

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"time"

	"github.com/theryecatcher/gopodsync/internal/subs"
)

// Version is the export format version.
const Version = 1

const timeLayout = "2006-01-02T15:04:05Z"

// Device is an exported device.
type Device struct {
	ID        string `json:"id"`
	Caption   string `json:"caption"`
	Type      string `json:"type"`
	SyncGroup int64  `json:"sync_group,omitempty"`
}

// Subscription is an exported subscription.
type Subscription struct {
	URL     string   `json:"url"`
	Deleted bool     `json:"deleted"`
	Changed int64    `json:"changed"`
	Devices []string `json:"devices"`
}

// WriteJSON streams a user's devices, subscriptions and episode actions.
// Actions are written as they are read, so memory stays flat for long histories.
func WriteJSON(ctx context.Context, w io.Writer, store *subs.Store, userID int64, name string, now time.Time) error {
	bw := bufio.NewWriter(w)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	// value writes v without the newline Encoder appends.
	value := func(v any) error {
		buf.Reset()
		if err := enc.Encode(v); err != nil {
			return err
		}
		_, err := bw.Write(bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
		return err
	}
	field := func(key string, v any) error {
		bw.WriteString(",\n\"" + key + "\":")
		return value(v)
	}

	bw.WriteString(`{"version":1`)
	if err := field("exported", now.UTC().Format(timeLayout)); err != nil {
		return err
	}
	if err := field("user", name); err != nil {
		return err
	}

	devs, err := store.List(ctx, userID)
	if err != nil {
		return err
	}
	out := make([]Device, 0, len(devs))
	for _, d := range devs {
		out = append(out, Device{ID: d.DeviceID, Caption: d.Caption, Type: d.Type, SyncGroup: d.SyncGroup})
	}
	if err := field("devices", out); err != nil {
		return err
	}

	all, err := store.AllSubscriptions(ctx, userID)
	if err != nil {
		return err
	}
	subsOut := make([]Subscription, 0, len(all))
	for _, s := range all {
		subsOut = append(subsOut, Subscription{URL: s.URL, Deleted: s.Deleted, Changed: s.Changed, Devices: s.Devices})
	}
	if err := field("subscriptions", subsOut); err != nil {
		return err
	}

	bw.WriteString(",\n\"actions\":[")
	sep := "\n"
	err = store.EachAction(ctx, userID, subs.ActionFilter{}, func(a subs.Action) error {
		bw.WriteString(sep)
		sep = ",\n"
		return value(actionDoc(a))
	})
	if err != nil {
		return err
	}
	bw.WriteString("\n]}\n")
	return bw.Flush()
}

func actionDoc(a subs.Action) map[string]any {
	m := map[string]any{}
	if len(a.Data) > 0 {
		if err := json.Unmarshal(a.Data, &m); err != nil {
			m = map[string]any{}
		}
	}
	m["podcast"] = a.Podcast
	m["episode"] = a.Episode
	m["action"] = a.Action
	m["timestamp"] = time.Unix(a.Timestamp, 0).UTC().Format(timeLayout)
	m["uploaded"] = time.Unix(a.Uploaded, 0).UTC().Format(timeLayout)
	if a.Device != "" {
		m["device"] = a.Device
	} else {
		m["device"] = nil
	}
	if a.GUID != "" {
		m["guid"] = a.GUID
	}
	for k, v := range map[string]*int64{"started": a.Started, "position": a.Position, "total": a.Total} {
		if v != nil {
			m[k] = *v
		}
	}
	return m
}
