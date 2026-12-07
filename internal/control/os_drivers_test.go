package control

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsManualInstallWithOSDriversUsesMinimalAnswerXML(t *testing.T) {
	var out strings.Builder
	writeProfileBoot(&out, menuProfile{
		kind:             BootProfileWindowsISO,
		id:               "install_42",
		title:            "Windows 11 Manual",
		base:             "http://10.30.0.10:8080",
		windowsISOID:     17,
		osDriversEnabled: true,
	})
	menu := out.String()
	for _, want := range []string{
		"/assets/windows-profiles/17/omb-answer-setup.cmd",
		"initrd -n omb-answer.xml http://10.30.0.10:8080/boot/os-drivers-answer.xml?installation=42&mac=${netX/mac}",
	} {
		if !strings.Contains(menu, want) {
			t.Fatalf("menu missing %q:\n%s", want, menu)
		}
	}
}

func TestSFTPSanitizePathVirtualOSDrivers(t *testing.T) {
	isoDir := t.TempDir()
	drvDir := t.TempDir()
	srv := NewLocalSFTPServer(isoDir, filepath.Join(t.TempDir(), "host_key"), SFTPHooks{})
	srv.SetOSDriversRoot(drvDir)

	rel, abs, st := srv.sanitizePath("/os-drivers/_common/net.inf")
	if st != sftpStatusOK {
		t.Fatalf("expected sftpStatusOK, got %d", st)
	}
	if rel != "os-drivers/_common/net.inf" {
		t.Fatalf("unexpected rel: %q", rel)
	}
	wantAbs := filepath.Join(srv.osDriversRoot, "_common", "net.inf")
	if abs != wantAbs {
		t.Fatalf("abs = %q, want %q", abs, wantAbs)
	}

	// Traversal out of virtual /os-drivers must be rejected.
	if _, _, st := srv.sanitizePath("/os-drivers/../../etc/passwd"); st == sftpStatusOK {
		t.Fatal("expected traversal out of /os-drivers to be rejected")
	}

	// Symlink inside /os-drivers must be rejected.
	linkPath := filepath.Join(drvDir, "evil")
	if err := os.Symlink("/etc", linkPath); err == nil {
		if _, _, st := srv.sanitizePath("/os-drivers/evil/passwd"); st == sftpStatusOK {
			t.Fatal("expected symlink inside /os-drivers to be rejected")
		}
	}
}

func TestOSDriversTabRendersLibTableWithSourceAndAuthorColumns(t *testing.T) {
	packs := []OSDriverPack{
		{
			ID:         1,
			Slug:       "_common",
			Title:      "Общие драйверы (_common)",
			SourceKind: "fs",
			IsCommon:   true,
			Author:     "admin",
		},
		{
			ID:            2,
			Slug:          "Dell_Latitude_5440",
			Title:         "Dell Latitude 5440",
			Description:   "Чипсет и сеть",
			SourceKind:    "web",
			ModelPatterns: []string{"Latitude 5440", "0B8A*"},
			INFCount:      34,
			FileCount:     742,
			SizeBytes:     1500000000,
			Author:        "operator",
		},
	}

	for _, tc := range []struct {
		lang string
		want []string
	}{
		{
			lang: "ru",
			want: []string{
				`data-os-driver-table`,
				`class="lib-table os-drivers-table"`,
				`<th>Пакет</th>`,
				`<th>Модели SMBIOS</th>`,
				`<th class="col-mid">Состав</th>`,
				`<th class="col-mid">Источник</th>`,
				`<th class="col-mid">Автор</th>`,
				`data-os-driver-row`,
				`Y:\os-drivers\_common`,
				`Y:\os-drivers\Dell_Latitude_5440`,
				`<span class="chip">SMB / SFTP</span>`,
				`<span class="chip">Веб</span>`,
				`<td class="col-mid nowrap">operator</td>`,
				`id="os-driver-delete-dialog-2"`,
			},
		},
		{
			lang: "en",
			want: []string{
				`<th>Package</th>`,
				`<th>SMBIOS models</th>`,
				`<th class="col-mid">Contents</th>`,
				`<th class="col-mid">Source</th>`,
				`<th class="col-mid">Author</th>`,
				`<span class="chip">SMB / SFTP</span>`,
				`<span class="chip">Web</span>`,
			},
		},
	} {
		rec := httptest.NewRecorder()
		render(rec, "drivers", pageData{
			Info: requestContext{
				User: User{ID: 1, Username: "admin", Role: "admin", Language: tc.lang},
				CSRF: "tok",
				Path: "/drivers",
			},
			ActiveTab:        "os",
			OSDriversSMBHost: "omb.example.invalid",
			OSDriverPacks:    packs,
		})
		body := rec.Body.String()
		for _, want := range tc.want {
			if !strings.Contains(body, want) {
				t.Errorf("lang=%s: missing %q in drivers?tab=os HTML", tc.lang, want)
			}
		}
		if strings.Contains(body, "os-pack-card") {
			t.Errorf("lang=%s: unexpected legacy os-pack-card markup", tc.lang)
		}
	}
}
