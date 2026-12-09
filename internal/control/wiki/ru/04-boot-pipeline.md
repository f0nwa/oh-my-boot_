---
slug: boot-pipeline
section: architecture
order: 20
title: Конвейер сетевой загрузки
summary: Полный путь клиентской машины от первого DHCP-пакета до старта установщика Windows, Ubuntu или сервисного образа Strelec.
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
4. При запросе файла ответов (или `/boot/os-drivers-answer.xml` при ручной установке) `omb-boot` на лету вписывает `<DriverPaths>` (`offlineServicing`) для пакетов `_common` и совпавшей по SMBIOS модели; если сценарий использует `X:\pe.cmd` (`dism /Apply-Image`), дополнительно создаётся `X:\omb-drv.cmd`, который ставит драйверы в установленную систему через `dism.exe /Add-Driver`, пишет `C:\Windows\Panther\omb-drivers.log` и отправляет живой статус каждого пакета в «Историю запусков». Также вписываются команда смены порядка загрузки UEFI и самоудаляющаяся задача `OMBReport`. После перезагрузки и первого запуска Windows задача скачивает и устанавливает привязанные [пакеты ПО и файлов](/wiki/post-scripts-and-software) по временному токену (TTL 8 ч, с проверкой SHA-256), отправляет расширенный JSON-отчёт (оборудование, проблемные PnP-устройства, OEM-драйверы, лог DISM, результаты ПО, хвост `setuperr.log`) в карточку машины и удаляет себя.

### Кастомный WinPE (как есть)

Для отдельных файлов `boot.wim` и WinPE ISO (без `install.wim`/`.esd`) iPXE загружает чистый `wimboot` и `boot.wim` без подмены `winpeshl.ini` и без запуска `omb-setup.cmd`.

### Сервисный образ Strelec (`SSTR`)

Работает по той же схеме `wimboot`, но запускает выбранную редакцию WinPE 11 или WinPE 10 из образа Strelec, загружает добавленные драйверы WinPE (`X:\omb-driver.log`) и монтирует составной образ с шары `[ombwinpe]` (`X:\omb-strelec.log`).

### Ubuntu Desktop amd64

1. На UEFI с Secure Boot iPXE передаёт управление подписанному Ubuntu `shim` (`ubuntu/bootx64.efi`), который запускает ядро `vmlinuz` и `initrd` из `/srv/omb/tftp/ubuntu-sources/`.
2. `casper` скачивает ISO по HTTP в оперативную память клиента (для образа около 6,5 ГБ требуется более 4 ГБ ОЗУ).
3. Если подключён сценарий Autoinstall, установщик получает пару NoCloud `user-data` и `meta-data` с `/assets/ubuntu-autoinstall/...` и выполняет автоматическую установку.
