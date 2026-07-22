# WireMesh

集中式 WireGuard 多节点编排系统：控制器负责节点注册、物理链路、树形逻辑网络、路由编译、事务下发和 Web 管理；业务流量不经过控制器。

## 组件

- `wiremesh-control`：HTTPS/mTLS API、Web UI、SQLite、配置编译和事务编排。
- `wiremesh-bootstrap`：一次性节点加入程序，校验控制器和发布资产后注册节点。
- `wiremesh-agent`：节点常驻服务，负责心跳、WireGuard、路由和防火墙状态。

## 安装控制器

控制器安装需要 Linux、systemd、root 权限，以及 amd64 或 arm64 架构。安装器会下载控制器和两种架构的节点资产、校验 `SHA256SUMS`、创建独立系统用户、启动服务并执行 HTTPS 健康检查。

```bash
curl -fsSL https://github.com/FengYuchen1314/anylink/releases/latest/download/install-control.sh | sudo bash
```

安装向导会依次完成：

1. 探测本机地址，并要求确认 Agent 实际可达的公网 HTTPS URL；
2. 安全读取并二次确认管理员密码；
3. 询问是否启用仅供 nginx/Caddy/Lucky 使用的 loopback HTTP UI 上游；
4. 显示最终配置，确认后才下载、校验、安装并启动服务。

公网 URL 必须使用服务器真实 IP 或 DNS 名称，并且必须直连 WireMesh 原生 HTTPS/mTLS 监听端口。它不能是 nginx、Caddy、Lucky 或 CDN 终止 TLS 后的 UI 地址；否则节点会报告 `CA fingerprint mismatch`。安装器会拒绝 `control.example.com`、`203.0.113.10` 等文档示例地址，也会拒绝常见占位密码。已经是 root 用户时可以去掉 `sudo`。

无人值守安装必须显式传入真实地址，并从 Secret 文件或密钥系统读取密码：

```bash
WIREMESH_ADMIN_PASSWORD="$(< /run/secrets/wiremesh-admin-password)"
curl -fsSL https://github.com/FengYuchen1314/anylink/releases/latest/download/install-control.sh \
  | sudo env WIREMESH_PUBLIC_URL="${WIREMESH_PUBLIC_URL:?set the real public HTTPS URL}" \
      WIREMESH_ADMIN_PASSWORD="${WIREMESH_ADMIN_PASSWORD}" bash
unset WIREMESH_ADMIN_PASSWORD
```

主要环境变量：

| 变量 | 默认值 | 用途 |
|---|---|---|
| `WIREMESH_DATA_DIR` | `/var/lib/wiremesh-control` | 控制器数据目录 |
| `WIREMESH_LISTEN_PORT` | `8443` | 本机原生 HTTPS 端口 |
| `WIREMESH_LISTEN_ADDR` | `:8443` | 本机原生 HTTPS 监听地址 |
| `WIREMESH_PUBLIC_URL` | 交互探测并确认 | Agent 实际访问的公网 HTTPS 地址；无人值守安装必填 |
| `WIREMESH_PROXY_LISTEN` | 空 | 可选的本机 HTTP UI 反代入口，例如 `127.0.0.1:8080` |
| `WIREMESH_VERSION` | `latest` | GitHub Release 版本 |
| `WIREMESH_ADMIN_PASSWORD` | 交互读取 | 首次安装的管理员密码 |

`WIREMESH_LISTEN_ADDR` 是本机绑定地址，`WIREMESH_PUBLIC_URL` 是节点可达地址，二者不要混用。公开 URL 中的主机名/IP 会写入控制器证书；不能使用通配地址、localhost 或文档示例地址。

安装或升级后检查：

```bash
systemctl status wiremesh-control
curl --cacert /var/lib/wiremesh-control/identity/ca.crt.pem \
  https://localhost:8443/healthz
```

再次运行同版本或新版本安装器会保留 CA、数据库和节点身份，只更新二进制、节点发布资产与 systemd 单元；交互升级时可以选择保留或重设管理员密码。若旧版曾把文档示例地址写入控制器身份，新向导会要求改成真实地址后再继续。

## Web UI 与反向代理

默认 UI 与 Agent 共用向导中确认的原生 HTTPS 地址。证书由 WireMesh 网络 CA 签发，浏览器首次访问时需要显式信任该 CA。

如果希望由 nginx、Caddy 或 Lucky 使用公网证书提供 UI，在安装向导询问 HTTP UI 上游时选择 `yes`；默认监听 `127.0.0.1:8080`。无人值守安装可设置 `WIREMESH_PROXY_LISTEN=127.0.0.1:8080`。

反向代理把 UI 请求转发到 `http://127.0.0.1:8080`。该端口不会提供 Agent、Bootstrap 或发布资产接口；Agent 始终通过 `WIREMESH_PUBLIC_URL` 连接原生 HTTPS/mTLS 端口。不要使用旧的 `WIREMESH_DISABLE_TLS`：它会破坏 Agent mTLS，现已明确拒绝。

典型部署应明确分开两个入口：

- Web UI：`https://control.example.net`（公网 `443`，由 nginx/Caddy/Lucky 终止 TLS，再代理至 `127.0.0.1:8080`）；
- Agent：`https://control.example.net:8443`（公网 TCP `8443` 直接转发到 WireMesh `:8443`，不得终止或替换 TLS）。

## 添加节点

打开 Web UI，输入管理员密码，选择节点架构后点击“生成节点安装命令”。命令会：

1. 从控制器下载对应架构的 Bootstrap；
2. 校验 Bootstrap SHA-256；
3. 使用 Join Bundle 中的 CA 指纹校验控制器；
4. 注册节点并验证返回的节点证书；
5. 校验签名的 Agent 发布清单和 Agent 哈希；
6. 安装并立即启动 `wiremesh-agent.service`。

也可以通过 API 生成命令：

```bash
curl --cacert /var/lib/wiremesh-control/identity/ca.crt.pem \
  -H 'Authorization: Bearer YOUR_ADMIN_PASSWORD' \
  -X POST 'https://localhost:8443/api/v1/join-tokens?arch=linux-amd64'
```

`arch` 支持 `linux-amd64` 和 `linux-arm64`。Join Token 只有 15 分钟有效期且只能使用一次。

## 卸载

默认卸载会停止服务、移除 systemd 单元和运行时网络状态，但保留数据，以便重新安装恢复。

```bash
# 控制器
curl -fsSL https://github.com/FengYuchen1314/anylink/releases/latest/download/uninstall.sh \
  | sudo bash -s -- controller

# 节点 Agent
curl -fsSL https://github.com/FengYuchen1314/anylink/releases/latest/download/uninstall.sh \
  | sudo bash -s -- agent

# 两者
curl -fsSL https://github.com/FengYuchen1314/anylink/releases/latest/download/uninstall.sh \
  | sudo bash -s -- all
```

彻底删除数据需要显式 `--purge`，并会二次确认：

```bash
curl -fsSL https://github.com/FengYuchen1314/anylink/releases/latest/download/uninstall.sh \
  | sudo bash -s -- all --purge
```

自动化环境还必须显式增加 `--yes`。

## 开发

```bash
go test ./...
go test -race ./...
go vet ./...
make build GOOS=linux GOARCH=amd64
make build GOOS=linux GOARCH=arm64
```

仓库布局：

```text
cmd/                    三个可执行程序入口
internal/agent/         Agent 心跳、事务与配置应用
internal/bootstrap/     节点加入与 systemd 安装
internal/compiler/      拓扑和路由编译
internal/control/       控制器 CLI、初始化和安装
internal/controlserver/ HTTPS API 与 Web UI
internal/storage/       SQLite 与仓储
internal/wgmanager/     WireGuard 管理
internal/netlinkmgr/    地址、路由和 sysctl 管理
internal/firewallmgr/   nftables 隔离规则
release/                安装、卸载与发布文件
```

许可证：[MIT](LICENSE)
