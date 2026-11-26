package biz

import (
	"context"
	"testing"
	"time"

	kerrors "github.com/go-kratos/kratos/v3/errors"
)

func TestCheckSessionRejectsMissingSession(t *testing.T) {
	repo := &sessionRepoStub{findErr: kerrors.NotFound(reasonNotFound, "session not found")}
	uc := &UseCase{sessionRepo: repo, hub: newSessionHub()}

	err := uc.CheckSession(context.Background(), "missing-token-hash")
	if !kerrors.IsUnauthorized(err) {
		t.Fatalf("CheckSession() error = %v, want unauthorized", err)
	}
	if repo.updated {
		t.Fatalf("missing session should not update last access")
	}
}

func TestCheckSessionUpdatesActiveSession(t *testing.T) {
	repo := &sessionRepoStub{session: &UserSession{
		ID:           11,
		Status:       SessionStatusActive,
		LastAccessAt: time.Now(),
	}}
	uc := &UseCase{sessionRepo: repo, hub: newSessionHub()}

	if err := uc.CheckSession(context.Background(), "active-token-hash"); err != nil {
		t.Fatalf("CheckSession() error = %v", err)
	}
	if !repo.updated {
		t.Fatalf("active session should update last access")
	}
}

type sessionRepoStub struct {
	session *UserSession
	findErr error
	updated bool
}

func (r *sessionRepoStub) CreateSession(context.Context, *UserSession) error {
	panic("not implemented")
}
func (r *sessionRepoStub) GetSession(context.Context, int64) (*UserSession, error) {
	panic("not implemented")
}
func (r *sessionRepoStub) FindSessionByTokenHash(context.Context, string) (*UserSession, error) {
	if r.findErr != nil {
		return nil, r.findErr
	}
	return r.session, nil
}
func (r *sessionRepoStub) UpdateSessionLastAccess(context.Context, string) error {
	r.updated = true
	return nil
}
func (r *sessionRepoStub) ListSessions(context.Context, SessionFilter, Page) ([]UserSession, int, error) {
	panic("not implemented")
}
func (r *sessionRepoStub) KickSession(context.Context, int64, string) error { panic("not implemented") }
func (r *sessionRepoStub) ExpireSession(context.Context, string) error      { return nil }
func (r *sessionRepoStub) ExpireInactiveSessions(context.Context, time.Time) ([]int64, error) {
	panic("not implemented")
}
func (r *sessionRepoStub) DeleteSessionsBefore(context.Context, time.Time) error {
	panic("not implemented")
}
