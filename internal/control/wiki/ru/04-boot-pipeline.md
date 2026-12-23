---
slug: boot-pipeline
section: architecture
order: 20
title: Конвейер сетевой загрузки
summary: Полный путь клиентской машины от первого DHCP-пакета до старта установщика Windows, Ubuntu, дистрибутивов Linux, сервисных Live-образов, Strelec и Memtest86+.
keywords: [конвейер, pxe, ipxe, dhcp, tftp, wimboot, casper, strelec, загрузка]
---

Понимание порядка этапов помогает быстро находить причину сбоя: достаточно посмотреть на экране [Активность](/), на каком шаге остановился клиент.

## Этап 1. DHCP и выдача загрузчика по TFTP

1. Клиент отправляет `DHCPDISCOVER` с указанием архитектуры прошивки (Legacy BIOS или UEFI x64).
2. `omb-dnsmasq` отвечает:
   - в режиме **Full DHCP** — выдаёт IP-адрес из пула, шлюз/маску и путь к загрузочному файлу;
   - в режиме **Proxy DHCP** — IP-адрес выдаёт внешний DHCP-сервер сети, а `omb-dnsmasq` отвечает на UDP `4011` только параметрами PXE.
3. Клиент скачивает первый файл по TFTP (UDP `69`) из `/srv/omb/tftp/`:
   - **Legacy BIOS:** `ipxeboot/x86_64/undionly.kpxe`;
   - **UEFI x64:** `ipxeboot/x86_64-sb/ipxe-shim.efi` (для драйвера `ipxe.efi`) или `ipxeboot/x86_64-sb/snponly-shim.efi` (для драйвера прошивки `snponly.efi`).
4. На UEFI-машине прошивка проверяет подпись `shim` (iPXE shim 16.1 подписан Microsoft UEFI CA 2011 и 2023), после чего `shim` запускает подписанный ключом iPXE файл `ipxe.efi` или `snponly.efi`.

## Этап 2. Загрузка меню iPXE

В UEFI загрузчик получает `autoexec.ipxe` по TFTP и пробует открыть меню с IP-настройками прошивки. При сбое он пробует запасной DHCP. Как проверить эти этапы, описано в статье [Настройка PXE-сети и драйверов UEFI](/wiki/pxe-network-and-drivers).

Затем iPXE обращается по HTTP (`:8080`) к `omb-boot`:

- отправляет приветствие `/boot/hello` с MAC-адресом, SMBIOS UUID, серийным номером, версией BIOS, платформой (`pcbios` или `efi`), производителем, моделью (`product`) и версией модели (`version`, критично для Lenovo ThinkPad); по `UUID → serial → MAC` сервер вычисляет аппаратный ключ `machine_key`;
- скачивает опубликованный сценарий `/boot/menu.ipxe`.

На экране клиента открывается текстовое меню oh my boot_ с таймером возврата к локальному диску. Выбор оператора фиксируется запросом `/boot/choice` в таблице `boot_events`.

> [!NOTE]
> Если на выбранный образ или его хранилище включён [режим обслуживания](/wiki/storages-and-file-server#rezhim-obsluzhivaniya-i-drain), `omb-boot` на лету помечает пункт тегом `[MAINTENANCE]` и показывает экран паузы вместо старта установки, не меняя опубликованную версию меню.

## Этап 3. Старт выбранного сценария

Дальнейший путь зависит от типа выбранной загрузки:

### Windows 10 / 11 (WinPE)

1. iPXE скачивает по HTTP `/assets/windows/wimboot`, `BCD`, `boot.sdi`, `boot.wim` (базовый или с внедрёнными драйверами WinPE) и сценарий `omb-setup.cmd`.
2. `wimboot` передаёт управление WinPE в оперативной памяти.
3. `omb-setup.cmd` ждёт готовности сети (по умолчанию до 90 с с шагом 2 с), подключает read-only шару Samba `\\<IP-OMB>\ombwinpe` как диск `Y:` (корень шары с драйверами ОС `Y:\os-drivers\...`), а каталог выбранного ISO-профиля — как диск `I:`.
4. Если загрузка использует файл ответов, iPXE получает его по HTTP. `omb-boot` подставляет пути для выбранных пакетов. Обычный Windows Setup читает их на этапе `offlineServicing`. При авторазметке `X:\pe.cmd` вызывает `X:\omb-drv.cmd` после развёртывания образа и до перезагрузки. [Установка драйверов и проверка результата](/wiki/drivers-and-strelec).
5. В пользовательский файл ответов OMB также может добавить смену порядка загрузки UEFI и задачу `OMBReport`. После перезагрузки задача скачивает и устанавливает привязанные [пакеты и наборы ПО](/wiki/post-scripts-and-software) по временному токену (TTL 8 ч, с проверкой SHA-256), отправляет расширенный JSON-отчёт (оборудование, включая `PartNumber`/`S/N` планок RAM и `S/N` аккумулятора, проблемные PnP-устройства, OEM-драйверы, лог DISM, результаты ПО, хвост `setuperr.log`) в карточку машины и удаляет себя. Приём отчёта автоматически запускает фоновые уведомления (`MailNotifier` по почте и `DeviceSyncWorker` во внешний API `omb.device.v1`, если коннекторы включены).

### Кастомный WinPE (как есть)

Для отдельных файлов `boot.wim` и WinPE ISO (без `install.wim`/`.esd`) iPXE загружает чистый `wimboot` и `boot.wim` без подмены `winpeshl.ini` и без запуска `omb-setup.cmd`.

### Сервисный образ Strelec (`SSTR`)

Работает по той же схеме `wimboot`, но запускает выбранную редакцию WinPE 11 или WinPE 10 из образа Strelec, загружает добавленные драйверы WinPE (`X:\omb-driver.log`) и монтирует составной образ с шары `[ombwinpe]` (`X:\omb-strelec.log`).

### Ubuntu Desktop amd64

1. На UEFI с Secure Boot iPXE передаёт управление подписанному Ubuntu `shim` (`ubuntu/bootx64.efi`), который запускает ядро `vmlinuz` и `initrd` из `/srv/omb/tftp/ubuntu-sources/`.
2. `casper` скачивает ISO по HTTP в оперативную память клиента (для образа около 6,5 ГБ требуется более 4 ГБ ОЗУ).
3. Если подключён сценарий Autoinstall, установщик получает пару NoCloud `user-data` и `meta-data` с `/assets/ubuntu-autoinstall/...`, выполняет автоматическую установку и на первом запуске через одноразовый `omb-install-report.service` отправляет `OMBReport` (оборудование, в том числе `PartNumber`/`S/N` RAM и `S/N` аккумулятора, и результаты ПО).

### Диагностика памяти Memtest86+ (x64)

1. Используется официальный 64-битный ISO с `memtest.org` (`mt86plus_*_x86_64.iso` или `mt86plus_*_x86_64.grub.iso`). При проверке ISO `omb-agent` один раз извлекает гибридный бинарник (~200 КБ), постоянное монтирование ISO не требуется.
2. При публикации меню `omb-control` подписывает `memtest64.efi` активным сертификатом UEFI CA (если он настроен в [Система → Сертификаты](/certificates)) и выкладывает пару `memtest64.efi` / `memtest64.bin` в `/srv/omb/tftp/memtest/<id>/<digest>/`.
3. В iPXE клиент автоматически выбирает `memtest64.efi` в UEFI или `memtest64.bin` в Legacy BIOS с опциональными параметрами командной строки (`cmdline`), заданными на загрузке. Пометка `local_boot` для Memtest86+ не выставляется — после перезагрузки машина снова попадёт в PXE-меню.
4. Для запуска на виртуальных машинах (Proxmox/QEMU) при проблемах с опросом виртуального контроллера памяти или USB используйте fail-safe параметры запуска `nosmp nosm nomch keyboard=legacy` (для отладки графики UEFI доступен флаг `efidebug`).

### Единый Linux-конвейер (`linux_iso`)

1. **Подготовка в `omb-agent`:** при проверке и подготовке ISO ядро, initrd и (при наличии) `bootx64.efi` извлекаются в `/srv/omb/tftp/linux-sources/<id>/<sha256>/`, а ISO-репозитории и Live/Anaconda/Astra/ALT-образы монтируются read-only в `/mnt/omb-linux/<id>` и отдаются по HTTP (`/assets/linux-repo/<id>/<sha256>/...`) без дублирования места на диске.
2. **Secure Boot:** при публикации меню `omb-control` доподписывает `bootx64.efi` активным сертификатом UEFI CA (если он настроен в `/certificates`) через `SignPEAppend` и сохраняет подписанную копию в `/srv/omb/tftp/linux-shim/<id>/<sha256>/`.
3. **Запуск, маршруты ответов и автоотчёт по семействам:** файлы ответов выдаются по персонализированным маршрутам `/boot/linux/{inst_id}/{ans_sha}/mac/{mac}/{preseed.cfg|ks.cfg|autoinstall.scm}`. В конце установки выполняется `/boot/linux-postinstall.sh`: он устанавливает одноразовый `omb-install-report.service` (отправляет `OMBReport` и устанавливает пакеты/наборы ПО при первом старте) и передаёт сигнал `POST /boot/linux-stage` (`stage=done`) для фиксации завершения и выставления `local_boot`:
   - **Debian 12/13 (`debian_netboot` + `debian_repo`):** `mini.iso` загружает `debian-installer` с `url=.../preseed.cfg` и локальным HTTP-зеркалом из `DVD-1.iso`/`netinst.iso` (или внешним зеркалом); в `preseed/late_command` автоматически внедряется `/boot/linux-postinstall.sh`.
   - **Сервисные Live Linux (`live_sysrescue`, `live_clonezilla`, `live_gparted`, `live_debian`):** один ISO, HTTP-раздача `squashfs` (`archiso_http_srv=` / `fetch=`), `IsService = true` (после перезагрузки машина возвращается в PXE-меню).
   - **RHEL-семейство и РЕД ОС (`rhel_anaconda`):** один ISO с `inst.repo=.../linux-repo/...` (или внешним зеркалом) и `inst.ks=.../ks.cfg`; в `%post` автоматически внедряется `/boot/linux-postinstall.sh`.
   - **Astra Linux (`astra_installer`) и ALT Linux (`alt_propagator`):** один ISO через `/assets/linux-repo/...`; для Astra передаётся `preseed.cfg` и `astra-license/license=true`, для ALT — `automatic=method:http,... stagename=altinst` и `ai curl=.../autoinstall.scm`.
