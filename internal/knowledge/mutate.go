package knowledge

import (
	"math"
	"reflect"
	"slices"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
)

func Apply(source *authorization.Source, previous Resource, exists bool, m Mutation, refID string, actor Access) (Resource, *Revision, error) {
	policy := source.Ingestion
	if policy == nil {
		return Resource{}, nil, denied()
	}
	index := slices.IndexFunc(source.Resources, func(r authorization.Resource) bool {
		return r.DatasetID == m.Source.DatasetID && r.ID == m.Source.ResourceID
	})
	acl := authorization.Resource{ID: m.Source.ResourceID, DatasetID: m.Source.DatasetID, ParentID: m.Source.ParentID, Kind: m.Source.ResourceType}
	if index >= 0 {
		acl = source.Resources[index]
	}
	if acl.Kind != m.Source.ResourceType {
		return Resource{}, nil, conflict()
	}
	result := previous
	if !exists {
		if m.Generation != 1 || m.Recreate || m.Kind == Move {
			return Resource{}, nil, conflict()
		}
		result = Resource{Ref: m.Source, Generation: 1, ACLVersion: acl.ACLVersion, Status: WaitingACL}
		result.ParentID = acl.ParentID
	} else {
		if m.EventVersion <= previous.EventVersion || previous.SecurityEpoch == math.MaxInt32 {
			return Resource{}, nil, conflict()
		}
		switch previous.Status {
		case Deleted:
			if m.Kind == Delete && m.Generation == previous.Generation && !m.Recreate {
				break
			}
			if !policy.AllowRecreate || !m.Recreate || m.Generation != previous.Generation+1 || previous.Generation == math.MaxInt32 ||
				m.Kind != Ingest || m.Permission == nil || m.Permission.ReuseExisting || m.Permission.ACLVersion <= acl.ACLVersion {
				return Resource{}, nil, conflict()
			}
			result.Generation = m.Generation
			result.RevisionID = ""
			result.PublishedRevisionID = ""
		case Revoked:
			if m.Generation != previous.Generation {
				return Resource{}, nil, conflict()
			}
			if m.Kind != Revoke && m.Kind != Delete {
				if !(policy.AllowRecreate && m.Recreate && m.Kind == ReplaceACL) {
					return Resource{}, nil, conflict()
				}
			}
		default:
			if m.Generation != previous.Generation || m.Recreate {
				return Resource{}, nil, conflict()
			}
		}
	}
	result.SecurityEpoch++
	result.EventVersion = m.EventVersion
	result.EventDigest = MutationDigest(m)
	result.TaskID = refID
	result.PublishedRevisionID = ""
	if m.Kind != Move && m.Source.ParentID != "" && m.Source.ParentID != result.ParentID {
		return Resource{}, nil, v1.ErrorInvalidPayload("use the move operation to change parents")
	}
	var revision *Revision
	switch m.Kind {
	case Ingest:
		d := *m.Document
		if authorization.ClassificationRank(d.Classification) < authorization.ClassificationRank(policy.MinClassification) {
			return Resource{}, nil, denied()
		}
		content := []byte(d.Content)
		d.Content = ""
		digest := Digest(d)
		currentContent := max(previous.ContentVersion, acl.ContentVersion)
		if m.Recreate && d.ContentVersion <= currentContent ||
			(d.ContentVersion <= acl.ContentVersion && previous.ContentDigest == "" && acl.Active) ||
			d.ContentVersion < currentContent || (d.ContentVersion == previous.ContentVersion && previous.ContentDigest != "" && previous.ContentDigest != digest) {
			return Resource{}, nil, conflict()
		}
		if m.Permission != nil {
			if err := applyACL(source, &acl, m.Permission); err != nil {
				return Resource{}, nil, err
			}
		} else if exists {
			return Resource{}, nil, v1.ErrorInvalidAcl("content updates require an exact ACL reference or replacement")
		}
		if result.RevisionID == "" || d.ContentVersion > previous.ContentVersion {
			result.RevisionID = refID
			revision = &Revision{ID: refID, Document: d, Body: content, Uploader: actor}
		}
		result.ContentVersion = d.ContentVersion
		result.ContentDigest = digest
		result.ResourceURL = m.Source.ResourceURL
		result.Status = Pending
		if acl.ACLVersion == 0 || m.Permission == nil {
			result.Status = WaitingACL
		}
	case ReplaceACL, Move:
		if m.Permission == nil || m.Permission.ReuseExisting || m.Permission.ACLVersion <= acl.ACLVersion {
			return Resource{}, nil, conflict()
		}
		if err := applyACL(source, &acl, m.Permission); err != nil {
			return Resource{}, nil, err
		}
		result.Status = WaitingACL
		if result.RevisionID != "" {
			result.Status = Pending
		}
		if acl.Kind == "directory" && result.RevisionID == "" {
			if m.ReferenceVersion > 0 && m.ReferenceVersion < result.ContentVersion {
				return Resource{}, nil, conflict()
			}
			result.ContentVersion = max(1, result.ContentVersion, m.ReferenceVersion)
			result.Status = MetadataOnly
		}
		if m.Kind == Move {
			result.ParentID = *m.NewParentID
			acl.ParentID = result.ParentID
		}
	case Revoke:
		if m.Permission == nil || m.Permission.ACLVersion <= acl.ACLVersion || m.Permission.ReuseExisting || len(m.Permission.Entries) != 0 ||
			(m.Permission.Mode != "" && m.Permission.Mode != policy.PermissionMode) {
			return Resource{}, nil, conflict()
		}
		acl.ACLVersion = m.Permission.ACLVersion
		result.Status = Revoked
	case Delete:
		if m.Permission != nil {
			return Resource{}, nil, invalid()
		}
		result.Status = Deleted
		result.RevisionID = ""
	default:
		return Resource{}, nil, invalid()
	}
	result.ACLVersion = acl.ACLVersion
	acl.ContentVersion = max(1, result.ContentVersion, acl.ContentVersion)
	// Keep ACL version positive for staged resources. Zero remains the
	// knowledge-layer marker that no ACL has been accepted yet.
	if acl.ACLVersion == 0 {
		if m.Kind != Delete && index < 0 && result.Status == WaitingACL {
			return result, revision, nil
		}
		acl.ACLVersion = 1
	}
	acl.Active = result.Status == MetadataOnly
	if index < 0 {
		source.Resources = append(source.Resources, acl)
	} else {
		source.Resources[index] = acl
	}
	source.SimulatedGrants = slices.DeleteFunc(source.SimulatedGrants, func(g authorization.SimulatedGrant) bool {
		return g.DatasetID == acl.DatasetID && g.ResourceID == acl.ID && (g.ACLVersion != acl.ACLVersion || g.ContentVersion != acl.ContentVersion)
	})
	return result, revision, nil
}

func applyACL(source *authorization.Source, acl *authorization.Resource, p *Permission) error {
	if p.Mode != "" && p.Mode != source.Ingestion.PermissionMode {
		return v1.ErrorInvalidAcl("permission mode differs from source policy")
	}
	if p.ReuseExisting {
		if p.ACLVersion < 1 || p.ACLVersion != acl.ACLVersion || len(p.Entries) > 0 || p.InheritParent {
			return v1.ErrorInvalidAcl("existing ACL version must match exactly")
		}
		return nil
	}
	if p.ACLVersion < 1 || p.ACLVersion < acl.ACLVersion {
		return conflict()
	}
	if p.ACLVersion == acl.ACLVersion && (!reflect.DeepEqual(p.Entries, acl.Rules) || acl.StopInheritance == p.InheritParent) {
		return conflict()
	}
	if source.Ingestion.PermissionMode == "live_authorization" && len(p.Entries) > 0 {
		return v1.ErrorInvalidAcl("live authorization uses the registered provider")
	}
	acl.ACLVersion = p.ACLVersion
	acl.StopInheritance = !p.InheritParent
	acl.Rules = p.Entries
	return nil
}

func conflict() error { return v1.ErrorVersionConflict("refresh source resource versions") }
