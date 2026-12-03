package control

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// A MAC prefix rule groups one or more 3–5 byte MAC prefixes (for example,
// a batch of laptops with several OUI prefixes or a VM lab). A machine without
// a model is labelled by the rule owning the longest matching prefix; a rule's
// maker replaces the IEEE registry entry for its network card; and a rule's
// network driver overrides the global UEFI driver for matching MACs.

const maxMacRulePrefixes = 64

// MacRule is one multi-prefix rule.
type MacRule struct {
	ID            int64
	NetworkDriver string
	Prefix        string   // matched prefix (when attached to a machine) or first prefix
	Prefixes      []string // sorted normalized 3–5 byte prefixes (aa:bb:cc … aa:bb:cc:dd:ee)
	Title         string
	Manufacturer  string // the network card's maker, instead of the IEEE entry
	Note          string
	Machines      int // machines in the list that fit any prefix of this rule
}

// NormalizedPrefixes returns the rule's prefixes, falling back to Prefix when
// Prefixes was not explicitly populated (for example in compact test fixtures).
func (r MacRule) NormalizedPrefixes() []string {
	if len(r.Prefixes) > 0 {
		return r.Prefixes
	}
	if r.Prefix != "" {
		return []string{r.Prefix}
	}
	return nil
}

// FilterValue returns the query parameter value for /machines?rule=...
func (r MacRule) FilterValue() string {
	return strconv.FormatInt(r.ID, 10)
}

// Link opens the machine list narrowed to this rule.
func (r MacRule) Link() string { return "/machines?rule=" + r.FilterValue() }

// MatchesMAC reports whether mac matches any prefix in the rule and returns
// the longest matching prefix.
func (r MacRule) MatchesMAC(mac string) (string, bool) {
	var best string
	for _, p := range r.NormalizedPrefixes() {
		if strings.HasPrefix(mac, p+":") && len(p) > len(best) {
			best = p
		}
	}
	return best, best != ""
}

// PrefixesText formats prefixes one per line for textarea editing.
func (r MacRule) PrefixesText() string {
	return strings.Join(r.NormalizedPrefixes(), "\n")
}

// PrefixesSummary formats all prefixes as a compact comma-separated string.
func (r MacRule) PrefixesSummary() string {
	return strings.Join(r.NormalizedPrefixes(), ", ")
}

// VisiblePrefixes returns up to 3 prefixes to render as chips in the table.
func (r MacRule) VisiblePrefixes() []string {
	ps := r.NormalizedPrefixes()
	if len(ps) <= 3 {
		return ps
	}
	return ps[:3]
}

// ExtraPrefixCount returns how many prefixes are hidden behind the +N chip.
func (r MacRule) ExtraPrefixCount() int {
	ps := r.NormalizedPrefixes()
	if len(ps) <= 3 {
		return 0
	}
	return len(ps) - 3
}

// MacRuleBook stores prefix rules. It is optional, like MachineBook.
type MacRuleBook interface {
	MacRules(context.Context) ([]MacRule, error)
	AddMacRule(context.Context, MacRule) (int64, error)
	EditMacRule(context.Context, MacRule) error
	DeleteMacRule(context.Context, int64) error
}

type errMacRulePrefixConflict struct {
	Prefix string
	Title  string
}

func (e *errMacRulePrefixConflict) Error() string {
	if e.Title != "" {
		return fmt.Sprintf("prefix %s already belongs to rule %q", e.Prefix, e.Title)
	}
	return fmt.Sprintf("prefix %s already belongs to another rule", e.Prefix)
}

var errMacRuleNotFound = errors.New("MAC prefix rule not found")

type macRules []MacRule

// match returns a copy of the rule that owns the longest prefix starting mac,
// with Prefix set to that winning matched prefix.
func (rs macRules) match(mac string) *MacRule {
	var bestRule *MacRule
	var bestPrefix string
	for i := range rs {
		if matched, ok := rs[i].MatchesMAC(mac); ok && len(matched) > len(bestPrefix) {
			bestRule = &rs[i]
			bestPrefix = matched
		}
	}
	if bestRule == nil {
		return nil
	}
	copyRule := *bestRule
	copyRule.Prefix = bestPrefix
	return &copyRule
}

// findByID returns the rule with the given ID.
func (rs macRules) findByID(id int64) *MacRule {
	if id <= 0 {
		return nil
	}
	for i := range rs {
		if rs[i].ID == id {
			return &rs[i]
		}
	}
	return nil
}

// macRules reads the rules, sorted by title and ID; none when the store keeps none.
func (s *Server) macRules(ctx context.Context) macRules {
	book, ok := s.Store.(MacRuleBook)
	if !ok {
		return nil
	}
	rules, err := book.MacRules(ctx)
	if err != nil {
		return nil
	}
	for i := range rules {
		ps := append([]string(nil), rules[i].NormalizedPrefixes()...)
		sort.Strings(ps)
		rules[i].Prefixes = ps
		if len(ps) > 0 {
			rules[i].Prefix = ps[0]
		}
	}
	sort.Slice(rules, func(i, j int) bool {
		ti, tj := strings.ToLower(rules[i].Title), strings.ToLower(rules[j].Title)
		if ti != tj {
			return ti < tj
		}
		if rules[i].Prefix != rules[j].Prefix {
			return rules[i].Prefix < rules[j].Prefix
		}
		return rules[i].ID < rules[j].ID
	})
	return rules
}

// attachRules gives each machine the rule that fits it.
func attachRules(machines []MachineInfo, rules macRules) {
	for i := range machines {
		machines[i].Rule = rules.match(machines[i].MAC)
	}
}

// parseMACPrefix reads the first 3, 4 or 5 bytes of a MAC typed in any common
// form. A whole MAC is not a prefix; a multicast first byte is not a card.
func parseMACPrefix(v string) (string, bool) {
	var digits strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(v)) {
		switch {
		case r >= '0' && r <= '9' || r >= 'a' && r <= 'f':
			digits.WriteRune(r)
		case r == ':' || r == '-' || r == '.' || r == ' ':
		default:
			return "", false
		}
	}
	d := digits.String()
	if n := len(d); n != 6 && n != 8 && n != 10 {
		return "", false
	}
	if strings.IndexByte("0123456789abcdef", d[1])&1 == 1 {
		return "", false
	}
	parts := make([]string, len(d)/2)
	for i := range parts {
		parts[i] = d[2*i : 2*i+2]
	}
	return strings.Join(parts, ":"), true
}

// parseMACPrefixes parses one or more MAC prefixes separated by newlines,
// commas, semicolons, tabs or spaces, returning sorted deduplicated prefixes.
func parseMACPrefixes(raw string) ([]string, string) {
	tokens := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ',' || r == ';' || r == '\t' || r == ' '
	})
	if len(tokens) == 0 {
		return nil, "Укажите хотя бы один префикс MAC"
	}
	seen := make(map[string]bool, len(tokens))
	out := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		p, valid := parseMACPrefix(tok)
		if !valid {
			return nil, "Неверный префикс: нужны первые 3, 4 или 5 байт MAC, например bc:24:11"
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
		if len(out) > maxMacRulePrefixes {
			return nil, "Слишком много префиксов в одном правиле (максимум 64)"
		}
	}
	sort.Strings(out)
	return out, ""
}

// parseMacRule reads the prefixes, title, maker, driver and note of a rule form.
func parseMacRule(r *http.Request) (MacRule, string) {
	var rule MacRule
	rawPrefixes := r.PostFormValue("prefixes")
	if strings.TrimSpace(rawPrefixes) == "" {
		rawPrefixes = r.PostFormValue("prefix")
	}
	prefixes, problem := parseMACPrefixes(rawPrefixes)
	if problem != "" {
		return rule, problem
	}
	rule.Prefixes = prefixes
	rule.Prefix = prefixes[0]
	rule.NetworkDriver = r.PostFormValue("network_driver")
	if rule.NetworkDriver != "" && rule.NetworkDriver != "ipxe" && rule.NetworkDriver != "snp" {
		return rule, "Недопустимый сетевой драйвер"
	}
	for _, p := range rule.Prefixes {
		if !validNetworkDriverSelection(p, rule.NetworkDriver) {
			return rule, "Недопустимый сетевой драйвер"
		}
	}
	var ok [3]bool
	rule.Title, ok[0] = cleanMachineText(r.PostFormValue("title"), 80)
	rule.Manufacturer, ok[1] = cleanMachineText(r.PostFormValue("manufacturer"), 120)
	rule.Note, ok[2] = cleanMachineText(r.PostFormValue("note"), 500)
	switch {
	case !ok[0] || !ok[1] || !ok[2]:
		return rule, "Слишком длинный текст или недопустимые символы"
	case rule.Title == "":
		return rule, "Укажите название правила"
	}
	return rule, ""
}

func rulesReturn(message string, id int64) string {
	out := "/machine-rules?message=" + url.QueryEscape(message)
	if id > 0 {
		out += fmt.Sprintf("#rule-%d", id)
	}
	return out
}

type macRuleList struct {
	Available bool
	Rules     []MacRule
	Query     string
	Total     int
	CanEdit   bool
	CanDelete bool
	CSRF      string
}

func (l macRuleList) Filtered() bool {
	return l.Query != ""
}

func macRuleMatches(rule MacRule, query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	for _, field := range []string{rule.Title, rule.Manufacturer, rule.Note} {
		if field != "" && strings.Contains(strings.ToLower(field), q) {
			return true
		}
	}
	for _, p := range rule.NormalizedPrefixes() {
		if strings.Contains(p, q) {
			return true
		}
	}
	switch rule.NetworkDriver {
	case "snp":
		if strings.Contains("snp snponly", q) || strings.Contains(strings.ToLower("прошивки (snponly)"), q) || strings.Contains(strings.ToLower(translate(langEN, "прошивки (snponly)")), q) {
			return true
		}
	case "ipxe":
		if strings.Contains("ipxe", q) {
			return true
		}
	}
	if digits := macDigits(q); len(digits) >= 2 && len(digits)*3 >= len(q)*2 {
		for _, p := range rule.NormalizedPrefixes() {
			if strings.Contains(macDigits(p), digits) {
				return true
			}
		}
	}
	return false
}

// macRulesPage shows the dedicated «Машины → Правила по префиксу MAC» page.
func (s *Server) macRulesPage(w http.ResponseWriter, r *http.Request) {
	render(w, "machine_rules", s.macRulesData(r))
}

func (s *Server) macRulesData(r *http.Request) pageData {
	data := pageData{Info: requestInfo(r), Message: r.URL.Query().Get("message"), Error: pageError(r), Form: pageForm(r)}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	_, available := s.Store.(MacRuleBook)
	list := macRuleList{
		Available: available,
		Query:     query,
		CanEdit:   available && Allowed(data.Info.User.Role, "images"),
		CanDelete: available && Allowed(data.Info.User.Role, "delete"),
		CSRF:      data.Info.CSRF,
	}
	if available {
		rules := s.macRules(r.Context())
		if machines, ok := s.refreshedBook(r.Context()); ok {
			for i := range rules {
				for _, info := range machines {
					if _, matched := rules[i].MatchesMAC(info.MAC); matched {
						rules[i].Machines++
					}
				}
			}
		}
		list.Total = len(rules)
		for _, rule := range rules {
			if macRuleMatches(rule, query) {
				list.Rules = append(list.Rules, rule)
			}
		}
	}
	data.MacRuleList = &list
	return data
}

func macRuleConflictMessage(err error) (string, bool) {
	var conflict *errMacRulePrefixConflict
	if !errors.As(err, &conflict) {
		return "", false
	}
	if conflict.Prefix != "" && conflict.Title != "" {
		return fmt.Sprintf("Префикс %s уже используется в правиле «%s»", conflict.Prefix, conflict.Title), true
	}
	return "Правило для этого префикса уже есть", true
}

// macRuleAdd adds a multi-prefix rule.
func (s *Server) macRuleAdd(w http.ResponseWriter, r *http.Request) {
	book, ok := s.Store.(MacRuleBook)
	if !ok {
		http.Error(w, "Правила по префиксу недоступны", http.StatusServiceUnavailable)
		return
	}
	rule, problem := parseMacRule(r)
	if problem != "" {
		http.Error(w, problem, http.StatusBadRequest)
		return
	}
	var id int64
	saved, err := s.mutateBootDrivers(r.Context(), func() error {
		var err error
		id, err = book.AddMacRule(r.Context(), rule)
		return err
	})
	result, message := driverMutationResult(saved, err, fmt.Sprintf("Правило «%s» добавлено", rule.Title))
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "mac_rule.add", result, strings.Join(rule.Prefixes, ","))
	if msg, isConflict := macRuleConflictMessage(err); isConflict {
		http.Error(w, msg, http.StatusConflict)
		return
	}
	if !saved {
		http.Error(w, "Не удалось сохранить правило", http.StatusServiceUnavailable)
		return
	}
	http.Redirect(w, r, rulesReturnContext(r, message, id), http.StatusSeeOther)
}

// macRuleEdit changes a rule's prefixes, title, maker, driver and note.
func (s *Server) macRuleEdit(w http.ResponseWriter, r *http.Request) {
	book, ok := s.Store.(MacRuleBook)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if !ok || err != nil || id <= 0 {
		http.Error(w, "Неверный идентификатор правила", http.StatusBadRequest)
		return
	}
	rule, problem := parseMacRule(r)
	if problem != "" {
		http.Error(w, problem, http.StatusBadRequest)
		return
	}
	rule.ID = id
	saved, err := s.mutateBootDrivers(r.Context(), func() error { return book.EditMacRule(r.Context(), rule) })
	result, message := driverMutationResult(saved, err, fmt.Sprintf("Правило «%s» сохранено", rule.Title))
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "mac_rule.edit", result, fmt.Sprintf("id=%d %s", id, strings.Join(rule.Prefixes, ",")))
	if msg, isConflict := macRuleConflictMessage(err); isConflict {
		http.Error(w, msg, http.StatusConflict)
		return
	}
	if errors.Is(err, errMacRuleNotFound) {
		http.Error(w, "Правило не найдено", http.StatusNotFound)
		return
	}
	if !saved {
		http.Error(w, "Не удалось сохранить правило", http.StatusServiceUnavailable)
		return
	}
	http.Redirect(w, r, rulesReturnContext(r, message, id), http.StatusSeeOther)
}

// macRuleDelete removes a rule; machines go back to the IEEE name.
func (s *Server) macRuleDelete(w http.ResponseWriter, r *http.Request) {
	book, ok := s.Store.(MacRuleBook)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if !ok || err != nil || id <= 0 {
		http.Error(w, "Неверный идентификатор правила", http.StatusBadRequest)
		return
	}
	saved, err := s.mutateBootDrivers(r.Context(), func() error { return book.DeleteMacRule(r.Context(), id) })
	result, message := driverMutationResult(saved, err, "Правило удалено")
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "mac_rule.delete", result, fmt.Sprintf("id=%d", id))
	if !saved {
		http.Error(w, "Не удалось удалить правило", http.StatusServiceUnavailable)
		return
	}
	http.Redirect(w, r, rulesReturnContext(r, message, 0), http.StatusSeeOther)
}

func rulesReturnContext(r *http.Request, message string, id int64) string {
	target, _ := url.Parse(rulesReturn(message, id))
	q := target.Query()
	if value := r.PostFormValue("q"); value != "" {
		q.Set("q", value)
	}
	target.RawQuery = q.Encode()
	return target.String()
}
