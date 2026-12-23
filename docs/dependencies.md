# Зависимости и сторонние компоненты

[English version](en/dependencies.md)

`oh my boot_` (OMB) работает без доступа к интернету. Службы собираются в статические бинарные файлы Go (`CGO_ENABLED=0`), а веб-интерфейс загружает стили, скрипты и шрифты с сервера OMB.

Для конкретного выпуска сверяйте состав с его подписанным `repo-manifest.json`. В нём записаны версии и SHA-256 системных `.deb` из комплекта, SHA-256 загрузочных файлов, версия Go и версии модулей из `go.mod`, а также коммит оригинального `unattend-generator`. [Сборка и проверка офлайн-выпуска](offline-release.md)

## 1. Go и Go-модули

Источник истины — [`go.mod`](../go.mod) и [`go.sum`](../go.sum). На целевом сервере компилятор Go не требуется.

- **Версия Go:** `1.27.2` (`CGO_ENABLED=0`, статическая сборка).

### Прямые модули

| Модуль | Версия | Назначение |
| --- | --- | --- |
| `github.com/jackc/pgx/v5` | `v5.11.0` | Драйвер и пул подключений PostgreSQL (`omb_boot`, `omb_control`, `omb_images`) |
| `github.com/openwall/yescrypt-go` | `v1.0.0` | Хеширование паролей `yescrypt` (Ubuntu Autoinstall и файловый доступ SFTP) |
| `github.com/santhosh-tekuri/jsonschema/v6` | `v6.0.3` | Проверка YAML/JSON по JSON Schema (Ubuntu Autoinstall) |
| `go.yaml.in/yaml/v3` | `v3.0.5` | Разбор и генерация YAML (Ubuntu Autoinstall) |
| `golang.org/x/crypto` | `v0.58.0` | Криптография (хеширование паролей, встроенный SFTP/SSH-сервер, `md4` для NTLMv2 в Exchange EWS и др.) |
| `golang.org/x/sys` | `v0.49.0` | Системные вызовы Linux |

### Транзитивные модули (`indirect`)

- `github.com/jackc/pgpassfile v1.0.0`
- `github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761`
- `github.com/jackc/puddle/v2 v2.2.2`
- `golang.org/x/sync v0.24.0`
- `golang.org/x/text v0.43.0`

Веб-интерфейс, клиенты LDAPv3 (`internal/control/ldapclient`), OIDC/JWT (`internal/control/oidcclient`), TOTP/QR-генератор (`internal/control/totp`), почтовый клиент Exchange EWS / SMTP (`internal/mailclient`), исходящий API-коннектор устройств `omb.device.v1` (`internal/apiconnector`) и движок встроенной Wiki (`internal/control/wiki`) реализованы на чистом Go и нативном HTML/CSS/JS без сторонних библиотек.

## 2. Целевая ОС и системные пакеты Ubuntu

Поддерживаемые серверные платформы: **Ubuntu Server 24.04 LTS** и **Ubuntu Server 26.04 LTS** (`amd64`).

### Прямые зависимости пакета `.deb` (`Depends`)

Закреплены в [`scripts/offline-deb.py`](../scripts/offline-deb.py).

| Пакет | Назначение |
| --- | --- |
| `dnsmasq-base` | DHCP, proxy-DHCP и TFTP (`omb-dnsmasq.service`) |
| `postgresql` | Три базы данных: `omb_boot`, `omb_control`, `omb_images` |
| `samba` | SMB-шары `[ombwinpe]` (RO, включая `os-drivers`), `[iso]`, `[os-drivers]`, `[software]`, пользовательские `/etc/samba/omb-custom.d/*.conf` и `smbstatus` для контроля сессий |
| `cifs-utils` | Монтирование внешних SMB-хранилищ образов |
| `nfs-common` | Монтирование внешних NFS-хранилищ образов (`mount.nfs`) |
| `wimtools` | `wimlib-imagex` для работы с `boot.wim` / `install.wim` и внедрения драйверов WinPE |
| `openssl` | Генерация локального TLS-сертификата админки и проверка подписей офлайн-репозитория |
| `ca-certificates`, `curl` | Проверка TLS и загрузка активов/образов по HTTP(S) |
| `python3` | Служебные скрипты сервера (подготовка источников Ubuntu, упаковка и проверка офлайн-релизов) |

### Штатные компоненты ОС в рантайме

Используются из базовой поставки Ubuntu:

- `systemd` / `journald` — управление службами `omb-*`, `CAP_NET_BIND_SERVICE` для порта `443`, динамические `.mount`-юниты (`--data-dir`, `/mnt/omb-local/*`, `/mnt/omb-iso/profiles/os-drivers`) и сбор событий DHCP/TFTP;
- `nftables` (`/usr/sbin/nft`) — изолированная таблица `ip omb_pxe_nat` для встроенного NAT PXE-подсети;
- `chrony` или `systemd-timesyncd` — настройка NTP и времени сервера из веб-панели.

## 3. Загрузочные файлы PXE и Secure Boot

Бинарные загрузчики не хранятся в репозитории и проверяются по закреплённым SHA-256 (см. [`deploy/boot-assets/README.md`](../deploy/boot-assets/README.md), [`docs/offline-installation.md`](offline-installation.md) и [`docs/secure-boot.md`](secure-boot.md)).

| Компонент | Версия | Файл | SHA-256 | Назначение |
| --- | --- | --- | --- | --- |
| **iPXE** | `v2.0.0` | `ipxeboot.tar.gz` | `01a526d4cc791fc30362259c609d6c506cc64a7bdff51b9a5eb788354e17eee1` | Загрузчики `ipxe.efi`, `snponly.efi` (UEFI) и `undionly.kpxe` (BIOS) |
| **iPXE shim** | `16.1` | `ipxe-shimx64.efi` | `5eecca2780bd49c900565e124516a1bd666ec5e012825f34991b6ba1ef2fa6cf` | Подписанный загрузчик с двойной подписью Microsoft UEFI CA 2011 и 2023 |
| **wimboot** | `2.9.0` | `wimboot` | `5f067ccdc4d084d5bf77b6c853bd0f8402dfc2b4cd1b103d358993ae97fae8e3` | Загрузка Windows PE (`boot.wim`) по HTTP из iPXE |

Опциональные внешние компоненты, не входящие в базовый контур:

- **Тестовый маршрут GRUB Secure Boot:** Debian `shim`, GRUB, ядро и initrd (при использовании альтернативного тестового маршрута вместо iPXE).
- **Драйверы для ВМ Proxmox/KVM:** `virtio-win` (ориентир `0.1.271`, импортируются оператором через раздел «Драйверы» — см. [`docs/windows-winpe-pxe.md`](windows-winpe-pxe.md)).

## 4. Встроенные сторонние исходники и ресурсы

| Компонент | Версия / коммит | Лицензия | Где в репозитории | Назначение |
| --- | --- | --- | --- | --- |
| **cschneegans/unattend-generator** | Коммит `27237f82e9a8498d9c5bab7d398dc34b7682a1e8` | MIT | [`internal/unattend/`](../internal/unattend/UPSTREAM.md), [`LICENSE-unattend-generator.txt`](../internal/unattend/LICENSE-unattend-generator.txt) | Go-порт конструктора `autounattend.xml` и его каталог `resource/` |
| **oui-data** (IEEE MA-L) | `2.1.45` | BSD-2-Clause | [`internal/oui/oui.tsv.gz`](../internal/oui/oui.tsv.gz), [`LICENSE-oui-data`](../internal/oui/LICENSE-oui-data) | Определение производителя сетевой карты по префиксу MAC |
| **Geist / Geist Mono** | Variable WOFF2 | SIL OFL 1.1 | [`internal/control/templates/fonts/`](../internal/control/templates/fonts) | Локальные шрифты веб-интерфейса (встроены в `omb-control`) |
| **CodeMirror 6** (`@codemirror/{view,state,commands,language,search,lang-xml,lang-json,legacy-modes}`, `@lezer/highlight`) | `view 6.36.4`, `state 6.5.2`, `commands 6.8.0`, `language 6.10.8`, `search 6.5.9`, `lang-xml 6.1.0`, `lang-json 6.0.1`, `legacy-modes 6.5.1`, `highlight 1.2.1` | MIT | [`internal/control/assets/codemirror.bundle.js`](../internal/control/assets/codemirror.bundle.js), [`tools/code-editor-bundle/`](../tools/code-editor-bundle) | Полноэкранный редактор скриптов и XML/JSON в редакторах файлов ответов Windows, Ubuntu, Linux (`/linux-answers/*`) и пост-скриптов (`/scripts`) (предсобранный IIFE-бандл, встроен в `omb-control`) |
| **Canonical Subiquity schema** | `26.04.1` (SHA-256 `beb72fef…`) | GPL-3.0 | [`autoinstall-schema-26.04.1.json`](../testdata/autoinstall/autoinstall-schema-26.04.1.json), [`SUBIQUITY-LICENSE`](../testdata/autoinstall/SUBIQUITY-LICENSE) | Эталонная JSON Schema Ubuntu Autoinstall для тестов и скрипта проверки |

## 5. Инструменты только для сборки и проверки

Эти компоненты нужны только на машине разработчика или в CI и **не устанавливаются** на рабочий сервер OMB:

- **`.NET 8 SDK`** — пересборка эталонов конструктора `internal/unattend` скриптом [`scripts/unattend-golden.sh`](../scripts/unattend-golden.sh).
- **`Docker` и `dpkg-dev`** — сборка и изолированная проверка офлайн-комплектов `.deb` и APT-репозиториев для Ubuntu 24.04 и 26.04.
- **`Node.js` и `esbuild 0.25.1`** — проверка синтаксиса клиентских скриптов (`node --check internal/control/*.js`), браузерные UI-тесты (`scripts/*.cjs`) и пересборка локального бандла CodeMirror 6 ([`tools/code-editor-bundle/build.sh`](../tools/code-editor-bundle/build.sh); при `go build` не требуется).

## 6. Политика обновления зависимостей

Зависимости не обновляются попутно с функциональными изменениями. Плановое обновление любого компонента (Go, Go-модули, системные пакеты Ubuntu, iPXE/shim/wimboot или upstream `unattend-generator`) выполняется отдельной задачей с проверкой совместимости сборки, миграций БД, генерации файлов ответов, PXE-загрузки (включая Secure Boot) и последующей пересборкой офлайн-комплекта.
