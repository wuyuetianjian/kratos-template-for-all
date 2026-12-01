package authorization

import (
	"context"
	"encoding/json"
	"math"
	"reflect"
	"slices"
	"time"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
)

func (c *Center) GetSource(ctx context.Context, id string) (Source, error) {
	if _, err := c.admin(ctx, readSourceOperation); err != nil {
		return Source{}, err
	}
	if !sourceID(id) {
		return Source{}, invalidPolicy()
	}
	return c.repo.Source(ctx, id)
}

func (c *Center) PutSource(ctx context.Context, id string, expected int32, source Source) (Source, error) {
	actor, err := c.admin(ctx, manageSourceOperation)
	if err != nil {
		return Source{}, err
	}
	if !sourceID(id) || (source.ID != "" && source.ID != id) || expected < 0 || expected == math.MaxInt32 {
		return Source{}, invalidPolicy()
	}
	source.ID, source.Epoch = id, expected+1
	if !c.sourceModeValid(source) {
		return Source{}, invalidPolicy()
	}
	if !c.policySize(source) {
		return Source{}, v1.ErrorPayloadTooLarge("authorization policy is too large")
	}
	if expected > 0 {
		previous, err := c.repo.Source(ctx, id)
		if err != nil {
			return Source{}, err
		}
		if previous.Epoch != expected {
			return Source{}, conflict()
		}
		if previous.Mode != source.Mode || previous.IdentityDomain != source.IdentityDomain || previous.ProviderID != source.ProviderID {
			return Source{}, invalidPolicy()
		}
		source.Directory = previous.Directory
		if previous.Ingestion != nil && !sameIngestionPolicy(previous.Ingestion, source.Ingestion) {
			return Source{}, invalidPolicy()
		}
		if err := retainVersions(&source, previous); err != nil {
			return Source{}, err
		}
	}
	if !c.policySize(source) {
		return Source{}, v1.ErrorPayloadTooLarge("authorization policy including tombstones is too large")
	}
	if _, err := compile(source); err != nil {
		return Source{}, err
	}
	if err := c.repo.SaveSource(ctx, source, expected, actor); err != nil {
		return Source{}, err
	}
	c.invalidate(source.ID)
	return source, nil
}

func (c *Center) sourceModeValid(source Source) bool {
	switch source.Mode {
	case "local":
		return source.IdentityDomain == "" && source.ProviderID == "" && source.PolicyVersion == ""
	case "live":
		return identifier(source.IdentityDomain) && identifier(source.PolicyVersion) && c.providers[source.ProviderID] != nil
	case "simulated":
		return c.simulate && identifier(source.IdentityDomain) && identifier(source.PolicyVersion) && source.ProviderID == ""
	default:
		return false
	}
}

func (c *Center) policySize(source Source) bool {
	data, err := json.Marshal(source)
	return err == nil && len(data) <= c.maxPolicy
}

func retainVersions(next *Source, old Source) error {
	datasets := make(map[string]bool, len(next.Datasets))
	for _, dataset := range next.Datasets {
		datasets[dataset.ID] = true
	}
	for _, dataset := range old.Datasets {
		if !datasets[dataset.ID] {
			dataset.Enabled = false
			next.Datasets = append(next.Datasets, dataset)
		}
	}
	resources := make(map[resourceKey]Resource, len(next.Resources))
	for _, resource := range next.Resources {
		resources[resourceKey{resource.DatasetID, resource.ID}] = resource
	}
	for _, before := range old.Resources {
		after, exists := resources[resourceKey{before.DatasetID, before.ID}]
		if !exists {
			before.Active = false
			next.Resources = append(next.Resources, before)
			continue
		}
		if after.Kind != before.Kind || after.ContentVersion < before.ContentVersion || after.ACLVersion < before.ACLVersion ||
			(!before.Active && after.Active && after.ContentVersion <= before.ContentVersion) {
			return conflict()
		}
		if (after.ParentID != before.ParentID || after.StopInheritance != before.StopInheritance ||
			after.Active != before.Active || !reflect.DeepEqual(after.Rules, before.Rules)) && after.ACLVersion == before.ACLVersion {
			return conflict()
		}
	}
	return nil
}

func (c *Center) Submit(ctx context.Context, binding Binding) (Binding, int32, error) {
	actor, err := c.admin(ctx, submitIdentityOperation)
	if err != nil {
		return Binding{}, 0, err
	}
	if !sourceID(binding.SourceID) || binding.UserID <= 0 || binding.Version < 0 || binding.Version == math.MaxInt32 ||
		!identifier(binding.Subject) || !identifier(binding.EvidenceRef) || len(binding.Groups) > c.maxBatch ||
		slices.ContainsFunc(binding.Groups, func(group string) bool { return !identifier(group) }) {
		return Binding{}, 0, v1.ErrorInvalidPayload("invalid identity proof")
	}
	source, err := c.repo.Source(ctx, binding.SourceID)
	if err != nil {
		return Binding{}, 0, err
	}
	if source.Mode == "local" || !c.sourceModeValid(source) {
		return Binding{}, 0, invalidPolicy()
	}
	active, err := c.repo.ActiveUser(ctx, binding.UserID)
	if err != nil || !active {
		return Binding{}, 0, v1.ErrorResourceNotFound("active platform user not found")
	}
	binding.Groups = slices.Clone(binding.Groups)
	slices.Sort(binding.Groups)
	binding.Groups = slices.Compact(binding.Groups)
	previousVersion := binding.Version
	binding.Version++
	binding.Status, binding.SubmittedBy, binding.ReviewedBy = StatusPending, actor.ID, 0
	return c.saveBinding(ctx, source, binding, previousVersion, actor)
}

func (c *Center) GetIdentity(ctx context.Context, id string, userID int64) (Binding, int32, error) {
	if _, err := c.admin(ctx, readIdentityOperation); err != nil {
		return Binding{}, 0, err
	}
	if !sourceID(id) || userID < 1 {
		return Binding{}, 0, v1.ErrorInvalidPayload("invalid identity reference")
	}
	epoch, err := c.repo.Epoch(ctx, id)
	if err != nil {
		return Binding{}, 0, err
	}
	binding, err := c.repo.Binding(ctx, id, userID)
	if err != nil {
		return Binding{}, 0, err
	}
	if current, err := c.repo.Epoch(ctx, id); err != nil || current != epoch {
		return Binding{}, 0, conflict()
	}
	return binding, epoch, nil
}

func (c *Center) Review(ctx context.Context, sourceIDValue string, userID int64, version int32, status string) (Binding, int32, error) {
	actor, err := c.admin(ctx, reviewIdentityOperation)
	if err != nil {
		return Binding{}, 0, err
	}
	if !sourceID(sourceIDValue) || userID <= 0 || version < 1 || version == math.MaxInt32 ||
		(status != StatusVerified && status != StatusRevoked) {
		return Binding{}, 0, v1.ErrorInvalidPayload("invalid identity review")
	}
	source, err := c.repo.Source(ctx, sourceIDValue)
	if err != nil {
		return Binding{}, 0, err
	}
	binding, err := c.repo.Binding(ctx, sourceIDValue, userID)
	if err != nil {
		return Binding{}, 0, err
	}
	if binding.Version != version {
		return Binding{}, 0, conflict()
	}
	if status == StatusVerified {
		if binding.Status != StatusPending || binding.SubmittedBy == actor.ID ||
			!source.Enabled || !c.sourceModeValid(source) {
			return Binding{}, 0, v1.ErrorSourceAccessDenied("independent identity verification required")
		}
		active, err := c.repo.ActiveUser(ctx, binding.UserID)
		if err != nil || !active {
			return Binding{}, 0, v1.ErrorSourceAccessDenied("active platform user required")
		}
	}
	binding.Version++
	binding.Status = status
	binding.VerifiedUntil = time.Time{}
	if status == StatusVerified {
		binding.VerifiedUntil = time.Now().Add(c.identityTTL)
		if source.Directory != nil {
			binding.DirectoryVersion = source.Directory.IdentityVersion
		}
		if source.EffectiveBinding(binding).Status != StatusVerified {
			return Binding{}, 0, v1.ErrorSourceAccessDenied("active external directory identity required")
		}
	}
	binding.ReviewedBy = actor.ID
	return c.saveBinding(ctx, source, binding, version, actor)
}

func (c *Center) saveBinding(ctx context.Context, source Source, binding Binding, version int32, actor Actor) (Binding, int32, error) {
	if source.Epoch == math.MaxInt32 {
		return Binding{}, 0, conflict()
	}
	if err := c.repo.SaveBinding(ctx, binding, version, source.Epoch, actor); err != nil {
		return Binding{}, 0, err
	}
	c.invalidate(source.ID)
	return binding, source.Epoch + 1, nil
}

func conflict() error { return v1.ErrorVersionConflict("refresh authorization version") }

const SourcePolicyPageSize = 50

type sourcePolicyCatalog interface {
	SourceIDs(context.Context, string, int) ([]string, error)
}

func (c *Center) ListSourcePolicies(ctx context.Context, after string) ([]string, string, error) {
	if _, err := c.admin(ctx, readSourceOperation); err != nil {
		return nil, "", err
	}
	if err := c.RequireUserOperation(ctx, v1.OperationAuthorizationServiceListSourcePolicies); err != nil {
		return nil, "", err
	}
	if after != "" && !sourceID(after) {
		return nil, "", invalidPolicy()
	}
	catalog, ok := c.repo.(sourcePolicyCatalog)
	if !ok {
		return nil, "", unavailable()
	}
	items, err := catalog.SourceIDs(ctx, after, SourcePolicyPageSize+1)
	if err != nil {
		return nil, "", err
	}
	if len(items) > SourcePolicyPageSize {
		items = items[:SourcePolicyPageSize]
		return items, items[len(items)-1], nil
	}
	return items, "", nil
}
