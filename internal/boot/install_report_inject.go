package boot

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

func sanitizeReportEndpointHost(host string) string {
	host = strings.TrimSpace(host)
	if host == "" || strings.ContainsAny(host, " \t\r\n'\"\\<>/") {
		return ""
	}
	return host
}

func buildWindowsInstallReportPS1(endpoint, token string) string {
	return fmt.Sprintf(`$u='%s'
$t='%s'
try {
  $b = ConvertTo-Json @{ token = $t; hostname = $env:COMPUTERNAME } -Compress
  for ($i = 0; $i -lt 18; $i++) {
    try {
      Invoke-RestMethod -Uri $u -Method Post -ContentType 'application/json' -Body $b -TimeoutSec 5 -ErrorAction Stop | Out-Null
      break
    } catch {
      Start-Sleep -Seconds 5
    }
  }
} finally {
  Remove-Item -LiteralPath $MyInvocation.MyCommand.Path -Force -ErrorAction SilentlyContinue
}
`, endpoint, token)
}

// injectWindowsInstallReport inserts a specialize RunSynchronousCommand that
// writes a self-deleting PowerShell script to %WINDIR%\Temp\omb-install-report.ps1
// and launches it asynchronously so first-boot reporting does not block setup.
func injectWindowsInstallReport(xmlData []byte, host, token string) []byte {
	host = sanitizeReportEndpointHost(host)
	if len(xmlData) == 0 || host == "" || token == "" || !xmlIsWellFormed(xmlData) {
		return xmlData
	}
	lower := strings.ToLower(string(bytes.TrimPrefix(xmlData, []byte{0xEF, 0xBB, 0xBF})))
	if strings.Contains(lower, "omb-install-report.ps1") {
		return xmlData
	}
	endpoint := "http://" + host + "/boot/install-report"
	ps1 := buildWindowsInstallReportPS1(endpoint, token)
	b64 := base64.StdEncoding.EncodeToString([]byte(ps1))
	cmdPath := fmt.Sprintf(
		`powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -Command "$p=Join-Path $env:WINDIR 'Temp\omb-install-report.ps1';[IO.File]::WriteAllText($p,[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('%s')));Start-Process powershell.exe -WindowStyle Hidden -ArgumentList '-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File',$p"`,
		b64,
	)
	return injectWindowsSpecializeRunSync(xmlData, "OMB first-boot install report", cmdPath)
}

func buildUbuntuInstallReportScript(endpoint, token string) string {
	return fmt.Sprintf(`#!/bin/sh
URL='%s'
TOKEN='%s'
HOST=$(hostname 2>/dev/null || echo '')
i=0
while [ "$i" -lt 18 ]; do
  if command -v curl >/dev/null 2>&1; then
    BODY=$(printf '{"token":"%%s","hostname":"%%s"}' "$TOKEN" "$HOST")
    if curl -fsS --max-time 5 -H 'Content-Type: application/json' -d "$BODY" "$URL" >/dev/null 2>&1; then
      break
    fi
  elif command -v python3 >/dev/null 2>&1; then
    if python3 -c "import json,urllib.request,sys; req=urllib.request.Request(sys.argv[1], data=json.dumps({'token':sys.argv[2],'hostname':sys.argv[3]}).encode(), headers={'Content-Type':'application/json'}); urllib.request.urlopen(req, timeout=5)" "$URL" "$TOKEN" "$HOST" >/dev/null 2>&1; then
      break
    fi
  else
    break
  fi
  i=$((i + 1))
  sleep 5
done
systemctl disable omb-install-report.service >/dev/null 2>&1 || true
rm -f /etc/systemd/system/omb-install-report.service /usr/local/sbin/omb-install-report.sh
exit 0
`, endpoint, token)
}

const ubuntuInstallReportUnit = `[Unit]
Description=OMB first-boot install completion report
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
ExecStart=/usr/local/sbin/omb-install-report.sh

[Install]
WantedBy=multi-user.target
`

// injectUbuntuInstallReport adds late-commands to Ubuntu autoinstall user-data
// that install a one-shot self-deleting systemd unit reporting first boot to OMB.
func injectUbuntuInstallReport(userData []byte, host, token string) []byte {
	host = sanitizeReportEndpointHost(host)
	if len(userData) == 0 || host == "" || token == "" {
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
	lateNode := yamlMappingLookup(aiNode, "late-commands")
	if lateNode == nil {
		lateNode = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		aiNode.Content = append(aiNode.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "late-commands"},
			lateNode,
		)
	}
	if lateNode.Kind != yaml.SequenceNode {
		return userData
	}
	for _, item := range lateNode.Content {
		if item.Kind == yaml.ScalarNode && strings.Contains(item.Value, "omb-install-report.service") {
			return userData
		}
	}

	endpoint := "http://" + host + "/boot/install-report"
	scriptB64 := base64.StdEncoding.EncodeToString([]byte(buildUbuntuInstallReportScript(endpoint, token)))
	unitB64 := base64.StdEncoding.EncodeToString([]byte(ubuntuInstallReportUnit))

	setupCmd := fmt.Sprintf(
		`sh -c 'mkdir -p /target/usr/local/sbin /target/etc/systemd/system && printf "%%s" "%s" | base64 -d > /target/usr/local/sbin/omb-install-report.sh && chmod 0700 /target/usr/local/sbin/omb-install-report.sh && printf "%%s" "%s" | base64 -d > /target/etc/systemd/system/omb-install-report.service && curtin in-target --target=/target -- systemctl enable omb-install-report.service || true'`,
		scriptB64, unitB64,
	)
	lateNode.Content = append(lateNode.Content, &yaml.Node{
		Kind:  yaml.ScalarNode,
		Tag:   "!!str",
		Value: setupCmd,
	})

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
