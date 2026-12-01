package biz

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"time"
)

const (
	SessionStatusActive  = "active"
	SessionStatusKicked  = "kicked"
	SessionStatusExpired = "expired"

	settingAuditLogRetentionDays   = "audit_log_retention_days"
	settingSessionLogRetentionDays = "session_log_retention_days"
	DefaultServiceName             = "Temperate"

	defaultAuditLogRetentionDays   = 90
	defaultSessionLogRetentionDays = 30
)

type UserSession struct {
	ID            int64
	UserID        int64
	Username      string
	TokenHash     string
	IP            string
	Browser       string
	OS            string
	Status        string
	KickedBy      string
	LoginSource   string
	SSOProviderID int64
	NameID        string
	LoginAt       time.Time
	LastAccessAt  time.Time
}

type AuditLogEntry struct {
	ID           int64
	UserID       int64
	Username     string
	Action       string
	ResourceType string
	ResourceName string
	IP           string
	Detail       string
	CreatedAt    time.Time
}

type AuditLogFilter struct {
	Action       string
	Username     string
	ResourceType string
	StartTime    time.Time
	EndTime      time.Time
}

type SystemSettings struct {
	AuditLogRetentionDays   int32
	SessionLogRetentionDays int32
	ServiceName             string
	SiteIcon                string
	CornerIcon              string
	TOTPEnabled             bool
	DefaultThemePreset      string
	DefaultThemeMode        string
	DefaultThemeConfig      string
	// LocalAuthDisabled is stored inverted so the zero value keeps local login enabled.
	LocalAuthDisabled           bool
	OrganizationExternalManaged *bool
}

func (s *SystemSettings) IsOrganizationExternalManaged() bool {
	return s != nil && s.OrganizationExternalManaged != nil && *s.OrganizationExternalManaged
}

// SessionFilter narrows ListSessions results.
type SessionFilter struct {
	Username string
	Status   string
}

type SessionRepo interface {
	CreateSession(ctx context.Context, session *UserSession) error
	GetSession(ctx context.Context, sessionID int64) (*UserSession, error)
	FindSessionByTokenHash(ctx context.Context, tokenHash string) (*UserSession, error)
	UpdateSessionLastAccess(ctx context.Context, tokenHash string) error
	ListSessions(ctx context.Context, filter SessionFilter, page Page) ([]UserSession, int, error)
	KickSession(ctx context.Context, sessionID int64, kickedBy string) error
	ExpireSession(ctx context.Context, tokenHash string) error
	ExpireInactiveSessions(ctx context.Context, idleSince time.Time) ([]int64, error)
	DeleteSessionsBefore(ctx context.Context, before time.Time) error
}

type AuditLogRepo interface {
	CreateAuditLog(ctx context.Context, entry *AuditLogEntry) error
	ListAuditLogs(ctx context.Context, filter AuditLogFilter, page Page) ([]AuditLogEntry, int, error)
	DeleteAuditLogsBefore(ctx context.Context, before time.Time) error
}

type SettingsRepo interface {
	GetSettings(ctx context.Context) (*SystemSettings, error)
	UpdateSettings(ctx context.Context, settings *SystemSettings) error
}

func TokenHash(rawToken string) string {
	sum := sha256.Sum256([]byte(rawToken))
	return fmt.Sprintf("%x", sum)
}

func ParseUserAgent(ua string) (browser, os string) {
	ua = strings.ToLower(ua)
	switch {
	case strings.Contains(ua, "edg/"):
		browser = "Edge"
	case strings.Contains(ua, "opr/") || strings.Contains(ua, "opera"):
		browser = "Opera"
	case strings.Contains(ua, "chrome"):
		browser = "Chrome"
	case strings.Contains(ua, "safari") && !strings.Contains(ua, "chrome"):
		browser = "Safari"
	case strings.Contains(ua, "firefox"):
		browser = "Firefox"
	default:
		browser = "Unknown"
	}
	switch {
	case strings.Contains(ua, "windows"):
		os = "Windows"
	case strings.Contains(ua, "iphone") || strings.Contains(ua, "ipad"):
		os = "iOS"
	case strings.Contains(ua, "mac os"):
		os = "macOS"
	case strings.Contains(ua, "android"):
		os = "Android"
	case strings.Contains(ua, "linux"):
		os = "Linux"
	default:
		os = "Unknown"
	}
	return
}

func (uc *UseCase) CreateSession(ctx context.Context, tokenHash, ip, browser, os string, userID int64, username string, loginSource string) error {
	return uc.CreateSSOSession(ctx, tokenHash, ip, browser, os, userID, username, loginSource, 0, "")
}

func (uc *UseCase) CreateSSOSession(ctx context.Context, tokenHash, ip, browser, os string, userID int64, username string, loginSource string, ssoProviderID int64, nameID string) error {
	return uc.sessionRepo.CreateSession(ctx, &UserSession{
		UserID:        userID,
		Username:      username,
		TokenHash:     tokenHash,
		IP:            ip,
		Browser:       browser,
		OS:            os,
		Status:        SessionStatusActive,
		LoginSource:   loginSource,
		SSOProviderID: ssoProviderID,
		NameID:        nameID,
	})
}

const sessionIdleTimeout = time.Hour

// ValidateSessionActor reads the authoritative session without extending it.
func (uc *UseCase) ValidateSessionActor(ctx context.Context, userID int64, hash string) (int64, error) {
	session, err := uc.sessionRepo.FindSessionByTokenHash(ctx, hash)
	if err != nil || session == nil || session.UserID != userID || session.Status != SessionStatusActive ||
		time.Since(session.LastAccessAt) > sessionIdleTimeout {
		return 0, ErrUnauthorized()
	}
	return session.ID, nil
}

func (uc *UseCase) CheckSession(ctx context.Context, tokenHash string) error {
	session, err := uc.sessionRepo.FindSessionByTokenHash(ctx, tokenHash)
	if err != nil {
		return ErrUnauthorized()
	}
	if session.Status != SessionStatusActive {
		return ErrUnauthorized()
	}
	if time.Since(session.LastAccessAt) > sessionIdleTimeout {
		_ = uc.sessionRepo.ExpireSession(ctx, tokenHash)
		uc.hub.NotifyExpired(session.ID)
		return ErrUnauthorized()
	}
	_ = uc.sessionRepo.UpdateSessionLastAccess(ctx, tokenHash)
	return nil
}

func (uc *UseCase) ListSessions(ctx context.Context, filter SessionFilter, page Page) ([]UserSession, int, error) {
	return uc.sessionRepo.ListSessions(ctx, filter, page.normalize())
}

func (uc *UseCase) GetSession(ctx context.Context, sessionID int64) (*UserSession, error) {
	return uc.sessionRepo.GetSession(ctx, sessionID)
}

func (uc *UseCase) LogoutSession(ctx context.Context, rawToken string) error {
	if rawToken == "" {
		return nil
	}
	return uc.sessionRepo.ExpireSession(ctx, TokenHash(rawToken))
}

func (uc *UseCase) Hub() *SessionHub {
	return uc.hub
}

func (uc *UseCase) KickSession(ctx context.Context, sessionID int64) error {
	auth, ok := AuthFromContext(ctx)
	if !ok {
		return ErrUnauthorized()
	}
	if err := uc.sessionRepo.KickSession(ctx, sessionID, auth.Username); err != nil {
		return err
	}
	uc.hub.Notify(sessionID)
	return nil
}

func (uc *UseCase) FindSessionByToken(ctx context.Context, rawToken string) (*UserSession, error) {
	return uc.sessionRepo.FindSessionByTokenHash(ctx, TokenHash(rawToken))
}

func (uc *UseCase) LogAuditEvent(ctx context.Context, action, resourceType, resourceName, ip, detail string) {
	auth, _ := AuthFromContext(ctx)
	var userID int64
	var username string
	if auth != nil {
		userID = auth.UserID
		username = auth.Username
	}
	if username == "" && (action == "login" || action == "logout") {
		username = resourceName
	}
	_ = uc.auditRepo.CreateAuditLog(ctx, &AuditLogEntry{
		UserID:       userID,
		Username:     username,
		Action:       action,
		ResourceType: resourceType,
		ResourceName: resourceName,
		IP:           ip,
		Detail:       detail,
	})
}

func (uc *UseCase) ListAuditLogs(ctx context.Context, filter AuditLogFilter, page Page) ([]AuditLogEntry, int, error) {
	return uc.auditRepo.ListAuditLogs(ctx, filter, page.normalize())
}

func (uc *UseCase) GetSettings(ctx context.Context) (*SystemSettings, error) {
	return uc.settingsRepo.GetSettings(ctx)
}

func (uc *UseCase) UpdateSettings(ctx context.Context, settings *SystemSettings) error {
	return uc.settingsRepo.UpdateSettings(ctx, settings)
}

func (uc *UseCase) scheduleCleanup() {
	_, _ = uc.cron.AddFunc("0 0 * * *", func() {
		ctx := context.Background()
		settings, err := uc.settingsRepo.GetSettings(ctx)
		if err != nil {
			uc.log.Warn("failed to load settings for cleanup", "error", err)
			return
		}
		auditDays := settings.AuditLogRetentionDays
		if auditDays <= 0 {
			auditDays = defaultAuditLogRetentionDays
		}
		sessionDays := settings.SessionLogRetentionDays
		if sessionDays <= 0 {
			sessionDays = defaultSessionLogRetentionDays
		}
		if err := uc.auditRepo.DeleteAuditLogsBefore(ctx, time.Now().AddDate(0, 0, -int(auditDays))); err != nil {
			uc.log.Warn("audit log cleanup failed", "error", err)
		}
		if err := uc.sessionRepo.DeleteSessionsBefore(ctx, time.Now().AddDate(0, 0, -int(sessionDays))); err != nil {
			uc.log.Warn("session cleanup failed", "error", err)
		}
	})
	_, _ = uc.cron.AddFunc("*/5 * * * *", func() {
		ctx := context.Background()
		ids, err := uc.sessionRepo.ExpireInactiveSessions(ctx, time.Now().Add(-sessionIdleTimeout))
		if err != nil {
			uc.log.Warn("idle session cleanup failed", "error", err)
			return
		}
		for _, id := range ids {
			uc.hub.NotifyExpired(id)
		}
	})
	uc.cron.Start()
}
