package control

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"omb/internal/boot"
	"omb/internal/network"
)

type localBootTestEventReader struct {
	events []boot.Event
}

func (r localBootTestEventReader) Recent(limit int) ([]boot.Event, error) {
	return r.events, nil
}

func (r localBootTestEventReader) RecentPaged(_ int, _ *time.Time, _ int64, mac string) ([]boot.Event, error) {
	if mac == "" {
		return r.events, nil
	}
	var out []boot.Event
	for _, ev := range r.events {
		if strings.EqualFold(ev.MAC, mac) {
			out = append(out, ev)
		}
	}
	return out, nil
}

type localBootTestStore struct {
	*bookStore
	installations []Installation
	profiles      []BootProfile
}

func (s *localBootTestStore) Installations(context.Context) ([]Installation, error) {
	return s.installations, nil
}

func (s *localBootTestStore) BootProfiles(context.Context) ([]BootProfile, error) {
	return s.profiles, nil
}

func newLocalBootTestEnv(t *testing.T, cfg network.Config, store *localBootTestStore, events []boot.Event) (*Server, *boot.MemoryLocalBootStore) {
	t.Helper()
	dir := t.TempDir()
	pub, err := boot.NewPublisher(filepath.Join(dir, "menu.ipxe"), []byte("#!ipxe\n"))
	if err != nil {
		t.Fatal(err)
	}
	aiMgr := boot.NewAfterInstallManager(filepath.Join(dir, "after-install.json"))
	markStore := boot.NewMemoryLocalBootStore()
	pub.SetAfterInstall(aiMgr)
	pub.SetLocalBootStore(markStore)

	bootSock := filepath.Join(dir, "boot.sock")
	bootLn, err := net.Listen("unix", bootSock)
	if err != nil {
		t.Fatal(err)
	}
	bootSrv := &http.Server{Handler: boot.ControlHandler(pub, localBootTestEventReader{events: events}, nil)}
	go bootSrv.Serve(bootLn)
	t.Cleanup(func() { _ = bootSrv.Close() })

	agentSock := filepath.Join(dir, "agent.sock")
	agentLn, err := net.Listen("unix", agentSock)
	if err != nil {
		t.Fatal(err)
	}
	agentMux := http.NewServeMux()
	agentMux.HandleFunc("GET /config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(cfg)
	})
	agentMux.HandleFunc("GET /dhcp-events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]\n"))
	})
	agentSrv := &http.Server{Handler: agentMux}
	go agentSrv.Serve(agentLn)
	t.Cleanup(func() { _ = agentSrv.Close() })

	s := &Server{
		Store: store,
		Boot:  NewBootClient(bootSock),
		Agent: NewAgentClient(agentSock),
	}
	if err := s.SyncBootAfterInstall(context.Background()); err != nil {
		t.Fatalf("SyncBootAfterInstall: %v", err)
	}
	return s, markStore
}

func TestMachineLocalBootPostRolesAndAudit(t *testing.T) {
	mac := "52:54:00:aa:bb:cc"
	bs := &bookStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Username: "admin", Role: "admin", Enabled: true}},
		machines:      map[string]MachineInfo{mac: {MAC: mac, Name: "lab-01"}},
	}
	store := &localBootTestStore{bookStore: bs}
	s, markStore := newLocalBootTestEnv(t, network.Config{
		AfterInstallServerMode:   network.AfterInstallServerPause,
		AfterInstallPauseSeconds: 3,
	}, store, nil)
	h := s.Handler()

	// 1. Observer gets 403.
	bs.user = User{ID: 3, Username: "obs", Role: "observer", Enabled: true}
	form := url.Values{"csrf": {CSRFToken("test-token")}, "action": {"set"}}
	req := httptest.NewRequest(http.MethodPost, "/events/machines/1/local-boot", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("observer POST status=%d, want 403", res.Code)
	}

	// 2. Operator sets manual mark and records audit.
	bs.user = User{ID: 2, Username: "op1", Role: "operator", Enabled: true}
	req = httptest.NewRequest(http.MethodPost, "/events/machines/1/local-boot", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusSeeOther {
		t.Fatalf("operator set status=%d, want 303 (%s)", res.Code, res.Body.String())
	}
	mark, found, err := markStore.GetLocalBootMark(context.Background(), mac)
	if err != nil || !found || mark.Source != boot.LocalBootSourceManual || mark.SetBy != "op1" {
		t.Fatalf("unexpected mark after set: found=%v mark=%+v err=%v", found, mark, err)
	}

	// 3. Admin clears mark and records audit.
	bs.user = User{ID: 1, Username: "admin", Role: "admin", Enabled: true}
	clearForm := url.Values{"csrf": {CSRFToken("test-token")}, "action": {"clear"}}
	req = httptest.NewRequest(http.MethodPost, "/events/machines/1/local-boot", strings.NewReader(clearForm.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusSeeOther {
		t.Fatalf("admin clear status=%d, want 303", res.Code)
	}
	_, found, _ = markStore.GetLocalBootMark(context.Background(), mac)
	if found {
		t.Fatalf("expected mark to be cleared")
	}

	gotAudits := strings.Join(bs.audits, "|")
	if !strings.Contains(gotAudits, "machine.local_boot.set ok "+mac) || !strings.Contains(gotAudits, "machine.local_boot.clear ok "+mac) {
		t.Fatalf("unexpected audits: %v", bs.audits)
	}

	// 4. Invalid action returns 400.
	badForm := url.Values{"csrf": {CSRFToken("test-token")}, "action": {"invalid"}}
	req = httptest.NewRequest(http.MethodPost, "/events/machines/1/local-boot", strings.NewReader(badForm.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("invalid action status=%d, want 400", res.Code)
	}
}

func TestBuildMachineLocalBootStateWindow(t *testing.T) {
	mac := "52:54:00:aa:bb:cc"
	setAt := time.Date(2026, 11, 30, 17, 42, 0, 0, time.UTC)
	policy := boot.AfterInstallPolicy{LocalBootWindowMinutes: 60}
	marks := map[string]boot.LocalBootMark{"mac:" + mac: {MachineKey: "mac:" + mac, MAC: mac, Source: boot.LocalBootSourceChoice, SetAt: setAt}}
	state := buildMachineLocalBootState(mac, marks, policy, setAt.Add(13*time.Minute+time.Second))
	if state.State != "active" || !state.HasMark || !state.ExpiresAt.Equal(setAt.Add(time.Hour)) || state.MinutesLeft != 47 {
		t.Fatalf("state before expiry = %+v", state)
	}
	state = buildMachineLocalBootState(mac, marks, policy, setAt.Add(time.Hour))
	if state.State != "menu" || state.HasMark || !state.ExpiresAt.IsZero() {
		t.Fatalf("state at expiry = %+v", state)
	}
	marks["mac:"+mac] = boot.LocalBootMark{MachineKey: "mac:" + mac, MAC: mac, Source: boot.LocalBootSourceManual, SetAt: setAt}
	state = buildMachineLocalBootState(mac, marks, policy, setAt.Add(24*time.Hour))
	if state.State != "active" || !state.HasMark || !state.ExpiresAt.IsZero() {
		t.Fatalf("state of old manual mark = %+v", state)
	}
}

func TestMachineLocalBootCardStates(t *testing.T) {
	mac := "52:54:00:aa:bb:cc"
	t0 := time.Now().Add(-13*time.Minute - time.Second)
	bs := &bookStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Username: "admin", Role: "admin", Language: langRU, Enabled: true}},
		machines:      map[string]MachineInfo{mac: {ID: 1, MachineKey: "mac:" + mac, MAC: mac, Name: "lab-01", FirstSeen: t0, LastSeen: t0}},
	}
	store := &localBootTestStore{
		bookStore: bs,
		profiles:  []BootProfile{{ID: 1, Kind: BootProfileWindowsISO}},
		installations: []Installation{
			{ID: 10, BootProfileID: 1, Title: "Windows 11 Pro", AfterInstallServer: AfterInstallInherit, AfterInstallClient: AfterInstallOn},
			{ID: 11, BootProfileID: 1, Title: "Windows 10 Off", AfterInstallServer: AfterInstallOff, AfterInstallClient: AfterInstallInherit},
		},
	}
	cfg := network.Config{
		AfterInstallServerMode:      network.AfterInstallServerPause,
		AfterInstallPauseSeconds:    5,
		AfterInstallClientUEFIFirst: false,
	}
	s, markStore := newLocalBootTestEnv(t, cfg, store, nil)

	// 1. No mark -> no idle top strip; "Загружать с диска" lives in the header sandwich menu.
	body := libraryGet(t, s, "/events/machines/1")
	if strings.Contains(body, `class="local-boot-strip"`) || strings.Contains(body, "Показывается меню") {
		t.Fatalf("unmarked machine page must not render idle local-boot strip:\n%s", body)
	}
	for _, want := range []string{`id="machine-header-menu"`, "Загружать с диска", `name="action" value="set"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("unmarked machine page missing %q", want)
		}
	}

	// 2. Active choice mark -> accent banner with installation title, pause mode, client override, "Вернуть меню" + menu item "Вернуть меню PXE".
	_ = markStore.SetLocalBootMark(context.Background(), boot.LocalBootMark{
		MAC:            mac,
		InstallationID: 10,
		Source:         boot.LocalBootSourceChoice,
		SetAt:          t0,
	})
	body = libraryGet(t, s, "/events/machines/1")
	for _, want := range []string{
		`class="local-boot-strip"`,
		"Загружается с диска",
		"после выбора «Windows 11 Pro»",
		"На сетевой загрузке: пауза 5 с",
		"(осталось 47 мин), затем меню.",
		"Диск первым в UEFI: включено (для этой установки)",
		"Вернуть меню",
		"Вернуть меню PXE",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("active choice machine page missing %q:\n%s", want, body)
		}
	}

	// 2a. English check on active choice mark: no Cyrillic, "5s" (not "5 since").
	bs.user.Language = langEN
	enBody := libraryGet(t, s, "/events/machines/1")
	if !strings.Contains(enBody, "5s") || strings.Contains(enBody, "5 since") {
		t.Fatalf("EN pause seconds formatting unexpected:\n%s", enBody)
	}
	enCheck := strings.ReplaceAll(enBody, "Русский", "")
	if found := cyrillic.FindAllString(enCheck, 5); len(found) > 0 {
		t.Fatalf("EN machine page contains Russian text: %v", found)
	}
	bs.user.Language = langRU

	// 3. Active manual mark -> shows author and "задано вручную".
	_ = markStore.SetLocalBootMark(context.Background(), boot.LocalBootMark{
		MAC:    mac,
		Source: boot.LocalBootSourceManual,
		SetBy:  "op1",
		SetAt:  t0.Add(-24 * time.Hour),
	})
	body = libraryGet(t, s, "/events/machines/1")
	if !strings.Contains(body, "Бессрочно, пока не снята.") || !strings.Contains(body, "задано вручную: op1") || !strings.Contains(body, "Диск первым в UEFI: выключено (общая настройка)") {
		t.Fatalf("manual mark banner unexpected:\n%s", body)
	}

	// 4. Suspended by installation_off -> no top banner; both actions are in the header menu.
	_ = markStore.SetLocalBootMark(context.Background(), boot.LocalBootMark{
		MAC:            mac,
		InstallationID: 11,
		Source:         boot.LocalBootSourceChoice,
		SetAt:          t0,
	})
	body = libraryGet(t, s, "/events/machines/1")
	if strings.Contains(body, `class="local-boot-strip"`) {
		t.Fatalf("suspended(installation_off) must not render top strip:\n%s", body)
	}
	for _, want := range []string{"Загружать с диска", "Снять пометку загрузки с диска"} {
		if !strings.Contains(body, want) {
			t.Fatalf("suspended(installation_off) missing %q:\n%s", want, body)
		}
	}

	// 5. Suspended by global_menu -> no top banner; clear mark item present in header menu.
	_ = markStore.SetLocalBootMark(context.Background(), boot.LocalBootMark{
		MAC:            mac,
		InstallationID: 10,
		Source:         boot.LocalBootSourceChoice,
		SetAt:          t0,
	})
	s2, markStore2 := newLocalBootTestEnv(t, network.Config{AfterInstallServerMode: network.AfterInstallServerMenu}, store, nil)
	_ = markStore2.SetLocalBootMark(context.Background(), boot.LocalBootMark{
		MAC:            mac,
		InstallationID: 10,
		Source:         boot.LocalBootSourceChoice,
		SetAt:          t0,
	})
	body = libraryGet(t, s2, "/events/machines/1")
	if strings.Contains(body, `class="local-boot-strip"`) || !strings.Contains(body, "Снять пометку загрузки с диска") {
		t.Fatalf("suspended(global_menu) unexpected:\n%s", body)
	}

	// An expired mark is treated as absent before the next request to Boot.
	if err := markStore2.SetLocalBootMark(t.Context(), boot.LocalBootMark{
		MAC: mac, InstallationID: 10, Source: boot.LocalBootSourceChoice, SetAt: t0.Add(-2 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	expiredBody := libraryGet(t, s2, "/events/machines/1")
	if strings.Contains(expiredBody, `class="local-boot-strip"`) || strings.Contains(expiredBody, "Снять пометку загрузки с диска") || !strings.Contains(expiredBody, "Загружать с диска") {
		t.Fatal("the machine card must treat an expired mark as absent")
	}

	// 6. Observer sees active banner without action buttons (and no /local-boot forms in menu).
	bs.user.Role = "observer"
	obsBody := libraryGet(t, s, "/events/machines/1")
	if !strings.Contains(obsBody, "Загружается с диска") || strings.Contains(obsBody, "/local-boot") {
		t.Fatalf("observer should see status without action buttons:\n%s", obsBody)
	}
}

func TestMachinesListLocalBootColumnAndFilter(t *testing.T) {
	t0 := time.Now().Add(-10 * time.Minute)
	macActive := "52:54:00:aa:00:01"
	macSuspended := "52:54:00:aa:00:02"
	macMenu := "52:54:00:aa:00:03"
	bs := &bookStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Username: "admin", Role: "admin", Language: langRU, Enabled: true}},
		machines: map[string]MachineInfo{
			macActive:    {MAC: macActive, Name: "box-disk", FirstSeen: t0, LastSeen: t0.Add(1 * time.Minute)},
			macSuspended: {MAC: macSuspended, Name: "box-susp", FirstSeen: t0, LastSeen: t0.Add(2 * time.Minute)},
			macMenu:      {MAC: macMenu, Name: "box-menu", FirstSeen: t0, LastSeen: t0.Add(3 * time.Minute)},
		},
	}
	store := &localBootTestStore{
		bookStore: bs,
		profiles:  []BootProfile{{ID: 1, Kind: BootProfileWindowsISO}},
		installations: []Installation{
			{ID: 10, BootProfileID: 1, Title: "Win11", AfterInstallServer: AfterInstallInherit},
			{ID: 11, BootProfileID: 1, Title: "WinOff", AfterInstallServer: AfterInstallOff},
		},
	}
	s, markStore := newLocalBootTestEnv(t, network.Config{AfterInstallServerMode: network.AfterInstallServerPause, AfterInstallPauseSeconds: 3}, store, nil)

	// 1. With 0 active marks, the "С диска" chip is hidden; removed boot column is absent.
	body := libraryGet(t, s, "/machines")
	if strings.Contains(body, "Сетевая загрузка") || strings.Contains(body, `boot=disk`) {
		t.Fatalf("zero marks: boot column should be removed and disk chip hidden:\n%s", body)
	}

	// 2. Add an active mark, a suspended mark and an expired mark.
	_ = markStore.SetLocalBootMark(context.Background(), boot.LocalBootMark{MAC: macActive, InstallationID: 10, Source: boot.LocalBootSourceChoice, SetAt: t0})
	_ = markStore.SetLocalBootMark(context.Background(), boot.LocalBootMark{MAC: macSuspended, InstallationID: 11, Source: boot.LocalBootSourceChoice, SetAt: t0})
	_ = markStore.SetLocalBootMark(context.Background(), boot.LocalBootMark{MAC: macMenu, InstallationID: 10, Source: boot.LocalBootSourceChoice, SetAt: t0.Add(-2 * time.Hour)})

	body = libraryGet(t, s, "/machines")
	if !strings.Contains(body, `boot=disk`) || !strings.Contains(body, `С диска <span class="mono">1</span>`) {
		t.Fatalf("expected disk chip count=1 (suspended excluded):\n%s", body)
	}

	// 3. ?boot=disk shows only macActive (excludes macSuspended & macMenu), keeps boot=disk in search and sentinel.
	filtered := libraryGet(t, s, "/machines?boot=disk")
	if !strings.Contains(filtered, macActive) || strings.Contains(filtered, macSuspended) || strings.Contains(filtered, macMenu) {
		t.Fatalf("?boot=disk filtering broken:\n%s", filtered)
	}
	if !strings.Contains(filtered, `<input type="hidden" name="boot" value="disk">`) || !strings.Contains(filtered, `&boot=disk"`) {
		t.Fatalf("?boot=disk not preserved in search form or sentinel:\n%s", filtered)
	}

	// 4. English translation check with active marks.
	bs.user.Language = langEN
	enBody := libraryGet(t, s, "/machines")
	enCheck := strings.ReplaceAll(enBody, "Русский", "")
	if found := cyrillic.FindAllString(enCheck, 5); len(found) > 0 {
		t.Fatalf("EN /machines contains Russian text: %v", found)
	}
	bs.user.Language = langRU

	// 5. Boot unavailable -> disk chip is hidden.
	sNoBoot := &Server{Store: store}
	noBootBody := libraryGet(t, sNoBoot, "/machines")
	if strings.Contains(noBootBody, "boot=disk") {
		t.Fatalf("when Boot is nil, disk chip must be hidden")
	}

	// A failed policy read cannot classify an automatic mark against a fallback window.
	sNoPolicy := &Server{Store: store, Boot: s.Boot, Agent: inMemoryAgentClient(http.NotFoundHandler())}
	noPolicyBody := libraryGet(t, sNoPolicy, "/machines")
	if strings.Contains(noPolicyBody, "с диска") || strings.Contains(noPolicyBody, ">меню<") || strings.Contains(noPolicyBody, "boot=disk") {
		t.Fatal("when the policy is unavailable, the disk state must be unknown")
	}
}

func TestLocalBootEventsInSessionsAndNow(t *testing.T) {
	t0 := time.Date(2026, 11, 28, 3, 0, 0, 0, time.UTC)
	mac := "52:54:00:cc:dd:ee"

	// 1. Pause mode -> local_boot outcome and trail.
	pauseEvents := []boot.Event{
		{At: t0, Kind: "menu", Path: "/boot/menu.ipxe", RemoteAddr: "10.30.0.50:1234", MAC: mac},
		{At: t0.Add(time.Second), Kind: "local_boot", Path: "/boot/gate?mode=pause&mac=" + mac, RemoteAddr: "10.30.0.50:1234", MAC: mac},
	}
	sessions := machineSessionsWith(mac, pauseEvents, nil, installLog{}, nil, t0.Add(2*time.Minute))
	if len(sessions) != 1 || sessions[0].Outcome != "local_boot" || sessions[0].OutcomeLabel() != "Загрузка с диска" || !sessions[0].OK() {
		t.Fatalf("pause local_boot sessions=%+v", sessions)
	}
	if len(sessions[0].Steps) != 2 || sessions[0].Steps[1].Stage != "Диск" || sessions[0].Steps[1].Text != "Загрузка с диска (пауза)" {
		t.Fatalf("pause local_boot steps=%+v", sessions[0].Steps)
	}
	rows := machineRowsWith(pauseEvents, nil, installLog{}, nil, t0.Add(2*time.Minute))
	if len(rows) != 1 || rows[0].Stage != "local_boot" || machineStageLabel(rows[0].Stage) != "Загрузка с диска" {
		t.Fatalf("pause local_boot rows=%+v", rows)
	}
	trail := machineTrail(rows[0], true)
	if trail[3].State != "done" || trail[3].Sub != "загрузка с диска" || trail[4].State != "none" {
		t.Fatalf("pause local_boot trail=%+v", trail)
	}

	// 2. Disk mode -> local_boot with immediate step.
	diskEvents := []boot.Event{
		{At: t0, Kind: "menu", Path: "/boot/menu.ipxe", RemoteAddr: "10.30.0.50:1234", MAC: mac},
		{At: t0.Add(time.Second), Kind: "local_boot", Path: "/boot/gate?mode=disk&mac=" + mac, RemoteAddr: "10.30.0.50:1234", MAC: mac},
	}
	diskSessions := machineSessionsWith(mac, diskEvents, nil, installLog{}, nil, t0.Add(time.Minute))
	if len(diskSessions) != 1 || diskSessions[0].Outcome != "local_boot" || diskSessions[0].Steps[1].Text != "Загрузка с диска (сразу)" {
		t.Fatalf("disk local_boot sessions=%+v", diskSessions)
	}

	// 3. Pause + menu_key -> reverts to menu.
	menuKeyEvents := append(append([]boot.Event(nil), pauseEvents...),
		boot.Event{At: t0.Add(3 * time.Second), Kind: "local_boot", Path: "/boot/gate?mode=menu_key&mac=" + mac, RemoteAddr: "10.30.0.50:1234", MAC: mac},
	)
	mkSessions := machineSessionsWith(mac, menuKeyEvents, nil, installLog{}, nil, t0.Add(time.Minute))
	if len(mkSessions) != 1 || mkSessions[0].Outcome != "menu" || mkSessions[0].Steps[2].Text != "Меню по клавише M" {
		t.Fatalf("pause+menu_key sessions=%+v", mkSessions)
	}
	mkRows := machineRowsWith(menuKeyEvents, nil, installLog{}, nil, t0.Add(time.Minute))
	if len(mkRows) != 1 || mkRows[0].Stage != "menu" {
		t.Fatalf("pause+menu_key row=%+v", mkRows)
	}

	expiredEvents := []boot.Event{{At: t0, Kind: "local_boot", Path: "/boot/gate?mode=expired&mac=" + mac, RemoteAddr: "10.30.0.50:1234", MAC: mac}}
	expiredSessions := machineSessionsWith(mac, expiredEvents, nil, installLog{}, nil, t0.Add(time.Minute))
	if len(expiredSessions) != 1 || expiredSessions[0].Outcome != "menu" || expiredSessions[0].Steps[0].Stage != "Меню" || expiredSessions[0].Steps[0].Text != "Окно загрузки с диска истекло — показано меню" {
		t.Fatalf("expired local boot sessions=%+v", expiredSessions)
	}
	expiredRows := machineRowsWith(expiredEvents, nil, installLog{}, nil, t0.Add(time.Minute))
	if len(expiredRows) != 1 || expiredRows[0].Stage != "menu" {
		t.Fatalf("expired local boot rows=%+v", expiredRows)
	}

	// 4. Pause + menu_key + choice + asset -> files.
	installEvents := append(menuKeyEvents,
		boot.Event{At: t0.Add(5 * time.Second), Kind: "choice", Path: "/boot/choice?id=10", RemoteAddr: "10.30.0.50:1234", MAC: mac},
		boot.Event{At: t0.Add(6 * time.Second), Kind: "asset", Path: "/assets/windows-profiles/1/boot.wim", RemoteAddr: "10.30.0.50:1234", MAC: mac, Status: 200, Size: 100, Bytes: 100},
	)
	instSessions := machineSessionsWith(mac, installEvents, nil, installLog{}, map[string]string{"install_10": "Win11"}, t0.Add(time.Minute))
	if len(instSessions) != 1 || instSessions[0].Outcome != "files" || instSessions[0].Choice != "Win11" {
		t.Fatalf("pause+menu_key+install sessions=%+v", instSessions)
	}

	// 5. Subsequent reboot after local_boot within 10 min opens a new session.
	rebootEvents := append(append([]boot.Event(nil), diskEvents...),
		boot.Event{At: t0.Add(1 * time.Minute), Kind: "menu", Path: "/boot/menu.ipxe", RemoteAddr: "10.30.0.50:1234", MAC: mac},
	)
	rbSessions := machineSessionsWith(mac, rebootEvents, nil, installLog{}, nil, t0.Add(2*time.Minute))
	if len(rbSessions) != 2 || rbSessions[0].Outcome != "menu" || rbSessions[1].Outcome != "local_boot" {
		t.Fatalf("expected 2 split sessions after local_boot reboot, got %+v", rbSessions)
	}

	// 6. Events machines tab renders dot-ok for local_boot.
	data := samplePageData(langRU)
	data.Tab = "machines"
	data.Machines = rows
	evBody := renderPage("events", data)
	if !strings.Contains(evBody, `<span class="dot dot-ok"></span>Загрузка с диска`) {
		t.Fatalf("events machines tab missing ok dot for local_boot:\n%s", evBody)
	}
}
