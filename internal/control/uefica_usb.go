package control

import (
	_ "embed"
	"fmt"
	"net/http"
)

// «Библиотека → USB-носители»: lightweight FAT32 USB certificate kit and
// platform instructions for enrolling the active OMB Secure Boot certificate
// into UEFI db via BIOS Setup.

//go:embed usb.js
var usbJS []byte

func usbScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	_, _ = w.Write(usbJS)
}

type usbView struct {
	HasCert               bool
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

// Archive is the file name the USB certificate kit download gets.
func (v usbView) Archive() string {
	short := v.SecureBootCertShort()
	if short == "" {
		return "omb-usb-cert.zip"
	}
	return fmt.Sprintf("omb-usb-cert-%s.zip", short)
}

func (s *Server) usbPage(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	view := &usbView{}
	if sbStore := s.secureBootStore(); sbStore != nil {
		if cert, ok, err := sbStore.ActiveSecureBootCert(r.Context()); err == nil && ok {
			view.HasCert = true
			view.SecureBootCertSubject = cert.Subject
			view.SecureBootCertSHA256 = cert.CertSHA256
		}
	}
	render(w, "usb", pageData{
		Info: info,
		USB:  view,
	})
}

func (s *Server) usbCertKit(w http.ResponseWriter, r *http.Request) {
	sbStore := s.secureBootStore()
	if sbStore == nil {
		http.Error(w, "Secure Boot store unavailable", http.StatusServiceUnavailable)
		return
	}
	cert, ok, err := sbStore.ActiveSecureBootCert(r.Context())
	if err != nil {
		http.Error(w, "Failed to load certificate", http.StatusInternalServerError)
		return
	}
	if !ok {
		http.Error(w, "Active Secure Boot certificate is not configured", http.StatusNotFound)
		return
	}
	zipBytes, err := BuildSecureBootKitZip(cert)
	if err != nil {
		http.Error(w, "Failed to build USB kit", http.StatusInternalServerError)
		return
	}
	short := cert.CertSHA256
	if len(short) > 8 {
		short = short[:8]
	}
	filename := fmt.Sprintf("omb-usb-cert-%s.zip", short)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(zipBytes)))
	_, _ = w.Write(zipBytes)
}
