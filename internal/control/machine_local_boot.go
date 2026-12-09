package control

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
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

func buildMachineLocalBootState(machineKey string, marks map[string]boot.LocalBootMark, policy boot.AfterInstallPolicy, now time.Time) machineLocalBootState {
	norm, _ := boot.NormalizeMachineKey(machineKey)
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
		key := m.MachineKey
		if key == "" && m.MAC != "" {
			key = "mac:" + strings.ToLower(strings.TrimSpace(m.MAC))
		}
		if norm, ok := boot.NormalizeMachineKey(key); ok {
			marks[norm] = m
		}
	}
	return marks, pol, true
}

func (s *Server) machineLocalBoot(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "Неверный идентификатор машины", http.StatusBadRequest)
		return
	}
	machine, _, found := s.findMachineByID(r.Context(), id)
	if !found {
		http.NotFound(w, r)
		return
	}
	if s.Boot == nil {
		http.Error(w, "Служба Boot недоступна", http.StatusServiceUnavailable)
		return
	}
	key := machine.EffectiveKey()
	info := requestInfo(r)
	action := strings.TrimSpace(r.PostFormValue("action"))
	var message string
	switch action {
	case "set":
		if err := s.Boot.SetLocalBootMark(r.Context(), key, machine.MAC, info.User.Username); err != nil {
			http.Error(w, "Не удалось сохранить пометку загрузки с диска", http.StatusServiceUnavailable)
			return
		}
		_ = s.Store.Audit(r.Context(), info.User.ID, "machine.local_boot.set", "ok", machine.MAC)
		message = "Машина будет загружаться с диска"
	case "clear":
		if err := s.Boot.ClearLocalBootMark(r.Context(), key); err != nil {
			http.Error(w, "Не удалось снять пометку загрузки с диска", http.StatusServiceUnavailable)
			return
		}
		_ = s.Store.Audit(r.Context(), info.User.ID, "machine.local_boot.clear", "ok", machine.MAC)
		message = "Машине возвращено меню загрузки"
	default:
		http.Error(w, "Недопустимое действие", http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/events/machines/%d?message=%s", id, url.QueryEscape(message)), http.StatusSeeOther)
}
