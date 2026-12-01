package data

import (
	"context"
	"encoding/json"
	"math"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/aimodel"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/modelcenter"
)

type modelRepo struct {
	client *ent.Client
}

func NewModelRepo(data *Data) modelcenter.Repository {
	return &modelRepo{client: data.WriteEnt}
}

func (r *modelRepo) List(ctx context.Context, kind modelcenter.Kind, after string, limit int) ([]modelcenter.Record, error) {
	query := r.client.AIModel.Query().Where(aimodel.Deleted(false))
	if kind != "" {
		query.Where(aimodel.KindEQ(aimodel.Kind(kind)))
	}
	if after != "" {
		query.Where(aimodel.IDGT(after))
	}
	rows, err := query.Order(aimodel.ByID()).Limit(limit).All(ctx)
	if err != nil {
		return nil, modelStoreError(err)
	}
	records := make([]modelcenter.Record, 0, len(rows))
	for _, row := range rows {
		record, err := modelRecord(row)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}

func (r *modelRepo) Get(ctx context.Context, id string) (modelcenter.Record, error) {
	row, err := r.client.AIModel.Query().Where(aimodel.IDEQ(id), aimodel.Deleted(false)).Only(ctx)
	if err != nil {
		return modelcenter.Record{}, modelStoreError(err)
	}
	return modelRecord(row)
}

func (r *modelRepo) GetDefault(ctx context.Context, kind modelcenter.Kind) (modelcenter.Record, error) {
	row, err := r.client.AIModel.Query().Where(aimodel.DefaultKindEQ(string(kind)), aimodel.Deleted(false)).Only(ctx)
	if err != nil {
		return modelcenter.Record{}, modelStoreError(err)
	}
	return modelRecord(row)
}

func (r *modelRepo) Create(ctx context.Context, record modelcenter.Record) error {
	definition, err := json.Marshal(record.Definition)
	if err != nil {
		return modelStoreError(err)
	}
	create := r.client.AIModel.Create().
		SetID(record.ID).
		SetKind(aimodel.Kind(record.Definition.Kind)).
		SetDefinition(definition).
		SetVersion(record.Version)
	if len(record.EncryptedKey) > 0 {
		create.SetEncryptedKey(record.EncryptedKey)
	}
	return modelStoreError(create.Exec(ctx))
}

func (r *modelRepo) Replace(ctx context.Context, record modelcenter.Record, version int32, claimDefault bool) error {
	if !claimDefault {
		return replaceModel(ctx, r.client, record, version)
	}
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return modelStoreError(err)
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	if err := client.AIModel.Update().
		Where(aimodel.DefaultKindEQ(string(record.Definition.Kind)), aimodel.IDNEQ(record.ID), aimodel.VersionLT(math.MaxInt32)).
		ClearDefaultKind().AddVersion(1).Exec(ctx); err != nil {
		return modelStoreError(err)
	}
	if err := replaceModel(ctx, client, record, version); err != nil {
		return err
	}
	return modelStoreError(tx.Commit())
}

func replaceModel(ctx context.Context, client *ent.Client, record modelcenter.Record, version int32) error {
	definition, err := json.Marshal(record.Definition)
	if err != nil {
		return modelStoreError(err)
	}
	update := client.AIModel.Update().
		Where(aimodel.IDEQ(record.ID), aimodel.VersionEQ(version), aimodel.Deleted(false)).
		SetDefinition(definition).
		SetVersion(record.Version).
		SetApprovalPolicy(record.ApprovalPolicy).
		SetDeleted(record.Deleted)
	if len(record.EncryptedKey) == 0 {
		update.ClearEncryptedKey()
	} else {
		update.SetEncryptedKey(record.EncryptedKey)
	}
	classes := make([]string, 0, len(record.ApprovedClasses))
	for _, class := range record.ApprovedClasses {
		classes = append(classes, string(class))
	}
	if len(classes) == 0 {
		update.ClearApprovedClasses()
	} else {
		update.SetApprovedClasses(classes)
	}
	if record.IsDefault {
		update.SetDefaultKind(string(record.Definition.Kind))
	} else {
		update.ClearDefaultKind()
	}
	count, err := update.Save(ctx)
	if err != nil {
		return modelStoreError(err)
	}
	if count != 1 {
		return v1.ErrorVersionConflict("refresh the model version")
	}
	return nil
}

func modelRecord(row *ent.AIModel) (modelcenter.Record, error) {
	var definition modelcenter.Definition
	if err := json.Unmarshal(row.Definition, &definition); err != nil || string(definition.Kind) != string(row.Kind) {
		return modelcenter.Record{}, v1.ErrorAuthorizationUnavailable("model definition is unavailable")
	}
	classes := make([]modelcenter.Classification, 0, len(row.ApprovedClasses))
	for _, class := range row.ApprovedClasses {
		classes = append(classes, modelcenter.Classification(class))
	}
	return modelcenter.Record{
		Model: modelcenter.Model{
			ID: row.ID, Version: row.Version, Definition: definition,
			ApprovedClasses: classes, IsDefault: row.DefaultKind != nil,
		},
		EncryptedKey: row.EncryptedKey, ApprovalPolicy: row.ApprovalPolicy, Deleted: row.Deleted,
	}, nil
}

func modelStoreError(err error) error {
	switch {
	case err == nil:
		return nil
	case ent.IsNotFound(err):
		return v1.ErrorResourceNotFound("model not found")
	case ent.IsConstraintError(err):
		return v1.ErrorVersionConflict("refresh the model configuration")
	default:
		return v1.ErrorAuthorizationUnavailable("model storage unavailable")
	}
}
