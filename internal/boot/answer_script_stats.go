package boot

import (
	"context"
	"strings"
	"time"
)

// AnswerScriptStats holds cumulative application counters for one installation script reference.
type AnswerScriptStats struct {
	Kind          string     `json:"kind"`
	RefKey        string     `json:"ref_key"`
	AppliedCount  int64      `json:"applied_count"`
	LastAppliedAt *time.Time `json:"last_applied_at,omitempty"`
}

// AnswerScriptStatsReader reads cumulative installation script application statistics.
type AnswerScriptStatsReader interface {
	AnswerScriptStats(ctx context.Context) ([]AnswerScriptStats, error)
}

// parseAnswerScriptEventPath extracts (kind, ref_key) from a served answer script HTTP path.
// Only canonical GET asset paths for Windows autounattend.xml, Ubuntu user-data, and
// Linux Preseed/Kickstart/Alterator scripts match.
func parseAnswerScriptEventPath(rawPath string) (kind, refKey string, ok bool) {
	p := rawPath
	if idx := strings.IndexByte(p, '?'); idx >= 0 {
		p = p[:idx]
	}
	if strings.HasPrefix(p, "/assets/windows-answers/") {
		rest := strings.TrimPrefix(p, "/assets/windows-answers/")
		parts := strings.Split(rest, "/")
		if len(parts) == 3 && canonicalPositiveID(parts[0]) && validSHA256(parts[1]) && parts[2] == "omb-answer.xml" {
			return "windows", parts[0], true
		}
		if len(parts) == 2 && canonicalPositiveID(parts[0]) && parts[1] == "omb-answer.xml" {
			return "windows", parts[0], true
		}
		return "", "", false
	}
	if strings.HasPrefix(p, "/assets/ubuntu-autoinstall/") {
		rest := strings.TrimPrefix(p, "/assets/ubuntu-autoinstall/")
		parts := strings.Split(rest, "/")
		// /assets/ubuntu-autoinstall/<inst_id>/<sha>/user-data
		if len(parts) == 3 && canonicalPositiveID(parts[0]) && validSHA256(parts[1]) && parts[2] == "user-data" {
			return "ubuntu", "inst:" + parts[0] + ":" + parts[1], true
		}
		// /assets/ubuntu-autoinstall/<inst_id>/<sha>/mac/<12hex>/user-data
		if len(parts) == 5 && canonicalPositiveID(parts[0]) && validSHA256(parts[1]) && parts[2] == "mac" && parts[4] == "user-data" {
			if _, macOK := NormalizeMAC(parts[3]); macOK {
				return "ubuntu", "inst:" + parts[0] + ":" + parts[1], true
			}
		}
		return "", "", false
	}
	if strings.HasPrefix(p, "/boot/linux/") {
		rest := strings.TrimPrefix(p, "/boot/linux/")
		parts := strings.Split(rest, "/")
		// /boot/linux/<inst_id>/<sha>/mac/<12hex>/<preseed.cfg|ks.cfg|autoinstall.scm>
		if len(parts) == 5 && canonicalPositiveID(parts[0]) && validSHA256(parts[1]) && parts[2] == "mac" &&
			(parts[4] == "preseed.cfg" || parts[4] == "ks.cfg" || parts[4] == "autoinstall.scm") {
			if _, macOK := NormalizeMAC(parts[3]); macOK {
				return "linux", "inst:" + parts[0] + ":" + parts[1], true
			}
		}
		return "", "", false
	}
	return "", "", false
}

func (s PostgresStore) recordAnswerScriptEventStats(ctx context.Context, event Event) {
	if s.Pool == nil || event.Kind != "asset" {
		return
	}
	if event.Status != 200 || event.Size <= 0 {
		return
	}
	kind, refKey, ok := parseAnswerScriptEventPath(event.Path)
	if !ok {
		return
	}
	at := event.At.UTC()
	if at.IsZero() {
		at = time.Now().UTC()
	}
	_, _ = s.Pool.Exec(ctx,
		`INSERT INTO answer_script_stats (kind, ref_key, applied_count, last_applied_at)
		 VALUES ($1, $2, 1, $3)
		 ON CONFLICT (kind, ref_key) DO UPDATE SET
		     applied_count = answer_script_stats.applied_count + 1,
		     last_applied_at = GREATEST(COALESCE(answer_script_stats.last_applied_at, $3), $3)`,
		kind, refKey, at,
	)
}

// AnswerScriptStats returns cumulative application counters for all recorded answer scripts.
func (s PostgresStore) AnswerScriptStats(ctx context.Context) ([]AnswerScriptStats, error) {
	if s.Pool == nil {
		return nil, nil
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT kind, ref_key, applied_count, last_applied_at
		 FROM answer_script_stats
		 ORDER BY kind, ref_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AnswerScriptStats
	for rows.Next() {
		var st AnswerScriptStats
		if err := rows.Scan(&st.Kind, &st.RefKey, &st.AppliedCount, &st.LastAppliedAt); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}
