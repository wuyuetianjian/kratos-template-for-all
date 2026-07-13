# Cross-Origin SSO Design

## Scope

Temperate must support a production deployment where the browser loads the
frontend and calls the backend directly on a different origin. The frontend
does not proxy `/v1` requests to the backend.

This change covers browser CORS, OIDC and SAML callback URLs, trusted frontend
redirects, SSO logout redirects, administration hints, configuration, and
automated validation. It retains the current Bearer token authentication and
SSO token handoff behavior.

## Deployment Model

- The frontend has its own public origin, for example
  `https://app.example.com`.
- The backend has its own public origin, for example
  `https://api.example.com`.
- `apiBaseUrl` points the frontend directly at the backend origin.
- OIDC redirect URIs and SAML ACS/SLO endpoints use the backend public origin.
- Successful login, forbidden-account handling, and post-logout navigation
  return the browser only to a configured trusted frontend origin.

## Backend Configuration

Extend `server.http` with:

- `public_url`: the externally reachable backend origin. It is used to build
  OIDC/SAML callback and SLO URLs and avoids relying on an internal request
  host rewritten by a load balancer.
- `allowed_origins`: the exact trusted frontend origins. These values drive
  both browser CORS responses and validation of application redirect URIs.

Origins must be absolute HTTP(S) origins with no userinfo, query, fragment, or
non-root path. Values are normalized by removing a trailing slash. Production
deployments should set both fields explicitly. If `public_url` is empty, the
backend may fall back to the forwarded request origin for compatibility. An
empty `allowed_origins` list does not enable wildcard cross-origin access.

## Request and Redirect Flow

1. The frontend constructs the login endpoint from `apiBaseUrl` and sends only
   its final application `redirect_uri`; it no longer sends
   `callback_origin`.
2. The backend verifies that the absolute `redirect_uri` origin exactly
   matches one of `allowed_origins`.
3. The backend builds the OIDC callback or SAML ACS URL from `public_url` and
   sends that URL to the identity provider.
4. The identity provider returns to the backend callback URL.
5. After successful authentication, the backend redirects to the previously
   validated frontend URI with the existing `sso_token` handoff.
6. Forbidden-user and SSO logout flows apply the same trusted-origin
   validation. Invalid redirect targets are rejected or replaced by a safe
   configured frontend fallback; they never receive a token.

The signed OIDC state continues to bind the validated frontend redirect and
backend callback. SAML RelayState carries only a redirect that was validated
at login. SAML callback processing must derive its ACS URL from the backend
public origin rather than from RelayState.

## CORS Behavior

For an `Origin` that exactly matches `allowed_origins`, the HTTP server returns:

- `Access-Control-Allow-Origin` with that exact origin;
- `Vary: Origin`;
- allowed methods needed by the API, including `GET`, `POST`, `PUT`, `PATCH`,
  `DELETE`, and `OPTIONS`;
- allowed headers including `Authorization`, `Content-Type`, and `Accept`;
- a bounded preflight cache duration.

Valid preflight requests receive a no-content response. Requests from unknown
origins receive no CORS permission headers. Credentials are not enabled
because authentication uses an explicit Bearer token instead of cookies.

## Frontend Changes

- Build `/v1/sso/login/{id}` against `apiBaseUrl`.
- Remove `callback_origin` from the login query.
- Keep the post-login `redirect_uri` on `window.location.origin`.
- Display IdP callback URLs using the origin of `apiBaseUrl`, not the frontend
  origin.
- Fail clearly when the callback hint cannot derive an absolute backend origin
  in a direct-cross-origin production configuration.

No `withCredentials` option is required because the client sends Bearer tokens
in the `Authorization` header.

## Error Handling and Security

- Reject malformed `public_url` and configured origins during server startup
  where feasible.
- Reject login redirects whose origin is not explicitly trusted.
- Do not accept request-provided callback origins.
- Ensure frontend and backend origin comparisons include scheme, hostname, and
  port and do not use suffix or substring matching.
- Keep tokens out of untrusted redirects. Replacing the current query-token
  handoff with a one-time exchange code is a separate hardening change and is
  outside this request.

## Validation

Backend tests cover:

- allowed and denied CORS preflight requests;
- exact-origin matching, including scheme and port mismatches;
- callback URLs built from `public_url`;
- rejection of attacker-controlled redirect and callback origins;
- OIDC, SAML, forbidden-user, and SLO redirect behavior.

Frontend validation covers:

- production build and lint/type checks;
- login URLs using the backend base URL without `callback_origin`;
- callback hints using the backend public origin.

The backend test suite and frontend build must pass. English and Chinese
README files in both repositories will document the direct cross-origin
deployment variables and the IdP callback URL.
