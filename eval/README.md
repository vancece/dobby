# Otto · V0 评测最小集

> 索引见 [docs/README.md](../docs/README.md)。本目录只放 case 与 probe，`results/` 本地生成不提交。

## 目录

| 路径 | 内容 |
|---|---|
| `cases/*.yaml` | 5 个 V0 smoke case，格式见 [评测文档](../docs/agent-evaluation.md) |
| `probes/v0-retrieval.json` | 15 条 identifier/path retrieval probe，`path` / `exact` / `fts` 三种模式 |
| `../tools/probe/main.go` | 测量工具：`tokenize` / `index` / `run`，基于 `modernc.org/sqlite` 的 FTS5 |

固定仓库：`genie` @ `5aebc3d10d7773d489de3ec0130992a29b22c60f`。
case 中的 `expected_claims` 已逐条与当前 commit 的文件内容核对，避免出成假题。

## 复现命令

```bash
go build -o /tmp/otto-probe ./tools/probe
/tmp/otto-probe tokenize 'ConversationEngine' '主对话历史恢复由谁负责'
/tmp/otto-probe index <repo-root> /tmp/otto-genie-index.db
/tmp/otto-probe run /tmp/otto-genie-index.db eval/probes/v0-retrieval.json
```

`index` 排除 `.git`、`node_modules`、`bazel-*`、`blogs`、`.changeset`、`.workbuddy`、`eval`、`tests` 等，
对应 [防评测泄漏](../docs/agent-evaluation.md) 与 [两层 ignore](../docs/agent-repo.md) 的要求。
`run` 输出机器可读 JSON：`mean_recall_at_10`、`mean_mrr`、`mean_noise_rate` 与逐条 hits，默认 `k=10`。

## 首次实测结论（2026-12-07）

在固定 commit 上索引约 4 万个文本文件后：

| 指标 | 实测 |
|---|---|
| mean Recall@10 | **0.667** |
| mean MRR | **0.485** |
| mean noiseRate | **0.593** |
| `path` / `exact` 模式 | 5/5 召回，Recall@10 = 1.00 |
| `fts` 模式 | 10 条中 5 条召回为 0 |

分词实测（`unicode61`）：`check-issue-quality-gate` → `check/issue/quality/gate`，`repo.search` → `repo/search`，
`ConversationEngine` → `conversationengine`（camelCase 不拆），
**`主对话历史恢复由谁负责` → 单个 token**（中文整句不分词）。
`trigram` 对照可切成 3 字滑窗，但会显著增加索引体积。

因此 V0 的检索结论是：

1. `path` / `exact` 可靠，作为 V0 引用与冒烟的主力；
2. `fts` 的 `unicode61` 对中文自然语言与 camelCase 标识符召回不可靠，必须补相关性下限、覆盖率折扣与重排，或改分词器；
3. 单纯 OR 拼接的 FTS 查询 noiseRate 高，不能作为 `repo.search` 的默认实现；
4. 中文整句查询在 V0 应走 `exact`/`path` 或明确拒答，不宣称语义检索能力。

这是 **测量工具的基线**，不是 `repo.search` 的最终实现结论；后续改动检索策略必须在同一 probe 集上回归。
