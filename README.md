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

## 快速开始

### 1. 安装 Controller

```bash
# 设置管理员密码并安装
curl -fsSL https://raw.githubusercontent.com/FengYuchen1314/anylink/master/release/install-control.sh | \
  sudo WIREMESH_ADMIN_PASSWORD='your-secure-password' bash

# 可选：自定义端口和监听地址
curl -fsSL https://raw.githubusercontent.com/FengYuchen1314/anylink/master/release/install-control.sh | \
  sudo WIREMESH_ADMIN_PASSWORD='your-secure-password' \
  WIREMESH_LISTEN_HOST='0.0.0.0' \
  WIREMESH_LISTEN_PORT='8443' bash
```

环境变量：

| 变量 | 默认值 | 说明 |
|---|---|---|
| `WIREMESH_DATA_DIR` | `/var/lib/wiremesh-control` | 数据目录 |
| `WIREMESH_LISTEN_HOST` | `hostname -f` | 监听地址 |
| `WIREMESH_LISTEN_PORT` | `8443` | HTTPS 端口 |
| `WIREMESH_ADMIN_PASSWORD` | _必填_ | 管理员密码 |
| `WIREMESH_VERSION` | `latest` | 版本号 |

安装后自动启用 systemd，检查运行状态：

```bash
systemctl status wiremesh-control
curl -k https://localhost:8443/healthz
```

### 2. 创建 Join Token（添加节点）

```bash
# 获取 join token
TOKEN=$(curl -sk -H "Authorization: Bearer your-secure-password" \
  -X POST https://localhost:8443/api/v1/join-tokens | tee /dev/stderr | \
  python3 -c "import sys,json; print(json.load(sys.stdin)['install_command'])")

echo "$TOKEN"
```

如果控制器在其他机器上，把 `localhost` 换成控制器 IP。

### 3. 在节点上执行加入

在目标节点上运行上一步输出的 `install_command`（一行 curl | bash 命令），bootstrap 会自动下载 agent 二进制并注册节点。

### 4. 查看节点

```bash
curl -sk -H "Authorization: Bearer your-secure-password" \
  https://localhost:8443/api/v1/nodes
```

## 卸载

```bash
# 卸载控制器（保留数据目录）
sudo curl -fsSL https://raw.githubusercontent.com/FengYuchen1314/anylink/master/release/uninstall.sh | sudo bash -s controller

# 卸载节点 agent（保留数据目录）
sudo curl -fsSL https://raw.githubusercontent.com/FengYuchen1314/anylink/master/release/uninstall.sh | sudo bash -s agent

# 彻底清理数据目录
sudo rm -rf /var/lib/wiremesh-control
sudo rm -rf /var/lib/wiremesh
```

## 常见问题

### sudo: unable to resolve host

VPS 的 `/etc/hosts` 缺少主机名映射，不影响运行但会显示警告。消除方法：

```bash
echo "127.0.0.1 $(hostname)" | sudo tee -a /etc/hosts
```

### systemctl 未找到

如果系统没有 systemd（如 Docker 容器、WSL），`install-control.sh` 会跳过 systemd 服务安装。手动启动控制器：

```bash
sudo wiremesh-control run --data-dir /var/lib/wiremesh-control
```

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
