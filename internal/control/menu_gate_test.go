package control

import (
	"strings"
	"testing"
)

func TestMenuIncludesGateLocalUEFIExitAndMACChoice(t *testing.T) {
	profiles := []menuProfile{
		{
			id:           "install_7",
			title:        "Windows 11 Pro",
			base:         "http://10.30.0.10:8080",
			windowsISOID: 2,
			answerID:     3,
			answerSHA256: strings.Repeat("a", 64),
		},
		{
			id:                 "install_8",
			title:              "Windows 11 Drivers",
			base:               "http://10.30.0.10:8080",
			windowsISOID:       2,
			driverConfigID:     4,
			driverAnswerID:     5,
			driverAnswerSHA256: strings.Repeat("b", 64),
			driverWIMKey:       "drvkey",
		},
	}
	raw, err := buildMenuTreeWithProfilesTimed("oh my boot_", "Diagnostics", "Ready", profiles, nil, 10, true)
	if err != nil {
		t.Fatalf("buildMenuTreeWithProfilesTimed: %v", err)
	}
	script := string(raw)

	if menuLook != "pult-8" {
		t.Fatalf("menuLook = %q, want pult-8", menuLook)
	}
	for _, want := range []string{
		"# omb:look pult-8\n",
		"set omb_gate menu\n",
		"chain --autofree gate?mac=${netX/mac}&uuid=${uuid}&serial=${serial:uristring}&platform=${platform} || echo -n\n",
		"iseq ${omb_gate} local && goto local || echo -n\n",
		":local\nset omb_local 1\niseq ${platform} efi && exit 1 || exit\n",
		"http://10.30.0.10:8080/boot/choice?id=7&mac=${netX/mac}&uuid=${uuid}&serial=${serial:uristring}",
		"http://10.30.0.10:8080/boot/choice?id=8&mac=${netX/mac}&uuid=${uuid}&serial=${serial:uristring}",
		"http://10.30.0.10:8080/assets/windows-answers/3/" + strings.Repeat("a", 64) + "/omb-answer.xml?installation=7",
		"http://10.30.0.10:8080/assets/windows-answers/5/" + strings.Repeat("b", 64) + "/omb-answer.xml?installation=8",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("generated menu missing %q:\n%s", want, script)
		}
	}
}
