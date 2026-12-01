package knowledge

import (
	"github.com/wuyuetianjian/kratos-template-for-all/internal/aiobservability"

	"context"
	"time"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
)

func (c *Center) Start(ctx context.Context) error {
	if !c.enabled {
		return nil
	}
	c.worker, c.stopWorker = context.WithCancel(ctx)
	c.workerDone = make(chan struct{})
	go func() { defer close(c.workerDone); c.loop(c.worker) }()
	return nil
}
func (c *Center) Stop(ctx context.Context) error {
	if c.stopWorker == nil {
		return nil
	}
	c.stopWorker()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.workerDone:
		return nil
	}
}

func (c *Center) loop(ctx context.Context) {
	ticker := time.NewTicker(c.poll)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		c.processOne(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *Center) processOne(ctx context.Context) {
	jobCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	lease, err := c.repo.Claim(jobCtx, time.Now(), c.lease)
	if err != nil {
		aiobservability.Event(ctx, "ingestion_claim", aiobservability.Outcome(err))
		return
	}
	if lease.TaskID == "" {
		return
	}
	jobCtx, finish := aiobservability.Start(jobCtx, "ingestion_process")
	defer finish("finished")
	work, err := c.repo.Work(jobCtx, lease.TaskID)
	if err != nil {
		c.complete(jobCtx, lease, Work{}, 0, Failed, "WORK_STATE_UNAVAILABLE", "")
		return
	}
	if !Current(work.Task, work.Resource) {
		c.complete(jobCtx, lease, work, 0, Cancelled, "STALE_REVISION", "")
		return
	}
	if int(lease.Attempts) > c.attempts {
		c.complete(jobCtx, lease, work, 0, Failed, "RETRY_EXHAUSTED", "")
		return
	}
	epoch, err := c.workerAccess(jobCtx, work)
	if err != nil {
		c.handleWorkError(jobCtx, lease, work, err)
		return
	}
	object := work.Revision.ObjectKey
	if object != "" && work.Revision.StorageID != c.store.ID() {
		c.complete(jobCtx, lease, work, 0, Failed, "OBJECT_STORAGE_CHANGED", "")
		return
	}
	if object == "" {
		if work.Revision.Document.ContentHash != "sha256:"+DigestBody(work.Revision.Body) {
			c.complete(jobCtx, lease, work, 0, Failed, "CONTENT_DIGEST_MISMATCH", "")
			return
		}
		object, err = c.store.Put(jobCtx, work.Revision.ID, work.Revision.Body, work.Revision.Document.ContentType)
		if err != nil {
			c.complete(jobCtx, lease, work, 0, Failed, "OBJECT_STORAGE_UNAVAILABLE", "")
			return
		}
	}
	finalEpoch, err := c.workerAccess(jobCtx, work)
	if err != nil {
		c.handleWorkError(jobCtx, lease, work, err)
		return
	}
	if finalEpoch != epoch {
		c.complete(jobCtx, lease, work, 0, Failed, "SOURCE_POLICY_CHANGED", "")
		return
	}
	c.complete(jobCtx, lease, work, finalEpoch, Ready, "", object)
}

func (c *Center) handleWorkError(ctx context.Context, lease Lease, work Work, err error) {
	status, code := Failed, "AUTHORIZATION_UNAVAILABLE"
	if v1.IsSourceAccessDenied(err) || v1.IsUnauthenticated(err) {
		status, code = Cancelled, "SOURCE_ACCESS_DENIED"
	} else if v1.IsVersionConflict(err) {
		status, code = Cancelled, "STALE_REVISION"
	}
	c.complete(ctx, lease, work, 0, status, code, "")
}

func Current(task Task, resource Resource) bool {
	return task.Status == Pending && resource.Status == Pending && resource.TaskID == task.ID && resource.Generation == task.Generation &&
		resource.ContentVersion == task.ContentVersion && resource.ACLVersion == task.ACLVersion &&
		resource.SecurityEpoch == task.SecurityEpoch && resource.IndexVersion == task.IndexVersion &&
		resource.RevisionID == task.RevisionID
}

func (c *Center) workerAccess(ctx context.Context, work Work) (int32, error) {
	verify := func(access Access, actions []string) (Access, error) {
		return c.authorize(biz.WithAuthContext(ctx, &biz.AuthContext{
			UserID: access.AccountID, IsServiceAccount: true, CredentialHash: access.Hash,
		}), work.Task.Ref.SystemID, work.Task.Ref.DatasetID, actions)
	}
	uploader, err := verify(work.Revision.Uploader, []string{authorization.ActionIngest})
	if err != nil {
		return 0, err
	}
	actor, err := verify(work.Task.Actor, work.Task.Actions)
	if err != nil {
		return 0, err
	}
	if uploader.Epoch != actor.Epoch {
		return 0, unavailable()
	}
	return actor.Epoch, nil
}

func (c *Center) complete(ctx context.Context, lease Lease, work Work, epoch int32, status, code, object string) {
	finish, stop := context.WithTimeout(context.WithoutCancel(ctx), c.timeout)
	defer stop()
	var next time.Time
	if status == Failed && int(lease.Attempts) < c.attempts &&
		(code == "OBJECT_STORAGE_UNAVAILABLE" || code == "AUTHORIZATION_UNAVAILABLE" || code == "SOURCE_POLICY_CHANGED" || code == "WORK_STATE_UNAVAILABLE") {
		status = Pending
		next = time.Now().Add(c.retryDelay * time.Duration(1<<min(lease.Attempts-1, 8)))
	}
	err := c.repo.Finish(finish, lease, work, epoch, status, code, object, c.store.ID(), next)
	if v1.IsVersionConflict(err) && status == Ready {
		status = Pending
		if int(lease.Attempts) >= c.attempts {
			status = Failed
		}
		err = c.repo.Finish(finish, lease, work, 0, status, "SOURCE_POLICY_CHANGED", "", c.store.ID(), time.Now().Add(c.retryDelay))
	}
	if err == nil {
		aiobservability.Event(ctx, "ingestion_task", status)
		return
	}
	aiobservability.Event(ctx, "ingestion_finalize", aiobservability.Outcome(err))
	if c.log != nil {
		c.log.Warn("knowledge outbox finalization deferred")
	}
}
