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
$ProgressPreference = 'SilentlyContinue'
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
$df = Join-Path $env:WINDIR 'Panther\omb-drivers.log'
$dl = ''
try {
  if (Test-Path $df) {
    $b = [IO.File]::ReadAllBytes($df)
    $rawD = ''
    try {
      $rawD = (New-Object Text.UTF8Encoding($false, $true)).GetString($b)
    } catch {
      $cp = 0
      try { $cp = [int](Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Nls\CodePage' -EA 0).OEMCP } catch {}
      if ($cp -le 0) { $cp = [Globalization.CultureInfo]::InstalledUICulture.TextInfo.OEMCodePage }
      try { $rawD = [Text.Encoding]::GetEncoding($cp).GetString($b) } catch { $rawD = [Text.Encoding]::Default.GetString($b) }
    }
    $rawD = $rawD.TrimStart([char]0xFEFF)
    if ($rawD -and $rawD.Length -gt 16384) { $rawD = $rawD.Substring($rawD.Length - 16384) }
    $dl = [string]$rawD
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
  $rawMods = @()
  $devCounts = @{}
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
    $dev = ([string]$m.DeviceLocator).Trim()
    $bank = ([string]$m.BankLabel).Trim()
    if ($dev) {
      $dk = $dev.ToLowerInvariant()
      $devCounts[$dk] = ([int]$devCounts[$dk]) + 1
    }
    $maker = ([string]$m.Manufacturer).Trim()
    $part = ([string]$m.PartNumber).Trim()
    $ser = ([string]$m.SerialNumber).Trim()
    if (-not $ramType -and $mt) { $ramType = $mt }
    if (-not $ramSpeed -and $sp -gt 0) { $ramSpeed = $sp }
    $rawMods += @{
      dev            = $dev
      bank           = $bank
      capacity_bytes = $cap
      type           = $mt
      speed_mhz      = $sp
      manufacturer   = $maker
      part_number    = $part
      serial         = $ser
    }
  }
  foreach ($rm in $rawMods) {
    $dev = $rm.dev
    $bank = $rm.bank
    $slot = $dev
    if ($dev -and $devCounts[$dev.ToLowerInvariant()] -gt 1 -and $bank -and $bank -ine $dev -and $dev.ToLowerInvariant().IndexOf($bank.ToLowerInvariant()) -lt 0) {
      $slot = "$bank / $dev"
    } elseif (-not $slot) {
      $slot = $bank
    }
    $mods += @{
      slot           = $slot
      capacity_bytes = $rm.capacity_bytes
      type           = $rm.type
      speed_mhz      = $rm.speed_mhz
      manufacturer   = $rm.manufacturer
      part_number    = $rm.part_number
      serial         = $rm.serial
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
$getBattery = {
  $batXml = Join-Path $env:WINDIR 'Temp\omb-bat.xml'
  try {
    Remove-Item -LiteralPath $batXml -Force -EA 0
    & powercfg.exe /batteryreport /xml /output $batXml 2>$null | Out-Null
    if (Test-Path -LiteralPath $batXml) {
      [xml]$bx = Get-Content -LiteralPath $batXml -Raw -EA 0
      $sumDes = [int64]0; $sumFul = [int64]0; $maxCyc = 0; $bName = ''; $bSerials = @()
      foreach ($b in @($bx.BatteryReport.Batteries.Battery)) {
        if (-not $b) { continue }
        [int64]$dv = 0; [int64]$fv = 0
        if ([int64]::TryParse(([string]$b.DesignCapacity).Trim(), [ref]$dv) -and [int64]::TryParse(([string]$b.FullChargeCapacity).Trim(), [ref]$fv) -and $dv -gt 0 -and $fv -gt 0) {
          $sumDes += $dv
          $sumFul += $fv
          [int]$cv = 0
          if ([int]::TryParse(([string]$b.CycleCount).Trim(), [ref]$cv) -and $cv -gt $maxCyc) { $maxCyc = $cv }
          if (-not $bName) {
            $id = ([string]$b.Id).Trim()
            $mk = ([string]$b.Manufacturer).Trim()
            if ($id) { $bName = $id } elseif ($mk) { $bName = $mk }
          }
          $sn = ([string]$b.SerialNumber).Trim()
          if ($sn -and ($bSerials -notcontains $sn)) { $bSerials += $sn }
        }
      }
      if ($sumDes -gt 0 -and $sumFul -gt 0) {
        $pct = [int][math]::Round(($sumFul * 100.0) / $sumDes)
        if ($pct -gt 100) { $pct = 100 }
        return @{
          name        = $bName
          serial      = ($bSerials -join ', ')
          design_mwh  = $sumDes
          full_mwh    = $sumFul
          health_pct  = $pct
          cycle_count = $maxCyc
        }
      }
    }
  } catch {} finally {
    Remove-Item -LiteralPath $batXml -Force -EA 0
  }
  try {
    $bsdList = @(Get-WmiObject -Namespace 'root\wmi' -Class BatteryStaticData -EA 0)
    if ($bsdList.Count -eq 0) { $bsdList = @(Get-CimInstance -Namespace 'root\wmi' -ClassName BatteryStaticData -EA 0) }
    $bfcList = @(Get-WmiObject -Namespace 'root\wmi' -Class BatteryFullChargedCapacity -EA 0)
    if ($bfcList.Count -eq 0) { $bfcList = @(Get-CimInstance -Namespace 'root\wmi' -ClassName BatteryFullChargedCapacity -EA 0) }
    $bccList = @(Get-WmiObject -Namespace 'root\wmi' -Class BatteryCycleCount -EA 0)
    if ($bccList.Count -eq 0) { $bccList = @(Get-CimInstance -Namespace 'root\wmi' -ClassName BatteryCycleCount -EA 0) }
    $bfcMap = @{}
    foreach ($x in $bfcList) {
      if ($x -and $x.InstanceName) { $bfcMap[[string]$x.InstanceName] = $x }
    }
    $bccMap = @{}
    foreach ($x in $bccList) {
      if ($x -and $x.InstanceName) { $bccMap[[string]$x.InstanceName] = $x }
    }
    $sumDes = [int64]0; $sumFul = [int64]0; $maxCyc = 0; $bName = ''; $bSerials = @()
    foreach ($sd in $bsdList) {
      if (-not $sd) { continue }
      $des = [int64]$sd.DesignedCapacity
      if ($des -le 0) { continue }
      $inst = [string]$sd.InstanceName
      $fc = $null
      if ($inst -and $bfcMap.ContainsKey($inst)) { $fc = $bfcMap[$inst] }
      elseif ($bfcList.Count -eq 1) { $fc = $bfcList[0] }
      if (-not $fc) { continue }
      $ful = [int64]$fc.FullChargedCapacity
      if ($ful -le 0) { continue }
      $sumDes += $des
      $sumFul += $ful
      if (-not $bName -and $sd.DeviceName) { $bName = ([string]$sd.DeviceName).Trim() }
      if ($sd.SerialNumber) {
        $sn = ([string]$sd.SerialNumber).Trim()
        if ($sn -and ($bSerials -notcontains $sn)) { $bSerials += $sn }
      }
      $cc = $null
      if ($inst -and $bccMap.ContainsKey($inst)) { $cc = $bccMap[$inst] }
      elseif ($bccList.Count -eq 1) { $cc = $bccList[0] }
      if ($cc -and $cc.CycleCount -and [int]$cc.CycleCount -gt $maxCyc) { $maxCyc = [int]$cc.CycleCount }
    }
    if ($sumDes -gt 0 -and $sumFul -gt 0) {
      $pct = [int][math]::Round(($sumFul * 100.0) / $sumDes)
      if ($pct -gt 100) { $pct = 100 }
      return @{
        name        = $bName
        serial      = ($bSerials -join ', ')
        design_mwh  = $sumDes
        full_mwh    = $sumFul
        health_pct  = $pct
        cycle_count = $maxCyc
      }
    }
  } catch {}
  try {
    $sumDes = [int64]0; $sumFul = [int64]0; $bName = ''
    foreach ($wb in @(Get-CimInstance Win32_Battery -EA 0)) {
      if (-not $wb) { continue }
      $des = [int64]$wb.DesignCapacity
      $ful = [int64]$wb.FullChargeCapacity
      if ($des -gt 0 -and $ful -gt 0) {
        $sumDes += $des
        $sumFul += $ful
        if (-not $bName -and $wb.Name) { $bName = ([string]$wb.Name).Trim() }
      }
    }
    if ($sumDes -gt 0 -and $sumFul -gt 0) {
      $pct = [int][math]::Round(($sumFul * 100.0) / $sumDes)
      if ($pct -gt 100) { $pct = 100 }
      return @{
        name        = $bName
        design_mwh  = $sumDes
        full_mwh    = $sumFul
        health_pct  = $pct
        cycle_count = 0
      }
    }
  } catch {}
  return $null
}
try {
  $batObj = & $getBattery
  if (-not $batObj) {
    $wbPresent = @(Get-CimInstance Win32_Battery -EA 0)
    if ($wbPresent.Count -gt 0) {
      Start-Sleep -Seconds 3
      $batObj = & $getBattery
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
$swResults = @()
try {
  $uObj = [Uri]$Url
  $baseUrl = "$($uObj.Scheme)://$($uObj.Authority)"
  $tok = ''
  foreach ($kv in ($uObj.Query.TrimStart('?') -split '&')) {
    if ($kv -like 't=*') { $tok = $kv.Substring(2); break }
  }
  if ($tok) {
    $reportSw = {
      param([string]$s, [string]$c, [string]$st, [string]$rc)
      try {
        $q = "token=$tok&slug=$([Uri]::EscapeDataString($s))&context=$c&status=$st"
        if ($rc -ne '') { $q += "&code=$([Uri]::EscapeDataString($rc))" }
        Invoke-RestMethod -Method Post -TimeoutSec 10 "$baseUrl/boot/software/report?$q" | Out-Null
      } catch {}
    }
    $manifest = $null
    foreach ($try in 1..6) {
      try {
        $manifest = Invoke-RestMethod -Method Get -TimeoutSec 15 "$baseUrl/boot/software/manifest?token=$tok"
        break
      } catch { Start-Sleep -Seconds 5 }
    }
    if ($manifest -and $manifest.packages) {
      foreach ($pkg in @($manifest.packages)) {
        $swTimer = [Diagnostics.Stopwatch]::StartNew()
        $slug = [string]$pkg.slug
        $name = [string]$pkg.name
        $ctxMode = if ($pkg.exec_context -eq 'user') { 'user' } else { 'system' }
        $actMode = [string]$pkg.action_mode
        $destDir = [Environment]::ExpandEnvironmentVariables(([string]$pkg.dest_dir_windows).Trim())
        $cmdLine = ([string]$pkg.install_command).Trim()
        $timeoutSec = if ($pkg.timeout_seconds -gt 0) { [int]$pkg.timeout_seconds } else { 600 }
        $okCodes = @(0, 3010)
        if ($pkg.success_codes -and @($pkg.success_codes).Count -gt 0) { $okCodes = @($pkg.success_codes | ForEach-Object { [int]$_ }) }
        $workDir = ''
        $cleanupWork = $false
        if ($ctxMode -eq 'user') {
          $workDir = Join-Path $env:ProgramData ("OMB\user-packages\$slug")
        } elseif (($actMode -eq 'copy' -or $actMode -eq 'copy_and_install') -and $destDir) {
          $workDir = $destDir
        } else {
          $workDir = Join-Path $env:WINDIR ("Temp\omb-sw\$slug")
          $cleanupWork = $true
        }
        try {
          New-Item -ItemType Directory -Path $workDir -Force | Out-Null
          $dlErr = ''
          foreach ($f in @($pkg.files)) {
            $rel = ([string]$f.path).TrimStart('/')
            if (-not $rel) { continue }
            $dstFile = Join-Path $workDir ($rel -replace '/', '\')
            New-Item -ItemType Directory -Path (Split-Path $dstFile -Parent) -Force | Out-Null
            $encPath = (($rel -split '/') | ForEach-Object { [Uri]::EscapeDataString($_) }) -join '/'
            $fUrl = "$baseUrl/boot/software/file/$slug/$encPath" + "?token=$tok"
            $okFile = $false
            for ($a = 1; $a -le 3; $a++) {
              try {
                Invoke-WebRequest -Uri $fUrl -OutFile $dstFile -UseBasicParsing -TimeoutSec 300
                if ($f.sha256) {
                  $got = (Get-FileHash -Path $dstFile -Algorithm SHA256).Hash.ToLowerInvariant()
                  if ($got -ne ([string]$f.sha256).ToLowerInvariant()) { throw "SHA-256 mismatch for $rel" }
                }
                $okFile = $true
                break
              } catch {
                $dlErr = $_.Exception.Message
                Start-Sleep -Seconds 3
              }
            }
            if (-not $okFile) { throw "Download failed: $dlErr" }
          }
          if ($ctxMode -eq 'user') {
            $runScript = Join-Path $workDir 'omb-run.ps1'
            $lines = @('$ErrorActionPreference = ''SilentlyContinue''', ('$env:OMB_PKG_DIR = ''' + $workDir + ''''), "Set-Location '$workDir'")
            if (($actMode -eq 'copy' -or $actMode -eq 'copy_and_install') -and $destDir) {
              $lines += ('New-Item -ItemType Directory -Path "' + $destDir + '" -Force | Out-Null')
              $lines += ('Get-ChildItem -LiteralPath ''' + $workDir + ''' -Exclude ''omb-run.ps1'' | Copy-Item -Destination "' + $destDir + '" -Recurse -Force')
            }
            if (($actMode -eq 'install' -or $actMode -eq 'copy_and_install') -and $cmdLine) {
              $escCmd = $cmdLine -replace '"', '\"'
              $lines += ('Start-Process -FilePath ''cmd.exe'' -ArgumentList ''/c ' + $escCmd + ''' -WorkingDirectory ''' + $workDir + ''' -Wait -WindowStyle Hidden')
            }
            if ($pkg.first_user_only) {
              $lines += ('Set-Location $env:TEMP; Remove-Item -LiteralPath ''' + $workDir + ''' -Recurse -Force -EA 0')
            }
            Set-Content -Path $runScript -Value ($lines -join [Environment]::NewLine) -Encoding UTF8
            $stub = 'powershell.exe -NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File "' + $runScript + '"'
            if ($pkg.first_user_only) {
              & icacls.exe $workDir /grant "*S-1-5-32-545:(OI)(CI)M" /T /Q | Out-Null
              Set-ItemProperty -Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\RunOnce' -Name "OMB-$slug" -Value $stub
            } else {
              $asKey = "HKLM:\SOFTWARE\Microsoft\Active Setup\Installed Components\OMB-$slug"
              New-Item -Path $asKey -Force | Out-Null
              Set-ItemProperty -Path $asKey -Name '(Default)' -Value $name
              Set-ItemProperty -Path $asKey -Name 'StubPath' -Value $stub
              Set-ItemProperty -Path $asKey -Name 'Version' -Value ([DateTime]::UtcNow.ToString('yyyy,MM,dd,HHmm'))
              Set-ItemProperty -Path $asKey -Name 'IsInstalled' -Value 1 -Type DWord
            }
            $swTimer.Stop()
            $swResults += @{ slug = $slug; name = $name; context = 'user'; status = 'staged_for_user'; duration_ms = [int64]$swTimer.ElapsedMilliseconds; message = $workDir }
            & $reportSw $slug 'user' 'staged_for_user' ''
          } elseif ($actMode -eq 'copy') {
            $swTimer.Stop()
            $swResults += @{ slug = $slug; name = $name; context = 'system'; status = 'copied'; duration_ms = [int64]$swTimer.ElapsedMilliseconds; message = $workDir }
            & $reportSw $slug 'system' 'copied' ''
          } else {
            $env:OMB_PKG_DIR = $workDir
            $proc = Start-Process -FilePath 'cmd.exe' -ArgumentList @('/c', $cmdLine) -WorkingDirectory $workDir -PassThru -WindowStyle Hidden
            $exited = $proc.WaitForExit($timeoutSec * 1000)
            $swTimer.Stop()
            if (-not $exited) {
              try { $proc.Kill() } catch {}
              $swResults += @{ slug = $slug; name = $name; context = 'system'; status = 'failed'; exit_code = -1; duration_ms = [int64]$swTimer.ElapsedMilliseconds; message = "timeout after ${timeoutSec}s" }
              & $reportSw $slug 'system' 'failed' '-1'
            } elseif ($okCodes -contains $proc.ExitCode) {
              $swResults += @{ slug = $slug; name = $name; context = 'system'; status = 'installed'; exit_code = $proc.ExitCode; duration_ms = [int64]$swTimer.ElapsedMilliseconds; message = "exit $($proc.ExitCode)" }
              & $reportSw $slug 'system' 'installed' ([string]$proc.ExitCode)
            } else {
              $swResults += @{ slug = $slug; name = $name; context = 'system'; status = 'failed'; exit_code = $proc.ExitCode; duration_ms = [int64]$swTimer.ElapsedMilliseconds; message = "exit $($proc.ExitCode)" }
              & $reportSw $slug 'system' 'failed' ([string]$proc.ExitCode)
            }
          }
        } catch {
          $swTimer.Stop()
          $swResults += @{ slug = $slug; name = $name; context = $ctxMode; status = 'failed'; duration_ms = [int64]$swTimer.ElapsedMilliseconds; message = [string]$_.Exception.Message }
          & $reportSw $slug $ctxMode 'failed' ''
        } finally {
          if ($cleanupWork -and $workDir) { Remove-Item -LiteralPath $workDir -Recurse -Force -EA 0 }
        }
      }
    }
  }
} catch {}
$payload = @{
  h  = $env:COMPUTERNAME
  s  = $sn
  d  = $d
  u  = $u
  e  = $e
  dl = $dl
  hw = $hw
  sw = $swResults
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
            dev = kv.get("Locator", "")
            bank = kv.get("Bank Locator", "")
            if bank.lower() in ("not specified", "unknown", "no dimm", "none"):
                bank = ""
            maker = kv.get("Manufacturer", "")
            if maker.lower() in ("not specified", "unknown", "no dimm", "none", "manufacturer"):
                maker = ""
            part = kv.get("Part Number", "")
            if part.lower() in ("not specified", "unknown", "no dimm", "none", "part number", "[empty]"):
                part = ""
            ser = kv.get("Serial Number", "")
            if ser.lower() in ("not specified", "unknown", "no dimm", "none", "serial number", "[empty]"):
                ser = ""
            modules.append({"_dev": dev, "_bank": bank, "slot": dev or bank, "capacity_bytes": sz, "type": mtype, "speed_mhz": speed, "manufacturer": maker, "part_number": part, "serial": ser})
        dev_counts = {}
        for m in modules:
            dk = m["_dev"].lower()
            if dk:
                dev_counts[dk] = dev_counts.get(dk, 0) + 1
        for m in modules:
            dev, bank = m.pop("_dev"), m.pop("_bank")
            if dev and dev_counts.get(dev.lower(), 0) > 1 and bank and bank.lower() != dev.lower() and bank.lower() not in dev.lower():
                m["slot"] = bank + " / " + dev
            else:
                m["slot"] = dev or bank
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
    sum_des, sum_ful, max_cyc, bname, bserials = 0, 0, 0, "", []
    for bp in sorted(glob.glob("/sys/class/power_supply/*")):
        if read_text(os.path.join(bp, "type")) != "Battery":
            continue
        if read_text(os.path.join(bp, "scope")).lower() == "device":
            continue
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
            sum_des += des_mwh
            sum_ful += ful_mwh
            cyc_s = read_text(os.path.join(bp, "cycle_count"))
            if cyc_s.isdigit() and int(cyc_s) > max_cyc:
                max_cyc = int(cyc_s)
            if not bname:
                bname = read_text(os.path.join(bp, "model_name")) or os.path.basename(bp)
            sn = read_text(os.path.join(bp, "serial_number"))
            if sn and sn not in bserials:
                bserials.append(sn)
    if sum_des > 0 and sum_ful > 0:
        pct = min(100, int(round(sum_ful * 100.0 / sum_des)))
        return {"name": bname, "serial": ", ".join(bserials), "design_mwh": sum_des, "full_mwh": sum_ful, "health_pct": pct, "cycle_count": max_cyc}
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

def run_software_packages():
    import hashlib, shutil, urllib.parse
    results = []
    report_url = os.environ.get("OMB_URL", "")
    token = os.environ.get("OMB_TOKEN", "")
    if not report_url or not token:
        return results
    pu = urllib.parse.urlparse(report_url)
    base_url = f"{pu.scheme}://{pu.netloc}"
    manifest = None
    for _ in range(6):
        try:
            with urllib.request.urlopen(f"{base_url}/boot/software/manifest?token={urllib.parse.quote(token)}", timeout=15) as resp:
                manifest = json.loads(resp.read().decode("utf-8"))
                break
        except Exception:
            time.sleep(5)
    if not manifest or not manifest.get("packages"):
        return results
    def report_sw(slug_val, ctx_val, status_val, code_val=""):
        try:
            q = {"token": token, "slug": slug_val, "context": ctx_val, "status": status_val}
            if code_val != "":
                q["code"] = str(code_val)
            req = urllib.request.Request(f"{base_url}/boot/software/report?{urllib.parse.urlencode(q)}", method="POST")
            with urllib.request.urlopen(req, timeout=10):
                pass
        except Exception:
            pass
    for pkg in manifest["packages"]:
        t0 = time.monotonic()
        slug = str(pkg.get("slug") or "")
        name = str(pkg.get("name") or slug)
        ctx_mode = "user" if pkg.get("exec_context") == "user" else "system"
        act_mode = str(pkg.get("action_mode") or "install")
        dest_dir = str(pkg.get("dest_dir_ubuntu") or "").strip()
        cmd_line = str(pkg.get("install_command") or "").strip()
        timeout_sec = int(pkg.get("timeout_seconds") or 600)
        ok_codes = [int(c) for c in (pkg.get("success_codes") or [0])]
        cleanup_work = False
        if ctx_mode == "user":
            work_dir = f"/var/lib/omb-client/user-packages/{slug}"
        elif act_mode in ("copy", "copy_and_install") and dest_dir and "*" not in dest_dir:
            work_dir = dest_dir
        else:
            work_dir = f"/tmp/omb-sw-{slug}"
            cleanup_work = True
        try:
            os.makedirs(work_dir, exist_ok=True)
            for f in (pkg.get("files") or []):
                rel = str(f.get("path") or "").lstrip("/")
                if not rel:
                    continue
                dst = os.path.join(work_dir, rel)
                os.makedirs(os.path.dirname(dst), exist_ok=True)
                enc_rel = "/".join(urllib.parse.quote(p) for p in rel.split("/"))
                f_url = f"{base_url}/boot/software/file/{slug}/{enc_rel}?token={urllib.parse.quote(token)}"
                ok_file = False
                last_err = ""
                for _ in range(3):
                    try:
                        h = hashlib.sha256()
                        with urllib.request.urlopen(f_url, timeout=300) as resp, open(dst, "wb") as out:
                            while True:
                                chunk = resp.read(65536)
                                if not chunk:
                                    break
                                out.write(chunk)
                                h.update(chunk)
                        want = str(f.get("sha256") or "").lower()
                        if want and h.hexdigest().lower() != want:
                            raise ValueError(f"SHA-256 mismatch for {rel}")
                        ok_file = True
                        break
                    except Exception as ex:
                        last_err = str(ex)
                        time.sleep(3)
                if not ok_file:
                    raise RuntimeError(f"Download failed: {last_err}")
            if ctx_mode == "user":
                run_sh = os.path.join(work_dir, "omb-run.sh")
                first_only = bool(pkg.get("first_user_only"))
                script_lines = [
                    "#!/bin/sh",
                    f'MARKER="$HOME/.local/state/omb/pkg-{slug}.done"',
                    '[ -f "$MARKER" ] && exit 0',
                    'mkdir -p "$HOME/.local/state/omb"',
                    f'export OMB_PKG_DIR="{work_dir}"',
                    f'cd "{work_dir}" || exit 0',
                ]
                if act_mode in ("copy", "copy_and_install") and dest_dir:
                    script_lines.append(f'mkdir -p "{dest_dir}" && cp -r "{work_dir}"/* "{dest_dir}"/ 2>/dev/null || true')
                if act_mode in ("install", "copy_and_install") and cmd_line:
                    script_lines.append(cmd_line)
                script_lines.append('touch "$MARKER"')
                if first_only:
                    script_lines.append(f'rm -rf "{work_dir}" "/etc/xdg/autostart/omb-pkg-{slug}.desktop" 2>/dev/null || true')
                with open(run_sh, "w", encoding="utf-8") as sf:
                    sf.write("\n".join(script_lines) + "\n")
                os.chmod(run_sh, 0o755)
                os.makedirs("/etc/xdg/autostart", exist_ok=True)
                desktop = f"/etc/xdg/autostart/omb-pkg-{slug}.desktop"
                with open(desktop, "w", encoding="utf-8") as df:
                    df.write(f"[Desktop Entry]\nType=Application\nName=OMB {name}\nExec={run_sh}\nX-GNOME-Autostart-enabled=true\n")
                if first_only:
                    os.chmod(work_dir, 0o777)
                    os.chmod(desktop, 0o666)
                results.append({"slug": slug, "name": name, "context": "user", "status": "staged_for_user", "duration_ms": int((time.monotonic() - t0) * 1000), "message": work_dir})
                report_sw(slug, "user", "staged_for_user")
            elif act_mode == "copy":
                if "*" in dest_dir:
                    for target_dir in glob.glob(dest_dir):
                        os.makedirs(target_dir, exist_ok=True)
                        shutil.copytree(work_dir, target_dir, dirs_exist_ok=True)
                results.append({"slug": slug, "name": name, "context": "system", "status": "copied", "duration_ms": int((time.monotonic() - t0) * 1000), "message": dest_dir or work_dir})
                report_sw(slug, "system", "copied")
            else:
                env = os.environ.copy()
                env["OMB_PKG_DIR"] = work_dir
                proc = subprocess.run(["bash", "-lc", cmd_line], cwd=work_dir, env=env, timeout=timeout_sec)
                dur = int((time.monotonic() - t0) * 1000)
                if proc.returncode in ok_codes:
                    results.append({"slug": slug, "name": name, "context": "system", "status": "installed", "exit_code": proc.returncode, "duration_ms": dur, "message": f"exit {proc.returncode}"})
                    report_sw(slug, "system", "installed", proc.returncode)
                else:
                    results.append({"slug": slug, "name": name, "context": "system", "status": "failed", "exit_code": proc.returncode, "duration_ms": dur, "message": f"exit {proc.returncode}"})
                    report_sw(slug, "system", "failed", proc.returncode)
        except Exception as ex:
            results.append({"slug": slug, "name": name, "context": ctx_mode, "status": "failed", "duration_ms": int((time.monotonic() - t0) * 1000), "message": str(ex)[:280]})
            report_sw(slug, ctx_mode, "failed")
        finally:
            if cleanup_work:
                shutil.rmtree(work_dir, ignore_errors=True)
    return results

sw_results = run_software_packages()

body = json.dumps({
    "token": os.environ["OMB_TOKEN"],
    "hostname": os.environ["OMB_HOST"],
    "serial": os.environ["OMB_SERIAL"],
    "hardware": hw,
    "software": sw_results,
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
