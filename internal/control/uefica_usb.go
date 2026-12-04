package control

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"omb/internal/ueficausb"
)

// «Библиотека → USB-носители»: the WinPE USB stick that enables the
// Microsoft UEFI CA key, built from a ready ISO profile with the chosen
// boot loader. The browser streams a cached download directly.

//go:embed usb.js
var usbJS []byte

func usbScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	_, _ = w.Write(usbJS)
}

// usbProfile is a ready ISO profile offered for the stick, with the sizes of
// its archives already in the Agent's cache by loader ("2011", "2023").
type usbProfile struct {
	ID     int64
	Title  string
	Path   string
	Cached map[string]int64
}

type usbView struct {
	Profiles              []usbProfile
	Selected              usbProfile
	Loader                string
	Operation             *Operation
	SecureBootCertSubject string
	SecureBootCertSHA256  string
}

// SecureBootCertShort returns the first 8 hex characters of the active cert SHA-256.
func (v usbView) SecureBootCertShort() string {
	if len(v.SecureBootCertSHA256) <= 8 {
		return v.SecureBootCertSHA256
	}
	return v.SecureBootCertSHA256[:8]
}

// Archive is the file name the download gets.
func (v usbView) Archive() string {
	return fmt.Sprintf("omb-uefica-%d-%s.zip", v.Selected.ID, v.Loader)
}

func (s *Server) usbPage(w http.ResponseWriter, r *http.Request) {
	data := s.profileLibraryData(r)
	view := &usbView{Loader: "2011"}
	cached := map[int64]map[string]int64{}
	if s.UEFICAUSB != nil {
		if list, err := s.UEFICAUSB.UEFICAUSBArchives(r.Context()); err == nil {
			for _, a := range list {
				if cached[a.ProfileID] == nil {
					cached[a.ProfileID] = map[string]int64{}
				}
				cached[a.ProfileID][string(a.Loader)] = a.Size
			}
		}
	}
	for _, p := range data.WindowsProfiles {
		if p.State == "ready" && p.BootMode == "" {
			view.Profiles = append(view.Profiles, usbProfile{ID: p.ID, Title: p.Title, Path: p.Path, Cached: cached[p.ID]})
		}
	}
	form := r.URL.Query()
	if posted := pageForm(r); posted != nil {
		form = posted
	}
	if loader := form.Get("loader"); loader == "2011" || loader == "2023" {
		view.Loader = loader
	}
	want, _ := strconv.ParseInt(form.Get("profile_id"), 10, 64)
	for i, p := range view.Profiles {
		if i == 0 || p.ID == want {
			view.Selected = p
		}
	}
	if id := form.Get("operation"); id != "" {
		user := requestInfo(r).User
		for _, operation := range s.ops().Snapshot(user.Role, normalizeLanguage(user.Language)).Items {
			if operation.ID == id && operation.Kind == "usb_build" {
				view.Operation = &operation
				break
			}
		}
	}
	if sbStore := s.secureBootStore(); sbStore != nil {
		if cert, ok, err := sbStore.ActiveSecureBootCert(r.Context()); err == nil && ok {
			view.SecureBootCertSubject = cert.Subject
			view.SecureBootCertSHA256 = cert.CertSHA256
		}
	}
	data.USB = view
	render(w, "usb", data)
}

func (s *Server) ueficaUSBProfile(r *http.Request) (WindowsProfile, string, int, error) {
	if s.UEFICAUSB == nil {
		return WindowsProfile{}, "", http.StatusServiceUnavailable, errors.New("Сборка флешки недоступна")
	}
	loader := r.FormValue("loader")
	if loader != "2011" && loader != "2023" {
		return WindowsProfile{}, "", http.StatusBadRequest, errors.New("Неизвестный загрузчик")
	}
	id, err := strconv.ParseInt(r.FormValue("profile_id"), 10, 64)
	if err == nil && id > 0 {
		profiles, err := s.Store.WindowsProfiles(r.Context())
		if err != nil {
			return WindowsProfile{}, "", http.StatusInternalServerError, errors.New("Не удалось прочитать профили Windows ISO")
		}
		for _, p := range profiles {
			if p.ID == id && p.State == "ready" && p.BootMode == "" {
				return p, loader, 0, nil
			}
		}
	}
	return WindowsProfile{}, "", http.StatusNotFound, errors.New("Профиль не подготовлен")
}

func (s *Server) ueficaUSBDownload(w http.ResponseWriter, r *http.Request) {
	profile, loader, status, err := s.ueficaUSBProfile(r)
	if err != nil {
		writeFormOperationError(w, r, status, err.Error())
		return
	}
	id := profile.ID
	result, err := s.UEFICAUSB.CachedUEFICAUSB(r.Context(), id, loader)
	if err == nil {
		s.streamUEFICAUSB(w, r, id, loader, result)
		return
	}
	if !errors.Is(err, ueficausb.ErrMissing) {
		writeFormOperationError(w, r, http.StatusBadGateway, "Не удалось проверить архив USB")
		return
	}
	query := url.Values{"profile_id": {strconv.FormatInt(id, 10)}, "loader": {loader}}
	download := "/usb/uefica/download?" + query.Encode()
	user := requestInfo(r).User
	detail := fmt.Sprintf("%d-%s", id, loader)
	center := s.ops()
	taskID, _, err := center.runner.Enqueue(TaskRequest{
		Lane: "usb", DedupKey: "usb:" + detail, Kind: "usb_build", Category: "usb",
		Title: "Сборка USB UEFI CA", Object: profile.Title, Author: user.Username, EventLink: "/usb",
		Permission: "images",
		Run: func(ctx context.Context, progress *TaskProgress) (TaskResult, error) {
			progress.SetStage("build", "Сборка USB UEFI CA")
			_, err := s.UEFICAUSB.BuildUEFICAUSB(ctx, id, loader)
			auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			if err != nil {
				log.Printf("uefica-usb %s: %v", detail, err)
				_ = s.Store.Audit(auditCtx, user.ID, "uefica-usb.build", "error", detail)
				return TaskResult{}, errors.New("Не удалось собрать флешку")
			}
			_ = s.Store.Audit(auditCtx, user.ID, "uefica-usb.build", "ok", detail)
			return TaskResult{
				Detail:  "Архив USB готов",
				Actions: []OperationAction{{Kind: "download", Label: "Скачать ZIP", Href: download}},
			}, nil
		},
	})
	if err != nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Не удалось поставить операцию в очередь")
		return
	}
	query.Set("operation", taskID)
	writeAsyncAccepted(w, r, "/usb?"+query.Encode(), "Сборка USB запущена в фоне", taskID, center)
}

func (s *Server) ueficaUSBCachedDownload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	profile, loader, status, err := s.ueficaUSBProfile(r)
	if err != nil {
		writeFormOperationError(w, r, status, err.Error())
		return
	}
	result, err := s.UEFICAUSB.CachedUEFICAUSB(r.Context(), profile.ID, loader)
	if errors.Is(err, ueficausb.ErrMissing) {
		writeFormOperationError(w, r, http.StatusNotFound, "Соберите архив USB заново")
		return
	}
	if err != nil {
		writeFormOperationError(w, r, http.StatusBadGateway, "Не удалось проверить архив USB")
		return
	}
	s.streamUEFICAUSB(w, r, profile.ID, loader, result)
}

func setUSBDownloadHeaders(w http.ResponseWriter, id int64, loader string, size int64) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="omb-uefica-%d-%s.zip"`, id, loader))
}

func (s *Server) streamUEFICAUSB(w http.ResponseWriter, r *http.Request, id int64, loader string, result ueficausb.Result) {
	if r.Method == http.MethodHead {
		setUSBDownloadHeaders(w, id, loader, result.Size)
		w.WriteHeader(http.StatusOK)
		return
	}
	detail := fmt.Sprintf("%d-%s", id, loader)
	user := requestInfo(r).User.ID
	audit := func(outcome string) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Second)
		defer cancel()
		_ = s.Store.Audit(ctx, user, "uefica-usb.download", outcome, detail)
	}
	body, size, err := s.UEFICAUSB.OpenUEFICAUSB(r.Context(), result.Key)
	if err != nil {
		log.Printf("uefica-usb %s: %v", detail, err)
		audit("error")
		writeFormOperationError(w, r, http.StatusBadGateway, "Не удалось скачать архив USB")
		return
	}
	defer body.Close()
	// The archive is several hundred megabytes: lift the server's write timeout.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Hour))
	setUSBDownloadHeaders(w, id, loader, size)
	outcome := "ok"
	if n, err := io.Copy(w, body); err != nil || n != size {
		outcome = "error"
	}
	audit(outcome)
}
