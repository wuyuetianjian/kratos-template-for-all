package data

import (
	"context"
	"time"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/authorizationsource"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/knowledgeresource"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/knowledgesync"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/knowledgetask"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/knowledge"
)

func (r *knowledgeRepo) Inventory(ctx context.Context, query knowledge.InventoryQuery, epoch int32, includeRules bool) (knowledge.InventoryPage, error) {
	var page knowledge.InventoryPage
	limit := knowledge.InventoryPageSize
	row, err := r.client.AuthorizationSource.Query().Where(authorizationsource.IDEQ(query.SystemID), authorizationsource.EpochEQ(epoch)).Only(ctx)
	if ent.IsNotFound(err) {
		return page, changeConflict()
	}
	if err != nil {
		return page, knowledgeError(err)
	}
	var source authorization.Source
	if err := decodeState(row.Policy, &source); err != nil {
		return page, err
	}
	source.Epoch = row.Epoch
	page.External = source.Mode != "local"
	switch query.Section {
	case "files":
		rows, err := r.client.KnowledgeResource.Query().Where(knowledgeresource.SourceID(query.SystemID), knowledgeresource.DatasetID(query.DatasetID),
			knowledgeresource.IDGT(query.Cursor)).Order(knowledgeresource.ByID()).Limit(limit + 1).All(ctx)
		if err != nil {
			return page, knowledgeError(err)
		}
		if len(rows) > limit {
			page.NextCursor, rows = rows[limit-1].ID, rows[:limit]
		}
		for _, row := range rows {
			var resource knowledge.Resource
			if err := decodeState(row.State, &resource); err != nil {
				return page, err
			}
			page.Files = append(page.Files, knowledge.ConsoleFile(source, resource, includeRules))
		}
	case "tasks":
		rows, err := r.client.KnowledgeTask.Query().Where(knowledgetask.SourceID(query.SystemID), knowledgetask.DatasetID(query.DatasetID),
			knowledgetask.IDGT(query.Cursor)).Order(knowledgetask.ByID()).Limit(limit + 1).All(ctx)
		if err != nil {
			return page, knowledgeError(err)
		}
		if len(rows) > limit {
			page.NextCursor, rows = rows[limit-1].ID, rows[:limit]
		}
		for _, row := range rows {
			var task knowledge.Task
			if err := decodeState(row.State, &task); err != nil {
				return page, err
			}
			page.Tasks = append(page.Tasks, task)
		}
	case "sync":
		rows, err := r.client.KnowledgeSync.Query().Where(knowledgesync.SourceID(query.SystemID), knowledgesync.DatasetID(query.DatasetID),
			knowledgesync.IDGT(query.Cursor)).Order(knowledgesync.ByID()).Limit(limit + 1).All(ctx)
		if err != nil {
			return page, knowledgeError(err)
		}
		if len(rows) > limit {
			page.NextCursor, rows = rows[limit-1].ID, rows[:limit]
		}
		for _, row := range rows {
			var state knowledge.SyncState
			if err := decodeState(row.State, &state); err != nil {
				return page, err
			}
			page.SyncRuns = append(page.SyncRuns, state)
		}
	}
	return page, nil
}

func (r *knowledgeRepo) UpdateFileACL(ctx context.Context, update knowledge.FileACLUpdate, validate knowledge.PolicyValidator) (knowledge.InventoryFile, error) {
	var result knowledge.InventoryFile
	actor, ok := biz.AuthFromContext(ctx)
	if !ok || actor.IsServiceAccount {
		return result, v1.ErrorSourceAccessDenied("knowledge console requires a user")
	}
	err := r.tx(ctx, func(client *ent.Client) error {
		source, err := sourceFence(ctx, client, update.SystemID, update.SourceEpoch)
		if err != nil {
			return err
		}
		resource, found, err := resourceRow(ctx, client, update.Ref)
		if err != nil {
			return err
		}
		if !found {
			return v1.ErrorResourceNotFound("resource not found")
		}
		if err := validateAncestors(ctx, client, source, resource.Ref); err != nil {
			return err
		}
		if err := knowledge.ApplyFileACL(&source, &resource, update); err != nil {
			return err
		}
		task, found, err := taskRow(ctx, client, resource.TaskID)
		if err != nil {
			return err
		}
		if !found {
			return changeConflict()
		}
		task.ACLVersion, task.SecurityEpoch = resource.ACLVersion, resource.SecurityEpoch
		switch resource.Status {
		case knowledge.Ready:
			task.Status = knowledge.Ready
		case knowledge.WaitingACL:
			if resource.RevisionID != "" {
				resource.Status, task.Status = knowledge.Pending, knowledge.Pending
				now := time.Now()
				if err := client.KnowledgeOutbox.Create().SetID(task.ID).SetAvailableAt(now).SetLeaseUntil(now).Exec(ctx); err != nil {
					return knowledgeError(err)
				}
			}
		}
		if err := commitSource(ctx, client, source, validate); err != nil {
			return err
		}
		if err := saveResource(ctx, client, resource, true); err != nil {
			return err
		}
		if err := saveTask(ctx, client, task); err != nil {
			return err
		}
		if err := client.AuditLog.Create().SetUserID(actor.UserID).SetUsername(actor.Username).
			SetAction("update_file_acl").SetResourceType("knowledge_gateway").SetResourceName(source.ID).
			SetDetail(resource.DatasetID + "/" + resource.ResourceID).Exec(ctx); err != nil {
			return knowledgeError(err)
		}
		result = knowledge.ConsoleFile(source, resource, true)
		return nil
	})
	return result, err
}
