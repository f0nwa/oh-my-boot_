---
slug: secure-boot
section: infra
order: 10
title: Secure Boot, iPXE shim 16.1 и ключи UEFI CA
summary: Как работает сетевая загрузка с включённым Secure Boot, почему нужна подпись Microsoft UEFI CA 2011/2023 и как настроить доступ через SCCM или USB-флешку с сертификатом OMB.
keywords: [secure boot, shim, uefi, ca 2011, ca 2023, sccm, usb, fleshka, bitlocker, db]
---

OMB загружает UEFI-машины по сети **без отключения Secure Boot**. Для этого используется официальный загрузчик `iPXE shim 16.1`, подписанный сразу двумя сертификатами Microsoft для сторонних загрузчиков.

## Цепочка доверия и закреплённые версии

На сервере в `/srv/omb/tftp/` закреплены следующие версии загрузчиков (контрольные суммы проверяются при сборке офлайн-комплекта и скриптом `scripts/fetch-ipxe.sh`):

| Компонент | Версия | Назначение |
| --- | --- | --- |
| `iPXE` | `v2.0.0` | `undionly.kpxe` (BIOS), `ipxe.efi` и `snponly.efi` (UEFI x64, подписаны ключом iPXE) |
| `iPXE shim` | `16.1` | Первый EFI-файл (`ipxe-shim.efi` / `snponly-shim.efi`), двойная подпись **Microsoft Corporation UEFI CA 2011** и **Microsoft UEFI CA 2023** |
| `wimboot` | `v2.9.0` | Загрузка Windows WinPE и Strelec по HTTP |

При старте по сети прошивка UEFI проверяет `shim` по встроенной базе доверенных ключей `db`. Если в `db` разрешён сторонний сертификат **Microsoft UEFI CA 2011** или **Microsoft UEFI CA 2023**, прошивка запускает `shim`, а `shim` проверяет и запускает `ipxe.efi` или `snponly.efi`.

> [!NOTE]
> После перехода на `iPXE shim 16.1` с двойной подписью 2011 + 2023 прежний тестовый маршрут GRUB потерял смысл и был полностью удалён из OMB 23.11.2026.

## Почему возникает ошибка «Прошивка отклонила загрузчик»

На части корпоративных ноутбуков (Secured-core PC и новые модели Lenovo, Dell, HP) с завода в `db` включены только сертификаты для Windows (`Windows Production PCA 2011` / `Windows UEFI CA 2023`), а опция сторонних загрузчиков Microsoft UEFI CA выключена в BIOS.

OMB показывает «Прошивка отклонила загрузчик» на странице [Активность](/), если клиент получил `ipxe-shim.efi` или `snponly-shim.efi` и примерно за 30 с не запросил следующий EFI-файл. Проверьте экран клиента. Сообщение `Access Denied` или `Security Violation` после скачивания shim указывает на проверку подписи в прошивке.

## Способ 1. Включение ключа в домене (SCCM / PowerShell)

Для парка машин под Windows в репозитории поставляется скрипт `scripts/windows/Enable-MicrosoftUefiCA.ps1`:

- поддерживает корпоративные ноутбуки **Lenovo** (ThinkPad/ThinkCentre), **Dell** (с 2018 года) и **HP** через штатные WMI-интерфейсы BIOS;
- проверяет наличие в `db` сертификата Microsoft UEFI CA 2011 **или** 2023;
- перед изменением настроек BIOS приостанавливает **BitLocker** на одну перезагрузку;
- умеет читать пароли BIOS из CSV-файла по `SerialNumber`;
- поддерживает режимы `-CheckOnly` (только проверка) и `-Report` (сбор отчёта по парку);
- пишет подробный журнал в `C:\Windows\Temp\OMB-MicrosoftUefiCA.log`.

Основные коды возврата: `0` (ключ уже включён), `3010` (включено, требуется перезагрузка), `2` (неподдерживаемая модель/WMI), `3` (нужен или неверный пароль BIOS), `4` (BitLocker не удалось приостановить), `1` (общая ошибка).

## Способ 2. USB-носитель с сертификатом OMB (`/usb`)

Если на ноутбуках нельзя или нежелательно включать сторонний **Microsoft UEFI CA**, используйте лёгкий комплект сертификатов в [Библиотека → USB-носители](/usb) (`~6 КБ`, без образов WinPE и без кэша на сервере). Флешка не загружается как ОС — она служит только носителем файла сертификата для меню BIOS.

1. Настройте собственный сертификат в [Система → Сертификаты](/certificates).
2. Откройте [Библиотека → USB-носители](/usb) и скачайте `omb-usb-cert-<sha256>.zip` либо отдельные файлы `omb-secureboot.cer` / `omb-secureboot.esl`.
3. Отформатируйте флешку в **FAT32** (разметка **MBR** или **GPT** — прошивка UEFI при выборе файла из Setup видит только FAT32) и распакуйте архив **прямо в корень** без вложенной папки.
4. Добавьте `omb-secureboot.cer` (или `.esl`) в UEFI `db` через меню BIOS целевой машины (операция **Append**, см. ниже) и загрузитесь по PXE.

### Состав архива `omb-usb-cert-<sha256>.zip`

| Файл | Назначение |
| --- | --- |
| `omb-secureboot.cer` | Публичный сертификат (DER) для большинства меню BIOS (Dell, Lenovo, HP) |
| `omb-secureboot.esl` | Формат UEFI `EFI_SIGNATURE_LIST` с Owner GUID OMB (для прошивок, требующих `.esl`) |
| `omb-secureboot.pem` | Текстовый PEM для скриптов и аудита |
| `Check-OMB-SecureBoot.ps1` | Проверка `db` и резервная копия `PK`/`KEK`/`db`/`dbx` (`-Backup`) из-под Windows |
| `README.txt` | Шпаргалка по записи на флешку FAT32 и добавлению в BIOS по платформам |

### Подготовка USB-флешки (FAT32, MBR или GPT)

- **Windows:**
  - Проводник: правый клик по флешке → «Форматировать» → файловая система **FAT32** → Начать.
  - Если флешка больше 32 ГБ и Проводник не предлагает FAT32, выполните в командной строке от администратора: `diskpart` → `list disk` → `select disk N` → `clean` → `convert gpt` → `create partition primary size=1024` → `format fs=fat32 quick` → `assign`.
  - Распакуйте ZIP-архив прямо в корень флешки (например, `E:\omb-secureboot.cer`).
- **macOS:**
  - «Дисковая утилита»: выберите флешку → «Стереть» → формат **MS-DOS (FAT)**, схема **GUID (GPT)** или **MBR**.
  - Или через Терминал: `diskutil list` → `diskutil eraseDisk FAT32 OMBUSB MBRFormat /dev/diskN`, затем `unzip omb-usb-cert-*.zip -d /Volumes/OMBUSB/` и безопасное извлечение.
- **Linux:**
  - Найдите устройство: `lsblk -o NAME,SIZE,MODEL,TRAN`.
  - Отформатируйте в FAT32: `sudo wipefs -a /dev/sdX && echo ',,0c,*' | sudo sfdisk /dev/sdX && sudo mkfs.vfat -F 32 -n OMBUSB /dev/sdX1`.
  - Смонтируйте и распакуйте в корень: `sudo mount /dev/sdX1 /mnt && sudo unzip omb-usb-cert-*.zip -d /mnt && sudo umount /mnt`.

## Способ 3. Собственный сертификат Secure Boot OMB

Если в организации нельзя или нежелательно включать сторонний **Microsoft UEFI CA**, откройте [Система → Сертификаты](/certificates) и настройте собственный сертификат:

1. Выпустите самоподписанный сертификат RSA-3072, создайте CSR для корпоративного УЦ или импортируйте готовую пару сертификата и закрытого ключа.
2. OMB автоматически добавит вторую подпись (dual-sign) к загрузчикам TFTP (`shimx64.efi`, `ipxe.efi`, `snponly.efi`, `wimboot`, `ubuntu/bootx64.efi`), сохранив исходные подписи Microsoft / iPXE и резервные копии оригиналов.
3. Скачайте лёгкий комплект для флешки в [Библиотека → USB-носители](/usb) (или на `/certificates`) и добавьте (*Append*) `omb-secureboot.cer` в UEFI `db` целевых машин через BIOS Setup.
4. Для подписи сторонних EFI-файлов активным сертификатом OMB используйте консольную команду:

```bash
sudo omb sb-sign /path/to/file.efi -o /path/to/file-signed.efi
```

### Перевыпуск, переподпись и архив сертификатов

- При перевыпуске (генерации, завершении CSR или импорте) все управляемые загрузчики TFTP переподписываются автоматически поверх чистых заводских эталонов (старая подпись OMB не накапливается). На ноутбуках без Microsoft 3rd-party CA потребуется добавить в `db` новый `.cer`.
- Кнопка **Переподписать все** используется, если загрузчики в `/srv/omb/tftp/` обновились пакетом `.deb`.
- Прежние сертификаты сохраняются в **Архиве сертификатов** (в таблице `omb_control.secure_boot_certs` с зашифрованным ключом) — оттуда можно скачать `.cer`, откатиться на прежний сертификат с автоматической переподписью загрузчиков или безвозвратно удалить запись.

### Добавление сертификата на ноутбуки и ПК (Dell, Lenovo, HP, ASUS/MSI)

При заводских ключах `PK`/`KEK` добавить свой сертификат `omb-secureboot.cer` в `db` можно **только через меню BIOS**: включённый или отключённый Secure Boot не снимает защиту `db` от записи из WinPE или Windows. Отключение Secure Boot позволяет лишь грузиться по PXE без каких-либо сертификатов, если оставить Secure Boot выключенным.

Заводские ключи Windows должны остаться в `db` — всегда выбирайте **Append** (добавить), а не **Replace** (заменить). Перед изменением сохраните текущие переменные `PK`/`KEK`/`db`/`dbx` скриптом `Check-OMB-SecureBoot.ps1 -Backup` из скачанного комплекта ZIP и убедитесь, что у вас есть ключ восстановления BitLocker.

- **Dell (Latitude / Precision):** BIOS (`F2`) → Secure Boot → Expert Key Management → `Custom Mode: On` (при выключении `Custom Mode` изменения сбрасываются) → `db` → **Append from File** → `omb-secureboot.cer`. Убедитесь, что `Secure Boot: Enabled`, сохраните и загрузитесь по PXE (`F12`).
- **Lenovo (ThinkPad / ThinkCentre):** BIOS (`F1`) → Security → Secure Boot → Key Management → **Authorized Signature Database (DB)** → **Enroll DB** (на части моделей: `Custom Mode` → `db` → **Append**) → выберите флешку и `omb-secureboot.cer` (не `._omb-secureboot.cer`, если флешка готовилась на macOS). Включать `Custom Mode` заранее на ThinkPad не требуется. Не нажимайте **Restore Factory Keys** после добавления — это сотрёт ключ.
- **HP (EliteBook / ProBook):** BIOS (`F10`) → Advanced → Secure Boot Configuration → пользовательский режим / Import Custom Secure Boot keys → **Append `db`** → `omb-secureboot.cer`. Сохраните настройки и запустите PXE-загрузку (`F9`).
- **ASUS / MSI / Прочие UEFI:** Security / Boot → Secure Boot → Key Management → режим **Custom** → Authorized Signatures (`db`) → **Append / Update** → формат `Public Key Certificate` или `EFI Signature List` → выберите `omb-secureboot.cer` или `omb-secureboot.esl`.

#### Окно `GUID Setting` (`SignatureOwner GUID`) на Lenovo ThinkPad

При добавлении сырого `.cer` прошивка ThinkPad показывает диалог **GUID Setting** (`SignatureOwner GUID`). В нём достаточно **просто нажать Enter** (оставить поле пустым / с нулями) либо при желании указать `Owner GUID` из [Система → Сертификаты](/certificates) (`README.txt` в архиве) или любой валидный GUID.

- **Зачем BIOS его спрашивает:** по спецификации UEFI каждая запись `EFI_SIGNATURE_DATA` в `db` состоит из двух полей — идентификатора владельца `SignatureOwner` (16-байтный GUID) и самого сертификата. В упакованном `.esl` этот GUID уже зашит, а при импорте голого `.cer` часть прошивок подставляет его молча, тогда как Lenovo выводит поле оператору.
- **На что влияет:** только на административную метку в NVRAM (отображается при просмотре/удалении записей `db` в BIOS и через `Get-SecureBootUEFI db` / `efi-readvar`). Одинаковый GUID на всех машинах — штатная практика UEFI (так же хранятся ключи Microsoft).
- **На что НЕ влияет:** `SignatureOwner GUID` никогда не передаётся по сети, не участвует в криптографической проверке подписи, не влияет на индивидуальную отдачу загрузок ноутбукам в OMB и не создаёт коллизий или обхода безопасности.

После добавления и сохранения настроек (**F10**) проверьте сетевую загрузку (**F12** → `PXE IPv4`) с включённым Secure Boot, а из-под Windows можно дополнительно проверить наличие сертификата в `db` скриптом из комплекта `/usb`:

```powershell
powershell -ExecutionPolicy Bypass -File .\Check-OMB-SecureBoot.ps1
```
