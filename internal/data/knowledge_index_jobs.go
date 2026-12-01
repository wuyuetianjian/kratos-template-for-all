package data

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/knowledgeindexjob"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/knowledge"
)

func (r *knowledgeRepo) ClaimIndex(ctx context.Context, job knowledge.IndexJob, now time.Time, lease time.Duration, maxAttempts int) (knowledge.IndexJob, error) {
	row, err := r.client.KnowledgeIndexJob.Get(ctx, job.ID)
	if ent.IsNotFound(err) {
		state, err := encodeState(job)
		if err != nil {
			return knowledge.IndexJob{}, err
		}
		job.Token, job.LeaseUntil, job.Attempts = uuid.NewString(), now.Add(lease), 1
		err = r.client.KnowledgeIndexJob.Create().SetID(job.ID).SetScope(job.Scope.Key()).SetState(state).
			SetAvailableAt(now).SetLeaseUntil(job.LeaseUntil).SetLeaseToken(job.Token).SetAttempts(job.Attempts).Exec(ctx)
		if ent.IsConstraintError(err) {
			return knowledge.IndexJob{}, nil
		}
		return job, knowledgeError(err)
	}
	if err != nil {
		return knowledge.IndexJob{}, knowledgeError(err)
	}
	if row.LeaseUntil.After(now) || row.AvailableAt.After(now) || int(row.Attempts) >= maxAttempts {
		return knowledge.IndexJob{}, nil
	}
	job.Token, job.LeaseUntil, job.Attempts = uuid.NewString(), now.Add(lease), row.Attempts+1
	n, err := r.client.KnowledgeIndexJob.Update().Where(knowledgeindexjob.IDEQ(job.ID), knowledgeindexjob.LeaseUntilLTE(now),
		knowledgeindexjob.AvailableAtLTE(now), knowledgeindexjob.AttemptsEQ(row.Attempts)).
		SetLeaseToken(job.Token).SetLeaseUntil(job.LeaseUntil).SetAttempts(job.Attempts).Save(ctx)
	if err != nil || n != 1 {
		return knowledge.IndexJob{}, knowledgeError(err)
	}
	return job, nil
}

func (r *knowledgeRepo) FailIndex(ctx context.Context, job knowledge.IndexJob, next time.Time, failure string) error {
	n, err := r.client.KnowledgeIndexJob.Update().Where(knowledgeindexjob.IDEQ(job.ID), knowledgeindexjob.LeaseTokenEQ(job.Token), knowledgeindexjob.LeaseUntilGT(time.Now())).
		SetFailure(failure).SetAvailableAt(next).SetLeaseUntil(time.Now()).SetLeaseToken("").Save(ctx)
	if err != nil {
		return knowledgeError(err)
	}
	if n != 1 {
		return changeConflict()
	}
	return nil
}

func (r *knowledgeRepo) ListIndexJobs(ctx context.Context, scope knowledge.Scope, now time.Time, limit int) ([]knowledge.IndexJob, error) {
	rows, err := r.client.KnowledgeIndexJob.Query().Where(knowledgeindexjob.ScopeEQ(scope.Key()), knowledgeindexjob.LeaseUntilLTE(now)).
		Limit(limit).All(ctx)
	if err != nil {
		return nil, knowledgeError(err)
	}
	jobs := make([]knowledge.IndexJob, 0, len(rows))
	for _, row := range rows {
		var job knowledge.IndexJob
		if err := decodeState(row.State, &job); err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, nil
}

func (r *knowledgeRepo) ClaimCleanup(ctx context.Context, job knowledge.IndexJob, now time.Time, lease time.Duration) (knowledge.IndexJob, error) {
	job.Token = uuid.NewString()
	n, err := r.client.KnowledgeIndexJob.Update().Where(knowledgeindexjob.IDEQ(job.ID), knowledgeindexjob.LeaseUntilLTE(now)).
		SetLeaseToken(job.Token).SetLeaseUntil(now.Add(lease)).Save(ctx)
	if err != nil || n != 1 {
		return knowledge.IndexJob{}, knowledgeError(err)
	}
	return job, nil
}

func (r *knowledgeRepo) DiscardIndex(ctx context.Context, job knowledge.IndexJob) error {
	return discardIndexJob(ctx, r.client, job)
}

func discardIndexJob(ctx context.Context, client *ent.Client, job knowledge.IndexJob) error {
	n, err := client.KnowledgeIndexJob.Delete().Where(knowledgeindexjob.IDEQ(job.ID), knowledgeindexjob.LeaseTokenEQ(job.Token),
		knowledgeindexjob.LeaseUntilGT(time.Now())).Exec(ctx)
	if err != nil {
		return knowledgeError(err)
	}
	if n != 1 {
		return changeConflict()
	}
	return nil
}
