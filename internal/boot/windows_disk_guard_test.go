package boot

import (
	"bytes"
	"html"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"omb/internal/unattend"
)

func generatePEAnswerXML(t *testing.T, layout unattend.PartitionLayout, target unattend.TargetDiskSettings) []byte {
	t.Helper()
	d, err := unattend.LoadData()
	if err != nil {
		t.Fatalf("LoadData: %v", err)
	}
	cfg := unattend.Default()
	cfg.PESettings = unattend.GeneratePESettings{
		PartitionSettings: unattend.UnattendedPartitionSettings{
			TargetDiskSettings: target,
			PartitionLayout:    layout,
			RecoveryMode:       "Partition",
			SystemSize:         300,
			RecoverySize:       1000,
		},
		InstallFromSettings: unattend.EditionInstallFromSettings{Edition: "pro"},
		PagingFileSettings:  unattend.AutomaticPagingFileSettings{},
	}
	xmlBytes, _, err := unattend.Build(d, cfg)
	if err != nil {
		t.Fatalf("unattend.Build: %v", err)
	}
	return xmlBytes
}

func assertRunSyncWellFormedAndWithinLimit(t *testing.T, raw []byte) []string {
	t.Helper()
	if !xmlIsWellFormed(raw) {
		t.Fatal("resulting XML is not well-formed")
	}
	s := string(raw)
	peLoc := reWindowsPESettings.FindStringSubmatchIndex(s)
	if peLoc == nil {
		t.Fatal("missing windowsPE settings")
	}
	peBody := s[peLoc[4]:peLoc[5]]
	rsLoc := reRunSynchronousBlock.FindStringSubmatchIndex(peBody)
	if rsLoc == nil {
		t.Fatal("missing RunSynchronous in windowsPE")
	}
	rsBody := peBody[rsLoc[4]:rsLoc[5]]
	cmds := reRunSyncCommand.FindAllString(rsBody, -1)
	if len(cmds) == 0 {
		t.Fatal("no RunSynchronousCommand entries")
	}
	paths := make([]string, 0, len(cmds))
	for i, c := range cmds {
		om := reRunSyncOrder.FindStringSubmatch(c)
		if len(om) == 0 {
			t.Fatalf("command %d missing Order", i+1)
		}
		wantOrder := "<Order>" + strconv.Itoa(i+1) + "</Order>"
		if om[0] != wantOrder {
			t.Fatalf("command %d has %s, want %s", i+1, om[0], wantOrder)
		}
		pm := reRunSyncPath.FindStringSubmatch(c)
		if len(pm) < 2 {
			t.Fatalf("command %d missing Path", i+1)
		}
		p := strings.TrimSpace(html.UnescapeString(pm[1]))
		if len(p) >= 259 {
			t.Fatalf("command %d Path length %d >= 259: %s", i+1, len(p), p)
		}
		paths = append(paths, p)
	}
	return paths
}

func TestGuardWindowsPEDiskZeroPECmdAutomatic(t *testing.T) {
	raw := generatePEAnswerXML(t, "Automatic", unattend.FixedTargetDiskSettings{Index: 0})
	out := guardWindowsPEDiskZero(raw)
	if bytes.Equal(out, raw) {
		t.Fatal("expected guardWindowsPEDiskZero to rewrite pe.cmd with SELECT DISK=0")
	}
	paths := assertRunSyncWellFormedAndWithinLimit(t, out)

	var (
		callIdx        = -1
		gptIdx         = -1
		vbsSetupIdx    = -1
		cmdSetupIdx    = -1
		execPEIdx      = -1
		targetDiskRefs = 0
	)
	for i, p := range paths {
		if strings.Contains(p, `echo:echo:SELECT DISK=0`) {
			t.Fatalf("SELECT DISK=0 still present at %d: %s", i, p)
		}
		targetDiskRefs += strings.Count(p, `echo:echo:SELECT DISK=^%TARGET_DISK^%`)
		if strings.Contains(p, `call X:\omb-disk.cmd`) && callIdx < 0 {
			callIdx = i
		}
		if strings.Contains(p, `^>X:\GPT.txt`) && gptIdx < 0 {
			gptIdx = i
		}
		if strings.Contains(p, `>X:\omb-disk.vbs`) && vbsSetupIdx < 0 {
			vbsSetupIdx = i
		}
		if strings.Contains(p, `>X:\omb-disk.cmd`) && cmdSetupIdx < 0 {
			cmdSetupIdx = i
		}
		if strings.EqualFold(p, `cmd.exe /c "X:\pe.cmd"`) && execPEIdx < 0 {
			execPEIdx = i
		}
	}
	if targetDiskRefs != 2 {
		t.Fatalf("expected 2 TARGET_DISK references (GPT + MBR), got %d", targetDiskRefs)
	}
	if callIdx < 0 || gptIdx < 0 || callIdx >= gptIdx {
		t.Fatalf("expected call X:\\omb-disk.cmd (%d) before >X:\\GPT.txt (%d)", callIdx, gptIdx)
	}
	if vbsSetupIdx < 0 || cmdSetupIdx < 0 || execPEIdx < 0 || !(vbsSetupIdx < cmdSetupIdx && cmdSetupIdx < execPEIdx) {
		t.Fatalf("unexpected setup order: vbs=%d cmd=%d exec=%d", vbsSetupIdx, cmdSetupIdx, execPEIdx)
	}

	// Idempotent on second call.
	if out2 := guardWindowsPEDiskZero(out); !bytes.Equal(out2, out) {
		t.Fatal("guardWindowsPEDiskZero is not idempotent on pe.cmd")
	}

	// Composes cleanly with softenWindowsPEBCDEdit and injectPECmdOSDrivers.
	combined := softenWindowsPEBCDEdit(raw)
	combined = guardWindowsPEDiskZero(combined)
	combined = injectPECmdOSDrivers(combined, []OSDriverTarget{{Path: `Y:\os-drivers\_common`, Label: "_common", Recurse: true}}, "198.51.100.10:8080", "aa:bb:cc:dd:ee:ff")
	assertRunSyncWellFormedAndWithinLimit(t, combined)
}

func TestGuardWindowsPEDiskZeroPECmdFixedLayout(t *testing.T) {
	raw := generatePEAnswerXML(t, "GPT", unattend.FixedTargetDiskSettings{Index: 0})
	out := guardWindowsPEDiskZero(raw)
	paths := assertRunSyncWellFormedAndWithinLimit(t, out)
	joined := strings.Join(paths, "\n")
	if strings.Contains(joined, `SELECT DISK=0`) {
		t.Fatal("SELECT DISK=0 should be replaced")
	}
	if !strings.Contains(joined, `echo:echo:SELECT DISK=^%TARGET_DISK^%`) {
		t.Fatalf("expected %s in X:\\diskpart.txt", `SELECT DISK=^%TARGET_DISK^%`)
	}
	if !strings.Contains(joined, `call X:\omb-disk.cmd`) {
		t.Fatal("expected call X:\\omb-disk.cmd")
	}
}

func TestGuardWindowsPEDiskZeroSkipsExistingTargetScriptAndNonZero(t *testing.T) {
	rawGenerated := generatePEAnswerXML(t, "Automatic", unattend.GeneratedTargetDiskSettings{
		AssertInterfaceType: true,
		AssertMediaType:     true,
	})
	if out := guardWindowsPEDiskZero(rawGenerated); !bytes.Equal(out, rawGenerated) {
		t.Fatal("should not modify pe.cmd that already uses GeneratedTargetDiskSettings")
	}

	rawDisk1 := generatePEAnswerXML(t, "Automatic", unattend.FixedTargetDiskSettings{Index: 1})
	if out := guardWindowsPEDiskZero(rawDisk1); !bytes.Equal(out, rawDisk1) {
		t.Fatal("should not modify pe.cmd that explicitly targets disk 1")
	}
}

func TestGuardWindowsPEDiskZeroLegacySchneegans(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "unattend", "testdata", "foreign", "schneegans-old.xml"))
	if err != nil {
		t.Fatalf("read schneegans-old.xml: %v", err)
	}
	out := guardWindowsPEDiskZero(raw)
	if bytes.Equal(out, raw) {
		t.Fatal("expected legacy schneegans XML to receive Disk 0 USB guard")
	}
	paths := assertRunSyncWellFormedAndWithinLimit(t, out)

	var vbsIdx, checkIdx, diskpartIdx = -1, -1, -1
	for i, p := range paths {
		if strings.Contains(p, `>X:\omb-disk.vbs`) && vbsIdx < 0 {
			vbsIdx = i
		}
		if strings.Contains(p, `X:\omb-disk.vbs //Nologo check0`) && checkIdx < 0 {
			checkIdx = i
		}
		if reDiskpartExecCmd.MatchString(p) && diskpartIdx < 0 {
			diskpartIdx = i
		}
	}
	if vbsIdx < 0 || checkIdx < 0 || diskpartIdx < 0 || !(vbsIdx < checkIdx && checkIdx < diskpartIdx) {
		t.Fatalf("unexpected legacy guard order: vbs=%d check=%d diskpart=%d", vbsIdx, checkIdx, diskpartIdx)
	}

	// Idempotent on second call.
	if out2 := guardWindowsPEDiskZero(out); !bytes.Equal(out2, out) {
		t.Fatal("guardWindowsPEDiskZero is not idempotent on legacy schneegans XML")
	}
}
