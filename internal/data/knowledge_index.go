package data

import (
	"context"
	"math"
	"reflect"
	"slices"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/knowledgeresource"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/knowledgevectorroute"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/knowledge"
)

func NewKnowledgeIndexRepo(data *Data) knowledge.IndexRepository {
	return &knowledgeRepo{client: data.sensitiveEnt}
}

func (r *knowledgeRepo) LoadRoute(ctx context.Context, scope knowledge.Scope) (knowledge.Route, error) {
	return vectorRoute(ctx, r.client, scope)
}

func vectorRoute(ctx context.Context, client *ent.Client, scope knowledge.Scope) (knowledge.Route, error) {
	row, err := client.KnowledgeVectorRoute.Get(ctx, scope.Key())
	if ent.IsNotFound(err) {
		return knowledge.Route{Scope: scope}, nil
	}
	if err != nil {
		return knowledge.Route{}, knowledgeError(err)
	}
	var route knowledge.Route
	if err := decodeState(row.State, &route); err != nil {
		return knowledge.Route{}, err
	}
	route.Revision, route.Scope = row.Revision, scope
	return route, nil
}

func (r *knowledgeRepo) SaveRoute(ctx context.Context, route knowledge.Route) error {
	return writeVectorRoute(ctx, r.client, route)
}

func writeVectorRoute(ctx context.Context, client *ent.Client, route knowledge.Route) error {
	if route.Revision == math.MaxInt32 {
		return changeConflict()
	}
	id, expected := route.Scope.Key(), route.Revision
	route.Revision++
	state, err := encodeState(route)
	if err != nil {
		return err
	}
	if expected == 0 {
		return knowledgeError(client.KnowledgeVectorRoute.Create().SetID(id).SetRevision(route.Revision).SetState(state).Exec(ctx))
	}
	updated, err := client.KnowledgeVectorRoute.Update().
		Where(knowledgevectorroute.IDEQ(id), knowledgevectorroute.RevisionEQ(expected)).
		SetRevision(route.Revision).SetState(state).Save(ctx)
	if err != nil {
		return knowledgeError(err)
	}
	if updated != 1 {
		return changeConflict()
	}
	return nil
}

func (r *knowledgeRepo) Resources(ctx context.Context, scope knowledge.Scope, limit int) ([]knowledge.Resource, error) {
	return indexedResources(ctx, r.client, scope, limit)
}

func indexedResources(ctx context.Context, client *ent.Client, scope knowledge.Scope, limit int) ([]knowledge.Resource, error) {
	rows, err := client.KnowledgeResource.Query().Where(knowledgeresource.SourceID(scope.Source),
		knowledgeresource.DatasetID(scope.Dataset)).Order(knowledgeresource.ByID()).Limit(limit + 1).All(ctx)
	if err != nil {
		return nil, knowledgeError(err)
	}
	if len(rows) > limit {
		return nil, v1.ErrorAuthorizationUnavailable("dataset exceeds the configured index scope limit")
	}
	resources := make([]knowledge.Resource, 0, len(rows))
	for _, row := range rows {
		var resource knowledge.Resource
		if err := decodeState(row.State, &resource); err != nil {
			return nil, err
		}
		resources = append(resources, resource)
	}
	return resources, nil
}

func (r *knowledgeRepo) Resource(ctx context.Context, ref knowledge.Ref) (knowledge.Resource, error) {
	resource, exists, err := resourceRow(ctx, r.client, ref)
	if err == nil && !exists {
		err = v1.ErrorResourceNotFound("resource not found")
	}
	return resource, err
}

func (r *knowledgeRepo) Revision(ctx context.Context, ref knowledge.Ref, id string) (knowledge.Revision, error) {
	return indexedRevision(ctx, r.client, ref, id)
}

func indexedRevision(ctx context.Context, client *ent.Client, ref knowledge.Ref, id string) (knowledge.Revision, error) {
	row, err := client.KnowledgeRevision.Get(ctx, id)
	if err != nil {
		return knowledge.Revision{}, knowledgeError(err)
	}
	if row.SourceID != ref.SystemID || row.DatasetID != ref.DatasetID {
		return knowledge.Revision{}, v1.ErrorResourceNotFound("resource revision not found")
	}
	var revision knowledge.Revision
	if err := decodeState(row.State, &revision); err != nil {
		return knowledge.Revision{}, err
	}
	return revision, nil
}

func (r *knowledgeRepo) PublishIndex(ctx context.Context, scope knowledge.Scope, index knowledge.Index, expected knowledge.Resource,
	job knowledge.IndexJob, actor, uploader knowledge.Access, validate knowledge.PolicyValidator) error {
	return r.tx(ctx, func(client *ent.Client) error {
		if err := activeKnowledgeAccount(ctx, client, uploader); err != nil {
			return err
		}
		pub := job.Publication
		source, err := knowledgeFence(ctx, client, actor, scope.Source)
		if err != nil {
			return err
		}
		route, err := vectorRoute(ctx, client, scope)
		if err != nil {
			return err
		}
		active := route.Active != nil && *route.Active == index
		if !active && (route.Target == nil || *route.Target != index) {
			return changeConflict()
		}
		current, exists, err := resourceRow(ctx, client, expected.Ref)
		if err != nil {
			return err
		}
		if !exists || !knowledge.SameResource(current, expected) || !pub.Current(current) {
			return changeConflict()
		}
		if err := validateAncestors(ctx, client, source, current.Ref); err != nil {
			return err
		}
		if current.Publications == nil {
			current.Publications = make(map[string]knowledge.Publication)
		}
		if old, ok := current.Publications[pub.IndexName]; ok && !reflect.DeepEqual(old, pub) {
			current.Obsolete = append(current.Obsolete, old)
		}
		current.Publications[pub.IndexName] = pub
		if active {
			if err := publishResource(ctx, client, &source, &current, pub); err != nil {
				return err
			}
			if err := commitSource(ctx, client, source, validate); err != nil {
				return err
			}
		}
		if err := discardIndexJob(ctx, client, job); err != nil {
			return err
		}
		return saveResource(ctx, client, current, true)
	})
}

func publishResource(ctx context.Context, client *ent.Client, source *authorization.Source, current *knowledge.Resource, pub knowledge.Publication) error {
	pos := slices.IndexFunc(source.Resources, func(item authorization.Resource) bool {
		return item.DatasetID == current.DatasetID && item.ID == current.ResourceID
	})
	if pos < 0 || source.Resources[pos].ContentVersion != pub.ContentVersion || source.Resources[pos].ACLVersion != pub.ACLVersion ||
		source.Resources[pos].ParentID != current.ParentID {
		return changeConflict()
	}
	if !slices.ContainsFunc(source.Datasets, func(d authorization.Dataset) bool { return d.ID == current.DatasetID && d.Enabled }) {
		return changeConflict()
	}
	source.Resources[pos].Active = true
	current.PublishedRevisionID = current.RevisionID
	if current.IndexVersion == math.MaxInt32 {
		return changeConflict()
	}
	current.IndexVersion++
	task, exists, err := taskRow(ctx, client, current.TaskID)
	if err != nil {
		return err
	}
	if exists && (task.Status == knowledge.Ready || task.Status == knowledge.Published) {
		task.Status, task.IndexVersion = knowledge.Published, current.IndexVersion
		return saveTask(ctx, client, task)
	}
	return nil
}

func (r *knowledgeRepo) ActivateIndex(ctx context.Context, route knowledge.Route, limit int, validate knowledge.PolicyValidator) error {
	return r.tx(ctx, func(client *ent.Client) error {
		sourceRow, err := client.AuthorizationSource.Get(ctx, route.Scope.Source)
		if err != nil {
			return knowledgeError(err)
		}
		source, err := sourceFence(ctx, client, route.Scope.Source, sourceRow.Epoch)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(source.Datasets, func(d authorization.Dataset) bool { return d.ID == route.Scope.Dataset && d.Enabled }) {
			return changeConflict()
		}
		resources, err := indexedResources(ctx, client, route.Scope, limit)
		if err != nil {
			return err
		}
		collection := route.Target.Name(route.Scope)
		for _, resource := range resources {
			if resource.Status != knowledge.Ready {
				continue
			}
			revision, err := indexedRevision(ctx, client, resource.Ref, resource.RevisionID)
			if err != nil {
				return err
			}
			if !knowledge.AllowedDocument(route.Scope, revision.Document.Classification, revision.Document.ModelPolicyID) {
				continue
			}
			pub := resource.Publications[collection]
			if !pub.Current(resource) {
				return changeConflict()
			}
			if err := validateAncestors(ctx, client, source, resource.Ref); err != nil {
				return err
			}
			if err := publishResource(ctx, client, &source, &resource, pub); err != nil {
				return err
			}
			if err := saveResource(ctx, client, resource, true); err != nil {
				return err
			}
		}
		route.Previous, route.Active, route.Target = route.Active, route.Target, nil
		if err := writeVectorRoute(ctx, client, route); err != nil {
			return err
		}
		return commitSource(ctx, client, source, validate)
	})
}

func (r *knowledgeRepo) ForgetPublication(ctx context.Context, expected knowledge.Resource, pub knowledge.Publication) error {
	return r.tx(ctx, func(client *ent.Client) error {
		source, err := client.AuthorizationSource.Get(ctx, expected.SystemID)
		if err != nil {
			return knowledgeError(err)
		}
		if _, err := sourceFence(ctx, client, expected.SystemID, source.Epoch); err != nil {
			return err
		}
		current, exists, err := resourceRow(ctx, client, expected.Ref)
		if err != nil || !exists {
			return err
		}
		if reflect.DeepEqual(current.Publications[pub.IndexName], pub) {
			delete(current.Publications, pub.IndexName)
		}
		current.Obsolete = slices.DeleteFunc(current.Obsolete, func(old knowledge.Publication) bool {
			return reflect.DeepEqual(old, pub)
		})
		return saveResource(ctx, client, current, true)
	})
}
