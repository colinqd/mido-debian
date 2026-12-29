# ERCP v1 implementation plan

Status: M0/M1 and M2 pass Go 1.27.5 CI. M3 durable session coordination and local session administration pass run #79. Local CLI pairing passed run #58; authenticated runner/replay/checkpoint integration tests passed run #60. The receive-only CLI mailbox daemon and durable SMTP outbox worker are implemented. Automatic session-request/offer/answer orchestration, durable business-side-effect idempotency, RFC/cross-language conformance and provider interoperability remain open. Local approval now queues a signed/encrypted advisory status notification through the durable outbox. No real mailbox credentials used and no phone/runtime deployment performed.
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
- [x] XOAUTH2 SASL adapter and SMTP submission adapter: implicit TLS / STARTTLS, TLS-only XOAUTH2 and bounded ERCP MIME.
- [x] IMAP receiver adapter: TLS / STARTTLS, UIDVALIDITY + UID cursor, read-only bounded fetch, IDLE with polling fallback.
- [x] Local TLS IMAP and SMTP protocol integration tests pass on Go 1.27.5 CI.
- [x] Private atomic UID cursor checkpoint and at-least-once receiver runner library, wired to the receive-only CLI daemon.
- [x] Device identity prototype: Ed25519 signing key + X25519 HPKE recipient key, DeviceID/key fingerprints, private local persistence.
- [x] ERCP envelope prototype: RFC 9180 HPKE Base profile, Ed25519 signature, RFC 8785 JCS canonicalization, expiry/type/size checks.
- [x] Explicit peer trust store: pending import, independent fingerprint approval, trusted lookup and revocation.
- [x] Durable replay reservation cache keyed by sender DeviceID + message ID, with pending/completed state and restart recovery.
- [x] Authenticated handler library: untrusted header lookup -> trusted peer lookup -> signature/recipient/expiry verification -> durable replay reservation -> idempotent processor -> completion; email From is ignored.
- [x] Trust, replay and authenticated-handler tests pass Go 1.27.5 CI run #49, including pending-peer denial, explicit fingerprint approval, revocation, duplicate delivery, processor failure retry and restart recovery.
- [x] Local CLI pairing controls pass Go 1.27.5 CI run #54: identity init/show, peer import/approve/list/revoke, and public bundle duplicate/unknown JSON rejection.
- [x] Reciprocal two-device CLI pairing ceremony test passes Go 1.27.5 CI run #58.
- [ ] Disk-full and injected filesystem failure tests, and cross-process locking. Current stores assume one agent process per state directory.
- [ ] Durable business inbox/side-effect transaction and concrete idempotent processors. The CLI receiver currently persists coordination state only and has no outbound side effects.
- [x] Local CLI identity init/show and peer import/approve/list/revoke commands; imported peers stay pending until an independently verified fingerprint is supplied. Public-bundle import rejects symlinks, duplicate JSON properties, unknown fields and oversized files.
- [x] Reciprocal two-device pairing ceremony test: both peers import pending, approve the peer fingerprint, reload their stores and only then expose the counterpart as trusted (CI run #58).
- [x] Authenticated runner integration tests: repeated mail delivery dispatches a message once; processor failure leaves the UID cursor unchanged; restart reloads the same identity/trust/replay state and safely resumes a pending reservation (CI run #60).
- [ ] Real two-device fingerprint comparison over an independent authenticated channel and cross-language JCS/HPKE fixtures.
- [ ] Two-account end-to-end mailbox delivery and provider OAuth interoperability (Gmail, Microsoft 365/Outlook.com, generic IMAP/SMTP).
- [ ] Cross-language JCS/HPKE fixtures and RFC 9180 vectors; independent cryptographic review.

### Local identity and pairing commands

The CLI provides local key and peer administration, plus an opt-in receive-only mailbox command. It does not execute remote shell commands or open service forwarding:

\`mido-agent identity init --state-dir /var/lib/mido-agent\` creates or loads the local device identity and prints only its public bundle.

\`mido-agent identity show --state-dir /var/lib/mido-agent\` prints the existing public bundle; private keys remain in the protected identity file.

\`mido-agent peer import --state-dir /var/lib/mido-agent --bundle peer-public.json\` imports a public bundle as pending and prints its short authentication fingerprint. Compare that value over an independent authenticated channel before approval.

\`mido-agent peer approve --state-dir /var/lib/mido-agent --device-id DEVICE_ID --fingerprint FINGERPRINT\` approves only on an exact fingerprint match. \`peer list\` and \`peer revoke\` inspect and revoke local trust records. No mail can approve or revoke a peer.

### M3 — Session coordination prototype

- [x] Durable presence and session metadata store with strict JCS JSON, atomic replacement, 0700/0600 permissions, record limits, legal state-transition enforcement and SDP digest-only persistence.
- [x] Authenticated coordinator accepts only verified OpenedMessage values; local authorization is the only path from REQUESTED to AUTHORIZED, and approved services must be a subset of the request and local loopback allowlist.
- [x] CoordinatorProcessor adapter implements the authenticated handler processor interface and persists coordination state without executing network or shell actions.
- [x] `mail receive --config` wires IMAP receiver, protected credential-file source, UID cursor store, local identity/trust/replay stores, authenticated handler, coordinator processor and at-least-once runner. The command is receive-only; it does not send presence/SDP replies.
- [x] Session request idempotency, offer/answer sequencing, close transitions, remote status as advisory only, and tests for wrong peer, unapproved service, duplicate properties and SDP credential non-persistence.
- [x] Local CLI session list/approve/reject/close commands; approval requires a configured loopback target mapping and cannot grant services outside the request or local mapping.
- [x] Service target registry and strict config validation: literal loopback IP only (no hostnames, LAN/public/wildcard targets), valid TCP port, unique symbolic ID; empty target map is fail-closed by default.
- [x] Durable SMTP outbox with idempotent enqueue by ERCP message ID, strict message bounds, atomic 0600 persistence, lease/restart recovery, retry backoff and a sender worker. Delivery is at-least-once: a crash after SMTP acceptance but before the sent marker can produce a duplicate; inbound ERCP replay protection deduplicates message IDs.
- [x] Generate and enqueue signed/encrypted presence announcements and local-approval status notifications using explicit trusted-peer DeviceID-to-mailbox-address mappings. Local approval remains durable if notification enqueue fails; missing mappings are reported without rolling back authorization. Remote status remains advisory and cannot authorize a session.
- [ ] Generate and enqueue session-request, offer and answer messages, and automatically send pending-approval/rejection/close responses. SDP transport orchestration remains separate from mailbox delivery.
- [ ] Cross-language signaling vectors, crash/disk failure injection, two-process locking policy and WebRTC P2P integration.

M3 implementation and local session administration pass Go 1.27.5 CI run #79 (format, vet, race tests, govulncheck, build). The service-target registry and config integration pass Go 1.27.5 CI run #108; only literal loopback IP targets and explicit TCP ports are accepted. The CoordinatorProcessor adapter and its cancellation/persistence tests pass Go 1.27.5 CI run #116. The read-only IMAP receive command and protected credential-file source pass Go 1.27.5 CI run #124; credential file opens verify inode identity to reject path swaps (run #126). Runtime state directories are required to be absolute; this validation and regression test pass run #130. The SMTP outbox, restart-safe lease queue and worker pass Go 1.27.5 CI run #163 (format, vet, race tests, govulncheck and build). Peer mailbox mapping, outbound ERCP sealing and the explicit trusted-peer presence announcement command pass run #178 (same full CI stages). Presence announcement and local-approval status are the first outbound producers. CI run #185 validates status queueing, explicit peer mapping, trusted-peer lookup, formatting, vet, race tests, vulnerability scan and build. Automatic session-request/offer/answer orchestration remains unimplemented. No real mailbox credentials or handset deployment have been used.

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
- explicit `service_targets` mapping from symbolic IDs to literal loopback IPs and TCP ports; no target mapping is enabled by default;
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
- [x] Define security profile in ADR #002: Ed25519, RFC 9180 HPKE Base (X25519/HKDF-SHA256/AES-128-GCM), RFC 8785 JCS.
- [x] Implement local device identity generation/persistence and signed encrypted envelope prototype.
- [x] Implement pending/trusted/revoked peer records and durable sender/message-ID replay cache prototypes.
- [x] Trust/replay code and restart/processor-retry tests pass Go 1.27.5 CI run #49.
- [x] Local CLI peer import/approval/list/revocation commands with manually verified out-of-band fingerprint entry.
- [x] Automated reciprocal pairing ceremony over two independent state directories; the out-of-band fingerprint comparison is represented by the independently supplied approval code.
- [ ] Real device-to-device fingerprint verification ceremony and cross-language JCS/HPKE test vectors.
- [x] Authenticated handler library enforces verify -> trust -> recipient/expiry -> replay reservation -> processor -> completion.
- [x] Runner integration tests verify duplicate suppression, cursor hold on failure, and replay recovery after restart (CI run #60).
- [ ] Wire a durable idempotent business inbox and the handler/runner into production CLI with crash/disk-failure injection.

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

### M6 — signaling orchestration (current continuation)\n- [x] Queue an authenticated, signed/encrypted `authorized` status after a local session approval. The notification is advisory only; it cannot authorize the remote side.\n- [ ] Add pending-approval, rejected and closed status responses for inbound requests and local decisions.\n- [ ] Add durable outbound session-request, offer and answer producers with explicit session-state gating and crash-safe replay/idempotency behavior.\n- [ ] Complete two-agent mailbox integration tests using local test servers; no provider credentials.\n\n### M7 — mido deployment
- Cross-compile for handset's actual Debian architecture.
- systemd hardening, restart behavior, storage and memory limits reviewed.
- Deploy only after development-host integration tests pass and a separate device deployment plan is reviewed.

## 9. Open engineering decisions

- Confirm handset userspace architecture and available Go toolchain before selecting build target; do not infer solely from phone model.
- Go baseline 1.27.5 and the prototype IMAP dependency are pinned; re-evaluate the pre-stable go-imap/v2 dependency before production release.
- Obtain RFC 9180/RFC 8785 conformance evidence and independent review for the frozen prototype profile; do not change suites by peer negotiation.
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
