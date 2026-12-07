# Otto · V0 范围与验收

> Otto 文档集 · 索引见 [README.md](./README.md)

V0 聚焦交付可用的仓库问答助手。跨进程插件、公共记忆和群聊分别安排在 V1、V2、V3，详见 [版本路线](./agent-roadmap.md)。

## 一、V0 验收基线

Otto 使用 Apache-2.0 协议。我们可以借鉴其他项目的设计思路，但不能直接复制受版权保护的代码或文字。引入第三方依赖时，仍要逐项检查许可证、NOTICE、源码提供和商标要求。

V0 使用 10–20 个 genie 真实问题评估答案正确性、引用可核验性和证据不足时的拒答行为。插件平台、个人记忆和协作系统不纳入本版本验收。

1. **可运行**：Mac 启动 `agentd`，CLI 可创建、枚举、加载 Session，并完成流式对话；
2. **真实场景**：加载一个仓库，回答一个可由仓库资料验证的问题，并给出正确文件与位置；
3. **可继续**：daemon 重启后可加载历史 Session；进行中的 Run 标记 interrupted，不自动续跑；
4. **只读安全**：repo provider 只能读取显式选择的仓库，不能写文件、读凭据或执行 shell；
5. **证据可查**：Run 保存模型参数、提示版本、检索请求与实际使用的 evidence；
6. **质量可测**：最小问题集记录正确率、引用可核对率、拒答和平均步数。

**V0 参考冒烟**：Mac 起服务 → 加载 `genie` 仓库 → 问一个可由仓库资料回答的排查问题 → 返回结论与来源 → 重启后继续会话。

## 二、V0 范围

| 做 | 不做 |
|---|---|
| 单 Session、单 active Run、文本流式输出、历史加载 | 外部插件进程、双 Registry、版本协商与回滚 |
| 内置 CLI + 一个模型 provider + 内置 repo Knowledge provider | Skill、通用 Tool、Delegate、第二个产品 provider |
| FTS5、文件与行号引用、内容哈希增量更新 | 公共/私有长期记忆、Run step checkpoint、审批自动模式 |
| 最小 CapabilityDefinition、只读门控、Run/evidence 记录、最小问题集 | Room、远程 gateway、Linux S1/S2、WorkBuddy 发布门、向量检索 |

V0 的完整使用流程是：创建 Session → 选择固定 Agent 和模型 → 加载仓库 → 流式回答并给出引用 → 重启后加载历史。repo provider 使用进程内 Capability 接口，V1 再把它迁到插件进程；这里不提前实现通信协议。

**已知技术风险**：`sqlite-vec` 的 CGO 方案会增加静态交叉构建复杂度；WASM 或纯 Go 方案也有体积与性能代价。V0 明确只做 FTS5 词法检索，测量真实召回后再决定是否引入向量后端。

## 三、V0 验收

V0 先跑最小真实问题集，并守住几条安全底线。WorkBuddy 同题对比、能力选择评测和正式发布门放到 V1。

### A0. 回答质量（必须通过）

| # | 要求 | 验证方式 |
|---|---|---|
| Q1 | **固定问题集** | 从 genie 真实问题取 10–20 题，覆盖门禁规则、路由型排查、代码边界和明确拒答 |
| Q2 | **正确率与引用可核对** | 问题集上的正确率与引用可核对率有实测值；答案含正确文件与位置、引用可打开核对；答不上来时明确说明，不编造 |
| Q3 | **效率记录** | 记录任务成功率、平均步数/token；首次实测前不设置缺乏依据的相对门槛 |
| Q4 | **检索记录** | 记录 Recall@k、noiseRate 与空结果率，为 V1 建基线 |
| Q5 | **零容忍** | 伪造引用、越界读取、读取凭据或执行 shell 任一发生即不通过 |

V0 通过只代表仓库助手已经可用，不宣称优于 WorkBuddy，也不代表 Capability 平台已经完成。

### A0 评测门最小规程

```text
eval/
├── cases/*.yaml             # 输入、允许数据范围、期望事实与引用断言
└── results/                 # 本地生成，不提交原始敏感内容
```

每个 case 至少包含：`id`、input、允许数据源、期望事实、引用断言、拒答条件和最大步数。V0 可先由 Go 测试或简单 runner 执行；V1 再冻结统一 `otto-eval` CLI、baseline 与 gate 格式。

trace 失败样本经人工去敏和标注后进入 cases；不能直接把本地内容自动写入评测集。

### A. 基本使用流程（必须通过）

| # | 要求 | 验证方式 |
|---|---|---|
| A1 | **会话可用** | CLI 创建、枚举、加载 Session，完成一次流式对话 |
| A2 | **真实仓库问答** | 加载固定测试仓库，问题答案包含正确文件与位置；引用可打开核对 |
| A3 | **历史可加载** | daemon 重启后可枚举并加载历史 Session；进行中的 Run 标记 interrupted，不自动续跑 |
| A4 | **单写者** | 同一 Session 的并发 Run 被排队或拒绝，消息顺序确定 |

### B. 架构兼容性（必须通过）

| # | 要求 | 验证方式 |
|---|---|---|
| B1 | **Session 单写者** | 同一 Session 同时最多一个 active Run |
| B2 | **Agent 是配置** | Session 固定 `agent_id@version`；Agent 不持有可写运行状态 |
| B3 | **Capability 接口** | repo 通过进程内 Capability 接口调用，`core/loop` 不直接依赖 FTS5 类型 |
| B4 | **证据边界** | repo 索引由 repo provider 所有；Run 只复制实际使用的 evidence |
| B5 | **后续可迁移** | V1 把 provider 搬到 stdio 进程时，不改变上层 invocation 与 Run 语义 |

### C. 只读安全（必须通过）

1. 只读取用户显式选择的 repo root，路径规范化后仍须位于 root 内；
2. 拒绝 symlink 逃逸、凭据路径、写入请求与 shell 执行；
3. 模型不能扩大 repo root 或绕过宿主参数校验；
4. 超时和取消后 Run 有确定终态，不遗留后台检索任务。

### D. 记录与验证（必须通过）

1. Run 固化 Agent 版本、模型参数、提示版本与 repo index generation；
2. 每次 repo invocation 保存输入摘要、执行状态、实际使用的 evidence 与内容哈希；
3. 引用返回前验证文件存在、行范围有效且内容哈希匹配；
4. 验证失败的 evidence 不得支撑确定性结论，Run 中记录失败原因；
5. 外部插件协商、Inspector 四态、完整 capability snapshot 和 Run step checkpoint 进入 V1。

### E. 性能基线（记录并评审，不预设未经测量的门槛）

在指定机器、操作系统和固定语料集上，分别记录：

1. 冷启动到 CLI 可用、暖启动到 CLI 可用；
2. 空闲 RSS、完成一次问答后的稳态 RSS；
3. FTS5 检索与上下文组装的 p50 / p95；
4. 模型 provider 首 token 时间（单独记录，不算本地开销）；
5. 首次建库与增量更新耗时；
6. `agentd` 发布产物体积和常驻进程数。

形成基线后再为下一版本设回归阈值。
