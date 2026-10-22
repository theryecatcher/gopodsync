package api

import "testing"

func TestSyncDevicesAPI(t *testing.T) {
	e := newEnvWith(t, false)
	e.basic("POST", "api/2/devices/alice/a.json", "")
	e.basic("POST", "api/2/devices/alice/b.json", "")

	if got := e.basic("GET", "api/2/sync-devices/alice.json", "").Body.String(); got != "{\n    \"not-synchronized\": [\n        \"a\",\n        \"b\"\n    ],\n    \"synchronized\": []\n}\n" {
		t.Errorf("GET shape:\n%s", got)
	}
	w := e.basic("POST", "api/2/sync-devices/alice.json", `{"synchronize":[["a","b"]],"stop-synchronize":[]}`)
	if got := w.Body.String(); w.Code != 200 || got != "{\n    \"not-synchronized\": [],\n    \"synchronized\": [\n        [\n            \"a\",\n            \"b\"\n        ]\n    ]\n}\n" {
		t.Errorf("POST %d:\n%s", w.Code, got)
	}
	if w := e.basic("POST", "api/2/sync-devices/alice.json", `{"synchronize":[["a","zz"]]}`); w.Code != 400 {
		t.Errorf("unknown device: %d", w.Code)
	}
}
