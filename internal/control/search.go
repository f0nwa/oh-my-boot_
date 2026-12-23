package control

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"omb/internal/agent"
	"omb/internal/boot"
)

// searchResult is one hit of the ⌘K search.
type searchResult struct {
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Sub   string `json:"sub"`
	Href  string `json:"href"`
}

const (
	maxSearchResults = 25
	maxSearchPerKind = 6
)

// searchKey folds text for matching: lower case, and MAC addresses match
// with or without separators.
func searchKey(text string) string {
	return strings.NewReplacer(":", "", "-", "", " ", "").Replace(strings.ToLower(text))
}

func searchMatch(query string, fields ...string) bool {
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	if len(tokens) == 0 {
		return false
	}
	for _, tok := range tokens {
		compact := searchKey(tok)
		matched := false
		for _, field := range fields {
			if field == "" {
				continue
			}
			if strings.Contains(strings.ToLower(field), tok) || (compact != "" && strings.Contains(searchKey(field), compact)) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

// matchQueryTokens reports whether every whitespace-separated token in query
// matches at least one of the provided text fields (case-insensitively).
// Empty queries match everything.
func matchQueryTokens(query string, fields ...string) bool {
	return matchQueryTokensWith(query, nil, nil, fields...)
}

// matchQueryTokensWith reports whether every whitespace-separated token in
// query matches at least one text field, SHA-256 hash (via searchMatchSHA),
// or MAC address/prefix (matching hex digits with or without separators).
// Empty queries match everything.
func matchQueryTokensWith(query string, shas []string, macs []string, fields ...string) bool {
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	if len(tokens) == 0 {
		return true
	}
	lowerFields := make([]string, 0, len(fields))
	for _, f := range fields {
		if f != "" {
			lowerFields = append(lowerFields, strings.ToLower(f))
		}
	}
	macHex := make([]string, 0, len(macs))
	for _, m := range macs {
		if d := macDigits(m); d != "" {
			macHex = append(macHex, d)
		}
	}
	for _, tok := range tokens {
		matched := false
		for _, f := range lowerFields {
			if strings.Contains(f, tok) {
				matched = true
				break
			}
		}
		if !matched {
			for _, sha := range shas {
				if searchMatchSHA(tok, sha) {
					matched = true
					break
				}
			}
		}
		if !matched && len(macHex) > 0 {
			if digits := macDigits(tok); len(digits) >= 4 && len(digits)*3 >= len(tok)*2 {
				for _, mh := range macHex {
					if strings.Contains(mh, digits) {
						matched = true
						break
					}
				}
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

// searchMatchSHA matches a search query against a SHA-256 hash.
func searchMatchSHA(query string, sha string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	sha = strings.ToLower(strings.TrimSpace(sha))
	if q == "" || sha == "" || len(q) < 3 {
		return false
	}
	if strings.Contains(sha, q) {
		return true
	}
	short := strings.ToLower(shortSHA(sha))
	if strings.Contains(short, q) || strings.Contains(strings.ReplaceAll(short, "…", "..."), q) {
		return true
	}
	return false
}

// searchAll finds machines, installations, images, answer files and pages
// whose names, keys, files or MAC addresses contain the query.
func (s *Server) searchAll(r *http.Request, query string) []searchResult {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil
	}
	info := requestInfo(r)
	var results []searchResult
	countsByKind := map[string]int{}
	add := func(result searchResult) {
		if len(results) >= maxSearchResults || countsByKind[result.Kind] >= maxSearchPerKind {
			return
		}
		countsByKind[result.Kind]++
		results = append(results, result)
	}
	var httpEvents []boot.Event
	if s.Boot != nil {
		if v, err := s.Boot.Events(r.Context(), 1000); err == nil {
			httpEvents = v
		}
	}
	var dhcp []agent.DHCPEvent
	if s.Agent != nil {
		if v, err := s.dhcpEvents(r.Context()); err == nil {
			dhcp = v
		}
	}
	names := s.menuNames(r.Context())
	rows := machineRows(httpEvents, dhcp, names)
	allMachines, hasBook := s.machineBookList(r.Context(), rows, httpEvents)
	rules := s.macRules(r.Context())
	rowByMAC := make(map[string]machineRow, len(rows))
	for _, row := range rows {
		rowByMAC[row.MAC] = row
	}
	seenMAC := map[string]bool{}
	if hasBook {
		for _, m := range allMachines {
			seenMAC[m.MAC] = true
			for _, mm := range m.MACs {
				seenMAC[mm.MAC] = true
			}
			macs := make([]string, 0, len(m.MACs)+1)
			if m.MAC != "" {
				macs = append(macs, m.MAC)
			}
			for _, mm := range m.MACs {
				if mm.MAC != "" && mm.MAC != m.MAC {
					macs = append(macs, mm.MAC)
				}
			}
			ip, choice := m.LastIP, ""
			if m.SharedMACCount <= 1 {
				if row, ok := rowByMAC[m.MAC]; ok {
					if row.IP != "" {
						ip = row.IP
					}
					choice = row.Choice
				}
			}
			if matchQueryTokensWith(query, nil, macs, ip, m.Name, m.OSHostname, m.Maker(), m.Model(), m.Manufacturer, m.Product, m.Version, m.BIOSVersion, m.Serial, m.UUID, m.Firmware, m.NetworkDriver, m.Note, m.NICVendor(), m.RuleTitle(), m.HardwareSearchText()) {
				add(machineSearchResult(m.MAC, ip, choice, m))
			}
		}
	}
	for _, row := range rows {
		if seenMAC[row.MAC] {
			continue
		}
		info := MachineInfo{MAC: row.MAC, Rule: rules.match(row.MAC)}
		if searchMatch(query, row.MAC, row.IP, row.Firmware, info.NICVendor(), info.RuleTitle()) {
			add(machineSearchResult(row.MAC, row.IP, row.Choice, info))
		}
	}
	for _, rule := range rules {
		if macRuleMatches(rule, query) {
			sub := rule.PrefixesSummary()
			if rule.Manufacturer != "" {
				sub += " · " + rule.Manufacturer
			}
			add(searchResult{
				Kind:  "Правило MAC",
				Title: rule.Title,
				Sub:   sub,
				Href:  "/machine-rules?q=" + url.QueryEscape(rule.Title),
			})
		}
	}
	authors := s.resourceAuthors(r.Context())
	profiles, answers, configs, err := s.menuSources(r.Context())
	seenImages := map[string]bool{}
	if s.Images != nil {
		catCtx, cancel := context.WithTimeout(r.Context(), time.Second)
		cat, catErr := s.Images.Catalog(catCtx)
		cancel()
		if catErr == nil {
			storageNames := map[int64]string{}
			for _, st := range cat.Storages {
				storageNames[st.ID] = st.Name
				loc := st.Root
				if st.Server != "" && st.Share != "" {
					loc = "//" + st.Server + "/" + st.Share
				} else if st.Server != "" && st.ExportPath != "" {
					loc = st.Server + ":" + st.ExportPath
				} else if st.HostPath != "" {
					loc = st.HostPath
				}
				if searchMatch(query, st.Name, st.Kind, st.Server, st.Share, st.ExportPath, st.HostPath, st.Root) {
					add(searchResult{
						Kind:  "Хранилище",
						Title: st.Name,
						Sub:   loc,
						Href:  "/storages",
					})
				}
			}
			imgNames, _ := s.imageNames(r.Context())
			for _, img := range cat.Images {
				if !img.Present {
					continue
				}
				stName := storageNames[img.StorageID]
				key := imageAuthorKey(img.StorageID, img.Path)
				author := authors.Images[key]
				title := imgNames[key]
				if title == "" {
					title = img.Path
				}
				seenImages[key] = true
				if matchQueryTokensWith(query, []string{img.SHA256}, nil, title, img.Path, img.Kind, stName, author) {
					sub := img.Path
					if stName != "" && title != img.Path {
						sub = stName + " · " + img.Path
					} else if stName != "" {
						sub = stName
					}
					if author != "" {
						sub += " · " + author
					}
					add(searchResult{
						Kind:  "Образ",
						Title: title,
						Sub:   sub,
						Href:  "/images?q=" + url.QueryEscape(title),
					})
				}
			}
		}
	}
	if err == nil {
		if draft, active, err := s.currentDraft(r.Context()); err == nil {
			inDraft := map[string]bool{}
			for _, item := range draft.Items {
				inDraft[menuDraftItemKey(item)] = true
			}
			sources, _ := s.installationMenuSources(r.Context())
			for _, row := range s.installationRows(r.Context(), profiles, answers, configs, draft, active, sources) {
				if installationMatchesQuery(row, query) {
					href := "/installations?q=" + url.QueryEscape(row.Key)
					if inDraft[row.Key] {
						href = "/menu?item=" + url.QueryEscape(row.Key)
					}
					sub := row.Key
					if row.Author != "" {
						sub += " · " + row.Author
					}
					add(searchResult{Kind: "Загрузка", Title: row.Title, Sub: sub, Href: href})
				}
			}
		}
		for _, profile := range profiles {
			if seenImages[imageAuthorKey(profile.StorageID, profile.Path)] {
				continue
			}
			author := authors.Images[imageAuthorKey(profile.StorageID, profile.Path)]
			if searchMatch(query, profile.Title, profile.Path, author) {
				sub := profile.Path
				if author != "" {
					sub += " · " + author
				}
				add(searchResult{Kind: "Образ", Title: profile.Title, Sub: sub, Href: "/images?q=" + url.QueryEscape(profile.Title)})
			}
		}
		for _, answer := range answers {
			author := authors.Answers[answer.ID]
			if matchQueryTokensWith(query, []string{answer.SHA256}, nil, answer.Title, answer.Description, author) {
				sub := shortSHA(answer.SHA256)
				if answer.Description != "" {
					sub += " · " + answer.Description
				}
				if author != "" {
					sub += " · " + author
				}
				add(searchResult{Kind: "Скрипт установки", Title: answer.Title, Sub: sub, Href: "/answers?q=" + url.QueryEscape(answer.Title)})
			}
		}
		for _, cfg := range configs {
			author := cfg.Author
			if author == "" {
				author = authors.DriverConfigs[cfg.ID]
			}
			if matchQueryTokensWith(query, []string{cfg.Build.WIMSHA256}, nil, cfg.Title, author, fmt.Sprintf("№ %d", cfg.ID)) {
				title := cfg.Title
				if title == "" {
					title = fmt.Sprintf("%s %d", translate(normalizeLanguage(info.User.Language), "Конфигурация №"), cfg.ID)
				}
				sub := fmt.Sprintf("№ %d", cfg.ID)
				if author != "" {
					sub += " · " + author
				}
				if cfg.Build.WIMSHA256 != "" {
					sub += " · " + shortSHA(cfg.Build.WIMSHA256)
				}
				add(searchResult{Kind: "Конфигурация WinPE", Title: title, Sub: sub, Href: fmt.Sprintf("/drivers#driver-config-%d", cfg.ID)})
			}
		}
	}
	if s.Store != nil {
		if autoinstalls, err := s.Store.UbuntuAutoinstalls(r.Context()); err == nil {
			for _, file := range autoinstalls {
				author := authors.UbuntuAnswers[file.ID]
				if matchQueryTokensWith(query, []string{file.SHA256}, nil, file.Title, file.Description, author) {
					sub := shortSHA(file.SHA256)
					if file.Description != "" {
						sub += " · " + file.Description
					}
					if author != "" {
						sub += " · " + author
					}
					add(searchResult{Kind: "Скрипт установки", Title: file.Title, Sub: sub, Href: "/answers?q=" + url.QueryEscape(file.Title)})
				}
			}
		}
		if swStore := s.softwareStore(); swStore != nil {
			if pkgs, err := swStore.ListSoftwarePackages(r.Context()); err == nil {
				for _, pkg := range pkgs {
					if matchQueryTokens(query, pkg.Name, pkg.Slug, pkg.Description, pkg.InstallCommand, pkg.DestDirWindows, pkg.DestDirUbuntu, pkg.TargetOS) {
						sub := pkg.Slug + " · " + humanSize(info.User.Language, pkg.TotalBytes)
						if pkg.Description != "" {
							sub += " · " + pkg.Description
						}
						add(searchResult{
							Kind:  "ПО и файлы",
							Title: pkg.Name,
							Sub:   sub,
							Href:  fmt.Sprintf("/software/%d", pkg.ID),
						})
					}
				}
			}
			if bundles, err := swStore.ListSoftwareBundles(r.Context()); err == nil {
				for _, b := range bundles {
					if matchQueryTokens(query, b.Name, b.Description, b.TargetOS) {
						sub := softwareOSLabel(b.TargetOS) + fmt.Sprintf(" · %d", len(b.PackageIDs))
						if b.Description != "" {
							sub += " · " + b.Description
						}
						add(searchResult{
							Kind:  "Набор ПО",
							Title: b.Name,
							Sub:   sub,
							Href:  "/software?tab=bundles&q=" + url.QueryEscape(b.Name),
						})
					}
				}
			}
		}
		if psStore, ok := s.postScriptStore(); ok {
			if scripts, err := psStore.ListPostScripts(r.Context(), ""); err == nil {
				for _, ps := range scripts {
					phaseLabel := postScriptPhaseLabel(ps.OSKind, ps.Phase)
					if matchQueryTokensWith(query, []string{ps.SHA256}, nil, ps.Name, ps.Description, ps.ScriptType, "."+ps.ScriptType, ps.OSKind, phaseLabel, translate(langEN, phaseLabel)) {
						sub := "." + ps.ScriptType
						if ps.Description != "" {
							sub += " · " + ps.Description
						}
						add(searchResult{
							Kind:  "Пост-скрипт",
							Title: ps.Name,
							Sub:   sub,
							Href:  "/scripts?q=" + url.QueryEscape(ps.Name),
						})
					}
				}
			}
		}
		if osStore := s.osDriverStore(); osStore != nil {
			if packs, err := osStore.ListOSDriverPacks(r.Context()); err == nil {
				for _, pack := range packs {
					fields := append([]string{pack.Title, pack.Slug, pack.Description, pack.Author}, pack.ModelPatterns...)
					if pack.IsCommon {
						fields = append(fields, "_common")
					}
					if matchQueryTokens(query, fields...) {
						title := pack.Title
						if title == "" {
							title = pack.Slug
						}
						sub := pack.Slug
						if len(pack.ModelPatterns) > 0 {
							sub += " · " + strings.Join(pack.ModelPatterns, ", ")
						}
						add(searchResult{
							Kind:  "Драйвер ОС",
							Title: title,
							Sub:   sub,
							Href:  "/drivers?tab=os",
						})
					}
				}
			}
		}
		if packages, err := s.Store.DriverPackages(r.Context()); err == nil {
			for _, pkg := range packages {
				author := authors.Drivers[pkg.SHA256]
				if matchQueryTokensWith(query, []string{pkg.SHA256}, nil, pkg.Title, pkg.Description, author) {
					title := pkg.Title
					if title == "" {
						title = fmt.Sprintf("Пакет %s", shortSHA(pkg.SHA256))
					}
					var subParts []string
					if pkg.Title != "" {
						subParts = append(subParts, shortSHA(pkg.SHA256))
					}
					if pkg.Description != "" {
						subParts = append(subParts, pkg.Description)
					}
					if author != "" {
						subParts = append(subParts, author)
					}
					sub := strings.Join(subParts, " · ")
					if sub == "" {
						sub = pkg.SHA256[:min(12, len(pkg.SHA256))]
					}
					add(searchResult{Kind: "Пакет драйверов", Title: title, Sub: sub, Href: "/drivers"})
				}
			}
		}
		if versions, err := s.Store.MenuVersions(r.Context()); err == nil {
			for _, ver := range versions {
				if matchQueryTokensWith(query, []string{ver.SHA256}, nil, ver.Author, fmt.Sprintf("#%d", ver.ID)) {
					title := fmt.Sprintf("Версия меню #%d", ver.ID)
					if ver.Active {
						title += " (активна)"
					}
					add(searchResult{Kind: "Версия меню", Title: title, Sub: ver.Author + " · " + shortSHA(ver.SHA256), Href: "/menu"})
				}
			}
		}
		if users, err := s.Store.Users(r.Context()); err == nil {
			for _, u := range users {
				if searchMatch(query, u.Username, u.Role) {
					add(searchResult{Kind: "Пользователь", Title: u.Username, Sub: u.Role, Href: "/users"})
				}
			}
		}
		if wimStore, ok := s.windowsWIMStore(); ok {
			lang := normalizeLanguage(info.User.Language)
			if bootImages, err := wimStore.ListWindowsBootImages(r.Context()); err == nil {
				for _, img := range bootImages {
					if searchMatch(query, img.Title, img.Path, wimVersionSummary(img.WIMInfo)) || searchMatchSHA(query, img.SHA256) {
						sub := img.Path
						if sub == "" && img.SourceKind == WIMSourceKindISO {
							sub = translate(lang, "Из ISO")
						}
						if img.SHA256 != "" {
							if sub != "" {
								sub += " · "
							}
							sub += shortSHA(img.SHA256)
						}
						add(searchResult{
							Kind:  "Среда загрузки (boot.wim)",
							Title: img.Title,
							Sub:   sub,
							Href:  "/images?tab=boot&q=" + url.QueryEscape(img.Title),
						})
					}
				}
			}
			if installImages, err := wimStore.ListWindowsInstallImages(r.Context()); err == nil {
				for _, img := range installImages {
					editions := wimEditionsSummary(img.WIMInfo)
					if searchMatch(query, img.Title, img.Path, img.InstallFile, editions, wimVersionSummary(img.WIMInfo)) {
						sub := img.Path
						if editions != "" {
							sub += " · " + editions
						}
						add(searchResult{
							Kind:  "Образ установки (install.wim)",
							Title: img.Title,
							Sub:   sub,
							Href:  "/images?tab=install&q=" + url.QueryEscape(img.Title),
						})
					}
				}
			}
		}
	}
	for _, group := range navigation(info.User.Role, "") {
		for _, item := range group.Items {
			if searchMatch(query, item.Label, translate(langEN, item.Label)) {
				add(searchResult{Kind: "Раздел", Title: item.Label, Sub: group.Title, Href: item.Path})
			}
		}
	}
	if cat, err := s.wikiCatalog(normalizeLanguage(info.User.Language)); err == nil {
		for _, hit := range cat.Search(query, 5) {
			add(searchResult{
				Kind:  "Wiki",
				Title: hit.Article.Title,
				Sub:   hit.Article.SectionTitle,
				Href:  "/wiki/" + hit.Article.Slug,
			})
		}
	}
	return results
}

// searchPage answers the ⌘K box with JSON and, without JavaScript, shows the
// same results as a page.
func (s *Server) searchPage(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("q")
	results := s.searchAll(r, query)
	lang := normalizeLanguage(requestInfo(r).User.Language)
	for i := range results {
		results[i].Kind = translate(lang, results[i].Kind)
		results[i].Title = translate(lang, results[i].Title)
		results[i].Sub = translate(lang, results[i].Sub)
	}
	if r.URL.Query().Get("format") == "json" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if results == nil {
			results = []searchResult{}
		}
		_ = json.NewEncoder(w).Encode(results)
		return
	}
	render(w, "search", pageData{Info: requestInfo(r), Query: query, SearchResults: results})
}

//go:embed search.js
var searchJS []byte

func searchScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(searchJS)
}

// machineSearchResult names a machine by its own name when it has one.
func machineSearchResult(mac, ip, choice string, info MachineInfo) searchResult {
	title, parts := mac, []string{}
	if info.Name != "" {
		title = info.Name
		parts = append(parts, mac)
		if info.OSHostname != "" {
			parts = append(parts, info.OSHostname)
		}
	} else if info.OSHostname != "" {
		title = info.OSHostname
		parts = append(parts, mac)
	}
	if label := machineLabel(&info, mac); label != "" {
		parts = append(parts, label)
	}
	if ip != "" {
		parts = append(parts, ip)
	}
	if choice != "" {
		parts = append(parts, choice)
	}
	href := "/events/machines/by-mac?mac=" + url.QueryEscape(mac)
	if info.ID > 0 {
		href = fmt.Sprintf("/events/machines/%d", info.ID)
	}
	return searchResult{Kind: "Машина", Title: title, Sub: strings.Join(parts, " · "), Href: href}
}
