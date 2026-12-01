package data

import (
	"github.com/wuyuetianjian/kratos-template-for-all/internal/aiobservability"

	"context"
	"math"
	"time"

	"github.com/google/uuid"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/knowledgeoutbox"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/knowledge"
)

func (r *knowledgeRepo) Claim(ctx context.Context, now time.Time, ttl time.Duration) (knowledge.Lease, error) {
	query := r.client.KnowledgeOutbox.Query().Where(knowledgeoutbox.Done(false),
		knowledgeoutbox.AvailableAtLTE(now), knowledgeoutbox.LeaseUntilLTE(now))
	row, err := query.Order(knowledgeoutbox.ByAvailableAt(), knowledgeoutbox.ByID()).First(ctx)
	if ent.IsNotFound(err) {
		return knowledge.Lease{}, nil
	}
	if err != nil {
		return knowledge.Lease{}, knowledgeError(err)
	}
	token := uuid.NewString()
	if row.Attempts == math.MaxInt32 {
		return knowledge.Lease{}, changeConflict()
	}
	count, err := r.client.KnowledgeOutbox.Update().Where(knowledgeoutbox.IDEQ(row.ID), knowledgeoutbox.Done(false),
		knowledgeoutbox.AvailableAtLTE(now), knowledgeoutbox.LeaseUntilLTE(now), knowledgeoutbox.AttemptsEQ(row.Attempts)).
		SetLeaseToken(token).SetLeaseUntil(now.Add(ttl)).AddAttempts(1).Save(ctx)
	if err != nil {
		return knowledge.Lease{}, knowledgeError(err)
	}
	if count != 1 {
		return knowledge.Lease{}, nil
	}
	aiobservability.RecordQueueWait(ctx, now.Sub(row.AvailableAt))
	return knowledge.Lease{TaskID: row.ID, Token: token, Attempts: row.Attempts + 1}, nil
}

func (r *knowledgeRepo) Work(ctx context.Context, id string) (knowledge.Work, error) {
	task, err := r.Task(ctx, id)
	if err != nil {
		return knowledge.Work{}, err
	}
	resource, _, err := resourceRow(ctx, r.client, task.Ref)
	if err != nil {
		return knowledge.Work{}, err
	}
	work := knowledge.Work{Task: task, Resource: resource}
	if !knowledge.Current(task, resource) {
		return work, nil
	}
	row, err := r.client.KnowledgeRevision.Get(ctx, task.RevisionID)
	if err != nil {
		return knowledge.Work{}, knowledgeError(err)
	}
	if row.SourceID != task.Ref.SystemID || row.DatasetID != task.Ref.DatasetID {
		return knowledge.Work{}, changeConflict()
	}
	if err := decodeState(row.State, &work.Revision); err != nil {
		return knowledge.Work{}, err
	}
	if work.Revision.ID != task.RevisionID || work.Revision.Document.ContentVersion != task.ContentVersion {
		return knowledge.Work{}, changeConflict()
	}
	work.Revision.Body = row.Body
	return work, nil
}

func (r *knowledgeRepo) Finish(ctx context.Context, lease knowledge.Lease, work knowledge.Work, epoch int32, status, code, object, storageID string, next time.Time) error {
	return r.tx(ctx, func(client *ent.Client) error {
		if status == knowledge.Ready {
			if object == "" || storageID == "" {
				return changeConflict()
			}
			source, err := knowledgeFence(ctx, client, knowledge.Access{AccountID: work.Task.Actor.AccountID, Hash: work.Task.Actor.Hash, Epoch: epoch}, work.Task.Ref.SystemID)
			if err != nil {
				return err
			}
			if err := validateAncestors(ctx, client, source, work.Task.Ref); err != nil {
				return err
			}
		}
		now := time.Now()
		reschedule := status == knowledge.Pending
		update := client.KnowledgeOutbox.Update().Where(knowledgeoutbox.IDEQ(lease.TaskID),
			knowledgeoutbox.LeaseTokenEQ(lease.Token), knowledgeoutbox.LeaseUntilGT(now), knowledgeoutbox.Done(false)).
			SetLeaseToken("").SetLeaseUntil(now).SetDone(!reschedule)
		if reschedule {
			update.SetAvailableAt(next)
		}
		count, err := update.Save(ctx)
		if err != nil {
			return knowledgeError(err)
		}
		if count != 1 {
			return changeConflict()
		}
		task, exists, err := taskRow(ctx, client, lease.TaskID)
		if err != nil {
			return err
		}
		if !exists {
			return nil
		}
		resource, _, err := resourceRow(ctx, client, task.Ref)
		if err != nil {
			return err
		}
		current := knowledge.Current(task, resource)
		if !current && status == knowledge.Ready {
			return changeConflict()
		}
		if !current {
			status, code = knowledge.Cancelled, "STALE_REVISION"
			if reschedule {
				if err := client.KnowledgeOutbox.UpdateOneID(task.ID).SetDone(true).Exec(ctx); err != nil {
					return knowledgeError(err)
				}
			}
		}
		task.Status, task.ErrorCode, task.Attempts = status, code, lease.Attempts
		if err := saveTask(ctx, client, task); err != nil {
			return err
		}
		if current && (status == knowledge.Ready || status == knowledge.Failed || status == knowledge.Cancelled) {
			resource.Status = status
			if err := saveResource(ctx, client, resource, true); err != nil {
				return err
			}
		}
		if status != knowledge.Ready {
			return nil
		}
		revision := work.Revision
		revision.ObjectKey, revision.StorageID = object, storageID
		state, err := encodeState(revision)
		if err != nil {
			return err
		}
		return knowledgeError(client.KnowledgeRevision.UpdateOneID(revision.ID).SetState(state).ClearBody().Exec(ctx))
	})
}

func (r *knowledgeRepo) Retry(ctx context.Context, actor knowledge.Access, previous knowledge.Task) (knowledge.Task, error) {
	var result knowledge.Task
	err := r.tx(ctx, func(client *ent.Client) error {
		if _, err := knowledgeFence(ctx, client, actor, previous.Ref.SystemID); err != nil {
			return err
		}
		task, exists, err := taskRow(ctx, client, previous.ID)
		if err != nil {
			return err
		}
		if !exists || task.Actor.AccountID != actor.AccountID {
			return v1.ErrorResourceNotFound("task not found")
		}
		if task.Status != knowledge.Failed || task.RevisionID == "" {
			return changeConflict()
		}
		resource, _, err := resourceRow(ctx, client, task.Ref)
		if err != nil {
			return err
		}
		if resource.Status != knowledge.Failed {
			return changeConflict()
		}
		task.Status, resource.Status = knowledge.Pending, knowledge.Pending
		if !knowledge.Current(task, resource) {
			return changeConflict()
		}
		task.Actor = actor
		task.Attempts, task.ErrorCode = 0, ""
		now := time.Now()
		count, err := client.KnowledgeOutbox.Update().Where(knowledgeoutbox.IDEQ(task.ID), knowledgeoutbox.Done(true)).
			SetDone(false).SetAvailableAt(now).SetLeaseUntil(now).SetLeaseToken("").SetAttempts(0).Save(ctx)
		if err != nil {
			return knowledgeError(err)
		}
		if count != 1 {
			return changeConflict()
		}
		if err := saveResource(ctx, client, resource, true); err != nil {
			return err
		}
		if err := saveTask(ctx, client, task); err != nil {
			return err
		}
		result = task
		return knowledgeAudit(ctx, client, actor, task.Ref.SystemID, "retry", task.ID)
	})
	return result, err
}
