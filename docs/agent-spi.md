# Otto · SPI 与插件协议

> Otto 文档集 · 索引见 [README.md](./README.md)

五份 schema、能力投影、调用信封、动态加载、plugin host 协议上限、状态栏、记忆分层、启用集、自我迭代分层；安全审批相关见 [agent-security.md](./agent-security.md)。

## 一、SPI 五份 schema（字段草案）

### 1. `plugin.schema.json` — 插槽协议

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

**清单与 schema 的关系**：`plugin.schema.json` 是 `spi/` 里的**协议定义**（唯一真源），每个插件目录下的 `plugin.yaml` 是它的**实例清单**，字段按 schema 校验；生成 Go 类型只从 schema 出发，不解析各个 yaml。

`contributes.capabilities` 引用 Agent 可用的 `CapabilityDefinition`；`contributes.extensions` 声明 `channel`、`hook`、`model.provider`、`scheduler` 等宿主扩展点。二者共享插件生命周期，但只把前者放进 Capability Registry 和模型投影。

Contribution Registry 直接由已校验 manifest 建立，不增加 V0 RPC；`capabilities/list` 用于核对插件运行时实际提供的 Agent Capability，结果必须是 manifest 声明的子集。

**动态加载字段**：`origin`（`human` / `generated`）、`provenance`（来源、生成者、父版本）与 `version` 一起构成**可追溯、可回滚**的基础；Registry 按 `origin` 过滤，生成物一律走审批链。V0 只存字段与执行审批，不实现自动生成。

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

### 动态加载与自我扩展（内核基础能力）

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

**后置**：产物沉淀（L2）、自动生成并编译插件（L3）不进 V0；**自改内核（L4）明确排除**。
### V0 plugin host 协议上限

V0 只实现以下 JSON-RPC 方法，避免先把 plugin host 做成完整分布式运行时：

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

宿主每个 Run 按 [agent-capability.md](./agent-capability.md) 的十步生命周期生成模型可见面：

1. 先计算完整 eligible set；V0 的单 CLI principal 下，Channel 与 Session role 求交退化为固定本地身份，但仍写入 snapshot；
2. 按用户意图从 discovery metadata 检索候选，确定性排序并限制候选数与 token；
3. `knowledge` 投影为宿主检索入口，`tool` 投影为带 JSON Schema 的模型工具；
4. `skill` 常驻时只投影 name + description，选中后加载正文；资源文件按 Skill 引用继续展开；
5. Extension Contribution 和 Agent 配置永不直接投影给模型；
6. 同名能力以完整 `provider/id@version` 区分；默认实现由 Agent 配置决定，不允许按注册顺序抢占；
7. Run 记录 eligible、candidate、disclosed、selected 与 rejected reason，便于评测工具选对率。

**与 MCP 的关系**：这里用的是 Otto 自有的版本化 SPI + 上述五个 JSON-RPC 方法，**不是 MCP 协议**，也不把 `agentd` 做成 MCP server。MCP 是「模型 ↔ 工具」协议，Otto SPI 是「宿主 ↔ 插件」协议，同时承载 Agent Capability 与宿主 Extension Contribution，并额外携带 manifest 哈希、enforcement plan、S0/S1/S2 等级探测与审批链；只有 Capability Registry 中的模型可见子集会投影成工具或技能。MCP server 可作为 `tool` 插件被封装进来；完整 MCP 适配属 V1。

进程退出就是 V0 的健康信号；不实现独立心跳。崩溃后本次调用失败并记录审计，不自动重启，下一次显式调用可重新拉起。V0 不实现协议级流式传输、复杂背压、远程 HTTP 插件、自动重试、热升级迁移或通用资源调度；这些能力只有出现真实场景后才进入 V1。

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

V0 实现完成一次 Run 回放所必需的字段：`trace_id`、预算、Agent 版本、能力候选/披露/选择快照、`memory_refs`、模型参数、提示版本、插件与协商哈希、策略版本、invocation 和 evidence。本地模式只有一个 principal；远程身份隔离随远程入口一起进入 V1。
### 状态栏与状态投影

状态栏是 `channels/cli` 的**只读状态投影**（CLI 底部一行），数据源使用 `run.schema.json` 规划的 `budget` / `metrics` / `capability_snapshot` / `memory_refs` / `decision.security_level` / replay 版本 —— 不新增状态所有者，不新建表，也不写进 `otto.db` 之外的存储。

V0 最小状态行显示：当前模型、Session、有效能力集、S0/S1/S2 等级、`steps` 与 token 用量、审批模式（`manual` / `auto`）、在跑的插件。状态增量走规划中的 `gateway` SSE，按整秒边界节流刷新，避免每次消息更新都重渲染同一文案。

**V0 不做**：自定义 `statusLine` 外部脚本命令（会引入 shell 与供应链风险，与「V0 不暴露任意 shell」冲突）、ANSI 主题定制、仪表盘（随结构化日志系统后置）、客户端状态栏（客户端本身后置）。

**对 Agent 能力的真实提升不在状态栏本身**：状态栏只是给人看；把同一份状态投影做成 **turn-budget 提示注入上下文**（[agent-references.md](./agent-references.md) D 节「V1 再取」，借鉴 Goose `moim.rs`），让模型在预算偏低时减少探索、批量调用、聚焦收尾，才是对能力的提升。两者共用一份只读投影，避免 UI 与提示各算一套口径。
### 记忆分层与公共记忆

| 层 | 范围 | 谁写 | 例子 |
|---|---|---|---|
| 会话上下文 | 单 Session | Turn 循环自动 | 稳定 / 任务 / 证据三层 |
| Agent 私有记忆 | 单 Agent、跨会话 | 该 Agent（受控） | 偏好、习惯、该 Agent 的排查结论 |
| **公共记忆** | 全局，跨会话 / 跨 Agent 共享 | 受控写入 + 校验/审批 | 环境事实、项目约定、领域知识、已确认结论 |

**与 RAG 的区别**：RAG Source 是外部只读语料；公共记忆是系统内沉淀的**可写知识资产**，两者都通过检索注入上下文，但写入路径完全不同。

**与状态所有者的边界**：公共记忆不是 Session 状态，不改变「Session 唯一状态所有者」；它由 `modules/memory` 独占 `memory.db`，Agent 只读注入，写入需显式权限或审批。

| 要求 | 说明 |
|---|---|
| 溯源 | 每条带 `source` / `author`(identity) / 时间 / `scope` / 版本，append-only 审计；不静默覆盖，冲突按版本与来源回溯 |
| 求交 | 读取按 `identity` / `scope` / 启用集过滤，不是所有 Agent 都能读全部；与两级启用集同一套求交规则 |
| 校验 | V0 只允许用户手工创建，或 Agent 提议后由用户明确批准；V1 再引入 verifier |
| 可回放 | `Run.memory_refs` 记录该次注入了哪些公共/私有记忆条目，写入 checkpoint，保证回放结论一致（呼应 `operation_note` / `capability_snapshot`） |
| 可治理 | 可编辑、可回退、可查历史；记忆错了能定位到具体条目改，而不是整库清空 |

V0 实现**最小公共记忆闭环**：

1. `propose`：用户手工创建，或 Agent 只能提出候选，不得自动写成事实；
2. `approve`：用户明确批准后才进入可检索状态；审批自动模式开启且命中 `auto_scope` 时由宿主自动批准并记审计；
3. `retrieve`：按 `scope` 检索，注入上限固定，实际使用版本写入 `Run.memory_refs`；
4. `supersede`：修改产生新版本，不覆盖旧值；
5. `revoke`：撤回后不再注入，但保留审计记录。

V0 scope 只做 `project` 与 `global`，每条必须包含 `source`、`author`、`created_at`、`version`、`status` 和可选 `expires_at`。自动提炼、Agent 私有长期记忆、冲突合并、遗忘评分、verifier 和批量治理进入 V1。

**可参考实现（本地源码核实）**：OpenHarness `memory/` 共 13 个文件 / 1,564 行，`schema.py` 定义 `MemoryScope = private/project/team` 与 `MemoryType = user/feedback/project/reference`，frontmatter 带 `source / signature / created_at / updated_at / ttl_days / supersedes / tags`；`team.py` 是共享 vault，含六条密钥规则扫描与路径穿越/symlink 逃逸校验；`agent.py` 是 Agent 私有 vault；`relevance.py` 做注入选择（默认最多 5 条）与 freshness；`usage.py` 记 recalled 条目并按 60 天未用清理。**抄字段语义与规则，不抄 Markdown 文件存储**（Otto 用 SQLite）。Goose 侧可参考 `oi-kit-context-management` 的结构化摘要（`StructuredSummary` 九类字段、从中间往外渐进丢弃 tool response）与 `goose-mcp/memory` 的最小 category 接口；其 `remember/retrieve/remove` 三工具没有 scope、版本与审批，不作为公共记忆治理范本。
### 启用集与作用域（两级求交）

| 层级 | 谁决定 | 含义 |
|---|---|---|
| **全局启用集** | 用户 / 部署配置 | 哪些 Capability provider 被允许使用 |
| **Agent 启用集** | Agent 配置 | 该 Agent 能使用哪些 Capability |

**eligible set = 全局启用集 ∩ Agent 启用集 ∩ provider permissions ∩ Channel scope ∩ Session role ∩ Policy**，只收窄不放大；Run 进一步记录 candidate / disclosed / selected / rejected。V0 的本地 CLI 只有一个 principal，Channel scope 与 Session role 退化为固定值，但仍进入 snapshot，不能从公式和测试中删除。

- 启用/停用是 Registry 的状态变更，daemon 不重启；已开始的 Run 使用冻结 snapshot；
- Inspector 在任何 invocation 前检查能力是否 eligible、参数是否符合 contract，未启用即拒绝；
- 群聊场景中各 Agent 的有效能力集独立计算，用户分派任务也不能越权调用某 Agent 未启用的 Capability；
- 默认收窄：新建 Agent 不自动继承全部 Capability，显式声明才启用。

这套求交规则同时落实插件平级、能力选择和安全验收中的权限约束，也是插件启停后新 Run 能力即时收窄的依据。
### 自我迭代分层（完整口径）

| 层 | 内容 | 归属 |
|---|---|---|
| L0 | 手动装插件（一块板 + `plugin.yaml` + 契约测试） | **V0 目标**（插件与安全验收） |
| L1 | 按模板生成插件骨架，跑契约测试后人工审批 | 后置 |
| L2 | 从失败/成功轨迹沉淀 `SKILL.md` / recipe 声明式能力 | 后置 |
| L3 | 自动生成并编译 Go 插件（需构建隔离区，单独评审） | 后置 |
| L4 | 自改内核 | **明确排除** |

V0 只提供人工安装插件的注册、调用、停止、回滚与权限审批，L1–L3 均不实现。
