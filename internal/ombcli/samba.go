package ombcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"omb/internal/agent"
)

const DefaultAgentSocketPath = "/run/omb/agent.sock"

// SambaReload triggers omb-agent POST /local-smb/reload so custom *.conf files
// in /etc/samba/omb-custom.d are validated, included into smb.conf, and loaded by smbd.
func (a *App) SambaReload(ctx context.Context) error {
	if a.euid() != 0 {
		return fmt.Errorf("%s", a.t("Команда samba-reload требует прав root (sudo).", "samba-reload must be run as root (sudo)."))
	}
	sock := a.resolve(DefaultAgentSocketPath)
	client := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(dctx, "unix", sock)
			},
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix/local-smb/reload", nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", a.t("Не удалось связаться с omb-agent", "Failed to contact omb-agent"), err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("omb-agent (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var res agent.LocalSMBReloadResult
	if err := json.Unmarshal(body, &res); err != nil {
		return err
	}

	a.PrintHeader(a.t("перезагрузка конфигурации Samba", "Samba configuration reload"))
	if len(res.Included) == 0 {
		fmt.Fprintln(a.out(), a.t("Пользовательские файлы в /etc/samba/omb-custom.d/*.conf не подключены.", "No custom files included from /etc/samba/omb-custom.d/*.conf."))
	} else {
		fmt.Fprintf(a.out(), "%s %s (%d):\n", a.green("✓"), a.t("Подключены пользовательские конфиги", "Included custom configs"), len(res.Included))
		for _, p := range res.Included {
			fmt.Fprintf(a.out(), "  • %s\n", p)
		}
	}
	if len(res.Warnings) > 0 {
		fmt.Fprintf(a.out(), "\n%s:\n", a.amber(a.t("Пропущено с предупреждениями", "Skipped with warnings")))
		for _, w := range res.Warnings {
			fmt.Fprintf(a.out(), "  ! %s\n", w)
		}
	}
	return nil
}
