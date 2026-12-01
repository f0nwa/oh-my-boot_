package control

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type stubExternalChecker struct {
	calls  atomic.Int32
	status ExternalUserStatus
	err    error
}

func (c *stubExternalChecker) CheckExternalUser(_ context.Context, _, _ string) (ExternalUserStatus, error) {
	c.calls.Add(1)
	return c.status, c.err
}

func TestHighestRoleAndExternalPasswordPolicy(t *testing.T) {
	if got := HighestRole("observer", "operator"); got != "operator" {
		t.Fatalf("HighestRole = %q, want operator", got)
	}
	if got := HighestRole("observer", "admin", "operator"); got != "admin" {
		t.Fatalf("HighestRole = %q, want admin", got)
	}
	if got := HighestRole("unknown"); got != "" {
		t.Fatalf("HighestRole = %q, want empty", got)
	}

	extUser := User{
		ID:                 2,
		Username:           "i.petrov",
		AuthSource:         AuthSourceLDAP,
		ExternalID:         "ad-1:guid-1",
		Role:               "operator",
		Enabled:            true,
		MustChangePassword: true,
		PasswordChangedAt:  time.Now().Add(-365 * 24 * time.Hour),
	}
	if extUser.IsLocal() {
		t.Fatal("LDAP user must not be local")
	}
	st := EvaluatePasswordState(extUser, PasswordPolicy{MaxAgeDays: 30, WarnDays: 7}, time.Now())
	if st.RequiresChange() || !st.NeverExpires {
		t.Fatalf("external user password state = %+v, want NeverExpires=true RequiresChange=false", st)
	}
}

func TestVerifyExternalSessionHybridCacheAndLivePOST(t *testing.T) {
	checker := &stubExternalChecker{
		status: ExternalUserStatus{Active: true, Role: "operator", Username: "i.petrov"},
	}
	srv := &Server{ExternalChecker: checker}
	user := User{
		ID:         10,
		Username:   "i.petrov",
		AuthSource: AuthSourceLDAP,
		ExternalID: "ad-1:1234",
		Role:       "observer",
		Enabled:    true,
		Language:   "ru",
	}

	// First GET hits live checker and promotes role observer -> operator.
	u1, code, _ := srv.verifyExternalSession(context.Background(), user, http.MethodGet)
	if code != 0 || u1.Role != "operator" {
		t.Fatalf("first GET: code=%d role=%q", code, u1.Role)
	}
	if got := checker.calls.Load(); got != 1 {
		t.Fatalf("calls = %d, want 1", got)
	}

	// Second GET within 30s uses cache without hitting checker.
	u2, code, _ := srv.verifyExternalSession(context.Background(), u1, http.MethodGet)
	if code != 0 || u2.Role != "operator" {
		t.Fatalf("second GET: code=%d role=%q", code, u2.Role)
	}
	if got := checker.calls.Load(); got != 1 {
		t.Fatalf("cached GET calls = %d, want 1", got)
	}

	// POST always bypasses cache: simulate revocation in AD.
	checker.status = ExternalUserStatus{Active: false}
	_, code, _ = srv.verifyExternalSession(context.Background(), u1, http.MethodPost)
	if code != http.StatusForbidden {
		t.Fatalf("revoked POST code = %d, want 403", code)
	}
	if got := checker.calls.Load(); got != 2 {
		t.Fatalf("live POST calls = %d, want 2", got)
	}

	// Outage returns 503 Service Unavailable.
	checker.err = errors.New("connection refused")
	_, code, _ = srv.verifyExternalSession(context.Background(), u1, http.MethodGet)
	if code != http.StatusServiceUnavailable {
		t.Fatalf("outage GET code = %d, want 503", code)
	}
}

func TestRenderIntegrationsUsersAndAccountForExternalUsers(t *testing.T) {
	// 1. /integrations template (Variant 1, no <details>/<summary>).
	rec := httptest.NewRecorder()
	render(rec, "integrations", pageData{
		Info: requestContext{
			User: User{ID: 1, Username: "admin", AuthSource: AuthSourceLocal, Role: "admin", Enabled: true, Language: "ru"},
			CSRF: "csrf-token",
			Path: "/integrations",
		},
		Integrations: IntegrationsView{
			LDAP: LDAPIntegrationView{
				Enabled: true,
				Config:  LDAPConfig{ServerURL: "ldaps://dc01.corp.local:636", BaseDN: "DC=corp,DC=local", NestedGroups: true},
			},
			Keycloak: KeycloakIntegrationView{
				Enabled:     false,
				Config:      KeycloakConfig{IssuerURL: "https://sso.corp.local/realms/corp", ClientID: "omb-control"},
				CallbackURL: "https://pxe.corp.local:8443/auth/oidc/callback",
			},
		},
	})
	body := rec.Body.String()
	for _, want := range []string{"Active Directory / LDAP", "Keycloak (OIDC)", "id=\"ldap-config-dialog\"", "id=\"keycloak-config-dialog\"", "/assets/integrations.js", "data-integration-save disabled"} {
		if !strings.Contains(body, want) {
			t.Errorf("/integrations missing %q", want)
		}
	}
	if strings.Contains(body, "<details") || strings.Contains(body, "<summary") {
		t.Error("/integrations must not contain <details>/<summary>")
	}

	// 2. /login template (Variant A with LDAP + Keycloak enabled).
	recLogin := httptest.NewRecorder()
	render(recLogin, "login", pageData{Lang: "ru", CSRF: "c1", LDAPEnabled: true, KeycloakEnabled: true})
	loginHTML := recLogin.Body.String()
	for _, want := range []string{"login-mode-seg", "data-login-mode=\"ldap\"", "data-login-mode=\"local\"", "href=\"/auth/oidc/login\""} {
		if !strings.Contains(loginHTML, want) {
			t.Errorf("/login missing %q", want)
		}
	}

	// 3. /users template with local + LDAP user.
	recUsers := httptest.NewRecorder()
	render(recUsers, "users", pageData{
		Info: requestContext{
			User: User{ID: 1, Username: "admin", AuthSource: AuthSourceLocal, Role: "admin", Enabled: true, Language: "ru"},
			CSRF: "c1",
			Path: "/users",
		},
		Users: []User{
			{ID: 1, Username: "admin", AuthSource: AuthSourceLocal, Role: "admin", Enabled: true, FSAccessMode: "rw"},
			{ID: 2, Username: "i.petrov", AuthSource: AuthSourceLDAP, ExternalID: "ad:1", DisplayName: "Иван Петров", Role: "operator", Enabled: true, FSAccessMode: "ro"},
		},
		NowTime: time.Now(),
	})
	usersHTML := recUsers.Body.String()
	for _, want := range []string{"chip-src-ldap", "из AD", "data-user-fs-id=\"2\""} {
		if !strings.Contains(usersHTML, want) {
			t.Errorf("/users missing %q", want)
		}
	}
	if strings.Contains(usersHTML, "data-user-delete-id=\"2\"") || strings.Contains(usersHTML, "data-user-pw-id=\"2\"") {
		t.Error("/users must hide local password reset and delete actions for external user #2")
	}

	// 4. /account template for external user with SMB/SFTP access.
	recAcc := httptest.NewRecorder()
	render(recAcc, "account", pageData{
		Info: requestContext{
			User: User{ID: 2, Username: "i.petrov", AuthSource: AuthSourceLDAP, ExternalID: "ad:1", Role: "operator", Enabled: true, Language: "ru", FSAccessMode: "rw"},
			CSRF: "c1",
			Path: "/account",
		},
		FileServer: fileServerView{SMBEnabled: true, SFTPEnabled: true, SMBAddress: "smb://192.0.2.10/iso", SFTPPort: 2022},
	})
	accHTML := recAcc.Body.String()
	if strings.Contains(accHTML, "data-account-password-open") || strings.Contains(accHTML, "id=\"account-password-dialog\"") {
		t.Error("/account must hide OMB password change for external user")
	}
	if !strings.Contains(accHTML, "LDAP / Active Directory") || !strings.Contains(accHTML, "data-account-fs-password-open") {
		t.Error("/account must show external source and preserve SMB/SFTP card")
	}
}

type logoutTrackingStore struct {
	authOnlyStore
	loggedOutToken string
}

func (s *logoutTrackingStore) Logout(_ context.Context, token string) error {
	s.loggedOutToken = token
	return nil
}

func TestExternalUserCanLogoutWhenProviderUnavailable(t *testing.T) {
	checker := &stubExternalChecker{
		err: errors.New("ldap connection refused"),
	}
	st := &logoutTrackingStore{
		authOnlyStore: authOnlyStore{
			user: User{
				ID:         12,
				Username:   "ext.user",
				AuthSource: AuthSourceLDAP,
				ExternalID: "ad-1:ext",
				Role:       "operator",
				Enabled:    true,
				Language:   "ru",
			},
		},
	}
	srv := &Server{
		Store:           st,
		ExternalChecker: checker,
	}
	h := srv.Handler()

	req := httptest.NewRequest(http.MethodPost, "/logout", strings.NewReader("csrf="+CSRFToken("ext-tok")))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "ext-tok"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /logout when LDAP unavailable: status=%d want 303, body=%s", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Fatalf("Location=%q want /login", loc)
	}
	if st.loggedOutToken != "ext-tok" {
		t.Fatalf("loggedOutToken=%q want ext-tok", st.loggedOutToken)
	}
	if got := checker.calls.Load(); got != 0 {
		t.Fatalf("external checker must not be called on POST /logout, got %d calls", got)
	}
	var cleared bool
	for _, c := range rec.Result().Cookies() {
		if c.Name == "omb_session" && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("expected omb_session cookie to be cleared")
	}
}

type externalFSRevocationStore struct {
	authOnlyStore
	extUsers     []User
	revokedFSIDs []int64
	revokedSess  []int64
}

func (s *externalFSRevocationStore) AuthenticateFSUser(_ context.Context, username, password string) (User, error) {
	if password != "fs-secret-123" {
		return User{}, errors.New("bad password")
	}
	for _, u := range s.extUsers {
		if u.Username == username {
			return u, nil
		}
	}
	return User{}, errors.New("not found")
}

func (s *externalFSRevocationStore) ExternalFSUsers(context.Context) ([]User, error) {
	return append([]User(nil), s.extUsers...), nil
}

func (s *externalFSRevocationStore) SetUserFileAccess(_ context.Context, userID int64, mode, _ string) (string, error) {
	if mode == FSAccessNone {
		s.revokedFSIDs = append(s.revokedFSIDs, userID)
		for i := range s.extUsers {
			if s.extUsers[i].ID == userID {
				s.extUsers[i].FSAccessMode = FSAccessNone
			}
		}
	}
	return "", nil
}

func (s *externalFSRevocationStore) RevokeUserSessions(_ context.Context, userID int64) error {
	s.revokedSess = append(s.revokedSess, userID)
	return nil
}

func (s *externalFSRevocationStore) FileServerSettings(context.Context) (FileServerSettings, error) {
	return FileServerSettings{}, nil
}

func (s *externalFSRevocationStore) FileServerUsers(context.Context) ([]FileServerUser, error) {
	return nil, nil
}

func (s *externalFSRevocationStore) SetFileServerSettings(context.Context, FileServerSettings) error {
	return nil
}

func (s *externalFSRevocationStore) SetOwnFilePassword(context.Context, int64, string) (string, error) {
	return "", nil
}

func (s *externalFSRevocationStore) SessionWithMeta(context.Context, string) (SessionRecord, error) {
	return SessionRecord{}, nil
}

func (s *externalFSRevocationStore) CountActiveSessionsBySource(context.Context, string) (int, error) {
	return 0, nil
}

func (s *externalFSRevocationStore) ListAuthIntegrations(context.Context) ([]AuthIntegrationRecord, error) {
	return nil, nil
}

func (s *externalFSRevocationStore) SetAuthIntegrationEnabled(context.Context, string, bool) error {
	return nil
}

func (s *externalFSRevocationStore) SetAuthIntegrationTestResult(context.Context, string, bool, string) error {
	return nil
}

func (s *externalFSRevocationStore) HasEncryptedIntegrations(context.Context) (bool, error) {
	return false, nil
}

var (
	_ ExternalAuthStore = (*externalFSRevocationStore)(nil)
	_ FileServerStore   = (*externalFSRevocationStore)(nil)
)

func (s *externalFSRevocationStore) UpsertExternalUser(context.Context, string, string, string, string, string) (User, error) {
	return User{}, nil
}
func (s *externalFSRevocationStore) CreateExternalSession(context.Context, int64, string, string) (string, error) {
	return "", nil
}
func (s *externalFSRevocationStore) UpdateExternalUserRole(context.Context, int64, string) error {
	return nil
}
func (s *externalFSRevocationStore) RevokeProviderSessions(context.Context, string) error { return nil }
func (s *externalFSRevocationStore) RevokeSessionsByExternalSID(context.Context, string, string) (int64, error) {
	return 0, nil
}
func (s *externalFSRevocationStore) RevokeSessionsByExternalID(context.Context, string, string) (int64, error) {
	return 0, nil
}
func (s *externalFSRevocationStore) GetAuthIntegration(context.Context, string) (AuthIntegrationRecord, error) {
	return AuthIntegrationRecord{}, nil
}
func (s *externalFSRevocationStore) SaveAuthIntegration(context.Context, AuthIntegrationRecord) error {
	return nil
}
func (s *externalFSRevocationStore) SaveOIDCLoginState(context.Context, OIDCLoginState) error {
	return nil
}
func (s *externalFSRevocationStore) ConsumeOIDCLoginState(context.Context, string) (OIDCLoginState, error) {
	return OIDCLoginState{}, nil
}
func (s *externalFSRevocationStore) RecordOIDCLogoutJTI(context.Context, string, time.Time) (bool, error) {
	return true, nil
}

func TestAuthenticateSFTPUserChecksExternalProviderAndRevokesStaleAccess(t *testing.T) {
	ldapUser := User{ID: 50, Username: "ad.user", AuthSource: AuthSourceLDAP, ExternalID: "ad:50", Role: "operator", Enabled: true, FSAccessMode: FSAccessRW}
	kcUser := User{ID: 51, Username: "kc.user", AuthSource: AuthSourceKeycloak, ExternalID: "kc:51", Role: "operator", Enabled: true, FSAccessMode: FSAccessRO}

	// 1. Active external user passes SFTP auth.
	st := &externalFSRevocationStore{extUsers: []User{ldapUser, kcUser}}
	checker := &stubExternalChecker{status: ExternalUserStatus{Active: true, Role: "operator"}}
	srv := &Server{Store: st, ExternalChecker: checker}
	got, err := srv.AuthenticateSFTPUser(context.Background(), "ad.user", "fs-secret-123")
	if err != nil || got.ID != 50 {
		t.Fatalf("expected active LDAP user to pass SFTP auth, got user=%+v err=%v", got, err)
	}

	// 2. Disabled provider fails closed and revokes FS access.
	checker.err = errProviderDisabled
	if _, err := srv.AuthenticateSFTPUser(context.Background(), "ad.user", "fs-secret-123"); err == nil {
		t.Fatal("expected SFTP auth to fail when external provider is disabled")
	}
	if len(st.revokedFSIDs) != 1 || st.revokedFSIDs[0] != 50 {
		t.Fatalf("expected FS access revoked for user 50, got %v", st.revokedFSIDs)
	}

	// 3. Revoking LDAP provider FS access only revokes LDAP users, leaving Keycloak user intact.
	st.extUsers[0].FSAccessMode = FSAccessRW
	st.revokedFSIDs = nil
	srv.revokeProviderFSAccess(context.Background(), AuthSourceLDAP)
	if len(st.revokedFSIDs) != 1 || st.revokedFSIDs[0] != 50 {
		t.Fatalf("expected only LDAP user 50 revoked, got %v", st.revokedFSIDs)
	}
	if st.extUsers[1].FSAccessMode != FSAccessRO {
		t.Fatalf("expected Keycloak user 51 FS access untouched, got %q", st.extUsers[1].FSAccessMode)
	}
}
