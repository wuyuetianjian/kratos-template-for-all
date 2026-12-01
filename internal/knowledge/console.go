package knowledge

import (
	"context"
	"math"
	"slices"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
)

const InventoryPageSize = 50

type InventoryQuery struct {
	SystemID, DatasetID, Section, Cursor string
}
type InventoryPage struct {
	Files      []InventoryFile
	Tasks      []Task
	SyncRuns   []SyncState
	NextCursor string
	External   bool
}
type InventoryFile struct {
	Resource
	SourceEpoch             int32
	Editable, InheritParent bool
	Rules                   []authorization.Rule
}
type FileACLUpdate struct {
	Ref
	Generation, ResourceEpoch, SourceEpoch int32
	InheritParent                          bool
	Rules                                  []authorization.Rule
}

type ConsoleRepository interface {
	Inventory(context.Context, InventoryQuery, int32, bool) (InventoryPage, error)
	UpdateFileACL(context.Context, FileACLUpdate, PolicyValidator) (InventoryFile, error)
}

func (c *Center) Inventory(ctx context.Context, query InventoryQuery, operation, editOperation string) (InventoryPage, error) {
	if !c.enabled {
		return InventoryPage{}, denied()
	}
	if len(query.Cursor) > 128 || !slices.Contains([]string{"files", "tasks", "sync"}, query.Section) {
		return InventoryPage{}, invalid()
	}
	epoch, err := c.consoleScope(ctx, query.SystemID, query.DatasetID, operation, 0)
	if err != nil {
		return InventoryPage{}, err
	}
	repo, ok := c.repo.(ConsoleRepository)
	if !ok {
		return InventoryPage{}, unavailable()
	}
	canEdit := query.Section == "files" && c.auth.RequireUserOperation(ctx, editOperation) == nil
	page, err := repo.Inventory(ctx, query, epoch, canEdit)
	if err != nil {
		return InventoryPage{}, err
	}
	if page.External && query.Section != "sync" {
		page, err = c.externalInventory(ctx, repo, query, epoch, canEdit, page)
		if err != nil {
			return InventoryPage{}, err
		}
	}
	if _, err := c.consoleScope(ctx, query.SystemID, query.DatasetID, operation, epoch); err != nil {
		return InventoryPage{}, err
	}
	if canEdit && c.auth.RequireUserOperation(ctx, editOperation) != nil {
		for index := range page.Files {
			page.Files[index].Editable = false
			page.Files[index].Rules = nil
			page.Files[index].InheritParent = false
		}
	}
	return page, nil
}

// Paginate over authorized external results. Raw scan positions and denied rows stay internal.
func (c *Center) externalInventory(ctx context.Context, repo ConsoleRepository, query InventoryQuery, epoch int32, includeRules bool, page InventoryPage) (InventoryPage, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	visible := InventoryPage{External: true}
	for {
		allowed, err := c.allowedExternalInventory(ctx, query, epoch, page)
		if err != nil {
			return InventoryPage{}, err
		}
		appendVisible(&visible, page, allowed)
		if len(visible.Files) > InventoryPageSize || len(visible.Tasks) > InventoryPageSize || page.NextCursor == "" {
			break
		}
		query.Cursor = page.NextCursor
		page, err = repo.Inventory(ctx, query, epoch, includeRules)
		if err != nil {
			return InventoryPage{}, err
		}
	}
	// The source can revoke access between scans without changing the local epoch.
	allowed, err := c.allowedExternalInventory(ctx, query, epoch, visible)
	if err != nil {
		return InventoryPage{}, err
	}
	result := InventoryPage{External: true}
	appendVisible(&result, visible, allowed)
	if len(result.Files) > InventoryPageSize {
		result.Files = result.Files[:InventoryPageSize]
		result.NextCursor = ResourceKey(result.Files[InventoryPageSize-1].Ref)
	}
	if len(result.Tasks) > InventoryPageSize {
		result.Tasks = result.Tasks[:InventoryPageSize]
		result.NextCursor = result.Tasks[InventoryPageSize-1].ID
	}
	return result, nil
}

func appendVisible(out *InventoryPage, source InventoryPage, allowed []bool) {
	for index, accepted := range allowed {
		if !accepted {
			continue
		}
		if len(source.Files) != 0 {
			file := source.Files[index]
			// A visible child may have a parent with a separate source ACL.
			file.ParentID = ""
			out.Files = append(out.Files, file)
		} else {
			out.Tasks = append(out.Tasks, source.Tasks[index])
		}
	}
}

func (c *Center) allowedExternalInventory(ctx context.Context, query InventoryQuery, epoch int32, page InventoryPage) ([]bool, error) {
	targets := make([]authorization.Target, 0, len(page.Files)+len(page.Tasks))
	add := func(ref Ref, acl, content int32) {
		targets = append(targets, authorization.Target{
			SourceID: query.SystemID, DatasetID: query.DatasetID, ResourceID: ref.ResourceID,
			Action: "retrieve", ACLVersion: acl, ContentVersion: content, Epoch: epoch,
		})
	}
	for _, file := range page.Files {
		add(file.Ref, file.ACLVersion, file.ContentVersion)
	}
	for _, task := range page.Tasks {
		add(task.Ref, task.ACLVersion, task.ContentVersion)
	}
	allowed := make([]bool, 0, len(targets))
	for start := 0; start < len(targets); start += c.auth.BatchLimit() {
		end := min(start+c.auth.BatchLimit(), len(targets))
		decisions, err := c.auth.Batch(ctx, targets[start:end])
		if err != nil {
			return nil, err
		}
		for _, decision := range decisions {
			allowed = append(allowed, decision.Allowed)
		}
	}
	return allowed, nil
}

func (c *Center) UpdateFileACL(ctx context.Context, update FileACLUpdate, operation string) (InventoryFile, error) {
	if !c.enabled {
		return InventoryFile{}, denied()
	}
	if !identifier(update.ResourceID, 255) || update.Generation < 1 || update.SourceEpoch < 1 || update.ResourceEpoch < 1 {
		return InventoryFile{}, invalid()
	}
	if _, err := c.consoleScope(ctx, update.SystemID, update.DatasetID, operation, update.SourceEpoch); err != nil {
		return InventoryFile{}, err
	}
	repo, ok := c.repo.(ConsoleRepository)
	if !ok {
		return InventoryFile{}, unavailable()
	}
	return repo.UpdateFileACL(ctx, update, c.auth.ValidateIngestionSource)
}

func (c *Center) consoleScope(ctx context.Context, system, dataset, operation string, epoch int32) (int32, error) {
	if err := c.auth.RequireUserOperation(ctx, operation); err != nil {
		return 0, err
	}
	decision, err := c.auth.Check(ctx, authorization.Target{SourceID: system, DatasetID: dataset, Action: authorization.ActionManageKnowledge, Epoch: epoch})
	if err != nil {
		return 0, err
	}
	if !decision.Allowed {
		if decision.Reason == "RBAC_OR_EPOCH" && epoch != 0 {
			return 0, conflict()
		}
		return 0, denied()
	}
	return decision.Epoch, nil
}

func ConsoleFile(source authorization.Source, resource Resource, includeRules bool) InventoryFile {
	file := InventoryFile{Resource: resource, SourceEpoch: source.Epoch, InheritParent: true}
	var acl authorization.Resource
	if index := filePolicyIndex(source, resource); index >= 0 {
		acl = source.Resources[index]
		if includeRules {
			file.InheritParent = !acl.StopInheritance
			file.Rules = acl.Rules
		}
	}
	file.Editable = includeRules && source.Mode == "local" && source.Ingestion != nil &&
		source.Ingestion.PermissionMode == "platform_managed" &&
		(resource.Status == Ready || resource.Status == MetadataOnly || resource.Status == WaitingACL)
	return file
}

func ApplyFileACL(source *authorization.Source, resource *Resource, update FileACLUpdate) error {
	if !ConsoleFile(*source, *resource, true).Editable {
		return denied()
	}
	if resource.Generation != update.Generation || resource.SecurityEpoch != update.ResourceEpoch ||
		resource.SecurityEpoch == math.MaxInt32 || resource.ACLVersion == math.MaxInt32 {
		return conflict()
	}
	index := filePolicyIndex(*source, *resource)
	acl := authorization.Resource{ID: resource.ResourceID, DatasetID: resource.DatasetID, ParentID: resource.ParentID, Kind: resource.ResourceType}
	if index >= 0 {
		acl = source.Resources[index]
	}
	if resource.TaskID == "" || resource.ACLVersion != acl.ACLVersion {
		return conflict()
	}
	for _, rule := range update.Rules {
		if rule.Action == authorization.ActionManageKnowledge {
			return v1.ErrorInvalidAcl("knowledge console access is a dataset rule")
		}
	}
	if err := applyACL(source, &acl, &Permission{ACLVersion: resource.ACLVersion + 1,
		InheritParent: update.InheritParent, Entries: update.Rules}); err != nil {
		return err
	}
	resource.ACLVersion = acl.ACLVersion
	resource.SecurityEpoch++
	resource.PublishedRevisionID = ""
	acl.ContentVersion = max(1, resource.ContentVersion, acl.ContentVersion)
	acl.Active = resource.Status == MetadataOnly
	if index < 0 {
		source.Resources = append(source.Resources, acl)
	} else {
		source.Resources[index] = acl
	}
	return nil
}

func filePolicyIndex(source authorization.Source, resource Resource) int {
	return slices.IndexFunc(source.Resources, func(item authorization.Resource) bool {
		return item.DatasetID == resource.DatasetID && item.ID == resource.ResourceID
	})
}
