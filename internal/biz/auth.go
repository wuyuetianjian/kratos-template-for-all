package biz

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"slices"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/golang-jwt/jwt/v5"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/temperate/v1"
	"golang.org/x/crypto/bcrypt"
)

const (
	adminUsername        = "admin"
	adminRoleName        = "Admin"
	rootOrganizationCode = "root"

	PermissionActionAll   = "*"
	PermissionActionRead  = "read"
	PermissionActionWrite = "write"
	PermissionActionGrant = "grant"

	reasonUnauthorized      = "UNAUTHORIZED"
	reasonForbidden         = "FORBIDDEN"
	reasonUserDisabled      = "USER_DISABLED"
	reasonInvalidArgument   = "INVALID_ARGUMENT"
	reasonNotFound          = "NOT_FOUND"
	reasonAlreadyExists     = "ALREADY_EXISTS"
	reasonSystemProtected   = "SYSTEM_PROTECTED"
	reasonInvalidHierarchy  = "INVALID_ROLE_INHERITANCE"
	reasonOrganizationInUse = "ORGANIZATION_IN_USE"
	reasonLocalAuthDisabled = "LOCAL_AUTH_DISABLED"
)

type AuthRepo interface {
	FindUserWithinOrganizations(context.Context, int64, []int64) (*User, error)
	ListDepartmentGrants(context.Context, int64) ([]DepartmentGrant, error)
	SetDepartmentGrant(context.Context, int64, int64, bool) error
	DeleteDepartmentGrant(context.Context, int64, int64) error
	DepartmentOrganizationIDs(context.Context, int64, string) ([]int64, error)

	BootstrapAdmin(context.Context, string) (*User, error)
	BootstrapOrganization(context.Context) (*OrganizationUnit, error)
	AdminInitialPasswordUsed(context.Context) (bool, error)
	FindUserByUsername(context.Context, string) (*User, error)
	FindUserByID(context.Context, int64) (*User, error)
	MarkInitialPasswordUsed(context.Context, int64) error
	ChangePassword(context.Context, int64, string) error
	EffectivePermissions(context.Context, int64) ([]Permission, []Role, error)

	SetTOTPSecret(context.Context, int64, string) error
	EnableTOTP(context.Context, int64) error
	DisableTOTP(context.Context, int64) error

	DeleteUserAuthSource(ctx context.Context, userID int64, source string) (*User, error)

	UpsertLDAPUser(ctx context.Context, username, displayName string) (*User, error)
	UpsertExternalUser(ctx context.Context, username, displayName, email, source string) (*User, error)
	CreateUser(context.Context, *CreateUser) (*User, error)
	ListUsers(context.Context, Page) ([]User, int, error)
	ListUsersByOrganizations(context.Context, Page, []int64) ([]User, int, error)
	UpdateUser(context.Context, *UpdateUser) (*User, error)
	UpdateUserTheme(context.Context, *UpdateUserTheme) (*User, error)
	ResetUserPassword(context.Context, int64, string) error
	DeleteUser(context.Context, int64, int64) error
	AssignUserRoles(context.Context, int64, []int64) (*User, error)
	AssignUserOrganization(context.Context, int64, int64) (*User, error)
	ListUserRoleScopes(context.Context, int64) ([]UserRoleScope, error)
	SetUserRoleScopes(context.Context, int64, []SetUserRoleScope) ([]UserRoleScope, error)
	AccessibleOrganizationIDs(context.Context, int64, string) ([]int64, bool, error)

	CreateRole(context.Context, *CreateRole) (*Role, error)
	ListRoles(context.Context, Page) ([]Role, int, error)
	GetRole(context.Context, int64) (*Role, error)
	UpdateRole(context.Context, *UpdateRole) (*Role, error)
	DeleteRole(context.Context, int64) error
	AssignRolePermissions(context.Context, int64, []int64) (*Role, error)
	SetRoleInheritances(context.Context, int64, []int64) (*Role, error)

	CreatePermission(context.Context, *CreatePermission) (*Permission, error)
	ListPermissions(context.Context, Page) ([]Permission, int, error)
	GetPermission(context.Context, int64) (*Permission, error)
	UpdatePermission(context.Context, *UpdatePermission) (*Permission, error)
	DeletePermission(context.Context, int64) error

	CreateOrganizationUnit(context.Context, *CreateOrganizationUnit) (*OrganizationUnit, error)
	ListOrganizationUnits(context.Context, OrganizationUnitFilter, Page) ([]OrganizationUnit, int, error)
	ListOrganizationTree(context.Context, OrganizationUnitFilter) ([]OrganizationUnit, error)
	GetOrganizationUnit(context.Context, int64) (*OrganizationUnit, error)
	UpdateOrganizationUnit(context.Context, *UpdateOrganizationUnit) (*OrganizationUnit, error)
	DeleteOrganizationUnit(context.Context, int64) error
}

type Page struct {
	Size               int
	Token              int
	Search             string
	OrganizationUnitID int64
	IncludeDescendants bool
}

type User struct {
	ID                  int64
	DailyAITokenBudget  uint32
	Username            string
	PasswordHash        string
	DisplayName         string
	Email               string
	Disabled            bool
	System              bool
	Source              string
	AuthSources         []string
	InitialPasswordUsed bool
	TOTPSecret          string
	TOTPEnabled         bool
	ThemePreset         string
	ThemeMode           string
	ThemeConfig         string
	OrganizationUnitID  int64
	OrganizationUnit    *OrganizationUnit
	ManagerUserID       int64
	ManagerUser         *User
	EffectiveLeaderID   int64
	EffectiveLeader     *User
	RoleScopes          []UserRoleScope
	Roles               []Role
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

type Role struct {
	ID             int64
	Name           string
	Description    string
	System         bool
	Permissions    []Permission
	InheritedRoles []Role
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type Permission struct {
	ID          int64
	Module      string
	Action      string
	Operation   string
	Description string
	System      bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type PermissionAction struct {
	Action      string
	Name        string
	Description string
}

type OrganizationUnit struct {
	ID           int64
	ParentID     int64
	Name         string
	Code         string
	Description  string
	SortOrder    int32
	Disabled     bool
	System       bool
	LeaderUserID int64
	LeaderUser   *User
	Children     []OrganizationUnit
	UserCount    int32
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

type UserRoleScope struct {
	ID                 int64
	UserID             int64
	RoleID             int64
	Role               *Role
	OrganizationUnitID int64
	OrganizationUnit   *OrganizationUnit
	IncludeDescendants bool
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

type CreateUser struct {
	Username           string
	Password           string
	DisplayName        string
	Disabled           bool
	RoleIDs            []int64
	OrganizationUnitID int64
	ManagerUserID      int64
}

type UpdateUser struct {
	ID                 int64
	DailyAITokenBudget *uint32
	DisplayName        string
	Disabled           bool
	RoleIDs            []int64
	OrganizationUnitID int64
	ManagerUserID      int64
}

type UpdateUserTheme struct {
	UserID      int64
	ThemePreset string
	ThemeMode   string
	ThemeConfig string
}

type CreateRole struct {
	Name             string
	Description      string
	PermissionIDs    []int64
	InheritedRoleIDs []int64
}

type UpdateRole struct {
	ID          int64
	Description string
}

type CreatePermission struct {
	Module      string
	Action      string
	Operation   string
	Description string
}

type UpdatePermission struct {
	ID          int64
	Operation   string
	Description string
}

type CreateOrganizationUnit struct {
	ParentID     int64
	Name         string
	Code         string
	Description  string
	SortOrder    int32
	Disabled     bool
	LeaderUserID int64
}

type UpdateOrganizationUnit struct {
	ID           int64
	ParentID     int64
	Name         string
	Code         string
	Description  string
	SortOrder    int32
	Disabled     bool
	LeaderUserID int64
}

type OrganizationUnitFilter struct {
	AllowedIDs      []int64
	Search          string
	ParentID        int64
	IncludeDisabled bool
}

type SetUserRoleScope struct {
	RoleID             int64
	OrganizationUnitID int64
	IncludeDescendants bool
}

type LoginResult struct {
	Token              string
	User               *User
	MustChangePassword bool
	InitialPassword    string
	Requires2FA        bool
	PreAuthToken       string
	SSONameID          string
	LoginSource        string
}

type InitialPasswordResult struct {
	Available       bool
	Username        string
	InitialPassword string
}

type AuthContext struct {
	UserID              int64
	Username            string
	IsServiceAccount    bool
	CredentialHash      string
	CredentialExpiresAt time.Time
	Permissions         []Permission
	Roles               []Role
}

type authContextKey struct{}

func WithAuthContext(ctx context.Context, auth *AuthContext) context.Context {
	return context.WithValue(ctx, authContextKey{}, auth)
}

func AuthFromContext(ctx context.Context) (*AuthContext, bool) {
	auth, ok := ctx.Value(authContextKey{}).(*AuthContext)
	return auth, ok
}

func ErrUnauthorized() error {
	return errors.Unauthorized(reasonUnauthorized, "unauthorized")
}

func ErrNotFound(message string) error {
	return errors.NotFound(reasonNotFound, message)
}

func (uc *UseCase) PermissionActions(context.Context) []PermissionAction {
	return []PermissionAction{
		{
			Action:      PermissionActionRead,
			Name:        "可看模块",
			Description: "允许查看指定模块的数据和页面",
		},
		{
			Action:      PermissionActionWrite,
			Name:        "可编辑模块",
			Description: "允许新增、修改、删除指定模块的数据",
		},
		{
			Action:      PermissionActionGrant,
			Name:        "可分配此模块读写",
			Description: "允许将指定模块的读写权限分配给其他角色",
		},
	}
}

func (uc *UseCase) BootstrapAdmin(ctx context.Context) error {
	password, err := randomPassword()
	if err != nil {
		return err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	user, err := uc.authRepo.BootstrapAdmin(ctx, hash)
	if err != nil {
		return err
	}
	if _, err := uc.authRepo.BootstrapOrganization(ctx); err != nil {
		return err
	}
	if !user.InitialPasswordUsed {
		uc.initialAdminPassword = password
		uc.log.Warn("admin initialization password generated", "username", adminUsername, "password", password)
	}
	return nil
}

func (uc *UseCase) Login(ctx context.Context, username, password string) (*LoginResult, error) {
	loginSource := "Local (LOCAL)"
	isLocalLogin := true
	user, err := uc.authRepo.FindUserByUsername(ctx, username)
	if err != nil && !errors.IsNotFound(err) {
		return nil, err
	}
	if err != nil || bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) != nil {
		ldapUser, ldapProvider, ldapErr := uc.tryLDAPLogin(ctx, username, password)
		if ldapErr != nil {
			return nil, errors.Unauthorized(reasonUnauthorized, "invalid username or password")
		}
		user = ldapUser
		loginSource = ssoLoginSource(ldapProvider)
		isLocalLogin = false
	}
	if user.Disabled {
		return nil, errors.Forbidden(reasonUserDisabled, "user is disabled")
	}

	settings, _ := uc.settingsRepo.GetSettings(ctx)
	if isLocalLogin && settings != nil && settings.LocalAuthDisabled {
		// Local password login is disabled; only users who can re-enable it
		// (system settings administrators) may use the emergency local login.
		permissions, roles, err := uc.authRepo.EffectivePermissions(ctx, user.ID)
		if err != nil {
			return nil, err
		}
		if !hasPermission(roles, permissions, v1.OperationTemperateServiceUpdateSystemSettings) {
			return nil, errors.Forbidden(reasonLocalAuthDisabled, "local authentication is disabled")
		}
	}
	if settings != nil && settings.TOTPEnabled && user.TOTPEnabled {
		preAuthToken, err := uc.signPreAuthToken(user, loginSource)
		if err != nil {
			return nil, err
		}
		return &LoginResult{Requires2FA: true, PreAuthToken: preAuthToken, User: user, LoginSource: loginSource}, nil
	}

	_, roles, err := uc.authRepo.EffectivePermissions(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	token, err := uc.signToken(user)
	if err != nil {
		return nil, err
	}
	result := &LoginResult{Token: token, User: user, LoginSource: loginSource}
	if user.Username == adminUsername && !user.InitialPasswordUsed && uc.initialAdminPassword != "" {
		result.MustChangePassword = true
		result.InitialPassword = uc.initialAdminPassword
		if err := uc.authRepo.MarkInitialPasswordUsed(ctx, user.ID); err != nil {
			return nil, err
		}
		uc.initialAdminPassword = ""
	}
	result.User.Roles = roles
	return result, nil
}

func (uc *UseCase) InitialPassword(ctx context.Context) (*InitialPasswordResult, error) {
	used, err := uc.authRepo.AdminInitialPasswordUsed(ctx)
	if err != nil {
		return nil, err
	}
	if used || uc.initialAdminPassword == "" {
		return &InitialPasswordResult{Available: false, Username: adminUsername}, nil
	}
	return &InitialPasswordResult{
		Available:       true,
		Username:        adminUsername,
		InitialPassword: uc.initialAdminPassword,
	}, nil
}

func (uc *UseCase) ChangePassword(ctx context.Context, userID int64, oldPassword, newPassword string) error {
	user, err := uc.authRepo.FindUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(oldPassword)); err != nil {
		return errors.Unauthorized(reasonUnauthorized, "invalid old password")
	}
	hash, err := hashPassword(newPassword)
	if err != nil {
		return err
	}
	return uc.authRepo.ChangePassword(ctx, userID, hash)
}

func (uc *UseCase) ResetUserPassword(ctx context.Context, userID int64) (string, error) {
	user, err := uc.authRepo.FindUserByID(ctx, userID)
	if err != nil {
		return "", err
	}
	if user.Source != "" && user.Source != "local" {
		return "", errors.BadRequest(reasonInvalidArgument, "only local user passwords can be reset")
	}
	password, err := randomPassword()
	if err != nil {
		return "", err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return "", err
	}
	if err := uc.authRepo.ResetUserPassword(ctx, userID, hash); err != nil {
		return "", err
	}
	return password, nil
}

func (uc *UseCase) Authorize(ctx context.Context, userID int64, operation string) (*AuthContext, error) {
	user, err := uc.authRepo.FindUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user.Disabled {
		return nil, errors.Forbidden(reasonUserDisabled, "user is disabled")
	}
	if isSelfServiceOperation(operation) {
		return &AuthContext{UserID: user.ID, Username: user.Username}, nil
	}
	permissions, roles, err := uc.authRepo.EffectivePermissions(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !hasPermission(roles, permissions, operation) {
		if !IsDepartmentScopedOperation(operation) {
			return nil, errors.Forbidden(reasonForbidden, "permission denied")
		}
		ids, err := uc.authRepo.DepartmentOrganizationIDs(ctx, userID, operation)
		if err != nil {
			return nil, err
		}
		if len(ids) == 0 {
			return nil, errors.Forbidden(reasonForbidden, "permission denied")
		}
	}
	return &AuthContext{UserID: user.ID, Username: user.Username, Permissions: permissions, Roles: roles}, nil
}

func isSelfServiceOperation(operation string) bool {
	switch operation {
	case v1.OperationTemperateServiceGetCurrentUser,
		v1.OperationTemperateServiceUpdateCurrentUserTheme,
		v1.OperationTemperateServiceChangePassword,
		v1.OperationTemperateServiceLogout,
		v1.OperationTemperateServiceSetup2FA,
		v1.OperationTemperateServiceEnable2FA,
		v1.OperationTemperateServiceDisable2FA:
		return true
	default:
		return false
	}
}

func (uc *UseCase) CurrentUser(ctx context.Context, userID int64) (*User, error) {
	return uc.authRepo.FindUserByID(ctx, userID)
}

func (uc *UseCase) CreateUser(ctx context.Context, in *CreateUser) (*User, error) {
	hash, err := hashPassword(in.Password)
	if err != nil {
		return nil, err
	}
	in.Password = hash
	return uc.authRepo.CreateUser(ctx, in)
}

func (uc *UseCase) ListUsers(ctx context.Context, page Page) ([]User, int, error) {
	auth, ok := AuthFromContext(ctx)
	if ok && !auth.IsServiceAccount {
		orgIDs, global, err := uc.authRepo.AccessibleOrganizationIDs(ctx, auth.UserID, v1.OperationTemperateServiceListUsers)
		if err != nil {
			return nil, 0, err
		}
		if !global {
			users, total, err := uc.authRepo.ListUsersByOrganizations(ctx, page.normalize(), orgIDs)
			for i := range users {
				restrictUserDetails(&users[i], orgIDs)
			}
			return users, total, err
		}
	}
	return uc.authRepo.ListUsers(ctx, page.normalize())
}

func (uc *UseCase) UpdateUser(ctx context.Context, in *UpdateUser) (*User, error) {
	if err := uc.ensureCanAccessUser(ctx, in.ID, v1.OperationTemperateServiceUpdateUser); err != nil {
		return nil, err
	}
	return uc.authRepo.UpdateUser(ctx, in)
}

func (uc *UseCase) UpdateCurrentUserTheme(ctx context.Context, in *UpdateUserTheme) (*User, error) {
	auth, ok := AuthFromContext(ctx)
	if !ok {
		return nil, errors.Unauthorized(reasonUnauthorized, "auth context is missing")
	}
	in.UserID = auth.UserID
	return uc.authRepo.UpdateUserTheme(ctx, in)
}

func (uc *UseCase) DeleteUser(ctx context.Context, targetUserID int64) error {
	auth, ok := AuthFromContext(ctx)
	if !ok {
		return errors.Unauthorized(reasonUnauthorized, "auth context is missing")
	}
	if err := uc.ensureCanAccessUser(ctx, targetUserID, v1.OperationTemperateServiceDeleteUser); err != nil {
		return err
	}
	return uc.authRepo.DeleteUser(ctx, targetUserID, auth.UserID)
}

func (uc *UseCase) DeleteUserAuthSource(ctx context.Context, userID int64, source string) (*User, error) {
	if source == "" {
		return nil, errors.BadRequest(reasonInvalidArgument, "source is required")
	}
	return uc.authRepo.DeleteUserAuthSource(ctx, userID, source)
}

func (uc *UseCase) AssignUserRoles(ctx context.Context, userID int64, roleIDs []int64) (*User, error) {
	if err := uc.ensureCanAccessUser(ctx, userID, v1.OperationTemperateServiceAssignUserRoles); err != nil {
		return nil, err
	}
	return uc.authRepo.AssignUserRoles(ctx, userID, roleIDs)
}

func (uc *UseCase) AssignUserOrganization(ctx context.Context, userID, organizationUnitID int64) (*User, error) {
	if err := uc.ensureCanAccessUser(ctx, userID, v1.OperationTemperateServiceAssignUserOrganization); err != nil {
		return nil, err
	}
	return uc.authRepo.AssignUserOrganization(ctx, userID, organizationUnitID)
}

func (uc *UseCase) ListUserRoleScopes(ctx context.Context, userID int64) ([]UserRoleScope, error) {
	if err := uc.ensureCanAccessUser(ctx, userID, v1.OperationTemperateServiceListUserRoleScopes); err != nil {
		return nil, err
	}
	return uc.authRepo.ListUserRoleScopes(ctx, userID)
}

func (uc *UseCase) SetUserRoleScopes(ctx context.Context, userID int64, scopes []SetUserRoleScope) ([]UserRoleScope, error) {
	if err := uc.ensureCanAccessUser(ctx, userID, v1.OperationTemperateServiceSetUserRoleScopes); err != nil {
		return nil, err
	}
	auth, ok := AuthFromContext(ctx)
	if !ok {
		return nil, errors.Unauthorized(reasonUnauthorized, "auth context is missing")
	}
	allowedOrgIDs, global, err := uc.authRepo.AccessibleOrganizationIDs(ctx, auth.UserID, v1.OperationTemperateServiceSetUserRoleScopes)
	if err != nil {
		return nil, err
	}
	for _, scope := range scopes {
		if !global && !slices.Contains(allowedOrgIDs, scope.OrganizationUnitID) {
			return nil, errors.Forbidden(reasonForbidden, "permission denied")
		}
	}
	return uc.authRepo.SetUserRoleScopes(ctx, userID, scopes)
}

func (uc *UseCase) CreateRole(ctx context.Context, in *CreateRole) (*Role, error) {
	return uc.authRepo.CreateRole(ctx, in)
}

func (uc *UseCase) ListRoles(ctx context.Context, page Page) ([]Role, int, error) {
	return uc.authRepo.ListRoles(ctx, page.normalize())
}

func (uc *UseCase) GetRole(ctx context.Context, roleID int64) (*Role, error) {
	return uc.authRepo.GetRole(ctx, roleID)
}

func (uc *UseCase) UpdateRole(ctx context.Context, in *UpdateRole) (*Role, error) {
	return uc.authRepo.UpdateRole(ctx, in)
}

func (uc *UseCase) DeleteRole(ctx context.Context, roleID int64) error {
	return uc.authRepo.DeleteRole(ctx, roleID)
}

func (uc *UseCase) AssignRolePermissions(ctx context.Context, roleID int64, permissionIDs []int64) (*Role, error) {
	return uc.authRepo.AssignRolePermissions(ctx, roleID, permissionIDs)
}

func (uc *UseCase) SetRoleInheritances(ctx context.Context, roleID int64, inheritedRoleIDs []int64) (*Role, error) {
	return uc.authRepo.SetRoleInheritances(ctx, roleID, inheritedRoleIDs)
}

func (uc *UseCase) CreatePermission(ctx context.Context, in *CreatePermission) (*Permission, error) {
	return uc.authRepo.CreatePermission(ctx, in)
}

func (uc *UseCase) ListPermissions(ctx context.Context, page Page) ([]Permission, int, error) {
	return uc.authRepo.ListPermissions(ctx, page.normalize())
}

func (uc *UseCase) GetPermission(ctx context.Context, permissionID int64) (*Permission, error) {
	return uc.authRepo.GetPermission(ctx, permissionID)
}

func (uc *UseCase) UpdatePermission(ctx context.Context, in *UpdatePermission) (*Permission, error) {
	return uc.authRepo.UpdatePermission(ctx, in)
}

func (uc *UseCase) DeletePermission(ctx context.Context, permissionID int64) error {
	return uc.authRepo.DeletePermission(ctx, permissionID)
}

func (uc *UseCase) CreateOrganizationUnit(ctx context.Context, in *CreateOrganizationUnit) (*OrganizationUnit, error) {
	return uc.authRepo.CreateOrganizationUnit(ctx, in)
}

func (uc *UseCase) ListOrganizationUnits(ctx context.Context, filter OrganizationUnitFilter, page Page) ([]OrganizationUnit, int, error) {
	ids, global, err := uc.organizationReadScope(ctx, v1.OperationTemperateServiceListOrganizationUnits)
	if err != nil {
		return nil, 0, err
	}
	if !global {
		filter.AllowedIDs = append([]int64{}, ids...)
	}
	orgs, total, err := uc.authRepo.ListOrganizationUnits(ctx, filter, page.normalize())
	if !global {
		for i := range orgs {
			restrictOrganizationDetails(&orgs[i], ids)
		}
	}
	return orgs, total, err
}

func (uc *UseCase) ListOrganizationTree(ctx context.Context, filter OrganizationUnitFilter) ([]OrganizationUnit, error) {
	ids, global, err := uc.organizationReadScope(ctx, v1.OperationTemperateServiceListOrganizationTree)
	if err != nil {
		return nil, err
	}
	if !global {
		filter.AllowedIDs = append([]int64{}, ids...)
	}
	orgs, err := uc.authRepo.ListOrganizationTree(ctx, filter)
	if !global {
		for i := range orgs {
			restrictOrganizationDetails(&orgs[i], ids)
		}
	}
	return orgs, err
}

func (uc *UseCase) GetOrganizationUnit(ctx context.Context, id int64) (*OrganizationUnit, error) {
	ids, global, err := uc.organizationReadScope(ctx, v1.OperationTemperateServiceGetOrganizationUnit)
	if err != nil {
		return nil, err
	}
	if !global && !slices.Contains(ids, id) {
		return nil, errors.Forbidden(reasonForbidden, "permission denied")
	}
	org, err := uc.authRepo.GetOrganizationUnit(ctx, id)
	if err != nil || global {
		return org, err
	}
	restrictOrganizationDetails(org, ids)
	return org, nil
}

func (uc *UseCase) UpdateOrganizationUnit(ctx context.Context, in *UpdateOrganizationUnit) (*OrganizationUnit, error) {
	return uc.authRepo.UpdateOrganizationUnit(ctx, in)
}

func (uc *UseCase) DeleteOrganizationUnit(ctx context.Context, id int64) error {
	return uc.authRepo.DeleteOrganizationUnit(ctx, id)
}

func (uc *UseCase) ensureCanAccessUser(ctx context.Context, userID int64, operation string) error {
	auth, ok := AuthFromContext(ctx)
	if !ok {
		return errors.Unauthorized(reasonUnauthorized, "auth context is missing")
	}
	target, err := uc.authRepo.FindUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if target.OrganizationUnitID == 0 {
		return nil
	}
	allowed, global, err := uc.authRepo.AccessibleOrganizationIDs(ctx, auth.UserID, operation)
	if err != nil {
		return err
	}
	if global || slices.Contains(allowed, target.OrganizationUnitID) {
		return nil
	}
	return errors.Forbidden(reasonForbidden, "permission denied")
}

func (p Page) normalize() Page {
	if p.Size <= 0 || p.Size > 100 {
		p.Size = 50
	}
	if p.Token < 0 {
		p.Token = 0
	}
	return p
}

func hashPassword(password string) (string, error) {
	if strings.TrimSpace(password) == "" {
		return "", errors.BadRequest(reasonInvalidArgument, "password is required")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}

func randomPassword() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// HasOperation checks global permissions from the verified authentication context.
func HasOperation(ctx context.Context, operation string) bool {
	auth, ok := AuthFromContext(ctx)
	return ok && auth != nil && hasPermission(auth.Roles, auth.Permissions, operation)
}

func hasPermission(roles []Role, permissions []Permission, operation string) bool {
	if slices.ContainsFunc(roles, func(role Role) bool { return role.Name == adminRoleName }) {
		return true
	}
	for _, permission := range permissions {
		if permission.Module == "system" && permission.Action == "*" {
			return true
		}
		if permission.Operation != "" && permission.Operation == operation {
			return true
		}
		if permission.Operation != "" && strings.HasSuffix(permission.Operation, "*") &&
			strings.HasPrefix(operation, strings.TrimSuffix(permission.Operation, "*")) {
			return true
		}
	}
	return false
}

func (uc *UseCase) signToken(user *User) (string, error) {
	method, ok := jwtSigningMethod(uc.confData.GetApi().GetSigningMethod())
	if !ok {
		return "", errors.Unauthorized(reasonUnauthorized, "unsupported jwt signing method")
	}
	key := uc.confData.GetApi().GetJwtKey()
	if key == "" {
		return "", errors.Unauthorized(reasonUnauthorized, "jwt key is missing")
	}
	token := jwt.NewWithClaims(method, jwt.MapClaims{
		"user_id":  user.ID,
		"username": user.Username,
		"iat":      time.Now().Unix(),
		"exp":      time.Now().Add(uc.jwtTTL()).Unix(),
	})
	return token.SignedString([]byte(key))
}

func (uc *UseCase) jwtTTL() time.Duration {
	if ttl := uc.confData.GetApi().GetJwtTtl(); ttl != nil && ttl.AsDuration() > 0 {
		return ttl.AsDuration()
	}
	return time.Hour
}

func (uc *UseCase) signPreAuthToken(user *User, loginSource string) (string, error) {
	method, ok := jwtSigningMethod(uc.confData.GetApi().GetSigningMethod())
	if !ok {
		return "", errors.Unauthorized(reasonUnauthorized, "unsupported jwt signing method")
	}
	key := uc.confData.GetApi().GetJwtKey()
	if key == "" {
		return "", errors.Unauthorized(reasonUnauthorized, "jwt key is missing")
	}
	token := jwt.NewWithClaims(method, jwt.MapClaims{
		"user_id":      user.ID,
		"username":     user.Username,
		"login_source": loginSource,
		"totp_pending": true,
		"iat":          time.Now().Unix(),
		"exp":          time.Now().Add(5 * time.Minute).Unix(),
	})
	return token.SignedString([]byte(key))
}

func (uc *UseCase) parsePreAuthToken(rawToken string) (int64, string, error) {
	method, ok := jwtSigningMethod(uc.confData.GetApi().GetSigningMethod())
	if !ok {
		return 0, "", errors.Unauthorized(reasonUnauthorized, "unsupported jwt signing method")
	}
	key := uc.confData.GetApi().GetJwtKey()
	token, err := jwt.Parse(rawToken, func(t *jwt.Token) (any, error) {
		if t.Method != method {
			return nil, errors.Unauthorized(reasonUnauthorized, "unexpected signing method")
		}
		return []byte(key), nil
	})
	if err != nil || !token.Valid {
		return 0, "", errors.Unauthorized(reasonUnauthorized, "invalid pre-auth token")
	}
	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return 0, "", errors.Unauthorized(reasonUnauthorized, "invalid token claims")
	}
	pending, _ := claims["totp_pending"].(bool)
	if !pending {
		return 0, "", errors.Unauthorized(reasonUnauthorized, "not a pre-auth token")
	}
	loginSource, _ := claims["login_source"].(string)
	switch v := claims["user_id"].(type) {
	case float64:
		return int64(v), loginSource, nil
	case int64:
		return v, loginSource, nil
	default:
		return 0, "", errors.Unauthorized(reasonUnauthorized, "invalid user_id in token")
	}
}

func jwtSigningMethod(method string) (jwt.SigningMethod, bool) {
	switch strings.ToUpper(method) {
	case "", "HS512":
		return jwt.SigningMethodHS512, true
	case "HS256":
		return jwt.SigningMethodHS256, true
	case "HS384":
		return jwt.SigningMethodHS384, true
	default:
		return nil, false
	}
}
