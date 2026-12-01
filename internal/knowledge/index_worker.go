package knowledge

import (
	"github.com/wuyuetianjian/kratos-template-for-all/internal/aiobservability"

	"context"
	"slices"
	"time"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/modelcenter"
)

func (r *Retrieval) Start(ctx context.Context) error {
	if r.vectors == nil {
		return nil
	}
	ctx, r.stop = context.WithCancel(ctx)
	r.done = make(chan struct{})
	go func() {
		defer close(r.done)
		ticker := time.NewTicker(r.interval)
		defer ticker.Stop()
		for ctx.Err() == nil {
			for _, scope := range r.scopes {
				err := r.reconcile(ctx, scope)
				if err != nil && ctx.Err() == nil && r.log != nil {
					r.log.Warn("knowledge indexing deferred", "reason", Reason(err))
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return nil
}

func (r *Retrieval) Stop(ctx context.Context) error {
	if r.stop == nil {
		return nil
	}
	r.stop()
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Retrieval) reconcile(ctx context.Context, scope Scope) (resultErr error) {
	ctx, finish := aiobservability.Start(ctx, "index_reconcile")
	defer func() { finish(aiobservability.Outcome(resultErr)) }()
	route, err := r.indexes.LoadRoute(ctx, scope)
	if err != nil {
		return err
	}
	if err := r.cleanupIndexJobs(ctx, route); err != nil && r.log != nil {
		r.log.Warn("knowledge index cleanup deferred", "reason", Reason(err))
	}
	if route.Revision == 0 {
		route.Target = &Index{Profile: r.profile, Generation: 1}
		route.LastGeneration = 1
		return r.indexes.SaveRoute(ctx, route)
	}
	var activeErr error
	if route.Active != nil {
		activeErr = r.indexScope(ctx, route, *route.Active)
	}

	if route.Target != nil {
		if err := r.indexScope(ctx, route, *route.Target); err != nil {
			return err
		}
		job, cancel := context.WithTimeout(ctx, r.timeout)
		defer cancel()
		return r.indexes.ActivateIndex(job, route, r.scopeLimit, r.gateway.auth.ValidateIngestionSource)
	}
	return activeErr
}

func (r *Retrieval) indexScope(ctx context.Context, route Route, index Index) error {
	scope := route.Scope
	resources, err := r.indexes.Resources(ctx, scope, r.scopeLimit)
	if err != nil {
		return err
	}
	collection := index.Name(scope)
	var firstError error
	for _, resource := range resources {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		job, cancel := context.WithTimeout(ctx, r.timeout)
		err := r.reconcileResource(job, route, index, collection, resource)
		cancel()
		if err != nil && firstError == nil {
			firstError = err
		}
	}
	return firstError
}

func (r *Retrieval) reconcileResource(ctx context.Context, route Route, index Index, collection string, resource Resource) error {
	scope := route.Scope
	for _, old := range resource.Obsolete {
		if err := r.cleanupPublication(ctx, resource, old); err != nil {
			return err
		}
	}
	previous, exists := resource.Publications[collection]
	if resource.Status == Deleted || resource.Status == Revoked {
		for _, pub := range resource.Publications {
			if err := r.cleanupPublication(ctx, resource, pub); err != nil {
				return err
			}
		}
		return nil
	}
	for _, pub := range resource.Publications {
		if pub.IndexGeneration < route.LastGeneration && !routeContains(route, pub.IndexName) {
			if err := r.cleanupPublication(ctx, resource, pub); err != nil {
				return err
			}
		}
	}
	if resource.Status != Ready {
		return nil
	}
	if previous.Current(resource) {
		if !AllowedDocument(scope, previous.Classification, previous.ModelPolicyID) {
			return r.cleanupPublication(ctx, resource, previous)
		}
		return nil
	}
	revision, err := r.indexes.Revision(ctx, resource.Ref, resource.RevisionID)
	if err != nil {
		return err
	}
	if !AllowedDocument(scope, revision.Document.Classification, revision.Document.ModelPolicyID) {
		if exists {
			return r.cleanupPublication(ctx, resource, previous)
		}
		return nil
	}
	task, err := r.gateway.repo.Task(ctx, resource.TaskID)
	if err != nil {
		return err
	}
	work := Work{Task: task, Resource: resource, Revision: revision}
	epoch, err := r.verifyIndexWork(ctx, work)
	if err != nil {
		return err
	}
	pub := Publication{ModelPolicyID: revision.Document.ModelPolicyID, IndexName: collection, IndexGeneration: index.Generation, ProfileID: index.Profile.ID(), RevisionID: resource.RevisionID, Generation: resource.Generation,
		ContentVersion: resource.ContentVersion, ACLVersion: resource.ACLVersion, ResourceEpoch: resource.SecurityEpoch, Classification: revision.Document.Classification}
	if err := r.vectors.EnsureIndex(ctx, scope, index); err != nil {
		return err
	}
	if current, err := r.verifyIndexWork(ctx, work); err != nil || current != epoch {
		return v1.ErrorVersionConflict("source policy changed before reading the object")
	}
	body, err := r.readOriginal(ctx, revision)
	if err != nil {
		return err
	}
	pub.Spans, err = splitDocument(body, index.Profile)
	if err != nil {
		return err
	}
	job, err := r.indexes.ClaimIndex(ctx, NewIndexJob(scope, resource.Ref, pub), time.Now(), r.jobLease(), r.gateway.attempts)
	if err != nil || job.Token == "" {
		return err
	}
	err = r.finishIndexWork(ctx, scope, index, work, job, body, epoch)
	if err != nil {
		persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.timeout)
		defer cancel()
		next := time.Now().Add(r.gateway.retryDelay * time.Duration(1<<min(job.Attempts-1, 8)))
		if failure := r.indexes.FailIndex(persist, job, next, Reason(err)); failure != nil {
			return failure
		}
	}
	return err
}

func (r *Retrieval) finishIndexWork(ctx context.Context, scope Scope, index Index, work Work, job IndexJob, body []byte, epoch int32) error {
	if err := r.writePoints(ctx, scope, index, work, job.Publication, body); err != nil {
		return err
	}
	finalEpoch, err := r.verifyIndexWork(ctx, work)
	if err != nil {
		return err
	}
	if finalEpoch != epoch {
		return v1.ErrorVersionConflict("source policy changed during indexing")
	}
	actor := work.Task.Actor
	actor.Epoch = epoch
	return r.indexes.PublishIndex(ctx, scope, index, work.Resource, job, actor, work.Revision.Uploader, r.gateway.auth.ValidateIngestionSource)
}

func (r *Retrieval) jobLease() time.Duration {
	return max(r.gateway.lease, r.timeout+5*time.Second)
}

func routeContains(route Route, collection string) bool {
	for _, index := range []*Index{route.Active, route.Target, route.Previous} {
		if index != nil && index.Name(route.Scope) == collection {
			return true
		}
	}
	return false
}

func (r *Retrieval) cleanupIndexJobs(ctx context.Context, route Route) error {
	jobs, err := r.indexes.ListIndexJobs(ctx, route.Scope, time.Now(), r.scopeLimit)
	if err != nil {
		return err
	}
	for _, job := range jobs {
		if job.Publication.IndexGeneration > route.LastGeneration {
			continue
		}
		current, err := r.indexes.Resource(ctx, job.Resource)
		if err != nil && !v1.IsResourceNotFound(err) {
			return err
		}
		if routeContains(route, job.Publication.IndexName) && job.Publication.Current(current) {
			continue
		}
		clean, cancel := context.WithTimeout(ctx, r.timeout)
		claimed, err := r.indexes.ClaimCleanup(clean, job, time.Now(), r.jobLease())
		if err == nil && claimed.Token != "" {
			err = r.vectors.Delete(clean, job.Publication.IndexName, PointIDs(job.Resource, job.Publication))
			if err == nil {
				err = r.indexes.DiscardIndex(clean, claimed)
			}
		}
		cancel()
		if err != nil {
			return err
		}
	}
	return nil
}

func AllowedDocument(scope Scope, classification, modelPolicyID string) bool {
	rank := authorization.ClassificationRank(classification)
	return rank > 0 && rank <= authorization.ClassificationRank(scope.MaxClass) && (modelPolicyID == "" || modelPolicyID == scope.ModelPolicyID)
}

func (r *Retrieval) readOriginal(ctx context.Context, revision Revision) ([]byte, error) {
	if revision.StorageID != r.gateway.store.ID() || revision.ObjectKey != "ready/"+revision.ID {
		return nil, unavailable()
	}
	body, err := r.gateway.store.Read(ctx, revision.ObjectKey, int64(r.gateway.inline))
	if err != nil || revision.Document.ContentHash != "sha256:"+DigestBody(body) {
		return nil, unavailable()
	}
	return body, nil
}

func (r *Retrieval) readChunk(ctx context.Context, revision Revision, span ChunkSpan) ([]byte, error) {
	if revision.StorageID != r.gateway.store.ID() || revision.ObjectKey != "ready/"+revision.ID ||
		span.Start < 0 || span.End <= span.Start || span.End > r.gateway.inline {
		return nil, unavailable()
	}
	body, err := r.gateway.store.ReadRange(ctx, revision.ObjectKey, int64(span.Start), int64(span.End))
	if err != nil || len(body) != span.End-span.Start || DigestBody(body) != span.Digest {
		return nil, unavailable()
	}
	return body, nil
}

func (r *Retrieval) verifyIndexWork(ctx context.Context, work Work) (int32, error) {
	resource, err := r.indexes.Resource(ctx, work.Resource.Ref)
	if err != nil || !SameResource(resource, work.Resource) || resource.Status != Ready {
		return 0, v1.ErrorVersionConflict("resource changed during indexing")
	}
	return r.gateway.workerAccess(ctx, work)
}

func SameResource(a, b Resource) bool {
	return a.Ref == b.Ref && a.Status == b.Status && a.Generation == b.Generation && a.EventVersion == b.EventVersion &&
		a.ContentVersion == b.ContentVersion && a.ACLVersion == b.ACLVersion && a.SecurityEpoch == b.SecurityEpoch &&
		a.RevisionID == b.RevisionID && a.TaskID == b.TaskID
}

func (r *Retrieval) writePoints(ctx context.Context, scope Scope, index Index, work Work, pub Publication, body []byte) error {
	resource := work.Resource
	ids := PointIDs(resource.Ref, pub)
	reuse := resource.Publications[pub.IndexName]
	var previousIDs []string
	if reuse.ProfileID == pub.ProfileID && reuse.RevisionID == pub.RevisionID && slices.Equal(reuse.Spans, pub.Spans) {
		previousIDs = PointIDs(resource.Ref, reuse)
	}
	for start := 0; start < len(ids); start += vectorBatch {
		end := min(start+vectorBatch, len(ids))
		if _, err := r.verifyIndexWork(ctx, work); err != nil {
			return err
		}
		vectors := make([]Vector, 0, end-start)
		if len(previousIDs) != 0 {
			points, err := r.vectors.Vectors(ctx, pub.IndexName, previousIDs[start:end])
			if err != nil {
				return err
			}
			byID := make(map[string]Vector, len(points))
			for _, point := range points {
				byID[point.ID] = point.Vector
			}
			for _, id := range previousIDs[start:end] {
				vectors = append(vectors, byID[id])
			}
		} else {
			inputs := make([]string, 0, end-start)
			for _, span := range pub.Spans[start:end] {
				inputs = append(inputs, string(body[span.Start:span.End]))
			}
			actor := biz.WithAuthContext(ctx, &biz.AuthContext{UserID: work.Task.Actor.AccountID, Username: "knowledge_index_worker", IsServiceAccount: true})
			dense, err := r.models.EmbedKnowledge(actor, index.Profile.ModelID, index.Profile.ModelVersion,
				modelcenter.Classification(pub.Classification), inputs, func(call context.Context) error {
					_, err := r.verifyIndexWork(call, work)
					return err
				})
			if err != nil {
				return err
			}
			if len(dense) != len(inputs) {
				return unavailable()
			}
			for i, embedding := range dense {
				vector := Vector{Dense: embedding}
				if terms := lexical(inputs[i]); len(terms.Indices) != 0 {
					vector.Sparse = &terms
				}
				vectors = append(vectors, vector)
			}
		}
		var points []Point
		for i, vector := range vectors {
			if !validDense(vector.Dense, index.Profile.Dimensions) || (vector.Sparse != nil && len(vector.Sparse.Indices) != len(vector.Sparse.Values)) {
				return unavailable()
			}
			points = append(points, Point{ID: ids[start+i], Vector: vector, Payload: map[string]any{
				"security_domain": scope.Key(), "source_system_id": scope.Source, "dataset_id": scope.Dataset,
				"resource_id": resource.ResourceID, "embedding_profile_id": pub.ProfileID, "classification": pub.Classification,
				"content_version": pub.ContentVersion, "acl_version": pub.ACLVersion, "resource_epoch": pub.ResourceEpoch,
				"index_generation": index.Generation, "candidate_active": true,
			}})
		}
		if err := r.vectors.Upsert(ctx, scope, index, points); err != nil {
			return err
		}
	}
	return nil
}

func (r *Retrieval) cleanupPublication(ctx context.Context, resource Resource, publication Publication) error {
	ids := PointIDs(resource.Ref, publication)
	if len(ids) > 0 {
		if err := r.vectors.Delete(ctx, publication.IndexName, ids); err != nil {
			return err
		}
	}
	return r.indexes.ForgetPublication(ctx, resource, publication)
}
