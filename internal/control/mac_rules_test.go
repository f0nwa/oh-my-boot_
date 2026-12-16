package control

import (
	"context"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// rulesBook is an in-memory book of machines with multi-prefix MAC rules.
type rulesBook struct {
	*bookStore
	nextID int64
	rules  map[int64]MacRule
}

func (b *rulesBook) MacRules(context.Context) ([]MacRule, error) {
	var out []MacRule
	for _, r := range b.rules {
		out = append(out, r)
	}
	return out, nil
}

func (b *rulesBook) checkConflict(prefixes []string, excludeID int64) error {
	want := make(map[string]bool, len(prefixes))
	for _, p := range prefixes {
		want[p] = true
	}
	for id, existing := range b.rules {
		if id == excludeID {
			continue
		}
		for _, p := range existing.NormalizedPrefixes() {
			if want[p] {
				return &errMacRulePrefixConflict{Prefix: p, Title: existing.Title}
			}
		}
	}
	return nil
}

func (b *rulesBook) AddMacRule(_ context.Context, r MacRule) (int64, error) {
	ps := append([]string(nil), r.NormalizedPrefixes()...)
	sort.Strings(ps)
	if err := b.checkConflict(ps, 0); err != nil {
		return 0, err
	}
	b.nextID++
	r.ID = b.nextID
	r.Prefixes = ps
	if len(ps) > 0 {
		r.Prefix = ps[0]
	}
	b.rules[r.ID] = r
	return r.ID, nil
}

func (b *rulesBook) EditMacRule(_ context.Context, r MacRule) error {
	if _, ok := b.rules[r.ID]; !ok {
		return errMacRuleNotFound
	}
	ps := append([]string(nil), r.NormalizedPrefixes()...)
	sort.Strings(ps)
	if err := b.checkConflict(ps, r.ID); err != nil {
		return err
	}
	r.Prefixes = ps
	if len(ps) > 0 {
		r.Prefix = ps[0]
	}
	b.rules[r.ID] = r
	return nil
}

func (b *rulesBook) DeleteMacRule(_ context.Context, id int64) error {
	delete(b.rules, id)
	return nil
}

func newRulesBook(role string) *rulesBook {
	store := machinesFixture()
	store.user.Role = role
	store.machines["bc:24:11:04:2a:ed"] = MachineInfo{ID: 10, MachineKey: "mac:bc:24:11:04:2a:ed", MAC: "bc:24:11:04:2a:ed", FirstSeen: time.Now().Add(-time.Hour), LastSeen: time.Now()}
	return &rulesBook{
		bookStore: store,
		nextID:    2,
		rules: map[int64]MacRule{
			1: {ID: 1, Prefix: "bc:24:11", Prefixes: []string{"bc:24:11"}, Title: "Стенд Proxmox", Manufacturer: "Proxmox (виртуальная карта)"},
			2: {ID: 2, Prefix: "bc:24:11:52", Prefixes: []string{"bc:24:11:52"}, Title: "Тестовые ВМ 52"},
		},
	}
}

func TestParseMACPrefix(t *testing.T) {
	for in, want := range map[string]string{
		"BC:24:11":             "bc:24:11",
		"bc-24-11-52":          "bc:24:11:52",
		"bc2411520":            "", // odd digits
		"bc24115202":           "bc:24:11:52:02",
		"bc:24":                "",
		"bc:24:11:52:02:37":    "bc:24:11:52:02:37", // full 6-byte MAC for specific adapter
		"bc:24:11:52:02:37:01": "",                  // 7 bytes invalid
		"01:00:5e":             "",                  // multicast
		"zz:24:11":             "",
	} {
		got, ok := parseMACPrefix(in)
		if got != want || ok != (want != "") {
			t.Errorf("parseMACPrefix(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}

func TestSharedAdapterRuleMatchingAndUI(t *testing.T) {
	rules := macRules{
		{ID: 1, Prefixes: []string{"00:1b:21"}, Title: "Intel OUI", NetworkDriver: "ipxe"},
		{ID: 2, Prefixes: []string{"00:1b:21:44:88:aa"}, Title: "Адаптер Belkin #1", NetworkDriver: "snp", SharedAdapter: true},
	}
	got := rules.match("00:1b:21:44:88:aa")
	if got == nil || got.ID != 2 || !got.SharedAdapter || got.SingleFullMAC() != "00:1b:21:44:88:aa" {
		t.Fatalf("match full MAC = %+v, want rule #2 shared adapter", got)
	}
	if !macRuleMatches(rules[1], "общий адаптер") || !macRuleMatches(rules[1], "shared adapter") {
		t.Fatalf("macRuleMatches should match shared adapter keywords")
	}

	data := samplePageData(langRU)
	data.MacRuleList = &macRuleList{
		Available: true,
		Rules:     rules,
		Total:     len(rules),
		CanEdit:   true,
		CanDelete: true,
		CSRF:      "csrf-token",
	}
	body := renderPage("machine_rules", data)
	for _, want := range []string{
		`общий адаптер`,
		`/events?tab=dhcp&mac=00%3a1b%3a21%3a44%3a88%3aaa`,
		`name="shared_adapter"`,
		`data-shared-adapter="1"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("machine_rules page missing %q", want)
		}
	}
}

func TestParseMACPrefixes(t *testing.T) {
	got, errText := parseMACPrefixes("BC-24-11, 00:1b:21\nbc:24:11\n d4bed952")
	if errText != "" {
		t.Fatalf("unexpected error: %s", errText)
	}
	if strings.Join(got, ",") != "00:1b:21,bc:24:11,d4:be:d9:52" {
		t.Fatalf("got=%v", got)
	}
	if _, errText := parseMACPrefixes("   \n , "); errText == "" {
		t.Fatal("empty input must fail")
	}
	if _, errText := parseMACPrefixes("bc:24:11\n01:00:5e"); errText == "" {
		t.Fatal("multicast prefix must fail")
	}
}

func TestMacRulesPickTheLongestPrefixAndLabelMachines(t *testing.T) {
	rules := macRules{
		{ID: 1, Prefixes: []string{"bc:24:11", "d4:be:d9"}, Title: "Стенд Proxmox", Manufacturer: "Proxmox (виртуальная карта)"},
		{ID: 2, Prefixes: []string{"bc:24:11:52"}, Title: "Тестовые ВМ 52"},
	}
	if r := rules.match("bc:24:11:52:02:37"); r == nil || r.ID != 2 || r.Prefix != "bc:24:11:52" {
		t.Fatalf("longest: %+v", r)
	}
	if r := rules.match("bc:24:11:04:2a:ed"); r == nil || r.ID != 1 || r.Prefix != "bc:24:11" {
		t.Fatalf("short: %+v", r)
	}
	if r := rules.match("d4:be:d9:aa:bb:cc"); r == nil || r.ID != 1 || r.Prefix != "d4:be:d9" {
		t.Fatalf("second prefix of rule 1: %+v", r)
	}
	if r := rules.match("00:1b:21:aa:bb:cc"); r != nil {
		t.Fatalf("no rule expected: %+v", r)
	}
	// Order: model (person's or BIOS) → rule → IEEE.
	withModel := MachineInfo{MAC: "bc:24:11:52:02:37", Manufacturer: "QEMU", Product: "Standard PC"}
	withModel.Rule = rules.match(withModel.MAC)
	if got := machineLabel(&withModel, withModel.MAC); got != "QEMU Standard PC" {
		t.Fatalf("model label=%q", got)
	}
	bare := MachineInfo{MAC: "bc:24:11:04:2a:ed", Rule: rules.match("bc:24:11:04:2a:ed")}
	if got := machineLabel(&bare, bare.MAC); got != "Стенд Proxmox" {
		t.Fatalf("rule label=%q", got)
	}
	// The rule's maker names the network card instead of the IEEE entry.
	if got := bare.NICVendor(); got != "Proxmox (виртуальная карта)" {
		t.Fatalf("nic=%q", got)
	}
	// Rows of the Now page and the journal get the rule too.
	rows := []machineRow{{MAC: "bc:24:11:04:2a:ed"}, {MAC: "aa:00:00:00:00:01"}}
	describeMachines(rows, map[string]MachineInfo{}, rules)
	if rows[0].Label != "Стенд Proxmox" {
		t.Fatalf("row label=%q", rows[0].Label)
	}
}

func TestMacRulesOnTheMachinesPage(t *testing.T) {
	store := newRulesBook("operator")
	s := &Server{Store: store}
	// Rules live on their own /machine-rules tab, not under the /machines table.
	machinesPage := libraryGet(t, s, "/machines")
	if strings.Contains(machinesPage, `class="mac-rules"`) {
		t.Fatal("/machines must not embed the mac-rules section")
	}
	page := libraryGet(t, s, "/machine-rules")
	for _, want := range []string{"Правила по префиксу MAC", "bc:24:11:52", "Тестовые ВМ 52", `href="/machines?rule=1"`, `action="/machine-rules"`, "Стенд Proxmox", `class="rule-title-btn" data-rule-edit-btn data-id="1"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("page lacks %q", want)
		}
	}
	if strings.Contains(page, "/machine-rules/1/delete") {
		t.Fatal("operator sees rule delete")
	}
	// Search on /machine-rules narrows the table.
	filtered := libraryGet(t, s, "/machine-rules?q=52")
	if !strings.Contains(filtered, "Тестовые ВМ 52") || strings.Contains(filtered, `id="rule-1"`) || !strings.Contains(filtered, "Найдено: 1 из 2") {
		t.Fatalf("rules search: %s", filtered)
	}
	// Filter by rule: every machine whose MAC starts with any prefix of rule 1.
	page = libraryGet(t, s, "/machines?rule=1")
	if !strings.Contains(page, "«Стенд Proxmox»") || !strings.Contains(page, "Найдено: 2 из 4") || strings.Contains(page, `id="m-00:1b:21:aa:bb:cc"`) {
		t.Fatalf("rule filter: %s", page)
	}
	// Add multi-prefix rule, reject a conflicting prefix and bad inputs, edit prefixes.
	res := menuPost(t, s, "/machine-rules", url.Values{"prefixes": {"00-1B-21\nd4:be:d9, 54:bf:64\nf8:b1:56"}, "title": {"Ноутбуки Intel"}, "manufacturer": {"Intel"}})
	if res.Code != http.StatusSeeOther || !strings.HasPrefix(res.Header().Get("Location"), "/machine-rules?") || len(store.rules[3].Prefixes) != 4 || store.rules[3].Title != "Ноутбуки Intel" {
		t.Fatalf("add: %d loc=%q %+v", res.Code, res.Header().Get("Location"), store.rules)
	}
	// Table shows 3 visible chips + +1 badge.
	rulesPage := libraryGet(t, s, "/machine-rules")
	if !strings.Contains(rulesPage, `>+1</span>`) {
		t.Fatalf("expected +1 overflow chip for 4 prefixes:\n%s", rulesPage)
	}
	// Conflict with an existing prefix in another rule returns 409 naming the rule.
	if res := menuPost(t, s, "/machine-rules", url.Values{"prefixes": {"d4:be:d9"}, "title": {"x"}}); res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), "Префикс d4:be:d9 уже используется в правиле «Ноутбуки Intel»") {
		t.Fatalf("duplicate: %d %s", res.Code, res.Body.String())
	}
	if res := menuPost(t, s, "/machine-rules", url.Values{"prefixes": {"00:1b"}, "title": {"x"}}); res.Code != http.StatusBadRequest {
		t.Fatalf("bad prefix: %d", res.Code)
	}
	if res := menuPost(t, s, "/machine-rules", url.Values{"prefixes": {"00:1c:21"}, "title": {""}}); res.Code != http.StatusBadRequest {
		t.Fatalf("no title: %d", res.Code)
	}
	// Edit rule 3: change title, note and prefixes (keep 00:1b:21, replace others with aa:bb:cc).
	res = menuPost(t, s, "/machine-rules/3", url.Values{"prefixes": {"00:1b:21\naa:bb:cc"}, "title": {"Ноутбуки"}, "manufacturer": {""}, "note": {"офис"}})
	if res.Code != http.StatusSeeOther || !strings.HasPrefix(res.Header().Get("Location"), "/machine-rules?") || store.rules[3].Title != "Ноутбуки" || store.rules[3].Note != "офис" || strings.Join(store.rules[3].Prefixes, ",") != "00:1b:21,aa:bb:cc" {
		t.Fatalf("edit: %d loc=%q %+v", res.Code, res.Header().Get("Location"), store.rules[3])
	}
	// Editing rule 3 to steal bc:24:11 from rule 1 fails with 409.
	if res := menuPost(t, s, "/machine-rules/3", url.Values{"prefixes": {"00:1b:21\nbc:24:11"}, "title": {"Ноутбуки"}}); res.Code != http.StatusConflict {
		t.Fatalf("edit conflict: %d", res.Code)
	}
	if page := libraryGet(t, s, "/machines"); !strings.Contains(page, "Ноутбуки") {
		t.Fatal("rule label not on the machine without a model")
	}
	if res := menuPost(t, s, "/machine-rules/3/delete", url.Values{}); res.Code != http.StatusForbidden {
		t.Fatalf("operator delete: %d", res.Code)
	}
	store.user.Role = "admin"
	if res := menuPost(t, s, "/machine-rules/3/delete", url.Values{}); res.Code != http.StatusSeeOther || !strings.HasPrefix(res.Header().Get("Location"), "/machine-rules?") || len(store.rules) != 2 {
		t.Fatalf("admin delete: %d loc=%q", res.Code, res.Header().Get("Location"))
	}
	// Batch delete by ID.
	if res := menuPost(t, s, "/machine-rules/delete-batch", url.Values{"item": {strconv.FormatInt(2, 10)}}); res.Code != http.StatusSeeOther || len(store.rules) != 1 {
		t.Fatalf("batch delete: %d rules=%+v", res.Code, store.rules)
	}
	// Observers see the rules and search, but no edit/delete POST forms or clickable edit title.
	store.user.Role = "observer"
	page = libraryGet(t, s, "/machine-rules")
	if !strings.Contains(page, "Стенд Proxmox") || strings.Contains(page, `method="post" action="/machine-rules`) || strings.Contains(page, `class="rule-title-btn"`) || strings.Contains(page, `data-rule-edit-btn`) {
		t.Fatal("observer view of rules")
	}
}

func TestMachinePageShowsTheRule(t *testing.T) {
	store := newRulesBook("observer")
	page := libraryGet(t, &Server{Store: store}, "/events/machines/10")
	if !strings.Contains(page, "Стенд Proxmox") || !strings.Contains(page, `href="/machines?rule=1"`) || !strings.Contains(page, "Proxmox (виртуальная карта)") {
		t.Fatalf("machine page: %s", page)
	}
}

func TestMacRulesPageInEnglish(t *testing.T) {
	store := newRulesBook("admin")
	store.user.Language = langEN
	s := &Server{Store: store}
	for _, path := range []string{"/machine-rules", "/machines?rule=1"} {
		page := libraryGet(t, s, path)
		for _, data := range []string{"Русский", "Стенд Proxmox", "Тестовые ВМ 52", "Proxmox (виртуальная карта)", "стенд для проверки установки Windows 11 с драйверами и ответами", "стенд для проверки установки Windows 11…"} {
			page = strings.ReplaceAll(page, data, "")
		}
		if !strings.Contains(page, "MAC prefix rules") {
			t.Fatalf("%s: no rules nav/heading", path)
		}
		if found := cyrillic.FindAllString(page, 5); len(found) > 0 {
			t.Fatalf("%s: Russian text on the English page: %q", path, found)
		}
	}
}
