<p align="right">
  <strong>Русский</strong> · <a href="README.en.md">English</a>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/hero-ru-dark.svg">
    <img src="docs/images/readme/hero-ru-light.svg" width="100%" alt="oh my boot_ — сервер сетевой загрузки, развёртывания ОС и обслуживания машин из веб-пульта">
  </picture>
</p>

<p align="center">
  <a href="https://github.com/f0nwa/oh-my-boot_/actions/workflows/ci.yml"><img src="https://github.com/f0nwa/oh-my-boot_/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://github.com/f0nwa/oh-my-boot_/releases"><img src="https://img.shields.io/github/v/release/f0nwa/oh-my-boot_?logo=github&color=F2A93B" alt="Release"></a>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/f0nwa/oh-my-boot_?logo=go&logoColor=white" alt="Go version"></a>
  <a href="docs/installation.md"><img src="https://img.shields.io/badge/platform-Ubuntu%2024.04%20%7C%2026.04-E95420?logo=ubuntu&logoColor=white" alt="Platform Ubuntu 24.04 / 26.04"></a>
  <a href="https://github.com/f0nwa/oh-my-boot_/actions/workflows/ci.yml"><img src="https://img.shields.io/badge/linted-shellcheck-E6B800?logo=gnu-bash&logoColor=white" alt="ShellCheck"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/f0nwa/oh-my-boot_?color=2F81F7" alt="MIT License"></a>
  <a href="https://boosty.to/fonwa"><img src="https://img.shields.io/badge/Boosty-Поддержать-F15F2C?logo=boosty&logoColor=white" alt="Поддержать проект на Boosty"></a>
</p>

**oh my boot_ (OMB)** — сервер сетевой загрузки (PXE) на Linux, который отдаёт загрузочное меню для BIOS и UEFI-машин (включая UEFI Secure Boot через подписанный `shim` + iPXE) и управляет его содержимым из веб-пульта по HTTPS: образами ISO, установщиками Windows, Ubuntu, Debian, RHEL-семейства и российских дистрибутивов (РЕД ОС, Astra Linux, ALT Linux), сервисными WinPE и Live Linux, файлами ответов, драйверами и журналом машин. Работает как в обычных сетях с интернетом, так и в полностью изолированном контуре (air-gapped).

---

## Содержание

- [Интерфейс и загрузочное меню](#интерфейс-и-загрузочное-меню)
- [Возможности](#возможности)
- [Как это работает](#как-это-работает)
- [Установка](#установка)
  - [Требования и порты](#требования-и-порты)
  - [Способы установки](#способы-установки)
  - [Первый вход и консольная утилита `omb`](#первый-вход-и-консольная-утилита-omb)
- [Документация](#документация)
- [Что проверено](#что-проверено)
- [Разработка и проверка](#разработка-и-проверка)
- [Поддержка проекта](#поддержка-проекта)
- [Лицензия](#лицензия)

---

## Интерфейс и загрузочное меню

Веб-панель управления (`omb-control`, HTTPS `:443` по умолчанию, настраивается) построена в приборном стиле «Пульт» со светлой и тёмной темой, русским и английским языком и встроенной базой знаний (`/wiki`):

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/panel-ru-dark.svg">
    <img src="docs/images/readme/panel-ru-light.svg" width="100%" alt="Веб-панель управления oh my boot_ («Пульт»): активные PXE-клиенты, полоса черновика меню и состояние служб">
  </picture>
</p>

Пример реального загрузочного меню iPXE на тестовой виртуальной машине:

<p align="center">
  <img src="docs/brand/stage-3/1-text-title.png" width="560" alt="Загрузочное меню oh my boot_ в iPXE на тестовой ВМ">
</p>

---

## Возможности

- **Загрузочное меню с черновиком и откатом:** единое меню для Legacy BIOS и UEFI, папки, черновик (клиенты не видят изменения до публикации), история версий и восстановление прошлых снимков.
- **Каталог образов и хранилища.** ISO, `boot.wim` и `install.wim` / `.esd` на локальном диске, SMB и NFS. Загрузка с компьютера, приём ISO по SMB и SFTP, инспекция версий ISO, пакетные действия, автоматическое сканирование, перенос образов и учёт места.
- **Установка Windows (x64) и драйверы ОС:** подготовка WinPE при сохранении загрузки, независимая подмена `boot.wim` и `install.wim` / `.esd`, конструктор `autounattend.xml` с полноэкранным редактором CodeMirror 6, пакеты драйверов WinPE и автоматическая установка драйверов целевой ОС Windows по моделям SMBIOS (включая `X:\pe.cmd`), индексация `.inf` (`DriverVer`, `SHA-256`, `Hardware ID`), сравнение и дедупликация папок бок о бок, управление составом `.inf` (загрузка `ZIP | Папка | Файлы` в любую папку, перенос и удаление `.inf`, автоотключение пустых папок) и отображение применённых пакетов в карточке машины.
- **Пост-скрипты, репозиторий и наборы ПО:** общая библиотека переиспользуемых пост-скриптов (`/scripts`) для Windows и Ubuntu с управляемым обновлением в файлах ответов, централизованный репозиторий ПО и файлов (`/software`, контексты `system` и `user` через Active Setup / XDG autostart), **Наборы ПО (`software_bundles`)** с единой очередью и дедупликацией пакетов, а также автоматическая доставка `/software` в дистрибутивах единого Linux-конвейера.
- **Ubuntu Autoinstall:** конструктор сценариев и загрузка готового `user-data` с ручной разметкой, автоматической очисткой или выбором диска по серийному номеру. [Руководство по панели управления](docs/control-installation.md#ubuntu-autoinstall).
- **Единый Linux-конвейер (`linux_iso`):** сетевая установка и запуск по HTTP четырёх семейств Linux без дублирования места на диске (`loop-mount` в `/mnt/omb-linux` + автоподпись `bootx64.efi` активным UEFI CA):
  - **Debian 12/13 (`bookworm`/`trixie`):** `mini.iso` + локальный HTTP-репозиторий из `DVD-1.iso`/`netinst.iso` или внешнее зеркало, редактор **Preseed** с 3 стартовыми шаблонами, историей версий и автоматическим `OMBReport` + `/software` + `local_boot`;
  - **Сервисные Live Linux:** SystemRescue (`archiso_http_srv`), Clonezilla Live, GParted Live и Debian Live (`fetch=` squashfs по HTTP, `IsService = true`, контекстные быстрые флаги `cmdline`);
  - **RHEL-семейство:** Rocky Linux, AlmaLinux, Fedora, CentOS Stream — один ISO (`inst.repo` по HTTP или зеркало), редактор **Kickstart** (`ks.cfg`, 3 шаблона) с автоматическим `%post` (`OMBReport` + `/software` + `local_boot`);
  - **Российские дистрибутивы:** **РЕД ОС** (Anaconda + Kickstart), **Astra Linux 1.7/1.8** (один ISO + Preseed + `OMBReport`/`/software`) и **ALT Linux** (`propagator` HTTP + редактор **Alterator** `autoinstall.scm`, 2 шаблона).
- **Сервисные и кастомные образы WinPE:** сетевая загрузка Strelec (`SSTR`) с драйверами WinPE и режим «Кастомный WinPE (как есть)» для собственных `boot.wim` / WinPE ISO без подмены `winpeshl.ini`.
- **Диагностика памяти Memtest86+ (x64):** поддержка официальных ISO (`mt86plus_*_x86_64.iso` и `mt86plus_*_x86_64.grub.iso`) для Legacy BIOS и UEFI, разовое извлечение гибридного бинарника без постоянного монтирования ISO, опциональные параметры запуска (`cmdline`) и автоматическая подпись `memtest64.efi` активным сертификатом UEFI CA OMB при публикации меню.
- **UEFI Secure Boot и сетевые драйверы:** подписанная цепочка `shim 16.1 → iPXE` (Microsoft UEFI CA 2011 и 2023), собственный сертификат Secure Boot OMB с мультиподписью в «Система → Сертификаты» (`/certificates`, `omb sb-sign`) и выбор драйвера UEFI (`ipxe.efi` или `snponly.efi`) глобально, по машине и по MAC-префиксу без перезапуска DHCP ([подробнее о Secure Boot](docs/secure-boot.md)).
- **Журнал, инвентаризация и учёт машин:** живой экран «Активность» с цепочкой этапов загрузки и сквозной Центр фоновых операций, аппаратная идентификация машин (`SMBIOS UUID → serial → MAC`, `+N MAC`), расширенный отчёт `OMBReport` со сбором оборудования (CPU, RAM/DDR, S.M.A.R.T., GPU, BIOS, батарея включая `S/N`, Secure Boot/TPM), маркер «Требует внимания» с диффом «было → стало», постоянная вкладка **«Изменения оборудования»** в карточке машины (9 категорий включая смену `S/N` аккумулятора в Windows и Linux), режим общих адаптеров / 6-байтных MAC в правилах по префиксам, история HTTP/DHCP/TFTP и системных событий, а также импорт/экспорт CSV.
- **Исходящие интеграции (почта и API устройств):** **Почтовый коннектор (Exchange EWS NTLMv2/Basic + SMTP)** для автоуведомлений по новым `OMBReport`, системным инцидентам, периодическим дайджестам и ручной отправки отчёта из карточки машины, а также **API-коннектор устройств (`omb.device.v1`)** с универсальными заголовками, подписью `HMAC-SHA256`, персистентной очередью `outbox` с ретраями, синхронизацией по расписанию и ручной отправкой ([контракт `omb.device.v1`](docs/device-api.md)).
- **Безопасность и аутентификация:** HTTPS, роли (`admin` / `operator` / `observer`), подтверждение чувствительных операций администратора, локальные учётные записи с политикой паролей и 2FA (TOTP + доверенные браузеры), вход через Active Directory / LDAP и Keycloak (OIDC), встроенная двуязычная Wiki (`/wiki`).

> Подробные пошаговые инструкции по всем разделам встроены прямо в панель управления (**Wiki**, `/wiki`) и доступны через глобальный поиск `⌘K`.

---

## Как это работает

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/pipeline-ru-dark.svg">
    <img src="docs/images/readme/pipeline-ru-light.svg" width="100%" alt="Схема конвейера сетевой загрузки oh my boot_: DHCP/Proxy, TFTP + Secure Boot, меню iPXE и установка ОС">
  </picture>
</p>

Подробное описание служб `systemd`, Unix-сокетов, трёх баз PostgreSQL и карты путей сервера — в [документации по архитектуре](docs/architecture.md).

---

## Установка

Полное пошаговое руководство по установке, настройке файрвола UFW и мастеру `omb-setup` — в [docs/installation.md](docs/installation.md).

### Требования и порты

**Минимальные и рекомендуемые характеристики сервера:**

| Параметр | Минимум *(внешний NAS для ISO)* | Рекомендуется *(локальные ISO / одновременные установки)* |
| --- | --- | --- |
| **ОС и архитектура** | Ubuntu 26.04 LTS или 24.04 LTS (`amd64`) | Ubuntu 26.04 LTS (`amd64`) |
| **Процессор (CPU)** | 2 vCPU (`x86_64`) | 4+ vCPU *(ускоряет сборку `boot.wim` с драйверами)* |
| **Оперативная память (RAM)** | 2 ГБ | 4–8 ГБ *(PostgreSQL + дисковый кэш образов)* |
| **Диск** | 20 ГБ *(ОС, БД, профили WinPE)* | 60–100+ ГБ SSD *(с запасом под локальные ISO и артефакты)* |
| **Сеть** | 1 × 1 Гбит/с, статический IPv4 *(Proxy DHCP)* | 2 × 1 Гбит/с+ *(раздельные сегменты Management и PXE)* |

> **Для загружаемых машин (PXE-клиентов):** для WinPE и установки Windows достаточно от 2–4 ГБ ОЗУ; для Ubuntu Desktop PXE (`casper` загружает ISO целиком в память) требуется от 8–16 ГБ ОЗУ в зависимости от размера образа.

**Основные порты:**

| Сегмент | Порты | Назначение |
| --- | --- | --- |
| **Management** | `TCP 443` *(по умолчанию, настраивается)*, `TCP 2022` *(SFTP)*, `TCP 445` *(SMB `[iso]`, `[os-drivers]`, `[software]`)* | Веб-панель `omb-control` (HTTPS) и опциональный локальный файловый сервер |
| **PXE** | `UDP 67`, `UDP 4011`, `UDP 69`, `TCP 8080`, `TCP 445` | DHCP / Proxy DHCP (`omb-dnsmasq`), TFTP, HTTP-меню (`omb-boot`), Samba `[ombwinpe]` |

Полная таблица (включая исходящие порты NAS / AD / Keycloak / NTP, почтового коннектора EWS HTTPS `443` / SMTP `587`, `465`, `25` и API-коннектора устройств `omb.device.v1` HTTP/HTTPS) и готовые правила `ufw` — в [разделе портов и файрвола](docs/installation.md#сетевые-порты-и-файрвол).

### Способы установки

**1. Онлайн-установка одной командой** *(рекомендуется — скачивает `.deb`, проверяет `SHA256SUMS`, ставит зависимости и запускает мастер `omb-setup`)*:

```sh
curl -fsSL https://raw.githubusercontent.com/f0nwa/oh-my-boot_/main/scripts/install.sh | sudo bash
```

**2. Ручная установка из `.deb`-пакета:**

```sh
sudo apt update
sudo apt install ./omb_<версия>_amd64.deb
sudo omb-setup
```

**3. Офлайн-установка на чистую Ubuntu 24.04 или 26.04 LTS.** Скачайте установочный архив, перенесите его по SFTP и запустите установщик. [Пошаговая инструкция](docs/installation.md#способ-3-офлайн-установка-из-готового-архива)

**4. Готовая ВМ для Proxmox VE / ESXi (`.qcow2.xz` и `.ova`, Ubuntu 24.04 LTS):**

В каждом релизе публикуются готовые образы ВМ с предустановленными `omb`, PostgreSQL, Samba, `dnsmasq`, `wimtools`, `qemu-guest-agent` и Cloud-Init (удобно и для быстрого старта, и для закрытого контура — без выхода в интернет). Развёртывание на ноде Proxmox одной командой:

```sh
curl -fsSL https://raw.githubusercontent.com/f0nwa/oh-my-boot_/main/scripts/proxmox-create-vm.sh | bash -s -- \
  --vmid 200 --storage local-lvm --bridge vmbr0 --pxe-bridge vmbr1
```

*(Для офлайн-ноды Proxmox передайте локальный файл `--image omb_<версия>_ubuntu24.04_amd64.qcow2.xz`, либо импортируйте `.ova` через веб-интерфейс Proxmox / ESXi — пошаговая инструкция приведена в [docs/installation.md](docs/installation.md#способ-4-готовая-вм-для-proxmox-ve--esxi-qcow2xz-и-ova). Консольный вход по умолчанию: `omb` / `omb` со сменой пароля при первом входе, затем запустите `sudo omb-setup`.)*

> Сборка подписанного локального репозитория, обновления без интернета и откат описаны в [docs/offline-release.md](docs/offline-release.md) и [docs/offline-installation.md](docs/offline-installation.md).

### Первый вход и консольная утилита `omb`

После завершения мастера `omb-setup` откройте веб-панель `https://<server-ip>` (или выбранный порт, например `:8443`) и войдите под учётной записью `admin` с заданным паролем.

Для повседневного обслуживания сервера из консоли доступна утилита `omb`:

```sh
sudo omb status                              # версия, канал, статус 7 служб и UFW
sudo omb channel [stable|dev]                # просмотр и переключение канала обновлений
sudo omb update                              # онлайн-обновление с бэкапом БД и проверкой SHA-256
sudo omb update --deb ./omb_<ver>_amd64.deb  # обновление из локального .deb (+ SHA256SUMS рядом)
sudo omb reset-password [user]               # сброс пароля локальной учётной записи
sudo omb reset-2fa [user]                    # сброс 2FA (TOTP) пользователя
sudo omb relocate-data [/data/omb]           # перенос тяжёлых данных на другой диск (--status, --cleanup-old)
sudo omb samba-reload                        # пересборка smb.conf с /etc/samba/omb-custom.d/*.conf
sudo omb sb-sign <file.efi> [-o out.efi]     # подпись EFI-файла сертификатом Secure Boot OMB
sudo omb uninstall [--dry-run]               # полное аккуратное удаление OMB
```

---

## Документация

В веб-панели откройте **Wiki** в шапке (`/wiki`). Исходники статей доступны в репозитории. [Wiki на русском](internal/control/wiki/ru) · [Wiki на английском](internal/control/wiki/en)

| Раздел | Русский | English |
| --- | --- | --- |
| **Установка сервера, порты, `omb-setup` и CLI `omb`** | [docs/installation.md](docs/installation.md) | [docs/en/installation.md](docs/en/installation.md) |
| **Веб-панель управления, меню, загрузки, роли, 2FA, AD / OIDC, почта EWS/SMTP и API устройств (`omb.device.v1`)** | [docs/control-installation.md](docs/control-installation.md) | [docs/en/control-installation.md](docs/en/control-installation.md) |
| **Каталог ISO, хранилища (Local / SMB / NFS) и профили Windows** | [docs/images-installation.md](docs/images-installation.md) | [docs/en/images-installation.md](docs/en/images-installation.md) |
| **Редактор файлов ответов (`autounattend.xml`)** | [docs/answer-editor.md](docs/answer-editor.md) | [docs/en/answer-editor.md](docs/en/answer-editor.md) |
| **Архитектура, службы, базы данных и конвейер загрузки** | [docs/architecture.md](docs/architecture.md) | [docs/en/architecture.md](docs/en/architecture.md) |
| **Кодовая база: пакеты Go, файлы ответов и инъекции** | [docs/codebase.md](docs/codebase.md) | [docs/en/codebase.md](docs/en/codebase.md) |
| **Исходящий API-коннектор устройств (`omb.device.v1`)** | [docs/device-api.md](docs/device-api.md) | [docs/en/device-api.md](docs/en/device-api.md) |
| **UEFI Secure Boot: цепочка подписей и диагностика** | [docs/secure-boot.md](docs/secure-boot.md) | [docs/en/secure-boot.md](docs/en/secure-boot.md) |
| **Маршруты сетевой загрузки (схемы)** | [docs/secure-boot-boot-paths.md](docs/secure-boot-boot-paths.md) | — |
| **Единый Linux-конвейер (`linux_iso`: Debian, Live, RHEL, РЕД ОС / Astra / ALT)** | [docs/linux-pxe.md](docs/linux-pxe.md) | [docs/en/linux-pxe.md](docs/en/linux-pxe.md) |
| **Сценарий Ubuntu Desktop PXE** | [docs/ubuntu-desktop-pxe.md](docs/ubuntu-desktop-pxe.md) | [docs/en/ubuntu-desktop-pxe.md](docs/en/ubuntu-desktop-pxe.md) |
| **Сценарий Windows 10 WinPE** | [docs/windows-winpe-pxe.md](docs/windows-winpe-pxe.md) | [docs/en/windows-winpe-pxe.md](docs/en/windows-winpe-pxe.md) |
| **Сценарий Windows 11 WinPE** | [docs/windows11-winpe-pxe.md](docs/windows11-winpe-pxe.md) | [docs/en/windows11-winpe-pxe.md](docs/en/windows11-winpe-pxe.md) |
| **Офлайн-выпуски `.deb`, обновления и откат** | [docs/offline-release.md](docs/offline-release.md) | [docs/en/offline-release.md](docs/en/offline-release.md) |
| **Комплект для первичной офлайн-установки** | [docs/offline-installation.md](docs/offline-installation.md) | [docs/en/offline-installation.md](docs/en/offline-installation.md) |
| **Зависимости и сторонние компоненты** | [docs/dependencies.md](docs/dependencies.md) | [docs/en/dependencies.md](docs/en/dependencies.md) |
| **План архитектуры и приёмки** *(исторический, окт. 2026)* | — | [docs/en/omb-design.md](docs/en/omb-design.md) |
| **Брендбук: знак, логотипы и правила использования** | [docs/brand/README.md](docs/brand/README.md) | — |

---

## Что проверено

- **Серверная установка и обновления:** на чистых ВМ Ubuntu 26.04.1 LTS проверены онлайн-установка (`install.sh` + `omb-setup`), полностью офлайн-установка (`offline-deploy.sh install` + `omb-setup`), кумулятивные миграции БД (`schema_migrations`), смена каналов (`stable` / `dev`) и самодостаточный откат (`rollback`).
- **Сетевая загрузка ВМ:** подтверждены загрузка Ubuntu Desktop в Legacy BIOS (SeaBIOS) и UEFI (с Secure Boot и без), запуск установщиков Windows 10 и Windows 11 с видимыми дисками в UEFI, полная установка Windows 11 с пользовательским `autounattend.xml` и драйверами VirtIO (сеть + SCSI), а также переключение сетевых драйверов UEFI (`snponly.efi` / `ipxe.efi`).
- **На заметку:** полный повторный клиентский регресс на физических ноутбуках (включая специфические проверки Secure Boot на реальном железе Dell/Lenovo/HP) продолжается.

---

## Разработка и проверка

Локальный прогон тестов и проверок:

```sh
go test ./...
go vet ./...
./scripts/validate-ubuntu-autoinstall.sh testdata/autoinstall/interactive-user-data testdata/autoinstall/serial-user-data
scripts/fetch-ipxe_test.sh
```

---

## Поддержка проекта

Если `oh my boot_` экономит вам время и помогает в работе, поддержать дальнейшую разработку проекта можно на [Boosty](https://boosty.to/fonwa).

---

## Лицензия

Исходный код распространяется под лицензией [MIT](LICENSE). Знак `oh my boot_` и правила его использования описаны в [docs/brand/README.md](docs/brand/README.md).
