package service

import (
	"context"

	aiv1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/knowledge/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/knowledge"
)

type KnowledgeRetrievalService struct {
	v1.UnimplementedKnowledgeRetrievalServiceServer
	live *LiveAI
}

func NewKnowledgeRetrievalService(live *LiveAI) *KnowledgeRetrievalService {
	return &KnowledgeRetrievalService{live: live}
}

func (s *KnowledgeRetrievalService) Search(ctx context.Context, request *v1.SearchRequest) (*v1.SearchReply, error) {
	return s.search(ctx, request, "dense")
}
func (s *KnowledgeRetrievalService) KeywordSearch(ctx context.Context, request *v1.SearchRequest) (*v1.SearchReply, error) {
	return s.search(ctx, request, "keyword")
}
func (s *KnowledgeRetrievalService) HybridSearch(ctx context.Context, request *v1.SearchRequest) (*v1.SearchReply, error) {
	return s.search(ctx, request, "hybrid")
}
func (s *KnowledgeRetrievalService) search(ctx context.Context, request *v1.SearchRequest, mode string) (*v1.SearchReply, error) {
	hits, err := s.live.Runtime(ctx).Retrieval.Search(ctx, knowledge.SearchRequest{Query: request.GetQuery(), Source: request.GetSourceId(),
		Datasets: request.GetDatasetIds(), TopK: int(request.GetTopK()), Mode: mode})
	if err != nil {
		return nil, err
	}
	reply := &v1.SearchReply{}
	for _, hit := range hits {
		reply.Hits = append(reply.Hits, toSearchHit(hit))
	}
	return reply, nil
}
func (s *KnowledgeRetrievalService) GetDocument(ctx context.Context, request *v1.ReadRequest) (*v1.SearchHit, error) {
	hit, err := s.live.Runtime(ctx).Retrieval.GetDocument(ctx, readRef(request))
	if err != nil {
		return nil, err
	}
	return toSearchHit(hit), nil
}
func (s *KnowledgeRetrievalService) GetChunk(ctx context.Context, request *v1.ReadRequest) (*v1.SearchHit, error) {
	hit, err := s.live.Runtime(ctx).Retrieval.GetChunk(ctx, readRef(request), request.GetChunkId())
	if err != nil {
		return nil, err
	}
	return toSearchHit(hit), nil
}
func (s *KnowledgeRetrievalService) GetCitation(ctx context.Context, request *v1.ReadRequest) (*v1.SearchHit, error) {
	hit, err := s.live.Runtime(ctx).Retrieval.GetCitation(ctx, readRef(request), request.GetChunkId())
	if err != nil {
		return nil, err
	}
	return toSearchHit(hit), nil
}
func (s *KnowledgeRetrievalService) ListDatasets(ctx context.Context, request *v1.ListDatasetsRequest) (*v1.ListDatasetsReply, error) {
	datasets, err := s.live.Runtime(ctx).Retrieval.ListDatasets(ctx, request.GetSourceId())
	if err != nil {
		return nil, err
	}
	return &v1.ListDatasetsReply{DatasetIds: datasets}, nil
}
func (s *KnowledgeRetrievalService) CheckPermission(ctx context.Context, request *aiv1.CheckPermissionRequest) (*aiv1.PermissionDecision, error) {
	if request.GetTarget() == nil {
		return nil, aiv1.ErrorInvalidPayload("authorization target is required")
	}
	decisions, err := s.live.Runtime(ctx).Retrieval.CheckPermissions(ctx, []authorization.Target{toAuthorizationTarget(request.GetTarget())})
	if err != nil {
		return nil, err
	}
	return fromDecision(decisions[0]), nil
}
func (s *KnowledgeRetrievalService) BatchCheckPermissions(ctx context.Context, request *aiv1.BatchCheckPermissionsRequest) (*aiv1.BatchCheckPermissionsReply, error) {
	targets := make([]authorization.Target, 0, len(request.GetTargets()))
	for _, target := range request.GetTargets() {
		targets = append(targets, toAuthorizationTarget(target))
	}
	decisions, err := s.live.Runtime(ctx).Retrieval.CheckPermissions(ctx, targets)
	if err != nil {
		return nil, err
	}
	reply := &aiv1.BatchCheckPermissionsReply{}
	for _, decision := range decisions {
		reply.Decisions = append(reply.Decisions, fromDecision(decision))
	}
	return reply, nil
}
func readRef(request *v1.ReadRequest) knowledge.Ref {
	return knowledge.Ref{SystemID: request.GetSourceId(), DatasetID: request.GetDatasetId(), ResourceID: request.GetResourceId()}
}
func toSearchHit(hit knowledge.Hit) *v1.SearchHit {
	return &v1.SearchHit{SourceId: hit.SystemID, DatasetId: hit.DatasetID, ResourceId: hit.ResourceID, ChunkId: hit.ChunkID,
		Title: hit.Title, Content: hit.Content, SourceUrl: hit.ResourceURL, Classification: hit.Classification, Score: hit.Score,
		ContentVersion: hit.ContentVersion, AclVersion: hit.ACLVersion, SecurityEpoch: hit.Epoch}
}

type KnowledgeIndexService struct {
	v1.UnimplementedKnowledgeIndexServiceServer
	live *LiveAI
}

func NewKnowledgeIndexService(live *LiveAI) *KnowledgeIndexService {
	return &KnowledgeIndexService{live: live}
}
func (s *KnowledgeIndexService) Reindex(ctx context.Context, request *v1.IndexRequest) (*v1.IndexStatus, error) {
	route, err := s.live.Runtime(ctx).Retrieval.Reindex(ctx, request.GetSourceId(), request.GetDatasetId(), request.GetRollback(), request.GetCancel())
	if err != nil {
		return nil, err
	}
	return toIndexStatus(route), nil
}
func (s *KnowledgeIndexService) ListIndexes(ctx context.Context, _ *v1.ListIndexesRequest) (*v1.ListIndexesReply, error) {
	routes, err := s.live.Runtime(ctx).Retrieval.Routes(ctx)
	if err != nil {
		return nil, err
	}
	reply := &v1.ListIndexesReply{}
	for _, route := range routes {
		reply.Indexes = append(reply.Indexes, toIndexStatus(route))
	}
	return reply, nil
}
func (s *KnowledgeIndexService) GetIndexStatus(ctx context.Context, request *v1.IndexRequest) (*v1.IndexStatus, error) {
	route, err := s.live.Runtime(ctx).Retrieval.Route(ctx, request.GetSourceId(), request.GetDatasetId())
	if err != nil {
		return nil, err
	}
	return toIndexStatus(route), nil
}
func toIndexStatus(route knowledge.Route) *v1.IndexStatus {
	return &v1.IndexStatus{SourceId: route.Scope.Source, DatasetId: route.Scope.Dataset,
		Active: toGeneration(route.Active), Building: toGeneration(route.Target), Previous: toGeneration(route.Previous)}
}
func toGeneration(index *knowledge.Index) *v1.IndexGeneration {
	if index == nil {
		return nil
	}
	return &v1.IndexGeneration{Generation: index.Generation, ProfileId: index.Profile.ID(), ModelId: index.Profile.ModelID,
		ModelVersion: index.Profile.ModelVersion, Dimensions: int32(index.Profile.Dimensions)}
}
