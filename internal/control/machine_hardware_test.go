package control

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"omb/internal/boot"
)

func sampleTestHardware() *boot.InstallReportHardware {
	return &boot.InstallReportHardware{
		CPU: &boot.InstallReportCPU{
			Model:   "Intel Core i7-12700",
			Cores:   12,
			Threads: 20,
			Sockets: 1,
		},
		RAM: &boot.InstallReportRAM{
			TotalBytes: 32 << 30,
			Type:       "DDR5",
			SpeedMHz:   4800,
			Modules: []boot.InstallReportRAMModule{
				{Slot: "P0 CHANNEL A / DIMM 0", CapacityBytes: 16 << 30, Type: "DDR5", SpeedMHz: 4800, Manufacturer: "Samsung", PartNumber: "M425R2GA3BB0-CQKOL", Serial: "1234ABCD"},
				{Slot: "P0 CHANNEL B / DIMM 0", CapacityBytes: 16 << 30, Type: "DDR5", SpeedMHz: 4800, Manufacturer: "Samsung"},
			},
		},
		Disks: []boot.InstallReportDisk{
			{Model: "Samsung MZVL21T0HCLR", SizeBytes: 1024209543168, BusType: "NVMe", MediaType: "SSD"},
			{Model: "WDC WD20EZBX", SizeBytes: 2000398934016, BusType: "SATA", MediaType: "HDD"},
		},
		GPUs: []boot.InstallReportGPU{
			{Name: "NVIDIA RTX A2000 12GB", VRAMBytes: 12 << 30},
		},
		BIOS: &boot.InstallReportBIOS{
			Version: "N3XET55W (1.30)",
			Date:    "2026-08-15",
		},
		Motherboard: &boot.InstallReportMotherboard{
			Manufacturer: "LENOVO",
			Product:      "21HM002CRT",
		},
		OS: &boot.InstallReportOSInfo{
			Name:    "Windows 11 Pro",
			Version: "24H2",
			Build:   "26100.2894",
		},
		Security: &boot.InstallReportSecurity{
			SecureBoot: "enabled",
			TPMPresent: true,
			TPMReady:   true,
			TPMVersion: "2.0",
		},
		Battery: &boot.InstallReportBattery{
			Name:       "5B10W518",
			Serial:     "4182",
			HealthPct:  84,
			FullMWh:    48200,
			DesignMWh:  57000,
			CycleCount: 112,
		},
		NICs: []boot.InstallReportNIC{
			{Name: "Ethernet", Description: "Intel I219-LM", MAC: "bc:24:11:0a:91:c4", MediaType: "Ethernet"},
			{Name: "Wi-Fi", Description: "Intel Wi-Fi 6E AX211", MAC: "aa:bb:cc:dd:ee:ff", MediaType: "Wi-Fi"},
		},
	}
}

func TestMachineHardwareSearchAndCSV(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 11, 5, 0, 0, time.UTC)
	hw := sampleTestHardware()
	mac := "bc:24:11:0a:91:c4"
	store := machinesFixture()
	store.machines = map[string]MachineInfo{
		mac: {
			MAC:          mac,
			FirstSeen:    t0,
			LastSeen:     t0,
			Name:         "CAD-WS-02",
			OSHostname:   "WS-CAD-02",
			Manufacturer: "Lenovo",
			Product:      "ThinkStation P360",
			Serial:       "PF4A91K2",
			Hardware:     hw,
			HardwareOS:   "windows",
			HardwareAt:   &t0,
		},
	}

	// 1. Multi-token search on /machines finds by CPU, DDR, RAM, disk, GPU, BIOS, motherboard, OS, TPM, Secure Boot, battery, and NIC.
	for _, q := range []string{
		"i7-12700", "DDR5", "32 ГБ", "32 GB", "M425R2GA3BB0-CQKOL", "1234ABCD", "MZVL21T0HCLR", "RTX A2000", "NVMe Samsung",
		"N3XET55W", "21HM002CRT", "26100.2894", "TPM 2.0", "Secure Boot", "4182", "AX211", "aa:bb:cc:dd:ee:ff",
	} {
		list := buildMachineList([]MachineInfo{store.machines[mac]}, q, "last", nil, "", 0, 50)
		if len(list.Rows) != 1 {
			t.Fatalf("query %q expected 1 match, got %d", q, len(list.Rows))
		}
	}

	// 1b. Global search (⌘K /search) finds machines by BIOS, motherboard, OS build, TPM, and NIC.
	srv := &Server{Store: store}
	for _, q := range []string{"N3XET55W", "21HM002CRT", "26100.2894", "4182", "AX211"} {
		sreq := httptest.NewRequest(http.MethodGet, "/search?q="+q, nil)
		sreq.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
		sres := httptest.NewRecorder()
		srv.Handler().ServeHTTP(sres, sreq)
		if sres.Code != http.StatusOK || !strings.Contains(sres.Body.String(), mac) {
			t.Fatalf("global /search?q=%s expected machine %s, status=%d body=%s", q, mac, sres.Code, sres.Body.String())
		}
	}

	// 2. CSV export includes CPU, RAM, Storage and Graphics columns and re-import ignores them.
	req := httptest.NewRequest(http.MethodGet, "/machines.csv", nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	res := httptest.NewRecorder()
	srv.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("GET /machines.csv status=%d", res.Code)
	}
	csvBody := res.Body.String()
	for _, want := range []string{
		"CPU;RAM;Накопители;Видеокарта",
		"Intel Core i7-12700",
		"32 ГБ DDR5",
		"P0 CHANNEL A / DIMM 0: 16 ГБ · 4800 МГц · Samsung · M425R2GA3BB0-CQKOL · S/N 1234ABCD",
		"Samsung MZVL21T0HCLR 1 ТБ NVMe SSD",
		"NVIDIA RTX A2000 12GB (12 ГБ VRAM)",
	} {
		if !strings.Contains(csvBody, want) {
			t.Fatalf("CSV missing %q:\n%s", want, csvBody)
		}
	}

	parsed, err := parseMachineCSV(res.Body.Bytes())
	if err != nil {
		t.Fatalf("parseMachineCSV: %v", err)
	}
	if len(parsed.Errors) != 0 {
		t.Fatalf("unexpected CSV import errors: %+v", parsed.Errors)
	}
	ignored := strings.Join(parsed.Ignored, ",")
	for _, col := range []string{"CPU", "RAM", "Накопители", "Видеокарта"} {
		if !strings.Contains(ignored, col) {
			t.Fatalf("expected %q to be in Ignored columns, got %q", col, ignored)
		}
	}
}

func TestMachinePageRendersHardwareCardAndReportTab(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 11, 5, 0, 0, time.UTC)
	hw := sampleTestHardware()
	mac := "bc:24:11:0a:91:c4"

	data := pageData{
		Info:      requestContext{User: User{Username: "admin", Role: "admin", Language: langRU}},
		MACFilter: mac,
		Machine: &machineCard{
			MachineInfo: MachineInfo{
				MAC:        mac,
				FirstSeen:  t0,
				LastSeen:   t0,
				Name:       "CAD-WS-02",
				Hardware:   hw,
				HardwareOS: "windows",
				HardwareAt: &t0,
			},
			Known: true,
		},
		MachineInstallReport: &boot.InstallReportRecord{
			ID:        42,
			MAC:       mac,
			OSKind:    boot.InstallReportOSWindows,
			Hostname:  "WS-CAD-02",
			Serial:    "PF4A91K2",
			CreatedAt: t0,
			Detail: boot.InstallReportDetail{
				Hardware: hw,
			},
		},
		MachineTab: "reports",
	}

	rec := httptest.NewRecorder()
	render(rec, "machine", data)
	body := rec.Body.String()
	for _, want := range []string{
		`class="machine-hw-section"`,
		`class="machine-hw-facts"`,
		`data-report-tab="hardware"`,
		`data-report-panel="hardware"`,
		"Intel Core i7-12700",
		"12 яд. / 20 пот.",
		"32 ГБ",
		"DDR5",
		"P0 CHANNEL A / DIMM 0: 16 ГБ · 4800 МГц · Samsung · M425R2GA3BB0-CQKOL · S/N 1234ABCD",
		"P0 CHANNEL B / DIMM 0: 16 ГБ · 4800 МГц · Samsung",
		"Samsung MZVL21T0HCLR",
		"NVMe SSD",
		"NVIDIA RTX A2000 12GB",
		"12 ГБ VRAM",
		"Windows 11 Pro 24H2",
		"26100.2894",
		"N3XET55W (1.30)",
		"2026-08-15",
		"LENOVO 21HM002CRT",
		"Secure Boot включён",
		"TPM 2.0 (готов)",
		"84%",
		"48.2 / 57.0 Вт·ч · 112 цикл. · S/N 4182",
		"Intel Wi-Fi 6E AX211",
		"aa:bb:cc:dd:ee:ff",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("machine page RU missing %q", want)
		}
	}

	// English render must contain EN labels and no Russian text in hardware section.
	data.Info.User.Language = langEN
	recEN := httptest.NewRecorder()
	render(recEN, "machine", data)
	bodyEN := recEN.Body.String()
	for _, want := range []string{
		"Hardware", "CPU", "Memory (RAM)", "Storage", "Graphics",
		"12C / 20T", "32 GB", "12 GB VRAM",
		"Motherboard", "Security", "Secure Boot enabled", "TPM 2.0 (ready)",
		"Battery", "84%", "48.2 / 57.0 Wh · 112 cycles · S/N 4182", "Network adapters",
	} {
		if !strings.Contains(bodyEN, want) {
			t.Fatalf("machine page EN missing %q", want)
		}
	}
}
