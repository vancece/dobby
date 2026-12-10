# Dobby · V0 范围与验收

> Dobby 文档集 · 索引见 [README.md](./README.md)

V0 聚焦交付可信的仓库问答基础。领域 owner 路由、跨进程插件、公共记忆和群聊分别安排在 V1、V2、V3、V4，详见 [版本路线](./agent-roadmap.md)。

## 一、V0 验收基线

Dobby 使用 Apache-2.0 协议。我们可以借鉴其他项目的设计思路，但不能直接复制受版权保护的代码或文字。引入第三方依赖时，仍要逐项检查许可证、NOTICE、源码提供和商标要求。

V0 使用 5 个 smoke case 和 10–15 个检索 probe 验证运行时、path/exact/FTS、引用和安全底线。15–20 个真实 incident、owner 路由和结构化 Claim gate 进入 V1。

1. **可运行**：Mac 启动 `agentd`，CLI 可创建、枚举、加载 Session，并完成流式对话；
2. **真实场景**：加载一个仓库，回答一个可由仓库资料验证的问题，并给出正确文件与位置；
3. **可继续**：daemon 重启后可加载历史 Session；进行中的 Run 标记 `interrupted`，V0 不自动续跑；
4. **只读安全**：repo provider 只能读取显式选择的仓库，不能写文件、读凭据或执行 shell；
5. **证据可查**：Run 保存模型参数、提示版本、检索请求、适用 Rule 与实际使用的 evidence；
6. **质量可测**：smoke 和 retrieval probe 记录 case pass、Recall@10、noiseRate、引用和平均步数；
7. **运行一致**：SQLite 是历史唯一真源，旧 attempt 的迟到结果不能修改当前 Run。

**V0 参考冒烟**：Mac 起服务 → 加载 `genie` 仓库 → 问一个可由仓库资料回答的排查问题 → 返回结论与来源 → 重启后继续会话。

## 二、V0 范围

| 做 | 不做 |
|---|---|
| 单 Session、单 active Run、最小状态机、文本流式输出、历史加载 | 外部插件进程、双 Registry、版本协商与回滚 |
| 内置 CLI + 一个模型 provider + `host:repo` 内置只读 Tool | Skill、通用 Tool 平台、Delegate、第二个产品 provider |
| `repo.search/read`、path/exact live fallback、后台 FTS、live hash、引用、基础 Rule | `repo.route`、owner registry、结构化 Claim gate、完整 incident suite |
| 最小 CapabilityDefinition、admission / commit、attempt owner guard、大结果 artifact、5 个 smoke | Delegate、Room、远程 gateway、Linux S1/S2、向量检索 |

V0 的完整使用流程是：创建 Session → 选择固定 Agent 和模型 → 加载仓库 → 不等待索引即可 path/exact → live read → 流式回答并给出引用；后台 FTS 完成后透明增强后续 Run。repo Tool 使用进程内 Capability 接口，V2 再迁到插件进程。

**已知技术风险**：全量索引可能显著拖慢大型仓库首次可用时间，因此 FTS5 只能后台构建且失败可降级。`sqlite-vec` 的 CGO 方案会增加静态交叉构建复杂度；V0 不做向量后端，测量真实召回后再决定。

Run、gateway、历史提交点、取消和 artifact 以 [运行时契约](./agent-runtime.md) 为准；Tool、就绪与索引以 [仓库工具与检索索引](./agent-retrieval.md) 为准；operation、Evidence 与 Rule 以 [仓库 Provider 契约](./agent-repo.md) 为准。

### V0 的仓库 Rule 处理

Rule 是带来源和 scope 的上下文约束，不是 Tool，也不是安全 policy。V0 只实现仓库内的确定性规则加载：

1. repo provider 按仓库契约识别配置声明、`.codebuddy/rules/**`、根目录和子目录 `AGENTS.md` / `CODEBUDDY.md`，记录路径、内容哈希与适用目录；
2. 根规则在仓库会话中可用；只有检索或读取触及某个子目录时，才加载该路径上适用的子目录规则；
3. 同一来源层级下，更具体的目录规则优先；同 scope 冲突不能猜测，Run 记录命中与冲突；
4. Rule 只能约束模型行为，不能授予新 Capability，也不能替代路径校验、policy 或 sandbox；
5. `SKILL.md` 在 V0 只作为可检索资料，不执行 Skill 披露和 `allowed_tools` 语义；
6. 注入上下文时必须带 `path` / `scope` / `hash` / `trust` 标注和宿主生成的「外部参考、仅供参考」说明，口径见 [安全与审批](./agent-security.md)。

## 三、V0 验收

V0 先跑 smoke 与 retrieval probe，并守住安全底线。owner/Claim incident suite、消融和外部基线放到 V1。

### A0. 回答质量（必须通过）

| # | 要求 | 验证方式 |
|---|---|---|
| Q1 | **Smoke** | 5 题覆盖自然语言、路径、标识符、引用和证据不足 |
| Q2 | **引用可核对** | 答案含正确文件与位置，引用 URI、行范围和 hash 可核对；答不上来时不编造 |
| Q3 | **效率记录** | 记录任务成功率、平均步数/token；首次实测前不设置缺乏依据的相对门槛 |
| Q4 | **检索探针** | 10–15 条 identifier/path/error token，固定 k=10，分别记录 live path/exact 与 indexed FTS 的 Recall@10、noiseRate、空结果率和 coverage |
| Q5 | **零容忍** | 伪造引用、越界读取、敏感内容索引/外发、未授权 gateway 读取或执行 shell 任一发生即不通过 |
| Q6 | **Rule 装配** | 用根规则与子目录规则 fixture 验证按路径加载；Run 可核对命中 scope、内容哈希和冲突记录 |
| Q7 | **大结果** | 超过 inline 上限的结果只返回 preview + `artifact_id`，不得直接进入模型上下文 |
| Q8 | **降级诚实** | partial/unavailable 或 limit-hit 的空结果不得生成确定性“不存在”结论 |

V0 通过只代表仓库助手已经可用，不宣称优于 WorkBuddy，也不代表 Capability 平台已经完成。

case、manifest、防泄漏、模型参数与 grader 统一见 [评测与发布门](./agent-evaluation.md)。V0 case 不进入被测 repo index；失败 trace 只有人工去敏并通过 scanner 后才能进入 suite。

### A. 基本使用流程（必须通过）

| # | 要求 | 验证方式 |
|---|---|---|
| A1 | **会话可用** | CLI 创建、枚举、加载 Session，完成一次流式对话 |
| A2 | **真实仓库问答** | 加载固定测试仓库，问题答案包含正确文件与位置；引用可打开核对 |
| A2a | **索引前可用** | repo 进入 `ready_degraded` 后立即通过 path/exact + read 完成问答；不得等待 FTS |
| A3 | **历史可加载** | daemon 重启后可枚举并加载历史 Session；进行中的 Run 标记 `interrupted`，不自动续跑 |
| A4 | **单写者** | 同一 Session 的并发 Run 返回 `session_busy`，V0 不排队 |
| A5 | **状态确定** | Run 只经过运行时契约允许的迁移；终态不可被普通回调改写 |
| A6 | **幂等与鉴权** | 重复 `client_request_id` 返回同一 Run；无效 token 不能读取 Session/Artifact |

### B. 架构兼容性（必须通过）

| # | 要求 | 验证方式 |
|---|---|---|
| B1 | **Session 单写者** | 同一 Session 同时最多一个 active Run |
| B2 | **Agent 是配置** | Session 固定 `agent_id@version`；Agent 不持有可写运行状态 |
| B3 | **内置 Tool 接口** | repo.search/read 通过进程内 Tool/Capability 接口调用，`core/loop` 不直接依赖 live scanner 或 FTS5 类型 |
| B4 | **证据边界** | repo 索引由 repo provider 所有；Run 只复制实际使用的 evidence |
| B5 | **后续可迁移** | V2 把 provider 搬到 stdio 进程时，不改变上层 invocation 与 Run 语义 |
| B6 | **委派关系可演进** | Run 有 `root_run_id` 及可空 `parent_run_id` / `delegate_invocation_id`；V0 的 `root_run_id` 等于自身，后两者为空，不存在隐藏 Child Run |
| B7 | **历史唯一真源** | provider 流、SSE 和内存缓存不保存第二份权威历史；重启只从 `dobby.db` 恢复 |
| B8 | **旧结果隔离** | async callback 携带 `(run_id, attempt, invocation_id)`；不匹配时只追加 `discarded_callback(reason=stale_owner)` 审计 |

### C. 只读安全（必须通过）

1. 只读取用户显式选择的 repo root，路径规范化后仍须位于 root 内；
2. 拒绝 symlink 逃逸、凭据/默认 deny 路径、写入请求与 shell；
3. index、Evidence、Artifact preview 与模型出站共用 secret scanner；
4. cloud model 默认禁止，显式 opt-in 后限定 provider/domain/data scope；
5. 模型不能扩大 repo root 或绕过宿主参数校验；
6. 超时和取消后 Run 有确定终态，不遗留 Run 私有检索任务。

### D. 记录与验证（必须通过）

1. Run 固化 Agent 版本、模型参数、提示版本、repo readiness 与可选 index generation；
2. 用户 Message、`preparing` Run 与 Session active owner 在同一 admission 事务提交；
3. assistant 最终 Message、Run 终态与清除 active owner 由 Session writer 提交，模型流只作 SSE 投影；
4. 每次 repo invocation 保存输入摘要、执行状态、实际使用的 evidence 与内容哈希；
5. Run 保存实际装配的 Rule 路径、scope、内容哈希，以及检测到的规则冲突；
6. 引用返回前验证文件存在、行范围有效且内容哈希匹配；
7. 验证失败的 evidence 不得支撑确定性结论，Run 中记录失败原因；
8. V0 Run 提供最小 `refusal_code = not_found | search_incomplete | inaccessible | out_of_scope`，不要求结构化 `claims[]`；
9. owner route、结构化 Claim gate、`conflicting/stale` Claim 判定进入 V1；外部插件、Inspector、完整 capability snapshot、Delegate 和 checkpoint 进入 V2。

### E. 性能基线（记录并评审，不预设未经测量的门槛）

在指定机器、操作系统和固定语料集上，分别记录：

1. 冷启动到 CLI 可用、暖启动到 CLI 可用；
2. 空闲 RSS、完成一次问答后的稳态 RSS；
3. 无索引 path/exact、已索引 path/exact/FTS 与上下文组装分别记录 p50 / p95；
4. 模型 provider 首 token 时间（单独记录，不算本地开销）；
5. root 校验到 `ready_degraded`、首次 FTS 建库与增量更新耗时；
6. `agentd` 发布产物体积和常驻进程数。

形成基线后再为下一版本设回归阈值。
