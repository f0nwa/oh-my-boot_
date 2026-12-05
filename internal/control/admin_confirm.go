package control

import (
	"context"
	"net/http"
	"strings"
)

type localPasswordVerifier interface {
	VerifyLocalPasswordByID(ctx context.Context, userID int64, password string) error
}

type adminConfirmOptions struct {
	Action           string
	RequireAck       bool
	KeycloakToken    string
	TokenMismatchMsg string
}

func (s *Server) verifyAdminConfirm(r *http.Request, info requestContext, opts adminConfirmOptions) (int, string) {
	if opts.RequireAck && strings.TrimSpace(r.FormValue("confirm_ack")) != "1" {
		_ = s.Store.Audit(r.Context(), info.User.ID, opts.Action, "error", "confirm_ack missing")
		return http.StatusBadRequest, "Подтвердите осознание последствий операции"
	}
	switch info.User.AuthSource {
	case AuthSourceKeycloak:
		want := strings.TrimSpace(opts.KeycloakToken)
		got := strings.TrimSpace(r.FormValue("confirm_token"))
		if got == "" {
			got = strings.TrimSpace(r.FormValue("confirm_sha256"))
		}
		if want == "" || !strings.EqualFold(got, want) {
			_ = s.Store.Audit(r.Context(), info.User.ID, opts.Action, "error", "wrong confirm_token")
			msg := opts.TokenMismatchMsg
			if msg == "" {
				msg = "Неверное слово подтверждения"
			}
			return http.StatusForbidden, msg
		}
		return 0, ""
	case AuthSourceLDAP:
		pw := r.FormValue("admin_password")
		if pw == "" {
			_ = s.Store.Audit(r.Context(), info.User.ID, opts.Action, "error", "empty password")
			return http.StatusForbidden, "Введите пароль администратора для подтверждения"
		}
		ident, err := s.authenticateLDAP(r.Context(), info.User.Username, pw)
		if err != nil || !Allowed(ident.Role, "admin") {
			_ = s.Store.Audit(r.Context(), info.User.ID, opts.Action, "error", "wrong ldap password")
			return http.StatusForbidden, "Неверный пароль администратора"
		}
		return 0, ""
	default:
		pw := r.FormValue("admin_password")
		if pw == "" {
			_ = s.Store.Audit(r.Context(), info.User.ID, opts.Action, "error", "empty password")
			return http.StatusForbidden, "Введите пароль администратора для подтверждения"
		}
		verifier, ok := s.Store.(localPasswordVerifier)
		if !ok {
			return http.StatusServiceUnavailable, "Проверка пароля недоступна"
		}
		if err := verifier.VerifyLocalPasswordByID(r.Context(), info.User.ID, pw); err != nil {
			_ = s.Store.Audit(r.Context(), info.User.ID, opts.Action, "error", "wrong password")
			return http.StatusForbidden, "Неверный пароль администратора"
		}
		return 0, ""
	}
}

func (s *Server) verifyAdminDangerConfirm(r *http.Request, info requestContext, action, targetSHA, shaMismatchMsg string) (int, string) {
	return s.verifyAdminConfirm(r, info, adminConfirmOptions{
		Action:           action,
		RequireAck:       true,
		KeycloakToken:    secureBootConfirmPrefix(targetSHA),
		TokenMismatchMsg: shaMismatchMsg,
	})
}
