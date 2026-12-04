package control

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"
)

var (
	maxSFTPConcurrentConns           = 16
	sftpHandshakeTimeout             = 15 * time.Second
	maxSFTPAuthFailuresPerMin        = 10
	minSFTPFreeBytes          uint64 = 512 << 20
)

type SFTPHooks struct {
	Authenticate       func(ctx context.Context, username, password string) (User, error)
	IsLocalMaintenance func(ctx context.Context) bool
	IsISOProtected     func(ctx context.Context, relPath string) bool
	OnISOUploaded      func(ctx context.Context, user User, relPath string)
}

type sftpConnInfo struct {
	userID int64
	mode   string
}

type LocalSFTPServer struct {
	rootDir            string
	osDriversRoot      string
	hostKeyPath        string
	hooks              SFTPHooks
	sshConfig          *ssh.ServerConfig
	hostKeyFingerprint string

	mu           sync.Mutex
	listener     net.Listener
	running      bool
	listenAddr   string
	conns        map[net.Conn]sftpConnInfo
	cancel       context.CancelFunc
	authMu       sync.Mutex
	authFailures map[string][]time.Time
}

func NewLocalSFTPServer(rootDir, hostKeyPath string, hooks SFTPHooks) *LocalSFTPServer {
	cleanRoot := filepath.Clean(rootDir)
	if realRoot, err := filepath.EvalSymlinks(cleanRoot); err == nil {
		cleanRoot = realRoot
	}
	s := &LocalSFTPServer{
		rootDir:     cleanRoot,
		hostKeyPath: filepath.Clean(hostKeyPath),
		hooks:       hooks,
		conns:       make(map[net.Conn]sftpConnInfo),
	}
	s.initHostKeyAndConfig()
	return s
}

// SetOSDriversRoot attaches a virtual /os-drivers directory backed by dir.
func (s *LocalSFTPServer) SetOSDriversRoot(dir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(dir) == "" {
		s.osDriversRoot = ""
		return
	}
	clean := filepath.Clean(dir)
	if realDir, err := filepath.EvalSymlinks(clean); err == nil {
		clean = realDir
	}
	s.osDriversRoot = clean
}

type sftpVirtualDirEntry struct {
	name string
	info os.FileInfo
}

func (e sftpVirtualDirEntry) Name() string               { return e.name }
func (e sftpVirtualDirEntry) IsDir() bool                { return e.info.IsDir() }
func (e sftpVirtualDirEntry) Type() os.FileMode          { return e.info.Mode().Type() }
func (e sftpVirtualDirEntry) Info() (os.FileInfo, error) { return e.info, nil }

func (s *LocalSFTPServer) initHostKeyAndConfig() {
	if err := os.MkdirAll(filepath.Dir(s.hostKeyPath), 0755); err != nil {
		// Ignore error if directory already exists
	}

	keyData, err := os.ReadFile(s.hostKeyPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			_, priv, genErr := ed25519.GenerateKey(rand.Reader)
			if genErr == nil {
				block, mErr := ssh.MarshalPrivateKey(priv, "")
				if mErr != nil {
					der, _ := x509.MarshalPKCS8PrivateKey(priv)
					block = &pem.Block{Type: "PRIVATE KEY", Bytes: der}
				}
				keyData = pem.EncodeToMemory(block)
				_ = os.WriteFile(s.hostKeyPath, keyData, 0600)
			}
		}
	}

	authPassword := func(conn ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		if s.hooks.Authenticate == nil {
			log.Printf("sftp: auth failed: hooks not configured")
			return nil, errors.New("auth not configured")
		}
		ip := sftpRemoteIP(conn.RemoteAddr())
		if s.isAuthRateLimited(ip, time.Now()) {
			log.Printf("sftp: auth rate-limited for user %q from %s", conn.User(), conn.RemoteAddr())
			return nil, errors.New("too many failed authentication attempts")
		}
		user, err := s.hooks.Authenticate(context.Background(), conn.User(), string(password))
		if err != nil {
			s.recordAuthFailure(ip, time.Now())
			log.Printf("sftp: auth failed for user %q from %s: %v", conn.User(), conn.RemoteAddr(), err)
			return nil, err
		}
		if !user.Enabled || (user.FSAccessMode != "ro" && user.FSAccessMode != "rw") {
			s.recordAuthFailure(ip, time.Now())
			log.Printf("sftp: access denied for user %q (enabled=%v, mode=%s) from %s", user.Username, user.Enabled, user.FSAccessMode, conn.RemoteAddr())
			return nil, errors.New("access denied")
		}
		log.Printf("sftp: user %q (id=%d, mode=%s) authenticated from %s", user.Username, user.ID, user.FSAccessMode, conn.RemoteAddr())
		return &ssh.Permissions{
			Extensions: map[string]string{
				"username": user.Username,
				"user_id":  fmt.Sprint(user.ID),
				"mode":     user.FSAccessMode,
			},
		}, nil
	}

	cfg := &ssh.ServerConfig{
		PasswordCallback: authPassword,
		KeyboardInteractiveCallback: func(conn ssh.ConnMetadata, client ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			answers, err := client(conn.User(), "", []string{"Password: "}, []bool{false})
			if err != nil || len(answers) == 0 {
				return nil, errors.New("keyboard-interactive auth failed")
			}
			return authPassword(conn, []byte(answers[0]))
		},
	}

	if len(keyData) > 0 {
		signer, err := ssh.ParsePrivateKey(keyData)
		if err == nil {
			cfg.AddHostKey(signer)
			s.hostKeyFingerprint = ssh.FingerprintSHA256(signer.PublicKey())
		}
	}

	s.sshConfig = cfg
}

func (s *LocalSFTPServer) HostKeyFingerprint() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hostKeyFingerprint
}

func (s *LocalSFTPServer) Running() (bool, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running, s.listenAddr
}

func (s *LocalSFTPServer) Apply(enabled bool, host string, port int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !enabled {
		if s.running {
			s.running = false
			s.listenAddr = ""
			if s.listener != nil {
				_ = s.listener.Close()
				s.listener = nil
			}
			if s.cancel != nil {
				s.cancel()
				s.cancel = nil
			}
			for c := range s.conns {
				_ = c.Close()
			}
			s.conns = make(map[net.Conn]sftpConnInfo)
		}
		return nil
	}

	target := net.JoinHostPort(host, strconv.Itoa(port))
	if s.running && s.listener != nil && port != 0 && s.listenAddr == target {
		return nil
	}

	// Close existing listener before starting new one
	if s.listener != nil {
		_ = s.listener.Close()
		s.listener = nil
	}
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	for c := range s.conns {
		_ = c.Close()
	}
	s.conns = make(map[net.Conn]sftpConnInfo)

	l, err := net.Listen("tcp", target)
	if err != nil {
		s.running = false
		s.listenAddr = ""
		return err
	}

	s.listener = l
	s.listenAddr = l.Addr().String()
	s.running = true

	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel

	go s.acceptLoop(ctx, l)
	return nil
}

func (s *LocalSFTPServer) Close() error {
	return s.Apply(false, "", 0)
}

func sftpRemoteIP(addr net.Addr) string {
	if addr == nil {
		return ""
	}
	host, _, err := net.SplitHostPort(addr.String())
	if err == nil && host != "" {
		return host
	}
	return addr.String()
}

func (s *LocalSFTPServer) isAuthRateLimited(ip string, now time.Time) bool {
	if ip == "" || maxSFTPAuthFailuresPerMin <= 0 {
		return false
	}
	cutoff := now.Add(-time.Minute)
	s.authMu.Lock()
	defer s.authMu.Unlock()
	list := s.authFailures[ip]
	kept := list[:0]
	for _, ts := range list {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) == 0 {
		delete(s.authFailures, ip)
		return false
	}
	s.authFailures[ip] = kept
	return len(kept) >= maxSFTPAuthFailuresPerMin
}

func (s *LocalSFTPServer) recordAuthFailure(ip string, now time.Time) {
	if ip == "" || maxSFTPAuthFailuresPerMin <= 0 {
		return
	}
	cutoff := now.Add(-time.Minute)
	s.authMu.Lock()
	defer s.authMu.Unlock()
	if s.authFailures == nil {
		s.authFailures = make(map[string][]time.Time)
	}
	if len(s.authFailures) >= 1024 {
		for k, list := range s.authFailures {
			kept := list[:0]
			for _, ts := range list {
				if ts.After(cutoff) {
					kept = append(kept, ts)
				}
			}
			if len(kept) == 0 {
				delete(s.authFailures, k)
			} else {
				s.authFailures[k] = kept
			}
		}
		if len(s.authFailures) >= 1024 {
			clear(s.authFailures)
		}
	}
	list := s.authFailures[ip]
	kept := list[:0]
	for _, ts := range list {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	kept = append(kept, now)
	s.authFailures[ip] = kept
}

func (s *LocalSFTPServer) hasFreeSpace(writeLen uint64) bool {
	if minSFTPFreeBytes == 0 {
		return true
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(s.rootDir, &st); err != nil {
		return true
	}
	avail := st.Bavail * uint64(st.Bsize)
	return avail >= minSFTPFreeBytes+writeLen
}

func (s *LocalSFTPServer) tryTrackConn(c net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if maxSFTPConcurrentConns > 0 && len(s.conns) >= maxSFTPConcurrentConns {
		return false
	}
	s.conns[c] = sftpConnInfo{}
	return true
}

func (s *LocalSFTPServer) trackConn(c net.Conn, add bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if add {
		s.conns[c] = sftpConnInfo{}
	} else {
		delete(s.conns, c)
	}
}

func (s *LocalSFTPServer) setConnUser(c net.Conn, userID int64, mode string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.conns[c]; ok {
		s.conns[c] = sftpConnInfo{userID: userID, mode: mode}
	}
}

func (s *LocalSFTPServer) DisconnectUsers(userIDs ...int64) {
	if len(userIDs) == 0 {
		return
	}
	drop := make(map[int64]struct{}, len(userIDs))
	for _, id := range userIDs {
		drop[id] = struct{}{}
	}
	s.mu.Lock()
	var toClose []net.Conn
	for c, info := range s.conns {
		if _, ok := drop[info.userID]; ok {
			toClose = append(toClose, c)
			delete(s.conns, c)
		}
	}
	s.mu.Unlock()
	for _, c := range toClose {
		_ = c.Close()
	}
}

func (s *LocalSFTPServer) DisconnectAll() {
	s.mu.Lock()
	toClose := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		toClose = append(toClose, c)
	}
	s.conns = make(map[net.Conn]sftpConnInfo)
	s.mu.Unlock()
	for _, c := range toClose {
		_ = c.Close()
	}
}

func (s *LocalSFTPServer) ReconcileUsers(allowed map[int64]string) {
	s.mu.Lock()
	var toClose []net.Conn
	for c, info := range s.conns {
		if info.userID == 0 {
			continue
		}
		mode, ok := allowed[info.userID]
		if !ok || mode != info.mode {
			toClose = append(toClose, c)
			delete(s.conns, c)
		}
	}
	s.mu.Unlock()
	for _, c := range toClose {
		_ = c.Close()
	}
}

func (s *LocalSFTPServer) acceptLoop(ctx context.Context, l net.Listener) {
	for {
		conn, err := l.Accept()
		if err != nil {
			select {
			case <-ctx.Done():
				return
			default:
				s.mu.Lock()
				running := s.running
				s.mu.Unlock()
				if !running {
					return
				}
				continue
			}
		}

		if !s.tryTrackConn(conn) {
			log.Printf("sftp: connection limit reached, rejecting %s", conn.RemoteAddr())
			_ = conn.Close()
			continue
		}
		go func(c net.Conn) {
			defer s.trackConn(c, false)
			defer c.Close()
			s.handleSSHConn(ctx, c)
		}(conn)
	}
}

func (s *LocalSFTPServer) handleSSHConn(ctx context.Context, conn net.Conn) {
	if sftpHandshakeTimeout > 0 {
		_ = conn.SetDeadline(time.Now().Add(sftpHandshakeTimeout))
	}
	sshConn, chans, reqs, err := ssh.NewServerConn(conn, s.sshConfig)
	if err != nil {
		log.Printf("sftp: handshake failed from %s: %v", conn.RemoteAddr(), err)
		return
	}
	_ = conn.SetDeadline(time.Time{})
	defer sshConn.Close()

	go ssh.DiscardRequests(reqs)

	user := User{
		Username:     sshConn.Permissions.Extensions["username"],
		FSAccessMode: sshConn.Permissions.Extensions["mode"],
		Enabled:      true,
	}
	if idStr := sshConn.Permissions.Extensions["user_id"]; idStr != "" {
		var id int64
		if _, err := fmt.Sscanf(idStr, "%d", &id); err == nil {
			user.ID = id
		}
	}
	s.setConnUser(conn, user.ID, user.FSAccessMode)

	for newChannel := range chans {
		if newChannel.ChannelType() != "session" {
			log.Printf("sftp: rejected non-session channel %q from %s", newChannel.ChannelType(), conn.RemoteAddr())
			_ = newChannel.Reject(ssh.Prohibited, "only session channel is allowed")
			continue
		}

		channel, requests, err := newChannel.Accept()
		if err != nil {
			log.Printf("sftp: accept channel failed from %s: %v", conn.RemoteAddr(), err)
			continue
		}

		go s.handleSessionRequests(ctx, channel, requests, user)
	}
}

func (s *LocalSFTPServer) handleSessionRequests(ctx context.Context, channel ssh.Channel, requests <-chan *ssh.Request, user User) {
	for req := range requests {
		switch req.Type {
		case "subsystem":
			subsystem, _, _ := getSFTPString(req.Payload)
			if subsystem == "sftp" {
				_ = req.Reply(true, nil)
				log.Printf("sftp: session opened for %q", user.Username)
				s.handleSFTP(ctx, channel, user)
				return
			}
			log.Printf("sftp: rejected subsystem %q from %q", subsystem, user.Username)
			_ = req.Reply(false, nil)
		default:
			log.Printf("sftp: rejected request type %q from %q", req.Type, user.Username)
			_ = req.Reply(false, nil)
		}
	}
}

type sftpHandleEntry struct {
	id         string
	file       *os.File
	relPath    string
	absPath    string
	isDir      bool
	dirEntries []os.DirEntry
	dirOffset  int
	isWrite    bool
	user       User
}

func (s *LocalSFTPServer) sanitizePath(clientPath string) (string, string, uint32) {
	return s.sanitizePathInternal(clientPath, false)
}

func (s *LocalSFTPServer) sanitizePathAllowVeto(clientPath string) (string, string, uint32) {
	return s.sanitizePathInternal(clientPath, true)
}

func (s *LocalSFTPServer) sanitizePathInternal(clientPath string, allowVeto bool) (string, string, uint32) {
	toSlash := filepath.ToSlash(clientPath)

	for _, part := range strings.Split(toSlash, "/") {
		if part == ".." {
			return "", "", sftpStatusPermissionDenied
		}
		if !allowVeto && isVetoName(part) {
			return "", "", sftpStatusPermissionDenied
		}
	}
	if strings.HasPrefix(toSlash, "../") || toSlash == ".." {
		return "", "", sftpStatusPermissionDenied
	}

	cleanRel := filepath.Clean(strings.TrimPrefix(toSlash, "/"))
	if cleanRel == "." || cleanRel == "" {
		cleanRel = ""
	}

	baseRoot := s.rootDir
	subRel := cleanRel
	s.mu.Lock()
	osDriversRoot := s.osDriversRoot
	s.mu.Unlock()
	if osDriversRoot != "" && (cleanRel == "os-drivers" || strings.HasPrefix(cleanRel, "os-drivers/")) {
		baseRoot = osDriversRoot
		subRel = strings.TrimPrefix(strings.TrimPrefix(cleanRel, "os-drivers"), "/")
	}

	absPath := filepath.Clean(filepath.Join(baseRoot, subRel))

	rel, err := filepath.Rel(baseRoot, absPath)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.HasPrefix(rel, "../") {
		return "", "", sftpStatusPermissionDenied
	}

	// Step-by-step Lstat check rejects any symlink component, including a
	// dangling symlink at the leaf path before O_CREAT can follow it.
	if subRel != "" {
		curr := baseRoot
		for _, part := range strings.Split(filepath.ToSlash(subRel), "/") {
			if part == "" || part == "." {
				continue
			}
			curr = filepath.Join(curr, part)
			if fi, lerr := os.Lstat(curr); lerr == nil {
				if fi.Mode()&os.ModeSymlink != 0 {
					return "", "", sftpStatusPermissionDenied
				}
			} else if !errors.Is(lerr, os.ErrNotExist) {
				return "", "", sftpStatusPermissionDenied
			}
		}
	}

	// Verify symlinks do not escape baseRoot
	realRoot := baseRoot
	if r, err := filepath.EvalSymlinks(baseRoot); err == nil {
		realRoot = r
	}

	if target, err := filepath.EvalSymlinks(absPath); err == nil {
		targetRel, err := filepath.Rel(realRoot, target)
		if err != nil || targetRel == ".." || strings.HasPrefix(targetRel, ".."+string(filepath.Separator)) || strings.HasPrefix(targetRel, "../") {
			return "", "", sftpStatusPermissionDenied
		}
	} else {
		// If target doesn't exist yet, check nearest existing ancestor dir
		curr := filepath.Dir(absPath)
		for {
			targetParent, err := filepath.EvalSymlinks(curr)
			if err == nil {
				parentRel, err := filepath.Rel(realRoot, targetParent)
				if err != nil || parentRel == ".." || strings.HasPrefix(parentRel, ".."+string(filepath.Separator)) || strings.HasPrefix(parentRel, "../") {
					return "", "", sftpStatusPermissionDenied
				}
				break
			}
			next := filepath.Dir(curr)
			if next == curr || len(curr) <= len(baseRoot) {
				break
			}
			curr = next
		}
	}

	return cleanRel, absPath, sftpStatusOK
}

func isVetoName(name string) bool {
	base := filepath.Base(name)
	if base == ".DS_Store" || base == "Thumbs.db" || base == "desktop.ini" {
		return true
	}
	if strings.HasPrefix(base, "._") {
		return true
	}
	return false
}

func (s *LocalSFTPServer) canWrite(ctx context.Context, user User) bool {
	if user.FSAccessMode != "rw" {
		return false
	}
	if s.hooks.IsLocalMaintenance != nil && s.hooks.IsLocalMaintenance(ctx) {
		return false
	}
	return true
}

func (s *LocalSFTPServer) isProtected(ctx context.Context, relPath string) bool {
	if s.hooks.IsISOProtected == nil {
		return false
	}
	clean := filepath.Clean(strings.TrimPrefix(filepath.ToSlash(relPath), "/"))
	if clean == "os-drivers" || strings.HasPrefix(clean, "os-drivers/") {
		return false
	}
	return s.hooks.IsISOProtected(ctx, clean)
}

func (s *LocalSFTPServer) handleSFTP(ctx context.Context, ch ssh.Channel, user User) {
	defer ch.Close()

	rootFS, rootErr := os.OpenRoot(s.rootDir)
	if rootErr != nil {
		log.Printf("sftp: open root %q failed: %v", s.rootDir, rootErr)
		return
	}
	defer rootFS.Close()

	s.mu.Lock()
	osDriversRoot := s.osDriversRoot
	s.mu.Unlock()
	var osDriversFS *os.Root
	if osDriversRoot != "" {
		if opened, err := os.OpenRoot(osDriversRoot); err == nil {
			osDriversFS = opened
			defer osDriversFS.Close()
		}
	}

	resolveFS := func(rel string) (*os.Root, string, bool) {
		if osDriversFS != nil && (rel == "os-drivers" || strings.HasPrefix(rel, "os-drivers/")) {
			sub := strings.TrimPrefix(strings.TrimPrefix(rel, "os-drivers"), "/")
			return osDriversFS, sub, true
		}
		return rootFS, rel, false
	}

	handles := make(map[string]*sftpHandleEntry)
	var handleSeq uint64

	defer func() {
		for _, h := range handles {
			if h.file != nil {
				_ = h.file.Close()
			}
		}
	}()

	for {
		typ, payload, err := readSFTPPacket(ch)
		if err != nil {
			log.Printf("sftp: session ended for %q: %v", user.Username, err)
			return
		}
		log.Printf("sftp: packet %d len %d from %q", typ, len(payload), user.Username)

		switch typ {
		case sftpFXPInit:
			_ = sendSFTPPacket(ch, sftpFXPVersion, []byte{0, 0, 0, 3})

		case sftpFXPRealpath:
			id, rest, err := getUint32(payload)
			if err != nil {
				return
			}
			p, _, _ := getSFTPString(rest)
			if p == "" || p == "." || p == "/" {
				p = "/"
			} else {
				rel, _, status := s.sanitizePath(p)
				if status != sftpStatusOK {
					_ = sendSFTPStatus(ch, id, status, "path denied")
					continue
				}
				p = "/" + rel
			}
			_ = sendSFTPName(ch, id, []sftpNameEntry{{
				filename: p,
				longname: p,
				attrs:    sftpAttrs{flags: 0},
			}})

		case sftpFXPOpen:
			id, rest, err := getUint32(payload)
			if err != nil {
				return
			}
			pathStr, rest, err := getSFTPString(rest)
			if err != nil {
				_ = sendSFTPStatus(ch, id, sftpStatusBadMessage, "bad path")
				continue
			}
			flags, _, err := getUint32(rest)
			if err != nil {
				_ = sendSFTPStatus(ch, id, sftpStatusBadMessage, "bad flags")
				continue
			}

			rel, abs, status := s.sanitizePath(pathStr)
			if status != sftpStatusOK {
				_ = sendSFTPStatus(ch, id, status, "permission denied")
				continue
			}

			isWriteReq := (flags & (sftpFXFWrite | sftpFXFCreat | sftpFXFTrunc | sftpFXFAppend)) != 0
			if isWriteReq {
				if !s.canWrite(ctx, user) {
					_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
					continue
				}
				if s.isProtected(ctx, rel) {
					_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "protected iso")
					continue
				}
			}
			if len(handles) >= 64 {
				_ = sendSFTPStatus(ch, id, sftpStatusFailure, "too many open handles")
				continue
			}

			osFlags := 0
			if (flags&sftpFXFRead != 0) && (flags&sftpFXFWrite != 0) {
				osFlags = os.O_RDWR
			} else if flags&sftpFXFWrite != 0 {
				osFlags = os.O_WRONLY
			} else {
				osFlags = os.O_RDONLY
			}
			if flags&sftpFXFAppend != 0 {
				osFlags |= os.O_APPEND
			}
			if flags&sftpFXFCreat != 0 {
				osFlags |= os.O_CREATE
			}
			if flags&sftpFXFTrunc != 0 {
				osFlags |= os.O_TRUNC
			}
			if flags&sftpFXFExcl != 0 {
				osFlags |= os.O_EXCL
			}

			targetFS, subRel, isOSDrivers := resolveFS(rel)
			if subRel == "" {
				_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
				continue
			}
			dirMode := os.FileMode(0770)
			if isOSDrivers {
				dirMode = 0775
			}

			if flags&sftpFXFCreat != 0 {
				parentRel := filepath.Dir(subRel)
				if parentRel != "" && parentRel != "." {
					if mkErr := targetFS.MkdirAll(parentRel, dirMode); mkErr != nil {
						_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
						continue
					}
					curr := parentRel
					for curr != "" && curr != "." && curr != "/" {
						if cerr := targetFS.Chmod(curr, dirMode|os.ModeSetgid); cerr != nil {
							_ = targetFS.Chmod(curr, dirMode)
						}
						next := filepath.Dir(curr)
						if next == curr {
							break
						}
						curr = next
					}
				}
			}

			file, err := targetFS.OpenFile(subRel, osFlags, 0664)
			if flags&sftpFXFCreat != 0 && err == nil {
				_ = file.Chmod(0664)
			}
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					_ = sendSFTPStatus(ch, id, sftpStatusNoSuchFile, "no such file")
				} else if errors.Is(err, os.ErrPermission) {
					_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
				} else {
					_ = sendSFTPStatus(ch, id, sftpStatusFailure, err.Error())
				}
				continue
			}

			seq := atomic.AddUint64(&handleSeq, 1)
			hID := fmt.Sprintf("f%d", seq)
			handles[hID] = &sftpHandleEntry{
				id:      hID,
				file:    file,
				relPath: rel,
				absPath: abs,
				isWrite: isWriteReq,
				user:    user,
			}
			_ = sendSFTPHandle(ch, id, hID)

		case sftpFXPClose:
			id, rest, err := getUint32(payload)
			if err != nil {
				return
			}
			hID, _, err := getSFTPString(rest)
			if err != nil {
				_ = sendSFTPStatus(ch, id, sftpStatusBadMessage, "bad handle")
				continue
			}
			h, ok := handles[hID]
			if !ok {
				_ = sendSFTPStatus(ch, id, sftpStatusFailure, "invalid handle")
				continue
			}
			delete(handles, hID)
			if h.file != nil {
				_ = h.file.Close()
				if h.isWrite {
					_ = os.Chmod(h.absPath, 0664)
					if !strings.HasPrefix(h.relPath, "os-drivers/") && strings.EqualFold(filepath.Ext(h.relPath), ".iso") {
						if s.hooks.OnISOUploaded != nil {
							s.hooks.OnISOUploaded(ctx, h.user, h.relPath)
						}
					}
				}
			}
			_ = sendSFTPStatus(ch, id, sftpStatusOK, "ok")

		case sftpFXPRead:
			id, rest, err := getUint32(payload)
			if err != nil {
				return
			}
			hID, rest, err := getSFTPString(rest)
			if err != nil {
				_ = sendSFTPStatus(ch, id, sftpStatusBadMessage, "bad handle")
				continue
			}
			offset, rest, err := getUint64(rest)
			if err != nil {
				_ = sendSFTPStatus(ch, id, sftpStatusBadMessage, "bad offset")
				continue
			}
			length, _, err := getUint32(rest)
			if err != nil {
				_ = sendSFTPStatus(ch, id, sftpStatusBadMessage, "bad length")
				continue
			}
			h, ok := handles[hID]
			if !ok || h.file == nil {
				_ = sendSFTPStatus(ch, id, sftpStatusFailure, "invalid handle")
				continue
			}
			if length > 256*1024 {
				length = 256 * 1024
			}
			buf := make([]byte, length)
			n, err := h.file.ReadAt(buf, int64(offset))
			if n > 0 {
				_ = sendSFTPData(ch, id, buf[:n])
			} else if err == io.EOF || n == 0 {
				_ = sendSFTPStatus(ch, id, sftpStatusEOF, "eof")
			} else {
				_ = sendSFTPStatus(ch, id, sftpStatusFailure, err.Error())
			}

		case sftpFXPWrite:
			id, rest, err := getUint32(payload)
			if err != nil {
				return
			}
			hID, rest, err := getSFTPString(rest)
			if err != nil {
				_ = sendSFTPStatus(ch, id, sftpStatusBadMessage, "bad handle")
				continue
			}
			offset, rest, err := getUint64(rest)
			if err != nil {
				_ = sendSFTPStatus(ch, id, sftpStatusBadMessage, "bad offset")
				continue
			}
			dataStr, _, err := getSFTPString(rest)
			if err != nil {
				_ = sendSFTPStatus(ch, id, sftpStatusBadMessage, "bad data")
				continue
			}
			h, ok := handles[hID]
			if !ok || h.file == nil || !h.isWrite {
				_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
				continue
			}
			if !s.canWrite(ctx, user) {
				_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
				continue
			}
			if s.isProtected(ctx, h.relPath) {
				_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "protected iso")
				continue
			}
			data := []byte(dataStr)
			if !s.hasFreeSpace(uint64(len(data))) {
				_ = sendSFTPStatus(ch, id, sftpStatusFailure, "insufficient disk space")
				continue
			}
			_, err = h.file.WriteAt(data, int64(offset))
			if err != nil {
				_ = sendSFTPStatus(ch, id, sftpStatusFailure, err.Error())
				continue
			}
			_ = sendSFTPStatus(ch, id, sftpStatusOK, "ok")

		case sftpFXPOpendir:
			id, rest, err := getUint32(payload)
			if err != nil {
				return
			}
			pathStr, _, err := getSFTPString(rest)
			if err != nil {
				_ = sendSFTPStatus(ch, id, sftpStatusBadMessage, "bad path")
				continue
			}
			rel, abs, status := s.sanitizePath(pathStr)
			if status != sftpStatusOK {
				_ = sendSFTPStatus(ch, id, status, "permission denied")
				continue
			}
			if len(handles) >= 64 {
				_ = sendSFTPStatus(ch, id, sftpStatusFailure, "too many open handles")
				continue
			}
			entries, err := os.ReadDir(abs)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					_ = sendSFTPStatus(ch, id, sftpStatusNoSuchFile, "no such directory")
				} else if errors.Is(err, os.ErrPermission) {
					_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
				} else {
					_ = sendSFTPStatus(ch, id, sftpStatusFailure, err.Error())
				}
				continue
			}
			var filtered []os.DirEntry
			hasOSDrivers := false
			for _, e := range entries {
				if isVetoName(e.Name()) {
					continue
				}
				if e.Name() == "os-drivers" {
					hasOSDrivers = true
				}
				filtered = append(filtered, e)
			}
			if rel == "" && osDriversRoot != "" && !hasOSDrivers {
				if fi, statErr := os.Stat(osDriversRoot); statErr == nil && fi.IsDir() {
					filtered = append(filtered, sftpVirtualDirEntry{name: "os-drivers", info: fi})
				}
			}
			seq := atomic.AddUint64(&handleSeq, 1)
			hID := fmt.Sprintf("d%d", seq)
			handles[hID] = &sftpHandleEntry{
				id:         hID,
				relPath:    rel,
				absPath:    abs,
				isDir:      true,
				dirEntries: filtered,
				dirOffset:  0,
				user:       user,
			}
			_ = sendSFTPHandle(ch, id, hID)

		case sftpFXPReaddir:
			id, rest, err := getUint32(payload)
			if err != nil {
				return
			}
			hID, _, err := getSFTPString(rest)
			if err != nil {
				_ = sendSFTPStatus(ch, id, sftpStatusBadMessage, "bad handle")
				continue
			}
			h, ok := handles[hID]
			if !ok || !h.isDir {
				_ = sendSFTPStatus(ch, id, sftpStatusFailure, "invalid handle")
				continue
			}
			if h.dirOffset >= len(h.dirEntries) {
				_ = sendSFTPStatus(ch, id, sftpStatusEOF, "eof")
				continue
			}
			batchSize := 64
			end := h.dirOffset + batchSize
			if end > len(h.dirEntries) {
				end = len(h.dirEntries)
			}
			batch := h.dirEntries[h.dirOffset:end]
			h.dirOffset = end
			var names []sftpNameEntry
			for _, e := range batch {
				fi, err := e.Info()
				if err != nil {
					continue
				}
				names = append(names, sftpNameEntry{
					filename: e.Name(),
					longname: formatLongname(e.Name(), fi),
					attrs:    attrsFromFileInfo(fi),
				})
			}
			_ = sendSFTPName(ch, id, names)

		case sftpFXPStat, sftpFXPLstat:
			id, rest, err := getUint32(payload)
			if err != nil {
				return
			}
			pathStr, _, err := getSFTPString(rest)
			if err != nil {
				_ = sendSFTPStatus(ch, id, sftpStatusBadMessage, "bad path")
				continue
			}
			_, abs, status := s.sanitizePath(pathStr)
			if status != sftpStatusOK {
				_ = sendSFTPStatus(ch, id, status, "permission denied")
				continue
			}
			var fi os.FileInfo
			if typ == sftpFXPStat {
				fi, err = os.Stat(abs)
			} else {
				fi, err = os.Lstat(abs)
			}
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					_ = sendSFTPStatus(ch, id, sftpStatusNoSuchFile, "no such file")
				} else if errors.Is(err, os.ErrPermission) {
					_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
				} else {
					_ = sendSFTPStatus(ch, id, sftpStatusFailure, err.Error())
				}
				continue
			}
			_ = sendSFTPAttrs(ch, id, attrsFromFileInfo(fi))

		case sftpFXPFstat:
			id, rest, err := getUint32(payload)
			if err != nil {
				return
			}
			hID, _, err := getSFTPString(rest)
			if err != nil {
				_ = sendSFTPStatus(ch, id, sftpStatusBadMessage, "bad handle")
				continue
			}
			h, ok := handles[hID]
			if !ok || h.file == nil {
				_ = sendSFTPStatus(ch, id, sftpStatusFailure, "invalid handle")
				continue
			}
			fi, err := h.file.Stat()
			if err != nil {
				_ = sendSFTPStatus(ch, id, sftpStatusFailure, err.Error())
				continue
			}
			_ = sendSFTPAttrs(ch, id, attrsFromFileInfo(fi))

		case sftpFXPRemove:
			id, rest, err := getUint32(payload)
			if err != nil {
				return
			}
			pathStr, _, err := getSFTPString(rest)
			if err != nil {
				_ = sendSFTPStatus(ch, id, sftpStatusBadMessage, "bad path")
				continue
			}
			rel, _, status := s.sanitizePath(pathStr)
			if status != sftpStatusOK && isVetoName(filepath.Base(pathStr)) {
				rel, _, status = s.sanitizePathAllowVeto(pathStr)
			}
			if status != sftpStatusOK || rel == "" {
				if status == sftpStatusOK {
					status = sftpStatusPermissionDenied
				}
				_ = sendSFTPStatus(ch, id, status, "permission denied")
				continue
			}
			if !s.canWrite(ctx, user) {
				_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
				continue
			}
			if s.isProtected(ctx, rel) {
				_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "protected iso")
				continue
			}
			targetFS, subRel, _ := resolveFS(rel)
			if subRel == "" {
				_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
				continue
			}
			err = targetFS.Remove(subRel)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					_ = sendSFTPStatus(ch, id, sftpStatusNoSuchFile, "no such file")
				} else if errors.Is(err, os.ErrPermission) {
					_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
				} else {
					_ = sendSFTPStatus(ch, id, sftpStatusFailure, err.Error())
				}
				continue
			}
			_ = sendSFTPStatus(ch, id, sftpStatusOK, "ok")

		case sftpFXPRename:
			id, rest, err := getUint32(payload)
			if err != nil {
				return
			}
			oldPathStr, rest, err := getSFTPString(rest)
			if err != nil {
				_ = sendSFTPStatus(ch, id, sftpStatusBadMessage, "bad old path")
				continue
			}
			newPathStr, _, err := getSFTPString(rest)
			if err != nil {
				_ = sendSFTPStatus(ch, id, sftpStatusBadMessage, "bad new path")
				continue
			}
			oldRel, _, statusOld := s.sanitizePath(oldPathStr)
			if statusOld != sftpStatusOK || oldRel == "" {
				if statusOld == sftpStatusOK {
					statusOld = sftpStatusPermissionDenied
				}
				_ = sendSFTPStatus(ch, id, statusOld, "permission denied")
				continue
			}
			newRel, _, statusNew := s.sanitizePath(newPathStr)
			if statusNew != sftpStatusOK || newRel == "" {
				if statusNew == sftpStatusOK {
					statusNew = sftpStatusPermissionDenied
				}
				_ = sendSFTPStatus(ch, id, statusNew, "permission denied")
				continue
			}
			if !s.canWrite(ctx, user) {
				_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
				continue
			}
			if s.isProtected(ctx, oldRel) || s.isProtected(ctx, newRel) {
				_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "protected iso")
				continue
			}
			oldFS, oldSub, oldIsOS := resolveFS(oldRel)
			_, newSub, newIsOS := resolveFS(newRel)
			if oldIsOS != newIsOS || oldSub == "" || newSub == "" {
				_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
				continue
			}
			err = oldFS.Rename(oldSub, newSub)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					_ = sendSFTPStatus(ch, id, sftpStatusNoSuchFile, "no such file")
				} else if errors.Is(err, os.ErrPermission) {
					_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
				} else {
					_ = sendSFTPStatus(ch, id, sftpStatusFailure, err.Error())
				}
				continue
			}
			_ = sendSFTPStatus(ch, id, sftpStatusOK, "ok")

		case sftpFXPMkdir:
			id, rest, err := getUint32(payload)
			if err != nil {
				return
			}
			pathStr, _, err := getSFTPString(rest)
			if err != nil {
				_ = sendSFTPStatus(ch, id, sftpStatusBadMessage, "bad path")
				continue
			}
			rel, _, status := s.sanitizePath(pathStr)
			if status != sftpStatusOK || rel == "" {
				if status == sftpStatusOK {
					status = sftpStatusPermissionDenied
				}
				_ = sendSFTPStatus(ch, id, status, "permission denied")
				continue
			}
			if !s.canWrite(ctx, user) {
				_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
				continue
			}
			if s.isProtected(ctx, rel) {
				_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "protected iso")
				continue
			}
			targetFS, subRel, isOSDrivers := resolveFS(rel)
			if subRel == "" {
				_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
				continue
			}
			dirMode := os.FileMode(0770)
			if isOSDrivers {
				dirMode = 0775
			}
			err = targetFS.Mkdir(subRel, dirMode)
			if err == nil {
				if cerr := targetFS.Chmod(subRel, dirMode|os.ModeSetgid); cerr != nil {
					_ = targetFS.Chmod(subRel, dirMode)
				}
			}
			if err != nil {
				if errors.Is(err, os.ErrPermission) {
					_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
				} else {
					_ = sendSFTPStatus(ch, id, sftpStatusFailure, err.Error())
				}
				continue
			}
			_ = sendSFTPStatus(ch, id, sftpStatusOK, "ok")

		case sftpFXPRmdir:
			id, rest, err := getUint32(payload)
			if err != nil {
				return
			}
			pathStr, _, err := getSFTPString(rest)
			if err != nil {
				_ = sendSFTPStatus(ch, id, sftpStatusBadMessage, "bad path")
				continue
			}
			rel, abs, status := s.sanitizePath(pathStr)
			if status != sftpStatusOK || rel == "" {
				if status == sftpStatusOK {
					status = sftpStatusPermissionDenied
				}
				_ = sendSFTPStatus(ch, id, status, "permission denied")
				continue
			}
			if !s.canWrite(ctx, user) {
				_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
				continue
			}
			if s.isProtected(ctx, rel) {
				_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "protected iso")
				continue
			}
			targetFS, subRel, _ := resolveFS(rel)
			if subRel == "" {
				_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
				continue
			}
			err = targetFS.Remove(subRel)
			if err != nil {
				if entries, readErr := os.ReadDir(abs); readErr == nil && len(entries) > 0 {
					allVeto := true
					for _, e := range entries {
						if e.IsDir() || !isVetoName(e.Name()) {
							allVeto = false
							break
						}
					}
					if allVeto {
						for _, e := range entries {
							_ = targetFS.Remove(filepath.Join(subRel, e.Name()))
						}
						err = targetFS.Remove(subRel)
					}
				}
			}
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					_ = sendSFTPStatus(ch, id, sftpStatusNoSuchFile, "no such file")
				} else if errors.Is(err, os.ErrPermission) {
					_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
				} else {
					_ = sendSFTPStatus(ch, id, sftpStatusFailure, err.Error())
				}
				continue
			}
			_ = sendSFTPStatus(ch, id, sftpStatusOK, "ok")

		case sftpFXPSetstat, sftpFXPFsetstat:
			id, _, err := getUint32(payload)
			if err != nil {
				return
			}
			if !s.canWrite(ctx, user) {
				_ = sendSFTPStatus(ch, id, sftpStatusPermissionDenied, "permission denied")
				continue
			}
			_ = sendSFTPStatus(ch, id, sftpStatusOK, "ok")

		default:
			id, _, err := getUint32(payload)
			if err != nil {
				return
			}
			_ = sendSFTPStatus(ch, id, sftpStatusOpUnsupported, "unsupported operation")
		}
	}
}
