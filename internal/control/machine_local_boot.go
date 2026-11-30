package control

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"omb/internal/boot"
)

type machineLocalBootState struct {
	Available         bool
	State             string // "active", "suspended", "menu"
	HasMark           bool
	Source            string // "choice", "manual"
	SetBy             string
	SetAt             time.Time
	ExpiresAt         time.Time
	MinutesLeft       int
	InstallationID    int64
	InstallationTitle string
	GateMode          string // "pause", "disk", "menu"
	PauseSeconds      int
	SuspendReason     string // "global_menu", "installation_off"
	ClientUEFIFirst   bool
	ClientSource      string // "installation", "global"
}

func parseLocalBootEventMode(e boot.Event) string {
	if e.Kind != "local_boot" {
		return ""
	}
	_, rawQuery, ok := strings.Cut(e.Path, "?")
	if !ok {
		return ""
	}
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(q.Get("mode"))
}

func localBootShowsMenu(mode string) bool {
	return mode == "menu_key" || mode == "expired"
}

func buildMachineLocalBootState(mac string, marks map[string]boot.LocalBootMark, policy boot.AfterInstallPolicy, now time.Time) machineLocalBootState {
	norm := strings.ToLower(strings.TrimSpace(mac))
	mark, hasMark := marks[norm]
	gate := policy.ResolveGate(mark, hasMark, now)
	st := machineLocalBootState{
		Available:       true,
		State:           "menu",
		HasMark:         hasMark && !gate.Expired,
		GateMode:        gate.Mode,
		PauseSeconds:    gate.PauseSeconds,
		ClientUEFIFirst: policy.ClientUEFIFirst,
		ClientSource:    "global",
	}
	if !st.HasMark {
		return st
	}
	st.Source = mark.Source
	st.SetBy = mark.SetBy
	st.SetAt = mark.SetAt
	st.InstallationID = mark.InstallationID
	st.InstallationTitle = gate.InstallationTitle
	switch {
	case gate.Active:
		st.State = "active"
		st.ExpiresAt = gate.ExpiresAt
		if !st.ExpiresAt.IsZero() {
			st.MinutesLeft = int(math.Ceil(st.ExpiresAt.Sub(now).Minutes()))
		}
	case gate.Suspended:
		st.State = "suspended"
		st.SuspendReason = gate.Reason
	}
	if mark.Source == boot.LocalBootSourceChoice && mark.InstallationID > 0 {
		st.ClientUEFIFirst = policy.ClientUEFIFirstFor(mark.InstallationID)
		if inst, ok := policy.Installations[mark.InstallationID]; ok && (inst.Client == boot.AfterInstallOn || inst.Client == boot.AfterInstallOff) {
			st.ClientSource = "installation"
		}
	}
	return st
}

func (s *Server) loadLocalBootContext(ctx context.Context) (map[string]boot.LocalBootMark, boot.AfterInstallPolicy, bool) {
	if s.Boot == nil {
		return nil, boot.AfterInstallPolicy{}, false
	}
	list, err := s.Boot.LocalBootMarks(ctx)
	if err != nil {
		return nil, boot.AfterInstallPolicy{}, false
	}
	pol, _, err := s.currentAfterInstallPolicy(ctx)
	if err != nil {
		return nil, boot.AfterInstallPolicy{}, false
	}
	marks := make(map[string]boot.LocalBootMark, len(list))
	for _, m := range list {
		marks[strings.ToLower(strings.TrimSpace(m.MAC))] = m
	}
	return marks, pol, true
}

func (s *Server) machineLocalBoot(w http.ResponseWriter, r *http.Request) {
	mac := strings.ToLower(r.PathValue("mac"))
	if !macAddress.MatchString(mac) {
		http.Error(w, "Неверный MAC-адрес", http.StatusBadRequest)
		return
	}
	if s.Boot == nil {
		http.Error(w, "Служба Boot недоступна", http.StatusServiceUnavailable)
		return
	}
	info := requestInfo(r)
	action := strings.TrimSpace(r.PostFormValue("action"))
	var message string
	switch action {
	case "set":
		if err := s.Boot.SetLocalBootMark(r.Context(), mac, info.User.Username); err != nil {
			http.Error(w, "Не удалось сохранить пометку загрузки с диска", http.StatusServiceUnavailable)
			return
		}
		_ = s.Store.Audit(r.Context(), info.User.ID, "machine.local_boot.set", "ok", mac)
		message = "Машина будет загружаться с диска"
	case "clear":
		if err := s.Boot.ClearLocalBootMark(r.Context(), mac); err != nil {
			http.Error(w, "Не удалось снять пометку загрузки с диска", http.StatusServiceUnavailable)
			return
		}
		_ = s.Store.Audit(r.Context(), info.User.ID, "machine.local_boot.clear", "ok", mac)
		message = "Машине возвращено меню загрузки"
	default:
		http.Error(w, "Недопустимое действие", http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/events/machines/%s?message=%s", mac, url.QueryEscape(message)), http.StatusSeeOther)
}
