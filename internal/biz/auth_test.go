package biz

import (
	"context"
	"errors"
	"testing"

	kerrors "github.com/go-kratos/kratos/v3/errors"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/temperate/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
	"golang.org/x/crypto/bcrypt"
)

func TestLoginUsesLocalPasswordBeforeLDAP(t *testing.T) {
	hash, err := hashPassword("local-password")
	if err != nil {
		t.Fatal(err)
	}
	authRepo := &loginAuthRepo{
		user: &User{ID: 7, Username: "alice", PasswordHash: hash},
	}
	ssoRepo := &loginSSORepo{}
	uc := newLoginTestUseCase(authRepo, ssoRepo)

	result, err := uc.Login(context.Background(), "alice", "local-password")
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if result.User.Username != "alice" || result.Token == "" {
		t.Fatalf("Login() returned unexpected result: %+v", result)
	}
	if ssoRepo.listCalls != 0 {
		t.Fatalf("LDAP fallback was called after local success")
	}
}

func TestLoginFallsBackToLDAPOnMissingLocalUser(t *testing.T) {
	authRepo := &loginAuthRepo{
		findErr: kerrors.NotFound(reasonNotFound, "user not found"),
	}
	ssoRepo := &loginSSORepo{}
	uc := newLoginTestUseCase(authRepo, ssoRepo)

	_, err := uc.Login(context.Background(), "ldap-user", "password")
	if !kerrors.IsUnauthorized(err) {
		t.Fatalf("Login() error = %v, want unauthorized", err)
	}
	if ssoRepo.listCalls != 1 {
		t.Fatalf("LDAP fallback calls = %d, want 1", ssoRepo.listCalls)
	}
}

func TestLoginFallsBackToLDAPOnBadLocalPassword(t *testing.T) {
	hash, err := hashPassword("local-password")
	if err != nil {
		t.Fatal(err)
	}
	authRepo := &loginAuthRepo{
		user: &User{ID: 7, Username: "alice", PasswordHash: hash},
	}
	ssoRepo := &loginSSORepo{}
	uc := newLoginTestUseCase(authRepo, ssoRepo)

	_, err = uc.Login(context.Background(), "alice", "wrong-password")
	if !kerrors.IsUnauthorized(err) {
		t.Fatalf("Login() error = %v, want unauthorized", err)
	}
	if ssoRepo.listCalls != 1 {
		t.Fatalf("LDAP fallback calls = %d, want 1", ssoRepo.listCalls)
	}
}

func TestLoginDoesNotFallBackToLDAPOnLocalLookupError(t *testing.T) {
	lookupErr := errors.New("database unavailable")
	authRepo := &loginAuthRepo{findErr: lookupErr}
	ssoRepo := &loginSSORepo{}
	uc := newLoginTestUseCase(authRepo, ssoRepo)

	_, err := uc.Login(context.Background(), "alice", "password")
	if !errors.Is(err, lookupErr) {
		t.Fatalf("Login() error = %v, want lookup error", err)
	}
	if ssoRepo.listCalls != 0 {
		t.Fatalf("LDAP fallback calls = %d, want 0", ssoRepo.listCalls)
	}
}

func TestResetUserPasswordAllowsLocalUsers(t *testing.T) {
	authRepo := &loginAuthRepo{
		userByID: &User{ID: 7, Username: "alice", Source: "local"},
	}
	uc := newLoginTestUseCase(authRepo, &loginSSORepo{})

	password, err := uc.ResetUserPassword(context.Background(), 7)
	if err != nil {
		t.Fatalf("ResetUserPassword() error = %v", err)
	}
	if password == "" {
		t.Fatalf("ResetUserPassword() returned empty password")
	}
	if authRepo.resetUserID != 7 {
		t.Fatalf("reset user id = %d, want 7", authRepo.resetUserID)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(authRepo.resetPasswordHash), []byte(password)); err != nil {
		t.Fatalf("reset password hash does not match returned password: %v", err)
	}
}

func TestResetUserPasswordRejectsLDAPUsers(t *testing.T) {
	authRepo := &loginAuthRepo{
		userByID: &User{ID: 7, Username: "alice", Source: "ldap"},
	}
	uc := newLoginTestUseCase(authRepo, &loginSSORepo{})

	_, err := uc.ResetUserPassword(context.Background(), 7)
	if !kerrors.IsBadRequest(err) {
		t.Fatalf("ResetUserPassword() error = %v, want bad request", err)
	}
	if authRepo.resetUserID != 0 {
		t.Fatalf("reset should not be called for ldap users")
	}
}

func TestAuthorizeAllowsSelfServiceOperationsWithoutPermission(t *testing.T) {
	authRepo := &loginAuthRepo{
		userByID: &User{ID: 7, Username: "alice"},
	}
	uc := newLoginTestUseCase(authRepo, &loginSSORepo{})

	auth, err := uc.Authorize(context.Background(), 7, v1.OperationTemperateServiceUpdateCurrentUserTheme)
	if err != nil {
		t.Fatalf("Authorize() error = %v", err)
	}
	if auth.UserID != 7 || auth.Username != "alice" {
		t.Fatalf("Authorize() auth = %+v, want alice auth context", auth)
	}
	if authRepo.effectiveCalls != 0 {
		t.Fatalf("EffectivePermissions calls = %d, want 0 for self-service operation", authRepo.effectiveCalls)
	}
}

func TestAuthorizeStillRequiresPermissionForProtectedOperations(t *testing.T) {
	authRepo := &loginAuthRepo{
		userByID: &User{ID: 7, Username: "alice"},
	}
	uc := newLoginTestUseCase(authRepo, &loginSSORepo{})

	_, err := uc.Authorize(context.Background(), 7, v1.OperationTemperateServiceListUsers)
	if !kerrors.IsForbidden(err) {
		t.Fatalf("Authorize() error = %v, want forbidden", err)
	}
	if authRepo.effectiveCalls != 1 {
		t.Fatalf("EffectivePermissions calls = %d, want 1", authRepo.effectiveCalls)
	}
}

func newLoginTestUseCase(authRepo *loginAuthRepo, ssoRepo *loginSSORepo) *UseCase {
	return &UseCase{
		authRepo:     authRepo,
		ssoRepo:      ssoRepo,
		settingsRepo: loginSettingsRepo{},
		confData: &conf.Data{Api: &conf.Data_API{
			SigningMethod: "HS256",
			JwtKey:        "test-secret",
		}},
	}
}

type loginAuthRepo struct {
	user              *User
	userByID          *User
	findErr           error
	resetUserID       int64
	resetPasswordHash string
	effectiveCalls    int
}

func (r *loginAuthRepo) BootstrapAdmin(context.Context, string) (*User, error) {
	panic("not implemented")
}
func (r *loginAuthRepo) AdminInitialPasswordUsed(context.Context) (bool, error) {
	panic("not implemented")
}
func (r *loginAuthRepo) FindUserByUsername(context.Context, string) (*User, error) {
	if r.findErr != nil {
		return nil, r.findErr
	}
	return r.user, nil
}
func (r *loginAuthRepo) FindUserByID(context.Context, int64) (*User, error) {
	return r.userByID, nil
}
func (r *loginAuthRepo) MarkInitialPasswordUsed(context.Context, int64) error { return nil }
func (r *loginAuthRepo) ChangePassword(context.Context, int64, string) error {
	panic("not implemented")
}
func (r *loginAuthRepo) EffectivePermissions(context.Context, int64) ([]Permission, []Role, error) {
	r.effectiveCalls++
	return nil, nil, nil
}
func (r *loginAuthRepo) SetTOTPSecret(context.Context, int64, string) error {
	panic("not implemented")
}
func (r *loginAuthRepo) EnableTOTP(context.Context, int64) error { panic("not implemented") }
func (r *loginAuthRepo) DisableTOTP(context.Context, int64) error {
	panic("not implemented")
}
func (r *loginAuthRepo) UpsertLDAPUser(context.Context, string, string) (*User, error) {
	panic("not implemented")
}
func (r *loginAuthRepo) UpsertExternalUser(context.Context, string, string, string, string) (*User, error) {
	panic("not implemented")
}
func (r *loginAuthRepo) DeleteUserAuthSource(context.Context, int64, string) (*User, error) {
	panic("not implemented")
}
func (r *loginAuthRepo) CreateUser(context.Context, *CreateUser) (*User, error) {
	panic("not implemented")
}
func (r *loginAuthRepo) ListUsers(context.Context, Page) ([]User, int, error) {
	panic("not implemented")
}
func (r *loginAuthRepo) UpdateUser(context.Context, *UpdateUser) (*User, error) {
	panic("not implemented")
}
func (r *loginAuthRepo) UpdateUserTheme(context.Context, *UpdateUserTheme) (*User, error) {
	panic("not implemented")
}
func (r *loginAuthRepo) ResetUserPassword(_ context.Context, userID int64, passwordHash string) error {
	r.resetUserID = userID
	r.resetPasswordHash = passwordHash
	return nil
}
func (r *loginAuthRepo) DeleteUser(context.Context, int64, int64) error {
	panic("not implemented")
}
func (r *loginAuthRepo) AssignUserRoles(context.Context, int64, []int64) (*User, error) {
	panic("not implemented")
}
func (r *loginAuthRepo) CreateRole(context.Context, *CreateRole) (*Role, error) {
	panic("not implemented")
}
func (r *loginAuthRepo) ListRoles(context.Context, Page) ([]Role, int, error) {
	panic("not implemented")
}
func (r *loginAuthRepo) GetRole(context.Context, int64) (*Role, error) { panic("not implemented") }
func (r *loginAuthRepo) UpdateRole(context.Context, *UpdateRole) (*Role, error) {
	panic("not implemented")
}
func (r *loginAuthRepo) DeleteRole(context.Context, int64) error { panic("not implemented") }
func (r *loginAuthRepo) AssignRolePermissions(context.Context, int64, []int64) (*Role, error) {
	panic("not implemented")
}
func (r *loginAuthRepo) SetRoleInheritances(context.Context, int64, []int64) (*Role, error) {
	panic("not implemented")
}
func (r *loginAuthRepo) CreatePermission(context.Context, *CreatePermission) (*Permission, error) {
	panic("not implemented")
}
func (r *loginAuthRepo) ListPermissions(context.Context, Page) ([]Permission, int, error) {
	panic("not implemented")
}
func (r *loginAuthRepo) GetPermission(context.Context, int64) (*Permission, error) {
	panic("not implemented")
}
func (r *loginAuthRepo) UpdatePermission(context.Context, *UpdatePermission) (*Permission, error) {
	panic("not implemented")
}
func (r *loginAuthRepo) DeletePermission(context.Context, int64) error {
	panic("not implemented")
}

type loginSSORepo struct {
	listCalls int
}

func (r *loginSSORepo) ListSSOProviders(context.Context, bool) ([]SSOProvider, error) {
	r.listCalls++
	return nil, nil
}
func (r *loginSSORepo) GetSSOProvider(context.Context, int64) (*SSOProvider, error) {
	panic("not implemented")
}
func (r *loginSSORepo) CreateSSOProvider(context.Context, *CreateSSOProvider) (*SSOProvider, error) {
	panic("not implemented")
}
func (r *loginSSORepo) UpdateSSOProvider(context.Context, *UpdateSSOProvider) (*SSOProvider, error) {
	panic("not implemented")
}
func (r *loginSSORepo) DeleteSSOProvider(context.Context, int64) error {
	panic("not implemented")
}

type loginSettingsRepo struct{}

func (loginSettingsRepo) GetSettings(context.Context) (*SystemSettings, error) {
	return &SystemSettings{}, nil
}
func (loginSettingsRepo) UpdateSettings(context.Context, *SystemSettings) error {
	panic("not implemented")
}
