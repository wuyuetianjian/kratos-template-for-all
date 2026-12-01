package data

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strconv"
	"time"

	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/authorization"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/biz"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/authorizationsource"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/externalidentity"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/knowledgeresource"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/serviceaccount"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/user"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/knowledge"
)

type authorizationRepo struct {
	client   *ent.Client
	sessions *biz.UseCase
}

func NewAuthorizationRepo(data *Data, sessions *biz.UseCase) authorization.Repository {
	return &authorizationRepo{client: data.sensitiveEnt, sessions: sessions}
}

func (r *authorizationRepo) Actor(ctx context.Context, auth *biz.AuthContext) (authorization.Actor, error) {
	actor := authorization.Actor{ID: auth.UserID, ServiceAccount: auth.IsServiceAccount}
	var direct []*ent.Role
	var err error
	if actor.ServiceAccount {
		account, err := r.client.ServiceAccount.Query().Where(
			serviceaccount.IDEQ(int(actor.ID)), serviceaccount.TokenHashEQ(auth.CredentialHash), serviceaccount.Disabled(false),
		).Only(ctx)
		if err != nil || (account.ExpiresAt != nil && !account.ExpiresAt.After(time.Now())) {
			return authorization.Actor{}, v1.ErrorUnauthenticated("service account is unavailable")
		}
		actor.Username = "svc:" + account.Name
		direct, err = account.QueryRoles().All(ctx)
		if err != nil {
			return authorization.Actor{}, policyStoreError(err)
		}
	} else {
		actor.SessionID, err = r.sessions.ValidateSessionActor(ctx, actor.ID, auth.CredentialHash)
		if err != nil {
			return authorization.Actor{}, v1.ErrorUnauthenticated("session is unavailable")
		}
		person, err := r.client.User.Query().Where(user.IDEQ(int(actor.ID)), user.Disabled(false)).Only(ctx)
		if err != nil {
			return authorization.Actor{}, v1.ErrorUnauthenticated("active user required")
		}
		actor.Username = person.Username
		actor.Organization, actor.Ancestors, err = r.organization(ctx, person.OrganizationUnitID)
		if err != nil {
			return authorization.Actor{}, err
		}
		direct, err = person.QueryRoles().All(ctx)
		if err != nil {
			return authorization.Actor{}, policyStoreError(err)
		}
	}
	// A department-scoped assignment does not confer global AI RBAC.
	primary := &Data{ReadEnt: r.client, WriteEnt: r.client}
	visited := make(map[int]struct{})
	permissions := make(map[int]biz.Permission)
	for _, role := range direct {
		if err := collectRolePermissions(ctx, primary, role, visited, permissions, &actor.Roles); err != nil {
			return authorization.Actor{}, policyStoreError(err)
		}
	}
	for _, permission := range permissions {
		actor.Permissions = append(actor.Permissions, permission)
	}
	return actor, nil
}

func (r *authorizationRepo) organization(ctx context.Context, id *int) (int64, []int64, error) {
	if id == nil {
		return 0, nil, nil
	}
	var chain []int64
	seen := make(map[int]bool)
	for cursor := id; cursor != nil; {
		if len(chain) == 128 || seen[*cursor] {
			return 0, nil, policyStoreError(nil)
		}
		seen[*cursor] = true
		node, err := r.client.OrganizationUnit.Get(ctx, *cursor)
		if err != nil {
			return 0, nil, policyStoreError(err)
		}
		if node.Disabled {
			return 0, nil, nil
		}
		chain = append(chain, int64(node.ID))
		cursor = node.ParentID
	}
	return chain[0], chain[1:], nil
}

func (r *authorizationRepo) ActiveUser(ctx context.Context, id int64) (bool, error) {
	return r.client.User.Query().Where(user.IDEQ(int(id)), user.Disabled(false)).Exist(ctx)
}

func (r *authorizationRepo) Epoch(ctx context.Context, id string) (int32, error) {
	epoch, err := r.client.AuthorizationSource.Query().Where(authorizationsource.IDEQ(id)).
		Select(authorizationsource.FieldEpoch).Int(ctx)
	if err != nil || epoch <= 0 {
		return 0, policyStoreError(err)
	}
	return int32(epoch), nil
}

func (r *authorizationRepo) Source(ctx context.Context, id string) (authorization.Source, error) {
	row, err := r.client.AuthorizationSource.Get(ctx, id)
	if err != nil {
		return authorization.Source{}, policyStoreError(err)
	}
	var policy authorization.Source
	if json.Unmarshal(row.Policy, &policy) != nil || policy.ID != id {
		return authorization.Source{}, policyStoreError(nil)
	}
	policy.Epoch = row.Epoch
	return policy, nil
}

func (r *authorizationRepo) Binding(ctx context.Context, id string, userID int64) (authorization.Binding, error) {
	row, err := r.client.ExternalIdentity.Query().Where(
		externalidentity.SourceID(id), externalidentity.UserID(userID),
	).Only(ctx)
	if err != nil {
		return authorization.Binding{}, policyStoreError(err)
	}
	var binding authorization.Binding
	if json.Unmarshal(row.Binding, &binding) != nil || binding.SourceID != id ||
		binding.UserID != userID || binding.Version != row.Version {
		return authorization.Binding{}, policyStoreError(nil)
	}
	return binding, nil
}

func (r *authorizationRepo) SaveSource(ctx context.Context, policy authorization.Source, expected int32, actor authorization.Actor) error {
	encoded, err := json.Marshal(policy)
	if err != nil {
		return policyStoreError(err)
	}
	return r.transaction(ctx, func(client *ent.Client) error {
		var previous authorization.Source
		if expected != 0 {
			row, err := client.AuthorizationSource.Get(ctx, policy.ID)
			if err != nil {
				return policyStoreError(err)
			}
			if err := json.Unmarshal(row.Policy, &previous); err != nil {
				return policyStoreError(err)
			}
		}
		if expected == 0 {
			if err := client.AuthorizationSource.Create().SetID(policy.ID).SetEpoch(policy.Epoch).SetPolicy(encoded).Exec(ctx); err != nil {
				return policyStoreError(err)
			}
		} else {
			count, err := client.AuthorizationSource.Update().
				Where(authorizationsource.IDEQ(policy.ID), authorizationsource.Epoch(expected)).
				SetEpoch(policy.Epoch).SetPolicy(encoded).Save(ctx)
			if err != nil {
				return policyStoreError(err)
			}
			if count != 1 {
				return v1.ErrorVersionConflict("refresh source policy epoch")
			}
		}
		existing := make(map[string]authorization.Resource, len(previous.Resources))
		for _, resource := range previous.Resources {
			key := knowledge.ResourceKey(knowledge.Ref{SystemID: policy.ID, DatasetID: resource.DatasetID, ResourceID: resource.ID})
			existing[key] = resource
		}
		var changed []string
		for _, resource := range policy.Resources {
			key := knowledge.ResourceKey(knowledge.Ref{SystemID: policy.ID, DatasetID: resource.DatasetID, ResourceID: resource.ID})
			if !reflect.DeepEqual(existing[key], resource) {
				changed = append(changed, key)
			}
		}
		// The source epoch is fenced above. Only the indexing publication path may activate ingested resources.
		for start := 0; start < len(changed); start += 500 {
			published, err := client.KnowledgeResource.Query().Where(knowledgeresource.IDIn(changed[start:min(len(changed), start+500)]...)).Exist(ctx)
			if err != nil {
				return policyStoreError(err)
			}
			if published {
				return v1.ErrorInvalidSourcePolicy("managed resource ACL and lifecycle changes must use Knowledge Gateway")
			}
		}
		return savePolicyAudit(ctx, client, actor, policy.ID, "update_authorization_policy", "", policy.Epoch)
	})
}

func (r *authorizationRepo) SaveBinding(ctx context.Context, binding authorization.Binding, previous, epoch int32, actor authorization.Actor) error {
	encoded, err := json.Marshal(binding)
	if err != nil {
		return policyStoreError(err)
	}
	digest := sha256.Sum256([]byte(binding.Subject))
	hash := hex.EncodeToString(digest[:])
	return r.transaction(ctx, func(client *ent.Client) error {
		count, err := client.AuthorizationSource.Update().
			Where(authorizationsource.IDEQ(binding.SourceID), authorizationsource.Epoch(epoch)).
			AddEpoch(1).Save(ctx)
		if err != nil {
			return policyStoreError(err)
		}
		if count != 1 {
			return v1.ErrorVersionConflict("refresh source policy epoch")
		}
		if previous == 0 {
			err = client.ExternalIdentity.Create().SetSourceID(binding.SourceID).SetUserID(binding.UserID).
				SetVersion(binding.Version).SetSubjectHash(hash).SetBinding(encoded).Exec(ctx)
			if err != nil {
				return policyStoreError(err)
			}
		} else {
			update := client.ExternalIdentity.Update().Where(
				externalidentity.SourceID(binding.SourceID), externalidentity.UserID(binding.UserID), externalidentity.Version(previous),
			).SetVersion(binding.Version).SetBinding(encoded)
			if binding.Status == authorization.StatusRevoked {
				update.ClearSubjectHash()
			} else {
				update.SetSubjectHash(hash)
			}
			count, err = update.Save(ctx)
			if err != nil {
				return policyStoreError(err)
			}
			if count != 1 {
				return v1.ErrorVersionConflict("refresh external identity version")
			}
		}
		return savePolicyAudit(ctx, client, actor, binding.SourceID, "update_external_identity",
			strconv.FormatInt(binding.UserID, 10)+":"+binding.Status, epoch+1)
	})
}

func (r *authorizationRepo) transaction(ctx context.Context, run func(*ent.Client) error) error {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return policyStoreError(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := run(tx.Client()); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return policyStoreError(err)
	}
	return nil
}

func savePolicyAudit(ctx context.Context, client *ent.Client, actor authorization.Actor, source, action, state string, epoch int32) error {
	detail, _ := json.Marshal(struct {
		Epoch int32  `json:"epoch"`
		State string `json:"state,omitempty"`
	}{epoch, state})
	err := client.AuditLog.Create().SetUserID(actor.ID).SetUsername(actor.Username).
		SetAction(action).SetResourceType("ai_authorization").SetResourceName(source).SetDetail(string(detail)).Exec(ctx)
	if err != nil {
		return policyStoreError(err)
	}
	return nil
}

func policyStoreError(err error) error {
	if ent.IsConstraintError(err) {
		return v1.ErrorVersionConflict("authorization state changed or subject is already bound")
	}
	if ent.IsNotFound(err) {
		return v1.ErrorResourceNotFound("authorization resource not found")
	}
	return v1.ErrorAuthorizationUnavailable("authorization storage unavailable")
}

func (r *authorizationRepo) SourceIDs(ctx context.Context, after string, limit int) ([]string, error) {
	ids, err := r.client.AuthorizationSource.Query().Where(authorizationsource.IDGT(after)).
		Order(authorizationsource.ByID()).Limit(limit).IDs(ctx)
	if err != nil {
		return nil, v1.ErrorAuthorizationUnavailable("source catalog unavailable")
	}
	return ids, nil
}
