package control

import (
	_ "embed"
	"encoding/json"
	"net/http"
)

//go:embed assets/codemirror.bundle.js
var codeMirrorBundleJS []byte

//go:embed code_editor.js
var codeEditorJS []byte

func codeMirrorBundleScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(codeMirrorBundleJS)
}

func codeEditorScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(codeEditorJS)
}

func codeEditorI18NJSON(lang string) string {
	t := func(s string) string { return translate(lang, s) }
	dict := map[string]string{
		"editor_title":   t("Редактор кода"),
		"scripts_title":  t("Скрипты"),
		"xml_component":  t("Компонент XML"),
		"unsaved_chip":   t("Правки в форме"),
		"cancel":         t("Отмена"),
		"apply":          t("Применить"),
		"close":          t("Закрыть"),
		"unsaved_prompt": t("Есть несохранённые правки в редакторе."),
		"stay":           t("Вернуться"),
		"discard":        t("Закрыть без сохранения"),
		"phase":          t("Когда"),
		"type":           t("Тип"),
		"load_file":      t("Загрузить файл"),
		"download":       t("Скачать"),
		"word_wrap":      t("Перенос строк"),
		"search":         t("Поиск"),
		"remove":         t("Убрать"),
		"restore":        t("Вернуть"),
		"add_script":     t("Скрипт"),
		"ln":             t("Стр."),
		"col":            t("стлб."),
		"sel":            t("выд."),
		"lines":          t("строк"),
		"unit_b":         t("Б"),
		"unit_kib":       t("КиБ"),
		"lang_text":      t("Текст"),
		"enc_ps1":        t("UTF-8 с BOM при установке"),
		"enc_utf16":      t("UTF-16 при установке"),
		"enc_ansi":       t("ANSI Windows при установке"),
		"hk_find":        t("поиск"),
		"hk_apply":       t("применить"),
		"hk_close":       t("закрыть"),
		"cm_find":        t("Найти"),
		"cm_replace":     t("Заменить на"),
		"cm_next":        t("далее"),
		"cm_prev":        t("назад"),
		"cm_all":         t("все"),
		"cm_match_case":  t("учёт регистра"),
		"cm_by_word":     t("целое слово"),
		"cm_regexp":      t("рег. выражение"),
		"cm_replace_one":          t("заменить"),
		"cm_replace_all":          t("заменить все"),
		"name":                    t("Имя"),
		"script_name_placeholder": t("Название скрипта"),
		"new_post_script":         t("Новый пост-скрипт"),
		"ps_prefix":               t("Пост-скрипт"),
		"ps_uptodate":             t("актуален"),
		"ps_has_update":           t("Есть обновление"),
		"ps_local":                t("изменён локально"),
		"ps_empty":                t("Пост-скрипты не найдены."),
	}
	b, _ := json.Marshal(dict)
	return string(b)
}
