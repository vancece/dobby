# Otto · SPI 与插件协议

> Otto 文档集 · 索引见 [README.md](./README.md)

这篇记录跨进程插件真正需要遵守的协议，包括五份 schema、调用格式、进程生命周期和能力筛选规则。插件从 V1 开始实现；公共记忆从 V2 开始。安全规则见 [agent-security.md](./agent-security.md)，版本安排见 [agent-roadmap.md](./agent-roadmap.md)。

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
        { "id": "repo.search", "definition": "./capabilities/repo-search.json" },
        { "id": "repo.read", "definition": "./capabilities/repo-read.json" },
        { "id": "repo.troubleshoot", "definition": "./capabilities/repo-troubleshoot.json" }
      ],
      "extensions": [],
      "triggers": ["onRepoLoaded", "onSessionStart", "onMessage", "onCron"],
      "permissions": {
        "fs": ["read:<repo_root>"],
        "net": "none",
        "exec": "deny"
      },
      "configSchema": "repo.schema.json"
    },
    "activation": ["onRepoLoaded"],
    "timeout_ms": 5000
  }
```

字段来源：Goose `ExtensionConfig` 三型与 `available_tools` 白名单、Cursor/Agent Skills 的贡献点与渐进式披露、OpenHarness `plugin.json` 清单。`permissions` 必须编译为当前平台可验证的 enforcement plan；若声明所需等级高于当前 S0/S1/S2 能力，插件拒绝启动，不能把字符串声明当成已经隔离。

`plugin.schema.json` 定义协议字段，每个插件目录里的 `plugin.yaml` 填写实际值。宿主先用 schema 校验 yaml，再加载插件。Go 类型也从 schema 生成，避免手写结构与协议不一致。

`contributes.capabilities` 引用 Agent 可用的 `CapabilityDefinition`；`contributes.extensions` 声明 `channel`、`hook`、`model.provider`、`scheduler` 等宿主扩展点。二者共享插件生命周期，但只把前者放进 Capability Registry 和模型投影。

Contribution Registry 从 V1 起直接由已校验 manifest 建立，不另增 RPC；`capabilities/list` 用于核对插件运行时实际提供的 Agent Capability，结果必须是 manifest 声明的子集。

**动态加载字段**：`origin`（`human` / `generated`）、`provenance`（来源、生成者、父版本）与 `version` 一起构成**可追溯、可回滚**的基础；Registry 按 `origin` 过滤，生成物一律走审批链。V1 只存字段与执行审批，不实现自动生成。

### 2. `capability.schema.json` — Agent 能力定义

```json
{
  "id": "repo.search",
  "kind": "knowledge",
  "provider": "plugin:repo",
  "version": "0.1.0",
  "contract_version": "1.0",
  "discovery": {
    "title": "Search repository",
    "description": "Search indexed repository evidence for code and engineering rules.",
    "when_to_use": ["answering repository questions", "locating code or rules"],
    "when_not_to_use": ["changing files", "calling remote systems"],
    "tags": ["repo", "search", "evidence"]
  },
  "operations": {
    "search": {
      "input_schema": {
        "type": "object",
        "properties": { "query": { "type": "string", "minLength": 1 } },
        "required": ["query"],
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

### 插件安装与注册流程

```
轨迹/人工提交 → 声明式产物 → tests/spi 契约测试 → 策略门 → 人工审批
  → Capability / Contribution Registry 注册 → 激活事件拉起 stdio 进程 → 新 Run 生效
  → 轨迹回流（run.metrics）
```

| 要求 | 说明 |
|---|---|
| daemon 不重启 / 不重编译 | 注册表运行时可注册、可注销；贡献点与注册能力一致 |
| 权限即时生效 | manifest 编译为 enforcement plan；平台达不到所需 S0/S1/S2 时拒绝启动 |
| 失败隔离与回滚 | 插件崩溃不影响其他板；按 `version` / `origin` 一键回滚 |
| 内核只读 | 只能经 `spi/` 改注册表；生成物按不可信输入处理，审批门不可跳过 |
| 声明式优先 | `plugin.yaml` / `SKILL.md` / recipe YAML 是纯数据热加载，无需编译器，与轻量预算相容 |

**后置**：产物沉淀（L2）、自动生成并编译插件（L3）不进 V1；**自改内核（L4）明确排除**。

### V1 RPC 范围

V1 只实现下面五个 JSON-RPC 方法。先满足本地插件需要，不把 plugin host 做成一套分布式系统：

| 方法 | 语义 |
|---|---|
| `initialize` | 交换 SPI 版本、插件版本、manifest 哈希和宿主支持能力；不兼容即拒绝启动 |
| `capabilities/list` | 返回实际注册能力，必须是 manifest 声明的子集 |
| `capability/invoke` | 一次有界请求/响应；宿主限制并发数、响应字节数和 deadline |
| `capability/cancel` | 尽力取消指定 invocation；超过 grace period 后宿主终止插件进程 |
| `shutdown` | 请求插件清理退出；超时后强杀 |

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
  "input": { "query": "why did the PR gate fail?" },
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

宿主负责 deadline、取消、审批后的首次执行和跨插件重试策略；插件只可在同一次 invocation 内重试明确幂等的内部瞬时错误。所有 invocation 都写入 Run，包括被拒绝、取消和校验失败的调用。

执行状态与验证状态分开记录：`execution_status = ok | error | denied | cancelled`，`verification_status = verified | unverified | failed`。插件返回 `ok` 只代表执行完成；宿主仍必须验证 output schema、postcondition 和 evidence。`unverified` 结果可以作为带警告的中间证据，但不能直接支撑最终确定性结论；`failed` 触发 fallback、换能力或明确拒答。

#### Registry 到模型的能力投影

每个 Run 开始时，宿主从 Registry 中筛出本轮可以让模型看到的能力：

1. 先计算完整 eligible set；V1 的单 CLI principal 下，Channel 与 Session role 求交退化为固定本地身份，但仍写入 snapshot；
2. 按用户意图从 discovery metadata 检索候选，确定性排序并限制候选数与 token；
3. `knowledge` 投影为宿主检索入口，`tool` 投影为带 JSON Schema 的模型工具；
4. `skill` 常驻时只投影 name + description，选中后加载正文；资源文件按 Skill 引用继续展开；
5. Extension Contribution 和 Agent 配置永不直接投影给模型；
6. 同名能力以完整 `provider/id@version` 区分；默认实现由 Agent 配置决定，不允许按注册顺序抢占；
7. Run 记录 eligible、candidate、disclosed、selected 与 rejected reason，便于评测工具选对率。

#### 与 MCP 的关系

Otto SPI 不等同于 MCP，`agentd` 也不是 MCP server。MCP 主要定义模型与工具之间的调用方式；Otto SPI 定义宿主与插件之间的管理协议，并额外处理插件版本、manifest 哈希、安全等级和审批。

MCP server 可以包装成一种 `tool` 插件接入 Otto。只有 Capability Registry 中允许模型看到的部分，才会进一步变成模型工具或 Skill。

进程退出就是 V1 的健康信号；不实现独立心跳。崩溃后本次调用失败并记录审计，不自动重启，下一次显式调用可重新拉起。V1 不实现协议级流式传输、复杂背压、远程 HTTP 插件、自动重试、热升级迁移或通用资源调度；这些能力只有出现真实场景后才进入后续版本。

`initialize` 请求固定包含宿主 SPI 版本范围、支持的 capability contract 版本、平台与 S0/S1/S2 探测结果、最大消息字节数和可用 feature flags；响应包含插件版本、manifest 哈希、要求的版本范围和 feature flags。版本无交集、哈希不匹配或安全等级不足时返回稳定错误码并终止进程。协商结果写入 `Run.capability_snapshot`，不能只存在内存中。

### 3. `agent.schema.json` — Agent 配置（一等概念）

```json
{
  "id": "troubleshooter",
  "version": "0.1.0",
  "model": { "provider": "cloud", "name": "..." },
  "capabilities": ["repo.search", "repo.read", "repo.troubleshoot"],
  "context": { "memory": "session_only", "system": "..." },
  "policy_ref": "default",
  "budget": { "max_steps": 25, "max_tokens": 32000 }
}
```

Agent 是**可复用配置，不是 Capability、进程或状态所有者**；`capabilities` 与全局启用集求交得到有效能力集（见本文件「启用集与作用域」），`model` 交由统一模型网关选择 provider，`context` 决定该 Agent 的上下文与记忆策略。

Session 创建时固定 `agent_id@version`。Run 开始时计算并保存不可变的 `capability_snapshot`；运行中的 Registry、Agent 或 policy 变化不影响当前 Run。Session 恢复默认继续使用原版本，升级必须显式 `migrate` 并记录前后版本。

### 4. `message.schema.json` — 统一 Message

```json
{
  "id": "msg_...",
  "session_id": "sess_...",
  "identity": { "user_id": "...", "channel": "cli", "principal": "user" },
  "trace_id": "tr_...",
  "role": "user",
  "parts": [{ "type": "text", "content": "..." }],
  "created_at": "RFC3339",
  "metadata": { "operation_note": { "compaction": "v1", "skill_used": "..." } }
}
```

V0 的 `parts` 只实现 `text`；新增图片和文件时通过 schema 小版本增加对应 variant。`session_key` 由 `channel + chat_id` 派生；`identity` 贯穿 trace 与权限求交。

### 5. `run.schema.json` — Run / Turn / 治理字段

```json
{
  "run_id": "run_...",
  "session_id": "sess_...",
  "agent": { "id": "troubleshooter", "version": "0.1.0" },
  "trace_id": "tr_...",
  "turn_index": 0,
  "budget": { "max_steps": 25, "max_tokens": 32000, "max_duration_ms": 120000, "max_escalations": 3 },
  "state_ref": "checkpoint:...",
  "capability_snapshot": {
    "eligible": ["repo.search@0.1.0", "repo.read@0.1.0"],
    "disclosed": ["repo.search@0.1.0"],
    "selected": ["repo.search@0.1.0"],
    "rejected": [],
    "definitions_hash": "sha256:..."
  },
  "memory_refs": ["public:mem_...@v2"],
  "invocations": ["inv_..."],
  "evidence_refs": ["evidence_..."],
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

V0 只保存 Agent/模型/提示版本、repo invocation 与 evidence；V1 补齐 `trace_id`、预算、能力候选/披露/选择快照、插件与协商哈希、策略版本；V2 加 `memory_refs`。本地模式只有一个 principal；远程身份隔离随 V3 远程入口进入。

### CLI 状态栏

状态栏就是 CLI 底部的一行只读信息。它直接读取 Run 已有的 budget、metrics、capability snapshot、memory refs 和安全等级，不单独建表，也不保存第二份状态。

V0 最小状态行只显示当前模型、Session、`steps` 与 token 用量；V1 增加有效能力集、安全等级和在跑插件；V2 再显示审批模式。状态增量走本地 SSE，按整秒边界节流刷新，避免每次消息更新都重渲染同一文案。

**V0 不做**：自定义 `statusLine` 外部脚本命令、ANSI 主题定制、仪表盘和客户端状态栏。

状态栏本身只方便人查看。后续可以把同一份预算信息放进模型上下文，提醒模型在剩余步骤不多时减少探索、尽快收尾。CLI 和模型必须读取同一份数据，不能各算一套。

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
| 校验 | V2 先只允许用户手工创建，或 Agent 提议后由用户明确批准；verifier 在真实数据证明需要后再引入 |
| 可回放 | `Run.memory_refs` 记录该次注入了哪些公共/私有记忆条目，写入 checkpoint，保证回放结论一致（呼应 `operation_note` / `capability_snapshot`） |
| 可治理 | 可编辑、可回退、可查历史；记忆错了能定位到具体条目改，而不是整库清空 |

V2 先实现下面五个动作：

1. `propose`：用户手工创建，或 Agent 只能提出候选，不得自动写成事实；
2. `approve`：用户明确批准后才进入可检索状态；审批自动模式开启且命中 `auto_scope` 时由宿主自动批准并记审计；
3. `retrieve`：按 `scope` 检索，注入上限固定，实际使用版本写入 `Run.memory_refs`；
4. `supersede`：修改产生新版本，不覆盖旧值；
5. `revoke`：撤回后不再注入，但保留审计记录。

V2 scope 只做 `project` 与 `global`，每条必须包含 `source`、`author`、`created_at`、`version`、`status` 和可选 `expires_at`。自动提炼、Agent 私有长期记忆、冲突合并、遗忘评分、verifier 和批量治理按真实数据逐项后置。

OpenHarness 的 memory 模块可以参考：它区分 private、project、team 三种范围，记录来源、版本、过期时间和替代关系，也检查密钥与路径逃逸。Otto 借鉴这些字段和治理规则，但使用 SQLite，不直接复用其 Markdown 存储。Goose 的结构化摘要和渐进丢弃工具响应也值得参考；它的 `remember/retrieve/remove` 接口没有 scope、版本和审批，因此不能直接作为 Otto 的公共记忆方案。

### 能力资格与作用域

| 层级 | 谁决定 | 含义 |
|---|---|---|
| **全局启用集** | 用户 / 部署配置 | 哪些 Capability provider 被允许使用 |
| **Agent 启用集** | Agent 配置 | 该 Agent 能使用哪些 Capability |

一项能力只有同时满足全局设置、Agent 配置、provider 权限、Channel 范围、Session 角色和安全策略，才能被调用。任何一层都只能减少权限，不能增加权限。Run 还会记录候选、已展示、已选择和被排除的能力。完整规则从 V1 实现；V0 只有固定 Agent、内置 repo Knowledge 和本地 CLI 用户。

- 启用/停用是 Registry 的状态变更，daemon 不重启；已开始的 Run 使用冻结 snapshot；
- Inspector 在任何 invocation 前检查能力是否 eligible、参数是否符合 contract，未启用即拒绝；
- 群聊场景中各 Agent 的有效能力集独立计算，用户分派任务也不能越权调用某 Agent 未启用的 Capability；
- 默认收窄：新建 Agent 不自动继承全部 Capability，显式声明才启用。

这套求交规则同时落实插件平级、能力选择和安全验收中的权限约束，也是插件启停后新 Run 能力即时收窄的依据。

### 自动扩展做到哪一步

| 层 | 内容 | 归属 |
|---|---|---|
| L0 | 手动装插件（一块板 + `plugin.yaml` + 契约测试） | **V1 目标**（插件与安全验收） |
| L1 | 按模板生成插件骨架，跑契约测试后人工审批 | 后置 |
| L2 | 从失败/成功轨迹沉淀 `SKILL.md` / recipe 声明式能力 | 后置 |
| L3 | 自动生成并编译 Go 插件（需构建隔离区，单独评审） | 后置 |
| L4 | 自改内核 | **明确排除** |

V1 只提供人工安装插件的注册、调用、停止、回滚与权限审批，L1–L3 均不实现。
