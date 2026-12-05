---
slug: secure-boot
section: infra
order: 10
title: Secure Boot, iPXE shim 16.1 и ключи UEFI CA
summary: Как работает сетевая загрузка с включённым Secure Boot, почему нужна подпись Microsoft UEFI CA 2011/2023 и как включить её через SCCM или USB-флешку.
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

Если на ноутбуках нельзя или нежелательно включать сторонний **Microsoft UEFI CA**, используйте лёгкий комплект сертификатов в [Библиотека → USB-носители](/usb) (~6 КБ, без образов WinPE и без кэша на сервере):

1. Настройте собственный сертификат в [Система → Сертификаты](/certificates).
2. Откройте [Библиотека → USB-носители](/usb) и скачайте `omb-usb-cert-<sha256>.zip` (содержит `omb-secureboot.cer`, `omb-secureboot.esl`, `omb-secureboot.pem`, `Check-OMB-SecureBoot.ps1` и `README.txt`) либо отдельные `.cer`/`.esl`.
3. Подготовьте флешку в **FAT32** (разметка **MBR** или **GPT** — инструкции для **Windows**, **macOS** и **Linux** есть прямо на странице `/usb`) и распакуйте архив в корень флешки.
4. Добавьте `omb-secureboot.cer` в UEFI `db` через меню BIOS целевой машины (операция **Append**, см. ниже) и загрузитесь по PXE.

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

### Добавление сертификата на ноутбуки (Dell, Lenovo, HP)

При заводских ключах `PK`/`KEK` добавить свой сертификат `omb-secureboot.cer` в `db` можно **только через меню BIOS**: включённый или отключённый Secure Boot не снимает защиту `db` от записи из WinPE или Windows. Отключение Secure Boot позволяет лишь запустить саму флешку `/usb`, если прошивка отклоняет оба её загрузчика (`PCA 2011` и `UEFI CA 2023`) либо в `db` отсутствуют ключи Microsoft (например, чтобы включить WMI-опцию Microsoft UEFI CA), а также позволяет грузиться по PXE без каких-либо сертификатов, если оставить Secure Boot выключенным.

Заводские ключи Windows должны остаться в `db` — всегда выбирайте **Append** (добавить), а не **Replace** (заменить). Перед изменением сохраните текущие переменные `PK`/`KEK`/`db`/`dbx` скриптом `Check-OMB-SecureBoot.ps1 -Backup` из скачанного комплекта ZIP и убедитесь, что у вас есть ключ восстановления BitLocker.

- **Dell (Latitude / Precision):** BIOS → Secure Boot → Expert Key Management → `Custom Mode: On` → `db` → **Append from File** → `omb-secureboot.cer`.
- **Lenovo (ThinkPad / ThinkCentre):** BIOS → Security → Secure Boot → Key Management / Custom Mode → `db` → **Append** → `omb-secureboot.cer`.
- **HP (EliteBook / ProBook):** BIOS → Advanced → Secure Boot Configuration → Import Custom Secure Boot keys / Append `db` → `omb-secureboot.cer`.

После добавления загрузитесь с [флешки WinPE](/usb) — утилита `omb-sbcheck.exe` проверит `db` и выведет подтверждение готовности:

```text
Manufacturer:    LENOVO
Model:           21HM002CRT (ThinkPad T14 Gen 4)
Secure Boot:     on
OMB certificate: installed in db (sha256: <8 символов>)
This laptop is ready for oh my boot_ PXE with Secure Boot.
```
