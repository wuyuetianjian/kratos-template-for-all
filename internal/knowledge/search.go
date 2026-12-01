package knowledge

import (
	"github.com/wuyuetianjian/kratos-template-for-all/internal/aiobservability"

	"context"
	"math"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/modelcenter"
)

type SearchRequest struct {
	Query, Source, Mode string
	Datasets            []string
	TopK                int
}

type Hit struct {
	Ref
	ChunkID, Title, Content, Classification string
	Score                                   float64
	ContentVersion, ACLVersion, Epoch       int32
}

type RetrievalService interface {
	Search(context.Context, SearchRequest) ([]Hit, error)
	KeywordSearch(context.Context, SearchRequest) ([]Hit, error)
	HybridSearch(context.Context, SearchRequest) ([]Hit, error)
	CheckPermissions(context.Context, []authorization.Target) ([]authorization.Decision, error)
	GetDocument(context.Context, Ref) (Hit, error)
	GetChunk(context.Context, Ref, string) (Hit, error)
	GetCitation(context.Context, Ref, string) (Hit, error)
	ListDatasets(context.Context, string) ([]string, error)
}

var _ RetrievalService = (*Retrieval)(nil)

type publishedResource struct {
	resource Resource
	pub      Publication
	epoch    int32
	ordinal  int
	scope    Scope
	score    float64
}

func (r *Retrieval) KeywordSearch(ctx context.Context, request SearchRequest) ([]Hit, error) {
	request.Mode = "keyword"
	return r.Search(ctx, request)
}
func (r *Retrieval) HybridSearch(ctx context.Context, request SearchRequest) ([]Hit, error) {
	request.Mode = "hybrid"
	return r.Search(ctx, request)
}

func (r *Retrieval) Search(ctx context.Context, request SearchRequest) (_ []Hit, resultErr error) {
	ctx, finish := aiobservability.Start(ctx, "retrieval")
	defer func() { finish(aiobservability.Outcome(resultErr)) }()
	if err := r.check(ctx); err != nil {
		return nil, err
	}
	if request.Mode == "" {
		request.Mode = "dense"
	}
	request.Query = strings.TrimSpace(request.Query)
	if request.Query == "" || !utf8.ValidString(request.Query) || len(request.Query) > r.profile.ChunkChars*4 ||
		strings.ContainsRune(request.Query, 0) || (request.Mode != "dense" && request.Mode != "keyword" && request.Mode != "hybrid") ||
		request.TopK < 0 || request.TopK > r.results {
		return nil, invalid()
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	datasets, epoch, err := r.gateway.auth.DatasetScope(ctx, request.Source, request.Datasets)
	if err != nil || len(datasets) == 0 {
		return nil, err
	}
	var candidates []publishedResource
	for _, dataset := range datasets {
		scope, exists := r.Scope(request.Source, dataset)
		if !exists {
			continue
		}
		hits, err := r.searchScope(ctx, scope, epoch, request)
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, hits...)
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		left, right := ResourceKey(candidates[i].resource.Ref), ResourceKey(candidates[j].resource.Ref)
		if left != right {
			return left < right
		}
		return candidates[i].ordinal < candidates[j].ordinal
	})
	seen := make(map[string]bool)
	var distinct []publishedResource
	for _, candidate := range candidates {
		id := ResourceKey(candidate.resource.Ref)
		if !seen[id] {
			seen[id] = true
			distinct = append(distinct, candidate)
		}
		if len(distinct) == r.candidates {
			break
		}
	}
	num := request.TopK
	if num == 0 {
		num = r.results
	}
	if r.rerankID == "" {
		distinct = distinct[:min(len(distinct), num)]
	}
	hits := make([]Hit, 0, len(distinct))
	authorized := make([]publishedResource, 0, len(distinct))
	for _, candidate := range distinct {
		hit, err := r.readHit(ctx, candidate, "retrieve", true)
		if v1.IsResourceNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		hits = append(hits, hit)
		authorized = append(authorized, candidate)
	}
	if r.rerankID != "" && len(hits) > 0 {
		hits, authorized, err = r.rerank(ctx, request.Query, hits, authorized, num)
		if err != nil {
			return nil, err
		}
	}
	verified, err := r.verifyPublished(ctx, authorized, "retrieve")
	if err != nil {
		return nil, err
	}
	result := make([]Hit, 0, len(hits))
	for i, allowed := range verified {
		if allowed {
			result = append(result, hits[i])
		}
	}
	return result, nil
}

func queryClass(scope Scope) modelcenter.Classification {
	if authorization.ClassificationRank(scope.MaxClass) > authorization.ClassificationRank(string(modelcenter.Internal)) {
		return modelcenter.Classification(scope.MaxClass)
	}
	return modelcenter.Internal
}

func (r *Retrieval) searchScope(ctx context.Context, scope Scope, epoch int32, request SearchRequest) ([]publishedResource, error) {
	route, err := r.indexes.LoadRoute(ctx, scope)
	if err != nil || route.Active == nil {
		return nil, err
	}
	index := *route.Active
	rows, err := r.indexes.Resources(ctx, scope, r.scopeLimit)
	if err != nil {
		return nil, err
	}
	var resources []publishedResource
	for _, resource := range rows {
		pub := resource.Publications[index.Name(scope)]
		if pub.Current(resource) && resource.PublishedRevisionID == resource.RevisionID && AllowedDocument(scope, pub.Classification, pub.ModelPolicyID) {
			resources = append(resources, publishedResource{resource: resource, pub: pub, epoch: epoch, scope: scope})
		}
	}
	allowed, err := r.authorizePublished(ctx, resources, "retrieve")
	if err != nil {
		return nil, err
	}
	var ids []string
	byID := make(map[string]publishedResource)
	for i, candidate := range resources {
		if !allowed[i] {
			continue
		}
		for ordinal, id := range PointIDs(candidate.resource.Ref, candidate.pub) {
			candidate.ordinal = ordinal
			ids = append(ids, id)
			byID[id] = candidate
			if len(ids) > r.scopeLimit {
				return nil, v1.ErrorAuthorizationUnavailable("authorized point scope exceeds configured limit")
			}
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	var lists [][]Candidate
	if request.Mode != "keyword" {
		pinned := modelcenter.WithExpectedVersion(ctx, index.Profile.ModelID, index.Profile.ModelVersion)
		vectors, err := r.models.Embed(pinned, index.Profile.ModelID, queryClass(scope), []string{request.Query})
		if err != nil {
			return nil, err
		}
		if len(vectors) != 1 || !validDense(vectors[0], index.Profile.Dimensions) {
			return nil, unavailable()
		}
		hits, err := r.vectors.Search(ctx, scope, index, ids, "dense", vectors[0], r.candidates)
		if err != nil {
			return nil, err
		}
		lists = append(lists, hits)
	}
	if request.Mode != "dense" {
		query := lexical(request.Query)
		if len(query.Indices) > 0 {
			hits, err := r.vectors.Search(ctx, scope, index, ids, "lexical", query, r.candidates)
			if err != nil {
				return nil, err
			}
			lists = append(lists, hits)
		}
	}
	scores := make(map[string]float64)
	for _, list := range lists {
		seen := make(map[string]bool)
		for i, hit := range list {
			if _, ok := byID[hit.ID]; ok && !seen[hit.ID] && !math.IsNaN(hit.Score) && !math.IsInf(hit.Score, 0) {
				scores[hit.ID] += 1 / float64(r.rrf+i+1)
				seen[hit.ID] = true
			}
		}
	}
	hits := make([]publishedResource, 0, len(scores))
	for id, score := range scores {
		hit := byID[id]
		hit.score = score
		hits = append(hits, hit)
	}
	return hits, nil
}

func (r *Retrieval) authorizePublished(ctx context.Context, resources []publishedResource, action string) ([]bool, error) {
	allowed := make([]bool, len(resources))
	batch := r.gateway.auth.BatchLimit()
	for start := 0; start < len(resources); start += batch {
		end := min(start+batch, len(resources))
		targets := make([]authorization.Target, 0, end-start)
		for _, item := range resources[start:end] {
			targets = append(targets, authorization.Target{SourceID: item.scope.Source, DatasetID: item.scope.Dataset,
				ResourceID: item.resource.ResourceID, Action: action, ContentVersion: item.pub.ContentVersion, ACLVersion: item.pub.ACLVersion, Epoch: item.epoch})
		}
		decisions, err := r.gateway.auth.Batch(ctx, targets)
		if err != nil {
			return nil, err
		}
		if len(decisions) != len(targets) {
			return nil, unavailable()
		}
		for i, entry := range decisions {
			allowed[start+i] = entry.Allowed && entry.Epoch == resources[start+i].epoch
		}
	}
	return allowed, nil
}

func (r *Retrieval) verifyPublished(ctx context.Context, resources []publishedResource, action string) ([]bool, error) {
	allowed, err := r.authorizePublished(ctx, resources, action)
	if err != nil {
		return nil, err
	}
	for i, item := range resources {
		if !allowed[i] {
			continue
		}
		route, err := r.indexes.LoadRoute(ctx, item.scope)
		if err != nil {
			return nil, err
		}
		current, err := r.indexes.Resource(ctx, item.resource.Ref)
		if err != nil && !v1.IsResourceNotFound(err) {
			return nil, err
		}
		allowed[i] = err == nil && route.Active != nil && route.Active.Name(item.scope) == item.pub.IndexName &&
			SameResource(current, item.resource) && current.PublishedRevisionID == current.RevisionID &&
			current.Publications[item.pub.IndexName].Current(current)
		allowed[i] = allowed[i] && AllowedDocument(item.scope, item.pub.Classification, item.pub.ModelPolicyID)
	}
	return allowed, nil
}

func (r *Retrieval) readHit(ctx context.Context, item publishedResource, action string, includeBody bool) (Hit, error) {
	allowed, err := r.verifyPublished(ctx, []publishedResource{item}, action)
	if err != nil {
		return Hit{}, err
	}
	if !allowed[0] {
		return Hit{}, notFound()
	}
	revision, err := r.indexes.Revision(ctx, item.resource.Ref, item.pub.RevisionID)
	if err != nil {
		return Hit{}, err
	}
	hit := Hit{Ref: item.resource.Ref, Title: revision.Document.Title, Classification: item.pub.Classification, Score: item.score,
		ContentVersion: item.pub.ContentVersion, ACLVersion: item.pub.ACLVersion, Epoch: item.epoch}
	if item.ordinal >= 0 {
		hit.ChunkID = PointIDs(item.resource.Ref, item.pub)[item.ordinal]
	}
	if includeBody {
		var body []byte
		if item.ordinal < 0 {
			body, err = r.readOriginal(ctx, revision)
		} else {
			body, err = r.readChunk(ctx, revision, item.pub.Spans[item.ordinal])
		}
		if err != nil {
			return Hit{}, err
		}
		hit.Content = string(body)
	}

	return hit, nil
}

func (r *Retrieval) rerank(ctx context.Context, query string, hits []Hit, resources []publishedResource, count int) ([]Hit, []publishedResource, error) {
	allowed, err := r.verifyPublished(ctx, resources, "retrieve")
	if err != nil {
		return nil, nil, err
	}
	var documents []string
	var indices []int
	var outbound []publishedResource
	class := modelcenter.Internal
	for i, hit := range hits {
		if allowed[i] {
			documents = append(documents, hit.Content)
			indices = append(indices, i)
			outbound = append(outbound, resources[i])
			classification := resources[i].scope.MaxClass
			if authorization.ClassificationRank(classification) > authorization.ClassificationRank(string(class)) {
				class = modelcenter.Classification(classification)
			}
		}
	}
	if len(documents) == 0 {
		return nil, nil, nil
	}
	pinned := modelcenter.WithExpectedVersion(ctx, r.rerankID, r.rerankVersion)
	scores, err := r.models.RerankAuthorized(pinned, r.rerankID, class, query, documents, min(count, len(documents)), func(call context.Context) error {
		allowed, err := r.verifyPublished(call, outbound, "retrieve")
		if err != nil {
			return err
		}
		if slices.Contains(allowed, false) {
			return denied()
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	var sorted []Hit
	var selected []publishedResource
	for _, score := range scores {
		if score.Index < 0 || score.Index >= len(indices) {
			return nil, nil, unavailable()
		}
		index := indices[score.Index]
		hit := hits[index]
		hit.Score = score.Score
		sorted = append(sorted, hit)
		selected = append(selected, resources[index])
	}
	return sorted, selected, nil
}

func (r *Retrieval) GetDocument(ctx context.Context, ref Ref) (Hit, error) {
	return r.get(ctx, ref, "", "read", true)
}
func (r *Retrieval) GetChunk(ctx context.Context, ref Ref, chunk string) (Hit, error) {
	if chunk == "" {
		return Hit{}, invalid()
	}
	return r.get(ctx, ref, chunk, "retrieve", true)
}
func (r *Retrieval) GetCitation(ctx context.Context, ref Ref, chunk string) (Hit, error) {
	return r.get(ctx, ref, chunk, "retrieve", false)
}

func (r *Retrieval) get(ctx context.Context, ref Ref, chunk, action string, includeBody bool) (Hit, error) {
	if err := r.check(ctx); err != nil {
		return Hit{}, err
	}
	if !identifier(ref.ResourceID, 255) {
		return Hit{}, invalid()
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	scope, ok := r.Scope(ref.SystemID, ref.DatasetID)
	if !ok {
		return Hit{}, notFound()
	}
	var epoch int32
	if action == "retrieve" {
		datasets, verifiedEpoch, err := r.gateway.auth.DatasetScope(ctx, ref.SystemID, []string{ref.DatasetID})
		if err != nil {
			return Hit{}, err
		}
		if len(datasets) == 0 {
			return Hit{}, notFound()
		}
		epoch = verifiedEpoch
	} else {
		decision, err := r.gateway.auth.Check(ctx, authorization.Target{SourceID: ref.SystemID, DatasetID: ref.DatasetID, Action: action})
		if err != nil {
			return Hit{}, err
		}
		if !decision.Allowed {
			return Hit{}, notFound()
		}
		epoch = decision.Epoch
	}
	route, err := r.indexes.LoadRoute(ctx, scope)
	if err != nil {
		return Hit{}, err
	}
	if route.Active == nil {
		return Hit{}, notFound()
	}
	resource, err := r.indexes.Resource(ctx, ref)
	if err != nil {
		return Hit{}, err
	}
	pub := resource.Publications[route.Active.Name(scope)]
	if !pub.Current(resource) || !AllowedDocument(scope, pub.Classification, pub.ModelPolicyID) {
		return Hit{}, notFound()
	}
	item := publishedResource{scope: scope, resource: resource, pub: pub, epoch: epoch, ordinal: -1}
	if chunk != "" {
		item.ordinal = slices.Index(PointIDs(resource.Ref, pub), chunk)
		if item.ordinal < 0 {
			return Hit{}, notFound()
		}
	}
	hit, err := r.readHit(ctx, item, action, includeBody)
	if err != nil {
		return Hit{}, err
	}
	allowed, err := r.verifyPublished(ctx, []publishedResource{item}, action)
	if err != nil {
		return Hit{}, err
	}
	if !allowed[0] {
		return Hit{}, notFound()
	}
	return hit, nil
}

func (r *Retrieval) ListDatasets(ctx context.Context, source string) ([]string, error) {
	if err := r.check(ctx); err != nil {
		return nil, err
	}
	datasets, _, err := r.gateway.auth.DatasetScope(ctx, source, nil)
	return slices.DeleteFunc(datasets, func(dataset string) bool {
		_, ok := r.Scope(source, dataset)
		return !ok
	}), err
}

func (r *Retrieval) CheckPermissions(ctx context.Context, targets []authorization.Target) ([]authorization.Decision, error) {
	if err := r.check(ctx); err != nil {
		return nil, err
	}
	if len(targets) < 1 || len(targets) > r.gateway.auth.BatchLimit() {
		return nil, invalid()
	}
	results := make([]authorization.Decision, len(targets))
	var checked []authorization.Target
	var positions []int
	for i, target := range targets {
		if _, ok := r.Scope(target.SourceID, target.DatasetID); !ok ||
			(target.Action != "view" && target.Action != "read" && target.Action != "retrieve" && target.Action != "download") {
			continue
		}
		checked = append(checked, target)
		positions = append(positions, i)
	}
	if len(checked) == 0 {
		return results, nil
	}
	decisions, err := r.gateway.auth.Batch(ctx, checked)
	if err != nil {
		return nil, err
	}
	for i, decision := range decisions {
		results[positions[i]] = decision
	}
	return results, nil
}
