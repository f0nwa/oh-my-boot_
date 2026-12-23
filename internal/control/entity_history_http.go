package control

import (
	"net/http"
	"strconv"
	"strings"
)

type entityHistoryScopeDef struct {
	Badge     string
	AdminOnly bool
	Actions   []string
}

var entityHistoryScopes = map[string]entityHistoryScopeDef{
	"software": {
		Badge: "ПО и файлы",
		Actions: []string{
			"software.create", "software.update", "software.upload",
			"software.file_delete", "software.rescan", "software.sync", "software.delete",
			"software_bundle.create", "software_bundle.update", "software_bundle.delete",
		},
	},
	"os_drivers": {
		Badge: "Драйверы ОС",
		Actions: []string{
			"os_drivers.create", "os_drivers.import", "os_drivers.update",
			"os_drivers.add_items", "os_drivers.delete_items", "os_drivers.delete_infs",
			"os_drivers.move_infs", "os_drivers.create_folder", "os_drivers.rename_item",
			"os_drivers.toggle_pack", "os_drivers.toggle_batch", "os_drivers.toggle_item",
			"os_drivers.scan", "os_drivers.delete",
		},
	},
	"drivers": {
		Badge: "Драйверы",
		Actions: []string{
			"driver.import", "driver-package.update", "driver-package.delete",
			"driver-config.create", "driver-config.rename", "driver-config.delete",
			"os_drivers.create", "os_drivers.import", "os_drivers.update",
			"os_drivers.add_items", "os_drivers.delete_items", "os_drivers.delete_infs",
			"os_drivers.move_infs", "os_drivers.create_folder", "os_drivers.rename_item",
			"os_drivers.toggle_pack", "os_drivers.toggle_batch", "os_drivers.toggle_item",
			"os_drivers.scan", "os_drivers.delete",
		},
	},
	"images": {
		Badge: "Образы ISO",
		Actions: []string{
			"iso.upload", "iso.download_url", "iso.inspect", "iso.delete",
			"iso.migrate_start", "iso.migrate", "iso.migrate_cancel",
			"image.name", "images.scan.requested",
			"boot-wim.inspect", "boot-wim.rename", "boot-wim.delete",
			"install-wim.inspect", "install-wim.rename", "install-wim.delete",
			"windows-profile.prepare", "windows-profile.delete",
			"ubuntu-source.inspect", "ubuntu-source.prepare",
			"linux-source.inspect", "memtest-source.inspect",
			"maintenance.enable", "maintenance.disable",
		},
	},
	"machine_rules": {
		Badge: "Правила MAC",
		Actions: []string{
			"mac_rule.add", "mac_rule.edit", "mac_rule.delete",
		},
	},
	"machines": {
		Badge: "Машины",
		Actions: []string{
			"machine.add", "machine.edit", "machine.delete", "machine.import",
			"machine.attention.ack", "machine.attention_policy.update",
			"machine.local_boot.set", "machine.local_boot.clear",
			"machine.network_driver", "machine.history.clear",
		},
	},
	"storages": {
		Badge: "Хранилища",
		Actions: []string{
			"storage.rename", "storage.local_dir.add", "storage.local_dir.delete", "storage.file_server",
			"storage.data_relocate", "storage.data_cleanup",
			"storage-recovery.update", "storage-recovery.run",
			"storage.background_tasks", "maintenance.enable", "maintenance.disable",
		},
	},
	"users": {
		Badge:     "Пользователи",
		AdminOnly: true,
		Actions: []string{
			"user.create", "user.change", "user.delete", "user.reset-password",
			"user.file_access", "user.password-policy", "users.security-policy",
			"user.enable_2fa", "user.disable_2fa", "user.reset_2fa",
			"user.regenerate_recovery_codes", "user.revoke_trusted_browsers",
		},
	},
	"integrations": {
		Badge:     "Интеграции",
		AdminOnly: true,
		Actions: []string{
			"integrations.ldap.save", "integrations.ldap.test", "integrations.ldap.toggle",
			"integrations.keycloak.save", "integrations.keycloak.test", "integrations.keycloak.toggle",
			"integrations.mail.save", "integrations.mail.test", "integrations.mail.toggle",
			"integrations.device_api.save", "integrations.device_api.test", "integrations.device_api.toggle",
			"integrations.device_api.sync_all", "integrations.device_api.retry",
		},
	},
	"certificates": {
		Badge: "Сертификаты",
		Actions: []string{
			"secure_boot.generate", "secure_boot.csr", "secure_boot.import",
			"secure_boot.resign", "secure_boot.disable", "secure_boot.restore",
			"secure_boot.delete_archived",
		},
	},
}

var entityHistoryActionLabels = map[string]string{
	"software.create":                 "Создан пакет ПО",
	"software.update":                 "Изменены параметры пакета ПО",
	"software.upload":                 "Загружены файлы пакета ПО",
	"software.file_delete":            "Удалён файл пакета ПО",
	"software.rescan":                 "Пересканирован пакет ПО",
	"software.sync":                   "Синхронизация каталога ПО с диском",
	"software.delete":                 "Удалён пакет ПО",
	"software_bundle.create":          "Создан набор ПО",
	"software_bundle.update":          "Изменён набор ПО",
	"software_bundle.delete":          "Удалён набор ПО",
	"os_drivers.create":               "Создан пакет драйверов ОС",
	"os_drivers.import":               "Импортирован пакет драйверов ОС",
	"os_drivers.update":               "Обновлены свойства пакета драйверов ОС",
	"os_drivers.add_items":            "Добавлены файлы в пакет драйверов ОС",
	"os_drivers.delete_items":         "Удалены файлы из пакета драйверов ОС",
	"os_drivers.delete_infs":          "Удалены драйверы (INF) из пакета драйверов ОС",
	"os_drivers.move_infs":            "Перенесены драйверы (INF) в пакете драйверов ОС",
	"os_drivers.create_folder":        "Создана подпапка в пакете драйверов ОС",
	"os_drivers.rename_item":          "Переименована подпапка драйверов ОС",
	"os_drivers.toggle_pack":          "Переключён пакет драйверов ОС",
	"os_drivers.toggle_batch":         "Массовое переключение пакетов драйверов ОС",
	"os_drivers.toggle_item":          "Переключена подпапка драйверов ОС",
	"os_drivers.scan":                 "Пересканирование каталога драйверов ОС",
	"os_drivers.delete":               "Удалён пакет драйверов ОС",
	"driver.import":                   "Импортирован пакет драйверов WinPE",
	"driver-package.update":           "Обновлены свойства пакета WinPE",
	"driver-package.delete":           "Удалён пакет драйверов WinPE",
	"driver-config.create":            "Создана конфигурация драйверов WinPE",
	"driver-config.rename":            "Переименована конфигурация WinPE",
	"driver-config.delete":            "Удалена конфигурация драйверов WinPE",
	"iso.upload":                      "Загружен образ ISO",
	"iso.download_url":                "Скачан образ ISO по URL",
	"iso.inspect":                     "Проверен образ ISO",
	"iso.delete":                      "Удалён образ ISO",
	"iso.migrate_start":               "Запущено перемещение образа ISO",
	"iso.migrate":                     "Перемещён образ ISO между хранилищами",
	"iso.migrate_cancel":              "Отменено перемещение образа ISO",
	"image.name":                      "Изменено название образа",
	"images.scan.requested":           "Запущено сканирование хранилищ",
	"boot-wim.inspect":                "Проверен образ boot.wim",
	"boot-wim.rename":                 "Переименован образ boot.wim",
	"boot-wim.delete":                 "Удалён образ boot.wim",
	"install-wim.inspect":             "Проверен образ install.wim",
	"install-wim.rename":              "Переименован образ install.wim",
	"install-wim.delete":              "Удалён образ install.wim",
	"windows-profile.prepare":         "Подготовлен профиль Windows",
	"windows-profile.delete":          "Удалён профиль Windows",
	"ubuntu-source.inspect":           "Проверен источник Ubuntu",
	"ubuntu-source.prepare":           "Подготовлен источник Ubuntu",
	"linux-source.inspect":            "Проверен источник Linux",
	"memtest-source.inspect":          "Проверен образ Memtest86+",
	"mac_rule.add":                    "Добавлено правило по префиксу MAC",
	"mac_rule.edit":                   "Изменено правило по префиксу MAC",
	"mac_rule.delete":                 "Удалено правило по префиксу MAC",
	"machine.add":                     "Добавлена машина",
	"machine.edit":                    "Изменена карточка машины",
	"machine.delete":                  "Удалена машина",
	"machine.import":                  "Импортирован список машин",
	"machine.attention.ack":           "Снят маркер «Требует внимания»",
	"machine.attention_policy.update": "Обновлены настройки контроля машин",
	"machine.local_boot.set":          "Включена загрузка с локального диска",
	"machine.local_boot.clear":        "Сброшена пометка загрузки с диска",
	"machine.network_driver":          "Изменён сетевой драйвер машины",
	"machine.history.clear":           "Очищена история машины",
	"storage.rename":                  "Переименовано хранилище",
	"storage.local_dir.add":           "Добавлен локальный каталог хранилища",
	"storage.local_dir.delete":        "Удалён локальный каталог хранилища",
	"storage.file_server":             "Изменены настройки SMB/SFTP-сервера",
	"storage.data_relocate":           "Перенесены данные OMB на другой диск",
	"storage.data_cleanup":            "Очищена резервная копия переноса данных",
	"storage-recovery.update":         "Обновлены настройки автовосстановления хранилищ",
	"storage-recovery.run":            "Запущено восстановление хранилищ",
	"storage.background_tasks":        "Обновлены фоновые задачи хранилищ",
	"maintenance.enable":              "Включён режим обслуживания",
	"maintenance.disable":             "Выключен режим обслуживания",
	"user.create":                     "Создан пользователь",
	"user.change":                     "Изменены права или статус пользователя",
	"user.delete":                     "Удалён пользователь",
	"user.reset-password":             "Сброшен пароль пользователя",
	"user.file_access":                "Изменён доступ пользователя к SMB/SFTP",
	"user.password-policy":            "Изменена политика паролей",
	"users.security-policy":           "Изменена политика безопасности",
	"user.enable_2fa":                 "Включена 2FA",
	"user.disable_2fa":                "Отключена 2FA",
	"user.reset_2fa":                  "Сброшена 2FA пользователя",
	"user.regenerate_recovery_codes":  "Обновлены резервные коды 2FA",
	"user.revoke_trusted_browsers":    "Отозваны доверенные браузеры",
	"integrations.ldap.save":          "Сохранены настройки AD / LDAP",
	"integrations.ldap.test":          "Проверка подключения AD / LDAP",
	"integrations.ldap.toggle":        "Переключена интеграция AD / LDAP",
	"integrations.keycloak.save":      "Сохранены настройки Keycloak",
	"integrations.keycloak.test":      "Проверка подключения Keycloak",
	"integrations.keycloak.toggle":    "Переключена интеграция Keycloak",
	"integrations.mail.save":          "Сохранены настройки почты (EWS / SMTP)",
	"integrations.mail.test":          "Тестовая отправка почты",
	"integrations.mail.toggle":        "Переключён почтовый коннектор",
	"integrations.device_api.save":    "Сохранены настройки API-коннектора устройств",
	"integrations.device_api.test":    "Проверка подключения API-коннектора устройств",
	"integrations.device_api.toggle":  "Переключён API-коннектор устройств",
	"integrations.device_api.sync_all": "Запущена синхронизация всех машин в API",
	"integrations.device_api.retry":   "Повторная отправка записи в API-коннектор",
	"machine.report.mail":             "Отправлен отчёт установки по почте",
	"machine.api.send":                "Отправлен снимок машины в API",
	"secure_boot.generate":            "Сгенерирован сертификат Secure Boot",
	"secure_boot.csr":                 "Создан CSR для Secure Boot",
	"secure_boot.import":              "Импортирован сертификат Secure Boot",
	"secure_boot.resign":              "Переподписаны загрузчики Secure Boot",
	"secure_boot.disable":             "Отключена подпись Secure Boot",
	"secure_boot.restore":             "Восстановлен архивный сертификат Secure Boot",
	"secure_boot.delete_archived":     "Удалён архивный сертификат Secure Boot",
}

type entityHistoryRowJSON struct {
	ID         int64  `json:"id"`
	Action     string `json:"action"`
	Label      string `json:"label"`
	OK         bool   `json:"ok"`
	Result     string `json:"result"`
	OccurredAt string `json:"occurred_at_display"`
	ActorName  string `json:"actor_name"`
	Detail     string `json:"detail"`
}

func (s *Server) entityHistoryAPI(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	lang := normalizeLanguage(info.User.Language)
	scope := strings.ToLower(strings.TrimSpace(r.PathValue("scope")))
	def, ok := entityHistoryScopes[scope]
	if !ok {
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"ok": false, "detail": translate(lang, "Раздел истории не найден")})
		return
	}
	if def.AdminOnly && info.User.Role != "admin" {
		writeJSONStatus(w, http.StatusForbidden, map[string]any{"ok": false, "detail": translate(lang, "Недостаточно прав")})
		return
	}
	hs, hasHS := s.entityHistoryStore()
	if !hasHS {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "detail": translate(lang, "Лента изменений недоступна")})
		return
	}
	entityMatch := strings.TrimSpace(r.URL.Query().Get("entity"))
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	beforeID, _ := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("before_id")), 10, 64)
	limit, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("limit")))
	if limit <= 0 || limit > 100 {
		limit = 50
	}

	recs, hasMore, err := hs.ListAuditByActions(r.Context(), def.Actions, entityMatch, query, beforeID, limit)
	if err != nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "detail": translate(lang, "Не удалось загрузить историю изменений")})
		return
	}

	items := make([]entityHistoryRowJSON, 0, len(recs))
	var nextBefore int64
	for _, rec := range recs {
		_, disp := formatScriptRevTime(rec.OccurredAt)
		lbl := entityHistoryActionLabels[rec.Action]
		if lbl == "" {
			lbl = rec.Action
		} else {
			lbl = translate(lang, lbl)
		}
		items = append(items, entityHistoryRowJSON{
			ID:         rec.ID,
			Action:     rec.Action,
			Label:      lbl,
			OK:         rec.Result == "ok",
			Result:     rec.Result,
			OccurredAt: disp,
			ActorName:  rec.ActorName,
			Detail:     rec.Detail,
		})
		nextBefore = rec.ID
	}

	writeJSONStatus(w, http.StatusOK, map[string]any{
		"ok":             true,
		"scope":          scope,
		"badge":          translate(lang, def.Badge),
		"items":          items,
		"has_more":       hasMore,
		"next_before_id": nextBefore,
	})
}
