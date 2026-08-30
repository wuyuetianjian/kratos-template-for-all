# Session, Auth, and Role Fixes

## Scope

This change fixes two backend authorization defects and frontend lint blockers found during project review.

## Behavior

- Signed user JWTs must include an expiry. The expiry is controlled by `data.api.jwt_ttl`; when omitted it defaults to one hour.
- Session checks must reject requests when the token hash has no active session record. A missing or deleted session is not a valid login.
- Editing a user with an empty `role_ids` list must remove all non-protected role assignments instead of preserving the existing roles.
- Frontend hook code should satisfy the current React lint rules without changing visible behavior.

## Data and Config

- Add `data.api.jwt_ttl` to service configuration.
- No database schema migration is required.

## Validation

- Run backend unit tests with `go test ./...`.
- Run frontend lint and build with `npm run lint` and `npm run build`.
