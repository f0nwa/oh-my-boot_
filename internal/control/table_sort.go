package control

import (
	"net/url"
	"sort"
	"strings"
	"time"
)

// TableColumn represents a sortable table header column.
type TableColumn struct {
	Label  string
	Link   string
	Active bool
	Desc   bool
}

// MakeSortCol generates a TableColumn for a table header with bidirectional toggle.
// - baseURL: the page URL, e.g. "/installations"
// - currentSort: the column currently being sorted
// - currentDir: the current direction ("asc" or "desc")
// - targetCol: the column this header controls
// - label: display text for the column
// - defaultDir: initial sort direction when clicking an inactive column ("asc" or "desc")
// - queryParams: additional query params (q, show, etc.) to preserve
func MakeSortCol(baseURL, currentSort, currentDir, targetCol, label, defaultDir string, queryParams url.Values) TableColumn {
	return MakeSortColWithKeys(baseURL, "sort", "dir", currentSort, currentDir, targetCol, label, defaultDir, queryParams)
}

// MakeSortColWithKeys is like MakeSortCol but allows custom query parameter names
// (e.g. "pkg_sort"/"pkg_dir") when a page contains multiple independent sortable tables.
func MakeSortColWithKeys(baseURL, sortKey, dirKey, currentSort, currentDir, targetCol, label, defaultDir string, queryParams url.Values) TableColumn {
	if defaultDir != "desc" {
		defaultDir = "asc"
	}
	active := currentSort == targetCol
	var desc bool
	var nextDir string

	if active {
		// When active, currentDir determines current state; clicking toggles to opposite
		if currentDir == "desc" {
			desc = true
			nextDir = "asc"
		} else {
			desc = false
			nextDir = "desc"
		}
	} else {
		// When inactive, clicking activates it with defaultDir
		desc = defaultDir == "desc"
		nextDir = defaultDir
	}

	v := url.Values{}
	if queryParams != nil {
		for k, vals := range queryParams {
			if k == sortKey || k == dirKey {
				continue
			}
			for _, val := range vals {
				if val != "" {
					v.Add(k, val)
				}
			}
		}
	}
	v.Set(sortKey, targetCol)
	if nextDir != "" {
		v.Set(dirKey, nextDir)
	}

	link := baseURL
	if encoded := v.Encode(); encoded != "" {
		link += "?" + encoded
	}

	return TableColumn{
		Label:  label,
		Link:   link,
		Active: active,
		Desc:   desc,
	}
}

// compareStrings compares two strings case-insensitively, placing empty values last.
func compareStrings(a, b string, desc bool) int {
	var res int
	switch {
	case a == "" && b == "":
		res = 0
	case a == "":
		res = 1 // empty values placed last
	case b == "":
		res = -1
	default:
		res = strings.Compare(strings.ToLower(a), strings.ToLower(b))
	}
	if desc {
		return -res
	}
	return res
}

// compareInts compares two integers.
func compareInts(a, b int, desc bool) int {
	if desc {
		return b - a
	}
	return a - b
}

// compareInt64s compares two 64-bit integers.
func compareInt64s(a, b int64, desc bool) int {
	if desc {
		if b > a {
			return 1
		} else if b < a {
			return -1
		}
		return 0
	}
	if a > b {
		return 1
	} else if a < b {
		return -1
	}
	return 0
}

// compareTimes compares two timestamps, placing zero timestamps last.
func compareTimes(a, b time.Time, desc bool) int {
	var res int
	switch {
	case a.IsZero() && b.IsZero():
		res = 0
	case a.IsZero():
		res = 1
	case b.IsZero():
		res = -1
	default:
		res = a.Compare(b)
	}
	if desc {
		return -res
	}
	return res
}

// sortUsers orders users by one of the /users table columns.
func sortUsers(users []User, pol PasswordPolicy, now time.Time, sortBy, dir string) {
	if len(users) < 2 {
		return
	}
	desc := dir == "desc"
	if now.IsZero() {
		now = time.Now()
	}

	userTieBreak := func(a, b User) bool {
		if c := compareStrings(a.Username, b.Username, false); c != 0 {
			return c < 0
		}
		return a.ID < b.ID
	}

	sourceRank := func(u User) int {
		switch u.AuthSource {
		case "", AuthSourceLocal:
			return 0
		case AuthSourceLDAP:
			return 1
		case AuthSourceKeycloak:
			return 2
		default:
			return 3
		}
	}

	roleRank := func(role string) int {
		switch role {
		case "admin":
			return 0
		case "operator":
			return 1
		case "observer":
			return 2
		default:
			return 3
		}
	}

	// passwordSortKey returns (tier, subRank) where smaller tier = more urgent on asc.
	passwordSortKey := func(u User) (int, int) {
		if !u.IsLocal() {
			return 5, 0
		}
		st := EvaluatePasswordState(u, pol, now)
		switch {
		case st.Expired:
			return 0, -st.OverdueDays
		case st.MustChange:
			return 1, 0
		case st.ExpiringSoon:
			return 2, st.DaysLeft
		case !st.NeverExpires:
			return 3, st.DaysLeft
		default:
			return 4, 0
		}
	}

	totpRank := func(u User) int {
		if !u.IsLocal() {
			return -1
		}
		if u.TOTPEnabled {
			return 2
		}
		if pol.RequiresTOTP(u) {
			return 1
		}
		return 0
	}

	fsRank := func(mode string) int {
		switch mode {
		case "rw":
			return 2
		case "ro":
			return 1
		default:
			return 0
		}
	}

	switch sortBy {
	case "username":
		sort.SliceStable(users, func(i, j int) bool {
			if c := compareStrings(users[i].Username, users[j].Username, desc); c != 0 {
				return c < 0
			}
			return users[i].ID < users[j].ID
		})
	case "source":
		sort.SliceStable(users, func(i, j int) bool {
			if c := compareInts(sourceRank(users[i]), sourceRank(users[j]), desc); c != 0 {
				return c < 0
			}
			return userTieBreak(users[i], users[j])
		})
	case "role":
		sort.SliceStable(users, func(i, j int) bool {
			if c := compareInts(roleRank(users[i].Role), roleRank(users[j].Role), desc); c != 0 {
				return c < 0
			}
			return userTieBreak(users[i], users[j])
		})
	case "status":
		sort.SliceStable(users, func(i, j int) bool {
			ai, aj := 0, 0
			if users[i].Enabled {
				ai = 1
			}
			if users[j].Enabled {
				aj = 1
			}
			if c := compareInts(ai, aj, desc); c != 0 {
				return c < 0
			}
			return userTieBreak(users[i], users[j])
		})
	case "password":
		sort.SliceStable(users, func(i, j int) bool {
			ti, si := passwordSortKey(users[i])
			tj, sj := passwordSortKey(users[j])
			if c := compareInts(ti, tj, desc); c != 0 {
				return c < 0
			}
			if c := compareInts(si, sj, desc); c != 0 {
				return c < 0
			}
			if c := compareTimes(users[i].PasswordChangedAt, users[j].PasswordChangedAt, desc); c != 0 {
				return c < 0
			}
			return userTieBreak(users[i], users[j])
		})
	case "totp":
		sort.SliceStable(users, func(i, j int) bool {
			if c := compareInts(totpRank(users[i]), totpRank(users[j]), desc); c != 0 {
				return c < 0
			}
			return userTieBreak(users[i], users[j])
		})
	case "fs":
		sort.SliceStable(users, func(i, j int) bool {
			if c := compareInts(fsRank(users[i].FSAccessMode), fsRank(users[j].FSAccessMode), desc); c != 0 {
				return c < 0
			}
			return userTieBreak(users[i], users[j])
		})
	}
}
