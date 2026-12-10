# Dobby · 仓库 Provider 契约

> Dobby 文档集 · 索引见 [README.md](./README.md)

这篇定义 repo provider 的 search/read 契约、Rule 发现和 owner 路由。Tool 形态、无索引降级、后台索引与就绪状态统一见 [仓库工具与检索索引](./agent-retrieval.md)。本契约不在内核写死 `genie`；具体仓库通过约定和可选配置提供权威入口。

## 一、能力边界

repo provider 提供两个模型可调用的内置只读 Tool，以及一个宿主编排 operation：

| operation | 形态 | 用途 | 分期 |
|---|---|---|---|
| `repo.search` | `host:repo` 内置只读 Tool | 按 path / exact / FTS 找候选文件和片段 | V0 |
| `repo.read` | `host:repo` 内置只读 Tool | 读取 live 文件的受控行范围并生成 evidence | V0 |
| `repo.route` | 宿主编排，不投影给模型 | 识别 owner、架构代际和权威入口，生成搜索计划 | V1 |

这两个 Tool 不依赖 V2 通用 Tool 平台。V0 不提供 shell，也不能假设系统安装了 `rg`；path/exact 必须有内嵌 live fallback，FTS 只做异步加速。V1 的 `repo.route` 为 `host_only`，每个新 turn 固定调用一次，不占模型 Tool 步。

## 二、`repo.search`

V0 冻结 `repo.search@1.0`。后续增加后端只能扩展兼容字段或升级 contract version，不能改变已有 mode、覆盖率和空结果语义。

### 输入

```json
{
  "query": "ConversationEngine",
  "modes": ["path", "exact", "fts"],
  "path_prefix": "packages/workbuddy-core",
  "glob": null,
  "max_hits": 20,
  "index_generation": null
}
```

约束：

- `query` 与 `modes` 必填；`path_prefix`、`glob`、`index_generation` 可空，`max_hits` 缺省为 20；
- `modes` 至少一个，只允许 `path | exact | fts`；
- `max_hits` 默认 20、最大 100；
- `path_prefix` 与 glob 必须规范化后仍位于 repo root；
- 有 committed generation 时 Run 绑定它，search 不自动切换；尚无索引时该字段为空并使用有界 live fallback；
- V0 不实现独立 symbol server；标识符查询由 exact 与规范化辅助列承担。

### 三种模式

| 模式 | 实现 | 适合 |
|---|---|---|
| `path` | B-tree path 表上的 prefix / glob | 文件名、包路径、目录 owner |
| `exact` | 候选文件 literal/whole-word 扫描；后端可换 trigram，但契约不变 | 符号名、错误码、日志 token、Issue 号 |
| `fts` | FTS5 BM25 | 自然语言、文档主题、近似术语 |

索引为 identifier 建辅助规范化列：小写、camelCase 边界拆分、`_` / `-` 归一化，同时保留原始文本供 exact 使用。不能为了统一分词修改返回摘录。

### 输出

```json
{
  "requested_modes": ["exact", "fts"],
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
      "hits": [{
        "source_uri": "repo://genie/packages/workbuddy-core/src/example.ts#L10-L24",
        "path": "packages/workbuddy-core/src/example.ts",
        "line_start": 10,
        "line_end": 24,
        "indexed_hash": "sha256:...",
        "match_kind": "exact",
        "score": 1.0,
        "excerpt": "..."
      }]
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

每个请求 mode 都有独立结果。`overall_coverage` 按 [仓库工具与检索索引](./agent-retrieval.md) 聚合；`coverage_reason` 只接受该文档定义的稳定枚举。`generation` 在 live fallback 且尚无 committed index 时为 `null`。任何 partial/unavailable、`limit_hit` 或 `deadline_hit` 的空结果都不能证明目标不存在。

`SearchResult` 必填 `requested_modes`、`overall_coverage` 和 `results_by_mode`。每个 ModeResult 必填 `mode/backend/coverage/coverage_reason/uncovered_scope/generation/stale/scanned_files/candidate_files/limit_hit/deadline_hit/hits`，其中 reason 与 generation 可空。每个 hit 必填 `source_uri/path/line_start/line_end/indexed_hash/match_kind/score/excerpt`；live scan 没有 indexed hash 时该字段可空，并由后续 read 产生 live hash。

无索引、构建失败、deadline 和扫描上限属于结构化 coverage，不是 invocation error。稳定执行错误码只有 `invalid_input | path_out_of_scope | protected_path | repo_unavailable`。

`score` 只在同一 `match_kind` 内比较。多模式合并按 exact → path → FTS 的稳定优先级，再以 path、line 排序；不把不可比较的 BM25 与 literal 分数直接相加。

## 三、`repo.read` 与工作树一致性

V0 冻结 `repo.read@1.0`：

```json
{
  "path": "packages/workbuddy-core/src/example.ts",
  "line_start": 10,
  "line_end": 24,
  "max_bytes": 65536,
  "expected_generation": null,
  "expected_indexed_hash": null
}
```

`path`、`line_start`、`line_end` 必填；行号为 1-based 闭区间，`line_end >= line_start`。`max_bytes` 可省略，默认 64 KiB，且不能超过宿主上限。`expected_generation`、`expected_indexed_hash` 可省略或为 `null`，只用于核对 search hit，不得决定读取哪个正文版本。schema fixture 必须分别覆盖字段省略与显式 null。

```json
{
  "source_uri": "repo://genie/packages/workbuddy-core/src/example.ts#L10-L24",
  "path": "packages/workbuddy-core/src/example.ts",
  "line_start": 10,
  "line_end": 24,
  "content": "...",
  "live_hash": "sha256:...",
  "indexed_hash": null,
  "generation": null,
  "head_commit": "abc123...",
  "working_tree_dirty": true,
  "index_stale": false,
  "truncated": false,
  "encoding": "utf-8"
}
```

输出字段全部必填，但 `indexed_hash`、`generation`、`head_commit` 可为 `null`。稳定错误码为 `path_out_of_scope | symlink_escape | protected_path | not_found | not_text | range_invalid | response_too_large | changed_during_read`。

它总是读取 live 文件，不从 FTS 表返回正文：

1. 规范化路径并检查 root、symlink、protected path 与 ignore；
2. 读取指定行范围，限制单次字节数；
3. 返回 `live_hash`、当前 `HEAD`、dirty 标记和必要摘录；
4. 若 `live_hash != indexed_hash`，将 search hit 标为 `index_stale`，但可用本次 live read 产生新的 evidence；
5. 最终回答前再次校验 live hash；若文件再次变化，只允许重读一次，仍变化则拒绝确定性结论。

Run 保存：

```text
repo_index_generation?  # ready_degraded 时可为空
repo_readiness
head_commit
working_tree_dirty
```

后台索引完成的新 generation 只影响下一个 turn。当前 Run 不切换 generation，也不与 repo index 做跨库事务；没有 generation 的 Run 继续使用 live fallback，不在中途切换。

## 四、索引、ignore 与敏感内容

索引表至少包含：

```text
files(path, content_hash, byte_size, mtime, generation, source_class)
fts_content(path, raw_text, normalized_identifiers)
```

两层 ignore：

1. 仓库层：`.gitignore` 与用户在 repo 配置中声明的 include/exclude；
2. Dobby 安全层：凭据目录、`.env*`、私钥、VCS 内部目录、`node_modules`、`bazel-*`、构建产物、二进制和超大文件默认拒绝。

安全层 deny 不能被仓库配置放宽。文本进入 index、Evidence、Artifact 或模型 context 前都经过同一敏感信息 scanner；高置信密钥不写原文，只记录 `blocked_sensitive` metadata。`index.db` 可能包含源码副本，目录权限必须为 `0700`、文件为 `0600`，repo 卸载时删除对应 index。

扫描按内容哈希增量更新。取消 Run 不取消共享索引构建；索引构建有自己的 job id 和生命周期。首次构建失败且没有 generation 时维持 `ready_degraded`；增量构建失败时保留 `ready_indexed` 和旧 generation、记录 `last_build_error`，path/exact 合并 dirty overlay，未覆盖最新变更的 FTS mode 返回 `stale=true`。

### generation 租约与回收

存在 committed generation 时，Run 从 `preparing` 进入 `running` 前为它取得 lease，并在终态或启动恢复对账时释放；`ready_degraded` Run 不创建虚假 lease。provider 至少保留当前 generation 和所有 lease 引用的旧 generation；只有 `lease_count=0` 且超过 24 小时 grace period 的旧 generation 才可 GC。lease 持久化在 repo index store，并以 `run_id + attempt` 唯一，重复 acquire/release 必须幂等。

repo 卸载先进入 `draining`：拒绝新 Run acquire，等待 active lease 释放；用户强制卸载时先取消并收敛引用它的 Run，再删除 index。不能在 active Run 仍持有 generation 时直接删库。daemon 异常退出后，provider 根据 `agentd` 的非终态 Run 对账结果清理孤儿 lease。

## 五、Rule 发现

Rule 与普通 evidence 分开加载。默认发现来源：

1. repo 配置显式声明的规则文件和目录；
2. `.codebuddy/rules/**` 等配置声明的规则集合；
3. 从目标路径向 repo root 查找 `CODEBUDDY.md`、`AGENTS.md`；
4. `.cursor/rules` 等软链只解析到 repo root 内的目标，不重复加载。

同一文件若作为检索结果出现，只是 evidence；只有通过 Rule loader 命中 scope 后才获得 instruction 语义。`SKILL.md` 在 V0/V1 检索中标记为 `skill_reference`，不进入 Rule 链。

Rule hit 保存 `path`、scope、hash、source、trust、order。合并规则：

- host/deploy policy 永远优先，而且不属于文本 Rule；
- Agent trusted rule 高于 repo Rule；
- repo Rule 内，更深目录覆盖同一约束的上层目录；
- 同 scope 冲突不按文件名猜测，写入 `rule_conflicts[]` 并向用户说明；
- repo Rule 不能启用 Capability、批准动作、扩大 data scope 或改变模型外发策略。

仓库 Rule 的 trust 固定为 `untrusted_instructional`。它可以指导工程行为，但所有动作仍经过 policy、Inspector 和 sandbox。

Rule 注入模型上下文时的来源标注、固定说明与恶意 Rule 边界见 [安全与审批](./agent-security.md)「注入上下文时显式标注外来 Rule」；`trust` 只作为 Run 元数据，不能替代模型看到的说明。

## 六、owner registry 与 `repo.route`（V1）

### registry 来源

repo provider 从约定和可选 `.dobby/repo.yaml` 构建版本化 owner registry：

```yaml
routing:
  maintainer_entries:
    - WORKBUDDY-TROUBLESHOOTING.md
  owner_sources:
    - "**/ARCHITECTURE.md"
    - "**/CODEBUDDY.md"
```

解析结果有 committed index 时随 `index_generation` 保存；`ready_degraded` 时从 maintainer entry 和必要配置 live 读取，并记录各文件 content hash。owner id 是 repo 内稳定命名空间字符串，不能由模型临时创造；没有明确 owner 时返回 `null`。

### 确定性 pipeline

```text
normalize input
→ 提取 URL / path / error code / identifier / product term
→ owner registry 精确匹配
→ maintainer entry 路由表
→ runtime 配置与当前代码信号
→ scoped Rule / architecture reference
→ FTS 仅用于补全和并列消歧
→ 输出 owner、权威入口、兼容/历史路径和 search_ops
```

来源优先级：

```text
maintainer_entry / current runtime signal
> scoped_rule / current architecture
> reference
> historical
```

并列时返回多个 candidate 和 `unresolved[]`，不能伪造高置信 owner。低置信 fallback 为：

- `owner = null`；
- search scope 限制在已确认的 maintainer entries 与根目录；
- `search_ops` 使用结构化 `mode/query/path_prefix`，不返回自由文本计划；
- 最终 Claim 只有 historical evidence、没有 current source 佐证时必须拒答或标明不确定。

### 输出

V1 冻结 `repo.route@1.0`。输入为：

```json
{
  "query": "主对话历史恢复由谁负责？",
  "hints": {
    "urls": [],
    "paths": [],
    "identifiers": ["ConversationEngine"],
    "error_codes": []
  },
  "repo_readiness": "ready_degraded",
  "index_generation": null
}
```

`query`、`hints`、`repo_readiness` 必填；`hints.urls/paths/identifiers/error_codes` 四个数组也都必填但可以为空，避免“缺失”和“尚未提取”混用。`index_generation` 可省略或为 `null`。route 不接收自由形式的 Tool 调用计划。

```json
{
  "owner": { "id": "conversation-engine", "kind": "module" },
  "repo_readiness": "ready_degraded",
  "architecture_generation": null,
  "authoritative_entries": [
    { "source_uri": "repo://genie/WORKBUDDY-TROUBLESHOOTING.md", "reason": "maintainer entry" }
  ],
  "deprecated_or_compat_paths": [],
  "search_ops": [
    { "mode": "exact", "query": "ConversationEngine", "path_prefix": "packages/workbuddy-core" }
  ],
  "unresolved": [],
  "evidence": []
}
```

`owner` 可为 `null`；其余顶层字段必填，数组可以为空。`search_ops` 每项只允许 `mode: path | exact | fts`、`query`、可空 `path_prefix`，不能携带 shell 或任意命令。无法确定 owner 是正常结果，通过 `owner=null` 和 `unresolved[]` 表达；稳定执行错误码只有 `repo_unavailable | access_denied | invalid_input`。

V2 provider 必须通过 `repo.search@1.0`、`repo.read@1.0` 和 `repo.route@1.0` 的同一组 JSON Schema fixture 与错误码契约测试，不能借迁进程修改 nullability、行号或覆盖率语义。

## 七、URI 与证据格式

`repo://<repo_id>/<percent-encoded-relative-path>#L<start>-L<end>` 是唯一规范 URI：

- repo id 由用户加载仓库时分配，不使用可变绝对路径；
- path 使用 `/`、相对 repo root、逐段 percent encode；
- 行号 1-based、闭区间；
- Evidence 另存 content hash、generation 与 live revision，不能只靠 URI 判断内容相同。

## 八、V0 检索策略（按首次实测收敛）

`eval/README.md` 的首次基线（genie @ 固定 commit，15 条 probe，k=10）给出以下事实：

| 指标 | 实测 |
|---|---|
| mean Recall@10 | 0.667 |
| mean MRR | 0.485 |
| mean noiseRate | 0.593 |
| `path` / `exact` | 5/5 召回，Recall@10 = 1.00 |
| `fts` | 10 条中 5 条召回为 0 |

`unicode61` 分词实测：`check-issue-quality-gate` 拆为 `check/issue/quality/gate`，`repo.search` 拆为 `repo/search`，`ConversationEngine` 保持 `conversationengine`（camelCase 不拆），**中文整句成为一个 token**。因此：

1. `path` 与 `exact` 是 V0 引用与冒烟的主力，按 [repo.search 契约](#二repo_search) 的 exact → path → FTS 稳定优先级合并；
2. `fts` 必须带相关性下限与覆盖率折扣，不使用裸 OR 拼接；标识符走规范化辅助列（小写、camelCase 边界拆分、`_` / `-` 归一化），与契约一致；
3. 中文自然语言整句查询在 V0 走 `exact` / `path` 或明确拒答，不宣称语义检索；`trigram` 与稠密检索按分期表在 lexical probe 证明不足后再评估；
4. 每次改动分词器、相关性下限、覆盖率折扣或排序，都必须在同一 probe 集上回归并保留 `eval_run_manifest`。

## 九、分期

| 版本 | 范围 |
|---|---|
| V0 | scan/ignore、path + exact + FTS、read/live hash、基础 Rule、引用与 5 个 smoke case |
| V1 | owner registry、确定性 route、Rule 冲突治理、结构化 Claim verifier、15–20 个 incident case |
| V2 | repo provider 迁到 stdio 插件，上层 operation schema 不变 |
| 后续 | 只有 lexical probe 证明不足后，才评估 trigram、symbol parser、稠密检索或重排 |
