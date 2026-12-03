package control

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestAnswerFileMetadata(t *testing.T) {
	store := installationTestStore(t)
	ctx := context.Background()
	migration, err := os.ReadFile("../../deploy/sql/control.sql")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := store.Pool.Exec(ctx, string(migration)); err != nil {
			t.Fatal(err)
		}
	}
	disk := AnswerFileDisk{Kind: "wipe", Target: "Диск 2"}
	saved, err := store.CreateWindowsAnswer(ctx, WindowsAnswerVariant{Title: "Test", SHA256: strings.Repeat("a", 64), Size: 10, Disk: disk})
	if err != nil {
		t.Fatal(err)
	}
	if saved.CreatedAt.IsZero() || time.Since(saved.CreatedAt) > time.Minute {
		t.Fatalf("created=%v", saved.CreatedAt)
	}
	one, err := store.WindowsAnswer(ctx, saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	list, err := store.WindowsAnswers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if one.Disk != disk || !one.CreatedAt.Equal(saved.CreatedAt) || len(list) != 1 || list[0].Disk != disk || !list[0].CreatedAt.Equal(saved.CreatedAt) {
		t.Fatalf("metadata lost: one=%+v list=%+v", one, list)
	}
	var uid int64
	if err := store.Pool.QueryRow(ctx, `INSERT INTO users(username,password_hash,role) VALUES('creator','unused','operator') RETURNING id`).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	if err := store.Audit(ctx, uid, "ubuntu-autoinstall.create", "ok", "44"); err != nil {
		t.Fatal(err)
	}
	if err := store.Audit(ctx, uid, "windows-answer.update", "ok", "id=1 sha256=aaa editor=1"); err != nil {
		t.Fatal(err)
	}
	if err := store.Audit(ctx, uid, "ubuntu-autoinstall.metadata", "ok", "id=44 title=Updated"); err != nil {
		t.Fatal(err)
	}
	authors, err := store.ResourceAuthors(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if authors.UbuntuAnswers[44] != "creator" || authors.clone().UbuntuAnswers[44] != "creator" {
		t.Fatalf("ubuntu author=%+v", authors)
	}
	if authors.AnswerEdited[1].Actor != "creator" || authors.AnswerEdited[1].At.IsZero() {
		t.Fatalf("windows last edit=%+v", authors.AnswerEdited[1])
	}
	if authors.UbuntuAnswerEdited[44].Actor != "creator" || authors.UbuntuAnswerEdited[44].At.IsZero() {
		t.Fatalf("ubuntu last edit=%+v", authors.UbuntuAnswerEdited[44])
	}
}
