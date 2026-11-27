package control

import (
	"net/url"
	"strings"
	"time"

	"omb/internal/boot"
)

// ubuntuInstallLiveWindow keeps a machine visible on «Сейчас» while Subiquity
// or Curtin is installing Ubuntu between webhook milestones.
const ubuntuInstallLiveWindow = 30 * time.Minute

type ubuntuReportInfo struct {
	Stage string // start, storage, install, packages, late, done, error
	Name  string
	Desc  string
}

func parseUbuntuReportEvent(e boot.Event) (ubuntuReportInfo, bool) {
	if e.Kind != "ubuntu_install" {
		return ubuntuReportInfo{}, false
	}
	u, err := url.Parse(e.Path)
	if err != nil {
		return ubuntuReportInfo{}, false
	}
	q := u.Query()
	stage := strings.TrimSpace(q.Get("stage"))
	switch stage {
	case "start", "storage", "install", "packages", "late", "done", "error":
	default:
		return ubuntuReportInfo{}, false
	}
	return ubuntuReportInfo{
		Stage: stage,
		Name:  strings.TrimSpace(q.Get("name")),
		Desc:  strings.TrimSpace(q.Get("desc")),
	}, true
}

func ubuntuStep(e boot.Event, info ubuntuReportInfo) machineStep {
	raw := info.Desc
	if raw == "" {
		raw = info.Name
	}
	step := machineStep{
		At:           e.At,
		Stage:        "Установка",
		Raw:          raw,
		ubuntuStage:  info.Stage,
		ubuntuDetail: info.Desc,
	}
	switch info.Stage {
	case "start":
		step.Text = "Запуск установщика Ubuntu"
	case "storage":
		step.Text = "Разметка диска Ubuntu"
	case "install":
		step.Text = "Установка системы Ubuntu"
	case "packages":
		step.Text = "Установка пакетов Ubuntu"
	case "late":
		step.Text = "Выполнение late-commands"
	case "done":
		step.Text = "Ubuntu установлена, перезагрузка"
	case "error":
		step.Text = "Ошибка установки Ubuntu"
		step.Failed = true
	}
	return step
}

func ubuntuPhaseTrailLabel(phase string) string {
	switch phase {
	case "start":
		return "Ubuntu: запуск"
	case "storage":
		return "Ubuntu: разметка диска"
	case "install":
		return "Ubuntu: установка системы"
	case "packages":
		return "Ubuntu: пакеты"
	case "late":
		return "Ubuntu: late-commands"
	default:
		return "устанавливается Ubuntu"
	}
}
