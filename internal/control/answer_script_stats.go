package control

import (
	"context"
	"strconv"
	"strings"
	"time"

	"omb/internal/boot"
)

type answerScriptStat struct {
	AppliedCount  int64
	LastAppliedAt *time.Time
}

type scriptRevisionHashReader interface {
	ScriptRevisionHashes(ctx context.Context) (ubuntu map[string]int64, linux map[string]int64, err error)
}

func (s Store) ScriptRevisionHashes(ctx context.Context) (map[string]int64, map[string]int64, error) {
	if s.Pool == nil {
		return nil, nil, nil
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT DISTINCT entity_kind, sha256, entity_id
		 FROM script_revisions
		 WHERE entity_kind IN ('ubuntu_autoinstall', 'linux_answer') AND sha256 <> ''`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	ubuntu := map[string]int64{}
	linux := map[string]int64{}
	for rows.Next() {
		var kind, sha string
		var entityID int64
		if err := rows.Scan(&kind, &sha, &entityID); err != nil {
			return nil, nil, err
		}
		if kind == "ubuntu_autoinstall" {
			ubuntu[sha] = entityID
		} else if kind == "linux_answer" {
			linux[sha] = entityID
		}
	}
	return ubuntu, linux, rows.Err()
}

func mergeAnswerStat(dst map[int64]answerScriptStat, id int64, count int64, last *time.Time) {
	if id <= 0 || count <= 0 {
		return
	}
	cur := dst[id]
	cur.AppliedCount += count
	if last != nil && !last.IsZero() {
		t := last.UTC()
		if cur.LastAppliedAt == nil || t.After(*cur.LastAppliedAt) {
			cur.LastAppliedAt = &t
		}
	}
	dst[id] = cur
}

func resolveAnswerScriptStats(
	raw []boot.AnswerScriptStats,
	installations []Installation,
	ubuntuFiles []UbuntuAutoinstallSummary,
	linuxAnswers []LinuxAnswerRecord,
	ubuntuRevHashes map[string]int64,
	linuxRevHashes map[string]int64,
) (win, ubuntu, linux map[int64]answerScriptStat) {
	win = map[int64]answerScriptStat{}
	ubuntu = map[int64]answerScriptStat{}
	linux = map[int64]answerScriptStat{}
	if len(raw) == 0 {
		return win, ubuntu, linux
	}

	ubuntuBySHA := make(map[string]int64, len(ubuntuFiles)+len(ubuntuRevHashes))
	for sha, id := range ubuntuRevHashes {
		ubuntuBySHA[sha] = id
	}
	for _, f := range ubuntuFiles {
		if f.SHA256 != "" && f.ID > 0 {
			ubuntuBySHA[f.SHA256] = f.ID
		}
	}

	linuxBySHA := make(map[string]int64, len(linuxAnswers)+len(linuxRevHashes))
	for sha, id := range linuxRevHashes {
		linuxBySHA[sha] = id
	}
	for _, la := range linuxAnswers {
		if la.SHA256 != "" && la.ID > 0 {
			linuxBySHA[la.SHA256] = la.ID
		}
	}

	ubuntuByInst := make(map[int64]int64, len(installations))
	linuxByInst := make(map[int64]int64, len(installations))
	for _, inst := range installations {
		if inst.AutoinstallID > 0 {
			ubuntuByInst[inst.ID] = inst.AutoinstallID
		}
		if inst.LinuxAnswerID > 0 {
			linuxByInst[inst.ID] = inst.LinuxAnswerID
		}
	}

	resolveComposite := func(refKey string, bySHA map[string]int64, byInst map[int64]int64) int64 {
		if id, err := strconv.ParseInt(refKey, 10, 64); err == nil && id > 0 {
			return id
		}
		if rest, ok := strings.CutPrefix(refKey, "inst:"); ok {
			parts := strings.SplitN(rest, ":", 2)
			if len(parts) == 2 && parts[1] != "" {
				if id := bySHA[parts[1]]; id > 0 {
					return id
				}
			}
			if len(parts) >= 1 {
				if instID, err := strconv.ParseInt(parts[0], 10, 64); err == nil && instID > 0 {
					if id := byInst[instID]; id > 0 {
						return id
					}
				}
			}
		}
		return 0
	}

	for _, item := range raw {
		if item.AppliedCount <= 0 {
			continue
		}
		switch item.Kind {
		case "windows":
			if id, err := strconv.ParseInt(item.RefKey, 10, 64); err == nil && id > 0 {
				mergeAnswerStat(win, id, item.AppliedCount, item.LastAppliedAt)
			}
		case "ubuntu":
			if id := resolveComposite(item.RefKey, ubuntuBySHA, ubuntuByInst); id > 0 {
				mergeAnswerStat(ubuntu, id, item.AppliedCount, item.LastAppliedAt)
			}
		case "linux":
			if id := resolveComposite(item.RefKey, linuxBySHA, linuxByInst); id > 0 {
				mergeAnswerStat(linux, id, item.AppliedCount, item.LastAppliedAt)
			}
		}
	}
	return win, ubuntu, linux
}

func (s *Server) loadAnswerScriptStats(ctx context.Context, data *pageData) {
	var raw []boot.AnswerScriptStats
	if s.AnswerScriptStats != nil {
		if items, err := s.AnswerScriptStats.AnswerScriptStats(ctx); err == nil {
			raw = items
		}
	} else if s.Boot != nil {
		if items, err := s.Boot.AnswerScriptStats(ctx); err == nil {
			raw = items
		}
	}
	if len(raw) == 0 {
		data.WindowsApplied = map[int64]answerScriptStat{}
		data.UbuntuApplied = map[int64]answerScriptStat{}
		data.LinuxApplied = map[int64]answerScriptStat{}
		return
	}
	var installations []Installation
	if s.Store != nil {
		if list, err := s.Store.Installations(ctx); err == nil {
			installations = list
		}
	}
	var ubuntuRevHashes, linuxRevHashes map[string]int64
	if revReader, ok := s.Store.(scriptRevisionHashReader); ok {
		if u, l, err := revReader.ScriptRevisionHashes(ctx); err == nil {
			ubuntuRevHashes, linuxRevHashes = u, l
		}
	}
	data.WindowsApplied, data.UbuntuApplied, data.LinuxApplied = resolveAnswerScriptStats(
		raw,
		installations,
		data.UbuntuAutoinstalls,
		data.LinuxAnswers,
		ubuntuRevHashes,
		linuxRevHashes,
	)
}
