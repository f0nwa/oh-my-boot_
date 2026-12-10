package ombcli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"omb/internal/localstorage"
)

// RelocateOptions configures `omb relocate-data`.
type RelocateOptions struct {
	TargetDir  string
	Status     bool
	CleanupOld bool
	Yes        bool
}

const minRelocateMarginBytes uint64 = 512 << 20 // 512 MiB

// RelocateData moves OMB's four heavy data directories (iso, tftp, drivers, uefica-usb)
// to another mounted disk via systemd bind-mounts, or reports/cleans up previous state.
func (a *App) RelocateData(ctx context.Context, opts RelocateOptions) (retErr error) {
	statePath := a.resolve(localstorage.DefaultDataRootStatePath)

	if opts.Status {
		return a.relocateStatus(ctx, statePath)
	}

	if a.euid() != 0 {
		return fmt.Errorf("%s", a.t("Команда relocate-data требует прав root (sudo).", "relocate-data must be run as root (sudo)."))
	}

	if opts.CleanupOld {
		return a.relocateCleanupOld(statePath, opts.Yes)
	}

	if strings.TrimSpace(opts.TargetDir) == "" {
		return fmt.Errorf("%s", a.t("Укажите целевой каталог, например: sudo omb relocate-data /data/omb", "Specify a target directory, e.g.: sudo omb relocate-data /data/omb"))
	}

	if _, err := os.Stat(filepath.Join(a.stateDir(), "PENDING")); err == nil {
		return fmt.Errorf("%s", a.t("Обнаружен маркер незавершённого обновления (PENDING). Сначала завершите или откатите обновление.", "Pending update marker detected (PENDING). Finish or roll back the update first."))
	}

	targetDir, err := localstorage.ValidateHostPathInRoot(a.rootDir(), opts.TargetDir)
	if err != nil {
		return fmt.Errorf("%s: %w", a.t("Некорректный целевой путь", "Invalid target path"), err)
	}

	prevState, err := localstorage.LoadDataRootState(statePath)
	if err != nil {
		return err
	}
	if prevState.DataDir != "" && localstorage.PathsOverlap(targetDir, prevState.DataDir) {
		return fmt.Errorf("%s (%s)", a.t("Целевой каталог совпадает или пересекается с текущим каталогом данных", "Target directory overlaps current data directory"), prevState.DataDir)
	}

	resolvedTarget := a.resolve(targetDir)
	if entries, err := os.ReadDir(resolvedTarget); err == nil {
		if len(entries) > 0 {
			return fmt.Errorf("%s: %s", a.t("Целевой каталог не пуст", "Target directory is not empty"), targetDir)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	// Calculate total data size and file count across the 4 core directories.
	var totalBytes uint64
	var totalFiles int64
	for _, b := range localstorage.CoreDataBindings {
		bytesN, filesN, err := dirStats(a.resolve(b.Target))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("measure %s: %w", b.Target, err)
		}
		totalBytes += bytesN
		totalFiles += filesN
	}

	// Find nearest existing ancestor of resolvedTarget to check free space.
	probeDir := nearestExistingDir(resolvedTarget)
	freeBytes, err := a.freeSpaceAt(probeDir)
	if err != nil {
		return fmt.Errorf("%s: %w", a.t("Не удалось определить свободное место на целевом диске", "Failed to check free space on target disk"), err)
	}
	margin := totalBytes / 10
	if margin < minRelocateMarginBytes {
		margin = minRelocateMarginBytes
	}
	required := totalBytes + margin
	if freeBytes < required {
		return fmt.Errorf("%s: %s %.1f GiB, %s %.1f GiB",
			a.t("Недостаточно свободного места на целевом диске", "Insufficient free space on target disk"),
			a.t("требуется", "required"), float64(required)/(1<<30),
			a.t("доступно", "available"), float64(freeBytes)/(1<<30))
	}

	mounts, _ := a.readMounts()
	mountEntry, _ := localstorage.FindMountForPath(targetDir, mounts)
	mountPoint := mountEntry.MountPoint
	if mountPoint == "" {
		mountPoint = "/"
	}

	a.PrintHeader(a.t("перенос каталога данных", "relocate data directory"))
	a.printKV(a.t("Целевой каталог:", "Target directory:"), a.bold(targetDir))
	a.printKV(a.t("Раздел:", "Mount point:"), fmt.Sprintf("%s (%s)", mountPoint, mountEntry.FSType))
	a.printKV(a.t("Объём данных:", "Data size:"), fmt.Sprintf("%.2f GiB (%d %s)", float64(totalBytes)/(1<<30), totalFiles, a.t("файлов", "files")))
	a.printKV(a.t("Свободно на диске:", "Available space:"), fmt.Sprintf("%.2f GiB", float64(freeBytes)/(1<<30)))

	if !opts.Yes {
		fmt.Fprintf(a.out(), "\n%s [y/N]: ", a.t("Остановить службы OMB и перенести данные в "+targetDir+"?", "Stop OMB services and relocate data to "+targetDir+"?"))
		reader := bufio.NewReader(a.in())
		line, _ := reader.ReadString('\n')
		ans := strings.ToLower(strings.TrimSpace(line))
		if ans != "y" && ans != "yes" && ans != "д" && ans != "да" {
			fmt.Fprintln(a.out(), a.t("Перенос отменён.", "Relocation cancelled."))
			return nil
		}
	}

	// Remember which optional services were active before stopping.
	statusPath := filepath.Join(a.stateDir(), "relocate-status.json")
	startedAt := a.now().UTC()
	_ = localstorage.SaveRelocateStatus(statusPath, localstorage.RelocateStatus{
		State:     "running",
		TargetDir: targetDir,
		StartedAt: startedAt,
	})
	defer func() {
		if retErr != nil {
			_ = localstorage.SaveRelocateStatus(statusPath, localstorage.RelocateStatus{
				State:      "error",
				TargetDir:  targetDir,
				Error:      retErr.Error(),
				StartedAt:  startedAt,
				FinishedAt: a.now().UTC(),
			})
			return
		}
		_ = localstorage.SaveRelocateStatus(statusPath, localstorage.RelocateStatus{
			State:      "ok",
			TargetDir:  targetDir,
			StartedAt:  startedAt,
			FinishedAt: a.now().UTC(),
		})
	}()

	wasDnsmasq := a.isServiceActive(ctx, "omb-dnsmasq.service")
	wasSMBD := a.isServiceActive(ctx, "smbd.service")
	osDriversMountUnit := localstorage.MountUnitName("/mnt/omb-iso/profiles/os-drivers")
	wasOSDriversMount := a.isServiceActive(ctx, osDriversMountUnit)

	// Stop services, active omb-winiso@ units, and the WinPE OS-drivers bind-mount
	// (so /mnt/omb-iso/profiles/os-drivers does not stay pinned to the old inode).
	stopServices := []string{"omb-control.service", "omb-boot.service", "omb-images.service", "omb-agent.service", "omb-dnsmasq.service", "smbd.service"}
	for _, svc := range stopServices {
		_, _ = a.run(ctx, "systemctl", "stop", svc)
	}
	if wasOSDriversMount {
		_, _ = a.run(ctx, "systemctl", "stop", osDriversMountUnit)
	}
	if out, err := a.run(ctx, "systemctl", "list-units", "--type=service", "--state=active", "--no-legend", "--plain", "omb-winiso@*"); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			fields := strings.Fields(line)
			if len(fields) > 0 && strings.HasPrefix(fields[0], "omb-winiso@") {
				_, _ = a.run(ctx, "systemctl", "stop", fields[0])
			}
		}
	}

	restartServices := func() {
		if wasOSDriversMount {
			_, _ = a.run(ctx, "systemctl", "start", osDriversMountUnit)
		}
		_, _ = a.run(ctx, "systemctl", "start", "omb-boot.service", "omb-agent.service", "omb-images.service", "omb-control.service")
		if wasDnsmasq {
			_, _ = a.run(ctx, "systemctl", "start", "omb-dnsmasq.service")
		}
		if wasSMBD {
			_, _ = a.run(ctx, "systemctl", "start", "smbd.service")
		}
	}

	// Recalculate exact file count and size after services are stopped so
	// concurrent writes before user confirmation do not cause false mismatches.
	totalBytes = 0
	totalFiles = 0
	for _, b := range localstorage.CoreDataBindings {
		bytesN, filesN, err := dirStats(a.resolve(b.Target))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			restartServices()
			return fmt.Errorf("measure %s: %w", b.Target, err)
		}
		totalBytes += bytesN
		totalFiles += filesN
	}

	// Copy the core directories into targetDir.
	if err := os.MkdirAll(resolvedTarget, 0o755); err != nil {
		restartServices()
		return fmt.Errorf("create target dir: %w", err)
	}
	_ = os.Chmod(resolvedTarget, 0o755)
	var copiedBytes uint64
	var copiedFiles int64
	for _, b := range localstorage.CoreDataBindings {
		src := a.resolve(b.Target)
		dst := filepath.Join(resolvedTarget, b.Key)
		if err := os.MkdirAll(dst, b.Mode.Perm()); err != nil {
			_ = os.RemoveAll(resolvedTarget)
			restartServices()
			return fmt.Errorf("prepare %s: %w", dst, err)
		}
		if _, err := os.Stat(src); err == nil {
			if err := copyTreeWithChown(src, dst, defaultLchown); err != nil {
				_ = os.RemoveAll(resolvedTarget)
				restartServices()
				return fmt.Errorf("copy %s -> %s: %w", b.Target, dst, err)
			}
		} else {
			applyBindingOwnership(dst, b)
		}
		bBytes, bFiles, err := dirStats(dst)
		if err != nil {
			_ = os.RemoveAll(resolvedTarget)
			restartServices()
			return fmt.Errorf("verify %s: %w", dst, err)
		}
		copiedBytes += bBytes
		copiedFiles += bFiles
	}
	if copiedFiles != totalFiles || copiedBytes != totalBytes {
		_ = os.RemoveAll(resolvedTarget)
		restartServices()
		return fmt.Errorf("copy verification mismatch: got %d files (%d bytes), expected %d files (%d bytes)", copiedFiles, copiedBytes, totalFiles, totalBytes)
	}

	// Save previous mount unit contents for rollback.
	prevUnitContents := map[string][]byte{}
	var mountUnits []string
	for _, b := range localstorage.CoreDataBindings {
		u := localstorage.MountUnitName(b.Target)
		mountUnits = append(mountUnits, u)
		if raw, err := os.ReadFile(a.resolve(filepath.Join("/etc/systemd/system", u))); err == nil {
			prevUnitContents[u] = raw
		}
	}

	var prevBackup string
	ts := a.now().UTC().Format("20060102T150405Z")
	movedFromRoot := false
	backupDir := filepath.Join(a.stateDir(), "relocate-backup-"+ts)

	if prevState.DataDir != "" {
		// Unmount old bind-mounts; previous data dir remains intact as backup.
		for _, u := range mountUnits {
			_, _ = a.run(ctx, "systemctl", "disable", "--now", u)
		}
		prevBackup = prevState.DataDir
	} else {
		// First relocation from system disk: rename old dirs into backupDir on same FS.
		if err := os.MkdirAll(backupDir, 0o700); err != nil {
			restartServices()
			return fmt.Errorf("create backup dir: %w", err)
		}
		for _, b := range localstorage.CoreDataBindings {
			src := a.resolve(b.Target)
			if _, err := os.Stat(src); err == nil {
				if err := os.Rename(src, filepath.Join(backupDir, b.Key)); err != nil {
					// Roll back partial renames.
					for _, rb := range localstorage.CoreDataBindings {
						bk := filepath.Join(backupDir, rb.Key)
						if _, stErr := os.Stat(bk); stErr == nil {
							_ = os.Rename(bk, a.resolve(rb.Target))
						}
					}
					_ = os.RemoveAll(backupDir)
					restartServices()
					return fmt.Errorf("backup %s: %w", b.Target, err)
				}
			}
			_ = os.MkdirAll(src, b.Mode.Perm())
		}
		movedFromRoot = true
		prevBackup = backupDir
	}

	rollback := func() {
		for _, svc := range stopServices {
			_, _ = a.run(ctx, "systemctl", "stop", svc)
		}
		for _, u := range mountUnits {
			_, _ = a.run(ctx, "systemctl", "disable", "--now", u)
			uPath := a.resolve(filepath.Join("/etc/systemd/system", u))
			if oldRaw, hadOld := prevUnitContents[u]; hadOld {
				_ = os.WriteFile(uPath, oldRaw, 0o644)
			} else {
				_ = os.Remove(uPath)
			}
		}
		if movedFromRoot {
			for _, svc := range localstorage.DataMountServices {
				_ = os.Remove(a.resolve(filepath.Join("/etc/systemd/system", svc+".d", localstorage.DataMountsDropInName)))
			}
			for _, b := range localstorage.CoreDataBindings {
				bk := filepath.Join(backupDir, b.Key)
				if _, err := os.Stat(bk); err == nil {
					_ = os.RemoveAll(a.resolve(b.Target))
					_ = os.Rename(bk, a.resolve(b.Target))
				}
			}
			_ = os.RemoveAll(backupDir)
			_ = os.Remove(statePath)
		} else {
			_ = localstorage.SaveDataRootState(statePath, prevState)
		}
		_, _ = a.run(ctx, "systemctl", "daemon-reload")
		if !movedFromRoot {
			enableArgs := append([]string{"enable", "--now"}, mountUnits...)
			_, _ = a.run(ctx, "systemctl", enableArgs...)
		}
		restartServices()
	}

	// Write new bind-mount units and drop-ins.
	for _, b := range localstorage.CoreDataBindings {
		u := localstorage.MountUnitName(b.Target)
		uPath := a.resolve(filepath.Join("/etc/systemd/system", u))
		if err := os.MkdirAll(filepath.Dir(uPath), 0o755); err != nil {
			rollback()
			return err
		}
		body := localstorage.RenderBindMountUnit("oh my boot_ data bind mount ("+b.Key+")", filepath.Join(targetDir, b.Key), b.Target, mountPoint, false)
		if err := os.WriteFile(uPath, []byte(body), 0o644); err != nil {
			rollback()
			return fmt.Errorf("write mount unit %s: %w", u, err)
		}
	}
	dropIn := []byte(localstorage.RenderDataMountsDropIn())
	for _, svc := range localstorage.DataMountServices {
		dropDir := a.resolve(filepath.Join("/etc/systemd/system", svc+".d"))
		if err := os.MkdirAll(dropDir, 0o755); err != nil {
			rollback()
			return err
		}
		if err := os.WriteFile(filepath.Join(dropDir, localstorage.DataMountsDropInName), dropIn, 0o644); err != nil {
			rollback()
			return err
		}
	}

	if _, err := a.run(ctx, "systemctl", "daemon-reload"); err != nil {
		rollback()
		return fmt.Errorf("systemctl daemon-reload: %w", err)
	}
	enableArgs := append([]string{"enable", "--now"}, mountUnits...)
	if _, err := a.run(ctx, "systemctl", enableArgs...); err != nil {
		rollback()
		return fmt.Errorf("enable bind-mount units: %w", err)
	}

	newState := localstorage.DataRootState{
		DataDir:        targetDir,
		MountPoint:     mountPoint,
		FSType:         mountEntry.FSType,
		ConfiguredAt:   a.now().UTC(),
		PreviousBackup: prevBackup,
	}
	if err := localstorage.SaveDataRootState(statePath, newState); err != nil {
		rollback()
		return err
	}

	restartServices()

	if err := a.checkUpdateHealth(ctx); err != nil {
		rollback()
		return fmt.Errorf("%s: %w", a.t("Проверка здоровья после переноса не пройдена (выполнен откат)", "Health check failed after relocation (rolled back)"), err)
	}

	fmt.Fprintf(a.out(), "\n%s %s\n", a.green("✓"), a.t("Данные OMB успешно перенесены в "+targetDir+".", "OMB data successfully relocated to "+targetDir+"."))
	fmt.Fprintf(a.out(), "  %s\n", a.t("Прежние данные сохранены в "+prevBackup+". Чтобы освободить место, выполните: sudo omb relocate-data --cleanup-old", "Previous data kept in "+prevBackup+". To free space, run: sudo omb relocate-data --cleanup-old"))
	return nil
}

func (a *App) relocateStatus(ctx context.Context, statePath string) error {
	st, err := localstorage.LoadDataRootState(statePath)
	if err != nil {
		return err
	}
	a.PrintHeader(a.t("расположение данных OMB", "OMB data location"))
	if st.DataDir == "" {
		a.printKV(a.t("Каталог данных:", "Data directory:"), a.t("системный диск (по умолчанию)", "system disk (default)"))
		return nil
	}
	a.printKV(a.t("Каталог данных:", "Data directory:"), a.bold(st.DataDir))
	if st.MountPoint != "" {
		a.printKV(a.t("Раздел:", "Mount point:"), fmt.Sprintf("%s (%s)", st.MountPoint, st.FSType))
	}
	if st.PreviousBackup != "" {
		a.printKV(a.t("Резервная копия:", "Previous backup:"), st.PreviousBackup)
	}
	for _, b := range localstorage.CoreDataBindings {
		u := localstorage.MountUnitName(b.Target)
		state := "inactive"
		if a.isServiceActive(ctx, u) {
			state = a.green("active")
		}
		a.printKV("  "+b.Key+":", fmt.Sprintf("%s → %s (%s)", filepath.Join(st.DataDir, b.Key), b.Target, state))
	}
	return nil
}

func (a *App) relocateCleanupOld(statePath string, yes bool) error {
	st, err := localstorage.LoadDataRootState(statePath)
	if err != nil {
		return err
	}
	if st.PreviousBackup == "" {
		fmt.Fprintln(a.out(), a.t("Резервная копия прежних данных отсутствует.", "No previous data backup found."))
		return nil
	}
	if !yes {
		fmt.Fprintf(a.out(), "%s %s? [y/N]: ", a.t("Удалить прежнюю копию данных", "Delete previous data backup"), st.PreviousBackup)
		reader := bufio.NewReader(a.in())
		line, _ := reader.ReadString('\n')
		ans := strings.ToLower(strings.TrimSpace(line))
		if ans != "y" && ans != "yes" && ans != "д" && ans != "да" {
			fmt.Fprintln(a.out(), a.t("Удаление отменено.", "Cleanup cancelled."))
			return nil
		}
	}
	if err := os.RemoveAll(a.resolve(st.PreviousBackup)); err != nil {
		return fmt.Errorf("remove previous backup %s: %w", st.PreviousBackup, err)
	}
	st.PreviousBackup = ""
	if err := localstorage.SaveDataRootState(statePath, st); err != nil {
		return err
	}
	fmt.Fprintf(a.out(), "%s %s\n", a.green("✓"), a.t("Прежняя копия данных удалена.", "Previous data backup removed."))
	return nil
}

func (a *App) isServiceActive(ctx context.Context, unit string) bool {
	_, err := a.run(ctx, "systemctl", "is-active", "--quiet", unit)
	return err == nil
}

func (a *App) readMounts() ([]localstorage.MountEntry, error) {
	if a.ReadMounts != nil {
		return a.ReadMounts()
	}
	return localstorage.ReadProcMounts()
}

func (a *App) freeSpaceAt(path string) (uint64, error) {
	if a.FreeSpace != nil {
		return a.FreeSpace(path)
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
}

func nearestExistingDir(path string) string {
	cur := filepath.Clean(path)
	for {
		if info, err := os.Stat(cur); err == nil && info.IsDir() {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "/"
		}
		cur = parent
	}
}

func dirStats(root string) (uint64, int64, error) {
	var total uint64
	var files int64
	err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			total += uint64(info.Size())
			files++
		}
		return nil
	})
	return total, files, err
}

func defaultLchown(path string, uid, gid int) error {
	if os.Geteuid() != 0 {
		return nil
	}
	return os.Lchown(path, uid, gid)
}

func applyBindingOwnership(dir string, b localstorage.DataBinding) {
	if os.Geteuid() == 0 {
		uid, gid := -1, -1
		if b.Owner != "" {
			if u, err := user.Lookup(b.Owner); err == nil {
				if parsed, err := strconv.Atoi(u.Uid); err == nil {
					uid = parsed
				}
			}
		}
		if b.Group != "" {
			if g, err := user.LookupGroup(b.Group); err == nil {
				if parsed, err := strconv.Atoi(g.Gid); err == nil {
					gid = parsed
				}
			}
		}
		if uid >= 0 || gid >= 0 {
			_ = os.Lchown(dir, uid, gid)
		}
	}
	_ = os.Chmod(dir, b.Mode)
}

func copyTree(srcRoot, dstRoot string) error {
	return copyTreeWithChown(srcRoot, dstRoot, defaultLchown)
}

func copyTreeWithChown(srcRoot, dstRoot string, lchownFn func(path string, uid, gid int) error) error {
	preserveOwner := func(dst string, info fs.FileInfo) error {
		if lchownFn == nil {
			return nil
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return nil
		}
		return lchownFn(dst, int(st.Uid), int(st.Gid))
	}
	return filepath.WalkDir(srcRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcRoot, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(dstRoot, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
				return err
			}
			// chown must run before chmod so setgid/setuid bits are not cleared.
			if err := preserveOwner(dst, info); err != nil {
				return err
			}
			return os.Chmod(dst, info.Mode())
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			if err := os.Symlink(target, dst); err != nil {
				return err
			}
			return preserveOwner(dst, info)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
		if err := preserveOwner(dst, info); err != nil {
			return err
		}
		if err := os.Chmod(dst, info.Mode()); err != nil {
			return err
		}
		return os.Chtimes(dst, info.ModTime(), info.ModTime())
	})
}
