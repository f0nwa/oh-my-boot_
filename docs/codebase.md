# Кодовая база oh my boot_ (OMB)

[English version](en/codebase.md)

Путеводитель для разработчиков по исходникам `oh my boot_`: на чём держится бэкенд, как устроены пакеты `cmd/` и `internal/`, откуда берутся файлы ответов и WinPE-скрипты и как работают динамические инъекции «на лету» в `omb-boot`.

Для обзора служб `systemd`, сокетов, баз данных и каталогов на сервере см. [architecture.md](architecture.md).

---

## 1. Стек и принципы кодовой базы

Весь бэкенд OMB написан на **Go** (версия зафиксирована в [go.mod](../go.mod) — `go 1.27.2`) с опорой на стандартную библиотеку (`net/http`, `html/template`, `encoding/xml`, `crypto/*`) — без веб-фреймворков и ORM. Веб-интерфейс рендерится на сервере через `html/template` с небольшими модульными JS-файлами без сборщиков.

Прямых внешних Go-зависимостей в [go.mod](../go.mod) всего **6**:

| Модуль | Назначение |
| --- | --- |
| `github.com/jackc/pgx/v5` | Драйвер и пул подключений к PostgreSQL (`omb_control`, `omb_images`, `omb_boot`) |
| `go.yaml.in/yaml/v3` | Разбор, валидация и точечная правка AST (`yaml.Node`) для Ubuntu `user-data` |
| `github.com/santhosh-tekuri/jsonschema/v6` | Валидация JSON-схем |
| `github.com/openwall/yescrypt-go` | Генерация хешей паролей `yescrypt` для Ubuntu Autoinstall |
| `golang.org/x/crypto` | Криптография, встроенный SFTP-сервер, работа с ключами/паролями |
| `golang.org/x/sys` | Системные вызовы Linux (`unix`, права, файловые операции) |

Остальные протоколы и алгоритмы (LDAPv3, OIDC/PKCE/JWT, TOTP RFC 6238 + QR в SVG, Exchange EWS SOAP + NTLMv2, SMTP-клиент `STARTTLS`/Implicit TLS/`multipart/alternative`, клиент и каноническое хеширование `omb.device.v1` с `HMAC-SHA256`, Authenticode PE multi-signing, парсер Windows `.inf`, Myers diff, парсер Markdown для встроенной Wiki, разбор BCD-улья Windows, декодер CP866 для ZIP) реализованы в кодовой базе на чистом Go без сторонних пакетов.

Схемы и инкрементальные миграции PostgreSQL хранятся отдельно от Go-кода в `deploy/sql/`:
- базовые схемы: `deploy/sql/control.sql`, `deploy/sql/images.sql`, `deploy/sql/boot.sql`;
- миграции по базам: `deploy/sql/migrations/omb_control/`, `deploy/sql/migrations/omb_images/`, `deploy/sql/migrations/omb_boot/`.

---

## 2. Точки входа (`cmd/`)

В `cmd/` лежат 5 служб-демонов и 7 CLI-утилит (каждая точка входа — тонкий `main.go`, вся логика вынесена в `internal/`):

### Службы

| Бинарник | Пакет логики | Назначение |
| --- | --- | --- |
| `cmd/omb-control` | `internal/control` | Веб-панель (HTTPS), API, пользователи/2FA/LDAP/OIDC, SFTP (`:2022`), фоновые очереди, конструкторы, черновик меню |
| `cmd/omb-boot` | `internal/boot` | HTTP (`:8080`) для PXE-клиентов: `menu.ipxe`, ассеты, инъекции на лету в `omb-answer.xml` и `user-data`, раздача ПО, приём `OMBReport` |
| `cmd/omb-images` | `internal/images` | Инвентаризация локальных/SMB/NFS-хранилищ, инспекция ISO/WIM (`wimlib-imagex`), миграция и индексация SHA-256 |
| `cmd/omb-agent` | `internal/agent` | Единственная `root`-служба: `dnsmasq`, Samba, монтирования, сборка WinPE `boot.wim`, `os-drivers`, сеть/NAT/NTP |
| `cmd/omb-update` | `internal/update` | Socket-activated служба проверки, загрузки и применения `.deb`-обновлений |

### CLI и вспомогательные утилиты

| Бинарник | Назначение |
| --- | --- |
| `cmd/omb` (`internal/ombcli`) | Основной CLI администратора (`status`, `reset-password`, `reset-2fa`, `channel`, `update`, `relocate-data`, `samba-reload`, `sb-sign`, `uninstall`) |
| `cmd/omb-setup` (`internal/setup`) | Мастер первичной настройки сервера |
| `cmd/omb-controlctl` | Администрирование `omb-control` (учётки, сброс пароля/2FA и др.) |
| `cmd/omb-agentctl` | CLI-клиент к Unix-сокету `omb-agent` |
| `cmd/omb-imagesctl` | CLI-клиент к Unix-сокету `omb-images` |
| `cmd/omb-winiso-prepare` | Подготовка профиля Windows ISO (извлечение `boot.wim`, рендер `omb-setup.cmd`) |
| `cmd/omb-ubuntu-source-check` | Проверка готовности источника Ubuntu |

---

## 3. Карта пакетов (`internal/`)

### Ядро служб

- **`internal/control/`** — самый крупный пакет: HTTP-сервер, маршрутизация, CSRF/сессии/права, работа с PostgreSQL (`store.go`, `*_store.go`), клиенты к Unix-сокетам `omb-boot`/`omb-images`/`omb-agent`/`omb-update` (`clients.go`), планировщик фоновых очередей (`TaskRunner`), встроенный SFTP-сервер, конструкторы, единый Linux-конвейер (`linux*.go`), наборы ПО (`software_bundles.go`), история оборудования (`machine_hardware_history.go`), сравнение и дедупликация драйверов (`driver_compare.go`), статистика применений скриптов (`answer_script_stats.go`), фоновые воркеры `MailNotifier` (`mail_*.go`) и `DeviceSyncWorker` (`device_api_*.go`), история ревизий и Myers diff (`textdiff.go`), локализация RU/EN (`i18n*.go`).
  - `internal/control/templates/` — HTML-шаблоны (`html/template`) и единый `style.css`.
  - `internal/control/assets/` — встроенные статические ресурсы и шрифты.
  - `internal/control/wiki/{ru,en}/` — исходники встроенной Wiki (`/wiki`, 19 статей RU/EN).
  - `internal/control/ldapclient/` — собственный LDAPv3-клиент (Active Directory, LDAPS/StartTLS, вложенные группы).
  - `internal/control/oidcclient/` — OIDC/JWT + Keycloak Admin API (PKCE S256, Back-Channel Logout).
  - `internal/control/totp/` — RFC 6238 TOTP и встроенный генератор QR в SVG.
- **`internal/mailclient/`** — чистый Go-клиент почтовых уведомлений: Exchange EWS SOAP `CreateItem` (NTLMv2/Basic, HTTPS + CA PEM), SMTP (`STARTTLS`/`Implicit TLS`/`plain`, `PLAIN`/`LOGIN`, `multipart/alternative`) и маршрутизатор `Sender` с резервированием `ews_smtp`.
- **`internal/apiconnector/`** — чистый Go-клиент исходящего API-коннектора устройств `omb.device.v1`: канонический JSON-конверт (`types.go`), детерминированный `identity.fingerprint` и `comparison.hardware_hash` (`hash.go`), универсальные заголовки `X-Source-*`, `Idempotency-Key`, авторизация `Bearer`/`X-API-Key` и подпись `X-Signature-256` (`HMAC-SHA256`, `client.go`).
- **`internal/boot/`** — HTTP-раздача PXE-клиентам (`http.go`), публикация и фильтрация `menu.ipxe` (`menu.go`, `publisher.go`, `maintenance.go`), журнал событий и `machine_key` (`events*.go`, `machine_key.go`), защита после установки (`after_install*.go`), конвейер инъекций (`uefi_boot_order.go`, `install_report_inject.go`, `os_drivers_inject.go`, `ubuntu_report.go`, `linux_preseed.go`), ассеты и раздача Linux и Memtest86+ (`linux_assets.go`, `memtest_assets.go`), политика и раздача ПО (`software_policy.go`), накопительная статистика применений (`os_driver_stats.go`, `answer_script_stats.go`), API для `omb-control` по Unix-сокету (`control_api.go`).
- **`internal/images/`** — сканирование хранилищ, инспекция ISO/WIM, загрузка и миграция образов.
- **`internal/agent/`** — управление `dnsmasq`, Samba, монтированиями (`local_dir`, SMB, NFS, `omb-winiso@`, `/mnt/omb-linux/<id>`), сборка WinPE `boot.wim` с драйверами, инспекция и подготовка 4 семейств Linux (`linux_iso.go`) и Memtest86+ (`memtest_iso.go`), каталог `os-drivers` (инспекция `.inf`, загрузка, удаление и перенос подпапок), сеть и сертификаты.
- **`internal/update/`** — проверка релизов, верификация `SHA256SUMS.sig`, запуск `offline-deploy.sh` и потоковый лог обновления.

### Генерация файлов ответов, WinPE и драйверов

- **`internal/unattend/`** — полный Go-порт `cschneegans/unattend-generator` для генерации и импорта Windows `autounattend.xml` (подробнее в [разделе 4](#4-как-появляются-файлы-ответов-winpe-скрипты-и-меню) и [internal/unattend/UPSTREAM.md](../internal/unattend/UPSTREAM.md)).
- **`internal/autoinstall/`** — компилятор, валидатор и загрузчик Ubuntu `user-data` (YAML для `cloud-init`/`subiquity`).
- **`internal/winpe/`** — рендер стартовых скриптов `omb-setup.cmd` / `omb-answer-setup.cmd`, патч IP/таймаутов/действия при выходе, сборка сценариев и правка BCD-улья для Strelec.
- **`internal/drivers/`** — общие типы, парсер Windows `.inf` (`ParseINF`: `DriverVer`, `Provider`, `Class`, `SHA-256`, `HardwareIDs`, `CompareDriverVersions`) и правила проверки драйверов WinPE.

### Хранилища, сеть и служебные пакеты

- **`internal/localstorage/`**, **`internal/smbstorage/`**, **`internal/nfsstorage/`** — валидация и работа с локальными, SMB- и NFS-хранилищами.
- **`internal/network/`** — модель сетевых настроек PXE, генерация конфигов `dnsmasq` и правил NAT.
- **`internal/secureboot/`** — работа с сертификатами, подписями и сборкой USB UEFI CA.
- **`internal/peercred/`** — проверка `SO_PEERCRED` (UID/GID клиента) на локальных Unix-сокетах.
- **`internal/oui/`** — встроенный справочник производителей по MAC OUI.
- **`internal/ombcli/`**, **`internal/setup/`** — логика CLI `omb` и мастера `omb-setup`.

---

## 4. Как появляются файлы ответов, WinPE-скрипты и меню

Все артефакты загрузки сначала формируются Go-кодом на этапе сохранения или публикации и записываются на диск в неизменяемом виде.

### Windows `autounattend.xml` (`internal/unattend`)

Пакет `internal/unattend` — Go-порт C#-библиотеки `cschneegans/unattend-generator` (коммит и расхождения зафиксированы в [internal/unattend/UPSTREAM.md](../internal/unattend/UPSTREAM.md), сверка с эталонами — `testdata/golden/`):

- **`internal/unattend/resource/`** — встроенные (`//go:embed`) шаблоны и вспомогательные скрипты PowerShell/VBScript из upstream.
- **`config.go`, `form.go`, `validate.go`** — модель настроек конструктора и разбор веб-формы.
- **`modifiers_basic.go`, `modifiers_disk.go`, `modifiers_bloatware.go`, `modifiers_optimizations.go`, `modifiers_wifi.go`** — модификаторы, формирующие узлы XML-дерева.
- **`dom.go`, `xpath.go`, `serialize.go`, `generator.go`** — собственный XML DOM и сериализация в итоговый `autounattend.xml`.
- **`editor.go`, `importer.go`** — расширения OMB: `Build` добавляет `<Editor xmlns="urn:omb:unattend-editor">` с сохранённым JSON настроек, а `Open` позволяет повторно открывать как свои, так и загруженные извне XML без потери неизвестных элементов (`ExtraXML`, `ImportedScripts`).

Итоговый XML сохраняется в `omb_control` и при публикации выкладывается в ассеты `omb-boot` как `windows-answers/<id>/<sha256>/omb-answer.xml` (при сохранении также фиксируется ревизия в `script_revisions`).

### Ubuntu `user-data` и `meta-data` (`internal/autoinstall`)

- **`config.go`** (`Compile`, `Normalize`, `Validate`, `Render`) собирает YAML-конфиг `cloud-init`/`subiquity` из формы редактора.
- **`desktop.go`**, **`network.go`**, **`repository.go`**, **`ssh.go`**, **`source.go`** формируют соответствующие секции YAML.
- **`password.go`** (`HashYescrypt`) хеширует пароль пользователя.
- **`upload.go`** (`ValidateUploadedUserData`) валидирует загруженный вручную `user-data` и определяет, стирает ли он диск.
- При публикации `internal/boot/autoinstall_assets.go` записывает неизменяемую NoCloud-пару `ubuntu-autoinstall/<installation_id>/<sha256>/{user-data,meta-data}`.

### WinPE-скрипты запуска (`internal/winpe`)

- Базовый шаблон — [deploy/boot-assets/windows-profiles/omb-setup.cmd.in](../deploy/boot-assets/windows-profiles/omb-setup.cmd.in).
- **`internal/winpe/render.go`**:
  - `RenderProfileStartup` / `RenderSplitInstallStartup` подставляют ID профиля, имя образа (`install.wim` или `install.esd`), путь к `setup.exe` и сгенерированный пароль read-only шары `[ombwinpe]`;
  - `RenderAnswerStartup` / `RenderAnswerStartupSubdir` готовят вариант `omb-answer-setup.cmd` для запуска с файлом ответов;
  - `RenderDriverStartup` формирует загрузку INF-драйверов в WinPE.
- **`wait.go`**, **`server_ip.go`**, **`exit_action.go`** обновляют параметры ожидания сети, IP сервера и действие по завершении без пересборки WIM.
- **`strelec.go`**, **`strelec_bcd.go`** адаптируют сетевую загрузку и правят бинарный реестр BCD для образов Strelec.

### Скрипты Linux (`linux_answers`), Secure Boot и политика ПО

- Текстовые скрипты Linux (`Preseed` для Debian и Astra Linux, `Kickstart` для RHEL/Fedora/AlmaLinux/Rocky/CentOS Stream/РЕД ОС, `Alterator` `.scm` для ALT Linux) редактируются в `/linux-answers/*` (CodeMirror 6, стартовые шаблоны, детекция `wipes_disk`, `script_revisions`). При публикации меню `omb-control` передаёт конфигурацию загрузок в `omb-boot` (`linux-installations.json`), а при активном сертификате UEFI CA доподписывает `bootx64.efi` (`StageLinuxShim`) и `memtest64.efi` (`StageMemtest`) через `secureboot.SignPEAppend`.
- Привязки пакетов и наборов ПО (`installation_software_items`) разворачиваются функцией `ResolveInstallationSoftwareItems` в плоский упорядоченный список с дедупликацией по первому появлению и синхронизируются в `omb-boot` (`software-policy.json`) без перепубликации меню.

### PXE-меню `menu.ipxe`

Черновик меню хранится в `omb_control` (`internal/control/menu*.go`), при публикации собирается в текстовый скрипт iPXE и атомарно передаётся по Unix-сокету в `omb-boot` (`internal/boot/publisher.go`, `internal/boot/menu.go`).

---

## 5. Конвейер динамических инъекций «на лету» (`omb-boot`)

Когда PXE-клиент запрашивает файл ответов по HTTP у `omb-boot`, обработчик в [internal/boot/http.go](../internal/boot/http.go) читает базовый файл с диска в память и **перед отправкой конкретной машине** пропускает его через цепочку Go-инъекций. Исходный файл на диске остаётся неизменным.

```mermaid
flowchart TD
    Req["HTTP GET от клиента"] --> Split{"Тип файла ответа"}

    Split -->|"omb-answer.xml"| W0["Чтение базового XML с диска"]
    W0 --> W1["1. softenWindowsPEBCDEdit\n(uefi_boot_order.go)"]
    W1 --> W2["2. injectWindowsUEFIBootFirst\n(если включён ClientUEFIFirst)"]
    W2 --> W3["3. injectWindowsInstallReport\n(одноразовый токен → OMBReport)"]
    W3 --> W4["4. injectWindowsOSDriverTargetsWithReport\n(offlineServicing + X:\\omb-drv.cmd в pe.cmd)"]
    W4 --> WOut["Ответ клиенту (в памяти)"]

    Split -->|"user-data"| U0["Чтение базового YAML с диска"]
    U0 --> U1["1. injectUbuntuReporting\n(ubuntu_report.go)"]
    U1 --> U2["2. injectUbuntuUEFIBootFirst\n(если включён ClientUEFIFirst)"]
    U2 --> U3["3. injectUbuntuInstallReport\n(одноразовый токен → systemd-юнит)"]
    U3 --> UOut["Ответ клиенту (в памяти)"]

    Split -->|"preseed.cfg / ks.cfg / autoinstall.scm"| L0["Чтение Linux-скрипта из linux-installations.json"]
    L0 --> L1["RenderPreseed / RenderKickstart / RenderAlterator\n(linux_preseed.go)"]
    L1 --> L2["Подстановка локального HTTP-репо / зеркала\n+ хук /boot/linux-postinstall.sh (OMBReport + /software + local_boot)"]
    L2 --> LOut["Ответ клиенту (в памяти)"]
```

### Windows (`omb-answer.xml`, [internal/boot/http.go:712–761](../internal/boot/http.go#L712-L761))

1. **`softenWindowsPEBCDEdit`** ([uefi_boot_order.go](../internal/boot/uefi_boot_order.go)) — заменяет фатальную остановку `bcdedit.exe /set {fwbootmgr} bootsequence {bootmgr} || call :fail ...` внутри `X:\pe.cmd` на нефатальное предупреждение (иначе на машинах с несколькими ESP-разделами установка обрывается в самом конце).
2. **`injectWindowsUEFIBootFirst`** ([uefi_boot_order.go](../internal/boot/uefi_boot_order.go)) — если для загрузки включён возврат UEFI-порядка, добавляет в `specialize` команду `bcdedit /set {fwbootmgr} displayorder {bootmgr} /addfirst`.
3. **`injectWindowsInstallReport`** ([install_report_inject.go](../internal/boot/install_report_inject.go)) — выпускает одноразовый токен попытки (`issueInstallReportToken`) и добавляет компактный загрузчик задачи `OMBReport` (укладываясь в 259-символьный лимит `RunSynchronousCommand`). После первого старта Windows эта задача:
   - скачивает основной PowerShell-скрипт с `GET /boot/ir-script.ps1` и сверяет его хеш с `WindowsInstallReportScriptSHA256()`;
   - сам скрипт хранится как Go-константа **`WindowsInstallReportScript`** прямо в [internal/boot/install_report_inject.go](../internal/boot/install_report_inject.go);
   - внутри `ir-script.ps1` выполняется сбор оборудования (CPU, RAM/DDR с `PartNumber`/`S/N`, диски/S.M.A.R.T., GPU, аккумулятор с `S/N` через `powercfg /batteryreport /xml` и WMI `BatteryStaticData`, Secure Boot/TPM), проблемных PnP-устройств, установленных OEM-драйверов, логов `setuperr.log` и `omb-drivers.log`, а также скачивание и установка пакетов и наборов ПО из `/software` (`/boot/software/manifest`, `/boot/software/file/...`, `/boot/software/report`);
   - результат отправляется в `POST /boot/ir?t=<token>`, после чего задача и временный файл удаляют сами себя.
4. **`injectWindowsOSDriverTargetsWithReport`** ([os_drivers_inject.go](../internal/boot/os_drivers_inject.go)) — по MAC/SMBIOS клиента (`ResolveTargetsForClient`) подбирает активные пакеты и подпапки драйверов ОС:
   - вставляет `<DriverPaths>` в проход `<settings pass="offlineServicing">` (`injectOfflineServicingDriverPaths`) для штатного Windows Setup;
   - если в XML используется авторазметка через `X:\pe.cmd`, инжектит (`injectPECmdOSDrivers`) создание и запуск **`X:\omb-drv.cmd`** (с `chcp 65001`, установкой пакетов через `dism.exe /Add-Driver`, живыми HTTP-пингами прогресса через `X:\omb-ping.vbs` на `/boot/os-drivers-report` и записью `W:\Windows\Panther\omb-drivers.log`) прямо перед `wpeutil reboot`.
5. **Случай без файла ответов ([http.go:379](../internal/boot/http.go#L379)):** если к загрузке не привязан `autounattend.xml`, но подобрались драйверы ОС, `omb-boot` генерирует на лету минимальный XML через `injectWindowsOSDriverTargets(nil, targets)` только с проходом `offlineServicing`.

### Ubuntu (`user-data`, [internal/boot/http.go:685–711](../internal/boot/http.go#L685-L711))

1. **`injectUbuntuReporting`** ([ubuntu_report.go](../internal/boot/ubuntu_report.go)) — добавляет отправку этапов установки `subiquity` в `omb-boot`.
2. **`injectUbuntuUEFIBootFirst`** ([uefi_boot_order.go](../internal/boot/uefi_boot_order.go)) — модифицирует `yaml.Node` (`go.yaml.in/yaml/v3`), добавляя в `late-commands` команду `efibootmgr` для переноса записи `ubuntu` на первое место в `BootOrder`.
3. **`injectUbuntuInstallReport`** ([install_report_inject.go](../internal/boot/install_report_inject.go)) — кодирует в base64 встроенный скрипт сбора оборудования (включая `serial_number` батареи из `/sys/class/power_supply/*`) и установки ПО (`python3`) и одноразовый `systemd`-юнит (`ubuntuInstallReportUnit`) и добавляет их запись в `late-commands`. При первом запуске установленной Ubuntu юнит выполняет пакеты ПО, отправляет JSON-отчёт в `POST /boot/ir` и самоудаляется.

### Единый Linux-конвейер (`/boot/linux/{inst_id}/{ans_sha}/mac/{mac}/...`, [linux_preseed.go](../internal/boot/linux_preseed.go))

1. **`RenderPreseed`** (Debian, Astra Linux) — подставляет параметры локального HTTP-репозитория (`/assets/linux-repo/<id>/<sha>`) или внешнего зеркала, для Astra добавляет `astra-license/license=true` и объединяет `d-i preseed/late_command` с вызовом `/boot/linux-postinstall.sh?token=<token>`, который ставит `omb-install-report.service` (`OMBReport` + `/software`) и отправляет `POST /boot/linux-stage` (`stage=done`) для включения `local_boot`.
2. **`RenderKickstart`** (Rocky, AlmaLinux, Fedora, CentOS Stream, РЕД ОС) — подставляет `url --url=` и дописывает секцию `%post` с установкой `omb-install-report.service` и сигналом `POST /boot/linux-stage`.
3. **`RenderAlterator`** (ALT Linux) — нормализует профиль `autoinstall.scm` для `propagator` / Alterator.

---

## 6. Связанные документы

- [Архитектура, службы, базы данных и конвейер загрузки](architecture.md)
- [Зависимости и сторонние компоненты](dependencies.md)
- [Редактор файлов ответов Windows (`internal/unattend`)](answer-editor.md) и [internal/unattend/UPSTREAM.md](../internal/unattend/UPSTREAM.md)
- [Установка образов и драйверов Windows](images-installation.md)
- [Единый Linux-конвейер (Debian, Live Linux, RHEL, российские дистрибутивы)](linux-pxe.md)
- [Контракт исходящего API устройств (`omb.device.v1`)](device-api.md)
