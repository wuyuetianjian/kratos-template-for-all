package data

import (
	"context"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/data/ent/systemsetting"
)

const organizationExternalManagedKey = "organization_external_managed"

func organizationExternalManaged(ctx context.Context, client *ent.Client) (bool, error) {
	setting, err := client.SystemSetting.Query().Where(systemsetting.Key(organizationExternalManagedKey)).Only(ctx)
	if ent.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return setting.Value == "true", nil
}

func organizationLockedError() error {
	return errors.Conflict("ORGANIZATION_EXTERNALLY_MANAGED", "organization structure is managed by an external system")
}

func (r *authRepo) requireLocalOrganization(ctx context.Context) error {
	locked, err := organizationExternalManaged(ctx, r.data.WriteEnt)
	if err != nil {
		return err
	}
	if locked {
		return organizationLockedError()
	}
	return nil
}

// manualOrganizationAssignment returns zero when the request does not need to write a membership.
func (r *authRepo) manualOrganizationAssignment(ctx context.Context, userID, organizationID int64) (int64, error) {
	if organizationID <= 0 {
		return 0, nil
	}
	locked, err := organizationExternalManaged(ctx, r.data.WriteEnt)
	if err != nil {
		return 0, err
	}
	if !locked {
		return organizationID, nil
	}
	if userID > 0 {
		user, err := r.data.WriteEnt.User.Get(ctx, int(userID))
		if ent.IsNotFound(err) {
			return 0, errors.NotFound(bizReasonNotFound, "user not found")
		}
		if err != nil {
			return 0, err
		}
		if int64(intPtrValue(user.OrganizationUnitID)) == organizationID {
			return 0, nil
		}
	}
	return 0, organizationLockedError()
}
