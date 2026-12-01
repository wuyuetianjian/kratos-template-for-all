// Package aifoundation defines the boundary shared by the four AI centers.
package aifoundation

import (
	"context"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
)

type SubjectKind string

const (
	SubjectUser           SubjectKind = "user"
	SubjectServiceAccount SubjectKind = "service_account"
)

// Principal identifies the authenticated local actor. Tenant and external
// identity bindings require separate authoritative resolution.
type Principal struct {
	id   int64
	kind SubjectKind
}

func (p Principal) ID() int64         { return p.id }
func (p Principal) Kind() SubjectKind { return p.kind }

func PrincipalFromContext(ctx context.Context) (Principal, error) {
	auth, ok := biz.AuthFromContext(ctx)
	if !ok || auth == nil || auth.UserID <= 0 {
		return Principal{}, v1.ErrorUnauthenticated("authentication required")
	}
	kind := SubjectUser
	if auth.IsServiceAccount {
		kind = SubjectServiceAccount
	}
	return Principal{id: auth.UserID, kind: kind}, nil
}

type Gate struct {
	enabled bool
}

func NewGate(config *conf.AI) *Gate {
	return &Gate{enabled: config.GetEnabled()}
}

func (g *Gate) Check(ctx context.Context) error {
	if !g.enabled {
		return v1.ErrorAiDisabled("AI is disabled")
	}
	_, err := PrincipalFromContext(ctx)
	return err
}

// Unavailable fails closed while a capability awaits an authorization backend.
func (g *Gate) Unavailable(ctx context.Context) error {
	if err := g.Check(ctx); err != nil {
		return err
	}
	return v1.ErrorAuthorizationUnavailable("AI capability is unavailable")
}
