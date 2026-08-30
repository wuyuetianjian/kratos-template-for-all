# Organization Leader Management

## Scope

Support department leaders and per-user direct manager overrides for the user
and organization management workflow.

## Requirements

- Each organization unit can have one leader user.
- Each user can optionally set a direct manager user.
- A user's effective leader is resolved in this order:
  1. The user's direct manager override, when set.
  2. The user's organization leader, when the user is not that leader.
  3. The nearest ancestor organization leader, when the user is the current
     organization leader or the current organization has no usable leader.
- Effective leader resolution must avoid returning the user as their own leader.
- Organization create and update APIs accept `leader_user_id`.
- User create and update APIs accept `manager_user_id`.
- User and organization API responses include both leader/manager ids and
  embedded user summaries needed by the admin UI.

## Validation

- Generated API and ent code must match the schema/proto changes.
- Backend tests must cover effective leader resolution for normal members,
  department leaders, ancestor department leaders, and explicit manager
  overrides.
- Frontend build and lint must pass after adding organization leader and user
  manager controls.
