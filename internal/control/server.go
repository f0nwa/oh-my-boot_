package control

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"omb/internal/agent"
	"omb/internal/apiconnector"
	"omb/internal/boot"
	"omb/internal/drivers"
	"omb/internal/images"
	"omb/internal/mailclient"
	"omb/internal/update"
)

type Storage interface {
	FileServerStore
	SaveAnswerCheck(context.Context, AnswerCheck) error
	UpdateAnswerCheck(context.Context, AnswerCheck, User) (AnswerCheck, error)
	DeleteAnswerCheck(context.Context, string, int64, int64, User) (AnswerCheck, error)
	LatestAnswerChecks(context.Context) ([]AnswerCheck, error)
	LatestAnswerChecksByProfile(context.Context) ([]AnswerCheck, error)
	AnswerCheckHistory(context.Context, string, int64, int64) ([]AnswerCheck, error)
	SetUserLanguage(context.Context, int64, string) error
	SetUserTheme(context.Context, int64, string) error
	ChangeOwnPassword(context.Context, int64, string, string, string) (string, error)
	Login(context.Context, string, string) (User, string, error)
	Session(context.Context, string) (User, error)
	Logout(context.Context, string) error
	Audit(context.Context, int64, string, string, string) error
	AuditList(context.Context) ([]AuditEvent, error)
	AuditPaged(context.Context, int, int64) ([]AuditEvent, bool, error)
	Users(context.Context) ([]User, error)
	CreateUser(context.Context, string, string, string) error
	CreateUserWithPolicy(context.Context, string, string, string, string, int, bool) error
	ChangeUser(context.Context, int64, int64, string, bool) error
	DeleteUser(context.Context, int64, int64) (string, error)
	ResetPassword(context.Context, int64, string) error
	ResetPasswordWithOptions(context.Context, int64, string, bool) error
	PasswordPolicy(context.Context) (PasswordPolicy, error)
	SetPasswordPolicy(context.Context, PasswordPolicy) error
	SetUserPasswordPolicy(context.Context, int64, int64, string, int, *bool) error
	MenuVersions(context.Context) ([]MenuVersion, error)
	MenuByID(context.Context, int64) (MenuVersion, error)
	SaveActiveMenu(context.Context, int64, MenuVersion) error
	SaveMenuPublication(context.Context, int64, MenuVersion, MenuDraft) error
	MenuDraft(context.Context) (MenuDraft, bool, error)
	SaveMenuDraft(context.Context, MenuDraft) error
	BootProfiles(context.Context) ([]BootProfile, error)
	Installations(context.Context) ([]Installation, error)
	CreateInstallation(context.Context, Installation) (Installation, error)
	UpdateInstallation(context.Context, Installation) error
	DeleteInstallation(context.Context, int64) error
	CreateUbuntuAutoinstall(context.Context, UbuntuAutoinstallFile) (UbuntuAutoinstallFile, error)
	UpdateUbuntuAutoinstall(context.Context, UbuntuAutoinstallFile) (UbuntuAutoinstallFile, error)
	UbuntuAutoinstalls(context.Context) ([]UbuntuAutoinstallSummary, error)
	UbuntuAutoinstall(context.Context, int64) (UbuntuAutoinstallFile, error)
	SetUbuntuAutoinstallMetadata(context.Context, int64, string, string) error
	CreateWindowsProfile(context.Context, WindowsProfileSource) (WindowsProfile, error)
	WindowsProfile(context.Context, int64) (WindowsProfile, error)
	WindowsProfiles(context.Context) ([]WindowsProfile, error)
	SetWindowsProfileResult(context.Context, int64, string, string, string) error
	SetWindowsProfileWIMInfo(context.Context, int64, agent.WindowsWIMInfo) error
	DeleteWindowsProfile(context.Context, int64) error
	CreateWindowsAnswer(context.Context, WindowsAnswerVariant) (WindowsAnswerVariant, error)
	UpdateWindowsAnswer(context.Context, WindowsAnswerVariant) (WindowsAnswerVariant, error)
	SetWindowsAnswerState(context.Context, int64, string, string) error
	WindowsAnswers(context.Context) ([]WindowsAnswerVariant, error)
	WindowsAnswer(context.Context, int64) (WindowsAnswerVariant, error)
	DeleteWindowsAnswer(context.Context, int64) error
	SetWindowsAnswerMetadata(context.Context, int64, string, string) error
	SetWindowsAnswerWipesDisk(context.Context, int64, bool) error
	CreateDriverPackage(context.Context, drivers.Inventory, string, string) (bool, error)
	UpdateDriverPackageMetadata(context.Context, string, string, string) error
	DeleteDriverPackage(context.Context, string) error
	DriverPackages(context.Context) ([]DriverPackage, error)
	CreateDriverConfig(context.Context, DriverConfig) (DriverConfig, error)
	DriverConfigs(context.Context) ([]DriverConfig, error)
	DriverConfig(context.Context, int64) (DriverConfig, error)
	SetDriverConfigTitle(context.Context, int64, string) error
	SetDriverConfigResult(context.Context, int64, string, agent.DriverBuildResult, string) error
	DeleteDriverConfig(context.Context, int64) error
}

type ImagesAPI interface {
	Catalog(context.Context) (images.Catalog, error)
	Folders(context.Context, int64) ([]string, error)
	UploadISO(context.Context, int64, string, string, io.Reader, int64) (images.UploadResult, error)
	Scan(context.Context, int64) error
	CreateSMB(context.Context, images.ManagedStorageInput) (images.Storage, error)
	MarkSMBError(context.Context, int64) error
	MarkSMBScanError(context.Context, int64) error
	DeleteSMB(context.Context, int64) error
	CreateNFS(context.Context, images.NFSStorageInput) (images.Storage, error)
	UpdateNFSVersion(context.Context, int64, string) error
	SetNFSUploads(context.Context, int64, bool) error
	MarkNFSError(context.Context, int64) error
	MarkNFSScanError(context.Context, int64) error
	DeleteNFS(context.Context, int64) error
	CreateLocalDir(context.Context, images.LocalDirStorageInput) (images.Storage, error)
	DeleteLocalDir(context.Context, int64) error
	RenameStorage(context.Context, int64, string) error
	DeleteImage(context.Context, int64, string) error
	CatalogSettings(context.Context) (images.CatalogSettings, error)
	SetCatalogSettings(context.Context, images.CatalogSettings) (images.CatalogSettings, error)
	StartMigration(ctx context.Context, sourceStorageID int64, path string, targetStorageID int64) (*images.MigrationJob, error)
	ListMigrations(ctx context.Context) ([]*images.MigrationJob, error)
	GetMigration(ctx context.Context, id string) (*images.MigrationJob, error)
	CancelMigration(ctx context.Context, id string) error
	FailMigration(ctx context.Context, id, errMsg string) error
	CommitDeleteSource(ctx context.Context, id string) error
}

type SMBMountAPI interface {
	Mount(context.Context, string, string, string, string, string, string, string) error
	EnableUpload(context.Context, string, string, string, string) error
	Remove(context.Context, string) error
}

type NFSMountAPI interface {
	MountNFS(ctx context.Context, key, server, exportPath, version string) (bool, error)
	EnableNFSUpload(ctx context.Context, key, server, exportPath, version string) error
	CheckNFSUpload(ctx context.Context, key string) (bool, error)
	RemoveNFS(ctx context.Context, key string) error
}

type LocalMountAPI interface {
	LocalDisks(ctx context.Context) (agent.LocalDisksResponse, error)
	MountLocalDir(ctx context.Context, req agent.LocalMountRequest) (agent.LocalMountResult, error)
	RemoveLocalDir(ctx context.Context, key string) error
}

type WindowsISOAPI interface {
	PrepareWindowsISO(context.Context, agent.WindowsISORequest) (agent.WindowsISOResult, error)
	CheckWindowsISO(context.Context, agent.WindowsISORequest) (agent.WindowsISOResult, error)
	RebindWindowsISO(context.Context, agent.WindowsISORequest) (agent.WindowsISOResult, error)
}

type UbuntuISOAPI interface {
	InspectUbuntuISO(context.Context, agent.WindowsISORequest) (agent.UbuntuISOInspection, error)
	PrepareUbuntuISO(context.Context, agent.UbuntuISORequest) error
	RebindUbuntuISO(context.Context, agent.UbuntuISORequest) error
}

type WindowsAnswerAPI interface {
	PrepareWindowsAnswer(context.Context, agent.WindowsAnswerRequest) error
	CheckWindowsAnswer(context.Context, agent.WindowsAnswerCheck) error
}

type DriverPackageAPI interface {
	ImportDriverPackage(context.Context, io.Reader, int64) (drivers.Inventory, error)
	CheckDriverPackage(context.Context, string) error
}

type DriverPackageExportAPI interface {
	ExportDriverPackages(context.Context, []agent.DriverExportItem) (io.ReadCloser, error)
}

type DriverConfigAPI interface {
	PrepareDriverConfig(context.Context, agent.DriverBuildRequest) (agent.DriverBuildResult, error)
	CheckDriverConfig(context.Context, agent.DriverBuildCheck) error
}

type AssetCleanupAPI interface {
	RemoveDriverPackage(context.Context, string) error
	RemoveWindowsProfile(context.Context, int64) error
	RemoveWindowsAnswer(context.Context, int64) error
	RemoveDriverConfig(context.Context, int64, string, bool) error
	DriverConfigWIMKey(context.Context, int64) (string, error)
}

type MenuReader interface {
	CurrentMenu(context.Context) ([]byte, error)
}

type DiskUsageAPI interface {
	DiskUsage(context.Context) (agent.DiskUsageReport, error)
}

type Server struct {
	BootDrivers       BootDriverSync
	driverMu          sync.Mutex
	Store             Storage
	Boot              *BootClient
	DeletionMenu      MenuReader
	Agent             *AgentClient
	SMBDisconnect     SMBSessionDisconnectAPI
	TransferCancel    BootTransferCancelAPI
	BootMaintenance   BootMaintenanceAPI
	DiskUsage         DiskUsageAPI
	Images            ImagesAPI
	SMB               SMBMountAPI
	NFS               NFSMountAPI
	LocalMounts       LocalMountAPI
	DataRelocate      DataRelocateAPI
	WindowsISO        WindowsISOAPI
	WindowsWIM        WindowsWIMAPI
	UbuntuISO         UbuntuISOAPI
	UbuntuReadiness   UbuntuReadiness
	UbuntuSource      UbuntuSourceAPI
	WindowsAnswers    WindowsAnswerAPI
	DriverPackages    DriverPackageAPI
	DriverExport      DriverPackageExportAPI
	DriverConfigs     DriverConfigAPI
	OSDrivers         OSDriverAPI
	OSDriverStats     boot.OSDriverStatsReader
	Software          SoftwareAPI
	Cleanup           AssetCleanupAPI
	StorageRecovery   StorageRecoveryAPI
	SystemTime        SystemTimeAPI
	ControlPort       ControlPortAPI
	SecureBoot        SecureBootAgentAPI
	LocalSMB          LocalSMBAPI
	SFTPServer        *LocalSFTPServer
	Secrets           *SecretBox
	SecretsKeyPath    string
	ExternalChecker   ExternalAuthChecker
	MailSendFunc      func(context.Context, mailclient.Config, mailclient.Message) (mailclient.SendResult, error)
	DeviceAPISendFunc func(context.Context, apiconnector.ClientConfig, string, string, []byte, time.Time) (apiconnector.SendResult, error)
	deviceAPIWorker   *DeviceSyncWorker
	secretsMu         sync.Mutex
	extAuthCache      externalAuthCache
	ListenAddr        string
	AllowedInterfaces map[string]bool
	BootBaseURL       string
	ReleaseInfoPath   string
	Release           *ReleaseInfo
	releaseOnce       sync.Once
	releaseCached     ReleaseInfo
	SysMon            *SystemMonitor
	menuMu            sync.Mutex
	draftMu           sync.Mutex
	smbMu             sync.Mutex
	nfsMu             sync.Mutex
	localDirMu        sync.Mutex
	migrationMu       sync.Mutex
	bookCache         machineBookCache
	machineImports    *machineImportStash
	windowsMu         sync.Mutex
	localID           atomic.Int64
	ubuntuCacheMu     sync.Mutex
	ubuntuCache       *ubuntuReadinessCache
	authorsCache      resourceAuthorsCache
	navBadgesCache    navBadgeCache
	urlDownloadsOnce  sync.Once
	urlDownloads      *URLDownloadManager
	urlDownloadClient func(insecureTLS bool, timeout time.Duration) *http.Client
	prepareQueueOnce  sync.Once
	prepareQueue      *InstallPrepareManager
	inspectQueueOnce  sync.Once
	inspectQueue      *ImageInspectManager
	opsOnce           sync.Once
	opsCenter         *OperationCenter
	updateClient        *http.Client
	totpLimiter         totpRateLimiter
	driverExportSemOnce sync.Once
	driverExportSem     chan struct{}
}

type requestContext struct {
	User           User
	Token          string
	CSRF           string
	Path           string
	Draft          draftSummary
	NavBadges      map[string]navBadge
	OpsSummary     OperationsHeaderSummary
	PasswordPolicy PasswordPolicy
	PasswordState  PasswordState
	Release        ReleaseInfo
}

func (s *Server) releaseInfo() ReleaseInfo {
	if s.Release != nil {
		return NormalizeReleaseInfo(*s.Release)
	}
	s.releaseOnce.Do(func() {
		s.releaseCached = LoadReleaseInfo(s.ReleaseInfoPath)
	})
	return s.releaseCached
}

func (s *Server) SetDeviceAPIWorker(w *DeviceSyncWorker) {
	if s == nil {
		return
	}
	s.deviceAPIWorker = w
}

func (s *Server) WakeDeviceAPIWorker() {
	if s == nil || s.deviceAPIWorker == nil {
		return
	}
	s.deviceAPIWorker.Wake()
}

type ctxKey struct{}

func (s *Server) Handler() http.Handler {
	if s.machineImports == nil {
		s.machineImports = &machineImportStash{}
	}
	if s.SysMon == nil {
		s.SysMon = NewSystemMonitor(nil)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /answers/{kind}/{id}/checks", s.protect("view", s.answerCheckHistory))
	mux.HandleFunc("POST /answers/{kind}/{id}/checks", s.protect("images", s.answerCheckRecord))
	mux.HandleFunc("POST /answers/{kind}/{id}/checks/{check_id}/edit", s.protect("images", s.answerCheckEdit))
	mux.HandleFunc("POST /answers/{kind}/{id}/checks/{check_id}/delete", s.protect("images", s.answerCheckDelete))
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("GET /login/2fa", s.login2FAPage)
	mux.HandleFunc("POST /login/2fa", s.login2FASubmit)
	mux.HandleFunc("GET /auth/oidc/login", s.oidcLogin)
	mux.HandleFunc("GET /auth/oidc/callback", s.oidcCallback)
	mux.HandleFunc("POST /auth/oidc/backchannel-logout", s.oidcBackChannelLogout)
	mux.HandleFunc("POST /logout", s.protect("view", s.logout))
	mux.HandleFunc("POST /settings/language", s.protect("view", s.setLanguage))
	mux.HandleFunc("POST /settings/theme", s.protect("view", s.setTheme))
	mux.HandleFunc("GET /account", s.protect("view", s.accountPage))
	mux.HandleFunc("POST /account/password", s.protect("view", withPageErrors(s.accountPage, s.accountPassword)))
	mux.HandleFunc("POST /account/file-password", s.protect("view", withPageErrors(s.accountPage, s.accountFilePassword)))
	mux.HandleFunc("POST /account/2fa/begin", s.protect("view", s.account2FABegin))
	mux.HandleFunc("POST /account/2fa/enable", s.protect("view", s.account2FAEnable))
	mux.HandleFunc("POST /account/2fa/disable", s.protect("view", withPageErrors(s.accountPage, s.account2FADisable)))
	mux.HandleFunc("POST /account/2fa/recovery-codes", s.protect("view", s.account2FARecoveryCodes))
	mux.HandleFunc("POST /account/2fa/revoke-trusted", s.protect("view", withPageErrors(s.accountPage, s.account2FARevokeTrusted)))
	mux.HandleFunc("GET /setup-2fa", s.protect("view", s.setup2FAPage))
	mux.HandleFunc("GET /change-password", s.protect("view", s.changePasswordPage))
	mux.HandleFunc("POST /change-password", s.protect("view", withPageErrors(s.changePasswordPage, s.changePasswordSubmit)))
	mux.HandleFunc("GET /assets/password.js", s.passwordScript)
	mux.HandleFunc("GET /assets/login.js", loginScript)
	mux.HandleFunc("GET /assets/login-2fa.js", login2FAScript)
	mux.HandleFunc("GET /assets/infinite-scroll.js", infiniteScrollScript)
	mux.HandleFunc("GET /assets/live-refresh.js", liveRefreshScript)
	mux.HandleFunc("GET /assets/async-block.js", asyncBlockScript)
	mux.HandleFunc("GET /assets/account.js", accountScript)
	mux.HandleFunc("GET /assets/sha-chip.js", shaChipScript)
	mux.HandleFunc("GET /assets/notice.js", noticeScript)
	mux.HandleFunc("GET /assets/style.css", stylesheet)
	mux.HandleFunc("GET /assets/fonts/{name}", fontFile)
	mux.HandleFunc("GET /favicon.ico", brandFile)
	mux.HandleFunc("GET /assets/favicon.svg", brandFile)
	mux.HandleFunc("GET /assets/apple-touch-icon.png", brandFile)
	mux.HandleFunc("GET /{$}", s.protect("view", s.nowPage))
	mux.HandleFunc("GET /installations", s.protect("view", s.installationsPage))
	mux.HandleFunc("GET /installations/prepare/status", s.protect("view", s.installationsPrepareStatus))
	mux.HandleFunc("POST /installations/prepare/{id}/cancel", s.protect("images", s.installationsPrepareCancel))
	mux.HandleFunc("POST /installations/prepare/{id}/dismiss", s.protect("images", s.installationsPrepareDismiss))
	mux.HandleFunc("GET /assets/download-search.js", downloadSearchScript)
	mux.HandleFunc("GET /assets/now.js", nowScript)
	mux.HandleFunc("GET /assets/network.js", networkScript)
	mux.HandleFunc("GET /assets/users.js", usersScript)
	mux.HandleFunc("GET /assets/integrations.js", integrationsScript)
	mux.HandleFunc("GET /assets/storages.js", storagesScript)
	mux.HandleFunc("GET /assets/operations.js", operationsScript)
	mux.HandleFunc("GET /assets/operation-forms.js", operationFormsScript)
	mux.HandleFunc("GET /assets/answers.js", answersScript)
	mux.HandleFunc("GET /assets/events.js", eventsScript)
	mux.HandleFunc("GET /assets/row-menu.js", rowMenuScript)
	mux.HandleFunc("GET /assets/bulk-select.js", bulkSelectScript)
	mux.HandleFunc("GET /assets/maintenance.js", maintenanceScript)
	mux.HandleFunc("GET /assets/system.js", systemScript)
	mux.HandleFunc("GET /certificates", s.protect("view", s.secureBootPage))
	mux.HandleFunc("GET /certificates/secure-boot/cert.cer", s.protect("view", s.secureBootDownloadCER))
	mux.HandleFunc("GET /certificates/secure-boot/cert.esl", s.protect("view", s.secureBootDownloadESL))
	mux.HandleFunc("GET /certificates/secure-boot/cert.pem", s.protect("view", s.secureBootDownloadPEM))
	mux.HandleFunc("GET /certificates/secure-boot/kit.zip", s.protect("view", s.secureBootDownloadKit))
	mux.HandleFunc("GET /certificates/secure-boot/archive/{id}/cert.cer", s.protect("view", s.secureBootArchiveDownloadCER))
	mux.HandleFunc("GET /certificates/secure-boot/csr.pem", s.protect("admin", s.secureBootDownloadCSR))
	mux.HandleFunc("POST /certificates/secure-boot/generate", s.protect("admin", withPageErrors(s.secureBootPage, s.secureBootGenerate)))
	mux.HandleFunc("POST /certificates/secure-boot/csr", s.protect("admin", withPageErrors(s.secureBootPage, s.secureBootCreateCSR)))
	mux.HandleFunc("POST /certificates/secure-boot/csr/complete", s.protect("admin", withPageErrors(s.secureBootPage, s.secureBootCompleteCSR)))
	mux.HandleFunc("POST /certificates/secure-boot/csr/cancel", s.protect("admin", withPageErrors(s.secureBootPage, s.secureBootCancelCSR)))
	mux.HandleFunc("POST /certificates/secure-boot/import", s.protect("admin", withPageErrors(s.secureBootPage, s.secureBootImport)))
	mux.HandleFunc("POST /certificates/secure-boot/resign", s.protect("admin", withPageErrors(s.secureBootPage, s.secureBootResign)))
	mux.HandleFunc("POST /certificates/secure-boot/disable", s.protect("admin", withPageErrors(s.secureBootPage, s.secureBootDisable)))
	mux.HandleFunc("POST /certificates/secure-boot/archive/{id}/activate", s.protect("admin", withPageErrors(s.secureBootPage, s.secureBootArchiveActivate)))
	mux.HandleFunc("POST /certificates/secure-boot/archive/{id}/delete", s.protect("admin", withPageErrors(s.secureBootPage, s.secureBootArchiveDelete)))
	mux.HandleFunc("GET /assets/secure-boot.js", secureBootScript)
	mux.HandleFunc("GET /assets/admin-confirm.js", adminConfirmScript)
	mux.HandleFunc("GET /search", s.protect("view", s.searchPage))
	mux.HandleFunc("GET /assets/search.js", searchScript)
	mux.HandleFunc("GET /wiki", s.protect("view", s.wikiHome))
	mux.HandleFunc("GET /wiki/{slug}", s.protect("view", s.wikiArticle))
	mux.HandleFunc("GET /assets/wiki.js", wikiScript)
	mux.HandleFunc("GET /installations/new", s.protect("images", s.installationNewPage))
	mux.HandleFunc("POST /installations", s.protect("images", withPageErrors(s.installationNewPage, s.installationCreate)))
	mux.HandleFunc("GET /installations/{id}/edit", s.protect("images", s.installationNewPage))
	mux.HandleFunc("GET /installations/{id}/revisions/{version}/restore-check", s.protect("images", s.installationRevisionRestoreCheck))
	mux.HandleFunc("POST /installations/{id}/revisions/{version}/restore", s.protect("images", s.installationRevisionRestore))
	mux.HandleFunc("GET /assets/installation-history.js", installationHistoryScript)
	mux.HandleFunc("POST /installations/{id}", s.protect("images", withPageErrors(s.installationNewPage, s.installationCreate)))
	mux.HandleFunc("POST /installations/{id}/prepare", s.protect("images", withPageErrors(s.installationsPage, s.installationPrepare)))
	mux.HandleFunc("POST /installations/{id}/delete", s.protect("delete", withPageErrors(s.installationsPage, s.installationDelete)))
	mux.HandleFunc("POST /installations/{id}/remove-delete", s.protect("delete", withPageErrors(s.installationsPage, s.installationRemoveDelete)))
	mux.HandleFunc("POST /installations/menu-batch", s.protect("menu", withPageErrors(s.installationsPage, s.installationsMenuBatch)))
	mux.HandleFunc("POST /installations/delete-batch", s.protect("delete", withPageErrors(s.installationsPage, s.installationsDeleteBatch)))
	mux.HandleFunc("GET /assets/installation-form.js", installationFormScript)
	mux.HandleFunc("POST /installations/{key}/add", s.protect("menu", withPageErrors(s.installationsPage, s.installationAdd)))
	mux.HandleFunc("GET /events", s.protect("view", s.eventsPage))
	mux.HandleFunc("GET /events/content", s.protect("view", s.eventsContent))
	mux.HandleFunc("GET /events/services", s.protect("view", s.eventsServices))
	mux.HandleFunc("GET /events/journal", s.protect("delete", s.eventsJournal))
	mux.HandleFunc("GET /events/machines/by-mac", s.protect("view", s.machineByMACPage))
	mux.HandleFunc("POST /events/machines/by-mac/dhcp-ignore", s.protect("network", withPageErrors(s.machineByMACPage, s.machineDHCPIgnoreByMAC)))
	mux.HandleFunc("GET /events/machines/{id}", s.protect("view", s.machinePage))
	mux.HandleFunc("GET /events/machines/{id}/install-report.json", s.protect("view", s.machineInstallReportJSON))
	mux.HandleFunc("POST /events/machines/{id}/mail-report", s.protect("images", s.machineMailReport))
	mux.HandleFunc("POST /events/machines/{id}/send-api", s.protect("images", s.machineSendDeviceAPI))
	mux.HandleFunc("GET /events/machines/{id}/install-reports/{report_id}", s.protect("view", s.machineInstallReportByID))
	mux.HandleFunc("POST /events/machines/{id}/network-driver", s.protect("images", withPageErrors(s.machinePage, s.machineNetworkDriver)))
	mux.HandleFunc("POST /events/machines/{id}/mark-adapter", s.protect("images", withPageErrors(s.machinePage, s.machineMarkSharedAdapter)))
	mux.HandleFunc("POST /events/machines/{id}/dhcp-ignore", s.protect("network", withPageErrors(s.machinePage, s.machineDHCPIgnore)))
	mux.HandleFunc("POST /events/machines/{id}/local-boot", s.protect("images", withPageErrors(s.machinePage, s.machineLocalBoot)))
	mux.HandleFunc("POST /events/machines/{id}/attention/ack", s.protect("images", s.machineAttentionAck))
	mux.HandleFunc("POST /machines/attention-policy", s.protect("admin", s.machineAttentionPolicySave))
	mux.HandleFunc("POST /events/machines/{id}/edit", s.protect("images", withPageErrors(s.machinePage, s.machineEdit)))
	mux.HandleFunc("POST /events/machines/{id}/history/clear", s.protect("admin", withPageErrors(s.machinePage, s.machineHistoryClear)))
	mux.HandleFunc("POST /events/machines/{id}/delete", s.protect("delete", withPageErrors(s.machinePage, s.machineDelete)))
	mux.HandleFunc("POST /sessions/smb/disconnect", s.protect("images", withPageErrors(s.nowPage, s.disconnectSMBSession)))
	mux.HandleFunc("POST /sessions/http/cancel", s.protect("images", withPageErrors(s.nowPage, s.cancelHTTPTransfer)))
	mux.HandleFunc("POST /maintenance/enable", s.protect("network", withPageErrors(s.storagesPage, s.maintenanceEnable)))
	mux.HandleFunc("POST /maintenance/disable", s.protect("network", withPageErrors(s.storagesPage, s.maintenanceDisable)))
	mux.HandleFunc("POST /events/retention", s.protect("delete", withPageErrors(s.eventsPage, s.journalRetention)))
	mux.HandleFunc("POST /events/clear", s.protect("delete", withPageErrors(s.eventsPage, s.journalClear)))
	mux.HandleFunc("POST /events/system/resolve", s.protect("delete", withPageErrors(s.eventsPage, s.systemEventsResolve)))
	mux.HandleFunc("POST /events/system/clear", s.protect("delete", withPageErrors(s.eventsPage, s.systemEventsClear)))
	mux.HandleFunc("GET /machines", s.protect("view", s.machinesPage))
	mux.HandleFunc("POST /machines", s.protect("images", withPageErrors(s.machinesPage, s.machineAdd)))
	mux.HandleFunc("POST /machines/{id}", s.protect("images", withPageErrors(s.machinesPage, s.machineTableEdit)))
	mux.HandleFunc("POST /machines/{id}/delete", s.protect("delete", withPageErrors(s.machinesPage, s.machineTableDelete)))
	mux.HandleFunc("POST /machines/driver-batch", s.protect("images", withPageErrors(s.machinesPage, s.machinesDriverBatch)))
	mux.HandleFunc("POST /machines/delete-batch", s.protect("delete", withPageErrors(s.machinesPage, s.machinesDeleteBatch)))
	mux.HandleFunc("GET /assets/machines.js", machinesScript)
	mux.HandleFunc("GET /assets/machine-page.js", machinePageScript)
	mux.HandleFunc("GET /machines.csv", s.protect("view", s.machinesCSV))
	mux.HandleFunc("GET /machine-rules", s.protect("view", s.macRulesPage))
	mux.HandleFunc("POST /machine-rules", s.protect("images", withPageErrors(s.macRulesPage, s.macRuleAdd)))
	mux.HandleFunc("POST /machine-rules/{id}", s.protect("images", withPageErrors(s.macRulesPage, s.macRuleEdit)))
	mux.HandleFunc("POST /machine-rules/{id}/delete", s.protect("delete", withPageErrors(s.macRulesPage, s.macRuleDelete)))
	mux.HandleFunc("POST /machine-rules/delete-batch", s.protect("delete", withPageErrors(s.macRulesPage, s.macRulesDeleteBatch)))
	mux.HandleFunc("POST /machines/import", s.protect("images", withPageErrors(s.machinesPage, s.machineImportPreview)))
	mux.HandleFunc("POST /machines/import-apply", s.protect("images", withPageErrors(s.machinesPage, s.machineImportApply)))
	mux.HandleFunc("GET /network", s.protect("view", s.networkPage))
	mux.HandleFunc("POST /network/preview", s.protect("network", s.networkPreview))
	mux.HandleFunc("POST /network/apply", s.protect("network", s.networkApply))
	mux.HandleFunc("GET /network/revisions", s.protect("network", s.networkRevisionsList))
	mux.HandleFunc("POST /network/revisions/{version}/restore", s.protect("network", s.networkRevisionRestore))
	mux.HandleFunc("GET /assets/network-history.js", networkHistoryScript)
	mux.HandleFunc("GET /menu", s.protect("view", s.menuPage))
	mux.HandleFunc("GET /menu/versions", s.protect("view", s.menuVersions))
	mux.HandleFunc("POST /menu/versions/clear", s.protect("admin", withPageErrors(s.menuPage, s.menuVersionsClear)))
	mux.HandleFunc("POST /menu/publish", s.protect("menu", withPageErrors(s.menuPage, s.menuPublish)))
	mux.HandleFunc("POST /menu/rollback", s.protect("menu", withPageErrors(s.menuPage, s.menuRollback)))
	mux.HandleFunc("POST /menu/local-timer", s.protect("menu", withPageErrors(s.menuPage, s.menuLocalTimer)))
	mux.HandleFunc("POST /menu/items/{key}/default", s.protect("menu", withPageErrors(s.menuPage, s.menuSetDefault)))
	mux.HandleFunc("POST /menu/diagnostics", s.protect("menu", withPageErrors(s.menuPage, s.menuDiagnostics)))
	mux.HandleFunc("POST /menu/discard", s.protect("menu", withPageErrors(s.menuPage, s.menuDiscard)))
	mux.HandleFunc("POST /menu/items/{key}/restore", s.protect("menu", withPageErrors(s.menuPage, s.installationAdd)))
	mux.HandleFunc("POST /menu/order", s.protect("menu", withPageErrors(s.menuPage, s.menuOrder)))
	mux.HandleFunc("GET /assets/menu-order.js", menuOrderScript)
	mux.HandleFunc("POST /menu/items/{key}/move", s.protect("menu", withPageErrors(s.menuPage, s.menuItemMove)))
	mux.HandleFunc("POST /menu/items/{key}/remove", s.protect("menu", withPageErrors(s.menuPage, s.menuItemRemove)))
	mux.HandleFunc("POST /menu/items/remove-batch", s.protect("menu", withPageErrors(s.menuPage, s.menuItemsRemoveBatch)))
	mux.HandleFunc("POST /menu/items/{key}/title", s.protect("menu", withPageErrors(s.menuPage, s.menuItemRename)))
	mux.HandleFunc("GET /users", s.protect("users", s.usersPage))
	mux.HandleFunc("POST /users/create", s.protect("users", s.userCreate))
	mux.HandleFunc("POST /users/change", s.protect("users", withPageErrors(s.usersPage, s.userChange)))
	mux.HandleFunc("POST /users/delete", s.protect("users", withPageErrors(s.usersPage, s.userDelete)))
	mux.HandleFunc("POST /users/reset-password", s.protect("users", s.userResetPassword))
	mux.HandleFunc("POST /users/reset-2fa", s.protect("users", withPageErrors(s.usersPage, s.usersReset2FA)))
	mux.HandleFunc("POST /users/password-policy", s.protect("users", withPageErrors(s.usersPage, s.usersPasswordPolicy)))
	mux.HandleFunc("POST /users/user-password-policy", s.protect("users", withPageErrors(s.usersPage, s.userPasswordPolicy)))
	mux.HandleFunc("POST /users/file-access", s.protect("admin", withPageErrors(s.usersPage, s.userFileAccessSave)))
	mux.HandleFunc("GET /integrations", s.protect("admin", s.integrationsPage))
	mux.HandleFunc("POST /integrations/ldap/save", s.protect("admin", s.integrationLDAPSave))
	mux.HandleFunc("POST /integrations/ldap/test", s.protect("admin", s.integrationLDAPTest))
	mux.HandleFunc("POST /integrations/ldap/toggle", s.protect("admin", s.integrationLDAPToggle))
	mux.HandleFunc("POST /integrations/keycloak/save", s.protect("admin", s.integrationKeycloakSave))
	mux.HandleFunc("POST /integrations/keycloak/test", s.protect("admin", s.integrationKeycloakTest))
	mux.HandleFunc("POST /integrations/keycloak/toggle", s.protect("admin", s.integrationKeycloakToggle))
	mux.HandleFunc("POST /integrations/mail/save", s.protect("admin", s.integrationMailSave))
	mux.HandleFunc("POST /integrations/mail/test", s.protect("admin", s.integrationMailTest))
	mux.HandleFunc("POST /integrations/mail/toggle", s.protect("admin", s.integrationMailToggle))
	mux.HandleFunc("GET /integrations/mail/deliveries", s.protect("admin", s.integrationMailDeliveries))
	mux.HandleFunc("POST /integrations/device-api/save", s.protect("admin", s.integrationDeviceAPISave))
	mux.HandleFunc("POST /integrations/device-api/test", s.protect("admin", s.integrationDeviceAPITest))
	mux.HandleFunc("POST /integrations/device-api/toggle", s.protect("admin", s.integrationDeviceAPIToggle))
	mux.HandleFunc("POST /integrations/device-api/sync-all", s.protect("admin", s.integrationDeviceAPISyncAll))
	mux.HandleFunc("POST /integrations/device-api/outbox/{id}/retry", s.protect("admin", s.integrationDeviceAPIRetry))
	mux.HandleFunc("GET /integrations/device-api/deliveries", s.protect("admin", s.integrationDeviceAPIDeliveries))
	mux.HandleFunc("GET /audit", s.protect("users", s.auditPage))
	mux.HandleFunc("GET /images", s.protect("view", s.imagesPage))
	mux.HandleFunc("GET /ubuntu-autoinstall/new", s.protect("images", s.ubuntuAutoinstallNew))
	mux.HandleFunc("POST /ubuntu-autoinstall/upload", s.protect("images", withPageErrors(s.answersPage, s.ubuntuAutoinstallUpload)))
	mux.HandleFunc("POST /ubuntu-autoinstall/preview", s.protect("images", s.ubuntuAutoinstallPreview))
	mux.HandleFunc("POST /ubuntu-autoinstall/preview/download", s.protect("images", s.ubuntuAutoinstallPreviewDownload))
	mux.HandleFunc("POST /ubuntu-autoinstall", s.protect("images", s.ubuntuAutoinstallSave))
	mux.HandleFunc("GET /ubuntu-autoinstall/{id}", s.protect("view", s.ubuntuAutoinstallFile))
	mux.HandleFunc("GET /ubuntu-autoinstall/{id}/download", s.protect("view", s.ubuntuAutoinstallFile))
	mux.HandleFunc("GET /ubuntu-autoinstall/{id}/copy", s.protect("images", s.ubuntuAutoinstallFile))
	mux.HandleFunc("POST /ubuntu-autoinstall/{id}/delete", s.protect("delete", withPageErrors(s.answersPage, s.ubuntuAutoinstallDelete)))
	mux.HandleFunc("GET /linux-answers/new", s.protect("images", s.linuxAnswerNewPage))
	mux.HandleFunc("POST /linux-answers", s.protect("images", s.createLinuxAnswer))
	mux.HandleFunc("GET /linux-answers/{id}/edit", s.protect("view", s.linuxAnswerEditPage))
	mux.HandleFunc("POST /linux-answers/{id}", s.protect("images", s.updateLinuxAnswer))
	mux.HandleFunc("POST /linux-answers/{id}/delete", s.protect("delete", s.deleteLinuxAnswer))
	mux.HandleFunc("GET /linux-answers/{id}/download", s.protect("view", s.downloadLinuxAnswer))
	mux.HandleFunc("POST /answers/delete-batch", s.protect("delete", withPageErrors(s.answersPage, s.answersDeleteBatch)))
	mux.HandleFunc("GET /answers", s.protect("view", s.answersPage))
	mux.HandleFunc("POST /answers/{kind}/{id}/metadata", s.protect("images", withPageErrors(s.answersPage, s.answerMetadata)))
	mux.HandleFunc("GET /storages", s.protect("view", s.storagesPage))
	mux.HandleFunc("GET /system", s.protect("view", s.systemPage))
	mux.HandleFunc("POST /system/time", s.protect("network", withPageErrors(s.systemPage, s.systemTimeUpdate)))
	mux.HandleFunc("POST /system/web-port", s.protect("network", s.systemWebPortUpdate))
	mux.HandleFunc("GET /api/system/metrics", s.protect("view", s.systemMetricsAPI))
	mux.HandleFunc("GET /api/system/update", s.protect("admin", s.systemUpdateStatus))
	mux.HandleFunc("GET /api/system/update/log", s.protect("admin", s.systemUpdateLog))
	mux.HandleFunc(updateUploadRoute, s.protect("admin", s.systemUpdateUpload))
	mux.HandleFunc(updateInstallRoute, s.protect("admin", s.systemUpdateInstall))
	mux.HandleFunc(updateCheckRoute, s.protect("admin", s.systemUpdateCheck))
	mux.HandleFunc(updateFetchRoute, s.protect("admin", s.systemUpdateFetch))
	mux.HandleFunc("POST /answers/{id}/inspect", s.protect("images", withPageErrors(s.answersPage, s.windowsAnswerInspect)))
	mux.HandleFunc("GET /answers/editor", s.protect("view", s.answerEditorNew))
	mux.HandleFunc("GET /answers/{id}/edit", s.protect("view", s.answerEditorEdit))
	mux.HandleFunc("GET /answers/{id}/download", s.protect("view", s.windowsAnswerDownload))
	mux.HandleFunc("POST /answers/editor", s.protect("view", s.answerEditorPost))
	mux.HandleFunc("POST /answers/editor/save", s.protect("images", s.answerEditorSave))
	mux.HandleFunc("GET /assets/answer_editor.js", answerEditorScript)
	mux.HandleFunc("GET /assets/ubuntu_autoinstall_editor.js", ubuntuAutoinstallEditorScript)
	mux.HandleFunc("GET /assets/codemirror.bundle.js", codeMirrorBundleScript)
	mux.HandleFunc("GET /assets/code-editor.js", codeEditorScript)
	mux.HandleFunc("GET /assets/post-scripts.js", postScriptsScript)
	mux.HandleFunc("GET /assets/script-history.js", scriptHistoryScript)
	mux.HandleFunc("GET /assets/linux-answer-editor.js", linuxAnswerEditorScript)
	mux.HandleFunc("GET /assets/entity-history.js", entityHistoryScript)
	mux.HandleFunc("GET /history/{scope}", s.protect("view", s.entityHistoryAPI))
	mux.HandleFunc("GET /scripts", s.protect("view", s.postScriptsPage))
	mux.HandleFunc("GET /api/post-scripts", s.protect("view", s.postScriptsAPI))
	mux.HandleFunc("POST /scripts/save", s.protect("images", s.postScriptSave))
	mux.HandleFunc("POST /scripts/{id}/delete", s.protect("delete", s.postScriptDelete))
	mux.HandleFunc("POST /scripts/{id}/sync", s.protect("images", s.postScriptSync))
	mux.HandleFunc("POST /scripts/{id}/sync-batches/{batch_id}/rollback", s.protect("images", s.postScriptSyncBatchRollback))
	mux.HandleFunc("GET /script-revisions/{kind}/{id}", s.protect("view", s.scriptRevisionsList))
	mux.HandleFunc("GET /script-revisions/{kind}/{id}/{version}", s.protect("view", s.scriptRevisionDetail))
	mux.HandleFunc("POST /script-revisions/{kind}/{id}/restore", s.protect("images", s.scriptRevisionRestore))
	mux.HandleFunc("POST /answers/upload", s.protect("images", withPageErrors(s.answersPage, s.windowsAnswerUpload)))
	mux.HandleFunc("GET /drivers", s.protect("view", s.driversPage))
	mux.HandleFunc("GET /drivers/packages/export", s.protect("images", withPageErrors(s.driversPage, s.driverPackagesExportAll)))
	mux.HandleFunc("POST /drivers/packages/export", s.protect("images", withPageErrors(s.driversPage, s.driverPackagesExportBatch)))
	mux.HandleFunc("GET /drivers/packages/{sha}/export", s.protect("images", withPageErrors(s.driversPage, s.driverPackageExportOne)))
	mux.HandleFunc("POST /drivers/packages/{sha}/metadata", s.protect("images", withPageErrors(s.driversPage, s.driverPackageUpdateMetadata)))
	mux.HandleFunc("POST /drivers/packages/{sha}/delete", s.protect("delete", withPageErrors(s.driversPage, s.driverPackageDelete)))
	mux.HandleFunc("POST /drivers/packages/delete-batch", s.protect("delete", withPageErrors(s.driversPage, s.driverPackagesDeleteBatch)))
	mux.HandleFunc("POST /drivers/import", s.protect("images", s.driversImport))
	mux.HandleFunc("POST /drivers/configs/{id}/title", s.protect("images", withPageErrors(s.driversPage, s.driverConfigRename)))
	mux.HandleFunc("POST /drivers/configs/{id}/delete", s.protect("delete", withPageErrors(s.driversPage, s.driverConfigDelete)))
	mux.HandleFunc("POST /drivers/configs/delete-batch", s.protect("delete", withPageErrors(s.driversPage, s.driverConfigsDeleteBatch)))
	mux.HandleFunc("GET /drivers/compare", s.protect("view", s.driverCompareJSON))
	mux.HandleFunc("POST /drivers/compare/delete", s.protect("delete", s.driverCompareDelete))
	mux.HandleFunc("GET /drivers/os/export", s.protect("images", s.osDriversExportAll))
	mux.HandleFunc("POST /drivers/os/export", s.protect("images", s.osDriversExportBatch))
	mux.HandleFunc("GET /drivers/os/{id}", s.protect("view", s.osDriverPackPage))
	mux.HandleFunc("GET /drivers/os/{id}/export", s.protect("images", s.osDriverPackExportOne))
	mux.HandleFunc("GET /drivers/os/{id}/contents", s.protect("view", s.osDriverPackContents))
	mux.HandleFunc("POST /drivers/os/scan", s.protect("images", s.osDriversScan))
	mux.HandleFunc("POST /drivers/os/create", s.protect("images", s.osDriverPackCreate))
	mux.HandleFunc("POST /drivers/os/import", s.protect("images", s.osDriversImport))
	mux.HandleFunc("POST /drivers/os/toggle-batch", s.protect("images", s.osDriversToggleBatch))
	mux.HandleFunc("POST /drivers/os/{id}/toggle", s.protect("images", s.osDriverPackToggle))
	mux.HandleFunc("POST /drivers/os/{id}/items/add", s.protect("images", s.osDriverPackAddItems))
	mux.HandleFunc("POST /drivers/os/{id}/items/create-folder", s.protect("images", s.osDriverPackCreateFolder))
	mux.HandleFunc("POST /drivers/os/{id}/items/toggle", s.protect("images", s.osDriverPackToggleItem))
	mux.HandleFunc("POST /drivers/os/{id}/items/rename", s.protect("images", s.osDriverPackRenameItem))
	mux.HandleFunc("POST /drivers/os/{id}/items/delete", s.protect("delete", s.osDriverPackDeleteItems))
	mux.HandleFunc("POST /drivers/os/{id}/infs/delete", s.protect("delete", s.osDriverPackDeleteINFs))
	mux.HandleFunc("POST /drivers/os/{id}/infs/move", s.protect("images", s.osDriverPackMoveINFs))
	mux.HandleFunc("POST /drivers/os/{id}/metadata", s.protect("images", s.osDriverPackUpdateMetadata))
	mux.HandleFunc("POST /drivers/os/{id}/delete", s.protect("delete", s.osDriverPackDelete))
	mux.HandleFunc("GET /assets/upload-dock.js", uploadDockScript)
	mux.HandleFunc("GET /assets/driver-upload.js", s.driverUploadScript)
	mux.HandleFunc("GET /assets/os-drivers.js", s.osDriversScript)
	mux.HandleFunc("GET /assets/driver-compare.js", s.driverCompareScript)
	mux.HandleFunc("GET /software", s.protect("view", s.softwarePage))
	mux.HandleFunc("GET /software/new", s.protect("menu", s.softwareNewPage))
	mux.HandleFunc("POST /software/create", s.protect("menu", s.softwareCreate))
	mux.HandleFunc("POST /software/sync", s.protect("menu", s.softwareSyncDisk))
	mux.HandleFunc("POST /software/delete-batch", s.protect("delete", s.softwareDeleteBatch))
	mux.HandleFunc("POST /software-bundles/create", s.protect("menu", s.softwareBundleCreate))
	mux.HandleFunc("POST /software-bundles/{id}/edit", s.protect("menu", s.softwareBundleUpdate))
	mux.HandleFunc("POST /software-bundles/{id}/delete", s.protect("delete", s.softwareBundleDelete))
	mux.HandleFunc("POST /software-bundles/delete-batch", s.protect("delete", s.softwareBundleDeleteBatch))
	mux.HandleFunc("GET /software/{id}", s.protect("view", s.softwareDetailPage))
	mux.HandleFunc("POST /software/{id}/update", s.protect("menu", s.softwareUpdate))
	mux.HandleFunc("POST /software/{id}/upload", s.protect("menu", s.softwareUpload))
	mux.HandleFunc("POST /software/{id}/scan", s.protect("menu", s.softwareRescanOne))
	mux.HandleFunc("POST /software/{id}/files/delete", s.protect("menu", s.softwareDeleteEntry))
	mux.HandleFunc("GET /software/{id}/export", s.protect("view", s.softwareExport))
	mux.HandleFunc("POST /software/{id}/delete", s.protect("delete", s.softwareDelete))
	mux.HandleFunc("GET /assets/software.js", s.softwareScript)
	mux.HandleFunc("GET /images/storages/{id}/folders", s.protect("view", s.imagesFolders))
	mux.HandleFunc("POST /images/upload/{id}", s.protect("images", s.imagesUpload))
	mux.HandleFunc("POST /images/url/probe", s.protect("images", s.imagesURLProbe))
	mux.HandleFunc("POST /images/url/download", s.protect("images", s.imagesURLDownloadStart))
	mux.HandleFunc("GET /images/url/downloads", s.protect("view", s.imagesURLDownloadsList))
	mux.HandleFunc("POST /images/url/downloads/{id}/cancel", s.protect("images", s.imagesURLDownloadCancel))
	mux.HandleFunc("POST /images/url/downloads/{id}/dismiss", s.protect("images", s.imagesURLDownloadDismiss))
	mux.HandleFunc("GET /images/hash-index/status", s.protect("view", s.imagesHashIndexStatus))
	mux.HandleFunc("GET /assets/hash-index.js", s.hashIndexScript)
	mux.HandleFunc("GET /assets/iso-upload.js", s.isoUploadScript)
	mux.HandleFunc("GET /assets/image-delete.js", imageDeleteScript)
	mux.HandleFunc("GET /assets/image-migrate.js", imageMigrateScript)
	mux.HandleFunc("POST /images/scan", s.protect("images", withPageErrors(s.storagesPage, s.imagesScan)))
	mux.HandleFunc("POST /images/delete", s.protect("delete", withPageErrors(s.imagesPage, s.imageDelete)))
	mux.HandleFunc("POST /images/delete-batch", s.protect("delete", withPageErrors(s.imagesPage, s.imageDeleteBatch)))
	mux.HandleFunc("POST /images/migrate", s.protect("delete", withPageErrors(s.imagesPage, s.imageMigrate)))
	mux.HandleFunc("GET /api/operations", s.protect("view", s.apiOperations))
	mux.HandleFunc("POST /api/operations/{id}/cancel", s.protect("images", s.apiOperationCancel))
	mux.HandleFunc("GET /api/images/migrations", s.protect("view", s.imageMigrationsAPI))
	mux.HandleFunc("POST /images/migrate/{id}/cancel", s.protect("delete", s.imageMigrateCancel))
	mux.HandleFunc("GET /assets/iso-check.js", isoCheckScript)
	mux.HandleFunc("GET /images/inspect/status", s.protect("view", s.imagesInspectStatus))
	mux.HandleFunc("POST /images/inspect/{id}/cancel", s.protect("images", s.imagesInspectCancel))
	mux.HandleFunc("POST /images/inspect/{id}/dismiss", s.protect("images", s.imagesInspectDismiss))
	mux.HandleFunc("GET /assets/image-details.js", imageDetailsScript)
	mux.HandleFunc("POST /images/name", s.protect("images", withPageErrors(s.imagesPage, s.imageNameSave)))
	mux.HandleFunc("POST /images/iso/inspect", s.protect("images", withPageErrors(s.imagesPage, s.inspectISO)))
	mux.HandleFunc("POST /images/boot/inspect", s.protect("images", withPageErrors(s.imagesPage, s.inspectBootWIM)))
	mux.HandleFunc("POST /images/boot/rename", s.protect("images", withPageErrors(s.imagesPage, s.renameBootWIM)))
	mux.HandleFunc("POST /images/boot/delete", s.protect("delete", withPageErrors(s.imagesPage, s.deleteBootWIM)))
	mux.HandleFunc("POST /images/boot/delete-batch", s.protect("delete", withPageErrors(s.imagesPage, s.deleteBootWIMBatch)))
	mux.HandleFunc("POST /images/install/inspect", s.protect("images", withPageErrors(s.imagesPage, s.inspectInstallWIM)))
	mux.HandleFunc("POST /images/install/rename", s.protect("images", withPageErrors(s.imagesPage, s.renameInstallWIM)))
	mux.HandleFunc("POST /images/install/delete", s.protect("delete", withPageErrors(s.imagesPage, s.deleteInstallWIM)))
	mux.HandleFunc("POST /images/install/delete-batch", s.protect("delete", withPageErrors(s.imagesPage, s.deleteInstallWIMBatch)))
	mux.HandleFunc("POST /images/windows-profiles/{id}/delete", s.protect("delete", withPageErrors(s.imagesPage, s.windowsProfileDelete)))
	mux.HandleFunc("POST /images/windows-answers/{id}/delete", s.protect("delete", withPageErrors(s.answersPage, s.windowsAnswerDelete)))
	mux.HandleFunc("POST /images/smb", s.protect("smb", withPageErrors(s.storagesPage, s.imagesSMBCreate)))
	mux.HandleFunc("POST /images/smb/{id}/retry", s.protect("smb", withPageErrors(s.storagesPage, s.imagesSMBRetry)))
	mux.HandleFunc("POST /images/storage-recovery", s.protect("smb", withPageErrors(s.storagesPage, s.storageRecoverySettings)))
	mux.HandleFunc("POST /images/storage-recovery/run", s.protect("smb", withPageErrors(s.storagesPage, s.storageRecoveryRun)))
	mux.HandleFunc("POST /images/smb/{id}/remove", s.protect("smb", withPageErrors(s.storagesPage, s.imagesSMBRemove)))
	mux.HandleFunc("POST /images/nfs", s.protect("nfs", withPageErrors(s.storagesPage, s.imagesNFSCreate)))
	mux.HandleFunc("POST /images/nfs/{id}/retry", s.protect("nfs", withPageErrors(s.storagesPage, s.imagesNFSRetry)))
	mux.HandleFunc("POST /images/nfs/{id}/remove", s.protect("nfs", withPageErrors(s.storagesPage, s.imagesNFSRemove)))
	mux.HandleFunc("GET /api/storages/local-disks", s.protect("admin", s.apiLocalDisks))
	mux.HandleFunc("GET /api/storages/relocate-info", s.protect("admin", s.apiRelocateInfo))
	mux.HandleFunc("POST /storages/relocate", s.protect("admin", withPageErrors(s.storagesPage, s.storagesRelocateStart)))
	mux.HandleFunc("POST /storages/relocate/cleanup-old", s.protect("admin", withPageErrors(s.storagesPage, s.storagesRelocateCleanupOld)))
	mux.HandleFunc("POST /images/local-dir", s.protect("admin", withPageErrors(s.storagesPage, s.imagesLocalDirCreate)))
	mux.HandleFunc("POST /images/local-dir/{id}/remove", s.protect("admin", withPageErrors(s.storagesPage, s.imagesLocalDirRemove)))
	mux.HandleFunc("POST /images/storages/{id}/rename", s.protect("smb", withPageErrors(s.storagesPage, s.storageRename)))
	mux.HandleFunc("POST /images/file-server", s.protect("admin", withPageErrors(s.storagesPage, s.fileServerSettingsSave)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
		mux.ServeHTTP(w, r)
	})
}

const (
	multipartUploadOverheadBytes int64 = 64 << 20
	largeUploadDeadline                = 2 * time.Hour
	driverArchiveUploadDeadline        = 15 * time.Minute

	osDriverUploadTooLargeMsg = "Размер загрузки превышает лимит веб-интерфейса (4 ГБ). Скопируйте тяжёлые папки через SMB [os-drivers] или SFTP /os-drivers и нажмите «Пересканировать»."
	softwareUploadTooLargeMsg = "Размер загрузки превышает лимит веб-интерфейса (16 ГБ). Скопируйте тяжёлые файлы через SMB [software] или SFTP /software и нажмите «Обновить с диска»."
)

func setUploadDeadlines(w http.ResponseWriter, d time.Duration) {
	rc := http.NewResponseController(w)
	deadline := time.Now().Add(d)
	_ = rc.SetReadDeadline(deadline)
	_ = rc.SetWriteDeadline(deadline)
}

func (s *Server) protect(action string, next func(http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("omb_session")
		if err != nil || cookie.Value == "" {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		user, err := s.Store.Session(r.Context(), cookie.Value)
		if err != nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if !user.IsLocal() && !(r.Method == http.MethodPost && (r.Pattern == "POST /logout" || r.URL.Path == "/logout")) {
			var statusCode int
			var errMsg string
			user, statusCode, errMsg = s.verifyExternalSession(r.Context(), user, r.Method)
			if statusCode != 0 {
				if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
					http.SetCookie(w, &http.Cookie{Name: "omb_session", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
				}
				http.Error(w, errMsg, statusCode)
				return
			}
		}
		if !Allowed(user.Role, action) {
			if r.Method == http.MethodPost {
				_ = s.Store.Audit(r.Context(), user.ID, "denied:"+action, "denied", "")
			}
			http.Error(w, translate(normalizeLanguage(user.Language), "Доступ запрещён"), http.StatusForbidden)
			return
		}
		if r.Method == http.MethodPost {
			var err error
			isUpdateRoute := r.Pattern == updateUploadRoute || r.Pattern == updateInstallRoute || r.Pattern == updateCheckRoute || r.Pattern == updateFetchRoute
			headerCSRF := r.Pattern == "POST /images/upload/{id}" || isUpdateRoute
			if isUpdateRoute {
				var limit int64 = updateIDBodyLimit
				if r.Pattern == updateUploadRoute {
					limit = update.MaxArchiveBytes
				}
				if r.ContentLength > limit {
					writeUpdateResponse(w, update.Status{State: "rejected", Reason: "too_large"}, http.StatusRequestEntityTooLarge)
					return
				}
				r.Body = http.MaxBytesReader(w, r.Body, limit)
			} else if r.Pattern == "POST /images/upload/{id}" {
				if r.ContentLength <= 0 || r.ContentLength > images.MaxISOBytes {
					http.Error(w, translate(normalizeLanguage(user.Language), "Недопустимый размер ISO"), http.StatusBadRequest)
					return
				}
				r.Body = http.MaxBytesReader(w, r.Body, images.MaxISOBytes)
			} else if r.Pattern == "POST /ubuntu-autoinstall/upload" {
				if r.ContentLength > maxUbuntuAutoinstallUploadBytes+(32<<10) {
					http.Error(w, translate(normalizeLanguage(user.Language), "Файл больше 64 КиБ"), http.StatusRequestEntityTooLarge)
					return
				}
				r.Body = http.MaxBytesReader(w, r.Body, maxUbuntuAutoinstallUploadBytes+(32<<10))
				err = r.ParseMultipartForm(128 << 10)
				var sizeError *http.MaxBytesError
				if errors.As(err, &sizeError) {
					http.Error(w, translate(normalizeLanguage(user.Language), "Файл больше 64 КиБ"), http.StatusRequestEntityTooLarge)
					return
				}
			} else if strings.HasPrefix(r.Pattern, "POST /ubuntu-autoinstall") {
				if r.ContentLength > 512<<10 {
					http.Error(w, "Форма больше 512 КиБ", http.StatusRequestEntityTooLarge)
					return
				}
				r.Body = http.MaxBytesReader(w, r.Body, 512<<10)
				err = r.ParseForm()
				var sizeError *http.MaxBytesError
				if errors.As(err, &sizeError) {
					http.Error(w, "Форма больше 512 КиБ", http.StatusRequestEntityTooLarge)
					return
				}
			} else if r.Pattern == "POST /software/{id}/upload" {
				csrf := r.Header.Get("X-CSRF-Token")
				if csrf == "" {
					csrf = r.URL.Query().Get("csrf")
				}
				if csrf == "" || !CheckCSRF(cookie.Value, csrf) {
					s.rejectCSRF(w, r, user, action)
					return
				}
				headerCSRF = true
				softwareLimit := agent.MaxSoftwarePackageBytes + multipartUploadOverheadBytes
				if r.ContentLength > softwareLimit {
					msg := translate(normalizeLanguage(user.Language), softwareUploadTooLargeMsg)
					if wantsJSON(r) {
						w.Header().Set("Content-Type", "application/json; charset=utf-8")
						w.WriteHeader(http.StatusRequestEntityTooLarge)
						_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
					} else {
						http.Error(w, msg, http.StatusRequestEntityTooLarge)
					}
					return
				}
				setUploadDeadlines(w, largeUploadDeadline)
				r.Body = http.MaxBytesReader(w, r.Body, softwareLimit)
			} else if r.Pattern == "POST /drivers/os/import" || r.Pattern == "POST /drivers/os/{id}/items/add" {
				csrf := r.Header.Get("X-CSRF-Token")
				if csrf == "" || !CheckCSRF(cookie.Value, csrf) {
					s.rejectCSRF(w, r, user, action)
					return
				}
				headerCSRF = true
				osDriverLimit := agent.MaxOSDriverImportBytes + multipartUploadOverheadBytes
				if r.ContentLength > osDriverLimit {
					writeOSDriverImportError(w, http.StatusRequestEntityTooLarge, translate(normalizeLanguage(user.Language), osDriverUploadTooLargeMsg))
					return
				}
				setUploadDeadlines(w, largeUploadDeadline)
				r.Body = http.MaxBytesReader(w, r.Body, osDriverLimit)
				var finish func(error)
				r.Body, finish = s.ops().uploads.WrapReader("os-drivers", "Загрузка драйверов ОС", "", user.Username, r.Body, r.ContentLength, false)
				defer finish(errDriverUpload)
				r = r.WithContext(context.WithValue(r.Context(), driverUploadFinishKey{}, finish))
			} else if r.Pattern == "POST /drivers/import" {
				if csrf := r.Header.Get("X-CSRF-Token"); csrf != "" {
					headerCSRF = true
					if !CheckCSRF(cookie.Value, csrf) {
						s.rejectCSRF(w, r, user, action)
						return
					}
				}
				setUploadDeadlines(w, driverArchiveUploadDeadline)
				r.Body = http.MaxBytesReader(w, r.Body, drivers.MaxArchiveBytes+(1<<20))
				var finish func(error)
				r.Body, finish = s.ops().uploads.WrapReader("drivers", "Загрузка архива драйверов", "", user.Username, r.Body, r.ContentLength, false)
				defer finish(errDriverUpload)
				r = r.WithContext(context.WithValue(r.Context(), driverUploadFinishKey{}, finish))
				err = r.ParseMultipartForm(8 << 20)
				if r.MultipartForm != nil {
					defer r.MultipartForm.RemoveAll()
				}
			} else if r.Pattern == "POST /machines/import" {
				if r.ContentLength > maxMachineCSVBytes+(64<<10) {
					http.Error(w, translate(normalizeLanguage(user.Language), "Файл больше 1 МБ"), http.StatusRequestEntityTooLarge)
					return
				}
				r.Body = http.MaxBytesReader(w, r.Body, maxMachineCSVBytes+(64<<10))
				err = r.ParseMultipartForm(2 << 20)
			} else if r.Pattern == "POST /answers/{kind}/{id}/checks" || r.Pattern == "POST /answers/{kind}/{id}/checks/{check_id}/edit" {
				// 2200 Unicode characters may need 26400 bytes in percent-encoded UTF-8.
				r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
				err = r.ParseForm()
				var sizeError *http.MaxBytesError
				if errors.As(err, &sizeError) {
					http.Error(w, translate(normalizeLanguage(user.Language), "Форма больше 32 КиБ"), http.StatusRequestEntityTooLarge)
					return
				}
			} else if r.Pattern == "POST /answers/editor" || r.Pattern == "POST /answers/editor/save" {
				// The editor posts all its settings, kept XML included.
				r.Body = http.MaxBytesReader(w, r.Body, 2*maxWindowsAnswerBytes+(64<<10))
				err = r.ParseForm()
			} else if r.Pattern == "POST /answers/upload" || r.Pattern == "POST /answers/{id}/inspect" {
				r.Body = http.MaxBytesReader(w, r.Body, maxWindowsAnswerBytes+(32<<10))
				err = r.ParseMultipartForm(2 << 20)
			} else if r.Pattern == "POST /drivers/packages/export" || r.Pattern == "POST /drivers/os/export" {
				r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
				err = r.ParseForm()
			} else if r.Pattern == "POST /certificates/secure-boot/import" || r.Pattern == "POST /certificates/secure-boot/csr/complete" {
				r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
				err = r.ParseMultipartForm(256 << 10)
				if r.MultipartForm != nil {
					defer r.MultipartForm.RemoveAll()
				}
				var sizeError *http.MaxBytesError
				if errors.As(err, &sizeError) {
					http.Error(w, translate(normalizeLanguage(user.Language), "Запрос больше 256 КиБ"), http.StatusRequestEntityTooLarge)
					return
				}
			} else if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
				r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
				err = r.ParseMultipartForm(64 << 10)
			} else {
				r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
				err = r.ParseForm()
			}
			csrf := r.Header.Get("X-CSRF-Token")
			if !headerCSRF {
				if value := r.FormValue("csrf"); value != "" {
					csrf = value
				}
			}
			if err != nil || !CheckCSRF(cookie.Value, csrf) {
				s.rejectCSRF(w, r, user, action)
				return
			}
		}
		info := requestContext{User: user, Token: cookie.Value, CSRF: CSRFToken(cookie.Value), Path: r.URL.Path, Release: s.releaseInfo()}
		policy, err := s.Store.PasswordPolicy(r.Context())
		if err != nil {
			http.Error(w, translate(normalizeLanguage(user.Language), "Не удалось проверить политику паролей"), http.StatusServiceUnavailable)
			return
		}
		pwState := EvaluatePasswordState(user, policy, time.Now())
		info.PasswordPolicy = policy
		info.PasswordState = pwState
		if pwState.RequiresChange() && !isForcedPasswordAllowed(r) {
			if r.Method == http.MethodGet && !isForcedPasswordAPIRequest(r) {
				http.Redirect(w, r, "/change-password", http.StatusSeeOther)
				return
			}
			msg := translate(normalizeLanguage(user.Language), "Требуется смена пароля")
			if isForcedPasswordAPIRequest(r) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
				return
			}
			http.Error(w, msg, http.StatusForbidden)
			return
		}
		if !pwState.RequiresChange() && user.NeedsTOTPSetup(policy) && !isForced2FAAllowed(r) {
			if r.Method == http.MethodGet && !isForcedPasswordAPIRequest(r) {
				http.Redirect(w, r, "/setup-2fa", http.StatusSeeOther)
				return
			}
			msg := translate(normalizeLanguage(user.Language), "Требуется настройка двухфакторной аутентификации")
			if isForcedPasswordAPIRequest(r) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
				return
			}
			http.Error(w, msg, http.StatusForbidden)
			return
		}
		if r.Method == http.MethodGet && needsDraftSummary(r) && !pwState.RequiresChange() && !user.NeedsTOTPSetup(policy) {
			info.Draft = s.draftStatus(r.Context())
			info.NavBadges = s.navBadges(normalizeLanguage(user.Language))
			info.OpsSummary = s.ops().HeaderSummary(user.Role)
		}
		ctx := context.WithValue(r.Context(), ctxKey{}, info)
		translateErrors(normalizeLanguage(user.Language), next)(w, r.WithContext(ctx))
	}
}

func (s *Server) rejectCSRF(w http.ResponseWriter, r *http.Request, user User, action string) {
	_ = s.Store.Audit(r.Context(), user.ID, "denied:"+action, "csrf", "")
	message := translate(normalizeLanguage(user.Language), "Недействительный токен формы")
	if requestWantsJSON(r) {
		writeJSONError(w, http.StatusForbidden, message)
		return
	}
	http.Error(w, message, http.StatusForbidden)
}

func isForcedPasswordAllowed(r *http.Request) bool {
	switch r.Method + " " + r.URL.Path {
	case "GET /change-password", "POST /change-password", "POST /logout", "POST /settings/language", "POST /settings/theme":
		return true
	default:
		return false
	}
}

func isForcedPasswordAPIRequest(r *http.Request) bool {
	return strings.HasPrefix(r.URL.Path, "/api/") ||
		r.URL.Query().Get("format") == "json" ||
		strings.Contains(r.Header.Get("Accept"), "application/json") ||
		r.Header.Get("X-Requested-With") == "XMLHttpRequest"
}

func requestInfo(r *http.Request) requestContext { return r.Context().Value(ctxKey{}).(requestContext) }

const (
	loginCSRFCookieName = "omb_login_csrf"
	loginCSRFLifetime   = 12 * time.Hour
	loginCSRFExpiredMsg = "Страница входа устарела. Попробуйте войти снова."
)

func isValidCSRFToken(v string) bool {
	if len(v) != 43 {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var token string
	if c, err := r.Cookie(loginCSRFCookieName); err == nil && isValidCSRFToken(c.Value) {
		token = c.Value
	} else {
		var err error
		token, err = randomToken()
		if err != nil {
			http.Error(w, "Ошибка", 500)
			return
		}
	}
	var ldapEnabled, kcEnabled bool
	if es := s.externalAuthStore(); es != nil {
		if rec, err := es.GetAuthIntegration(r.Context(), AuthSourceLDAP); err == nil {
			ldapEnabled = rec.Enabled
		}
		if rec, err := es.GetAuthIntegration(r.Context(), AuthSourceKeycloak); err == nil {
			kcEnabled = rec.Enabled
		}
	}
	http.SetCookie(w, &http.Cookie{Name: loginCSRFCookieName, Value: token, Path: "/login", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: int(loginCSRFLifetime.Seconds())})
	render(w, "login", pageData{
		Lang:            languageFromRequest(r),
		CSRF:            token,
		Message:         r.URL.Query().Get("error"),
		LDAPEnabled:     ldapEnabled,
		KeycloakEnabled: kcEnabled,
	})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Неверная форма", 400)
		return
	}
	cookie, err := r.Cookie(loginCSRFCookieName)
	if err != nil || cookie.Value == "" || !constantEqual(cookie.Value, r.FormValue("csrf")) {
		http.Redirect(w, r, "/login?error="+url.QueryEscape(loginCSRFExpiredMsg), http.StatusSeeOther)
		return
	}
	if r.FormValue("auth_mode") == AuthSourceLDAP {
		es := s.externalAuthStore()
		if es == nil {
			http.Redirect(w, r, "/login?error="+url.QueryEscape("Неверное имя или пароль"), http.StatusSeeOther)
			return
		}
		ident, err := s.authenticateLDAP(r.Context(), r.FormValue("username"), r.FormValue("password"))
		if err != nil {
			http.Redirect(w, r, "/login?error="+url.QueryEscape("Неверное имя или пароль"), http.StatusSeeOther)
			return
		}
		user, err := es.UpsertExternalUser(r.Context(), AuthSourceLDAP, ident.ExternalID, ident.Username, ident.DisplayName, ident.Role)
		if err != nil || !user.Enabled {
			http.Redirect(w, r, "/login?error="+url.QueryEscape("Неверное имя или пароль"), http.StatusSeeOther)
			return
		}
		token, err := es.CreateExternalSession(r.Context(), user.ID, AuthSourceLDAP, "")
		if err != nil {
			http.Error(w, "Ошибка", http.StatusInternalServerError)
			return
		}
		s.extAuthCache.set(AuthSourceLDAP, ident.ExternalID, ExternalUserStatus{
			Active:      true,
			Role:        ident.Role,
			Username:    ident.Username,
			DisplayName: ident.DisplayName,
		}, time.Now())
		http.SetCookie(w, &http.Cookie{Name: "omb_session", Value: token, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, Expires: time.Now().Add(externalSessionLifetime)})
		http.SetCookie(w, &http.Cookie{Name: "omb_login_csrf", Path: "/login", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
		_ = s.Store.Audit(r.Context(), user.ID, "login.ldap", "ok", "role="+ident.Role)
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	var user User
	var token string
	if ts := s.totpStore(); ts != nil {
		u, verr := ts.VerifyLocalCredentials(r.Context(), r.FormValue("username"), r.FormValue("password"))
		if verr != nil {
			http.Redirect(w, r, "/login?error=Неверное+имя+или+пароль", 303)
			return
		}
		if u.TOTPEnabled {
			if trustCookie, err := r.Cookie(trustedBrowserCookieName); err == nil && trustCookie.Value != "" {
				if ok, _ := ts.ValidateTrustedBrowser(r.Context(), u.ID, trustCookie.Value, r.UserAgent()); ok {
					tok, serr := ts.CreateLocalSession(r.Context(), u.ID)
					if serr != nil {
						http.Error(w, "Ошибка", http.StatusInternalServerError)
						return
					}
					http.SetCookie(w, &http.Cookie{Name: "omb_session", Value: tok, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, Expires: time.Now().Add(sessionLifetime)})
					http.SetCookie(w, &http.Cookie{Name: "omb_login_csrf", Path: "/login", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
					_ = s.Store.Audit(r.Context(), u.ID, "login", "ok", "2fa=trusted_browser")
					if policy, err := s.Store.PasswordPolicy(r.Context()); err == nil {
						if EvaluatePasswordState(u, policy, time.Now()).RequiresChange() {
							http.Redirect(w, r, "/change-password", 303)
							return
						}
					}
					http.Redirect(w, r, "/", 303)
					return
				}
			}
			if s.totpLimiter.isLocked(u.ID, time.Now()) {
				http.Redirect(w, r, "/login?error="+url.QueryEscape("Превышено число попыток подтверждения 2FA. Попробуйте через 5 минут."), http.StatusSeeOther)
				return
			}
			chToken, cerr := ts.CreateLogin2FAChallenge(r.Context(), u.ID, login2FAChallengeTTL)
			if cerr != nil {
				http.Error(w, "Ошибка", http.StatusInternalServerError)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: login2FACookieName, Value: chToken, Path: "/login/2fa", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: int(login2FAChallengeTTL.Seconds())})
			http.SetCookie(w, &http.Cookie{Name: "omb_login_csrf", Path: "/login", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
			http.Redirect(w, r, "/login/2fa", http.StatusSeeOther)
			return
		}
		tok, serr := ts.CreateLocalSession(r.Context(), u.ID)
		if serr != nil {
			http.Error(w, "Ошибка", http.StatusInternalServerError)
			return
		}
		user, token = u, tok
	} else {
		var lerr error
		user, token, lerr = s.Store.Login(r.Context(), r.FormValue("username"), r.FormValue("password"))
		if lerr != nil {
			http.Redirect(w, r, "/login?error=Неверное+имя+или+пароль", 303)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: "omb_session", Value: token, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, Expires: time.Now().Add(sessionLifetime)})
	http.SetCookie(w, &http.Cookie{Name: "omb_login_csrf", Path: "/login", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	_ = s.Store.Audit(r.Context(), user.ID, "login", "ok", "")
	if policy, err := s.Store.PasswordPolicy(r.Context()); err == nil {
		if EvaluatePasswordState(user, policy, time.Now()).RequiresChange() {
			http.Redirect(w, r, "/change-password", 303)
			return
		}
		if user.NeedsTOTPSetup(policy) {
			http.Redirect(w, r, "/setup-2fa", 303)
			return
		}
	}
	http.Redirect(w, r, "/", 303)
}

func constantEqual(a, b string) bool {
	return len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	_ = s.Store.Logout(r.Context(), info.Token)
	if !info.User.IsLocal() {
		s.invalidateExternalUserCache(info.User.AuthSource, info.User.ExternalID)
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "logout", "ok", "")
	http.SetCookie(w, &http.Cookie{Name: "omb_session", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	if info.User.AuthSource == AuthSourceKeycloak {
		if target := s.oidcLogoutRedirectURL(r.Context()); target != "" {
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}
	}
	http.Redirect(w, r, "/login", 303)
}

// loadServiceStatus fills the Boot and Network Agent status lines.
func (s *Server) loadServiceStatus(ctx context.Context, data *pageData) {
	if s.Boot != nil {
		v, err := s.Boot.Status(ctx)
		if err == nil {
			data.BootStatus = "Работает · " + v.SHA256[:min(12, len(v.SHA256))]
			data.BootOK = true
		} else {
			data.BootStatus = "Недоступен"
		}
	} else {
		data.BootStatus = "Недоступен"
	}
	if s.Agent != nil {
		v, err := s.Agent.Status(ctx)
		if err == nil {
			data.AgentStatus = fmt.Sprintf("Работает · %s · %s", v.Mode, v.Interface)
			data.AgentOK = true
		} else {
			data.AgentStatus = "Недоступен"
		}
	} else {
		data.AgentStatus = "Недоступен"
	}
}

func (s *Server) auditPage(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	data := pageData{Info: requestInfo(r), Query: q}
	var v []AuditEvent
	var err error
	if q != "" {
		if searcher, ok := s.Store.(interface {
			AuditSearch(context.Context, string, int) ([]AuditEvent, error)
		}); ok {
			v, err = searcher.AuditSearch(r.Context(), q, 200)
		} else {
			all, listErr := s.Store.AuditList(r.Context())
			err = listErr
			for _, a := range all {
				if matchQueryTokens(q, a.Actor, a.Action, a.Result, a.Detail) {
					v = append(v, a)
				}
			}
		}
	} else {
		v, err = s.Store.AuditList(r.Context())
	}
	if err != nil {
		data.Message = "Не удалось прочитать аудит"
	} else {
		data.Audit = v
	}
	render(w, "audit", data)
}

func (s *Server) imagesPage(w http.ResponseWriter, r *http.Request) {
	render(w, "images", s.imagesLibraryData(r))
}

func (s *Server) answersPage(w http.ResponseWriter, r *http.Request) {
	render(w, "answers", s.answersLibraryData(r))
}

func (s *Server) storagesPage(w http.ResponseWriter, r *http.Request) {
	data := s.storageLibraryData(r)
	data.Sort = r.URL.Query().Get("sort")
	data.Dir = r.URL.Query().Get("dir")
	if data.Sort == "" {
		data.Sort = "size"
		data.Dir = "desc"
	}
	s.loadStorageSpace(r.Context(), &data, data.catalogCache)
	if data.StorageSpace != nil && len(data.StorageSpace.Artifacts) > 0 {
		sortServerArtifacts(data.StorageSpace.Artifacts, data.Sort, data.Dir)
	}
	for _, st := range data.Storages {
		if st.Kind == "local" {
			s.localID.Store(st.ID)
			break
		}
	}
	data.FileServer = s.localFileServerState(r.Context(), r.Host)
	if s.LocalMounts != nil {
		if resp, err := s.LocalMounts.LocalDisks(r.Context()); err == nil && resp.DataRoot != nil && resp.DataRoot.DataDir != "" {
			data.DataRoot = resp.DataRoot
		}
	}
	if relAPI := s.dataRelocateAPI(); relAPI != nil {
		if info, err := relAPI.RelocateInfo(r.Context()); err == nil {
			data.RelocateInfo = &info
			if data.DataRoot == nil && info.DataRoot != nil && info.DataRoot.DataDir != "" {
				data.DataRoot = info.DataRoot
			}
		}
	}
	render(w, "storages", data)
}

func (s *Server) imagesScan(w http.ResponseWriter, r *http.Request) {
	s.smbMu.Lock()
	defer s.smbMu.Unlock()
	s.nfsMu.Lock()
	defer s.nfsMu.Unlock()
	id, err := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err != nil || id <= 0 || s.Images == nil {
		http.Error(w, "Неверное хранилище", http.StatusBadRequest)
		return
	}
	var storageName string
	if catalog, err := s.Images.Catalog(r.Context()); err == nil {
		for _, st := range catalog.Storages {
			if st.ID == id {
				storageName = st.Name
				if s.NFS != nil && st.Kind == "nfs" {
					if writable, err := s.NFS.CheckNFSUpload(r.Context(), st.Key); err == nil {
						_ = s.Images.SetNFSUploads(r.Context(), st.ID, writable)
					}
				}
				break
			}
		}
	}
	err = s.Images.Scan(r.Context(), id)
	result := "accepted"
	if err != nil {
		result = "error"
	}
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "images.scan.requested", result, strconv.FormatInt(id, 10))
	if err != nil {
		http.Error(w, "Не удалось запустить сканирование", http.StatusServiceUnavailable)
		return
	}
	s.ops().NotifyExternal()
	msg := "Сканирование запущено"
	if storageName != "" {
		msg = fmt.Sprintf("Сканирование хранилища «%s» запущено", storageName)
	}
	http.Redirect(w, r, "/storages?message="+url.QueryEscape(msg), http.StatusSeeOther)
}

func (s *Server) usersPage(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	info.Path = "/users"
	now := time.Now()
	q := r.URL.Query()
	data := pageData{
		Info:           info,
		Message:        q.Get("message"),
		Error:          pageError(r),
		PasswordPolicy: info.PasswordPolicy,
		NowTime:        now,
		Query:          strings.TrimSpace(q.Get("q")),
		Sort:           strings.TrimSpace(q.Get("sort")),
		Dir:            strings.TrimSpace(q.Get("dir")),
	}
	v, err := s.Store.Users(r.Context())
	if err != nil {
		http.Error(w, "Не удалось прочитать пользователей", 500)
		return
	}
	if data.Sort != "" {
		sortUsers(v, data.PasswordPolicy, now, data.Sort, data.Dir)
	}
	data.Users = v
	data.FileServer = s.localFileServerState(r.Context(), r.Host)
	render(w, "users", data)
}

func (s *Server) userCreate(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	mode := NormalizePasswordMode(r.FormValue("password_policy_mode"))
	customDays := 0
	if mode == PasswordModeCustom {
		n, err := strconv.Atoi(strings.TrimSpace(r.FormValue("password_max_age_days")))
		if err != nil {
			http.Error(w, "Некорректный срок действия пароля", http.StatusBadRequest)
			return
		}
		customDays = n
	}
	mustChange := r.FormValue("must_change_password") == "on"
	err := s.Store.CreateUserWithPolicy(r.Context(), r.FormValue("username"), r.FormValue("password"), r.FormValue("role"), mode, customDays, mustChange)
	result := "ok"
	if err != nil {
		result = "error"
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "user.create", result, r.FormValue("username"))
	if err != nil {
		http.Error(w, "Не удалось создать пользователя: "+err.Error(), 400)
		return
	}
	msg := fmt.Sprintf("Пользователь «%s» создан", r.FormValue("username"))
	http.Redirect(w, r, "/users?message="+url.QueryEscape(msg), 303)
}

func (s *Server) usersPasswordPolicy(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	maxAge, err1 := strconv.Atoi(strings.TrimSpace(r.FormValue("max_age_days")))
	rawWarn := strings.TrimSpace(r.FormValue("warn_days"))
	var warnDays int
	var err2 error
	if rawWarn == "" && err1 == nil && maxAge == 0 {
		warnDays = info.PasswordPolicy.WarnDays
	} else {
		warnDays, err2 = strconv.Atoi(rawWarn)
	}
	if err1 != nil || err2 != nil {
		http.Error(w, "Укажите целые числа для срока действия и предупреждения", http.StatusBadRequest)
		return
	}
	totpPolicy := strings.TrimSpace(r.FormValue("totp_policy"))
	if totpPolicy == "" {
		totpPolicy = NormalizeTOTPPolicy(info.PasswordPolicy.TOTPPolicy)
	}
	policy := PasswordPolicy{MaxAgeDays: maxAge, WarnDays: warnDays, TOTPPolicy: totpPolicy}
	if err := ValidatePasswordPolicy(policy); err != nil {
		http.Error(w, "Недопустимые значения политики безопасности (срок 0–3650 дн., предупреждение 0–90 дн.)", http.StatusBadRequest)
		return
	}
	err := s.Store.SetPasswordPolicy(r.Context(), policy)
	result := "ok"
	if err != nil {
		result = "error"
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "users.security-policy", result, fmt.Sprintf("max_age_days=%d warn_days=%d totp_policy=%s", maxAge, warnDays, totpPolicy))
	if err != nil {
		http.Error(w, "Не удалось сохранить политику безопасности", http.StatusServiceUnavailable)
		return
	}
	var msg string
	if maxAge == 0 {
		msg = fmt.Sprintf("Политика безопасности обновлена: пароли бессрочно, 2FA — %s", totpPolicyLabel(totpPolicy))
	} else {
		msg = fmt.Sprintf("Политика безопасности обновлена: пароли %d дн., 2FA — %s", maxAge, totpPolicyLabel(totpPolicy))
	}
	http.Redirect(w, r, "/users?message="+url.QueryEscape(msg), http.StatusSeeOther)
}

func (s *Server) userPasswordPolicy(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	id, err := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "Неверный ID", http.StatusBadRequest)
		return
	}
	mode := r.FormValue("password_policy_mode")
	customDays := 0
	if mode == PasswordModeCustom {
		n, err := strconv.Atoi(strings.TrimSpace(r.FormValue("password_max_age_days")))
		if err != nil {
			http.Error(w, "Некорректный срок действия пароля", http.StatusBadRequest)
			return
		}
		customDays = n
	}
	if err := ValidateUserPasswordRule(mode, customDays); err != nil {
		http.Error(w, "Укажите корректный режим и срок действия пароля (1–3650 дн.)", http.StatusBadRequest)
		return
	}
	var mustChangePtr *bool
	if id != info.User.ID {
		mc := r.FormValue("must_change_password") == "on"
		mustChangePtr = &mc
	}
	err = s.Store.SetUserPasswordPolicy(r.Context(), id, info.User.ID, mode, customDays, mustChangePtr)
	result := "ok"
	if err != nil {
		result = "error"
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "user.password-policy", result, fmt.Sprintf("id=%d mode=%s days=%d", id, mode, customDays))
	switch {
	case errors.Is(err, errUserNotFound):
		http.Error(w, "Пользователь не найден", http.StatusNotFound)
		return
	case errors.Is(err, errExternalUserAction):
		http.Error(w, "Действие доступно только для локальных учётных записей", http.StatusBadRequest)
		return
	case err != nil:
		http.Error(w, "Не удалось обновить настройки пароля", http.StatusBadRequest)
		return
	}
	username := s.lookupUsername(r.Context(), id)
	msg := "Настройки срока пароля обновлены"
	if username != "" {
		msg = fmt.Sprintf("Настройки срока пароля пользователя «%s» обновлены", username)
	}
	http.Redirect(w, r, "/users?message="+url.QueryEscape(msg), http.StatusSeeOther)
}

func (s *Server) lookupUsername(ctx context.Context, id int64) string {
	users, err := s.Store.Users(ctx)
	if err != nil {
		return ""
	}
	for _, u := range users {
		if u.ID == id {
			return u.Username
		}
	}
	return ""
}

func (s *Server) userChange(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	id, err := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "Неверный ID", 400)
		return
	}
	role := r.FormValue("role")
	enabled := r.FormValue("enabled") == "on"
	if id == info.User.ID && (!enabled || role != "admin") {
		_ = s.Store.Audit(r.Context(), info.User.ID, "user.change", "error", fmt.Sprintf("id=%d self", id))
		http.Error(w, "Нельзя отключить свою учётную запись или понизить свою роль администратора", 400)
		return
	}
	err = s.Store.ChangeUser(r.Context(), id, info.User.ID, role, enabled)
	result := "ok"
	if err != nil {
		result = "error"
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "user.change", result, fmt.Sprintf("id=%d", id))
	switch {
	case errors.Is(err, errSelfDemote):
		http.Error(w, "Нельзя отключить свою учётную запись или понизить свою роль администратора", 400)
		return
	case errors.Is(err, errLastAdmin):
		http.Error(w, "Нельзя отключить или понизить последнего администратора", 400)
		return
	case errors.Is(err, errExternalUserAction):
		http.Error(w, "Роль внешней учётной записи задаётся источником входа", 400)
		return
	case err != nil:
		http.Error(w, "Не удалось изменить пользователя: "+err.Error(), 400)
		return
	}
	var username string
	if users, err := s.Store.Users(r.Context()); err == nil {
		for _, u := range users {
			if u.ID == id {
				username = u.Username
				break
			}
		}
	}
	_ = s.SyncLocalFileServer(r.Context())
	msg := "Пользователь изменён"
	if username != "" {
		msg = fmt.Sprintf("Пользователь «%s» обновлён", username)
	}
	http.Redirect(w, r, "/users?message="+url.QueryEscape(msg), 303)
}

func (s *Server) userDelete(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	id, err := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "Неверный ID", http.StatusBadRequest)
		return
	}
	if id == info.User.ID {
		_ = s.Store.Audit(r.Context(), info.User.ID, "user.delete", "error", fmt.Sprintf("id=%d self", id))
		http.Error(w, "Нельзя удалить свою учётную запись", http.StatusBadRequest)
		return
	}
	username, err := s.Store.DeleteUser(r.Context(), id, info.User.ID)
	result := "ok"
	detail := fmt.Sprintf("id=%d", id)
	if err != nil {
		result = "error"
	} else if username != "" {
		detail = fmt.Sprintf("id=%d username=%s", id, username)
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "user.delete", result, detail)
	switch {
	case errors.Is(err, errSelfDelete):
		http.Error(w, "Нельзя удалить свою учётную запись", http.StatusBadRequest)
		return
	case errors.Is(err, errProtectedAdmin):
		http.Error(w, "Нельзя удалить встроенную учётную запись admin", http.StatusBadRequest)
		return
	case errors.Is(err, errLastAdmin):
		http.Error(w, "Нельзя удалить последнего администратора", http.StatusBadRequest)
		return
	case errors.Is(err, errExternalUserAction):
		http.Error(w, "Нельзя удалить внешнюю учётную запись", http.StatusBadRequest)
		return
	case errors.Is(err, errUserNotFound):
		http.Error(w, "Пользователь не найден", http.StatusNotFound)
		return
	case err != nil:
		http.Error(w, "Не удалось удалить пользователя: "+err.Error(), http.StatusBadRequest)
		return
	}
	s.InvalidateResourceAuthorsCache()
	_ = s.SyncLocalFileServer(r.Context())
	msg := "Пользователь удалён"
	if username != "" {
		msg = fmt.Sprintf("Пользователь «%s» удалён", username)
	}
	http.Redirect(w, r, "/users?message="+url.QueryEscape(msg), http.StatusSeeOther)
}

func (s *Server) userResetPassword(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	id, err := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "Неверный ID", 400)
		return
	}
	mustChange := id != info.User.ID && r.FormValue("must_change_password") == "on"
	err = s.Store.ResetPasswordWithOptions(r.Context(), id, r.FormValue("password"), mustChange)
	result := "ok"
	if err != nil {
		result = "error"
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "user.reset-password", result, fmt.Sprintf("id=%d", id))
	if errors.Is(err, errExternalUserAction) {
		http.Error(w, "Сброс локального пароля недоступен для внешней учётной записи", 400)
		return
	}
	if err != nil {
		http.Error(w, "Не удалось сменить пароль: "+err.Error(), 400)
		return
	}
	if id == info.User.ID {
		http.SetCookie(w, &http.Cookie{Name: "omb_session", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
		http.Redirect(w, r, "/login", 303)
		return
	}
	var username string
	if users, err := s.Store.Users(r.Context()); err == nil {
		for _, u := range users {
			if u.ID == id {
				username = u.Username
				break
			}
		}
	}
	msg := "Пароль изменён"
	if username != "" {
		msg = fmt.Sprintf("Пароль пользователя «%s» изменён", username)
	}
	http.Redirect(w, r, "/users?message="+url.QueryEscape(msg), 303)
}

// systemPage is the overview of the System section: services, storages,
// the PXE network, release info and server time.
func (s *Server) systemPage(w http.ResponseWriter, r *http.Request) {
	data := s.storageLibraryData(r)
	s.loadStorageSpace(r.Context(), &data, data.catalogCache)
	s.loadServiceStatus(r.Context(), &data)
	if s.SysMon != nil {
		data.Metrics = s.SysMon.Snapshot(normalizeLanguage(data.Info.User.Language))
	}
	if s.Agent != nil {
		if c, err := s.Agent.Config(r.Context()); err == nil {
			data.Network, data.HasNetwork = c, true
		}
	}
	s.loadSystemTime(r.Context(), &data)
	s.loadWebPort(r, &data)
	if data.Info.User.Role == "admin" {
		_, code := s.currentUpdate(r.Context())
		data.SystemUpdateEnabled = code == http.StatusOK
	}
	render(w, "system", data)
}

func (s *Server) systemMetricsAPI(w http.ResponseWriter, r *http.Request) {
	lang := normalizeLanguage(requestInfo(r).User.Language)
	var snap SystemSnapshot
	if s.SysMon != nil {
		snap = s.SysMon.Snapshot(lang)
	}
	if api := s.systemTimeAPI(); api != nil {
		tctx, cancel := context.WithTimeout(r.Context(), 1500*time.Millisecond)
		if st, err := api.SystemTime(tctx); err == nil {
			snap.TimeStatus = buildSystemTimeStatusSnapshot(st, lang)
			snap.ServerTime = time.Now().In(serverLocation()).Format("02.01.2006 15:04:05")
		}
		cancel()
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(snap)
}
