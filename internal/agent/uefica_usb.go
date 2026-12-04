package agent

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"

	"omb/internal/secureboot"
	"omb/internal/ueficausb"
)

// NewSecureBootCertProvider returns a ueficausb.Builder CertProvider that reads
// the active custom OMB Secure Boot certificate from stateDir/state.json.
func NewSecureBootCertProvider(stateDir string) func() (certDER, esl []byte, sha256 string) {
	return func() ([]byte, []byte, string) {
		st, exists, err := ReadSecureBootState(stateDir)
		if err != nil || !exists || !st.Active || st.CertDERBase64 == "" || st.CertSHA256 == "" {
			return nil, nil, ""
		}
		certDER, err := base64.StdEncoding.DecodeString(st.CertDERBase64)
		if err != nil || len(certDER) == 0 {
			return nil, nil, ""
		}
		var esl []byte
		if st.OwnerGUID != "" {
			if encoded, err := secureboot.EncodeESL(certDER, st.OwnerGUID); err == nil {
				esl = encoded
			}
		}
		return certDER, esl, st.CertSHA256
	}
}

// UEFICAUSBRequest asks for the "enable the Microsoft UEFI CA key" USB stick of a profile.
type UEFICAUSBRequest struct {
	ProfileID int64  `json:"profile_id"`
	Loader    string `json:"loader"`
}

// FreeBytes reports the free space of the file system that holds root.
func FreeBytes(root string) (uint64, error) { return driverFreeBytes(root) }

// HandlerWithUEFICAUSB adds POST /uefica-usb/build, the cache queries, and the archive stream.
func HandlerWithUEFICAUSB(inner http.Handler, b *ueficausb.Builder) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", inner)
	mux.HandleFunc("POST /uefica-usb/build", func(w http.ResponseWriter, r *http.Request) {
		if b == nil {
			http.Error(w, "USB stick builder unavailable", http.StatusServiceUnavailable)
			return
		}
		var req UEFICAUSBRequest
		if !decodeAgentRequest(w, r, &req, 1<<10) {
			return
		}
		result, err := b.Build(r.Context(), req.ProfileID, ueficausb.Loader(req.Loader))
		if !writeUEFICAUSBError(w, err) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	})
	mux.HandleFunc("GET /uefica-usb/cache", func(w http.ResponseWriter, r *http.Request) {
		if b == nil {
			http.Error(w, "USB stick builder unavailable", http.StatusServiceUnavailable)
			return
		}
		id, err := strconv.ParseInt(r.URL.Query().Get("profile_id"), 10, 64)
		if err != nil {
			writeUEFICAUSBError(w, ueficausb.ErrInvalid)
			return
		}
		result, err := b.Cached(r.Context(), id, ueficausb.Loader(r.URL.Query().Get("loader")))
		if err != nil && !errors.Is(err, ueficausb.ErrMissing) {
			writeUEFICAUSBError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	})
	mux.HandleFunc("GET /uefica-usb/archives", func(w http.ResponseWriter, r *http.Request) {
		if b == nil {
			http.Error(w, "USB stick builder unavailable", http.StatusServiceUnavailable)
			return
		}
		list, err := b.Archives()
		if !writeUEFICAUSBError(w, err) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(list)
	})
	mux.HandleFunc("GET /uefica-usb/file/{key}", func(w http.ResponseWriter, r *http.Request) {
		if b == nil {
			http.Error(w, "USB stick builder unavailable", http.StatusServiceUnavailable)
			return
		}
		f, size, err := b.Open(r.PathValue("key"))
		if !writeUEFICAUSBError(w, err) {
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		_, _ = io.Copy(w, f)
	})
	return mux
}

// writeUEFICAUSBError answers an error and reports whether there was none.
func writeUEFICAUSBError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, ueficausb.ErrInvalid):
		http.Error(w, "invalid USB stick request", http.StatusBadRequest)
	case errors.Is(err, ueficausb.ErrMissing):
		http.Error(w, "profile ISO is not mounted or incomplete", http.StatusNotFound)
	default:
		log.Printf("uefica-usb: %v", err)
		http.Error(w, "USB stick build failed", http.StatusInternalServerError)
	}
	return false
}
