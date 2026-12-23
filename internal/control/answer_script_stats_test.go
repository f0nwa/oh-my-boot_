package control

import (
	"strings"
	"testing"
	"time"

	"omb/internal/boot"
)

func TestResolveAnswerScriptStats(t *testing.T) {
	t1 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 20, 15, 30, 0, 0, time.UTC)
	shaCur := strings.Repeat("a", 64)
	shaOld := strings.Repeat("b", 64)
	shaLin := strings.Repeat("c", 64)
	shaUnknown := strings.Repeat("d", 64)

	raw := []boot.AnswerScriptStats{
		{Kind: "windows", RefKey: "5", AppliedCount: 7, LastAppliedAt: &t2},
		// Ubuntu matched by current SHA and by historical revision SHA -> merged into ID 11.
		{Kind: "ubuntu", RefKey: "inst:101:" + shaCur, AppliedCount: 4, LastAppliedAt: &t2},
		{Kind: "ubuntu", RefKey: "inst:101:" + shaOld, AppliedCount: 2, LastAppliedAt: &t1},
		// Ubuntu fallback via installation ID when SHA is not in revisions.
		{Kind: "ubuntu", RefKey: "inst:102:" + shaUnknown, AppliedCount: 3, LastAppliedAt: &t1},
		// Linux matched by current SHA.
		{Kind: "linux", RefKey: "inst:201:" + shaLin, AppliedCount: 5, LastAppliedAt: &t2},
	}

	installations := []Installation{
		{ID: 101, AutoinstallID: 11},
		{ID: 102, AutoinstallID: 12},
		{ID: 201, LinuxAnswerID: 21},
	}
	ubuntuFiles := []UbuntuAutoinstallSummary{
		{ID: 11, SHA256: shaCur},
		{ID: 12, SHA256: strings.Repeat("e", 64)},
	}
	linuxAnswers := []LinuxAnswerRecord{
		{ID: 21, SHA256: shaLin},
	}
	ubuntuRevs := map[string]int64{
		shaOld: 11,
	}

	win, ubu, lin := resolveAnswerScriptStats(raw, installations, ubuntuFiles, linuxAnswers, ubuntuRevs, nil)
	if win[5].AppliedCount != 7 || win[5].LastAppliedAt == nil || !win[5].LastAppliedAt.Equal(t2) {
		t.Fatalf("unexpected windows stats: %+v", win)
	}
	if ubu[11].AppliedCount != 6 || ubu[11].LastAppliedAt == nil || !ubu[11].LastAppliedAt.Equal(t2) {
		t.Fatalf("unexpected ubuntu merged stats for 11: %+v", ubu[11])
	}
	if ubu[12].AppliedCount != 3 || ubu[12].LastAppliedAt == nil || !ubu[12].LastAppliedAt.Equal(t1) {
		t.Fatalf("unexpected ubuntu fallback stats for 12: %+v", ubu[12])
	}
	if lin[21].AppliedCount != 5 || lin[21].LastAppliedAt == nil || !lin[21].LastAppliedAt.Equal(t2) {
		t.Fatalf("unexpected linux stats: %+v", lin)
	}
}

func TestSortAnswersByApplied(t *testing.T) {
	t1 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 20, 15, 30, 0, 0, time.UTC)

	winRows := []WindowsAnswerVariant{
		{ID: 1, Title: "Zero"},
		{ID: 2, Title: "Mid Older"},
		{ID: 3, Title: "Top"},
		{ID: 4, Title: "Mid Newer"},
	}
	winStats := map[int64]answerScriptStat{
		2: {AppliedCount: 5, LastAppliedAt: &t1},
		3: {AppliedCount: 12, LastAppliedAt: &t1},
		4: {AppliedCount: 5, LastAppliedAt: &t2},
	}
	sortWindowsAnswers(winRows, answerFileUsage{}, winStats, "applied", "desc")
	if winRows[0].ID != 3 || winRows[1].ID != 4 || winRows[2].ID != 2 || winRows[3].ID != 1 {
		t.Fatalf("sortWindowsAnswers(applied desc) = %d,%d,%d,%d; want 3,4,2,1", winRows[0].ID, winRows[1].ID, winRows[2].ID, winRows[3].ID)
	}

	linRows := []LinuxAnswerRecord{
		{ID: 10, Title: "Zero"},
		{ID: 11, Title: "Used"},
	}
	linStats := map[int64]answerScriptStat{
		11: {AppliedCount: 4, LastAppliedAt: &t2},
	}
	sortLinuxAnswers(linRows, answerFileUsage{}, linStats, "applied", "desc")
	if linRows[0].ID != 11 || linRows[1].ID != 10 {
		t.Fatalf("sortLinuxAnswers(applied desc) = %d,%d; want 11,10", linRows[0].ID, linRows[1].ID)
	}
}
