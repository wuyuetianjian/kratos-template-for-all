package service

import (
	"context"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/go-kratos/kratos/v3/transport"
	aiv1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/knowledge/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/knowledge"
)

type KnowledgeService struct {
	v1.UnimplementedKnowledgeGatewayServiceServer
	live *LiveAI
	auth *AuthorizationService
}

func NewKnowledgeService(live *LiveAI, auth *AuthorizationService) *KnowledgeService {
	return &KnowledgeService{live: live, auth: auth}
}

func (s *KnowledgeService) RequestBodyLimit() int64 {
	return s.live.Runtime(context.Background()).Knowledge.BodyLimit()
}

func (s *KnowledgeService) Ingest(ctx context.Context, req *v1.MutationRequest) (*v1.IngestReply, error) {
	task, err := mutateKnowledge(ctx, s.live.Runtime(ctx).Knowledge, knowledge.Ingest, req, true)
	if err != nil {
		return nil, err
	}
	return &v1.IngestReply{Code: task.Code, TraceId: task.TraceId, Data: task}, nil
}
func (s *KnowledgeService) ReplaceACL(ctx context.Context, req *v1.MutationRequest) (*v1.Task, error) {
	return mutateKnowledge(ctx, s.live.Runtime(ctx).Knowledge, knowledge.ReplaceACL, req, true)
}
func (s *KnowledgeService) Revoke(ctx context.Context, req *v1.MutationRequest) (*v1.Task, error) {
	return mutateKnowledge(ctx, s.live.Runtime(ctx).Knowledge, knowledge.Revoke, req, true)
}
func (s *KnowledgeService) DeleteResource(ctx context.Context, req *v1.MutationRequest) (*v1.Task, error) {
	return mutateKnowledge(ctx, s.live.Runtime(ctx).Knowledge, knowledge.Delete, req, true)
}
func (s *KnowledgeService) Move(ctx context.Context, req *v1.MutationRequest) (*v1.Task, error) {
	return mutateKnowledge(ctx, s.live.Runtime(ctx).Knowledge, knowledge.Move, req, true)
}
func (s *KnowledgeService) BatchIngest(ctx context.Context, req *v1.BatchRequest) (*v1.BatchReply, error) {
	return s.batch(ctx, knowledge.Ingest, req)
}
func (s *KnowledgeService) BatchReplaceACL(ctx context.Context, req *v1.BatchRequest) (*v1.BatchReply, error) {
	return s.batch(ctx, knowledge.ReplaceACL, req)
}

func mutateKnowledge(ctx context.Context, center *knowledge.Center, kind string, req *v1.MutationRequest, single bool) (*v1.Task, error) {
	mutation, err := toMutation(req)
	if err != nil {
		return nil, err
	}
	mutation.Kind = kind
	if tr, ok := transport.FromServerContext(ctx); ok && single {
		if key := strings.TrimSpace(tr.RequestHeader().Get("Idempotency-Key")); key != "" {
			if mutation.Key != "" && mutation.Key != key {
				return nil, aiv1.ErrorInvalidPayload("idempotency keys differ")
			}
			mutation.Key = key
		}
	}
	task, err := center.Mutate(ctx, mutation)
	if err != nil {
		return nil, err
	}
	return knowledgeTask(task), nil
}

func (s *KnowledgeService) batch(ctx context.Context, kind string, req *v1.BatchRequest) (*v1.BatchReply, error) {
	center := s.live.Runtime(ctx).Knowledge
	if err := center.ValidateBatch(ctx, len(req.GetItems())); err != nil {
		return nil, err
	}
	out := &v1.BatchReply{}
	for i, request := range req.GetItems() {
		task, err := mutateKnowledge(ctx, center, kind, request, false)
		item := &v1.BatchItem{ItemIndex: int32(i), Task: task, Code: task.GetCode(), TaskId: task.GetTaskId()}
		if err != nil {
			item.Code = errors.Reason(err)
			if item.Code == "" {
				item.Code = "AUTHORIZATION_UNAVAILABLE"
			}
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

func (s *KnowledgeService) GetTask(ctx context.Context, req *v1.TaskRequest) (*v1.Task, error) {
	return s.task(ctx, req, false)
}
func (s *KnowledgeService) RetryTask(ctx context.Context, req *v1.TaskRequest) (*v1.Task, error) {
	return s.task(ctx, req, true)
}
func (s *KnowledgeService) task(ctx context.Context, req *v1.TaskRequest, retry bool) (*v1.Task, error) {
	task, err := s.live.Runtime(ctx).Knowledge.Task(ctx, req.GetId(), retry)
	if err != nil {
		return nil, err
	}
	return knowledgeTask(task), nil
}

func knowledgeTask(task knowledge.Task) *v1.Task {
	code := "OK"
	if task.Kind == knowledge.Ingest {
		code = "INGESTION_ACCEPTED"
	}
	return &v1.Task{TaskId: task.ID, Code: code, Status: task.Status, ResourceId: task.Ref.ResourceID,
		Generation: task.Generation, ContentVersion: task.ContentVersion, AclVersion: task.ACLVersion,
		IndexVersion: task.IndexVersion, ErrorCode: task.ErrorCode, Attempts: task.Attempts, TraceId: task.TraceID}
}

func (s *KnowledgeService) SyncIdentities(ctx context.Context, req *v1.DirectoryRequest) (*v1.DirectoryResult, error) {
	return s.directory(ctx, req, false)
}
func (s *KnowledgeService) SyncGroups(ctx context.Context, req *v1.DirectoryRequest) (*v1.DirectoryResult, error) {
	return s.directory(ctx, req, true)
}
func (s *KnowledgeService) directory(ctx context.Context, req *v1.DirectoryRequest, groups bool) (*v1.DirectoryResult, error) {
	snapshot := knowledge.DirectoryRequest{SystemID: req.GetSystemId(), DatasetID: req.GetDatasetId(), Version: req.GetSnapshotVersion()}
	for _, item := range req.GetIdentities() {
		snapshot.Identities = append(snapshot.Identities, authorization.DirectoryIdentity{Subject: item.GetSubject(), Issuer: item.GetIssuer(), Active: item.GetActive()})
	}
	for _, item := range req.GetGroups() {
		snapshot.Groups = append(snapshot.Groups, authorization.DirectoryGroup{ID: item.GetId(), Subjects: item.GetSubjects(), Groups: item.GetGroups()})
	}
	epoch, err := s.live.Runtime(ctx).Knowledge.Directory(ctx, snapshot, groups)
	if err != nil {
		return nil, err
	}
	return &v1.DirectoryResult{SnapshotVersion: snapshot.Version, SecurityEpoch: epoch}, nil
}
func (s *KnowledgeService) StartSync(ctx context.Context, req *v1.SyncRequest) (*v1.SyncState, error) {
	return s.sync(ctx, "start", req)
}
func (s *KnowledgeService) CheckpointSync(ctx context.Context, req *v1.SyncRequest) (*v1.SyncState, error) {
	return s.sync(ctx, "checkpoint", req)
}
func (s *KnowledgeService) CompleteSync(ctx context.Context, req *v1.SyncRequest) (*v1.SyncState, error) {
	return s.sync(ctx, "complete", req)
}
func (s *KnowledgeService) GetSync(ctx context.Context, req *v1.SyncRequest) (*v1.SyncState, error) {
	return s.sync(ctx, "status", req)
}
func (s *KnowledgeService) sync(ctx context.Context, op string, req *v1.SyncRequest) (*v1.SyncState, error) {
	data := knowledge.SyncRequest{ID: req.GetId(), SystemID: req.GetSystemId(), DatasetID: req.GetDatasetId(),
		Mode: req.GetMode(), Watermark: req.GetWatermark(), Expected: req.GetExpectedCount(), Page: req.GetPage(),
		Cursor: req.GetCursor(), TaskIDs: req.GetTaskIds(), FinalPage: req.GetFinalPage()}
	state, err := s.live.Runtime(ctx).Knowledge.Sync(ctx, op, data)
	if err != nil {
		return nil, err
	}
	return &v1.SyncState{Id: state.ID, Status: state.Status, Watermark: state.Watermark, Page: state.Page,
		Cursor: state.Cursor, SeenCount: int32(len(state.Seen)), RemovedCount: state.Removed}, nil
}

func (s *KnowledgeService) CheckPermission(ctx context.Context, req *aiv1.CheckPermissionRequest) (*aiv1.PermissionDecision, error) {
	return s.auth.CheckPermission(ctx, req)
}
func (s *KnowledgeService) BatchCheckPermissions(ctx context.Context, req *aiv1.BatchCheckPermissionsRequest) (*aiv1.BatchCheckPermissionsReply, error) {
	return s.auth.BatchCheckPermissions(ctx, req)
}

func toMutation(req *v1.MutationRequest) (knowledge.Mutation, error) {
	if req == nil {
		return knowledge.Mutation{}, aiv1.ErrorInvalidPayload("knowledge mutation is required")
	}
	source := req.GetSource()
	m := knowledge.Mutation{
		RequestID: req.GetRequestId(), Key: req.GetIdempotencyKey(), EventVersion: req.GetEventVersion(),
		Source: knowledge.Ref{SystemID: source.GetSystemId(), DatasetID: source.GetDatasetId(),
			ResourceID: source.GetResourceId(), ResourceType: source.GetResourceType(), ParentID: source.GetParentId(),
			ResourceURL: source.GetResourceUrl()},
		Generation: req.GetGeneration(), Recreate: req.GetRecreate(), IncludeDescendants: req.GetIncludeDescendants(),
		NewParentID: req.NewParentId, SyncID: req.GetSyncId(), ReferenceVersion: req.GetReferenceVersion(),
	}
	if m.Generation == 0 && !m.Recreate {
		m.Generation = 1
	}
	if doc := req.GetDocument(); doc != nil {
		security, metadata := req.GetSecurity(), req.GetMetadata()
		m.Document = &knowledge.Document{Title: doc.GetTitle(), ContentType: doc.GetContentType(), Content: doc.GetContent(),
			Language: doc.GetLanguage(), ContentHash: doc.GetContentHash(), ContentVersion: doc.GetContentVersion(),
			Classification: security.GetClassification(), ModelPolicyID: security.GetModelPolicyId(), Tags: metadata.GetTags()}
		if updatedAt := metadata.GetSourceUpdatedAt(); updatedAt != nil {
			if err := updatedAt.CheckValid(); err != nil {
				return knowledge.Mutation{}, aiv1.ErrorInvalidPayload("invalid source_updated_at")
			}
			m.Document.SourceUpdatedAt = updatedAt.AsTime().Format(time.RFC3339Nano)
		}
	} else if req.GetSecurity() != nil || req.GetMetadata() != nil {
		return knowledge.Mutation{}, aiv1.ErrorInvalidPayload("security and metadata require a document")
	}
	if acl := req.GetPermission(); acl != nil {
		m.Permission = &knowledge.Permission{Mode: acl.GetMode(), ACLVersion: acl.GetAclVersion(),
			ReuseExisting: acl.GetReuseExisting(), InheritParent: acl.GetInheritParent()}
		for _, entry := range acl.GetEntries() {
			if len(entry.GetActions()) == 0 {
				return knowledge.Mutation{}, aiv1.ErrorInvalidAcl("ACL rule requires an action")
			}
			for _, action := range entry.GetActions() {
				m.Permission.Entries = append(m.Permission.Entries, authorization.Rule{
					SubjectType: entry.GetSubjectType(), SubjectID: entry.GetSubjectId(), Action: action,
					Effect: entry.GetEffect(), Inherit: entry.GetInherit(),
				})
			}
		}
	}
	return m, nil
}
