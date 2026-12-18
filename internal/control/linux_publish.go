package control

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"omb/internal/agent"
	"omb/internal/boot"
)

func menuBaseHostPort(base string) string {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Host
}

type linuxSourceStore interface {
	LinuxSources(context.Context) ([]LinuxSourceRecord, error)
	LinuxSourceByID(context.Context, int64) (LinuxSourceRecord, error)
	SetLinuxSourceState(context.Context, int64, string, string) error
}

func (s *Server) linuxSourceStore() (linuxSourceStore, bool) {
	if s == nil || s.Store == nil {
		return nil, false
	}
	st, ok := s.Store.(linuxSourceStore)
	return st, ok
}

func (s *Server) prepareLinuxSourceRecord(ctx context.Context, src LinuxSourceRecord) error {
	if s.Agent == nil || s.Images == nil {
		return fmt.Errorf("Службы подготовки Linux ISO недоступны")
	}
	catalog, err := s.Images.Catalog(ctx)
	if err != nil {
		return fmt.Errorf("Каталог ISO недоступен")
	}
	selected, err := SelectWindowsISO(catalog, src.StorageID, src.Path, "Linux ISO", "")
	if err != nil {
		if st, ok := s.linuxSourceStore(); ok {
			_ = st.SetLinuxSourceState(ctx, src.ID, "error", "Исходный ISO недоступен")
		}
		return fmt.Errorf("Исходный Linux ISO недоступен: %s", src.Path)
	}
	req := agent.LinuxISOPrepareRequest{
		WindowsISORequest: agent.WindowsISORequest{
			ID:           src.ID,
			StorageRoot:  selected.StorageRoot,
			RelativePath: selected.Path,
			Size:         selected.Size,
			Modified:     selected.Modified,
		},
		SHA256: src.ISOSha256,
		Family: src.Family,
		Meta:   src.Meta,
	}
	if err := s.Agent.PrepareLinuxISO(ctx, req); err != nil {
		if st, ok := s.linuxSourceStore(); ok {
			_ = st.SetLinuxSourceState(ctx, src.ID, "error", err.Error())
		}
		return fmt.Errorf("Подготовка Linux ISO %s: %w", src.Path, err)
	}
	if st, ok := s.linuxSourceStore(); ok {
		_ = st.SetLinuxSourceState(ctx, src.ID, "ready", "")
	}
	return nil
}

func (s *Server) prepareLinuxDownload(ctx context.Context, source BootProfile, item Installation) error {
	st, ok := s.linuxSourceStore()
	if !ok {
		return fmt.Errorf("Хранилище источников Linux недоступно")
	}
	src, err := st.LinuxSourceByID(ctx, source.LinuxSourceID)
	if err != nil {
		return fmt.Errorf("Источник Linux ISO не найден")
	}
	if err := s.prepareLinuxSourceRecord(ctx, src); err != nil {
		return err
	}
	if item.LinuxRepoMode == "iso" && item.LinuxRepoSourceID > 0 {
		repoSrc, err := st.LinuxSourceByID(ctx, item.LinuxRepoSourceID)
		if err != nil {
			return fmt.Errorf("Локальный ISO репозитория Linux не найден")
		}
		if err := s.prepareLinuxSourceRecord(ctx, repoSrc); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) stageMenuLinux(ctx context.Context, entries []menuProfile) error {
	var linuxEntries []menuProfile
	for _, entry := range entries {
		if entry.kind == BootProfileLinuxISO && entry.linuxSourceID > 0 {
			linuxEntries = append(linuxEntries, entry)
		}
	}
	if len(linuxEntries) == 0 {
		return nil
	}
	if s.Boot == nil {
		return fmt.Errorf("Boot unavailable for Linux ISO")
	}
	lsStore, hasLS := s.linuxSourceStore()
	laStore, hasLA := s.linuxAnswerStore()

	sourcesByID := map[int64]LinuxSourceRecord{}
	if hasLS {
		if list, err := lsStore.LinuxSources(ctx); err == nil {
			for _, src := range list {
				sourcesByID[src.ID] = src
			}
		}
	}
	answersByID := map[int64]LinuxAnswerRecord{}
	if hasLA {
		if list, err := laStore.ListLinuxAnswers(ctx); err == nil {
			for _, a := range list {
				answersByID[a.ID] = a
			}
		}
	}

	var cert *SecureBootCert
	certLoaded := false
	prepared := map[int64]bool{}
	stagedShim := map[int64]bool{}
	configs := make(map[int64]boot.LinuxInstallationConfig, len(linuxEntries))

	for _, entry := range linuxEntries {
		src, ok := sourcesByID[entry.linuxSourceID]
		if !ok {
			return fmt.Errorf("Linux source %d not found", entry.linuxSourceID)
		}
		if !prepared[src.ID] && s.Agent != nil && s.Images != nil {
			if err := s.prepareLinuxSourceRecord(ctx, src); err != nil {
				return err
			}
			prepared[src.ID] = true
		}
		var repoSrc LinuxSourceRecord
		hasRepo := false
		if entry.linuxRepoMode == "iso" && entry.linuxRepoSourceID > 0 {
			if rs, ok := sourcesByID[entry.linuxRepoSourceID]; ok {
				repoSrc = rs
				hasRepo = true
				if !prepared[rs.ID] && s.Agent != nil && s.Images != nil {
					if err := s.prepareLinuxSourceRecord(ctx, rs); err != nil {
						return err
					}
					prepared[rs.ID] = true
				}
			}
		}

		// Sign bootx64.efi if present on mini.iso or fallback repo ISO.
		if !stagedShim[src.ID] && s.Agent != nil {
			rawShim, err := s.Agent.ReadLinuxShim(ctx, src.ID, src.ISOSha256)
			if err != nil && hasRepo {
				rawShim, err = s.Agent.ReadLinuxShim(ctx, repoSrc.ID, repoSrc.ISOSha256)
			}
			if err == nil && len(rawShim) >= 1024 {
				if !certLoaded {
					cert, err = s.activeSecureBootCertForSign(ctx)
					if err != nil {
						return err
					}
					certLoaded = true
				}
				shimToStage, _, err := PrepareLinuxShimForPublish(rawShim, cert, s.Secrets)
				if err != nil {
					return err
				}
				if _, err := s.Boot.StageLinuxShim(ctx, src.ID, src.ISOSha256, shimToStage); err != nil {
					return fmt.Errorf("stage Linux shim for %s: %w", entry.id, err)
				}
				stagedShim[src.ID] = true
			}
		}

		cfg := boot.LinuxInstallationConfig{
			InstallationID: entry.linuxInstallID,
			Title:          entry.title,
			Family:         entry.linuxFamily,
			RepoMode:       entry.linuxRepoMode,
			RepoSourceID:   entry.linuxRepoSourceID,
			RepoSourceSHA:  entry.linuxRepoSHA256,
			MirrorURL:      entry.linuxMirrorURL,
			AnswerSHA256:   entry.linuxAnswerSHA256,
		}
		if IsLinuxSelfHostedRepoFamily(entry.linuxFamily) && entry.linuxRepoMode == "iso" {
			cfg.RepoSourceID = entry.linuxSourceID
			cfg.RepoSourceSHA = entry.linuxSourceSHA256
		}
		if entry.linuxAnswerID > 0 {
			if ans, ok := answersByID[entry.linuxAnswerID]; ok {
				cfg.PreseedContent = ans.Content
				cfg.AnswerSHA256 = ans.SHA256
			}
		}
		configs[entry.linuxInstallID] = cfg
	}

	return s.Boot.SyncLinuxInstallations(ctx, configs)
}
