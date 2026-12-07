package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"

	"omb/internal/agent"
)

// ControlPortAPI manages omb-control's HTTPS listening port via omb-agent.
type ControlPortAPI interface {
	ControlPort(context.Context) (agent.ControlPortState, error)
	SetControlPort(context.Context, int) (agent.ControlPortApplyResult, error)
}

var _ ControlPortAPI = (*AgentClient)(nil)

type webPortView struct {
	Host    string
	Port    int
	Listen  string
	URL     string
	CanEdit bool
}

func (s *Server) controlPortAPI() ControlPortAPI {
	if s.ControlPort != nil {
		return s.ControlPort
	}
	if s.Agent != nil {
		return s.Agent
	}
	return nil
}

func isValidWebPortHost(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	if ip := net.ParseIP(h); ip != nil {
		return !ip.IsUnspecified()
	}
	hasAlnum := false
	for i := 0; i < len(h); i++ {
		c := h[i]
		switch {
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9'):
			hasAlnum = true
		case c == '-' || c == '.' || c == '_':
		default:
			return false
		}
	}
	return hasAlnum
}

func requestWebPortHost(hostHeader, fallback string) string {
	raw := strings.TrimSpace(hostHeader)
	if raw != "" {
		h := raw
		if split, _, err := net.SplitHostPort(raw); err == nil {
			h = split
		} else if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
			h = raw[1 : len(raw)-1]
		}
		if isValidWebPortHost(h) {
			return h
		}
	}
	return fallback
}

func formatWebPortURL(host string, port int) string {
	if port == 443 {
		if strings.Contains(host, ":") {
			return "https://[" + host + "]"
		}
		return "https://" + host
	}
	return "https://" + net.JoinHostPort(host, strconv.Itoa(port))
}

func (s *Server) loadWebPort(r *http.Request, data *pageData) {
	if s.ListenAddr == "" {
		return
	}
	listenHost, portStr, err := net.SplitHostPort(s.ListenAddr)
	if err != nil {
		return
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return
	}
	if listenHost == "" {
		listenHost = "0.0.0.0"
	}
	host := listenHost
	if r != nil {
		host = requestWebPortHost(r.Host, listenHost)
	}
	data.WebPort = &webPortView{
		Host:    host,
		Port:    port,
		Listen:  net.JoinHostPort(listenHost, strconv.Itoa(port)),
		URL:     formatWebPortURL(host, port),
		CanEdit: s.controlPortAPI() != nil,
	}
}

func wantsJSON(r *http.Request) bool {
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), "application/json")
}

func writeWebPortError(w http.ResponseWriter, r *http.Request, code int, msg string) {
	if wantsJSON(r) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
		return
	}
	http.Error(w, msg, code)
}

func (s *Server) systemWebPortUpdate(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	lang := normalizeLanguage(info.User.Language)
	api := s.controlPortAPI()
	if api == nil {
		writeWebPortError(w, r, http.StatusServiceUnavailable, translate(lang, "Управление портом веб-панели недоступно."))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		writeWebPortError(w, r, http.StatusBadRequest, translate(lang, "Некорректные данные формы."))
		return
	}
	rawPort := strings.TrimSpace(r.FormValue("port"))
	port, err := strconv.Atoi(rawPort)
	if err != nil || agent.ValidateControlPort(port) != nil {
		writeWebPortError(w, r, http.StatusBadRequest, translate(lang, "Допустим порт 443 или свободный порт 1024–65535 (кроме 8080, 445, 2022, 5432)."))
		return
	}

	res, err := api.SetControlPort(r.Context(), port)
	if err != nil {
		msg := err.Error()
		switch {
		case errors.Is(err, agent.ErrInvalidControlPort), errors.Is(err, agent.ErrControlPortUnchanged), strings.Contains(msg, ": 400 "):
			writeWebPortError(w, r, http.StatusBadRequest, translate(lang, "Новый порт совпадает с текущим или недопустим."))
		case errors.Is(err, agent.ErrControlPortInUse), errors.Is(err, agent.ErrControlPortBusy), strings.Contains(msg, ": 409 "):
			writeWebPortError(w, r, http.StatusConflict, translate(lang, "Выбранный порт уже занят или смена порта уже выполняется."))
		default:
			writeWebPortError(w, r, http.StatusBadGateway, translate(lang, "Не удалось применить новый порт веб-панели."))
		}
		return
	}

	if host := requestWebPortHost(r.Host, res.Host); host != "" {
		res.Host = host
		res.URL = formatWebPortURL(host, res.Port)
	}

	if s.Store != nil {
		_ = s.Store.Audit(r.Context(), info.User.ID, "system.web_port", "ok", fmt.Sprintf("old_port=%d new_port=%d", res.OldPort, res.Port))
	}

	if wantsJSON(r) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(res)
		return
	}
	http.Redirect(w, r, res.URL+"/system", http.StatusSeeOther)
}
