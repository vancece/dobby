# Otto · 仓库 Provider 契约

> Otto 文档集 · 索引见 [README.md](./README.md)

这篇定义 repo provider 的扫描、检索、读取、Rule 发现和 owner 路由。它是通用仓库契约，不在内核写死 `genie`；具体仓库通过约定和可选配置提供权威入口。

## 一、能力边界

repo provider 提供三个 Knowledge operation：

| operation | 用途 | 分期 |
|---|---|---|
| `repo.search` | 按 path / exact / FTS 找候选文件和片段 | V0 |
| `repo.read` | 读取 live 文件的受控行范围并生成 evidence | V0 |
| `repo.route` | 识别 owner、架构代际和权威入口，生成搜索计划 | V1 |

V0 不提供 shell，也不能假设系统安装了 `rg`。path、exact 与 FTS 都在 repo provider 内实现。V1 的 `repo.route` 为 `host_only`，每个新 turn 固定调用一次，不占模型 Tool 步。

## 二、`repo.search`

### 输入

```json
{
  "query": "ConversationEngine",
  "modes": ["path", "exact", "fts"],
  "path_prefix": "packages/workbuddy-core",
  "glob": null,
  "max_hits": 20,
  "index_generation": "repo-index:42"
}
```

约束：

- `modes` 至少一个，只允许 `path | exact | fts`；
- `max_hits` 默认 20、最大 100；
- `path_prefix` 与 glob 必须规范化后仍位于 repo root；
- 进行中 Run 绑定一个已提交 `index_generation`，search 不自动切换；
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
  "generation": "repo-index:42",
  "hits": [
    {
      "source_uri": "repo://genie/packages/workbuddy-core/src/example.ts#L10-L24",
      "path": "packages/workbuddy-core/src/example.ts",
      "line_start": 10,
      "line_end": 24,
      "indexed_hash": "sha256:...",
      "match_kind": "exact",
      "score": 1.0,
      "excerpt": "..."
    }
  ]
}
```

`score` 只在同一 `match_kind` 内比较。多模式合并按 exact → path → FTS 的稳定优先级，再以 path、line 排序；不把不可比较的 BM25 与 literal 分数直接相加。

## 三、`repo.read` 与工作树一致性

`repo.read` 输入为 repo 相对路径、行范围和 Run 绑定的 generation。它总是读取 live 文件，不从 FTS 表返回正文：

1. 规范化路径并检查 root、symlink、protected path 与 ignore；
2. 读取指定行范围，限制单次字节数；
3. 返回 `live_hash`、当前 `HEAD`、dirty 标记和必要摘录；
4. 若 `live_hash != indexed_hash`，将 search hit 标为 `index_stale`，但可用本次 live read 产生新的 evidence；
5. 最终回答前再次校验 live hash；若文件再次变化，只允许重读一次，仍变化则拒绝确定性结论。

Run 保存：

```text
repo_index_generation
head_commit
working_tree_dirty
```

后台索引完成的新 generation 只影响下一个 turn。当前 Run 不切换 generation，也不与 repo index 做跨库事务。

## 四、索引、ignore 与敏感内容

索引表至少包含：

```text
files(path, content_hash, byte_size, mtime, generation, source_class)
fts_content(path, raw_text, normalized_identifiers)
```

两层 ignore：

1. 仓库层：`.gitignore` 与用户在 repo 配置中声明的 include/exclude；
2. Otto 安全层：凭据目录、`.env*`、私钥、VCS 内部目录、`node_modules`、`bazel-*`、构建产物、二进制和超大文件默认拒绝。

安全层 deny 不能被仓库配置放宽。文本进入 index、Evidence、Artifact 或模型 context 前都经过同一敏感信息 scanner；高置信密钥不写原文，只记录 `blocked_sensitive` metadata。`index.db` 可能包含源码副本，目录权限必须为 `0700`、文件为 `0600`，repo 卸载时删除对应 index。

扫描按内容哈希增量更新。取消 Run 不取消共享索引构建；索引构建有自己的 job id 和生命周期，失败时继续使用上一个 committed generation。

### generation 租约与回收

Run 从 `preparing` 进入 `running` 前为 committed generation 取得 lease，并在终态或启动恢复对账时释放。provider 至少保留当前 generation 和所有 lease 引用的旧 generation；只有 `lease_count=0` 且超过 24 小时 grace period 的旧 generation 才可 GC。lease 持久化在 repo index store，并以 `run_id + attempt` 唯一，重复 acquire/release 必须幂等。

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

## 六、owner registry 与 `repo.route`（V1）

### registry 来源

repo provider 从约定和可选 `.otto/repo.yaml` 构建版本化 owner registry：

```yaml
routing:
  maintainer_entries:
    - WORKBUDDY-TROUBLESHOOTING.md
  owner_sources:
    - "**/ARCHITECTURE.md"
    - "**/CODEBUDDY.md"
```

解析结果随 `index_generation` 保存。owner id 是 repo 内稳定命名空间字符串，不能由模型临时创造；没有明确 owner 时返回 `null`。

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

```json
{
  "owner": { "id": "conversation-engine", "kind": "module" },
  "architecture_generation": "repo-index:42",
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
