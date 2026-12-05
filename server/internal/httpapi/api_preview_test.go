package httpapi

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/godregion/server/internal/media"
	"github.com/godregion/server/internal/release"
)

func publishFixture(t *testing.T, m *memberAPI, code int, audience []string) *release.Release {
	t.Helper()
	ctx := context.Background()
	obj, err := m.mediaDB.Begin(ctx, spaceOf(t, m), m.ownerID, media.PurposeRelease, "preview.apk", "application/vnd.android.package-archive", 4)
	if err != nil {
		t.Fatal(err)
	}
	data, err := m.mediaStore.WriteTo(obj.StorageKey, strings.NewReader("APK!"), media.MaxBytesFor(media.PurposeRelease))
	if err != nil {
		t.Fatal(err)
	}
	if err = m.mediaDB.Complete(ctx, obj.ID, data.SizeBytes, data.SHA256); err != nil {
		t.Fatal(err)
	}
	r := &release.Release{VersionCode: code, VersionName: fmt.Sprintf("0.%d", code), APKMediaID: obj.ID, Notes: "仅测试成员可见"}
	store := release.NewStore(m.db())
	if audience == nil {
		r, err = store.Publish(ctx, r)
	} else {
		r, err = store.PublishPreview(ctx, r, audience)
	}
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestPreviewAudienceDownloadSyncAndPromotion(t *testing.T) {
	m := newMemberAPI(t)
	ctx := context.Background()
	stable := publishFixture(t, m, 16, nil)
	preview := publishFixture(t, m, 19, []string{m.memberAID, m.memberAID})
	latest := "/api/v1/releases/latest?current_version_code=16"
	for _, token := range []string{m.ownerToken, m.memberBToken} {
		if r := m.do("GET", latest+"&user_id="+m.memberAID+"&channel=PREVIEW", token, nil); r.Status != 204 {
			t.Fatalf("non-target sees preview: %d %s", r.Status, r.Raw)
		}
		r := m.do("GET", "/api/v1/releases/latest?current_version_code=1", token, nil)
		if r.Status != 200 || r.data(t)["id"] != stable.ID {
			t.Fatalf("stable no longer available: %d %s", r.Status, r.Raw)
		}
		for _, path := range []string{"/api/v1/releases/" + preview.ID + "/apk", "/api/v1/media/" + preview.APKMediaID} {
			if r := m.do("GET", path, token, nil); r.Status != 404 {
				t.Fatalf("preview bypass %s: %d", path, r.Status)
			}
		}
	}
	r := m.do("GET", latest, m.memberAToken, nil)
	if r.Status != 200 || r.data(t)["id"] != preview.ID || r.data(t)["channel"] != "PREVIEW" {
		t.Fatalf("target missing preview: %d %s", r.Status, r.Raw)
	}
	for _, path := range []string{"/api/v1/releases/" + preview.ID + "/apk", "/api/v1/media/" + preview.APKMediaID} {
		if r := m.do("GET", path, m.memberAToken, nil); r.Status != 200 || string(r.Raw) != "APK!" {
			t.Fatalf("target download: %d %s", r.Status, r.Raw)
		}
	}
	req, _ := http.NewRequest("GET", m.server.URL+"/api/v1/releases/"+preview.ID+"/apk", nil)
	req.Header.Set("Authorization", "Bearer "+m.memberAToken)
	req.Header.Set("Range", "bytes=1-2")
	resp, err := m.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 206 || string(body) != "PK" {
		t.Fatal("preview range failed")
	}
	for _, tc := range []struct {
		token string
		want  bool
	}{{m.memberAToken, true}, {m.memberBToken, false}, {m.ownerToken, false}} {
		events := m.do("GET", "/api/v1/sync?after=0", tc.token, nil).data(t)["events"].([]any)
		found := false
		for _, event := range events {
			v := event.(map[string]any)
			if v["entity_id"] == preview.ID {
				found = true
				if v["audience"] != "USER" {
					t.Fatal("preview event is not private")
				}
			}
		}
		if found != tc.want {
			t.Fatalf("private sync event visibility=%v want %v", found, tc.want)
		}
	}
	if r := m.do("GET", latest, m.disabledToken, nil); r.Status != 401 {
		t.Fatal("disabled account accepted")
	}
	if r := m.do("GET", latest, "", nil); r.Status != 401 {
		t.Fatal("anonymous account accepted")
	}
	promoted, err := release.NewStore(m.db()).Promote(ctx, preview.ID, "正式版：多尺寸小组件")
	if err != nil {
		t.Fatal(err)
	}
	if promoted.APKMediaID != preview.APKMediaID || promoted.SHA256 != preview.SHA256 || promoted.VersionCode != 19 || promoted.Channel != "STABLE" {
		t.Fatal("promotion changed tested build")
	}
	for _, token := range []string{m.ownerToken, m.memberBToken} {
		r := m.do("GET", latest, token, nil)
		if r.Status != 200 || r.data(t)["id"] != preview.ID {
			t.Fatal("promotion not available to everyone")
		}
		if r := m.do("GET", "/api/v1/releases/"+preview.ID+"/apk", token, nil); r.Status != 200 {
			t.Fatal("promoted download denied")
		}
	}
	if r := m.do("GET", "/api/v1/releases/latest?current_version_code=19", m.memberAToken, nil); r.Status != 204 {
		t.Fatal("tester asked to reinstall identical APK")
	}
}

func TestPreviewValidatesRecipientsAndWithdrawal(t *testing.T) {
	m := newMemberAPI(t)
	ctx := context.Background()
	stable := publishFixture(t, m, 16, nil)
	store := release.NewStore(m.db())
	for _, users := range [][]string{{}, {""}, {"missing"}, {m.disabledID}} {
		if _, err := store.PublishPreview(ctx, &release.Release{VersionCode: 18, VersionName: "preview", APKMediaID: stable.APKMediaID}, users); err == nil {
			t.Fatalf("invalid recipients accepted: %v", users)
		}
	}
	if _, err := m.db().Exec(`INSERT INTO spaces(id,name) VALUES('other-space','Other'); INSERT INTO users(id,space_id,username_normalized,display_name,password_hash,role,status) VALUES('outsider','other-space','outsider','Other','x','MEMBER','ACTIVE')`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PublishPreview(ctx, &release.Release{VersionCode: 18, VersionName: "preview", APKMediaID: stable.APKMediaID}, []string{"outsider"}); err == nil {
		t.Fatal("cross-space recipient accepted")
	}
	preview := publishFixture(t, m, 19, []string{m.memberAID})
	if _, err := store.GetFor(ctx, preview.ID, "other-space", m.memberAID); err != release.ErrNotFound {
		t.Fatal("cross-space release access")
	}
	if _, err := m.db().Exec(`UPDATE app_releases SET status='WITHDRAWN' WHERE id=?`, preview.ID); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/releases/" + preview.ID + "/apk", "/api/v1/media/" + preview.APKMediaID} {
		if r := m.do("GET", path, m.memberAToken, nil); r.Status != 404 {
			t.Fatal("withdrawn preview downloadable")
		}
	}
	if _, err := store.Promote(ctx, preview.ID, "release"); err == nil {
		t.Fatal("withdrawn preview promoted")
	}
	if _, err := store.PublishPreview(ctx, &release.Release{VersionCode: 18, VersionName: "older", APKMediaID: stable.APKMediaID}, []string{m.memberAID}); err == nil {
		t.Fatal("non-increasing version accepted")
	}
}
