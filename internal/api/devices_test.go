package api

import "testing"

func TestDevicesAPI(t *testing.T) {
	e := newEnv(t)
	if w := e.basic("POST", "api/2/devices/alice/phone.json", `{"caption":"Phone","type":"mobile"}`); w.Code != 200 {
		t.Fatalf("upsert: %d %s", w.Code, w.Body)
	}
	if w := e.basic("POST", "api/2/devices/alice/laptop.json", ""); w.Code != 200 {
		t.Fatalf("upsert without body: %d %s", w.Code, w.Body)
	}
	if w := e.basic("POST", "api/2/devices/alice/bad$id.json", "{}"); w.Code != 400 {
		t.Fatalf("invalid id: %d", w.Code)
	}
	if w := e.basic("POST", "api/2/devices/alice/phone.json", "{nope"); w.Code != 400 {
		t.Fatalf("malformed JSON: %d", w.Code)
	}

	list := decode[[]deviceJSON](t, e.basic("GET", "api/2/devices/alice.json", ""))
	want := []deviceJSON{{ID: "phone", Caption: "Phone", Type: "mobile"}, {ID: "laptop", Caption: "laptop", Type: "other"}}
	if len(list) != 2 || list[0] != want[0] || list[1] != want[1] {
		t.Errorf("list %+v", list)
	}
}
