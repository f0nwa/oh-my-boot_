package boot

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	maxInstallReportBodyBytes = 4 << 10
	installReportRateLimit    = 30
	installReportRateWindow   = time.Minute
	installReportMACLookback  = 15 * time.Minute
	maxInstallReportHostLen   = 64
)

type installReportRequest struct {
	Token    string `json:"token"`
	Hostname string `json:"hostname"`
}

// sanitizeReportHostname keeps only safe ASCII hostname characters up to 64 bytes.
func sanitizeReportHostname(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(raw), maxInstallReportHostLen))
	for i := 0; i < len(raw) && b.Len() < maxInstallReportHostLen; i++ {
		c := raw[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// parseHexRawMAC parses a 12-hex-digit MAC (from iPXE ${net0/mac:hexraw})
// into lowercase colon form "aa:bb:cc:dd:ee:ff".
func parseHexRawMAC(raw string) (string, bool) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if len(raw) != 12 {
		return "", false
	}
	for i := 0; i < 12; i++ {
		c := raw[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return "", false
		}
	}
	formatted := raw[0:2] + ":" + raw[2:4] + ":" + raw[4:6] + ":" + raw[6:8] + ":" + raw[8:10] + ":" + raw[10:12]
	return NormalizeMAC(formatted)
}

// splitUbuntuAutoinstallMACPath strips an optional "/mac/<12hex>/" segment from
// "ubuntu-autoinstall/<id>/<sha>/mac/<12hex>/<file>" and returns the canonical
// asset path alongside the normalized MAC.
func splitUbuntuAutoinstallMACPath(name string) (canonical string, mac string) {
	parts := strings.Split(name, "/")
	if len(parts) == 6 && parts[0] == "ubuntu-autoinstall" && parts[3] == "mac" {
		if norm, ok := parseHexRawMAC(parts[4]); ok {
			return parts[0] + "/" + parts[1] + "/" + parts[2] + "/" + parts[5], norm
		}
	}
	return name, ""
}

func resolveInstallReportMAC(ctx context.Context, store InstallReportTokenStore, explicitMAC, remoteAddr string) string {
	if norm, ok := NormalizeMAC(explicitMAC); ok {
		return norm
	}
	if store == nil {
		return ""
	}
	ip := clientIPKey(remoteAddr)
	if ip == "" {
		return ""
	}
	mac, ok, err := store.LookupRecentChoiceMAC(ctx, ip, time.Now().UTC().Add(-installReportMACLookback))
	if err != nil || !ok {
		return ""
	}
	return mac
}

func issueInstallReportToken(ctx context.Context, publisher *Publisher, explicitMAC, remoteAddr string, installationID int64, osKind string) (string, bool) {
	if publisher == nil || !publisher.AfterInstall().InstallReportEnabled() {
		return "", false
	}
	store := publisher.InstallReportTokens()
	if store == nil {
		return "", false
	}
	mac := resolveInstallReportMAC(ctx, store, explicitMAC, remoteAddr)
	if mac == "" {
		return "", false
	}
	raw, hash, err := GenerateInstallReportToken()
	if err != nil {
		return "", false
	}
	now := time.Now().UTC()
	if err := store.CreateInstallReportToken(ctx, InstallReportToken{
		TokenHash:      hash,
		MAC:            mac,
		InstallationID: installationID,
		OSKind:         osKind,
		CreatedAt:      now,
		ExpiresAt:      now.Add(InstallReportTokenTTL),
	}); err != nil {
		return "", false
	}
	return raw, true
}

func installReportEventPath(installationID int64, osKind, hostname string) string {
	q := url.Values{}
	if installationID > 0 {
		q.Set("installation", strconv.FormatInt(installationID, 10))
	}
	if osKind != "" {
		q.Set("os", osKind)
	}
	if hostname != "" {
		q.Set("host", hostname)
	}
	if encoded := q.Encode(); encoded != "" {
		return "/boot/install-report?" + encoded
	}
	return "/boot/install-report"
}

func handleInstallReport(publisher *Publisher, record func(Event)) http.HandlerFunc {
	limiter := newBootRateLimiter(installReportRateLimit, installReportRateWindow, 1024)
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !publisher.Access().Allows(r.RemoteAddr) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if !limiter.allow(clientIPKey(r.RemoteAddr)) {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		store := publisher.InstallReportTokens()
		if store == nil {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxInstallReportBodyBytes+1))
		if err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if len(body) > maxInstallReportBodyBytes {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		var req installReportRequest
		if len(strings.TrimSpace(string(body))) > 0 {
			if err := json.Unmarshal(body, &req); err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
		} else {
			req.Token = r.URL.Query().Get("t")
			req.Hostname = r.URL.Query().Get("h")
		}
		tokenHash, ok := HashInstallReportToken(req.Token)
		if !ok {
			http.Error(w, "invalid token", http.StatusBadRequest)
			return
		}
		now := time.Now().UTC()
		tok, result, err := store.ConsumeInstallReportToken(r.Context(), tokenHash, now)
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		switch result {
		case InstallReportConsumed:
			host := sanitizeReportHostname(req.Hostname)
			if record != nil {
				record(Event{
					Kind:       "install_complete",
					Path:       installReportEventPath(tok.InstallationID, tok.OSKind, host),
					RemoteAddr: r.RemoteAddr,
					MAC:        tok.MAC,
					At:         now,
					Status:     http.StatusOK,
				})
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write([]byte(`{"ok":true}`))
		case InstallReportAlreadyUsed:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}
}
