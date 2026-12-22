package control

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"omb/internal/agent"
	"omb/internal/secureboot"
)

const (
	maxLinuxCmdlineBytes   = 512
	maxLinuxMirrorURLBytes = 256
	maxLinuxAnswerBytes    = 256 << 10 // 256 KiB
)

// LinuxSourceRecord mirrors one row in linux_sources.
type LinuxSourceRecord struct {
	ID            int64
	BootProfileID int64
	StorageID     int64
	Path          string
	ISOSha256     string
	Family        string
	Distro        string
	Version       string
	Codename      string
	Arch          string
	Edition       string
	State         string
	Error         string
	Meta          agent.LinuxSourceMeta
}

// LinuxAnswerRecord mirrors one row in linux_answers.
type LinuxAnswerRecord struct {
	ID            int64
	Format        string
	Title         string
	Description   string
	Content       string
	SHA256        string
	WipesDisk     bool
	CreatedBy     *int64
	UpdatedBy     *int64
	Author        string
	UpdatedByName string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// LinuxPreseedTemplate is a built-in starter template offered in the Preseed editor.
type LinuxPreseedTemplate struct {
	ID          string
	TitleRU     string
	TitleEN     string
	SummaryRU   string
	SummaryEN   string
	WipesDisk   bool
	Content     string
}

// ValidateLinuxCmdline normalizes and validates optional iPXE kernel arguments
// passed to a Linux installer kernel. Rejects non-ASCII and iPXE metacharacters.
func ValidateLinuxCmdline(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	prevSpace := false
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		if ch == ' ' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		prevSpace = false
		if ch < 0x21 || ch > 0x7e {
			return "", fmt.Errorf("Параметры ядра Linux должны содержать только ASCII-символы")
		}
		switch ch {
		case '$', ';', '&', '|', '`', '"', '\'', '\\', '<', '>', '(', ')', '{', '}':
			return "", fmt.Errorf("Недопустимый символ %q в параметрах ядра Linux", string(ch))
		}
		b.WriteByte(ch)
	}
	out := b.String()
	if len(out) > maxLinuxCmdlineBytes {
		return "", fmt.Errorf("Параметры ядра Linux не должны превышать %d символов", maxLinuxCmdlineBytes)
	}
	return out, nil
}

// ValidateLinuxMirrorURL validates a mirror address in host[:port][/path] form
// (without http:// or https:// scheme, whitespace, or control characters).
func ValidateLinuxMirrorURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if len(s) > maxLinuxMirrorURLBytes {
		return "", fmt.Errorf("Адрес зеркала не должен превышать %d символов", maxLinuxMirrorURLBytes)
	}
	if strings.Contains(s, "://") {
		return "", fmt.Errorf("Укажите адрес зеркала без схемы http:// или https:// (например, deb.debian.org/debian)")
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch <= 0x20 || ch >= 0x7f {
			return "", fmt.Errorf("Адрес зеркала содержит недопустимые символы")
		}
		switch ch {
		case '$', ';', '&', '|', '`', '"', '\'', '\\', '<', '>', '(', ')', '{', '}':
			return "", fmt.Errorf("Недопустимый символ %q в адресе зеркала", string(ch))
		}
	}
	hostPart := s
	if idx := strings.IndexByte(s, '/'); idx >= 0 {
		hostPart = s[:idx]
	}
	if hostPart == "" || strings.HasPrefix(hostPart, ".") || strings.HasSuffix(hostPart, ".") {
		return "", fmt.Errorf("Некорректное имя хоста зеркала")
	}
	return s, nil
}

// DetectPreseedWipesDisk reports whether a Debian Preseed script automatically
// partitions and overwrites the target disk without interactive confirmation.
func DetectPreseedWipesDisk(content string) bool {
	hasAutoMethod := false
	hasConfirm := false
	for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) < 4 {
			continue
		}
		key := fields[1]
		val := strings.ToLower(fields[3])
		if key == "partman-auto/method" && val != "" {
			hasAutoMethod = true
		}
		if (key == "partman/confirm_nooverwrite" || key == "partman/confirm") && val == "true" {
			hasConfirm = true
		}
	}
	return hasAutoMethod && hasConfirm
}

func sha256HexString(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// PrepareLinuxShimForPublish signs raw bootx64.efi with the active OMB UEFI CA
// using SignPEAppend (keeping original upstream signatures intact).
func PrepareLinuxShimForPublish(rawShim []byte, cert *SecureBootCert, box *SecretBox) ([]byte, bool, error) {
	if len(rawShim) < 1024 {
		return nil, false, fmt.Errorf("invalid linux shim binary")
	}
	if cert != nil && len(cert.CertDER) > 0 && len(cert.KeyEnc) > 0 {
		if box == nil {
			return nil, false, fmt.Errorf("Secure Boot key store is unavailable")
		}
		keyPKCS8, err := box.Decrypt(secureBootSecretProvider, cert.KeyEnc)
		if err != nil {
			return nil, false, fmt.Errorf("decrypt Secure Boot key: %w", err)
		}
		signed, err := secureboot.SignPEAppend(rawShim, cert.CertDER, keyPKCS8)
		if err != nil {
			return nil, false, fmt.Errorf("sign linux bootx64.efi: %w", err)
		}
		return signed, true, nil
	}
	return append([]byte(nil), rawShim...), false, nil
}

func IsLinuxLiveFamily(family string) bool {
	switch family {
	case "live_sysrescue", "live_clonezilla", "live_gparted", "live_debian":
		return true
	default:
		return false
	}
}

func IsLinuxRHELFamily(family string) bool {
	return family == "rhel_anaconda"
}

func IsLinuxAstraFamily(family string) bool {
	return family == "astra_installer"
}

func IsLinuxALTFamily(family string) bool {
	return family == "alt_propagator"
}

func IsLinuxSelfHostedRepoFamily(family string) bool {
	return family == "rhel_anaconda" || family == "astra_installer" || family == "alt_propagator"
}

func IsLinuxBootableFamily(family string) bool {
	return family == "debian_netboot" || IsLinuxLiveFamily(family) || IsLinuxSelfHostedRepoFamily(family)
}

func IsSupportedLinuxFamily(family string) bool {
	return family == "debian_netboot" || family == "debian_repo" || IsLinuxLiveFamily(family) || IsLinuxSelfHostedRepoFamily(family)
}

func linuxSourceDisplayTitle(distro, version, codename, edition string) string {
	name := "Linux"
	switch strings.ToLower(distro) {
	case "debian":
		name = "Debian"
	case "sysrescue":
		name = "SystemRescue"
	case "clonezilla":
		name = "Clonezilla Live"
	case "gparted":
		name = "GParted Live"
	case "rocky":
		name = "Rocky Linux"
	case "almalinux":
		name = "AlmaLinux"
	case "fedora":
		name = "Fedora"
	case "centos":
		name = "CentOS Stream"
	case "rhel":
		name = "RHEL"
	case "redos":
		name = "РЕД ОС"
	case "astra":
		name = "Astra Linux"
	case "alt":
		name = "ALT Linux"
	}
	if version != "" {
		name += " " + version
	}
	if codename != "" {
		name += " (" + codename + ")"
	}
	switch edition {
	case "mini":
		return name + " netboot"
	case "dvd":
		return name + " DVD"
	case "minimal":
		return name + " Minimal"
	case "boot":
		return name + " Boot"
	case "netinst":
		return name + " netinst"
	case "live":
		if strings.EqualFold(distro, "debian") {
			return name + " Live"
		}
		return name
	default:
		return name
	}
}

// DetectAlteratorWipesDisk reports whether an ALT Linux Alterator autoinstall.scm
// automatically clears disks or applies a destructive partitioning profile.
func DetectAlteratorWipesDisk(content string) bool {
	lower := strings.ToLower(content)
	return strings.Contains(lower, "clearall") ||
		(strings.Contains(lower, "/evms/control") && strings.Contains(lower, "clear")) ||
		strings.Contains(lower, "vm-profile")
}

// LinuxAlteratorTemplates returns 2 starter autoinstall.scm templates for ALT Linux.
func LinuxAlteratorTemplates() []LinuxPreseedTemplate {
	return []LinuxPreseedTemplate{
		{
			ID:        "alt-server-auto",
			TitleRU:   "ALT Linux Сервер — автоматическая установка",
			TitleEN:   "ALT Linux Server — automated installation",
			SummaryRU: "Авторазметка диска (стирает диск), локаль ru_RU, DHCP, базовый сервер.",
			SummaryEN: "Automatic disk partitioning (wipes disk), ru_RU locale, DHCP, base server.",
			WipesDisk: true,
			Content: `;; ALT Linux Server Alterator autoinstall.scm
;; WARNING: clearall wipes the target disk! Replace passwords before use.

("/sysconfig-base/language" action "write" lang ("ru_RU"))
("/sysconfig-base/kbd" action "write" layout "ctrl_shift_toggle")
("/datetime-installer" action "write" commit #t name "RU" zone "Europe/Moscow" utc #t)
("/evms/control" action "write" control open installer #t)
("/evms/control" action "write" control update)
("/evms/profiles/server" action apply commit #t clearall #t exclude ())
("/evms/control" action "write" control commit)
("/evms/control" action "write" control close)
("/pkg-init" action "write")
("/pkg-install" action "write" lists "" auto #t)
("/preinstall" action "write")
("/grub" action "write" device "/dev/sda" passwd #f passwd_1 "" passwd_2 "")
("/net-eth" action "write" reset #t)
("/net-eth" action "write" name "eth0" configuration "dhcp" default "" search "" dns "" computer_name "alt-server")
("/net-eth" action "write" commit #t)
("/root/change_password" language ("ru_RU") passwd_2 "ChangeMe123!" passwd_1 "ChangeMe123!")
("/users/create_account" new_name "admin" gecos "Administrator" allow_su #t auto #f passwd_1 "ChangeMe123!" passwd_2 "ChangeMe123!")
`,
		},
		{
			ID:        "alt-workstation-auto",
			TitleRU:   "ALT Linux Рабочая станция — автоматическая установка",
			TitleEN:   "ALT Linux Workstation — automated installation",
			SummaryRU: "Авторазметка диска (стирает диск), рабочая станция с графикой, DHCP.",
			SummaryEN: "Automatic disk partitioning (wipes disk), graphical workstation, DHCP.",
			WipesDisk: true,
			Content: `;; ALT Linux Workstation Alterator autoinstall.scm
;; WARNING: clearall wipes the target disk! Replace passwords before use.

("/sysconfig-base/language" action "write" lang ("ru_RU"))
("/sysconfig-base/kbd" action "write" layout "ctrl_shift_toggle")
("/datetime-installer" action "write" commit #t name "RU" zone "Europe/Moscow" utc #t)
("/evms/control" action "write" control open installer #t)
("/evms/control" action "write" control update)
("/evms/profiles/workstation" action apply commit #t clearall #t exclude ())
("/evms/control" action "write" control commit)
("/evms/control" action "write" control close)
("/pkg-init" action "write")
("/pkg-install" action "write" lists "" auto #t)
("/preinstall" action "write")
("/grub" action "write" device "/dev/sda" passwd #f passwd_1 "" passwd_2 "")
("/net-eth" action "write" reset #t)
("/net-eth" action "write" name "eth0" configuration "dhcp" default "" search "" dns "" computer_name "alt-ws")
("/net-eth" action "write" commit #t)
("/root/change_password" language ("ru_RU") passwd_2 "ChangeMe123!" passwd_1 "ChangeMe123!")
("/users/create_account" new_name "user" gecos "User" allow_su #t auto #f passwd_1 "ChangeMe123!" passwd_2 "ChangeMe123!")
`,
		},
	}
}

// DetectKickstartWipesDisk reports whether a Kickstart script automatically wipes partitions or disks.
func DetectKickstartWipesDisk(content string) bool {
	for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "zerombr") {
			return true
		}
		if strings.HasPrefix(lower, "clearpart") && (strings.Contains(lower, "--all") || strings.Contains(lower, "--linux")) {
			return true
		}
	}
	return false
}

// LinuxKickstartTemplates returns 3 starter Kickstart templates for Rocky/AlmaLinux/Fedora/CentOS Stream.
func LinuxKickstartTemplates() []LinuxPreseedTemplate {
	return []LinuxPreseedTemplate{
		{
			ID:        "rhel-minimal-ssh",
			TitleRU:   "Rocky / AlmaLinux — минимальный сервер с OpenSSH",
			TitleEN:   "Rocky / AlmaLinux — minimal server with OpenSSH",
			SummaryRU: "Авторазметка диска (стирает диск), минимальное окружение, пользователь admin, OpenSSH.",
			SummaryEN: "Automatic disk partitioning (wipes disk), minimal environment, admin user, OpenSSH.",
			WipesDisk: true,
			Content: `# Rocky Linux / AlmaLinux / CentOS Stream Kickstart - minimal server
# WARNING: clearpart --all wipes the disk! Replace passwords before use.

text
lang en_US.UTF-8
keyboard --vckeymap=us --xlayouts='us'
timezone UTC --utc
network --bootproto=dhcp --device=link --activate --onboot=on
firewall --enabled --service=ssh
selinux --enforcing

# Accounts (replace plaintext password with --iscrypted hash for production)
rootpw --lock
user --name=admin --groups=wheel --plaintext --password=ChangeMe123!

# Automatic partitioning (wipes all partitions)
zerombr
clearpart --all --initlabel
autopart --type=lvm

%packages
@^minimal-environment
openssh-server
curl
python3
dmidecode
%end

reboot --eject
`,
		},
		{
			ID:        "rhel-server-gui",
			TitleRU:   "Rocky / AlmaLinux / Fedora — сервер с графикой (GUI)",
			TitleEN:   "Rocky / AlmaLinux / Fedora — server with GUI",
			SummaryRU: "Авторазметка диска (стирает диск), графическое окружение, OpenSSH.",
			SummaryEN: "Automatic disk partitioning (wipes disk), graphical desktop environment, OpenSSH.",
			WipesDisk: true,
			Content: `# Rocky Linux / AlmaLinux / Fedora Kickstart - Server with GUI
# WARNING: clearpart --all wipes the disk! Replace passwords before use.

graphical
lang ru_RU.UTF-8
keyboard --vckeymap=us --xlayouts='us'
timezone Europe/Moscow --utc
network --bootproto=dhcp --device=link --activate --onboot=on
firewall --enabled --service=ssh
selinux --enforcing

rootpw --lock
user --name=user --groups=wheel --plaintext --password=ChangeMe123!

zerombr
clearpart --all --initlabel
autopart --type=lvm

%packages
@^graphical-server-environment
openssh-server
curl
python3
dmidecode
%end

reboot --eject
`,
		},
		{
			ID:        "rhel-manual-part",
			TitleRU:   "RHEL-семейство — базовая автоматизация (ручная разметка диска)",
			TitleEN:   "RHEL-family — basic automation (manual disk partitioning)",
			SummaryRU: "Автоматизирует язык, сеть и пакеты, но останавливается на ручном выборе диска.",
			SummaryEN: "Automates locale, network, and packages while pausing for manual disk partitioning.",
			WipesDisk: false,
			Content: `# RHEL / Rocky / AlmaLinux / Fedora Kickstart - manual disk partitioning

graphical
lang en_US.UTF-8
keyboard --vckeymap=us --xlayouts='us'
timezone UTC --utc
network --bootproto=dhcp --device=link --activate --onboot=on
firewall --enabled --service=ssh
selinux --enforcing

rootpw --lock
user --name=admin --groups=wheel --plaintext --password=ChangeMe123!

# Disk partitioning is performed interactively in Anaconda

%packages
@^minimal-environment
openssh-server
curl
python3
dmidecode
%end

reboot --eject
`,
		},
	}
}

// LinuxPreseedTemplates returns the 3 starter Preseed templates for Debian 12/13.
func LinuxPreseedTemplates() []LinuxPreseedTemplate {
	return []LinuxPreseedTemplate{
		{
			ID:        "debian-minimal-ssh",
			TitleRU:   "Debian — минимальный сервер с OpenSSH",
			TitleEN:   "Debian — minimal server with OpenSSH",
			SummaryRU: "Авторазметка диска (стирает диск), пользователь admin, OpenSSH-сервер, без графики.",
			SummaryEN: "Automatic disk partitioning (wipes disk), admin user, OpenSSH server, headless.",
			WipesDisk: true,
			Content: `# Debian 12/13 Preseed - minimal server with OpenSSH
# WARNING: automatic partitioning wipes the first disk! Replace passwords before use.

d-i debian-installer/locale string en_US.UTF-8
d-i keyboard-configuration/xkb-keymap select us
d-i netcfg/choose_interface select auto
d-i netcfg/get_hostname string debian-host
d-i netcfg/get_domain string example.invalid

# Accounts (replace password or switch to passwd/user-password-crypted)
d-i passwd/root-login boolean false
d-i passwd/user-fullname string Administrator
d-i passwd/username string admin
d-i passwd/user-password password ChangeMe123!
d-i passwd/user-password-again password ChangeMe123!

# Clock
d-i clock-setup/utc boolean true
d-i time/zone string UTC
d-i clock-setup/ntp boolean true

# Automatic disk partitioning (regular)
d-i partman-auto/method string regular
d-i partman-auto/choose_recipe select atomic
d-i partman-partitioning/confirm_write_new_label boolean true
d-i partman/choose_partition select finish
d-i partman/confirm boolean true
d-i partman/confirm_nooverwrite boolean true

# Packages
tasksel tasksel/first multiselect standard, ssh-server
d-i pkgsel/include string curl ca-certificates python3 sudo dmidecode
d-i pkgsel/upgrade select none
popularity-contest popularity-contest/participate boolean false

# GRUB and reboot
d-i grub-installer/only_debian boolean true
d-i grub-installer/with_other_os boolean true
d-i grub-installer/bootdev string default
d-i finish-install/reboot_in_progress note
`,
		},
		{
			ID:        "debian-gnome-desktop",
			TitleRU:   "Debian — рабочая станция GNOME Desktop",
			TitleEN:   "Debian — GNOME Desktop workstation",
			SummaryRU: "Авторазметка диска (стирает диск), GNOME Desktop, OpenSSH, локаль UTF-8.",
			SummaryEN: "Automatic disk partitioning (wipes disk), GNOME Desktop, OpenSSH, UTF-8 locale.",
			WipesDisk: true,
			Content: `# Debian 12/13 Preseed - GNOME Desktop workstation
# WARNING: automatic partitioning wipes the first disk! Replace passwords before use.

d-i debian-installer/locale string ru_RU.UTF-8
d-i keyboard-configuration/xkb-keymap select us
d-i netcfg/choose_interface select auto
d-i netcfg/get_hostname string debian-ws
d-i netcfg/get_domain string example.invalid

d-i passwd/root-login boolean false
d-i passwd/user-fullname string User
d-i passwd/username string user
d-i passwd/user-password password ChangeMe123!
d-i passwd/user-password-again password ChangeMe123!

d-i clock-setup/utc boolean true
d-i time/zone string Europe/Moscow
d-i clock-setup/ntp boolean true

d-i partman-auto/method string regular
d-i partman-auto/choose_recipe select atomic
d-i partman-partitioning/confirm_write_new_label boolean true
d-i partman/choose_partition select finish
d-i partman/confirm boolean true
d-i partman/confirm_nooverwrite boolean true

tasksel tasksel/first multiselect standard, desktop, gnome-desktop, ssh-server
d-i pkgsel/include string curl ca-certificates python3 sudo dmidecode
d-i pkgsel/upgrade select none
popularity-contest popularity-contest/participate boolean false

d-i grub-installer/only_debian boolean true
d-i grub-installer/with_other_os boolean true
d-i grub-installer/bootdev string default
d-i finish-install/reboot_in_progress note
`,
		},
		{
			ID:        "debian-manual-part",
			TitleRU:   "Debian — базовая автоматизация (ручная разметка диска)",
			TitleEN:   "Debian — basic automation (manual disk partitioning)",
			SummaryRU: "Автоматизирует язык, сеть и пакеты, но останавливается на выборе диска вручную.",
			SummaryEN: "Automates locale, network, and packages while pausing for manual disk partitioning.",
			WipesDisk: false,
			Content: `# Debian 12/13 Preseed - basic automation with manual disk partitioning

d-i debian-installer/locale string en_US.UTF-8
d-i keyboard-configuration/xkb-keymap select us
d-i netcfg/choose_interface select auto
d-i netcfg/get_hostname string debian-host
d-i netcfg/get_domain string example.invalid

d-i passwd/root-login boolean false
d-i passwd/user-fullname string Administrator
d-i passwd/username string admin
d-i passwd/user-password password ChangeMe123!
d-i passwd/user-password-again password ChangeMe123!

d-i clock-setup/utc boolean true
d-i time/zone string UTC
d-i clock-setup/ntp boolean true

# Disk partitioning is performed interactively by the operator

tasksel tasksel/first multiselect standard, ssh-server
d-i pkgsel/include string curl ca-certificates python3 sudo dmidecode
d-i pkgsel/upgrade select none
popularity-contest popularity-contest/participate boolean false

d-i grub-installer/only_debian boolean true
d-i grub-installer/bootdev string default
d-i finish-install/reboot_in_progress note
`,
		},
	}
}
