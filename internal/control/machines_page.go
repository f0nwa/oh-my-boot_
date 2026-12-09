package control

import (
	"context"
	_ "embed"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"omb/internal/agent"
	"omb/internal/boot"
)

// machineList is the «Система → Машины» page: every machine in the book,
// including those whose requests have long left the logs.
type machineList struct {
	Available bool
	Rows      []machineListRow
	Query     string
	Sort      string
	Total     int // machines in the book
	Named     int // with a name given by a person
	NoModel   int // never reported a model and none was written in
	// CanEdit and CanDelete follow the viewer's role.
	CanEdit, CanDelete bool
	CSRF               string
	// Duplicate is a MAC that «Добавить MAC» found already in the list.
	Duplicate   string
	DuplicateID int64
	// Rules are the MAC prefix rules with how many machines fit each;
	// RuleFilter is the rule the table is narrowed to.
	Rules      []MacRule
	RuleFilter *MacRule
	HasRules   bool // the store keeps rules

	BootFilter          string // "", "disk"
	DiskBootCount       int
	LocalBootKnown      bool
	InstallReportActive bool
	AttentionFilter     bool
	AttentionCount      int

	// Pagination
	Offset       int
	Limit        int
	TotalMatches int
	HasMore      bool
	NextOffset   int
}

// Filtered reports whether the table shows only part of the list.
func (l machineList) Filtered() bool {
	return l.Query != "" || l.RuleFilter != nil || l.BootFilter == "disk" || l.AttentionFilter
}

type machineListRow struct {
	MachineInfo
	Label         string // maker and model, else the network card's maker
	HasModel      bool   // Label is a model rather than the network card's maker
	CPUModel      string
	CPUCores      string
	LocalBootDisk bool
	Attention     MachineAttentionState
}

// machineSorts are the columns the table can be sorted by. Dates go newest
// first, text and addresses from the start of the alphabet.
var machineSorts = map[string]func(a, b machineListRow) int{
	"last":  func(a, b machineListRow) int { return b.LastSeen.Compare(a.LastSeen) },
	"first": func(a, b machineListRow) int { return b.FirstSeen.Compare(a.FirstSeen) },
	"mac":   func(a, b machineListRow) int { return strings.Compare(a.MAC, b.MAC) },
	"name": func(a, b machineListRow) int {
		an, bn := a.Name, b.Name
		if an == "" {
			an = a.OSHostname
		}
		if bn == "" {
			bn = b.OSHostname
		}
		return compareFilled(an, bn)
	},
	"model": func(a, b machineListRow) int {
		if a.HasModel != b.HasModel {
			if a.HasModel {
				return -1
			}
			return 1
		}
		return compareFilled(a.Label, b.Label)
	},
	"cpu":    func(a, b machineListRow) int { return compareFilled(a.CPUModel, b.CPUModel) },
	"serial": func(a, b machineListRow) int { return compareFilled(a.Serial, b.Serial) },
	"ip":     func(a, b machineListRow) int { return compareIP(a.LastIP, b.LastIP) },
}

// compareFilled orders text case-insensitively, empty values last.
func compareFilled(a, b string) int {
	switch {
	case a == "" && b == "":
		return 0
	case a == "":
		return 1
	case b == "":
		return -1
	}
	return strings.Compare(strings.ToLower(a), strings.ToLower(b))
}

// compareIP orders IPv4 addresses by number, empty ones last.
func compareIP(a, b string) int {
	ia, ib := net.ParseIP(a).To4(), net.ParseIP(b).To4()
	switch {
	case ia == nil && ib == nil:
		return compareFilled(a, b)
	case ia == nil:
		return 1
	case ib == nil:
		return -1
	}
	return strings.Compare(string(ia), string(ib))
}

// macDigits keeps the hex digits of a MAC typed in any form.
func macDigits(v string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(v) {
		if r >= '0' && r <= '9' || r >= 'a' && r <= 'f' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// matches reports whether a machine fits a multi-token search across its name,
// OS hostname, MAC (with or without separators), maker, model, SMBIOS version,
// network card maker, rule title, serial number, UUID, IP, firmware, network
// driver, local boot state, DHCP ignore status, or note.
func (r machineListRow) matches(query string) bool {
	fields := []string{
		r.Name, r.OSHostname, r.MAC, r.Label,
		r.Maker(), r.Model(), r.Manufacturer, r.Product, r.Version, r.BIOSVersion,
		r.NICVendor(), r.RuleTitle(), r.Serial, r.UUID, r.LastIP, r.Firmware, r.Note,
		r.HardwareSearchText(),
	}
	switch r.NetworkDriver {
	case "snp":
		fields = append(fields, "snp", "snponly", "прошивки (snponly)", translate(langEN, "прошивки (snponly)"))
	case "ipxe":
		fields = append(fields, "ipxe")
	}
	if r.LocalBootDisk {
		fields = append(fields, "с диска", translate(langEN, "с диска"))
	} else {
		fields = append(fields, "меню", translate(langEN, "меню"))
	}
	if r.Attention.Active {
		fields = append(fields, "Требует внимания", translate(langEN, "Требует внимания"), r.Attention.Summary)
	}
	if r.DHCPIgnored {
		fields = append(fields, "Игнорируется в DHCP", translate(langEN, "Игнорируется в DHCP"))
	}
	macs := make([]string, 0, len(r.MACs)+1)
	if r.MAC != "" {
		macs = append(macs, r.MAC)
	}
	for _, mm := range r.MACs {
		if mm.MAC != "" && mm.MAC != r.MAC {
			macs = append(macs, mm.MAC)
		}
	}
	return matchQueryTokensWith(query, nil, macs, fields...)
}

func normalizeMachineBootFilter(raw string) string {
	if strings.TrimSpace(raw) == "disk" {
		return "disk"
	}
	return ""
}

// buildMachineList sorts and filters the book for the page. ruleFilter
// narrows it to machines whose MAC starts with that rule's prefix.
// When limit <= 0, no slice limit is applied.
func buildMachineList(book []MachineInfo, query, sortBy string, rules macRules, ruleFilter string, offset, limit int) machineList {
	return buildMachineListWithLocalBoot(book, query, sortBy, rules, ruleFilter, "", nil, boot.AfterInstallPolicy{}, false, offset, limit)
}

func buildMachineListWithLocalBoot(book []MachineInfo, query, sortBy string, rules macRules, ruleFilter, bootFilter string, marks map[string]boot.LocalBootMark, policy boot.AfterInstallPolicy, localBootKnown bool, offset, limit int) machineList {
	return buildMachineListFull(book, query, sortBy, rules, ruleFilter, bootFilter, false, DefaultMachineAttentionPolicy(), langRU, marks, policy, localBootKnown, offset, limit)
}

func buildMachineListFull(book []MachineInfo, query, sortBy string, rules macRules, ruleFilter, bootFilter string, attentionFilter bool, attnPolicy MachineAttentionPolicy, lang string, marks map[string]boot.LocalBootMark, policy boot.AfterInstallPolicy, localBootKnown bool, offset, limit int) machineList {
	list := machineList{
		Available:           true,
		Query:               strings.TrimSpace(query),
		Sort:                sortBy,
		BootFilter:          normalizeMachineBootFilter(bootFilter),
		LocalBootKnown:      localBootKnown,
		InstallReportActive: !policy.ReportDisabled,
		AttentionFilter:     attentionFilter,
		Total:               len(book),
		Offset:              offset,
		Limit:               limit,
	}
	if list.Offset < 0 {
		list.Offset = 0
	}
	if _, ok := machineSorts[list.Sort]; !ok || (list.Sort == "cpu" && !list.InstallReportActive) {
		list.Sort = "last"
	}
	attachRules(book, rules)
	annotateSharedMACs(book)
	list.Rules = append([]MacRule(nil), rules...)
	for i := range list.Rules {
		for _, info := range book {
			if _, ok := list.Rules[i].MatchesMAC(info.MAC); ok {
				list.Rules[i].Machines++
			}
		}
	}
	if ruleID, err := strconv.ParseInt(strings.TrimSpace(ruleFilter), 10, 64); err == nil && ruleID > 0 {
		list.RuleFilter = macRules(list.Rules).findByID(ruleID)
	}
	now := time.Now()
	for _, info := range book {
		diskBoot := false
		if list.LocalBootKnown {
			mark, hasMark := marks[info.EffectiveKey()]
			diskBoot = policy.ResolveGate(mark, hasMark, now).Active
			if diskBoot {
				list.DiskBootCount++
			}
		}
		attn := EvaluateMachineAttention(info, attnPolicy, lang)
		if attn.Active {
			list.AttentionCount++
		}
		var cpuModel, cpuCores string
		if info.Hardware != nil && info.Hardware.CPU != nil {
			cpuModel = strings.TrimSpace(info.Hardware.CPU.Model)
			cpuCores = formatCPUCoresThreads(info.Hardware.CPU, lang)
		}
		row := machineListRow{
			MachineInfo:   info,
			Label:         machineLabel(&info, info.MAC),
			HasModel:      info.Model() != "",
			CPUModel:      cpuModel,
			CPUCores:      cpuCores,
			LocalBootDisk: diskBoot,
			Attention:     attn,
		}
		if info.Name != "" {
			list.Named++
		}
		if !row.HasModel {
			list.NoModel++
		}
		inRule := list.RuleFilter == nil
		if !inRule {
			_, inRule = list.RuleFilter.MatchesMAC(info.MAC)
		}
		inBoot := list.BootFilter != "disk" || row.LocalBootDisk
		inAttn := !list.AttentionFilter || row.Attention.Active
		if inRule && inBoot && inAttn && row.matches(list.Query) {
			list.Rows = append(list.Rows, row)
		}
	}
	by := machineSorts[list.Sort]
	sort.SliceStable(list.Rows, func(i, j int) bool {
		if c := by(list.Rows[i], list.Rows[j]); c != 0 {
			return c < 0
		}
		return list.Rows[i].MAC < list.Rows[j].MAC
	})
	list.TotalMatches = len(list.Rows)
	if list.Limit > 0 {
		if list.Offset < len(list.Rows) {
			end := list.Offset + list.Limit
			if end > len(list.Rows) {
				end = len(list.Rows)
			}
			list.Rows = list.Rows[list.Offset:end]
		} else {
			list.Rows = nil
		}
		if list.Offset+len(list.Rows) < list.TotalMatches {
			list.HasMore = true
			list.NextOffset = list.Offset + len(list.Rows)
		}
	}
	return list
}

// SortLink is the address of the page sorted by a column, keeping the search.
func (l machineList) SortLink(column string) string {
	v := url.Values{}
	if l.Query != "" {
		v.Set("q", l.Query)
	}
	if l.RuleFilter != nil {
		v.Set("rule", l.RuleFilter.FilterValue())
	}
	if l.BootFilter == "disk" {
		v.Set("boot", "disk")
	}
	if l.AttentionFilter {
		v.Set("attn", "1")
	}
	if column != "last" {
		v.Set("sort", column)
	}
	if len(v) == 0 {
		return "/machines"
	}
	return "/machines?" + v.Encode()
}

// BootFilterLink returns the page URL with the specified boot filter ("disk" or "").
func (l machineList) BootFilterLink(bootFilter string) string {
	v := url.Values{}
	if l.Query != "" {
		v.Set("q", l.Query)
	}
	if l.RuleFilter != nil {
		v.Set("rule", l.RuleFilter.FilterValue())
	}
	if bootFilter == "disk" {
		v.Set("boot", "disk")
	}
	if l.Sort != "" && l.Sort != "last" {
		v.Set("sort", l.Sort)
	}
	if len(v) == 0 {
		return "/machines"
	}
	return "/machines?" + v.Encode()
}

// AttentionFilterLink returns the page URL narrowed to machines needing attention.
func (l machineList) AttentionFilterLink() string {
	v := url.Values{}
	if l.Query != "" {
		v.Set("q", l.Query)
	}
	if l.RuleFilter != nil {
		v.Set("rule", l.RuleFilter.FilterValue())
	}
	v.Set("attn", "1")
	if l.Sort != "" && l.Sort != "last" {
		v.Set("sort", l.Sort)
	}
	return "/machines?" + v.Encode()
}

// SortLinkAll is the page without the search, keeping the order.
func (l machineList) SortLinkAll() string {
	return machineList{Sort: l.Sort}.SortLink(l.Sort)
}

// machineColumn is one sortable header of the table.
type machineColumn struct {
	Label, Link  string
	Active, Desc bool
}

func machineCol(l machineList, column, label string) machineColumn {
	return machineColumn{Label: label, Link: l.SortLink(column), Active: l.Sort == column, Desc: column == "last" || column == "first"}
}

// refreshedBook writes what the logs show into the book and reads it back,
// so a machine that booted a minute ago is already in the list.
func (s *Server) refreshedBook(ctx context.Context) ([]MachineInfo, bool) {
	book, ok := s.Store.(MachineBook)
	if !ok {
		return nil, false
	}
	var httpEvents []boot.Event
	if s.Boot != nil {
		if v, err := s.Boot.Events(ctx, 1000); err == nil {
			httpEvents = v
		}
	}
	var dhcp []agent.DHCPEvent
	if s.Agent != nil {
		if v, err := s.dhcpEvents(ctx); err == nil {
			dhcp = v
		}
	}
	if len(httpEvents) > 0 || len(dhcp) > 0 || s.Boot != nil {
		rows := machineRowsWith(httpEvents, dhcp, installLog{}, nil, time.Now())
		s.machineBook(ctx, rows, httpEvents)
	}
	machines, err := book.Machines(ctx)
	if err != nil {
		return nil, false
	}
	return machines, true
}

// machinesPage lists every machine in the book with search and sorting.
func (s *Server) machinesPage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("partial") == "1" {
		render(w, "machine_rows_partial", s.machinesData(r))
		return
	}
	render(w, "machines", s.machinesData(r))
}

// machinesData collects the table for the page and the import preview.
func (s *Server) machinesData(r *http.Request) pageData {
	data := pageData{Info: requestInfo(r), Message: r.URL.Query().Get("message"), Error: pageError(r), Form: pageForm(r)}
	q := r.URL.Query()
	offset := 0
	if v, err := strconv.Atoi(q.Get("offset")); err == nil && v >= 0 {
		offset = v
	}
	const limit = 50
	attnFilter := q.Get("attn") == "1"
	lang := normalizeLanguage(data.Info.User.Language)
	machines, ok := s.refreshedBook(r.Context())
	if ok {
		marks, policy, localBootKnown := s.loadLocalBootContext(r.Context())
		if !localBootKnown && s.Agent != nil {
			if cfg, err := s.Agent.Config(r.Context()); err == nil {
				policy.ReportDisabled = cfg.AfterInstallReportDisabled
			}
		}
		attnPolicy := s.machineAttentionPolicy(r.Context())
		list := buildMachineListFull(machines, q.Get("q"), q.Get("sort"), s.macRules(r.Context()), q.Get("rule"), q.Get("boot"), attnFilter, attnPolicy, lang, marks, policy, localBootKnown, offset, limit)
		_, list.HasRules = s.Store.(MacRuleBook)
		data.MachineList = &list
	} else {
		data.MachineList = &machineList{Query: q.Get("q"), BootFilter: normalizeMachineBootFilter(q.Get("boot")), AttentionFilter: attnFilter, Offset: offset, Limit: limit}
	}
	role := data.Info.User.Role
	data.MachineList.CanEdit = ok && Allowed(role, "images")
	data.MachineList.CanDelete = ok && Allowed(role, "delete")
	data.MachineList.CSRF = data.Info.CSRF
	// A failed «Добавить MAC» for a MAC already in the list links to it.
	if data.Error != "" && data.Form != nil {
		if mac, valid := parseMAC(data.Form.Get("mac")); valid {
			for _, m := range machines {
				if m.MAC == mac {
					data.MachineList.Duplicate = mac
					data.MachineList.DuplicateID = m.ID
					break
				}
			}
		}
	}
	return data
}

// parseMAC reads a MAC typed in any common form — bc:24:11:aa:bb:01,
// BC-24-11-AA-BB-01, bc2411aabb01, bc24.11aa.bb01 — as aa:bb:cc:dd:ee:ff.
// All-zero, broadcast and multicast addresses are not network cards.
func parseMAC(v string) (string, bool) {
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
	if len(d) != 12 || d == "000000000000" {
		return "", false
	}
	if first := strings.IndexByte("0123456789abcdef", d[1]); first&1 == 1 {
		return "", false // multicast and broadcast
	}
	parts := make([]string, 6)
	for i := range parts {
		parts[i] = d[2*i : 2*i+2]
	}
	return strings.Join(parts, ":"), true
}

// machinesReturn is the table address to go back to after a form: the same
// search and order, the message, and the machine's row.
func machinesReturn(r *http.Request, message, mac string) string {
	v := url.Values{}
	if q := strings.TrimSpace(r.PostFormValue("q")); q != "" && len(q) <= 200 {
		v.Set("q", q)
	}
	if sortBy := r.PostFormValue("sort"); sortBy != "last" {
		if _, ok := machineSorts[sortBy]; ok {
			v.Set("sort", sortBy)
		}
	}
	if r.PostFormValue("boot") == "disk" {
		v.Set("boot", "disk")
	}
	v.Set("message", message)
	out := "/machines?" + v.Encode()
	if mac != "" {
		out += "#m-" + mac
	}
	return out
}

// machineAdd adds a machine by MAC before it ever boots.
func (s *Server) machineAdd(w http.ResponseWriter, r *http.Request) {
	book, ok := s.Store.(MachineBook)
	if !ok {
		http.Error(w, "Список машин недоступен", http.StatusServiceUnavailable)
		return
	}
	mac, valid := parseMAC(r.PostFormValue("mac"))
	if !valid {
		http.Error(w, "Неверный MAC-адрес: нужно 12 шестнадцатеричных цифр, например bc:24:11:aa:bb:01", http.StatusBadRequest)
		return
	}
	edit, valid := parseMachineEdit(r)
	if !valid {
		http.Error(w, "Слишком длинный текст или недопустимые символы", http.StatusBadRequest)
		return
	}
	added, err := book.AddMachine(r.Context(), mac, edit)
	if err != nil {
		http.Error(w, "Не удалось сохранить машину", http.StatusServiceUnavailable)
		return
	}
	if !added {
		http.Error(w, "Такой MAC уже есть в списке", http.StatusConflict)
		return
	}
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "machine.add", "ok", mac)
	http.Redirect(w, r, machinesReturn(r, "Машина добавлена", ""), http.StatusSeeOther)
}

// machineTableEdit saves a row edited in the table and returns to it.
func (s *Server) machineTableEdit(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	book, ok := s.Store.(MachineBook)
	if err != nil || id <= 0 || !ok {
		http.Error(w, "Неверный идентификатор машины", http.StatusBadRequest)
		return
	}
	edit, valid := parseMachineEdit(r)
	if !valid {
		http.Error(w, "Слишком длинный текст или недопустимые символы", http.StatusBadRequest)
		return
	}
	if err := book.EditMachine(r.Context(), id, edit); err != nil {
		http.Error(w, "Не удалось сохранить машину", http.StatusServiceUnavailable)
		return
	}
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "machine.edit", "ok", strconv.FormatInt(id, 10))
	http.Redirect(w, r, machinesReturn(r, "Машина сохранена", strconv.FormatInt(id, 10)), http.StatusSeeOther)
}

// machineTableDelete removes a machine from the list and returns to the table.
func (s *Server) machineTableDelete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	book, ok := s.Store.(MachineBook)
	if err != nil || id <= 0 || !ok {
		http.Error(w, "Неверный идентификатор машины", http.StatusBadRequest)
		return
	}
	machine, _, _ := s.findMachineByID(r.Context(), id)
	saved, err := s.mutateBootDrivers(r.Context(), func() error { return book.DeleteMachine(r.Context(), id) })
	result, message := driverMutationResult(saved, err, "Машина удалена из списка")
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "machine.delete", result, strconv.FormatInt(id, 10))
	if !saved {
		http.Error(w, "Не удалось удалить машину", http.StatusServiceUnavailable)
		return
	}
	if machine.ID > 0 {
		s.bookCache.forget(machine.EffectiveKey())
	}
	http.Redirect(w, r, machinesReturn(r, message, ""), http.StatusSeeOther)
}

//go:embed machines.js
var machinesJS []byte

func machinesScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(machinesJS)
}
