# Otto

Otto 是一个开源个人 Agent 项目（Apache-2.0）。首个应用场景是仓库问答与问题排查，重点关注答案准确性、引用可核验性和本地运行开销。插件、记忆、个人事务和群聊能力将按版本逐步加入。

当前处于**设计阶段**，尚未开始编码。设计文档见 [docs/README.md](./docs/README.md)。

## 快速索引

| 文档 | 内容 |
|---|---|
| [agent-purpose.md](./docs/agent-purpose.md) | 目的、原则、边界、分期 |
| [agent-capability.md](./docs/agent-capability.md) | Agent 能力的发现、选择、调用与评测 |
| [agent-runtime.md](./docs/agent-runtime.md) | Run 状态机、事务、gateway、artifact 与数据生命周期 |
| [agent-retrieval.md](./docs/agent-retrieval.md) | 内置 repo Tool、无索引降级与后台索引 |
| [agent-repo.md](./docs/agent-repo.md) | 仓库 operation、Evidence、Rule 与 owner 路由 |
| [agent-evaluation.md](./docs/agent-evaluation.md) | case、抗泄漏、指标、消融与发布门 |
| [agent-scenarios.md](./docs/agent-scenarios.md) | 场景与架构契约 |
| [agent-architecture.md](./docs/agent-architecture.md) | 架构、形态、目录、插件分类 |
| [agent-spi.md](./docs/agent-spi.md) | SPI、schema、记忆、启用集 |
| [agent-security.md](./docs/agent-security.md) | 威胁模型与审批 |
| [agent-roadmap.md](./docs/agent-roadmap.md) | V0–V4 的范围与完成条件 |
| [agent-v0.md](./docs/agent-v0.md) | V0 范围与验收 |
| [agent-references.md](./docs/agent-references.md) | 借鉴决策 |

## 本地运行（V0 开发中）

默认使用本地 stub 模型，不产生云外发。云模型需显式设置 `OTTO_MODEL_KEY`（外部授权，默认关闭）：

```bash
export OTTO_DATA_DIR=./data
export OTTO_REPO_ROOT=/path/to/repo
go run ./cmd/agentd                       # loopback gateway，token 写入 data/gateway.token
go run ./cmd/otto new                     # 创建 Session
go run ./cmd/otto ask <session_id> <问题>  # 走同一 /v1 API
go run ./cmd/otto messages <session_id>
go run ./cmd/otto run <run_id>
go test ./...                             # 契约测试（不依赖云模型）
```

`data/` 不提交。首次进入 `ready_degraded` 即可检索；FTS 在后台增量构建，不阻塞首轮回答。

司内网关若与 Go `crypto/tls` 不兼容，可设 `OTTO_MODEL_USE_CURL=1` 用系统 curl 作传输层（egress 白名单与 SSE 解析不变）。流式对话用 `go run ./cmd/otto ask --stream <session_id> <问题>`。

评测与性能基线：

```bash
go run ./cmd/otto-eval --repo <repo> --model stub --runs 3 --out eval/results
go run ./cmd/otto-eval --repo <repo> --model hy4 --runs 3 --out eval/results   # 需 OTTO_MODEL_KEY
go run ./cmd/otto-bench --repo <repo> --samples 10 --with-index --out eval/results/bench.json
```

## 许可证

Apache-2.0，见 [LICENSE](./LICENSE)。
