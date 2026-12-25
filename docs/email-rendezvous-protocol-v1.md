# 邮箱会合协议 ERCP v1（设计草案）

状态：设计草案；尚未实现
关联架构：[email-rendezvous-p2p-reverse-access.md](email-rendezvous-p2p-reverse-access.md)
适用项目：colinqd/mido-debian

## 1. 设计目标

ERCP（Email Rendezvous Coordination Protocol）定义设备代理如何使用普通邮箱完成身份验证后的设备发现、连接请求和一次性 WebRTC 会话协商。

ERCP 不定义邮件服务商的认证协议，也不把邮箱作为数据隧道。业务数据只在 WebRTC DataChannel 或后续明确配置的 relay data path 上传输。

## 2. 参与者与邮箱模型

每个设备拥有自己的邮箱账号和密钥：
- Device mailbox：由手机代理主动收取 connect_request，并发送 offer/reject/status。
- Operator mailbox：由客户端代理收取 presence/answer/session status，并发送 connect_request/answer。
- 不允许多个设备共享同一组邮箱密码或 OAuth refresh token。
- 手机只向预先配对的 operator 邮箱地址发送 presence；邮箱地址只是投递地址，不是身份凭证。
- 客户端可以通过已知 DeviceID、已保存设备卡片或收到的签名 presence 发现手机。协议不提供向全互联网广播设备的公共目录。

首次配对需通过 QR/文件/人工核验指纹完成。不能只凭邮件地址自动信任新设备。

## 3. 消息信封

邮件 MIME 类型：`application/vnd.mido.ercp+json`（若邮件客户端不保留自定义 MIME，可退化为 `application/json` 附件）。

外层逻辑结构示意：

```json
{
  "protocol": "mido-ercp",
  "version": 1,
  "message_id": "random-128-bit-or-more",
  "message_type": "connect_request",
  "sender_device_id": "sha256-public-key-fingerprint",
  "recipient_device_id": "sha256-public-key-fingerprint",
  "sender_mailbox": "sender@example.net",
  "recipient_mailbox": "receiver@example.net",
  "session_id": "random-session-id",
  "created_at": "RFC3339-UTC",
  "expires_at": "RFC3339-UTC",
  "nonce": "random-128-bit-or-more",
  "ephemeral_x25519_public_key": "base64url",
  "kdf_salt": "base64url",
  "aead_nonce": "base64url",
  "ciphertext": "base64url",
  "signature": "base64url"
}
```

以上是字段示意，不是最终 JSON Schema。实现时必须固定字段类型、长度上限、时间格式和规范化方式。

### 3.1 加密与签名

建议使用成熟密码库实现，不自行发明密码算法：
- 身份签名：Ed25519。
- 接收方加密密钥：X25519。
- 会话密钥派生：HKDF-SHA-256。
- 载荷认证加密：XChaCha20-Poly1305（或经评审后统一采用 AES-256-GCM）。
- 签名输入：RFC 8785 JSON Canonicalization Scheme 规范化后的全部外层字段（排除 signature 字段）。
- 发送方先用接收方 X25519 公钥与一次性 ephemeral X25519 私钥计算共享秘密，派生 AEAD key，加密 payload，再对外层信封签名。
- 接收方先按已配对的 sender_device_id 找到可信 Ed25519 公钥并验证签名，再执行解密和 payload 验证。
- 不能从邮件正文内自带的公钥直接建立信任；公钥必须来自配对记录或明确的重新配对流程。

若所选密码库不能安全、正确地组合上述原语，应使用成熟的 HPKE 实现替代手工组合，并固定具体 RFC/算法套件。实现前需做密码学设计审查。

### 3.2 防重放与幂等

接收方必须检查：
- message_id 是否已经处理；
- nonce 是否已在有效窗口内出现；
- recipient_device_id 是否匹配本机；
- session_id 是否存在且处于允许的状态；
- created_at / expires_at 是否在策略允许的时间窗口内；
- sender_device_id 是否已配对且未撤销；
- 消息类型是否允许当前状态转换。

处理结果持久化后再发送 ACK/status。重复邮件只返回之前的处理结果，不重复创建隧道或执行操作。

## 4. 消息类型与载荷

| 类型 | 方向 | 作用 |
|---|---|---|
| presence | 手机 → operator | 上线/网络变化/低频状态通知 |
| connect_request | operator → 手机 | 请求建立指定设备会话 |
| offer | 手机 → operator | WebRTC 完整 SDP offer 和 session 参数 |
| answer | operator → 手机 | WebRTC 完整 SDP answer |
| reject | 手机 → operator | 拒绝、离线、未授权或资源不足 |
| session_status | 双向 | 会话建立、路径类型、错误状态 |
| session_close | 双向 | 正常关闭或撤销会话 |
| revoke | operator → 手机 | 撤销配对客户端（需额外高强度确认） |

### 4.1 presence payload

建议字段：
- device_id
- device_label（仅展示，不用于授权）
- protocol_versions
- capabilities（例如 webrtc-datachannel、tcp-forward）
- boot_id
- observed_at
- status（online / degraded / offline-unknown）
- expires_at

presence 只发送给已授权 operator。默认在启动、网络切换和服务恢复时发送；运行期间低频刷新。过期 presence 只能显示状态未知，不得推断设备一定离线或在线。

### 4.2 connect_request payload

建议字段：
- requested_services：服务标识列表，不接受任意 IP:port。
- requested_permissions：只允许预定义权限集合。
- client_nonce
- client_capabilities
- max_session_duration
- requested_transport（webrtc-datachannel）
- request_reason（可选）

手机端必须把 requested_services 与本地 allowlist 交集校验；客户端不能通过邮件请求任意 LAN 扫描或任意内网目标。

### 4.3 offer / answer payload

包含：
- 完整 SDP（ICE gathering complete 后生成）
- session_id
- ICE ufrag/password（仅位于加密载荷中）
- candidate family/capability summary（可选）
- expires_at
- negotiated application protocol version

v1 不使用 trickle ICE 邮件消息，避免为每个 candidate 发送多封邮件。候选收集完成后一次性交换。邮件延迟可能导致候选/NAT 映射失效；失效后创建新 session，不复用旧 SDP。

## 5. 会话状态机

```
DISCOVERED
  -> REQUESTED
  -> AUTHORIZED
  -> OFFER_SENT
  -> ANSWER_RECEIVED
  -> ICE_CHECKING
  -> P2P_CONNECTED
  -> ACTIVE
  -> CLOSING
  -> CLOSED

任意建立阶段可转为：
  REJECTED / EXPIRED / FAILED / RELAY_PENDING
```

规则：
- 每个 session_id 只允许一条状态机实例。
- 状态转换必须单调并持久化；迟到邮件不得让 CLOSED 会话复活。
- session 超过 expires_at 后拒绝继续协商。
- 邮件投递超时与 ICE 检查超时分别计时。
- P2P 连接成功后，发送 session_status 确认并停止本会话的邮件轮询/重试。
- 网络变化时优先 ICE restart 或新 session；不得盲目沿用旧候选。

## 6. 邮件轮询策略

- 首选 IMAP IDLE；连接断开、服务商不支持或 IDLE 超时后退化为 UID 轮询。
- 使用 UID + UIDVALIDITY 跟踪已处理邮件，不能依赖易变化的邮件序号。
- 收件处理必须幂等，按 message_id 和 nonce 去重。
- 采用指数退避与随机抖动；设置服务商请求速率上限。
- 不以每秒轮询方式模拟实时消息。
- 发送失败、收件失败、认证失效和邮箱配额不足必须区分状态。
- 邮件主题和发件人显示名不能作为协议字段或授权依据。
- 对邮件大小、MIME 嵌套深度、JSON 深度、字段长度和附件类型设置上限。

## 7. 连接与服务授权模型

设备配对记录至少包含：
- device_id
- Ed25519 public key
- X25519 public key
- mailbox address
- allowed service IDs
- permissions
- paired_at / last_seen_at
- revoked_at

首版服务 ID 建议只支持显式配置的服务，例如：
- `ssh-admin` → 手机本机 loopback TCP 22（必须由单独 SSH 凭证认证）
- `http-health` → 手机本机 loopback 指定健康端口
- 后续由管理员明确添加其他服务

不允许 connect_request 任意指定目的地址或端口。P2P 隧道建立不绕过目标服务本身的认证。

## 8. 中继协商扩展点

v1 的 ICE 配置允许零个或多个 TURN server。RelayProvider 负责：
- 获取短期 relay credentials；
- 将 TURN 配置传递给 ICE agent；
- 识别 selected candidate pair 是否为 relay；
- 报告 relay provider、配额和错误状态。

中继凭证不得写入邮件明文；需要时通过已配对公钥加密传输，或由客户端独立安全配置。首选直连；ICE 无直连候选成功时再使用 relay candidate。

免费第三方 relay 不是协议保证。服务商免费额度、条款、区域和可用性需要单独验证；如果没有可用 relay，session 以 RELAY_UNAVAILABLE 失败结束。

## 9. 兼容性与版本升级

- protocol 字段固定为 `mido-ercp`。
- version 使用整数主版本。
- 未知必需字段或不支持的主版本必须拒绝并返回可读错误。
- capabilities 用于协商可选功能。
- 任何改变签名输入、加密格式或状态机语义的变更都必须升级主版本或明确的算法套件版本。
- 服务商适配器不得改变 ERCP 消息语义。

## 10. 实现前验证清单

- 使用两个测试邮箱验证 IMAP IDLE、UID 轮询和 SMTP 双向投递。
- 验证 Gmail 与 Microsoft 账号的 OAuth2 认证路径；再验证至少一种标准 IMAP/SMTP 服务商。
- 注入重复、乱序、延迟、过期、伪造签名和重放邮件。
- 验证邮箱服务商不能仅凭修改 From 头冒充配对设备。
- 使用不同 NAT 和双栈网络验证 ICE。
- 验证 P2P 成功后关闭邮件连接仍不影响已建立的数据会话。
- 验证无 relay 且直连失败时返回明确错误。
- 对密码学实现、邮件解析和服务代理进行独立安全审查。
