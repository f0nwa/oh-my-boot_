package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"syscall"
	"time"

	"omb/internal/agent"
	"omb/internal/boot"
	"omb/internal/localstorage"
	"omb/internal/peercred"
)

func main() {
	socket := flag.String("socket", "/run/omb/agent.sock", "local control socket")
	config := flag.String("config-path", "/etc/omb/dnsmasq.conf", "managed dnsmasq config")
	state := flag.String("state-path", "/var/lib/omb/agent/network.json", "last successful network config")
	recoveryConfig := flag.String("storage-recovery-config", "/etc/omb/storage-recovery.json", "storage recovery settings")
	hosts := flag.String("hosts-path", "/var/lib/omb/dhcp/hosts", "managed dnsmasq DHCP hosts")
	ubuntuSourceScript := flag.String("ubuntu-source-script", "/usr/local/libexec/omb-prepare-ubuntu-source", "Ubuntu source preparation helper")
	probeWrite := flag.String("probe-write", "", "probe directory writability and exit")
	flag.Parse()
	if *probeWrite != "" {
		if err := agent.ProbeWriteDir(*probeWrite); err != nil {
			log.Fatalf("probe write failed: %v", err)
		}
		os.Exit(0)
	}
	applier, err := agent.NewApplier(*config, *state, *hosts, agent.SystemRunner{})
	if err != nil {
		log.Fatal(err)
	}
	imagesUser, err := user.Lookup("omb-images")
	if err != nil {
		log.Fatal(err)
	}
	smb := &agent.SMBManager{
		CredentialsDir: "/etc/omb/smb",
		UnitDir:        "/etc/systemd/system",
		MountRoot:      "/mnt/omb-smb",
		UploadRoot:     "/mnt/omb-smb-upload",
		ImagesUID:      imagesUser.Uid,
		ImagesGID:      imagesUser.Gid,
		Systemctl:      agent.SMBCommandSystemctl{},
	}
	if updated, err := smb.EnsureIOCharsetUTF8(context.Background()); err != nil {
		log.Printf("oh my boot_: sync SMB iocharset=utf8: %v", err)
	} else if updated > 0 {
		log.Printf("oh my boot_: updated iocharset=utf8 in %d SMB mount unit(s)", updated)
	}
	nfs := &agent.NFSManager{
		ConfigDir:  "/etc/omb/nfs",
		UnitDir:    "/etc/systemd/system",
		MountRoot:  "/mnt/omb-nfs",
		UploadRoot: "/mnt/omb-nfs-upload",
		ImagesUID:  imagesUser.Uid,
		ImagesGID:  imagesUser.Gid,
		Systemctl:  agent.SMBCommandSystemctl{},
	}
	_ = os.MkdirAll(localstorage.LocalMountsRoot, 0o755)
	localMounts := &agent.LocalMountManager{
		ConfigDir:         "/etc/omb/local-mounts",
		UnitDir:           "/etc/systemd/system",
		MountRoot:         localstorage.LocalMountsRoot,
		DataRootStatePath: localstorage.DefaultDataRootStatePath,
		ImagesUID:         imagesUser.Uid,
		ImagesGID:         imagesUser.Gid,
		Systemctl:         agent.SMBCommandSystemctl{},
	}
	windows := &agent.WindowsISOManager{
		SourceRoots:      []string{"/mnt/omb-smb", "/mnt/omb-nfs", localstorage.LocalMountsRoot},
		LocalRoot:        agent.LocalISORoot,
		ConfigRoot:       "/etc/omb/winiso",
		MountRoot:        "/mnt/omb-iso/profiles",
		AssetRoot:        "/srv/omb/tftp/windows-profiles",
		BootImageRoot:    "/srv/omb/tftp/windows-boot-images",
		InstallAssetRoot: "/srv/omb/tftp/windows-install-images",
		AnswerRoot:       "/srv/omb/tftp/windows-answers",
		Systemctl:        agent.SMBCommandSystemctl{},
		WIMCommands:      agent.ExecDriverCommandRunner{},
	}
	nfs.Windows = windows
	driverManager := &agent.DriverManager{
		Root:          "/var/lib/omb/agent/drivers",
		ProfileRoot:   "/srv/omb/tftp/windows-profiles",
		BootImageRoot: windows.BootImageRoot,
		WIMRoot:       "/srv/omb/tftp/windows-driver-wims",
		ConfigRoot:    agent.DefaultDriverConfigsRoot,
	}
	if err := agent.MigrateDriverConfigsRoot(agent.LegacyDriverConfigsRoot, driverManager.ConfigRoot); err != nil {
		log.Printf("migrate windows driver configs: %v", err)
	}
	applier.WinPE = &agent.WinPEWaitUpdater{
		CustomTemplatePath:    agent.CustomWinPETemplatePath,
		DefaultTemplatePath:   agent.DefaultWinPETemplatePath,
		ProfileRoot:           windows.AssetRoot,
		InstallImageAssetRoot: windows.InstallAssetRoot,
		DriverConfigRoot:      driverManager.ConfigRoot,
		DriverLock:            driverManager.WithLock,
	}
	ubuntu := &agent.UbuntuISOManager{SourceRoots: []string{"/mnt/omb-smb", "/mnt/omb-nfs", localstorage.LocalMountsRoot}, LocalRoot: agent.LocalISORoot, AssetRoot: "/srv/omb/tftp", ScriptPath: *ubuntuSourceScript, RegistryRoot: boot.DefaultUbuntuRegistryRoot, LegacyConfigPath: "/etc/omb/boot.env", Runner: agent.ExecDriverCommandRunner{}}
	allowedUIDs, err := peercred.ResolveAllowedUIDs("root", "omb-control")
	if err != nil {
		log.Fatal(err)
	}
	listener, err := agent.ListenUnix(*socket)
	if err != nil {
		log.Fatal(err)
	}
	defer listener.Close()
	listener = peercred.RestrictListener(listener, allowedUIDs...)
	recovery := &agent.StorageRecovery{SMB: smb, NFS: nfs, Local: localMounts, Windows: windows, ConfigPath: *recoveryConfig}
	smbSessions := agent.NewSMBWatcher("/var/lib/omb/agent/smb-sessions.json")
	secureBoot := &agent.SecureBootManager{
		TFTPRoot: agent.DefaultSecureBootTFTPRoot,
		StateDir: filepath.Join(filepath.Dir(*state), "secure-boot"),
	}
	diskUsage := &agent.DiskUsageCollector{
		Roots: agent.DiskUsageRoots{
			WindowsProfiles:      windows.AssetRoot,
			WindowsBootImages:    windows.BootImageRoot,
			WindowsDriverWIMs:    driverManager.WIMRoot,
			WindowsDriverConfigs: driverManager.ConfigRoot,
			WindowsAnswers:       windows.AnswerRoot,
			UbuntuSources:        filepath.Join(ubuntu.AssetRoot, "ubuntu-sources"),
			LinuxSources:         agent.DefaultLinuxAssetRoot,
			Drivers:              driverManager.Root,
			Software:             agent.DefaultSoftwareRoot,
		},
	}
	_ = os.MkdirAll("/etc/samba/omb-custom.d", 0o755)
	_ = os.MkdirAll(agent.DefaultSoftwareRoot, 0o775)
	localSMB := &agent.LocalSMBManager{
		SMBConfPath:      "/etc/samba/smb.conf",
		UserMapPath:      "/etc/omb/samba-usermap.conf",
		NetworkStatePath: *state,
		LocalISORoot:     filepath.Join(agent.LocalISORoot, "iso"),
		OSDriversRoot:    agent.DefaultOSDriversRoot,
		SoftwareRoot:     agent.DefaultSoftwareRoot,
		CustomConfDir:    "/etc/samba/omb-custom.d",
		ControlEnvPath:   agent.DefaultControlEnvPath,
		Runner:           agent.ExecDriverCommandRunner{},
	}
	softwareMgr := &agent.SoftwareManager{
		Root:       agent.DefaultSoftwareRoot,
		OnMutation: diskUsage.Invalidate,
	}
	osDrivers := &agent.OSDriverManager{
		Root:        agent.DefaultOSDriversRoot,
		MountTarget: agent.DefaultOSDriversMountTarget,
		Runner:      agent.ExecDriverCommandRunner{},
	}
	if err := osDrivers.EnsureMount(context.Background()); err != nil {
		log.Printf("oh my boot_: ensure OS drivers bind-mount: %v", err)
	}
	applier.LocalSMB = localSMB
	applier.Autoexec = &agent.AutoexecWriter{}
	applier.NAT = agent.NewSystemNATManager()
	if err := localSMB.MigrateShareName(context.Background()); err != nil {
		log.Printf("oh my boot_: migrate Samba WinPE share name: %v", err)
	}
	if _, err := applier.MigrateWinPEShare(context.Background()); err != nil {
		log.Printf("oh my boot_: migrate WinPE scripts share name: %v", err)
	}
	if err := applier.ReconcileAutoexec(); err != nil {
		log.Printf("oh my boot_: reconcile UEFI autoexec.ipxe: %v", err)
	}
	if err := applier.ReconcileNAT(context.Background()); err != nil {
		log.Printf("oh my boot_: reconcile PXE NAT: %v", err)
	}
	handler := agent.HandlerWithNFS(agent.HandlerWithSMBSessions(agent.HandlerWithDHCPLog(agent.HandlerWithRecovery(applier, smb, windows, driverManager, recovery), agent.NewDHCPLog()), smbSessions), nfs)
	handler = agent.HandlerWithSystemTime(agent.HandlerWithDiskUsage(agent.HandlerWithUbuntuISO(handler, ubuntu), diskUsage), &agent.SystemTimeManager{})
	linuxISO := &agent.LinuxISOManager{
		SourceRoots: []string{"/mnt/omb-smb", "/mnt/omb-nfs", localstorage.LocalMountsRoot},
		LocalRoot:   agent.LocalISORoot,
		AssetRoot:   agent.DefaultLinuxAssetRoot,
		MountRoot:   agent.DefaultLinuxMountRoot,
		Systemctl:   agent.SMBCommandSystemctl{},
		OnMutation:  diskUsage.Invalidate,
	}
	handler = agent.HandlerWithLinuxISO(handler, linuxISO)
	handler = agent.HandlerWithLocalSMB(handler, localSMB)
	handler = agent.HandlerWithOSDrivers(handler, osDrivers)
	handler = agent.HandlerWithSoftware(handler, softwareMgr)
	handler = agent.HandlerWithLocalMounts(handler, localMounts)
	handler = agent.HandlerWithControlPort(handler, &agent.ControlPortManager{
		EnvPath:  agent.DefaultControlEnvPath,
		CertPath: agent.DefaultControlCertPath,
		Runner:   agent.ExecDriverCommandRunner{},
	})
	handler = agent.HandlerWithSecureBoot(handler, secureBoot)
	handler = agent.HandlerWithDataRelocate(handler, &agent.DataRelocateManager{
		OnMutation: diskUsage.Invalidate,
	})
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Recover storage mounts and Windows ISO profiles that failed, for example
	// because the NAS became reachable only after this server booted.
	go recovery.Run(ctx)
	// Follow WinPE clients on the install share to show Setup progress.
	go smbSessions.Run(ctx)
	go driverManager.WarmConfigHashes(ctx)
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	log.Printf("oh my boot_: Agent listening on %s", *socket)
	if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
