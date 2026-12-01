package data

import (
	"context"
	"reflect"
	"slices"

	"github.com/google/uuid"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/knowledgeresource"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/knowledgesync"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/knowledge"
)

func (r *knowledgeRepo) Directory(ctx context.Context, actor knowledge.Access, req knowledge.DirectoryRequest, groups bool, validate knowledge.PolicyValidator) (int32, error) {
	var epoch int32
	err := r.tx(ctx, func(client *ent.Client) error {
		source, err := knowledgeFence(ctx, client, actor, req.SystemID)
		if err != nil {
			return err
		}
		if source.Mode == "local" || source.Ingestion.IdentityDatasetID != req.DatasetID {
			return v1.ErrorSourceAccessDenied("directory sync scope denied")
		}
		if source.Directory == nil {
			source.Directory = &authorization.Directory{}
		}
		state := source.Directory
		if state.RevokedAt == nil {
			state.RevokedAt = make(map[string]int64)
		}
		action := "sync_identities"
		if groups {
			action = "sync_groups"
			if state.IdentityVersion == 0 || req.Version < state.GroupVersion ||
				(req.Version == state.GroupVersion && !reflect.DeepEqual(req.Groups, state.Groups)) {
				return changeConflict()
			}
			state.GroupVersion, state.Groups = req.Version, req.Groups
		} else {
			if req.Version < state.IdentityVersion ||
				(req.Version == state.IdentityVersion && !reflect.DeepEqual(req.Identities, state.Identities)) {
				return changeConflict()
			}
			active := make(map[string]bool)
			known := make(map[string]bool)
			for _, item := range req.Identities {
				if known[item.Subject] {
					return v1.ErrorInvalidSourcePolicy("duplicate directory identity")
				}
				known[item.Subject], active[item.Subject] = true, item.Active
			}
			for _, old := range state.Identities {
				if old.Active && !active[old.Subject] {
					state.RevokedAt[old.Subject] = req.Version
				}
			}
			for _, item := range req.Identities {
				if !item.Active && state.RevokedAt[item.Subject] == 0 {
					state.RevokedAt[item.Subject] = req.Version
				}
			}
			for i, group := range state.Groups {
				state.Groups[i].Subjects = slices.DeleteFunc(group.Subjects, func(subject string) bool { return !active[subject] })
			}
			state.IdentityVersion, state.Identities = req.Version, req.Identities
		}
		if err := commitSource(ctx, client, source, validate); err != nil {
			return err
		}
		epoch = source.Epoch
		return knowledgeAudit(ctx, client, actor, source.ID, action, "")
	})
	return epoch, err
}

func (r *knowledgeRepo) Sync(ctx context.Context, id string) (knowledge.SyncState, error) {
	return syncRow(ctx, r.client, id)
}

func syncRow(ctx context.Context, client *ent.Client, id string) (knowledge.SyncState, error) {
	row, err := client.KnowledgeSync.Get(ctx, id)
	if err != nil {
		return knowledge.SyncState{}, knowledgeError(err)
	}
	var state knowledge.SyncState
	if err := decodeState(row.State, &state); err != nil {
		return knowledge.SyncState{}, err
	}
	return state, nil
}

func (r *knowledgeRepo) Sweep(ctx context.Context, actor knowledge.Access, op string, req knowledge.SyncRequest, validate knowledge.PolicyValidator, max int) (knowledge.SyncState, error) {
	if op == "status" {
		state, err := r.Sync(ctx, req.ID)
		if err != nil {
			return knowledge.SyncState{}, err
		}
		if state.Owner != actor.AccountID {
			return knowledge.SyncState{}, v1.ErrorResourceNotFound("sync not found")
		}
		return state, nil
	}
	var result knowledge.SyncState
	err := r.tx(ctx, func(client *ent.Client) error {
		source, err := knowledgeFence(ctx, client, actor, req.SystemID)
		if err != nil {
			return err
		}
		if op == "start" {
			if req.Mode == "full" && !source.Ingestion.AllowFullSync {
				return v1.ErrorSourceAccessDenied("full snapshot is not enabled")
			}
			result = knowledge.SyncState{ID: uuid.NewString(), SystemID: req.SystemID, DatasetID: req.DatasetID, Owner: actor.AccountID,
				Mode: req.Mode, Watermark: req.Watermark, Expected: req.Expected, Status: "open", Seen: make(map[string]bool)}
			state, err := encodeState(result)
			if err != nil {
				return err
			}
			if err := client.KnowledgeSync.Create().SetID(result.ID).SetSourceID(result.SystemID).SetDatasetID(result.DatasetID).
				SetState(state).Exec(ctx); err != nil {
				return knowledgeError(err)
			}
			return knowledgeAudit(ctx, client, actor, req.SystemID, "sync_start", result.ID)
		}
		state, err := syncRow(ctx, client, req.ID)
		if err != nil {
			return err
		}
		if state.Owner != actor.AccountID || state.SystemID != req.SystemID || state.DatasetID != req.DatasetID {
			return v1.ErrorResourceNotFound("sync not found")
		}
		switch op {
		case "checkpoint":
			if err := checkpoint(ctx, client, &state, req, max); err != nil {
				return err
			}
		case "complete":
			if state.Status == "completed" {
				result = state
				return nil
			}
			if state.Status != "open" || !state.FinalPage || len(state.Seen) != int(state.Expected) || req.Page != state.Page {
				return changeConflict()
			}
			if err := requireFreshWatermark(ctx, client, state, max); err != nil {
				return err
			}
			if state.Mode == "full" {
				if !source.Ingestion.AllowFullSync {
					return v1.ErrorSourceAccessDenied("full snapshot is not enabled")
				}
				if err := completeFullSync(ctx, client, &source, &state, max); err != nil {
					return err
				}
				if err := commitSource(ctx, client, source, validate); err != nil {
					return err
				}
			}
			state.Status = "completed"
		default:
			return v1.ErrorInvalidPayload("invalid sync operation")
		}
		result = state
		encoded, err := encodeState(state)
		if err != nil {
			return err
		}
		if err := client.KnowledgeSync.UpdateOneID(state.ID).SetState(encoded).Exec(ctx); err != nil {
			return knowledgeError(err)
		}
		return knowledgeAudit(ctx, client, actor, req.SystemID, "sync_"+op, state.ID)
	})
	return result, err
}

func checkpoint(ctx context.Context, client *ent.Client, state *knowledge.SyncState, req knowledge.SyncRequest, max int) error {
	requestDigest := knowledge.Digest(struct {
		Page   int32
		Cursor string
		IDs    []string
		Final  bool
	}{req.Page, req.Cursor, req.TaskIDs, req.FinalPage})
	if req.Page == state.Page && requestDigest == state.CheckpointDigest {
		return nil
	}
	if state.Status != "open" || state.FinalPage || req.Page != state.Page+1 {
		return changeConflict()
	}
	if state.Seen == nil {
		state.Seen = make(map[string]bool)
	}
	for _, taskID := range req.TaskIDs {
		task, ok, err := taskRow(ctx, client, taskID)
		if err != nil {
			return err
		}
		if !ok || task.SyncID != state.ID || task.Actor.AccountID != state.Owner || task.Kind != knowledge.Ingest ||
			task.Ref.SystemID != state.SystemID || task.Ref.DatasetID != state.DatasetID || task.EventVersion > state.Watermark {
			return v1.ErrorInvalidPayload("sync page contains an invalid receipt")
		}
		if state.Seen[task.Ref.ResourceID] {
			return v1.ErrorInvalidPayload("duplicate resource in sync snapshot")
		}
		state.Seen[task.Ref.ResourceID] = true
	}
	if len(state.Seen) > max || len(state.Seen) > int(state.Expected) || (req.FinalPage && len(state.Seen) != int(state.Expected)) {
		return changeConflict()
	}
	state.Page, state.Cursor, state.FinalPage, state.CheckpointDigest = req.Page, req.Cursor, req.FinalPage, requestDigest
	return nil
}

func requireFreshWatermark(ctx context.Context, client *ent.Client, state knowledge.SyncState, max int) error {
	rows, err := client.KnowledgeSync.Query().Where(knowledgesync.SourceID(state.SystemID),
		knowledgesync.DatasetID(state.DatasetID), knowledgesync.IDNEQ(state.ID)).Limit(max + 1).All(ctx)
	if err != nil {
		return knowledgeError(err)
	}
	if len(rows) > max {
		return v1.ErrorInvalidSourcePolicy("sync history exceeds configured scope")
	}
	for _, row := range rows {
		var other knowledge.SyncState
		if err := decodeState(row.State, &other); err != nil {
			return err
		}
		if other.Status == "completed" && other.Watermark >= state.Watermark {
			return changeConflict()
		}
	}
	return nil
}

func completeFullSync(ctx context.Context, client *ent.Client, source *authorization.Source, sync *knowledge.SyncState, max int) error {
	rows, err := client.KnowledgeResource.Query().Where(knowledgeresource.SourceID(sync.SystemID),
		knowledgeresource.DatasetID(sync.DatasetID)).Limit(max + 1).All(ctx)
	if err != nil {
		return knowledgeError(err)
	}
	if len(rows) > max {
		return v1.ErrorInvalidSourcePolicy("sync dataset exceeds configured reconciliation limit")
	}
	for _, row := range rows {
		var resource knowledge.Resource
		if err := decodeState(row.State, &resource); err != nil {
			return err
		}
		if resource.EventVersion > sync.Watermark || resource.Status == knowledge.Deleted || sync.Seen[resource.ResourceID] {
			continue
		}
		if err := blockKnowledgeRow(ctx, client, source, resource, knowledge.Deleted, sync.Watermark); err != nil {
			return err
		}
		sync.Removed++
	}
	return nil
}
