package data

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/wuyuetianjian/kratos-template-for-all/internal/agent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/connector"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent"
	entmodule "github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/module"
	entorganizationunit "github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/organizationunit"
	entpermission "github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/permission"
	entrole "github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/role"
	entuser "github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/user"
	entuserrolescope "github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/userrolescope"
	entusersession "github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/usersession"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/knowledge"

	"entgo.io/ent/dialect/sql"
	"github.com/go-kratos/kratos/v3/errors"
	aiv1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	knowledgev1 "github.com/wuyuetianjian/kratos-template-for-all/api/knowledge/v1"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/temperate/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/departmentgrant"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/predicate"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/modelcenter"
)

type authRepo struct {
	data *Data
}

const rootOrganizationCode = "root"

func (r *authRepo) BootstrapOrganization(ctx context.Context) (*biz.OrganizationUnit, error) {
	module, err := r.ensureModule(ctx, "organizations", "Organization structure", true)
	if err != nil {
		return nil, err
	}
	for _, action := range []struct {
		name        string
		operation   string
		description string
	}{
		{biz.PermissionActionRead, "/temperate.v1.TemperateService/ListOrganization*", "Read organization structure"},
		{biz.PermissionActionWrite, "/temperate.v1.TemperateService/*Organization*", "Manage organization structure"},
		{biz.PermissionActionGrant, "/temperate.v1.TemperateService/*RoleScope*", "Grant organization-scoped roles"},
	} {
		if _, err := r.ensurePermission(ctx, module, action.name, action.operation, action.description, true); err != nil {
			return nil, err
		}
	}
	grantModule, err := r.ensureModule(ctx, "department_grants", "Department role grants", true)
	if err != nil {
		return nil, err
	}
	for _, op := range []struct{ action, operation, description string }{
		{biz.PermissionActionRead, v1.OperationTemperateServiceListDepartmentGrants, "View department role grants"},
		{biz.PermissionActionGrant, v1.OperationTemperateServiceSetDepartmentGrant, "Set department role grants"},
		{"revoke", v1.OperationTemperateServiceDeleteDepartmentGrant, "Revoke department role grants"},
	} {
		if _, err := r.ensurePermission(ctx, grantModule, op.action, op.operation, op.description, true); err != nil {
			return nil, err
		}
	}
	root, err := r.ensureRootOrganization(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := r.data.WriteEnt.User.Update().
		Where(entuser.OrganizationUnitIDIsNil()).
		SetOrganizationUnitID(root.ID).
		Save(ctx); err != nil {
		return nil, err
	}
	return toBizOrganizationUnit(root), nil
}

func NewAuthRepo(data *Data) biz.AuthRepo {
	return &authRepo{data: data}
}

func (r *authRepo) ensureModelPermissions(ctx context.Context) error {
	module, err := r.ensureModule(ctx, "ai_models", "AI model center", true)
	if err != nil {
		return err
	}
	for _, permission := range []struct{ action, operation, description string }{
		{"list", aiv1.OperationModelCenterServiceListModels, "List models"},
		{"get", aiv1.OperationModelCenterServiceGetModel, "View a model"},
		{"create", aiv1.OperationModelCenterServiceCreateModel, "Create a model"},
		{"update", aiv1.OperationModelCenterServiceUpdateModel, "Edit or enable a model"},
		{"delete", aiv1.OperationModelCenterServiceDeleteModel, "Delete a model"},
		{"rotate_key", aiv1.OperationModelCenterServiceRotateModelKey, "Rotate model credentials"},
		{"approve", aiv1.OperationModelCenterServiceSetModelApproval, "Approve or revoke model data classes"},
		{"set_default", aiv1.OperationModelCenterServiceSetDefaultModel, "Set a default model"},
		{"check", aiv1.OperationModelCenterServiceCheckModel, "Check model capabilities"},
		{"use", modelcenter.UseOperation, "Use approved models"},
	} {
		if _, err := r.ensurePermission(ctx, module, permission.action, permission.operation, permission.description, true); err != nil {
			return err
		}
	}
	return nil
}

func (r *authRepo) ensureConversationPermissions(ctx context.Context) error {
	module, err := r.ensureModule(ctx, "ai_conversations", "AI assistant conversations", true)
	if err != nil {
		return err
	}
	for _, permission := range []struct{ action, operation, description string }{
		{"status", aiv1.OperationAgentConversationServiceGetChatStatus, "View assistant availability"},
		{"models", aiv1.OperationAgentConversationServiceListChatModels, "List assistant models"},
		{"list", aiv1.OperationAgentConversationServiceListConversations, "List own conversations"},
		{"get", aiv1.OperationAgentConversationServiceGetConversation, "View own conversation"},
		{"create", aiv1.OperationAgentConversationServiceCreateConversation, "Create a conversation"},
		{"archive", aiv1.OperationAgentConversationServiceDeleteConversation, "Archive own conversation"},
		{"history", aiv1.OperationAgentConversationServiceListMessages, "Read own conversation history"},
		{"chat", aiv1.OperationAgentConversationServiceChat, "Start a conversation run"},
		{"run", aiv1.OperationAgentConversationServiceGetRun, "Read own run status"},
		{"cancel", aiv1.OperationAgentConversationServiceCancelRun, "Cancel own run"},
	} {
		if _, err := r.ensurePermission(ctx, module, permission.action, permission.operation, permission.description, true); err != nil {
			return err
		}
	}
	return nil
}

func (r *authRepo) ensureAuthorizationPermissions(ctx context.Context) error {
	module, err := r.ensureModule(ctx, "ai_authorization", "AI authorization center", true)
	if err != nil {
		return err
	}
	for _, permission := range []struct{ action, operation, description string }{
		{"check", aiv1.OperationAuthorizationServiceCheckPermission, "Check own authorization"},
		{"batch", aiv1.OperationAuthorizationServiceBatchCheckPermissions, "Check own authorization in batch"},
		{"scope", aiv1.OperationAuthorizationServiceGetDatasetScope, "View own dataset scope"},
		{"list_policies", aiv1.OperationAuthorizationServiceListSourcePolicies, "List source policies"},
		{"read_policy", aiv1.OperationAuthorizationServiceGetSourcePolicy, "Read source policy"},
		{"write_policy", aiv1.OperationAuthorizationServicePutSourcePolicy, "Write source policy"},
		{"submit_identity", aiv1.OperationAuthorizationServiceSubmitIdentity, "Submit evidence for external identity"},
		{"read_identity", aiv1.OperationAuthorizationServiceGetIdentity, "Inspect external identity evidence"},
		{"review_identity", aiv1.OperationAuthorizationServiceReviewIdentity, "Review or revoke external identity"},
		{"knowledge_read", string(authorization.ReadKnowledge), "Read authorized knowledge"},
		{"knowledge_ingest", string(authorization.Ingest), "Ingest within authorized source scope"},
		{"acl_publish", string(authorization.PublishACL), "Publish ACL within authorized source scope"},
		{"run_agent", string(authorization.RunAgent), "Use an authorized agent run"},
		{"execute_tool", authorization.ToolOperation, "Execute authorized agent tools"},
	} {
		if _, err := r.ensurePermission(ctx, module, permission.action, permission.operation, permission.description, true); err != nil {
			return err
		}
	}
	return nil
}

func (r *authRepo) ensureAISettingsPermissions(ctx context.Context) error {
	module, err := r.ensureModule(ctx, "ai_runtime_settings", "AI runtime settings", true)
	if err != nil {
		return err
	}
	if _, err := r.ensurePermission(ctx, module, "read", aiv1.OperationAIRuntimeSettingsServiceGetAIRuntimeSettings, "Read AI runtime settings", true); err != nil {
		return err
	}
	_, err = r.ensurePermission(ctx, module, "write", aiv1.OperationAIRuntimeSettingsServiceUpdateAIRuntimeSettings, "Update AI runtime settings", true)
	return err
}

func (r *authRepo) ensureKnowledgePermissions(ctx context.Context) error {
	module, err := r.ensureModule(ctx, "ai_knowledge_gateway", "AI knowledge gateway", true)
	if err != nil {
		return err
	}
	for _, permission := range []struct{ action, operation, description string }{
		{"inventory", knowledgev1.OperationKnowledgeGatewayServiceListInventory, "List metadata within authorized datasets"},
		{"inventory_scope", authorization.ManageKnowledgeOperation, "Access knowledge console within authorized datasets"},
		{"file_acl", knowledgev1.OperationKnowledgeGatewayServiceUpdateFileACL, "Manage local file ACLs within authorized datasets"},
		{"ingest", knowledgev1.OperationKnowledgeGatewayServiceIngest, "Ingest"},
		{"batch_ingest", knowledgev1.OperationKnowledgeGatewayServiceBatchIngest, "Batch ingest"},
		{"replace_acl", knowledgev1.OperationKnowledgeGatewayServiceReplaceACL, "Replace acl"},
		{"batch_replace_acl", knowledgev1.OperationKnowledgeGatewayServiceBatchReplaceACL, "Batch replace acl"},
		{"revoke", knowledgev1.OperationKnowledgeGatewayServiceRevoke, "Revoke"},
		{"delete_resource", knowledgev1.OperationKnowledgeGatewayServiceDeleteResource, "Delete resource"},
		{"move", knowledgev1.OperationKnowledgeGatewayServiceMove, "Move"},
		{"retry_task", knowledgev1.OperationKnowledgeGatewayServiceRetryTask, "Retry task"},
		{"get_task", knowledgev1.OperationKnowledgeGatewayServiceGetTask, "Get task"},
		{"sync_identities", knowledgev1.OperationKnowledgeGatewayServiceSyncIdentities, "Sync identities"},
		{"sync_groups", knowledgev1.OperationKnowledgeGatewayServiceSyncGroups, "Sync groups"},
		{"start_sync", knowledgev1.OperationKnowledgeGatewayServiceStartSync, "Start sync"},
		{"checkpoint_sync", knowledgev1.OperationKnowledgeGatewayServiceCheckpointSync, "Checkpoint sync"},
		{"complete_sync", knowledgev1.OperationKnowledgeGatewayServiceCompleteSync, "Complete sync"},
		{"get_sync", knowledgev1.OperationKnowledgeGatewayServiceGetSync, "Get sync"},
		{"check_permission", knowledgev1.OperationKnowledgeGatewayServiceCheckPermission, "Check permission"},
		{"batch_check_permissions", knowledgev1.OperationKnowledgeGatewayServiceBatchCheckPermissions, "Batch check permissions"},
		{"scope_delete", authorization.IngestionOperation(authorization.ActionDelete), "Authorize delete within a source and dataset"},
		{"scope_move", authorization.IngestionOperation(authorization.ActionMove), "Authorize move within a source and dataset"},
		{"scope_revoke", authorization.IngestionOperation(authorization.ActionRevoke), "Authorize revoke within a source and dataset"},
		{"scope_identity_sync", authorization.IngestionOperation(authorization.ActionIdentitySync), "Authorize identity sync within a source and dataset"},
		{"scope_group_sync", authorization.IngestionOperation(authorization.ActionGroupSync), "Authorize group sync within a source and dataset"},
		{"scope_task_read", authorization.IngestionOperation(authorization.ActionTaskRead), "Authorize task read within a source and dataset"},
		{"scope_sync", authorization.IngestionOperation(authorization.ActionSync), "Authorize sync within a source and dataset"},
		{"index_manage", knowledge.ManageIndexOperation, "Manage indexes within authorized datasets"},
		{"reindex", knowledgev1.OperationKnowledgeIndexServiceReindex, "Request or cancel a dataset index build"},
		{"list_indexes", knowledgev1.OperationKnowledgeIndexServiceListIndexes, "List authorized indexes"},
		{"get_index_status", knowledgev1.OperationKnowledgeIndexServiceGetIndexStatus, "Read authorized index status"},
		{"search", knowledgev1.KnowledgeRetrievalService_Search_FullMethodName, "Use authorized knowledge retrieval"},
		{"keyword_search", knowledgev1.KnowledgeRetrievalService_KeywordSearch_FullMethodName, "Use authorized knowledge retrieval"},
		{"hybrid_search", knowledgev1.KnowledgeRetrievalService_HybridSearch_FullMethodName, "Use authorized knowledge retrieval"},
		{"get_document", knowledgev1.KnowledgeRetrievalService_GetDocument_FullMethodName, "Use authorized knowledge retrieval"},
		{"get_chunk", knowledgev1.KnowledgeRetrievalService_GetChunk_FullMethodName, "Use authorized knowledge retrieval"},
		{"get_citation", knowledgev1.KnowledgeRetrievalService_GetCitation_FullMethodName, "Use authorized knowledge retrieval"},
		{"list_datasets", knowledgev1.KnowledgeRetrievalService_ListDatasets_FullMethodName, "Use authorized knowledge retrieval"},
		{"retrieval_check", knowledgev1.KnowledgeRetrievalService_CheckPermission_FullMethodName, "Use authorized knowledge retrieval"},
		{"retrieval_batch_check", knowledgev1.KnowledgeRetrievalService_BatchCheckPermissions_FullMethodName, "Use authorized knowledge retrieval"},
	} {
		if _, err := r.ensurePermission(ctx, module, permission.action, permission.operation, permission.description, true); err != nil {
			return err
		}
	}
	return nil
}

func (r *authRepo) ensureAgentPermissions(ctx context.Context) error {
	module, err := r.ensureModule(ctx, "ai_agents", "Agent runtime", true)
	if err != nil {
		return err
	}
	for _, entry := range []struct{ action, operation, description string }{
		{"manage", agent.ManageAgentOperation, "Manage Agent profiles"},
		{"approve", agent.ApproveOperation, "Approve owned Agent tool executions"},
		{"list_agents", aiv1.OperationAgentRegistryServiceListAgents, "List agents"},
		{"list_available", aiv1.OperationAgentRegistryServiceListAvailableAgents, "List available"},
		{"get_agent", aiv1.OperationAgentRegistryServiceGetAgent, "Get agent"},
		{"create_agent", aiv1.OperationAgentRegistryServiceCreateAgent, "Create agent"},
		{"update_agent", aiv1.OperationAgentRegistryServiceUpdateAgent, "Update agent"},
		{"delete_agent", aiv1.OperationAgentRegistryServiceDeleteAgent, "Delete agent"},
		{"list_tools", aiv1.OperationAgentRegistryServiceListTools, "List tools"},
		{"list_registered_tools", aiv1.OperationAgentRegistryServiceListRegisteredTools, "List registered tools"},
		{"get_approval", aiv1.OperationAgentRegistryServiceGetRunApproval, "Get approval"},
		{"approve_run", aiv1.OperationAgentRegistryServiceApproveRun, "Approve run"},
		{"resume_run", aiv1.OperationAgentRegistryServiceResumeRun, "Resume run"},
		{"list_executions", aiv1.OperationAgentRegistryServiceListToolExecutions, "List executions"},
		{"get_usage", aiv1.OperationAgentRegistryServiceGetAgentUsage, "Read own Agent usage"},
	} {
		if _, err := r.ensurePermission(ctx, module, entry.action, entry.operation, entry.description, true); err != nil {
			return err
		}
	}
	return nil
}

func (r *authRepo) ensureConnectorPermissions(ctx context.Context) error {
	module, err := r.ensureModule(ctx, "ai_connectors", "External source connectors", true)
	if err != nil {
		return err
	}
	for _, item := range []struct{ action, operation, description string }{
		{"manage", connector.ManageOperation, "Manage external source connectors"},
		{"list", aiv1.OperationConnectorServiceListConnectors, "List connector synchronization status"},
		{"sync", aiv1.OperationConnectorServiceTriggerConnectorSync, "Request an incremental connector pull"},
	} {
		if _, err := r.ensurePermission(ctx, module, item.action, item.operation, item.description, true); err != nil {
			return err
		}
	}
	return nil
}

func (r *authRepo) BootstrapAdmin(ctx context.Context, passwordHash string) (*biz.User, error) {
	if err := r.ensureConnectorPermissions(ctx); err != nil {
		return nil, err
	}
	if err := r.ensureAgentPermissions(ctx); err != nil {
		return nil, err
	}
	if err := r.ensureAISettingsPermissions(ctx); err != nil {
		return nil, err
	}
	if err := r.ensureKnowledgePermissions(ctx); err != nil {
		return nil, err
	}
	if err := r.ensureAuthorizationPermissions(ctx); err != nil {
		return nil, err
	}
	if err := r.ensureConversationPermissions(ctx); err != nil {
		return nil, err
	}
	if err := r.ensureModelPermissions(ctx); err != nil {
		return nil, err
	}
	module, err := r.ensureModule(ctx, "system", "System permissions", true)
	if err != nil {
		return nil, err
	}
	permission, err := r.ensurePermission(ctx, module, "*", "", "Full system access", true)
	if err != nil {
		return nil, err
	}
	for _, action := range []struct {
		name        string
		description string
	}{
		{biz.PermissionActionRead, "Read module"},
		{biz.PermissionActionWrite, "Write module"},
		{biz.PermissionActionGrant, "Grant module permissions"},
	} {
		if _, err := r.ensurePermission(ctx, module, action.name, "", action.description, true); err != nil {
			return nil, err
		}
	}
	role, err := r.ensureRole(ctx, "Admin", "System administrator", true)
	if err != nil {
		return nil, err
	}
	if _, err := role.QueryPermissions().Where(entpermission.ID(permission.ID)).Only(ctx); ent.IsNotFound(err) {
		if err := role.Update().AddPermissionIDs(permission.ID).Exec(ctx); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}

	u, err := r.data.WriteEnt.User.Query().
		Where(entuser.Username("admin")).
		WithRoles(withRoleEdges).
		WithOrganizationUnit().
		Only(ctx)
	if ent.IsNotFound(err) {
		root, rootErr := r.ensureRootOrganization(ctx)
		if rootErr != nil {
			return nil, rootErr
		}
		u, err = r.data.WriteEnt.User.Create().
			SetUsername("admin").
			SetDisplayName("System Administrator").
			SetPasswordHash(passwordHash).
			SetSystem(true).
			SetInitialPasswordUsed(false).
			SetAuthSources([]string{"local"}).
			SetOrganizationUnitID(root.ID).
			AddRoleIDs(role.ID).
			Save(ctx)
		if err != nil {
			return nil, err
		}
		return r.findUserByID(ctx, r.data.WriteEnt, int64(u.ID))
	}
	if err != nil {
		return nil, err
	}
	if !u.InitialPasswordUsed {
		u, err = u.Update().SetPasswordHash(passwordHash).Save(ctx)
		if err != nil {
			return nil, err
		}
	}
	if _, err := u.QueryRoles().Where(entrole.ID(role.ID)).Only(ctx); ent.IsNotFound(err) {
		if err := u.Update().AddRoleIDs(role.ID).Exec(ctx); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	return r.findUserByID(ctx, r.data.WriteEnt, int64(u.ID))
}

func (r *authRepo) FindUserByUsername(ctx context.Context, username string) (*biz.User, error) {
	u, err := r.data.ReadEnt.User.Query().
		Where(entuser.Username(username)).
		WithRoles(withRoleEdges).
		WithManager().
		WithOrganizationUnit(func(query *ent.OrganizationUnitQuery) {
			query.WithLeaderUser()
		}).
		WithRoleScopes(withUserRoleScopeEdges).
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, errors.NotFound(bizReasonNotFound, "user not found")
	}
	if err != nil {
		return nil, err
	}
	return toBizUser(u), nil
}

func (r *authRepo) AdminInitialPasswordUsed(ctx context.Context) (bool, error) {
	u, err := r.data.ReadEnt.User.Query().
		Where(entuser.Username("admin")).
		Only(ctx)
	if ent.IsNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return u.InitialPasswordUsed, nil
}

func (r *authRepo) FindUserByID(ctx context.Context, id int64) (*biz.User, error) {
	return r.findUserByID(ctx, r.data.ReadEnt, id)
}

func (r *authRepo) FindUserWithinOrganizations(ctx context.Context, id int64, organizationIDs []int64) (*biz.User, error) {
	return r.findUserByID(ctx, r.data.WriteEnt, id, entuser.OrganizationUnitIDIn(intIDs(organizationIDs)...))
}

func (r *authRepo) findUserByID(ctx context.Context, client *ent.Client, id int64, filters ...predicate.User) (*biz.User, error) {
	u, err := client.User.Query().
		Where(entuser.ID(int(id))).Where(filters...).
		WithRoles(withRoleEdges).
		WithManager().
		WithOrganizationUnit(func(query *ent.OrganizationUnitQuery) {
			query.WithLeaderUser()
		}).
		WithRoleScopes(withUserRoleScopeEdges).
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, errors.NotFound(bizReasonNotFound, "user not found")
	}
	if err != nil {
		return nil, err
	}
	user := toBizUser(u)
	r.populateEffectiveLeader(ctx, user)
	return user, nil
}

func (r *authRepo) MarkInitialPasswordUsed(ctx context.Context, userID int64) error {
	return r.data.WriteEnt.User.UpdateOneID(int(userID)).SetInitialPasswordUsed(true).Exec(ctx)
}

func (r *authRepo) ChangePassword(ctx context.Context, userID int64, passwordHash string) error {
	return r.data.WriteEnt.User.UpdateOneID(int(userID)).
		SetPasswordHash(passwordHash).
		SetInitialPasswordUsed(true).
		Exec(ctx)
}

func (r *authRepo) ResetUserPassword(ctx context.Context, userID int64, passwordHash string) error {
	err := r.data.WriteEnt.User.UpdateOneID(int(userID)).
		SetPasswordHash(passwordHash).
		SetInitialPasswordUsed(true).
		Exec(ctx)
	if ent.IsNotFound(err) {
		return errors.NotFound(bizReasonNotFound, "user not found")
	}
	return err
}

func (r *authRepo) SetTOTPSecret(ctx context.Context, userID int64, secret string) error {
	return r.data.WriteEnt.User.UpdateOneID(int(userID)).
		SetTotpSecret(secret).
		SetTotpEnabled(false).
		Exec(ctx)
}

func (r *authRepo) EnableTOTP(ctx context.Context, userID int64) error {
	return r.data.WriteEnt.User.UpdateOneID(int(userID)).SetTotpEnabled(true).Exec(ctx)
}

func (r *authRepo) DisableTOTP(ctx context.Context, userID int64) error {
	return r.data.WriteEnt.User.UpdateOneID(int(userID)).
		SetTotpEnabled(false).
		ClearTotpSecret().
		Exec(ctx)
}

func (r *authRepo) EffectivePermissions(ctx context.Context, userID int64) ([]biz.Permission, []biz.Role, error) {
	roles, err := r.data.ReadEnt.User.Query().
		Where(entuser.ID(int(userID))).
		QueryRoles().
		WithPermissions(withPermissionEdges).
		WithParents(withRoleEdges).
		All(ctx)
	if err != nil {
		return nil, nil, err
	}
	visitedRoles := map[int]struct{}{}
	permissionMap := map[int]biz.Permission{}
	resultRoles := make([]biz.Role, 0, len(roles))
	for _, role := range roles {
		if err := r.collectRolePermissions(ctx, role, visitedRoles, permissionMap, &resultRoles); err != nil {
			return nil, nil, err
		}
	}
	scopeRoles, err := r.data.ReadEnt.UserRoleScope.Query().
		Where(entuserrolescope.UserID(int(userID))).
		QueryRole().
		WithPermissions(withPermissionEdges).
		WithParents(withRoleEdges).
		All(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, role := range scopeRoles {
		if err := r.collectRolePermissions(ctx, role, visitedRoles, permissionMap, &resultRoles); err != nil {
			return nil, nil, err
		}
	}
	permissions := make([]biz.Permission, 0, len(permissionMap))
	for _, permission := range permissionMap {
		permissions = append(permissions, permission)
	}
	return permissions, resultRoles, nil
}

func (r *authRepo) DeleteUserAuthSource(ctx context.Context, userID int64, source string) (*biz.User, error) {
	u, err := r.data.ReadEnt.User.Get(ctx, int(userID))
	if ent.IsNotFound(err) {
		return nil, errors.NotFound(bizReasonNotFound, "user not found")
	}
	if err != nil {
		return nil, err
	}
	sources := u.AuthSources
	if len(sources) == 0 && u.Source != "" {
		sources = []string{u.Source}
	}
	idx := -1
	for i, s := range sources {
		if s == source {
			idx = i
			break
		}
	}
	if idx == -1 {
		return nil, errors.NotFound(bizReasonNotFound, "auth source not found")
	}
	if len(sources) == 1 {
		return nil, errors.BadRequest(bizReasonSystemProtected, "cannot remove the last auth source")
	}
	newSources := append(sources[:idx], sources[idx+1:]...)
	if err := r.data.WriteEnt.User.UpdateOneID(int(userID)).SetAuthSources(newSources).Exec(ctx); err != nil {
		return nil, err
	}
	return r.findUserByID(ctx, r.data.ReadEnt, userID)
}

func (r *authRepo) UpsertLDAPUser(ctx context.Context, username, displayName string) (*biz.User, error) {
	return r.UpsertExternalUser(ctx, username, displayName, "", "ldap")
}

func (r *authRepo) UpsertExternalUser(ctx context.Context, username, displayName, email, source string) (*biz.User, error) {
	existing, err := r.data.ReadEnt.User.Query().
		Where(entuser.Username(username)).
		WithRoles(withRoleEdges).
		WithOrganizationUnit().
		Only(ctx)
	if err == nil {
		update := r.data.WriteEnt.User.UpdateOneID(existing.ID)
		if displayName != "" && displayName != existing.DisplayName {
			update.SetDisplayName(displayName)
		}
		if email != "" && email != existing.Email {
			update.SetEmail(email)
		}
		sources := existing.AuthSources
		if len(sources) == 0 {
			sources = []string{existing.Source}
		}
		hasSource := false
		for _, s := range sources {
			if s == source {
				hasSource = true
				break
			}
		}
		if !hasSource {
			update.SetAuthSources(append(sources, source))
		}
		if err := update.Exec(ctx); err != nil {
			return nil, err
		}
		return r.findUserByID(ctx, r.data.ReadEnt, int64(existing.ID))
	}
	if !ent.IsNotFound(err) {
		return nil, err
	}
	root, err := r.ensureRootOrganization(ctx)
	if err != nil {
		return nil, err
	}
	u, err := r.data.WriteEnt.User.Create().
		SetUsername(username).
		SetPasswordHash("").
		SetDisplayName(displayName).
		SetEmail(email).
		SetSource(source).
		SetAuthSources([]string{source}).
		SetInitialPasswordUsed(true).
		SetOrganizationUnitID(root.ID).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	return r.findUserByID(ctx, r.data.ReadEnt, int64(u.ID))
}

func (r *authRepo) CreateUser(ctx context.Context, in *biz.CreateUser) (*biz.User, error) {
	if _, err := r.manualOrganizationAssignment(ctx, 0, in.OrganizationUnitID); err != nil {
		return nil, err
	}
	orgID, err := r.validOrganizationForAssignment(ctx, in.OrganizationUnitID)
	if err != nil {
		return nil, err
	}
	create := r.data.WriteEnt.User.Create().
		SetUsername(in.Username).
		SetPasswordHash(in.Password).
		SetDisplayName(in.DisplayName).
		SetDisabled(in.Disabled).
		SetAuthSources([]string{"local"}).
		SetOrganizationUnitID(int(orgID)).
		AddRoleIDs(intIDs(in.RoleIDs)...)
	if in.ManagerUserID > 0 {
		if err := r.validateManagerUser(ctx, 0, in.ManagerUserID); err != nil {
			return nil, err
		}
		create.SetManagerUserID(int(in.ManagerUserID))
	}
	u, err := create.Save(ctx)
	if ent.IsConstraintError(err) {
		return nil, errors.Conflict(bizReasonAlreadyExists, "user already exists")
	}
	if err != nil {
		return nil, err
	}
	return r.FindUserByID(ctx, int64(u.ID))
}

func (r *authRepo) ListUsers(ctx context.Context, page biz.Page) ([]biz.User, int, error) {
	query := r.data.ReadEnt.User.Query()
	if page.OrganizationUnitID > 0 {
		if page.IncludeDescendants {
			ids, err := r.organizationSubtreeIDs(ctx, page.OrganizationUnitID)
			if err != nil {
				return nil, 0, err
			}
			query = query.Where(entuser.OrganizationUnitIDIn(intIDs(ids)...))
		} else {
			query = query.Where(entuser.OrganizationUnitID(int(page.OrganizationUnitID)))
		}
	}
	if page.Search != "" {
		query = query.Where(entuser.Or(
			entuser.UsernameContainsFold(page.Search),
			entuser.DisplayNameContainsFold(page.Search),
		))
	}
	total, err := query.Clone().Count(ctx)
	if err != nil {
		return nil, 0, err
	}
	users, err := query.
		WithRoles(withRoleEdges).
		WithManager().
		WithOrganizationUnit(func(query *ent.OrganizationUnitQuery) {
			query.WithLeaderUser()
		}).
		WithRoleScopes(withUserRoleScopeEdges).
		Order(entuser.ByID(sql.OrderAsc())).
		Limit(page.Size).
		Offset(page.Token).
		All(ctx)
	if err != nil {
		return nil, 0, err
	}
	result := toBizUsers(users)
	r.populateEffectiveLeaders(ctx, result)
	return result, total, nil
}

func (r *authRepo) ListUsersByOrganizations(ctx context.Context, page biz.Page, organizationIDs []int64) ([]biz.User, int, error) {
	if len(organizationIDs) == 0 {
		return []biz.User{}, 0, nil
	}
	query := r.data.WriteEnt.User.Query().Where(entuser.OrganizationUnitIDIn(intIDs(organizationIDs)...))
	if page.OrganizationUnitID > 0 {
		if page.IncludeDescendants {
			ids, err := r.organizationSubtreeIDs(ctx, page.OrganizationUnitID)
			if err != nil {
				return nil, 0, err
			}
			query = query.Where(entuser.OrganizationUnitIDIn(intIDs(ids)...))
		} else {
			query = query.Where(entuser.OrganizationUnitID(int(page.OrganizationUnitID)))
		}
	}
	if page.Search != "" {
		query = query.Where(entuser.Or(
			entuser.UsernameContainsFold(page.Search),
			entuser.DisplayNameContainsFold(page.Search),
		))
	}
	total, err := query.Clone().Count(ctx)
	if err != nil {
		return nil, 0, err
	}
	users, err := query.
		WithRoles(withRoleEdges).
		WithManager().
		WithOrganizationUnit(func(query *ent.OrganizationUnitQuery) {
			query.WithLeaderUser()
		}).
		WithRoleScopes(withUserRoleScopeEdges).
		Order(entuser.ByID(sql.OrderAsc())).
		Limit(page.Size).
		Offset(page.Token).
		All(ctx)
	if err != nil {
		return nil, 0, err
	}
	result := toBizUsers(users)
	r.populateEffectiveLeaders(ctx, result)
	return result, total, nil
}

func (r *authRepo) UpdateUser(ctx context.Context, in *biz.UpdateUser) (*biz.User, error) {
	requestedOrg, err := r.manualOrganizationAssignment(ctx, in.ID, in.OrganizationUnitID)
	if err != nil {
		return nil, err
	}
	updater := r.data.WriteEnt.User.UpdateOneID(int(in.ID)).
		SetDisplayName(in.DisplayName).
		SetDisabled(in.Disabled).
		SetNillableDailyAiTokenBudget(in.DailyAITokenBudget)
	if requestedOrg > 0 {
		orgID, err := r.validOrganizationForAssignment(ctx, requestedOrg)
		if err != nil {
			return nil, err
		}
		updater.SetOrganizationUnitID(int(orgID))
	}
	if in.ManagerUserID > 0 {
		if err := r.validateManagerUser(ctx, in.ID, in.ManagerUserID); err != nil {
			return nil, err
		}
		updater.SetManagerUserID(int(in.ManagerUserID))
	} else {
		updater.ClearManagerUserID()
	}
	if in.RoleIDs != nil {
		updater.ClearRoles().AddRoleIDs(intIDs(in.RoleIDs)...)
	}
	if err := updater.Exec(ctx); err != nil {
		return nil, err
	}
	return r.FindUserByID(ctx, in.ID)
}

func (r *authRepo) AssignUserOrganization(ctx context.Context, userID, organizationUnitID int64) (*biz.User, error) {
	if err := r.requireLocalOrganization(ctx); err != nil {
		return nil, err
	}
	orgID, err := r.validOrganizationForAssignment(ctx, organizationUnitID)
	if err != nil {
		return nil, err
	}
	if err := r.data.WriteEnt.User.UpdateOneID(int(userID)).SetOrganizationUnitID(int(orgID)).Exec(ctx); err != nil {
		if ent.IsNotFound(err) {
			return nil, errors.NotFound(bizReasonNotFound, "user not found")
		}
		return nil, err
	}
	return r.FindUserByID(ctx, userID)
}

func (r *authRepo) ListUserRoleScopes(ctx context.Context, userID int64) ([]biz.UserRoleScope, error) {
	if _, err := r.data.ReadEnt.User.Get(ctx, int(userID)); ent.IsNotFound(err) {
		return nil, errors.NotFound(bizReasonNotFound, "user not found")
	} else if err != nil {
		return nil, err
	}
	scopes, err := r.data.ReadEnt.UserRoleScope.Query().
		Where(entuserrolescope.UserID(int(userID))).
		WithRole(withRoleEdges).
		WithOrganizationUnit().
		Order(entuserrolescope.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, err
	}
	return toBizUserRoleScopes(scopes), nil
}

func (r *authRepo) SetUserRoleScopes(ctx context.Context, userID int64, scopes []biz.SetUserRoleScope) ([]biz.UserRoleScope, error) {
	if _, err := r.data.ReadEnt.User.Get(ctx, int(userID)); ent.IsNotFound(err) {
		return nil, errors.NotFound(bizReasonNotFound, "user not found")
	} else if err != nil {
		return nil, err
	}
	tx, err := r.data.WriteEnt.Tx(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := tx.UserRoleScope.Delete().Where(entuserrolescope.UserID(int(userID))).Exec(ctx); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	for _, scope := range scopes {
		if scope.RoleID <= 0 || scope.OrganizationUnitID <= 0 {
			_ = tx.Rollback()
			return nil, errors.BadRequest(bizReasonInvalidHierarchy, "role and organization are required")
		}
		org, err := r.data.ReadEnt.OrganizationUnit.Get(ctx, int(scope.OrganizationUnitID))
		if ent.IsNotFound(err) {
			_ = tx.Rollback()
			return nil, errors.NotFound(bizReasonNotFound, "organization not found")
		}
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		if org.Disabled {
			_ = tx.Rollback()
			return nil, errors.BadRequest(bizReasonInvalidHierarchy, "disabled organization cannot be used for authorization")
		}
		if _, err := r.data.ReadEnt.Role.Get(ctx, int(scope.RoleID)); ent.IsNotFound(err) {
			_ = tx.Rollback()
			return nil, errors.NotFound(bizReasonNotFound, "role not found")
		} else if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		if err := tx.UserRoleScope.Create().
			SetUserID(int(userID)).
			SetRoleID(int(scope.RoleID)).
			SetOrganizationUnitID(int(scope.OrganizationUnitID)).
			SetIncludeDescendants(scope.IncludeDescendants).
			Exec(ctx); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r.ListUserRoleScopes(ctx, userID)
}

func (r *authRepo) UpdateUserTheme(ctx context.Context, in *biz.UpdateUserTheme) (*biz.User, error) {
	updater := r.data.WriteEnt.User.UpdateOneID(int(in.UserID)).
		SetThemePreset(in.ThemePreset).
		SetThemeMode(in.ThemeMode).
		SetThemeConfig(in.ThemeConfig)
	if err := updater.Exec(ctx); err != nil {
		return nil, err
	}
	return r.FindUserByID(ctx, in.UserID)
}

func (r *authRepo) DeleteUser(ctx context.Context, targetUserID int64, currentUserID int64) error {
	if targetUserID == currentUserID {
		return errors.Forbidden(bizReasonSystemProtected, "cannot delete current user")
	}
	u, err := r.data.ReadEnt.User.Get(ctx, int(targetUserID))
	if ent.IsNotFound(err) {
		return errors.NotFound(bizReasonNotFound, "user not found")
	}
	if err != nil {
		return err
	}
	if u.System || u.Username == "admin" {
		return errors.Forbidden(bizReasonSystemProtected, "cannot delete system admin user")
	}
	// UserSession has a required FK to User with no ON DELETE CASCADE, so remove
	// the user's sessions first; do it in one transaction for atomicity.
	tx, err := r.data.WriteEnt.Tx(ctx)
	if err != nil {
		return err
	}
	if _, err := tx.UserSession.Delete().
		Where(entusersession.HasUserWith(entuser.ID(int(targetUserID)))).
		Exec(ctx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.User.DeleteOneID(int(targetUserID)).Exec(ctx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (r *authRepo) AssignUserRoles(ctx context.Context, userID int64, roleIDs []int64) (*biz.User, error) {
	u, err := r.data.ReadEnt.User.Query().Where(entuser.ID(int(userID))).WithRoles().Only(ctx)
	if ent.IsNotFound(err) {
		return nil, errors.NotFound(bizReasonNotFound, "user not found")
	}
	if err != nil {
		return nil, err
	}
	if u.Username == "admin" || u.System {
		adminRole, err := r.data.ReadEnt.Role.Query().Where(entrole.Name("Admin")).Only(ctx)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(roleIDs, int64(adminRole.ID)) {
			roleIDs = append(roleIDs, int64(adminRole.ID))
		}
	}
	if err := r.data.WriteEnt.User.UpdateOneID(int(userID)).
		ClearRoles().
		AddRoleIDs(intIDs(roleIDs)...).
		Exec(ctx); err != nil {
		return nil, err
	}
	return r.FindUserByID(ctx, userID)
}

func (r *authRepo) CreateOrganizationUnit(ctx context.Context, in *biz.CreateOrganizationUnit) (*biz.OrganizationUnit, error) {
	if err := r.requireLocalOrganization(ctx); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Name) == "" {
		return nil, errors.BadRequest(bizReasonInvalidHierarchy, "organization name is required")
	}
	if in.ParentID <= 0 {
		root, err := r.ensureRootOrganization(ctx)
		if err != nil {
			return nil, err
		}
		in.ParentID = int64(root.ID)
	}
	parent, err := r.data.ReadEnt.OrganizationUnit.Get(ctx, int(in.ParentID))
	if ent.IsNotFound(err) {
		return nil, errors.NotFound(bizReasonNotFound, "parent organization not found")
	}
	if err != nil {
		return nil, err
	}
	if parent.Disabled {
		return nil, errors.BadRequest(bizReasonInvalidHierarchy, "disabled parent organization cannot be used")
	}
	create := r.data.WriteEnt.OrganizationUnit.Create().
		SetParentID(int(in.ParentID)).
		SetName(strings.TrimSpace(in.Name)).
		SetDescription(in.Description).
		SetSortOrder(int(in.SortOrder)).
		SetDisabled(in.Disabled)
	if strings.TrimSpace(in.Code) != "" {
		create.SetCode(strings.TrimSpace(in.Code))
	}
	if in.LeaderUserID > 0 {
		if err := r.validateOrganizationLeader(ctx, in.LeaderUserID); err != nil {
			return nil, err
		}
		create.SetLeaderUserID(int(in.LeaderUserID))
	}
	org, err := create.Save(ctx)
	if ent.IsConstraintError(err) {
		return nil, errors.Conflict(bizReasonAlreadyExists, "organization already exists")
	}
	if err != nil {
		return nil, err
	}
	return r.GetOrganizationUnit(ctx, int64(org.ID))
}

func (r *authRepo) ListOrganizationUnits(ctx context.Context, filter biz.OrganizationUnitFilter, page biz.Page) ([]biz.OrganizationUnit, int, error) {
	query := r.data.ReadEnt.OrganizationUnit.Query()
	if filter.AllowedIDs != nil {
		query = r.data.WriteEnt.OrganizationUnit.Query().Where(entorganizationunit.IDIn(intIDs(filter.AllowedIDs)...))
	}
	if !filter.IncludeDisabled {
		query = query.Where(entorganizationunit.Disabled(false))
	}
	if filter.ParentID > 0 {
		query = query.Where(entorganizationunit.ParentID(int(filter.ParentID)))
	}
	if filter.Search != "" {
		query = query.Where(entorganizationunit.Or(
			entorganizationunit.NameContainsFold(filter.Search),
			entorganizationunit.CodeContainsFold(filter.Search),
		))
	}
	total, err := query.Clone().Count(ctx)
	if err != nil {
		return nil, 0, err
	}
	if filter.AllowedIDs == nil {
		query.WithChildren()
	} else {
		query.WithChildren(func(q *ent.OrganizationUnitQuery) {
			q.Where(entorganizationunit.IDIn(intIDs(filter.AllowedIDs)...))
		})
	}
	orgs, err := query.
		WithUsers().
		WithLeaderUser().
		Order(entorganizationunit.BySortOrder(sql.OrderAsc()), entorganizationunit.ByID(sql.OrderAsc())).
		Limit(page.Size).
		Offset(page.Token).
		All(ctx)
	if err != nil {
		return nil, 0, err
	}
	return toBizOrganizationUnits(orgs), total, nil
}

func (r *authRepo) ListOrganizationTree(ctx context.Context, filter biz.OrganizationUnitFilter) ([]biz.OrganizationUnit, error) {
	query := r.data.ReadEnt.OrganizationUnit.Query()
	if filter.AllowedIDs != nil {
		query = r.data.WriteEnt.OrganizationUnit.Query().Where(entorganizationunit.IDIn(intIDs(filter.AllowedIDs)...))
	}
	if !filter.IncludeDisabled {
		query = query.Where(entorganizationunit.Disabled(false))
	}
	if filter.Search != "" {
		query = query.Where(entorganizationunit.Or(
			entorganizationunit.NameContainsFold(filter.Search),
			entorganizationunit.CodeContainsFold(filter.Search),
		))
	}
	orgs, err := query.
		WithUsers().
		WithLeaderUser().
		Order(entorganizationunit.BySortOrder(sql.OrderAsc()), entorganizationunit.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, err
	}
	return buildOrganizationTree(toBizOrganizationUnits(orgs)), nil
}

func (r *authRepo) GetOrganizationUnit(ctx context.Context, id int64) (*biz.OrganizationUnit, error) {
	org, err := r.data.ReadEnt.OrganizationUnit.Query().
		Where(entorganizationunit.ID(int(id))).
		WithChildren().
		WithUsers().
		WithLeaderUser().
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, errors.NotFound(bizReasonNotFound, "organization not found")
	}
	if err != nil {
		return nil, err
	}
	return toBizOrganizationUnit(org), nil
}

func (r *authRepo) UpdateOrganizationUnit(ctx context.Context, in *biz.UpdateOrganizationUnit) (*biz.OrganizationUnit, error) {
	if err := r.requireLocalOrganization(ctx); err != nil {
		return nil, err
	}
	current, err := r.data.ReadEnt.OrganizationUnit.Get(ctx, int(in.ID))
	if ent.IsNotFound(err) {
		return nil, errors.NotFound(bizReasonNotFound, "organization not found")
	}
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = current.Name
	}
	updater := r.data.WriteEnt.OrganizationUnit.UpdateOneID(int(in.ID)).
		SetName(name).
		SetDescription(in.Description).
		SetSortOrder(int(in.SortOrder)).
		SetDisabled(in.Disabled)
	if strings.TrimSpace(in.Code) != "" {
		updater.SetCode(strings.TrimSpace(in.Code))
	}
	if in.LeaderUserID > 0 {
		if err := r.validateOrganizationLeader(ctx, in.LeaderUserID); err != nil {
			return nil, err
		}
		updater.SetLeaderUserID(int(in.LeaderUserID))
	} else {
		updater.ClearLeaderUserID()
	}
	currentParentID := intPtrValue(current.ParentID)
	if in.ParentID > 0 && int(in.ParentID) != currentParentID {
		if current.System || currentParentID == 0 {
			return nil, errors.Forbidden(bizReasonSystemProtected, "root organization cannot be moved")
		}
		if in.ParentID == in.ID {
			return nil, errors.BadRequest(bizReasonInvalidHierarchy, "organization cannot be its own parent")
		}
		descendants, err := r.organizationSubtreeIDs(ctx, in.ID)
		if err != nil {
			return nil, err
		}
		if slices.Contains(descendants, in.ParentID) {
			return nil, errors.BadRequest(bizReasonInvalidHierarchy, "organization hierarchy cycle detected")
		}
		parent, err := r.data.ReadEnt.OrganizationUnit.Get(ctx, int(in.ParentID))
		if ent.IsNotFound(err) {
			return nil, errors.NotFound(bizReasonNotFound, "parent organization not found")
		}
		if err != nil {
			return nil, err
		}
		if parent.Disabled {
			return nil, errors.BadRequest(bizReasonInvalidHierarchy, "disabled parent organization cannot be used")
		}
		updater.SetParentID(int(in.ParentID))
	}
	org, err := updater.Save(ctx)
	if ent.IsConstraintError(err) {
		return nil, errors.Conflict(bizReasonAlreadyExists, "organization already exists")
	}
	if err != nil {
		return nil, err
	}
	return r.GetOrganizationUnit(ctx, int64(org.ID))
}

func (r *authRepo) DeleteOrganizationUnit(ctx context.Context, id int64) error {
	if err := r.requireLocalOrganization(ctx); err != nil {
		return err
	}
	org, err := r.data.ReadEnt.OrganizationUnit.Get(ctx, int(id))
	if ent.IsNotFound(err) {
		return errors.NotFound(bizReasonNotFound, "organization not found")
	}
	if err != nil {
		return err
	}
	if org.System || intPtrValue(org.ParentID) == 0 {
		return errors.Forbidden(bizReasonSystemProtected, "root organization cannot be deleted")
	}
	childCount, err := r.data.ReadEnt.OrganizationUnit.Query().Where(entorganizationunit.ParentID(int(id))).Count(ctx)
	if err != nil {
		return err
	}
	if childCount > 0 {
		return errors.BadRequest(bizReasonOrganizationInUse, "organization has child units")
	}
	subtreeIDs, err := r.organizationSubtreeIDs(ctx, id)
	if err != nil {
		return err
	}
	userCount, err := r.data.ReadEnt.User.Query().Where(entuser.OrganizationUnitIDIn(intIDs(subtreeIDs)...)).Count(ctx)
	if err != nil {
		return err
	}
	if userCount > 0 {
		return errors.BadRequest(bizReasonOrganizationInUse, "organization has users")
	}
	scopeCount, err := r.data.ReadEnt.UserRoleScope.Query().Where(entuserrolescope.OrganizationUnitIDIn(intIDs(subtreeIDs)...)).Count(ctx)
	if err != nil {
		return err
	}
	if scopeCount > 0 {
		return errors.BadRequest(bizReasonOrganizationInUse, "organization has role scopes")
	}
	hasGrants, err := r.data.WriteEnt.DepartmentGrant.Query().Where(departmentgrant.OrganizationUnitID(int(id))).Exist(ctx)
	if err != nil {
		return err
	}
	if hasGrants {
		return errors.BadRequest(bizReasonOrganizationInUse, "revoke department role grants before deleting the organization")
	}
	return r.data.WriteEnt.OrganizationUnit.DeleteOneID(int(id)).Exec(ctx)
}

func (r *authRepo) AccessibleOrganizationIDs(ctx context.Context, userID int64, operation string) ([]int64, bool, error) {
	permissions, roles, err := r.globalPermissions(ctx, userID)
	if err != nil {
		return nil, false, err
	}
	if hasBizPermission(roles, permissions, operation) {
		return nil, true, nil
	}
	scopes, err := r.data.ReadEnt.UserRoleScope.Query().
		Where(entuserrolescope.UserID(int(userID))).
		WithRole(withRoleEdges).
		All(ctx)
	if err != nil {
		return nil, false, err
	}
	ids := map[int64]struct{}{}
	for _, scope := range scopes {
		if scope.Edges.Role == nil {
			continue
		}
		scopePermissions := map[int]biz.Permission{}
		scopeRoles := []biz.Role{}
		if err := r.collectRolePermissions(ctx, scope.Edges.Role, map[int]struct{}{}, scopePermissions, &scopeRoles); err != nil {
			return nil, false, err
		}
		perms := make([]biz.Permission, 0, len(scopePermissions))
		for _, permission := range scopePermissions {
			perms = append(perms, permission)
		}
		if !hasBizPermission(scopeRoles, perms, operation) {
			continue
		}
		if scope.IncludeDescendants {
			subtree, err := r.organizationSubtreeIDs(ctx, int64(scope.OrganizationUnitID))
			if err != nil {
				return nil, false, err
			}
			for _, id := range subtree {
				ids[id] = struct{}{}
			}
			continue
		}
		ids[int64(scope.OrganizationUnitID)] = struct{}{}
	}
	departmentIDs, err := r.DepartmentOrganizationIDs(ctx, userID, operation)
	if err != nil {
		return nil, false, err
	}
	for _, id := range departmentIDs {
		ids[id] = struct{}{}
	}
	result := make([]int64, 0, len(ids))
	for id := range ids {
		result = append(result, id)
	}
	return result, false, nil
}

func (r *authRepo) CreateRole(ctx context.Context, in *biz.CreateRole) (*biz.Role, error) {
	if err := r.validateRoleInheritance(ctx, 0, in.InheritedRoleIDs); err != nil {
		return nil, err
	}
	role, err := r.data.WriteEnt.Role.Create().
		SetName(in.Name).
		SetDescription(in.Description).
		AddPermissionIDs(intIDs(in.PermissionIDs)...).
		AddParentIDs(intIDs(in.InheritedRoleIDs)...).
		Save(ctx)
	if ent.IsConstraintError(err) {
		return nil, errors.Conflict(bizReasonAlreadyExists, "role already exists")
	}
	if err != nil {
		return nil, err
	}
	return r.getRole(ctx, int64(role.ID))
}

func (r *authRepo) ListRoles(ctx context.Context, page biz.Page) ([]biz.Role, int, error) {
	query := r.data.ReadEnt.Role.Query()
	total, err := query.Clone().Count(ctx)
	if err != nil {
		return nil, 0, err
	}
	roles, err := query.
		WithPermissions(withPermissionEdges).
		WithParents(withRoleEdges).
		Order(entrole.ByID(sql.OrderAsc())).
		Limit(page.Size).
		Offset(page.Token).
		All(ctx)
	if err != nil {
		return nil, 0, err
	}
	return toBizRoles(roles), total, nil
}

func (r *authRepo) GetRole(ctx context.Context, roleID int64) (*biz.Role, error) {
	return r.getRole(ctx, roleID)
}

func (r *authRepo) UpdateRole(ctx context.Context, in *biz.UpdateRole) (*biz.Role, error) {
	if err := r.data.WriteEnt.Role.UpdateOneID(int(in.ID)).SetDescription(in.Description).Exec(ctx); err != nil {
		return nil, err
	}
	return r.getRole(ctx, in.ID)
}

func (r *authRepo) DeleteRole(ctx context.Context, roleID int64) error {
	role, err := r.data.ReadEnt.Role.Get(ctx, int(roleID))
	if ent.IsNotFound(err) {
		return errors.NotFound(bizReasonNotFound, "role not found")
	}
	if err != nil {
		return err
	}
	if role.System || role.Name == "Admin" {
		return errors.Forbidden(bizReasonSystemProtected, "cannot delete system admin role")
	}
	hasGrants, err := r.data.WriteEnt.DepartmentGrant.Query().Where(departmentgrant.RoleID(int(roleID))).Exist(ctx)
	if err != nil {
		return err
	}
	if hasGrants {
		return errors.Conflict(bizReasonOrganizationInUse, "revoke department role grants before deleting the role")
	}
	return r.data.WriteEnt.Role.DeleteOneID(int(roleID)).Exec(ctx)
}

func (r *authRepo) AssignRolePermissions(ctx context.Context, roleID int64, permissionIDs []int64) (*biz.Role, error) {
	if err := r.data.WriteEnt.Role.UpdateOneID(int(roleID)).
		ClearPermissions().
		AddPermissionIDs(intIDs(permissionIDs)...).
		Exec(ctx); err != nil {
		return nil, err
	}
	return r.getRole(ctx, roleID)
}

func (r *authRepo) SetRoleInheritances(ctx context.Context, roleID int64, inheritedRoleIDs []int64) (*biz.Role, error) {
	if err := r.validateRoleInheritance(ctx, roleID, inheritedRoleIDs); err != nil {
		return nil, err
	}
	if err := r.data.WriteEnt.Role.UpdateOneID(int(roleID)).
		ClearParents().
		AddParentIDs(intIDs(inheritedRoleIDs)...).
		Exec(ctx); err != nil {
		return nil, err
	}
	return r.getRole(ctx, roleID)
}

func (r *authRepo) CreatePermission(ctx context.Context, in *biz.CreatePermission) (*biz.Permission, error) {
	module, err := r.ensureModule(ctx, in.Module, "", false)
	if err != nil {
		return nil, err
	}
	permission, err := r.data.WriteEnt.Permission.Create().
		SetAction(in.Action).
		SetOperation(in.Operation).
		SetDescription(in.Description).
		SetModule(module).
		Save(ctx)
	if ent.IsConstraintError(err) {
		return nil, errors.Conflict(bizReasonAlreadyExists, "permission already exists")
	}
	if err != nil {
		return nil, err
	}
	return toBizPermission(permission), nil
}

func (r *authRepo) ListPermissions(ctx context.Context, page biz.Page) ([]biz.Permission, int, error) {
	query := r.data.ReadEnt.Permission.Query()
	total, err := query.Clone().Count(ctx)
	if err != nil {
		return nil, 0, err
	}
	permissions, err := query.
		WithModule().
		Order(entpermission.ByID(sql.OrderAsc())).
		Limit(page.Size).
		Offset(page.Token).
		All(ctx)
	if err != nil {
		return nil, 0, err
	}
	return toBizPermissions(permissions), total, nil
}

func (r *authRepo) GetPermission(ctx context.Context, permissionID int64) (*biz.Permission, error) {
	permission, err := r.data.ReadEnt.Permission.Query().
		Where(entpermission.ID(int(permissionID))).
		WithModule().
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, errors.NotFound(bizReasonNotFound, "permission not found")
	}
	if err != nil {
		return nil, err
	}
	return toBizPermission(permission), nil
}

func (r *authRepo) UpdatePermission(ctx context.Context, in *biz.UpdatePermission) (*biz.Permission, error) {
	permission, err := r.data.WriteEnt.Permission.UpdateOneID(int(in.ID)).
		SetOperation(in.Operation).
		SetDescription(in.Description).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	permission, err = r.data.ReadEnt.Permission.Query().Where(entpermission.ID(permission.ID)).WithModule().Only(ctx)
	if err != nil {
		return nil, err
	}
	return toBizPermission(permission), nil
}

func (r *authRepo) DeletePermission(ctx context.Context, permissionID int64) error {
	permission, err := r.data.ReadEnt.Permission.Get(ctx, int(permissionID))
	if ent.IsNotFound(err) {
		return errors.NotFound(bizReasonNotFound, "permission not found")
	}
	if err != nil {
		return err
	}
	if permission.System {
		return errors.Forbidden(bizReasonSystemProtected, "cannot delete system permission")
	}
	return r.data.WriteEnt.Permission.DeleteOneID(int(permissionID)).Exec(ctx)
}

func (r *authRepo) ensureModule(ctx context.Context, name, description string, system bool) (*ent.Module, error) {
	module, err := r.data.WriteEnt.Module.Query().Where(entmodule.Name(name)).Only(ctx)
	if ent.IsNotFound(err) {
		return r.data.WriteEnt.Module.Create().
			SetName(name).
			SetDescription(description).
			SetSystem(system).
			Save(ctx)
	}
	return module, err
}

func (r *authRepo) ensureRootOrganization(ctx context.Context) (*ent.OrganizationUnit, error) {
	root, err := r.data.WriteEnt.OrganizationUnit.Query().
		Where(entorganizationunit.Code(rootOrganizationCode)).
		Only(ctx)
	if ent.IsNotFound(err) {
		return r.data.WriteEnt.OrganizationUnit.Create().
			SetName("root").
			SetCode(rootOrganizationCode).
			SetDescription("Root organization").
			SetSystem(true).
			Save(ctx)
	}
	return root, err
}

func (r *authRepo) validOrganizationForAssignment(ctx context.Context, organizationUnitID int64) (int64, error) {
	if organizationUnitID <= 0 {
		root, err := r.ensureRootOrganization(ctx)
		if err != nil {
			return 0, err
		}
		return int64(root.ID), nil
	}
	org, err := r.data.ReadEnt.OrganizationUnit.Get(ctx, int(organizationUnitID))
	if ent.IsNotFound(err) {
		return 0, errors.NotFound(bizReasonNotFound, "organization not found")
	}
	if err != nil {
		return 0, err
	}
	if org.Disabled {
		return 0, errors.BadRequest(bizReasonInvalidHierarchy, "disabled organization cannot be assigned")
	}
	return int64(org.ID), nil
}

func (r *authRepo) validateManagerUser(ctx context.Context, userID, managerUserID int64) error {
	if managerUserID <= 0 {
		return nil
	}
	if userID > 0 && userID == managerUserID {
		return errors.BadRequest(bizReasonInvalidHierarchy, "user cannot be their own manager")
	}
	manager, err := r.data.ReadEnt.User.Get(ctx, int(managerUserID))
	if ent.IsNotFound(err) {
		return errors.NotFound(bizReasonNotFound, "manager user not found")
	}
	if err != nil {
		return err
	}
	if manager.Disabled {
		return errors.BadRequest(bizReasonInvalidHierarchy, "disabled manager user cannot be used")
	}
	return nil
}

func (r *authRepo) validateOrganizationLeader(ctx context.Context, leaderUserID int64) error {
	if leaderUserID <= 0 {
		return nil
	}
	leader, err := r.data.ReadEnt.User.Get(ctx, int(leaderUserID))
	if ent.IsNotFound(err) {
		return errors.NotFound(bizReasonNotFound, "leader user not found")
	}
	if err != nil {
		return err
	}
	if leader.Disabled {
		return errors.BadRequest(bizReasonInvalidHierarchy, "disabled leader user cannot be used")
	}
	return nil
}

func (r *authRepo) populateEffectiveLeaders(ctx context.Context, users []biz.User) {
	for i := range users {
		r.populateEffectiveLeader(ctx, &users[i])
	}
}

func (r *authRepo) populateEffectiveLeader(ctx context.Context, user *biz.User) {
	if user == nil {
		return
	}
	if user.ManagerUser != nil && user.ManagerUser.ID != user.ID {
		user.EffectiveLeaderID = user.ManagerUser.ID
		user.EffectiveLeader = user.ManagerUser
		return
	}
	if user.ManagerUserID > 0 && user.ManagerUserID != user.ID {
		manager, err := r.data.ReadEnt.User.Get(ctx, int(user.ManagerUserID))
		if err == nil {
			user.EffectiveLeaderID = int64(manager.ID)
			user.EffectiveLeader = toBizUserSummary(manager)
			return
		}
	}
	leader := r.effectiveOrganizationLeader(ctx, user.ID, user.OrganizationUnitID)
	if leader != nil {
		user.EffectiveLeaderID = leader.ID
		user.EffectiveLeader = leader
	}
}

func (r *authRepo) effectiveOrganizationLeader(ctx context.Context, userID, organizationUnitID int64) *biz.User {
	visited := map[int64]struct{}{}
	currentID := organizationUnitID
	for currentID > 0 {
		if _, ok := visited[currentID]; ok {
			return nil
		}
		visited[currentID] = struct{}{}
		org, err := r.data.ReadEnt.OrganizationUnit.Query().
			Where(entorganizationunit.ID(int(currentID))).
			WithLeaderUser().
			Only(ctx)
		if err != nil {
			return nil
		}
		if org.LeaderUserID != nil && int64(*org.LeaderUserID) != userID && org.Edges.LeaderUser != nil && !org.Edges.LeaderUser.Disabled {
			return toBizUserSummary(org.Edges.LeaderUser)
		}
		currentID = int64(intPtrValue(org.ParentID))
	}
	return nil
}

func (r *authRepo) organizationSubtreeIDs(ctx context.Context, rootID int64) ([]int64, error) {
	result := []int64{rootID}
	queue := []int{int(rootID)}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		children, err := r.data.ReadEnt.OrganizationUnit.Query().
			Where(entorganizationunit.ParentID(current)).
			All(ctx)
		if err != nil {
			return nil, err
		}
		for _, child := range children {
			result = append(result, int64(child.ID))
			queue = append(queue, child.ID)
		}
	}
	return result, nil
}

func (r *authRepo) globalPermissions(ctx context.Context, userID int64) ([]biz.Permission, []biz.Role, error) {
	roles, err := r.data.ReadEnt.User.Query().
		Where(entuser.ID(int(userID))).
		QueryRoles().
		WithPermissions(withPermissionEdges).
		WithParents(withRoleEdges).
		All(ctx)
	if err != nil {
		return nil, nil, err
	}
	visitedRoles := map[int]struct{}{}
	permissionMap := map[int]biz.Permission{}
	resultRoles := make([]biz.Role, 0, len(roles))
	for _, role := range roles {
		if err := r.collectRolePermissions(ctx, role, visitedRoles, permissionMap, &resultRoles); err != nil {
			return nil, nil, err
		}
	}
	permissions := make([]biz.Permission, 0, len(permissionMap))
	for _, permission := range permissionMap {
		permissions = append(permissions, permission)
	}
	return permissions, resultRoles, nil
}

func (r *authRepo) ensurePermission(ctx context.Context, module *ent.Module, action, operation, description string, system bool) (*ent.Permission, error) {
	permission, err := r.data.WriteEnt.Permission.Query().
		Where(entpermission.Action(action), entpermission.HasModuleWith(entmodule.ID(module.ID))).
		WithModule().
		Only(ctx)
	if ent.IsNotFound(err) {
		return r.data.WriteEnt.Permission.Create().
			SetAction(action).
			SetOperation(operation).
			SetDescription(description).
			SetSystem(system).
			SetModule(module).
			Save(ctx)
	}
	return permission, err
}

func (r *authRepo) ensureRole(ctx context.Context, name, description string, system bool) (*ent.Role, error) {
	role, err := r.data.WriteEnt.Role.Query().Where(entrole.Name(name)).Only(ctx)
	if ent.IsNotFound(err) {
		return r.data.WriteEnt.Role.Create().
			SetName(name).
			SetDescription(description).
			SetSystem(system).
			Save(ctx)
	}
	return role, err
}

func (r *authRepo) getRole(ctx context.Context, roleID int64) (*biz.Role, error) {
	role, err := r.data.ReadEnt.Role.Query().
		Where(entrole.ID(int(roleID))).
		WithPermissions(withPermissionEdges).
		WithParents(withRoleEdges).
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, errors.NotFound(bizReasonNotFound, "role not found")
	}
	if err != nil {
		return nil, err
	}
	return toBizRole(role), nil
}

func (r *authRepo) collectRolePermissions(ctx context.Context, role *ent.Role, visited map[int]struct{}, permissions map[int]biz.Permission, roles *[]biz.Role) error {
	return collectRolePermissions(ctx, r.data, role, visited, permissions, roles)
}

func collectRolePermissions(ctx context.Context, data *Data, role *ent.Role, visited map[int]struct{}, permissions map[int]biz.Permission, roles *[]biz.Role) error {
	if _, ok := visited[role.ID]; ok {
		return nil
	}
	visited[role.ID] = struct{}{}
	loaded, err := data.ReadEnt.Role.Query().
		Where(entrole.ID(role.ID)).
		WithPermissions(withPermissionEdges).
		WithParents(withRoleEdges).
		Only(ctx)
	if err != nil {
		return err
	}
	*roles = append(*roles, *toBizRole(loaded))
	for _, permission := range loaded.Edges.Permissions {
		permissions[permission.ID] = *toBizPermission(permission)
	}
	for _, parent := range loaded.Edges.Parents {
		if err := collectRolePermissions(ctx, data, parent, visited, permissions, roles); err != nil {
			return err
		}
	}
	return nil
}

func (r *authRepo) validateRoleInheritance(ctx context.Context, roleID int64, parentIDs []int64) error {
	for _, parentID := range parentIDs {
		if roleID != 0 && parentID == roleID {
			return errors.BadRequest(bizReasonInvalidHierarchy, "role cannot inherit itself")
		}
		if roleID != 0 {
			hasCycle, err := r.roleReaches(ctx, int(parentID), int(roleID), map[int]struct{}{})
			if err != nil {
				return err
			}
			if hasCycle {
				return errors.BadRequest(bizReasonInvalidHierarchy, "role inheritance cycle detected")
			}
		}
	}
	return nil
}

func (r *authRepo) roleReaches(ctx context.Context, fromID int, targetID int, visited map[int]struct{}) (bool, error) {
	if fromID == targetID {
		return true, nil
	}
	if _, ok := visited[fromID]; ok {
		return false, nil
	}
	visited[fromID] = struct{}{}
	parents, err := r.data.ReadEnt.Role.Query().Where(entrole.ID(fromID)).QueryParents().All(ctx)
	if err != nil {
		return false, err
	}
	for _, parent := range parents {
		reaches, err := r.roleReaches(ctx, parent.ID, targetID, visited)
		if err != nil || reaches {
			return reaches, err
		}
	}
	return false, nil
}

func withRoleEdges(query *ent.RoleQuery) {
	query.WithPermissions(withPermissionEdges).WithParents()
}

func withPermissionEdges(query *ent.PermissionQuery) {
	query.WithModule()
}

func withUserRoleScopeEdges(query *ent.UserRoleScopeQuery) {
	query.WithRole(withRoleEdges).WithOrganizationUnit()
}

func intIDs(ids []int64) []int {
	result := make([]int, 0, len(ids))
	for _, id := range ids {
		result = append(result, int(id))
	}
	return result
}

func intPtrValue(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}

func toBizUsers(users []*ent.User) []biz.User {
	result := make([]biz.User, 0, len(users))
	for _, user := range users {
		result = append(result, *toBizUser(user))
	}
	return result
}

func toBizUser(user *ent.User) *biz.User {
	authSources := user.AuthSources
	if len(authSources) == 0 && user.Source != "" {
		authSources = []string{user.Source}
	}
	return &biz.User{
		ID:                  int64(user.ID),
		DailyAITokenBudget:  user.DailyAiTokenBudget,
		Username:            user.Username,
		PasswordHash:        user.PasswordHash,
		DisplayName:         user.DisplayName,
		Email:               user.Email,
		Disabled:            user.Disabled,
		System:              user.System,
		Source:              user.Source,
		AuthSources:         authSources,
		InitialPasswordUsed: user.InitialPasswordUsed,
		TOTPSecret:          user.TotpSecret,
		TOTPEnabled:         user.TotpEnabled,
		ThemePreset:         user.ThemePreset,
		ThemeMode:           user.ThemeMode,
		ThemeConfig:         user.ThemeConfig,
		OrganizationUnitID:  int64(intPtrValue(user.OrganizationUnitID)),
		OrganizationUnit:    toBizOrganizationUnit(user.Edges.OrganizationUnit),
		ManagerUserID:       int64(intPtrValue(user.ManagerUserID)),
		ManagerUser:         toBizUserSummary(user.Edges.Manager),
		RoleScopes:          toBizUserRoleScopes(user.Edges.RoleScopes),
		Roles:               toBizRoles(user.Edges.Roles),
		CreatedAt:           user.CreatedAt,
		UpdatedAt:           user.UpdatedAt,
	}
}

func toBizUserSummary(user *ent.User) *biz.User {
	if user == nil {
		return nil
	}
	authSources := user.AuthSources
	if len(authSources) == 0 && user.Source != "" {
		authSources = []string{user.Source}
	}
	return &biz.User{
		ID:                  int64(user.ID),
		Username:            user.Username,
		DisplayName:         user.DisplayName,
		Email:               user.Email,
		Disabled:            user.Disabled,
		System:              user.System,
		Source:              user.Source,
		AuthSources:         authSources,
		InitialPasswordUsed: user.InitialPasswordUsed,
		TOTPEnabled:         user.TotpEnabled,
		ThemePreset:         user.ThemePreset,
		ThemeMode:           user.ThemeMode,
		ThemeConfig:         user.ThemeConfig,
		OrganizationUnitID:  int64(intPtrValue(user.OrganizationUnitID)),
		ManagerUserID:       int64(intPtrValue(user.ManagerUserID)),
		CreatedAt:           user.CreatedAt,
		UpdatedAt:           user.UpdatedAt,
	}
}

func toBizOrganizationUnits(orgs []*ent.OrganizationUnit) []biz.OrganizationUnit {
	result := make([]biz.OrganizationUnit, 0, len(orgs))
	for _, org := range orgs {
		if converted := toBizOrganizationUnit(org); converted != nil {
			result = append(result, *converted)
		}
	}
	return result
}

func toBizOrganizationUnit(org *ent.OrganizationUnit) *biz.OrganizationUnit {
	if org == nil {
		return nil
	}
	children := make([]biz.OrganizationUnit, 0, len(org.Edges.Children))
	for _, child := range org.Edges.Children {
		if converted := toBizOrganizationUnit(child); converted != nil {
			children = append(children, *converted)
		}
	}
	return &biz.OrganizationUnit{
		ID:           int64(org.ID),
		ParentID:     int64(intPtrValue(org.ParentID)),
		Name:         org.Name,
		Code:         org.Code,
		Description:  org.Description,
		SortOrder:    int32(org.SortOrder),
		Disabled:     org.Disabled,
		System:       org.System,
		LeaderUserID: int64(intPtrValue(org.LeaderUserID)),
		LeaderUser:   toBizUserSummary(org.Edges.LeaderUser),
		Children:     children,
		UserCount:    int32(len(org.Edges.Users)),
		CreatedAt:    org.CreatedAt,
		UpdatedAt:    org.UpdatedAt,
	}
}

func buildOrganizationTree(flat []biz.OrganizationUnit) []biz.OrganizationUnit {
	if len(flat) == 0 {
		return []biz.OrganizationUnit{}
	}
	byID := make(map[int64]biz.OrganizationUnit, len(flat))
	order := make([]int64, 0, len(flat))
	for i := range flat {
		unit := flat[i]
		unit.Children = nil
		if _, exists := byID[unit.ID]; !exists {
			order = append(order, unit.ID)
		}
		byID[unit.ID] = unit
	}

	childrenByParent := make(map[int64][]int64, len(order))
	rootIDs := make([]int64, 0)
	for _, id := range order {
		unit := byID[id]
		if unit.ParentID > 0 && unit.ParentID != unit.ID {
			if _, ok := byID[unit.ParentID]; ok {
				childrenByParent[unit.ParentID] = append(childrenByParent[unit.ParentID], id)
				continue
			}
		}
		rootIDs = append(rootIDs, id)
	}

	var materialize func(id int64, visiting map[int64]bool) biz.OrganizationUnit
	materialize = func(id int64, visiting map[int64]bool) biz.OrganizationUnit {
		unit := byID[id]
		childIDs := childrenByParent[id]
		if len(childIDs) == 0 || visiting[id] {
			return unit
		}
		visiting[id] = true
		children := make([]biz.OrganizationUnit, 0, len(childIDs))
		for _, childID := range childIDs {
			if visiting[childID] {
				continue
			}
			children = append(children, materialize(childID, visiting))
		}
		delete(visiting, id)
		unit.Children = children
		return unit
	}

	roots := make([]biz.OrganizationUnit, 0, len(rootIDs))
	visiting := make(map[int64]bool)
	for _, rootID := range rootIDs {
		roots = append(roots, materialize(rootID, visiting))
	}
	return roots
}

func toBizUserRoleScopes(scopes []*ent.UserRoleScope) []biz.UserRoleScope {
	result := make([]biz.UserRoleScope, 0, len(scopes))
	for _, scope := range scopes {
		result = append(result, *toBizUserRoleScope(scope))
	}
	return result
}

func toBizUserRoleScope(scope *ent.UserRoleScope) *biz.UserRoleScope {
	if scope == nil {
		return nil
	}
	return &biz.UserRoleScope{
		ID:                 int64(scope.ID),
		UserID:             int64(scope.UserID),
		RoleID:             int64(scope.RoleID),
		Role:               toBizRole(scope.Edges.Role),
		OrganizationUnitID: int64(scope.OrganizationUnitID),
		OrganizationUnit:   toBizOrganizationUnit(scope.Edges.OrganizationUnit),
		IncludeDescendants: scope.IncludeDescendants,
		CreatedAt:          scope.CreatedAt,
		UpdatedAt:          scope.UpdatedAt,
	}
}

func toBizRoles(roles []*ent.Role) []biz.Role {
	result := make([]biz.Role, 0, len(roles))
	for _, role := range roles {
		result = append(result, *toBizRole(role))
	}
	return result
}

func toBizRole(role *ent.Role) *biz.Role {
	if role == nil {
		return nil
	}
	return &biz.Role{
		ID:             int64(role.ID),
		Name:           role.Name,
		Description:    role.Description,
		System:         role.System,
		Permissions:    toBizPermissions(role.Edges.Permissions),
		InheritedRoles: toBizRoles(role.Edges.Parents),
		CreatedAt:      role.CreatedAt,
		UpdatedAt:      role.UpdatedAt,
	}
}

func toBizPermissions(permissions []*ent.Permission) []biz.Permission {
	result := make([]biz.Permission, 0, len(permissions))
	for _, permission := range permissions {
		result = append(result, *toBizPermission(permission))
	}
	return result
}

func toBizPermission(permission *ent.Permission) *biz.Permission {
	module := ""
	if permission.Edges.Module != nil {
		module = permission.Edges.Module.Name
	}
	return &biz.Permission{
		ID:          int64(permission.ID),
		Module:      module,
		Action:      permission.Action,
		Operation:   permission.Operation,
		Description: permission.Description,
		System:      permission.System,
		CreatedAt:   permission.CreatedAt,
		UpdatedAt:   permission.UpdatedAt,
	}
}

func hasBizPermission(roles []biz.Role, permissions []biz.Permission, operation string) bool {
	if slices.ContainsFunc(roles, func(role biz.Role) bool { return role.Name == "Admin" }) {
		return true
	}
	for _, permission := range permissions {
		if permission.Module == "system" && permission.Action == "*" {
			return true
		}
		if permission.Operation != "" && permission.Operation == operation {
			return true
		}
		if permission.Operation != "" && strings.HasSuffix(permission.Operation, "*") &&
			strings.HasPrefix(operation, strings.TrimSuffix(permission.Operation, "*")) {
			return true
		}
	}
	return false
}

const (
	bizReasonNotFound          = "NOT_FOUND"
	bizReasonAlreadyExists     = "ALREADY_EXISTS"
	bizReasonSystemProtected   = "SYSTEM_PROTECTED"
	bizReasonInvalidHierarchy  = "INVALID_ROLE_INHERITANCE"
	bizReasonUnauthorized      = "UNAUTHORIZED"
	bizReasonOrganizationInUse = "ORGANIZATION_IN_USE"
)

func unsupported(msg string) error {
	return fmt.Errorf("unsupported auth repo operation: %s", msg)
}
