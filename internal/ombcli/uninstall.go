package ombcli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"omb/internal/localstorage"
	"omb/internal/setup"
)

// UninstallOptions configures `omb uninstall`.
type UninstallOptions struct {
	Yes         bool
	DryRun      bool
	KeepBackups bool
}

type uninstallPlan struct {
	DataDir             string
	HasSMBDistribution  bool
	CustomSMBFiles      []string
	FSUsers             []string
	DynamicMountUnits   []string
	DropInDirs          []string
	OMBDirsToRemove     []string
	BackupsDirWillPurge bool
}

var coreOMBServices = []string{
	"omb-control.service",
	"omb-boot.service",
	"omb-images.service",
	"omb-agent.service",
	"omb-dnsmasq.service",
	"omb-update.socket",
	"omb-update.service",
}

var coreOMBAccounts = []string{
	"omb-control",
	"omb-boot",
	"omb-images",
	"omb-iso",
}

var coreOMBDatabases = []string{
	"omb_control",
	"omb_images",
	"omb_boot",
}

var coreOMBDirs = []string{
	"/etc/omb",
	"/var/lib/omb",
	"/srv/omb",
	"/run/omb",
	"/run/omb-boot",
	"/run/omb-images",
	"/mnt/omb-smb",
	"/mnt/omb-smb-upload",
	"/mnt/omb-nfs",
	"/mnt/omb-nfs-upload",
	"/mnt/omb-local",
	"/mnt/omb-iso",
}

// Uninstall cleanly removes OMB services, mounts, nftables, Samba config,
// PostgreSQL databases/roles, system accounts, and OMB directories while
// preserving external --data-dir, attached local storage folders, and user
// /etc/samba/omb-custom.d/*.conf files.
func (a *App) Uninstall(ctx context.Context, opts UninstallOptions) error {
	if a.euid() != 0 {
		return fmt.Errorf("%s", a.t("Команда uninstall требует прав root (sudo).", "uninstall must be run as root (sudo)."))
	}

	plan := a.buildUninstallPlan(opts)
	a.printUninstallPlan(plan, opts)

	if opts.DryRun {
		fmt.Fprintln(a.out(), a.t("Режим --dry-run: никаких изменений не внесено.", "Dry-run mode: no changes were made."))
		return nil
	}

	if !opts.Yes {
		fmt.Fprintf(a.out(), "\n%s ", a.amber(a.t("Для подтверждения введите uninstall:", "Type uninstall to confirm:")))
		reader := bufio.NewReader(a.in())
		line, err := reader.ReadString('\n')
		if err != nil && strings.TrimSpace(line) == "" {
			return fmt.Errorf("%s", a.t("Удаление отменено.", "Uninstall cancelled."))
		}
		if strings.TrimSpace(line) != "uninstall" {
			return fmt.Errorf("%s", a.t("Удаление отменено.", "Uninstall cancelled."))
		}
	}

	// 1. Stop and disable core OMB services and omb-winiso@* instances.
	a.step(a.t("Остановка служб OMB…", "Stopping OMB services…"))
	for _, svc := range coreOMBServices {
		_, _ = a.run(ctx, "systemctl", "disable", "--now", svc)
	}
	if out, err := a.run(ctx, "systemctl", "list-units", "--type=service", "--all", "--no-legend", "omb-winiso@*.service"); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			fields := strings.Fields(line)
			if len(fields) > 0 && strings.HasPrefix(fields[0], "omb-winiso@") {
				_, _ = a.run(ctx, "systemctl", "disable", "--now", fields[0])
			}
		}
	}

	// 2. Stop/remove dynamic mount units and unmount any remaining managed mounts
	//    BEFORE touching /var/lib/omb, /srv/omb, or /mnt/omb-*.
	a.step(a.t("Размонтирование хранилищ и точек данных…", "Unmounting storages and data bindings…"))
	for _, unit := range plan.DynamicMountUnits {
		_, _ = a.run(ctx, "systemctl", "disable", "--now", unit)
		_ = os.Remove(a.resolve(filepath.Join("/etc/systemd/system", unit)))
	}
	for _, dir := range plan.DropInDirs {
		_ = os.Remove(filepath.Join(dir, "10-omb-data-mounts.conf"))
		_ = os.Remove(dir)
	}
	// Safety pass: explicitly unmount core data targets and submounts under /mnt/omb-*.
	for _, b := range localstorage.CoreDataBindings {
		a.tryUnmount(ctx, b.Target)
	}
	for _, mntParent := range []string{"/mnt/omb-local", "/mnt/omb-smb", "/mnt/omb-smb-upload", "/mnt/omb-nfs", "/mnt/omb-nfs-upload", "/mnt/omb-iso/profiles"} {
		a.unmountChildren(ctx, mntParent)
	}
	// Verify none of CoreDataBindings remain mounted before rm -rf.
	if a.RootDir == "" {
		for _, b := range localstorage.CoreDataBindings {
			if _, err := a.run(ctx, "mountpoint", "-q", b.Target); err == nil {
				return fmt.Errorf("%s: %s", a.t("Не удалось размонтировать точку данных; удаление прервано для защиты файлов", "Failed to unmount data binding; aborting to protect files"), b.Target)
			}
		}
	}

	// 3. Remove nftables NAT table, sysctl, and NTP drop-ins.
	a.step(a.t("Очистка сетевых правил и NTP…", "Cleaning network rules and NTP drop-ins…"))
	_, _ = a.run(ctx, "nft", "delete", "table", "ip", "omb_pxe_nat")
	_ = os.Remove(a.resolve("/etc/sysctl.d/90-omb-pxe-nat.conf"))
	a.removeGlob("/etc/chrony/sources.d/omb-*.sources")
	a.removeGlob("/etc/systemd/timesyncd.conf.d/omb-*.conf")

	// 4. Restore Samba configuration and remove OMB Samba accounts.
	a.step(a.t("Восстановление конфигурации Samba…", "Restoring Samba configuration…"))
	_, _ = a.run(ctx, "smbpasswd", "-x", "omb-iso")
	for _, u := range plan.FSUsers {
		_, _ = a.run(ctx, "smbpasswd", "-x", u)
	}
	smbDist := a.resolve(filepath.Join(a.stateDir(), "smb.conf.distribution"))
	if data, err := os.ReadFile(smbDist); err == nil {
		etcSMB := a.resolve("/etc/samba/smb.conf")
		if err := os.MkdirAll(filepath.Dir(etcSMB), 0o755); err == nil {
			_ = os.WriteFile(etcSMB, data, 0o644)
		}
	}
	_ = os.Remove(a.resolve("/etc/samba/omb-custom.d/README.txt"))
	if len(plan.CustomSMBFiles) == 0 {
		_ = os.Remove(a.resolve("/etc/samba/omb-custom.d"))
	}
	if _, err := a.run(ctx, "systemctl", "is-active", "--quiet", "smbd.service"); err == nil {
		_, _ = a.run(ctx, "systemctl", "reload", "smbd.service")
	}

	// 5. Drop PostgreSQL databases (including any leftover omb_restore_* / omb_retained_* from updates) and roles.
	a.step(a.t("Удаление баз данных и ролей PostgreSQL…", "Dropping PostgreSQL databases and roles…"))
	dbsToDrop := append([]string{}, coreOMBDatabases...)
	if out, err := a.run(ctx, "runuser", "-u", "postgres", "--", "psql", "-XAt", "-d", "postgres", "-c",
		`SELECT datname FROM pg_database WHERE datname LIKE 'omb\_restore\_%' ESCAPE '\' OR datname LIKE 'omb\_retained\_%' ESCAPE '\'`); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			name := strings.TrimSpace(line)
			if name != "" && !strings.ContainsAny(name, "\"';\\ \t\r") {
				dbsToDrop = append(dbsToDrop, name)
			}
		}
	}
	for _, db := range dbsToDrop {
		_, _ = a.run(ctx, "runuser", "-u", "postgres", "--", "psql", "-Xw", "-d", "postgres", "-c",
			fmt.Sprintf(`DROP DATABASE IF EXISTS "%s" WITH (FORCE)`, db))
	}
	for _, role := range []string{"omb-control", "omb-images", "omb-boot"} {
		_, _ = a.run(ctx, "runuser", "-u", "postgres", "--", "psql", "-Xw", "-d", "postgres", "-c",
			fmt.Sprintf(`DROP ROLE IF EXISTS "%s"`, role))
	}

	// 6. Remove system users and groups.
	a.step(a.t("Удаление системных пользователей…", "Removing system users…"))
	for _, u := range plan.FSUsers {
		_, _ = a.run(ctx, "userdel", u)
	}
	for _, u := range coreOMBAccounts {
		_, _ = a.run(ctx, "userdel", u)
		_, _ = a.run(ctx, "groupdel", u)
	}

	// 7. Remove OMB directories.
	a.step(a.t("Удаление каталогов OMB…", "Removing OMB directories…"))
	for _, dir := range coreOMBDirs {
		_ = os.RemoveAll(a.resolve(dir))
	}
	if !opts.KeepBackups {
		_ = os.RemoveAll(a.resolve("/var/backups/omb"))
	}
	_, _ = a.run(ctx, "systemctl", "daemon-reload")

	// 8. Purge Debian package if installed.
	a.step(a.t("Удаление пакета omb…", "Purging omb package…"))
	if out, err := a.runSpec(ctx, setup.CmdSpec{
		Name: "apt-get",
		Args: []string{"purge", "-y", "omb"},
		Env:  []string{"DEBIAN_FRONTEND=noninteractive"},
	}); err != nil {
		fmt.Fprintf(a.out(), "  %s %s: %v (%s)\n", a.amber("!"), a.t("Не удалось удалить пакет omb автоматически; выполните вручную: sudo apt-get purge -y omb", "Failed to purge omb package automatically; run manually: sudo apt-get purge -y omb"), err, strings.TrimSpace(string(out)))
	}

	fmt.Fprintf(a.out(), "\n%s %s\n", a.green("✓"), a.t("OMB полностью удалён с сервера.", "OMB has been cleanly removed from the server."))
	if plan.DataDir != "" {
		fmt.Fprintf(a.out(), "  %s %s\n", a.t("Внешний каталог данных сохранён:", "External data directory preserved:"), plan.DataDir)
	}
	if len(plan.CustomSMBFiles) > 0 {
		fmt.Fprintf(a.out(), "  %s /etc/samba/omb-custom.d (%d)\n", a.t("Пользовательские конфиги Samba сохранены:", "Custom Samba configs preserved:"), len(plan.CustomSMBFiles))
	}
	return nil
}

func (a *App) buildUninstallPlan(opts UninstallOptions) uninstallPlan {
	plan := uninstallPlan{
		BackupsDirWillPurge: !opts.KeepBackups,
	}
	if st, err := localstorage.LoadDataRootState(a.resolve(localstorage.DefaultDataRootStatePath)); err == nil && st.DataDir != "" {
		plan.DataDir = st.DataDir
	}
	if _, err := os.Stat(a.resolve(filepath.Join(a.stateDir(), "smb.conf.distribution"))); err == nil {
		plan.HasSMBDistribution = true
	}
	if entries, err := os.ReadDir(a.resolve("/etc/samba/omb-custom.d")); err == nil {
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".conf") {
				plan.CustomSMBFiles = append(plan.CustomSMBFiles, e.Name())
			}
		}
		sort.Strings(plan.CustomSMBFiles)
	}
	plan.FSUsers = a.discoverOMBFSUsers()
	plan.DynamicMountUnits = a.discoverDynamicMountUnits()
	plan.DropInDirs = a.discoverOMBServiceDropIns()
	for _, d := range coreOMBDirs {
		if _, err := os.Stat(a.resolve(d)); err == nil {
			plan.OMBDirsToRemove = append(plan.OMBDirsToRemove, d)
		}
	}
	return plan
}

func (a *App) printUninstallPlan(plan uninstallPlan, opts UninstallOptions) {
	a.PrintHeader(a.t("удаление OMB", "uninstall OMB"))
	fmt.Fprintln(a.out(), a.t("Будут удалены:", "Will be removed:"))
	fmt.Fprintf(a.out(), "  • %s\n", a.t("Службы systemd: omb-control, omb-boot, omb-images, omb-agent, omb-dnsmasq, omb-update, omb-winiso@*", "systemd services: omb-control, omb-boot, omb-images, omb-agent, omb-dnsmasq, omb-update, omb-winiso@*"))
	if len(plan.DynamicMountUnits) > 0 {
		fmt.Fprintf(a.out(), "  • %s (%d): %s\n", a.t("Динамические .mount-юниты", "Dynamic .mount units"), len(plan.DynamicMountUnits), strings.Join(plan.DynamicMountUnits, ", "))
	}
	fmt.Fprintf(a.out(), "  • %s: omb_control, omb_images, omb_boot\n", a.t("Базы данных и роли PostgreSQL", "PostgreSQL databases and roles"))
	usersLine := strings.Join(append(append([]string{}, coreOMBAccounts...), plan.FSUsers...), ", ")
	fmt.Fprintf(a.out(), "  • %s: %s\n", a.t("Системные пользователи", "System accounts"), usersLine)
	if len(plan.OMBDirsToRemove) > 0 {
		fmt.Fprintf(a.out(), "  • %s: %s\n", a.t("Каталоги OMB", "OMB directories"), strings.Join(plan.OMBDirsToRemove, ", "))
	}
	if plan.BackupsDirWillPurge {
		fmt.Fprintf(a.out(), "  • %s: /var/backups/omb\n", a.t("Резервные копии обновлений", "Update backups"))
	}
	if plan.HasSMBDistribution {
		fmt.Fprintf(a.out(), "  • %s\n", a.t("Samba: /etc/samba/smb.conf будет восстановлен из smb.conf.distribution", "Samba: /etc/samba/smb.conf will be restored from smb.conf.distribution"))
	}
	fmt.Fprintf(a.out(), "  • %s\n", a.t("Пакет Debian: apt-get purge -y omb", "Debian package: apt-get purge -y omb"))

	fmt.Fprintf(a.out(), "\n%s\n", a.green(a.t("Сохраняются (не удаляются):", "Preserved (NOT deleted):")))
	if plan.DataDir != "" {
		fmt.Fprintf(a.out(), "  • %s: %s\n", a.t("Внешний каталог данных (--data-dir)", "External data directory (--data-dir)"), plan.DataDir)
	}
	fmt.Fprintf(a.out(), "  • %s\n", a.t("Локальные папки, подключённые в /storages (только размонтируются)", "Local folders attached under /storages (unmounted only)"))
	if len(plan.CustomSMBFiles) > 0 {
		fmt.Fprintf(a.out(), "  • %s: %s\n", a.t("Пользовательские конфиги Samba (/etc/samba/omb-custom.d)", "Custom Samba configs (/etc/samba/omb-custom.d)"), strings.Join(plan.CustomSMBFiles, ", "))
	}
	if opts.KeepBackups {
		fmt.Fprintf(a.out(), "  • /var/backups/omb (--keep-backups)\n")
	}
}

func (a *App) step(msg string) {
	fmt.Fprintf(a.out(), "→ %s\n", msg)
}

func (a *App) discoverOMBFSUsers() []string {
	data, err := os.ReadFile(a.resolve("/etc/passwd"))
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		name, _, ok := strings.Cut(line, ":")
		if ok && strings.HasPrefix(name, "omb-fs-") {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func (a *App) discoverDynamicMountUnits() []string {
	entries, err := os.ReadDir(a.resolve("/etc/systemd/system"))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".mount") {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, "mnt-omb") ||
			strings.HasPrefix(name, "var-lib-omb-") ||
			strings.HasPrefix(name, "var-lib-omb\\x2d") ||
			name == "srv-omb-tftp.mount" {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func (a *App) discoverOMBServiceDropIns() []string {
	entries, err := os.ReadDir(a.resolve("/etc/systemd/system"))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), "omb-") && strings.HasSuffix(e.Name(), ".service.d") {
			out = append(out, a.resolve(filepath.Join("/etc/systemd/system", e.Name())))
		}
	}
	sort.Strings(out)
	return out
}

func (a *App) tryUnmount(ctx context.Context, target string) {
	if _, err := os.Stat(a.resolve(target)); err != nil {
		return
	}
	_, _ = a.run(ctx, "umount", target)
}

func (a *App) unmountChildren(ctx context.Context, parent string) {
	entries, err := os.ReadDir(a.resolve(parent))
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			_, _ = a.run(ctx, "umount", filepath.Join(parent, e.Name()))
		}
	}
}

func (a *App) removeGlob(pattern string) {
	matches, _ := filepath.Glob(a.resolve(pattern))
	for _, m := range matches {
		_ = os.Remove(m)
	}
}
