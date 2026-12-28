# ERCP implementation ADR 001 — Go dependency strategy

Status: accepted; IMAP dependency pinned in go.mod at v2.0.0-beta.10. Mailbox adapters remain prototype code; production readiness and provider interoperability are not established.
Date: 2026-12-28

## Context

The mido agent must run on Debian 13 and later on the Redmi Note 4X, while supporting provider-neutral email transport, OAuth2 SASL XOAUTH2, IMAP IDLE/UID fetch, and WebRTC ICE/DataChannel. The core protocol must not depend on a particular mailbox vendor.

## Decisions

### Go baseline
- Keep the Go module at Go 1.27.5 for CI and development.
- Confirm the handset's actual GOARCH and installed toolchain before choosing the final cross-compile target. Do not assume architecture based only on the SoC.

### IMAP
- Prototype against github.com/emersion/go-imap/v2 at the exact v2.0.0-beta.10 release, isolated under internal/mailbox/imap.
- Reason: the v2 package exposes an IMAP4rev2 client, UID-oriented operations and built-in IDLE command support. The module is explicitly pre-stable; pin the exact version, keep it behind the provider adapter, and do not expose its types outside that package.
- Before production deployment, run interoperability tests against Gmail, Outlook.com, Microsoft 365 and a generic IMAP server. If beta instability or compatibility defects are found, evaluate stable v1.2.1 or another maintained implementation; do not silently upgrade major versions.
- IDLE is an optimization only. UIDVALIDITY + UID reconciliation remains authoritative and must recover after disconnects, IDLE timeouts and mailbox resets.
- The prototype limits each fetch to 100 messages by default and scans only the newest 500 messages after UIDVALIDITY changes. ERCP message expiry and replay checks remain separate protocol responsibilities.

### SMTP and OAuth
- Use Go's standard net/smtp client initially, behind internal/mailbox/smtp; implement SASL XOAUTH2 Auth using a token-source interface rather than embedding provider OAuth code in the transport.
- The emersion/go-sasl package implements OAUTHBEARER but not XOAUTH2. Since Gmail and Microsoft protocol documentation specifies XOAUTH2, use the small locally tested XOAUTH2 SASL adapter in internal/mailbox/auth for both IMAP and SMTP rather than silently substituting OAUTHBEARER. This adapter only formats SASL frames; it does not acquire or persist tokens.
- Always use TLS and explicit dial/command deadlines. Never permit plaintext authentication.
- Gmail and Microsoft OAuth authorization/token acquisition remain separate provider onboarding concerns. Gmail IMAP/SMTP uses SASL XOAUTH2 and the mail.google.com scope. Microsoft 365/Outlook.com uses Entra OAuth and protocol-specific IMAP.AccessAsUser.All / SMTP.Send scopes.
- Generic IMAP/SMTP servers may use app-specific passwords only where the provider supports them. No assumption that ordinary account passwords are accepted.

### WebRTC
- For the first P2P prototype, use github.com/pion/webrtc/v4 pinned to stable v4.2.23, not the v5 release-candidate line.
- Pion is pure Go for PeerConnection/DataChannel and supports ICE, STUN, TURN and ICE restart. Keep it behind internal/transport so a future major upgrade does not affect ERCP or service-proxy code.
- The mailbox transport exchanges complete SDP in v1. Pion's gathering-complete event must be awaited before producing the email offer/answer. Trickle ICE over email is explicitly out of scope.

### Dependency hygiene
- Pin exact versions in go.mod and commit go.sum.
- Review license, Go version requirements, transitive dependencies and maintenance status before adding each dependency.
- CI runs pinned govulncheck v1.11.0 against the Go packages.
- No dependency may log authentication payloads, mailbox bodies, SDP or tokens by default.

## Consequences

- The first IMAP adapter uses a pre-stable major version but is isolated and version-pinned. This is a deliberate prototype trade-off, not a claim of production stability. HPKE uses the Go standard library in Go 1.27.5 and adds no external HPKE dependency.
- Provider OAuth flows must be implemented and tested separately; the IMAP/SMTP transport only consumes short-lived access tokens.
- Pion v4 is selected for stability; v5 can be evaluated after it reaches a stable release and the project has interop coverage.
- M0 remains dependency-light. The IMAP dependency is now included with the M1 adapter; Pion remains deferred to M4.

## References

- emersion/go-imap v2 package and release: https://pkg.go.dev/github.com/emersion/go-imap/v2
- emersion/go-imap v2 imapclient IDLE API: https://pkg.go.dev/github.com/emersion/go-imap/v2/imapclient
- stable go-imap v1.2.1 package: https://pkg.go.dev/github.com/emersion/go-imap
- Gmail OAuth2 XOAUTH2: https://developers.google.com/workspace/gmail/imap/xoauth2-protocol
- Microsoft OAuth2 for IMAP/SMTP: https://learn.microsoft.com/en-us/exchange/client-developer/legacy-protocols/how-to-authenticate-an-imap-pop-smtp-application-by-using-oauth
- Pion WebRTC stable v4.2.23: https://pkg.go.dev/github.com/pion/webrtc/v4@v4.2.23
- Pion WebRTC v5 prerelease status: https://pkg.go.dev/github.com/pion/webrtc/v5
