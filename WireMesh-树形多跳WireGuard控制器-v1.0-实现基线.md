# WireMesh 树形多跳 WireGuard 控制器

> 版本：v1.0 IMPLEMENTATION BASELINE  
> 状态：实现基线草案  
> 平台：Linux + systemd，amd64 / arm64  
> 文档用途：产品、架构、AI 编程、测试、部署、验收的唯一依据  
> 变更原则：任何实现偏离必须先修改本文档，再进入编码

---

# 0. 产品定义

WireMesh 是一个集中式 WireGuard 多节点编排系统。

它把系统拆成两层：

1. **物理 WireGuard 链路**：用户手工选择两个节点，为它们建立一条明确方向、明确 Endpoint、明确端口的 WireGuard 邻接；
2. **逻辑互联网络**：用户从已有物理链路中选择一组连通且无环的边，创建一张命名网络，系统为成员节点分配独立网段中的 `/32` 地址，并自动编译多跳路由。

控制器必须公网可达，所有节点都能主动访问控制器。控制器负责节点安装文件、注册、配置下发、拓扑编译、状态采集、审计和 Web 可视化；业务数据不经过控制器。

---

# 1. 核心产品规则

## 1.1 节点加入

- 控制器通过一键命令安装；
- 控制器面板生成普通节点安装命令；
- 普通节点从控制器下载 Bootstrap、Agent、版本清单和更新包；
- 普通节点本地生成 WireGuard 私钥；
- 私钥永不上传；
- 节点注册完成后只显示为一个独立节点；
- 节点初始没有任何 WireGuard Peer；
- 节点初始不属于任何逻辑网络；
- 系统不得自动创建到控制器的 WireGuard 链路；
- 节点与控制器之间使用 HTTPS/mTLS 控制连接，与 WireGuard 数据链路完全独立。

## 1.2 物理链路

每次创建链路时，用户必须：

- 选择两个节点；
- 指定谁是发起方；
- 指定谁是监听方；
- 只填写监听方对发起方可达的 IP 或域名；
- 填写对外 UDP 端口；
- 可选填写 MTU；
- 可选填写 Keepalive；
- 可选命名该链路。

链路语义：

```text
initiator -> listener
```

只有 initiator 配置远端 Endpoint。

listener 只配置对方公钥和远端 Transport `/32`，不预设对方 Endpoint。listener 依靠 WireGuard 已认证 endpoint roaming 学习 initiator 的实际源地址。

## 1.3 角色永久冻结

一条物理链路创建后：

```text
initiator_node_id
listener_node_id
```

永久固定。

即使后续：

- 原 NAT 节点获得公网 IP；
- 原监听节点后来也可以主动访问对方；
- 网络质量变化；
- 新增端口映射；
- 系统观察到反方向也可达；

都不得自动反转旧链路。

要改变方向，必须删除旧链路并新建反向链路。若旧链路正被逻辑网络使用，则必须先完成安全迁移。

## 1.4 Endpoint 属于链路

Endpoint 不是节点全局属性。

同一个 IX 节点可以有：

```text
上海 -> IX：
Endpoint = 10.88.0.1:14304

日本 -> IX：
Endpoint = 203.0.113.20:51821
```

两条链路连接的是同一台 IX、同一个 WireGuard 公钥、同一个本地 WireGuard 接口，但发起方看到的 Endpoint 不同。

## 1.5 逻辑互联网络

物理链路建立成功后显示黄色，表示：

- WireGuard 握手成功；
- 物理邻接可用；
- 尚未加入任何逻辑互联网络；
- 默认不承载逻辑网络业务。

用户可以从黄色链路中选择一组边，创建一张逻辑网络。

逻辑网络必须：

- 有名称；
- 有独立 CIDR；
- 有显示颜色；
- 至少两个成员；
- 所选物理链路全部可用；
- 成员图连通；
- 成员图无环；
- 边数等于节点数减一。

因此每张逻辑网络是一棵树。

---

# 2. 架构

```mermaid
flowchart TB
    C[公网控制器<br/>Web UI / API / DB / Asset Server / Compiler]

    SH[上海 Agent]
    IX[IX Agent]
    JP[日本 Agent]
    US[美国 Agent]

    SH -->|HTTPS/mTLS| C
    IX -->|HTTPS/mTLS| C
    JP -->|HTTPS/mTLS| C
    US -->|HTTPS/mTLS| C

    SH -. WireGuard .-> IX
    JP -. WireGuard .-> IX
    US -. WireGuard .-> JP
```

控制器组件：

```text
control-server
├── Web UI
├── REST API
├── Authentication
├── Join Manager
├── Asset Server
├── Node Registry
├── Physical Link Manager
├── Logical Network Manager
├── Topology Compiler
├── Config Transaction Manager
├── Operation Center
├── Metrics Collector
├── Audit Log
├── Update Manager
└── SQLite/PostgreSQL
```

Agent 组件：

```text
agent
├── Bootstrap
├── Identity Manager
├── Controller Client
├── WireGuard Manager
├── Netlink Manager
├── Routing Manager
├── Firewall Manager
├── Config Store
├── Transaction Recovery
├── Metrics Reporter
├── Update Manager
└── systemd integration
```

---

# 3. 正式支持范围

## 3.1 v1 必须支持

- Linux；
- systemd；
- amd64；
- arm64；
- 标准内核 WireGuard；
- 一个控制器；
- 所有节点主动访问控制器；
- 每节点一个 WireGuard 接口；
- 每节点一个本地 WireGuard UDP 监听端口；
- 每条链路独立 Endpoint；
- 节点初始无 Peer；
- Web 手工两两建链；
- 物理拓扑可视化；
- 多张命名逻辑网络；
- 树形逻辑网络；
- 自动多跳；
- 每张网络独立地址段；
- 同一节点加入多张网络；
- 同一物理链路被多张网络复用；
- 新叶节点加入；
- 叶节点删除；
- 配置版本；
- 分阶段下发；
- 回滚；
- 控制器域名/IP在线修改；
- Agent、链路、网络、操作全可视化。

## 3.2 v1 明确不做

- Windows；
- macOS；
- IPv6 Overlay；
- 二层网络；
- 广播；
- VXLAN；
- BGP；
- OSPF；
- 环形逻辑网络；
- 冗余路径；
- 自动故障绕行；
- 动态最短路径；
- ECMP；
- 自动 NAT 穿透；
- STUN/TURN；
- 自动发现最佳 Endpoint；
- 自动交换链路方向；
- 同一节点对多条并行链路；
- 多 WireGuard 接口；
- 多本地 ListenPort；
- LAN 子网发布；
- Exit Node；
- CIDR 重叠；
- VRF；
- 网络命名空间隔离；
- 控制器高可用；
- 恶意中转节点下的端到端零信任。

---

# 4. 不变量

1. 每个节点恰好一套 WireGuard 密钥；
2. 每个节点恰好一个 WireGuard 接口；
3. 每个节点恰好一个本地 UDP ListenPort；
4. 每个节点拥有一个永久 Transport `/32`；
5. 同一无序节点对最多一条 live 物理链路；
6. 每条链路恰好一个 initiator；
7. 每条链路恰好一个 listener；
8. initiator/listener 创建后不可原地交换；
9. Endpoint 必须存储在 physical_link 上；
10. 只有 initiator Peer 配置 Endpoint；
11. listener Peer Endpoint 为空；
12. initiator 默认 Keepalive 25 秒；
13. listener 默认 Keepalive 0；
14. observed endpoint 不得覆盖 configured endpoint；
15. 所有逻辑网络 CIDR 全局不得重叠；
16. 每个节点在同一逻辑网络中最多一个地址；
17. 每张 active 逻辑网络必须是一棵树；
18. 每个成员对之间必须可达；
19. 每个成员对之间只有唯一逻辑路径；
20. Agent 不自行选路；
21. Agent 不自行发现替代 Endpoint；
22. Agent 不自行加入逻辑网络；
23. 所有配置由控制器编译；
24. 配置必须携带版本和哈希；
25. 所有路由变更必须先模拟；
26. 不同逻辑网络默认隔离；
27. 控制器 Endpoint 变更必须保留旧地址直到新地址被确认；
28. WireGuard 私钥不得上传；
29. 普通节点安装文件只从控制器下载；
30. 所有用户变更必须写审计日志。

---

# 5. 地址设计

## 5.1 Transport 地址

全局 Transport 池示例：

```text
100.127.0.0/16
```

节点注册时永久分配 `/32`：

| 节点 | Transport |
|---|---|
| 上海 | 100.127.0.1/32 |
| IX | 100.127.0.2/32 |
| 日本 | 100.127.0.3/32 |
| 美国 | 100.127.0.4/32 |

用途：

- 物理直连健康检测；
- 邻居身份；
- 黄色链路 Ping；
- WireGuard 基础 AllowedIPs；
- 不用于跨多跳业务。

Transport 地址不因逻辑网络删除而回收。

## 5.2 逻辑网络地址

示例：

```text
CN-JP = 10.200.0.0/24
PROD  = 10.201.0.0/24
MGMT  = 10.202.0.0/24
```

每个节点使用 `/32`：

```text
上海 = 10.200.0.1/32
IX   = 10.200.0.2/32
日本 = 10.200.0.3/32
```

禁止把节点地址设成 `/24`。

## 5.3 分配规则

- 跳过网络地址；
- 跳过广播地址；
- 单调分配；
- 删除后保留 tombstone；
- 默认不立即复用；
- 地址不足时拒绝新增成员；
- UI 必须显示可用地址数。

---

# 6. 节点状态机

```text
pending
installing
registered
online_unlinked
online_linked
degraded
offline
updating
deleting
deleted
failed
```

状态说明：

| 状态 | 含义 |
|---|---|
| pending | 已生成 Join Token |
| installing | Bootstrap 正在执行 |
| registered | 已注册但 Agent 尚未完全在线 |
| online_unlinked | 在线且没有物理链路 |
| online_linked | 在线且至少存在一条物理链路 |
| degraded | 配置不一致或关键检查失败 |
| offline | 心跳超时 |
| updating | Agent 更新中 |
| deleting | 删除流程中 |
| deleted | tombstone |
| failed | 安装或恢复失败 |

---

# 7. 节点 Join

## 7.1 控制器安装

控制器使用官方 Release 安装：

```bash
curl -fsSL https://release.example.com/wiremesh/install-control.sh | sudo bash
```

安装器必须：

1. 检查 Linux；
2. 检查 systemd；
3. 检查架构；
4. 下载固定版本；
5. 校验 SHA-256；
6. 验证发布签名；
7. 创建用户和目录；
8. 初始化网络 CA；
9. 初始化控制器命令签名密钥；
10. 初始化数据库；
11. 创建管理员；
12. 配置 HTTPS；
13. 启动服务；
14. 执行健康检查。

## 7.2 面板生成节点命令

节点命令示例：

```bash
curl -fsSL https://control.example.com/bootstrap/linux-amd64 \
  -o /tmp/wiremesh-bootstrap &&
echo '<JOIN_BUNDLE>' |
  sudo /tmp/wiremesh-bootstrap node-install
```

Join Bundle：

```json
{
  "version": 1,
  "network_id": "uuid",
  "join_token": "...",
  "expires_at": "...",
  "controller_endpoints": [
    "https://control.example.com:443"
  ],
  "controller_ca_fingerprint": "sha256:...",
  "controller_command_pubkey": "...",
  "bootstrap_sha256": "...",
  "nonce": "..."
}
```

## 7.3 Bootstrap 流程

1. 验证 Bundle；
2. 验证 Bootstrap 哈希；
3. 本地生成 Agent 密钥；
4. 本地生成 WireGuard 私钥；
5. 上传公钥和 CSR；
6. 获取节点证书；
7. 获取 Transport 地址；
8. 下载 Agent；
9. 验证 Agent 发布签名；
10. 写入 systemd unit；
11. 启动 Agent；
12. Agent 建立 mTLS 控制连接；
13. 上报初始心跳；
14. 节点进入 `online_unlinked`。

Join 完成后不得创建任何 WireGuard Peer。

---

# 8. 物理链路

## 8.1 数据模型

```text
PhysicalLink
  id
  name
  initiator_node_id
  listener_node_id
  endpoint_host
  endpoint_port
  persistent_keepalive
  mtu
  state
  last_handshake
  created_at
  deleted_at
```

## 8.2 创建 UI

用户步骤：

1. 在拓扑图中选择两个节点；
2. 点击“创建物理链路”；
3. 选择发起方；
4. 选择监听方；
5. 填写监听地址；
6. 填写外部 UDP 端口；
7. 设置 Keepalive；
8. 设置 MTU；
9. 确认方向冻结说明；
10. 点击创建。

UI 必须显示：

> 此链路将永久保存为“发起方主动连接监听方”。系统不会因为后续公网、NAT 或可达性变化自动交换方向。

## 8.3 多入口示例

```mermaid
graph LR
    SH[上海]
    IX[IX]
    JP[日本]

    SH -->|10.88.0.1:14304| IX
    JP -->|203.0.113.20:51821| IX
```

IX 本地：

```text
wgmesh0 ListenPort = 51820
```

外部：

```text
10.88.0.1:14304 -> IX:51820
203.0.113.20:51821 -> IX:51820
```

## 8.4 端口约束

一个 WireGuard 接口只有一个本地 ListenPort。

因此 v1 要求：

- 一个节点只有一个 local_wg_port；
- 每条链路可填写不同 external endpoint port；
- 多个外部端口必须通过 DNAT、REDIRECT 或上游映射汇聚到 local_wg_port；
- 控制器不得误认为 external_port 等于 local_wg_port；
- UI 必须分开显示两者。

## 8.5 创建顺序

```mermaid
sequenceDiagram
    participant U as 用户
    participant C as 控制器
    participant L as Listener
    participant I as Initiator

    U->>C: 创建链路
    C->>C: 校验重复、方向、端口
    C->>L: PREPARE listener peer
    L-->>C: PREPARED
    C->>I: PREPARE initiator peer + endpoint
    I-->>C: PREPARED
    C->>L: ACTIVATE
    C->>I: ACTIVATE
    I->>L: WireGuard handshake
    I-->>C: handshake report
    L-->>C: handshake report
    C->>C: ready_unused
```

## 8.6 物理链路状态

```text
draft
preparing_listener
preparing_initiator
handshaking
ready_unused
in_use
degraded
down
updating
deleting
deleted
failed
```

## 8.7 Endpoint 修改

允许修改：

- endpoint_host；
- endpoint_port；
- Keepalive；
- MTU。

不允许修改：

- initiator；
- listener。

修改流程：

1. 保留旧 Endpoint；
2. initiator 预加载新 Endpoint；
3. 发起握手；
4. listener 观察到同一公钥的新认证来源；
5. 双方上报成功；
6. 提交新 Endpoint；
7. 失败则恢复旧 Endpoint。

---

# 9. 逻辑网络

## 9.1 数据模型

```text
LogicalNetwork
  id
  name
  cidr
  display_color
  description
  state
  revision
  created_at
```

成员：

```text
LogicalNetworkMember
  network_id
  node_id
  overlay_ip
```

边：

```text
LogicalNetworkEdge
  network_id
  physical_link_id
```

## 9.2 创建流程

1. 输入名称；
2. 输入 CIDR；
3. 选择颜色；
4. 在物理拓扑中选择黄色链路；
5. UI 实时验证连通性；
6. UI 实时验证环；
7. UI 显示地址预览；
8. UI 显示路径预览；
9. 点击“开启互联”；
10. 控制器编译配置；
11. PREPARE；
12. ACTIVATE；
13. VERIFY；
14. COMMIT；
15. 网络进入 active。

## 9.3 树验证

必须同时满足：

```text
节点数 >= 2
边数 = 节点数 - 1
图连通
无环
```

推荐使用 Union-Find 和 DFS 双重测试。

## 9.4 图形编辑行为

用户点击一条边时：

- 若加入后仍为森林，允许选中；
- 若形成环，立即拒绝；
- 高亮环路径；
- 显示 `ERR_NETWORK_CYCLE`；
- 不允许先保存环再等后端拒绝。

---

# 10. 自动多跳编译

## 10.1 基本算法

对每张逻辑网络、每个节点 N、每个邻居 P：

1. 临时移除 N-P；
2. 求 P 所在连通分量；
3. 该分量中所有成员的逻辑 `/32`，全部加入 N 的 P Peer `AllowedIPs`；
4. 为每个目标 `/32` 生成精确路由；
5. preferred source 使用 N 在该网络中的地址。

## 10.2 示例

拓扑：

```mermaid
graph LR
    A[A 10.200.0.1]
    B[B 10.200.0.2]
    C[C 10.200.0.3]
    D[D 10.200.0.4]
    E[E 10.200.0.5]

    A --- C
    B --- C
    C --- D
    C --- E
```

A 的 C Peer：

```text
AllowedIPs:
10.200.0.2/32
10.200.0.3/32
10.200.0.4/32
10.200.0.5/32
```

C 的 A Peer：

```text
AllowedIPs:
10.200.0.1/32
```

C 的 D Peer：

```text
AllowedIPs:
10.200.0.4/32
```

D 的 C Peer：

```text
AllowedIPs:
10.200.0.1/32
10.200.0.2/32
10.200.0.3/32
10.200.0.5/32
```

## 10.3 入站校验原因

WireGuard `AllowedIPs` 同时用于：

- 出站选择 Peer；
- 入站验证源地址。

因此多跳包从 A 经 C 到 D 时，D 的 C Peer 必须允许源 `10.200.0.1/32`。

编译器不得只生成“目标路由”，必须同时覆盖“通过该邻居可能出现的合法源地址”。

## 10.4 路径模拟

```go
type Hop struct {
    NodeID      string
    NextNodeID  string
    LinkID      string
}

type FlowTrace struct {
    Source      string
    Destination string
    Hops        []Hop
    Delivered   bool
    Loop        bool
    DropReason  string
}
```

对所有有序成员对执行模拟。

拒绝条件：

- 无路径；
- 节点重复；
- 下一跳不是物理邻居；
- 链路不 active；
- 目标地址不在下一跳 Peer AllowedIPs；
- 入站源地址不在下一跳接收 Peer AllowedIPs；
- 防火墙会拒绝；
- 最大跳数超过成员数。

---

# 11. 多张网络

物理图：

```mermaid
graph LR
    SH[上海]
    IX[IX]
    JP[日本]
    US[美国]
    HK[香港]

    SH --- IX
    IX --- JP
    JP --- US
    IX --- HK
```

逻辑网络：

```text
CN-JP:
CIDR 10.200.0.0/24
上海 - IX - 日本

PROD:
CIDR 10.201.0.0/24
IX - 日本 - 美国

MGMT:
CIDR 10.202.0.0/24
IX - 香港
```

同一节点可拥有：

```text
IX:
Transport 100.127.0.2
CN-JP    10.200.0.2
PROD     10.201.0.1
MGMT     10.202.0.1
```

同一物理链路可同时携带多张网络。

---

# 12. 网络隔离

不同逻辑网络默认隔离。

允许：

```text
src ∈ CN-JP members
dst ∈ CN-JP members
```

拒绝：

```text
src ∈ CN-JP members
dst ∈ PROD members
```

nftables 逻辑：

```nft
table inet wiremesh {
    set net_cn_jp_members {
        type ipv4_addr
        elements = { 10.200.0.1, 10.200.0.2, 10.200.0.3 }
    }

    set net_prod_members {
        type ipv4_addr
        elements = { 10.201.0.1, 10.201.0.2, 10.201.0.3 }
    }

    chain forward {
        type filter hook forward priority filter;
        policy drop;

        ip saddr @net_cn_jp_members ip daddr @net_cn_jp_members accept
        ip saddr @net_prod_members ip daddr @net_prod_members accept
    }
}
```

必须同时限制本机 OUTPUT，防止错误源地址跨网络发送。

---

# 13. 新成员加入

v1 只支持叶子扩展。

已有：

```text
上海 - IX - 日本
```

新增：

```text
日本 - 美国
```

加入逻辑网络时：

- 美国不能已是成员；
- 日本必须是成员；
- 只允许新增一个节点和一条边；
- 新增边不能形成环；
- 控制器为美国分配地址；
- 重新编译全网成员。

## 13.1 删除

v1 只允许删除叶节点。

若删除中转节点，返回：

```text
ERR_NODE_IS_TRANSIT
```

用户必须先删除其下游叶节点，或新建另一张网络。

---

# 14. DesiredConfig

```json
{
  "schema_version": 1,
  "node_id": "node-shanghai",
  "config_version": 42,
  "wireguard": {
    "interface_name": "wgmesh0",
    "listen_port": 51820,
    "mtu": 1380,
    "addresses": [
      "100.127.0.1/32",
      "10.200.0.1/32"
    ],
    "peers": [
      {
        "node_id": "node-ix",
        "public_key": "...",
        "endpoint": "10.88.0.1:14304",
        "persistent_keepalive": 25,
        "allowed_ips": [
          "100.127.0.2/32",
          "10.200.0.2/32",
          "10.200.0.3/32"
        ]
      }
    ]
  },
  "routes": [
    {
      "destination": "10.200.0.2/32",
      "device": "wgmesh0",
      "preferred_source": "10.200.0.1"
    }
  ],
  "firewall": {
    "member_sets": {},
    "forward_rules": []
  },
  "controller": {
    "endpoints": [
      {
        "url": "https://control.example.com:443",
        "priority": 10,
        "state": "active_primary"
      }
    ]
  },
  "config_hash": "sha256:..."
}
```

---

# 15. 配置事务

状态：

```text
planning
preparing
prepared
activating
verifying
commit_decided
finalizing
succeeded
rolling_back
rolled_back
failed
```

## 15.1 PREPARE

Agent：

- 验证签名；
- 验证哈希；
- 写不可变配置版本；
- 创建新 Peer；
- 保留旧 Peer；
- 添加新地址；
- 保留旧地址；
- 生成新 nftables set；
- 不切换 active jump；
- 准备临时路由表；
- 返回 PREPARED。

## 15.2 ACTIVATE

控制器按预先验证的顺序切换。

新增叶节点时优先：

```text
新叶节点
-> 直接父节点
-> 其他成员
```

所有 Mixed-State 前缀都必须在控制器中模拟。

## 15.3 COMMIT

全体运行新配置后：

- 数据库写 commit_decided；
- 新 Snapshot 成为正式状态；
- Agent 固化 active.ref；
- 清理旧资源；
- Operation 成功。

## 15.4 ROLLBACK

commit_decided 前失败：

- 停止后续激活；
- 查询实际 phase；
- 已激活节点逆序恢复；
- 已准备节点清理 prepared；
- 全部恢复后 rolled_back。

commit_decided 后禁止业务回滚。

---

# 16. Agent 实现

## 16.1 本地目录

```text
/var/lib/wiremesh/
├── identity.json
├── keys/
│   ├── wg.key
│   ├── agent.key
│   └── agent.crt
├── config/
│   ├── versions/
│   ├── active.ref
│   └── transaction.json
├── cache/
│   └── assets/
├── state/
│   └── commands.db
└── logs/
```

## 16.2 技术建议

- `wgctrl-go` 管理 Peer；
- `vishvananda/netlink` 管理接口、地址和路由；
- nftables 原子 batch 管理防火墙；
- 禁止通过 `wg-quick down/up` 更新；
- 配置文件使用同目录临时文件 + fsync + rename + fsync parent；
- Agent 必须有进程锁；
- 启动时恢复未完成事务。

## 16.3 Linux 设置

```text
net.ipv4.ip_forward=1
net.ipv4.conf.wgmesh0.rp_filter=0
```

系统不得无边界开放所有转发，必须依赖 nftables 限制逻辑网络成员地址。

---

# 17. 控制器 Endpoint 修改

控制器可配置多个地址：

```text
candidate
active_primary
active_fallback
retiring
retired
failed
```

## 17.1 面板

```text
系统设置
-> 控制器访问地址
-> 添加域名或 IP
```

输入：

- HTTPS host；
- 端口；
- 优先级；
- TLS 证书方式；
- 备注。

## 17.2 切换流程

```mermaid
sequenceDiagram
    participant U as 用户
    participant C as 控制器
    participant A as Agent

    U->>C: 添加 candidate
    C->>C: TLS/监听检查
    C->>A: 下发新旧 Endpoint
    A->>C: 使用新 Endpoint 探测
    A-->>C: PROBE_OK
    U->>C: 提升为 Primary
    C->>A: 新 Primary + 旧 Fallback
    A-->>C: SWITCHED
    U->>C: 旧地址 Retiring
    C->>C: 宽限期后 Retired
```

禁止直接替换唯一地址。

Agent：

1. 优先 primary；
2. 失败尝试 fallback；
3. 每次重连重新解析 DNS；
4. 验证 Network ID；
5. 验证 Controller URI SAN；
6. 保留最近成功地址；
7. 只有收到明确退休命令才删除旧地址。

---

# 18. Web 可视化

## 18.1 节点颜色

- 绿色：在线；
- 灰色：离线；
- 红色：错误；
- 蓝色边框：更新中；
- 橙色徽章：配置不一致。

## 18.2 物理链路颜色

- 灰色虚线：草稿；
- 黄色闪烁：握手中；
- 黄色实线：已连接，未组网；
- 黄色底线 + 网络徽章：正在被逻辑网络使用；
- 橙色：退化；
- 红色：断开；
- 蓝色虚线：Endpoint 更新中。

## 18.3 逻辑网络颜色

每张网络有独立颜色。

同一物理链路被多张网络使用时：

- 保留黄色物理状态线；
- 在线旁显示多个彩色网络徽章；
- 不用单一网络颜色覆盖物理健康状态。

## 18.4 主拓扑页

```text
┌──────────────────────────────────────────────────────┐
│ WireMesh   在线 6   链路 7   网络 3   告警 1        │
├──────────────────────────────────────────────────────┤
│ [添加节点] [创建链路] [创建互联网络] [筛选]         │
├──────────────────────────────────────────────────────┤
│                                                      │
│ 上海 ● ─────黄色───── ● IX ● ─────黄色───── ● 日本   │
│                           │                          │
│                         黄色                         │
│                           │                          │
│                         ● 香港                       │
│                                                      │
└──────────────────────────────────────────────────────┘
```

## 18.5 路径预览

选择源和目标后显示：

```text
上海 10.200.0.1
-> IX 10.200.0.2
-> 日本 10.200.0.3
-> 美国 10.200.0.4
```

每跳显示：

- Link ID；
- 发起方；
- 监听方；
- configured endpoint；
- observed endpoint；
- handshake age；
- MTU；
- 当前 RX/TX；
- 逻辑网络；
- 下一跳规则；
- 当前健康状态。

## 18.6 操作中心

显示：

```text
向 CN-JP 添加美国
✓ 编译
✓ 美国 PREPARE
✓ 日本 PREPARE
✓ IX PREPARE
✓ 上海 PREPARE
✓ 美国 ACTIVATE
→ 日本 ACTIVATE
○ IX ACTIVATE
○ 上海 ACTIVATE
```

---

# 19. 数据库基线

```sql
CREATE TABLE nodes (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    transport_ip TEXT NOT NULL UNIQUE,
    wg_public_key TEXT NOT NULL UNIQUE,
    wg_listen_port INTEGER NOT NULL CHECK(wg_listen_port BETWEEN 1 AND 65535),
    state TEXT NOT NULL,
    desired_config_version INTEGER NOT NULL DEFAULT 0,
    applied_config_version INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    deleted_at TEXT
);

CREATE TABLE physical_links (
    id TEXT PRIMARY KEY,
    name TEXT,
    initiator_node_id TEXT NOT NULL REFERENCES nodes(id),
    listener_node_id TEXT NOT NULL REFERENCES nodes(id),
    endpoint_host TEXT NOT NULL,
    endpoint_port INTEGER NOT NULL CHECK(endpoint_port BETWEEN 1 AND 65535),
    persistent_keepalive INTEGER NOT NULL DEFAULT 25,
    mtu INTEGER,
    state TEXT NOT NULL,
    created_at TEXT NOT NULL,
    deleted_at TEXT,
    CHECK(initiator_node_id <> listener_node_id)
);

CREATE TABLE logical_networks (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    cidr TEXT NOT NULL UNIQUE,
    display_color TEXT NOT NULL,
    state TEXT NOT NULL,
    revision INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    deleted_at TEXT
);

CREATE TABLE logical_network_members (
    logical_network_id TEXT NOT NULL REFERENCES logical_networks(id),
    node_id TEXT NOT NULL REFERENCES nodes(id),
    overlay_ip TEXT NOT NULL,
    joined_at TEXT NOT NULL,
    removed_at TEXT,
    PRIMARY KEY(logical_network_id, node_id)
);

CREATE TABLE logical_network_edges (
    logical_network_id TEXT NOT NULL REFERENCES logical_networks(id),
    physical_link_id TEXT NOT NULL REFERENCES physical_links(id),
    added_at TEXT NOT NULL,
    removed_at TEXT,
    PRIMARY KEY(logical_network_id, physical_link_id)
);

CREATE TABLE node_configs (
    node_id TEXT NOT NULL REFERENCES nodes(id),
    version INTEGER NOT NULL,
    config_json TEXT NOT NULL,
    config_hash TEXT NOT NULL,
    state TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY(node_id, version)
);

CREATE TABLE controller_endpoints (
    id TEXT PRIMARY KEY,
    scheme TEXT NOT NULL,
    host TEXT NOT NULL,
    port INTEGER NOT NULL,
    priority INTEGER NOT NULL,
    state TEXT NOT NULL,
    created_at TEXT NOT NULL,
    validated_at TEXT
);

CREATE TABLE operations (
    id TEXT PRIMARY KEY,
    type TEXT NOT NULL,
    state TEXT NOT NULL,
    request_json TEXT NOT NULL,
    result_json TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE operation_participants (
    operation_id TEXT NOT NULL REFERENCES operations(id),
    node_id TEXT NOT NULL REFERENCES nodes(id),
    phase TEXT NOT NULL,
    error_code TEXT,
    updated_at TEXT NOT NULL,
    PRIMARY KEY(operation_id, node_id)
);

CREATE TABLE audit_events (
    id TEXT PRIMARY KEY,
    actor TEXT NOT NULL,
    action TEXT NOT NULL,
    target_type TEXT NOT NULL,
    target_id TEXT,
    payload_json TEXT NOT NULL,
    created_at TEXT NOT NULL
);
```

必须增加：

- live node pair 唯一索引；
- live overlay IP 唯一索引；
- open operation participant 唯一约束；
- 所有连接启用 foreign_keys；
- WAL；
- FULL synchronous；
- busy_timeout；
- migration version。

---

# 20. REST API

## 节点

```text
POST   /api/v1/join-tokens
GET    /api/v1/nodes
GET    /api/v1/nodes/{id}
PATCH  /api/v1/nodes/{id}
DELETE /api/v1/nodes/{id}
```

## 物理链路

```text
POST   /api/v1/physical-links
GET    /api/v1/physical-links
GET    /api/v1/physical-links/{id}
PATCH  /api/v1/physical-links/{id}/endpoint
DELETE /api/v1/physical-links/{id}
```

创建：

```json
{
  "name": "Shanghai-to-IX",
  "initiator_node_id": "node-shanghai",
  "listener_node_id": "node-ix",
  "endpoint_host": "10.88.0.1",
  "endpoint_port": 14304,
  "persistent_keepalive": 25,
  "mtu": 1380
}
```

## 逻辑网络

```text
POST   /api/v1/logical-networks
GET    /api/v1/logical-networks
GET    /api/v1/logical-networks/{id}
POST   /api/v1/logical-networks/{id}/activate
POST   /api/v1/logical-networks/{id}/add-leaf
POST   /api/v1/logical-networks/{id}/remove-leaf
POST   /api/v1/logical-networks/{id}/simulate
DELETE /api/v1/logical-networks/{id}
```

## 控制器地址

```text
GET    /api/v1/controller-endpoints
POST   /api/v1/controller-endpoints
POST   /api/v1/controller-endpoints/{id}/validate
POST   /api/v1/controller-endpoints/{id}/promote
POST   /api/v1/controller-endpoints/{id}/retire
```

---

# 21. 错误码

```text
ERR_NODE_OFFLINE
ERR_NODE_NOT_FOUND
ERR_DUPLICATE_LINK
ERR_LINK_IN_USE
ERR_LINK_NOT_READY
ERR_INVALID_ENDPOINT
ERR_INVALID_PORT
ERR_ROLE_IMMUTABLE
ERR_NETWORK_CIDR_OVERLAP
ERR_NETWORK_NOT_CONNECTED
ERR_NETWORK_CYCLE
ERR_NETWORK_TOO_SMALL
ERR_ADDRESS_POOL_EXHAUSTED
ERR_NODE_ALREADY_MEMBER
ERR_ADD_LEAF_ONLY
ERR_REMOVE_LEAF_ONLY
ERR_NODE_IS_TRANSIT
ERR_CONFIG_CONFLICT
ERR_PREPARE_FAILED
ERR_ACTIVATE_FAILED
ERR_ROLLBACK_INCOMPLETE
ERR_CONTROLLER_ENDPOINT_UNREACHABLE
ERR_CONTROLLER_ENDPOINT_NOT_ACKED
```

API 错误必须返回：

```json
{
  "code": "ERR_NETWORK_CYCLE",
  "message": "所选链路会形成环",
  "developer_message": "Selected edges do not form a tree",
  "operation_id": "...",
  "details": {
    "cycle": ["node-a", "node-b", "node-c", "node-a"]
  }
}
```

---

# 22. 安全边界

- 管理员密码 Argon2id；
- 可选 TOTP；
- Secure/HttpOnly/SameSite Cookie；
- CSRF；
- 登录限速；
- mTLS Agent 身份；
- 配置 Ed25519 签名；
- Join Token 一次性；
- Token 默认 15 分钟；
- 数据库只存 Token 哈希；
- WireGuard 私钥永不上传；
- 敏感日志脱敏；
- 所有变更审计。

标准 WireGuard 多跳不提供恶意中转节点下的端到端源身份保证。

系统必须明确：

> v1 假设所有节点都由同一管理员控制并视为可信基础设施。

---

# 23. 可观测性

## 节点

- 在线状态；
- Agent 版本；
- Desired/Applied Config；
- 当前控制器 Endpoint；
- Transport 地址；
- 逻辑地址；
- IP forwarding；
- 磁盘空间；
- 最近错误。

## 链路

- configured endpoint；
- observed endpoint；
- initiator；
- listener；
- last handshake；
- RX/TX；
- MTU；
- 引用网络；
- 状态；
- 错误。

observed endpoint 只能用于诊断。

## 网络

- 成员数；
- 边数；
- 是否为树；
- 地址使用率；
- Revision；
- 配置一致率；
- 平均跳数；
- 最大跳数；
- 不可达成员对；
- 当前操作。

---

# 24. 测试基线

## 24.1 单元测试

- CIDR 重叠；
- 地址分配；
- 树验证；
- 环检测；
- 连通检测；
- 唯一路径；
- AllowedIPs 编译；
- 入站源集合；
- 多网络隔离；
- Endpoint 归属；
- 角色不可变；
- 配置哈希；
- diff；
- Activation Order；
- 回滚顺序。

## 24.2 集成测试

1. 两节点直连；
2. NAT 侧主动连公网侧；
3. 同一 listener 不同链路不同 Endpoint；
4. 外部不同端口映射到同一 ListenPort；
5. 三节点链式多跳；
6. 五节点树；
7. 多逻辑网络；
8. 同一物理边被多网络复用；
9. 加入叶节点；
10. 删除叶节点；
11. 拒绝删除中转节点；
12. 拒绝形成环；
13. PREPARE 失败；
14. ACTIVATE 中断；
15. Agent 崩溃恢复；
16. 控制器重启；
17. 控制器 Endpoint 安全迁移；
18. 新地址不可达时保留旧地址；
19. observed endpoint 不覆盖 configured endpoint；
20. 节点离线后恢复并同步配置。

## 24.3 端到端验收

```text
上海 -> IX -> 日本 -> 美国
```

要求：

- 上海能 Ping 美国逻辑 IP；
- tcpdump 证明流量经过 IX 和日本；
- 上海没有美国直接 Peer；
- 删除日本-美国逻辑边后上海不能再访问美国；
- 物理链路仍保持黄色 ready_unused；
- 网络 A 和网络 B 不能跨网访问；
- 改控制器域名时 Agent 不失联。

---

# 25. AI 编码任务拆分

## T00：仓库与工具链

- Go workspace；
- lint；
- test；
- migration；
- CI；
- release manifest。

## T01：领域模型

- Node；
- PhysicalLink；
- LogicalNetwork；
- Member；
- Edge；
- ControllerEndpoint；
- Operation；
- 状态机；
- 错误码。

## T02：数据库

- migration；
- repository；
- transaction；
- constraints；
- tombstone；
- audit。

## T03：控制器身份和 Join

- CA；
- mTLS；
- Join Token；
- Bootstrap；
- Asset Server；
- Agent 注册。

## T04：Agent 基础

- systemd；
- identity；
- heartbeat；
- config store；
- recovery；
- update。

## T05：WireGuard Manager

- wgctrl；
- interface；
- Peer；
- Endpoint；
- Keepalive；
- metrics。

## T06：Netlink Manager

- `/32` 地址；
- 精确路由；
- preferred source；
- sysctl；
- rp_filter。

## T07：Firewall Manager

- nftables sets；
- 网络隔离；
- forwarding；
- 原子切换；
- rollback。

## T08：物理链路

- API；
- UI；
- listener-first prepare；
- initiator activate；
- handshake verify；
- endpoint update；
- delete。

## T09：逻辑网络编辑器

- 图选择；
- 树验证；
- 环高亮；
- CIDR；
- 地址预览；
- 名称和颜色。

## T10：路由编译器

- component split；
- AllowedIPs；
- routes；
- source validation；
- all-pairs simulate；
- golden tests。

## T11：配置事务

- PREPARE；
- ACTIVATE；
- COMMIT；
- ROLLBACK；
- recovery；
- operation visualization。

## T12：多网络

- 多地址；
- 多网络复用边；
- 防火墙隔离；
- 路径预览。

## T13：控制器 Endpoint 迁移

- candidate；
- probe；
- promote；
- fallback；
- retire。

## T14：可观测性

- metrics；
- status；
- alerts；
- logs；
- audit；
- operation center。

## T15：发布与更新

- signed manifest；
- slots；
- rollback；
- architecture assets；
- controller-hosted distribution。

---

# 26. AI 禁止自行发挥

AI 编程时禁止：

- 把 Endpoint 移到 Node 表；
- 自动交换 initiator/listener；
- 自动创建 Peer；
- 自动把新链路加入网络；
- 自动允许环；
- 使用整段 `/24` 代替编译后的 `/32`；
- 省略入站源 AllowedIPs；
- 用 `wg-quick down/up` 做更新；
- 删除旧配置后再测试新配置；
- 将 observed endpoint 写回 configured endpoint；
- 允许 CIDR 重叠；
- 允许跨网络默认转发；
- 让 Agent 自己跑最短路径；
- 让 Agent 自己选择替代 Endpoint；
- 把控制器数据流和 WireGuard 数据流混在一起；
- 在新控制器 Endpoint 未确认前关闭旧 Endpoint；
- 把 WireGuard 私钥上传控制器；
- 在日志中输出 Token 或私钥；
- 用未持久化的内存状态作为事实源。

遇到未定义行为必须返回：

```text
ERR_NOT_IMPLEMENTED
```

或先补充 ADR 和设计文档。

---

# 27. Definition of Done

系统只有同时满足以下条件才算 v1 完成：

- 控制器可一键安装；
- 节点可从控制器一键安装；
- 节点加入后无默认 Peer；
- Web 可创建有方向的物理链路；
- 同一 listener 可针对不同 initiator 使用不同 Endpoint；
- 外部端口可配置；
- 链路方向不会自动变化；
- 物理链路黄色可视化；
- 可创建命名逻辑网络；
- 网络选择器拒绝环；
- 网络地址自动分配；
- 三跳以上可互 Ping；
- 所有成员对路径模拟通过；
- 多网络可共存；
- 多网络默认隔离；
- 新叶节点可安全加入；
- 叶节点可安全删除；
- 中转节点删除被拒绝；
- 配置失败可回滚；
- Agent 崩溃可恢复；
- 控制器重启不丢状态；
- 控制器域名/IP 可安全修改；
- 操作过程可视化；
- 链路、节点、网络、配置和审计可查询；
- 所有关键行为有自动测试；
- 文档与实现一致。
