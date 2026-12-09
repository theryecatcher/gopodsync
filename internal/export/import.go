package export

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"golang.org/x/net/html/charset"

	"github.com/theryecatcher/gopodsync/internal/feedurl"
	"github.com/theryecatcher/gopodsync/internal/subs"
)

// Result counts what an import changed.
type Result struct {
	Devices       int
	Subscriptions int
	Skipped       int
	Actions       int
}

// ErrFormat is returned for documents that cannot be read.
var ErrFormat = errors.New("unreadable import file")

const (
	maxOPMLDepth = 32
	maxOPMLFeeds = 5000
)

// ImportOPML subscribes the user, on all devices, to every feed in an OPML
// document up to maxOPMLDepth nesting levels. enqueue is called for each new
// subscription.
func ImportOPML(ctx context.Context, store *subs.Store, userID int64, r io.Reader, enqueue func(int64)) (Result, error) {
	dec := xml.NewDecoder(r)
	dec.CharsetReader = charset.NewReaderLabel // many OPML files are ISO-8859-1

	var (
		res       Result
		depth     int
		sawOPML   bool
		inBody    bool
		bodyDepth int
		feeds     int
	)
	now := time.Now().Unix()

	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return res, fmt.Errorf("%w: %w", ErrFormat, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if depth > maxOPMLDepth {
				return res, fmt.Errorf("%w: OPML nesting too deep", ErrFormat)
			}
			if depth == 1 {
				if !strings.EqualFold(t.Name.Local, "opml") {
					return res, fmt.Errorf("%w: not an OPML document", ErrFormat)
				}
				sawOPML = true
				continue
			}
			if depth == 2 && strings.EqualFold(t.Name.Local, "body") {
				inBody = true
				bodyDepth = depth
				continue
			}
			if !inBody || !strings.EqualFold(t.Name.Local, "outline") {
				continue
			}
			xmlURL := ""
			for _, a := range t.Attr {
				if strings.EqualFold(a.Name.Local, "xmlUrl") {
					xmlURL = a.Value
					break
				}
			}
			if xmlURL == "" {
				continue
			}
			feeds++
			if feeds > maxOPMLFeeds {
				return res, fmt.Errorf("%w: too many feeds in OPML", ErrFormat)
			}
			url, err := feedurl.Normalize(xmlURL)
			if err != nil {
				res.Skipped++
				continue
			}
			id, err := store.AddForUser(ctx, userID, url, now)
			if errors.Is(err, subs.ErrAlreadySubscribed) {
				res.Skipped++
				continue
			}
			if err != nil {
				return res, err
			}
			res.Subscriptions++
			enqueue(id)
		case xml.EndElement:
			if inBody && depth == bodyDepth {
				inBody = false
			}
			depth--
		}
	}
	if !sawOPML {
		return res, fmt.Errorf("%w: not an OPML document", ErrFormat)
	}
	return res, nil
}

// actionBatch is how many imported actions are stored per transaction.
const actionBatch = 1000

// ImportJSON loads a document written by WriteJSON. Devices and
// subscriptions are validated before anything is written; actions are then
// streamed in batches, so memory stays flat for long histories. Importing a
// file again adds nothing, which also makes a failed import safe to retry.
func ImportJSON(ctx context.Context, store *subs.Store, userID int64, r io.Reader, enqueue func(int64)) (Result, error) {
	dec := json.NewDecoder(r)
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s", ErrFormat, fmt.Sprintf(format, args...))
	}
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return Result{}, bad("not a JSON object")
	}

	var (
		res     Result
		version int
		devices []Device
		subsDoc []Subscription
		applied bool
	)
	now := time.Now().Unix()
	before, err := store.ListForUser(ctx, userID)
	if err != nil {
		return res, err
	}

	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return res, bad("%v", err)
		}
		key, _ := t.(string)
		switch key {
		case "version":
			err = dec.Decode(&version)
		case "devices":
			err = dec.Decode(&devices)
		case "subscriptions":
			err = dec.Decode(&subsDoc)
		case "actions":
			if version != Version {
				return res, bad("version %d", version)
			}
			if err := validate(devices, subsDoc); err != nil {
				return res, err
			}
			if err := applyDevicesAndSubscriptions(ctx, store, userID, devices, subsDoc, now, &res); err != nil {
				return res, err
			}
			applied = true
			err = importActions(ctx, store, userID, dec, now, &res)
		default:
			var skip json.RawMessage
			err = dec.Decode(&skip)
		}
		if err != nil {
			if errors.Is(err, ErrFormat) {
				return res, err
			}
			var se *json.SyntaxError
			var te *json.UnmarshalTypeError
			if errors.As(err, &se) || errors.As(err, &te) || errors.Is(err, io.ErrUnexpectedEOF) {
				return res, bad("%v", err)
			}
			return res, err
		}
	}
	if !applied {
		if version != Version {
			return res, bad("version %d", version)
		}
		if err := validate(devices, subsDoc); err != nil {
			return res, err
		}
		if err := applyDevicesAndSubscriptions(ctx, store, userID, devices, subsDoc, now, &res); err != nil {
			return res, err
		}
	}

	after, err := store.ListForUser(ctx, userID)
	if err != nil {
		return res, err
	}
	known := make(map[int64]bool, len(before))
	for _, s := range before {
		known[s.ID] = true
	}
	for _, s := range after {
		if !known[s.ID] {
			res.Subscriptions++
			enqueue(s.ID)
		}
	}
	return res, nil
}

func validate(devices []Device, subsDoc []Subscription) error {
	for _, d := range devices {
		if !subs.ValidDeviceID(d.ID) {
			return fmt.Errorf("%w: device id %q", ErrFormat, d.ID)
		}
	}
	for _, s := range subsDoc {
		for _, id := range s.Devices {
			if !subs.ValidDeviceID(id) {
				return fmt.Errorf("%w: device id %q", ErrFormat, id)
			}
		}
	}
	return nil
}

func applyDevicesAndSubscriptions(ctx context.Context, store *subs.Store, userID int64, devices []Device, subsDoc []Subscription, now int64, res *Result) error {
	existing := map[string]bool{}
	devs, err := store.List(ctx, userID)
	if err != nil {
		return err
	}
	for _, d := range devs {
		existing[d.DeviceID] = true
	}
	groups := map[int64][]string{}
	var alone []string
	for _, d := range devices {
		var caption, typ *string
		if d.Caption != "" {
			caption = &d.Caption
		}
		if d.Type != "" {
			typ = &d.Type
		}
		if _, err := store.Update(ctx, userID, d.ID, caption, typ); err != nil {
			return err
		}
		if !existing[d.ID] {
			res.Devices++
		}
		if d.SyncGroup != 0 {
			groups[d.SyncGroup] = append(groups[d.SyncGroup], d.ID)
		} else {
			alone = append(alone, d.ID)
		}
	}
	var sets [][]string
	for _, g := range groups {
		sets = append(sets, g)
	}
	if err := store.UpdateSync(ctx, userID, sets, alone, now); err != nil {
		return err
	}

	// Collect URLs per device so each device, or each sync group, is updated once.
	perDevice := map[string][]string{}
	var order []string
	for _, s := range subsDoc {
		url, err := feedurl.Normalize(s.URL)
		if err != nil {
			res.Skipped++
			continue
		}
		switch {
		case s.Deleted:
			err = store.RememberDeleted(ctx, userID, url, s.Changed)
		case len(s.Devices) == 0:
			if _, err = store.AddForUser(ctx, userID, url, now); errors.Is(err, subs.ErrAlreadySubscribed) {
				err = nil
			}
		default:
			for _, id := range s.Devices {
				if _, ok := perDevice[id]; !ok {
					order = append(order, id)
				}
				perDevice[id] = append(perDevice[id], url)
			}
		}
		if err != nil {
			return err
		}
	}
	doneGroups := map[int64]map[string]bool{}
	for _, id := range order {
		dev, err := store.EnsureDevice(ctx, userID, id)
		if err != nil {
			return err
		}
		urls := perDevice[id]
		if dev.SyncGroup != 0 {
			// Group members share subscriptions; skip what the group already got.
			seen := doneGroups[dev.SyncGroup]
			if seen == nil {
				seen = map[string]bool{}
				doneGroups[dev.SyncGroup] = seen
			}
			var fresh []string
			for _, u := range urls {
				if !seen[u] {
					seen[u] = true
					fresh = append(fresh, u)
				}
			}
			urls = fresh
		}
		if len(urls) == 0 {
			continue
		}
		if err := store.ApplyChanges(ctx, dev, urls, nil, nil, now); err != nil {
			return err
		}
	}
	return nil
}

// importActions streams the actions array, storing it in batches.
func importActions(ctx context.Context, store *subs.Store, userID int64, dec *json.Decoder, now int64, res *Result) error {
	if t, err := dec.Token(); err != nil || t != json.Delim('[') {
		return fmt.Errorf("%w: actions is not a list", ErrFormat)
	}
	batch := make([]subs.Action, 0, actionBatch)
	flush := func() error {
		n, err := store.ImportActions(ctx, userID, batch)
		res.Actions += n
		batch = batch[:0]
		return err
	}
	for dec.More() {
		var m map[string]json.RawMessage
		if err := dec.Decode(&m); err != nil {
			return fmt.Errorf("%w: %w", ErrFormat, err)
		}
		delete(m, "uploaded")
		a, err := subs.ParseAction(m, time.Unix(now, 0))
		if err != nil {
			return fmt.Errorf("%w: %w", ErrFormat, err)
		}
		if a.Device != "" && !subs.ValidDeviceID(a.Device) {
			return fmt.Errorf("%w: device id %q", ErrFormat, a.Device)
		}
		if a.Podcast, err = feedurl.Normalize(a.Podcast); err != nil {
			res.Skipped++
			continue
		}
		if batch = append(batch, a); len(batch) == actionBatch {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if _, err := dec.Token(); err != nil {
		return fmt.Errorf("%w: %w", ErrFormat, err)
	}
	return flush()
}
