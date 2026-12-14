package control

import (
	_ "embed"
	"net/http"
	"strconv"
	"strings"
)

// editDraft applies change to the current draft under the draft lock, saves it
// and returns to the menu page.
func (s *Server) editDraft(w http.ResponseWriter, r *http.Request, action, message string, change func(*MenuDraft) error) {
	if !s.lockIdleMenuDraft() {
		writeFormOperationError(w, r, http.StatusConflict, errMenuPublishing.Error())
		return
	}
	defer s.draftMu.Unlock()
	draft, _, err := s.currentDraft(r.Context())
	if err != nil {
		http.Error(w, "Не удалось прочитать черновик меню", http.StatusServiceUnavailable)
		return
	}
	if err := change(&draft); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.Store.SaveMenuDraft(r.Context(), draft); err != nil {
		http.Error(w, "Не удалось сохранить черновик меню", http.StatusServiceUnavailable)
		return
	}
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, action, "ok", r.PathValue("key"))
	target := "/menu?message=" + strings.ReplaceAll(message, " ", "+")
	if r.FormValue("return") == "/installations" {
		target = "/installations?message=" + strings.ReplaceAll(message, " ", "+")
	} else if edit := "/installations/" + strings.TrimPrefix(r.PathValue("key"), "install_") + "/edit"; action == "menu.draft.remove" && menuItemKey.MatchString(r.PathValue("key")) && r.FormValue("return") == edit {
		target = edit + "?message=" + strings.ReplaceAll(message, " ", "+")
	} else if action == "menu.draft.local_timer" {
		target += "&item=autoboot"
	} else if action == "menu.draft.default" && r.PathValue("key") == "local" {
		target += "&item=local"
	} else if action == "menu.draft.diagnostics" {
		target += "&item=diagnostics"
	} else if key := r.PathValue("key"); menuItemKey.MatchString(key) && action != "menu.draft.remove" {
		// Keep the edited item selected on the menu page.
		target += "&item=" + key
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

type draftError string

func (e draftError) Error() string { return string(e) }

const errItemNotInMenu = draftError("Пункт не найден в меню")

func draftItemIndex(d *MenuDraft, key string) int {
	for i, item := range d.Items {
		if menuDraftItemKey(item) == key {
			return i
		}
	}
	return -1
}

func parentMenuFolder(folder string) string {
	folder = strings.TrimSpace(folder)
	if folder == "" || folder == defaultMenuFolder {
		return ""
	}
	if idx := strings.LastIndex(folder, "/"); idx >= 0 {
		return folder[:idx]
	}
	return ""
}

func (s *Server) menuItemMove(w http.ResponseWriter, r *http.Request) {
	dir := r.FormValue("dir")
	msg := "Порядок изменён"
	if dir == "parent" {
		msg = "Пункт перемещён"
	}
	s.editDraft(w, r, "menu.draft.move", msg, func(d *MenuDraft) error {
		i := draftItemIndex(d, r.PathValue("key"))
		if i < 0 {
			return errItemNotInMenu
		}
		if dir == "parent" {
			if d.Items[i].Folder != "" && d.Items[i].Folder != defaultMenuFolder {
				d.Items[i].Folder = parentMenuFolder(d.Items[i].Folder)
			}
			return nil
		}
		folder := d.Items[i].Folder
		step := 1
		if dir == "up" {
			step = -1
		}
		for j := i + step; j >= 0 && j < len(d.Items); j += step {
			if d.Items[j].Folder == folder {
				d.Items[i], d.Items[j] = d.Items[j], d.Items[i]
				break
			}
		}
		return nil
	})
}

func (s *Server) menuItemRemove(w http.ResponseWriter, r *http.Request) {
	s.editDraft(w, r, "menu.draft.remove", "Пункт убран из меню", func(d *MenuDraft) error {
		i := draftItemIndex(d, r.PathValue("key"))
		if i < 0 {
			return errItemNotInMenu
		}
		if d.DefaultInstallationID == d.Items[i].InstallationID {
			d.DefaultInstallationID = 0
		}
		d.Items = append(d.Items[:i], d.Items[i+1:]...)
		return nil
	})
}

func (s *Server) menuItemsRemoveBatch(w http.ResponseWriter, r *http.Request) {
	msg := "Пункты убраны из меню"
	if len(r.Form["key"]) == 1 {
		msg = "Пункт убран из меню"
	}
	s.editDraft(w, r, "menu.draft.remove_batch", msg, func(d *MenuDraft) error {
		wanted := make(map[string]bool, len(r.Form["key"]))
		for _, k := range r.Form["key"] {
			if k = strings.TrimSpace(k); k != "" {
				wanted[k] = true
			}
		}
		if len(wanted) == 0 {
			return draftError("Выберите хотя бы один пункт меню")
		}
		kept := make([]MenuDraftItem, 0, len(d.Items))
		removed := 0
		for _, item := range d.Items {
			if wanted[menuDraftItemKey(item)] {
				if d.DefaultInstallationID == item.InstallationID {
					d.DefaultInstallationID = 0
				}
				removed++
				continue
			}
			kept = append(kept, item)
		}
		if removed == 0 {
			return errItemNotInMenu
		}
		d.Items = kept
		return nil
	})
}

func (s *Server) menuItemRename(w http.ResponseWriter, r *http.Request) {
	s.editDraft(w, r, "menu.draft.title", "Пункт изменён", func(d *MenuDraft) error {
		i := draftItemIndex(d, r.PathValue("key"))
		if i < 0 {
			return errItemNotInMenu
		}
		title, folder := strings.TrimSpace(r.FormValue("title")), strings.TrimSpace(r.FormValue("folder"))
		if title == "" {
			return draftError("Укажите название")
		}
		if !safeMenuText(title, 80) || !isASCII(title) {
			return draftError("Название в меню — только латиница, цифры и простые знаки, до 80 символов")
		}
		if !isASCII(folder) {
			return draftError("Каталог в меню — только латиница, цифры и простые знаки")
		}
		if validateMenuFolder(folder) != nil {
			return draftError("Недопустимый каталог в меню")
		}
		items, err := s.Store.Installations(r.Context())
		if err != nil {
			return draftError("Не удалось прочитать загрузку")
		}
		var inst Installation
		found := false
		for _, item := range items {
			if item.ID == d.Items[i].InstallationID {
				inst, found = item, true
				break
			}
		}
		if !found {
			return draftError("Загрузка не найдена")
		}
		if inst.Title != title {
			inst.Title = title
			if hs, ok := s.Store.(InstallationHistoryStore); ok {
				saved, _, saveErr := hs.SaveInstallation(r.Context(), inst, InstallationSaveOptions{
					Actor: requestInfo(r).User,
				})
				if saveErr != nil {
					return draftError("Не удалось сохранить загрузку")
				}
				inst = saved
			} else if err := s.Store.UpdateInstallation(r.Context(), inst); err != nil {
				return draftError("Не удалось сохранить загрузку")
			}
			s.InvalidateResourceAuthorsCache()
			if d.Items[i].Components != nil {
				d.Items[i].Components = installationComponents(inst)
			}
		}
		d.Items[i].Title, d.Items[i].Folder = title, folder
		return nil
	})
}

// menuDiagnostics edits the built-in diagnostics item's label and message.
func (s *Server) menuDiagnostics(w http.ResponseWriter, r *http.Request) {
	s.editDraft(w, r, "menu.draft.diagnostics", "Диагностический пункт сохранён", func(d *MenuDraft) error {
		label, message := r.FormValue("label"), r.FormValue("message")
		if !isASCII(label) || !isASCII(message) {
			return draftError("Текст меню — только латиница, цифры и простые знаки")
		}
		if !safeMenuText(label, 80) || !safeMenuText(message, 120) {
			return draftError("Недопустимый текст меню")
		}
		d.Label, d.Message = label, message
		d.NoDiagnostics = r.FormValue("diagnostics_on") != "on"
		return nil
	})
}

// menuLocalTimer controls automatic boot for the menu.
func (s *Server) menuLocalTimer(w http.ResponseWriter, r *http.Request) {
	s.editDraft(w, r, "menu.draft.local_timer", "Таймер автозагрузки сохранён", func(d *MenuDraft) error {
		timerOn := r.FormValue("local_timer") == "on"
		seconds, err := strconv.Atoi(strings.TrimSpace(r.FormValue("local_timeout")))
		valid := err == nil && seconds >= 1 && seconds <= maxLocalTimeout
		if timerOn && !valid {
			return draftError("Время автозагрузки — от 1 до 3600 секунд")
		}
		if raw := r.FormValue("default_installation_id"); raw != "" {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || id < 0 || (id > 0 && draftItemIndex(d, "install_"+raw) < 0) {
				return draftError("Выберите загрузку из меню")
			}
			d.DefaultInstallationID = id
		}
		if valid {
			d.LocalTimeout = seconds
		}
		d.NoLocalTimer = !timerOn
		return nil
	})
}

func (s *Server) menuSetDefault(w http.ResponseWriter, r *http.Request) {
	s.editDraft(w, r, "menu.draft.default", "Загрузка по умолчанию сохранена", func(d *MenuDraft) error {
		key := r.PathValue("key")
		if key == "local" {
			d.DefaultInstallationID = 0
			return nil
		}
		i := draftItemIndex(d, key)
		if i < 0 {
			return errItemNotInMenu
		}
		d.DefaultInstallationID = d.Items[i].InstallationID
		return nil
	})
}

// menuOrder sets the draft's item order (and optionally folders) from the keys
// sent in their new order. The keys must be exactly the draft's items.
func (s *Server) menuOrder(w http.ResponseWriter, r *http.Request) {
	s.editDraft(w, r, "menu.draft.order", "Порядок изменён", func(d *MenuDraft) error {
		keys := r.Form["key"]
		if len(keys) != len(d.Items) {
			return draftError("Порядок не совпадает с пунктами меню")
		}
		folders := r.Form["folder"]
		hasFolders := len(folders) > 0
		if hasFolders && len(folders) != len(keys) {
			return draftError("Порядок не совпадает с пунктами меню")
		}
		byKey := map[string]MenuDraftItem{}
		for _, item := range d.Items {
			byKey[menuDraftItemKey(item)] = item
		}
		ordered := make([]MenuDraftItem, 0, len(keys))
		for idx, key := range keys {
			item, ok := byKey[key]
			if !ok {
				return draftError("Порядок не совпадает с пунктами меню")
			}
			delete(byKey, key)
			if hasFolders {
				folder := strings.TrimSpace(folders[idx])
				if !isASCII(folder) {
					return draftError("Каталог в меню — только латиница, цифры и простые знаки")
				}
				if validateMenuFolder(folder) != nil {
					return draftError("Недопустимый каталог в меню")
				}
				item.Folder = folder
			}
			ordered = append(ordered, item)
		}
		d.Items = ordered
		return nil
	})
}

//go:embed menu_order.js
var menuOrderJS []byte

func menuOrderScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(menuOrderJS)
}

// InstallationIndex returns the placement of id, or -1 when absent.
func (d MenuDraft) InstallationIndex(id int64) int {
	for i, item := range d.Items {
		if item.InstallationID == id && id > 0 {
			return i
		}
	}
	return -1
}

// AddInstallation copies the installation's base title and folder into the draft.
func (d *MenuDraft) AddInstallation(item Installation) error {
	if item.ID <= 0 {
		return draftError("installation ID must be positive")
	}
	if d.InstallationIndex(item.ID) >= 0 {
		return draftError("installation is already in menu")
	}
	d.Items = append(d.Items, MenuDraftItem{InstallationID: item.ID, Title: item.Title, Folder: item.Folder})
	return nil
}

func (d *MenuDraft) RemoveInstallation(id int64) error {
	i := d.InstallationIndex(id)
	if i < 0 {
		return errItemNotInMenu
	}
	if d.DefaultInstallationID == d.Items[i].InstallationID {
		d.DefaultInstallationID = 0
	}
	d.Items = append(d.Items[:i], d.Items[i+1:]...)
	return nil
}

// MoveInstallation moves a placement by offset; moves beyond the ends do nothing.
func (d *MenuDraft) MoveInstallation(id int64, offset int) error {
	i := d.InstallationIndex(id)
	if i < 0 {
		return errItemNotInMenu
	}
	if offset < -i || offset >= len(d.Items)-i {
		return nil
	}
	j := i + offset
	item := d.Items[i]
	if j < i {
		copy(d.Items[j+1:i+1], d.Items[j:i])
	} else {
		copy(d.Items[i:j], d.Items[i+1:j+1])
	}
	d.Items[j] = item
	return nil
}

func (d *MenuDraft) UpdateInstallation(id int64, title, folder string) error {
	i := d.InstallationIndex(id)
	if i < 0 {
		return errItemNotInMenu
	}
	if title != "" && (!safeMenuText(title, 80) || !isASCII(title)) {
		return draftError("invalid menu title")
	}
	if !isASCII(folder) || validateMenuFolder(folder) != nil {
		return draftError("invalid menu folder")
	}
	d.Items[i].Title, d.Items[i].Folder = title, folder
	return nil
}

// ReorderInstallations requires every current installation exactly once.
func (d *MenuDraft) ReorderInstallations(ids []int64) error {
	if len(ids) != len(d.Items) {
		return draftError("order must contain every installation")
	}
	byID := make(map[int64]MenuDraftItem, len(d.Items))
	for _, item := range d.Items {
		byID[item.InstallationID] = item
	}
	ordered := make([]MenuDraftItem, 0, len(ids))
	for _, id := range ids {
		item, ok := byID[id]
		if id <= 0 || !ok {
			return draftError("order must contain every installation")
		}
		delete(byID, id)
		ordered = append(ordered, item)
	}
	d.Items = ordered
	return nil
}
