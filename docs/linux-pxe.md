# Linux-дистрибутивы и Live-образы по PXE (`linux_iso`)

[English version](en/linux-pxe.md)

Помимо профилей Windows (`wimboot`) и Ubuntu Desktop (`ubuntu_iso` / `casper`, см. [ubuntu-desktop-pxe.md](ubuntu-desktop-pxe.md)), OMB реализует единый Linux-конвейер **`linux_iso`**, поддерживающий **4 семейства дистрибутивов** (Legacy BIOS и UEFI с Secure Boot) без дублирования ISO на диске и без загрузки всего DVD в оперативную память клиента.

---

## 1. Как устроен конвейер `linux_iso`

1. **Подготовка в `omb-agent`:** при проверке и подготовке ISO ядро (`vmlinuz`), `initrd` и (при наличии) `bootx64.efi` извлекаются в `/srv/omb/tftp/linux-sources/<id>/<sha256>/`, а сам ISO монтируется read-only в **`/mnt/omb-linux/<id>`** и отдаётся `omb-boot` по HTTP (`/assets/linux-repo/<id>/<sha256>/...`).
2. **Secure Boot:** при публикации меню `omb-control` автоматически доподписывает `bootx64.efi` (`shim`) дистрибутива активным сертификатом UEFI CA OMB (если он настроен в **Система → Сертификаты**) через `secureboot.SignPEAppend` и сохраняет подписанную копию в `/srv/omb/tftp/linux-shim/<id>/<sha256>/`.
3. **Защита данных и миграция:** источники `linux_sources` поддерживают проверку SHA-256, защиту от удаления используемых ISO, бесшовное перемещение ISO между хранилищами и режим обслуживания (`Maintenance / Drain`).

---

## 2. Поддерживаемые семейства и особенности

| Семейство | Дистрибутивы | Какие ISO нужны | Скрипт установки | Пост-установка |
| --- | --- | --- | --- | --- |
| **Debian** (`debian_netboot` + `debian_repo`) | Debian 12 (`bookworm`), Debian 13 (`trixie`) | Загрузочный `mini.iso` + локальный `DVD-1.iso` / `netinst.iso` (офлайн) или внешнее HTTP-зеркало | **Preseed** (`preseed.cfg`) | `OMBReport` + `/software` + `local_boot` |
| **Сервисные Live Linux** (`live_*`) | SystemRescue, Clonezilla Live, GParted Live, Debian Live | Один официальный ISO | Не требуется | `IsService = true` (возврат в PXE-меню после перезагрузки) |
| **RHEL-семейство** (`rhel_anaconda`) | Rocky Linux, AlmaLinux, Fedora, CentOS Stream | Один ISO (`DVD`/`minimal` для офлайн `inst.repo` или `boot.iso` + зеркало) | **Kickstart** (`ks.cfg`) | `OMBReport` + `/software` + `local_boot` |
| **Российские дистрибутивы** | **РЕД ОС**, **Astra Linux 1.7 / 1.8**, **ALT Linux** (Сервер / Рабочая станция) | Один установочный ISO | РЕД ОС — **Kickstart**, Astra — **Preseed**, ALT — **Alterator** (`autoinstall.scm`) | РЕД ОС и Astra — `OMBReport` + `/software` + `local_boot`; ALT — `propagator` + `autoinstall.scm` |

### Практические замечания по семействам

- **Debian 12 / 13:** загрузите `debian-*-mini.iso` (содержит `debian-installer` и `shim` внутри `efi.img`) и, для офлайн-установки без интернета, `DVD-1.iso` или `netinst.iso` той же ветки. На форме `/installations/new` в блоке **«Источник пакетов»** укажите локальный ISO-репозиторий либо зеркало (`mirror.example.invalid/debian`). Для локального `DVD-1.iso` `omb-boot` автоматически добавляет `debian-installer/allow_unauthenticated true` (так как в официальном DVD нет `Release.gpg`).
- **Сервисные Live Linux:** `squashfs` отдаётся по HTTP (`archiso_http_srv=` для SystemRescue, `boot=live fetch=.../filesystem.squashfs` для Clonezilla / GParted / Debian Live). В карточке **«Дополнительно → Параметры ядра»** доступны быстрые флаги (`copytoram` / `toram`, `setkmap=us`, `nofirewall`, `dostartx`, `locales=en_US.UTF-8`, `nomodeset`, `console=ttyS0,115200`).
- **RHEL-семейство и РЕД ОС:** установщик Anaconda получает `inst.repo=http://.../assets/linux-repo/...` и `inst.ks=http://.../boot/linux/.../ks.cfg`. Доступны быстрые флаги `inst.text`, `inst.vnc`, `inst.sshd`, `inst.graphical`.
- **Astra Linux 1.7 / 1.8:** работает из одного установочного ISO; при выдаче `preseed.cfg` `omb-boot` автоматически добавляет `astra-license/license=true` и `debian-installer/allow_unauthenticated=true`.
- **ALT Linux:** работает из одного ISO через `propagator` по HTTP (`automatic=method:http,network:dhcp,server:...,directory:/assets/linux-repo/... stagename=altinst`) с опциональным профилем Alterator (`ai curl=.../autoinstall.scm`).

---

## 3. Редактор скриптов Linux и пост-установка

- **Библиотека `/answers?tab=linux`:** встроенный редактор **CodeMirror 6** (`/linux-answers/new`, `/linux-answers/{id}`), 8 стартовых шаблонов (3 Preseed, 3 Kickstart, 2 Alterator), загрузка готовых `.cfg` / `.ks` / `.scm` (до 256 КиБ), автоматическая пометка **«стирает диск»**, история версий с построчным diff и откатом (`script_revisions`) и накопительный счётчик **«Применения»** (`omb_boot.answer_script_stats`).
- **Автоматическая пост-установка (`omb-install-report.service`):** при отдаче `preseed.cfg` или `ks.cfg` `omb-boot` на лету внедряет вызов `/boot/linux-postinstall.sh?token=<token>` (или секцию `%post`), который устанавливает в целевую ОС одноразовый systemd-юнит `omb-install-report.service` и отправляет `POST /boot/linux-stage` (`stage=done`) для включения защиты `local_boot`. После первого запуска ОС юнит собирает инвентаризацию оборудования (включая `S/N` батареи из `/sys/class/power_supply/*`), выполняет привязанные пакеты и наборы ПО `/software` (с ОС `Ubuntu` или `Любая`), отправляет `OMBReport` и самоудаляется.
