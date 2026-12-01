package data

import (
	"context"
	"database/sql"
	"errors"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/aiconfig"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent"
)

const aiSettingsID = "runtime"

type aiSettingsRepo struct{ client *ent.Client }

func NewAISettingsRepo(data *Data) aiconfig.Repository {
	return &aiSettingsRepo{client: data.sensitiveEnt}
}

func (r *aiSettingsRepo) Load(ctx context.Context) (aiconfig.Record, error) {
	record, err := loadAISettings(ctx, r.client)
	if err != nil {
		return aiconfig.Record{}, settingsUnavailable()
	}
	return record, nil
}

func loadAISettings(ctx context.Context, client *ent.Client) (aiconfig.Record, error) {
	row, err := client.AIRuntimeSetting.Get(ctx, aiSettingsID)
	if ent.IsNotFound(err) {
		return aiconfig.Record{}, nil
	}
	if err != nil {
		return aiconfig.Record{}, err
	}
	return aiconfig.Record{Settings: row.Settings, Credentials: row.Credentials}, nil
}

func (r *aiSettingsRepo) Update(ctx context.Context, actor *biz.AuthContext, apply func(aiconfig.Record) (aiconfig.Record, error)) error {
	for range 3 {
		retry, err := r.update(ctx, actor, apply)
		if !retry || ctx.Err() != nil {
			return err
		}
	}
	return settingsUnavailable()
}

func (r *aiSettingsRepo) update(ctx context.Context, actor *biz.AuthContext, apply func(aiconfig.Record) (aiconfig.Record, error)) (bool, error) {
	tx, err := r.client.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return false, settingsUnavailable()
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	current, err := loadAISettings(ctx, client)
	if err != nil {
		return settingsRetryable(err), settingsUnavailable()
	}
	next, err := apply(current)
	if err != nil {
		return false, err
	}
	if len(current.Settings) == 0 {
		err = client.AIRuntimeSetting.Create().SetID(aiSettingsID).
			SetSettings(next.Settings).SetCredentials(next.Credentials).Exec(ctx)
		if ent.IsConstraintError(err) {
			return true, settingsUnavailable()
		}
	} else {
		err = client.AIRuntimeSetting.UpdateOneID(aiSettingsID).
			SetSettings(next.Settings).SetCredentials(next.Credentials).Exec(ctx)
	}
	if err == nil {
		err = client.AuditLog.Create().SetUserID(actor.UserID).SetUsername(actor.Username).
			SetAction("update").SetResourceType("ai_runtime_settings").
			SetResourceName(aiSettingsID).Exec(ctx)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		return settingsRetryable(err), settingsUnavailable()
	}
	return false, nil
}

func settingsRetryable(err error) bool {
	var postgres *pgconn.PgError
	if errors.As(err, &postgres) {
		return postgres.Code == "40001" || postgres.Code == "40P01"
	}
	var mysqlError *mysql.MySQLError
	return errors.As(err, &mysqlError) && mysqlError.Number == 1213
}

func settingsUnavailable() error {
	return v1.ErrorAuthorizationUnavailable("AI settings unavailable")
}
