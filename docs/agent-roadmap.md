# Dobby · 版本路线与验收

> Dobby 文档集 · 索引见 [README.md](./README.md)

开发顺序遵循“可信运行 → 领域优势 → 能力扩展 → 个人连续性 → 多方协作”：先把单 Agent 运行与基础仓库检索做稳，再证明 owner 路由和规则体系确实提高 Genie 排障质量，然后开放插件、记忆与协作。每个版本都应具备独立使用价值；后续版本需保持 Session 状态所有权、CapabilityDefinition 和 Run 记录语义的兼容性。

## 一、版本总览

| 版本 | 核心问题 | 独立交付物 | 预计单人全职 |
|---|---|---|---|
| **V0 · 可信仓库基础** | 单会话运行、基础检索与引用是否可靠 | 本地 CLI 只读仓库助手 | 3–4 周 |
| **V1 · 领域仓库助手** | owner 路由、Rule 和 verifier 是否让复杂排障明显优于 generic 配置 | 确定性 route + incident 评测门 | 3–4 周 |
| **V2 · 能力平台** | 不改内核接入 Knowledge、Skill、Tool 和只读 Delegate | Capability runtime 与外部插件 SPI | 4–6 周 |
| **V3 · 个人助手** | 跨会话复用确认信息并安全处理有限事务 | 公共记忆、Effect 与受控后台任务 | 4–6 周 |
| **V4 · 协作与渠道** | 在明确状态和权限边界内支持群聊与外部渠道 | Room / Channel；复用既有 Delegate | 4–6 周 |

以上为单人全职开发的粗略估算，前提是前序版本已经完成。V0 只证明运行基础可信，不宣称领域领先；V1 才通过固定 incident、消融和外部基线验证专业表现。任何版本只完成聊天演示而跳过对应门禁，都只能称为 prototype。

## 二、V0 · 可信仓库基础

### 范围

- Mac 本地运行；`agentd` + 内置 CLI；
- 一个明确的模型 provider；
- loopback + bearer token 的本地 `/v1` gateway；CLI 走同一 API；
- Agent 配置、单 Session、单 active Run、`client_request_id` 幂等准入与文本流式输出；
- Run 状态机、Invocation transcript、模型/capability owner guard、admission / commit 唯一提交点；重启时完整对账；
- 内核定义最小 `CapabilityDefinition` 和调用记录；
- **内置** `host:repo` 只读 Tool：path/exact live fallback、`search/read`、基础 Rule 与文件/行号引用；FTS 在后台增量建立；
- 最小拒答分类：`not_found | search_incomplete | inaccessible | out_of_scope`，不提前实现结构化 Claim graph；
- SQLite 保存 Session、Message、Run、Invocation、Evidence 与 Artifact metadata；重启后能加载历史会话；
- 大结果 artifact 化；cloud model 默认禁止，显式 opt-in 后仍经过 context gate；
- Run schema 预留可空的 `parent_run_id`，但 V0 不创建 Child Run，也不实现 Delegate；
- 只读路径边界、schema 校验、超时与取消；不执行 shell、不修改文件；
- 5 个 smoke case 与 10–15 个 identifier/path retrieval probe。

### 明确不做

owner registry、`repo.route`、结构化 Claim gate、外部插件、双 Registry、Skill、通用 Tool、Delegate、公共记忆、checkpoint、Room、远程 gateway 均不进入 V0。

### 完成条件

完整走通：`启动 → 加载固定仓库 → 不等待索引即可 path/exact → live read → 返回可核对引用 → 后台 FTS 就绪后增强检索 → 重启后加载历史`。FTS 失败时基础 Tool 仍可用；partial/unavailable 空结果不会被解释为“不存在”。重复 HTTP 请求不产生双 Run；无授权客户端不能读取 Session；敏感内容不进索引或云模型；stale-owner callback 不改写当前 Run。

## 三、V1 · 领域仓库助手

### 范围

- owner registry 与确定性 `repo.route`；
- maintainer entry、当前 runtime、scoped Rule、reference、historical 的来源分类和 fallback；
- `.codebuddy/rules`、目录 Rule 冲突与可回放 Rule refs；
- 最终 assistant Message 的结构化 Claim、Evidence verdict 和拒答码；
- 15–20 个真实 Genie incident、固定 manifest、防泄漏 runner；
- `domain` 与 `generic` 消融；与 WorkBuddy/Cursor 的公平基线协议。

### 完成条件

route 低置信时能安全收窄或拒答；历史架构不能冒充当前 owner；关键 Claim 都能核验；domain 配置相对 generic 配置产生可测提升。V1 仍是内置 repo provider，不提前实现插件平台。

## 四、V2 · 能力平台

### 范围

- 五份版本化 schema、Capability / Contribution 双 Registry；
- stdio / JSON-RPC plugin host：initialize、list、invoke、cancel、shutdown；
- Knowledge / Skill / 通用 Tool，Skill metadata → 正文两级披露；V2 Tool 仅允许 `read_only=true`，副作用 Tool 不进入启用集；V0 固定 repo Tool 不重复设计；
- 宿主持有的 `delegate.task`，使用版本化 `TaskSpec` / `ResultEnvelope`；
- `repo-explorer` 与 `evidence-reviewer` 两个只读 Agent profile：独立 Child Session / Run、同步执行、最大深度一层、同一父 Run 最多一个在跑子任务；
- 父 Run 只传递明确的 evidence 与约束，只接收结构化结果；父 Agent 负责冲突处理、最终验证与用户承诺；
- 完整能力流程：安装检查、资格筛选、候选发现、提供给模型、选择、授权、调用、验证、记录和回归改进；
- Inspector 四态、S0 可信插件策略、output/evidence 验证；
- echo Tool fixture 与 repo 外部插件走同一 SPI；崩溃、超时、停止和版本回滚；
- Agent 版本绑定、Run capability snapshot、Run step checkpoint 与中断恢复；
- 复用 V1 `dobby-eval` suite 作为能力变更发布门；增加“是否值得委派、子结果是否被采纳、是否减少父上下文噪声”的用例；
- Room / Session 架构契约测试，但不实现 Room runtime。

### 完成条件

不修改 `core/` 即可接入第二个同类 provider；repo 与只读 echo fixture 通过同一契约测试，声明副作用的 Tool 被 Registry 拒绝；插件崩溃不拖垮 daemon；Delegate 契约测试覆盖权限交集、父 attempt 失效、evidence/artifact scope 转移与迟到回包；Child Run 不能写父 Session、提升权限或递归委派；评测门能够阻止能力选择、引用、委派和越权回退。

## 五、V3 · 个人助手

### 范围

- 最小公共记忆：propose / approve / supersede / revoke、`project/global` scope、版本与溯源；
- 自动记忆提炼、Agent 私有长期记忆和 verifier 在有真实数据后逐项开启，不默认一起上线；
- 结构化本地变更 Tool，以及 [运行时契约](./agent-runtime.md) 定义的 durable EffectIntent、幂等键、receipt 与崩溃对账；
- `manual/auto` 审批模式，`never_auto` 对外动作不可放宽；
- `modules/assistant`：偏好、待办、有限持久调度和本地提醒；
- Delegate 增加后台状态、取消/恢复和受预算约束的并行只读任务；可写子任务只能在独立 worktree / branch 中运行，不能直接修改父工作区；
- Linux S1/S2、凭据 broker 与受控网络；macOS 继续按实际探测能力 fail closed；
- 完整记忆评测：错误记忆注入率、跨会话复用率、撤回生效和回放一致性。

### 完成条件

经用户确认的事实可被后续 Session 准确复用并可撤回；daemon 在 Effect 前后崩溃不会重复已提交副作用；后台 Child Run 可取消、恢复并回传结构化结果；写任务只产出待父 Agent 验证的隔离变更；Agent 不能通过记忆、Skill、Delegate 或自动模式提升权限。

## 六、V4 · 协作与渠道

### 范围

- Room 作为 Session branch / snapshot 的编排容器；
- Room 使用既有 Delegate primitive 分派一次性任务；Room participant 仍是长期身份，二者不合并为同一状态模型；
- MessageBus、participant 身份、轮次上限和协作回放；
- Web / 企业微信等 Channel contribution；
- 远程 gateway 的认证、TLS、来源限制、身份映射和受保护策略接口；
- Skill 资源第三级披露、多模态输入按真实渠道需求接入。

### 完成条件

同一可写 Session 不被多个 Room 并发写；participant 能力与权限只收窄不放大；一次性 Delegate 结果与 Room 长期消息可区分回放；跨渠道身份、记忆和审批不串线；群聊失败可由 Run / Room trace 回放。

## 七、V4 以后

向量检索与重排、WASM、远程插件市场、评测面板、自生成插件和复杂自治只在已有评测证明收益后进入。它们不是当前版本的预留类型清单，也不能反向增加 V0–V4 的验收负担。
