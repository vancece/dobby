# Dobby · 预期使用场景

> Dobby 文档集 · 索引见 [README.md](./README.md)

这篇从实际使用方式出发，说明为什么 Session、委派、记忆、权限和 Room 要这样设计。Room 的基本约束可在 V2 写成测试，V4 再实现。

## 一、预期使用场景

V0 建立可信基础，覆盖单用户、单会话中的仓库检索与问题排查；V1 验证领域路由与评测；V2 建设插件平台并加入受限的同步只读委派；V3 加入公共记忆、个人助手、后台 Delegate 与 worktree 隔离；V4 再实现 Room、群聊和外部渠道。后续场景提前列出是为了约束当前架构的演进方向，并不代表需要提前实现。

### 场景一 · 单会话（默认形态，V0 即可用）

- 通过 CLI 创建会话：选择 `agent_id@version`；Session 固定该版本；V0 Run 冻结最小运行上下文，V2 起冻结完整 capability snapshot；
- 会话独立持有上下文与历史；所有版本启动时都把遗留在途 Run 对账为 `interrupted` 并清除 active owner，V0 不恢复，后续版本才可通过 checkpoint 显式 resume；
- Session 同一时刻只有一个 active Run，由 daemon 保证单写者；
- 回答仓库问题时必须给出文件与位置来源；插件崩溃不能拖垮 daemon。

### 场景二 · 主 Agent 委派子任务（V2）

- 主 Agent 遇到高噪声搜索或需要独立复核时，可以调用 `delegate.task`；
- 宿主根据 TaskSpec 创建独立 Child Session / Run，只传入明确列出的目标、证据、能力和预算；
- Child Run 不继承父会话全文，也不能写父 Session；结束后只返回 ResultEnvelope；
- 主 Agent 判断子结果是否采纳，处理冲突并完成最终验证，不能把责任转交给子 Agent；
- V2 只有同步、只读的 `repo-explorer` 和 `evidence-reviewer`，最大委派深度一层；V3 才加入后台、并行和 worktree 写隔离。

委派是父 Run 内的一次 Capability invocation，不是群聊。父 Run 取消时默认向 Child Run 传播取消；子结果迟到时只追加 `discarded_callback(reason=stale_owner)` 审计，不写 ResultEnvelope，也不得修改新的父 Run。

### 场景三 · 群聊协作（V4）

- 把历史 Session 的只读快照或分支拉进 Room，一起讨论问题；
- 各 Agent 可使用**不同模型**；
- 各 Agent 保有**不同上下文**（各自的历史与记忆）；
- 各 Agent 可声明不同的 **Capability 策略**；用户决定全局允许哪些 provider；
- **用户**：负责提出问题或分派任务；不设专门的角色定义或特权 Agent；
- 讨论按来源与身份区分，过程可回放。

默认不把同一个可写 Session 同时挂入多个 Room；加入 Room 时创建 branch，避免并发写入、消息顺序不确定和跨 Room 记忆泄漏。

V4 的 principal 语义区分 human 与 Agent participant：human 可在用户已启用的 ceiling 内批准能力，Agent participant 只能进一步收窄。Room branch 必须继承来源 Session 的 egress policy，不能放宽。

V2 还不实现 Room，但可用 `tests/architecture/room_test.go` 固定下面几条规则，避免 V4 开发时重新推翻 Session 模型：

1. Room 只编排 participant，不拥有或复制 Session 的可写状态；
2. 历史 Session 加入 Room 时创建 branch 或只读 snapshot，原 Session 不被并发写；
3. 每个 participant 独立选择模型、上下文和 Capability 策略；
4. human 只能在用户已启用的 ceiling 内批准，Agent participant 只能进一步收窄；
5. 公共记忆按 scope 和 identity 过滤，Room 消息不会自动沉淀为公共记忆；
6. Room branch 继承来源 Session 的 egress policy，不能放宽。

V4 实现 Room 时要继续遵守这些规则。如果做不到，说明状态模型需要重新评审，而不是简单补一个兼容逻辑。

### 场景四 · 自建客户端与外部渠道（V4）

V4 可由客户端或企业微信等渠道连接 agent 服务并加载历史会话，也可设置审批自动模式 `approval.mode`。服务端持有状态与策略权威，客户端只是薄壳；远程入口启用前必须具备认证、TLS、来源限制和身份映射。

### 场景对应的架构要求

| 场景要求 | 对应已定架构 |
|---|---|
| 不拉群、单独创建会话 | Session 一等公民且是唯一状态所有者；Room 是可选容器；`gateway` 提供会话创建 / 枚举 / 加载接口 |
| Agent 配置升级 | 旧 Session 默认继续使用原 `agent_id@version`；显式 migrate 才升级并记录前后版本 |
| 加载历史会话 | Session 是状态所有者；V0 加载已提交历史，后续版本增加 checkpoint 恢复；服务暴露会话枚举 / 加载接口 |
| 把搜索或复核交给子 Agent | `delegate.task` 创建独立 Child Session / Run；父 Run 只传 TaskSpec、只接收 ResultEnvelope |
| 多个子任务并行 | V2 不并行；V3 后台任务可受预算并行，可写任务必须使用独立 worktree / branch |
| 子 Agent 的结论进入主回答 | 父 Agent 先校验证据和冲突，再由父 Session 单写者提交；子 Agent 不直接回答用户 |
| 把历史会话拉进群聊 | Room 引用 Session 的只读快照或 branch；Agent 只是可复用配置 |
| 各 Agent 不同模型 | 统一模型网关按 Agent 配置选择 provider |
| 各 Agent 不同上下文 | V0 依靠 Session 隔离；V1 通过领域路由评测完善上下文组装；V3 再按实测引入个人助手所需的长期记忆 |
| 群聊里共享同一批事实与结论 | V3 **公共记忆**：跨会话/跨 Agent 共享层，受控写入、按 identity/scope 求交、注入可回放 |
| 用户选择全局 provider 启用集，Agent 声明 Capability 策略 | human 可在用户已启用的 ceiling 内批准；Agent participant 只能收窄；有效能力集写入 Run |
| 用户提问 / 分派任务 | `identity` 贯穿 trace 与权限求交；TaskSpec 明确边界，子任务使用最严格策略继承 |
| CLI 连接即可 | `channels/cli` 是 V0 内置入口；客户端不持状态 |
| 群聊讨论 | V2 可固化 Room / Session 架构契约；V4 实现 `MessageBus`、轮次上限与审计 |

### 与分期的关系

V0 建立可信基础并优先完成一次真实任务，只在 Run schema 预留父子关联；V1 验证领域路由与评测；V2 通过插件平台、异构 fixture 和同步只读 Delegate 验证能力边界，并可固化 Room 架构契约；V3 验证公共记忆、个人助手、后台 Delegate 与 worktree 隔离；V4 使用真实 Room、群聊和外部渠道验证协作能力。各版本完成条件见 [agent-roadmap.md](./agent-roadmap.md)。
