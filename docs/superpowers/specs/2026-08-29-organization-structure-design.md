# Organization Structure Design

## Background

Temperate already has database-backed users, roles, permissions, sessions, SSO,
audit logs, system settings, and service accounts. The next feature adds an
organization structure so administrators can model departments or teams and
assign users into that hierarchy.

This document is a planning artifact only. Implementation should begin after
review and approval.

## Goals

- Add organization unit management to the admin system.
- Store the organization tree in the database instead of source-code constants.
- Bootstrap a default root organization unit when the system starts.
- Place users under the root organization by default when no organization is
  selected.
- Let administrators create, edit, move, disable, and delete organization
  units with integrity checks.
- Let administrators assign users to an organization unit from user management
  and organization management flows.
- Protect organization APIs with the existing permission model.
- Record organization changes in audit logs.

## Non-Goals For The First Iteration

- Matrix organizations where one user belongs to multiple departments.
- Position/title management, reporting-line management, or employee lifecycle
  workflows.
- Organization-scoped role inheritance or permission isolation.
- External HR system synchronization.
- LDAP/SSO group-to-organization synchronization.

These can be added later without changing the first iteration data model if
the initial model keeps organization identity, hierarchy, and user membership
separate from auth-provider data.

## Data Model

Add an `auth_organization_units` table with these fields:

- `id`: primary key.
- `parent_id`: nullable self-reference. Root has no parent.
- `name`: required display name.
- `code`: optional stable code for integrations and imports.
- `description`: optional text.
- `sort_order`: integer for sibling ordering.
- `disabled`: hides or blocks new assignment when true.
- `system`: true for protected seed units such as root.
- `created_at` and `updated_at`.

Add `organization_unit_id` to `auth_users` as a nullable foreign key to
`auth_organization_units`.

The startup bootstrap creates one protected root organization unit. The
recommended display name is `Root`; localized labels should live in the
frontend i18n files, while the persisted row keeps a stable name/code such as
`root`. Existing users and newly created users without an explicit organization
unit are assigned to this root unit.

## Integrity Rules

- There must always be exactly one system root organization unit.
- The root organization unit cannot be deleted, disabled, or moved under
  another unit.
- Organization hierarchy cannot contain cycles.
- A unit cannot be deleted while it has child units.
- A unit cannot be deleted while users are assigned to it.
- Disabled units remain visible to administrators but cannot be selected for
  new user assignment.
- Moving a unit preserves all users already assigned to that unit.
- User creation and external-user upsert assign the root unit when no explicit
  organization unit is provided.

## Backend API

Add organization endpoints to `TemperateService`:

- `POST /v1/organizations`
- `GET /v1/organizations`
- `GET /v1/organizations/tree`
- `GET /v1/organizations/{id}`
- `PATCH /v1/organizations/{id}`
- `DELETE /v1/organizations/{id}`
- `PUT /v1/users/{user_id}/organization`

Suggested protobuf messages:

- `OrganizationUnit`
- `CreateOrganizationUnitRequest`
- `ListOrganizationUnitsRequest`
- `ListOrganizationUnitsReply`
- `ListOrganizationTreeReply`
- `UpdateOrganizationUnitRequest`
- `DeleteOrganizationUnitRequest`
- `AssignUserOrganizationRequest`

`User`, `CreateUserRequest`, `UpdateUserRequest`, and user list replies should
include organization fields so the frontend can show and update memberships
without extra per-row fetches.

## Permissions

Add a database module named `organizations` during bootstrap with these
permissions:

- `organizations:read`: list and view organization units.
- `organizations:write`: create, update, move, disable, delete organization
  units, and assign users to units.
- `organizations:grant`: allow assigning organization permissions to roles.

Operation-level permissions should map the organization API methods to the
existing operation authorization middleware. The `Admin` role continues to work
through `system:*`.

## Audit Logs

Organization operations should write audit log entries with:

- `resource_type`: `organization`
- `resource_name`: organization unit name or code
- `action`: create, update, move, disable, delete, assign-user
- `detail`: concise before/after summary without sensitive data

User organization assignment should be visible both as an organization event
and as user-management context where practical.

## Frontend Experience

Add an admin page at `/admin/organizations`.

The page should use the existing Ant Design management style:

- Left side: searchable organization tree.
- Right side: selected unit detail, direct users, and child-unit actions.
- Toolbar actions: create child, edit, move, disable/enable, delete, refresh.
- User assignment: allow changing a user's organization from the existing user
  create/edit forms, defaulting to root when no unit is selected.
- Navigation: add `组织架构 / Organization` under the management menu and guard
  it with `ListOrganizationUnits` or equivalent read permission.

The tree should keep stable dimensions and avoid layout jumps when expanding,
loading, or switching units.

## Data Flow

1. Backend bootstraps root organization and missing module permissions.
2. Existing users without `organization_unit_id` are backfilled to root.
3. Frontend loads organization tree for navigation and selection controls.
4. User create/update sends `organization_unit_id` only when selected; backend
   applies root as the default if omitted.
5. Organization mutations return the updated unit and trigger a tree refresh.

## Migration And Compatibility

- Ent schema migration adds the organization table and user foreign key.
- Backfill should be idempotent and safe to run on startup.
- Existing login, SSO, LDAP, and local user flows keep working.
- API clients that do not send organization fields continue to create users
  under root.
- Existing users remain valid and become members of root after backfill.

## Validation

Backend validation:

- Bootstrap creates root exactly once.
- Existing users are backfilled to root.
- Create, update, move, list, tree, delete, and assign APIs work.
- Cycle prevention rejects invalid moves.
- Delete protection rejects root, non-empty units, and units with users.
- User create and SSO/LDAP upsert default to root.
- Operation permissions protect organization endpoints.

Frontend validation:

- Organization page renders tree, detail, and user list states.
- User create/edit defaults to root and can select another enabled unit.
- Disabled units cannot be newly selected.
- Navigation visibility follows permissions.
- Chinese and English labels are present.

## Open Decisions

- Whether users should support multiple organization memberships in a later
  release. The first iteration assumes one primary organization per user.
- Whether organization codes are required by policy. The first iteration keeps
  them optional but unique when present.
- Whether deleting an empty non-root unit should hard-delete or soft-delete.
  The first iteration should hard-delete empty custom units and use disabling
  for historical retention.
