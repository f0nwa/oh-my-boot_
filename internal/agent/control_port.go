package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultControlEnvPath  = "/etc/omb/control.env"
	DefaultControlCertPath = "/var/lib/omb/control/control.crt"
)

var (
	ErrInvalidControlPort   = errors.New("invalid HTTPS port: use 443 or 1024–65535 (excluding 8080, 445, 2022, 5432)")
	ErrControlPortUnchanged = errors.New("new HTTPS port matches current port")
	ErrControlPortInUse     = errors.New("requested TCP port is already in use")
	ErrControlPortBusy      = errors.New("HTTPS port change is already in progress")
)

// ControlPortState describes the currently configured omb-control HTTPS listener.
type ControlPortState struct {
	Host   string `json:"host"`
	Port   int    `json:"port"`
	Listen string `json:"listen"`
	URL    string `json:"url"`
}

// ControlPortRequest is the payload accepted by PUT /control-port.
type ControlPortRequest struct {
	Port int `json:"port"`
}

// ControlPortApplyResult is returned by PUT /control-port with 202 Accepted.
type ControlPortApplyResult struct {
	Host    string `json:"host"`
	OldPort int    `json:"old_port"`
	Port    int    `json:"port"`
	URL     string `json:"url"`
}

// ValidateControlPort checks whether port is permitted for omb-control HTTPS.
func ValidateControlPort(port int) error {
	if port != 443 && (port < 1024 || port > 65535) {
		return ErrInvalidControlPort
	}
	switch port {
	case 8080, 445, 2022, 5432:
		return ErrInvalidControlPort
	}
	return nil
}

func formatControlURL(host string, port int) string {
	if port == 443 {
		return "https://" + host
	}
	return fmt.Sprintf("https://%s:%d", host, port)
}

// ControlPortManager updates OMB_CONTROL_LISTEN in /etc/omb/control.env,
// restarts omb-control.service after a brief delay, and automatically rolls
// back to the previous port if health verification fails.
type ControlPortManager struct {
	EnvPath       string
	CertPath      string
	Runner        CommandRunner
	CheckPortFree func(addr string) error
	ProbeHealth   func(ctx context.Context, host string, port int) error
	RestartDelay  time.Duration
	ProbeInterval time.Duration
	ProbeAttempts int

	mu         sync.Mutex
	inProgress bool
	lastDone   chan struct{}
}

func (m *ControlPortManager) envPath() string {
	if m.EnvPath != "" {
		return m.EnvPath
	}
	return DefaultControlEnvPath
}

func (m *ControlPortManager) certPath() string {
	if m.CertPath != "" {
		return m.CertPath
	}
	return DefaultControlCertPath
}

func (m *ControlPortManager) runner() CommandRunner {
	if m.Runner != nil {
		return m.Runner
	}
	return ExecDriverCommandRunner{}
}

func (m *ControlPortManager) restartDelay() time.Duration {
	if m.RestartDelay > 0 {
		return m.RestartDelay
	}
	return 1500 * time.Millisecond
}

func (m *ControlPortManager) probeInterval() time.Duration {
	if m.ProbeInterval > 0 {
		return m.ProbeInterval
	}
	return time.Second
}

func (m *ControlPortManager) probeAttempts() int {
	if m.ProbeAttempts > 0 {
		return m.ProbeAttempts
	}
	return 15
}

func (m *ControlPortManager) checkPortFree(addr string) error {
	if m.CheckPortFree != nil {
		return m.CheckPortFree(addr)
	}
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		return err
	}
	_ = ln.Close()
	return nil
}

func (m *ControlPortManager) probeHealth(ctx context.Context, host string, port int) error {
	if m.ProbeHealth != nil {
		return m.ProbeHealth(ctx, host, port)
	}
	crtPEM, err := os.ReadFile(m.certPath())
	if err != nil {
		return fmt.Errorf("read control.crt: %w", err)
	}
	block, _ := pem.Decode(crtPEM)
	if block == nil || block.Type != "CERTIFICATE" {
		return fmt.Errorf("parse control.crt")
	}
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return fmt.Errorf("parse control.crt: %w", err)
	}
	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			Proxy: nil,
			TLSClientConfig: &tls.Config{
				MinVersion:         tls.VersionTLS12,
				InsecureSkipVerify: true, // Pin the exact leaf certificate from control.crt so DNS-only corporate certs pass local IP health checks.
				VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
					if len(rawCerts) == 0 || !bytes.Equal(rawCerts[0], leaf.Raw) {
						return errors.New("server certificate does not match control.crt")
					}
					return nil
				},
			},
		},
	}
	url := fmt.Sprintf("https://%s/login", net.JoinHostPort(host, strconv.Itoa(port)))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
	}
	return nil
}

// State reads OMB_CONTROL_LISTEN from /etc/omb/control.env.
func (m *ControlPortManager) State() (ControlPortState, error) {
	raw, err := os.ReadFile(m.envPath())
	if err != nil {
		return ControlPortState{}, fmt.Errorf("read control.env: %w", err)
	}
	host, port, err := parseControlListenEnv(string(raw))
	if err != nil {
		return ControlPortState{}, err
	}
	return ControlPortState{
		Host:   host,
		Port:   port,
		Listen: net.JoinHostPort(host, strconv.Itoa(port)),
		URL:    formatControlURL(host, port),
	}, nil
}

// Apply validates newPort, verifies it is free, updates control.env, and
// schedules an asynchronous restart of omb-control with automatic rollback.
func (m *ControlPortManager) Apply(newPort int) (ControlPortApplyResult, error) {
	if err := ValidateControlPort(newPort); err != nil {
		return ControlPortApplyResult{}, err
	}

	m.mu.Lock()
	if m.inProgress {
		m.mu.Unlock()
		return ControlPortApplyResult{}, ErrControlPortBusy
	}

	origBytes, err := os.ReadFile(m.envPath())
	if err != nil {
		m.mu.Unlock()
		return ControlPortApplyResult{}, fmt.Errorf("read control.env: %w", err)
	}
	host, oldPort, err := parseControlListenEnv(string(origBytes))
	if err != nil {
		m.mu.Unlock()
		return ControlPortApplyResult{}, err
	}
	if newPort == oldPort {
		m.mu.Unlock()
		return ControlPortApplyResult{}, ErrControlPortUnchanged
	}

	targetAddr := net.JoinHostPort(host, strconv.Itoa(newPort))
	if err := m.checkPortFree(targetAddr); err != nil {
		m.mu.Unlock()
		return ControlPortApplyResult{}, fmt.Errorf("%w (%s): %v", ErrControlPortInUse, targetAddr, err)
	}

	updated := replaceControlListenEnv(string(origBytes), targetAddr)
	if err := writeAtomic(m.envPath(), []byte(updated), 0o600); err != nil {
		m.mu.Unlock()
		return ControlPortApplyResult{}, fmt.Errorf("write control.env: %w", err)
	}

	done := make(chan struct{})
	m.inProgress = true
	m.lastDone = done
	m.mu.Unlock()

	go m.restartAndVerify(host, oldPort, newPort, origBytes, done)

	return ControlPortApplyResult{
		Host:    host,
		OldPort: oldPort,
		Port:    newPort,
		URL:     formatControlURL(host, newPort),
	}, nil
}

// WaitPending blocks until any in-flight port switch completes (used in tests).
func (m *ControlPortManager) WaitPending() {
	m.mu.Lock()
	done := m.lastDone
	m.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (m *ControlPortManager) restartAndVerify(host string, oldPort, newPort int, origBytes []byte, done chan struct{}) {
	defer func() {
		m.mu.Lock()
		m.inProgress = false
		m.mu.Unlock()
		close(done)
	}()

	time.Sleep(m.restartDelay())

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	runner := m.runner()
	if out, err := runner.Run(ctx, "", "systemctl", "restart", "omb-control.service"); err != nil {
		log.Printf("oh my boot_: restart omb-control on port %d failed: %v (%s); rolling back to %d",
			newPort, err, strings.TrimSpace(string(out)), oldPort)
		m.rollback(origBytes, oldPort)
		return
	}

	attempts := m.probeAttempts()
	interval := m.probeInterval()
	var lastErr error
	for i := 0; i < attempts; i++ {
		probeCtx, probeCancel := context.WithTimeout(ctx, 3*time.Second)
		err := m.probeHealth(probeCtx, host, newPort)
		probeCancel()
		if err == nil {
			log.Printf("oh my boot_: omb-control HTTPS port switched %d -> %d (%s)", oldPort, newPort, formatControlURL(host, newPort))
			return
		}
		lastErr = err
		if i+1 < attempts {
			time.Sleep(interval)
		}
	}

	log.Printf("oh my boot_: omb-control failed health check on port %d (%v); rolling back to %d", newPort, lastErr, oldPort)
	m.rollback(origBytes, oldPort)
}

func (m *ControlPortManager) rollback(origBytes []byte, oldPort int) {
	if err := writeAtomic(m.envPath(), origBytes, 0o600); err != nil {
		log.Printf("oh my boot_: rollback control.env to port %d failed: %v", oldPort, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if out, err := m.runner().Run(ctx, "", "systemctl", "restart", "omb-control.service"); err != nil {
		log.Printf("oh my boot_: rollback restart omb-control on port %d failed: %v (%s)", oldPort, err, strings.TrimSpace(string(out)))
	}
}

func parseControlListenEnv(content string) (host string, port int, err error) {
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		k, v, ok := strings.Cut(trimmed, "=")
		if !ok || strings.TrimSpace(k) != "OMB_CONTROL_LISTEN" {
			continue
		}
		v = strings.TrimSpace(v)
		v = strings.Trim(v, `"'`)
		h, pStr, splitErr := net.SplitHostPort(v)
		if splitErr != nil || h == "" || pStr == "" {
			return "", 0, fmt.Errorf("invalid OMB_CONTROL_LISTEN %q", v)
		}
		p, convErr := strconv.Atoi(pStr)
		if convErr != nil || p < 1 || p > 65535 {
			return "", 0, fmt.Errorf("invalid port in OMB_CONTROL_LISTEN %q", v)
		}
		return h, p, nil
	}
	return "", 0, fmt.Errorf("OMB_CONTROL_LISTEN not found in control.env")
}

func replaceControlListenEnv(content, newListen string) string {
	lines := strings.Split(content, "\n")
	replaced := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if k, _, ok := strings.Cut(trimmed, "="); ok && strings.TrimSpace(k) == "OMB_CONTROL_LISTEN" {
			lines[i] = "OMB_CONTROL_LISTEN=" + newListen
			replaced = true
			break
		}
	}
	if !replaced {
		if len(lines) > 0 && lines[len(lines)-1] == "" {
			lines[len(lines)-1] = "OMB_CONTROL_LISTEN=" + newListen
			lines = append(lines, "")
		} else {
			lines = append(lines, "OMB_CONTROL_LISTEN="+newListen)
		}
	}
	return strings.Join(lines, "\n")
}
