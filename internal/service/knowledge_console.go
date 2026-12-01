package service

import (
	"context"

	aiv1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/knowledge/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/knowledge"
)

func (s *KnowledgeService) ListInventory(ctx context.Context, req *v1.InventoryRequest) (*v1.InventoryReply, error) {
	page, err := s.live.Runtime(ctx).Knowledge.Inventory(ctx, knowledge.InventoryQuery{SystemID: req.GetSystemId(), DatasetID: req.GetDatasetId(),
		Section: req.GetSection(), Cursor: req.GetCursor()},
		v1.OperationKnowledgeGatewayServiceListInventory, v1.OperationKnowledgeGatewayServiceUpdateFileACL)
	if err != nil {
		return nil, err
	}
	reply := &v1.InventoryReply{NextCursor: page.NextCursor, SyncDetailsHidden: page.External && req.GetSection() == "sync"}
	for _, file := range page.Files {
		reply.Files = append(reply.Files, fileSummary(file))
	}
	for _, task := range page.Tasks {
		reply.Tasks = append(reply.Tasks, knowledgeTask(task))
	}
	for _, run := range page.SyncRuns {
		item := &v1.SyncState{Id: run.ID, Status: run.Status}
		if !page.External {
			item.Watermark, item.Page, item.SeenCount, item.RemovedCount = run.Watermark, run.Page, int32(len(run.Seen)), run.Removed
		}
		reply.SyncRuns = append(reply.SyncRuns, item)
	}
	return reply, nil
}

func (s *KnowledgeService) UpdateFileACL(ctx context.Context, req *v1.FileACLRequest) (*v1.FileSummary, error) {
	update := knowledge.FileACLUpdate{Ref: knowledge.Ref{SystemID: req.GetSystemId(), DatasetID: req.GetDatasetId(), ResourceID: req.GetResourceId()},
		Generation: req.GetGeneration(), ResourceEpoch: req.GetResourceEpoch(), SourceEpoch: req.GetSourceEpoch(), InheritParent: req.GetInheritParent()}
	for _, rule := range req.GetRules() {
		if len(rule.GetActions()) == 0 {
			return nil, aiv1.ErrorInvalidAcl("each ACL rule requires an action")
		}
		for _, action := range rule.GetActions() {
			update.Rules = append(update.Rules, authorization.Rule{SubjectType: rule.GetSubjectType(), SubjectID: rule.GetSubjectId(),
				Action: action, Effect: rule.GetEffect(), Inherit: rule.GetInherit()})
		}
	}
	file, err := s.live.Runtime(ctx).Knowledge.UpdateFileACL(ctx, update, v1.OperationKnowledgeGatewayServiceUpdateFileACL)
	if err != nil {
		return nil, err
	}
	return fileSummary(file), nil
}

func fileSummary(file knowledge.InventoryFile) *v1.FileSummary {
	status := file.Status
	if status == knowledge.Ready && file.PublishedRevisionID != "" && file.PublishedRevisionID == file.RevisionID {
		status = knowledge.Published
	}
	out := &v1.FileSummary{ResourceId: file.ResourceID, ResourceType: file.ResourceType, ParentId: file.ParentID, Status: status,
		Generation: file.Generation, ContentVersion: file.ContentVersion, AclVersion: file.ACLVersion,
		ResourceEpoch: file.SecurityEpoch, SourceEpoch: file.SourceEpoch, Editable: file.Editable, InheritParent: file.InheritParent}
	for _, rule := range file.Rules {
		out.Rules = append(out.Rules, &v1.ACLRule{SubjectType: rule.SubjectType, SubjectId: rule.SubjectID,
			Actions: []string{rule.Action}, Effect: rule.Effect, Inherit: rule.Inherit})
	}
	return out
}
