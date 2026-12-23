package boot

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const maxMenuSize = 256 << 10

// Publisher owns the durable menu snapshot and its live in-memory copy.
type Publisher struct {
	mu                  sync.RWMutex
	path                string
	menu                []byte
	hash                string
	maintenance         *MaintenanceManager
	access              *AccessPolicyManager
	afterInstall        *AfterInstallManager
	osDrivers           *OSDriversManager
	software            *SoftwareManager
	linuxConfig         *LinuxConfigManager
	localBootStore      LocalBootStore
	installReportTokens InstallReportTokenStore
}

// SetOSDrivers attaches the OS drivers policy manager.
func (p *Publisher) SetOSDrivers(m *OSDriversManager) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.osDrivers = m
	p.mu.Unlock()
}

// OSDrivers returns the attached OS drivers policy manager, if any.
func (p *Publisher) OSDrivers() *OSDriversManager {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.osDrivers
}

// SetSoftware attaches the post-install software policy manager.
func (p *Publisher) SetSoftware(m *SoftwareManager) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.software = m
	p.mu.Unlock()
}

// Software returns the attached post-install software policy manager, if any.
func (p *Publisher) Software() *SoftwareManager {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.software
}

// SetLinuxConfig attaches the published Linux installation config manager.
func (p *Publisher) SetLinuxConfig(m *LinuxConfigManager) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.linuxConfig = m
	p.mu.Unlock()
}

// LinuxConfig returns the attached Linux installation config manager, if any.
func (p *Publisher) LinuxConfig() *LinuxConfigManager {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.linuxConfig
}

// SetInstallReportTokenStore attaches the store for single-use install report tokens.
func (p *Publisher) SetInstallReportTokenStore(s InstallReportTokenStore) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.installReportTokens = s
	p.mu.Unlock()
}

// InstallReportTokens returns the attached install report token store, if any.
func (p *Publisher) InstallReportTokens() InstallReportTokenStore {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.installReportTokens
}

// SetAfterInstall attaches the after-install policy manager.
func (p *Publisher) SetAfterInstall(a *AfterInstallManager) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.afterInstall = a
	p.mu.Unlock()
}

// AfterInstall returns the attached after-install policy manager, if any.
func (p *Publisher) AfterInstall() *AfterInstallManager {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.afterInstall
}

// SetLocalBootStore attaches the persistent store for per-MAC local-boot marks.
func (p *Publisher) SetLocalBootStore(s LocalBootStore) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.localBootStore = s
	p.mu.Unlock()
}

// LocalBootStore returns the attached local-boot mark store, if any.
func (p *Publisher) LocalBootStore() LocalBootStore {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.localBootStore
}

// SetAccess attaches a client access policy manager used on private reads.
func (p *Publisher) SetAccess(a *AccessPolicyManager) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.access = a
	p.mu.Unlock()
}

// Access returns the attached client access policy manager, if any.
func (p *Publisher) Access() *AccessPolicyManager {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.access
}

// SetMaintenance attaches an optional maintenance manager used on client reads.
func (p *Publisher) SetMaintenance(m *MaintenanceManager) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.maintenance = m
	p.mu.Unlock()
}

// Maintenance returns the attached maintenance manager, if any.
func (p *Publisher) Maintenance() *MaintenanceManager {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.maintenance
}

func NewPublisher(path string, initial []byte) (*Publisher, error) {
	if err := validateMenu(initial); err != nil {
		return nil, err
	}
	if path == "" {
		return nil, fmt.Errorf("snapshot path is required")
	}
	sum := sha256.Sum256(initial)
	return &Publisher{path: path, menu: append([]byte(nil), initial...), hash: hex.EncodeToString(sum[:])}, nil
}

func (p *Publisher) Current() ([]byte, string) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return append([]byte(nil), p.menu...), p.hash
}

func (p *Publisher) Publish(menu []byte) (string, error) {
	if err := validateMenu(menu); err != nil {
		return "", err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	dir := filepath.Dir(p.path)
	file, err := os.CreateTemp(dir, ".menu-*")
	if err != nil {
		return "", fmt.Errorf("create snapshot: %w", err)
	}
	defer os.Remove(file.Name())
	if err := file.Chmod(0600); err != nil {
		file.Close()
		return "", err
	}
	if _, err := file.Write(menu); err != nil {
		file.Close()
		return "", err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(file.Name(), p.path); err != nil {
		return "", fmt.Errorf("replace snapshot: %w", err)
	}
	sum := sha256.Sum256(menu)
	p.menu = append([]byte(nil), menu...)
	p.hash = hex.EncodeToString(sum[:])
	return p.hash, nil
}

func validateMenu(menu []byte) error {
	if len(menu) == 0 || len(menu) > maxMenuSize || !strings.HasPrefix(string(menu), "#!ipxe\n") {
		return fmt.Errorf("invalid iPXE menu snapshot")
	}
	return nil
}
