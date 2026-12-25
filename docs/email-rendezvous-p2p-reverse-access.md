# 邮箱会合与 P2P 反向访问架构

状态：新设计基线（待实现；尚未部署到手机）
设备：Xiaomi Redmi Note 4X / mido / Debian 13
仓库：colinqd/mido-debian
设计日期：2026-12-25

## 1. 决策摘要

当前目标是不购买自有 VPS、不使用自有域名、不配置路由器端口转发，让外网客户端通过邮箱识别手机，并尝试建立到手机内网服务的加密连接。

已确定的产品决策：
- 邮件服务必须可插拔，兼容 Gmail、Outlook/Microsoft 及提供标准 IMAP/SMTP 的其他服务商。
- 邮箱只承担设备发现、连接邀请、身份验证和低频协商消息，不承载 SSH、HTTP、WSS 或其他业务数据。
- 首选 IPv4/IPv6 P2P 直连；允许未来接入免费第三方中继作为失败回退。
- 不依赖自有域名、DNSPod 或固定公网 IP。
- 手机继续运行实际业务服务；客户端通过隧道访问明确授权的本机服务。
- 本阶段只更新设计和代码规划，不改动手机内核、启动项、网络配置或现有稳定系统。

关键限制：邮箱不是实时消息总线。IMAP IDLE 只能改善新邮件通知体验，SMTP 投递和邮箱同步仍可能延迟、重复或被过滤。因此邮件协商不能承诺秒级连接建立；若需要稳定的实时会合服务，未来必须增加专用协调服务或可用的第三方连接服务。

## 2. 逻辑架构

```
Windows / Linux / Android client
  | 1. 邮箱发现、邀请、交换一次性协商资料
  v
Mailbox provider(s): IMAP + SMTP / OAuth2 where supported
  ^
  | 2. mido agent 主动收取邮件并回复
  |
Redmi Note 4X / Debian 13
  - email adapter
  - device identity + signed message protocol
  - ICE / STUN connectivity checks
  - WebRTC DataChannel (encrypted peer data path)
  - TCP service proxy / allowlist
  - optional TURN relay adapter (future)

P2P path: client <======================> mido
Fallback: client <==== third-party TURN/relay ====> mido
```

邮箱不需要接收来自互联网的入站连接。手机和客户端都主动连接各自的邮件服务；P2P 建立后，业务数据不经过邮箱。

## 3. 组件边界

### 3.1 Mail Provider Adapter

定义统一接口，避免业务层绑定特定服务商：
- `Connect()` / `Disconnect()`
- `WaitForMessages()`：优先 IMAP IDLE；不支持或连接失效时退化为有退避的 UID 轮询。
- `FetchNewMessages()`：按 IMAP UID 增量获取，处理 UIDVALIDITY 变化和重复投递。
- `SendMessage(recipient, envelope)`：通过 SMTP submission 发送 MIME 消息。
- `Health()`：报告认证、收件、发件和同步状态。

适配策略：
- Gmail：优先 OAuth 2.0；仅在账户策略允许且经过明确配置时才考虑应用专用密码。
- Microsoft/Outlook：优先 OAuth 2.0 / Modern Authentication；不能假设所有账户仍允许基本认证。
- 通用服务商：支持标准 IMAP over TLS 与 SMTP submission over TLS；凭证方式由服务商实际能力决定。
- 不把某一服务商的 OAuth 令牌格式泄漏到会合协议；token refresh 属于 provider adapter。

邮件协议是异步传输。IMAP IDLE 不是端到端推送 SLA；必须提供断线重连、定期 UID 对账、退避和消息过期处理。

### 3.2 Device Identity and Pairing

每个设备首次初始化时生成独立密钥：
- Ed25519：签名设备消息。
- X25519：会话资料加密/密钥协商。
- 随机 DeviceID：不使用邮箱地址作为唯一身份。
- 指纹：用于首次配对时人工核验。

配对方式：
1. 手机本地生成一次性配对码/二维码，包含 DeviceID、邮箱地址和公钥指纹。
2. 客户端导入并核验指纹；也可通过双方人工比对指纹完成配对。
3. 手机保存被授权客户端公钥及权限策略。
4. 配对码一次性使用并在短时间后失效。

不能仅凭发件人地址、显示名称或邮件头判断身份；这些字段可伪造。所有有效控制消息必须验证签名、目标设备、有效期、随机数和授权公钥。

### 3.3 Signed and Encrypted Mail Envelope

消息采用版本化 JSON 结构，作为 MIME 正文或附件传输。逻辑字段：
- version
- message_id（全局随机 ID）
- message_type（presence / connect_request / offer / answer / reject / status / revoke）
- sender_device_id
- recipient_device_id
- session_id
- created_at / expires_at
- nonce
- encrypted_payload
- signature

规则：
- 先规范化待签名字段，再使用发送方 Ed25519 私钥签名。
- 协商载荷使用接收方公钥加密；候选地址和 SDP 不应默认公开给无关邮箱用户。
- 接收方验证签名、目标、时钟窗口、nonce 和本地已处理 message_id。
- 维护有限期重放缓存；重复邮件必须幂等处理。
- 连接请求需绑定授权客户端、允许访问的服务、会话期限和一次性授权。
- 邮件正文、主题和日志不得包含密码、OAuth refresh token、私钥或长期访问令牌。

### 3.4 Discovery and Presence

邮箱地址可作为人类可识别的设备查找入口，但不能作为设备身份凭证。

推荐流程：
- 手机启动或网络恢复后发送签名 presence 通知，包含 DeviceID、邮箱地址、支持的协议版本、最近上线时间和短期状态。
- presence 不必高频发送；网络变化、服务启动时发送，运行期间低频刷新。
- 客户端按邮箱地址/已配对 DeviceID 查找最近的有效 presence。
- 客户端发送 connect_request 后，手机返回新的短期 session_id 和协商资料。
- presence 过期只代表“状态未知/可能离线”，不能仅凭旧邮件宣称在线。
- 为避免邮件洪泛，presence 与心跳设置最小间隔、合并和速率限制。

### 3.5 Mail-based Session Negotiation

为降低邮件往返次数，首版采用非 trickle 的完整候选交换：
1. 客户端发送签名 connect_request。
2. 手机验证授权后创建 ICE agent，收集 host、server-reflexive（STUN）及可用 IPv6 candidates。
3. 手机等待 ICE gathering complete，将完整 SDP offer 通过邮件返回。
4. 客户端创建 answer，收集完整 candidates 后通过邮件返回。
5. 双方启动 ICE connectivity checks；成功后建立 WebRTC DataChannel。
6. DataChannel 就绪后发送端到端会话确认，停止该 session 的邮件协商。

超时和重试：
- 每个会话设置绝对过期时间和有限重试次数。
- SDP/candidate 在邮件延迟期间可能过期或 NAT 映射可能变化；过期后必须重新收集，不复用旧候选。
- IMAP IDLE 只用于降低收件发现延迟；连接断开时退化到 UID 轮询。
- 邮件延迟较长时，连接建立可能需要数十秒到数分钟，不能承诺实时接通。
- 若后续实测表明邮箱往返延迟不可接受，应保留邮箱用于身份/发现，增加可插拔的实时信令传输层，而不是不断缩短轮询周期。

## 4. P2P 数据面

### 4.1 首选：WebRTC DataChannel

建议 Go 端评估 Pion WebRTC：
- ICE 收集 IPv4 和 IPv6 候选。
- STUN 用于发现 NAT 映射和执行连通性检查。
- DTLS-SRTP / SCTP DataChannel 提供加密、可靠或不可靠数据通道能力。
- 成功建立 DataChannel 后，邮件不再参与数据传输。
- Windows/Linux 首版可实现 Go 客户端代理；Android 端可后续使用兼容 WebRTC 实现。

任意 TCP 服务访问采用本地代理映射：
- 客户端本地监听回环地址，例如 127.0.0.1:2222。
- 代理通过 DataChannel 建立多路逻辑流。
- 手机端仅连接管理员显式允许的目标，例如 127.0.0.1:22 或指定服务端口。
- 每条逻辑流独立限额、超时和审计。
- 默认不提供任意 LAN 网段扫描或无约束 SOCKS 代理。

首版优先支持 TCP 端口转发（SSH、HTTP 等）；UDP 通用转发、透明 VPN 和完整三层网络访问属于后续范围，不能把 DataChannel 直接等同于 WireGuard 网络接口。

### 4.2 IPv4 / IPv6

ICE 同时收集可用地址族的候选：
- host candidates：本机接口地址，仅在适当场景用于同网段/可路由连接。
- server-reflexive candidates：通过 STUN 得到的 NAT 映射地址。
- relay candidates：配置 TURN 后得到的中继地址。

IPv6：
- 若手机或客户端有全球可路由 IPv6，且双方防火墙允许对应入站 UDP，可能直接连接。
- 全球 IPv6 地址不保证入站可达；运营商或路由器防火墙仍可能阻止连接。
- 无法控制路由器防火墙时，IPv6 直连也可能失败。
- link-local 和 ULA 地址不能作为互联网可达候选发布。

IPv4：
- 双方 NAT 类型、映射行为和过滤行为决定打洞成功率。
- 对称 NAT、双重 NAT、运营商 CGNAT、UDP 封锁或严格防火墙可能使直连失败。
- STUN 不是 NAT 穿透保证；必须执行真实 ICE connectivity checks。

### 4.3 第三方中继回退

设计 RelayProvider 接口，不将业务协议绑定某个服务商：
- 分配/获取 relay credentials。
- 提供 relay candidate 或中继会话地址。
- 验证服务健康、配额、有效期和流量限制。
- 中继路径建立后继续使用同一 DataChannel/端到端身份认证模型。
- 直连优先，中继仅在 ICE 直连失败时尝试。

候选实现方向：
- 第三方 TURN 服务（必须核验免费额度、带宽、凭证有效期和服务条款）。
- Tailscale 等现成组网服务作为独立的可选备用路径；其客户端和身份体系需单独集成，不能假设与自建 ICE agent 自动互通。
- 未来如接受自有公网节点，可增加自托管 TURN/relay，但这不属于当前前提。

重要限制：不存在可保证长期、无限流量、稳定 SLA 的通用免费 TURN 服务。免费额度和服务政策会变化；不能把“允许免费中继”写成“免费中继一定可用”。若没有任何可用中继且 P2P 失败，该会话必须明确失败。

## 5. 手机端服务访问与安全边界

mido 端由 systemd 管理独立服务：
- mido-mail-agent：邮箱收取、发件和消息处理。
- mido-p2p-agent：ICE/WebRTC 会话。
- mido-service-proxy：授权 TCP 目标代理。
- 可选 mido-health：状态与诊断。

安全要求：
- 私钥和 OAuth token 放在 root-only 文件或 systemd credentials；绝不提交 Git。
- 日志仅记录 DeviceID、会话 ID、错误码和连接路径，不记录 token、邮件正文、SDP 全量或私钥。
- 默认只允许配对设备连接；设备撤销后立即拒绝新会话。
- 所有会话设置短期有效期、并发上限、流量上限和速率限制。
- 远程 SSH 访问必须有独立授权；P2P 建立成功不代表自动获得 root 权限。
- 管理 API 仅绑定 loopback 或受信任接口。
- 对邮件头、MIME、附件大小和 JSON 字段实施严格限制，防止恶意邮件触发解析器漏洞或资源耗尽。
- 对错误认证、重放、过期请求和异常连接频率进行限速及审计。

## 6. 已知限制和失败场景

| 场景 | 影响 | 处理 |
|---|---|---|
| 邮箱投递延迟/垃圾过滤 | 连接协商慢或失败 | IMAP IDLE + UID 轮询 + 重试；保留过期时间 |
| 邮箱服务商限制 IMAP/SMTP | 设备无法收发 | provider adapter、OAuth2、配置诊断 |
| OAuth token 过期 | 邮箱断开 | refresh flow；需要用户重新授权时明确报告 |
| 对称 NAT / CGNAT | P2P 可能失败 | 尝试 IPv6/其他候选；再尝试第三方 relay |
| UDP 被封锁 | WebRTC ICE 直连失败 | TURN/TLS 或其他受支持中继；无中继则失败 |
| IPv6 防火墙阻断 | IPv6 候选不可达 | 不把地址存在等同于可达 |
| 手机休眠/断电 | 邮箱和 P2P agent 离线 | 外部显示离线；设备恢复后重新 presence |
| 邮件重复或乱序 | 重复建会话/旧状态覆盖 | message_id、nonce、session_id、幂等状态机 |
| 免费中继限额耗尽 | 备用连接失败 | 显示配额状态；不能静默回退到不安全路径 |

## 7. 实施阶段

### Phase A — 协议与威胁模型
- 固定消息 envelope、签名/加密格式、配对流程和状态机。
- 定义 provider interface 和 relay interface。
- 明确邮箱只用于控制平面。

### Phase B — 邮箱适配器原型
- 先实现通用 IMAP/SMTP adapter。
- 实现 IMAP IDLE、UID 轮询、断线重连、重复消息处理。
- 再分别验证 Gmail 与 Microsoft OAuth2 适配；不要把服务商账号密码硬编码。
- 使用测试邮箱和虚拟设备，不连接生产手机服务。

### Phase C — 身份与会合协议
- 实现 Ed25519 身份、公钥配对、消息签名、加密、重放保护。
- 实现 presence、connect_request、offer、answer、reject 和 revoke。
- 验证邮件延迟、乱序、重复、过滤和 token 失效。

### Phase D — P2P 数据通道
- 采用 Pion WebRTC 评估并实现 IPv4/IPv6 ICE。
- 先完成两台可控测试设备间 DataChannel。
- 实现 TCP 端口映射代理和服务白名单。
- 记录 selected candidate pair、连接耗时和直连成功率。

### Phase E — 中继适配
- 实现 RelayProvider 抽象和 TURN 配置。
- 评估可用第三方免费服务的条款与稳定性。
- 直连失败时自动回退；中继不可用时准确报告失败。

### Phase F — mido 集成与验收
- 先在开发环境构建、静态检查和模拟测试。
- 再部署到 Debian 13 手机，使用 systemd 管理。
- 验证手机重启、Wi-Fi 切换、邮箱重连、IPv4/IPv6、不同 NAT、P2P 成功和中继回退。
- 不改内核/watchdog/启动配置；除非另行证明必要。

## 8. 验收标准

- 可使用至少两种不同邮箱服务商完成设备注册与会合。
- 邮箱服务商凭证可独立更换，业务协议不依赖 Gmail/Outlook 私有字段。
- 未授权或伪造邮件不能建立会话或访问服务。
- 邮件重复、乱序、延迟和断线不会造成重复执行或无限会话。
- 双栈候选均被收集和验证；报告实际选中的路径。
- P2P 成功时业务数据不经过邮箱。
- TCP 代理只访问明确白名单目标。
- P2P 失败时可配置中继；无可用中继时清晰报告失败，不宣称“任意网络均可连接”。
- 任何凭证、私钥、OAuth token 均不进入仓库或日志。
- 手机服务可在网络恢复后自动恢复，不影响现有稳定 Debian 启动。

## 9. 当前范围外事项

- DNSPod DDNS、split-horizon DNS 和域名访问不再是本方案前提；旧文档保留为历史设计记录。
- 不承诺邮箱实现实时在线状态或秒级连接。
- 不承诺 P2P 在所有 NAT/运营商环境下成功。
- 不承诺免费第三方中继永久免费或有 SLA。
- 不在用户提供/安全配置邮箱授权前部署真实邮箱凭证。
- 不在实际客户端协议和服务白名单确认前开放任意内网访问。
