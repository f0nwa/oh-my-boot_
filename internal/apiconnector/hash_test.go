package apiconnector

import (
	"strings"
	"testing"
	"time"

	"omb/internal/boot"
)

func TestComputeFingerprintPriority(t *testing.T) {
	tests := []struct {
		name string
		id   DeviceIdentity
		want string
	}{
		{
			name: "uuid wins over serial mac key",
			id: DeviceIdentity{
				SMBIOSUUID: "  4C4C4544-0052-3210-8038-B5C04F583233 ",
				Serial:     "ABC123456",
				PrimaryMAC: "AA:BB:CC:DD:EE:FF",
				MachineKey: "fallback-key",
			},
			want: "uuid:4c4c4544-0052-3210-8038-b5c04f583233",
		},
		{
			name: "serial wins when uuid empty",
			id: DeviceIdentity{
				SMBIOSUUID: "   ",
				Serial:     " SN-0099AA ",
				PrimaryMAC: "AA:BB:CC:DD:EE:FF",
				MachineKey: "fallback-key",
			},
			want: "serial:sn-0099aa",
		},
		{
			name: "mac wins when uuid and serial empty",
			id: DeviceIdentity{
				PrimaryMAC: " AA:BB:CC:DD:EE:FF ",
				MachineKey: "fallback-key",
			},
			want: "mac:aa:bb:cc:dd:ee:ff",
		},
		{
			name: "key fallback",
			id: DeviceIdentity{
				MachineKey: "  Key-42  ",
			},
			want: "key:key-42",
		},
		{
			name: "all empty",
			id:   DeviceIdentity{},
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ComputeFingerprint(tc.id); got != tc.want {
				t.Fatalf("ComputeFingerprint() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestComputeHardwareHashDeterministic(t *testing.T) {
	if got := ComputeHardwareHash(nil); got != "" {
		t.Fatalf("ComputeHardwareHash(nil) = %q, want empty", got)
	}

	hwA := &boot.InstallReportHardware{
		BIOS:        &boot.InstallReportBIOS{Version: "N3QET45W", Date: "2026-08-14"},
		Motherboard: &boot.InstallReportMotherboard{Manufacturer: "LENOVO", Product: "21HD001CRT"},
		OS:          &boot.InstallReportOSInfo{Name: "Windows 11 Pro", Version: "24H2", Build: "26100.2033"},
		Security:    &boot.InstallReportSecurity{SecureBoot: "enabled", TPMPresent: true, TPMReady: true, TPMVersion: "2.0"},
		CPU:         &boot.InstallReportCPU{Model: "Intel Core i7-1365U", Cores: 10, Threads: 12, Sockets: 1},
		RAM: &boot.InstallReportRAM{
			TotalBytes: 34359738368,
			Type:       "DDR5",
			SpeedMHz:   4800,
			Modules: []boot.InstallReportRAMModule{
				{Slot: "DIMM 1", CapacityBytes: 17179869184, Type: "DDR5", SpeedMHz: 4800, Manufacturer: "Samsung", PartNumber: "M425R2GA3BB0-CQK", Serial: "0002"},
				{Slot: "DIMM 0", CapacityBytes: 17179869184, Type: "DDR5", SpeedMHz: 4800, Manufacturer: "Samsung", PartNumber: "M425R2GA3BB0-CQK", Serial: "0001"},
			},
		},
		Disks: []boot.InstallReportDisk{
			{Model: "WD Blue 1TB", SizeBytes: 1000204886016, BusType: "SATA", MediaType: "SSD", HealthStatus: "Healthy"},
			{Model: "Samsung PM9A1 512GB", SizeBytes: 512110190592, BusType: "NVMe", MediaType: "SSD", HealthStatus: "Healthy"},
		},
		GPUs: []boot.InstallReportGPU{
			{Name: "NVIDIA RTX A500", VRAMBytes: 4294967296},
			{Name: "Intel Iris Xe Graphics", VRAMBytes: 134217728},
		},
		Battery: &boot.InstallReportBattery{
			Name:       "5B10W518",
			Serial:     "BAT-9981",
			DesignMWh:  52500,
			FullMWh:    49100,
			HealthPct:  94,
			CycleCount: 42,
		},
		NICs: []boot.InstallReportNIC{
			{Name: "Wi-Fi", Description: "Intel AX211", MAC: "11:22:33:44:55:66", MediaType: "Wi-Fi"},
			{Name: "Ethernet", Description: "Intel I219-LM", MAC: "aa:bb:cc:dd:ee:ff", MediaType: "Ethernet"},
		},
	}

	// Same hardware with reversed slices and degraded battery metrics.
	hwB := &boot.InstallReportHardware{
		BIOS:        &boot.InstallReportBIOS{Version: "N3QET45W", Date: "2026-08-14"},
		Motherboard: &boot.InstallReportMotherboard{Manufacturer: "LENOVO", Product: "21HD001CRT"},
		OS:          &boot.InstallReportOSInfo{Name: "Windows 11 Pro", Version: "24H2", Build: "26100.2033"},
		Security:    &boot.InstallReportSecurity{SecureBoot: "enabled", TPMPresent: true, TPMReady: true, TPMVersion: "2.0"},
		CPU:         &boot.InstallReportCPU{Model: "Intel Core i7-1365U", Cores: 10, Threads: 12, Sockets: 1},
		RAM: &boot.InstallReportRAM{
			TotalBytes: 34359738368,
			Type:       "DDR5",
			SpeedMHz:   4800,
			Modules: []boot.InstallReportRAMModule{
				{Slot: "DIMM 0", CapacityBytes: 17179869184, Type: "DDR5", SpeedMHz: 4800, Manufacturer: "Samsung", PartNumber: "M425R2GA3BB0-CQK", Serial: "0001"},
				{Slot: "DIMM 1", CapacityBytes: 17179869184, Type: "DDR5", SpeedMHz: 4800, Manufacturer: "Samsung", PartNumber: "M425R2GA3BB0-CQK", Serial: "0002"},
			},
		},
		Disks: []boot.InstallReportDisk{
			{Model: "Samsung PM9A1 512GB", SizeBytes: 512110190592, BusType: "NVMe", MediaType: "SSD", HealthStatus: "Healthy"},
			{Model: "WD Blue 1TB", SizeBytes: 1000204886016, BusType: "SATA", MediaType: "SSD", HealthStatus: "Healthy"},
		},
		GPUs: []boot.InstallReportGPU{
			{Name: "Intel Iris Xe Graphics", VRAMBytes: 134217728},
			{Name: "NVIDIA RTX A500", VRAMBytes: 4294967296},
		},
		Battery: &boot.InstallReportBattery{
			Name:       "5B10W518",
			Serial:     "BAT-9981",
			DesignMWh:  52500,
			FullMWh:    41000, // degraded
			HealthPct:  78,    // degraded
			CycleCount: 310,   // increased
		},
		NICs: []boot.InstallReportNIC{
			{Name: "Ethernet", Description: "Intel I219-LM", MAC: "AA:BB:CC:DD:EE:FF", MediaType: "Ethernet"},
			{Name: "Wi-Fi", Description: "Intel AX211", MAC: "11:22:33:44:55:66", MediaType: "Wi-Fi"},
		},
	}

	hashA := ComputeHardwareHash(hwA)
	hashB := ComputeHardwareHash(hwB)

	if !strings.HasPrefix(hashA, "sha256:") || len(hashA) != len("sha256:")+64 {
		t.Fatalf("unexpected hash format: %q", hashA)
	}
	if hashA != hashB {
		t.Fatalf("expected identical hardware hash despite slice order & battery wear:\n  hashA=%s\n  hashB=%s", hashA, hashB)
	}

	// Ensure input slices were not mutated in place.
	if hwA.RAM.Modules[0].Slot != "DIMM 1" {
		t.Fatalf("ComputeHardwareHash mutated input RAM.Modules slice")
	}

	// Changing battery serial must change hash.
	hwDiffBat := *hwB
	batCopy := *hwB.Battery
	batCopy.Serial = "BAT-NEW-0002"
	hwDiffBat.Battery = &batCopy
	if got := ComputeHardwareHash(&hwDiffBat); got == hashA {
		t.Fatalf("expected different hash when Battery.Serial changes")
	}

	// Changing RAM module must change hash.
	hwDiffRAM := *hwB
	ramCopy := *hwB.RAM
	ramCopy.Modules = append([]boot.InstallReportRAMModule(nil), hwB.RAM.Modules...)
	ramCopy.Modules[0].Serial = "9999"
	hwDiffRAM.RAM = &ramCopy
	if got := ComputeHardwareHash(&hwDiffRAM); got == hashA {
		t.Fatalf("expected different hash when RAM module serial changes")
	}
}

func TestComputePayloadHashIgnoresTransientEventFields(t *testing.T) {
	obs := time.Date(2026, 12, 22, 18, 10, 0, 0, time.UTC)
	sent1 := time.Date(2026, 12, 22, 18, 10, 15, 0, time.UTC)
	sent2 := time.Date(2026, 12, 22, 19, 10, 15, 0, time.UTC)

	env1 := DeviceEnvelope{
		SchemaVersion: SchemaVersion,
		EventID:       "omb:lab-01:report:148",
		EventType:     EventInstallReport,
		ObservedAt:    &obs,
		SentAt:        sent1,
		Source:        SourceMeta{Type: SourceServiceOMB, ID: "lab-01", Name: "Lab 01", Version: "0.2.26-dev.82"},
		Identity:      &DeviceIdentity{Fingerprint: "uuid:1234", SMBIOSUUID: "1234", SourceMachineID: 42},
		Device:        &DeviceInfo{DisplayName: "WS-042", LastIP: "192.0.2.42"},
	}
	env2 := env1
	env2.EventID = "omb:lab-01:sched:42:148:1797966615"
	env2.EventType = EventScheduledSync
	env2.SentAt = sent2

	h1 := ComputePayloadHash(env1)
	h2 := ComputePayloadHash(env2)
	if !strings.HasPrefix(h1, "sha256:") {
		t.Fatalf("unexpected payload hash: %q", h1)
	}
	if h1 != h2 {
		t.Fatalf("expected equal payload hashes for different event_id/event_type/sent_at:\n  h1=%s\n  h2=%s", h1, h2)
	}

	env3 := env1
	devCopy := *env1.Device
	devCopy.Note = "Updated note"
	env3.Device = &devCopy
	if h3 := ComputePayloadHash(env3); h3 == h1 {
		t.Fatalf("expected different payload hash when device note changes")
	}
}
