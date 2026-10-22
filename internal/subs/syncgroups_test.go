package subs

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestUpdateSyncMergeAndStop(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	// phone and tablet are grouped; solo is alone with its own subscriptions.
	f.apply(f.devs["phone"], []string{"https://shared", "https://old"}, nil, 100)
	f.apply(f.devs["solo"], []string{"https://solo", "https://old"}, nil, 110)
	f.apply(f.devs["solo"], nil, []string{"https://old"}, 120)

	if err := f.s.UpdateSync(ctx, f.uid, [][]string{{"solo", "phone"}}, nil, 200); err != nil {
		t.Fatal(err)
	}
	want := []string{"https://shared", "https://solo"}
	for _, dev := range []string{"phone", "tablet", "solo"} {
		if got := f.urls(dev); !reflect.DeepEqual(got, want) {
			t.Errorf("%s after merge %v, want %v (newest change wins)", dev, got, want)
		}
	}
	synced, alone, _ := f.s.SyncStatus(ctx, f.uid)
	if len(synced) != 1 || len(synced[0]) != 3 || len(alone) != 0 {
		t.Errorf("status %v %v", synced, alone)
	}

	if err := f.s.UpdateSync(ctx, f.uid, nil, []string{"tablet"}, 300); err != nil {
		t.Fatal(err)
	}
	f.apply(f.devs["phone"], []string{"https://after"}, nil, 310)
	if got := f.urls("tablet"); !reflect.DeepEqual(got, want) {
		t.Errorf("stopped device still receives changes: %v", got)
	}
	_, alone, _ = f.s.SyncStatus(ctx, f.uid)
	if !reflect.DeepEqual(alone, []string{"tablet"}) {
		t.Errorf("alone %v", alone)
	}

	if err := f.s.UpdateSync(ctx, f.uid, [][]string{{"phone", "ghost"}}, nil, 400); !errors.Is(err, ErrNoDevice) {
		t.Errorf("unknown device: %v", err)
	}
}
