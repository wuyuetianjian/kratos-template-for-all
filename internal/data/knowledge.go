package data

import (
	"context"
	"encoding/json"
	"math"
	"time"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/authorizationsource"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/knowledgeresource"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/serviceaccount"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/knowledge"
)

type knowledgeRepo struct{ client *ent.Client }

func NewKnowledgeRepo(data *Data) knowledge.Repository {
	return &knowledgeRepo{client: data.sensitiveEnt}
}

func (r *knowledgeRepo) Mutate(ctx context.Context, actor knowledge.Access, m knowledge.Mutation, validate knowledge.PolicyValidator, maxItems int) (knowledge.Task, error) {
	ref := m.Source
	id := knowledge.TaskKey(actor, m)
	digest := knowledge.MutationDigest(m)
	var task knowledge.Task
	err := r.tx(ctx, func(client *ent.Client) error {
		prior, ok, err := taskRow(ctx, client, id)
		if err != nil {
			return err
		}
		if ok {
			if prior.Digest != digest {
				return v1.ErrorIdempotencyConflict("idempotency key already used")
			}
			task = prior
			return nil
		}
		source, err := knowledgeFence(ctx, client, actor, ref.SystemID)
		if err != nil {
			return err
		}
		var sync knowledge.SyncState
		if m.SyncID != "" {
			sync, err = syncRow(ctx, client, m.SyncID)
			if err != nil {
				return err
			}
			if sync.Owner != actor.AccountID || sync.Status != "open" || sync.FinalPage || sync.SystemID != ref.SystemID ||
				sync.DatasetID != ref.DatasetID || m.EventVersion > sync.Watermark {
				return v1.ErrorVersionConflict("event falls outside the active sync")
			}
		}
		previous, exists, err := resourceRow(ctx, client, ref)
		if err != nil {
			return err
		}
		receipt := m.SyncID != "" && exists && m.EventVersion == previous.EventVersion && matchesSnapshot(previous, m)
		resource := previous
		if !receipt {
			var revision *knowledge.Revision
			resource, revision, err = knowledge.Apply(&source, previous, exists, m, id, actor)
			if err != nil {
				return err
			}
			if m.Kind != knowledge.Revoke && m.Kind != knowledge.Delete {
				if err := validateAncestors(ctx, client, source, resource.Ref); err != nil {
					return err
				}
			}
			if m.IncludeDescendants && (m.Kind == knowledge.Revoke || m.Kind == knowledge.Delete) {
				if err := blockDescendants(ctx, client, &source, resource, m.EventVersion, maxItems); err != nil {
					return err
				}
			}
			if err := commitSource(ctx, client, source, validate); err != nil {
				return err
			}
			if err := saveResource(ctx, client, resource, exists); err != nil {
				return err
			}
			if exists && previous.Status == knowledge.WaitingACL {
				waiting, found, err := taskRow(ctx, client, previous.TaskID)
				if err != nil {
					return err
				}
				if found && waiting.Status == knowledge.WaitingACL {
					waiting.Status, waiting.ErrorCode = knowledge.Cancelled, "SUPERSEDED_BY_NEW_EVENT"
					if err := saveTask(ctx, client, waiting); err != nil {
						return err
					}
				}
			}
			if revision != nil {
				state, err := encodeState(revision)
				if err != nil {
					return err
				}
				if err := client.KnowledgeRevision.Create().SetID(revision.ID).SetSourceID(ref.SystemID).
					SetDatasetID(ref.DatasetID).SetState(state).SetBody(revision.Body).Exec(ctx); err != nil {
					return knowledgeError(err)
				}
			}
		}
		task = knowledge.Task{ID: id, Kind: m.Kind, Digest: digest, TraceID: m.TraceID, Ref: resource.Ref, Actor: actor, SyncID: m.SyncID,
			EventVersion: m.EventVersion, Generation: resource.Generation, ContentVersion: resource.ContentVersion, ACLVersion: resource.ACLVersion,
			IndexVersion: resource.IndexVersion, SecurityEpoch: resource.SecurityEpoch, RevisionID: resource.RevisionID, Actions: knowledge.Actions(m),
			Status: knowledge.Completed}
		if !receipt && (resource.Status == knowledge.Pending || resource.Status == knowledge.WaitingACL) {
			task.Status = resource.Status
		}
		state, err := encodeState(task)
		if err != nil {
			return err
		}
		if err := client.KnowledgeTask.Create().SetID(id).SetSourceID(ref.SystemID).SetDatasetID(ref.DatasetID).SetState(state).Exec(ctx); err != nil {
			return knowledgeError(err)
		}
		if task.Status == knowledge.Pending && task.RevisionID != "" {
			now := time.Now()
			if err := client.KnowledgeOutbox.Create().SetID(id).SetAvailableAt(now).SetLeaseUntil(now).Exec(ctx); err != nil {
				return knowledgeError(err)
			}
		}
		return knowledgeAudit(ctx, client, actor, ref.SystemID, m.Kind, task.ID)
	})
	if err != nil && v1.IsVersionConflict(err) {
		// A concurrent identical request may have committed before this transaction obtained the source fence.
		if existing, ok, lookupErr := taskRow(ctx, r.client, id); lookupErr == nil && ok {
			if existing.Digest == digest {
				return existing, nil
			}
			return knowledge.Task{}, v1.ErrorIdempotencyConflict("idempotency key already used")
		}
	}
	return task, err
}

func matchesSnapshot(resource knowledge.Resource, m knowledge.Mutation) bool {
	if m.Kind != knowledge.Ingest || m.Document == nil || m.Permission == nil || !m.Permission.ReuseExisting ||
		m.Generation != resource.Generation || m.Permission.ACLVersion != resource.ACLVersion || m.Source.ResourceType != resource.ResourceType ||
		(m.Source.ParentID != "" && m.Source.ParentID != resource.ParentID) || resource.Status == knowledge.Deleted || resource.Status == knowledge.Revoked {
		return false
	}
	doc := *m.Document
	doc.Content = ""
	return resource.ContentDigest == knowledge.Digest(doc)
}

func knowledgeFence(ctx context.Context, client *ent.Client, actor knowledge.Access, id string) (authorization.Source, error) {
	if err := activeKnowledgeAccount(ctx, client, actor); err != nil {
		return authorization.Source{}, err
	}
	return sourceFence(ctx, client, id, actor.Epoch)
}

func activeKnowledgeAccount(ctx context.Context, client *ent.Client, actor knowledge.Access) error {
	account, err := client.ServiceAccount.Query().Where(serviceaccount.IDEQ(int(actor.AccountID)),
		serviceaccount.Disabled(false), serviceaccount.TokenHashEQ(actor.Hash)).Only(ctx)
	if err != nil || (account.ExpiresAt != nil && !account.ExpiresAt.After(time.Now())) {
		return v1.ErrorSourceAccessDenied("source account unavailable")
	}
	return nil
}

func sourceFence(ctx context.Context, client *ent.Client, id string, epoch int32) (authorization.Source, error) {
	if epoch <= 0 || epoch == math.MaxInt32 {
		return authorization.Source{}, changeConflict()
	}
	count, err := client.AuthorizationSource.Update().Where(authorizationsource.IDEQ(id), authorizationsource.EpochEQ(epoch)).AddEpoch(1).Save(ctx)
	if err != nil {
		return authorization.Source{}, knowledgeError(err)
	}
	if count != 1 {
		return authorization.Source{}, changeConflict()
	}
	row, err := client.AuthorizationSource.Get(ctx, id)
	if err != nil {
		return authorization.Source{}, knowledgeError(err)
	}
	var source authorization.Source
	if err := decodeState(row.Policy, &source); err != nil {
		return authorization.Source{}, err
	}
	if !source.Enabled || source.Ingestion == nil {
		return authorization.Source{}, v1.ErrorSourceAccessDenied("source ingestion is unavailable")
	}
	source.Epoch = row.Epoch
	return source, nil
}

func commitSource(ctx context.Context, client *ent.Client, source authorization.Source, validate knowledge.PolicyValidator) error {
	if err := validate(source); err != nil {
		return err
	}
	state, err := encodeState(source)
	if err != nil {
		return err
	}
	return knowledgeError(client.AuthorizationSource.UpdateOneID(source.ID).SetPolicy(state).Exec(ctx))
}

func validateAncestors(ctx context.Context, client *ent.Client, source authorization.Source, ref knowledge.Ref) error {
	seen := map[string]bool{ref.ResourceID: true}
	for parent := ref.ParentID; parent != ""; {
		if len(seen) >= 128 || seen[parent] {
			return v1.ErrorInvalidSourcePolicy("invalid resource ancestry")
		}
		seen[parent] = true
		parentRef := ref
		parentRef.ResourceID = parent
		item, exists, err := resourceRow(ctx, client, parentRef)
		if err != nil {
			return err
		}
		if exists {
			if item.Status == knowledge.Deleted || item.Status == knowledge.Revoked {
				return v1.ErrorSourceAccessDenied("parent is unavailable")
			}
			parent = item.ParentID
			continue
		}
		found := false
		for _, candidate := range source.Resources {
			if candidate.DatasetID == ref.DatasetID && candidate.ID == parent && candidate.Active {
				found = true
				parent = candidate.ParentID
				break
			}
		}
		if !found {
			return v1.ErrorInvalidSourcePolicy("parent must belong to the authorized dataset")
		}
	}
	return nil
}

func blockDescendants(ctx context.Context, client *ent.Client, source *authorization.Source, root knowledge.Resource, watermark int64, max int) error {
	rows, err := client.KnowledgeResource.Query().Where(knowledgeresource.SourceID(root.SystemID), knowledgeresource.DatasetID(root.DatasetID)).Limit(max + 1).All(ctx)
	if err != nil {
		return knowledgeError(err)
	}
	if len(rows) > max {
		return v1.ErrorInvalidSourcePolicy("subtree exceeds configured reconciliation limit")
	}
	children := make(map[string][]knowledge.Resource)
	for _, row := range rows {
		var item knowledge.Resource
		if err := decodeState(row.State, &item); err != nil {
			return err
		}
		children[item.ParentID] = append(children[item.ParentID], item)
	}
	queue := []string{root.ResourceID}
	seen := map[string]bool{root.ResourceID: true}
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		for _, item := range children[parent] {
			if seen[item.ResourceID] {
				continue
			}
			seen[item.ResourceID] = true
			queue = append(queue, item.ResourceID)
			if item.EventVersion >= watermark || item.Status == knowledge.Deleted {
				continue
			}
			if err := blockKnowledgeRow(ctx, client, source, item, root.Status, watermark); err != nil {
				return err
			}
		}
	}
	return nil
}

func blockKnowledgeRow(ctx context.Context, client *ent.Client, source *authorization.Source, item knowledge.Resource, status string, watermark int64) error {
	if item.SecurityEpoch == math.MaxInt32 {
		return changeConflict()
	}
	item.SecurityEpoch++
	item.EventVersion = watermark
	item.Status = status
	item.PublishedRevisionID = ""
	if status == knowledge.Deleted {
		item.RevisionID = ""
	}
	for index, row := range source.Resources {
		if row.ID == item.ResourceID && row.DatasetID == item.DatasetID {
			source.Resources[index].Active = false
		}
	}
	return saveResource(ctx, client, item, true)
}

func resourceRow(ctx context.Context, client *ent.Client, ref knowledge.Ref) (knowledge.Resource, bool, error) {
	row, err := client.KnowledgeResource.Get(ctx, knowledge.ResourceKey(ref))
	if ent.IsNotFound(err) {
		return knowledge.Resource{}, false, nil
	}
	if err != nil {
		return knowledge.Resource{}, false, knowledgeError(err)
	}
	var value knowledge.Resource
	if err := decodeState(row.State, &value); err != nil {
		return knowledge.Resource{}, false, err
	}
	if value.SystemID != ref.SystemID || value.DatasetID != ref.DatasetID || value.ResourceID != ref.ResourceID {
		return knowledge.Resource{}, false, knowledgeError(nil)
	}
	return value, true, nil
}

func saveResource(ctx context.Context, client *ent.Client, item knowledge.Resource, exists bool) error {
	state, err := encodeState(item)
	if err != nil {
		return err
	}
	id := knowledge.ResourceKey(item.Ref)
	if exists {
		return knowledgeError(client.KnowledgeResource.UpdateOneID(id).SetState(state).Exec(ctx))
	}
	return knowledgeError(client.KnowledgeResource.Create().SetID(id).SetSourceID(item.SystemID).SetDatasetID(item.DatasetID).SetState(state).Exec(ctx))
}

func (r *knowledgeRepo) Task(ctx context.Context, id string) (knowledge.Task, error) {
	task, ok, err := taskRow(ctx, r.client, id)
	if err != nil {
		return knowledge.Task{}, err
	}
	if !ok {
		return knowledge.Task{}, v1.ErrorResourceNotFound("task not found")
	}
	return task, nil
}

func taskRow(ctx context.Context, client *ent.Client, id string) (knowledge.Task, bool, error) {
	row, err := client.KnowledgeTask.Get(ctx, id)
	if ent.IsNotFound(err) {
		return knowledge.Task{}, false, nil
	}
	if err != nil {
		return knowledge.Task{}, false, knowledgeError(err)
	}
	var task knowledge.Task
	if err := decodeState(row.State, &task); err != nil {
		return knowledge.Task{}, false, err
	}
	return task, true, nil
}

func saveTask(ctx context.Context, client *ent.Client, task knowledge.Task) error {
	state, err := encodeState(task)
	if err != nil {
		return err
	}
	return knowledgeError(client.KnowledgeTask.UpdateOneID(task.ID).SetState(state).Exec(ctx))
}

func (r *knowledgeRepo) tx(ctx context.Context, run func(*ent.Client) error) error {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return knowledgeError(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := run(tx.Client()); err != nil {
		return err
	}
	return knowledgeError(tx.Commit())
}

func encodeState(value any) ([]byte, error) {
	state, err := json.Marshal(value)
	if err != nil {
		return nil, knowledgeError(err)
	}
	return state, nil
}
func decodeState(raw []byte, value any) error {
	if err := json.Unmarshal(raw, value); err != nil {
		return knowledgeError(err)
	}
	return nil
}
func knowledgeError(err error) error {
	if err == nil {
		return nil
	}
	if ent.IsNotFound(err) {
		return v1.ErrorResourceNotFound("knowledge record not found")
	}
	if ent.IsConstraintError(err) {
		return changeConflict()
	}
	return v1.ErrorAuthorizationUnavailable("knowledge storage unavailable")
}
func changeConflict() error { return v1.ErrorVersionConflict("knowledge state changed") }
func knowledgeAudit(ctx context.Context, client *ent.Client, actor knowledge.Access, source, action, id string) error {
	return knowledgeError(client.AuditLog.Create().SetUserID(actor.AccountID).SetUsername("service_account").
		SetAction(action).SetResourceType("knowledge_gateway").SetResourceName(source).SetDetail(id).Exec(ctx))
}
