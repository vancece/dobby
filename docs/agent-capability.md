# Otto · Agent 能力体系

> Otto 文档集 · 索引见 [README.md](./README.md)

本文定义 Agent 的能力类型、每轮的能力选择与调用流程，以及能力效果的评测方式。插件是能力的交付方式之一，不等同于能力本身。

## 一、Agent 能力体系

Otto 的实际体验取决于四项核心行为：找到相关知识、选择合适工具、遵循正确流程，并在满足完成条件时及时收敛。协议、存储和沙箱为这些行为提供运行基础与安全边界。

我们关注四件事：答案是否正确、用了多少步骤、需要用户介入多少次、结果能否核对。延迟和 token 成本在固定问题集上实际测量，建立基线后再设置回归阈值。通用性、轻量、安全和可回放属于基本约束，不能拿它们代替任务效果。

### 先分清“Agent 能力”和“运行时扩展”

插件可以贡献很多东西，但不是所有贡献点都应直接成为模型可选择的能力：

| 层 | 类型 | 模型是否直接选择 | 说明 |
|---|---|---|---|
| **Agent Capability** | `knowledge` | 间接选择 | 提供事实与证据；操作为 `search` / `fetch` |
| **Agent Capability** | `skill` | 是 | 提供 SOP、前置条件、允许工具与成功判据；按需加载正文 |
| **Agent Capability** | `tool` | 是 | 提供确定性读取或副作用；必须有输入/输出 schema |
| **Agent Capability** | `delegate` | 是，V3 | 把子目标交给专门执行者；必须定义所有权、预算与权限上限 |
| **Extension Contribution** | `channel` / `model.provider` / `hook` / `scheduler` | 否 | 宿主扩展点，由运行时使用，不直接投影给模型 |
| **Configuration Entity** | `agent` | 否 | 可复用配置与能力策略，不是 Capability、进程或状态所有者 |

`Capability Registry` 只保存 **Agent Capability**；宿主扩展点进入 `Contribution Registry`。二者可以由同一插件 manifest 声明、共享生命周期基础设施，但不得共用模型可见性、选择与评测语义。

### CapabilityDefinition：能力的完整定义

每项 Agent Capability 都要有一条 `CapabilityDefinition`。只给一个插件名或一段模糊介绍不够，至少要说明下面这些信息：

| 字段组 | 最小字段 | 用途 |
|---|---|---|
| Identity | `id` / `kind` / `provider` / `version` / `contract_version` | 唯一定位、协商与回放 |
| Discovery | `title` / `description` / `when_to_use` / `when_not_to_use` / `tags` / examples | 候选检索与模型选择 |
| Contract | operations、`input_schema` / `output_schema` / `evidence_schema` / error codes | 调用、校验和错误处理 |
| Behavior | `read_only` / `destructive` / `idempotent` / `open_world` | 门控、审批和重试 |
| Cost | latency、token、调用次数提示 | 候选排序与预算控制；仅作提示，不作安全依据 |
| Requirements | `security_level` / dependencies / data scopes / allowed tools | 资格求交和执行前检查 |
| Visibility | `host_only` / `model_visible`，`always` / `discover` / `defer` | 控制模型工具面与上下文成本 |
| Verification | postconditions、结果校验器、引用规则、fallback | 判断能力是否真的完成目标 |
| Evaluation | fixture cases、成功指标、最近一次回归结果 | 防止描述或实现升级造成能力回退 |

行为 annotations 只作为选择和 UI 提示；来自插件的声明不可信。真实权限仍由宿主 policy、Inspector 与 sandbox 执行。

### Skill 的分期披露模型

Skill 采用 Agent Skills 的目录约定，但权限语义由 Otto 宿主执行：

1. **Metadata 常驻**：只加载 name、description、when/when-not-to-use 与 compatibility，用于候选检索；
2. **Instructions 按需（V1）**：Skill 被选中后才加载 `SKILL.md` 正文；
3. **Resources 后置 V3**：references、scripts、assets 再按正文引用展开。

Skill 声明的 `allowed_tools` 只允许收窄当前 eligible Tool 集，不能授予 Agent 原本没有的 Tool，也不能绕过 Inspector。Skill 选中、正文版本和实际使用 Tool 都写入 Run。

### 每一轮的能力生命周期

Knowledge、Skill 和 Tool 都走同一套流程。这样出了问题时，我们能知道它是在发现、选择、授权、执行还是验证阶段失败：

1. **Installed**：校验 manifest、版本、来源、契约与平台安全等级；
2. **Eligible**：全局启用集 ∩ Agent 策略 ∩ provider permissions ∩ Channel scope ∩ Session role ∩ Policy，得到资格集；
3. **Candidate**：按任务意图检索能力 metadata，处理同名和多实现者；
4. **Disclosed**：只把候选摘要投影给模型；Skill 正文、Tool schema 和资源按需展开；
5. **Selected**：模型或宿主选中能力，记录候选、入选与拒绝原因；
6. **Authorized**：在执行前完成参数校验、Inspector、审批与安全等级检查；
7. **Invoked**：有界执行，携带 deadline、cancel 与可选 idempotency key；
8. **Verified**：校验 output schema、postcondition、evidence 与引用一致性；
9. **Recorded**：写入 Run 的 capability snapshot、invocation、结果、证据和指标；
10. **Improved**：失败样本进入固定问题集；修改描述、选择策略或实现后跑回归。

第 6 步的授权不能跳过。“调用返回成功”也不等于任务已经完成，还要检查结果、保存证据，并通过评测观察长期效果。

### 把“好用”拆成六个具体问题

| 层 | 解决什么体验问题 | 核心机制 | 可验收指标 | 规划 |
|---|---|---|---|---|
| ① 检索 | 提升召回并控制噪声 | 稀疏 FTS5 + 相关性下限/覆盖率折扣 → 稠密 → RRF 融合 → 重排 → 注入上限 | Recall@k、MRR、noiseRate、引用可核对率 | V0 目标：FTS5 + 引用；其余后置 |
| ② 上下文 | 保留关键信息并控制上下文成本 | 三层组装 + 结构化压缩 + 预算提示 + append-only prefix 复用 | 压缩后成功率不降、首 token 前本地开销、cache 命中 | V0 目标：三层组装；压缩/预算提示后置 |
| ③ 能力与工具 | 知道有哪些能力、用对工具、按 SOP 做事 | CapabilityDefinition、候选检索、模型投影、defer、`SKILL.md` 三级披露 | 能力选对率、无关能力注入数、SOP 遵循率 | V0：内置 Knowledge；V1：Knowledge/Skill/Tool + 两级披露 |
| ④ 循环 | 减少无效探索并及时收敛 | Operation 清单 + 执行前门控 + 最小结果验证 + 收敛判据 | 平均步数、token、任务成功率、空转率 | V0：只读最小循环；V1：完整门控、验证与 checkpoint |
| ⑤ 记忆沉淀 | 跨会话复用已确认信息 | 最小公共记忆、人工批准、注入回放 | 跨会话复用率、错误记忆注入率、版本可回放 | V2：公共记忆与个人连续性 |
| ⑥ 回放评测 | 能定位为什么没做好，能迭代 | Run trace + 固定问题集 + 脚本化评测门 | 评测通过才允许改能力描述、选择策略或实现 | V0：最小问题集；V1：WorkBuddy 基线与发布门 |

每一层都要明确三个方面：需要解决的问题、采用的机制和可验证的指标。V0 记录最小结果和安全底线；V1 加入 WorkBuddy 同题基线、统一的 `otto-eval` 和发布检查。此后修改默认策略或检索后端均需执行回归评测。

长任务常见的问题包括：上下文过长、模型一直分析却不回答、探索不收敛、工具返回太大、旧证据干扰当前任务。可以参考 Goose 的做法，把每类问题做成独立 Operation，并为它写清触发条件、上限和失败后的处理方式。V0 至少要定义 `max_turns`、停止条件、deadline 和响应大小上限。

### 参考与取长补短

下面这些做法值得参考：

- Goose 把“思考卡住、上下文过长、工具结果太大、任务不收敛”等问题拆成独立 Operation；
- `moim.rs` 会根据剩余轮次提醒模型收尾；
- `oi-kit-context-management` 使用结构化摘要，并逐步丢弃旧的工具响应；
- 大响应不直接塞回上下文，而是落盘后只返回引用；
- Agent Skills 通过 frontmatter 先暴露少量 metadata，需要时再加载正文；
- OpenHarness 先做轻量压缩，超过阈值后再做完整结构化摘要，记忆检索还会考虑新鲜度。

这里借鉴的是“将常见退化拆分处理”的方法，不直接复用具体实现和默认参数。

不采用它们庞大的工程规模、完整命令集、TUI、Desktop、遥测和生态绑定。检索与评测也会按 Otto 自己的问题集重新设计。

### Otto 的初期重点

Otto 不和通用编码助手比工具数量或界面。它先把仓库知识和工程约定用好：检索结果带可核对引用，能读取 `CODEBUDDY.md`、`AGENTS.md` 和 `SKILL.md` 里的规则，并把确认过的结论留给以后使用。genie 这类有大量工程文档和约定的仓库正好适合作为测试场景。

实现顺序是：V0 做内置 repo Knowledge 和引用；V1 做通用 Knowledge、Skill、Tool 与发布评测；V2 加公共记忆和个人助手；V3 加 Delegate、Room 和渠道。稠密检索与重排等优化，等实际数据表明确有收益再做。

### Agent 配置与 Session 的关联

1. Session 创建时绑定不可变的 `agent_id@version`；
2. Run 开始时计算并固化 `capability_snapshot`，包括定义版本、provider、tool schema hash 和有效策略；
3. 运行中的 Registry、Agent 配置或 policy 变化不影响当前 Run；
4. 恢复 Session 默认继续使用原 Agent 版本；升级必须显式执行 `migrate`，并记录旧新版本；
5. 同一 Session 仍为单写者；Room 通过 branch/snapshot 使用它，不复制可写状态。

### 分版本评测要求

固定问题集从 genie 真实问题取（门禁规则、路由型排查、代码边界等），同一组题跑 Otto 与 WorkBuddy 基线。每个 case 至少包含 input、允许数据源、期望事实、必需/禁止能力、引用断言和拒答条件。指标统一为正确率、引用可核对率、任务成功率、能力选对率、平均步数/token、人工介入率、Recall@k / noiseRate 和答不上来时不编造。

V0 先建立 10–20 个问题的最小结果记录和安全底线。V1 再加入 WorkBuddy 同题基线、统一的 `otto-eval`、机器可读结果和发布检查。

V1 之后，只要修改 CapabilityDefinition、候选排序、Tool schema、Skill 内容、默认策略或检索后端，都要重新跑评测。详细安排见 [agent-roadmap.md](./agent-roadmap.md)，V0 要求见 [agent-v0.md](./agent-v0.md)。
