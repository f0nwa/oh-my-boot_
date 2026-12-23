package control

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"omb/internal/agent"

	"github.com/jackc/pgx/v5"
)

const (
	InstallationRevisionCreated  = "created"
	InstallationRevisionEdited   = "edited"
	InstallationRevisionRestored = "restored"

	InstallationChangeAdded   = "added"
	InstallationChangeRemoved = "removed"
	InstallationChangeChanged = "changed"

	InstallationFieldSource             = "source"
	InstallationFieldTitle              = "title"
	InstallationFieldFolder             = "folder"
	InstallationFieldBootImage          = "boot_image"
	InstallationFieldInstallImage       = "install_image"
	InstallationFieldWinPEDriver        = "winpe_driver"
	InstallationFieldScript             = "script"
	InstallationFieldOSDriversMode      = "os_drivers_mode"
	InstallationFieldOSDriverPack       = "os_driver_pack"
	InstallationFieldSoftwarePackage    = "software_package"
	InstallationFieldAfterInstallServer = "after_install_server"
	InstallationFieldAfterInstallClient = "after_install_client"
	InstallationFieldKernelCmdline      = "kernel_cmdline"

	installationHistoryPageLimit = 50
)

// InstallationChangeValue holds a stable component/setting key and its human-readable
// label captured at the time of the change.
type InstallationChangeValue struct {
	Key   string `json:"key,omitempty"`
	Label string `json:"label,omitempty"`
}

// InstallationChange describes a single field or component delta in a revision.
type InstallationChange struct {
	Field string                   `json:"field"`
	Op    string                   `json:"op"`
	Old   *InstallationChangeValue `json:"old,omitempty"`
	New   *InstallationChangeValue `json:"new,omitempty"`
}

// InstallationRevisionSnapshot stores the full restorable state of an installation
// at the time a revision was recorded.
type InstallationRevisionSnapshot struct {
	BootProfileID      int64   `json:"boot_profile_id"`
	Title              string  `json:"title"`
	Folder             string  `json:"folder"`
	AnswerID           int64   `json:"answer_id,omitempty"`
	DriverConfigID     int64   `json:"driver_config_id,omitempty"`
	BootImageID        int64   `json:"boot_image_id,omitempty"`
	InstallImageID     int64   `json:"install_image_id,omitempty"`
	AutoinstallID      int64   `json:"autoinstall_id,omitempty"`
	OSDriversMode      string  `json:"os_drivers_mode,omitempty"`
	OSDriverPackIDs    []int64 `json:"os_driver_pack_ids,omitempty"`
	AfterInstallServer string                     `json:"after_install_server,omitempty"`
	AfterInstallClient string                     `json:"after_install_client,omitempty"`
	SoftwarePackageIDs []int64                    `json:"software_package_ids,omitempty"`
	SoftwareItems      []InstallationSoftwareItem `json:"software_items,omitempty"`
	KernelCmdline      string                     `json:"kernel_cmdline,omitempty"`
	LinuxAnswerID      int64   `json:"linux_answer_id,omitempty"`
	LinuxRepoMode      string  `json:"linux_repo_mode,omitempty"`
	LinuxRepoSourceID  int64   `json:"linux_repo_source_id,omitempty"`
	LinuxMirrorURL     string  `json:"linux_mirror_url,omitempty"`
}

// InstallationRevision is a persisted version record for a single installation.
type InstallationRevision struct {
	InstallationID      int64                         `json:"installation_id"`
	Version             int64                         `json:"version"`
	ChangedAt           time.Time                     `json:"changed_at"`
	ActorID             int64                         `json:"actor_id,omitempty"`
	ActorName           string                        `json:"actor_name"`
	Kind                string                        `json:"kind"`
	RestoredFromVersion int64                         `json:"restored_from_version,omitempty"`
	Changes             []InstallationChange          `json:"changes"`
	HasSnapshot         bool                          `json:"has_snapshot,omitempty"`
	Snapshot            *InstallationRevisionSnapshot `json:"snapshot,omitempty"`
}

// InstallationLatestEdit is the compact summary of the latest 'edited' revision
// shown in the installations list table.
type InstallationLatestEdit struct {
	InstallationID int64
	Version        int64
	ChangedAt      time.Time
	ActorName      string
}

// InstallationHistoryPage holds a paginated slice of revisions for the card view.
type InstallationHistoryPage struct {
	Revisions      []InstallationRevision
	LatestVersion  int64
	HasMore        bool
	NextVersion    int64
	ThroughVersion int64
	HasNewer       bool
	LoadError      bool
}

// EffectiveSoftwareItems returns SoftwareItems if present, or converts legacy SoftwarePackageIDs.
func (s InstallationRevisionSnapshot) EffectiveSoftwareItems() []InstallationSoftwareItem {
	if len(s.SoftwareItems) > 0 {
		return s.SoftwareItems
	}
	if len(s.SoftwarePackageIDs) == 0 {
		return nil
	}
	out := make([]InstallationSoftwareItem, 0, len(s.SoftwarePackageIDs))
	for _, pid := range s.SoftwarePackageIDs {
		if pid > 0 {
			out = append(out, InstallationSoftwareItem{Kind: InstallationSoftwareKindPackage, PackageID: pid})
		}
	}
	return out
}

// InstallationSaveOptions passes actor, optional menu draft, software items,
// and restore metadata into SaveInstallation.
type InstallationSaveOptions struct {
	Actor               User
	Draft               *MenuDraft
	SoftwarePackageIDs  []int64
	SoftwareItems       []InstallationSoftwareItem
	HasSoftwarePackages bool
	RestoredFromVersion int64
}

// InstallationRestoreStore is an optional Store capability for reading a single
// installation revision with its restorable snapshot.
type InstallationRestoreStore interface {
	InstallationRevision(ctx context.Context, installationID, version int64) (InstallationRevision, error)
}

func (s *Server) installationRestoreStore() (InstallationRestoreStore, bool) {
	if s == nil || s.Store == nil {
		return nil, false
	}
	rs, ok := s.Store.(InstallationRestoreStore)
	return rs, ok
}

// InstallationHistoryStore is an optional Store capability for transactional
// installation saves with revision tracking and history reads.
type InstallationHistoryStore interface {
	SaveInstallation(ctx context.Context, item Installation, opts InstallationSaveOptions) (Installation, bool, error)
	InstallationHistory(ctx context.Context, installationID int64, throughVersion int64, limit int) (InstallationHistoryPage, error)
	LatestInstallationEdits(ctx context.Context, installationIDs []int64) (map[int64]InstallationLatestEdit, error)
}

func (s *Server) installationHistoryStore() InstallationHistoryStore {
	if s == nil || s.Store == nil {
		return nil
	}
	hs, _ := s.Store.(InstallationHistoryStore)
	return hs
}

// installationSnapshot is an in-memory normalized representation of an installation's
// editable settings used strictly inside a transaction to compute revision deltas.
type installationSnapshot struct {
	Title              string
	Folder             string
	Source             InstallationChangeValue
	BootImage          *InstallationChangeValue
	InstallImage       *InstallationChangeValue
	WinPEDrivers       []InstallationChangeValue
	Script             *InstallationChangeValue
	OSDriversMode      string
	OSDriverPacks      []InstallationChangeValue
	SoftwarePackages   []InstallationChangeValue
	AfterInstallServer string
	AfterInstallClient string
	KernelCmdline      string
	Raw                InstallationRevisionSnapshot
}

func normalizeSnapshot(snap installationSnapshot) installationSnapshot {
	snap.Title = strings.TrimSpace(snap.Title)
	snap.Folder = strings.TrimSpace(snap.Folder)
	if snap.OSDriversMode == "" {
		snap.OSDriversMode = OSDriversModeOff
	}
	if snap.AfterInstallServer == "" {
		snap.AfterInstallServer = AfterInstallInherit
	}
	if snap.AfterInstallClient == "" {
		snap.AfterInstallClient = AfterInstallInherit
	}
	snap.WinPEDrivers = dedupeAndSortChangeValues(snap.WinPEDrivers)
	if snap.OSDriversMode == OSDriversModeManual {
		snap.OSDriverPacks = dedupeAndSortChangeValues(snap.OSDriverPacks)
	} else {
		snap.OSDriverPacks = nil
	}
	snap.SoftwarePackages = dedupeAndSortChangeValues(snap.SoftwarePackages)
	return snap
}

func dedupeAndSortChangeValues(values []InstallationChangeValue) []InstallationChangeValue {
	if len(values) == 0 {
		return nil
	}
	byKey := make(map[string]InstallationChangeValue, len(values))
	for _, v := range values {
		key := strings.TrimSpace(v.Key)
		if key == "" {
			continue
		}
		v.Key = key
		if v.Label == "" {
			v.Label = key
		}
		if _, exists := byKey[key]; !exists {
			byKey[key] = v
		}
	}
	if len(byKey) == 0 {
		return nil
	}
	out := make([]InstallationChangeValue, 0, len(byKey))
	for _, v := range byKey {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		li, lj := strings.ToLower(out[i].Label), strings.ToLower(out[j].Label)
		if li != lj {
			return li < lj
		}
		return out[i].Key < out[j].Key
	})
	return out
}

func cloneChangeValue(v *InstallationChangeValue) *InstallationChangeValue {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

func diffOptionalValue(field string, before, after *InstallationChangeValue) *InstallationChange {
	var bk, ak string
	if before != nil {
		bk = before.Key
	}
	if after != nil {
		ak = after.Key
	}
	if bk == ak {
		return nil
	}
	switch {
	case bk == "" && ak != "":
		return &InstallationChange{Field: field, Op: InstallationChangeAdded, New: cloneChangeValue(after)}
	case bk != "" && ak == "":
		return &InstallationChange{Field: field, Op: InstallationChangeRemoved, Old: cloneChangeValue(before)}
	default:
		return &InstallationChange{Field: field, Op: InstallationChangeChanged, Old: cloneChangeValue(before), New: cloneChangeValue(after)}
	}
}

func diffValueSet(field string, before, after []InstallationChangeValue) []InstallationChange {
	beforeMap := make(map[string]InstallationChangeValue, len(before))
	for _, v := range before {
		beforeMap[v.Key] = v
	}
	afterMap := make(map[string]InstallationChangeValue, len(after))
	for _, v := range after {
		afterMap[v.Key] = v
	}
	var out []InstallationChange
	for _, v := range after {
		if _, existed := beforeMap[v.Key]; !existed {
			cp := v
			out = append(out, InstallationChange{
				Field: field,
				Op:    InstallationChangeAdded,
				New:   &cp,
			})
		}
	}
	for _, v := range before {
		if _, exists := afterMap[v.Key]; !exists {
			cp := v
			out = append(out, InstallationChange{
				Field: field,
				Op:    InstallationChangeRemoved,
				Old:   &cp,
			})
		}
	}
	return out
}

// diffInstallationSnapshots computes a deterministic list of setting/component changes
// between two installation snapshots. Renaming a library component while keeping its ID
// does not produce a change.
func diffInstallationSnapshots(before, after installationSnapshot) []InstallationChange {
	b := normalizeSnapshot(before)
	a := normalizeSnapshot(after)

	var changes []InstallationChange
	if (b.Source.Key != "" || a.Source.Key != "") && b.Source.Key != a.Source.Key {
		oldVal := b.Source
		newVal := a.Source
		changes = append(changes, InstallationChange{
			Field: InstallationFieldSource,
			Op:    InstallationChangeChanged,
			Old:   &oldVal,
			New:   &newVal,
		})
	}
	if b.Title != a.Title {
		changes = append(changes, InstallationChange{
			Field: InstallationFieldTitle,
			Op:    InstallationChangeChanged,
			Old:   &InstallationChangeValue{Key: b.Title, Label: b.Title},
			New:   &InstallationChangeValue{Key: a.Title, Label: a.Title},
		})
	}
	if b.Folder != a.Folder {
		changes = append(changes, InstallationChange{
			Field: InstallationFieldFolder,
			Op:    InstallationChangeChanged,
			Old:   &InstallationChangeValue{Key: b.Folder, Label: b.Folder},
			New:   &InstallationChangeValue{Key: a.Folder, Label: a.Folder},
		})
	}
	if ch := diffOptionalValue(InstallationFieldBootImage, b.BootImage, a.BootImage); ch != nil {
		changes = append(changes, *ch)
	}
	if ch := diffOptionalValue(InstallationFieldInstallImage, b.InstallImage, a.InstallImage); ch != nil {
		changes = append(changes, *ch)
	}
	changes = append(changes, diffValueSet(InstallationFieldWinPEDriver, b.WinPEDrivers, a.WinPEDrivers)...)
	if ch := diffOptionalValue(InstallationFieldScript, b.Script, a.Script); ch != nil {
		changes = append(changes, *ch)
	}
	if b.OSDriversMode != a.OSDriversMode {
		changes = append(changes, InstallationChange{
			Field: InstallationFieldOSDriversMode,
			Op:    InstallationChangeChanged,
			Old:   &InstallationChangeValue{Key: b.OSDriversMode, Label: b.OSDriversMode},
			New:   &InstallationChangeValue{Key: a.OSDriversMode, Label: a.OSDriversMode},
		})
	}
	changes = append(changes, diffValueSet(InstallationFieldOSDriverPack, b.OSDriverPacks, a.OSDriverPacks)...)
	changes = append(changes, diffValueSet(InstallationFieldSoftwarePackage, b.SoftwarePackages, a.SoftwarePackages)...)
	if b.AfterInstallServer != a.AfterInstallServer {
		changes = append(changes, InstallationChange{
			Field: InstallationFieldAfterInstallServer,
			Op:    InstallationChangeChanged,
			Old:   &InstallationChangeValue{Key: b.AfterInstallServer, Label: b.AfterInstallServer},
			New:   &InstallationChangeValue{Key: a.AfterInstallServer, Label: a.AfterInstallServer},
		})
	}
	if b.AfterInstallClient != a.AfterInstallClient {
		changes = append(changes, InstallationChange{
			Field: InstallationFieldAfterInstallClient,
			Op:    InstallationChangeChanged,
			Old:   &InstallationChangeValue{Key: b.AfterInstallClient, Label: b.AfterInstallClient},
			New:   &InstallationChangeValue{Key: a.AfterInstallClient, Label: a.AfterInstallClient},
		})
	}
	if b.KernelCmdline != a.KernelCmdline {
		changes = append(changes, InstallationChange{
			Field: InstallationFieldKernelCmdline,
			Op:    InstallationChangeChanged,
			Old:   &InstallationChangeValue{Key: b.KernelCmdline, Label: b.KernelCmdline},
			New:   &InstallationChangeValue{Key: a.KernelCmdline, Label: a.KernelCmdline},
		})
	}
	return changes
}

func loadInstallationSnapshotTx(ctx context.Context, tx pgx.Tx, installationID int64) (installationSnapshot, error) {
	var (
		bootProfileID      int64
		bpTitle            string
		title, folder      string
		answerID           int64
		driverConfigID     int64
		bootImageID        int64
		installImageID     int64
		autoinstallID      int64
		afterInstallServer string
		afterInstallClient string
		osDriversMode      string
		osDriverPackIDs    []int64
		kernelCmdline      string
		linuxAnswerID      int64
		linuxRepoMode      string
		linuxRepoSourceID  int64
		linuxMirrorURL     string
	)
	err := tx.QueryRow(ctx, `
		SELECT i.boot_profile_id, COALESCE(b.title, ''),
		       i.title, i.folder,
		       COALESCE(w.answer_id, 0), COALESCE(w.driver_config_id, 0),
		       COALESCE(w.boot_image_id, 0), COALESCE(w.install_image_id, 0),
		       COALESCE(i.autoinstall_id, 0),
		       i.after_install_server, i.after_install_client,
		       COALESCE(w.os_drivers_mode, ''), w.os_driver_pack_ids,
		       COALESCE(NULLIF(mo.kernel_cmdline, ''), COALESCE(lo.kernel_cmdline, '')),
		       COALESCE(lo.answer_id, 0), COALESCE(lo.repo_mode, ''),
		       COALESCE(lo.repo_source_id, 0), COALESCE(lo.mirror_url, '')
		FROM installations i
		LEFT JOIN boot_profiles b ON b.id = i.boot_profile_id
		LEFT JOIN windows_installation_options w ON w.installation_id = i.id
		LEFT JOIN memtest_installation_options mo ON mo.installation_id = i.id
		LEFT JOIN linux_installation_options lo ON lo.installation_id = i.id
		WHERE i.id = $1`, installationID).Scan(
		&bootProfileID, &bpTitle,
		&title, &folder,
		&answerID, &driverConfigID,
		&bootImageID, &installImageID,
		&autoinstallID,
		&afterInstallServer, &afterInstallClient,
		&osDriversMode, &osDriverPackIDs,
		&kernelCmdline,
		&linuxAnswerID, &linuxRepoMode,
		&linuxRepoSourceID, &linuxMirrorURL,
	)
	if err != nil {
		return installationSnapshot{}, err
	}

	sourceLabel := strings.TrimSpace(bpTitle)
	if sourceLabel == "" {
		sourceLabel = fmt.Sprintf("source #%d", bootProfileID)
	}
	snap := installationSnapshot{
		Title:              title,
		Folder:             folder,
		Source:             InstallationChangeValue{Key: fmt.Sprintf("boot_profile:%d", bootProfileID), Label: sourceLabel},
		OSDriversMode:      osDriversMode,
		AfterInstallServer: afterInstallServer,
		AfterInstallClient: afterInstallClient,
		KernelCmdline:      kernelCmdline,
	}

	if bootImageID > 0 {
		var label string
		if err := tx.QueryRow(ctx, `SELECT title FROM windows_boot_images WHERE id=$1`, bootImageID).Scan(&label); err != nil && err != pgx.ErrNoRows {
			return installationSnapshot{}, err
		}
		label = strings.TrimSpace(label)
		if label == "" {
			label = fmt.Sprintf("boot.wim #%d", bootImageID)
		}
		snap.BootImage = &InstallationChangeValue{Key: strconv.FormatInt(bootImageID, 10), Label: label}
	}

	if installImageID > 0 {
		var label string
		if err := tx.QueryRow(ctx, `SELECT title FROM windows_install_images WHERE id=$1`, installImageID).Scan(&label); err != nil && err != pgx.ErrNoRows {
			return installationSnapshot{}, err
		}
		label = strings.TrimSpace(label)
		if label == "" {
			label = fmt.Sprintf("install.wim #%d", installImageID)
		}
		snap.InstallImage = &InstallationChangeValue{Key: strconv.FormatInt(installImageID, 10), Label: label}
	}

	if driverConfigID > 0 {
		var cfgAnswerID int64
		var rawINFs []byte
		if err := tx.QueryRow(ctx, `SELECT COALESCE(answer_id, 0), selected_infs FROM winpe_driver_configs WHERE id=$1`, driverConfigID).Scan(&cfgAnswerID, &rawINFs); err != nil {
			return installationSnapshot{}, err
		}
		answerID = cfgAnswerID
		var selected []agent.SelectedINF
		if len(rawINFs) > 0 {
			if err := json.Unmarshal(rawINFs, &selected); err != nil {
				return installationSnapshot{}, err
			}
		}
		for _, inf := range selected {
			name := strings.TrimSuffix(strings.TrimSuffix(path.Base(inf.INFPath), ".inf"), ".INF")
			if name == "" {
				name = inf.INFPath
			}
			snap.WinPEDrivers = append(snap.WinPEDrivers, InstallationChangeValue{
				Key:   inf.PackageSHA256 + ":" + inf.INFPath,
				Label: name,
			})
		}
	}

	if answerID > 0 {
		var label string
		if err := tx.QueryRow(ctx, `SELECT title FROM windows_answer_variants WHERE id=$1`, answerID).Scan(&label); err != nil && err != pgx.ErrNoRows {
			return installationSnapshot{}, err
		}
		label = strings.TrimSpace(label)
		if label == "" {
			label = fmt.Sprintf("XML #%d", answerID)
		}
		snap.Script = &InstallationChangeValue{Key: fmt.Sprintf("win:%d", answerID), Label: label}
	} else if autoinstallID > 0 {
		var label string
		if err := tx.QueryRow(ctx, `SELECT title FROM ubuntu_autoinstall_files WHERE id=$1`, autoinstallID).Scan(&label); err != nil && err != pgx.ErrNoRows {
			return installationSnapshot{}, err
		}
		label = strings.TrimSpace(label)
		if label == "" {
			label = fmt.Sprintf("Autoinstall #%d", autoinstallID)
		}
		snap.Script = &InstallationChangeValue{Key: fmt.Sprintf("ubuntu:%d", autoinstallID), Label: label}
	}

	if osDriversMode == OSDriversModeManual && len(osDriverPackIDs) > 0 {
		packLabels := map[int64]string{}
		rows, err := tx.Query(ctx, `SELECT id, COALESCE(NULLIF(btrim(title), ''), slug) FROM windows_os_driver_packs WHERE id = ANY($1)`, osDriverPackIDs)
		if err != nil {
			return installationSnapshot{}, err
		}
		for rows.Next() {
			var pid int64
			var label string
			if err := rows.Scan(&pid, &label); err != nil {
				rows.Close()
				return installationSnapshot{}, err
			}
			packLabels[pid] = strings.TrimSpace(label)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return installationSnapshot{}, err
		}
		rows.Close()
		for _, pid := range osDriverPackIDs {
			label := packLabels[pid]
			if label == "" {
				label = fmt.Sprintf("#%d", pid)
			}
			snap.OSDriverPacks = append(snap.OSDriverPacks, InstallationChangeValue{
				Key:   strconv.FormatInt(pid, 10),
				Label: label,
			})
		}
	}

	var swItems []InstallationSoftwareItem
	swRows, err := tx.Query(ctx, `
		SELECT isi.item_kind,
		       COALESCE(isi.package_id, 0),
		       COALESCE(isi.bundle_id, 0),
		       COALESCE(NULLIF(btrim(sp.name), ''), sp.slug, ''),
		       COALESCE(btrim(sb.name), '')
		  FROM installation_software_items isi
		  LEFT JOIN software_packages sp ON sp.id = isi.package_id
		  LEFT JOIN software_bundles  sb ON sb.id = isi.bundle_id
		 WHERE isi.installation_id = $1
		 ORDER BY isi.sort_order, isi.id`, installationID)
	if err != nil {
		return installationSnapshot{}, err
	}
	for swRows.Next() {
		var it InstallationSoftwareItem
		var pkgLabel, bundleLabel string
		if err := swRows.Scan(&it.Kind, &it.PackageID, &it.BundleID, &pkgLabel, &bundleLabel); err != nil {
			swRows.Close()
			return installationSnapshot{}, err
		}
		swItems = append(swItems, it)
		if it.Kind == InstallationSoftwareKindBundle {
			lbl := strings.TrimSpace(bundleLabel)
			if lbl == "" {
				lbl = fmt.Sprintf("#%d", it.BundleID)
			}
			snap.SoftwarePackages = append(snap.SoftwarePackages, InstallationChangeValue{
				Key:   it.Token(),
				Label: "Набор «" + lbl + "»",
			})
		} else {
			lbl := strings.TrimSpace(pkgLabel)
			if lbl == "" {
				lbl = fmt.Sprintf("#%d", it.PackageID)
			}
			snap.SoftwarePackages = append(snap.SoftwarePackages, InstallationChangeValue{
				Key:   it.Token(),
				Label: lbl,
			})
		}
	}
	if err := swRows.Err(); err != nil {
		swRows.Close()
		return installationSnapshot{}, err
	}
	swRows.Close()

	snap.Raw = InstallationRevisionSnapshot{
		BootProfileID:      bootProfileID,
		Title:              title,
		Folder:             folder,
		AnswerID:           answerID,
		DriverConfigID:     driverConfigID,
		BootImageID:        bootImageID,
		InstallImageID:     installImageID,
		AutoinstallID:      autoinstallID,
		OSDriversMode:      osDriversMode,
		OSDriverPackIDs:    append([]int64(nil), osDriverPackIDs...),
		AfterInstallServer: afterInstallServer,
		AfterInstallClient: afterInstallClient,
		SoftwareItems:      swItems,
		KernelCmdline:      kernelCmdline,
		LinuxAnswerID:      linuxAnswerID,
		LinuxRepoMode:      linuxRepoMode,
		LinuxRepoSourceID:  linuxRepoSourceID,
		LinuxMirrorURL:     linuxMirrorURL,
	}

	return normalizeSnapshot(snap), nil
}

func insertInstallationRevisionTx(ctx context.Context, tx pgx.Tx, installationID int64, actor User, kind string, restoredFrom int64, changes []InstallationChange, snap *InstallationRevisionSnapshot) error {
	if changes == nil {
		changes = []InstallationChange{}
	}
	rawChanges, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	var rawSnap []byte
	if snap != nil {
		rawSnap, err = json.Marshal(snap)
		if err != nil {
			return err
		}
	}
	actorName := strings.TrimSpace(actor.Username)
	if actor.ID > 0 && actorName == "" {
		var dbName string
		if err := tx.QueryRow(ctx, `SELECT username FROM users WHERE id=$1`, actor.ID).Scan(&dbName); err == nil {
			actorName = strings.TrimSpace(dbName)
		}
	}
	var nextVersion int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(version), 0) + 1 FROM installation_revisions WHERE installation_id=$1`, installationID).Scan(&nextVersion); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO installation_revisions (installation_id, version, actor_id, actor_name, kind, restored_from_version, changes, snapshot)
		VALUES ($1, $2, NULLIF($3, 0), $4, $5, NULLIF($6, 0), $7, $8)`,
		installationID, nextVersion, actor.ID, actorName, kind, restoredFrom, rawChanges, rawSnap,
	)
	return err
}

// InstallationRevision loads a single revision with its restorable snapshot.
func (s Store) InstallationRevision(ctx context.Context, installationID, version int64) (InstallationRevision, error) {
	var (
		rev        InstallationRevision
		rawChanges []byte
		rawSnap    []byte
	)
	err := s.Pool.QueryRow(ctx, `
		SELECT installation_id, version, changed_at, COALESCE(actor_id, 0), actor_name, kind, COALESCE(restored_from_version, 0), changes, snapshot
		  FROM installation_revisions
		 WHERE installation_id = $1 AND version = $2`, installationID, version,
	).Scan(&rev.InstallationID, &rev.Version, &rev.ChangedAt, &rev.ActorID, &rev.ActorName, &rev.Kind, &rev.RestoredFromVersion, &rawChanges, &rawSnap)
	if err != nil {
		return InstallationRevision{}, err
	}
	if len(rawChanges) > 0 {
		if err := json.Unmarshal(rawChanges, &rev.Changes); err != nil {
			return InstallationRevision{}, err
		}
	}
	if len(rawSnap) > 0 && string(rawSnap) != "null" {
		var snap InstallationRevisionSnapshot
		if err := json.Unmarshal(rawSnap, &snap); err != nil {
			return InstallationRevision{}, err
		}
		rev.Snapshot = &snap
		rev.HasSnapshot = true
	}
	return rev, nil
}

// InstallationHistory reads revisions for a single installation in reverse chronological order.
// When throughVersion > 0, only revisions with version <= throughVersion are returned.
func (s Store) InstallationHistory(ctx context.Context, installationID int64, throughVersion int64, limit int) (InstallationHistoryPage, error) {
	if limit <= 0 || limit > 200 {
		limit = installationHistoryPageLimit
	}
	page := InstallationHistoryPage{
		ThroughVersion: throughVersion,
	}
	_ = s.Pool.QueryRow(ctx, `SELECT COALESCE(MAX(version), 0) FROM installation_revisions WHERE installation_id = $1`, installationID).Scan(&page.LatestVersion)
	var (
		rows pgx.Rows
		err  error
	)
	if throughVersion > 0 {
		rows, err = s.Pool.Query(ctx, `
			SELECT installation_id, version, changed_at, COALESCE(actor_id, 0), actor_name, kind, COALESCE(restored_from_version, 0), changes, (snapshot IS NOT NULL)
			FROM installation_revisions
			WHERE installation_id = $1 AND version <= $2
			ORDER BY version DESC
			LIMIT $3`, installationID, throughVersion, limit+1)
	} else {
		rows, err = s.Pool.Query(ctx, `
			SELECT installation_id, version, changed_at, COALESCE(actor_id, 0), actor_name, kind, COALESCE(restored_from_version, 0), changes, (snapshot IS NOT NULL)
			FROM installation_revisions
			WHERE installation_id = $1
			ORDER BY version DESC
			LIMIT $2`, installationID, limit+1)
	}
	if err != nil {
		return InstallationHistoryPage{}, err
	}
	defer rows.Close()

	for rows.Next() {
		var rev InstallationRevision
		var rawChanges []byte
		if err := rows.Scan(&rev.InstallationID, &rev.Version, &rev.ChangedAt, &rev.ActorID, &rev.ActorName, &rev.Kind, &rev.RestoredFromVersion, &rawChanges, &rev.HasSnapshot); err != nil {
			return InstallationHistoryPage{}, err
		}
		if len(rawChanges) > 0 {
			if err := json.Unmarshal(rawChanges, &rev.Changes); err != nil {
				return InstallationHistoryPage{}, err
			}
		}
		page.Revisions = append(page.Revisions, rev)
	}
	if err := rows.Err(); err != nil {
		return InstallationHistoryPage{}, err
	}
	if len(page.Revisions) > limit {
		page.HasMore = true
		page.Revisions = page.Revisions[:limit]
		page.NextVersion = page.Revisions[len(page.Revisions)-1].Version - 1
	}
	if throughVersion > 0 {
		var hasNewer bool
		if err := s.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM installation_revisions WHERE installation_id = $1 AND version > $2)`, installationID, throughVersion).Scan(&hasNewer); err != nil {
			return InstallationHistoryPage{}, err
		}
		page.HasNewer = hasNewer
	}
	return page, nil
}

// LatestInstallationEdits returns the latest 'edited' or 'restored' revision metadata (without JSON diff)
// for each requested installation ID in a single query.
func (s Store) LatestInstallationEdits(ctx context.Context, installationIDs []int64) (map[int64]InstallationLatestEdit, error) {
	result := make(map[int64]InstallationLatestEdit)
	if len(installationIDs) == 0 {
		return result, nil
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT DISTINCT ON (installation_id) installation_id, version, changed_at, actor_name
		FROM installation_revisions
		WHERE installation_id = ANY($1) AND kind IN ('edited', 'restored')
		ORDER BY installation_id, version DESC`, installationIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var edit InstallationLatestEdit
		if err := rows.Scan(&edit.InstallationID, &edit.Version, &edit.ChangedAt, &edit.ActorName); err != nil {
			return nil, err
		}
		result[edit.InstallationID] = edit
	}
	return result, rows.Err()
}

// Format helpers for templates (RU/EN).

type installationChangeView struct {
	Op       string // "added", "removed", "changed"
	Prefix   string // colored verb or field phrase
	OldText  string
	NewText  string
	OldCode  bool
	NewCode  bool
	Glue     string // e.g. " на " / " to "
}

func formatInstallationTimeRFC3339(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(serverLocation()).Format(time.RFC3339)
}

func formatInstallationTimeDisplay(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(serverLocation()).Format("02.01.2006 15:04")
}

func installationSettingLabel(lang, field, key string) string {
	switch field {
	case InstallationFieldFolder:
		if strings.TrimSpace(key) == "" {
			return translate(lang, "главное меню")
		}
		return key
	case InstallationFieldOSDriversMode:
		switch key {
		case OSDriversModeAuto:
			return translate(lang, "Авто по модели")
		case OSDriversModeManual:
			return translate(lang, "Выбрать вручную")
		default:
			return translate(lang, "Выключено")
		}
	case InstallationFieldAfterInstallServer, InstallationFieldAfterInstallClient:
		switch key {
		case AfterInstallOn:
			return translate(lang, "Включено")
		case AfterInstallOff:
			return translate(lang, "Выключено")
		default:
			return translate(lang, "Как для всех машин")
		}
	}
	return key
}

func changeValueLabel(lang, field string, v *InstallationChangeValue) string {
	if v == nil {
		return installationSettingLabel(lang, field, "")
	}
	if field == InstallationFieldFolder || field == InstallationFieldOSDriversMode ||
		field == InstallationFieldAfterInstallServer || field == InstallationFieldAfterInstallClient {
		return installationSettingLabel(lang, field, v.Key)
	}
	if strings.TrimSpace(v.Label) != "" {
		return v.Label
	}
	return v.Key
}

func buildInstallationChangeView(lang string, ch InstallationChange) installationChangeView {
	oldText := changeValueLabel(lang, ch.Field, ch.Old)
	newText := changeValueLabel(lang, ch.Field, ch.New)
	glue := translate(lang, "на")

	switch ch.Field {
	case InstallationFieldSource:
		return installationChangeView{
			Op:      InstallationChangeChanged,
			Prefix:  translate(lang, "Источник загрузки изменён с"),
			OldText: oldText,
			NewText: newText,
			Glue:    glue,
		}
	case InstallationFieldTitle:
		return installationChangeView{
			Op:      InstallationChangeChanged,
			Prefix:  translate(lang, "Название изменено с"),
			OldText: oldText,
			NewText: newText,
			Glue:    glue,
		}
	case InstallationFieldFolder:
		return installationChangeView{
			Op:      InstallationChangeChanged,
			Prefix:  translate(lang, "Каталог изменён с"),
			OldText: oldText,
			NewText: newText,
			OldCode: ch.Old != nil && strings.TrimSpace(ch.Old.Key) != "",
			NewCode: ch.New != nil && strings.TrimSpace(ch.New.Key) != "",
			Glue:    glue,
		}
	case InstallationFieldBootImage:
		switch ch.Op {
		case InstallationChangeAdded:
			return installationChangeView{Op: ch.Op, Prefix: translate(lang, "Выбран boot.wim"), NewText: newText}
		case InstallationChangeRemoved:
			return installationChangeView{Op: ch.Op, Prefix: translate(lang, "Сброшен boot.wim"), OldText: oldText}
		default:
			return installationChangeView{Op: InstallationChangeChanged, Prefix: translate(lang, "boot.wim изменён с"), OldText: oldText, NewText: newText, Glue: glue}
		}
	case InstallationFieldInstallImage:
		switch ch.Op {
		case InstallationChangeAdded:
			return installationChangeView{Op: ch.Op, Prefix: translate(lang, "Выбран install.wim"), NewText: newText}
		case InstallationChangeRemoved:
			return installationChangeView{Op: ch.Op, Prefix: translate(lang, "Сброшен install.wim"), OldText: oldText}
		default:
			return installationChangeView{Op: InstallationChangeChanged, Prefix: translate(lang, "install.wim изменён с"), OldText: oldText, NewText: newText, Glue: glue}
		}
	case InstallationFieldWinPEDriver:
		if ch.Op == InstallationChangeAdded {
			return installationChangeView{Op: ch.Op, Prefix: translate(lang, "Добавлен драйвер"), NewText: newText, NewCode: true}
		}
		return installationChangeView{Op: InstallationChangeRemoved, Prefix: translate(lang, "Удалён драйвер"), OldText: oldText, OldCode: true}
	case InstallationFieldScript:
		switch ch.Op {
		case InstallationChangeAdded:
			return installationChangeView{Op: ch.Op, Prefix: translate(lang, "Добавлен скрипт установки"), NewText: newText}
		case InstallationChangeRemoved:
			return installationChangeView{Op: ch.Op, Prefix: translate(lang, "Удалён скрипт установки"), OldText: oldText}
		default:
			return installationChangeView{Op: InstallationChangeChanged, Prefix: translate(lang, "Скрипт установки изменён с"), OldText: oldText, NewText: newText, Glue: glue}
		}
	case InstallationFieldOSDriversMode:
		return installationChangeView{
			Op:      InstallationChangeChanged,
			Prefix:  translate(lang, "Драйверы ОС изменены с"),
			OldText: oldText,
			NewText: newText,
			Glue:    glue,
		}
	case InstallationFieldOSDriverPack:
		if ch.Op == InstallationChangeAdded {
			return installationChangeView{Op: ch.Op, Prefix: translate(lang, "Добавлен пакет драйверов ОС"), NewText: newText}
		}
		return installationChangeView{Op: InstallationChangeRemoved, Prefix: translate(lang, "Удалён пакет драйверов ОС"), OldText: oldText}
	case InstallationFieldSoftwarePackage:
		if ch.Op == InstallationChangeAdded {
			return installationChangeView{Op: ch.Op, Prefix: translate(lang, "Добавлен пакет ПО"), NewText: newText}
		}
		return installationChangeView{Op: InstallationChangeRemoved, Prefix: translate(lang, "Удалён пакет ПО"), OldText: oldText}
	case InstallationFieldAfterInstallServer:
		return installationChangeView{
			Op:      InstallationChangeChanged,
			Prefix:  translate(lang, "После установки (сервер) изменено с"),
			OldText: oldText,
			NewText: newText,
			Glue:    glue,
		}
	case InstallationFieldAfterInstallClient:
		return installationChangeView{
			Op:      InstallationChangeChanged,
			Prefix:  translate(lang, "После установки (UEFI) изменено с"),
			OldText: oldText,
			NewText: newText,
			Glue:    glue,
		}
	case InstallationFieldKernelCmdline:
		if oldText == "" {
			oldText = translate(lang, "по умолчанию")
		}
		if newText == "" {
			newText = translate(lang, "по умолчанию")
		}
		return installationChangeView{
			Op:      InstallationChangeChanged,
			Prefix:  translate(lang, "Параметры запуска изменены с"),
			OldText: oldText,
			NewText: newText,
			Glue:    glue,
		}
	default:
		return installationChangeView{
			Op:      ch.Op,
			Prefix:  ch.Field,
			OldText: oldText,
			NewText: newText,
			Glue:    glue,
		}
	}
}
