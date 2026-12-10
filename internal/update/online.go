package update

import (
	"bufio"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	DefaultSourceRepo      = "f0nwa/oh-my-boot_"
	DefaultAPIBaseURL      = "https://api.github.com"
	DefaultDownloadBaseURL = "https://github.com"
	DefaultReleaseInfoPath = "/usr/share/omb/release.json"
	DefaultChannelPath     = "/var/lib/omb/deployment/CHANNEL"
	DefaultOSReleasePath   = "/etc/os-release"
	DefaultPublicKeyPath   = "/etc/omb/release-public.pem"

	maxGitHubAPIBytes = 2 << 20
	maxSumsBytes      = 1 << 20
	maxSigBytes       = 64 << 10
)

var (
	repoNameRe   = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)
	releaseTagRe = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-dev\.[0-9]+)?$`)
	devTagRe     = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+-dev\.[0-9]+$`)
	sha256HexRe  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// OnlineConfig configures GitHub Releases lookup and archive download for omb-update.
type OnlineConfig struct {
	ReleaseInfoPath string
	ChannelPath     string
	OSReleasePath   string
	PublicKeyPath   string
	APIBaseURL      string
	DownloadBaseURL string
	HTTPClient      *http.Client
}

func (c OnlineConfig) withDefaults() OnlineConfig {
	if c.ReleaseInfoPath == "" {
		c.ReleaseInfoPath = DefaultReleaseInfoPath
	}
	if c.ChannelPath == "" {
		c.ChannelPath = DefaultChannelPath
	}
	if c.OSReleasePath == "" {
		c.OSReleasePath = DefaultOSReleasePath
	}
	if c.PublicKeyPath == "" {
		c.PublicKeyPath = DefaultPublicKeyPath
	}
	if c.APIBaseURL == "" {
		c.APIBaseURL = DefaultAPIBaseURL
	}
	if c.DownloadBaseURL == "" {
		c.DownloadBaseURL = DefaultDownloadBaseURL
	}
	c.APIBaseURL = strings.TrimRight(c.APIBaseURL, "/")
	c.DownloadBaseURL = strings.TrimRight(c.DownloadBaseURL, "/")
	return c
}

func (c OnlineConfig) apiClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			Proxy:               http.ProxyFromEnvironment,
			TLSHandshakeTimeout: 10 * time.Second,
		},
	}
}

func (c OnlineConfig) downloadClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{
		Timeout: 20 * time.Minute,
		Transport: &http.Transport{
			Proxy:               http.ProxyFromEnvironment,
			TLSHandshakeTimeout: 10 * time.Second,
		},
	}
}

type hostReleaseInfo struct {
	Version   string
	Channel   string
	Repo      string
	OSVersion string
}

type releaseJSONMeta struct {
	Version    string `json:"version"`
	Channel    string `json:"channel"`
	SourceRepo string `json:"source_repo"`
}

func (c OnlineConfig) readHostInfo() hostReleaseInfo {
	info := hostReleaseInfo{
		Channel: "stable",
		Repo:    DefaultSourceRepo,
	}
	if raw, err := os.ReadFile(c.ReleaseInfoPath); err == nil {
		var meta releaseJSONMeta
		if json.Unmarshal(raw, &meta) == nil {
			info.Version = strings.TrimSpace(meta.Version)
			if ch := normalizeChannel(meta.Channel); ch != "" {
				info.Channel = ch
			}
			if repo := strings.TrimSpace(meta.SourceRepo); validSourceRepo(repo) {
				info.Repo = repo
			}
		}
	}
	if raw, err := os.ReadFile(c.ChannelPath); err == nil {
		if ch := normalizeChannel(string(raw)); ch != "" {
			info.Channel = ch
		}
	}
	info.OSVersion = readUbuntuVersionID(c.OSReleasePath)
	return info
}

func normalizeChannel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "stable":
		return "stable"
	case "dev":
		return "dev"
	default:
		return ""
	}
}

func validSourceRepo(repo string) bool {
	if !repoNameRe.MatchString(repo) || strings.Contains(repo, "..") {
		return false
	}
	return true
}

func readUbuntuVersionID(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	scanner := bufio.NewScanner(strings.NewReader(string(raw)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if val, ok := strings.CutPrefix(line, "VERSION_ID="); ok {
			val = strings.Trim(strings.TrimSpace(val), `"'`)
			return val
		}
	}
	return ""
}

func tagToDebVersion(tag string) string {
	v := strings.TrimPrefix(strings.TrimSpace(tag), "v")
	return strings.ReplaceAll(v, "-dev.", "~dev.")
}

func expectedUpdateAssetName(tag, osVersion string) string {
	if osVersion == "" {
		return ""
	}
	ver := strings.TrimPrefix(strings.TrimSpace(tag), "v")
	return fmt.Sprintf("omb-update-%s-ubuntu%s-amd64.tar.gz", ver, osVersion)
}

func tagMatchesChannel(tag, channel string) bool {
	if !releaseTagRe.MatchString(tag) {
		return false
	}
	isDev := devTagRe.MatchString(tag)
	if channel == "dev" {
		return isDev
	}
	return !isDev
}

// CompareVersions compares two Debian-style version strings (e.g. "0.2.18", "0.2.19~dev.1", "0.2.19").
// Returns -1 if a < b, 0 if a == b, +1 if a > b.
func CompareVersions(a, b string) int {
	a = strings.TrimPrefix(strings.TrimSpace(a), "v")
	b = strings.TrimPrefix(strings.TrimSpace(b), "v")
	ia, ib := 0, 0
	for ia < len(a) || ib < len(b) {
		// Compare non-digit prefixes.
		for (ia < len(a) && !isDigit(a[ia])) || (ib < len(b) && !isDigit(b[ib])) {
			var ca, cb int
			if ia < len(a) && !isDigit(a[ia]) {
				ca = debCharOrder(a[ia])
				ia++
			}
			if ib < len(b) && !isDigit(b[ib]) {
				cb = debCharOrder(b[ib])
				ib++
			}
			if ca != cb {
				if ca < cb {
					return -1
				}
				return 1
			}
		}
		// Skip leading zeros in digit runs.
		for ia < len(a) && a[ia] == '0' {
			ia++
		}
		for ib < len(b) && b[ib] == '0' {
			ib++
		}
		sa, sb := ia, ib
		for ia < len(a) && isDigit(a[ia]) {
			ia++
		}
		for ib < len(b) && isDigit(b[ib]) {
			ib++
		}
		na, nb := a[sa:ia], b[sb:ib]
		if len(na) != len(nb) {
			if len(na) < len(nb) {
				return -1
			}
			return 1
		}
		if na != nb {
			if na < nb {
				return -1
			}
			return 1
		}
	}
	return 0
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// debCharOrder orders characters per Debian policy: '~' sorts before empty (0),
// letters sort before other non-letters.
func debCharOrder(c byte) int {
	if c == '~' {
		return -1
	}
	if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
		return int(c)
	}
	return int(c) + 256
}

// VerifySignature verifies an OpenSSL dgst -sha256 signature using a PEM public key.
func VerifySignature(pubKeyPEM, data, sig []byte) error {
	if len(sig) == 0 {
		return errors.New("empty signature")
	}
	block, _ := pem.Decode(pubKeyPEM)
	if block == nil {
		return errors.New("invalid public key PEM")
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return fmt.Errorf("parse public key: %w", err)
	}
	digest := sha256.Sum256(data)
	switch key := pub.(type) {
	case *rsa.PublicKey:
		return rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], sig)
	case *ecdsa.PublicKey:
		if !ecdsa.VerifyASN1(key, digest[:], sig) {
			return errors.New("ecdsa signature mismatch")
		}
		return nil
	case ed25519.PublicKey:
		if !ed25519.Verify(key, data, sig) {
			return errors.New("ed25519 signature mismatch")
		}
		return nil
	default:
		return fmt.Errorf("unsupported public key type %T", pub)
	}
}

// ParseSHA256Entry returns the lowercase SHA-256 digest for filename from a SHA256SUMS file.
func ParseSHA256Entry(content []byte, filename string) (string, bool, error) {
	scanner := bufio.NewScanner(strings.NewReader(string(content)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		digest := strings.ToLower(fields[0])
		name := strings.TrimPrefix(fields[1], "*")
		if name == filename {
			if !sha256HexRe.MatchString(digest) {
				return "", false, fmt.Errorf("invalid SHA-256 digest for %s", filename)
			}
			return digest, true, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", false, err
	}
	return "", false, nil
}

type githubAsset struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type githubRelease struct {
	TagName     string        `json:"tag_name"`
	HTMLURL     string        `json:"html_url"`
	PublishedAt string        `json:"published_at"`
	Draft       bool          `json:"draft"`
	Prerelease  bool          `json:"prerelease"`
	Assets      []githubAsset `json:"assets"`
}

func (c OnlineConfig) fetchJSON(ctx context.Context, url string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "omb-update")
	res, err := c.apiClient().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxGitHubAPIBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxGitHubAPIBytes {
		return errors.New("response too large")
	}
	return json.Unmarshal(body, dst)
}

func (c OnlineConfig) resolveLatestRelease(ctx context.Context, repo, channel string) (githubRelease, error) {
	if channel == "dev" {
		var list []githubRelease
		if err := c.fetchJSON(ctx, fmt.Sprintf("%s/repos/%s/releases?per_page=20", c.APIBaseURL, repo), &list); err != nil {
			return githubRelease{}, err
		}
		for _, rel := range list {
			if !rel.Draft && devTagRe.MatchString(rel.TagName) {
				return rel, nil
			}
		}
		return githubRelease{}, errors.New("no dev release found")
	}
	var rel githubRelease
	if err := c.fetchJSON(ctx, fmt.Sprintf("%s/repos/%s/releases/latest", c.APIBaseURL, repo), &rel); err != nil {
		return githubRelease{}, err
	}
	if rel.Draft || !tagMatchesChannel(rel.TagName, "stable") {
		return githubRelease{}, fmt.Errorf("unexpected release tag %q", rel.TagName)
	}
	return rel, nil
}

func (c OnlineConfig) fetchReleaseByTag(ctx context.Context, repo, tag string) (githubRelease, error) {
	var rel githubRelease
	if err := c.fetchJSON(ctx, fmt.Sprintf("%s/repos/%s/releases/tags/%s", c.APIBaseURL, repo, tag), &rel); err != nil {
		return githubRelease{}, err
	}
	if rel.Draft || rel.TagName != tag {
		return githubRelease{}, fmt.Errorf("release %s not found", tag)
	}
	return rel, nil
}

func findAsset(assets []githubAsset, name string) (githubAsset, bool) {
	for _, a := range assets {
		if a.Name == name {
			return a, true
		}
	}
	return githubAsset{}, false
}

func safeReleaseURL(repo, tag, htmlURL string) string {
	prefix := fmt.Sprintf("https://github.com/%s/releases/", repo)
	if strings.HasPrefix(htmlURL, prefix) {
		return htmlURL
	}
	return fmt.Sprintf("https://github.com/%s/releases/tag/%s", repo, tag)
}

// CheckOnline queries GitHub Releases for the latest release matching the host's channel and Ubuntu version.
func (c OnlineConfig) CheckOnline(ctx context.Context) OnlineCheckResult {
	cfg := c.withDefaults()
	host := cfg.readHostInfo()
	out := OnlineCheckResult{
		Repo:           host.Repo,
		Channel:        host.Channel,
		OSVersion:      host.OSVersion,
		CurrentVersion: host.Version,
	}
	rel, err := cfg.resolveLatestRelease(ctx, host.Repo, host.Channel)
	if err != nil {
		out.State = "unreachable"
		out.Error = err.Error()
		return out
	}
	targetVer := tagToDebVersion(rel.TagName)
	out.Tag = rel.TagName
	out.TargetVersion = targetVer
	out.ReleaseURL = safeReleaseURL(host.Repo, rel.TagName, rel.HTMLURL)
	out.PublishedAt = rel.PublishedAt

	if host.Version != "" && host.Version != "dev" && CompareVersions(targetVer, host.Version) <= 0 {
		out.State = "up_to_date"
		return out
	}
	wantAsset := expectedUpdateAssetName(rel.TagName, host.OSVersion)
	if wantAsset == "" {
		out.State = "no_asset"
		out.Error = "unknown Ubuntu VERSION_ID"
		return out
	}
	asset, ok := findAsset(rel.Assets, wantAsset)
	if !ok {
		out.State = "no_asset"
		out.AssetName = wantAsset
		return out
	}
	out.State = "available"
	out.AssetName = asset.Name
	out.AssetSize = asset.Size
	return out
}

func (c OnlineConfig) downloadBytes(ctx context.Context, url string, limit int64) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", "omb-update")
	res, err := c.apiClient().Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, res.StatusCode, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, res.StatusCode, err
	}
	if int64(len(data)) > limit {
		return nil, res.StatusCode, errors.New("file exceeds size limit")
	}
	return data, res.StatusCode, nil
}

func (s *Service) checkOnline(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	result := s.online.CheckOnline(ctx)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(result)
}

func (s *Service) fetchOnline(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tag string `json:"tag"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
		respond(w, http.StatusBadRequest, Status{State: "rejected", Reason: "invalid_request"})
		return
	}
	tag := strings.TrimSpace(req.Tag)
	cfg := s.online.withDefaults()
	host := cfg.readHostInfo()
	if !tagMatchesChannel(tag, host.Channel) {
		respond(w, http.StatusBadRequest, Status{
			State:  "rejected",
			Reason: "invalid_request",
			Detail: fmt.Sprintf("tag %q does not match channel %s", tag, host.Channel),
		})
		return
	}
	next, ok := s.beginChecking(w, "downloading", fmt.Sprintf("Онлайн-загрузка обновления %s (%s)", tag, host.Repo))
	if !ok {
		return
	}
	go s.runOnlineFetch(next, cfg, host, tag)
	respond(w, http.StatusAccepted, next)
}

func (s *Service) runOnlineFetch(status Status, cfg OnlineConfig, host hostReleaseInfo, tag string) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

	finishErr := func(reason, detail string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		status.State = "rejected"
		status.Phase = ""
		status.Reason = reason
		status.Detail = detail
		status.DownloadDone = 0
		status.DownloadTotal = 0
		status.LogBytes = s.log.Size()
		if err := s.save(status); err != nil {
			s.status = status
		}
	}

	s.log.Append("info", fmt.Sprintf("Resolving release %s in %s...", tag, host.Repo))
	rel, err := cfg.fetchReleaseByTag(ctx, host.Repo, tag)
	if err != nil {
		s.log.Append("err", "Failed to query GitHub release: "+err.Error())
		finishErr("download_failed", err.Error())
		return
	}
	assetName := expectedUpdateAssetName(tag, host.OSVersion)
	asset, ok := findAsset(rel.Assets, assetName)
	if !ok || assetName == "" {
		msg := fmt.Sprintf("Update archive %s not found in release %s", assetName, tag)
		s.log.Append("err", msg)
		finishErr("download_failed", msg)
		return
	}

	releaseBase := fmt.Sprintf("%s/%s/releases/download/%s", cfg.DownloadBaseURL, host.Repo, tag)
	var expectedSHA string

	// Verify SHA256SUMS.sig if present in release assets.
	_, hasSums := findAsset(rel.Assets, "SHA256SUMS")
	_, hasSig := findAsset(rel.Assets, "SHA256SUMS.sig")
	if hasSums && hasSig {
		s.log.Append("info", "Downloading SHA256SUMS and SHA256SUMS.sig...")
		sumsBytes, _, err := cfg.downloadBytes(ctx, releaseBase+"/SHA256SUMS", maxSumsBytes)
		if err != nil {
			s.log.Append("err", "Download SHA256SUMS failed: "+err.Error())
			finishErr("download_failed", "download SHA256SUMS: "+err.Error())
			return
		}
		sigBytes, _, err := cfg.downloadBytes(ctx, releaseBase+"/SHA256SUMS.sig", maxSigBytes)
		if err != nil {
			s.log.Append("err", "Download SHA256SUMS.sig failed: "+err.Error())
			finishErr("download_failed", "download SHA256SUMS.sig: "+err.Error())
			return
		}
		pubKeyPEM, err := os.ReadFile(cfg.PublicKeyPath)
		if err != nil {
			s.log.Append("err", "Read release public key failed: "+err.Error())
			finishErr("verification_failed", "release public key unavailable")
			return
		}
		if err := VerifySignature(pubKeyPEM, sumsBytes, sigBytes); err != nil {
			s.log.Append("err", "SHA256SUMS signature verification failed: "+err.Error())
			finishErr("verification_failed", "SHA256SUMS signature verification failed")
			return
		}
		s.log.Append("ok", "SHA256SUMS signature verified.")
		if sha, found, err := ParseSHA256Entry(sumsBytes, assetName); err != nil {
			s.log.Append("err", err.Error())
			finishErr("verification_failed", err.Error())
			return
		} else if found {
			expectedSHA = sha
		}
	}

	s.mu.Lock()
	status.DownloadTotal = asset.Size
	status.DownloadDone = 0
	s.status.DownloadTotal = asset.Size
	s.status.DownloadDone = 0
	s.mu.Unlock()

	s.log.Append("info", fmt.Sprintf("Downloading %s (%d bytes)...", assetName, asset.Size))
	tmpFile, err := os.CreateTemp(s.dir, "download-*")
	if err != nil {
		log.Printf("create online download temp file: %v", err)
		s.log.Append("err", "Failed to create temporary file: "+err.Error())
		finishErr("service_error", "")
		return
	}
	tmpPath := tmpFile.Name()
	defer func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releaseBase+"/"+assetName, nil)
	if err != nil {
		finishErr("download_failed", err.Error())
		return
	}
	req.Header.Set("User-Agent", "omb-update")
	res, err := cfg.downloadClient().Do(req)
	if err != nil {
		s.log.Append("err", "Archive download failed: "+err.Error())
		finishErr("download_failed", err.Error())
		return
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		msg := fmt.Sprintf("archive download returned HTTP %d", res.StatusCode)
		s.log.Append("err", msg)
		finishErr("download_failed", msg)
		return
	}
	if res.ContentLength > MaxArchiveBytes {
		s.log.Append("err", "Update archive exceeds size limit.")
		finishErr("too_large", "")
		return
	}
	total := asset.Size
	if total <= 0 && res.ContentLength > 0 {
		total = res.ContentLength
	}

	hasher := sha256.New()
	limited := io.LimitReader(res.Body, MaxArchiveBytes+1)
	buf := make([]byte, 64<<10)
	var written int64
	lastReport := time.Now()
	for {
		n, readErr := limited.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > MaxArchiveBytes {
				s.log.Append("err", "Update archive exceeds size limit.")
				finishErr("too_large", "")
				return
			}
			if _, werr := tmpFile.Write(buf[:n]); werr != nil {
				s.log.Append("err", "Write archive failed: "+werr.Error())
				finishErr("service_error", "")
				return
			}
			_, _ = hasher.Write(buf[:n])
			if time.Since(lastReport) >= 200*time.Millisecond {
				s.mu.Lock()
				s.status.DownloadDone = written
				s.status.DownloadTotal = total
				s.mu.Unlock()
				lastReport = time.Now()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			s.log.Append("err", "Archive download interrupted: "+readErr.Error())
			finishErr("download_failed", readErr.Error())
			return
		}
	}
	s.mu.Lock()
	s.status.DownloadDone = written
	s.status.DownloadTotal = total
	s.mu.Unlock()

	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	if expectedSHA != "" {
		if actualSHA != expectedSHA {
			msg := fmt.Sprintf("SHA-256 mismatch for %s", assetName)
			s.log.Append("err", msg)
			finishErr("verification_failed", msg)
			return
		}
		s.log.Append("ok", "Archive SHA-256 verified against SHA256SUMS.")
	} else {
		s.log.Append("info", fmt.Sprintf("Downloaded %d bytes (SHA-256 %s).", written, actualSHA[:12]))
	}

	if _, err := tmpFile.Seek(0, io.SeekStart); err != nil {
		finishErr("service_error", "")
		return
	}

	s.mu.Lock()
	status.Phase = "verifying"
	s.status.Phase = "verifying"
	s.mu.Unlock()

	release, code, reason, detail := s.stageArchive(ctx, tmpFile)
	s.mu.Lock()
	defer s.mu.Unlock()
	status.Phase = ""
	status.DownloadDone = 0
	status.DownloadTotal = 0
	status.State = "ready"
	status.Reason = reason
	status.Detail = detail
	status.Release = release
	if code != http.StatusOK {
		status.State = "rejected"
	}
	status.LogBytes = s.log.Size()
	if err := s.save(status); err != nil {
		status.State, status.Reason, status.Detail = "failed", "service_error", ""
		s.status = status
	}
}
