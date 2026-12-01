package boot

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"
)

const (
	maxUbuntuReportBodyBytes = 16 << 10
	ubuntuReportDedupeWindow = 5 * time.Minute
	ubuntuErrorDedupeWindow  = 10 * time.Second
	maxUbuntuDedupeEntries   = 4096
)

type ubuntuReportPayload struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	EventType   string `json:"event_type"`
	Origin      string `json:"origin"`
	Level       string `json:"level"`
	Result      string `json:"result"`
}

type ubuntuReportSeen struct {
	stage string
	desc  string
	at    time.Time
}

type ubuntuReportDeduper struct {
	mu   sync.Mutex
	seen map[string]ubuntuReportSeen
}

func newUbuntuReportDeduper() *ubuntuReportDeduper {
	return &ubuntuReportDeduper{seen: make(map[string]ubuntuReportSeen)}
}

func (d *ubuntuReportDeduper) allow(ip, stage, desc string, now time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if prev, ok := d.seen[ip]; ok {
		if stage == "error" {
			if prev.stage == stage && prev.desc == desc && now.Sub(prev.at) < ubuntuErrorDedupeWindow {
				return false
			}
		} else if prev.stage == stage && now.Sub(prev.at) < ubuntuReportDedupeWindow {
			return false
		}
	}
	if len(d.seen) >= maxUbuntuDedupeEntries {
		for k, v := range d.seen {
			if now.Sub(v.at) >= ubuntuReportDedupeWindow {
				delete(d.seen, k)
			}
		}
		if len(d.seen) >= maxUbuntuDedupeEntries {
			var oldestKey string
			var oldestAt time.Time
			first := true
			for k, v := range d.seen {
				if first || v.at.Before(oldestAt) {
					oldestKey = k
					oldestAt = v.at
					first = false
				}
			}
			if !first {
				delete(d.seen, oldestKey)
			}
		}
	}
	d.seen[ip] = ubuntuReportSeen{stage: stage, desc: desc, at: now}
	return true
}

func classifyUbuntuReport(p ubuntuReportPayload) (string, bool) {
	name := strings.TrimSpace(p.Name)
	eventType := strings.ToLower(strings.TrimSpace(p.EventType))
	level := strings.ToUpper(strings.TrimSpace(p.Level))
	result := strings.ToUpper(strings.TrimSpace(p.Result))

	if level == "ERROR" || level == "CRITICAL" || result == "FAILURE" || eventType == "error" || strings.HasPrefix(name, "subiquity/Error") {
		return "error", true
	}
	if name == "subiquity/Shutdown/shutdown" || name == "subiquity/Reboot" || strings.HasPrefix(name, "subiquity/Reboot/") {
		return "done", true
	}
	if name == "subiquity/Install/install" && eventType == "finish" {
		return "done", true
	}
	if strings.HasPrefix(name, "subiquity/Late") && (eventType == "start" || eventType == "info") {
		return "late", true
	}
	if eventType == "start" {
		switch {
		case strings.HasPrefix(name, "subiquity/Install/install/postinstall"),
			strings.HasPrefix(name, "curtin/curthooks"),
			strings.HasPrefix(name, "curtin/apt-config"):
			return "packages", true
		case name == "subiquity/Install/install/curtin_install",
			strings.HasPrefix(name, "curtin/extract"),
			strings.HasPrefix(name, "curtin/install"):
			return "install", true
		case strings.HasPrefix(name, "subiquity/Install/install/configure_storage"),
			strings.HasPrefix(name, "curtin/block-meta"):
			return "storage", true
		case name == "subiquity/Install/install",
			strings.HasPrefix(name, "subiquity/Early"):
			return "start", true
		}
	}
	return "", false
}

func cleanReportField(s string, maxLen int) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " "))
	if len(s) > maxLen {
		s = s[:maxLen]
	}
	return s
}

func ubuntuReportPath(stage, name, desc string) string {
	q := url.Values{}
	q.Set("stage", stage)
	if n := cleanReportField(name, 96); n != "" {
		q.Set("name", n)
	}
	if d := cleanReportField(desc, 160); d != "" {
		q.Set("desc", d)
	}
	return "/boot/ubuntu-report?" + q.Encode()
}

func handleUbuntuReport(publisher *Publisher, record func(Event), deduper *ubuntuReportDeduper) http.HandlerFunc {
	reportLimiter := newBootRateLimiter(60, time.Minute, 1024)
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !publisher.Access().Allows(r.RemoteAddr) {
			http.NotFound(w, r)
			return
		}
		if !reportLimiter.allow(clientIPKey(r.RemoteAddr)) {
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxUbuntuReportBodyBytes+1))
		if err != nil || len(body) == 0 || len(body) > maxUbuntuReportBodyBytes {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var payload ubuntuReportPayload
		if err := json.Unmarshal(body, &payload); err != nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		stage, ok := classifyUbuntuReport(payload)
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		now := time.Now().UTC()
		desc := cleanReportField(payload.Description, 160)
		if deduper == nil || deduper.allow(remoteIP(r.RemoteAddr), stage, desc, now) {
			if record != nil {
				status := http.StatusOK
				if stage == "error" {
					status = http.StatusInternalServerError
				}
				record(Event{
					Kind:       "ubuntu_install",
					Path:       ubuntuReportPath(stage, payload.Name, desc),
					RemoteAddr: r.RemoteAddr,
					At:         now,
					Status:     status,
				})
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func validReportHost(host string) bool {
	host = strings.TrimSpace(host)
	if host == "" || len(host) > 255 {
		return false
	}
	if strings.ContainsAny(host, " \t\r\n/\\?#@\"'`") {
		return false
	}
	h := host
	if strings.Contains(host, ":") {
		parsedHost, port, err := net.SplitHostPort(host)
		if err != nil {
			// IPv6 literal without port must be enclosed in single square brackets.
			if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
				inner := host[1 : len(host)-1]
				if !strings.ContainsAny(inner, "[]") {
					if ip := net.ParseIP(inner); ip != nil && ip.To4() == nil {
						return true
					}
				}
			}
			return false
		}
		if port == "" {
			return false
		}
		for _, ch := range port {
			if ch < '0' || ch > '9' {
				return false
			}
		}
		h = parsedHost
	}
	if net.ParseIP(h) != nil {
		return true
	}
	for _, ch := range h {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '.' || ch == '-') {
			return false
		}
	}
	return h != ""
}

// injectUbuntuReporting adds an OMB webhook entry under autoinstall.reporting
// when serving user-data so Subiquity/Curtin reports installation milestones
// back to omb-boot. On any parse error or existing reporting.omb entry it
// returns userData untouched.
func injectUbuntuReporting(userData []byte, host string) []byte {
	if !validReportHost(host) || len(userData) == 0 {
		return userData
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(userData, &doc); err != nil {
		return userData
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return userData
	}
	root := doc.Content[0]
	aiNode := yamlMappingLookup(root, "autoinstall")
	if aiNode == nil || aiNode.Kind != yaml.MappingNode {
		return userData
	}
	repNode := yamlMappingLookup(aiNode, "reporting")
	if repNode != nil {
		if repNode.Kind != yaml.MappingNode {
			return userData
		}
		if yamlMappingLookup(repNode, "omb") != nil {
			return userData
		}
	} else {
		repNode = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		aiNode.Content = append(aiNode.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "reporting"},
			repNode,
		)
	}
	endpoint := "http://" + strings.TrimSpace(host) + "/boot/ubuntu-report"
	ombNode := &yaml.Node{
		Kind: yaml.MappingNode,
		Tag:  "!!map",
		Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "type"},
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "webhook"},
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "endpoint"},
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: endpoint},
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "level"},
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "INFO"},
		},
	}
	repNode.Content = append(repNode.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "omb"},
		ombNode,
	)

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return userData
	}
	_ = enc.Close()
	out := buf.Bytes()
	if !bytes.HasPrefix(out, []byte("#cloud-config")) {
		out = append([]byte("#cloud-config\n"), out...)
	}
	if len(out) > MaxAutoinstallUserDataSize {
		return userData
	}
	return out
}

func yamlMappingLookup(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}
