package boot

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"log"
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

const maxWindowsRunSyncPathLen = 259

// injectWindowsInstallReport inserts short specialize RunSynchronousCommands
// (each strictly under Windows Setup's 259-char Path limit) that write a
// self-deleting PowerShell script to %WINDIR%\Temp\omb-ir.ps1 and register a
// one-shot ONSTART SYSTEM scheduled task (OMBReport) so the report runs after
// the post-specialize reboot once Windows networking is up, before user logon.
// The script collects problem PnP devices, installed third-party OEM drivers
// and the tail of Panther\setuperr.log and posts them as UTF-8 JSON.
func injectWindowsInstallReport(xmlData []byte, host, token string) []byte {
	host = sanitizeReportEndpointHost(host)
	if len(xmlData) == 0 || host == "" || token == "" || !xmlIsWellFormed(xmlData) {
		return xmlData
	}
	lower := strings.ToLower(string(bytes.TrimPrefix(xmlData, []byte{0xEF, 0xBB, 0xBF})))
	if strings.Contains(lower, "/boot/ir?t=") || strings.Contains(lower, "/boot/install-report") || strings.Contains(lower, "ombreport") {
		return xmlData
	}
	cmds := []string{
		`powershell -NoP -C "sc $env:WINDIR\Temp\omb-ir.ps1 '$u=@(Get-PnpDevice -PresentOnly -EA 0|?{$_.Status -match ''Err|Unk''}|select -First 64 FriendlyName,Class,Status,InstanceId)'"`,
		`powershell -NoP -C "ac $env:WINDIR\Temp\omb-ir.ps1 '$d=@(gcim Win32_PnPSignedDriver -EA 0|?{$_.InfName -like ''oem*.inf''}|select -First 200 InfName,DeviceName,DeviceClass,DriverProviderName,DriverVersion)'"`,
		`powershell -NoP -C "ac $env:WINDIR\Temp\omb-ir.ps1 '$f=$env:WINDIR+''\Panther\setuperr.log'';$e='''';try{if(Test-Path $f){$s=gc $f -Raw -EA 0;if($s -and $s.Length -gt 16384){$s=$s.Substring($s.Length-16384)};$e=[string]$s}}catch{}'"`,
		`powershell -NoP -C "ac $env:WINDIR\Temp\omb-ir.ps1 '$sn=[string](gcim Win32_BIOS -EA 0).SerialNumber;$b=[Text.Encoding]::UTF8.GetBytes((@{h=$env:COMPUTERNAME;s=$sn;d=$d;u=$u;e=$e}|ConvertTo-Json -Depth 3 -Compress))'"`,
		fmt.Sprintf(
			`powershell -NoP -C "ac $env:WINDIR\Temp\omb-ir.ps1 'foreach($i in 1..18){try{irm -Method Post -Body $b -TimeoutSec 5 ''http://%s/boot/ir?t=%s'';break}catch{sleep 5}}'"`,
			host, token,
		),
		`powershell -NoP -C "ac $env:WINDIR\Temp\omb-ir.ps1 'schtasks /Delete /TN OMBReport /F;ri $PSCommandPath -Force -EA 0'"`,
		`schtasks /Create /F /SC ONSTART /RU SYSTEM /TN OMBReport /TR "powershell -NoP -W Hidden -EP Bypass -File %WINDIR%\Temp\omb-ir.ps1"`,
		`powershell -NoP -C "try{Set-ScheduledTask -TaskName OMBReport -Settings (New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries)}catch{}"`,
	}
	for i, c := range cmds {
		if len(c) >= maxWindowsRunSyncPathLen {
			log.Printf("install-report: skipping Windows XML injection for host %q: command %d/%d length %d reaches %d-char limit", host, i+1, len(cmds), len(c), maxWindowsRunSyncPathLen)
			return xmlData
		}
	}
	out := xmlData
	for i, c := range cmds {
		out = injectWindowsSpecializeRunSync(out, fmt.Sprintf("OMB first-boot install report (%d/%d)", i+1, len(cmds)), c)
	}
	return out
}

func buildUbuntuInstallReportScript(endpoint, token string) string {
	return fmt.Sprintf(`#!/bin/sh
URL='%s'
TOKEN='%s'
HOST=$(hostname 2>/dev/null || echo '')
SERIAL=$(tr -d '\r\n' </sys/class/dmi/id/product_serial 2>/dev/null | tr -cd 'A-Za-z0-9._: -' || echo '')
i=0
while [ "$i" -lt 18 ]; do
  if command -v curl >/dev/null 2>&1; then
    BODY=$(printf '{"token":"%%s","hostname":"%%s","serial":"%%s"}' "$TOKEN" "$HOST" "$SERIAL")
    if curl -fsS --max-time 5 -H 'Content-Type: application/json' -d "$BODY" "$URL" >/dev/null 2>&1; then
      break
    fi
  elif command -v python3 >/dev/null 2>&1; then
    if python3 -c "import json,urllib.request,sys; req=urllib.request.Request(sys.argv[1], data=json.dumps({'token':sys.argv[2],'hostname':sys.argv[3],'serial':sys.argv[4]}).encode(), headers={'Content-Type':'application/json'}); urllib.request.urlopen(req, timeout=5)" "$URL" "$TOKEN" "$HOST" "$SERIAL" >/dev/null 2>&1; then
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
