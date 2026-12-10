# Dobby · 运行时契约

> Dobby 文档集 · 索引见 [README.md](./README.md)

这篇定义 Session / Run 的状态、历史提交点、取消语义、artifact、仓库 owner 路由和证据判定。它约束 `core/loop.go`、`core/session.go`、`core/store.go` 与 repo provider，避免模型 SDK、插件和 SQLite 分别维护一套互相冲突的状态。

## 一、状态所有权

Dobby 只有一份持久化事实：`agentd` 写入 `dobby.db` 的 Session、Message、Run、Invocation、Evidence 和 Artifact metadata。模型 provider 的流、插件响应和 SSE 都是输入或投影，不是第二份历史。

| 状态 | 唯一所有者 | 其他组件如何使用 |
|---|---|---|
| Session、Message、Run、Invocation | `agentd` 的 Session writer | 模型网关、插件和客户端只能提交事件或读取投影 |
| repo 索引与 generation | repo provider | Run 复制实际使用的 evidence，不直接查询索引库 |
| 公共记忆 | V3 `modules/memory` | 通过受控接口注入，Session 不直接打开 `memory.db` |
| artifact 文件与 metadata | `agentd` artifact store | capability 只提交内容或临时流，客户端按 `artifact_id` 读取 |

每个 Session 同时最多一个 active Run。一个 Session writer 串行处理 admission、消息提交、invocation finalization 和 Run 终态；不能由模型回调、插件线程或 SSE handler 直接写历史。

### Run 内 transcript

Message 只保存用户输入和最终对用户可见的 assistant 回答。Run 内的多步过程保存在有序 Invocation 中：

```text
Invocation {
  invocation_id, run_id, attempt, seq,
  kind: model | capability,
  capability_id?, request_ref, response_ref,
  execution_status, delivery_status, verification_status
}
```

`seq` 在同一 Run 内单调递增并由 Session writer 分配。模型的 tool call 是 model Invocation 的 response item；对应 capability 结果是下一条 Invocation。`core/context` 只能按 `Message + 按 seq 排序的 Invocation` 确定性重建 provider history，不能依赖模型 SDK 的内存 session。

预算统一使用：

- `max_steps`：每完成一次 model 或 capability Invocation 加一；
- `max_model_turns`：每开始一次逻辑 model Invocation 加一；
- `max_capability_calls`：每开始一次 capability Invocation 加一；
- host-only route 记入 capability calls 和总 steps，但不计模型 Tool 选择次数。

`max_turns` 不再作为另一套字段。中间自然语言草稿默认不持久化；若 provider response 含后续上下文需要的 reasoning 以外内容，保存结构化 response item 或 artifact ref，不保存隐藏思维链。

## 二、Run 状态机

### 持久化状态

| 状态 | 含义 | 是否终态 |
|---|---|---|
| `preparing` | 用户输入已准入，正在冻结 Agent、模型、Rule、能力、repo readiness 与可选 generation | 否 |
| `running` | 可以继续模型推理、能力选择或结果验证 | 否 |
| `waiting` | 等待外部结果；用 `wait_reason` 区分 `model` / `capability` / `approval` / `delegate` | 否 |
| `cancelling` | 已接受取消请求，停止新工作并等待在途调用完成或超时 | 否 |
| `completed` | 最终回答和 Run 终态已原子提交 | 是 |
| `failed` | 发生不可恢复错误，失败原因已提交 | 是 |
| `cancelled` | 取消收敛完成，已记录在途调用的最终事实 | 是 |
| `interrupted` | daemon 异常退出或升级时留下的非活跃持久态；V0/V1 不提供恢复，V2 可显式恢复为新 attempt | 非 active；V2 起可恢复 |

`waiting` 是持久化事实，UI 可把不同 `wait_reason` 投影成“正在思考”“正在检索”或“等待批准”。UI 文案不得反向成为 Run 状态。

合法迁移如下：

```text
preparing → running | cancelling | failed | interrupted
running   → waiting | cancelling | completed | failed | interrupted
waiting   → running | cancelling | failed | interrupted
cancelling → cancelled | completed | failed | interrupted
interrupted → preparing   # V2 显式恢复，attempt 递增
```

`interrupted → preparing` 只属于 V2+ 的 resume admission，V0/V1 禁止该边。`completed`、`failed` 和 `cancelled` 不可再迁移；`interrupted` 只有用户或宿主显式恢复时才能进入新的 `preparing` attempt。取消只表示停止意图：如果最终回答已在取消请求前提交，Run 仍是 `completed`；如果副作用已提交但回答未提交，先对账 invocation，再进入 `cancelled` 或 `failed`。

- `preparing → running` 发生在 Agent、Model、Capability、repo readiness、可选 generation 与根 Rule 策略冻结并提交后；没有 committed generation 时固定为 `ready_degraded` 并使用 live fallback，不能等待后台索引。子目录 Rule 随 read 或 V1 route 命中路径确定性追加并记录；
- `waiting → running` 表示外部结果或审批已提交，必须回到 `running` 完成验证后才能进入终态；
- Inspector 的 `RequireApproval` 对应 `running → waiting(wait_reason=approval) → running`；
- 同步 Delegate 执行期间父 Run 为 `waiting(wait_reason=delegate)`，Child Run 使用自己的状态机。

### attempt 与迟到结果

`run_id` 表示逻辑 Run，`attempt` 表示该 Run 的执行世代。每个异步调用都捕获：

```text
(session_id, run_id, attempt, invocation_id)
```

写回前必须比较当前 active owner；不匹配的回调不进入 Invocation 结果，而是追加 `discarded_callback` 审计，`discard_reason=stale_owner`。审计至少记录 callback 的 run/attempt/invocation、当前 owner 和到达时间；它不能追加 Message、覆盖 Invocation、改变 Run 状态或清除新的 active Run。Evidence 判定中的 `stale` 专指证据过期，与这里的 callback 丢弃不同。

- 所有版本启动时都先做恢复对账：在一个事务中把遗留非终态 Run 置为 `interrupted`、把其 `registered/running` Invocation 收敛为 `unknown` 或确定的 `cancelled`、清空对应 Session 的 `active_run_id` / `active_attempt`，并记录原状态；崩溃恢复不伪造一条正常状态迁移；
- V0 的 `attempt` 固定为 `1`，不提供 resume API；
- V2 默认仍不自动续跑；只有存在合法 checkpoint 且用户或宿主显式请求 resume 时，才恢复同一逻辑 Run；
- V2 从 checkpoint 恢复同一逻辑 Run 时递增 `attempt`，旧 attempt 的回调全部失效；
- Delegate 还要同时核对父 Run attempt 与 `delegate_invocation_id`。

模型与 capability 回调使用同一 owner guard。状态更新使用 compare-and-swap 语义，例如只允许当前 `(run_id, attempt, status)` 的 owner 提交下一状态，不能用无条件 `UPDATE`。

## 三、admission 与历史唯一提交点

### 新用户输入准入

Session writer 在一个 SQLite 事务中完成：

1. 检查 Session 没有 active Run；并发请求按接口契约排队或拒绝，排队阶段不创建 Run、不占 active owner；
2. 提交用户 Message；
3. 创建新的 `run_id` 和 `preparing` Run，写入 `attempt=1`；
4. 设置 Session 的 `active_run_id` / `active_attempt`。

事务失败时四项都不生效。事务提交后先完成 `preparing → running` 的冻结：V0 不等待索引即可进入首个模型调用；V1 先固定执行本 turn 的宿主 `repo.route`，首个模型调用只能在 route 结果和适用子目录 Rule 提交后开始。

### V2 显式恢复准入

resume 不创建新的用户 Message，也不创建新的 `run_id`。Session writer 在一个事务中：

1. 确认 Run 处于 `interrupted`、checkpoint 完整且 Session 当前没有 active Run；
2. 将 `attempt` 递增，状态改为 `preparing`；
3. 设置 Session 的 active owner；
4. 记录 resume 来源与 checkpoint hash。

事务提交后才重建 Operation 状态。旧 attempt 的内存回调即使迟到，也只能进入 `discarded_callback` 审计。

### Gateway 准入与幂等

V0 本地 API 固定为 `/v1`，CLI 也走同一 HTTP API，不另写一套进程内 admission 路径：

- `POST /v1/sessions/{session_id}/runs` 必须携带 `client_request_id`；
- `(session_id, client_request_id)` 建唯一约束；重复请求返回同一 `run_id`，不能重复提交 Message 或扣费；
- V0 不实现消息队列；Session 已有 active Run 时返回稳定 `session_busy`（HTTP 409），客户端可在终态后重试；
- cancel 已完成 Run 时返回当前终态并追加 no-op audit，不回滚结果；
- `GET /v1/runs/{run_id}` 返回 SQLite 投影；SSE 断线重连先发送最新 snapshot，再继续 live events，不承诺补发全部 token delta；
- `run.status`、`message.final`、审批和错误事件不节流；状态栏/进度事件可以节流；
- 每个事件带 `run_id`、`attempt` 和单调 `seq`。SSE 不是历史真源。

本地绑定、认证和 principal 规则见 [安全与审批](./agent-security.md)。

### 模型 Invocation

每次 provider 调用先登记逻辑 `model_invocation_id`，Run 在等待 provider 时使用 `waiting(wait_reason=model)`；首个合法 delta 到达后可投影为 running UI，但持久状态保持 `waiting`，直到 finalization 后回到 `running`。

provider 内部重试属于同一逻辑 Invocation，另记递增 `provider_attempt`：

- 只允许在尚未收到任何模型 delta 时自动重试瞬时错误；
- 收到首个 delta 后失败，不自动新开模型调用，避免重复 tool call 或最终回答；
- complete/error/cancel 都经 Session writer 和 owner CAS；
- 取消或旧 attempt 的迟到 chunk/EOF 进入 `discarded_callback`，不能提交最终 Message。

### 流与历史

- token delta、进度和临时状态只通过 SSE 投影，不逐 token 写 Message；
- assistant 最终 Message 只由 Session writer 提交一次；
- Run 终态、最终 Message 和清除 active owner 必须在同一事务以 CAS 提交；
- Invocation 在执行前先登记，执行后由 finalization 边界提交结果；
- checkpoint 只引用已提交历史及 Operation 状态，不保存第二份 Message 历史；
- 模型 SDK 的 session/history 只能作为调用缓存，重启和回放一律以 `dobby.db` 为准。

Invocation finalization 先单独提交真实执行结果，再由 Session writer CAS 推进 `waiting → running`。把结果组装进下一次 model Invocation request 前，才将 `delivery_status` 置为 `delivered`；发送 SSE 不算交付给模型。

取消请求与最终完成竞争时，先成功提交终态 CAS 的一方获得所有权。已经 `completed` 的 Run 收到 cancel 只写 no-op audit；已经进入 `cancelling` 但最终 Message 在取消前完成提交准备时，Session writer 可按已核验事实收敛为 `completed`。

## 四、取消与副作用对账

Invocation 的“动作是否发生”和“结果是否已交给模型”是两件事，分别记录：

| 字段 | 取值 |
|---|---|
| `execution_status` | `registered` / `running` / `ok` / `error` / `denied` / `cancelled` / `unknown` |
| `effect_status` | `none` / `not_started` / `committed` / `not_committed` / `unknown` |
| `delivery_status` | `not_delivered` / `delivered` / `reconciled` |
| `verification_status` | `pending` / `verified` / `unverified` / `failed` |

宿主执行边界产生 `ToolFinalization`：`invocation_id`、所属 attempt、最终 output 或错误、`execution_status`、`effect_status`、`delivery_status`、幂等键和完成时间；`verification_status` 由 Session writer 验证后填写。Session writer 是唯一消费者。

| 情况 | 历史处理 |
|---|---|
| 取消发生在执行前 | `execution_status=cancelled`、`effect_status=not_started`，不伪造工具结果 |
| 只读调用已完成，模型尚未收到 | `effect_status=none`；保存真实结果，Run 取消时把 delivery 标记 `reconciled` |
| 写操作已提交，流随后取消 | 必须记录 `execution_status=ok`、`effect_status=committed` 与真实 finalization，不能写成“用户中断所以未执行” |
| 宿主无法判断动作是否发生 | 标记 `execution_status/effect_status=unknown`，禁止自动重试非幂等操作，要求人工核对 |
| 旧 attempt 的结果迟到 | 追加 `discarded_callback(reason=stale_owner)` 审计，不得改变当前历史 |

V0 只有只读 repo Tool、没有副作用 Tool，但仍实现 invocation owner、取消和 stale-owner guard。

### V3 Effect 提交协议

V3 只允许接入同时支持稳定幂等键、执行 receipt 和按幂等键查询结果的 Effect provider。Session writer 在外部调用前持久化 `EffectIntent`：

```text
effect_id, invocation_id, idempotency_key UNIQUE,
provider/id@version, operation, input_hash, scope,
state: prepared | in_flight | committed | not_committed | unknown,
receipt_ref?, created_at, updated_at
```

提交顺序固定为：在 SQLite 写 `prepared` → CAS 为 `in_flight` → 携带同一幂等键调用 provider → 保存不可变 receipt 并提交 `committed` / `not_committed` → 生成 ToolFinalization。重试只能复用原 key，不能创建第二个 intent。

启动恢复时，`prepared` 可安全标记 `not_committed`；`in_flight` 必须用原 key 向 provider 查询：确认完成则保存 receipt 并标记 `committed`，确认未执行则标记 `not_committed`，无法确认则标记 `unknown` 并等待人工核对，禁止自动重试。没有幂等与查询能力的写操作不进入 V3 自动执行面，只能由用户在 Dobby 外完成。完成条件用 Effect 前崩溃、提交后回包前崩溃、重复回包和查询超时四类 fixture 验证。

## 五、Checkpoint 与审批恢复（V2）

V2 checkpoint 只保存 loop cursor，不复制 transcript：

```text
checkpoint_id, run_id, attempt, after_invocation_id,
loop_cursor, operation_notes_hash, capability_snapshot_hash, created_at
```

写入点为每次 Invocation finalization 后，以及进入 `waiting(approval|delegate)` 前。resume 时验证 Invocation 链、operation notes 和 capability snapshot hash；不匹配则拒绝恢复，保留 `interrupted`。

审批 ticket 持久化 `ticket_id, run_id, attempt, invocation_id, expires_at, status`。daemon 重启后旧 attempt 的 ticket 自动 `expired`；用户不能直接批准并复活旧 attempt。显式 resume 递增 attempt 后，宿主重新计算 policy，并在仍需批准时签发新 ticket。

## 六、Child Session（V2）

Delegate 创建的 Session 必须记录：

```text
session_id, kind=delegate_child, parent_session_id, root_session_id,
parent_run_id, delegate_invocation_id, retention_until
```

Child Session 有自己的 writer。子 Run 完成后只向父 writer 投递内部 `FinalizeDelegate` 事件，携带 `(parent_run_id, parent_attempt, delegate_invocation_id)`；只有父 writer 能提交父 Invocation 的 ResultEnvelope。V2 通过父 Run 的唯一 active delegate slot 保证最大并发为 1。

Child Session 默认随父 Session 保留用于审计，删除父 Session 时级联删除。V3 后台任务可配置更长 retention，但不能无限保留。Child artifact metadata 记录 `owner_session_id` 与 `root_trace_id`。

## 七、Artifact

大结果不直接进入模型上下文。任何 capability、Delegate 或运行时步骤超过 `model_inline_bytes` 时，写入 artifact store，只返回受控预览和引用。

Artifact metadata 至少包含：

```text
artifact_id, run_id, invocation_id, media_type, byte_size,
content_hash, storage_ref, preview, sensitivity, created_at, expires_at
```

V0 初始默认值：

- `model_inline_bytes = 16 KiB`；
- `preview_bytes = 4 KiB`；
- `artifact_max_bytes = 16 MiB`，超出时拒绝并返回稳定错误；
- 默认保留 7 天；作为最终答案依据的 evidence 至少复制 `evidence_id`、source URI、行范围、内容哈希、index generation 和不超过 `preview_bytes` 的必要摘录进 `dobby.db`，不依赖 artifact 永久存在。

这些值属于可测配置，不是 SPI 常量；修改后要跑大结果与上下文预算回归。回放和评测优先读取持久化 Evidence，artifact 只是可过期附件。

Artifact 使用两阶段写：先写临时文件并 fsync，同时插入 `status=pending` 的 metadata；再原子 rename 到最终路径，最后把 metadata 提交为 `ready`。只有 ready 且最终文件存在时才可读取。启动时清理孤儿临时文件，并把缺文件的 pending/ready 记录标记为 `broken`；已 rename 但尚未 ready 的文件可按内容哈希核对后完成提交。GC 删除文件后保留 metadata 并置 `status=expired`，读取时回落到 Evidence 摘录。

artifact 通过 `artifact_id` 读取，不向模型暴露宿主临时绝对路径。写入前执行大小限制、敏感信息扫描和 scope 校验；读取时再次按 Session identity 与 Run scope 授权。Child Run 的 artifact 只有出现在 ResultEnvelope `artifact_refs` 中，并通过相同 root trace、identity 与父 Run scope 校验后，父 Session 才能读取。

## 八、数据生命周期

- Session 删除使用可恢复 tombstone，而不是假装 SQLite 与文件系统可以原子提交：事务先把 Session/Child Session 标为 `deleting`、清除 active owner，并把所属 artifact 标为 `delete_pending`，此后 API 立即不可读；后台 worker 幂等删除文件，再在事务中级联 Message、Run、Invocation、Evidence、审批 ticket 和 artifact metadata，最后移除 Session tombstone；
- 启动时必须重扫 `deleting` Session 与 `delete_pending` artifact 并继续删除；找不到文件按已删除处理，发现无 metadata 的 artifact 文件按 owner sidecar / 路径索引隔离后删除并记审计；
- repo 卸载先进入 draining、停止新的 generation lease；等待在途 Run 收敛，或显式取消并完成对账后再删除 index。已有 Run 中复制的必要 evidence 随 Session 生命周期管理；
- Agent version migrate 只允许在没有 active Run、没有待 resume 的 `interrupted` Run 时执行；
- Session schema 预留可空 `branch_of_session_id`，V4 Room branch 继续遵守单写者；
- eval case 不是用户数据备份：只接受人工去敏并通过 scanner 的最小事实。

V0 的 SQLite 与 index 默认是明文文件，只依赖操作系统账户权限和磁盘加密；Dobby 不宣称应用层静态加密。数据目录 `0700`、数据库 `0600`，导出和备份由用户显式触发。删除无法替代未加密磁盘上的取证擦除，敏感场景必须使用 FileVault/LUKS 等卷加密。

## 九、仓库 owner 路由（V1）

V1 的 repo provider 提供 `repo.route`。宿主在每个新 turn 的 `running` 起点固定调用一次，不占用模型 Tool 步；它先判断问题应从哪个架构 owner 和权威入口开始，再决定搜索范围，不直接生成最终答案。route 必须在 `ready_degraded` 下通过 maintainer entry 和有界 live read 工作，不能等待 FTS。确定性 pipeline、owner registry、fallback 与 search operation 见 [仓库 Provider 契约](./agent-repo.md)。

输入包含问题文本，以及可选的 URL、文件路径、错误码和用户指定范围。输出至少包含：

```json
{
  "owner": { "id": "conversation-engine", "kind": "module" },
  "architecture_generation": "repo-index:42",
  "authoritative_entries": [
    { "source_uri": "repo://WORKBUDDY-TROUBLESHOOTING.md", "reason": "current troubleshooting entry" }
  ],
  "deprecated_or_compat_paths": [],
  "search_ops": [
    { "mode": "exact", "query": "ConversationEngine", "path_prefix": "packages/workbuddy-core" }
  ],
  "unresolved": [],
  "evidence": []
}
```

路由依据来自仓库内容和显式配置，不在内核写死 `genie` 名称。repo provider 为来源标注 `source_class`：

1. `runtime`：当前代码、路由、构建与生成配置；
2. `maintainer_entry`：维护者标记的当前架构或排障入口；
3. `scoped_rule`：适用于目标路径的工程约定；
4. `reference`：普通说明与专题资料；
5. `historical`：迁移记录、废弃路径与旧设计。

`source_class` 用于解释和排序，不取代证据核验。代码与文档冲突时，应报告冲突并优先核对当前可执行配置；不能因搜索排名较高就把历史文档当作现状。repo Rule 只约束行为，不参与安全授权。

`architecture_generation` 使用本次 route 所属的已提交 repo `index_generation`；`ready_degraded` 时可为空，同时记录 live content hash 与 readiness。若仓库另有架构版本，只作为 evidence metadata 返回。`source_class=scoped_rule` 是 route/evidence 的来源标签；同一文件若还要作为上下文 Rule 生效，必须另走 Rule scope、优先级与冲突装配链，不能因被检索到就自动获得指令权威。

## 十、claim、evidence 与拒答（V1）

最终回答中的可核验事实使用轻量 evidence graph，不引入图数据库：

```text
Claim → Evidence → source URI / line range / content hash / index generation
                 → governing Rule refs / invocation id
```

每条关键 Claim 保存 `claim_id`、文本、`evidence_refs` 和判定：

| 判定 | 含义 | 回答要求 |
|---|---|---|
| `supported` | 当前证据足够且可核对 | 可以确定表达 |
| `insufficient` | 没找到足够证据 | 明确说明未知，不猜测 |
| `conflicting` | 权威来源之间冲突 | 展示冲突和待确认项 |
| `stale` | 证据来自旧 generation、废弃路径或已变化内容 | 不作为当前结论依据 |
| `inaccessible` | 因 scope、权限或敏感信息规则无法读取 | 说明受限，不能伪装成“未找到” |

V0 不建立 Claim graph，但 Run 必须保存最小 `refusal_code`。V1 起最终 assistant Message 必须携带结构化 `claims[]`；展示层再渲染为自然语言。最终 verifier 至少检查：引用存在、行范围有效、live 内容哈希匹配、有 generation 时 generation 有效、Rule scope 正确，以及每条关键 Claim 是否有 `supported` evidence。没有 supported evidence 的关键 Claim 不得进入 `completed` 回答，只能映射为拒答。

`insufficient` 只有在相关 search mode 全部 `coverage=complete` 且未命中时才能映射为 `not_found`；任一相关 mode 为 partial/unavailable、limit-hit 或 deadline-hit 时必须映射为 `search_incomplete`，并保留 coverage reason。其他拒答码为 `conflicting`、`stale`、`inaccessible` 和 `out_of_scope`。`not_indexed/index_building/build_failed` 是 search mode 的 coverage reason，不单独伪装成最终 `not_found`。

## 十一、评测与回归

V0 用 5 个 smoke case 验证运行时、检索、引用和零容忍；V1 再加入 owner、Claim、拒答与 15–20 个真实 incident。case schema、防泄漏、可复现参数、指标和外部基线规则统一见 [评测与发布门](./agent-evaluation.md)。

## 十二、分期边界

| 版本 | 必须实现 |
|---|---|
| V0 | 状态机、Invocation transcript、gateway 幂等、`attempt=1` stale-owner guard、历史唯一提交点、只读取消对账、artifact、search/read、基础 Rule、引用与 5 个 smoke |
| V1 | owner registry、`repo.route`、结构化 Claim/verifier、15–20 incident 与 domain/generic 消融 |
| V2 | checkpoint 恢复、完整 capability snapshot、审批等待态、外部插件、Skill/Tool、只读 Delegate 与父子 owner 校验 |
| V3 | Effect finalization、幂等与 unknown 恢复、公共记忆、后台 Child Run、并行只读与 worktree 写隔离 |
| V4 | Room / Channel 身份映射和协作回放；继续复用同一 Run、Evidence 与 Artifact 语义 |
