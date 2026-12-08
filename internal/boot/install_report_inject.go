package boot

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log"
	"strings"

	"go.yaml.in/yaml/v3"
)

// WindowsInstallReportScript is served by omb-boot at GET /boot/ir-script.ps1
// and verified by SHA-256 from the compact OMBReport bootstrapper injected into
// autounattend.xml.
const WindowsInstallReportScript = `param([string]$Url)
$ErrorActionPreference = 'SilentlyContinue'
$u = @(Get-PnpDevice -PresentOnly -EA 0 | Where-Object { $_.Status -match 'Err|Unk' } | Select-Object -First 64 FriendlyName,Class,Status,InstanceId)
$d = @(Get-CimInstance Win32_PnPSignedDriver -EA 0 | Where-Object { $_.InfName -like 'oem*.inf' } | Select-Object -First 200 InfName,DeviceName,DeviceClass,DriverProviderName,DriverVersion)
$f = Join-Path $env:WINDIR 'Panther\setuperr.log'
$e = ''
try {
  if (Test-Path $f) {
    $raw = Get-Content $f -Raw -EA 0
    if ($raw -and $raw.Length -gt 16384) { $raw = $raw.Substring($raw.Length - 16384) }
    $e = [string]$raw
  }
} catch {}
$bios = Get-CimInstance Win32_BIOS -EA 0
$sn = [string]$bios.SerialNumber
$biosObj = $null
if ($bios) {
  $bver = ([string]$bios.SMBIOSBIOSVersion).Trim()
  $bdate = ''
  try {
    if ($bios.ReleaseDate) { $bdate = ([datetime]$bios.ReleaseDate).ToString('yyyy-MM-dd') }
  } catch {}
  if ($bver -or $bdate) { $biosObj = @{ version = $bver; date = $bdate } }
}

$boardObj = $null
try {
  $bb = Get-CimInstance Win32_BaseBoard -EA 0
  if ($bb) {
    $bm = ([string]$bb.Manufacturer).Trim()
    $bp = ([string]$bb.Product).Trim()
    if ($bm -or $bp) { $boardObj = @{ manufacturer = $bm; product = $bp } }
  }
} catch {}

$osObj = $null
try {
  $wos = Get-CimInstance Win32_OperatingSystem -EA 0
  $cv = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion' -EA 0
  $osName = if ($wos) { ([string]$wos.Caption).Trim() } else { '' }
  $osVer = if ($cv -and $cv.DisplayVersion) { ([string]$cv.DisplayVersion).Trim() } else { '' }
  $osBld = if ($wos) { ([string]$wos.BuildNumber).Trim() } else { '' }
  if ($osBld -and $cv -and $null -ne $cv.UBR) { $osBld = "$osBld.$($cv.UBR)" }
  if ($osName -or $osVer -or $osBld) { $osObj = @{ name = $osName; version = $osVer; build = $osBld } }
} catch {}

$secObj = $null
try {
  $sbState = ''
  try {
    $sb = Confirm-SecureBootUEFI -EA Stop
    $sbState = if ($sb) { 'enabled' } else { 'disabled' }
  } catch {
    if ($_.Exception.Message -match 'not supported|Cmdlet not supported') { $sbState = 'unsupported' }
  }
  $tpmPres = $false; $tpmRdy = $false; $tpmVer = ''
  try {
    $tpm = Get-Tpm -EA 0
    if ($tpm) {
      $tpmPres = [bool]$tpm.TpmPresent
      $tpmRdy = [bool]$tpm.TpmReady
    }
    $wtpm = Get-CimInstance -Namespace 'root\cimv2\Security\MicrosoftTpm' -ClassName Win32_Tpm -EA 0
    if ($wtpm -and $wtpm.SpecVersion) {
      $tpmVer = (([string]$wtpm.SpecVersion).Split(',')[0]).Trim()
    }
  } catch {}
  if ($sbState -or $tpmPres -or $tpmVer) {
    $secObj = @{ secure_boot = $sbState; tpm_present = $tpmPres; tpm_ready = $tpmRdy; tpm_version = $tpmVer }
  }
} catch {}

$cpuObj = $null
try {
  $cpus = @(Get-CimInstance Win32_Processor -EA 0)
  if ($cpus.Count -gt 0) {
    $cores = 0; $threads = 0
    foreach ($c in $cpus) {
      if ($c.NumberOfCores) { $cores += [int]$c.NumberOfCores }
      if ($c.NumberOfLogicalProcessors) { $threads += [int]$c.NumberOfLogicalProcessors }
    }
    $cpuObj = @{
      model   = ([string]$cpus[0].Name).Trim()
      cores   = $cores
      threads = $threads
      sockets = $cpus.Count
    }
  }
} catch {}

$ddrMap = @{
  20='DDR'; 21='DDR2'; 22='DDR2 FB-DIMM'; 24='DDR3'; 26='DDR4';
  27='LPDDR'; 28='LPDDR2'; 29='LPDDR3'; 30='LPDDR4'; 34='DDR5'; 35='LPDDR5'
}
$ramObj = $null
try {
  $mods = @()
  $sumBytes = [int64]0
  $ramType = ''
  $ramSpeed = 0
  foreach ($m in @(Get-CimInstance Win32_PhysicalMemory -EA 0)) {
    $cap = [int64]$m.Capacity
    if ($cap -le 0) { continue }
    $sumBytes += $cap
    $mt = ''
    if ($m.SMBIOSMemoryType -and $ddrMap.ContainsKey([int]$m.SMBIOSMemoryType)) {
      $mt = $ddrMap[[int]$m.SMBIOSMemoryType]
    } elseif ($m.MemoryType -and $ddrMap.ContainsKey([int]$m.MemoryType)) {
      $mt = $ddrMap[[int]$m.MemoryType]
    }
    $sp = 0
    if ($m.ConfiguredClockSpeed -gt 0) { $sp = [int]$m.ConfiguredClockSpeed }
    elseif ($m.Speed -gt 0) { $sp = [int]$m.Speed }
    $slot = ([string]$m.DeviceLocator).Trim()
    if (-not $slot) { $slot = ([string]$m.BankLabel).Trim() }
    $maker = ([string]$m.Manufacturer).Trim()
    if (-not $ramType -and $mt) { $ramType = $mt }
    if (-not $ramSpeed -and $sp -gt 0) { $ramSpeed = $sp }
    $mods += @{
      slot           = $slot
      capacity_bytes = $cap
      type           = $mt
      speed_mhz      = $sp
      manufacturer   = $maker
    }
  }
  $totalBytes = $sumBytes
  if ($totalBytes -le 0) {
    $cs = Get-CimInstance Win32_ComputerSystem -EA 0
    if ($cs -and $cs.TotalPhysicalMemory) { $totalBytes = [int64]$cs.TotalPhysicalMemory }
  }
  if ($totalBytes -gt 0 -or $mods.Count -gt 0) {
    $ramObj = @{
      total_bytes = $totalBytes
      type        = $ramType
      speed_mhz   = $ramSpeed
      modules     = $mods
    }
  }
} catch {}

$diskList = @()
try {
  $pds = @(Get-PhysicalDisk -EA 0 | Where-Object { $_.BusType -ne 'USB' -and [int64]$_.Size -gt 0 })
  if ($pds.Count -gt 0) {
    foreach ($pd in $pds) {
      $diskList += @{
        model         = ([string]$pd.FriendlyName).Trim()
        size_bytes    = [int64]$pd.Size
        bus_type      = [string]$pd.BusType
        media_type    = [string]$pd.MediaType
        health_status = [string]$pd.HealthStatus
      }
    }
  } else {
    $gds = @(Get-Disk -EA 0 | Where-Object { $_.BusType -ne 'USB' -and [int64]$_.Size -gt 0 })
    if ($gds.Count -gt 0) {
      foreach ($gd in $gds) {
        $diskList += @{
          model      = ([string]$gd.FriendlyName).Trim()
          size_bytes = [int64]$gd.Size
          bus_type   = [string]$gd.BusType
          media_type = ''
        }
      }
    } else {
      foreach ($dd in @(Get-CimInstance Win32_DiskDrive -EA 0 | Where-Object { $_.InterfaceType -ne 'USB' -and [int64]$_.Size -gt 0 })) {
        $diskList += @{
          model      = ([string]$dd.Model).Trim()
          size_bytes = [int64]$dd.Size
          bus_type   = [string]$dd.InterfaceType
          media_type = ''
        }
      }
    }
  }
} catch {}

$gpuList = @()
try {
  $vramByName = @{}
  foreach ($k in @(Get-ChildItem 'HKLM:\SYSTEM\ControlSet001\Control\Class\{4d36e968-e325-11ce-bfc1-08002be10318}' -EA 0)) {
    if ($k.PSChildName -notmatch '^\d{4}$') { continue }
    $p = Get-ItemProperty $k.PSPath -EA 0
    $desc = ([string]$p.DriverDesc).Trim()
    if (-not $desc) { continue }
    $qw = $p.'HardwareInformation.qwMemorySize'
    $vb = [int64]0
    if ($qw -is [int64] -or $qw -is [uint64] -or $qw -is [int32] -or $qw -is [uint32]) {
      $vb = [int64]$qw
    } elseif ($qw -is [byte[]] -and $qw.Length -ge 8) {
      $vb = [BitConverter]::ToInt64($qw, 0)
    }
    if ($vb -gt 0 -and (-not $vramByName.ContainsKey($desc) -or $vb -gt $vramByName[$desc])) {
      $vramByName[$desc] = $vb
    }
  }
  foreach ($g in @(Get-CimInstance Win32_VideoController -EA 0)) {
    $gn = ([string]$g.Name).Trim()
    if (-not $gn) { continue }
    $vb = [int64]0
    if ($vramByName.ContainsKey($gn)) {
      $vb = $vramByName[$gn]
    } elseif ($g.AdapterRAM -and [uint64]$g.AdapterRAM -gt 0) {
      $vb = [int64][uint64]$g.AdapterRAM
    }
    $gpuList += @{
      name       = $gn
      vram_bytes = $vb
    }
  }
} catch {}

$batObj = $null
try {
  $bsd = Get-CimInstance -Namespace 'root\wmi' -ClassName BatteryStaticData -EA 0 | Select-Object -First 1
  $bfc = Get-CimInstance -Namespace 'root\wmi' -ClassName BatteryFullChargedCapacity -EA 0 | Select-Object -First 1
  $bcc = Get-CimInstance -Namespace 'root\wmi' -ClassName BatteryCycleCount -EA 0 | Select-Object -First 1
  if ($bsd -and $bfc -and [int64]$bsd.DesignedCapacity -gt 0 -and [int64]$bfc.FullChargedCapacity -gt 0) {
    $des = [int64]$bsd.DesignedCapacity
    $ful = [int64]$bfc.FullChargedCapacity
    $pct = [int][math]::Round(($ful * 100.0) / $des)
    if ($pct -gt 100) { $pct = 100 }
    $cyc = if ($bcc -and $bcc.CycleCount) { [int]$bcc.CycleCount } else { 0 }
    $batObj = @{
      name        = ([string]$bsd.DeviceName).Trim()
      design_mwh  = $des
      full_mwh    = $ful
      health_pct  = $pct
      cycle_count = $cyc
    }
  }
} catch {}

$nicList = @()
try {
  foreach ($na in @(Get-NetAdapter -Physical -EA 0 | Select-Object -First 16)) {
    $mac = ([string]$na.MacAddress).Trim()
    $desc = ([string]$na.InterfaceDescription).Trim()
    if (-not $desc -and -not $mac) { continue }
    $mt = [string]$na.PhysicalMediaType
    if (-not $mt) { $mt = [string]$na.MediaType }
    $nicList += @{
      name        = ([string]$na.Name).Trim()
      description = $desc
      mac         = $mac
      media_type  = $mt
    }
  }
} catch {}

$hw = @{
  bios        = $biosObj
  motherboard = $boardObj
  os          = $osObj
  security    = $secObj
  cpu         = $cpuObj
  ram         = $ramObj
  disks       = $diskList
  gpus        = $gpuList
  battery     = $batObj
  nics        = $nicList
}
$payload = @{
  h  = $env:COMPUTERNAME
  s  = $sn
  d  = $d
  u  = $u
  e  = $e
  hw = $hw
}
$body = [Text.Encoding]::UTF8.GetBytes(($payload | ConvertTo-Json -Depth 5 -Compress))
foreach ($i in 1..18) {
  try {
    Invoke-RestMethod -Method Post -ContentType 'application/json; charset=utf-8' -Body $body -TimeoutSec 10 $Url | Out-Null
    break
  } catch {
    Start-Sleep -Seconds 5
  }
}
`

var windowsInstallReportScriptSHA256 = func() string {
	sum := sha256.Sum256([]byte(WindowsInstallReportScript))
	return hex.EncodeToString(sum[:])
}()

// WindowsInstallReportScriptSHA256 returns the lowercase hex SHA-256 of
// WindowsInstallReportScript.
func WindowsInstallReportScriptSHA256() string {
	return windowsInstallReportScriptSHA256
}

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
		fmt.Sprintf(
			`powershell -NoP -C "sc $env:WINDIR\Temp\omb-ir.ps1 '$u=''http://%s/boot/ir-script.ps1'';$h=''%s'''"`,
			host, windowsInstallReportScriptSHA256,
		),
		fmt.Sprintf(
			`powershell -NoP -C "ac $env:WINDIR\Temp\omb-ir.ps1 '$r=''http://%s/boot/ir?t=%s'';$p=$env:WINDIR+''\Temp\omb-ir2.ps1'''"`,
			host, token,
		),
		`powershell -NoP -C "ac $env:WINDIR\Temp\omb-ir.ps1 'foreach($i in 1..18){try{iwr $u -OutFile $p -UseBasicParsing -TimeoutSec 10;if((Get-FileHash $p -Algorithm SHA256).Hash -ieq $h){& $p $r;break}}catch{sleep 5}}'"`,
		`powershell -NoP -C "ac $env:WINDIR\Temp\omb-ir.ps1 'schtasks /Delete /TN OMBReport /F;ri $p,$PSCommandPath -Force -EA 0'"`,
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
if command -v python3 >/dev/null 2>&1; then
  OMB_URL="$URL" OMB_TOKEN="$TOKEN" OMB_HOST="$HOST" OMB_SERIAL="$SERIAL" python3 - <<'PYEOF' >/dev/null 2>&1
import glob, json, os, re, subprocess, time, urllib.request

def run(cmd):
    try:
        return subprocess.check_output(cmd, stderr=subprocess.DEVNULL, text=True, timeout=5)
    except Exception:
        return ""

def collect_cpu():
    model, threads = "", 0
    phys_ids, core_pairs = set(), set()
    try:
        with open("/proc/cpuinfo", "r", encoding="utf-8", errors="ignore") as f:
            phys = core = None
            for line in f:
                if ":" not in line:
                    if phys is not None and core is not None:
                        core_pairs.add((phys, core))
                    phys = core = None
                    continue
                k, v = [x.strip() for x in line.split(":", 1)]
                if k == "processor":
                    threads += 1
                elif k == "model name" and not model:
                    model = v
                elif k == "physical id":
                    phys = v
                    phys_ids.add(v)
                elif k == "core id":
                    core = v
            if phys is not None and core is not None:
                core_pairs.add((phys, core))
    except Exception:
        pass
    cores = len(core_pairs) or threads
    sockets = len(phys_ids) or (1 if threads > 0 else 0)
    if not model:
        out = run(["lscpu", "-J"])
        if out:
            try:
                for item in json.loads(out).get("lscpu", []):
                    if item.get("field", "").lower().startswith("model name"):
                        model = item.get("data", "").strip()
                        break
            except Exception:
                pass
    if model or cores or threads:
        return {"model": model, "cores": cores, "threads": threads, "sockets": sockets}
    return None

def parse_size_bytes(text):
    m = re.match(r"^\s*(\d+)\s*(B|KB|KiB|MB|MiB|GB|GiB|TB|TiB)?\s*$", text, re.I)
    if not m:
        return 0
    val = int(m.group(1))
    unit = (m.group(2) or "B").lower()
    mult = {"b": 1, "kb": 1024, "kib": 1024, "mb": 1024**2, "mib": 1024**2, "gb": 1024**3, "gib": 1024**3, "tb": 1024**4, "tib": 1024**4}
    return val * mult.get(unit, 1)

def collect_ram():
    modules = []
    dmi = run(["dmidecode", "-t", "memory"])
    if dmi:
        for block in dmi.split("\n\n"):
            if "Memory Device" not in block:
                continue
            kv = {}
            for line in block.splitlines():
                if ":" in line:
                    k, v = line.split(":", 1)
                    kv[k.strip()] = v.strip()
            sz = parse_size_bytes(kv.get("Size", ""))
            if sz <= 0:
                continue
            mtype = kv.get("Type", "")
            if mtype.lower() in ("unknown", "other", "<out of spec>", "ram"):
                mtype = ""
            speed = 0
            for sk in ("Configured Memory Speed", "Speed"):
                m = re.search(r"(\d+)\s*(MT/s|MHz)", kv.get(sk, ""), re.I)
                if m:
                    speed = int(m.group(1))
                    break
            slot = kv.get("Locator") or kv.get("Bank Locator") or ""
            maker = kv.get("Manufacturer", "")
            if maker.lower() in ("not specified", "unknown", "no dimm", "none", "manufacturer"):
                maker = ""
            modules.append({"slot": slot, "capacity_bytes": sz, "type": mtype, "speed_mhz": speed, "manufacturer": maker})
    total = sum(m["capacity_bytes"] for m in modules)
    if total <= 0:
        try:
            with open("/proc/meminfo", "r", encoding="utf-8", errors="ignore") as f:
                for line in f:
                    if line.startswith("MemTotal:"):
                        parts = line.split()
                        if len(parts) >= 2:
                            total = int(parts[1]) * 1024
                        break
        except Exception:
            pass
    ram_type = next((m["type"] for m in modules if m["type"]), "")
    ram_speed = next((m["speed_mhz"] for m in modules if m["speed_mhz"] > 0), 0)
    if total > 0 or modules:
        return {"total_bytes": total, "type": ram_type, "speed_mhz": ram_speed, "modules": modules}
    return None

def collect_disks():
    disks = []
    out = run(["lsblk", "-J", "-b", "-d", "-o", "NAME,TYPE,MODEL,SIZE,ROTA,TRAN"])
    if out:
        try:
            for d in json.loads(out).get("blockdevices", []):
                if (d.get("type") or "").lower() != "disk":
                    continue
                tran = (d.get("tran") or "").strip()
                if tran.lower() == "usb":
                    continue
                size = int(d.get("size") or 0)
                if size <= 0:
                    continue
                model = (d.get("model") or d.get("name") or "").strip()
                rota = d.get("rota")
                media = ""
                if rota is True or str(rota) == "1":
                    media = "HDD"
                elif rota is False or str(rota) == "0":
                    media = "SSD"
                disks.append({"model": model, "size_bytes": size, "bus_type": tran, "media_type": media})
        except Exception:
            pass
    return disks

def collect_gpus():
    gpus = []
    vram_by_slot = {}
    for p in glob.glob("/sys/class/drm/card*/device/mem_info_vram_total"):
        try:
            val = int(open(p).read().strip())
            slot = os.path.basename(os.path.realpath(os.path.dirname(p)))
            if val > 0:
                vram_by_slot[slot] = val
                vram_by_slot[slot.removeprefix("0000:")] = val
        except Exception:
            pass
    nv_vram = {}
    nv_out = run(["nvidia-smi", "--query-gpu=pci.bus_id,memory.total", "--format=csv,noheader,nounits"])
    for line in nv_out.splitlines():
        parts = [x.strip() for x in line.split(",")]
        if len(parts) == 2 and parts[1].isdigit():
            slot = parts[0].lower().removeprefix("00000000:").removeprefix("0000:")
            nv_vram[slot] = int(parts[1]) * 1024 * 1024
    out = run(["lspci", "-D", "-mm"])
    for line in out.splitlines():
        cols = re.findall(r'"([^"]*)"|(\S+)', line)
        vals = [a or b for a, b in cols]
        if len(vals) < 4:
            continue
        slot, cls, vendor, dev = vals[0].lower(), vals[1], vals[2], vals[3]
        if not any(k in cls for k in ("VGA", "3D", "Display")):
            continue
        name = (vendor + " " + dev).strip()
        short_slot = slot.removeprefix("0000:")
        vram = nv_vram.get(short_slot) or vram_by_slot.get(slot) or vram_by_slot.get(short_slot) or 0
        gpus.append({"name": name, "vram_bytes": vram})
    return gpus

def read_text(path):
    try:
        with open(path, "r", encoding="utf-8", errors="ignore") as f:
            return f.read().strip()
    except Exception:
        return ""

def collect_bios():
    ver = read_text("/sys/class/dmi/id/bios_version")
    dt = read_text("/sys/class/dmi/id/bios_date")
    if ver or dt:
        return {"version": ver, "date": dt}
    return None

def collect_board():
    maker = read_text("/sys/class/dmi/id/board_vendor")
    prod = read_text("/sys/class/dmi/id/board_name")
    if maker or prod:
        return {"manufacturer": maker, "product": prod}
    return None

def collect_os():
    kv = {}
    for line in read_text("/etc/os-release").splitlines():
        if "=" in line:
            k, v = line.split("=", 1)
            kv[k.strip()] = v.strip().strip('"')
    name = kv.get("PRETTY_NAME") or kv.get("NAME") or ""
    ver = kv.get("VERSION_ID") or ""
    bld = run(["uname", "-r"]).strip()
    if name or ver or bld:
        return {"name": name, "version": ver, "build": bld}
    return None

def collect_security():
    sb = ""
    if os.path.isdir("/sys/firmware/efi"):
        p = "/sys/firmware/efi/efivars/SecureBoot-8be4df61-93ca-11d2-aa0d-00e098032b8c"
        try:
            data = open(p, "rb").read()
            if len(data) >= 5:
                sb = "enabled" if data[4] == 1 else "disabled"
        except Exception:
            pass
    else:
        sb = "unsupported"
    tpm_ver = read_text("/sys/class/tpm/tpm0/tpm_version_major")
    tpm_pres = bool(tpm_ver) or os.path.exists("/dev/tpm0") or os.path.exists("/dev/tpmrm0")
    if tpm_ver == "2":
        tpm_ver = "2.0"
    if sb or tpm_pres or tpm_ver:
        return {"secure_boot": sb, "tpm_present": tpm_pres, "tpm_ready": tpm_pres, "tpm_version": tpm_ver}
    return None

def collect_battery():
    for bp in sorted(glob.glob("/sys/class/power_supply/BAT*")):
        des = read_text(os.path.join(bp, "energy_full_design"))
        ful = read_text(os.path.join(bp, "energy_full"))
        des_mwh = int(des) // 1000 if des.isdigit() else 0
        ful_mwh = int(ful) // 1000 if ful.isdigit() else 0
        if des_mwh <= 0 or ful_mwh <= 0:
            cd = read_text(os.path.join(bp, "charge_full_design"))
            cf = read_text(os.path.join(bp, "charge_full"))
            vn = read_text(os.path.join(bp, "voltage_min_design")) or read_text(os.path.join(bp, "voltage_now"))
            if cd.isdigit() and cf.isdigit() and vn.isdigit():
                des_mwh = (int(cd) * int(vn)) // 10**9
                ful_mwh = (int(cf) * int(vn)) // 10**9
        if des_mwh > 0 and ful_mwh > 0:
            pct = min(100, int(round(ful_mwh * 100.0 / des_mwh)))
            cyc_s = read_text(os.path.join(bp, "cycle_count"))
            cyc = int(cyc_s) if cyc_s.isdigit() else 0
            bname = read_text(os.path.join(bp, "model_name")) or os.path.basename(bp)
            return {"name": bname, "design_mwh": des_mwh, "full_mwh": ful_mwh, "health_pct": pct, "cycle_count": cyc}
    return None

def collect_nics():
    nics = []
    for np in sorted(glob.glob("/sys/class/net/*")):
        if not os.path.exists(os.path.join(np, "device")):
            continue
        iface = os.path.basename(np)
        mac = read_text(os.path.join(np, "address"))
        media = "Wi-Fi" if os.path.isdir(os.path.join(np, "wireless")) else "Ethernet"
        desc = iface
        try:
            slot = os.path.basename(os.path.realpath(os.path.join(np, "device")))
            out = run(["lspci", "-s", slot, "-mm"])
            cols = re.findall(r'"([^"]*)"|(\S+)', out.strip())
            vals = [a or b for a, b in cols]
            if len(vals) >= 4:
                desc = (vals[2] + " " + vals[3]).strip()
        except Exception:
            pass
        nics.append({"name": iface, "description": desc, "mac": mac, "media_type": media})
    return nics[:16]

hw = {}
bios = collect_bios()
if bios: hw["bios"] = bios
board = collect_board()
if board: hw["motherboard"] = board
os_info = collect_os()
if os_info: hw["os"] = os_info
sec = collect_security()
if sec: hw["security"] = sec
cpu = collect_cpu()
if cpu: hw["cpu"] = cpu
ram = collect_ram()
if ram: hw["ram"] = ram
disks = collect_disks()
if disks: hw["disks"] = disks
gpus = collect_gpus()
if gpus: hw["gpus"] = gpus
bat = collect_battery()
if bat: hw["battery"] = bat
nics = collect_nics()
if nics: hw["nics"] = nics

body = json.dumps({
    "token": os.environ["OMB_TOKEN"],
    "hostname": os.environ["OMB_HOST"],
    "serial": os.environ["OMB_SERIAL"],
    "hardware": hw,
}).encode("utf-8")

for _ in range(18):
    try:
        req = urllib.request.Request(os.environ["OMB_URL"], data=body, headers={"Content-Type": "application/json"})
        with urllib.request.urlopen(req, timeout=10):
            break
    except Exception:
        time.sleep(5)
PYEOF
elif command -v curl >/dev/null 2>&1; then
  i=0
  while [ "$i" -lt 18 ]; do
    BODY=$(printf '{"token":"%%s","hostname":"%%s","serial":"%%s"}' "$TOKEN" "$HOST" "$SERIAL")
    if curl -fsS --max-time 5 -H 'Content-Type: application/json' -d "$BODY" "$URL" >/dev/null 2>&1; then
      break
    fi
    i=$((i + 1))
    sleep 5
  done
fi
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
