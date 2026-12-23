# Самодостаточный офлайн-выпуск OMB для Ubuntu 24.04 и 26.04 amd64

Для установки на чистую Ubuntu 24.04 или 26.04 из готового архива используйте [пошаговую инструкцию](installation.md#способ-3-офлайн-установка-из-готового-архива).

Полный подписанный локальный APT-репозиторий (`apt-repo`) для первичной установки содержит пакет `omb_<версия>_amd64.deb`, системные `.deb`-зависимости целевой Ubuntu, индекс `Packages.gz`, манифест `repo-manifest.json` и подпись `repo-manifest.sig` (OpenSSL). Архивы `omb-update-*.tar.gz` из GitHub Releases рассчитаны на сервер с уже установленными системными зависимостями.

Сборка подписанного выпуска создаёт отдельные архивы `omb-install-<версия>-ubuntu24.04-amd64.tar.gz` и `omb-install-<версия>-ubuntu26.04-amd64.tar.gz`. Она берёт системные пакеты из репозитория соответствующей Ubuntu и проверяет через APT в контейнере без сети, что все нужные пакеты доступны из собранного репозитория. Архив включает `apt-repo`, открытый ключ и сценарии установки.

Промежуточные дельта-архивы и привязка к исходному коммиту (`from_commit`) не используются: обновлять можно с любой установленной версии сразу на целевую версию, включая переход через несколько промежуточных выпусков.

## Сборка и проверка `apt-repo`

Подготовьте бинарники из зафиксированного Git-коммита по [офлайн-руководству](offline-installation.md) и соберите каталог входных файлов `payload`:

- `bin/` — одиннадцать amd64 ELF-бинарников (`omb`, `omb-agent`, `omb-agentctl`, `omb-boot`, `omb-control`, `omb-controlctl`, `omb-images`, `omb-imagesctl`, `omb-setup`, `omb-update`, `omb-winiso-prepare`);
- `deploy/systemd/` — восемь юнитов (`omb-agent.service`, `omb-boot.service`, `omb-control.service`, `omb-dnsmasq.service`, `omb-images.service`, `omb-update.service`, `omb-update.socket`, `omb-winiso@.service`);
- `deploy/boot-assets/windows-profiles/` — профили WinPE (включая `omb-setup.cmd.in` и `winpeshl.ini`);
- `assets/` — закреплённые загрузочные файлы (`ipxeboot.tar.gz`, `ipxe-shimx64.efi`, `wimboot`);
- `scripts/prepare-ubuntu-source.sh`, `scripts/fetch-ipxe.sh`, `scripts/offline-deploy.sh`, `scripts/offline-install-lib.sh`, `scripts/offline-deb.py`, `deploy/samba/smb.conf`;
- `deploy/sql/{boot.sql,images.sql,control.sql}` — начальные схемы трёх БД;
- `deploy/sql/migrations/{omb_boot,omb_images,omb_control}/NNNN_name.sql` — кумулятивные SQL-миграции;
- `debs/` — локальные системные `.deb`-пакеты и индекс `Packages.gz` с версиями и SHA-256.

На машине выпуска подпишите репозиторий приватным ключом OpenSSL (приватный ключ не переносится на целевые серверы, администратору отдельно передаётся публичный ключ). Пример рассчитан на Ubuntu 24.04. Для Ubuntu 26.04 замените версию в `--target-ubuntu` и возьмите системные пакеты для 26.04.

```sh
python3 scripts/offline-deb.py build <payload-dir> <apt-repo> \
  --version 0.2.0 --channel stable --target-ubuntu 24.04 \
  --commit e19d1f7b0a2624677593fa572654992dc30724cc \
  --license LICENSE --sign-key signing-private.pem \
  [--go-mod go.mod] [--unattend-upstream internal/unattend/UPSTREAM.md]
```

Команда `build` формирует:

- пакет `omb_<версия>_amd64.deb` (бинарники в `/usr/bin/`, юниты в `/usr/lib/systemd/system/`, помощники в `/usr/lib/omb/`, начальные схемы в `/usr/share/omb/bootstrap/`, миграции и `/usr/share/omb/migrations/manifest.json`, метаданные `/usr/share/omb/release.json` с полями `channel`, `commit`, `display_version`, `package`, `source_repo`, `version`; `source_repo` — репозиторий GitHub `OWNER/REPO`, задаётся `offline-deb.py build --source-repo`, по умолчанию `$OMB_SOURCE_REPO`, `$GITHUB_REPOSITORY` или `f0nwa/oh-my-boot_`; из него веб-интерфейс строит ссылки на GitHub, а `omb update` — адрес выпусков);
- объединённый индекс `Packages.gz` с пакетом `omb` и системными зависимостями;
- `repo-manifest.json` (формат `2`) и его подпись `repo-manifest.sig`. В манифесте указаны целевая версия Ubuntu (`24.04` или `26.04`) и архитектура `amd64`, метаданные пакета, SHA-256 индекса `Packages.gz`, системных `.deb` и загрузочных файлов, версия Go и версии модулей из `go.mod`, а также коммит из `internal/unattend/UPSTREAM.md`.

Проверить подпись и целостность всех файлов репозитория без изменения системы:

```sh
python3 scripts/offline-deb.py verify-repo <apt-repo> \
  --public-key trusted-release-public.pem [--print-package]
```

С флагом `--print-package` утилита выводит строку TSV (`FILENAME`, `SHA256`, `VERSION`, `COMMIT`, `CHANNEL`), которую использует `offline-deploy.sh`.

### Сборка релиза одной командой (`scripts/build-release.sh`)

Для автоматической кросс-компиляции всех 11 бинарников, сборки `payload/`, запуска `offline-deb.py build` + `verify-repo` (и при необходимости сразу выката на стенд) используйте `scripts/build-release.sh`. Версия и канал определяются автоматически по тегу Git на `HEAD` (`vX.Y.Z` → `stable`, `vX.Y.Z-dev.N` → `dev`) или задаются через `--version` / `--channel`:

```sh
# 1. На Ubuntu-ВМ или в CI (локальный dpkg-deb)
bash scripts/build-release.sh \
  --sysdebs-dir /path/to/sysdebs \
  --assets-dir /path/to/assets \
  --sign-key /path/to/signing-private.pem \
  --out ./apt-repo

# 2. С macOS: собрать на стенде и сразу обновить его одной командой
bash scripts/build-release.sh \
  --remote user@192.0.2.10 \
  --apply 192.0.2.10

# 3. С macOS: собрать на Ubuntu-хосте и забрать готовый apt-repo локально
bash scripts/build-release.sh \
  --remote user@192.0.2.10 \
  --sign-key /path/to/signing-private.pem \
  --out ./dist/apt-repo
```

## Обновление через веб-интерфейс

Веб-обновление уже установленного пакетного OMB поддерживает Ubuntu 24.04 и 26.04 amd64. В разделе Assets стабильного выпуска выберите архив для своей ОС, например `omb-update-0.2.8-ubuntu24.04-amd64.tar.gz` для готовой OVA на Ubuntu 24.04. Подписанный манифест содержит версию Ubuntu, которую сервер сверяет перед установкой.

Для сборки архива укажите в `scripts/build-release.sh` параметры `--target-ubuntu 24.04`, `--sysdebs-dir /path/to/noble-debs`, `--sign-key /path/to/release-private.pem` и `--update-archive ./omb-update-0.2.8-ubuntu24.04-amd64.tar.gz`. Для Ubuntu 26.04 используйте репозиторий её пакетов и замените версию в аргументах. GitHub Actions публикует оба архива stable при настроенном секрете `OMB_RELEASE_SIGNING_KEY` в окружении `omb-release`. Тег должен указывать на коммит в ветке своего канала. Для сборки с постоянным ключом используйте локальную или отдельную доверенную машину. При `--remote` ключ передаётся этой машине на время сборки. Максимальный размер — 1 ГиБ в архиве и 2 ГиБ после распаковки.

Если установленный выпуск ещё не поддерживает веб-обновление на вашей Ubuntu, сначала установите совместимую версию из проверенного `.deb` командой `sudo omb update --deb ./omb_<версия>_amd64.deb`. Команда сохраняет текущий пакет для отката. Затем один раз установите доверенный публичный ключ и включите сокет:

```sh
sudo install -m 0644 trusted-release-public.pem /etc/omb/release-public.pem
printf '%s\n' 'OMB_UPDATE_MANAGEMENT_IP=192.0.2.10' | sudo tee /etc/omb/update.env
sudo systemctl daemon-reload
sudo systemctl enable --now omb-update.socket
```

Замените `192.0.2.10` на IPv4-адрес, по которому доступна панель OMB. В панели откройте «Система → Обзор» → карточка **«Выпуск OMB»** и нажмите **«Обновить…»** — в диалоге доступны две вкладки:

- **«Онлайн»** *(если сервер имеет доступ к GitHub Releases)*: нажмите **«Проверить обновления»** (в закрытом контуре сервер не делает фоновых запросов), затем **«Скачать и проверить»** — `omb-update` сверит `SHA256SUMS.sig` и `repo-manifest.sig` ключом `/etc/omb/release-public.pem`, после чего станет активна кнопка **«Установить»**.
- **«Из архива»** *(закрытый контур)*: выберите `omb-update-*.tar.gz` для вашей версии Ubuntu, нажмите **«Загрузить и проверить»**, сверьте версии и нажмите **«Установить»**.

Во время установки в карточке отображается **живая консоль вывода** (`update.log`, обновляется через `/api/system/update/log`) с кнопками сворачивания и копирования лога; подробности работы службы также доступны через `sudo journalctl -u omb-update.service`.

Веб-обновление выполняет пакетное обновление OMB внутри установленного канала. Оно сохраняет резервную копию и проверяет службы и опубликованное PXE-меню. При сбое установщик пытается восстановить предыдущий пакет и данные. Если панель просит восстановить OMB, используйте командный откат ниже.

## Команды развёртывания, обновления и отката

Скопируйте из доверенной копии репозитория три файла в один каталог на целевой машине: `scripts/offline-deploy.sh`, `scripts/offline-install-lib.sh` и `scripts/offline-deb.py`. Передайте туда же проверенный каталог `<apt-repo>` и публичный ключ `<public-key>`.

```sh
# 1. Первичная установка на чистую Ubuntu 24.04 или 26.04 amd64 (мастер omb-setup)
sudo bash scripts/offline-deploy.sh install <apt-repo> <public-key>

#    Позиционная форма без интерактивного выбора сети (запросит пароль первого admin)
sudo bash scripts/offline-deploy.sh install <apt-repo> <public-key> <management-ip> [pxe-interface|none]

# 2. Обновление (включая прыжок через несколько версий)
sudo bash scripts/offline-deploy.sh update [--allow-channel-switch] <apt-repo> <public-key> <management-ip>

# 3. Откат прерванного или последнего завершённого обновления
sudo bash scripts/offline-deploy.sh rollback <management-ip>
```

### Первичная установка (`install`)

Установка принимает только новую машину без существующих `/etc/omb`, `/srv/omb/tftp`, `/var/lib/omb/deployment` и бинарника `omb-control`. Скрипт:

1. Проверяет `apt-repo` и запускает `apt-get` в изолированном сетевом пространстве (`unshare --net`) с единственным локальным источником. Если для установки OMB нужно обновить системную зависимость, APT берёт её из того же репозитория. APT прерывает установку, если требуется удалить установленный пакет.
2. При вызове в короткой форме (`install <apt-repo> <public-key>`) запускает интерактивный мастер `omb-setup --install-mode offline`; при позиционной форме запрашивает пароль первого администратора (не менее 12 символов), создаёт системных пользователей `omb-boot`, `omb-control`, `omb-images`, `omb-iso` и три базы PostgreSQL (`omb_boot`, `omb_images`, `omb_control`).
3. Загружает начальные схемы из `/usr/share/omb/bootstrap/` и сразу регистрирует все миграции из `/usr/share/omb/migrations/manifest.json` в таблицах `schema_migrations`.
4. Распаковывает закреплённые ассеты (`ipxeboot.tar.gz`, `ipxe-shimx64.efi`, `wimboot`), создаёт `/etc/omb/secrets.key` (`0600 omb-control:omb-control`) и TLS-сертификат `/var/lib/omb/control/control.{crt,key}`.
5. Запускает `omb-boot`, `omb-agent`, `omb-images`, `omb-control` и сохраняет эталонный пакет и состояние в `/var/lib/omb/deployment/` (`current.deb`, `PACKAGE`, `PACKAGE_SHA256`, `CHANNEL`, `COMMIT`).

Если PXE-интерфейс и режим DHCP (`proxy` или `full`) выбраны сразу в мастере `omb-setup`, `omb-dnsmasq` и Samba (`smbd` и `/etc/samba/smb.conf`) настраиваются и запускаются автоматически. Если настройка PXE отложена (или использована позиционная форма), DHCP и Samba остаются выключенными до первого применения PXE-сети в веб-панели (**Система → Сеть**), при котором `omb-agent` автоматически синхронизирует `omb-dnsmasq` и `/etc/samba/smb.conf`. При передаче `none` (или пропуске четвёртого аргумента) Control стартует с зарезервированным именем `omb-pxe-off`, которое можно позже заменить на физический интерфейс через `OMB_CONTROL_INTERFACES` и перезапуск `omb-control`. Подробнее о шагах мастера — в [руководстве по установке](installation.md).

### Локальный кеш `current.deb` и вычисление области изменений

При установке и каждом успешном обновлении копия текущего пакета сохраняется в `/var/lib/omb/deployment/current.deb` (рядом с `PACKAGE`, `PACKAGE_SHA256`, `CHANNEL`, `COMMIT` и `LAST`).

Во время `offline-deploy.sh update`:

1. Проверяются подпись `apt-repo`, отсутствие маркера `PENDING`, версия (`dpkg --compare-versions new gt old`), совпадение канала и соответствие установленного в системе пакета файлу `current.deb` (`dpkg --verify omb` и `/var/lib/dpkg/info/omb.md5sums`).
2. Содержимое `current.deb` сравнивается с новым `.deb`, а строки `schema_migrations` всех трёх БД сравниваются с `/usr/share/omb/migrations/manifest.json`.
3. Автоматически вычисляется область изменений (`scope`): какие службы (`control` всегда включён; `images`, `boot`, `agent`, `dnsmasq` — при изменении их файлов или БД) и какие БД (`omb_boot`, `omb_images`, `omb_control` или `none`) затронуты. Незатронутые службы продолжают работать без перезапуска.
4. Обновления не перезаписывают `/etc/omb/`, `/srv/omb/tftp/` и входные ресурсы развёртывания (`/usr/share/omb/{assets,samba,windows-profiles}/` — попытка изменить их через обновление отклоняется).

### Кумулятивные миграции и `schema_migrations`

Миграции хранятся в репозитории по пути `deploy/sql/migrations/<db>/NNNN_<name>.sql` для баз `omb_boot`, `omb_images`, `omb_control` и подчиняются правилам append-only:

- имя файла должно соответствовать шаблону `NNNN_name.sql`, префиксы `NNNN` внутри одной БД уникальны;
- внутри SQL-файла запрещены `BEGIN`, `COMMIT`, `ROLLBACK` и `VACUUM` — установщик оборачивает каждую миграцию в транзакцию и добавляет запись в `schema_migrations (id, sha256)`;
- уже применённые на сервере миграции из `schema_migrations` обязаны присутствовать в новом пакете с тем же SHA-256, а неприменённые миграции не могут иметь `id` меньше уже применённой.

Благодаря этому обновление работает кумулятивно даже при прыжке через несколько релизов подряд: применяются ровно те миграции (в порядке `omb_boot` → `omb_images` → `omb_control`), которых ещё нет в `schema_migrations`.

### Безопасность обновления и откат (`rollback`)

Перед изменением пакета и БД `offline-deploy.sh update`:

1. Проверяет запас свободного места для дампов и тестовых копий БД.
2. Снимает текущий опубликованный `menu.ipxe` и выставляет маркер `/var/lib/omb/deployment/PENDING`.
3. Останавливает только затронутые службы, сохраняет предыдущий `omb.deb`, конфиги из `/etc/omb/`, контрольные слепки пользователей/каталога/журнала и выполняет `pg_dump -Fc` с обязательным тестовым восстановлением в отдельные базы `omb_restore_*` в каталоге `/var/backups/omb/offline.<id>`.
4. Ставит новый `.deb`, применяет недостающие миграции, запускает службы и проверяет их состояние, сохранность пользователей и неизменность опубликованного PXE-меню.
5. Обновляет `current.deb`, `PACKAGE`, `PACKAGE_SHA256`, `CHANNEL`, `COMMIT`, `LAST` и удаляет `PENDING`.

При любой ошибке (или при вызове `sudo bash scripts/offline-deploy.sh rollback <management-ip>` после прерывания или для отмены `LAST`-обновления) установщик:

- возвращает сохранённый в резервной копии предыдущий `.deb` (`apt-get --allow-downgrades --reinstall`);
- в одной транзакции PostgreSQL переключает затронутые базы обратно на проверенные `omb_restore_*`, сохраняя мигрированные базы под именами `omb_retained_*` с `ALLOW_CONNECTIONS false`;
- проверяет службы, меню `omb-boot` и восстанавливает `current.deb` и маркеры состояния.

Если после снимка изменились `/etc/omb/secrets.key` или опубликованное меню `menu.ipxe`, откат остановится и потребует согласованного восстановления ключа, меню и БД.

## Каналы обновлений (`stable` и `dev`)

OMB поддерживает два параллельных канала выпусков:

- **`stable` (ветка `main`):** теги `vX.Y.Z`, пакеты `.deb` с версиями `X.Y.Z` (например `0.2.0`).
- **`dev` (ветка `dev`):** теги `vX.Y.Z-dev.N`, пакеты `.deb` с версиями `X.Y.Z~dev.N` (тильда `~` гарантирует `0.2.0~dev.N < 0.2.0` в `dpkg`).

Текущий канал хранится в `/var/lib/omb/deployment/CHANNEL` и отражается в `/usr/share/omb/release.json` и в веб-интерфейсе. Проверить состояние и канал на сервере можно командой `sudo omb status`, а посмотреть или переключить канал — командой `sudo omb channel [stable|dev]`. По умолчанию `offline-deploy.sh update` разрешает обновление только внутри текущего канала; для явного перехода (`stable` ↔ `dev`) передайте `--allow-channel-switch`:

```sh
sudo bash scripts/offline-deploy.sh update --allow-channel-switch \
  <apt-repo> <public-key> <management-ip>
```

## Быстрое офлайн-обновление из одного `.deb` (`omb update --deb`)

Если сервер уже развёрнут, системные зависимости не менялись, а новый `omb_<версия>_amd64.deb` и `SHA256SUMS` из релиза GitHub просто скопированы в каталог на сервере, обновление выполняется одной командой:

```sh
sudo omb update --deb ./omb_<версия>_amd64.deb
```

Утилита автоматически найдёт и проверит `SHA256SUMS` рядом с файлом (или по явному пути `--checksums <файл>`), создаст резервную копию всех трёх баз PostgreSQL и `/etc/omb` в `/var/backups/omb/local.<метка>`, установит пакет, применит кумулятивные SQL-миграции, выполнит `systemctl daemon-reload`, перезапустит службы, обновит `/var/lib/omb/deployment/` и проверит доступность HTTPS и `omb-boot`. Для полной криптографической проверки подписанного репозитория и автоматического отката по `rollback` используйте `offline-deploy.sh update` выше.

## Полное удаление OMB (`omb uninstall` и `apt purge`)

Чтобы аккуратно удалить OMB с сервера (службы, 3 базы PostgreSQL и роли, системных пользователей, `/etc/omb`, `/var/lib/omb`, `/srv/omb`, восстановить исходный `/etc/samba/smb.conf` из `smb.conf.distribution` и удалить пакет):

```sh
# Просмотр плана удаления без внесения изменений
sudo omb uninstall --dry-run

# Интерактивное удаление (с подтверждением словом uninstall)
sudo omb uninstall
```

Внешний каталог данных (`--data-dir`), подключённые локальные папки и пользовательские файлы `/etc/samba/omb-custom.d/*.conf` не удаляются (только размонтируются). Та же очистка выполняется при `sudo apt purge omb`.
