---
slug: services-and-databases
section: architecture
order: 10
title: Службы, Unix-сокеты и базы данных
summary: "Как устроен OMB внутри: семь systemd-юнитов, разделение привилегий, локальные Unix-сокеты и три изолированные базы PostgreSQL."
keywords: [архитектура, systemd, postgresql, сокеты, omb-control, omb-boot, omb-images, omb-agent, dnsmasq]
---

OMB работает на одном сервере Ubuntu Server без контейнеров и без внешних брокеров. Система разделена на службы с минимально необходимыми правами, чтобы веб-интерфейс никогда не выполнял привилегированные операции напрямую.

## Службы systemd

| Служба | Учётная запись | Точка входа | Зона ответственности |
| --- | --- | --- | --- |
| `omb-control.service` | `omb-control` (`CAP_NET_BIND_SERVICE`) | HTTPS `:443` (или `:8443`), SFTP `:2022` | Веб-панель, пользователи, 2FA, AD/LDAP, Keycloak, черновик меню, аудит, встроенная Wiki, SFTP (`/iso`, `/os-drivers`) |
| `omb-boot.service` | `omb-boot` | HTTP `:8080` | Отдача `menu.ipxe`, ассетов, Autoinstall и пакетов ПО (`/boot/software/...`), инъекция драйверов ОС (`offlineServicing` / `X:\omb-drv.cmd`) и `OMBReport`, журнал загрузок, режим обслуживания |
| `omb-images.service` | `omb-images` | Unix-сокет | Каталог ISO и локальных папок (`local_dir`), авторескан, потоковая загрузка (до 32 ГиБ), миграция ISO, индексация SHA-256 |
| `omb-agent.service` | `root` (`ProtectSystem=strict`) | Unix-сокет | Единственная привилегированная рабочая служба: `dnsmasq` и `autoexec.ipxe`, SMB/NFS/локальные папки, сборка `boot.wim`, `/var/lib/omb/os-drivers` и `/var/lib/omb/software`, подпись Secure Boot, Samba (`omb-custom.d`), смена порта HTTPS, NAT и NTP |
| `omb-dnsmasq.service` | `dnsmasq` | UDP `67`, `69`, `4011` | Full DHCP или Proxy DHCP, раздача TFTP (`autoexec.ipxe`, загрузчики) и правила драйверов по MAC |
| `omb-winiso@.service` | `root` (oneshot) | Запускается агентом | Подготовка и `mount -o loop,ro` образов Windows/Strelec в `/mnt/omb-iso/profiles/<id>` |
| `omb-update.service` + `.socket` | `root` | `/run/omb-update/update.sock` | Установка подписанных офлайн-обновлений из веб-панели с откатом |

Кроме юнитов OMB на сервере работают системные `postgresql` и `smbd` (Samba раздаёт загрузочную RO-шару `[ombwinpe]`, а также `[iso]`, `[os-drivers]`, `[software]` и пользовательские `/etc/samba/omb-custom.d/*.conf`).

> [!IMPORTANT]
> Остановка `omb-control` не прерывает сетевую загрузку: за выдачу опубликованного меню и образов клиентам отвечают `omb-boot`, `omb-dnsmasq` и `smbd`.

## Внутренняя связь через Unix-сокеты

Службы общаются по HTTP поверх локальных Unix-сокетов без открытия лишних TCP-портов:

| Сокет | Владелец | Кто подключается и зачем |
| --- | --- | --- |
| `/run/omb/agent.sock` | `omb-agent` | `omb-control` и `omb-images` — сеть, монтирование SMB/NFS/локальных папок, WinPE, `os-drivers`, Samba, порт HTTPS, NTP, метрики сессий |
| `/run/omb-boot/control.sock` | `omb-boot` | `omb-control` — публикация/откат `menu.ipxe`, политики, журнал HTTP, `local_boot` и чтение `OMBReport` |
| `/run/omb-images/images.sock` | `omb-images` | `omb-control` — каталог хранилищ и ISO, сканирование, загрузка, удаление и миграция |
| `/run/omb-update/update.sock` | `omb-update.socket` | `omb-control` — запуск офлайн-обновлений из веб-интерфейса |

## Три изолированные базы PostgreSQL

Все базы подключаются локально через peer-аутентификацию, без паролей в файлах окружения:

1. **`omb_control`** (роль `omb-control`) — пользователи, сессии, политика паролей, TOTP 2FA и доверенные браузеры, интеграции AD/LDAP и Keycloak, черновик и версии меню, загрузки и история их ревизий, профили Windows, кастомные WinPE и источники Ubuntu, файлы ответов и история проверок, библиотека пост-скриптов (`post_scripts`), репозиторий ПО (`software_packages`), драйверы WinPE и драйверы ОС по модели (`os_driver_packs`), сертификаты Secure Boot (`secure_boot_certs`), книга машин (`machines`, `machine_macs`, `mac_overrides`, политика внимания) и правила префиксов MAC, блокировки обслуживания, системные события, настройки файлового сервера и аудит.
2. **`omb_images`** (роль `omb-images`, 3 таблицы) — подключённые хранилища (`storages`: `local`, `local_dir`, `smb`, `nfs`), найденные файлы образов (`images`) и расписание фоновых задач (`catalog_settings`).
3. **`omb_boot`** (роль `omb-boot`) — журнал сетевых запросов клиентов (`boot_events`), пометки загрузки с диска (`machine_local_boot`), одноразовые токены (`install_report_tokens`) и структурированные отчёты первого запуска ОС (`install_reports`).

## Утилиты командной строки

Помимо сетевых служб в поставку входят консольные утилиты в `/usr/local/bin/`:

- `omb` — единый CLI (`status`, `reset-password`, `reset-2fa`, `channel`, `update`, `relocate-data`, `samba-reload`, `sb-sign`, `uninstall`).
- `omb-setup` — мастер первичной настройки (выбор порта HTTPS, `--data-dir`, создание БД и первого администратора).
- `omb-controlctl` — создание администратора (`create-admin`), сброс пароля (`reset-password`) и сброс 2FA (`reset-2fa`).
- `omb-agentctl`, `omb-imagesctl`, `omb-winiso-prepare` — служебные инструменты диагностики и подготовки профилей.

## Быстрая проверка состояния

```bash
systemctl is-active omb-control omb-boot omb-images omb-agent omb-dnsmasq postgresql smbd
ss -xl | grep /run/omb
```
