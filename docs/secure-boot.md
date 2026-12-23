# Secure Boot: почему oh my boot_ грузится без его отключения

## Коротко

На машине с включённым Secure Boot прошивка запускает только программы, подписанные доверенным ключом. Набор ключей зависит от модели и настроек BIOS: ключ Windows может присутствовать, а ключ Microsoft для сторонних загрузчиков — отсутствовать. oh my boot_ использует подписанную цепочку: перед запуском каждого исполняемого звена проверяется его подпись. Если прошивка доверяет ключу для сторонних загрузчиков, Secure Boot выключать не нужно.

Некоторые другие PXE-решения, например iVentoy, грузят машину своим неподписанным загрузчиком. Прошивка его не пропускает, и Secure Boot приходится выключать или вручную добавлять ключ на каждую машину.

## Цепочка загрузки

Как эстафета: прежде чем передать управление следующему загрузчику, проверяют его подпись.

```
Прошивка UEFI (доверяет стороннему UEFI CA 2011 или 2023)
  └─ ipxe-shim.efi        подписан Microsoft (сторонние UEFI CA 2011 и 2023)
       └─ ipxe.efi        подписан ключом проекта iPXE; ключ зашит в shim
            ├─ Windows:   wimboot      подписан ключом iPXE
            │               └─ загрузчик Windows из boot.wim — подписан Microsoft
            ├─ Ubuntu:    shim Ubuntu  подписан Microsoft
            │               └─ ядро — подписано Canonical; GRUB не используется
            ├─ Linux ISO: shim дистрибутива (bootx64.efi) — подписан Microsoft (+ автоподпись OMB при активном UEFI CA)
            │               └─ ядро дистрибутива (Debian, Live, RHEL/Fedora, РЕД ОС, Astra, ALT)
            └─ Memtest86+: memtest64.efi — автоподпись активным UEFI CA OMB при публикации меню
```

1. **Прошивка → shim.** Машина в режиме UEFI получает от сервера по сети `ipxeboot/x86_64-sb/ipxe-shim.efi` (`sb` значит Secure Boot). Это маленький загрузчик-посредник из официальной сборки iPXE, подписанный Microsoft. Прошивка проверяет подпись своим ключом Microsoft и запускает его.
2. **shim → iPXE.** Внутри shim зашит сертификат проекта iPXE («iPXE Secure Boot CA»). shim загружает соседний `ipxe.efi`, проверяет, что он подписан этим ключом, и запускает. Дальше работает iPXE: показывает меню и скачивает файлы установки по HTTP.
3. **iPXE → Windows.** Для установки Windows iPXE запускает wimboot (`windows/wimboot`, версия 2.9.0), тоже подписанный ключом iPXE. wimboot подставляет в память boot.wim и запускает из него загрузчик Windows, подписанный самой Microsoft.
4. **iPXE → Ubuntu.** iPXE скачивает ядро и `initrd`, а командой `shim` подключает подписанный Microsoft загрузчик Ubuntu (`ubuntu/bootx64.efi`) для проверки ядра при Secure Boot. Затем iPXE запускает ядро. В текущем пункте меню GRUB не используется. Если Secure Boot выключен, команда `shim` ничего не делает и не мешает.
5. **iPXE → Единый Linux-конвейер (`linux_iso`) и Memtest86+.** Для дистрибутивов Linux (`Debian`, сервисные Live Linux, `RHEL`/`Rocky`/`AlmaLinux`/`Fedora`, `РЕД ОС`, `Astra Linux`, `ALT Linux`) iPXE передаёт подписанный `bootx64.efi` дистрибутива командой `shim`; если в `Система → Сертификаты` активен собственный сертификат UEFI CA OMB, `omb-control` при публикации меню автоматически доподписывает `bootx64.efi` (`secureboot.SignPEAppend`) и выкладывает в `/srv/omb/tftp/linux-shim/<id>/<sha>/bootx64.efi`. Для `Memtest86+` аналогично автоматически подписывается `memtest64.efi` в `/srv/omb/tftp/memtest/<id>/<digest>/`.

### Кто принимает решение о запуске

```mermaid
flowchart TD
    A[PXE-сервер: передаёт ipxe-shim.efi по TFTP] --> B{Прошивка: подпись shim<br/>разрешена в db и не запрещена в dbx?}
    B -->|Нет| X[Отказ до запуска shim:<br/>меню не появится]
    B -->|Да: сторонний CA 2011 или 2023| C{Запущенный shim: подпись ipxe.efi<br/>подходит встроенному сертификату iPXE?}
    C -->|Нет| Y[Отказ до запуска iPXE:<br/>меню не появится]
    C -->|Да| D[iPXE: получает меню по HTTP]
```

| Шаг | Кто проверяет | Чем проверяет | Если проверка не пройдена |
|---|---|---|---|
| Первый EFI-файл `ipxe-shim.efi` | Прошивка ноутбука | Её `db` и `dbx`; у нашего shim две альтернативные подписи сторонних Microsoft UEFI CA 2011/2023 | shim не запускается, даже если TFTP передал файл |
| `ipxe.efi` | Уже запущенный iPXE shim | Публичным сертификатом iPXE, встроенным в shim | iPXE не запускается; добавление сертификата только в shim не исправляет отказ на предыдущем шаге |
| Windows, Ubuntu, Linux ISO или Memtest86+ из меню | Загрузчики соответствующей ветки | Для `wimboot` — цепочка iPXE; для Ubuntu и `linux_iso` — подписанный `shim` дистрибутива (с автоподписью UEFI CA OMB при её наличии); для `Memtest86+` — автоподписанный `memtest64.efi` | Сбой возникает после появления меню; точное сообщение зависит от этапа |

`db` — список разрешённых сертификатов и хешей, `dbx` — запретов; запрет имеет приоритет. `PK` определяет владельца платформы, а `KEK` разрешает обновлять `db` и `dbx`: наличие сертификата только в `PK` или `KEK` не разрешает запуск EFI-файла. У нашего shim достаточно **одной** подходящей подписи, а не обеих сразу. Сертификат **Windows UEFI CA 2023** и сертификат для сторонних программ **Microsoft UEFI CA 2023** — разные записи: первый сам по себе не пропустит iPXE shim. [UEFI: проверка EFI-файла и базы подписей](https://uefi.org/specs/UEFI/2.10/32_Secure_Boot_and_Driver_Signing.html), [Microsoft: состав баз и назначение сертификатов](https://learn.microsoft.com/en-us/windows-hardware/manufacture/desktop/windows-secure-boot-key-creation-and-management-guidance?view=windows-11), [iPXE: порядок запуска shim и iPXE](https://ipxe.org/secboot).

Secure Boot проверяет исполняемые этапы цепочки, но **не каждый файл, полученный по сети**: получение меню, `initrd`, ISO или `boot.wim` само по себе не означает проверки всего содержимого этих файлов прошивкой. Сбой TFTP — ошибка передачи, а не отказ Secure Boot. [iPXE: роли TFTP, shim и меню](https://ipxe.org/secboot).

Сравнение этого пути с Debian shim → GRUB и с возможной прямой загрузкой WinPE через загрузчик Windows — в [схемах сетевой загрузки](secure-boot-boot-paths.md).

Машины в режиме Legacy BIOS получают `ipxeboot/x86_64/undionly.kpxe`. Secure Boot в BIOS нет, подписи там не проверяются.

## Что это значит на практике

- **В текущей схеме мы используем готовые подписанные файлы.** Собственную сборку UEFI-загрузчика можно запустить с Secure Boot, если подписать её своим закрытым ключом и добавить соответствующий сертификат в `db` прошивки каждой машины. Без этого собственную сборку прошивка отклонит. Установка своего доверия на парк потребует отдельного управления ключами и проверки всей цепочки загрузки.
- **Для Legacy BIOS свою сборку делать можно**: Secure Boot там не участвует.
- **Всё, что запускается из меню, тоже должно проходить проверку подписей.** Windows и Ubuntu в текущей цепочке подписаны; для `linux_iso` и `Memtest86+` OMB автоматически добавляет подпись активного сертификата UEFI CA при публикации меню. Для произвольной сторонней утилиты используйте `sudo omb sb-sign`; неподписанный исполняемый файл Secure Boot отклонит.
- **Драйверы, которые мы добавляем в WinPE, на загрузку не влияют.** Их проверяет уже Windows, а не прошивка.

### Модель угроз и выбор доверия

Secure Boot проверяет допустимость подписей загрузчиков, но не запрещает переустановку ОС и не заменяет контроль физического доступа, пароль BIOS и ограничения загрузки с USB/PXE. Даже при узком внутреннем доверии остающиеся ключи Windows обычно позволяют запустить подписанный установочный носитель Windows.

- **Для управляемого парка предпочтителен собственный внутренний сертификат.** Его публичную часть добавляют в `db` машин, а первый EFI-файл подписывают соответствующим закрытым ключом. Это сужает доверие к сторонним загрузчикам до нашей инфраструктуры, но требует управления ключами, развёртывания сертификата и проверки всей цепочки.
- **Доверие стороннему Microsoft UEFI CA — практичный компромисс текущей схемы OMB.** Secure Boot остаётся включённым, но прошивка допускает не только наш shim, а и другие загрузчики с подходящей подписью Microsoft, не отозванные через `dbx`. Для долгосрочной схемы с более узким доверием используйте собственный сертификат.
- **Временное отключение Secure Boot — только контролируемый сервисный сценарий.** На время отключения прошивка вообще не проверяет подписи загрузчиков, поэтому этот способ не безопаснее доверия стороннему CA. Применяйте его при контролируемом физическом доступе и включайте защиту обратно после установки.

Для сетевой карты или док-станции можно [выбрать драйвер UEFI](#как-выбрать-драйвер-uefi). Обе цепочки используют подписанный shim.

### Свои ключи и экспорт ключей ноутбука

Из Windows можно прочитать `PK`, `KEK`, `db` и `dbx`. Это публичные сертификаты, хеши и списки запретов, а не закрытые ключи, которыми подписывают EFI-файлы. В PowerShell администратора сохраните их в доступную папку:

```powershell
foreach ($name in 'PK','KEK','db','dbx') {
    $path = Join-Path $env:TEMP "secureboot-$name.bin"
    [IO.File]::WriteAllBytes($path, (Get-SecureBootUEFI -Name $name -ErrorAction Stop).Bytes)
    Write-Host $path
}
```

Для своей загрузочной цепочки можно создать отдельную пару ключей, добавить **публичный сертификат** в `db` каждого ноутбука и подписывать **закрытым ключом** первый EFI-файл на сервере. Второй этап может проверяться сертификатом, встроенным в собственную сборку shim. Если изменить нынешний shim, подписи Microsoft перестанут подходить; собственную сборку придётся подписать ключом, уже доверенным прошивкой. Сертификат внутри shim не заменяет запись в `db` для проверки самого shim. На работающей машине изменение `db` требует разрешённой процедуры в прошивке или аутентифицированного обновления; способ зависит от модели. Сохраните существующие ключи Windows и механизм обновления `db`/`dbx`. Перед изменением Secure Boot проверьте ключ восстановления BitLocker и при необходимости приостановите защиту. [Microsoft: модель ключей Secure Boot](https://learn.microsoft.com/en-us/windows-hardware/manufacture/desktop/windows-secure-boot-key-creation-and-management-guidance?view=windows-11), [Get-SecureBootUEFI](https://learn.microsoft.com/en-us/powershell/module/secureboot/get-securebootuefi), [UEFI: запись в `db`](https://uefi.org/specs/UEFI/2.10/32_Secure_Boot_and_Driver_Signing.html), [Microsoft: BitLocker и изменение баз Secure Boot](https://learn.microsoft.com/en-us/windows/security/operating-system-security/data-protection/bitlocker/bitlocker-overview-and-requirements-faq).

**Добавление и замена `db` — разные операции.** При добавлении (*Append*) старые записи остаются, и база становится `ключи Windows + ключи производителя + наш сертификат`. При замене (*Replace*) прошивка получает переданный набор вместо прежнего: если в нём только наш сертификат, Windows может перестать загружаться. Флаг `-AppendWrite` у `Set-SecureBootUEFI` задаёт добавление, но сам по себе не даёт права менять защищённую переменную: в рабочем режиме требуется аутентифицированное обновление или разрешённое действие через интерфейс прошивки. [UEFI: обновление `db`](https://uefi.org/specs/UEFI/2.10/32_Secure_Boot_and_Driver_Signing.html), [Microsoft: `-AppendWrite`](https://learn.microsoft.com/en-us/powershell/module/secureboot/set-securebootuefi).

| Производитель | Что подтверждено документацией / проверками | Что ещё проверяем |
|---|---|---|
| Dell | В руководствах некоторых Latitude есть `Append from File` и `Replace from File`; при отключении `Custom Mode` внесённые изменения сбрасываются | Названия пунктов, формат файла сертификата и сохранение записей после перезагрузки |
| Lenovo (ThinkPad) | **Проверено на реальном ThinkPad 07.12.2026:** `Security → Secure Boot → Key Management → Authorized Signature Database (DB) → Enroll DB` → выбор FAT32-флешки → `omb-secureboot.cer` (не `._omb-secureboot.cer` после macOS). Включать `Custom Mode` заранее не нужно; операция добавляет ключ без замены заводских записей; диалог **GUID Setting** (`SignatureOwner GUID`) принимает пустой `Enter`; после `F10` сетевая загрузка с включённым Secure Boot проходит успешно. `Restore Factory Keys` стирает добавленный ключ | Проверить при необходимости другие линейки (ThinkCentre) и сохранность BitLocker |

**Зачем Lenovo ThinkPad спрашивает `GUID Setting` (`SignatureOwner GUID`):** по спецификации UEFI каждая запись `EFI_SIGNATURE_DATA` в `db` содержит 16-байтный идентификатор владельца (`SignatureOwner`) и сам сертификат. В файле `.esl` этот GUID уже зашит, а при импорте сырого `.cer` прошивка ThinkPad запрашивает его у оператора (достаточно нажать **Enter** с пустым полем, либо при желании ввести `Owner GUID` из «Система → Сертификаты» / `README.txt` или любой валидный GUID). Это исключительно локальная административная метка в NVRAM: она **не передаётся по сети**, **не участвует в криптографической проверке подписи**, **не влияет на индивидуальную отдачу загрузок в OMB** и **не создаёт коллизий или обхода безопасности** (одинаковый GUID на всех машинах — штатная практика UEFI).

[Пример руководства Dell Latitude](https://www.dell.com/support/manuals/en-us/latitude-15-5590-laptop/latitude_5590_om/secure-boot-screen-options?guid=guid-10e2d556-4d8c-40f5-a192-a95aa791e1a1&lang=en-us), [документ Lenovo ThinkPad о Secure Boot](https://download.lenovo.com/pccbbs/mobiles_pdf/lenovo_thinkpad_x250_bios_security_white_paper.pdf). Эти документы подтверждают возможности **указанных моделей**, но не заменяют проверку меню конкретного Dell или Lenovo.

### Собственный сертификат Secure Boot в OMB

В панели управления (`Система → Сертификаты`) можно настроить собственный сертификат для подписи загрузчиков OMB:

- **Три способа получения:** выпустить самоподписанный сертификат RSA-3072 прямо в панели, создать запрос CSR для подписи в корпоративном УЦ или импортировать готовую пару сертификата и закрытого ключа.
- **Двойная подпись (dual-sign):** при активации OMB сохраняет оригиналы управляемых загрузчиков (`ipxeboot/x86_64-sb/shimx64.efi`, `ipxe.efi`, `snponly.efi`, `windows/wimboot`, `ubuntu/bootx64.efi`) в `/var/lib/omb/agent/secure-boot/originals` и добавляет подпись сертификатом OMB поверх существующих подписей Microsoft и iPXE. Кроме того, при каждой публикации меню активным сертификатом автоматически доподписываются публикуемые `linux-shim/<id>/<sha>/bootx64.efi` и `memtest/<id>/<digest>/memtest64.efi`. Машины с Microsoft UEFI CA и машины с сертификатом OMB в `db` продолжают загружаться одновременно. При отключении сертификата восстанавливаются исходные файлы.
- **Хранение ключа:** закрытый ключ шифруется AES-256-GCM с помощью `/etc/omb/secrets.key` и хранится только в базе `omb_control`. На стороне агента сохраняются лишь публичные метаданные (`/var/lib/omb/agent/secure-boot/state.json`).
- **Перевыпуск, переподпись и архив сертификатов:** при перевыпуске (генерации, завершении CSR или импорте новой пары) все управляемые загрузчики TFTP переподписываются автоматически поверх чистых заводских эталонов из `/var/lib/omb/agent/secure-boot/originals` (прежняя подпись OMB не накапливается); на ноутбуках без Microsoft 3rd-party CA потребуется добавить в `db` новый `.cer`. Кнопка «Переподписать все» используется, если загрузчики в `/srv/omb/tftp/` обновились пакетом `.deb`. Прежние сертификаты сохраняются в блоке «Архив сертификатов» (в таблице `omb_control.secure_boot_certs` с зашифрованным ключом) — оттуда можно скачать `.cer`, откатиться на прежний сертификат с автоматической переподписью загрузчиков или безвозвратно удалить запись.
- **Экспорт комплекта для флешки:** прямо на странице `Система → Сертификаты` (`/certificates`) можно скачать лёгкий ZIP-комплект `omb-secureboot-kit.zip` (~6 КБ, без образов WinPE и без кэша на сервере) с файлами `omb-secureboot.cer`, `omb-secureboot.esl`, `omb-secureboot.pem`, `Check-OMB-SecureBoot.ps1` и `README.txt`, либо отдельные `.cer`, `.esl` и `.pem` для добавления (*Append*) в базу `db` клиентских машин. При заводских `PK`/`KEK` запись в `db` из WinPE/Windows невозможна даже при отключённом Secure Boot — сертификат добавляется вручную операцией *Append* в BIOS.
- **Подпись произвольных EFI-файлов из консоли:**

```bash
sudo omb sb-sign /path/to/loader.efi -o /path/to/loader-signed.efi
# или перезапись файла на месте:
sudo omb sb-sign /path/to/loader.efi
```

Команда добавляет подпись активным сертификатом OMB с сохранением прежних подписей и сразу проверяет валидность результата.

## Если машина не загружается

### Как это выглядит

На экране машины после строк про скачивание загрузчика:

```
NBP file downloaded successfully.
BdsDxe: failed to load Boot0001 "UEFI PXEv4 ..." : Access Denied
```

После этого машина пробует загрузку по IPv6 или со следующего устройства, а наше меню не появляется. На других моделях вместо «Access Denied» пишут «Security Violation» или «Image authorization failed».

На странице «Активность» подсказка «Прошивка отклонила загрузчик» появляется, если клиент получил `ipxe-shim.efi` или `snponly-shim.efi` и примерно за 30 с не запросил следующий EFI-файл. Проверьте экран клиента. Если после скачивания shim прошивка сообщает `Access Denied` или `Security Violation`, проверьте ключи в `db` и список отзыва `dbx`.

### Почему так

Прошивка с Secure Boot запускает файл, только если его подпись допускается базой доверия `db` и не запрещена в `dbx`. Наш `ipxe-shim.efi` с 29.10.2026 имеет две подписи — **Microsoft Corporation UEFI CA 2011** и **Microsoft UEFI CA 2023**. Обе предназначены для загрузчиков других разработчиков. Если прошивка доверяет только ключам самой Windows, она откажет ещё до запуска shim.

Сертификат внутри shim не даёт прошивке доверия к самому shim: она проверяет его раньше, чем он успевает что-либо сделать. Доверие к первому EFI-файлу должно быть в `db` прошивки; для своей подписи это означает добавление своего публичного сертификата в `db` каждой машины. Загрузчик Ventoy, подписанный только сторонним UEFI CA, на ноутбуке без этого CA получит тот же отказ. Пункт «Enroll key» в Ventoy работает уже после запуска shim и в этой ситуации не помогает.

### Что сделать

Подходит любой из трёх способов, по одному разу на каждую машину.

**1. Разрешить ключ Microsoft для сторонних загрузчиков (практичный вариант для текущей схемы).** В настройках Secure Boot включите пункт про «3rd party» или «Microsoft UEFI CA». Secure Boot остаётся включённым, а машина начинает доверять подписанным shim: нашему и от Linux. Названия зависят от модели и версии BIOS, примеры:

| Производитель | Где искать |
|---|---|
| Lenovo (ThinkPad, ThinkCentre) | Security → Secure Boot → «Allow Microsoft 3rd Party UEFI CA» → On |
| Dell | Secure Boot → «Enable Microsoft UEFI CA» (на части моделей в разделе Expert Key Management) |
| HP | Advanced → Secure Boot Configuration → «Enable MS UEFI CA key» |
| Microsoft Surface | UEFI → Security → Secure Boot → «Microsoft & 3rd party CA» |

Если включать сторонний Microsoft UEFI CA нежелательно или опции нет, используйте собственный сертификат Secure Boot OMB и лёгкую FAT32-флешку с комплектом из `Система → Сертификаты` (см. [ниже](#подготовка-usb-флешки-с-сертификатом-omb)).

Если такого пункта нет, поищите режим ключей вроде «Factory Keys» или «Restore Factory Keys»: на некоторых моделях стандартный набор уже содержит нужный ключ.

**2. Добавить наш загрузчик в доверенные вручную.** Некоторые BIOS умеют «Enroll EFI Image», «Add Trusted File» или «Append Image Hash». Скопируйте `ipxe-shim.efi` с сервера (`/srv/omb/tftp/ipxeboot/x86_64-sb/`) на флешку FAT32, выберите его в этом пункте BIOS и сохраните. Прошивка запомнит отпечаток именно этого файла. Если shim на сервере обновится, процедуру придётся повторить. Пункт есть не у всех производителей, и обычно он работает только с флешки или диска, а не по сети.

**3. Отключить Secure Boot.** Допустимо только для стенда или контролируемого обслуживания: защита на машине выключается целиком, и прошивка перестаёт проверять подписи загрузчиков. После установки Secure Boot нужно включить обратно; Windows с ним загружается. Это не более безопасная альтернатива доверию стороннему CA.

### Подготовка USB-флешки с сертификатом OMB

Раздел **«Система → Сертификаты» (`/certificates`)** формирует лёгкий ZIP-комплект `omb-secureboot-kit.zip` (~6 КБ, без образов WinPE и без кэша на сервере), а также позволяет скачать отдельные файлы `omb-secureboot.cer`, `omb-secureboot.esl` и `omb-secureboot.pem`. Флешка не загружается как ОС — она нужна только как носитель файла сертификата для меню BIOS.

**Состав архива:**

| Файл | Назначение |
|---|---|
| `omb-secureboot.cer` | Публичный сертификат (DER) для большинства меню BIOS (Dell, Lenovo, HP) |
| `omb-secureboot.esl` | Формат UEFI `EFI_SIGNATURE_LIST` с Owner GUID OMB (для прошивок, требующих `.esl`) |
| `omb-secureboot.pem` | Текстовый PEM для скриптов и аудита |
| `Check-OMB-SecureBoot.ps1` | Проверка `db` и резервная копия `PK`/`KEK`/`db`/`dbx` (`-Backup`) из-под Windows |
| `README.txt` | Шпаргалка по записи на флешку FAT32 и добавлению в BIOS по платформам |

**Форматирование флешки (FAT32, MBR или GPT):** прошивка UEFI при выборе файла сертификата из Setup видит только разделы FAT32 (подходит разметка MBR или GPT). Архив нужно распаковать прямо в корень флешки, не создавая лишней вложенной папки.

- **Windows:**
  - Проводник: правый клик по флешке → «Форматировать» → Файловая система: **FAT32** → Начать.
  - Если флешка > 32 ГБ и Проводник не предлагает FAT32, выполните в командной строке от администратора: `diskpart` → `list disk` → `select disk N` → `clean` → `convert gpt` → `create partition primary size=1024` → `format fs=fat32 quick` → `assign`.
  - Распакуйте ZIP-архив в корень флешки (например, `E:\omb-secureboot.cer`).
- **macOS:**
  - «Дисковая утилита»: выберите флешку → «Стереть» → Формат: **MS-DOS (FAT)**, Схема: **GUID (GPT)** или **MBR**.
  - Или через Терминал: `diskutil list` → `diskutil eraseDisk FAT32 OMBUSB MBRFormat /dev/diskN`, затем `unzip omb-secureboot-kit.zip -d /Volumes/OMBUSB/` и безопасно извлеките флешку.
- **Linux:**
  - Найдите устройство: `lsblk -o NAME,SIZE,MODEL,TRAN`.
  - Отформатируйте в FAT32: `sudo wipefs -a /dev/sdX && echo ',,0c,*' | sudo sfdisk /dev/sdX && sudo mkfs.vfat -F 32 -n OMBUSB /dev/sdX1`.
  - Смонтируйте и распакуйте в корень: `sudo mount /dev/sdX1 /mnt && sudo unzip omb-secureboot-kit.zip -d /mnt && sudo umount /mnt`.

**Добавление сертификата в BIOS целевой машины (всегда Append, не Replace):**

При заводских ключах `PK`/`KEK` вписать сертификат OMB в `db` из WinPE или Windows нельзя — даже при отключённом Secure Boot. Перед изменением ключей на машинах с BitLocker сохраните ключ восстановления и сделайте резервную копию `PK`/`KEK`/`db`/`dbx` командой `powershell -ExecutionPolicy Bypass -File .\Check-OMB-SecureBoot.ps1 -Backup`.

- **Dell (Latitude / Precision):** BIOS (`F2`) → Secure Boot → Expert Key Management → `Custom Mode: On` (при выключении `Custom Mode` изменения сбрасываются) → `db` → **Append from File** → `omb-secureboot.cer`. Убедитесь, что `Secure Boot: Enabled`, сохраните и загрузитесь по PXE (`F12`).
- **Lenovo (ThinkPad / ThinkCentre):** BIOS (`F1`) → Security → Secure Boot → Key Management → **Authorized Signature Database (DB)** → **Enroll DB** (на части моделей: `Custom Mode` → `db` → **Append**) → выберите флешку и `omb-secureboot.cer` (не `._omb-secureboot.cer`, если флешка готовилась на macOS). В окне **GUID Setting** (`SignatureOwner GUID`) достаточно нажать **Enter**. Не нажимайте **Restore Factory Keys** — это сотрёт добавленный сертификат. Сохраните (`F10`) и выберите PXE (`F12`).
- **HP (EliteBook / ProBook):** BIOS (`F10`) → Advanced → Secure Boot Configuration → пользовательский режим / Import Custom Secure Boot keys → **Append `db`** → `omb-secureboot.cer`. Сохраните настройки и запустите PXE (`F9`).
- **ASUS / MSI / Прочие UEFI:** Security / Boot → Secure Boot → Key Management → режим **Custom** → Authorized Signatures (`db`) → **Append / Update** → формат `Public Key Certificate` или `EFI Signature List` → выберите `omb-secureboot.cer` или `omb-secureboot.esl`.

После добавления и перезагрузки можно дополнительно проверить наличие сертификата в `db` из-под Windows командой `powershell -ExecutionPolicy Bypass -File .\Check-OMB-SecureBoot.ps1`.

### Другие причины

- **Прошивка с пустыми ключами.** У виртуальных машин бывают варианты прошивки без ключей Microsoft. В Proxmox при создании EFI-диска должна стоять галочка «Pre-Enroll keys».
- **Шаг TFTP красный, а не iPXE.** Тогда загрузчик не дошёл до машины, и Secure Boot ни при чём: смотрите сеть и настройки DHCP.

### Как воспроизвести на виртуальной машине

Строгую прошивку «как у Secured-core» можно собрать для тестовой ВМ в Proxmox. Это пригодится, чтобы проверить поведение панели или новую версию загрузчика. На хосте Proxmox:

```
# ВМ без диска с загрузкой только по сети; мост — тот, где работает PXE
qm create 950 --name sb-strict-test --machine q35 --bios ovmf --cores 2 --memory 4096 \
  --net0 virtio,bridge=vmbr0 --boot order=net0 \
  --efidisk0 local-lvm:1,efitype=4m,pre-enrolled-keys=1
qm set 950 --rng0 source=/dev/urandom

# свежий virt-firmware: в пакете Proxmox нет нужных флагов
apt install -y python3-venv
python3 -m venv /root/vf-26.10
/root/vf-26.10/bin/python -m pip install 'virt-firmware==26.10'

# ключи «только Windows»: без Microsoft UEFI CA
/root/vf-26.10/bin/virt-fw-vars --input /usr/share/pve-edk2-firmware/OVMF_VARS_4M.fd \
  --output /root/sb-windows-only.fd \
  --enroll-microsoft --microsoft-db win11 --microsoft-kek all --sb

# записать на EFI-диск выключенной ВМ и запустить
dd if=/root/sb-windows-only.fd of=$(pvesm path local-lvm:vm-950-disk-0) bs=1M conv=notrunc
qm start 950
```

ВМ получит «Access Denied», как Secured-core ноутбук. В версии `virt-firmware` 26.10 профиль `win11` включает сертификаты Windows 2011 и 2023, но не сертификаты Microsoft UEFI CA для сторонних загрузчиков. Чтобы проверить исправление по способу 1, соберите ключи с `--microsoft-db all` вместо `win11`, снова запишите их на диск той же командой `dd` и запустите ВМ. Меню загрузится при включённом Secure Boot. Проверено 23.10.2026. Для сетевой загрузки ВМ 950 на стенде 28.10.2026 понадобился VirtIO RNG: без него OVMF не показывала сетевой адаптер в списке загрузки.

## Ключи 2011 и 2023

Microsoft меняет ключи Secure Boot: на смену **Microsoft Corporation UEFI CA 2011** приходит **Microsoft UEFI CA 2023** — оба для сторонних загрузчиков. Прошивка не проверяет срок действия ключей, поэтому загрузчики с подписью 2011 продолжают работать везде, где этот ключ есть в db.

Что проверено на стенде:

- **На сервере с 29.10.2026** установлен [официальный iPXE shim 16.1](https://github.com/ipxe/shim/releases/tag/ipxe-16.1) с подписями Microsoft Corporation UEFI CA 2011 и Microsoft UEFI CA 2023. SHA-256 `5eecca2780bd49c900565e124516a1bd666ec5e012825f34991b6ba1ef2fa6cf`; обе подписи сверены `sbverify --list`. Загружаемые секции и встроенный сертификат iPXE совпали со старым shim. Подписанные проектом iPXE `ipxe.efi` и `snponly.efi` из выпуска v2.0.0 оставлены без изменений.
- **TFTP и ВМ проверены:** выдаваемые `ipxe-shim.efi` и `snponly-shim.efi` имеют ту же SHA-256 (`5eecca27…`). 01–02.12.2026 на ВМ 950 (`sb-strict-test`, OVMF с включённым Secure Boot, профили собраны `virt-fw-vars` 26.10) подтверждены все три набора ключей `db`: только сторонний **Microsoft UEFI CA 2023** (SHA-256 `72094621…`) — загрузилось меню `oh my boot_`; только сторонний **Microsoft Corporation UEFI CA 2011** (SHA-256 `a6bd6174…`) — загрузилось меню `oh my boot_`; только **Windows** (`win11`) — отказ прошивки `Access Denied`, запроса `snponly.efi` нет, в панели OMB через 30 с показана подсказка «Прошивка отклонила загрузчик».
- **Подпись Microsoft самостоятельно добавить нельзя.** Её ставят закрытым ключом Microsoft. Если изменить уже подписанный shim, его существующие подписи перестанут подходить. Свою сборку можно подписать собственным ключом, но для первого этапа его публичный сертификат должен быть добавлен в `db` прошивки.
- **Машинам с Windows-only `db` новый shim не поможет.** В их базе есть ключи Windows, но нет стороннего CA 2011 или 2023. Им нужен пункт в BIOS или собственный сертификат Secure Boot OMB в `db`.
- Двойная подпись нужна машинам, где доверен только сторонний CA 2023. Срок действия сертификата сам по себе не означает отказа прошивки: она сверяет доверие по `db` и запреты по `dbx`.

Два источника файлов и их контрольные суммы закреплены в [инструкции по загрузочным файлам](../deploy/boot-assets/README.md).

## Как выбрать драйвер UEFI

`ipxe.efi` использует драйверы сетевых карт из iPXE, а `snponly.efi` работает через драйвер прошивки. Если конкретная машина не открывает меню, попробуйте другой драйвер в её карточке и проверьте результат на странице «Активность». [Настройка драйвера для машины, группы или сети](control-installation.md#сетевой-драйвер-uefi).

## Где проверить, что стоит на сервере

Подписи можно увидеть в самих файлах, например `strings -a`:

- в `/srv/omb/tftp/ipxeboot/x86_64-sb/ipxe-shim.efi` есть строки `Microsoft Corporation UEFI CA 2011` и `iPXE Secure Boot CA`;
- в `/srv/omb/tftp/ipxeboot/x86_64-sb/ipxe.efi` — `iPXE Secure Boot Automatic Code Signing`;
- `/srv/omb/tftp/windows/wimboot` — `wimboot v2.9.0` с подписью в файле.

Подробнее: [iPXE — UEFI Secure Boot](https://ipxe.org/secboot), [команда shim](https://ipxe.org/cmd/shim).
