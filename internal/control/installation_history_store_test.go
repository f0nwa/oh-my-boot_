package control

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"omb/internal/agent"
)

func TestInstallationHistoryStoreLifecycle(t *testing.T) {
	ctx := context.Background()
	store := installationTestStore(t)

	// Create users A, B, C.
	if err := store.CreateUser(ctx, "alice", "Pass12345678!", "operator"); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateUser(ctx, "bob", "Pass12345678!", "operator"); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateUser(ctx, "carol", "Pass12345678!", "admin"); err != nil {
		t.Fatal(err)
	}
	users, err := store.Users(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]User{}
	for _, u := range users {
		byName[u.Username] = u
	}
	alice, bob, carol := byName["alice"], byName["bob"], byName["carol"]

	// Seed Windows profile, answers, driver config.
	wp, err := store.CreateWindowsProfile(ctx, WindowsProfileSource{
		StorageID: 7, Path: "Win11.iso", StorageRoot: "/iso", Size: 100, Modified: time.Now(), Title: "Win11",
	})
	if err != nil {
		t.Fatal(err)
	}
	profiles, err := store.BootProfiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bootID := profiles[0].ID

	ans1, err := store.CreateWindowsAnswer(ctx, WindowsAnswerVariant{Title: "Lab XML", SHA256: strings.Repeat("a", 64), Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	ans2, err := store.CreateWindowsAnswer(ctx, WindowsAnswerVariant{Title: "Prod XML", SHA256: strings.Repeat("b", 64), Size: 12})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := store.CreateDriverConfig(ctx, DriverConfig{
		ProfileID: wp.ID,
		AnswerID:  ans2.ID,
		Title:     "Win11 Net",
		PackageINFs: []agent.SelectedINF{
			{PackageSHA256: strings.Repeat("c", 64), INFPath: "netkvm/netkvm.inf"},
		},
		State: "ready",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Create by Alice -> version 1 (created).
	created, changed, err := store.SaveInstallation(ctx, Installation{
		BootProfileID: bootID,
		Title:         "Win11 Base",
		Folder:        "Windows",
		AnswerID:      ans1.ID,
	}, InstallationSaveOptions{Actor: alice})
	if err != nil || !changed || created.ID == 0 {
		t.Fatalf("create: item=%+v changed=%v err=%v", created, changed, err)
	}

	// Second independent installation.
	other, _, err := store.SaveInstallation(ctx, Installation{
		BootProfileID: bootID,
		Title:         "Win11 Other",
	}, InstallationSaveOptions{Actor: alice})
	if err != nil {
		t.Fatal(err)
	}

	// LatestInstallationEdits returns empty before any edit.
	edits, err := store.LatestInstallationEdits(ctx, []int64{created.ID, other.ID})
	if err != nil || len(edits) != 0 {
		t.Fatalf("expected no edits yet, got %+v err=%v", edits, err)
	}

	// Put created into draft so transactional draft update is exercised too.
	draft := MenuDraft{
		Title: "oh my boot_",
		Items: []MenuDraftItem{
			{InstallationID: created.ID, Title: created.Title, Folder: created.Folder, InheritsTitle: true, Components: installationComponents(created)},
		},
	}
	if err := store.SaveMenuDraft(ctx, draft); err != nil {
		t.Fatal(err)
	}

	// 2. Edit by Bob (switch to DriverConfig with ans2 + netkvm, change folder) -> version 2 (edited).
	edited := created
	edited.Folder = "Windows/Tests"
	edited.AnswerID = 0
	edited.DriverConfigID = cfg.ID
	edited, changed, err = store.SaveInstallation(ctx, edited, InstallationSaveOptions{Actor: bob, Draft: &draft})
	if err != nil || !changed {
		t.Fatalf("edit by bob: changed=%v err=%v", changed, err)
	}

	// Verify draft folder updated transactionally.
	savedDraft, ok, err := store.MenuDraft(ctx)
	if err != nil || !ok || len(savedDraft.Items) != 1 || savedDraft.Items[0].Folder != "Windows/Tests" {
		t.Fatalf("draft after edit: ok=%v err=%v items=%+v", ok, err, savedDraft.Items)
	}

	// 3. Repeat identical save by Bob -> no new version, changed == false.
	_, changed, err = store.SaveInstallation(ctx, edited, InstallationSaveOptions{Actor: bob, Draft: &savedDraft})
	if err != nil || changed {
		t.Fatalf("no-op save: changed=%v err=%v", changed, err)
	}

	// 4. Remove driver config by Carol -> version 3 (edited).
	cleared := edited
	cleared.DriverConfigID = 0
	cleared, changed, err = store.SaveInstallation(ctx, cleared, InstallationSaveOptions{Actor: carol})
	if err != nil || !changed {
		t.Fatalf("clear by carol: changed=%v err=%v", changed, err)
	}

	// Check full history order (3, 2, 1) and isolation from 'other'.
	hist, err := store.InstallationHistory(ctx, created.ID, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist.Revisions) != 3 || hist.Revisions[0].Version != 3 || hist.Revisions[1].Version != 2 || hist.Revisions[2].Version != 1 {
		t.Fatalf("unexpected revisions: %+v", hist.Revisions)
	}
	if hist.Revisions[0].ActorName != "carol" || hist.Revisions[1].ActorName != "bob" || hist.Revisions[2].ActorName != "alice" {
		t.Fatalf("unexpected actors: %+v", hist.Revisions)
	}
	if hist.Revisions[2].Kind != InstallationRevisionCreated {
		t.Fatalf("v1 kind = %q, want created", hist.Revisions[2].Kind)
	}

	otherHist, err := store.InstallationHistory(ctx, other.ID, 0, 50)
	if err != nil || len(otherHist.Revisions) != 1 {
		t.Fatalf("other history polluted: %+v err=%v", otherHist, err)
	}

	// Check throughVersion pagination & HasNewer.
	pageV2, err := store.InstallationHistory(ctx, created.ID, 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(pageV2.Revisions) != 1 || pageV2.Revisions[0].Version != 2 || !pageV2.HasMore || pageV2.NextVersion != 1 || !pageV2.HasNewer {
		t.Fatalf("unexpected paginated history: %+v", pageV2)
	}

	// Check LatestInstallationEdits returns v3 by carol only for created.
	edits, err = store.LatestInstallationEdits(ctx, []int64{created.ID, other.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(edits) != 1 || edits[created.ID].Version != 3 || edits[created.ID].ActorName != "carol" {
		t.Fatalf("unexpected latest edits: %+v", edits)
	}

	// 5. Rename & delete Bob: stored actor_name in revision 2 must survive.
	if _, err := store.Pool.Exec(ctx, `UPDATE users SET username='bob-renamed' WHERE id=$1`, bob.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, bob.ID); err != nil {
		t.Fatal(err)
	}
	histAfterDel, err := store.InstallationHistory(ctx, created.ID, 0, 50)
	if err != nil || histAfterDel.Revisions[1].ActorName != "bob" || histAfterDel.Revisions[1].ActorID != 0 {
		t.Fatalf("actor_name did not survive user deletion: %+v err=%v", histAfterDel.Revisions[1], err)
	}

	// 6. Legacy installation without revisions gets version 1 only on actual edit.
	if _, err := store.Pool.Exec(ctx, `DELETE FROM installation_revisions WHERE installation_id=$1`, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, changed, err := store.SaveInstallation(ctx, other, InstallationSaveOptions{Actor: alice}); err != nil || changed {
		t.Fatalf("legacy no-op should not create revision: changed=%v err=%v", changed, err)
	}
	otherHist, err = store.InstallationHistory(ctx, other.ID, 0, 50)
	if err != nil || len(otherHist.Revisions) != 0 {
		t.Fatalf("legacy no-op created revision: %+v err=%v", otherHist, err)
	}
	other.Folder = "Legacy"
	if _, changed, err := store.SaveInstallation(ctx, other, InstallationSaveOptions{Actor: alice}); err != nil || !changed {
		t.Fatalf("legacy edit failed: changed=%v err=%v", changed, err)
	}
	otherHist, err = store.InstallationHistory(ctx, other.ID, 0, 50)
	if err != nil || len(otherHist.Revisions) != 1 || otherHist.Revisions[0].Version != 1 || otherHist.Revisions[0].Kind != InstallationRevisionEdited {
		t.Fatalf("legacy first edit should be v1 edited: %+v err=%v", otherHist, err)
	}

	// 7. Concurrent edits serialize cleanly under FOR UPDATE.
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			upd := other
			upd.Title = "Concurrent " + string(rune('A'+idx))
			_, _, e := store.SaveInstallation(ctx, upd, InstallationSaveOptions{Actor: carol})
			if e != nil {
				errs <- e
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("concurrent save failed: %v", e)
	}
	otherHist, err = store.InstallationHistory(ctx, other.ID, 0, 50)
	if err != nil || len(otherHist.Revisions) != 5 || otherHist.Revisions[0].Version != 5 {
		t.Fatalf("concurrent edits should produce 5 sequential versions: %+v err=%v", otherHist, err)
	}

	// 8. Rollback on menu_draft_items trigger failure rolls back installation + revision.
	if _, err := store.Pool.Exec(ctx, `
		CREATE OR REPLACE FUNCTION test_fail_draft_items() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			RAISE EXCEPTION 'simulated draft failure';
		END;
		$$;
		CREATE TRIGGER test_fail_draft_items_trg BEFORE INSERT ON menu_draft_items FOR EACH ROW EXECUTE FUNCTION test_fail_draft_items();
	`); err != nil {
		t.Fatal(err)
	}
	rolledBack := cleared
	rolledBack.Title = "Must Rollback"
	if _, _, err := store.SaveInstallation(ctx, rolledBack, InstallationSaveOptions{Actor: carol, Draft: &savedDraft}); err == nil {
		t.Fatal("expected draft failure error")
	}
	if _, err := store.Pool.Exec(ctx, `DROP TRIGGER test_fail_draft_items_trg ON menu_draft_items; DROP FUNCTION test_fail_draft_items();`); err != nil {
		t.Fatal(err)
	}
	allInst, err := store.Installations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, inst := range allInst {
		if inst.ID == cleared.ID && inst.Title != cleared.Title {
			t.Fatalf("installation title persisted despite draft failure: %q", inst.Title)
		}
	}
	histAfterRollback, err := store.InstallationHistory(ctx, created.ID, 0, 50)
	if err != nil || len(histAfterRollback.Revisions) != 3 {
		t.Fatalf("revision persisted despite draft failure: %+v err=%v", histAfterRollback, err)
	}

	// 9. Rollback on installation_revisions INSERT failure rolls back installation update.
	if _, err := store.Pool.Exec(ctx, `
		CREATE OR REPLACE FUNCTION test_fail_revisions() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			RAISE EXCEPTION 'simulated revision failure';
		END;
		$$;
		CREATE TRIGGER test_fail_revisions_trg BEFORE INSERT ON installation_revisions FOR EACH ROW EXECUTE FUNCTION test_fail_revisions();
	`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.SaveInstallation(ctx, rolledBack, InstallationSaveOptions{Actor: carol}); err == nil {
		t.Fatal("expected revision failure error")
	}
	if _, err := store.Pool.Exec(ctx, `DROP TRIGGER test_fail_revisions_trg ON installation_revisions; DROP FUNCTION test_fail_revisions();`); err != nil {
		t.Fatal(err)
	}
	allInst, err = store.Installations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, inst := range allInst {
		if inst.ID == cleared.ID && inst.Title != cleared.Title {
			t.Fatalf("installation title persisted despite revision failure: %q", inst.Title)
		}
	}

	// 10. Deleting installation cascades to installation_revisions.
	if err := store.DeleteInstallation(ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM installation_revisions WHERE installation_id=$1`, other.ID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("revisions left after cascade delete: %d err=%v", left, err)
	}
}

func TestInstallationHistoryMigrationIdempotent(t *testing.T) {
	ctx := context.Background()
	store := installationTestStore(t)

	if _, err := store.Pool.Exec(ctx, `DROP TABLE IF EXISTS installation_revisions`); err != nil {
		t.Fatal(err)
	}
	migrationPath := filepath.Join("..", "..", "deploy", "sql", "migrations", "omb_control", "0015_installation_revisions.sql")
	sqlBytes, err := os.ReadFile(migrationPath)
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, err := store.Pool.Exec(ctx, string(sqlBytes)); err != nil {
			t.Fatalf("apply migration pass %d: %v", i+1, err)
		}
	}
}
