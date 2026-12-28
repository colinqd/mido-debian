# ERCP v1 implementation plan

Status: M0 complete; M1 transport adapters, local TLS IMAP/SMTP protocol integration tests, secure UID checkpoint storage, and an at-least-once receive runner are implemented and pass Go 1.27.5 CI. M2 identity and encrypted-envelope prototypes are now present; pairing, replay persistence, and runtime handler integration remain incomplete. Provider interoperability, two-account end-to-end delivery, OAuth onboarding, and CLI service wiring remain open. No real mailbox credentials used and no runtime code deployed.
Branch: design/signaling-ddns-network-architecture
Baseline: email-rendezvous-p2p-reverse-access.md and email-rendezvous-protocol-v1.md

## 1. Scope of the first software increment

Build a development-host prototype that can:
1. Load non-secret configuration and secrets from environment/systemd credentials.
2. Generate or load a device identity without exposing private key material.
3. Connect to one configured IMAP/SMTP mailbox using a provider adapter.
4. Parse, validate, deduplicate, and persist ERCP envelopes.
5. Exchange signed test messages between two separately provisioned test identities.
6. Report mailbox connectivity and protocol state without printing message bodies or credentials.

The first increment does not attempt P2P networking, arbitrary service forwarding, Android integration, or deployment to the handset. Those require the mailbox and identity foundation to pass tests first.

## 2. Current implementation status

- [x] Go M0 scaffold, strict configuration validation, provider-neutral mailbox interfaces, session state machine and loopback-only service allow-list.
- [x] XOAUTH2 SASL frame adapter with token redaction and TLS-only SMTP auth wrapper.
- [x] SMTP submission adapter: implicit TLS / STARTTLS, XOAUTH2 or provider-issued app password, bounded ERCP v1 JSON/MIME payload.
- [x] IMAP receive adapter: implicit TLS / STARTTLS, XOAUTH2 or provider-issued app password, readonly mailbox access, UIDVALIDITY + UID cursor, bounded UID batches, BODY.PEEK[] and bounded MIME parsing.
- [x] IMAP IDLE notifications with periodic poll fallback; IDLE is not treated as the durable cursor.
- [x] Local TLS IMAP and SMTP protocol integration tests, secure UID checkpoint storage, and at-least-once receive runner library.
- [ ] Two-mailbox end-to-end delivery, reconnect/failure injection, and real-provider interoperability; no provider support claim until tested.
- [ ] Gmail and Microsoft OAuth onboarding, token refresh, and protected local secret storage.
- [ ] Wire adapters into the long-running CLI service behind verified pairing/signature/replay handling; inbound actions remain disabled.

## 3. Proposed repository layout

cmd/mido-agent/              CLI entry point
internal/config/             validated non-secret configuration
internal/identity/           device ID and key lifecycle
internal/ercp/               envelope schema, canonicalization, validation
internal/mailbox/            provider-neutral interfaces and message model
internal/mailbox/imap/       IMAP IDLE + UID polling adapter
internal/mailbox/smtp/       SMTP submission adapter
internal/store/              local state, dedupe and replay cache
internal/session/             session state machine
internal/transport/           future ICE/WebRTC abstraction
internal/relay/               future TURN/relay abstraction
deploy/systemd/              units and hardening examples
docs/                         architecture and protocol documents

Keep packages small and provider-specific behavior behind interfaces. No credentials, test mailbox addresses, real device IDs, or private keys belong in committed fixtures.

## 4. Configuration model

The current non-secret configuration is strict JSON (`config.example.json`); unknown fields and trailing JSON values are rejected. Non-secret configuration:
- device label and generated DeviceID reference;
- IMAP host, port, TLS mode, mailbox folder;
- SMTP host, port, TLS mode, sender identity;
- authentication mode (oauth2 or service-supported app password);
- trusted peer public-key references and allowed service IDs;
- polling fallback minimum/maximum interval;
- message size, MIME depth, and session lifetime limits;
- structured log level and state directory.

Secrets are injected at runtime: OAuth access/refresh tokens or app password; private identity key; optional provider-specific client secret.
Preferred production injection: systemd credentials or root-owned files with restrictive permissions. Environment variables may be used in local development only if not captured in logs or process diagnostics. Never commit real .env files.

## 5. Interfaces before adapters

Define interfaces first so provider changes do not alter protocol/session code. The implementation splits Receiver and Sender to support separate accounts or providers. Cursor must account for IMAP UIDVALIDITY and UID, not sequence numbers. All message handling must be idempotent by message_id and nonce.

Define additional boundaries: IdentityStore; EnvelopeCodec; StateStore; PeerAuthorizer; PeerTransport; RelayProvider. The transport and relay interfaces are future phases, not M0 dependencies.

## 6. Security requirements

- Do not implement custom cryptographic primitives or invent a signature encoding.
- Canonicalization and HPKE/AEAD suite are frozen in security ADR 002 for the prototype; independent cryptographic review and conformance vectors remain mandatory before production use.
- Reject oversized messages before parsing; cap MIME nesting, attachment size, JSON depth and field lengths.
- Verify sender signature against an already-paired key before accepting payload commands.
- Bind signature to protocol version, sender, recipient, message type, message_id, session_id, created_at and expires_at.
- Persist replay/deduplication state before acknowledging a command.
- Treat From, Reply-To, display name, subject and routing headers as untrusted metadata.
- Redact OAuth tokens, passwords, message bodies, SDP and private keys from logs.
- Do not permit arbitrary destination IP/port forwarding. Services are symbolic IDs mapped to local allowlisted targets.
- Do not expose administrative HTTP endpoints on LAN or WAN by default.

## 7. Test strategy

Unit tests: configuration validation and secret redaction; envelope schema and limits; signature success/failure and recipient mismatch; expired/future messages and clock skew; duplicate message_id and nonce replay; MIME multipart parsing; IMAP UIDVALIDITY reset and cursor recovery; session transition legality; service allowlist enforcement.

Integration tests with a local test mail server: IMAP TLS login, IDLE notification, reconnect and UID polling fallback; SMTP submission and delivery to a second test mailbox; duplicate, delayed, reordered and malformed messages; provider authentication failure and temporary errors.

Network tests (later phase): IPv4-only, IPv6-only and dual-stack; same LAN, endpoint-independent NAT, symmetric NAT, double NAT and UDP blocked; ICE direct and relay selected pairs; P2P survival after mailbox connection closes; Wi-Fi address change and ICE restart.

No real credentials in CI. Initial CI should use a disposable local mail server. Integration credentials, if ever needed, must be repository Actions secrets and must not be printed.

## 8. Milestones and exit criteria

### M0 — Repository scaffold
- [x] Add package layout, module, config example and CI checks.
- [x] Go test, vet, formatting and build checks pass in GitHub Actions.
- [x] No mailbox credentials committed.

### M1 — Mailbox transport
- [x] Provider-neutral interface and SMTP/IMAP transport adapters implemented as development prototypes.
- [x] Local TLS IMAP and SMTP protocol integration tests pass on Go 1.27.5 CI; IMAP tests cover UIDVALIDITY reset and repeat polling.
- [x] Atomic cursor checkpoint store and at-least-once receiver runner library pass race tests; the runner is not yet enabled by the CLI.
- [ ] Two-mailbox end-to-end test and provider interoperability (Gmail, Outlook.com/Microsoft 365, generic IMAP/SMTP).
- [ ] Provider-specific Gmail and Microsoft OAuth onboarding, token refresh, and protected local secret storage.
- [ ] Wire adapters into the long-running CLI service behind an authenticated ERCP handler; keep inbound actions disabled until M2 pairing/signature/replay checks exist.

### M2 — ERCP identity and envelope
- [x] Security ADR 002 approved; fixed Ed25519 + RFC 9180 HPKE suite and RFC 8785 JCS profile documented.
- [x] Device identity key generation/loading, public-bundle validation, key fingerprints, and private file permissions implemented.
- [x] Signed/encrypted ERCP envelope Seal/Open prototype with sender trust input, metadata binding, expiry, and tamper tests.
- [ ] Explicit peer trust store, out-of-band pairing approval, key rotation/revocation.
- [ ] Durable replay cache, duplicate message ID rejection, and crash-safe action/checkpoint transaction semantics.
- [ ] RFC 9180 and RFC 8785 conformance vectors plus cross-language interoperability fixtures.
- [ ] Wire verified envelope handling into mailbox runner; keep all actions disabled until trust and replay checks are complete.

### M3 — Presence and session coordination
- Two test agents exchange presence, request, offer, answer and status messages.
- Delayed/duplicate/out-of-order delivery is handled deterministically.

### M4 — P2P data plane
- WebRTC ICE and DataChannel connection between two test hosts.
- TCP proxy only to allowlisted services.
- Report selected address family and direct/relay path.

### M5 — Relay fallback
- Relay adapter tested against an available provider and quota policy.
- No-provider and quota-exhaustion states fail closed and report accurately.

### M6 — mido deployment
- Cross-compile for handset's actual Debian architecture.
- systemd hardening, restart behavior, storage and memory limits reviewed.
- Deploy only after development-host integration tests pass and a separate device deployment plan is reviewed.

## 9. Open engineering decisions

- Confirm handset userspace architecture and available Go toolchain before selecting build target; do not infer solely from phone model.
- Go baseline 1.27.5 and the prototype IMAP dependency are pinned; re-evaluate the pre-stable go-imap/v2 dependency before production release.
- Select and document exact HPKE implementation and suite; illustrative primitive list is not a frozen cryptographic specification.
- Determine one mailbox per device versus dedicated shared coordination mailbox; per-device accounts are safer for credential isolation.
- Evaluate whether email-only SDP exchange has acceptable setup latency. If not, retain email for discovery/pairing and add a separate real-time signaling channel.
- Select a third-party STUN service for testing; STUN is not a relay and cannot guarantee connectivity.
- Select TURN provider only after testing actual free-tier limits and service terms.

## 10. Non-goals for M0/M1

- No DNSPod DDNS or split-horizon DNS requirement.
- No public domain requirement.
- No VPS purchase or self-hosted relay.
- No kernel, watchdog, extlinux or boot changes.
- No arbitrary LAN pivoting, SOCKS proxy, unrestricted port forwarding or root command execution.
- No claim that P2P works through every NAT or that a free relay is permanently available.
