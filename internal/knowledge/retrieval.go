package knowledge

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/aifoundation"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/conf"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/modelcenter"
)

const sparseEncoder = "unicode-hash-terms-v1"
const ManageIndexOperation = "ai.knowledge.index.manage"

type IndexRepository interface {
	LoadRoute(context.Context, Scope) (Route, error)
	SaveRoute(context.Context, Route) error
	Resources(context.Context, Scope, int) ([]Resource, error)
	Resource(context.Context, Ref) (Resource, error)
	Revision(context.Context, Ref, string) (Revision, error)
	ClaimIndex(context.Context, IndexJob, time.Time, time.Duration, int) (IndexJob, error)
	FailIndex(context.Context, IndexJob, time.Time, string) error
	ListIndexJobs(context.Context, Scope, time.Time, int) ([]IndexJob, error)
	ClaimCleanup(context.Context, IndexJob, time.Time, time.Duration) (IndexJob, error)
	DiscardIndex(context.Context, IndexJob) error
	PublishIndex(context.Context, Scope, Index, Resource, IndexJob, Access, Access, PolicyValidator) error
	ActivateIndex(context.Context, Route, int, PolicyValidator) error
	ForgetPublication(context.Context, Resource, Publication) error
}

type Retrieval struct {
	gateway                              *Center
	indexes                              IndexRepository
	models                               *modelcenter.Center
	vectors                              VectorStore
	scopes                               []Scope
	profile                              Profile
	rerankID                             string
	rerankVersion                        int32
	candidates, results, scopeLimit, rrf int
	timeout, interval                    time.Duration
	log                                  *slog.Logger
	stop                                 context.CancelFunc
	done                                 chan struct{}
}

func NewRetrieval(gateway *Center, indexes IndexRepository, models *modelcenter.Center, config *conf.AI, logger *slog.Logger) (*Retrieval, error) {
	r := &Retrieval{gateway: gateway, indexes: indexes, models: models, log: logger}
	cfg := config.GetRetrieval()
	if !config.GetEnabled() || !cfg.GetEnabled() {
		return r, nil
	}
	if !config.GetKnowledge().GetEnabled() || !config.GetAuthorization().GetEnabled() {
		return nil, errors.New("retrieval.enabled requires knowledge.enabled and authorization.enabled")
	}
	r.profile = Profile{ModelID: cfg.GetEmbeddingModelId(), ModelVersion: cfg.GetEmbeddingModelVersion(), Dimensions: int(cfg.GetDimensions()),
		ChunkChars: int(cfg.GetChunkChars()), OverlapChars: int(cfg.GetOverlapChars()), SparseEncoder: sparseEncoder, ChunkStrategy: "paragraph-runes-v1"}
	if !modelUUID(r.profile.ModelID) || r.profile.ModelVersion < 1 || r.profile.Dimensions < 1 || r.profile.Dimensions > 8192 {
		return nil, errors.New("embedding_model_id, embedding_model_version and dimensions are required")
	}
	if r.profile.ChunkChars < 64 || r.profile.ChunkChars > 8192 || r.profile.OverlapChars >= r.profile.ChunkChars/2 {
		return nil, errors.New("chunk_chars must be 64–8192 and overlap_chars must be less than half")
	}
	r.rerankID, r.rerankVersion = cfg.GetRerankModelId(), cfg.GetRerankModelVersion()
	if (r.rerankID != "" && (!modelUUID(r.rerankID) || r.rerankVersion < 1)) || (r.rerankID == "" && r.rerankVersion != 0) {
		return nil, errors.New("rerank_model_id and rerank_model_version must be configured together")
	}
	r.candidates, r.results, r.scopeLimit, r.rrf = int(cfg.GetCandidateLimit()), int(cfg.GetResultLimit()), int(cfg.GetScopeLimit()), int(cfg.GetRrfConstant())
	r.timeout, r.interval = cfg.GetRequestTimeout().AsDuration(), cfg.GetWorkerInterval().AsDuration()
	if r.results < 1 || r.candidates < r.results || r.candidates > 100 || r.scopeLimit < r.candidates || r.scopeLimit > 20000 ||
		r.rrf < 1 || r.rrf > 10000 || r.timeout <= 0 || r.timeout > time.Hour || r.interval <= 0 {
		return nil, errors.New("invalid retrieval limits or timeouts")
	}
	if len(cfg.GetScopes()) < 1 || len(cfg.GetScopes()) > 100 {
		return nil, errors.New("retrieval requires 1–100 allowed scopes")
	}
	for _, item := range cfg.GetScopes() {
		scope := Scope{Source: item.GetSourceId(), Dataset: item.GetDatasetId(), MaxClass: item.GetMaxClassification(), ModelPolicyID: item.GetModelPolicyId()}
		if !identifier(scope.Source, 128) || !identifier(scope.Dataset, 255) || authorization.ClassificationRank(scope.MaxClass) == 0 ||
			(scope.ModelPolicyID != "" && !identifier(scope.ModelPolicyID, 128)) ||
			slices.ContainsFunc(r.scopes, func(existing Scope) bool { return existing.Key() == scope.Key() }) {
			return nil, errors.New("scopes require unique source_id and dataset_id pairs and a valid max_classification")
		}
		r.scopes = append(r.scopes, scope)
	}
	var err error
	r.vectors, err = newQdrant(cfg)
	if err != nil {
		return nil, err
	}
	return r, nil
}

func modelUUID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id.String() == value
}

func (r *Retrieval) Scope(source, dataset string) (Scope, bool) {
	for _, scope := range r.scopes {
		if scope.Source == source && scope.Dataset == dataset {
			return scope, true
		}
	}
	return Scope{}, false
}

func (r *Retrieval) check(ctx context.Context) error {
	if r.vectors == nil {
		return unavailable()
	}
	user, err := aifoundation.PrincipalFromContext(ctx)
	if err != nil {
		return err
	}
	if user.Kind() != aifoundation.SubjectUser {
		return denied()
	}
	return r.gateway.gate.Check(ctx)
}

func (r *Retrieval) Route(ctx context.Context, source, dataset string) (Route, error) {
	scope, err := r.manageScope(ctx, source, dataset)
	if err != nil {
		return Route{}, err
	}
	return r.indexes.LoadRoute(ctx, scope)
}

func (r *Retrieval) Routes(ctx context.Context) ([]Route, error) {
	if err := r.check(ctx); err != nil {
		return nil, err
	}
	if !biz.HasOperation(ctx, ManageIndexOperation) {
		return nil, denied()
	}
	var result []Route
	for _, scope := range r.scopes {
		if _, err := r.manageScope(ctx, scope.Source, scope.Dataset); err != nil {
			if v1.IsSourceAccessDenied(err) {
				continue
			}
			return nil, err
		}
		route, err := r.indexes.LoadRoute(ctx, scope)
		if err != nil {
			return nil, err
		}
		result = append(result, route)
	}
	return result, nil
}

func (r *Retrieval) Reindex(ctx context.Context, source, dataset string, rollback, cancel bool) (Route, error) {
	scope, err := r.manageScope(ctx, source, dataset)
	if err != nil {
		return Route{}, err
	}
	route, err := r.indexes.LoadRoute(ctx, scope)
	if err != nil {
		return Route{}, err
	}
	if cancel {
		if rollback || route.Target == nil {
			return Route{}, invalid()
		}
		route.Target = nil
		if err := r.indexes.SaveRoute(ctx, route); err != nil {
			return Route{}, err
		}
		return route, nil
	}
	if route.Target != nil {
		return Route{}, v1.ErrorVersionConflict("an index build is already running")
	}
	profile := r.profile
	if rollback {
		if route.Previous == nil {
			return Route{}, notFound()
		}
		profile = route.Previous.Profile
	}
	if route.LastGeneration == 1<<31-1 {
		return Route{}, v1.ErrorVersionConflict("index generation exhausted")
	}
	generation := route.LastGeneration + 1
	route.LastGeneration = generation
	route.Target = &Index{Profile: profile, Generation: generation}
	if err := r.indexes.SaveRoute(ctx, route); err != nil {
		return Route{}, err
	}
	return route, nil
}

func (r *Retrieval) manageScope(ctx context.Context, source, dataset string) (Scope, error) {
	if err := r.check(ctx); err != nil {
		return Scope{}, err
	}
	if !biz.HasOperation(ctx, ManageIndexOperation) {
		return Scope{}, denied()
	}
	allowed, _, err := r.gateway.auth.DatasetScope(ctx, source, []string{dataset})
	if err != nil {
		return Scope{}, err
	}
	scope, ok := r.Scope(source, dataset)
	if !ok || len(allowed) == 0 {
		return Scope{}, denied()
	}
	return scope, nil
}
