<p align="right">
  <strong>Русский</strong> · <a href="README.en.md">English</a>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/hero-ru-dark.svg">
    <img src="docs/images/readme/hero-ru-light.svg" width="100%" alt="oh my boot_ — сервер сетевой загрузки и развёртывания ОС из единого веб-пульта">
  </picture>
</p>

<p align="center">
  <a href="https://github.com/f0nwa/oh-my-boot_/actions/workflows/ci.yml"><img src="https://github.com/f0nwa/oh-my-boot_/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://github.com/f0nwa/oh-my-boot_/releases"><img src="https://img.shields.io/github/v/release/f0nwa/oh-my-boot_?logo=github&color=F2A93B" alt="Release"></a>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/f0nwa/oh-my-boot_?logo=go&logoColor=white" alt="Go version"></a>
  <a href="docs/installation.md"><img src="https://img.shields.io/badge/platform-Ubuntu%2024.04%20%7C%2026.04-E95420?logo=ubuntu&logoColor=white" alt="Ubuntu 24.04 / 26.04"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MITNC--1.1-2F81F7" alt="MITNC-1.1 License"></a>
  <a href="https://boosty.to/fonwa"><img src="https://img.shields.io/badge/Boosty-Поддержать-F15F2C?logo=boosty&logoColor=white" alt="Поддержать проект на Boosty"></a>
</p>

**oh my boot_ (OMB)** — сервер сетевой загрузки (PXE) на Linux с веб-пультом по HTTPS. Отдаёт единое загрузочное меню для Legacy BIOS и UEFI (включая UEFI Secure Boot через подписанный `shim` + iPXE) и управляет развёртыванием Windows, Linux, WinPE и диагностики памяти — как в обычной сети, так и в полностью изолированном контуре.

---

## Веб-пульт и загрузочное меню

Веб-панель управления (`omb-control`, HTTPS `:443` по умолчанию) построена в приборном стиле «Пульт» со светлой и тёмной темой, русским и английским интерфейсом и встроенной базой знаний (`/wiki`):

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/panel-ru-dark.svg">
    <img src="docs/images/readme/panel-ru-light.svg" width="100%" alt="Веб-панель управления oh my boot_: полоса черновика меню, статусы служб и экран «Активность» с 7 этапами PXE-загрузки">
  </picture>
</p>

Реальный экран загрузочного меню iPXE на тестовой виртуальной машине:

<p align="center">
  <img src="docs/brand/stage-3/1-text-title.png" width="560" alt="Загрузочное меню oh my boot_ в iPXE на тестовой ВМ">
</p>

---

## Возможности

### Сетевая загрузка и Secure Boot
- **Единое меню с черновиком и откатом:** общие пункты и папки для Legacy BIOS и UEFI; правки живут в черновике до публикации, прошлые версии восстанавливаются в один клик.
- **UEFI Secure Boot:** подписанная цепочка `shim 16.1 → iPXE` (Microsoft UEFI CA 2011 и 2023) и собственный сертификат Secure Boot OMB с мультиподписью (`/certificates`, `omb sb-sign`). [Подробнее о Secure Boot](docs/secure-boot.md)
- **Гибкая сеть и драйверы UEFI:** Full DHCP и Proxy DHCP, выбор `ipxe.efi` или `snponly.efi` глобально, по машине и по префиксу MAC (включая режим общих USB-адаптеров) без перезапуска DHCP.

### Развёртывание Windows, Linux и сервисных сред
- **Windows x64 и драйверы по SMBIOS:** автоматическая сборка WinPE, независимая подмена `boot.wim` и `install.wim` / `.esd`, визуальный конструктор `autounattend.xml` (CodeMirror 6), пакеты драйверов WinPE и автоматическая установка драйверов целевой ОС по модели машины, сравнение и дедупликация папок `.inf` бок о бок.
- **Ubuntu Autoinstall:** конструктор сценариев и загрузка готового `user-data` с ручной разметкой, очисткой или выбором диска по серийному номеру.
- **Единый Linux-конвейер (4 семейства по HTTP без копирования ISO):**
  - **Debian 12 / 13** (`mini.iso` + локальный HTTP-репозиторий из `DVD-1`/`netinst` или зеркало, редактор Preseed);
  - **RHEL-семейство** — Rocky Linux, AlmaLinux, Fedora, CentOS Stream (один ISO + редактор Kickstart);
  - **Российские дистрибутивы** — РЕД ОС (Kickstart), Astra Linux 1.7 / 1.8 (Preseed) и ALT Linux (Alterator);
  - **Сервисные Live Linux** — SystemRescue, Clonezilla Live, GParted Live и Debian Live с контекстными флагами загрузки.
- **WinPE и диагностика памяти:** сервисный Strelec (`SSTR`), режим собственного WinPE без подмены `winpeshl.ini` и официальные 64-битные образы **Memtest86+** (BIOS + UEFI с автоподписью `memtest64.efi`).

### Библиотека образов, ПО и скриптов
- **Каталог ISO и хранилища:** локальный диск, SMB и NFS; загрузка из браузера, приём по SMB и SFTP, инспекция версий, фоновое сканирование, перенос образов между хранилищами и детальный учёт занятого места.
- **Пост-скрипты и наборы ПО:** переиспользуемые пост-скрипты (`/scripts`) с синхронизацией в файлы ответов, централизованный репозиторий ПО (`/software`, контексты `system` и `user`) и **Наборы ПО** с единой очередью и автоматической доставкой в Windows, Ubuntu и Linux.

### Учёт машин, телеметрия и интеграции
- **Живой экран «Активность» и Центр операций:** 7-этапная цепочка PXE-загрузки, сквозной трекинг фоновых задач, аппаратная идентификация машин (`SMBIOS UUID → serial → MAC`), журналы HTTP / DHCP / TFTP и экспорт CSV.
- **Инвентаризация `OMBReport`:** автоматический сбор CPU, RAM, S.M.A.R.T., GPU, BIOS, Secure Boot/TPM и аккумулятора (включая `S/N`) в Windows и Linux, маркер «Требует внимания» и постоянная вкладка **«Изменения оборудования»** в карточке машины.
- **Почта и исходящий API устройств:** почтовый коннектор **Exchange EWS / SMTP** (уведомления по отчётам, инцидентам, дайджесты и ручная отправка) и **API-коннектор `omb.device.v1`** с подписью `HMAC-SHA256`, очередью `outbox` и синхронизацией по расписанию. [Контракт `omb.device.v1`](docs/device-api.md)

### Безопасность и эксплуатация
- **Доступ и роли:** HTTPS, роли `admin` / `operator` / `observer`, локальные учётные записи с политикой паролей и 2FA (TOTP + доверенные браузеры), вход через Active Directory / LDAP и Keycloak (OIDC).
- **Встроенная база знаний и закрытый контур:** двуязычная Wiki (`/wiki`) с глобальным поиском `⌘K`, офлайн-установка, подписанные `.deb`-обновления и откат без доступа в интернет.

---

## Как это работает

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/pipeline-ru-dark.svg">
    <img src="docs/images/readme/pipeline-ru-light.svg" width="100%" alt="Конвейер сетевой загрузки oh my boot_: DHCP/Proxy, TFTP + Secure Boot, меню iPXE и развёртывание ОС">
  </picture>
</p>

Устройство служб `systemd`, Unix-сокетов, трёх баз PostgreSQL и карты каталогов сервера — в [документации по архитектуре](docs/architecture.md).

---

## Быстрая установка

Полное пошаговое руководство по установке, правилам `ufw` и мастеру `omb-setup` — в [docs/installation.md](docs/installation.md).

### 1. Онлайн-установка одной командой *(рекомендуется)*

Скачивает `.deb`, проверяет `SHA256SUMS`, ставит зависимости и запускает мастер `omb-setup`:

```sh
curl -fsSL https://raw.githubusercontent.com/f0nwa/oh-my-boot_/main/scripts/install.sh | sudo bash
```

### 2. Ручная установка из `.deb`

```sh
sudo apt update
sudo apt install ./omb_<версия>_amd64.deb
sudo omb-setup
```

### 3. Офлайн-установка (air-gapped)

Скачайте готовый офлайн-архив для чистой Ubuntu 24.04 или 26.04 LTS, перенесите на сервер и запустите установщик. [Пошаговая инструкция](docs/installation.md#способ-3-офлайн-установка-из-готового-архива) · [Офлайн-обновления и откат](docs/offline-release.md)

### 4. Готовая ВМ для Proxmox VE / ESXi (`.qcow2.xz` и `.ova`)

Каждый релиз включает преднастроенный образ Ubuntu 24.04 LTS с `omb`, PostgreSQL, Samba, `dnsmasq`, `wimtools`, `qemu-guest-agent` и Cloud-Init. Развёртывание на ноде Proxmox одной командой:

```sh
curl -fsSL https://raw.githubusercontent.com/f0nwa/oh-my-boot_/main/scripts/proxmox-create-vm.sh | bash -s -- \
  --vmid 200 --storage local-lvm --bridge vmbr0 --pxe-bridge vmbr1
```

*(Для офлайн-ноды передайте `--image omb_<версия>_ubuntu24.04_amd64.qcow2.xz` или импортируйте `.ova`. Консольный вход по умолчанию: `omb` / `omb` со сменой пароля, затем `sudo omb-setup`.)*

### Первый вход и консольная утилита `omb`

После завершения `omb-setup` откройте `https://<server-ip>` (или выбранный порт) и войдите как `admin`. Для обслуживания сервера доступна утилита `omb`:

```sh
sudo omb status                              # версия, канал, статус 7 служб и UFW
sudo omb channel [stable|dev]                # просмотр и переключение канала обновлений
sudo omb update                              # онлайн-обновление с бэкапом БД и проверкой SHA-256
sudo omb update --deb ./omb_<ver>_amd64.deb  # обновление из локального .deb (+ SHA256SUMS рядом)
sudo omb reset-password [user]               # сброс пароля локальной учётной записи
sudo omb reset-2fa [user]                    # сброс 2FA (TOTP) пользователя
sudo omb relocate-data [/data/omb]           # перенос тяжёлых данных на другой диск
sudo omb samba-reload                        # пересборка smb.conf с /etc/samba/omb-custom.d/*.conf
sudo omb sb-sign <file.efi> [-o out.efi]     # подпись EFI-файла сертификатом Secure Boot OMB
sudo omb uninstall [--dry-run]               # полное аккуратное удаление OMB
```

---

## Требования и порты

| Параметр | Минимум *(внешний NAS для ISO)* | Рекомендуется *(локальные ISO / несколько клиентов)* |
| --- | --- | --- |
| **ОС и архитектура** | Ubuntu 26.04 LTS или 24.04 LTS (`amd64`) | Ubuntu 26.04 LTS (`amd64`) |
| **CPU** | 2 vCPU (`x86_64`) | 4+ vCPU *(быстрее сборка `boot.wim` с драйверами)* |
| **RAM** | 2 ГБ | 4–8 ГБ *(PostgreSQL + кэш образов)* |
| **Диск** | 20 ГБ *(ОС, БД, профили WinPE)* | 60–100+ ГБ SSD *(под локальные ISO и артефакты)* |
| **Сеть** | 1 × 1 Гбит/с, статический IPv4 *(Proxy DHCP)* | 2 × 1 Гбит/с+ *(раздельные Management и PXE)* |

> **Память PXE-клиентов:** для WinPE и установки Windows достаточно 2–4 ГБ ОЗУ; для Ubuntu Desktop PXE (`casper` загружает образ целиком в ОЗУ) требуется 8–16 ГБ.

| Сегмент | Основные порты | Назначение |
| --- | --- | --- |
| **Management** | `TCP 443` *(настраивается)*, `TCP 2022` *(SFTP)*, `TCP 445` *(SMB)* | Веб-пульт `omb-control` и опциональный локальный файловый сервер |
| **PXE** | `UDP 67`, `UDP 4011`, `UDP 69`, `TCP 8080`, `TCP 445` | DHCP / Proxy DHCP (`omb-dnsmasq`), TFTP, HTTP-меню (`omb-boot`), Samba `[ombwinpe]` |

Полная таблица портов (NAS, AD, Keycloak, EWS/SMTP, API `omb.device.v1`) и готовые правила `ufw` — в [разделе портов и файрвола](docs/installation.md#сетевые-порты-и-файрвол).

---

## Документация

Пошаговые инструкции встроены прямо в веб-панель (**Wiki**, `/wiki`) и доступны в репозитории: [Wiki RU](internal/control/wiki/ru) · [Wiki EN](internal/control/wiki/en).

| Раздел | Русский | English |
| --- | --- | --- |
| **Установка сервера, порты, `omb-setup` и CLI `omb`** | [docs/installation.md](docs/installation.md) | [docs/en/installation.md](docs/en/installation.md) |
| **Веб-панель, меню, загрузки, роли, 2FA, AD / OIDC, почта и API** | [docs/control-installation.md](docs/control-installation.md) | [docs/en/control-installation.md](docs/en/control-installation.md) |
| **Каталог ISO, хранилища (Local / SMB / NFS) и профили Windows** | [docs/images-installation.md](docs/images-installation.md) | [docs/en/images-installation.md](docs/en/images-installation.md) |
| **Редактор файлов ответов (`autounattend.xml`)** | [docs/answer-editor.md](docs/answer-editor.md) | [docs/en/answer-editor.md](docs/en/answer-editor.md) |
| **Архитектура, службы, базы данных и конвейер загрузки** | [docs/architecture.md](docs/architecture.md) | [docs/en/architecture.md](docs/en/architecture.md) |
| **Кодовая база: пакеты Go, файлы ответов и инъекции** | [docs/codebase.md](docs/codebase.md) | [docs/en/codebase.md](docs/en/codebase.md) |
| **Исходящий API-коннектор устройств (`omb.device.v1`)** | [docs/device-api.md](docs/device-api.md) | [docs/en/device-api.md](docs/en/device-api.md) |
| **UEFI Secure Boot: цепочка подписей и диагностика** | [docs/secure-boot.md](docs/secure-boot.md) | [docs/en/secure-boot.md](docs/en/secure-boot.md) |
| **Маршруты сетевой загрузки (схемы)** | [docs/secure-boot-boot-paths.md](docs/secure-boot-boot-paths.md) | — |
| **Единый Linux-конвейер (Debian, Live, RHEL, РЕД ОС / Astra / ALT)** | [docs/linux-pxe.md](docs/linux-pxe.md) | [docs/en/linux-pxe.md](docs/en/linux-pxe.md) |
| **Сценарий Ubuntu Desktop PXE** | [docs/ubuntu-desktop-pxe.md](docs/ubuntu-desktop-pxe.md) | [docs/en/ubuntu-desktop-pxe.md](docs/en/ubuntu-desktop-pxe.md) |
| **Сценарий Windows 10 WinPE** | [docs/windows-winpe-pxe.md](docs/windows-winpe-pxe.md) | [docs/en/windows-winpe-pxe.md](docs/en/windows-winpe-pxe.md) |
| **Сценарий Windows 11 WinPE** | [docs/windows11-winpe-pxe.md](docs/windows11-winpe-pxe.md) | [docs/en/windows11-winpe-pxe.md](docs/en/windows11-winpe-pxe.md) |
| **Офлайн-выпуски `.deb`, обновления и откат** | [docs/offline-release.md](docs/offline-release.md) | [docs/en/offline-release.md](docs/en/offline-release.md) |
| **Комплект для первичной офлайн-установки** | [docs/offline-installation.md](docs/offline-installation.md) | [docs/en/offline-installation.md](docs/en/offline-installation.md) |
| **Зависимости и сторонние компоненты** | [docs/dependencies.md](docs/dependencies.md) | [docs/en/dependencies.md](docs/en/dependencies.md) |
| **Брендбук: знак, логотипы и правила использования** | [docs/brand/README.md](docs/brand/README.md) | — |

---

## Что проверено

- **Сервер и обновления:** на чистых ВМ Ubuntu 24.04 / 26.04 LTS проверены онлайн-установка (`install.sh` + `omb-setup`), полностью офлайн-установка (`offline-deploy.sh install`), кумулятивные миграции БД, переключение каналов (`stable` / `dev`) и откат (`rollback`).
- **Сетевая загрузка ВМ:** подтверждены Ubuntu Desktop в Legacy BIOS и UEFI (с Secure Boot и без), полная автоматическая установка Windows 10 и Windows 11 с `autounattend.xml` и драйверами VirtIO, переключение драйверов UEFI (`snponly.efi` / `ipxe.efi`) и самоудаление задачи отчёта `OMBReport`.
- **На заметку:** повторный регресс на физических ноутбуках (включая специфику Secure Boot на железе Dell, Lenovo и HP) продолжается.

---

## Разработка и проверка

```sh
go test ./...
go vet ./...
./scripts/validate-ubuntu-autoinstall.sh testdata/autoinstall/interactive-user-data testdata/autoinstall/serial-user-data
scripts/fetch-ipxe_test.sh
```

---

## Поддержка и лицензия

Если `oh my boot_` экономит вам время и помогает в работе, поддержать развитие проекта можно на [Boosty](https://boosty.to/fonwa).

Исходный код распространяется под лицензией [MITNC-1.1](LICENSE) (MIT + No Capture, source-available). Правила использования знака `oh my boot_` — в [docs/brand/README.md](docs/brand/README.md).
