# Архитектура oh my boot_ (OMB)

[English version](en/architecture.md)

Документ описывает устройство служб `oh my boot_`, разделение данных между базами PostgreSQL, слои сущностей от физических хранилищ до PXE-клиентов, сквозной конвейер сетевой загрузки и полную карту каталогов, прав доступа и портов на сервере.

## 1. Службы, сокеты и границы доступа

OMB работает на одном сервере Ubuntu Server 24.04 / 26.04 (`amd64`) как набор изолированных служб `systemd` с минимальными привилегиями. Внешние сетевые порты открыты только у служб, которые непосредственно общаются с администратором или загружаемыми машинами; весь внутренний обмен между компонентами идёт по локальным Unix-сокетам с разграничением прав через системные группы.

```mermaid
flowchart LR
    Admin["Администратор\nHTTPS :443 (:8443) · SFTP :2022"]
    Client["PXE-клиент\nBIOS / UEFI Secure Boot"]

    subgraph Core ["Службы OMB"]
        Control["omb-control\nВеб-панель · SFTP :2022\n(/iso, /os-drivers)"]
        Boot["omb-boot\nHTTP :8080 · меню iPXE\nинъекция XML/YAML · OMBReport"]
        Images["omb-images\nКаталог ISO · WIM · local_dir"]
        Agent["omb-agent (root)\nСеть · монтирования · WinPE\nSamba · os-drivers · NTP"]
        Dnsmasq["omb-dnsmasq\nDHCP/Proxy :67/:4011 · TFTP :69"]
        WinISO["omb-winiso@id\nLoopback RO ISO"]
        Update["omb-update (socket)\nОфлайн-обновление .deb"]
    end

    subgraph Infra ["Инфраструктура ОС"]
        PG["PostgreSQL\nomb_control · omb_images · omb_boot"]
        Samba["Samba (smbd :445)\n[ombwinpe] RO · [iso] · [os-drivers]\nomb-custom.d/*.conf"]
        TFTP["/srv/omb/tftp\nautoexec.ipxe · загрузчики · WIM"]
        Data["/var/lib/omb/\nединый корень данных\n(--data-dir / bind-mount)"]
    end

    Admin -->|"HTTPS :443"| Control
    Admin -.->|"SFTP :2022"| Control
    Admin -.->|"SMB [iso] / [os-drivers]"| Samba

    Control -->|"/run/omb-boot/control.sock"| Boot
    Control -->|"/run/omb-images/images.sock"| Images
    Control -->|"/run/omb/agent.sock"| Agent
    Control -->|"/run/omb-update/update.sock"| Update

    Control --> PG
    Images --> PG
    Boot --> PG

    Agent -->|конфиг + SIGHUP| Dnsmasq
    Agent -->|запуск юнита| WinISO
    Agent -->|артефакты| TFTP
    Agent -->|данные и os-drivers| Data
    Agent -->|конфиг шар| Samba
    WinISO -->|"mount -o loop,ro"| Samba
    Boot -->|чтение файлов| TFTP

    Client -->|"DHCP/Proxy + TFTP"| Dnsmasq
    Client -->|"HTTP :8080"| Boot
    Client -->|"SMB [ombwinpe] RO"| Samba
```

### Роли служб и юнитов `systemd`

| Юнит `/usr/lib/systemd/system/` | Учётная запись | Привилегии / изоляция | Назначение |
| --- | --- | --- | --- |
| `omb-control.service` | `omb-control:omb-control` | `CAP_NET_BIND_SERVICE` (порт `443`), `ProtectSystem=strict` | Веб-панель администрирования (HTTPS), пользователи, роли, 2FA, AD/LDAP и Keycloak OIDC, черновик меню, загрузки, центр операций, встроенная Wiki, встроенный SFTP-сервер (`:2022`, виртуальные корни `/iso` и `/os-drivers`), а также фоновые воркеры `MailNotifier` (Exchange EWS / SMTP) и `DeviceSyncWorker` (исходящий API `omb.device.v1`). |
| `omb-boot.service` | `omb-boot:omb-control` | `ProtectSystem=strict` | Выдача опубликованного меню (`/boot/menu.ipxe`), загрузочных файлов (`/assets/...`), файлов Ubuntu Autoinstall (`/assets/ubuntu-autoinstall/...`), единого Linux-конвейера (`/assets/linux/...`, `/assets/linux-repo/...`, `/boot/linux/...`, `/boot/linux-postinstall.sh`, `/boot/linux-stage`) и `Memtest86+` (`/assets/memtest/...`), динамическая инъекция `<DriverPaths>` (`offlineServicing`), UEFI boot order и `OMBReport`, приём `/boot/hello` (включая SMBIOS `version`), `/boot/choice`, `/boot/gate`, `/boot/ir`, режим обслуживания на лету и журнал загрузок. |
| `omb-images.service` | `omb-images:omb-images` | `ProtectSystem=strict` | Инвентаризация локального хранилища, подключённых локальных папок (`local_dir`), SMB- и NFS-хранилищ; инспекция ISO (`wimlib-imagex`); потоковая загрузка (до 32 ГиБ), миграция ISO и фоновая индексация SHA-256. |
| `omb-agent.service` | `root:omb-control` | `CAP_SETUID`, `ProtectSystem=strict` + белый список `ReadWritePaths` | Единственная привилегированная рабочая служба: генерация `/etc/omb/dnsmasq.conf` и `autoexec.ipxe`, правила драйверов по MAC/OUI, монтирование SMB/NFS/локальных папок (`/mnt/omb-local/*`), `omb-winiso@`, сборка WinPE `boot.wim`, управление `/var/lib/omb/os-drivers` и RO bind-mount, генерация `/etc/samba/smb.conf` (включая `/etc/samba/omb-custom.d/*.conf`), смена порта HTTPS с автооткатом, NAT (`nftables` `ip omb_pxe_nat`) и NTP. |
| `omb-dnsmasq.service` | `dnsmasq` | Выделенный конфиг `/etc/omb/dnsmasq.conf` | Полный DHCP или Proxy DHCP (UDP `67`/`4011`) и TFTP-раздача начальных загрузчиков и `autoexec.ipxe` (UDP `69`). |
| `omb-winiso@.service` | `root` (oneshot) | Запускается агентом | Монтирование конкретного Windows/Strelec ISO в `/mnt/omb-iso/profiles/<id>` (`mount -o loop,ro`) для read-only раздачи по Samba `[ombwinpe]`. |
| `omb-update.service` + `omb-update.socket` | `root` | Socket-activated (`/run/omb-update/update.sock`) | Приём подписанных офлайн-обновлений через веб-интерфейс и их установка через `offline-deploy.sh` с откатом. |

Кроме основных юнитов `omb-agent` и `omb-setup`/`omb relocate-data` создают управляемые `.mount`-юниты в `/etc/systemd/system/`:
- `mnt-omb\x2diso-profiles-os\x2ddrivers.mount` — постоянный read-only bind-mount `/var/lib/omb/os-drivers` → `/mnt/omb-iso/profiles/os-drivers` (чтобы WinPE видел драйверы ОС как `Y:\os-drivers\<slug>` без отдельных паролей);
- до 5 bind-mount юнитов при выносе данных на отдельный диск (`--data-dir` / `omb relocate-data`: `iso`, `tftp`, `drivers`, `os-drivers`, `uefica-usb`) + drop-in'ы `10-omb-data-mounts.conf` с `RequiresMountsFor=`;
- bind-mount юниты для подключённых локальных папок хоста в `/mnt/omb-local/<key>`.

На сервере также работают системные `postgresql` и `smbd`. Остановка `omb-control` не прерывает сетевую загрузку клиентов.

### Три изолированные базы PostgreSQL

Подключение локальное по Unix-сокету (`peer`), без паролей в `.env`:

- **`omb_control`** (роль `omb-control`) — пользователи, сессии, политика паролей, TOTP 2FA и доверенные браузеры, интеграции AD/LDAP и Keycloak, почтовый коннектор (`mail_connector_config`, `mail_deliveries`), API-коннектор устройств (`device_api_config`, `device_api_outbox`), аудит, системные события (`system_events`), история ревизий сети (`network_config_revisions`), машины (`machines`, `machine_macs`, `mac_overrides`, `machine_hardware_changes`, политика внимания, SMBIOS `version` и кэш оборудования) и правила по префиксу MAC (`mac_prefix_rules` с флагом `shared_adapter`, `mac_prefix_rule_prefixes`), загрузки (`installations`) и история их ревизий (`installation_revisions`), черновик и версии меню, профили Windows/Ubuntu, источники и опции `Memtest86+` (`memtest_sources`, `memtest_installation_options`), единый Linux-конвейер (`linux_sources`, `linux_answers`, `linux_installation_options`), standalone WIM (`windows_boot_images`, `windows_install_images`, `windows_custom_winpe_boot_profiles`), файлы ответов и ревизии скриптов (`script_revisions`), библиотека пост-скриптов (`post_scripts`, `post_script_sync_batches`), репозиторий и наборы ПО (`software_packages`, `software_bundles`, `software_bundle_packages`, `installation_software_items`), пакеты и конфигурации драйверов WinPE, пакеты драйверов ОС по модели (`os_driver_packs`), сертификаты Secure Boot (`secure_boot_certs`), блокировки обслуживания (`maintenance_locks`), миграции ISO и настройки файлового сервера.
- **`omb_images`** (роль `omb-images`) — подключённые хранилища (`storages`: `local`, `local_dir`, `smb`, `nfs`), каталог образов (`images`) и расписание фоновых задач (`catalog_settings`).
- **`omb_boot`** (роль `omb-boot`) — журнал HTTP-запросов и событий загрузки (`boot_events` с аппаратным `machine_key`), пометки загрузки с диска (`machine_local_boot`), одноразовые токены (`install_report_tokens`), структурированные отчёты о первом запуске Windows, Ubuntu и Linux (`install_reports`: оборудование включая `S/N` батареи, проблемные PnP-устройства, OEM-драйверы, лог DISM, результаты ПО, хвост `setuperr.log`), а также накопительная статистика применений драйверов ОС (`os_driver_pack_stats`) и скриптов установки (`answer_script_stats`).

Секреты (пароли интеграций AD/LDAP, секреты OIDC, ключи TOTP, закрытые ключи сертификатов Secure Boot, пароли Exchange EWS/SMTP и токены/HMAC-секреты `omb.device.v1`) хранятся в `omb_control` в зашифрованном виде (`SecretBox`, AES-256-GCM) с ключом `/etc/omb/secrets.key`.

### Фоновые операции

`omb-control` ставит длительные операции (публикация меню, применение сети, подключение хранилищ, импорт драйверов, пакетное удаление) в именованные FIFO-очереди. После принятия задача выполняется независимо от открытой вкладки браузера. `GET /api/operations` отдаёт общий снимок всех очередей, проверок образов, загрузок, миграций, сканирования, индексации SHA-256 и обновления OMB. История центра операций хранится в памяти `omb-control` (30 минут для завершённых задач).

---

## 2. Слои сущностей и связей

Сущности OMB разделены на шесть слоёв. Это позволяет:
- использовать один и тот же файл ответов для разных ISO;
- переиспользовать собранные WinPE `boot.wim` по SHA-256 и подставлять драйверы целевой ОС по модели на лету без пересборки WinPE;
- перемещать исходный ISO между локальным диском, локальными папками, SMB и NFS без поломки загрузок и опубликованного меню;
- переводить хранилище или образ в режим обслуживания без перепубликации черновика меню.

```mermaid
flowchart TD
    subgraph L1 ["1. Клиенты и сетевые правила"]
        Client["ПК / ВМ (MAC, SMBIOS, BIOS / UEFI)"]
        Rules["Машины и правила OUI\n(iPXE vs SNP, DHCP ignore, local_boot)"]
        Client -->|DHCP / Proxy DHCP| Rules
    end

    subgraph L2 ["2. Меню и Загрузки"]
        Menu["Опубликованное меню\n(/var/lib/omb/boot/menu.ipxe)"]
        Maint["Режим обслуживания\n(maintenance_locks → HTTP 503 / пауза)"]
        Inst["Загрузка (Installation)\n— рецепт развёртывания"]
        Rules -->|"TFTP autoexec.ipxe → HTTP /boot/menu.ipxe"| Menu
        Maint -.->|динамический фильтр| Menu
        Menu -->|выбор пункта| Inst
    end

    subgraph L3 ["3. Скрипты установки, ПО, WinPE и драйверы ОС"]
        Answers["Скрипты установки\n(autounattend.xml · Ubuntu user-data\nLinux Preseed / Kickstart / Alterator)"]
        Software["Пакеты и наборы ПО\n(/var/lib/omb/software · software_bundles)"]
        WinPE["Конфигурации WinPE\n(boot.wim + INF + omb-setup.cmd)"]
        OSDrv["Драйверы ОС по модели\n(/var/lib/omb/os-drivers → offlineServicing)"]
        Inst -.->|опционально| Answers
        Inst -.->|"Windows / Ubuntu / Linux"| Software
        Inst -.->|Windows / Strelec| WinPE
        Inst -.->|"Windows (off / auto / manual)"| OSDrv
    end

    subgraph L4 ["4. Профили и образы"]
        WinISO["Windows ISO или WIM-сборка\n(boot.wim + install.wim/.esd)"]
        UbuSrc["Источник Ubuntu\n(vmlinuz / initrd / ISO)"]
        LinuxSrc["Источник Linux ISO\n(Debian · Live · RHEL · РЕД ОС/Astra/ALT)"]
        MemtestSrc["Источник Memtest86+\n(гибридный BIOS/UEFI бинарник)"]
        CustomPE["Сервисный образ / Свой WinPE\n(Strelec или boot.wim как есть)"]
        Inst ===> WinISO
        Inst ===> UbuSrc
        Inst ===> LinuxSrc
        Inst ===> MemtestSrc
        Inst ===> CustomPE
    end

    subgraph L5 ["5. Runtime-раздача клиентам"]
        SambaRO["Samba [ombwinpe] (RO)\n/mnt/omb-iso/profiles/&lt;id&gt;\n/mnt/omb-iso/profiles/os-drivers"]
        LinuxLoop["RO loop-mount Linux\n/mnt/omb-linux/&lt;id&gt;"]
        BootHTTP["omb-boot HTTP :8080\n/assets/ · /assets/ubuntu-autoinstall/\n/boot/linux/... · /boot/ir"]
        WinISO -->|"omb-winiso@id"| SambaRO
        OSDrv -->|"bind,ro"| SambaRO
        LinuxSrc -->|"mount -o loop,ro"| LinuxLoop
        LinuxLoop -->|"HTTP /assets/linux-repo/"| BootHTTP
        UbuSrc -->|"omb-agent"| BootHTTP
        MemtestSrc -->|"omb-agent"| BootHTTP
        Software -->|"HTTP /boot/software/"| BootHTTP
        WinPE -->|"кэш /srv/omb/tftp"| BootHTTP
    end

    subgraph L6 ["6. Физические хранилища"]
        Local["Локальный диск\n/var/lib/omb/images/iso"]
        LocalDir["Локальные папки\n/mnt/omb-local/&lt;key&gt;"]
        SMB["SMB-хранилище\n/mnt/omb-smb"]
        NFS["NFS-хранилище (v4.1 / v3)\n/mnt/omb-nfs"]
        WinISO --- SMB
        UbuSrc --- NFS
        CustomPE --- Local
        WinISO -.-> LocalDir
    end

    Client -.->|"WinPE: Y: (ombwinpe)"| SambaRO
    Client -.->|"iPXE / cloud-init / OMBReport"| BootHTTP
```

---

## 3. Сквозной конвейер сетевой загрузки

### Windows (BIOS и UEFI с Secure Boot)

1. Клиент отправляет `DHCP DISCOVER`; `omb-dnsmasq` выдаёт IP (или только PXE-опции в Proxy DHCP) и имя загрузчика:
   - **UEFI (Secure Boot):** `ipxe-shim.efi` или `snponly-shim.efi` (двойная подпись Microsoft UEFI CA 2011 + 2023 из iPXE shim 16.1) → подписанный `ipxe.efi` или `snponly.efi` → `ipxeboot/x86_64-sb/autoexec.ipxe` (работает по IP прошивки с запасным `autoboot`, устраняя уход Dell в SupportAssist).
   - **Legacy BIOS:** `ipxeboot/x86_64/undionly.kpxe`.
2. iPXE отправляет `/boot/hello` (MAC, производитель, модель `product`, версия модели SMBIOS `version`, серийный номер, UUID) и запрашивает `/boot/gate` / `/boot/menu.ipxe`.
3. Оператор выбирает пункт (или срабатывает таймер); `omb-boot` фиксирует `/boot/choice` и, если включена защита после установки, ставит пометку `machine_local_boot`.
4. iPXE скачивает по HTTP `wimboot`, `BCD`, `boot.sdi`, `boot.wim`, `omb-setup.cmd` и файл ответов, если он предусмотрен загрузкой. `omb-boot` добавляет в ответ пути к выбранным драйверам ОС в `offlineServicing`. Для сценария с авторазметкой `pe.cmd` он также добавляет вызов `X:\omb-drv.cmd` для установки драйверов через DISM после развёртывания образа. В пользовательский файл ответов OMB при необходимости добавляет смену порядка загрузки UEFI и задачу `OMBReport`. [Установка драйверов Windows](images-installation.md#как-устанавливаются-драйверы).
5. В WinPE `omb-setup.cmd` подключает шару `\\<OMB-IP>\ombwinpe` как `Y:` только для чтения и запускает `setup.exe`. Если настроена задача `OMBReport`, после перезагрузки Windows она отправляет JSON-отчёт (проблемные PnP-устройства, OEM-драйверы, хвост `setuperr.log`) на `POST /boot/ir?t=<token>` и удаляет временный скрипт и саму себя.

### Кастомный WinPE (как есть)

Для отдельных `boot.wim` и WinPE ISO (без `install.wim`/`.esd`) `omb-boot` отдаёт чистый сценарий `wimboot` + `boot.wim` без подмены `winpeshl.ini` и без запуска `omb-setup.cmd`.

### Ubuntu Desktop и Strelec

- **Ubuntu:** iPXE загружает `vmlinuz` и `initrd` из `/assets/ubuntu/<id>/<sha>/...`, передаёт URL ISO и `autoinstall ds=nocloud-net;s=http://<OMB-IP>:8080/assets/ubuntu-autoinstall/.../mac/<12hex>/` с одноразовым systemd-отчётом первого запуска.
- **Strelec:** нативный `wimboot` + подготовленный WinPE-образ с подключением RO-шары `[ombwinpe]`.

### Единый Linux-конвейер (`linux_iso`)

Поддерживает четыре семейства Linux без копирования squashfs и репозиториев: `omb-agent` однократно извлекает ядро/initrd в `/srv/omb/tftp/linux-sources/`, при наличии активного сертификата Secure Boot OMB подписывает `bootx64.efi` в `/srv/omb/tftp/linux-shim/` и монтирует ISO-репозиторий read-only в `/mnt/omb-linux/<id>` для раздачи по HTTP (`/assets/linux-repo/<id>/<sha>/...`).
- **Debian 12/13:** сетевое ядро/initrd (`mini.iso`) + локальный HTTP-репозиторий (`DVD-1.iso`/`netinst.iso`) или внешнее зеркало; `omb-boot` динамически рендерит `preseed.cfg` на `/boot/linux/{inst_id}/{ans_sha}/mac/{mac}/preseed.cfg`, добавляет `late_command` с вызовом `/boot/linux-postinstall.sh` (`OMBReport` + `/software` + `POST /boot/linux-stage` → `local_boot`).
- **Сервисные Live Linux (SystemRescue, Clonezilla, GParted, Debian Live):** загрузка ядра/initrd из `/assets/linux/...` и потоковая доставка squashfs по HTTP (`archiso_http_srv=` / `fetch=`), пометка `IsService = true` и быстрые флаги ядра.
- **RHEL-семейство (Rocky, AlmaLinux, Fedora, CentOS Stream):** один ISO с `inst.repo` по HTTP или внешним зеркалом; динамический рендер `ks.cfg` с секцией `%post` (`OMBReport` + `/software` + `POST /boot/linux-stage`).
- **Российские дистрибутивы:** **РЕД ОС** (Anaconda + Kickstart), **Astra Linux 1.7/1.8** (один ISO + Preseed + `OMBReport`/`/software`), **ALT Linux** (`propagator` по HTTP + Alterator `autoinstall.scm`). Подробнее — в [руководстве по Linux-конвейеру](linux-pxe.md).

### Диагностика памяти `Memtest86+`

`omb-agent` разово извлекает гибридный x64-бинарник из официального ISO (`mt86plus_*_x86_64.iso` или `mt86plus_*_x86_64.grub.iso`) в `/srv/omb/tftp/memtest/` (постоянное монтирование ISO не требуется). При публикации меню `memtest64.efi` автоматически подписывается активным сертификатом UEFI CA OMB; `omb-boot` отдаёт образ по `/assets/memtest/...` с опциональными параметрами `cmdline`.

---

## 4. Куда устанавливается OMB, каталоги, владельцы и права доступа

### Файлы пакета `.deb` (`omb`)

| Путь | Назначение |
| --- | --- |
| `/usr/bin/omb`, `omb-setup` | Основной CLI (`status`, `reset-password`, `reset-2fa`, `channel`, `update`, `relocate-data`, `samba-reload`, `sb-sign`, `uninstall`) и мастер первичной настройки. |
| `/usr/bin/omb-{control,boot,images,agent,update}` | Статические Go-бинарники служб. |
| `/usr/bin/omb-{controlctl,agentctl,imagesctl,winiso-prepare}` | Утилиты администрирования и подготовки профилей. |
| `/usr/lib/systemd/system/omb-*.service`, `omb-update.socket` | Юниты `systemd`. |
| `/usr/lib/omb/` | Служебные скрипты развёртывания, миграций и обновления. |
| `/usr/share/omb/` | Шаблоны `windows-profiles/`, SQL-схемы и миграции, метаданные `release.json`. |

### Конфигурация, данные, сокеты и точки монтирования

| Путь | Владелец и права | Кто пишет | Назначение |
| --- | --- | --- | --- |
| `/etc/omb/` | `root:omb-control` `0750` | `omb-setup`, `omb-agent` | `boot.env`, `control.env`, `images.env`, `dnsmasq.conf`, `data-root.json`, `omb-iso-password`, `samba-usermap.conf`, `smb/`, `nfs/`, `winiso/`, `windows-profiles/omb-setup.cmd.in`. |
| `/etc/omb/secrets.key` | `omb-control:omb-control` `0600` | `omb-setup` | 32-байтный ключ AES-256-GCM для шифрования секретов в `omb_control`. |
| `/etc/samba/omb-custom.d/` | `root:root` `0755` | Администратор | Пользовательские конфиги шар Samba (`*.conf`), не затираются агентом, применяются через `sudo omb samba-reload`. |
| `/var/lib/omb/` | `root:root` `0755` | Пакет `omb` | Единый проходной корень служебных данных OMB. |
| `/var/lib/omb/agent/` | `root:omb-control` `0750` | `omb-agent` | Состояние сети (`network.json`), пакеты драйверов WinPE (`drivers/`), сертификаты Secure Boot (`secure-boot/`). |
| `/var/lib/omb/boot/` | `omb-boot:omb-control` `0750` | `omb-boot` | Опубликованное меню `menu.ipxe`, политики `access.json`, `maintenance.json`, `after-install.json`, `os-drivers-policy.json`, `software-policy.json`, конфиги Linux `linux-installations.json` и журнал `journal.json`. |
| `/var/lib/omb/control/` | `omb-control:omb-control` `0700` | Администратор / `omb-setup` | TLS-сертификат и приватный ключ веб-панели (`control.crt`, `control.key` `0600`). |
| `/var/lib/omb/deployment/` | `root:root` `0755` | `offline-deploy.sh` | Метаданные установленного выпуска (`COMMIT`, `PACKAGE`, `PACKAGE_SHA256`, `CHANNEL`, `current.deb`). |
| `/var/lib/omb/dhcp/` | `root:omb-control` `0755` | `omb-agent`, `omb-dnsmasq` | Файл `hosts` (драйверы UEFI по MAC/OUI, `<mac>,ignore`) и база аренд DHCP. |
| `/var/lib/omb/images/iso/` | `root:omb-images` `2770` | `omb-images`, `omb-control` (SFTP), `smbd` | Локальное хранилище ISO и корень локального файлового сервера `[iso]` / SFTP `/iso`. |
| `/var/lib/omb/os-drivers/` | `root:omb-images` `2775` | `omb-agent`, `omb-control` (SFTP), `smbd` | Пакеты драйверов целевой ОС Windows (`_common`, `<slug>`), корень шары `[os-drivers]` и SFTP `/os-drivers`. |
| `/var/lib/omb/software/` | `root:omb-images` `2775` | `omb-agent`, `omb-control`, `smbd` | Репозиторий ПО и файлов для пост-установки (`<slug>/`), корень шары `[software]`. |
| `/var/lib/omb/ubuntu-registry/` | `root:root` `0755` | `omb-agent` | Реестр проверенных источников Ubuntu. |
| `/var/lib/omb/update/` | `root:root` `0700` | `omb-update` | Рабочий каталог службы веб-обновления. |
| `/var/lib/omb/windows-driver-configs/` | `root:omb-control` `0750` | `omb-agent` | Подготовленные `omb-setup.cmd` и манифесты WinPE-конфигураций. |
| `/srv/omb/tftp/` | `root:root` `0755` | `omb-agent`, `omb-boot` | Загрузчики `ipxeboot/` (вкл. `autoexec.ipxe`), `windows/wimboot`, профили, WIM-кэш (`windows-driver-wims/`), `windows-answers/`, `ubuntu-sources/`, `ubuntu-autoinstall/`, `linux-sources/`, `linux-shim/`, `memtest/`. |
| `/mnt/omb-linux/<id>` | `root:root` (loop, `ro`) | `omb-agent` | Read-only loopback-монтирования Linux ISO для HTTP-раздачи репозиториев и squashfs (`/assets/linux-repo/`). |
| `/mnt/omb-iso/profiles/<id>` | `root:root` (loop, `ro`) | `omb-winiso@` | Read-only loopback-монтирования Windows и Strelec ISO для Samba `[ombwinpe]`. |
| `/mnt/omb-iso/profiles/os-drivers` | `root:omb-images` (bind, `ro`) | `systemd` `.mount` | Read-only проекция `/var/lib/omb/os-drivers` внутрь `[ombwinpe]` (`Y:\os-drivers\...`). |
| `/mnt/omb-smb/`, `/mnt/omb-nfs/` | `root:omb-images` | `omb-agent` | Подключённые внешние SMB/NFS-хранилища (`*-upload/` для записи). |
| `/mnt/omb-local/<key>` | `root:omb-images` (bind) | `omb-agent` | Подключённые локальные папки хоста (`local_dir`). |
| `/run/omb/agent.sock` | `root:omb-control` `0660` | `omb-agent` | Unix-сокет управления сетью, монтированиями, WinPE, Samba, портом веб-панели. |
| `/run/omb-boot/control.sock` | `omb-boot:omb-control` `0660` | `omb-boot` | Unix-сокет публикации меню, политик, журнала, `local_boot` и `OMBReport`. |
| `/run/omb-images/images.sock` | `omb-images:omb-control` `0660` | `omb-images` | Unix-сокет каталога хранилищ, сканирования, загрузки и миграции ISO. |
| `/run/omb-update/update.sock` | `root:omb-control` `0660` | `omb-update.socket` | Unix-сокет запуска офлайн-обновлений из веб-панели. |
| `/var/backups/omb/` | `root:root` `0700` | `offline-deploy.sh` | Резервные копии перед обновлениями (дампы 3 БД, конфиги, пакет). |

### Сетевые порты

| Порт | Служба | Сеть | Назначение |
| --- | --- | --- | --- |
| TCP `443` (или `8443` / `1024–65535`) | `omb-control` | Управление | Веб-панель администрирования (HTTPS). По умолчанию `443`, меняется в `/system` или `/etc/omb/control.env`. |
| TCP `2022` (настраивается) | `omb-control` | Управление | Встроенный SFTPv3-сервер (`/iso` и `/os-drivers`, если включён). |
| TCP `8080` | `omb-boot` | PXE-сеть | Выдача меню iPXE, WIM, ISO Ubuntu, Autoinstall и приём `OMBReport`. |
| UDP `67` / `4011` / `69` | `omb-dnsmasq` | PXE-сеть | Full DHCP (`67`), Proxy DHCP (`4011`), TFTP (`69`). |
| TCP `445` | `smbd` | PXE + управление | `[ombwinpe]` (RO, строго PXE-подсеть), `[iso]`, `[os-drivers]` и `[software]` (управление), пользовательские `omb-custom.d/*.conf`. |

**Исходящие подключения `omb-control`:** внешние SMB/NFS-хранилища, Active Directory / LDAP (`389`/`636`), Keycloak OIDC (`443`), почтовый коннектор (Exchange EWS HTTPS `443` или SMTP `587` / `465` / `25`) и API-коннектор устройств `omb.device.v1` (HTTP/HTTPS на настроенный эндпоинт).

---

## Связанные документы

- [Кодовая база: пакеты Go, генерация файлов ответов и конвейер инъекций](codebase.md)
- [Исходящий API-коннектор устройств (`omb.device.v1`)](device-api.md)
- [Единый Linux-конвейер (`linux_iso`)](linux-pxe.md)
- [Установка и настройка Control](control-installation.md)
- [Каталог образов ISO и профили Windows](images-installation.md)
- [Зависимости и сторонние компоненты](dependencies.md)
- [Цепочка Secure Boot](secure-boot.md) и [пути сетевой загрузки (iPXE, GRUB, Windows)](secure-boot-boot-paths.md)
- [Переносимый офлайн-выпуск, обновление и удаление](offline-release.md)
