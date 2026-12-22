package boot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParseAnswerScriptEventPath(t *testing.T) {
	sha := strings.Repeat("a", 64)
	cases := []struct {
		path    string
		wantOK  bool
		kind    string
		refKey  string
	}{
		{"/assets/windows-answers/12/" + sha + "/omb-answer.xml", true, "windows", "12"},
		{"/assets/windows-answers/12/" + sha + "/omb-answer.xml?installation=5&mac=aa:bb:cc:dd:ee:ff", true, "windows", "12"},
		{"/assets/windows-answers/7/omb-answer.xml", true, "windows", "7"},
		{"/assets/windows-answers/07/omb-answer.xml", false, "", ""},
		{"/assets/windows-answers/7/other.xml", false, "", ""},
		{"/assets/ubuntu-autoinstall/15/" + sha + "/user-data", true, "ubuntu", "inst:15:" + sha},
		{"/assets/ubuntu-autoinstall/15/" + sha + "/mac/5254008a1104/user-data", true, "ubuntu", "inst:15:" + sha},
		{"/assets/ubuntu-autoinstall/15/" + sha + "/meta-data", false, "", ""},
		{"/boot/linux/22/" + sha + "/mac/bc2411520232/preseed.cfg", true, "linux", "inst:22:" + sha},
		{"/boot/linux/22/" + sha + "/mac/bc2411520232/ks.cfg", true, "linux", "inst:22:" + sha},
		{"/boot/linux/22/" + sha + "/mac/bc2411520232/autoinstall.scm", true, "linux", "inst:22:" + sha},
		{"/boot/linux/22/" + sha + "/mac/bc2411520232/other.cfg", false, "", ""},
		{"/assets/windows/1/boot.wim", false, "", ""},
	}
	for _, tc := range cases {
		kind, refKey, ok := parseAnswerScriptEventPath(tc.path)
		if ok != tc.wantOK || kind != tc.kind || refKey != tc.refKey {
			t.Errorf("parseAnswerScriptEventPath(%q) = (%q, %q, %v), want (%q, %q, %v)", tc.path, kind, refKey, ok, tc.kind, tc.refKey, tc.wantOK)
		}
	}
}

type fakeAnswerScriptStatsReader struct {
	items []AnswerScriptStats
}

func (f fakeAnswerScriptStatsReader) Recent(int) ([]Event, error) { return nil, nil }
func (f fakeAnswerScriptStatsReader) RecentPaged(int, *time.Time, int64, string) ([]Event, error) {
	return nil, nil
}
func (f fakeAnswerScriptStatsReader) AnswerScriptStats(context.Context) ([]AnswerScriptStats, error) {
	return f.items, nil
}

func TestControlAPIAnswerScriptStats(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 30, 0, 0, time.UTC)
	mux := controlMux(nil, fakeAnswerScriptStatsReader{
		items: []AnswerScriptStats{
			{Kind: "windows", RefKey: "4", AppliedCount: 9, LastAppliedAt: &now},
		},
	}, nil, nil)
	req := httptest.NewRequest(http.MethodGet, "/answers/stats", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /answers/stats status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got []AnswerScriptStats
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(got) != 1 || got[0].Kind != "windows" || got[0].RefKey != "4" || got[0].AppliedCount != 9 {
		t.Fatalf("unexpected stats: %+v", got)
	}
}
