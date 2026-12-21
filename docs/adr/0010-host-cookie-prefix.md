# 0010. Session cookies use the __Host- prefix

Status: Accepted
Date: 2026-12-20

## Context

The browser signs in through a backend-for-frontend (BFF). Tokens stay on the server. The browser holds only an opaque session cookie.

RFC 10017 (August 2026, BCP 212, OAuth 2.0 for browser-based apps) recommends the BFF pattern. It recommends cookies with `Secure`, `HttpOnly` and `SameSite=Strict`. It recommends a custom request header as CSRF defense. It suggests the `__Host-Http-` prefix.

## Decision

- The session cookie is `__Host-keelson_session` with `Secure`, `HttpOnly`, `SameSite=Strict` and `Path=/`.
- The sign-in binding cookie is `__Host-keelson_login` with `SameSite=Lax`, because it must survive the redirect back from the identity provider.
- We use `__Host-` and not `__Host-Http-`, because more browsers support it.
- Unsafe session requests need the header `X-CSRF-Protection: 1`. `http.CrossOriginProtection` is the first check.
- The server stores the SHA-256 hash of the session token. Sessions end after 8 h idle or 7 d in total.
- Sign-in uses the OIDC code flow with PKCE S256, state and nonce.

## Consequences

- JavaScript cannot read the session cookie.
- A cross-site form cannot send the CSRF header.
- Move to `__Host-Http-` when browser support is wide. That change needs a new ADR.

## Alternatives

- Tokens in browser storage. Rejected: any XSS reads them.
- `__Host-Http-` now. Rejected for browser support.

## Sources

- RFC 10017, OAuth 2.0 for Browser-Based Applications (BCP 212)
- https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Headers/Set-Cookie#cookie_prefixes
