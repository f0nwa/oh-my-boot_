package apiconnector

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"omb/internal/boot"
)

// ComputeFingerprint returns a deterministic cross-sender device identifier
// using priority: uuid -> serial -> mac -> key.
func ComputeFingerprint(id DeviceIdentity) string {
	if v := strings.ToLower(strings.TrimSpace(id.SMBIOSUUID)); v != "" {
		return "uuid:" + v
	}
	if v := strings.ToLower(strings.TrimSpace(id.Serial)); v != "" {
		return "serial:" + v
	}
	if v := strings.ToLower(strings.TrimSpace(id.PrimaryMAC)); v != "" {
		return "mac:" + v
	}
	if v := strings.ToLower(strings.TrimSpace(id.MachineKey)); v != "" {
		return "key:" + v
	}
	return ""
}

// ComputeHardwareHash computes a deterministic sha256:<hex> hash of a
// normalized hardware snapshot. Slices are sorted by stable keys and dynamic
// battery wear fields (FullMWh, HealthPct, CycleCount) are excluded.
func ComputeHardwareHash(hw *boot.InstallReportHardware) string {
	if hw == nil {
		return ""
	}
	norm := normalizeHardware(hw)
	raw, _ := json.Marshal(norm)
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ComputePayloadHash computes a deterministic sha256:<hex> hash of the stable
// portion of a DeviceEnvelope, ignoring transient fields (event_id, event_type,
// sent_at) and normalizing hardware order/battery wear.
func ComputePayloadHash(env DeviceEnvelope) string {
	stable := env
	stable.EventID = ""
	stable.EventType = ""
	stable.SentAt = time.Time{}

	if env.Identity != nil {
		idCopy := *env.Identity
		if len(env.Identity.MACs) > 0 {
			macs := make([]string, len(env.Identity.MACs))
			for i, m := range env.Identity.MACs {
				macs[i] = strings.ToLower(strings.TrimSpace(m))
			}
			slices.Sort(macs)
			idCopy.MACs = macs
		}
		stable.Identity = &idCopy
	}
	if env.Hardware != nil {
		stable.Hardware = normalizeHardware(env.Hardware)
	}

	raw, _ := json.Marshal(stable)
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func normalizeHardware(hw *boot.InstallReportHardware) *boot.InstallReportHardware {
	if hw == nil {
		return nil
	}
	out := &boot.InstallReportHardware{}

	if hw.BIOS != nil {
		v := *hw.BIOS
		out.BIOS = &v
	}
	if hw.Motherboard != nil {
		v := *hw.Motherboard
		out.Motherboard = &v
	}
	if hw.OS != nil {
		v := *hw.OS
		out.OS = &v
	}
	if hw.Security != nil {
		v := *hw.Security
		out.Security = &v
	}
	if hw.CPU != nil {
		v := *hw.CPU
		out.CPU = &v
	}
	if hw.RAM != nil {
		r := *hw.RAM
		if len(hw.RAM.Modules) > 0 {
			mods := make([]boot.InstallReportRAMModule, len(hw.RAM.Modules))
			copy(mods, hw.RAM.Modules)
			slices.SortFunc(mods, func(a, b boot.InstallReportRAMModule) int {
				return cmp.Or(
					cmp.Compare(a.Slot, b.Slot),
					cmp.Compare(a.Manufacturer, b.Manufacturer),
					cmp.Compare(a.PartNumber, b.PartNumber),
					cmp.Compare(a.Serial, b.Serial),
					cmp.Compare(a.Type, b.Type),
					cmp.Compare(a.CapacityBytes, b.CapacityBytes),
					cmp.Compare(a.SpeedMHz, b.SpeedMHz),
				)
			})
			r.Modules = mods
		}
		out.RAM = &r
	}
	if len(hw.Disks) > 0 {
		disks := make([]boot.InstallReportDisk, len(hw.Disks))
		copy(disks, hw.Disks)
		slices.SortFunc(disks, func(a, b boot.InstallReportDisk) int {
			return cmp.Or(
				cmp.Compare(a.Model, b.Model),
				cmp.Compare(a.BusType, b.BusType),
				cmp.Compare(a.MediaType, b.MediaType),
				cmp.Compare(a.HealthStatus, b.HealthStatus),
				cmp.Compare(a.SizeBytes, b.SizeBytes),
			)
		})
		out.Disks = disks
	}
	if len(hw.GPUs) > 0 {
		gpus := make([]boot.InstallReportGPU, len(hw.GPUs))
		copy(gpus, hw.GPUs)
		slices.SortFunc(gpus, func(a, b boot.InstallReportGPU) int {
			return cmp.Or(
				cmp.Compare(a.Name, b.Name),
				cmp.Compare(a.VRAMBytes, b.VRAMBytes),
			)
		})
		out.GPUs = gpus
	}
	if hw.Battery != nil {
		// Only include static battery identity/design capacity; omit dynamic
		// wear fields (FullMWh, HealthPct, CycleCount).
		out.Battery = &boot.InstallReportBattery{
			Name:      hw.Battery.Name,
			Serial:    hw.Battery.Serial,
			DesignMWh: hw.Battery.DesignMWh,
		}
	}
	if len(hw.NICs) > 0 {
		nics := make([]boot.InstallReportNIC, len(hw.NICs))
		for i, n := range hw.NICs {
			n.MAC = strings.ToLower(strings.TrimSpace(n.MAC))
			nics[i] = n
		}
		slices.SortFunc(nics, func(a, b boot.InstallReportNIC) int {
			return cmp.Or(
				cmp.Compare(a.MAC, b.MAC),
				cmp.Compare(a.Name, b.Name),
				cmp.Compare(a.Description, b.Description),
				cmp.Compare(a.MediaType, b.MediaType),
			)
		})
		out.NICs = nics
	}

	return out
}
