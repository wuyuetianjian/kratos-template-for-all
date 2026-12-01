package data

import (
	"context"
	"time"

	"github.com/google/uuid"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/connector"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/connectorcursor"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/connectorwebhookreceipt"
)

type connectorRepo struct{ client *ent.Client }

func NewConnectorRepo(data *Data) connector.Repository {
	return &connectorRepo{client: data.sensitiveEnt}
}

func (r *connectorRepo) Ensure(ctx context.Context, id, scope string, now time.Time) error {
	row, err := r.client.ConnectorCursor.Get(ctx, id)
	if ent.IsNotFound(err) {
		err = r.client.ConnectorCursor.Create().SetID(id).SetScopeKey(scope).
			SetLeaseUntil(now).SetNextPollAt(now).Exec(ctx)
		if !ent.IsConstraintError(err) {
			return connectorError(err)
		}
		row, err = r.client.ConnectorCursor.Get(ctx, id)
	}
	if err != nil {
		return connectorError(err)
	}
	if row.ScopeKey != scope {
		return v1.ErrorVersionConflict("Connector ID is already bound to a different source or endpoint")
	}
	return nil
}

func (r *connectorRepo) Status(ctx context.Context, id, scope string) (connector.Status, error) {
	row, err := r.client.ConnectorCursor.Get(ctx, id)
	if ent.IsNotFound(err) {
		return connector.Status{ID: id}, nil
	}
	if err != nil {
		return connector.Status{}, connectorError(err)
	}
	if row.ScopeKey != scope {
		return connector.Status{ID: id, ErrorCode: "CONNECTOR_SCOPE_CHANGED"}, nil
	}
	return toConnectorStatus(row), nil
}

func toConnectorStatus(row *ent.ConnectorCursor) connector.Status {
	result := connector.Status{ID: row.ID, Cursor: row.Cursor, Sequence: row.Sequence, ErrorCode: row.ErrorCode,
		LeaseUntil: row.LeaseUntil, NextPoll: row.NextPollAt}
	if row.LastSuccessAt != nil {
		result.LastSuccess = *row.LastSuccessAt
	}
	return result
}

func (r *connectorRepo) Claim(ctx context.Context, id, scope string, now time.Time, ttl time.Duration) (connector.Lease, error) {
	token := uuid.NewString()
	count, err := r.client.ConnectorCursor.Update().Where(connectorcursor.IDEQ(id), connectorcursor.ScopeKeyEQ(scope),
		connectorcursor.NextPollAtLTE(now), connectorcursor.LeaseUntilLTE(now)).
		SetLeaseToken(token).SetLeaseUntil(now.Add(ttl)).Save(ctx)
	if err != nil || count == 0 {
		return connector.Lease{}, connectorError(err)
	}
	row, err := r.client.ConnectorCursor.Query().Where(connectorcursor.IDEQ(id), connectorcursor.LeaseTokenEQ(token)).Only(ctx)
	if err != nil {
		return connector.Lease{}, connectorError(err)
	}
	return connector.Lease{Status: toConnectorStatus(row), Token: token, Wake: row.Wake}, nil
}

func (r *connectorRepo) Checkpoint(ctx context.Context, lease connector.Lease, cursor string, sequence int64, now time.Time) error {
	count, err := r.client.ConnectorCursor.Update().Where(connectorcursor.IDEQ(lease.ID), connectorcursor.LeaseTokenEQ(lease.Token),
		connectorcursor.LeaseUntilGT(now), connectorcursor.SequenceEQ(lease.Sequence), connectorcursor.CursorEQ(lease.Cursor)).
		SetCursor(cursor).SetSequence(sequence).Save(ctx)
	return connectorUpdate(count, err)
}

func (r *connectorRepo) Finish(ctx context.Context, lease connector.Lease, next time.Time, code string, successful time.Time) error {
	now := time.Now()
	query := func() *ent.ConnectorCursorUpdate {
		return r.client.ConnectorCursor.Update().Where(connectorcursor.IDEQ(lease.ID), connectorcursor.LeaseTokenEQ(lease.Token),
			connectorcursor.LeaseUntilGT(now)).SetErrorCode(code).SetLeaseToken("").SetLeaseUntil(now).
			SetNillableLastSuccessAt(optionalTime(successful))
	}
	count, err := query().Where(connectorcursor.WakeEQ(lease.Wake)).SetNextPollAt(next).Save(ctx)
	if err != nil || count != 0 {
		return connectorUpdate(count, err)
	}
	// A notification arrived while the worker held the lease.
	count, err = query().Where(connectorcursor.WakeNEQ(lease.Wake)).SetNextPollAt(now).Save(ctx)
	return connectorUpdate(count, err)
}

func optionalTime(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	return &value
}

func (r *connectorRepo) Wake(ctx context.Context, id, scope string, now time.Time) error {
	return wakeConnector(ctx, r.client, id, scope, now)
}

func wakeConnector(ctx context.Context, client *ent.Client, id, scope string, now time.Time) error {
	count, err := client.ConnectorCursor.Update().Where(connectorcursor.IDEQ(id), connectorcursor.ScopeKeyEQ(scope)).
		AddWake(1).SetNextPollAt(now).Save(ctx)
	return connectorUpdate(count, err)
}

func (r *connectorRepo) Receive(ctx context.Context, id, scope, receipt string, now, expires time.Time) error {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return connectorError(err)
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	expired, err := client.ConnectorWebhookReceipt.Query().Where(connectorwebhookreceipt.ExpiresAtLTE(now)).
		Order(connectorwebhookreceipt.ByExpiresAt()).Limit(128).IDs(ctx)
	if err != nil {
		return connectorError(err)
	}
	if len(expired) > 0 {
		if _, err := client.ConnectorWebhookReceipt.Delete().Where(connectorwebhookreceipt.IDIn(expired...),
			connectorwebhookreceipt.ExpiresAtLTE(now)).Exec(ctx); err != nil {
			return connectorError(err)
		}
	}
	err = client.ConnectorWebhookReceipt.Create().SetID(receipt).SetExpiresAt(expires).Exec(ctx)
	if ent.IsConstraintError(err) {
		return nil
	}
	if err != nil {
		return connectorError(err)
	}
	if err := wakeConnector(ctx, client, id, scope, now); err != nil {
		return err
	}
	return connectorError(tx.Commit())
}

func connectorUpdate(count int, err error) error {
	if err != nil {
		return connectorError(err)
	}
	if count != 1 {
		return v1.ErrorVersionConflict("Connector cursor or lease changed")
	}
	return nil
}

func connectorError(err error) error {
	if err == nil {
		return nil
	}
	return v1.ErrorAuthorizationUnavailable("Connector state storage unavailable")
}
