package control

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestNormalizeSoftwarePackageAndSuccessCodes(t *testing.T) {
	p, err := normalizeSoftwarePackage(SoftwarePackage{
		Slug:           "7Zip-X64",
		Name:           "7-Zip 24.09",
		TargetOS:       "windows",
		ActionMode:     "install",
		ExecContext:    "system",
		InstallCommand: "msiexec /i 7z.msi /qn",
	})
	if err != nil {
		t.Fatalf("normalizeSoftwarePackage: %v", err)
	}
	if p.Slug != "7zip-x64" || p.SuccessCodes != "0,3010" || p.TimeoutSeconds != 600 {
		t.Fatalf("unexpected normalized package: %+v", p)
	}
	codes := parseSuccessCodes("0, 3010, 1641, 0")
	if len(codes) != 3 || codes[0] != 0 || codes[1] != 3010 || codes[2] != 1641 {
		t.Fatalf("unexpected success codes: %+v", codes)
	}

	if _, err := normalizeSoftwarePackage(SoftwarePackage{
		Slug:       "../evil",
		ActionMode: "copy",
	}); err == nil {
		t.Fatalf("expected error for unsafe slug")
	}

	if _, err := normalizeSoftwarePackage(SoftwarePackage{
		Slug:       "no-cmd",
		ActionMode: "install",
	}); err == nil {
		t.Fatalf("expected error for missing install command")
	}
}

func TestEvaluateMachineAttentionSoftwareErrors(t *testing.T) {
	now := time.Now().UTC()
	m := MachineInfo{
		MAC:                             "aa:bb:cc:dd:ee:10",
		LastReportID:                    7,
		LastReportAt:                    &now,
		LastReportSoftwareFailedCount:   2,
		LastReportSoftwareFailedPreview: "VPN (exit 1603)",
	}
	p := DefaultMachineAttentionPolicy()
	st := EvaluateMachineAttention(m, p, langRU)
	if !st.Active || !st.HasSoftwareErrors || st.Severity != "error" {
		t.Fatalf("expected active error attention for software failures, got %+v", st)
	}

	p.CheckSoftwareErrors = false
	stOff := EvaluateMachineAttention(m, p, langRU)
	if stOff.Active || stOff.HasSoftwareErrors {
		t.Fatalf("expected no attention when CheckSoftwareErrors=false, got %+v", stOff)
	}
}

func TestAllRowMenuPopoversHaveDataRowMenuTrigger(t *testing.T) {
	entries, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil {
		t.Fatalf("glob templates: %v", err)
	}
	popRe := regexp.MustCompile(`<div[^>]*id="([^"]+)"[^>]*class="[^"]*row-menu-popover[^"]*"`)
	popReAlt := regexp.MustCompile(`<div[^>]*class="[^"]*row-menu-popover[^"]*"[^>]*id="([^"]+)"`)
	for _, name := range entries {
		b, err := templateFS.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		src := string(b)
		var ids []string
		for _, m := range popRe.FindAllStringSubmatch(src, -1) {
			ids = append(ids, m[1])
		}
		for _, m := range popReAlt.FindAllStringSubmatch(src, -1) {
			ids = append(ids, m[1])
		}
		for _, id := range ids {
			trigRe := regexp.MustCompile(`<button\b[^>]*data-row-menu[^>]*popovertarget="` + regexp.QuoteMeta(id) + `"`)
			trigReAlt := regexp.MustCompile(`<button\b[^>]*popovertarget="` + regexp.QuoteMeta(id) + `"[^>]*data-row-menu`)
			if !trigRe.MatchString(src) && !trigReAlt.MatchString(src) {
				t.Errorf("%s: row-menu-popover #%s has no <button data-row-menu popovertarget=%q>", name, id, id)
			}
		}
	}
}

func TestSoftwareAndPostScriptsUIButtonsAndDeleteConfirm(t *testing.T) {
	swList, err := templateFS.ReadFile("templates/software.html")
	if err != nil {
		t.Fatalf("read software.html: %v", err)
	}
	swListStr := string(swList)
	if strings.Contains(swListStr, `+ {{t "Создать пакет"}}`) {
		t.Errorf("software.html still has redundant '+' prefix on primary button")
	}
	for _, forbidden := range []string{`data-bulk-all`, `data-bulk-item`} {
		if strings.Contains(swListStr, forbidden) {
			t.Errorf("software.html still contains unwired attribute %q", forbidden)
		}
	}
	for _, want := range []string{
		`id="software-delete-dialog"`,
		`data-sw-pkg-delete=`,
		`data-bulk-bar="software"`,
		`data-bulk-select-all="software"`,
		`data-bulk-select-row data-bulk-group="software"`,
		`id="software-bulk-delete-dialog"`,
		`Пакет используется в загрузках или наборах ПО — сначала отвяжите его`,
	} {
		if !strings.Contains(swListStr, want) {
			t.Errorf("software.html missing %q", want)
		}
	}

	psList, err := templateFS.ReadFile("templates/post_scripts.html")
	if err != nil {
		t.Fatalf("read post_scripts.html: %v", err)
	}
	if strings.Contains(string(psList), `+ {{t "Новый пост-скрипт"}}`) {
		t.Errorf("post_scripts.html still has redundant '+' prefix on primary button")
	}

	swDetail, err := templateFS.ReadFile("templates/software_detail.html")
	if err != nil {
		t.Fatalf("read software_detail.html: %v", err)
	}
	detailStr := string(swDetail)
	for _, want := range []string{
		`id="software-file-delete-dialog"`,
		`data-sw-file-del-name`,
		`data-sw-file-del-path`,
		`data-sw-file-delete="{{.Path}}"`,
		`$d.CanDeleteRole`,
		`Пакет используется в загрузках или наборах ПО — сначала отвяжите его`,
	} {
		if !strings.Contains(detailStr, want) {
			t.Errorf("software_detail.html missing %q", want)
		}
	}
}
