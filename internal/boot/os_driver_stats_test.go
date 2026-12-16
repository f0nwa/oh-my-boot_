package boot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestParseOSDriversEventPacks(t *testing.T) {
	got := parseOSDriversEventPacks("/boot/os-drivers?packs=Lenovo_E14_intel%2FWLAN%2CLenovo_E14_intel%2FAudio%2C_common%2C..%2Fbad")
	if len(got) != 2 || got[0] != "Lenovo_E14_intel" || got[1] != "_common" {
		t.Fatalf("unexpected parsed packs: %+v", got)
	}
	if len(parseOSDriversEventPacks("/boot/os-drivers")) != 0 {
		t.Fatal("expected empty slice for missing packs param")
	}
}

func TestParseOSDriversRunEvent(t *testing.T) {
	slug, st, code, ok := parseOSDriversRunEvent("/boot/os-drivers-report?pack=Lenovo_E14_intel&status=error&code=2")
	if !ok || slug != "Lenovo_E14_intel" || st != "error" || code != 2 {
		t.Fatalf("unexpected run event: slug=%q st=%q code=%d ok=%v", slug, st, code, ok)
	}
	slug2, st2, code2, ok2 := parseOSDriversRunEvent("/boot/os-drivers-report?pack=Dell_5440&status=ok&code=0")
	if !ok2 || slug2 != "Dell_5440" || st2 != "ok" || code2 != 0 {
		t.Fatalf("unexpected ok event: slug=%q st=%q code=%d ok=%v", slug2, st2, code2, ok2)
	}
}

func TestMergeOSDriverRecentRunsUpgradesAssigned(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	existing := []OSDriverPackRecentRun{
		{MachineKey: "uuid:aaa", MAC: "aa:bb:cc:dd:ee:01", Status: "assigned", At: t0},
		{MachineKey: "uuid:bbb", MAC: "aa:bb:cc:dd:ee:02", Status: "ok", At: t0.Add(-10 * time.Minute)},
	}
	// DISM completion arrives 4 minutes later for uuid:aaa -> upgrades assigned in place.
	merged := mergeOSDriverRecentRuns(existing, OSDriverPackRecentRun{
		MachineKey: "uuid:aaa",
		MAC:        "aa:bb:cc:dd:ee:01",
		Status:     "ok",
		At:         t0.Add(4 * time.Minute),
	}, 10)
	if len(merged) != 2 {
		t.Fatalf("expected 2 entries after upgrade, got %d: %+v", len(merged), merged)
	}
	if merged[0].MachineKey != "uuid:aaa" || merged[0].Status != "ok" {
		t.Fatalf("expected upgraded entry first, got %+v", merged[0])
	}
}

type fakeOSDriverStatsReader struct {
	items []OSDriverPackStats
}

func (f fakeOSDriverStatsReader) Recent(int) ([]Event, error) { return nil, nil }
func (f fakeOSDriverStatsReader) RecentPaged(int, *time.Time, int64, string) ([]Event, error) {
	return nil, nil
}
func (f fakeOSDriverStatsReader) OSDriverPackStats(context.Context) ([]OSDriverPackStats, error) {
	return f.items, nil
}

func TestControlHandlerOSDriverStatsEndpoint(t *testing.T) {
	now := time.Date(2026, 12, 16, 14, 20, 0, 0, time.UTC)
	pub, err := NewPublisher(t.TempDir()+"/menu.ipxe", []byte("#!ipxe\n"))
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	reader := fakeOSDriverStatsReader{
		items: []OSDriverPackStats{
			{
				PackSlug:      "Lenovo_E14_intel",
				AppliedCount:  18,
				OKCount:       16,
				ErrorCount:    2,
				LastAppliedAt: &now,
				Recent: []OSDriverPackRecentRun{
					{MachineKey: "uuid:111", MAC: "aa:bb:cc:dd:ee:01", Status: "ok", At: now},
				},
			},
		},
	}
	h := ControlHandler(pub, reader, nil)
	req := httptest.NewRequest(http.MethodGet, "/os-drivers/stats", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /os-drivers/stats status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got []OSDriverPackStats
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode stats: %v", err)
	}
	if len(got) != 1 || got[0].PackSlug != "Lenovo_E14_intel" || got[0].AppliedCount != 18 || got[0].OKCount != 16 || got[0].ErrorCount != 2 {
		t.Fatalf("unexpected stats payload: %+v", got)
	}
}
