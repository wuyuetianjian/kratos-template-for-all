# Auth Permission Design

## Goals

The permission system is database-driven. Roles, permissions, modules, role
inheritance, and user-role bindings are stored in the database and managed by
APIs. Code must not hard-code business permission names.

System integrity rules are enforced in code:

- The default `admin` user cannot be deleted.
- The current authenticated user cannot delete itself.
- The default `Admin` role cannot be deleted.
- The `admin` user must keep the `Admin` role.
- Role inheritance cannot contain cycles.

## Default Bootstrap

On startup, the data layer ensures these records exist:

- Module: `system`
- Permission: `system:*`
- Role: `Admin`
- User: `admin`

`Admin` is the system administrator role and grants full read/write access. The
initial `admin` password is generated at startup when the default admin user is
created or when the previous initialization password has never been used and no
plaintext password is available in process memory. The password hash is stored
in the database; plaintext is only printed to logs and retained in process
memory until first successful login.

The frontend initialization page can call the unauthenticated
`GET /v1/auth/initial-password` endpoint. While the default admin initialization
password is unused and still available in the current process, the endpoint
returns `available=true`, `username=admin`, and the plaintext initialization
password. After the first successful admin login marks the initialization
password as used, the endpoint returns `available=false` and no password.

When `admin` logs in with the initialization password before it has been used,
the login response returns the plaintext initialization password and
`must_change_password=true`. After that login, the password is marked used and
is never returned again.

## Permission Levels

Permissions are modeled as `module + action`.

- Level 1: `Admin`, full access through `system:*`.
- Level 2: module administrator roles, such as `module:manage`.
- Level 3: module read-only and special function permissions, such as
  `module:read` or `module:special-action`.

The concrete module and action values are database data. API handlers and
middleware only evaluate stored permissions.

Module-level permission actions are system constants returned to the frontend
by `GET /v1/permissions/actions`:

- `read`: 可看模块
- `write`: 可编辑模块
- `grant`: 可分配此模块的读写

Modules and concrete permission records are still stored in the database. The
frontend uses these constants as selectable action options when creating module
permissions.

## Role Inheritance

Custom roles can inherit permissions from other roles. Effective permissions
are the union of:

- permissions directly assigned to the role;
- permissions assigned to inherited roles, recursively.

The role inheritance table stores parent-child relationships. A child role
inherits from a parent role. Before saving inheritance, the system validates
that the graph remains acyclic.

## User And Role Management

Administrators can manage users, roles, permissions, and role inheritance:

- Create, list, get, update, and delete users.
- Assign roles to users.
- Create, list, get, update, and delete roles.
- Assign permissions to roles.
- Set role inheritance.
- Create, list, get, update, and delete permissions.

Delete operations enforce system integrity rules even if the caller has broad
permissions.

## API Surface

Public endpoints:

- `POST /v1/auth/login`
- `GET /v1/auth/initial-password`
- `GET /v1/sso/login/{id}`
- `GET /v1/sso/callback/{id}`
- `GET /health`

LDAP authentication reuses `POST /v1/auth/login`. The backend first checks the
local user record and password; if the user is not found or the local password
check fails, it tries the enabled LDAP provider and upserts the LDAP user on
success. LDAP providers are not exposed as browser redirect SSO buttons on the
login page. Unexpected local user lookup errors are returned directly instead
of being treated as LDAP fallback conditions.

LDAP SSO configuration supports testing unsaved form values through
`POST /v1/sso/providers/test`. The endpoint uses the supplied LDAP config,
test username, and test password to verify authentication without saving the
provider or creating/updating a user. OAuth, OIDC, and SAML providers require
browser redirects and provider callbacks, so they do not support direct
username/password tests in the configuration form.

OIDC providers use the authorization code flow. The login endpoint builds the
provider authorization URL from OIDC discovery metadata and the callback URL
for the current browser origin. The callback exchanges the code, reads the
userinfo endpoint, upserts an `oidc` auth source user, creates a normal session,
and redirects back to the requested frontend URL with `sso_token`.

OIDC provider config fields map to a Keycloak OpenID Connect client as follows:

| Provider config field | Keycloak location |
|---|---|
| `client_id` | Client → Settings → **Client ID** |
| `client_secret` | Client → **Credentials → Client secret** (client authentication ON) |
| `issuer` | Realm issuer `http://<host>/realms/<realm>` (discovery at `/.well-known/openid-configuration`) |
| `scopes` | Client scopes (must include `openid`) |
| `pkce` | Client → Advanced → **PKCE Code Challenge Method** (`S256`) |
| `user_attr_username` / `user_attr_email` / `user_attr_name` | ID token / userinfo claims (`preferred_username`, `email`, `name`) |

SAML 2.0 providers use the same `GET /v1/sso/login/{id}` and
`/v1/sso/callback/{id}` endpoints; the login handler dispatches on provider
`type`. The login endpoint builds a signed `AuthnRequest` (HTTP-Redirect
binding) and the callback consumes the IdP's `SAMLResponse` (HTTP-POST binding),
verifies the assertion against the configured IdP certificate, upserts a `saml2`
auth source user, and redirects back with `sso_token`. See
[sso-saml-design.md](sso-saml-design.md) for provider config keys, request
signing, RelayState encoding, and IdP (Keycloak) setup.

Authenticated endpoints:

- `POST /v1/auth/change-password`
- `GET /v1/auth/me`
- `POST /v1/users`
- `GET /v1/users`
- `GET /v1/users/{id}`
- `PATCH /v1/users/{id}`
- `DELETE /v1/users/{id}`
- `POST /v1/users/{user_id}/reset-password`
- `PUT /v1/users/{user_id}/roles`
- `POST /v1/roles`
- `GET /v1/roles`
- `GET /v1/roles/{id}`
- `PATCH /v1/roles/{id}`
- `DELETE /v1/roles/{id}`
- `PUT /v1/roles/{role_id}/permissions`
- `PUT /v1/roles/{role_id}/inheritances`
- `POST /v1/permissions`
- `GET /v1/permissions`
- `GET /v1/permissions/actions`
- `PATCH /v1/permissions/{id}`
- `DELETE /v1/permissions/{id}`
- `POST /v1/sso/providers/test`

## Database Tables

Ent creates the permission tables under `internal/data/ent`:

- `auth_users`
- `auth_roles`
- `auth_modules`
- `auth_permissions`
- `auth_user_roles`
- `auth_role_permissions`
- `auth_role_parents`

`auth_role_parents` stores role inheritance. A role inherits permissions from every
parent role recursively.

## Configuring Permissions

Permission records are created through APIs and stored in the database. A
permission can target a specific Kratos operation with `operation`, for example:

```json
{
  "module": "users",
  "action": "manage",
  "operation": "/temperate.v1.TemperateService/CreateUser",
  "description": "Create users"
}
```

Wildcard operation prefixes are supported by storing an operation ending in
`*`, for example `/temperate.v1.TemperateService/*`. The seeded `Admin` role has
`system:*`, which allows all operations.

## Request Authorization

Authentication uses JWT. Login issues a JWT containing `user_id` and
`username`. Server middleware parses the token, loads the user and effective
permissions from the database, and authorizes the current operation.

Current-user self-service operations only require a valid authenticated user and
do not require role-granted operation permissions. This includes reading the
current profile, changing the current user's password, saving current-user theme
preferences, logout, and managing the current user's 2FA setup. Administrative
operations still require explicit operation permissions.

Administrators can reset passwords for local users through
`POST /v1/users/{user_id}/reset-password`. The backend generates a random
password, stores only its bcrypt hash, returns the plaintext password once in
the response, and never writes it to audit logs. LDAP users are rejected because
their password is owned by LDAP.

Public operations are code-level allowlisted:

- `Health`
- `Login`

All other operations require a valid token. Users with the `Admin` role or
`system:*` permission are allowed to call every operation. Other users must have
a permission whose `operation` matches the current Kratos operation or a
wildcard permission such as `<module>:*`.

## 2FA Audit Log Consistency

Two-factor authentication audit events must use the same structured detail
format as other admin and session operations:

- TOTP login verification is recorded as a `login` event on the `session`
  resource with browser, operating system, username, and a verification marker.
- 2FA setup, enable, disable, and administrator reset operations are recorded
  on the `user` resource with structured fields or before/after diffs.
- TOTP secrets, QR URLs, and one-time codes must never be written to audit log
  details.
- The frontend audit log page must provide labels for 2FA actions and fields,
  and must render details through the same popover/detail view used by other
  audit entries.

Validation should cover backend tests and the frontend production build.
