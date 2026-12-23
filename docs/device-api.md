# Контракт исходящего API-коннектора устройств (`omb.device.v1`)

[English version](en/device-api.md)

Сервер `omb-control` умеет надёжно отправлять структурированные снимки устройств (идентификаторы, железо, ОС, результат установки, историю изменений оборудования и маркеры «Требует внимания») на внешний HTTP/HTTPS эндпоинт — сервис централизованного учёта, CMDB или инвентаризации.

Клиентские машины по-прежнему отправляют `OMBReport` только в `omb-boot`. Все токены, HMAC-секреты и CA-сертификаты хранятся исключительно на сервере `omb-control` в зашифрованном виде (`/etc/omb/secrets.key`, AES-256-GCM, AAD `"device_api"`). Коннектор настраивается в **Система → Интеграции** (`/integrations`).

---

## 1. HTTP-транспорт, заголовки и авторизация

Каждый запрос выполняется методом `POST` на настроенный `endpoint_url` с `Content-Type: application/json; charset=utf-8`.

### Универсальные заголовки отправителя

Заголовки спроектированы нейтрально, чтобы внешний сервис-приёмник мог принимать данные от нескольких экземпляров OMB и других систем:

| Заголовок | Значение | Назначение |
| --- | --- | --- |
| `X-Source-Service` | `omb` | Тип сервиса-отправителя |
| `X-Source-Id` | `<source_id>` | Уникальный идентификатор экземпляра/площадки OMB |
| `X-Timestamp` | `<RFC3339 UTC>` | Момент отправки запроса (например, `2026-12-22T18:10:15Z`) |
| `X-Schema-Version` | `omb.device.v1` | Версия формата JSON-конверта |
| `X-Event-Type` | `install_report` \| `scheduled_sync` \| `manual_sync` \| `test` | Тип события |
| `Idempotency-Key` | `<event_id>` | Ключ идемпотентности (не меняется между ретраями одной доставки) |
| `User-Agent` | `OMB/<version>` | Версия сервера OMB |

### Авторизация, TLS и подпись `X-Signature-256`

- **Режимы авторизации (`auth_mode`):**
  - `bearer` (по умолчанию): `Authorization: Bearer <auth_token>`;
  - `header`: `<auth_header_name>: <auth_token>` (по умолчанию `X-API-Key`);
  - `none`: без заголовка авторизации.
- **TLS:** для `https://` используются системные корневые сертификаты плюс опциональный корпоративный CA (PEM). Для локальных стендов допускается `http://`.
- **Подпись тела (`HMAC-SHA256`):** если задан `hmac_secret`, к запросу добавляется заголовок:
  ```text
  X-Signature-256: sha256=<hex(HMAC-SHA256(hmac_secret, "<X-Timestamp>." + raw_body))>
  ```
  Подпись связывает тело запроса с `X-Timestamp`, позволяя приёмнику одновременно проверять целостность полезной нагрузки и защищаться от повторного воспроизведения (replay).

Пример проверки подписи на стороне приёмника (Go):

```go
mac := hmac.New(sha256.New, []byte(hmacSecret))
mac.Write([]byte(r.Header.Get("X-Timestamp")))
mac.Write([]byte("."))
mac.Write(rawBody)
expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
valid := hmac.Equal([]byte(expected), []byte(r.Header.Get("X-Signature-256")))
```

---

## 2. Канонический JSON-конверт `omb.device.v1`

Пустые опциональные поля опускаются (`omitempty`).

```json
{
  "schema_version": "omb.device.v1",
  "event_id": "omb:omb-lab-01:report:148",
  "event_type": "install_report",
  "observed_at": "2026-12-22T18:10:00Z",
  "sent_at": "2026-12-22T18:10:15Z",
  "source": {
    "type": "omb",
    "id": "omb-lab-01",
    "name": "OMB Lab 01",
    "version": "0.2.26",
    "machine_url": "https://omb.example.invalid:8443/events/machines/42"
  },
  "identity": {
    "fingerprint": "uuid:4c4c4544-0052-3210-8038-b5c04f583233",
    "smbios_uuid": "4c4c4544-0052-3210-8038-b5c04f583233",
    "serial": "ABC123456",
    "machine_key": "4c4c4544-0052-3210-8038-b5c04f583233",
    "primary_mac": "aa:bb:cc:dd:ee:ff",
    "macs": ["11:22:33:44:55:66", "aa:bb:cc:dd:ee:ff"],
    "hostname": "WS-042",
    "source_machine_id": 42
  },
  "device": {
    "display_name": "Стенд-01",
    "custom_name": "Стенд-01",
    "note": "Кабинет 204",
    "manufacturer": "Lenovo",
    "model": "ThinkPad T14 Gen 4",
    "smbios_manufacturer": "LENOVO",
    "smbios_product": "21HD001CRT",
    "smbios_version": "ThinkPad T14 Gen 4",
    "firmware": "efi",
    "last_ip": "192.0.2.42",
    "first_seen_at": "2026-11-10T09:00:00Z",
    "last_seen_at": "2026-12-22T18:10:00Z"
  },
  "hardware": {
    "bios": { "version": "N3QET45W", "date": "2026-08-14" },
    "motherboard": { "manufacturer": "LENOVO", "product": "21HD001CRT" },
    "os": { "name": "Windows 11 Pro", "version": "24H2", "build": "26100.2033" },
    "security": { "secure_boot": "enabled", "tpm_present": true, "tpm_ready": true, "tpm_version": "2.0" },
    "cpu": { "model": "Intel Core i7-1365U", "cores": 10, "threads": 12, "sockets": 1 },
    "ram": {
      "total_bytes": 34359738368,
      "type": "DDR5",
      "speed_mhz": 4800,
      "modules": [
        {
          "slot": "DIMM 0",
          "capacity_bytes": 17179869184,
          "type": "DDR5",
          "speed_mhz": 4800,
          "manufacturer": "Samsung",
          "part_number": "M425R2GA3BB0-CQK",
          "serial": "01234567"
        }
      ]
    },
    "disks": [
      { "model": "Samsung PM9A1 512GB", "size_bytes": 512110190592, "bus_type": "NVMe", "media_type": "SSD", "health_status": "Healthy" }
    ],
    "gpus": [
      { "name": "Intel Iris Xe Graphics", "vram_bytes": 134217728 }
    ],
    "battery": {
      "name": "5B10W518",
      "serial": "BAT-9981",
      "design_mwh": 52500,
      "full_mwh": 49100,
      "health_pct": 94,
      "cycle_count": 42
    },
    "nics": [
      { "name": "Ethernet", "description": "Intel I219-LM", "mac": "aa:bb:cc:dd:ee:ff", "media_type": "Ethernet" }
    ]
  },
  "report": {
    "id": 148,
    "os_family": "windows",
    "reported_at": "2026-12-22T18:10:00Z",
    "problem_devices": [],
    "software": [],
    "os_driver_runs": []
  },
  "comparison": {
    "hardware_hash": "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
    "hardware_diff": [
      { "category": "ram", "before": "16 ГБ", "after": "32 ГБ" }
    ],
    "attention": {
      "active": false,
      "reasons": []
    }
  }
}
```

### Типы событий и правила формирования полей

- **`event_type` и формат `event_id`:**
  - `install_report` — автоматическая отправка по приходу нового `OMBReport`: `omb:<source_id>:report:<report_id>`;
  - `scheduled_sync` — плановая периодическая синхронизация: `omb:<source_id>:sched:<machine_id>:<report_id>:<unix_ts>`;
  - `manual_sync` — ручная отправка машины из `/events/machines/{id}` или всех машин из `/integrations`: `omb:<source_id>:manual:<machine_id>:<unix_nano>`;
  - `test` — проверочный запрос из диалога настроек (содержит только `schema_version`, `event_id`, `event_type: "test"`, `sent_at`, `source`): `omb:<source_id>:test:<unix_nano>`.
- **`identity.fingerprint`** — детерминированный ключ сопоставления устройства между разными отправителями по приоритету:
  1. `uuid:<lowercase_smbios_uuid>`
  2. `serial:<lowercase_serial>`
  3. `mac:<lowercase_primary_mac>`
  4. `key:<machine_key>`
- **`identity.macs`** — объединённый, дедуплицированный и отсортированный список всех MAC-адресов машины (из `machines` и `hardware.nics[].mac`, в нижнем регистре).
- **`comparison.hardware_hash`** — детерминированный `sha256:<hex>` от канонически сериализованного `hardware` (массивы `ram.modules`, `disks`, `gpus`, `nics` отсортированы по стабильным ключам; для батареи в хеш входят `name`, `serial`, `design_mwh`, **без** динамического износа `full_mwh`/`health_pct`/`cycle_count`, чтобы естественная деградация аккумулятора не вызывала ложного срабатывания «железо изменилось»).
- **`comparison.hardware_diff`** — список изменений оборудования последнего отчёта по 9 категориям (`cpu`, `ram`, `disks`, `gpus`, `bios`, `motherboard`, `nics`, `security`, `battery`).
- **Опциональные тяжёлые поля в `report`:**
  - `report.drivers` (до 200 OEM-драйверов) включается при `include_drivers = true`;
  - `report.setuperr_log` и `report.os_drivers_log` включаются при `include_logs = true`.

---

## 3. Режимы синхронизации, очередь `outbox` и ретраи

- **Безопасный старт:** при первом включении коннектора курсор инициализируется текущим максимумом `last_report_id` без массовой рассылки старых отчётов.
- **Независимые режимы:**
  1. **По `OMBReport`** — постановка в очередь сразу при получении нового отчёта установки;
  2. **Периодическое расписание** — интервал синхронизации парка с опцией **`scheduled_only_changed`** (отправлять только машины, у которых изменился `hardware_hash` / хеш снимка с момента прошлой успешной доставки);
  3. **Вручную** — кнопка «Синхронизировать все» в диалоге настроек `/integrations` (`admin`) и кнопка **«Отправить в API»** в панели отчёта на `/events/machines/{id}` (`admin`/`operator`).
- **Политика доставки (`device_api_outbox`):**
  - Таймаут одного HTTP-запроса: `5–120` с (по умолчанию `15` с).
  - **`2xx`** → доставка завершена (`delivered`), сохраняются `http_status` и `delivered_at`.
  - **Повторяемые ошибки** (сетевой сбой, таймаут, `408`, `429`, `5xx`) → до **5 повторных попыток** с экспоненциальным backoff **`1 м → 5 м → 15 м → 1 ч → 4 ч`**; при наличии заголовка `Retry-After` пауза выдерживается по нему (с ограничением сверху `4 ч`).
  - **Неповторяемые `4xx`** (кроме `408`/`429`) или исчерпание 5 попыток → статус `failed`, запись системного инцидента категории `api` в `/events?tab=system` и возможность ручного перезапуска кнопкой **«Повторить»** на вкладке «Журнал доставки».
  - Записи `device_api_outbox` хранятся **30 дней** и очищаются автоматически.
