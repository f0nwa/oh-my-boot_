package control

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
	"time"

	"omb/internal/secureboot"
)

// BuildSecureBootKitZip packages the active OMB Secure Boot certificate in
// DER, ESL, and PEM formats together with Check-OMB-SecureBoot.ps1 and README.txt.
func BuildSecureBootKitZip(cert SecureBootCert) ([]byte, error) {
	if len(cert.CertDER) == 0 {
		return nil, fmt.Errorf("secure boot certificate DER is empty")
	}
	eslBytes, err := secureboot.EncodeESL(cert.CertDER, cert.OwnerGUID)
	if err != nil {
		return nil, fmt.Errorf("encode ESL: %w", err)
	}
	pemBytes := secureboot.EncodePEM(cert.CertDER)
	ps1Bytes := []byte(renderCheckSecureBootPS1(cert))
	readmeBytes := []byte(renderSecureBootKitReadme(cert))

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	modTime := cert.CreatedAt.UTC()
	if modTime.IsZero() {
		modTime = time.Now().UTC()
	}

	files := []struct {
		name string
		data []byte
	}{
		{"omb-secureboot.cer", cert.CertDER},
		{"omb-secureboot.esl", eslBytes},
		{"omb-secureboot.pem", pemBytes},
		{"Check-OMB-SecureBoot.ps1", ps1Bytes},
		{"README.txt", readmeBytes},
	}

	for _, f := range files {
		hdr := &zip.FileHeader{
			Name:     f.name,
			Method:   zip.Deflate,
			Modified: modTime,
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("create zip entry %s: %w", f.name, err)
		}
		if _, err := w.Write(f.data); err != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("write zip entry %s: %w", f.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("close zip: %w", err)
	}
	return buf.Bytes(), nil
}

func psSingleQuoted(s string) string {
	return strings.ReplaceAll(strings.TrimSpace(s), "'", "''")
}

func renderCheckSecureBootPS1(cert SecureBootCert) string {
	sha := strings.ToLower(strings.TrimSpace(cert.CertSHA256))
	subj := psSingleQuoted(cert.Subject)
	guid := psSingleQuoted(cert.OwnerGUID)

	return fmt.Sprintf(`<#
.SYNOPSIS
    Checks UEFI Secure Boot db for the oh my boot_ (OMB) signing certificate
    and standard Microsoft UEFI certificates.

.DESCRIPTION
    Reads UEFI Secure Boot state and the 'db' signature database.
    Use -Backup to save PK, KEK, db, and dbx variables and inspect BitLocker
    protection status before making any UEFI key changes.

    Exit codes:
      0  - Secure Boot is enabled and the OMB certificate is present in db.
      10 - UEFI db was read, but the OMB certificate is NOT present in db.
      1  - Error (requires Administrator privileges, UEFI Secure Boot off/unsupported, or read error).
#>
[CmdletBinding()]
param(
    [switch]$Backup,
    [string]$BackupDir = ".\omb-secureboot-backup"
)

$ErrorActionPreference = 'Stop'

$ExpectedSha256  = '%s'
$ExpectedSubject = '%s'
$ExpectedGuid    = '%s'

function Test-IsAdmin {
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $principal = New-Object Security.Principal.WindowsPrincipal($identity)
    return $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
}

function Get-CertsFromESL {
    param([byte[]]$Raw)
    $certs = @()
    if (-not $Raw -or $Raw.Length -lt 28) {
        return $certs
    }
    # EFI_CERT_X509_GUID (a5c059a1-94e4-4aa7-87b5-ab155c2bf072) in UEFI mixed-endian layout
    $x509Guid = [byte[]](0xa1,0x59,0xc0,0xa5,0xe4,0x94,0xa7,0x4a,0x87,0xb5,0xab,0x15,0x5c,0x2b,0xf0,0x72)
    $offset = 0
    while ($offset + 28 -le $Raw.Length) {
        $listSize = [BitConverter]::ToUInt32($Raw, $offset + 16)
        $headerSize = [BitConverter]::ToUInt32($Raw, $offset + 20)
        $sigSize = [BitConverter]::ToUInt32($Raw, $offset + 24)
        if ($listSize -lt 28 -or ($offset + $listSize) -gt $Raw.Length) {
            break
        }
        $isX509 = $true
        for ($i = 0; $i -lt 16; $i++) {
            if ($Raw[$offset + $i] -ne $x509Guid[$i]) {
                $isX509 = $false
                break
            }
        }
        if ($isX509 -and $sigSize -gt 16) {
            $pos = $offset + 28 + $headerSize
            $end = $offset + $listSize
            while ($pos + $sigSize -le $end) {
                $certLen = $sigSize - 16
                $certBytes = New-Object byte[] $certLen
                [Array]::Copy($Raw, $pos + 16, $certBytes, 0, $certLen)
                try {
                    $x509 = New-Object System.Security.Cryptography.X509Certificates.X509Certificate2(,$certBytes)
                    $sha = [System.Security.Cryptography.SHA256]::Create()
                    $hashBytes = $sha.ComputeHash($x509.RawData)
                    $shaHex = ([BitConverter]::ToString($hashBytes) -replace '-', '').ToLowerInvariant()
                    $certs += [PSCustomObject]@{
                        Subject = $x509.Subject
                        Issuer  = $x509.Issuer
                        SHA256  = $shaHex
                    }
                } catch {
                    # Skip malformed entry
                }
                $pos += $sigSize
            }
        }
        $offset += $listSize
    }
    return $certs
}

if (-not (Test-IsAdmin)) {
    Write-Error "Please run PowerShell as Administrator to read UEFI Secure Boot variables."
    exit 1
}

if ($Backup) {
    New-Item -ItemType Directory -Path $BackupDir -Force | Out-Null
    Write-Host "Backing up UEFI Secure Boot variables to: $BackupDir"
    foreach ($varName in @('PK', 'KEK', 'db', 'dbx')) {
        try {
            $val = Get-SecureBootUEFI -Name $varName
            $outPath = Join-Path $BackupDir "$varName.bin"
            [IO.File]::WriteAllBytes($outPath, $val.Bytes)
            Write-Host "  [OK] Saved $varName ($($val.Bytes.Length) bytes) -> $outPath"
        } catch {
            Write-Warning "  [WARN] Could not read ${varName}: $($_.Exception.Message)"
        }
    }
    Write-Host ""
    Write-Host "Checking BitLocker protection status (make sure you have your recovery key before editing UEFI keys):"
    if (Get-Command Get-BitLockerVolume -ErrorAction SilentlyContinue) {
        try {
            Get-BitLockerVolume | ForEach-Object {
                Write-Host "  Volume $($_.MountPoint): ProtectionStatus=$($_.ProtectionStatus), VolumeStatus=$($_.VolumeStatus)"
            }
        } catch {
            Write-Warning "  Could not query BitLocker via Get-BitLockerVolume: $($_.Exception.Message)"
        }
    } else {
        Write-Host "  Get-BitLockerVolume cmdlet not available; check BitLocker status with 'manage-bde -status'."
    }
    Write-Host ""
}

try {
    $sbEnabled = Confirm-SecureBootUEFI
} catch {
    Write-Error "UEFI Secure Boot is not supported on this machine: $($_.Exception.Message)"
    exit 1
}

Write-Host "Secure Boot enabled: $sbEnabled"
if (-not $sbEnabled) {
    Write-Error "Secure Boot is currently disabled."
    exit 1
}

try {
    $dbVar = Get-SecureBootUEFI -Name db
} catch {
    Write-Error "Failed to read UEFI db variable: $($_.Exception.Message)"
    exit 1
}

$certs = Get-CertsFromESL -Raw $dbVar.Bytes

$hasWin2011   = ($certs | Where-Object { $_.Subject -like '*Microsoft Windows Production PCA 2011*' }).Count -gt 0
$hasWin2023   = ($certs | Where-Object { $_.Subject -like '*Windows UEFI CA 2023*' }).Count -gt 0
$has3rd2011   = ($certs | Where-Object { $_.Subject -like '*Microsoft Corporation UEFI CA 2011*' }).Count -gt 0
$has3rd2023   = ($certs | Where-Object { $_.Subject -like '*Microsoft UEFI CA 2023*' }).Count -gt 0
$hasOMB       = ($certs | Where-Object { $_.SHA256 -eq $ExpectedSha256 }).Count -gt 0

function Write-CheckLine {
    param([string]$Label, [bool]$Present)
    $mark = if ($Present) { 'PRESENT' } else { 'missing' }
    Write-Host ("  {0,-42} : {1}" -f $Label, $mark)
}

Write-Host ""
Write-Host "UEFI db certificates:"
Write-CheckLine "Microsoft Windows Production PCA 2011" $hasWin2011
Write-CheckLine "Windows UEFI CA 2023"                  $hasWin2023
Write-CheckLine "Microsoft Corporation UEFI CA 2011"    $has3rd2011
Write-CheckLine "Microsoft UEFI CA 2023"                $has3rd2023
Write-CheckLine "OMB CA ($ExpectedSha256)"              $hasOMB
Write-Host ""
Write-Host "Expected OMB Subject : $ExpectedSubject"
Write-Host "Expected Owner GUID  : $ExpectedGuid"
Write-Host ""

if ($hasOMB) {
    Write-Host "OK: OMB Secure Boot certificate is installed in UEFI db."
    exit 0
} else {
    Write-Warning "OMB Secure Boot certificate was NOT found in UEFI db."
    Write-Host "Append omb-secureboot.cer (or omb-secureboot.esl) to UEFI db in BIOS Custom Mode (use Append, never Replace)."
    exit 10
}
`, sha, subj, guid)
}

func renderSecureBootKitReadme(cert SecureBootCert) string {
	return fmt.Sprintf(`oh my boot_ (OMB) — Custom Secure Boot Certificate Kit
======================================================

Subject    : %s
Issuer     : %s
SHA-256    : %s
Owner GUID : %s

Files included:
  - omb-secureboot.cer       : X.509 DER certificate (for Dell / Lenovo / HP BIOS "Append from File")
  - omb-secureboot.esl       : UEFI EFI_SIGNATURE_LIST (for KeyTool / efi-updatevar / mokutil)
  - omb-secureboot.pem       : X.509 PEM certificate (for inspection / PKI tooling)
  - Check-OMB-SecureBoot.ps1 : Windows PowerShell verification and backup script

Important safety notes:
  1. Always APPEND to UEFI 'db' — NEVER replace 'db' (replacing removes Windows UEFI CA keys).
  2. Before modifying UEFI keys, run as Administrator:
       powershell -ExecutionPolicy Bypass -File .\Check-OMB-SecureBoot.ps1 -Backup
     This saves PK/KEK/db/dbx and checks BitLocker status. Ensure you have your BitLocker recovery key.

BIOS enrollment quick reference:
  - Dell (Latitude / Precision):
      BIOS -> Secure Boot -> Expert Key Management -> Custom Mode: On -> db -> Append from File -> omb-secureboot.cer
  - Lenovo (ThinkPad / ThinkCentre):
      BIOS (F1) -> Security -> Secure Boot -> Key Management -> Authorized Signature Database (DB) -> Enroll DB -> omb-secureboot.cer
      (Custom Mode is not required beforehand on ThinkPad; on macOS-prepared sticks pick omb-secureboot.cer, not ._omb-secureboot.cer.
       In the "GUID Setting" (SignatureOwner GUID) dialog simply press Enter with the empty field, or enter the Owner GUID above —
       it is only a local NVRAM owner label and does not affect signature verification, OMB boot delivery, or security.
       Do not run "Restore Factory Keys" afterward; press F10 to save and F12 to boot over PXE.)
  - HP (EliteBook / ProBook):
      BIOS -> Advanced -> Secure Boot Configuration -> Import Custom Secure Boot keys / Append db -> omb-secureboot.cer
  - ASUS / MSI / other UEFI:
      Security / Boot -> Secure Boot -> Key Management -> Custom -> Authorized Signatures (db) -> Append -> omb-secureboot.cer

USB stick preparation (FAT32, MBR or GPT):
  Format the USB stick as FAT32 (UEFI Setup reads FAT32) and extract all files to its root:
  - Windows: Explorer -> Format -> FAT32 (or diskpart: clean -> convert gpt/mbr -> create partition primary size=1024 -> format fs=fat32 quick)
  - macOS:   Disk Utility -> Erase -> MS-DOS (FAT), GUID/MBR (or: diskutil eraseDisk FAT32 OMBUSB MBRFormat /dev/diskN)
  - Linux:   mkfs.vfat -F 32 -n OMBUSB /dev/sdX1 and unpack to the root of the mounted volume.

Verification:
  Run as Administrator:
    powershell -ExecutionPolicy Bypass -File .\Check-OMB-SecureBoot.ps1
  Exit codes: 0 = OMB certificate present in db; 10 = not installed yet; 1 = error.
`, cert.Subject, cert.Issuer, cert.CertSHA256, cert.OwnerGUID)
}
