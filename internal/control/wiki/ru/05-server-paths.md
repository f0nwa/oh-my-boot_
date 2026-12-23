---
slug: server-paths
section: architecture
order: 30
title: Карта каталогов и портов сервера
summary: Где на сервере хранятся конфигурации, ключи, образы ISO, загрузочные файлы TFTP, журналы и какие сетевые порты использует OMB.
keywords: [пути, каталоги, порты, /etc/omb, /srv/omb, /var/lib, /mnt, файрвол]
---

Справочник файловой структуры и сетевых портов сервера OMB для администрирования, резервного копирования и настройки межсетевого экрана.

## Основные каталоги сервера

| Путь | Назначение | Кто пишет |
| --- | --- | --- |
| `/usr/bin/omb*` | Исполняемые файлы служб и утилит OMB (при ручной сборке — `/usr/local/bin/omb-*`) | Пакет `omb` (`.deb`) |
| `/usr/lib/systemd/system/omb-*.service` | Юниты systemd служб OMB | Пакет `omb` (`.deb`) |
| `/usr/share/omb/` | Шаблоны `windows-profiles/` и метаданные выпуска `release.json` | Пакет `omb` (`.deb`) |
| `/etc/omb/` | Конфигурации служб (`boot.env`, `control.env`, `images.env`, `dnsmasq.conf`), ключ шифрования `secrets.key` (`0600`), `omb-iso-password`, `samba-usermap.conf`, учётные данные `smb/` и `nfs/`, шаблон `windows-profiles/omb-setup.cmd.in` | Администратор / `omb-agent` |
| `/var/lib/omb/` | Единый проходной корень данных OMB (`root:root 0755`) | Пакет `omb` (`.deb`) |
| `/var/lib/omb/agent/` | Состояние сети, драйверы WinPE (`drivers/`), сертификаты Secure Boot (`secure-boot/`) (`root:omb-control 0750`) | `omb-agent` |
| `/var/lib/omb/control/` | TLS-сертификат и приватный ключ веб-панели (`control.crt`, `control.key` `0600`, `omb-control:omb-control 0700`) | Администратор |
| `/var/lib/omb/boot/` | Опубликованное `menu.ipxe`, политики `access.json`, `maintenance.json`, `after-install.json`, `os-drivers-policy.json`, `software-policy.json`, `linux-installations.json`, `journal.json` (`omb-boot:omb-control 0750`) | `omb-boot` |
| `/var/lib/omb/dhcp/hosts` | Индивидуальные правила драйверов UEFI по MAC/OUI и `<mac>,ignore` (`root:omb-control 0755`) | `omb-agent` |
| `/var/lib/omb/images/iso/` | Локальное хранилище образов ISO — корень шары SMB `[iso]` и SFTP `/iso` (`root:omb-images 2770`) | `omb-images`, `omb-control`, `smbd` |
| `/var/lib/omb/os-drivers/` | Драйверы целевой ОС Windows по моделям (`_common`, `<slug>`) — корень шары SMB `[os-drivers]` и SFTP `/os-drivers` (`root:omb-images 2775`) | `omb-agent`, `omb-control`, `smbd` |
| `/var/lib/omb/software/` | Репозиторий ПО и файлов для пост-установки (`<slug>/`) — корень шары SMB `[software]` (`root:omb-images 2775`) | `omb-agent`, `omb-control`, `smbd` |
| `/var/lib/omb/deployment/` | Состояние пакетного развёртывания: `COMMIT`, `PACKAGE`, `PACKAGE_SHA256`, `CHANNEL`, `current.deb` (`root:root 0755`) | `offline-deploy.sh` |
| `/var/lib/omb/ubuntu-registry/` | Реестр проверенных источников Ubuntu (`root:root 0755`) | `omb-agent` |
| `/var/lib/omb/update/` | Рабочий каталог службы веб-обновления `omb-update` (`root:root 0700`) | `omb-update` |
| `/srv/omb/tftp/` | Корень TFTP и HTTP-файлов (`root:root 0755`): `ipxeboot/` (вкл. `autoexec.ipxe`), `windows/wimboot`, `windows-profiles/`, `windows-answers/`, `windows-driver-wims/`, `ubuntu-sources/`, `ubuntu-autoinstall/`, `memtest/`, `linux-sources/`, `linux-shim/` | `omb-agent`, `omb-boot` |
| `/var/lib/omb/windows-driver-configs/` | Конфигурации WinPE для Windows и Strelec (`root:omb-control 0750`). Скрипты `omb-setup.cmd` выдаёт `omb-boot` по HTTP в PXE-подсети | `omb-agent` |
| `/mnt/omb-smb/<ключ>`, `/mnt/omb-nfs/<ключ>`, `/mnt/omb-local/<ключ>` | Точки монтирования сетевых хранилищ (`*-upload/<ключ>` для записи) и локальных папок хоста | `omb-agent` |
| `/mnt/omb-iso/profiles/<id>`, `/mnt/omb-iso/profiles/os-drivers` и `/mnt/omb-linux/<id>` | Loopback RO-монтирования ISO Windows/Strelec (`omb-winiso@`), RO bind-mount драйверов ОС (`systemd`) для шары `[ombwinpe]` и RO loop-монтирования Linux ISO для `/assets/linux-repo/` | `omb-winiso@`, `omb-agent`, `systemd` |
| `/var/backups/omb/` | Резервные копии перед офлайн-обновлениями (бинарники, конфиги, дампы БД) | `offline-deploy.sh` |

> [!WARNING]
> Файл `/etc/omb/secrets.key` (32 байта / 64 hex-символа, права `0600 omb-control:omb-control`) шифрует секреты интеграций AD/LDAP, Keycloak, закрытые ключи сертификатов Secure Boot, секреты почтового коннектора (EWS/SMTP), токены и HMAC-секреты API-коннектора устройств, а также TOTP-ключи 2FA (AES-256-GCM). Обязательно включайте `/etc/omb/` в резервную копию — при утере ключа придётся пересохранить секреты интеграций, перевыпустить или переимпортировать ключи Secure Boot и сбросить 2FA пользователям.

## Сетевые порты

| Порт и протокол | Служба | Кому нужен доступ |
| --- | --- | --- |
| TCP `443` / `8443` (настраивается) | `omb-control` | Сеть управления — веб-интерфейс администраторов и операторов (HTTPS); меняется на странице **Система → Обзор** (карточка «Службы») или в `/etc/omb/control.env` |
| TCP `8080` | `omb-boot` | Загрузочная PXE-сеть — выдача `menu.ipxe`, ассетов, `boot.wim`, ISO Ubuntu и Autoinstall, Linux (`/assets/linux*`, `/boot/linux/*`), Memtest86+ и `/boot/software/*` |
| UDP `67` | `omb-dnsmasq` | Загрузочная PXE-сеть — DHCP-сервер (в режиме Full DHCP) |
| UDP `4011` | `omb-dnsmasq` | Загрузочная PXE-сеть — Proxy DHCP |
| UDP `69` | `omb-dnsmasq` | Загрузочная PXE-сеть — TFTP (`undionly.kpxe`, `ipxe-shim.efi`, `ipxe.efi`, `snponly.efi`) |
| TCP `445` | `smbd` | Загрузочная PXE-сеть для RO-шары `[ombwinpe]` (ограничено `hosts allow`) и сеть управления для шар `[iso]`, `[os-drivers]`, `[software]` (если включены) |
| TCP `2022` (настраивается) | `omb-control` | Сеть управления — встроенный SFTPv3-сервер для загрузки ISO (если включён) |

## Ограничения `omb-agent.service`

Служба `omb-agent` работает под `root`, но изолирована параметром systemd `ProtectSystem=strict` с явным белым списком каталогов для записи (`ReadWritePaths`). При ручном развёртывании каталоги `/etc/omb`, `/etc/omb/winiso`, `/mnt/omb-smb`, `/mnt/omb-smb-upload`, `/mnt/omb-local`, `/mnt/omb-iso/profiles`, `/mnt/omb-linux`, `/srv/omb/tftp/linux-sources` и подкаталоги `/srv/omb/tftp/windows-*` должны существовать до первого запуска агента. При установке через пакет `.deb` они создаются автоматически.

## Вынос данных на другой диск и локальные папки

Если системный диск ограничен, тяжёлые каталоги OMB (`iso`, `tftp`, `drivers`, `os-drivers`, `uefica-usb`) можно разместить на отдельном смонтированном диске (например, `/data/omb`) через управляемые bind-mount юниты systemd:

- **При первичной установке:** мастер `omb-setup` автоматически предлагает обнаруженный дополнительный раздел (или флаг `--data-dir /data/omb`).
- **На уже установленном сервере или OVA/QCOW2:** выполните `sudo omb relocate-data /data/omb`. Команда проверяет свободное место, останавливает службы, копирует данные с проверкой целостности, включает bind-mount юниты с `RequiresMountsFor=` и при сбое откатывает изменения. Старые файлы сохраняются до `sudo omb relocate-data --cleanup-old`; состояние показывает `omb relocate-data --status`.
- **Дополнительные локальные каталоги:** на странице **Библиотека → Хранилища** (`/storages`) в меню **Подключить хранилище ▾ → Локальная папка** можно подключить любую смонтированную папку хоста (монтируется в `/mnt/omb-local/<key>` без перезапуска служб, с автоопределением `ro`/`rw`). При удалении такого хранилища исходные файлы на диске хоста не удаляются.

## Пользовательские шары Samba (`/etc/samba/omb-custom.d/`)

Основной `/etc/samba/smb.conf` генерируется `omb-agent`. Чтобы добавить собственные шары Samba, которые не затираются при обновлениях и смене настроек сети:

- Создайте файл `*.conf` в `/etc/samba/omb-custom.d/` (например, `10-win.conf`) и примените его командой `sudo omb samba-reload`.
- Секции `[global]`, `[ombwinpe]`, `[ombisos]`, `[iso]`, `[os-drivers]`, `[software]` и вложенные директивы `include` в пользовательских файлах запрещены — служебная PXE-шара `[ombwinpe]` всегда остаётся изолированной в PXE-подсети.
- При наличии пользовательских файлов `omb-agent` автоматически добавляет IP управления в `interfaces` Samba, проверяет каждый файл через `testparm -s` и пропускает файлы с ошибками без остановки `smbd`.
