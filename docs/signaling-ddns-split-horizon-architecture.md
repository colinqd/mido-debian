> **设计状态说明（2026-12-25）**：本文件是此前基于 DNSPod、域名和 split-horizon DNS 的历史设计。当前主方案已转为不依赖自有域名/VPS/路由器端口转发的邮箱会合 + P2P 反向访问，详见 [邮箱会合与 P2P 反向访问架构](email-rendezvous-p2p-reverse-access.md)。本文件仅在未来选择域名/DDNS 部署模式时作为可选参考，不再是当前实施基线。

# 便携信令服务器：双视图 DNS 与外网可达性架构

状态：设计基线（尚未部署）
设备：Xiaomi Redmi Note 4X / mido / Debian 13
仓库：colinqd/mido-debian
设计日期：2026-12-25

## 1. 目标与边界

设备作为轻量级常驻 P2P 信令节点，同时服务内网和外网客户端。客户端使用同一个 FQDN 发现信令服务；内外网解析到不同入口地址。

核心目标：
- Wi-Fi 接入后自动发现并记录 LAN 地址、默认路由和接口状态。
- 监测公网出口 IPv4/IPv6 的变化。
- 通过腾讯云 DNSPod（腾讯云 API 3.0）维护公网 DNS 记录。
- 内网 DNS 将同一 FQDN 覆盖为手机 LAN 地址。
- 信令服务通过 TLS/WSS 提供节点注册、心跳、会话协商和 ICE candidate 交换。
- 无法建立 P2P 直连时，允许配置 TURN/中继路径。
- DNS 更新、信令进程和网络监控相互解耦，故障可独立恢复。

非目标：
- 不在确认外网入站可达性前宣称公网访问已经可用。
- 不将手机默认设计成公网权威 DNS 服务器。
- 不把 DNS 更新成功等同于信令端口可达。
- 本阶段不改动设备内核、watchdog、启动配置或当前稳定系统。

## 2. 逻辑拓扑

客户端统一访问 `signal.<用户域名>`：

- 内网 DNS 视图：`signal.<域名> A -> <phone-LAN-IPv4>`，可选 AAAA 仅在 LAN IPv6 路由确实可达时发布。
- 公网 DNS 视图：`signal.<域名> A -> <public-ingress-IPv4>`；可选 AAAA -> <public-ingress-IPv6>，仅在 IPv6 入站、防火墙和服务监听均验证后发布。
- 内网客户端经路由器 DHCP 获得的 DNS resolver 查询本地域名覆盖记录，局域网直连手机。
- 外网客户端经公共 DNS 查询公网入口，再通过端口转发、可路由 IPv6 或隧道/中继访问。

建议将内网覆盖配置放在现有路由器 DNS（如 dnsmasq/Unbound/AdGuard Home 的本地记录功能）上。若路由器不支持，再部署独立 LAN resolver，并通过 DHCP 将它发给内网客户端。不要默认让手机同时承担唯一 DNS resolver 和信令服务，以免设备故障导致整个内网解析受影响。

同一个名称返回不同答案属于 split-horizon / split DNS。内网客户端必须实际使用配置了本地覆盖的 resolver；使用公共 DoH/DoT、硬编码公共 resolver 或自行完整递归解析的客户端可能绕过本地视图。远程 VPN 客户端需要通过 VPN 配置下发内网 DNS resolver 或使用明确的客户端解析策略。

## 3. 组件职责

### 3.1 Network Monitor

- 监控 wlan0 carrier/link、地址、默认路由、DNS 和网络连通性。
- 监听 netlink / NetworkManager 状态变化；定时轮询作为兜底。
- 发现 LAN 地址变化时触发内网 DNS 更新流程。
- 不因短暂 DNS 探测失败就误判 Wi-Fi 断开。

### 3.2 Public IP Detector

- 分别检测公网 IPv4 和 IPv6；使用多个独立 HTTPS 查询端点交叉确认。
- 对比路由器 WAN 地址（如果可读取）与外部观测地址，识别 RFC1918/CGNAT 等不可直接入站情况。
- 地址变化需稳定观察/去抖后才触发 DNS 更新，避免接口抖动造成频繁写记录。
- 公网 IPv6 只有在全球单播、路由可达、入站防火墙允许且服务正确监听时才发布。

### 3.3 Tencent Cloud DNSPod Adapter

公网 DNS provider 确定为腾讯云 DNSPod，使用腾讯云 DNSPod API 3.0（API Version `2021-03-23`），不使用旧版 DNSPod API 2.0 Token 接口。

核心接口：
- `DescribeRecordList`：按域名列出现有记录，发现目标子域名、记录类型、线路和 RecordId。
- `DescribeRecord`：读取指定记录详情。
- `ModifyDynamicDNS`：更新已有动态 DNS 记录，参数包括 `Domain`、`RecordId`、`RecordLine`（或 `RecordLineId`）、`SubDomain`、`Value`，可选 `TTL`。该接口适合 DDNS 更新，避免每次地址变化都删除再创建记录。
- `ModifyRecord`：仅在确实需要调整记录属性时使用；常规 IP 更新优先使用 `ModifyDynamicDNS`。

API endpoint：`https://dnspod.tencentcloudapi.com`。API 3.0 采用腾讯云公共签名鉴权。凭证应使用专用子账号/CAM 身份及最小权限策略，仅允许目标 DNSPod 域名/记录所需操作；SecretId/SecretKey 存放在 root-only 配置文件或 systemd credentials 中，绝不提交 Git 或写入日志。不要在设备上使用拥有整个腾讯云账户权限的主密钥，除非权限模型确认无法提供更窄授权。

Provider-neutral 接口仍保留：
- `GetRecord(name, type)`
- `UpsertRecord(name, type, value, ttl)`
- `VerifyRecord(name, type, expectedValue)`
- `GetProviderHealth()`

适配器内部将通用操作映射到 DNSPod API 3.0，并保存目标记录的 RecordId、线路 ID/名称和记录类型。若目标记录不存在，默认报告配置错误并停止写入；只有显式启用 bootstrap 模式时才创建记录，避免误建重复记录。

### 3.4 DNS Reconciler

- 以期望状态为准，比较当前记录与探测到的地址。
- 仅在确有差异时更新；更新后通过 provider 查询及公共 DNS resolver 复核。
- 对超时、限流和暂时错误使用有上限的指数退避；保留最后一次成功状态。
- 更新失败时保持信令服务运行并报告 DNS 状态 degraded，不反复删除有效记录。
- TTL 根据 provider 能力和地址变化频率确定；初始建议评估 120–300 秒，而非无条件采用极低 TTL。
- A、AAAA 分开维护；没有已验证可达的地址时不发布对应记录。

### 3.5 Signaling Service

- WSS/TLS；提供健康检查、节点注册、心跳、离线清理、会话路由和 ICE candidate 交换。
- 监听明确配置的 LAN / 公网服务端口；同一服务可以监听通配地址，但必须配合主机防火墙限制管理接口。
- 信令只负责交换连接信息，不承诺 NAT 穿透必然成功。
- 配套 STUN 用于地址发现；TURN 作为直连失败时的中继后备。
- 不将节点管理 API 暴露为匿名公网管理接口。

### 3.6 Service Supervisor

- 使用 systemd 管理 Network Monitor、DNS Reconciler、Signaling Service。
- 进程异常重启、日志限额、启动依赖和优雅退出分开配置。
- 网络未就绪时信令进程可启动但标记入口未就绪，网络恢复后自动重新协调 DNS。
- 保存最近状态和变更事件，避免重启后丢失最后一次成功 DNS 更新信息。

## 4. 状态机

1. BOOT：启动服务，读取配置和上次成功状态。
2. LAN_DISCOVERY：等待 wlan0 地址和默认路由稳定。
3. WAN_DISCOVERY：探测公网地址，识别 IPv4/IPv6 和 CGNAT 风险。
4. DNS_RECONCILE：比较公网 DNS 和内网覆盖记录，按差异更新。
5. VERIFY：检查权威/provider 记录与多个公共 resolver 的最终结果。
6. SERVING：信令服务可用，持续心跳和低频 DNS 对账。
7. DEGRADED：DNS provider、外网入口或网络故障时保留服务并报告具体故障，不盲目覆盖有效记录。
8. RECOVERY：网络/provider 恢复后重新探测、对账、复核。

## 5. 外网可达性决策

按优先级评估：
1. 公网 IPv4 且路由器可配置 TCP/UDP 端口转发：优先直连入口。
2. 全球可路由 IPv6 且入站防火墙可控：可发布 AAAA；客户端需支持 IPv6。
3. CGNAT、双重 NAT 或无法配置入站规则：部署具有公网入口的 VPS/中继或反向隧道。
4. TURN 负责 WebRTC/P2P 媒体或数据通道的中继；若信令本身也无法入站，需另有 WSS 反向隧道/公网代理入口。TURN 不能自动替代信令服务器公网入口。

上线前必须测量实际 WAN IPv4 与外部观测 IPv4，并验证外部网络对指定 TCP/UDP 端口的连通性。不能只依据 DDNS 解析结果判断可用性。

## 6. 安全要求

- TLS/WSS；管理 API 与客户端信令 API 分离。
- DNS provider token 最小权限、文件权限严格、禁止提交到仓库。
- 外网入口只开放必要端口；SSH 管理优先经 WireGuard/VPN，不直接开放给整个互联网。
- 节点注册使用短期凭证/签名 token，限制心跳和注册速率。
- 内网 DNS 只对受信任 LAN/VPN 客户端提供；禁止开放递归解析器。
- DNS 记录更新与信令健康状态分别监控。
- 任何自动更新都保留审计日志、前后值和时间戳，但不记录密钥。

## 7. 建议实施阶段

### Phase 0 — 环境盘点（只读）
确认路由器 DNS 能否设置本地记录、DHCP 下发的 resolver、LAN 网段和手机地址分配方式；确认公网 IPv4/IPv6、CGNAT 和端口转发能力；确认 DNSPod 域名记录、API 最小权限凭证和内网 DNS 覆盖能力。

### Phase 1 — 网络发现与状态报告
实现只读探测：LAN 地址、路由、DNS resolver、公网地址、CGNAT 风险、网络连通性。先不写 DNS。

### Phase 2 — DNS 对账
实现 DNSPod API 3.0 Adapter 和公网记录对账；实现路由器本地覆盖更新流程。先 dry-run，再启用写入。更新后分别从 LAN 和外网 resolver 验证同一 FQDN 返回不同答案。

### Phase 3 — 信令服务
部署 WSS、节点注册/心跳、会话协商和 ICE candidate 交换；实现 systemd 和健康检查。

### Phase 4 — 外网接入与中继
依据 Phase 0 的网络结果选择端口转发、IPv6 或 VPS/隧道；配置 STUN/TURN，并验证直连与中继回退。

### Phase 5 — 长期运行验收
验证 Wi-Fi 地址变化、断网恢复、DNS provider 故障、手机重启、服务崩溃恢复、外网入站和 P2P 连接；记录电源/温度/内存/存储情况。

## 8. 当前未决输入（不阻塞架构设计）

- DNSPod 中实际托管的域名、目标子域名及预先创建的 A/AAAA 记录；
- 用户实际拥有的域名及目标子域名（后续实施时提供；不要把凭证写入仓库）。
- 路由器型号/固件及本地 DNS 覆盖能力。
- WAN IPv4 是否公网、是否 CGNAT；是否有全球 IPv6。
- 信令协议/现有客户端协议，以及是否已有 STUN/TURN 或中继节点。

## 9. 完成标准

- 同一 FQDN 在 LAN resolver 返回手机 LAN 地址，在公共 resolver 返回公网入口地址。
- 地址变化后自动对账，更新成功可复核；无变化时不产生多余写入。
- DNSPod API 暂时不可用时信令服务仍可运行，DNS 状态明确告警。
- 外网入口经过真实外网连通性验证；CGNAT 场景具备隧道/中继后备。
- WSS 客户端可注册、心跳、交换 ICE 信息；直连失败可按设计回退到 TURN/中继。
- 服务在设备重启和 Wi-Fi 短时中断后自动恢复。
