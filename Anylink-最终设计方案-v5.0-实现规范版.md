# Anylink 最终设计方案与实现规范

> 版本：v5.0 IMPLEMENTATION CONTRACT  
> 状态：可进入编码的冻结实现规范  
> 适用范围：Anylink v1  
> 文档目标：作为需求、架构、编码、测试、发布、部署和故障恢复的唯一依据。后续 AI 或人工实现不得自行补全未定义语义；遇到本文未定义的行为，必须返回 `not_implemented` 或先提交 ADR/设计变更，而不是“按常见做法猜测”。

---

# 0. 评估结论与 v5.0 修订摘要

## 0.1 总体结论

v4.0 已经具备较完整的系统骨架，核心方向成立：

- 每节点一个内嵌 `wireguard-go Device`；
- Overlay/Transport 地址分离；
- IP-in-IP 承载多跳业务包；
- 控制树与业务物理图分离；
- 集中式编译、全节点对路径模拟；
- PREPARE/ACTIVATE/COMMIT 持久事务；
- 普通节点通过控制树获取安装和更新资产；
- 节点本地 Journal、双 slot 更新与可恢复安装。

但 v4.0 仍不能直接交给 AI 开始编码。原因不是总体架构错误，而是若干关键语义仍有冲突或留白；AI 很容易在这些位置采用“看起来合理”的实现，最终产生不可恢复状态、全网无意义重配置、Bootstrap 鸡生蛋问题或删除期间黑洞。

v5.0 的目标不是继续增加功能，而是把 v1 的可实现边界进一步收紧，并把关键算法、数据结构、状态转换、失败结果和测试判据写死。

## 0.2 v3.0 到 v4.0 已完成的修复

v4.0 已完成以下正确修订，v5.0 全部保留：

1. 多 Device 改为单 Device、多 Peer；
2. 普通节点不再直接访问 GitHub；
3. Join Bundle 闭合初始信任；
4. 增加 MTU 预算和探测；
5. 子树路由使用精确 `/32`；
6. 路由、ACL、预览共享 resolver；
7. ACL 由全节点对真实路径反推；
8. 上行防重放不再只依赖墙钟；
9. listener PREPARED 后才能 Ready；
10. 回滚使用 Activation DAG 的逆拓扑；
11. 叶证书不得超过 CA 到期；
12. 更新从叶到根、控制端最后；
13. 控制父 endpoint 先探测后切换；
14. 地址只保留一个事实源；
15. 补齐主要状态机和崩溃恢复；
16. UI 默认不信任代理头；
17. 限制不可逆本地迁移；
18. 正式支持上限固定为 200 节点。

## 0.3 v4.0 评估发现的结构性问题

### 0.3.1 NodeConfig 哈希定义会导致所有节点都被误判为 affected

v4.0 的 NodeConfig 把 `epoch`、`config_version` 放进对象，同时规定稳定 hash 只排除 `config_hash`。这样每次新 Epoch 都会改变 hash，即使运行语义完全不变，`affected_nodes` 也会变成全网节点。

v5.0 拆分：

```text
semantic_hash = 只覆盖运行语义
artifact_hash = 覆盖带 epoch/version 的完整不可变配置
```

affected 判定只比较 `semantic_hash`。

### 0.3.2 上行序号块预留与 highest-contiguous 窗口互相冲突

v4.0 允许一次预留 1024 个序号，崩溃后允许跳号；同时控制端又维护 highest contiguous seq。发生跳号后 contiguous 水位可能永远无法前进，合法消息最终会落到窗口外。

v5.0 改为：可靠上行消息按节点严格 stop-and-wait；序号分配和 outbox 插入在同一个 SQLite 事务中完成，不预留、不跳号。Heartbeat 使用独立的 `boot_id + heartbeat_seq`，不进入可靠序号空间。

### 0.3.3 初始 Bootstrap 下载缺少授权闭环

新节点必须先下载 Bootstrap 才能 claim Session，但 v4.0 的资产规则又要求 mTLS 或 Bootstrap Session，形成鸡生蛋问题。

v5.0 明确：

- `/bootstrap/sha256/<digest>` 是唯一允许匿名访问的资产路径；
- 只允许读取控制端已批准并预铺的 Bootstrap digest；
- TLS 使用 SPKI Pin，文件再做固定 SHA-256 校验；
- Join claim/Ready 使用 Bootstrap Session；Ready 下发节点证书后，Agent、Launcher、manifest、signature 和其他 blob 必须使用 `anylink-asset/1` mTLS。

### 0.3.4 Ticket 过期校验再次依赖普通节点墙钟

v4.0 要求 listener 校验 `claim_before`，但普通 listener 可能没有可靠 NTP。最终 Join 本来就必须到达控制端，因此没有必要让 listener 依据不可靠时钟作最终拒绝。

v5.0 规定控制端时钟是首次 claim 过期判断的唯一权威；listener 只校验签名和静态绑定字段。

### 0.3.5 Activation batch 的部分成功状态没有安全证明

v4.0 允许按拓扑 batch 并行 ACTIVATE，但只验证 OldSnapshot 和 NewSnapshot，没有验证一个 batch 内任意子集先成功时的 MixedSnapshot。并行部分成功可能形成瞬时环路或黑洞。

v5.0 把 v1 ACTIVATE 冻结为单节点串行：

- PREPARE 可以并行；
- ACTIVATE 每个 batch 恰好一个节点；
- 编译器必须模拟每个激活前缀的 MixedRuntimeView；
- 任一前缀导致幸存流不可达或成环即拒绝 changeset。

后续版本若要并行，必须新增对任意部分子集的证明，不得直接把 batch size 调大。

### 0.3.6 在线修改全网 MTU 的事务语义不完整

MTU 不只是一个普通 FIB 字段。增大和减小 MTU 时，OS TUN、内存 TUN、转发器接收上限和 PMTU 行为需要不同的过渡语义。v4.0 把 `UpdateNetworkMTU` 当作普通 Epoch changeset，容易在混合版本期间丢包。

v5.0 删除在线 `UpdateNetworkMTU`。网络存在任何非控制 active 节点后，`overlay_mtu` 在 v1 中不可变。需要修改时必须重建网络或升级到以后专门定义 MTU maintenance protocol 的版本。

### 0.3.7 策略模型无法精确区分源节点

v4.0 固定 `src_set = subtree(policy.node_id)`，无法表达“只让子树中的某一个节点使用某条路径”，也无法处理多个源选择器重叠时的确定性。

v5.0 增加显式 `source_mode = exact | subtree` 与 `source_node_id`，并在编译时把策略展开为精确 `(src /32, dst /32) -> link`。Agent 不直接解释高层 selector。

### 0.3.8 目标前缀会匹配未分配 Overlay 地址

v4.0 允许 Agent 直接使用较宽 `dst_prefix`。全节点对模拟只覆盖 active 节点，因此未分配地址可能命中策略并进入未验证路径。

v5.0 规定高层 `dst_prefix` 只用于编译期选择 active/pending 合法节点；下发给 Agent 的 policy route 必须是精确目的节点 `/32`，允许的 CIDR 压缩必须集合完全等价。

### 0.3.9 在线删除顺序可能先造成黑洞

v4.0 先向目标发送 Uninstall，再运行幸存网络清理 Epoch。若目标是业务中转节点，目标先停机会立即造成黑洞。

v5.0 改为三段式删除：

1. `REMOVE_PREPARE` 只让 Launcher durable 接管删除意图，Agent 继续运行；
2. 幸存网络先完成 reroute/detach，并在父节点 Transition 中临时保留删除控制能力；
3. commit_decided 后再发送 `REMOVE_EXECUTE`，目标 durable 接受后才停止 Agent，最后允许父节点 Finalize 清理旧控制 Peer。

### 0.3.10 Release 资产表错误地要求 digest 全局唯一

同一 Launcher 或 Bootstrap 可以被多个版本重复引用。v4.0 的 `UNIQUE(sha256)` 会拒绝合法 Release。

v5.0 增加独立 `asset_blobs` 表，`release_assets` 多对一引用同一 digest。

### 0.3.11 Operation 状态与删除结果不一致

v4.0 Schema 只允许 `succeeded`，删除流程又写入 `succeeded_with_unknown_local_cleanup`。

v5.0 固定：状态仍为 `succeeded`，另用 `outcome_code` 表达 `ok`、`ok_with_warnings`、`unknown_local_cleanup` 等结果。

### 0.3.12 初始配置缺少合法 Epoch 归属

`node_configs.epoch` 非空引用 `epochs`，但初始化又直接创建首个 NodeConfig。v5.0 明确创建合成 `epoch=0`，状态为 `finalized`，作为网络初始化基线。

### 0.3.13 MTU Probe 无法单独阻止 WireGuard 外层 UDP 分片

给 IP-in-IP plaintext 设置 DF 只约束 WireGuard 里面的 IPv4 包；真正经过公网的是 WireGuard UDP/IP 外层。如果 UDP Socket 仍允许分片，Probe 可能成功，但真实 underlay 仍发生 IP fragment。

v5.0 增加 Linux `AnylinkBind`：取得 wireguard-go 的 UDP Socket fd，强制开启 PMTU/DF 和 error queue；`EMSGSIZE` 或 Packet Too Big 直接使链路准备失败，不允许静默降级。

### 0.3.14 同一管理端口的 TLS 客户端证书语义不明确

浏览器 UI、首次 Join 和 active 节点控制流共用端口。使用“可选客户端证书”会导致浏览器证书提示、资产鉴权含糊以及不同协议误入同一处理器。

v5.0 按 ALPN 选择独立 TLS 配置：`anylink-ctl/1` 与 `anylink-asset/1` 强制 mTLS；`h2/http1.1` 不请求客户端证书，仅承载 UI、Join Session 和固定 digest Bootstrap。

### 0.3.15 上行 path 若由 source 签名，必须让 source 和 relay 都拥有完整授权信息

普通节点只知道直接父节点时，无法签出完整 source-to-controller path；中间 relay 若没有后代签名公钥，也无法验证 source 是否被 child 冒充。

v5.0 把完整 `control_path_to_controller` 和 `authorized_upstream_sources(node_id, sign_pubkey, first_hop_child)` 编入 NodeConfig。Join/removing 临时来源必须使用 operation-bound authorization。

### 0.3.16 “不依赖可靠墙钟”不能被误解为 TLS 可以接受 1970 年时钟

控制消息重放不应依赖窄时间窗口，但 X.509 证书验证仍需要大致正确的日期。完全忽略证书期限会破坏 mTLS 安全边界。

v5.0 明确：不要求 NTP 级同步，但系统日期必须落在证书有效期的合理范围；明显错误时 fail-stop 并返回 `clock_out_of_range`。只有首次固定 SPKI 的 Bootstrap 二进制下载允许使用专用校验器绕过公网 CA/hostname/date。

## 0.4 最终评估

完成本版修订后，Anylink v1 可以进入分阶段编码，但必须满足两个条件：

1. 先完成 M0/M1 的真实 Linux netns 和故障注入，不允许先堆 UI；
2. 后续 AI 每次只实现本文明确的一个里程碑，并以本文件中的接口、状态机和验收项为准，不得自行加入动态路由、控制父迁移、并行 ACTIVATE、在线 MTU 修改、证书轮换或多控制端。

本文件中出现“必须”“禁止”“唯一”“恰好”的地方均为测试级约束，不是建议。

# 1. 架构冻结

Anylink v1 正式冻结为：

- **运行平台**：Linux + systemd，支持 `amd64` 与 `arm64`；需要 root 或等价的 `CAP_NET_ADMIN`、TUN 和绑定端口权限。
- **数据面**：每节点一个内嵌 `wireguard-go Device` + 一个真实 Overlay TUN + 一个内存 WG TUN + IP-in-IP + 用户态 FIB。
- **节点身份**：每节点一个 Overlay IPv4 `/32`、一个 Transport IPv4 `/32`、一套 WG 密钥、一套 TLS 密钥、一套节点消息签名密钥。
- **控制面**：严格控制树上的 underlay TLS 1.3 持久控制流，不依赖 Overlay 和业务 FIB。
- **路由模型**：控制端集中编译，节点执行不可变 NodeConfig；高层策略使用显式源选择器和目标前缀，Agent 只执行编译后的精确 `(src /32, dst /32) -> link` 表。
- **链路模型**：一对节点最多一条物理链路；次链路建立后默认没有任何业务 FIB 引用，因此严格休眠。
- **事务模型**：全局最多一个逻辑提交前 Epoch；PREPARE 可并行，ACTIVATE 在 v1 中严格单节点串行；`commit_decided` 后按节点异步 Finalize，并允许不相交节点进入后续 Epoch。
- **节点接入**：一次性 Join Ticket + Join Bundle + 监听方 Bootstrap Session + Provisioning 状态机。
- **资产分发**：只有控制端访问公网 Release 源；普通节点通过父节点内容寻址缓存获取 Bootstrap、Agent 和更新包。
- **更新模型**：双 slot Agent，最深叶节点到根，控制端最后更新；Launcher v1 不在线更新。
- **明确不做**：
  - 控制面高可用；
  - 备用控制父；
  - 自动控制父迁移；
  - LocalRejoin；
  - 在线 CA 双信任轮换；
  - 内核 WireGuard；
  - BGP/OSPF；
  - 二层网络；
  - IPv6 Overlay；
  - 节点公网 NAT 出口；
  - 同一节点对之间的并行多链路聚合；
  - 在线修改全网 Overlay MTU。

正式支持规模：

- 节点数 `N <= 200`；
- 物理链路数 `L <= 500`；
- 单节点直连 Peer 建议不超过 64，硬限制 128；
- 典型部署为 5–80 个节点。

---

# 2. 产品目标、假设与边界

## 2.1 必须实现

1. 不调用系统 `wg`、`wg-quick`，不要求内核 WireGuard 模块。
2. 每节点只要求两个固定监听端口：
   - 一个 UDP WireGuard 端口；
   - 一个 TCP/TLS 管理端口。
3. 发起方可以位于 NAT 后；发起方主动向监听方发送 WireGuard 握手和控制连接。
4. 监听方通过 WireGuard 的已认证 endpoint roaming 学习发起方实际 UDP 源地址。
5. 所有节点通过 Overlay 地址互访；Anylink 不接管普通公网流量。
6. 次链路在创建完成后不得自动改变任何业务路径。
7. 控制端 Web UI 支持：
   - 创建 Join；
   - 创建、修改和删除次链路；
   - 节点重命名；
   - 策略创建、删除和路径预览；
   - endpoint 更新；
   - 版本分发；
   - 节点删除；
   - 全网卸载；
   - Operation、Epoch 和故障状态查看。
8. 普通节点无需访问 GitHub 或其他公网下载源。
9. 所有配置变更必须可恢复、可审计、可幂等重试。

## 2.2 环境假设

- 每个节点有可用的 Linux TUN。
- 控制父管理 endpoint 在节点接入时从子节点方向可达。
- 监听方 UDP endpoint 从发起方方向可达。
- 节点本地管理员可信；获得 root 的攻击者被视为可完全控制该节点。
- 节点系统时钟必须足以完成 X.509 有效期校验，例如年份和日期大致正确；不要求各节点具备 NTP 级同步，控制消息重放保护也不依赖窄时间窗口。
- 首次 Bootstrap 的 SPKI Pin 校验不依赖公网 CA 或 DNS 身份，但进入正式 mTLS 前若本机时间明显越界，安装必须以 `clock_out_of_range` 停止并要求本地修正。
- v1 不保证控制父失效后的远程管理能力。
- DNS endpoint 依赖节点本地 DNS；若节点无法解析该域名，应使用 IP 或提供可达的内部 DNS。

## 2.3 非目标

- 不提供互联网代理、出口 NAT、DNS 接管和透明代理。
- 不为任意 LAN 网段做路由发布；v1 只路由节点自身 Overlay `/32`。
- 不承诺对恶意基础设施节点实现零信任隔离。
- 不保证业务零丢包；事务目标是避免持久黑洞和持久环路，短暂在途丢包可以接受。

---

# 3. 核心术语与不变量

## 3.1 术语

| 术语 | 定义 |
|---|---|
| Network ID | 初始化时生成的网络 UUID，进入证书 URI SAN、Ticket 和所有签名信封 |
| 控制端 | 根节点，运行控制器、Web UI、CA、签名器、Release 管理器和 SQLite |
| Agent | 所有节点上运行的数据面和控制面进程；控制端也运行 Agent 能力 |
| Launcher | systemd 唯一入口，负责启动 current slot、切换、回滚和卸载 |
| 物理链路 | 两节点间的一组 WireGuard Peer 配置，具有 listener/initiator 角色 |
| 控制链路 | 新节点首次接入形成的物理链路，同时确定固定控制父关系 |
| 次链路 | 非控制链路；只提供可选数据面邻接，不承载控制流 |
| Overlay 地址 | 应用可见、写入 `anylink0` 的节点身份 IPv4 `/32` |
| Transport 地址 | WireGuard 明文内层 IP-in-IP 外层地址，仅用于 Peer 选择和认证 |
| ActiveSnapshot | 控制端已逻辑提交的全局正式状态 |
| CandidateSnapshot | ActiveSnapshot 应用一个 changeset 后的候选状态 |
| NodeConfig | 某节点在某 config_version 下的完整不可变配置 |
| Transition | 节点已激活新 FIB，但保留新旧资源并集的运行状态 |
| Epoch | 一次全网逻辑配置事务 |
| commit_decided | 控制端全体参与者已确认 ACTIVATED 后作出的不可逆全局决定 |
| Finalize | commit_decided 后各节点切换 durable active ref 并清理旧资源 |
| Operation | 面向用户的异步业务操作，可关联零个或一个 Epoch |
| Join Bundle | 安装命令携带的初始信任材料和 Ticket 包 |

## 3.2 必须始终成立的不变量

1. 每个非控制节点恰好有一个 active 控制父。
2. 控制父图必须是以控制端为根的有向树，不允许环。
3. 每个节点恰好一个 WG Device、一个 WG 私钥和一个固定 UDP 监听端口。
4. 每个远端节点在本节点 WG Device 中最多一个 Peer。
5. 同一无序节点对最多一条 live 物理链路。
6. Peer 的 `AllowedIPs` 只能是远端 Transport `/32`。
7. Overlay 地址不得进入 WireGuard AllowedIPs。
8. 任何业务下一跳必须是当前节点的 active 物理直连邻居。
9. 任何 NodeConfig 必须能独立恢复节点运行，不依赖控制端临时内存。
10. PREPARE 命令发送前，Epoch、配置、参与者和命令必须全部持久化。
11. ACTIVATE 后，租约和本地 GC 不得自行删除该 Epoch 拥有的资源。
12. commit_decided 后禁止业务回滚，只允许继续 Finalize 或删除故障节点。
13. 地址、node_id、证书序列、Ticket jti 和已发布 command_id 永不复用。
14. 所有路由模拟、ACL、UI 路径预览和 Agent 转发使用同一选路语义。
15. 所有中间控制节点只转发控制端签发的原始下行信封，不派生命令。

---

# 4. 拓扑、地址与 endpoint

## 4.1 物理链路图

链路记录：

```text
link_id
listener_node_id
initiator_node_id
listener_endpoint_host
listener_wg_endpoint_port
listener_mgmt_endpoint_port   // 仅控制链路需要
kind = control | secondary
```

含义：

- initiator 主动访问 listener；
- listener 的 WireGuard Peer 不预设 endpoint；
- initiator 的 WireGuard Peer 配置 listener endpoint；
- 数据包可以双向经过同一链路；
- listener/initiator 只描述 underlay 建链角色，不描述业务流量方向。

约束：

- `listener_node_id != initiator_node_id`；
- 同一节点对最多一条 live 链路；
- 物理图允许环；
- 只有 `state=active` 链路可被 FIB 引用；
- 次链路 active 只代表 Peer 可用，不代表已被任何业务流使用。

## 4.2 控制树

对于每个非控制节点：

```text
control_parent_id = 控制链路 listener_node_id
control_link_id   = 首次 Join 创建的 control link
```

控制树用于：

- 控制消息路由；
- 版本文件分发；
- 默认业务上行；
- 子树计算；
- 路由编译；
- 删除与全网卸载顺序。

v1 不支持：

- 改变 `control_parent_id`；
- 自动选举新父；
- 将次链路提升为控制链路；
- 控制链路单独删除。

控制父失效时：

- Agent 保持数据面按最后配置运行；
- 持续重连原父 endpoint；
- 不通过次链路建立备用控制流；
- 管理员必须在节点本地卸载，然后以新 node_id 重新 Join。

## 4.3 默认地址池

```text
Overlay CIDR   = 198.18.0.0/16
Transport CIDR = 198.19.0.0/16
```

初始化校验：

- 两个池不得重叠；
- 必须为 IPv4；
- 可用地址数必须大于配置的 `max_nodes + reserve`；
- 不得与本机接口、路由、Docker/Podman、VM、VPN 或已知隧道冲突；
- 控制端把冲突检测结果写入安装报告。

推荐分配：

- 控制端取得每个池中的第一个可用地址；
- 后续地址按单调游标分配；
- 不因节点名称、树位置或删除而回收；
- 地址分配一旦进入持久事务即视为烧毁，失败 Join 也不复用。

## 4.4 固定监听端口

每节点：

| 字段 | 协议 | 用途 |
|---|---|---|
| `wg_port` | UDP | 单个 WireGuard Device 监听端口 |
| `mgmt_port` | TCP/TLS | 控制流、Bootstrap Session、资产服务和控制端 UI |

允许 NAT 端口映射：

- 节点本地 `wg_port` 与链路记录中的外部 `listener_wg_endpoint_port` 可以不同；
- 节点本地 `mgmt_port` 与控制链路外部端口可以不同；
- UI 默认填入节点保存的本地端口，管理员可覆盖外部映射端口。

## 4.5 endpoint 解析

`endpoint_host` 可以是 IPv4、IPv6 或 DNS 名称。

规则：

1. IP 必须使用规范格式保存；IPv6 必须配合方括号格式显示。
2. DNS 名称转换为小写 ASCII，拒绝空格、控制字符和 URL path。
3. Agent 每次新建连接都重新解析 DNS。
4. WireGuard endpoint 在以下情况重新解析并更新：
   - DNS TTL 到期；
   - 连续握手失败达到阈值；
   - 控制端签发 endpoint 更新；
   - 网络切换事件。
5. 保留最近一次成功解析的地址，仅作为短期失败兜底；不得永久忽略 DNS 变更。
6. DNS 解析结果不得改变预期节点身份；TLS 身份以证书 URI SAN 中 node_id 为准。

---

# 5. 数据面设计

## 5.1 单 Device、多 Peer 模型

每个节点只创建：

```text
1 个 wireguard-go Device
1 个内存 WG TUN
1 个 UDP Bind，listen_port = 节点 wg_port
N 个 Peer，N = 本节点物理邻居数
```

每个 Peer：

```text
public_key          = 远端节点 WG 公钥
allowed_ip          = 远端 transport_ip/32
endpoint            = 仅当本节点是 initiator 时配置
persistent_keepalive= 仅当本节点是 initiator 时默认 25 秒
```

监听方 Peer：

```text
endpoint = unset
persistent_keepalive = 0
```

WireGuard 在收到远端已认证报文后自动把该 Peer endpoint 更新为最近的源 IP:port。Anylink 不自行信任未认证 UDP 源地址。

禁止：

- 为每条链路启动独立 wireguard-go Device；
- 在多个 Device 上重复使用同一节点 WG 私钥；
- 给 Peer 配置 Overlay AllowedIPs；
- 同一远端公钥配置多个 endpoint 作为并行链路。

## 5.2 为什么使用 Transport + IP-in-IP

WireGuard AllowedIPs 同时决定：

- 明文包根据目标地址选择哪个 Peer；
- 入站明文包的源地址是否属于完成认证的 Peer。

Anylink 让 WG 只处理一跳邻接：

```text
AllowedIPs(remote peer) = remote_transport_ip/32
```

业务包再封装一层 IPv4：

```text
inner packet:
  src = 业务源节点 Overlay
  dst = 业务目标节点 Overlay

IP-in-IP outer packet:
  src = 当前转发节点 Transport
  dst = 下一跳节点 Transport
  protocol = 4
  ttl = 64
```

由此：

- WireGuard 只知道下一跳；
- 用户态 FIB 决定完整业务路径；
- 新 Peer 不会因为 AllowedIPs 自动抢占 Overlay 路由；
- 次链路可以已握手但没有业务流量。

## 5.3 TUN 模型

真实 OS TUN：

```text
name       = anylink0
mode       = L3 / IFF_TUN / IFF_NO_PI
address    = self_overlay_ip/32
route      = overlay_cidr dev anylink0 src self_overlay_ip
mtu        = overlay_mtu
```

内存 WG TUN：

```text
mtu = overlay_mtu + 20
```

v1 只处理 IPv4 Overlay：

- 真实 TUN 不安装 IPv6 Overlay 路由；
- 从真实 TUN 或 WG TUN 读到非 IPv4 报文时计数并丢弃；
- IPv6 Overlay 留待未来版本单独设计，不复用 protocol 4 封装。

Linux 初始化必须：

- 检查 `/dev/net/tun`；
- 检查现有 `anylink0` 是否属于本实例；
- 禁止覆盖未知同名接口；
- 根据发行版和现有策略检查 `rp_filter`，至少确保 `anylink0` 不被 strict reverse-path filtering 误伤；
- 不启用内核 IP forwarding，业务转发完全在 Agent 内完成。

## 5.4 MTU 与分片规则

定义：

```text
overlay_mtu      = 内层业务 IPv4 包最大长度
wg_plaintext_mtu = overlay_mtu + 20   // IP-in-IP 外层 IPv4 头
```

默认：

```text
overlay_mtu = 1280
wg_plaintext_mtu = 1300
```

最小 underlay 预算必须按地址族计算：

```text
underlay IPv4: overlay_mtu + 20(IPIP) + 32(WG data) + 8(UDP) + 20(IPv4)
underlay IPv6: overlay_mtu + 20(IPIP) + 32(WG data) + 8(UDP) + 40(IPv6)
```

实现必须额外保留库实现所需的批处理/对齐余量；不得把上式当作可以刚好等于链路 MTU 的承诺。

仅给 WG plaintext 的内部 IPv4 头设置 DF，不能约束外层 UDP/IP。Anylink 因此不得把 upstream default Bind 直接交给 Device；必须使用 Linux 专用 `AnylinkBind` 包装，并通过 `PeekLookAtSocketFd` 对 WireGuard UDP Socket 设置：

```text
IPv4: IP_MTU_DISCOVER = IP_PMTUDISC_DO
      IP_RECVERR       = 1
IPv6: IPV6_MTU_DISCOVER = IPV6_PMTUDISC_DO
      IPV6_RECVERR       = 1
```

要求：

- 外层 UDP 不允许内核分片；
- `Send` 返回 `EMSGSIZE` 时关联当前 endpoint/link 并使 Probe 失败；
- 异步 error queue 中的 Packet Too Big/Frag Needed 更新 link PMTU 指标；
- 自定义 Bind 与 pinned wireguard-go 版本一起测试；
- 若任一 socket option 无法启用，Agent 启动失败，不降级为可分片模式。

规则：

1. `overlay_mtu` 是网络初始化参数。
2. 第一台普通节点进入 active 后，v1 中该值永久冻结。
3. v1 不实现 `UpdateNetworkMTU` changeset、单节点 MTU 降级或自动协商。
4. 创建控制链路和次链路时必须执行一跳加密 MTU Probe。
5. Probe 必须验证至少：
   - 64 字节内层包；
   - `overlay_mtu` 字节内层包；
   - underlay IPv4/IPv6 实际地址族；
   - 不依赖 underlay IP 分片。
6. 链路无法承载当前 MTU 时拒绝 Join/AddLink，不允许“先接入再观察”。
7. Agent 不对内层业务包做 IPv4 分片。
8. 转发包大于 `overlay_mtu` 时，不论内层 DF：
   - 丢弃原包；
   - 返回 ICMP Fragmentation Needed；
   - next-hop MTU 填 `overlay_mtu`；
   - 增加 `drop_mtu_exceeded`。
9. 任何来自 WG 的 outer plaintext 大于 `wg_plaintext_mtu` 均拒绝；LinkProbe 的总 plaintext 长度也不得超过该值。

### 5.4.1 LinkProbe 协议

LinkProbe 只在已配置的 Peer 上运行，绕过业务 FIB，但不绕过 WireGuard 认证。

WG plaintext 使用 IPv4 头：

```text
src      = self_transport_ip
dst      = peer_transport_ip
protocol = 253  // experimental/private，Anylink 内部专用
ttl      = 1
DF       = 1
```

payload：

```text
magic       = "ANLKMTU1"  // 8 bytes
kind        = request | response
probe_id    = 128-bit random
link_id     = uint64
payload_len = uint16
padding     = exact length
```

不再增加应用层 HMAC：WireGuard 已经把 plaintext 与唯一 Peer 公钥绑定，outer source Transport 又必须与该 Peer 的 AllowedIPs 一致。额外共享密钥不能防御已攻陷的任一端，只会增加密钥状态。

接收顺序：

1. WireGuard 已认证 Peer；
2. outer src/dst 与 link 两端 Transport 匹配；
3. protocol 253；
4. magic、link_id 和长度正确；
5. request 通过同一 Peer 原路响应；
6. response 与 pending probe_id 匹配。

Probe 超时默认 5 秒，最多 3 次；失败即链路准备失败。Probe 报文不得进入业务统计和业务 ACL。

## 5.5 收包校验

从 WG TUN 读到 outer packet 后，必须按顺序检查：

1. IPv4 版本和最小头长度；
2. 总长度与实际 buffer 一致；
3. outer header checksum；
4. `outer.dst == self_transport_ip`；
5. `outer.src` 对应唯一 active/prepared Peer；
6. 该 Transport `/32` 确实属于完成 WireGuard 认证的远端 Peer；
7. 若 `protocol == 253`：按 LinkProbe schema 处理，处理结束，不进入业务 FIB；
8. 否则必须 `protocol == 4`；
9. inner packet 是合法 IPv4 且不是 fragment；
10. inner src 和 dst 位于 Overlay CIDR；
11. inner dst 对应 active 或本 Epoch 合法的 pending 节点；
12. 按链路方向执行入口 ACL。

任一失败：

- 丢弃；
- 增加细分 drop counter；
- 进行速率限制日志；
- 不向未认证来源返回 ICMP。

## 5.6 本机发包校验

从真实 `anylink0` 读取的包必须满足：

```text
inner.src == self_overlay_ip
inner.dst ∈ overlay_cidr
```

否则丢弃。

这不是对 root 攻击者的安全边界，而是防止配置错误、错误绑定和普通进程异常源地址污染路由状态。

## 5.7 转发流程

```text
read packet
  -> parse
  -> validate source/destination
  -> if local destination: write anylink0
  -> else resolveNextHop
  -> apply TTL and MTU rules
  -> build new IP-in-IP outer header
  -> write to WG in-memory TUN
```

过境包：

```text
if inner.ttl <= 1:
    drop
    rate-limited ICMP Time Exceeded
else:
    inner.ttl--
    update IPv4 checksum incrementally or fully recompute
```

本机源发包不额外递减 TTL；最终目的节点交付前也不递减。

## 5.8 ICMP 规则

必须支持：

- Destination Unreachable / Host Unreachable；
- Fragmentation Needed；
- Time Exceeded。

约束：

- ICMP 源地址使用当前节点 Overlay 地址；
- ICMP 目标为原 inner source；
- ICMP 错误正文包含原 IPv4 头和至少前 8 字节；
- 不对 ICMP error 再生成 ICMP error；
- 广播、多播、无效源地址不生成 ICMP；
- 每类、每源和全局都要限速；
- ICMP 本身通过同一共享 FIB 路由。

## 5.9 并发、队列和背压

Agent 数据面至少包含：

- OS TUN reader；
- WG TUN reader；
- 有界转发队列；
- 有界 buffer pool；
- 每 Peer 发送统计；
- shutdown context。

禁止无限 channel。

队列满时：

- 丢弃新包或按明确策略丢弃最旧包；
- 增加 `drop_queue_full`；
- 不得阻塞控制面和 Journal fsync；
- UI 显示持续拥塞告警。

---

# 6. 路由与策略

## 6.1 路由作用域

v1 只路由节点自身 Overlay IPv4 `/32`。

用户策略的 `dst_prefix`：

- 必须完全位于 Overlay CIDR；
- 只是控制端的编译期选择器；
- 编译时展开为其中所有 active 或 Candidate 合法节点的精确 Overlay `/32`；
- 若展开结果为空则拒绝；
- Agent 不得直接保存可能覆盖未分配地址的宽前缀；
- 不允许 `0.0.0.0/0`、普通 LAN、互联网地址或任意非 Overlay 地址。

因此全节点对模拟覆盖了 Agent 实际能够转发的全部业务目的地址。

## 6.2 高层策略模型

策略记录：

```text
policy_id
anchor_node_id       // 策略实际生效的转发节点
source_mode          // exact | subtree
source_node_id       // exact 节点或 subtree 根
canonical_dst_prefix
via_link_id
state
```

语义：

> 当业务包真实到达 `anchor_node_id`，其 inner source 符合 source selector，inner destination 位于编译期目标节点集合时，从 `via_link_id` 转发。

约束：

1. `anchor_node_id`、`source_node_id` 必须在 Candidate 中合法。
2. `via_link_id` 必须是 anchor 的 active 物理直连链路。
3. `source_mode=exact` 只匹配一个源节点。
4. `source_mode=subtree` 在每次编译时展开为控制树中该节点及全部后代。
5. 策略不保证流量一定经过 anchor；若实际路径不经过，策略对该流无效，UI 必须显示 `inert_for_flow`。
6. 不允许手工 priority。重叠策略必须按下述规则唯一决定，否则 Candidate 拒绝。

## 6.3 策略展开与冲突规则

编译器把每条高层策略展开为若干候选：

```text
(anchor_node, source_node, destination_node) -> via_link
```

对同一个三元组，选择顺序：

1. `source_mode=exact` 优先于 `subtree`；
2. 两者都是 subtree 时，控制树深度更深的 `source_node_id` 更具体；
3. 目标前缀长度更长者优先；
4. 若以上比较后仍有两条不同 policy 或不同 via，则判定 `ambiguous_policy`，拒绝 Candidate。

不得使用数据库行顺序、创建时间、policy_id 大小或 Go map 迭代顺序作为 tie-break。

编译后的 Agent 表只包含：

```text
src_overlay /32
dst_overlay /32
via_link_id
policy_id
```

Agent 不再解释 `exact/subtree/prefix`。

## 6.4 编译后的 FIB

每节点 NodeConfig 包含：

```text
self_overlay_ip
self_transport_ip
peer table
exact policy routes
control-subtree routes
default parent link or none
ingress ACL
```

唯一查找顺序：

1. `dst == self_overlay_ip`：Local；
2. exact policy key `(src,dst)`：Forward；
3. 控制子树精确目的 `/32`：Forward；
4. 非根节点默认控制父：Forward；
5. 根节点无匹配：DropNoRoute。

同一个 `(src,dst)` 在 exact policy table 中最多一项。

## 6.5 控制子树路由

地址不按树位置分配，默认生成：

```text
每个目标节点 overlay /32 -> 目标所在直接控制子树的 child link
```

例：节点 N 的直接控制子节点 A 的子树包含 A/C/D：

```text
A.overlay/32 -> link(N,A)
C.overlay/32 -> link(N,A)
D.overlay/32 -> link(N,A)
```

CIDR 压缩只有在覆盖集合与原 `/32` 集合完全相等时允许；不得包含未分配地址、其他节点或 pending/removed 节点。

## 6.6 共享 resolver 接口

唯一语义接口：

```go
type DecisionKind uint8
const (
    DecisionLocal DecisionKind = iota
    DecisionForward
    DecisionDrop
)

type DropReason string
const (
    DropNoRoute          DropReason = "no_route"
    DropNonOverlay       DropReason = "non_overlay_address"
    DropInvalidNextHop   DropReason = "invalid_next_hop"
)

type RouteDecision struct {
    Kind     DecisionKind
    LinkID   LinkID
    PolicyID PolicyID
    Reason   DropReason
}

func ResolveNextHop(
    view RoutingView,
    current NodeID,
    src netip.Addr,
    dst netip.Addr,
) RouteDecision
```

`RoutingView` 必须能提供当前节点的“已编译精确表”，而不是在 resolver 内访问数据库或重新展开策略。

禁止：

- UI、ACL、Compiler、Agent 各写一套选路；
- resolver 访问墙钟、网络、随机数或日志副作用；
- 非 Overlay 地址进入 default；
- 宽 policy/subtree route 匹配未分配地址；
- 下一跳不是当前 active/prepared 直连 Peer。

对“位于 Overlay CIDR 但当前未分配”的目的地址：

- exact policy 和 exact subtree route 都不会命中；
- 非根节点只允许沿固定控制父 default 单调上行；
- 根节点返回 DropNoRoute；
- 因控制父图是树，该路径不能形成环。

## 6.7 路径模拟

```go
func SimulateFlow(
    view RoutingView,
    sourceNode NodeID,
    destinationNode NodeID,
) FlowTrace
```

记录：

```text
source/destination
每一跳 node_id
每一跳 link_id
policy_id 或 default reason
最终结果
loop node
最大跳数是否耗尽
```

规则：

- 初始 `src = source.overlay`，`dst = destination.overlay`；
- 最大跳数 `max(2*N, 32)`；
- 节点第二次出现立即判环；
- 到达 destination 才算 delivered；
- 到达其他 Local、未知节点、非法 next hop 都是失败；
- Candidate 的所有必须保持流必须 delivered 且无环。

## 6.8 MixedRuntimeView

事务期间每个节点可能运行 OldConfig 或 NewConfig：

```go
type NodeRuntimeChoice uint8
const (
    RuntimeOld NodeRuntimeChoice = iota
    RuntimeNew
)

type MixedRuntimeView struct {
    Old      SnapshotRuntime
    New      SnapshotRuntime
    Choice   map[NodeID]NodeRuntimeChoice
}
```

resolver 在节点 X 上只读取 `Choice[X]` 对应的 FIB；Peer/ACL 可使用 Transition union，但 FIB 绝不 union。

编译器必须模拟 ACTIVATE 序列的每个前缀。对于普通变更，旧 active 节点之间的全部有序流在每个前缀都必须 delivered。Join/Remove 的例外集合见第 14 章。

## 6.9 次链路严格休眠

新次链路创建完成后：

- Peer 存在；
- initiator keepalive 和 LinkProbe 可产生控制流量；
- exact policy、subtree route、default route 的引用计数全部为 0；
- 普通业务不会使用。

UI 分开显示：

```text
link health: up | degraded | down
business reference count: integer
business use: referenced | unreferenced
```

# 7. 入口 ACL

## 7.1 v1 安全边界

仅检查物理角色方向：

```text
initiator -> listener
```

反方向：

```text
listener -> initiator
```

不做 inner source ACL。

原因是 v1 把节点视为受信基础设施，ACL 主要用于阻止错误源地址、错误路由和 initiator 侧的简单冒用，不宣称完整双向零信任。

## 7.2 精确推导算法

对于 CandidateSnapshot 中所有有序节点对：

```text
for each source S:
  for each destination D, D != S:
    trace = SimulateFlow(candidate, S, D)
    if trace is not delivered:
        reject candidate

    for each directed hop I -> N in trace:
        if physical role on link is initiator I and listener N:
            ACL[N, link].allow_sources.add(S.overlay)
```

结果：

```text
IngressACL(listener_node, link_id) = exact source /32 set
```

这比“子树 + 策略补丁”更可靠，因为它自然覆盖：

- 多个策略组合；
- 策略未实际经过配置节点；
- 次链路回流；
- 控制树默认路由；
- 策略覆盖后的真实路径。

## 7.3 Transition ACL

节点处于 Transition 时：

```text
RuntimeACL = OldACL ∪ NewACL
```

COMMIT 后切为 NewACL；ROLLBACK 后切回 OldACL。

ACL 配置使用排序后的地址集合和稳定哈希。允许无损 CIDR 压缩，但不得扩大允许集合。

## 7.4 查包顺序

listener 收到 initiator Peer 的 inner packet：

1. 根据 outer source transport 确认 link；
2. 判断本节点在该 link 中是否为 listener；
3. 若是，检查 inner source 是否在 RuntimeACL；
4. 再执行本机交付或 FIB。

ACL 拒绝不返回 ICMP，防止形成探测反馈。

---

# 8. 控制面协议

## 8.1 管理端口复用

单个 `mgmt_port` 上使用 TLS ALPN：

| ALPN | TLS 客户端证书 | 用途 |
|---|---:|---|
| `anylink-ctl/1` | 必须 | 持久控制流 |
| `anylink-asset/1` | 必须 | active/provisioning 节点的内容寻址资产下载 |
| `h2` | 不请求 | Web UI、Join claim/session、公开 Bootstrap 下载 |
| `http/1.1` | 不请求 | 上述 HTTPS 的兼容回退 |

TLS 分流契约：

1. 最低和最高均为 TLS 1.3，禁止明文控制协议。
2. Listener 必须在 `tls.Config.GetConfigForClient` 中根据 ClientHello 的 ALPN offer 选择独立配置；不得用一个 `VerifyClientCertIfGiven` 配置覆盖全部协议。
3. offer 包含 `anylink-ctl/1` 时，只选择 ctl 配置，`ClientAuth=RequireAndVerifyClientCert`，`NextProtos` 只包含该协议。
4. offer 包含 `anylink-asset/1` 时，只选择 asset 配置，同样强制网络 CA 客户端证书，并在应用层校验证书 node_id 的资产授权。
5. 浏览器/Bootstrap HTTPS 配置不发送 CertificateRequest，避免浏览器证书提示；权限由 UI Session、Ticket、Bootstrap Session 和具体 path 决定。
6. 同一连接只进入一个协议处理器；ALPN 不匹配、协议降级或在 h2 路径发送控制帧都必须拒绝。
7. 公开匿名读取只允许 Join Bundle 固定 digest 指向的 Bootstrap 二进制；Agent、Launcher、manifest、signature 和其他 blob 均不得匿名读取。

## 8.2 节点 TLS 身份

节点证书 URI SAN：

```text
spiffe://anylink/<network_id>/node/<node_id>
```

验证控制父时：

1. 验证网络 CA；
2. 验证 Network ID；
3. 验证 URI SAN node_id 等于预期父节点；
4. 检查证书期限；
5. 检查本地授权状态。

DNS SAN 只用于浏览器或可选域名兼容，不作为 Agent 的节点身份依据。endpoint 从 IP 改成域名不会改变节点身份。

## 8.3 控制流连接

每个非控制节点主动连接父节点：

```text
TCP -> TLS 1.3 -> ALPN anylink-ctl/1 -> mTLS
```

连接参数：

- TCP keepalive；
- 应用 ping/pong；
- 指数退避 1s、2s、4s，最大 60s；
- 加 0–20% jitter；
- 每次重连重新解析 endpoint；
- 连接建立后发送 hello。

父节点接受条件：

- 对端证书 node_id 与 hello 一致；
- 对端是 active control child；或
- 对端是当前 Provisioning/Epoch 明确授权的 pending child；或
- 对端是 removing child，且存在 operation-bound deletion capability；
- pending 授权绑定 jti、pending node_id、link_id 和证书序列；
- deletion capability 绑定 operation_id、child node_id、parent node_id、cert serial、允许命令集合和最大生命周期，并在删除完成后立即撤销。

## 8.4 帧格式

```text
uint32 big-endian frame_length
frame_payload
```

限制：

- 单帧最大 1 MiB；
- 长度 0 非法；
- 超限立即关闭连接并计数；
- 文件不得通过控制帧传输。

顶层帧：

```text
hello
ping
pong
envelope_up
envelope_down
up_ack
up_nack
protocol_error
```

具体注册表见第 32 章；未注册 type 必须关闭连接或返回明确协议错误。

## 8.5 下行签名信封

逻辑字段：

```json
{
  "v": 1,
  "network_id": "uuid",
  "command_id": "uuid",
  "operation_id": "uuid-or-empty",
  "type": "config_prepare",
  "path": [1, 3, 7],
  "epoch": 12,
  "issued_at": 1720000000,
  "expires_at": 0,
  "payload": {},
  "signature": "base64url"
}
```

签名输入：

- 移除 `signature` 字段；
- RFC 8785 JCS 规范化；
- Ed25519 签名；
- command_id 全局唯一。

规则：

- transactional 命令在 Epoch 未终结前不依赖墙钟过期；
- `expires_at` 是控制端停止首次派发的截止时间，不是普通节点单独依赖本地墙钟拒绝命令的安全边界；
- 目标节点主要依赖 command_id 幂等、expected epoch/config/snapshot/object state 等前置条件拒绝延迟命令；
- 节点时钟明显可靠时可把 expires_at 作为附加拒绝条件，但不得误拒事务恢复命令；
- 中间节点转发收到的原始 frame bytes；
- 中间节点不得解析后重新序列化并替换原始字节；
- 目标节点仍必须自行验证控制端签名。

## 8.6 path 验证

控制端为每个最终目标单独签发信封。

中间节点收到后：

1. 验证控制端签名；
2. 确认 path 首元素是控制端；
3. 确认自己在 path 中恰好出现一次；
4. TLS 上一跳身份等于 path 前一元素；
5. path 下一元素是自己的 active/pending 控制子节点；或存在与 operation_id、target node、cert serial、parent 和允许命令类型精确绑定的 deletion capability；
6. deletion capability 只允许 `REMOVE_EXECUTE`、必要的 query 和 ACK，不允许普通配置命令；
7. 若自己不是末元素，只转发；
8. 若自己是末元素，执行命令；
9. path 中任何节点重复则拒绝。

### 8.6.1 上行 path 验证

可靠上行和 heartbeat 都携带：

```text
path = [source, ..., direct child of controller, controller]
```

每个 relay 收到 child frame：

1. 从当前 NodeConfig 的 `authorized_upstream_sources` 按 `src_node_id` 取签名公钥和预期 `first_hop_child_id`；不存在则拒绝；
2. 验证 source 节点签名；
3. path 首元素等于 src_node_id，末元素等于 controller node_id；
4. 自己在 path 中恰好一次；
5. TLS child 身份等于 path 中自己的前一元素，且等于授权记录中的 first-hop child；
6. 自己的 control_parent 等于 path 中下一元素；
7. path 与本地 active/pending/removing authorization 一致；
8. 只转发原始 frame bytes。

控制端最终验证完整 path 等于当前控制树或该 Operation 明确授权的 pending/removing path。路径不符时不处理 seq，不发送 accepted ACK，并记录 `invalid_upstream_path`。

## 8.7 目标命令幂等

目标节点 `commands.db`：

```text
received
executing
succeeded
failed_retryable
failed_final
```

同一 command_id：

- payload hash 不同：安全错误，拒绝；
- succeeded：返回缓存结果；
- executing：恢复或返回 in-progress；
- failed_retryable：按命令类型继续；
- failed_final：返回相同最终错误。

命令成功的定义必须是命令专属的 durable success，不是“写入 socket”或“开始执行”。

## 8.8 上行可靠队列、序号与 ACK

上行分为两类，绝对禁止混用序号空间。

### 8.8.1 可靠业务消息

包括：

- PREPARED/ACTIVATED/COMMITTED/ROLLED_BACK；
- Join/Provisioning 结果；
- Update/Delete/Uninstall 结果；
- command query 响应；
- 安全告警；
- 每次进程启动后的 `boot_announce`。

字段：

```json
{
  "v": 1,
  "network_id": "uuid",
  "msg_type": "config_prepared",
  "src_node_id": 7,
  "path": [7, 3, 1],
  "seq": 1024,
  "payload": {},
  "signature": "base64url"
}
```

源节点规则：

1. `next_seq` 与 outbox 位于同一个本地 SQLite DB。
2. 在单个 `BEGIN IMMEDIATE` 中读取 next_seq、构造 canonical envelope、插入 outbox、next_seq+1。
3. 不使用序号块预留，不允许跳号。
4. 每节点最多一个 reliable message in-flight。
5. 只发送 outbox 中最小 seq；收到有效 up_ack 后删除，再发送下一条。
6. 断线或超时重发完全相同的 canonical bytes。
7. 中间节点无状态转发，不删除源节点 outbox。

控制端规则：

```text
expected_seq = last_acked_seq + 1
```

- `seq == expected_seq`：验证签名和业务幂等，durable 应用结果，再生成 ACK；
- `seq == last_acked_seq` 且 hash 相同：重复消息，重新发送同一 ACK；
- `seq <= last_acked_seq` 且不是最后一条：拒绝 stale；
- `seq > expected_seq`：拒绝 gap，并在控制流上返回 `up_nack(expected_seq)`；
- 同 seq 不同 hash：安全事件，关闭控制流并隔离该节点的新事务参与资格。

控制端只有在“业务处理结果和 last_acked_seq 已在同一事务 durable 提交”之后，才允许发送 ACK。

### 8.8.2 up_ack

ACK 是控制端签名的轻量下行帧，不进入 commands 表：

```json
{
  "v": 1,
  "network_id": "uuid",
  "type": "up_ack",
  "target_node_id": 7,
  "seq": 1024,
  "envelope_hash": "sha256:...",
  "result_code": "accepted",
  "signature": "base64url"
}
```

ACK 可由控制端根据 durable `last_acked_seq/hash` 随时重建。中间节点只转发原始字节。

### 8.8.3 Heartbeat

Heartbeat 不进入 outbox，不占 reliable seq：

```json
{
  "v": 1,
  "network_id": "uuid",
  "src_node_id": 7,
  "path": [7, 3, 1],
  "boot_id": "128-bit-random",
  "heartbeat_seq": 31,
  "payload": {},
  "signature": "base64url"
}
```

- `boot_id` 每次 Agent 进程启动随机生成；
- 本地 TLS hello 向直接父节点声明 boot_id；
- 控制流建立后，节点首先通过 reliable outbox 发送 `boot_announce(boot_id, control_parent_id)`；
- 控制端 durable 接受 boot_announce 后才把该 boot_id 标为 current；
- heartbeat_seq 在该进程生命周期严格递增；
- 控制端只接受 current boot_id，旧 boot_id、倒退或重复 heartbeat 不更新状态；
- 父节点仍必须验证 heartbeat 来自声明该 node_id/boot_id 的当前 child TLS stream；
- heartbeat 只用于观测，不能作为唯一事务 ACK。

## 8.9 ACK 绑定

所有命令 ACK 必须包含：

```text
command_id
target_node_id
epoch
result_state
request_envelope_hash
result_hash
```

控制端检查：

- 签名节点就是命令最终目标；
- command_id 存在；
- target、epoch、请求 hash 完全匹配；
- 不接受中间节点伪造的最终 ACK。


# 9. 密钥、证书与信任链

## 9.1 密钥类型

每个网络：

- 网络 Root CA 密钥；
- 控制端命令签名 Ed25519 密钥；
- Web Session 密钥；
- 项目 Release 公钥为编译时固定的离线发布信任根。

每个节点本地生成：

- WireGuard X25519 私钥；
- TLS 私钥和 CSR；
- 节点消息签名 Ed25519 私钥。

私钥不得上传、不得写入日志、不得进入 Operation payload。

## 9.2 初始 Join 信任

Join Bundle 至少包含：

```json
{
  "bundle_version": 1,
  "network_id": "uuid",
  "ticket": "base64url-signed-ticket",
  "controller_command_pubkey": "base64url",
  "controller_command_pubkey_fingerprint": "sha256:...",
  "network_ca_cert": "pem-or-der-base64",
  "network_ca_fingerprint": "sha256:...",
  "listener_tls_spki_pin": "sha256//...",
  "bootstrap_assets": {
    "linux-amd64": {"sha256": "..."},
    "linux-arm64": {"sha256": "..."}
  }
}
```

Bootstrap 校验：

1. Bundle 内公钥与指纹一致；
2. Ticket 使用 Bundle 中控制端命令公钥验签；
3. Ticket network_id、listener_id 和 endpoint 与 Bundle 一致；
4. 首次 HTTPS 连接使用 listener SPKI Pin；该一次性下载可在自定义校验器中跳过公网 CA/hostname/date，只接受精确 SPKI、TLS 1.3 和 Bundle endpoint，不能复用于其他 API；
5. Bootstrap 文件本身使用命令内固定 SHA-256 校验；
6. 后续 Agent/Launcher 文件使用项目 Release 签名和 manifest hash 校验。

安全边界：

- 用户从 Web UI 复制安装命令的过程是一次性 TOFU；
- 若攻击者能同时篡改整条安装命令、Bundle、公钥和哈希，则无法仅靠目标机器自行发现；
- UI 应显示 Bundle 指纹，允许管理员通过第二渠道核对。

## 9.3 证书有效期

默认：

- Root CA 目标有效期 10 年；
- 节点叶证书目标有效期 9 年；
- 安全余量 180 天。

实际叶证书：

```text
leaf_not_after = min(now + target_leaf_lifetime,
                     ca_not_after - safety_margin)
```

若 CA 剩余有效期小于最小允许值，控制端必须：

- 禁止新 Join；
- UI 显示阻断级告警；
- 要求升级到支持 CA 轮换的后续版本或重建网络。

v1 不支持在线 CA 轮换，不得宣称无中断续期能力。

## 9.4 授权与撤销

证书有效不等于节点有权限。

父节点还必须检查：

- child 是否处于 active；
- 或是否在当前 Provisioning/Epoch 的 pending authorization 中；
- 证书序列是否与控制端配置一致；
- 节点是否 revoked/deleted。

节点删除后：

- 父节点移除控制授权；
- 所有邻居移除 WG Peer；
- 控制端保留证书序列、密钥指纹和 tombstone；
- 旧机器即使持有未过期证书也不能重新加入。

---

# 10. 控制端安装与初始化

## 10.1 控制端是唯一公网 Release 入口

控制端安装允许从 GitHub Release 下载。

官方安装过程：

1. 用户从可信项目页面复制命令；
2. 命令识别 `amd64/arm64`；
3. 下载特定版本 Bootstrap 到临时文件；
4. 使用命令中固定 SHA-256 校验；
5. Bootstrap 使用编译时 Release 公钥验证 manifest 签名；
6. 校验 Agent、Launcher 和资产哈希；
7. 写入 staging；
8. 安装 Launcher；
9. Agent/Control 进入 slot A；
10. 原子创建 `current`；
11. 执行 `anylink control init`；
12. 创建 systemd unit；
13. 启动并做健康检查。

禁止直接执行未经落盘、未经固定哈希校验的 `curl | sh`。

## 10.2 初始化参数

交互输入：

- 控制端从未来子节点方向可达的 endpoint host；
- 外部 WG endpoint 端口；
- 外部 mgmt endpoint 端口；
- 本地 WG 监听端口；
- 本地 mgmt 监听端口；
- 网络名称；
- 管理员密码；
- Overlay CIDR；
- Transport CIDR；
- Overlay MTU；
- 最大支持节点数；
- Web UI 来源 allowlist；
- 可选可信反向代理网段。

必须验证：

- 端口范围和占用；
- endpoint 规范化；
- 地址池不冲突；
- TUN 能力；
- systemd 可用；
- 系统日期处于可接受范围，能够验证即将签发的网络证书；否则返回 `clock_out_of_range`；
- 文件系统支持原子 rename 和 fsync；
- SQLite 目录有足够空间；
- 管理员密码强度。

## 10.3 初始化产物

- Network ID；
- Root CA；
- 控制端命令签名密钥；
- 控制节点 WG/TLS/消息签名密钥；
- 控制节点证书；
- SQLite 数据库和首个 migration version；
- 地址池初始游标；
- 控制节点地址分配；
- 首个 NodeConfig；
- Web Session 密钥；
- Release cache；
- systemd unit；
- 初始化审计记录。

所有敏感目录默认 0700，敏感文件默认 0600。

---

# 11. 普通节点安装与 Join

## 11.1 普通节点不从 GitHub 下载

创建 Join 前，控制端必须确保所选 listener 已缓存：

- amd64 Bootstrap；
- arm64 Bootstrap；
- 当前批准 Agent；
- 当前 Launcher；
- manifest 和 signature。

若 listener 没有资产：

```text
listener <- parent <- ... <- control
```

按 SHA-256 内容地址逐级拉取并缓存。

## 11.2 一行安装命令与匿名 Bootstrap 端点

初始 Bootstrap 是公开二进制，不是秘密。为了消除“先有 Session 才能下载、但先下载才能创建 Session”的循环，唯一匿名路径为：

```text
GET /bootstrap/sha256/<digest>
```

listener 只允许返回：

- 当前控制端批准；
- 已预铺到本地；
- component=bootstrap；
- platform 与 URL 对应；
- digest 完全匹配路径；
- 大小不超过固定 Bootstrap 上限。

该端点：

- 不接受目录列表；
- 不接受 Range 以外的动态参数；
- 不根据客户端输入拼接文件路径；
- 每源 IP 限速；
- 记录 digest 和结果，不记录 Join Bundle；
- 不能读取 Agent、Launcher、配置或任意其他缓存对象。

UI 生成命令的逻辑：

1. 识别 `uname -m`，只允许 `x86_64/aarch64`；
2. 选择对应固定 digest；
3. 使用 HTTPS 下载；
4. TLS 通过 listener SPKI Pin 验证；
5. 再使用命令内固定 SHA-256 校验文件；
6. 写入 `mktemp -d` 创建的 0700 目录；
7. chmod 0700；
8. Join Bundle 通过 stdin 传给 Bootstrap；
9. trap 清理临时目录。

对于 curl 实现，必须同时满足：

```text
--proto '=https'
--tlsv1.3
--fail-with-body
--location-trusted 禁止
--pinnedpubkey <SPKI>
```

当使用 `--insecure` 绕过公网 CA/hostname 校验时，必须仍启用 `--pinnedpubkey`，并在下载后做 SHA-256；不得只使用 `-k`。

不得：

- 把 Ticket 放在 URL query；
- 把 Bundle 写入 Web access log；
- 把私钥放入 CLI 参数；
- Ready 前安装 enabled systemd 服务；
- 允许匿名端点读取非 Bootstrap 资产。

Ticket 出现在 shell history 的风险必须在 UI 明示。默认首次 claim 有效期 15 分钟。

## 11.3 Join Ticket

签名 Ticket：

```json
{
  "v": 1,
  "network_id": "uuid",
  "jti": "uuid",
  "listener_id": 3,
  "listener_endpoint_host": "listener.example.com",
  "wg_endpoint_port": 51820,
  "mgmt_endpoint_port": 8443,
  "issued_at": 0,
  "claim_before": 0,
  "requested_release": "1.0.0"
}
```

`claim_before` 只限制首次 claim，且由控制端时钟作最终判断。listener 不得因本地墙钟偏差直接拒绝。

首次合法 claim 后：

- Ticket 被永久绑定到 claim nonce、密钥指纹和 pending node_id；
- 同一安装实例可以继续轮询，即使时间已超过 claim_before；
- 不同密钥或 nonce 重放必须拒绝。

## 11.4 Bootstrap 本地安装状态

Bootstrap 使用：

```text
/var/lib/anylink-bootstrap/
  install.json
  keys/
  downloads/
  join-bundle.bin
```

`install.json` 状态：

```text
new
keys_generated
claimed
ready_received
agent_staged
service_started
commit_decided
committed
failed
cleaned
```

重跑行为：

- 发现相同 jti 的未完成状态时恢复；
- 不重新生成密钥；
- 不提交不同 nonce；
- 不重复创建 unit；
- 已 committed 返回成功；
- failed 只有在明确可恢复错误时允许继续。

## 11.5 注册请求

Bootstrap 生成：

- WG 密钥；
- TLS 私钥与 CSR；
- 节点消息签名密钥；
- 256-bit install nonce。

请求字段：

```text
Ticket
network_id
listener_id
node display name
architecture
local wg_port
local mgmt_port
WG public key
TLS CSR
node signing public key
install nonce
JCS proof signature
```

proof 使用新节点消息签名私钥签名，证明请求字段属于同一安装实例。

## 11.6 listener Bootstrap Session

listener 收到首次 claim：

1. 验证 SPKI Pin 所对应的 TLS 服务已正常工作；
2. 验证 Ticket 控制端签名；
3. 验证 network_id、listener_id 和静态 endpoint 绑定；不依据本地墙钟最终拒绝 claim_before；
4. 校验 proof；
5. 生成 256-bit `bootstrap_session_token`；
6. 只保存 `SHA-256(token)` 或 `HMAC(server_secret, token)`，不保存明文 token；
7. 持久化 session；
8. 把 claim 作为 listener 签名上行消息发给控制端；
9. 返回 session token 和 session id。

本地状态：

```text
claimed
forwarded
listener_preparing
ready
commit_decided
committed
aborted
failed
```

相同 `jti + nonce + key fingerprints` 重试返回同一 session。

## 11.7 控制端 claim 事务

控制端收到 claim 后，在单个 `BEGIN IMMEDIATE` 中：

1. 验证 listener 签名和来源；
2. 再次验证 Ticket；
3. 使用控制端时钟校验 claim_before，并幂等 claim jti；
4. 创建 pending node tombstone 行；
5. 永久分配 node_id、Overlay、Transport；
6. 创建 pending control link；
7. 创建 join operation；
8. 签发节点证书；
9. 创建 provisioning_session；
10. 生成 provisional NodeConfig；
11. 创建发送给 listener 的 PrepareProvisioning 命令；
12. 提交事务。

地址一旦在该事务提交即不复用。

## 11.8 正确的 Ready 时序

必须严格按以下顺序：

```text
A. claim durable
B. listener 收到 PrepareProvisioning
C. listener 安装临时 WG Peer
D. listener 写 pending control child authorization
E. listener 持久化 prepared resource
F. listener 返回 PROVISIONING_PREPARED
G. 控制端生成并持久化 Ready payload
H. 控制端命令 listener 把 session 标记 ready
I. listener 持久化 Ready payload
J. 新节点轮询得到 Ready
```

任何实现不得在 F 之前执行 G–J。

## 11.9 Ready payload

至少包含：

- node_id；
- Network ID；
- Overlay/Transport 地址；
- 节点证书；
- 网络 CA；
- 控制端命令签名公钥；
- 父节点 ID、WG 公钥、Transport 地址；
- 从新节点到控制端的完整 control path；
- 父节点 WG endpoint；
- 父节点 mgmt endpoint；
- provisional NodeConfig；
- config_version；
- Join operation_id；
- Provisioning lease；
- Release manifest digest；
- Agent/Launcher 资产内容地址。

listener 必须先落盘，再返回给 Bootstrap。

## 11.10 新节点启动顺序

1. 使用 Session Token 获取 Ready；
2. 验证 Ready 的控制端签名和 Network ID；
3. 下载 Agent、Launcher、manifest、signature；
4. 验证项目 Release 签名；
5. 验证每个文件 SHA-256；
6. 原子写 identity、证书和 provisional config；
7. 安装 Launcher；
8. Agent 进入 slot A；
9. 创建 current symlink/ref；
10. 写 systemd unit；
11. 启动 Launcher；
12. Launcher 启动 Agent；
13. Agent 创建 TUN/WG Device 和父 Peer；
14. Agent 建立父控制流；
15. Agent 上报 WG handshake 和 control connected；
16. Bootstrap 前台继续轮询 session；
17. session committed 后输出成功。

Ready 之前禁止 enabled unit；Ready 之后发生失败时必须由 Launcher 执行幂等清理。

## 11.11 Provisioning 验证

控制端必须观察：

- initiator 侧最近 WG handshake；
- listener 侧相同 link_id 和公钥的 handshake；
- 双方 transport 地址一致；
- 新节点控制流已由正确父节点接受；
- provisional NodeConfig 的 artifact_hash 和 semantic_hash 一致；
- MTU 探测通过；
- 新节点 Agent 版本满足兼容要求。

验证通过才创建最终 Join Epoch。

## 11.12 Join Epoch 参与者

Candidate 加入新节点后，编译器重新编译所有节点并用 semantic_hash 比较。

通常受影响节点包括：

- 新节点；
- listener；
- listener 到根的祖先；
- 因子树源集合扩展而变化的策略节点；
- 因精确 ACL 变化的节点。

不得硬编码“只更新新节点和父节点”；以编译结果为准。

## 11.13 Provisioning lease

ACTIVATE 前：

- lease 过期可由控制端 Abort；
- listener 可以在收到控制端签名 Abort 后清理；
- 本地 GC 只能清理从未进入 ACTIVATE 的过期资源。

ACTIVATE 后：

- lease 不再拥有资源；
- 本地时钟、租约和 GC 不得删除资源；
- 只能响应 Epoch COMMIT 或 ROLLBACK；
- 回滚完成后才能处理 ABORT_JOIN。

## 11.14 Join 完成点

全体参与者 ACTIVATED 后，控制端 commit_decided：

- pending node/link 逻辑转 active；
- operation 进入 commit_decided；
- session 进入 commit_decided；
- 开始异步 COMMIT。

只有新节点自身返回 COMMITTED 后：

- Ticket state = committed；
- provisioning_session = committed；
- listener bootstrap session = committed；
- Bootstrap 输出成功并删除临时 Join Bundle。

不要求祖先节点都已 Finalize，但 UI 必须显示仍在 finalizing 的参与者。

---

# 12. 次链路与 endpoint 操作

## 12.1 RemoteAddLink

输入：

- listener node；
- initiator node；
- initiator 视角可达的 listener host；
- 外部 WG endpoint port。

流程：

1. 校验节点 active、在线、无 open participant；
2. 校验无 live 节点对链路；
3. 创建 pending secondary link 和 operation；
4. listener PREPARE：给单一 WG Device 增加无 endpoint Peer；
5. initiator PREPARE：给单一 WG Device 增加带 endpoint Peer；
6. 两端持久化 prepared metadata；
7. initiator 发 keepalive；
8. 双端验证 handshake、key、transport 和 MTU；
9. 创建只影响两端 NodeConfig 的 Epoch；
10. commit_decided 后 link active；
11. 两端 Finalize 后 operation succeeded。

次链路 NodeConfig 中存在，但 FIB 引用计数为 0。

## 12.2 Prepare/Commit 语义

PREPARE：

- 添加或更新 Peer；
- 不把 link 标记为正式 active；
- 不允许正式 FIB 使用；
- 写 prepared resource。

COMMIT：

- prepared link 提升 active；
- 清理 prepared metadata；
- 不删除最终 Peer。

ROLLBACK：

- 若旧状态不存在该 link，则移除 prepared Peer；
- 若是 endpoint 修改，则恢复旧 endpoint；
- 写回旧 durable config。

## 12.3 次链路 endpoint 更新

1. initiator 在旧配置仍有效时解析新 endpoint；
2. PREPARE 更新 Peer endpoint 并主动握手；
3. 监听方确认来自同一公钥的新认证 endpoint；
4. MTU 探测；
5. Epoch ACTIVATE；
6. COMMIT 固化。

失败则恢复旧 endpoint。

## 12.4 控制父 endpoint 更新

控制父不变，只修改同一父节点的可达地址。

安全流程：

1. 子节点仍保持旧控制流；
2. 控制端发送 `probe_parent_endpoint`；
3. 子节点对新 mgmt endpoint 建立一次性 TLS 探测连接；
4. 验证 CA、Network ID 和 URI SAN parent node_id；
5. 新连接只完成身份和协议 hello，不承担正式命令；
6. 探测成功后才允许 PREPARE 新 endpoint；
7. ACTIVATE 时把新 endpoint 写入运行配置；
8. Agent 主动建立新正式控制流；
9. 新正式流成功后关闭旧流；
10. COMMIT 固化；失败则继续旧流并 ROLLBACK。

这不是备用控制父，也不是长期双控制流，只是同一父 endpoint 的事务性 make-before-break。

若旧控制流已失效且新 endpoint 未提前验证，v1 无远程恢复。

## 12.5 链路删除

- 控制链路不可单独删除；
- secondary link 删除前，编译器确认没有 policy/FIB 引用；
- 若仍有引用，API 返回冲突路径；
- 删除通过 Epoch 移除两端 Peer；
- links 行改为 deleted tombstone，不物理删除；
- 同一节点对在旧 link deleted 后可以创建新 link_id。

---

# 13. Snapshot、changeset 与编译器

## 13.1 ActiveSnapshot

包含：

- active nodes；
- active links；
- active policies；
- active address allocations；
- 控制树；
- 网络参数；
- 每节点正式 config version；
- snapshot revision 和 hash。

不包含：

- pending/aborted Join；
- pending secondary link；
- deleted tombstone；
- 未提交 changeset；
- 单纯 UI 显示元数据。

## 13.2 changeset 类型

至少：

```text
AddNode
AddSecondaryLink
RemoveSecondaryLink
UpdateLinkEndpoint
AddPolicy
RemovePolicy
RemoveNodeFromSurvivorNetwork
```

每个 changeset 必须包含：

- operation_id；
- base_snapshot_revision；
- 预期对象状态；
- 变更 payload；
- 创建者和时间；
- 幂等键。

如果 base revision 已过期，控制端重新校验；不能静默覆盖并发修改。

## 13.3 CandidateSnapshot

```text
candidate = ApplyChangeset(active, changeset)
```

Apply 必须是纯函数，不写数据库、不发网络请求。

随后执行：

1. schema/lifecycle validation；
2. topology/control-tree/link/address validation；
3. policy selector validation 与 deterministic expansion；
4. 编译不含 ACL 的精确 routing semantics；
5. all-pairs route simulation；
6. exact ACL compilation；
7. 生成完整 CompiledNodeSemantics 和 semantic_hash；
8. stable semantic hash comparison，得到 affected nodes；
9. Activation DAG、deterministic activation_order；
10. MixedRuntime/rollback prefix validation；
11. 分配 epoch/config_version 后生成 immutable NodeConfig artifacts。

## 13.4 编译中间产物与 NodeConfig

编译分成两个对象，禁止直接在带 epoch/version 的 NodeConfig 上做 affected 比较。

### 13.4.1 CompiledNodeSemantics

```json
{
  "schema_version": 1,
  "network_id": "uuid",
  "node_id": 7,
  "overlay_cidr": "198.18.0.0/16",
  "transport_cidr": "198.19.0.0/16",
  "overlay_mtu": 1280,
  "self": {},
  "control_parent": {},
  "control_path_to_controller": [7, 3, 1],
  "peers": [],
  "exact_policy_routes": [],
  "subtree_routes": [],
  "default_route": {},
  "ingress_acls": [],
  "authorizations": {
    "direct_control_children": [],
    "authorized_upstream_sources": []
  }
}
```

`control_path_to_controller` 从本节点开始、以控制端结束。`authorized_upstream_sources` 至少包含每个允许从本节点向上中继的后代 `node_id + sign_pubkey + first_hop_child_id`；Relay 依靠它验证源签名并确认该源确实属于当前 TLS child 的控制子树。Join/removing 的临时来源只能通过 operation-bound authorization 加入，不能泛化为任意节点。

固定排序键：

```text
control_path                 按路径顺序，不排序
peers                        remote_node_id, link_id
exact_policy_routes          src_overlay, dst_overlay, via_link_id, policy_id
subtree_routes               dst_overlay, via_link_id
ingress_acls                 link_id；其 allow_sources 按地址数值
direct_control_children      node_id
authorized_upstream_sources  node_id, first_hop_child_id
```

任何 schema 新增集合都必须在 schema version 升级时同时定义排序键。

`semantic_hash`：

- 对上述对象做固定 schema 校验；
- 所有集合按本文指定 key 排序；
- JCS canonicalization；
- SHA-256；
- 不包含 epoch、config_version、生成时间、显示名称、last_seen、UI 坐标和任何 hash 字段。

### 13.4.2 Immutable NodeConfig artifact

只有 affected 节点才分配新 version 并生成：

```json
{
  "schema_version": 1,
  "network_id": "uuid",
  "node_id": 7,
  "config_version": 43,
  "epoch": 12,
  "semantic_hash": "sha256:...",
  "semantics": {},
  "artifact_hash": "sha256:..."
}
```

`artifact_hash`：

- 覆盖完整对象；
- 只排除 `artifact_hash` 自身；
- JCS + SHA-256。

节点验证顺序：

1. schema；
2. network_id/node_id；
3. artifact_hash；
4. 重新计算 semantics 的 semantic_hash；
5. version/epoch 单调与命令一致；
6. 资源和本地能力校验。

### 13.4.3 初始配置

初始化必须创建：

```text
epoch = 0
state = finalized
base_revision = 0
committed_revision = 0
```

控制节点首个 NodeConfig 使用 `config_version=1, epoch=0`。以后任何真实变更 epoch 从 1 开始。

Epoch 0 固定字段：

```text
changeset_json        = {"type":"InitializeNetwork"}
old_snapshot_json     = {}
new_snapshot_json     = 初始化 ActiveSnapshot
activation_order_json = []
rollback_order_json   = []
current_index         = 0
```

Epoch 0 不创建 command 和 participant。

### 13.4.4 大小限制

- canonical semantics <= 384 KiB；
- 完整 NodeConfig artifact <= 512 KiB；
- CONFIG_PREPARE envelope <= 768 KiB；
- control frame hard limit 1 MiB。

超过限制时编译失败并报告 routes、ACL、peers 各自字节贡献，不允许提高 frame limit 规避。

## 13.5 affected nodes

```text
affected_nodes =
  Candidate 中现存节点且 candidate semantic_hash != active semantic_hash
  + Candidate 新增节点
```

节点删除的目标机器不属于 survivor Detach Epoch participant；它由第 20 章的 `REMOVE_PREPARE/REMOVE_EXECUTE` 单独编排。删除导致的父节点、邻居、策略节点和 ACL 节点变化会自然反映在 semantic_hash 中。

未变化节点不进入 Epoch。不得因为 epoch/config_version 变化创建空语义配置。

编译器必须输出“为什么变化”的字段级 diff，供 UI、审计和测试使用。

---

# 14. Epoch 事务

## 14.1 状态机

```text
creating
preparing
prepared
activating
rolling_back
aborted
commit_decided
finalizing
finalized
```

允许转换：

```text
creating -> preparing
preparing -> prepared | rolling_back
prepared -> activating | rolling_back
activating -> commit_decided | rolling_back
rolling_back -> aborted
commit_decided -> finalizing
finalizing -> finalized
```

`commit_decided` 后没有通向 rolling_back 的边。

## 14.2 并发与锁

控制端：

- systemd 单实例；
- 进程启动取得 `/var/lib/anylink/control.lock` 的 `flock`；
- 数据库中检查是否存在逻辑提交前 Epoch；
- 进程内 Epoch mutex；
- 关键事务使用 `BEGIN IMMEDIATE`。

同时允许：

- 最多一个逻辑提交前 Epoch；
- 多个旧 Epoch finalizing；
- 新 Epoch 只能使用没有 `closed_at IS NULL` participant 的节点。

## 14.3 Participant Barrier

```sql
CREATE UNIQUE INDEX one_open_epoch_per_node
ON epoch_participants(node_id)
WHERE closed_at IS NULL;
```

关闭规则：

- COMMIT 成功：`finalized`，设置 finalized_at、closed_at；
- ROLLBACK 成功：`rolled_back`，设置 closed_at；
- 管理员删除不可恢复节点：`abandoned`，设置 closed_at；
- 未恢复失败：closed_at 保持 NULL。

`closed_at` 是唯一槽位释放依据。

## 14.4 PREPARE 前编译与原子持久化

编译可能执行数百万次 resolver 调用，不得在 SQLite write transaction 中长时间运行。

### 阶段 A：纯编译

```text
acquire epoch mutex
load ActiveSnapshot revision R
verify request base revision/preconditions
build CandidateSnapshot
compile CompiledNodeSemantics and semantic_hash
compute affected_nodes
build DAG and deterministic activation_order
validate MixedRuntime/rollback prefixes
build semantic diff and size report
```

阶段 A：

- 不持有 SQLite write transaction；
- 不发送网络消息；
- 不分配 epoch/command_id；
- 可被 context deadline 取消；
- 输出完全确定。

### 阶段 B：短写事务

```text
BEGIN IMMEDIATE

1. reload snapshot revision and relevant object versions
2. require revision == R and all preconditions unchanged
3. check open-participant barrier
4. allocate epoch = max(epoch)+1
5. verify expected per-node config_version and allocate next versions
6. build immutable NodeConfig artifacts with epoch/version
7. generate command_id and signed PREPARE envelopes
8. insert epoch with activation_order and empty rollback_order
9. insert immutable prepared node_configs
10. insert epoch_participants
11. insert commands
12. persist operation linkage
13. run database invariants

COMMIT
release epoch mutex
send network messages
```

若 revision 或前置条件在阶段 B 已变化：

- ROLLBACK；
- 不复用已生成但未提交的 command_id；
- 返回 revision conflict 或从阶段 A 重新编译；
- 绝不把旧编译结果套到新 Snapshot。

任何 PREPARE 网络发送只能发生在阶段 B COMMIT 成功之后。

## 14.5 Activation DAG、串行顺序与安全验证

### 14.5.1 DAG 构造

对全部必须保持的 `(S,D)`：

```text
old_path = SimulateFlow(old, S, D)
new_path = SimulateFlow(new, S, D)
```

先把路径投影为 changed participant 序列：

```text
project(path) = 按路径顺序保留 changed nodes，忽略中间 unchanged nodes
```

不是“只连接物理相邻且都 changed 的节点”。

新路径依赖：

```text
project(new_path) 中 downstream -> upstream
```

旧路径退场依赖：

```text
project(old_path) 中 upstream -> downstream
```

额外 readiness：

- 新 Peer、ACL、授权和 LinkProbe 已 PREPARED；
- 目标 artifact 已 fsync；
- 删除对象在目标节点执行前仍保留旧资源；
- Join pending child authorization 已准备。

### 14.5.2 v1 串行 ACTIVATE

v1 中：

```text
每个 activation batch 恰好一个 node_id
```

算法：

1. 对 DAG 做 Kahn topological sort；
2. 可选节点按 `node_id` 升序确定；
3. 得到唯一可复现 activation_order；
4. 不允许控制端根据在线快慢动态换序；
5. 若 DAG 有环，拒绝 changeset 并输出证据。

### 14.5.3 MixedRuntime 安全证明

对 activation_order 的每个前缀 `P[0:k]`：

```text
Choice[node] = New  if node in prefix
Choice[node] = Old  otherwise
```

构造 MixedRuntimeView 并模拟所有必须保持流。

普通变更：

- 所有 old active 节点之间的有序流必须始终 delivered；
- Candidate 新增节点相关业务流只要求在新节点 activated 后 delivered；
- 被删除节点相关流不要求保持，但所有 survivor-to-survivor 流必须保持；
- 控制流不由业务 FIB 模拟，另由控制树 authorization 检查。

每个前缀必须满足：

- 无 loop；
- 无 no_route；
- 下一跳资源在 Transition union 中存在；
- initiator->listener ACL 在 Old∪New 中允许真实 source；
- 跳数不超过上限。

任一失败即拒绝 changeset，即使 DAG 本身无环。

### 14.5.4 回滚验证

编译时还必须模拟 activation_order 的每个前缀按逆序撤销，确认 OldRuntime 可恢复。运行时只对实际 activated 前缀回滚。

## 14.6 PREPARE

节点收到 CONFIG_PREPARE：

1. 验证签名、path、command id；
2. 验证 epoch 大于本地已知终结 Epoch；
3. 检查没有其他本地 open transaction；
4. 验证 config_version 单调；
5. 验证 artifact_hash，并重算 semantic_hash；
6. 写不可变版本文件；
7. 构造 Transition 文件；
8. 准备新 Peer、ACL 和授权；
9. 保留全部旧资源；
10. 写 transaction `phase=prepared`；
11. fsync 文件和父目录；
12. 返回 PREPARED。

任何参与者 PREPARE 失败：

- 不发送 ACTIVATE；
- 对已 PREPARED 节点发送 ROLLBACK；
- 完成后关闭 participants；
- Epoch aborted。

## 14.7 ACTIVATE

控制端严格按持久化 `activation_order` 单节点发送；上一节点状态未被 durable 确认为 ACTIVATED 前，不发送下一节点。

节点：

1. 验证本地 phase=prepared；
2. 验证命令 epoch/version/hash；
3. 写 transaction `phase=activated`；
4. fsync transaction 和目录；
5. 原子替换内存 runtime pointer 为 Transition；
6. 运行本地 self-check：resolver hash、Peer 存在、ACL 加载；
7. 把 ACTIVATED 写入 reliable outbox；
8. 返回/重发 ACTIVATED。

Transition：

```text
FIB                    = NewFIB
ACL                    = OldACL ∪ NewACL
WG resources           = Old ∪ New
control authorizations = Old ∪ New
```

Journal 在前，内存切换在后。若在两者之间崩溃，启动恢复按 activated 加载 Transition。

控制端超时不得自动跳到下一节点，必须执行第 14.8 节状态查询。

## 14.8 ACK 丢失恢复

控制端不能因超时直接判定未执行。

必须结合：

- 目标节点重发的 durable ACK；
- heartbeat runtime_epoch/phase；
- 显式 transaction query；
- config/transition hash。

只有确认全体 participant 实际 activated 才能 commit_decided。

## 14.9 ACTIVATE 失败后的回滚

由于 v1 严格串行，实际 activated 集合必须是 activation_order 的一个前缀。若查询结果不是前缀，视为协议/持久化损坏，进入人工隔离，不能猜测。

算法：

1. 停止发送后续 ACTIVATE；
2. 查询所有 participant durable phase/hash；
3. 确定最大连续 activated 前缀；
4. `rollback_order = reverse(activated_prefix)`；
5. 在第一条 ROLLBACK 前持久化 rollback_order；
6. 逐节点发送 ROLLBACK，上一节点 durable ROLLED_BACK 后再处理下一节点；
7. 节点恢复 OldFIB、OldACL、Old resources 和 Old authorization；
8. 成功 participant 设置 rolled_back/closed_at；
9. 全部关闭后 Epoch aborted。

节点 ROLLBACK：

1. 验证 phase=activated 或 rolling_back；
2. 写 `phase=rolling_back` 并 fsync；
3. runtime pointer 切 OldConfig；
4. 清理仅 New 拥有的资源；
5. 恢复旧 endpoint/ACL/auth；
6. 删除 prepared artifact 或标 aborted；
7. transaction 回 idle；
8. reliable 上报 ROLLED_BACK。

未知状态节点：

- 不做猜测；
- Epoch 保持 rolling_back；
- 全局逻辑提交前锁保持；
- 节点恢复后继续；
- 或管理员执行节点删除 Saga 和 participant abandon。

commit_decided 后绝不进入本节。

## 14.10 commit_decided

前提：所有 participant durable phase=activated 且 hash 正确。

单个 `BEGIN IMMEDIATE`：

1. 再次检查 participants；
2. 应用 changeset 到正式表；
3. pending node/link -> active；
4. policies 正式替换；
5. prepared node_config -> active semantic version；
6. old active -> previous；
7. operation/join -> commit_decided；
8. epoch -> commit_decided；
9. ActiveSnapshot revision +1；
10. 记录审计事件；
11. COMMIT。

该决定不可逆。

## 14.11 Finalize

控制端把 Epoch 标记 finalizing，并逐节点重试 CONFIG_COMMIT。

节点：

1. 检查 phase=activated 或 committed；
2. 原子切换 `active.ref` 到 new_version；
3. fsync ref 和目录；
4. transaction phase=committed；
5. fsync；
6. runtime pointer 从 Transition 切为严格 NewConfig；
7. prepared 资源提升 active；
8. 等待短暂 drain grace；
9. 删除旧 Peer、旧 ACL、旧授权和 prepared metadata；
10. 删除 Join 临时状态；
11. 返回 COMMITTED；
12. 清理 transaction 为 idle。

控制端：

- participant -> finalized；
- 设置 finalized_at、closed_at；
- 更新 Operation；
- 全部关闭后 Epoch finalized。

## 14.12 新 Epoch 与旧 Finalize

commit_decided 后，语义上的 ActiveSnapshot 已经是新状态，且所有 participant 已运行 NewFIB。

新 Epoch 可以创建，但：

- 不能包含旧 Epoch 仍 open 的节点；
- 可以包含完全不相交节点；
- 路径可能经过 finalizing 节点，因为该节点已运行新 FIB；
- 编译器使用已提交 ActiveSnapshot。

---

# 15. Agent 本地状态与恢复

## 15.1 目录

```text
/var/lib/anylink/
  identity.json
  config/
    versions/<version>.json
    transitions/<epoch>.json
    active.ref
    transaction.json
  control/
    commands.db
    outbox.db
    replay.db
  provisioning/
    bootstrap-sessions/
    prepared-links.json
    pending-control-children.json
    join.json
  cache/
    assets/sha256/<digest>
    partial/
  releases/
    slots/A/
    slots/B/
    current.ref
  logs/
  uninstalling
```

控制端额外：

```text
  control.db
  control.lock
  db-backups/
```

## 15.2 原子文件写入

统一函数：

```text
write temp in same directory
fsync(temp fd)
rename(temp, final)
fsync(parent directory)
```

不得：

- 直接覆盖 active.ref；
- 在不同文件系统间 rename；
- 只 fsync 文件不 fsync 目录；
- 依赖进程退出自动刷盘。

## 15.3 transaction.json

```json
{
  "schema_version": 1,
  "network_id": "uuid",
  "node_id": 7,
  "epoch": 12,
  "phase": "prepared",
  "old_version": 42,
  "new_version": 43,
  "old_artifact_hash": "sha256:...",
  "new_artifact_hash": "sha256:...",
  "old_semantic_hash": "sha256:...",
  "new_semantic_hash": "sha256:...",
  "transition_hash": "sha256:...",
  "last_command_id": "uuid"
}
```

phase：

```text
prepared
activated
rolling_back
committed
```

无文件表示 idle。

## 15.4 启动恢复

- idle：加载 active.ref；
- prepared：加载 OldConfig，恢复 prepared resources，等待控制端决定；
- activated：加载 Transition，运行 NewFIB + union resources；
- rolling_back：加载 OldConfig 并继续幂等清理；
- committed：加载 NewConfig，继续清理旧资源，完成后 idle。

启动时禁止根据本地墙钟自行推断 Epoch 已失效。

## 15.5 runtime 与 durable version

heartbeat 分开报告：

```text
durable_active_config_version
runtime_config_version
runtime_epoch
runtime_phase
```

在 activated 阶段：

- durable active 仍可能是 old version；
- runtime version 是 new version。

控制端不得只看一个 `config_version` 字段判断状态。

## 15.6 单实例与资源归属

Agent 自身也必须有本地进程锁。

TUN、UDP port、Unix socket 和状态目录都记录 instance/network ID。发现未知同名资源时拒绝启动，不强制删除。

---

# 16. 心跳、状态与可观测性

## 16.1 心跳

默认每 30 秒。完整 envelope 见第 8.8.3 节，payload 固定为：

```json
{
  "agent_version": "1.0.0",
  "architecture": "arm64",
  "durable_active_config_version": 42,
  "runtime_config_version": 43,
  "runtime_epoch": 12,
  "runtime_phase": "activated",
  "last_finalized_epoch": 11,
  "control_parent_connected": true,
  "links": [],
  "children": [],
  "outbox_depth": 0,
  "cache_bytes": 0,
  "drop_counters": {}
}
```

外层必须携带 `src_node_id`、完整 `path`、current `boot_id`、递增 `heartbeat_seq` 和节点签名。Heartbeat 不进入 durable outbox；同一 boot_id 下只接受更大的 heartbeat_seq，新的有效 heartbeat 覆盖旧观测状态。时间戳可以用于 UI 展示，但不能替代 boot/seq 验证。

## 16.2 链路指标

每 link：

- last handshake；
- rx/tx bytes；
- endpoint observed；
- configured endpoint；
- handshake age；
- MTU probe result；
- FIB reference count；
- drop counters；
- state active/prepared/removing。

不得把敏感 session token、Ticket 或私钥写入指标。

## 16.3 日志与审计

日志：

- 结构化 JSON；
- 默认 info；
- 对重复无效包限速；
- redaction 覆盖 Ticket、Bundle、Session Cookie、Authorization、私钥、完整 CSR。

控制端审计至少记录：

- 登录成功/失败；
- Token 创建和 claim；
- changeset；
- Epoch 决定；
- 节点删除；
- Release 推送；
- 全网卸载；
- 管理员强制 abandon。

---

# 17. SQLite 数据模型

## 17.1 启动与连接规则

每个连接必须执行并验证返回值：

```sql
PRAGMA foreign_keys = ON;
PRAGMA journal_mode = WAL;
PRAGMA synchronous = FULL;
PRAGMA busy_timeout = 5000;
PRAGMA trusted_schema = OFF;
```

控制端连接池规则：

- writer 最大 1 个连接；
- reader 可多个；
- 所有业务写事务显式 `BEGIN IMMEDIATE`；
- 禁止在事务中切换 foreign_keys；
- 每次启动执行 `quick_check`，升级后执行 `integrity_check` 和 `foreign_key_check`；
- DB 文件、WAL、SHM 位于同一受控本地文件系统；不支持 NFS/SMB。

## 17.2 核心 Schema

```sql
CREATE TABLE settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
) STRICT;

CREATE TABLE nodes (
  id                     INTEGER PRIMARY KEY AUTOINCREMENT,
  name                   TEXT NOT NULL,
  name_key               TEXT NOT NULL,
  wg_pubkey              TEXT NOT NULL UNIQUE,
  sign_pubkey            TEXT NOT NULL UNIQUE,
  tls_cert               TEXT NOT NULL,
  cert_serial            TEXT NOT NULL UNIQUE,
  wg_port                INTEGER NOT NULL CHECK(wg_port BETWEEN 1 AND 65535),
  mgmt_port              INTEGER NOT NULL CHECK(mgmt_port BETWEEN 1 AND 65535),
  architecture           TEXT NOT NULL CHECK(architecture IN ('amd64','arm64')),
  control_parent_id      INTEGER REFERENCES nodes(id) DEFERRABLE INITIALLY DEFERRED,
  control_link_id        INTEGER REFERENCES links(link_id) DEFERRABLE INITIALLY DEFERRED,
  lifecycle_state        TEXT NOT NULL CHECK(lifecycle_state IN (
                           'pending','provisioning','active','removing',
                           'deleted','aborted')),
  agent_version          TEXT NOT NULL DEFAULT '',
  desired_config_version INTEGER NOT NULL DEFAULT 0,
  local_cleanup_known    INTEGER NOT NULL DEFAULT 1 CHECK(local_cleanup_known IN (0,1)),
  revoked_at             INTEGER,
  created_at             INTEGER NOT NULL,
  last_seen_at           INTEGER NOT NULL DEFAULT 0,
  deleted_at             INTEGER,
  CHECK(control_parent_id IS NULL OR id <> control_parent_id)
) STRICT;

CREATE UNIQUE INDEX nodes_unique_live_name_key
ON nodes(name_key)
WHERE lifecycle_state NOT IN ('deleted','aborted');

CREATE INDEX nodes_by_parent ON nodes(control_parent_id);
CREATE INDEX nodes_by_state ON nodes(lifecycle_state);

CREATE TABLE address_allocations (
  node_id       INTEGER PRIMARY KEY REFERENCES nodes(id),
  overlay_ip    TEXT NOT NULL UNIQUE,
  transport_ip  TEXT NOT NULL UNIQUE,
  state         TEXT NOT NULL CHECK(state IN ('allocated','burned')),
  allocated_at  INTEGER NOT NULL,
  burned_at     INTEGER
) STRICT;

CREATE TABLE links (
  link_id                     INTEGER PRIMARY KEY AUTOINCREMENT,
  listener_node_id            INTEGER NOT NULL REFERENCES nodes(id),
  initiator_node_id           INTEGER NOT NULL REFERENCES nodes(id),
  kind                        TEXT NOT NULL CHECK(kind IN ('control','secondary')),
  listener_endpoint_host      TEXT NOT NULL,
  listener_wg_endpoint_port   INTEGER NOT NULL CHECK(listener_wg_endpoint_port BETWEEN 1 AND 65535),
  listener_mgmt_endpoint_port INTEGER CHECK(listener_mgmt_endpoint_port BETWEEN 1 AND 65535),
  state                       TEXT NOT NULL CHECK(state IN (
                                'pending','prepared','active','removing',
                                'deleted','aborted')),
  created_at                  INTEGER NOT NULL,
  removed_at                  INTEGER,
  last_handshake_at           INTEGER NOT NULL DEFAULT 0,
  CHECK(listener_node_id <> initiator_node_id),
  CHECK((kind='control' AND listener_mgmt_endpoint_port IS NOT NULL)
     OR (kind='secondary' AND listener_mgmt_endpoint_port IS NULL))
) STRICT;

CREATE UNIQUE INDEX links_unique_live_pair
ON links(
  min(listener_node_id, initiator_node_id),
  max(listener_node_id, initiator_node_id)
)
WHERE state NOT IN ('deleted','aborted');

CREATE UNIQUE INDEX one_live_control_link_per_child
ON links(initiator_node_id)
WHERE kind='control' AND state NOT IN ('deleted','aborted');

CREATE INDEX links_by_listener ON links(listener_node_id, state);
CREATE INDEX links_by_initiator ON links(initiator_node_id, state);

CREATE TABLE policies (
  id                 INTEGER PRIMARY KEY AUTOINCREMENT,
  anchor_node_id     INTEGER NOT NULL REFERENCES nodes(id),
  source_mode        TEXT NOT NULL CHECK(source_mode IN ('exact','subtree')),
  source_node_id     INTEGER NOT NULL REFERENCES nodes(id),
  dst_prefix         TEXT NOT NULL,
  via_link_id        INTEGER NOT NULL REFERENCES links(link_id),
  state              TEXT NOT NULL CHECK(state IN ('active','deleted')),
  created_at         INTEGER NOT NULL,
  deleted_at         INTEGER
) STRICT;

CREATE INDEX policies_by_anchor ON policies(anchor_node_id, state);
CREATE INDEX policies_by_source ON policies(source_node_id, state);
CREATE INDEX policies_by_link ON policies(via_link_id, state);

CREATE TABLE epochs (
  epoch                  INTEGER PRIMARY KEY,
  state                  TEXT NOT NULL CHECK(state IN (
                           'creating','preparing','prepared','activating',
                           'rolling_back','aborted','commit_decided',
                           'finalizing','finalized')),
  base_revision          INTEGER NOT NULL,
  committed_revision     INTEGER,
  changeset_json         TEXT NOT NULL,
  old_snapshot_json      TEXT NOT NULL,
  new_snapshot_json      TEXT NOT NULL,
  activation_order_json  TEXT NOT NULL,
  rollback_order_json    TEXT NOT NULL DEFAULT '[]',
  current_index          INTEGER NOT NULL DEFAULT 0,
  created_at             INTEGER NOT NULL,
  updated_at             INTEGER NOT NULL
) STRICT;

CREATE TABLE epoch_participants (
  epoch          INTEGER NOT NULL REFERENCES epochs(epoch),
  node_id        INTEGER NOT NULL REFERENCES nodes(id),
  config_version INTEGER NOT NULL,
  semantic_hash  TEXT NOT NULL,
  artifact_hash  TEXT NOT NULL,
  state          TEXT NOT NULL CHECK(state IN (
                   'pending','prepared','activated','rolling_back',
                   'rolled_back','finalized','abandoned')),
  prepared_at    INTEGER,
  activated_at   INTEGER,
  finalized_at   INTEGER,
  closed_at      INTEGER,
  close_reason   TEXT NOT NULL DEFAULT '',
  last_error     TEXT NOT NULL DEFAULT '',
  updated_at     INTEGER NOT NULL,
  PRIMARY KEY(epoch, node_id)
) STRICT;

CREATE UNIQUE INDEX one_open_epoch_per_node
ON epoch_participants(node_id)
WHERE closed_at IS NULL;

CREATE INDEX epoch_participants_by_state
ON epoch_participants(epoch, state);

CREATE TABLE node_configs (
  node_id       INTEGER NOT NULL REFERENCES nodes(id),
  version       INTEGER NOT NULL,
  epoch         INTEGER NOT NULL REFERENCES epochs(epoch),
  state         TEXT NOT NULL CHECK(state IN ('prepared','active','previous','aborted')),
  semantic_hash TEXT NOT NULL,
  artifact_hash TEXT NOT NULL,
  json          TEXT NOT NULL,
  created_at    INTEGER NOT NULL,
  applied_at    INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(node_id, version),
  UNIQUE(node_id, artifact_hash)
) STRICT;

CREATE UNIQUE INDEX one_active_config_per_node
ON node_configs(node_id)
WHERE state='active';

CREATE INDEX node_configs_by_semantic
ON node_configs(node_id, semantic_hash);

CREATE TABLE join_tokens (
  jti                TEXT PRIMARY KEY,
  token_hash         TEXT NOT NULL UNIQUE,
  listener_id        INTEGER NOT NULL REFERENCES nodes(id),
  ticket_json        TEXT NOT NULL,
  state              TEXT NOT NULL CHECK(state IN (
                       'issued','claimed','provisioning','commit_decided',
                       'committed','aborted','expired','failed')),
  claimed_node_id    INTEGER REFERENCES nodes(id),
  claim_nonce        TEXT,
  claim_fingerprint  TEXT,
  epoch              INTEGER REFERENCES epochs(epoch),
  created_at         INTEGER NOT NULL,
  claim_before       INTEGER NOT NULL,
  claimed_at         INTEGER,
  commit_decided_at  INTEGER,
  committed_at       INTEGER,
  failure_reason     TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE INDEX join_tokens_by_listener_state
ON join_tokens(listener_id, state);

CREATE TABLE operations (
  operation_id    TEXT PRIMARY KEY,
  type            TEXT NOT NULL,
  state           TEXT NOT NULL CHECK(state IN (
                    'queued','preparing','waiting','activating','commit_decided',
                    'finalizing','succeeded','failed','cancelled')),
  outcome_code    TEXT NOT NULL DEFAULT '',
  subject_type    TEXT NOT NULL,
  subject_id      INTEGER,
  epoch           INTEGER REFERENCES epochs(epoch),
  idempotency_key TEXT,
  payload_json    TEXT NOT NULL,
  last_error      TEXT NOT NULL DEFAULT '',
  created_at      INTEGER NOT NULL,
  updated_at      INTEGER NOT NULL
) STRICT;

CREATE UNIQUE INDEX operations_idempotency
ON operations(type, idempotency_key)
WHERE idempotency_key IS NOT NULL;

CREATE INDEX operations_by_state ON operations(state, updated_at);

CREATE TABLE provisioning_sessions (
  session_id         TEXT PRIMARY KEY,
  jti                TEXT NOT NULL UNIQUE REFERENCES join_tokens(jti),
  listener_id        INTEGER NOT NULL REFERENCES nodes(id),
  pending_node_id    INTEGER NOT NULL REFERENCES nodes(id),
  operation_id       TEXT NOT NULL REFERENCES operations(operation_id),
  state              TEXT NOT NULL CHECK(state IN (
                       'claimed','listener_preparing','ready',
                       'commit_decided','committed','aborted','failed')),
  ready_payload_hash TEXT,
  created_at         INTEGER NOT NULL,
  updated_at         INTEGER NOT NULL,
  last_error         TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE TABLE commands (
  command_id       TEXT PRIMARY KEY,
  operation_id     TEXT REFERENCES operations(operation_id),
  type             TEXT NOT NULL,
  target_node_id   INTEGER NOT NULL REFERENCES nodes(id),
  epoch            INTEGER NOT NULL DEFAULT 0,
  request_hash     TEXT NOT NULL,
  envelope_bytes   BLOB NOT NULL,
  status           TEXT NOT NULL CHECK(status IN (
                   'pending','sent','acked','failed','cancelled')),
  attempt_count    INTEGER NOT NULL DEFAULT 0,
  next_attempt_at  INTEGER NOT NULL DEFAULT 0,
  last_error       TEXT NOT NULL DEFAULT '',
  created_at       INTEGER NOT NULL,
  updated_at       INTEGER NOT NULL
) STRICT;

CREATE INDEX commands_retry_queue
ON commands(status, next_attempt_at);

CREATE TABLE command_results (
  command_id  TEXT PRIMARY KEY REFERENCES commands(command_id),
  node_id     INTEGER NOT NULL REFERENCES nodes(id),
  status      TEXT NOT NULL,
  result_hash TEXT NOT NULL,
  detail_json TEXT NOT NULL,
  at          INTEGER NOT NULL
) STRICT;

CREATE TABLE node_upstream_state (
  node_id         INTEGER PRIMARY KEY REFERENCES nodes(id),
  last_acked_seq  INTEGER NOT NULL DEFAULT 0,
  last_acked_hash TEXT NOT NULL DEFAULT '',
  isolated        INTEGER NOT NULL DEFAULT 0 CHECK(isolated IN (0,1)),
  updated_at      INTEGER NOT NULL
) STRICT;

CREATE TABLE releases (
  version        TEXT PRIMARY KEY,
  manifest_json  TEXT NOT NULL,
  signature      BLOB NOT NULL,
  state          TEXT NOT NULL CHECK(state IN ('cached','approved','retired')),
  created_at     INTEGER NOT NULL
) STRICT;

CREATE TABLE asset_blobs (
  sha256          TEXT PRIMARY KEY,
  size_bytes      INTEGER NOT NULL CHECK(size_bytes >= 0),
  local_state     TEXT NOT NULL CHECK(local_state IN ('missing','partial','verified')),
  verified_at     INTEGER,
  last_accessed_at INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE release_assets (
  version       TEXT NOT NULL REFERENCES releases(version),
  platform      TEXT NOT NULL,
  component     TEXT NOT NULL,
  sha256        TEXT NOT NULL REFERENCES asset_blobs(sha256),
  size_bytes    INTEGER NOT NULL CHECK(size_bytes >= 0),
  PRIMARY KEY(version, platform, component)
) STRICT;

CREATE INDEX release_assets_by_digest ON release_assets(sha256);
```

## 17.3 规范化与应用层不变量

- `name_key = Unicode NFC + strings.TrimSpace + simple case-fold`；
- endpoint host、CIDR、IP、版本号、hash 入库前全部 canonicalize；
- 地址只从 `address_allocations` 读取；
- deleted/aborted 节点地址改为 burned，不回收；
- 控制节点 `control_parent_id/control_link_id` 为 NULL；
- 非控制 active 节点两者均非 NULL；
- control link 的 initiator 必须等于 child；
- active policy 的 via 必须连接 anchor；
- NodeConfig JSON 入库前验证 semantic/artifact hash；
- `MAX(epoch)+1` 只在 `BEGIN IMMEDIATE` 中分配；
- config_version 每节点单调；
- snapshot revision 全局单调；
- epoch 0 必须存在且 finalized；
- 所有 JSON 拒绝重复 key，canonical 后再入库。

这些跨表规则由一个统一 `ValidateDatabaseInvariants(tx)` 执行，并在：

- 初始化提交前；
- commit_decided 事务内；
- migration 后；
- 控制端启动恢复时；

强制调用。

## 17.4 迁移

每次迁移必须包含：

- from/to schema version；
- 最低/最高兼容二进制版本；
- 是否可回滚；
- 空间预估；
- 副本迁移；
- `integrity_check`、`foreign_key_check`、应用不变量检查；
- 故障注入：复制中断、迁移中断、原子指针切换前后崩溃。

控制端在线更新不得直接在唯一生产 DB 上执行不可逆迁移。

# 18. Web UI 与 API

## 18.1 网络访问控制

`mgmt_port` 必须监听节点可达接口，因此 UI 不能只依赖 bind 地址隔离。

UI 路径：

```text
/ui/
/ui/api/
```

默认来源允许：

```text
127.0.0.1/32
::1/128
管理员显式配置的管理网段
```

来源判断：

- 默认只使用 TCP RemoteAddr；
- 不信任任意 `X-Forwarded-For`、`Forwarded`；
- 只有来自配置的 trusted proxy CIDR 时才解析代理头；
- 使用最靠近服务端且可信的代理链算法；
- 非 UI 的 control/assets endpoint 不套用 UI allowlist，而使用 mTLS/session 权限。

## 18.2 浏览器 TLS

可选模式：

1. 直接使用网络 CA 签发的控制端证书，管理员在浏览器/系统中导入网络 CA；
2. 在可信反向代理后使用公共证书，控制端配置 trusted proxy；
3. SSH 本地端口转发，但仍需处理证书名称或安装 CA。

不允许为了方便而关闭 HTTPS。

## 18.3 登录与 Session

- 密码使用 Argon2id；
- 参数随版本保存并可重哈希；
- Secure、HttpOnly、SameSite=Strict Cookie；
- Session ID 随机且只保存哈希；
- 登录成功轮换 Session；
- CSRF token 或严格 Origin + Fetch Metadata 校验；
- 登录按源 IP 和账户双重限速；
- 连续失败审计；
- 本地 CLI 提供管理员密码重置。

## 18.4 API 并发控制

所有状态变更请求支持：

- `Idempotency-Key`；
- `base_snapshot_revision`；
- 明确 409 conflict；
- 异步返回 202；
- Operation 查询。

响应：

```json
{
  "operation_id": "uuid",
  "state": "preparing",
  "base_snapshot_revision": 21
}
```

## 18.5 API 清单

查询：

```text
POST /ui/api/login
POST /ui/api/logout
GET  /ui/api/topology
GET  /ui/api/nodes/{id}
GET  /ui/api/links/{id}
GET  /ui/api/policies
GET  /ui/api/operations/{id}
GET  /ui/api/epochs/{epoch}
POST /ui/api/path-preview
```

变更：

```text
POST   /ui/api/tokens
POST   /ui/api/links
PATCH  /ui/api/links/{id}
DELETE /ui/api/links/{id}
POST   /ui/api/policies
DELETE /ui/api/policies/{id}
PATCH  /ui/api/nodes/{id}
POST   /ui/api/nodes/{id}/delete
POST   /ui/api/releases/{version}/approve
POST   /ui/api/releases/{version}/push
POST   /ui/api/network/uninstall
POST   /ui/api/participants/{epoch}/{node}/abandon
```

节点重命名只改 UI 元数据：

- 不改 node_id；
- 不改证书；
- 不改 config hash；
- 不创建 Epoch。

## 18.6 错误模型

统一：

```json
{
  "error": "activation_dependency_cycle",
  "message": "...",
  "details": {},
  "request_id": "uuid"
}
```

错误不得泄露：

- Ticket；
- Session Token；
- 私钥；
- 完整证书请求；
- 内部文件路径中敏感部分。

---

# 19. Release、缓存与更新

## 19.1 Release 内容

每版本：

- Agent/Control `linux-amd64`；
- Agent/Control `linux-arm64`；
- Launcher `linux-amd64/arm64`；
- Bootstrap `linux-amd64/arm64`；
- manifest；
- manifest signature；
- protocol compatibility metadata；
- migration metadata；
- SBOM/构建信息建议项。

manifest 由离线 Release 私钥签名。公钥编译进 Bootstrap 和 Agent。

## 19.2 内容寻址缓存

资产路径：

```text
/bootstrap/sha256/<digest>  // h2/http1；仅 Bundle 固定 Bootstrap digest 可匿名
/assets/sha256/<digest>     // ALPN anylink-asset/1；强制 mTLS
```

Bootstrap Session 在 Ready 前只访问 claim/session API；Ready 后已经取得节点证书，下载 Agent/Launcher/manifest/signature 时必须切换到 `anylink-asset/1` mTLS。Session Token 不得被扩展成任意资产读取权。

`anylink-asset/1` 协议在 TLS 建立后使用受限 HTTP/1.1 wire format，只允许：

```text
GET /assets/sha256/<lowercase-hex-digest>
HEAD /assets/sha256/<lowercase-hex-digest>
Range: bytes=<start>-
```

要求：

- 禁止 chunked request body、POST、redirect 和任意路径；
- 响应必须有 Content-Length、ETag=`"sha256:<digest>"`、`X-Content-Type-Options: nosniff`；
- Range 只允许单区间，partial resume 后仍必须重算完整 SHA-256；
- node_id 的证书授权只允许下载当前 approved release 或当前 Operation 明确引用的 digest；
- 每次访问记审计元数据，但不记录客户端证书私密信息。

下载过程：

1. 请求方带 mTLS 或 Bootstrap Session；只有 `/bootstrap/sha256/<digest>` 按第 11.2 节允许匿名；
2. 父节点检查本地缓存；
3. 缺失则向自己的父节点拉取；
4. 写 `.partial`；
5. 流式计算 SHA-256；
6. 验证大小、hash 和 manifest；
7. fsync；
8. rename 到内容地址；
9. 返回给下游。

父节点不被作为内容信任根；签名和 hash 才是信任根。

## 19.3 更新前置条件

- 没有逻辑提交前 Epoch；
- 没有 open participant；
- 没有正在 commit_decided/finalizing 且目标节点重叠的 Epoch；
- 没有进行中的 Join、删除或全网卸载；
- 所有目标节点 online/ready；
- 目标版本声明能与当前版本协议互通；
- 目标资产已预铺；
- 控制端 DB 备份空间足够。

## 19.4 正确更新顺序

```text
最深叶节点 -> 同层其他节点 -> 逐层向上 -> 控制端最后
```

原因：

- 更新叶节点不会中断任何子树；
- 新 Agent 必须继续兼容旧父节点和旧控制端；
- 父节点更新时，其子节点已经验证新版本；
- 控制端最后升级，避免新控制端先失去旧 Agent 兼容性。

同一深度可并发，但默认限制并发数。

## 19.5 单节点更新

1. 控制端签发目标专属 UpdateCommand；
2. 节点验证 release approval、manifest 签名和 hash；
3. 写 inactive slot；
4. fsync；
5. 请求 Launcher 切换；
6. Launcher 停旧进程；
7. 切 current.ref；
8. 启动新进程；
9. 健康检查；
10. 成功后确认；
11. 失败则恢复旧 slot 并启动；
12. 回报最终结果。

健康检查至少：

- 进程稳定存活；
- 能读取 identity/config；
- 恢复 Journal；
- TUN/WG 创建成功；
- 控制流恢复；
- 至少父控制链路或控制节点自检正常；
- 本地 Unix health socket 返回版本和状态。

## 19.6 本地迁移限制

在新版本健康确认前：

- 不得删除旧 slot 需要的配置；
- 不得把本地 DB 原地迁移成旧版本无法打开的格式；
- 必须使用兼容读取、copy-on-write 或延迟提交迁移；
- 回滚后旧版本必须能继续运行。

## 19.7 控制端更新

控制端最后更新：

1. 停止接受新变更；
2. 再次确认无 open Epoch/Operation；
3. 使用 SQLite Online Backup API 或 `VACUUM INTO` 创建一致副本；
4. 在副本上执行 migration；
5. 运行 integrity check 和应用级校验；
6. Launcher 切换二进制和 DB 指针；
7. 启动新控制端；
8. 健康检查；
9. 失败时同时恢复旧二进制和旧 DB；
10. 成功后保留有限期备份。

## 19.8 Launcher

Launcher v1：

- systemd 唯一 ExecStart；
- 启动 current Agent；
- Unix socket 接受受认证本地请求；
- slot 切换；
- 健康检查；
- 回滚；
- Provisioning Abort 清理；
- 本地卸载。

常规 Release 不在线更新 Launcher。Launcher 漏洞修复需要人工维护流程或未来专用安全更新设计。

---

# 20. 节点删除 Saga

## 20.1 前置条件

普通单节点删除要求：

- 目标不是控制端；
- 没有 active 控制子节点；
- 没有 open Epoch participant；
- 没有其他进行中 Operation 引用；
- Candidate 中删除相关 policy 后，全部 survivor-to-survivor 流仍可达；
- 目标不是任何不可替代的唯一业务中转，除非管理员先创建替代路径。

若目标有控制子节点，API 返回 `node_has_control_children`，v1 不自动迁移子节点。

## 20.2 在线删除：三阶段协议

状态：

```text
active -> removing -> deleted
```

### 阶段 A：REMOVE_PREPARE

1. DB 把节点标记 removing，冻结新 policy/link/update 引用；
2. 创建 DeleteOperation；
3. 控制端发送 `REMOVE_PREPARE`；
4. 目标 Launcher durable 写 `remove-prepared.json`；
5. Agent 继续运行数据面和控制流，不删除任何资源；
6. 目标 reliable 上报 `REMOVE_PREPARED`。

REMOVE_PREPARE 只表示“本机已经记住稍后必须执行删除”，不是开始停机。

### 阶段 B：幸存网络 Detach Epoch

生成 Candidate：

- survivor 集合不含目标；
- 删除所有指向/来自目标的 policy；
- survivor FIB 不再使用目标；
- survivor ACL 不再允许通过目标产生的新业务流；
- 目标不作为业务 source/destination 参与必须保持流；
- 目标的 control link 在语义上已删除，但父节点 Transition 必须临时保留旧 Peer、旧 child authorization 和 deletion capability。

执行 Epoch：

1. PREPARE/ACTIVATE survivor participants；
2. MixedRuntime 验证所有 survivor-to-survivor 流；
3. commit_decided 后，业务语义已经完全绕开目标；
4. 除目标控制父外，其他 participants 可以 Finalize；
5. 目标控制父的 CONFIG_COMMIT 暂缓，保持 Transition union，以便继续转发 REMOVE_EXECUTE。

### 阶段 C：REMOVE_EXECUTE 与最终清理

1. 控制端通过仍存在的旧控制流发送 `REMOVE_EXECUTE`；
2. Launcher durable 写 `uninstalling`；
3. reliable 上报 `REMOVE_EXECUTE_ACCEPTED`；
4. ACK durable 入控制端 DB 后，目标允许停止 Agent 并本地卸载；
5. 控制端向目标控制父发送 Epoch COMMIT；
6. 父节点 Finalize 删除旧 Peer、authorization 和 deletion capability；
7. links/policies/node 进入 deleted tombstone；
8. cert revoked、地址 burned；
9. Operation state=succeeded；
10. `outcome_code=ok` 或 `unknown_local_cleanup`。

若 REMOVE_EXECUTE ACK 丢失但目标随后离线：

- 控制端可根据 Launcher 之前已 REMOVE_PREPARED、目标离线和重试结果继续；
- `local_cleanup_known=0`；
- outcome_code=`unknown_local_cleanup`；
- 不得阻止幸存网络完成。

## 20.3 目标在阶段中意外离线

- 阶段 A 前离线：直接走离线删除；
- REMOVE_PREPARED 后、Detach 前离线：运行 survivor Detach Epoch；
- Detach activating 时离线：目标不是 participant，不影响 survivor 事务；
- commit_decided 后离线：允许父节点 Finalize，结果 unknown_local_cleanup。

## 20.4 离线删除

1. 标记 removing；
2. 编译并执行 survivor Detach Epoch；
3. 清理邻居、路由、ACL、授权；
4. 节点 tombstone deleted；
5. cert revoked、地址 burned；
6. `local_cleanup_known=0`；
7. Operation succeeded，`outcome_code=unknown_local_cleanup`；
8. UI 持续显示旧机器需要本地 `anylink uninstall --force`。

## 20.5 participant abandon

只有当：

- Epoch 因永久失联节点无法 rollback/finalize；
- 管理员同时确认删除该节点；
- 幸存网络已有并通过验证的恢复计划；

才能标记 participant abandoned。

操作必须记录：

- 管理员身份；
- 节点最后已知 durable/runtime phase；
- 可能残留的 FIB/Peer/ACL；
- 幸存网络模拟结果；
- 二次确认文本 hash。

abandon 只释放控制端 barrier，不宣称旧机器已安全清理。

# 21. 本地卸载与全网卸载

## 21.1 本地卸载

```text
anylink uninstall [--keep-config] [--force] [-y]
```

流程：

1. Agent 请求 Launcher；
2. Launcher durable 创建 `uninstalling`；
3. 返回 accepted；
4. 停止 Agent；
5. 删除 anylink0；
6. 关闭 WG Device/UDP socket；
7. 清理 route 和 Unix socket；
8. 删除 slots 和 unit；
9. `systemctl disable`；
10. daemon-reload；
11. 按参数保留或删除配置；
12. 删除哨兵；
13. 退出 0。

systemd：

```ini
Restart=on-failure
```

Launcher 启动看到 `uninstalling` 时只继续卸载，不启动 Agent。

`--keep-config`：

- 仅用于审计/人工备份；
- 可能保留敏感私钥；
- 目录权限仍为 0700/0600；
- 不支持使用旧身份恢复加入网络。

## 21.2 强制本地卸载

`--force` 允许在控制端不可达时清理本机，但：

- 不通知控制端；
- 控制端仍会显示该节点离线；
- 管理员之后必须在 UI 执行离线删除；
- 不允许复制旧 identity 到其他机器。

## 21.3 全网卸载

1. 冻结所有新 Operation；
2. 计算控制树深度；
3. 从最大深度开始；
4. 同层为每个目标签发独立 UninstallAll；
5. 等待 ACCEPTED 或超时；
6. 记录离线孤岛；
7. 完成一层后处理父层；
8. 控制端导出可选审计包；
9. 控制端最后卸载自身。

中间节点不生成子节点命令，只转发控制端原始信封。

离线子节点一旦其祖先被卸载，将永久失去远程触达；UI 必须在最终确认前列出这些节点。

---

# 22. 故障恢复

## 22.1 控制端重启

启动顺序：

1. 获取 flock；
2. 打开 DB、执行 PRAGMA；
3. schema/integrity 检查；
4. 扫描 Epoch；
5. 恢复命令重试器；
6. 恢复 Operation；
7. 恢复 Release/Join session；
8. 最后开放 UI 变更 API。

逻辑提交前 Epoch：

- preparing/prepared/activating：查询 participant，继续或进入 rollback；
- rolling_back：继续逆拓扑回滚；
- 完成前拒绝新逻辑 Epoch。

逻辑提交后：

- commit_decided/finalizing：补发 COMMIT；
- 不相交节点可进行新 Epoch。

## 22.2 Agent 重启

按本地 Journal 恢复，不询问控制端后再决定基本运行状态。

恢复后再连接控制端，报告 durable/runtime 状态，由控制端补发命令。

## 22.3 控制流中断

- 数据面继续；
- durable outbox 保留；
- 心跳停止；
- Agent 重连旧父；
- 不改 FIB；
- 不清理 activated/prepared Epoch 资源；
- 若磁盘压力达到红线，优先丢普通遥测，不丢事务 ACK 和命令结果。

## 22.4 磁盘故障

任何关键 fsync 失败：

- 命令返回 failed；
- 不声称 PREPARED/ACTIVATED/COMMITTED；
- 若已运行切换但无法持久化，进程进入 fail-stop，依赖已有 Journal 恢复；
- UI 显示节点 storage unhealthy；
- 禁止参与新 Epoch。

## 22.5 WG 失败但控制流正常

- 节点 online/data-plane degraded；
- 次链路不可用不会自动改路；
- 控制链路业务路径失败也不自动通过次链路切换；
- 管理员修改策略或修复 endpoint；
- v1 不做动态路由收敛。

## 22.6 控制父永久失效

- 子节点不能被远程重新绑定；
- 业务路径按最后配置可能仍工作，也可能因控制父同时是数据下一跳而失败；
- 管理员本地卸载子节点；
- 控制端离线删除旧 tombstone；
- 重新 Join，获得新 node_id 和地址。

---

# 23. 安全模型

## 23.1 能防御

- 未持有 WG 私钥的网络注入；
- 未持有节点签名私钥的上行伪造；
- 中间控制节点修改下行命令；
- 普通 Ticket 重放；
- 资产缓存节点替换二进制；
- UI CSRF 和大部分暴力登录；
- 已删除节点继续作为合法控制子节点；
- initiator 方向明显的 inner source 冒用。

## 23.2 不能防御

- 节点 root 被攻陷后的本节点数据、私钥和转发控制；
- 控制端被完全攻陷；
- 安装命令整体被替换且用户未核对 TOFU 指纹；
- listener 方向向 initiator 的源地址冒用；
- 恶意节点丢包、延迟、选择性转发；
- 流量分析；
- 控制父失效后的远程恢复。

## 23.3 必须实现的安全细节

- 所有随机 token 使用 CSPRNG，至少 128-bit，Session 建议 256-bit；
- token 比较 constant-time；
- JCS 输入 schema 固定，拒绝重复 JSON key；
- JSON 数字限制在实现安全整数范围；
- endpoint、文件名、版本号严格规范化；
- 资产落盘禁止路径穿越和 symlink 跟随；
- Unix socket 校验 peer credentials；
- Launcher 只接受 root/Agent 的受限命令；
- 子进程执行不拼接 shell 字符串；
- Web 响应设置 CSP、frame-ancestors、nosniff、Referrer-Policy；
- 不把 Join Bundle 写入普通日志；
- 备份包含 CA/DB 时必须按敏感材料保护。

---

# 24. 性能、容量与红线

## 24.1 编译复杂度

N=200：

- all-pairs flow 数约 40,000；
- 每条路径最多 O(N)；
- 最坏约数百万级 next-hop 步骤；
- 可在单次变更时接受。

编译器必须有：

- context deadline；
- deterministic output；
- 性能指标；
- 超时不写任何 Epoch。

## 24.2 配置大小

目标：

- CompiledNodeSemantics canonical JSON <= 384 KiB；
- 完整 NodeConfig artifact <= 512 KiB；
- CONFIG_PREPARE envelope <= 768 KiB；
- control frame hard limit 1 MiB；
- 超限时拒绝变更并报告 Peer、route、ACL、authorization 的字节贡献；
- 大 Release 和快照文件通过 HTTPS/DB，不通过 control frame。

## 24.3 Agent 资源红线

需要基准：

- 空闲单节点；
- 10、32、64、128 Peer；
- 单跳和多跳吞吐；
- 小包 PPS；
- CPU/内存；
- queue drop；
- WG handshake churn；
- 100 节点链和 200 节点平衡树。

300 节点只做超规格压力测试，不改变 v1 的 200 节点支持承诺。

## 24.4 缓存与磁盘

- Release cache 配额；
- 至少保留 current 和 previous 版本资产；
- partial 文件有 ACTIVATE 无关的安全 GC；
- Journal、outbox 和事务结果不得被普通缓存 GC 删除；
- 磁盘达到 warning/critical 时上报并限制新更新。

---

# 25. 项目结构

```text
cmd/
  anylink/
  anylink-launcher/
  anylink-bootstrap/
  anylink-sign/

internal/
  dataplane/
    wgdevice/
    wgbind/        // Linux UDP Bind，强制 PMTU/DF，解析 error queue
    memtun/
    forwarder/
    packet/
    icmp/
  route/
    model/
    resolver/
    simulator/
  controlproto/
    frame/
    envelope/
    relay/
    replay/
  agent/
    runtime/
    journal/
    commands/
    outbox/
  controller/
    snapshot/
    compiler/
    acl/
    epoch/
    provisioning/
    operations/
    releases/
  mgmt/
    tlsmux/
    bootstrap/
    assets/
  ui/
  update/
  launcherclient/
  storage/
    sqlite/
    atomicfile/
  security/
```

约束：

- `internal/route/resolver` 是唯一选路实现；
- compiler、simulator 和 Agent 引用同一 package；
- Launcher 不 import 数据面、控制器和 UI；
- Bootstrap 不持有网络长期私钥；
- wireguard-go 依赖固定 commit/tag，并保留升级兼容测试；
- 存储层统一提供事务和 atomic file helper；
- 不允许业务模块自行手写不同 fsync/rename 逻辑。

---

# 26. 状态机汇总

## 26.1 Node

```text
pending -> provisioning -> active -> removing -> deleted
pending/provisioning -> aborted
```

## 26.2 Link

```text
pending -> prepared -> active -> removing -> deleted
pending/prepared -> aborted
```

## 26.3 Join Token

```text
issued -> claimed -> provisioning -> commit_decided -> committed
issued -> expired
claimed/provisioning -> aborted|failed
```

## 26.4 Operation

```text
queued -> preparing -> waiting -> activating -> commit_decided
       -> finalizing -> succeeded
任意可逆阶段 -> failed|cancelled
commit_decided 后不得 cancelled
```

## 26.5 Epoch

见第 14 章；commit_decided 是唯一不可逆点。

## 26.6 Agent Transaction

```text
idle -> prepared -> activated -> committed -> idle
prepared -> rolling_back -> idle
activated -> rolling_back -> idle
```

## 26.7 本地删除

```text
none -> remove_prepared -> uninstalling -> cleaned
remove_prepared -> cancelled   // 仅 survivor Epoch ACTIVATE 前
```

进入 `uninstalling` 后只能继续清理，不得重新启动 Agent。

## 26.8 可靠上行

```text
outbox_empty -> queued(seq=n) -> in_flight(seq=n)
             -> acked/delete -> queued(next) | outbox_empty
```

gap、并行 in-flight 和 seq 复用都不是合法状态。

---

# 27. 测试计划

## 27.1 M0 数据面 Spike

五节点 netns：

```text
H, A, B, C, D
```

必须验证：

1. 单 wireguard-go Device 多 Peer；
2. listener 动态 endpoint roaming；
3. initiator NAT keepalive；
4. Transport AllowedIPs；
5. IP-in-IP；
6. 次链路无 FIB 时严格休眠；
7. 三跳路径；
8. 非对称路径；
9. 策略 LPM；
10. all-pairs loop detection；
11. 精确 ACL；
12. Transition ACL union；
13. TTL 环路终止；
14. ICMP unreachable/time-exceeded/frag-needed；
15. MTU 探测；
16. queue backpressure；
17. 64 Peer 空闲资源；
18. 小包 PPS 和三跳吞吐。

## 27.2 M1 Agent

- identity；
- real TUN/mem TUN；
- 单 WG Device；
- NodeConfig；
- active.ref；
- transaction Journal；
- command idempotency；
- durable outbox；
- TLS control stream；
- relay；
- recovery；
- Launcher Unix socket。

## 27.3 M2 Controller

- schema/migrations；
- snapshot；
- changeset；
- route compiler；
- exact ACL；
- Activation DAG、串行 activation order、MixedRuntime 前缀验证；
- reverse-topology rollback；
- commit_decided；
- finalizer；
- operation；
- crash recovery。

## 27.4 M3 Provisioning

- Join Bundle；
- listener asset serving；
- claim idempotency；
- session token；
- listener PREPARED-before-Ready；
- resume installer；
- lease ownership switch；
- Join Epoch；
- failed Join cleanup。

## 27.5 M4 UI/API

- allowlist；
- trusted proxy；
- Argon2id；
- CSRF；
- idempotency key；
- revision conflict；
- topology/path preview；
- operation and epoch inspection；
- secret redaction。

## 27.6 M5 Update/Delete/Uninstall

- content-addressed pull-through cache；
- leaf-to-root update；
- control last；
- slot rollback；
- control DB copy migration；
- online/offline delete；
- participant abandon；
- local uninstall；
- full network uninstall。

## 27.7 必须通过的故障测试

1. PREPARE 文件 fsync 后崩溃；
2. PREPARE ACK 丢失；
3. ACTIVATE Journal fsync 后、内存切换前崩溃；
4. ACTIVATE 成功但 ACK 丢失；
5. 串行 ACTIVATE 节点执行成功但控制流在 ACK 前断线；
6. 逆拓扑 rollback 中控制端崩溃；
7. rollback 节点永久离线；
8. commit_decided 事务提交后控制端崩溃；
9. COMMIT 只到达部分节点；
10. committed 节点清理旧资源前崩溃；
11. 新节点 ACTIVATE 后 Provisioning lease 到期；
12. pending child 本地过期但 Epoch 已 activated；
13. Join Ready 写 listener 磁盘后响应丢失；
14. Bootstrap 进程在每个安装状态退出后重跑；
15. 同 Ticket 相同密钥重试；
16. 同 Ticket 不同密钥重放；
17. failed Join 地址永久不复用；
18. listener 缓存资产被篡改；
19. 父节点缓存缺失时多级 pull-through；
20. 上行 seq 重放、同 seq 不同 hash、gap 和 ACK 丢失；
21. 节点时钟偏差数小时但仍处于证书有效期时控制协议正常；年份明显错误时明确返回 `clock_out_of_range`；
22. 中间节点修改下行 bytes；
23. 中间节点重复转发命令；
24. 错误控制父 endpoint 探测失败并保持旧连接；
25. 新 endpoint 探测成功后切换时断线并回滚；
26. 次链路 MTU 不足被拒绝；
27. 删除节点后旧机器重新握手；
28. 在线删除 ACK 丢失但节点已卸载；
29. Launcher 卸载时 systemd 不重启 Agent；
30. 叶节点更新失败回滚，父节点不受影响；
31. 控制端更新 migration 失败，二进制与 DB 一并回滚；
32. 非可信代理伪造 X-Forwarded-For；
33. UI 公网来源被拒绝；
34. 200 节点 all-pairs 编译在红线内；
35. 300 节点超规格压力测试不崩溃且明确告警；
36. 只改变 epoch/config_version 时 semantic_hash 不变且 affected_nodes 为空；
37. Linux UDP socket PMTU/DF options 回读成功，超长发送产生 EMSGSIZE/UnderlayError；
38. 匿名 HTTP 只能读取 Bundle 固定的 Bootstrap digest，其他资产返回 401/403；
39. source 节点无法构造不属于自身 control_path 的上行 envelope；Relay 拒绝错误 first-hop child；
40. 删除中转节点时目标在 Detach commit_decided 前始终继续转发，之后 survivor FIB 不再引用目标；
41. 同一 asset digest 被多个 Release/component 引用时 Schema 和缓存均正常；
42. 每个 activation prefix 与每个 rollback prefix 均执行完整 MixedRuntime flow/ACL/resource 验证。

---

# 28. 实施顺序

1. 先完成 M0，证明单 Device、多 Peer、IP-in-IP 和用户态 FIB。
2. 先完成 packet parser、MTU、TTL 和 ICMP，再进入控制面。
3. 完成唯一 route resolver 和 simulator，禁止临时复制逻辑。
4. 完成 Agent atomic state、Journal 和启动恢复。
5. 完成签名信封、durable outbox 和命令幂等。
6. 完成 Controller Snapshot/Compiler/Epoch，不先做复杂 UI。
7. 完成逆拓扑 rollback 和故障注入后，才实现 Join。
8. Join 必须先闭合资产分发和初始信任链。
9. 完成 RemoteAddLink 和 endpoint 探测。
10. 最后实现更新、删除、卸载和 UI 完整体验。

---

# 29. 最终实现原则

1. 每节点只有一个 WireGuard Device。
2. 普通节点不依赖公网 Release 源。
3. 安装信任必须能从 Join Bundle 闭合。
4. Overlay 与 Transport 永远分离。
5. WireGuard AllowedIPs 只包含 Transport `/32`。
6. 次链路 active 不等于进入业务 FIB。
7. 路由、ACL、预览和事务计划共用同一 resolver。
8. 子树路由不得假设地址连续。
9. 所有 Candidate 必须通过全节点对路径模拟。
10. PREPARE 前完整持久化。
11. Journal 先于运行切换。
12. ACTIVATE 后本地超时无权删除资源。
13. ACTIVATE 严格串行，回滚使用实际 activated 前缀的逆序。
14. commit_decided 后只前进，不回滚。
15. participant 只以 closed_at 释放槽位。
16. 上行事务消息直到控制端 ACK 前都保存在 durable outbox。
17. 消息接受不依赖可靠墙钟。
18. 节点 TLS 身份以 Network ID + URI SAN node_id 为准。
19. 叶证书不得超过 CA 到期日。
20. endpoint 切换必须先验证新地址。
21. 更新从叶到根，控制端最后。
22. 控制端 DB 迁移必须基于一致副本并可整体回滚。
23. 地址、ID、Ticket、命令和 tombstone 永不复用。
24. UI 只信任真实 RemoteAddr 或明确可信代理。
25. 在线 MTU 修改不属于 v1。
26. 可靠上行严格 stop-and-wait，不预留或跳过 seq。
27. Bootstrap 只有固定 digest 的 Bootstrap 二进制允许匿名读取。
28. 删除必须先准备、再重路由、最后执行卸载。
29. 不实现本文档未定义的恢复、迁移、动态路由或证书轮换能力。

---

# 30. 实现语言、依赖和构建冻结

## 30.1 语言与进程

v1 使用 Go 实现：

```text
anylink            // Agent；控制节点额外启用 Controller/UI
anylink-launcher   // 极小 root supervisor
anylink-bootstrap  // 一次性安装器
anylink-sign       // 离线 Release 签名工具
```

禁止在 v1 中拆成微服务。控制端 Controller、Agent、UI、资产服务在同一 `anylink` 进程内，通过 package 边界隔离。

## 30.2 依赖冻结

- `wireguard-go` 必须 pin 到明确 tag/commit；
- SQLite driver 必须 pin 版本和编译选项；
- 每次依赖升级单独 PR，附兼容测试；
- 禁止 `go get -u` 批量升级；
- Release 构建使用锁定 toolchain 和 reproducible flags；
- 生成 SBOM、源码 commit、依赖清单和二进制 SHA-256。

`wireguard-go` adapter 必须由编译期接口断言和黑盒测试保护。上游 TUN/Bind 接口变化时，先修改 adapter 测试，不能让业务层直接追随上游 API。

Linux `AnylinkBind` 属于 v1 必需组件，不是可选优化。不得把 upstream default Bind 直接传给 Device 绕过 PMTU Socket 配置。

## 30.3 构建产物

每个平台至少：

```text
anylink-linux-amd64
anylink-linux-arm64
anylink-launcher-linux-amd64
anylink-launcher-linux-arm64
anylink-bootstrap-linux-amd64
anylink-bootstrap-linux-arm64
manifest.json
manifest.sig
sbom.spdx.json
```

所有二进制：

- 静态或明确记录动态依赖；
- `--version` 输出版本、commit、build time、protocol range、schema range；
- 不在版本输出中泄露路径或构建机用户名。

---

# 31. 数据面实现契约

## 31.1 MemTUN 方向定义

对 `wireguard-go`：

```text
MemTUN.Read  = Anylink 把待加密 WG plaintext outer packet 交给 WireGuard
MemTUN.Write = WireGuard 把已解密 WG plaintext outer packet 交给 Anylink
```

实现要求：

- 实现 pinned `tun.Device` 全部方法；
- BatchSize 在生命周期内不变；
- Read/Write 支持批量；
- Write 返回前必须同步处理或复制输入，不能保存上游临时 slice；
- Read 必须复制到调用方提供的 buffer；
- Close 幂等，关闭后 Read/Write 返回 `os.ErrClosed`；
- Events 至少正确发送 Up、Down；
- 队列有界；
- 不允许 goroutine 泄漏。

## 31.2 数据面队列

默认逻辑队列：

```text
os_tun_to_forwarder      1024 packets
wg_tun_to_forwarder      1024 packets
forwarder_to_wg          1024 packets
icmp_generation          256 packets
```

这些是默认值，不是 CLI 暴露参数。后续调整必须基于 benchmark。

队列策略：

- 控制面永不写入数据面 packet queue；
- 满时 drop newest；
- 每队列独立 counter；
- 每秒最多一条聚合 warning；
- buffer pool 只回收固定容量 buffer，超大异常包直接释放。

## 31.3 Packet parser

禁止直接对未验证 buffer 做 unsafe struct cast。parser 返回：

```go
type IPv4Packet struct {
    HeaderLen  int
    TotalLen   int
    TTL        uint8
    Protocol   uint8
    Src        netip.Addr
    Dst        netip.Addr
    DF         bool
    Raw        []byte
    Payload    []byte
}
```

校验失败必须返回稳定错误码：

```text
packet_too_short
invalid_ipv4_version
invalid_ihl
invalid_total_length
invalid_checksum
unsupported_fragment
unsupported_protocol
invalid_overlay_source
invalid_overlay_destination
```

v1 拒绝所有收到的 IPv4 fragment：`MF=1` 或 fragment offset 非零。

## 31.4 AnylinkBind

`AnylinkBind` 是对 pinned upstream default Bind 的受控包装，实现同一个 `conn.Bind` 接口：

1. `Open(port)` 调用 inner Bind 的 Open；
2. 要求 inner 同时实现 `conn.PeekLookAtSocketFd`；
3. 取得 IPv4/IPv6 socket fd 后设置并回读 PMTU/RECVERR options；
4. 任一步失败，立即关闭 inner Bind 并返回启动错误；
5. 然后才把 ReceiveFuncs 返回给 wireguard-go。

`Send(bufs, endpoint)`：

- 委托 inner Send；
- 捕获 `EMSGSIZE`；
- 向有界 `UnderlayErrors()` side channel 写入：

```go
type UnderlayError struct {
    Endpoint      string
    AddressFamily int
    AttemptedSize int
    KnownPMTU     int // unknown 时为 0
    Err           error
}
```

- endpoint 到 link 的关联由 Agent 使用当前 Peer endpoint snapshot 完成；
- 若多个 Peer 暂时共享同一 endpoint，全部标记 degraded 并依靠 LinkProbe 精确确认。

error queue reader：

- 使用 `dup` 后的 fd 读取 `MSG_ERRQUEUE`，不接管普通 UDP receive；
- 解析 ICMPv4 Fragmentation Needed 与 ICMPv6 Packet Too Big；
- 输出同一 UnderlayError side channel；
- Close 时停止 reader、关闭 dup fd，再关闭 inner Bind；
- side channel 满时聚合计数，不能阻塞 WireGuard Send。

其余方法 `SetMark/ParseEndpoint/BatchSize` 透明委托，BatchSize 不得改变。

该包装依赖 upstream 明确提供的 Bind 与 PeekLookAtSocketFd 能力；若 pinned 版本不提供，构建或启动必须失败，不得静默退回可分片 UDP。

## 31.5 WireGuard Peer 应用

业务层构造期望 PeerSet，adapter 负责生成 UAPI：

```text
private_key=<self>
listen_port=<local wg port>
public_key=<peer>
allowed_ip=<peer transport>/32
endpoint=<resolved addr:port>   // initiator only
persistent_keepalive_interval=25 // initiator only
```

listener 不设置 endpoint。删除 Peer 必须按 public key 精确删除。

应用后必须 `IpcGet` 回读并验证：

- public key；
- allowed IP；
- endpoint 角色；
- keepalive；
- listen port。

UAPI 输出解析不得依赖字段顺序。

## 31.6 Runtime 原子切换

```go
type Runtime struct {
    ConfigVersion uint64
    Epoch         uint64
    FIB           *ImmutableFIB
    ACL           *ImmutableACL
    Peers         *PeerRuntimeIndex
}
```

转发热路径只通过 `atomic.Pointer[Runtime]` 读取，不获取 Controller/Journal 锁。切换后旧 Runtime 在所有 reader 退出后回收，可使用 Go GC，不允许原地修改 map/slice。

---

# 32. 控制协议消息注册表

## 32.1 顶层帧

```text
HELLO
PING
PONG
DOWN_ENVELOPE
UP_ENVELOPE
UP_ACK
UP_NACK
PROTOCOL_ERROR
```

顶层使用固定二进制 type byte + canonical JSON body。v1 不启用压缩。

## 32.2 Hello

```json
{
  "protocol_min": 1,
  "protocol_max": 1,
  "network_id": "uuid",
  "node_id": 7,
  "boot_id": "hex128",
  "agent_version": "1.0.0",
  "runtime_epoch": 12,
  "runtime_phase": "activated",
  "durable_active_version": 42,
  "runtime_version": 43
}
```

TLS 身份与 hello node_id/network_id 不一致立即关闭。

## 32.3 下行命令类型

```text
CONFIG_PREPARE
CONFIG_ACTIVATE
CONFIG_ROLLBACK
CONFIG_COMMIT
TRANSACTION_QUERY
PREPARE_PROVISIONING
ABORT_PROVISIONING
SET_BOOTSTRAP_READY
PREPARE_SECONDARY_LINK
PROBE_PARENT_ENDPOINT
UPDATE_PREPARE
UPDATE_SWITCH
REMOVE_PREPARE
REMOVE_EXECUTE
LOCAL_RESOURCE_CLEANUP
UNINSTALL_ALL
```

每种命令必须有：

- payload schema；
- durable success 定义；
- 幂等重试行为；
- 可重试错误集合；
- 最终错误集合；
- 是否允许 epoch=0；
- 最大 payload bytes。

未注册 type 返回 `unsupported_command_type`，不得忽略。

## 32.4 控制超时

默认：

```text
TCP connect              10s
TLS handshake            10s
hello                     10s
ping interval             20s
pong timeout              10s
idle dead connection      60s
transaction query         15s
LinkProbe                 5s x 3
endpoint probe            10s x 3
```

事务命令没有基于总墙钟的自动失败截止时间；超时只触发查询和重试。

---

# 33. Agent 本地 SQLite 规范

## 33.1 commands.db

```sql
CREATE TABLE command_records (
  command_id      TEXT PRIMARY KEY,
  request_hash    TEXT NOT NULL,
  type            TEXT NOT NULL,
  epoch           INTEGER NOT NULL,
  state           TEXT NOT NULL CHECK(state IN (
                    'received','executing','succeeded',
                    'failed_retryable','failed_final')),
  result_hash     TEXT NOT NULL DEFAULT '',
  result_json     TEXT NOT NULL DEFAULT '{}',
  created_at      INTEGER NOT NULL,
  updated_at      INTEGER NOT NULL
) STRICT;
```

执行前先插入 received；改变本地 durable 状态与 command record 的成功结果必须按命令定义排序，不能先写 succeeded 再写配置。

## 33.2 outbox.db

```sql
CREATE TABLE meta (
  key TEXT PRIMARY KEY,
  value INTEGER NOT NULL
) STRICT;

INSERT INTO meta(key,value) VALUES('next_seq',1);

CREATE TABLE outbox (
  seq            INTEGER PRIMARY KEY,
  msg_type       TEXT NOT NULL,
  envelope_hash  TEXT NOT NULL,
  envelope_bytes BLOB NOT NULL,
  created_at     INTEGER NOT NULL,
  last_sent_at   INTEGER NOT NULL DEFAULT 0,
  attempt_count  INTEGER NOT NULL DEFAULT 0
) STRICT;
```

只允许最小 seq 发送。ACK 删除与 next seq 无关。

## 33.3 本地 DB durability

- WAL + synchronous FULL；
- 单 writer；
- 关键事务后检查 commit 返回；
- corruption 时 fail-stop，不创建空 DB 覆盖；
- 保留损坏文件并输出恢复指引；
- 不把 commands/outbox 当普通缓存 GC。

---

# 34. 编译器固定流水线

```go
func CompileChange(active ActiveSnapshot, cs ChangeSet) (*Compilation, error) {
    candidate := ApplyChangeSet(active, cs)
    ValidateSchema(candidate)
    ValidateLifecycle(candidate)
    ValidateAddresses(candidate)
    ValidateControlTree(candidate)
    ValidatePhysicalLinks(candidate)
    ValidatePolicies(candidate)

    expanded := ExpandPolicies(candidate)
    semantics := CompileAllNodeSemantics(candidate, expanded)
    ValidateAllPairs(candidate, semantics)
    acls := CompileExactACL(candidate, semantics)
    semantics = AttachACL(semantics, acls)

    affected := CompareSemanticHashes(active, semantics)
    dag := BuildActivationDAG(active, candidate, affected)
    order := DeterministicTopoSort(dag)
    ValidateMixedPrefixes(active, candidate, semantics, order)
    ValidateRollbackPrefixes(active, candidate, semantics, order)

    return BuildCompilation(...)
}
```

纯函数阶段禁止：

- DB write；
- DNS resolve；
- 网络探测；
- 当前时间参与结果；
- 随机数参与语义；
- map 无序输出。

LinkProbe、endpoint probe 等外部 readiness 在 Operation PREPARE 阶段完成，结果作为 changeset 前置条件引用，不混入纯编译器。

---

# 35. API 具体请求契约

## 35.1 通用头

变更请求：

```text
Content-Type: application/json
Idempotency-Key: UUID
If-Match: "snapshot-<revision>"
X-CSRF-Token: ...
```

请求体中仍保留 `base_snapshot_revision`，两者必须一致。

## 35.2 创建 Join

```json
POST /ui/api/tokens
{
  "base_snapshot_revision": 21,
  "listener_node_id": 3,
  "node_name": "jp-exit",
  "listener_endpoint_host": "example.com",
  "listener_wg_endpoint_port": 51820,
  "listener_mgmt_endpoint_port": 8443,
  "claim_ttl_seconds": 900
}
```

返回只展示一次完整 install command；后续 GET 只返回 jti、指纹和状态，不再返回 Ticket 明文。

## 35.3 创建次链路

```json
POST /ui/api/links
{
  "base_snapshot_revision": 21,
  "listener_node_id": 3,
  "initiator_node_id": 9,
  "listener_endpoint_host": "10.0.0.3",
  "listener_wg_endpoint_port": 51820
}
```

## 35.4 创建策略

```json
POST /ui/api/policies
{
  "base_snapshot_revision": 21,
  "anchor_node_id": 3,
  "source_mode": "exact",
  "source_node_id": 9,
  "dst_prefix": "198.18.0.7/32",
  "via_link_id": 44
}
```

响应必须包含：

- 展开的 source node IDs；
- 展开的 destination node IDs；
- 受影响 flow；
- path before/after；
- 是否有 inert flow；
- affected nodes；
- 预计 activation order。

## 35.5 错误码

至少：

```text
revision_conflict
idempotency_payload_mismatch
node_not_active
node_has_control_children
link_pair_exists
link_not_adjacent_to_anchor
policy_empty_destination_set
ambiguous_policy
candidate_unreachable
candidate_loop
mixed_runtime_unreachable
mixed_runtime_loop
activation_dependency_cycle
config_too_large
mtu_immutable
open_participant_conflict
asset_not_ready
release_incompatible
operation_not_cancellable
not_implemented
```

---

# 36. Operation 编排与取消规则

| Operation | commit_decided 前可取消 | 需要 Epoch | 关键不可逆点 |
|---|---:|---:|---|
| Join | 是 | 是 | Join Epoch commit_decided |
| AddSecondaryLink | 是 | 是 | Link Epoch commit_decided |
| UpdateEndpoint | 是 | 是 | Endpoint Epoch commit_decided |
| Add/RemovePolicy | 是 | 是 | Policy Epoch commit_decided |
| UpdateAgent | 仅切 slot 前 | 否 | 新 slot 健康并确认 |
| DeleteNode | 仅 REMOVE_PREPARE 后且 survivor Epoch 尚未开始 ACTIVATE 时 | 是 | survivor Epoch commit_decided 后不可恢复为 active |
| FullUninstall | 否，开始后仅继续 | 否 | 第一节点确认 UninstallAll accepted |

取消不是删除 Operation 行。必须写终态、原因和已清理资源。

---

# 37. 健康判定与告警阈值

## 37.1 节点在线

```text
online    = heartbeat age <= 90s 且 control stream connected
stale     = 90s < age <= 180s
offline   = age > 180s 或父节点确认连接断开
```

事务判断不只依赖 heartbeat；使用 durable ACK/query。

## 37.2 WireGuard link

```text
up        = latest handshake age <= 90s
stale     = 90s < age <= 180s
down      = no handshake 或 age > 180s
```

新链路准备阶段：45 秒内无首次 handshake 即失败。

## 37.3 磁盘

```text
warning  = 可用空间 < max(2 GiB, 15%)
critical = 可用空间 < max(1 GiB, 8%)
```

critical 时：

- 拒绝新 update/join；
- 允许事务 ACK、rollback、finalize、delete；
- 不删除 Journal/outbox；
- 先清理安全 partial/cache。

---

# 38. 更新状态机补充

每目标节点：

```text
queued -> asset_ready -> switching -> health_checking
       -> succeeded
       -> rolled_back
       -> failed
```

规则：

- 同时只更新一个控制树深度层；
- 默认每层并发 4，可配置但不超过 16；
- 更新 parent 会造成其子树控制流和经过该节点的数据面短暂中断，UI 必须明确显示维护影响；
- 父节点更新前，所有 active child 必须已在目标版本或被兼容矩阵明确允许；
- 控制端最后；
- Launcher 不随常规 rollout 切换，manifest 中可重复引用现有 Launcher digest；
- 同一 digest 可被多个 Release 引用。

兼容元数据至少：

```json
{
  "protocol_min": 1,
  "protocol_max": 1,
  "config_schema_min": 1,
  "config_schema_max": 1,
  "local_state_schema_min": 1,
  "local_state_schema_max": 1,
  "controller_db_schema_from": 1,
  "controller_db_schema_to": 1
}
```

---

# 39. AI 编码防偏清单

后续 AI 开始任何模块前必须把以下内容放入任务上下文：

1. 本次只实现哪个 milestone/package；
2. 明确输入、输出和错误码；
3. 指出不得实现的相邻功能；
4. 列出对应状态机；
5. 列出必须通过的单元/集成测试；
6. 要求先写测试和接口，再写实现；
7. 不允许修改本文冻结不变量；
8. 不允许为了测试通过而改大超时、队列或 frame 上限；
9. 不允许用 in-memory map 代替要求 durable 的 DB/Journal；
10. 不允许把 TODO 当成功路径；
11. 不允许吞掉 fsync、SQLite commit、TLS、hash 或签名错误；
12. 不允许在控制端不可达时自动改变业务 FIB；
13. 不允许新增备用父、自动重连次链路、动态 failover；
14. 不允许直接执行 shell 拼接命令；
15. 不允许把 secret 打进日志或错误响应。

推荐每个 AI 任务使用格式：

```text
目标：
允许修改的目录：
禁止修改的目录：
输入契约：
输出契约：
状态转换：
持久化顺序：
失败语义：
必须测试：
明确不做：
```

---

# 40. AI 编码任务拆分与依赖门禁

任何单次 AI 编码任务不得跨越两个阶段的 gate。只有上一阶段验收通过并提交固定接口后，才能开始下一阶段。

## 40.1 T00 仓库与规范骨架

允许目录：

```text
cmd/
internal/buildinfo/
spec/
testdata/golden/
.github/workflows/
```

交付：

- 四个命令空壳与 `--version`；
- pinned Go toolchain/dependency；
- lint/test/race CI；
- JSON canonicalization 与 Ed25519 golden vector；
- 禁止业务网络功能。

Gate：全平台交叉编译、SBOM、重复构建 hash 可解释。

## 40.2 T01 Packet/ICMP

允许目录：`internal/dataplane/packet`、`icmp`。

交付：严格 IPv4 parser、checksum、TTL、三类 ICMP、fuzz target。

禁止：TUN、WireGuard、路由、goroutine。

Gate：畸形包 corpus、fragment 拒绝、ICMP 不递归测试全通过。

## 40.3 T02 MemTUN 与队列

允许目录：`internal/dataplane/memtun`。

交付：pinned `tun.Device` adapter、有界 batch queue、Close/Events。

禁止：真实 UDP、Peer 配置、控制面。

Gate：race、泄漏、背压和批量读写测试全通过。

## 40.4 T03 AnylinkBind

允许目录：`internal/dataplane/wgbind`。

交付：`conn.Bind` 包装、Socket option 回读、EMSGSIZE/error queue、UnderlayErrors。

禁止：静默 fallback、业务 FIB。

Gate：Linux netns 中 IPv4/IPv6 PMTU 测试和 fd/goroutine 泄漏测试通过。

## 40.5 T04 单 Device 数据面 Spike

允许目录：`wgdevice`、`forwarder` 与专用 netns 测试。

交付：单 Device 多 Peer、Transport AllowedIPs、IP-in-IP、LinkProbe。

禁止：Controller、SQLite、UI、策略编辑。

Gate：第 27.1 节 M0 基础项目通过，次链路无 FIB 时只见 keepalive/Probe。

## 40.6 T05 Resolver 与 Simulator

允许目录：`internal/route/**`。

交付：immutable exact tables、唯一 resolver、FlowTrace、MixedRuntimeView。

禁止：数据库、DNS、网络调用、宽前缀 runtime match。

Gate：golden topology、loop/no-route/invalid-next-hop、determinism 和 fuzz/property tests 通过。

## 40.7 T06 Agent 持久化内核

允许目录：`internal/storage/atomicfile`、`agent/journal`、`agent/commands`、`agent/outbox`。

交付：atomic file、commands.db、stop-and-wait outbox、transaction recovery。

禁止：真实控制端；可用 fake transport。

Gate：每个 fsync/rename/SQLite commit 故障点注入后状态可恢复且不伪造成功。

## 40.8 T07 控制协议

允许目录：`internal/controlproto/**`、`mgmt/tlsmux`。

交付：ALPN-specific TLS、frame、签名 envelope、上下行 path、relay、ACK/NACK。

禁止：业务 Operation 和 UI。

Gate：修改 bytes、错误 path、错误 first-hop、seq gap、ACK 丢失和协议降级测试通过。

## 40.9 T08 Controller Schema 与 Snapshot

允许目录：`storage/sqlite`、`controller/snapshot`。

交付：migration 1、epoch 0、ActiveSnapshot、应用不变量、备份/恢复。

禁止：发网络命令。

Gate：Schema 在目标 SQLite 版本执行，foreign_key_check/integrity_check、并发 revision 测试通过。

## 40.10 T09 Compiler

允许目录：`controller/compiler`、`controller/acl`。

交付：selector expansion、semantic/artifact hash、all-pairs、ACL、DAG/order/Mixed prefixes。

禁止：数据库写、网络探测、当前时间/随机数影响输出。

Gate：同输入 byte-for-byte 相同；只改 epoch/version 不改变 affected；200 节点性能/大小红线通过。

## 40.11 T10 Epoch Engine

允许目录：`controller/epoch`、`agent/runtime`。

交付：PREPARE、串行 ACTIVATE、query、rollback、commit_decided、Finalize。

禁止：Join、Update、Delete UI。

Gate：第 27.7 节 1–10 及控制端重启矩阵通过。

## 40.12 T11 Provisioning

允许目录：`controller/provisioning`、`mgmt/bootstrap`、Bootstrap cmd。

交付：Bundle、Ticket、claim/session、PREPARED-before-Ready、资产闭环、Join Epoch。

禁止：普通节点访问公网 Release、Ready 前 enabled service。

Gate：每个 install.json 状态中断恢复、Ticket 重放、SPKI/hash 错误、地址烧毁通过。

## 40.13 T12 次链路与 endpoint

允许目录：对应 Operation package。

交付：Add/Remove secondary link、LinkProbe、endpoint make-before-break。

禁止：自动把次链路加入 FIB、自动 failover。

Gate：失败恢复旧 endpoint；新 link reference count=0；删除有引用 link 返回冲突证据。

## 40.14 T13 UI/API

允许目录：`ui/` 与 API adapter。

交付：OpenAPI 实现、allowlist/trusted proxy、Session/CSRF、Operation 展示。

禁止：UI 内复制编译/路由逻辑；必须调用 controller service。

Gate：权限、代理伪造、idempotency、revision conflict、secret redaction 通过。

## 40.15 T14 Update

交付：asset pre-stage、leaf-to-root、slot switch、controller DB copy migration。

Gate：任一节点失败不继续父层；控制端 binary+DB 整体回滚通过。

## 40.16 T15 Delete/Uninstall

交付：REMOVE_PREPARE、survivor Detach Epoch、REMOVE_EXECUTE、offline delete、full uninstall。

Gate：删除中转节点不先停机；父 deletion capability 在最后一条 ACK 后才删除。

## 40.17 T16 硬化与发布

交付：200 节点 benchmark、300 节点超规格测试、fuzz/race、审计、SBOM、安装包。

Gate：附录 C 全部满足。

---

# 41. 必须落地的机器可读契约

在对应模块进入实现前，仓库必须存在并由测试读取以下文件：

```text
spec/node-config.schema.json
spec/compiled-semantics.schema.json
spec/down-envelope.schema.json
spec/up-envelope.schema.json
spec/heartbeat.schema.json
spec/join-bundle.schema.json
spec/join-ticket.schema.json
spec/release-manifest.schema.json
spec/openapi.yaml
spec/sql/0001_init.sql
spec/protocol/message-types.json
spec/errors.json
testdata/golden/jcs/*.json
testdata/golden/signatures/*.json
testdata/golden/topologies/*.json
```

规则：

1. 文档和 machine-readable contract 冲突时停止实现，先修设计；不得让代码自行选择。
2. JSON Schema 必须拒绝未知字段，除非 schema 明确标记 extension point。
3. OpenAPI 中每个 mutation 都声明 Idempotency-Key、If-Match、202 Operation 和统一错误模型。
4. SQL migration 必须与第 17 章等价，并由 CI 在空库、旧库副本和故障注入场景执行。
5. message type registry 必须分配固定数字 ID；删除类型只能标 reserved，不能复用 ID。
6. errors.json 固定稳定错误码、HTTP 映射、retryable 属性和是否允许展示 detail。
7. golden topology 同时驱动 compiler、simulator、UI path-preview 和 Agent resolver 测试。
8. 任何改变 canonical bytes、hash、签名输入、DB schema 或 wire protocol 的 PR 必须显式升级对应 schema/protocol version，并附迁移或兼容说明。

---

# 附录 A：旧版实现迁移到 v5.0 的指引

若已有代码基于 v3.0/v4.0 开始开发，必须先完成以下迁移：

1. 删除 Hub/Spoke 多 Device 抽象，合并为 NodeWGDevice + PeerMap。
2. 引入 Linux `AnylinkBind`，对 WireGuard UDP Socket 强制 PMTU/DF，并暴露 EMSGSIZE/error queue。
3. 将 link_id 映射到 remote transport/public key，而不是 device 实例。
4. 把节点安装下载源从 GitHub 改为 listener Bootstrap/asset endpoint，并严格区分匿名 Bootstrap 与 mTLS asset ALPN。
5. 引入 Join Bundle、Bootstrap 可恢复状态目录和 controller-authoritative claim expiry。
6. 将 NodeConfig 拆分为 `CompiledNodeSemantics.semantic_hash` 与带 epoch/version 的 `artifact_hash`。
7. 将高层 policy 改为 anchor + exact/subtree source selector + dst prefix + via link，并编译为精确 `(src,dst)` 表。
8. 将 ACL 编译改为 all-pairs trace 反推。
9. 把 policy `via_node_id` 数据库字段改为 `via_link_id`。
10. 去除 nodes 表中的重复地址列，以 address_allocations 为唯一事实源。
11. 上行可靠队列改为严格 stop-and-wait，不再预留 seq block 或依赖 contiguous gap window。
12. 给 NodeConfig 加入 control_path 和 authorized_upstream_sources，Relay 按 source signature/first-hop child 验证。
13. ACTIVATE 改为确定性单节点串行，并验证每个 MixedRuntime 前缀；回滚仅逆序撤销实际 activated 前缀。
14. 心跳拆分 durable active version、runtime version、boot_id 和 heartbeat_seq。
15. Release Schema 拆为可复用 `asset_blobs` 与 `release_assets`，允许同 digest 多版本引用。
16. 更新顺序改为叶到根、控制端最后；控制端 DB 使用一致副本迁移。
17. 在线删除改为 REMOVE_PREPARE -> survivor Detach Epoch -> REMOVE_EXECUTE，不得先停目标 Agent。
18. 增加 endpoint probe、证书 URI SAN、clock_out_of_range 和 ALPN-specific TLS 配置。
19. 删除在线 UpdateNetworkMTU；v1 在首个普通节点 active 后冻结 MTU。
20. 补齐本文件第 27 章新增故障测试后再继续功能开发。

迁移完成前，不应把旧代码视为可部署实现。

---

# 附录 B：关键 ADR

## ADR-001 单 WireGuard Device

每节点一个 Device，每邻居一个 Peer。拒绝 per-link Device。

## ADR-002 用户态多跳

WG 只做一跳认证和加密；IP-in-IP + 用户态 FIB 做多跳。

## ADR-003 控制树固定

v1 不迁移控制父，不通过次链路恢复控制。

## ADR-004 精确编译

高层 selector 只存在于控制端；Agent 只执行精确表。

## ADR-005 串行激活

v1 牺牲部分提交速度，换取可枚举、可验证的 MixedRuntime 状态。

## ADR-006 MTU 冻结

v1 不在线修改 MTU，避免引入第二套过渡协议。

## ADR-007 Stop-and-wait 上行

控制消息吞吐低，优先选择最简单可靠的严格顺序协议。

## ADR-008 删除先绕流后停机

任何在线删除都必须先保证幸存网络不再经过目标。

---

# 附录 C：最终 Definition of Done

Anylink v1 只有同时满足以下条件才可标记完成：

- M0 五节点 netns 全通过；
- M1 Agent 断电恢复测试全通过；
- M2 每个 activation prefix 的 MixedRuntime 模拟全通过；
- Join 在每个 Bootstrap 状态崩溃后可恢复；
- Ticket 重放、错误密钥、错误 SPKI 全拒绝；
- 次链路无业务引用时抓包只见 keepalive/Probe；
- 200 节点编译和配置大小在红线内；
- 控制端在 PREPARE/ACTIVATE/commit_decided/Finalize 任一点崩溃可恢复；
- 删除中转节点时 survivor 流不中断或只出现设计允许的短暂在途丢包；
- 更新失败能够同时恢复旧二进制和对应 DB/本地状态；
- 所有 secret redaction 测试通过；
- 无已知 goroutine、fd、TUN、UDP socket、临时文件泄漏；
- 文档、OpenAPI、JSON schema、DB migration 和代码版本一致。

不满足其中任何一项，不得把项目标记为 production-ready。

---


至此，Anylink v5.0 作为 v1 的正式实现契约。任何与本文件冲突的旧设计、旧代码或 AI 推断均以本文件为准。
