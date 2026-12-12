package control

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"omb/internal/agent"
	"omb/internal/autoinstall"

	"github.com/jackc/pgx/v5"
)

type windowsAnswerRevMeta struct {
	WipesDisk *bool `json:"wipes_disk,omitempty"`
}

type ubuntuAutoinstallRevMeta struct {
	SourceKind          string             `json:"source_kind,omitempty"`
	DiskMode            string             `json:"disk_mode,omitempty"`
	DiskSerial          string             `json:"disk_serial,omitempty"`
	Values              autoinstall.Values `json:"values,omitempty"`
	PostScriptID        int64              `json:"post_script_id,omitempty"`
	PostScriptSyncedSHA string             `json:"post_script_synced_sha,omitempty"`
}

type postScriptRevMeta struct {
	OSKind     string `json:"os_kind,omitempty"`
	ScriptType string `json:"script_type,omitempty"`
	Phase      string `json:"phase,omitempty"`
}

func marshalRevMeta(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return raw
}

func strPtr(s string) *string { return &s }

func (s *Server) readWindowsAnswerXML(ctx context.Context, variant WindowsAnswerVariant) ([]byte, bool) {
	reader, ok := s.WindowsAnswers.(WindowsAnswerReader)
	if !ok || variant.ID <= 0 || variant.SHA256 == "" {
		return nil, false
	}
	raw, err := reader.WindowsAnswerXML(ctx, agent.WindowsAnswerCheck{ID: variant.ID, SHA256: variant.SHA256})
	if err != nil {
		return nil, false
	}
	return raw, true
}

func (s *Server) ensureWindowsAnswerBaseline(ctx context.Context, prev WindowsAnswerVariant, prevXML []byte) {
	rs, ok := s.scriptRevisionStore()
	if !ok || prev.ID <= 0 {
		return
	}
	if _, err := rs.LatestScriptRevision(ctx, ScriptEntityWindows, prev.ID); err == nil {
		return
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if len(prevXML) == 0 {
		prevXML, _ = s.readWindowsAnswerXML(ctx, prev)
	}
	if len(prevXML) == 0 {
		return
	}
	_, _ = rs.RecordScriptRevision(ctx, ScriptRevision{
		EntityKind:  ScriptEntityWindows,
		EntityID:    prev.ID,
		ChangedAt:   prev.CreatedAt,
		Kind:        ScriptRevCreated,
		Title:       prev.Title,
		Description: prev.Description,
		Meta:        marshalRevMeta(windowsAnswerRevMeta{WipesDisk: prev.WipesDisk}),
		Content:     strPtr(string(prevXML)),
		SHA256:      prev.SHA256,
	})
}

func (s *Server) recordWindowsAnswerRevision(ctx context.Context, actor User, variant WindowsAnswerVariant, xmlData []byte, kind, note string, restoredFrom, syncBatchID int64) {
	rs, ok := s.scriptRevisionStore()
	if !ok || variant.ID <= 0 {
		return
	}
	var content *string
	if kind != ScriptRevMetadata {
		c := string(xmlData)
		content = &c
	}
	if latest, err := rs.LatestScriptRevision(ctx, ScriptEntityWindows, variant.ID); err == nil {
		sameContent := latest.SHA256 == variant.SHA256
		sameMeta := latest.Title == variant.Title && latest.Description == variant.Description
		if sameContent && sameMeta && kind != ScriptRevRestored && kind != ScriptRevSynced {
			return
		}
		if sameContent && kind == ScriptRevEdited {
			kind = ScriptRevMetadata
			content = nil
		}
	}
	_, _ = rs.RecordScriptRevision(ctx, ScriptRevision{
		EntityKind:          ScriptEntityWindows,
		EntityID:            variant.ID,
		ActorID:             actor.ID,
		ActorName:           actor.Username,
		Kind:                kind,
		RestoredFromVersion: restoredFrom,
		SyncBatchID:         syncBatchID,
		Note:                note,
		Title:               variant.Title,
		Description:         variant.Description,
		Meta:                marshalRevMeta(windowsAnswerRevMeta{WipesDisk: variant.WipesDisk}),
		Content:             content,
		SHA256:              variant.SHA256,
	})
}

func (s *Server) ensureUbuntuAutoinstallBaseline(ctx context.Context, prev UbuntuAutoinstallFile) {
	rs, ok := s.scriptRevisionStore()
	if !ok || prev.ID <= 0 {
		return
	}
	if _, err := rs.LatestScriptRevision(ctx, ScriptEntityUbuntu, prev.ID); err == nil {
		return
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return
	}
	var psID int64
	var psSHA string
	if psStore, ok := s.postScriptStore(); ok {
		if links, err := psStore.ListAnswerPostScriptLinks(ctx, "ubuntu", prev.ID); err == nil && len(links) > 0 {
			psID = links[0].PostScriptID
			psSHA = links[0].SyncedSHA256
		}
	}
	vals := prev.Values
	_, _ = rs.RecordScriptRevision(ctx, ScriptRevision{
		EntityKind:  ScriptEntityUbuntu,
		EntityID:    prev.ID,
		ChangedAt:   prev.CreatedAt,
		Kind:        ScriptRevCreated,
		Title:       prev.Title,
		Description: prev.Description,
		Meta: marshalRevMeta(ubuntuAutoinstallRevMeta{
			SourceKind:          prev.SourceKind,
			DiskMode:            prev.DiskMode,
			DiskSerial:          prev.DiskSerial,
			Values:              vals,
			PostScriptID:        psID,
			PostScriptSyncedSHA: psSHA,
		}),
		Content: strPtr(string(prev.UserData)),
		SHA256:  prev.SHA256,
	})
}

func (s *Server) recordUbuntuAutoinstallRevision(ctx context.Context, actor User, file UbuntuAutoinstallFile, psID int64, psSyncedSHA, kind, note string, restoredFrom, syncBatchID int64) {
	rs, ok := s.scriptRevisionStore()
	if !ok || file.ID <= 0 {
		return
	}
	var content *string
	if kind != ScriptRevMetadata {
		c := string(file.UserData)
		content = &c
	}
	if latest, err := rs.LatestScriptRevision(ctx, ScriptEntityUbuntu, file.ID); err == nil {
		sameContent := latest.SHA256 == file.SHA256
		sameMeta := latest.Title == file.Title && latest.Description == file.Description
		if sameContent && sameMeta && kind != ScriptRevRestored && kind != ScriptRevSynced {
			return
		}
		if sameContent && kind == ScriptRevEdited {
			kind = ScriptRevMetadata
			content = nil
		}
	}
	vals := file.Values
	_, _ = rs.RecordScriptRevision(ctx, ScriptRevision{
		EntityKind:          ScriptEntityUbuntu,
		EntityID:            file.ID,
		ActorID:             actor.ID,
		ActorName:           actor.Username,
		Kind:                kind,
		RestoredFromVersion: restoredFrom,
		SyncBatchID:         syncBatchID,
		Note:                note,
		Title:               file.Title,
		Description:         file.Description,
		Meta: marshalRevMeta(ubuntuAutoinstallRevMeta{
			SourceKind:          file.SourceKind,
			DiskMode:            file.DiskMode,
			DiskSerial:          file.DiskSerial,
			Values:              vals,
			PostScriptID:        psID,
			PostScriptSyncedSHA: psSyncedSHA,
		}),
		Content: content,
		SHA256:  file.SHA256,
	})
}

func (s *Server) ensurePostScriptBaseline(ctx context.Context, prev PostScript) {
	rs, ok := s.scriptRevisionStore()
	if !ok || prev.ID <= 0 {
		return
	}
	if _, err := rs.LatestScriptRevision(ctx, ScriptEntityPostScript, prev.ID); err == nil {
		return
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return
	}
	_, _ = rs.RecordScriptRevision(ctx, ScriptRevision{
		EntityKind:  ScriptEntityPostScript,
		EntityID:    prev.ID,
		ChangedAt:   prev.CreatedAt,
		ActorID:     prev.CreatedBy,
		Kind:        ScriptRevCreated,
		Title:       prev.Name,
		Description: prev.Description,
		Meta: marshalRevMeta(postScriptRevMeta{
			OSKind:     prev.OSKind,
			ScriptType: prev.ScriptType,
			Phase:      prev.Phase,
		}),
		Content: strPtr(prev.Content),
		SHA256:  prev.SHA256,
	})
}

func (s *Server) recordPostScriptRevision(ctx context.Context, actor User, ps PostScript, kind, note string, restoredFrom int64) {
	rs, ok := s.scriptRevisionStore()
	if !ok || ps.ID <= 0 {
		return
	}
	var content *string
	if kind != ScriptRevMetadata {
		c := ps.Content
		content = &c
	}
	if latest, err := rs.LatestScriptRevision(ctx, ScriptEntityPostScript, ps.ID); err == nil {
		var prevMeta postScriptRevMeta
		_ = json.Unmarshal(latest.Meta, &prevMeta)
		sameExec := latest.SHA256 == ps.SHA256 &&
			strings.EqualFold(prevMeta.ScriptType, ps.ScriptType) &&
			prevMeta.Phase == ps.Phase &&
			prevMeta.OSKind == ps.OSKind
		sameTitle := latest.Title == ps.Name && latest.Description == ps.Description
		if sameExec && sameTitle && kind != ScriptRevRestored {
			return
		}
		if sameExec && kind == ScriptRevEdited {
			kind = ScriptRevMetadata
			content = nil
		}
	}
	_, _ = rs.RecordScriptRevision(ctx, ScriptRevision{
		EntityKind:          ScriptEntityPostScript,
		EntityID:            ps.ID,
		ActorID:             actor.ID,
		ActorName:           actor.Username,
		Kind:                kind,
		RestoredFromVersion: restoredFrom,
		Note:                note,
		Title:               ps.Name,
		Description:         ps.Description,
		Meta: marshalRevMeta(postScriptRevMeta{
			OSKind:     ps.OSKind,
			ScriptType: ps.ScriptType,
			Phase:      ps.Phase,
		}),
		Content: content,
		SHA256:  ps.SHA256,
	})
}
