package control

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"omb/internal/network"
	"strconv"
)

type EffectiveNetworkDriver struct {
	Driver, Source, Prefix string
	RuleID                 int64
	RuleTitle              string
	InheritedDriver        string
	InheritedSource        string
	InheritedPrefix        string
	InheritedRuleID        int64
	InheritedRuleTitle     string
}

func effectiveNetworkDriver(info MachineInfo, rules macRules, defaultDriver string) EffectiveNetworkDriver {
	if defaultDriver == "" {
		defaultDriver = "ipxe"
	}
	var best *MacRule
	var bestPrefix string
	for i := range rules {
		rule := &rules[i]
		if rule.NetworkDriver == "" {
			continue
		}
		if matched, ok := rule.MatchesMAC(info.MAC); ok && len(matched) > len(bestPrefix) {
			best = rule
			bestPrefix = matched
		}
	}
	eff := EffectiveNetworkDriver{
		InheritedDriver: defaultDriver,
		InheritedSource: "global",
	}
	if best != nil {
		eff.InheritedDriver = best.NetworkDriver
		eff.InheritedSource = "prefix"
		eff.InheritedPrefix = bestPrefix
		eff.InheritedRuleID = best.ID
		eff.InheritedRuleTitle = best.Title
	}
	if info.SharedAdapterRule == nil && info.NetworkDriver != "" {
		eff.Driver = info.NetworkDriver
		eff.Source = "machine"
		return eff
	}
	eff.Driver = eff.InheritedDriver
	eff.Source = eff.InheritedSource
	eff.Prefix = eff.InheritedPrefix
	eff.RuleID = eff.InheritedRuleID
	eff.RuleTitle = eff.InheritedRuleTitle
	return eff
}

type BootDriverSync interface {
	SetBootDrivers(context.Context, []network.BootDriverRule) error
}

func (s *Server) SyncBootDrivers(ctx context.Context) error {
	s.driverMu.Lock()
	defer s.driverMu.Unlock()
	return s.syncBootDriversLocked(ctx)
}

func (s *Server) syncBootDriversLocked(ctx context.Context) error {
	store, ok := s.Store.(interface {
		BootDriverRules(context.Context) ([]network.BootDriverRule, error)
	})
	if !ok {
		return nil
	}
	rules, err := store.BootDriverRules(ctx)
	if err != nil {
		return err
	}
	if s.BootDrivers == nil {
		return fmt.Errorf("boot driver Agent unavailable")
	}
	return s.BootDrivers.SetBootDrivers(ctx, rules)
}

// mutateBootDrivers distinguishes a failed save from a saved but unapplied change.
func (s *Server) mutateBootDrivers(ctx context.Context, mutate func() error) (bool, error) {
	s.driverMu.Lock()
	defer s.driverMu.Unlock()
	if err := mutate(); err != nil {
		return false, err
	}
	return true, s.syncBootDriversLocked(ctx)
}

const driverApplyWarning = "Настройка сохранена, но не применена: Agent недоступен"

func driverMutationResult(saved bool, err error, success string) (string, string) {
	if !saved {
		return "error", success
	}
	if err != nil {
		return "apply_error", driverApplyWarning
	}
	return "ok", success
}

func (s *Server) machineNetworkDriver(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "Неверный идентификатор машины", http.StatusBadRequest)
		return
	}
	driver := r.PostFormValue("network_driver")
	book, ok := s.Store.(MachineBook)
	if !ok {
		http.Error(w, "Список машин недоступен", http.StatusServiceUnavailable)
		return
	}
	machine, _, found := s.findMachineByID(r.Context(), id)
	if !found {
		http.NotFound(w, r)
		return
	}
	mac := machine.MAC
	if machine.SharedAdapterRule != nil {
		http.Error(w, fmt.Sprintf("Сетевой драйвер для %s задаётся правилом общего адаптера «%s»", mac, machine.SharedAdapterRule.Title), http.StatusConflict)
		return
	}
	if !macAddress.MatchString(mac) || !validNetworkDriverSelection(mac, driver) {
		http.Error(w, "Недопустимый сетевой драйвер", http.StatusBadRequest)
		return
	}
	saved, err := s.mutateBootDrivers(r.Context(), func() error { return book.SetMachineNetworkDriver(r.Context(), mac, driver) })
	result, message := driverMutationResult(saved, err, fmt.Sprintf("Сетевой драйвер для %s сохранён", mac))
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "machine.network_driver", result, mac)
	if !saved {
		http.Error(w, "Не удалось сохранить сетевой драйвер", http.StatusServiceUnavailable)
		return
	}
	s.bookCache.forget(machine.EffectiveKey())
	http.Redirect(w, r, fmt.Sprintf("/events/machines/%d?message=%s", id, url.QueryEscape(message)), http.StatusSeeOther)
}

// machineMarkSharedAdapter creates a 6-byte shared-adapter MAC rule for the
// machine's primary MAC and moves any per-MAC driver override into that rule.
func (s *Server) machineMarkSharedAdapter(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "Неверный идентификатор машины", http.StatusBadRequest)
		return
	}
	ruleBook, ok := s.Store.(MacRuleBook)
	if !ok {
		http.Error(w, "Правила по префиксу недоступны", http.StatusServiceUnavailable)
		return
	}
	machine, _, found := s.findMachineByID(r.Context(), id)
	if !found {
		http.NotFound(w, r)
		return
	}
	mac := machine.MAC
	if !macAddress.MatchString(mac) {
		http.Error(w, "Неверный MAC-адрес", http.StatusBadRequest)
		return
	}
	if machine.SharedAdapterRule != nil {
		http.Error(w, fmt.Sprintf("MAC %s уже помечен как общий адаптер правилом «%s»", mac, machine.SharedAdapterRule.Title), http.StatusConflict)
		return
	}
	driver := r.PostFormValue("network_driver")
	if driver != "" && driver != "ipxe" && driver != "snp" {
		http.Error(w, "Недопустимый сетевой драйвер", http.StatusBadRequest)
		return
	}
	if !validNetworkDriverSelection(mac, driver) {
		http.Error(w, "Недопустимый сетевой драйвер", http.StatusBadRequest)
		return
	}
	title, okTitle := cleanMachineText(r.PostFormValue("title"), 80)
	note, okNote := cleanMachineText(r.PostFormValue("note"), 500)
	if !okTitle || !okNote {
		http.Error(w, "Слишком длинный текст или недопустимые символы", http.StatusBadRequest)
		return
	}
	if title == "" {
		http.Error(w, "Укажите название правила", http.StatusBadRequest)
		return
	}
	rule := MacRule{
		Title:         title,
		Prefixes:      []string{mac},
		Prefix:        mac,
		NetworkDriver: driver,
		Note:          note,
		SharedAdapter: true,
	}
	saved, err := s.mutateBootDrivers(r.Context(), func() error {
		if _, err := ruleBook.AddMacRule(r.Context(), rule); err != nil {
			return err
		}
		if mbook, ok := s.Store.(MachineBook); ok {
			_ = mbook.SetMachineNetworkDriver(r.Context(), mac, "")
		}
		return nil
	})
	result, message := driverMutationResult(saved, err, fmt.Sprintf("MAC %s помечен как общий адаптер «%s»", mac, title))
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "mac_rule.add", result, mac)
	if msg, isConflict := macRuleConflictMessage(err); isConflict {
		http.Error(w, msg, http.StatusConflict)
		return
	}
	if !saved {
		http.Error(w, "Не удалось сохранить правило", http.StatusServiceUnavailable)
		return
	}
	s.bookCache.forget(machine.EffectiveKey())
	http.Redirect(w, r, fmt.Sprintf("/events/machines/%d?message=%s", id, url.QueryEscape(message)), http.StatusSeeOther)
}

// Clearing a selection is always allowed, including on an older invalid record.
func validNetworkDriverSelection(match, driver string) bool {
	if driver == "" {
		return true
	}
	if driver == "ignore" {
		return false
	}
	return network.ValidateBootDriverRules([]network.BootDriverRule{{Match: match, Driver: driver}}) == nil
}
