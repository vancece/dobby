# Otto · 预期使用场景

> Otto 文档集 · 索引见 [README.md](./README.md)

这篇从实际使用方式出发，说明为什么 Session、记忆、权限和 Room 要这样设计。Room 的基本约束在 V1 写成测试，V3 再实现。

## 一、预期使用场景

V0 仅覆盖单用户、单会话中的仓库检索与问题排查。V1 开放能力和插件，V2 加入跨会话记忆，群聊与外部渠道安排在 V3。后续场景提前列出是为了约束当前架构的演进方向，并不代表需要提前实现。

### 场景一 · 单会话（默认形态，V0 即可用）

- 通过 CLI 创建会话：选择 `agent_id@version`；Session 固定该版本，Run 再冻结当次 capability snapshot；
- 会话独立持有上下文、记忆与 checkpoint，可中断后恢复、可加载历史会话；
- Session 同一时刻只有一个 active Run，由 daemon 保证单写者；
- 回答仓库问题时必须给出文件与位置来源；插件崩溃不能拖垮 daemon。

### 场景二 · 群聊协作（V3）

- 把历史 Session 的只读快照或分支拉进 Room，一起讨论问题；
- 各 Agent 可使用**不同模型**；
- 各 Agent 保有**不同上下文**（各自的历史与记忆）；
- 各 Agent 可声明不同的 **Capability 策略**；用户决定全局允许哪些 provider；
- **用户**：负责提出问题或分派任务；不设专门的角色定义或特权 Agent；
- 讨论按来源与身份区分，过程可回放。

默认不把同一个可写 Session 同时挂入多个 Room；加入 Room 时创建 branch，避免并发写入、消息顺序不确定和跨 Room 记忆泄漏。

V1 还不实现 Room，但会用 `tests/architecture/room_test.go` 固定下面几条规则，避免 V3 开发时重新推翻 Session 模型：

1. Room 只编排 participant，不拥有或复制 Session 的可写状态；
2. 历史 Session 加入 Room 时创建 branch 或只读 snapshot，原 Session 不被并发写；
3. 每个 participant 独立选择模型、上下文和 Capability 策略；
4. Room 与用户只能进一步收窄权限，不能放大 participant 的有效能力集；
5. 公共记忆按 scope 和 identity 过滤，Room 消息不会自动沉淀为公共记忆。

V3 实现 Room 时要继续遵守这些规则。如果做不到，说明状态模型需要重新评审，而不是简单补一个兼容逻辑。

### 场景三 · 自建客户端与外部渠道（后置）

后期可由客户端或企业微信等渠道连接 agent 服务并加载历史会话，也可设置审批自动模式 `approval.mode`。服务端持有状态与策略权威，客户端只是薄壳；远程入口启用前必须具备认证、TLS、来源限制和身份映射。

### 场景对应的架构要求

| 场景要求 | 对应已定架构 |
|---|---|
| 不拉群、单独创建会话 | Session 一等公民且是唯一状态所有者；Room 是可选容器；`gateway` 提供会话创建 / 枚举 / 加载接口 |
| Agent 配置升级 | 旧 Session 默认继续使用原 `agent_id@version`；显式 migrate 才升级并记录前后版本 |
| 加载历史会话 | Session 是状态所有者，checkpoint 恢复；服务暴露会话枚举 / 加载接口 |
| 把历史会话拉进群聊 | Room 引用 Session 的只读快照或 branch；Agent 只是可复用配置 |
| 各 Agent 不同模型 | 统一模型网关按 Agent 配置选择 provider |
| 各 Agent 不同上下文 | V0 依靠 Session 隔离；V1 完善上下文组装；V2 再按实测引入私有长期记忆 |
| 群聊里共享同一批事实与结论 | V2 **公共记忆**：跨会话/跨 Agent 共享层，受控写入、按 identity/scope 求交、注入可回放 |
| 用户选择全局 provider 启用集，Agent 声明 Capability 策略 | 两级约束**求交只收窄不放大**；有效能力集写入 Run；启停是 Registry 更新 |
| 用户提问 / 分派任务 | `identity` 贯穿 trace 与权限求交；树形异步委派 + 最严格策略继承 |
| CLI 连接即可 | `channels/cli` 是 V0 内置入口；客户端不持状态 |
| 群聊讨论 | V1 固化 Room / Session 架构契约；V3 实现 `MessageBus`、轮次上限与审计 |

### 与分期的关系

V0 优先完成一次真实任务，同时保留必要的接口边界。V1 通过契约测试和异构 fixture 验证插件机制；V2 验证跨会话记忆和个人事务；V3 使用真实 Room、Delegate 和外部渠道验证协作能力。各版本完成条件见 [agent-roadmap.md](./agent-roadmap.md)。
