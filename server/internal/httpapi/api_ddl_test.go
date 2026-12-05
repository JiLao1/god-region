package httpapi

import (
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"
)

func ddlBody(client string, ids ...string) map[string]any {
	return map[string]any{"client_id": client, "course_name": "理论力学", "title": "第三章习题", "notes": "完成 1–5 题", "due_at": time.Now().UTC().Add(48 * time.Hour).Truncate(time.Minute).Format(time.RFC3339), "member_ids": ids}
}

func TestDDLMemberCanPublishAndCompletionIsIndividual(t *testing.T) {
	a := newFeatureAPI(t)
	owner, member, memberID := a.setupSpace()
	var ownerID string
	a.db().QueryRow(`SELECT id FROM users WHERE role='OWNER'`).Scan(&ownerID)
	created := a.do("POST", "/api/v1/ddl", member, ddlBody("member-publish", ownerID, memberID))
	if created.Status != 201 {
		t.Fatalf("publish: %d %s", created.Status, created.Raw)
	}
	id := created.data(t)["id"].(string)
	done := a.do("PUT", "/api/v1/ddl/"+id+"/completion", member, map[string]any{"completed": true})
	if done.Status != 200 {
		t.Fatalf("complete: %d %s", done.Status, done.Raw)
	}
	again := a.do("PUT", "/api/v1/ddl/"+id+"/completion", member, map[string]any{"completed": true})
	if again.data(t)["version"] != done.data(t)["version"] {
		t.Fatal("repeated completion advanced version")
	}
	for _, v := range again.data(t)["assignees"].([]any) {
		row := v.(map[string]any)
		completed := row["completed_at"].(string)
		if row["user_id"] == ownerID && completed != "" {
			t.Fatal("completed another person's work")
		}
		if row["user_id"] == memberID && completed == "" {
			t.Fatal("own completion missing")
		}
	}
	reopened := a.do("PUT", "/api/v1/ddl/"+id+"/completion", member, map[string]any{"completed": false})
	if reopened.Status != 200 {
		t.Fatal(string(reopened.Raw))
	}
	listed := a.do("GET", "/api/v1/ddl", owner, nil)
	if listed.Status != 200 {
		t.Fatal(string(listed.Raw))
	}
	var events int
	a.db().QueryRow(`SELECT COUNT(*) FROM sync_events WHERE entity_type='ddl' AND entity_id=?`, id).Scan(&events)
	if events != 3 {
		t.Fatalf("expected create, complete, reopen events; got %d", events)
	}
}

func TestDDLAssigneesAndAuthorPermissions(t *testing.T) {
	a := newFeatureAPI(t)
	owner, member, id := a.setupSpace()
	created := a.do("POST", "/api/v1/ddl", owner, ddlBody("only-member", id))
	taskID := created.data(t)["id"].(string)
	if r := a.do("PUT", "/api/v1/ddl/"+taskID+"/completion", owner, map[string]any{"completed": true}); r.Status != 403 {
		t.Fatalf("unassigned author: %d", r.Status)
	}
	if r := a.do("DELETE", "/api/v1/ddl/"+taskID, member, nil); r.Status != 403 {
		t.Fatalf("non-author deletion: %d", r.Status)
	}
	if r := a.do("DELETE", "/api/v1/ddl/"+taskID, owner, nil); r.Status != 200 {
		t.Fatalf("delete: %d", r.Status)
	}
	if r := a.do("PUT", "/api/v1/ddl/"+taskID+"/completion", member, map[string]any{"completed": true}); r.Status != 404 {
		t.Fatal("deleted task still writable")
	}
	var remaining int
	a.db().QueryRow(`SELECT COUNT(*) FROM ddl_tasks WHERE deleted_at IS NULL`).Scan(&remaining)
	if remaining != 0 {
		t.Fatal("deleted task still listed")
	}
}

func TestDDLValidationDoesNotWritePartialAssignments(t *testing.T) {
	a := newFeatureAPI(t)
	owner, _, id := a.setupSpace()
	cases := []map[string]any{ddlBody("none"), ddlBody("foreign", id, "another-space-user"), ddlBody("past", id), ddlBody("empty-title", id)}
	cases[2]["due_at"] = time.Now().Add(-time.Hour).Format(time.RFC3339)
	cases[3]["title"] = " "
	for _, body := range cases {
		if r := a.do("POST", "/api/v1/ddl", owner, body); r.Status != 422 {
			t.Fatalf("invalid input: %d %s", r.Status, r.Raw)
		}
	}
	var n int
	a.db().QueryRow(`SELECT COUNT(*) FROM ddl_tasks`).Scan(&n)
	if n != 0 {
		t.Fatal("invalid publish left data")
	}
	valid := ddlBody("dedup", id, id)
	r := a.do("POST", "/api/v1/ddl", owner, valid)
	if r.Status != 201 || len(r.data(t)["assignees"].([]any)) != 1 {
		t.Fatal("duplicate assignees not normalized")
	}
}

func TestDDLPublishRetriesAreAtomic(t *testing.T) {
	a := newFeatureAPI(t)
	owner, _, id := a.setupSpace()
	body := ddlBody("same-request", id)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := a.do("POST", "/api/v1/ddl", owner, body)
			if r.Status != 201 {
				t.Errorf("retry: %d %s", r.Status, r.Raw)
			}
		}()
	}
	wg.Wait()
	for _, table := range []string{"ddl_tasks", "ddl_assignees"} {
		var n int
		a.db().QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n)
		if n != 1 {
			t.Fatalf("%s=%d", table, n)
		}
	}
	body["title"] = "另一份作业"
	if r := a.do("POST", "/api/v1/ddl", owner, body); r.Status != 409 {
		t.Fatal("same key silently accepted different contents")
	}
}

func TestDDLRejectsDisabledAssigneeAndRemovedFoodRoutes(t *testing.T) {
	a := newFeatureAPI(t)
	owner, member, id := a.setupSpace()
	if r := a.do("POST", "/api/v1/members/"+id+"/disable", owner, map[string]any{"reason": "test"}); r.Status != 200 {
		t.Fatal(string(r.Raw))
	}
	if r := a.do("POST", "/api/v1/ddl", owner, ddlBody("disabled", id)); r.Status != 422 {
		t.Fatalf("disabled assignee: %d", r.Status)
	}
	if r := a.do("GET", "/api/v1/ddl", member, nil); r.Status != http.StatusUnauthorized {
		t.Fatal("disabled session allowed")
	}
	for _, path := range []string{"/food/options", "/food/posts", "/food/draws", "/food/polls"} {
		r := a.do("GET", "/api/v1"+path, owner, nil)
		if r.Status != 404 {
			t.Fatal(fmt.Sprintf("retired route %s: %d", path, r.Status))
		}
	}
}

func TestDDLEditRetainsProgressAndAppliesOnlyAuthorChanges(t *testing.T) {
	a := newMemberAPI(t)
	created := a.do("POST", "/api/v1/ddl", a.memberAToken, ddlBody("editable", a.memberAID, a.ownerID))
	if created.Status != 201 {
		t.Fatal(string(created.Raw))
	}
	path := "/api/v1/ddl/" + created.data(t)["id"].(string)
	done := a.do("PUT", path+"/completion", a.memberAToken, map[string]any{"completed": true})
	if done.Status != 200 {
		t.Fatal(string(done.Raw))
	}
	change := ddlBody("", a.memberAID, a.memberBID)
	change["due_at"] = time.Now().UTC().Add(72 * time.Hour).Truncate(time.Minute).Format(time.RFC3339)
	change["title"] = "修改作业"
	change["base_version"] = 1
	if r := a.do("PUT", path, a.memberAToken, change); r.Status != 409 {
		t.Fatalf("stale edit: %d %s", r.Status, r.Raw)
	}
	change["base_version"] = 2
	if r := a.do("PUT", path, a.ownerToken, change); r.Status != 403 {
		t.Fatalf("non-author edit: %d %s", r.Status, r.Raw)
	}
	edited := a.do("PUT", path, a.memberAToken, change)
	if edited.Status != 200 {
		t.Fatal(string(edited.Raw))
	}
	data := edited.data(t)
	if data["title"] != "修改作业" || data["version"] != float64(3) {
		t.Fatal(data)
	}
	progress := map[string]string{}
	for _, value := range data["assignees"].([]any) {
		item := value.(map[string]any)
		progress[item["user_id"].(string)] = item["completed_at"].(string)
	}
	if len(progress) != 2 || progress[a.memberAID] == "" {
		t.Fatal(progress)
	}
	if completion, ok := progress[a.memberBID]; !ok || completion != "" {
		t.Fatal(progress)
	}
	if r := a.do("PUT", path, a.memberAToken, change); r.Status != 200 || r.data(t)["version"] != float64(3) {
		t.Fatalf("lost acknowledgment retry: %d %s", r.Status, r.Raw)
	}
	if r := a.do("PUT", path+"/completion", a.ownerToken, map[string]bool{"completed": true}); r.Status != 403 {
		t.Fatalf("removed assignee still assigned: %d", r.Status)
	}
}
