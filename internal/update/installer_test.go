package update

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalInstallerHandlesLongStdoutLine(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "offline-deploy.sh")
	// Emit a 128 KiB stdout line (exceeds default 64 KiB bufio.Scanner limit) followed by phase marker.
	body := "#!/bin/sh\n" +
		"python3 -c 'print(\"x\" * 131072)'\n" +
		"echo OMB_UPDATE_PHASE=backup\n" +
		"echo OMB_UPDATE_PHASE=apply\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	inst := LocalInstaller{
		Script:        script,
		PublicKey:     filepath.Join(dir, "pub.pem"),
		Address:       "127.0.0.1",
		DeploymentDir: dir,
	}
	var phases []string
	err := inst.Apply(filepath.Join(dir, "repo"), Release{Current: "0.2.9", Target: "0.2.10"}, func(phase string) {
		phases = append(phases, phase)
	})
	if err != nil {
		t.Fatalf("Apply failed on 128 KiB stdout line: %v", err)
	}
	if strings.Join(phases, ",") != "backup,apply" {
		t.Fatalf("phases = %v, want [backup apply]", phases)
	}
}

func TestLocalInstallerCapturesStderrDetail(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "offline-deploy.sh")
	body := "#!/bin/sh\n" +
		"echo 'some noise' >&2\n" +
		"echo 'Service health check failed: omb-control HTTPS check failed (https://192.0.2.60:8443/login) (services: control).' >&2\n" +
		"exit 1\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	inst := LocalInstaller{
		Script:        script,
		PublicKey:     filepath.Join(dir, "pub.pem"),
		Address:       "192.0.2.60",
		DeploymentDir: dir,
	}
	want := "Service health check failed: omb-control HTTPS check failed (https://192.0.2.60:8443/login) (services: control)."
	if _, err := inst.Check(context.Background(), filepath.Join(dir, "repo")); ErrorDetail(err) != want {
		t.Fatalf("Check ErrorDetail = %q, want %q", ErrorDetail(err), want)
	}
	if err := inst.Apply(filepath.Join(dir, "repo"), Release{Current: "0.2.14", Target: "0.2.15"}, func(string) {}); ErrorDetail(err) != want {
		t.Fatalf("Apply ErrorDetail = %q, want %q", ErrorDetail(err), want)
	}
}
