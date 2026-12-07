package ombcli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omb/internal/localstorage"
	"omb/internal/setup"
)

func seedFakeOMBForUninstall(t *testing.T, root string) {
	t.Helper()
	files := map[string]string{
		"etc/omb/control.env":                              "OMB_CONTROL_LISTEN=192.168.10.135:443\n",
		"etc/omb/data-root.json":                           `{"data_dir":"/data/omb"}`,
		"etc/passwd":                                       "root:x:0:0:root:/root:/bin/bash\nomb-fs-4:x:995:995::/nonexistent:/usr/sbin/nologin\n",
		"etc/samba/smb.conf":                               "[ombwinpe]\n  path = /mnt/omb-iso/profiles\n",
		"etc/samba/omb-custom.d/README.txt":                "# README\n",
		"etc/samba/omb-custom.d/10-win.conf":               "[win]\n  path = /data/win\n",
		"etc/sysctl.d/90-omb-pxe-nat.conf":                 "net.ipv4.ip_forward=1\n",
		"etc/systemd/system/mnt-omb\\x2dlocal-data.mount":  "[Mount]\n",
		"etc/systemd/system/var-lib-omb-images-iso.mount":  "[Mount]\n",
		"etc/systemd/system/omb-agent.service.d/10-omb-data-mounts.conf": "[Unit]\n",
		"var/lib/omb/deployment/smb.conf.distribution":     "[global]\n  workgroup = ORIG\n",
		"var/lib/omb/images/iso/placeholder":               "x",
		"srv/omb/tftp/windows/wimboot":                     "wimboot",
		"var/backups/omb/offline.abc/omb.deb":              "deb",
		"data/omb/iso/important.iso":                       "precious-user-iso",
	}
	for rel, content := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUninstallDryRunMakesNoChanges(t *testing.T) {
	root := t.TempDir()
	seedFakeOMBForUninstall(t, root)

	var out bytes.Buffer
	var ran []string
	app := &App{
		RootDir:  root,
		StateDir: filepath.Join(root, "var/lib/omb/deployment"),
		Lang:     "ru",
		Out:      &out,
		ErrOut:   &out,
		Euid:     func() int { return 0 },
		Runner: relocateRunnerFunc(func(_ context.Context, spec setup.CmdSpec) ([]byte, error) {
			ran = append(ran, spec.Name)
			return nil, nil
		}),
	}
	if err := app.Uninstall(context.Background(), UninstallOptions{DryRun: true}); err != nil {
		t.Fatalf("Uninstall --dry-run failed: %v", err)
	}
	if len(ran) != 0 {
		t.Fatalf("expected no commands executed in --dry-run, got %v", ran)
	}
	got := out.String()
	for _, want := range []string{"--dry-run", "/data/omb", "10-win.conf", "smb.conf.distribution", "omb-fs-4"} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in dry-run output:\n%s", want, got)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "etc/omb/control.env")); err != nil {
		t.Fatalf("dry-run must not remove files: %v", err)
	}
}

func TestUninstallFullCleansOMBAndPreservesUserData(t *testing.T) {
	root := t.TempDir()
	seedFakeOMBForUninstall(t, root)

	var out bytes.Buffer
	var cmds []string
	app := &App{
		RootDir:  root,
		StateDir: filepath.Join(root, "var/lib/omb/deployment"),
		Lang:     "ru",
		In:       strings.NewReader("uninstall\n"),
		Out:      &out,
		ErrOut:   &out,
		Euid:     func() int { return 0 },
		Runner: relocateRunnerFunc(func(_ context.Context, spec setup.CmdSpec) ([]byte, error) {
			cmds = append(cmds, spec.Name+" "+strings.Join(spec.Args, " "))
			return nil, nil
		}),
	}
	if err := app.Uninstall(context.Background(), UninstallOptions{}); err != nil {
		t.Fatalf("Uninstall failed: %v", err)
	}

	// OMB directories and dynamic units must be gone.
	for _, gone := range []string{
		"etc/omb",
		"var/lib/omb",
		"srv/omb",
		"var/backups/omb",
		"etc/sysctl.d/90-omb-pxe-nat.conf",
		"etc/samba/omb-custom.d/README.txt",
		"etc/systemd/system/var-lib-omb-images-iso.mount",
		"etc/systemd/system/omb-agent.service.d/10-omb-data-mounts.conf",
	} {
		if _, err := os.Stat(filepath.Join(root, gone)); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be removed, err=%v", gone, err)
		}
	}

	// smb.conf must be restored from smb.conf.distribution.
	smbBytes, err := os.ReadFile(filepath.Join(root, "etc/samba/smb.conf"))
	if err != nil || !strings.Contains(string(smbBytes), "workgroup = ORIG") {
		t.Fatalf("expected restored smb.conf, got %q err=%v", string(smbBytes), err)
	}

	// External --data-dir and custom Samba share must be preserved!
	if _, err := os.Stat(filepath.Join(root, "data/omb/iso/important.iso")); err != nil {
		t.Fatalf("external --data-dir must be preserved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "etc/samba/omb-custom.d/10-win.conf")); err != nil {
		t.Fatalf("custom Samba config must be preserved: %v", err)
	}

	joined := strings.Join(cmds, "\n")
	for _, want := range []string{
		"systemctl disable --now omb-control.service",
		"nft delete table ip omb_pxe_nat",
		"smbpasswd -x omb-iso",
		"smbpasswd -x omb-fs-4",
		`DROP DATABASE IF EXISTS "omb_control" WITH (FORCE)`,
		`DROP ROLE IF EXISTS "omb-control"`,
		"userdel omb-control",
		"apt-get purge -y omb",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected command %q in:\n%s", want, joined)
		}
	}
	_ = localstorage.DefaultDataRootStatePath
}
