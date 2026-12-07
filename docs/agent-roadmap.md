# Otto · 版本路线与验收

> Otto 文档集 · 索引见 [README.md](./README.md)

版本按「先证明任务价值，再证明平台通用性，再形成个人连续性，最后进入协作」递进。每一版都必须能独立使用和验收；后续版本只能扩展前一版，不能推翻 Session 状态所有权、CapabilityDefinition 或 Run 记录语义。

## 一、版本总览

| 版本 | 要回答的问题 | 独立交付物 | 预计单人全职 |
|---|---|---|---|
| **V0 · 能完成任务** | 这个 Agent 能否把一个真实仓库问题回答对并给出可核对来源？ | 本地 CLI 单会话仓库助手 | 2–3 周 |
| **V1 · 能扩能力** | 新 Knowledge / Skill / Tool 能否不改内核地接入，并被正确选择、授权、验证和回放？ | 通用 Capability runtime 与外部插件 SPI | 3–5 周 |
| **V2 · 能持续服务个人** | Agent 能否跨会话保留经确认的信息，并安全执行有限个人事务？ | 公共记忆、个人助手基础与治理 | 3–5 周 |
| **V3 · 能协作和接渠道** | 多 Agent、群聊和外部渠道能否在不破坏状态与权限边界的前提下协作？ | Room / Delegate / 外部渠道 | 4–6 周 |

时间是达到该版本验收线的工程量估计，不是发布日期承诺；以前一版本已通过为前提。

## 二、V0 · 能完成任务

### 范围

- Mac 本地运行；`agentd` + 内置 CLI；
- 一个明确的模型 provider；
- Agent 配置、单 Session、单 active Run、文本流式输出；
- 内核定义最小 `CapabilityDefinition` 和调用记录；
- **内置** repo Knowledge provider：扫描固定仓库、FTS5 检索、`search/read`、文件与行号引用；
- SQLite 保存 Session、Message、Run 与实际使用的 evidence；重启后能加载历史会话；
- 只读路径边界、schema 校验、超时与取消；不执行 shell、不修改文件；
- 10–20 个 genie 真实问题形成最小评测集，记录正确率、引用可核对率、拒答和平均步数。

### 明确不做

外部插件进程、双 Registry、Skill、通用 Tool、公共记忆、Run step checkpoint、审批自动模式、Linux S1/S2、Room、远程 gateway、完整 WorkBuddy 对比门均不进入 V0。

### 出口

`启动 → 加载 genie → 连续提问 → 检索并回答且引用可打开 → 重启后加载历史` 全链路通过；零伪造引用、零越界读取。V0 证明产品价值，不证明插件平台已经通用。

## 三、V1 · 能扩能力

### 范围

- 五份版本化 schema、Capability / Contribution 双 Registry；
- stdio / JSON-RPC plugin host：initialize、list、invoke、cancel、shutdown；
- Knowledge / Skill / Tool，Skill metadata → 正文两级披露；
- installed → eligible → candidate → disclosed → selected → authorized → invoked → verified → recorded → improved 完整生命周期；
- Inspector 四态、S0 可信插件策略、output/evidence 验证；
- echo Tool fixture 与 repo 外部插件走同一 SPI；崩溃、超时、停止和版本回滚；
- Agent 版本绑定、Run capability snapshot、Run step checkpoint 与中断恢复；
- `otto-eval`、WorkBuddy 同题基线和发布评测门；
- Room / Session 架构契约测试，但不实现 Room runtime。

### 出口

不修改 `core/` 即可接入第二个同类 provider；repo 与 echo fixture 通过同一契约测试；插件崩溃不拖垮 daemon；评测门能够阻止能力选择、引用和越权回退。

## 四、V2 · 能持续服务个人

### 范围

- 最小公共记忆：propose / approve / supersede / revoke、`project/global` scope、版本与溯源；
- 自动记忆提炼、Agent 私有长期记忆和 verifier 在有真实数据后逐项开启，不默认一起上线；
- 结构化本地变更 Tool、幂等键、Effect 两阶段提交和审批恢复；
- `manual/auto` 审批模式，`never_auto` 对外动作不可放宽；
- `modules/assistant`：偏好、待办、有限持久调度和本地提醒；
- Linux S1/S2、凭据 broker 与受控网络；macOS 继续按实际探测能力 fail closed；
- 完整记忆评测：错误记忆注入率、跨会话复用率、撤回生效和回放一致性。

### 出口

经用户确认的事实可被后续 Session 准确复用并可撤回；daemon 在 Effect 前后崩溃不会重复已提交副作用；Agent 不能通过记忆、Skill 或自动模式提升权限。

## 五、V3 · 能协作和接渠道

### 范围

- Room 作为 Session branch / snapshot 的编排容器；
- Delegate 与多 Agent 异步协作、预算和最严格权限继承；
- MessageBus、participant 身份、轮次上限和协作回放；
- Web / 企业微信等 Channel contribution；
- 远程 gateway 的认证、TLS、来源限制、身份映射和受保护策略接口；
- Skill 资源第三级披露、多模态输入按真实渠道需求接入。

### 出口

同一可写 Session 不被多个 Room 并发写；participant 能力与权限只收窄不放大；跨渠道身份、记忆和审批不串线；群聊失败可由 Run / Room trace 回放。

## 六、V3 以后

向量检索与重排、WASM、远程插件市场、评测面板、自生成插件和复杂自治只在已有评测证明收益后进入。它们不是当前版本的预留类型清单，也不能反向增加 V0–V3 的验收负担。
