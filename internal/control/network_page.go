package control

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"unicode"

	"omb/internal/agent"
	"omb/internal/boot"
	"omb/internal/network"
)

func parseNetworkFormInt(raw string, min int) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < min {
		return -1
	}
	return v
}

func networkForm(r *http.Request) network.Config {
	mode := r.FormValue("mode")
	serverIP := r.FormValue("server_ip")
	clientAccess := strings.TrimSpace(r.FormValue("client_access"))
	var allowedSubnets []string
	if clientAccess == network.ClientAccessSubnets {
		raw := r.FormValue("allowed_client_subnets")
		if parsed, err := network.ParseAllowedSubnets(raw); err == nil {
			allowedSubnets = parsed
		} else {
			allowedSubnets = strings.FieldsFunc(raw, func(r rune) bool {
				return unicode.IsSpace(r) || r == ',' || r == ';'
			})
		}
	}
	var dhcpGateway string
	var dhcpDNS []string
	var natEnabled bool
	var natInterface string
	if mode == "full" {
		natEnabled = r.FormValue("nat_enabled") == "true"
		if natEnabled {
			natInterface = strings.TrimSpace(r.FormValue("nat_interface"))
			dhcpGateway = strings.TrimSpace(serverIP)
		} else {
			dhcpGateway = strings.TrimSpace(r.FormValue("dhcp_gateway"))
		}
		rawDNS := r.FormValue("dhcp_dns")
		if strings.TrimSpace(rawDNS) != "" {
			if parsed, err := network.ParseDHCPDNS(rawDNS); err == nil {
				dhcpDNS = parsed
			} else {
				dhcpDNS = strings.FieldsFunc(rawDNS, func(r rune) bool {
					return unicode.IsSpace(r) || r == ',' || r == ';'
				})
			}
		}
	}
	afterInstallReportDisabled := false
	if r.FormValue("after_install_report_present") == "1" || r.FormValue("after_install_report_enabled") != "" {
		afterInstallReportDisabled = r.FormValue("after_install_report_enabled") != "true"
	}
	return network.Config{
		Mode: mode, Interface: r.FormValue("interface"), ServerIP: serverIP, Subnet: r.FormValue("subnet"),
		ClientAccess:         clientAccess,
		AllowedClientSubnets: allowedSubnets,
		DHCPStart:            r.FormValue("dhcp_start"), DHCPEnd: r.FormValue("dhcp_end"),
		DHCPGateway:  dhcpGateway,
		DHCPDNS:      dhcpDNS,
		NATEnabled:   natEnabled,
		NATInterface: natInterface,
		BootURL:      r.FormValue("boot_url"), TFTPRoot: r.FormValue("tftp_root"),
		DefaultDriver:               r.FormValue("default_driver"),
		WinPETimeoutSeconds:         parseNetworkFormInt(r.FormValue("winpe_timeout"), 1),
		WinPERetrySeconds:           parseNetworkFormInt(r.FormValue("winpe_retry"), 1),
		WinPEExitAction:             strings.TrimSpace(r.FormValue("winpe_exit_action")),
		AfterInstallServerMode:      strings.TrimSpace(r.FormValue("after_install_server_mode")),
		AfterInstallPauseSeconds:    parseNetworkFormInt(r.FormValue("after_install_pause"), 1),
		AfterInstallClientUEFIFirst: r.FormValue("after_install_client_uefi_first") == "true",
		AfterInstallReportDisabled:  afterInstallReportDisabled,

		AfterInstallLocalBootWindowMinutes: parseNetworkFormInt(r.FormValue("after_install_local_boot_window"), 0),
	}
}

func bootAccessPolicyFromNetwork(c network.Config) boot.ClientAccessPolicy {
	if c.EffectiveClientAccess() == network.ClientAccessAny {
		return boot.ClientAccessPolicy{Mode: boot.AccessModeAny}
	}
	return boot.ClientAccessPolicy{
		Mode:    boot.AccessModeSubnets,
		Subnets: c.EffectiveAllowedSubnets(),
	}
}

// SyncBootAccess pushes the active network client access policy from Agent to Boot.
func (s *Server) SyncBootAccess(ctx context.Context) error {
	if s.Agent == nil || s.Boot == nil {
		return nil
	}
	cfg, err := s.Agent.Config(ctx)
	if err != nil || cfg.Subnet == "" {
		return err
	}
	return s.Boot.SetAccess(ctx, bootAccessPolicyFromNetwork(cfg))
}

func networkConfirmation(token string, c network.Config) string {
	payload, _ := json.Marshal(c)
	sum := sha256.Sum256(append([]byte("omb-network-confirm:"+token+":"), payload...))
	return hex.EncodeToString(sum[:])
}

func (s *Server) checkedNetwork(c network.Config) error {
	if !s.AllowedInterfaces[c.Interface] {
		return fmt.Errorf("интерфейс не разрешён для PXE")
	}
	ips, err := InterfaceIPs(c.Interface)
	if err != nil {
		return err
	}
	return ValidateNetworkTarget(c, s.AllowedInterfaces, ips)
}

func (s *Server) hasPreparingWinPEAssets(ctx context.Context) (bool, error) {
	if s.Store == nil {
		return false, nil
	}
	configs, err := s.Store.DriverConfigs(ctx)
	if err != nil {
		return false, err
	}
	for _, cfg := range configs {
		if cfg.State == "preparing" {
			return true, nil
		}
	}
	profiles, err := s.Store.WindowsProfiles(ctx)
	if err != nil {
		return false, err
	}
	for _, p := range profiles {
		if p.State == "preparing" {
			return true, nil
		}
	}
	return false, nil
}

func (s *Server) syncWinPEDriverScripts(ctx context.Context, updates []agent.DriverScriptUpdate) error {
	if len(updates) == 0 || s.Store == nil {
		return nil
	}
	syncer, ok := s.Store.(interface {
		SyncWinPEDriverScripts(context.Context, []agent.DriverScriptUpdate) (string, error)
	})
	if !ok {
		return nil
	}
	// The WinPE sync also saves and republishes the active menu version.
	s.menuMu.Lock()
	defer s.menuMu.Unlock()
	activeScript, err := syncer.SyncWinPEDriverScripts(ctx, updates)
	if err != nil {
		return err
	}
	if activeScript != "" && s.Boot != nil {
		if _, err := s.Boot.Publish(ctx, []byte(activeScript)); err != nil {
			return err
		}
	}
	return nil
}

// SyncWinPEShare migrates legacy \\<IP>\ombisos paths in WinPE scripts via the
// Agent and reconciles driver-config checksums and menu versions in Control if
// any script changed or drifted from the database.
func (s *Server) SyncWinPEShare(ctx context.Context) error {
	if s.Agent == nil || s.Store == nil {
		return nil
	}
	updates, err := s.Agent.MigrateWinPEShare(ctx)
	if err != nil {
		return err
	}
	if len(updates) == 0 {
		return nil
	}
	needsSync := false
	for _, u := range updates {
		if u.OldSHA != u.NewSHA {
			needsSync = true
			break
		}
	}
	if !needsSync {
		configs, err := s.Store.DriverConfigs(ctx)
		if err != nil {
			return err
		}
		byID := make(map[int64]DriverConfig, len(configs))
		for _, cfg := range configs {
			byID[cfg.ID] = cfg
		}
		for _, u := range updates {
			if cfg, ok := byID[u.ConfigID]; ok && cfg.State == "ready" && cfg.Build.ScriptSHA256 != u.NewSHA {
				needsSync = true
				break
			}
		}
	}
	if !needsSync {
		return nil
	}
	// Update driver-config and menu_versions checksums in DB without
	// republishing menu.ipxe to omb-boot during startup: offline-deploy.sh
	// verifies that the published PXE menu SHA-256 stays unchanged across
	// package upgrades. Clients load omb-setup.cmd directly from disk.
	syncer, ok := s.Store.(interface {
		SyncWinPEDriverScripts(context.Context, []agent.DriverScriptUpdate) (string, error)
	})
	if !ok {
		return nil
	}
	_, err = syncer.SyncWinPEDriverScripts(ctx, updates)
	return err
}

func (s *Server) networkPage(w http.ResponseWriter, r *http.Request) {
	data := pageData{Info: requestInfo(r), Message: r.URL.Query().Get("message"), AttentionPolicy: s.machineAttentionPolicy(r.Context())}
	if s.Agent != nil {
		c, err := s.Agent.Config(r.Context())
		if err == nil {
			data.Network = c
			data.HasNetwork = true
			data.UplinkInterfaces = HostUplinkInterfaces(c.Interface, c.NATInterface)
		}
	}
	render(w, "network", data)
}

func (s *Server) networkPreview(w http.ResponseWriter, r *http.Request) {
	c := networkForm(r)
	if err := s.checkedNetwork(c); err != nil {
		http.Error(w, "Недопустимая конфигурация: "+err.Error(), 400)
		return
	}
	data := pageData{Info: requestInfo(r), Network: c, Confirmation: networkConfirmation(requestInfo(r).Token, c)}
	if s.Agent != nil {
		old, err := s.Agent.Config(r.Context())
		if err == nil {
			data.OldNetwork = old
		}
	}
	render(w, "network_preview", data)
}

const networkApplyEventKey = "task:network:apply"

func (s *Server) networkApply(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	actor := info.User
	cfg := networkForm(r)
	ctx := r.Context()
	expected := networkConfirmation(info.Token, cfg)
	if subtle.ConstantTimeCompare([]byte(expected), []byte(r.FormValue("confirmation"))) != 1 {
		writeFormOperationError(w, r, http.StatusForbidden, "Нужно подтвердить изменения")
		return
	}
	if err := s.checkedNetwork(cfg); err != nil {
		_ = s.Store.Audit(ctx, actor.ID, "network.apply", "denied", cfg.Interface)
		writeFormOperationError(w, r, http.StatusBadRequest, "Недопустимая конфигурация: "+err.Error())
		return
	}
	if s.Agent == nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Network Agent недоступен")
		return
	}
	runner := s.ops().runner
	if runner.LaneBusy("network") {
		writeFormOperationError(w, r, http.StatusConflict, "Настройки PXE-сети уже применяются")
		return
	}
	if status, err := s.checkNetworkApplyReadiness(ctx, actor.ID); err != nil {
		writeFormOperationError(w, r, status, err.Error())
		return
	}
	id, duplicate, err := runner.Enqueue(TaskRequest{
		Lane: "network", DedupKey: "network:apply", Kind: "network_apply", Category: "network",
		Title: "Применение настроек PXE-сети", Author: actor.Username, Permission: "network",
		EventKey: networkApplyEventKey, EventLink: "/network",
		Run: func(ctx context.Context, progress *TaskProgress) (TaskResult, error) {
			return s.applyNetworkOperation(ctx, cfg, actor.ID, progress)
		},
	})
	if err != nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Не удалось поставить операцию в очередь")
		return
	}
	if duplicate {
		writeFormOperationError(w, r, http.StatusConflict, "Настройки PXE-сети уже применяются")
		return
	}
	writeAsyncAccepted(w, r, "/network", "Применение настроек PXE-сети запущено в фоне", id, s.ops())
}

func (s *Server) checkNetworkApplyReadiness(ctx context.Context, actorID int64) (int, error) {
	if busy, err := s.hasPreparingWinPEAssets(ctx); err != nil {
		return http.StatusServiceUnavailable, errors.New("Не удалось проверить активные сборки WinPE")
	} else if busy {
		_ = s.Store.Audit(ctx, actorID, "network.apply", "conflict", "winpe preparing")
		return http.StatusConflict, errors.New("Нельзя изменять параметры WinPE во время подготовки образов или драйверов")
	}
	return 0, nil
}

func (s *Server) applyNetworkOperation(ctx context.Context, c network.Config, actorID int64, progress *TaskProgress) (TaskResult, error) {
	return s.applyNetworkOperationWithSource(ctx, c, actorID, 0, progress)
}

func (s *Server) applyNetworkOperationWithSource(ctx context.Context, c network.Config, actorID int64, restoredFrom int64, progress *TaskProgress) (TaskResult, error) {
	if err := s.checkedNetwork(c); err != nil {
		_ = s.Store.Audit(ctx, actorID, "network.apply", "denied", c.Interface)
		return TaskResult{}, fmt.Errorf("Недопустимая конфигурация: %w", err)
	}
	if _, err := s.checkNetworkApplyReadiness(ctx, actorID); err != nil {
		return TaskResult{}, err
	}
	var prevCfg *network.Config
	if cur, cerr := s.Agent.Config(ctx); cerr == nil {
		cp := cur
		prevCfg = &cp
	}
	progress.SetStage("apply", "Применение настроек PXE-сети")
	updates, err := s.Agent.ApplyWithWinPE(ctx, c)
	if err == nil && s.Boot != nil {
		progress.SetStage("boot_sync", "Синхронизация настроек загрузки")
		err = s.Boot.SetAccess(ctx, bootAccessPolicyFromNetwork(c))
	}
	if err == nil && s.Boot != nil {
		err = s.SyncBootAfterInstall(ctx)
	}
	if err == nil {
		progress.SetStage("winpe", "Синхронизация скриптов WinPE")
		err = s.syncWinPEDriverScripts(ctx, updates)
	}
	result := "ok"
	if err != nil {
		result = "error"
	}
	_ = s.Store.Audit(ctx, actorID, "network.apply", result, fmt.Sprintf("mode=%s interface=%s subnet=%s client_access=%s dhcp_gateway=%s dhcp_dns=%s nat_enabled=%t nat_interface=%s winpe_timeout=%d winpe_retry=%d winpe_exit_action=%s after_install_server=%s after_install_pause=%d after_install_window=%d after_install_client=%t after_install_report=%t", c.Mode, c.Interface, c.Subnet, c.EffectiveClientAccess(), c.EffectiveDHCPGateway(), strings.Join(c.DHCPDNS, ","), c.NATEnabled, c.NATInterface, c.EffectiveWinPETimeout(), c.EffectiveWinPERetry(), c.EffectiveWinPEExitAction(), c.EffectiveAfterInstallServerMode(), c.EffectiveAfterInstallPause(), c.EffectiveAfterInstallLocalBootWindow(), c.AfterInstallClientUEFIFirst, c.EffectiveAfterInstallReportEnabled()))
	if err != nil {
		return TaskResult{}, err
	}
	s.recordNetworkRevisionAfterApply(ctx, actorID, prevCfg, c, restoredFrom)
	s.resolveSystemEventsByKey(ctx, networkApplyEventKey)
	return TaskResult{Detail: fmt.Sprintf("Обновлено скриптов WinPE: %d", len(updates))}, nil
}

// Network comparison helpers for preview diff highlighting

func (p pageData) NetworkChangedMode() bool {
	return p.OldNetwork.Mode != p.Network.Mode
}

func (p pageData) NetworkChangedInterface() bool {
	return p.OldNetwork.Interface != p.Network.Interface
}

func (p pageData) NetworkChangedServerIP() bool {
	return p.OldNetwork.ServerIP != p.Network.ServerIP
}

func (p pageData) NetworkChangedSubnet() bool {
	return p.OldNetwork.Subnet != p.Network.Subnet
}

func (p pageData) NetworkChangedClientAccess() bool {
	return p.OldNetwork.EffectiveClientAccess() != p.Network.EffectiveClientAccess() ||
		!reflect.DeepEqual(p.OldNetwork.AllowedClientSubnets, p.Network.AllowedClientSubnets)
}

func (p pageData) AllowedClientSubnetsText() string {
	return strings.Join(p.Network.AllowedClientSubnets, "\n")
}

func (p pageData) OldAllowedClientSubnetsText() string {
	return strings.Join(p.OldNetwork.AllowedClientSubnets, ", ")
}

func (p pageData) NewAllowedClientSubnetsText() string {
	return strings.Join(p.Network.AllowedClientSubnets, ", ")
}

func (p pageData) NetworkChangedDefaultDriver() bool {
	oldSNP := p.OldNetwork.DefaultDriver == "snp"
	newSNP := p.Network.DefaultDriver == "snp"
	return oldSNP != newSNP
}

func (p pageData) NetworkChangedWinPETimeout() bool {
	return p.OldNetwork.EffectiveWinPETimeout() != p.Network.EffectiveWinPETimeout()
}

func (p pageData) NetworkChangedWinPERetry() bool {
	return p.OldNetwork.EffectiveWinPERetry() != p.Network.EffectiveWinPERetry()
}

func (p pageData) NetworkChangedWinPEExitAction() bool {
	return p.OldNetwork.EffectiveWinPEExitAction() != p.Network.EffectiveWinPEExitAction()
}

func (p pageData) NetworkChangedAfterInstallServer() bool {
	return p.OldNetwork.EffectiveAfterInstallServerMode() != p.Network.EffectiveAfterInstallServerMode()
}

func (p pageData) NetworkChangedAfterInstallPause() bool {
	return p.OldNetwork.EffectiveAfterInstallPause() != p.Network.EffectiveAfterInstallPause()
}

func (p pageData) NetworkChangedAfterInstallWindow() bool {
	return p.OldNetwork.EffectiveAfterInstallLocalBootWindow() != p.Network.EffectiveAfterInstallLocalBootWindow()
}

func (p pageData) NetworkChangedAfterInstallClient() bool {
	return p.OldNetwork.AfterInstallClientUEFIFirst != p.Network.AfterInstallClientUEFIFirst
}

func (p pageData) NetworkChangedAfterInstallReport() bool {
	return p.OldNetwork.EffectiveAfterInstallReportEnabled() != p.Network.EffectiveAfterInstallReportEnabled()
}

func (p pageData) NetworkChangedDHCPPool() bool {
	return p.OldNetwork.DHCPStart != p.Network.DHCPStart || p.OldNetwork.DHCPEnd != p.Network.DHCPEnd
}

func (p pageData) DHCPDNSText() string {
	return strings.Join(p.Network.DHCPDNS, ", ")
}

func (p pageData) OldDHCPDNSText() string {
	return strings.Join(p.OldNetwork.DHCPDNS, ", ")
}

func (p pageData) NewDHCPDNSText() string {
	return strings.Join(p.Network.DHCPDNS, ", ")
}

func (p pageData) NetworkChangedDHCPGateway() bool {
	return p.OldNetwork.EffectiveDHCPGateway() != p.Network.EffectiveDHCPGateway()
}

func (p pageData) NetworkChangedDHCPDNS() bool {
	return !reflect.DeepEqual(p.OldNetwork.DHCPDNS, p.Network.DHCPDNS)
}

func (p pageData) NetworkChangedNAT() bool {
	return p.OldNetwork.NATEnabled != p.Network.NATEnabled || p.OldNetwork.NATInterface != p.Network.NATInterface
}

func (p pageData) NetworkChangedBootURL() bool {
	return p.OldNetwork.BootURL != p.Network.BootURL
}

func (p pageData) NetworkChangedTFTPRoot() bool {
	return p.OldNetwork.TFTPRoot != p.Network.TFTPRoot
}

func (p pageData) NetworkChangesCount() int {
	count := 0
	if p.NetworkChangedMode() {
		count++
	}
	if p.NetworkChangedInterface() {
		count++
	}
	if p.NetworkChangedServerIP() {
		count++
	}
	if p.NetworkChangedSubnet() {
		count++
	}
	if p.NetworkChangedClientAccess() {
		count++
	}
	if p.NetworkChangedDefaultDriver() {
		count++
	}
	if p.NetworkChangedWinPETimeout() {
		count++
	}
	if p.NetworkChangedWinPERetry() {
		count++
	}
	if p.NetworkChangedWinPEExitAction() {
		count++
	}
	if p.NetworkChangedAfterInstallServer() {
		count++
	}
	if p.NetworkChangedAfterInstallPause() {
		count++
	}
	if p.NetworkChangedAfterInstallWindow() {
		count++
	}
	if p.NetworkChangedAfterInstallClient() {
		count++
	}
	if p.NetworkChangedDHCPPool() {
		count++
	}
	if p.NetworkChangedDHCPGateway() {
		count++
	}
	if p.NetworkChangedDHCPDNS() {
		count++
	}
	if p.NetworkChangedNAT() {
		count++
	}
	if p.OldNetwork.BootURL != "" && p.NetworkChangedBootURL() {
		count++
	}
	if p.OldNetwork.TFTPRoot != "" && p.NetworkChangedTFTPRoot() {
		count++
	}
	return count
}
