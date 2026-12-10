# Dobby · SPI 与插件协议

> Dobby 文档集 · 索引见 [README.md](./README.md)

这篇记录跨进程插件真正需要遵守的协议，包括五份 schema、调用格式、进程生命周期和能力筛选规则。V0 已有固定的内置 `repo.search/read` Tool，V1 增加宿主 `repo.route`；外部插件 / SPI、Skill / 通用只读 Tool、Inspector、checkpoint 与同步只读 Delegate 从 V2 开始。公共记忆和后台 Delegate / worktree 从 V3 开始；远程 identity、Room 与 Channel 从 V4 开始。安全规则见 [agent-security.md](./agent-security.md)，仓库 Tool 与索引见 [agent-retrieval.md](./agent-retrieval.md)。

## 一、SPI 五份 schema（字段草案）

### 1. `plugin.schema.json` — 插件清单

```json
  {
    "id": "repo",
    "version": "0.1.0",
    "origin": "human",
    "provenance": { "source": "manual", "generated_by": null, "parent_version": null },
    "runtime": "binary",
    "transport": "stdio",
    "entry": "./bin/plugin-repo",
    "contributes": {
      "capabilities": [
        { "id": "repo.route", "definition": "./capabilities/repo-route.json" },
        { "id": "repo.search", "definition": "./capabilities/repo-search.json" },
        { "id": "repo.read", "definition": "./capabilities/repo-read.json" },
        { "id": "repo.troubleshoot", "definition": "./capabilities/repo-troubleshoot.json" }
      ],
      "extensions": [],
      "permissions": {
        "fs": ["read:<repo_root>"],
        "net": "none",
        "exec": "deny"
      },
      "configSchema": "repo.schema.json"
    },
    "timeout_ms": 5000
  }
```

上例是 V2 外部 repo 插件的完整清单；V0 使用进程内、模型可见的只读 Tool `repo.search/read`，V1 再提供宿主固定调用、`host_only` 的 `repo.route`。V2 迁到 stdio 插件时保持这些 operation 的既有 schema 与语义，不要求 `repo.troubleshoot`。

字段来源：Goose `ExtensionConfig` 三型与 `available_tools` 白名单、Cursor/Agent Skills 的贡献点与渐进式披露、OpenHarness `plugin.json` 清单。`permissions` 必须编译为当前平台可验证的 enforcement plan；若声明所需等级高于当前 S0/S1/S2 能力，插件拒绝启动，不能把字符串声明当成已经隔离。

`plugin.schema.json` 定义协议字段，每个插件目录里的 `plugin.yaml` 填写实际值。宿主先用 schema 校验 yaml，再加载插件。Go 类型也从 schema 生成，避免手写结构与协议不一致。

`contributes.capabilities` 引用 Agent 可用的 `CapabilityDefinition`。V2 外部插件只能声明能力，不能注册 `onMessage`、Hook 或其他宿主事件回调；`channel`、`hook`、`model.provider`、`scheduler` 与 triggers 均为 builtin-only 扩展点，不出现在外部插件 manifest。`contributes.extensions` 在 V2 外部插件中必须为空，只有能力进入 Capability Registry 和模型投影。

Contribution Registry 从 V2 起直接由已校验 manifest 建立，不另增 RPC；`capabilities/list` 用于核对插件运行时实际提供的 Agent Capability，结果必须是 manifest 声明的子集。

**动态加载字段**：`origin`（`human` / `generated`）、`provenance`（来源、生成者、父版本）与 `version` 一起构成**可追溯、可回滚**的基础；Registry 按 `origin` 过滤。`origin=generated` 默认不可执行，只能保存、检查和跑隔离契约测试；经人工审批并显式提升为可执行版本后才能进入启用集。V2 只存字段与执行审批，不实现自动生成。

### 2. `capability.schema.json` — Agent 能力定义

```json
{
  "id": "repo.search",
  "kind": "tool",
  "provider": "plugin:repo",
  "version": "0.1.0",
  "contract_version": "1.0",
  "discovery": {
    "title": "Search repository",
    "description": "Search live or indexed repository evidence for code and engineering rules.",
    "when_to_use": ["answering repository questions", "locating code or rules"],
    "when_not_to_use": ["changing files", "calling remote systems"],
    "tags": ["repo", "search", "evidence"]
  },
  "operations": {
    "search": {
      "input_schema": {
        "type": "object",
        "properties": {
          "query": { "type": "string", "minLength": 1 },
          "modes": {
            "type": "array",
            "minItems": 1,
            "uniqueItems": true,
            "items": { "enum": ["path", "exact", "fts"] }
          },
          "path_prefix": { "type": ["string", "null"] },
          "glob": { "type": ["string", "null"] },
          "max_hits": { "type": "integer", "minimum": 1, "maximum": 100, "default": 20 },
          "index_generation": { "type": ["string", "null"], "minLength": 1 }
        },
        "required": ["query", "modes"],
        "additionalProperties": false
      },
      "output_schema": { "$ref": "search-result.schema.json" },
      "evidence_schema": { "$ref": "source-evidence.schema.json" }
    }
  },
  "behavior": {
    "read_only": true,
    "destructive": false,
    "idempotent": true,
    "open_world": false
  },
  "requirements": {
    "security_level": "S0",
    "data_scopes": ["project"],
    "allowed_tools": []
  },
  "visibility": {
    "audience": "model_visible",
    "disclosure": "discover"
  },
  "verification": {
    "validators": ["json_schema", "evidence_exists", "content_hash_matches"],
    "on_failure": "return_unverified"
  }
}
```

`description` 必须同时说明“做什么”和“何时使用”；`when_not_to_use` 用于降低误选。`behavior` 与 cost hints 只参与候选排序和 UI，不构成授权依据。未知 `kind` 可以注册和查询，但只有宿主支持其 operation contract 时才能进入模型投影。

V0 固定内置 repo Tool 不经过动态安装，但仍使用同一 schema、Invocation 和验证语义。V2 Registry 只接受 `read_only=true`、`destructive=false` 且无外部副作用的通用 Tool；manifest 与 runtime list 声明不一致时拒绝注册。副作用 Tool 必须等 V3 的 EffectIntent、幂等键、receipt 与崩溃对账契约就绪后才可启用。

`repo.search` 的事实源是 [仓库 Provider 契约](./agent-repo.md)：`modes` 只接受 `path | exact | fts`；Run 有 committed index 时绑定 generation，否则使用 live fallback。输出必须包含 backend、coverage、limit 状态与可空 generation；每个 hit 包含 `source_uri`、路径、行范围、`indexed_hash`、`match_kind`、分数与摘录。这里不另维护一套简化语义。

### 插件安装与注册流程

```
轨迹/人工提交 → 声明式产物 → tests/spi 契约测试 → 策略门 → 人工审批
  → Capability / Contribution Registry 注册 → 首次显式 invocation 按需拉起 stdio 进程 → 新 Run 生效
  → 轨迹回流（run.metrics）
```

| 要求 | 说明 |
|---|---|
| daemon 不重启 / 不重编译 | 注册表运行时可注册、可注销；贡献点与注册能力一致 |
| 权限即时生效 | manifest 编译为 enforcement plan；平台达不到所需 S0/S1/S2 时拒绝启动 |
| 失败隔离与回滚 | 插件崩溃不影响其他板；按 `version` / `origin` 一键回滚 |
| 内核只读 | 只能经 `spi/` 改注册表；生成物按不可信输入处理，审批门不可跳过 |
| 声明式优先 | `plugin.yaml` / `SKILL.md` / recipe YAML 是纯数据热加载，无需编译器，与轻量预算相容 |

**后置**：产物沉淀（L2）、自动生成并编译插件（L3）不进 V2；**自改内核（L4）明确排除**。

### V2 RPC 范围

V2 只实现下面五个 JSON-RPC 方法。先满足本地插件需要，不把 plugin host 做成一套分布式系统：

| 方法 | 语义 |
|---|---|
| `initialize` | 交换 SPI 版本、插件版本、manifest 哈希和宿主支持能力；不兼容即拒绝启动 |
| `capabilities/list` | 返回实际注册能力，必须是 manifest 声明的子集 |
| `capability/invoke` | 一次有界请求/响应；宿主限制并发数、响应字节数和 deadline |
| `capability/cancel` | 尽力取消指定 invocation；超过 grace period 后宿主终止插件进程 |
| `shutdown` | 请求插件清理退出；超时后强杀 |

V2 每个 `plugin id@version` 最多一个宿主进程，且该进程 **单路串行**：同一时刻只允许一个 in-flight invocation，等待调用停留在宿主有界队列中，尚未创建 Invocation 的执行态。这样 cancel grace 超时后强杀进程只会影响当前 invocation；宿主将它 finalization 后才处理下一项。多路复用、per-invocation 进程和跨 Session 并发均不在 V2，未来若开放必须先定义进程故障时所有受影响 invocation 的批量 finalization。

#### `capability/invoke` 统一信封

```json
{
  "invocation_id": "inv_...",
  "run_id": "run_...",
  "capability": {
    "id": "repo.search",
    "version": "0.1.0",
    "operation": "search",
    "contract_version": "1.0"
  },
  "input": {
    "query": "why did the PR gate fail?",
    "modes": ["exact", "fts"],
    "path_prefix": null,
    "glob": null,
    "max_hits": 20,
    "index_generation": null
  },
  "context": {
    "identity": "local:user",
    "data_scope": "project:genie",
    "security_level": "S0"
  },
  "deadline": "RFC3339",
  "idempotency_key": null
}
```

成功响应必须包含 `status: "ok"`、通过 `output_schema` 的 `output`、可选 `evidence[]` 和 metrics。失败响应必须包含稳定 `code`、人类可读 message、`retryable`、`partial_output` 与可选 evidence；插件不得自行重试有副作用的 operation。

宿主负责 deadline、取消、审批后的首次执行和跨插件重试策略；插件只可在同一次 invocation 内重试明确幂等的内部瞬时错误。所有 invocation 都写入 Run，包括被拒绝、取消和校验失败的调用。插件超时或崩溃也必须由宿主生成并提交真实的 `ToolFinalization`，将该 Invocation 收敛为 `error`、`cancelled` 或无法判定时的 `unknown`，不能只写进程日志或让 Invocation 停在 `running`。

执行状态与验证状态分开记录：插件调用的最终 `execution_status = ok | error | denied | cancelled | unknown`，运行中还可处于 `registered | running`；`verification_status = pending | verified | unverified | failed`。涉及副作用时另记 `effect_status`，不能用“结果是否已交给模型”推断动作是否发生。插件返回 `ok` 只代表执行完成；宿主仍必须验证 output schema、postcondition 和 evidence。`unverified` 结果可以作为带警告的中间证据，但不能直接支撑最终确定性结论；`failed` 触发 fallback、换能力或明确拒答。完整 finalization 语义见 [运行时契约](./agent-runtime.md)。

#### Registry 到模型的能力投影

每个 Run 开始时，宿主从 Registry 中筛出本轮可以让模型看到的能力：

1. 先计算完整 eligible set；V2 仍是单 CLI principal，远程 identity、Room 与 Channel 的权限求交到 V4 才启用；
2. 按用户意图从 discovery metadata 检索候选，确定性排序并限制候选数与 token；
3. `knowledge` 由宿主检索并注入稳定资料；`tool` 投影为带 JSON Schema 的模型工具。V0 的 `repo.search/read` 使用固定投影，不等待 V2 Registry；
4. V1 的 `repo.route` 是 `host_only` Tool operation：进入宿主 invocation 记录，但不进入模型 disclosed/selected，也不计模型 Tool 步；V2 实现迁到 stdio 插件后仍保持该语义；
5. `skill` 常驻时只投影 name + description，选中后加载正文；资源文件按 Skill 引用继续展开；
6. `delegate` 只投影宿主持有的 `delegate.task` schema；允许的 child Agent profile 由当前 Agent 配置和 policy 求交，不把每个 Agent 都伪装成 Tool；
7. Extension Contribution 和 Agent 配置永不直接投影给模型；
8. 同名能力以完整 `provider/id@version` 区分；默认实现由 Agent 配置决定，不允许按注册顺序抢占；
9. Run 记录 eligible、candidate、disclosed、selected 与 rejected reason，便于评测工具选对率。

#### 与 MCP 的关系

Dobby SPI 不等同于 MCP，`agentd` 也不是 MCP server。MCP 主要定义模型与工具之间的调用方式；Dobby SPI 定义宿主与插件之间的管理协议，并额外处理插件版本、manifest 哈希、安全等级和审批。

MCP server 可以包装成一种 `tool` 插件接入 Dobby。只有 Capability Registry 中允许模型看到的部分，才会进一步变成模型工具或 Skill。

进程退出就是 V2 的健康信号；不实现独立心跳。崩溃后本次调用按上文完成 Invocation finalization 并记录审计，不自动重启，下一次显式调用可重新拉起。V2 不实现协议级流式传输、复杂背压、远程 HTTP 插件、自动重试、热升级迁移或通用资源调度；这些能力只有出现真实场景后才进入后续版本。

`initialize` 请求固定包含宿主 SPI 版本范围、支持的 capability contract 版本、平台与 S0/S1/S2 探测结果、最大消息字节数和可用 feature flags；响应包含插件版本、manifest 哈希、要求的版本范围和 feature flags。版本无交集、哈希不匹配或安全等级不足时返回稳定错误码并终止进程。协商结果写入 `Run.capability_snapshot`，不能只存在内存中。

### 3. `agent.schema.json` — Agent 配置（一等概念）

```json
{
  "id": "troubleshooter",
  "version": "0.1.0",
  "model": { "provider": "cloud", "name": "..." },
  "capabilities": ["repo.route", "repo.search", "repo.read", "repo.troubleshoot", "delegate.task"],
  "delegation": {
    "allowed_child_agents": ["repo-explorer@0.1.0", "evidence-reviewer@0.1.0"],
    "max_depth": 1,
    "max_concurrency": 1,
    "workspace_mode": "shared_read_only"
  },
  "context": { "memory": "session_only", "system": "..." },
  "policy_ref": "default",
  "budget": { "max_steps": 25, "max_tokens": 32000 }
}
```

Agent 是**可复用配置，不是 Capability、进程或状态所有者**；`capabilities` 与全局启用集求交得到有效能力集（见本文件「启用集与作用域」），`model` 交由统一模型网关选择 provider，`context` 决定该 Agent 的上下文与记忆策略。`delegation` 只能收窄宿主上限；V2 固定 `max_depth=1`、`max_concurrency=1`、`workspace_mode=shared_read_only`，只支持同步 Delegate。

Session 创建时固定 `agent_id@version`。V0 Run 保存最小运行上下文：Agent / 模型 / 提示版本、repo readiness、可选 generation、Rule 策略与实际 invocation；V2 起计算并保存完整不可变 `capability_snapshot`（eligible/disclosed/selected、定义与 schema hash、provider 和有效策略）。运行中的 Registry、Agent 或 policy 变化不影响当前 Run。Session 恢复默认继续使用原版本，升级必须显式 `migrate` 并记录前后版本。

### 4. `message.schema.json` — 统一 Message

```json
{
  "id": "msg_...",
  "session_id": "sess_...",
  "identity": { "user_id": "...", "channel": "cli", "principal": "user" },
  "trace_id": null,
  "role": "user",
  "parts": [{ "type": "text", "content": "..." }],
  "created_at": "RFC3339",
  "metadata": { "operation_note": { "compaction": "v1", "skill_used": "..." } }
}
```

V0 的 `parts` 只实现 `text`，`trace_id` 可为空并使用 `session_id + run_id` 串联；V1 起填充统一 trace。新增图片和文件时通过 schema 小版本增加对应 variant。V0–V3 的 `identity.channel` 固定为本地 CLI；远程 identity、由 `channel + chat_id` 派生的 `session_key` 及其权限求交在 V4 启用。

### 5. `run.schema.json` — Run / Turn / 治理字段

下面展示跨版本的完整目标记录，不代表 V0 必须填写全部字段。各版本启用的字段以示例后的分期说明为准；未启用字段应省略或为 `null`，不能伪造默认值。

```json
{
  "run_id": "run_...",
  "session_id": "sess_...",
  "attempt": 1,
  "status": "running",
  "wait_reason": null,
  "parent_run_id": null,
  "root_run_id": "run_...",
  "delegate_invocation_id": null,
  "agent": { "id": "troubleshooter", "version": "0.1.0" },
  "trace_id": "tr_...",
  "turn_index": 0,
  "budget": { "max_steps": 25, "max_tokens": 32000, "max_duration_ms": 120000, "max_escalations": 3 },
  "state_ref": "checkpoint:...",
  "capability_snapshot": {
    "eligible": ["repo.route@0.1.0", "repo.search@0.1.0", "repo.read@0.1.0"],
    "disclosed": ["repo.search@0.1.0"],
    "selected": ["repo.search@0.1.0"],
    "rejected": [],
    "definitions_hash": "sha256:..."
  },
  "memory_refs": ["public:mem_...@rev2"],
  "invocations": ["inv_..."],
  "evidence_refs": ["evidence_..."],
  "artifact_refs": ["artifact_..."],
  "replay": {
    "model": { "provider": "cloud", "name": "...", "params_hash": "..." },
    "prompt_version": "sha256:...",
    "plugin_versions": { "repo": "sha256:..." },
    "policy_version": "sha256:...",
    "negotiation_hash": "sha256:..."
  },
  "decision": {
    "policy": "Allow",
    "security_level": "S0",
    "sandbox_driver": "none",
    "approval": null,
    "audit": "append-only"
  },
  "metrics": { "steps": 0, "tokens": 0, "tool_failures": 0 }
}
```

V0 必填 `status` 与 `attempt`，`wait_reason` 可为空或为 `model | capability`；同时保存 Agent/模型/提示版本、repo invocation、evidence 与 artifact refs，并提供可空的 `parent_run_id` / `delegate_invocation_id`。V0 所有 Run 的 `parent_run_id` 都为空，`root_run_id` 等于自身。V1 补齐 trace、预算以及内置 route / Claim 记录。V2 增加 `wait_reason=approval | delegate`、完整能力快照、插件与协商哈希、策略版本、checkpoint 和同步 Child Run；V3 加 `memory_refs` 与后台 Child Run；远程身份隔离到 V4 启用。

`status`、`attempt`、`wait_reason`、admission / commit 和 ToolFinalization 的规范见 [运行时契约](./agent-runtime.md)。插件不能直接修改这些字段。

### Delegate operation contract

`delegate.task` 是 `provider: host:delegate` 的内置 Capability，不增加 plugin host RPC。TaskSpec 与 ResultEnvelope 是该 Capability 在 `capability.schema.json` 中引用的 operation input/output schema，不是第六份顶层 SPI schema。它们使用以下稳定语义：

```json
{
  "task_spec": {
    "task_id": "task_...",
    "goal": "Locate the current owner of conversation recovery.",
    "acceptance_criteria": ["name the owner", "return verifiable evidence"],
    "child_agent": "repo-explorer@0.1.0",
    "evidence_refs": ["evidence_..."],
    "capability_allowlist": ["repo.search@0.1.0", "repo.read@0.1.0"],
    "workspace_access": "shared_read_only",
    "workspace_ref": "repo:genie@repo-index:42",
    "budget": { "max_steps": 8, "max_tokens": 8000, "max_duration_ms": 60000 },
    "deadline": "RFC3339",
    "cancel_with_parent": true
  }
}
```

```json
{
  "result_envelope": {
    "task_id": "task_...",
    "child_run_id": "run_child_...",
    "status": "completed",
    "summary": "...",
    "claims": [{ "text": "...", "evidence_refs": ["evidence_..."] }],
    "artifact_refs": [],
    "change_ref": null,
    "verification": [{ "name": "evidence", "status": "passed" }],
    "unresolved": [],
    "metrics": { "steps": 4, "tokens": 3200 }
  }
}
```

`ResultEnvelope.status` 只允许 `completed | failed | cancelled`。V2 的同步 Delegate 只接受 `workspace_access=shared_read_only`，`change_ref` 必须为空；后台 Delegate 与 worktree 隔离到 V3 才启用。`capability_allowlist` 的每一项都必须是 `id@version`。宿主按 [运行时契约](./agent-runtime.md) 创建独立 Child Session / Run，并把 Child Run 的有效能力限制为父 snapshot、child Agent、TaskSpec allowlist 与 policy 的交集；`TaskSpec.evidence_refs` 必须是父 Run 当前有效证据的子集。父 Run 只保存 ResultEnvelope 和引用，不复制 Child Session 全部消息。

父 Run 在同步等待前及每次 Invocation finalization 后写 checkpoint；Child 完成后只通过带 `(parent_run_id, parent_attempt, delegate_invocation_id)` 的 `FinalizeDelegate` 交给父 writer。父 Run 已取消、checkpoint / attempt 变化或 invocation 不再拥有结果时，迟到 envelope 不写 ResultEnvelope 状态，而是追加 `discarded_callback(reason=stale_owner)` 审计。父级只接受 Child ResultEnvelope 中属于该 Child Run、且通过 scope 校验的 evidence / artifact refs。

### CLI 状态栏

状态栏就是 CLI 底部的一行只读信息。它直接读取 Run 已有的 budget、metrics、capability snapshot、memory refs 和安全等级，不单独建表，也不保存第二份状态。

V0 最小状态行只显示当前模型、Session、`steps` 与 token 用量；V2 增加有效能力集、安全等级、在跑插件和审批模式。状态增量走本地 SSE，按整秒边界节流刷新，避免每次消息更新都重渲染同一文案。

**V0 不做**：自定义 `statusLine` 外部脚本命令、ANSI 主题定制、仪表盘和客户端状态栏。

状态栏本身只方便人查看。V0 必须把同一份预算状态投影进模型上下文：剩余步数接近上限时注入 `<turn_context>`，提醒模型减少探索、批量调用、基于已有证据收尾并给出文件行号；CLI 和模型读取同一份数据，不能各算一套。

首轮云模型实测（同一问题，固定 hy4）：无预算投影时 12 步 / 171831 token / 24 次调用，最终答「证据不足」；加入收尾投影与工具结果瘦身后 9 步 / 114298 token / 17 次调用并给出可核对引用。**每轮都注入完整 `<run_status>`（含已读窗口清单）反而更差**：11 步 / 157407 token / 30 次调用，模型把工具调用 XML 写进最终答案。因此状态投影应是「接近预算上限时的短块」，不是每轮全量状态。宿主还需识别并拒绝把工具调用语法当作最终 Message。单次结果有模型随机性，机制优劣以固定问题集三次中位数为准。

### 三种记忆

| 层 | 范围 | 谁写 | 例子 |
|---|---|---|---|
| 会话上下文 | 单 Session | Turn 循环自动 | 稳定 / 任务 / 证据三层 |
| Agent 私有记忆 | 单 Agent、跨会话 | 该 Agent（受控） | 偏好、习惯、该 Agent 的排查结论 |
| **公共记忆** | 全局，跨会话 / 跨 Agent 共享 | 受控写入 + 校验/审批 | 环境事实、项目约定、领域知识、已确认结论 |

RAG Source 是外部只读资料；公共记忆是用户或 Agent 在系统里留下、以后还会继续使用的信息。两者都会经过检索进入上下文，但写入和管理方式完全不同。

**与状态所有者的边界**：公共记忆不是 Session 状态，不改变「Session 唯一状态所有者」；它由 `modules/memory` 独占 `memory.db`，Agent 只读注入，写入需显式权限或审批。

| 要求 | 说明 |
|---|---|
| 溯源 | 每条带 `source` / `author`(identity) / 时间 / `scope` / 版本，append-only 审计；不静默覆盖，冲突按版本与来源回溯 |
| 求交 | 读取按 `identity` / `scope` / 启用集过滤，不是所有 Agent 都能读全部；与两级启用集同一套求交规则 |
| 校验 | V3 先只允许用户手工创建，或 Agent 提议后由用户明确批准；verifier 在真实数据证明需要后再引入 |
| 可回放 | `Run.memory_refs` 记录该次注入了哪些公共/私有记忆条目，写入 checkpoint，保证回放结论一致（呼应 `operation_note` / `capability_snapshot`） |
| 可治理 | 可编辑、可回退、可查历史；记忆错了能定位到具体条目改，而不是整库清空 |

V3 先实现下面五个动作：

1. `propose`：用户手工创建，或 Agent 只能提出候选，不得自动写成事实；
2. `approve`：用户明确批准后才进入可检索状态；审批自动模式开启且命中 `auto_scope` 时由宿主自动批准并记审计；
3. `retrieve`：按 `scope` 检索，注入上限固定，实际使用版本写入 `Run.memory_refs`；
4. `supersede`：修改产生新版本，不覆盖旧值；
5. `revoke`：撤回后不再注入，但保留审计记录。

V3 scope 只做 `project` 与 `global`，每条必须包含 `source`、`author`、`created_at`、`version`、`status` 和可选 `expires_at`。自动提炼、Agent 私有长期记忆、冲突合并、遗忘评分、verifier 和批量治理按真实数据逐项后置。

OpenHarness 的 memory 模块可以参考：它区分 private、project、team 三种范围，记录来源、版本、过期时间和替代关系，也检查密钥与路径逃逸。其 `supersedes` 主要是 metadata，Dobby 必须自行实现查询过滤、撤回与冲突语义，不能假定上游已经强制替代。Dobby 使用 SQLite，不直接复用其 Markdown 存储。Goose 的结构化摘要与 OpenHarness 的 microcompact 值得参考；Goose 的 `remember/retrieve/remove` 接口没有 scope、版本和审批，因此不能直接作为 Dobby 的公共记忆方案。

### 能力资格与作用域

| 层级 | 谁决定 | 含义 |
|---|---|---|
| **全局启用集** | 用户 / 部署配置 | 哪些 Capability provider 被允许使用 |
| **Agent 启用集** | Agent 配置 | 该 Agent 能使用哪些 Capability |

一项能力只有同时满足全局设置、Agent 配置、provider 权限和安全策略，才能被调用；V4 远程入口再加入 Channel、Room identity 与 Session role 求交。任何一层都只能减少权限，不能增加权限。Run 还会记录候选、已展示、已选择和被排除的能力。外部能力的完整规则从 V2 实现；V0/V1 只有内置能力和本地 CLI 用户。

- 启用/停用是 Registry 的状态变更，daemon 不重启；已开始的 Run 使用冻结 snapshot；
- V2 Inspector 在任何外部 capability invocation 前检查能力是否 eligible、参数是否符合 contract，未启用即拒绝；V1 内置 route / Claim 走宿主既有校验链；
- 群聊场景中各 Agent 的有效能力集独立计算，用户分派任务也不能越权调用某 Agent 未启用的 Capability；
- 默认收窄：新建 Agent 不自动继承全部 Capability，显式声明才启用。

这套求交规则同时落实插件平级、能力选择和安全验收中的权限约束，也是插件启停后新 Run 能力即时收窄的依据。

### 自动扩展做到哪一步

| 层 | 内容 | 归属 |
|---|---|---|
| L0 | 手动装插件（一块板 + `plugin.yaml` + 契约测试） | **V2 目标**（插件与安全验收） |
| L1 | 按模板生成不可执行的插件骨架，跑契约测试后人工审批与显式提升 | 后置 |
| L2 | 从失败/成功轨迹沉淀 `SKILL.md` / recipe 声明式能力 | 后置 |
| L3 | 自动生成并编译 Go 插件（需构建隔离区，单独评审） | 后置 |
| L4 | 自改内核 | **明确排除** |

V2 只提供人工安装插件的注册、调用、停止、回滚与权限审批，L1–L3 均不实现。
