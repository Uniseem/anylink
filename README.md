# WireMesh

集中式 WireGuard 多节点编排系统 — 树形逻辑网络、手工物理链路、控制器编译路由下发。

## 架构

```
┌──────────────────────┐
│  wiremesh-control    │  HTTPS API (mTLS) · SQLite · 路由编译 · 事务编排
├──────────────────────┤
│  wiremesh-agent      │  部署在每个节点 · 心跳 · 配置接收 · WireGuard 管理
├──────────────────────┤
│  wiremesh-bootstrap  │  节点一键安装 · 自动注册 · 加入引导
└──────────────────────┘
```

- Controller 通过 SPIFFE mTLS 认证节点，签发 Ed25519 签名配置
- 物理链路手工指定（initiator / listener），Agent 自动建立 WireGuard 隧道
- 逻辑网络基于树形拓扑验证，控制器编译全网路由表后下发
- 配置变更为两阶段事务（PREPARE → ACTIVATE → COMMIT），支持回滚

## 一键安装

### Controller

```bash
curl -fsSL https://raw.githubusercontent.com/FengYuchen1314/anylink/master/release/install-control.sh | \
  sudo WIREMESH_ADMIN_PASSWORD='your-password' bash
```

环境变量：

| 变量 | 默认值 | 说明 |
|---|---|---|
| `WIREMESH_DATA_DIR` | `/var/lib/wiremesh-control` | 数据目录 |
| `WIREMESH_LISTEN_HOST` | `hostname -f` | 监听地址 |
| `WIREMESH_LISTEN_PORT` | `8443` | HTTPS 端口 |
| `WIREMESH_ADMIN_PASSWORD` | *必填* | 管理员密码 |
| `WIREMESH_VERSION` | `latest` | 版本号 |

### Node Agent

在 Controller 上创建 join token：

```bash
curl -H "Authorization: Bearer your-password" \
  -X POST https://controller:8443/api/v1/join-tokens
```

在目标节点上执行返回的 `install_command`（bootstrap 二进制会下载 agent 并注册节点）。

## 卸载

```bash
# 卸载控制器
sudo bash release/uninstall.sh controller

# 卸载节点 agent
sudo bash release/uninstall.sh agent

# 全部卸载
sudo bash release/uninstall.sh all
```

数据目录默认保留，手动删除：`rm -rf /var/lib/wiremesh-control` 或 `/var/lib/wiremesh`

## 开发

```bash
go test ./...          # 运行所有测试
make build             # 交叉编译 linux/amd64
make lint              # golangci-lint 检查
```

## 仓库布局

```
cmd/
  wiremesh-control/   控制器入口
  wiremesh-agent/     节点 Agent 入口
  wiremesh-bootstrap/ 节点安装入口
internal/
  agent/              Agent 逻辑（心跳、配置交易、WG 应用）
  bootstrap/          节点安装引导
  compiler/           路由编译（WireGuard 配置生成）
  control/            CLI（init, install, publish, release, run）
  controlserver/      HTTPS API 服务端
  domain/             领域模型（节点、链路、网络、树、事务）
  firewallmgr/        防火墙管理（iptables/nftables）
  join/               Join 令牌包
  netlinkmgr/         Linux 网络接口管理
  operation/          事务排序与执行
  release/            发布 manifest 与签名
  security/           密码哈希、PKI/SPIFFE、Ed25519 签名
  storage/            SQLite 持久化与 migration
  wgmanager/          WireGuard 接口管理（wgctrl）
release/              安装脚本与 manifest
```

## 开源协议

MIT License — 详见 [LICENSE](LICENSE)
