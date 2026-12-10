# Dobby · 仓库工具与检索索引

> Dobby 文档集 · 索引见 [README.md](./README.md)

本文定义 Agent 如何访问仓库，以及索引如何在不阻塞使用的前提下提高检索速度。`repo.search/read` 的参数、Evidence、Rule 和 owner route 契约见 [仓库 Provider 契约](./agent-repo.md)；本文只负责交互形态、就绪模型、后端选择和索引生命周期。

## 一、架构决定

仓库不是需要整体注入模型的 Knowledge。它是持续变化的外部状态，Agent 应通过结构化工具按需查询：

| 组成 | 定位 | 模型是否调用 |
|---|---|---|
| `repo.search` | V0 内置只读 Tool；查路径、标识符和文本 | 是 |
| `repo.read` | V0 内置只读 Tool；读取 live 文件并生成 Evidence | 是 |
| `repo.route` | V1 宿主编排；识别 owner、架构代际和权威入口 | 否，默认每个新 turn 固定执行 |
| Rule loader | 宿主上下文机制；按 scope 装配规则 | 否 |
| repo indexer | `repo.search` 的内部加速器 | 否 |
| 稳定仓库地图 | 可选 Knowledge；人工维护的 owner、术语和入口说明 | 间接使用 |

这里的 Tool 是 V0 随宿主提供的 `host:repo` 内置工具，不依赖 V2 的通用 Tool Registry、插件进程或动态安装能力。V2 将实现迁到 stdio provider 时，operation schema、权限和回放语义保持不变。

Knowledge 与 Tool 不是由“是否读取信息”区分，而是由交互方式区分。稳定资料适合由宿主检索并注入；仓库探索需要模型根据上一轮结果调整 query、path、glob 和读取范围，因此应建模为 Tool。

## 二、首要原则：可用性不等待索引

加载仓库只完成 root、ignore、安全策略和最小元数据检查。完成后立即进入 `ready_degraded`，允许调用 `repo.search/read`。FTS 或后续语义索引都不能成为 Session 创建、首轮回答或恢复历史的前置条件。

```text
load root
  → validate scope / ignore / protected paths
  → ready_degraded
      ├─ live path / exact scan
      └─ background metadata + FTS build
            → ready_indexed
```

仓库状态只有：

| 状态 | 允许行为 |
|---|---|
| `loading` | 只做 root 与策略校验，不接受 Run |
| `ready_degraded` | path / exact 实时搜索、live read；FTS 可返回 unavailable |
| `ready_indexed` | path / exact / FTS 均可用 |
| `draining` | 不接受新 Run，等待 generation lease 释放 |
| `failed` | root 或安全校验失败；不是“索引尚未完成” |

首次索引失败且没有 committed generation 时，仓库维持 `ready_degraded`。增量构建失败但旧 generation 仍可读时，仓库保持 `ready_indexed`，记录 `last_build_error`；path/exact 继续合并 dirty overlay，旧 FTS 结果标记 `stale=true`。索引 job 失败不能把 root 已通过校验的仓库标为 failed。

## 三、检索后端与降级链

V0 使用确定性的降级顺序：

```text
indexed exact/path
  → live bounded scan
  → indexed FTS（仅自然语言补充）
  → scoped listing + read
```

1. **Path**：优先使用轻量路径表；未建立时直接遍历目录，受 ignore、数量和 deadline 限制。
2. **Exact**：索引可用时查规范化辅助列；不可用时在限定 root/path/glob 内实时扫描。实现可以内嵌，不假设系统安装 `rg`。
3. **FTS**：只在 committed generation 可用时执行；未就绪返回 `coverage=unavailable` 和稳定 `coverage_reason`，宿主或模型改用 path/exact，而不是等待。
4. **Read**：始终读取 live 文件，不读取索引正文；索引只提供候选与 `indexed_hash`。

后续即使加入 trigram、symbol 或 semantic backend，也只能成为 `repo.search` 的候选生成器。最终引用仍必须经过 `repo.read` 和 live hash 核验。

## 四、部分索引不能伪装成空结果

一次 search 可以请求多个 mode，每个 mode 独立报告后端和覆盖率，不能用一个字段掩盖“path 完整但 FTS 未就绪”：

```json
{
  "requested_modes": ["path", "exact", "fts"],
  "overall_coverage": "partial",
  "results_by_mode": [
    {
      "mode": "exact",
      "backend": "live_scan",
      "coverage": "complete",
      "coverage_reason": null,
      "uncovered_scope": [],
      "generation": null,
      "stale": false,
      "scanned_files": 128,
      "candidate_files": 23,
      "limit_hit": false,
      "deadline_hit": false,
      "hits": []
    },
    {
      "mode": "fts",
      "backend": "fts",
      "coverage": "unavailable",
      "coverage_reason": "not_indexed",
      "uncovered_scope": ["<repo_root>"],
      "generation": null,
      "stale": false,
      "scanned_files": 0,
      "candidate_files": 0,
      "limit_hit": false,
      "deadline_hit": false,
      "hits": []
    }
  ]
}
```

- 每个请求 mode 必须且只能出现一项结果；
- `overall_coverage=complete` 仅当所有 mode complete；至少一个 mode 可用但存在 partial/unavailable 时为 `partial`；全部 unavailable 时为 `unavailable`；
- 某 mode 的 `hits=[] + coverage=complete` 才表示它在声明范围内没有命中；最终 `not_found` 要求所有用于该 Claim 的 mode 均 complete；
- `coverage_reason` 固定为 `not_indexed | index_building | build_failed | dirty_overlay | deadline | scan_limit | result_limit | scope_unreadable | null`；
- `partial/unavailable` 必须同时给出适用的 `uncovered_scope`、`deadline_hit` 或 `limit_hit`；
- 对当前工作树返回 `stale=true` 的 mode 不得标为 complete；通常使用 `coverage=partial, coverage_reason=dirty_overlay | build_failed`；
- `limit_hit=true` 时不得把已有结果描述为全量结果；
- 模型和 Claim verifier 不能把 partial/unavailable 的空结果用于确定性“不存在”结论。

V0 可以只对 committed generation 提供 FTS，因此通常不会查询“半成品 FTS”；`partial` 主要用于有界 live scan。将来若开放分片索引，仍沿用同一语义。

## 五、索引建立顺序

索引按价值排序，而不是按目录字典序盲目全量处理：

1. ignore、protected path、文件类型和大小过滤；
2. 根 Rule、目录 Rule、README、ARCHITECTURE、troubleshooting、构建清单；
3. Git tracked 且当前提交涉及的文件、工作树变更、最近读取文件；
4. 其余源码与文档；
5. 生成物、依赖、二进制和超大文件默认不进入。

V0 建立两层数据：

- **Metadata generation**：path、size、mtime、content hash、source class；
- **FTS generation**：正文与规范化 identifier。

构建写入新的 generation，完成校验后原子切换。Run 只绑定 committed generation；后台构建不改变在途 Run。文件变化通过内容 hash 增量处理，未变化内容不重新写入 FTS。

首版不实现 embedding。lexical probe 证明 path/exact/FTS 无法满足目标后，才能评估语法 chunk、chunk hash 缓存和语义召回；加入后也必须异步、增量、可关闭，并通过同一评测集证明收益。

## 六、实时变更与一致性

索引反映某个 generation，工作树可能继续变化：

1. search 返回 `indexed_hash` 和 generation；
2. read 从文件系统读取正文并返回 `live_hash`；
3. hash 不同则 Evidence 标记 `index_stale`，但本次 live read 仍可作为新证据；
4. 最终回答前再次核验实际引用；
5. 文件持续变化时拒绝确定性结论。

未提交变更不需要等待完整重建。provider 为 changed path 维护小型 dirty overlay：path/exact 优先查 overlay，再查 committed generation；后台合并完成后清除。overlay 只保存当前内容哈希和必要的搜索数据，不成为第二份历史真源。

## 七、边界与安全

search、read、Rule loader 和 indexer 必须共用同一套：

- repo root 规范化与 symlink 逃逸检查；
- `.gitignore`、用户 exclude 和 Dobby 安全 deny；
- protected path、凭据和 secret/PII scanner；
- 文件大小、单次结果、总扫描量和 deadline 上限；
- Session identity、repo scope 和模型 egress policy。

ignore 不能只在索引阶段执行，否则实时 fallback 会重新读到被排除内容。终端或未来 MCP Tool 也不能借用 repo Tool 的授权结果；它们有各自独立的能力与安全边界。

## 八、与 Cursor、Goose、OpenHarness 的关系

当前 Cursor 将仓库访问暴露为搜索、读取等 Agent Tool。[Instant Grep](https://cursor.com/docs/agent/tools/search) 在本地建立文本索引，以 Git commit 为基础并叠加工作树变化；索引不可用时仍可回退普通搜索。它说明高性能索引适合做 Tool 的透明加速层，而不是 Agent 可用性的前置条件。

Goose 默认让模型先用 `tree` 理解结构，再通过 shell 使用 `rg`，之后用 `cat` / `sed` 读取；`analyze` 在调用时用 tree-sitter 做结构与调用图分析，也不维护持久化全仓语义索引。OpenHarness 提供 `glob`、`grep`、`read_file` 和 `bash`，优先使用 `rg`、缺失时退回 Python 扫描，同样不等待代码索引。两者证明“按需工具 + 有界结果”可以作为立即可用的基线，但 Dobby 需要补上统一 root jail、Evidence 和可回放 generation。

Dobby 不照搬任何一套实现：V0 保留结构化 Tool 和无索引 fallback，再用本地增量索引降低大仓库的重复扫描成本。

## 九、V0 验收

除 [V0 验收](./agent-v0.md) 和 [评测门](./agent-evaluation.md) 外，仓库工具还必须满足：

1. 新仓库进入 `ready_degraded` 后即可完成 path/exact → read → 引用，不等待 FTS；
2. 后台 FTS 构建期间，首轮回答延迟不随全量索引时间增长；
3. FTS 构建失败后 path/exact/read 继续可用；
4. partial/unavailable 空结果不会生成“不存在”结论；
5. 工作树变化不要求全量重建，最终引用使用 live hash；
6. ignore 和 protected path 在 indexed 与 live fallback 两条路径结果一致；
7. 冷启动、增量更新、live scan 和 indexed search 分别记录 p50/p95、扫描文件数、索引字节数和命中质量。

性能门槛在固定机器和固定仓库首次实测后冻结，不能凭经验填写一个看似漂亮但无法复现的秒数。
