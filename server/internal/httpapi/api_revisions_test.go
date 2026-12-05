package httpapi

import (
	"encoding/json"
	"testing"
)

func TestOwnScheduleRestoreUsesHistoricalTemplateAndVersion(t *testing.T) {
	api := newMemberAPI(t)
	path := "/api/v1/me/schedules/" + api.termID
	first := api.scheduleBody(course("原版", "course-a"))
	first["completeness"] = "PARTIAL"
	if r := api.do("PUT", path, api.memberAToken, first); r.Status != 200 {
		t.Fatalf("first import: %d %s", r.Status, r.Raw)
	}
	if r := api.do("GET", path+"/previous", api.memberAToken, nil); r.Status != 404 {
		t.Fatalf("one import has no previous version: %d", r.Status)
	}
	laterBell := api.do("POST", "/api/v1/bell-schedules", api.ownerToken, map[string]any{
		"label": "晚间节次", "periods": []map[string]int{
			{"index": 1, "start_minute": 700, "end_minute": 740},
			{"index": 2, "start_minute": 750, "end_minute": 790},
		},
	})
	if laterBell.Status != 201 {
		t.Fatal(string(laterBell.Raw))
	}
	second := api.scheduleBody(course("新版", "course-b"))
	second["base_version"] = 1
	second["bell_schedule_id"] = laterBell.data(t)["id"]
	if r := api.do("PUT", path, api.memberAToken, second); r.Status != 200 {
		t.Fatalf("second import: %d %s", r.Status, r.Raw)
	}
	if r := api.do("GET", path+"/previous", api.ownerToken, nil); r.Status != 404 {
		t.Fatalf("another member's snapshot exposed: %d", r.Status)
	}
	previous := api.do("GET", path+"/previous", api.memberAToken, nil)
	if previous.Status != 200 {
		t.Fatal(string(previous.Raw))
	}
	preview := previous.data(t)
	if preview["revision"] != float64(1) || preview["current_version"] != float64(2) || preview["legacy"] != false {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	if r := api.do("POST", path+"/restore", api.memberAToken, map[string]int{"revision": 1, "base_version": 1}); r.Status != 412 {
		t.Fatalf("stale restore accepted: %d", r.Status)
	}
	restore := api.do("POST", path+"/restore", api.memberAToken, map[string]int{"revision": 1, "base_version": 2})
	if restore.Status != 200 || restore.data(t)["version"] != float64(3) || restore.data(t)["completeness"] != "PARTIAL" {
		t.Fatalf("restore: %d %s", restore.Status, restore.Raw)
	}
	schedule := api.do("GET", "/api/v1/schedules/x?owner_id="+api.memberAID+"&term_id="+api.termID, api.memberAToken, nil)
	c := schedule.data(t)["courses"].([]any)[0].(map[string]any)
	m := c["meetings"].([]any)[0].(map[string]any)
	if c["title"] != "原版" || m["start_minute"] != float64(480) || m["end_minute"] != float64(575) {
		t.Fatalf("restoration changed historical course or its time: %v %v", c["title"], m)
	}
	if r := api.do("POST", path+"/restore", api.memberAToken, map[string]int{"revision": 1, "base_version": 2}); r.Status != 412 {
		t.Fatalf("retry must not overwrite a later version: %d", r.Status)
	}
}

func TestLegacyScheduleSnapshotAndEmptyMatches(t *testing.T) {
	api := newMemberAPI(t)
	path := "/api/v1/me/schedules/" + api.termID
	for version := 0; version < 2; version++ {
		body := api.scheduleBody(course("课程", "course-a"))
		body["base_version"] = version
		if r := api.do("PUT", path, api.memberAToken, body); r.Status != 200 {
			t.Fatal(string(r.Raw))
		}
	}
	_, err := api.db().Exec(`UPDATE schedule_revisions SET snapshot_json=json_remove(snapshot_json,'$.saved_bell_id','$.saved_periods','$.saved_completeness') WHERE revision_no=1`)
	if err != nil {
		t.Fatal(err)
	}
	previous := api.do("GET", path+"/previous", api.memberAToken, nil)
	if previous.Status != 200 || previous.data(t)["legacy"] != true {
		t.Fatalf("old snapshot: %d %s", previous.Status, previous.Raw)
	}
	r := api.do("POST", path+"/restore", api.memberAToken, map[string]int{"revision": 1, "base_version": 2})
	if r.Status != 200 || r.data(t)["completeness"] != "UNCONFIRMED" {
		t.Fatalf("old snapshot restoration: %d %s", r.Status, r.Raw)
	}
	result := api.do("GET", "/api/v1/course-matches?term_id="+api.termID, api.memberAToken, nil)
	var body struct{ Data json.RawMessage }
	if result.Status != 200 || json.Unmarshal(result.Raw, &body) != nil || string(body.Data) != "[]" {
		t.Fatalf("no matches must encode as an empty array: %d %s", result.Status, result.Raw)
	}
}
