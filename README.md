# WireMesh

集中式 WireGuard 多节点编排系统（树形逻辑网络 + 手工物理链路 + 控制器编译路由）。

**唯一设计依据：** [WireMesh-树形多跳WireGuard控制器-v1.0-实现基线.md](WireMesh-树形多跳WireGuard控制器-v1.0-实现基线.md)

旧版 Anylink 实现已归档，见 [LEGACY.md](LEGACY.md)（tag `anylink-legacy-end`）。

## 仓库布局（T00）

```text
cmd/
  wiremesh-control/   控制器
  wiremesh-agent/     节点 Agent
  wiremesh-bootstrap/ 节点安装 Bootstrap
internal/
  buildinfo/          版本与构建信息
  apperror/           文档 §21 错误码
  domain/             T01 领域模型、状态机、树验证
migrations/           SQL 迁移（T02 起使用）
release/              发布 manifest（T15）
spec/                 基线文档与契约测试
```

## 开发

```bash
go test ./...
make build
make migrate   # 占位；T02 接入真实 migration runner
```

## 里程碑

当前：**T01** 领域模型（`internal/domain`）。下一步：**T02** 数据库。
