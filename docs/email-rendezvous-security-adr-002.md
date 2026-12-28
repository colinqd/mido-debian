# ERCP Security ADR 002 — device identity and signed encrypted envelopes

Status: accepted for M2 prototype implementation; interoperability and independent security review remain required.
Date: 2026-12-28

## Decision summary

Use distinct long-term keys for device authentication and message confidentiality:
- Ed25519 signing keypair for message origin authentication and integrity.
- X25519 HPKE recipient keypair for message confidentiality.
- RFC 9180 HPKE Base mode with DHKEM(X25519, HKDF-SHA256), HKDF-SHA256, and AES-128-GCM.
- RFC 8785 JSON Canonicalization Scheme (JCS) for platform-independent signature and AAD bytes.
- The Go standard library `crypto/hpke` API, requiring Go 1.26 or newer; project baseline is raised to Go 1.27.5.
- Pairing/trust is explicit and out-of-band. An email address, From header, display name, subject, or a self-asserted key in an email is never sufficient to establish trust.

This ADR selects protocol components; it does not claim that the implementation has undergone an external cryptographic audit.

## 1. Identity model

Each device has two independent keypairs:
1. Ed25519 signing keypair.
2. X25519 HPKE recipient keypair.

The stable DeviceID is derived from a domain-separated SHA-256 digest over the canonical public-key bundle:
`SHA-256("mido-ercp-device-id-v1\0" || Ed25519PublicKey || X25519PublicKey)`.

The wire DeviceID is `mido1-` followed by unpadded base32 of the full 32-byte digest. Key IDs are SHA-256 fingerprints of the corresponding public key, encoded as unpadded base64url. The public bundle contains protocol version, DeviceID, Ed25519 public key, X25519 public key, and both key IDs.

Private keys are never included in public bundles, mailbox messages, logs, issue comments, or CI artifacts. The prototype stores a local identity file under an absolute state directory with directory mode 0700 and file mode 0600, strict size/version checks, and atomic creation that never overwrites an existing identity. This protects against other unprivileged local users; it does not protect against compromise of the service account or root. Production deployment should prefer systemd credentials or hardware-backed storage if available.

Identity rotation, recovery, multi-device accounts, and revocation are deferred. A key change must be treated as a new identity until re-paired; never silently replace a trusted key from an email message.

## 2. Cryptographic suite

### Signature

- Ed25519 as defined by RFC 8032.
- The signature input is domain-separated:
  `"MIDO-ERCP-SIGNATURE\0v1\0" || JCS(envelope_without_signature)`.
- The signed envelope includes all routing and temporal metadata, recipient key ID, HPKE encapsulated key, ciphertext, and suite identifier.
- Verification must use the signing public key already stored in the local paired-peer trust record. A public key carried inside the untrusted incoming envelope is informational only and cannot bootstrap trust.

### Encryption

HPKE uses RFC 9180 Base mode:
- KEM: DHKEM(X25519, HKDF-SHA256), KEM ID 0x0020.
- KDF: HKDF-SHA256, KDF ID 0x0001.
- AEAD: AES-128-GCM, AEAD ID 0x0001.
- Suite identifier: `HPKE-v1-0x0020-0x0001-0x0001`.

For every envelope, create a fresh HPKE sender context and ephemeral encapsulated key. Never reuse a stateful HPKE sender/recipient context across messages. `info` is domain-separated and binds protocol version, sender DeviceID and recipient DeviceID. AAD is the JCS encoding of the outer header (including encapsulated key, message ID/type, timestamps, key IDs, and suite). The encrypted plaintext is a strict ERCP payload object.

The outer Ed25519 signature authenticates the sender and all visible envelope fields. HPKE Base mode alone does not authenticate the sender. Verify the signature against an already-paired peer before decrypting or interpreting the payload.

### Why this suite

X25519 and Ed25519 are separate, purpose-specific keys. Keeping signing and KEM keys distinct avoids cross-protocol key reuse. AES-128-GCM is selected for broad hardware/runtime support and a standard 128-bit authentication tag; do not allow peer-driven algorithm negotiation in v1. Any future suite migration must be a new explicitly versioned protocol profile.

The Go standard library `crypto/hpke` implements RFC 9180 and exposes one-shot sender/recipient setup plus Seal/Open with AAD. This avoids adding a separate production HPKE package. The implementation must still be tested against RFC 9180 vectors and cross-language peers.

## 3. Canonicalization and envelope fields

Outer JSON is UTF-8 and canonicalized with JCS (RFC 8785) before signing or deriving AAD. Reject duplicate property names, invalid UTF-8, unsupported numeric forms, unknown fields, duplicate JSON values, and inputs larger than the configured envelope limit.

Required outer fields:
- `protocol`: exactly `mido-ercp`.
- `version`: exactly integer `1`.
- `message_id`: 128 bits from a cryptographically secure random source, unpadded base64url.
- `message_type`: fixed allow-listed ERCP message type; never an arbitrary command string.
- `sender_device_id`, `recipient_device_id`.
- `sender_signing_key_id`, `recipient_hpke_key_id`.
- `created_at`, `expires_at`: Unix seconds; mandatory and signed.
- `suite`: the exact suite identifier above.
- `enc`: HPKE encapsulated key, unpadded base64url.
- `ciphertext`: HPKE ciphertext, unpadded base64url.
- `signature`: Ed25519 signature, unpadded base64url.

The signed header used as HPKE AAD is the JCS object containing every outer field except `ciphertext` and `signature`; the signing input is the JCS object containing every outer field except `signature`. AAD and signature domain separators must not be omitted.

The payload body is encrypted. The following outer metadata remains visible to mailbox providers: protocol/version, DeviceIDs, message type, message ID, times, suite, key IDs, ciphertext length, and normal email routing headers. Do not place secrets, SDP, local network addresses, or service data in visible headers or subjects.

## 4. Pairing and trust bootstrap

- Pairing requires an independent trust ceremony: compare a short authentication string/fingerprint over a local console/QR code or another authenticated channel.
- An incoming pairing request may propose public keys, but the receiver must not authorize them automatically.
- The user must explicitly approve the peer fingerprint on both endpoints (or use a previously authenticated provisioning channel).
- Store peer DeviceID, signing-key fingerprint, HPKE-key fingerprint, public keys, and authorization status in a private local trust store.
- Reject messages from unpaired devices, changed fingerprints, mismatched sender/key IDs, recipient mismatch, or an unrecognized protocol suite.
- Email From/To fields are routing hints only and must not override DeviceID or key trust records.

## 5. Replay, expiry, and delivery semantics

- Generate a fresh cryptographically random 128-bit message ID for every envelope.
- Enforce `created_at <= expires_at`, a bounded maximum lifetime per message type, and a limited clock-skew allowance.
- Keep a durable replay record keyed by `sender_device_id + message_id` with `pending` and `completed` states. The handler creates and fsyncs a pending reservation only after signature, trust, recipient and expiry verification, and before calling a processor. A completed duplicate is acknowledged as a no-op; an in-flight duplicate is rejected.
- On processor success, mark the reservation completed and fsync it. On a transient processor error, release only the in-process reservation and leave the durable pending record so the at-least-once mailbox runner can retry it after restart.
- A crash after a business side effect but before the replay reservation becomes completed can cause the processor to run again. Therefore every processor must be idempotent using `(sender_device_id, message_id)` as its idempotency key. A durable inbox/side-effect transaction is required before enabling real actions in the CLI.
- Cursor advancement occurs only after the handler succeeds. The replay store and trust store currently use process-local mutexes and atomic file replacement; run exactly one agent process per state directory. Multi-process sharing requires a cross-process lock or transactional database and is not supported by this prototype.
- Delayed, repeated, or out-of-order email delivery is expected. Session state transitions must reject stale or illegal transitions.
- Exact expiry windows by message type are frozen in the protocol implementation plan before messages are emitted by production clients.

## 6. Operational limits

- Maximum envelope bytes are bounded by runtime configuration (currently up to 10 MiB transport cap); enforce tighter per-field and payload limits before decoding/allocating.
- Do not log private keys, tokens, signatures, ciphertext/plaintext, SDP, or complete email bodies.
- Do not expose private-key export through the network API.
- Do not permit remote arbitrary IP/port forwarding. Only paired peers can request pre-registered service IDs mapped to loopback targets.
- The authenticated handler library implements signature verification, pairing lookup, expiry checks and replay reservations. The current CLI does not yet instantiate this path, and no business processor is registered. Do not enable inbound commands until a durable idempotent processor, CLI pairing workflow, and crash/failure tests are complete.
- Never interpret an unverified mail as a CLI command, shell command, file path, or proxy destination.

## 7. Test requirements

- RFC 9180 HPKE test vectors for the selected DHKEM/KDF/AEAD.
- Round-trip sender-to-recipient, wrong-recipient, modified AAD/header, modified ciphertext, and malformed encapsulated key tests.
- Ed25519 signature success/failure, tampered metadata/ciphertext, and sender-key mismatch tests.
- RFC 8785 JCS canonicalization vectors, especially number formatting, UTF-16 property sorting, escaping, and invalid/duplicate properties.
- DeviceID/key fingerprint stability and public-bundle import validation.
- Private identity file mode, symlink, corruption, unsupported version, and atomic-save tests.
- Pairing trust rejection, key replacement, recipient mismatch, expiry, clock skew, duplicate message ID and replay restart tests.
- Cross-language fixture test (Go ↔ browser/desktop) before claiming client interoperability.

## 8. Consequences and limitations

- Go baseline becomes 1.27.5 to use the standard library HPKE API; this changes the build toolchain but not the runtime system dependency.
- HPKE Base mode does not provide forward secrecy against later compromise of the recipient's long-term private key: previously recorded messages can be decrypted if that key is later exposed. Use strict key protection and rotation; an ephemeral session-key ratchet is out of scope for this first version.
- Email remains a delayed rendezvous channel, not a real-time data transport. HPKE does not make mailbox delivery fast or guarantee P2P connectivity.
- The selected profile is classical (X25519/Ed25519); post-quantum migration is a separately versioned future decision, not silently negotiated.
- The current peer trust/replay/handler prototype passes Go 1.27.5 CI run #49, including race tests. This is code-level evidence only; it does not replace RFC conformance vectors, external security review or cross-platform interoperability testing.

## References

- Go 1.26 release notes, standard-library RFC 9180 HPKE: https://go.dev/doc/go1.26
- Go 1.27.5 patched release information: https://go.dev/doc/devel/release
- Go `crypto/hpke` API: https://pkg.go.dev/crypto/hpke@go1.27.5
- RFC 9180 — Hybrid Public Key Encryption: https://www.rfc-editor.org/rfc/rfc9180
- RFC 8032 — EdDSA/Ed25519: https://www.rfc-editor.org/rfc/rfc8032
- RFC 8785 — JSON Canonicalization Scheme: https://www.rfc-editor.org/rfc/rfc8785
- Go JCS package selected for a pinned prototype: https://github.com/gowebpki/jcs
