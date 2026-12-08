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
		{
			ID:         3,
			Slug:       "HP_Unused",
			Title:      "HP Unused",
			SourceKind: "web",
			Author:     "admin",
		},
	}
	usage := buildOSDriverPackUsage(packs, []Installation{
		{ID: 10, Title: "Win11 Auto", OSDriversMode: OSDriversModeAuto},
		{ID: 11, Title: "Win11 Auto 2", OSDriversMode: OSDriversModeAuto},
		{ID: 12, Title: "Win11 Dell Manual", OSDriversMode: OSDriversModeManual, OSDriverPackIDs: []int64{2}},
		{ID: 13, Title: "Win11 Off", OSDriversMode: OSDriversModeOff},
	})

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
				`<th class="col-mid">Где применяется</th>`,
				`<th class="col-mid">Источник</th>`,
				`<th class="col-mid">Автор</th>`,
				`data-os-driver-row`,
				`Y:\os-drivers\_common`,
				`Y:\os-drivers\Dell_Latitude_5440`,
				`Авто · 2 загр.`,
				`href="/installations/12/edit">Win11 Dell Manual</a>`,
				`вручную · авто: 2`,
				`Не используется`,
				`<span class="chip">SMB / SFTP</span>`,
				`<span class="chip">Веб</span>`,
				`<td class="col-mid nowrap">operator</td>`,
				`href="/drivers/os/2"`,
				`popovertarget="os-driver-menu-2"`,
				`id="os-driver-delete-dialog-2"`,
			},
		},
		{
			lang: "en",
			want: []string{
				`<th>Package</th>`,
				`<th>SMBIOS models</th>`,
				`<th class="col-mid">Contents</th>`,
				`<th class="col-mid">Where used</th>`,
				`<th class="col-mid">Source</th>`,
				`<th class="col-mid">Author</th>`,
				`Auto · 2 entries`,
				`manual · auto: 2`,
				`<span class="chip">SMB / SFTP</span>`,
				`<span class="chip">Web</span>`,
				`Open pack`,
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
			ActiveTab:     "os",
			OSDriverPacks: packs,
			OSDriverUsage: usage,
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
		if strings.Contains(body, "os-access-bar") {
			t.Errorf("lang=%s: unexpected legacy os-access-bar hint markup", tc.lang)
		}
	}
}

func TestOSDriverPackPageRendersUnifiedPropsAndContents(t *testing.T) {
	pack := OSDriverPack{
		ID:            7,
		Slug:          "Lenovo_E14_intel",
		Title:         "Lenovo E14 intel",
		Description:   "Чипсет и Wi-Fi",
		SourceKind:    "fs",
		ModelPatterns: []string{"*Lenovo E14 intel*"},
		INFCount:      88,
		FileCount:     1918,
		SizeBytes:     3600000000,
		Author:        "admin",
	}
	models := []KnownMachineModel{
		{Manufacturer: "LENOVO", Product: "21HD0012RT", Count: 4},
		{Manufacturer: "LENOVO", Product: "21HD0045US", Count: 3},
	}

	for _, tc := range []struct {
		lang string
		role string
		want []string
		deny []string
	}{
		{
			lang: "ru",
			role: "admin",
			want: []string{
				`href="/drivers?tab=os"`,
				`Модели и свойства`,
				`Состав и файлы`,
				`id="os-pack-contents-root"`,
				`data-can-delete="1"`,
				`id="os-model-smart-suggest"`,
				`id="os-model-picker-dialog"`,
				`id="os-driver-add-dialog"`,
				`id="os-driver-delete-pack-dialog"`,
			},
		},
		{
			lang: "en",
			role: "observer",
			want: []string{
				`OS Drivers (by model)`,
				`Models &amp; properties`,
				`Contents &amp; files`,
				`data-can-delete="0"`,
				`data-readonly="1"`,
			},
			deny: []string{
				`id="os-driver-add-dialog"`,
				`id="os-driver-delete-pack-dialog"`,
			},
		},
	} {
		rec := httptest.NewRecorder()
		render(rec, "os_driver_pack", pageData{
			Info:                   requestContext{User: User{ID: 1, Username: "admin", Role: tc.role, Language: tc.lang}, CSRF: "tok", Path: "/drivers/os/7"},
			OSDriverPack:           pack,
			KnownMachineModels:     models,
			KnownMachineModelsJSON: marshalKnownMachineModels(models),
		})
		body := rec.Body.String()
		for _, want := range tc.want {
			if !strings.Contains(body, want) {
				t.Errorf("lang=%s role=%s: missing %q", tc.lang, tc.role, want)
			}
		}
		for _, deny := range tc.deny {
			if strings.Contains(body, deny) {
				t.Errorf("lang=%s role=%s: unexpected %q", tc.lang, tc.role, deny)
			}
		}
	}
}
