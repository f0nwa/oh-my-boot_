package control

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"omb/internal/agent"
)

type ubuntuSourceCreator interface {
	CreateUbuntuSource(context.Context, int64, string, string, string) (BootProfile, error)
	SetUbuntuSourceState(context.Context, int64, string, string) error
}

type memtestSourceCreator interface {
	CreateMemtestSource(context.Context, int64, string, string, string, string, []byte) (BootProfile, error)
}

type linuxSourceCreator interface {
	CreateLinuxSource(context.Context, int64, string, string, string, string, string, string, string, string, string, agent.LinuxSourceMeta) (BootProfile, error)
	SetLinuxSourceState(context.Context, int64, string, string) error
}

// Browsers submit catalog identities; only Agent determines the content type.
func (s *Server) inspectISO(w http.ResponseWriter, r *http.Request) {
	store, ok := s.Store.(imageInspectionStore)
	detector, canInspect := s.UbuntuISO.(interface {
		InspectISO(context.Context, agent.WindowsISORequest) (agent.ISOInspection, error)
	})
	if !ok || !canInspect || s.Images == nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Проверка ISO недоступна")
		return
	}
	storageID, err := strconv.ParseInt(r.FormValue("storage_id"), 10, 64)
	if err != nil || storageID <= 0 {
		writeFormOperationError(w, r, http.StatusBadRequest, "Выберите исходный ISO")
		return
	}
	if _, _, locked := s.loadMaintenanceLookup(r.Context()).ImageLock(storageID, strings.TrimSpace(r.FormValue("path"))); locked {
		writeFormOperationError(w, r, http.StatusConflict, "Хранилище или образ в режиме обслуживания")
		return
	}
	catalog, err := s.Images.Catalog(r.Context())
	if err != nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Каталог ISO недоступен")
		return
	}
	selected, err := SelectWindowsISO(catalog, storageID, r.FormValue("path"), "ISO", "")
	if err != nil {
		writeFormOperationError(w, r, http.StatusBadRequest, "Исходный ISO недоступен")
		return
	}
	storageName := ""
	for _, st := range catalog.Storages {
		if st.ID == storageID {
			storageName = st.Name
			break
		}
	}

	inspectOnly := r.FormValue("mode") == "inspect"
	actor := requestInfo(r).User

	// Fast path for "Create installation" when the ISO is already inspected and current.
	if !inspectOnly {
		if records, recErr := s.imageInspections(r.Context()); recErr == nil {
			if rec, ok := currentImageInspection(catalog, records, storageID, selected.Path); ok {
				switch rec.Kind {
				case "windows", "strelec", "custom_winpe":
					target := "/installations/new?" + url.Values{"storage_id": {strconv.FormatInt(storageID, 10)}, "path": {selected.Path}}.Encode()
					if acceptsJSON(r) {
						w.Header().Set("Content-Type", "application/json; charset=utf-8")
						_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "redirect": target})
						return
					}
					http.Redirect(w, r, target, http.StatusSeeOther)
					return
				case "ubuntu":
					if bootProfiles, bpErr := s.Store.BootProfiles(r.Context()); bpErr == nil {
						for _, profile := range bootProfiles {
							if profile.Kind == BootProfileUbuntuISO && profile.UbuntuStorageID == storageID && profile.UbuntuPath == selected.Path && (profile.UbuntuState == "verified" || profile.UbuntuState == "ready") {
								target := "/installations/new?" + url.Values{"boot_profile_id": {strconv.FormatInt(profile.ID, 10)}}.Encode()
								if acceptsJSON(r) {
									w.Header().Set("Content-Type", "application/json; charset=utf-8")
									_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "redirect": target})
									return
								}
								http.Redirect(w, r, target, http.StatusSeeOther)
								return
							}
						}
					}
				case "memtest":
					if bootProfiles, bpErr := s.Store.BootProfiles(r.Context()); bpErr == nil {
						for _, profile := range bootProfiles {
							if profile.Kind == BootProfileMemtestISO && profile.MemtestStorageID == storageID && profile.MemtestPath == selected.Path && profile.MemtestState == "ready" {
								target := "/installations/new?" + url.Values{"boot_profile_id": {strconv.FormatInt(profile.ID, 10)}}.Encode()
								if acceptsJSON(r) {
									w.Header().Set("Content-Type", "application/json; charset=utf-8")
									_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "redirect": target})
									return
								}
								http.Redirect(w, r, target, http.StatusSeeOther)
								return
							}
						}
					}
				case "linux":
					if bootProfiles, bpErr := s.Store.BootProfiles(r.Context()); bpErr == nil {
						for _, profile := range bootProfiles {
							if profile.Kind == BootProfileLinuxISO && profile.LinuxStorageID == storageID && profile.LinuxPath == selected.Path && IsLinuxBootableFamily(profile.LinuxFamily) && (profile.LinuxState == "verified" || profile.LinuxState == "ready") {
								target := "/installations/new?" + url.Values{"boot_profile_id": {strconv.FormatInt(profile.ID, 10)}}.Encode()
								if acceptsJSON(r) {
									w.Header().Set("Content-Type", "application/json; charset=utf-8")
									_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "redirect": target})
									return
								}
								http.Redirect(w, r, target, http.StatusSeeOther)
								return
							}
						}
					}
				}
			}
		}
	}

	jobReq := ImageInspectJob{
		Kind:        "iso",
		StorageID:   storageID,
		StorageName: storageName,
		Path:        selected.Path,
		Title:       path.Base(selected.Path),
		Author:      actor.Username,
	}
	job, added := s.imageInspectManager().Enqueue(jobReq, func(ctx context.Context) (ImageInspectResult, error) {
		result, probeErr := detector.InspectISO(ctx, agent.WindowsISORequest{
			ID:           storageID,
			StorageRoot:  selected.StorageRoot,
			RelativePath: selected.Path,
			Size:         selected.Size,
			Modified:     selected.Modified,
		})
		kind := result.Kind
		if probeErr != nil ||
			(kind != "windows" && kind != "strelec" && kind != "custom_winpe" && kind != "ubuntu" && kind != "memtest" && kind != "linux" && kind != "unsupported") ||
			(kind == "ubuntu" && (!ubuntuSourceDigest.MatchString(result.Ubuntu.SHA256) || len(result.Ubuntu.Sources) == 0)) ||
			(kind == "memtest" && (!ubuntuSourceDigest.MatchString(result.Memtest.SHA256) || len(result.Memtest.Binary) < 32<<10)) ||
			(kind == "linux" && (!ubuntuSourceDigest.MatchString(result.Linux.SHA256) || !IsSupportedLinuxFamily(result.Linux.Family))) {
			kind = "error"
		}
		persistCtx, persistCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer persistCancel()
		if err := store.SetImageInspection(persistCtx, inspectionRecordFromResult(selected, kind, result)); err != nil {
			log.Printf("iso inspect: save image inspection failed (storage=%d path=%q kind=%q): %v", storageID, selected.Path, kind, err)
			return ImageInspectResult{}, fmt.Errorf("Не удалось сохранить результат проверки ISO")
		}
		switch kind {
		case "error":
			msg := "Не удалось определить поддерживаемый образ. Проверьте ISO и доступность хранилища."
			s.recordSystemEvent(persistCtx, SystemEvent{
				Severity:  "error",
				Category:  "task",
				SourceKey: fmt.Sprintf("inspect:iso:%d:%s", storageID, selected.Path),
				Title:     fmt.Sprintf("Ошибка проверки ISO «%s»", path.Base(selected.Path)),
				Detail:    msg,
				Link:      "/images",
			})
			return ImageInspectResult{}, fmt.Errorf("%s", msg)
		case "unsupported":
			s.resolveSystemEventsByKey(persistCtx, fmt.Sprintf("inspect:iso:%d:%s", storageID, selected.Path))
			_ = s.Store.Audit(persistCtx, actor.ID, "iso.inspect", "ok", fmt.Sprintf("storage=%d path=%s kind=unsupported", storageID, selected.Path))
			return ImageInspectResult{
				ResultKind: "unsupported",
				Summary:    "Поддерживаемая структура ISO не найдена",
			}, nil
		case "windows", "strelec", "custom_winpe":
			s.resolveSystemEventsByKey(persistCtx, fmt.Sprintf("inspect:iso:%d:%s", storageID, selected.Path))
			_ = s.Store.Audit(persistCtx, actor.ID, "iso.inspect", "ok", fmt.Sprintf("storage=%d path=%s kind=%s", storageID, selected.Path, kind))
			summary := "Windows ISO"
			switch kind {
			case "strelec":
				summary = "WinPE Strelec"
			case "custom_winpe":
				summary = "WinPE · как есть"
			}
			target := "/installations/new?" + url.Values{"storage_id": {strconv.FormatInt(storageID, 10)}, "path": {selected.Path}}.Encode()
			return ImageInspectResult{
				ResultKind: kind,
				ResultURL:  target,
				Summary:    summary,
			}, nil
		case "memtest":
			target := ""
			title := memtestDefaultTitle(result.Version)
			if writer, canMemtest := s.Store.(memtestSourceCreator); canMemtest {
				profile, err := writer.CreateMemtestSource(persistCtx, storageID, selected.Path, result.Memtest.SHA256, result.Version, title, result.Memtest.Binary)
				if err != nil {
					log.Printf("iso inspect: save memtest source failed (storage=%d path=%q): %v", storageID, selected.Path, err)
					return ImageInspectResult{}, fmt.Errorf("Не удалось сохранить источник ISO")
				}
				_ = s.Store.Audit(persistCtx, actor.ID, "memtest-source.inspect", "ok", fmt.Sprintf("id=%d", profile.MemtestSourceID))
				target = "/installations/new?" + url.Values{"boot_profile_id": {strconv.FormatInt(profile.ID, 10)}}.Encode()
			} else {
				_ = s.Store.Audit(persistCtx, actor.ID, "iso.inspect", "ok", fmt.Sprintf("storage=%d path=%s kind=memtest", storageID, selected.Path))
			}
			s.resolveSystemEventsByKey(persistCtx, fmt.Sprintf("inspect:iso:%d:%s", storageID, selected.Path))
			return ImageInspectResult{
				ResultKind: "memtest",
				ResultURL:  target,
				Summary:    title,
			}, nil
		case "linux":
			target := ""
			title := linuxSourceDisplayTitle(result.Linux.Distro, result.Linux.Version, result.Linux.Codename, result.Linux.Edition)
			if writer, canLinux := s.Store.(linuxSourceCreator); canLinux {
				profile, err := writer.CreateLinuxSource(
					persistCtx, storageID, selected.Path, result.Linux.SHA256,
					result.Linux.Family, result.Linux.Distro, result.Linux.Version,
					result.Linux.Codename, result.Linux.Arch, result.Linux.Edition,
					title, result.Linux.Meta,
				)
				if err != nil {
					log.Printf("iso inspect: save linux source failed (storage=%d path=%q family=%q): %v", storageID, selected.Path, result.Linux.Family, err)
					return ImageInspectResult{}, fmt.Errorf("Не удалось сохранить источник Linux ISO")
				}
				_ = s.Store.Audit(persistCtx, actor.ID, "linux-source.inspect", "ok", fmt.Sprintf("id=%d family=%s", profile.LinuxSourceID, result.Linux.Family))
				if IsLinuxBootableFamily(result.Linux.Family) {
					target = "/installations/new?" + url.Values{"boot_profile_id": {strconv.FormatInt(profile.ID, 10)}}.Encode()
				}
			} else {
				_ = s.Store.Audit(persistCtx, actor.ID, "iso.inspect", "ok", fmt.Sprintf("storage=%d path=%s kind=linux", storageID, selected.Path))
			}
			s.resolveSystemEventsByKey(persistCtx, fmt.Sprintf("inspect:iso:%d:%s", storageID, selected.Path))
			summary := result.Summary
			if summary == "" {
				summary = title
			}
			return ImageInspectResult{
				ResultKind: "linux",
				ResultURL:  target,
				Summary:    summary,
			}, nil
		default: // ubuntu
			target := ""
			if writer, canUbuntu := s.Store.(ubuntuSourceCreator); canUbuntu {
				profile, err := writer.CreateUbuntuSource(persistCtx, storageID, selected.Path, result.Ubuntu.SHA256, "Ubuntu Desktop")
				if err != nil {
					log.Printf("iso inspect: save ubuntu source failed (storage=%d path=%q): %v", storageID, selected.Path, err)
					return ImageInspectResult{}, fmt.Errorf("Не удалось сохранить источник ISO")
				}
				if profile.UbuntuState == "unverified" || profile.UbuntuState == "checking" || profile.UbuntuState == "error" {
					if err := writer.SetUbuntuSourceState(persistCtx, profile.UbuntuSourceID, "verified", ""); err != nil {
						log.Printf("iso inspect: set ubuntu source state failed (id=%d): %v", profile.UbuntuSourceID, err)
						return ImageInspectResult{}, fmt.Errorf("Не удалось сохранить результат проверки ISO")
					}
				}
				_ = s.Store.Audit(persistCtx, actor.ID, "ubuntu-source.inspect", "ok", fmt.Sprintf("id=%d", profile.UbuntuSourceID))
				target = "/installations/new?" + url.Values{"boot_profile_id": {strconv.FormatInt(profile.ID, 10)}}.Encode()
			} else {
				_ = s.Store.Audit(persistCtx, actor.ID, "iso.inspect", "ok", fmt.Sprintf("storage=%d path=%s kind=ubuntu", storageID, selected.Path))
			}
			s.resolveSystemEventsByKey(persistCtx, fmt.Sprintf("inspect:iso:%d:%s", storageID, selected.Path))
			return ImageInspectResult{
				ResultKind: "ubuntu",
				ResultURL:  target,
				Summary:    "Ubuntu Desktop",
			}, nil
		}
	})

	if acceptsJSON(r) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "queued": added, "job": job})
		return
	}
	msg := "Проверка ISO поставлена в очередь. Можно продолжать работу или закрыть окно."
	if !added {
		msg = "Проверка этого ISO уже выполняется или стоит в очереди."
	}
	if inspectOnly || r.FormValue("return_to") != "" {
		redirectWithNotice(w, r, safeImagesReturnURL(r.FormValue("return_to")), msg)
		return
	}
	redirectWithNotice(w, r, "/installations/new", msg)
}
