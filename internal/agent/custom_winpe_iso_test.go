package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestInspectMountedCustomWinPEISO(t *testing.T) {
	t.Run("accepts sources/boot.wim without install.wim", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "sources"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "sources", "boot.wim"), []byte("wim-bytes"), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := inspectMountedCustomWinPEISO(root)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "sources/boot.wim" {
			t.Fatalf("got %q, want sources/boot.wim", got)
		}
	})

	t.Run("rejects ISO with install.wim", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "sources"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "sources", "boot.wim"), []byte("wim-bytes"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "sources", "install.wim"), []byte("inst-bytes"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := inspectMountedCustomWinPEISO(root); err == nil {
			t.Fatal("expected error for Windows installer ISO")
		}
	})

	t.Run("rejects missing boot.wim", func(t *testing.T) {
		root := t.TempDir()
		if _, err := inspectMountedCustomWinPEISO(root); err == nil {
			t.Fatal("expected error for empty ISO")
		}
	})
}

func TestPrepareCustomWinPEISOAssetsExtractsOnlyBootWIM(t *testing.T) {
	mounted := t.TempDir()
	assets := t.TempDir()
	if err := os.MkdirAll(filepath.Join(mounted, "sources"), 0o755); err != nil {
		t.Fatal(err)
	}
	payload := []byte("custom-winpe-wim-payload")
	if err := os.WriteFile(filepath.Join(mounted, "sources", "boot.wim"), payload, 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := prepareCustomWinPEISOAssets(context.Background(), mounted, assets, 42, nil); err != nil {
		t.Fatalf("prepareCustomWinPEISOAssets failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(assets, "42", "boot.wim"))
	if err != nil {
		t.Fatalf("read boot.wim: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("boot.wim mismatch: got %q", got)
	}
	// Must NOT create winpeshl.ini or omb-setup.cmd.
	for _, forbidden := range []string{"winpeshl.ini", "omb-setup.cmd"} {
		if _, err := os.Stat(filepath.Join(assets, "42", forbidden)); !os.IsNotExist(err) {
			t.Fatalf("unexpected %s created for custom WinPE", forbidden)
		}
	}
}
