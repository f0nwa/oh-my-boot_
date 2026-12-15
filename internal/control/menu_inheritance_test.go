package control

import (
	"context"
	"net/http"
	"net/url"
	"testing"
)

func TestUnifiedTitleRenameFromMenuAndDownload(t *testing.T) {
	s, store, _ := downloadsServer(t)
	if res := menuPost(t, s, "/installations", url.Values{"boot_profile_id": {"51"}, "title": {"Original"}}); res.Code != http.StatusSeeOther {
		t.Fatalf("create %d", res.Code)
	}
	if res := menuPost(t, s, "/installations/100/add", url.Values{}); res.Code != http.StatusSeeOther {
		t.Fatalf("add %d", res.Code)
	}
	if res := menuPost(t, s, "/menu/items/install_100/title", url.Values{"title": {"Special"}}); res.Code != http.StatusSeeOther {
		t.Fatalf("menu rename %d", res.Code)
	}
	if store.draft.Items[0].Title != "Special" || store.installations[0].Title != "Special" {
		t.Fatalf("after menu rename: draft=%q inst=%q", store.draft.Items[0].Title, store.installations[0].Title)
	}
	if res := menuPost(t, s, "/installations/100", url.Values{"boot_profile_id": {"51"}, "title": {"Renamed"}}); res.Code != http.StatusSeeOther {
		t.Fatalf("download rename %d", res.Code)
	}
	if store.draft.Items[0].Title != "Renamed" || store.installations[0].Title != "Renamed" {
		t.Fatalf("after download rename: draft=%q inst=%q", store.draft.Items[0].Title, store.installations[0].Title)
	}
	if res := menuPost(t, s, "/menu/items/install_100/title", url.Values{"title": {""}}); res.Code != http.StatusBadRequest {
		t.Fatalf("empty title status=%d want=400", res.Code)
	}
	if store.draft.Items[0].Title != "Renamed" || store.installations[0].Title != "Renamed" {
		t.Fatalf("empty title mutated state: draft=%q inst=%q", store.draft.Items[0].Title, store.installations[0].Title)
	}
}

func TestUnifiedTitlePublishedSnapshotUnchangedUntilPublish(t *testing.T) {
	s, store, _ := downloadsServer(t)
	if res := menuPost(t, s, "/installations", url.Values{"boot_profile_id": {"51"}, "title": {"Original"}}); res.Code != http.StatusSeeOther {
		t.Fatal(res.Code)
	}
	if res := menuPost(t, s, "/installations/100/add", url.Values{}); res.Code != http.StatusSeeOther {
		t.Fatal(res.Code)
	}
	if res := menuPost(t, s, "/menu/publish", url.Values{}); res.Code != http.StatusSeeOther {
		t.Fatal(res.Code)
	}
	if store.versions[len(store.versions)-1].Items[0].Title != "Original" {
		t.Fatalf("versions=%+v", store.versions)
	}
	if res := menuPost(t, s, "/menu/items/install_100/title", url.Values{"title": {"Renamed"}}); res.Code != http.StatusSeeOther {
		t.Fatal(res.Code)
	}
	draft, active, err := s.currentDraft(context.Background())
	if err != nil || draft.Items[0].Title != "Renamed" || active.Items[0].Title != "Original" || len(diffMenuDraft(active, draft)) == 0 {
		t.Fatalf("draft=%+v active=%+v err=%v", draft, active, err)
	}
}

func TestUnifiedTitleSurvivesRemovalAndDownloadRename(t *testing.T) {
	s, store, _ := downloadsServer(t)
	if res := menuPost(t, s, "/installations", url.Values{"boot_profile_id": {"51"}, "title": {"Original"}}); res.Code != http.StatusSeeOther {
		t.Fatal(res.Code)
	}
	if res := menuPost(t, s, "/installations/100/add", url.Values{}); res.Code != http.StatusSeeOther {
		t.Fatal(res.Code)
	}
	if res := menuPost(t, s, "/menu/publish", url.Values{}); res.Code != http.StatusSeeOther {
		t.Fatal(res.Code)
	}
	if res := menuPost(t, s, "/menu/items/install_100/remove", url.Values{}); res.Code != http.StatusSeeOther {
		t.Fatal(res.Code)
	}
	if res := menuPost(t, s, "/installations/100", url.Values{"boot_profile_id": {"51"}, "title": {"Renamed"}}); res.Code != http.StatusSeeOther {
		t.Fatal(res.Code)
	}
	if res := menuPost(t, s, "/installations/100/add", url.Values{}); res.Code != http.StatusSeeOther {
		t.Fatal(res.Code)
	}
	if len(store.draft.Items) != 1 || store.draft.Items[0].Title != "Renamed" {
		t.Fatalf("draft=%+v", store.draft)
	}
}

func TestDownloadRenamePreservesMenuFolderOverride(t *testing.T) {
	s, store, _ := downloadsServer(t)
	if res := menuPost(t, s, "/installations", url.Values{"boot_profile_id": {"51"}, "title": {"Original"}, "folder": {"Windows"}}); res.Code != http.StatusSeeOther {
		t.Fatal(res.Code)
	}
	if res := menuPost(t, s, "/installations/100/add", url.Values{}); res.Code != http.StatusSeeOther {
		t.Fatal(res.Code)
	}
	if res := menuPost(t, s, "/menu/items/install_100/title", url.Values{"title": {"Original"}, "folder": {"Lab"}}); res.Code != http.StatusSeeOther {
		t.Fatal(res.Code)
	}
	if res := menuPost(t, s, "/installations/100", url.Values{"boot_profile_id": {"51"}, "title": {"Renamed"}, "folder": {"Windows"}}); res.Code != http.StatusSeeOther {
		t.Fatal(res.Code)
	}
	if store.draft.Items[0].Folder != "Lab" || store.draft.Items[0].Title != "Renamed" {
		t.Fatalf("menu item=%+v", store.draft.Items[0])
	}
}
