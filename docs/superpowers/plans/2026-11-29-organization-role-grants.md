# Department Role Grants Implementation Plan

**Goal:** Make department membership grant roles within the configured department scope.

**Architecture:** Store department grants separately from personal scopes. Resolve current membership during authorization and limit inherited permissions to operations with explicit organization checks. Expose direct grants in the existing organization workspace.

**Tech stack:** Kratos, Protobuf, Ent, React, Ant Design.

**Spec:** [Department role grants](../specs/2026-11-29-organization-role-grants-design.md)

- [x] Add a repository regression test for exact membership, descendant membership, transfers, revocation, and system operations.
- [x] Add the Ent grant schema and department grant repository, including validation and deletion protection.
- [x] Add list, set, and revoke endpoints with a global permission check and audit logging.
- [x] Enforce organization boundaries on supported reads and expose only the corresponding operation names to the signed-in UI.
- [x] Add the department grant editor to the organization workspace and update both languages of each README.
- [x] Run backend tests and frontend build and lint. Verify generated artifacts and review the diff for scope bypasses.
