package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"omb/internal/agent"

	"github.com/jackc/pgx/v5"
)

func (s Store) BootProfiles(ctx context.Context) ([]BootProfile, error) {
	rows, err := s.Pool.Query(ctx, `SELECT b.id,b.kind,b.title,COALESCE(w.windows_profile_id,0),COALESCE(wc.boot_image_id,0),COALESCE(wi.install_image_id,0),COALESCE(u.id,0),COALESCE(u.storage_id,0),COALESCE(u.path,''),COALESCE(u.sha256,''),COALESCE(u.state,''),COALESCE(m.id,0),COALESCE(m.storage_id,0),COALESCE(m.path,''),COALESCE(m.bin_sha256,''),COALESCE(m.version,''),COALESCE(m.state,''),COALESCE(l.id,0),COALESCE(l.storage_id,0),COALESCE(l.path,''),COALESCE(l.iso_sha256,''),COALESCE(l.family,''),COALESCE(l.distro,''),COALESCE(l.version,''),COALESCE(l.codename,''),COALESCE(l.arch,''),COALESCE(l.edition,''),COALESCE(l.state,''),COALESCE(l.error,''),COALESCE(l.meta,'{}'::jsonb) FROM boot_profiles b LEFT JOIN windows_boot_profiles w ON w.boot_profile_id=b.id LEFT JOIN windows_custom_winpe_boot_profiles wc ON wc.boot_profile_id=b.id LEFT JOIN windows_install_boot_profiles wi ON wi.boot_profile_id=b.id LEFT JOIN ubuntu_sources u ON u.boot_profile_id=b.id LEFT JOIN memtest_sources m ON m.boot_profile_id=b.id LEFT JOIN linux_sources l ON l.boot_profile_id=b.id ORDER BY b.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []BootProfile{}
	for rows.Next() {
		var profile BootProfile
		var rawMeta []byte
		if err := rows.Scan(&profile.ID, &profile.Kind, &profile.Title, &profile.WindowsProfileID, &profile.BootImageID, &profile.InstallImageID, &profile.UbuntuSourceID, &profile.UbuntuStorageID, &profile.UbuntuPath, &profile.UbuntuSHA256, &profile.UbuntuState, &profile.MemtestSourceID, &profile.MemtestStorageID, &profile.MemtestPath, &profile.MemtestSHA256, &profile.MemtestVersion, &profile.MemtestState, &profile.LinuxSourceID, &profile.LinuxStorageID, &profile.LinuxPath, &profile.LinuxSHA256, &profile.LinuxFamily, &profile.LinuxDistro, &profile.LinuxVersion, &profile.LinuxCodename, &profile.LinuxArch, &profile.LinuxEdition, &profile.LinuxState, &profile.LinuxError, &rawMeta); err != nil {
			return nil, err
		}
		if len(rawMeta) > 0 && profile.LinuxSourceID > 0 {
			_ = json.Unmarshal(rawMeta, &profile.LinuxMeta)
		}
		result = append(result, profile)
	}
	return result, rows.Err()
}

func (s Store) Installations(ctx context.Context) ([]Installation, error) {
	rows, err := s.Pool.Query(ctx, `SELECT i.id,i.boot_profile_id,i.title,i.folder,COALESCE(w.answer_id,0),COALESCE(w.driver_config_id,0),COALESCE(w.boot_image_id,0),COALESCE(w.install_image_id,0),COALESCE(i.autoinstall_id,0),i.after_install_server,i.after_install_client,COALESCE(w.os_drivers_mode,''),w.os_driver_pack_ids,COALESCE(NULLIF(mo.kernel_cmdline,''),COALESCE(lo.kernel_cmdline,'')),COALESCE(lo.answer_id,0),COALESCE(lo.repo_mode,''),COALESCE(lo.repo_source_id,0),COALESCE(lo.mirror_url,'') FROM installations i LEFT JOIN windows_installation_options w ON w.installation_id=i.id LEFT JOIN memtest_installation_options mo ON mo.installation_id=i.id LEFT JOIN linux_installation_options lo ON lo.installation_id=i.id ORDER BY i.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Installation{}
	for rows.Next() {
		var item Installation
		var packIDs []int64
		if err := rows.Scan(&item.ID, &item.BootProfileID, &item.Title, &item.Folder, &item.AnswerID, &item.DriverConfigID, &item.BootImageID, &item.InstallImageID, &item.AutoinstallID, &item.AfterInstallServer, &item.AfterInstallClient, &item.OSDriversMode, &packIDs, &item.KernelCmdline, &item.LinuxAnswerID, &item.LinuxRepoMode, &item.LinuxRepoSourceID, &item.LinuxMirrorURL); err != nil {
			return nil, err
		}
		if len(packIDs) > 0 {
			item.OSDriverPackIDs = packIDs
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s Store) SaveInstallation(ctx context.Context, item Installation, opts InstallationSaveOptions) (Installation, bool, error) {
	return s.saveInstallation(ctx, item, item.ID > 0, opts)
}

func (s Store) CreateInstallation(ctx context.Context, item Installation) (Installation, error) {
	saved, _, err := s.saveInstallation(ctx, item, false, InstallationSaveOptions{})
	return saved, err
}
func (s Store) UpdateInstallation(ctx context.Context, item Installation) error {
	_, _, err := s.saveInstallation(ctx, item, true, InstallationSaveOptions{})
	return err
}

var errInstallationPublished = errors.New("boot entry is published")

// DeleteInstallation removes the entry and its draft placement in one
// transaction. Library components and historical menu snapshots stay intact.
func (s Store) DeleteInstallation(ctx context.Context, id int64) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// Serialize with SaveActiveMenu before locking the entry, so a concurrent
	// publication cannot make it active between the check and the deletion.
	if _, err := tx.Exec(ctx, `LOCK TABLE menu_versions IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return err
	}
	var existing int64
	if err := tx.QueryRow(ctx, `SELECT id FROM installations WHERE id=$1 FOR UPDATE`, id).Scan(&existing); err != nil {
		return err
	}
	var active bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM menu_version_items i JOIN menu_versions v ON v.id=i.version_id WHERE v.active AND i.installation_id=$1)`, id).Scan(&active); err != nil {
		return err
	}
	if active {
		return errInstallationPublished
	}
	if _, err := tx.Exec(ctx, `UPDATE menu_draft SET default_installation_id=0 WHERE default_installation_id=$1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM menu_draft_items WHERE installation_id=$1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM installations WHERE id=$1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s Store) saveInstallation(ctx context.Context, item Installation, update bool, opts InstallationSaveOptions) (Installation, bool, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Installation{}, false, err
	}
	defer tx.Rollback(ctx)
	var previousFolder string
	var beforeSnap installationSnapshot
	if update {
		var sourceID int64
		if err := tx.QueryRow(ctx, `SELECT boot_profile_id, folder FROM installations WHERE id=$1 FOR UPDATE`, item.ID).Scan(&sourceID, &previousFolder); err != nil {
			return Installation{}, false, err
		}
		if sourceID != item.BootProfileID {
			return Installation{}, false, fmt.Errorf("download source is immutable")
		}
		beforeSnap, err = loadInstallationSnapshotTx(ctx, tx, item.ID)
		if err != nil {
			return Installation{}, false, err
		}
	}
	var profile BootProfile
	var rawLinuxMeta []byte
	err = tx.QueryRow(ctx, `SELECT b.id,b.kind,b.title,COALESCE(w.windows_profile_id,0),COALESCE(wc.boot_image_id,0),COALESCE(wi.install_image_id,0),COALESCE(u.id,0),COALESCE(u.storage_id,0),COALESCE(u.path,''),COALESCE(u.sha256,''),COALESCE(u.state,''),COALESCE(m.id,0),COALESCE(m.storage_id,0),COALESCE(m.path,''),COALESCE(m.bin_sha256,''),COALESCE(m.version,''),COALESCE(m.state,''),COALESCE(l.id,0),COALESCE(l.storage_id,0),COALESCE(l.path,''),COALESCE(l.iso_sha256,''),COALESCE(l.family,''),COALESCE(l.distro,''),COALESCE(l.version,''),COALESCE(l.codename,''),COALESCE(l.arch,''),COALESCE(l.edition,''),COALESCE(l.state,''),COALESCE(l.error,''),COALESCE(l.meta,'{}'::jsonb) FROM boot_profiles b LEFT JOIN windows_boot_profiles w ON w.boot_profile_id=b.id LEFT JOIN windows_custom_winpe_boot_profiles wc ON wc.boot_profile_id=b.id LEFT JOIN windows_install_boot_profiles wi ON wi.boot_profile_id=b.id LEFT JOIN ubuntu_sources u ON u.boot_profile_id=b.id LEFT JOIN memtest_sources m ON m.boot_profile_id=b.id LEFT JOIN linux_sources l ON l.boot_profile_id=b.id WHERE b.id=$1 FOR SHARE OF b`, item.BootProfileID).Scan(&profile.ID, &profile.Kind, &profile.Title, &profile.WindowsProfileID, &profile.BootImageID, &profile.InstallImageID, &profile.UbuntuSourceID, &profile.UbuntuStorageID, &profile.UbuntuPath, &profile.UbuntuSHA256, &profile.UbuntuState, &profile.MemtestSourceID, &profile.MemtestStorageID, &profile.MemtestPath, &profile.MemtestSHA256, &profile.MemtestVersion, &profile.MemtestState, &profile.LinuxSourceID, &profile.LinuxStorageID, &profile.LinuxPath, &profile.LinuxSHA256, &profile.LinuxFamily, &profile.LinuxDistro, &profile.LinuxVersion, &profile.LinuxCodename, &profile.LinuxArch, &profile.LinuxEdition, &profile.LinuxState, &profile.LinuxError, &rawLinuxMeta)
	if err != nil {
		return Installation{}, false, err
	}
	if len(rawLinuxMeta) > 0 && profile.LinuxSourceID > 0 {
		_ = json.Unmarshal(rawLinuxMeta, &profile.LinuxMeta)
	}
	if profile.UbuntuSourceID > 0 {
		if err := tx.QueryRow(ctx, `SELECT state FROM ubuntu_sources WHERE id=$1 FOR SHARE`, profile.UbuntuSourceID).Scan(&profile.UbuntuState); err != nil {
			return Installation{}, false, err
		}
	}
	if !update && profile.Kind == BootProfileUbuntuISO && profile.UbuntuState != "verified" && profile.UbuntuState != "ready" && profile.UbuntuState != "error" {
		return Installation{}, false, fmt.Errorf("Ubuntu source has not been verified")
	}
	var winProfile WindowsProfile
	if isISOBootKind(profile.Kind) && profile.WindowsProfileID > 0 {
		if err := tx.QueryRow(ctx, `SELECT id,wim_info FROM windows_profiles WHERE id=$1 FOR SHARE`, profile.WindowsProfileID).Scan(&winProfile.ID, &winProfile.WIMInfo); err != nil {
			return Installation{}, false, err
		}
	}
	// Lock selected Windows boot.wim / install.wim images while validating.
	var bootImgHasSetup bool
	if item.BootImageID > 0 {
		if err := tx.QueryRow(ctx, `SELECT has_setup_exe FROM windows_boot_images WHERE id=$1 FOR SHARE`, item.BootImageID).Scan(&bootImgHasSetup); err != nil {
			return Installation{}, false, err
		}
	}
	var installImgWIM agent.WindowsWIMInfo
	if item.InstallImageID > 0 {
		if err := tx.QueryRow(ctx, `SELECT wim_info FROM windows_install_images WHERE id=$1 FOR SHARE`, item.InstallImageID).Scan(&installImgWIM); err != nil {
			return Installation{}, false, err
		}
	}
	// Lock selected components while validating and writing their references.
	var configs []DriverConfig
	if item.DriverConfigID > 0 {
		var config DriverConfig
		err := tx.QueryRow(ctx, `SELECT id,profile_id,COALESCE(answer_id,0) FROM winpe_driver_configs WHERE id=$1 FOR SHARE`, item.DriverConfigID).Scan(&config.ID, &config.ProfileID, &config.AnswerID)
		if err != nil {
			return Installation{}, false, err
		}
		configs = append(configs, config)
	}
	var answers []WindowsAnswerVariant
	answerID := item.AnswerID
	if len(configs) > 0 {
		answerID = configs[0].AnswerID
	}
	if answerID > 0 {
		var answer WindowsAnswerVariant
		if err := tx.QueryRow(ctx, `SELECT id,state,target_summary FROM windows_answer_variants WHERE id=$1 FOR SHARE`, answerID).Scan(&answer.ID, &answer.State, &answer.Target); err != nil {
			return Installation{}, false, err
		}
		answers = append(answers, answer)
	}
	var files []UbuntuAutoinstallSummary
	if item.AutoinstallID > 0 {
		var file UbuntuAutoinstallSummary
		if err := tx.QueryRow(ctx, `SELECT id,state FROM ubuntu_autoinstall_files WHERE id=$1 FOR SHARE`, item.AutoinstallID).Scan(&file.ID, &file.State); err != nil {
			return Installation{}, false, err
		}
		files = append(files, file)
	}
	if err := ValidateInstallation(item, profile, answers, configs, files); err != nil {
		return Installation{}, false, err
	}
	item = normalizeInstallationAfterInstall(item, profile, configs)
	if profile.Kind == BootProfileWindowsWIM && !bootImgHasSetup {
		return Installation{}, false, fmt.Errorf("selected boot.wim does not contain setup.exe")
	}
	activeWIM := winProfile.WIMInfo
	if item.InstallImageID > 0 {
		activeWIM = installImgWIM
	}
	if len(answers) > 0 && activeWIM.Known {
		if res := EvaluateWindowsAnswerCompatibility(answers[0].Target, activeWIM); res.Status == "incompatible" {
			return Installation{}, false, fmt.Errorf("%s", strings.Join(res.Errors, "; "))
		}
	}
	if update {
		if _, err := tx.Exec(ctx, `UPDATE installations SET title=$2,folder=$3,autoinstall_id=NULLIF($4,0),after_install_server=$5,after_install_client=$6 WHERE id=$1`, item.ID, item.Title, item.Folder, item.AutoinstallID, item.AfterInstallServer, item.AfterInstallClient); err != nil {
			return Installation{}, false, err
		}
	} else {
		if err := tx.QueryRow(ctx, `INSERT INTO installations(boot_profile_id,title,folder,autoinstall_id,after_install_server,after_install_client) VALUES($1,$2,$3,NULLIF($4,0),$5,$6) RETURNING id`, item.BootProfileID, item.Title, item.Folder, item.AutoinstallID, item.AfterInstallServer, item.AfterInstallClient).Scan(&item.ID); err != nil {
			return Installation{}, false, err
		}
	}
	if isWindowsBootKind(profile.Kind) {
		osMode, err := normalizeOSDriversMode(item.OSDriversMode)
		if err != nil {
			return Installation{}, false, err
		}
		packIDs := item.OSDriverPackIDs
		if osMode != OSDriversModeManual || packIDs == nil {
			packIDs = []int64{}
		}
		item.OSDriversMode = osMode
		if len(packIDs) > 0 {
			item.OSDriverPackIDs = packIDs
		} else {
			item.OSDriverPackIDs = nil
		}
		if _, err := tx.Exec(ctx, `INSERT INTO windows_installation_options(installation_id,answer_id,driver_config_id,boot_image_id,install_image_id,os_drivers_mode,os_driver_pack_ids) VALUES($1,NULLIF($2,0),NULLIF($3,0),NULLIF($4,0),NULLIF($5,0),$6,$7) ON CONFLICT(installation_id) DO UPDATE SET answer_id=EXCLUDED.answer_id,driver_config_id=EXCLUDED.driver_config_id,boot_image_id=EXCLUDED.boot_image_id,install_image_id=EXCLUDED.install_image_id,os_drivers_mode=EXCLUDED.os_drivers_mode,os_driver_pack_ids=EXCLUDED.os_driver_pack_ids`, item.ID, item.AnswerID, item.DriverConfigID, item.BootImageID, item.InstallImageID, osMode, packIDs); err != nil {
			return Installation{}, false, err
		}
	}
	if profile.Kind == BootProfileMemtestISO {
		cmdline, err := ValidateMemtestCmdline(item.KernelCmdline)
		if err != nil {
			return Installation{}, false, err
		}
		item.KernelCmdline = cmdline
		if _, err := tx.Exec(ctx, `INSERT INTO memtest_installation_options(installation_id,kernel_cmdline) VALUES($1,$2) ON CONFLICT(installation_id) DO UPDATE SET kernel_cmdline=EXCLUDED.kernel_cmdline`, item.ID, cmdline); err != nil {
			return Installation{}, false, err
		}
	}
	if profile.Kind == BootProfileLinuxISO {
		cmdline, err := ValidateLinuxCmdline(item.KernelCmdline)
		if err != nil {
			return Installation{}, false, err
		}
		item.KernelCmdline = cmdline
		repoMode := item.LinuxRepoMode
		if IsLinuxLiveFamily(profile.LinuxFamily) {
			repoMode = "none"
			item.LinuxAnswerID = 0
		} else if IsLinuxSelfHostedRepoFamily(profile.LinuxFamily) {
			if repoMode == "" {
				repoMode = "iso"
			}
			// Self-hosted ISO families (RHEL/RED OS, Astra, ALT) serve packages directly from the same ISO.
			item.LinuxRepoSourceID = 0
		} else if repoMode == "" {
			repoMode = "mirror"
		}
		item.LinuxRepoMode = repoMode
		mirrorURL := ""
		repoSourceID := int64(0)
		switch repoMode {
		case "iso":
			repoSourceID = item.LinuxRepoSourceID
		case "mirror":
			var merr error
			mirrorURL, merr = ValidateLinuxMirrorURL(item.LinuxMirrorURL)
			if merr != nil {
				return Installation{}, false, merr
			}
		}
		item.LinuxRepoSourceID = repoSourceID
		item.LinuxMirrorURL = mirrorURL
		if _, err := tx.Exec(ctx,
			`INSERT INTO linux_installation_options(installation_id,answer_id,repo_mode,repo_source_id,mirror_url,kernel_cmdline)
			 VALUES($1,NULLIF($2,0),$3,NULLIF($4,0),$5,$6)
			 ON CONFLICT(installation_id) DO UPDATE SET answer_id=EXCLUDED.answer_id,repo_mode=EXCLUDED.repo_mode,repo_source_id=EXCLUDED.repo_source_id,mirror_url=EXCLUDED.mirror_url,kernel_cmdline=EXCLUDED.kernel_cmdline`,
			item.ID, item.LinuxAnswerID, repoMode, repoSourceID, mirrorURL, cmdline,
		); err != nil {
			return Installation{}, false, err
		}
	}
	if opts.HasSoftwarePackages {
		if _, err := tx.Exec(ctx, `DELETE FROM installation_software_packages WHERE installation_id=$1`, item.ID); err != nil {
			return Installation{}, false, err
		}
		seen := make(map[int64]bool, len(opts.SoftwarePackageIDs))
		order := 0
		for _, pid := range opts.SoftwarePackageIDs {
			if pid <= 0 || seen[pid] {
				continue
			}
			seen[pid] = true
			if _, err := tx.Exec(ctx,
				`INSERT INTO installation_software_packages (installation_id, package_id, sort_order) VALUES ($1, $2, $3)`,
				item.ID, pid, order,
			); err != nil {
				return Installation{}, false, err
			}
			order++
		}
	}
	afterSnap, err := loadInstallationSnapshotTx(ctx, tx, item.ID)
	if err != nil {
		return Installation{}, false, err
	}
	changed := false
	if !update {
		changed = true
		if err := insertInstallationRevisionTx(ctx, tx, item.ID, opts.Actor, InstallationRevisionCreated, 0, nil, &afterSnap.Raw); err != nil {
			return Installation{}, false, err
		}
	} else {
		changes := diffInstallationSnapshots(beforeSnap, afterSnap)
		if opts.RestoredFromVersion > 0 {
			changed = true
			if err := insertInstallationRevisionTx(ctx, tx, item.ID, opts.Actor, InstallationRevisionRestored, opts.RestoredFromVersion, changes, &afterSnap.Raw); err != nil {
				return Installation{}, false, err
			}
		} else if len(changes) > 0 {
			changed = true
			if err := insertInstallationRevisionTx(ctx, tx, item.ID, opts.Actor, InstallationRevisionEdited, 0, changes, &afterSnap.Raw); err != nil {
				return Installation{}, false, err
			}
		}
	}
	if update && opts.Draft != nil {
		draft := *opts.Draft
		draft.Items = append([]MenuDraftItem(nil), opts.Draft.Items...)
		if i := draft.InstallationIndex(item.ID); i >= 0 && (changed || draft.Items[i].Components == nil) {
			menuFolder := draft.Items[i].Folder
			if menuFolder == previousFolder {
				menuFolder = item.Folder
			}
			if err := draft.UpdateInstallation(item.ID, item.Title, menuFolder); err != nil {
				return Installation{}, false, err
			}
			if idx := draft.InstallationIndex(item.ID); idx >= 0 {
				draft.Items[idx].Components = installationComponents(item)
			}
			if err := saveMenuDraft(ctx, tx, draft); err != nil {
				return Installation{}, false, err
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Installation{}, false, err
	}
	return item, changed, nil
}

func createWindowsBootProfile(ctx context.Context, tx pgx.Tx, profile WindowsProfile) error {
	var id int64
	kind := BootProfileWindowsISO
	switch profile.BootMode {
	case agent.ISOStrelecMode:
		kind = BootProfileWinPEISO
	case agent.ISOCustomWinPEMode:
		kind = BootProfileCustomWinPEISO
	}
	if err := tx.QueryRow(ctx, `INSERT INTO boot_profiles(kind,title) VALUES($1,$2) RETURNING id`, kind, profile.Title).Scan(&id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO windows_boot_profiles(boot_profile_id,windows_profile_id) VALUES($1,$2)`, id, profile.ID)
	return err
}

func createWindowsInstallBootProfile(ctx context.Context, tx pgx.Tx, img WindowsInstallImage) error {
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO boot_profiles(kind,title) VALUES($1,$2) RETURNING id`, BootProfileWindowsWIM, img.Title).Scan(&id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO windows_install_boot_profiles(boot_profile_id,install_image_id) VALUES($1,$2)`, id, img.ID)
	return err
}

func createCustomWinPEBootProfile(ctx context.Context, tx pgx.Tx, img WindowsBootImage) error {
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO boot_profiles(kind,title) VALUES($1,$2) RETURNING id`, BootProfileCustomWinPEWIM, img.Title).Scan(&id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO windows_custom_winpe_boot_profiles(boot_profile_id,boot_image_id) VALUES($1,$2)`, id, img.ID)
	return err
}
